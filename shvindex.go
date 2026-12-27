// Copyright (c) 2026 The bchd developers
// Use of this source code is governed by an ISC
// license that can be found in the LICENSE file.

package main

import (
	"errors"
	"math"
	"sync"
	"time"

	"github.com/gcash/bchd/blockchain"
	"github.com/gcash/bchd/chaincfg/chainhash"
	"github.com/gcash/bchd/shv"
	"github.com/gcash/bchd/wire"
	"github.com/gcash/bchutil"
)

const (
	// shvBuildBatch is the number of block hashes the SHV index reads from
	// the chain at a time while it builds.
	shvBuildBatch = 10000

	// shvNotifyWaitAttempts is how many attempts a request waits, about half
	// a second in all, for the chain's notification of a block it
	// disconnected from the index's tip before it builds the index again.
	// The chain disconnects the block before it notifies, so a request
	// in between finds the index's tip off the main chain, and building
	// from genesis then would hold the index's lock, which the
	// notification waits on, and with it the chain, while it reads every
	// block hash.
	shvNotifyWaitAttempts = 50

	// shvGrowHeadroom is how many blocks past the tip the SHV index makes
	// room for when it builds, about 512 KB, so that the blocks connected
	// after a build append without copying the MMR, about 30 MB on mainnet.
	shvGrowHeadroom = 1 << 14

	// shvMaxAttempts bounds the attempts a request makes to answer while
	// the chain changes, about a second in all, after which it fails.
	shvMaxAttempts = 100
)

var (
	// errSHVNotInStep is returned while the SHV index is not in step with
	// the main chain: before it first builds, after a build failed, and
	// while the chain is changing blocks the index covers.
	errSHVNotInStep = errors.New("the SHV index is not in step with the " +
		"main chain")

	// errSHVCommitment is returned for a commitment height above the
	// index's tip.
	errSHVCommitment = errors.New("commitment height is above the SHV " +
		"index's tip")

	// errSHVBlockNotFound is returned for a block height the main chain
	// has no block at.
	errSHVBlockNotFound = errors.New("block not found")

	// errSHVChainChanged is returned when the main chain changed while
	// syncLocked was reading it, so a caller may retry.
	errSHVChainChanged = errors.New("the main chain changed while it was read")
)

// shvChain is the part of the block chain the SHV index uses, which
// *blockchain.BlockChain implements.
type shvChain interface {
	BestSnapshot() *blockchain.BestState
	DisconnectCount() uint64
	MainChainHasBlock(hash *chainhash.Hash) bool
	HeightRange(startHeight, endHeight int32) ([]chainhash.Hash, error)
	BlockHashByHeight(height int32) (*chainhash.Hash, error)
	BlockHeightByHash(hash *chainhash.Hash) (int32, error)
	HeaderByHeight(height int32) (wire.BlockHeader, error)
	Subscribe(callback blockchain.NotificationCallback)
}

// shvIndex keeps a Merkle Mountain Range over the hashes of the main chain's
// blocks, from which it proves that a block's header is in the main chain to
// SHV clients (CHIP-2026-02, Simplified Header Verification).
//
// It is built from the block index at startup, and kept in step with the main
// chain as the chain's notifications connect and disconnect blocks.  Only the
// MMR's internal nodes are kept, about 32 bytes per block; the block hashes
// are read from the chain when a proof needs them.
//
// The chain notifies of a change after making it, so while the index handles
// a notification the chain may be a block ahead of it.  A block hash read
// from the chain is then the index's leaf as long as the index's tip is still
// in the main chain, which each proof checks once it has read the hashes.  A
// connected block whose parent is not the index's tip, or a disconnected block
// that is not its tip, as after the headers fast sync adds without
// notifications, brings the index in step with the chain again: it appends
// the blocks past its tip if its tip is still in the main chain, and otherwise
// builds again from genesis.
type shvIndex struct {
	chain shvChain

	// mtx guards the fields below.  Proofs hold it for reads, and the
	// chain's notifications for writes.
	mtx sync.RWMutex

	// mmr is the MMR over the hashes of the main chain's blocks from
	// genesis up to tip, whose height is its leaf count less one.
	mmr shv.MMR
	tip chainhash.Hash

	// inStep is set when the MMR covers the main chain up to tip.  It is
	// cleared while a build fails, until the next notification builds it
	// again.
	inStep bool
}

// newSHVIndex returns an SHV index built over the main chain of the passed
// chain.  The caller subscribes it to the chain's notifications.
func newSHVIndex(chain shvChain) (*shvIndex, error) {
	x := &shvIndex{chain: chain}
	x.mtx.Lock()
	defer x.mtx.Unlock()
	if err := x.syncLocked(); err != nil {
		return nil, err
	}
	return x, nil
}

// syncLocked brings the index in step with the main chain.  When the index's
// tip is still in the main chain, it appends the blocks past it, and
// otherwise it builds the MMR again from genesis.  The chain can change while
// the hashes are read, so it fails when a block was disconnected meanwhile,
// and the index then stays out of step until it next succeeds.
//
// This function MUST be called with the index lock held (for writes).
func (x *shvIndex) syncLocked() error {
	x.inStep = false
	disconnects := x.chain.DisconnectCount()
	if x.mmr.LeafCount() == 0 || !x.chain.MainChainHasBlock(&x.tip) {
		_ = x.mmr.Truncate(0)
	}
	x.mmr.Grow(uint64(max(x.chain.BestSnapshot().Height, 0)) + 1 +
		shvGrowHeadroom)

	// The hashes are read in batches until the chain runs out.
	for {
		start := x.mmr.LeafCount()
		end := min(start+shvBuildBatch, math.MaxInt32)
		hashes, err := x.chain.HeightRange(int32(start), int32(end))
		if err != nil {
			_ = x.mmr.Truncate(0)
			return err
		}
		for i := range hashes {
			x.mmr.Append(&hashes[i], &x.tip)
			x.tip = hashes[i]
		}
		if uint64(len(hashes)) < end-start {
			break
		}
	}

	// A block disconnected while the hashes were read may have left
	// hashes of different chains in the MMR.
	if x.mmr.LeafCount() == 0 || x.chain.DisconnectCount() != disconnects ||
		!x.chain.MainChainHasBlock(&x.tip) {

		_ = x.mmr.Truncate(0)
		return errSHVChainChanged
	}
	x.inStep = true
	return nil
}

// handleBlockchainNotification keeps the index in step with the main chain as
// blocks are connected and disconnected.
func (x *shvIndex) handleBlockchainNotification(notification *blockchain.Notification) {
	switch notification.Type {
	case blockchain.NTBlockConnected, blockchain.NTBlockDisconnected:
	default:
		return
	}
	block, ok := notification.Data.(*bchutil.Block)
	if !ok {
		indxLog.Warnf("Chain notification %v is not for a block",
			notification.Type)
		return
	}

	x.mtx.Lock()
	defer x.mtx.Unlock()

	if x.inStep {
		header := &block.MsgBlock().Header
		switch {
		case notification.Type == blockchain.NTBlockConnected &&
			header.PrevBlock == x.tip:

			x.mmr.Append(block.Hash(), &x.tip)
			x.tip = *block.Hash()
			return

		case notification.Type == blockchain.NTBlockDisconnected &&
			*block.Hash() == x.tip && x.mmr.LeafCount() > 1:

			_ = x.mmr.Truncate(x.mmr.LeafCount() - 1)
			x.tip = header.PrevBlock
			return
		}
		indxLog.Debugf("SHV index at %v (height %d) is out of step with "+
			"the chain at block %v: catching up", x.tip,
			x.mmr.LeafCount()-1, block.Hash())
	}

	if err := x.syncLocked(); err != nil {
		indxLog.Warnf("Unable to bring the SHV index in step with the "+
			"main chain, trying again at the next block: %v", err)
		return
	}
	indxLog.Debugf("SHV index in step with the main chain at %v "+
		"(height %d)", x.tip, x.mmr.LeafCount()-1)
}

// leafFuncLocked returns a function that reads the leaves of the index's MMR,
// the hashes of the main chain's blocks, with the index's tip and, at height,
// the passed leaf.  The caller must check that the chain is still in step
// with the index once it has read them.
//
// This function MUST be called with the index lock held (for reads).
func (x *shvIndex) leafFuncLocked(height uint64, leaf *chainhash.Hash) shv.LeafFunc {
	tipHeight := x.mmr.LeafCount() - 1
	return func(index uint64) (chainhash.Hash, error) {
		switch {
		case index == height:
			return *leaf, nil
		case index == tipHeight:
			return x.tip, nil
		case index > tipHeight:
			return chainhash.Hash{}, errSHVCommitment
		}
		hash, err := x.chain.BlockHashByHeight(int32(index))
		if err != nil {
			return chainhash.Hash{}, err
		}
		return *hash, nil
	}
}

// checkInStepLocked returns errSHVNotInStep unless the index's tip, and the
// passed block, are in the main chain, so that the hashes read from the chain
// are the index's leaves.
//
// This function MUST be called with the index lock held (for reads).
func (x *shvIndex) checkInStepLocked(hash *chainhash.Hash) error {
	if !x.inStep || !x.chain.MainChainHasBlock(&x.tip) ||
		!x.chain.MainChainHasBlock(hash) {

		return errSHVNotInStep
	}
	return nil
}

// tipHeight returns the height of the last block the index covers, and false
// when the index is not in step with the main chain.
func (x *shvIndex) tipHeight() (int32, bool) {
	x.mtx.RLock()
	defer x.mtx.RUnlock()
	return int32(x.mmr.LeafCount()) - 1, x.inStep
}

// proof returns the header of the main chain's block at blockHeight and the
// proof that its hash is the leaf at that height of the commitment at
// commitmentHeight: to the root of the commitment when toRoot is set, and
// otherwise to the peak of the block's mountain, with the root or peak it
// leads to.
//
// It returns errSHVNotInStep while the index is not in step with the main
// chain, errSHVCommitment if commitmentHeight is above the index's tip, and
// shv.ErrLeafIndex if blockHeight exceeds commitmentHeight.
func (x *shvIndex) proof(toRoot bool, blockHeight, commitmentHeight uint64) (*wire.BlockHeader, []chainhash.Hash, chainhash.Hash, error) {
	x.mtx.RLock()
	if !x.inStep {
		x.mtx.RUnlock()
		return nil, nil, chainhash.Hash{}, errSHVNotInStep
	}
	leafCount := x.mmr.LeafCount()
	x.mtx.RUnlock()

	if commitmentHeight >= leafCount {
		return nil, nil, chainhash.Hash{}, errSHVCommitment
	}
	if blockHeight > commitmentHeight {
		return nil, nil, chainhash.Hash{}, shv.ErrLeafIndex
	}
	header, err := x.chain.HeaderByHeight(int32(blockHeight))
	if err != nil {
		return nil, nil, chainhash.Hash{}, errSHVBlockNotFound
	}
	leaf := header.BlockHash()

	x.mtx.RLock()
	defer x.mtx.RUnlock()

	if !x.inStep {
		return nil, nil, chainhash.Hash{}, errSHVNotInStep
	}
	if commitmentHeight >= x.mmr.LeafCount() {
		return nil, nil, chainhash.Hash{}, errSHVCommitment
	}

	leafAt := x.leafFuncLocked(blockHeight, &leaf)
	targetCount := commitmentHeight + 1
	var branch []chainhash.Hash
	var target chainhash.Hash
	if toRoot {
		branch, target, err = x.mmr.ProofToRoot(blockHeight, targetCount,
			leafAt)
	} else {
		branch, target, err = x.mmr.ProofToPeak(blockHeight, targetCount,
			leafAt)
	}
	if err != nil {
		return nil, nil, chainhash.Hash{}, err
	}
	if err := x.checkInStepLocked(&leaf); err != nil {
		return nil, nil, chainhash.Hash{}, err
	}
	return &header, branch, target, nil
}

// blockRoot returns the root of the commitment at the height of the main
// chain's block with the passed hash, at the passed height, and false when
// the index does not cover the block or is not in step with the main chain.
func (x *shvIndex) blockRoot(hash *chainhash.Hash, height int32) (chainhash.Hash, bool) {
	x.mtx.RLock()
	defer x.mtx.RUnlock()

	if !x.inStep || height < 0 || uint64(height) >= x.mmr.LeafCount() {
		return chainhash.Hash{}, false
	}
	if mainHash, err := x.chain.BlockHashByHeight(height); err != nil ||
		*mainHash != *hash {

		return chainhash.Hash{}, false
	}
	root, err := x.mmr.Root(uint64(height)+1, x.leafFuncLocked(
		uint64(height), hash))
	if err != nil || x.checkInStepLocked(hash) != nil {
		return chainhash.Hash{}, false
	}
	return root, true
}

// responsesLocked generates the shv entries for reqs against the index's
// current active-chain snapshot.  It returns retry=true if the main chain
// moved away from the index's tip while the batch was read.
//
// This function MUST be called with the index lock held (for reads).
func (x *shvIndex) responsesLocked(reqs []wire.SHVRequest) ([]wire.SHVResponse, bool, bool) {
	if !x.inStep || x.mmr.LeafCount() == 0 {
		return nil, false, false
	}
	disconnects := x.chain.DisconnectCount()
	tipHeight := x.mmr.LeafCount() - 1
	tipHash := x.tip
	if !x.chain.MainChainHasBlock(&tipHash) {
		return nil, false, true
	}

	hashes := make(map[uint64]chainhash.Hash, 8)
	hashes[tipHeight] = tipHash
	leafAt := func(index uint64) (chainhash.Hash, error) {
		if h, ok := hashes[index]; ok {
			return h, nil
		}
		if index > tipHeight {
			return chainhash.Hash{}, errSHVCommitment
		}
		h, err := x.chain.BlockHashByHeight(int32(index))
		if err != nil {
			return chainhash.Hash{}, err
		}
		hashes[index] = *h
		return *h, nil
	}

	out := make([]wire.SHVResponse, len(reqs))
	for i := range reqs {
		req := &reqs[i]
		resp := wire.SHVResponse{
			Type:             req.Type,
			CommitmentHeight: req.CommitmentHeight,
		}
		if !req.IsValid() {
			resp.Status = wire.SHVStatusReservedType
			out[i] = resp
			continue
		}
		if req.CommitmentHeight > tipHeight {
			resp.Status = wire.SHVStatusCommitmentAboveTip
			out[i] = resp
			continue
		}

		commitmentHash, err := leafAt(req.CommitmentHeight)
		if err != nil {
			return nil, false, true
		}
		if !req.ByHash() && req.BlockHeight() > req.CommitmentHeight {
			resp.Status = wire.SHVStatusAboveCommitment
			resp.BlockHeight = req.BlockHeight()
			resp.CommitmentHash = commitmentHash
			out[i] = resp
			continue
		}

		var blockHeight uint64
		if req.ByHash() {
			h, err := x.chain.BlockHeightByHash(&req.BlockHeightOrHash)
			if err != nil || h < 0 {
				resp.Status = wire.SHVStatusNotFound
				resp.CommitmentHash = commitmentHash
				out[i] = resp
				continue
			}
			blockHeight = uint64(h)
			if blockHeight > req.CommitmentHeight {
				resp.Status = wire.SHVStatusAboveCommitment
				resp.BlockHeight = blockHeight
				resp.CommitmentHash = commitmentHash
				out[i] = resp
				continue
			}
		} else {
			blockHeight = req.BlockHeight()
		}

		header, err := x.chain.HeaderByHeight(int32(blockHeight))
		if err != nil {
			return nil, false, true
		}
		leaf := header.BlockHash()
		if req.ByHash() && leaf != req.BlockHeightOrHash {
			return nil, false, true
		}
		if prev, exists := hashes[blockHeight]; exists && prev != leaf {
			return nil, false, true
		}
		hashes[blockHeight] = leaf
		if blockHeight == req.CommitmentHeight && commitmentHash != leaf {
			return nil, false, true
		}

		leafCount := req.CommitmentHeight + 1
		var branch []chainhash.Hash
		var target chainhash.Hash
		if req.ProofToRoot() {
			branch, target, err = x.mmr.ProofToRoot(blockHeight,
				leafCount, leafAt)
		} else {
			branch, target, err = x.mmr.ProofToPeak(blockHeight,
				leafCount, leafAt)
		}
		if err != nil {
			return nil, false, true
		}
		if branch == nil {
			branch = []chainhash.Hash{}
		}

		resp.Status = wire.SHVStatusFound
		resp.BlockHeight = blockHeight
		resp.CommitmentHash = commitmentHash
		resp.Header = header
		resp.Proof = branch
		resp.Target = target
		out[i] = resp
	}

	if !x.inStep || x.chain.DisconnectCount() != disconnects ||
		!x.chain.MainChainHasBlock(&tipHash) {

		return nil, false, true
	}
	return out, true, false
}

// responses returns the shv entries for a batch of getshv requests against a
// single consistent snapshot of the main chain, following the status
// precedence of CHIP-2026-02.  When the index is out of step with the main
// chain, it brings the index into step under its write lock before answering.
// An index in step whose tip the chain has just disconnected is left to the
// chain's notification for a while, rather than built again from genesis.  It
// returns false if syncing fails with a persistent chain error, or if the
// chain keeps changing for shvMaxAttempts attempts.
func (x *shvIndex) responses(reqs []wire.SHVRequest) ([]wire.SHVResponse, bool) {
	x.mtx.RLock()
	out, ok, _ := x.responsesLocked(reqs)
	x.mtx.RUnlock()
	if ok {
		return out, true
	}

	for attempt := 0; attempt < shvMaxAttempts; attempt++ {
		delay := min(time.Duration(attempt+1)*time.Millisecond,
			10*time.Millisecond)
		x.mtx.Lock()
		outOfStep := !x.inStep || x.mmr.LeafCount() == 0
		tipGone := !outOfStep && !x.chain.MainChainHasBlock(&x.tip)
		if tipGone && attempt < shvNotifyWaitAttempts {
			x.mtx.Unlock()
			time.Sleep(delay)
			continue
		}
		if outOfStep || tipGone {
			if err := x.syncLocked(); err != nil {
				x.mtx.Unlock()
				if errors.Is(err, errSHVChainChanged) {
					time.Sleep(delay)
					continue
				}
				return nil, false
			}
		}
		out, ok, retry := x.responsesLocked(reqs)
		x.mtx.Unlock()
		if ok {
			return out, true
		}
		if !retry {
			return nil, false
		}
		time.Sleep(delay)
	}
	return nil, false
}

// response returns the shv entry for one getshv request.
func (x *shvIndex) response(req *wire.SHVRequest) (wire.SHVResponse, bool) {
	out, ok := x.responses([]wire.SHVRequest{*req})
	if !ok {
		return wire.SHVResponse{}, false
	}
	return out[0], true
}

// disableSHVService clears SFNodeSHV from the server's advertised services,
// every local address already registered with the address manager, and addrMe.
func (s *server) disableSHVService() {
	s.services &^= wire.SFNodeSHV
	if s.addrManager != nil {
		s.addrManager.SetLocalServices(s.services)
	}
	if addrMe != nil {
		naCopy := *addrMe
		naCopy.Services &^= wire.SFNodeSHV
		addrMe = &naCopy
	}
}

// initSHVIndex builds the SHV index over the main chain, unless --noshv is
// set, and keeps it in step with the chain's notifications.  When the index
// can't be built, SHV is disabled and the node runs without it.  Without the
// index, the server does not advertise SFNodeSHV.
func (s *server) initSHVIndex(chain shvChain) {
	if cfg.NoSHV {
		s.disableSHVService()
		return
	}

	start := time.Now()
	index, err := newSHVIndex(chain)
	if err != nil {
		indxLog.Errorf("Unable to build the SHV index, so SHV is "+
			"disabled: %v", err)
		s.disableSHVService()
		return
	}
	chain.Subscribe(index.handleBlockchainNotification)
	s.shvIndex = index

	height, _ := index.tipHeight()
	indxLog.Infof("SHV index is enabled, built over %d blocks in %v",
		int64(height)+1, time.Since(start).Round(time.Millisecond))
}
