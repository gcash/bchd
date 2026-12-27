// Copyright (c) 2026 The bchd developers
// Use of this source code is governed by an ISC
// license that can be found in the LICENSE file.

package mining

import (
	"errors"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/gcash/bchd/blockchain"
	"github.com/gcash/bchd/chaincfg"
	"github.com/gcash/bchd/chaincfg/chainhash"
	"github.com/gcash/bchd/txscript"
	"github.com/gcash/bchd/wire"
	"github.com/gcash/bchutil"
)

// TestTemplateSkipsTxNotFinalAtMTP ensures a transaction whose lock time is
// past the median time of the tip is left out instead of failing the whole
// template, since consensus checks lock times against that median time.
func TestTemplateSkipsTxNotFinalAtMTP(t *testing.T) {
	h := newTemplateHarness(t, templateParams(), 32000000, bigPolicy)
	h.mineN(110)

	mtp := h.chain.BestSnapshot().MedianTime
	tx := spend(h.cbTxs[0], 1000)
	tx.TxIn[0].Sequence = 0 // enable the lock time
	tx.LockTime = uint32(mtp.Unix() + 600)
	h.src.add(tx, 1000)

	tmpl, err := h.gen.NewBlockTemplate(nil)
	if err != nil {
		t.Fatalf("NewBlockTemplate: %v", err)
	}
	if len(tmpl.Block.Transactions) != 1 {
		t.Fatal("non-final tx was included")
	}
}

// TestTemplateSkipsSequenceLockedTx ensures a transaction whose BIP68
// relative lock is not yet met is left out instead of failing the whole
// template.
func TestTemplateSkipsSequenceLockedTx(t *testing.T) {
	h := newTemplateHarness(t, templateParams(), 32000000, bigPolicy)
	h.mineN(110)

	tx := spend(h.cbTxs[4], 1000) // input confirmed at height 5
	tx.TxIn[0].Sequence = 1000    // relative lock of 1000 blocks
	h.src.add(tx, 1000)

	// A tx whose relative lock is met is still included.
	ok := spend(h.cbTxs[5], 1000)
	ok.TxIn[0].Sequence = 10
	h.src.add(ok, 1000)

	tmpl, err := h.gen.NewBlockTemplate(nil)
	if err != nil {
		t.Fatalf("NewBlockTemplate: %v", err)
	}
	if len(tmpl.Block.Transactions) != 2 {
		t.Fatalf("template has %d txs, want the coinbase and the "+
			"unlocked tx", len(tmpl.Block.Transactions))
	}
}

// TestTemplateBlockSizeAccounting ensures the starting block size is the
// header overhead plus the coinbase, so a small transaction fits in a small
// block.
func TestTemplateBlockSizeAccounting(t *testing.T) {
	h := newTemplateHarness(t, templateParams(), 32000000, bigPolicy)
	h.mineN(105)

	h.gen.policy = &Policy{BlockMaxSize: 5000}
	h.src.add(spend(h.cbTxs[0], 1000), 1000)

	tmpl, err := h.gen.NewBlockTemplate(nil)
	if err != nil {
		t.Fatalf("NewBlockTemplate: %v", err)
	}
	if n := len(tmpl.Block.Transactions); n != 2 {
		t.Fatalf("a small tx did not fit in a 5000 byte block (%d txs, "+
			"block size %d)", n, tmpl.Block.SerializeSize())
	}
}

// TestTemplateReservesCoinbaseRoom ensures at least 1000 bytes are kept for
// the header and coinbase, so a miner extending the coinbase stays within
// the configured size.
func TestTemplateReservesCoinbaseRoom(t *testing.T) {
	h := newTemplateHarness(t, templateParams(), 32000000, bigPolicy)
	h.mineN(105)

	tx := spend(h.cbTxs[0], 1000)
	h.src.add(tx, 1000)
	for _, test := range []struct {
		maxSize uint32
		want    int
	}{
		{1000 + uint32(tx.SerializeSize()), 1},
		{1001 + uint32(tx.SerializeSize()), 2},
	} {
		h.gen.policy = &Policy{BlockMaxSize: test.maxSize}
		tmpl, err := h.gen.NewBlockTemplate(nil)
		if err != nil {
			t.Fatalf("NewBlockTemplate: %v", err)
		}
		if n := len(tmpl.Block.Transactions); n != test.want {
			t.Errorf("BlockMaxSize %d: template has %d txs, want %d",
				test.maxSize, n, test.want)
		}
	}
}

// ablaParams returns templateParams with the ABLA algorithm running from the
// first block above a 1 MB floor.
func ablaParams() chaincfg.Params {
	p := templateParams()
	p.ABLAForkHeight = 0
	p.ABLAConfig.FixedSize = false
	p.ABLAConfig.N0 = 0
	p.ABLAConfig.Epsilon0 = 500000
	p.ABLAConfig.Beta0 = 500000
	return p
}

// TestTemplateLimitsFollowABLA ensures the template's size and sigchecks
// limits are the ABLA limit for the next block, not the static floor.
func TestTemplateLimitsFollowABLA(t *testing.T) {
	const floor = 1000000
	h := newTemplateHarness(t, ablaParams(), floor, bigPolicy)
	h.mineN(105)

	// One large block grows the ABLA limit above the floor.
	big := spend(h.cbTxs[0], 1000)
	big.TxOut[1].PkScript = append([]byte{txscript.OP_RETURN},
		make([]byte, 600000)...)
	h.src.add(big, 1000)
	h.mine()

	limit := h.chain.MaxBlockSize(true, true)
	if limit <= floor {
		t.Fatalf("ABLA limit %d did not grow", limit)
	}
	tmpl, err := h.gen.NewBlockTemplate(nil)
	if err != nil {
		t.Fatalf("NewBlockTemplate: %v", err)
	}
	if tmpl.MaxBlockSize != limit {
		t.Errorf("template MaxBlockSize %d, want the ABLA limit %d",
			tmpl.MaxBlockSize, limit)
	}
	want := limit / blockchain.BlockMaxBytesMaxSigChecksRatio
	if uint64(tmpl.MaxSigChecks) != want {
		t.Errorf("template MaxSigChecks %d, want %d", tmpl.MaxSigChecks,
			want)
	}
}

// TestTemplateSelectionCappedByLimit ensures transactions are selected up to
// the block size limit less 1000 bytes when the configured block max size is
// larger or zero, so the template stays valid.
func TestTemplateSelectionCappedByLimit(t *testing.T) {
	for _, pol := range []Policy{bigPolicy, {}} {
		const floor = 1000000
		h := newTemplateHarness(t, ablaParams(), floor, pol)
		h.mineN(105)

		// Three 400 KB transactions, more than the 1 MB limit.
		for i := range 3 {
			tx := spend(h.cbTxs[i], 1000)
			tx.TxOut[1].PkScript = append([]byte{txscript.OP_RETURN},
				make([]byte, 400000)...)
			h.src.add(tx, 1000)
		}
		tmpl, err := h.gen.NewBlockTemplate(nil)
		if err != nil {
			t.Fatalf("BlockMaxSize %d: NewBlockTemplate: %v",
				pol.BlockMaxSize, err)
		}
		if n := len(tmpl.Block.Transactions); n != 3 {
			t.Errorf("BlockMaxSize %d: template has %d transactions, "+
				"want the coinbase and 2", pol.BlockMaxSize, n)
		}
		if size := tmpl.Block.SerializeSize(); size > floor-1000 {
			t.Errorf("BlockMaxSize %d: template size %d over %d",
				pol.BlockMaxSize, size, floor-1000)
		}
	}
}

// TestCheckConnectBlockTemplateUsesTipHeight ensures a proposed block whose
// height was never set, as for a getblocktemplate proposal, is checked with
// the rules for the height after the tip, here the canonical order.
func TestCheckConnectBlockTemplateUsesTipHeight(t *testing.T) {
	h := newTemplateHarness(t, templateParams(), 32000000, bigPolicy)
	h.mineN(105)

	h.src.add(spend(h.cbTxs[0], 1000), 1000)
	h.src.add(spend(h.cbTxs[1], 1000), 1000)
	tmpl, err := h.gen.NewBlockTemplate(nil)
	if err != nil {
		t.Fatalf("NewBlockTemplate: %v", err)
	}

	// Swap the two transactions out of order and fix the merkle root.
	msg := tmpl.Block
	msg.Transactions[1], msg.Transactions[2] = msg.Transactions[2],
		msg.Transactions[1]
	merkles := blockchain.BuildMerkleTreeStore(
		bchutil.NewBlock(msg).Transactions())
	msg.Header.MerkleRoot = *merkles[len(merkles)-1]

	err = h.chain.CheckConnectBlockTemplate(bchutil.NewBlock(msg))
	var rerr blockchain.RuleError
	if !errors.As(err, &rerr) || rerr.ErrorCode != blockchain.ErrInvalidTxOrder {
		t.Fatalf("expected ErrInvalidTxOrder, got %v", err)
	}
}

// templateHas returns whether the template contains tx.
func templateHas(tmpl *BlockTemplate, tx *wire.MsgTx) bool {
	hash := tx.TxHash()
	for _, blockTx := range tmpl.Block.Transactions {
		if blockTx.TxHash() == hash {
			return true
		}
	}
	return false
}

// TestTemplateIncludesChildAfterParent ensures a transaction spending another
// pool transaction is added once its parent is, and left out when the parent
// cannot be selected.
func TestTemplateIncludesChildAfterParent(t *testing.T) {
	h := newTemplateHarness(t, templateParams(), 32000000, bigPolicy)
	h.mineN(105)

	parent := spend(h.cbTxs[0], 1000)
	child := spend(parent, 1000)
	h.src.add(child, 1000)
	h.src.add(parent, 1000)

	// A parent that is not final yet, and its child.
	lockedParent := spend(h.cbTxs[1], 1000)
	lockedParent.TxIn[0].Sequence = 0
	lockedParent.LockTime = uint32(h.chain.BestSnapshot().Height + 10)
	lockedChild := spend(lockedParent, 1000)
	h.src.add(lockedChild, 1000)
	h.src.add(lockedParent, 1000)

	tmpl, err := h.gen.NewBlockTemplate(nil)
	if err != nil {
		t.Fatalf("NewBlockTemplate: %v", err)
	}
	if !templateHas(tmpl, parent) || !templateHas(tmpl, child) {
		t.Error("parent and child were not both included")
	}
	if templateHas(tmpl, lockedParent) || templateHas(tmpl, lockedChild) {
		t.Error("non-final parent or its child was included")
	}
	if n := len(tmpl.Block.Transactions); n != 3 {
		t.Errorf("template has %d txs, want the coinbase and 2", n)
	}
}

// TestTemplateSkipsImmatureCoinbaseSpend ensures a transaction spending an
// immature coinbase is left out and the template stays valid.
func TestTemplateSkipsImmatureCoinbaseSpend(t *testing.T) {
	h := newTemplateHarness(t, templateParams(), 32000000, bigPolicy)
	h.mineN(105)

	good := spend(h.cbTxs[0], 1000)
	immature := spend(h.cbTxs[99], 1000) // coinbase of block 100
	h.src.add(immature, 1000)
	h.src.add(good, 1000)

	tmpl, err := h.gen.NewBlockTemplate(nil)
	if err != nil {
		t.Fatalf("NewBlockTemplate: %v", err)
	}
	if templateHas(tmpl, immature) {
		t.Error("immature coinbase spend was included")
	}
	if !templateHas(tmpl, good) || len(tmpl.Block.Transactions) != 2 {
		t.Errorf("template has %d txs, want the coinbase and the "+
			"mature spend", len(tmpl.Block.Transactions))
	}
}

// TestTemplateCanonicalOrder ensures the transactions after the coinbase are
// sorted by txid, with a parent and child among them, and that each keeps its
// own fee.
func TestTemplateCanonicalOrder(t *testing.T) {
	h := newTemplateHarness(t, templateParams(), 32000000, bigPolicy)
	h.mineN(110)

	var txs []*wire.MsgTx
	for i := range 5 {
		txs = append(txs, spend(h.cbTxs[i], 10000))
	}
	txs = append(txs, spend(txs[0], 10000))

	// Pay the highest declared fee to the highest txid so selection order
	// is the reverse of the canonical order.
	sorted := slices.Clone(txs)
	slices.SortFunc(sorted, func(a, b *wire.MsgTx) int {
		ha, hb := a.TxHash(), b.TxHash()
		return ha.Compare(&hb)
	})
	for i, tx := range sorted {
		h.src.add(tx, int64(1000*(i+1)))
	}

	tmpl, err := h.gen.NewBlockTemplate(nil)
	if err != nil {
		t.Fatalf("NewBlockTemplate: %v", err)
	}
	got := tmpl.Block.Transactions[1:]
	if len(got) != len(sorted) {
		t.Fatalf("template has %d txs, want %d", len(got), len(sorted))
	}
	for i, tx := range got {
		if tx.TxHash() != sorted[i].TxHash() {
			t.Fatalf("tx %d is %v, want %v", i+1, tx.TxHash(),
				sorted[i].TxHash())
		}
	}

	// The coinbase entry is minus the total of the fees.
	numTxs := len(tmpl.Block.Transactions)
	if len(tmpl.Fees) != numTxs || len(tmpl.SigChecks) != numTxs {
		t.Fatalf("template has %d fees and %d sigchecks for %d txs",
			len(tmpl.Fees), len(tmpl.SigChecks), numTxs)
	}
	total := int64(0)
	for i := range got {
		want := int64(1000 * (i + 1))
		if tmpl.Fees[i+1] != want {
			t.Errorf("tx %d has fee %d, want %d", i+1, tmpl.Fees[i+1],
				want)
		}
		total += want
	}
	if tmpl.Fees[0] != -total {
		t.Errorf("coinbase fee entry is %d, want %d", tmpl.Fees[0], -total)
	}
}

// TestTemplateSelectsByFeeRate ensures transactions are selected by fee rate,
// highest first, and those paying less than TxMinFreeFee are left out.
func TestTemplateSelectsByFeeRate(t *testing.T) {
	h := newTemplateHarness(t, templateParams(), 32000000, bigPolicy)
	h.mineN(110)

	// The oldest coin has the highest coin-age priority.
	add := func(prev *wire.MsgTx, fee int64) *wire.MsgTx {
		tx := spend(prev, fee)
		h.src.add(tx, fee)
		return tx
	}
	oldLowFee := add(h.cbTxs[0], 200)
	high := add(h.cbTxs[1], 5000)
	mid := add(h.cbTxs[2], 3000)
	add(h.cbTxs[3], 50)
	if fpk := h.src.descs[3].FeePerKB; fpk >= 1000 {
		t.Fatalf("test transaction pays %d per kB, want below 1000", fpk)
	}

	size := uint32(high.SerializeSize())
	for _, test := range []struct {
		maxSize uint32
		want    []*wire.MsgTx
	}{
		// Room for two transactions.
		{1001 + 2*size, []*wire.MsgTx{high, mid}},
		// Room for all of them.
		{31999000, []*wire.MsgTx{oldLowFee, high, mid}},
	} {
		h.gen.policy = &Policy{BlockMaxSize: test.maxSize,
			TxMinFreeFee: 1000}
		tmpl, err := h.gen.NewBlockTemplate(nil)
		if err != nil {
			t.Fatalf("NewBlockTemplate: %v", err)
		}
		got := make(map[chainhash.Hash]bool)
		for _, tx := range tmpl.Block.Transactions[1:] {
			got[tx.TxHash()] = true
		}
		if len(got) != len(test.want) {
			t.Errorf("BlockMaxSize %d: template has %d txs, want %d",
				test.maxSize, len(got), len(test.want))
		}
		for _, tx := range test.want {
			if !got[tx.TxHash()] {
				t.Errorf("BlockMaxSize %d: template misses %v",
					test.maxSize, tx.TxHash())
			}
		}
	}
}

// TestTemplateMinFeeRounding ensures a transaction paying exactly the minimum
// fee for its size is included when the fee rate is not a whole number of
// satoshis per byte, and one paying a satoshi less is left out.
func TestTemplateMinFeeRounding(t *testing.T) {
	h := newTemplateHarness(t, templateParams(), 32000000, bigPolicy)
	h.mineN(105)
	h.gen.policy = &Policy{BlockMaxSize: 31999000, TxMinFreeFee: 1500}

	// spendSized pads the spend to 201 bytes, so the minimum fee at 1500
	// satoshis per kB is 301 rather than 301.5.
	spendSized := func(prev *wire.MsgTx, fee int64) *wire.MsgTx {
		tx := spend(prev, fee)
		for n := 20; tx.SerializeSize() < 201; n++ {
			tx.TxOut[1].PkScript, _ = txscript.NullDataScript(
				make([]byte, n))
		}
		if tx.SerializeSize() != 201 {
			t.Fatalf("transaction is %d bytes, want 201",
				tx.SerializeSize())
		}
		h.src.add(tx, fee)
		return tx
	}
	exact := spendSized(h.cbTxs[0], 301)
	short := spendSized(h.cbTxs[1], 300)

	tmpl, err := h.gen.NewBlockTemplate(nil)
	if err != nil {
		t.Fatalf("NewBlockTemplate: %v", err)
	}
	if n := len(tmpl.Block.Transactions); n != 2 ||
		tmpl.Block.Transactions[1].TxHash() != exact.TxHash() {

		t.Fatalf("template has %d txs, want the coinbase and %v, not %v",
			n, exact.TxHash(), short.TxHash())
	}
}

// TestTemplateCoinbaseEscapesForbiddenShape ensures a template coinbase paying
// 25 BCH or more is not version 1, so it can never have the shape the
// 1-minute block upgrade forbids for coinbases.
func TestTemplateCoinbaseEscapesForbiddenShape(t *testing.T) {
	h := newTemplateHarness(t, templateParams(), 32000000, bigPolicy)
	h.mineN(101)
	h.src.add(spend(h.cbTxs[0], 1000), 1000)

	tmpl, err := h.gen.NewBlockTemplate(nil)
	if err != nil {
		t.Fatalf("NewBlockTemplate: %v", err)
	}
	cb := tmpl.Block.Transactions[0]
	var total int64
	for _, out := range cb.TxOut {
		total += out.Value
	}
	if total < 25*bchutil.SatoshiPerBitcoin {
		t.Fatalf("coinbase pays %d, want at least 25 BCH", total)
	}
	if cb.Version != 2 {
		t.Errorf("coinbase has version %d, want 2", cb.Version)
	}
}

// TestTemplateTimelocksInTicks ensures the template checks lock times,
// sequence locks and coinbase maturity for the ticks of the next block on a
// chain where every block after the genesis block is 60 ticks.  After tip
// 1005 the next block is at 60,360 ticks, so the coinbase of block 6 is
// mature and that of block 7 is not, a lock time of 100 has passed and one
// of 101 has not, and relative locks of 100 units on an input from block 3
// and of 101 units on one from block 2 have passed and have not.
func TestTemplateTimelocksInTicks(t *testing.T) {
	params := templateParams()
	params.Upgrade2027ActivationTime = 1
	h := newTemplateHarness(t, params, 32000000, bigPolicy)
	h.mineN(1005)
	next := h.chain.BestSnapshot().TickSchedule.NextBlockTicks()
	if next != 60360 {
		t.Fatalf("next block at %d ticks, want 60360", next)
	}

	locked := func(cb int, lockTime, sequence uint32) *wire.MsgTx {
		tx := spend(h.cbTxs[cb-1], 1000)
		tx.TxIn[0].Sequence = sequence
		tx.LockTime = lockTime
		return tx
	}
	tests := []struct {
		name string
		tx   *wire.MsgTx
		want bool
	}{
		{"mature coinbase", locked(6, 0, wire.MaxTxInSequenceNum), true},
		{"immature coinbase", locked(7, 0, wire.MaxTxInSequenceNum), false},
		{"passed lock time", locked(5, 100, 0), true},
		{"lock time at the next block", locked(4, 101, 0), false},
		{"passed relative lock", locked(3, 0, 100), true},
		{"relative lock", locked(2, 0, 101), false},
	}
	for _, test := range tests {
		h.src.add(test.tx, 1000)
	}
	tmpl, err := h.gen.NewBlockTemplate(nil)
	if err != nil {
		t.Fatalf("NewBlockTemplate: %v", err)
	}
	for _, test := range tests {
		if templateHas(tmpl, test.tx) != test.want {
			t.Errorf("%s: included %v, want %v", test.name,
				!test.want, test.want)
		}
	}
}

// TestPolicyBlockMaxSize ensures the configured block max size is a size per
// 600 seconds, scaled down with integer division for a shorter block as in
// CHIP-2025-03.
func TestPolicyBlockMaxSize(t *testing.T) {
	tests := []struct {
		maxSize  uint32
		interval int64
		want     uint64
	}{
		{0, 600, 0},
		{0, 60, 0},
		{1000000, 600, 1000000},
		{1000000, 60, 100000},
		{1009, 60, 100},
		{math.MaxUint32, 600, math.MaxUint32},
		{math.MaxUint32, 60, math.MaxUint32 / 10},
	}
	for _, test := range tests {
		p := Policy{BlockMaxSize: test.maxSize}
		if got := p.blockMaxSize(test.interval); got != test.want {
			t.Errorf("BlockMaxSize %d at %d s: got %d, want %d",
				test.maxSize, test.interval, got, test.want)
		}
	}
}

// TestTemplateSizeAcrossUpgrade2027 ensures a template for the activation
// block, or for any block when the upgrade never activates, uses the
// configured block max size and the limit as they are, and a template for
// the first 60-second block a tenth of both.
func TestTemplateSizeAcrossUpgrade2027(t *testing.T) {
	const (
		floor    = 1000000
		maxSize  = 500000
		padSize  = 20000
		ha       = 110
		interval = 600 * time.Second
	)
	// Block i is stamped start+(i-1)*600, so the median time of block ha
	// is the time of block ha-5 and block ha is the activation block.
	start := time.Now().Add(-2 * ha * interval).Truncate(time.Second)
	params := ablaParams()
	params.Upgrade2027ActivationTime = uint64(start.Add((ha - 6) *
		interval).Unix())
	neverParams := ablaParams()
	neverParams.Upgrade2027ActivationTime = 1<<48 - 1

	tests := []struct {
		name         string
		params       chaincfg.Params
		policy       Policy
		tipHeight    int32
		wantInterval int64
		wantLimit    uint64
		wantTxns     int
	}{
		{"never active", neverParams, Policy{BlockMaxSize: maxSize}, ha,
			600, floor, 5},
		{"activation block", params, Policy{BlockMaxSize: maxSize}, ha - 1,
			600, floor, 5},
		{"first 60-second block", params, Policy{BlockMaxSize: maxSize}, ha,
			60, floor / 10, 3},
		{"first 60-second block, no size set", params, Policy{}, ha, 60,
			floor / 10, 5},
	}
	for _, test := range tests {
		h := newTemplateHarness(t, test.params, floor, test.policy)
		h.nextTS = start
		for range test.tipHeight {
			h.mine()
		}
		best := h.chain.BestSnapshot()
		if best.NextBlockInterval != test.wantInterval {
			t.Fatalf("%s: next block interval %d, want %d", test.name,
				best.NextBlockInterval, test.wantInterval)
		}

		// Four transactions of over 20 KB each.  A tenth of the
		// configured size holds two, a tenth of the limit all four.
		for i := range 4 {
			tx := spend(h.cbTxs[i], 1000)
			tx.TxOut[1].PkScript = append([]byte{txscript.OP_RETURN},
				make([]byte, padSize)...)
			h.src.add(tx, 1000)
		}
		tmpl, err := h.gen.NewBlockTemplate(nil)
		if err != nil {
			t.Fatalf("%s: NewBlockTemplate: %v", test.name, err)
		}
		if tmpl.MaxBlockSize != test.wantLimit {
			t.Errorf("%s: template MaxBlockSize %d, want %d", test.name,
				tmpl.MaxBlockSize, test.wantLimit)
		}
		wantSigChecks := test.wantLimit /
			blockchain.BlockMaxBytesMaxSigChecksRatio
		if uint64(tmpl.MaxSigChecks) != wantSigChecks {
			t.Errorf("%s: template MaxSigChecks %d, want %d", test.name,
				tmpl.MaxSigChecks, wantSigChecks)
		}
		if n := len(tmpl.Block.Transactions); n != test.wantTxns {
			t.Errorf("%s: template has %d transactions, want %d",
				test.name, n, test.wantTxns)
		}
	}
}

// tipMovingSource is a TxSource that connects a block the first time a
// template asks it for transactions, so the tip changes while the template is
// built.
type tipMovingSource struct {
	*fakeTxSource
	moveTip func()
	moved   bool
}

func (s *tipMovingSource) MiningDescs() []*TxDesc {
	if !s.moved {
		s.moved = true
		s.moveTip()
	}
	return s.fakeTxSource.MiningDescs()
}

// TestTemplateBuiltAgainWhenTipMoves ensures a template whose tip is replaced
// while it is built is built again on the new tip, rather than failing with
// ErrPrevBlockNotBest, which getblocktemplate returned to the miner.
func TestTemplateBuiltAgainWhenTipMoves(t *testing.T) {
	h := newTemplateHarness(t, templateParams(), 32000000, bigPolicy)
	h.mineN(5)

	src := &tipMovingSource{fakeTxSource: h.src}
	src.moveTip = func() { h.mine() }
	h.gen.txSource = src

	tmpl, err := h.gen.NewBlockTemplate(nil)
	if err != nil {
		t.Fatalf("NewBlockTemplate: %v", err)
	}
	if !src.moved {
		t.Fatal("the tip did not move while the template was built")
	}
	tip := h.chain.BestSnapshot()
	if tmpl.Block.Header.PrevBlock != tip.Hash || tmpl.Height != tip.Height+1 {
		t.Fatalf("template builds on %v at height %d, want the tip %v "+
			"at height %d", tmpl.Block.Header.PrevBlock, tmpl.Height,
			tip.Hash, tip.Height+1)
	}
}

// TestMiningBlockSizeLimit ensures the mining block size limit is
// blockmaxsize, scaled to the interval of the next block, but no more than the
// block size limit, as BCHN's miningblocksizelimit is, and the block size
// limit without blockmaxsize.
func TestMiningBlockSizeLimit(t *testing.T) {
	for _, test := range []struct {
		name   string
		policy Policy
		want   uint64 // 0 for the block size limit
	}{
		{"configured", Policy{BlockMaxSize: 2000000}, 2000000},
		{"limit", Policy{BlockMaxSize: 64000000}, 0},
		{"unset", Policy{}, 0},
	} {
		h := newTemplateHarness(t, templateParams(), 32000000, test.policy)
		best := h.chain.BestSnapshot()
		limit, err := h.chain.NextBlockSizeLimit(&best.Hash)
		if err != nil {
			t.Fatal(err)
		}
		if test.want == 0 {
			test.want = limit
		}
		if test.want > limit {
			t.Fatalf("%s: want %d over the limit %d", test.name,
				test.want, limit)
		}
		got, err := h.gen.MiningBlockSizeLimit()
		if err != nil {
			t.Fatalf("%s: %v", test.name, err)
		}
		if got != test.want {
			t.Errorf("%s: miningblocksizelimit %d, want %d", test.name,
				got, test.want)
		}
	}
}
