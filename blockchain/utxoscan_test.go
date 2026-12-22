// Copyright (c) 2026 The bchd developers
// Use of this source code is governed by an ISC
// license that can be found in the LICENSE file.

package blockchain

import (
	"bytes"
	"math"
	"reflect"
	"testing"

	"github.com/gcash/bchd/chaincfg"
	"github.com/gcash/bchd/chaincfg/chainhash"
	"github.com/gcash/bchd/database"
	"github.com/gcash/bchd/txscript"
	"github.com/gcash/bchd/wire"
)

// putScanTestUtxos inserts the entries directly into the UTXO set bucket.
func putScanTestUtxos(t *testing.T, chain *BlockChain,
	entries map[wire.OutPoint]*UtxoEntry) {
	t.Helper()
	err := chain.db.Update(func(dbTx database.Tx) error {
		return dbPutUtxoEntries(dbTx, entries)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestScanUtxos(t *testing.T) {
	chain, teardown, err := chainSetup("utxoscan", &chaincfg.RegressionNetParams)
	if err != nil {
		t.Fatal(err)
	}
	defer teardown()

	const numEntries = 9000
	makeScript := func(i int) []byte {
		return []byte{txscript.OP_TRUE, byte(i), byte(i >> 8), 0x51}
	}
	category := [32]byte{0x42, 0x01}
	tokenAmount := uint64(123456)
	tokenCommitment := []byte{0xaa, 0xbb}
	tokenCapability := byte(wire.MINTING)
	tokenData, err := wire.NewTokenData(category, &tokenAmount,
		&tokenCommitment, &tokenCapability)
	if err != nil {
		t.Fatal(err)
	}

	entries := make(map[wire.OutPoint]*UtxoEntry, numEntries)
	for i := 0; i < numEntries; i++ {
		outpoint := wire.OutPoint{
			Hash:  chainhash.Hash{byte(i), byte(i >> 8), 0x33},
			Index: uint32(i % 4),
		}
		txOut := wire.NewTxOut(int64(1000+i), makeScript(i), wire.TokenData{})
		if i == 123 {
			txOut.TokenData = *tokenData
		}
		entries[outpoint] = NewUtxoEntry(txOut, int32(i+1), false)
	}
	putScanTestUtxos(t, chain, entries)

	needScript := makeScript(5)
	wantTokenOp := wire.OutPoint{
		Hash:  chainhash.Hash{byte(123), 0, 0x33},
		Index: 123 % 4,
	}
	filter := &UtxoScanFilter{
		Scripts:         [][]byte{needScript},
		TokenCategories: [][32]byte{category},
	}

	var progress []int32
	result, err := chain.ScanUtxos(filter, nil, func(p int32) {
		progress = append(progress, p)
	})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Success {
		t.Fatal("scan did not succeed")
	}
	if result.SearchedItems != numEntries {
		t.Errorf("searched %d items, want %d", result.SearchedItems,
			numEntries)
	}
	if len(result.Unspents) != 2 {
		t.Fatalf("found %d unspents, want 2: %+v", len(result.Unspents),
			result.Unspents)
	}
	foundToken := false
	foundScript := false
	for _, unspent := range result.Unspents {
		switch {
		case unspent.OutPoint == wantTokenOp:
			foundToken = true
			if unspent.TokenData.CategoryID != category ||
				unspent.TokenData.Amount != tokenAmount ||
				!bytes.Equal(unspent.TokenData.Commitment,
					tokenCommitment) ||
				!unspent.TokenData.IsMintingNFT() {
				t.Errorf("token unspent = %+v", unspent.TokenData)
			}
		case bytes.Equal(unspent.PkScript, needScript):
			foundScript = true
			if unspent.Amount != 1005 || unspent.Height != 6 {
				t.Errorf("script unspent = %+v", unspent)
			}
		default:
			t.Errorf("unexpected unspent %+v", unspent)
		}
	}
	if !foundToken || !foundScript {
		t.Errorf("found token %v, script %v", foundToken, foundScript)
	}
	if len(progress) == 0 || progress[len(progress)-1] != 100 {
		t.Errorf("progress = %v, want it to end at 100", progress)
	}

	// An empty filter matches nothing but still walks the set.
	empty, err := chain.ScanUtxos(&UtxoScanFilter{}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !empty.Success || len(empty.Unspents) != 0 ||
		empty.SearchedItems != numEntries {
		t.Errorf("empty filter scan: %+v", empty)
	}

	// The abort callback is checked every 8192 entries, and an aborted scan
	// does not report 100 percent.
	abortCalls := 0
	var abortProgress []int32
	aborted, err := chain.ScanUtxos(&UtxoScanFilter{},
		func() bool {
			abortCalls++
			return abortCalls == 1
		},
		func(p int32) { abortProgress = append(abortProgress, p) })
	if err != nil {
		t.Fatal(err)
	}
	if aborted.Success {
		t.Error("aborted scan reported success")
	}
	if aborted.SearchedItems != scanAbortInterval {
		t.Errorf("aborted scan searched %d items, want %d",
			aborted.SearchedItems, scanAbortInterval)
	}
	if abortCalls != 1 {
		t.Errorf("abort called %d times, want 1", abortCalls)
	}
	for _, p := range abortProgress {
		if p == 100 {
			t.Errorf("aborted scan reported progress %v", abortProgress)
		}
	}
}

// TestUtxoScanTotals checks the totals of a scan result, also at the largest
// sum a token category can have.
func TestUtxoScanTotals(t *testing.T) {
	token := func(category byte, amount uint64) wire.TokenData {
		commitment := []byte{1}
		capability := byte(wire.MUTABLE)
		var amountPtr *uint64
		if amount > 0 {
			amountPtr = &amount
		}
		tokenData, err := wire.NewTokenData([32]byte{category}, amountPtr,
			&commitment, &capability)
		if err != nil {
			t.Fatal(err)
		}
		return *tokenData
	}
	result := &UtxoScanResult{Unspents: []UtxoScanUnspent{
		{Amount: 1000},
		{Amount: 2000, TokenData: token(1, 5)},
		{Amount: 3000, TokenData: token(1, 6)},
		{Amount: 4000, TokenData: token(2, 0)}, // An NFT alone.
		{Amount: 5000, TokenData: token(3, math.MaxInt64-1)},
		{Amount: 6000, TokenData: token(3, 1)},
		{Amount: 7000, TokenData: token(3, 1)}, // Would overflow.
	}}
	if got := result.TotalAmount(); got != 28000 {
		t.Errorf("total amount %d, want 28000", got)
	}
	want := map[[32]byte]uint64{{1}: 11, {3}: math.MaxInt64}
	if got := result.TokenTotals(); !reflect.DeepEqual(got, want) {
		t.Errorf("token totals %v, want %v", got, want)
	}
}
