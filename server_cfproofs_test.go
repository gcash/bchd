// Copyright (c) 2026 The bchd developers
// Use of this source code is governed by an ISC
// license that can be found in the LICENSE file.

package main

import (
	"fmt"
	"net"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gcash/bchd/blockchain"
	"github.com/gcash/bchd/blockchain/indexers"
	"github.com/gcash/bchd/chaincfg"
	"github.com/gcash/bchd/chaincfg/chainhash"
	"github.com/gcash/bchd/database"
	"github.com/gcash/bchd/mining"
	"github.com/gcash/bchd/netsync"
	"github.com/gcash/bchd/peer"
	"github.com/gcash/bchd/txscript"
	"github.com/gcash/bchd/wire"
	"github.com/gcash/bchlog"
	"github.com/gcash/bchutil"
	"github.com/gcash/bchutil/gcs/builder"
)

// newCFProofTestChain returns a regtest chain backed by a database holding a
// script filter index.
func newCFProofTestChain(t *testing.T) (*blockchain.BlockChain, database.DB,
	*indexers.ScriptFilterIndex, *chaincfg.Params) {
	t.Helper()
	oldIndxLog := indxLog
	oldPeerLog := peerLog
	oldSyncLevel := syncLog.Level()
	indxLog = bchlog.Disabled
	peerLog = bchlog.Disabled
	syncLog.SetLevel(bchlog.LevelOff)
	blockchain.UseLogger(bchlog.Disabled)
	database.UseLogger(bchlog.Disabled)
	indexers.UseLogger(bchlog.Disabled)
	mining.UseLogger(bchlog.Disabled)
	t.Cleanup(func() {
		indxLog = oldIndxLog
		peerLog = oldPeerLog
		syncLog.SetLevel(oldSyncLevel)
		blockchain.UseLogger(chanLog)
		database.UseLogger(bcdbLog)
		indexers.UseLogger(oldIndxLog)
		mining.UseLogger(minrLog)
	})

	useTestConfig(t, &config{BanThreshold: defaultBanThreshold})
	params := &chaincfg.RegressionNetParams
	db, err := database.Create("ffldb", t.TempDir(), params.Net)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	idx := indexers.NewScriptFilterIndex(db, params)
	chain, err := blockchain.New(&blockchain.Config{
		DB:                 db,
		ChainParams:        params,
		TimeSource:         blockchain.NewMedianTime(),
		UtxoCacheMaxSize:   16 * 1024 * 1024,
		ExcessiveBlockSize: 32000000,
		IndexManager:       indexers.NewManager(db, []indexers.Indexer{idx}),
	})
	if err != nil {
		t.Fatal(err)
	}
	return chain, db, idx, params
}

// startCFProofTestServer builds a server backed by chain and its script filter
// index and starts a netsync manager reporting IsCurrent() == true.
func startCFProofTestServer(t *testing.T, chain *blockchain.BlockChain,
	db database.DB, idx *indexers.ScriptFilterIndex,
	params *chaincfg.Params) *server {

	t.Helper()
	s := &server{
		chainParams:       params,
		chain:             chain,
		scriptFilterIndex: idx,
		scriptLeaves:      newScriptLeavesCache(scriptLeavesKept),
		services:          defaultServices,
		banPeers:          make(chan *serverPeer, 4),
		quit:              make(chan struct{}),
	}
	sm, err := netsync.New(&netsync.Config{
		PeerNotifier: s,
		Chain:        chain,
		ChainParams:  params,
		MaxPeers:     defaultMaxPeers,
	})
	if err != nil {
		t.Fatal(err)
	}
	s.syncManager = sm
	sm.Start()
	t.Cleanup(func() {
		_ = sm.Stop()
	})
	if !sm.IsCurrent() {
		t.Fatal("expected regtest syncManager to report IsCurrent() == true")
	}
	return s
}

// newCFProofTestServer builds a server backed by a regtest chain, a real
// script filter index holding genesis and two mined blocks, and a running
// netsync manager reporting IsCurrent() == true.
func newCFProofTestServer(t *testing.T) (*server, *blockchain.BlockChain, database.DB, *chainhash.Hash, *chainhash.Hash) {
	t.Helper()
	chain, db, idx, params := newCFProofTestChain(t)
	blk1 := solvedBlock(t, chain, 0, nil)
	isMain, isOrphan, err := chain.ProcessBlock(blk1, blockchain.BFNone)
	if err != nil || !isMain || isOrphan {
		t.Fatalf("ProcessBlock blk1: main=%v orphan=%v err=%v", isMain, isOrphan, err)
	}
	blk2 := solvedBlock(t, chain, 0, nil)
	isMain, isOrphan, err = chain.ProcessBlock(blk2, blockchain.BFNone)
	if err != nil || !isMain || isOrphan {
		t.Fatalf("ProcessBlock blk2: main=%v orphan=%v err=%v", isMain, isOrphan, err)
	}
	s := startCFProofTestServer(t, chain, db, idx, params)
	return s, chain, db, blk1.Hash(), blk2.Hash()
}

// attachCFProofPeer connects an inbound serverPeer backed by net.Pipe and
// completes the version/verack handshake, returning the peer and remote conn.
func attachCFProofPeer(t *testing.T, s *server) (*serverPeer, net.Conn) {
	t.Helper()
	return attachCFProofPeerListeners(t, s, nil)
}

// attachCFProofPeerListeners is attachCFProofPeer with the listeners passed to
// change, if not nil, before the peer starts.
func attachCFProofPeerListeners(t *testing.T, s *server,
	change func(*peer.MessageListeners)) (*serverPeer, net.Conn) {

	t.Helper()
	params := s.chainParams
	sp := newServerPeer(s, false)
	all := newPeerConfig(sp).Listeners
	listeners := peer.MessageListeners{
		OnGetCFRange: all.OnGetCFRange,
		OnGetCFProof: all.OnGetCFProof,
	}
	if change != nil {
		change(&listeners)
	}
	sp.Peer = peer.NewInboundPeer(&peer.Config{
		ChainParams:            params,
		ProtocolVersion:        peer.MaxProtocolVersion,
		Services:               s.services,
		TstAllowSelfConnection: true,
		Listeners:              listeners,
	})
	local, remote := net.Pipe()
	sp.AssociateConnection(&addrConn{Conn: local,
		remote: &net.TCPAddr{IP: net.ParseIP("10.0.0.1"), Port: 18444}})
	t.Cleanup(func() {
		sp.Disconnect()
		_ = remote.Close()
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
	return sp, remote
}

// sendAndWaitPong sends msg followed by a ping and returns any messages
// received before the matching pong. Writes happen in a goroutine because
// net.Pipe is unbuffered and handlers wait on <-done before reading the next
// message.
func sendAndWaitPong(t *testing.T, remote net.Conn, netID wire.BitcoinNet, msg wire.Message, nonce uint64) []wire.Message {
	t.Helper()
	pver := wire.ProtocolVersion
	writeErr := make(chan error, 1)
	go func() {
		if err := wire.WriteMessage(remote, msg, pver, netID); err != nil {
			writeErr <- err
			return
		}
		writeErr <- wire.WriteMessage(remote, wire.NewMsgPing(nonce), pver, netID)
	}()
	var got []wire.Message
	_ = remote.SetReadDeadline(time.Now().Add(5 * time.Second))
	defer func() { _ = remote.SetReadDeadline(time.Time{}) }()
	for {
		reply, _, err := wire.ReadMessage(remote, pver, netID)
		if err != nil {
			t.Fatalf("ReadMessage: %v", err)
		}
		if pong, ok := reply.(*wire.MsgPong); ok && pong.Nonce == nonce {
			if err := <-writeErr; err != nil {
				t.Fatalf("WriteMessage: %v", err)
			}
			return got
		}
		got = append(got, reply)
	}
}

// TestScriptFilterLeavesRootMismatch verifies that scriptFilterLeaves refuses
// to return or cache a rebuilt tree whose root differs from the stored filter
// root, names --dropscriptfilterindex in the error, and that OnGetCFRange and
// OnGetCFProof send no reply for the mismatched block.
func TestScriptFilterLeavesRootMismatch(t *testing.T) {
	s, _, db, blk1Hash, _ := newCFProofTestServer(t)

	// Corrupt the stored root bytes in the script filter bucket directly.
	err := db.Update(func(dbTx database.Tx) error {
		parent := dbTx.Metadata().Bucket([]byte("scriptfilterindexparentbucket"))
		filters := parent.Bucket([]byte("cf1byhashidx"))
		orig := filters.Get(blk1Hash[:])
		bad := make([]byte, len(orig))
		copy(bad, orig)
		bad[0] ^= 0xff
		return filters.Put(blk1Hash[:], bad)
	})
	if err != nil {
		t.Fatal(err)
	}

	entry, built, err := s.scriptFilterLeaves(blk1Hash)
	if err == nil || entry != nil || !built {
		t.Fatalf("got entry=%v built=%v err=%v, want nil, true, error", entry, built, err)
	}
	if !strings.Contains(err.Error(), "--dropscriptfilterindex") {
		t.Fatalf("error %q does not mention --dropscriptfilterindex", err)
	}
	// Must not be cached.
	s.scriptLeaves.mtx.Lock()
	kept := s.scriptLeaves.kept
	s.scriptLeaves.mtx.Unlock()
	if kept != nil {
		t.Fatal("mismatched entry was cached")
	}

	// P2P handlers must refuse to answer both getcfrange and getcfproof.
	_, remote := attachCFProofPeer(t, s)
	got := sendAndWaitPong(t, remote, s.chainParams.Net,
		wire.NewMsgGetCFRange(wire.GCSFilterScripts, blk1Hash, 0, [32]byte{}), 1)
	if len(got) != 0 {
		t.Fatalf("OnGetCFRange replied with %d messages (%T) on root mismatch, want 0", len(got), got[0])
	}
	got = sendAndWaitPong(t, remote, s.chainParams.Net,
		wire.NewMsgGetCFProof(wire.GCSFilterScripts, blk1Hash, 0), 2)
	if len(got) != 0 {
		t.Fatalf("OnGetCFProof replied with %d messages (%T) on root mismatch, want 0", len(got), got[0])
	}
}

// TestCFProofBanScoreAndBackpressure verifies that every valid request pays
// cfTreeRequestBanScore, cache-miss builds pay cfTreeBuildBanScore on top,
// and OnGetCFRange/OnGetCFProof wait for each reply to drain before reading
// the next message from the peer.
func TestCFProofBanScoreAndBackpressure(t *testing.T) {
	s, _, _, blk1Hash, blk2Hash := newCFProofTestServer(t)
	sp, remote := attachCFProofPeer(t, s)

	// 1. Cache miss on blk1 adds cfTreeRequestBanScore + cfTreeBuildBanScore (11).
	got := sendAndWaitPong(t, remote, s.chainParams.Net,
		wire.NewMsgGetCFRange(wire.GCSFilterScripts, blk1Hash, 0, [32]byte{}), 1)
	if len(got) != 1 {
		t.Fatalf("first getcfrange got %d replies, want 1", len(got))
	}
	if _, ok := got[0].(*wire.MsgCFRange); !ok {
		t.Fatalf("first getcfrange got %T, want *wire.MsgCFRange", got[0])
	}
	if score := sp.banScore.Int(); score != cfTreeRequestBanScore+cfTreeBuildBanScore {
		t.Fatalf("ban score after cache miss %d, want %d", score, cfTreeRequestBanScore+cfTreeBuildBanScore)
	}

	// 2. Cache hit on blk1 getcfrange adds cfTreeRequestBanScore (1).
	before := sp.banScore.Int()
	got = sendAndWaitPong(t, remote, s.chainParams.Net,
		wire.NewMsgGetCFRange(wire.GCSFilterScripts, blk1Hash, 0, [32]byte{}), 2)
	if len(got) != 1 {
		t.Fatalf("second getcfrange got %d replies, want 1", len(got))
	}
	if score := sp.banScore.Int(); score != before+cfTreeRequestBanScore {
		t.Fatalf("ban score after cached getcfrange %d, want %d", score, before+cfTreeRequestBanScore)
	}

	// 3. Cache hit on blk1 getcfproof adds cfTreeRequestBanScore (1).
	before = sp.banScore.Int()
	got = sendAndWaitPong(t, remote, s.chainParams.Net,
		wire.NewMsgGetCFProof(wire.GCSFilterScripts, blk1Hash, 0), 3)
	if len(got) != 1 {
		t.Fatalf("cached getcfproof got %d replies, want 1", len(got))
	}
	if _, ok := got[0].(*wire.MsgCFProof); !ok {
		t.Fatalf("cached getcfproof got %T, want *wire.MsgCFProof", got[0])
	}
	if score := sp.banScore.Int(); score != before+cfTreeRequestBanScore {
		t.Fatalf("ban score after cached getcfproof %d, want %d", score, before+cfTreeRequestBanScore)
	}

	// 4. Backpressure: use a fresh peer with blk1 already kept. Send a
	// cached getcfrange for blk1 followed by a cache-miss getcfrange for
	// blk2 while not reading from remote. While the first reply is blocked
	// on net.Pipe, OnGetCFRange must not process the second message, so
	// banScore stays at cfTreeRequestBanScore (1) instead of jumping by
	// cfTreeRequestBanScore+cfTreeBuildBanScore (11).
	bp, bpRemote := attachCFProofPeer(t, s)
	pver := wire.ProtocolVersion
	writeDone := make(chan error, 1)
	go func() {
		if err := wire.WriteMessage(bpRemote,
			wire.NewMsgGetCFRange(wire.GCSFilterScripts, blk1Hash, 0, [32]byte{}),
			pver, s.chainParams.Net); err != nil {
			writeDone <- err
			return
		}
		writeDone <- wire.WriteMessage(bpRemote,
			wire.NewMsgGetCFRange(wire.GCSFilterScripts, blk2Hash, 0, [32]byte{}),
			pver, s.chainParams.Net)
	}()

	time.Sleep(100 * time.Millisecond)
	if score := bp.banScore.Int(); score > cfTreeRequestBanScore {
		t.Fatalf("ban score %d before first cfrange was read, want <= %d", score, cfTreeRequestBanScore)
	}

	_ = bpRemote.SetReadDeadline(time.Now().Add(5 * time.Second))
	msg, _, err := wire.ReadMessage(bpRemote, pver, s.chainParams.Net)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := msg.(*wire.MsgCFRange); !ok {
		t.Fatalf("first reply got %T, want *wire.MsgCFRange", msg)
	}
	msg, _, err = wire.ReadMessage(bpRemote, pver, s.chainParams.Net)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := msg.(*wire.MsgCFRange); !ok {
		t.Fatalf("second reply got %T, want *wire.MsgCFRange", msg)
	}
	if err := <-writeDone; err != nil {
		t.Fatal(err)
	}
	if score := bp.banScore.Int(); score < cfTreeBuildBanScore {
		t.Fatalf("ban score %d after second (cache-miss) cfrange, want >= %d", score, cfTreeBuildBanScore)
	}

	// 5. Same backpressure check for OnGetCFProof + clean disconnect while
	// blocked waiting for <-done.
	started, returned := make(chan struct{}), make(chan struct{})
	bp2, bp2Remote := attachCFProofPeerListeners(t, s,
		func(listeners *peer.MessageListeners) {
			onGetCFProof := listeners.OnGetCFProof
			listeners.OnGetCFProof = func(p *peer.Peer, msg *wire.MsgGetCFProof) {
				defer close(returned)
				close(started)
				onGetCFProof(p, msg)
			}
		})
	writeDone2 := make(chan error, 1)
	go func() {
		if err := wire.WriteMessage(bp2Remote,
			wire.NewMsgGetCFProof(wire.GCSFilterScripts, blk2Hash, 0),
			pver, s.chainParams.Net); err != nil {
			writeDone2 <- err
			return
		}
		writeDone2 <- wire.WriteMessage(bp2Remote,
			wire.NewMsgGetCFProof(wire.GCSFilterScripts, blk1Hash, 0),
			pver, s.chainParams.Net)
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("getcfproof was not handled")
	}
	time.Sleep(100 * time.Millisecond)
	if score := bp2.banScore.Int(); score > cfTreeRequestBanScore {
		t.Fatalf("ban score %d before first cfproof was read, want <= %d", score, cfTreeRequestBanScore)
	}
	bp2.Disconnect()
	_ = bp2Remote.Close()
	disconnected := make(chan struct{})
	go func() {
		bp2.WaitForDisconnect()
		close(disconnected)
	}()
	select {
	case <-disconnected:
	case <-time.After(5 * time.Second):
		t.Fatal("peer did not disconnect cleanly while cfproof reply was blocked")
	}

	// The handler reads the config, which the test puts back at its end.
	select {
	case <-returned:
	case <-time.After(5 * time.Second):
		t.Fatal("getcfproof handler did not return after the disconnect")
	}
}

// processCFProofBlock mines a block on chain whose transactions after the
// coinbase are txs and connects it to the main chain. It sorts the
// transactions by ID, as canonical transaction ordering requires.
func processCFProofBlock(t *testing.T, chain *blockchain.BlockChain,
	txs ...*wire.MsgTx) *bchutil.Block {

	t.Helper()
	block := solvedBlockWith(t, chain, func(msg *wire.MsgBlock) {
		msg.Transactions = append(msg.Transactions, txs...)
		slices.SortFunc(msg.Transactions[1:], func(a, b *wire.MsgTx) int {
			ah, bh := a.TxHash(), b.TxHash()
			return ah.Compare(&bh)
		})
	})
	isMain, isOrphan, err := chain.ProcessBlock(block, blockchain.BFNone)
	if err != nil || !isMain || isOrphan {
		t.Fatalf("ProcessBlock %v: main=%v orphan=%v err=%v",
			block.Hash(), isMain, isOrphan, err)
	}
	return block
}

// cfProofSpendTest holds a chain and server with a block that spends a
// coinbase held from another block and an output created and spent within the
// block itself.
type cfProofSpendTest struct {
	s                     *server
	chain                 *blockchain.BlockChain
	blockA, blockB        *bchutil.Block
	createA, createB      *wire.MsgTx
	crossSpend, sameSpend *wire.MsgTx
}

// newCFProofSpendTestServer builds the chain for a cfProofSpendTest: mature
// coinbases, blockA spending one into two outputs, and blockB spending one of
// those outputs and an output created and spent within itself.
func newCFProofSpendTestServer(t *testing.T) *cfProofSpendTest {
	t.Helper()
	chain, db, idx, params := newCFProofTestChain(t)
	var first, second *bchutil.Block
	for i := 0; i <= int(chaincfg.RegressionNetParams.CoinbaseMaturity); i++ {
		blk := processCFProofBlock(t, chain)
		switch i {
		case 0:
			first = blk
		case 1:
			second = blk
		}
	}

	// A script that passes with an empty signature script and is long
	// enough to keep a one-input, one-output transaction above the
	// minimum transaction size.
	script := []byte{txscript.OP_TRUE, txscript.OP_TRUE, txscript.OP_EQUAL,
		txscript.OP_TRUE, txscript.OP_EQUAL}
	valueA := first.MsgBlock().Transactions[0].TxOut[0].Value
	createA := wire.NewMsgTx(1)
	createA.AddTxIn(wire.NewTxIn(&wire.OutPoint{
		Hash: *first.Transactions()[0].Hash(),
	}, nil))
	createA.AddTxOut(wire.NewTxOut(1_000_000, script, wire.TokenData{}))
	createA.AddTxOut(wire.NewTxOut(valueA-1_000_000-1000, script,
		wire.TokenData{}))
	blockA := processCFProofBlock(t, chain, createA)

	valueB := second.MsgBlock().Transactions[0].TxOut[0].Value
	createB := wire.NewMsgTx(1)
	createB.AddTxIn(wire.NewTxIn(&wire.OutPoint{
		Hash: *second.Transactions()[0].Hash(),
	}, nil))
	createB.AddTxOut(wire.NewTxOut(2_000_000, script, wire.TokenData{}))
	createB.AddTxOut(wire.NewTxOut(valueB-2_000_000-1000, script,
		wire.TokenData{}))

	crossSpend := wire.NewMsgTx(1)
	crossSpend.AddTxIn(wire.NewTxIn(&wire.OutPoint{
		Hash: createA.TxHash(), Index: 0,
	}, nil))
	crossSpend.AddTxOut(wire.NewTxOut(1_000_000-1000, script,
		wire.TokenData{}))

	sameSpend := wire.NewMsgTx(1)
	sameSpend.AddTxIn(wire.NewTxIn(&wire.OutPoint{
		Hash: createB.TxHash(), Index: 0,
	}, nil))
	sameSpend.AddTxOut(wire.NewTxOut(2_000_000-1000, script,
		wire.TokenData{}))

	blockB := processCFProofBlock(t, chain, createB, crossSpend, sameSpend)
	s := startCFProofTestServer(t, chain, db, idx, params)
	return &cfProofSpendTest{
		s:          s,
		chain:      chain,
		blockA:     blockA,
		blockB:     blockB,
		createA:    createA,
		createB:    createB,
		crossSpend: crossSpend,
		sameSpend:  sameSpend,
	}
}

// TestCFProofSpentOutputBanScore checks that a getcfproof for a spent output
// adds cfTreePrevBlockBanScore on every request when the output was created
// in another block, and nothing extra when it was created in the block asked
// about, which uses the kept block and its Merkle tree. It also checks that
// both proofs carry the right creating transaction and Merkle branch.
func TestCFProofSpentOutputBanScore(t *testing.T) {
	fx := newCFProofSpendTestServer(t)
	stxos, err := fx.chain.FetchSpendJournal(fx.blockB)
	if err != nil {
		t.Fatal(err)
	}
	prevOutScripts := make([][]byte, len(stxos))
	for i := range stxos {
		prevOutScripts[i] = stxos[i].PkScript
	}
	leaves, err := builder.ScriptLeaves(fx.blockB.MsgBlock(), prevOutScripts)
	if err != nil {
		t.Fatal(err)
	}
	txIndex := func(block *bchutil.Block, tx *wire.MsgTx) uint32 {
		t.Helper()
		for i, mtx := range block.MsgBlock().Transactions {
			if mtx.TxHash() == tx.TxHash() {
				return uint32(i)
			}
		}
		t.Fatalf("transaction %v not in block %v", tx.TxHash(), block.Hash())
		return 0
	}
	crossTxIdx := txIndex(fx.blockB, fx.crossSpend)
	sameTxIdx := txIndex(fx.blockB, fx.sameSpend)
	crossIdx, sameIdx := -1, -1
	for i := range leaves {
		leaf := &leaves[i]
		if leaf.Kind != builder.ScriptLeafSpent || leaf.Index != 0 {
			continue
		}
		switch leaf.TxIndex {
		case crossTxIdx:
			crossIdx = i
		case sameTxIdx:
			sameIdx = i
		}
	}
	if crossIdx < 0 || sameIdx < 0 {
		t.Fatalf("spent leaves of the block: cross at %d, same at %d",
			crossIdx, sameIdx)
	}

	sp, remote := attachCFProofPeer(t, fx.s)
	ask := func(nonce uint64, leaf int) *wire.MsgCFProof {
		t.Helper()
		got := sendAndWaitPong(t, remote, fx.s.chainParams.Net,
			wire.NewMsgGetCFProof(wire.GCSFilterScripts, fx.blockB.Hash(),
				uint32(leaf)), nonce)
		if len(got) != 1 {
			t.Fatalf("getcfproof leaf %d got %d replies, want 1", leaf, len(got))
		}
		reply, ok := got[0].(*wire.MsgCFProof)
		if !ok {
			t.Fatalf("getcfproof leaf %d got %T, want *wire.MsgCFProof",
				leaf, got[0])
		}
		return reply
	}
	checkPrev := func(name string, reply *wire.MsgCFProof,
		prevBlock *bchutil.Block, prevTxIndex uint32) {
		t.Helper()
		prevTx := prevBlock.MsgBlock().Transactions[prevTxIndex]
		if reply.PrevBlockHash != *prevBlock.Hash() {
			t.Errorf("%s: spent output block %v, want %v", name,
				reply.PrevBlockHash, prevBlock.Hash())
		}
		if reply.PrevTx == nil || reply.PrevTx.TxHash() != prevTx.TxHash() {
			t.Errorf("%s: spent transaction %v, want %v", name,
				reply.PrevTx, prevTx.TxHash())
			return
		}
		if reply.PrevTxIndex != prevTxIndex {
			t.Errorf("%s: spent transaction index %d, want %d", name,
				reply.PrevTxIndex, prevTxIndex)
		}
		root := blockchain.MerkleBranchRoot(prevTx.TxHash(),
			reply.PrevTxIndex, reply.PrevTxBranch)
		if want := prevBlock.MsgBlock().Header.MerkleRoot; root != want {
			t.Errorf("%s: spent transaction branch leads to %v, merkle root is %v",
				name, root, want)
		}
	}

	// The first request builds blockB's leaves (1 + 10). Its spent output
	// was created in blockB itself, so the kept block and its Merkle tree
	// serve the proof at no extra charge.
	samePrevIdx := txIndex(fx.blockB, fx.createB)
	reply := ask(1, sameIdx)
	checkPrev("same-block cache miss", reply, fx.blockB, samePrevIdx)
	if score := sp.banScore.Int(); score != cfTreeRequestBanScore+cfTreeBuildBanScore {
		t.Fatalf("ban score after same-block cache miss %d, want %d",
			score, cfTreeRequestBanScore+cfTreeBuildBanScore)
	}

	// A cached request for that output adds only the request's score.
	before := sp.banScore.Int()
	reply = ask(2, sameIdx)
	checkPrev("same-block cache hit", reply, fx.blockB, samePrevIdx)
	if score := sp.banScore.Int(); score != before+cfTreeRequestBanScore {
		t.Fatalf("ban score after same-block cache hit %d, want %d",
			score, before+cfTreeRequestBanScore)
	}

	// A spent output created in blockA reads blockA on every request, even
	// when blockB's leaves are kept, and pays cfTreePrevBlockBanScore.
	crossPrevIdx := txIndex(fx.blockA, fx.createA)
	for i, nonce := range []uint64{3, 4} {
		before = sp.banScore.Int()
		reply = ask(nonce, crossIdx)
		checkPrev(fmt.Sprintf("previous-block request %d", i+1), reply,
			fx.blockA, crossPrevIdx)
		want := before + cfTreeRequestBanScore + cfTreePrevBlockBanScore
		if score := sp.banScore.Int(); score != want {
			t.Fatalf("ban score after previous-block request %d is %d, want %d",
				i+1, score, want)
		}
	}
}

// TestNewCFRangeReplySize checks that newCFRangeReply refuses a range whose
// reply would be larger than the limit, which it sizes before copying the
// leaves, and answers one that fits exactly with the range's leaves.
func TestNewCFRangeReplySize(t *testing.T) {
	leaves := make([]builder.ScriptLeaf, 300)
	for i := range leaves {
		leaves[i].Key[0] = byte(i >> 8)
		leaves[i].Key[1] = byte(i)
		leaves[i].TxIndex = uint32(i)
	}
	tree := builder.NewScriptTree(leaves)
	msg := &wire.MsgGetCFRange{FilterType: wire.GCSFilterScripts}
	for _, test := range []struct {
		prefix byte
		bits   uint16
	}{{0, 0}, {0x01, 8}, {0x80, 1}} {
		msg.Prefix = [32]byte{test.prefix}
		msg.PrefixBits = test.bits
		r, err := tree.Range(&msg.Prefix, msg.PrefixBits)
		if err != nil {
			t.Fatal(err)
		}
		full := newCFRangeReply(msg, r, 1<<40)
		if full == nil || len(full.Leaves) != len(r.Run) {
			t.Fatalf("prefix %x/%d: no full reply", test.prefix, test.bits)
		}
		for i := range r.Run {
			if full.Leaves[i] != wire.CFLeaf(r.Run[i].Bytes()) {
				t.Fatalf("prefix %x/%d: leaf %d differs", test.prefix,
					test.bits, i)
			}
		}
		size := uint64(full.SerializeSize())
		if got := newCFRangeReply(msg, r, size); got == nil {
			t.Fatalf("prefix %x/%d: a reply of exactly %d bytes was refused",
				test.prefix, test.bits, size)
		}
		if got := newCFRangeReply(msg, r, size-1); got != nil {
			t.Fatalf("prefix %x/%d: a reply of %d bytes was given under a "+
				"limit of %d", test.prefix, test.bits, size, size-1)
		}
	}
}
