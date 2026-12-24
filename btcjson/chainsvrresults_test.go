// Copyright (c) 2014 The btcsuite developers
// Use of this source code is governed by an ISC
// license that can be found in the LICENSE file.

package btcjson_test

import (
	"encoding/json"
	"testing"

	"github.com/gcash/bchd/btcjson"
)

// TestChainSvrCustomResults ensures any results that have custom marshalling
// work as inteded.
// and unmarshal code of results are as expected.
func TestChainSvrCustomResults(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		result   interface{}
		expected string
	}{
		{
			name: "custom vin marshal with coinbase",
			result: &btcjson.Vin{
				Coinbase: "021234",
				Sequence: 4294967295,
			},
			expected: `{"coinbase":"021234","sequence":4294967295}`,
		},
		{
			name: "custom vin marshal without coinbase",
			result: &btcjson.Vin{
				Txid: "123",
				Vout: 1,
				ScriptSig: &btcjson.ScriptSig{
					Asm: "0",
					Hex: "00",
				},
				Sequence: 4294967295,
			},
			expected: `{"txid":"123","vout":1,"scriptSig":{"asm":"0","hex":"00"},"sequence":4294967295}`,
		},
		{
			name: "custom vin marshal with prevout",
			result: &btcjson.Vin{
				Txid: "123",
				Vout: 1,
				ScriptSig: &btcjson.ScriptSig{
					Asm: "0",
					Hex: "00",
				},
				PrevOut: &btcjson.GetBlockPrevOutResult{
					Generated: true,
					Height:    100,
					Value:     50,
					ScriptPubKey: btcjson.PrevOutScriptPubKeyResult{
						Asm:  "1",
						Hex:  "51",
						Type: "nonstandard",
					},
				},
				Sequence: 4294967295,
			},
			expected: `{"txid":"123","vout":1,"scriptSig":{"asm":"0","hex":"00"},"prevout":{"generated":true,"height":100,"value":50,"scriptPubKey":{"asm":"1","hex":"51","type":"nonstandard"}},"sequence":4294967295}`,
		},
		{
			// The getrawtransaction verbosity 2 form of BCHN, a zero
			// value included.
			name: "custom vin marshal with spent output inline",
			result: &btcjson.Vin{
				Txid: "123",
				Vout: 1,
				ScriptSig: &btcjson.ScriptSig{
					Asm: "0",
					Hex: "00",
				},
				Value: new(float64),
				ScriptPubKey: &btcjson.PrevOutScriptPubKeyResult{
					Asm:  "1",
					Hex:  "51",
					Type: "nonstandard",
				},
				TokenData: &btcjson.TokenDataResult{
					Category: "ab",
					Amount:   "5",
				},
				Sequence: 4294967295,
			},
			expected: `{"txid":"123","vout":1,"scriptSig":{"asm":"0","hex":"00"},"value":0,"scriptPubKey":{"asm":"1","hex":"51","type":"nonstandard"},"tokenData":{"category":"ab","amount":"5"},"sequence":4294967295}`,
		},
		{
			name: "txrawresult marshal with block not in the main chain",
			result: &btcjson.TxRawResult{
				Txid:          "123",
				Vin:           []btcjson.Vin{},
				Vout:          []btcjson.Vout{},
				BlockHash:     "456",
				InActiveChain: btcjson.Bool(false),
			},
			expected: `{"txid":"123","version":0,"locktime":0,"vin":[],"vout":[],"blockhash":"456","in_active_chain":false}`,
		},
		{
			name: "txrawresult marshal with zero fee",
			result: &btcjson.TxRawResult{
				Txid: "123",
				Vin:  []btcjson.Vin{},
				Vout: []btcjson.Vout{},
				Fee:  new(float64),
			},
			expected: `{"txid":"123","version":0,"locktime":0,"vin":[],"vout":[],"fee":0}`,
		},
		{
			name: "getrawmempool and getmempoolentry entry",
			result: &btcjson.GetRawMempoolVerboseResult{
				Fees:    btcjson.MempoolFeesResult{Base: 0.0001, Modified: 0.0001},
				Size:    200,
				Fee:     0.0001,
				Time:    1700000000,
				Height:  100,
				Depends: []string{"12"},
				SpentBy: []string{"34", "56"},
			},
			expected: `{"fees":{"base":0.0001,"modified":0.0001},"size":200,"fee":0.0001,"time":1700000000,"height":100,"startingpriority":0,"currentpriority":0,"depends":["12"],"spentby":["34","56"]}`,
		},
		{
			name: "getmempoolinfo",
			result: &btcjson.GetMempoolInfoResult{
				Loaded:             true,
				Size:               2,
				Bytes:              400,
				MempoolMinFee:      0.00001,
				MinRelayTxFee:      0.00001,
				PermitBareMultisig: true,
				MaxDataCarrierSize: 223,
				TotalFee:           0.0002,
			},
			expected: `{"loaded":true,"size":2,"bytes":400,"mempoolminfee":0.00001,"minrelaytxfee":0.00001,"permitbaremultisig":true,"maxdatacarriersize":223,"total_fee":0.0002}`,
		},
		{
			name: "custom vinprevout marshal with coinbase",
			result: &btcjson.VinPrevOut{
				Coinbase: "021234",
				Sequence: 4294967295,
			},
			expected: `{"coinbase":"021234","sequence":4294967295}`,
		},
		{
			name: "custom vinprevout marshal without coinbase",
			result: &btcjson.VinPrevOut{
				Txid: "123",
				Vout: 1,
				ScriptSig: &btcjson.ScriptSig{
					Asm: "0",
					Hex: "00",
				},
				PrevOut: &btcjson.PrevOut{
					Addresses: []string{"addr1"},
					Value:     0,
				},
				Sequence: 4294967295,
			},
			expected: `{"txid":"123","vout":1,"scriptSig":{"asm":"0","hex":"00"},"prevOut":{"addresses":["addr1"],"value":0},"sequence":4294967295}`,
		},
		{
			name: "getchaintips",
			result: []btcjson.GetChainTipsResult{
				{
					Height: 2,
					Ticks:  1200,
					Hash:   "0f9188f13cb7b2c71f2a335e3a4fc328bf5beb436012afca590b1a11466e2206",
					Status: "active",
				},
				{
					Height:         2,
					Ticks:          1200,
					Hash:           "1f9188f13cb7b2c71f2a335e3a4fc328bf5beb436012afca590b1a11466e2206",
					BranchLen:      1,
					BranchLenTicks: 600,
					Status:         "valid-fork",
				},
			},
			expected: `[{"height":2,"ticks":1200,"hash":"0f9188f13cb7b2c71f2a335e3a4fc328bf5beb436012afca590b1a11466e2206","branchlen":0,"branchlen_ticks":0,"status":"active"},` +
				`{"height":2,"ticks":1200,"hash":"1f9188f13cb7b2c71f2a335e3a4fc328bf5beb436012afca590b1a11466e2206","branchlen":1,"branchlen_ticks":600,"status":"valid-fork"}]`,
		},
		{
			name: "testmempoolaccept allowed",
			result: &btcjson.TestMempoolAcceptResult{
				Txid:    "123",
				Allowed: true,
				Size:    191,
				Vsize:   191,
				Fees: &btcjson.TestMempoolAcceptFees{
					Base:             0.00000191,
					EffectiveFeeRate: 0.00001,
				},
			},
			expected: `{"txid":"123","allowed":true,"size":191,"vsize":191,"fees":{"base":0.00000191,"effective-feerate":0.00001}}`,
		},
		{
			name: "testmempoolaccept rejected",
			result: &btcjson.TestMempoolAcceptResult{
				Txid:          "123",
				RejectReason:  "256: absurdly-high-fee",
				RejectDetails: "absurdly-high-fee, 20000000 > 10000000",
			},
			expected: `{"txid":"123","allowed":false,"reject-reason":"256: absurdly-high-fee","reject-details":"absurdly-high-fee, 20000000 \u003e 10000000"}`,
		},
		{
			name: "validateaddress token-aware",
			result: &btcjson.ValidateAddressChainResult{
				IsValid:      true,
				Address:      "zr7fzmep8g7h7ymfxy74lgc0v950j3r295z4y4gq0v",
				ScriptPubKey: "76a914fc916f213a3d7f1369313d5fa30f6168f9446a2d88ac",
				IsScript:     btcjson.Bool(false),
				IsTokenAware: btcjson.Bool(true),
			},
			expected: `{"isvalid":true,"address":"zr7fzmep8g7h7ymfxy74lgc0v950j3r295z4y4gq0v","scriptPubKey":"76a914fc916f213a3d7f1369313d5fa30f6168f9446a2d88ac","isscript":false,"istokenaware":true}`,
		},
		{
			name: "validateaddress not token-aware",
			result: &btcjson.ValidateAddressChainResult{
				IsValid:      true,
				Address:      "qr7fzmep8g7h7ymfxy74lgc0v950j3r2959lhtxxsl",
				IsTokenAware: btcjson.Bool(false),
			},
			expected: `{"isvalid":true,"address":"qr7fzmep8g7h7ymfxy74lgc0v950j3r2959lhtxxsl","istokenaware":false}`,
		},
		{
			name:     "validateaddress invalid",
			result:   &btcjson.ValidateAddressChainResult{},
			expected: `{"isvalid":false}`,
		},
		{
			name: "getindexinfo",
			result: map[string]btcjson.GetIndexInfoResult{
				"txindex":   {Synced: true, BestBlockHeight: 812345, BestBlockTicks: 487407000},
				"bcmrindex": {Synced: false, BestBlockHeight: 0, BestBlockTicks: 0},
			},
			expected: `{"bcmrindex":{"synced":false,"best_block_height":0,"best_block_ticks":0},"txindex":{"synced":true,"best_block_height":812345,"best_block_ticks":487407000}}`,
		},
		{
			name:     "getindexinfo without indexes",
			result:   map[string]btcjson.GetIndexInfoResult{},
			expected: `{}`,
		},
		{
			name: "getblockstats",
			result: &btcjson.GetBlockStatsResult{
				AvgFee:             0.00002,
				AvgFeeRate:         0.0000002,
				AvgTxSize:          98,
				BlockHash:          "123",
				FeeRatePercentiles: []float64{0.0000001, 0.0000001, 0.00000029, 0.00000029, 0.00000029},
				Height:             103,
				Ticks:              61800,
				Ins:                3,
				MaxFee:             0.00003,
				MaxFeeRate:         0.00000029,
				MaxTxSize:          102,
				MedianFee:          0.00002,
				MedianTime:         1700000000,
				MedianTxSize:       98,
				MinFee:             0.00001,
				MinFeeRate:         0.0000001,
				MinTxSize:          95,
				Outs:               4,
				Subsidy:            50,
				Time:               1700000600,
				TargetTime:         600,
				NextTargetTime:     600,
				TotalOut:           149.99996,
				TotalSize:          197,
				TotalFee:           0.00004,
				Txs:                3,
				UTXOIncrease:       1,
				UTXOSizeIncrease:   75,
			},
			expected: `{"avgfee":0.00002,"avgfeerate":2e-7,"avgtxsize":98,` +
				`"blockhash":"123","feerate_percentiles":[1e-7,1e-7,2.9e-7,2.9e-7,2.9e-7],` +
				`"height":103,"ticks":61800,"ins":3,"maxfee":0.00003,"maxfeerate":2.9e-7,` +
				`"maxtxsize":102,"medianfee":0.00002,"mediantime":1700000000,` +
				`"mediantxsize":98,"minfee":0.00001,"minfeerate":1e-7,` +
				`"mintxsize":95,"outs":4,"subsidy":50,"time":1700000600,` +
				`"target_time":600,"next_target_time":600,` +
				`"total_out":149.99996,"total_size":197,"totalfee":0.00004,` +
				`"txs":3,"utxo_increase":1,"utxo_size_inc":75}`,
		},
		{
			name:   "upgrade status before activation",
			result: &btcjson.UpgradeStatus{Name: "May 2027 Upgrade (mainnet)", MempoolActivationMTP: 1810382400},
			expected: `{"name":"May 2027 Upgrade (mainnet)","mempool_activated":false,` +
				`"mempool_activation_mtp":1810382400,"block_preactivation_height":null,` +
				`"block_preactivation_hash":null,"block_postactivation_height":null,` +
				`"block_postactivation_hash":null,"software_expiration_time":null}`,
		},
		{
			name: "upgrade status after activation",
			result: &btcjson.UpgradeStatus{
				Name:                      "May 2027 Upgrade (chipnet)",
				MempoolActivated:          true,
				MempoolActivationMTP:      1792065600,
				BlockPreActivationHeight:  btcjson.Int32(327988),
				BlockPreActivationHash:    btcjson.String("aa"),
				BlockPostActivationHeight: btcjson.Int32(327989),
				BlockPostActivationHash:   btcjson.String("bb"),
			},
			expected: `{"name":"May 2027 Upgrade (chipnet)","mempool_activated":true,` +
				`"mempool_activation_mtp":1792065600,"block_preactivation_height":327988,` +
				`"block_preactivation_hash":"aa","block_postactivation_height":327989,` +
				`"block_postactivation_hash":"bb","software_expiration_time":null}`,
		},
		{
			name: "getblockheader tick fields",
			result: &btcjson.GetBlockHeaderVerboseResult{
				Confirmations:      2,
				ConfirmationsTicks: 120,
				Height:             3,
				Ticks:              1260,
				TargetTime:         60,
				NextTargetTime:     60,
			},
			expected: `{"hash":"","confirmations":2,"confirmations_ticks":120,` +
				`"height":3,"ticks":1260,"version":0,"versionHex":"",` +
				`"merkleroot":"","time":0,"mediantime":0,"nonce":0,"bits":"","difficulty":0,` +
				`"chainwork":"","nTx":0,"target_time":60,"next_target_time":60}`,
		},
		{
			name:     "getrawtransaction from the mempool has no confirmations_ticks",
			result:   &btcjson.TxRawResult{Txid: "11"},
			expected: `{"txid":"11","version":0,"locktime":0,"vin":null,"vout":null}`,
		},
		{
			name:     "getrawtransaction confirmations_ticks",
			result:   &btcjson.TxRawResult{Txid: "11", Confirmations: 1, ConfirmationsTicks: 600},
			expected: `{"txid":"11","version":0,"locktime":0,"vin":null,"vout":null,"confirmations":1,"confirmations_ticks":600}`,
		},
	}

	t.Logf("Running %d tests", len(tests))
	for i, test := range tests {
		marshalled, err := json.Marshal(test.result)
		if err != nil {
			t.Errorf("Test #%d (%s) unexpected error: %v", i,
				test.name, err)
			continue
		}
		if string(marshalled) != test.expected {
			t.Errorf("Test #%d (%s) unexpected marhsalled data - "+
				"got %s, want %s", i, test.name, marshalled,
				test.expected)
			continue
		}
	}
}

// TestTokenDataResults ensures the CashTokens data of transaction outputs
// marshals in the format used by Bitcoin Cash Node, and that results for
// outputs without a token marshal exactly as they did before the field was
// added.
func TestTokenDataResults(t *testing.T) {
	t.Parallel()

	const category = "1234567890000000000000000000000000000000000000000000000987654321"
	scriptPubKey := btcjson.ScriptPubKeyResult{
		Asm:       "OP_DUP OP_HASH160 ea132286328cfc819457b9dec386c4b5c84faa5c OP_EQUALVERIFY OP_CHECKSIG",
		Hex:       "76a914ea132286328cfc819457b9dec386c4b5c84faa5c88ac",
		ReqSigs:   1,
		Type:      "pubkeyhash",
		Addresses: []string{"addr1"},
	}
	const scriptPubKeyJSON = `{"asm":"OP_DUP OP_HASH160 ea132286328cfc819457b9dec386c4b5c84faa5c OP_EQUALVERIFY OP_CHECKSIG",` +
		`"hex":"76a914ea132286328cfc819457b9dec386c4b5c84faa5c88ac","reqSigs":1,"type":"pubkeyhash",` +
		`"addresses":["addr1"]}`

	tests := []struct {
		name     string
		result   interface{}
		expected string
	}{
		{
			name: "vout without token",
			result: &btcjson.Vout{
				Value:        0.0001,
				N:            1,
				ScriptPubKey: scriptPubKey,
			},
			expected: `{"value":0.0001,"n":1,"scriptPubKey":` + scriptPubKeyJSON + `}`,
		},
		{
			name: "vout with fungible tokens only",
			result: &btcjson.Vout{
				Value:        0.00001,
				N:            0,
				ScriptPubKey: scriptPubKey,
				TokenData: &btcjson.TokenDataResult{
					Category: category,
					Amount:   "9223372036854775807",
				},
			},
			expected: `{"value":0.00001,"n":0,"scriptPubKey":` + scriptPubKeyJSON +
				`,"tokenData":{"category":"` + category + `","amount":"9223372036854775807"}}`,
		},
		{
			name: "vout with non-fungible token only",
			result: &btcjson.Vout{
				Value:        0.00001,
				N:            0,
				ScriptPubKey: scriptPubKey,
				TokenData: &btcjson.TokenDataResult{
					Category: category,
					Amount:   "0",
					NFT: &btcjson.NFTResult{
						Capability: "minting",
						Commitment: "",
					},
				},
			},
			expected: `{"value":0.00001,"n":0,"scriptPubKey":` + scriptPubKeyJSON +
				`,"tokenData":{"category":"` + category + `","amount":"0",` +
				`"nft":{"capability":"minting","commitment":""}}}`,
		},
		{
			name: "gettxout without token",
			result: &btcjson.GetTxOutResult{
				BestBlock:          "000000000000000000000000000000000000000000000000000000000000abcd",
				Confirmations:      6,
				ConfirmationsTicks: 3600,
				Value:              0.0001,
				ScriptPubKey:       scriptPubKey,
				Coinbase:           false,
			},
			expected: `{"bestblock":"000000000000000000000000000000000000000000000000000000000000abcd",` +
				`"confirmations":6,"confirmations_ticks":3600,"value":0.0001,"scriptPubKey":` + scriptPubKeyJSON +
				`,"coinbase":false}`,
		},
		{
			name: "gettxout with fungible and non-fungible tokens",
			result: &btcjson.GetTxOutResult{
				BestBlock:     "000000000000000000000000000000000000000000000000000000000000abcd",
				Confirmations: 6,
				Value:         0.0001,
				ScriptPubKey:  scriptPubKey,
				TokenData: &btcjson.TokenDataResult{
					Category: category,
					Amount:   "252",
					NFT: &btcjson.NFTResult{
						Capability: "none",
						Commitment: "cc",
					},
				},
				Coinbase: false,
			},
			expected: `{"bestblock":"000000000000000000000000000000000000000000000000000000000000abcd",` +
				`"confirmations":6,"confirmations_ticks":0,"value":0.0001,"scriptPubKey":` + scriptPubKeyJSON +
				`,"tokenData":{"category":"` + category + `","amount":"252",` +
				`"nft":{"capability":"none","commitment":"cc"}},"coinbase":false}`,
		},
		{
			name: "prevout with token",
			result: &btcjson.PrevOut{
				Addresses: []string{"addr1"},
				Value:     0.00001,
				TokenData: &btcjson.TokenDataResult{
					Category: category,
					Amount:   "1",
				},
			},
			expected: `{"addresses":["addr1"],"value":0.00001,"tokenData":` +
				`{"category":"` + category + `","amount":"1"}}`,
		},
	}

	for _, test := range tests {
		marshalled, err := json.Marshal(test.result)
		if err != nil {
			t.Errorf("%s: unexpected error: %v", test.name, err)
			continue
		}
		if string(marshalled) != test.expected {
			t.Errorf("%s: unexpected marshalled data - got %s, "+
				"want %s", test.name, marshalled, test.expected)
		}
	}
}

// TestBlockIndexFieldResults ensures the getblock and getblockheader results
// marshal the mediantime, chainwork and nTx fields where Bitcoin Cash Node
// puts them, and that the getblockchaininfo result always has its
// verificationprogress, which Bitcoin Cash Node gives even when it is 0, and
// its chainwork after initialblockdownload, as there.
func TestBlockIndexFieldResults(t *testing.T) {
	t.Parallel()

	const work = "00000000000000000000000000000000000000000000000000000000000000ce"
	tests := []struct {
		name     string
		result   interface{}
		expected string
	}{
		{
			name: "getblockheader",
			result: &btcjson.GetBlockHeaderVerboseResult{
				Hash:          "h",
				Confirmations: 1,
				Height:        102,
				Version:       4,
				VersionHex:    "00000004",
				MerkleRoot:    "m",
				Time:          1700000000,
				MedianTime:    1699997000,
				Nonce:         7,
				Bits:          "207fffff",
				Difficulty:    1,
				ChainWork:     work,
				NTx:           2,
				PreviousHash:  "p",
			},
			expected: `{"hash":"h","confirmations":1,"confirmations_ticks":0,"height":102,"ticks":0,"version":4,` +
				`"versionHex":"00000004","merkleroot":"m","time":1700000000,` +
				`"mediantime":1699997000,"nonce":7,"bits":"207fffff",` +
				`"difficulty":1,"chainwork":"` + work + `","nTx":2,` +
				`"target_time":0,"next_target_time":0,"previousblockhash":"p"}`,
		},
		{
			name: "getblock verbosity 1",
			result: &btcjson.GetBlockVerboseResult{
				Hash:          "h",
				Confirmations: 1,
				Size:          285,
				Height:        102,
				Version:       4,
				VersionHex:    "00000004",
				MerkleRoot:    "m",
				Tx:            []string{"a", "b"},
				Time:          1700000000,
				MedianTime:    1699997000,
				Nonce:         7,
				Bits:          "207fffff",
				Difficulty:    1,
				ChainWork:     work,
				NTx:           2,
				PreviousHash:  "p",
			},
			expected: `{"hash":"h","confirmations":1,"confirmations_ticks":0,"strippedsize":0,"size":285,` +
				`"height":102,"ticks":0,"version":4,"versionHex":"00000004",` +
				`"merkleroot":"m","tx":["a","b"],"time":1700000000,` +
				`"mediantime":1699997000,"nonce":7,"bits":"207fffff",` +
				`"difficulty":1,"chainwork":"` + work + `","nTx":2,` +
				`"target_time":0,"next_target_time":0,"previousblockhash":"p"}`,
		},
		{
			name: "getblock verbosity 3",
			result: &btcjson.GetBlockVerboseTxResult{
				Hash:          "h",
				Confirmations: 1,
				Size:          285,
				Height:        102,
				Version:       4,
				VersionHex:    "00000004",
				MerkleRoot:    "m",
				Time:          1700000000,
				MedianTime:    1699997000,
				Nonce:         7,
				Bits:          "207fffff",
				Difficulty:    1,
				ChainWork:     work,
				NTx:           2,
				PreviousHash:  "p",
				NextHash:      "n",
			},
			expected: `{"hash":"h","confirmations":1,"confirmations_ticks":0,"strippedsize":0,"size":285,` +
				`"height":102,"ticks":0,"version":4,"versionHex":"00000004",` +
				`"merkleroot":"m","time":1700000000,"mediantime":1699997000,` +
				`"nonce":7,"bits":"207fffff","difficulty":1,` +
				`"chainwork":"` + work + `","nTx":2,` +
				`"target_time":0,"next_target_time":0,"previousblockhash":"p","nextblockhash":"n"}`,
		},
		{
			name: "getblockchaininfo",
			result: &btcjson.GetBlockChainInfoResult{
				Chain:         "regtest",
				BestBlockHash: "h",
				Difficulty:    1,
				MedianTime:    1231006505,
				ChainWork:     work,
			},
			expected: `{"chain":"regtest","blocks":0,"blocks_ticks":0,"headers":0,"headers_ticks":0,` +
				`"bestblockhash":"h","difficulty":1,"target_time":0,"next_target_time":0,"mediantime":1231006505,` +
				`"verificationprogress":0,"initialblockdownload":false,` +
				`"chainwork":"` + work + `","pruned":false,` +
				`"softforks":null,"bip9_softforks":null}`,
		},
	}

	for _, test := range tests {
		marshalled, err := json.Marshal(test.result)
		if err != nil {
			t.Errorf("%s: unexpected error: %v", test.name, err)
			continue
		}
		if string(marshalled) != test.expected {
			t.Errorf("%s: unexpected marshalled data - got %s, "+
				"want %s", test.name, marshalled, test.expected)
		}
	}
}
