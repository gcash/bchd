// Copyright (c) 2026 The bchd developers
// Use of this source code is governed by an ISC
// license that can be found in the LICENSE file.

package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/gcash/bchd/bchec"
	"github.com/gcash/bchd/bchrpc"
	"github.com/gcash/bchd/bchrpc/pb"
	"github.com/gcash/bchd/blockchain"
	"github.com/gcash/bchd/btcjson"
	"github.com/gcash/bchd/chaincfg"
	"github.com/gcash/bchd/internal/utxoscan"
	"github.com/gcash/bchd/txscript"
	"github.com/gcash/bchd/wire"
	"github.com/gcash/bchutil"
	"github.com/gcash/bchutil/hdkeychain"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

func testP2PKHScript(pubKey []byte) ([]byte, error) {
	return txscript.NewScriptBuilder().
		AddOp(txscript.OP_DUP).
		AddOp(txscript.OP_HASH160).
		AddData(bchutil.Hash160(pubKey)).
		AddOp(txscript.OP_EQUALVERIFY).
		AddOp(txscript.OP_CHECKSIG).
		Script()
}

func testP2PKScript(pubKey []byte) ([]byte, error) {
	return txscript.NewScriptBuilder().
		AddData(pubKey).
		AddOp(txscript.OP_CHECKSIG).
		Script()
}

func intPtr(v int) *int { return &v }

// newScanTxOutSetRequest returns the command with the scan objects, none when
// nil, encoded as a client sends them.
func newScanTxOutSetRequest(action string,
	objects []btcjson.ScantxoutsetScanObject) *scanTxOutSetRequest {

	req := &scanTxOutSetRequest{action: action}
	if objects == nil {
		return req
	}
	req.objects = &[]json.RawMessage{}
	for _, object := range objects {
		raw, err := json.Marshal(object)
		if err != nil {
			panic(err)
		}
		*req.objects = append(*req.objects, raw)
	}
	return req
}

func testPrivKey(t *testing.T, seed byte) *bchec.PrivateKey {
	t.Helper()
	key, _ := bchec.PrivKeyFromBytes(bchec.S256(), bytes.Repeat([]byte{seed}, 32))
	return key
}

func TestScantxoutsetRequestGate(t *testing.T) {
	request := func() *btcjson.Request {
		return &btcjson.Request{
			Jsonrpc: "1.0",
			Method:  "scantxoutset",
			Params: []json.RawMessage{
				json.RawMessage(`"status"`),
			},
			ID: json.RawMessage(`1`),
		}
	}

	// Disabled: refused at the request gate, before the handler.
	s := &rpcServer{}
	reply := s.processRequestFrom(request(), true, nil, "127.0.0.1:1")
	var parsed map[string]interface{}
	if err := json.Unmarshal(reply, &parsed); err != nil {
		t.Fatal(err)
	}
	if parsed["result"] != nil {
		t.Errorf("disabled result = %v, want null", parsed["result"])
	}
	errObj, _ := parsed["error"].(map[string]interface{})
	if errObj == nil || errObj["code"].(float64) != float64(btcjson.ErrRPCMethodDisabled) {
		t.Errorf("disabled error = %v, want code %d", parsed["error"],
			btcjson.ErrRPCMethodDisabled)
	}

	// Enabled for loopback: status with no scan running answers null.
	s.cfg.ScanTxOutSet = true
	reply = s.processRequestFrom(request(), true, nil, "127.0.0.1:1")
	parsed = nil
	if err := json.Unmarshal(reply, &parsed); err != nil {
		t.Fatal(err)
	}
	if parsed["error"] != nil {
		t.Errorf("enabled status returned error %v", parsed["error"])
	}
	if result, ok := parsed["result"]; !ok || result != nil {
		t.Errorf("enabled status result = %v (present %v), want null",
			parsed["result"], ok)
	}

	// Non-loopback caller is refused.
	reply = s.processRequestFrom(request(), true, nil, "10.0.0.1:1")
	parsed = nil
	if err := json.Unmarshal(reply, &parsed); err != nil {
		t.Fatal(err)
	}
	if parsed["error"] == nil {
		t.Errorf("non-loopback caller was answered: %s", reply)
	}
}

func TestScantxoutsetHandlerState(t *testing.T) {
	s := &rpcServer{cfg: rpcserverConfig{ChainParams: &chaincfg.MainNetParams}}
	s.cfg.Chain = newTestChain(t)
	mgr := s.scanTxOutSetManager()

	result, err := handleScantxoutset(s,
		newScanTxOutSetRequest("status", nil), nil)
	if result != nil || err != nil {
		t.Fatalf("status with no scan: got %v, %v", result, err)
	}
	result, err = handleScantxoutset(s,
		newScanTxOutSetRequest("abort", nil), nil)
	if aborted, ok := result.(bool); !ok || aborted || err != nil {
		t.Fatalf("abort with no scan: got %v, %v, want false", result, err)
	}

	// So many keys that the scan is still deriving them when it is aborted.
	root, err := hdkeychain.NewMaster(bytes.Repeat([]byte{3}, 32),
		&chaincfg.MainNetParams)
	if err != nil {
		t.Fatal(err)
	}
	type answer struct {
		result interface{}
		err    error
	}
	started := make(chan answer, 1)
	go func() {
		result, err := handleScantxoutset(s,
			newScanTxOutSetRequest("start",
				[]btcjson.ScantxoutsetScanObject{{
					Desc:  "pkh(" + root.String() + "/*)",
					Range: intPtr(1000000),
				}}), nil)
		started <- answer{result, err}
	}()
	for running := false; !running; running, _ = mgr.Status() {
		time.Sleep(time.Millisecond)
	}

	result, err = handleScantxoutset(s,
		newScanTxOutSetRequest("status", nil), nil)
	status, ok := result.(*btcjson.ScantxoutsetStatusResult)
	if !ok || status.Progress != 0 || err != nil {
		t.Fatalf("status while scanning: got %v, %v", result, err)
	}
	_, err = handleScantxoutset(s, newScanTxOutSetRequest("start",
		[]btcjson.ScantxoutsetScanObject{{Desc: "raw(51)"}}), nil)
	assertRPCError(t, "start while scanning", err,
		btcjson.ErrRPCInvalidParameter,
		"Scan already in progress, use action \"abort\" or \"status\"")

	// The scan in progress is reported before the scan objects are looked at.
	for _, objects := range []*[]json.RawMessage{
		nil,
		{json.RawMessage(`5`)},
		{json.RawMessage(`"nope(x)"`)},
	} {
		_, err = handleScantxoutset(s, &scanTxOutSetRequest{
			action: "start", objects: objects}, nil)
		assertRPCError(t, "bad start while scanning", err,
			btcjson.ErrRPCInvalidParameter,
			"Scan already in progress, use action \"abort\" or \"status\"")
	}

	result, err = handleScantxoutset(s,
		newScanTxOutSetRequest("abort", nil), nil)
	if aborted, ok := result.(bool); !ok || !aborted || err != nil {
		t.Fatalf("abort while scanning: got %v, %v, want true", result, err)
	}
	ended := <-started
	scan, ok := ended.result.(*btcjson.ScantxoutsetResult)
	if !ok || scan.Success || scan.Unspents == nil || ended.err != nil ||
		scan.BestBlock != chaincfg.RegressionNetParams.GenesisHash.String() {

		t.Fatalf("aborted scan: got %+v, %v", ended.result, ended.err)
	}
	result, err = handleScantxoutset(s,
		newScanTxOutSetRequest("abort", nil), nil)
	if aborted, ok := result.(bool); !ok || aborted || err != nil {
		t.Fatalf("abort after the scan: got %v, %v, want false", result, err)
	}

	mgr.Stop()
	_, err = handleScantxoutset(s, newScanTxOutSetRequest("start",
		[]btcjson.ScantxoutsetScanObject{{Desc: "raw(51)"}}), nil)
	assertRPCError(t, "start while stopping", err, btcjson.ErrRPCMisc,
		"server shutting down")
}

func TestScantxoutsetHandlerValidation(t *testing.T) {
	params := &chaincfg.MainNetParams
	root, err := hdkeychain.NewMaster(bytes.Repeat([]byte{3}, 32), params)
	if err != nil {
		t.Fatal(err)
	}
	rootPub, err := root.Neuter()
	if err != nil {
		t.Fatal(err)
	}
	xpub := rootPub.String()
	s := &rpcServer{cfg: rpcserverConfig{
		ChainParams:  params,
		ScanTxOutSet: true,
	}}

	call := func(cmd *scanTxOutSetRequest) (interface{}, error) {
		return handleScantxoutset(s, cmd, nil)
	}

	_, err = call(newScanTxOutSetRequest("bogus", nil))
	assertRPCError(t, "bogus action", err,
		btcjson.ErrRPCInvalidParameter, "Invalid command")

	_, err = call(newScanTxOutSetRequest("start", nil))
	assertRPCError(t, "missing scanobjects", err,
		btcjson.ErrRPCInvalidParameter,
		"scanobjects is required for start")

	_, err = call(newScanTxOutSetRequest("start",
		[]btcjson.ScantxoutsetScanObject{{Desc: "raw()", Range: intPtr(-1)}}))
	assertRPCError(t, "negative range", err,
		btcjson.ErrRPCInvalidParameter, "range out of range")

	_, err = call(newScanTxOutSetRequest("start",
		[]btcjson.ScantxoutsetScanObject{{Desc: "raw()", Range: intPtr(1000001)}}))
	assertRPCError(t, "large range", err,
		btcjson.ErrRPCInvalidParameter, "range out of range")

	_, err = call(newScanTxOutSetRequest("start",
		[]btcjson.ScantxoutsetScanObject{{Desc: "nope(x)"}}))
	assertRPCError(t, "invalid descriptor", err,
		btcjson.ErrRPCInvalidAddressOrKey, "Invalid descriptor 'nope(x)'")

	hardDesc := "pkh(" + xpub + "/0')"
	_, err = call(newScanTxOutSetRequest("start",
		[]btcjson.ScantxoutsetScanObject{{Desc: hardDesc}}))
	assertRPCError(t, "hardened xpub", err,
		btcjson.ErrRPCInvalidAddressOrKey,
		"Cannot derive script without private keys: '"+hardDesc+"'")
}

// TestScantxoutsetRequestErrors checks the codes and messages of malformed
// requests, which are those of BCHN.
func TestScantxoutsetRequestErrors(t *testing.T) {
	s := &rpcServer{cfg: rpcserverConfig{
		ChainParams:  &chaincfg.MainNetParams,
		ScanTxOutSet: true,
	}}
	const (
		badObject = "Scan object needs to be either a string or an object"
		noDesc    = "Descriptor needs to be provided in scan object"
	)
	for _, test := range []struct {
		params string
		code   btcjson.RPCErrorCode
		want   string
	}{
		{`[]`, -8, "Failed to parse request: wrong number of params " +
			"(expected between 1 and 2, received 0)"},
		{`["start",[],1]`, -8, "Failed to parse request: wrong number of " +
			"params (expected between 1 and 2, received 3)"},
		{`[5]`, -3, "Expected type string at index 0, got number"},
		{`[null]`, -3, "Expected type string at index 0, got null"},
		{`["start","raw(51)"]`, -3, "Expected type array at index 1, got string"},
		{`["start",{"desc":"raw(51)"}]`, -3,
			"Expected type array at index 1, got object"},
		{`["start",true]`, -3, "Expected type array at index 1, got true"},
		{`["status",false]`, -3, "Expected type array at index 1, got false"},
		{`["stop"]`, -8, "Invalid command"},
		{`["start"]`, -8, "scanobjects is required for start"},
		{`["start",[5]]`, -8, badObject},
		{`["start",[null]]`, -8, badObject},
		{`["start",[["raw(51)"]]]`, -8, badObject},
		{`["start",[{}]]`, -8, noDesc},
		{`["start",[{"desc":null}]]`, -8, noDesc},
		{`["start",[{"Desc":"raw(51)"}]]`, -8, noDesc},
		{`["start",[{"desc":5}]]`, -1, "JSON value is not a string as expected"},
		{`["start",[{"desc":"raw(51)","range":"5"}]]`, -1,
			"JSON value is not an integer as expected"},
		{`["start",[{"desc":"raw(51)","range":1.5}]]`, -1,
			"JSON integer out of range"},
		{`["start",[{"desc":"raw(51)","range":2147483648}]]`, -1,
			"JSON integer out of range"},
		{`["start",[{"desc":"raw(51)","range":2147483647}]]`, -8,
			"range out of range"},
		// The scan objects are checked in order.
		{`["start",["nope(x)",5]]`, -5, "Invalid descriptor 'nope(x)'"},
		{`["start",["raw(51)",{"desc":"nope(y)","range":null}]]`, -5,
			"Invalid descriptor 'nope(y)'"},
	} {
		var params []json.RawMessage
		if err := json.Unmarshal([]byte(test.params), &params); err != nil {
			t.Fatal(err)
		}
		reply := s.processRequestFrom(&btcjson.Request{
			Jsonrpc: "1.0",
			Method:  "scantxoutset",
			Params:  params,
			ID:      1,
		}, true, nil, "127.0.0.1:1")
		var parsed struct{ Error *btcjson.RPCError }
		if err := json.Unmarshal(reply, &parsed); err != nil {
			t.Fatal(err)
		}
		if parsed.Error == nil || parsed.Error.Code != test.code ||
			parsed.Error.Message != test.want {
			t.Errorf("%s: reply %s, want error %d %q", test.params, reply,
				test.code, test.want)
		}
	}

	err := scanTxOutSetError(blockchain.ErrFastSyncUnfinished, "")
	assertRPCError(t, "fast sync", err,
		btcjson.ErrRPCClientInInitialDownload,
		"fast sync has not finished downloading the unspent output set")
}

// TestWsCloseNotifier checks that of the standard methods only a scan is told
// that the websocket client is gone.
func TestWsCloseNotifier(t *testing.T) {
	c := &wsClient{quit: make(chan struct{})}
	if got := c.closeNotifier("getblocktemplate"); got != nil {
		t.Error("a getblocktemplate long poll is told of the client's quit")
	}
	close(c.quit)
	select {
	case <-c.closeNotifier("scantxoutset"):
	default:
		t.Error("a scan is not told of the client's quit")
	}
}

func TestScantxoutsetScan(t *testing.T) {
	chain, db := newRPCTestChain(t)
	params := &chaincfg.RegressionNetParams

	first := mineTestBlock(t, chain, nil)
	for range params.CoinbaseMaturity {
		mineTestBlock(t, chain, nil)
	}

	priv := testPrivKey(t, 5)
	pub := priv.PubKey().SerializeCompressed()
	pkhScript, err := testP2PKHScript(pub)
	if err != nil {
		t.Fatal(err)
	}
	addr, err := bchutil.NewAddressPubKeyHash(bchutil.Hash160(pub), params)
	if err != nil {
		t.Fatal(err)
	}
	p2pkScript, err := testP2PKScript(pub)
	if err != nil {
		t.Fatal(err)
	}
	rawScript := []byte{txscript.OP_2, txscript.OP_DROP, txscript.OP_TRUE}

	coinbase := first.Transactions()[0]
	coin := wire.OutPoint{Hash: *coinbase.Hash(), Index: 0}
	// A token category created in its first input's transaction must equal
	// that input's outpoint hash when its index is 0.
	category := coin.Hash
	amount := uint64(7)
	commitment := []byte{0xbe, 0xef}
	capability := byte(wire.MUTABLE)
	tokenData, err := wire.NewTokenData(category, &amount, &commitment,
		&capability)
	if err != nil {
		t.Fatal(err)
	}

	// A ranged descriptor whose child at index 5 is funded.
	rootPriv, err := hdkeychain.NewMaster(bytes.Repeat([]byte{9}, 32), params)
	if err != nil {
		t.Fatal(err)
	}
	rootPub, err := rootPriv.Neuter()
	if err != nil {
		t.Fatal(err)
	}
	child, err := rootPriv.Child(0)
	if err != nil {
		t.Fatal(err)
	}
	child, err = child.Child(5)
	if err != nil {
		t.Fatal(err)
	}
	childKey, err := child.ECPubKey()
	if err != nil {
		t.Fatal(err)
	}
	childScript, err := testP2PKHScript(childKey.SerializeCompressed())
	if err != nil {
		t.Fatal(err)
	}

	spend := wire.NewMsgTx(1)
	spend.AddTxIn(wire.NewTxIn(&coin, nil))
	// vout 0: P2PKH, matches addr(), pkh() and combo().
	spend.AddTxOut(wire.NewTxOut(100_000, pkhScript, wire.TokenData{}))
	// vout 1: raw script, no token.
	spend.AddTxOut(wire.NewTxOut(200_000, rawScript, wire.TokenData{}))
	// vout 2: raw script with a fungible token and a mutable NFT.
	spend.AddTxOut(wire.NewTxOut(300_000, rawScript, *tokenData))
	// vout 3: P2PK, matches combo() only.
	spend.AddTxOut(wire.NewTxOut(150_000, p2pkScript, wire.TokenData{}))
	// vout 4: ranged descriptor child at index 5.
	spend.AddTxOut(wire.NewTxOut(400_000, childScript, wire.TokenData{}))
	mineTestBlock(t, chain, nil, spend)

	s := &rpcServer{cfg: rpcserverConfig{
		ChainParams:           params,
		Chain:                 chain,
		DB:                    db,
		ScanTxOutSet:          true,
		ScanTxOutSetAllowNets: utxoscan.DefaultAllowNets(),
	}}
	scan := func(desc string) *btcjson.ScantxoutsetResult {
		t.Helper()
		result, err := handleScantxoutset(s, newScanTxOutSetRequest("start",
			[]btcjson.ScantxoutsetScanObject{{Desc: desc}}), nil)
		if err != nil {
			t.Fatalf("%s: %v", desc, err)
		}
		return result.(*btcjson.ScantxoutsetResult)
	}

	// addr() finds vout 0.
	tipHash := chain.BestSnapshot().Hash.String()
	res := scan("addr(" + addr.EncodeAddress() + ")")
	if !res.Success || len(res.Unspents) != 1 {
		t.Fatalf("addr scan: %+v", res)
	}
	if res.Height != 102 || res.Ticks != 61200 || res.BestBlock != tipHash {
		t.Errorf("addr scan at tip %d, ticks %d, %s, want 102, 61200, %s",
			res.Height, res.Ticks, res.BestBlock, tipHash)
	}
	u := res.Unspents[0]
	if u.Txid != spend.TxHash().String() || u.Vout != 0 ||
		u.ScriptPubKey != hex.EncodeToString(pkhScript) ||
		u.Amount != 0.001 || u.Coinbase || u.Height != 102 ||
		u.Ticks != 61200 || u.BlockHash != tipHash ||
		u.Confirmations != 1 || u.ConfirmationsTicks != 600 {
		t.Errorf("addr unspent = %+v", u)
	}
	if res.TotalAmount != 0.001 {
		t.Errorf("addr total = %v, want 0.001", res.TotalAmount)
	}
	if u.TokenData != nil {
		t.Errorf("addr unspent has tokenData: %+v", u.TokenData)
	}

	// pkh() finds vout 0, combo() finds vout 0 and the P2PK vout 3.
	pkhRes := scan("pkh(" + hex.EncodeToString(pub) + ")")
	if len(pkhRes.Unspents) != 1 || pkhRes.Unspents[0].Vout != 0 {
		t.Errorf("pkh scan: %+v", pkhRes)
	}
	comboRes := scan("combo(" + hex.EncodeToString(pub) + ")")
	if len(comboRes.Unspents) != 2 || comboRes.TotalAmount != 0.0025 {
		t.Errorf("combo scan: %+v", comboRes)
	}

	// raw() finds vout 1 and token vout 2; the token output must carry
	// tokenData and be totaled by category.
	rawRes := scan("raw(" + hex.EncodeToString(rawScript) + ")")
	if len(rawRes.Unspents) != 2 || rawRes.TotalAmount != 0.005 {
		t.Fatalf("raw scan: %+v", rawRes)
	}
	var tokenUnspent *btcjson.ScantxoutsetUnspent
	for i := range rawRes.Unspents {
		if rawRes.Unspents[i].Vout == 2 {
			tokenUnspent = &rawRes.Unspents[i]
		}
	}
	if tokenUnspent == nil || tokenUnspent.TokenData == nil {
		t.Fatalf("token unspent missing tokenData: %+v", rawRes.Unspents)
	}
	categoryHex := category.String()
	wantToken := btcjson.TokenDataResult{
		Category: categoryHex,
		Amount:   "7",
		NFT: &btcjson.NFTResult{
			Capability: "mutable",
			Commitment: "beef",
		},
	}
	gotToken := *tokenUnspent.TokenData
	if gotToken.Category != wantToken.Category ||
		gotToken.Amount != wantToken.Amount || gotToken.NFT == nil ||
		*gotToken.NFT != *wantToken.NFT {
		t.Errorf("tokenData = %+v, want %+v", gotToken, wantToken)
	}
	if got := rawRes.TokenTotalAmounts[categoryHex]; got != "7" {
		t.Errorf("token_total_amounts = %v, want %s: \"7\"",
			rawRes.TokenTotalAmounts, categoryHex)
	}

	// tok() finds the token output by category.
	tokRes := scan("tok(" + categoryHex + ")")
	if len(tokRes.Unspents) != 1 || tokRes.Unspents[0].Vout != 2 ||
		tokRes.TotalAmount != 0.003 {
		t.Errorf("tok scan: %+v", tokRes)
	}

	// A ranged descriptor with range 5 includes child 5; range 4 does not.
	rangeScan := func(r int) *btcjson.ScantxoutsetResult {
		t.Helper()
		result, err := handleScantxoutset(s,
			newScanTxOutSetRequest("start", []btcjson.ScantxoutsetScanObject{{
				Desc:  "pkh(" + rootPub.String() + "/0/*)",
				Range: intPtr(r),
			}}), nil)
		if err != nil {
			t.Fatal(err)
		}
		return result.(*btcjson.ScantxoutsetResult)
	}
	found := rangeScan(5)
	if len(found.Unspents) != 1 || found.Unspents[0].Vout != 4 ||
		found.TotalAmount != 0.004 {
		t.Errorf("range 5 scan: %+v", found)
	}
	if missed := rangeScan(4); len(missed.Unspents) != 0 {
		t.Errorf("range 4 scan found %+v", missed.Unspents)
	}

	// A scan matching nothing succeeds with an empty, non-nil list.
	empty := scan("raw(5151)")
	if !empty.Success || empty.SearchedItems == 0 ||
		empty.Unspents == nil || len(empty.Unspents) != 0 ||
		empty.TotalAmount != 0 || empty.TokenTotalAmounts != nil {
		t.Errorf("empty scan: %+v", empty)
	}
	if empty.SearchedItems <= 0 {
		t.Errorf("searched_items = %d", empty.SearchedItems)
	}

	// After the scan finishes, status answers null and abort false.
	result, err := handleScantxoutset(s,
		newScanTxOutSetRequest("status", nil), nil)
	if result != nil || err != nil {
		t.Errorf("status after scan: %v, %v", result, err)
	}
	result, err = handleScantxoutset(s,
		newScanTxOutSetRequest("abort", nil), nil)
	if aborted, ok := result.(bool); !ok || aborted || err != nil {
		t.Errorf("abort after scan: %v, %v", result, err)
	}
}

// TestScanTxOutSetGrpcWeb checks over the gRPC listener that ScanTxOutSet
// answers a native client on loopback, and refuses the pages of a browser there.
func TestScanTxOutSetGrpcWeb(t *testing.T) {
	addr, _ := startGrpcTest(t, 30*time.Second, func(gs *grpc.Server) {
		bchrpc.NewGrpcServer(&bchrpc.GrpcServerConfig{
			Server:       gs,
			ChainParams:  &chaincfg.MainNetParams,
			ScanTxOutSet: true,
		})
	})

	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(
		credentials.NewTLS(&tls.Config{InsecureSkipVerify: true})))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	client := pb.NewBchrpcClient(conn)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	request := &pb.ScanTxOutSetRequest{Action: "status"}
	if _, err := client.ScanTxOutSet(ctx, request); err != nil {
		t.Errorf("native call: %v", err)
	}
	_, err = client.ScanTxOutSet(metadata.AppendToOutgoingContext(ctx,
		"origin", "https://wallet.example"), request)
	if status.Code(err) != codes.FailedPrecondition {
		t.Errorf("native call with an origin: %v", err)
	}

	message, err := proto.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	frame := binary.BigEndian.AppendUint32([]byte{0}, uint32(len(message)))
	frame = append(frame, message...)
	web := &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
	}}
	defer web.CloseIdleConnections()
	for _, contentType := range []string{"application/grpc-web+proto",
		"application/grpc-web-text"} {
		for _, headers := range []map[string]string{
			{},
			{"X-Grpc-Web": "1"},
			{"X-Grpc-Web": "1", "Origin": "https://wallet.example"},
		} {
			body := frame
			if contentType == "application/grpc-web-text" {
				body = []byte(base64.StdEncoding.EncodeToString(frame))
			}
			req, err := http.NewRequest("POST",
				"https://"+addr+"/pb.bchrpc/ScanTxOutSet", bytes.NewReader(body))
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Content-Type", contentType)
			for name, value := range headers {
				req.Header.Set(name, value)
			}
			resp, err := web.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			want := strconv.Itoa(int(codes.FailedPrecondition))
			if got := resp.Header.Get("Grpc-Status"); got != want {
				t.Errorf("%s call with headers %v: status %q, want %s",
					contentType, headers, got, want)
			}
		}
	}
}
