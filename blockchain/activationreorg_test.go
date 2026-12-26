// Copyright (c) 2026 The bchd developers
// Use of this source code is governed by an ISC
// license that can be found in the LICENSE file.

package blockchain

import (
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/gcash/bchd/chaincfg"
	"github.com/gcash/bchd/database"
	"github.com/gcash/bchd/txscript"
	"github.com/gcash/bchd/wire"
	"github.com/gcash/bchutil"
)

// activationReorgChain returns a new chain on the passed parameters.  Parking
// is off, so that the chain with the most work is the best one.
func activationReorgChain(t *testing.T, params *chaincfg.Params) *BlockChain {
	t.Helper()
	db, err := database.Create("ffldb", filepath.Join(t.TempDir(), "db"),
		params.Net)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	chain, err := New(&Config{
		DB:                 db,
		ChainParams:        params,
		TimeSource:         NewMedianTime(),
		SigCache:           txscript.NewSigCache(1000),
		UtxoCacheMaxSize:   1 << 20,
		ExcessiveBlockSize: 1000000,
		NoParkDeepReorg:    true,
	})
	if err != nil {
		t.Fatal(err)
	}
	return chain
}

// TestReorgAcrossActivationHeights reorganizes, with every check of
// ProcessBlock, between two branches that activate the upgrade to 1-minute
// blocks at different heights: branch A with block 21, and branch B, whose
// block 21 has an earlier time, with block 22.  The block at height 22 thus has
// 60 ticks on branch A and 600 on branch B, which decides its bits, its subsidy
// and whether it may spend outputs of block 21.
//
//	... -> 20 -> a21 (H_a) -> a22 -> a23 -> ... -> a41
//	         \-> b21 -> b22 (H_a) -> b23
//	                \-> bad22 (pays 1 satoshi too much)
//
// In units of the work of a 600-tick block on schedule, a 60-tick block on
// schedule has 0.1.  b21 has 1, b22 has 1.78 and b23 has 0.16, as the parents of
// the last two are ahead of schedule.  So b22 moves the chain to branch B, with
// 2.78 since the fork against the 1.1 of a22, and a41 moves it back, with 3.0
// against the 2.94 of b23.  Two more branches fork off after a29, whose block 30
// spends an output of block 21 a block too early.
func TestReorgAcrossActivationHeights(t *testing.T) {
	const (
		anchorBits = 0x1f07ffff
		coin       = bchutil.SatoshiPerBitcoin
	)
	genesis := chaincfg.RegressionNetParams.GenesisBlock.Header.Timestamp.Unix()

	params := ablaSeamParams(false)
	params.CSVHeight = 1
	params.CoinbaseMaturity = 1
	params.NoDifficultyAdjustment = false
	params.AsertDifficultyAnchorHeight = 0
	params.AsertDifficultyAnchorParentTimestamp = genesis - 600
	params.AsertDifficultyAnchorBits = anchorBits
	params.AsertDifficultyHalflife = 3600

	// Block h is at genesis+600*h up to the fork, so the median time past
	// of block 20 is the time of block 15, and that of a21 is this time.
	params.Upgrade2027ActivationTime = uint64(genesis + 600*16)
	chain := activationReorgChain(t, params)

	solver := &ruleTestMiner{t: t}
	build := func(prev *bchutil.Block, blockTime int64, bits uint32,
		value int64, txs ...*wire.MsgTx) *bchutil.Block {

		t.Helper()
		height := prev.Height() + 1
		cbScript, err := txscript.NewScriptBuilder().AddInt64(
			int64(height)).AddInt64(blockTime).Script()
		if err != nil {
			t.Fatal(err)
		}
		cb := ruleTestSpend(wire.OutPoint{Index: wire.MaxPrevOutIndex},
			value, 0)
		cb.TxIn[0].SignatureScript = cbScript
		slices.SortFunc(txs, func(a, b *wire.MsgTx) int {
			ha, hb := a.TxHash(), b.TxHash()
			return ha.Compare(&hb)
		})
		return solver.solve(&wire.MsgBlock{
			Header: wire.BlockHeader{
				Version:   4,
				PrevBlock: *prev.Hash(),
				Timestamp: time.Unix(blockTime, 0),
				Bits:      bits,
			},
			Transactions: append([]*wire.MsgTx{cb}, txs...),
		}, height)
	}
	accept := func(chain *BlockChain, block *bchutil.Block, wantMain bool) {
		t.Helper()
		isMain, isOrphan, err := chain.ProcessBlock(block, BFNone)
		if err != nil || isOrphan || isMain != wantMain {
			t.Fatalf("block at height %d: main chain %v, orphan %v, "+
				"error %v, want main chain %v", block.Height(),
				isMain, isOrphan, err, wantMain)
		}
	}
	reject := func(block *bchutil.Block, code ErrorCode) {
		t.Helper()
		_, _, err := chain.ProcessBlock(block, BFNone)
		requireRuleError(t, err, code)
	}
	spendCoinbase := func(block *bchutil.Block, tag byte) *wire.MsgTx {
		cb := block.MsgBlock().Transactions[0]
		return ruleTestSpend(wire.OutPoint{Hash: cb.TxHash()},
			cb.TxOut[0].Value, tag)
	}

	// checkTip checks the tip and its place on the tick schedule, and that
	// the chain has the same unspent outputs and block size limit state as
	// a new chain that only ever saw the blocks of its branch.
	seen := make(map[wire.OutPoint]struct{})
	note := func(blocks ...*bchutil.Block) {
		for _, block := range blocks {
			for _, tx := range block.MsgBlock().Transactions {
				for i := range tx.TxOut {
					seen[wire.OutPoint{Hash: tx.TxHash(),
						Index: uint32(i)}] = struct{}{}
				}
			}
		}
	}
	checkTip := func(branch []*bchutil.Block, ticks int64, activation int32) {
		t.Helper()
		tip := branch[len(branch)-1]
		best := chain.BestSnapshot()
		if best.Hash != *tip.Hash() {
			t.Fatalf("tip %s at height %d, want %s at %d", best.Hash,
				best.Height, tip.Hash(), tip.Height())
		}
		if got, ok := best.TickSchedule.Active(); best.Ticks != ticks ||
			!ok || got != activation || best.NextBlockInterval != 60 {

			t.Fatalf("tip at tick %d, activation block %d (%v), next "+
				"interval %d, want tick %d, block %d, interval 60",
				best.Ticks, got, ok, best.NextBlockInterval, ticks,
				activation)
		}

		fresh := activationReorgChain(t, params)
		for _, block := range branch[1:] {
			accept(fresh, bchutil.NewBlock(block.MsgBlock()), true)
		}
		for outPoint := range seen {
			got, err := chain.FetchUtxoEntry(outPoint)
			if err != nil {
				t.Fatal(err)
			}
			want, err := fresh.FetchUtxoEntry(outPoint)
			if err != nil {
				t.Fatal(err)
			}
			gotSpent := got == nil || got.IsSpent()
			wantSpent := want == nil || want.IsSpent()
			if gotSpent != wantSpent || (!wantSpent &&
				(got.Amount() != want.Amount() ||
					got.BlockHeight() != want.BlockHeight())) {

				t.Fatalf("output %v: spent %v, want %v", outPoint,
					gotSpent, wantSpent)
			}
		}
		states := make([]ABLAState, 2)
		for i, c := range []*BlockChain{chain, fresh} {
			c.chainLock.Lock()
			state, err := c.ablaStateAfter(c.bestChain.Tip())
			c.chainLock.Unlock()
			if err != nil {
				t.Fatal(err)
			}
			states[i] = state
		}
		if states[0] != states[1] {
			t.Fatalf("ABLA state %+v, want %+v", states[0], states[1])
		}
	}

	main := []*bchutil.Block{bchutil.NewBlock(params.GenesisBlock)}
	main[0].SetHeight(0)
	for h := int64(1); h <= 20; h++ {
		block := build(main[h-1], genesis+600*h, anchorBits, 50*coin)
		accept(chain, block, true)
		main = append(main, block)
	}
	note(main...)

	// Block 21 of every branch makes the output that lockTx spends with a
	// relative lock of one unit, 600 ticks.
	fund := spendCoinbase(main[1], 1)
	lockTx := ruleTestSpend(wire.OutPoint{Hash: fund.TxHash()},
		fund.TxOut[0].Value, 2)
	lockTx.TxIn[0].Sequence = 1

	// Branch A.  Every block is on schedule, so a 600-tick block has the
	// anchor's target, 0x07ffff, and a 60-tick block ten times that,
	// 0x4ffff6.
	const bitsA60 = 0x1f4ffff6
	timeA := genesis + 600*21
	a := append(slices.Clone(main), build(main[20], timeA, anchorBits,
		50*coin, fund))
	accept(chain, a[21], true)

	// Block 22 is a 60-tick block here: with the bits or the subsidy of 600
	// ticks, or with a spend of an output of block 21, it is refused.
	reject(build(a[21], timeA+60, anchorBits, 5*coin),
		ErrUnexpectedDifficulty)
	reject(build(a[21], timeA+60, bitsA60, 50*coin), ErrBadCoinbaseValue)
	reject(build(a[21], timeA+60, bitsA60, 5*coin, lockTx),
		ErrUnfinalizedTx)
	reject(build(a[21], timeA+60, bitsA60, 5*coin,
		spendCoinbase(a[21], 3)), ErrImmatureSpend)
	a = append(a, build(a[21], timeA+60, bitsA60, 5*coin))
	accept(chain, a[22], true)
	note(a[21:]...)
	checkTip(a, 21*600+60, 21)

	// Block 21 of the other branches is a second before the activation
	// time, and so is its median time past.  Block 22 follows 1,200 seconds
	// later, the most without the minimum difficulty, and activates.
	//
	// The target of block 22 is that of a parent 5*600+1 seconds ahead of
	// schedule: 0x07ffff * 2^(-3001/3600).  The one of block 23 is
	// 10 * 0x07ffff * 2^(-2401/3600), as its parent is 4*600+1 ahead.
	const (
		bitsB22 = 0x1f047d4b
		bitsB23 = 0x1f3262b9
	)
	timeB := genesis + 600*16 - 1
	b := append(slices.Clone(main), build(main[20], timeB, anchorBits,
		50*coin, fund))
	bad22 := build(b[21], timeB+1200, bitsB22, 50*coin+1, lockTx)
	b = append(b, build(b[21], timeB+1200, bitsB22, 50*coin, lockTx,
		spendCoinbase(b[21], 3)))
	b = append(b, build(b[22], timeB+1260, bitsB23, 5*coin))
	note(b[21:]...)
	note(bad22)

	// The branch with the bad block has the most work, but fails once its
	// first block is connected, so the chain goes back to branch A.
	accept(chain, b[21], false)
	reject(bad22, ErrBadCoinbaseValue)
	checkTip(a, 21*600+60, 21)

	// The outputs of block 21 are 600 ticks old in block 22 here, so it may
	// spend them, and it pays the subsidy of 600 ticks.
	accept(chain, b[22], true)
	checkTip(b[:23], 22*600, 22)
	reject(build(b[22], timeB+1260, bitsB23, 50*coin), ErrBadCoinbaseValue)
	accept(chain, b[23], true)
	checkTip(b, 22*600+60, 22)

	// Extend branch A until it has more work.  The spends of outputs of
	// block 21 are valid from block 31 on, 10 blocks of 60 ticks later.
	extendA := func(branch []*bchutil.Block, txs ...*wire.MsgTx) *bchutil.Block {
		t.Helper()
		h := int64(len(branch))
		return build(branch[h-1], timeA+60*(h-21), bitsA60, 5*coin, txs...)
	}
	for h := 23; h <= 41; h++ {
		if h == 30 {
			// In block 30 the outputs are 9 blocks of 60 ticks old.
			// It is only connected once its branch has more work, and
			// then the chain stays on branch B.
			for _, early := range []struct {
				tx   *wire.MsgTx
				code ErrorCode
			}{
				{spendCoinbase(a[21], 3), ErrImmatureSpend},
				{lockTx, ErrUnfinalizedTx},
			} {
				bad := append(slices.Clone(a), extendA(a, early.tx))
				for len(bad) < 41 {
					accept(chain, last(bad), false)
					bad = append(bad, extendA(bad))
				}
				accept(chain, last(bad), false)
				reject(extendA(bad), early.code)
				note(bad[30:]...)
				checkTip(b, 22*600+60, 22)
			}
		}
		var txs []*wire.MsgTx
		if h == 31 {
			txs = append(txs, lockTx, spendCoinbase(a[21], 3))
		}
		block := extendA(a, txs...)
		a = append(a, block)
		note(block)
		accept(chain, block, h == 41)
	}
	checkTip(a, 21*600+20*60, 21)
}
