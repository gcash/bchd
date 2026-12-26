// Copyright (c) 2014 The btcsuite developers
// Use of this source code is governed by an ISC
// license that can be found in the LICENSE file.

package btcjson_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"testing"

	"github.com/gcash/bchd/btcjson"
	"github.com/gcash/bchd/wire"
)

// TestChainSvrCmds tests all of the chain server commands marshal and unmarshal
// into valid results include handling of optional fields being omitted in the
// marshalled command, while optional fields with defaults have the default
// assigned on unmarshalled commands.
func TestChainSvrCmds(t *testing.T) {
	t.Parallel()

	testID := int(1)
	tests := []struct {
		name         string
		newCmd       func() (interface{}, error)
		staticCmd    func() interface{}
		marshalled   string
		unmarshalled interface{}
	}{
		{
			name: "addnode",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("addnode", "127.0.0.1", btcjson.ANRemove)
			},
			staticCmd: func() interface{} {
				return btcjson.NewAddNodeCmd("127.0.0.1", btcjson.ANRemove)
			},
			marshalled:   `{"jsonrpc":"1.0","method":"addnode","params":["127.0.0.1","remove"],"id":1}`,
			unmarshalled: &btcjson.AddNodeCmd{Addr: "127.0.0.1", SubCmd: btcjson.ANRemove},
		},
		{
			name: "clearbanned",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("clearbanned")
			},
			staticCmd: func() interface{} {
				return btcjson.NewClearBannedCmd(nil, nil)
			},
			marshalled: `{"jsonrpc":"1.0","method":"clearbanned","params":[],"id":1}`,
			unmarshalled: &btcjson.ClearBannedCmd{
				Manual:    btcjson.Bool(true),
				Automatic: btcjson.Bool(true),
			},
		},
		{
			name: "clearbanned optional",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("clearbanned", false, true)
			},
			staticCmd: func() interface{} {
				return btcjson.NewClearBannedCmd(btcjson.Bool(false), btcjson.Bool(true))
			},
			marshalled: `{"jsonrpc":"1.0","method":"clearbanned","params":[false,true],"id":1}`,
			unmarshalled: &btcjson.ClearBannedCmd{
				Manual:    btcjson.Bool(false),
				Automatic: btcjson.Bool(true),
			},
		},
		{
			name: "clearbanned second only",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("clearbanned", true, false)
			},
			staticCmd: func() interface{} {
				return btcjson.NewClearBannedCmd(nil, btcjson.Bool(false))
			},
			marshalled: `{"jsonrpc":"1.0","method":"clearbanned","params":[true,false],"id":1}`,
			unmarshalled: &btcjson.ClearBannedCmd{
				Manual:    btcjson.Bool(true),
				Automatic: btcjson.Bool(false),
			},
		},
		{
			name: "listbanned",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("listbanned")
			},
			staticCmd: func() interface{} {
				return btcjson.NewListBannedCmd()
			},
			marshalled:   `{"jsonrpc":"1.0","method":"listbanned","params":[],"id":1}`,
			unmarshalled: &btcjson.ListBannedCmd{},
		},
		{
			name: "setban",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("setban", "192.168.0.0/24", btcjson.SBAdd)
			},
			staticCmd: func() interface{} {
				return btcjson.NewSetBanCmd("192.168.0.0/24", btcjson.SBAdd, nil, nil)
			},
			marshalled: `{"jsonrpc":"1.0","method":"setban","params":["192.168.0.0/24","add"],"id":1}`,
			unmarshalled: &btcjson.SetBanCmd{
				Subnet:   "192.168.0.0/24",
				Command:  btcjson.SBAdd,
				BanTime:  btcjson.Int64(0),
				Absolute: btcjson.Bool(false),
			},
		},
		{
			name: "setban optional",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("setban", "1.2.3.4", btcjson.SBRemove, 86400, true)
			},
			staticCmd: func() interface{} {
				return btcjson.NewSetBanCmd("1.2.3.4", btcjson.SBRemove, btcjson.Int64(86400), btcjson.Bool(true))
			},
			marshalled: `{"jsonrpc":"1.0","method":"setban","params":["1.2.3.4","remove",86400,true],"id":1}`,
			unmarshalled: &btcjson.SetBanCmd{
				Subnet:   "1.2.3.4",
				Command:  btcjson.SBRemove,
				BanTime:  btcjson.Int64(86400),
				Absolute: btcjson.Bool(true),
			},
		},
		{
			name: "createrawtransaction",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("createrawtransaction", `[{"txid":"123","vout":1}]`,
					`{"456":0.0123}`, `[]`)
			},
			staticCmd: func() interface{} {
				txInputs := []btcjson.TransactionInput{
					{Txid: "123", Vout: 1},
				}
				amounts := map[string]float64{"456": .0123}
				cashTokens := &[]btcjson.TransactionOutputCashToken{}
				return btcjson.NewCreateRawTransactionCmd(txInputs, amounts, cashTokens, nil)
			},
			marshalled: `{"jsonrpc":"1.0","method":"createrawtransaction","params":[[{"txid":"123","vout":1}],{"456":0.0123},[]],"id":1}`,
			unmarshalled: &btcjson.CreateRawTransactionCmd{
				Inputs:     []btcjson.TransactionInput{{Txid: "123", Vout: 1}},
				Amounts:    map[string]float64{"456": .0123},
				CashTokens: &[]btcjson.TransactionOutputCashToken{},
			},
		},
		{
			name: "createrawtransaction - no inputs",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("createrawtransaction", `[]`, `{"456":0.0123}`, `[]`)
			},
			staticCmd: func() interface{} {
				amounts := map[string]float64{"456": .0123}
				cashTokens := &[]btcjson.TransactionOutputCashToken{}
				return btcjson.NewCreateRawTransactionCmd(nil, amounts, cashTokens, nil)
			},
			marshalled: `{"jsonrpc":"1.0","method":"createrawtransaction","params":[[],{"456":0.0123},[]],"id":1}`,
			unmarshalled: &btcjson.CreateRawTransactionCmd{
				Inputs:     []btcjson.TransactionInput{},
				Amounts:    map[string]float64{"456": .0123},
				CashTokens: &[]btcjson.TransactionOutputCashToken{},
			},
		},
		{
			name: "createrawtransaction optional",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("createrawtransaction", `[{"txid":"123","vout":1}]`,
					`{"456":0.0123}`, `[]`, int64(12312333333))
			},
			staticCmd: func() interface{} {
				txInputs := []btcjson.TransactionInput{
					{Txid: "123", Vout: 1},
				}
				amounts := map[string]float64{"456": .0123}
				cashTokens := &[]btcjson.TransactionOutputCashToken{}
				return btcjson.NewCreateRawTransactionCmd(txInputs, amounts, cashTokens, btcjson.Int64(12312333333))
			},
			marshalled: `{"jsonrpc":"1.0","method":"createrawtransaction","params":[[{"txid":"123","vout":1}],{"456":0.0123},[],12312333333],"id":1}`,
			unmarshalled: &btcjson.CreateRawTransactionCmd{
				Inputs:     []btcjson.TransactionInput{{Txid: "123", Vout: 1}},
				Amounts:    map[string]float64{"456": .0123},
				CashTokens: &[]btcjson.TransactionOutputCashToken{},
				LockTime:   btcjson.Int64(12312333333),
			},
		},
		{
			name: "createrawtransaction cashtokens",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("createrawtransaction", `[]`,
					`{"456":0.0123}`, `[{"address":"456","category":"00",`+
						`"amount":5,"capability":"none","commitment":"ab"}]`)
			},
			staticCmd: func() interface{} {
				amounts := map[string]float64{"456": .0123}
				cashTokens := &[]btcjson.TransactionOutputCashToken{{
					Address: "456", Category: "00", Amount: 5,
					Capability: "none", Commitment: "ab",
				}}
				return btcjson.NewCreateRawTransactionCmd(nil, amounts, cashTokens, nil)
			},
			marshalled: `{"jsonrpc":"1.0","method":"createrawtransaction","params":[[],{"456":0.0123},[{"address":"456","category":"00","amount":5,"capability":"none","commitment":"ab"}]],"id":1}`,
			unmarshalled: &btcjson.CreateRawTransactionCmd{
				Inputs:  []btcjson.TransactionInput{},
				Amounts: map[string]float64{"456": .0123},
				CashTokens: &[]btcjson.TransactionOutputCashToken{{
					Address: "456", Category: "00", Amount: 5,
					Capability: "none", Commitment: "ab",
				}},
			},
		},

		{
			name: "decoderawtransaction",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("decoderawtransaction", "123")
			},
			staticCmd: func() interface{} {
				return btcjson.NewDecodeRawTransactionCmd("123")
			},
			marshalled:   `{"jsonrpc":"1.0","method":"decoderawtransaction","params":["123"],"id":1}`,
			unmarshalled: &btcjson.DecodeRawTransactionCmd{HexTx: "123"},
		},
		{
			name: "decodescript",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("decodescript", "00")
			},
			staticCmd: func() interface{} {
				return btcjson.NewDecodeScriptCmd("00")
			},
			marshalled:   `{"jsonrpc":"1.0","method":"decodescript","params":["00"],"id":1}`,
			unmarshalled: &btcjson.DecodeScriptCmd{HexScript: "00"},
		},
		{
			name: "getaddednodeinfo",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("getaddednodeinfo", true)
			},
			staticCmd: func() interface{} {
				return btcjson.NewGetAddedNodeInfoCmd(true, nil)
			},
			marshalled:   `{"jsonrpc":"1.0","method":"getaddednodeinfo","params":[true],"id":1}`,
			unmarshalled: &btcjson.GetAddedNodeInfoCmd{DNS: true, Node: nil},
		},
		{
			name: "getaddednodeinfo optional",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("getaddednodeinfo", true, "127.0.0.1")
			},
			staticCmd: func() interface{} {
				return btcjson.NewGetAddedNodeInfoCmd(true, btcjson.String("127.0.0.1"))
			},
			marshalled: `{"jsonrpc":"1.0","method":"getaddednodeinfo","params":[true,"127.0.0.1"],"id":1}`,
			unmarshalled: &btcjson.GetAddedNodeInfoCmd{
				DNS:  true,
				Node: btcjson.String("127.0.0.1"),
			},
		},
		{
			name: "listbcmridentities",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("listbcmridentities")
			},
			staticCmd: func() interface{} {
				return btcjson.NewListBcmrIdentitiesCmd(nil, nil)
			},
			marshalled:   `{"jsonrpc":"1.0","method":"listbcmridentities","params":[],"id":1}`,
			unmarshalled: &btcjson.ListBcmrIdentitiesCmd{},
		},
		{
			name: "listbcmridentities limit alone",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("listbcmridentities", "", 10)
			},
			staticCmd: func() interface{} {
				return btcjson.NewListBcmrIdentitiesCmd(nil, btcjson.Int(10))
			},
			marshalled: `{"jsonrpc":"1.0","method":"listbcmridentities","params":["",10],"id":1}`,
			unmarshalled: &btcjson.ListBcmrIdentitiesCmd{
				After: btcjson.String(""),
				Limit: btcjson.Int(10),
			},
		},
		{
			name: "getbcmridentity",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("getbcmridentity", "123")
			},
			staticCmd: func() interface{} {
				return btcjson.NewGetBcmrIdentityCmd("123", nil, nil, nil)
			},
			marshalled: `{"jsonrpc":"1.0","method":"getbcmridentity","params":["123"],"id":1}`,
			unmarshalled: &btcjson.GetBcmrIdentityCmd{
				Authbase:         "123",
				IncludeAuthchain: btcjson.Bool(false),
			},
		},
		{
			name: "getbcmridentity optional",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("getbcmridentity", "123", true, "456", 10)
			},
			staticCmd: func() interface{} {
				return btcjson.NewGetBcmrIdentityCmd("123", btcjson.Bool(true),
					btcjson.String("456"), btcjson.Int(10))
			},
			marshalled: `{"jsonrpc":"1.0","method":"getbcmridentity","params":["123",true,"456",10],"id":1}`,
			unmarshalled: &btcjson.GetBcmrIdentityCmd{
				Authbase:         "123",
				IncludeAuthchain: btcjson.Bool(true),
				After:            btcjson.String("456"),
				Limit:            btcjson.Int(10),
			},
		},
		{
			name: "getbestblockhash",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("getbestblockhash")
			},
			staticCmd: func() interface{} {
				return btcjson.NewGetBestBlockHashCmd()
			},
			marshalled:   `{"jsonrpc":"1.0","method":"getbestblockhash","params":[],"id":1}`,
			unmarshalled: &btcjson.GetBestBlockHashCmd{},
		},
		{
			name: "getblock",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("getblock", "123", btcjson.Int(0))
			},
			staticCmd: func() interface{} {
				return btcjson.NewGetBlockCmd("123", btcjson.Verbositylevel(0))
			},
			marshalled: `{"jsonrpc":"1.0","method":"getblock","params":["123",0],"id":1}`,
			unmarshalled: &btcjson.GetBlockCmd{
				Hash:      "123",
				Verbosity: btcjson.Verbositylevel(0),
			},
		},
		{
			name: "getblock default verbosity",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("getblock", "123")
			},
			staticCmd: func() interface{} {
				return btcjson.NewGetBlockCmd("123", nil)
			},
			marshalled: `{"jsonrpc":"1.0","method":"getblock","params":["123"],"id":1}`,
			unmarshalled: &btcjson.GetBlockCmd{
				Hash:      "123",
				Verbosity: btcjson.Verbositylevel(1),
			},
		},
		{
			name: "getblock required optional1",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("getblock", "123", btcjson.Int(1))
			},
			staticCmd: func() interface{} {
				return btcjson.NewGetBlockCmd("123", btcjson.Verbositylevel(1))
			},
			marshalled: `{"jsonrpc":"1.0","method":"getblock","params":["123",1],"id":1}`,
			unmarshalled: &btcjson.GetBlockCmd{
				Hash:      "123",
				Verbosity: btcjson.Verbositylevel(1),
			},
		},
		{
			name: "getblock required optional2",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("getblock", "123", btcjson.Int(2))
			},
			staticCmd: func() interface{} {
				return btcjson.NewGetBlockCmd("123", btcjson.Verbositylevel(2))
			},
			marshalled: `{"jsonrpc":"1.0","method":"getblock","params":["123",2],"id":1}`,
			unmarshalled: &btcjson.GetBlockCmd{
				Hash:      "123",
				Verbosity: btcjson.Verbositylevel(2),
			},
		},
		{
			name: "getblock required optional string true",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("getblock", "123", btcjson.String("true"))
			},
			staticCmd: func() interface{} {
				return btcjson.NewGetBlockCmd("123", btcjson.Verbositylevel(1))
			},
			marshalled: `{"jsonrpc":"1.0","method":"getblock","params":["123",1],"id":1}`,
			unmarshalled: &btcjson.GetBlockCmd{
				Hash:      "123",
				Verbosity: btcjson.Verbositylevel(1),
			},
		},
		{
			name: "getblock required optional string false",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("getblock", "123", btcjson.String("false"))
			},
			staticCmd: func() interface{} {
				return btcjson.NewGetBlockCmd("123", btcjson.Verbositylevel(0))
			},
			marshalled: `{"jsonrpc":"1.0","method":"getblock","params":["123",0],"id":1}`,
			unmarshalled: &btcjson.GetBlockCmd{
				Hash:      "123",
				Verbosity: btcjson.Verbositylevel(0),
			},
		},
		{
			name: "getblock required optional true",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("getblock", "123", btcjson.Bool(true))
			},
			staticCmd: func() interface{} {
				return btcjson.NewGetBlockCmd("123", btcjson.Verbositylevel(1))
			},
			marshalled: `{"jsonrpc":"1.0","method":"getblock","params":["123",1],"id":1}`,
			unmarshalled: &btcjson.GetBlockCmd{
				Hash:      "123",
				Verbosity: btcjson.Verbositylevel(1),
			},
		},
		{
			name: "getblock required optional false",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("getblock", "123", btcjson.Bool(false))
			},
			staticCmd: func() interface{} {
				return btcjson.NewGetBlockCmd("123", btcjson.Verbositylevel(0))
			},
			marshalled: `{"jsonrpc":"1.0","method":"getblock","params":["123",0],"id":1}`,
			unmarshalled: &btcjson.GetBlockCmd{
				Hash:      "123",
				Verbosity: btcjson.Verbositylevel(0),
			},
		},
		{
			name: "getblockchaininfo",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("getblockchaininfo")
			},
			staticCmd: func() interface{} {
				return btcjson.NewGetBlockChainInfoCmd()
			},
			marshalled:   `{"jsonrpc":"1.0","method":"getblockchaininfo","params":[],"id":1}`,
			unmarshalled: &btcjson.GetBlockChainInfoCmd{},
		},
		{
			name: "getblockcount",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("getblockcount")
			},
			staticCmd: func() interface{} {
				return btcjson.NewGetBlockCountCmd()
			},
			marshalled:   `{"jsonrpc":"1.0","method":"getblockcount","params":[],"id":1}`,
			unmarshalled: &btcjson.GetBlockCountCmd{},
		},
		{
			name: "getblockhash",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("getblockhash", 123)
			},
			staticCmd: func() interface{} {
				return btcjson.NewGetBlockHashCmd(123)
			},
			marshalled:   `{"jsonrpc":"1.0","method":"getblockhash","params":[123],"id":1}`,
			unmarshalled: &btcjson.GetBlockHashCmd{Index: 123},
		},
		{
			name: "getblockheader",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("getblockheader", "123")
			},
			staticCmd: func() interface{} {
				return btcjson.NewGetBlockHeaderCmd("123", nil)
			},
			marshalled: `{"jsonrpc":"1.0","method":"getblockheader","params":["123"],"id":1}`,
			unmarshalled: &btcjson.GetBlockHeaderCmd{
				Hash:    "123",
				Verbose: btcjson.Bool(true),
			},
		},
		{
			name: "getblockstats height",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("getblockstats", "1000")
			},
			staticCmd: func() interface{} {
				return btcjson.NewGetBlockStatsCmd(
					btcjson.HashOrHeight{Value: 1000}, nil)
			},
			marshalled: `{"jsonrpc":"1.0","method":"getblockstats","params":[1000],"id":1}`,
			unmarshalled: &btcjson.GetBlockStatsCmd{
				HashOrHeight: btcjson.HashOrHeight{Value: 1000},
			},
		},
		{
			name: "getblockstats hash and stats",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("getblockstats", `"123"`,
					`["minfeerate","avgfeerate"]`)
			},
			staticCmd: func() interface{} {
				return btcjson.NewGetBlockStatsCmd(
					btcjson.HashOrHeight{Value: "123"},
					&[]string{"minfeerate", "avgfeerate"})
			},
			marshalled: `{"jsonrpc":"1.0","method":"getblockstats","params":["123",["minfeerate","avgfeerate"]],"id":1}`,
			unmarshalled: &btcjson.GetBlockStatsCmd{
				HashOrHeight: btcjson.HashOrHeight{Value: "123"},
				Stats:        &[]string{"minfeerate", "avgfeerate"},
			},
		},
		{
			name: "getblocktemplate",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("getblocktemplate")
			},
			staticCmd: func() interface{} {
				return btcjson.NewGetBlockTemplateCmd(nil)
			},
			marshalled:   `{"jsonrpc":"1.0","method":"getblocktemplate","params":[],"id":1}`,
			unmarshalled: &btcjson.GetBlockTemplateCmd{Request: nil},
		},
		{
			name: "getblocktemplate optional - template request",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("getblocktemplate", `{"mode":"template","capabilities":["longpoll","coinbasetxn"]}`)
			},
			staticCmd: func() interface{} {
				template := btcjson.TemplateRequest{
					Mode:         "template",
					Capabilities: []string{"longpoll", "coinbasetxn"},
				}
				return btcjson.NewGetBlockTemplateCmd(&template)
			},
			marshalled: `{"jsonrpc":"1.0","method":"getblocktemplate","params":[{"mode":"template","capabilities":["longpoll","coinbasetxn"]}],"id":1}`,
			unmarshalled: &btcjson.GetBlockTemplateCmd{
				Request: &btcjson.TemplateRequest{
					Mode:         "template",
					Capabilities: []string{"longpoll", "coinbasetxn"},
				},
			},
		},
		{
			name: "getblocktemplate optional - template request with tweaks",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("getblocktemplate", `{"mode":"template","capabilities":["longpoll","coinbasetxn"],"sigoplimit":500,"sizelimit":100000000,"maxversion":2}`)
			},
			staticCmd: func() interface{} {
				template := btcjson.TemplateRequest{
					Mode:         "template",
					Capabilities: []string{"longpoll", "coinbasetxn"},
					SigOpLimit:   500,
					SizeLimit:    100000000,
					MaxVersion:   2,
				}
				return btcjson.NewGetBlockTemplateCmd(&template)
			},
			marshalled: `{"jsonrpc":"1.0","method":"getblocktemplate","params":[{"mode":"template","capabilities":["longpoll","coinbasetxn"],"sigoplimit":500,"sizelimit":100000000,"maxversion":2}],"id":1}`,
			unmarshalled: &btcjson.GetBlockTemplateCmd{
				Request: &btcjson.TemplateRequest{
					Mode:         "template",
					Capabilities: []string{"longpoll", "coinbasetxn"},
					SigOpLimit:   int64(500),
					SizeLimit:    int64(100000000),
					MaxVersion:   2,
				},
			},
		},
		{
			name: "getblocktemplate optional - template request with tweaks 2",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("getblocktemplate", `{"mode":"template","capabilities":["longpoll","coinbasetxn"],"sigoplimit":true,"sizelimit":100000000,"maxversion":2}`)
			},
			staticCmd: func() interface{} {
				template := btcjson.TemplateRequest{
					Mode:         "template",
					Capabilities: []string{"longpoll", "coinbasetxn"},
					SigOpLimit:   true,
					SizeLimit:    100000000,
					MaxVersion:   2,
				}
				return btcjson.NewGetBlockTemplateCmd(&template)
			},
			marshalled: `{"jsonrpc":"1.0","method":"getblocktemplate","params":[{"mode":"template","capabilities":["longpoll","coinbasetxn"],"sigoplimit":true,"sizelimit":100000000,"maxversion":2}],"id":1}`,
			unmarshalled: &btcjson.GetBlockTemplateCmd{
				Request: &btcjson.TemplateRequest{
					Mode:         "template",
					Capabilities: []string{"longpoll", "coinbasetxn"},
					SigOpLimit:   true,
					SizeLimit:    int64(100000000),
					MaxVersion:   2,
				},
			},
		},
		{
			name: "getcfilter",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("getcfilter", "123",
					wire.GCSFilterRegular)
			},
			staticCmd: func() interface{} {
				return btcjson.NewGetCFilterCmd("123",
					wire.GCSFilterRegular)
			},
			marshalled: `{"jsonrpc":"1.0","method":"getcfilter","params":["123",0],"id":1}`,
			unmarshalled: &btcjson.GetCFilterCmd{
				Hash:       "123",
				FilterType: wire.GCSFilterRegular,
			},
		},
		{
			name: "getcfilterheader",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("getcfilterheader", "123",
					wire.GCSFilterRegular)
			},
			staticCmd: func() interface{} {
				return btcjson.NewGetCFilterHeaderCmd("123",
					wire.GCSFilterRegular)
			},
			marshalled: `{"jsonrpc":"1.0","method":"getcfilterheader","params":["123",0],"id":1}`,
			unmarshalled: &btcjson.GetCFilterHeaderCmd{
				Hash:       "123",
				FilterType: wire.GCSFilterRegular,
			},
		},
		{
			name: "getchaintips",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("getchaintips")
			},
			staticCmd: func() interface{} {
				return btcjson.NewGetChainTipsCmd()
			},
			marshalled:   `{"jsonrpc":"1.0","method":"getchaintips","params":[],"id":1}`,
			unmarshalled: &btcjson.GetChainTipsCmd{},
		},
		{
			name: "getconnectioncount",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("getconnectioncount")
			},
			staticCmd: func() interface{} {
				return btcjson.NewGetConnectionCountCmd()
			},
			marshalled:   `{"jsonrpc":"1.0","method":"getconnectioncount","params":[],"id":1}`,
			unmarshalled: &btcjson.GetConnectionCountCmd{},
		},
		{
			name: "getdifficulty",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("getdifficulty")
			},
			staticCmd: func() interface{} {
				return btcjson.NewGetDifficultyCmd()
			},
			marshalled:   `{"jsonrpc":"1.0","method":"getdifficulty","params":[],"id":1}`,
			unmarshalled: &btcjson.GetDifficultyCmd{},
		},
		{
			name: "getdsproof",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("getdsproof", "123")
			},
			staticCmd: func() interface{} {
				return btcjson.NewGetDSProofCmd(btcjson.DSProofQuery("123"), nil, nil)
			},
			marshalled: `{"jsonrpc":"1.0","method":"getdsproof","params":["123"],"id":1}`,
			unmarshalled: &btcjson.GetDSProofCmd{
				Query:     btcjson.DSProofQuery("123"),
				Verbosity: btcjson.DSProofVerbosityPtr(2),
				Recursive: btcjson.Bool(true),
			},
		},
		{
			name: "getdsproof outpoint",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("getdsproof", `{"txid":"123","vout":1}`, 2, false)
			},
			staticCmd: func() interface{} {
				return btcjson.NewGetDSProofCmd(btcjson.DSProofQuery(`{"txid":"123","vout":1}`),
					btcjson.DSProofVerbosityPtr(2), btcjson.Bool(false))
			},
			marshalled: `{"jsonrpc":"1.0","method":"getdsproof","params":[{"txid":"123","vout":1},2,false],"id":1}`,
			unmarshalled: &btcjson.GetDSProofCmd{
				Query:     btcjson.DSProofQuery(`{"txid":"123","vout":1}`),
				Verbosity: btcjson.DSProofVerbosityPtr(2),
				Recursive: btcjson.Bool(false),
			},
		},
		{
			name: "getdsprooflist",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("getdsprooflist", 1, true)
			},
			staticCmd: func() interface{} {
				return btcjson.NewGetDSProofListCmd(btcjson.DSProofVerbosityPtr(1), btcjson.Bool(true))
			},
			marshalled: `{"jsonrpc":"1.0","method":"getdsprooflist","params":[1,true],"id":1}`,
			unmarshalled: &btcjson.GetDSProofListCmd{
				Verbosity:      btcjson.DSProofVerbosityPtr(1),
				IncludeOrphans: btcjson.Bool(true),
			},
		},
		{
			name: "getdsprooflist defaults",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("getdsprooflist")
			},
			staticCmd: func() interface{} {
				return btcjson.NewGetDSProofListCmd(nil, nil)
			},
			marshalled: `{"jsonrpc":"1.0","method":"getdsprooflist","params":[],"id":1}`,
			unmarshalled: &btcjson.GetDSProofListCmd{
				Verbosity:      btcjson.DSProofVerbosityPtr(0),
				IncludeOrphans: btcjson.Bool(false),
			},
		},
		{
			name: "getdsproofscore",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("getdsproofscore", "123")
			},
			staticCmd: func() interface{} {
				return btcjson.NewGetDSProofScoreCmd("123")
			},
			marshalled:   `{"jsonrpc":"1.0","method":"getdsproofscore","params":["123"],"id":1}`,
			unmarshalled: &btcjson.GetDSProofScoreCmd{TxID: "123"},
		},
		{
			name: "getgenerate",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("getgenerate")
			},
			staticCmd: func() interface{} {
				return btcjson.NewGetGenerateCmd()
			},
			marshalled:   `{"jsonrpc":"1.0","method":"getgenerate","params":[],"id":1}`,
			unmarshalled: &btcjson.GetGenerateCmd{},
		},
		{
			name: "gethashespersec",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("gethashespersec")
			},
			staticCmd: func() interface{} {
				return btcjson.NewGetHashesPerSecCmd()
			},
			marshalled:   `{"jsonrpc":"1.0","method":"gethashespersec","params":[],"id":1}`,
			unmarshalled: &btcjson.GetHashesPerSecCmd{},
		},
		{
			name: "getindexinfo",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("getindexinfo")
			},
			staticCmd: func() interface{} {
				return btcjson.NewGetIndexInfoCmd(nil)
			},
			marshalled:   `{"jsonrpc":"1.0","method":"getindexinfo","params":[],"id":1}`,
			unmarshalled: &btcjson.GetIndexInfoCmd{},
		},
		{
			name: "getindexinfo optional",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("getindexinfo", "txindex")
			},
			staticCmd: func() interface{} {
				return btcjson.NewGetIndexInfoCmd(btcjson.String("txindex"))
			},
			marshalled: `{"jsonrpc":"1.0","method":"getindexinfo","params":["txindex"],"id":1}`,
			unmarshalled: &btcjson.GetIndexInfoCmd{
				IndexName: btcjson.String("txindex"),
			},
		},
		{
			name: "getinfo",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("getinfo")
			},
			staticCmd: func() interface{} {
				return btcjson.NewGetInfoCmd()
			},
			marshalled:   `{"jsonrpc":"1.0","method":"getinfo","params":[],"id":1}`,
			unmarshalled: &btcjson.GetInfoCmd{},
		},
		{
			name: "getmempoolentry",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("getmempoolentry", "txhash")
			},
			staticCmd: func() interface{} {
				return btcjson.NewGetMempoolEntryCmd("txhash")
			},
			marshalled: `{"jsonrpc":"1.0","method":"getmempoolentry","params":["txhash"],"id":1}`,
			unmarshalled: &btcjson.GetMempoolEntryCmd{
				TxID: "txhash",
			},
		},
		{
			name: "getmempoolinfo",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("getmempoolinfo")
			},
			staticCmd: func() interface{} {
				return btcjson.NewGetMempoolInfoCmd()
			},
			marshalled:   `{"jsonrpc":"1.0","method":"getmempoolinfo","params":[],"id":1}`,
			unmarshalled: &btcjson.GetMempoolInfoCmd{},
		},
		{
			name: "getmininginfo",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("getmininginfo")
			},
			staticCmd: func() interface{} {
				return btcjson.NewGetMiningInfoCmd()
			},
			marshalled:   `{"jsonrpc":"1.0","method":"getmininginfo","params":[],"id":1}`,
			unmarshalled: &btcjson.GetMiningInfoCmd{},
		},
		{
			name: "getnetworkinfo",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("getnetworkinfo")
			},
			staticCmd: func() interface{} {
				return btcjson.NewGetNetworkInfoCmd()
			},
			marshalled:   `{"jsonrpc":"1.0","method":"getnetworkinfo","params":[],"id":1}`,
			unmarshalled: &btcjson.GetNetworkInfoCmd{},
		},
		{
			name: "getnettotals",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("getnettotals")
			},
			staticCmd: func() interface{} {
				return btcjson.NewGetNetTotalsCmd()
			},
			marshalled:   `{"jsonrpc":"1.0","method":"getnettotals","params":[],"id":1}`,
			unmarshalled: &btcjson.GetNetTotalsCmd{},
		},
		{
			name: "getnetworkhashps",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("getnetworkhashps")
			},
			staticCmd: func() interface{} {
				return btcjson.NewGetNetworkHashPSCmd(nil, nil)
			},
			marshalled: `{"jsonrpc":"1.0","method":"getnetworkhashps","params":[],"id":1}`,
			unmarshalled: &btcjson.GetNetworkHashPSCmd{
				Blocks: btcjson.Int(120),
				Height: btcjson.Int(-1),
			},
		},
		{
			name: "getnetworkhashps optional1",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("getnetworkhashps", 200)
			},
			staticCmd: func() interface{} {
				return btcjson.NewGetNetworkHashPSCmd(btcjson.Int(200), nil)
			},
			marshalled: `{"jsonrpc":"1.0","method":"getnetworkhashps","params":[200],"id":1}`,
			unmarshalled: &btcjson.GetNetworkHashPSCmd{
				Blocks: btcjson.Int(200),
				Height: btcjson.Int(-1),
			},
		},
		{
			name: "getnetworkhashps optional2",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("getnetworkhashps", 200, 123)
			},
			staticCmd: func() interface{} {
				return btcjson.NewGetNetworkHashPSCmd(btcjson.Int(200), btcjson.Int(123))
			},
			marshalled: `{"jsonrpc":"1.0","method":"getnetworkhashps","params":[200,123],"id":1}`,
			unmarshalled: &btcjson.GetNetworkHashPSCmd{
				Blocks: btcjson.Int(200),
				Height: btcjson.Int(123),
			},
		},
		{
			name: "getpeerinfo",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("getpeerinfo")
			},
			staticCmd: func() interface{} {
				return btcjson.NewGetPeerInfoCmd()
			},
			marshalled:   `{"jsonrpc":"1.0","method":"getpeerinfo","params":[],"id":1}`,
			unmarshalled: &btcjson.GetPeerInfoCmd{},
		},
		{
			name: "getrawmempool",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("getrawmempool")
			},
			staticCmd: func() interface{} {
				return btcjson.NewGetRawMempoolCmd(nil)
			},
			marshalled: `{"jsonrpc":"1.0","method":"getrawmempool","params":[],"id":1}`,
			unmarshalled: &btcjson.GetRawMempoolCmd{
				Verbose: btcjson.Bool(false),
			},
		},
		{
			name: "getrawmempool optional",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("getrawmempool", false)
			},
			staticCmd: func() interface{} {
				return btcjson.NewGetRawMempoolCmd(btcjson.Bool(false))
			},
			marshalled: `{"jsonrpc":"1.0","method":"getrawmempool","params":[false],"id":1}`,
			unmarshalled: &btcjson.GetRawMempoolCmd{
				Verbose: btcjson.Bool(false),
			},
		},
		{
			name: "getrawtransaction",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("getrawtransaction", "123")
			},
			staticCmd: func() interface{} {
				return btcjson.NewGetRawTransactionCmd("123", nil, nil, nil)
			},
			marshalled: `{"jsonrpc":"1.0","method":"getrawtransaction","params":["123"],"id":1}`,
			unmarshalled: &btcjson.GetRawTransactionCmd{
				Txid:    "123",
				Verbose: btcjson.Verboselevel(0),
			},
		},
		{
			name: "getrawtransaction optional",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("getrawtransaction", "123", 1)
			},
			staticCmd: func() interface{} {
				return btcjson.NewGetRawTransactionCmd("123", btcjson.Verboselevel(1), nil, nil)
			},
			marshalled: `{"jsonrpc":"1.0","method":"getrawtransaction","params":["123",1],"id":1}`,
			unmarshalled: &btcjson.GetRawTransactionCmd{
				Txid:    "123",
				Verbose: btcjson.Verboselevel(1),
			},
		},
		{
			name: "getrawtransaction optional bool",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("getrawtransaction", "123", true)
			},
			staticCmd: func() interface{} {
				return btcjson.NewGetRawTransactionCmd("123", btcjson.Verboselevel(1), nil, nil)
			},
			marshalled: `{"jsonrpc":"1.0","method":"getrawtransaction","params":["123",1],"id":1}`,
			unmarshalled: &btcjson.GetRawTransactionCmd{
				Txid:    "123",
				Verbose: btcjson.Verboselevel(1),
			},
		},
		{
			name: "getrawtransaction verbosity 2",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("getrawtransaction", "123", 2)
			},
			staticCmd: func() interface{} {
				return btcjson.NewGetRawTransactionCmd("123", btcjson.Verboselevel(2), nil, nil)
			},
			marshalled: `{"jsonrpc":"1.0","method":"getrawtransaction","params":["123",2],"id":1}`,
			unmarshalled: &btcjson.GetRawTransactionCmd{
				Txid:    "123",
				Verbose: btcjson.Verboselevel(2),
			},
		},
		{
			name: "getrawtransaction blockhash",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("getrawtransaction", "123", 2, "456")
			},
			staticCmd: func() interface{} {
				return btcjson.NewGetRawTransactionCmd("123", btcjson.Verboselevel(2),
					btcjson.String("456"), nil)
			},
			marshalled: `{"jsonrpc":"1.0","method":"getrawtransaction","params":["123",2,"456"],"id":1}`,
			unmarshalled: &btcjson.GetRawTransactionCmd{
				Txid:      "123",
				Verbose:   btcjson.Verboselevel(2),
				BlockHash: btcjson.String("456"),
			},
		},
		{
			name: "getrawtransaction empty blockhash and patterns",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("getrawtransaction", "123", false, "", false)
			},
			staticCmd: func() interface{} {
				return btcjson.NewGetRawTransactionCmd("123", btcjson.Verboselevel(0),
					btcjson.String(""), btcjson.Bool(false))
			},
			marshalled: `{"jsonrpc":"1.0","method":"getrawtransaction","params":["123",0,"",false],"id":1}`,
			unmarshalled: &btcjson.GetRawTransactionCmd{
				Txid:      "123",
				Verbose:   btcjson.Verboselevel(0),
				BlockHash: btcjson.String(""),
				Patterns:  btcjson.Bool(false),
			},
		},
		{
			name: "getshv",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("getshv", "root", 1000, 500)
			},
			staticCmd: func() interface{} {
				return btcjson.NewGetSHVCmd("root", 1000, 500)
			},
			marshalled: `{"jsonrpc":"1.0","method":"getshv","params":["root",1000,500],"id":1}`,
			unmarshalled: &btcjson.GetSHVCmd{
				Type:              "root",
				CommitmentHeight:  1000,
				BlockHeightOrHash: btcjson.NewSHVBlockHeight(500),
			},
		},
		{
			name: "getshv by hash",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("getshv", "peak", 1000,
					"000000000019d6689c085ae165831e934ff763ae46a2a6c172b3f1b60a8ce26f")
			},
			staticCmd: func() interface{} {
				return btcjson.NewGetSHVByHashCmd("peak", 1000,
					"000000000019d6689c085ae165831e934ff763ae46a2a6c172b3f1b60a8ce26f")
			},
			marshalled: `{"jsonrpc":"1.0","method":"getshv","params":["peak",1000,"000000000019d6689c085ae165831e934ff763ae46a2a6c172b3f1b60a8ce26f"],"id":1}`,
			unmarshalled: &btcjson.GetSHVCmd{
				Type:              "peak",
				CommitmentHeight:  1000,
				BlockHeightOrHash: btcjson.NewSHVBlockHash("000000000019d6689c085ae165831e934ff763ae46a2a6c172b3f1b60a8ce26f"),
			},
		},
		{
			name: "gettxout",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("gettxout", "123", 1)
			},
			staticCmd: func() interface{} {
				return btcjson.NewGetTxOutCmd("123", 1, nil)
			},
			marshalled: `{"jsonrpc":"1.0","method":"gettxout","params":["123",1],"id":1}`,
			unmarshalled: &btcjson.GetTxOutCmd{
				Txid:           "123",
				Vout:           1,
				IncludeMempool: btcjson.Bool(true),
			},
		},
		{
			name: "gettxout optional",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("gettxout", "123", 1, true)
			},
			staticCmd: func() interface{} {
				return btcjson.NewGetTxOutCmd("123", 1, btcjson.Bool(true))
			},
			marshalled: `{"jsonrpc":"1.0","method":"gettxout","params":["123",1,true],"id":1}`,
			unmarshalled: &btcjson.GetTxOutCmd{
				Txid:           "123",
				Vout:           1,
				IncludeMempool: btcjson.Bool(true),
			},
		},
		{
			name: "gettxoutproof",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("gettxoutproof", []string{"123", "456"})
			},
			staticCmd: func() interface{} {
				return btcjson.NewGetTxOutProofCmd([]string{"123", "456"}, nil)
			},
			marshalled: `{"jsonrpc":"1.0","method":"gettxoutproof","params":[["123","456"]],"id":1}`,
			unmarshalled: &btcjson.GetTxOutProofCmd{
				TxIDs: []string{"123", "456"},
			},
		},
		{
			name: "gettxoutproof optional",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("gettxoutproof", []string{"123", "456"},
					btcjson.String("000000000000034a7dedef4a161fa058a2d67a173a90155f3a2fe6fc132e0ebf"))
			},
			staticCmd: func() interface{} {
				return btcjson.NewGetTxOutProofCmd([]string{"123", "456"},
					btcjson.String("000000000000034a7dedef4a161fa058a2d67a173a90155f3a2fe6fc132e0ebf"))
			},
			marshalled: `{"jsonrpc":"1.0","method":"gettxoutproof","params":[["123","456"],` +
				`"000000000000034a7dedef4a161fa058a2d67a173a90155f3a2fe6fc132e0ebf"],"id":1}`,
			unmarshalled: &btcjson.GetTxOutProofCmd{
				TxIDs:     []string{"123", "456"},
				BlockHash: btcjson.String("000000000000034a7dedef4a161fa058a2d67a173a90155f3a2fe6fc132e0ebf"),
			},
		},
		{
			name: "gettxoutsetinfo",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("gettxoutsetinfo")
			},
			staticCmd: func() interface{} {
				return btcjson.NewGetTxOutSetInfoCmd()
			},
			marshalled:   `{"jsonrpc":"1.0","method":"gettxoutsetinfo","params":[],"id":1}`,
			unmarshalled: &btcjson.GetTxOutSetInfoCmd{},
		},
		{
			name: "getwork",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("getwork")
			},
			staticCmd: func() interface{} {
				return btcjson.NewGetWorkCmd(nil)
			},
			marshalled: `{"jsonrpc":"1.0","method":"getwork","params":[],"id":1}`,
			unmarshalled: &btcjson.GetWorkCmd{
				Data: nil,
			},
		},
		{
			name: "getwork optional",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("getwork", "00112233")
			},
			staticCmd: func() interface{} {
				return btcjson.NewGetWorkCmd(btcjson.String("00112233"))
			},
			marshalled: `{"jsonrpc":"1.0","method":"getwork","params":["00112233"],"id":1}`,
			unmarshalled: &btcjson.GetWorkCmd{
				Data: btcjson.String("00112233"),
			},
		},
		{
			name: "help",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("help")
			},
			staticCmd: func() interface{} {
				return btcjson.NewHelpCmd(nil)
			},
			marshalled: `{"jsonrpc":"1.0","method":"help","params":[],"id":1}`,
			unmarshalled: &btcjson.HelpCmd{
				Command: nil,
			},
		},
		{
			name: "help optional",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("help", "getblock")
			},
			staticCmd: func() interface{} {
				return btcjson.NewHelpCmd(btcjson.String("getblock"))
			},
			marshalled: `{"jsonrpc":"1.0","method":"help","params":["getblock"],"id":1}`,
			unmarshalled: &btcjson.HelpCmd{
				Command: btcjson.String("getblock"),
			},
		},
		{
			name: "finalizeblock",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("finalizeblock", "123")
			},
			staticCmd: func() interface{} {
				return btcjson.NewFinalizeBlockCmd("123")
			},
			marshalled: `{"jsonrpc":"1.0","method":"finalizeblock","params":["123"],"id":1}`,
			unmarshalled: &btcjson.FinalizeBlockCmd{
				BlockHash: "123",
			},
		},
		{
			name: "getfinalizedblockhash",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("getfinalizedblockhash")
			},
			staticCmd: func() interface{} {
				return btcjson.NewGetFinalizedBlockHashCmd()
			},
			marshalled:   `{"jsonrpc":"1.0","method":"getfinalizedblockhash","params":[],"id":1}`,
			unmarshalled: &btcjson.GetFinalizedBlockHashCmd{},
		},
		{
			name: "invalidateblock",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("invalidateblock", "123")
			},
			staticCmd: func() interface{} {
				return btcjson.NewInvalidateBlockCmd("123")
			},
			marshalled: `{"jsonrpc":"1.0","method":"invalidateblock","params":["123"],"id":1}`,
			unmarshalled: &btcjson.InvalidateBlockCmd{
				BlockHash: "123",
			},
		},
		{
			name: "parkblock",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("parkblock", "123")
			},
			staticCmd: func() interface{} {
				return btcjson.NewParkBlockCmd("123")
			},
			marshalled: `{"jsonrpc":"1.0","method":"parkblock","params":["123"],"id":1}`,
			unmarshalled: &btcjson.ParkBlockCmd{
				BlockHash: "123",
			},
		},
		{
			name: "unparkblock",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("unparkblock", "123")
			},
			staticCmd: func() interface{} {
				return btcjson.NewUnparkBlockCmd("123")
			},
			marshalled: `{"jsonrpc":"1.0","method":"unparkblock","params":["123"],"id":1}`,
			unmarshalled: &btcjson.UnparkBlockCmd{
				BlockHash: "123",
			},
		},
		{
			name: "ping",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("ping")
			},
			staticCmd: func() interface{} {
				return btcjson.NewPingCmd()
			},
			marshalled:   `{"jsonrpc":"1.0","method":"ping","params":[],"id":1}`,
			unmarshalled: &btcjson.PingCmd{},
		},
		{
			name: "preciousblock",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("preciousblock", "0123")
			},
			staticCmd: func() interface{} {
				return btcjson.NewPreciousBlockCmd("0123")
			},
			marshalled: `{"jsonrpc":"1.0","method":"preciousblock","params":["0123"],"id":1}`,
			unmarshalled: &btcjson.PreciousBlockCmd{
				BlockHash: "0123",
			},
		},
		{
			name: "reconsiderblock",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("reconsiderblock", "123")
			},
			staticCmd: func() interface{} {
				return btcjson.NewReconsiderBlockCmd("123")
			},
			marshalled: `{"jsonrpc":"1.0","method":"reconsiderblock","params":["123"],"id":1}`,
			unmarshalled: &btcjson.ReconsiderBlockCmd{
				BlockHash: "123",
			},
		},
		{
			name: "searchrawtransactions",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("searchrawtransactions", "1Address")
			},
			staticCmd: func() interface{} {
				return btcjson.NewSearchRawTransactionsCmd("1Address", nil, nil, nil, nil, nil, nil)
			},
			marshalled: `{"jsonrpc":"1.0","method":"searchrawtransactions","params":["1Address"],"id":1}`,
			unmarshalled: &btcjson.SearchRawTransactionsCmd{
				Address:     "1Address",
				Verbose:     btcjson.Verboselevel(1),
				Skip:        btcjson.Int(0),
				Count:       btcjson.Int(100),
				VinExtra:    btcjson.Int(0),
				Reverse:     btcjson.Bool(false),
				FilterAddrs: nil,
			},
		},
		{
			name: "searchrawtransactions",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("searchrawtransactions", "1Address", true)
			},
			staticCmd: func() interface{} {
				return btcjson.NewSearchRawTransactionsCmd("1Address", btcjson.Verboselevel(1), nil, nil, nil, nil, nil)
			},
			marshalled: `{"jsonrpc":"1.0","method":"searchrawtransactions","params":["1Address",1],"id":1}`,
			unmarshalled: &btcjson.SearchRawTransactionsCmd{
				Address:     "1Address",
				Verbose:     btcjson.Verboselevel(1),
				Skip:        btcjson.Int(0),
				Count:       btcjson.Int(100),
				VinExtra:    btcjson.Int(0),
				Reverse:     btcjson.Bool(false),
				FilterAddrs: nil,
			},
		},
		{
			name: "searchrawtransactions",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("searchrawtransactions", "1Address", 0)
			},
			staticCmd: func() interface{} {
				return btcjson.NewSearchRawTransactionsCmd("1Address",
					btcjson.Verboselevel(0), nil, nil, nil, nil, nil)
			},
			marshalled: `{"jsonrpc":"1.0","method":"searchrawtransactions","params":["1Address",0],"id":1}`,
			unmarshalled: &btcjson.SearchRawTransactionsCmd{
				Address:     "1Address",
				Verbose:     btcjson.Verboselevel(0),
				Skip:        btcjson.Int(0),
				Count:       btcjson.Int(100),
				VinExtra:    btcjson.Int(0),
				Reverse:     btcjson.Bool(false),
				FilterAddrs: nil,
			},
		},
		{
			name: "searchrawtransactions",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("searchrawtransactions", "1Address", 0, 5)
			},
			staticCmd: func() interface{} {
				return btcjson.NewSearchRawTransactionsCmd("1Address",
					btcjson.Verboselevel(0), btcjson.Int(5), nil, nil, nil, nil)
			},
			marshalled: `{"jsonrpc":"1.0","method":"searchrawtransactions","params":["1Address",0,5],"id":1}`,
			unmarshalled: &btcjson.SearchRawTransactionsCmd{
				Address:     "1Address",
				Verbose:     btcjson.Verboselevel(0),
				Skip:        btcjson.Int(5),
				Count:       btcjson.Int(100),
				VinExtra:    btcjson.Int(0),
				Reverse:     btcjson.Bool(false),
				FilterAddrs: nil,
			},
		},
		{
			name: "searchrawtransactions",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("searchrawtransactions", "1Address", 0, 5, 10)
			},
			staticCmd: func() interface{} {
				return btcjson.NewSearchRawTransactionsCmd("1Address",
					btcjson.Verboselevel(0), btcjson.Int(5), btcjson.Int(10), nil, nil, nil)
			},
			marshalled: `{"jsonrpc":"1.0","method":"searchrawtransactions","params":["1Address",0,5,10],"id":1}`,
			unmarshalled: &btcjson.SearchRawTransactionsCmd{
				Address:     "1Address",
				Verbose:     btcjson.Verboselevel(0),
				Skip:        btcjson.Int(5),
				Count:       btcjson.Int(10),
				VinExtra:    btcjson.Int(0),
				Reverse:     btcjson.Bool(false),
				FilterAddrs: nil,
			},
		},
		{
			name: "searchrawtransactions",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("searchrawtransactions", "1Address", 0, 5, 10, 1)
			},
			staticCmd: func() interface{} {
				return btcjson.NewSearchRawTransactionsCmd("1Address",
					btcjson.Verboselevel(0), btcjson.Int(5), btcjson.Int(10), btcjson.Int(1), nil, nil)
			},
			marshalled: `{"jsonrpc":"1.0","method":"searchrawtransactions","params":["1Address",0,5,10,1],"id":1}`,
			unmarshalled: &btcjson.SearchRawTransactionsCmd{
				Address:     "1Address",
				Verbose:     btcjson.Verboselevel(0),
				Skip:        btcjson.Int(5),
				Count:       btcjson.Int(10),
				VinExtra:    btcjson.Int(1),
				Reverse:     btcjson.Bool(false),
				FilterAddrs: nil,
			},
		},
		{
			name: "searchrawtransactions",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("searchrawtransactions", "1Address", 0, 5, 10, 1, true)
			},
			staticCmd: func() interface{} {
				return btcjson.NewSearchRawTransactionsCmd("1Address",
					btcjson.Verboselevel(0), btcjson.Int(5), btcjson.Int(10), btcjson.Int(1), btcjson.Bool(true), nil)
			},
			marshalled: `{"jsonrpc":"1.0","method":"searchrawtransactions","params":["1Address",0,5,10,1,true],"id":1}`,
			unmarshalled: &btcjson.SearchRawTransactionsCmd{
				Address:     "1Address",
				Verbose:     btcjson.Verboselevel(0),
				Skip:        btcjson.Int(5),
				Count:       btcjson.Int(10),
				VinExtra:    btcjson.Int(1),
				Reverse:     btcjson.Bool(true),
				FilterAddrs: nil,
			},
		},
		{
			name: "searchrawtransactions",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("searchrawtransactions", "1Address", 0, 5, 10, 1, true, []string{"1Address"})
			},
			staticCmd: func() interface{} {
				return btcjson.NewSearchRawTransactionsCmd("1Address",
					btcjson.Verboselevel(0), btcjson.Int(5), btcjson.Int(10), btcjson.Int(1), btcjson.Bool(true), &[]string{"1Address"})
			},
			marshalled: `{"jsonrpc":"1.0","method":"searchrawtransactions","params":["1Address",0,5,10,1,true,["1Address"]],"id":1}`,
			unmarshalled: &btcjson.SearchRawTransactionsCmd{
				Address:     "1Address",
				Verbose:     btcjson.Verboselevel(0),
				Skip:        btcjson.Int(5),
				Count:       btcjson.Int(10),
				VinExtra:    btcjson.Int(1),
				Reverse:     btcjson.Bool(true),
				FilterAddrs: &[]string{"1Address"},
			},
		},
		{
			name: "sendrawtransaction",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("sendrawtransaction", "1122")
			},
			staticCmd: func() interface{} {
				return btcjson.NewSendRawTransactionCmd("1122", nil)
			},
			marshalled: `{"jsonrpc":"1.0","method":"sendrawtransaction","params":["1122"],"id":1}`,
			unmarshalled: &btcjson.SendRawTransactionCmd{
				HexTx:         "1122",
				AllowHighFees: btcjson.Bool(false),
			},
		},
		{
			name: "sendrawtransaction optional",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("sendrawtransaction", "1122", false)
			},
			staticCmd: func() interface{} {
				return btcjson.NewSendRawTransactionCmd("1122", btcjson.Bool(false))
			},
			marshalled: `{"jsonrpc":"1.0","method":"sendrawtransaction","params":["1122",false],"id":1}`,
			unmarshalled: &btcjson.SendRawTransactionCmd{
				HexTx:         "1122",
				AllowHighFees: btcjson.Bool(false),
			},
		},
		{
			name: "setgenerate",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("setgenerate", true)
			},
			staticCmd: func() interface{} {
				return btcjson.NewSetGenerateCmd(true, nil)
			},
			marshalled: `{"jsonrpc":"1.0","method":"setgenerate","params":[true],"id":1}`,
			unmarshalled: &btcjson.SetGenerateCmd{
				Generate:     true,
				GenProcLimit: btcjson.Int(-1),
			},
		},
		{
			name: "setgenerate optional",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("setgenerate", true, 6)
			},
			staticCmd: func() interface{} {
				return btcjson.NewSetGenerateCmd(true, btcjson.Int(6))
			},
			marshalled: `{"jsonrpc":"1.0","method":"setgenerate","params":[true,6],"id":1}`,
			unmarshalled: &btcjson.SetGenerateCmd{
				Generate:     true,
				GenProcLimit: btcjson.Int(6),
			},
		},
		{
			name: "stop",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("stop")
			},
			staticCmd: func() interface{} {
				return btcjson.NewStopCmd()
			},
			marshalled:   `{"jsonrpc":"1.0","method":"stop","params":[],"id":1}`,
			unmarshalled: &btcjson.StopCmd{},
		},
		{
			name: "submitblock",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("submitblock", "112233")
			},
			staticCmd: func() interface{} {
				return btcjson.NewSubmitBlockCmd("112233", nil)
			},
			marshalled: `{"jsonrpc":"1.0","method":"submitblock","params":["112233"],"id":1}`,
			unmarshalled: &btcjson.SubmitBlockCmd{
				HexBlock: "112233",
				Options:  nil,
			},
		},
		{
			name: "submitblock optional",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("submitblock", "112233", `{"workid":"12345"}`)
			},
			staticCmd: func() interface{} {
				options := btcjson.SubmitBlockOptions{
					WorkID: "12345",
				}
				return btcjson.NewSubmitBlockCmd("112233", &options)
			},
			marshalled: `{"jsonrpc":"1.0","method":"submitblock","params":["112233",{"workid":"12345"}],"id":1}`,
			unmarshalled: &btcjson.SubmitBlockCmd{
				HexBlock: "112233",
				Options: &btcjson.SubmitBlockOptions{
					WorkID: "12345",
				},
			},
		},
		{
			name: "testmempoolaccept",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("testmempoolaccept", []string{"1122"})
			},
			staticCmd: func() interface{} {
				return btcjson.NewTestMempoolAcceptCmd([]string{"1122"}, nil)
			},
			marshalled: `{"jsonrpc":"1.0","method":"testmempoolaccept","params":[["1122"]],"id":1}`,
			unmarshalled: &btcjson.TestMempoolAcceptCmd{
				RawTxs:        []string{"1122"},
				AllowHighFees: btcjson.Bool(false),
			},
		},
		{
			name: "testmempoolaccept optional",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("testmempoolaccept", []string{"1122"}, true)
			},
			staticCmd: func() interface{} {
				return btcjson.NewTestMempoolAcceptCmd([]string{"1122"}, btcjson.Bool(true))
			},
			marshalled: `{"jsonrpc":"1.0","method":"testmempoolaccept","params":[["1122"],true],"id":1}`,
			unmarshalled: &btcjson.TestMempoolAcceptCmd{
				RawTxs:        []string{"1122"},
				AllowHighFees: btcjson.Bool(true),
			},
		},
		{
			name: "uptime",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("uptime")
			},
			staticCmd: func() interface{} {
				return btcjson.NewUptimeCmd()
			},
			marshalled:   `{"jsonrpc":"1.0","method":"uptime","params":[],"id":1}`,
			unmarshalled: &btcjson.UptimeCmd{},
		},
		{
			name: "validateaddress",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("validateaddress", "1Address")
			},
			staticCmd: func() interface{} {
				return btcjson.NewValidateAddressCmd("1Address")
			},
			marshalled: `{"jsonrpc":"1.0","method":"validateaddress","params":["1Address"],"id":1}`,
			unmarshalled: &btcjson.ValidateAddressCmd{
				Address: "1Address",
			},
		},
		{
			name: "verifychain",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("verifychain")
			},
			staticCmd: func() interface{} {
				return btcjson.NewVerifyChainCmd(nil, nil)
			},
			marshalled: `{"jsonrpc":"1.0","method":"verifychain","params":[],"id":1}`,
			unmarshalled: &btcjson.VerifyChainCmd{
				CheckLevel: btcjson.Int32(3),
				CheckDepth: btcjson.Int32(288),
			},
		},
		{
			name: "verifychain optional1",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("verifychain", 2)
			},
			staticCmd: func() interface{} {
				return btcjson.NewVerifyChainCmd(btcjson.Int32(2), nil)
			},
			marshalled: `{"jsonrpc":"1.0","method":"verifychain","params":[2],"id":1}`,
			unmarshalled: &btcjson.VerifyChainCmd{
				CheckLevel: btcjson.Int32(2),
				CheckDepth: btcjson.Int32(288),
			},
		},
		{
			name: "verifychain optional2",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("verifychain", 2, 500)
			},
			staticCmd: func() interface{} {
				return btcjson.NewVerifyChainCmd(btcjson.Int32(2), btcjson.Int32(500))
			},
			marshalled: `{"jsonrpc":"1.0","method":"verifychain","params":[2,500],"id":1}`,
			unmarshalled: &btcjson.VerifyChainCmd{
				CheckLevel: btcjson.Int32(2),
				CheckDepth: btcjson.Int32(500),
			},
		},
		{
			name: "verifymessage",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("verifymessage", "1Address", "301234", "test")
			},
			staticCmd: func() interface{} {
				return btcjson.NewVerifyMessageCmd("1Address", "301234", "test")
			},
			marshalled: `{"jsonrpc":"1.0","method":"verifymessage","params":["1Address","301234","test"],"id":1}`,
			unmarshalled: &btcjson.VerifyMessageCmd{
				Address:   "1Address",
				Signature: "301234",
				Message:   "test",
			},
		},
		{
			name: "verifytxoutproof",
			newCmd: func() (interface{}, error) {
				return btcjson.NewCmd("verifytxoutproof", "test")
			},
			staticCmd: func() interface{} {
				return btcjson.NewVerifyTxOutProofCmd("test")
			},
			marshalled: `{"jsonrpc":"1.0","method":"verifytxoutproof","params":["test"],"id":1}`,
			unmarshalled: &btcjson.VerifyTxOutProofCmd{
				Proof: "test",
			},
		},
	}

	t.Logf("Running %d tests", len(tests))
	for i, test := range tests {
		// Marshal the command as created by the new static command
		// creation function.
		marshalled, err := btcjson.MarshalCmd("1.0", testID, test.staticCmd())
		if err != nil {
			t.Errorf("MarshalCmd #%d (%s) unexpected error: %v", i,
				test.name, err)
			continue
		}

		if !bytes.Equal(marshalled, []byte(test.marshalled)) {
			t.Errorf("Test #%d (%s) unexpected marshalled data - "+
				"got %s, want %s", i, test.name, marshalled,
				test.marshalled)
			t.Errorf("\n%s\n%s", marshalled, test.marshalled)
			continue
		}

		// Ensure the command is created without error via the generic
		// new command creation function.
		cmd, err := test.newCmd()
		if err != nil {
			t.Errorf("Test #%d (%s) unexpected NewCmd error: %v ",
				i, test.name, err)
		}

		// Marshal the command as created by the generic new command
		// creation function.
		marshalled, err = btcjson.MarshalCmd("1.0", testID, cmd)
		if err != nil {
			t.Errorf("MarshalCmd #%d (%s) unexpected error: %v", i,
				test.name, err)
			continue
		}

		if !bytes.Equal(marshalled, []byte(test.marshalled)) {
			t.Errorf("Test #%d (%s) unexpected marshalled data - "+
				"got %s, want %s", i, test.name, marshalled,
				test.marshalled)
			continue
		}

		var request btcjson.Request
		if err := json.Unmarshal(marshalled, &request); err != nil {
			t.Errorf("Test #%d (%s) unexpected error while "+
				"unmarshalling JSON-RPC request: %v", i,
				test.name, err)
			continue
		}

		cmd, err = btcjson.UnmarshalCmd(&request)
		if err != nil {
			t.Errorf("UnmarshalCmd #%d (%s) unexpected error: %v", i,
				test.name, err)
			continue
		}

		if !reflect.DeepEqual(cmd, test.unmarshalled) {
			t.Errorf("Test #%d (%s) unexpected unmarshalled command "+
				"- got %s, want %s", i, test.name,
				fmt.Sprintf("(%T) %+[1]v", cmd),
				fmt.Sprintf("(%T) %+[1]v\n", test.unmarshalled))
			continue
		}
	}
}

// TestChainSvrCmdErrors ensures any errors that occur in the command during
// custom mashal and unmarshal are as expected.
func TestChainSvrCmdErrors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		result     interface{}
		marshalled string
		err        error
	}{
		{
			name:       "template request with invalid type",
			result:     &btcjson.TemplateRequest{},
			marshalled: `{"mode":1}`,
			err:        &json.UnmarshalTypeError{},
		},
		{
			name:       "invalid template request sigoplimit field",
			result:     &btcjson.TemplateRequest{},
			marshalled: `{"sigoplimit":"invalid"}`,
			err:        btcjson.Error{ErrorCode: btcjson.ErrInvalidType},
		},
		{
			name:       "invalid template request sizelimit field",
			result:     &btcjson.TemplateRequest{},
			marshalled: `{"sizelimit":"invalid"}`,
			err:        btcjson.Error{ErrorCode: btcjson.ErrInvalidType},
		},
	}

	t.Logf("Running %d tests", len(tests))
	for i, test := range tests {
		err := json.Unmarshal([]byte(test.marshalled), &test.result)
		if reflect.TypeOf(err) != reflect.TypeOf(test.err) {
			t.Errorf("Test #%d (%s) wrong error - got %T (%v), "+
				"want %T", i, test.name, err, err, test.err)
			continue
		}

		if terr, ok := test.err.(btcjson.Error); ok {
			gotErrorCode := err.(btcjson.Error).ErrorCode
			if gotErrorCode != terr.ErrorCode {
				t.Errorf("Test #%d (%s) mismatched error code "+
					"- got %v (%v), want %v", i, test.name,
					gotErrorCode, terr, terr.ErrorCode)
				continue
			}
		}
	}
}

// TestVerbosityLevelUnmarshal ensures the getblock verbosity accepts a boolean
// or a non-negative integer and passes any level above 3 through for the
// command to treat as level 3.
func TestVerbosityLevelUnmarshal(t *testing.T) {
	t.Parallel()

	// A wanted level of -1 means the value must be rejected.
	tests := []struct {
		marshalled string
		want       btcjson.VerbosityLevel
	}{
		{"false", 0}, {"true", 1}, {"0", 0}, {"1", 1}, {"2", 2},
		{"3", 3}, {"4", 4}, {"-1", -1}, {"2.5", -1}, {`"3"`, -1},
		{"4294967296", -1},
	}
	for _, test := range tests {
		var level btcjson.VerbosityLevel
		err := json.Unmarshal([]byte(test.marshalled), &level)
		if (err != nil) != (test.want < 0) ||
			(err == nil && level != test.want) {

			t.Errorf("%s: unexpected result - got level %d, "+
				"error %v", test.marshalled, level, err)
		}
	}
}

// TestHashOrHeightUnmarshal ensures a getblockstats hash or height takes a
// string as a hash and an integer as a height, kept negative for the command
// to refuse as Bitcoin Cash Node does, and rejects anything else.
func TestHashOrHeightUnmarshal(t *testing.T) {
	t.Parallel()

	// A nil value means the value must be rejected.
	tests := []struct {
		marshalled string
		want       interface{}
	}{
		{"0", 0}, {"1000", 1000}, {"-1", -1}, {`"1000"`, "1000"},
		{`"00ff"`, "00ff"}, {"2147483647", 2147483647},
		{"2147483648", nil}, {"2.5", nil}, {"1e3", nil}, {"true", nil},
		{"null", nil}, {"[1]", nil}, {`{"height":1}`, nil},
	}
	for _, test := range tests {
		var hashOrHeight btcjson.HashOrHeight
		err := json.Unmarshal([]byte(test.marshalled), &hashOrHeight)
		if (err != nil) != (test.want == nil) ||
			(err == nil && hashOrHeight.Value != test.want) {

			t.Errorf("%s: unexpected result - got %#v, error %v",
				test.marshalled, hashOrHeight.Value, err)
		}
	}
}

// TestVerboseLevelUnmarshal ensures the verbose level of getrawtransaction and
// searchrawtransactions accepts a boolean or any 32-bit integer, which the
// commands check themselves, and nothing else.
func TestVerboseLevelUnmarshal(t *testing.T) {
	t.Parallel()

	tests := []struct {
		marshalled string
		want       btcjson.VerboseLevel
		ok         bool
	}{
		{"false", 0, true}, {"true", 1, true}, {"0", 0, true},
		{"1", 1, true}, {"2", 2, true}, {"3", 3, true}, {"-1", -1, true},
		{"2.5", 0, false}, {`"1"`, 0, false}, {"4294967296", 0, false},
		{"[]", 0, false},
	}
	for _, test := range tests {
		var level btcjson.VerboseLevel
		err := json.Unmarshal([]byte(test.marshalled), &level)
		if (err == nil) != test.ok || (err == nil && level != test.want) {
			t.Errorf("%s: unexpected result - got level %d, "+
				"error %v", test.marshalled, level, err)
		}
	}
}

// TestCreateRawTransactionTokenAmount ensures a token amount is kept exact
// from the request to the command, whether it is sent as a JSON integer or a
// string, and that amounts that are not whole non-negative numbers are
// rejected.
func TestCreateRawTransactionTokenAmount(t *testing.T) {
	t.Parallel()

	// A wanted amount of -1 means the value must be rejected.
	tests := []struct {
		amount string
		want   int64
	}{
		{`9007199254740993`, 9007199254740993},
		{`"9007199254740993"`, 9007199254740993},
		{`9223372036854775807`, 9223372036854775807},
		{`"9223372036854775807"`, 9223372036854775807},
		{`0`, 0},
		{`1.5`, -1},
		{`-1`, -1},
		{`"abc"`, -1},
	}
	for _, test := range tests {
		raw := `{"jsonrpc":"1.0","method":"createrawtransaction","params":` +
			`[[],{},[{"address":"a","category":"00","amount":` +
			test.amount + `}]],"id":1}`
		var req btcjson.Request
		if err := json.Unmarshal([]byte(raw), &req); err != nil {
			t.Errorf("%s: %v", test.amount, err)
			continue
		}
		cmd, err := btcjson.UnmarshalCmd(&req)
		if test.want < 0 {
			if err == nil {
				t.Errorf("%s: expected an error", test.amount)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", test.amount, err)
			continue
		}
		tokens := *cmd.(*btcjson.CreateRawTransactionCmd).CashTokens
		if len(tokens) != 1 || tokens[0].Amount != uint64(test.want) ||
			tokens[0].Address != "a" || tokens[0].Category != "00" {

			t.Errorf("%s: got %+v", test.amount, tokens)
		}
	}
}

// TestTransactionOutputCashTokenJSON ensures a cashtokens entry is marshalled
// with the names bchd documents and reads, without the capability and the
// commitment when they are empty, as for no NFT, and that an entry with Go's
// field names, as earlier clients sent it, still decodes to the same entry,
// with the amount as an integer or a string.
func TestTransactionOutputCashTokenJSON(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		token btcjson.TransactionOutputCashToken
		want  string
	}{{
		btcjson.TransactionOutputCashToken{Address: "a", Category: "00",
			Amount: 5},
		`{"address":"a","category":"00","amount":5}`,
	}, {
		btcjson.TransactionOutputCashToken{Address: "a", Category: "00",
			Capability: "mutable", Commitment: "ab"},
		`{"address":"a","category":"00","amount":0,"capability":"mutable",` +
			`"commitment":"ab"}`,
	}} {
		got, err := json.Marshal(test.token)
		if err != nil || string(got) != test.want {
			t.Errorf("%+v: got %s, err %v, want %s", test.token, got, err,
				test.want)
		}
		var back btcjson.TransactionOutputCashToken
		if err := json.Unmarshal(got, &back); err != nil || back != test.token {
			t.Errorf("%s: decoded %+v, err %v", got, back, err)
		}
	}

	want := btcjson.TransactionOutputCashToken{Address: "a", Category: "00",
		Amount: 18446744073709551615, Capability: "minting", Commitment: "ab"}
	for _, entry := range []string{
		`{"Address":"a","Category":"00","Amount":18446744073709551615,` +
			`"Capability":"minting","Commitment":"ab"}`,
		`{"Address":"a","Category":"00","Amount":"18446744073709551615",` +
			`"Capability":"minting","Commitment":"ab"}`,
		`{"address":"a","category":"00","amount":"18446744073709551615",` +
			`"capability":"minting","commitment":"ab"}`,
	} {
		var got btcjson.TransactionOutputCashToken
		if err := json.Unmarshal([]byte(entry), &got); err != nil || got != want {
			t.Errorf("%s: got %+v, err %v, want %+v", entry, got, err, want)
		}
	}
}

// TestGetDSProofParams checks the bool form of the verbosity, which maps
// true to 2, and the outpoint form of the query.
func TestGetDSProofParams(t *testing.T) {
	t.Parallel()

	tests := []struct {
		params    string
		outPoint  *btcjson.DSProofQueryOutPoint
		hash      string
		verbosity int
		wantErr   bool
	}{
		{`["ab", true]`, nil, "ab", 2, false},
		{`["ab", false]`, nil, "ab", 0, false},
		{`["ab", 3]`, nil, "ab", 3, false},
		{`[{"txid": "ab", "vout": 7}]`, &btcjson.DSProofQueryOutPoint{TxID: "ab", Vout: 7}, "", 2, false},
		{`[{"txid": "ab", "vout": -1}]`, &btcjson.DSProofQueryOutPoint{TxID: "ab", Vout: -1}, "", 2, false},
		{`[{"txid": "ab"}]`, nil, "", 2, true},
		{`[{"vout": 1}]`, nil, "", 2, true},
		{`[{"txid": "ab", "vout": 1.5}]`, nil, "", 2, true},
		{`[5]`, nil, "", 0, true},
		{`["ab", "x"]`, nil, "", 0, true},
	}
	for i, test := range tests {
		var params []json.RawMessage
		if err := json.Unmarshal([]byte(test.params), &params); err != nil {
			t.Fatal(err)
		}
		req := &btcjson.Request{Jsonrpc: "1.0", Method: "getdsproof", ID: 1, Params: params}
		cmd, err := btcjson.UnmarshalCmd(req)
		if err != nil {
			if !test.wantErr {
				t.Errorf("#%d: error %v", i, err)
			}
			continue
		}
		c := cmd.(*btcjson.GetDSProofCmd)
		if int(*c.Verbosity) != test.verbosity {
			t.Errorf("#%d: verbosity %d", i, *c.Verbosity)
		}
		if !c.Query.IsOutPoint() {
			if test.wantErr || string(c.Query) != test.hash {
				t.Errorf("#%d: query %q", i, c.Query)
			}
			continue
		}
		op, err := c.Query.OutPoint()
		if (err != nil) != test.wantErr {
			t.Errorf("#%d: outpoint error %v", i, err)
			continue
		}
		if err == nil && !reflect.DeepEqual(op, test.outPoint) {
			t.Errorf("#%d: outpoint %+v", i, op)
		}
	}
}
