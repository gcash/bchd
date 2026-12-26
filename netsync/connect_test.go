// Copyright (c) 2026 The bchd developers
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

// confirmNotifier calls f for each transaction a block confirms, once it is out
// of the memory pool.
type confirmNotifier struct {
	nopNotifier
	f func(*bchutil.Tx)
}

func (n confirmNotifier) TransactionConfirmed(tx *bchutil.Tx) { n.f(tx) }

// TestDoubleSpendWhileBlockConnects ensures a double spend of a confirmed
// transaction isn't accepted while the transactions of the block are taken out
// of the memory pool one by one, when the block has a child before its parent.
func TestDoubleSpendWhileBlockConnects(t *testing.T) {
	h := newRequestTestHarness(t)
	h.params.CoinbaseMaturity = 1
	chain := h.sm.chain
	pool := mempool.New(&mempool.Config{
		Policy:      mempool.Policy{MaxTxVersion: 2, AcceptNonStd: true, MinRelayTxFee: 1000},
		ChainParams: h.params, FetchUtxoView: chain.FetchUtxoView, BestSnapshot: chain.BestSnapshot,
		CalcSequenceLock: func(tx *bchutil.Tx, v *blockchain.UtxoViewpoint) (*blockchain.SequenceLock, error) {
			return chain.CalcSequenceLock(tx, v, true)
		},
	})
	h.sm.txMemPool = pool
	spend := func(prev *wire.MsgTx, lock uint32) *wire.MsgTx {
		op := wire.OutPoint{Hash: prev.TxHash()}
		in := wire.NewTxIn(&op, nil)
		tx := wire.NewMsgTx(2)
		tx.AddTxIn(in)
		tx.AddTxOut(wire.NewTxOut(prev.TxOut[0].Value-10000, []byte{txscript.OP_TRUE}, wire.TokenData{}))
		tx.AddTxOut(wire.NewTxOut(0, append([]byte{txscript.OP_RETURN, 60}, make([]byte, 60)...), wire.TokenData{}))
		tx.LockTime = lock
		return tx
	}
	parent := spend(h.tip.Transactions[0], 0)
	ph := parent.TxHash()
	var child *wire.MsgTx
	for i := uint32(0); ; i++ { // Until the child sorts before the parent.
		child = spend(parent, i)
		ch := child.TxHash()
		if blockchain.HashToBig(&ch).Cmp(blockchain.HashToBig(&ph)) < 0 {
			break
		}
	}
	double := bchutil.NewTx(spend(parent, 1<<20))
	for _, tx := range []*wire.MsgTx{parent, child} {
		if _, err := pool.ProcessTransaction(bchutil.NewTx(tx), false, 0); err != nil {
			t.Fatal(err)
		}
	}
	confirmed := 0
	h.sm.peerNotifier = confirmNotifier{f: func(tx *bchutil.Tx) {
		confirmed++
		if _, err := pool.ProcessTransaction(double, false, 0); err == nil {
			t.Errorf("double spend accepted after removing %v", tx.Hash())
		}
	}}
	block := h.chainOn(h.tip, 2, 1, 0)[0].MsgBlock()
	block.Transactions = append(block.Transactions, child, parent)
	m := blockchain.BuildMerkleTreeStore(bchutil.NewBlock(block).Transactions())
	block.Header.MerkleRoot = *m[len(m)-1]
	solveBlock(block)
	if _, _, err := chain.ProcessBlock(bchutil.NewBlock(block), blockchain.BFNone); err != nil {
		t.Fatal(err)
	}
	if confirmed != 2 || pool.Count() != 0 {
		t.Fatalf("%d transactions confirmed, want 2, and %d in the pool, want 0",
			confirmed, pool.Count())
	}
}
