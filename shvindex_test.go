// Copyright (c) 2026 The bchd developers
// Use of this source code is governed by an ISC
// license that can be found in the LICENSE file.

package main

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gcash/bchd/addrmgr"
	"github.com/gcash/bchd/blockchain"
	"github.com/gcash/bchd/chaincfg"
	"github.com/gcash/bchd/chaincfg/chainhash"
	"github.com/gcash/bchd/database"
	"github.com/gcash/bchd/mining"
	"github.com/gcash/bchd/shv"
	"github.com/gcash/bchd/wire"
	"github.com/gcash/bchlog"
	"github.com/gcash/bchutil"
)

// quietSHVLog disables the index logger for the test, since the log rotator
// is not set up under test.  It is called after the test's database is
// created, whose cleanup hands the index logger back to the indexers.
func quietSHVLog(t *testing.T) {
	t.Helper()
	old := indxLog
	indxLog = bchlog.Disabled
	t.Cleanup(func() { indxLog = old })
}

// newSHVTestChain returns a regtest chain holding only the genesis block, and
// an SHV index over it that follows its notifications, with its database.
func newSHVTestChain(t *testing.T) (*blockchain.BlockChain, database.DB, *shvIndex) {
	t.Helper()
	chain, db := newTestChainDB(t)
	quietSHVLog(t)
	x, err := newSHVIndex(chain)
	if err != nil {
		t.Fatal(err)
	}
	chain.Subscribe(x.handleBlockchainNotification)
	return chain, db, x
}

// mineSHVBlock connects a block on the chain's tip whose coinbase pays less
// satoshis less than allowed, so that blocks on the same parent can differ.
func mineSHVBlock(t *testing.T, chain *blockchain.BlockChain, less int64) *bchutil.Block {
	t.Helper()
	block := solvedBlock(t, chain, -less, nil)
	isMainChain, isOrphan, err := chain.ProcessBlock(block, blockchain.BFNone)
	if err != nil || !isMainChain || isOrphan {
		t.Fatalf("block %v: main chain %v, orphan %v, %v", block.Hash(),
			isMainChain, isOrphan, err)
	}
	return block
}

// mainChainHashes returns the hashes of the main chain's blocks.
func mainChainHashes(t *testing.T, chain *blockchain.BlockChain) []chainhash.Hash {
	t.Helper()
	best := chain.BestSnapshot()
	hashes, err := chain.HeightRange(0, best.Height+1)
	if err != nil || len(hashes) != int(best.Height)+1 {
		t.Fatalf("main chain hashes: %d, %v", len(hashes), err)
	}
	return hashes
}

// checkSHVIndex ensures the index covers the chain's main chain: that at
// every commitment height its root is the root of an accumulator over the
// main chain's hashes up to that height, that each block up to there is
// proven to that root and to its peak with its own header, and that
// commitments above the tip and blocks above the main chain are refused.
func checkSHVIndex(t *testing.T, x *shvIndex, chain *blockchain.BlockChain) {
	t.Helper()
	hashes := mainChainHashes(t, chain)
	tip, inStep := x.tipHeight()
	if !inStep || int(tip) != len(hashes)-1 {
		t.Fatalf("index at height %d, in step %v, want %d", tip, inStep,
			len(hashes)-1)
	}

	var acc shv.Accumulator
	for c := range hashes {
		if err := acc.Extend(&hashes[c]); err != nil {
			t.Fatal(err)
		}
		commitment := uint64(c)
		if root, ok := x.blockRoot(&hashes[c], int32(c)); !ok ||
			root != acc.Root() {

			t.Fatalf("commitment %d: root %v, %v, want %v", c, root, ok,
				acc.Root())
		}
		for b := 0; b <= c; b++ {
			height := uint64(b)
			header, branch, root, err := x.proof(true, height, commitment)
			if err != nil || header.BlockHash() != hashes[b] ||
				root != acc.Root() ||
				!acc.VerifyProofToRoot(height, &hashes[b], branch) {

				t.Fatalf("block %d, commitment %d: proof to the root "+
					"not verified: %v", b, c, err)
			}
			header, branch, peak, err := x.proof(false, height, commitment)
			if err != nil || header.BlockHash() != hashes[b] ||
				!slices.Contains(acc.Peaks(), peak) ||
				!acc.VerifyProofToPeak(height, &hashes[b], branch) {

				t.Fatalf("block %d, commitment %d: proof to the peak "+
					"not verified: %v", b, c, err)
			}
		}
	}

	above := uint64(len(hashes))
	if _, _, _, err := x.proof(true, 0, above); err != errSHVCommitment {
		t.Errorf("commitment above the tip: %v", err)
	}
	if _, _, _, err := x.proof(false, above, above); err != errSHVCommitment {
		t.Errorf("block and commitment above the tip: %v", err)
	}
	if _, _, _, err := x.proof(false, above, 0); err != shv.ErrLeafIndex {
		t.Errorf("block above the commitment: %v", err)
	}
	if _, ok := x.blockRoot(&hashes[0], int32(above)); ok {
		t.Error("root above the tip")
	}
}

// TestSHVIndexFollowsChain ensures the SHV index of a real chain stays the MMR
// of its main chain, from the chain's notifications alone, as blocks are
// connected, disconnected and reorganized, and that building it again, also on
// the chain reopened from its database, gives the same index.
func TestSHVIndexFollowsChain(t *testing.T) {
	// This test reorganizes 6 blocks deep with one extra block, so run
	// without deep-reorg parking.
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
		ChainParams:        &chaincfg.RegressionNetParams,
		TimeSource:         blockchain.NewMedianTime(),
		UtxoCacheMaxSize:   16 * 1024 * 1024,
		ExcessiveBlockSize: 32000000,
		NoParkDeepReorg:    true,
	})
	if err != nil {
		t.Fatal(err)
	}
	quietSHVLog(t)

	// Once built, the index can't read hashes from the chain, so that it
	// follows the chain from the notifications alone, and never falls back
	// to reading the chain again.
	failing := &failingSHVChain{BlockChain: chain}
	x, err := newSHVIndex(failing)
	if err != nil {
		t.Fatal(err)
	}
	failing.Subscribe(x.handleBlockchainNotification)
	failing.fail.Store(true)
	checkSHVIndex(t, x, chain)

	for range 20 {
		mineSHVBlock(t, chain, 0)
		checkSHVIndex(t, x, chain)
	}
	original := mainChainHashes(t, chain)

	// Disconnect the blocks from height 18 up, and connect two others in
	// their place.
	if err := chain.InvalidateBlock(&original[18]); err != nil {
		t.Fatal(err)
	}
	if best := chain.BestSnapshot(); best.Height != 17 {
		t.Fatalf("tip at %d after invalidating block 18", best.Height)
	}
	checkSHVIndex(t, x, chain)
	for i := range 2 {
		mineSHVBlock(t, chain, int64(i)+1)
	}
	checkSHVIndex(t, x, chain)

	// A competing branch from block 13 reorganizes the chain once it is
	// longer: blocks 19 to 14 are disconnected and the branch's 14 to 20
	// connected, in one reorganization.
	prev := original[13]
	for height := int32(14); height <= 20; height++ {
		// Each block is a second later than the last, so its time is
		// past the branch's median time.
		block := solvedBlockWith(t, chain, func(msg *wire.MsgBlock) {
			msg.Transactions[0].TxOut[0].Value -= int64(height)
			msg.Header.PrevBlock = prev
			msg.Header.Timestamp = msg.Header.Timestamp.Add(
				time.Duration(height) * time.Second)
		})
		isMainChain, _, err := chain.ProcessBlock(block, blockchain.BFNone)
		if err != nil || isMainChain != (height == 20) {
			t.Fatalf("branch block %d: main chain %v, %v", height,
				isMainChain, err)
		}
		if height < 20 {
			checkSHVIndex(t, x, chain)
		}
		prev = *block.Hash()
	}
	if best := chain.BestSnapshot(); best.Hash != prev || best.Height != 20 {
		t.Fatalf("tip %v at %d, want the branch's block 20", best.Hash,
			best.Height)
	}
	checkSHVIndex(t, x, chain)
	if hashes := mainChainHashes(t, chain); !slices.Equal(hashes[:14],
		original[:14]) || hashes[14] == original[14] {

		t.Fatal("the reorganization did not replace blocks 14 and up")
	}
	original = mainChainHashes(t, chain)

	// An index built afresh from the chain is the same, also from the
	// chain reopened from its database, as when the node restarts.
	rebuilt, err := newSHVIndex(chain)
	if err != nil {
		t.Fatal(err)
	}
	checkSHVIndex(t, rebuilt, chain)
	if rebuilt.mmr.NodeCount() != x.mmr.NodeCount() || rebuilt.tip != x.tip {
		t.Fatalf("rebuilt index has %d nodes and tip %v, want %d and %v",
			rebuilt.mmr.NodeCount(), rebuilt.tip, x.mmr.NodeCount(), x.tip)
	}
	if err := chain.FlushCachedState(blockchain.FlushRequired); err != nil {
		t.Fatal(err)
	}
	reopened := newRPCTestChainOn(t, db)
	restarted, err := newSHVIndex(reopened)
	if err != nil {
		t.Fatal(err)
	}
	checkSHVIndex(t, restarted, reopened)
	for c := range original {
		want, _ := x.blockRoot(&original[c], int32(c))
		if got, ok := restarted.blockRoot(&original[c], int32(c)); !ok ||
			got != want {

			t.Fatalf("commitment %d: restarted root %v, want %v", c, got,
				want)
		}
	}
}

// TestSHVIndexCatchesUp ensures the index catches up with blocks it was not
// notified of, as fast sync adds headers without notifications, refusing
// commitments above its tip meanwhile, and builds again from genesis when its
// tip has left the main chain.
func TestSHVIndexCatchesUp(t *testing.T) {
	chain, _ := newTestChainDB(t)
	quietSHVLog(t)
	x, err := newSHVIndex(chain)
	if err != nil {
		t.Fatal(err)
	}

	// The index does not follow the chain's notifications here, so it
	// stays at genesis while blocks are connected, and refuses the
	// commitments above it.
	for range 5 {
		mineSHVBlock(t, chain, 0)
	}
	if _, _, _, err := x.proof(true, 0, 3); err != errSHVCommitment {
		t.Fatalf("commitment above the index's tip: %v", err)
	}
	if _, _, _, err := x.proof(true, 0, 0); err != nil {
		t.Fatalf("genesis: %v", err)
	}

	// By-hash request for a main-chain block above the index's tip gets
	// status 2 with its resolved height, while a block off the main chain
	// or unknown gets status 1.
	chainHashes := mainChainHashes(t, chain)
	aboveTipReq := wire.NewSHVRequestByHash(true, 0, &chainHashes[2])
	resp, ok := x.response(&aboveTipReq)
	if !ok || resp.Status != wire.SHVStatusAboveCommitment ||
		resp.BlockHeight != 2 || resp.CommitmentHash != chainHashes[0] {

		t.Fatalf("by-hash above index tip: ok=%v resp=%+v, want status 2 height 2 commit %v",
			ok, resp, chainHashes[0])
	}
	unknown := chainhash.Hash{0xaa}
	unknownReq := wire.NewSHVRequestByHash(true, 0, &unknown)
	resp, ok = x.response(&unknownReq)
	if !ok || resp.Status != wire.SHVStatusNotFound ||
		resp.CommitmentHash != chainHashes[0] {

		t.Fatalf("unknown by-hash: ok=%v resp=%+v, want status 1 commit %v",
			ok, resp, chainHashes[0])
	}

	// The next block's notification brings it in step.
	notify := func(typ blockchain.NotificationType, block *bchutil.Block) {
		x.handleBlockchainNotification(&blockchain.Notification{
			Type: typ, Data: block})
	}
	notify(blockchain.NTBlockConnected, mineSHVBlock(t, chain, 0))
	checkSHVIndex(t, x, chain)

	// Blocks disconnected and replaced without notifications leave the
	// index's tip out of the main chain, so the next notification builds
	// it again from genesis.
	hashes := mainChainHashes(t, chain)
	if err := chain.InvalidateBlock(&hashes[3]); err != nil {
		t.Fatal(err)
	}
	notify(blockchain.NTBlockConnected, mineSHVBlock(t, chain, 1))
	checkSHVIndex(t, x, chain)

	// A notification that does not fit the index, such as the
	// disconnection of a block that is not its tip, also brings it in step
	// with the chain.
	stale, err := chain.BlockByHeight(2)
	if err != nil {
		t.Fatal(err)
	}
	notify(blockchain.NTBlockDisconnected, stale)
	checkSHVIndex(t, x, chain)

	// Other notifications are ignored.
	notify(blockchain.NTBlockAccepted, stale)
	x.handleBlockchainNotification(&blockchain.Notification{
		Type: blockchain.NTBlockConnected, Data: "not a block"})
	checkSHVIndex(t, x, chain)
}

// failingSHVChain is a chain whose HeightRange fails while fail is set.
type failingSHVChain struct {
	*blockchain.BlockChain
	fail atomic.Bool
}

// HeightRange fails while fail is set, and otherwise reads the chain.
func (c *failingSHVChain) HeightRange(startHeight, endHeight int32) ([]chainhash.Hash, error) {
	if c.fail.Load() {
		return nil, errors.New("injected failure")
	}
	return c.BlockChain.HeightRange(startHeight, endHeight)
}

// TestSHVIndexInit ensures the server builds the SHV index and advertises
// SFNodeSHV by default, that --noshv turns both off, that a failure to build
// the index turns SHV off while the node runs on, and that a failure to bring
// the index in step later leaves it refusing proofs until a later block
// brings it in step.
func TestSHVIndexInit(t *testing.T) {
	oldAddrMe := addrMe
	t.Cleanup(func() { addrMe = oldAddrMe })
	newServerOn := func(noSHV bool, fail bool) (*server, *failingSHVChain) {
		t.Helper()
		useTestConfig(t, &config{NoSHV: noSHV})
		blockChain, _ := newTestChainDB(t)
		quietSHVLog(t)
		chain := &failingSHVChain{BlockChain: blockChain}
		chain.fail.Store(fail)
		amgr := addrmgr.New(t.TempDir(), nil)
		na := wire.NewNetAddressV2IPPort(net.ParseIP("204.124.8.100"),
			8333, defaultServices)
		if err := amgr.AddLocalAddress(na, addrmgr.InterfacePrio); err != nil {
			t.Fatal(err)
		}
		addrMe = na.ToLegacy()
		s := &server{addrManager: amgr, services: defaultServices}
		s.initSHVIndex(chain)
		return s, chain
	}

	s, _ := newServerOn(true, false)
	if s.shvIndex != nil || s.services&wire.SFNodeSHV != 0 {
		t.Errorf("--noshv: index %v, services %v", s.shvIndex, s.services)
	}
	if addrs := s.addrManager.LocalAddresses(); len(addrs) != 1 ||
		addrs[0].NA.Services != defaultServices&^wire.SFNodeSHV {

		t.Errorf("--noshv local addresses services: %+v", addrs)
	}
	if addrMe.Services != defaultServices&^wire.SFNodeSHV {
		t.Errorf("--noshv addrMe services: %v", addrMe.Services)
	}
	s, _ = newServerOn(false, true)
	if s.shvIndex != nil || s.services&wire.SFNodeSHV != 0 {
		t.Errorf("failed build: index %v, services %v", s.shvIndex,
			s.services)
	}
	if s.services != defaultServices&^wire.SFNodeSHV {
		t.Errorf("failed build changed other services: %v", s.services)
	}
	if addrs := s.addrManager.LocalAddresses(); len(addrs) != 1 ||
		addrs[0].NA.Services != defaultServices&^wire.SFNodeSHV {

		t.Errorf("failed build local addresses services: %+v", addrs)
	}
	if addrMe.Services != defaultServices&^wire.SFNodeSHV {
		t.Errorf("failed build addrMe services: %v", addrMe.Services)
	}

	s, chain := newServerOn(false, false)
	if s.shvIndex == nil || s.services != defaultServices {
		t.Fatalf("default: index %v, services %v", s.shvIndex, s.services)
	}
	x := s.shvIndex

	// The index follows the chain's notifications.
	for range 3 {
		mineSHVBlock(t, chain.BlockChain, 0)
	}
	checkSHVIndex(t, x, chain.BlockChain)

	// A notification that does not fit makes the index read the chain,
	// which fails, so the index refuses proofs.
	chain.fail.Store(true)
	stale, err := chain.BlockByHeight(1)
	if err != nil {
		t.Fatal(err)
	}
	x.handleBlockchainNotification(&blockchain.Notification{
		Type: blockchain.NTBlockDisconnected, Data: stale})
	if _, _, _, err := x.proof(true, 0, 0); err != errSHVNotInStep {
		t.Fatalf("proof while out of step: %v", err)
	}
	if _, ok := x.blockRoot(stale.Hash(), 1); ok {
		t.Fatal("root while out of step")
	}
	if _, inStep := x.tipHeight(); inStep {
		t.Fatal("in step after a failed build")
	}

	// While HeightRange keeps failing, responses returns false rather than
	// looping.
	if _, ok := x.responses([]wire.SHVRequest{
		wire.NewSHVRequestByHeight(true, 0, 0)}); ok {

		t.Fatal("responses succeeded while chain failed")
	}

	// Once HeightRange succeeds again, responses brings the index into
	// step under its write lock without waiting for the next block.
	chain.fail.Store(false)
	resps, ok := x.responses([]wire.SHVRequest{
		wire.NewSHVRequestByHeight(true, 0, 0)})
	if !ok || len(resps) != 1 || resps[0].Status != wire.SHVStatusFound {
		t.Fatalf("responses did not recover out-of-step index: ok=%v resps=%+v",
			ok, resps)
	}
	checkSHVIndex(t, x, chain.BlockChain)

	// The next block still keeps it in step.
	mineSHVBlock(t, chain.BlockChain, 0)
	checkSHVIndex(t, x, chain.BlockChain)
}

// TestSHVIndexConcurrentProofs ensures proofs served while blocks are
// connected, disconnected and reorganized are each consistent: the header is
// one of the chain's, and the proof leads from its hash to the root returned.
func TestSHVIndexConcurrentProofs(t *testing.T) {
	chain, _, x := newSHVTestChain(t)

	// A block is known before it is connected, as a proof of it may be
	// served as soon as it is.
	var known sync.Map
	known.Store(chain.BestSnapshot().Hash, true)
	mine := func(less int64) {
		t.Helper()
		block := solvedBlock(t, chain, -less, nil)
		known.Store(*block.Hash(), true)
		isMainChain, _, err := chain.ProcessBlock(block, blockchain.BFNone)
		if err != nil || !isMainChain {
			t.Fatalf("block %v: main chain %v, %v", block.Hash(),
				isMainChain, err)
		}
	}
	for range 8 {
		mine(0)
	}

	done := make(chan struct{})
	var wg sync.WaitGroup
	var served, refused atomic.Int64
	for worker := range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; ; i++ {
				select {
				case <-done:
					return
				default:
				}
				commitment := uint64(i % 16)
				height := uint64(worker+i) % (commitment + 1)
				header, branch, root, err := x.proof(true, height,
					commitment)
				if err != nil {
					refused.Add(1)
					continue
				}
				leaf := header.BlockHash()
				if _, ok := known.Load(leaf); !ok {
					t.Errorf("block %d, commitment %d: unknown header "+
						"%v", height, commitment, leaf)
					return
				}
				if !shv.VerifyProofToRoot(&root, commitment+1, height,
					&leaf, branch) {

					t.Errorf("block %d, commitment %d: proof not "+
						"verified", height, commitment)
					return
				}

				batch := []wire.SHVRequest{
					wire.NewSHVRequestByHeight(true, commitment, height),
					wire.NewSHVRequestByHeight(false, commitment, commitment),
					wire.NewSHVRequestByHeight(true, commitment+3, 0),
				}
				resps, ok := x.responses(batch)
				if !ok {
					t.Errorf("responses returned !ok during concurrent reorgs")
					return
				}
				if resps[0].Status != resps[1].Status {
					t.Errorf("inconsistent status at equal commitment: "+
						"%d vs %d", resps[0].Status, resps[1].Status)
					return
				}
				if resps[0].Status == wire.SHVStatusFound &&
					(resps[0].CommitmentHash != resps[1].CommitmentHash ||
						resps[1].CommitmentHash != resps[1].Header.BlockHash()) {

					t.Errorf("inconsistent commitment hash in batch: "+
						"%v vs %v", resps[0].CommitmentHash,
						resps[1].CommitmentHash)
					return
				}
				if resps[0].Status == wire.SHVStatusCommitmentAboveTip &&
					resps[2].Status != wire.SHVStatusCommitmentAboveTip {

					t.Errorf("status 3 at %d alongside status %d at %d",
						commitment, resps[2].Status, commitment+3)
					return
				}
				served.Add(1)
			}
		}()
	}

	deadline := time.Now().Add(10 * time.Second)
	for round := int64(1); round <= 6 && time.Now().Before(deadline); round++ {
		for range 2 {
			mine(0)
		}
		hashes := mainChainHashes(t, chain)
		fork := hashes[len(hashes)-3]
		if err := chain.InvalidateBlock(&fork); err != nil {
			t.Fatal(err)
		}
		for range 3 {
			mine(round)
		}
	}
	close(done)
	wg.Wait()

	if served.Load() == 0 {
		t.Fatal("no proof was served")
	}
	t.Logf("%d proofs served, %d refused", served.Load(), refused.Load())
	checkSHVIndex(t, x, chain)
}

// TestSHVResponseStatus ensures each request is answered with the status,
// echoed fields and commitment hash for its outcome, following CHIP-2026-02
// status precedence when multiple conditions fail at once.
func TestSHVResponseStatus(t *testing.T) {
	chain, _, x := newSHVTestChain(t)
	for range 4 {
		mineSHVBlock(t, chain, 0)
	}
	hashes := mainChainHashes(t, chain)
	tip := uint64(len(hashes) - 1)
	unknown := chainhash.Hash{0x01}
	reserved := wire.NewSHVRequestByHeight(false, tip, 1)
	reserved.Type |= 0x04
	reservedMulti := wire.NewSHVRequestByHash(true, tip+10, &unknown)
	reservedMulti.Type |= 0x80

	tests := []struct {
		name           string
		req            wire.SHVRequest
		status         uint8
		wantHeight     uint64
		wantCommitHash chainhash.Hash
	}{
		{"by height", wire.NewSHVRequestByHeight(true, tip, 1),
			wire.SHVStatusFound, 1, hashes[tip]},
		{"by hash", wire.NewSHVRequestByHash(false, tip, &hashes[2]),
			wire.SHVStatusFound, 2, hashes[tip]},
		{"reserved type", reserved, wire.SHVStatusReservedType, 0,
			chainhash.Hash{}},
		{"reserved beats above tip and unknown hash", reservedMulti,
			wire.SHVStatusReservedType, 0, chainhash.Hash{}},
		{"above tip beats by-height above commitment",
			wire.NewSHVRequestByHeight(false, tip+2, tip+5),
			wire.SHVStatusCommitmentAboveTip, 0, chainhash.Hash{}},
		{"above tip beats unknown hash",
			wire.NewSHVRequestByHash(true, tip+1, &unknown),
			wire.SHVStatusCommitmentAboveTip, 0, chainhash.Hash{}},
		{"by-height above tip but commitment valid",
			wire.NewSHVRequestByHeight(false, 2, tip+5),
			wire.SHVStatusAboveCommitment, tip + 5, hashes[2]},
		{"unknown hash", wire.NewSHVRequestByHash(true, tip, &unknown),
			wire.SHVStatusNotFound, 0, hashes[tip]},
		{"above the commitment", wire.NewSHVRequestByHeight(false, 1, 3),
			wire.SHVStatusAboveCommitment, 3, hashes[1]},
		{"hash above the commitment", wire.NewSHVRequestByHash(false, 0,
			&hashes[len(hashes)-1]), wire.SHVStatusAboveCommitment, tip,
			hashes[0]},
		{"commitment above the tip", wire.NewSHVRequestByHeight(true,
			tip+5, 1), wire.SHVStatusCommitmentAboveTip, 0, chainhash.Hash{}},
	}
	for _, test := range tests {
		resp, ok := x.response(&test.req)
		if !ok {
			t.Fatalf("%s: index not in step", test.name)
		}
		if resp.Status != test.status || resp.Type != test.req.Type ||
			resp.CommitmentHeight != test.req.CommitmentHeight {

			t.Errorf("%s: got type %#x status %d commitment %d, want %#x %d %d",
				test.name, resp.Type, resp.Status, resp.CommitmentHeight,
				test.req.Type, test.status, test.req.CommitmentHeight)
			continue
		}
		if resp.BlockHeight != test.wantHeight ||
			resp.CommitmentHash != test.wantCommitHash {

			t.Errorf("%s: height %d commitHash %v, want %d %v", test.name,
				resp.BlockHeight, resp.CommitmentHash, test.wantHeight,
				test.wantCommitHash)
			continue
		}
		if test.status == wire.SHVStatusFound &&
			resp.Header.BlockHash() != hashes[int(resp.BlockHeight)] {

			t.Errorf("%s: header hash %v, want %v", test.name,
				resp.Header.BlockHash(), hashes[int(resp.BlockHeight)])
		}
	}
}

type vectorSHVChain struct {
	headers []wire.BlockHeader
	hashes  []chainhash.Hash
	byHash  map[chainhash.Hash]int32
}

func (c *vectorSHVChain) BestSnapshot() *blockchain.BestState {
	tip := len(c.hashes) - 1
	return &blockchain.BestState{Hash: c.hashes[tip], Height: int32(tip)}
}

func (c *vectorSHVChain) DisconnectCount() uint64 { return 0 }

func (c *vectorSHVChain) MainChainHasBlock(hash *chainhash.Hash) bool {
	_, ok := c.byHash[*hash]
	return ok
}

func (c *vectorSHVChain) HeightRange(startHeight, endHeight int32) ([]chainhash.Hash, error) {
	if startHeight < 0 || startHeight >= int32(len(c.hashes)) {
		return nil, nil
	}
	if endHeight > int32(len(c.hashes)) {
		endHeight = int32(len(c.hashes))
	}
	out := make([]chainhash.Hash, endHeight-startHeight)
	copy(out, c.hashes[startHeight:endHeight])
	return out, nil
}

func (c *vectorSHVChain) BlockHashByHeight(height int32) (*chainhash.Hash, error) {
	if height < 0 || height >= int32(len(c.hashes)) {
		return nil, errSHVBlockNotFound
	}
	h := c.hashes[height]
	return &h, nil
}

func (c *vectorSHVChain) BlockHeightByHash(hash *chainhash.Hash) (int32, error) {
	h, ok := c.byHash[*hash]
	if !ok {
		return 0, errSHVBlockNotFound
	}
	return h, nil
}

func (c *vectorSHVChain) HeaderByHeight(height int32) (wire.BlockHeader, error) {
	if height < 0 || height >= int32(len(c.headers)) {
		return wire.BlockHeader{}, errSHVBlockNotFound
	}
	return c.headers[height], nil
}

func (c *vectorSHVChain) Subscribe(blockchain.NotificationCallback) {}

// TestSHVIndexP2PVectors ensures shvIndex.responses produces byte-identical
// shv messages for every canonical CHIP-2026-02 v1.1.0 p2p_messages vector.
func TestSHVIndexP2PVectors(t *testing.T) {
	type vecReq struct {
		Type             uint8  `json:"type"`
		CommitmentHeight uint64 `json:"commitment_height"`
		BlockHeight      uint64 `json:"block_height"`
		BlockHash        string `json:"block_hash"`
	}
	toWire := func(r vecReq) wire.SHVRequest {
		if r.Type&wire.SHVByHash != 0 {
			h, err := chainhash.NewHashFromStr(r.BlockHash)
			if err != nil {
				t.Fatalf("bad block hash %q: %v", r.BlockHash, err)
			}
			req := wire.NewSHVRequestByHash(r.Type&wire.SHVProofToRoot != 0,
				r.CommitmentHeight, h)
			req.Type = r.Type
			return req
		}
		req := wire.NewSHVRequestByHeight(r.Type&wire.SHVProofToRoot != 0,
			r.CommitmentHeight, r.BlockHeight)
		req.Type = r.Type
		return req
	}
	var data struct {
		Version        *int `json:"version"`
		HeaderSegments struct {
			First16 struct {
				HeaderHashes []string `json:"header_hashes"`
				Headers      []string `json:"headers"`
			} `json:"first_16"`
		} `json:"header_segments"`
		P2PMessages struct {
			Vectors map[string]struct {
				GetSHV struct {
					Requests []vecReq `json:"requests"`
					Repeat   *struct {
						Request vecReq `json:"request"`
						Count   int    `json:"count"`
					} `json:"repeat"`
				} `json:"getshv"`
				GetSHVHex string `json:"getshv_hex"`
				SHVHex    string `json:"shv_hex"`
			} `json:"vectors"`
		} `json:"p2p_messages"`
	}
	raw, err := os.ReadFile(filepath.Join("shv", "testdata", "mmr_test_vectors.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &data); err != nil {
		t.Fatal(err)
	}
	if data.Version == nil || *data.Version != 1 {
		t.Fatalf("unexpected vector version: %v", data.Version)
	}
	seg := data.HeaderSegments.First16
	if len(seg.Headers) != 16 || len(seg.HeaderHashes) != 16 {
		t.Fatalf("first_16: got %d headers and %d hashes, want 16",
			len(seg.Headers), len(seg.HeaderHashes))
	}
	if got := len(data.P2PMessages.Vectors); got != 8 {
		t.Fatalf("p2p_messages: got %d vectors, want 8", got)
	}

	chain := &vectorSHVChain{
		headers: make([]wire.BlockHeader, 16),
		hashes:  make([]chainhash.Hash, 16),
		byHash:  make(map[chainhash.Hash]int32, 16),
	}
	for i := range 16 {
		hb, err := hex.DecodeString(seg.Headers[i])
		if err != nil {
			t.Fatalf("header %d hex: %v", i, err)
		}
		if err := chain.headers[i].Deserialize(bytes.NewReader(hb)); err != nil {
			t.Fatalf("header %d deserialize: %v", i, err)
		}
		wantHash, err := chainhash.NewHashFromStr(seg.HeaderHashes[i])
		if err != nil {
			t.Fatalf("hash %d: %v", i, err)
		}
		gotHash := chain.headers[i].BlockHash()
		if gotHash != *wantHash {
			t.Fatalf("header %d hash %v, want %v", i, gotHash, *wantHash)
		}
		chain.hashes[i] = gotHash
		chain.byHash[gotHash] = int32(i)
	}

	quietSHVLog(t)
	idx, err := newSHVIndex(chain)
	if err != nil {
		t.Fatal(err)
	}

	for name, vec := range data.P2PMessages.Vectors {
		wantSHV, err := hex.DecodeString(vec.SHVHex)
		if err != nil {
			t.Fatalf("%s shv_hex: %v", name, err)
		}
		if vec.GetSHVHex != "" {
			rawGet, err := hex.DecodeString(vec.GetSHVHex)
			if err != nil {
				t.Fatalf("%s getshv_hex: %v", name, err)
			}
			var getMsg wire.MsgGetSHV
			if err := getMsg.BchDecode(bytes.NewReader(rawGet),
				wire.ProtocolVersion, wire.BaseEncoding); err != nil {
				t.Fatalf("%s getshv decode: %v", name, err)
			}
			wantReqs := make([]wire.SHVRequest, len(vec.GetSHV.Requests))
			for i, r := range vec.GetSHV.Requests {
				wantReqs[i] = toWire(r)
			}
			if !slices.Equal(getMsg.Requests, wantReqs) {
				t.Fatalf("%s getshv requests mismatch", name)
			}
			resps, ok := idx.responses(getMsg.Requests)
			if !ok {
				t.Fatalf("%s: idx.responses returned !ok", name)
			}
			var out bytes.Buffer
			if err := wire.NewMsgSHV(resps...).BchEncode(&out,
				wire.ProtocolVersion, wire.BaseEncoding); err != nil {
				t.Fatalf("%s shv encode: %v", name, err)
			}
			if !bytes.Equal(out.Bytes(), wantSHV) {
				t.Errorf("%s: shv bytes mismatch:\n got: %x\nwant: %x",
					name, out.Bytes(), wantSHV)
			}
		} else if vec.GetSHV.Repeat != nil {
			rep := vec.GetSHV.Repeat
			expanded := make([]wire.SHVRequest, rep.Count)
			base := toWire(rep.Request)
			for i := range expanded {
				expanded[i] = base
			}
			var getBuf bytes.Buffer
			if err := wire.NewMsgGetSHV(expanded...).BchEncode(&getBuf,
				wire.ProtocolVersion, wire.BaseEncoding); err != nil {
				t.Fatalf("%s repeat encode: %v", name, err)
			}
			var getMsg wire.MsgGetSHV
			if err := getMsg.BchDecode(bytes.NewReader(getBuf.Bytes()),
				wire.ProtocolVersion, wire.BaseEncoding); err != nil {
				t.Fatalf("%s repeat decode: %v", name, err)
			}
			if !getMsg.TooMany() {
				t.Fatalf("%s: expected TooMany()", name)
			}
			var out bytes.Buffer
			if err := wire.NewMsgSHV().BchEncode(&out,
				wire.ProtocolVersion, wire.BaseEncoding); err != nil {
				t.Fatalf("%s empty shv encode: %v", name, err)
			}
			if !bytes.Equal(out.Bytes(), wantSHV) {
				t.Errorf("%s: empty shv bytes mismatch: got %x, want %x",
					name, out.Bytes(), wantSHV)
			}
		} else {
			t.Fatalf("%s: missing both getshv_hex and repeat", name)
		}
	}
}

// reorgSHVChain is a chain of headers that a test can take blocks off, as
// the chain does before it notifies, and whose disconnect count can be made
// to change on every read.  It counts the builds from genesis.
type reorgSHVChain struct {
	mtx       sync.Mutex
	headers   []wire.BlockHeader
	hashes    []chainhash.Hash
	byHash    map[chainhash.Hash]int32
	churn     bool
	count     uint64
	fromStart int
}

// newReorgSHVChain returns a chain of n linked headers.
func newReorgSHVChain(n int) *reorgSHVChain {
	c := &reorgSHVChain{byHash: make(map[chainhash.Hash]int32)}
	var prev chainhash.Hash
	for i := range n {
		header := wire.BlockHeader{PrevBlock: prev, Nonce: uint32(i)}
		prev = header.BlockHash()
		c.headers = append(c.headers, header)
		c.hashes = append(c.hashes, prev)
		c.byHash[prev] = int32(i)
	}
	return c
}

// disconnectTip takes the tip off the chain and returns its block.
func (c *reorgSHVChain) disconnectTip() *bchutil.Block {
	c.mtx.Lock()
	defer c.mtx.Unlock()
	tip := len(c.hashes) - 1
	block := bchutil.NewBlock(&wire.MsgBlock{Header: c.headers[tip]})
	delete(c.byHash, c.hashes[tip])
	c.headers, c.hashes = c.headers[:tip], c.hashes[:tip]
	c.count++
	return block
}

func (c *reorgSHVChain) builds() int {
	c.mtx.Lock()
	defer c.mtx.Unlock()
	return c.fromStart
}

func (c *reorgSHVChain) BestSnapshot() *blockchain.BestState {
	c.mtx.Lock()
	defer c.mtx.Unlock()
	tip := len(c.hashes) - 1
	return &blockchain.BestState{Hash: c.hashes[tip], Height: int32(tip)}
}

func (c *reorgSHVChain) DisconnectCount() uint64 {
	c.mtx.Lock()
	defer c.mtx.Unlock()
	if c.churn {
		c.count++
	}
	return c.count
}

func (c *reorgSHVChain) MainChainHasBlock(hash *chainhash.Hash) bool {
	c.mtx.Lock()
	defer c.mtx.Unlock()
	_, ok := c.byHash[*hash]
	return ok
}

func (c *reorgSHVChain) HeightRange(startHeight, endHeight int32) ([]chainhash.Hash, error) {
	c.mtx.Lock()
	defer c.mtx.Unlock()
	if startHeight == 0 {
		c.fromStart++
	}
	if startHeight >= int32(len(c.hashes)) {
		return nil, nil
	}
	endHeight = min(endHeight, int32(len(c.hashes)))
	return slices.Clone(c.hashes[startHeight:endHeight]), nil
}

func (c *reorgSHVChain) BlockHashByHeight(height int32) (*chainhash.Hash, error) {
	c.mtx.Lock()
	defer c.mtx.Unlock()
	if height < 0 || height >= int32(len(c.hashes)) {
		return nil, errSHVBlockNotFound
	}
	h := c.hashes[height]
	return &h, nil
}

func (c *reorgSHVChain) BlockHeightByHash(hash *chainhash.Hash) (int32, error) {
	c.mtx.Lock()
	defer c.mtx.Unlock()
	h, ok := c.byHash[*hash]
	if !ok {
		return 0, errSHVBlockNotFound
	}
	return h, nil
}

func (c *reorgSHVChain) HeaderByHeight(height int32) (wire.BlockHeader, error) {
	c.mtx.Lock()
	defer c.mtx.Unlock()
	if height < 0 || height >= int32(len(c.headers)) {
		return wire.BlockHeader{}, errSHVBlockNotFound
	}
	return c.headers[height], nil
}

func (c *reorgSHVChain) Subscribe(blockchain.NotificationCallback) {}

// TestSHVIndexWaitsForDisconnect ensures a request that comes after the chain
// disconnected the index's tip, and before the chain notified the index of
// it, waits for the notification rather than building the index again from
// genesis, which held the index's lock, and with it the chain, while it read
// every block hash.
func TestSHVIndexWaitsForDisconnect(t *testing.T) {
	quietSHVLog(t)
	chain := newReorgSHVChain(20)
	x, err := newSHVIndex(chain)
	if err != nil {
		t.Fatal(err)
	}
	builds := chain.builds()

	block := chain.disconnectTip()
	req := wire.NewSHVRequestByHeight(true, 18, 5)
	done := make(chan bool, 1)
	go func() {
		_, ok := x.responses([]wire.SHVRequest{req})
		done <- ok
	}()
	time.Sleep(20 * time.Millisecond)
	x.handleBlockchainNotification(&blockchain.Notification{
		Type: blockchain.NTBlockDisconnected, Data: block})

	select {
	case ok := <-done:
		if !ok {
			t.Fatal("request was not answered")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("request was not answered in time")
	}
	if got := chain.builds(); got != builds {
		t.Fatalf("index was built from genesis %d times, want 0",
			got-builds)
	}
}

// TestSHVIndexRetriesBounded ensures a request gives up once the chain has
// kept changing for shvMaxAttempts attempts, where it retried forever.
func TestSHVIndexRetriesBounded(t *testing.T) {
	quietSHVLog(t)
	chain := newReorgSHVChain(20)
	x, err := newSHVIndex(chain)
	if err != nil {
		t.Fatal(err)
	}
	x.mtx.Lock()
	x.inStep = false
	x.mtx.Unlock()
	chain.mtx.Lock()
	chain.churn = true
	chain.mtx.Unlock()

	req := wire.NewSHVRequestByHeight(true, 18, 5)
	done := make(chan bool, 1)
	go func() {
		_, ok := x.responses([]wire.SHVRequest{req})
		done <- ok
	}()
	select {
	case ok := <-done:
		if ok {
			t.Fatal("request answered while the chain kept changing")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("request kept retrying")
	}
}

// TestSHVIndexGrowHeadroom ensures the index makes room past the tip when it
// builds, so the next block appends without copying the MMR, which it did for
// the first block after every build.
func TestSHVIndexGrowHeadroom(t *testing.T) {
	quietSHVLog(t)
	// 2051 blocks have 2048 internal nodes, which fill whole pages, and
	// the next block merges twice.
	chain := newReorgSHVChain(2051)
	x, err := newSHVIndex(chain)
	if err != nil {
		t.Fatal(err)
	}
	leaf := chainhash.Hash{1}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	x.mmr.Append(&leaf, &x.tip)
	runtime.ReadMemStats(&after)
	if allocs := after.Mallocs - before.Mallocs; allocs != 0 {
		t.Fatalf("appending after a build made %d allocations, want 0",
			allocs)
	}
}
