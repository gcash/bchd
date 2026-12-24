// Copyright (c) 2026 The bchd developers
// Use of this source code is governed by an ISC
// license that can be found in the LICENSE file.

// Package upgradestatus gives the status of the next scheduled network upgrade
// for the JSON-RPC getblockchaininfo and its bchrpc method.
package upgradestatus

import (
	"fmt"

	"github.com/gcash/bchd/blockchain"
	"github.com/gcash/bchd/chaincfg"
	"github.com/gcash/bchd/chaincfg/chainhash"
)

// Block is a block at the upgrade's activation.
type Block struct {
	Height int32
	Hash   chainhash.Hash
}

// Status is the status of the upgrade to 1-minute blocks.
type Status struct {
	Name string

	// MempoolActivated is whether the upgrade applies to the block after
	// the tip, and MempoolActivationMTP the median time past at which it
	// activates.
	MempoolActivated     bool
	MempoolActivationMTP uint64

	// PreActivation is the last 600-tick block of the main chain and
	// PostActivation the first 60-tick one, nil until they exist.
	PreActivation  *Block
	PostActivation *Block
}

// netNames maps the networks whose upgrade names differ from their parameter
// names to the names other nodes give them.
var netNames = map[string]string{
	chaincfg.TestNet3Params.Name:      "testnet",
	chaincfg.TestNet4Params.Name:      "test4net",
	chaincfg.RegressionNetParams.Name: "regtestnet",
}

// netName returns the network name in the name of the upgrade.
func netName(params *chaincfg.Params) string {
	if name, ok := netNames[params.Name]; ok {
		return name
	}
	return params.Name
}

// Upgrade2027 returns the status of the upgrade to 1-minute blocks on the chain
// that ends at the tip of best.
func Upgrade2027(chain *blockchain.BlockChain, params *chaincfg.Params,
	best *blockchain.BestState) *Status {

	status := &Status{
		Name:                 fmt.Sprintf("May 2027 Upgrade (%s)", netName(params)),
		MempoolActivated:     best.Upgrade2027Active,
		MempoolActivationMTP: chain.Upgrade2027ActivationTime(),
	}
	if !best.Upgrade2027Active {
		return status
	}
	height, preHash, postHash := chain.Upgrade2027ActivationBlocks(&best.Hash)
	if preHash == nil {
		return status
	}
	status.PreActivation = &Block{Height: height, Hash: *preHash}
	if postHash != nil {
		status.PostActivation = &Block{Height: height + 1, Hash: *postHash}
	}
	return status
}
