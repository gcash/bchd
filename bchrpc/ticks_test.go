// Copyright (c) 2026 The bchd developers
// Use of this source code is governed by an ISC
// license that can be found in the LICENSE file.

package bchrpc

import (
	"bytes"
	"context"
	"math"
	"net/http"
	"testing"
	"time"

	"github.com/gcash/bchd/bchrpc/pb"
	"github.com/gcash/bchd/blockchain"
	"github.com/gcash/bchd/blockchain/indexers"
	"github.com/gcash/bchd/chaincfg"
	"github.com/gcash/bchd/chaincfg/chainhash"
	"github.com/gcash/bchd/database"
	_ "github.com/gcash/bchd/database/ffldb"
	"github.com/gcash/bchd/internal/upgradestatus"
	"github.com/gcash/bchd/internal/utxoscan"
	"github.com/gcash/bchd/mempool"
	"github.com/gcash/bchd/mining"
	"github.com/gcash/bchd/txscript"
	"github.com/gcash/bchd/wire"
	"github.com/gcash/bchutil"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
	"google.golang.org/protobuf/proto"
)

type testBlockStream struct {
	ctx  context.Context
	sent chan *pb.BlockNotification
}

func (s *testBlockStream) Send(n *pb.BlockNotification) error {
	s.sent <- n
	return nil
}
func (s *testBlockStream) SetHeader(metadata.MD) error  { return nil }
func (s *testBlockStream) SendHeader(metadata.MD) error { return nil }
func (s *testBlockStream) SetTrailer(metadata.MD)       {}
func (s *testBlockStream) Context() context.Context     { return s.ctx }
func (s *testBlockStream) SendMsg(interface{}) error    { return nil }
func (s *testBlockStream) RecvMsg(interface{}) error    { return nil }

type testTxStream struct {
	ctx  context.Context
	sent chan *pb.TransactionNotification
}

func (s *testTxStream) Send(n *pb.TransactionNotification) error {
	s.sent <- n
	return nil
}
func (s *testTxStream) SetHeader(metadata.MD) error  { return nil }
func (s *testTxStream) SendHeader(metadata.MD) error { return nil }
func (s *testTxStream) SetTrailer(metadata.MD)       {}
func (s *testTxStream) Context() context.Context     { return s.ctx }
func (s *testTxStream) SendMsg(interface{}) error    { return nil }
func (s *testTxStream) RecvMsg(interface{}) error    { return nil }

// TestGrpcTickFields verifies tick and target-time fields across gRPC unary
// calls and streams before and after upgrade 2027 activation.
func TestGrpcTickFields(t *testing.T) {
	// Regtest genesis timestamp is 1296688602.  Put the upgrade 2027
	// activation time so that block 105 is the activation block (last
	// 600-second block): blocks 1..99 have timestamps < activationTime and
	// blocks 100..105 have timestamps >= activationTime (6 of the last 11).
	baseTime := time.Now().Unix() - 3600
	activationTime := uint64(baseTime + 100)
	params := &chaincfg.RegressionNetParams

	db, err := database.Create("ffldb", t.TempDir(), params.Net)
	if err != nil {
		t.Fatalf("database.Create: %v", err)
	}
	t.Cleanup(func() { db.Close() })

	txIndex := indexers.NewTxIndex(db)
	addrIndex := indexers.NewAddrIndex(db, params)
	slpIndex := indexers.NewSlpIndex(db, &indexers.SlpConfig{
		StartHash:    params.GenesisHash,
		StartHeight:  0,
		AddrPrefix:   params.CashAddressPrefix,
		MaxCacheSize: 100,
	})
	bcmrIndex := indexers.NewBcmrIndex(db, params)
	indexManager := indexers.NewManager(db, []indexers.Indexer{
		txIndex, addrIndex, slpIndex, bcmrIndex,
	})

	chain, err := blockchain.New(&blockchain.Config{
		DB:                        db,
		ChainParams:               params,
		TimeSource:                blockchain.NewMedianTime(),
		IndexManager:              indexManager,
		UtxoCacheMaxSize:          1024 * 1024,
		ExcessiveBlockSize:        32000000,
		Upgrade2027ActivationTime: &activationTime,
	})
	if err != nil {
		t.Fatalf("blockchain.New: %v", err)
	}

	pool := mempool.New(&mempool.Config{
		Policy: mempool.Policy{
			AcceptNonStd: true,
			MaxTxVersion: 2,
		},
		ChainParams: params,
		FetchUtxoView: func(tx *bchutil.Tx) (*blockchain.UtxoViewpoint, error) {
			return chain.FetchUtxoView(tx)
		},
		BestSnapshot: chain.BestSnapshot,
		CalcSequenceLock: func(tx *bchutil.Tx, view *blockchain.UtxoViewpoint) (*blockchain.SequenceLock, error) {
			return chain.CalcSequenceLock(tx, view, true)
		},
		AddrIndex: addrIndex,
	})

	grpcSrv := grpc.NewServer()
	httpSrv := &http.Server{}
	s := NewGrpcServer(&GrpcServerConfig{
		Server:           grpcSrv,
		HTTPServer:       httpSrv,
		TimeSource:       blockchain.NewMedianTime(),
		Chain:            chain,
		ChainParams:      params,
		DB:               db,
		TxMemPool:        pool,
		TxIndex:          txIndex,
		AddrIndex:        addrIndex,
		SlpIndex:         slpIndex,
		BcmrIndex:        bcmrIndex,
		MaxSubscriptions: 16,
		MaxFilterEntries: 1000,
	})
	s.Start()
	t.Cleanup(func() { _ = s.Stop() })

	// Create an address and OP_TRUE-spendable script for transactions.
	addr, err := bchutil.NewAddressPubKeyHash(make([]byte, 20), params)
	if err != nil {
		t.Fatal(err)
	}
	p2pkh, err := txscript.PayToAddrScript(addr)
	if err != nil {
		t.Fatal(err)
	}
	opTrue := []byte{txscript.OP_TRUE}

	// Build a helper to mine a block on the current tip.
	mineBlock := func(height int32, extraTxs ...*wire.MsgTx) *bchutil.Block {
		t.Helper()
		best := chain.BestSnapshot()
		// Use a post-activation-safe coinbase scriptSig (valid BIP-34
		// push > 4 bytes or standard height push + extra nonce).
		sigScript, err := txscript.NewScriptBuilder().
			AddInt64(int64(height)).AddData(make([]byte, 40)).Script()
		if err != nil {
			t.Fatal(err)
		}
		subsidy := blockchain.CalcBlockSubsidy(
			best.TickSchedule.NextBlockTicks(),
			best.NextBlockInterval,
			params,
		)
		coinbase := wire.NewMsgTx(2)
		coinbase.AddTxIn(&wire.TxIn{
			PreviousOutPoint: wire.OutPoint{Index: wire.MaxPrevOutIndex},
			SignatureScript:  sigScript,
			Sequence:         wire.MaxTxInSequenceNum,
		})
		// Output 0 pays OP_TRUE (so later blocks can spend it easily),
		// output 1 pays our P2PKH address.
		coinbase.AddTxOut(wire.NewTxOut(subsidy-10000, opTrue, wire.TokenData{}))
		coinbase.AddTxOut(wire.NewTxOut(10000, p2pkh, wire.TokenData{}))

		msgTxs := append([]*wire.MsgTx{coinbase}, extraTxs...)
		bchTxs := make([]*bchutil.Tx, len(msgTxs))
		for i, tx := range msgTxs {
			bchTxs[i] = bchutil.NewTx(tx)
		}
		merkles := blockchain.BuildMerkleTreeStore(bchTxs)
		msgBlock := wire.MsgBlock{
			Header: wire.BlockHeader{
				Version:    4,
				PrevBlock:  best.Hash,
				MerkleRoot: *merkles[len(merkles)-1],
				Timestamp:  time.Unix(baseTime+int64(height), 0),
				Bits:       params.PowLimitBits,
			},
			Transactions: msgTxs,
		}
		blk := bchutil.NewBlock(&msgBlock)
		isMain, isOrphan, err := chain.ProcessBlock(blk, blockchain.BFNoPoWCheck)
		if err != nil || !isMain || isOrphan {
			t.Fatalf("ProcessBlock %d: main=%v orphan=%v err=%v", height, isMain, isOrphan, err)
		}
		return blk
	}

	ctx := context.Background()

	blocks := make([]*bchutil.Block, 109) // 1..108
	for h := int32(1); h <= 104; h++ {
		blocks[h] = mineBlock(h)
	}

	// Pre-activation check at height 104 (MTP is block 99 < activationTime).
	infoPre, err := s.GetBlockchainInfo(ctx, &pb.GetBlockchainInfoRequest{})
	if err != nil {
		t.Fatalf("GetBlockchainInfo pre: %v", err)
	}
	if infoPre.BestHeight != 104 || infoPre.BestTicks != 104*600 ||
		infoPre.TargetTime != 600 || infoPre.NextTargetTime != 600 {
		t.Fatalf("GetBlockchainInfo pre: got height=%d ticks=%d target=%d next=%d, want 104 %d 600 600",
			infoPre.BestHeight, infoPre.BestTicks, infoPre.TargetTime, infoPre.NextTargetTime, 104*600)
	}

	// checkUpgrade checks the best header, which is the tip, and the upgrade
	// status.  Blocks 105 and 106 are its activation blocks once mined.
	checkUpgrade := func(info *pb.GetBlockchainInfoResponse) {
		t.Helper()
		if info.Headers != info.BestHeight ||
			info.HeadersTicks != info.BestTicks {

			t.Errorf("tip %d: headers %d, headers_ticks %d, want the "+
				"tip's %d", info.BestHeight, info.Headers,
				info.HeadersTicks, info.BestTicks)
		}
		want := &pb.UpgradeStatus{
			Name:                 "May 2027 Upgrade (regtestnet)",
			MempoolActivated:     info.BestHeight >= 105,
			MempoolActivationMtp: int64(activationTime),
		}
		activationBlock := func(height int32) *pb.UpgradeStatus_ActivationBlock {
			if info.BestHeight < height {
				return nil
			}
			return &pb.UpgradeStatus_ActivationBlock{
				Height: height,
				Hash:   blocks[height].Hash().CloneBytes(),
			}
		}
		want.BlockPreactivation = activationBlock(105)
		want.BlockPostactivation = activationBlock(106)
		if !proto.Equal(info.UpgradeStatus, want) {
			t.Errorf("tip %d: upgrade_status %v, want %v",
				info.BestHeight, info.UpgradeStatus, want)
		}
	}
	checkUpgrade(infoPre)

	// Block 105 is the activation block (blocks 100..105 are 6 of last 11).
	blocks[105] = mineBlock(105)
	infoAct, err := s.GetBlockchainInfo(ctx, &pb.GetBlockchainInfoRequest{})
	if err != nil {
		t.Fatalf("GetBlockchainInfo act: %v", err)
	}
	if infoAct.BestHeight != 105 || infoAct.BestTicks != 105*600 ||
		infoAct.TargetTime != 600 || infoAct.NextTargetTime != 60 {
		t.Fatalf("GetBlockchainInfo act: got height=%d ticks=%d target=%d next=%d, want 105 %d 600 60",
			infoAct.BestHeight, infoAct.BestTicks, infoAct.TargetTime, infoAct.NextTargetTime, 105*600)
	}
	checkUpgrade(infoAct)

	// Block 106: first 60-second block! Include a CashToken genesis + BCMR
	// publication tx spending block 1's matured OP_TRUE coinbase output 0.
	cb1Hash := blocks[1].Transactions()[0].Hash()
	bcmrGenesis := wire.NewMsgTx(2)
	bcmrGenesis.AddTxIn(&wire.TxIn{
		PreviousOutPoint: wire.OutPoint{Hash: *cb1Hash, Index: 0},
		Sequence:         wire.MaxTxInSequenceNum,
	})
	// Output 0 carries a CashToken category = cb1Hash.
	tokData := wire.TokenData{
		CategoryID: *cb1Hash,
		Amount:     500,
		BitField:   wire.HAS_AMOUNT,
	}
	bcmrGenesis.AddTxOut(wire.NewTxOut(100000, opTrue, tokData))
	bcmrGenesis.AddTxOut(bcmrTestPublication(7, "https://example.invalid/bcmr.json"))
	bcmrGenesis.AddTxOut(wire.NewTxOut(50000, p2pkh, wire.TokenData{}))
	blocks[106] = mineBlock(106, bcmrGenesis)

	// Block 107: second 60-second block!
	blocks[107] = mineBlock(107)

	const (
		ticks105 = int64(105 * 600) // 63000
		ticks106 = ticks105 + 60    // 63060
		ticks107 = ticks106 + 60    // 63120
	)

	// 1. GetBlockchainInfo post-activation.
	infoPost, err := s.GetBlockchainInfo(ctx, &pb.GetBlockchainInfoRequest{})
	if err != nil {
		t.Fatalf("GetBlockchainInfo post: %v", err)
	}
	if infoPost.BestHeight != 107 || infoPost.BestTicks != ticks107 ||
		infoPost.TargetTime != 60 || infoPost.NextTargetTime != 60 {
		t.Fatalf("GetBlockchainInfo post: got height=%d ticks=%d target=%d next=%d, want 107 %d 60 60",
			infoPost.BestHeight, infoPost.BestTicks, infoPost.TargetTime, infoPost.NextTargetTime, ticks107)
	}
	checkUpgrade(infoPost)

	// A header kept until its block arrives is the best header.
	kept := wire.BlockHeader{
		Version:   4,
		PrevBlock: *blocks[107].Hash(),
		Timestamp: time.Unix(baseTime+108, 0),
		Bits:      params.PowLimitBits,
	}
	for hash := kept.BlockHash(); blockchain.HashToBig(&hash).Cmp(
		params.PowLimit) > 0; hash = kept.BlockHash() {

		kept.Nonce++
	}
	if _, _, err := chain.ProcessBlockHeaders([]*wire.BlockHeader{&kept},
		1); err != nil {

		t.Fatal(err)
	}
	infoKept, err := s.GetBlockchainInfo(ctx, &pb.GetBlockchainInfoRequest{})
	if err != nil {
		t.Fatalf("GetBlockchainInfo with a kept header: %v", err)
	}
	if infoKept.BestHeight != 107 || infoKept.Headers != 108 ||
		infoKept.HeadersTicks != ticks107+60 {

		t.Errorf("kept header: best_height %d, headers %d, headers_ticks "+
			"%d, want 107, 108 and %d", infoKept.BestHeight,
			infoKept.Headers, infoKept.HeadersTicks, ticks107+60)
	}

	// ScanTxOutSet at tip 107 gives the outputs of blocks on both sides of
	// the activation, whose blocks have different target times.
	s.scanTxOutSet = true
	s.scanTxOutSetAllowNets = utxoscan.DefaultAllowNets()
	s.scanTxOutSetMgr = &utxoscan.Manager{}
	scanResp, err := s.ScanTxOutSet(scanPeerCtx("127.0.0.1"),
		&pb.ScanTxOutSetRequest{
			Action: "start",
			ScanObjects: []*pb.ScanTxOutSetScanObject{{
				Desc: "raw(" + bytesToHex(p2pkh) + ")",
			}},
		})
	if err != nil {
		t.Fatalf("ScanTxOutSet: %v", err)
	}
	scan := scanResp.GetStart()
	if scan.BestHeight != 107 || scan.BestTicks != ticks107 ||
		!bytes.Equal(scan.BestBlockHash, blocks[107].Hash()[:]) {

		t.Errorf("ScanTxOutSet: tip %d, ticks %d, hash %x, want 107, %d "+
			"and %x", scan.BestHeight, scan.BestTicks, scan.BestBlockHash,
			ticks107, blocks[107].Hash()[:])
	}
	// Each coinbase pays to the script, and so does bcmrGenesis in block 106.
	if len(scan.Unspents) != 108 {
		t.Errorf("ScanTxOutSet found %d outputs, want 108",
			len(scan.Unspents))
	}
	genesisHash := bcmrGenesis.TxHash()
	for _, unspent := range scan.Unspents {
		height := unspent.BlockHeight
		ticks, interval := int64(height)*600, int64(600)
		if height > 105 {
			ticks, interval = ticks105+int64(height-105)*60, 60
		}
		if unspent.IsCoinbase == bytes.Equal(unspent.Txid, genesisHash[:]) ||
			unspent.BlockTicks != ticks ||
			!bytes.Equal(unspent.BlockHash, blocks[height].Hash()[:]) ||
			unspent.Confirmations != 107-height+1 ||
			unspent.ConfirmationsTicks != ticks107-ticks+interval {

			t.Errorf("ScanTxOutSet: output of block %d: %+v", height,
				unspent)
		}
	}

	// 2. GetBlockInfo for pre-activation (104), activation (105), post-activation (106, 107).
	for _, tc := range []struct {
		h          int32
		ticks      int64
		confTicks  int64
		target     int64
		nextTarget int64
	}{
		{104, 104 * 600, ticks107 - 104*600 + 600, 600, 600},
		{105, ticks105, ticks107 - ticks105 + 600, 600, 60},
		{106, ticks106, ticks107 - ticks106 + 60, 60, 60},
		{107, ticks107, 60, 60, 60},
	} {
		bi, err := s.GetBlockInfo(ctx, &pb.GetBlockInfoRequest{
			HashOrHeight: &pb.GetBlockInfoRequest_Height{Height: tc.h},
		})
		if err != nil {
			t.Fatalf("GetBlockInfo(%d): %v", tc.h, err)
		}
		if bi.Info.Ticks != tc.ticks || bi.Info.ConfirmationsTicks != tc.confTicks ||
			bi.Info.TargetTime != tc.target || bi.Info.NextTargetTime != tc.nextTarget {
			t.Errorf("GetBlockInfo(%d): got ticks=%d conf_ticks=%d target=%d next=%d, want %d %d %d %d",
				tc.h, bi.Info.Ticks, bi.Info.ConfirmationsTicks, bi.Info.TargetTime, bi.Info.NextTargetTime,
				tc.ticks, tc.confTicks, tc.target, tc.nextTarget)
		}
	}

	// 3. GetBlock (full transactions) on block 106.
	gb, err := s.GetBlock(ctx, &pb.GetBlockRequest{
		HashOrHeight:     &pb.GetBlockRequest_Height{Height: 106},
		FullTransactions: true,
	})
	if err != nil {
		t.Fatalf("GetBlock(106): %v", err)
	}
	if gb.Block.Info.Ticks != ticks106 || gb.Block.Info.ConfirmationsTicks != 120 ||
		gb.Block.Info.TargetTime != 60 || gb.Block.Info.NextTargetTime != 60 {
		t.Errorf("GetBlock(106) info: got ticks=%d conf_ticks=%d target=%d next=%d",
			gb.Block.Info.Ticks, gb.Block.Info.ConfirmationsTicks, gb.Block.Info.TargetTime, gb.Block.Info.NextTargetTime)
	}
	tx106 := gb.Block.TransactionData[1].GetTransaction()
	if tx106.BlockTicks != ticks106 || tx106.ConfirmationsTicks != 120 {
		t.Errorf("GetBlock(106) tx: got block_ticks=%d conf_ticks=%d, want %d 120",
			tx106.BlockTicks, tx106.ConfirmationsTicks, ticks106)
	}

	// 4. GetHeaders spanning 105..107.
	gh, err := s.GetHeaders(ctx, &pb.GetHeadersRequest{
		BlockLocatorHashes: [][]byte{blocks[104].Hash().CloneBytes()},
	})
	if err != nil {
		t.Fatalf("GetHeaders: %v", err)
	}
	if len(gh.Headers) != 3 {
		t.Fatalf("GetHeaders: got %d headers, want 3", len(gh.Headers))
	}
	if gh.Headers[0].Ticks != ticks105 || gh.Headers[0].TargetTime != 600 || gh.Headers[0].NextTargetTime != 60 ||
		gh.Headers[0].ConfirmationsTicks != 720 {
		t.Errorf("GetHeaders[0] (105): %+v", gh.Headers[0])
	}
	if gh.Headers[2].Ticks != ticks107 || gh.Headers[2].TargetTime != 60 || gh.Headers[2].NextTargetTime != 60 ||
		gh.Headers[2].ConfirmationsTicks != 60 {
		t.Errorf("GetHeaders[2] (107): %+v", gh.Headers[2])
	}

	// 5. Add a mempool transaction (spending bcmrGenesis output 0 and paying
	// p2pkh + continuing the BCMR authchain) at tip 107 (ticks107).
	bcmrGenHash := bcmrGenesis.TxHash()
	memTxMsg := wire.NewMsgTx(2)
	memTxMsg.AddTxIn(&wire.TxIn{
		PreviousOutPoint: wire.OutPoint{Hash: bcmrGenHash, Index: 0},
		Sequence:         wire.MaxTxInSequenceNum,
	})
	memTxMsg.AddTxOut(wire.NewTxOut(50000, opTrue, tokData))
	memTxMsg.AddTxOut(wire.NewTxOut(40000, p2pkh, wire.TokenData{}))
	memTx := bchutil.NewTx(memTxMsg)

	// Start SubscribeTransactions BEFORE accepting memTx so we also test the
	// unconfirmed & confirmed stream notifications!
	txSubCtx, txSubCancel := context.WithCancel(ctx)
	defer txSubCancel()
	txStream := &testTxStream{ctx: txSubCtx, sent: make(chan *pb.TransactionNotification, 16)}
	txSubDone := make(chan error, 1)
	go func() {
		txSubDone <- s.SubscribeTransactions(&pb.SubscribeTransactionsRequest{
			Subscribe:      &pb.TransactionFilter{AllTransactions: true},
			IncludeMempool: true,
			IncludeInBlock: true,
		}, txStream)
	}()
	// Wait for the subscription to register.
	for s.numSubscriptions() < 2 { // slpEventHandler + txStream
		time.Sleep(time.Millisecond)
	}

	txDescs, err := pool.ProcessTransaction(memTx, true, 0)
	if err != nil {
		t.Fatalf("ProcessTransaction(memTx): %v", err)
	}
	s.NotifyNewTransactions(txDescs)

	// Verify SubscribeTransactions UNCONFIRMED notification has added_ticks.
	select {
	case notif := <-txStream.sent:
		if notif.Type != pb.TransactionNotification_UNCONFIRMED {
			t.Fatalf("tx stream: got type %v, want UNCONFIRMED", notif.Type)
		}
		utx := notif.GetUnconfirmedTransaction()
		if utx.AddedHeight != 107 || utx.AddedTicks != ticks107 ||
			utx.Transaction.BlockTicks != 0 || utx.Transaction.ConfirmationsTicks != 0 {
			t.Errorf("tx stream unconfirmed: added_height=%d added_ticks=%d block_ticks=%d conf_ticks=%d",
				utx.AddedHeight, utx.AddedTicks, utx.Transaction.BlockTicks, utx.Transaction.ConfirmationsTicks)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for unconfirmed tx notification")
	}

	// 6. GetTransaction (confirmed and mempool).
	gtConf, err := s.GetTransaction(ctx, &pb.GetTransactionRequest{Hash: bcmrGenHash[:]})
	if err != nil {
		t.Fatalf("GetTransaction(confirmed): %v", err)
	}
	if gtConf.Transaction.BlockTicks != ticks106 || gtConf.Transaction.ConfirmationsTicks != 120 {
		t.Errorf("GetTransaction(confirmed): block_ticks=%d conf_ticks=%d, want %d 120",
			gtConf.Transaction.BlockTicks, gtConf.Transaction.ConfirmationsTicks, ticks106)
	}
	gtMem, err := s.GetTransaction(ctx, &pb.GetTransactionRequest{Hash: memTx.Hash()[:]})
	if err != nil {
		t.Fatalf("GetTransaction(mempool): %v", err)
	}
	if gtMem.Transaction.BlockTicks != 0 || gtMem.Transaction.ConfirmationsTicks != 0 {
		t.Errorf("GetTransaction(mempool): block_ticks=%d conf_ticks=%d, want 0 0",
			gtMem.Transaction.BlockTicks, gtMem.Transaction.ConfirmationsTicks)
	}

	// 7. GetAddressTransactions (confirmed + unconfirmed).
	gat, err := s.GetAddressTransactions(ctx, &pb.GetAddressTransactionsRequest{
		Address: addr.EncodeAddress(),
		NbFetch: 5,
	})
	if err != nil {
		t.Fatalf("GetAddressTransactions: %v", err)
	}
	if len(gat.UnconfirmedTransactions) != 1 || gat.UnconfirmedTransactions[0].AddedTicks != ticks107 {
		t.Errorf("GetAddressTransactions unconfirmed: %+v", gat.UnconfirmedTransactions)
	}
	if len(gat.ConfirmedTransactions) == 0 || gat.ConfirmedTransactions[0].BlockTicks != ticks107 ||
		gat.ConfirmedTransactions[0].ConfirmationsTicks != 60 {
		t.Errorf("GetAddressTransactions newest confirmed: %+v", gat.ConfirmedTransactions[0])
	}

	// 8. GetAddressUnspentOutputs (confirmed + mempool).
	gau, err := s.GetAddressUnspentOutputs(ctx, &pb.GetAddressUnspentOutputsRequest{
		Address:        addr.EncodeAddress(),
		IncludeMempool: true,
	})
	if err != nil {
		t.Fatalf("GetAddressUnspentOutputs: %v", err)
	}
	var sawConf106, sawMem bool
	for _, u := range gau.Outputs {
		if u.BlockHeight == mining.UnminedHeight {
			sawMem = true
			if u.BlockTicks != -1 {
				t.Errorf("GetAddressUnspentOutputs mempool block_ticks=%d, want -1", u.BlockTicks)
			}
		} else if u.BlockHeight == 106 {
			sawConf106 = true
			if u.BlockTicks != ticks106 {
				t.Errorf("GetAddressUnspentOutputs block 106 block_ticks=%d, want %d", u.BlockTicks, ticks106)
			}
		}
	}
	if !sawConf106 || !sawMem {
		t.Fatalf("GetAddressUnspentOutputs: sawConf106=%v sawMem=%v", sawConf106, sawMem)
	}

	// 9. GetUnspentOutput (confirmed + mempool).
	guoConf, err := s.GetUnspentOutput(ctx, &pb.GetUnspentOutputRequest{
		Hash:  bcmrGenHash[:],
		Index: 2,
	})
	if err != nil {
		t.Fatalf("GetUnspentOutput(confirmed): %v", err)
	}
	if guoConf.BlockHeight != 106 || guoConf.BlockTicks != ticks106 {
		t.Errorf("GetUnspentOutput(confirmed): height=%d ticks=%d, want 106 %d",
			guoConf.BlockHeight, guoConf.BlockTicks, ticks106)
	}
	guoMem, err := s.GetUnspentOutput(ctx, &pb.GetUnspentOutputRequest{
		Hash:           memTx.Hash()[:],
		Index:          1,
		IncludeMempool: true,
	})
	if err != nil {
		t.Fatalf("GetUnspentOutput(mempool): %v", err)
	}
	if guoMem.BlockHeight != mining.UnminedHeight || guoMem.BlockTicks != -1 {
		t.Errorf("GetUnspentOutput(mempool): height=%d ticks=%d, want %d -1",
			guoMem.BlockHeight, guoMem.BlockTicks, mining.UnminedHeight)
	}

	// 10. GetMerkleProof on bcmrGenesis in block 106.
	gmp, err := s.GetMerkleProof(ctx, &pb.GetMerkleProofRequest{TransactionHash: bcmrGenHash[:]})
	if err != nil {
		t.Fatalf("GetMerkleProof: %v", err)
	}
	if gmp.Block.Ticks != ticks106 || gmp.Block.ConfirmationsTicks != 120 ||
		gmp.Block.TargetTime != 60 || gmp.Block.NextTargetTime != 60 {
		t.Errorf("GetMerkleProof block: %+v", gmp.Block)
	}

	// 11. GetBcmrIdentity (confirmed genesis link in block 106 + mempool head link + proof).
	bcmrResp, err := s.GetBcmrIdentity(ctx, &pb.GetBcmrIdentityRequest{
		Authbase:         cb1Hash[:],
		IncludeAuthchain: true,
	})
	if err != nil {
		t.Fatalf("GetBcmrIdentity: %v", err)
	}
	if bcmrResp.Head.Height != 0 || bcmrResp.Head.Ticks != 0 {
		t.Errorf("GetBcmrIdentity mempool head: height=%d ticks=%d, want 0 0",
			bcmrResp.Head.Height, bcmrResp.Head.Ticks)
	}
	if bcmrResp.Publication == nil || bcmrResp.Publication.Height != 106 || bcmrResp.Publication.Ticks != ticks106 {
		t.Errorf("GetBcmrIdentity publication: %+v, want height 106 ticks %d",
			bcmrResp.Publication, ticks106)
	}
	if bcmrResp.Proof == nil || bcmrResp.Proof.Block.Ticks != ticks106 || bcmrResp.Proof.Block.ConfirmationsTicks != 120 {
		t.Errorf("GetBcmrIdentity proof block: %+v", bcmrResp.Proof)
	}

	// 12. CheckSlpTransaction reports best_ticks alongside best_height.
	var rawBuf bytes.Buffer
	if err := memTx.MsgTx().Serialize(&rawBuf); err != nil {
		t.Fatal(err)
	}
	slpResp, err := s.CheckSlpTransaction(ctx, &pb.CheckSlpTransactionRequest{Transaction: rawBuf.Bytes()})
	if err != nil {
		t.Fatalf("CheckSlpTransaction: %v", err)
	}
	if slpResp.BestHeight != 107 || slpResp.BestTicks != ticks107 {
		t.Errorf("CheckSlpTransaction: best_height=%d best_ticks=%d, want 107 %d",
			slpResp.BestHeight, slpResp.BestTicks, ticks107)
	}

	// 13. SubscribeBlocks CONNECTED + DISCONNECTED and SubscribeTransactions CONFIRMED.
	blkSubCtx, blkSubCancel := context.WithCancel(ctx)
	defer blkSubCancel()
	blkStream := &testBlockStream{ctx: blkSubCtx, sent: make(chan *pb.BlockNotification, 8)}
	blkSubDone := make(chan error, 1)
	go func() {
		blkSubDone <- s.SubscribeBlocks(&pb.SubscribeBlocksRequest{}, blkStream)
	}()
	for s.numSubscriptions() < 3 {
		time.Sleep(time.Millisecond)
	}

	// Mine block 108 containing memTx.
	blocks[108] = mineBlock(108, memTxMsg)
	const ticks108 = ticks107 + 60

	select {
	case notif := <-blkStream.sent:
		if notif.Type != pb.BlockNotification_CONNECTED {
			t.Fatalf("blk stream: got %v, want CONNECTED", notif.Type)
		}
		bi := notif.GetBlockInfo()
		if bi.Height != 108 || bi.Ticks != ticks108 || bi.ConfirmationsTicks != 60 ||
			bi.TargetTime != 60 || bi.NextTargetTime != 60 {
			t.Errorf("blk stream CONNECTED: %+v", bi)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for block CONNECTED notification")
	}

	// Drain SubscribeTransactions CONFIRMED for block 108 (coinbase + memTx).
	var sawMemTxConfirmed bool
	for range 2 {
		select {
		case notif := <-txStream.sent:
			if notif.Type != pb.TransactionNotification_CONFIRMED {
				t.Fatalf("tx stream: got %v, want CONFIRMED", notif.Type)
			}
			ct := notif.GetConfirmedTransaction()
			if ct.BlockTicks != ticks108 || ct.ConfirmationsTicks != 60 {
				t.Errorf("tx stream CONFIRMED: block_ticks=%d conf_ticks=%d, want %d 60",
					ct.BlockTicks, ct.ConfirmationsTicks, ticks108)
			}
			if h, _ := chainhash.NewHash(ct.Hash); h != nil && *h == *memTx.Hash() {
				sawMemTxConfirmed = true
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for confirmed tx notifications")
		}
	}
	if !sawMemTxConfirmed {
		t.Error("did not receive CONFIRMED notification for memTx")
	}

	// Invalidate block 108 to trigger BlockNotification_DISCONNECTED.
	if err := chain.InvalidateBlock(blocks[108].Hash()); err != nil {
		t.Fatalf("InvalidateBlock(108): %v", err)
	}
	select {
	case notif := <-blkStream.sent:
		if notif.Type != pb.BlockNotification_DISCONNECTED {
			t.Fatalf("blk stream: got %v, want DISCONNECTED", notif.Type)
		}
		bi := notif.GetBlockInfo()
		if bi.Height != 108 || bi.Ticks != ticks108 ||
			bi.Confirmations != 0 || bi.ConfirmationsTicks != 0 ||
			bi.TargetTime != 60 || bi.NextTargetTime != 60 {
			t.Errorf("blk stream DISCONNECTED: height=%d ticks=%d conf=%d conf_ticks=%d target=%d next=%d, want 108 %d 0 0 60 60",
				bi.Height, bi.Ticks, bi.Confirmations, bi.ConfirmationsTicks, bi.TargetTime, bi.NextTargetTime, ticks108)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for block DISCONNECTED notification")
	}

	txSubCancel()
	blkSubCancel()
	<-txSubDone
	<-blkSubDone
}

// TestUpgradeStatusActivationMTP ensures an activation time that never comes
// stays one in the int64 of upgrade_status, rather than turning negative.
func TestUpgradeStatusActivationMTP(t *testing.T) {
	for _, test := range []struct {
		mtp  uint64
		want int64
	}{
		{0, 0},
		{1810382400, 1810382400},
		{1<<48 - 1, 281474976710655},
		{math.MaxInt64, 9223372036854775807},
		{math.MaxInt64 + 1, 9223372036854775807},
		{math.MaxUint64, 9223372036854775807},
	} {
		got := getPbUpgradeStatus(&upgradestatus.Status{
			MempoolActivationMTP: test.mtp}).MempoolActivationMtp
		if got != test.want {
			t.Errorf("activation time %d: got %d, want %d", test.mtp,
				got, test.want)
		}
	}
}
