// Copyright (c) 2026 The bchd developers
// Use of this source code is governed by an ISC
// license that can be found in the LICENSE file.

package blockchain

import (
	"bytes"
	"math"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"testing"
	"time"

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

	// The set has outputs of blocks up to numEntries, so the tip is there.
	tip := chain.bestChain.Tip()
	for range numEntries {
		tip = newFakeNode(tip, 4, tip.bits,
			time.Unix(tip.timestamp, 0).Add(time.Minute))
	}
	chain.bestChain.SetTip(tip)

	needScript := makeScript(5)
	wantTokenOp := wire.OutPoint{
		Hash:  chainhash.Hash{byte(123), 0, 0x33},
		Index: 123 % 4,
	}
	filter := &UtxoScanFilter{}
	filter.AddScript(needScript)
	filter.AddScript(needScript)
	filter.AddTokenCategory(category)
	if got := filter.NumScripts(); got != 1 {
		t.Errorf("filter has %d scripts, want 1", got)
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
			if unspent.Amount != 1005 || unspent.Height != 6 ||
				unspent.Ticks != 3600 || unspent.Coinbase ||
				unspent.BlockHash != tip.Ancestor(6).hash ||
				unspent.Confirmations != numEntries-5 ||
				unspent.ConfirmationsTicks != (numEntries-5)*600 {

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

	// An output above the tip can't be of its set.
	above := NewUtxoEntry(wire.NewTxOut(1, []byte{0x01, 0x02}, wire.TokenData{}),
		numEntries+1, false)
	putScanTestUtxos(t, chain, map[wire.OutPoint]*UtxoEntry{{}: above})
	aboveFilter := &UtxoScanFilter{}
	aboveFilter.AddScript(above.PkScript())
	if result, err := chain.ScanUtxos(aboveFilter, nil, nil); err == nil {
		t.Errorf("scan with an output above the tip: %+v", result)
	}

	// The abort callback is checked before the flush and every 8192 entries,
	// and an aborted scan does not report 100 percent.
	abortCalls := 0
	var abortProgress []int32
	aborted, err := chain.ScanUtxos(&UtxoScanFilter{},
		func() bool {
			abortCalls++
			return abortCalls == 2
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
	if abortCalls != 2 {
		t.Errorf("abort called %d times, want 2", abortCalls)
	}
	for _, p := range abortProgress {
		if p == 100 {
			t.Errorf("aborted scan reported progress %v", abortProgress)
		}
	}
}

// TestScanUtxosAbortBeforeFlush checks that a scan that is to stop before it
// starts leaves the UTXO cache unflushed.
func TestScanUtxosAbortBeforeFlush(t *testing.T) {
	params := chaincfg.RegressionNetParams
	r := newReorgTest(t, filepath.Join(t.TempDir(), "db"), &params)
	defer r.db.Close()
	tip := r.chain.BestSnapshot().Hash
	if r.chain.utxoCache.lastFlushHash == tip {
		t.Fatal("the UTXO cache is flushed before the scan")
	}

	result, err := r.chain.ScanUtxos(&UtxoScanFilter{},
		func() bool { return true }, nil)
	if err != nil || result.Success || result.SearchedItems != 0 ||
		result.BestBlock != tip || result.Height != 3 ||
		result.Ticks != 1800 {

		t.Fatalf("aborted scan: %+v, %v", result, err)
	}
	if r.chain.utxoCache.lastFlushHash == tip {
		t.Error("the aborted scan flushed the UTXO cache")
	}

	result, err = r.chain.ScanUtxos(&UtxoScanFilter{},
		func() bool { return false }, nil)
	if err != nil || !result.Success || result.SearchedItems == 0 {
		t.Fatalf("scan: %+v, %v", result, err)
	}
	if r.chain.utxoCache.lastFlushHash != tip {
		t.Error("the scan did not flush the UTXO cache")
	}
}

// TestScanUtxosTip checks that a scan gives the tip its UTXO set is of, and the
// confirmations at that tip, when blocks connect while it walks the set.
func TestScanUtxosTip(t *testing.T) {
	p := newParkingTest(t, upgrade2027Never, 3, nil)
	filter := &UtxoScanFilter{}
	filter.AddScript(opTrueScript)

	mined := false
	result, err := p.chain.ScanUtxos(filter, nil, func(int32) {
		if !mined {
			mined = true
			p.mine(p.main[3], 2)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if height := p.chain.BestSnapshot().Height; height != 5 {
		t.Fatalf("the tip is at height %d after the scan, want 5", height)
	}
	if result.BestBlock != *p.main[3].Hash() || result.Height != 3 ||
		result.Ticks != 1800 || len(result.Unspents) != 3 {

		t.Fatalf("scan: %+v, want 3 outputs at block 3", result)
	}
	for _, unspent := range result.Unspents {
		if !unspent.Coinbase ||
			unspent.BlockHash != *p.main[unspent.Height].Hash() ||
			unspent.Ticks != int64(unspent.Height)*600 ||
			unspent.Confirmations != 4-unspent.Height ||
			unspent.ConfirmationsTicks != int64(4-unspent.Height)*600 {

			t.Errorf("output %+v", unspent)
		}
	}
}

// TestScanUtxosFastSync checks that a scan is refused until fast sync has
// downloaded the UTXO set, and then finds the outputs of that set.
func TestScanUtxosFastSync(t *testing.T) {
	params := chaincfg.RegressionNetParams
	dir := filepath.Join(t.TempDir(), "db")
	_, tip := newFastSyncTest(t, dir, &params)

	downloaded := wire.OutPoint{Hash: chainhash.Hash{0xaa}}
	url, setHash, size := serveUtxoSet(t, downloaded)
	download := make(chan struct{})
	gate := httptest.NewServer(http.HandlerFunc(
		func(w http.ResponseWriter, req *http.Request) {
			<-download
			http.Redirect(w, req, url, http.StatusFound)
		}))
	defer gate.Close()
	chain, db, err := openTestChainConfig(t, dir, &params,
		fastSyncTo(t, tip.Height, &tip.Hash, gate.URL+"/utxoset", setHash, size))
	if err != nil {
		close(download)
		t.Fatalf("failed to start the fast sync: %v", err)
	}
	defer db.Close()

	filter := &UtxoScanFilter{}
	filter.AddScript(opTrueScript)
	result, err := chain.ScanUtxos(filter, nil, nil)
	close(download)
	if err != ErrFastSyncUnfinished {
		t.Errorf("scan during fast sync: %+v, %v", result, err)
	}

	waitFastSync(t, chain)
	result, err = chain.ScanUtxos(filter, nil, nil)
	if err != nil || !result.Success || len(result.Unspents) != 1 ||
		result.Unspents[0].OutPoint != downloaded {
		t.Errorf("scan after fast sync: %+v, %v", result, err)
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
