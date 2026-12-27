// Copyright (c) 2026 The bchd developers
// Use of this source code is governed by an ISC
// license that can be found in the LICENSE file.

package blockchain

import (
	"encoding/json"
	"errors"
	"math"
	"math/big"
	"math/rand"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
	"unsafe"

	"github.com/gcash/bchd/chaincfg"
	"github.com/gcash/bchd/chaincfg/chainhash"
	"github.com/gcash/bchd/database"
	"github.com/gcash/bchd/txscript"
	"github.com/gcash/bchd/wire"
)

// tickDepth returns how many ticks apart two blocks are.  A nil block counts
// as zero ticks.
func tickDepth(a, b *blockNode) int64 {
	var ta, tb int64
	if a != nil {
		ta = a.ticks
	}
	if b != nil {
		tb = b.ticks
	}
	if ta < tb {
		return tb - ta
	}
	return ta - tb
}

// ancestorAtTickDepth returns the most recent ancestor of node, or node
// itself, that is at least the passed number of ticks deeper than node, or
// nil when there is none.
func (node *blockNode) ancestorAtTickDepth(ticks int64) *blockNode {
	if ticks > node.ticks {
		return nil
	}
	n := node
	for n != nil && node.ticks-n.ticks < ticks {
		if n.skip != nil && node.ticks-n.skip.ticks <= ticks {
			n = n.skip
		} else {
			n = n.parent
		}
	}
	return n
}

// TestBlockNodeSize ensures the tick fields keep a block node in the 128-byte
// size class on 64-bit platforms.
func TestBlockNodeSize(t *testing.T) {
	if unsafe.Sizeof(uintptr(0)) != 8 {
		t.Skip("size class pinned on 64-bit platforms only")
	}
	if size := unsafe.Sizeof(blockNode{}); size != 128 {
		t.Fatalf("block node is %d bytes, want 128", size)
	}
}

// tickVectorFile is the layout of the CHIP-2025-03 ticks.json vectors.
type tickVectorFile struct {
	Schedules []struct {
		Name     string `json:"name"`
		Schedule []struct {
			Height string `json:"height"`
			Tau    string `json:"tau"`
		} `json:"schedule"`
		Queries []struct {
			Op       string `json:"op"`
			Arg      string `json:"arg"`
			Expected string `json:"expected"`
			Note     string `json:"note"`
		} `json:"queries"`
		RoundTrips []struct {
			Height            string `json:"height"`
			ExpectedRoundTrip string `json:"expectedRoundTrip"`
		} `json:"roundTrips"`
	} `json:"schedules"`
}

// TestTickScheduleVectors runs the CHIP-2025-03 tick mapper vectors from
// fablous tests/ticks/ticks.json against TickSchedule.  Only the schedules a
// chain can have, with no interval change or a single change to 60 ticks,
// apply, and the rows that saturate at heights or ticks a block can't reach
// are skipped.
func TestTickScheduleVectors(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "chip202503",
		"ticks", "ticks.json"))
	if err != nil {
		t.Fatalf("read vectors: %v", err)
	}
	var vectors tickVectorFile
	if err := json.Unmarshal(data, &vectors); err != nil {
		t.Fatalf("parse vectors: %v", err)
	}

	parse := func(s string) (int64, bool) {
		v, err := strconv.ParseUint(s, 10, 64)
		if err != nil {
			t.Fatalf("bad number %q: %v", s, err)
		}
		return int64(v), v <= math.MaxInt32
	}

	ran := make(map[string]int)
	for _, sv := range vectors.Schedules {
		var sched TickSchedule
		switch {
		case len(sv.Schedule) == 0:
		case len(sv.Schedule) == 1 && sv.Schedule[0].Tau == "60":
			h, ok := parse(sv.Schedule[0].Height)
			if !ok {
				continue
			}
			sched = NewTickSchedule(math.MaxInt32, int32(h), true)
		default:
			continue
		}

		for _, q := range sv.Queries {
			arg, argOK := parse(q.Arg)
			want, wantOK := parse(q.Expected)

			// The last interval carries forward, so the highest
			// height stands in for the ones above it.
			interval := int32(math.MaxInt32)
			if argOK {
				interval = int32(arg)
			}
			var got int64
			switch q.Op {
			case "GetBlockIntervalTime":
				got = sched.BlockInterval(interval)
			case "GetNextBlockIntervalTime":
				got = sched.NextBlockInterval(interval)
			case "HeightToTick":
				if !argOK {
					continue
				}
				got = sched.HeightToTicks(int32(arg))
			case "TickToHeight":
				if !wantOK || arg < 0 {
					continue
				}
				got = int64(sched.TicksToHeight(arg))
			default:
				t.Fatalf("%s: unknown op %q", sv.Name, q.Op)
			}
			if got != want {
				t.Errorf("%s: %s(%s) = %d, want %d (%s)", sv.Name,
					q.Op, q.Arg, got, want, q.Note)
			}
			ran[sv.Name]++
		}
		for _, rt := range sv.RoundTrips {
			h, _ := parse(rt.Height)
			want, _ := parse(rt.ExpectedRoundTrip)
			got := sched.TicksToHeight(sched.HeightToTicks(int32(h)))
			if int64(got) != want {
				t.Errorf("%s: round trip of %d = %d, want %d",
					sv.Name, h, got, want)
			}
			ran[sv.Name]++
		}
	}

	// Guard against the vectors changing shape and the test passing
	// without checking anything.
	for name, want := range map[string]int{
		"empty":             11,
		"chip_activation":   14,
		"height_zero_entry": 9,
	} {
		if ran[name] != want {
			t.Errorf("%s: ran %d checks, want %d", name, ran[name],
				want)
		}
	}
}

// TestTickScheduleChangeAtTen ports the pins for a schedule that changes to
// 60 ticks after block 10, and for one that never changes, from the tick
// mapper tests of the CHIP-2025-03 reference node.
func TestTickScheduleChangeAtTen(t *testing.T) {
	s := NewTickSchedule(math.MaxInt32, 10, true)
	heightTicks := []struct {
		height int32
		ticks  int64
	}{
		{0, 0},
		{1, 600},
		{9, 9 * 600},
		{10, 10 * 600},
		{11, 10*600 + 60},
		{9123456, 10*600 + 9123446*60},
	}
	for _, test := range heightTicks {
		if got := s.HeightToTicks(test.height); got != test.ticks {
			t.Errorf("HeightToTicks(%d) = %d, want %d", test.height,
				got, test.ticks)
		}
	}
	ticksHeight := []struct {
		ticks  int64
		height int32
	}{
		{0, 0},
		{1, 0},
		{599, 0},
		{600, 1},
		{601, 1},
		{9*600 - 1, 8},
		{9 * 600, 9},
		{10*600 + 50*60 - 1, 59},
		{10*600 + 50*60, 60},
		{10*600 + 50*60 + 1, 60},
	}
	for _, test := range ticksHeight {
		if got := s.TicksToHeight(test.ticks); got != test.height {
			t.Errorf("TicksToHeight(%d) = %d, want %d", test.ticks,
				got, test.height)
		}
	}
	elapsed := []struct {
		from, to int32
		ticks    int64
	}{
		{0, 0, 0},
		{0, 1, 600},
		{0, 2, 1200},
		{0, 9, 600 * 9},
		{1, 9, 600 * 8},
		{9, 99, 600*1 + 60*89},
		{99, 100, 60},
	}
	for _, test := range elapsed {
		got := s.HeightToTicks(test.to) - s.HeightToTicks(test.from)
		if got != test.ticks {
			t.Errorf("ticks from %d to %d = %d, want %d", test.from,
				test.to, got, test.ticks)
		}
	}
	nextInterval := []struct {
		height   int32
		interval int64
	}{
		{0, 600},
		{1, 600},
		{9, 600},
		{10, 60},
		{99, 60},
		{99999123, 60},
	}
	for _, test := range nextInterval {
		got := s.NextBlockInterval(test.height)
		if got != test.interval {
			t.Errorf("NextBlockInterval(%d) = %d, want %d",
				test.height, got, test.interval)
		}
	}

	// Without the change every block is 600 ticks.
	var never TickSchedule
	for _, test := range []struct {
		height int32
		ticks  int64
	}{
		{0, 0}, {1, 600}, {9, 9 * 600}, {9123456, 9123456 * 600},
	} {
		if got := never.HeightToTicks(test.height); got != test.ticks {
			t.Errorf("never: HeightToTicks(%d) = %d, want %d",
				test.height, got, test.ticks)
		}
	}
	for _, test := range []struct {
		ticks  int64
		height int32
	}{
		{0, 0}, {1, 0}, {599, 0}, {600, 1}, {601, 1}, {9*600 - 1, 8},
		{9 * 600, 9}, {9*600 + 1, 9}, {9123456*600 - 1, 9123455},
		{9123456 * 600, 9123456}, {9123456*600 + 1, 9123456},
	} {
		if got := never.TicksToHeight(test.ticks); got != test.height {
			t.Errorf("never: TicksToHeight(%d) = %d, want %d",
				test.ticks, got, test.height)
		}
	}
	for _, h := range []int32{0, 1, 99, 99999123} {
		if got := never.NextBlockInterval(h); got != 600 {
			t.Errorf("never: NextBlockInterval(%d) = %d, want 600",
				h, got)
		}
	}

	// Ticks beyond the last height saturate at it.
	for _, sched := range []TickSchedule{s, never} {
		got := sched.TicksToHeight(math.MaxInt64)
		if got != math.MaxInt32 {
			t.Errorf("TicksToHeight(MaxInt64) = %d, want %d", got,
				int32(math.MaxInt32))
		}
	}
}

// tickTestChain returns a chain of len(gaps) block nodes after parent, or
// from a genesis node when parent is nil, spaced by the passed timestamp gaps
// and using the passed activation time.
func tickTestChain(parent *blockNode, gaps []int64, activation uint64) []*blockNode {
	nodes := make([]*blockNode, 0, len(gaps))
	ts := int64(1700000000)
	if parent != nil {
		ts = parent.timestamp
	}
	for _, gap := range gaps {
		ts += gap
		header := wire.BlockHeader{
			Timestamp: time.Unix(ts, 0),
			Nonce:     testNoncePrng.Uint32(),
		}
		if parent != nil {
			header.PrevBlock = parent.hash
		}
		parent = newBlockNode(&header, parent, activation)
		nodes = append(nodes, parent)
	}
	return nodes
}

// regularGaps returns n timestamp gaps of 600 seconds, the first of them 0.
func regularGaps(n int) []int64 {
	gaps := make([]int64, n)
	for i := 1; i < n; i++ {
		gaps[i] = 600
	}
	return gaps
}

// checkNodeTicks ensures the ticks of every node of a chain follow from the
// intervals and that the activation block is the first node whose median time
// past reaches the activation time.  It returns the activation block's
// height, or -1.
func checkNodeTicks(t *testing.T, nodes []*blockNode, activation uint64) int32 {
	t.Helper()
	activationHeight := int32(-1)
	for _, node := range nodes {
		active := node.CalcPastMedianTime().Unix() >= int64(activation)
		wantNext := uint16(600)
		if active {
			wantNext = 60
			if activationHeight < 0 {
				activationHeight = node.height
			}
		}
		if node.nextInterval != wantNext {
			t.Fatalf("height %d: next interval %d, want %d",
				node.height, node.nextInterval, wantNext)
		}
		var wantTicks int64
		if node.parent != nil {
			wantTicks = node.parent.ticks + blockInterval(node)
		}
		if node.ticks != wantTicks {
			t.Fatalf("height %d: ticks %d, want %d", node.height,
				node.ticks, wantTicks)
		}
	}
	return activationHeight
}

// TestBlockNodeTicks ensures block nodes compute their ticks and the interval
// of their children from the activation time.
func TestBlockNodeTicks(t *testing.T) {
	// Without activation every block is 600 ticks.
	nodes := tickTestChain(nil, regularGaps(200), upgrade2027Never)
	if h := checkNodeTicks(t, nodes, upgrade2027Never); h != -1 {
		t.Fatalf("activated at %d", h)
	}
	for _, node := range nodes {
		if node.ticks != 600*int64(node.height) {
			t.Fatalf("height %d: ticks %d, want %d", node.height,
				node.ticks, 600*int64(node.height))
		}
	}

	// With activation at or before the genesis time, as a regtest
	// override may set, the genesis block is the activation block.
	for _, activation := range []uint64{0, 1700000000} {
		nodes = tickTestChain(nil, regularGaps(20), activation)
		if h := checkNodeTicks(t, nodes, activation); h != 0 {
			t.Fatalf("activation %d: activated at %d, want 0",
				activation, h)
		}
		if nodes[1].ticks != 60 || nodes[10].ticks != 600 {
			t.Fatalf("activation %d: ticks %d and %d, want 60 and "+
				"600", activation, nodes[1].ticks, nodes[10].ticks)
		}
	}

	// The seam: the activation block is still a 600-tick block and its
	// child is the first 60-tick block.  The median time past of block h
	// is that of block h-5 here.
	activation := uint64(1700000000 + 600*45)
	nodes = tickTestChain(nil, regularGaps(100), activation)
	ha := checkNodeTicks(t, nodes, activation)
	if ha != 50 {
		t.Fatalf("activated at %d, want 50", ha)
	}
	if got := blockInterval(nodes[ha]); got != 600 {
		t.Fatalf("activation block interval %d, want 600", got)
	}
	if got := blockInterval(nodes[ha+1]); got != 60 {
		t.Fatalf("first 1-minute block interval %d, want 60", got)
	}
	if nodes[ha].ticks != 50*600 || nodes[ha+1].ticks != 50*600+60 ||
		nodes[99].ticks != 50*600+49*60 {

		t.Fatalf("ticks %d, %d and %d around the seam", nodes[ha].ticks,
			nodes[ha+1].ticks, nodes[99].ticks)
	}

	// Irregular, sometimes very short, gaps.
	rng := rand.New(rand.NewSource(1))
	gaps := make([]int64, 500)
	for i := 1; i < len(gaps); i++ {
		gaps[i] = 1 + rng.Int63n(1200)
	}
	activation = uint64(1700000000 + 300*250)
	nodes = tickTestChain(nil, gaps, activation)
	if h := checkNodeTicks(t, nodes, activation); h <= 0 || h >= 499 {
		t.Fatalf("activated at %d", h)
	}
}

// TestTickSchedule ensures the tick schedule of every block matches the ticks
// of its ancestors, including across branches that activate at different
// heights or not at all, whichever branch the activation block cache holds.
func TestTickSchedule(t *testing.T) {
	activation := uint64(1700000000 + 600*45)
	main := tickTestChain(nil, regularGaps(100), activation)

	// Branches off the main chain: one from block 30 with 300-second gaps
	// activates later, one with 1-second gaps never does, one from block
	// 60 shares the activation block and one from genesis activates at
	// the same height on another block.
	gaps := func(n int, gap int64) []int64 {
		g := make([]int64, n)
		for i := range g {
			g[i] = gap
		}
		return g
	}
	all := append([]*blockNode{}, main...)
	all = append(all, tickTestChain(main[30], gaps(60, 300), activation)...)
	all = append(all, tickTestChain(main[30], gaps(60, 1), activation)...)
	all = append(all, tickTestChain(main[60], gaps(30, 600), activation)...)
	all = append(all, tickTestChain(main[0], gaps(80, 600), activation)...)
	b := &BlockChain{index: newBlockIndex(nil, nil)}
	for _, n := range all {
		b.index.addNode(n)
	}
	rng := rand.New(rand.NewSource(2))
	for range 2000 {
		prev := all[rng.Intn(len(all))]
		sched := b.tickSchedule(prev)

		// The reference activation block is the first ancestor whose
		// children are 60-tick blocks.
		var want *blockNode
		for n := prev; n != nil && n.nextInterval == 60; n = n.parent {
			want = n
		}
		got := b.upgrade2027ActivationNode(prev)
		if got != want {
			t.Fatalf("height %d: activation block %v, want %v",
				prev.height, got, want)
		}
		ha, active := sched.Active()
		if active != (want != nil) || (want != nil && ha != want.height) {
			t.Fatalf("height %d: schedule active %v at %d, want %v",
				prev.height, active, ha, want)
		}
		if sched.NextHeight() != prev.height+1 {
			t.Fatalf("next height %d, want %d", sched.NextHeight(),
				prev.height+1)
		}
		nextTicks := prev.ticks + int64(prev.nextInterval)
		if got := sched.NextBlockTicks(); got != nextTicks {
			t.Fatalf("height %d: next block ticks %d, want %d",
				prev.height, got, nextTicks)
		}
		if got := sched.CoinTicks(mempoolHeight); got != nextTicks {
			t.Fatalf("height %d: mempool coin ticks %d, want %d",
				prev.height, got, nextTicks)
		}
		if got := sched.BlockInterval(prev.height + 1); got != int64(prev.nextInterval) {
			t.Fatalf("height %d: next block interval %d, want %d",
				prev.height, got, prev.nextInterval)
		}
		for n := prev; n != nil; n = n.parent {
			if got := sched.HeightToTicks(n.height); got != n.ticks {
				t.Fatalf("height %d: ticks of %d are %d, want %d",
					prev.height, n.height, got, n.ticks)
			}
			if got := sched.CoinTicks(n.height); got != n.ticks {
				t.Fatalf("height %d: coin ticks of %d are %d, "+
					"want %d", prev.height, n.height, got,
					n.ticks)
			}
			if got := sched.BlockInterval(n.height); got != blockInterval(n) {
				t.Fatalf("height %d: interval of %d is %d, want "+
					"%d", prev.height, n.height, got,
					blockInterval(n))
			}
			if got := sched.NextBlockInterval(n.height); got != int64(n.nextInterval) {
				t.Fatalf("height %d: next interval of %d is %d, "+
					"want %d", prev.height, n.height, got,
					n.nextInterval)
			}
			if got := sched.TicksToHeight(n.ticks); got != n.height {
				t.Fatalf("height %d: height at %d ticks is %d, "+
					"want %d", prev.height, n.ticks, got,
					n.height)
			}
		}
	}
}

// TestTickDepth ports the tick difference and tick depth ancestor tests of the
// CHIP-2025-03 reference node to a chain that crosses the activation.
func TestTickDepth(t *testing.T) {
	activation := uint64(1700000000 + 600*45)
	nodes := tickTestChain(nil, regularGaps(150), activation)
	tip := nodes[len(nodes)-1]

	if tickDepth(tip, tip) != 0 {
		t.Fatal("tick depth of a block to itself is not 0")
	}
	if tickDepth(tip, nil) != tip.ticks || tickDepth(nil, tip) != tip.ticks {
		t.Fatal("tick depth to nil is not the ticks of the block")
	}
	if tickDepth(tip, nodes[0]) != tip.ticks {
		t.Fatal("tick depth to genesis is not the ticks of the block")
	}
	var prevDepth int64
	for i, node := range nodes[:len(nodes)-1] {
		depth := tickDepth(tip, node)
		if depth != tip.ticks-node.ticks || depth != tickDepth(node, tip) {
			t.Fatalf("height %d: tick depth %d", node.height, depth)
		}
		if i > 0 && depth != prevDepth-blockInterval(node) {
			t.Fatalf("height %d: tick depth %d after %d",
				node.height, depth, prevDepth)
		}
		prevDepth = depth
	}

	if tip.ancestorAtTickDepth(tip.ticks) != nodes[0] {
		t.Fatal("ancestor at the depth of the tip's ticks is not genesis")
	}
	if tip.ancestorAtTickDepth(tip.ticks+1) != nil {
		t.Fatal("ancestor beyond genesis is not nil")
	}
	rng := rand.New(rand.NewSource(3))
	for range 500 {
		a, b := nodes[rng.Intn(len(nodes))], nodes[rng.Intn(len(nodes))]
		if a.height < b.height {
			a, b = b, a
		}
		depth := tickDepth(a, b)
		if got := a.ancestorAtTickDepth(depth); got != b {
			t.Fatalf("%d from %d: ancestor %v, want %v", depth,
				a.height, got, b)
		}
		if got := a.ancestorAtTickDepth(depth + 1); got != b.parent {
			t.Fatalf("%d from %d: ancestor %v, want %v", depth+1,
				a.height, got, b.parent)
		}
		if next := int64(b.nextInterval); depth >= next {
			want := nodes[b.height+1]
			if got := a.ancestorAtTickDepth(depth - next); got != want {
				t.Fatalf("%d from %d: ancestor %v, want %v",
					depth-next, a.height, got, want)
			}
		}
	}
}

// openTicksTestChain opens the regtest chain in dir, creating it when it does
// not exist, with the passed activation time override.
func openTicksTestChain(t *testing.T, dir string, override *uint64) (*BlockChain, database.DB, error) {
	t.Helper()
	params := chaincfg.RegressionNetParams
	db, err := database.Open(testDbType, dir, params.Net)
	if err != nil {
		db, err = database.Create(testDbType, dir, params.Net)
		if err != nil {
			t.Fatalf("failed to create database: %v", err)
		}
	}
	chain, err := New(&Config{
		DB:                        db,
		ChainParams:               &params,
		TimeSource:                NewMedianTime(),
		SigCache:                  txscript.NewSigCache(1000),
		UtxoCacheMaxSize:          250 * 1024 * 1024,
		ExcessiveBlockSize:        32000000,
		Upgrade2027ActivationTime: override,
	})
	if err != nil {
		db.Close()
		return nil, nil, err
	}
	return chain, db, nil
}

// tickSnapshot returns the ticks and next interval of every block node.
func tickSnapshot(chain *BlockChain) map[chainhash.Hash][2]int64 {
	chain.index.RLock()
	defer chain.index.RUnlock()
	nodes := make(map[chainhash.Hash][2]int64)
	for hash, node := range chain.index.index {
		nodes[hash] = [2]int64{node.ticks, int64(node.nextInterval)}
	}
	return nodes
}

// TestTicksReload ensures the block index loaded from the database has the
// ticks the nodes had when the blocks were connected, side branches included,
// and that the best state reports them.
func TestTicksReload(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "db")
	activation := uint64(1700000000 + 600*19)
	chain, db, err := openTicksTestChain(t, dir, &activation)
	if err != nil {
		t.Fatalf("failed to open chain: %v", err)
	}
	m := &ruleTestMiner{t: t, chain: chain,
		tip: chaincfg.RegressionNetParams.GenesisBlock}
	for range 40 {
		m.mustAccept(m.build(nil))
	}
	fork := chain.bestChain.NodeByHeight(30)
	m.tip, m.height = forkBlock(t, chain, fork.hash), fork.height
	for range 3 {
		cb := m.coinbase(m.height + 1)
		cb.TxOut[1] = ruleTestPadding(1)
		m.mustAccept(m.build(cb))
	}

	want := tickSnapshot(chain)
	if len(want) != 44 {
		t.Fatalf("%d nodes, want 44", len(want))
	}
	if h := checkNodeTicks(t, chain.bestChain.nodes, activation); h != 25 {
		t.Fatalf("activated at %d, want 25", h)
	}
	best := chain.BestSnapshot()
	if best.Height != 40 || best.Ticks != 25*600+15*60 ||
		best.NextBlockInterval != 60 || !best.Upgrade2027Active {

		t.Fatalf("best state at %d: ticks %d, next interval %d, active "+
			"%v", best.Height, best.Ticks, best.NextBlockInterval,
			best.Upgrade2027Active)
	}
	if ha, active := best.TickSchedule.Active(); !active || ha != 25 {
		t.Fatalf("best tick schedule active %v at %d", active, ha)
	}
	hash, height, ok := chain.Upgrade2027ActivationBlock()
	if !ok || height != 25 || hash != chain.bestChain.NodeByHeight(25).hash {
		t.Fatalf("activation block %v at %d (%v)", hash, height, ok)
	}
	pre := chain.bestChain.NodeByHeight(25)
	post := chain.bestChain.NodeByHeight(26)
	side := m.tip.BlockHash()
	for _, test := range []struct {
		tip       chainhash.Hash
		pre, post *chainhash.Hash
	}{
		{best.Hash, &pre.hash, &post.hash},
		{side, &pre.hash, &post.hash},
		{pre.hash, &pre.hash, nil},
		{chain.bestChain.NodeByHeight(24).hash, nil, nil},
		{chainhash.Hash{1}, nil, nil},
	} {
		height, gotPre, gotPost := chain.Upgrade2027ActivationBlocks(&test.tip)
		if !equalHashPtr(gotPre, test.pre) || !equalHashPtr(gotPost, test.post) ||
			(test.pre != nil && height != 25) {

			t.Fatalf("activation blocks of %v: %d %v %v", test.tip,
				height, gotPre, gotPost)
		}
	}
	tipTicks, err := chain.BlockTicksByHash(&best.Hash)
	if err != nil || tipTicks != (BlockTicks{25*600 + 15*60, 60, 60}) {
		t.Fatalf("tip ticks %+v (%v)", tipTicks, err)
	}
	if err := chain.FlushCachedState(FlushRequired); err != nil {
		t.Fatalf("flush: %v", err)
	}
	db.Close()

	chain, db, err = openTicksTestChain(t, dir, &activation)
	if err != nil {
		t.Fatalf("failed to reopen chain: %v", err)
	}
	defer db.Close()
	got := tickSnapshot(chain)
	if len(got) != len(want) {
		t.Fatalf("%d nodes after reload, want %d", len(got), len(want))
	}
	for hash, w := range want {
		if got[hash] != w {
			t.Fatalf("%v: ticks and next interval %v after reload, "+
				"want %v", hash, got[hash], w)
		}
	}
	if got := chain.BestSnapshot(); got.Ticks != best.Ticks ||
		got.TickSchedule != best.TickSchedule {

		t.Fatalf("best state ticks %d after reload, want %d", got.Ticks,
			best.Ticks)
	}
}

// equalHashPtr returns whether two hashes are both nil or equal.
func equalHashPtr(a, b *chainhash.Hash) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// forkBlock returns the stored block with the passed hash.
func forkBlock(t *testing.T, chain *BlockChain, hash chainhash.Hash) *wire.MsgBlock {
	t.Helper()
	block, err := chain.BlockByHash(&hash)
	if err != nil {
		t.Fatalf("block %v: %v", hash, err)
	}
	return block.MsgBlock()
}

// TestUpgrade2027TimeStored ensures a database takes a changed activation
// time while no block has reached either time, refuses one once a block has,
// the network's included, and that a database from before the time was
// stored takes the time in effect.
func TestUpgrade2027TimeStored(t *testing.T) {
	// Block 1 is stamped 1700000000 and every block is 600 seconds after
	// its parent, so the tip at height 10 has a median time past of
	// 1700002400.
	reached, later := uint64(1700000000), uint64(1700060000)
	mine := func(chain *BlockChain, db database.DB) {
		t.Helper()
		m := &ruleTestMiner{t: t, chain: chain,
			tip: chaincfg.RegressionNetParams.GenesisBlock}
		for range 10 {
			m.mustAccept(m.build(nil))
		}
		if err := chain.FlushCachedState(FlushRequired); err != nil {
			t.Fatalf("flush: %v", err)
		}
		db.Close()
	}
	reopen := func(dir string, override *uint64, useStored bool) (*BlockChain, error) {
		t.Helper()
		db, err := database.Open(testDbType, dir,
			chaincfg.RegressionNetParams.Net)
		if err != nil {
			t.Fatalf("failed to open database: %v", err)
		}
		defer db.Close()
		params := chaincfg.RegressionNetParams
		return New(&Config{
			DB:                        db,
			ChainParams:               &params,
			TimeSource:                NewMedianTime(),
			SigCache:                  txscript.NewSigCache(1000),
			UtxoCacheMaxSize:          250 * 1024 * 1024,
			ExcessiveBlockSize:        32000000,
			Upgrade2027ActivationTime: override,
			UseStoredUpgrade2027Time:  useStored,
		})
	}

	// No block reaches a later time, so it can change, to the network's
	// too.
	dir := filepath.Join(t.TempDir(), "db")
	chain, db, err := openTicksTestChain(t, dir, &later)
	if err != nil {
		t.Fatalf("failed to open chain: %v", err)
	}
	mine(chain, db)
	for _, override := range []*uint64{new(later + 1), &later, nil} {
		if _, err := reopen(dir, override, false); err != nil {
			t.Fatalf("override %v: %v", override, err)
		}
	}

	// The tip reached an earlier time, so it is refused, and the error
	// names the way back to the stored time.
	for _, test := range []struct {
		stored *uint64
		hint   string
	}{
		{nil, "start bchd without --upgrade2027activationtime"},
		{&later, "--upgrade2027activationtime=1700060000"},
	} {
		if _, err := reopen(dir, test.stored, false); err != nil {
			t.Fatalf("override %v: %v", test.stored, err)
		}
		_, err = reopen(dir, &reached, false)
		if err == nil || !strings.Contains(err.Error(), test.hint) {
			t.Fatalf("opened with an earlier time, error %v", err)
		}
	}

	// Once blocks reached the stored time, neither another override nor
	// the network's is taken, unless the stored one is asked for.
	dir = filepath.Join(t.TempDir(), "db")
	chain, db, err = openTicksTestChain(t, dir, &reached)
	if err != nil {
		t.Fatalf("failed to open chain: %v", err)
	}
	mine(chain, db)
	for _, override := range []*uint64{&later, nil} {
		_, err = reopen(dir, override, false)
		if err == nil || !strings.Contains(err.Error(),
			"upgrade 2027 activation time 1700000000") {

			t.Fatalf("override %v: opened with error %v", override,
				err)
		}
	}
	chain, err = reopen(dir, nil, true)
	if err != nil {
		t.Fatalf("failed to open with the stored time: %v", err)
	}
	if got := chain.Upgrade2027ActivationTime(); got != reached {
		t.Fatalf("took activation time %d, want %d", got, reached)
	}
	if _, err := reopen(dir, &later, true); err == nil {
		t.Fatal("an override did not replace the stored time")
	}

	// A database without a stored time takes the one in effect, also when
	// its blocks passed it, and refuses another from then on.
	db, err = database.Open(testDbType, dir, chaincfg.RegressionNetParams.Net)
	if err != nil {
		t.Fatalf("failed to open database: %v", err)
	}
	err = db.Update(func(dbTx database.Tx) error {
		return dbTx.Metadata().Delete(upgrade2027TimeKeyName)
	})
	db.Close()
	if err != nil {
		t.Fatalf("delete activation time: %v", err)
	}
	if _, err := reopen(dir, &reached, false); err != nil {
		t.Fatalf("failed to open without a stored time: %v", err)
	}
	if _, err := reopen(dir, &later, false); err == nil {
		t.Fatal("opened with a time other than the stored one")
	}
}

// TestUpgrade2027ActivationNodeSibling ensures a side branch that forks one
// block before activation and activates at the same height (or later) does not
// reuse the cached activation block of the main chain (BCHN 5f7143c5f).
func TestUpgrade2027ActivationNodeSibling(t *testing.T) {
	const activationTime = uint64(1700000000)
	params := chaincfg.RegressionNetParams
	params.Upgrade2027ActivationTime = activationTime
	b := newFakeChain(&params)

	// Build a common prefix of 11 blocks (heights 0..10) with 6 below
	// activationTime (0..5) and 5 at/above (6..10), so height 10 has MTP
	// below activationTime and height 11 with ts >= activationTime activates.
	cur := newBlockNode(&params.GenesisBlock.Header, nil, activationTime)
	cur.timestamp = int64(activationTime) - 1000
	for i := 1; i <= 10; i++ {
		ts := int64(activationTime) - 1000 + int64(i)
		if i >= 6 {
			ts = int64(activationTime) + int64(i)
		}
		h := wire.BlockHeader{
			Version:   4,
			PrevBlock: cur.hash,
			Timestamp: time.Unix(ts, 0),
			Bits:      params.PowLimitBits,
			Nonce:     uint32(i),
		}
		cur = newBlockNode(&h, cur, activationTime)
	}
	if isUpgrade2027Active(cur) {
		t.Fatalf("prefix height %d already active (MTP %d)", cur.height,
			cur.pastMedianTime())
	}

	// Branch A activates at height 11 (its sibling on Branch B activates at
	// height 11 with a different hash, and Branch C activates later at 12).
	actA := newBlockNode(&wire.BlockHeader{
		Version:   4,
		PrevBlock: cur.hash,
		Timestamp: time.Unix(int64(activationTime)+100, 0),
		Bits:      params.PowLimitBits,
		Nonce:     1,
	}, cur, activationTime)
	childA := newBlockNode(&wire.BlockHeader{
		Version:   4,
		PrevBlock: actA.hash,
		Timestamp: time.Unix(int64(activationTime)+160, 0),
		Bits:      params.PowLimitBits,
		Nonce:     2,
	}, actA, activationTime)

	actB := newBlockNode(&wire.BlockHeader{
		Version:   4,
		PrevBlock: cur.hash,
		Timestamp: time.Unix(int64(activationTime)+200, 0),
		Bits:      params.PowLimitBits,
		Nonce:     3,
	}, cur, activationTime)
	childB := newBlockNode(&wire.BlockHeader{
		Version:   4,
		PrevBlock: actB.hash,
		Timestamp: time.Unix(int64(activationTime)+260, 0),
		Bits:      params.PowLimitBits,
		Nonce:     4,
	}, actB, activationTime)

	preC := newBlockNode(&wire.BlockHeader{
		Version:   4,
		PrevBlock: cur.hash,
		Timestamp: time.Unix(int64(activationTime)-1, 0),
		Bits:      params.PowLimitBits,
		Nonce:     5,
	}, cur, activationTime)
	actC := newBlockNode(&wire.BlockHeader{
		Version:   4,
		PrevBlock: preC.hash,
		Timestamp: time.Unix(int64(activationTime)+300, 0),
		Bits:      params.PowLimitBits,
		Nonce:     6,
	}, preC, activationTime)

	// Populate cache with Branch A, then query siblings B and C.
	if got := b.upgrade2027ActivationNode(childA); got != actA {
		t.Fatalf("branch A: got %v, want %v", got, actA)
	}
	if got := b.upgrade2027ActivationNode(actB); got != actB {
		t.Fatalf("sibling actB: got %v, want %v", got, actB)
	}
	if got := b.upgrade2027ActivationNode(childB); got != actB {
		t.Fatalf("sibling childB: got %v, want %v", got, actB)
	}
	if got := b.upgrade2027ActivationNode(preC); got != nil {
		t.Fatalf("pre-activation preC: got %v, want nil", got)
	}
	if got := b.upgrade2027ActivationNode(actC); got != actC {
		t.Fatalf("delayed actC: got %v, want %v", got, actC)
	}
}

// TestFutureTimeCheckedAfterInvalidBlockRules ensures non-headers entry points
// (CheckBlockHeaderContext, CheckBlockForRelay, ProcessBlock) reject an invalid
// block stamped > now + 7200s with its actual consensus error rather than
// ErrTimeTooNew, while a valid orphan stamped > now + 7200s still returns
// ErrTimeTooNew.
func TestFutureTimeCheckedAfterInvalidBlockRules(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "db")
	chain, db, err := openTicksTestChain(t, dir, nil)
	if err != nil {
		t.Fatalf("openTicksTestChain: %v", err)
	}
	defer db.Close()

	params := chain.chainParams
	genesis := params.GenesisBlock
	farFuture := time.Now().Add(4 * time.Hour).Truncate(time.Second)

	// Invalid block (bad merkle root) stamped > 2 hours in the future.
	badBlk := procTestBlock(t, genesis, 0,
		CalcBlockSubsidy(LegacyBlockInterval, LegacyBlockInterval, params),
		params.PowLimitBits, nil)
	badBlk.MsgBlock().Header.Timestamp = farFuture
	badBlk.MsgBlock().Header.MerkleRoot[0] ^= 0xff
	// Re-solve PoW so header sanity PoW passes.
	for checkProofOfWork(&badBlk.MsgBlock().Header, params.PowLimit, BFNone) != nil {
		badBlk.MsgBlock().Header.Nonce++
	}
	if err := chain.CheckBlockForRelay(badBlk); err == nil {
		t.Fatal("CheckBlockForRelay accepted bad merkle root")
	} else {
		var rerr RuleError
		if !errors.As(err, &rerr) || rerr.ErrorCode != ErrBadMerkleRoot {
			t.Fatalf("CheckBlockForRelay: got %v, want ErrBadMerkleRoot", err)
		}
	}
	if _, _, err := chain.ProcessBlock(badBlk, BFNone); err == nil {
		t.Fatal("ProcessBlock accepted bad merkle root")
	} else {
		var rerr RuleError
		if !errors.As(err, &rerr) || rerr.ErrorCode != ErrBadMerkleRoot {
			t.Fatalf("ProcessBlock: got %v, want ErrBadMerkleRoot", err)
		}
	}

	// Header with unknown parent stamped > 2 hours in the future:
	// ErrPreviousBlockUnknown precedes ErrTimeTooNew, matching ProcessBlockHeaders.
	unknownHdr := badBlk.MsgBlock().Header
	unknownHdr.PrevBlock[0] ^= 0xff
	for checkProofOfWork(&unknownHdr, params.PowLimit, BFNone) != nil {
		unknownHdr.Nonce++
	}
	if err := chain.CheckBlockHeaderContext(&unknownHdr); err == nil {
		t.Fatal("CheckBlockHeaderContext accepted unknown parent")
	} else {
		var rerr RuleError
		if !errors.As(err, &rerr) || rerr.ErrorCode != ErrPreviousBlockUnknown {
			t.Fatalf("CheckBlockHeaderContext: got %v, want ErrPreviousBlockUnknown", err)
		}
	}

	// A sanity-valid orphan stamped > 2 hours in the future is still
	// rejected with ErrTimeTooNew rather than admitted to the orphan pool.
	orphanBlk := procTestBlock(t, genesis, 0,
		CalcBlockSubsidy(LegacyBlockInterval, LegacyBlockInterval, params),
		params.PowLimitBits, nil)
	orphanBlk.MsgBlock().Header.Timestamp = farFuture
	orphanBlk.MsgBlock().Header.PrevBlock[0] ^= 0xff
	for checkProofOfWork(&orphanBlk.MsgBlock().Header, params.PowLimit, BFNone) != nil {
		orphanBlk.MsgBlock().Header.Nonce++
	}
	if _, _, err := chain.ProcessBlock(orphanBlk, BFNone); err == nil {
		t.Fatal("ProcessBlock accepted far-future orphan")
	} else {
		var rerr RuleError
		if !errors.As(err, &rerr) || rerr.ErrorCode != ErrTimeTooNew {
			t.Fatalf("ProcessBlock(far-future orphan): got %v, want ErrTimeTooNew", err)
		}
	}
}

// TestCalcAsertTargetExtremeShifts ensures CalcAsertTarget handles extreme
// positive and negative exponents without excessive allocation and clamps
// accurately.
func TestCalcAsertTargetExtremeShifts(t *testing.T) {
	powLimit := chaincfg.MainNetParams.PowLimit
	anchor := new(big.Int).Rsh(powLimit, 10)
	const halfLife = int64(2 * 24 * 3600)

	// Extreme positive tDelta (shifts >> 256): clamps to powLimit when
	// anchorInterval >= nextInterval, and powLimit/(next/anchor) when <.
	got := CalcAsertTarget(anchor, 600, 60, 1<<50, 0, halfLife, powLimit)
	if got.Cmp(powLimit) != 0 {
		t.Fatalf("extreme positive (600->60): got %x, want powLimit", got)
	}
	gotDiv := CalcAsertTarget(anchor, 60, 600, 1<<50, 0, halfLife, powLimit)
	wantDiv := new(big.Int).Quo(powLimit, big.NewInt(10))
	if gotDiv.Cmp(wantDiv) != 0 {
		t.Fatalf("extreme positive (60->600): got %x, want %x", gotDiv, wantDiv)
	}

	// Extreme negative tDelta (shifts << -257): clamps to 1.
	gotNeg := CalcAsertTarget(anchor, 600, 600, -(1 << 50), 0, halfLife, powLimit)
	if gotNeg.Cmp(big.NewInt(1)) != 0 {
		t.Fatalf("extreme negative: got %v, want 1", gotNeg)
	}
}

// TestCalcAsertTargetBadArguments ensures CalcAsertTarget returns powLimit,
// rather than dividing by zero, when an interval, the half-life or the anchor
// target isn't positive.
func TestCalcAsertTargetBadArguments(t *testing.T) {
	powLimit := chaincfg.MainNetParams.PowLimit
	anchor := new(big.Int).Rsh(powLimit, 10)
	const halfLife = int64(2 * 24 * 3600)
	tests := []struct {
		name                         string
		anchor                       *big.Int
		anchorInterval, nextInterval int64
		halfLife                     int64
	}{
		{"zero anchor interval", anchor, 0, 600, halfLife},
		{"zero next interval", anchor, 600, 0, halfLife},
		{"negative interval", anchor, -60, 600, halfLife},
		{"zero half-life", anchor, 600, 600, 0},
		{"zero anchor target", new(big.Int), 600, 600, halfLife},
		{"nil anchor target", nil, 600, 600, halfLife},
	}
	for _, test := range tests {
		got := CalcAsertTarget(test.anchor, test.anchorInterval,
			test.nextInterval, 600, 0, test.halfLife, powLimit)
		if got.Cmp(powLimit) != 0 {
			t.Errorf("%s: got %x, want powLimit", test.name, got)
		}
		if got == powLimit {
			t.Errorf("%s: returned powLimit itself, not a copy", test.name)
		}
	}
}
