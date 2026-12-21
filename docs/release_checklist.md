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
without flakiness:

```sh
BCHN_BITCOIND=/path/to/bitcoind go test -tags interop -count=5 -run TestBCHNInterop ./integration/
```

## 3. Tempnet / chain replay (`-tags replay`)

When validating a consensus upgrade against a captured chain dump (for example
the `one-minute-blocks-tempnet` branch and its tempnet/chipnet chain data), run
the replay test suite to verify every block across the activation seam:

```sh
go test -tags replay ./...
```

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
