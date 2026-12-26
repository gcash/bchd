// Copyright (c) 2013-2017 The btcsuite developers
// Use of this source code is governed by an ISC
// license that can be found in the LICENSE file.

package blockchain

import (
	"errors"
	"fmt"

	"github.com/gcash/bchd/chaincfg/chainhash"
	"github.com/gcash/bchd/database"
	"github.com/gcash/bchutil"
)

// BehaviorFlags is a bitmask defining tweaks to the normal behavior when
// performing chain processing and consensus rules checks.
type BehaviorFlags uint32

const (
	// BFFastAdd may be set to indicate that several checks can be avoided
	// for the block since it is already known to fit into the chain due to
	// already proving it correct links into the chain up to a known
	// checkpoint.  This is primarily used for headers-first mode.
	BFFastAdd BehaviorFlags = 1 << iota

	// BFNoPoWCheck may be set to indicate the proof of work check which
	// ensures a block hashes to a value less than the required target will
	// not be performed.
	BFNoPoWCheck

	// BFMagneticAnomaly signals that the magnetic anomaly hardfork is
	// active and the block should be validated according the new rule
	// set.
	BFMagneticAnomaly

	// BFUpgrade9 signals that the upgrade9 hardfork is
	// active and the block should be validated according the new rule
	// set.
	BFUpgrade9

	// BFNoDupBlockCheck signals if the block should skip existence
	// checks.
	BFNoDupBlockCheck

	// BFUnrequested signals that the block was not requested from the
	// peer, so it is only stored when it could extend the best chain.
	BFUnrequested

	// BFNone is a convenience value to specifically indicate no flags.
	BFNone BehaviorFlags = 0
)

// HasFlag returns whether the BehaviorFlags has the passed flag set.
func (behaviorFlags BehaviorFlags) HasFlag(flag BehaviorFlags) bool {
	return behaviorFlags&flag == flag
}

// blockExists determines whether a block with the given hash exists either in
// the main chain or any side chains.
//
// This function is safe for concurrent access.
func (b *BlockChain) blockExists(hash *chainhash.Hash) (bool, error) {
	// Check block index first (could be main chain or side chain blocks).
	if b.index.HaveBlock(hash) {
		return true, nil
	}

	// Check in the database.
	var exists bool
	err := b.db.View(func(dbTx database.Tx) error {
		var err error
		exists, err = dbTx.HasBlock(hash)
		if err != nil || !exists {
			return err
		}

		// Ignore side chain blocks in the database.  This is necessary
		// because there is not currently any record of the associated
		// block index data such as its block height, so it's not yet
		// possible to efficiently load the block and do anything useful
		// with it.
		//
		// Ultimately the entire block index should be serialized
		// instead of only the current main chain so it can be consulted
		// directly.
		_, err = dbFetchHeightByHash(dbTx, hash)
		if isNotInMainChainErr(err) {
			exists = false
			return nil
		}
		return err
	})
	return exists, err
}

// heightFlags returns flags with the upgrade flags added for the rules that
// apply to a block at the given height.
func (b *BlockChain) heightFlags(height int32, flags BehaviorFlags) BehaviorFlags {
	if height > b.chainParams.MagneticAnonomalyForkHeight {
		flags |= BFMagneticAnomaly
	}
	if height > b.chainParams.Upgrade9ForkHeight {
		flags |= BFUpgrade9
	}
	return flags
}

// processOrphans determines if there are any orphans which depend on the passed
// block hash (they are no longer orphans if true) and potentially accepts them.
// It repeats the process for the newly accepted blocks (to detect further
// orphans which may no longer be orphans) until there are no more.
//
// The flags do not modify the behavior of this function directly, however they
// are needed to pass along to maybeAcceptBlock.  BFFastAdd only applies to the
// block it was passed with, so it is not passed on to the orphans.
//
// This function MUST be called with processLock and the chain state lock held
// (for writes).
func (b *BlockChain) processOrphans(hash *chainhash.Hash, flags BehaviorFlags) error {
	// parentErr is the error that showed the passed block or one of its
	// ancestors to be invalid while connecting an orphan.
	var parentErr error

	// Start with processing at least the passed hash.
	var processHashes []*chainhash.Hash
	processHashes = append(processHashes, hash)
	for len(processHashes) > 0 {
		processHash := processHashes[len(processHashes)-1]
		processHashes = processHashes[:len(processHashes)-1]

		// Look up all orphans that are parented by the block we just
		// accepted.  This will typically only be one, but it could
		// be multiple if multiple blocks are mined and broadcast
		// around the same time.  The one with the most proof of work
		// will eventually win out.  An indexing for loop is
		// intentionally used over a range here as range does not
		// reevaluate the slice on each iteration nor does it adjust the
		// index for the modified slice.
		for i := 0; i < len(b.prevOrphans[*processHash]); i++ {
			orphan := b.prevOrphans[*processHash][i]
			if orphan == nil {
				log.Warnf("Found a nil entry at index %d in the "+
					"orphan dependency list for block %v", i,
					processHash)
				continue
			}

			// Remove the orphan from the orphan pool.
			orphanHash := orphan.block.Hash()
			b.removeOrphanBlock(orphan)
			i--

			// Potentially accept the block into the block chain.
			prevHash := &orphan.block.MsgBlock().Header.PrevBlock
			prevNode := b.index.LookupNode(prevHash)

			if prevNode != nil {
				orphan.block.SetHeight(prevNode.height + 1)
			}

			// The orphan was sanity checked before its height was
			// known, so check it again with the rules for its height.
			// BFUnrequested only describes the block it was passed
			// with and is never inherited.
			orphanFlags := b.heightFlags(orphan.block.Height(),
				flags&^(BFFastAdd|BFMagneticAnomaly|BFUpgrade9|
					BFUnrequested))
			if orphan.unrequested {
				orphanFlags |= BFUnrequested
			}
			err := checkBlockSanity(orphan.block, b.chainParams.PowLimit,
				nil, orphanFlags)
			if err == nil {
				_, err = b.maybeAcceptBlock(orphan.block, prevHash,
					prevNode, orphanFlags)
			}

			// An orphan's own failure doesn't fail its parent, which
			// has already been accepted, nor its siblings, as when the
			// blocks arrive in order.  One rejected before it is
			// stored is dropped.  One stored but failing to connect
			// still has its own orphans processed, so they are handled
			// as they would be in order.  Connecting a stored orphan
			// can also show the parent or an ancestor to be invalid,
			// and that error is returned once the orphans are done.
			var rerr RuleError
			if errors.As(err, &rerr) {
				if rerr.ErrorCode == ErrUnrequestedBlock {
					log.Debugf("Dropped orphan block %v: %v",
						orphanHash, err)
				} else {
					log.Infof("Rejected orphan block %v: %v",
						orphanHash, err)
				}
				if parentErr == nil && b.knownInvalid(hash) {
					parentErr = err
				}
				if b.index.LookupNode(orphanHash) == nil {
					continue
				}
			} else if err != nil {
				return err
			}

			// Add this block to the list of blocks to process so
			// any orphan blocks that depend on this block are
			// handled too.
			processHashes = append(processHashes, orphanHash)
		}
	}
	return parentErr
}

// knownInvalid returns whether the block with the given hash is in the block
// index and known to be invalid.
func (b *BlockChain) knownInvalid(hash *chainhash.Hash) bool {
	node := b.index.LookupNode(hash)
	return node != nil && b.index.NodeStatus(node).KnownInvalid()
}

// ProcessBlock is the main workhorse for handling insertion of new blocks into
// the block chain.  It includes functionality such as rejecting duplicate
// blocks, ensuring blocks follow all rules, orphan handling, and insertion into
// the block chain along with best chain selection and reorganization.
//
// When no errors occurred during processing, the first return value indicates
// whether or not the block is on the main chain and the second indicates
// whether or not the block is an orphan.
//
// When processing the block fails with a database error, as when stored data
// is corrupt or can't be read, the process is requested to shut down, as
// blocks can't be connected without the data.
//
// This function is safe for concurrent access.
func (b *BlockChain) ProcessBlock(block *bchutil.Block, flags BehaviorFlags) (bool, bool, error) {
	b.processLock.Lock()
	defer b.processLock.Unlock()

	return b.lockAndProcessBlock(block, flags)
}

// lockAndProcessBlock takes the chain lock and processes the block as
// described for ProcessBlock, asking the node to shut down on a database
// error.  When a chain the block switched to is found invalid, the best chain
// is then searched for again, as in Bitcoin Cash Node.
//
// This function MUST be called with processLock held.
func (b *BlockChain) lockAndProcessBlock(block *bchutil.Block, flags BehaviorFlags) (bool, bool, error) {
	b.chooseChainAgain = false
	isMainChain, isOrphan, err := func() (bool, bool, error) {
		b.chainLock.Lock()
		defer b.chainLock.Unlock()
		return b.processBlock(block, flags)
	}()

	if b.chooseChainAgain && !isDbErr(err) {
		chooseErr := b.reorganizeToBestKnown()
		if writeErr := b.index.flushToDB(); writeErr != nil {
			log.Warnf("Error flushing block index changes to disk: %v",
				writeErr)
		}
		if chooseErr != nil {
			log.Errorf("Failed to switch to the best chain: %v",
				chooseErr)
		}
		if isDbErr(chooseErr) {
			err = chooseErr
		}
	}
	if isDbErr(err) {
		b.requestDatabaseErrorShutdown(err)
	}
	return isMainChain, isOrphan, err
}

// processBlock processes the block as described for ProcessBlock.
//
// This function MUST be called with processLock and the chain state lock held
// (for writes).
func (b *BlockChain) processBlock(block *bchutil.Block, flags BehaviorFlags) (bool, bool, error) {
	blockHash := block.Hash()
	log.Tracef("Processing block %v", blockHash)

	if !flags.HasFlag(BFNoDupBlockCheck) {
		// The block must not already exist in the main chain or side chains.
		exists, err := b.blockExists(blockHash)
		if err != nil {
			return false, false, err
		}
		if exists {
			str := fmt.Sprintf("already have block %v", blockHash)
			return false, false, ruleError(ErrDuplicateBlock, str)
		}

		// The block must not already exist as an orphan.
		if _, exists := b.orphans[*blockHash]; exists {
			str := fmt.Sprintf("already have block (orphan) %v", blockHash)
			return false, false, ruleError(ErrDuplicateBlock, str)
		}
	}

	// A block whose kept header was marked invalid is refused, as its
	// header is.
	if node := b.headers.lookup(blockHash); node != nil &&
		node.status.KnownInvalid() {

		str := fmt.Sprintf("block %v is known to be invalid", blockHash)
		return false, false, ruleError(ErrDuplicateBlock, str)
	}

	prevHash := &block.MsgBlock().Header.PrevBlock
	prevNode := b.index.LookupNode(prevHash)

	if prevNode != nil {
		block.SetHeight(prevNode.height + 1)
	}

	flags = b.heightFlags(block.Height(), flags)

	// Perform preliminary sanity checks on the block and its transactions.
	// Future-time validation is deferred to checkBlockHeaderContext (or to
	// the orphan path below) so invalid blocks stamped far in the future
	// are rejected for their actual rule error rather than ErrTimeTooNew.
	err := checkBlockSanity(block, b.chainParams.PowLimit, nil, flags)
	if err != nil {
		return false, false, err
	}

	// Handle orphan blocks.
	prevHashExists, err := b.blockExists(prevHash)
	if err != nil {
		return false, false, err
	}
	if !prevHashExists {
		// Reject orphans stamped beyond the legacy 2-hour future limit
		// after body sanity checks so they cannot fill the orphan pool
		// without masking invalid-block errors.
		if err := checkBlockHeaderSanity(&block.MsgBlock().Header,
			b.chainParams.PowLimit, b.timeSource, flags); err != nil {
			return false, false, err
		}
		if err := b.addOrphanBlock(block, flags); err != nil {
			return false, false, err
		}
		log.Infof("Added orphan block %v with parent %v", blockHash, prevHash)

		return false, true, nil
	}

	// The block has passed all context independent checks and appears sane
	// enough to potentially accept it into the block chain.
	isMainChain, err := b.maybeAcceptBlock(block, prevHash, prevNode, flags)
	if err != nil {
		return false, false, err
	}

	// Accept any orphan blocks that depend on this block (they are
	// no longer orphans) and repeat for those accepted blocks until
	// there are no more.
	err = b.processOrphans(blockHash, flags)
	if err != nil {
		return false, false, err
	}

	log.Debugf("Accepted block %v", blockHash)

	return isMainChain, false, nil
}
