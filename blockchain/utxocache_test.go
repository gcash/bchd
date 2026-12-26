package blockchain

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/davecgh/go-spew/spew"
	"github.com/gcash/bchd/chaincfg"
	"github.com/gcash/bchd/chaincfg/chainhash"
	"github.com/gcash/bchd/database"
	"github.com/gcash/bchd/txscript"
	"github.com/gcash/bchd/wire"
	"github.com/gcash/bchlog"
	"github.com/gcash/bchutil"
)

var (
	// opTrueScript is simply a public key script that contains the OP_TRUE
	// opcode.  It is defined here to reduce garbage creation.
	opTrueScript = []byte{txscript.OP_TRUE}

	// lowFee is a single satoshi and exists to make the test code more
	// readable.
	lowFee = bchutil.Amount(1)
)

// uniqueOpReturnScript returns a standard provably-pruneable OP_RETURN script
// with a random uint64 encoded as the data.  The data is padded so that the
// spending transactions built by addBlock reach the minimum transaction size.
func uniqueOpReturnScript() []byte {
	rand, err := wire.RandomUint64()
	if err != nil {
		panic(err)
	}

	data := make([]byte, 28)
	binary.LittleEndian.PutUint64(data[0:8], rand)

	builder := txscript.NewScriptBuilder()
	script, err := builder.AddOp(txscript.OP_RETURN).AddData(data).Script()
	if err != nil {
		panic(err)
	}
	return script
}

// solveBlock attempts to find a nonce which makes the passed block header hash
// to a value less than the target difficulty.  When a successful solution is
// found true is returned and the nonce field of the passed header is updated
// with the solution.  False is returned if no solution exists.
func solveBlock(header *wire.BlockHeader) bool {
	// sbResult is used by the solver goroutines to send results.
	type sbResult struct {
		found bool
		nonce uint32
	}

	// solver accepts a block header and a nonce range to test. It is
	// intended to be run as a goroutine.
	targetDifficulty := CompactToBig(header.Bits)
	quit := make(chan bool)
	results := make(chan sbResult)
	solver := func(hdr wire.BlockHeader, startNonce, stopNonce uint32) {
		// We need to modify the nonce field of the header, so make sure
		// we work with a copy of the original header.
		for i := startNonce; i >= startNonce && i <= stopNonce; i++ {
			select {
			case <-quit:
				return
			default:
				hdr.Nonce = i
				hash := hdr.BlockHash()
				if HashToBig(&hash).Cmp(
					targetDifficulty) <= 0 {

					results <- sbResult{true, i}
					return
				}
			}
		}
		results <- sbResult{false, 0}
	}

	startNonce := uint32(1)
	stopNonce := uint32(math.MaxUint32)
	numCores := uint32(runtime.NumCPU())
	noncesPerCore := (stopNonce - startNonce) / numCores
	for i := range numCores {
		rangeStart := startNonce + (noncesPerCore * i)
		rangeStop := startNonce + (noncesPerCore * (i + 1)) - 1
		if i == numCores-1 {
			rangeStop = stopNonce
		}
		go solver(*header, rangeStart, rangeStop)
	}
	for range numCores {
		result := <-results
		if result.found {
			close(quit)
			header.Nonce = result.nonce
			return true
		}
	}

	return false
}

// spendableOut represents a transaction output that is spendable along with
// additional metadata such as the block its in and how much it pays.
type spendableOut struct {
	prevOut wire.OutPoint
	amount  bchutil.Amount
}

// makeSpendableOutForTx returns a spendable output for the given transaction
// and transaction output index within the transaction.
func makeSpendableOutForTx(tx *wire.MsgTx, txOutIndex uint32) spendableOut {
	return spendableOut{
		prevOut: wire.OutPoint{
			Hash:  tx.TxHash(),
			Index: txOutIndex,
		},
		amount: bchutil.Amount(tx.TxOut[txOutIndex].Value),
	}
}

// addBlock adds a block to the blockchain that succeeds prev.  The blocks spends
// all the provided spendable outputs.  The new block is returned, together with
// the new spendable outputs created in the block.
//
// Panics on errors.
func addBlock(chain *BlockChain, prev *bchutil.Block, spends []*spendableOut) (*bchutil.Block, []*spendableOut) {
	blockHeight := prev.Height() + 1
	txns := make([]*wire.MsgTx, 0, 1+len(spends))

	// Create and add coinbase tx.
	coinbaseScript, err := txscript.NewScriptBuilder().
		AddInt64(int64(blockHeight)).
		AddInt64(int64(0)).Script()
	if err != nil {
		panic(err)
	}
	cb := wire.NewMsgTx(1)
	cb.AddTxIn(&wire.TxIn{
		PreviousOutPoint: *wire.NewOutPoint(&chainhash.Hash{},
			wire.MaxPrevOutIndex),
		Sequence:        wire.MaxTxInSequenceNum,
		SignatureScript: coinbaseScript,
	})
	cb.AddTxOut(&wire.TxOut{
		Value:    legacySubsidy(blockHeight, chain.chainParams),
		PkScript: opTrueScript,
	})
	if size := cb.SerializeSize(); size < MagneticAnomalyMinTransactionSize {
		cb.TxIn[0].SignatureScript = append(cb.TxIn[0].SignatureScript,
			make([]byte, MagneticAnomalyMinTransactionSize-size)...)
	}
	txns = append(txns, cb)

	// Spend all txs to be spent.
	for _, spend := range spends {
		spendTx := wire.NewMsgTx(1)
		spendTx.AddTxIn(&wire.TxIn{
			PreviousOutPoint: spend.prevOut,
			Sequence:         wire.MaxTxInSequenceNum,
			SignatureScript:  nil,
		})
		spendTx.AddTxOut(wire.NewTxOut(int64(spend.amount-lowFee),
			opTrueScript, wire.TokenData{}))
		// Add a random (prunable) OP_RETURN output to make the txid unique.
		spendTx.AddTxOut(wire.NewTxOut(0, uniqueOpReturnScript(), wire.TokenData{}))

		cb.TxOut[0].Value += int64(lowFee)
		txns = append(txns, spendTx)
	}

	// Put the spends in canonical order.
	slices.SortFunc(txns[1:], func(a, b *wire.MsgTx) int {
		ha, hb := a.TxHash(), b.TxHash()
		return ha.Compare(&hb)
	})

	// Create spendable outs to return at the end.
	outs := make([]*spendableOut, len(txns))
	for i, tx := range txns {
		out := makeSpendableOutForTx(tx, 0)
		outs[i] = &out
	}

	// Build the block.

	// Use a timestamp that is one second after the previous block unless
	// this is the first block in which case the current time is used.
	var ts time.Time
	if blockHeight == 1 {
		ts = time.Unix(time.Now().Unix(), 0)
	} else {
		ts = prev.MsgBlock().Header.Timestamp.Add(time.Second)
	}

	// Calculate merkle root.
	utilTxns := make([]*bchutil.Tx, 0, len(txns))
	for _, tx := range txns {
		utilTxns = append(utilTxns, bchutil.NewTx(tx))
	}
	merkles := BuildMerkleTreeStore(utilTxns)

	block := bchutil.NewBlock(&wire.MsgBlock{
		Header: wire.BlockHeader{
			Version:    1,
			PrevBlock:  *prev.Hash(),
			MerkleRoot: *merkles[len(merkles)-1],
			Bits:       chain.chainParams.PowLimitBits,
			Timestamp:  ts,
			Nonce:      0, // To be solved.
		},
		Transactions: txns,
	})
	block.SetHeight(blockHeight)

	// Solve the block.
	if !solveBlock(&block.MsgBlock().Header) {
		panic(fmt.Sprintf("Unable to solve block at height %d", blockHeight))
	}

	_, _, err = chain.ProcessBlock(block, BFNone)
	if err != nil {
		panic(err)
	}

	return block, outs
}

// assertConsistencyState asserts the utxo consistency states of the blockchain.
func assertConsistencyState(t *testing.T, chain *BlockChain, code byte, hash *chainhash.Hash) {
	var actualCode byte
	var actualHash *chainhash.Hash
	err := chain.db.View(func(dbTx database.Tx) (err error) {
		actualCode, actualHash, err = dbFetchUtxoStateConsistency(dbTx)
		return
	})
	if err != nil {
		t.Fatalf("Error fetching utxo state consistency: %v", err)
	}
	if actualCode != code {
		t.Fatalf("Unexpected consistency code: %d instead of %d",
			actualCode, code)
	}
	if !actualHash.IsEqual(hash) {
		t.Fatalf("Unexpected consistency hash: %v instead of %v",
			actualHash, hash)
	}
}

func parseOutpointKey(b []byte) wire.OutPoint {
	op := wire.OutPoint{}
	copy(op.Hash[:], b[:chainhash.HashSize])
	idx, _ := deserializeVLQ(b[chainhash.HashSize:])
	op.Index = uint32(idx)
	return op
}

// assertNbEntriesOnDisk asserts that the total number of utxo entries on the
// disk is equal to the given expected number.
func assertNbEntriesOnDisk(t *testing.T, chain *BlockChain, expectedNumber int) {
	t.Log("Asserting nb entries on disk...")
	var nb int
	err := chain.db.View(func(dbTx database.Tx) error {
		cursor := dbTx.Metadata().Bucket(utxoSetBucketName).Cursor()
		nb = 0
		for b := cursor.First(); b; b = cursor.Next() {
			nb++
			entry, err := DeserializeUtxoEntry(cursor.Value())
			if err != nil {
				t.Fatalf("Failed to deserialize entry: %v", err)
			}
			outpoint := parseOutpointKey(cursor.Key())
			t.Log(outpoint.String())
			t.Log(spew.Sdump(entry))
		}
		return nil
	})
	if err != nil {
		t.Fatalf("Error fetching utxo entries: %v", err)
	}
	if nb != expectedNumber {
		t.Fatalf("Expected %d elements in the UTXO set, but found %d",
			expectedNumber, nb)
	}
	t.Log("Assertion done")
}

// utxoCacheTestChain creates a test BlockChain to be used for utxo cache tests.
// It uses the regression test parameters, a coin maturity of 1 block and sets
// the cache size limit to 10 MiB.
func utxoCacheTestChain(testName string) (*BlockChain, *chaincfg.Params, func()) {
	params := chaincfg.RegressionNetParams
	chain, tearDown, err := chainSetup(testName, &params)
	if err != nil {
		panic(fmt.Sprintf("error loading blockchain with database: %v", err))
	}

	chain.TstSetCoinbaseMaturity(1)
	chain.utxoCache.maxTotalMemoryUsage = 10 * 1024 * 1024

	return chain, &params, tearDown
}

func TestUtxoCache_SimpleFlush(t *testing.T) {
	chain, params, tearDown := utxoCacheTestChain("TestUtxoCache_SimpleFlush")
	defer tearDown()
	cache := chain.utxoCache
	tip := bchutil.NewBlock(params.GenesisBlock)

	// The chainSetup init triggered write of consistency status of genesis.
	assertConsistencyState(t, chain, ucsConsistent, params.GenesisHash)
	assertNbEntriesOnDisk(t, chain, 0)

	// LastFlushHash starts with genesis.
	if cache.lastFlushHash != *params.GenesisHash {
		t.Fatalf("lastFlushHash before first flush expected to be "+
			"genesis block hash, instead was %v", cache.lastFlushHash)
	}

	// First, add 10 utxos without flushing.
	for range 10 {
		tip, _ = addBlock(chain, tip, nil)
	}
	if len(cache.cachedEntries) != 10 {
		t.Fatalf("Expected 10 entries, has %d instead", len(cache.cachedEntries))
	}

	// All elements should be fresh and modified.
	for outpoint, elem := range cache.cachedEntries {
		if elem == nil {
			t.Fatalf("Unexpected nil entry found for %v", outpoint)
		}
		if elem.packedFlags&tfModified == 0 {
			t.Fatal("Entry should be marked mofified")
		}
		if elem.packedFlags&tfFresh == 0 {
			t.Fatal("Entry should be marked fresh")
		}
	}

	// Not flushed yet.
	assertConsistencyState(t, chain, ucsConsistent, params.GenesisHash)
	assertNbEntriesOnDisk(t, chain, 0)

	// Flush.
	if err := chain.FlushCachedState(FlushRequired); err != nil {
		t.Fatalf("unexpected error while flushing cache: %v", err)
	}
	if len(cache.cachedEntries) != 0 {
		t.Fatalf("Expected 0 entries, has %d instead", len(cache.cachedEntries))
	}
	assertConsistencyState(t, chain, ucsConsistent, tip.Hash())
	assertNbEntriesOnDisk(t, chain, 10)
}

func TestUtxoCache_ThresholdPeriodicFlush(t *testing.T) {
	chain, params, tearDown := utxoCacheTestChain("TestUtxoCache_ThresholdPeriodicFlush")
	defer tearDown()
	cache := chain.utxoCache
	tip := bchutil.NewBlock(params.GenesisBlock)

	// Set the limit to the size of 10 empty elements.  This will trigger
	// flushing when adding 10 non-empty elements.
	cache.maxTotalMemoryUsage = (*UtxoEntry)(nil).memoryUsage() * 10

	// Add 10 elems and let it exceed the threshold.
	var flushedAt *chainhash.Hash
	for range 10 {
		tip, _ = addBlock(chain, tip, nil)
		if len(cache.cachedEntries) == 0 {
			flushedAt = tip.Hash()
		}
	}

	// Should have flushed in the meantime.
	if flushedAt == nil {
		t.Fatal("should have flushed")
	}
	assertConsistencyState(t, chain, ucsConsistent, flushedAt)
	if len(cache.cachedEntries) >= 10 {
		t.Fatalf("Expected less than 10 entries, has %d instead",
			len(cache.cachedEntries))
	}

	// Make sure flushes on periodic.
	cache.maxTotalMemoryUsage = (90*cache.totalMemoryUsage())/100 - 1
	if err := chain.FlushCachedState(FlushPeriodic); err != nil {
		t.Fatalf("unexpected error while flushing cache: %v", err)
	}
	if len(cache.cachedEntries) != 0 {
		t.Fatalf("Expected 0 entries, has %d instead", len(cache.cachedEntries))
	}
	assertConsistencyState(t, chain, ucsConsistent, tip.Hash())
	assertNbEntriesOnDisk(t, chain, 10)
}

func TestUtxoCache_Reorg(t *testing.T) {
	chain, params, tearDown := utxoCacheTestChain("TestUtxoCache_Reorg")
	defer tearDown()
	tip := bchutil.NewBlock(params.GenesisBlock)

	// Create base blocks 1 and 2 that will not be reorged.
	// Spend the outputs of block 1.
	var emptySpendableOuts []*spendableOut
	b1, spendableOuts1 := addBlock(chain, tip, emptySpendableOuts)
	b2, spendableOuts2 := addBlock(chain, b1, spendableOuts1)
	t.Log(spew.Sdump(spendableOuts2))
	//                 db       cache
	// block 1:                  stxo
	// block 2:                  utxo

	// Commit the two base blocks to DB
	if err := chain.FlushCachedState(FlushRequired); err != nil {
		t.Fatalf("unexpected error while flushing cache: %v", err)
	}
	//                 db       cache
	// block 1:       stxo
	// block 2:       utxo
	assertConsistencyState(t, chain, ucsConsistent, b2.Hash())
	assertNbEntriesOnDisk(t, chain, len(spendableOuts2))

	// Add blocks 3 and 4 that will be orphaned.
	// Spend the outputs of block 2 and 3a.
	b3a, spendableOuts3 := addBlock(chain, b2, spendableOuts2)
	addBlock(chain, b3a, spendableOuts3)
	//                 db       cache
	// block 1:       stxo
	// block 2:       utxo       stxo      << these are left spent without flush
	// ---
	// block 3a:                 stxo
	// block 4a:                 utxo

	// Build an alternative chain of blocks 3 and 4 + new 5th, spending none of the outputs
	b3b, altSpendableOuts3 := addBlock(chain, b2, nil)
	b4b, altSpendableOuts4 := addBlock(chain, b3b, nil)
	b5b, altSpendableOuts5 := addBlock(chain, b4b, nil)
	totalSpendableOuts := spendableOuts2[:]
	totalSpendableOuts = append(totalSpendableOuts, altSpendableOuts3...)
	totalSpendableOuts = append(totalSpendableOuts, altSpendableOuts4...)
	totalSpendableOuts = append(totalSpendableOuts, altSpendableOuts5...)
	t.Log(spew.Sdump(totalSpendableOuts))
	//                 db       cache
	// block 1:       stxo
	// block 2:       utxo       utxo     << now they should become utxo
	// ---
	// block 3b:                 utxo
	// block 4b:                 utxo
	// block 5b:                 utxo

	if err := chain.FlushCachedState(FlushRequired); err != nil {
		t.Fatalf("unexpected error while flushing cache: %v", err)
	}
	//                 db       cache
	// block 1:       stxo
	// block 2:       utxo
	// ---
	// block 3b:      utxo
	// block 4b:      utxo
	// block 5b:      utxo
	assertConsistencyState(t, chain, ucsConsistent, b5b.Hash())
	assertNbEntriesOnDisk(t, chain, len(totalSpendableOuts))
}

func TestUtxoCache_InitConsistentState(t *testing.T) {
	// First we are going to simulate a hard shutdown where the utxo cache has
	// entries (spends plus new utxos) that are not persisted to the database.
	//
	// On next startup the chain height should be ahead of the utxo set height
	// and this should trigger the utxo set on disk to be rolled forward using
	// the blocks from the chain.
	t.Run("Hard shutdown before flush", func(t *testing.T) {
		chain, params, tearDown := utxoCacheTestChain("TestUtxoCache_InitConsistentState")
		defer tearDown()
		tip := bchutil.NewBlock(params.GenesisBlock)

		// Create base blocks 1 and 2 and flush to disk.
		var emptySpendableOuts []*spendableOut
		b1, spendableOuts1 := addBlock(chain, tip, emptySpendableOuts)
		b2, spendableOuts2 := addBlock(chain, b1, spendableOuts1)
		t.Log(spew.Sdump(spendableOuts2))
		//                 db       cache
		// block 1:                  stxo
		// block 2:                  utxo

		if err := chain.FlushCachedState(FlushRequired); err != nil {
			t.Fatalf("unexpected error while flushing cache: %v", err)
		}

		//                 db       cache
		// block 1:       stxo
		// block 2:       utxo
		assertConsistencyState(t, chain, ucsConsistent, b2.Hash())
		assertNbEntriesOnDisk(t, chain, len(spendableOuts2))

		// Add blocks 3 and 4.
		// Spend the outputs of block 2 and 3.
		b3, spendableOuts3 := addBlock(chain, b2, spendableOuts2)
		b4, spendableOuts4 := addBlock(chain, b3, spendableOuts3)
		//                 db       cache
		// block 1:       stxo
		// block 2:       utxo       stxo      << these are left spent without flush
		// ---
		// block 3:                  stxo
		// block 4:                  utxo

		// At this point the chain should have blocks 1-4 saved on disk, but the utxo set
		// should only be persisted through block 2. Calling InitConsistentState at this point
		// should roll the utxo set forward to block 4.

		// Reset the utxo cache
		chain.utxoCache = newUtxoCache(chain.db, 10*1024*1024)

		err := chain.utxoCache.InitConsistentState(chain.bestChain.Tip(), chain.index, false, nil)
		if err != nil {
			t.Fatalf("failed to init utxo cache: %v", err)
		}

		//                 db       cache
		// block 1:       stxo
		// block 2:       stxo
		// block 3:       stxo
		// block 4:       utxo

		assertConsistencyState(t, chain, ucsConsistent, b4.Hash())
		assertNbEntriesOnDisk(t, chain, len(spendableOuts4))
	})

	// Next we are going to simulate a crash mid-flush where the state is left as ucsFlushOngoing.
	t.Run("Hard shutdown mid flush", func(t *testing.T) {
		chain, params, tearDown := utxoCacheTestChain("TestUtxoCache_InitConsistentState")
		defer tearDown()
		tip := bchutil.NewBlock(params.GenesisBlock)

		// Create base blocks 1 and 2 and flush to disk.
		var emptySpendableOuts []*spendableOut
		b1, spendableOuts1 := addBlock(chain, tip, emptySpendableOuts)
		b2, spendableOuts2 := addBlock(chain, b1, spendableOuts1)
		t.Log(spew.Sdump(spendableOuts2))
		//                 db       cache
		// block 1:                  stxo
		// block 2:                  utxo

		if err := chain.FlushCachedState(FlushRequired); err != nil {
			t.Fatalf("unexpected error while flushing cache: %v", err)
		}

		//                 db       cache
		// block 1:       stxo
		// block 2:       utxo
		assertConsistencyState(t, chain, ucsConsistent, b2.Hash())
		assertNbEntriesOnDisk(t, chain, len(spendableOuts2))

		// Add blocks 3 and 4.
		// Spend the outputs of block 2 and 3.
		b3, spendableOuts3 := addBlock(chain, b2, spendableOuts2)
		b4, spendableOuts4 := addBlock(chain, b3, spendableOuts3)
		//                 db       cache
		// block 1:       stxo
		// block 2:       utxo       stxo      << these are left spent without flush
		// ---
		// block 3:                  stxo
		// block 4:                  utxo

		// At this point the chain should have blocks 1-4 saved on disk, but the utxo set
		// should only be persisted through block 2.

		// Now we're going to manually save one utxo and delete one spend and then stop,
		// simulating a hard shutdown.

		addedUtxo, deletedSpend := false, false
		err := chain.db.Update(func(dbTx database.Tx) error {
			for outpoint, entry := range chain.utxoCache.cachedEntries {
				if entry == nil {
					continue
				}
				if entry.IsSpent() && !deletedSpend {
					if err := dbDeleteUtxoEntries(dbTx, []wire.OutPoint{outpoint}); err != nil {
						return err
					}
					deletedSpend = true
				}
				if !entry.IsSpent() && !addedUtxo {
					if err := dbPutUtxoEntries(dbTx, map[wire.OutPoint]*UtxoEntry{outpoint: entry}); err != nil {
						return err
					}
					addedUtxo = true
				}
				if deletedSpend && addedUtxo {
					break
				}
			}

			return dbPutUtxoStateConsistency(dbTx, ucsFlushOngoing, &chain.utxoCache.lastFlushHash)
		})
		if err != nil {
			t.Fatalf("unexpected error while puting utxo state to db: %v", err)
		}

		// Reset the utxo cache
		chain.utxoCache = newUtxoCache(chain.db, 10*1024*1024)

		err = chain.utxoCache.InitConsistentState(chain.bestChain.Tip(), chain.index, false, nil)
		if err != nil {
			t.Fatalf("failed to init utxo cache: %v", err)
		}

		//                 db       cache
		// block 1:       stxo
		// block 2:       stxo
		// block 3:       stxo
		// block 4:       utxo

		assertConsistencyState(t, chain, ucsConsistent, b4.Hash())
		assertNbEntriesOnDisk(t, chain, len(spendableOuts4))
	})

	// A status hash that is not in the best chain must be reported as an
	// error rather than walked past the genesis block.
	t.Run("Status hash not in best chain", func(t *testing.T) {
		chain, params, tearDown := utxoCacheTestChain("TestUtxoCache_InitConsistentState")
		defer tearDown()
		tip := bchutil.NewBlock(params.GenesisBlock)

		var emptySpendableOuts []*spendableOut
		addBlock(chain, tip, emptySpendableOuts)

		unknownHash := chainhash.Hash{0x01}
		err := chain.db.Update(func(dbTx database.Tx) error {
			return dbPutUtxoStateConsistency(dbTx, ucsConsistent, &unknownHash)
		})
		if err != nil {
			t.Fatalf("unexpected error while puting utxo state to db: %v", err)
		}

		chain.utxoCache = newUtxoCache(chain.db, 10*1024*1024)
		err = chain.utxoCache.InitConsistentState(chain.bestChain.Tip(), chain.index, false, nil)
		if _, ok := err.(AssertError); !ok {
			t.Fatalf("unexpected error: %v", err)
		}
	})
}

// TestUtxoCache_FlushReleasesMap checks that a full flush does not keep the
// memory of the cache's map once the map is empty.
func TestUtxoCache_FlushReleasesMap(t *testing.T) {
	chain, _, tearDown := utxoCacheTestChain("TestUtxoCache_FlushReleasesMap")
	defer tearDown()
	cache := chain.utxoCache

	heapAlloc := func() uint64 {
		runtime.GC()
		var ms runtime.MemStats
		runtime.ReadMemStats(&ms)
		return ms.HeapAlloc
	}
	before := heapAlloc()

	const n = 200000
	pkScript := []byte{0x51}
	for i := range n {
		var op wire.OutPoint
		binary.LittleEndian.PutUint64(op.Hash[:], uint64(i))
		entry := NewUtxoEntry(&wire.TxOut{Value: 1, PkScript: pkScript}, 1, false)
		if err := cache.addEntry(op, entry, false); err != nil {
			t.Fatal(err)
		}
	}
	filled := heapAlloc()

	// Any hash other than the last flushed one makes flush run.
	if err := cache.flush(&BestState{Hash: chainhash.Hash{1}}); err != nil {
		t.Fatal(err)
	}
	if len(cache.cachedEntries) != 0 {
		t.Fatalf("expected empty cache, got %d entries", len(cache.cachedEntries))
	}
	after := heapAlloc()

	// The flushed entries stay in the database write cache until it is
	// flushed, so measure only what dropping the cache's map would free.
	cache.cachedEntries = make(map[wire.OutPoint]*UtxoEntry)
	mapKept := int64(after) - int64(heapAlloc())
	grown := filled - before
	t.Logf("cache grew by %d KiB, its emptied map still held %d KiB",
		grown/1024, mapKept/1024)
	if mapKept > int64(grown/10) {
		t.Fatalf("emptied map still held %d KiB after a full flush",
			mapKept/1024)
	}
}

// TestUtxoCache_FetchEntryUncached ensures FetchUtxoEntryUncached returns
// the same entries as FetchUtxoEntry without adding to the cache.
func TestUtxoCache_FetchEntryUncached(t *testing.T) {
	chain, params, tearDown := utxoCacheTestChain("TestUtxoCache_FetchEntryUncached")
	defer tearDown()
	cache := chain.utxoCache
	tip := bchutil.NewBlock(params.GenesisBlock)

	tip, flushedOuts := addBlock(chain, tip, nil)
	if err := chain.FlushCachedState(FlushRequired); err != nil {
		t.Fatalf("FlushCachedState: %v", err)
	}
	_, cachedOuts := addBlock(chain, tip, nil)
	if len(cache.cachedEntries) != 1 {
		t.Fatalf("got %d cached entries, want 1", len(cache.cachedEntries))
	}

	missing := wire.OutPoint{Hash: chainhash.Hash{1}}
	outpoints := []wire.OutPoint{
		flushedOuts[0].prevOut,
		cachedOuts[0].prevOut,
		missing,
	}
	entries := make([]*UtxoEntry, len(outpoints))
	for i, op := range outpoints {
		entry, err := chain.FetchUtxoEntryUncached(op)
		if err != nil {
			t.Fatalf("FetchUtxoEntryUncached(%v): %v", op, err)
		}
		entries[i] = entry
	}
	if len(cache.cachedEntries) != 1 {
		t.Fatalf("got %d cached entries after FetchUtxoEntryUncached, "+
			"want 1", len(cache.cachedEntries))
	}

	for i, op := range outpoints {
		entry := entries[i]
		want, err := chain.FetchUtxoEntry(op)
		if err != nil {
			t.Fatalf("FetchUtxoEntry(%v): %v", op, err)
		}
		if (entry == nil) != (op == missing) || (want == nil) != (op == missing) {
			t.Fatalf("%v: got %v, want %v", op, entry, want)
		}
		if entry != nil && (entry.Amount() != want.Amount() ||
			entry.BlockHeight() != want.BlockHeight() ||
			entry.IsCoinBase() != want.IsCoinBase() ||
			!bytes.Equal(entry.PkScript(), want.PkScript())) {

			t.Fatalf("%v: got %+v, want %+v", op, entry, want)
		}
	}
}

// viewCountingDB is a database that counts its read transactions.
type viewCountingDB struct {
	database.DB
	views int
}

func (db *viewCountingDB) View(fn func(database.Tx) error) error {
	db.views++
	return db.DB.View(fn)
}

// TestUtxoCache_FetchUnspentOutputOfTx ensures FetchUnspentOutputOfTx finds an
// unspent output of a transaction at any index, in the cache or in the
// database, where the cache's state overrides the database's, that it reads
// the database once, and that it adds nothing to the cache.
func TestUtxoCache_FetchUnspentOutputOfTx(t *testing.T) {
	chain, _, tearDown := utxoCacheTestChain("TestUtxoCache_FetchUnspentOutputOfTx")
	defer tearDown()
	cache := chain.utxoCache
	db := &viewCountingDB{DB: cache.db}
	cache.db = db
	defer func() { cache.db = db.DB }()

	newEntry := func(height int32) *UtxoEntry {
		return NewUtxoEntry(wire.NewTxOut(1000, opTrueScript, wire.TokenData{}),
			height, false)
	}
	outpoint := func(hash byte, index uint32) wire.OutPoint {
		return wire.OutPoint{Hash: chainhash.Hash{hash}, Index: index}
	}
	spent := newEntry(20)
	spent.Spend()
	next := chainhash.Hash{4}
	next[chainhash.HashSize-1] = 1

	// 1: in the database only.  2: in the database, its first output
	// spent in the cache.  3: in the database and loaded into the cache
	// during the call.  4: none, with outputs of the next hash in the
	// database.  5 and 6: in the cache only, past the first chunk and at
	// the last index a transaction can have.  7: spent in the cache.
	stored := map[wire.OutPoint]*UtxoEntry{
		outpoint(1, 5): newEntry(10),
		outpoint(2, 0): newEntry(20),
		outpoint(2, 2): newEntry(21),
		outpoint(3, 1): newEntry(30),
		{Hash: next}:   newEntry(40),
	}
	err := cache.db.Update(func(dbTx database.Tx) error {
		return dbPutUtxoEntries(dbTx, stored)
	})
	if err != nil {
		t.Fatal(err)
	}
	cache.cachedEntries[outpoint(2, 0)] = spent
	cache.cachedEntries[outpoint(5, utxoScanChunk+44)] = newEntry(50)
	cache.cachedEntries[outpoint(6, maxTxOutputs-1)] = newEntry(60)
	cache.cachedEntries[outpoint(7, 0)] = nil
	numCached := len(cache.cachedEntries)

	for _, test := range []struct {
		hash   byte
		height int32
		load   bool
	}{
		{1, 10, false},
		{2, 21, false},
		{3, 30, true},
		{4, 0, false},
		{5, 50, false},
		{6, 60, false},
		{7, 0, false},
	} {
		if test.load {
			unspentOutputScanHook = func() {
				cache.cachedEntries[outpoint(3, 1)] = stored[outpoint(3, 1)].Clone()
				numCached++
			}
		}
		db.views = 0
		entry, err := chain.FetchUnspentOutputOfTx(&chainhash.Hash{test.hash})
		unspentOutputScanHook = nil
		if err != nil {
			t.Fatalf("%d: %v", test.hash, err)
		}
		if (entry == nil) != (test.height == 0) || entry != nil && entry.BlockHeight() != test.height {
			t.Fatalf("%d: got %+v, want height %d", test.hash, entry, test.height)
		}
		if db.views > 1 {
			t.Fatalf("%d: %d database reads", test.hash, db.views)
		}
		if len(cache.cachedEntries) != numCached {
			t.Fatalf("%d: %d cached entries, want %d", test.hash,
				len(cache.cachedEntries), numCached)
		}
	}
}

// dbHasUtxoEntry returns whether the utxo set in the database holds the
// output, whatever the cache holds for it.
func dbHasUtxoEntry(t *testing.T, db database.DB, outpoint wire.OutPoint) bool {
	t.Helper()
	var entry *UtxoEntry
	err := db.View(func(dbTx database.Tx) error {
		var err error
		entry, err = dbFetchUtxoEntry(dbTx, outpoint)
		return err
	})
	if err != nil {
		t.Fatalf("failed to read the utxo set: %v", err)
	}
	return entry != nil
}

// TestUtxoCacheReaddedOutputSpent ensures that the output of a transaction,
// whose block is removed from the best chain after a flush and which a block
// of the new best chain mines again, is removed from the utxo set in the
// database once a later block spends it, so that spending it again is
// rejected.  The transaction is mined again in a block the reorg attaches or
// in a later one, and the cache is flushed at different points.
func TestUtxoCacheReaddedOutputSpent(t *testing.T) {
	tests := []struct {
		name string

		// invalidate removes the old block with InvalidateBlock, after
		// which the new branch extends the best chain block by block.
		// Otherwise the second block of the new branch causes a reorg,
		// which attaches the first two.
		invalidate bool

		// remine and spend are the blocks of the new branch, counted from
		// 0, that mine the transaction again and spend its output.
		remine, spend int

		// flushAfter is the block of the new branch after which the
		// cache is flushed, or -1.
		flushAfter int
	}{
		{name: "mined again in a block the reorg attaches",
			remine: 0, spend: 2, flushAfter: -1},
		{name: "mined again in the block causing the reorg",
			remine: 1, spend: 2, flushAfter: -1},
		{name: "mined again after the reorg",
			remine: 2, spend: 3, flushAfter: -1},
		{name: "mined again and spent in one block after the reorg",
			remine: 2, spend: 2, flushAfter: -1},
		{name: "flushed before it is mined again",
			remine: 2, spend: 3, flushAfter: 1},
		{name: "flushed before it is spent",
			remine: 2, spend: 3, flushAfter: 2},
		{name: "mined again after invalidateblock", invalidate: true,
			remine: 0, spend: 1, flushAfter: -1},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			params := chaincfg.RegressionNetParams
			m := newRuleTestMiner(t, &params)
			flush := func() {
				t.Helper()
				if err := m.chain.FlushCachedState(FlushRequired); err != nil {
					t.Fatalf("flush: %v", err)
				}
			}

			// The transaction spends the coinbase of the first block and
			// is mined in the next one, which is flushed.
			b1 := m.build(nil)
			m.mustAccept(b1)
			value := b1.MsgBlock().Transactions[0].TxOut[0].Value - 1000
			tx := ruleTestSpend(wire.OutPoint{Hash: *b1.Transactions()[0].Hash()},
				value, 1)
			out := wire.OutPoint{Hash: tx.TxHash()}
			cb := m.coinbase(2)
			cb.TxOut[1] = ruleTestPadding(1)
			old := m.build(cb, tx)
			m.mustAccept(old)
			flush()
			if !dbHasUtxoEntry(t, m.chain.db, out) {
				t.Fatal("output not flushed to the database")
			}

			// Build the new branch on the first block.
			if test.invalidate {
				if err := m.chain.InvalidateBlock(old.Hash()); err != nil {
					t.Fatalf("InvalidateBlock: %v", err)
				}
			}
			m.tip, m.height = b1.MsgBlock(), 1
			for i := 0; i <= test.spend; i++ {
				cb := m.coinbase(m.height + 1)
				cb.TxOut[1] = ruleTestPadding(2)
				var txs []*wire.MsgTx
				if i == test.remine {
					txs = append(txs, tx)
				}
				if i == test.spend {
					txs = append(txs, ruleTestSpend(out, value-1000, 2))
				}
				m.mustAccept(m.build(cb, txs...))
				if i == test.flushAfter {
					flush()
				}
			}
			if m.chain.BestSnapshot().Hash != m.tip.BlockHash() {
				t.Fatal("the new branch is not the best chain")
			}

			// The spent output is gone from the database after the next
			// flush, and a block spending it again is rejected.
			flush()
			if dbHasUtxoEntry(t, m.chain.db, out) {
				t.Errorf("spent output %v left in the database", out)
			}
			err := m.accept(m.build(nil, ruleTestSpend(out, value-1000, 3)))
			if err == nil {
				t.Fatalf("block spending %v a second time accepted", out)
			}
			requireRuleError(t, err, ErrMissingTxOut)
		})
	}
}

// TestUtxoCacheMemoryAccounting checks the cache's memory usage against the
// heap it really uses, at sizes across the map's growth: just before it grows it
// takes about 69 bytes per entry, and just after, its peak of about 119.  The
// count can't be far under the heap at any of them, nor much over it.
func TestUtxoCacheMemoryAccounting(t *testing.T) {
	for _, n := range []int{13000, 15400, 55000, 61500, 214000, 241000, 428000} {
		t.Run(strconv.Itoa(n), func(t *testing.T) {
			testUtxoCacheMemoryAccounting(t, n)
		})
	}
}

func testUtxoCacheMemoryAccounting(t *testing.T, n int) {
	var category [32]byte
	category[0] = 1
	token := wire.TokenData{CategoryID: category, BitField: wire.HAS_NFT |
		wire.HAS_COMMITMENT_LENGTH | wire.HAS_AMOUNT, Amount: 1 << 40}

	// Entries the cache creates from transaction outputs.
	t.Run("created", func(t *testing.T) {
		checkUtxoCacheMemory(t, n, func(i int) *UtxoEntry {
			txOut := wire.NewTxOut(int64(i), make([]byte, 25), wire.TokenData{})
			if i%10 == 0 {
				txOut.TokenData = token
				txOut.TokenData.Commitment = make([]byte, 40)
			}
			return NewUtxoEntry(txOut, 1, false)
		})
	})

	// Token entries read from the database, which stores the token data
	// in front of the script.
	t.Run("loaded", func(t *testing.T) {
		src := NewUtxoEntry(wire.NewTxOut(1000, make([]byte, 25), token), 1, false)
		src.tokenData.Commitment = make([]byte, 40)
		serialized, err := serializeUtxoEntry(src)
		if err != nil {
			t.Fatal(err)
		}
		checkUtxoCacheMemory(t, n, func(int) *UtxoEntry {
			entry, err := DeserializeUtxoEntry(serialized)
			if err != nil {
				t.Fatal(err)
			}
			return entry
		})
	})
}

// checkUtxoCacheMemory adds n entries to a cache and checks its memory usage
// against the heap it frees when dropped.  The heap before the cache was made
// is no measure, as memory of earlier tests can be freed in the meantime.
func checkUtxoCacheMemory(t *testing.T, n int, newEntry func(i int) *UtxoEntry) {
	cache := newUtxoCache(nil, math.MaxUint64)
	for i := range n {
		op := wire.OutPoint{Hash: chainhash.Hash{byte(i), byte(i >> 8), byte(i >> 16)}}
		if err := cache.addEntry(op, newEntry(i), false); err != nil {
			t.Fatal(err)
		}
	}
	counted := cache.totalMemoryUsage()

	// What a sync.Pool holds is only freed by the second collection.
	var with, without runtime.MemStats
	runtime.GC()
	runtime.GC()
	runtime.ReadMemStats(&with)
	runtime.KeepAlive(cache)
	cache = nil
	runtime.GC()
	runtime.ReadMemStats(&without)
	heap := with.HeapAlloc - without.HeapAlloc

	// utxoMapEntrySize is below the map's measured peak, so the count can fall
	// a little under the heap just after the map grows.
	if counted < heap*96/100 || counted > heap*5/4 {
		t.Fatalf("%d entries: cache counts %d bytes, heap held %d", n, counted, heap)
	}
}

// TestDeserializeTokenUtxoScript checks that token entries read back keep
// their script and token data, and that the script doesn't share the
// serialized buffer.
func TestDeserializeTokenUtxoScript(t *testing.T) {
	var category [32]byte
	category[0] = 1
	token := wire.TokenData{CategoryID: category, BitField: wire.HAS_NFT |
		wire.HAS_COMMITMENT_LENGTH, Commitment: []byte{1, 2, 3}}
	pkScript := hexToBytes("76a914ee8bd501094a7d5ca318da2506de35e1cb025ddc88ac")

	prefix := token.TokenDataBuffer()
	script := append(prefix.Bytes(), pkScript...)
	serialized := make([]byte, 52, 52+len(script))
	binary.LittleEndian.PutUint32(serialized[36:], 100)
	binary.LittleEndian.PutUint64(serialized[40:], 1000)
	binary.LittleEndian.PutUint32(serialized[48:], uint32(len(script)))
	serialized = append(serialized, script...)

	_, entry, err := deserializeUtxoCommitmentFormat(serialized)
	if err != nil {
		t.Fatal(err)
	}
	clear(serialized)
	if !bytes.Equal(entry.PkScript(), pkScript) {
		t.Fatalf("script %x, want %x", entry.PkScript(), pkScript)
	}
	if !reflect.DeepEqual(entry.tokenData, token) {
		t.Fatalf("token data %v, want %v", entry.tokenData, token)
	}

	src := NewUtxoEntry(wire.NewTxOut(1000, pkScript, token), 100, false)
	serialized, err = serializeUtxoEntry(src)
	if err != nil {
		t.Fatal(err)
	}
	entry, err = DeserializeUtxoEntry(serialized)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(entry.PkScript(), pkScript) ||
		!reflect.DeepEqual(entry.tokenData, token) {
		t.Fatalf("got script %x, token data %v", entry.PkScript(),
			entry.tokenData)
	}
}

// TestDisconnectTokenUtxoScript checks that a token output restored from the
// spend journal keeps its script, and that the script doesn't share the
// journal's buffer.
func TestDisconnectTokenUtxoScript(t *testing.T) {
	var category [32]byte
	category[0] = 1
	token := wire.TokenData{CategoryID: category, BitField: wire.HAS_NFT |
		wire.HAS_COMMITMENT_LENGTH, Commitment: []byte{1, 2, 3}}
	pkScript := hexToBytes("76a914ee8bd501094a7d5ca318da2506de35e1cb025ddc88ac")
	prefix := token.TokenDataBuffer()
	stxos := []SpentTxOut{{Amount: 1000,
		PkScript: append(prefix.Bytes(), pkScript...), Height: 100}}

	coinbase := wire.NewMsgTx(1)
	coinbase.AddTxIn(wire.NewTxIn(wire.NewOutPoint(&chainhash.Hash{},
		math.MaxUint32), nil))
	coinbase.AddTxOut(wire.NewTxOut(1000, opTrueScript, wire.TokenData{}))
	spent := wire.OutPoint{Hash: chainhash.Hash{1}}
	spend := wire.NewMsgTx(1)
	spend.AddTxIn(wire.NewTxIn(&spent, nil))
	spend.AddTxOut(wire.NewTxOut(900, opTrueScript, wire.TokenData{}))
	block := bchutil.NewBlock(&wire.MsgBlock{
		Transactions: []*wire.MsgTx{coinbase, spend}})

	view := NewUtxoViewpoint()
	if err := disconnectTransactions(view, block, stxos); err != nil {
		t.Fatal(err)
	}
	clear(stxos[0].PkScript)
	entry := view.LookupEntry(spent)
	if entry == nil || !bytes.Equal(entry.PkScript(), pkScript) ||
		!reflect.DeepEqual(entry.tokenData, token) {
		t.Fatalf("restored entry %v, want script %x", entry, pkScript)
	}
}

// TestSizeClassesMatchRuntime checks the copy of Go's size classes against the
// runtime, as append rounds an allocation up to its size class, so that a Go
// upgrade that changes them fails here.
func TestSizeClassesMatchRuntime(t *testing.T) {
	previous := 0
	for _, class := range sizeClasses {
		// The first size past the class before finds a class the copy lacks.
		for _, n := range []int{previous + 1, int(class) - 1, int(class)} {
			if got, want := allocSize(n), uint64(cap(append([]byte(nil), make([]byte, n)...))); got != want {
				t.Errorf("allocSize(%d) = %d, the runtime allocates %d", n, got, want)
			}
		}
		previous = int(class)
	}
}

// TestAllocSize checks allocSize against some of Go's size classes.
func TestAllocSize(t *testing.T) {
	for n, want := range map[int]uint64{0: 0, 1: 8, 25: 32, 120: 128,
		1025: 1152, 4097: 4864, 8193: 9472, 10000: 10240, 32768: 32768,
		32769: 40960} {
		if got := allocSize(n); got != want {
			t.Errorf("allocSize(%d) = %d, want %d", n, got, want)
		}
	}
}

// TestUtxoViewpointPruneClearsFlags verifies that UtxoViewpoint.prune clears
// both tfModified and tfFresh idempotently instead of toggling tfModified back
// on or leaving tfFresh set on repeated commits of the same view.
func TestUtxoViewpointPruneClearsFlags(t *testing.T) {
	view := NewUtxoViewpoint()
	op := wire.OutPoint{Hash: chainhash.Hash{1}, Index: 0}
	view.entries[op] = &UtxoEntry{
		amount:      1000,
		pkScript:    opTrueScript,
		blockHeight: 1,
		packedFlags: tfModified | tfFresh,
	}

	view.prune()
	e := view.LookupEntry(op)
	if e == nil {
		t.Fatal("unspent entry was unexpectedly removed by prune")
	}
	if e.isModified() || e.isFresh() {
		t.Fatalf("after first prune: modified=%v fresh=%v, want false false",
			e.isModified(), e.isFresh())
	}

	// A second prune on the untouched entry must leave both flags cleared.
	view.prune()
	e = view.LookupEntry(op)
	if e == nil {
		t.Fatal("unspent entry was unexpectedly removed by second prune")
	}
	if e.isModified() || e.isFresh() {
		t.Fatalf("after second prune: modified=%v fresh=%v, want false false",
			e.isModified(), e.isFresh())
	}
}

// TestUtxoCache_MultiBlockReorgNoOverwriteWarning ensures that multi-block
// reorganizations (which reuse a single UtxoViewpoint across multiple
// Commit/prune calls) do not trigger false "attempted to overwrite existing
// unspent entry" warnings and leave the UTXO cache and flushed DB consistent.
func TestUtxoCache_MultiBlockReorgNoOverwriteWarning(t *testing.T) {
	chain, params, tearDown := utxoCacheTestChain("TestUtxoCache_MultiBlockReorgNoOverwriteWarning")
	defer tearDown()
	chain.parkDeepReorg = false

	var logBuf bytes.Buffer
	backend := bchlog.NewBackend(&logBuf)
	logger := backend.Logger("CHAN")
	logger.SetLevel(bchlog.LevelWarn)
	oldLog := log
	UseLogger(logger)
	t.Cleanup(func() { UseLogger(oldLog) })

	// addBranchBlock builds a block like addBlock but tags the coinbase so
	// competing branches at the same height produce distinct coinbase txids.
	addBranchBlock := func(prev *bchutil.Block, tag int64, spends []*spendableOut) (*bchutil.Block, []*spendableOut) {
		t.Helper()
		blockHeight := prev.Height() + 1
		txns := make([]*wire.MsgTx, 0, 1+len(spends))

		coinbaseScript, err := txscript.NewScriptBuilder().
			AddInt64(int64(blockHeight)).
			AddInt64(tag).Script()
		if err != nil {
			t.Fatal(err)
		}
		cb := wire.NewMsgTx(1)
		cb.AddTxIn(&wire.TxIn{
			PreviousOutPoint: *wire.NewOutPoint(&chainhash.Hash{}, wire.MaxPrevOutIndex),
			Sequence:         wire.MaxTxInSequenceNum,
			SignatureScript:  coinbaseScript,
		})
		cb.AddTxOut(&wire.TxOut{
			Value:    legacySubsidy(blockHeight, chain.chainParams),
			PkScript: opTrueScript,
		})
		if size := cb.SerializeSize(); size < MagneticAnomalyMinTransactionSize {
			cb.TxIn[0].SignatureScript = append(cb.TxIn[0].SignatureScript,
				make([]byte, MagneticAnomalyMinTransactionSize-size)...)
		}
		txns = append(txns, cb)

		for _, spend := range spends {
			spendTx := wire.NewMsgTx(1)
			spendTx.AddTxIn(&wire.TxIn{
				PreviousOutPoint: spend.prevOut,
				Sequence:         wire.MaxTxInSequenceNum,
			})
			spendTx.AddTxOut(wire.NewTxOut(int64(spend.amount-lowFee),
				opTrueScript, wire.TokenData{}))
			spendTx.AddTxOut(wire.NewTxOut(0, uniqueOpReturnScript(), wire.TokenData{}))
			cb.TxOut[0].Value += int64(lowFee)
			txns = append(txns, spendTx)
		}
		slices.SortFunc(txns[1:], func(a, b *wire.MsgTx) int {
			ha, hb := a.TxHash(), b.TxHash()
			return ha.Compare(&hb)
		})
		outs := make([]*spendableOut, len(txns))
		utilTxns := make([]*bchutil.Tx, len(txns))
		for i, tx := range txns {
			out := makeSpendableOutForTx(tx, 0)
			outs[i] = &out
			utilTxns[i] = bchutil.NewTx(tx)
		}
		merkles := BuildMerkleTreeStore(utilTxns)
		ts := prev.MsgBlock().Header.Timestamp.Add(time.Duration(1+tag) * time.Second)
		if blockHeight == 1 {
			ts = time.Unix(time.Now().Unix(), 0)
		}
		block := bchutil.NewBlock(&wire.MsgBlock{
			Header: wire.BlockHeader{
				Version:    1,
				PrevBlock:  *prev.Hash(),
				MerkleRoot: *merkles[len(merkles)-1],
				Bits:       chain.chainParams.PowLimitBits,
				Timestamp:  ts,
			},
			Transactions: txns,
		})
		block.SetHeight(blockHeight)
		if !solveBlock(&block.MsgBlock().Header) {
			t.Fatalf("unable to solve block at height %d", blockHeight)
		}
		if _, _, err := chain.ProcessBlock(block, BFNone); err != nil {
			t.Fatalf("ProcessBlock(%d, tag=%d): %v", blockHeight, tag, err)
		}
		return block, outs
	}

	// Build a common prefix (height 1..2) and flush to DB so the reorg
	// exercises both flushed and cached entries.
	genesis := bchutil.NewBlock(params.GenesisBlock)
	base1, base1Outs := addBranchBlock(genesis, 1, nil)
	base2, base2Outs := addBranchBlock(base1, 1, nil)
	if err := chain.FlushCachedState(FlushRequired); err != nil {
		t.Fatalf("FlushCachedState: %v", err)
	}

	// Branch A: 2 blocks (heights 3..4) spending base1Outs[0] in A1 and
	// base2Outs[0] in A2.
	a1, a1Outs := addBranchBlock(base2, 10, base1Outs)
	a2, a2Outs := addBranchBlock(a1, 10, base2Outs)
	if got := chain.BestSnapshot().Hash; got != *a2.Hash() {
		t.Fatalf("expected tip at a2, got %v", got)
	}

	// Branch B: 3 blocks (heights 3..5) from base2, causing a 2-block detach
	// and 3-block attach (5 Commit/prune calls on the same UtxoViewpoint).
	b1, b1Outs := addBranchBlock(base2, 20, base1Outs)
	b2, b2Outs := addBranchBlock(b1, 20, nil)
	b3, b3Outs := addBranchBlock(b2, 20, nil)
	if got := chain.BestSnapshot().Hash; got != *b3.Hash() {
		t.Fatalf("expected tip at b3 after 2->3 reorg, got %v", got)
	}

	// Branch C: 4 blocks (heights 3..6) from base2, causing a 3-block detach
	// and 4-block attach (7 Commit/prune calls on the same UtxoViewpoint).
	c1, c1Outs := addBranchBlock(base2, 30, nil)
	c2, c2Outs := addBranchBlock(c1, 30, base2Outs)
	c3, c3Outs := addBranchBlock(c2, 30, nil)
	c4, c4Outs := addBranchBlock(c3, 30, nil)
	if got := chain.BestSnapshot().Hash; got != *c4.Hash() {
		t.Fatalf("expected tip at c4 after 3->4 reorg, got %v", got)
	}

	if warnings := logBuf.String(); strings.Contains(warnings, "attempted to overwrite existing unspent entry") {
		t.Fatalf("unexpected UTXO cache overwrite warning(s) during multi-block reorg:\n%s", warnings)
	}

	// Verify expected UTXO presence both before and after flushing to disk:
	// - base1Outs[0] was restored when disconnecting branch B (not spent on C)
	// - base2Outs[0] was spent on C2
	// - branch A & B outputs are absent
	// - branch C outputs are present
	checkUtxos := func(stage string) {
		t.Helper()
		wantPresent := []wire.OutPoint{
			base1Outs[0].prevOut,
			c1Outs[0].prevOut,
			c2Outs[0].prevOut,
			c3Outs[0].prevOut,
			c4Outs[0].prevOut,
		}
		for _, op := range wantPresent {
			e, err := chain.FetchUtxoEntry(op)
			if err != nil {
				t.Fatalf("%s: FetchUtxoEntry(%v): %v", stage, op, err)
			}
			if e == nil || e.IsSpent() {
				t.Errorf("%s: expected outpoint %v to be unspent", stage, op)
			}
		}
		wantAbsent := []wire.OutPoint{
			base2Outs[0].prevOut,
			a1Outs[0].prevOut,
			a2Outs[0].prevOut,
			b1Outs[0].prevOut,
			b2Outs[0].prevOut,
			b3Outs[0].prevOut,
		}
		for _, op := range wantAbsent {
			e, err := chain.FetchUtxoEntry(op)
			if err != nil {
				t.Fatalf("%s: FetchUtxoEntry(%v): %v", stage, op, err)
			}
			if e != nil && !e.IsSpent() {
				t.Errorf("%s: expected outpoint %v to be spent/absent", stage, op)
			}
		}
	}

	checkUtxos("cached")
	if err := chain.FlushCachedState(FlushRequired); err != nil {
		t.Fatalf("FlushCachedState post-reorg: %v", err)
	}
	checkUtxos("flushed")
}
