// Copyright (c) 2026 The BCHD developers
// Use of this source code is governed by an ISC
// license that can be found in the LICENSE file.

package blockchain

import (
	"slices"
	"testing"

	"github.com/gcash/bchutil"
)

// TestNextBlockRulesChanged ensures the chain tells its subscribers that the
// rules for the next block changed when it connects the block that activates
// 1-minute blocks, and once after all the blocks of a reorganization, whose
// tip its snapshot then has, and not for any other block.
func TestNextBlockRulesChanged(t *testing.T) {
	// Block 20 activates 1-minute blocks.
	p := newParkingTest(t, parkingActivation, 19, func(c *Config) {
		c.NoParkDeepReorg = true
	})
	var events []NotificationType
	var tip *BestState
	p.chain.Subscribe(func(n *Notification) {
		switch n.Type {
		case NTBlockConnected, NTBlockDisconnected:
			events = append(events, n.Type)
		case NTNextBlockRulesChanged:
			events = append(events, n.Type)
			tip = p.chain.BestSnapshot()
		}
	})
	expect := func(what string, block *bchutil.Block, want ...NotificationType) {
		t.Helper()
		if !slices.Equal(events, want) {
			t.Fatalf("%s: notifications %v, want %v", what, events, want)
		}
		if block != nil && (tip == nil || tip.Hash != *block.Hash()) {
			t.Fatalf("%s: rules changed at %v, want %v", what, tip,
				block.Hash())
		}
		events, tip = nil, nil
	}

	fork := p.main[19]
	seam := p.mine(fork, 1)
	if !p.node(seam[0]).changesInterval() {
		t.Fatal("block 20 is not the activation block")
	}
	expect("activation block", seam[0], NTBlockConnected,
		NTNextBlockRulesChanged)
	old := p.mine(seam[0], 1)
	expect("1-minute block", nil, NTBlockConnected)

	// A chain with one block more replaces both blocks.
	side := p.mine(fork, 3)
	p.requireTip(side[2], "after the reorganization")
	expect("reorganization", side[2],
		NTBlockDisconnected, NTBlockDisconnected,
		NTBlockConnected, NTBlockConnected, NTBlockConnected,
		NTNextBlockRulesChanged)

	// Without any block to connect instead.
	if err := p.chain.InvalidateBlock(old[0].Hash()); err != nil {
		t.Fatal(err)
	}
	expect("invalidated side chain block", nil)
	if err := p.chain.InvalidateBlock(side[2].Hash()); err != nil {
		t.Fatal(err)
	}
	expect("invalidated tip", side[1], NTBlockDisconnected,
		NTNextBlockRulesChanged)
}
