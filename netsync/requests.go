// Copyright (c) 2026 The bchd developers
// Use of this source code is governed by an ISC
// license that can be found in the LICENSE file.

package netsync

import (
	"math"
	"slices"
	"sync/atomic"
	"time"

	"github.com/gcash/bchd/blockchain"
	"github.com/gcash/bchd/chaincfg/chainhash"
	peerpkg "github.com/gcash/bchd/peer"
	"github.com/gcash/bchd/wire"
)

const (
	// txRequestTimeout is how long a transaction requested from a peer is
	// waited for before it is requested from the next peer that announced
	// it.  It is BCHN's GETDATA_TX_INTERVAL.
	txRequestTimeout = time.Minute

	// maxPeerTxAnnouncements is the most transactions announced by a peer
	// that are tracked, whether requested from it or kept to request from
	// it if a request to another peer fails.  Its other announcements are
	// ignored.  It is BCHN's MAX_PEER_TX_ANNOUNCEMENTS.
	maxPeerTxAnnouncements = 2 * wire.MaxInvPerMsg

	// maxBlockAnnouncers is the most peers kept for a requested block,
	// besides the one it is requested from, to request it from if that
	// request fails.
	maxBlockAnnouncers = 8

	// requestCheckInterval is how often requests are checked for timeouts.
	requestCheckInterval = 5 * time.Second

	// slowHandling is how long the block handler takes for something other
	// than a block before it checks whether it waits for an RPC that
	// changes the chain or flushes its UTXO cache.
	slowHandling = time.Second
)

// txRequest is a request for a transaction from a peer.
type txRequest struct {
	peer   *peerpkg.Peer
	expiry time.Time

	// announcers are the other peers that announced the transaction, in
	// the order they announced it, to request it from if the request fails.
	announcers []*peerpkg.Peer
}

// txExpiry is the time a request for a transaction from a peer expires.  All
// requests have the same timeout, so these are queued in the order they
// expire.
type txExpiry struct {
	hash   chainhash.Hash
	peer   *peerpkg.Peer
	expiry time.Time
}

// getDataQueue collects the getdata messages for peers, so the requests made
// together go out in as few messages as possible.
type getDataQueue map[*peerpkg.Peer]*wire.MsgGetData

// add adds a request for the inventory to the peer's message, sending the
// message first when it is full.
func (q getDataQueue) add(peer *peerpkg.Peer, iv *wire.InvVect) {
	msg := q[peer]
	if msg == nil || len(msg.InvList) >= wire.MaxInvPerMsg {
		if msg != nil {
			peer.QueueMessage(msg, nil)
		}
		msg = wire.NewMsgGetData()
		q[peer] = msg
	}
	_ = msg.AddInvVect(iv)
}

// send sends the collected messages.
func (q getDataQueue) send() {
	for peer, msg := range q {
		if len(msg.InvList) > 0 {
			peer.QueueMessage(msg, nil)
		}
	}
}

// newPeerSyncState returns the state of a new peer.
func newPeerSyncState(syncCandidate bool) *peerSyncState {
	return &peerSyncState{
		syncCandidate:   syncCandidate,
		requestedTxns:   make(map[chainhash.Hash]struct{}),
		announcedTxns:   make(map[chainhash.Hash]struct{}),
		requestedBlocks: make(map[chainhash.Hash]struct{}),
		blocksInFlight:  make(map[chainhash.Hash]struct{}),
	}
}

// now returns the current time, from the clock a test set if there is one.
func (sm *SyncManager) now() time.Time {
	if sm.timeNow != nil {
		return sm.timeNow()
	}
	return time.Now()
}

// handling is what the block handler handles now.
type handling struct {
	since time.Time

	// blocks tells that blocks are processed, or that the sync manager is
	// paused, and chainChanged that an RPC changed the chain or flushed its
	// UTXO cache meanwhile.
	blocks       bool
	chainChanged atomic.Bool

	// stopped is the time of a UTXO cache flush the handler did while
	// handling something that otherwise counts, as a peer can't cause one.
	stopped time.Duration

	// slow looks for a change of the chain once this takes long.
	slow *time.Timer
}

// stopsClock returns whether downloadClock stands still meanwhile.
func (h *handling) stopsClock() bool {
	return h.blocks || h.chainChanged.Load()
}

// startHandling tells that the block handler starts to handle something, and
// whether that processes blocks, or nothing at all while paused, which stops
// downloadClock.  So does an RPC that changes the chain or flushes its UTXO
// cache, as the handler waits for the chain then: one under way already, or one
// found when this takes longer than slowHandling.  A peer can't cause one.
func (sm *SyncManager) startHandling(blocks bool) {
	h := &handling{since: sm.now(), blocks: blocks}
	if sm.chain.ChangeInProgress() {
		h.chainChanged.Store(true)
		if !sm.idleSince.IsZero() {
			sm.stoppedTime += h.since.Sub(sm.idleSince)
		}
	} else if !blocks {
		h.slow = time.AfterFunc(slowHandling, func() {
			if sm.chain.ChangeInProgress() {
				h.chainChanged.Store(true)
			}
		})
	}
	sm.handling = h
}

// countHandling has downloadClock count the time of the block being handled
// after all, as it was not worth stopping it for.
func (sm *SyncManager) countHandling() {
	if sm.handling != nil {
		sm.handling.blocks = false
	}
}

// stopClockDuring calls flush, which flushes the UTXO cache, with downloadClock
// standing still meanwhile.  How long a flush takes depends on the cache, not on
// what the peer sent, so a peer whose block the handler is processing when one
// is due can't use it to stretch the download timeouts, and the peers whose
// blocks wait for it don't lose their time.
func (sm *SyncManager) stopClockDuring(flush func()) {
	h := sm.handling
	if h == nil {
		flush()
		return
	}
	start := sm.now()
	flush()
	h.stopped += sm.now().Sub(start)
}

// stopHandling tells that the block handler waits for something to handle
// again, if it handled something.
func (sm *SyncManager) stopHandling() {
	h := sm.handling
	if h == nil {
		return
	}
	if h.slow != nil {
		h.slow.Stop()
	}
	now := sm.now()
	if h.stopsClock() {
		sm.stoppedTime += now.Sub(h.since)
	} else {
		sm.stoppedTime += h.stopped
	}
	sm.handling = nil
	sm.idleSince = now
}

// downloadClock returns the time block downloads are timed with, which stands
// still while the block handler processes blocks.  The blocks that arrive
// meanwhile wait for it, also those still unread behind another message of
// their peer, so a long flush of the UTXO cache or reorganization would
// otherwise use up the timeout of peers that delivered in time.  The time other
// messages take counts, so that peers can't stretch the timeouts with them.
func (sm *SyncManager) downloadClock() time.Time {
	now := sm.now()
	if h := sm.handling; h != nil && h.stopsClock() {
		now = h.since
	}
	return now.Add(-sm.stoppedTime)
}

// announceTx handles the peer's announcement of a transaction that is not in
// the memory pool.  It requests the transaction from the peer when no other
// peer is asked for it and the main chain does not have it, and otherwise
// keeps the peer to request it from if that request fails.  The main chain is
// asked last, as that reads the database.  It returns whether it requested the
// transaction.
func (sm *SyncManager) announceTx(peer *peerpkg.Peer, state *peerSyncState,
	hash *chainhash.Hash, q getDataQueue) bool {

	if len(state.requestedTxns)+len(state.announcedTxns) >=
		maxPeerTxAnnouncements {

		return false
	}
	req, ok := sm.requestedTxns[*hash]
	if !ok {
		confirmed, err := sm.txConfirmed(hash)
		if err != nil {
			log.Warnf("Unexpected failure when checking for existing "+
				"transaction %v during inv message processing: %v",
				hash, err)
			return false
		}
		if confirmed {
			return false
		}
		sm.requestTx(peer, state, hash, &txRequest{}, q)
		return true
	}
	if req.peer == peer {
		return false
	}
	if _, ok := state.announcedTxns[*hash]; ok {
		return false
	}
	if state.announcedTxns == nil {
		state.announcedTxns = make(map[chainhash.Hash]struct{})
	}
	state.announcedTxns[*hash] = struct{}{}
	req.announcers = append(req.announcers, peer)
	return false
}

// requestTx makes req the request for the transaction from the peer, and
// adds the request to q.
func (sm *SyncManager) requestTx(peer *peerpkg.Peer, state *peerSyncState,
	hash *chainhash.Hash, req *txRequest, q getDataQueue) {

	req.peer = peer
	req.expiry = sm.now().Add(txRequestTimeout)
	sm.requestedTxns[*hash] = req
	state.requestedTxns[*hash] = struct{}{}
	sm.txExpiries = append(sm.txExpiries, txExpiry{
		hash:   *hash,
		peer:   peer,
		expiry: req.expiry,
	})
	q.add(peer, wire.NewInvVect(wire.InvTypeTx, hash))
}

// retryTxRequest moves the request for the transaction to the next peer that
// announced it and is still connected, adding the request to q, or forgets it
// when there is none.
func (sm *SyncManager) retryTxRequest(hash *chainhash.Hash, q getDataQueue) {
	req, ok := sm.requestedTxns[*hash]
	if !ok {
		return
	}
	if state, ok := sm.peerStates[req.peer]; ok {
		delete(state.requestedTxns, *hash)
	}
	for len(req.announcers) > 0 {
		next := req.announcers[0]
		req.announcers = req.announcers[1:]
		state, ok := sm.peerStates[next]
		if !ok || !next.Connected() {
			continue
		}
		delete(state.announcedTxns, *hash)
		sm.requestTx(next, state, hash, req, q)
		return
	}
	delete(sm.requestedTxns, *hash)
}

// forgetTxRequest forgets the request for the transaction and the peers that
// announced it.
func (sm *SyncManager) forgetTxRequest(hash *chainhash.Hash) {
	req, ok := sm.requestedTxns[*hash]
	if !ok {
		return
	}
	delete(sm.requestedTxns, *hash)
	if state, ok := sm.peerStates[req.peer]; ok {
		delete(state.requestedTxns, *hash)
	}
	for _, peer := range req.announcers {
		if state, ok := sm.peerStates[peer]; ok {
			delete(state.announcedTxns, *hash)
		}
	}
}

// requestBlock records the request for the block from the peer, which the
// caller sends.  The peer may then send the block.  validHeader says whether
// the block's header was validated, as headers-first sync validates them.
func (sm *SyncManager) requestBlock(peer *peerpkg.Peer, state *peerSyncState,
	hash *chainhash.Hash, validHeader bool) {

	if requester, ok := sm.requestedBlocks[*hash]; ok {
		if requester == peer {
			return
		}
		sm.endBlockRequest(hash)
	}
	if len(state.blocksInFlight) == 0 {
		state.downloadingSince = sm.downloadClock()
	}
	state.blocksInFlight[*hash] = struct{}{}
	if validHeader {
		state.validBlocksInFlight++
		sm.validBlockRequests[*hash] = struct{}{}
	}
	sm.requestedBlocks[*hash] = peer
	state.requestedBlocks[*hash] = struct{}{}
}

// endBlockRequest stops waiting for the block from the peer it was requested
// from, which may still send it, and forgets the peers that announced it.  The
// peer's download timer restarts.
func (sm *SyncManager) endBlockRequest(hash *chainhash.Hash) {
	peer, ok := sm.requestedBlocks[*hash]
	if !ok {
		return
	}
	_, valid := sm.validBlockRequests[*hash]
	delete(sm.requestedBlocks, *hash)
	delete(sm.validBlockRequests, *hash)
	delete(sm.blockAnnouncers, *hash)
	state, ok := sm.peerStates[peer]
	if !ok {
		return
	}
	if valid && state.validBlocksInFlight > 0 {
		state.validBlocksInFlight--
	}
	if _, ok := state.blocksInFlight[*hash]; ok {
		delete(state.blocksInFlight, *hash)
		state.downloadingSince = sm.downloadClock()
	}
}

// addBlockAnnouncer keeps the peer to request the block from if the request
// to another peer fails, unless enough connected peers are kept already.
func (sm *SyncManager) addBlockAnnouncer(peer *peerpkg.Peer,
	hash *chainhash.Hash) {

	announcers := sm.blockAnnouncers[*hash]
	if slices.Contains(announcers, peer) {
		return
	}
	announcers = slices.DeleteFunc(announcers, func(p *peerpkg.Peer) bool {
		_, ok := sm.peerStates[p]
		return !ok
	})
	if len(announcers) < maxBlockAnnouncers {
		announcers = append(announcers, peer)
	}
	sm.blockAnnouncers[*hash] = announcers
}

// retryBlockRequest moves the request for the block to the next peer that
// announced it and is still connected, adding the request to q, or ends it
// when there is none.
func (sm *SyncManager) retryBlockRequest(hash *chainhash.Hash,
	q getDataQueue) {

	announcers := sm.blockAnnouncers[*hash]
	_, valid := sm.validBlockRequests[*hash]
	sm.endBlockRequest(hash)
	for i, next := range announcers {
		state, ok := sm.peerStates[next]
		if !ok || !next.Connected() {
			continue
		}
		sm.requestBlock(next, state, hash, valid)
		if rest := announcers[i+1:]; len(rest) > 0 {
			sm.blockAnnouncers[*hash] = rest
		}
		iv := wire.NewInvVect(wire.InvTypeBlock, hash)
		if sm.current() && next.ProtocolVersion() >= wire.BIP0152Version {
			iv.Type = wire.InvTypeCmpctBlock
		}
		q.add(next, iv)
		return
	}
}

// blockTimeout returns how long a peer may go without delivering a block it
// was asked for, with the passed target interval, while the passed number of
// other peers are asked for blocks whose headers were validated: the interval,
// and half of it more for each of them.  Only blocks with validated headers
// count, so that peers announcing blocks that do not exist cannot stretch the
// timeout.
func blockTimeout(interval time.Duration, others int) time.Duration {
	return interval * time.Duration(2+others) / 2
}

// inFlightInterval returns the target interval of the oldest block still
// waited for from the peer, the one with the fewest ticks.  When the headers of
// all of them are unknown it is that of a 10-minute block, as in BCHN.
func (sm *SyncManager) inFlightInterval(peer *peerpkg.Peer,
	state *peerSyncState) time.Duration {

	oldest := blockchain.BlockTicks{Ticks: math.MaxInt64}
	for hash := range state.blocksInFlight {
		ticks, err := sm.chain.BlockTicksByHash(&hash)
		if err == nil && ticks.Ticks < oldest.Ticks {
			oldest = ticks
		}
	}
	if oldest.Interval == 0 {
		oldest.Interval = blockchain.LegacyBlockInterval
	}
	return time.Duration(oldest.Interval) * time.Second
}

// handleRequestTimeouts requests the transactions whose requests expired from
// the next peers that announced them, and disconnects the peers that have
// gone too long without delivering a block they were asked for, as BCHN does,
// not counting the time the block handler processed blocks.
// Their blocks are requested from other peers that announced them once the
// peers are done.
func (sm *SyncManager) handleRequestTimeouts() {
	now := sm.now()
	q := make(getDataQueue)
	for len(sm.txExpiries) > 0 && !sm.txExpiries[0].expiry.After(now) {
		e := sm.txExpiries[0]
		sm.txExpiries = sm.txExpiries[1:]
		req, ok := sm.requestedTxns[e.hash]
		if ok && req.peer == e.peer && req.expiry.Equal(e.expiry) {
			sm.retryTxRequest(&e.hash, q)
		}
	}
	q.send()

	downloadNow := sm.downloadClock()
	validDownloads := 0
	for _, state := range sm.peerStates {
		if state.validBlocksInFlight > 0 {
			validDownloads++
		}
	}
	for peer, state := range sm.peerStates {
		if len(state.blocksInFlight) == 0 || !peer.Connected() {
			continue
		}
		others := validDownloads
		if state.validBlocksInFlight > 0 {
			others--
		}
		timeout := blockTimeout(sm.inFlightInterval(peer, state), others)
		if downloadNow.Sub(state.downloadingSince) > timeout {
			log.Infof("Timeout downloading blocks from peer %s -- "+
				"disconnecting", peer)
			peer.Disconnect()
		}
	}
}
