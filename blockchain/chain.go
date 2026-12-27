// Copyright (c) 2013-2018 The btcsuite developers
// Copyright (c) 2015-2018 The Decred developers
// Use of this source code is governed by an ISC
// license that can be found in the LICENSE file.

package blockchain

import (
	"bytes"
	"container/list"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"math/big"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gcash/bchd/chaincfg"
	"github.com/gcash/bchd/chaincfg/chainhash"
	"github.com/gcash/bchd/database"
	"github.com/gcash/bchd/txscript"
	"github.com/gcash/bchd/wire"
	"github.com/gcash/bchutil"
)

const (
	// maxOrphanBlocks is the maximum number of orphan blocks that can be
	// queued.
	maxOrphanBlocks = 100

	// minOrphanBytesLimit is the minimum limit on the total serialized
	// size of the orphan blocks.
	minOrphanBytesLimit = 64000000
)

// BlockLocator is used to help locate a specific block.  The algorithm for
// building the block locator is to add the hashes in reverse order until
// the genesis block is reached.  In order to keep the list of locator hashes
// to a reasonable number of entries, first the most recent previous 12 block
// hashes are added, then the step is doubled each loop iteration to
// exponentially decrease the number of hashes as a function of the distance
// from the block being located.
//
// For example, assume a block chain with a side chain as depicted below:
//
//	genesis -> 1 -> 2 -> ... -> 15 -> 16  -> 17  -> 18
//	                              \-> 16a -> 17a
//
// The block locator for block 17a would be the hashes of blocks:
// [17a 16a 15 14 13 12 11 10 9 8 7 6 4 genesis]
type BlockLocator []*chainhash.Hash

// orphanBlock represents a block that we don't yet have the parent for.  It
// is a normal block plus an expiration time to prevent caching the orphan
// forever.
type orphanBlock struct {
	block       *bchutil.Block
	expiration  time.Time
	size        uint64
	unrequested bool
}

// BestState houses information about the current best block and other info
// related to the state of the main chain as it exists from the point of view of
// the current best block.
//
// The BestSnapshot method can be used to obtain access to this information
// in a concurrent safe manner and the data will not be changed out from under
// the caller when chain state changes occur as the function name implies.
// However, the returned snapshot must be treated as immutable since it is
// shared by all callers.
type BestState struct {
	Hash       chainhash.Hash // The hash of the block.
	Height     int32          // The height of the block.
	Bits       uint32         // The difficulty bits of the block.
	BlockSize  uint64         // The size of the block.
	NumTxns    uint64         // The number of txns in the block.
	TotalTxns  uint64         // The total number of txns in the chain.
	MedianTime time.Time      // Median time as per CalcPastMedianTime.

	Ticks             int64 // The ticks of the block.
	NextBlockInterval int64 // The target interval of the next block.
	Upgrade2027Active bool  // Whether the next block is a 1-minute block.

	// TickSchedule maps the heights of the chain to ticks, up to the next
	// block.
	TickSchedule TickSchedule
}

// newBestState returns a new best stats instance for the given parameters.
func newBestState(node *blockNode, sched TickSchedule, blockSize, numTxns,
	totalTxns uint64, medianTime time.Time) *BestState {

	return &BestState{
		Hash:              node.hash,
		Height:            node.height,
		Bits:              node.bits,
		BlockSize:         blockSize,
		NumTxns:           numTxns,
		TotalTxns:         totalTxns,
		MedianTime:        medianTime,
		Ticks:             node.ticks,
		NextBlockInterval: int64(node.nextInterval),
		Upgrade2027Active: isUpgrade2027Active(node),
		TickSchedule:      sched,
	}
}

// FlushMode is used to indicate the different urgency types for a flush.
type FlushMode uint8

const (
	// FlushRequired is the flush mode that means a flush must be performed
	// regardless of the cache state.  For example right before shutting down.
	FlushRequired FlushMode = iota
	// FlushPeriodic is the flush mode that means a flush can be performed
	// when it would be almost needed.  This is used to periodically signal when
	// no I/O heavy operations are expected soon, so there is time to flush.
	FlushPeriodic
	// FlushIfNeeded is the flush mode that means a flush must be performed only
	// if the cache is exceeding a safety threshold very close to its maximum
	// size.  This is used mostly internally in between operations that can
	// increase the cache size.
	FlushIfNeeded
)

// BlockChain provides functions for working with the bitcoin block chain.
// It includes functionality such as rejecting duplicate blocks, ensuring blocks
// follow all rules, orphan handling, checkpoint handling, and best chain
// selection with reorganization.
type BlockChain struct {
	// The following fields are set when the instance is created and can't
	// be changed afterwards, so there is no need to protect them with a
	// separate mutex.
	checkpoints         []chaincfg.Checkpoint
	checkpointsByHeight map[int32]*chaincfg.Checkpoint
	db                  database.DB
	chainParams         *chaincfg.Params
	timeSource          MedianTimeSource
	sigCache            *txscript.SigCache
	indexManager        IndexManager
	hashCache           *txscript.HashCache
	excessiveBlockSize  uint32
	notifyLookAhead     func(size uint64)

	// The following fields are calculated based upon the provided chain
	// parameters.  They are also set when the instance is created and
	// can't be changed afterwards, so there is no need to protect them with
	// a separate mutex.
	minRetargetTimespan int64 // target timespan / adjustment factor
	maxRetargetTimespan int64 // target timespan * adjustment factor
	blocksPerRetarget   int32 // target timespan / target time per block

	// chainLock protects concurrent access to the vast majority of the
	// fields in this struct below this point.
	chainLock sync.RWMutex

	// ablaState is the ABLA state after the chain tip, which sets the size
	// limit of the next block.  ablaSideCache holds the states after side
	// chain blocks.
	ablaConfig    ABLAConfig
	ablaState     ABLAState
	ablaSideCache map[chainhash.Hash]ABLAState

	// lookAheadFrom and lookAheadSize cache the block size look-ahead
	// notifyMaxBlockSizeLookAhead computes.
	lookAheadFrom ABLAState
	lookAheadSize uint64

	// These fields are related to the memory block index.  They both have
	// their own locks, however they are often also protected by the chain
	// lock to help prevent logic races when blocks are being processed.
	//
	// index houses the entire block index in memory.  The block index is
	// a tree-shaped structure.
	//
	// bestChain tracks the current active chain by making use of an
	// efficient chain view into the block index.
	index     *blockIndex
	bestChain *chainView

	// The utxoCache holds a cached view of the UTXO state of the chain.
	//
	// It has its own lock, however it is often also protected by the chain lock
	// to help prevent logic races when blocks are being processed.
	utxoCache *utxoCache

	// orphanLock protects the fields related to handling of orphan blocks.
	// They are protected by a combination of the chain lock and the orphan lock.
	orphanLock  sync.RWMutex
	orphans     map[chainhash.Hash]*orphanBlock
	prevOrphans map[chainhash.Hash][]*orphanBlock
	orphanBytes uint64

	// These fields are related to checkpoint handling.  They are protected
	// by the chain lock.
	nextCheckpoint *chaincfg.Checkpoint
	checkpointNode *blockNode

	// headers keeps the headers of blocks the chain doesn't have.  It is
	// protected by the chain lock.
	headers *headerTree

	// finalizedNode is the main chain block below which the chain can no
	// longer be reorged.  It is protected by the chain lock.
	finalizedNode     *blockNode
	maxReorgTicks     int64
	finalizationDelay time.Duration
	startTime         int64

	// finalizeQueue finds the block to finalize.  It is protected by the
	// chain lock.
	finalizeQueue receiveQueue

	// parkDeepReorg parks a block that would reorganize the chain more
	// than one block deep, and automaticUnparking unparks its chain once
	// it has enough work.
	parkDeepReorg      bool
	automaticUnparking bool

	// bestParked is the tip of the parked chain with the most work found
	// with more work than the main chain, as Bitcoin Cash Node tracks it.
	// It is left in place when its chain is unparked or connected, so it
	// is checked when read.  It is protected by chainLock.
	bestParked *blockNode

	// chooseChainAgain is set when a block switched the main chain to a
	// chain found invalid, so that the best chain is searched for again
	// once the block is processed.  It is protected by processLock.
	chooseChainAgain bool

	// upgrade2027ActivationTime is the network's activation time of the
	// 1-minute block upgrade, or its override.
	upgrade2027ActivationTime uint64

	// upgrade2027Node caches the last activation block of the 1-minute
	// block upgrade found by upgrade2027ActivationNode.
	upgrade2027Node atomic.Pointer[blockNode]

	// unvalidatedNode is the first main chain block past the activation
	// block that a release without the 1-minute block upgrade connected, or
	// nil.  It is protected by the chain lock.
	unvalidatedNode *blockNode

	// The state is used as a fairly efficient way to cache information
	// about the current best chain state that is returned to callers when
	// requested.  It operates on the principle of MVCC such that any time a
	// new block becomes the best block, the state pointer is replaced with
	// a new struct and the old state is left untouched.  In this way,
	// multiple callers can be pointing to different best chain states.
	// This is acceptable for most callers because the state is only being
	// queried at a specific point in time.
	//
	// In addition, some of the fields are stored in the database so the
	// chain state can be quickly reconstructed on load.
	stateLock     sync.RWMutex
	stateSnapshot *BestState

	// disconnects counts the blocks disconnected from the main chain.  It
	// is raised as each disconnection starts, with the chain lock held, and
	// read without it.
	disconnects atomic.Uint64

	// finishedInitialDownload is set the first time IsInitialBlockDownload
	// finds the chain current, and is never cleared.
	finishedInitialDownload atomic.Bool

	// shutdownRequest is closed, once, when a failure to write the chain
	// state requires the process to shut down.
	shutdownRequest     chan struct{}
	shutdownRequestOnce sync.Once

	// processLock is held throughout each change to the chain, which
	// ProcessBlock, InvalidateBlock, ReconsiderBlock, ParkBlock,
	// UnparkBlock, FinalizeBlock and AddHeader make, and is taken before
	// chainLock.  A change releases chainLock while it sends a
	// notification, so that the callbacks can call into the chain, though
	// they can't make a change, and processLock keeps the other changes
	// out meanwhile: none starts in the middle of another, and the
	// notifications are sent serially.
	processLock sync.Mutex

	// The following caches are used to efficiently keep track of the
	// current deployment threshold state of each rule change deployment.
	//
	// This information is stored in the database so it can be quickly
	// reconstructed on load.
	//
	// warningCaches caches the current deployment threshold state for blocks
	// in each of the **possible** deployments.  This is used in order to
	// detect when new unrecognized rule changes are being voted on and/or
	// have been activated such as will be the case when older versions of
	// the software are being used
	//
	// deploymentCaches caches the current deployment threshold state for
	// blocks in each of the actively defined deployments.
	warningCaches    []thresholdStateCache
	deploymentCaches []thresholdStateCache

	// The following fields are used to determine if certain warnings have
	// already been shown.
	//
	// unknownRulesWarned refers to warnings due to unknown rules being
	// activated.
	//
	// unknownVersionsWarned refers to warnings due to unknown versions
	// being mined.
	unknownRulesWarned    bool
	unknownVersionsWarned bool

	// The notifications field stores a slice of callbacks to be executed on
	// certain blockchain events.
	notificationsLock sync.RWMutex
	notifications     []NotificationCallback

	// The following fields are set if the blockchain is configured to prune
	// historical blocks.
	pruneMode  bool
	pruneDepth uint32

	// prunedHeight is the stored prune height, 0 when the chain was never
	// pruned.  It is protected by the chain lock.
	prunedHeight int32

	// isPruned is set to true if the chain was ever run in prune mode or fast
	// sync mode.
	isPruned bool

	// fastSyncDataDir is the directory used to download the UTXO set.
	fastSyncDataDir string

	// fastSync is set when this run of the chain downloads the UTXO set.
	// It does not change after New.
	fastSync bool

	// fastSyncDone chan is used to signal that the UTXO set download has
	// finished.
	fastSyncDone chan struct{}
}

// HaveBlock returns whether or not the chain instance has the block represented
// by the passed hash.  This includes checking the various places a block can
// be like part of the main chain, on a side chain, or in the orphan pool.
//
// This function is safe for concurrent access.
func (b *BlockChain) HaveBlock(hash *chainhash.Hash) (bool, error) {
	exists, err := b.blockExists(hash)
	if err != nil {
		return false, err
	}
	return exists || b.IsKnownOrphan(hash), nil
}

// IsKnownOrphan returns whether the passed hash is currently a known orphan.
// Keep in mind that only a limited number of orphans are held onto for a
// limited amount of time, so this function must not be used as an absolute
// way to test if a block is an orphan block.  A full block (as opposed to just
// its hash) must be passed to ProcessBlock for that purpose.  However, calling
// ProcessBlock with an orphan that already exists results in an error, so this
// function provides a mechanism for a caller to intelligently detect *recent*
// duplicate orphans and react accordingly.
//
// This function is safe for concurrent access.
func (b *BlockChain) IsKnownOrphan(hash *chainhash.Hash) bool {
	// Protect concurrent access.  Using a read lock only so multiple
	// readers can query without blocking each other.
	b.orphanLock.RLock()
	defer b.orphanLock.RUnlock()
	_, exists := b.orphans[*hash]

	return exists
}

// BlockValidity returns whether the block with the passed hash is in the block
// index and, if so, whether it is known to be valid or invalid.
//
// This function is safe for concurrent access.
func (b *BlockChain) BlockValidity(hash *chainhash.Hash) (known, valid, invalid bool) {
	node := b.index.LookupNode(hash)
	if node == nil {
		return false, false, false
	}
	status := b.index.NodeStatus(node)
	return true, status.KnownValid(), status.KnownInvalid()
}

// UtxoCacheFlushInProgress returns whether or not we are currently flushing the
// utxo cache to disk.
func (b *BlockChain) UtxoCacheFlushInProgress() bool {
	return b.utxoCache.flushInProgress.Load()
}

// Upgrade2027ActivationTime returns the median time past at which the
// 1-minute block upgrade activates: the network's time or its override.
func (b *BlockChain) Upgrade2027ActivationTime() uint64 {
	return b.upgrade2027ActivationTime
}

// PruneMode returns whether or not the blockchain is running in prune mode.
func (b *BlockChain) PruneMode() bool {
	return b.pruneMode
}

// IsPruned returns true if the chain was ever run in prune mode or fastsync mode.
func (b *BlockChain) IsPruned() bool {
	return b.isPruned
}

// PruneHeight returns the height of the lowest block whose data and spend
// journal are both still stored, as the last prune left them, or 0 if the
// chain was never pruned.
//
// This function is safe for concurrent access.
func (b *BlockChain) PruneHeight() (int32, error) {
	var height uint32
	err := b.db.View(func(dbTx database.Tx) error {
		height = dbFetchPruneHeight(dbTx)
		return nil
	})
	return int32(height), err
}

// FastSyncDoneChan returns a channel which signals that the fastsync UTXO download
// has finished.
func (b *BlockChain) FastSyncDoneChan() <-chan struct{} {
	return b.fastSyncDone
}

// GetWarnings returns a bool for whether unknownRules and unknownVersions
// has been warned.
func (b *BlockChain) GetWarnings() (bool, bool) {
	b.chainLock.Lock()
	defer b.chainLock.Unlock()

	return b.unknownRulesWarned, b.unknownVersionsWarned
}

// AddHeader will add a new header to the tip of the index. This is primarily used
// when syncing headers in fastsync mode.
//
// This function is safe for concurrent access.
func (b *BlockChain) AddHeader(header *wire.BlockHeader) error {
	b.processLock.Lock()
	defer b.processLock.Unlock()
	b.chainLock.Lock()
	defer b.chainLock.Unlock()

	tip := b.bestChain.tip()
	node := newBlockNode(header, tip, b.upgrade2027ActivationTime)
	b.index.AddNode(node)
	b.index.SetStatusFlags(node, statusValid)
	b.bestChain.SetTip(node)
	state := newBestState(node, b.tickSchedule(node), 0, 0, 0,
		node.CalcPastMedianTime())
	b.stateLock.Lock()
	b.stateSnapshot = state
	b.stateLock.Unlock()

	// Atomically insert info into the database.
	err := b.db.Update(func(dbTx database.Tx) error {
		// Update best block state.
		if err := dbPutBestState(dbTx, state, node.workSum); err != nil {
			return err
		}

		if b.indexManager != nil {
			msgBlock := wire.NewMsgBlock(header)
			block := bchutil.NewBlock(msgBlock)
			block.SetHeight(node.height)
			err := b.indexManager.ConnectBlock(dbTx, block, nil)
			if err != nil {
				return err
			}
		}

		// Add the block hash and height to the block index which tracks
		// the main chain.
		headerHash := header.BlockHash()
		return dbPutBlockIndex(dbTx, &headerHash, node.height)
	})
	if err != nil {
		return err
	}
	return b.index.flushToDB()
}

// GetOrphanRoot returns the head of the chain for the provided hash from the
// map of orphan blocks.
//
// This function is safe for concurrent access.
func (b *BlockChain) GetOrphanRoot(hash *chainhash.Hash) *chainhash.Hash {
	// Protect concurrent access.  Using a read lock only so multiple
	// readers can query without blocking each other.
	b.orphanLock.RLock()
	defer b.orphanLock.RUnlock()

	// Keep looping while the parent of each orphaned block is
	// known and is an orphan itself.
	orphanRoot := hash
	prevHash := hash
	for {
		orphan, exists := b.orphans[*prevHash]
		if !exists {
			break
		}
		orphanRoot = prevHash
		prevHash = &orphan.block.MsgBlock().Header.PrevBlock
	}

	return orphanRoot
}

// removeOrphanBlock removes the passed orphan block from the orphan pool and
// previous orphan index.
func (b *BlockChain) removeOrphanBlock(orphan *orphanBlock) {
	// Protect concurrent access.
	b.orphanLock.Lock()
	defer b.orphanLock.Unlock()

	// Remove the orphan block from the orphan pool.
	orphanHash := orphan.block.Hash()
	if _, ok := b.orphans[*orphanHash]; !ok {
		return
	}
	delete(b.orphans, *orphanHash)
	b.orphanBytes -= orphan.size

	// Remove the reference from the previous orphan index too.  An indexing
	// for loop is intentionally used over a range here as range does not
	// reevaluate the slice on each iteration nor does it adjust the index
	// for the modified slice.
	prevHash := &orphan.block.MsgBlock().Header.PrevBlock
	orphans := b.prevOrphans[*prevHash]
	for i := 0; i < len(orphans); i++ {
		hash := orphans[i].block.Hash()
		if hash.IsEqual(orphanHash) {
			copy(orphans[i:], orphans[i+1:])
			orphans[len(orphans)-1] = nil
			orphans = orphans[:len(orphans)-1]
			i--
		}
	}
	b.prevOrphans[*prevHash] = orphans

	// Remove the map entry altogether if there are no longer any orphans
	// which depend on the parent hash.
	if len(b.prevOrphans[*prevHash]) == 0 {
		delete(b.prevOrphans, *prevHash)
	}
}

// orphanSizeLimit returns the largest size an orphan block may have.  Its
// height is unknown, so the limit allows for the ABLA limit growing over the
// next maxOrphanBlocks blocks.
func (b *BlockChain) orphanSizeLimit() uint64 {
	state := b.ablaState.lookaheadState(&b.ablaConfig, maxOrphanBlocks)
	return max(uint64(b.excessiveBlockSize), state.getBlockSizeLimit())
}

// addOrphanBlock adds the passed block (which is already determined to be
// an orphan prior calling this function) to the orphan pool.  It lazily cleans
// up any expired blocks so a separate cleanup poller doesn't need to be run.
// It also imposes a maximum limit on the number and total size of outstanding
// orphan blocks and will remove the oldest received orphan blocks if a limit
// is exceeded.  A block too large to be valid at any nearby height is
// rejected.
func (b *BlockChain) addOrphanBlock(block *bchutil.Block, flags BehaviorFlags) error {
	sizeLimit := b.orphanSizeLimit()
	size := uint64(block.MsgBlock().SerializeSize())
	if size > sizeLimit {
		str := fmt.Sprintf("orphan block is too big - got %d, max %d",
			size, sizeLimit)
		return ruleError(ErrBlockTooBig, str)
	}

	// Remove expired orphan blocks.
	for _, oBlock := range b.orphans {
		if time.Now().After(oBlock.expiration) {
			b.removeOrphanBlock(oBlock)
		}
	}

	// Limit orphan blocks to prevent memory exhaustion.  At least two of
	// the largest blocks fit in the byte limit.
	maxBytes := max(2*sizeLimit, minOrphanBytesLimit)
	for len(b.orphans) > 0 && (len(b.orphans)+1 > maxOrphanBlocks ||
		b.orphanBytes+size > maxBytes) {

		// Remove the oldest orphan to make room for the new one.
		var oldest *orphanBlock
		for _, oBlock := range b.orphans {
			if oldest == nil || oBlock.expiration.Before(oldest.expiration) {
				oldest = oBlock
			}
		}
		b.removeOrphanBlock(oldest)
	}

	// Protect concurrent access.  This is intentionally done here instead
	// of near the top since removeOrphanBlock does its own locking and
	// the range iterator is not invalidated by removing map entries.
	b.orphanLock.Lock()
	defer b.orphanLock.Unlock()

	// Insert the block into the orphan map with an expiration time
	// 1 hour from now.
	expiration := time.Now().Add(time.Hour)
	oBlock := &orphanBlock{
		block:       block,
		expiration:  expiration,
		size:        size,
		unrequested: flags.HasFlag(BFUnrequested),
	}
	b.orphans[*block.Hash()] = oBlock
	b.orphanBytes += size

	// Add to previous hash lookup index for faster dependency lookups.
	prevHash := &block.MsgBlock().Header.PrevBlock
	b.prevOrphans[*prevHash] = append(b.prevOrphans[*prevHash], oBlock)
	return nil
}

// SequenceLock represents the converted relative lock-time in seconds, and
// absolute block ticks for a transaction input's relative lock-times.
// According to SequenceLock, after the referenced input has been confirmed
// within a block, a transaction spending that input can be included into a
// block either after 'seconds' (according to past median time), or once a
// block with more than 'BlockTicks' ticks has been reached.
type SequenceLock struct {
	Seconds    int64
	BlockTicks int64
}

// CalcSequenceLock computes a relative lock-time SequenceLock for the passed
// transaction using the passed UtxoViewpoint to obtain the past median time
// for blocks in which the referenced inputs of the transactions were included
// within. The generated SequenceLock lock can be used in conjunction with a
// block's ticks, and adjusted median block time to determine if all the inputs
// referenced within a transaction have reached sufficient maturity allowing
// the candidate transaction to be included in a block.
//
// This function is safe for concurrent access.
func (b *BlockChain) CalcSequenceLock(tx *bchutil.Tx, utxoView *UtxoViewpoint, mempool bool) (*SequenceLock, error) {
	b.chainLock.Lock()
	defer b.chainLock.Unlock()

	return b.calcSequenceLock(b.bestChain.Tip(), tx, utxoView, mempool)
}

// NextBlockSequenceLock computes the relative lock-time SequenceLock of the
// passed transaction for a block that extends the block with the passed hash,
// rather than the tip.  As in the mempool, inputs that are not in a block yet
// are taken to be in that block.  A block template uses it so its locks match
// the parent it is built on, also when the tip has moved since.
//
// This function is safe for concurrent access.
func (b *BlockChain) NextBlockSequenceLock(prevHash *chainhash.Hash, tx *bchutil.Tx, utxoView *UtxoViewpoint) (*SequenceLock, error) {
	b.chainLock.Lock()
	defer b.chainLock.Unlock()

	prevNode := b.index.LookupNode(prevHash)
	if prevNode == nil {
		return nil, fmt.Errorf("block %v is not known", prevHash)
	}
	return b.calcSequenceLock(prevNode, tx, utxoView, true)
}

// calcSequenceLock computes the relative lock-times for the passed
// transaction. See the exported version, CalcSequenceLock for further details.
//
// This function MUST be called with the chain state lock held (for writes).
func (b *BlockChain) calcSequenceLock(node *blockNode, tx *bchutil.Tx, utxoView *UtxoViewpoint, mempool bool) (*SequenceLock, error) {
	// A value of -1 for each relative lock type represents a relative time
	// lock value that will allow a transaction to be included in a block
	// at any given height or time. This value is returned as the relative
	// lock time in the case that BIP 68 is disabled, or has not yet been
	// activated.
	sequenceLock := &SequenceLock{Seconds: -1, BlockTicks: -1}

	// The sequence locks semantics are always active for transactions
	// within the mempool.
	csvSoftforkActive := mempool

	// If we're performing block validation, then we need to query the BIP9
	// state.
	if !csvSoftforkActive {
		// Obtain the latest BIP9 version bits state for the
		// CSV-package soft-fork deployment. The adherence of sequence
		// locks depends on the current soft-fork state.
		csvState, err := b.deploymentState(node.parent, chaincfg.DeploymentCSV)
		if err != nil {
			return nil, err
		}
		csvSoftforkActive = csvState == ThresholdActive
	}

	// If the transaction's version is less than 2, and BIP 68 has not yet
	// been activated then sequence locks are disabled. Additionally,
	// sequence locks don't apply to coinbase transactions Therefore, we
	// return sequence lock values of -1 indicating that this transaction
	// can be included within a block at any given height or time.  The
	// version is compared as unsigned, as in BIP68 and BCHN, so a version
	// that is negative as a signed number is at least 2.
	mTx := tx.MsgTx()
	sequenceLockActive := uint32(mTx.Version) >= 2 && csvSoftforkActive
	if !sequenceLockActive || IsCoinBase(tx) {
		return sequenceLock, nil
	}

	// Inputs present in the mempool are taken to be in the block after the
	// passed blockNode, whose schedule also maps the heights of the
	// confirmed inputs to ticks.
	sched := b.tickSchedule(node)

	for txInIndex, txIn := range mTx.TxIn {
		utxo := utxoView.LookupEntry(txIn.PreviousOutPoint)
		if utxo == nil {
			str := fmt.Sprintf("output %v referenced from "+
				"transaction %s:%d either does not exist or "+
				"has already been spent", txIn.PreviousOutPoint,
				tx.Hash(), txInIndex)
			return sequenceLock, ruleError(ErrMissingTxOut, str)
		}

		// If the input height is set to the mempool height, then we
		// assume the transaction makes it into the next block when
		// evaluating its sequence blocks.
		inputHeight := utxo.BlockHeight()
		if inputHeight == mempoolHeight {
			inputHeight = sched.NextHeight()
		}

		// Given a sequence number, we apply the relative time lock
		// mask in order to obtain the time lock delta required before
		// this input can be spent.
		sequenceNum := txIn.Sequence
		relativeLock := int64(sequenceNum & wire.SequenceLockTimeMask)

		switch {
		// Relative time locks are disabled for this input, so we can
		// skip any further calculation.
		case sequenceNum&wire.SequenceLockTimeDisabled == wire.SequenceLockTimeDisabled:
			continue
		case sequenceNum&wire.SequenceLockTimeIsSeconds == wire.SequenceLockTimeIsSeconds:
			// This input requires a relative time lock expressed
			// in seconds before it can be spent.  Therefore, we
			// need to query for the block prior to the one in
			// which this input was included within so we can
			// compute the past median time for the block prior to
			// the one which included this referenced output.
			prevInputHeight := max(inputHeight-1, 0)
			blockNode := node.Ancestor(prevInputHeight)
			if blockNode == nil {
				// The view was built for a different chain,
				// for example before a reorganization.
				return sequenceLock, fmt.Errorf("input %d of "+
					"transaction %v is at height %d, above "+
					"block %v at height %d", txInIndex,
					tx.Hash(), inputHeight, node.hash,
					node.height)
			}
			medianTime := blockNode.CalcPastMedianTime()

			// Time based relative time-locks as defined by BIP 68
			// have a time granularity of RelativeLockSeconds, so
			// we shift left by this amount to convert to the
			// proper relative time-lock. We also subtract one from
			// the relative lock to maintain the original lockTime
			// semantics.
			timeLockSeconds := (relativeLock << wire.SequenceLockTimeGranularity) - 1
			timeLock := medianTime.Unix() + timeLockSeconds
			if timeLock > sequenceLock.Seconds {
				sequenceLock.Seconds = timeLock
			}
		default:
			// The relative lock-time for this input is expressed
			// in units of 600 ticks, counted from the ticks of the
			// input's block.
			blockTicks := sequenceLockTicks(
				sched.HeightToTicks(inputHeight), relativeLock)
			if blockTicks > sequenceLock.BlockTicks {
				sequenceLock.BlockTicks = blockTicks
			}
		}
	}

	return sequenceLock, nil
}

// sequenceLockTicks returns the ticks of the last block in which an input
// created in a block with the passed ticks is still locked by the passed
// height-based relative lock.  One is subtracted to maintain the original
// lockTime semantics.
func sequenceLockTicks(coinTicks, relativeLock int64) int64 {
	return coinTicks + relativeLock*lockTimeUnitTicks - 1
}

// LockTimeToSequence converts the passed relative locktime to a sequence
// number in accordance to BIP-68.
// See: https://github.com/bitcoin/bips/blob/master/bip-0068.mediawiki
//   - (Compatibility)
func LockTimeToSequence(isSeconds bool, locktime uint32) uint32 {
	// If we're expressing the relative lock time in blocks, then the
	// corresponding sequence number is simply the desired input age.
	if !isSeconds {
		return locktime
	}

	// Set the 22nd bit which indicates the lock time is in seconds, then
	// shift the locktime over by 9 since the time granularity is in
	// 512-second intervals (2^9). This results in a max lock-time of
	// 33,553,920 seconds, or 1.1 years.
	return wire.SequenceLockTimeIsSeconds |
		locktime>>wire.SequenceLockTimeGranularity
}

// getReorganizeNodes finds the fork point between the main chain and the passed
// node and returns a list of block nodes that would need to be detached from
// the main chain and a list of block nodes that would need to be attached to
// the fork point (which will be the end of the main chain after detaching the
// returned list of block nodes) in order to reorganize the chain such that the
// passed node is the new end of the main chain.  The lists will be empty if the
// passed node is not on a side chain.
//
// This function may modify node statuses in the block index without flushing.
//
// This function MUST be called with the chain state lock held (for reads).
func (b *BlockChain) getReorganizeNodes(node *blockNode) (*list.List, *list.List) {
	attachNodes := list.New()
	detachNodes := list.New()

	// Do not reorganize to a known invalid chain. Ancestors deeper than the
	// direct parent are checked below but this is a quick check before doing
	// more unnecessary work.  The genesis block has no parent.
	if node.parent != nil && b.index.NodeStatus(node.parent).KnownInvalid() {
		b.index.SetStatusFlags(node, statusInvalidAncestor)
		return detachNodes, attachNodes
	}

	// Find the fork point (if any) adding each block to the list of nodes
	// to attach to the main tree.  Push them onto the list in reverse order
	// so they are attached in the appropriate order when iterating the list
	// later.
	forkNode := b.bestChain.FindFork(node)
	invalidChain := false
	for n := node; n != nil && n != forkNode; n = n.parent {
		if b.index.NodeStatus(n).KnownInvalid() {
			invalidChain = true
			break
		}
		attachNodes.PushFront(n)
	}

	// If any of the node's ancestors are invalid, unwind attachNodes, marking
	// each one as invalid for future reference.
	if invalidChain {
		var next *list.Element
		for e := attachNodes.Front(); e != nil; e = next {
			next = e.Next()
			n := attachNodes.Remove(e).(*blockNode)
			b.index.SetStatusFlags(n, statusInvalidAncestor)
		}
		return detachNodes, attachNodes
	}

	// Start from the end of the main chain and work backwards until the
	// common ancestor adding each block to the list of nodes to detach from
	// the main chain.
	for n := b.bestChain.Tip(); n != nil && n != forkNode; n = n.parent {
		detachNodes.PushBack(n)
	}

	return detachNodes, attachNodes
}

// commitUtxoView commits the view to the UTXO cache, under the state lock.
func (b *BlockChain) commitUtxoView(view *UtxoViewpoint) error {
	b.stateLock.Lock()
	defer b.stateLock.Unlock()
	return b.utxoCache.Commit(view)
}

// connectBlock handles connecting the passed node/block to the end of the main
// (best) chain.
//
// This passed utxo view must have all referenced txos the block spends marked
// as spent and all of the new txos the block creates added to it.  In addition,
// the passed stxos slice must be populated with all of the information for the
// spent txos.  This approach is used because the connection validation that
// must happen prior to calling this function requires the same details, so
// it would be inefficient to repeat it.
//
// This function MUST be called with processLock and the chain state lock held
// (for writes).
func (b *BlockChain) connectBlock(node *blockNode, block *bchutil.Block,
	view *UtxoViewpoint, stxos []SpentTxOut) error {

	// Make sure it's extending the end of the best chain.
	prevHash := &block.MsgBlock().Header.PrevBlock
	if !prevHash.IsEqual(&b.bestChain.Tip().hash) {
		return AssertError("connectBlock must be called with a block " +
			"that extends the main chain")
	}

	// Sanity check the correct number of stxos are provided.
	if len(stxos) != countSpentOutputs(block) {
		return AssertError("connectBlock called with inconsistent " +
			"spent transaction out information")
	}

	// No warnings about unknown rules or versions until the chain is
	// current.
	if b.isCurrent() {
		// Warn if any unknown new rules are either about to activate or
		// have already been activated.
		if err := b.warnUnknownRuleActivations(node); err != nil {
			return err
		}

		// Warn if a high enough percentage of the last blocks have
		// unexpected versions.
		if err := b.warnUnknownVersions(node); err != nil {
			return err
		}
	}

	// Write any block status changes to DB before updating best state.
	err := b.index.flushToDB()
	if err != nil {
		b.requestShutdown(err)
		return err
	}

	// Generate a new best state snapshot that will be used to update the
	// database and later memory if all database updates are successful.
	b.stateLock.RLock()
	curTotalTxns := b.stateSnapshot.TotalTxns
	b.stateLock.RUnlock()
	numTxns := uint64(len(block.MsgBlock().Transactions))
	blockSize := uint64(block.MsgBlock().SerializeSize())
	state := newBestState(node, b.tickSchedule(node), blockSize,
		numTxns, curTotalTxns+numTxns, node.CalcPastMedianTime())

	ablaState := b.ablaNodeNextState(b.ablaState, node, blockSize)

	// Atomically insert info into the database.
	err = b.db.Update(func(dbTx database.Tx) error {
		// Update best block state.
		err := dbPutBestState(dbTx, state, node.workSum)
		if err != nil {
			return err
		}

		// Add the ABLA state after the block.
		if node.height >= b.chainParams.ABLAForkHeight {
			err = dbPutABLAStateIndex(dbTx, ablaState, node.height)
			if err != nil {
				return err
			}
		}

		// Add the block hash and height to the block index which tracks
		// the main chain.
		err = dbPutBlockIndex(dbTx, block.Hash(), node.height)
		if err != nil {
			return err
		}

		// Update the transaction spend journal by adding a record for
		// the block that contains all txos spent by it.
		err = dbPutSpendJournalEntry(dbTx, block.Hash(), stxos)
		if err != nil {
			return err
		}

		// Allow the index manager to call each of the currently active
		// optional indexes with the block being connected so they can
		// update themselves accordingly.
		if b.indexManager != nil {
			err := b.indexManager.ConnectBlock(dbTx, block, stxos)
			if err != nil {
				return err
			}
		}

		return nil
	})
	if err != nil {
		b.requestShutdown(err)
		return err
	}
	b.utxoCache.setStaleJournal(*block.Hash(), false)

	// Commit all modifications made to the view into the utxo state.  This also
	// prunes these changes from the view.
	err = b.commitUtxoView(view)
	if err != nil {
		b.requestShutdown(err)
		return err
	}

	// This node is now the end of the best chain.
	b.bestChain.SetTip(node)
	b.ablaState = ablaState
	b.notifyMaxBlockSizeLookAhead()
	b.maybeFinalize(node, time.Now().Unix())

	// Update the state for the best block.  Notice how this replaces the
	// entire struct instead of updating the existing one.  This effectively
	// allows the old version to act as a snapshot which callers can use
	// freely without needing to hold a lock for the duration.  See the
	// comments on the state variable for more details.
	b.stateLock.Lock()
	b.stateSnapshot = state
	b.stateLock.Unlock()

	// Notify the caller that the block was connected to the main chain.
	// The caller would typically want to react with actions such as
	// updating wallets.
	b.chainLock.Unlock()
	b.sendNotification(NTBlockConnected, block)
	b.chainLock.Lock()

	b.stateLock.Lock()
	defer b.stateLock.Unlock()

	// Prune the blockchain if we're in prune mode.
	if b.pruneMode {
		if err := b.prune(); err != nil {
			return err
		}
	}

	// Since we just changed the UTXO cache, we make sure it didn't exceed its
	// maximum size. If we're in prune mode we have to flush whenever our last
	// flush is at the tail end of the prune depth so that we can continue to
	// recover from a hard shutdown.  After a reorg the last flush can be on
	// the removed branch, and recovering from it rolls back to the fork point.
	flushMode := FlushIfNeeded
	if b.pruneMode {
		node := b.bestChain.FindFork(b.index.LookupNode(&b.utxoCache.lastFlushHash))
		keep := b.bestChain.NodeByTickDepth(b.pruneTicks())
		if keep != nil && node.height <= keep.height {
			flushMode = FlushRequired
		}
	}
	return b.flushUtxoCache(flushMode, state)
}

// disconnectBlock handles disconnecting the passed node/block from the end of
// the main (best) chain.
//
// This function MUST be called with processLock and the chain state lock held
// (for writes).
func (b *BlockChain) disconnectBlock(node *blockNode, block *bchutil.Block, view *UtxoViewpoint) error {
	// Make sure the node being disconnected is the end of the best chain.
	if !node.hash.IsEqual(&b.bestChain.Tip().hash) {
		return AssertError("disconnectBlock must be called with the " +
			"block at the end of the main chain")
	}

	// Count the disconnection before it changes anything, so a caller that
	// finds the count unchanged knows no disconnection started meanwhile.
	b.disconnects.Add(1)

	// Load the previous block since some details for it are needed below.
	prevNode := node.parent
	var prevBlock *bchutil.Block
	err := b.db.View(func(dbTx database.Tx) error {
		var err error
		prevBlock, err = dbFetchBlockByNode(dbTx, prevNode)
		return err
	})
	if err != nil {
		return err
	}

	// A block a release without the upgrade to 1-minute blocks connected,
	// or one on top of it, must be checked before it is connected again.
	if b.unvalidatedNode != nil && node.height >= b.unvalidatedNode.height {
		b.index.UnsetStatusFlags(node, statusValid)
	}

	// Write any block status changes to DB before updating best state.
	err = b.index.flushToDB()
	if err != nil {
		b.requestShutdown(err)
		return err
	}

	// Generate a new best state snapshot that will be used to update the
	// database and later memory if all database updates are successful.
	b.stateLock.RLock()
	curTotalTxns := b.stateSnapshot.TotalTxns
	b.stateLock.RUnlock()
	numTxns := uint64(len(prevBlock.MsgBlock().Transactions))
	blockSize := uint64(prevBlock.MsgBlock().SerializeSize())
	newTotalTxns := curTotalTxns - uint64(len(block.MsgBlock().Transactions))
	state := newBestState(prevNode, b.tickSchedule(prevNode), blockSize,
		numTxns, newTotalTxns, prevNode.CalcPastMedianTime())

	var ablaState ABLAState
	err = b.db.Update(func(dbTx database.Tx) error {
		// Update best block state.
		err := dbPutBestState(dbTx, state, node.workSum)
		if err != nil {
			return err
		}

		// Remove the ABLA state after the block and load the one
		// after its parent.
		err = dbRemoveABLAStateIndex(dbTx, node.height)
		if err != nil {
			return err
		}
		ablaState = b.ablaBaseState(prevNode.height)
		if prevNode.height >= b.chainParams.ABLAForkHeight {
			ablaState, err = b.dbFetchValidABLAState(dbTx, prevNode.height)
			if err != nil {
				return err
			}
		}

		// Remove the block hash and height from the block index which
		// tracks the main chain.
		err = dbRemoveBlockIndex(dbTx, block.Hash(), node.height)
		if err != nil {
			return err
		}
		if node == b.unvalidatedNode {
			err := dbTx.Metadata().Delete(unvalidatedBlockKeyName)
			if err != nil {
				return err
			}
		}

		// The spend journal entry for the block is removed once the
		// utxo state has been flushed past its removal.
		stxos, err := dbFetchSpendJournalEntry(dbTx, block)
		if err != nil {
			return err
		}

		// Allow the index manager to call each of the currently active
		// optional indexes with the block being disconnected so they
		// can update themselves accordingly.
		if b.indexManager != nil {
			err := b.indexManager.DisconnectBlock(dbTx, block, stxos)
			if err != nil {
				return err
			}
		}

		return nil
	})
	if err != nil {
		b.requestShutdown(err)
		return err
	}
	b.utxoCache.setStaleJournal(*block.Hash(), true)

	// Commit all modifications made to the view into the utxo state.  This also
	// prunes these changes from the view.
	err = b.commitUtxoView(view)
	if err != nil {
		b.requestShutdown(err)
		return err
	}

	// This node's parent is now the end of the best chain.
	b.bestChain.SetTip(node.parent)
	b.ablaState = ablaState
	b.notifyMaxBlockSizeLookAhead()
	if b.finalizedNode == node {
		b.finalizedNode = node.parent
	}
	if b.unvalidatedNode == node {
		b.unvalidatedNode = nil
	}

	// Update the state for the best block.  Notice how this replaces the
	// entire struct instead of updating the existing one.  This effectively
	// allows the old version to act as a snapshot which callers can use
	// freely without needing to hold a lock for the duration.  See the
	// comments on the state variable for more details.
	b.stateLock.Lock()
	b.stateSnapshot = state
	b.stateLock.Unlock()

	// Notify the caller that the block was disconnected from the main
	// chain.  The caller would typically want to react with actions such as
	// updating wallets.
	b.chainLock.Unlock()
	b.sendNotification(NTBlockDisconnected, block)
	b.chainLock.Lock()

	// Since we just changed the UTXO cache, we make sure it didn't exceed its
	// maximum size.
	b.stateLock.Lock()
	defer b.stateLock.Unlock()
	return b.flushUtxoCache(FlushIfNeeded, state)
}

// countSpentOutputs returns the number of utxos the passed block spends.
func countSpentOutputs(block *bchutil.Block) int {
	// Exclude the coinbase transaction since it can't spend anything.
	var numSpent int
	for _, tx := range block.Transactions()[1:] {
		numSpent += len(tx.MsgTx().TxIn)
	}
	return numSpent
}

// reorganizeChain reorganizes the block chain by disconnecting the nodes in the
// detachNodes list and connecting the nodes in the attach list.  It expects
// that the lists are already in the correct order and are in sync with the
// end of the current best chain.  Specifically, nodes that are being
// disconnected must be in reverse order (think of popping them off the end of
// the chain) and nodes the are being attached must be in forwards order
// (think pushing them onto the end of the chain).
//
// This function may modify node statuses in the block index without flushing.
//
// This function MUST be called with processLock and the chain state lock held
// (for writes).
func (b *BlockChain) reorganizeChain(detachNodes, attachNodes *list.List) error {
	// Nothing to do if no reorganize nodes were provided.
	if detachNodes.Len() == 0 && attachNodes.Len() == 0 {
		return nil
	}

	// The rest of the reorg depends on all STXOs already being in the database
	// so we flush before reorg
	if err := b.flushUtxoCache(FlushRequired, b.BestSnapshot()); err != nil {
		return err
	}

	// Ensure the provided nodes match the current best chain.
	tip := b.bestChain.Tip()
	if detachNodes.Len() != 0 {
		firstDetachNode := detachNodes.Front().Value.(*blockNode)
		if firstDetachNode.hash != tip.hash {
			return AssertError(fmt.Sprintf("reorganize nodes to detach are "+
				"not for the current best chain -- first detach node %v, "+
				"current chain %v", &firstDetachNode.hash, &tip.hash))
		}
	}

	// Ensure the provided nodes are for the same fork point.
	if attachNodes.Len() != 0 && detachNodes.Len() != 0 {
		firstAttachNode := attachNodes.Front().Value.(*blockNode)
		lastDetachNode := detachNodes.Back().Value.(*blockNode)
		if firstAttachNode.parent.hash != lastDetachNode.parent.hash {
			return AssertError(fmt.Sprintf("reorganize nodes do not have the "+
				"same fork point -- first attach parent %v, last detach "+
				"parent %v", &firstAttachNode.parent.hash,
				&lastDetachNode.parent.hash))
		}
	}

	// Track the old and new best chains heads.
	oldBest := tip
	newBest := tip

	// All of the blocks to detach and related spend journal entries needed
	// to unspend transaction outputs in the blocks being disconnected must
	// be loaded from the database during the reorg check phase below and
	// then they are needed again when doing the actual database updates.
	// Rather than doing two loads, cache the loaded data into these slices.
	detachBlocks := make([]*bchutil.Block, 0, detachNodes.Len())
	detachSpentTxOuts := make([][]SpentTxOut, 0, detachNodes.Len())
	attachBlocks := make([]*bchutil.Block, 0, attachNodes.Len())

	// Disconnect all of the blocks back to the point of the fork.  This
	// entails loading the blocks and their associated spent txos from the
	// database and using that information to unspend all of the spent txos
	// and remove the utxos created by the blocks.
	view := NewUtxoViewpoint()
	for e := detachNodes.Front(); e != nil; e = e.Next() {
		n := e.Value.(*blockNode)
		var block *bchutil.Block
		err := b.db.View(func(dbTx database.Tx) error {
			var err error
			block, err = dbFetchBlockByNode(dbTx, n)
			return err
		})
		if err != nil {
			return err
		}
		if n.hash != *block.Hash() {
			return AssertError(fmt.Sprintf("detach block node hash %v (height "+
				"%v) does not match previous parent block hash %v", &n.hash,
				n.height, block.Hash()))
		}

		// Load all of the utxos referenced by the block that aren't
		// already in the view.
		err = view.addInputUtxos(b.utxoCache, block, true)
		if err != nil {
			return err
		}

		// Load all of the spent txos for the block from the spend
		// journal.
		var stxos []SpentTxOut
		err = b.db.View(func(dbTx database.Tx) error {
			stxos, err = dbFetchSpendJournalEntry(dbTx, block)
			return err
		})
		if err != nil {
			return err
		}

		// Store the loaded block and spend journal entry for later.
		detachBlocks = append(detachBlocks, block)
		detachSpentTxOuts = append(detachSpentTxOuts, stxos)

		err = disconnectTransactions(view, block, stxos)
		if err != nil {
			return err
		}

		newBest = n.parent
	}

	// Set the fork point only if there are nodes to attach since otherwise
	// blocks are only being disconnected and thus there is no fork point.
	var forkNode *blockNode
	if attachNodes.Len() > 0 {
		forkNode = newBest
	}

	// Perform several checks to verify each block that needs to be attached
	// to the main chain can be connected without violating any rules and
	// without actually connecting the block.
	//
	// NOTE: These checks could be done directly when connecting a block,
	// however the downside to that approach is that if any of these checks
	// fail after disconnecting some blocks or attaching others, all of the
	// operations have to be rolled back to get the chain back into the
	// state it was before the rule violation (or other failure).  There are
	// at least a couple of ways accomplish that rollback, but both involve
	// tweaking the chain and/or database.  This approach catches these
	// issues before ever modifying the chain.
	for e := attachNodes.Front(); e != nil; e = e.Next() {
		n := e.Value.(*blockNode)

		var block *bchutil.Block
		err := b.db.View(func(dbTx database.Tx) error {
			var err error
			block, err = dbFetchBlockByNode(dbTx, n)
			return err
		})
		if err != nil {
			return err
		}

		// Store the loaded block for later.
		attachBlocks = append(attachBlocks, block)

		// Skip checks if node has already been fully validated. Although
		// checkConnectBlock gets skipped, we still need to update the UTXO
		// view.
		if b.index.NodeStatus(n).KnownValid() {
			err = view.addInputUtxos(b.utxoCache, block, true)
			if err != nil {
				return err
			}
			err = connectTransactions(view, block, nil, true)
			if err != nil {
				return err
			}

			newBest = n
			continue
		}

		// Notice the spent txout details are not requested here and
		// thus will not be generated.  This is done because the state
		// is not being immediately written to the database, so it is
		// not needed.
		//
		// In the case the block is determined to be invalid due to a
		// rule violation, mark it as invalid and mark all of its
		// descendants as having an invalid ancestor.
		//
		// Past the activation of 1-minute blocks, a release without the
		// upgrade may have accepted the block, so what was checked then
		// is checked again.
		if isUpgrade2027Active(n.parent) {
			err = b.recheckBlockContext(block, n.parent)
		}
		if err == nil {
			err = b.checkConnectBlock(n, block, view, nil)
		}
		if err != nil {
			if _, ok := err.(RuleError); ok {
				b.index.SetStatusFlags(n, statusValidateFailed)
				for de := e.Next(); de != nil; de = de.Next() {
					dn := de.Value.(*blockNode)
					b.index.SetStatusFlags(dn, statusInvalidAncestor)
				}
				b.refreshBestParked()
			}
			return err
		}
		b.index.SetStatusFlags(n, statusValid)

		newBest = n
	}

	// Reset the view for the actual connection code below.  This is
	// required because the view was previously modified when checking if
	// the reorg would be successful and the connection code requires the
	// view to be valid from the viewpoint of each block being connected or
	// disconnected.
	view = NewUtxoViewpoint()

	// Tell once the main chain no longer changes, also after an error, when
	// the rules for its next block did.
	rulesChanged := detachNodes.Len() > 0
	defer func() {
		if rulesChanged {
			b.notifyNextBlockRulesChanged()
		}
	}()

	// Disconnect blocks from the main chain.
	for i, e := 0, detachNodes.Front(); e != nil; i, e = i+1, e.Next() {
		n := e.Value.(*blockNode)
		block := detachBlocks[i]

		// Load all of the utxos referenced by the block that aren't
		// already in the view.
		err := view.addInputUtxos(b.utxoCache, block, true)
		if err != nil {
			return err
		}

		// Update the view to unspend all of the spent txos and remove
		// the utxos created by the block.
		err = disconnectTransactions(view, block, detachSpentTxOuts[i])
		if err != nil {
			return err
		}

		// Update the database and chain state.
		err = b.disconnectBlock(n, block, view)
		if err != nil {
			return err
		}
	}

	// Connect the new best chain blocks.
	for i, e := 0, attachNodes.Front(); e != nil; i, e = i+1, e.Next() {
		n := e.Value.(*blockNode)
		block := attachBlocks[i]

		// Load all of the utxos referenced by the block that aren't
		// already in the view.
		err := view.addInputUtxos(b.utxoCache, block, true)
		if err != nil {
			return err
		}

		// Update the view to mark all utxos referenced by the block
		// as spent and add all transactions being created by this block
		// to it.  Also, provide an stxo slice so the spent txout
		// details are generated.
		stxos := make([]SpentTxOut, 0, countSpentOutputs(block))
		err = connectTransactions(view, block, &stxos, true)
		if err != nil {
			return err
		}

		// Update the database and chain state.
		err = b.connectBlock(n, block, view, stxos)
		if err != nil {
			return err
		}
		rulesChanged = rulesChanged || b.changesNextBlockRules(n)

		// Notify other peers that this block was accepted. Since it was
		// originally seen as an orphan the accept message was never sent
		// to downstream peers.
		b.chainLock.Unlock()
		b.sendNotification(NTBlockAccepted, block)
		b.chainLock.Lock()
	}

	// Log the point where the chain forked and old and new best chain
	// heads.
	if forkNode != nil {
		log.Infof("REORGANIZE: Chain forks at %v (height %v)", forkNode.hash,
			forkNode.height)
	}
	log.Infof("REORGANIZE: Old best chain head was %v (height %v)",
		&oldBest.hash, oldBest.height)
	log.Infof("REORGANIZE: New best chain head is %v (height %v)",
		newBest.hash, newBest.height)

	return nil
}

// connectBestChain handles connecting the passed block to the chain while
// respecting proper chain selection according to the chain with the most
// proof of work.  In the typical case, the new block simply extends the main
// chain.  However, it may also be extending (or creating) a side chain (fork)
// which may or may not end up becoming the main chain depending on which fork
// cumulatively has the most proof of work.  It returns whether or not the block
// ended up on the main chain (either due to extending the main chain or causing
// a reorganization to become the main chain).
//
// The flags modify the behavior of this function as follows:
//   - BFFastAdd: Avoids several expensive transaction validation operations.
//     This is useful when using checkpoints.
//
// This function MUST be called with processLock and the chain state lock held
// (for writes).
func (b *BlockChain) connectBestChain(node *blockNode, block *bchutil.Block, flags BehaviorFlags) (bool, error) {
	fastAdd := flags.HasFlag(BFFastAdd)

	flushIndexState := func() {
		// Intentionally ignore errors writing updated node status to DB. If
		// it fails to write, it's not the end of the world. If the block is
		// valid, we flush in connectBlock and if the block is invalid, the
		// worst that can happen is we revalidate the block after a restart.
		if writeErr := b.index.flushToDB(); writeErr != nil {
			log.Warnf("Error flushing block index changes to disk: %v",
				writeErr)
		}
	}

	// We are extending the main (best) chain with a new block.  This is the
	// most common case.
	parentHash := &block.MsgBlock().Header.PrevBlock
	if parentHash.IsEqual(&b.bestChain.Tip().hash) {
		// A parked block extends the tip only once it is unparked,
		// which needs no more work than its own while unparking is
		// automatic.
		if b.index.NodeStatus(node).Parked() {
			attachNodes := list.New()
			attachNodes.PushBack(node)
			if !b.parkedChainUsable(node, b.bestChain.Tip(), attachNodes) {
				return false, nil
			}
		}

		// Skip checks if node has already been fully validated.
		fastAdd = fastAdd || b.index.NodeStatus(node).KnownValid()

		// Perform several checks to verify the block can be connected
		// to the main chain without violating any rules and without
		// actually connecting the block.
		view := NewUtxoViewpoint()
		stxos := make([]SpentTxOut, 0, countSpentOutputs(block))
		if !fastAdd {
			err := b.checkConnectBlock(node, block, view, &stxos)
			if err == nil {
				b.index.SetStatusFlags(node, statusValid)
			} else if _, ok := err.(RuleError); ok {
				b.index.SetStatusFlags(node, statusValidateFailed)
			} else {
				return false, err
			}

			flushIndexState()

			if err != nil {
				return false, err
			}
		}

		// In the fast add case the code to check the block connection
		// was skipped, so the utxo view needs to load the referenced
		// utxos, spend them, and add the new utxos being created by
		// this block.
		if fastAdd {
			err := view.addInputUtxos(b.utxoCache, block, true)
			if err != nil {
				return false, err
			}
			err = connectTransactions(view, block, &stxos, false)
			if err != nil {
				return false, err
			}
		}

		// Connect the block to the main chain.
		err := b.connectBlock(node, block, view, stxos)
		if err != nil {
			// If we got hit with a rule error, then we'll mark
			// that status of the block as invalid and flush the
			// index state to disk before returning with the error.
			if _, ok := err.(RuleError); ok {
				b.index.SetStatusFlags(
					node, statusValidateFailed,
				)
			}

			flushIndexState()

			return false, err
		}

		// If this is fast add, or this block node isn't yet marked as
		// valid, then we'll update its status and flush the state to
		// disk again.
		if fastAdd || !b.index.NodeStatus(node).KnownValid() {
			b.index.SetStatusFlags(node, statusValid)
			flushIndexState()
		}

		if b.changesNextBlockRules(node) {
			b.notifyNextBlockRulesChanged()
		}

		return true, nil
	}
	if fastAdd {
		log.Warnf("fastAdd set in the side chain case? %v\n",
			block.Hash())
	}

	// We're extending (or creating) a side chain, but the cumulative
	// work for this new side chain is not enough to make it the new chain.
	if node.workSum.Cmp(b.bestChain.Tip().workSum) <= 0 {
		// Log information about how the block is forking the chain.
		fork := b.bestChain.FindFork(node)
		if fork.hash.IsEqual(parentHash) {
			log.Infof("FORK: Block %v forks the chain at height %d"+
				"/block %v, but does not cause a reorganize",
				node.hash, fork.height, fork.hash)
		} else {
			log.Infof("EXTEND FORK: Block %v extends a side chain "+
				"which forks the chain at height %d/block %v",
				node.hash, fork.height, fork.hash)
		}

		return false, nil
	}

	// We're extending (or creating) a side chain and the cumulative work
	// for this new side chain is more than the old best chain, so this side
	// chain needs to become the main chain.  In order to accomplish that,
	// find the common ancestor of both sides of the fork, disconnect the
	// blocks that form the (now) old fork from the main chain, and attach
	// the blocks that form the new chain to the main chain starting at the
	// common ancenstor (the point where the chain forked).
	detachNodes, attachNodes := b.getReorganizeNodes(node)

	// Nothing is attached when the chain has an invalid block, so the block
	// stays off the main chain.  The nodes it marked are written.
	if attachNodes.Len() == 0 {
		if writeErr := b.index.flushToDB(); writeErr != nil {
			log.Warnf("Error flushing block index changes to disk: %v", writeErr)
		}
		return false, nil
	}

	// A chain with a parked block stays off the main chain unless it has
	// enough work to be unparked.  This is not an error, as the block is
	// valid as far as is known.
	fork := attachNodes.Front().Value.(*blockNode).parent
	if !b.parkedChainUsable(node, fork, attachNodes) {
		flushIndexState()
		return false, nil
	}

	// A pruned node can't switch to a chain holding a block whose data it
	// deleted, so it stays on its own chain, as Bitcoin Cash Node removes
	// such a chain from the candidates for the best chain.  This is checked
	// before anything is read for the reorganize.
	if b.isPruned {
		pruned, err := b.prunedNode(attachNodes)
		if err != nil {
			return false, err
		}
		if pruned != nil {
			log.Warnf("Considered switching to better tip %v, but the "+
				"data of block %v on its chain was pruned", node.hash,
				pruned.hash)
			return false, nil
		}
	}

	// Reorganize the chain.
	log.Infof("REORGANIZE: Block %v is causing a reorganize.", node.hash)
	err := b.reorganizeChain(detachNodes, attachNodes)

	// The valid part of the chain can have more work than the main chain
	// when the chain was parked until now.
	var ruleErr RuleError
	if errors.As(err, &ruleErr) {
		b.chooseChainAgain = true
	}

	// Either getReorganizeNodes or reorganizeChain could have made unsaved
	// changes to the block index, so flush regardless of whether there was an
	// error. The index would only be dirty if the block failed to connect, so
	// we can ignore any errors writing.
	if writeErr := b.index.flushToDB(); writeErr != nil {
		log.Warnf("Error flushing block index changes to disk: %v", writeErr)
	}

	return err == nil, err
}

// prunedNode returns the first of the passed nodes whose block data has been
// pruned, or nil when the data of every one of them is stored.  Only the
// header of each block is read.
//
// This function MUST be called with the chain state lock held (for reads).
func (b *BlockChain) prunedNode(nodes *list.List) (*blockNode, error) {
	var pruned *blockNode
	err := b.db.View(func(dbTx database.Tx) error {
		for e := nodes.Front(); e != nil; e = e.Next() {
			n := e.Value.(*blockNode)
			_, err := dbTx.FetchBlockHeader(&n.hash)
			if isBlockDataMissing(err) {
				pruned = n
				return nil
			}
			if err != nil {
				return err
			}
		}
		return nil
	})
	return pruned, err
}

// isCurrent returns whether or not the chain believes it is current.  Several
// factors are used to guess, but the key factors that allow the chain to
// believe it is current are:
//   - Latest block height is after the latest checkpoint (if enabled)
//   - The best chain has at least the minimum chain work
//   - Latest block has a timestamp newer than 24 hours ago
//
// This function MUST be called with the chain state lock held (for reads).
func (b *BlockChain) isCurrent() bool {
	// Not current if the latest main (best) chain height is before the
	// latest known good checkpoint (when checkpoints are enabled).
	checkpoint := b.LatestCheckpoint()
	if checkpoint != nil && b.bestChain.Tip().height < checkpoint.Height {
		return false
	}

	// Not current if the best chain has less work than the network's
	// minimum chain work.
	minWork := b.chainParams.MinimumChainWork
	if minWork != nil && b.bestChain.Tip().workSum.Cmp(minWork) < 0 {
		return false
	}

	// Not current if the latest best block has a timestamp before 24 hours
	// ago.
	//
	// The chain appears to be current if none of the checks reported
	// otherwise.
	minus24Hours := b.timeSource.AdjustedTime().Add(-24 * time.Hour).Unix()
	return b.bestChain.Tip().timestamp >= minus24Hours
}

// IsCurrent returns whether or not the chain believes it is current.  Several
// factors are used to guess, but the key factors that allow the chain to
// believe it is current are:
//   - Latest block height is after the latest checkpoint (if enabled)
//   - The best chain has at least the minimum chain work
//   - Latest block has a timestamp newer than 24 hours ago
//
// This function is safe for concurrent access.
func (b *BlockChain) IsCurrent() bool {
	b.chainLock.RLock()
	defer b.chainLock.RUnlock()

	return b.isCurrent()
}

// IsInitialBlockDownload returns whether the chain is still in its initial
// block download.  That is true until IsCurrent first reports the chain
// current, and false from then on, so a chain that falls behind later, such
// as a test network that mines no block for a day, does not go back into it.
// This is how BCHN latches the initialblockdownload of getblockchaininfo.
//
// This function is safe for concurrent access.
func (b *BlockChain) IsInitialBlockDownload() bool {
	if b.finishedInitialDownload.Load() {
		return false
	}
	if !b.IsCurrent() {
		return true
	}
	b.finishedInitialDownload.Store(true)
	return false
}

// HasMinimumChainWork returns whether the best chain has at least the
// network's minimum chain work.  A chain with less is still syncing, or is a
// low-work fork that a peer fed this node.
//
// This function is safe for concurrent access.
func (b *BlockChain) HasMinimumChainWork() bool {
	b.chainLock.RLock()
	defer b.chainLock.RUnlock()

	minWork := b.chainParams.MinimumChainWork
	return minWork == nil || b.bestChain.Tip().workSum.Cmp(minWork) >= 0
}

// BestSnapshot returns information about the current best chain block and
// related state as of the current point in time.  The returned instance must be
// treated as immutable since it is shared by all callers.
//
// This function is safe for concurrent access.
func (b *BlockChain) BestSnapshot() *BestState {
	b.stateLock.RLock()
	defer b.stateLock.RUnlock()
	snapshot := b.stateSnapshot
	return snapshot
}

// DisconnectCount returns how many blocks have been disconnected from the main
// chain since the chain instance was created.  The count is raised as a
// disconnection starts, before it changes anything, so two equal counts mean
// no disconnection started between them, though one already under way at the
// first may finish after it.
//
// This function is safe for concurrent access.
func (b *BlockChain) DisconnectCount() uint64 {
	return b.disconnects.Load()
}

// HeaderByHash returns the block header identified by the given hash or an
// error if it doesn't exist. Note that this will return headers from both the
// main and side chains.
func (b *BlockChain) HeaderByHash(hash *chainhash.Hash) (wire.BlockHeader, error) {
	node := b.index.LookupNode(hash)
	if node == nil {
		err := fmt.Errorf("block %s is not known", hash)
		return wire.BlockHeader{}, err
	}

	return node.Header(), nil
}

// HeaderByHeight returns the block header identified by the given height or an
// error if it doesn't exist. Note that this will return headers from the main
// chain.
func (b *BlockChain) HeaderByHeight(height int32) (wire.BlockHeader, error) {
	node := b.bestChain.NodeByHeight(height)
	if node == nil {
		err := fmt.Errorf("header at height %d is not known", height)
		return wire.BlockHeader{}, err
	}

	return node.Header(), nil
}

// MainChainHasBlock returns whether or not the block with the given hash is in
// the main chain.
//
// This function is safe for concurrent access.
func (b *BlockChain) MainChainHasBlock(hash *chainhash.Hash) bool {
	node := b.index.LookupNode(hash)
	return node != nil && b.bestChain.Contains(node)
}

// BlockLocatorFromHash returns a block locator for the passed block hash.
// See BlockLocator for details on the algorithm used to create a block locator.
//
// In addition to the general algorithm referenced above, this function will
// return the block locator for the latest known tip of the main (best) chain if
// the passed hash is not currently known.
//
// This function is safe for concurrent access.
func (b *BlockChain) BlockLocatorFromHash(hash *chainhash.Hash) BlockLocator {
	b.chainLock.RLock()
	defer b.chainLock.RUnlock()
	node := b.index.LookupNode(hash)
	locator := b.bestChain.blockLocator(node)
	return locator
}

// LatestBlockLocator returns a block locator for the latest known tip of the
// main (best) chain.
//
// This function is safe for concurrent access.
func (b *BlockChain) LatestBlockLocator() (BlockLocator, error) {
	b.chainLock.RLock()
	defer b.chainLock.RUnlock()
	locator := b.bestChain.BlockLocator(nil)
	return locator, nil
}

// BlockHeightByHash returns the height of the block with the given hash in the
// main chain.
//
// This function is safe for concurrent access.
func (b *BlockChain) BlockHeightByHash(hash *chainhash.Hash) (int32, error) {
	node := b.index.LookupNode(hash)
	if node == nil || !b.bestChain.Contains(node) {
		str := fmt.Sprintf("block %s is not in the main chain", hash)
		return 0, errNotInMainChain(str)
	}

	return node.height, nil
}

// BlockHashByHeight returns the hash of the block at the given height in the
// main chain.
//
// This function is safe for concurrent access.
func (b *BlockChain) BlockHashByHeight(blockHeight int32) (*chainhash.Hash, error) {
	node := b.bestChain.NodeByHeight(blockHeight)
	if node == nil {
		str := fmt.Sprintf("no block at height %d exists", blockHeight)
		return nil, errNotInMainChain(str)
	}

	return &node.hash, nil
}

// MedianTimeByHash returns the median time of the block with the provided hash
// if it is in the block index.
//
// This function is safe for concurrent access.
func (b *BlockChain) MedianTimeByHash(hash *chainhash.Hash) (time.Time, error) {
	node := b.index.LookupNode(hash)
	if node == nil {
		return time.Time{}, fmt.Errorf("no block with hash %s exists", hash)
	}
	return node.CalcPastMedianTime(), nil
}

// ChainWorkByHash returns the total work of the chain up to and including the
// block with the provided hash if it is in the block index.
//
// This function is safe for concurrent access.
func (b *BlockChain) ChainWorkByHash(hash *chainhash.Hash) (*big.Int, error) {
	node := b.index.LookupNode(hash)
	if node == nil {
		return nil, fmt.Errorf("no block with hash %s exists", hash)
	}
	return new(big.Int).Set(node.workSum), nil
}

// BlockInfo is what the node knows of a block or kept header beside its
// header, against the main chain's tip, as getblock and getblockheader give
// it.
type BlockInfo struct {
	// Header is the block's header.
	Header wire.BlockHeader

	// Height is the block's height, in whichever chain it is.
	Height int32

	// Ticks are the block's ticks and target times.
	Ticks BlockTicks

	// MedianTime is the median time of the block and those before it.
	MedianTime time.Time

	// ChainWork is the total work of the chain up to and including the
	// block.
	ChainWork *big.Int

	// InMainChain is whether the block is in the main chain.
	InMainChain bool

	// Confirmations is the number of blocks of the main chain from the
	// block to the tip, both included, or -1 off the main chain, as in
	// BCHN.
	Confirmations int32

	// ConfirmationsTicks is the confirmations in ticks: those from the
	// block to the tip and the block's target time, or -1 off the main
	// chain, as in BCHN.
	ConfirmationsTicks int64

	// NextHash is the hash of the next block of the main chain, or nil
	// when the block is the tip or off the main chain.
	NextHash *chainhash.Hash
}

// BlockInfoByHash returns what the node knows of the block or kept header with
// the passed hash, read under one lock, or an error if it knows neither.
//
// This function is safe for concurrent access.
func (b *BlockChain) BlockInfoByHash(hash *chainhash.Hash) (*BlockInfo, error) {
	b.chainLock.RLock()
	defer b.chainLock.RUnlock()

	node := b.index.LookupNode(hash)
	if node == nil {
		node = b.headers.lookup(hash)
	}
	if node == nil {
		return nil, fmt.Errorf("block %s is not known", hash)
	}

	info := &BlockInfo{
		Header: node.Header(),
		Height: node.height,
		Ticks: BlockTicks{
			Ticks:        node.ticks,
			Interval:     blockInterval(node),
			NextInterval: int64(node.nextInterval),
		},
		MedianTime:         node.CalcPastMedianTime(),
		ChainWork:          new(big.Int).Set(node.workSum),
		Confirmations:      -1,
		ConfirmationsTicks: -1,
	}
	if b.bestChain.Contains(node) {
		tip := b.bestChain.Tip()
		info.InMainChain = true
		info.Confirmations = tip.height - node.height + 1
		info.ConfirmationsTicks = tip.ticks - node.ticks + info.Ticks.Interval
		if next := b.bestChain.Next(node); next != nil {
			info.NextHash = &next.hash
		}
	}
	return info, nil
}

// HeightRange returns a range of block hashes for the given start and end
// heights.  It is inclusive of the start height and exclusive of the end
// height.  The end height will be limited to the current main chain height.
//
// This function is safe for concurrent access.
func (b *BlockChain) HeightRange(startHeight, endHeight int32) ([]chainhash.Hash, error) {
	// Ensure requested heights are sane.
	if startHeight < 0 {
		return nil, fmt.Errorf("start height of fetch range must not "+
			"be less than zero - got %d", startHeight)
	}
	if endHeight < startHeight {
		return nil, fmt.Errorf("end height of fetch range must not "+
			"be less than the start height - got start %d, end %d",
			startHeight, endHeight)
	}

	// There is nothing to do when the start and end heights are the same,
	// so return now to avoid the chain view lock.
	if startHeight == endHeight {
		return nil, nil
	}

	// Grab a lock on the chain view to prevent it from changing due to a
	// reorg while building the hashes.
	b.bestChain.mtx.Lock()
	defer b.bestChain.mtx.Unlock()

	// When the requested start height is after the most recent best chain
	// height, there is nothing to do.
	latestHeight := b.bestChain.tip().height
	if startHeight > latestHeight {
		return nil, nil
	}

	// Limit the ending height to the latest height of the chain.
	if endHeight > latestHeight+1 {
		endHeight = latestHeight + 1
	}

	// Fetch as many as are available within the specified range.
	hashes := make([]chainhash.Hash, 0, endHeight-startHeight)
	for i := startHeight; i < endHeight; i++ {
		hashes = append(hashes, b.bestChain.nodeByHeight(i).hash)
	}
	return hashes, nil
}

// HeightToHashRange returns a range of block hashes for the given start height
// and end hash, inclusive on both ends.  The hashes are for all blocks that are
// ancestors of endHash with height greater than or equal to startHeight.  The
// end hash must belong to a block that is known to be valid.
//
// This function is safe for concurrent access.
func (b *BlockChain) HeightToHashRange(startHeight int32,
	endHash *chainhash.Hash, maxResults int) ([]chainhash.Hash, error) {

	endNode := b.index.LookupNode(endHash)
	if endNode == nil {
		return nil, fmt.Errorf("no known block header with hash %v", endHash)
	}
	if !b.index.NodeStatus(endNode).KnownValid() {
		return nil, fmt.Errorf("block %v is not yet validated", endHash)
	}
	endHeight := endNode.height

	if startHeight < 0 {
		return nil, fmt.Errorf("start height (%d) is below 0", startHeight)
	}
	if startHeight > endHeight {
		return nil, fmt.Errorf("start height (%d) is past end height (%d)",
			startHeight, endHeight)
	}

	resultsLength := int(endHeight - startHeight + 1)
	if resultsLength > maxResults {
		return nil, fmt.Errorf("number of results (%d) would exceed max (%d)",
			resultsLength, maxResults)
	}

	// Walk backwards from endHeight to startHeight, collecting block hashes.
	node := endNode
	hashes := make([]chainhash.Hash, resultsLength)
	for i := resultsLength - 1; i >= 0; i-- {
		hashes[i] = node.hash
		node = node.parent
	}
	return hashes, nil
}

// IntervalBlockHashes returns hashes for all blocks that are ancestors of
// endHash where the block height is a positive multiple of interval.
//
// This function is safe for concurrent access.
func (b *BlockChain) IntervalBlockHashes(endHash *chainhash.Hash, interval int,
) ([]chainhash.Hash, error) {

	endNode := b.index.LookupNode(endHash)
	if endNode == nil {
		return nil, fmt.Errorf("no known block header with hash %v", endHash)
	}
	if !b.index.NodeStatus(endNode).KnownValid() {
		return nil, fmt.Errorf("block %v is not yet validated", endHash)
	}
	endHeight := endNode.height

	resultsLength := int(endHeight) / interval
	hashes := make([]chainhash.Hash, resultsLength)

	b.bestChain.mtx.Lock()
	defer b.bestChain.mtx.Unlock()

	blockNode := endNode
	for index := int(endHeight) / interval; index > 0; index-- {
		// Use the bestChain chainView for faster lookups once lookup intersects
		// the best chain.
		blockHeight := int32(index * interval)
		if b.bestChain.contains(blockNode) {
			blockNode = b.bestChain.nodeByHeight(blockHeight)
		} else {
			blockNode = blockNode.Ancestor(blockHeight)
		}

		hashes[index-1] = blockNode.hash
	}

	return hashes, nil
}

// storeFastSyncPruneHeight stores the prune height of a fast sync from the
// checkpoint at the passed height, the block after it, unless one is stored
// already that is higher.  The node downloads the UTXO set at the checkpoint
// rather than the blocks up to it, so it can't offer those blocks to peers any
// more than a pruned node can offer the ones it deleted.  A node that once ran
// with fast sync and later without it has no more of them either.
//
// This function MUST be called before the chain is used.
func (b *BlockChain) storeFastSyncPruneHeight(checkpointHeight int32) error {
	height := max(b.prunedHeight, checkpointHeight+1)
	if height == b.prunedHeight {
		return nil
	}
	err := b.db.Update(func(dbTx database.Tx) error {
		return dbPutPruneHeight(dbTx, uint32(height))
	})
	if err != nil {
		return err
	}
	b.prunedHeight = height
	return nil
}

// storeMissingBlocksPruneHeight stores the height of the lowest block of the
// main chain after genesis that is stored, when the blocks below it aren't, as
// the prune height.  A node that finished a fast sync before it stored a prune
// height for one has no blocks between genesis and the fast sync's
// checkpoint, and the blocks above them are stored in a row, so the lowest is
// found by bisection.  A node that has block 1 is done after one lookup.
//
// This function MUST be called before the chain is used.
func (b *BlockChain) storeMissingBlocksPruneHeight() error {
	tip := b.bestChain.Tip()
	if tip.height < 1 {
		return nil
	}
	var height int32
	err := b.db.View(func(dbTx database.Tx) error {
		stored := func(h int32) (bool, error) {
			return dbTx.HasBlock(&b.bestChain.NodeByHeight(h).hash)
		}

		// The lowest stored block is above lo and at or below hi.
		lo, hi := int32(1), tip.height
		if ok, err := stored(lo); err != nil || ok {
			return err
		}
		if ok, err := stored(hi); err != nil || !ok {
			return err
		}
		for hi-lo > 1 {
			mid := lo + (hi-lo)/2
			ok, err := stored(mid)
			if err != nil {
				return err
			}
			if ok {
				hi = mid
			} else {
				lo = mid
			}
		}
		height = hi
		return nil
	})
	if err != nil || height == 0 {
		return err
	}
	log.Infof("Blocks 1 to %d are not stored, so they are not offered "+
		"to peers", height-1)
	err = b.db.Update(func(dbTx database.Tx) error {
		return dbPutPruneHeight(dbTx, uint32(height))
	})
	if err != nil {
		return err
	}
	b.prunedHeight = height
	return nil
}

// locateInventory returns the node of the block after the first known block in
// the locator along with the number of subsequent nodes needed to either reach
// the provided stop hash or the provided max number of entries.
//
// In addition, there are two special cases:
//
//   - When no locators are provided, the stop hash is treated as a request for
//     that block, so it will either return the node associated with the stop hash
//     if it is known, or nil if it is unknown
//   - When locators are provided, but none of them are known, nodes starting
//     after the genesis block will be returned
//
// This is primarily a helper function for the locateBlocks and locateHeaders
// functions.
//
// This function MUST be called with the chain state lock held (for reads).
func (b *BlockChain) locateInventory(locator BlockLocator, hashStop *chainhash.Hash, maxEntries uint32, headersOnly bool) (*blockNode, uint32) {
	// There are no block locators so a specific block is being requested
	// as identified by the stop hash.
	stopNode := b.index.LookupNode(hashStop)
	if len(locator) == 0 {
		if stopNode == nil {
			// No blocks with the stop hash were found so there is
			// nothing to do.
			return nil, 0
		}
		return stopNode, 1
	}

	// Find the most recent locator block hash in the main chain.  In the
	// case none of the hashes in the locator are in the main chain, fall
	// back to the genesis block.
	startNode := b.bestChain.Genesis()
	for _, hash := range locator {
		node := b.index.LookupNode(hash)
		if node != nil && b.bestChain.Contains(node) {
			startNode = node
			break
		}
	}

	// If the blocks that are being requested are below our prune depth, or
	// were deleted when the node ran in prune mode before, then just return
	// nil as we can't serve these blocks if requested.
	if !headersOnly {
		pruneHeight := b.prunedHeight
		if b.pruneMode {
			keep := b.bestChain.NodeByTickDepth(b.pruneTicks())
			if keep != nil {
				pruneHeight = max(pruneHeight, keep.height)
			}
		}
		if startNode.height < pruneHeight {
			return nil, 0
		}
	}

	// Start at the block after the most recently known block.  When there
	// is no next block it means the most recently known block is the tip of
	// the best chain, so there is nothing more to do.
	startNode = b.bestChain.Next(startNode)
	if startNode == nil {
		return nil, 0
	}

	// Calculate how many entries are needed.
	total := uint32((b.bestChain.Tip().height - startNode.height) + 1)
	if stopNode != nil && b.bestChain.Contains(stopNode) &&
		stopNode.height >= startNode.height {

		total = uint32((stopNode.height - startNode.height) + 1)
	}
	if total > maxEntries {
		total = maxEntries
	}

	return startNode, total
}

// locateBlocks returns the hashes of the blocks after the first known block in
// the locator until the provided stop hash is reached, or up to the provided
// max number of block hashes.
//
// See the comment on the exported function for more details on special cases.
//
// This function MUST be called with the chain state lock held (for reads).
func (b *BlockChain) locateBlocks(locator BlockLocator, hashStop *chainhash.Hash, maxHashes uint32) []chainhash.Hash {
	// Find the node after the first known block in the locator and the
	// total number of nodes after it needed while respecting the stop hash
	// and max entries.
	node, total := b.locateInventory(locator, hashStop, maxHashes, false)
	if total == 0 {
		return nil
	}

	// Populate and return the found hashes.
	hashes := make([]chainhash.Hash, 0, total)
	for range total {
		hashes = append(hashes, node.hash)
		node = b.bestChain.Next(node)
	}
	return hashes
}

// LocateBlocks returns the hashes of the blocks after the first known block in
// the locator until the provided stop hash is reached, or up to the provided
// max number of block hashes.
//
// In addition, there are two special cases:
//
//   - When no locators are provided, the stop hash is treated as a request for
//     that block, so it will either return the stop hash itself if it is known,
//     or nil if it is unknown
//   - When locators are provided, but none of them are known, hashes starting
//     after the genesis block will be returned
//
// This function is safe for concurrent access.
func (b *BlockChain) LocateBlocks(locator BlockLocator, hashStop *chainhash.Hash, maxHashes uint32) []chainhash.Hash {
	b.chainLock.RLock()
	defer b.chainLock.RUnlock()
	hashes := b.locateBlocks(locator, hashStop, maxHashes)
	return hashes
}

// locateHeaders returns the headers of the blocks after the first known block
// in the locator until the provided stop hash is reached, or up to the provided
// max number of block headers.
//
// See the comment on the exported function for more details on special cases.
//
// This function MUST be called with the chain state lock held (for reads).
func (b *BlockChain) locateHeaders(locator BlockLocator, hashStop *chainhash.Hash, maxHeaders uint32) []wire.BlockHeader {
	// Find the node after the first known block in the locator and the
	// total number of nodes after it needed while respecting the stop hash
	// and max entries.
	node, total := b.locateInventory(locator, hashStop, maxHeaders, true)
	if total == 0 {
		return nil
	}

	// Populate and return the found headers.
	headers := make([]wire.BlockHeader, 0, total)
	for range total {
		headers = append(headers, node.Header())
		node = b.bestChain.Next(node)
	}
	return headers
}

// InvalidateBlock takes a block hash and invalidates it.  When the block is
// in the main chain, the main chain is disconnected down to its parent, and
// the chain with the most work the node has is then connected, as in Bitcoin
// Cash Node.
//
// This function is safe for concurrent access.
func (b *BlockChain) InvalidateBlock(hash *chainhash.Hash) error {
	b.processLock.Lock()
	defer b.processLock.Unlock()

	return b.invalidateBlock(hash)
}

// invalidateBlock takes a block hash and invalidates it.
//
// This function MUST be called with processLock held.
func (b *BlockChain) invalidateBlock(hash *chainhash.Hash) error {
	// A kept header can't move to the block index while processLock is held.
	node := b.index.LookupNode(hash)
	if node == nil {
		return b.invalidateHeader(hash)
	}

	// No need to invalidate if its already invalid.
	if node.status.KnownInvalid() {
		err := fmt.Errorf("block %s is already invalid", hash)
		return err
	}

	if node.parent == nil {
		err := fmt.Errorf("block %s has no parent", hash)
		return err
	}

	b.chainLock.Lock()

	// The block is marked before the reorganization, which releases the
	// chain lock while it sends notifications, so that headers arriving
	// meanwhile can't extend it, and a failure, which leaves it connected,
	// takes the mark back.
	oldStatus := b.index.NodeStatus(node)
	b.index.SetStatusFlags(node, statusValidateFailed)
	b.index.UnsetStatusFlags(node, statusValid)

	// A block off the main chain takes nothing else off it.
	if b.bestChain.Contains(node) {
		detachNodes, attachNodes := b.getReorganizeNodes(node.parent)

		err := b.reorganizeChain(detachNodes, attachNodes)
		if err != nil {
			b.index.UnsetStatusFlags(node, statusValidateFailed)
			if b.bestChain.Contains(node) {
				b.index.SetStatusFlags(node, oldStatus&statusValid)
			}

			// The reorganization can have written the mark.
			if writeErr := b.index.flushToDB(); writeErr != nil {
				log.Warnf("Error flushing block index changes to disk: %v", writeErr)
			}
			b.chainLock.Unlock()
			return err
		}
	}

	// Every block built on it has an invalid ancestor now, on any chain.
	for _, n := range b.index.descendants(node) {
		b.index.SetStatusFlags(n, statusInvalidAncestor)
		b.index.UnsetStatusFlags(n, statusValid)
	}
	b.refreshBestParked()
	b.chainLock.Unlock()

	// Another chain can have more work than the main chain now.
	err := b.reorganizeToBestKnown()

	if writeErr := b.index.flushToDB(); writeErr != nil {
		log.Warnf("Error flushing block index changes to disk: %v", writeErr)
	}

	return err
}

// ReconsiderBlock takes a block hash and allows it to be revalidated.
//
// This function is safe for concurrent access.
func (b *BlockChain) ReconsiderBlock(hash *chainhash.Hash) error {
	b.processLock.Lock()
	defer b.processLock.Unlock()

	return b.reconsiderBlock(hash)
}

// reconsiderBlock takes a block hash and allows it to be revalidated.
//
// This function MUST be called with processLock held.
func (b *BlockChain) reconsiderBlock(hash *chainhash.Hash) error {
	node := b.index.LookupNode(hash)
	if node == nil {
		return b.reconsiderHeader(hash)
	}

	// Find the deepest block of its chain that is known to be invalid, to
	// process it again once the marks are cleared.  There is none when the
	// block isn't marked, and the marks of the blocks built on it are
	// cleared all the same, as in Bitcoin Cash Node.
	var firstNode *blockNode
	for n := node; n != nil && b.index.NodeStatus(n).KnownInvalid(); n = n.parent {
		firstNode = n
	}

	// Read it before anything changes, so that a failure changes nothing.
	var blk *bchutil.Block
	if firstNode != nil {
		err := b.db.View(func(dbTx database.Tx) error {
			var err error
			blk, err = dbFetchBlockByNode(dbTx, firstNode)
			return err
		})
		if err != nil {
			return err
		}
	}

	// A block before the finalized block can only be reconsidered once
	// finalization moves back to where its chain forks.
	b.chainLock.Lock()
	b.unfinalizeTo(node)
	b.clearKeptInvalid(node, firstNode)
	b.chainLock.Unlock()

	// The block and the blocks below it are no longer known to be invalid,
	// as in Bitcoin Cash Node's ResetBlockFailureFlags.
	for n := node; n != nil && b.index.NodeStatus(n).KnownInvalid(); n = n.parent {
		b.index.UnsetStatusFlags(n, statusInvalidAncestor)
		b.index.UnsetStatusFlags(n, statusValidateFailed)
	}

	// The blocks built on it are no longer known to be invalid either.
	for _, n := range b.index.descendants(node) {
		b.index.UnsetStatusFlags(n, statusInvalidAncestor)
		b.index.UnsetStatusFlags(n, statusValidateFailed)
	}

	// Nor do the blocks of other chains built on the deepest block cleared
	// have an invalid ancestor any more, unless a block between them that
	// failed itself still is.  descendants returns parents before their
	// children.
	if firstNode != nil {
		for _, n := range b.index.descendants(firstNode) {
			if !b.index.NodeStatus(n.parent).KnownInvalid() {
				b.index.UnsetStatusFlags(n, statusInvalidAncestor)
			}
		}
	}

	// Process it all again. This will take care of the
	// orphans as well.  The caller holds processLock already.
	if blk != nil {
		if _, _, err := b.lockAndProcessBlock(blk, BFNoDupBlockCheck); err != nil {
			return err
		}
	}

	// Processing the block connects at most that block, and the blocks
	// built on it can make a better chain.
	err := b.reorganizeToBestKnown()

	if writeErr := b.index.flushToDB(); writeErr != nil {
		log.Warnf("Error flushing block index changes to disk: %v", writeErr)
	}

	return err
}

// reorganizeToBestKnown makes the chain with the most work the node has
// stored the main chain, if it has more work than the main chain, as Bitcoin
// Cash Node chooses its chain again among all blocks once a block is
// invalidated or parked.  A chain found invalid is passed over for the next.
//
// This function MUST be called with processLock held.
func (b *BlockChain) reorganizeToBestKnown() error {
	var previousErr error
	tips := b.index.tipsAbove(b.bestChain.Tip())
	for len(tips) > 0 {
		err := b.reorganizeToBest(tips)
		var ruleErr RuleError
		if !errors.As(err, &ruleErr) {
			return err
		}
		log.Infof("Not switching to a chain with an invalid block: %v",
			err)

		// The invalid block is marked, so its chain is left out now.  The
		// tip of its chain can stay when the block is below a parked one,
		// but then the next error is another.
		previous := tips
		tips = b.index.tipsAbove(b.bestChain.Tip())
		if previousErr != nil && err.Error() == previousErr.Error() &&
			slices.Equal(tips, previous) {

			return err
		}
		previousErr = err
	}
	return nil
}

// reorganizeToBest makes the candidate with the most work the tip of the main
// chain, if it has more work than the tip, its data, and no invalid ancestor.
// At equal work the first one wins.  A candidate that forks the chain below
// the finalized block, has a parked block it can't unpark, or lacks the data
// of a block is passed over for the next one, the part of its chain below that
// block included.
//
// This function MUST be called with processLock held.
func (b *BlockChain) reorganizeToBest(candidates []*blockNode) error {
	b.chainLock.Lock()
	defer b.chainLock.Unlock()

	tip := b.bestChain.Tip()
	var better []*blockNode
	for _, n := range candidates {
		status := b.index.NodeStatus(n)
		if status.HaveData() && !status.KnownInvalid() &&
			n.workSum.Cmp(tip.workSum) > 0 {

			better = append(better, n)
		}
	}
	slices.SortStableFunc(better, func(x, y *blockNode) int {
		return y.workSum.Cmp(x.workSum)
	})

	// addBelow adds the parent of a block that keeps its chain off the main
	// chain to the candidates, as the chain up to there can still be used.
	addBelow := func(n *blockNode) {
		p := n.parent
		if p.workSum.Cmp(tip.workSum) <= 0 || slices.Contains(better, p) {
			return
		}
		i := slices.IndexFunc(better, func(x *blockNode) bool {
			c := x.workSum.Cmp(p.workSum)
			return c < 0 || c == 0 && x.received > p.received
		})
		if i < 0 {
			i = len(better)
		}
		better = slices.Insert(better, i, p)
	}

	// The parent has less work than its child, so it is always added after
	// the candidate at hand.
	for i := 0; i < len(better); i++ {
		n := better[i]

		// Such a chain can only come back once finalization moves
		// back, and is not marked invalid, as it was valid when stored.
		if b.forksBeforeFinalized(n) {
			log.Debugf("Not switching to block %v, which forks the "+
				"chain below the finalized block", n.hash)
			continue
		}
		detachNodes, attachNodes := b.getReorganizeNodes(n)
		if attachNodes.Len() == 0 {
			// The blocks above the invalid one are marked now.
			for b.index.NodeStatus(n.parent).KnownInvalid() {
				n = n.parent
			}
			addBelow(n)
			continue
		}
		fork := attachNodes.Front().Value.(*blockNode).parent
		if !b.parkedChainUsable(n, fork, attachNodes) {
			addBelow(b.firstParked(attachNodes))
			continue
		}
		pruned, err := b.prunedNode(attachNodes)
		if err != nil {
			return err
		}
		if pruned != nil {
			addBelow(pruned)
			continue
		}
		return b.reorganizeChain(detachNodes, attachNodes)
	}
	return nil
}

// Prune deletes the block data and spend journals for all blocks deeper than
// the set prune depth.
//
// This function is safe for concurrent access.
func (b *BlockChain) Prune() error {
	b.chainLock.Lock()
	defer b.chainLock.Unlock()
	return b.prune()
}

// RollbackUtxoSet will perform an in-memory rollback of the Utxo set to the
// given block height and return a UtxoViewpoint containing the diff between the
// current Utxo set and the Utxo set at the provided height. Calling this function
// will not modify the current Utxo state either in the memory cache or on disk.
//
// This function is safe for concurrent access.
func (b *BlockChain) RollbackUtxoSet(height int32) (*UtxoViewpoint, error) {
	b.chainLock.Lock()
	defer b.chainLock.Unlock()

	tip := b.bestChain.tip()
	if height > tip.height {
		return nil, AssertError(fmt.Sprintf("requested rollback height %d is greater"+
			" than chain tip of %d", height, tip.height))
	}
	if height == tip.height {
		return NewUtxoViewpoint(), nil
	}

	log.Infof("Rolling back %d blocks", tip.height-height)

	// Disconnect all of the blocks back to the provided height.  This
	// entails loading the blocks and their associated spent txos from the
	// database and using that information to unspend all of the spent txos
	// and remove the utxos created by the blocks.
	view := NewUtxoViewpoint()
	for n := tip; n.height > height; n = n.parent {
		var block *bchutil.Block
		err := b.db.View(func(dbTx database.Tx) error {
			var err error
			block, err = dbFetchBlockByNode(dbTx, n)
			return err
		})
		if err != nil {
			return nil, err
		}
		if n.hash != *block.Hash() {
			return nil, AssertError(fmt.Sprintf("detach block node hash %v (height "+
				"%v) does not match previous parent block hash %v", &n.hash,
				n.height, block.Hash()))
		}

		// Load all of the utxos referenced by the block that aren't
		// already in the view.
		err = view.addInputUtxos(b.utxoCache, block, true)
		if err != nil {
			return nil, err
		}

		// Load all of the spent txos for the block from the spend
		// journal.
		var stxos []SpentTxOut
		err = b.db.View(func(dbTx database.Tx) error {
			stxos, err = dbFetchSpendJournalEntry(dbTx, block)
			return err
		})
		if err != nil {
			return nil, err
		}

		err = disconnectTransactions(view, block, stxos)
		if err != nil {
			return nil, err
		}
	}
	log.Info("Finished rolling back blocks")
	return view, nil
}

// pruneTicks returns the tick depth of the deepest block a pruned node keeps.
// The prune depth counts 10-minute blocks, so a node keeps ten times as many
// 1-minute blocks.
func (b *BlockChain) pruneTicks() int64 {
	return int64(b.pruneDepth) * legacyBlockInterval
}

// prune deletes the block data and spend journals for all blocks deeper than
// the set prune depth.
//
// This function MUST be called with the chain state lock held (for writes).
func (b *BlockChain) prune() error {
	prunedHeight := b.prunedHeight
	err := b.db.Update(func(tx database.Tx) error {
		keep := b.bestChain.NodeByTickDepth(b.pruneTicks())
		if keep == nil || keep.parent == nil {
			return nil
		}
		pruneHeight := dbFetchPruneHeight(tx)

		node := keep.parent

		// Delete blocks before the height
		if err := tx.DeleteBlocks(uint32(node.height)); err != nil {
			return err
		}

		// Loop backwards through the chain and delete the spend journals
		for ; node.height >= int32(pruneHeight); node = node.parent {
			hdr := node.Header()
			blockHash := hdr.BlockHash()
			if err := dbRemoveSpendJournalEntry(tx, &blockHash); err != nil {
				return err
			}
			if node.height == 0 {
				break
			}
		}

		// The prune height never goes down, as the blocks below it are
		// gone.  The window can start below it when the chain gets
		// 1-minute blocks, which it holds more of, by upgrading the node
		// or by a reorganization.
		pruneHeight = max(pruneHeight, uint32(keep.height))
		prunedHeight = int32(pruneHeight)
		return dbPutPruneHeight(tx, pruneHeight)
	})
	if err != nil {
		return err
	}
	b.prunedHeight = prunedHeight
	return nil
}

// ReIndexChainState will delete the UTXO database bucket and rebuild the UTXO
// set from blocks on disk. This will take a while.
//
// This function is safe for concurrent access.
func (b *BlockChain) ReIndexChainState() error {
	b.chainLock.Lock()
	defer b.chainLock.Unlock()
	return b.reIndexChainState(false, nil)
}

// reIndexDeleteBatch is the number of entries of the old utxo set a re-index
// or a fast sync deletes per database transaction.
var reIndexDeleteBatch = 100000

// deleteProgressInterval is how often the deletion of the old utxo set logs
// its progress.
var deleteProgressInterval = time.Minute

// deleteBucketKeys deletes the keys of the metadata bucket, batch keys per
// database transaction, until the bucket is empty.  Each batch continues
// after the last key the previous one deleted.  The deleted keys stay in the
// database until it compacts them, and a cursor started from the first key
// would step over all of them again, which makes the deletion quadratic.
//
// The progress is logged every deleteProgressInterval, with the position of
// the last deleted key in the key space, which estimates the share of the
// keys deleted when they start with a hash, as those of the utxo set do.
func deleteBucketKeys(db database.DB, bucketName []byte, batch int) error {
	var last []byte
	var total uint64
	ticker := time.NewTicker(deleteProgressInterval)
	defer ticker.Stop()
	for {
		var deleted int
		err := db.Update(func(dbTx database.Tx) error {
			cursor := dbTx.Metadata().Bucket(bucketName).Cursor()
			var ok bool
			if last == nil {
				ok = cursor.First()
			} else {
				ok = cursor.Seek(last)
			}
			for ; ok && deleted < batch; ok = cursor.Next() {
				last = append(last[:0], cursor.Key()...)
				if err := cursor.Delete(); err != nil {
					return err
				}
				deleted++
			}
			return nil
		})
		if err != nil || deleted < batch {
			return err
		}
		total += uint64(deleted)
		select {
		case <-ticker.C:
			log.Infof("Deletion progress: %d entries deleted (about %d%%)",
				total, int(keySpacePosition(last)*100))
		default:
		}
	}
}

// keySpacePosition returns where the key falls among all keys, from 0 to 1,
// by its first eight bytes.
func keySpacePosition(key []byte) float64 {
	var prefix [8]byte
	copy(prefix[:], key)
	return float64(binary.BigEndian.Uint64(prefix[:])) / (1 << 64)
}

// reIndexResumeNode returns the block an interrupted re-index of the chain
// state can continue after: the block of its last completed flush, or genesis
// when the re-index has to start over.
func (b *BlockChain) reIndexResumeNode() (*blockNode, error) {
	var code byte
	var hash *chainhash.Hash
	err := b.db.View(func(dbTx database.Tx) error {
		var err error
		code, hash, err = dbFetchUtxoStateConsistency(dbTx)
		return err
	})
	if err != nil {
		return nil, err
	}

	// A flush that was interrupted may have written part of the outputs of
	// later blocks.
	genesis := b.bestChain.Genesis()
	if code != ucsConsistent {
		return genesis, nil
	}
	node := b.index.LookupNode(hash)
	if node == nil || !b.bestChain.Contains(node) {
		return genesis, nil
	}
	return node, nil
}

// reIndexChainState rebuilds the utxo set from the blocks on disk.  When resume
// is set, an interrupted re-index continues after its last completed flush.
// An interrupt flushes the utxo set, so the re-index can be resumed from
// there.
//
// This function MUST be called with the chain state lock held (for writes).
func (b *BlockChain) reIndexChainState(resume bool, interrupt <-chan struct{}) error {
	startNode := b.bestChain.Genesis()
	if resume {
		var err error
		if startNode, err = b.reIndexResumeNode(); err != nil {
			return err
		}
	}

	if startNode.height == 0 {
		// Mark the re-index as unfinished and the utxo state as being
		// flushed from genesis, so an interrupted re-index is resumed on
		// the next start, which also finishes deleting the old set.
		err := b.db.Update(func(tx database.Tx) error {
			err := tx.Metadata().Put(chainStateReIndexKeyName, []byte{1})
			if err != nil {
				return err
			}
			return dbPutUtxoStateConsistency(tx, ucsFlushOngoing,
				&startNode.hash)
		})
		if err != nil {
			return err
		}

		// Delete the old utxo set in batches, as deleting the bucket in
		// one transaction holds a deletion for every entry in memory
		// until it commits.  Like that deletion, it is not interrupted.
		log.Info("Deleting the UTXO set...")
		err = deleteBucketKeys(b.db, utxoSetBucketName, reIndexDeleteBatch)
		if err != nil {
			return err
		}
		log.Info("Deletion complete. Re-indexing UTXO set...")
	} else {
		log.Infof("Resuming the UTXO set re-index after height %d...",
			startNode.height)
	}
	b.utxoCache.mtx.Lock()
	b.utxoCache.cachedEntries = make(map[wire.OutPoint]*UtxoEntry)
	b.utxoCache.totalEntryMemory = 0
	b.utxoCache.lastFlushHash = startNode.hash
	b.utxoCache.mtx.Unlock()

	var (
		blk   *bchutil.Block
		view  *UtxoViewpoint
		state *BestState
	)
	ticker := time.NewTicker(time.Minute * 5)
	defer ticker.Stop()
	for _, node := range b.bestChain.nodes[startNode.height+1:] {
		select {
		case <-ticker.C:
			progress := math.Min(float64(node.height)/float64(len(b.bestChain.nodes)), 1.0) * 100
			log.Infof("Re-index progress: processed %d/%d (%.2f%%)",
				node.height, len(b.bestChain.nodes), progress)
		default:
		}

		view = NewUtxoViewpoint()
		err := b.db.View(func(tx database.Tx) error {
			var err error
			blk, err = dbFetchBlockByNode(tx, node)
			return err
		})
		if err != nil {
			return err
		}
		if err = view.addInputUtxos(b.utxoCache, blk, true); err != nil {
			return err
		}
		if err = connectTransactions(view, blk, nil, false); err != nil {
			return err
		}
		if err = b.utxoCache.Commit(view); err != nil {
			return err
		}
		state = newBestState(node, b.tickSchedule(node), 0, 0, 0,
			time.Time{})
		if interruptRequested(interrupt) {
			if err := b.utxoCache.Flush(FlushRequired, state); err != nil {
				return err
			}
			log.Warnf("UTXO set re-index interrupted at height %d",
				node.height)
			return errInterruptRequested
		}
		if err = b.utxoCache.Flush(FlushIfNeeded, state); err != nil {
			return err
		}
	}
	tip := b.bestChain.Tip()
	if state == nil {
		state = newBestState(tip, b.tickSchedule(tip), 0, 0, 0,
			time.Time{})
	}
	if err := b.utxoCache.Flush(FlushRequired, state); err != nil {
		return err
	}

	// The flush is skipped when there is nothing to write, as for a chain
	// of only the genesis block, so mark the state as consistent here.
	err := b.db.Update(func(tx database.Tx) error {
		if err := dbPutUtxoStateConsistency(tx, ucsConsistent,
			&tip.hash); err != nil {
			return err
		}
		return tx.Metadata().Delete(chainStateReIndexKeyName)
	})
	if err != nil {
		return err
	}
	b.utxoCache.mtx.Lock()
	b.utxoCache.lastFlushHash = tip.hash
	b.utxoCache.mtx.Unlock()
	return nil
}

// LocateHeaders returns the headers of the blocks after the first known block
// in the locator until the provided stop hash is reached, or up to a max of
// wire.MaxBlockHeadersPerMsg headers.
//
// In addition, there are two special cases:
//
//   - When no locators are provided, the stop hash is treated as a request for
//     that header, so it will either return the header for the stop hash itself
//     if it is known, or nil if it is unknown
//   - When locators are provided, but none of them are known, headers starting
//     after the genesis block will be returned
//
// This function is safe for concurrent access.
func (b *BlockChain) LocateHeaders(locator BlockLocator, hashStop *chainhash.Hash) []wire.BlockHeader {
	b.chainLock.RLock()
	defer b.chainLock.RUnlock()
	headers := b.locateHeaders(locator, hashStop, wire.MaxBlockHeadersPerMsg)
	return headers
}

// IndexManager provides a generic interface that the is called when blocks are
// connected and disconnected to and from the tip of the main chain for the
// purpose of supporting optional indexes.  An error with an IndexName method is
// logged as the failure of the index it names.
type IndexManager interface {
	// Init is invoked during chain initialize in order to allow the index
	// manager to initialize itself and any indexes it is managing.  The
	// channel parameter specifies a channel the caller can close to signal
	// that the process should be interrupted.  It can be nil if that
	// behavior is not desired.
	Init(*BlockChain, <-chan struct{}) error

	// ConnectBlock is invoked when a new block has been connected to the
	// main chain. The set of output spent within a block is also passed in
	// so indexers can access the previous output scripts input spent if
	// required.
	ConnectBlock(database.Tx, *bchutil.Block, []SpentTxOut) error

	// DisconnectBlock is invoked when a block has been disconnected from
	// the main chain. The set of outputs scripts that were spent within
	// this block is also returned so indexers can clean up the prior index
	// state for this block.
	DisconnectBlock(database.Tx, *bchutil.Block, []SpentTxOut) error
}

// Config is a descriptor which specifies the blockchain instance configuration.
type Config struct {
	// DB defines the database which houses the blocks and will be used to
	// store all metadata created by this package such as the utxo set.
	//
	// This field is required.
	DB database.DB

	// The maximum size in bytes of the UTXO cache.
	//
	// This field is required.
	UtxoCacheMaxSize uint64

	// Interrupt specifies a channel the caller can close to signal that
	// long running operations, such as catching up indexes or performing
	// database migrations, should be interrupted.
	//
	// This field can be nil if the caller does not desire the behavior.
	Interrupt <-chan struct{}

	// ChainParams identifies which chain parameters the chain is associated
	// with.
	//
	// This field is required.
	ChainParams *chaincfg.Params

	// Checkpoints hold caller-defined checkpoints that should be added to
	// the default checkpoints in ChainParams.  Checkpoints must be sorted
	// by height.
	//
	// This field can be nil if the caller does not wish to specify any
	// checkpoints.
	Checkpoints []chaincfg.Checkpoint

	// TimeSource defines the median time source to use for things such as
	// block processing and determining whether or not the chain is current.
	//
	// The caller is expected to keep a reference to the time source as well
	// and add time samples from other peers on the network so the local
	// time is adjusted to be in agreement with other peers.
	TimeSource MedianTimeSource

	// SigCache defines a signature cache to use when when validating
	// signatures.  This is typically most useful when individual
	// transactions are already being validated prior to their inclusion in
	// a block such as what is usually done via a transaction memory pool.
	//
	// This field can be nil if the caller is not interested in using a
	// signature cache.
	SigCache *txscript.SigCache

	// IndexManager defines an index manager to use when initializing the
	// chain and connecting and disconnecting blocks.
	//
	// This field can be nil if the caller does not wish to make use of an
	// index manager.
	IndexManager IndexManager

	// HashCache defines a transaction hash mid-state cache to use when
	// validating transactions. This cache has the potential to greatly
	// speed up transaction validation as re-using the pre-calculated
	// mid-state eliminates the O(N^2) validation complexity due to the
	// SigHashAll flag.
	//
	// This field can be nil if the caller is not interested in using a
	// signature cache.
	HashCache *txscript.HashCache

	// ExcessiveBlockSize is the user-configurable max block size
	ExcessiveBlockSize uint32

	// Prune controls whether or not the blockchain should delete
	// historical blocks and metadata.
	Prune bool

	// PruneDepth is the minimum amount of blocks to keep to protect
	// against a reorg, counted in 10-minute blocks: a 1-minute block counts
	// as a tenth.  Everything after the depth will be deleted whenever we
	// connect a new block.
	PruneDepth uint32

	// ReIndexChainState will delete the UTXO db bucket and rebuild the
	// UTXO set from blocks on disk on startup.
	ReIndexChainState bool

	// FastSync will download, validate, and save the UTXO at the last
	// checkpoint.
	FastSync bool

	// FastSyncDataDir is the download directory for the UTXO set. If this
	// isn't set, it is defaulted to TempDir.
	FastSyncDataDir string

	// Proxy is ip:port of an optional socks5 proxy to use when downloading
	// the UTXO set in fast sync mode.
	Proxy string

	// MaxReorgTicks is the depth in block ticks (seconds) below the tip at
	// which main chain blocks are finalized, so that blocks forking the
	// chain before them are rejected.  Zero falls back to MaxReorgDepth
	// (or DefaultMaxReorgTicks when both are zero) and a negative value
	// disables finalization.
	MaxReorgTicks int64

	// MaxReorgDepth is the legacy alias for MaxReorgTicks in 600-tick
	// units, used when MaxReorgTicks is zero.  Zero selects
	// DefaultMaxReorgTicks and a negative value disables finalization.
	MaxReorgDepth int32

	// FinalizationDelay is how long the node must have been running, and
	// a block known, before the block is finalized.  Zero selects
	// DefaultFinalizationDelay.
	FinalizationDelay time.Duration

	// NoParkDeepReorg turns off parking a block that would reorganize the
	// chain more than one block deep, so that such a block is connected
	// by most work alone.  Blocks parked before stay parked.
	NoParkDeepReorg bool

	// NoAutomaticUnparking turns off unparking a parked chain once it has
	// enough more work than the main chain, so that it stays parked.
	NoAutomaticUnparking bool

	// Upgrade2027ActivationTime, when not nil, replaces the network's
	// Upgrade2027ActivationTime.  The caller checks that it is not before
	// the network's ASERT anchor.
	Upgrade2027ActivationTime *uint64

	// UseStoredUpgrade2027Time, when Upgrade2027ActivationTime is nil,
	// takes the activation time the database was last used with instead
	// of the network's.  It is for tools that work on the data directory
	// of a node.
	UseStoredUpgrade2027Time bool

	// NotifyMaxBlockSizeLookAhead, when not nil, is called with the largest
	// size ABLA can let a block have within the next 2048 blocks, assuming
	// they are all full, once the chain is loaded and whenever its tip
	// changes, as Bitcoin Cash Node updates the look-ahead guess that limits
	// the block messages it accepts.  It is called with the chain lock
	// held, so it must not call into the chain.
	NotifyMaxBlockSizeLookAhead func(size uint64)
}

// New returns a BlockChain instance using the provided configuration details.
func New(config *Config) (*BlockChain, error) {
	// Enforce required config fields.
	if config.DB == nil {
		return nil, AssertError("blockchain.New database is nil")
	}
	if config.ChainParams == nil {
		return nil, AssertError("blockchain.New chain parameters nil")
	}
	if config.TimeSource == nil {
		return nil, AssertError("blockchain.New timesource is nil")
	}
	if config.ExcessiveBlockSize < LegacyMaxBlockSize {
		return nil, AssertError("blockchain.New excessive block size set lower than LegacyBlockSize")
	}

	// Generate a checkpoint by height map from the provided checkpoints
	// and assert the provided checkpoints are sorted by height as required.
	var checkpointsByHeight map[int32]*chaincfg.Checkpoint
	var prevCheckpointHeight int32
	if len(config.Checkpoints) > 0 {
		checkpointsByHeight = make(map[int32]*chaincfg.Checkpoint)
		for i := range config.Checkpoints {
			checkpoint := &config.Checkpoints[i]
			if checkpoint.Height <= prevCheckpointHeight {
				return nil, AssertError("blockchain.New " +
					"checkpoints are not sorted by height")
			}

			checkpointsByHeight[checkpoint.Height] = checkpoint
			prevCheckpointHeight = checkpoint.Height
		}
	}

	params := config.ChainParams
	targetTimespan := int64(params.TargetTimespan / time.Second)
	targetTimePerBlock := int64(params.TargetTimePerBlock / time.Second)
	adjustmentFactor := params.RetargetAdjustmentFactor

	ablaConfig := ABLAConfig{
		epsilon0:        params.ABLAConfig.Epsilon0,
		beta0:           params.ABLAConfig.Beta0,
		n0:              params.ABLAConfig.N0,
		gammaReciprocal: params.ABLAConfig.GammaReciprocal,
		zetaXB7:         params.ABLAConfig.ZetaXB7,
		thetaReciprocal: params.ABLAConfig.ThetaReciprocal,
		delta:           params.ABLAConfig.Delta,
		fixedSize:       params.ABLAConfig.FixedSize,
	}
	ablaConfig.SetMax()
	err := ablaConfig.IsValid()
	if err != nil {
		return nil, AssertError(err.String())
	}

	ablaState := ABLAState{
		blockHeight:       uint64(params.ABLAForkHeight),
		controlBlockSize:  ablaConfig.epsilon0,
		elasticBufferSize: ablaConfig.beta0,
	}
	err = ablaState.IsValid(&ablaConfig)
	if err != nil {
		return nil, AssertError(err.String())
	}

	b := BlockChain{
		checkpoints:         config.Checkpoints,
		checkpointsByHeight: checkpointsByHeight,
		db:                  config.DB,
		chainParams:         params,
		timeSource:          config.TimeSource,
		sigCache:            config.SigCache,
		excessiveBlockSize:  config.ExcessiveBlockSize,
		notifyLookAhead:     config.NotifyMaxBlockSizeLookAhead,
		ablaConfig:          ablaConfig,
		ablaState:           ablaState,
		indexManager:        config.IndexManager,
		minRetargetTimespan: targetTimespan / adjustmentFactor,
		maxRetargetTimespan: targetTimespan * adjustmentFactor,
		blocksPerRetarget:   int32(targetTimespan / targetTimePerBlock),
		index:               newBlockIndex(config.DB, params),
		utxoCache:           newUtxoCache(config.DB, config.UtxoCacheMaxSize),
		hashCache:           config.HashCache,
		bestChain:           newChainView(nil),
		orphans:             make(map[chainhash.Hash]*orphanBlock),
		prevOrphans:         make(map[chainhash.Hash][]*orphanBlock),
		headers:             newHeaderTree(),
		warningCaches:       newThresholdCaches(vbNumBits),
		deploymentCaches:    newThresholdCaches(chaincfg.DefinedDeployments),
		pruneMode:           config.Prune,
		pruneDepth:          config.PruneDepth,
		fastSyncDataDir:     config.FastSyncDataDir,
		fastSyncDone:        make(chan struct{}),
		shutdownRequest:     make(chan struct{}),
		maxReorgTicks:       config.MaxReorgTicks,
		finalizationDelay:   config.FinalizationDelay,
		startTime:           time.Now().Unix(),
		parkDeepReorg:       !config.NoParkDeepReorg,
		automaticUnparking:  !config.NoAutomaticUnparking,
	}
	if b.maxReorgTicks == 0 {
		switch {
		case config.MaxReorgDepth < 0:
			b.maxReorgTicks = -1
		case config.MaxReorgDepth > 0:
			b.maxReorgTicks = int64(config.MaxReorgDepth) * legacyBlockInterval
		default:
			b.maxReorgTicks = DefaultMaxReorgTicks
		}
	}
	if b.finalizationDelay == 0 {
		b.finalizationDelay = DefaultFinalizationDelay
	}
	b.upgrade2027ActivationTime = params.Upgrade2027ActivationTime
	if config.Upgrade2027ActivationTime != nil {
		b.upgrade2027ActivationTime = *config.Upgrade2027ActivationTime
	} else if config.UseStoredUpgrade2027Time {
		err := b.db.View(func(dbTx database.Tx) error {
			stored, ok, err := dbFetchUpgrade2027Time(dbTx)
			if ok {
				b.upgrade2027ActivationTime = stored
			}
			return err
		})
		if err != nil {
			return nil, err
		}
	}

	// A fast sync whose download of the utxo set was not verified can only
	// be finished by another fast sync, since the utxo set is incomplete
	// and the blocks below the headers it stored are missing.
	var fastSyncUnfinished bool
	if err := b.db.View(func(dbTx database.Tx) error {
		fastSyncUnfinished = dbTx.Metadata().Get(chainStateFastSyncKeyName) != nil
		return nil
	}); err != nil {
		return nil, err
	}

	// Initialize the chain state from the passed database.  When the db
	// does not yet contain any chain state, both it and the chain state
	// will be initialized to contain only the genesis block.  The tip of
	// an unfinished fast sync can be a header without its block.
	if err := b.initChainState(config.FastSync || fastSyncUnfinished); err != nil {
		return nil, err
	}
	b.notifyMaxBlockSizeLookAhead()

	bestNode := b.bestChain.Tip()
	for _, n := range b.index.tipsAbove(bestNode) {
		b.noteParked(n)
	}
	lastCheckpoint := b.LatestCheckpoint()
	config.FastSync = config.FastSync && lastCheckpoint != nil && bestNode.height <= lastCheckpoint.Height
	if fastSyncUnfinished && !config.FastSync {
		return nil, fmt.Errorf("a fast sync has not finished downloading " +
			"the UTXO set, restart with --fastsync to download it again")
	}

	// Fast sync downloads the utxo set of the last checkpoint, so it is
	// refused before the database changes when that checkpoint has none.
	if config.FastSync && (lastCheckpoint.UtxoSetHash == nil || len(lastCheckpoint.UtxoSetSources) == 0 || lastCheckpoint.UtxoSetSize == 0) {
		errStr := fmt.Sprintf("chain with %s params does not support fastsync mode", b.chainParams.Name)
		return nil, AssertError(errStr)
	}

	// A re-index of the chain state that was interrupted is resumed below.
	// A re-index needs all blocks, which pruning and fast sync remove.
	var resumeReIndex, wasPruned bool
	if err := b.db.View(func(dbTx database.Tx) error {
		resumeReIndex = dbTx.Metadata().Get(chainStateReIndexKeyName) != nil
		wasPruned = bytes.Equal(dbFetchBlockchainType(dbTx),
			prunedBlockchainEntryValue)
		return nil
	}); err != nil {
		return nil, err
	}
	if config.ReIndexChainState || resumeReIndex {
		if wasPruned {
			return nil, fmt.Errorf("the UTXO set can't be re-indexed " +
				"because the database was pruned or fast synced " +
				"and is missing blocks, a full resync is needed")
		}
		if config.Prune || config.FastSync {
			return nil, fmt.Errorf("the UTXO set re-index needs all " +
				"blocks, restart without pruning or fast sync")
		}
	}

	// Make sure the utxo state is caught up if it was left in an inconsistent
	// state, unless it is rebuilt below anyway.
	if !config.ReIndexChainState && !resumeReIndex {
		err := b.utxoCache.InitConsistentState(bestNode, b.index,
			config.FastSync, config.Interrupt)
		if err != nil {
			return nil, err
		}
	}

	// Perform any upgrades to the various chain-specific buckets as needed.
	if err := b.maybeUpgradeDbBuckets(config.Interrupt); err != nil {
		return nil, err
	}

	// If we're running in pruned mode or fast sync mode then set the chain type in the
	// database. If not load the chain type from the database.
	if config.Prune || config.FastSync {
		err := b.db.Update(func(tx database.Tx) error {
			return dbPutBlockchainType(tx, prunedBlockchainEntryValue)
		})
		if err != nil {
			return nil, err
		}
		b.isPruned = true
	} else {
		if err := b.db.View(func(tx database.Tx) error {
			chainType := dbFetchBlockchainType(tx)
			if bytes.Equal(chainType, prunedBlockchainEntryValue) {
				b.isPruned = true
			}
			return nil
		}); err != nil {
			return nil, err
		}
	}

	// If we are pruned then done set any indexes as the manager cannot
	// currently handle a pruned chain.
	if b.isPruned {
		b.indexManager = nil
	}

	// Initialize and catch up all of the currently active optional indexes
	// as needed.  The failure of an index the error names is that index's,
	// as requestShutdown has it.
	if b.indexManager != nil {
		err := b.indexManager.Init(&b, config.Interrupt)
		var index interface{ IndexName() string }
		if errors.As(err, &index) {
			return nil, fmt.Errorf("failed to update the %s: %w",
				index.IndexName(), err)
		}
		if err != nil {
			return nil, err
		}
	}

	// Initialize rule change threshold state caches.
	if err := b.initThresholdCaches(); err != nil {
		return nil, err
	}

	// Load the prune height, and run an initial prune if prune mode is set.
	prunedHeight, pruneErr := b.PruneHeight()
	if pruneErr != nil {
		return nil, pruneErr
	}
	b.prunedHeight = prunedHeight
	if b.isPruned && b.prunedHeight == 0 {
		if err := b.storeMissingBlocksPruneHeight(); err != nil {
			return nil, err
		}
	}
	if b.pruneMode {
		if err := b.Prune(); err != nil {
			return nil, err
		}
	}

	if config.ReIndexChainState || resumeReIndex {
		log.Info("Re-indexing UTXO set from disk. This will take a while...")
		err := b.reIndexChainState(!config.ReIndexChainState,
			config.Interrupt)
		if err != nil {
			// A rebuild that can't read the stored blocks leaves only
			// a sync from scratch, which the advice to re-index the
			// chain state leaves out until then.
			if isDbErr(err) {
				log.Criticalf("Re-indexing the UTXO set failed: %v",
					err)
				log.Critical("The UTXO set can't be rebuilt from the " +
					"stored blocks. Sync again from an empty data " +
					"directory")
			}
			return nil, err
		}
		log.Info("Re-indexing complete")
	}

	if config.FastSync {
		b.fastSync = true
		if err := b.storeFastSyncPruneHeight(lastCheckpoint.Height); err != nil {
			return nil, err
		}
		go func() {
			if err := b.fastSyncUtxoSet(lastCheckpoint, config.Proxy); err != nil {
				log.Errorf("fast sync UTXO set failed: %v", err)
			}
		}()
	} else if len(b.index.tipsAbove(b.bestChain.Tip())) > 0 {
		// Re-evaluate stored side chains (for example a parked chain
		// that now qualifies for automatic unparking under the current
		// flags), as Bitcoin Cash Node's startup ActivateBestChain does.
		if err := b.reorganizeToBestKnown(); err != nil {
			return nil, err
		}
		if writeErr := b.index.flushToDB(); writeErr != nil {
			log.Warnf("Error flushing block index changes to disk: %v", writeErr)
		}
		b.chainLock.Lock()
		b.bestParked = nil
		for _, n := range b.index.tipsAbove(b.bestChain.Tip()) {
			b.noteParked(n)
		}
		b.chainLock.Unlock()
	}

	if b.maxReorgTicks < 0 {
		log.Info("Block finalization is disabled")
	} else {
		log.Infof("Blocks %d ticks deep are finalized once known for %v, "+
			"and blocks forking the chain below them are rejected",
			b.maxReorgTicks, b.finalizationDelay)
	}
	switch {
	case b.parkDeepReorg && b.automaticUnparking:
		log.Info("Blocks that would reorganize the chain more than one " +
			"block deep are parked until their chain has enough work")
	case b.parkDeepReorg:
		log.Info("Blocks that would reorganize the chain more than one " +
			"block deep are parked, and automatic unparking is disabled")
	case b.automaticUnparking:
		log.Info("Block parking is disabled")
	default:
		log.Info("Block parking and automatic unparking are disabled")
	}

	bestNode = b.bestChain.Tip()
	log.Infof("Chain state (height %d, hash %v, totaltx %d, work %v)",
		bestNode.height, bestNode.hash, b.stateSnapshot.TotalTxns,
		bestNode.workSum)

	return &b, nil
}

// RequestedProcessShutdown returns a channel that is closed when the chain
// state could not be written and the process should shut down.
func (b *BlockChain) RequestedProcessShutdown() <-chan struct{} {
	return b.shutdownRequest
}

// requestShutdown logs the failure to write the chain state, or that of the
// index an error of the index manager names, and requests the process to shut
// down, since the chain can't safely continue without it.
func (b *BlockChain) requestShutdown(err error) {
	var index interface{ IndexName() string }
	if errors.As(err, &index) {
		log.Criticalf("Failed to update the %s: %v", index.IndexName(), err)
	} else {
		log.Criticalf("Failed to write the chain state: %v", err)
	}
	b.closeShutdownRequest()
}

// requestDatabaseErrorShutdown logs the database error err that stopped a
// block, with how to recover when the database is corrupt, and requests the
// process to shut down, since blocks that need the data can't be connected.
// BCHN stops the same way when it cannot read a block or the UTXO set.  The
// shutdown still flushes the caches and closes the database.
func (b *BlockChain) requestDatabaseErrorShutdown(err error) {
	if isDbCorruptionErr(err) {
		log.Criticalf("The database is corrupt: %v", err)
		log.Critical("Restart with --reindexchainstate to rebuild the " +
			"UTXO set from the stored blocks")
	} else {
		log.Criticalf("A database error stopped block processing: %v",
			err)
	}
	b.closeShutdownRequest()
}

// closeShutdownRequest requests the process to shut down, once.
func (b *BlockChain) closeShutdownRequest() {
	b.shutdownRequestOnce.Do(func() {
		log.Critical("Requesting shutdown")
		close(b.shutdownRequest)
	})
}

// flushUtxoCache flushes the utxo cache according to the mode and requests
// a shutdown when that fails.
func (b *BlockChain) flushUtxoCache(mode FlushMode, state *BestState) error {
	err := b.utxoCache.Flush(mode, state)
	if err != nil {
		b.requestShutdown(err)
	}
	return err
}

// CachedStateSize returns the total size of the cached state of the blockchain
// in bytes.
func (b *BlockChain) CachedStateSize() uint64 {
	return b.utxoCache.TotalMemoryUsage()
}

// FlushCachedState flushes all the cached state of the blockchain to the
// database.
//
// This method is safe for concurrent access.
func (b *BlockChain) FlushCachedState(mode FlushMode) error {
	b.chainLock.Lock()
	defer b.chainLock.Unlock()
	return b.flushUtxoCache(mode, b.stateSnapshot)
}
