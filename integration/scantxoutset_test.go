// Copyright (c) 2026 The bchd developers
// Use of this source code is governed by an ISC
// license that can be found in the LICENSE file.

//go:build rpctest

package integration

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"github.com/gcash/bchd/bchec"
	"github.com/gcash/bchd/btcjson"
	"github.com/gcash/bchd/chaincfg"
	"github.com/gcash/bchd/integration/rpctest"
	"github.com/gcash/bchd/txscript"
	"github.com/gcash/bchd/wire"
	"github.com/gcash/bchutil"
)

func scanTxOutSetCall(t *testing.T, h *rpctest.Harness, action string,
	objects []btcjson.ScantxoutsetScanObject) (json.RawMessage, error) {
	t.Helper()
	params := []json.RawMessage{json.RawMessage(strconv.Quote(action))}
	if objects != nil {
		marshalled, err := json.Marshal(objects)
		if err != nil {
			t.Fatal(err)
		}
		params = append(params, marshalled)
	}
	return h.Node.RawRequest("scantxoutset", params)
}

func TestScanTxOutSetRPC(t *testing.T) {
	t.Parallel()

	h, err := rpctest.New(&chaincfg.RegressionNetParams, nil,
		[]string{"--scantxoutset"})
	if err != nil {
		t.Fatalf("unable to create harness: %v", err)
	}
	defer h.TearDown()
	if err := h.SetUp(true, 2); err != nil {
		t.Fatalf("unable to setup test chain: %v", err)
	}

	// status with no scan returns null and abort returns false.
	raw, err := scanTxOutSetCall(t, h, "status", nil)
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if strings.TrimSpace(string(raw)) != "null" {
		t.Errorf("status with no scan = %s, want null", raw)
	}
	raw, err = scanTxOutSetCall(t, h, "abort", nil)
	if err != nil {
		t.Fatalf("abort: %v", err)
	}
	if strings.TrimSpace(string(raw)) != "false" {
		t.Errorf("abort with no scan = %s, want false", raw)
	}

	// A key whose P2PKH and P2PK scripts we will look for.
	privKey, _ := bchec.PrivKeyFromBytes(bchec.S256(),
		bytes.Repeat([]byte{0x31}, 32))
	pubKey := privKey.PubKey().SerializeCompressed()
	pkhScript, err := txscript.NewScriptBuilder().
		AddOp(txscript.OP_DUP).
		AddOp(txscript.OP_HASH160).
		AddData(bchutil.Hash160(pubKey)).
		AddOp(txscript.OP_EQUALVERIFY).
		AddOp(txscript.OP_CHECKSIG).
		Script()
	if err != nil {
		t.Fatal(err)
	}
	p2pkScript, err := txscript.NewScriptBuilder().
		AddData(pubKey).AddOp(txscript.OP_CHECKSIG).Script()
	if err != nil {
		t.Fatal(err)
	}
	params := &chaincfg.RegressionNetParams
	addr, err := bchutil.NewAddressPubKeyHash(bchutil.Hash160(pubKey), params)
	if err != nil {
		t.Fatal(err)
	}

	// Fund two outputs: vout 0 pays to the P2PKH address, later spent into
	// a token output, and vout 1 pays to the P2PK script, which stays
	// unspent.
	const fundingValue = 1 * bchutil.SatoshiPerBitcoin
	const p2pkValue = 5e7
	fundingTx, err := h.CreateTransaction([]*wire.TxOut{
		wire.NewTxOut(fundingValue, pkhScript, wire.TokenData{}),
		wire.NewTxOut(p2pkValue, p2pkScript, wire.TokenData{}),
	}, 10, true)
	if err != nil {
		t.Fatalf("create funding transaction: %v", err)
	}
	if _, err := h.Node.SendRawTransaction(fundingTx, true); err != nil {
		t.Fatalf("broadcast funding transaction: %v", err)
	}
	if _, err := h.Node.Generate(1); err != nil {
		t.Fatalf("mine funding transaction: %v", err)
	}
	if err := h.WaitForWallet(); err != nil {
		t.Fatal(err)
	}
	fundingTxID := fundingTx.TxHash()
	_, height, err := h.Node.GetBestBlock()
	if err != nil {
		t.Fatal(err)
	}
	fundingHeight := height

	// Spend vout 0 into a token output whose category is the vout 0
	// transaction hash, as CashTokens genesis requires for an input
	// outpoint of index 0.
	tokenAmount := uint64(7)
	commitment := []byte{0xbe, 0xef}
	capability := byte(wire.MUTABLE)
	tokenData, err := wire.NewTokenData([32]byte(fundingTxID),
		&tokenAmount, &commitment, &capability)
	if err != nil {
		t.Fatal(err)
	}
	const tokenFee = 10000
	tokenTx := wire.NewMsgTx(1)
	tokenTx.AddTxIn(wire.NewTxIn(&wire.OutPoint{Hash: fundingTxID}, nil))
	tokenTx.AddTxOut(wire.NewTxOut(fundingValue-tokenFee, pkhScript,
		*tokenData))
	sigScript, err := txscript.SignatureScript(tokenTx, 0, fundingValue,
		pkhScript, txscript.SigHashAll, privKey, true)
	if err != nil {
		t.Fatal(err)
	}
	tokenTx.TxIn[0].SignatureScript = sigScript
	if _, err := h.Node.SendRawTransaction(tokenTx, true); err != nil {
		t.Fatalf("broadcast token transaction: %v", err)
	}
	if _, err := h.Node.Generate(1); err != nil {
		t.Fatalf("mine token transaction: %v", err)
	}
	tip, height, err := h.Node.GetBestBlock()
	if err != nil {
		t.Fatal(err)
	}
	tokenHeight := height

	// The harness can run with 10-minute and with 1-minute blocks.
	sched, err := h.TickSchedule(tip, height)
	if err != nil {
		t.Fatal(err)
	}
	fundingTicks := sched.HeightToTicks(fundingHeight)
	confirmationsTicks := sched.HeightToTicks(tokenHeight) - fundingTicks +
		sched.BlockInterval(fundingHeight)
	tokenTxID := tokenTx.TxHash()

	start := func(objects ...btcjson.ScantxoutsetScanObject) *btcjson.ScantxoutsetResult {
		t.Helper()
		raw, err := scanTxOutSetCall(t, h, "start", objects)
		if err != nil {
			t.Fatalf("start %+v: %v", objects, err)
		}
		var result btcjson.ScantxoutsetResult
		if err := json.Unmarshal(raw, &result); err != nil {
			t.Fatalf("decode result %s: %v", raw, err)
		}
		return &result
	}

	pubKeyHex := hex.EncodeToString(pubKey)
	pkhHex := hex.EncodeToString(pkhScript)
	p2pkHex := hex.EncodeToString(p2pkScript)

	// raw(p2pk script) finds the unspent P2PK output at the funding height.
	rawRes := start(btcjson.ScantxoutsetScanObject{Desc: "raw(" + p2pkHex + ")"})
	if !rawRes.Success || len(rawRes.Unspents) != 1 {
		t.Fatalf("raw scan = %+v", rawRes)
	}
	unspent := rawRes.Unspents[0]
	if unspent.Txid != fundingTxID.String() || unspent.Vout != 1 ||
		unspent.ScriptPubKey != p2pkHex ||
		unspent.Amount != 0.5 || unspent.Height != fundingHeight ||
		unspent.Ticks != fundingTicks || unspent.Confirmations != 2 ||
		unspent.ConfirmationsTicks != confirmationsTicks ||
		unspent.TokenData != nil {
		t.Errorf("raw unspent = %+v", unspent)
	}

	// addr(), pkh() and combo() find the token output by its script, and
	// combo() also finds the P2PK output.
	addrRes := start(btcjson.ScantxoutsetScanObject{
		Desc: "addr(" + addr.EncodeAddress() + ")",
	})
	if len(addrRes.Unspents) != 1 {
		t.Fatalf("addr scan = %+v", addrRes)
	}
	unspent = addrRes.Unspents[0]
	tokenValue := bchutil.Amount(fundingValue - tokenFee).ToBCH()
	if unspent.Txid != tokenTxID.String() || unspent.Vout != 0 ||
		unspent.ScriptPubKey != pkhHex || unspent.Amount != tokenValue ||
		unspent.Height != tokenHeight || unspent.TokenData == nil {
		t.Errorf("addr unspent = %+v", unspent)
	}
	if unspent.TokenData != nil {
		wantToken := btcjson.TokenDataResult{
			Category: fundingTxID.String(),
			Amount:   "7",
			NFT: &btcjson.NFTResult{
				Capability: "mutable",
				Commitment: "beef",
			},
		}
		got := *unspent.TokenData
		if got.Category != wantToken.Category ||
			got.Amount != wantToken.Amount || got.NFT == nil ||
			*got.NFT != *wantToken.NFT {
			t.Errorf("tokenData = %+v, want %+v", got, wantToken)
		}
	}
	if got := addrRes.TokenTotalAmounts[fundingTxID.String()]; got != "7" {
		t.Errorf("token_total_amounts = %+v, want %q: \"7\"",
			addrRes.TokenTotalAmounts, fundingTxID)
	}

	pkhRes := start(btcjson.ScantxoutsetScanObject{Desc: "pkh(" + pubKeyHex + ")"})
	if len(pkhRes.Unspents) != 1 ||
		pkhRes.Unspents[0].Txid != tokenTxID.String() {
		t.Errorf("pkh scan = %+v", pkhRes)
	}
	comboRes := start(btcjson.ScantxoutsetScanObject{
		Desc: "combo(" + pubKeyHex + ")",
	})
	if len(comboRes.Unspents) != 2 {
		t.Errorf("combo scan = %+v", comboRes)
	}

	// tok() finds the token output by category.
	categoryHex := fundingTxID.String()
	tokRes := start(btcjson.ScantxoutsetScanObject{Desc: "tok(" + categoryHex + ")"})
	if len(tokRes.Unspents) != 1 ||
		tokRes.Unspents[0].Txid != tokenTxID.String() ||
		tokRes.Unspents[0].TokenData == nil {
		t.Errorf("tok scan = %+v", tokRes)
	}

	// The node without --scantxoutset refuses the call.
	disabled, err := rpctest.New(&chaincfg.RegressionNetParams, nil, nil)
	if err != nil {
		t.Fatalf("unable to create disabled harness: %v", err)
	}
	defer disabled.TearDown()
	if err := disabled.SetUp(false, 0); err != nil {
		t.Fatalf("unable to setup disabled harness: %v", err)
	}
	if _, err := scanTxOutSetCall(t, disabled, "status", nil); err == nil ||
		!strings.Contains(err.Error(), "disabled") {
		t.Errorf("disabled node returned %v, want a disabled error", err)
	}
}
