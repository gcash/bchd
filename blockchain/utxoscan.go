// Copyright (c) 2026 The bchd developers
// Use of this source code is governed by an ISC
// license that can be found in the LICENSE file.

package blockchain

import (
	"errors"
	"fmt"
	"math"

	"github.com/gcash/bchd/chaincfg/chainhash"
	"github.com/gcash/bchd/database"
	"github.com/gcash/bchd/wire"
)

// ErrFastSyncUnfinished is returned by ScanUtxos while fast sync downloads the
// UTXO set, which is incomplete until then.
var ErrFastSyncUnfinished = errors.New("fast sync has not finished " +
	"downloading the unspent output set")

// UtxoScanFilter selects the unspent outputs a UTXO scan reports.  An output
// is reported when its script is one of those added or when its CashTokens
// category is.  The zero value matches nothing.
type UtxoScanFilter struct {
	scripts         map[string]struct{}
	tokenCategories map[[32]byte]struct{}
}

// AddScript adds a script to report the outputs of.  A script added again
// takes no more memory.
func (f *UtxoScanFilter) AddScript(script []byte) {
	if f.scripts == nil {
		f.scripts = make(map[string]struct{})
	}
	f.scripts[string(script)] = struct{}{}
}

// AddTokenCategory adds a token category to report the outputs of.
func (f *UtxoScanFilter) AddTokenCategory(category [32]byte) {
	if f.tokenCategories == nil {
		f.tokenCategories = make(map[[32]byte]struct{})
	}
	f.tokenCategories[category] = struct{}{}
}

// NumScripts returns how many different scripts the filter has.
func (f *UtxoScanFilter) NumScripts() int { return len(f.scripts) }

// UtxoScanUnspent is one unspent output found by ScanUtxos.
type UtxoScanUnspent struct {
	OutPoint  wire.OutPoint
	Amount    int64
	PkScript  []byte
	Coinbase  bool
	TokenData wire.TokenData

	// Height, Ticks and BlockHash are those of the block holding the
	// output.
	Height    int32
	Ticks     int64
	BlockHash chainhash.Hash

	// Confirmations and ConfirmationsTicks are the confirmations of that
	// block, in blocks and in ticks, at the tip of the scan.
	Confirmations      int32
	ConfirmationsTicks int64
}

// UtxoScanResult is the result of a UTXO scan.
type UtxoScanResult struct {
	// Height, Ticks and BestBlock are those of the tip whose UTXO set was
	// scanned.
	Height    int32
	Ticks     int64
	BestBlock chainhash.Hash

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
// blocks can still connect while the scan walks the old snapshot.  The heights,
// ticks and confirmations of the result are those at that tip too.
//
// shouldAbort and progress may be nil.  progress receives a value from 0 to
// 100.  When shouldAbort reports true the scan stops before the flush or at the
// next abort interval, Success is false and the outputs found so far are
// returned.
//
// It fails with ErrFastSyncUnfinished while fast sync downloads the UTXO set,
// as its workers write the set without the chain lock.
func (b *BlockChain) ScanUtxos(filter *UtxoScanFilter, shouldAbort func() bool, progress func(int32)) (*UtxoScanResult, error) {
	if b.fastSync {
		select {
		case <-b.fastSyncDone:
		default:
			return nil, ErrFastSyncUnfinished
		}
	}

	b.chainLock.Lock()
	locked := true
	defer func() {
		if locked {
			b.chainLock.Unlock()
		}
	}()
	tip := b.bestChain.Tip()
	if shouldAbort != nil && shouldAbort() {
		return newUtxoScanResult(tip), nil
	}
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
		result, scanErr = scanUtxoSet(dbTx, tip, filter, shouldAbort,
			progress)
		return scanErr
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// newUtxoScanResult returns the empty result of a scan of the UTXO set at tip.
func newUtxoScanResult(tip *blockNode) *UtxoScanResult {
	return &UtxoScanResult{
		Height:    tip.height,
		Ticks:     tip.ticks,
		BestBlock: tip.hash,
	}
}

// scanUtxoSet walks the UTXO set bucketed in the passed database transaction,
// which is the one at tip, and returns the entries matching the filter.
func scanUtxoSet(dbTx database.Tx, tip *blockNode, filter *UtxoScanFilter,
	shouldAbort func() bool, progress func(int32)) (*UtxoScanResult, error) {

	result := newUtxoScanResult(tip)
	result.Unspents = make([]UtxoScanUnspent, 0)
	result.Success = true
	bucket := dbTx.Metadata().Bucket(utxoSetBucketName)
	if bucket == nil {
		if progress != nil {
			progress(100)
		}
		return result, nil
	}

	cursor := bucket.Cursor()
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
		_, matched := filter.scripts[string(entry.PkScript())]
		if !matched && !tokenData.IsEmpty() {
			_, matched = filter.tokenCategories[tokenData.CategoryID]
		}
		if !matched {
			continue
		}

		outpoint := DeserializeOutpointKey(cursor.Key())
		if outpoint == nil {
			continue
		}
		// The nodes below the tip never change, so the chain lock isn't
		// needed.
		node := tip.Ancestor(entry.BlockHeight())
		if node == nil {
			return nil, AssertError(fmt.Sprintf("unspent output %v at "+
				"height %d is above the tip at height %d", outpoint,
				entry.BlockHeight(), tip.height))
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
			Coinbase:  entry.IsCoinBase(),
			TokenData: tokenData,

			Height:             node.height,
			Ticks:              node.ticks,
			BlockHash:          node.hash,
			Confirmations:      tip.height - node.height + 1,
			ConfirmationsTicks: tip.ticks - node.ticks + blockInterval(node),
		})
	}
	if result.Success && progress != nil {
		progress(100)
	}
	return result, nil
}
