// Copyright (c) 2026 The bchd developers
// Use of this source code is governed by an ISC
// license that can be found in the LICENSE file.

package main

import (
	"errors"
	"io"
	"net"
	"testing"
	"time"

	"github.com/gcash/bchd/blockchain"
	"github.com/gcash/bchd/chaincfg"
	"github.com/gcash/bchd/chaincfg/chainhash"
	"github.com/gcash/bchd/mempool"
	"github.com/gcash/bchd/peer"
	"github.com/gcash/bchd/txscript"
	"github.com/gcash/bchd/wire"
	"github.com/gcash/bchlog"
	"github.com/gcash/bchutil"
	"github.com/gcash/bchutil/gcs/builder"
)

// mpTestTx returns a transaction that spends one output and pays script.
func mpTestTx(n byte, script []byte) *wire.MsgTx {
	tx := wire.NewMsgTx(2)
	tx.AddTxIn(wire.NewTxIn(wire.NewOutPoint(&chainhash.Hash{n}, 0), nil))
	tx.AddTxOut(wire.NewTxOut(1000, script, wire.TokenData{}))
	return tx
}

// newConnectedMpPeer returns a handshaked serverPeer backed by net.Pipe that
// drains outbound messages until disconnected.
func newConnectedMpPeer(t *testing.T) (*serverPeer, net.Conn) {
	t.Helper()
	params := &chaincfg.RegressionNetParams
	p := peer.NewInboundPeer(&peer.Config{
		ChainParams:            params,
		ProtocolVersion:        peer.MaxProtocolVersion,
		Services:               defaultServices,
		TstAllowSelfConnection: true,
	})
	near, far := net.Pipe()
	sp := &serverPeer{Peer: p}
	sp.AssociateConnection(&addrConn{Conn: near,
		remote: &net.TCPAddr{IP: net.ParseIP("10.0.0.1"), Port: 18444}})
	t.Cleanup(func() {
		sp.Disconnect()
		_ = far.Close()
		sp.WaitForDisconnect()
	})
	pver := wire.ProtocolVersion
	me := wire.NewNetAddressIPPort(net.ParseIP("10.0.0.1"), 18444, 0)
	you := wire.NewNetAddressIPPort(net.ParseIP("10.0.0.2"), 18444, 0)
	if err := wire.WriteMessage(far, wire.NewMsgVersion(me, you, 1, 0),
		pver, params.Net); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, _, err := wire.ReadMessage(far, pver, params.Net); err != nil {
			t.Fatal(err)
		}
	}
	if err := wire.WriteMessage(far, wire.NewMsgVerAck(), pver, params.Net); err != nil {
		t.Fatal(err)
	}
	go func() {
		_, _ = io.Copy(io.Discard, far)
	}()
	return sp, far
}

// TestMpFilters checks that each interval with transactions gets the next
// number and a filter that matches the scripts its transactions pay and
// spend and their IDs, keyed by the hash of their IDs; that an empty interval
// gets neither; that a full interval queues for drainPending without building
// inline; that only the latest intervals within count and byte caps are kept;
// that zero-subscriber ticks clear pending work without building; and that a
// failed build skips a sequence number.
func TestMpFilters(t *testing.T) {
	m := newMpFilters()
	m.nextSeq = 100
	m.now = func() time.Time { return time.Unix(1794461717, 0) }
	paid, spent := []byte{0x51}, []byte{0x52}

	sub, _ := newConnectedMpPeer(t)
	m.subscribe(sub)
	// The first subscribe after no subscribers skips a sequence number.
	if m.nextSeq != 101 {
		t.Fatalf("next sequence after first subscribe %d, want 101", m.nextSeq)
	}

	m.tick()
	if len(m.kept) != 0 || m.nextSeq != 101 {
		t.Fatalf("an empty interval was kept or numbered: %d, %d", len(m.kept), m.nextSeq)
	}

	txA, txB := mpTestTx(1, paid), mpTestTx(2, paid)
	m.add(txA, [][]byte{spent})
	m.add(txB, [][]byte{spent})
	m.tick()
	iv := m.interval(101)
	if iv == nil || len(iv.txids) != 2 || iv.time != 1794461717 || m.nextSeq != 102 {
		t.Fatalf("first interval: %+v, next %d", iv, m.nextSeq)
	}
	wantHash := wire.MpIntervalHash([]chainhash.Hash{txA.TxHash(), txB.TxHash()})
	if iv.hash != wantHash {
		t.Errorf("interval hash %v, want %v", iv.hash, wantHash)
	}
	filter, err := builder.BuildTxScriptFilter(&wantHash, []*wire.MsgTx{txA, txB}, [][]byte{spent, spent})
	if err != nil {
		t.Fatal(err)
	}
	wantFilter, _ := filter.NBytes()
	if string(iv.filter) != string(wantFilter) {
		t.Errorf("filter %x, want %x", iv.filter, wantFilter)
	}
	key := builder.DeriveKey(&wantHash)
	for _, script := range [][]byte{paid, spent} {
		k := builder.ScriptKey(script)
		if match, _ := filter.Match(key, k[:]); !match {
			t.Errorf("script %x does not match", script)
		}
	}
	for _, tx := range []*wire.MsgTx{txA, txB} {
		k := builder.TxidKey(tx.TxHash())
		if match, _ := filter.Match(key, k[:]); !match {
			t.Errorf("the ID of %v does not match", tx.TxHash())
		}
	}
	if filter.N() != 4 {
		t.Errorf("filter has %d keys, want the two scripts and the two IDs", filter.N())
	}
	msg := iv.msg()
	if msg.Seq != 101 || msg.TxCount != 2 || msg.IntervalHash != wantHash || msg.FilterType != wire.GCSFilterScripts {
		t.Errorf("mpfilter message %+v", msg)
	}

	// A full interval moves to pending and signals flushCh without building
	// inline on add().
	for i := 0; i < mpFilterMaxTxs; i++ {
		m.add(mpTestTx(3, paid), [][]byte{spent})
	}
	if len(m.txs) != 0 || len(m.pending) != 1 || m.interval(102) != nil {
		t.Fatalf("full interval should be pending (txs=%d pending=%d built=%v)",
			len(m.txs), len(m.pending), m.interval(102) != nil)
	}
	select {
	case <-m.flushCh:
	default:
		t.Fatal("flushCh was not signalled when interval filled")
	}
	m.drainPending()
	if iv := m.interval(102); iv == nil || len(iv.txids) != mpFilterMaxTxs || len(m.pending) != 0 {
		t.Fatalf("drainPending did not build the full interval")
	}

	// Only the latest mpFilterKeep intervals are kept, and since returns
	// those from a number on.
	for i := 0; i < mpFilterKeep; i++ {
		m.add(mpTestTx(4, paid), [][]byte{spent})
		m.tick()
	}
	if len(m.kept) != mpFilterKeep || m.interval(101) != nil || m.interval(102) != nil {
		t.Errorf("kept %d intervals, oldest %d", len(m.kept), m.kept[0].seq)
	}
	last := m.nextSeq - 1
	if got := m.since(last - 2); len(got) != 3 || got[0].seq != last-2 || got[2].seq != last {
		t.Errorf("since: %d intervals", len(got))
	}
	if got := m.since(last + 1); got != nil {
		t.Errorf("since past the last: %d intervals", len(got))
	}
	// A run of intervals comes oldest first, without those not kept.
	if got := m.run(last-1, last+5); len(got) != 2 || got[0].seq != last-1 || got[1].seq != last {
		t.Errorf("run: %d intervals", len(got))
	}
	if got := m.run(0, 101); got != nil {
		t.Errorf("run of intervals no longer kept: %d", len(got))
	}

	// Spent output scripts that don't line up give no interval and skip a
	// sequence number so a wallet sees the gap. The loggers can't write
	// before the log file is set up, so the error is not logged here.
	oldLevel := peerLog.Level()
	peerLog.SetLevel(bchlog.LevelOff)
	t.Cleanup(func() { peerLog.SetLevel(oldLevel) })
	m.add(mpTestTx(5, paid), nil)
	m.tick()
	if m.nextSeq != last+2 || m.interval(last+1) != nil || len(m.txs) != 0 {
		t.Errorf("failed build: next sequence %d, want %d; interval %d kept=%v",
			m.nextSeq, last+2, last+1, m.interval(last+1) != nil)
	}
}

// TestMpFiltersSequenceGapAfterNoSubscribers checks that a wallet sees a gap
// when gathering restarts: after the only subscriber disconnects and a
// transaction is admitted with nobody subscribed, the next subscribe skips a
// sequence number before the next interval.
func TestMpFiltersSequenceGapAfterNoSubscribers(t *testing.T) {
	paid, spent := []byte{0x51}, []byte{0x52}
	m := newMpFilters()
	m.nextSeq = 100

	first, _ := newConnectedMpPeer(t)
	m.subscribe(first)
	m.add(mpTestTx(1, paid), [][]byte{spent})
	m.tick()
	if iv := m.interval(101); iv == nil || m.nextSeq != 102 {
		t.Fatalf("first interval: %v, next %d", iv, m.nextSeq)
	}

	// The only subscriber disconnects. A transaction admitted now is not
	// gathered, and nothing is numbered.
	first.Disconnect()
	first.WaitForDisconnect()
	m.tick()
	if m.hasSubscribers() {
		t.Fatal("a disconnected subscriber is still counted")
	}
	s := &server{mpFilters: m}
	txDesc := &mempool.TxDesc{}
	txDesc.Tx = bchutil.NewTx(mpTestTx(2, paid))
	s.addMempoolTxs([]*mempool.TxDesc{txDesc})
	if len(m.txs) != 0 || len(m.pending) != 0 {
		t.Fatalf("a transaction was gathered with no subscriber: txs=%d pending=%d",
			len(m.txs), len(m.pending))
	}

	// The next subscriber skips a sequence number so the gap shows the
	// missed time to a wallet that asks with getmpfilters.
	second, _ := newConnectedMpPeer(t)
	m.subscribe(second)
	m.add(mpTestTx(3, paid), [][]byte{spent})
	m.tick()
	if iv := m.interval(102); iv != nil {
		t.Fatalf("interval numbered %d across the restart", iv.seq)
	}
	if iv := m.interval(103); iv == nil || len(iv.txids) != 1 {
		t.Fatalf("first interval after reconnect: %v", iv)
	}
	if m.nextSeq != 104 {
		t.Fatalf("next sequence %d, want 104", m.nextSeq)
	}
}

// TestMpFiltersNoSubscribersSkipsWork verifies that addMempoolTxs returns
// immediately when no peer has subscribed (even with a nil txMemPool) and that
// tick drops open unbuilt work once the last subscriber disconnects.
func TestMpFiltersNoSubscribersSkipsWork(t *testing.T) {
	m := newMpFilters()
	s := &server{mpFilters: m, txMemPool: nil}
	txDesc := &mempool.TxDesc{}
	txDesc.Tx = bchutil.NewTx(mpTestTx(1, []byte{0x51}))
	// Must not touch s.txMemPool when nobody is subscribed.
	s.addMempoolTxs([]*mempool.TxDesc{txDesc})
	if len(m.txs) != 0 || len(m.pending) != 0 || len(m.kept) != 0 {
		t.Fatalf("work recorded with no subscribers: txs=%d pending=%d kept=%d",
			len(m.txs), len(m.pending), len(m.kept))
	}

	// Disconnect the sole subscriber and ensure tick drops the open batch.
	p, err := peer.NewOutboundPeer(&peer.Config{
		ChainParams: &chaincfg.SimNetParams,
	}, "127.0.0.1:18555")
	if err != nil {
		t.Fatal(err)
	}
	sp := &serverPeer{Peer: p}
	m.subscribe(sp)
	if !m.hasSubscribers() {
		t.Fatal("expected hasSubscribers() == true after subscribe")
	}
	m.add(mpTestTx(2, []byte{0x51}), [][]byte{{0x52}})
	m.tick()
	if m.hasSubscribers() || len(m.txs) != 0 || len(m.pending) != 0 || len(m.kept) != 0 {
		t.Fatalf("expected tick with no live subscribers to clear work: subs=%v txs=%d pending=%d kept=%d",
			m.hasSubscribers(), len(m.txs), len(m.pending), len(m.kept))
	}
}

// TestMpFiltersAddDoesNotBlockOnBuild verifies that add() completes without
// waiting for an in-progress filter build holding buildMtx.
func TestMpFiltersAddDoesNotBlockOnBuild(t *testing.T) {
	m := newMpFilters()
	m.buildMtx.Lock()
	done := make(chan struct{})
	go func() {
		m.add(mpTestTx(1, []byte{0x51}), [][]byte{{0x52}})
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("add blocked while buildMtx was held")
	}
	m.buildMtx.Unlock()
}

// TestMpFiltersByteEviction verifies that kept intervals are evicted when
// keptBytes exceeds mpFilterMaxKeptBytes even when len(kept) < mpFilterKeep.
func TestMpFiltersByteEviction(t *testing.T) {
	m := newMpFilters()
	const perInterval = 6 * 1024 * 1024
	for i := range 4 {
		iv := &mpInterval{
			seq:    uint32(10 + i),
			filter: make([]byte, perInterval),
		}
		m.mtx.Lock()
		m.appendKeptLocked(iv)
		m.mtx.Unlock()
	}
	m.mtx.Lock()
	defer m.mtx.Unlock()
	if m.keptBytes > mpFilterMaxKeptBytes {
		t.Fatalf("keptBytes %d exceeds cap %d", m.keptBytes, mpFilterMaxKeptBytes)
	}
	if len(m.kept) != 2 || m.kept[0].seq != 12 || m.kept[1].seq != 13 {
		t.Fatalf("kept %d intervals starting at seq %d, want 2 starting at 12",
			len(m.kept), m.kept[0].seq)
	}

	// A single interval larger than mpFilterMaxKeptBytes is still kept.
	big := &mpInterval{seq: 20, filter: make([]byte, mpFilterMaxKeptBytes+1)}
	m.appendKeptLocked(big)
	if len(m.kept) != 1 || m.kept[0].seq != 20 {
		t.Fatalf("oversized single interval kept %d entries, want [20]", len(m.kept))
	}
}

// TestMpFiltersReplyBoundsAndBackpressure verifies that OnGetMpFilters caps
// responses at mpFiltersMaxPerReq and waits for each reply to drain before
// queueing the next, and that OnGetMpTxs waits on each reply too.
func TestMpFiltersReplyBoundsAndBackpressure(t *testing.T) {
	oldPeerLog := peerLog
	peerLog = bchlog.Disabled
	t.Cleanup(func() { peerLog = oldPeerLog })

	useTestConfig(t, &config{BanThreshold: defaultBanThreshold})
	params := &chaincfg.RegressionNetParams
	m := newMpFilters()
	for i := range mpFiltersMaxPerReq + 20 {
		m.mtx.Lock()
		m.appendKeptLocked(&mpInterval{
			seq:    uint32(1 + i),
			txids:  []chainhash.Hash{{byte(i)}},
			filter: []byte{0x01},
		})
		m.mtx.Unlock()
	}

	s := &server{
		chainParams: params,
		mpFilters:   m,
		banPeers:    make(chan *serverPeer, 2),
		quit:        make(chan struct{}),
	}
	sp := newServerPeer(s, false)
	listeners := newPeerConfig(sp).Listeners
	started, returned := make(chan struct{}), make(chan struct{})
	sp.Peer = peer.NewInboundPeer(&peer.Config{
		ChainParams:            params,
		ProtocolVersion:        peer.MaxProtocolVersion,
		Services:               defaultServices,
		TstAllowSelfConnection: true,
		Listeners: peer.MessageListeners{
			OnGetMpFilters: listeners.OnGetMpFilters,
			OnGetMpTxs: func(p *peer.Peer, msg *wire.MsgGetMpTxs) {
				defer close(returned)
				close(started)
				listeners.OnGetMpTxs(p, msg)
			},
		},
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
	if err := wire.WriteMessage(remote, wire.NewMsgVerAck(), pver, params.Net); err != nil {
		t.Fatal(err)
	}

	writeErr := make(chan error, 1)
	go func() {
		if err := wire.WriteMessage(remote, wire.NewMsgGetMpFilters(wire.GCSFilterScripts, 1),
			pver, params.Net); err != nil {
			writeErr <- err
			return
		}
		writeErr <- wire.WriteMessage(remote, wire.NewMsgPing(7), pver, params.Net)
	}()
	_ = remote.SetReadDeadline(time.Now().Add(5 * time.Second))
	count := 0
	for {
		msg, _, err := wire.ReadMessage(remote, pver, params.Net)
		if err != nil {
			t.Fatalf("ReadMessage: %v", err)
		}
		if pong, ok := msg.(*wire.MsgPong); ok && pong.Nonce == 7 {
			break
		}
		if _, ok := msg.(*wire.MsgMpFilter); ok {
			count++
		}
	}
	if err := <-writeErr; err != nil {
		t.Fatal(err)
	}
	if count != mpFiltersMaxPerReq {
		t.Fatalf("getmpfilters returned %d filters, want %d", count, mpFiltersMaxPerReq)
	}

	// Send getmptxs followed by a ping without reading: peer stays
	// connected and cleans up promptly on disconnect while blocked.
	go func() {
		_ = wire.WriteMessage(remote, wire.NewMsgGetMpTxs(wire.GCSFilterScripts, 1, 10),
			pver, params.Net)
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("getmptxs was not handled")
	}
	time.Sleep(50 * time.Millisecond)
	sp.Disconnect()
	_ = remote.Close()
	gone := make(chan struct{})
	go func() {
		sp.WaitForDisconnect()
		close(gone)
	}()
	select {
	case <-gone:
	case <-time.After(5 * time.Second):
		t.Fatal("peer did not disconnect cleanly while mptxs reply was blocked")
	}

	// The handler reads the config, which the test puts back at its end.
	select {
	case <-returned:
	case <-time.After(5 * time.Second):
		t.Fatal("getmptxs handler did not return after the disconnect")
	}
}

// TestMpTxsMaxBytesCap verifies that OnGetMpTxs stops before sending an
// interval that would cross mpTxsMaxBytes while still serving a single
// interval larger than the cap when requested on its own.
func TestMpTxsMaxBytesCap(t *testing.T) {
	oldPeerLog := peerLog
	peerLog = bchlog.Disabled
	mempool.UseLogger(bchlog.Disabled)
	t.Cleanup(func() {
		peerLog = oldPeerLog
		mempool.UseLogger(txmpLog)
	})

	useTestConfig(t, &config{BanThreshold: defaultBanThreshold})
	params := &chaincfg.RegressionNetParams
	chain, _ := newTestChainDB(t)
	pool := mempool.New(&mempool.Config{
		Policy: mempool.Policy{
			AcceptNonStd:    true,
			MaxOrphanTxs:    10,
			MaxOrphanTxSize: 10000,
			LimitSigChecks:  true,
			MinRelayTxFee:   bchutil.Amount(1000),
			MaxTxVersion:    2,
		},
		ChainParams:            params,
		FetchUtxoView:          chain.FetchUtxoView,
		FetchUtxoEntryUncached: chain.FetchUtxoEntryUncached,
		BestSnapshot:           chain.BestSnapshot,
		CalcSequenceLock: func(tx *bchutil.Tx, view *blockchain.UtxoViewpoint) (*blockchain.SequenceLock, error) {
			return chain.CalcSequenceLock(tx, view, true)
		},
		IsDeploymentActive: chain.IsDeploymentActive,
		SigCache:           txscript.NewSigCache(10),
		HashCache:          txscript.NewHashCache(10),
	})

	opTrue, err := txscript.NewScriptBuilder().AddOp(txscript.OP_TRUE).Script()
	if err != nil {
		t.Fatal(err)
	}
	var coinbases []*wire.MsgTx
	for range 2 {
		blk := solvedBlockWith(t, chain, func(msg *wire.MsgBlock) {
			msg.Transactions[0].TxOut[0].PkScript = opTrue
		})
		if _, _, err := chain.ProcessBlock(blk, blockchain.BFNone); err != nil {
			t.Fatal(err)
		}
		coinbases = append(coinbases, blk.MsgBlock().Transactions[0])
	}
	for range params.CoinbaseMaturity {
		blk := solvedBlock(t, chain, 0, nil)
		if _, _, err := chain.ProcessBlock(blk, blockchain.BFNone); err != nil {
			t.Fatal(err)
		}
	}

	admitSpend := func(cb *wire.MsgTx) *wire.MsgTx {
		t.Helper()
		tx := wire.NewMsgTx(2)
		tx.AddTxIn(wire.NewTxIn(wire.NewOutPoint(&chainhash.Hash{}, 0), nil))
		tx.TxIn[0].PreviousOutPoint.Hash = cb.TxHash()
		tx.AddTxOut(wire.NewTxOut(cb.TxOut[0].Value-1000, opTrue, wire.TokenData{}))
		tx.AddTxOut(wire.NewTxOut(0, append([]byte{txscript.OP_RETURN, 0x10}, make([]byte, 16)...), wire.TokenData{}))
		if _, err := pool.ProcessTransaction(bchutil.NewTx(tx), false, 0); err != nil {
			t.Fatal(err)
		}
		return tx
	}
	tx1 := admitSpend(coinbases[0])
	tx2 := admitSpend(coinbases[1])

	oldMax := mpTxsMaxBytes
	mpTxsMaxBytes = tx1.SerializeSize() - 1
	t.Cleanup(func() { mpTxsMaxBytes = oldMax })

	// Intervals 3 and 4 hold only IDs of transactions the mempool doesn't
	// have, each more of them than the limit holds.
	gone := func(first byte) []chainhash.Hash {
		ids := make([]chainhash.Hash, mpTxsMaxBytes/(1+chainhash.HashSize)+1)
		for i := range ids {
			ids[i] = chainhash.Hash{first, byte(i)}
		}
		return ids
	}

	m := newMpFilters()
	m.mtx.Lock()
	m.appendKeptLocked(&mpInterval{seq: 1, txids: []chainhash.Hash{tx1.TxHash()}})
	m.appendKeptLocked(&mpInterval{seq: 2, txids: []chainhash.Hash{tx2.TxHash()}})
	m.appendKeptLocked(&mpInterval{seq: 3, txids: gone(3)})
	m.appendKeptLocked(&mpInterval{seq: 4, txids: gone(4)})
	m.mtx.Unlock()

	s := &server{
		chainParams: params,
		mpFilters:   m,
		txMemPool:   pool,
		banPeers:    make(chan *serverPeer, 2),
		quit:        make(chan struct{}),
	}
	sp := newServerPeer(s, false)
	listeners := newPeerConfig(sp).Listeners
	sp.Peer = peer.NewInboundPeer(&peer.Config{
		ChainParams:            params,
		ProtocolVersion:        peer.MaxProtocolVersion,
		Services:               defaultServices,
		TstAllowSelfConnection: true,
		Listeners: peer.MessageListeners{
			OnGetMpTxs: listeners.OnGetMpTxs,
		},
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
	if err := wire.WriteMessage(remote, wire.NewMsgVerAck(), pver, params.Net); err != nil {
		t.Fatal(err)
	}

	ask := func(first, last uint32, nonce uint64) []*wire.MsgMpTxs {
		t.Helper()
		writeErr := make(chan error, 1)
		go func() {
			if err := wire.WriteMessage(remote, wire.NewMsgGetMpTxs(wire.GCSFilterScripts, first, last),
				pver, params.Net); err != nil {
				writeErr <- err
				return
			}
			writeErr <- wire.WriteMessage(remote, wire.NewMsgPing(nonce), pver, params.Net)
		}()
		_ = remote.SetReadDeadline(time.Now().Add(5 * time.Second))
		defer func() { _ = remote.SetReadDeadline(time.Time{}) }()
		var got []*wire.MsgMpTxs
		for {
			msg, _, err := wire.ReadMessage(remote, pver, params.Net)
			if err != nil {
				t.Fatalf("ReadMessage: %v", err)
			}
			if pong, ok := msg.(*wire.MsgPong); ok && pong.Nonce == nonce {
				if err := <-writeErr; err != nil {
					t.Fatal(err)
				}
				return got
			}
			if mp, ok := msg.(*wire.MsgMpTxs); ok {
				got = append(got, mp)
			}
		}
	}

	// Requesting intervals 1..2 stops before interval 2 because interval 1
	// already exceeded mpTxsMaxBytes.
	got := ask(1, 2, 1)
	if len(got) != 1 || got[0].Seq != 1 {
		t.Fatalf("getmptxs(1,2) got %d replies (%+v), want only seq 1", len(got), got)
	}
	// Requesting interval 2 alone still makes progress even though it
	// exceeds mpTxsMaxBytes.
	got = ask(2, 2, 2)
	if len(got) != 1 || got[0].Seq != 2 {
		t.Fatalf("getmptxs(2,2) got %d replies (%+v), want seq 2", len(got), got)
	}
	// The IDs of transactions the mempool no longer has count toward the
	// limit too.
	got = ask(3, 4, 3)
	if len(got) != 1 || got[0].Seq != 3 {
		t.Fatalf("getmptxs(3,4) got %d replies (%+v), want only seq 3", len(got), got)
	}
}

// TestMpFiltersDropPeersThatLeft checks that a peer that asked for the
// filters and left is dropped at the next tick, with no transaction in the
// interval, and that a peer that is still connected is kept.
func TestMpFiltersDropPeersThatLeft(t *testing.T) {
	m := newMpFilters()

	newPeer := func() *serverPeer {
		p, err := peer.NewOutboundPeer(&peer.Config{
			ChainParams: &chaincfg.SimNetParams,
		}, "127.0.0.1:18555")
		if err != nil {
			t.Fatalf("new peer: %v", err)
		}
		return &serverPeer{Peer: p}
	}

	// A peer counts as connected from the time it has a connection. The
	// other end is never read, so the handshake doesn't go on.
	here := newPeer()
	near, far := net.Pipe()
	defer func() { _ = far.Close() }()
	here.AssociateConnection(near)
	defer here.Disconnect()
	if !here.Connected() {
		t.Fatal("the peer with a connection is not connected")
	}

	left := newPeer()
	m.subscribe(here)
	m.subscribe(left)
	if len(m.subscribers) != 2 {
		t.Fatalf("%d subscribers, want 2", len(m.subscribers))
	}

	m.tick()
	if _, ok := m.subscribers[left]; ok {
		t.Error("a peer that left is still a subscriber after a tick")
	}
	if _, ok := m.subscribers[here]; !ok {
		t.Error("a connected peer is no longer a subscriber after a tick")
	}
	if len(m.kept) != 0 {
		t.Errorf("an interval without transactions was kept")
	}
}

// TestMempoolScriptFilterOf checks that the script filter of the mempool
// leaves out a transaction whose spent outputs are gone, and that no filter
// is built when the outputs of one can't be looked up.
func TestMempoolScriptFilterOf(t *testing.T) {
	paid, spentScript, gonePaid := []byte{0x51}, []byte{0x52}, []byte{0x53}
	txA, txGone := mpTestTx(1, paid), mpTestTx(2, gonePaid)
	txDescs := []*mempool.TxDesc{{}, {}}
	txDescs[0].Tx = bchutil.NewTx(txA)
	txDescs[1].Tx = bchutil.NewTx(txGone)

	lookupFailed := errors.New("lookup failed")
	var failFor *chainhash.Hash
	spent := func(tx *bchutil.Tx) ([][]byte, error) {
		switch {
		case failFor != nil && tx.Hash().IsEqual(failFor):
			return nil, lookupFailed
		case tx.Hash().IsEqual(txDescs[1].Tx.Hash()):
			return nil, errSpentOutputGone
		}
		return [][]byte{spentScript}, nil
	}

	got, err := mempoolScriptFilterOf(txDescs, spent)
	if err != nil {
		t.Fatalf("filter of the mempool: %v", err)
	}
	filter, err := builder.BuildTxScriptFilter(&chainhash.Hash{},
		[]*wire.MsgTx{txA}, [][]byte{spentScript})
	if err != nil {
		t.Fatal(err)
	}
	want, _ := filter.NBytes()
	if string(got) != string(want) {
		t.Errorf("filter %x, want %x, of the one transaction still there", got, want)
	}

	failFor = txDescs[0].Tx.Hash()
	got, err = mempoolScriptFilterOf(txDescs, spent)
	if !errors.Is(err, lookupFailed) || got != nil {
		t.Errorf("after a failed lookup: filter %x, err %v", got, err)
	}
}

// TestMpFiltersWanted ensures the mempool filters by interval are served only
// with the committed filters, since a node that doesn't advertise SFNodeCF
// disconnects a peer asking for the filter of the whole mempool, which a
// wallet needs when it starts.
func TestMpFiltersWanted(t *testing.T) {
	tests := []struct {
		name     string
		cfg      config
		prunedDB bool
		want     bool
	}{
		{"default", config{}, false, true},
		{"no script filters", config{NoScriptFilters: true}, false, false},
		{"no committed filters", config{NoCFilters: true}, false, false},
		{"fast sync", config{FastSync: true}, false, false},
		{"prune", config{Prune: true}, false, false},
		{"pruned or fast synced before", config{}, true, false},
	}
	for _, test := range tests {
		got := mpFiltersWanted(&test.cfg, test.prunedDB)
		if got != test.want {
			t.Errorf("%s: mpFiltersWanted %v, want %v", test.name, got, test.want)
		}
		if got && !committedFiltersServed(&test.cfg, test.prunedDB) {
			t.Errorf("%s: mempool filters served without SFNodeCF", test.name)
		}
	}
}

// TestQueueMempoolTxs checks that relaying admitted transactions only queues
// them for the mempool filters, with no lookup of the outputs they spend, and
// that mpFilterTxHandler puts them in the open interval with those outputs'
// scripts.
func TestQueueMempoolTxs(t *testing.T) {
	h := newMempoolTestHarness(t, 1)
	pool := h.server.cfg.TxMemPool
	m := newMpFilters()
	sp, _ := newConnectedMpPeer(t)
	m.subscribe(sp)

	// With no mempool to look the outputs up in, a lookup would panic.
	s := &server{
		mpFilters:   m,
		mpFilterTxs: make(chan []*mempool.TxDesc, 1),
		quit:        make(chan struct{}),
	}
	tx := bchutil.NewTx(h.spend(t, h.outputs[0], 1000))
	if _, err := pool.ProcessTransaction(tx, false, 0); err != nil {
		t.Fatal(err)
	}
	txDescs := pool.TxDescs()
	s.queueMempoolTxs(txDescs)
	m.mtx.Lock()
	gathered := len(m.txs)
	m.mtx.Unlock()
	if gathered != 0 || len(s.mpFilterTxs) != 1 {
		t.Fatalf("queueing gathered %d transactions and queued %d batches, "+
			"want 0 and 1", gathered, len(s.mpFilterTxs))
	}

	s.txMemPool = pool
	s.wg.Add(1)
	go s.mpFilterTxHandler()
	deadline := time.Now().Add(5 * time.Second)
	for {
		m.mtx.Lock()
		gathered = len(m.txs)
		scripts := len(m.prevOutScripts)
		m.mtx.Unlock()
		if gathered == 1 {
			if scripts != len(tx.MsgTx().TxIn) {
				t.Fatalf("%d spent output scripts for %d inputs", scripts,
					len(tx.MsgTx().TxIn))
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the handler did not gather the queued transaction")
		}
		time.Sleep(time.Millisecond)
	}
	close(s.quit)
	s.wg.Wait()

	// Nothing is queued when no peer has subscribed.
	sp.Disconnect()
	sp.WaitForDisconnect()
	m.tick()
	s.mpFilterTxs = make(chan []*mempool.TxDesc, 1)
	s.queueMempoolTxs(txDescs)
	if len(s.mpFilterTxs) != 0 {
		t.Fatal("transactions were queued with no subscriber")
	}
}
