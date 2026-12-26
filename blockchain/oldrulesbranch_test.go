// Copyright (c) 2026 The bchd developers
// Use of this source code is governed by an ISC
// license that can be found in the LICENSE file.

package blockchain

import (
	"bytes"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gcash/bchd/database"
	"github.com/gcash/bchd/txscript"
	"github.com/gcash/bchd/wire"
	"github.com/gcash/bchutil"
)

// oldRulesTest is a chain whose database a release without the upgrade to
// 1-minute blocks used.  Parking is off, so that the chain with the most work
// is the best one.  Block h of the main chain is at genesis+600*h up to block
// 21, which is the activation block once the upgrade is known.
type oldRulesTest struct {
	*parkingTest

	genesis int64

	// value is what the coinbases pay.
	value int64
}

// newOldRulesTest returns the test with a main chain of 20 blocks.  With
// fixedBits every block has the same difficulty bits, which either rules
// accept, as minimum difficulty blocks, and the coinbases pay too much for a
// 1-minute block.  Otherwise only the bits tell the rules apart.
func newOldRulesTest(t *testing.T, fixedBits bool) *oldRulesTest {
	t.Helper()
	params := ablaSeamParams(false)
	params.NoDifficultyAdjustment = fixedBits
	params.AsertDifficultyAnchorHeight = 0
	params.AsertDifficultyAnchorBits = 0x1f07ffff
	params.AsertDifficultyHalflife = 3600
	params.Upgrade2027ActivationTime = upgrade2027Never
	genesis := params.GenesisBlock.Header.Timestamp.Unix()
	params.AsertDifficultyAnchorParentTimestamp = genesis - 600

	o := &oldRulesTest{
		parkingTest: &parkingTest{t: t, params: *params,
			dir: filepath.Join(t.TempDir(), "db")},
		genesis: genesis,
		value:   bchutil.SatoshiPerBitcoin,
	}
	if fixedBits {
		o.value *= 50
	}
	o.open(oldRulesConfig)
	t.Cleanup(func() { o.db.Close() })
	o.main = []*bchutil.Block{bchutil.NewBlock(o.params.GenesisBlock)}
	o.main = append(o.main, o.extend(o.main[0], 20, 600)...)
	return o
}

func oldRulesConfig(c *Config) {
	c.NoParkDeepReorg = true
	c.ExcessiveBlockSize = 1000000
}

// extend processes n blocks on prev, spacing seconds apart, with the bits the
// rules in effect ask for, and returns them.
func (o *oldRulesTest) extend(prev *bchutil.Block, n int, spacing int64) []*bchutil.Block {
	o.t.Helper()
	at := prev.MsgBlock().Header.Timestamp.Unix() + spacing
	return o.extendAt(prev, n, at, spacing)
}

// extendAt is extend with the first block at the passed time.
func (o *oldRulesTest) extendAt(prev *bchutil.Block, n int, at, spacing int64) []*bchutil.Block {
	o.t.Helper()
	o.salt++
	solver := &ruleTestMiner{t: o.t}
	var blocks []*bchutil.Block
	for ; n > 0; n-- {
		node := o.node(prev)
		bits, err := o.chain.calcNextRequiredDifficulty(node,
			time.Unix(at, 0), DifficultyAsert)
		if err != nil {
			o.t.Fatal(err)
		}
		cbScript, err := txscript.NewScriptBuilder().AddInt64(
			int64(node.height + 1)).AddInt64(1000 + o.salt).Script()
		if err != nil {
			o.t.Fatal(err)
		}
		cb := ruleTestSpend(wire.OutPoint{Index: wire.MaxPrevOutIndex},
			o.value, 0)
		cb.TxIn[0].SignatureScript = cbScript
		block := solver.solve(&wire.MsgBlock{
			Header: wire.BlockHeader{
				Version:   4,
				PrevBlock: *prev.Hash(),
				Timestamp: time.Unix(at, 0),
				Bits:      bits,
			},
			Transactions: []*wire.MsgTx{cb},
		}, node.height+1)
		if _, _, err := o.chain.ProcessBlock(block, BFNone); err != nil {
			o.t.Fatalf("block %d: %v", node.height+1, err)
		}
		blocks = append(blocks, block)
		prev = block
		at += spacing
	}
	return blocks
}

// upgrade opens the chain with the upgrade.  tip is the block that the upgrade
// stored as the tip before the old release used the database, or nil when the
// database never had the upgrade.  oldConfig is whether the old release stored
// its ABLA configuration, which only recent ones do.
func (o *oldRulesTest) upgrade(tip *bchutil.Block, oldConfig bool) {
	o.t.Helper()
	o.params.Upgrade2027ActivationTime = uint64(o.genesis + 600*16)
	o.updateMetadata(func(meta database.Bucket) error {
		config := bytes.Clone(meta.Get(ablaConfigKeyName))
		config = config[:len(config)-8]
		activation := byteOrder.AppendUint64(nil,
			o.params.Upgrade2027ActivationTime)
		if !oldConfig {
			config = append(config, activation...)
		}
		if err := meta.Put(ablaConfigKeyName, config); err != nil {
			return err
		}
		if tip == nil {
			err := meta.Delete(upgrade2027TipKeyName)
			if err != nil {
				return err
			}
			return meta.Delete(upgrade2027TimeKeyName)
		}
		err := meta.Put(upgrade2027TipKeyName, tip.Hash()[:])
		if err != nil {
			return err
		}
		return meta.Put(upgrade2027TimeKeyName, activation)
	})
	o.reopen(oldRulesConfig)
}

// requireValid fails the test unless the blocks are marked valid or not.
func (o *oldRulesTest) requireValid(what string, want bool, blocks ...*bchutil.Block) {
	o.t.Helper()
	for _, block := range blocks {
		status := o.chain.index.NodeStatus(o.node(block))
		if status.KnownValid() != want || status.KnownInvalid() {
			o.t.Fatalf("%s: block %v at height %d has status %08b, "+
				"want valid %v", what, block.Hash(),
				o.node(block).height, status, want)
		}
	}
}

// requireRefused fails the test unless the first block failed validation and
// the others are built on it.
func (o *oldRulesTest) requireRefused(what string, blocks []*bchutil.Block) {
	o.t.Helper()
	for i, block := range blocks {
		want := statusValidateFailed
		if i > 0 {
			want = statusInvalidAncestor
		}
		status := o.chain.index.NodeStatus(o.node(block))
		if status&want == 0 || status.KnownValid() {
			o.t.Fatalf("%s: block %d of the branch has status %08b",
				what, i, status)
		}
	}
}

// oldRulesDatabases are the ways a release without the upgrade can leave the
// database, see upgrade.
var oldRulesDatabases = []struct {
	name                 string
	hadUpgrade, oldStore bool
}{
	{"first upgrade", false, true},
	{"downgrade", true, true},
	{"downgrade to a release without the configuration", true, false},
}

// TestOldRulesSideBranches ensures no branch past the activation block that a
// release without the upgrade to 1-minute blocks stored is connected without
// the checks of the upgrade, whether that release connected it or not, once
// the main chain is taken off its own blocks past the activation block.
func TestOldRulesSideBranches(t *testing.T) {
	for _, fixedBits := range []bool{false, true} {
		for _, test := range oldRulesDatabases {
			name := test.name
			if fixedBits {
				name += ", fixed bits"
			}
			t.Run(name, func(t *testing.T) {
				o := newOldRulesTest(t, fixedBits)
				seam := o.extend(o.main[20], 1, 600)[0]

				// The first branch was connected, the second one is
				// the main chain, and the third one never was.
				connected := o.extend(seam, 2, 600)
				main := o.extend(seam, 3, 600)
				stored := o.extend(seam, 2, 600)
				o.requireTip(last(main), "old release")
				o.requireValid("old release", true, connected...)

				var tip *bchutil.Block
				if test.hadUpgrade {
					tip = o.main[20]
				}
				o.upgrade(tip, test.oldStore)
				o.requireTip(last(main), "upgraded")
				o.requireValid("off the main chain", false, connected...)
				o.requireValid("off the main chain", false, stored...)
				o.requireValid("main chain", true, main...)
				for _, chainTip := range o.chain.ChainTips() {
					if chainTip.Status == ChainTipValidFork {
						t.Fatalf("block %v is a valid fork",
							chainTip.Hash)
					}
				}

				err := o.chain.InvalidateBlock(main[0].Hash())
				if err != nil {
					t.Fatal(err)
				}
				o.requireTip(seam, "old chain invalidated")
				o.requireRefused("connected branch", connected)
				o.requireRefused("stored branch", stored)

				// The node follows the upgraded chain, and its blocks
				// off the main chain stay valid on the next start.
				o.value = bchutil.SatoshiPerBitcoin
				upgraded := o.extend(seam, 2, 60)
				other := o.extend(upgraded[0], 2, 60)
				o.requireTip(last(other), "upgraded chain")
				o.reopen(oldRulesConfig)
				o.requireValid("upgraded branch", true, upgraded...)
			})
		}
	}
}

// TestOldRulesSideBranchOnly ensures the side branches past the activation
// block are checked, too, when the main chain has no block past it.
func TestOldRulesSideBranchOnly(t *testing.T) {
	type oldDatabase struct {
		name                           string
		hadUpgrade, oldStore, sameMain bool
	}
	var tests []oldDatabase
	for _, test := range oldRulesDatabases {
		tests = append(tests, oldDatabase{test.name, test.hadUpgrade,
			test.oldStore, false})
	}
	// Only the configuration tells that the old release used the database.
	tests = append(tests, oldDatabase{"downgrade with the same tip", true, true,
		true})
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			o := newOldRulesTest(t, false)
			branch := o.extend(o.main[20], 3, 600)

			// The times of the main chain are just late enough, so it
			// doesn't reach the activation time, and has more work.
			main := o.extendAt(o.main[20], 4, o.genesis+600*15+1, 1)
			o.requireTip(last(main), "old release")
			o.requireValid("old release", true, branch...)

			var tip *bchutil.Block
			if test.hadUpgrade {
				tip = o.main[20]
			}
			if test.sameMain {
				tip = last(main)
			}
			logs := captureInfoLog(t)
			o.upgrade(tip, test.oldStore)
			if strings.Contains(logs.String(), "without the upgrade") {
				t.Fatalf("warned of the main chain: %s", logs)
			}

			// The upgrade doesn't apply to the activation block.
			o.requireValid("activation block", true, branch[0])
			o.requireValid("blocks after it", false, branch[1:]...)

			err := o.chain.InvalidateBlock(main[0].Hash())
			if err != nil {
				t.Fatal(err)
			}
			o.requireTip(branch[0], "main chain invalidated")
			o.requireRefused("side branch", branch[1:])
		})
	}
}

// TestOldRulesSideBranchLater ensures the side branches past the activation
// block are checked while the main chain has blocks that a release without the
// upgrade connected, also when an earlier start stored the first of those but
// left the side branches marked as valid.
func TestOldRulesSideBranchLater(t *testing.T) {
	o := newOldRulesTest(t, false)
	seam := o.extend(o.main[20], 1, 600)[0]
	branch := o.extend(seam, 2, 600)
	main := o.extend(seam, 3, 600)
	o.upgrade(nil, true)
	o.requireTip(last(main), "upgraded")

	for _, block := range branch {
		o.chain.index.SetStatusFlags(o.node(block), statusValid)
	}
	if err := o.chain.index.flushToDB(); err != nil {
		t.Fatal(err)
	}
	o.reopen(oldRulesConfig)
	o.requireTip(last(main), "reopened")
	o.requireValid("off the main chain", false, branch...)
	o.requireValid("main chain", true, main...)
}

// TestOldRulesMainChainLeft ensures the main chain blocks that a release
// without the upgrade connected are checked before they are connected again
// once the main chain left them, and are not warned of any more.
func TestOldRulesMainChainLeft(t *testing.T) {
	o := newOldRulesTest(t, false)
	seam := o.extend(o.main[20], 1, 600)[0]
	main := o.extend(seam, 2, 600)
	o.upgrade(nil, true)
	o.requireTip(last(main), "upgraded")

	// Parking the block takes it off the main chain, which then has no work
	// past the fork, so its chain would be connected again at once.
	if err := o.chain.ParkBlock(main[0].Hash()); err != nil {
		t.Fatal(err)
	}
	o.requireTip(seam, "first old block parked")
	o.requireRefused("old main chain", main)

	o.updateMetadata(func(meta database.Bucket) error {
		if meta.Get(unvalidatedBlockKeyName) != nil {
			t.Error("the first old block is still stored")
		}
		return nil
	})

	logs := captureInfoLog(t)
	o.reopen(oldRulesConfig)
	o.requireTip(seam, "reopened")
	if strings.Contains(logs.String(), "without the upgrade") {
		t.Fatalf("warned of blocks off the main chain: %s", logs)
	}
}

// TestValidSideBranchKept ensures the blocks off the main chain keep their
// valid status on a start after one with the upgrade.
func TestValidSideBranchKept(t *testing.T) {
	p := newParkingTest(t, parkingActivation, 21, func(c *Config) {
		c.NoParkDeepReorg = true
	})
	side := p.mine(p.main[21], 1)
	p.mine(p.main[21], 2)
	p.reopen(nil)
	node := p.node(side[0])
	if p.chain.bestChain.Contains(node) ||
		!p.chain.index.NodeStatus(node).KnownValid() {

		t.Fatal("a block off the main chain lost its valid status")
	}
}

// TestFailedFinalizeOldRules ensures a finalization that fails half way leaves
// the blocks it took off the main chain without a valid status when a release
// without the upgrade connected them.
func TestFailedFinalizeOldRules(t *testing.T) {
	o := newOldRulesTest(t, false)
	seam := o.extend(o.main[20], 1, 600)[0]
	main := o.extend(seam, 2, 600)
	o.upgrade(nil, true)
	side := o.extend(seam, 1, 60)[0]

	// The last block is taken off the main chain, but not the one below it,
	// whose parent can't be read.
	pruneBlockData(t, o.db, seam.Hash())
	if err := o.chain.FinalizeBlock(side.Hash()); err == nil {
		t.Fatal("finalizing on a block whose data is gone succeeded")
	}
	o.requireTip(main[0], "failed half way")
	o.requireValid("off the main chain", false, main[1])
	o.requireValid("main chain", true, main[0])
}

// TestFailedInvalidateOldRules ensures an invalidateblock that fails after it
// took the block off the main chain leaves it without a valid status when a
// release without the upgrade connected it.
func TestFailedInvalidateOldRules(t *testing.T) {
	o := newOldRulesTest(t, false)
	seam := o.extend(o.main[20], 1, 600)[0]
	main := o.extend(seam, 2, 600)
	o.upgrade(nil, true)
	o.requireValid("main chain", true, main...)

	// The UTXO cache is over its limit once the block is disconnected, and
	// its flush fails.
	o.chain.Subscribe(func(n *Notification) {
		if n.Type == NTBlockDisconnected {
			o.chain.utxoCache.maxTotalMemoryUsage = 0
			o.chain.utxoCache.db = &failingCommitDB{DB: o.db}
		}
	})
	err := o.chain.InvalidateBlock(main[1].Hash())
	if !errors.Is(err, errTestCommit) {
		t.Fatalf("got %v, want the injected failure", err)
	}
	o.requireTip(main[0], "failed after the disconnect")
	o.requireValid("off the main chain", false, main[1])
	o.requireValid("main chain", true, main[0])
}
