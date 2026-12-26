// Copyright (c) 2026 The BCHD developers
// Use of this source code is governed by an ISC
// license that can be found in the LICENSE file.

package netsync

import (
	"testing"
	"time"

	"github.com/gcash/bchd/blockchain"
	"github.com/gcash/bchd/chaincfg/chainhash"
	"github.com/gcash/bchd/mempool"
	"github.com/gcash/bchd/txscript"
	"github.com/gcash/bchd/wire"
	"github.com/gcash/bchutil"
)

// announceRecorder is a PeerNotifier that counts the transactions announced.
type announceRecorder struct {
	nopNotifier
	announced *int
}

func (r announceRecorder) AnnounceNewTransactions(txs []*mempool.TxDesc) {
	*r.announced += len(txs)
}

// recheckPool gives the harness's sync manager a memory pool on its chain, whose
// coinbases mature after a block, and returns it.  The pool calls onLock, if
// set, whenever it computes the relative locks of a transaction.
func (h *requestTestHarness) recheckPool(onLock func(tx *bchutil.Tx)) *mempool.TxPool {
	h.params.CoinbaseMaturity = 1
	chain := h.sm.chain
	h.sm.txMemPool = mempool.New(&mempool.Config{
		Policy: mempool.Policy{
			MaxTxVersion:  2,
			AcceptNonStd:  true,
			MinRelayTxFee: 1000,
		},
		ChainParams:   h.params,
		FetchUtxoView: chain.FetchUtxoView,
		BestSnapshot:  chain.BestSnapshot,
		CalcSequenceLock: func(tx *bchutil.Tx, view *blockchain.UtxoViewpoint) (*blockchain.SequenceLock, error) {
			if onLock != nil {
				onLock(tx)
			}
			return chain.CalcSequenceLock(tx, view, true)
		},
	})
	return h.sm.txMemPool
}

// spendCoinbase returns a transaction with the lock time that spends the
// coinbase of the block.
func spendCoinbase(block *wire.MsgBlock, lockTime uint32) *bchutil.Tx {
	coinbase := block.Transactions[0]
	tx := wire.NewMsgTx(2)
	in := wire.NewTxIn(&wire.OutPoint{Hash: coinbase.TxHash()}, nil)
	in.Sequence = wire.MaxTxInSequenceNum - 1
	tx.AddTxIn(in)
	script := append(make([]byte, 0, 101), txscript.OP_TRUE)
	for range 100 {
		script = append(script, txscript.OP_NOP)
	}
	tx.AddTxOut(wire.NewTxOut(coinbase.TxOut[0].Value-10000, script,
		wire.TokenData{}))
	tx.LockTime = lockTime
	return bchutil.NewTx(tx)
}

// TestReorgRechecksMempool ensures the memory pool drops a transaction that is
// not final any more once a block is disconnected, so another can spend its
// coin, and keeps the others without announcing them again.  The pool is only
// checked at the end of a reorganization: a transaction that is final after
// it, though not at the fork point, stays.
func TestReorgRechecksMempool(t *testing.T) {
	h := newRequestTestHarness(t)
	chain := h.sm.chain
	pool := h.recheckPool(nil)
	announced := 0
	h.sm.peerNotifier = announceRecorder{announced: &announced}

	first, tip2 := h.tip, h.chainOn(h.tip, 2, 1, 0)[0]
	blocks := append([]*bchutil.Block{tip2},
		h.chainOn(tip2.MsgBlock(), 3, 1, 0)...)
	side := h.chainOn(tip2.MsgBlock(), 3, 2, 1)
	process := func(blocks ...*bchutil.Block) {
		t.Helper()
		for _, block := range blocks {
			_, _, err := chain.ProcessBlock(block, blockchain.BFNone)
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	process(blocks...)

	add := func(tx *bchutil.Tx) {
		t.Helper()
		if _, err := pool.ProcessTransaction(tx, false, 0); err != nil {
			t.Fatal(err)
		}
	}

	// The locked transaction can be in block 4, but not in block 3.
	kept := spendCoinbase(first, 0)
	locked := spendCoinbase(tip2.MsgBlock(), 3)
	add(kept)
	add(locked)

	// Blocks 3 and 4 of the side chain replace block 3.
	process(side...)
	if best := chain.BestSnapshot(); best.Hash != *side[1].Hash() {
		t.Fatalf("tip %v at height %d, want block 4 of the side chain",
			best.Hash, best.Height)
	}
	if !pool.IsTransactionInPool(locked.Hash()) {
		t.Fatal("a transaction that is final after the reorganization " +
			"was removed")
	}

	// Without the blocks 3 the transaction is not final.
	for _, block := range []*bchutil.Block{blocks[1], side[0]} {
		if err := chain.InvalidateBlock(block.Hash()); err != nil {
			t.Fatal(err)
		}
	}
	if height := chain.BestSnapshot().Height; height != 2 {
		t.Fatalf("tip at height %d, want 2", height)
	}
	if pool.IsTransactionInPool(locked.Hash()) {
		t.Error("a transaction that is not final is still in the pool")
	}
	if !pool.IsTransactionInPool(kept.Hash()) {
		t.Error("a valid transaction was removed")
	}
	add(spendCoinbase(tip2.MsgBlock(), 2))
	if announced != 0 {
		t.Errorf("%d transactions announced", announced)
	}
}

// TestActivationBlockRechecksMempool ensures the sync manager has the memory
// pool checked again when the block that activates 1-minute blocks is connected
// and when it is disconnected.  A transaction whose lock time is the activation
// height can only be in the blocks after it, so disconnecting it removes the
// transaction.  Connecting it only raises the ticks of the next block, by a
// minute, which makes no transaction of the pool invalid, so the test looks at
// the check itself then.
func TestActivationBlockRechecksMempool(t *testing.T) {
	// Block 5 is the activation block.
	h := newUpgradeRequestTestHarness(t, uint64(time.Now().Unix()+90))
	chain := h.sm.chain
	checked := make(map[chainhash.Hash]int)
	pool := h.recheckPool(func(tx *bchutil.Tx) { checked[*tx.Hash()]++ })
	first := h.tip
	h.extendTip(3)
	second := h.chainOn(first, 2, 1, 0)[0].MsgBlock()
	activation := h.chainOn(h.tip, 5, 1, 0)[0]

	kept, locked := spendCoinbase(first, 3), spendCoinbase(second, 5)
	if _, err := pool.ProcessTransaction(kept, false, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.ProcessTransaction(locked, false, 0); err == nil {
		t.Fatal("transaction accepted before its lock time")
	}

	// expect fails the test unless the last change made the interval of
	// the next block the passed one and had the pool checked once.
	expect := func(what string, interval int64, hasLocked bool) {
		t.Helper()
		if got := chain.BestSnapshot().NextBlockInterval; got != interval {
			t.Fatalf("%s: next interval %d, want %d", what, got, interval)
		}
		if n := checked[*kept.Hash()]; n != 1 {
			t.Fatalf("%s: pool checked %d times, want once", what, n)
		}
		if !pool.IsTransactionInPool(kept.Hash()) {
			t.Fatalf("%s: a valid transaction was removed", what)
		}
		if got := pool.IsTransactionInPool(locked.Hash()); got != hasLocked {
			t.Fatalf("%s: locked transaction in pool: %v, want %v",
				what, got, hasLocked)
		}
		clear(checked)
	}

	clear(checked)
	_, _, err := chain.ProcessBlock(activation, blockchain.BFNone)
	if err != nil {
		t.Fatal(err)
	}
	expect("connected", 60, false)

	if _, err := pool.ProcessTransaction(locked, false, 0); err != nil {
		t.Fatal(err)
	}
	if err := chain.InvalidateBlock(activation.Hash()); err != nil {
		t.Fatal(err)
	}
	expect("disconnected", 600, false)

	if err := chain.ReconsiderBlock(activation.Hash()); err != nil {
		t.Fatal(err)
	}
	expect("connected again", 60, false)

	// With the block before it, it is connected in a reorganization.
	parent := h.tip.BlockHash()
	if err := chain.InvalidateBlock(&parent); err != nil {
		t.Fatal(err)
	}
	expect("disconnected with its parent", 600, false)
	if err := chain.ReconsiderBlock(&parent); err != nil {
		t.Fatal(err)
	}
	expect("connected with its parent", 60, false)
}
