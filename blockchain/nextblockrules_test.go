// Copyright (c) 2026 The BCHD developers
// Use of this source code is governed by an ISC
// license that can be found in the LICENSE file.

package blockchain

import (
	"slices"
	"testing"

	"github.com/gcash/bchd/chaincfg"
	"github.com/gcash/bchd/txscript"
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

// TestNextBlockScriptFlagsChanged ensures the chain also tells its subscribers
// when a block it connects changes the script flags of the next block, by its
// height or its median time past, on the main chain and in a reorganization.
func TestNextBlockScriptFlagsChanged(t *testing.T) {
	// The CashTokens rules apply after block 10, and those of May 2026 after
	// block 20.
	p := newParkingTest(t, upgrade2027Never, 8, func(c *Config) {
		c.NoParkDeepReorg = true
		c.ChainParams.Upgrade9ForkHeight = 10
		c.ChainParams.Upgrade12ActivationTime = parkingActivation
	})
	var changed []int32
	p.chain.Subscribe(func(n *Notification) {
		if n.Type == NTNextBlockRulesChanged {
			changed = append(changed, p.chain.BestSnapshot().Height)
		}
	})
	p.main = append(p.main, p.mine(p.main[8], 14)...)
	if want := []int32{10, 20}; !slices.Equal(changed, want) {
		t.Fatalf("the rules changed at %v, want %v", changed, want)
	}

	// A reorganization that only connects blocks, from below the block that
	// changes the flags, tells once at its end.
	if err := p.chain.InvalidateBlock(p.main[19].Hash()); err != nil {
		t.Fatal(err)
	}
	changed = nil
	if err := p.chain.ReconsiderBlock(p.main[19].Hash()); err != nil {
		t.Fatal(err)
	}
	p.requireTip(p.main[22], "reconsidered")
	if want := []int32{22}; !slices.Equal(changed, want) {
		t.Fatalf("the rules changed at %v, want %v", changed, want)
	}
}

// TestNextBlockScriptFlagsUpgrades ensures the script flags that tell when the
// rules for the next block change have, past every upgrade, those the memory
// pool then checks transactions with, so that no upgrade is left out.
func TestNextBlockScriptFlagsUpgrades(t *testing.T) {
	// Flags that are policy, and those of the soft forks before the
	// upgrades, which no new block changes any more.
	const others = txscript.ScriptStrictMultiSig |
		txscript.ScriptDiscourageUpgradableNops |
		txscript.ScriptVerifyInputSigChecks |
		txscript.ScriptAllowMay2025StandardOnly |
		txscript.ScriptBip16 |
		txscript.ScriptVerifyDERSignatures |
		txscript.ScriptVerifyCheckLockTimeVerify |
		txscript.ScriptVerifyCheckSequenceVerify
	params := chaincfg.MainNetParams
	chain := newFakeChain(&params)
	node := &blockNode{height: 1 << 30, timestamp: 1 << 62}
	got := chain.nextBlockScriptFlags(node)
	if want := txscript.RelayVerifyFlags &^ others; got&want != want {
		t.Fatalf("the flags %#x of the next block lack %#x", got, want&^got)
	}
}
