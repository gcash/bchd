// Copyright (c) 2015-2017 The btcsuite developers
// Use of this source code is governed by an ISC
// license that can be found in the LICENSE file.

package blockchain

import (
	"bytes"
	"cmp"
	"math/big"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/gcash/bchd/chaincfg"
	"github.com/gcash/bchd/chaincfg/chainhash"
	"github.com/gcash/bchd/database"
	"github.com/gcash/bchd/wire"
)

// blockStatus is a bit field representing the validation state of the block.
type blockStatus byte

const (
	// statusDataStored indicates that the block's payload is stored on disk.
	statusDataStored blockStatus = 1 << iota

	// statusValid indicates that the block has been fully validated.
	statusValid

	// statusValidateFailed indicates that the block has failed validation.
	statusValidateFailed

	// statusInvalidAncestor indicates that one of the block's ancestors has
	// has failed validation, thus the block is also invalid.
	statusInvalidAncestor

	// statusParked indicates that the block would have caused a deep
	// reorganization when it was received, or was parked by hand, so the
	// chain through it is not connected until it has enough work to be
	// unparked.  It is independent of the validation state.
	statusParked

	// statusNone indicates that the block has no validation state flags set.
	//
	// NOTE: This must be defined last in order to avoid influencing iota.
	statusNone blockStatus = 0
)

// HaveData returns whether the full block data is stored in the database. This
// will return false for a block node where only the header is downloaded or
// kept.
func (status blockStatus) HaveData() bool {
	return status&statusDataStored != 0
}

// KnownValid returns whether the block is known to be valid. This will return
// false for a valid block that has not been fully validated yet.
func (status blockStatus) KnownValid() bool {
	return status&statusValid != 0
}

// KnownInvalid returns whether the block is known to be invalid. This may be
// because the block itself failed validation or any of its ancestors is
// invalid. This will return false for invalid blocks that have not been proven
// invalid yet.
func (status blockStatus) KnownInvalid() bool {
	return status&(statusValidateFailed|statusInvalidAncestor) != 0
}

// Parked returns whether the block is parked.  A block whose ancestor is
// parked is on a parked chain without being parked itself.
func (status blockStatus) Parked() bool {
	return status&statusParked != 0
}

// blockNode represents a block within the block chain and is primarily used to
// aid in selecting the best chain to be the main chain.  The main chain is
// stored into the block database.
type blockNode struct {
	// NOTE: Additions, deletions, or modifications to the order of the
	// definitions in this struct should not be changed without considering
	// how it affects alignment on 64-bit platforms.  The current order is
	// specifically crafted to result in minimal padding.  There will be
	// hundreds of thousands of these in memory, so a few extra bytes of
	// padding adds up.

	// parent is the parent block for this node.
	parent *blockNode

	// skip is an earlier ancestor, at skipHeight(height), so Ancestor
	// takes O(log n) steps.
	skip *blockNode

	// hash is the double sha 256 of the block.
	hash chainhash.Hash

	// workSum is the total amount of work in the chain up to and including
	// this node.
	workSum *big.Int

	// height is the position in the block chain.
	height int32

	// Some fields from block headers to aid in best chain selection and
	// reconstructing headers from memory.  These must be treated as
	// immutable and are intentionally ordered to avoid padding on 64-bit
	// platforms.
	version    int32
	bits       uint32
	nonce      uint32
	timestamp  int64
	merkleRoot chainhash.Hash

	// status is a bitfield representing the validation state of the block. The
	// status field, unlike the other fields, may be written to and so should
	// only be accessed using the concurrent-safe NodeStatus method on
	// blockIndex once the node has been added to the global index.
	status blockStatus

	// nextInterval is the target interval, in ticks, of the block's
	// children: 60 once the upgrade to 1-minute blocks applies after this
	// block, else 600.  It fits in the padding.
	nextInterval uint16

	// received is when the block was received, in unix seconds, or zero
	// for blocks loaded from the database.  It fits in the padding.
	received uint32

	// ticks is the sum of the target intervals of the blocks up to and
	// including this one, zero for the genesis block.  Like nextInterval,
	// it is computed when the node is created and never stored.
	ticks int64
}

// initBlockNode initializes a block node from the given header and parent node,
// calculating the height, workSum and ticks from the respective fields on the
// parent.  The upgrade to 1-minute blocks applies to the children of the node
// once its median time past reaches upgrade2027Time.  This function is NOT
// safe for concurrent access.  It must only be called when initially creating
// a node.
func initBlockNode(node *blockNode, blockHeader *wire.BlockHeader, parent *blockNode,
	upgrade2027Time uint64) {

	*node = blockNode{
		hash:       blockHeader.BlockHash(),
		workSum:    CalcWork(blockHeader.Bits),
		version:    blockHeader.Version,
		bits:       blockHeader.Bits,
		nonce:      blockHeader.Nonce,
		timestamp:  blockHeader.Timestamp.Unix(),
		merkleRoot: blockHeader.MerkleRoot,
	}
	if parent != nil {
		node.parent = parent
		node.height = parent.height + 1
		node.workSum = node.workSum.Add(parent.workSum, node.workSum)
		node.skip = parent.Ancestor(skipHeight(node.height))
		node.ticks = parent.ticks + int64(parent.nextInterval)
	}
	node.nextInterval = legacyBlockInterval
	if upgrade2027Active(node.pastMedianTime(), upgrade2027Time) {
		node.nextInterval = upgrade2027BlockInterval
	}
}

// changesInterval returns whether the target interval of the node's children
// differs from its own, as at the block that activates 1-minute blocks.
func (node *blockNode) changesInterval() bool {
	return node.parent != nil &&
		node.parent.nextInterval != node.nextInterval
}

// newBlockNode returns a new block node for the given block header and parent
// node, calculating the height, workSum and ticks from the respective fields on
// the parent. This function is NOT safe for concurrent access.
func newBlockNode(blockHeader *wire.BlockHeader, parent *blockNode,
	upgrade2027Time uint64) *blockNode {

	var node blockNode
	initBlockNode(&node, blockHeader, parent, upgrade2027Time)
	return &node
}

// Header constructs a block header from the node and returns it.
//
// This function is safe for concurrent access.
func (node *blockNode) Header() wire.BlockHeader {
	// No lock is needed because all accessed fields are immutable.
	prevHash := &zeroHash
	if node.parent != nil {
		prevHash = &node.parent.hash
	}
	return wire.BlockHeader{
		Version:    node.version,
		PrevBlock:  *prevHash,
		MerkleRoot: node.merkleRoot,
		Timestamp:  time.Unix(node.timestamp, 0),
		Bits:       node.bits,
		Nonce:      node.nonce,
	}
}

// Ancestor returns the ancestor block node at the provided height by following
// the chain backwards from this node.  The returned block will be nil when a
// height is requested that is after the height of the passed node or is less
// than zero.
//
// This function is safe for concurrent access.
func (node *blockNode) Ancestor(height int32) *blockNode {
	if height < 0 || height > node.height {
		return nil
	}

	n := node
	for n != nil && n.height != height {
		n = n.ancestorStep(height)
	}

	return n
}

// ancestorStep returns the next node on the walk from node towards its
// ancestor at the given height.  It takes the skip unless that overshoots,
// or the parent's skip lands closer to the target without overshooting.
func (node *blockNode) ancestorStep(height int32) *blockNode {
	h := skipHeight(node.height)
	hPrev := skipHeight(node.height - 1)
	if node.skip != nil && (h == height || (h > height &&
		!(hPrev < h-2 && hPrev >= height))) {
		return node.skip
	}
	return node.parent
}

// invertLowestOne clears the lowest set bit of n.
func invertLowestOne(n int32) int32 {
	return n & (n - 1)
}

// skipHeight returns the height of the skip ancestor of a node at the given
// height, as in Bitcoin Core.
func skipHeight(height int32) int32 {
	if height < 2 {
		return 0
	}
	// Odd heights skip a little less far, so that every node is reached
	// in O(log n) steps.
	if height&1 != 0 {
		return invertLowestOne(invertLowestOne(height-1)) + 1
	}
	return invertLowestOne(height)
}

// RelativeAncestor returns the ancestor block node a relative 'distance' blocks
// before this node.  This is equivalent to calling Ancestor with the node's
// height minus provided distance.
//
// This function is safe for concurrent access.
func (node *blockNode) RelativeAncestor(distance int32) *blockNode {
	return node.Ancestor(node.height - distance)
}

// CalcPastMedianTime calculates the median time of the previous few blocks
// prior to, and including, the block node.
//
// This function is safe for concurrent access.
func (node *blockNode) CalcPastMedianTime() time.Time {
	// Create a slice of the previous few block timestamps used to calculate
	// the median per the number defined by the constant medianTimeBlocks.
	timestamps := make([]int64, medianTimeBlocks)
	numNodes := 0
	iterNode := node
	for i := 0; i < medianTimeBlocks && iterNode != nil; i++ {
		timestamps[i] = iterNode.timestamp
		numNodes++

		iterNode = iterNode.parent
	}

	// Prune the slice to the actual number of available timestamps which
	// will be fewer than desired near the beginning of the block chain
	// and sort them.
	timestamps = timestamps[:numNodes]
	sort.Sort(timeSorter(timestamps))

	// NOTE: The consensus rules incorrectly calculate the median for even
	// numbers of blocks.  A true median averages the middle two elements
	// for a set with an even number of elements in it.   Since the constant
	// for the previous number of blocks to be used is odd, this is only an
	// issue for a few blocks near the beginning of the chain.  I suspect
	// this is an optimization even though the result is slightly wrong for
	// a few of the first blocks since after the first few blocks, there
	// will always be an odd number of blocks in the set per the constant.
	//
	// This code follows suit to ensure the same rules are used, however, be
	// aware that should the medianTimeBlocks constant ever be changed to an
	// even number, this code will be wrong.
	medianTimestamp := timestamps[numNodes/2]
	return time.Unix(medianTimestamp, 0)
}

// pastMedianTime returns the same median time as CalcPastMedianTime, as a
// unix timestamp, without allocating.
func (node *blockNode) pastMedianTime() int64 {
	var timestamps [medianTimeBlocks]int64
	numNodes := 0
	for n := node; numNodes < medianTimeBlocks && n != nil; n = n.parent {
		// Insertion sort.
		ts := n.timestamp
		i := numNodes
		for i > 0 && timestamps[i-1] > ts {
			timestamps[i] = timestamps[i-1]
			i--
		}
		timestamps[i] = ts
		numNodes++
	}
	return timestamps[numNodes/2]
}

// blockIndex provides facilities for keeping track of an in-memory index of the
// block chain.  Although the name block chain suggests a single chain of
// blocks, it is actually a tree-shaped structure where any node can have
// multiple children.  However, there can only be one active branch which does
// indeed form a chain from the tip all the way back to the genesis block.
type blockIndex struct {
	// The following fields are set when the instance is created and can't
	// be changed afterwards, so there is no need to protect them with a
	// separate mutex.
	db          database.DB
	chainParams *chaincfg.Params

	sync.RWMutex
	index map[chainhash.Hash]*blockNode
	dirty map[*blockNode]struct{}
}

// newBlockIndex returns a new empty instance of a block index.  The index will
// be dynamically populated as block nodes are loaded from the database and
// manually added.
func newBlockIndex(db database.DB, chainParams *chaincfg.Params) *blockIndex {
	return &blockIndex{
		db:          db,
		chainParams: chainParams,
		index:       make(map[chainhash.Hash]*blockNode),
		dirty:       make(map[*blockNode]struct{}),
	}
}

// HaveBlock returns whether or not the block index contains the provided hash.
//
// This function is safe for concurrent access.
func (bi *blockIndex) HaveBlock(hash *chainhash.Hash) bool {
	bi.RLock()
	defer bi.RUnlock()
	_, hasBlock := bi.index[*hash]
	return hasBlock
}

// LookupNode returns the block node identified by the provided hash.  It will
// return nil if there is no entry for the hash.
//
// This function is safe for concurrent access.
func (bi *blockIndex) LookupNode(hash *chainhash.Hash) *blockNode {
	bi.RLock()
	defer bi.RUnlock()
	node := bi.index[*hash]
	return node
}

// AddNode adds the provided node to the block index and marks it as dirty.
// Duplicate entries are not checked so it is up to caller to avoid adding them.
//
// This function is safe for concurrent access.
func (bi *blockIndex) AddNode(node *blockNode) {
	bi.Lock()
	defer bi.Unlock()
	bi.addNode(node)
	bi.dirty[node] = struct{}{}
}

// addNode adds the provided node to the block index, but does not mark it as
// dirty. This can be used while initializing the block index.
//
// This function is NOT safe for concurrent access.
func (bi *blockIndex) addNode(node *blockNode) {
	bi.index[node.hash] = node
}

// tipsAbove returns the nodes of the index with their data, not known to be
// invalid and with more work than node, on which no other such node builds,
// in the order they were received.  It reads every node of the index.
//
// This function is safe for concurrent access.
func (bi *blockIndex) tipsAbove(node *blockNode) []*blockNode {
	bi.RLock()
	defer bi.RUnlock()

	var above []*blockNode
	built := make(map[*blockNode]struct{})
	for _, n := range bi.index {
		if n.status.HaveData() && !n.status.KnownInvalid() &&
			n.workSum.Cmp(node.workSum) > 0 {

			above = append(above, n)
			built[n.parent] = struct{}{}
		}
	}
	above = slices.DeleteFunc(above, func(n *blockNode) bool {
		_, ok := built[n]
		return ok
	})
	slices.SortFunc(above, func(a, b *blockNode) int {
		return cmp.Or(cmp.Compare(a.received, b.received),
			bytes.Compare(a.hash[:], b.hash[:]))
	})
	return above
}

// descendants returns the nodes of the index that build on node, lowest first
// and, at a height, in the order they were received.  It reads every node of
// the index.
//
// This function is safe for concurrent access.
func (bi *blockIndex) descendants(node *blockNode) []*blockNode {
	bi.RLock()
	defer bi.RUnlock()

	var above []*blockNode
	for _, n := range bi.index {
		if n.height > node.height {
			above = append(above, n)
		}
	}
	slices.SortFunc(above, func(a, b *blockNode) int {
		return cmp.Or(cmp.Compare(a.height, b.height),
			cmp.Compare(a.received, b.received),
			bytes.Compare(a.hash[:], b.hash[:]))
	})

	found := map[*blockNode]struct{}{node: {}}
	var descendants []*blockNode
	for _, n := range above {
		if _, ok := found[n.parent]; ok {
			found[n] = struct{}{}
			descendants = append(descendants, n)
		}
	}
	return descendants
}

// NodeStatus provides concurrent-safe access to the status field of a node.
//
// This function is safe for concurrent access.
func (bi *blockIndex) NodeStatus(node *blockNode) blockStatus {
	bi.RLock()
	defer bi.RUnlock()
	status := node.status
	return status
}

// SetStatusFlags flips the provided status flags on the block node to on,
// regardless of whether they were on or off previously. This does not unset any
// flags currently on.
//
// This function is safe for concurrent access.
func (bi *blockIndex) SetStatusFlags(node *blockNode, flags blockStatus) {
	bi.Lock()
	defer bi.Unlock()
	node.status |= flags
	bi.dirty[node] = struct{}{}
}

// UnsetStatusFlags flips the provided status flags on the block node to off,
// regardless of whether they were on or off previously.
//
// This function is safe for concurrent access.
func (bi *blockIndex) UnsetStatusFlags(node *blockNode, flags blockStatus) {
	bi.Lock()
	defer bi.Unlock()
	node.status &^= flags
	bi.dirty[node] = struct{}{}
}

// flushToDB writes all dirty block nodes to the database. If all writes
// succeed, this clears the dirty set.
func (bi *blockIndex) flushToDB() error {
	bi.Lock()
	defer bi.Unlock()
	if len(bi.dirty) == 0 {
		return nil
	}

	err := bi.db.Update(func(dbTx database.Tx) error {
		for node := range bi.dirty {
			err := dbStoreBlockNode(dbTx, node)
			if err != nil {
				return err
			}
		}
		return nil
	})

	// If write was successful, clear the dirty set.
	if err == nil {
		bi.dirty = make(map[*blockNode]struct{})
	}

	return err
}
