// Copyright (c) 2026 The bchd developers
// Use of this source code is governed by an ISC
// license that can be found in the LICENSE file.

package main

import (
	"path/filepath"
	"testing"

	"github.com/gcash/bchd/blockchain"
	"github.com/gcash/bchd/chaincfg"
	"github.com/gcash/bchd/database"
	"github.com/gcash/bchd/wire"
	"github.com/gcash/bchlog"
)

// TestScriptFilterIndexPrunedDB ensures a datadir that was pruned before (with
// block 1 deleted) starts cleanly without --prune or --fastsync, leaving the
// script filter index disabled instead of failing catch-up inside
// blockchain.New, and the committed and mempool filters disabled and not
// advertised.
func TestScriptFilterIndexPrunedDB(t *testing.T) {
	// Nothing sets up the log file when this test runs alone.
	oldChanLevel, oldIndxLevel := chanLog.Level(), indxLog.Level()
	chanLog.SetLevel(bchlog.LevelOff)
	indxLog.SetLevel(bchlog.LevelOff)
	t.Cleanup(func() {
		chanLog.SetLevel(oldChanLevel)
		indxLog.SetLevel(oldIndxLevel)
	})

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
	blk1, err := pruned.BlockByHeight(1)
	if err != nil {
		t.Fatal(err)
	}
	stxos, err := pruned.FetchSpendJournal(blk1)
	if err == nil && len(stxos) != 0 {
		t.Fatalf("expected block 1 spend journal to be pruned, got %d entries", len(stxos))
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
	if s.scriptFilterIndex != nil || s.filterIndexFor(wire.GCSFilterScripts) != nil {
		t.Fatal("expected script filter index to be disabled on previously pruned DB")
	}

	// The chain runs no index on a pruned database, so the committed
	// filters, which would stop at the block where the index last ran, and
	// the mempool filters, which need them, are neither kept nor advertised.
	if s.cfIndex != nil || s.filterIndexFor(wire.GCSFilterRegular) != nil {
		t.Fatal("expected committed filter index to be disabled on previously pruned DB")
	}
	if s.services&wire.SFNodeCF != 0 {
		t.Fatal("expected SFNodeCF not to be advertised on previously pruned DB")
	}
	if s.mpFilters != nil {
		t.Fatal("expected mempool filters to be disabled on previously pruned DB")
	}
}
