// Copyright (c) 2026 The bchd developers
// Use of this source code is governed by an ISC
// license that can be found in the LICENSE file.

package main

import (
	"testing"

	"github.com/gcash/bchd/btcjson"
	"github.com/gcash/bchd/chaincfg"
	"github.com/gcash/bchd/wire"
)

// TestParkBlockRPCs ensures parkblock and unparkblock are for admins only and
// give the errors finalizeblock gives.
func TestParkBlockRPCs(t *testing.T) {
	for _, method := range []string{"parkblock", "unparkblock"} {
		if _, limited := rpcLimited[method]; limited {
			t.Errorf("%s is open to limited users", method)
		}
	}

	chain, _ := newRPCTestChain(t)
	s := &rpcServer{cfg: rpcserverConfig{Chain: chain}}
	genesis := chaincfg.RegressionNetParams.GenesisHash.String()
	unknown := "00000000000000000000000000000000000000000000000000000000000000ff"

	_, err := handleParkBlock(s, btcjson.NewParkBlockCmd("zz"), nil)
	wantRPCCode(t, err, btcjson.ErrRPCDecodeHexString)
	_, err = handleUnparkBlock(s, btcjson.NewUnparkBlockCmd("zz"), nil)
	wantRPCCode(t, err, btcjson.ErrRPCDecodeHexString)
	_, err = handleParkBlock(s, btcjson.NewParkBlockCmd(unknown), nil)
	wantRPCCode(t, err, btcjson.ErrRPCBlockNotFound)
	_, err = handleUnparkBlock(s, btcjson.NewUnparkBlockCmd(unknown), nil)
	wantRPCCode(t, err, btcjson.ErrRPCBlockNotFound)

	// The genesis block can't be parked, and unparking a block that is
	// not parked is not an error.
	_, err = handleParkBlock(s, btcjson.NewParkBlockCmd(genesis), nil)
	wantRPCCode(t, err, btcjson.ErrRPCDatabase)
	if _, err := handleUnparkBlock(s, btcjson.NewUnparkBlockCmd(genesis), nil); err != nil {
		t.Fatalf("unparkblock of a block that is not parked: %v", err)
	}
}

// TestParkKeptHeaderRPCs ensures parkblock and unparkblock take a block whose
// header the node keeps but whose block it doesn't have, as getchaintips lists
// it, and that parking it leaves the block it builds on in the main chain.
func TestParkKeptHeaderRPCs(t *testing.T) {
	quietRPCLog(t)
	chain := newTestChain(t)
	s := &rpcServer{cfg: rpcserverConfig{Chain: chain}}
	tip := mineTestBlock(t, chain, nil)
	next := solvedBlock(t, chain, 0, nil)
	header := next.MsgBlock().Header
	if _, _, err := chain.ProcessBlockHeaders([]*wire.BlockHeader{&header},
		1); err != nil {

		t.Fatal(err)
	}
	hash := next.Hash().String()
	checkStatus := func(want string) {
		t.Helper()
		res, err := handleGetChainTips(s, btcjson.NewGetChainTipsCmd(), nil)
		if err != nil {
			t.Fatal(err)
		}
		tips := res.([]btcjson.GetChainTipsResult)
		if len(tips) != 2 || tips[0].Hash != hash ||
			tips[0].Status != want || tips[1].Hash != tip.Hash().String() ||
			tips[1].Status != "active" {

			t.Fatalf("tips %+v, want %s %s on the active tip", tips, want,
				hash)
		}
	}

	checkStatus("headers-only")
	if _, err := handleParkBlock(s, btcjson.NewParkBlockCmd(hash), nil); err != nil {
		t.Fatalf("parkblock of a kept header: %v", err)
	}
	checkStatus("parked")
	if _, err := handleUnparkBlock(s, btcjson.NewUnparkBlockCmd(hash), nil); err != nil {
		t.Fatalf("unparkblock of a kept header: %v", err)
	}
	checkStatus("headers-only")
}
