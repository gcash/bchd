// Copyright (c) 2026 The bchd developers
// Use of this source code is governed by an ISC
// license that can be found in the LICENSE file.

package blockchain

import (
	"path/filepath"
	"testing"

	"github.com/gcash/bchd/chaincfg"
	"github.com/gcash/bchd/chaincfg/chainhash"
	"github.com/gcash/bchd/database"
	"github.com/gcash/bchd/txscript"
	"github.com/gcash/bchutil"
)

// TestPruneWindowTicks ensures a pruned node keeps the blocks less than
// prune depth * 600 ticks below the tip, the newest block at least that deep
// included, serves blocks from that block on and headers below it, and
// flushes the utxo set before its last flush leaves that window.  The prune
// depth is 3, so the window is 3 blocks before the upgrade to 1-minute blocks
// and 30 blocks after it.  CHIP-2025-03 sets the NODE_NETWORK_LIMITED and
// prune window to 288 * 600 ticks.
func TestPruneWindowTicks(t *testing.T) {
	// Blocks are a minute apart from 1700000000, so with the activation
	// time below block 20 is the activation block and block 21 the first
	// 1-minute block.
	tests := []struct {
		name       string
		activation uint64
		keep       map[int32]int32 // tip height -> deepest kept height
	}{
		{"never active", upgrade2027Never, map[int32]int32{
			2: 0, 3: 0, 4: 1, 20: 17, 30: 27, 150: 147,
		}},
		{"active", 1700000000 + 60*14, map[int32]int32{
			2: 0, 3: 0, 4: 1, 20: 17, 21: 17, 25: 17, 30: 18,
			50: 20, 51: 21, 150: 120,
		}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			params := chaincfg.RegressionNetParams
			params.Upgrade2027ActivationTime = test.activation
			db, err := database.Create("ffldb",
				filepath.Join(t.TempDir(), "db"), params.Net)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			chain, err := New(&Config{
				DB:                 db,
				ChainParams:        &params,
				TimeSource:         NewMedianTime(),
				SigCache:           txscript.NewSigCache(10),
				UtxoCacheMaxSize:   250 * 1024 * 1024,
				ExcessiveBlockSize: LegacyMaxBlockSize,
				Prune:              true,
				PruneDepth:         3,
			})
			if err != nil {
				t.Fatal(err)
			}

			blocks := []*bchutil.Block{bchutil.NewBlock(params.GenesisBlock)}
			for h := int32(1); h <= 150; h++ {
				block := procTestBlock(t, blocks[h-1].MsgBlock(), h-1,
					childSubsidy(chain, blocks[h-1]),
					params.PowLimitBits, nil)
				if _, _, err := chain.ProcessBlock(block, BFNone); err != nil {
					t.Fatalf("block %d: %v", h, err)
				}
				blocks = append(blocks, block)
				checkPruneWindow(t, chain, blocks, test.keep)
			}

			n := chain.index.LookupNode(blocks[20].Hash())
			active := n.nextInterval == 60 && n.parent.nextInterval == 600
			if active != (test.activation != upgrade2027Never) {
				t.Fatalf("block 20 activation block %v", active)
			}
		})
	}
}

// checkPruneWindow checks the prune height, the kept block data and spend
// journals, the served blocks and headers, and the last utxo flush of a pruned chain against the deepest block keep
// says it keeps at the tip height, if listed.
func checkPruneWindow(t *testing.T, chain *BlockChain, blocks []*bchutil.Block,
	keep map[int32]int32) {

	t.Helper()
	tip := chain.bestChain.Tip()

	// The last flush is never on or below the deepest kept block, so the
	// spend journals needed to recover from it are kept.
	if kept := chain.bestChain.NodeByTickDepth(chain.pruneTicks()); kept != nil {
		flushed := chain.bestChain.FindFork(
			chain.index.LookupNode(&chain.utxoCache.lastFlushHash))
		if flushed.height <= kept.height {
			t.Fatalf("tip %d: last flush at %d, at or below the "+
				"deepest kept block %d", tip.height, flushed.height,
				kept.height)
		}
	}

	want, ok := keep[tip.height]
	if !ok {
		return
	}
	var pruneHeight uint32
	err := chain.db.View(func(tx database.Tx) error {
		pruneHeight = dbFetchPruneHeight(tx)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if pruneHeight != uint32(want) {
		t.Fatalf("tip %d: prune height %d, want %d", tip.height,
			pruneHeight, want)
	}

	// The block data and spend journal of the deepest kept block stay and
	// the spend journal below it goes.  Block data goes by whole block
	// file, so the test chain, which fits in one file, keeps all of it.
	err = chain.db.View(func(tx database.Tx) error {
		for _, h := range []int32{want, tip.height} {
			if _, err := tx.FetchBlock(blocks[h].Hash()); err != nil {
				t.Errorf("tip %d: block %d: %v", tip.height, h, err)
			}
		}
		if want == 0 {
			return nil
		}
		spend := tx.Metadata().Bucket(spendJournalBucketName)
		if spend.Get(blocks[want].Hash()[:]) == nil {
			t.Errorf("tip %d: no spend journal for the deepest kept "+
				"block %d", tip.height, want)
		}
		if spend.Get(blocks[want-1].Hash()[:]) != nil {
			t.Errorf("tip %d: spend journal for %d below the window "+
				"kept", tip.height, want-1)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if t.Failed() {
		t.FailNow()
	}

	// Blocks are served after a locator block in the window and not after
	// one below it, while headers are served after both.
	locate := func(h int32) ([]chainhash.Hash, []chainhash.Hash) {
		locator := BlockLocator{blocks[h].Hash()}
		hashes := chain.LocateBlocks(locator, &chainhash.Hash{}, 500)
		var headers []chainhash.Hash
		for _, hdr := range chain.LocateHeaders(locator, &chainhash.Hash{}) {
			headers = append(headers, hdr.BlockHash())
		}
		return hashes, headers
	}
	hashes, headers := locate(want)
	if want < tip.height && (len(hashes) == 0 || hashes[0] != *blocks[want+1].Hash() ||
		len(headers) == 0) {

		t.Fatalf("tip %d: locator at the deepest kept block %d got %d "+
			"blocks and %d headers", tip.height, want, len(hashes),
			len(headers))
	}
	if want > 0 {
		hashes, headers = locate(want - 1)
		if len(hashes) != 0 || len(headers) == 0 {
			t.Fatalf("tip %d: locator below the window at %d got %d "+
				"blocks and %d headers, want none and some",
				tip.height, want-1, len(hashes), len(headers))
		}
	}
}

// TestPruneHeightNeverLowered ensures the prune height stays, and no block below
// it is offered, when a pruned node upgrades after the activation: its window
// then holds more blocks than it kept.
func TestPruneHeightNeverLowered(t *testing.T) {
	prune := func(c *Config) { c.Prune, c.PruneDepth = true, 3 }
	p := newParkingTest(t, upgrade2027Never, 40, prune)
	before, err := p.chain.PruneHeight()
	if err != nil || before != 37 {
		t.Fatalf("prune height %d, %v, want 37", before, err)
	}

	p.asOldRelease(func() {})
	p.updateMetadata(func(meta database.Bucket) error {
		if err := meta.Delete(upgrade2027TipKeyName); err != nil {
			return err
		}
		return meta.Delete(upgrade2027TimeKeyName)
	})
	p.params.Upgrade2027ActivationTime = uint64(
		p.node(p.main[14]).CalcPastMedianTime().Unix())
	p.reopen(prune)
	if keep := p.chain.bestChain.NodeByTickDepth(p.chain.pruneTicks()); keep.height >= before {
		t.Fatalf("the window starts at %d, not below %d", keep.height, before)
	}
	after, err := p.chain.PruneHeight()
	if err != nil || after != before {
		t.Fatalf("prune height %d after the upgrade, %v, want %d", after,
			err, before)
	}
	requireOffered := func(what string) {
		t.Helper()
		for height, want := range map[int32]int{before - 1: 0, before: 3} {
			hashes := p.chain.LocateBlocks(BlockLocator{
				p.main[height].Hash()}, &chainhash.Hash{}, 500)
			if len(hashes) != want {
				t.Errorf("%s: %d blocks offered after block %d, want %d",
					what, len(hashes), height, want)
			}
		}
	}
	requireOffered("after the upgrade")

	// The blocks are still gone when the node stops pruning.
	p.reopen(nil)
	requireOffered("without pruning")
}

// TestFastSyncPruneHeight ensures a fast sync stores the block after its
// checkpoint as the prune height, so the node doesn't offer peers the blocks up
// to the checkpoint, which it never downloads, also once it runs without fast
// sync, and that a higher prune height is kept.  A fast-synced node offered them
// in answer to getblocks.
func TestFastSyncPruneHeight(t *testing.T) {
	p := newParkingTest(t, upgrade2027Never, 40, nil)
	requireOffered := func(what string, after map[int32]int) {
		t.Helper()
		for height, want := range after {
			hashes := p.chain.LocateBlocks(BlockLocator{
				p.main[height].Hash()}, &chainhash.Hash{}, 500)
			if len(hashes) != want {
				t.Errorf("%s: %d blocks offered after block %d, want %d",
					what, len(hashes), height, want)
			}
		}
	}
	requireOffered("before", map[int32]int{19: 21})

	if err := p.chain.storeFastSyncPruneHeight(20); err != nil {
		t.Fatal(err)
	}
	requireOffered("fast sync", map[int32]int{20: 0, 21: 19})
	p.reopen(nil)
	requireOffered("without fast sync", map[int32]int{20: 0, 21: 19})

	// An earlier prune height that is higher is kept.
	if err := p.chain.storeFastSyncPruneHeight(10); err != nil {
		t.Fatal(err)
	}
	if height, err := p.chain.PruneHeight(); err != nil || height != 21 {
		t.Fatalf("prune height %d, %v, want 21", height, err)
	}
}

// TestFastSyncedPruneHeight ensures a node that finished a fast sync before it
// stored a prune height for one stores the lowest block it has as its prune
// height when it starts, so it doesn't offer peers the blocks below it, and
// that a node with every block, or one that was never pruned or fast synced,
// stores none.
func TestFastSyncedPruneHeight(t *testing.T) {
	for _, missing := range []int32{0, 1, 20, 39} {
		for _, pruned := range []bool{false, true} {
			p := newParkingTest(t, upgrade2027Never, 40, nil)

			// The blocks a fast sync skipped were never stored.
			err := p.db.Update(func(dbTx database.Tx) error {
				blockIdx := dbTx.Metadata().Bucket([]byte("ffldb-blockidx"))
				for h := int32(1); h <= missing; h++ {
					if err := blockIdx.Delete(p.main[h].Hash()[:]); err != nil {
						return err
					}
				}
				if pruned {
					return dbPutBlockchainType(dbTx,
						prunedBlockchainEntryValue)
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			p.reopen(nil)

			want := int32(0)
			if pruned && missing > 0 {
				want = missing + 1
			}
			height, err := p.chain.PruneHeight()
			if err != nil || height != want {
				t.Errorf("%d missing, pruned %v: prune height %d, %v, "+
					"want %d", missing, pruned, height, err, want)
			}
			if want == 0 {
				continue
			}
			for _, h := range []int32{missing - 1, missing} {
				if h < 1 {
					continue
				}
				hashes := p.chain.LocateBlocks(BlockLocator{
					p.main[h].Hash()}, &chainhash.Hash{}, 500)
				if len(hashes) != 0 {
					t.Errorf("%d missing: %d blocks offered after "+
						"block %d", missing, len(hashes), h)
				}
			}
			hashes := p.chain.LocateBlocks(BlockLocator{
				p.main[missing+1].Hash()}, &chainhash.Hash{}, 500)
			if want := 40 - int(missing) - 1; len(hashes) != want {
				t.Errorf("%d missing: %d blocks offered after block %d, "+
					"want %d", missing, len(hashes), missing+1, want)
			}
		}
	}
}

// TestActivationNodeCacheSkipsTemplate ensures the activation block of a
// template, whose node is its own and not in the block index, isn't cached in
// place of a block of the chain.
func TestActivationNodeCacheSkipsTemplate(t *testing.T) {
	// Blocks are a minute apart from 1700000000, so block 20 is the
	// activation block.
	p := newParkingTest(t, 1700000000+60*14, 19, nil)
	tip := p.node(p.main[19])
	next := procTestBlock(t, p.main[19].MsgBlock(), 19,
		childSubsidy(p.chain, p.main[19]), p.params.PowLimitBits, nil)
	header := next.MsgBlock().Header
	template := newBlockNode(&header, tip, p.chain.upgrade2027ActivationTime)
	if got := p.chain.upgrade2027ActivationNode(template); got != template {
		t.Fatalf("activation node %v, want the template's", got)
	}
	if cached := p.chain.upgrade2027Node.Load(); cached == template {
		t.Fatal("the template's node is cached")
	}

	// Once the block is connected, its own node is found and cached.
	if _, _, err := p.chain.ProcessBlock(next, BFNone); err != nil {
		t.Fatal(err)
	}
	node := p.node(next)
	if got := p.chain.upgrade2027ActivationNode(node); got != node {
		t.Fatalf("activation node %v, want block 20's", got)
	}
	if cached := p.chain.upgrade2027Node.Load(); cached != node {
		t.Fatal("block 20's node isn't cached")
	}
}
