// Copyright (c) 2026 The BCHD developers
// Use of this source code is governed by an ISC
// license that can be found in the LICENSE file.

package netsync

import (
	"testing"

	"github.com/gcash/bchd/blockchain"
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

// TestReorgRechecksMempool ensures the memory pool drops a transaction that is
// not final any more once a block is disconnected, so another can spend its
// coin, and keeps the others without announcing them again.  The pool is only
// checked at the end of a reorganization: a transaction that is final after
// it, though not at the fork point, stays.
func TestReorgRechecksMempool(t *testing.T) {
	h := newRequestTestHarness(t)
	h.params.CoinbaseMaturity = 1
	chain := h.sm.chain
	pool := mempool.New(&mempool.Config{
		Policy: mempool.Policy{
			MaxTxVersion:  2,
			AcceptNonStd:  true,
			MinRelayTxFee: 1000,
		},
		ChainParams:   h.params,
		FetchUtxoView: chain.FetchUtxoView,
		BestSnapshot:  chain.BestSnapshot,
		CalcSequenceLock: func(tx *bchutil.Tx, view *blockchain.UtxoViewpoint) (*blockchain.SequenceLock, error) {
			return chain.CalcSequenceLock(tx, view, true)
		},
	})
	h.sm.txMemPool = pool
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

	// spend returns a transaction spending the coinbase of the block.
	spend := func(block *wire.MsgBlock, lockTime uint32) *bchutil.Tx {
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
	add := func(tx *bchutil.Tx) {
		t.Helper()
		if _, err := pool.ProcessTransaction(tx, false, 0); err != nil {
			t.Fatal(err)
		}
	}

	// The locked transaction can be in block 4, but not in block 3.
	kept := spend(first, 0)
	locked := spend(tip2.MsgBlock(), 3)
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
	add(spend(tip2.MsgBlock(), 2))
	if announced != 0 {
		t.Errorf("%d transactions announced", announced)
	}
}
