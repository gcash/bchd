# Server Configuration

Running the gRPC server is done via the command line or config file options.

The gRPC server only starts when the JSON-RPC server is enabled, which needs `rpcuser` and
`rpcpass` (or `rpclimituser` and `rpclimitpass`). Without them, or with `--norpc`, `--grpclisten`
has no effect. The examples after the first leave the credentials out, as if they were set in
`bchd.conf`.

To run the gRPC server on localhost:
```bash
bchd --rpcuser=your_user --rpcpass=your_password --grpclisten=127.0.0.1
```

By default it will run on port 8335 on mainnet (18335 on testnet3, testnet4, chipnet and regtest,
18557 on simnet). Only one address is served: if `--grpclisten` is given more than once, only the
first is used. If you wish to change the port you can do so:

```bash
bchd --grpclisten=127.0.0.1:443
```

To bind to all interfaces and allow anyone to connect use:
```bash
bchd --grpclisten=0.0.0.0
```

The gRPC server always uses TLS; `--notls` does not apply to it. By default BCHD's self signed cert,
`rpc.cert` and `rpc.key` in BCHD's home directory (`~/.bchd` on Linux, `~/Library/Application Support/Bchd`
on macOS, `%LOCALAPPDATA%\Bchd` on Windows), will be used. BCHD creates them on first start, but not when
run with `--notls`, so they must then already exist. If you wish to use an actual TLS certificate signed
by a valid CA then you can use the following options:

```bash
bchd  --grpclisten=0.0.0.0 --rpccert=/path/to/your/cert --rpckey=/path/to/your/key
```

To add authentication to the server use:
```bash
bchd --grpclisten=127.0.0.1 --grpcauthtoken=your_token_here
```

The authentication token will need to be sent by the client with each request as part of the context metadata. 
The key is `AuthenticationToken`. For example in Go:
```go
md := metadata.Pairs("AuthenticationToken", "your_token_here")
ctx := metadata.NewOutgoingContext(context.Background(), md)

// Make the RPC
response, err := client.SomeRPC(ctx, someRequest)
```

Clients may hold at most 100 subscriptions at once, over all the subscription calls, and a
call over the limit fails with `ResourceExhausted`. Without `--grpcauthtoken`, one IPv4 address,
or one IPv6 /56, may hold at most a quarter of them, so one such client cannot take them all;
a client with several addresses can still hold more. Clients at loopback, private or link-local
addresses, such as a proxy in front of the server, share only the overall limit. A public server
with more subscribers can raise it:

```bash
bchd --grpclisten=0.0.0.0 --grpcmaxsubscriptions=1000
```

A subscription's transaction filter may hold at most 100,000 entries, an address, outpoint or
token ID counting once and a data element once for each 20 bytes, and a request that takes a
filter past that fails with `ResourceExhausted`. A server for wallets that watch more can raise
it with `--grpcmaxfilterentries`.

At most 16 other calls are in progress at once, from reading the request until the reply is
ready to send. Up to 64 more wait for a place, and a call beyond those fails with
`ResourceExhausted`. A public server with many clients can raise the limit:

```bash
bchd --grpclisten=0.0.0.0 --grpcmaxconcurrentcalls=64
```

While the replies being sent hold more than 512 MiB together, each counting its whole message
and at least 64 KiB, a reply whose client has taken no 64 KiB part of it in the last 2 seconds
is reset, those stalled longest first, and the connection of a client that takes none of the
reset either is closed. A stream whose client takes at least 32 KiB a second, a 64 KiB part
every 2 seconds, is never reset for room, so replies read that fast may hold more; a slower
stream can be reset while the replies in flight hold more than 512 MiB.

None of these limits has an unlimited setting. A limit of 0 refuses everything it covers:
`--grpcmaxsubscriptions=0` refuses every subscription, `--grpcmaxfilterentries=0` every filter
entry and `--grpcmaxconcurrentcalls=0` every call other than subscriptions.

Finally you don't need to use indexes to use the gRPC API but it's recommended so
you have access to all API calls. This obviously means you should not run in either
`--prune` mode or `--fastsync` mode. To use the indexes run with:

```bash
bchd --grpclisten=0.0.0.0 --txindex --addrindex
```

`GetSlpTokenMetadata`, `GetSlpTrustedValidation`, `CheckSlpTransaction` and the
`include_token_metadata` request option also need `--slpindex`, and `GetSlpGraphSearch` needs
`--slpgraphsearch`, which in turn needs both `--txindex` and `--slpindex`. `GetBlockFilter` needs
the committed filter index, which is on unless `--nocfilters` or `--fastsync` is set.
`GetBcmrIdentity` needs `--bcmrindex`, which `GetBlockchainInfo`'s `bcmr_index` reports. A call
whose index is off fails with `Unavailable`.

`ScanTxOutSet`, the gRPC form of JSON-RPC `scantxoutset`, needs `--scantxoutset` and is off by
default. Because its caller names the scripts it scans for, it answers only loopback callers unless
`--scantxoutsetallowip` names IP addresses, one per option (no CIDR ranges or wildcards). Those
addresses replace loopback rather than add to it, so name `127.0.0.1` and `::1` too to keep local
callers. The node warns at startup when it is enabled while the RPC or gRPC server listens beyond loopback.
It shares its one-scan-at-a-time state with the JSON-RPC method and logs nothing of the request or
the outputs found. A call that is off or not allowed fails with `FailedPrecondition`, and one
made while a fast sync is still downloading the unspent output set fails with `Unavailable`. Blocks
can connect while the scan runs: the heights, ticks and confirmations of its result are those at the
tip it gives in `best_height`, `best_ticks` and `best_block_hash`.

The REST gateway in `bchrpc/proxy` does not offer `ScanTxOutSet`: every call it relays comes from the
address of the gateway, usually loopback, so the allowlist could not tell its callers apart. For the
same reason bchd refuses a `ScanTxOutSet` call that carries an `X-Forwarded-For` or `Forwarded`
header. Do not put a proxy that sets neither in front of a gRPC server with `--scantxoutset`. JSON-RPC
has no such check: behind a reverse proxy it sees every caller as the proxy, usually loopback, so let
the proxy refuse `scantxoutset` or leave `--scantxoutset` off.

A web page can call the gRPC server through gRPC-Web from the browser it is open in, and so from
loopback on the machine of the node. bchd therefore refuses `ScanTxOutSet` over gRPC-Web, and any
`ScanTxOutSet` call with an `Origin` header.
