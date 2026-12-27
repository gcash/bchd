// Copyright (c) 2026 The bchd developers
// Use of this source code is governed by an ISC
// license that can be found in the LICENSE file.

package indexers

import (
	"errors"
	"reflect"
	"testing"

	"github.com/gcash/bchd/chaincfg/chainhash"
	"github.com/gcash/bchd/database"
	"github.com/gcash/bchd/wire"
)

// TestBcmrHeadsAfterFailedConnect ensures that a block whose database
// transaction fails after the index connected it leaves the heads in memory
// as the database has them, so that connecting the block again extends the
// authchain it extends.  The heads used to keep the change, and the block,
// which spends an authhead the failed change had removed, was then skipped.
func TestBcmrHeadsAfterFailedConnect(t *testing.T) {
	c := newBcmrTestChain(t, 0)
	pub := bcmrTestTx([]wire.OutPoint{c.funding()}, bcmrOut(), bcmrPub(1))
	c.connect(true, pub)
	transfer := bcmrTestTx([]wire.OutPoint{bcmrOutPoint(pub)}, bcmrOut())
	block := c.connect(true, transfer)
	want := c.snapshot()
	c.disconnect()

	connect := func(fail error) error {
		return c.db.Update(func(dbTx database.Tx) error {
			err := dbIndexConnectBlock(dbTx, c.idx, block, c.stxos[*block.Hash()])
			if err != nil {
				return err
			}
			return fail
		})
	}
	errFail := errors.New("a later index failed")
	if err := connect(errFail); !errors.Is(err, errFail) {
		t.Fatalf("failing connect: %v", err)
	}
	if err := connect(nil); err != nil {
		t.Fatal(err)
	}
	if c.link(block.Transactions()[1].Hash()) == nil {
		t.Fatal("connecting the block again left out its link")
	}
	if got := c.snapshot(); !reflect.DeepEqual(got, want) {
		t.Errorf("the index differs from the one that connected the block once")
	}
}

// TestBcmrHeadsAfterFailedDisconnect ensures that a disconnection whose
// database transaction fails leaves the heads in memory as the database has
// them.
func TestBcmrHeadsAfterFailedDisconnect(t *testing.T) {
	c := newBcmrTestChain(t, 0)
	pub := bcmrTestTx([]wire.OutPoint{c.funding()}, bcmrOut(), bcmrPub(1))
	c.connect(true, pub)
	transfer := bcmrTestTx([]wire.OutPoint{bcmrOutPoint(pub)}, bcmrOut())
	block := c.connect(true, transfer)
	want := c.snapshot()

	errFail := errors.New("a later index failed")
	err := c.db.Update(func(dbTx database.Tx) error {
		err := dbIndexDisconnectBlock(dbTx, c.idx, block, c.stxos[*block.Hash()])
		if err != nil {
			return err
		}
		return errFail
	})
	if !errors.Is(err, errFail) {
		t.Fatalf("failing disconnect: %v", err)
	}

	// The next block spends the transfer's identity output, which only
	// the heads of the stored index watch.
	next := bcmrTestTx([]wire.OutPoint{bcmrOutPoint(transfer)}, bcmrOut())
	c.connect(true, next)
	if c.link(txHashPtr(next)) == nil {
		t.Fatal("the block after the failed disconnection wasn't linked")
	}
	c.disconnect()
	if got := c.snapshot(); !reflect.DeepEqual(got, want) {
		t.Errorf("the index differs from the one before the failed disconnection")
	}
}

// txHashPtr returns a pointer to the hash of tx.
func txHashPtr(tx *wire.MsgTx) *chainhash.Hash {
	hash := tx.TxHash()
	return &hash
}
