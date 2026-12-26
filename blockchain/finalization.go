// Copyright (c) 2026 The bchd developers
// Use of this source code is governed by an ISC
// license that can be found in the LICENSE file.

package blockchain

import (
	"fmt"
	"slices"
	"time"

	"github.com/gcash/bchd/chaincfg/chainhash"
)

const (
	// DefaultMaxReorgDepth is the default depth below the tip, in 600-tick
	// blocks, at which main chain blocks are finalized.
	DefaultMaxReorgDepth = 10

	// DefaultMaxReorgTicks is the default depth below the tip, in block
	// ticks (seconds), at which main chain blocks are finalized, so they
	// can no longer be reorged: 6,000 ticks (10 legacy 10-minute blocks,
	// or 100 1-minute blocks after the May 2027 upgrade).
	DefaultMaxReorgTicks = DefaultMaxReorgDepth * legacyBlockInterval

	// DefaultFinalizationDelay is the default time a block must have been
	// known, and the node running, before the block can be finalized.
	DefaultFinalizationDelay = 2 * time.Hour
)

// findBlockToFinalize returns the block to finalize at time now, in Unix
// seconds, with tip as the main chain tip, or nil.  This is the newest block
// that is at least maxReorgTicks ticks below the tip and has been known for
// the finalization delay.  Blocks loaded from disk count as known since startup.
// Nothing is finalized while the tip has less than the minimum chain work.
//
// This function MUST be called with the chain state lock held (for writes).
func (b *BlockChain) findBlockToFinalize(tip *blockNode, now int64) *blockNode {
	if b.maxReorgTicks < 0 {
		return nil
	}

	// Bitcoin Cash Node never downloads a chain with less than the minimum
	// chain work, but a sync peer can feed this node one.  Finalizing such a
	// chain would keep the node on it, so wait until the chain has that work.
	minWork := b.chainParams.MinimumChainWork
	if minWork != nil && tip.workSum.Cmp(minWork) < 0 {
		return nil
	}

	delay := int64(b.finalizationDelay / time.Second)
	if now < b.startTime+delay {
		return nil
	}

	candidate := b.bestChain.nodeByTickDepth(b.maxReorgTicks)
	if candidate == nil ||
		(b.finalizedNode != nil && candidate.height <= b.finalizedNode.height) {

		return nil
	}
	return b.finalizeQueue.newestKnown(candidate, b.finalizedNode, now-delay)
}

// receiveQueue finds the newest block received by a given time in a range of
// the main chain that moves up with the tip.  During a sync the range holds
// every block of the last finalization delay, so it is not walked for each new
// block.
//
// The clock can step back between two blocks, so receive times can decrease
// along the chain.  A block that has a newer one received no later than itself
// is never the newest received by any time, so only the others are queued.
// Their receive times increase with their height, and there is at most one for
// each second.
type receiveQueue struct {
	// nodes are the queued blocks of the range, lowest first.
	nodes []*blockNode

	// base and top bound the range, from the block after the height base
	// up to top.  There is no range while top is nil.
	base int32
	top  *blockNode

	// steps counts the blocks looked at, for tests.
	steps uint64
}

// newestKnown returns the newest block received by the passed time, in Unix
// seconds, from candidate down to the block after finalized, or nil.
// finalized is an ancestor of candidate, or nil when the range goes down to
// genesis.
func (q *receiveQueue) newestKnown(candidate, finalized *blockNode, by int64) *blockNode {
	floor := int32(-1)
	if finalized != nil {
		floor = finalized.height
	}

	// Start over when the range no longer extends the last one, after a
	// reorganization or when finalization moved back.
	if q.top != nil && (floor < q.base ||
		candidate.Ancestor(q.top.height) != q.top) {

		q.nodes, q.top = nil, nil
	}

	// Collect the blocks to queue among those new to the range.  Nothing
	// below a block received in time can be the newest one.
	var added []*blockNode
	base := floor
	for n := candidate; n != nil && n != q.top && n.height > floor; n = n.parent {
		q.steps++
		if len(added) == 0 || n.received < added[len(added)-1].received {
			added = append(added, n)
		}
		if int64(n.received) <= by {
			q.nodes = nil
			base = n.height - 1
			break
		}
	}
	if len(added) > 0 {
		oldest := added[len(added)-1].received
		for len(q.nodes) > 0 &&
			q.nodes[len(q.nodes)-1].received >= oldest {

			q.steps++
			q.nodes = q.nodes[:len(q.nodes)-1]
		}
		slices.Reverse(added)
		q.nodes = append(q.nodes, added...)
	}
	q.base, q.top = base, candidate

	// Drop the blocks that are final, and those with a newer one that was
	// received in time.
	for len(q.nodes) > 0 && (q.nodes[0].height <= floor ||
		len(q.nodes) > 1 && int64(q.nodes[1].received) <= by) {

		q.steps++
		q.nodes = q.nodes[1:]
	}
	if len(q.nodes) == 0 || int64(q.nodes[0].received) > by {
		return nil
	}
	q.base = q.nodes[0].height - 1
	return q.nodes[0]
}

// maybeFinalize finalizes the block found by findBlockToFinalize for the new
// tip at time now, in Unix seconds, if any.
//
// This function MUST be called with the chain state lock held (for writes).
func (b *BlockChain) maybeFinalize(tip *blockNode, now int64) {
	node := b.findBlockToFinalize(tip, now)
	if node == nil {
		return
	}
	if b.finalizedNode != nil && node.height <= b.finalizedNode.height {
		return
	}
	log.Debugf("Finalized block %v (height %d)", node.hash, node.height)
	b.finalizedNode = node
}

// forksBeforeFinalized returns whether a block whose parent is prevNode would
// fork the chain below the finalized block, checked as BCHN does.  Ancestor
// follows skip pointers, so this takes a logarithmic number of steps however
// long a side branch is.
//
// This function MUST be called with the chain state lock held (for reads).
func (b *BlockChain) forksBeforeFinalized(prevNode *blockNode) bool {
	fin := b.finalizedNode
	return fin != nil && prevNode.Ancestor(fin.height) != fin
}

// lastCommonAncestor returns the last block that a and b both descend from.
func lastCommonAncestor(a, b *blockNode) *blockNode {
	if a.height > b.height {
		a = a.Ancestor(b.height)
	} else if b.height > a.height {
		b = b.Ancestor(a.height)
	}
	for a != b && a != nil && b != nil {
		a = a.parent
		b = b.parent
	}
	return a
}

// onSameFork returns whether one of a and b descends from the other.
func onSameFork(a, b *blockNode) bool {
	if a.height > b.height {
		a = a.Ancestor(b.height)
	} else {
		b = b.Ancestor(a.height)
	}
	return a == b
}

// unfinalizeTo moves the finalized block back to the last block it shares
// with node, so that a block being reconsidered can be reorged to.
//
// This function MUST be called with the chain state lock held (for writes).
func (b *BlockChain) unfinalizeTo(node *blockNode) {
	if b.finalizedNode != nil {
		b.finalizedNode = lastCommonAncestor(node, b.finalizedNode)
	}
}

// FinalizedBlockHash returns the hash of the finalized block, or nil when no
// block is finalized.
//
// This function is safe for concurrent access.
func (b *BlockChain) FinalizedBlockHash() *chainhash.Hash {
	b.chainLock.RLock()
	defer b.chainLock.RUnlock()
	if b.finalizedNode == nil {
		return nil
	}
	hash := b.finalizedNode.hash
	return &hash
}

// FinalizeBlock finalizes the block with the given hash, so that blocks
// forking the chain below it are rejected.  When the block is not in the main
// chain, the main chain is disconnected down to the fork point, its first
// block there is marked invalid and the block's chain is unparked and
// connected up to the block, then on to the best chain built on it.  A block
// that conflicts with the finalized block is refused.
//
// This function is safe for concurrent access.
func (b *BlockChain) FinalizeBlock(hash *chainhash.Hash) error {
	node := b.index.LookupNode(hash)
	if node == nil {
		return fmt.Errorf("block %s is not known", hash)
	}

	b.processLock.Lock()
	defer b.processLock.Unlock()

	switched, err := b.finalizeBlock(node)
	if err != nil || !switched {
		return err
	}

	// The blocks built on it can make a better chain, whose parked blocks
	// are unparked at once, as in Bitcoin Cash Node, since the main chain
	// then has no work past the fork.
	err = b.reorganizeToBestKnown()

	if writeErr := b.index.flushToDB(); writeErr != nil {
		log.Warnf("Error flushing block index changes to disk: %v", writeErr)
	}
	return err
}

// finalizeBlock finalizes the node for FinalizeBlock and returns whether the
// main chain switched to its chain.
//
// This function MUST be called with processLock held.
func (b *BlockChain) finalizeBlock(node *blockNode) (bool, error) {
	hash := &node.hash
	b.chainLock.Lock()
	defer b.chainLock.Unlock()

	if b.index.NodeStatus(node).KnownInvalid() {
		return false, fmt.Errorf("block %s is invalid", hash)
	}
	fin := b.finalizedNode
	if fin != nil && !onSameFork(node, fin) {
		return false, fmt.Errorf("block %s conflicts with the "+
			"finalized block %s", hash, fin.hash)
	}
	if fin != nil && node.height <= fin.height {
		return false, nil
	}

	if b.bestChain.Contains(node) {
		log.Infof("Finalized block %v (height %d)", node.hash, node.height)
		b.finalizedNode = node
		return false, nil
	}

	detachNodes, attachNodes := b.getReorganizeNodes(node)
	if attachNodes.Len() == 0 {
		return false, fmt.Errorf("block %s is invalid", hash)
	}

	// Finalize the block and invalidate the chain being detached before
	// the reorganization, which releases the chain lock while it sends
	// notifications, so that the callbacks see both and headers arriving
	// meanwhile can't extend that chain.
	const invalid = statusValidateFailed | statusInvalidAncestor
	oldStatus := make([]blockStatus, 0, detachNodes.Len())
	for e := detachNodes.Front(); e != nil; e = e.Next() {
		n := e.Value.(*blockNode)
		oldStatus = append(oldStatus, b.index.NodeStatus(n))
		if e == detachNodes.Back() {
			b.index.SetStatusFlags(n, statusValidateFailed)
		} else {
			b.index.SetStatusFlags(n, statusInvalidAncestor)
		}
		b.index.UnsetStatusFlags(n, statusValid)
	}
	b.finalizedNode = node

	// The block's chain is unparked, as in Bitcoin Cash Node, since it
	// becomes the main chain whatever its work.
	unparked := b.unparkNodes(attachNodes)
	if len(unparked) > 0 {
		log.Debugf("Unparked the chain up to block %v to finalize it",
			node.hash)
	}

	if err := b.reorganizeChain(detachNodes, attachNodes); err != nil {
		b.finalizedNode = fin
		for _, n := range unparked {
			if !b.bestChain.Contains(n) {
				b.index.SetStatusFlags(n, statusParked)
			}
		}
		i := 0
		for e := detachNodes.Front(); e != nil; e, i = e.Next(), i+1 {
			n := e.Value.(*blockNode)
			b.index.UnsetStatusFlags(n, invalid&^oldStatus[i])
			if b.bestChain.Contains(n) {
				b.index.SetStatusFlags(n, oldStatus[i]&statusValid)
			}
		}

		b.refreshBestParked()

		// The reorganization can have written the marks.
		if writeErr := b.index.flushToDB(); writeErr != nil {
			log.Warnf("Error flushing block index changes to disk: %v", writeErr)
		}
		return false, err
	}
	b.refreshBestParked()
	if err := b.index.flushToDB(); err != nil {
		log.Warnf("Error flushing block index changes to disk: %v", err)
	}

	log.Infof("Finalized block %v (height %d)", node.hash, node.height)
	return true, nil
}
