// Copyright (c) 2026 The bchd developers
// Use of this source code is governed by an ISC
// license that can be found in the LICENSE file.

package netsync

import (
	"math/big"
	"testing"

	"github.com/gcash/bchd/blockchain"
	"github.com/gcash/bchd/chaincfg/chainhash"
	"github.com/gcash/bchd/wire"
)

// relayRecorder is a PeerNotifier that records the blocks it relays.
type relayRecorder struct {
	nopNotifier
	relayed map[chainhash.Hash]bool
}

func (r relayRecorder) RelayInventory(iv *wire.InvVect, _ interface{}) {
	if iv.Type == wire.InvTypeBlock {
		r.relayed[iv.Hash] = true
	}
}

// TestParkedChainPeer ensures the blocks of a parked chain are not relayed, as
// in Bitcoin Cash Node, and that a sync peer that may only be on that chain
// neither keeps the node from being current nor is preferred to a peer ahead
// of it.  The node doesn't follow that chain, so it would otherwise stop
// following its own chain and refuse getblocktemplate during a split.
func TestParkedChainPeer(t *testing.T) {
	h := newRequestTestHarness(t)
	relayed := make(map[chainhash.Hash]bool)
	h.sm.peerNotifier = relayRecorder{relayed: relayed}

	// The main chain up to block 5, and a chain of blocks 3 to 6 forking
	// at block 2, which is parked as it has one block too few.
	main := h.chainOn(h.tip, 2, 4, 0)
	side := h.chainOn(main[0].MsgBlock(), 3, 4, 1)
	for _, block := range append(main, side...) {
		_, _, err := h.sm.chain.ProcessBlock(block, blockchain.BFNone)
		if err != nil {
			t.Fatal(err)
		}
	}
	if h.sm.chain.BestSnapshot().Hash != *main[3].Hash() {
		t.Fatal("the parked chain was connected")
	}
	for _, block := range main {
		if !relayed[*block.Hash()] {
			t.Fatalf("main chain block %v not relayed", block.Hash())
		}
	}
	for _, block := range side {
		if relayed[*block.Hash()] {
			t.Fatalf("parked block %v relayed", block.Hash())
		}
	}
	if height := h.sm.chain.BestParkedHeight(); height != 6 {
		t.Fatalf("best parked height %d, want 6", height)
	}

	parked, ahead := h.peer(1), h.peer(2)
	parked.UpdateLastBlockHeight(6)
	ahead.UpdateLastBlockHeight(7)
	h.sm.peerStates[parked].syncCandidate = true
	h.sm.peerStates[ahead].syncCandidate = true
	h.sm.syncPeer.Store(parked)
	if !h.sm.current() {
		t.Fatal("not current with a sync peer as high as the parked chain")
	}
	h.sm.syncPeer.Store(ahead)
	if h.sm.current() {
		t.Fatal("current with a sync peer above the parked chain")
	}

	for range 20 {
		h.sm.syncPeer.Store(nil)
		h.sm.startSync()
		if h.sm.syncPeer.Load() != ahead {
			t.Fatal("sync did not start from the peer above the " +
				"parked chain")
		}
	}
}

// TestSyncPeerOnParkedChainKept ensures the check of the sync peer counts a
// peer no higher than a parked chain with more work as being at the tip.  Such
// a sync peer has no block to send that the node lacks, so it is kept though it
// sent none for a while, and a sync peer at the tip is not behind the others
// when they may only be on the parked chain.
func TestSyncPeerOnParkedChainKept(t *testing.T) {
	tests := []struct {
		name     string
		syncPeer int32
		others   int32
		keep     bool
	}{
		{"sync peer on the parked chain", 6, 5, true},
		{"sync peer above the parked chain", 7, 5, false},
		{"others on the parked chain", 5, 6, true},
		{"all on the parked chain", 6, 6, true},
		{"others above the parked chain", 5, 7, false},
		{"sync peer on the parked chain, others above", 6, 7, false},
		{"sync peer behind, others on the parked chain", 4, 6, true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			// The tip is block 5, and the parked chain ends with
			// block 6.
			h := newRequestTestHarness(t)
			main := h.chainOn(h.tip, 2, 4, 0)
			side := h.chainOn(main[0].MsgBlock(), 3, 4, 1)
			for _, block := range append(main, side...) {
				_, _, err := h.sm.chain.ProcessBlock(block,
					blockchain.BFNone)
				if err != nil {
					t.Fatal(err)
				}
			}
			best := h.sm.chain.BestSnapshot().Height
			parked := h.sm.chain.BestParkedHeight()
			if best != 5 || parked != 6 {
				t.Fatalf("tip at height %d and parked chain at %d, "+
					"want 5 and 6", best, parked)
			}

			peer := syncCandidate(t, h.sm, h.params, test.syncPeer)
			for range 2 * minSyncPeerMedianHeights {
				syncCandidate(t, h.sm, h.params, test.others)
			}
			setStalledSyncPeer(h.sm, peer)
			h.sm.handleCheckSyncPeer()
			kept := h.sm.syncPeer.Load() == peer && !isDisconnected(peer)
			if kept != test.keep {
				t.Fatalf("sync peer kept: %v, want %v", kept, test.keep)
			}
		})
	}
}

// TestSyncPeerBehindTipKept ensures a sync peer the node knows no recent block
// of is kept while the chain is current, as a peer doesn't announce a block it
// got from this node or another, and is replaced when other peers are ahead
// or the chain isn't current.
func TestSyncPeerBehindTipKept(t *testing.T) {
	tests := []struct {
		name    string
		current bool
		others  int
		height  int32 // of the others
		keep    bool
	}{
		{"alone", true, 0, 0, true},
		{"others at the tip", true, 2 * minSyncPeerMedianHeights, 5, true},
		{"others ahead", true, 2 * minSyncPeerMedianHeights, 6, false},
		{"alone, not current", false, 0, 0, false},
		{"others at the tip, not current", false,
			2 * minSyncPeerMedianHeights, 5, false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			h := newRequestTestHarness(t)
			for _, block := range h.chainOn(h.tip, 2, 4, 0) {
				_, _, err := h.sm.chain.ProcessBlock(block,
					blockchain.BFNone)
				if err != nil {
					t.Fatal(err)
				}
			}
			if !test.current {
				h.params.MinimumChainWork = new(big.Int).Lsh(
					big.NewInt(1), 128)
			}
			peer := syncCandidate(t, h.sm, h.params, 4)
			for range test.others {
				syncCandidate(t, h.sm, h.params, test.height)
			}
			setStalledSyncPeer(h.sm, peer)
			if current := h.sm.current(); current != test.current {
				t.Fatalf("current: %v, want %v", current, test.current)
			}
			h.sm.handleCheckSyncPeer()
			kept := h.sm.syncPeer.Load() == peer && !isDisconnected(peer)
			if kept != test.keep {
				t.Fatalf("sync peer kept: %v, want %v", kept, test.keep)
			}
		})
	}
}
