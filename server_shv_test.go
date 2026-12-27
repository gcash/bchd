// Copyright (c) 2026 The bchd developers
// Use of this source code is governed by an ISC
// license that can be found in the LICENSE file.

package main

import (
	"net"
	"slices"
	"testing"
	"time"

	"github.com/gcash/bchd/blockchain"
	"github.com/gcash/bchd/chaincfg"
	"github.com/gcash/bchd/chaincfg/chainhash"
	"github.com/gcash/bchd/peer"
	"github.com/gcash/bchd/shv"
	"github.com/gcash/bchd/wire"
)

// shvHarness is a server peer backed by a regtest chain and the server's SHV
// index, whose remote side the test drives.
type shvHarness struct {
	s      *server
	sp     *serverPeer
	chain  *blockchain.BlockChain
	remote net.Conn

	// services are the services the server peer advertised in its version
	// message.
	services wire.ServiceFlag

	// received holds the shv and pong messages the remote side read, in
	// the order they came.
	received chan wire.Message
}

// newSHVHarness returns a harness whose chain has the passed number of blocks
// after genesis, with SHV disabled when noSHV is set, as --noshv does.
func newSHVHarness(t *testing.T, noSHV bool, blocks int) *shvHarness {
	t.Helper()
	useTestConfig(t, &config{BanThreshold: defaultBanThreshold, NoSHV: noSHV})
	chain, _ := newTestChainDB(t)
	quietSHVLog(t)
	params := &chaincfg.RegressionNetParams
	s := &server{
		chainParams: params,
		chain:       chain,
		services:    defaultServices,
		banPeers:    make(chan *serverPeer, 1),
		quit:        make(chan struct{}),
	}
	s.initSHVIndex(chain)
	for range blocks {
		mineSHVBlock(t, chain, 0)
	}

	sp := newServerPeer(s, false)
	listeners := newPeerConfig(sp).Listeners
	sp.Peer = peer.NewInboundPeer(&peer.Config{
		ChainParams:            params,
		ProtocolVersion:        peer.MaxProtocolVersion,
		Services:               s.services,
		TstAllowSelfConnection: true,
		Listeners: peer.MessageListeners{
			OnGetSHV: listeners.OnGetSHV,
		},
	})
	local, remote := net.Pipe()
	sp.AssociateConnection(&addrConn{Conn: local,
		remote: &net.TCPAddr{IP: net.ParseIP("10.0.0.1"), Port: 18444}})
	t.Cleanup(func() {
		sp.Disconnect()
		remote.Close()
		sp.WaitForDisconnect()
	})

	h := &shvHarness{s: s, sp: sp, chain: chain, remote: remote,
		received: make(chan wire.Message, 64)}

	pver := wire.ProtocolVersion
	me := wire.NewNetAddressIPPort(net.ParseIP("10.0.0.1"), 18444, 0)
	you := wire.NewNetAddressIPPort(net.ParseIP("10.0.0.2"), 18444, 0)
	if err := wire.WriteMessage(remote, wire.NewMsgVersion(me, you, 1, 0),
		pver, params.Net); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		msg, _, err := wire.ReadMessage(remote, pver, params.Net)
		if err != nil {
			t.Fatal(err)
		}
		if version, ok := msg.(*wire.MsgVersion); ok {
			h.services = version.Services
		}
	}
	if err := wire.WriteMessage(remote, wire.NewMsgVerAck(), pver,
		params.Net); err != nil {
		t.Fatal(err)
	}

	go func() {
		for {
			msg, _, err := wire.ReadMessage(remote, pver, params.Net)
			if err != nil {
				return
			}
			switch msg.(type) {
			case *wire.MsgSHV, *wire.MsgPong:
				h.received <- msg
			}
		}
	}()
	return h
}

// ask sends a getshv message of the passed requests from the remote side, and
// returns the shv messages the server peer sent before it answered a ping
// sent after it, so all it sent for the request.
func (h *shvHarness) ask(t *testing.T, nonce uint64, requests ...wire.SHVRequest) []*wire.MsgSHV {
	t.Helper()
	params := h.s.chainParams
	for _, msg := range []wire.Message{wire.NewMsgGetSHV(requests...),
		wire.NewMsgPing(nonce)} {

		if err := wire.WriteMessage(h.remote, msg, wire.ProtocolVersion,
			params.Net); err != nil {
			t.Fatal(err)
		}
	}

	// The peer sends its messages in order, so the replies come before the
	// pong.
	var replies []*wire.MsgSHV
	deadline := time.After(5 * time.Second)
	for {
		select {
		case msg := <-h.received:
			switch m := msg.(type) {
			case *wire.MsgSHV:
				replies = append(replies, m)
			case *wire.MsgPong:
				if m.Nonce == nonce {
					return replies
				}
			}
		case <-deadline:
			t.Fatal("no pong")
		}
	}
}

// checkSHVResponse ensures resp answers the request for the block at height
// in the commitment at commitment, of the passed type, with the block's
// header and a proof that an accumulator over the main chain verifies.
func checkSHVResponse(t *testing.T, hashes []chainhash.Hash, resp *wire.SHVResponse,
	typ uint8, commitment, height uint64) {

	t.Helper()
	if resp.Status != wire.SHVStatusFound || resp.Type != typ ||
		resp.CommitmentHeight != commitment || resp.BlockHeight != height ||
		resp.CommitmentHash != hashes[commitment] {

		t.Fatalf("response status %d, type %d, commitment %d (%v), height %d, "+
			"want %d %d %d (%v) %d", resp.Status, resp.Type,
			resp.CommitmentHeight, resp.CommitmentHash, resp.BlockHeight,
			wire.SHVStatusFound, typ, commitment, hashes[commitment], height)
	}
	leaf := resp.Header.BlockHash()
	if leaf != hashes[height] {
		t.Fatalf("block %d: header of %v, want %v", height, leaf,
			hashes[height])
	}
	if height == commitment && resp.CommitmentHash != leaf {
		t.Fatalf("commitment hash %v != leaf %v at equal height",
			resp.CommitmentHash, leaf)
	}
	acc, err := shv.NewAccumulator(0, nil)
	if err != nil {
		t.Fatal(err)
	}
	for i := range hashes[:commitment+1] {
		if err := acc.Extend(&hashes[i]); err != nil {
			t.Fatal(err)
		}
	}
	if typ&wire.SHVProofToRoot != 0 {
		if resp.Target != acc.Root() ||
			!acc.VerifyProofToRoot(height, &leaf, resp.Proof) {

			t.Fatalf("block %d, commitment %d: proof to the root not "+
				"verified", height, commitment)
		}
		return
	}
	if !slices.Contains(acc.Peaks(), resp.Target) ||
		!acc.VerifyProofToPeak(height, &leaf, resp.Proof) {

		t.Fatalf("block %d, commitment %d: proof to the peak not verified",
			height, commitment)
	}
}

// checkSHVStatus ensures resp carries the echoed prefix and the exact
// status-dependent fields for a non-found status.
func checkSHVStatus(t *testing.T, resp *wire.SHVResponse, req *wire.SHVRequest,
	status uint8, wantHeight uint64, wantCommitHash chainhash.Hash) {

	t.Helper()
	if resp.Type != req.Type || resp.Status != status ||
		resp.CommitmentHeight != req.CommitmentHeight ||
		resp.BlockHeight != wantHeight ||
		resp.CommitmentHash != wantCommitHash {

		t.Fatalf("got type %#x status %d commitment %d height %d hash %v, "+
			"want %#x %d %d %d %v", resp.Type, resp.Status,
			resp.CommitmentHeight, resp.BlockHeight, resp.CommitmentHash,
			req.Type, status, req.CommitmentHeight, wantHeight, wantCommitHash)
	}
}

// TestSHVServerAnswers ensures a node with SHV advertises SFNodeSHV and
// answers a getshv message with one shv message of one entry per request, in
// order, found entries carrying the proof and the others the status for a
// reserved type, a block above the commitment, a commitment above the tip or
// a block the main chain does not have.  An empty getshv message gets an
// empty shv message, and 100 requests are all answered.
func TestSHVServerAnswers(t *testing.T) {
	h := newSHVHarness(t, false, 12)
	if h.services&wire.SFNodeSHV == 0 {
		t.Fatalf("services %v advertised without SFNodeSHV", h.services)
	}
	hashes := mainChainHashes(t, h.chain)

	reserved := wire.NewSHVRequestByHeight(false, 10, 3)
	reserved.Type |= 0x04
	unknown := chainhash.Hash{0x01}
	requests := []wire.SHVRequest{
		wire.NewSHVRequestByHeight(false, 10, 3),
		reserved,
		wire.NewSHVRequestByHash(true, 12, &hashes[7]),
		wire.NewSHVRequestByHeight(false, 10, 11),
		wire.NewSHVRequestByHeight(true, 13, 1),
		wire.NewSHVRequestByHash(true, 12, &unknown),
		wire.NewSHVRequestByHeight(true, 0, 0),
		wire.NewSHVRequestByHeight(false, 12, 12),
		wire.NewSHVRequestByHash(false, 5, &hashes[9]),
		wire.NewSHVRequestByHash(false, 12, &hashes[9]),
	}
	replies := h.ask(t, 1, requests...)
	if len(replies) != 1 || len(replies[0].Responses) != len(requests) {
		t.Fatalf("got %d replies, want one of %d responses", len(replies),
			len(requests))
	}
	resps := replies[0].Responses
	checkSHVResponse(t, hashes, &resps[0], 0, 10, 3)
	checkSHVStatus(t, &resps[1], &requests[1], wire.SHVStatusReservedType, 0,
		chainhash.Hash{})
	checkSHVResponse(t, hashes, &resps[2], wire.SHVByHash|wire.SHVProofToRoot,
		12, 7)
	checkSHVStatus(t, &resps[3], &requests[3], wire.SHVStatusAboveCommitment,
		11, hashes[10])
	checkSHVStatus(t, &resps[4], &requests[4], wire.SHVStatusCommitmentAboveTip,
		0, chainhash.Hash{})
	checkSHVStatus(t, &resps[5], &requests[5], wire.SHVStatusNotFound, 0,
		hashes[12])
	checkSHVResponse(t, hashes, &resps[6], wire.SHVProofToRoot, 0, 0)
	checkSHVResponse(t, hashes, &resps[7], 0, 12, 12)
	checkSHVStatus(t, &resps[8], &requests[8], wire.SHVStatusAboveCommitment, 9,
		hashes[5])
	checkSHVResponse(t, hashes, &resps[9], wire.SHVByHash, 12, 9)
	if resps[0].CommitmentHash != resps[3].CommitmentHash {
		t.Error("entries sharing commitment 10 have differing commitment hashes")
	}
	if resps[2].CommitmentHash != resps[5].CommitmentHash ||
		resps[2].CommitmentHash != resps[7].CommitmentHash ||
		resps[2].CommitmentHash != resps[9].CommitmentHash {

		t.Error("entries sharing commitment 12 have differing commitment hashes")
	}

	// The genesis block proven in a commitment of itself, and the last
	// block of an odd commitment proven to its peak, have empty proofs.
	if len(resps[6].Proof) != 0 || resps[6].Target != hashes[0] ||
		len(resps[7].Proof) != 0 || resps[7].Target != hashes[12] {

		t.Error("genesis or lone peak proofs not empty")
	}

	// A reserved request is answered with that status.  An empty getshv
	// message gets an empty shv message.
	replies = h.ask(t, 2, reserved)
	if len(replies) != 1 || len(replies[0].Responses) != 1 {
		t.Fatalf("got %d replies to a reserved request", len(replies))
	}
	checkSHVStatus(t, &replies[0].Responses[0], &reserved,
		wire.SHVStatusReservedType, 0, chainhash.Hash{})
	replies = h.ask(t, 3)
	if len(replies) != 1 || len(replies[0].Responses) != 0 {
		t.Fatalf("got %d replies, want one empty one", len(replies))
	}

	// A block that left the main chain can't be proven by its hash, while
	// the block that replaced it can.
	if err := h.chain.InvalidateBlock(&hashes[12]); err != nil {
		t.Fatal(err)
	}
	mineSHVBlock(t, h.chain, 1)
	newHashes := mainChainHashes(t, h.chain)
	staleReq := wire.NewSHVRequestByHash(true, 12, &hashes[12])
	replies = h.ask(t, 4, staleReq,
		wire.NewSHVRequestByHash(true, 12, &newHashes[12]))
	if len(replies) != 1 || len(replies[0].Responses) != 2 {
		t.Fatalf("got %d replies, want one of two responses", len(replies))
	}
	checkSHVStatus(t, &replies[0].Responses[0], &staleReq,
		wire.SHVStatusNotFound, 0, newHashes[12])
	checkSHVResponse(t, newHashes, &replies[0].Responses[1],
		wire.SHVByHash|wire.SHVProofToRoot, 12, 12)

	// 100 requests are all answered.
	full := make([]wire.SHVRequest, wire.MaxSHVRequestsPerMsg)
	for i := range full {
		full[i] = wire.NewSHVRequestByHeight(i%2 == 0, 12, uint64(i%13))
	}
	replies = h.ask(t, 5, full...)
	if len(replies) != 1 ||
		len(replies[0].Responses) != wire.MaxSHVRequestsPerMsg {

		t.Fatalf("got %d replies to 100 requests", len(replies))
	}
	for i := range replies[0].Responses {
		checkSHVResponse(t, newHashes, &replies[0].Responses[i],
			full[i].Type, 12, uint64(i%13))
	}
	if score := h.sp.banScore.Int(); score != 0 {
		t.Fatalf("ban score %d after valid requests", score)
	}
}

// TestSHVServerTooManyRequests ensures a getshv message of more than 100
// requests gets one shv message with no entries and adds BCHN's 20 to the
// peer's ban score, without disconnecting it.
func TestSHVServerTooManyRequests(t *testing.T) {
	h := newSHVHarness(t, false, 3)
	requests := make([]wire.SHVRequest, wire.MaxSHVRequestsPerMsg+1)
	for i := range requests {
		requests[i] = wire.NewSHVRequestByHeight(true, 3, 1)
	}
	replies := h.ask(t, 1, requests...)
	if len(replies) != 1 || len(replies[0].Responses) != 0 {
		t.Fatalf("got %d replies to 101 requests", len(replies))
	}
	if score := h.sp.banScore.Int(); score != 20 {
		t.Fatalf("ban score %d, want 20", score)
	}

	// The peer is still served.
	replies = h.ask(t, 2, wire.NewSHVRequestByHeight(true, 3, 1))
	if len(replies) != 1 || len(replies[0].Responses) != 1 {
		t.Fatalf("got %d replies after the oversized request",
			len(replies))
	}
}

// TestSHVServerDisabled ensures a node run with --noshv does not advertise
// SFNodeSHV and ignores getshv messages without a word or a ban score
// increase.
func TestSHVServerDisabled(t *testing.T) {
	h := newSHVHarness(t, true, 3)
	if h.services&wire.SFNodeSHV != 0 || h.s.shvIndex != nil {
		t.Fatalf("services %v advertised, index %v", h.services,
			h.s.shvIndex)
	}
	requests := make([]wire.SHVRequest, wire.MaxSHVRequestsPerMsg+1)
	for i := range requests {
		requests[i] = wire.NewSHVRequestByHeight(true, 3, 1)
	}
	for nonce, reqs := range [][]wire.SHVRequest{requests[:1], requests} {
		if replies := h.ask(t, uint64(nonce)+1, reqs...); len(replies) != 0 {
			t.Fatalf("got %d replies with SHV disabled", len(replies))
		}
	}
	if score := h.sp.banScore.Int(); score != 0 {
		t.Fatalf("ban score %d with SHV disabled", score)
	}
}

// TestSHVServerReplyBackpressure ensures OnGetSHV waits for each shv reply to
// be written before handling the next message from the peer, and unblocks
// cleanly when the peer disconnects while a reply is pending.
func TestSHVServerReplyBackpressure(t *testing.T) {
	useTestConfig(t, &config{BanThreshold: defaultBanThreshold})
	chain, _ := newTestChainDB(t)
	quietSHVLog(t)
	params := &chaincfg.RegressionNetParams
	s := &server{
		chainParams: params,
		chain:       chain,
		services:    defaultServices,
		banPeers:    make(chan *serverPeer, 1),
		quit:        make(chan struct{}),
	}
	s.initSHVIndex(chain)
	mineSHVBlock(t, chain, 0)

	sp := newServerPeer(s, false)
	listeners := newPeerConfig(sp).Listeners
	sp.Peer = peer.NewInboundPeer(&peer.Config{
		ChainParams:            params,
		ProtocolVersion:        peer.MaxProtocolVersion,
		Services:               s.services,
		TstAllowSelfConnection: true,
		Listeners: peer.MessageListeners{
			OnGetSHV: listeners.OnGetSHV,
		},
	})
	local, remote := net.Pipe()
	sp.AssociateConnection(&addrConn{Conn: local,
		remote: &net.TCPAddr{IP: net.ParseIP("10.0.0.1"), Port: 18444}})

	pver := wire.ProtocolVersion
	me := wire.NewNetAddressIPPort(net.ParseIP("10.0.0.1"), 18444, 0)
	you := wire.NewNetAddressIPPort(net.ParseIP("10.0.0.2"), 18444, 0)
	if err := wire.WriteMessage(remote, wire.NewMsgVersion(me, you, 1, 0),
		pver, params.Net); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, _, err := wire.ReadMessage(remote, pver, params.Net); err != nil {
			t.Fatal(err)
		}
	}
	if err := wire.WriteMessage(remote, wire.NewMsgVerAck(), pver,
		params.Net); err != nil {
		t.Fatal(err)
	}

	// Send a valid request followed by an oversized one while not reading
	// from remote.  Because OnGetSHV waits for the first reply to be sent,
	// the second message is not handled and banScore stays 0.
	oversized := make([]wire.SHVRequest, wire.MaxSHVRequestsPerMsg+1)
	for i := range oversized {
		oversized[i] = wire.NewSHVRequestByHeight(true, 1, 0)
	}
	writeDone := make(chan error, 1)
	go func() {
		if err := wire.WriteMessage(remote,
			wire.NewMsgGetSHV(wire.NewSHVRequestByHeight(true, 1, 0)),
			pver, params.Net); err != nil {
			writeDone <- err
			return
		}
		writeDone <- wire.WriteMessage(remote,
			wire.NewMsgGetSHV(oversized...), pver, params.Net)
	}()

	time.Sleep(100 * time.Millisecond)
	if score := sp.banScore.Int(); score != 0 {
		t.Fatalf("ban score %d before first reply was read, want 0", score)
	}

	msg, _, err := wire.ReadMessage(remote, pver, params.Net)
	if err != nil {
		t.Fatal(err)
	}
	first, ok := msg.(*wire.MsgSHV)
	if !ok || len(first.Responses) != 1 {
		t.Fatalf("first reply got %T (%v), want 1-entry shv", msg, msg)
	}
	msg, _, err = wire.ReadMessage(remote, pver, params.Net)
	if err != nil {
		t.Fatal(err)
	}
	second, ok := msg.(*wire.MsgSHV)
	if !ok || len(second.Responses) != 0 {
		t.Fatalf("second reply got %T (%v), want empty shv", msg, msg)
	}
	if err := <-writeDone; err != nil {
		t.Fatal(err)
	}
	if score := sp.banScore.Int(); score != 20 {
		t.Fatalf("ban score %d after oversized request, want 20", score)
	}

	// Sending another request without reading and disconnecting must exit
	// cleanly without blocking on <-done.
	go func() {
		_ = wire.WriteMessage(remote,
			wire.NewMsgGetSHV(wire.NewSHVRequestByHeight(true, 1, 0)),
			pver, params.Net)
	}()
	time.Sleep(50 * time.Millisecond)
	sp.Disconnect()
	_ = remote.Close()
	disconnected := make(chan struct{})
	go func() {
		sp.WaitForDisconnect()
		close(disconnected)
	}()
	select {
	case <-disconnected:
	case <-time.After(5 * time.Second):
		t.Fatal("peer did not disconnect cleanly while shv reply was blocked")
	}
}

// TestSHVServerAnswersWhenOutOfStep ensures OnGetSHV brings an out-of-step
// index back into step under its write lock and still returns one shv reply.
func TestSHVServerAnswersWhenOutOfStep(t *testing.T) {
	h := newSHVHarness(t, false, 3)
	h.s.shvIndex.mtx.Lock()
	h.s.shvIndex.inStep = false
	h.s.shvIndex.mtx.Unlock()

	hashes := mainChainHashes(t, h.chain)
	replies := h.ask(t, 1, wire.NewSHVRequestByHeight(true, 3, 1))
	if len(replies) != 1 || len(replies[0].Responses) != 1 {
		t.Fatalf("got %d replies while out of step, want one 1-entry reply",
			len(replies))
	}
	checkSHVResponse(t, hashes, &replies[0].Responses[0], wire.SHVProofToRoot, 3, 1)
}

// TestSHVServerAnswersWhenUnavailable ensures a getshv the index can't answer,
// as while it fails to come in step with the chain, gets one shv message with
// no entries rather than no reply, and that the peer is served once the index
// is in step again.
func TestSHVServerAnswersWhenUnavailable(t *testing.T) {
	h := newSHVHarness(t, false, 3)
	failing := &failingSHVChain{BlockChain: h.chain}
	failing.fail.Store(true)
	h.s.shvIndex.mtx.Lock()
	h.s.shvIndex.chain = failing
	h.s.shvIndex.inStep = false
	h.s.shvIndex.mtx.Unlock()

	replies := h.ask(t, 1, wire.NewSHVRequestByHeight(true, 3, 1))
	if len(replies) != 1 || len(replies[0].Responses) != 0 {
		t.Fatalf("got %d replies while the index fails, want one with "+
			"no entries", len(replies))
	}
	if score := h.sp.banScore.Int(); score != 0 {
		t.Fatalf("ban score %d for a request the index couldn't answer",
			score)
	}

	failing.fail.Store(false)
	replies = h.ask(t, 2, wire.NewSHVRequestByHeight(true, 3, 1))
	if len(replies) != 1 || len(replies[0].Responses) != 1 {
		t.Fatalf("got %d replies once the index is in step", len(replies))
	}
}
