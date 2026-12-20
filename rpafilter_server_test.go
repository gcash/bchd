// Copyright (c) 2026 The bchd developers
// Use of this source code is governed by an ISC
// license that can be found in the LICENSE file.

package main

import (
	"bytes"
	"path/filepath"
	"testing"
	"time"

	"github.com/gcash/bchd/blockchain"
	"github.com/gcash/bchd/chaincfg"
	"github.com/gcash/bchd/chaincfg/chainhash"
	"github.com/gcash/bchd/database"
	"github.com/gcash/bchd/mempool"
	"github.com/gcash/bchd/txscript"
	"github.com/gcash/bchd/wire"
	"github.com/gcash/bchlog"
	"github.com/gcash/bchutil"
	"github.com/gcash/bchutil/gcs/builder"
)

// TestRPAFilterIndexPrunedDB ensures a datadir that was pruned before (with
// block 1's spend journal removed) starts cleanly without --prune or
// --fastsync, leaving the input prefix filter index disabled instead of
// failing catch-up inside blockchain.New.
func TestRPAFilterIndexPrunedDB(t *testing.T) {
	params := &chaincfg.RegressionNetParams
	dir := t.TempDir()
	db, err := database.Create("ffldb", filepath.Join(dir, "db"), params.Net)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })

	pruned, err := blockchain.New(&blockchain.Config{
		DB:                 db,
		ChainParams:        params,
		TimeSource:         blockchain.NewMedianTime(),
		UtxoCacheMaxSize:   16 * 1024 * 1024,
		ExcessiveBlockSize: 32000000,
		Prune:              true,
		PruneDepth:         1,
	})
	if err != nil {
		t.Fatal(err)
	}
	for range 5 {
		blk := solvedBlock(t, pruned, 0, nil)
		isMain, isOrphan, err := pruned.ProcessBlock(blk, blockchain.BFNone)
		if err != nil || !isMain || isOrphan {
			t.Fatalf("ProcessBlock: main=%v orphan=%v err=%v", isMain, isOrphan, err)
		}
	}
	pruneHeight, err := pruned.PruneHeight()
	if err != nil || pruneHeight <= 1 {
		t.Fatalf("PruneHeight: got (%d, %v), want > 1", pruneHeight, err)
	}
	if err := pruned.FlushCachedState(blockchain.FlushRequired); err != nil {
		t.Fatal(err)
	}

	isPruned, err := blockchain.IsPrunedDB(db)
	if err != nil || !isPruned {
		t.Fatalf("IsPrunedDB: got (%v, %v), want (true, nil)", isPruned, err)
	}

	useTestConfig(t, &config{
		DataDir:             dir,
		DisableListen:       true,
		DisableRPC:          true,
		BanThreshold:        defaultBanThreshold,
		ExcessiveBlockSize:  32000000,
		UtxoCacheMaxSizeMiB: 16,
		MaxPeers:            defaultMaxPeers,
	})
	s, err := newServer(nil, nil, nil, db, params, nil)
	if err != nil {
		t.Fatalf("newServer on previously pruned DB failed: %v", err)
	}
	if !s.chain.IsPruned() {
		t.Fatal("expected reopened chain to report IsPruned()")
	}
	if s.rpaFilterIndex != nil || s.filterIndexFor(wire.GCSFilterInputPrefix) != nil {
		t.Fatal("expected input prefix filter index to be disabled on previously pruned DB")
	}
}

// TestMempoolRPAFilter verifies empty mempool encoding, caching by mempool
// change count, and invalidation when a new transaction enters the pool.
func TestMempoolRPAFilter(t *testing.T) {
	params := &chaincfg.RegressionNetParams
	chain, _ := newTestChainDB(t)
	mempool.UseLogger(bchlog.Disabled)
	t.Cleanup(func() { mempool.UseLogger(txmpLog) })
	pool := mempool.New(&mempool.Config{
		Policy: mempool.Policy{
			AcceptNonStd:    true,
			MaxOrphanTxs:    10,
			MaxOrphanTxSize: 10000,
			LimitSigChecks:  true,
			MinRelayTxFee:   bchutil.Amount(1000),
			MaxTxVersion:    2,
		},
		ChainParams:            params,
		FetchUtxoView:          chain.FetchUtxoView,
		FetchUtxoEntryUncached: chain.FetchUtxoEntryUncached,
		BestHeight:             func() int32 { return chain.BestSnapshot().Height },
		MedianTimePast:         func() time.Time { return chain.BestSnapshot().MedianTime },
		CalcSequenceLock: func(tx *bchutil.Tx, view *blockchain.UtxoViewpoint) (*blockchain.SequenceLock, error) {
			return chain.CalcSequenceLock(tx, view, true)
		},
		IsDeploymentActive: chain.IsDeploymentActive,
		SigCache:           txscript.NewSigCache(10),
		HashCache:          txscript.NewHashCache(10),
	})
	s := &server{txMemPool: pool}

	empty, err := s.mempoolRPAFilter()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(empty, []byte{0}) {
		t.Fatalf("empty mempool RPA filter got %x, want 00", empty)
	}

	// Second call hits cache without rebuilding.
	cached, err := s.mempoolRPAFilter()
	if err != nil || !bytes.Equal(cached, empty) {
		t.Fatalf("cached empty filter got %x, %v; want 00", cached, err)
	}

	// Mine a coinbase spending tx with OP_TRUE output, mature it, and admit
	// a spending tx into the mempool so mempoolRPAFilter invalidates and
	// encodes its input prefix.
	opTrue, err := txscript.NewScriptBuilder().AddOp(txscript.OP_TRUE).Script()
	if err != nil {
		t.Fatal(err)
	}
	blk := solvedBlockWith(t, chain, func(msg *wire.MsgBlock) {
		msg.Transactions[0].TxOut[0].PkScript = opTrue
	})
	if _, _, err := chain.ProcessBlock(blk, blockchain.BFNone); err != nil {
		t.Fatal(err)
	}
	for range params.CoinbaseMaturity {
		b := solvedBlock(t, chain, 0, nil)
		if _, _, err := chain.ProcessBlock(b, blockchain.BFNone); err != nil {
			t.Fatal(err)
		}
	}
	coinbase := blk.MsgBlock().Transactions[0]
	spend := wire.NewMsgTx(2)
	spend.AddTxIn(wire.NewTxIn(wire.NewOutPoint(&chainhash.Hash{}, 0), nil))
	spend.TxIn[0].PreviousOutPoint.Hash = coinbase.TxHash()
	spend.AddTxOut(wire.NewTxOut(coinbase.TxOut[0].Value-1000, opTrue, wire.TokenData{}))
	spend.AddTxOut(wire.NewTxOut(0, append([]byte{txscript.OP_RETURN, 0x10}, make([]byte, 16)...), wire.TokenData{}))
	if _, err := pool.ProcessTransaction(bchutil.NewTx(spend), false, 0); err != nil {
		t.Fatal(err)
	}

	got, err := s.mempoolRPAFilter()
	if err != nil {
		t.Fatal(err)
	}
	want, err := builder.EncodeRPAFilter(builder.RPAValues([]*wire.MsgTx{spend}))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("mempool RPA filter got %x, want %x", got, want)
	}
	values, err := builder.DecodeRPAFilter(got)
	if err != nil || !builder.RPAFilterMatch(values, builder.RPAInputValue(spend.TxIn[0]), 16) {
		t.Fatalf("mempool RPA filter does not match admitted tx input: %v", err)
	}
}
