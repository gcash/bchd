// Copyright (c) 2026 The BCHD developers
// Use of this source code is governed by an ISC
// license that can be found in the LICENSE file.

package mempool

import (
	"testing"
	"time"

	"github.com/gcash/bchd/blockchain"
	"github.com/gcash/bchd/chaincfg"
	"github.com/gcash/bchd/txscript"
	"github.com/gcash/bchd/wire"
	"github.com/gcash/bchutil"
)

// newRecheckHarness returns a pool harness that computes height-based relative
// locks, with double spend proof callbacks that are recorded, and the coinbase
// output of the harness.
func newRecheckHarness(t *testing.T) (*poolHarness, *dsRecorder, spendableOutput) {
	t.Helper()
	params := chaincfg.MainNetParams
	harness, outputs, err := newPoolHarness(&params)
	if err != nil {
		t.Fatal(err)
	}
	harness.txPool.cfg.Policy.MaxTxVersion = 2
	harness.txPool.cfg.CalcSequenceLock = harness.chain.heightSequenceLock
	rec := &dsRecorder{}
	harness.txPool.cfg.OnDSProof = func(proof *wire.MsgDSProof, tx *bchutil.Tx) {
		rec.Lock()
		rec.proofs = append(rec.proofs, dsProofAnnouncement{proof, tx})
		rec.Unlock()
	}
	return harness, rec, outputs[0]
}

// coin adds a coin in block 1 to the harness chain.
func (p *poolHarness) coin() spendableOutput {
	const value = 100000000
	op := addCoins(p, &wire.TxOut{Value: value, PkScript: p.payScript})[0]
	return spendableOutput{outPoint: op, amount: value}
}

// add adds the transaction to the pool.
func (p *poolHarness) add(t *testing.T, tx *bchutil.Tx) {
	t.Helper()
	if _, err := p.txPool.ProcessTransaction(tx, false, 0); err != nil {
		t.Fatalf("transaction not accepted: %v", err)
	}
}

// TestRecheckRemovesInvalid ensures that once the chain is shorter, the check
// of the pool removes a transaction that is no longer final, whose relative
// lock isn't met any more, or whose coinbase is immature again or gone, with
// its descendants, and that another transaction can then spend its coin.
func TestRecheckRemovesInvalid(t *testing.T) {
	tests := []struct {
		name string

		// tx returns the transaction to remove, which the pool accepts
		// at the harness's tip, 100, and undo changes the chain.
		tx   func(*testing.T, *poolHarness, spendableOutput) *bchutil.Tx
		undo func(*poolHarness)
	}{{
		name: "height lock",
		tx: func(t *testing.T, p *poolHarness, _ spendableOutput) *bchutil.Tx {
			return signedSpend(t, p, p.coin(), 1, 100, 0)
		},
		undo: func(p *poolHarness) { p.chain.SetHeight(99) },
	}, {
		name: "time lock",
		tx: func(t *testing.T, p *poolHarness, _ spendableOutput) *bchutil.Tx {
			lock := uint32(p.chain.MedianTimePast().Unix() - 1)
			return signedSpend(t, p, p.coin(), 1, lock, 0)
		},
		undo: func(p *poolHarness) {
			p.chain.SetMedianTimePast(
				p.chain.MedianTimePast().Add(-time.Minute))
		},
	}, {
		name: "relative lock",
		tx: func(t *testing.T, p *poolHarness, _ spendableOutput) *bchutil.Tx {
			// The coin is in block 1, so the next block, 101, is the
			// first that can spend it.
			return signedSpend(t, p, p.coin(), 2, 0,
				blockchain.LockTimeToSequence(false, 100))
		},
		undo: func(p *poolHarness) { p.chain.SetHeight(99) },
	}, {
		name: "immature coinbase",
		tx: func(t *testing.T, p *poolHarness, coinbase spendableOutput) *bchutil.Tx {
			return signedSpend(t, p, coinbase, 1, 0,
				wire.MaxTxInSequenceNum)
		},
		undo: func(p *poolHarness) { p.chain.SetHeight(99) },
	}, {
		name: "coinbase gone",
		tx: func(t *testing.T, p *poolHarness, coinbase spendableOutput) *bchutil.Tx {
			return signedSpend(t, p, coinbase, 1, 0,
				wire.MaxTxInSequenceNum)
		},
		undo: func(p *poolHarness) {
			for op, entry := range p.chain.utxos.Entries() {
				if entry.IsCoinBase() {
					p.chain.utxos.RemoveEntry(op)
				}
			}
		},
	}}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			harness, _, coinbase := newRecheckHarness(t)
			pool := harness.txPool
			tx := test.tx(t, harness, coinbase)
			harness.add(t, tx)
			chain, err := harness.CreateTxChain(
				txOutToSpendableOut(tx, 0), 2)
			if err != nil {
				t.Fatal(err)
			}
			harness.add(t, chain[0])
			harness.add(t, chain[1])
			other := signedSpend(t, harness, harness.coin(), 1, 0,
				wire.MaxTxInSequenceNum)
			harness.add(t, other)

			if n := pool.Recheck(); n != 0 || pool.Count() != 4 {
				t.Fatalf("%d transactions removed though the "+
					"chain is the same", n)
			}
			test.undo(harness)
			if n := pool.Recheck(); n != 3 {
				t.Errorf("%d transactions removed, want 3", n)
			}
			if !pool.IsTransactionInPool(other.Hash()) {
				t.Error("a valid transaction was removed")
			}
			for _, tx := range append(chain, tx) {
				if pool.IsTransactionInPool(tx.Hash()) {
					t.Errorf("%v is still in the pool", tx.Hash())
				}
			}
			if op := tx.MsgTx().TxIn[0].PreviousOutPoint; pool.CheckSpend(op) != nil {
				t.Error("the coin is still spent in the pool")
			}
		})
	}
}

// TestRecheckUpgrade2027 ensures the check of the pool counts in ticks: a
// lock time and a relative lock that twenty 1-minute blocks reached are kept
// when one of these blocks is undone and the next block still reaches them,
// and removed once it doesn't.
func TestRecheckUpgrade2027(t *testing.T) {
	harness, _, _ := newRecheckHarness(t)
	harness.chain.SetUpgrade2027Height(100)

	// At tip 121 the next block is at 60,000 + 22*60 ticks, past the
	// 61,200 of a lock time of 102.  The coin in block 1 is at 600 ticks,
	// so a relative lock of 101 is met from 61,200 ticks on.
	harness.chain.SetHeight(121)
	locked := signedSpend(t, harness, harness.coin(), 1, 102, 0)
	relative := signedSpend(t, harness, harness.coin(), 2, 0,
		blockchain.LockTimeToSequence(false, 101))
	harness.add(t, locked)
	harness.add(t, relative)

	for _, test := range []struct {
		tip              int32
		locked, relative bool
	}{
		{120, true, true},
		{119, false, true},
		{118, false, false},
	} {
		harness.chain.SetHeight(test.tip)
		harness.txPool.Recheck()
		if got := harness.txPool.IsTransactionInPool(locked.Hash()); got != test.locked {
			t.Errorf("tip %d: lock time in pool %v, want %v",
				test.tip, got, test.locked)
		}
		if got := harness.txPool.IsTransactionInPool(relative.Hash()); got != test.relative {
			t.Errorf("tip %d: relative lock in pool %v, want %v",
				test.tip, got, test.relative)
		}
	}
}

// TestRecheckScriptRules ensures the scripts of the pool's transactions run
// again when the script rules for the next block changed, so one that needs an
// opcode of an upgrade is removed once a reorganization goes back before it.
func TestRecheckScriptRules(t *testing.T) {
	harness, _, _ := newRecheckHarness(t)
	harness.txPool.cfg.Policy.AcceptNonStd = true
	op := addCoins(harness, &wire.TxOut{Value: 100000000, PkScript: []byte{
		txscript.OP_0, txscript.OP_INVERT, txscript.OP_DROP, txscript.OP_TRUE,
	}})[0]
	msgTx := wire.NewMsgTx(1)
	msgTx.AddTxIn(wire.NewTxIn(&op, nil))
	msgTx.AddTxOut(wire.NewTxOut(99990000, harness.payScript, wire.TokenData{}))
	upgraded := bchutil.NewTx(msgTx)
	plain := signedSpend(t, harness, harness.coin(), 1, 0,
		wire.MaxTxInSequenceNum)
	harness.add(t, upgraded)
	harness.add(t, plain)

	before := harness.chainParams.Upgrade12ActivationTime - 1
	harness.chain.SetMedianTimePast(time.Unix(int64(before), 0))
	for range 2 {
		harness.txPool.Recheck()
		if harness.txPool.IsTransactionInPool(upgraded.Hash()) {
			t.Fatal("a transaction the script rules refuse is in the pool")
		}
		if !harness.txPool.IsTransactionInPool(plain.Hash()) {
			t.Fatal("a valid transaction was removed")
		}
	}
	flags := harness.txPool.currentScriptFlags()
	if got := harness.txPool.pool[*plain.Hash()].scriptFlags; got != flags {
		t.Fatalf("transaction checked with flags %x, want %x", got, flags)
	}
}

// TestRecheckKeepsEntries ensures the transactions that stay in the pool when
// it is checked again keep their entries, and so their order, times and fees,
// and their double spend proofs, which are not announced again, and that the
// proof of a removed transaction is kept as an orphan.
func TestRecheckKeepsEntries(t *testing.T) {
	harness, rec, _ := newRecheckHarness(t)
	pool := harness.txPool

	// Each has a double spend proof, and the second is final from block
	// 101 on.
	keptCoin, lockedCoin := harness.coin(), harness.coin()
	kept := signedSpend(t, harness, keptCoin, 1, 0, wire.MaxTxInSequenceNum)
	locked := signedSpend(t, harness, lockedCoin, 1, 100, 0)
	harness.add(t, kept)
	harness.add(t, locked)
	for _, coin := range []spendableOutput{keptCoin, lockedCoin} {
		double := signedSpend(t, harness, coin, 1, 1, 0)
		if _, err := pool.ProcessTransaction(double, false, 0); err == nil {
			t.Fatal("double spend accepted")
		}
	}
	if proofs, _ := rec.take(); len(proofs) != 2 {
		t.Fatalf("%d proofs announced, want 2", len(proofs))
	}
	desc := pool.pool[*kept.Hash()]
	entry := *desc

	harness.chain.SetHeight(99)
	if n := pool.Recheck(); n != 1 {
		t.Fatalf("%d transactions removed, want 1", n)
	}
	if pool.pool[*kept.Hash()] != desc || *desc != entry {
		t.Error("the entry of the transaction that stays changed")
	}
	if proofs, _ := rec.take(); len(proofs) != 0 {
		t.Errorf("%d proofs announced again", len(proofs))
	}
	if proof, _ := pool.DSProofByOutPoint(keptCoin.outPoint); proof == nil ||
		proof.TxHash == nil {

		t.Error("the transaction that stays lost its proof")
	}
	if proof, _ := pool.DSProofByOutPoint(lockedCoin.outPoint); proof == nil ||
		proof.TxHash != nil {

		t.Error("the proof of the removed transaction is not an orphan")
	}

	// The transaction is accepted again, with its proof, once it is final.
	harness.chain.SetHeight(100)
	harness.add(t, locked)
	if proofs, _ := rec.take(); len(proofs) != 1 {
		t.Errorf("%d proofs announced for the transaction that came back, "+
			"want 1", len(proofs))
	}
}
