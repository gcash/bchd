// Copyright (c) 2026 The bchd developers
// Use of this source code is governed by an ISC
// license that can be found in the LICENSE file.

package blockchain

import (
	"math"

	"github.com/gcash/bchd/database"
	"github.com/gcash/bchd/wire"
)

// UtxoScanFilter selects the unspent outputs a UTXO scan reports.  An output
// is reported when its script equals one of Scripts or when its CashTokens
// category is one of TokenCategories.  A nil or empty filter matches nothing.
type UtxoScanFilter struct {
	Scripts         [][]byte
	TokenCategories [][32]byte
}

// UtxoScanUnspent is one unspent output found by ScanUtxos.
type UtxoScanUnspent struct {
	OutPoint  wire.OutPoint
	Amount    int64
	PkScript  []byte
	Height    int32
	TokenData wire.TokenData
}

// UtxoScanResult is the result of a UTXO scan.
type UtxoScanResult struct {
	Unspents      []UtxoScanUnspent
	SearchedItems int64
	Success       bool
}

// TotalAmount returns the sum of the amounts of the outputs found.
func (r *UtxoScanResult) TotalAmount() int64 {
	var total int64
	for i := range r.Unspents {
		total += r.Unspents[i].Amount
	}
	return total
}

// TokenTotals returns the sum of the fungible amounts of the outputs found for
// each token category with one.  As in BCHN, an amount that would overflow the
// sum of its category is left out of it.
func (r *UtxoScanResult) TokenTotals() map[[32]byte]uint64 {
	totals := make(map[[32]byte]uint64)
	for i := range r.Unspents {
		tokenData := &r.Unspents[i].TokenData
		if tokenData.IsEmpty() || !tokenData.HasAmount() {
			continue
		}
		total := totals[tokenData.CategoryID]
		if tokenData.Amount <= math.MaxInt64-total {
			total += tokenData.Amount
		}
		totals[tokenData.CategoryID] = total
	}
	return totals
}

// scanAbortInterval is how many UTXO entries are visited between checks of the
// abort callback, matching BCHN.
const scanAbortInterval = 8192

// scanProgressInterval is how many UTXO entries are visited between calls of
// the progress callback, matching BCHN.
const scanProgressInterval = 256

// ScanUtxos walks the unspent transaction output set for outputs whose script
// or CashTokens category matches the filter, with no index.  The scan is run
// against a consistent snapshot of the UTXO set as of the tip at the start of
// the call: the UTXO cache is flushed to disk while the chain lock is held and
// a read-only database view is opened before the lock is released, so new
// blocks can still connect while the scan walks the old snapshot.
//
// shouldAbort and progress may be nil.  progress receives a value from 0 to
// 100.  When shouldAbort reports true the scan stops at the next abort
// interval, Success is false and the outputs found so far are returned.
func (b *BlockChain) ScanUtxos(filter *UtxoScanFilter, shouldAbort func() bool, progress func(int32)) (*UtxoScanResult, error) {
	needles := make(map[string]struct{}, len(filter.Scripts))
	for _, script := range filter.Scripts {
		needles[string(script)] = struct{}{}
	}
	tokenIDs := make(map[[32]byte]struct{}, len(filter.TokenCategories))
	for _, category := range filter.TokenCategories {
		tokenIDs[category] = struct{}{}
	}

	b.chainLock.Lock()
	locked := true
	defer func() {
		if locked {
			b.chainLock.Unlock()
		}
	}()
	if err := b.flushUtxoCache(FlushRequired, b.stateSnapshot); err != nil {
		return nil, err
	}

	var result *UtxoScanResult
	err := b.db.View(func(dbTx database.Tx) error {
		// The database view is a snapshot taken under the chain lock, so
		// it sees exactly the state just flushed.  Release the lock now
		// so connecting blocks are not stalled for the whole walk.
		locked = false
		b.chainLock.Unlock()

		var scanErr error
		result, scanErr = scanUtxoSet(dbTx, needles, tokenIDs, shouldAbort, progress)
		return scanErr
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// scanUtxoSet walks the UTXO set bucketed in the passed database transaction
// and returns the entries matching the needles and token IDs.
func scanUtxoSet(dbTx database.Tx, needles map[string]struct{},
	tokenIDs map[[32]byte]struct{}, shouldAbort func() bool,
	progress func(int32)) (*UtxoScanResult, error) {

	result := &UtxoScanResult{
		Unspents: make([]UtxoScanUnspent, 0),
		Success:  true,
	}
	bucket := dbTx.Metadata().Bucket(utxoSetBucketName)
	if bucket == nil {
		if progress != nil {
			progress(100)
		}
		return result, nil
	}

	cursor := bucket.Cursor()
	matchScripts := len(needles) > 0
	matchTokens := len(tokenIDs) > 0
	for ok := cursor.First(); ok; ok = cursor.Next() {
		result.SearchedItems++
		count := result.SearchedItems
		if count%scanAbortInterval == 0 && shouldAbort != nil &&
			shouldAbort() {
			result.Success = false
			break
		}
		if count%scanProgressInterval == 0 && progress != nil {
			key := cursor.Key()
			if len(key) >= 2 {
				high := uint32(key[0])<<8 | uint32(key[1])
				progress(int32((high*100 + 32768) / 65536))
			}
		}

		entry, err := DeserializeUtxoEntry(cursor.Value())
		if err != nil {
			return nil, err
		}
		if entry.IsSpent() {
			continue
		}

		tokenData := entry.TokenData()
		matched := false
		if matchScripts {
			_, matched = needles[string(entry.PkScript())]
		}
		if !matched && matchTokens && !tokenData.IsEmpty() {
			_, matched = tokenIDs[tokenData.CategoryID]
		}
		if !matched {
			continue
		}

		outpoint := DeserializeOutpointKey(cursor.Key())
		if outpoint == nil {
			continue
		}
		pkScript := append([]byte(nil), entry.PkScript()...)
		if tokenData.Commitment != nil {
			tokenData.Commitment = append([]byte(nil),
				tokenData.Commitment...)
		}
		result.Unspents = append(result.Unspents, UtxoScanUnspent{
			OutPoint:  *outpoint,
			Amount:    entry.Amount(),
			PkScript:  pkScript,
			Height:    entry.BlockHeight(),
			TokenData: tokenData,
		})
	}
	if result.Success && progress != nil {
		progress(100)
	}
	return result, nil
}
