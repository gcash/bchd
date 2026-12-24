// Copyright (c) 2026 The bchd developers
// Use of this source code is governed by an ISC
// license that can be found in the LICENSE file.

package blockchain

import (
	"bytes"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gcash/bchd/chaincfg"
	"github.com/gcash/bchd/wire"
)

// TestChipnetActivationHeaders runs chipnet's own headers around its upgrade to
// 1-minute blocks through the header checks and pins its activation block, the
// ticks on each side of it and the bits of the first 60-tick blocks.
func TestChipnetActivationHeaders(t *testing.T) {
	const firstHeight, numHeaders = 332430, 41
	data, err := os.ReadFile(filepath.Join("testdata",
		"chipnet_headers_332430_332470.txt"))
	if err != nil {
		t.Fatal(err)
	}
	var headers []wire.BlockHeader
	for _, line := range strings.Split(string(data), "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		raw, err := hex.DecodeString(line)
		if err != nil || len(raw) != wire.MaxBlockHeaderPayload {
			t.Fatalf("bad header %q: %v", line, err)
		}
		var header wire.BlockHeader
		if err := header.Deserialize(bytes.NewReader(raw)); err != nil {
			t.Fatal(err)
		}
		headers = append(headers, header)
	}
	if len(headers) != numHeaders {
		t.Fatalf("%d headers, want %d", len(headers), numHeaders)
	}

	// TestMain turns the upgrade off.  The chaincfg tests pin that this is
	// chipnet's activation time.
	params := chaincfg.ChipNetParams
	params.Upgrade2027ActivationTime = 1794744000
	chain := newFakeChain(&params)
	chain.timeSource = &fixedTimeSource{headers[numHeaders-1].Timestamp}

	// The first header stands on a chain of 600-tick blocks that the test
	// doesn't have.
	node := newBlockNode(&headers[0], nil, params.Upgrade2027ActivationTime)
	node.height = firstHeight
	node.ticks = firstHeight * 600

	nodes := map[int32]*blockNode{node.height: node}
	for i := 1; i < numHeaders; i++ {
		header := &headers[i]
		if header.PrevBlock != node.hash {
			t.Fatalf("header %d does not follow the last one",
				node.height+1)
		}
		err := checkBlockHeaderSanity(header, params.PowLimit, nil, BFNone)
		if err != nil {
			t.Fatalf("header %d: %v", node.height+1, err)
		}

		// The median time past takes 11 blocks.
		if i >= medianTimeBlocks {
			err := chain.checkBlockHeaderContext(header, node, BFNone)
			if err != nil {
				t.Fatalf("header %d: %v", node.height+1, err)
			}
		}
		node = newBlockNode(header, node, params.Upgrade2027ActivationTime)
		nodes[node.height] = node
	}

	// The median time past of block 332450 is 1794744504, the first at or
	// after the activation time, 1794744000.  It ends 332450*600 =
	// 199470000 ticks, and each block after it adds 60.
	//
	// Block 332451 came 160 seconds after its parent, more than two 60-tick
	// intervals but less than two of 600, so it has the minimum difficulty.
	// Block 332452 has the first target that is scaled to 60 ticks.
	tests := []struct {
		height       int32
		hash         string
		medianTime   int64
		ticks        int64
		nextInterval uint16
		bits         uint32
	}{
		{332449, "000000000000191d2bf64d546a6b8896eeeb7970335735b08ddb60274d59f4cd",
			1794743302, 199469400, 600, 0x1a1bdac4},
		{332450, "00000000000015fed5ba357ba4baa1f9a283e9446b6ebc12de63152421764051",
			1794744504, 199470000, 60, 0x1a1a55f5},
		{332451, "00000000000ecc7187034ddaa4327af300c23fd57bfd2557af6ca2392a022671",
			1794744756, 199470060, 60, 0x1d00ffff},
		{332452, "0000000000009fe7783d823df0c48677c553fa8ac0f2c590e1fa837ba01e7c74",
			1794745241, 199470120, 60, 0x1b00f080},
	}
	for _, test := range tests {
		n := nodes[test.height]
		if n.hash.String() != test.hash ||
			n.pastMedianTime() != test.medianTime ||
			n.ticks != test.ticks ||
			n.nextInterval != test.nextInterval || n.bits != test.bits {

			t.Errorf("block %d: hash %s, median time %d, ticks %d, "+
				"next interval %d, bits %08x, want %+v",
				test.height, n.hash, n.pastMedianTime(), n.ticks,
				n.nextInterval, n.bits, test)
		}
	}
	activation := chain.upgrade2027ActivationNode(node)
	if activation != nodes[332450] {
		t.Errorf("activation block %v, want block 332450", activation)
	}
	// 199470000 + 20*60.
	if node.ticks != 199471200 {
		t.Errorf("block %d at tick %d, want 199471200", node.height,
			node.ticks)
	}
}
