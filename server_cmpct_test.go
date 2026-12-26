// Copyright (c) 2026 The bchd developers
// Use of this source code is governed by an ISC
// license that can be found in the LICENSE file.

package main

import (
	"fmt"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gcash/bchd/blockchain"
	"github.com/gcash/bchd/chaincfg"
	"github.com/gcash/bchd/chaincfg/chainhash"
	"github.com/gcash/bchd/mempool"
	"github.com/gcash/bchd/netsync"
	"github.com/gcash/bchd/peer"
	"github.com/gcash/bchd/wire"
	"github.com/gcash/bchlog"
	"github.com/gcash/bchutil"
)

// nopPeerNotifier ignores everything the sync manager reports.
type nopPeerNotifier struct{}

func (nopPeerNotifier) AnnounceNewTransactions([]*mempool.TxDesc)            {}
func (nopPeerNotifier) UpdatePeerHeights(*chainhash.Hash, int32, *peer.Peer) {}
func (nopPeerNotifier) RelayInventory(*wire.InvVect, interface{})            {}
func (nopPeerNotifier) TransactionConfirmed(*bchutil.Tx)                     {}
func (nopPeerNotifier) Misbehaving(*peer.Peer, uint32, string)               {}

// misbehaviorRecorder is a PeerNotifier that records the ban score increases
// the sync manager asks for, as their score and reason.
type misbehaviorRecorder struct {
	nopPeerNotifier
	punished chan string
}

// Misbehaving records the increase.
func (r misbehaviorRecorder) Misbehaving(_ *peer.Peer, score uint32, reason string) {
	r.punished <- fmt.Sprintf("%d %s", score, reason)
}

// cmpctHarness is a server peer backed by a current regtest chain, an empty
// memory pool and a running sync manager, whose remote side the test drives.
type cmpctHarness struct {
	s      *server
	sp     *serverPeer
	remote net.Conn
	// getTxns receives each getblocktxns the server peer sends.
	getTxns chan *wire.MsgGetBlockTxns
	// getData receives the inventory of each getdata the server peer
	// sends.
	getData chan *wire.InvVect
	// getHeaders receives each getheaders the server peer sends, headers
	// each headers message, and invs the blocks of each inv.
	getHeaders chan *wire.MsgGetHeaders
	headers    chan *wire.MsgHeaders
	invs       chan *wire.InvVect
	// pongs receives the nonce of each pong the server peer sends, and
	// cmpcts each compact block.
	pongs  chan uint64
	cmpcts chan *wire.MsgCmpctBlock
	// punished receives each ban score increase the sync manager asks
	// for, as its score and reason.
	punished chan string
}

// newCmpctHarness returns a harness whose peer has completed the handshake
// and is known to the sync manager.
func newCmpctHarness(t *testing.T) *cmpctHarness {
	t.Helper()
	useTestConfig(t, &config{BanThreshold: defaultBanThreshold})
	oldSyncLevel, oldTxmpLevel := syncLog.Level(), txmpLog.Level()
	syncLog.SetLevel(bchlog.LevelOff)
	txmpLog.SetLevel(bchlog.LevelOff)
	t.Cleanup(func() {
		syncLog.SetLevel(oldSyncLevel)
		txmpLog.SetLevel(oldTxmpLevel)
	})
	params := &chaincfg.RegressionNetParams
	chain, _ := newTestChainDB(t)
	// A recent tip makes the chain current, so blocks are requested as
	// compact blocks.
	tip := solvedBlock(t, chain, 0, nil)
	if _, _, err := chain.ProcessBlock(tip, blockchain.BFNone); err != nil {
		t.Fatal(err)
	}
	txPool := mempool.New(&mempool.Config{ChainParams: params})
	// The sync manager gets a copy of the regtest parameters, so that,
	// as on the other networks, it refuses blocks it did not request.
	syncParams := *params
	punished := make(chan string, 16)
	sm, err := netsync.New(&netsync.Config{
		PeerNotifier: misbehaviorRecorder{punished: punished},
		Chain:        chain,
		TxMemPool:    txPool,
		ChainParams:  &syncParams,
		MaxPeers:     8,
	})
	if err != nil {
		t.Fatal(err)
	}
	sm.Start()
	t.Cleanup(func() { _ = sm.Stop() })

	s := &server{
		chainParams:     params,
		chain:           chain,
		txMemPool:       txPool,
		syncManager:     sm,
		banPeers:        make(chan *serverPeer, 1),
		relayCmpctBlock: make(chan *wire.MsgCmpctBlock, 16),
	}
	sp := newServerPeer(s, false)
	// Only the listeners under test, as the server sets them up.
	listeners := newPeerConfig(sp).Listeners
	sp.Peer = peer.NewInboundPeer(&peer.Config{
		ChainParams:            params,
		ProtocolVersion:        peer.MaxProtocolVersion,
		TstAllowSelfConnection: true,
		Listeners: peer.MessageListeners{
			OnBlock:      listeners.OnBlock,
			OnBlockTxns:  listeners.OnBlockTxns,
			OnInv:        listeners.OnInv,
			OnHeaders:    listeners.OnHeaders,
			OnGetHeaders: listeners.OnGetHeaders,
			OnNotFound:   listeners.OnNotFound,
			OnRead:       listeners.OnRead,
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

	h := &cmpctHarness{s: s, sp: sp, remote: remote,
		getTxns:    make(chan *wire.MsgGetBlockTxns, 16),
		getData:    make(chan *wire.InvVect, 16),
		getHeaders: make(chan *wire.MsgGetHeaders, 16),
		headers:    make(chan *wire.MsgHeaders, 16),
		invs:       make(chan *wire.InvVect, 16),
		pongs:      make(chan uint64, 16),
		cmpcts:     make(chan *wire.MsgCmpctBlock, 16),
		punished:   punished}
	go func() {
		for {
			msg, _, err := wire.ReadMessage(remote, pver, params.Net)
			if err != nil {
				return
			}
			switch m := msg.(type) {
			case *wire.MsgGetBlockTxns:
				h.getTxns <- m
			case *wire.MsgGetData:
				for _, iv := range m.InvList {
					h.getData <- iv
				}
			case *wire.MsgGetHeaders:
				h.getHeaders <- m
			case *wire.MsgHeaders:
				h.headers <- m
			case *wire.MsgInv:
				for _, iv := range m.InvList {
					if iv.Type == wire.InvTypeBlock {
						h.invs <- iv
					}
				}
			case *wire.MsgPong:
				h.pongs <- m.Nonce
			case *wire.MsgCmpctBlock:
				h.cmpcts <- m
			}
		}
	}()

	done := make(chan struct{}, 1)
	sm.NewPeer(sp.Peer, done)
	<-done
	return h
}

// send writes msg to the server peer from the remote side.
func (h *cmpctHarness) send(t *testing.T, msg wire.Message) {
	t.Helper()
	err := wire.WriteMessage(h.remote, msg, wire.ProtocolVersion,
		h.s.chainParams.Net)
	if err != nil {
		t.Fatal(err)
	}
}

// request announces the block with its header from the remote side and waits
// for the compact block to be requested, so the block is requested from the
// peer.
func (h *cmpctHarness) request(t *testing.T, block *bchutil.Block) {
	t.Helper()
	h.requestAs(t, block, wire.InvTypeCmpctBlock)
}

// requestFull announces the block with its header from the remote side and
// waits for the full block to be requested, as a block is while another block
// is requested, or one that does not extend the tip.
func (h *cmpctHarness) requestFull(t *testing.T, block *bchutil.Block) {
	t.Helper()
	h.requestAs(t, block, wire.InvTypeBlock)
}

// requestAs announces the block with its header from the remote side and waits
// for it to be requested as the passed type of inventory.  The block's hash is
// computed here, before goroutines of the test may read it.
func (h *cmpctHarness) requestAs(t *testing.T, block *bchutil.Block,
	typ wire.InvType) {

	t.Helper()
	hash := *block.Hash()
	msg := wire.NewMsgHeaders()
	if err := msg.AddBlockHeader(&block.MsgBlock().Header); err != nil {
		t.Fatal(err)
	}
	h.send(t, msg)
	select {
	case iv := <-h.getData:
		if iv.Type != typ || iv.Hash != hash {
			t.Fatalf("getdata for %v, want %v %v", iv, typ, hash)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("block %v was not requested", hash)
	}
}

// expectGetHeaders waits for a getheaders up to stop.
func (h *cmpctHarness) expectGetHeaders(t *testing.T, stop chainhash.Hash) {
	t.Helper()
	select {
	case msg := <-h.getHeaders:
		if msg.HashStop != stop {
			t.Fatalf("getheaders up to %v, want %v", msg.HashStop, stop)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("no getheaders up to %v", stop)
	}
}

// process reconstructs msg in the background and returns a channel that is
// closed when that finishes.
func (h *cmpctHarness) process(msg *wire.MsgCmpctBlock) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		h.sp.processCompactBlock(msg)
		close(done)
	}()
	return done
}

// expectGetTxns waits for a getblocktxns for the block.
func (h *cmpctHarness) expectGetTxns(t *testing.T, hash chainhash.Hash) {
	t.Helper()
	select {
	case msg := <-h.getTxns:
		if msg.BlockHash != hash {
			t.Fatalf("getblocktxns for %v, want %v", msg.BlockHash, hash)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("no getblocktxns for %v", hash)
	}
}

// expectFullBlockRequest waits for a getdata for the full block.
func (h *cmpctHarness) expectFullBlockRequest(t *testing.T,
	hash chainhash.Hash) {

	t.Helper()
	select {
	case iv := <-h.getData:
		if iv.Type != wire.InvTypeBlock || iv.Hash != hash {
			t.Fatalf("getdata for %v, want block %v", iv, hash)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("block %v was not requested in full", hash)
	}
}

// expectNotRelayed ensures no compact block has been relayed.
func (h *cmpctHarness) expectNotRelayed(t *testing.T) {
	t.Helper()
	select {
	case msg := <-h.s.relayCmpctBlock:
		t.Fatalf("compact block %v relayed", msg.BlockHash())
	default:
	}
}

// expectRelayed waits for the compact blocks to be relayed, in any order.
func (h *cmpctHarness) expectRelayed(t *testing.T, hashes ...chainhash.Hash) {
	t.Helper()
	want := make(map[chainhash.Hash]bool)
	for _, hash := range hashes {
		want[hash] = true
	}
	for len(want) > 0 {
		select {
		case msg := <-h.s.relayCmpctBlock:
			hash := msg.BlockHash()
			if !want[hash] {
				t.Fatalf("unexpected relay of %v", hash)
			}
			delete(want, hash)
		case <-time.After(5 * time.Second):
			t.Fatalf("compact blocks %v not relayed", want)
		}
	}
}

// expectHaveBlock waits for the chain to have the block.
func (h *cmpctHarness) expectHaveBlock(t *testing.T, hash *chainhash.Hash) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		have, err := h.s.chain.HaveBlock(hash)
		if err != nil {
			t.Fatal(err)
		}
		if have {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("block %v was not processed", hash)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// waitDone waits for a reconstruction started with process to finish.
func waitDone(t *testing.T, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("compact block reconstruction did not finish")
	}
}

// shortIDsOnly returns a compact block for block that sends every
// transaction, including the coinbase, as a short ID.
func shortIDsOnly(t *testing.T, block *bchutil.Block) *wire.MsgCmpctBlock {
	t.Helper()
	known := make(map[chainhash.Hash]bool)
	for _, tx := range block.Transactions() {
		known[*tx.Hash()] = true
	}
	msg, err := wire.NewMsgCmpctBlockFromBlock(block.MsgBlock(), known)
	if err != nil {
		t.Fatal(err)
	}
	return msg
}

// blockTxnsFor returns a blocktxns with every transaction of block.
func blockTxnsFor(block *bchutil.Block) *wire.MsgBlockTxns {
	return wire.NewMsgBlockTxns(*block.Hash(),
		block.MsgBlock().Transactions)
}

// TestCompactBlocksWaitingTogether ensures two compact blocks from one peer
// that wait for missing transactions at the same time each get the reply
// for their own block, in either order of the replies.
func TestCompactBlocksWaitingTogether(t *testing.T) {
	t.Run("in order", func(t *testing.T) {
		testCompactBlocksWaitingTogether(t, false)
	})
	t.Run("reversed", func(t *testing.T) {
		testCompactBlocksWaitingTogether(t, true)
	})
}

func testCompactBlocksWaitingTogether(t *testing.T, reverse bool) {
	h := newCmpctHarness(t)
	first := solvedBlock(t, h.s.chain, 0, nil)
	second := solvedBlock(t, h.s.chain, -1, nil)
	h.request(t, first)
	h.requestFull(t, second)

	firstDone := h.process(shortIDsOnly(t, first))
	h.expectGetTxns(t, *first.Hash())
	secondDone := h.process(shortIDsOnly(t, second))
	h.expectGetTxns(t, *second.Hash())

	replies := []*bchutil.Block{first, second}
	if reverse {
		replies = []*bchutil.Block{second, first}
	}
	for _, block := range replies {
		h.send(t, blockTxnsFor(block))
	}
	waitDone(t, firstDone)
	waitDone(t, secondDone)
	// Both blocks are reconstructed and processed.  Only one is sure to be
	// relayed, as the other no longer extends the best chain once the
	// first is connected.
	h.expectHaveBlock(t, first.Hash())
	h.expectHaveBlock(t, second.Hash())
}

// TestCompactBlockWaitingTwice ensures a compact block the peer sends again
// while it waits for transactions is ignored, and that a blocktxns for a
// block nobody waits for is dropped.
func TestCompactBlockWaitingTwice(t *testing.T) {
	h := newCmpctHarness(t)
	block := solvedBlock(t, h.s.chain, 0, nil)
	other := solvedBlock(t, h.s.chain, -1, nil)
	msg := shortIDsOnly(t, block)
	h.request(t, block)

	done := h.process(msg)
	h.expectGetTxns(t, *block.Hash())
	waitDone(t, h.process(msg))
	select {
	case <-h.getTxns:
		t.Fatal("transactions requested twice")
	case <-time.After(100 * time.Millisecond):
	}

	h.send(t, blockTxnsFor(other))
	h.send(t, blockTxnsFor(block))
	h.expectRelayed(t, *block.Hash())
	waitDone(t, done)
	h.expectHaveBlock(t, block.Hash())

	// The relayed block answers getblocktxns from the peers it went to.
	if h.s.recentBlockByHash(block.Hash()) == nil {
		t.Fatal("the relayed block is not the recent block")
	}
}

// TestCompactBlockWaitEndsOnDisconnect ensures a compact block stops waiting
// for transactions when the peer disconnects.
func TestCompactBlockWaitEndsOnDisconnect(t *testing.T) {
	h := newCmpctHarness(t)
	block := solvedBlock(t, h.s.chain, 0, nil)

	done := h.process(shortIDsOnly(t, block))
	h.expectGetTxns(t, *block.Hash())
	close(h.sp.quit)
	waitDone(t, done)
	if h.sp.deliverCmpctReply(*block.Hash(), blockTxnsFor(block)) {
		t.Fatal("compact block still waiting")
	}
}

// TestRemoveCmpctWaiter ensures ending a wait that already ended returns the
// reply that ended it and leaves a newer wait for the same block alone, and
// that ending a current wait removes it.
func TestRemoveCmpctWaiter(t *testing.T) {
	sp := newServerPeer(&server{}, false)
	hash := chainhash.Hash{0x01}
	reply := &wire.MsgBlockTxns{BlockHash: hash}

	first, ok := sp.addCmpctWaiter(hash)
	if !ok {
		t.Fatal("first wait not added")
	}
	if _, ok := sp.addCmpctWaiter(hash); ok {
		t.Fatal("second wait added for the same block")
	}
	if !sp.deliverCmpctReply(hash, reply) {
		t.Fatal("reply not delivered")
	}
	second, ok := sp.addCmpctWaiter(hash)
	if !ok {
		t.Fatal("new wait not added")
	}
	if got := sp.removeCmpctWaiter(hash, first); got != wire.Message(reply) {
		t.Fatal("the reply that ended the wait was not returned")
	}
	if !sp.deliverCmpctReply(hash, reply) {
		t.Fatal("removing the ended wait removed the new one")
	}
	if got := <-second; got != wire.Message(reply) {
		t.Fatal("new wait got the wrong reply")
	}

	third, ok := sp.addCmpctWaiter(hash)
	if !ok {
		t.Fatal("third wait not added")
	}
	if sp.removeCmpctWaiter(hash, third) != nil || sp.cmpctWaiting(hash) {
		t.Fatal("ending a current wait returned a reply or left it")
	}
}

// TestCompactBlockFullBlockReply ensures a full block sent in reply to
// getblocktxns ends the wait of the compact block and is processed as the
// block requested from the peer.
func TestCompactBlockFullBlockReply(t *testing.T) {
	h := newCmpctHarness(t)
	block := solvedBlock(t, h.s.chain, 0, nil)
	h.request(t, block)

	done := h.process(shortIDsOnly(t, block))
	h.expectGetTxns(t, *block.Hash())
	h.send(t, block.MsgBlock())
	waitDone(t, done)
	h.expectHaveBlock(t, block.Hash())

	// The compact block itself is not relayed, as it was not
	// reconstructed.
	h.expectNotRelayed(t)
}

// TestBlockNotFoundForgotten ensures a block the peer reports as not found
// is no longer requested from it, so a later announcement requests it
// again.
func TestBlockNotFoundForgotten(t *testing.T) {
	h := newCmpctHarness(t)
	block := solvedBlock(t, h.s.chain, 0, nil)
	h.request(t, block)

	notFound := wire.NewMsgNotFound()
	if err := notFound.AddInvVect(wire.NewInvVect(wire.InvTypeCmpctBlock,
		block.Hash())); err != nil {
		t.Fatal(err)
	}
	h.send(t, notFound)
	h.request(t, block)
}

// TestCompactBlockWrongTransactions ensures a compact block whose
// reconstructed transactions don't match the merkle root is not relayed,
// and that the full block is requested and processed instead.  This covers
// wrong transactions from the compact block itself and from blocktxns.
func TestCompactBlockWrongTransactions(t *testing.T) {
	h := newCmpctHarness(t)
	block := solvedBlock(t, h.s.chain, 0, nil)
	other := solvedBlock(t, h.s.chain, -1, nil)
	wrongTx := other.MsgBlock().Transactions[0]
	h.request(t, block)

	// A prefilled transaction that is not the block's.
	prefilled := &wire.MsgCmpctBlock{
		Header:       block.MsgBlock().Header,
		PrefilledTxs: []*wire.PrefilledTx{{Index: 0, Tx: wrongTx}},
	}
	waitDone(t, h.process(prefilled))
	h.expectFullBlockRequest(t, *block.Hash())

	// A blocktxns with a transaction that is not the block's.
	done := h.process(shortIDsOnly(t, block))
	h.expectGetTxns(t, *block.Hash())
	h.send(t, wire.NewMsgBlockTxns(*block.Hash(), []*wire.MsgTx{wrongTx}))
	waitDone(t, done)
	h.expectFullBlockRequest(t, *block.Hash())
	h.expectNotRelayed(t)

	// The full block is accepted as the block requested from the peer.
	h.send(t, block.MsgBlock())
	h.expectHaveBlock(t, block.Hash())
}

// TestCompactBlockRepeatedTransaction ensures a reconstructed compact block
// that repeats its last transaction, which leaves the merkle root
// unchanged, is not relayed and the full block is requested instead.
func TestCompactBlockRepeatedTransaction(t *testing.T) {
	h := newCmpctHarness(t)
	msgBlock := *solvedBlock(t, h.s.chain, 0, nil).MsgBlock()
	var txs []*wire.MsgTx
	for i := byte(1); i <= 2; i++ {
		tx := wire.NewMsgTx(1)
		tx.AddTxIn(wire.NewTxIn(wire.NewOutPoint(&chainhash.Hash{i}, 0),
			nil))
		tx.AddTxOut(wire.NewTxOut(1, []byte{0x51}, wire.TokenData{}))
		txs = append(txs, tx)
	}

	// Three transactions have the same merkle root as the same three
	// with the last one repeated.
	msgBlock.Transactions = append(msgBlock.Transactions[:1], txs...)
	merkles := blockchain.BuildMerkleTreeStore(
		bchutil.NewBlock(&msgBlock).Transactions())
	msgBlock.Header.MerkleRoot = *merkles[len(merkles)-1]
	for blockchain.CheckHeaderProofOfWork(&msgBlock.Header,
		h.s.chainParams.PowLimit) != nil {

		msgBlock.Header.Nonce++
	}
	hash := msgBlock.BlockHash()
	repeated := append(txs, txs[1])
	msgBlock.Transactions = append(msgBlock.Transactions[:1], repeated...)
	h.request(t, bchutil.NewBlock(&msgBlock))

	done := h.process(shortIDsOnly(t, bchutil.NewBlock(&msgBlock)))
	h.expectGetTxns(t, hash)
	h.send(t, wire.NewMsgBlockTxns(hash, msgBlock.Transactions))
	waitDone(t, done)
	h.expectFullBlockRequest(t, hash)
	h.expectNotRelayed(t)
}

// TestCompactBlockSideChain ensures a compact block for a block on a side
// chain has its header checked against its own parent, not the tip, and, as it
// has no more work than the tip, has its header kept but is not reconstructed,
// as BCHN does (net_processing.cpp:3115-3129).  Its timestamp is after its
// parent's median time but not the tip's, so a check against the tip would
// refuse it.  Once announced, the block is requested in full and processed but
// not relayed.
func TestCompactBlockSideChain(t *testing.T) {
	h := newCmpctHarness(t)
	best := h.s.chain.BestSnapshot()
	tip, err := h.s.chain.BlockByHash(&best.Hash)
	if err != nil {
		t.Fatal(err)
	}
	// A sibling of the tip, paying one satoshi less.
	coinbase := tip.MsgBlock().Transactions[0].Copy()
	coinbase.TxOut[0].Value--
	msgBlock := wire.MsgBlock{
		Header:       tip.MsgBlock().Header,
		Transactions: []*wire.MsgTx{coinbase},
	}
	merkles := blockchain.BuildMerkleTreeStore(
		bchutil.NewBlock(&msgBlock).Transactions())
	msgBlock.Header.MerkleRoot = *merkles[len(merkles)-1]
	msgBlock.Header.Timestamp = best.MedianTime.Add(-time.Minute)
	for blockchain.CheckHeaderProofOfWork(&msgBlock.Header,
		h.s.chainParams.PowLimit) != nil {

		msgBlock.Header.Nonce++
	}
	block := bchutil.NewBlock(&msgBlock)

	msg, err := wire.NewMsgCmpctBlockFromBlock(&msgBlock, nil)
	if err != nil {
		t.Fatal(err)
	}
	waitDone(t, h.process(msg))
	if got := h.s.chain.BlocksToFetch(block.Hash()); len(got) != 1 ||
		got[0] != *block.Hash() {

		t.Fatal("the header of the compact block was not kept")
	}
	select {
	case iv := <-h.getData:
		t.Fatalf("getdata for %v", iv)
	case <-h.getTxns:
		t.Fatal("transactions requested for the compact block")
	case <-time.After(100 * time.Millisecond):
	}
	if have, _ := h.s.chain.HaveBlock(block.Hash()); have {
		t.Fatal("the compact block was processed")
	}

	h.requestFull(t, block)
	h.send(t, &msgBlock)
	h.expectHaveBlock(t, block.Hash())
	h.expectNotRelayed(t)
}

// TestCompactBlockRequestedNoMoreWork ensures a compact block requested from
// the peer that no longer has more work than the tip when it arrives, as
// another block on the same parent became the tip meanwhile, is fetched in
// full rather than reconstructed, as BCHN does (net_processing.cpp:3115-3129),
// so its request is answered.
func TestCompactBlockRequestedNoMoreWork(t *testing.T) {
	h := newCmpctHarness(t)
	block := solvedBlock(t, h.s.chain, 0, nil)
	sibling := solvedBlock(t, h.s.chain, -1, nil)
	h.request(t, block)
	if _, _, err := h.s.chain.ProcessBlock(sibling, blockchain.BFNone); err != nil {
		t.Fatal(err)
	}

	waitDone(t, h.process(shortIDsOnly(t, block)))
	h.expectFullBlockRequest(t, *block.Hash())
	select {
	case <-h.getTxns:
		t.Fatal("transactions requested for the compact block")
	default:
	}
}

// TestCompactBlockUnknownParent ensures a compact block whose parent is not
// known is not fetched in full, but has the headers leading to it requested,
// as BCHN does (net_processing.cpp:3039-3049), and is not relayed, with no
// punishment for the peer.
func TestCompactBlockUnknownParent(t *testing.T) {
	h := newCmpctHarness(t)
	block := solvedBlock(t, h.s.chain, 0, &chainhash.Hash{0x55})

	msg, err := wire.NewMsgCmpctBlockFromBlock(block.MsgBlock(), nil)
	if err != nil {
		t.Fatal(err)
	}
	waitDone(t, h.process(msg))
	h.expectGetHeaders(t, chainhash.Hash{})
	select {
	case iv := <-h.getData:
		t.Fatalf("getdata for %v", iv)
	case p := <-h.punished:
		t.Fatalf("the peer was punished: %s", p)
	case <-time.After(100 * time.Millisecond):
	}
	h.expectNotRelayed(t)
}

// TestCompactBlockKnownOrphan ensures a compact block for a block the chain
// holds as an orphan is neither fetched in full nor reconstructed again, and
// has no headers requested for it.  The chain was only asked whether it has
// the block once the parent was known, so each compact block for an orphan,
// one from every peer that relays it, fetched it again.
func TestCompactBlockKnownOrphan(t *testing.T) {
	h := newCmpctHarness(t)
	block := solvedBlock(t, h.s.chain, 0, &chainhash.Hash{0x55})
	_, isOrphan, err := h.s.chain.ProcessBlock(block, blockchain.BFNone)
	if err != nil || !isOrphan {
		t.Fatalf("the block is not an orphan: %v", err)
	}

	msg, err := wire.NewMsgCmpctBlockFromBlock(block.MsgBlock(), nil)
	if err != nil {
		t.Fatal(err)
	}
	waitDone(t, h.process(msg))
	select {
	case iv := <-h.getData:
		t.Fatalf("getdata for %v, whose block is a known orphan", iv)
	case msg := <-h.getHeaders:
		t.Fatalf("getheaders up to %v for a known orphan", msg.HashStop)
	case <-h.getTxns:
		t.Fatal("transactions requested for a known orphan")
	case <-time.After(100 * time.Millisecond):
	}
}

// TestCompactBlockKnownForgetsRequest ensures a compact block for a block the
// chain got otherwise forgets the block's request from the peer.  A full block
// the peer sends afterwards is then one it was not asked for, and the peer is
// disconnected for it.
func TestCompactBlockKnownForgetsRequest(t *testing.T) {
	h := newCmpctHarness(t)
	block := solvedBlock(t, h.s.chain, 0, nil)
	h.request(t, block)
	if _, _, err := h.s.chain.ProcessBlock(block, blockchain.BFNone); err != nil {
		t.Fatal(err)
	}

	waitDone(t, h.process(shortIDsOnly(t, block)))
	h.send(t, block.MsgBlock())
	disconnected := make(chan struct{})
	go func() {
		h.sp.WaitForDisconnect()
		close(disconnected)
	}()
	select {
	case <-disconnected:
	case <-time.After(5 * time.Second):
		t.Fatal("the block was still requested from the peer")
	}
}

// TestCompactBlockRelayedGetDataWaits ensures a block relayed as a compact
// block before it was processed is recorded as being processed until it has
// been, so a getdata for it waits for that.
func TestCompactBlockRelayedGetDataWaits(t *testing.T) {
	h := newCmpctHarness(t)
	h.s.relayCmpctBlock = make(chan *wire.MsgCmpctBlock)
	block := solvedBlock(t, h.s.chain, 0, nil)
	h.request(t, block)
	msg, err := wire.NewMsgCmpctBlockFromBlock(block.MsgBlock(), nil)
	if err != nil {
		t.Fatal(err)
	}

	// Holding the peer's block processing lock keeps the block from being
	// processed once it is relayed.
	h.sp.processBlockMtx.Lock()
	done := h.process(msg)
	select {
	case <-h.s.relayCmpctBlock:
	case <-time.After(5 * time.Second):
		t.Fatal("the compact block was not relayed")
	}
	checked := make(chan error, 1)
	go func() { checked <- h.s.checkBlockToSend(h.sp, block.Hash()) }()
	select {
	case err := <-checked:
		t.Fatalf("a getdata did not wait for the relayed block: %v", err)
	case <-time.After(100 * time.Millisecond):
	}

	h.sp.processBlockMtx.Unlock()
	waitDone(t, done)
	select {
	case err := <-checked:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a getdata still waits after the block was processed")
	}
	if n := len(h.s.processingBlocks); n != 0 {
		t.Fatalf("%d blocks still recorded as being processed", n)
	}
}

// TestBlockProcessingRelayedTwice ensures a block relayed for two peers before
// it was processed is waited for until it was processed for both.
func TestBlockProcessingRelayedTwice(t *testing.T) {
	s := &server{chain: newTestChain(t)}
	sp := newServerPeer(s, false)
	hash := chainhash.Hash{0x07}
	first := s.blockProcessing(hash)
	second := s.blockProcessing(hash)
	first()

	checked := make(chan error, 1)
	go func() { checked <- s.checkBlockToSend(sp, &hash) }()
	select {
	case err := <-checked:
		t.Fatalf("the block was no longer waited for after the first "+
			"peer: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	second()
	select {
	case err := <-checked:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the block was still waited for after both peers")
	}
	if n := len(s.processingBlocks); n != 0 {
		t.Fatalf("%d blocks still recorded as being processed", n)
	}
}

// TestCompactBlockRelayAfterQuit ensures a compact block reconstructed after
// the peer handler stopped is processed without being relayed, rather than
// waiting forever for the peer handler to take the relay.
func TestCompactBlockRelayAfterQuit(t *testing.T) {
	h := newCmpctHarness(t)
	h.s.relayCmpctBlock = make(chan *wire.MsgCmpctBlock)
	h.s.quit = make(chan struct{})
	close(h.s.quit)
	block := solvedBlock(t, h.s.chain, 0, nil)
	h.request(t, block)
	msg, err := wire.NewMsgCmpctBlockFromBlock(block.MsgBlock(), nil)
	if err != nil {
		t.Fatal(err)
	}
	waitDone(t, h.process(msg))
	h.expectHaveBlock(t, block.Hash())
}

// TestVerAckAfterQuit ensures a peer that completes its handshake after the
// peer handler stopped does not wait forever for a direct relay slot.
func TestVerAckAfterQuit(t *testing.T) {
	s := &server{
		newPeers:                make(chan *serverPeer, 1),
		maybeAddDirectRelayPeer: make(chan *maybeAddDirectRelayPeerMsg),
		quit:                    make(chan struct{}),
	}
	close(s.quit)
	sp := newServerPeer(s, false)
	sp.Peer = peer.NewInboundPeer(&peer.Config{
		ChainParams: &chaincfg.RegressionNetParams,
	})
	sp.setSupportsCompactBlocks(true)
	done := make(chan struct{})
	go func() {
		sp.OnVerAck(sp.Peer, wire.NewMsgVerAck())
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the handshake still waits for a direct relay slot " +
			"after the server quit")
	}
}

// TestDirectRelaySlotNotForGonePeer ensures a direct relay slot is not given
// to a peer that is already gone, as one turned away at the peer limit can
// ask for it after its disconnect was handled, and the slot would then never
// be freed.
func TestDirectRelaySlotNotForGonePeer(t *testing.T) {
	h := newCmpctHarness(t)
	s := &server{}
	state := &peerState{directRelayPeers: make(map[int32]*serverPeer)}
	resp := make(chan bool, 1)

	gone := newServerPeer(s, false)
	gone.Peer = peer.NewInboundPeer(&peer.Config{
		ChainParams: &chaincfg.RegressionNetParams,
	})
	s.handleMaybeAddDirectRelayPeer(state,
		&maybeAddDirectRelayPeerMsg{peer: gone, response: resp})
	if <-resp || len(state.directRelayPeers) != 0 {
		t.Fatal("a peer that is gone got a direct relay slot")
	}

	s.handleMaybeAddDirectRelayPeer(state,
		&maybeAddDirectRelayPeerMsg{peer: h.sp, response: resp})
	if !<-resp || len(state.directRelayPeers) != 1 {
		t.Fatal("a connected peer got no direct relay slot")
	}
}

// TestCompactBlockTooManyTxs ensures a compact block describing more
// transactions than fit in the next block's size limit is dropped before it
// is decoded, and its request is forgotten so the block can be requested
// again.
func TestCompactBlockTooManyTxs(t *testing.T) {
	h := newCmpctHarness(t)
	block := solvedBlock(t, h.s.chain, 0, nil)
	h.request(t, block)
	header := block.MsgBlock().Header
	limit, err := h.s.chain.NextBlockSizeLimit(&header.PrevBlock)
	if err != nil {
		t.Fatal(err)
	}
	msg := &wire.MsgCmpctBlock{
		Header:   header,
		ShortIDs: make([][wire.ShortIDSize]byte, limit/blockchain.MinTransactionSize+1),
	}

	waitDone(t, h.process(msg))
	select {
	case <-h.getTxns:
		t.Fatal("transactions requested for an oversized compact block")
	case <-time.After(100 * time.Millisecond):
	}
	h.request(t, block)
}

// TestCompactBlockAlreadyKnown ensures a compact block for a block the chain
// already has is not reconstructed.
func TestCompactBlockAlreadyKnown(t *testing.T) {
	h := newCmpctHarness(t)
	best := h.s.chain.BestSnapshot()
	tip, err := h.s.chain.BlockByHash(&best.Hash)
	if err != nil {
		t.Fatal(err)
	}
	waitDone(t, h.process(shortIDsOnly(t, tip)))
	select {
	case <-h.getTxns:
		t.Fatal("transactions requested for a known block")
	case <-time.After(100 * time.Millisecond):
	}
	h.expectNotRelayed(t)
}

// TestCompactBlocksInFlightLimit ensures at most two compact blocks from a
// peer are reconstructed at a time, which bounds the memory a peer can make
// waiting compact blocks hold.  A compact block dropped at the limit has its
// full block requested, unless it is known.
func TestCompactBlocksInFlightLimit(t *testing.T) {
	h := newCmpctHarness(t)
	best := h.s.chain.BestSnapshot()
	tip, err := h.s.chain.BlockByHash(&best.Hash)
	if err != nil {
		t.Fatal(err)
	}
	blocks := make(map[chainhash.Hash]*bchutil.Block)
	var msgs []*wire.MsgCmpctBlock
	for i := range 3 {
		block := solvedBlock(t, h.s.chain, -int64(i), nil)
		blocks[*block.Hash()] = block
		if i == 0 {
			h.request(t, block)
		} else {
			h.requestFull(t, block)
		}
		msgs = append(msgs, shortIDsOnly(t, block))
	}
	for _, msg := range msgs {
		h.sp.OnCmpctBlock(nil, msg)
	}
	h.sp.OnCmpctBlock(nil, shortIDsOnly(t, tip))

	var waiting []chainhash.Hash
	for done := false; !done; {
		select {
		case msg := <-h.getTxns:
			waiting = append(waiting, msg.BlockHash)
		case <-time.After(500 * time.Millisecond):
			done = true
		}
	}
	for _, hash := range waiting {
		h.send(t, blockTxnsFor(blocks[hash]))
	}
	if len(waiting) != 2 {
		t.Fatalf("%d compact blocks waited for transactions at once, "+
			"want 2", len(waiting))
	}

	// The dropped block is requested in full, and processed as the block
	// requested from the peer.  The known tip is not requested.
	for _, hash := range waiting {
		h.expectHaveBlock(t, &hash)
		delete(blocks, hash)
	}
	for hash, block := range blocks {
		h.expectFullBlockRequest(t, hash)
		select {
		case iv := <-h.getData:
			t.Fatalf("getdata for %v", iv)
		case <-time.After(100 * time.Millisecond):
		}
		h.send(t, block.MsgBlock())
		h.expectHaveBlock(t, &hash)
	}
}

// TestCompactBlockInvalidNotRelayed ensures a compact block that fails the
// checks needing no inputs, here for holding two coinbases, is not relayed,
// as BCHN relays a block before storing it only once its CheckBlock and
// ContextualCheckBlock pass.
func TestCompactBlockInvalidNotRelayed(t *testing.T) {
	h := newCmpctHarness(t)
	block := twoCoinbasesBlock(t, h)
	h.request(t, block)

	done := h.process(shortIDsOnly(t, block))
	h.expectGetTxns(t, *block.Hash())
	h.send(t, blockTxnsFor(block))
	waitDone(t, done)
	h.expectNotRelayed(t)

	// BIP 152 lets a peer relay a compact block once it has checked only
	// the header, so, as in BCHN, the peer is not punished for it.
	select {
	case p := <-h.punished:
		t.Fatalf("the peer of an invalid compact block was punished: %s", p)
	default:
	}
}

// TestInvalidBlockMessagePunished ensures the peer that sent an invalid block
// it was asked for in a block message is punished with BCHN's score.
func TestInvalidBlockMessagePunished(t *testing.T) {
	h := newCmpctHarness(t)
	block := twoCoinbasesBlock(t, h)
	h.request(t, block)
	h.send(t, block.MsgBlock())
	select {
	case p := <-h.punished:
		if p != "100 bad-tx-coinbase" {
			t.Fatalf("punished %s, want 100 bad-tx-coinbase", p)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the peer of an invalid block was not punished")
	}
}

// twoCoinbasesBlock returns a block on the harness's tip that fails the
// checks needing no inputs, for holding two coinbases.
func twoCoinbasesBlock(t *testing.T, h *cmpctHarness) *bchutil.Block {
	t.Helper()
	msgBlock := *solvedBlock(t, h.s.chain, 0, nil).MsgBlock()
	second := msgBlock.Transactions[0].Copy()
	second.TxOut[0].Value--
	msgBlock.Transactions = append(msgBlock.Transactions, second)
	merkles := blockchain.BuildMerkleTreeStore(
		bchutil.NewBlock(&msgBlock).Transactions())
	msgBlock.Header.MerkleRoot = *merkles[len(merkles)-1]
	for blockchain.CheckHeaderProofOfWork(&msgBlock.Header,
		h.s.chainParams.PowLimit) != nil {

		msgBlock.Header.Nonce++
	}
	return bchutil.NewBlock(&msgBlock)
}

// shortenCmpctTxnsTimeout makes compact blocks wait briefly for missing
// transactions for the rest of the test.
func shortenCmpctTxnsTimeout(t *testing.T) {
	old := cmpctTxnsTimeout
	cmpctTxnsTimeout = 100 * time.Millisecond
	t.Cleanup(func() { cmpctTxnsTimeout = old })
}

// TestCompactBlockLateFullBlock ensures a full block that answers a
// getblocktxns after the compact block stopped waiting, as BCHN sends for a
// block that is not its most recent one, is still taken as requested, so the
// peer is not disconnected for it.
func TestCompactBlockLateFullBlock(t *testing.T) {
	shortenCmpctTxnsTimeout(t)
	h := newCmpctHarness(t)
	block := solvedBlock(t, h.s.chain, 0, nil)
	h.request(t, block)

	done := h.process(shortIDsOnly(t, block))
	h.expectGetTxns(t, *block.Hash())
	waitDone(t, done)
	h.send(t, block.MsgBlock())
	h.expectHaveBlock(t, block.Hash())
	if !h.sp.Connected() {
		t.Fatal("peer was disconnected for the late block")
	}
}

// TestCompactBlockLateBlockTxns ensures a compact block whose wait for
// transactions times out has its full block requested, keeping the request,
// and that a blocktxns arriving later is ignored, as BCHN ignores a blocktxn
// it does not expect.  The late blocktxns used to forget the request, and
// nothing asked for the block again.
func TestCompactBlockLateBlockTxns(t *testing.T) {
	shortenCmpctTxnsTimeout(t)
	h := newCmpctHarness(t)
	block := solvedBlock(t, h.s.chain, 0, nil)
	h.request(t, block)

	done := h.process(shortIDsOnly(t, block))
	h.expectGetTxns(t, *block.Hash())
	waitDone(t, done)
	h.expectFullBlockRequest(t, *block.Hash())
	h.send(t, blockTxnsFor(block))
	h.send(t, block.MsgBlock())
	h.expectHaveBlock(t, block.Hash())
	if !h.sp.Connected() {
		t.Fatal("peer was disconnected for the block it was asked for")
	}
}

// TestCompactBlockReplyAsWaitTimesOut ensures a blocktxns delivered just as
// the compact block's wait for it times out is used.  It was lost, with the
// request kept, so the block was not processed and the peer was eventually
// disconnected for not sending it.
func TestCompactBlockReplyAsWaitTimesOut(t *testing.T) {
	shortenCmpctTxnsTimeout(t)
	h := newCmpctHarness(t)
	block := solvedBlock(t, h.s.chain, 0, nil)
	h.request(t, block)

	cmpctTxnsTimeoutHook = func() {
		cmpctTxnsTimeoutHook = nil
		h.sp.deliverCmpctReply(*block.Hash(), blockTxnsFor(block))
	}
	t.Cleanup(func() { cmpctTxnsTimeoutHook = nil })
	done := h.process(shortIDsOnly(t, block))
	h.expectGetTxns(t, *block.Hash())
	waitDone(t, done)
	h.expectHaveBlock(t, block.Hash())
}

// TestCompactBlockTimeoutKnownBlock ensures a compact block whose wait for
// transactions times out after the block arrived otherwise does not have its
// full block requested.
func TestCompactBlockTimeoutKnownBlock(t *testing.T) {
	shortenCmpctTxnsTimeout(t)
	h := newCmpctHarness(t)
	block := solvedBlock(t, h.s.chain, 0, nil)
	h.request(t, block)

	done := h.process(shortIDsOnly(t, block))
	h.expectGetTxns(t, *block.Hash())
	if _, _, err := h.s.chain.ProcessBlock(block, blockchain.BFNone); err != nil {
		t.Fatal(err)
	}
	waitDone(t, done)
	select {
	case iv := <-h.getData:
		t.Fatalf("getdata for %v", iv)
	case <-time.After(100 * time.Millisecond):
	}
}

// answerPeerQueries has the harness's server answer queries for its peers as
// its peer handler does, so that a punishment of the peer reaches its ban
// score, and returns the number of queries answered.
func (h *cmpctHarness) answerPeerQueries(t *testing.T) *atomic.Int32 {
	h.s.query = make(chan interface{})
	quit := make(chan struct{})
	h.s.quit = quit
	t.Cleanup(func() { close(quit) })
	var answered atomic.Int32
	go func() {
		for {
			select {
			case msg := <-h.s.query:
				if q, ok := msg.(getPeersMsg); ok {
					answered.Add(1)
					q.reply <- []*serverPeer{h.sp}
				}
			case <-quit:
				return
			}
		}
	}()
	return &answered
}

// TestCompactBlockInvalidHeaderPunished ensures the peer that sent a compact
// block whose header breaks a rule is punished with BCHN's score for the
// rule, as BCHN punishes an invalid header in a cmpctblock
// (net_processing.cpp:3058-3070), and not for a header too far in the
// future, which BCHN scores 0.
func TestCompactBlockInvalidHeaderPunished(t *testing.T) {
	tests := []struct {
		name   string
		change func(header *wire.BlockHeader)
		want   string
	}{{
		name: "hash above the target",
		change: func(header *wire.BlockHeader) {
			for blockchain.CheckHeaderProofOfWork(header,
				chaincfg.RegressionNetParams.PowLimit) == nil {

				header.Nonce++
			}
		},
		want: "persistent 50 + transient 0",
	}, {
		name: "wrong difficulty",
		change: func(header *wire.BlockHeader) {
			header.Bits = 0x1f7fffff
			solveHeader(header)
		},
		want: "persistent 100 + transient 0",
	}, {
		name: "too far in the future",
		change: func(header *wire.BlockHeader) {
			header.Timestamp = time.Unix(time.Now().Add(3*time.Hour).
				Unix(), 0)
			solveHeader(header)
		},
	}}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			h := newCmpctHarness(t)
			// With a ban threshold above the scores, the punishment
			// reads the configuration only before raising the score,
			// which the test waits for, so it doesn't race with the
			// configuration being restored when the test ends.
			useTestConfig(t, &config{BanThreshold: 1000})
			queries := h.answerPeerQueries(t)
			block := solvedBlock(t, h.s.chain, 0, nil)
			msg := shortIDsOnly(t, block)
			test.change(&msg.Header)

			waitDone(t, h.process(msg))
			if test.want == "" {
				time.Sleep(100 * time.Millisecond)
				if n := queries.Load(); n != 0 {
					t.Fatalf("the peer was punished %d times", n)
				}
				return
			}
			deadline := time.Now().Add(5 * time.Second)
			for !strings.HasPrefix(h.sp.banScore.String(), test.want) {
				if time.Now().After(deadline) {
					t.Fatalf("ban score %s, want %s",
						h.sp.banScore.String(), test.want)
				}
				time.Sleep(10 * time.Millisecond)
			}
			select {
			case <-h.getTxns:
				t.Fatal("transactions requested for the compact block")
			case iv := <-h.getData:
				t.Fatalf("getdata for %v", iv)
			default:
			}
		})
	}
}

// solveHeader finds a nonce that gives the header valid proof of work.
func solveHeader(header *wire.BlockHeader) {
	header.Nonce = 0
	for blockchain.CheckHeaderProofOfWork(header,
		chaincfg.RegressionNetParams.PowLimit) != nil {

		header.Nonce++
	}
}

// TestCompactBlockTooNewAsksAgain ensures the headers after the tip are asked
// for again after a compact block refused as too far in the future, though the
// request repeats the one before.  The node otherwise never got that block.
func TestCompactBlockTooNewAsksAgain(t *testing.T) {
	h := newCmpctHarness(t)
	askHeaders := func() {
		locator, err := h.s.chain.LatestBlockLocator()
		if err != nil {
			t.Fatal(err)
		}
		if err := h.sp.PushGetHeadersMsg(locator, &chainhash.Hash{}); err != nil {
			t.Fatal(err)
		}
	}
	askHeaders()
	h.expectGetHeaders(t, chainhash.Hash{})
	askHeaders()
	select {
	case <-h.getHeaders:
		t.Fatal("a repeated getheaders was sent")
	case <-time.After(100 * time.Millisecond):
	}

	msg := shortIDsOnly(t, solvedBlock(t, h.s.chain, 0, nil))
	msg.Header.Timestamp = time.Unix(time.Now().Add(3*time.Hour).Unix(), 0)
	solveHeader(&msg.Header)
	waitDone(t, h.process(msg))

	next, err := wire.NewMsgCmpctBlockFromBlock(solvedBlock(t, h.s.chain, 0,
		&chainhash.Hash{0x55}).MsgBlock(), nil)
	if err != nil {
		t.Fatal(err)
	}
	waitDone(t, h.process(next))
	h.expectGetHeaders(t, chainhash.Hash{})
}
