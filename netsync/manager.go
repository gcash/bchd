// Copyright (c) 2013-2017 The btcsuite developers
// Use of this source code is governed by an ISC
// license that can be found in the LICENSE file.

package netsync

import (
	"container/list"
	"errors"
	"math/rand"
	"net"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gcash/bchd/blockchain"
	"github.com/gcash/bchd/chaincfg"
	"github.com/gcash/bchd/chaincfg/chainhash"
	"github.com/gcash/bchd/mempool"
	peerpkg "github.com/gcash/bchd/peer"
	"github.com/gcash/bchd/wire"
	"github.com/gcash/bchutil"
)

const (
	// minInFlightBlocks is the minimum number of blocks that should be
	// in the request queue for headers-first mode before requesting
	// more.
	minInFlightBlocks = 10

	// minSyncPeerMedianHeights is the minimum number of valid sync
	// peer candidates to trust for updating the sync peer due
	// to it being behind.
	minSyncPeerMedianHeights = 5

	// maxNetworkViolations is the max number of network violations a
	// sync peer can have before a new sync peer is found.
	maxNetworkViolations = 3

	// maxRejectedTxns is the maximum number of rejected transactions
	// hashes to store in memory.
	maxRejectedTxns = 1000

	// maxRequestedBlocks is the maximum number of requested block
	// hashes to store in memory.
	maxRequestedBlocks = wire.MaxInvPerMsg

	// maxDSProofRequestsPerInv is the maximum number of double spend
	// proofs requested for a single inv message.
	maxDSProofRequestsPerInv = 5000

	// maxBlocksToAnnounce is the number of headers below which a message
	// whose headers don't connect is taken as an announcement, BCHN's
	// MAX_BLOCKS_TO_ANNOUNCE (validation.h:161).
	maxBlocksToAnnounce = 8

	// maxUnconnectingHeaders is the number of such announcements in a row
	// that costs a peer 20, BCHN's MAX_UNCONNECTING_HEADERS
	// (validation.h:164).
	maxUnconnectingHeaders = 10

	// maxBlocksInTransitPerPeer is the number of blocks of a chain of
	// headers requested from a peer at a time, BCHN's
	// MAX_BLOCKS_IN_TRANSIT_PER_PEER (validation.h:100).
	maxBlocksInTransitPerPeer = 16

	// maxLastBlockTime is the longest time in seconds that we will
	// stay with a sync peer while below the current blockchain height.
	// Set to 3 minutes.
	maxLastBlockTime = 60 * 3 * time.Second

	// syncPeerTickerInterval is how often we check the current
	// syncPeer. Set to 30 seconds.
	syncPeerTickerInterval = 30 * time.Second
)

// zeroHash is the zero value hash (all zeros).  It is defined as a convenience.
var zeroHash chainhash.Hash

// errStopped is the error ProcessBlock returns once the sync manager has
// stopped, as its block handler then processes no more blocks.
var errStopped = errors.New("sync manager stopped")

// newPeerMsg signifies a newly connected peer to the block handler.
type newPeerMsg struct {
	peer  *peerpkg.Peer
	reply chan struct{}
}

// blockMsg packages a bitcoin block message and the peer it came from together
// so the block handler has access to that information.
type blockMsg struct {
	block *bchutil.Block
	peer  *peerpkg.Peer
	reply chan struct{}

	// compact tells that the block was rebuilt from a compact block.
	compact bool
}

// blockErrorMsg packages a peer and a block hash to signal an error processing
// the block so we can remove it from the queues.
type blockErrorMsg struct {
	hash *chainhash.Hash
	peer *peerpkg.Peer
}

// notFoundMsg packages a notfound message and the peer it came from.
type notFoundMsg struct {
	notFound *wire.MsgNotFound
	peer     *peerpkg.Peer
}

// invMsg packages a bitcoin inv message and the peer it came from together
// so the block handler has access to that information.
type invMsg struct {
	inv  *wire.MsgInv
	peer *peerpkg.Peer
}

// headersMsg packages a bitcoin headers message and the peer it came from
// together so the block handler has access to that information.  cmpct tells
// that the header is that of a compact block the peer sent.
type headersMsg struct {
	headers *wire.MsgHeaders
	peer    *peerpkg.Peer
	cmpct   bool
}

// donePeerMsg signifies a newly disconnected peer to the block handler.
type donePeerMsg struct {
	peer  *peerpkg.Peer
	reply chan struct{}
}

// txMsg packages a bitcoin tx message and the peer it came from together
// so the block handler has access to that information.
type txMsg struct {
	tx    *bchutil.Tx
	peer  *peerpkg.Peer
	reply chan struct{}
}

// getSyncPeerMsg is a message type to be sent across the message channel for
// retrieving the current sync peer.
type getSyncPeerMsg struct {
	reply chan int32
}

// getSyncHeightMsg is a message type to be sent across the message channel
// for retrieving the height of the latest block known of the sync peer.
type getSyncHeightMsg struct {
	reply chan uint64
}

// processBlockResponse is a response sent to the reply channel of a
// processBlockMsg.
type processBlockResponse struct {
	isOrphan bool
	err      error
}

// processBlockMsg is a message type to be sent across the message channel
// for requested a block is processed.  Note this call differs from blockMsg
// above in that blockMsg is intended for blocks that came from peers and have
// extra handling whereas this message essentially is just a concurrent safe
// way to call ProcessBlock on the internal block chain instance.
type processBlockMsg struct {
	block *bchutil.Block
	flags blockchain.BehaviorFlags
	reply chan processBlockResponse
}

// isCurrentMsg is a message type to be sent across the message channel for
// requesting whether or not the sync manager believes it is synced with the
// currently connected peers.
type isCurrentMsg struct {
	reply chan bool
}

// pauseMsg is a message type to be sent across the message channel for
// pausing the sync manager.  This effectively provides the caller with
// exclusive access over the manager until a receive is performed on the
// unpause channel.
type pauseMsg struct {
	paused  chan<- struct{}
	unpause <-chan struct{}
}

// headerNode is used as a node in a list of headers that are linked together
// between checkpoints.
type headerNode struct {
	height int32
	hash   *chainhash.Hash
	header *wire.BlockHeader
}

// peerSyncState stores additional information that the SyncManager tracks
// about a peer.  The peer may send the blocks in requestedBlocks, but only
// those in blocksInFlight are still waited for from it, since the others
// arrived from other peers, validBlocksInFlight of them with validated
// headers, and its download timer runs from downloadingSince, a time of
// downloadClock.  The transactions it announced while another peer was asked
// for them are in announcedTxns.
type peerSyncState struct {
	syncCandidate       bool
	requestQueue        []*wire.InvVect
	requestedTxns       map[chainhash.Hash]struct{}
	announcedTxns       map[chainhash.Hash]struct{}
	requestedBlocks     map[chainhash.Hash]struct{}
	blocksInFlight      map[chainhash.Hash]struct{}
	validBlocksInFlight int
	downloadingSince    time.Time

	// unconnectedHeaders counts the peer's announcements in a row whose
	// headers didn't connect, and bestHeader is the last header it sent
	// with the most work, as BCHN keeps a peer's best known block
	// (net_processing.cpp:533-553), whose chain is fetched from it.
	unconnectedHeaders int
	bestHeader         *blockchain.HeaderState
}

// syncPeerState stores additional info about the sync peer.
type syncPeerState struct {
	recvBytes         uint64
	recvBytesLastTick uint64
	lastBlockTime     time.Time
	violations        int
	ticks             uint64

	// lastAnnounceTime is when the sync peer last announced or sent a
	// block, or became the sync peer.
	lastAnnounceTime time.Time
}

// validNetworkSpeed checks if the peer is slow and
// returns an integer representing the number of network
// violations the sync peer has.
func (sps *syncPeerState) validNetworkSpeed(minSyncPeerNetworkSpeed uint64) int {
	// Fresh sync peer. We need another tick.
	if sps.ticks == 0 {
		return 0
	}

	// Number of bytes received in the last tick.
	recvDiff := sps.recvBytes - sps.recvBytesLastTick

	// If the peer was below the threshold, mark a violation and return.
	if recvDiff/uint64(syncPeerTickerInterval.Seconds()) < minSyncPeerNetworkSpeed {
		sps.violations++
		return sps.violations
	}

	// No violation found, reset the violation counter.
	sps.violations = 0

	return sps.violations
}

// updateNetwork updates the received bytes. Just tracks 2 ticks
// worth of network bandwidth.
func (sps *syncPeerState) updateNetwork(syncPeer *peerpkg.Peer) {
	sps.ticks++
	sps.recvBytesLastTick = sps.recvBytes
	sps.recvBytes = syncPeer.BytesReceived()
}

// SyncManager is used to communicate block related messages with peers. The
// SyncManager is started as by executing Start() in a goroutine. Once started,
// it selects peers to sync from and starts the initial block download. Once the
// chain is in sync, the SyncManager handles incoming block and header
// notifications and relays announcements of new blocks to peers.
type SyncManager struct {
	peerNotifier   PeerNotifier
	started        atomic.Int32
	shutdown       atomic.Int32
	chain          *blockchain.BlockChain
	txMemPool      *mempool.TxPool
	chainParams    *chaincfg.Params
	progressLogger *blockProgressLogger
	msgChan        chan interface{}
	wg             sync.WaitGroup
	quit           chan struct{}

	// These fields should only be accessed from the blockHandler thread.
	// requestedBlocks maps each block waited for to the peer it was
	// requested from, and validBlockRequests holds those whose headers
	// were validated.
	rejectedTxns       map[chainhash.Hash]struct{}
	requestedTxns      map[chainhash.Hash]*txRequest
	txExpiries         []txExpiry
	requestedBlocks    map[chainhash.Hash]*peerpkg.Peer
	validBlockRequests map[chainhash.Hash]struct{}
	blockAnnouncers    map[chainhash.Hash][]*peerpkg.Peer

	// syncPeer is set by the block handler, and read by the chain's
	// notifications too, which run on the RPC server's goroutines when an
	// RPC changes the chain.
	syncPeer atomic.Pointer[peerpkg.Peer]

	syncPeerState *syncPeerState
	peerStates    map[*peerpkg.Peer]*peerSyncState

	// replacedSyncPeer is the sync peer being replaced while startSync
	// selects another.
	replacedSyncPeer *peerpkg.Peer

	// timeNow is the clock requests are timed with.
	timeNow func() time.Time

	// handling is what the block handler handles now, nil while it waits,
	// which it does since idleSince.  stoppedTime is how long the clock
	// block downloads are timed with stood still before.
	handling    *handling
	idleSince   time.Time
	stoppedTime time.Duration

	// The following fields are used for headers-first mode.
	headersFirstMode bool
	headerList       *list.List
	startHeader      *list.Element
	nextCheckpoint   *chaincfg.Checkpoint

	// An optional fee estimator.
	feeEstimator *mempool.FeeEstimator

	// minSyncPeerNetworkSpeed is the minimum speed allowed for
	// a sync peer.
	minSyncPeerNetworkSpeed uint64

	// fastSyncMode uses different behavior from the normal sync.
	// In particular it will download the full header chain from genesis
	// up to the most recent checkpoint rather than only downloading
	// headers up to the first checkpoint and then back filling blocks.
	// After the headers are downloaded it will wait for the chain to
	// signal that it has finished the UTXO set download before proceeding
	// to make the standard getblocks request.
	fastSyncMode bool

	// regTestSyncAnyHost allows any host when regression test network is
	// being used.  For example, when running regression test network in
	// docker containers the host is not a localhost.
	regTestSyncAnyHost bool
}

// resetHeaderState sets the headers-first mode state to values appropriate for
// syncing from a new peer.
func (sm *SyncManager) resetHeaderState(newestHash *chainhash.Hash, newestHeight int32) {
	sm.headersFirstMode = false
	sm.headerList.Init()
	sm.startHeader = nil

	// When there is a next checkpoint, add an entry for the latest known
	// block into the header pool.  This allows the next downloaded header
	// to prove it links to the chain properly.
	if sm.nextCheckpoint != nil {
		node := headerNode{height: newestHeight, hash: newestHash}
		sm.headerList.PushBack(&node)
	}
}

// lastCheckpoint returns the last checkpoint we have in the params.
func (sm *SyncManager) lastCheckpoint() *chaincfg.Checkpoint {
	checkpoints := sm.chain.Checkpoints()
	if len(checkpoints) == 0 {
		return nil
	}
	return &checkpoints[len(checkpoints)-1]
}

// findNextHeaderCheckpoint returns the next checkpoint after the passed height.
// It returns nil when there is not one either because the height is already
// later than the final checkpoint or some other reason such as disabled
// checkpoints.
func (sm *SyncManager) findNextHeaderCheckpoint(height int32) *chaincfg.Checkpoint {
	checkpoints := sm.chain.Checkpoints()
	if len(checkpoints) == 0 {
		return nil
	}

	// There is no next checkpoint if the height is already after the final
	// checkpoint.
	finalCheckpoint := &checkpoints[len(checkpoints)-1]
	if height >= finalCheckpoint.Height {
		return nil
	}

	// Find the next checkpoint.
	nextCheckpoint := finalCheckpoint
	for i := len(checkpoints) - 2; i >= 0; i-- {
		if height >= checkpoints[i].Height {
			break
		}
		nextCheckpoint = &checkpoints[i]
	}
	return nextCheckpoint
}

// startSync will choose the best peer among the available candidate peers to
// download/sync the blockchain from.  When syncing is already running, it
// simply returns.  It also examines the candidates for any which are no longer
// candidates and removes them as needed.
func (sm *SyncManager) startSync() {
	// Return now if we're already syncing.
	if sm.syncPeer.Load() != nil {
		return
	}

	best := sm.chain.BestSnapshot()
	parkedHeight := sm.chain.BestParkedHeight()
	bestPeers := []*peerpkg.Peer{}
	maybePeers := []*peerpkg.Peer{}
	okPeers := []*peerpkg.Peer{}
	behindPeers := []*peerpkg.Peer{}
	for peer, state := range sm.peerStates {
		if !state.syncCandidate {
			continue
		}

		// Peer isn't connected, skip.  Nor is the sync peer being
		// replaced picked again.
		if !peer.Connected() || peer == sm.replacedSyncPeer {
			continue
		}

		// A peer that isn't known to be on a parked chain the node
		// has, but is no higher, is picked if none is above that chain.
		inParked := peer.LastBlock() > best.Height &&
			peer.LastBlock() <= parkedHeight
		if inParked && !sm.countsAsParked(peer) {
			maybePeers = append(maybePeers, peer)
			continue
		}

		// Add any peers on the same block to okPeers. These should
		// only be used as a last resort.  So are peers that count as
		// being on a parked chain.
		if peer.LastBlock() == best.Height || inParked {
			okPeers = append(okPeers, peer)
			continue
		}

		// Don't pick a peer that is behind us, except as a last resort
		// below the minimum chain work.
		if peer.LastBlock() < best.Height {
			behindPeers = append(behindPeers, peer)
			continue
		}

		// Append each good peer to bestPeers for selection later.
		bestPeers = append(bestPeers, peer)
	}

	var bestPeer *peerpkg.Peer

	// Try to select a random peer that is at a higher block height,
	// if that is not available then use a random peer at the same
	// height and hope they find blocks.  Below the minimum chain work this
	// node may be on a low-work fork longer than the real chain, which puts
	// every honest peer behind it, so then fall back to a peer behind us.
	if len(bestPeers) > 0 {
		bestPeer = bestPeers[rand.Intn(len(bestPeers))]
	} else if len(maybePeers) > 0 {
		bestPeer = maybePeers[rand.Intn(len(maybePeers))]
	} else if len(okPeers) > 0 {
		bestPeer = okPeers[rand.Intn(len(okPeers))]
	} else if len(behindPeers) > 0 && !sm.chain.HasMinimumChainWork() {
		bestPeer = behindPeers[rand.Intn(len(behindPeers))]
	}

	// Start syncing from the best peer if one was selected.
	if bestPeer != nil {
		// Clear the requestedBlocks if the sync peer changes, otherwise
		// we may ignore blocks we need that the last sync peer failed
		// to send.  The peers may still send the blocks they were asked
		// for.  A quiet sync peer replaced while current is still
		// connected, as are the peers blocks were asked of, so their
		// requests are kept.
		replacing := sm.replacedSyncPeer != nil
		if !replacing {
			sm.requestedBlocks = make(map[chainhash.Hash]*peerpkg.Peer)
			sm.validBlockRequests = make(map[chainhash.Hash]struct{})
			sm.blockAnnouncers = make(map[chainhash.Hash][]*peerpkg.Peer)
			for _, state := range sm.peerStates {
				state.blocksInFlight = make(map[chainhash.Hash]struct{})
				state.validBlocksInFlight = 0
			}
		}

		locator, err := sm.chain.LatestBlockLocator()
		if err != nil {
			log.Errorf("Failed to get block locator for the "+
				"latest block: %v", err)
			return
		}

		if replacing {
			log.Debugf("Syncing to block height %d from peer %v",
				bestPeer.LastBlock(), bestPeer.Addr())
		} else {
			log.Infof("Syncing to block height %d from peer %v",
				bestPeer.LastBlock(), bestPeer.Addr())
		}

		// When the current height is less than a known checkpoint we
		// can use block headers to learn about which blocks comprise
		// the chain up to the checkpoint and perform less validation
		// for them.  This is possible since each header contains the
		// hash of the previous header and a merkle root.  Therefore if
		// we validate all of the received headers link together
		// properly and the checkpoint hashes match, we can be sure the
		// hashes for the blocks in between are accurate.  Further, once
		// the full blocks are downloaded, the merkle root is computed
		// and compared against the value in the header which proves the
		// full block hasn't been tampered with.
		//
		// Once we have passed the final checkpoint, or checkpoints are
		// disabled, use standard inv messages learn about the blocks
		// and fully validate them.  Finally, regression test mode does
		// not support the headers-first approach so do normal block
		// downloads when in regression test mode.
		if sm.nextCheckpoint != nil &&
			best.Height < sm.nextCheckpoint.Height &&
			sm.chainParams != &chaincfg.RegressionNetParams {

			_ = bestPeer.PushGetHeadersMsg(locator, sm.nextCheckpoint.Hash)
			sm.headersFirstMode = true
			log.Infof("Downloading headers for blocks %d to "+
				"%d from peer %s", best.Height+1,
				sm.nextCheckpoint.Height, bestPeer.Addr())
		} else if sm.fastSyncMode && sm.nextCheckpoint == nil {
			// If fast sync mode is enabled and the next checkpoint is
			// nil then we are waiting for the UTXO set to catch up with
			// header chain. Let's wait here and then start the sync again.
			go func() {
				<-sm.chain.FastSyncDoneChan()
				sm.fastSyncMode = false
				sm.startSync()
			}()
		} else if !sm.fastSyncMode {
			// We will only send the getBlocks message if we are not
			// in fast sync mode. If we are in fast sync mode we will
			// set this bool to false once the UTXO download/verification
			// finishes and then we can proceed as if we are syncing
			// normally.
			_ = bestPeer.PushGetBlocksMsg(locator, &zeroHash)
		}

		bestPeer.SetSyncPeer(true)
		sm.syncPeer.Store(bestPeer)
		sm.syncPeerState = &syncPeerState{
			lastBlockTime:     time.Now(),
			recvBytes:         bestPeer.BytesReceived(),
			recvBytesLastTick: uint64(0),
			lastAnnounceTime:  sm.now(),
		}
	} else {
		log.Warnf("No sync peer candidates available")
	}
}

// syncHeight returns latest known block being synced to, or 0 without a sync
// peer.  It must be called from the block handler, which owns the sync peer.
func (sm *SyncManager) syncHeight() uint64 {
	if sm.syncPeer.Load() == nil {
		return 0
	}

	return uint64(sm.topBlock())
}

// isSyncCandidate returns whether or not the peer is a candidate to consider
// syncing from.
func (sm *SyncManager) isSyncCandidate(peer *peerpkg.Peer) bool {
	// Typically a peer is not a candidate for sync if it's not a full node,
	// however regression test is special in that the regression tool is
	// not a full node and still needs to be considered a sync candidate.
	if sm.chainParams != &chaincfg.RegressionNetParams {
		// The peer is not a candidate for sync if it's not a full
		// node.
		nodeServices := peer.Services()
		return nodeServices&wire.SFNodeNetwork == wire.SFNodeNetwork
	}

	if !sm.regTestSyncAnyHost {
		// The peer is not a candidate if it's not coming from localhost
		// or the hostname can't be determined for some reason.
		host, _, err := net.SplitHostPort(peer.Addr())
		if err != nil {
			return false
		}

		if host != "127.0.0.1" && host != "localhost" {
			return false
		}
	}

	// Candidate if all checks passed.
	return true
}

// handleNewPeerMsg deals with new peers that have signalled they may
// be considered as a sync peer (they have already successfully negotiated).  It
// also starts syncing if needed.  It is invoked from the syncHandler goroutine.
func (sm *SyncManager) handleNewPeerMsg(peer *peerpkg.Peer) {
	// Ignore if peer is disconnected
	if !peer.Connected() {
		return
	}

	// Ignore if in the process of shutting down.
	if sm.shutdown.Load() != 0 {
		return
	}

	log.Infof("New valid peer %s (%s)", peer, peer.UserAgent())

	// Initialize the peer state
	isSyncCandidate := sm.isSyncCandidate(peer)

	sm.peerStates[peer] = newPeerSyncState(isSyncCandidate)

	// While the chain is current, a full node is asked for the headers
	// after the tip, so a chain of its with more work is fetched, as BCHN
	// asks each peer once its best header is recent
	// (net_processing.cpp:4259-4290).
	if isSyncCandidate && sm.current() {
		if locator, err := sm.chain.LatestBlockLocator(); err == nil {
			_ = peer.PushGetHeadersMsg(locator, &zeroHash)
		}
	}

	// Start syncing by choosing the best candidate if needed.
	if isSyncCandidate {
		if sm.syncPeer.Load() == nil {
			sm.startSync()
			return
		}

		// If for some reason we are not connected to
		// a sync peer, go ahead and find another.
		if !sm.syncPeer.Load().Connected() {
			sm.updateSyncPeer()
		}
	}
}

// handleCheckSyncPeer selects a new sync peer.
func (sm *SyncManager) handleCheckSyncPeer() {
	if sm.shutdown.Load() != 0 {
		return
	}

	// If we don't have a sync peer, then go get one. We probably stalled.
	if sm.syncPeer.Load() == nil {
		sm.selectNewSyncPeer()
		return
	}

	if !sm.syncPeer.Load().Connected() {
		sm.updateSyncPeer()
		return
	}

	// A sync peer on a parked chain the node has counts as being at the
	// tip, as it has no block the node lacks.
	best := sm.chain.BestSnapshot()
	parkedHeight := sm.chain.BestParkedHeight()
	topBlock := sm.topBlock()
	if sm.countsAsParked(sm.syncPeer.Load()) {
		topBlock = heightToSync(topBlock, best.Height, parkedHeight)
	}

	// Check if a majority of our sync peer candidates are at a greater height than our current sync peer.
	// If they are, it is time to select a new peer, as ours is obviously behind.
	// While the chain is current, a sync peer behind the tip is no reason: a
	// peer that got a block from this node or another doesn't announce it
	// back, so it can have the tip without this node knowing.
	current := sm.current()
	median := sm.medianSyncPeerCandidateBlockHeight(topBlock, best.Height,
		parkedHeight)
	if topBlock < median && (!current || median > best.Height) {
		sm.updateSyncPeer()
		return
	}

	// While current, a sync peer behind the tip that hasn't announced or
	// sent a block for maxLastBlockTime is replaced by a peer at the tip,
	// but stays connected.  It may be fine, as a peer that got each block
	// from this node doesn't announce it back, but a sync peer that sends
	// no block can't bring this node back to the tip once it falls behind.
	if current && topBlock < best.Height &&
		sm.now().Sub(sm.syncPeerState.lastAnnounceTime) > maxLastBlockTime &&
		sm.otherSyncCandidateAt(best.Height) {

		sm.replaceSyncPeer()
		return
	}

	// Update network stats at the end of this tick.
	defer sm.syncPeerState.updateNetwork(sm.syncPeer.Load())

	// Check network speed of the sync peer and its last block time. If we're currently
	// flushing the cache skip this round.
	if (sm.syncPeerState.validNetworkSpeed(sm.minSyncPeerNetworkSpeed) < maxNetworkViolations) &&
		(time.Since(sm.syncPeerState.lastBlockTime) <= maxLastBlockTime) {
		return
	}

	// Don't update sync peers if you have all the available blocks, unless
	// they make up a chain with less than the minimum chain work.  Then the
	// sync peer can't bring this node to that work, and may be holding it on
	// a low-work fork while it ignores other peers' block announcements.
	haveAll := (topBlock == best.Height || current && topBlock < best.Height) &&
		sm.chain.HasMinimumChainWork()

	if haveAll || sm.chain.UtxoCacheFlushInProgress() || (sm.fastSyncMode && best.Height == sm.lastCheckpoint().Height) {
		// Update the time and violations to prevent disconnects.
		sm.syncPeerState.lastBlockTime = time.Now()
		sm.syncPeerState.violations = 0
		return
	}

	sm.updateSyncPeer()
}

// otherSyncCandidateAt returns whether a connected sync candidate other than
// the sync peer is at the passed height or above.
func (sm *SyncManager) otherSyncCandidateAt(height int32) bool {
	for peer, state := range sm.peerStates {
		if state.syncCandidate && peer != sm.syncPeer.Load() &&
			peer.Connected() && peer.LastBlock() >= height {

			return true
		}
	}
	return false
}

// replaceSyncPeer selects a sync peer other than the current one, which stays
// connected as an ordinary peer.  The blocks requested of any peer stay
// requested, since the peers they were asked of are still connected.
func (sm *SyncManager) replaceSyncPeer() {
	old := sm.syncPeer.Load()
	log.Debugf("Replacing sync peer %v, which has announced no block for %v",
		old, maxLastBlockTime)
	old.SetSyncPeer(false)
	sm.replacedSyncPeer = old
	sm.selectNewSyncPeer()
	sm.replacedSyncPeer = nil
}

// noteSyncPeerBlock records that the peer announced or sent a block, if it is
// the sync peer.
func (sm *SyncManager) noteSyncPeerBlock(peer *peerpkg.Peer) {
	if peer == sm.syncPeer.Load() && sm.syncPeerState != nil {
		sm.syncPeerState.lastAnnounceTime = sm.now()
	}
}

// heightToSync returns the height a peer at the passed height counts as when
// looking for blocks to sync: that of the main chain's tip, bestHeight, when the
// peer is above it but no higher than parkedHeight, the height of a parked
// chain the node has and doesn't follow, and its own height otherwise.
func heightToSync(height, bestHeight, parkedHeight int32) int32 {
	if height > bestHeight && height <= parkedHeight {
		return bestHeight
	}
	return height
}

// countsAsParked returns whether a peer above the tip, but no higher than a
// parked chain the node has, counts as being on that chain.  It does when the
// block it last announced is on a parked chain.  Without that it does only
// while the chain is current: the sync peer would otherwise make the node not
// current until it announces a block, and the blocks of the headers it
// announces are only fetched while current.  While the chain isn't current, the
// sync peer is asked for its blocks, so one on the parked chain announces it.
func (sm *SyncManager) countsAsParked(peer *peerpkg.Peer) bool {
	if sm.chain.IsCurrent() {
		return true
	}
	announced := peer.LastAnnouncedBlock()
	return announced != nil && sm.chain.IsOnParkedChain(announced)
}

// medianSyncPeerCandidateBlockHeight returns the median block height of sync peer candidates,
// at or above our sync peer's height, as heightToSync counts them.  The other
// peers aren't asked for their blocks while the chain isn't current, so what
// they announced doesn't matter: a sync peer on the parked chain must not be
// replaced because of others that are too.
func (sm *SyncManager) medianSyncPeerCandidateBlockHeight(syncPeerHeight, bestHeight, parkedHeight int32) int32 {
	heights := []int32{}

	for peer, state := range sm.peerStates {
		if !state.syncCandidate {
			continue
		}

		if !peer.Connected() {
			continue
		}

		topBlock := heightToSync(max(peer.LastBlock(),
			peer.StartingHeight()), bestHeight, parkedHeight)
		if peer == sm.syncPeer.Load() {
			topBlock = syncPeerHeight
		}

		if topBlock < syncPeerHeight {
			continue
		}

		heights = append(heights, topBlock)
	}

	// Make sure we have enough heights to trust the data.
	// If we only have 1 or 2 that could be gamed easily!
	if len(heights) < minSyncPeerMedianHeights {
		return 0
	}

	slices.Sort(heights)

	mNumber := len(heights) / 2

	if len(heights)%2 != 0 {
		return heights[mNumber]
	}

	return (heights[mNumber-1] + heights[mNumber]) / 2
}

// topBlock returns the best chains top block height
func (sm *SyncManager) topBlock() int32 {
	if sm.syncPeer.Load().LastBlock() > sm.syncPeer.Load().StartingHeight() {
		return sm.syncPeer.Load().LastBlock()
	}

	return sm.syncPeer.Load().StartingHeight()
}

// handleDonePeerMsg deals with peers that have signalled they are done.  It
// removes the peer as a candidate for syncing and in the case where it was
// the current sync peer, attempts to select a new best peer to sync from.  It
// is invoked from the syncHandler goroutine.
func (sm *SyncManager) handleDonePeerMsg(peer *peerpkg.Peer) {
	state, exists := sm.peerStates[peer]
	if !exists {
		log.Warnf("Received done peer message for unknown peer %s", peer)
		return
	}

	// Remove the peer from the list of candidate peers.
	delete(sm.peerStates, peer)

	log.Infof("Lost peer %s", peer)

	// Cleanup state of requested items.
	sm.clearRequestedState(peer, state)

	// Fetch a new sync peer if this is the sync peer.
	if peer == sm.syncPeer.Load() {
		sm.updateSyncPeer()
	}
}

// clearRequestedState forgets the peer's requests and announcements, and
// requests the transactions and blocks it was asked for from other peers that
// announced them.
func (sm *SyncManager) clearRequestedState(peer *peerpkg.Peer,
	state *peerSyncState) {

	for txHash := range state.announcedTxns {
		if req, ok := sm.requestedTxns[txHash]; ok {
			req.announcers = slices.DeleteFunc(req.announcers,
				func(p *peerpkg.Peer) bool { return p == peer })
		}
	}
	state.announcedTxns = make(map[chainhash.Hash]struct{})

	q := make(getDataQueue)
	for txHash := range state.requestedTxns {
		if req, ok := sm.requestedTxns[txHash]; ok && req.peer == peer {
			sm.retryTxRequest(&txHash, q)
		}
	}
	state.requestedTxns = make(map[chainhash.Hash]struct{})

	for blockHash := range state.requestedBlocks {
		if sm.requestedBlocks[blockHash] == peer {
			sm.retryBlockRequest(&blockHash, q)
		}
	}
	state.requestedBlocks = make(map[chainhash.Hash]struct{})
	state.blocksInFlight = make(map[chainhash.Hash]struct{})
	state.validBlocksInFlight = 0
	q.send()
}

// updateSyncPeer picks a new peer to sync from.
func (sm *SyncManager) updateSyncPeer() {
	// Ignore if we are shutting down.
	if sm.shutdown.Load() != 0 {
		return
	}

	if sm.syncPeer.Load() != nil {
		state, exists := sm.peerStates[sm.syncPeer.Load()]
		if exists {
			sm.clearRequestedState(sm.syncPeer.Load(), state)
		}

		log.Infof("Updating sync peer, last block: %v, violations: %v", sm.syncPeerState.lastBlockTime, sm.syncPeerState.violations)

		// Disconnect from the misbehaving peer.
		sm.syncPeer.Load().Disconnect()

		// Attempt to find a new peer to sync from
		// Also, reset the headers-first state.
		sm.syncPeer.Load().SetSyncPeer(false)
	} else {
		log.Infof("Updating sync peer, retrying.")
	}

	sm.selectNewSyncPeer()
}

// selectNewSyncPeer selects a new syncPeer
func (sm *SyncManager) selectNewSyncPeer() {
	sm.syncPeer.Store(nil)
	sm.syncPeerState = nil

	if sm.headersFirstMode {
		best := sm.chain.BestSnapshot()
		sm.resetHeaderState(&best.Hash, best.Height)
	}

	sm.startSync()
}

// handleTxMsg handles transaction messages from all peers.
func (sm *SyncManager) handleTxMsg(tmsg *txMsg) {
	peer := tmsg.peer
	_, exists := sm.peerStates[peer]
	if !exists {
		log.Warnf("Received tx message from unknown peer %s", peer)
		return
	}

	// NOTE:  BitcoinJ, and possibly other wallets, don't follow the spec of
	// sending an inventory message and allowing the remote peer to decide
	// whether or not they want to request the transaction via a getdata
	// message.  Unfortunately, the reference implementation permits
	// unrequested data, so it has allowed wallets that don't follow the
	// spec to proliferate.  While this is not ideal, there is no check here
	// to disconnect peers for sending unsolicited transactions to provide
	// interoperability.
	txHash := tmsg.tx.Hash()

	// Ignore transactions that we have already rejected.  Do not
	// send a reject message here because if the transaction was already
	// rejected, the transaction was unsolicited.
	if _, exists = sm.rejectedTxns[*txHash]; exists {
		log.Debugf("Ignoring unsolicited previously rejected "+
			"transaction %v from %s", txHash, peer)
		return
	}

	// Process the transaction to include validation, insertion in the
	// memory pool, orphan handling, etc.
	acceptedTxs, err := sm.txMemPool.ProcessTransaction(tmsg.tx,
		true, mempool.Tag(peer.ID()))

	// Forget the request for the transaction, whichever peer it was
	// requested from. Either the mempool/chain already knows about it and
	// as such we shouldn't have any more instances of trying to fetch it,
	// or we failed to insert and thus we'll retry next time we get an inv.
	sm.forgetTxRequest(txHash)

	if err != nil {
		// Do not request this transaction again until a new block
		// has been processed.
		sm.rejectedTxns[*txHash] = struct{}{}
		sm.limitMap(sm.rejectedTxns, maxRejectedTxns)

		// When the error is a rule error, it means the transaction was
		// simply rejected as opposed to something actually going wrong,
		// so log it as such.  Otherwise, something really did go wrong,
		// so log it as an actual error.
		if _, ok := err.(mempool.RuleError); ok {
			log.Debugf("Rejected transaction %v from %s: %v",
				txHash, peer, err)
		} else {
			log.Errorf("Failed to process transaction %v: %v",
				txHash, err)
		}

		// Send a reject message with the reject code and BCHN's short
		// reason, as BCHN does for a transaction it refuses.  It sends
		// none when something went wrong, for a transaction it already
		// has in its pool, its orphans or the chain, which it does not
		// validate again, and for an orphan, which it drops quietly
		// when it is too large to keep.
		reason := mempool.RejectReason(err)
		switch reason {
		case "", "txn-already-in-mempool", "txn-already-known",
			"orphan-tx-size":
			return
		}
		code, _ := mempool.ErrToRejectErr(err)
		peer.PushRejectMsg(wire.CmdTx, code, reason, txHash, false)

		// Punish the peer for a transaction that breaks a consensus
		// rule, with BCHN's score (net_processing.cpp:2999-3017), once
		// the sync manager is current.  Until then the pool checks
		// transactions under the rules of the old tip, so a valid one
		// using a later upgrade fails as breaking a consensus rule, and
		// the transactions the sync peer announces are fetched, which
		// BCHN does not do during the initial sync
		// (net_processing.cpp:2590, 2609-2611).
		if score := txBanScore(err); score > 0 && sm.current() {
			sm.peerNotifier.Misbehaving(peer, score, reason)
		}
		return
	}

	if len(acceptedTxs) > 0 {
		sm.peerNotifier.AnnounceNewTransactions(acceptedTxs)
	}
}

// current returns true if we believe we are synced with our peers, false if we
// still have blocks to check
func (sm *SyncManager) current() bool {
	if !sm.chain.IsCurrent() {
		return false
	}

	// if blockChain thinks we are current and we have no syncPeer it
	// is probably right.
	syncPeer := sm.syncPeer.Load()
	if syncPeer == nil {
		return true
	}

	// No matter what chain thinks, if we are below the block we are syncing
	// to we are not current, unless the node has a parked chain that high,
	// which the sync peer may be on, as countsAsParked tells while the
	// chain is current.  The node doesn't follow that chain.
	lastBlock := syncPeer.LastBlock()
	if sm.chain.BestSnapshot().Height < lastBlock &&
		sm.chain.BestParkedHeight() < lastBlock {

		return false
	}
	return true
}

// handleProcessBlockMsg processes a block an RPC submitted and replies with
// the result.  As for a peer's block, the download clock isn't stopped for a
// block the chain already has or doesn't take, which an RPC caller can submit
// again and again.
func (sm *SyncManager) handleProcessBlockMsg(msg processBlockMsg) {
	hadBlock, _, _ := sm.chain.BlockValidity(msg.block.Hash())
	_, isOrphan, err := sm.chain.ProcessBlock(msg.block, msg.flags)
	if known, _, _ := sm.chain.BlockValidity(msg.block.Hash()); hadBlock || !known {
		sm.countHandling()
	}
	if err != nil {
		msg.reply <- processBlockResponse{
			isOrphan: false,
			err:      err,
		}
		return
	}

	// Only consider non-orphans for the timer.
	// Need the nil check because of RPC tests that
	// process blocks but don't have a sync peer.
	if !isOrphan && (sm.syncPeerState != nil) {
		sm.syncPeerState.lastBlockTime = time.Now()
	}

	msg.reply <- processBlockResponse{
		isOrphan: isOrphan,
		err:      nil,
	}
}

// handleBlockMsg handles block messages from all peers.
func (sm *SyncManager) handleBlockMsg(bmsg *blockMsg) {
	peer := bmsg.peer
	state, exists := sm.peerStates[peer]
	if !exists {
		log.Warnf("Received block message from unknown peer %s", peer)
		return
	}
	sm.noteSyncPeerBlock(peer)

	// Whether the block's parent is known and is the tip decides below
	// whether the peer is punished if the block is invalid.
	parent := &bmsg.block.MsgBlock().Header.PrevBlock
	parentKnown, _, _ := sm.chain.BlockValidity(parent)
	extendsTip := *parent == sm.chain.BestSnapshot().Hash

	// If we didn't ask for this block then the peer is misbehaving.
	blockHash := bmsg.block.Hash()

	behaviorFlags := blockchain.BFNone
	_, requested := state.requestedBlocks[*blockHash]
	if !requested {
		// Peers we allow to relay blocks directly may send blocks we
		// didn't request, but these are only stored if they could
		// extend the best chain.  A competing chain is fetched through
		// its headers once it has the tip's work.
		if peer.AllowDirectBlockRelay() {
			behaviorFlags |= blockchain.BFUnrequested
		} else if sm.chainParams != &chaincfg.RegressionNetParams {
			// The regression test intentionally sends some blocks
			// twice to test duplicate block insertion fails.  Don't
			// disconnect the peer or ignore the block when we're in
			// regression test mode in this case so the chain code is
			// actually fed the duplicate blocks.
			log.Warnf("Got unrequested block %v from %s -- "+
				"disconnecting", blockHash, peer.Addr())
			peer.Disconnect()
			return
		}
	}

	// When in headers-first mode, if the block matches the hash of the
	// first header in the list of headers that are being fetched, it's
	// eligible for less validation since the headers have already been
	// verified to link together and are valid up to the next checkpoint.
	// Also, remove the list entry for all blocks except the checkpoint
	// since it is needed to verify the next round of headers links
	// properly.
	isCheckpointBlock := false
	if sm.headersFirstMode {
		firstNodeEl := sm.headerList.Front()
		if firstNodeEl != nil {
			firstNode := firstNodeEl.Value.(*headerNode)
			if blockHash.IsEqual(firstNode.hash) {
				behaviorFlags |= blockchain.BFFastAdd
				if firstNode.hash.IsEqual(sm.nextCheckpoint.Hash) {
					isCheckpointBlock = true
				} else {
					sm.headerList.Remove(firstNodeEl)
				}
			}
		}
	}

	// Remove block from request maps. Either chain will know about it and
	// so we shouldn't have any more instances of trying to fetch it, or we
	// will fail the insert and thus we'll retry next time we get an inv.
	// It is no longer waited for from the peer it was requested from, if
	// another peer sent it.
	delete(state.requestedBlocks, *blockHash)
	sm.endBlockRequest(blockHash)

	// Process the block to include validation, best chain selection, orphan
	// handling, etc.
	hadBlock, _, _ := sm.chain.BlockValidity(blockHash)
	_, isOrphan, err := sm.chain.ProcessBlock(bmsg.block, behaviorFlags)

	// A peer can send a block again and again that the chain has already or
	// doesn't take, which must not stretch download timeouts.
	if known, _, _ := sm.chain.BlockValidity(blockHash); hadBlock || !known {
		sm.countHandling()
	}
	var rerr blockchain.RuleError
	if errors.As(err, &rerr) && rerr.ErrorCode == blockchain.ErrUnrequestedBlock {
		log.Debugf("Ignoring block %v from %s: %v", blockHash, peer,
			err)
		return
	}
	if errors.As(err, &rerr) && rerr.ErrorCode == blockchain.ErrForkBeforeFinalized {
		// The peer follows a chain that forks below the finalized
		// block, so it can't serve the chain this node follows.
		log.Warnf("Block %v from %s forks the chain below the "+
			"finalized block -- disconnecting", blockHash, peer)
		peer.Disconnect()
		return
	}
	if err != nil {
		// When the error is a rule error, it means the block was simply
		// rejected as opposed to something actually going wrong, so log
		// it as such.  Otherwise, something really did go wrong, so log
		// it as an actual error.
		_, _, invalid := sm.chain.BlockValidity(blockHash)
		if _, ok := err.(blockchain.RuleError); ok {
			// Peers that relay blocks directly each send the tip, so
			// a block the chain had and doesn't know to be invalid
			// arriving again is common and harmless.
			if hadBlock && !invalid && errors.As(err, &rerr) &&
				rerr.ErrorCode == blockchain.ErrDuplicateBlock {

				log.Debugf("Already have block %v from %s",
					blockHash, peer)
			} else {
				log.Infof("Rejected block %v from %s: %v",
					blockHash, peer, err)
			}
		} else {
			log.Errorf("Failed to process block %v: %v",
				blockHash, err)
		}
		// Send a reject message with the reject code and BCHN's reason,
		// as BCHN does for a block that breaks a rule, except for a
		// block the chain already has.  Other errors, such as a database
		// error for which the chain has requested a shutdown, are not the
		// peer's fault.
		if !errors.As(err, &rerr) ||
			rerr.ErrorCode == blockchain.ErrDuplicateBlock {
			return
		}
		if rerr.ErrorCode == blockchain.ErrTimeTooNew {
			peer.AllowRepeatedRequests()
		}
		code, _ := mempool.ErrToRejectErr(err)
		reason := mempool.BlockRejectReason(err,
			bmsg.block.MsgBlock().Header.Version)
		if rerr.ErrorCode == blockchain.ErrUnexpectedDifficulty {
			// A target out of range is high-hash, not bad-diffbits.
			_, reason = HeaderBanScore(rerr.ErrorCode,
				&bmsg.block.MsgBlock().Header,
				sm.chainParams.PowLimit)
		}
		peer.PushRejectMsg(wire.CmdBlock, code, reason, blockHash, false)

		// Punish the peer for an invalid block it sent in a block
		// message, with BCHN's score (net_processing.cpp:1094-1117,
		// 3454-3457), but only for a block it was asked for whose parent
		// is known: bchd checks some of BCHN's rules for the other blocks
		// too, or earlier, so it could punish a peer BCHN does not.
		if requested && parentKnown && !bmsg.compact {
			score := blockBanScore(rerr.ErrorCode,
				&bmsg.block.MsgBlock().Header,
				sm.chainParams.PowLimit, extendsTip)
			if score > 0 {
				sm.peerNotifier.Misbehaving(peer, score, reason)
			}
		}
		return
	}

	// Meta-data about the new block this peer is reporting. We use this
	// below to update this peer's latest block height and the heights of
	// other peers based on their last announced block hash. This allows us
	// to dynamically update the block heights of peers, avoiding stale
	// heights when looking for a new sync peer. Upon acceptance of a block
	// or recognition of an orphan, we also use this information to update
	// the block heights over other peers who's invs may have been ignored
	// if we are actively syncing while the chain is not yet current or
	// who may have lost the lock announcement race.
	var heightUpdate int32
	var blkHashUpdate *chainhash.Hash

	// Request the parents for the orphan block from the peer that sent it.
	if isOrphan {
		// While current, the headers leading to the orphan are
		// requested, so its chain is fetched once it has enough work.
		// Leave the peer's height alone until the chain accepts the
		// block: as in handleHeaders, raising a sync peer's height
		// above this node's makes the chain not current and stops
		// headers-based fetching while the missing parents are still
		// being downloaded.
		orphanRoot := sm.chain.GetOrphanRoot(blockHash)
		locator, err := sm.chain.LatestBlockLocator()
		if err != nil {
			log.Warnf("Failed to get block locator for the "+
				"latest block: %v", err)
		} else if sm.current() {
			_ = peer.PushGetHeadersMsg(locator, orphanRoot)
		} else {
			// We've just received an orphan block while not current.
			// In order to update the height of the peer, try to
			// extract the block height from the scriptSig of the
			// coinbase transaction (ver 2+).
			header := &bmsg.block.MsgBlock().Header
			if blockchain.ShouldHaveSerializedBlockHeight(header) {
				coinbaseTx := bmsg.block.Transactions()[0]
				cbHeight, err := blockchain.ExtractCoinbaseHeight(coinbaseTx)
				if err != nil {
					log.Warnf("Unable to extract height from "+
						"coinbase tx: %v", err)
				} else {
					log.Debugf("Extracted height of %v from "+
						"orphan block", cbHeight)
					heightUpdate = cbHeight
					blkHashUpdate = blockHash
				}
			}
			_ = peer.PushGetBlocksMsg(locator, orphanRoot)
		}
	} else {
		// Only consider non-orphans for the timer.
		if peer == sm.syncPeer.Load() {
			sm.syncPeerState.lastBlockTime = time.Now()
		}

		// When the block is not an orphan, log information about it and
		// update the chain state.
		sm.progressLogger.LogBlockHeight(bmsg.block, sm.syncHeight(), sm.chain)

		// Update this peer's latest block height, for future
		// potential sync node candidacy.
		best := sm.chain.BestSnapshot()
		heightUpdate = best.Height
		blkHashUpdate = &best.Hash

		// Clear the rejected transactions.
		sm.rejectedTxns = make(map[chainhash.Hash]struct{})
	}

	// More blocks of the chain of the peer's best header may be requested
	// now.
	sm.fetchHeaderChain(peer, state, state.bestHeader)

	// Update the block height for this peer. But only send a message to
	// the server for updating peer heights if this is an orphan or our
	// chain is "current". This avoids sending a spammy amount of messages
	// if we're syncing the chain from scratch.
	if blkHashUpdate != nil && heightUpdate != 0 {
		peer.UpdateLastBlockHeight(heightUpdate)
		if isOrphan || sm.current() {
			go sm.peerNotifier.UpdatePeerHeights(blkHashUpdate, heightUpdate,
				peer)
		}
	}

	// If we are not in headers first mode, it's a good time to periodically
	// flush the blockchain cache because we don't expect new blocks immediately.
	// After that, there is nothing more to do.
	if !sm.headersFirstMode {
		sm.stopClockDuring(func() {
			err := sm.chain.FlushCachedState(blockchain.FlushPeriodic)
			if err != nil {
				log.Errorf("Error while flushing the blockchain "+
					"cache: %v", err)
			}
		})
		return
	}

	// This is headers-first mode, so if the block is not a checkpoint
	// request more blocks using the header list when the request queue is
	// getting short.
	if !isCheckpointBlock {
		if sm.startHeader != nil &&
			len(state.requestedBlocks) < minInFlightBlocks {
			sm.fetchHeaderBlocks()
		}
		return
	}

	// This is headers-first mode and the block is a checkpoint.  When
	// there is a next checkpoint, get the next round of headers from the
	// sync peer by asking for headers starting from the block after this
	// one up to the next checkpoint.
	prevHeight := sm.nextCheckpoint.Height
	prevHash := sm.nextCheckpoint.Hash
	sm.nextCheckpoint = sm.findNextHeaderCheckpoint(prevHeight)
	if sm.nextCheckpoint != nil {
		// The next sync peer starts again from the best block.
		if sm.syncPeer.Load() == nil {
			return
		}

		locator := blockchain.BlockLocator([]*chainhash.Hash{prevHash})
		err := sm.syncPeer.Load().PushGetHeadersMsg(locator,
			sm.nextCheckpoint.Hash)
		if err != nil {
			log.Warnf("Failed to send getheaders message to "+
				"peer %s: %v", sm.syncPeer.Load().Addr(), err)
			return
		}

		log.Infof("Downloading headers for blocks %d to %d from "+
			"peer %s", prevHeight+1, sm.nextCheckpoint.Height,
			sm.syncPeer.Load().Addr())
		return
	}

	// This is headers-first mode, the block is a checkpoint, and there are
	// no more checkpoints, so switch to normal mode by requesting blocks
	// from the block after this one up to the end of the chain (zero hash).
	sm.headersFirstMode = false
	sm.headerList.Init()
	log.Infof("Reached the final checkpoint -- switching to normal mode")
	locator := blockchain.BlockLocator([]*chainhash.Hash{blockHash})
	err = peer.PushGetBlocksMsg(locator, &zeroHash)
	if err != nil {
		log.Warnf("Failed to send getblocks message to peer %s: %v",
			peer.Addr(), err)
		return
	}
}

// handleBlockError forgets the peer's request for the block, and requests it
// from another peer that announced it, or else so it can be requested again.
// A peer can only make the node forget its own request.
func (sm *SyncManager) handleBlockError(msg *blockErrorMsg) {
	state, exists := sm.peerStates[msg.peer]
	if !exists {
		return
	}
	if _, ok := state.requestedBlocks[*msg.hash]; ok {
		delete(state.requestedBlocks, *msg.hash)
		if sm.requestedBlocks[*msg.hash] == msg.peer {
			q := make(getDataQueue)
			sm.retryBlockRequest(msg.hash, q)
			q.send()
		}
	}
}

// handleNotFoundMsg forgets the transactions and blocks a peer reports it
// doesn't have, if they were requested from it, and requests them from other
// peers that announced them, or else so they can be requested again.
func (sm *SyncManager) handleNotFoundMsg(msg *notFoundMsg) {
	state, exists := sm.peerStates[msg.peer]
	if !exists {
		return
	}
	q := make(getDataQueue)
	for _, iv := range msg.notFound.InvList {
		switch iv.Type {
		case wire.InvTypeTx:
			if req, ok := sm.requestedTxns[iv.Hash]; ok &&
				req.peer == msg.peer {

				sm.retryTxRequest(&iv.Hash, q)
			}

		case wire.InvTypeBlock, wire.InvTypeCmpctBlock:
			if _, ok := state.requestedBlocks[iv.Hash]; ok {
				delete(state.requestedBlocks, iv.Hash)
				if sm.requestedBlocks[iv.Hash] == msg.peer {
					sm.retryBlockRequest(&iv.Hash, q)
				}
			}
		}
	}
	q.send()
}

// fetchHeaderBlocks creates and sends a request to the syncPeer for the next
// list of blocks to be downloaded based on the current list of headers.
func (sm *SyncManager) fetchHeaderBlocks() {
	// Nothing to do if there is no sync peer.
	if sm.syncPeer.Load() == nil {
		log.Warnf("fetchHeaderBlocks called with no sync peer")
		return
	}

	// Nothing to do if there is no start header.
	if sm.startHeader == nil {
		log.Warnf("fetchHeaderBlocks called with no start header")
		return
	}

	// Build up a getdata request for the list of blocks the headers
	// describe.  The size hint will be limited to wire.MaxInvPerMsg by
	// the function, so no need to double check it here.
	gdmsg := wire.NewMsgGetDataSizeHint(uint(sm.headerList.Len()))
	numRequested := 0
	for e := sm.startHeader; e != nil; e = e.Next() {
		node, ok := e.Value.(*headerNode)
		if !ok {
			log.Warn("Header list node type is not a headerNode")
			continue
		}

		iv := wire.NewInvVect(wire.InvTypeBlock, node.hash)
		haveInv, err := sm.haveInventory(iv)
		if err != nil {
			log.Warnf("Unexpected failure when checking for "+
				"existing inventory during header block "+
				"fetch: %v", err)
		}
		if !haveInv {
			syncPeerState := sm.peerStates[sm.syncPeer.Load()]
			sm.requestBlock(sm.syncPeer.Load(), syncPeerState, node.hash, true)

			_ = gdmsg.AddInvVect(iv)
			numRequested++
		}
		sm.startHeader = e.Next()
		if numRequested >= wire.MaxInvPerMsg {
			break
		}
	}
	if len(gdmsg.InvList) > 0 {
		sm.syncPeer.Load().QueueMessage(gdmsg, nil)
	}
}

// handleHeadersMsg handles block header messages from all peers.  Headers are
// requested from the sync peer when performing a headers-first sync, so
// headers from any other peer are ignored in that mode.  Peers also announce
// blocks with headers.  While the chain is current, all peers' headers are
// handled as BCHN handles them, and until then, outside headers-first mode,
// they are handled as invs, so the sync peer's are followed.
func (sm *SyncManager) handleHeadersMsg(hmsg *headersMsg) {
	peer := hmsg.peer
	state, exists := sm.peerStates[peer]
	if !exists {
		log.Warnf("Received headers message from unknown peer %s", peer)
		return
	}

	msg := hmsg.headers
	numHeaders := len(msg.Headers)
	if numHeaders > 0 {
		sm.noteSyncPeerBlock(peer)
	}
	if !sm.headersFirstMode {
		if sm.current() {
			sm.handleHeaders(peer, state, msg.Headers, hmsg.cmpct)
			return
		}
		inv := wire.NewMsgInvSizeHint(uint(numHeaders))
		for _, header := range msg.Headers {
			hash := header.BlockHash()
			_ = inv.AddInvVect(wire.NewInvVect(wire.InvTypeBlock, &hash))
		}
		sm.handleInvMsg(&invMsg{inv: inv, peer: peer})
		return
	}

	// Headers are only requested from the sync peer.
	if peer != sm.syncPeer.Load() {
		log.Debugf("Ignoring %d headers from non-sync peer %s",
			numHeaders, peer)
		return
	}

	// Fewer than 8 headers that don't connect to those being downloaded
	// are the sync peer's announcement of a new block, as an earlier bchd
	// sends one for each block to a peer that asked for headers, and as
	// BCHN takes them (net_processing.cpp:1625-1658).  They are ignored, so
	// the download goes on.
	if numHeaders > 0 && numHeaders < maxBlocksToAnnounce {
		prevNodeEl := sm.headerList.Back()
		if prevNodeEl == nil || !prevNodeEl.Value.(*headerNode).hash.
			IsEqual(&msg.Headers[0].PrevBlock) {

			log.Debugf("Ignoring %d headers announced by sync peer %s",
				numHeaders, peer)
			return
		}
	}

	// Nothing to do for an empty headers message.
	if numHeaders == 0 {
		// If we are syncing and requesting headers, they
		// should never be empty.
		sm.updateSyncPeer()
		return
	}

	// Process all of the received headers ensuring each one connects to the
	// previous and that checkpoints match.
	receivedCheckpoint := false
	var finalHash *chainhash.Hash
	for _, blockHeader := range msg.Headers {
		blockHash := blockHeader.BlockHash()
		finalHash = &blockHash

		// Ensure there is a previous header to compare against.
		prevNodeEl := sm.headerList.Back()
		if prevNodeEl == nil {
			log.Warnf("Header list does not contain a previous" +
				"element as expected -- disconnecting peer")
			peer.Disconnect()
			return
		}

		// Ensure the header has valid proof of work.
		err := blockchain.CheckHeaderProofOfWork(blockHeader,
			sm.chainParams.PowLimit)
		if err != nil {
			log.Warnf("Received block header %s with invalid "+
				"proof of work from peer %s: %v -- "+
				"disconnecting", blockHash, peer.Addr(), err)
			peer.Disconnect()
			return
		}

		// Ensure the header properly connects to the previous one and
		// add it to the list of headers.
		node := headerNode{hash: &blockHash}
		if sm.fastSyncMode {
			node.header = blockHeader
		}
		prevNode := prevNodeEl.Value.(*headerNode)
		if prevNode.hash.IsEqual(&blockHeader.PrevBlock) {
			node.height = prevNode.height + 1
			e := sm.headerList.PushBack(&node)
			if sm.startHeader == nil {
				sm.startHeader = e
			}
		} else {
			log.Warnf("Received block header that does not "+
				"properly connect to the chain from peer %s "+
				"-- disconnecting", peer.Addr())
			peer.Disconnect()
			return
		}

		// Verify the header at the next checkpoint height matches.
		if node.height == sm.nextCheckpoint.Height {
			if node.hash.IsEqual(sm.nextCheckpoint.Hash) {
				receivedCheckpoint = true
				log.Infof("Verified downloaded block "+
					"header against checkpoint at height "+
					"%d/hash %s", node.height, node.hash)
			} else {
				log.Warnf("Block header at height %d/hash "+
					"%s from peer %s does NOT match "+
					"expected checkpoint hash of %s -- "+
					"disconnecting", node.height,
					node.hash, peer.Addr(),
					sm.nextCheckpoint.Hash)
				peer.Disconnect()
				return
			}
			break
		}
	}

	// When this header is a checkpoint, switch to fetching the blocks for
	// all of the headers since the last checkpoint.
	if receivedCheckpoint {
		// Since the first entry of the list is always the final block
		// that is already in the database and is only used to ensure
		// the next header links properly, it must be removed before
		// fetching the blocks.
		sm.headerList.Remove(sm.headerList.Front())

		// By this point we've downloaded and validated all headers from the previous
		// checkpoint to the next checkpoint so we can add them to the block index
		// all at once.
		if sm.fastSyncMode {
			var finalHeight int32
			for e := sm.startHeader; e != nil; e = e.Next() {
				node, ok := e.Value.(*headerNode)
				if !ok {
					log.Warn("Header list node type is not a headerNode")
					continue
				}
				err := sm.chain.AddHeader(node.header)
				if err != nil {
					log.Warnf("Error saving header to block index: %s", err.Error())
					continue
				}
				sm.startHeader = e.Next()
				finalHeight = node.height
			}
			sm.nextCheckpoint = sm.findNextHeaderCheckpoint(finalHeight)
			// If we've reached the last checkpoint then wait here for the UTXO download to complete before
			// proceeding with chain sync as normal.
			if finalHash.IsEqual(sm.lastCheckpoint().Hash) {
				log.Info("Header download complete waiting for UTXO verification to finish...")
				sm.headerList.Init()
				go func() {
					<-sm.chain.FastSyncDoneChan()
					sm.fastSyncMode = false
					sm.startSync()
				}()
				return
			}
		} else {
			log.Infof("Received %v block headers: Fetching blocks",
				sm.headerList.Len())
			sm.progressLogger.SetLastLogTime(time.Now())
			sm.fetchHeaderBlocks()
			return
		}
	}

	// This header is not a checkpoint, so request the next batch of
	// headers starting from the latest known header and ending with the
	// next checkpoint.
	locator := blockchain.BlockLocator([]*chainhash.Hash{finalHash})
	err := peer.PushGetHeadersMsg(locator, sm.nextCheckpoint.Hash)
	if err != nil {
		log.Warnf("Failed to send getheaders message to "+
			"peer %s: %v", peer.Addr(), err)
		return
	}
}

// handleHeaders handles the headers a peer sent while the chain is current, to
// announce blocks or in answer to getheaders, as BCHN handles them
// (net_processing.cpp:1606-1858): fewer than 8 headers that don't connect have
// the headers before them requested, every tenth such message in a row costing
// the peer 20, and the others are kept until their blocks arrive, the blocks
// of the last one's chain being requested when it has at least the tip's work,
// and later those of the peer's best header as blocks arrive.  The header of a
// compact block, which cmpct tells, costs the peer nothing when it doesn't
// connect, and its block is fetched in full if it was requested from the
// peer, or its chain when that has more work than the tip, as BCHN does
// (3039-3075, 3115-3129).  The headers before one refused only as too far in
// the future are kept too.
func (sm *SyncManager) handleHeaders(peer *peerpkg.Peer, state *peerSyncState,
	headers []*wire.BlockHeader, cmpct bool) {

	numHeaders := len(headers)
	if numHeaders == 0 {
		return
	}
	for i := 1; i < numHeaders; i++ {
		if headers[i].PrevBlock != headers[i-1].BlockHash() {
			sm.peerNotifier.Misbehaving(peer, 20, "disconnected-header")
			return
		}
	}

	if numHeaders < maxBlocksToAnnounce &&
		!sm.chain.HaveHeader(&headers[0].PrevBlock) {

		locator, err := sm.chain.LatestBlockLocator()
		if err != nil {
			log.Errorf("Failed to get block locator for the latest "+
				"block: %v", err)
			return
		}
		_ = peer.PushGetHeadersMsg(locator, &zeroHash)
		if cmpct {
			return
		}
		state.unconnectedHeaders++
		if state.unconnectedHeaders%maxUnconnectingHeaders == 0 {
			sm.peerNotifier.Misbehaving(peer, 20,
				"too-many-unconnected-headers")
		}
		return
	}

	header, failed, err := sm.chain.ProcessBlockHeaders(headers, peer.ID())
	if err != nil {
		var rerr blockchain.RuleError
		if !errors.As(err, &rerr) {
			log.Debugf("Ignoring headers from %s: %v", peer, err)
			return
		}
		log.Debugf("Rejected header %v from %s: %v",
			headers[failed].BlockHash(), peer, err)
		score, reason := HeaderBanScore(rerr.ErrorCode, headers[failed],
			sm.chainParams.PowLimit)
		if score > 0 {
			sm.peerNotifier.Misbehaving(peer, score, reason)
		}

		// A header refused only as too far in the future is otherwise
		// valid and may be accepted later, so the headers before it are
		// kept and their blocks fetched, as BCHN does.  When it is the
		// first, it explains why the peer's headers did not connect.
		if rerr.ErrorCode != blockchain.ErrTimeTooNew {
			return
		}
		peer.AllowRepeatedRequests()
		if header == nil {
			state.unconnectedHeaders = 0
			return
		}
	}
	state.unconnectedHeaders = 0
	if state.bestHeader == nil || header.Work.Cmp(state.bestHeader.Work) >= 0 {
		state.bestHeader = header
	}

	// As with a block announced with an inv, the peer's height is raised to
	// its best header's once this node has the block: at once if it does,
	// and otherwise when it accepts it.  Otherwise a sync peer that
	// announced a block another peer delivered first would look behind
	// this node, and the sync peer check would replace it.  The height is
	// not raised before then, as a sync peer above this node's height makes
	// the chain not current, and the block would not be fetched.
	peer.UpdateLastAnnouncedBlock(&state.bestHeader.Hash)
	if height, err := sm.chain.BlockHeightByHash(&state.bestHeader.Hash); err == nil {
		peer.UpdateLastBlockHeight(height)
	}

	// The peer may have more headers after a full message of headers that
	// were all accepted.
	if numHeaders == wire.MaxBlockHeadersPerMsg && err == nil {
		locator := blockchain.BlockLocator([]*chainhash.Hash{&header.Hash})
		_ = peer.PushGetHeadersMsg(locator, &zeroHash)
	}

	if cmpct {
		if _, ok := state.requestedBlocks[header.Hash]; ok {
			q := make(getDataQueue)
			q.add(peer, wire.NewInvVect(wire.InvTypeBlock, &header.Hash))
			q.send()
			return
		}
		if header.WorkCmp <= 0 {
			return
		}
	}
	sm.fetchHeaderChain(peer, state, header)
}

// fetchHeaderChain requests from the peer, while the chain is current, the
// blocks this node lacks of the chain of the header, earliest first, while
// fewer than maxBlocksInTransitPerPeer blocks are requested from it, as BCHN's
// direct fetch does (net_processing.cpp:1765-1826).  A block requested from
// another peer may be requested from this one instead.  A single block on the
// tip, with no other block requested, is requested as a compact block, as BCHN
// does (1814-1820), and any other in full.
func (sm *SyncManager) fetchHeaderChain(peer *peerpkg.Peer, state *peerSyncState,
	header *blockchain.HeaderState) {

	if header == nil || !sm.current() {
		return
	}
	hashes := sm.chain.BlocksToFetch(&header.Hash)
	onTip := len(hashes) == 1 &&
		header.Height == sm.chain.BestSnapshot().Height+1
	q := make(getDataQueue)
	for i := range hashes {
		if len(state.blocksInFlight) >= maxBlocksInTransitPerPeer {
			break
		}
		hash := &hashes[i]
		if requester, ok := sm.requestedBlocks[*hash]; ok {
			if requester != peer {
				sm.addBlockAnnouncer(peer, hash)
			}
			continue
		}
		if have, err := sm.chain.HaveBlock(hash); err != nil || have {
			continue
		}
		sm.requestBlock(peer, state, hash, true)
		iv := wire.NewInvVect(wire.InvTypeBlock, hash)
		if onTip && len(sm.requestedBlocks) == 1 &&
			peer.ProtocolVersion() >= wire.BIP0152Version {

			iv.Type = wire.InvTypeCmpctBlock
		}
		q.add(peer, iv)
	}
	q.send()
}

// haveInventory returns whether or not the inventory represented by the passed
// inventory vector is known.  This includes checking all of the various places
// inventory can be when it is in different states such as blocks that are part
// of the main chain, on a side chain, in the orphan pool, and transactions that
// are in the memory pool (either the main pool or orphan pool).
func (sm *SyncManager) haveInventory(invVect *wire.InvVect) (bool, error) {
	switch invVect.Type {
	case wire.InvTypeBlock:
		// Ask chain if the block is known to it in any form (main
		// chain, side chain, or orphan).
		return sm.chain.HaveBlock(&invVect.Hash)

	case wire.InvTypeTx:
		// Ask the transaction memory pool if the transaction is known
		// to it in any form (main pool or orphan).  Whether the main
		// chain has it is checked only before it is requested, by
		// txConfirmed.
		return sm.txMemPool.HaveTransaction(&invVect.Hash), nil

	case wire.InvTypeDSProof:
		// Ask the transaction memory pool if the proof is known or was
		// rejected.
		return sm.txMemPool.HaveDSProof(&invVect.Hash), nil
	}

	// The requested inventory is is an unsupported type, so just claim
	// it is known to avoid requesting it.
	return true, nil
}

// txConfirmed returns whether the transaction exists from the point of view of
// the end of the main chain.  Note that this is only a best effort since it is
// expensive to check existence of every output and the only purpose of this
// check is to avoid downloading already known transactions.  Only the first
// two outputs are checked because the vast majority of transactions consist of
// two outputs where one is some form of "pay-to-somebody-else" and the other
// is a change output.  As this is asked for transactions peers announce, the
// outputs are read without adding them, or the misses, to the UTXO cache.
func (sm *SyncManager) txConfirmed(hash *chainhash.Hash) (bool, error) {
	prevOut := wire.OutPoint{Hash: *hash}
	for i := range uint32(2) {
		prevOut.Index = i
		entry, err := sm.chain.FetchUtxoEntryUncached(prevOut)
		if err != nil {
			return false, err
		}
		if entry != nil && !entry.IsSpent() {
			return true, nil
		}
	}
	return false, nil
}

// handleInvMsg handles inv messages from all peers.
// We examine the inventory advertised by the remote peer and act accordingly.
func (sm *SyncManager) handleInvMsg(imsg *invMsg) {
	peer := imsg.peer
	state, exists := sm.peerStates[peer]
	if !exists {
		log.Warnf("Received inv message from unknown peer %s", peer)
		return
	}

	// Attempt to find the final block in the inventory list.  There may
	// not be one.
	lastBlock := -1
	invVects := imsg.inv.InvList
	for i, v := range slices.Backward(invVects) {
		if v.Type == wire.InvTypeBlock {
			lastBlock = i
			break
		}
	}
	if lastBlock != -1 {
		sm.noteSyncPeerBlock(peer)
	}

	// If this inv contains a block announcement, and this isn't coming from
	// our current sync peer or we're current, then update the last
	// announced block for this peer. We'll use this information later to
	// update the heights of peers based on blocks we've accepted that they
	// previously announced.
	// The sync peer's is also kept when it is on a parked chain, for
	// countsAsParked.
	if lastBlock != -1 && (peer != sm.syncPeer.Load() || sm.current() ||
		sm.chain.IsOnParkedChain(&invVects[lastBlock].Hash)) {

		peer.UpdateLastAnnouncedBlock(&invVects[lastBlock].Hash)
	}

	// Ignore invs from peers that aren't the sync if we are not current.
	// Helps prevent fetching a mass of orphans.
	if peer != sm.syncPeer.Load() && !sm.current() || sm.fastSyncMode {
		return
	}

	// If our chain is current and a peer announces a block we already
	// know of, then update their current block height.
	if lastBlock != -1 && sm.current() {
		blkHeight, err := sm.chain.BlockHeightByHash(&invVects[lastBlock].Hash)
		if err == nil {
			peer.UpdateLastBlockHeight(blkHeight)
		}
	}

	// Request the advertised inventory if we don't already have it.  Also,
	// request parent blocks of orphans if we receive one we already have.
	// Finally, attempt to detect potential stalls due to long side chains
	// we already have and request more blocks to prevent them.
	numDSProofs := 0
	current := sm.current()
	var announced *chainhash.Hash
	for i, iv := range invVects {
		// Ignore unsupported inventory types.
		switch iv.Type {
		case wire.InvTypeBlock:
		case wire.InvTypeTx:
		case wire.InvTypeDSProof:
			// Proofs are only useful once the chain is current, even
			// from the sync peer.
			if !current || numDSProofs >= maxDSProofRequestsPerInv {
				continue
			}
			numDSProofs++
		default:
			continue
		}

		// Add the inventory to the cache of known inventory
		// for the peer.
		peer.AddKnownInventory(iv)

		// Ignore inventory when we're in headers-first mode.
		if sm.headersFirstMode {
			continue
		}

		// Request the inventory if we don't already have it.
		haveInv, err := sm.haveInventory(iv)
		if err != nil {
			log.Warnf("Unexpected failure when checking for "+
				"existing inventory during inv message "+
				"processing: %v", err)
			continue
		}
		if !haveInv {
			if iv.Type == wire.InvTypeTx {
				// Skip the transaction if it has already been
				// rejected.
				if _, exists := sm.rejectedTxns[iv.Hash]; exists {
					continue
				}
			}

			// While current, a block is not requested because it
			// is announced, but the headers leading to it are, as
			// BCHN does (net_processing.cpp:2573-2582, 2615-2618),
			// unless it is requested from another peer already,
			// which this peer may be asked for it instead.
			if iv.Type == wire.InvTypeBlock && current {
				requester, ok := sm.requestedBlocks[iv.Hash]
				switch {
				case !ok:
					announced = &invVects[i].Hash
				case requester != peer:
					sm.addBlockAnnouncer(peer, &iv.Hash)
				}
				continue
			}

			// Add it to the request queue.
			state.requestQueue = append(state.requestQueue, iv)
			continue
		}

		if iv.Type == wire.InvTypeBlock {
			// The block is an orphan block that we already have.
			// When the existing orphan was processed, it requested
			// the missing parent blocks.  When this scenario
			// happens, it means there were more blocks missing
			// than are allowed into a single inventory message.  As
			// a result, once this peer requested the final
			// advertised block, the remote peer noticed and is now
			// resending the orphan block as an available block
			// to signal there are more missing blocks that need to
			// be requested.
			if sm.chain.IsKnownOrphan(&iv.Hash) {
				// Request blocks, or while current their
				// headers, starting at the latest known up to
				// the root of the orphan that just came in.
				orphanRoot := sm.chain.GetOrphanRoot(&iv.Hash)
				locator, err := sm.chain.LatestBlockLocator()
				if err != nil {
					log.Errorf("PEER: Failed to get block "+
						"locator for the latest block: "+
						"%v", err)
					continue
				}
				if current {
					_ = peer.PushGetHeadersMsg(locator, orphanRoot)
				} else {
					_ = peer.PushGetBlocksMsg(locator, orphanRoot)
				}
				continue
			}

			// We already have the final block advertised by this
			// inventory message, so force a request for more.  This
			// should only happen if we're on a really long side
			// chain.
			if i == lastBlock {
				// Request blocks after this one up to the
				// final one the remote peer knows about (zero
				// stop hash).
				locator := sm.chain.BlockLocatorFromHash(&iv.Hash)
				_ = peer.PushGetBlocksMsg(locator, &zeroHash)
			}
		}
	}

	// The headers of the last block announced are asked for from the tip.
	if announced != nil {
		locator, err := sm.chain.LatestBlockLocator()
		if err != nil {
			log.Errorf("Failed to get block locator for the latest "+
				"block: %v", err)
		} else {
			_ = peer.PushGetHeadersMsg(locator, announced)
		}
	}

	// Request as much as possible at once.  Anything that won't fit into
	// the request will be requested on the next inv message.
	numRequested := 0
	q := make(getDataQueue)
	requestQueue := state.requestQueue
	for len(requestQueue) != 0 {
		iv := requestQueue[0]
		requestQueue[0] = nil
		requestQueue = requestQueue[1:]

		switch iv.Type {
		case wire.InvTypeBlock:
			// Request the block if there is not already a pending
			// request, and otherwise keep the peer to request it
			// from if that request fails.
			if requester, exists := sm.requestedBlocks[iv.Hash]; exists {
				if requester != peer {
					sm.addBlockAnnouncer(peer, &iv.Hash)
				}
				break
			}

			// Forget random requests while there are too many, as
			// limitMap does.
			for hash := range sm.requestedBlocks {
				if len(sm.requestedBlocks) < maxRequestedBlocks {
					break
				}
				sm.endBlockRequest(&hash)
			}
			sm.requestBlock(peer, state, &iv.Hash, false)

			// Request a compact block if this peer supports it.
			if sm.current() && imsg.peer.ProtocolVersion() >= wire.BIP0152Version {
				iv.Type = wire.InvTypeCmpctBlock
			}
			q.add(peer, iv)
			numRequested++

		case wire.InvTypeTx:
			// Request the transaction if there is not already a
			// pending request, and otherwise keep the peer to
			// request it from if that request fails.
			if sm.announceTx(peer, state, &iv.Hash, q) {
				numRequested++
			}

		case wire.InvTypeDSProof:
			// Proofs are small and rare, so they are requested from
			// every peer announcing one that is not known yet.
			q.add(peer, iv)
			numRequested++
		}

		if numRequested >= wire.MaxInvPerMsg {
			break
		}
	}
	state.requestQueue = requestQueue
	q.send()
}

// limitMap is a helper function for maps that require a maximum limit by
// evicting a random transaction if adding a new value would cause it to
// overflow the maximum allowed.
func (sm *SyncManager) limitMap(m map[chainhash.Hash]struct{}, limit int) {
	if len(m)+1 > limit {
		// Remove a random entry from the map.  For most compilers, Go's
		// range statement iterates starting at a random item although
		// that is not 100% guaranteed by the spec.  The iteration order
		// is not important here because an adversary would have to be
		// able to pull off preimage attacks on the hashing function in
		// order to target eviction of specific entries anyways.
		for txHash := range m {
			delete(m, txHash)
			return
		}
	}
}

// blockHandler is the main handler for the sync manager.  It must be run as a
// goroutine.  It processes block and inv messages in a separate goroutine
// from the peer handlers so the block (MsgBlock) messages are handled by a
// single thread without needing to lock memory data structures.  This is
// important because the sync manager controls which blocks are needed and how
// the fetching should proceed.
func (sm *SyncManager) blockHandler() {
	ticker := time.NewTicker(syncPeerTickerInterval)
	defer ticker.Stop()
	requestTicker := time.NewTicker(requestCheckInterval)
	defer requestTicker.Stop()

out:
	for {
		sm.stopHandling()
		select {
		case <-ticker.C:
			sm.startHandling(false)
			sm.handleCheckSyncPeer()
		case <-requestTicker.C:
			sm.startHandling(false)
			sm.handleRequestTimeouts()
		case m := <-sm.msgChan:
			switch m.(type) {
			case *blockMsg, processBlockMsg, pauseMsg:
				sm.startHandling(true)
			default:
				sm.startHandling(false)
			}
			switch msg := m.(type) {
			case *newPeerMsg:
				sm.handleNewPeerMsg(msg.peer)
				if msg.reply != nil {
					msg.reply <- struct{}{}
				}

			case *txMsg:
				sm.handleTxMsg(msg)
				if msg.reply != nil {
					msg.reply <- struct{}{}
				}

			case *blockMsg:
				sm.handleBlockMsg(msg)
				if msg.reply != nil {
					msg.reply <- struct{}{}
				}

			case *blockErrorMsg:
				sm.handleBlockError(msg)

			case *notFoundMsg:
				sm.handleNotFoundMsg(msg)

			case *invMsg:
				sm.handleInvMsg(msg)

			case *headersMsg:
				sm.handleHeadersMsg(msg)

			case *donePeerMsg:
				sm.handleDonePeerMsg(msg.peer)
				if msg.reply != nil {
					msg.reply <- struct{}{}
				}

			case getSyncPeerMsg:
				var peerID int32

				if sm.syncPeer.Load() != nil {
					peerID = sm.syncPeer.Load().ID()
				}
				msg.reply <- peerID

			case getSyncHeightMsg:
				msg.reply <- sm.syncHeight()

			case processBlockMsg:
				sm.handleProcessBlockMsg(msg)

			case isCurrentMsg:
				msg.reply <- sm.current()

			case pauseMsg:
				// Tell the sender nothing runs now, and wait
				// until it unpauses the manager, or it stops.
				close(msg.paused)
				select {
				case <-msg.unpause:
				case <-sm.quit:
				}

			default:
				log.Warnf("Invalid message type in block "+
					"handler: %T", msg)
			}

		case <-sm.quit:
			break out
		}
	}

	// Answer the messages still queued, as the peers that queued them wait
	// for the answer.
cleanup:
	for {
		select {
		case m := <-sm.msgChan:
			var reply chan struct{}
			switch msg := m.(type) {
			case *newPeerMsg:
				reply = msg.reply
			case *txMsg:
				reply = msg.reply
			case *blockMsg:
				reply = msg.reply
			case *donePeerMsg:
				reply = msg.reply
			}
			if reply != nil {
				reply <- struct{}{}
			}
		default:
			break cleanup
		}
	}

	log.Debug("Block handler shutting down: flushing blockchain caches...")
	if err := sm.chain.FlushCachedState(blockchain.FlushRequired); err != nil {
		log.Errorf("Error while flushing blockchain caches: %v", err)
	}

	sm.wg.Done()
	log.Trace("Block handler done")
}

// handleBlockchainNotification handles notifications from blockchain.  It does
// things such as request orphan block parents and relay accepted blocks to
// connected peers.
func (sm *SyncManager) handleBlockchainNotification(notification *blockchain.Notification) {
	switch notification.Type {
	// A block has been accepted into the block chain.  Relay it to other
	// peers.
	case blockchain.NTBlockAccepted:
		// Don't relay if we are not current. Other peers that are
		// current should already know about it.
		if !sm.current() {
			return
		}

		block, ok := notification.Data.(*bchutil.Block)
		if !ok {
			log.Warnf("Chain accepted notification is not a block.")
			break
		}

		// A block on a parked chain is not announced, as in Bitcoin
		// Cash Node, since the node doesn't follow its chain.
		if sm.chain.IsOnParkedChain(block.Hash()) {
			break
		}

		// Generate the inventory vector and relay it.
		iv := wire.NewInvVect(wire.InvTypeBlock, block.Hash())
		sm.peerNotifier.RelayInventory(iv, block.MsgBlock())

	// A block has been connected to the main block chain.
	case blockchain.NTBlockConnected:
		block, ok := notification.Data.(*bchutil.Block)
		if !ok {
			log.Warnf("Chain connected notification is not a block.")
			break
		}

		// Remove all of the transactions (except the coinbase) in the
		// connected block from the transaction pool.  Secondly, remove any
		// transactions which are now double spends as a result of these
		// new transactions.  Finally, remove any transaction that is
		// no longer an orphan. Transactions which depend on a confirmed
		// transaction are NOT removed recursively because they are still
		// valid.  Parents go first: with a child gone and its parent still
		// in the pool, the pool would accept a double spend of the child.
		for _, tx := range parentsFirst(block.Transactions()[1:]) {
			sm.txMemPool.RemoveTransaction(tx, false)
			sm.txMemPool.RemoveDoubleSpends(tx)
			sm.txMemPool.RemoveOrphan(tx)
			sm.peerNotifier.TransactionConfirmed(tx)
			acceptedTxs := sm.txMemPool.ProcessOrphans(tx)
			sm.peerNotifier.AnnounceNewTransactions(acceptedTxs)
		}

		// Remove the transactions that have been in the pool too long.
		if n := sm.txMemPool.Expire(); n > 0 {
			log.Debugf("Expired %d transactions from the mempool", n)
		}

		// Register block with the fee estimator, if it exists.
		if sm.feeEstimator != nil {
			err := sm.feeEstimator.RegisterBlock(block)

			// If an error is somehow generated then the fee estimator
			// has entered an invalid state. Since it doesn't know how
			// to recover, create a new one.
			if err != nil {
				sm.feeEstimator = mempool.NewFeeEstimator(
					mempool.DefaultEstimateFeeMaxRollback,
					mempool.DefaultEstimateFeeMinRegisteredBlocks)
			}
		}

	// A block has been disconnected from the main block chain.
	case blockchain.NTBlockDisconnected:
		block, ok := notification.Data.(*bchutil.Block)
		if !ok {
			log.Warnf("Chain disconnected notification is not a block.")
			break
		}

		// Reinsert all of the transactions (except the coinbase) into
		// the transaction pool, parents first, as a child can come
		// before its parent in canonical order.  They are not new, which
		// exempts them from the minimum relay fee.  Each is taken out of
		// the orphan pool first: a confirmed transaction sent again once
		// its outputs are spent lands there, and the pool refuses a
		// transaction that is already an orphan.
		for _, tx := range parentsFirst(block.Transactions()[1:]) {
			sm.txMemPool.RemoveOrphan(tx)
			missing, _, err := sm.txMemPool.MaybeAcceptTransaction(tx,
				false)
			if err != nil || len(missing) > 0 {
				// Remove the transaction and all transactions
				// that depend on it if it wasn't accepted into
				// the transaction pool, whether it was refused
				// or a parent of it was.
				sm.txMemPool.RemoveTransaction(tx, true)
			}
		}

		// Rollback previous block recorded by the fee estimator.
		if sm.feeEstimator != nil {
			_ = sm.feeEstimator.Rollback(block.Hash())
		}

	// The rules for the next block changed, and the blocks that did it are
	// all connected or disconnected.  A transaction that can't be mined
	// any more would keep those that spend the same outputs out of the
	// memory pool.
	case blockchain.NTNextBlockRulesChanged:
		if n := sm.txMemPool.Recheck(); n > 0 {
			log.Infof("Removed %d transactions the next block can't "+
				"hold any more from the mempool", n)
		}
	}
}

// parentsFirst returns the transactions with each one after those it spends,
// keeping their order otherwise.  The transactions waiting for their parents
// are kept in a slice rather than on the goroutine's stack, as a chain of
// transactions can be as long as a block holds transactions.
func parentsFirst(txs []*bchutil.Tx) []*bchutil.Tx {
	index := make(map[chainhash.Hash]int, len(txs))
	for i, tx := range txs {
		index[*tx.Hash()] = i
	}
	seen := make([]bool, len(txs))
	sorted := make([]*bchutil.Tx, 0, len(txs))

	// Each waiting transaction is held with the next of its inputs to look
	// at.
	type waiting struct{ tx, in int }
	var stack []waiting
	for i := range txs {
		if seen[i] {
			continue
		}
		seen[i] = true
		stack = append(stack, waiting{tx: i})
		for len(stack) > 0 {
			top := &stack[len(stack)-1]
			txIns := txs[top.tx].MsgTx().TxIn
			if top.in == len(txIns) {
				sorted = append(sorted, txs[top.tx])
				stack = stack[:len(stack)-1]
				continue
			}
			prevHash := txIns[top.in].PreviousOutPoint.Hash
			top.in++
			if parent, ok := index[prevHash]; ok && !seen[parent] {
				seen[parent] = true
				stack = append(stack, waiting{tx: parent})
			}
		}
	}
	return sorted
}

// NewPeer informs the sync manager of a newly active peer.  A nil done
// channel is not signaled.
func (sm *SyncManager) NewPeer(peer *peerpkg.Peer, done chan struct{}) {
	// Ignore peer if not connected.
	if !peer.Connected() {
		return
	}

	// Ignore if we are shutting down.
	if sm.shutdown.Load() != 0 {
		if done != nil {
			done <- struct{}{}
		}
		return
	}
	select {
	case sm.msgChan <- &newPeerMsg{peer: peer, reply: done}:
	case <-sm.quit:
		if done != nil {
			done <- struct{}{}
		}
	}
}

// queue sends msg to the block handler, and returns false without sending it
// once the sync manager stops, as the block handler then takes no more.
func (sm *SyncManager) queue(msg interface{}) bool {
	select {
	case sm.msgChan <- msg:
		return true
	case <-sm.quit:
		return false
	}
}

// QueueTx adds the passed transaction message and peer to the block handling
// queue. Responds to the done channel argument after the tx message is
// processed.
func (sm *SyncManager) QueueTx(tx *bchutil.Tx, peer *peerpkg.Peer, done chan struct{}) {
	// Don't accept more transactions if we're shutting down.
	if sm.shutdown.Load() != 0 ||
		!sm.queue(&txMsg{tx: tx, peer: peer, reply: done}) {

		done <- struct{}{}
	}
}

// QueueBlock adds the passed block message and peer to the block handling
// queue. Responds to the done channel argument after the block message is
// processed.  The peer sent the block in a block message, so it is punished
// if the block is invalid, as by BCHN.
func (sm *SyncManager) QueueBlock(block *bchutil.Block, peer *peerpkg.Peer, done chan struct{}) {
	sm.queueBlock(&blockMsg{block: block, peer: peer, reply: done})
}

// QueueCompactBlock is QueueBlock for a block rebuilt from a compact block the
// peer sent.  BIP 152 lets a peer relay a compact block once it has checked
// only its header, so the peer is not punished if the block is invalid, as
// BCHN does not punish it (net_processing.cpp:3270-3274, 3368-3377).
func (sm *SyncManager) QueueCompactBlock(block *bchutil.Block, peer *peerpkg.Peer, done chan struct{}) {
	sm.queueBlock(&blockMsg{block: block, peer: peer, reply: done,
		compact: true})
}

// queueBlock adds msg to the block handling queue, or signals its done
// channel at once if the sync manager is shutting down.
func (sm *SyncManager) queueBlock(msg *blockMsg) {
	// Don't accept more blocks if we're shutting down.
	if sm.shutdown.Load() != 0 || !sm.queue(msg) {
		msg.reply <- struct{}{}
	}
}

// QueueBlockError adds the passed block message and peer to the block handling
// queue to remove the requested block for our queues.
func (sm *SyncManager) QueueBlockError(hash *chainhash.Hash, peer *peerpkg.Peer) {
	if sm.shutdown.Load() != 0 {
		return
	}
	sm.queue(&blockErrorMsg{hash: hash, peer: peer})
}

// QueueNotFound adds the passed notfound message and peer to the block
// handling queue.
func (sm *SyncManager) QueueNotFound(notFound *wire.MsgNotFound, peer *peerpkg.Peer) {
	if sm.shutdown.Load() != 0 {
		return
	}
	sm.queue(&notFoundMsg{notFound: notFound, peer: peer})
}

// QueueInv adds the passed inv message and peer to the block handling queue.
func (sm *SyncManager) QueueInv(inv *wire.MsgInv, peer *peerpkg.Peer) {
	// No channel handling here because peers do not need to block on inv
	// messages.
	if sm.shutdown.Load() != 0 {
		return
	}

	sm.queue(&invMsg{inv: inv, peer: peer})
}

// QueueHeaders adds the passed headers message and peer to the block handling
// queue.
func (sm *SyncManager) QueueHeaders(headers *wire.MsgHeaders, peer *peerpkg.Peer) {
	// No channel handling here because peers do not need to block on
	// headers messages.
	if sm.shutdown.Load() != 0 {
		return
	}

	sm.queue(&headersMsg{headers: headers, peer: peer})
}

// QueueCmpctHeader adds the header of a compact block the peer sent, which is
// not reconstructed, to the block handling queue, so the block's chain is
// fetched once it has more work than the tip.
func (sm *SyncManager) QueueCmpctHeader(header *wire.BlockHeader, peer *peerpkg.Peer) {
	if sm.shutdown.Load() != 0 {
		return
	}
	msg := wire.NewMsgHeaders()
	_ = msg.AddBlockHeader(header)
	sm.queue(&headersMsg{headers: msg, peer: peer, cmpct: true})
}

// DonePeer informs the blockmanager that a peer has disconnected.  A nil done
// channel is not signaled.
func (sm *SyncManager) DonePeer(peer *peerpkg.Peer, done chan struct{}) {
	// Ignore if we are shutting down.
	if sm.shutdown.Load() != 0 ||
		!sm.queue(&donePeerMsg{peer: peer, reply: done}) {

		if done != nil {
			done <- struct{}{}
		}
	}
}

// Start begins the core block handler which processes block and inv messages.
func (sm *SyncManager) Start() {
	// Already started?
	if sm.started.Add(1) != 1 {
		return
	}

	log.Trace("Starting sync manager")
	sm.wg.Add(1)
	go sm.blockHandler()
}

// Stop gracefully shuts down the sync manager by stopping all asynchronous
// handlers and waiting for them to finish.
func (sm *SyncManager) Stop() error {
	if sm.shutdown.Add(1) != 1 {
		log.Warnf("Sync manager is already in the process of " +
			"shutting down")
		return nil
	}

	log.Infof("Sync manager shutting down")
	close(sm.quit)
	sm.wg.Wait()
	return nil
}

// SyncPeerID returns the ID of the current sync peer, or 0 if there is none
// or the sync manager has stopped.
func (sm *SyncManager) SyncPeerID() int32 {
	// Buffered, so the block handler cannot block on the reply when this
	// gives up as the sync manager stops.
	reply := make(chan int32, 1)
	select {
	case sm.msgChan <- getSyncPeerMsg{reply: reply}:
	case <-sm.quit:
		return 0
	}
	select {
	case peerID := <-reply:
		return peerID
	case <-sm.quit:
		return 0
	}
}

// SyncHeight returns latest known block being synced to, or 0 if there is no
// sync peer or the sync manager has stopped.  The block handler answers it, as
// the sync peer is its own.
func (sm *SyncManager) SyncHeight() uint64 {
	// Buffered, so the block handler cannot block on the reply when this
	// gives up as the sync manager stops.
	reply := make(chan uint64, 1)
	select {
	case sm.msgChan <- getSyncHeightMsg{reply: reply}:
	case <-sm.quit:
		return 0
	}
	select {
	case height := <-reply:
		return height
	case <-sm.quit:
		return 0
	}
}

// ProcessBlock makes use of ProcessBlock on an internal instance of a block
// chain.  It returns errStopped once the sync manager has stopped.
func (sm *SyncManager) ProcessBlock(block *bchutil.Block, flags blockchain.BehaviorFlags) (bool, error) {
	// Buffered, so the block handler cannot block on the reply when this
	// gives up as the sync manager stops.
	reply := make(chan processBlockResponse, 1)
	select {
	case sm.msgChan <- processBlockMsg{block: block, flags: flags, reply: reply}:
	case <-sm.quit:
		return false, errStopped
	}
	select {
	case response := <-reply:
		return response.isOrphan, response.err
	case <-sm.quit:
		return false, errStopped
	}
}

// IsCurrent returns whether or not the sync manager believes it is synced with
// the connected peers.  It returns false once the sync manager has stopped.
func (sm *SyncManager) IsCurrent() bool {
	// Buffered, so the block handler cannot block on the reply when this
	// gives up as the sync manager stops.
	reply := make(chan bool, 1)
	select {
	case sm.msgChan <- isCurrentMsg{reply: reply}:
	case <-sm.quit:
		return false
	}
	select {
	case current := <-reply:
		return current
	case <-sm.quit:
		return false
	}
}

// Pause pauses the sync manager until the returned channel is closed.  It
// returns once the sync manager has paused, after what it was processing, so
// that nothing changes under the caller.  Once the sync manager has stopped,
// it returns without pausing it, as nothing is processed then.
//
// Note that while paused, all peer and block processing is halted.  The
// message sender should avoid pausing the sync manager for long durations.
func (sm *SyncManager) Pause() chan<- struct{} {
	c := make(chan struct{})
	paused := make(chan struct{})
	select {
	case sm.msgChan <- pauseMsg{paused, c}:
	case <-sm.quit:
		return c
	}
	select {
	case <-paused:
	case <-sm.quit:
	}
	return c
}

// New constructs a new SyncManager. Use Start to begin processing asynchronous
// block, tx, and inv updates.
func New(config *Config) (*SyncManager, error) {
	sm := SyncManager{
		peerNotifier:            config.PeerNotifier,
		chain:                   config.Chain,
		txMemPool:               config.TxMemPool,
		chainParams:             config.ChainParams,
		rejectedTxns:            make(map[chainhash.Hash]struct{}),
		requestedTxns:           make(map[chainhash.Hash]*txRequest),
		requestedBlocks:         make(map[chainhash.Hash]*peerpkg.Peer),
		validBlockRequests:      make(map[chainhash.Hash]struct{}),
		blockAnnouncers:         make(map[chainhash.Hash][]*peerpkg.Peer),
		peerStates:              make(map[*peerpkg.Peer]*peerSyncState),
		timeNow:                 time.Now,
		progressLogger:          newBlockProgressLogger("Processed", log),
		msgChan:                 make(chan interface{}, config.MaxPeers*3),
		headerList:              list.New(),
		quit:                    make(chan struct{}),
		feeEstimator:            config.FeeEstimator,
		minSyncPeerNetworkSpeed: config.MinSyncPeerNetworkSpeed,
		fastSyncMode:            config.FastSyncMode,
		regTestSyncAnyHost:      config.RegTestSyncAnyHost,
	}

	best := sm.chain.BestSnapshot()
	if !config.DisableCheckpoints {
		// Initialize the next checkpoint based on the current height.
		sm.nextCheckpoint = sm.findNextHeaderCheckpoint(best.Height)
		if sm.nextCheckpoint != nil {
			sm.resetHeaderState(&best.Hash, best.Height)
		}
	} else {
		log.Info("Checkpoints are disabled")
	}

	sm.chain.Subscribe(sm.handleBlockchainNotification)

	return &sm, nil
}
