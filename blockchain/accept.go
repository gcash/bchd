// Copyright (c) 2013-2017 The btcsuite developers
// Use of this source code is governed by an ISC
// license that can be found in the LICENSE file.

package blockchain

import (
	"fmt"
	"math/big"
	"time"

	"github.com/gcash/bchd/chaincfg/chainhash"
	"github.com/gcash/bchd/database"
	"github.com/gcash/bchutil"
)

// maybeAcceptBlock potentially accepts a block into the block chain and, if
// accepted, returns whether or not it is on the main chain.  It performs
// several validation checks which depend on its position within the block chain
// before adding it.  The block is expected to have already gone through
// ProcessBlock before calling this function with it.
//
// The flags are also passed to checkBlockContext and connectBestChain.  See
// their documentation for how the flags modify their behavior.
//
// This function MUST be called with processLock and the chain state lock held
// (for writes).
func (b *BlockChain) maybeAcceptBlock(block *bchutil.Block, prevHash *chainhash.Hash, prevNode *blockNode, flags BehaviorFlags) (bool, error) {
	// The height of this block is one more than the referenced previous
	// block.
	if prevNode == nil {
		str := fmt.Sprintf("previous block %s is unknown", prevHash)
		return false, ruleError(ErrPreviousBlockUnknown, str)
	} else if b.index.NodeStatus(prevNode).KnownInvalid() {
		str := fmt.Sprintf("previous block %s is known to be invalid", prevHash)
		return false, ruleError(ErrInvalidAncestorBlock, str)
	}

	blockHeight := prevNode.height + 1
	block.SetHeight(blockHeight)

	// Don't store an unrequested block unless it could extend the best
	// chain, so peers can't fill the disk with low-work chains.
	if flags.HasFlag(BFUnrequested) {
		if err := b.checkUnrequestedBlock(block, prevNode); err != nil {
			return false, err
		}
	}

	// The block must pass all of the validation rules which depend on the
	// position of the block within the block chain.
	err := b.checkBlockContext(block, prevNode, flags)
	if err != nil {
		return false, err
	}

	// Insert the block into the database if it's not already there.  Even
	// though it is possible the block will ultimately fail to connect, it
	// has already passed all proof-of-work and validity tests which means
	// it would be prohibitively expensive for an attacker to fill up the
	// disk with a bunch of blocks that fail to connect.  This is necessary
	// since it allows block download to be decoupled from the much more
	// expensive connection logic.  It also has some other nice properties
	// such as making blocks that never become part of the main chain or
	// blocks that fail to connect available for further analysis.
	err = b.db.Update(func(dbTx database.Tx) error {
		return dbStoreBlock(dbTx, block)
	})
	if err != nil {
		b.requestShutdown(err)
		return false, err
	}

	// Create a new block node for the block and add it to the node index. Even
	// if the block ultimately gets connected to the main chain, it starts out
	// on a side chain.  A block whose header is kept gets the kept header's
	// node, which the kept headers built on it have as their parent, and a
	// block being reconsidered keeps its node, which the blocks built on it
	// have as theirs.  A kept header that was parked stays parked.
	newNode := b.index.LookupNode(block.Hash())
	if newNode == nil {
		blockHeader := &block.MsgBlock().Header
		newNode = b.headers.take(block.Hash(), prevNode)
		if newNode == nil {
			newNode = newBlockNode(blockHeader, prevNode,
				b.upgrade2027ActivationTime)
		}
		newNode.status |= statusDataStored
		if newNode.received == 0 {
			newNode.received = uint32(time.Now().Unix())
		}

		// A block whose chain would take more than one block off the
		// main chain is parked, as in Bitcoin Cash Node, so that its
		// chain only replaces the main chain with enough more work.
		if b.parkDeepReorg {
			fork := b.bestChain.FindFork(prevNode)
			if fork.height+1 < b.bestChain.Tip().height {
				newNode.status |= statusParked
				log.Infof("Park block %v as it would cause a deep "+
					"reorg", newNode.hash)
			}
		}

		b.index.AddNode(newNode)
	}
	err = b.index.flushToDB()
	if err != nil {
		b.requestShutdown(err)
		return false, err
	}

	// Connect the passed block to the chain while respecting proper chain
	// selection according to the chain with the most proof of work.  This
	// also handles validation of the transaction scripts.
	isMainChain, err := b.connectBestChain(newNode, block, flags)
	if err != nil {
		return false, err
	}

	// Notify the caller that the new block was accepted into the block
	// chain.  The caller would typically want to react by relaying the
	// inventory to other peers.
	b.chainLock.Unlock()
	b.sendNotification(NTBlockAccepted, block)
	b.chainLock.Lock()

	return isMainChain, nil
}

// maxUnrequestedTicksAhead is how many ticks above the tip an unrequested
// block may be: 288 10-minute blocks, or 2,880 1-minute blocks.
const maxUnrequestedTicksAhead = 288 * legacyBlockInterval

// checkUnrequestedBlock returns an error when a block that was not requested
// has less work than the tip or the minimum chain work, or is too far ahead
// of the tip.
//
// This function MUST be called with the chain state lock held (for reads).
func (b *BlockChain) checkUnrequestedBlock(block *bchutil.Block, prevNode *blockNode) error {
	tip := b.bestChain.Tip()
	ticks := prevNode.ticks + int64(prevNode.nextInterval)
	workSum := new(big.Int).Add(prevNode.workSum,
		CalcWork(block.MsgBlock().Header.Bits))
	minWork := b.chainParams.MinimumChainWork
	switch {
	case workSum.Cmp(tip.workSum) < 0:
		str := fmt.Sprintf("unrequested block %v has less work than "+
			"the tip", block.Hash())
		return ruleError(ErrUnrequestedBlock, str)
	case ticks > tip.ticks+maxUnrequestedTicksAhead:
		str := fmt.Sprintf("unrequested block %v at height %d is %d "+
			"ticks ahead of the tip at height %d", block.Hash(),
			prevNode.height+1, ticks-tip.ticks, tip.height)
		return ruleError(ErrUnrequestedBlock, str)
	case minWork != nil && workSum.Cmp(minWork) < 0:
		str := fmt.Sprintf("unrequested block %v has less than the "+
			"minimum chain work", block.Hash())
		return ruleError(ErrUnrequestedBlock, str)
	}
	return nil
}
