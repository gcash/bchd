### Table of Contents

1. [About](#About)
2. [Getting Started](#GettingStarted)
   1. [Installation](#Installation)
      1. [Building From Source](#BuildingFromSource)
   2. [Configuration](#Configuration)
      1. [Checkpoints and Initial Block Download](#Checkpoints)
      2. [Finalization and Deep Reorganizations](#Finalization)
      3. [Block Parking](#Parking)
      4. [Upgrading or Downgrading Around the 1-Minute Block Activation](#Upgrade2027)
   3. [Controlling and Querying bchd via bchctl](#BchctlConfig)
   4. [Mining](#Mining)
   5. [Kubernetes](#Kubernetes)
3. [Help](#Help)
   1. [Startup](#Startup)
      1. [Using bootstrap.dat](#BootstrapDat)
   2. [Network Configuration](#NetworkConfig)
   3. [Memory Use](#MemoryUse)
   4. [Wallet](#Wallet)
4. [Developer Resources](#DeveloperResources)
   1. [Code Contribution Guidelines](#ContributionGuidelines)
   2. [JSON-RPC Reference](#JSONRPCReference)
   3. [gRPC API Reference](#GRPCReference)
   4. [Changelog](#Changelog)
   5. [Release Checklist](#ReleaseChecklist)
   6. [The gcash Bitcoin Cash-related Go Packages](#GoPackages)

<a name="About" />

### 1. About

bchd is an alternative full node bitcoin cash implementation written in Go (golang).

This project is a port of the [btcd](https://github.com/btcsuite/btcd) codebase to Bitcoin Cash. It provides a high powered
and reliable blockchain server which makes it a suitable backend to serve blockchain data to lite clients and block explorers
or to power your local wallet.

bchd does not include any wallet functionality by design as it makes the codebase more modular and easy to maintain.
The [bchwallet](https://github.com/gcash/bchwallet) is a separate application that provides a secure Bitcoin Cash wallet
that communicates with your running bchd instance via the API.

<a name="GettingStarted" />

### 2. Getting Started

<a name="Installation" />

**2.1 Installation**

The easiest way to run the server is to download a pre-built binary. You can find binaries of our latest release for each operating system at the [releases page](https://github.com/gcash/bchd/releases).

<a name="BuildingFromSource" />

**2.1.1 Building From Source**

If you prefer to install from source do the following:

- Install Go according to the installation instructions here:
  http://golang.org/doc/install

- Run the following commands to obtain bchd, all dependencies, and install it:

```bash
$ go install github.com/gcash/bchd@v0.22.4
```

This will download and compile `bchd` and put it in your path.

<a name="Configuration" />

**2.2 Configuration**

bchd has a number of [configuration](https://pkg.go.dev/github.com/gcash/bchd)
options, which can be viewed by running: `$ bchd --help`.

<a name="Checkpoints" />

**2.2.1 Checkpoints and Initial Block Download**

Checkpoints are known-good blocks built into bchd. They protect a new node
from being fed a fake chain while it syncs, and they let it skip the most
expensive checks on old blocks, which makes the first sync much faster. bchd
uses the same checkpoints as Bitcoin Cash Node for mainnet, testnet3, testnet4
and chipnet; the latest mainnet checkpoint is block 970892. A block at the
height of a checkpoint must match it, and once bchd's chain has reached a
checkpoint, a block that forks the chain before it is rejected.

While syncing, bchd downloads the block headers from one checkpoint to the next
and then the blocks for them, until it reaches the last checkpoint. These
blocks get only the checks that don't need the chain state, such as proof of
work, the merkle root, the block size and the transaction format. Spends, fees,
the coinbase value and scripts are not checked. Blocks at or below the last
checkpoint that arrive any other way get every check except scripts.

bchd only considers itself synced once its tip is at or past the last
checkpoint, its chain has at least the network's minimum chain work (the total
proof of work the real chain is known to have, also taken from Bitcoin Cash
Node), and its tip is less than a day old. Until then it does not relay blocks,
answer other nodes' requests for headers or compact filters, or build block
templates.

At any time, a block that a peer sends without being asked for it is only
stored if its chain has at least as much work as the current tip and the
minimum chain work, and it is at most two days of blocks ahead of the tip: 288
10-minute blocks, or 2,880 1-minute blocks after the May 2027 upgrade. Once
synced, bchd answers a peer that announces a block by asking for the headers
leading to it, as Bitcoin Cash Node does, and only downloads the blocks once
their chain has at least as much work as the tip.

To check every block in full, start bchd with `--nocheckpoints`; this also
ignores `--addcheckpoint`, which adds a checkpoint of your own. With
`--fastsync`, bchd downloads the UTXO set at the last checkpoint that has one,
mainnet block 661648, instead of the blocks before it, and only uses the
checkpoints up to that block. `--fastsync` can't be combined with
`--nocheckpoints`.

<a name="Finalization" />

**2.2.2 Finalization and Deep Reorganizations**

Finalization stops the node from following a very deep reorganization of the
chain. Once a main chain block is 10 blocks deep and the node has known it for
two hours (the defaults), the block is finalized: the node rejects any block
that forks the chain below it. The depth counts 10-minute blocks, so after the
upgrade to 1-minute blocks (May 2027 on mainnet) a block is finalized 100
blocks deep.

Nothing is finalized until the node has been running for the finalization delay,
two hours by default, and blocks loaded from disk at startup count as first seen
at startup. The delay of a block counts from when its header arrived if the node
kept the header until the block came, and otherwise from when the block arrived.
Nothing is finalized while the chain has less than the minimum chain work
either. The finalized block is kept in memory only, so a restart clears it until
the finalization delay has passed again. Both values can be changed, and a
negative `--maxreorgticks` turns finalization off (`--maxreorgdepth` is kept as
a legacy alias in 600-tick units):

```
[Application Options]
maxreorgticks=6000
finalizationdelay=7200
```

The `getfinalizedblockhash` RPC returns the finalized block, and
`finalizeblock` finalizes a block by hand.

If the network reorganizes below the finalized block, for example after a chain
split, the node stays on its own chain: it rejects the other chain's blocks
without storing them, disconnects the peers that send them, and bans those that
send its headers. To switch to
the other chain, do one of the following:

1. Call `invalidateblock` with the first block of the node's chain after the
   fork point. The node disconnects its chain back to the fork point, moves
   finalization back with it, and fetches the other chain from peers that
   have it. Call `clearbanned` too, to lift the bans of those peers.
2. Restart the node. This clears the finalized block until the finalization
   delay has passed again, so the node can switch to the other chain if it
   has more work. To turn finalization off entirely, start it with
   `--maxreorgticks=-1` (or `--maxreorgdepth=-1`, if that is the one the
   configuration file sets, as the two can't be combined).

`finalizeblock` refuses a block that conflicts with the finalized block, so
it can only be used to switch to the other chain once finalization has moved
back, for example after step 1 or a restart. Calling `reconsiderblock` on a
block that was invalidated earlier also moves finalization back to the point
where that block's chain forks.

A split that is not yet as deep as the finalized block leaves the other
chain's blocks stored but parked (see [Block Parking](#Parking)) until that
chain has enough work. To switch to it sooner, call `invalidateblock` with the
first block of the node's chain after the fork point: the other chain is then
unparked and connected at once, since the node's chain has no work since the
fork. Or call `unparkblock` with the other chain's tip, which switches to it at
once if it has more work than the node's chain.

<a name="Parking" />

**2.2.3 Block Parking**

Like Bitcoin Cash Node, bchd parks a block whose chain would take more than one
block off the main chain. The block is stored, but its chain only replaces the
main chain once it has enough more proof of work than the main chain has since
the fork:

- Before the upgrade to 1-minute blocks: one block more when the main chain is
  2 blocks past the fork, two more at 3 blocks, and more than twice the work
  from 4 blocks on.
- After it: more than an eighth more work while the main chain is less than
  2,400 ticks past the fork, which is 40 one-minute blocks, and more than
  twice the work from there on.

The depth at which a block is parked is counted in blocks, also after the
upgrade, so a block racing the tip is not parked, and one more block on top of
it replaces the main chain as before. With the default finalization depth of
100 one-minute blocks, a fork from 40 to 100 blocks deep needs twice the work,
and one below the finalized block is rejected. Parking is node policy, not a
consensus rule.

Parking can be turned off, so that the chain with the most work is followed
however deep the fork, and automatic unparking can be turned off, so that a
parked chain stays parked whatever its work:

```
[Application Options]
noparkdeepreorg=1
noautomaticunparking=1
```

Blocks parked before `noparkdeepreorg` was set stay parked until their chain
has enough work. As Bitcoin Cash Node does, bchd chooses its chain again when it
starts, so a parked chain that already has enough work when the node starts with
automatic unparking turned back on is connected at once.

The `unparkblock` RPC unparks a chain by hand, which is the only way a chain is
unparked with `noautomaticunparking`, and `parkblock` parks a block by hand.
Both also take a block of which the node only has the header yet. Unparking it
unparks the blocks it builds on. Parking it parks only that block once it
arrives, and is forgotten if the node restarts before. `getchaintips` shows the
tip of a parked chain as `parked`, and a header built on one as `headers-only`.
While unparking is automatic, a block parked by hand is
connected again at once, since the main chain then has no work past the fork,
so `parkblock` is mostly useful together with `noautomaticunparking`.

A few details differ from Bitcoin Cash Node. A chain that forks below the
finalized block is passed over but not marked invalid, so the node can follow
it once finalization moves back. A `finalizeblock` that fails restores the
state before it, `invalidateblock` marks the blocks built on the block at once,
and of chains with equal work the one whose tip arrived first is taken, by its
header if the node kept that.

<a name="Upgrade2027" />

**2.2.4 Upgrading or Downgrading Around the 1-Minute Block Activation**

A release without the upgrade rejects the 1-minute blocks after the activation
block and may follow a chain of 10-minute blocks instead. A node upgraded after
the activation, on chipnet November 2026 and on the other networks May 2027,
keeps its data directory. While its main chain has blocks past the activation
block that such a release connected, every start warns and names the first of
them. If the node doesn't switch to the upgraded chain by itself:

1. Call `invalidateblock` with the block the warning names.
2. If `getchaintips` shows the upgraded chain as `invalid`, call
   `reconsiderblock` with its first 1-minute block. An older release can mark
   that block invalid on a test network, where a minimum-difficulty block can
   pass its header checks and fail later.
3. Call `clearbanned` if the node has banned peers of the upgraded chain.
   Without arguments it lifts the bans of `setban` too; `clearbanned false`
   keeps those.

The node may have stored other old chains. It checks their blocks past the
activation block again before it switches to one, so they need no
`invalidateblock`. `getchaintips` can show such a chain as `valid-headers`, and
as `invalid` once the node tried it.

A pruned node can't go back to the activation block when its old chain has more
blocks past it than the node kept (`--prunedepth`). `invalidateblock` then
fails, and the node needs a new data directory.

Don't mine until the node is on the upgraded chain. On an old chain more than
100 blocks past the activation block, a block mined once the node has run for
the finalization delay, two hours by default, finalizes old blocks past the
activation, and the node then rejects the upgraded chain (see
[Finalization](#Finalization)). `invalidateblock` still moves it off that chain.

An older release can open the data directory of this one, but rebuilds every
ABLA state, and can't follow the chain past the activation. Upgrading again
rebuilds the states of the blocks past the activation.

<a name="BchctlConfig" />

**2.3 Controlling and Querying bchd via bchctl**

bchctl is a command line utility that can be used to both control and query bchd
via [RPC](http://www.wikipedia.org/wiki/Remote_procedure_call). bchd does
**not** enable its RPC server by default; You must configure at minimum both an
RPC username and password or both an RPC limited username and password:

- bchd.conf configuration file

```
[Application Options]
rpcuser=myuser
rpcpass=SomeDecentp4ssw0rd
rpclimituser=mylimituser
rpclimitpass=Limitedp4ssw0rd
```

- bchctl.conf configuration file

```
[Application Options]
rpcuser=myuser
rpcpass=SomeDecentp4ssw0rd
```

OR

```
[Application Options]
rpclimituser=mylimituser
rpclimitpass=Limitedp4ssw0rd
```

For a list of available options, run: `$ bchctl --help`

<a name="Mining" />

**2.4 Mining**

bchd supports the `getblocktemplate` RPC.
The limited user cannot access this RPC.

**1. Add the payment addresses with the `miningaddr` option.**

```
[Application Options]
rpcuser=myuser
rpcpass=SomeDecentp4ssw0rd
miningaddr=bitcoincash:qqgekzvw96vq5g57zwdfa5q6g609rrn0ycp33uc325
miningaddr=bitcoincash:qrwt0dka0x6atfqup8xegzrjuclm975u8c9hu4p4tx
```

**2. Add bchd's RPC TLS certificate to system Certificate Authority list.**

`cgminer` uses [curl](http://curl.haxx.se/) to fetch data from the RPC server.
Since curl validates the certificate by default, we must install the `bchd` RPC
certificate into the default system Certificate Authority list.

**Ubuntu**

1. Grant root privileges: `# sudo su -`
2. Copy rpc.cert to /usr/share/ca-certificates: `# cp /home/{USER}/.bchd/rpc.cert /usr/share/ca-certificates/bchd.crt`
3. Add "bchd.crt" to /etc/ca-certificates.conf: `# echo bchd.crt >> /etc/ca-certificates.conf`
4. Update the CA certificate list: `# update-ca-certificates`

**3. Set your mining software url to use https.**

`$ cgminer -o https://127.0.0.1:8334 -u rpcuser -p rpcpassword`

<a name="Kubernetes" />

**2.5 Kubernetes**

The [kube](https://github.com/gcash/bchd/tree/master/kube) folder has the configs and a guide
for running BCHD on Google Kubernetes Engine.

<a name="Help" />

### 3. Help

<a name="Startup" />

**3.1 Startup**

Typically bchd will run and start downloading the block chain with no extra
configuration necessary, however, there is an optional method to use a
`bootstrap.dat` file that may speed up the initial block chain download process.

<a name="BootstrapDat" />

**3.1.1 bootstrap.dat**

- [Using bootstrap.dat](https://github.com/gcash/bchd/tree/master/docs/using_bootstrap_dat.md)

<a name="NetworkConfig" />

**3.2 Network Configuration**

- [What Ports Are Used by Default?](https://github.com/gcash/bchd/tree/master/docs/default_ports.md)
- [How To Listen on Specific Interfaces](https://github.com/gcash/bchd/tree/master/docs/configure_peer_server_listen_interfaces.md)
- [How To Configure RPC Server to Listen on Specific Interfaces](https://github.com/gcash/bchd/tree/master/docs/configure_rpc_server_listen_interfaces.md)
- [Configuring bchd with Tor](https://github.com/gcash/bchd/tree/master/docs/configuring_tor.md)
- [Configuring bchd with CIFS](https://github.com/gcash/bchd/tree/master/docs/cifs.md)

<a name="MemoryUse" />

**3.3 Memory Use**

bchd keeps recently used unspent outputs (the UTXO cache) and pending database
writes in memory to speed up syncing. With the default cache sizes of 450 MiB
and 500 MiB it can use a gigabyte or more. Right after the first sync its
memory use can stay high for half an hour or so, until the database cache is
written to disk. To use less memory, lower the cache sizes (in MiB); smaller
caches make the first sync slower:

```
[Application Options]
utxocachemaxsize=250
dbcachesize=250
```

The UTXO cache size limits the live heap memory of the cache itself, counting
each entry and map slot at the size Go allocates for it. It's an upper bound
for a large cache, which uses up to about 18% less than the limit at the default size,
and a small cache can go about 2% over it, or 4% on 32-bit platforms. A given size holds about 30% fewer entries than in 0.22.4 and earlier, so
a tuned `utxocachemaxsize` can be raised by about 40% to keep the same number
of entries.

The garbage collector's target, `--gcpercent`, defaults to 50. Lower values
use less memory and more CPU: `gcpercent=10` is what 0.22.2 used. Go's
`GOMEMLIMIT` environment variable sets a soft limit on the memory bchd's heap
may use.

On Linux, the memory reported for bchd can also keep growing after sync even
though bchd is not using it. This comes from a kernel setting called
transparent huge pages. If `cat /sys/kernel/mm/transparent_hugepage/enabled`
shows `[always]`, do one of the following:

- Change it to `madvise`, which most distributions use by default. This lasts
  until the next reboot:

  ```
  echo madvise | sudo tee /sys/kernel/mm/transparent_hugepage/enabled
  ```

- Turn it off for bchd only by starting it with `GODEBUG=disablethp=1 bchd`.

<a name="Wallet" />

**3.4 Wallet**

bchd was intentionally developed without an integrated wallet for security
reasons. Please see [bchwallet](https://github.com/gcash/bchwallet) for more
information.

<a name="DeveloperResources" />

### 4. Developer Resources

<a name="ContributionGuidelines" />

- [Code Contribution Guidelines](https://github.com/gcash/bchd/tree/master/docs/code_contribution_guidelines.md)

<a name="JSONRPCReference" />

- [JSON-RPC Reference](https://github.com/gcash/bchd/tree/master/docs/json_rpc_api.md)
  - [RPC Examples](https://github.com/gcash/bchd/tree/master/docs/json_rpc_api.md#ExampleCode)

<a name="GRPCReference" />

- [gRPC API Reference](https://github.com/gcash/bchd/tree/master/bchrpc/README.md)
  - [Client Usage](https://github.com/gcash/bchd/tree/master/bchrpc/documentation/client_usage.md)
  - [Client Examples](https://github.com/gcash/bchd/tree/master/bchrpc/documentation/client-usage-examples)
  - [Hash, Address and Token ID Encoding](https://github.com/gcash/bchd/tree/master/bchrpc/documentation/data_encoding.md)
  - [grpcurl and curl Examples](https://github.com/gcash/bchd/tree/master/bchrpc/documentation/cli_examples.md)
  - [Server Configuration](https://github.com/gcash/bchd/tree/master/bchrpc/documentation/server_configuration.md)
  - [NGINX Reverse Proxy](https://github.com/gcash/bchd/tree/master/bchrpc/documentation/nginx.md)
  - [Web Browsers (gRPC-Web)](https://github.com/gcash/bchd/tree/master/bchrpc/documentation/web.md)
  - [Wallet Operation](https://github.com/gcash/bchd/tree/master/bchrpc/documentation/wallet_operation.md)

<a name="Changelog" />

- [Changelog](https://github.com/gcash/bchd/tree/master/CHANGELOG.md)

<a name="ReleaseChecklist" />

- [Release Checklist](https://github.com/gcash/bchd/tree/master/docs/release_checklist.md)

<a name="GoPackages" />

- The gcash Bitcoin Cash-related Go Packages:
  - [rpcclient](https://github.com/gcash/bchd/tree/master/rpcclient) - Implements a
    robust and easy to use Websocket-enabled Bitcoin JSON-RPC client
  - [btcjson](https://github.com/gcash/bchd/tree/master/btcjson) - Provides an extensive API
    for the underlying JSON-RPC command and return values
  - [wire](https://github.com/gcash/bchd/tree/master/wire) - Implements the
    Bitcoin wire protocol
  - [peer](https://github.com/gcash/bchd/tree/master/peer) -
    Provides a common base for creating and managing Bitcoin network peers.
  - [blockchain](https://github.com/gcash/bchd/tree/master/blockchain) -
    Implements Bitcoin block handling and chain selection rules
  - [blockchain/fullblocktests](https://github.com/gcash/bchd/tree/master/blockchain/fullblocktests) -
    Provides a set of block tests for testing the consensus validation rules
  - [txscript](https://github.com/gcash/bchd/tree/master/txscript) -
    Implements the Bitcoin transaction scripting language
  - [bchec](https://github.com/gcash/bchd/tree/master/bchec) - Implements
    support for the elliptic curve cryptographic functions needed for the
    Bitcoin scripts
  - [database](https://github.com/gcash/bchd/tree/master/database) -
    Provides a database interface for the Bitcoin block chain
  - [mempool](https://github.com/gcash/bchd/tree/master/mempool) -
    Package mempool provides a policy-enforced pool of unmined bitcoin
    transactions.
  - [bchutil](https://github.com/gcash/bchutil) - Provides Bitcoin-specific
    convenience functions and types
  - [chainhash](https://github.com/gcash/bchd/tree/master/chaincfg/chainhash) -
    Provides a generic hash type and associated functions that allows the
    specific hash algorithm to be abstracted.
  - [connmgr](https://github.com/gcash/bchd/tree/master/connmgr) -
    Package connmgr implements a generic Bitcoin network connection manager.
