# Release Checklist

Before tagging a release, run the standard suite and the build-tagged
integration checks that CI does not run by default.

## 1. Standard unit, vet, and RPC tests

Run the repository check script, which vets every package, runs the unit test
suite, and runs the `rpctest` harness suite:

```sh
./goclean.sh
```

Run the `rpctest` suite again with the May 2027 1-minute block upgrade
activated in the past:

```sh
BCHD_RPCTEST_UPGRADE2027=past go test -tags rpctest ./integration/...
```

Confirm `TestSampleConfigEmbedded` passes (regenerating `bindata.go` with
`make bindata` if `sample-bchd.conf` changed) and that `doc.go` matches
`bchd -h`.

## 2. Cross-client interop tests against BCHN (`-tags interop`)

Build or point to a current Bitcoin Cash Node `bitcoind` binary with
CHIP-2025-03 support, then run the interop suite multiple times to verify
consensus, mining, header, and finalization parity across the activation seam
without flakiness. The test fails if `BCHN_BITCOIND` is not set, and `-v` shows
the activation block of each run:

```sh
BCHN_BITCOIND=/path/to/bitcoind go test -v -tags interop -count=5 -run TestBCHNInterop ./integration/
```

## 3. Tempnet / chain replay (`-tags replay`)

The replay test runs a dump of tempnet, the public test chain that forked off
chipnet to run 1-minute blocks, through `ProcessBlock`. Run it when consensus
code changed. It is only on the testing branch `one-minute-blocks-tempnet`, so
put that branch's commits on top of the release's head first:

```sh
BCHD_TEMPNET_DUMP=/path/to/bootstrap.dat go test -v -tags replay \
    -run TestReplayTempnet -timeout 0 ./blockchain/
```

The dump holds the blocks from genesis on, each as the network magic, its size
and the block. The test's comment names the variables for files of expected
hashes and ABLA states, which it checks too. Without `BCHD_TEMPNET_DUMP`, or on a
branch without the test, nothing is replayed: check that the output has
`--- PASS: TestReplayTempnet` and not `SKIP`.

## 4. Live network checks

Before publishing release binaries, verify on live networks:

- **Mainnet:** sync from an existing datadir, verify clean restart, UTXO flush,
  SHV index build, and `getblockchaininfo` / `getindexinfo` / gRPC responses.
- **Testnet4 & Chipnet:** sync across the 1-minute block activation boundary,
  verify `upgrade_status`, `getchaintips`, `getblocktemplate`, and pruned mode
  (`--prune`).
- **gRPC clients:** if `bchrpc/bchrpc.proto` changed, run `./bchrpc/regen.sh`
  (Go & OpenAPI) and regenerate `bchrpc/pb-js` and `bchrpc/pb-py` with
  `make protoc-js protoc-py`.
