// Copyright (c) 2026 The bchd developers
// Use of this source code is governed by an ISC
// license that can be found in the LICENSE file.

package bchrpc

import (
	"bytes"
	"context"
	"net"
	"testing"
	"time"

	"github.com/gcash/bchd/bchec"
	"github.com/gcash/bchd/bchrpc/pb"
	"github.com/gcash/bchd/blockchain"
	"github.com/gcash/bchd/chaincfg"
	"github.com/gcash/bchd/chaincfg/chainhash"
	"github.com/gcash/bchd/internal/utxoscan"
	"github.com/gcash/bchd/txscript"
	"github.com/gcash/bchd/wire"
	"github.com/gcash/bchutil"
	"github.com/gcash/bchutil/hdkeychain"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/status"
)

func scanPeerCtx(ip string) context.Context {
	return peer.NewContext(context.Background(), &peer.Peer{
		Addr: &net.TCPAddr{IP: net.ParseIP(ip), Port: 1234},
	})
}

func TestScanTxOutSetGateAndState(t *testing.T) {
	s := &GrpcServer{
		chainParams:     &chaincfg.MainNetParams,
		scanTxOutSetMgr: &utxoscan.Manager{},
	}

	// Disabled by default.
	_, err := s.ScanTxOutSet(scanPeerCtx("127.0.0.1"),
		&pb.ScanTxOutSetRequest{Action: "status"})
	if status.Code(err) != codes.FailedPrecondition ||
		!bytes.Contains([]byte(status.Convert(err).Message()), []byte("disabled")) {
		t.Fatalf("disabled call: %v", err)
	}

	s.scanTxOutSet = true
	// Loopback allowed by default; other addresses refused.
	if _, err := s.ScanTxOutSet(scanPeerCtx("10.0.0.1"),
		&pb.ScanTxOutSetRequest{Action: "status"}); status.Code(err) != codes.FailedPrecondition {
		t.Fatalf("non-loopback call: %v", err)
	}
	allowed, err := utxoscan.ParseAllowNets([]string{"10.0.0.5"})
	if err != nil {
		t.Fatal(err)
	}
	s.scanTxOutSetAllowNets = allowed
	if _, err := s.ScanTxOutSet(scanPeerCtx("10.0.0.5"),
		&pb.ScanTxOutSetRequest{Action: "status"}); err != nil {
		t.Fatalf("allowlisted call: %v", err)
	}
	s.scanTxOutSetAllowNets = nil

	// Status when idle and abort when idle.
	resp, err := s.ScanTxOutSet(scanPeerCtx("127.0.0.1"),
		&pb.ScanTxOutSetRequest{Action: "status"})
	if err != nil {
		t.Fatal(err)
	}
	st := resp.GetStatus()
	if st == nil || st.Running || st.Progress != 0 {
		t.Errorf("idle status = %+v", resp.GetResult())
	}
	resp, err = s.ScanTxOutSet(scanPeerCtx("127.0.0.1"),
		&pb.ScanTxOutSetRequest{Action: "abort"})
	if err != nil {
		t.Fatal(err)
	}
	if aborted := resp.GetAborted(); aborted == nil || aborted.WasRunning {
		t.Errorf("idle abort = %+v", resp.GetResult())
	}

	// A call relayed by a proxy on loopback is not from loopback, and one of a
	// browser is of whatever page it shows.
	for _, header := range []string{"x-forwarded-for", "forwarded", "origin",
		GrpcWebHeader} {
		ctx := metadata.NewIncomingContext(scanPeerCtx("127.0.0.1"),
			metadata.Pairs(header, "127.0.0.1"))
		_, err := s.ScanTxOutSet(ctx, &pb.ScanTxOutSetRequest{Action: "status"})
		if status.Code(err) != codes.FailedPrecondition {
			t.Errorf("call with %s: %v", header, err)
		}
	}

	// While a scan runs, status reports it and a second start is refused.  It
	// ends when its caller is gone.  It has so many keys that it is still
	// deriving them then.
	root, err := hdkeychain.NewMaster(bytes.Repeat([]byte{3}, 32),
		&chaincfg.MainNetParams)
	if err != nil {
		t.Fatal(err)
	}
	keys := int32(1000000)
	ctx, cancel := context.WithCancel(scanPeerCtx("127.0.0.1"))
	defer cancel()
	s.chain = newAddrUnspentHarness(t).s.chain
	ended := make(chan *pb.ScanTxOutSetResult, 1)
	go func() {
		resp, _ := s.ScanTxOutSet(ctx, &pb.ScanTxOutSetRequest{
			Action: "start",
			ScanObjects: []*pb.ScanTxOutSetScanObject{
				{Desc: "pkh(" + root.String() + "/*)", RangeEnd: &pb.ScanTxOutSetScanObject_Range{Range: keys}},
			},
		})
		ended <- resp.GetStart()
	}()
	for running := false; !running; running, _ = s.scanTxOutSetMgr.Status() {
		time.Sleep(time.Millisecond)
	}
	resp, err = s.ScanTxOutSet(scanPeerCtx("127.0.0.1"),
		&pb.ScanTxOutSetRequest{Action: "status"})
	if err != nil || !resp.GetStatus().Running {
		t.Errorf("running status = %+v, %v", resp, err)
	}
	_, err = s.ScanTxOutSet(scanPeerCtx("127.0.0.1"),
		&pb.ScanTxOutSetRequest{Action: "start"})
	if status.Code(err) != codes.FailedPrecondition {
		t.Errorf("start while scanning: %v", err)
	}
	cancel()
	if result := <-ended; result == nil || result.Success ||
		!bytes.Equal(result.BestBlockHash, chaincfg.RegressionNetParams.GenesisHash[:]) {

		t.Errorf("scan of a caller that is gone = %+v", result)
	}

	if got := status.Code(scanTxOutSetError(
		blockchain.ErrFastSyncUnfinished, 0)); got != codes.Unavailable {
		t.Errorf("scan during fast sync: code %v", got)
	}

	s.scanTxOutSetMgr.Stop()
	_, err = s.ScanTxOutSet(scanPeerCtx("127.0.0.1"),
		&pb.ScanTxOutSetRequest{Action: "start"})
	if status.Code(err) != codes.Unavailable {
		t.Errorf("start while stopping: %v", err)
	}
	resp, err = s.ScanTxOutSet(scanPeerCtx("127.0.0.1"),
		&pb.ScanTxOutSetRequest{Action: "bogus"})
	if status.Code(err) != codes.InvalidArgument {
		t.Errorf("invalid action: %+v, %v", resp, err)
	}
}

func TestScanTxOutSetRPC(t *testing.T) {
	h := newAddrUnspentHarness(t)
	s := h.s
	s.scanTxOutSet = true
	s.scanTxOutSetAllowNets = utxoscan.DefaultAllowNets()
	s.scanTxOutSetMgr = &utxoscan.Manager{}
	ctx := scanPeerCtx("127.0.0.1")

	addrScript := p2shScript(t, addrRedeem)
	otherScript := p2shScript(t, otherRedeem)
	addr, err := bchutil.NewAddressScriptHash(addrRedeem,
		&chaincfg.RegressionNetParams)
	if err != nil {
		t.Fatal(err)
	}
	priv, _ := bchec.PrivKeyFromBytes(bchec.S256(),
		bytes.Repeat([]byte{0x51}, 32))
	pub := priv.PubKey().SerializeCompressed()
	pkhScript, err := txscript.NewScriptBuilder().
		AddOp(txscript.OP_DUP).
		AddOp(txscript.OP_HASH160).
		AddData(bchutil.Hash160(pub)).
		AddOp(txscript.OP_EQUALVERIFY).
		AddOp(txscript.OP_CHECKSIG).
		Script()
	if err != nil {
		t.Fatal(err)
	}
	pkhAddr, err := bchutil.NewAddressPubKeyHash(bchutil.Hash160(pub),
		&chaincfg.RegressionNetParams)
	if err != nil {
		t.Fatal(err)
	}
	pay := func(value int64, script []byte) *wire.TxOut {
		return wire.NewTxOut(value, script, wire.TokenData{})
	}

	cb1 := h.mineBlock([]*wire.TxOut{
		pay(25e8, addrScript),
		pay(25e8, pkhScript),
	}, nil)
	amount := uint64(7)
	commitment := []byte{0xbe, 0xef}
	capability := byte(wire.MUTABLE)
	tokenData, err := wire.NewTokenData(cb1.TxHash(), &amount,
		&commitment, &capability)
	if err != nil {
		t.Fatal(err)
	}
	tokenTx := spendTx(t, outPoint(cb1, 0), addrRedeem,
		wire.NewTxOut(20e8, addrScript, *tokenData),
		pay(499900000, pkhScript))
	h.mineBlock([]*wire.TxOut{pay(50e8, otherScript)},
		[]*wire.MsgTx{tokenTx})

	start := func(objects ...*pb.ScanTxOutSetScanObject) *pb.ScanTxOutSetResult {
		t.Helper()
		resp, err := s.ScanTxOutSet(ctx, &pb.ScanTxOutSetRequest{
			Action:      "start",
			ScanObjects: objects,
		})
		if err != nil {
			t.Fatalf("start %+v: %v", objects, err)
		}
		result := resp.GetStart()
		if result == nil {
			t.Fatalf("start returned %+v", resp.GetResult())
		}
		return result
	}

	// pkh() and combo() find the coinbase P2PKH output and the time-locked
	// P2PKH output of the token transaction.
	for _, desc := range []string{
		"pkh(" + bytesToHex(pub) + ")",
		"combo(" + bytesToHex(pub) + ")",
	} {
		res := start(&pb.ScanTxOutSetScanObject{Desc: desc})
		if !res.Success || len(res.Unspents) != 2 ||
			res.TotalAmount != 25e8+499900000 {
			t.Errorf("%s: %+v", desc, res)
		}
	}

	// addr() finds the token output by its P2SH address, with its tokenData
	// and token total.
	addrRes := start(&pb.ScanTxOutSetScanObject{
		Desc: "addr(" + addr.EncodeAddress() + ")",
	})
	if len(addrRes.Unspents) != 1 {
		t.Fatalf("addr result = %+v", addrRes)
	}
	unspent := addrRes.Unspents[0]
	tokenTxID := tokenTx.TxHash()
	if !bytes.Equal(unspent.Txid, tokenTxID[:]) || unspent.Vout != 0 ||
		!bytes.Equal(unspent.PubkeyScript, addrScript) ||
		unspent.Value != 20e8 || unspent.BlockHeight != 2 ||
		unspent.CashToken == nil {
		t.Errorf("token unspent = %+v", unspent)
	}
	if unspent.CashToken != nil {
		wantCategory := cb1.TxHash()
		token := unspent.CashToken
		if !bytes.Equal(token.CategoryId, wantCategory[:]) ||
			token.Amount != 7 || !bytes.Equal(token.Commitment, commitment) ||
			len(token.Bitfield) != 1 || token.Bitfield[0] != tokenData.BitField {
			t.Errorf("cash token = %+v, want category %x", token, wantCategory)
		}
	}
	cb1Hash := cb1.TxHash()
	if len(addrRes.TokenTotalAmounts) != 1 ||
		!bytes.Equal(addrRes.TokenTotalAmounts[0].CategoryId, cb1Hash[:]) ||
		addrRes.TokenTotalAmounts[0].Amount != 7 {
		t.Errorf("token totals = %+v", addrRes.TokenTotalAmounts)
	}

	// tok() finds the token output by its category.
	categoryHex := chainhash.Hash(cb1.TxHash()).String()
	tokRes := start(&pb.ScanTxOutSetScanObject{Desc: "tok(" + categoryHex + ")"})
	if len(tokRes.Unspents) != 1 ||
		!bytes.Equal(tokRes.Unspents[0].Txid, tokenTxID[:]) {
		t.Errorf("tok result = %+v", tokRes)
	}

	// raw() matches scripts exactly; the P2PKH script matches both outputs,
	// and the token output's script matches the token output.
	pkhRes := start(&pb.ScanTxOutSetScanObject{
		Desc: "raw(" + bytesToHex(pkhScript) + ")",
	})
	if len(pkhRes.Unspents) != 2 {
		t.Errorf("raw pkh result = %+v", pkhRes)
	}
	rawRes := start(&pb.ScanTxOutSetScanObject{
		Desc: "raw(" + bytesToHex(addrScript) + ")",
	})
	if len(rawRes.Unspents) != 1 || rawRes.Unspents[0].Value != 20e8 {
		t.Errorf("raw addr script result = %+v", rawRes)
	}

	// addr() of the P2PKH address finds the same two outputs as pkh().
	pkhAddrRes := start(&pb.ScanTxOutSetScanObject{
		Desc: "addr(" + pkhAddr.EncodeAddress() + ")",
	})
	if len(pkhAddrRes.Unspents) != 2 {
		t.Errorf("addr pkh result = %+v", pkhAddrRes)
	}

	// A bad descriptor is reported by position without echoing its text,
	// and a bad range is refused.
	_, err = s.ScanTxOutSet(ctx, &pb.ScanTxOutSetRequest{
		Action: "start",
		ScanObjects: []*pb.ScanTxOutSetScanObject{
			{Desc: "raw(51)"},
			{Desc: "raw(secret-script-zz)"},
		},
	})
	if status.Code(err) != codes.InvalidArgument ||
		status.Convert(err).Message() != "scan object 1: invalid descriptor" {
		t.Errorf("invalid descriptor error = %v", err)
	}
	badRange := int32(1000001)
	_, err = s.ScanTxOutSet(ctx, &pb.ScanTxOutSetRequest{
		Action: "start",
		ScanObjects: []*pb.ScanTxOutSetScanObject{
			{Desc: "raw(51)", RangeEnd: &pb.ScanTxOutSetScanObject_Range{Range: badRange}},
		},
	})
	if status.Code(err) != codes.InvalidArgument {
		t.Errorf("bad range error = %v", err)
	}

	// The scan finished, so status is idle and abort reports false.
	resp, err := s.ScanTxOutSet(ctx, &pb.ScanTxOutSetRequest{Action: "status"})
	if err != nil || resp.GetStatus().Running {
		t.Errorf("status after scan = %+v, %v", resp, err)
	}
	resp, err = s.ScanTxOutSet(ctx, &pb.ScanTxOutSetRequest{Action: "abort"})
	if err != nil || resp.GetAborted().WasRunning {
		t.Errorf("abort after scan = %+v, %v", resp, err)
	}
}

func bytesToHex(b []byte) string {
	const digits = "0123456789abcdef"
	out := make([]byte, 0, len(b)*2)
	for _, c := range b {
		out = append(out, digits[c>>4], digits[c&0xf])
	}
	return string(out)
}
