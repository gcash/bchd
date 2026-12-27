# Simplified Header Verification

[CHIP-2026-02](https://gitlab.com/0353F40E/mmr), Simplified Header
Verification (SHV), lets a light wallet check that a block header is in the
main chain without storing every header.  The wallet keeps a Merkle Mountain
Range (MMR) accumulator over the block hashes, about 20 hashes for the whole
chain, and asks a node for a short proof when it needs to check a header.  SHV
covers headers only, so BIP37 and Neutrino wallets use it the same way.  It
needs no consensus change.

bchd serves SHV proofs by default.  `--noshv` turns it off.

## The index

At startup bchd builds an MMR over the hashes of the main chain's blocks, from
genesis to the tip, from the block index, and keeps it in step as blocks are
connected and disconnected, so reorganizations are followed.  It keeps only
the MMR's internal nodes, n - popcount(n) hashes of 32 bytes for n blocks,
about 30 MB in memory for 930,000 blocks; the block hashes themselves are read
from the block index.  The block index holds every header from genesis also
with `--prune` and `--fastsync`, so both work with SHV.  The headers fast sync
adds are taken in at the next connected block.  If the index can't be built at
startup, bchd logs an error and runs without SHV.

The root of the MMR over n block hashes is Bitcoin's Merkle root over the same
hashes, which is the root Electrum servers give for a `cp_height` of n - 1.
Heights start at zero, so the commitment at height h has h + 1 blocks.

## P2P

A node with SHV advertises `NODE_SHV`, service bit 9, which bchd's `wire`
package names `SFNodeSHV`.  The bit was the never used `SFNodeXThinner`, which
remains as a deprecated alias.

A `getshv` message is a compact size count of requests, up to 100, followed
by the requests.  Each request is, in order:

1. A type byte.  Bit 0 asks for a proof to the root of the commitment, rather
   than to the peak of the block's mountain.  Bit 1 set selects the block by
   its hash, and clear selects it by height.  Bits 2 to 7 are reserved.
2. The commitment height, a compact size.
3. The block: its 32-byte hash when bit 1 is set, and otherwise its height,
   a compact size.

Hashes are in internal byte order.

One `shv` message answers one `getshv` message, with one entry per
request, in the same order, generated against a single snapshot of the
main chain.  The answer is not split across messages.  It is a compact size
count of entries followed by the entries.  A `getshv` message with no
requests gets an `shv` message with no entries, and so does one that bchd
can't answer at the moment, as while its index fails to follow the chain.
Each entry starts with a common prefix (the echoed type byte, a status byte,
and the echoed commitment height as a compact size), followed by the fields
for its status:

* 0, found.  Continues with the block height (compact size, echoed or
  resolved), the 32-byte commitment hash (the main chain's block hash at the
  commitment height), the 80-byte header, a compact size count of sibling
  hashes followed by the 32-byte sibling hashes from the bottom up, and the
  32-byte target peak or root, in that order.  A proof has at most 64
  siblings (`MaxSHVProofLength`).
* 1, not found (by-hash requests only).  Continues with the 32-byte commitment
  hash.
* 2, above the commitment.  Continues with the block height (compact size) and
  the 32-byte commitment hash.
* 3, commitment above the tip.  No additional fields.
* 4, reserved type.  No additional fields.

A proof is checked by climbing from the block hash.  At each level, bit i of
the block height (counting from bit 0 at the bottom) gives the sibling's
side: when it is set the sibling is on the left and the parent is the double
SHA-256 of the sibling followed by the current hash, and when it is clear the
sibling is on the right and the parent is the double SHA-256 of the current
hash followed by the sibling.  A proof to the peak has one sibling for each
level of the block's mountain, none when the block is a peak by itself.  A
proof to the root of a commitment of n blocks has bit_width(n - 1) siblings;
where the current hash has no right neighbor at the end of a level, its
sibling is the current hash itself, as in Bitcoin's Merkle trees.

Statuses are assigned in precedence order: reserved type bits (4), commitment
above the tip (3), by-height block above the commitment (2), by-hash block not
on the main chain (1), by-hash block above the commitment (2), and found (0).
A status above 4 is not a valid entry.  A `getshv` message of more than 100
requests gets one `shv` message with no entries and, as in Bitcoin Cash Node,
adds 20 to the peer's ban score.  A node without SHV ignores `getshv`.

## RPC

`getshv "root"|"peak" commitment_height block_height_or_hash` accepts either a
block height or a 64-character hex block hash and returns `branch`, `header`,
`blockheight`, `root` or `peak`, and `commitmenthash`; see the
[JSON-RPC reference](json_rpc_api.md#getshv) for its errors.  Verbose `getblock`
and `getblockheader` give `shvroot`, the root of the commitment at the block's
height, for main-chain blocks when SHV is on.

## Verifying proofs in Go

The `github.com/gcash/bchd/shv` package holds the MMR the node keeps and the
`Accumulator` a wallet keeps.  An accumulator extends with new block hashes,
gives its root, verifies proofs to a peak or to the root, and can be
bootstrapped from the proof to the root of the commitment's last block, which
passes every peak; its root must then be checked against a root the wallet
trusts.  Proofs to a root, and bootstrapping, refuse a left sibling equal to
the hash it is merged with and require an unpaired right-edge node's right
sibling to equal it, preventing duplicated-subtree and truncated-count
forgery (CVE-2012-2459).
