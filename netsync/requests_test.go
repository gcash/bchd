// Copyright (c) 2026 The bchd developers
// Use of this source code is governed by an ISC
// license that can be found in the LICENSE file.

package netsync

import (
	"fmt"
	"net"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gcash/bchd/blockchain"
	"github.com/gcash/bchd/chaincfg"
	"github.com/gcash/bchd/chaincfg/chainhash"
	"github.com/gcash/bchd/database"
	"github.com/gcash/bchd/mempool"
	peerpkg "github.com/gcash/bchd/peer"
	"github.com/gcash/bchd/wire"
	"github.com/gcash/bchutil"
)

// viewCountingDB counts the read transactions run on it, and calls onView, if
// set, before each, and onUpdate, if set, before each write transaction.
type viewCountingDB struct {
	database.DB
	views    atomic.Int64
	onView   func()
	onUpdate func()
}

func (db *viewCountingDB) View(fn func(database.Tx) error) error {
	db.views.Add(1)
	if db.onView != nil {
		db.onView()
	}
	return db.DB.View(fn)
}

func (db *viewCountingDB) Update(fn func(database.Tx) error) error {
	if db.onUpdate != nil {
		db.onUpdate()
	}
	return db.DB.Update(fn)
}

// shiftedTime is the chain's time source, ahead by the shift.
type shiftedTime struct {
	blockchain.MedianTimeSource
	shift atomic.Int64
}

func (s *shiftedTime) AdjustedTime() time.Time {
	return s.MedianTimeSource.AdjustedTime().Add(
		time.Duration(s.shift.Load()))
}

// requestTestHarness is a sync manager whose regression test chain is
// current, so it requests what any peer announces, with peers whose getdata,
// getheaders and getblocks messages are recorded, as are the ban score
// increases the sync manager asks for.  The reads of the chain's database are
// counted.
type requestTestHarness struct {
	t      *testing.T
	sm     *SyncManager
	db     *viewCountingDB
	params *chaincfg.Params
	tip    *wire.MsgBlock
	clock  time.Time

	chainTime *shiftedTime

	mtx        sync.Mutex
	got        map[*peerpkg.Peer][]*wire.InvVect
	gotHeaders map[*peerpkg.Peer][]*wire.MsgGetHeaders
	gotBlocks  map[*peerpkg.Peer][]*wire.MsgGetBlocks
	punished   []string
}

// scoreRecorder is a PeerNotifier that records the ban score increases asked
// for in its harness.
type scoreRecorder struct {
	nopNotifier
	h *requestTestHarness
}

// Misbehaving records the increase.
func (r scoreRecorder) Misbehaving(_ *peerpkg.Peer, score uint32, reason string) {
	r.h.mtx.Lock()
	r.h.punished = append(r.h.punished, fmt.Sprintf("%d %s", score, reason))
	r.h.mtx.Unlock()
}

// upgrade2027Never is an upgrade 2027 activation time that no test chain
// reaches.
const upgrade2027Never = 1<<48 - 1

// newRequestTestHarness returns a request test harness whose chain never
// activates the upgrade to 1-minute blocks.
func newRequestTestHarness(t *testing.T) *requestTestHarness {
	t.Helper()
	return newUpgradeRequestTestHarness(t, upgrade2027Never)
}

// newUpgradeRequestTestHarness returns a request test harness whose chain
// activates the upgrade to 1-minute blocks at the passed time.
func newUpgradeRequestTestHarness(t *testing.T,
	activation uint64) *requestTestHarness {

	t.Helper()

	params := chaincfg.RegressionNetParams
	params.Upgrade2027ActivationTime = activation
	created, err := database.Create("ffldb", t.TempDir(), params.Net)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { created.Close() })
	db := &viewCountingDB{DB: created}
	chainTime := &shiftedTime{MedianTimeSource: blockchain.NewMedianTime()}
	chain, err := blockchain.New(&blockchain.Config{
		DB:                 db,
		ChainParams:        &params,
		TimeSource:         chainTime,
		ExcessiveBlockSize: 32000000,
		UtxoCacheMaxSize:   1 << 20,
	})
	if err != nil {
		t.Fatal(err)
	}

	// A block with the current time makes the chain current.
	tip := mineBlock(t, &params, params.GenesisBlock, 1, 0).MsgBlock()
	tip.Header.Timestamp = time.Unix(time.Now().Unix(), 0)
	solveBlock(tip)
	_, _, err = chain.ProcessBlock(bchutil.NewBlock(tip), blockchain.BFNone)
	if err != nil {
		t.Fatal(err)
	}

	sm, err := New(&Config{
		Chain:       chain,
		ChainParams: &params,
		TxMemPool: mempool.New(&mempool.Config{
			ChainParams:  &params,
			BestSnapshot: testBestState(1),
		}),
		PeerNotifier: nopNotifier{},
		MaxPeers:     8,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !sm.current() {
		t.Fatal("sync manager is not current")
	}
	h := &requestTestHarness{
		t:      t,
		sm:     sm,
		db:     db,
		params: &params,
		tip:    tip,
		clock:  time.Now(),
		got:    make(map[*peerpkg.Peer][]*wire.InvVect),

		chainTime:  chainTime,
		gotHeaders: make(map[*peerpkg.Peer][]*wire.MsgGetHeaders),
		gotBlocks:  make(map[*peerpkg.Peer][]*wire.MsgGetBlocks),
	}
	sm.timeNow = func() time.Time { return h.clock }
	sm.peerNotifier = scoreRecorder{h: h}
	return h
}

// advance moves the sync manager's clock forward and checks its requests for
// timeouts.
func (h *requestTestHarness) advance(d time.Duration) {
	h.clock = h.clock.Add(d)
	h.sm.handleRequestTimeouts()
}

// solveBlock sets the nonce of the block so that its hash meets its target.
func solveBlock(block *wire.MsgBlock) {
	target := blockchain.CompactToBig(block.Header.Bits)
	for {
		hash := block.Header.BlockHash()
		if blockchain.HashToBig(&hash).Cmp(target) <= 0 {
			return
		}
		block.Header.Nonce++
	}
}

// peer returns a peer of the sync manager, a full node whose handshake has
// completed, and records the getdata, getheaders and getblocks messages the
// sync manager sends it.
func (h *requestTestHarness) peer(index byte) *peerpkg.Peer {
	h.t.Helper()
	return h.peerWithServices(index, wire.SFNodeNetwork)
}

// peerWithServices returns a peer as peer does, which offers the services.
func (h *requestTestHarness) peerWithServices(index byte,
	services wire.ServiceFlag) *peerpkg.Peer {

	t := h.t
	t.Helper()

	conn, remoteConn := net.Pipe()
	local := peerpkg.NewInboundPeer(&peerpkg.Config{
		ChainParams:            h.params,
		TstAllowSelfConnection: true,
	})
	remote, err := peerpkg.NewOutboundPeer(&peerpkg.Config{
		ChainParams:            h.params,
		Services:               services,
		TstAllowSelfConnection: true,
		Listeners: peerpkg.MessageListeners{
			OnGetData: func(_ *peerpkg.Peer, msg *wire.MsgGetData) {
				h.mtx.Lock()
				h.got[local] = append(h.got[local], msg.InvList...)
				h.mtx.Unlock()
			},
			OnGetHeaders: func(_ *peerpkg.Peer, msg *wire.MsgGetHeaders) {
				h.mtx.Lock()
				h.gotHeaders[local] = append(h.gotHeaders[local], msg)
				h.mtx.Unlock()
			},
			OnGetBlocks: func(_ *peerpkg.Peer, msg *wire.MsgGetBlocks) {
				h.mtx.Lock()
				h.gotBlocks[local] = append(h.gotBlocks[local], msg)
				h.mtx.Unlock()
			},
		},
	}, fmt.Sprintf("10.0.0.%d:18444", index))
	if err != nil {
		t.Fatal(err)
	}
	local.AssociateConnection(tcpConn{conn})
	remote.AssociateConnection(tcpConn{remoteConn})
	t.Cleanup(func() {
		local.Disconnect()
		remote.Disconnect()
	})
	deadline := time.Now().Add(5 * time.Second)
	for !local.VerAckReceived() || !remote.VerAckReceived() {
		if time.Now().After(deadline) {
			t.Fatal("handshake did not complete")
		}
		time.Sleep(10 * time.Millisecond)
	}

	h.sm.peerStates[local] = newPeerSyncState(false)
	return local
}

// inv has the peer announce the passed inventory.
func (h *requestTestHarness) inv(p *peerpkg.Peer, typ wire.InvType,
	hashes ...chainhash.Hash) {

	h.t.Helper()

	msg := wire.NewMsgInv()
	for i := range hashes {
		if err := msg.AddInvVect(wire.NewInvVect(typ, &hashes[i])); err != nil {
			h.t.Fatal(err)
		}
	}
	h.sm.handleInvMsg(&invMsg{inv: msg, peer: p})
}

// announce has the peer send the headers in a headers message.
func (h *requestTestHarness) announce(p *peerpkg.Peer,
	headers ...*wire.BlockHeader) {

	h.t.Helper()
	h.sm.handleHeadersMsg(&headersMsg{headers: headersMessage(h.t, headers),
		peer: p})
}

// tipBlock returns a block on the tip, which differs for each extra.
func (h *requestTestHarness) tipBlock(extra int64) *bchutil.Block {
	h.t.Helper()
	return mineBlock(h.t, h.params, h.tip, 2, extra)
}

// waitGetHeaders fails the test unless the sync manager asks the peer for the
// headers up to stop within a few seconds, and returns the request.
func (h *requestTestHarness) waitGetHeaders(p *peerpkg.Peer,
	stop chainhash.Hash) *wire.MsgGetHeaders {

	h.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		h.mtx.Lock()
		for _, msg := range h.gotHeaders[p] {
			if msg.HashStop == stop {
				h.mtx.Unlock()
				return msg
			}
		}
		h.mtx.Unlock()
		time.Sleep(10 * time.Millisecond)
	}
	h.t.Fatalf("headers up to %v were not requested from peer %v", stop, p)
	return nil
}

// scores returns the ban score increases asked for so far.
func (h *requestTestHarness) scores() []string {
	h.mtx.Lock()
	defer h.mtx.Unlock()
	return slices.Clone(h.punished)
}

// notFound has the peer report that it does not have the passed inventory.
func (h *requestTestHarness) notFound(p *peerpkg.Peer, typ wire.InvType,
	hash chainhash.Hash) {

	h.t.Helper()

	msg := wire.NewMsgNotFound()
	if err := msg.AddInvVect(wire.NewInvVect(typ, &hash)); err != nil {
		h.t.Fatal(err)
	}
	h.sm.handleNotFoundMsg(&notFoundMsg{notFound: msg, peer: p})
}

// waitGetData fails the test unless the sync manager asks the peer for the
// passed inventory within a few seconds.
func (h *requestTestHarness) waitGetData(p *peerpkg.Peer, typ wire.InvType,
	hash chainhash.Hash) {

	h.t.Helper()

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		h.mtx.Lock()
		for _, iv := range h.got[p] {
			if iv.Type == typ && iv.Hash == hash {
				h.mtx.Unlock()
				return
			}
		}
		h.mtx.Unlock()
		time.Sleep(10 * time.Millisecond)
	}
	h.t.Fatalf("%v %v was not requested from peer %v", typ, hash, p)
}

// requestedTxFrom fails the test unless the transaction is requested from the
// peer, and from it alone.
func (h *requestTestHarness) requestedTxFrom(p *peerpkg.Peer,
	hash chainhash.Hash) {

	h.t.Helper()

	for peer, state := range h.sm.peerStates {
		_, ok := state.requestedTxns[hash]
		if ok != (peer == p) {
			h.t.Fatalf("transaction %v requested from peer %v: %v", hash,
				peer, ok)
		}
	}
}

// TestTxNotFoundRequestsNextAnnouncer ensures a transaction the peer it was
// requested from reports it does not have is requested at once from another
// peer that announced it, with a timeout of its own.  A peer that was not
// asked cannot move the request, and the peer asked is not asked again for
// announcing it again.
func TestTxNotFoundRequestsNextAnnouncer(t *testing.T) {
	h := newRequestTestHarness(t)
	a, b := h.peer(1), h.peer(2)
	hash := chainhash.Hash{0xaa}

	h.inv(a, wire.InvTypeTx, hash)
	h.waitGetData(a, wire.InvTypeTx, hash)
	h.inv(a, wire.InvTypeTx, hash)
	h.inv(b, wire.InvTypeTx, hash)
	h.notFound(b, wire.InvTypeTx, hash)
	h.requestedTxFrom(a, hash)

	h.advance(txRequestTimeout / 2)
	h.notFound(a, wire.InvTypeTx, hash)
	h.waitGetData(b, wire.InvTypeTx, hash)
	h.requestedTxFrom(b, hash)

	// The request to a would have expired by now.
	h.advance(txRequestTimeout/2 + time.Second)
	h.requestedTxFrom(b, hash)
	h.advance(txRequestTimeout / 2)
	h.requestedTxFrom(nil, hash)
}

// TestTxNotFoundForgetsRequest ensures a transaction a peer reports it does
// not have, and no other peer announced, is requested from the next peer that
// announces it.
func TestTxNotFoundForgetsRequest(t *testing.T) {
	h := newRequestTestHarness(t)
	a, c := h.peer(1), h.peer(3)
	hash := chainhash.Hash{0xaa}

	h.inv(a, wire.InvTypeTx, hash)
	h.notFound(a, wire.InvTypeTx, hash)
	h.inv(c, wire.InvTypeTx, hash)
	h.waitGetData(c, wire.InvTypeTx, hash)
	h.requestedTxFrom(c, hash)
}

// TestDonePeerRequestsNextAnnouncer ensures the transactions and blocks
// requested from a peer that disconnects are requested from another peer that
// announced them.
func TestDonePeerRequestsNextAnnouncer(t *testing.T) {
	h := newRequestTestHarness(t)
	a, b := h.peer(1), h.peer(2)
	header := &h.tipBlock(0).MsgBlock().Header
	tx, block := chainhash.Hash{0xaa}, header.BlockHash()

	h.inv(a, wire.InvTypeTx, tx)
	h.announce(a, header)
	h.inv(b, wire.InvTypeTx, tx)
	h.inv(b, wire.InvTypeBlock, block)

	h.sm.handleDonePeerMsg(a)
	h.waitGetData(b, wire.InvTypeTx, tx)
	h.waitGetData(b, wire.InvTypeCmpctBlock, block)
	h.requestedTxFrom(b, tx)
	if _, ok := h.sm.peerStates[b].requestedBlocks[block]; !ok {
		t.Fatal("block is not requested from the other announcer")
	}
}

// TestTxFromOtherPeerForgetsRequest ensures a transaction that arrives from
// another peer than the one it was requested from is no longer requested from
// either.
func TestTxFromOtherPeerForgetsRequest(t *testing.T) {
	h := newRequestTestHarness(t)
	a, b := h.peer(1), h.peer(2)

	// A transaction without inputs is rejected.
	tx := wire.NewMsgTx(1)
	tx.AddTxOut(wire.NewTxOut(1, []byte{0x51}, wire.TokenData{}))
	btx := bchutil.NewTx(tx)

	h.inv(a, wire.InvTypeTx, *btx.Hash())
	h.inv(b, wire.InvTypeTx, *btx.Hash())
	h.sm.handleTxMsg(&txMsg{tx: btx, peer: b})
	h.requestedTxFrom(nil, *btx.Hash())
}

// TestPeerTxAnnouncementsCapped ensures no more transactions announced by a
// peer are tracked than BCHN tracks, twice the most an inv message holds.
func TestPeerTxAnnouncementsCapped(t *testing.T) {
	h := newRequestTestHarness(t)
	a, b := h.peer(1), h.peer(2)
	const limit = 2 * wire.MaxInvPerMsg

	// The first half are requested from b, so a only announced them.
	hashes := make([]chainhash.Hash, limit+1)
	for i := range hashes {
		hashes[i] = chainhash.Hash{byte(i), byte(i >> 8), byte(i >> 16), 1}
	}
	half := hashes[:wire.MaxInvPerMsg]
	h.inv(b, wire.InvTypeTx, half...)
	h.inv(a, wire.InvTypeTx, half...)
	h.inv(a, wire.InvTypeTx, hashes[wire.MaxInvPerMsg:limit]...)
	h.inv(a, wire.InvTypeTx, hashes[limit])

	if n := len(h.sm.peerStates[a].requestedTxns); n != limit-wire.MaxInvPerMsg {
		t.Fatalf("%d transactions requested from the peer, want %d", n,
			limit-wire.MaxInvPerMsg)
	}
	if _, ok := h.sm.peerStates[a].requestedTxns[hashes[limit]]; ok {
		t.Fatal("transaction over the cap was requested")
	}
}

// TestTxAnnouncementsLeaveUtxoCache ensures announcements of unknown
// transactions do not fill the UTXO cache with misses.
func TestTxAnnouncementsLeaveUtxoCache(t *testing.T) {
	h := newRequestTestHarness(t)
	a := h.peer(1)
	hashes := make([]chainhash.Hash, 100)
	for i := range hashes {
		hashes[i] = chainhash.Hash{byte(i), 2}
	}

	before := h.sm.chain.CachedStateSize()
	h.inv(a, wire.InvTypeTx, hashes...)
	if after := h.sm.chain.CachedStateSize(); after != before {
		t.Fatalf("UTXO cache grew from %d to %d bytes", before, after)
	}
}

// TestTxAnnouncementsReadUtxoSetForRequests ensures the UTXO set is read for
// an announced transaction only when it is about to be requested: not when it
// is requested from another peer already, was rejected, or is announced by a
// peer that has as many transactions tracked as it may.
func TestTxAnnouncementsReadUtxoSetForRequests(t *testing.T) {
	h := newRequestTestHarness(t)
	a, b, c := h.peer(1), h.peer(2), h.peer(3)
	requested, rejected, overCap := chainhash.Hash{0xaa}, chainhash.Hash{0xbb},
		chainhash.Hash{0xcc}
	h.sm.rejectedTxns[rejected] = struct{}{}
	for i := range maxPeerTxAnnouncements {
		hash := chainhash.Hash{byte(i), byte(i >> 8), byte(i >> 16), 3}
		h.sm.peerStates[c].requestedTxns[hash] = struct{}{}
	}

	steps := []struct {
		peer  *peerpkg.Peer
		hash  chainhash.Hash
		reads int64
	}{
		{a, requested, 2}, // the first two outputs
		{b, requested, 0},
		{a, rejected, 0},
		{c, overCap, 0},
	}
	for i, step := range steps {
		before := h.db.views.Load()
		h.inv(step.peer, wire.InvTypeTx, step.hash)
		if n := h.db.views.Load() - before; n != step.reads {
			t.Fatalf("step %d: %d reads of the UTXO set, want %d", i, n,
				step.reads)
		}
	}
	h.requestedTxFrom(a, requested)
}

// TestConfirmedTxNotRequested ensures an announced transaction whose first
// output is in the UTXO set is not requested, whether or not the output is in
// the UTXO cache.
func TestConfirmedTxNotRequested(t *testing.T) {
	h := newRequestTestHarness(t)
	a := h.peer(1)
	coinbase := h.tip.Transactions[0].TxHash()

	h.inv(a, wire.InvTypeTx, coinbase)
	err := h.sm.chain.FlushCachedState(blockchain.FlushRequired)
	if err != nil {
		t.Fatal(err)
	}
	h.inv(a, wire.InvTypeTx, coinbase)
	if _, ok := h.sm.requestedTxns[coinbase]; ok {
		t.Fatal("confirmed transaction was requested")
	}
}

// TestBlockNotFoundRequestsNextAnnouncer ensures a block a peer reports it
// does not have is requested at once from the next peer that announced it,
// and not again from the peer asked for announcing it again.
func TestBlockNotFoundRequestsNextAnnouncer(t *testing.T) {
	h := newRequestTestHarness(t)
	a, b, c := h.peer(1), h.peer(2), h.peer(3)
	header := &h.tipBlock(0).MsgBlock().Header
	block := header.BlockHash()

	h.announce(a, header)
	h.waitGetData(a, wire.InvTypeCmpctBlock, block)
	h.inv(a, wire.InvTypeBlock, block)
	h.inv(b, wire.InvTypeBlock, block)
	h.inv(c, wire.InvTypeBlock, block)

	for _, next := range []*peerpkg.Peer{b, c} {
		h.notFound(h.sm.requestedBlocks[block], wire.InvTypeCmpctBlock, block)
		h.waitGetData(next, wire.InvTypeCmpctBlock, block)
		if h.sm.requestedBlocks[block] != next {
			t.Fatal("block is not requested from the next announcer")
		}
	}
}

// TestRetrySkipsDisconnectedPeer ensures a transaction or block is not
// requested from a peer that announced it and has disconnected, though the
// sync manager has not heard it is done yet.
func TestRetrySkipsDisconnectedPeer(t *testing.T) {
	h := newRequestTestHarness(t)
	a, b, c := h.peer(1), h.peer(2), h.peer(3)
	header := &h.tipBlock(0).MsgBlock().Header
	tx, block := chainhash.Hash{0xaa}, header.BlockHash()
	for _, p := range []*peerpkg.Peer{a, b, c} {
		h.inv(p, wire.InvTypeTx, tx)
		h.announce(p, header)
	}
	b.Disconnect()
	if !isDisconnected(b) {
		t.Fatal("peer did not disconnect")
	}

	h.notFound(a, wire.InvTypeTx, tx)
	h.notFound(a, wire.InvTypeCmpctBlock, block)
	h.requestedTxFrom(c, tx)
	if h.sm.requestedBlocks[block] != c {
		t.Fatal("block is not requested from the connected announcer")
	}
}

// TestBlockAnnouncersCapped ensures no more peers are kept to request a block
// from than maxBlockAnnouncers, besides the one it is requested from, and
// that peers that are gone make room for others.
func TestBlockAnnouncersCapped(t *testing.T) {
	h := newRequestTestHarness(t)
	header := &h.tipBlock(0).MsgBlock().Header
	block := header.BlockHash()
	h.announce(h.peer(1), header)

	var announcers []*peerpkg.Peer
	for i := range maxBlockAnnouncers + 1 {
		p := h.peer(byte(10 + i))
		h.inv(p, wire.InvTypeBlock, block)
		announcers = append(announcers, p)
	}
	if n := len(h.sm.blockAnnouncers[block]); n != maxBlockAnnouncers {
		t.Fatalf("%d announcers kept, want %d", n, maxBlockAnnouncers)
	}

	h.sm.handleDonePeerMsg(announcers[0])
	h.inv(announcers[maxBlockAnnouncers], wire.InvTypeBlock, block)
	got := h.sm.blockAnnouncers[block]
	if len(got) != maxBlockAnnouncers ||
		got[len(got)-1] != announcers[maxBlockAnnouncers] {

		t.Fatal("a peer that is gone did not make room for another")
	}
}

// TestStartSyncEndsBlockDownloads ensures the blocks a new sync forgets are no
// longer waited for, so their peers are not disconnected for them.
func TestStartSyncEndsBlockDownloads(t *testing.T) {
	h := newRequestTestHarness(t)
	a, syncPeer := h.peer(1), h.peer(2)
	h.announce(a, &h.tipBlock(0).MsgBlock().Header)
	h.sm.requestBlock(a, h.sm.peerStates[a], &chainhash.Hash{0xcc}, true)

	h.sm.peerStates[syncPeer].syncCandidate = true
	syncPeer.UpdateLastBlockHeight(10)
	h.sm.startSync()
	if h.sm.syncPeer.Load() != syncPeer {
		t.Fatal("sync did not start")
	}
	if n := h.sm.peerStates[a].validBlocksInFlight; n != 0 {
		t.Fatalf("%d validated blocks in flight after the sync started", n)
	}
	h.advance(2 * h.params.TargetTimePerBlock)
	if isDisconnected(a) {
		t.Fatal("peer disconnected for a block the sync forgot")
	}
}

// TestTxRequestExpires ensures a transaction a peer does not send within a
// minute of its request is requested from the next peer that announced it,
// and forgotten when no peer is left to ask.
func TestTxRequestExpires(t *testing.T) {
	h := newRequestTestHarness(t)
	a, b := h.peer(1), h.peer(2)
	hash := chainhash.Hash{0xaa}

	h.inv(a, wire.InvTypeTx, hash)
	h.inv(b, wire.InvTypeTx, hash)
	h.advance(txRequestTimeout - time.Second)
	h.requestedTxFrom(a, hash)

	h.advance(time.Second)
	h.waitGetData(b, wire.InvTypeTx, hash)
	h.requestedTxFrom(b, hash)

	h.advance(txRequestTimeout)
	h.requestedTxFrom(nil, hash)
	if _, ok := h.sm.requestedTxns[hash]; ok {
		t.Fatal("transaction is still requested")
	}
}

// TestBlockDownloadTimeout ensures a peer that does not deliver a block it
// was asked for within a block interval is disconnected, though another peer
// is asked for a block whose header was not validated, and the block is
// requested from another peer that announced it once the peer is done.
func TestBlockDownloadTimeout(t *testing.T) {
	h := newRequestTestHarness(t)
	a, b, d := h.peer(1), h.peer(2), h.peer(4)
	header := &h.tipBlock(0).MsgBlock().Header
	block := header.BlockHash()

	h.announce(a, header)
	h.inv(b, wire.InvTypeBlock, block)
	h.sm.requestBlock(d, h.sm.peerStates[d], &chainhash.Hash{0xdd}, false)
	h.advance(h.params.TargetTimePerBlock - time.Second)
	if isDisconnected(a) {
		t.Fatal("peer disconnected before a block interval")
	}
	h.advance(2 * time.Second)
	if !isDisconnected(a) {
		t.Fatal("peer still connected after the timeout")
	}

	h.sm.handleDonePeerMsg(a)
	h.waitGetData(b, wire.InvTypeCmpctBlock, block)
}

// TestBlockDownloadTimeoutValidatedPeers ensures each other peer downloading
// blocks whose headers were validated adds half a block interval to the
// timeout, as in BCHN.
func TestBlockDownloadTimeoutValidatedPeers(t *testing.T) {
	h := newRequestTestHarness(t)
	a, c := h.peer(1), h.peer(3)

	h.sm.requestBlock(a, h.sm.peerStates[a], &chainhash.Hash{0xbb}, false)
	h.advance(h.params.TargetTimePerBlock - time.Second)
	h.sm.requestBlock(c, h.sm.peerStates[c], &chainhash.Hash{0xcc}, true)
	h.advance(2 * time.Second)
	if isDisconnected(a) {
		t.Fatal("peer disconnected before the time a validated download " +
			"adds")
	}
	h.advance(h.params.TargetTimePerBlock / 2)
	if !isDisconnected(a) {
		t.Fatal("peer still connected after the timeout")
	}
	if isDisconnected(c) {
		t.Fatal("peer that started downloading later was disconnected")
	}

	// Its own validated download does not add to a peer's timeout.
	h.advance(h.params.TargetTimePerBlock / 2)
	if !isDisconnected(c) {
		t.Fatal("peer still connected a block interval after its request")
	}
}

// TestBlockDownloadTimeoutInterval ensures a peer's download timeout follows
// the target interval of the oldest block it is asked for, so a peer asked for
// a 1-minute block times out after a minute though the tip is a 10-minute
// block, and a peer still asked for the last 10-minute block does not.
func TestBlockDownloadTimeoutInterval(t *testing.T) {
	// The tip's median time past is its own timestamp, and each pair of
	// blocks after it moves the median a minute on, so the fifth block
	// after the tip is the first 1-minute block.
	activation := uint64(time.Now().Unix() + 90)
	h := newUpgradeRequestTestHarness(t, activation)
	blocks := h.chainOn(h.tip, 2, 6, 0)
	_, _, err := h.sm.chain.ProcessBlockHeaders(headersOf(blocks), 0)
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []int64{600, 600, 600, 600, 60, 60} {
		ticks, err := h.sm.chain.BlockTicksByHash(blocks[i].Hash())
		if err != nil {
			t.Fatal(err)
		}
		if ticks.Interval != want {
			t.Fatalf("block %d has interval %d, want %d", i+2,
				ticks.Interval, want)
		}
	}

	// Each peer's validated download adds half an interval to the
	// other's timeout.
	a, b := h.peer(1), h.peer(2)
	h.sm.requestBlock(a, h.sm.peerStates[a], blocks[5].Hash(), true)
	h.sm.requestBlock(b, h.sm.peerStates[b], blocks[4].Hash(), true)
	h.sm.requestBlock(b, h.sm.peerStates[b], blocks[3].Hash(), true)
	h.advance(89 * time.Second)
	if isDisconnected(a) {
		t.Fatal("peer asked for a 1-minute block disconnected early")
	}
	h.advance(2 * time.Second)
	if !isDisconnected(a) {
		t.Fatal("peer asked for a 1-minute block still connected after " +
			"its timeout")
	}
	if isDisconnected(b) {
		t.Fatal("peer asked for a 10-minute block disconnected after " +
			"the 1-minute timeout")
	}
	h.advance(900*time.Second - 91*time.Second)
	if isDisconnected(b) {
		t.Fatal("peer asked for a 10-minute block disconnected early")
	}
	h.advance(2 * time.Second)
	if !isDisconnected(b) {
		t.Fatal("peer asked for a 10-minute block still connected " +
			"after its timeout")
	}
}

// TestBlockDownloadTimeoutUnknownHeader ensures a peer asked only for blocks
// whose headers are unknown times out by the interval of a 10-minute block,
// though the best header is a 1-minute block.
func TestBlockDownloadTimeoutUnknownHeader(t *testing.T) {
	activation := uint64(time.Now().Unix() + 90)
	h := newUpgradeRequestTestHarness(t, activation)
	blocks := h.chainOn(h.tip, 2, 6, 0)
	_, _, err := h.sm.chain.ProcessBlockHeaders(headersOf(blocks), 0)
	if err != nil {
		t.Fatal(err)
	}
	ticks, err := h.sm.chain.BlockTicksByHash(blocks[5].Hash())
	if err != nil {
		t.Fatal(err)
	}
	if ticks.Interval != 60 {
		t.Fatalf("best header has interval %d, want 60", ticks.Interval)
	}

	// The validated download of the 1-minute block adds half of the
	// fallback interval to the timeout of the peer asked for the
	// unknown block, which adds nothing to that of the other peer.
	a, b := h.peer(1), h.peer(2)
	unknown := chainhash.Hash{0xcc}
	h.sm.requestBlock(a, h.sm.peerStates[a], &unknown, false)
	h.sm.requestBlock(b, h.sm.peerStates[b], blocks[5].Hash(), true)
	h.advance(61 * time.Second)
	if !isDisconnected(b) {
		t.Fatal("peer asked for a 1-minute block still connected after " +
			"its timeout")
	}
	h.advance(899*time.Second - 61*time.Second)
	if isDisconnected(a) {
		t.Fatal("peer asked for an unknown block disconnected early")
	}
	h.advance(2 * time.Second)
	if !isDisconnected(a) {
		t.Fatal("peer asked for an unknown block still connected after " +
			"its timeout")
	}
}

// TestBlockDownloadTimeoutKnownAndUnknownHeader ensures a peer asked for a
// 1-minute block whose header is known and a block whose header is unknown
// times out by the 1-minute interval, though the block after the tip is a
// 10-minute block.
func TestBlockDownloadTimeoutKnownAndUnknownHeader(t *testing.T) {
	activation := uint64(time.Now().Unix() + 90)
	h := newUpgradeRequestTestHarness(t, activation)
	blocks := h.chainOn(h.tip, 2, 6, 0)
	_, _, err := h.sm.chain.ProcessBlockHeaders(headersOf(blocks), 0)
	if err != nil {
		t.Fatal(err)
	}
	if next := h.sm.chain.BestSnapshot().NextBlockInterval; next != 600 {
		t.Fatalf("block after the tip has interval %d, want 600", next)
	}

	a := h.peer(1)
	h.sm.requestBlock(a, h.sm.peerStates[a], blocks[5].Hash(), true)
	h.sm.requestBlock(a, h.sm.peerStates[a], &chainhash.Hash{0xaa}, false)
	h.advance(59 * time.Second)
	if isDisconnected(a) {
		t.Fatal("peer asked for a 1-minute block disconnected early")
	}
	h.advance(2 * time.Second)
	if !isDisconnected(a) {
		t.Fatal("peer asked for a 1-minute block and an unknown block " +
			"still connected after a 1-minute interval")
	}
}

// TestBlockDownloadTimeoutUnknownHeaderActive ensures a peer asked only for
// blocks whose headers are unknown times out by a 10-minute interval once the
// block after the tip is a 1-minute block, as in BCHN.
func TestBlockDownloadTimeoutUnknownHeaderActive(t *testing.T) {
	// The harness tip, block 1, is the activation block.
	activation := uint64(chaincfg.RegressionNetParams.GenesisBlock.Header.
		Timestamp.Unix()) + 1
	h := newUpgradeRequestTestHarness(t, activation)
	if next := h.sm.chain.BestSnapshot().NextBlockInterval; next != 60 {
		t.Fatalf("block after the tip has interval %d, want 60", next)
	}

	a := h.peer(1)
	h.sm.requestBlock(a, h.sm.peerStates[a], &chainhash.Hash{0xaa}, false)
	h.advance(599 * time.Second)
	if isDisconnected(a) {
		t.Fatal("peer asked for an unknown block disconnected early")
	}
	h.advance(2 * time.Second)
	if !isDisconnected(a) {
		t.Fatal("peer asked for an unknown block still connected after " +
			"a 10-minute interval")
	}
}

// TestBlockDownloadTimeoutLongProcessing ensures the time the block handler
// takes to process a block doesn't count for the timeouts of the other peers,
// whose blocks wait for it meanwhile, and that the time after it does.
func TestBlockDownloadTimeoutLongProcessing(t *testing.T) {
	activation := uint64(time.Now().Unix() + 90)
	h := newUpgradeRequestTestHarness(t, activation)
	blocks := h.chainOn(h.tip, 2, 6, 0)
	_, _, err := h.sm.chain.ProcessBlockHeaders(headersOf(blocks), 0)
	if err != nil {
		t.Fatal(err)
	}

	// The second peer is asked for a 1-minute block, 30 seconds before the
	// first one's block arrives, which takes 5 minutes to process.
	a, b := h.peer(1), h.peer(2)
	h.sm.requestBlock(a, h.sm.peerStates[a], blocks[0].Hash(), true)
	h.sm.requestBlock(b, h.sm.peerStates[b], blocks[5].Hash(), true)
	h.advance(30 * time.Second)
	h.sm.chain.Subscribe(func(n *blockchain.Notification) {
		if n.Type == blockchain.NTBlockConnected {
			h.clock = h.clock.Add(5 * time.Minute)
		}
	})

	// The block goes through the block handler, which has stopped before
	// the test looks at the clock again.
	h.sm.Start()
	done := make(chan struct{}, 1)
	h.sm.QueueBlock(blocks[0], a, done)
	<-done
	if err := h.sm.Stop(); err != nil {
		t.Fatal(err)
	}
	if best := h.sm.chain.BestSnapshot(); best.Hash != *blocks[0].Hash() {
		t.Fatal("the block was not connected")
	}

	h.advance(29 * time.Second)
	if isDisconnected(b) {
		t.Fatal("peer disconnected for the time another peer's block took")
	}
	h.advance(2 * time.Second)
	if !isDisconnected(b) {
		t.Fatal("peer still connected after its timeout")
	}
}

// clockTest has a peer asked for a 1-minute block, 30 seconds ago, by a sync
// manager whose block handler runs.
type clockTest struct {
	*requestTestHarness
	asked, other *peerpkg.Peer
	blocks       []*bchutil.Block
}

func newClockTest(t *testing.T) *clockTest {
	t.Helper()
	h := newUpgradeRequestTestHarness(t, uint64(time.Now().Unix()+90))
	h.extendTip(1)
	blocks := h.chainOn(h.tip, 3, 5, 0)
	_, _, err := h.sm.chain.ProcessBlockHeaders(headersOf(blocks), 0)
	if err != nil {
		t.Fatal(err)
	}
	c := &clockTest{h, h.peer(1), h.peer(2), blocks}
	h.sm.requestBlock(c.asked, h.sm.peerStates[c.asked], blocks[4].Hash(),
		true)
	h.advance(30 * time.Second)
	h.sm.Start()
	return c
}

// expectStopped stops the sync manager and fails the test unless the download
// clock stood still for what it handled, or ran for the 20 seconds that took.
func (c *clockTest) expectStopped(stopped bool) {
	c.t.Helper()
	if err := c.sm.Stop(); err != nil {
		c.t.Fatal(err)
	}
	left := 30 * time.Second
	if !stopped {
		left -= 20 * time.Second
	}
	c.advance(left - time.Second)
	if isDisconnected(c.asked) {
		c.t.Fatal("peer disconnected before its timeout")
	}
	c.advance(2 * time.Second)
	if !isDisconnected(c.asked) {
		c.t.Fatal("peer still connected after its timeout")
	}
}

// sendInv has the other peer announce a transaction, which takes the time that
// calling onView does.
func (c *clockTest) sendInv(onView func()) {
	var once sync.Once
	c.db.onView = func() { once.Do(onView) }
	msg := wire.NewMsgInv()
	_ = msg.AddInvVect(wire.NewInvVect(wire.InvTypeTx, &chainhash.Hash{1}))
	c.sm.QueueInv(msg, c.other)
	c.sm.SyncPeerID()
}

// waitingPool returns a memory pool that calls wait the first time it looks up
// what a transaction spends.
func (c *clockTest) waitingPool(wait func()) *mempool.TxPool {
	var once sync.Once
	return mempool.New(&mempool.Config{
		ChainParams:  c.params,
		BestSnapshot: c.sm.chain.BestSnapshot,
		FetchUtxoView: func(tx *bchutil.Tx) (*blockchain.UtxoViewpoint, error) {
			once.Do(wait)
			return c.sm.chain.FetchUtxoView(tx)
		},
		Policy: mempool.Policy{MaxTxVersion: 2, AcceptNonStd: true},
	})
}

// TestDownloadClockRelay ensures the time the block handler takes for
// transactions, their announcements and blocks the chain doesn't take from a
// peer that wasn't asked for them counts for the download timeouts, so that
// peers can't stretch these.
func TestDownloadClockRelay(t *testing.T) {
	tests := []struct {
		name string
		send func(c *clockTest, wait func())
	}{
		{"inv", func(c *clockTest, wait func()) { c.sendInv(wait) }},
		{"tx", func(c *clockTest, wait func()) {
			c.sm.txMemPool = c.waitingPool(wait)
			tx := anyoneCanSpendTx(wire.OutPoint{Hash: chainhash.Hash{1}},
				1000)
			done := make(chan struct{}, 1)
			c.sm.QueueTx(tx, c.other, done)
			<-done
		}},
		{"unrequested block", func(c *clockTest, wait func()) {
			var once sync.Once
			c.db.onView = func() { once.Do(wait) }
			c.other.SetAllowDirectBlockRelay(true)

			// The block's transactions are not those of its header.
			block := *c.blocks[0].MsgBlock()
			block.Header.MerkleRoot = chainhash.Hash{1}
			solveBlock(&block)
			done := make(chan struct{}, 1)
			c.sm.QueueBlock(bchutil.NewBlock(&block), c.other, done)
			<-done
		}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			c := newClockTest(t)
			waited := false
			test.send(c, func() {
				waited = true
				c.clock = c.clock.Add(20 * time.Second)
			})
			if !waited {
				t.Fatal("the message was not handled")
			}
			c.expectStopped(false)
		})
	}
}

// TestDownloadClockRepeatedBlocks ensures the download clock only stands still
// for a block that the chain takes, and not when a peer sends it again, or for
// one that the chain doesn't take although the peer was asked for it.
func TestDownloadClockRepeatedBlocks(t *testing.T) {
	h := newRequestTestHarness(t)
	valid := h.tipBlock(0)

	// The other block has a second coinbase.
	rejected := *h.tipBlock(1).MsgBlock()
	coinbase := rejected.Transactions[0].Copy()
	coinbase.LockTime++
	rejected.Transactions = []*wire.MsgTx{rejected.Transactions[0], coinbase}
	merkles := blockchain.BuildMerkleTreeStore(
		bchutil.NewBlock(&rejected).Transactions())
	rejected.Header.MerkleRoot = *merkles[len(merkles)-1]
	solveBlock(&rejected)

	p := h.peer(1)
	p.SetAllowDirectBlockRelay(true)
	state := h.sm.peerStates[p]
	tests := []struct {
		name               string
		block              *bchutil.Block
		requested, stopped bool
	}{
		{"rejected", bchutil.NewBlock(&rejected), true, false},
		{"rejected again", bchutil.NewBlock(&rejected), true, false},
		{"taken", valid, true, true},
		{"known", valid, false, false},
		{"known and requested", valid, true, false},
	}
	for _, test := range tests {
		if test.requested {
			h.sm.requestBlock(p, state, test.block.Hash(), false)
		}
		h.sm.startHandling(true)
		h.sm.handleBlockMsg(&blockMsg{block: test.block, peer: p,
			compact: true})
		if got := h.sm.handling.stopsClock(); got != test.stopped {
			t.Errorf("%s: clock stopped %v, want %v", test.name, got,
				test.stopped)
		}
		h.sm.stopHandling()
	}
	if best := h.sm.chain.BestSnapshot(); best.Hash != *valid.Hash() {
		t.Fatal("the valid block was not connected")
	}
}

// TestDownloadClockSubmittedBlocks ensures a block an RPC submits stops the
// download clock only when the chain takes it, as a peer's does, so that
// submitting a block the chain already has or doesn't take, again and again,
// doesn't stretch the download timeouts.
func TestDownloadClockSubmittedBlocks(t *testing.T) {
	h := newRequestTestHarness(t)
	valid := h.tipBlock(0)

	// The other block has a second coinbase.
	rejected := *h.tipBlock(1).MsgBlock()
	coinbase := rejected.Transactions[0].Copy()
	coinbase.LockTime++
	rejected.Transactions = []*wire.MsgTx{rejected.Transactions[0], coinbase}
	merkles := blockchain.BuildMerkleTreeStore(
		bchutil.NewBlock(&rejected).Transactions())
	rejected.Header.MerkleRoot = *merkles[len(merkles)-1]
	solveBlock(&rejected)

	tests := []struct {
		name    string
		block   *bchutil.Block
		stopped bool
	}{
		{"rejected", bchutil.NewBlock(&rejected), false},
		{"rejected again", bchutil.NewBlock(&rejected), false},
		{"taken", valid, true},
		{"known", valid, false},
	}
	for _, test := range tests {
		reply := make(chan processBlockResponse, 1)
		h.sm.startHandling(true)
		h.sm.handleProcessBlockMsg(processBlockMsg{block: test.block,
			flags: blockchain.BFNone, reply: reply})
		<-reply
		if got := h.sm.handling.stopsClock(); got != test.stopped {
			t.Errorf("%s: clock stopped %v, want %v", test.name, got,
				test.stopped)
		}
		h.sm.stopHandling()
	}
	if best := h.sm.chain.BestSnapshot(); best.Hash != *valid.Hash() {
		t.Fatal("the valid block was not connected")
	}
}

// TestDownloadClockStopped ensures the time a submitted block takes, or the
// sync manager is paused, doesn't count for the download timeouts.
func TestDownloadClockStopped(t *testing.T) {
	t.Run("submitted block", func(t *testing.T) {
		c := newClockTest(t)
		c.sm.chain.Subscribe(func(n *blockchain.Notification) {
			if n.Type == blockchain.NTBlockConnected {
				c.clock = c.clock.Add(5 * time.Minute)
			}
		})
		_, err := c.sm.ProcessBlock(c.blocks[0], blockchain.BFNone)
		if err != nil {
			t.Fatal(err)
		}
		c.expectStopped(true)
	})
	t.Run("paused", func(t *testing.T) {
		c := newClockTest(t)
		unpause := c.sm.Pause()
		c.clock = c.clock.Add(5 * time.Minute)
		close(unpause)
		c.sm.SyncPeerID()
		c.expectStopped(true)
	})
}

// TestDownloadClockChainChange ensures the time the block handler waits for an
// RPC that changes the chain, inside a message that is not a block, doesn't
// count for the download timeouts, whether the change was under way when the
// message came or started after it, and neither does the time between messages
// meanwhile.
func TestDownloadClockChainChange(t *testing.T) {
	// invalidate has the tip invalidated, and returns once that is under
	// way.  The change lasts until release is closed, and done is closed
	// after it.
	invalidate := func(c *clockTest) (release, done chan struct{}) {
		release, done = make(chan struct{}), make(chan struct{})
		started := make(chan struct{})
		var once sync.Once
		c.sm.chain.Subscribe(func(n *blockchain.Notification) {
			if n.Type == blockchain.NTBlockDisconnected {
				once.Do(func() { close(started) })
				<-release
			}
		})
		hash := c.tip.BlockHash()
		go func() {
			defer close(done)
			if err := c.sm.chain.InvalidateBlock(&hash); err != nil {
				c.t.Error(err)
			}
		}()
		<-started
		return release, done
	}
	t.Run("before the message", func(t *testing.T) {
		c := newClockTest(t)
		release, done := invalidate(c)
		handled := false
		c.sendInv(func() {
			handled = true
			c.clock = c.clock.Add(5 * time.Minute)
		})
		close(release)
		<-done
		if !handled {
			t.Fatal("the message was not handled")
		}
		c.expectStopped(true)
	})
	t.Run("during the message", func(t *testing.T) {
		c := newClockTest(t)
		var release, done chan struct{}
		tx := anyoneCanSpendTx(wire.OutPoint{Hash: chainhash.Hash{1}}, 1000)
		c.sm.txMemPool = c.waitingPool(func() {
			release, done = invalidate(c)
			time.Sleep(slowHandling + 500*time.Millisecond)
			c.clock = c.clock.Add(5 * time.Minute)
		})
		handled := make(chan struct{}, 1)
		c.sm.QueueTx(tx, c.other, handled)
		<-handled
		close(release)
		<-done
		c.expectStopped(true)
	})
	t.Run("between messages", func(t *testing.T) {
		// The test handles the messages itself.
		c := newClockTest(t)
		if err := c.sm.Stop(); err != nil {
			t.Fatal(err)
		}
		c.sm.startHandling(false)
		c.sm.stopHandling()
		release, done := invalidate(c)
		c.clock = c.clock.Add(5 * time.Minute)
		c.sm.startHandling(false)
		c.sm.stopHandling()
		close(release)
		<-done
		c.expectStopped(true)
	})
}

// TestDownloadClockScan ensures the time the block handler waits for the UTXO
// cache flush of a scan, inside a message that is not a block, doesn't count
// for the download timeouts, whether the flush was under way when the message
// came or started after it.
func TestDownloadClockScan(t *testing.T) {
	// scan scans the UTXO set, and returns once the flush before it is under
	// way.  The flush lasts until release is closed, and done is closed
	// after the scan.
	scan := func(c *clockTest) (release, done chan struct{}) {
		release, done = make(chan struct{}), make(chan struct{})
		started := make(chan struct{})
		var once sync.Once
		c.db.onUpdate = func() {
			once.Do(func() {
				close(started)
				<-release
			})
		}
		go func() {
			defer close(done)
			_, err := c.sm.chain.ScanUtxos(&blockchain.UtxoScanFilter{},
				nil, nil)
			if err != nil {
				c.t.Error(err)
			}
		}()
		<-started
		return release, done
	}
	tx := anyoneCanSpendTx(wire.OutPoint{Hash: chainhash.Hash{1}}, 1000)
	t.Run("before the message", func(t *testing.T) {
		c := newClockTest(t)
		var release, done chan struct{}
		c.sm.txMemPool = c.waitingPool(func() {
			c.clock = c.clock.Add(5 * time.Minute)
			close(release)
		})
		release, done = scan(c)
		handled := make(chan struct{}, 1)
		c.sm.QueueTx(tx, c.other, handled)
		<-handled
		<-done
		c.expectStopped(true)
	})
	t.Run("during the message", func(t *testing.T) {
		c := newClockTest(t)
		var done chan struct{}
		c.sm.txMemPool = c.waitingPool(func() {
			var release chan struct{}
			release, done = scan(c)
			time.Sleep(slowHandling + 500*time.Millisecond)
			c.clock = c.clock.Add(5 * time.Minute)
			close(release)
		})
		handled := make(chan struct{}, 1)
		c.sm.QueueTx(tx, c.other, handled)
		<-handled
		<-done
		c.expectStopped(true)
	})
}

// TestValidBlockRequestsCounted ensures a block request keeps whether the
// block's header was validated when it moves to another peer, and stops
// counting as one when it ends.
func TestValidBlockRequestsCounted(t *testing.T) {
	h := newRequestTestHarness(t)
	a, b := h.peer(1), h.peer(2)
	hash := chainhash.Hash{0xbb}

	h.sm.requestBlock(a, h.sm.peerStates[a], &hash, true)
	h.inv(b, wire.InvTypeBlock, hash)
	h.notFound(a, wire.InvTypeBlock, hash)
	if n := h.sm.peerStates[a].validBlocksInFlight; n != 0 {
		t.Fatalf("%d validated blocks in flight from the first peer", n)
	}
	if n := h.sm.peerStates[b].validBlocksInFlight; n != 1 {
		t.Fatalf("%d validated blocks in flight from the next peer, "+
			"want 1", n)
	}
	h.sm.endBlockRequest(&hash)
	if n := h.sm.peerStates[b].validBlocksInFlight; n != 0 {
		t.Fatalf("%d validated blocks in flight after the request ended", n)
	}
}

// TestBlockDownloadTimerRestarts ensures a peer that delivers a block it was
// asked for has a full timeout again for the rest.
func TestBlockDownloadTimerRestarts(t *testing.T) {
	h := newRequestTestHarness(t)
	a := h.peer(1)
	block := h.tipBlock(0)
	h.announce(a, &h.tipBlock(1).MsgBlock().Header)
	h.announce(a, &block.MsgBlock().Header)

	h.advance(h.params.TargetTimePerBlock - time.Second)
	h.sm.handleBlockMsg(&blockMsg{block: block, peer: a})
	h.advance(h.params.TargetTimePerBlock - time.Second)
	if isDisconnected(a) {
		t.Fatal("peer disconnected though it delivered a block")
	}
	h.advance(2 * time.Second)
	if !isDisconnected(a) {
		t.Fatal("peer still connected a block interval after its last " +
			"block")
	}
}

// TestBlockFromOtherPeerEndsDownload ensures a block that arrives from another
// peer than the one it was requested from, such as a compact block relayed
// directly, is no longer waited for from the first, which may still send it.
func TestBlockFromOtherPeerEndsDownload(t *testing.T) {
	h := newRequestTestHarness(t)
	a, b := h.peer(1), h.peer(2)
	b.SetAllowDirectBlockRelay(true)
	block := h.tipBlock(0)

	h.announce(a, &block.MsgBlock().Header)
	h.sm.handleBlockMsg(&blockMsg{block: block, peer: b})
	if _, ok := h.sm.requestedBlocks[*block.Hash()]; ok {
		t.Fatal("block still requested")
	}
	h.advance(2 * h.params.TargetTimePerBlock)
	if isDisconnected(a) {
		t.Fatal("peer disconnected for a block another peer delivered")
	}

	h.sm.handleBlockMsg(&blockMsg{block: block, peer: a})
	if isDisconnected(a) {
		t.Fatal("peer disconnected for sending the block it was asked for")
	}
}

// TestEndedBlockRequestsNotInFlight ensures the blocks no longer waited for
// from a peer, which it may still send, stop counting as in flight from it,
// so its download timeout looks only at the blocks still waited for, and that
// a block the peer rejected or reported missing is forgotten.
func TestEndedBlockRequestsNotInFlight(t *testing.T) {
	h := newRequestTestHarness(t)
	a, b := h.peer(1), h.peer(2)
	b.SetAllowDirectBlockRelay(true)
	state := h.sm.peerStates[a]
	block := h.tipBlock(0)

	h.announce(a, &block.MsgBlock().Header)
	for i := range 100 {
		hash := chainhash.Hash{0xee, byte(i)}
		h.sm.requestBlock(a, state, &hash, false)
		h.sm.endBlockRequest(&hash)
	}
	h.sm.handleBlockMsg(&blockMsg{block: block, peer: b})
	if n := len(state.blocksInFlight); n != 0 {
		t.Fatalf("%d blocks in flight after all requests ended", n)
	}
	if n := len(state.requestedBlocks); n != 101 {
		t.Fatalf("peer may send %d blocks, want 101", n)
	}
	h.advance(2 * h.params.TargetTimePerBlock)
	if isDisconnected(a) {
		t.Fatal("peer disconnected for blocks no longer waited for")
	}

	rejected, missing := chainhash.Hash{0xaa}, chainhash.Hash{0xbb}
	h.sm.requestBlock(a, state, &rejected, false)
	h.sm.requestBlock(a, state, &missing, false)
	h.sm.handleBlockError(&blockErrorMsg{hash: &rejected, peer: a})
	h.notFound(a, wire.InvTypeBlock, missing)
	for _, hash := range []chainhash.Hash{rejected, missing} {
		if _, ok := state.requestedBlocks[hash]; ok {
			t.Fatalf("block %v still requested from the peer", hash)
		}
		if _, ok := state.blocksInFlight[hash]; ok {
			t.Fatalf("block %v still in flight from the peer", hash)
		}
	}
}

// TestEndedBlockRequestsIgnoredByTimeout ensures a peer's download timeout
// follows only the blocks still waited for from it, so a peer whose requests
// for 10-minute blocks ended and that is asked for a 1-minute block times out
// after a minute.
func TestEndedBlockRequestsIgnoredByTimeout(t *testing.T) {
	activation := uint64(time.Now().Unix() + 90)
	h := newUpgradeRequestTestHarness(t, activation)
	blocks := h.chainOn(h.tip, 2, 6, 0)
	_, _, err := h.sm.chain.ProcessBlockHeaders(headersOf(blocks), 0)
	if err != nil {
		t.Fatal(err)
	}

	a := h.peer(1)
	state := h.sm.peerStates[a]
	for _, block := range blocks[:4] {
		h.sm.requestBlock(a, state, block.Hash(), true)
		h.sm.endBlockRequest(block.Hash())
	}
	h.sm.requestBlock(a, state, blocks[5].Hash(), true)
	if n := len(state.requestedBlocks); n != 5 {
		t.Fatalf("peer may send %d blocks, want 5", n)
	}
	h.advance(59 * time.Second)
	if isDisconnected(a) {
		t.Fatal("peer asked for a 1-minute block disconnected early")
	}
	h.advance(2 * time.Second)
	if !isDisconnected(a) {
		t.Fatal("peer asked for a 1-minute block still connected after " +
			"its timeout")
	}
}

// TestDownloadClockFlush ensures the time of a UTXO cache flush the block
// handler does while handling a block that counts for the download timeouts,
// such as an orphan, doesn't count, once, and that a flush inside handling that
// stops the clock anyway isn't taken off twice.  A periodic flush after an
// orphan used up the timeouts of the peers whose blocks waited for it.
func TestDownloadClockFlush(t *testing.T) {
	h := newRequestTestHarness(t)
	flush := func() { h.clock = h.clock.Add(20 * time.Second) }

	tests := []struct {
		name    string
		counted bool
	}{
		{"counted block", true},
		{"block taken", false},
	}
	for _, test := range tests {
		h.sm.stoppedTime = 0
		h.sm.startHandling(true)
		if test.counted {
			h.sm.countHandling()
		}
		h.clock = h.clock.Add(5 * time.Second)
		h.sm.stopClockDuring(flush)
		h.sm.stopHandling()

		want := 20 * time.Second
		if !test.counted {
			want = 25 * time.Second
		}
		if h.sm.stoppedTime != want {
			t.Errorf("%s: clock stopped for %v, want %v", test.name,
				h.sm.stoppedTime, want)
		}
	}
}
