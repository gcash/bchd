// Copyright (c) 2026 The bchd developers
// Use of this source code is governed by an ISC
// license that can be found in the LICENSE file.

package main

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gcash/bchd/blockchain"
	"github.com/gcash/bchd/btcjson"
	"github.com/gcash/bchd/chaincfg"
	"github.com/gcash/bchd/chaincfg/chainhash"
	"github.com/gcash/bchd/database"
	"github.com/gcash/bchd/mining"
	"github.com/gcash/bchd/txscript"
	"github.com/gcash/bchd/wire"
	"github.com/gcash/bchlog"
	"github.com/gcash/bchutil"
)

// quietRPCLog disables the RPC logger for the test, since the log rotator is
// not set up under test.
func quietRPCLog(t *testing.T) {
	t.Helper()
	old := rpcsLog
	rpcsLog = bchlog.Disabled
	t.Cleanup(func() { rpcsLog = old })
}

// submitSyncMgr is an rpcserverSyncManager whose SubmitBlock returns fixed
// results.
type submitSyncMgr struct {
	rpcserverSyncManager
	isOrphan bool
	err      error
	called   bool
}

func (s *submitSyncMgr) SubmitBlock(*bchutil.Block, blockchain.BehaviorFlags) (bool, error) {
	s.called = true
	return s.isOrphan, s.err
}

// chainSyncMgr is an rpcserverSyncManager whose SubmitBlock processes the
// block on a chain.
type chainSyncMgr struct {
	rpcserverSyncManager
	chain *blockchain.BlockChain
}

func (s *chainSyncMgr) SubmitBlock(block *bchutil.Block, flags blockchain.BehaviorFlags) (bool, error) {
	_, isOrphan, err := s.chain.ProcessBlock(block, flags)
	return isOrphan, err
}

// submitBlockHex returns a hex encoded block with only a coinbase, optionally
// followed by trailing bytes.
func submitBlockHex(t *testing.T, trailing bool) string {
	t.Helper()
	cb := wire.NewMsgTx(1)
	cb.AddTxIn(&wire.TxIn{
		PreviousOutPoint: *wire.NewOutPoint(&chainhash.Hash{},
			wire.MaxPrevOutIndex),
		SignatureScript: []byte{0x51, 0x51},
		Sequence:        wire.MaxTxInSequenceNum,
	})
	cb.AddTxOut(wire.NewTxOut(0, []byte{0x51}, wire.TokenData{}))
	var blk wire.MsgBlock
	if err := blk.AddTransaction(cb); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := blk.Serialize(&buf); err != nil {
		t.Fatal(err)
	}
	b := buf.Bytes()
	if trailing {
		b = append(b, 0xde, 0xad)
	}
	return hex.EncodeToString(b)
}

// noTxSource is a mining.TxSource without transactions.
type noTxSource struct{}

func (noTxSource) LastUpdated() time.Time               { return time.Time{} }
func (noTxSource) Changes() uint64                      { return 0 }
func (noTxSource) MiningDescs() []*mining.TxDesc        { return nil }
func (noTxSource) HaveTransaction(*chainhash.Hash) bool { return false }

// newTestChain returns a fresh regtest chain.  The chain and mining loggers
// are disabled for the test, since the log rotator is not set up.
func newTestChain(t *testing.T) *blockchain.BlockChain {
	t.Helper()
	chain, _ := newTestChainDB(t)
	return chain
}

// newTestChainDB returns a fresh regtest chain along with its database.
func newTestChainDB(t *testing.T) (*blockchain.BlockChain, database.DB) {
	t.Helper()
	return newTestChainDBParams(t, &chaincfg.RegressionNetParams)
}

// newTestChainDBParams returns a fresh chain with the given parameters, which
// must use the regtest network, along with its database.
func newTestChainDBParams(t *testing.T, params *chaincfg.Params) (*blockchain.BlockChain, database.DB) {
	t.Helper()
	blockchain.UseLogger(bchlog.Disabled)
	mining.UseLogger(bchlog.Disabled)
	t.Cleanup(func() {
		blockchain.UseLogger(chanLog)
		mining.UseLogger(minrLog)
	})
	db, err := database.Create("ffldb", filepath.Join(t.TempDir(), "db"),
		wire.TestNet)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	chain, err := blockchain.New(&blockchain.Config{
		DB:                 db,
		ChainParams:        params,
		TimeSource:         blockchain.NewMedianTime(),
		UtxoCacheMaxSize:   16 * 1024 * 1024,
		ExcessiveBlockSize: 32000000,
	})
	if err != nil {
		t.Fatal(err)
	}
	return chain, db
}

// solvedBlock returns a solved block on the chain's tip whose coinbase pays
// delta satoshis more than allowed.  A non-nil prev replaces the parent.
func solvedBlock(t *testing.T, chain *blockchain.BlockChain, delta int64, prev *chainhash.Hash) *bchutil.Block {
	t.Helper()
	return solvedBlockWith(t, chain, func(msg *wire.MsgBlock) {
		msg.Transactions[0].TxOut[0].Value += delta
		if prev != nil {
			msg.Header.PrevBlock = *prev
		}
	})
}

// solvedBlockWith returns a solved block made from a template on the chain's
// tip, which change modifies first.
func solvedBlockWith(t *testing.T, chain *blockchain.BlockChain, change func(*wire.MsgBlock)) *bchutil.Block {
	t.Helper()
	timeSource := blockchain.NewMedianTime()
	gen := mining.NewBlkTmplGenerator(&mining.Policy{BlockMaxSize: 1000000},
		&chaincfg.RegressionNetParams, noTxSource{}, chain, timeSource,
		txscript.NewSigCache(10), txscript.NewHashCache(10))
	tmpl, err := gen.NewBlockTemplate(nil)
	if err != nil {
		t.Fatal(err)
	}
	msg := tmpl.Block
	change(msg)
	merkles := blockchain.BuildMerkleTreeStore(
		bchutil.NewBlock(msg).Transactions())
	msg.Header.MerkleRoot = *merkles[len(merkles)-1]
	target := blockchain.CompactToBig(msg.Header.Bits)
	for {
		hash := msg.Header.BlockHash()
		if blockchain.HashToBig(&hash).Cmp(target) <= 0 {
			break
		}
		msg.Header.Nonce++
	}
	return bchutil.NewBlock(msg)
}

func blockHex(t *testing.T, block *bchutil.Block) string {
	t.Helper()
	b, err := block.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b)
}

func submitBlock(t *testing.T, sm *submitSyncMgr, hexBlock string) (interface{}, error) {
	t.Helper()
	quietRPCLog(t)
	s := &rpcServer{cfg: rpcserverConfig{SyncMgr: sm, Chain: newTestChain(t)}}
	return handleSubmitBlock(s, &btcjson.SubmitBlockCmd{HexBlock: hexBlock},
		nil)
}

// TestSubmitBlockRejectsTrailingBytes ensures a block followed by extra data
// is not processed, since the extra data would be stored and served with it.
func TestSubmitBlockRejectsTrailingBytes(t *testing.T) {
	sm := &submitSyncMgr{}
	_, err := submitBlock(t, sm, submitBlockHex(t, true))
	if sm.called {
		t.Fatal("block with trailing bytes was processed")
	}
	var rpcErr *btcjson.RPCError
	if !errors.As(err, &rpcErr) || rpcErr.Code != btcjson.ErrRPCDeserialization {
		t.Fatalf("expected a deserialization error, got %v", err)
	}
}

// TestGetBlockTemplateProposalRejectsTrailingBytes ensures a proposal
// followed by extra data is rejected.
func TestGetBlockTemplateProposalRejectsTrailingBytes(t *testing.T) {
	quietRPCLog(t)
	s := &rpcServer{cfg: rpcserverConfig{Chain: newTestChain(t)}}
	_, err := handleGetBlockTemplateProposal(s,
		&btcjson.TemplateRequest{Data: submitBlockHex(t, true)})
	var rpcErr *btcjson.RPCError
	if !errors.As(err, &rpcErr) || rpcErr.Code != btcjson.ErrRPCDeserialization {
		t.Fatalf("expected a deserialization error, got %v", err)
	}
}

// TestSubmitBlockOrphanNotAccepted ensures a block with an unknown parent is
// not reported as accepted, which a null result means.
func TestSubmitBlockOrphanNotAccepted(t *testing.T) {
	res, err := submitBlock(t, &submitSyncMgr{isOrphan: true},
		submitBlockHex(t, false))
	if err != nil || res != "prev-blk-not-found" {
		t.Fatalf("got %v, %v, want \"prev-blk-not-found\"", res, err)
	}
}

// TestSubmitBlockUsesBIP22Reasons ensures rule violations are reported with
// BIP22 reason strings and other errors as RPC errors.
func TestSubmitBlockUsesBIP22Reasons(t *testing.T) {
	res, err := submitBlock(t, &submitSyncMgr{err: blockchain.RuleError{
		ErrorCode:   blockchain.ErrDuplicateBlock,
		Description: "already have block",
	}}, submitBlockHex(t, false))
	if err != nil || res != "duplicate" {
		t.Fatalf("got %v, %v, want \"duplicate\"", res, err)
	}

	_, err = submitBlock(t, &submitSyncMgr{err: errors.New("disk failure")},
		submitBlockHex(t, false))
	var rpcErr *btcjson.RPCError
	if !errors.As(err, &rpcErr) || rpcErr.Code != btcjson.ErrRPCVerify {
		t.Fatalf("expected a verify error, got %v", err)
	}
}

// TestSubmitBlockSideChainInconclusive ensures a valid block that ends up on a
// side chain is reported as inconclusive, as Bitcoin Cash Node does, rather
// than as accepted, while a block that becomes the tip is accepted.
func TestSubmitBlockSideChainInconclusive(t *testing.T) {
	quietRPCLog(t)
	chain := newTestChain(t)
	s := &rpcServer{cfg: rpcserverConfig{
		SyncMgr: &chainSyncMgr{chain: chain},
		Chain:   chain,
	}}
	submit := func(block *bchutil.Block) (interface{}, error) {
		return handleSubmitBlock(s, &btcjson.SubmitBlockCmd{
			HexBlock: blockHex(t, block),
		}, nil)
	}

	tip := solvedBlock(t, chain, 0, nil)
	if res, err := submit(tip); err != nil || res != nil {
		t.Fatalf("block on the tip: got %v, %v, want nil", res, err)
	}

	// A second block on the same parent loses to the first one.
	side := solvedBlock(t, chain, 0, chaincfg.RegressionNetParams.GenesisHash)
	if res, err := submit(side); err != nil || res != "inconclusive" {
		t.Fatalf("block on a side chain: got %v, %v, want \"inconclusive\"",
			res, err)
	}
}

// TestSubmitBlockOutputValueReasons ensures a block holding an output value
// out of range is refused with Bitcoin Cash Node's reason for the check it
// fails: an output below zero, one above the money supply, or outputs that
// together are above it.
func TestSubmitBlockOutputValueReasons(t *testing.T) {
	tests := []struct {
		name   string
		values []int64
		want   string
	}{
		{"negative", []int64{-1}, "bad-txns-vout-negative"},
		{"too large", []int64{bchutil.MaxSatoshi + 1}, "bad-txns-vout-toolarge"},
		{"total too large", []int64{bchutil.MaxSatoshi, 1},
			"bad-txns-txouttotal-toolarge"},
	}
	quietRPCLog(t)
	for _, test := range tests {
		chain := newTestChain(t)
		s := &rpcServer{cfg: rpcserverConfig{
			SyncMgr: &chainSyncMgr{chain: chain},
			Chain:   chain,
		}}
		block := solvedBlockWith(t, chain, func(msg *wire.MsgBlock) {
			coinbase := msg.Transactions[0]
			script := coinbase.TxOut[0].PkScript
			coinbase.TxOut = nil
			for _, value := range test.values {
				coinbase.AddTxOut(wire.NewTxOut(value, script,
					wire.TokenData{}))
			}
		})
		res, err := handleSubmitBlock(s, &btcjson.SubmitBlockCmd{
			HexBlock: blockHex(t, block),
		}, nil)
		if err != nil || res != test.want {
			t.Errorf("%s: got %v, %v, want %q", test.name, res, err,
				test.want)
		}
	}
}

// TestOldBlockVersionReason ensures submitblock and a block proposal refuse a
// block whose version is too old with Bitcoin Cash Node's reason, which gives
// the version.
func TestOldBlockVersionReason(t *testing.T) {
	quietRPCLog(t)
	params := chaincfg.RegressionNetParams
	params.BIP0066Height = 1
	chain, _ := newTestChainDBParams(t, &params)
	s := &rpcServer{cfg: rpcserverConfig{
		SyncMgr: &chainSyncMgr{chain: chain},
		Chain:   chain,
	}}
	block := solvedBlockWith(t, chain, func(msg *wire.MsgBlock) {
		msg.Header.Version = 2
	})
	data := blockHex(t, block)

	const want = "bad-version(0x00000002)"
	res, err := handleGetBlockTemplateProposal(s,
		&btcjson.TemplateRequest{Data: data})
	if err != nil || res != want {
		t.Errorf("proposal: got %v, %v, want %q", res, err, want)
	}
	res, err = handleSubmitBlock(s, &btcjson.SubmitBlockCmd{HexBlock: data},
		nil)
	if err != nil || res != want {
		t.Errorf("submitblock: got %v, %v, want %q", res, err, want)
	}
}

// TestGBTDependsCoversLaterParents ensures a transaction's depends list
// includes parents that sort after it in the block, as they can under the
// canonical transaction order.
func TestGBTDependsCoversLaterParents(t *testing.T) {
	cb := wire.NewMsgTx(1)
	cb.AddTxIn(&wire.TxIn{
		PreviousOutPoint: *wire.NewOutPoint(&chainhash.Hash{},
			wire.MaxPrevOutIndex),
		SignatureScript: []byte{0x51, 0x51},
	})
	cb.AddTxOut(wire.NewTxOut(0, []byte{0x51}, wire.TokenData{}))

	// Find a parent and child where the child sorts first.
	var parent, child *wire.MsgTx
	for i := uint32(0); ; i++ {
		parent = wire.NewMsgTx(1)
		parent.AddTxIn(wire.NewTxIn(wire.NewOutPoint(&chainhash.Hash{1}, i), nil))
		parent.AddTxOut(wire.NewTxOut(1000, []byte{0x51}, wire.TokenData{}))
		child = wire.NewMsgTx(1)
		ph := parent.TxHash()
		child.AddTxIn(wire.NewTxIn(wire.NewOutPoint(&ph, 0), nil))
		child.AddTxOut(wire.NewTxOut(900, []byte{0x51}, wire.TokenData{}))
		ch := child.TxHash()
		if ch.Compare(&ph) < 0 {
			break
		}
	}
	var blk wire.MsgBlock
	blk.Header.Timestamp = time.Unix(time.Now().Unix(), 0)
	for _, tx := range []*wire.MsgTx{cb, child, parent} {
		if err := blk.AddTransaction(tx); err != nil {
			t.Fatal(err)
		}
	}
	state := newGbtWorkState(blockchain.NewMedianTime())
	state.prevHash = &chainhash.Hash{}
	state.template = &mining.BlockTemplate{
		Block:     &blk,
		Fees:      []int64{-200, 100, 100},
		SigChecks: []int64{0, 0, 0},
	}
	res, err := state.blockTemplateResult(true, nil)
	if err != nil {
		t.Fatal(err)
	}
	if deps := res.Transactions[0].Depends; len(deps) != 1 || deps[0] != 2 {
		t.Fatalf("child depends on %v, want its parent at index 2", deps)
	}
	if deps := res.Transactions[1].Depends; len(deps) != 0 {
		t.Fatalf("parent depends on %v, want nothing", deps)
	}
}

// TestGBTBCHNFields ensures getblocktemplate lists each transaction with the
// txid and sigops members BCHN gives, sigops holding its sigchecks as in
// BCHN, and the sigoplimit BCHN gives, the block sigchecks limit, along with
// bchd's own members.
func TestGBTBCHNFields(t *testing.T) {
	cb := wire.NewMsgTx(1)
	cb.AddTxIn(&wire.TxIn{
		PreviousOutPoint: *wire.NewOutPoint(&chainhash.Hash{},
			wire.MaxPrevOutIndex),
		SignatureScript: []byte{0x51, 0x51},
	})
	cb.AddTxOut(wire.NewTxOut(0, []byte{0x51}, wire.TokenData{}))
	var blk wire.MsgBlock
	blk.Header.Timestamp = time.Unix(time.Now().Unix(), 0)
	if err := blk.AddTransaction(cb); err != nil {
		t.Fatal(err)
	}
	for i := range uint32(2) {
		tx := wire.NewMsgTx(2)
		tx.AddTxIn(wire.NewTxIn(wire.NewOutPoint(&chainhash.Hash{1}, i), nil))
		tx.AddTxOut(wire.NewTxOut(1000, []byte{0x51}, wire.TokenData{}))
		if err := blk.AddTransaction(tx); err != nil {
			t.Fatal(err)
		}
	}
	state := newGbtWorkState(blockchain.NewMedianTime())
	state.prevHash = &chainhash.Hash{}
	state.template = &mining.BlockTemplate{
		Block:           &blk,
		Fees:            []int64{-300, 100, 200},
		SigChecks:       []int64{1, 3, 5},
		ValidPayAddress: true,
		MaxBlockSize:    32000000,
		MaxSigChecks:    226950,
	}

	for _, useCoinbaseValue := range []bool{true, false} {
		res, err := state.blockTemplateResult(useCoinbaseValue, nil)
		if err != nil {
			t.Fatal(err)
		}
		marshalled, err := json.Marshal(res)
		if err != nil {
			t.Fatal(err)
		}
		var reply struct {
			SigOpLimit    *int64                   `json:"sigoplimit"`
			SigCheckLimit *int64                   `json:"sigchecklimit"`
			Transactions  []map[string]interface{} `json:"transactions"`
			CoinbaseTxn   map[string]interface{}   `json:"coinbasetxn"`
		}
		if err := json.Unmarshal(marshalled, &reply); err != nil {
			t.Fatal(err)
		}
		if reply.SigOpLimit == nil || *reply.SigOpLimit != 226950 ||
			reply.SigCheckLimit == nil || *reply.SigCheckLimit != 226950 {

			t.Errorf("result %s, want sigoplimit and sigchecklimit "+
				"226950", marshalled)
		}

		entries := reply.Transactions
		if !useCoinbaseValue {
			entries = append([]map[string]interface{}{reply.CoinbaseTxn},
				entries...)
		} else {
			entries = append([]map[string]interface{}{nil}, entries...)
		}
		for i, entry := range entries {
			if entry == nil {
				continue
			}
			hash := blk.Transactions[i].TxHash().String()
			sigChecks := float64(state.template.SigChecks[i])
			if entry["txid"] != hash || entry["hash"] != hash ||
				entry["sigops"] != sigChecks ||
				entry["sigchecks"] != sigChecks {

				t.Errorf("coinbase value %v, transaction %d: %v, want "+
					"txid and hash %s, sigops and sigchecks %v",
					useCoinbaseValue, i, entry, hash, sigChecks)
			}
		}
	}
}

// TestGBTLongPollPanicUnlocks ensures a panic in a getblocktemplate long poll
// request, which runRPCHandler recovers, leaves the block template state
// unlocked, so later getblocktemplate calls are not stuck behind it.
func TestGBTLongPollPanicUnlocks(t *testing.T) {
	quietRPCLog(t)

	// With no block template generator, making a template panics.
	s := &rpcServer{gbtWorkState: newGbtWorkState(blockchain.NewMedianTime())}
	_, err := runRPCHandler("getblocktemplate", func() (interface{}, error) {
		return handleGetBlockTemplateLongPoll(s, "", true, nil)
	})
	if rpcErr, ok := err.(*btcjson.RPCError); !ok ||
		rpcErr.Code != btcjson.ErrRPCInternal.Code {

		t.Fatalf("got error %v, want the internal error of a recovered "+
			"panic", err)
	}
	if !s.gbtWorkState.TryLock() {
		t.Fatal("block template state left locked")
	}
	s.gbtWorkState.Unlock()
}

// TestGBTLongPollReplies ensures a getblocktemplate long poll request is
// answered right away for an invalid or stale long poll ID, and for the
// current one once the block template is stale or the client has gone, each
// time leaving the block template state unlocked.
func TestGBTLongPollReplies(t *testing.T) {
	quietRPCLog(t)
	chain := newTestChain(t)
	timeSource := blockchain.NewMedianTime()
	gen := mining.NewBlkTmplGenerator(&mining.Policy{BlockMaxSize: 1000000},
		&chaincfg.RegressionNetParams, noTxSource{}, chain, timeSource,
		txscript.NewSigCache(10), txscript.NewHashCache(10))
	s := &rpcServer{
		cfg:          rpcserverConfig{Chain: chain, Generator: gen},
		gbtWorkState: newGbtWorkState(timeSource),
	}
	state := s.gbtWorkState

	// longPoll runs a long poll request and fails when it leaves the state
	// locked.
	errLocked := errors.New("block template state left locked")
	longPoll := func(id string, closeNotifier <-chan struct{}) (*btcjson.GetBlockTemplateResult, error) {
		res, err := handleGetBlockTemplateLongPoll(s, id, true, closeNotifier)
		if !state.TryLock() {
			return nil, errLocked
		}
		state.Unlock()
		if err != nil {
			return nil, err
		}
		return res.(*btcjson.GetBlockTemplateResult), nil
	}

	current, err := longPoll("invalid", nil)
	if err != nil || current.SubmitOld != nil || current.LongPollID == "" {
		t.Fatalf("invalid long poll ID: got %+v, %v", current, err)
	}
	stale := encodeTemplateID(&chainhash.Hash{1}, time.Now())
	res, err := longPoll(stale, nil)
	if err != nil || res.SubmitOld == nil || *res.SubmitOld {
		t.Fatalf("stale long poll ID: got %+v, %v", res, err)
	}

	// The current ID waits until the block template is stale.
	type reply struct {
		res *btcjson.GetBlockTemplateResult
		err error
	}
	done := make(chan reply, 1)
	go func() {
		res, err := longPoll(current.LongPollID, nil)
		done <- reply{res, err}
	}()
	var got reply
	for wait := true; wait; {
		state.Lock()
		state.notifyLongPollers(&chainhash.Hash{2}, false)
		state.Unlock()
		select {
		case got = <-done:
			wait = false
		case <-time.After(10 * time.Millisecond):
		}
	}
	if got.err != nil || got.res.SubmitOld == nil || !*got.res.SubmitOld {
		t.Fatalf("current long poll ID: got %+v, %v", got.res, got.err)
	}

	// It also returns when the client goes.
	closeNotifier := make(chan struct{})
	go func() {
		res, err := longPoll(current.LongPollID, closeNotifier)
		done <- reply{res, err}
	}()
	close(closeNotifier)
	select {
	case got = <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("long poll did not return when the client went")
	}
	if got.err != ErrClientQuit {
		t.Fatalf("long poll after the client went: got %+v, %v", got.res,
			got.err)
	}
}

// TestKnownBlockReasons ensures blocks the chain already has are reported by
// submitblock and proposals with the reasons Bitcoin Cash Node uses.
func TestKnownBlockReasons(t *testing.T) {
	quietRPCLog(t)
	chain := newTestChain(t)
	s := &rpcServer{cfg: rpcserverConfig{Chain: chain,
		SyncMgr: &submitSyncMgr{err: blockchain.RuleError{
			ErrorCode: blockchain.ErrDuplicateBlock,
		}}}}

	// Three blocks on genesis: one paying too much, one on the main
	// chain and one on a side chain.
	bad := solvedBlock(t, chain, 1, nil)
	main := solvedBlock(t, chain, 0, nil)
	side := solvedBlock(t, chain, -1, nil)
	if _, _, err := chain.ProcessBlock(bad, blockchain.BFNone); err == nil {
		t.Fatal("block paying too much was accepted")
	}
	for _, block := range []*bchutil.Block{main, side} {
		_, _, err := chain.ProcessBlock(block, blockchain.BFFastAdd)
		if err != nil {
			t.Fatal(err)
		}
	}
	orphan := solvedBlock(t, chain, 0, &chainhash.Hash{1})
	_, isOrphan, err := chain.ProcessBlock(orphan, blockchain.BFNone)
	if err != nil || !isOrphan {
		t.Fatalf("orphan: orphan %v, err %v", isOrphan, err)
	}

	for _, test := range []struct {
		name     string
		block    *bchutil.Block
		submit   string
		proposal string
	}{
		{"invalid", bad, "duplicate-invalid", "duplicate-invalid"},
		{"main chain", main, "duplicate", "duplicate"},
		{"side chain", side, "duplicate", "duplicate-inconclusive"},
		{"orphan", orphan, "prev-blk-not-found",
			"inconclusive-not-best-prevblk"},
	} {
		data := blockHex(t, test.block)
		res, err := handleSubmitBlock(s,
			&btcjson.SubmitBlockCmd{HexBlock: data}, nil)
		if err != nil || res != test.submit {
			t.Errorf("%s: submitblock: got %v, %v, want %q", test.name,
				res, err, test.submit)
		}
		res, err = handleGetBlockTemplateProposal(s,
			&btcjson.TemplateRequest{Data: data})
		if err != nil || res != test.proposal {
			t.Errorf("%s: proposal: got %v, %v, want %q", test.name,
				res, err, test.proposal)
		}
	}
}

// countingTxSource is a mining.TxSource without transactions that counts
// changes.
type countingTxSource struct {
	noTxSource
	changes atomic.Uint64
}

func (s *countingTxSource) Changes() uint64 { return s.changes.Load() }

// gbtTest is an RPC server that serves block templates.
type gbtTest struct {
	*testing.T
	s   *rpcServer
	src *countingTxSource
}

func newGbtTest(t *testing.T, chain *blockchain.BlockChain) *gbtTest {
	timeSource := blockchain.NewMedianTime()
	src := &countingTxSource{}
	gen := mining.NewBlkTmplGenerator(&mining.Policy{BlockMaxSize: 1000000},
		&chaincfg.RegressionNetParams, src, chain, timeSource,
		txscript.NewSigCache(10), txscript.NewHashCache(10))
	return &gbtTest{T: t, src: src, s: &rpcServer{
		cfg:          rpcserverConfig{Chain: chain, Generator: gen},
		gbtWorkState: newGbtWorkState(timeSource),
	}}
}

// template returns the long poll ID of the template a caller gets.
func (g *gbtTest) template() string {
	g.Helper()
	state := g.s.gbtWorkState
	state.Lock()
	defer state.Unlock()
	if err := state.updateBlockTemplate(g.s, true); err != nil {
		g.Fatal(err)
	}
	return encodeTemplateID(state.prevHash, state.lastGenerated)
}

// age makes the template older and returns its new long poll ID.
func (g *gbtTest) age(by time.Duration) string {
	state := g.s.gbtWorkState
	state.Lock()
	defer state.Unlock()
	state.lastGenerated = state.lastGenerated.Add(-by)
	return encodeTemplateID(state.prevHash, state.lastGenerated)
}

// longPoll starts a long poll and returns a channel that is closed once it is
// answered.
func (g *gbtTest) longPoll(id string) <-chan struct{} {
	quit, done := make(chan struct{}), make(chan struct{})
	ended := make(chan struct{})
	g.Cleanup(func() {
		close(quit)
		<-ended
	})
	go func() {
		defer close(ended)
		_, err := handleGetBlockTemplateLongPoll(g.s, id, true, quit)
		if err == nil {
			close(done)
		}
	}()
	return done
}

func (g *gbtTest) requireWaiting(what string, polls ...<-chan struct{}) {
	g.Helper()
	time.Sleep(200 * time.Millisecond)
	for i, poll := range polls {
		select {
		case <-poll:
			g.Fatalf("%s: long poll %d was answered", what, i)
		default:
		}
	}
}

func (g *gbtTest) requireAnswered(what string, polls ...<-chan struct{}) {
	g.Helper()
	for i, poll := range polls {
		select {
		case <-poll:
		case <-time.After(10 * time.Second):
			g.Fatalf("%s: long poll %d was not answered", what, i)
		}
	}
}

// TestGBTRegeneratedForEveryChange ensures a template is replaced after 5
// seconds for any change of the memory pool, also one in the same second as the
// change before it.
func TestGBTRegeneratedForEveryChange(t *testing.T) {
	quietRPCLog(t)
	g := newGbtTest(t, newTestChain(t))
	g.src.changes.Add(1)
	g.template()
	id := g.age((gbtRegenerateSeconds + 1) * time.Second)
	if got := g.template(); got != id {
		t.Fatal("the template was replaced without a change")
	}
	g.src.changes.Add(1)
	if got := g.template(); got == id {
		t.Fatal("the template was not replaced after a change")
	}
}

// TestGBTLongPollNewTransactions ensures a long poll is answered for new
// transactions once its template is 60 seconds old, whether they came before or
// after, and not when another caller has the template replaced before.
func TestGBTLongPollNewTransactions(t *testing.T) {
	quietRPCLog(t)
	g := newGbtTest(t, newTestChain(t))

	// Another caller has the template replaced.
	g.template()
	id := g.age((gbtRegenerateSeconds + 1) * time.Second)
	first := g.longPoll(id)
	g.requireWaiting("current template", first)
	g.src.changes.Add(1)
	g.s.gbtWorkState.NotifyMempoolTx()
	if g.template() == id {
		t.Fatal("the template was not replaced")
	}
	second := g.longPoll(id)
	g.requireWaiting("replaced template", first, second)

	// A transaction comes just before the template is old enough, and none
	// after.
	id = g.age((gbtLongPollSeconds - 3) * time.Second)
	poll := g.longPoll(id)
	g.requireWaiting("template 57 seconds old", poll)
	g.src.changes.Add(1)
	g.s.gbtWorkState.NotifyMempoolTx()
	g.requireWaiting("template under 60 seconds old", poll)
	g.requireAnswered("template 60 seconds old", poll)

	// A transaction comes once the template is old enough.
	g.template()
	id = g.age(2 * gbtLongPollSeconds * time.Second)
	poll = g.longPoll(id)
	g.requireWaiting("old template without a change", poll)
	g.src.changes.Add(1)
	g.s.gbtWorkState.NotifyMempoolTx()
	g.requireAnswered("transaction after 60 seconds", poll)
}

// TestGBTLongPollTipChanges ensures a long poll is answered when a block becomes
// the tip, when the tip is parked or invalidated and no other block takes its
// place, and when it is restored, but not for a block on a side chain.
func TestGBTLongPollTipChanges(t *testing.T) {
	quietRPCLog(t)
	for name, remove := range map[string]func(*blockchain.BlockChain, *chainhash.Hash) error{
		"park":       (*blockchain.BlockChain).ParkBlock,
		"invalidate": (*blockchain.BlockChain).InvalidateBlock,
	} {
		t.Run(name, func(t *testing.T) {
			blockchain.UseLogger(bchlog.Disabled)
			mining.UseLogger(bchlog.Disabled)
			t.Cleanup(func() {
				blockchain.UseLogger(chanLog)
				mining.UseLogger(minrLog)
			})
			db, err := database.Create("ffldb",
				filepath.Join(t.TempDir(), "db"), wire.TestNet)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { db.Close() })
			chain, err := blockchain.New(&blockchain.Config{
				DB:                   db,
				ChainParams:          &chaincfg.RegressionNetParams,
				TimeSource:           blockchain.NewMedianTime(),
				ExcessiveBlockSize:   32000000,
				NoAutomaticUnparking: true,
			})
			if err != nil {
				t.Fatal(err)
			}
			g := newGbtTest(t, chain)
			g.s.ntfnMgr = newWsNotificationManager(g.s)
			g.s.ntfnMgr.Start()
			t.Cleanup(func() {
				g.s.ntfnMgr.Shutdown()
				g.s.ntfnMgr.WaitForShutdown()
			})
			chain.Subscribe(g.s.handleBlockchainNotification)
			side := solvedBlock(t, chain, -1, nil)

			poll := g.longPoll(g.template())
			g.requireWaiting("current template", poll)
			mineTestBlock(t, chain, nil)
			g.requireAnswered("new tip", poll)

			poll = g.longPoll(g.template())
			g.requireWaiting("current template", poll)
			tip := chain.BestSnapshot().Hash
			if err := remove(chain, &tip); err != nil {
				t.Fatal(err)
			}
			if height := chain.BestSnapshot().Height; height != 0 {
				t.Fatalf("tip at height %d, want 0", height)
			}
			g.requireAnswered("tip moved back", poll)

			poll = g.longPoll(g.template())
			g.requireWaiting("template after the tip moved back", poll)
			restore := chain.UnparkBlock
			if name == "invalidate" {
				restore = chain.ReconsiderBlock
			}
			if err := restore(&tip); err != nil {
				t.Fatal(err)
			}
			if height := chain.BestSnapshot().Height; height != 1 {
				t.Fatalf("tip at height %d, want 1", height)
			}
			g.requireAnswered("tip restored", poll)

			poll = g.longPoll(g.template())
			g.requireWaiting("template after the tip was restored", poll)
			_, _, err = chain.ProcessBlock(side, blockchain.BFNone)
			if err != nil {
				t.Fatal(err)
			}
			g.requireWaiting("side chain block", poll)
		})
	}
}
