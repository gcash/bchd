package bchrpc

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math"
	"math/big"
	"net"
	"net/http"
	"net/netip"
	"reflect"
	"sort"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gcash/bchd/bchrpc/pb"
	"github.com/gcash/bchd/blockchain"
	"github.com/gcash/bchd/blockchain/indexers"
	"github.com/gcash/bchd/blockchain/slpgraphsearch"
	"github.com/gcash/bchd/chaincfg"
	"github.com/gcash/bchd/chaincfg/chainhash"
	"github.com/gcash/bchd/database"
	"github.com/gcash/bchd/internal/upgradestatus"
	"github.com/gcash/bchd/internal/utxoscan"
	"github.com/gcash/bchd/mempool"
	"github.com/gcash/bchd/mining"
	"github.com/gcash/bchd/txscript"
	"github.com/gcash/bchd/wire"
	"github.com/gcash/bchutil"
	"github.com/gcash/bchutil/merkleblock"
	"github.com/gcash/goslp"
	"github.com/gcash/goslp/v1parser"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/reflection"
	"google.golang.org/grpc/status"
)

// maxAddressQuerySize is the max number of addresses
// to return per query.
const maxAddressQuerySize = 10000

var serviceMap = map[string]interface{}{
	"pb.bchrpc": &GrpcServer{},

	"grpc.reflection.v1alpha.ServerReflection": &reflectionServer{},
}

type reflectionServer struct{}

func (s *reflectionServer) checkReady() bool {
	return true
}

// ServiceReady returns nil when the service is ready and a gRPC error when not.
func ServiceReady(service string) error {
	s, ok := serviceMap[service]
	if !ok {
		return status.Errorf(codes.Unimplemented, "service %s not found", service)
	}
	type readyChecker interface {
		checkReady() bool
	}
	ready := true
	r, ok := s.(readyChecker)
	if ok {
		ready = r.checkReady()
	}
	if !ready {
		return status.Errorf(codes.FailedPrecondition, "service %v is not ready", service)
	}
	return nil
}

// NetManager is an interface which provides functions for handling new transactions.
// This is used by the SubmitTransaction RPC to notify the rest of the system a new
// transaction needs to be handled.
type NetManager interface {
	// AddRebroadcastInventory adds 'iv' to the list of inventories to be
	// rebroadcasted at random intervals until they show up in a block.
	AddRebroadcastInventory(iv *wire.InvVect, data interface{})

	// AnnounceNewTransactions generates and relays inventory vectors and notifies
	// both websocket and getblocktemplate long poll clients of the passed
	// transactions.  This function should be called whenever new transactions
	// are added to the mempool.
	AnnounceNewTransactions(txns []*mempool.TxDesc)
}

// GrpcWebHeader is the header that marks a gRPC-Web request.  The listener sets
// it on each one, since the gRPC-Web wrapper gives the request the content type
// of native gRPC.
const GrpcWebHeader = "x-grpc-web"

// GrpcServerConfig hols the various objects needed by the GrpcServer to
// perform its functions.
type GrpcServerConfig struct {
	Server     *grpc.Server
	HTTPServer *http.Server

	TimeSource  blockchain.MedianTimeSource
	Chain       *blockchain.BlockChain
	ChainParams *chaincfg.Params
	DB          database.DB
	TxMemPool   *mempool.TxPool
	NetMgr      NetManager

	TxIndex   *indexers.TxIndex
	AddrIndex *indexers.AddrIndex
	CfIndex   *indexers.CfIndex
	SlpIndex  *indexers.SlpIndex
	BcmrIndex *indexers.BcmrIndex

	// MaxSubscriptions is the most subscriptions clients may hold at once,
	// over all the subscription calls.
	MaxSubscriptions int

	// AuthRequired is whether clients need the auth token to call.  When
	// they do not, any client may subscribe, so each client may hold at
	// most a quarter of MaxSubscriptions.
	AuthRequired bool

	// MaxFilterEntries is the most a subscription's transaction filter may
	// hold of what its requests add: each outpoint, address and token ID
	// counts once, and each data element once for each 20 bytes.  A
	// SubscribeTransactionStream call can add to its filter with any
	// number of requests, so without a limit its memory would have no
	// bound.  The filter also keeps at most as many outpoints of the
	// outputs it matched, dropping the oldest.
	MaxFilterEntries int

	// ScanTxOutSet enables the ScanTxOutSet RPC, off by default.
	ScanTxOutSet bool

	// ScanTxOutSetAllowNets are the networks allowed to call ScanTxOutSet.
	// Nil means loopback only.
	ScanTxOutSetAllowNets []*net.IPNet

	// ScanTxOutSetManager holds the one UTXO scan's state, shared with
	// JSON-RPC.  Nil creates one for this server.
	ScanTxOutSetManager *utxoscan.Manager
}

// GrpcServer is the gRPC server implementation. It holds all the objects
// necessary to serve the RPCs and implements the bchrpc.proto interface.
type GrpcServer struct {
	timeSource  blockchain.MedianTimeSource
	chain       *blockchain.BlockChain
	chainParams *chaincfg.Params
	db          database.DB
	txMemPool   *mempool.TxPool
	netMgr      NetManager

	txIndex   *indexers.TxIndex
	addrIndex *indexers.AddrIndex
	cfIndex   *indexers.CfIndex
	slpIndex  *indexers.SlpIndex
	bcmrIndex *indexers.BcmrIndex

	httpServer  *http.Server
	subscribe   chan *rpcEventSubscription
	unsubscribe chan *rpcEventSubscription
	events      chan interface{}
	quit        chan struct{}

	subscriptions atomic.Int32 // number held by the dispatcher

	maxSubscriptions    int
	clientSubscriptions atomic.Int64 // number held by client calls

	// maxClientShare is the most subscriptions one client may hold, or not
	// above 0 when clients have no share of their own, and clientShares
	// holds the number each client holds, by subscriptionClient's key.
	maxClientShare int
	clientSharesMu sync.Mutex
	clientShares   map[netip.Prefix]int

	maxFilterEntries int

	scanTxOutSet          bool
	scanTxOutSetAllowNets []*net.IPNet
	scanTxOutSetMgr       *utxoscan.Manager

	wg       sync.WaitGroup
	ready    atomic.Uint32 // atomic
	shutdown int32         // atomic
}

// NewGrpcServer returns a new GrpcServer which has not yet
// be started.
func NewGrpcServer(cfg *GrpcServerConfig) *GrpcServer {
	s := &GrpcServer{
		timeSource:  cfg.TimeSource,
		chain:       cfg.Chain,
		chainParams: cfg.ChainParams,
		db:          cfg.DB,
		txMemPool:   cfg.TxMemPool,
		netMgr:      cfg.NetMgr,
		txIndex:     cfg.TxIndex,
		addrIndex:   cfg.AddrIndex,
		cfIndex:     cfg.CfIndex,
		slpIndex:    cfg.SlpIndex,
		bcmrIndex:   cfg.BcmrIndex,
		httpServer:  cfg.HTTPServer,
		subscribe:   make(chan *rpcEventSubscription),
		unsubscribe: make(chan *rpcEventSubscription),
		events:      make(chan interface{}),
		quit:        make(chan struct{}),
		wg:          sync.WaitGroup{},

		maxSubscriptions: cfg.MaxSubscriptions,
		maxFilterEntries: cfg.MaxFilterEntries,

		scanTxOutSet:          cfg.ScanTxOutSet,
		scanTxOutSetAllowNets: cfg.ScanTxOutSetAllowNets,
		scanTxOutSetMgr:       cfg.ScanTxOutSetManager,
	}
	if s.scanTxOutSetMgr == nil {
		s.scanTxOutSetMgr = &utxoscan.Manager{}
	}
	if !cfg.AuthRequired {
		s.maxClientShare = (cfg.MaxSubscriptions + 3) / 4
	}
	reflection.Register(cfg.Server)
	pb.RegisterBchrpcServer(cfg.Server, s)
	serviceMap["pb.bchrpc"] = s

	// listen to changes in the mempool for adding/removing from slp entry cache
	go s.slpEventHandler()

	return s
}

// rpcEventTxAccepted indicates a new tx was accepted into the mempool.
type rpcEventTxAccepted struct {
	*mempool.TxDesc
	spent spentScripts
}

// rpcEventBlockConnected indicates a new block connected to the current best
// chain.
type rpcEventBlockConnected struct {
	*bchutil.Block
	spent   spentScripts
	journal spendJournal
}

// spendJournal holds the outputs that a connected block's transactions spend,
// in the order of their inputs, and the index of the first that each
// transaction spends.  They are read from the block's spend journal when the
// first subscription needs them and shared by all.
type spendJournal struct {
	once   sync.Once
	stxos  []blockchain.SpentTxOut
	starts []int
	err    error
}

// spentScripts holds the scripts of the outputs that the transactions of an
// event spend.  A subscription with an address filter matches an input on
// the address of the output it spends, so they are looked up when the first
// subscription needs them and shared by all, instead of once for each.
type spentScripts struct {
	once    sync.Once
	scripts map[wire.OutPoint][]byte
}

// lookup returns the function MatchAndUpdate looks up spent outputs with.
// The first call of any lookup loads the scripts with load.
func (p *spentScripts) lookup(load func() map[wire.OutPoint][]byte) prevOutScriptFunc {
	return func(op wire.OutPoint) []byte {
		p.once.Do(func() { p.scripts = load() })
		return p.scripts[op]
	}
}

// rpcEventBlockDisconnected indicates a block that was disconnected from the
// current best chain.
type rpcEventBlockDisconnected struct {
	*bchutil.Block
}

// maxSubscriptionQueue is the number of events a subscription may have
// waiting to be sent before the subscriber is considered too slow and the
// subscription is ended.
const maxSubscriptionQueue = 50000

// rpcEventKinds is a set of kinds of event, those a subscription takes.
type rpcEventKinds uint32

const (
	rpcEventsTxAccepted rpcEventKinds = 1 << iota
	rpcEventsBlockConnected
	rpcEventsBlockDisconnected
	rpcEventsDSProof

	// rpcEventsOther is the kind of any other event.
	rpcEventsOther

	// rpcEventsAll is every kind.
	rpcEventsAll = ^rpcEventKinds(0)
)

// rpcEventKind returns the kind of an event.
func rpcEventKind(event interface{}) rpcEventKinds {
	switch event.(type) {
	case *rpcEventTxAccepted:
		return rpcEventsTxAccepted
	case *rpcEventBlockConnected:
		return rpcEventsBlockConnected
	case *rpcEventBlockDisconnected:
		return rpcEventsBlockDisconnected
	case *rpcEventDSProof:
		return rpcEventsDSProof
	}
	return rpcEventsOther
}

// txEventKinds returns the kinds of event a transaction subscription takes:
// accepted transactions with includeMempool, and connected blocks with
// includeBlocks.
func txEventKinds(includeMempool, includeBlocks bool) rpcEventKinds {
	var kinds rpcEventKinds
	if includeMempool {
		kinds |= rpcEventsTxAccepted
	}
	if includeBlocks {
		kinds |= rpcEventsBlockConnected
	}
	return kinds
}

// rpcEventSubscription represents a subscription to events from the RPC server.
type rpcEventSubscription struct {
	server      *GrpcServer
	in          chan interface{} // rpc events to be put by the dispatcher
	out         chan interface{} // rpc events to be read by the client
	unsubscribe chan struct{}    // closed on unsubscribe
	done        chan struct{}    // closed when the queue handler stops
	overflowed  atomic.Bool      // set when the queue limit was hit

	// kinds holds the kinds of event the subscription takes, an
	// rpcEventKinds.  The dispatcher hands it only those, so that only
	// they wait in its queue and count toward its limit.
	kinds atomic.Uint32

	// client is the client whose share of the subscriptions a client's
	// subscription counts in, when it is valid.
	client netip.Prefix
}

// setKinds sets the kinds of event the subscription takes from now on.
func (s *rpcEventSubscription) setKinds(kinds rpcEventKinds) {
	s.kinds.Store(uint32(kinds))
}

// takes returns whether the subscription takes events of kind.
func (s *rpcEventSubscription) takes(kind rpcEventKinds) bool {
	return rpcEventKinds(s.kinds.Load())&kind != 0
}

// Events returns the channel clients listen to for new events.  It is closed
// when the server shuts down or the subscriber falls too far behind.
func (s *rpcEventSubscription) Events() <-chan interface{} {
	return s.out
}

// Overflowed returns whether the subscription ended because the subscriber
// fell too far behind.
func (s *rpcEventSubscription) Overflowed() bool {
	return s.overflowed.Load()
}

// Unsubscribe is to be called by the client to stop the subscription.  It
// must be called exactly once.
func (s *rpcEventSubscription) Unsubscribe() {
	close(s.unsubscribe)
	select {
	case s.server.unsubscribe <- s:
	case <-s.server.quit:
	}
}

// closedErr returns the error a stream returns once the events channel of the
// subscription is closed.
func (s *rpcEventSubscription) closedErr() error {
	// The queue handler closes the events channel before it records an
	// overflow, and closes done after.
	<-s.done
	if s.Overflowed() {
		return status.Error(codes.ResourceExhausted,
			"subscriber too slow, too many events queued")
	}
	return status.Error(codes.Unavailable, "server shutting down")
}

// subscribeEvents returns a new subscription to the events of the given kinds
// the RPC server receives.  The subscription ends once more than maxQueue
// events are waiting to be read, or never when maxQueue is 0.
func (s *GrpcServer) subscribeEvents(maxQueue int, kinds rpcEventKinds) *rpcEventSubscription {
	sub := &rpcEventSubscription{
		server:      s,
		in:          make(chan interface{}),
		out:         make(chan interface{}),
		unsubscribe: make(chan struct{}),
		done:        make(chan struct{}),
	}
	sub.setKinds(kinds)

	// Start a queue handler for the subscription so that slow connections don't
	// hold up faster ones.
	s.wg.Go(func() {
		defer close(sub.done)
		if !queueHandler(sub.in, sub.out, s.quit, sub.unsubscribe,
			maxQueue) {

			sub.overflowed.Store(true)
		}
	})

	select {
	case s.subscribe <- sub:
	case <-s.quit:
	}
	return sub
}

// subscribeClient returns a new subscription to the events of the given kinds
// for the call of a client whose call has the context ctx, or a
// ResourceExhausted error when clients hold maxSubscriptions already or this
// client holds its share of them.  Every subscription is handed the events of
// its kinds and holds goroutines and a queue, and without an auth token any
// client may subscribe, so the limit bounds that work, and the shares keep one
// client from taking every place.  The subscription must be ended with
// unsubscribeClient.
func (s *GrpcServer) subscribeClient(ctx context.Context, kinds rpcEventKinds) (*rpcEventSubscription, error) {
	var client netip.Prefix
	if s.maxClientShare > 0 {
		client = subscriptionClient(ctx)
	}
	if client.IsValid() {
		s.clientSharesMu.Lock()
		if s.clientShares[client] >= s.maxClientShare {
			s.clientSharesMu.Unlock()
			return nil, status.Errorf(codes.ResourceExhausted,
				"too many subscriptions from one client, the limit is %d",
				s.maxClientShare)
		}
		if s.clientShares == nil {
			s.clientShares = make(map[netip.Prefix]int)
		}
		s.clientShares[client]++
		s.clientSharesMu.Unlock()
	}
	if s.clientSubscriptions.Add(1) > int64(s.maxSubscriptions) {
		s.clientSubscriptions.Add(-1)
		s.releaseClientShare(client)
		return nil, status.Errorf(codes.ResourceExhausted,
			"too many subscriptions, the limit is %d", s.maxSubscriptions)
	}
	sub := s.subscribeEvents(maxSubscriptionQueue, kinds)
	sub.client = client
	return sub, nil
}

// unsubscribeClient ends a subscription subscribeClient returned and frees its
// place, and its place in its client's share.
func (s *GrpcServer) unsubscribeClient(sub *rpcEventSubscription) {
	sub.Unsubscribe()
	s.clientSubscriptions.Add(-1)
	s.releaseClientShare(sub.client)
}

// releaseClientShare frees a place in the share of client, when it is valid.
func (s *GrpcServer) releaseClientShare(client netip.Prefix) {
	if !client.IsValid() {
		return
	}
	s.clientSharesMu.Lock()
	s.clientShares[client]--
	if s.clientShares[client] <= 0 {
		delete(s.clientShares, client)
	}
	s.clientSharesMu.Unlock()
}

// subscriptionClient returns the client whose call has the context ctx, as
// the shares of the subscriptions count clients: its IPv4 address, or the /56
// of its IPv6 address, as a site is commonly given a whole /56; a client with
// more addresses can still hold more.  A client at a loopback, private or
// link-local address, usually a proxy in front of the server carrying many
// clients, has no share of its own, nor has one whose address cannot be read;
// for them it returns an invalid prefix.
func subscriptionClient(ctx context.Context) netip.Prefix {
	p, ok := peer.FromContext(ctx)
	if !ok || p.Addr == nil {
		return netip.Prefix{}
	}
	addrPort, err := netip.ParseAddrPort(p.Addr.String())
	if err != nil {
		return netip.Prefix{}
	}
	addr := addrPort.Addr().Unmap()
	if addr.IsLoopback() || addr.IsPrivate() || addr.IsLinkLocalUnicast() {
		return netip.Prefix{}
	}
	bits := 56
	if addr.Is4() {
		bits = 32
	}
	client, err := addr.Prefix(bits)
	if err != nil {
		return netip.Prefix{}
	}
	return client
}

// numSubscriptions returns the number of subscriptions the dispatcher holds.
func (s *GrpcServer) numSubscriptions() int {
	return int(s.subscriptions.Load())
}

// runEventDispatcher runs a process that will forward new incoming events to
// all the currently active client processes.
//
// It should be run in a goroutine and calls Done on the wait group on finish.
func (s *GrpcServer) runEventDispatcher() {
	defer s.wg.Done()

	subscriptions := make(map[*rpcEventSubscription]struct{})
	for {
		select {
		case newSub := <-s.subscribe:
			subscriptions[newSub] = struct{}{}
			s.subscriptions.Store(int32(len(subscriptions)))

		case sub := <-s.unsubscribe:
			delete(subscriptions, sub)
			s.subscriptions.Store(int32(len(subscriptions)))

		case event := <-s.events:
			// Dispatch to all clients that take its kind.  The queue
			// handlers never block for long while they run.
			kind := rpcEventKind(event)
			for sub := range subscriptions {
				if !sub.takes(kind) {
					continue
				}
				select {
				case sub.in <- event:

				case <-sub.done:
					// The client unsubscribed or fell too far
					// behind, so just delete it.
					delete(subscriptions, sub)
				}
			}
			s.subscriptions.Store(int32(len(subscriptions)))

		case <-s.quit:
			for sub := range subscriptions {
				close(sub.in)
			}
			return
		}
	}
}

// dispatchEvent dispatches an event and makes sure it doesn't block when the
// server is shutting down.
func (s *GrpcServer) dispatchEvent(event interface{}) {
	select {
	case s.events <- event:
	case <-s.quit:
	}
}

// NotifyNewTransactions is called by the server when new transactions
// are accepted in the mempool.
func (s *GrpcServer) NotifyNewTransactions(txs []*mempool.TxDesc) {
	for _, txDesc := range txs {
		s.dispatchEvent(&rpcEventTxAccepted{TxDesc: txDesc})
	}
}

// handleBlockchainNotification handles the callback from the blockchain package
// that notifies the RPC server about changes in the chain.
func (s *GrpcServer) handleBlockchainNotification(notification *blockchain.Notification) {
	switch notification.Type {

	case blockchain.NTBlockConnected:
		block, ok := notification.Data.(*bchutil.Block)
		if !ok {
			log.Warnf("Chain connected notification is not a block.")
			break
		}
		s.dispatchEvent(&rpcEventBlockConnected{Block: block})

	case blockchain.NTBlockDisconnected:
		block, ok := notification.Data.(*bchutil.Block)
		if !ok {
			log.Warnf("Chain disconnected notification is not a block.")
			break
		}
		s.dispatchEvent(&rpcEventBlockDisconnected{block})
	}
}

// Start will start the GrpcServer, subscribe to blockchain notifications
// and start the EventDispatcher in a new goroutine.
func (s *GrpcServer) Start() {
	if s.ready.Swap(1) != 0 {
		panic("service already started")
	}

	s.wg.Add(1)
	s.chain.Subscribe(s.handleBlockchainNotification)
	go s.runEventDispatcher()
}

// Stop is used by server.go to stop the gRPC listener.
func (s *GrpcServer) Stop() error {
	if atomic.AddInt32(&s.shutdown, 1) != 1 {
		log.Infof("gRPC server is already in the process of shutting down")
		return nil
	}
	log.Warnf("gRPC server shutting down")
	err := s.httpServer.Close()
	if err != nil {
		log.Errorf("Problem shutting down grpc: %v", err)
		return err
	}
	close(s.quit)
	s.wg.Wait()
	log.Infof("gRPC server shutdown complete")
	return nil
}

// checkReady returns if the server is ready to serve data.
func (s *GrpcServer) checkReady() bool {
	return s.ready.Load() != 0
}

// GetMempoolInfo returns the state of the current mempool.
func (s *GrpcServer) GetMempoolInfo(ctx context.Context, req *pb.GetMempoolInfoRequest) (*pb.GetMempoolInfoResponse, error) {
	nBytes := uint32(0)
	for _, txDesc := range s.txMemPool.TxDescs() {
		nBytes += uint32(txDesc.Tx.MsgTx().SerializeSize())
	}
	resp := &pb.GetMempoolInfoResponse{
		Size:  uint32(s.txMemPool.Count()),
		Bytes: nBytes,
	}
	return resp, nil
}

// GetMempool returns information about all of the transactions currently in the memory pool.
// Offers an option to return full transactions or just transactions hashes.
func (s *GrpcServer) GetMempool(ctx context.Context, req *pb.GetMempoolRequest) (*pb.GetMempoolResponse, error) {
	rawMempool := s.txMemPool.MiningDescs()
	resp := &pb.GetMempoolResponse{}
	for _, txDesc := range rawMempool {
		if req.FullTransactions {
			respTx, err := marshalTransactionChecked(txDesc.Tx, 0, 0, nil, 0, 0, s)
			if err != nil {
				return nil, status.Error(codes.Internal, "failed to load slp index entry")
			}
			stxos, err := s.txMemPool.FetchInputUtxos(txDesc.Tx)
			if err != nil {
				continue
			}
			for i, in := range txDesc.Tx.MsgTx().TxIn {
				entry := stxos.LookupEntry(in.PreviousOutPoint)
				if entry != nil {
					tokenData := entry.TokenData()
					if !tokenData.IsEmpty() {
						respTx.Inputs[i].CashToken = getPbCashTokenDataFromTokenData(tokenData)
					}

					respTx.Inputs[i].Value = entry.Amount()
					respTx.Inputs[i].PreviousScript = entry.PkScript()

					_, addrs, _, err := txscript.ExtractPkScriptAddrs(entry.PkScript(), s.chainParams)
					if err == nil && len(addrs) > 0 {
						respTx.Inputs[i].Address = addrs[0].String()
					}
				}
			}

			resp.TransactionData = append(resp.TransactionData, &pb.GetMempoolResponse_TransactionData{
				TxidsOrTxs: &pb.GetMempoolResponse_TransactionData_Transaction{
					Transaction: respTx,
				},
			})
		} else {
			resp.TransactionData = append(resp.TransactionData, &pb.GetMempoolResponse_TransactionData{
				TxidsOrTxs: &pb.GetMempoolResponse_TransactionData_TransactionHash{
					TransactionHash: txDesc.Tx.Hash().CloneBytes(),
				},
			})
		}
	}
	return resp, nil
}

// bitcoinNet returns the GetBlockchainInfo network type for the given
// chain parameters.  It compares the params themselves because testnet4 and
// chipnet share the same network magic.
func bitcoinNet(params *chaincfg.Params) (pb.GetBlockchainInfoResponse_BitcoinNet, error) {
	switch params {
	case &chaincfg.MainNetParams:
		return pb.GetBlockchainInfoResponse_MAINNET, nil
	case &chaincfg.TestNet3Params:
		return pb.GetBlockchainInfoResponse_TESTNET3, nil
	case &chaincfg.TestNet4Params:
		return pb.GetBlockchainInfoResponse_TESTNET4, nil
	case &chaincfg.ChipNetParams:
		return pb.GetBlockchainInfoResponse_CHIPNET, nil
	case &chaincfg.RegressionNetParams:
		return pb.GetBlockchainInfoResponse_REGTEST, nil
	case &chaincfg.SimNetParams:
		return pb.GetBlockchainInfoResponse_SIMNET, nil
	}
	return 0, status.Error(codes.Internal, "unknown network parameters")
}

// GetBlockchainInfo returns info about the blockchain including the most recent
// block hash and height.
func (s *GrpcServer) GetBlockchainInfo(ctx context.Context, req *pb.GetBlockchainInfoRequest) (*pb.GetBlockchainInfoResponse, error) {
	bestSnapShot := s.chain.BestSnapshot()

	net, err := bitcoinNet(s.chainParams)
	if err != nil {
		return nil, err
	}

	gsEnabled := false
	if s.slpIndex != nil {
		gsEnabled = s.slpIndex.GraphSearchEnabled()
	}

	bestHeader := s.chain.BestHeader()

	resp := &pb.GetBlockchainInfoResponse{
		AddrIndex:      s.addrIndex != nil,
		TxIndex:        s.txIndex != nil,
		SlpIndex:       s.slpIndex != nil,
		SlpGraphsearch: gsEnabled,
		BcmrIndex:      s.bcmrIndex != nil,
		BestHeight:     bestSnapShot.Height,
		BestTicks:      bestSnapShot.Ticks,
		BestBlockHash:  bestSnapShot.Hash[:],
		BitcoinNet:     net,
		Difficulty:     getDifficultyRatio(bestSnapShot.Bits, s.chainParams),
		MedianTime:     bestSnapShot.MedianTime.Unix(),
		TargetTime:     bestSnapShot.TickSchedule.BlockInterval(bestSnapShot.Height),
		NextTargetTime: bestSnapShot.NextBlockInterval,
		Headers:        bestHeader.Height,
		HeadersTicks:   bestHeader.Ticks,
		UpgradeStatus: getPbUpgradeStatus(upgradestatus.Upgrade2027(s.chain,
			s.chainParams, bestSnapShot)),
	}
	return resp, nil
}

// getPbUpgradeStatus returns the status of an upgrade for GetBlockchainInfo.
func getPbUpgradeStatus(status *upgradestatus.Status) *pb.UpgradeStatus {
	block := func(block *upgradestatus.Block) *pb.UpgradeStatus_ActivationBlock {
		if block == nil {
			return nil
		}
		return &pb.UpgradeStatus_ActivationBlock{
			Height: block.Height,
			Hash:   block.Hash[:],
		}
	}
	return &pb.UpgradeStatus{
		Name:             status.Name,
		MempoolActivated: status.MempoolActivated,
		// The override is limited to int64, but the parameter is not.
		MempoolActivationMtp: int64(min(status.MempoolActivationMTP,
			math.MaxInt64)),
		BlockPreactivation:  block(status.PreActivation),
		BlockPostactivation: block(status.PostActivation),
	}
}

// GetBlockInfo returns metadata and info for a specified block.
func (s *GrpcServer) GetBlockInfo(ctx context.Context, req *pb.GetBlockInfoRequest) (*pb.GetBlockInfoResponse, error) {
	var (
		block *bchutil.Block
		err   error
	)
	if len(req.GetHash()) == 0 {
		block, err = s.chain.BlockByHeight(req.GetHeight())
	} else {
		var h *chainhash.Hash
		h, err = chainhash.NewHash(req.GetHash())
		if err != nil {
			return nil, status.Errorf(codes.InvalidArgument, "invalid hash: %v", err)
		}
		block, err = s.chain.BlockByHash(h)
	}
	if err != nil || block == nil {
		return nil, status.Error(codes.NotFound, "block not found")
	}

	medianTime, err := s.chain.MedianTimeByHash(block.Hash())
	if err != nil {
		return nil, status.Error(codes.Internal, "error calculating median time for block")
	}

	ticks, confirmations, confirmationsTicks, err := s.chain.BlockTicksAndConfirmationsByHash(block.Hash())
	if err != nil {
		return nil, status.Error(codes.Internal, "error calculating ticks for block")
	}

	resp := &pb.GetBlockInfoResponse{
		Info: marshalBlockInfo(block, confirmations, confirmationsTicks, ticks, medianTime, s.chainParams),
	}

	nextHeader, err := s.chain.HeaderByHeight(block.Height() + 1)
	if err == nil {
		nextHash := nextHeader.BlockHash()
		resp.Info.NextBlockHash = nextHash.CloneBytes()
	}

	return resp, nil
}

// GetBlock returns detailed data for a block.
func (s *GrpcServer) GetBlock(ctx context.Context, req *pb.GetBlockRequest) (*pb.GetBlockResponse, error) {
	var (
		block *bchutil.Block
		err   error
	)
	if len(req.GetHash()) == 0 {
		block, err = s.chain.BlockByHeight(req.GetHeight())
	} else {
		var h *chainhash.Hash
		h, err = chainhash.NewHash(req.GetHash())
		if err != nil {
			return nil, status.Errorf(codes.InvalidArgument, "invalid hash: %v", err)
		}
		block, err = s.chain.BlockByHash(h)
	}
	if err != nil || block == nil {
		return nil, status.Error(codes.NotFound, "block not found")
	}

	ticks, confirmations, confirmationsTicks, err := s.chain.BlockTicksAndConfirmationsByHash(block.Hash())
	if err != nil {
		return nil, status.Error(codes.Internal, "error calculating ticks for block")
	}
	medianTime, err := s.chain.MedianTimeByHash(block.Hash())
	if err != nil {
		return nil, status.Error(codes.Internal, "error calculating median time for block")
	}
	resp := &pb.GetBlockResponse{
		Block: &pb.Block{
			Info: marshalBlockInfo(block, confirmations, confirmationsTicks, ticks, medianTime, s.chainParams),
		},
	}

	nextHeader, err := s.chain.HeaderByHeight(block.Height() + 1)
	if err == nil {
		nextHash := nextHeader.BlockHash()
		resp.Block.Info.NextBlockHash = nextHash.CloneBytes()
	}

	var spentTxos []blockchain.SpentTxOut
	if req.FullTransactions {
		spentTxos, err = s.chain.FetchSpendJournal(block)
		if err != nil {
			return nil, status.Error(codes.Internal, "error loading spend journal")
		}
	}
	spendIdx := 0
	for idx, tx := range block.Transactions() {
		if req.FullTransactions {
			header := block.MsgBlock().Header
			respTx, err := marshalTransactionChecked(tx, confirmations, confirmationsTicks, &header, block.Height(), ticks.Ticks, s)
			if err != nil {
				return nil, status.Error(codes.Internal, "failed to load slp index entry")
			}
			for i := range tx.MsgTx().TxIn {
				if idx > 0 {
					stxo := spentTxos[spendIdx]

					pk, cashToken, err := getPbCashTokenDataFormPkScriptIfExists(stxo.PkScript)
					if err != nil {
						log.Debugf("could not parse token data for %v index: %v", tx.Hash(), uint32(i))
					}
					if err != nil || cashToken == nil {
						pk = stxo.PkScript
					} else { // cash token data exists.
						respTx.Inputs[i].CashToken = cashToken
					}

					respTx.Inputs[i].Value = stxo.Amount
					respTx.Inputs[i].PreviousScript = pk

					_, addrs, _, err := txscript.ExtractPkScriptAddrs(pk, s.chainParams)
					if err == nil && len(addrs) > 0 {
						respTx.Inputs[i].Address = addrs[0].String()
						s.setInputSlpTokenAddress(respTx.Inputs[i], addrs[0])
					}

					spendIdx++
				}
			}

			resp.Block.TransactionData = append(resp.Block.TransactionData, &pb.Block_TransactionData{
				TxidsOrTxs: &pb.Block_TransactionData_Transaction{
					Transaction: respTx,
				},
			})
		} else {
			resp.Block.TransactionData = append(resp.Block.TransactionData, &pb.Block_TransactionData{
				TxidsOrTxs: &pb.Block_TransactionData_TransactionHash{
					TransactionHash: tx.Hash().CloneBytes(),
				},
			})
		}
	}
	return resp, nil
}

// GetRawBlock returns a block in a serialized format.
func (s *GrpcServer) GetRawBlock(ctx context.Context, req *pb.GetRawBlockRequest) (*pb.GetRawBlockResponse, error) {
	var (
		block *bchutil.Block
		err   error
	)
	if len(req.GetHash()) == 0 {
		block, err = s.chain.BlockByHeight(req.GetHeight())
	} else {
		var h *chainhash.Hash
		h, err = chainhash.NewHash(req.GetHash())
		if err != nil {
			return nil, status.Errorf(codes.InvalidArgument, "invalid hash: %v", err)
		}
		block, err = s.chain.BlockByHash(h)
	}
	if err != nil || block == nil {
		return nil, status.Error(codes.NotFound, "block not found")
	}

	var buf bytes.Buffer
	if err := block.MsgBlock().BchEncode(&buf, wire.ProtocolVersion, wire.BaseEncoding); err != nil {
		return nil, status.Error(codes.Internal, "block serialization error")
	}
	resp := &pb.GetRawBlockResponse{
		Block: buf.Bytes(),
	}
	return resp, nil
}

// GetBlockFilter returns the compact filter (cf) of a block as a Golomb-Rice encoded set.
//
// **Requires CfIndex**
func (s *GrpcServer) GetBlockFilter(ctx context.Context, req *pb.GetBlockFilterRequest) (*pb.GetBlockFilterResponse, error) {
	if s.cfIndex == nil {
		return nil, status.Error(codes.Unavailable, "cfindex required")
	}

	var (
		blockHash *chainhash.Hash
		err       error
	)
	if len(req.GetHash()) == 0 {
		blockHash, err = s.chain.BlockHashByHeight(req.GetHeight())
		if err != nil {
			return nil, status.Errorf(codes.NotFound, "block not found at height %d", req.GetHeight())
		}
	} else {
		blockHash, err = chainhash.NewHash(req.GetHash())
		if err != nil {
			return nil, status.Errorf(codes.InvalidArgument, "invalid hash: %v", err)
		}
	}
	filter, err := s.cfIndex.FilterByBlockHash(blockHash, wire.GCSFilterRegular)
	if err != nil {
		return nil, status.Error(codes.NotFound, "filter not found")
	}

	resp := &pb.GetBlockFilterResponse{
		Filter: filter,
	}
	return resp, nil
}

// GetHeaders takes a block locator object and returns a batch of no more than 2000
// headers. Upon parsing the block locator, if the server concludes there has been a
// fork, it will send headers starting at the fork point, or genesis if no blocks in
// the locator are in the best chain. If the locator is already at the tip no headers
// will be returned.
// see: bchd/bchrpc/documentation/wallet_operation.md
func (s *GrpcServer) GetHeaders(ctx context.Context, req *pb.GetHeadersRequest) (*pb.GetHeadersResponse, error) {
	var (
		locator blockchain.BlockLocator
		err     error
	)
	for _, b := range req.BlockLocatorHashes {
		blockHash, err := chainhash.NewHash(b)
		if err != nil {
			return nil, status.Error(codes.InvalidArgument, "invalid locator hash")
		}
		locator = append(locator, blockHash)
	}
	var stopHash chainhash.Hash
	if len(req.StopHash) > 0 {
		hash, err := chainhash.NewHash(req.StopHash)
		if err != nil {
			return nil, status.Errorf(codes.InvalidArgument, "invalid stop hash %v", err)
		}
		stopHash = *hash
	}

	headers := s.chain.LocateHeaders(locator, &stopHash)
	resp := &pb.GetHeadersResponse{}

	var startHeight int32
	if len(headers) > 0 {
		startHash := headers[0].BlockHash()
		startHeight, err = s.chain.BlockHeightByHash(&startHash)
		if err != nil {
			return nil, status.Error(codes.Internal, "error loading start header height")
		}
	}
	for i, header := range headers {
		hash := header.BlockHash()
		height := startHeight + int32(i)
		ticks, confirmations, confirmationsTicks, err := s.chain.BlockTicksAndConfirmationsByHash(&hash)
		if err != nil {
			return nil, status.Error(codes.Internal, "error loading header ticks")
		}
		resp.Headers = append(resp.Headers, &pb.BlockInfo{
			Difficulty:         getDifficultyRatio(header.Bits, s.chainParams),
			Hash:               hash.CloneBytes(),
			Height:             height,
			Ticks:              ticks.Ticks,
			Version:            header.Version,
			Timestamp:          header.Timestamp.Unix(),
			MerkleRoot:         header.MerkleRoot.CloneBytes(),
			Nonce:              header.Nonce,
			Bits:               header.Bits,
			PreviousBlock:      header.PrevBlock.CloneBytes(),
			Confirmations:      confirmations,
			ConfirmationsTicks: confirmationsTicks,
			TargetTime:         ticks.Interval,
			NextTargetTime:     ticks.NextInterval,
		})
	}

	return resp, nil
}

// GetTransaction returns a transaction given its hash.
//
// **Requires TxIndex**
// **Requires SlpIndex for all token metadata
func (s *GrpcServer) GetTransaction(ctx context.Context, req *pb.GetTransactionRequest) (*pb.GetTransactionResponse, error) {
	if s.txIndex == nil {
		return nil, status.Error(codes.Unavailable, "txindex required")
	}

	if req.IncludeTokenMetadata && s.slpIndex == nil {
		return nil, status.Error(codes.Unavailable, "slpindex required")
	}

	txHash, err := chainhash.NewHash(req.Hash)
	if err != nil {
		return nil, status.Errorf(codes.InvalidArgument, "invalid transaction hash %v", err)
	}

	if txDesc, err := s.txMemPool.FetchTxDesc(txHash); err == nil {
		tx, err := marshalTransactionChecked(txDesc.Tx, 0, 0, nil, 0, 0, s)
		if err != nil {
			return nil, status.Error(codes.Internal, "failed to load slp index entry")
		}
		tx.Timestamp = txDesc.Added.Unix()

		view, err := s.txMemPool.FetchInputUtxos(txDesc.Tx)
		if err == nil {
			for i, in := range txDesc.Tx.MsgTx().TxIn {
				stxo := view.LookupEntry(in.PreviousOutPoint)
				if stxo != nil {
					tokenData := stxo.TokenData()
					if !tokenData.IsEmpty() {
						tx.Inputs[i].CashToken = getPbCashTokenDataFromTokenData(tokenData)
					}

					tx.Inputs[i].Value = stxo.Amount()
					tx.Inputs[i].PreviousScript = stxo.PkScript()

					_, addrs, _, err := txscript.ExtractPkScriptAddrs(stxo.PkScript(), s.chainParams)
					if err == nil && len(addrs) > 0 {
						tx.Inputs[i].Address = addrs[0].String()
						s.setInputSlpTokenAddress(tx.Inputs[i], addrs[0])
					}
				}
			}
		}

		var tokenMetadata *pb.SlpTokenMetadata
		if req.IncludeTokenMetadata && tx.SlpTransactionInfo.ValidityJudgement == pb.SlpTransactionInfo_VALID {
			tokenID, err := chainhash.NewHash(tx.SlpTransactionInfo.TokenId)
			if err != nil {
				return nil, status.Errorf(codes.Internal, "an unknown problem occurred when parsing token id: %s: %v", hex.EncodeToString(tx.SlpTransactionInfo.TokenId), err)
			}
			tokenMetadata, err = s.tokenMetadataOrNil(*tokenID)
			if err != nil {
				return nil, status.Error(codes.Internal, "failed to load slp token metadata")
			}
		}

		resp := &pb.GetTransactionResponse{
			Transaction:   tx,
			TokenMetadata: tokenMetadata,
		}
		return resp, nil
	}

	txBytes, blockHeight, blockHash, err := s.fetchTransactionFromBlock(txHash)
	if err != nil {
		return nil, err
	}

	// Deserialize the transaction
	var msgTx wire.MsgTx
	err = msgTx.Deserialize(bytes.NewReader(txBytes))
	if err != nil {
		return nil, status.Errorf(codes.Internal, "failed to deserialize transaction: %v", err)
	}

	header, err := s.chain.HeaderByHash(blockHash)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "failed to load block header %v", err)
	}

	ticks, confirmations, confirmationsTicks, err := s.chain.BlockTicksAndConfirmationsByHash(blockHash)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "failed to load block ticks %v", err)
	}

	respTx, err := marshalTransactionChecked(bchutil.NewTx(&msgTx), confirmations, confirmationsTicks, &header, blockHeight, ticks.Ticks, s)
	if err != nil {
		return nil, status.Error(codes.Internal, "failed to load slp index entry")
	}
	if s.txIndex != nil {
		if err := s.setInputMetadata(respTx); err != nil {
			return nil, err
		}
	}

	var tokenMetadata *pb.SlpTokenMetadata
	if req.IncludeTokenMetadata && respTx.SlpTransactionInfo.ValidityJudgement == pb.SlpTransactionInfo_VALID {
		tokenID, err := chainhash.NewHash(respTx.SlpTransactionInfo.TokenId)
		if err != nil {
			return nil, status.Errorf(codes.Internal, "an unknown problem occurred when parsing token id %s: %v", hex.EncodeToString(respTx.SlpTransactionInfo.TokenId), err)
		}
		tokenMetadata, err = s.tokenMetadataOrNil(*tokenID)
		if err != nil {
			return nil, status.Error(codes.Internal, "failed to load slp token metadata")
		}
	}

	resp := &pb.GetTransactionResponse{
		Transaction:   respTx,
		TokenMetadata: tokenMetadata,
	}

	return resp, nil
}

// GetRawTransaction returns a serialized transaction given a transaction hash.
//
// **Requires TxIndex**
func (s *GrpcServer) GetRawTransaction(ctx context.Context, req *pb.GetRawTransactionRequest) (*pb.GetRawTransactionResponse, error) {
	if s.txIndex == nil {
		return nil, status.Error(codes.Unavailable, "txindex required")
	}

	txHash, err := chainhash.NewHash(req.Hash)
	if err != nil {
		return nil, status.Errorf(codes.InvalidArgument, "invalid transaction hash: %v", err)
	}

	if tx, err := s.txMemPool.FetchTransaction(txHash); err == nil {
		var buf bytes.Buffer
		if err := tx.MsgTx().BchEncode(&buf, wire.ProtocolVersion, wire.BaseEncoding); err != nil {
			return nil, status.Error(codes.Internal, "error serializing transaction")
		}
		resp := &pb.GetRawTransactionResponse{
			Transaction: buf.Bytes(),
		}
		return resp, nil
	}

	txBytes, _, _, err := s.fetchTransactionFromBlock(txHash)
	if err != nil {
		return nil, err
	}

	resp := &pb.GetRawTransactionResponse{
		Transaction: txBytes,
	}

	return resp, nil
}

// GetAddressTransactions returns the transactions for the given address. Offers offset,
// limit, and from block options.
//
// **Requires AddressIndex**
func (s *GrpcServer) GetAddressTransactions(ctx context.Context, req *pb.GetAddressTransactionsRequest) (*pb.GetAddressTransactionsResponse, error) {
	if s.addrIndex == nil {
		return nil, status.Error(codes.Unavailable, "addrindex required")
	}

	if req.NbFetch > maxAddressQuerySize {
		return nil, status.Errorf(codes.InvalidArgument, "nbfetch exceeds max of %d", maxAddressQuerySize)
	}

	// Attempt to decode the supplied address.
	addr, err := bchutil.DecodeAddress(req.Address, s.chainParams)
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, "invalid address")
	}

	// use cash address format
	addr, err = toCashAddress(addr, s.chainParams)
	if err != nil {
		return nil, status.Errorf(codes.InvalidArgument, "invalid address: %v", err)
	}

	startHeight := int32(0)
	if len(req.GetHash()) == 0 {
		startHeight = req.GetHeight()
	} else {
		h, err := chainhash.NewHash(req.GetHash())
		if err != nil {
			return nil, status.Errorf(codes.InvalidArgument, "invalid hash: %v", err)
		}
		// If error here we'll just use the genesis
		startHeight, _ = s.chain.BlockHeightByHash(h)
	}

	// The address's memory pool transactions are listed before its history
	// is read, and those confirmed in the history read, by a block whose
	// transactions the memory pool has yet to remove, are left out.
	unconfirmedTxs := s.addrIndex.UnconfirmedTxnsForAddress(addr)
	confirmedTxs, confirmedCount, unconfirmedTxs, err := s.fetchTransactionsByAddress(addr, startHeight, req.NbFetch, req.NbSkip, true, unconfirmedTxs)
	if err != nil {
		return nil, err
	}

	resp := &pb.GetAddressTransactionsResponse{ConfirmedCount: confirmedCount}

	for _, cTx := range confirmedTxs {
		blockHash := cTx.blockHeader.BlockHash()
		ticks, confirmations, confirmationsTicks, err := s.chain.BlockTicksAndConfirmationsByHash(&blockHash)
		if err != nil {
			return nil, status.Error(codes.Internal, "failed to load block ticks")
		}
		tx, err := marshalTransactionChecked(bchutil.NewTx(&cTx.tx), confirmations, confirmationsTicks, cTx.blockHeader, cTx.blockHeight, ticks.Ticks, s)
		if err != nil {
			return nil, status.Error(codes.Internal, "failed to load slp index entry")
		}
		resp.ConfirmedTransactions = append(resp.ConfirmedTransactions, tx)
	}
	// The inputs of all the transactions are done at once, so a transaction
	// that many of them spend from is read once.
	if s.txIndex != nil {
		if err := s.setInputMetadata(resp.ConfirmedTransactions...); err != nil {
			return nil, err
		}
	}

	for _, uTx := range unconfirmedTxs {
		tx, err := marshalTransactionChecked(uTx, 0, 0, nil, 0, 0, s)
		if err != nil {
			return nil, status.Error(codes.Internal, "failed to load slp index entry")
		}
		txDesc, err := s.txMemPool.FetchTxDesc(uTx.Hash())
		if err != nil {
			continue
		}
		view, err := s.txMemPool.FetchInputUtxos(txDesc.Tx)
		if err == nil {
			for i, in := range txDesc.Tx.MsgTx().TxIn {
				stxo := view.LookupEntry(in.PreviousOutPoint)
				if stxo != nil {
					tokenData := stxo.TokenData()
					if !tokenData.IsEmpty() {
						tx.Inputs[i].CashToken = getPbCashTokenDataFromTokenData(tokenData)
					}

					tx.Inputs[i].Value = stxo.Amount()
					tx.Inputs[i].PreviousScript = stxo.PkScript()

					_, addrs, _, err := txscript.ExtractPkScriptAddrs(stxo.PkScript(), s.chainParams)
					if err == nil && len(addrs) > 0 {
						tx.Inputs[i].Address = addrs[0].String()
						s.setInputSlpTokenAddress(tx.Inputs[i], addrs[0])
					}
				}
			}
		}
		mempoolTx := &pb.MempoolTransaction{
			Transaction:      tx,
			Fee:              txDesc.Fee,
			AddedTime:        txDesc.Added.Unix(),
			AddedHeight:      txDesc.Height,
			AddedTicks:       txDesc.Ticks,
			FeePerKb:         txDesc.FeePerKB,
			StartingPriority: 0, // deprecated
		}
		resp.UnconfirmedTransactions = append(resp.UnconfirmedTransactions, mempoolTx)
	}

	return resp, nil
}

// GetRawAddressTransactions returns the raw transactions for the given address. Offers offset,
// limit, and from block options.
//
// **Requires AddressIndex**
func (s *GrpcServer) GetRawAddressTransactions(ctx context.Context, req *pb.GetRawAddressTransactionsRequest) (*pb.GetRawAddressTransactionsResponse, error) {
	if s.addrIndex == nil {
		return nil, status.Error(codes.Unavailable, "addrindex required")
	}

	if req.NbFetch > maxAddressQuerySize {
		return nil, status.Errorf(codes.InvalidArgument, "nbfetch exceeds max of %d", maxAddressQuerySize)
	}

	// Attempt to decode the supplied address.
	addr, err := bchutil.DecodeAddress(req.Address, s.chainParams)
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, "invalid address")
	}

	// use cash address format
	addr, err = toCashAddress(addr, s.chainParams)
	if err != nil {
		return nil, status.Errorf(codes.InvalidArgument, "invalid address: %v", err)
	}

	startHeight := int32(0)
	if len(req.GetHash()) == 0 {
		startHeight = req.GetHeight()
	} else {
		h, err := chainhash.NewHash(req.GetHash())
		if err != nil {
			return nil, status.Errorf(codes.InvalidArgument, "invalid hash: %v", err)
		}
		// If error here we'll just use the genesis
		startHeight, _ = s.chain.BlockHeightByHash(h)
	}

	// The memory pool transactions confirmed in the history read are left
	// out, as in GetAddressTransactions.
	unconfirmedTxs := s.addrIndex.UnconfirmedTxnsForAddress(addr)
	confirmedTxs, confirmedCount, unconfirmedTxs, err := s.fetchTransactionsByAddress(addr, startHeight, req.NbFetch, req.NbSkip, true, unconfirmedTxs)
	if err != nil {
		return nil, err
	}

	resp := &pb.GetRawAddressTransactionsResponse{ConfirmedCount: confirmedCount}

	for _, cTx := range confirmedTxs {
		resp.ConfirmedTransactions = append(resp.ConfirmedTransactions, cTx.txBytes)
	}

	for _, uTx := range unconfirmedTxs {
		var buf bytes.Buffer
		if err := uTx.MsgTx().BchEncode(&buf, wire.ProtocolVersion, wire.BaseEncoding); err != nil {
			return nil, status.Error(codes.Internal, "error serializing mempool transaction")
		}
		resp.UnconfirmedTransactions = append(resp.UnconfirmedTransactions, buf.Bytes())
	}

	return resp, nil
}

// addressUnspentPageSize is how many transactions of an address's history
// GetAddressUnspentOutputs loads at a time.  It is a variable for tests.
var addressUnspentPageSize = 10000

// errChainReorganized is the error of a GetAddressUnspentOutputs call during
// which a block was disconnected from the main chain, so that its answer could
// mix outputs of both branches.  The client can call again.
var errChainReorganized = status.Error(codes.Aborted,
	"the chain reorganized during the call")

// addressUnspentListHook and addressUnspentScanHook, when set, are called by
// GetAddressUnspentOutputs once it has listed the address's memory pool
// transactions, and once it has read the address's confirmed history.  They
// are for tests.
var addressUnspentListHook, addressUnspentScanHook func()

// GetAddressUnspentOutputs returns all the unspent transaction outputs
// for the given address.
//
// **Requires AddressIndex**
func (s *GrpcServer) GetAddressUnspentOutputs(ctx context.Context, req *pb.GetAddressUnspentOutputsRequest) (*pb.GetAddressUnspentOutputsResponse, error) {
	if s.addrIndex == nil {
		return nil, status.Error(codes.Unavailable, "addrindex required")
	}

	if req.IncludeTokenMetadata && s.slpIndex == nil {
		return nil, status.Error(codes.Unavailable, "slpindex required")
	}

	// Attempt to decode the supplied address.
	addr, err := bchutil.DecodeAddress(req.Address, s.chainParams)
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, "invalid address")
	}

	// use cash address format
	addr, err = toCashAddress(addr, s.chainParams)
	if err != nil {
		return nil, status.Errorf(codes.InvalidArgument, "invalid address: %v", err)
	}

	encodedAddr := addr.EncodeAddress()

	// An output address with the queried hash matches by type alone, so
	// it is encoded once per type.
	var addrHash []byte
	switch addr.(type) {
	case *bchutil.AddressPubKeyHash, *bchutil.AddressScriptHash, *bchutil.AddressScriptHash32:
		addrHash = addr.ScriptAddress()
	}
	typeMatches := make(map[reflect.Type]bool)
	matches := func(a bchutil.Address) bool {
		if addrHash == nil {
			return a.EncodeAddress() == encodedAddr
		}
		if !bytes.Equal(a.ScriptAddress(), addrHash) {
			return false
		}
		t := reflect.TypeOf(a)
		match, ok := typeMatches[t]
		if !ok {
			match = a.EncodeAddress() == encodedAddr
			typeMatches[t] = match
		}
		return match
	}
	tokenMetadataSet := make(map[chainhash.Hash]struct{})

	// Each output is returned once, even when its transaction is checked
	// twice: a block connected after the call starts is read with the
	// history and again with the blocks connected during the call, and a
	// repeated coinbase has two entries.  checkTxOutputs also tells whether
	// it found an output of the transaction in the utxo set, which only a
	// confirmed transaction's outputs are in.
	var bestSnap *blockchain.BestState
	found := make(map[wire.OutPoint]struct{})
	checkTxOutputs := func(tx *bchutil.Tx) ([]*pb.UnspentOutput, bool, error) {
		txHash := *tx.Hash()
		var utxos []*pb.UnspentOutput
		confirmed := false

		// Outputs of a mempool transaction are unconfirmed.
		var poolView *blockchain.UtxoViewpoint
		for i, out := range tx.MsgTx().TxOut {
			class, addrs, _, err := txscript.ExtractPkScriptAddrs(out.PkScript, s.chainParams)
			if err != nil || len(addrs) == 0 {
				continue
			}

			isMatch := false

			switch typedAddr := addrs[0].(type) {
			case *bchutil.AddressPubKeyHash, *bchutil.AddressScriptHash, *bchutil.AddressScriptHash32:
				isMatch = matches(addrs[0])

			case *bchutil.AddressPubKey:
				// A bare multisig output names its keys too, but no
				// one key's address can spend it alone.
				isMatch = class == txscript.PubKeyTy &&
					matches(typedAddr.AddressPubKeyHash())
			}

			// Outputs paying to other addresses are only looked up for
			// their token metadata.
			if !isMatch && (s.slpIndex == nil || !req.IncludeTokenMetadata) {
				continue
			}

			op := wire.NewOutPoint(&txHash, uint32(i))
			// The mempool is checked first, as a spend leaves it only
			// after its block is connected.
			if req.IncludeMempool && s.txMemPool.CheckSpend(*op) != nil {
				continue
			}
			// The transaction is checked after the spend.  A block's
			// transactions leave the mempool one at a time in block
			// order, which is canonical order, so a child can leave
			// before its parent.  For that moment an output the block
			// spends is reported unspent at UnminedHeight.
			var entry *blockchain.UtxoEntry
			if req.IncludeMempool && s.txMemPool.IsTransactionInPool(&txHash) {
				if poolView == nil {
					poolView = blockchain.NewUtxoViewpoint()
					poolView.AddTxOuts(tx, mining.UnminedHeight)
				}
				entry = poolView.LookupEntry(*op)
			}
			if entry == nil {
				entry, err = s.chain.FetchUtxoEntryUncached(*op)
				if err != nil {
					return nil, false, err
				}
				confirmed = confirmed || entry != nil
			}
			if entry == nil || entry.IsSpent() {
				continue
			}
			pkScript := make([]byte, len(out.PkScript))
			copy(pkScript, out.PkScript)

			tokenData := out.TokenData
			var cashToken *pb.CashToken
			if !tokenData.IsEmpty() {
				cashToken = getPbCashTokenDataFromTokenData(tokenData)
			}

			var slpToken *pb.SlpToken
			if s.slpIndex != nil {
				slpToken, err = s.getSlpToken(&txHash, uint32(i), out.PkScript)
				if _, ok := err.(errSlpIndexFailure); ok {
					log.Errorf("Failed to load the slp token of output %v: %v", op, err)
					return nil, false, status.Error(codes.Internal, "failed to load slp index entry")
				}
				if req.IncludeTokenMetadata && slpToken != nil {
					hash, err := chainhash.NewHash(slpToken.TokenId)
					if err != nil {
						return nil, false, status.Errorf(codes.Internal, "failed to parse token id: %s: %v", hex.EncodeToString(slpToken.TokenId), err)
					}
					tokenMetadataSet[*hash] = struct{}{}
				}
			}

			if _, dup := found[*op]; isMatch && !dup {
				found[*op] = struct{}{}
				blockTicks := int64(-1)
				if h := entry.BlockHeight(); h != mining.UnminedHeight {
					if bestSnap == nil || h > bestSnap.Height {
						bestSnap = s.chain.BestSnapshot()
					}
					blockTicks = bestSnap.TickSchedule.HeightToTicks(h)
				}
				utxo := &pb.UnspentOutput{
					Outpoint: &pb.Transaction_Input_Outpoint{
						Hash:  txHash.CloneBytes(),
						Index: uint32(i),
					},
					Value:        entry.Amount(),
					PubkeyScript: pkScript,
					CashToken:    cashToken,
					IsCoinbase:   entry.IsCoinBase(),
					BlockHeight:  entry.BlockHeight(),
					BlockTicks:   blockTicks,
					SlpToken:     slpToken,
				}
				utxos = append(utxos, utxo)
			}
		}
		return utxos, confirmed, nil
	}

	// A block disconnected from the main chain during the call may have
	// spent or created outputs the call read, and the call reads the blocks
	// connected meanwhile only from above the height it started at, so it
	// fails once the count of disconnections has changed, or once the block
	// it started at has left the main chain, as it does when a
	// disconnection under way as the call starts ends.
	//
	// The memory pool transactions are listed before the confirmed history
	// is read, as a block connected meanwhile takes its transactions out of
	// the memory pool and its entries land in front of the pages already
	// read, newest first.  They are checked afterwards, so one confirmed in
	// between is found in the utxo set, whether or not the memory pool is
	// included.
	disconnects := s.chain.DisconnectCount()
	best := s.chain.BestSnapshot()
	bestSnap = best
	startHeight, startHash := best.Height, best.Hash
	reorganized := func() bool {
		return s.chain.DisconnectCount() != disconnects ||
			!s.chain.MainChainHasBlock(&startHash)
	}
	unconfirmedTxs := s.addrIndex.UnconfirmedTxnsForAddress(addr)
	if addressUnspentListHook != nil {
		addressUnspentListHook()
	}

	// The address's history is read once, newest first, and its
	// transactions loaded and checked a page at a time.
	var (
		utxos   []*pb.UnspentOutput
		fetch   = addressUnspentPageSize
		scanErr error
	)
	err = s.addrIndex.TxRegionPagesForAddress(addr, uint32(fetch),
		func(regions []database.BlockRegion) error {
			if atomic.LoadInt32(&s.shutdown) > 0 {
				scanErr = status.Error(codes.Canceled, "canceled by server")
				return scanErr
			}
			// The scan reads the address's whole history, so it stops
			// once the client is gone or its deadline has passed.
			if err := ctx.Err(); err != nil {
				scanErr = status.FromContextError(err).Err()
				return scanErr
			}
			var confirmedTxs []retrievedTx
			err := s.db.View(func(dbTx database.Tx) error {
				var err error
				confirmedTxs, err = s.appendRegionTxs(nil, dbTx,
					regions, 0)
				return err
			})
			if err != nil {
				return err
			}
			for _, ret := range confirmedTxs {
				u, _, err := checkTxOutputs(bchutil.NewTx(&ret.tx))
				if err != nil {
					scanErr = err
					return err
				}
				if len(u) > 0 {
					utxos = append(utxos, u...)
				}
			}
			return nil
		})
	if scanErr != nil {
		return nil, scanErr
	}
	// A disconnection can also fail the read of a page whose blocks leave
	// the main chain meanwhile.
	if errors.Is(err, indexers.ErrAddrHistoryChanged) ||
		err != nil && reorganized() {

		return nil, errChainReorganized
	}
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, "failed to load address index entries")
	}
	if addressUnspentScanHook != nil {
		addressUnspentScanHook()
	}

	// An output checked during the scan may have been spent since by a
	// transaction that appeared during the call: one listed in the memory
	// pool now and not before, or one confirmed meanwhile, in a block
	// connected during the call or, for a listed one, found confirmed when
	// it is checked below.  Those transactions are checked too, and the
	// outputs they spend are left out, those of the memory pool only when
	// it is included.
	var lateSpends []*bchutil.Tx
	listed := make(map[chainhash.Hash]struct{}, len(unconfirmedTxs))
	for _, tx := range unconfirmedTxs {
		listed[*tx.Hash()] = struct{}{}
	}
	for _, tx := range s.addrIndex.UnconfirmedTxnsForAddress(addr) {
		if _, ok := listed[*tx.Hash()]; ok {
			continue
		}
		unconfirmedTxs = append(unconfirmedTxs, tx)
		if req.IncludeMempool {
			lateSpends = append(lateSpends, tx)
		}
	}
	if s.chain.BestSnapshot().Height > startHeight {
		for skip := uint32(0); ; {
			if err := ctx.Err(); err != nil {
				return nil, status.FromContextError(err).Err()
			}
			newTxs, _, _, err := s.fetchTransactionsByAddress(addr,
				startHeight+1, uint32(fetch), skip, false, nil)
			if err != nil && reorganized() {
				return nil, errChainReorganized
			}
			if err != nil {
				return nil, err
			}
			for _, ret := range newTxs {
				tx := bchutil.NewTx(&ret.tx)
				u, _, err := checkTxOutputs(tx)
				if err != nil {
					return nil, err
				}
				utxos = append(utxos, u...)
				lateSpends = append(lateSpends, tx)
			}
			if len(newTxs) < fetch {
				break
			}
			skip += uint32(fetch)
		}
	}
	// A listed transaction whose outputs are in the utxo set was confirmed
	// during the call, maybe after the blocks connected meanwhile were read,
	// so the outputs it spends are left out too.
	for _, tx := range unconfirmedTxs {
		u, confirmed, err := checkTxOutputs(tx)
		if err != nil {
			return nil, err
		}
		if len(u) > 0 {
			utxos = append(utxos, u...)
		}
		if confirmed {
			lateSpends = append(lateSpends, tx)
		}
	}
	// Everything the answer holds has been read.
	if reorganized() {
		return nil, errChainReorganized
	}
	if len(lateSpends) > 0 {
		spent := make(map[wire.OutPoint]struct{})
		for _, tx := range lateSpends {
			for _, in := range tx.MsgTx().TxIn {
				spent[in.PreviousOutPoint] = struct{}{}
			}
		}
		kept := utxos[:0]
		for _, u := range utxos {
			var op wire.OutPoint
			copy(op.Hash[:], u.Outpoint.Hash)
			op.Index = u.Outpoint.Index
			if _, ok := spent[op]; !ok {
				kept = append(kept, u)
			}
		}
		utxos = kept
	}

	var tokenMetadata []*pb.SlpTokenMetadata
	if req.IncludeTokenMetadata && s.slpIndex != nil {
		tokenMetadata = make([]*pb.SlpTokenMetadata, 0)
		for hash := range tokenMetadataSet {
			tm, err := s.tokenMetadataOrNil(hash)
			if err != nil {
				return nil, status.Error(codes.Internal, "failed to load slp token metadata")
			}
			if tm != nil {
				tokenMetadata = append(tokenMetadata, tm)
			}
		}
	}

	resp := &pb.GetAddressUnspentOutputsResponse{
		Outputs:       utxos,
		TokenMetadata: tokenMetadata,
	}
	return resp, nil
}

// checkScanTxOutSetAccess enforces that ScanTxOutSet is enabled and that the
// caller is one the operator allowed.  A call that a proxy relays is refused, as
// its peer address is that of the proxy and not that of the caller, and so is one
// of a browser, over gRPC-Web or with an Origin header, as any page the operator
// has open could make it from loopback.
func (s *GrpcServer) checkScanTxOutSetAccess(ctx context.Context) error {
	var remoteAddr string
	if p, ok := peer.FromContext(ctx); ok && p.Addr != nil {
		remoteAddr = p.Addr.String()
	}
	err := utxoscan.CheckAccess(s.scanTxOutSet, s.scanTxOutSetAllowNets,
		remoteAddr)
	if err != nil {
		return err
	}
	md, _ := metadata.FromIncomingContext(ctx)
	for _, header := range []string{"x-forwarded-for", "forwarded", "origin",
		GrpcWebHeader} {

		if len(md.Get(header)) > 0 {
			return utxoscan.ErrNotAllowed
		}
	}
	return nil
}

// scanTxOutSetError returns the status of a scan that did not start or failed.
// It names a refused scan object by its position only.
func scanTxOutSetError(err error, position int) error {
	switch {
	case errors.Is(err, utxoscan.ErrRange),
		errors.Is(err, utxoscan.ErrDescriptor),
		errors.Is(err, utxoscan.ErrDerive):
		return status.Errorf(codes.InvalidArgument, "scan object %d: %v",
			position, err)
	case errors.Is(err, utxoscan.ErrScanInProgress):
		return status.Error(codes.FailedPrecondition, err.Error())
	case errors.Is(err, utxoscan.ErrShuttingDown),
		errors.Is(err, blockchain.ErrFastSyncUnfinished):
		return status.Error(codes.Unavailable, err.Error())
	}
	return status.Error(codes.Internal,
		"failed to scan the unspent output set")
}

// ScanTxOutSet handles scantxoutset over gRPC: action "start" walks the UTXO
// set for the scan objects' scripts and token categories, "status" reports a
// running scan's progress, and "abort" marks a running scan to stop.  It has
// the same default-off flag and per-IP allowlist as the JSON-RPC method, and
// logs nothing of the request or the outputs found.
func (s *GrpcServer) ScanTxOutSet(ctx context.Context, req *pb.ScanTxOutSetRequest) (*pb.ScanTxOutSetResponse, error) {
	if err := s.checkScanTxOutSetAccess(ctx); err != nil {
		return nil, status.Error(codes.FailedPrecondition, err.Error())
	}

	switch req.Action {
	case "status":
		running, progress := s.scanTxOutSetMgr.Status()
		return &pb.ScanTxOutSetResponse{
			Result: &pb.ScanTxOutSetResponse_Status{
				Status: &pb.ScanTxOutSetStatus{
					Running:  running,
					Progress: progress,
				},
			},
		}, nil
	case "abort":
		return &pb.ScanTxOutSetResponse{
			Result: &pb.ScanTxOutSetResponse_Aborted{
				Aborted: &pb.ScanTxOutSetAbort{
					WasRunning: s.scanTxOutSetMgr.Abort(),
				},
			},
		}, nil
	case "start":
	default:
		return nil, status.Error(codes.InvalidArgument,
			"invalid action, use \"start\", \"abort\" or \"status\"")
	}

	var position int
	addObjects := func(filter *utxoscan.Filter) error {
		for i, scanObject := range req.ScanObjects {
			position = i
			object := utxoscan.ScanObject{Desc: scanObject.GetDesc()}
			if _, ok := scanObject.GetRangeEnd().(*pb.ScanTxOutSetScanObject_Range); ok {
				maxIndex := int(scanObject.GetRange())
				object.Range = &maxIndex
			}
			if err := filter.Add(object); err != nil {
				return err
			}
		}
		return nil
	}
	scanResult, err := s.scanTxOutSetMgr.Start(s.chain, s.chainParams,
		addObjects, ctx.Done())
	if err != nil {
		return nil, scanTxOutSetError(err, position)
	}

	reply := &pb.ScanTxOutSetResult{
		Success:       scanResult.Success,
		SearchedItems: scanResult.SearchedItems,
		BestHeight:    scanResult.Height,
		BestTicks:     scanResult.Ticks,
		BestBlockHash: scanResult.BestBlock[:],
		Unspents:      make([]*pb.ScanTxOutSetUnspent, 0, len(scanResult.Unspents)),
		TotalAmount:   scanResult.TotalAmount(),
	}
	for i := range scanResult.Unspents {
		unspent := &scanResult.Unspents[i]
		result := &pb.ScanTxOutSetUnspent{
			Txid:               unspent.OutPoint.Hash[:],
			Vout:               unspent.OutPoint.Index,
			PubkeyScript:       unspent.PkScript,
			Value:              unspent.Amount,
			BlockHeight:        unspent.Height,
			IsCoinbase:         unspent.Coinbase,
			BlockTicks:         unspent.Ticks,
			BlockHash:          unspent.BlockHash[:],
			Confirmations:      unspent.Confirmations,
			ConfirmationsTicks: unspent.ConfirmationsTicks,
		}
		if !unspent.TokenData.IsEmpty() {
			result.CashToken = getPbCashTokenDataFromTokenData(unspent.TokenData)
		}
		reply.Unspents = append(reply.Unspents, result)
	}
	for category, amount := range scanResult.TokenTotals() {
		reply.TokenTotalAmounts = append(reply.TokenTotalAmounts,
			&pb.ScanTxOutSetTokenTotal{
				CategoryId: category[:],
				Amount:     amount,
			})
	}
	sort.Slice(reply.TokenTotalAmounts, func(i, j int) bool {
		return bytes.Compare(reply.TokenTotalAmounts[i].CategoryId,
			reply.TokenTotalAmounts[j].CategoryId) < 0
	})
	return &pb.ScanTxOutSetResponse{
		Result: &pb.ScanTxOutSetResponse_Start{Start: reply},
	}, nil
}

// GetUnspentOutput takes an unspent output in the utxo set and returns
// the utxo metadata or not found.
func (s *GrpcServer) GetUnspentOutput(ctx context.Context, req *pb.GetUnspentOutputRequest) (*pb.GetUnspentOutputResponse, error) {

	if req.IncludeTokenMetadata && s.slpIndex == nil {
		return nil, status.Error(codes.Unavailable, "slpindex required")
	}

	txnHash, err := chainhash.NewHash(req.Hash)
	if err != nil {
		return nil, status.Errorf(codes.InvalidArgument, "invalid transaction hash %v", err)
	}

	var (
		op             = wire.NewOutPoint(txnHash, req.Index)
		value          int64
		blockHeight    int32
		blockTicks     int64
		scriptPubkey   []byte
		cashToken      *pb.CashToken
		coinbase       bool
		isSlpInMempool = false
		confirmed      = false
	)
	if req.IncludeMempool && s.txMemPool.HaveTransaction(txnHash) {
		tx, err := s.txMemPool.FetchTransaction(txnHash)
		if err != nil {
			return nil, status.Error(codes.NotFound, "utxo not found")
		}
		if req.Index >= uint32(len(tx.MsgTx().TxOut)) {
			return nil, status.Error(codes.InvalidArgument, "prev index greater than len outputs")
		}
		spendingTx := s.txMemPool.CheckSpend(*op)
		if spendingTx != nil {
			return nil, status.Error(codes.NotFound, "utxo spent in mempool")
		}
		value = tx.MsgTx().TxOut[req.Index].Value
		blockHeight = mining.UnminedHeight
		blockTicks = -1
		scriptPubkey = tx.MsgTx().TxOut[req.Index].PkScript
		tokenData := tx.MsgTx().TxOut[req.Index].TokenData
		if !tokenData.IsEmpty() {
			cashToken = getPbCashTokenDataFromTokenData(tokenData)
		}
		coinbase = blockchain.IsCoinBase(tx)

		// check if this txn is possibly an slp transaction
		if len(tx.MsgTx().TxOut) > 0 {
			_, err = v1parser.ParseSLP(tx.MsgTx().TxOut[0].PkScript)
			if err == nil {
				isSlpInMempool = true
			}
		}
	} else {
		if req.IncludeMempool {
			spendingTx := s.txMemPool.CheckSpend(*op)
			if spendingTx != nil {
				return nil, status.Error(codes.NotFound, "utxo spent in mempool")
			}
		}
		entry, err := s.chain.FetchUtxoEntry(*op)
		if err != nil {
			return nil, err
		}
		if entry == nil || entry.IsSpent() {
			return nil, status.Error(codes.NotFound, "utxo not found")
		}

		value = entry.Amount()
		blockHeight = entry.BlockHeight()
		blockTicks = s.chain.BestSnapshot().TickSchedule.HeightToTicks(blockHeight)
		scriptPubkey = entry.PkScript()
		tokenData := entry.TokenData()
		if !tokenData.IsEmpty() {
			cashToken = getPbCashTokenDataFromTokenData(entry.TokenData())
		}
		coinbase = entry.IsCoinBase()
		confirmed = true
	}

	var (
		slpToken *pb.SlpToken
		tm       *pb.SlpTokenMetadata
	)
	// The utxo set does not hold the transaction of a confirmed output, to
	// tell whether its first output reads as SLP, so the token of a
	// confirmed output is always looked up, as GetAddressUnspentOutputs
	// does.
	if s.slpIndex != nil && req.Index > 0 && (isSlpInMempool || confirmed) {
		// An output that holds no tokens, such as the change of a GENESIS
		// or an output of a transaction that is not valid SLP, is returned
		// without a token, as the outputs of a transaction are.
		slpToken, err = s.getSlpToken(txnHash, req.Index, scriptPubkey)
		if _, ok := err.(errSlpIndexFailure); ok {
			log.Errorf("Failed to load the slp token of output %v: %v", op, err)
			return nil, status.Error(codes.Internal, "failed to load slp index entry")
		}
		// The token's metadata is read only when the call asks for it, as
		// GetAddressUnspentOutputs does.
		if err != nil {
			log.Debugf("No slp token for output %v: %v", op, err)
		} else if req.IncludeTokenMetadata {
			tokenID, err := chainhash.NewHash(slpToken.TokenId)
			if err != nil {
				return nil, status.Errorf(codes.Internal, "cannot create hash for token id: %s", hex.EncodeToString(slpToken.TokenId))
			}
			tm, err = s.tokenMetadataOrNil(*tokenID)
			if err != nil {
				return nil, status.Error(codes.Internal, "failed to load slp token metadata")
			}
		}
	}

	ret := &pb.GetUnspentOutputResponse{
		Outpoint: &pb.Transaction_Input_Outpoint{
			Hash:  txnHash[:],
			Index: req.Index,
		},
		Value:         value,
		PubkeyScript:  scriptPubkey,
		CashToken:     cashToken,
		BlockHeight:   blockHeight,
		BlockTicks:    blockTicks,
		IsCoinbase:    coinbase,
		SlpToken:      slpToken,
		TokenMetadata: tm,
	}
	return ret, nil
}

// GetMerkleProof returns a Merkle (SPV) proof for a specific transaction
// in the provided block.
//
// **Requires TxIndex***
func (s *GrpcServer) GetMerkleProof(ctx context.Context, req *pb.GetMerkleProofRequest) (*pb.GetMerkleProofResponse, error) {
	if s.txIndex == nil {
		return nil, status.Error(codes.Unavailable, "txindex required")
	}

	txnHash, err := chainhash.NewHash(req.TransactionHash)
	if err != nil {
		return nil, status.Errorf(codes.InvalidArgument, "invalid transaction hash %v", err)
	}

	// lookup location of the transaction
	blockRegion, err := s.txIndex.TxBlockRegion(txnHash)
	if err != nil || blockRegion == nil {
		return nil, status.Error(codes.NotFound, "unable to find block for given transaction")
	}

	blkHash := blockRegion.Hash

	block, err := s.chain.BlockByHash(blkHash)
	if err != nil {
		return nil, status.Error(codes.NotFound, "unable to find block for given transaction")
	}

	// create merkle proof
	mBlock, _ := merkleblock.NewMerkleBlockWithTxnSet(block, []*chainhash.Hash{txnHash})

	// encode proof to hex
	var buf bytes.Buffer
	if err := mBlock.BchEncode(&buf, wire.ProtocolVersion, wire.LatestEncoding); err != nil {
		return nil, status.Error(codes.Internal, "failed to deserialize merkle block")
	}

	hashes := make([][]byte, 0, len(mBlock.Hashes))
	for _, h := range mBlock.Hashes {
		hashes = append(hashes, h.CloneBytes())
	}
	medianTime, err := s.chain.MedianTimeByHash(block.Hash())
	if err != nil {
		return nil, status.Error(codes.Internal, "error calculating median time for block")
	}
	ticks, confirmations, confirmationsTicks, err := s.chain.BlockTicksAndConfirmationsByHash(block.Hash())
	if err != nil {
		return nil, status.Error(codes.Internal, "error calculating ticks for block")
	}
	resp := &pb.GetMerkleProofResponse{
		Block:  marshalBlockInfo(block, confirmations, confirmationsTicks, ticks, medianTime, s.chainParams),
		Flags:  mBlock.Flags,
		Hashes: hashes,
	}

	nextHeader, err := s.chain.HeaderByHeight(block.Height() + 1)
	if err == nil {
		nextHash := nextHeader.BlockHash()
		resp.Block.NextBlockHash = nextHash.CloneBytes()
	}

	return resp, nil
}

// GetBcmrIdentity returns what the BCMR index knows of an identity, a token's
// or that of any transaction of an authchain the index tracks, with the links
// of its authchain in the mempool, and on request the authchain itself, in
// pages, with a merkle proof of the newest confirmed link.
//
// **Requires BcmrIndex**
func (s *GrpcServer) GetBcmrIdentity(ctx context.Context, req *pb.GetBcmrIdentityRequest) (*pb.GetBcmrIdentityResponse, error) {
	if s.bcmrIndex == nil {
		return nil, status.Error(codes.Unavailable, "bcmrindex required")
	}
	authbase, err := chainhash.NewHash(req.Authbase)
	if err != nil {
		return nil, status.Errorf(codes.InvalidArgument, "invalid authbase: %v", err)
	}
	if (len(req.After) > 0 || req.Limit > 0) && !req.IncludeAuthchain {
		return nil, status.Error(codes.InvalidArgument,
			"after and limit only apply with include_authchain")
	}
	query := &indexers.BcmrQuery{
		Authbase:  *authbase,
		Authchain: req.IncludeAuthchain,
		Limit:     int(min(req.Limit, indexers.BcmrMaxAuthchainEntries)),
	}
	if len(req.After) > 0 {
		query.After, err = chainhash.NewHash(req.After)
		if err != nil {
			return nil, status.Errorf(codes.InvalidArgument, "invalid after: %v", err)
		}
	}

	info, err := s.bcmrIndex.Identity(query, s.txMemPool)
	switch {
	case errors.Is(err, indexers.ErrBcmrIdentityNotFound):
		return nil, status.Error(codes.NotFound, "no identity with that authbase")
	case errors.Is(err, indexers.ErrBcmrNotALink):
		return nil, status.Error(codes.NotFound,
			"after is not a link of the identity's authchain")
	case err != nil:
		log.Errorf("Failed to read the BCMR identity %v: %v", query.Authbase, err)
		return nil, status.Error(codes.Internal, "failed to read the BCMR index")
	}
	return s.marshalBcmrIdentity(info)
}

// marshalBcmrIdentity returns what the BCMR index knows of an identity, for
// GetBcmrIdentity.
func (s *GrpcServer) marshalBcmrIdentity(info *indexers.BcmrIdentityInfo) (*pb.GetBcmrIdentityResponse, error) {
	resp := &pb.GetBcmrIdentityResponse{
		Authbase:   info.Authbase.CloneBytes(),
		Status:     pb.GetBcmrIdentityResponse_ACTIVE,
		Head:       s.marshalBcmrLink(&info.Head),
		FirstIndex: info.FirstIndex,
		More:       info.More,
	}
	if info.Burned {
		resp.Status = pb.GetBcmrIdentityResponse_BURNED
	}
	if info.Publication != nil {
		resp.Publication = s.marshalBcmrLink(info.Publication)
		resp.PublicationCurrent = info.Current
	}
	if info.HasGenesisSupply {
		resp.HasGenesisSupply = true
		resp.GenesisSupply = info.GenesisSupply
	}
	if info.IdentityOutput != nil {
		resp.IdentityOutput = getPbCashTokenDataFromTokenData(*info.IdentityOutput)
	}
	for i := range info.Authchain {
		resp.Authchain = append(resp.Authchain, s.marshalBcmrLink(&info.Authchain[i]))
	}
	if info.Proof != nil {
		block := info.ProofBlock
		medianTime, err := s.chain.MedianTimeByHash(block.Hash())
		if err != nil {
			return nil, status.Error(codes.Internal, "error calculating median time for block")
		}
		ticks, confirmations, confirmationsTicks, err := s.chain.BlockTicksAndConfirmationsByHash(block.Hash())
		if err != nil {
			return nil, status.Error(codes.Internal, "error calculating ticks for block")
		}
		hashes := make([][]byte, 0, len(info.Proof.Hashes))
		for _, h := range info.Proof.Hashes {
			hashes = append(hashes, h.CloneBytes())
		}
		resp.Proof = &pb.GetBcmrIdentityResponse_Proof{
			Index: info.ProofIndex,
			Block: marshalBlockInfo(block, confirmations, confirmationsTicks,
				ticks, medianTime, s.chainParams),
			Hashes:       hashes,
			Flags:        info.Proof.Flags,
			Transactions: info.Proof.Transactions,
		}
		if nextHeader, err := s.chain.HeaderByHeight(block.Height() + 1); err == nil {
			nextHash := nextHeader.BlockHash()
			resp.Proof.Block.NextBlockHash = nextHash.CloneBytes()
		}
	}
	return resp, nil
}

// marshalBcmrLink returns a link of an authchain for GetBcmrIdentity.  The
// hash of a publication stays in the byte order it was pushed in.
func (s *GrpcServer) marshalBcmrLink(link *indexers.BcmrLinkInfo) *pb.GetBcmrIdentityResponse_Link {
	result := &pb.GetBcmrIdentityResponse_Link{
		Hash:        link.Hash.CloneBytes(),
		Height:      link.Height,
		Transaction: link.Tx,
	}
	if link.BlockHash != nil {
		result.BlockHash = link.BlockHash.CloneBytes()
		if s.chain != nil {
			if bt, err := s.chain.BlockTicksByHash(link.BlockHash); err == nil {
				result.Ticks = bt.Ticks
			}
		}
	}
	if pub := link.Publication; pub != nil {
		result.Publication = &pb.GetBcmrIdentityResponse_Publication{
			Output:    pub.Output,
			Malformed: pub.Malformed,
		}
		if !pub.Malformed {
			result.Publication.Hash = append([]byte(nil), pub.Hash[:]...)
			result.Publication.Uris = pub.URIs
		}
	}
	return result
}

// GetSlpTokenMetadata returns metadata associated with a Token ID
func (s *GrpcServer) GetSlpTokenMetadata(ctx context.Context, req *pb.GetSlpTokenMetadataRequest) (*pb.GetSlpTokenMetadataResponse, error) {
	if s.slpIndex == nil {
		return nil, status.Error(codes.Unavailable, "slpindex required")
	}

	tokenMetadata := make([]*pb.SlpTokenMetadata, 0)
	for _, hash := range req.GetTokenIds() {
		tokenID, err := chainhash.NewHash(hash)
		if err != nil {
			return nil, status.Errorf(codes.InvalidArgument, "invalid token ID: %v", err)
		}

		// A failure of the index is logged, and answered without the
		// database's own error, which can name the node's files.
		tm, err := s.marshalTokenMetadata(*tokenID)
		if indexers.IsSlpEntryNotFound(err) || errors.Is(err, errTokenNotGenesis) {
			return nil, status.Errorf(codes.NotFound, "token ID %x has no GENESIS in the slp index", hash)
		}
		if indexers.IsTokenNotIndexed(err) {
			return nil, status.Errorf(codes.NotFound, "token ID %x has no metadata in the slp index", hash)
		}
		if err != nil {
			log.Errorf("Failed to load slp token metadata of token ID %x: %v", hash, err)
			return nil, status.Error(codes.Internal, "failed to load slp token metadata")
		}

		tokenMetadata = append(tokenMetadata, tm)
	}

	resp := &pb.GetSlpTokenMetadataResponse{
		TokenMetadata: tokenMetadata,
	}

	return resp, nil
}

// GetSlpParsedScript returns a parsed object from a provided serialized slp OP_RETURN message
func (s *GrpcServer) GetSlpParsedScript(ctx context.Context, req *pb.GetSlpParsedScriptRequest) (*pb.GetSlpParsedScriptResponse, error) {
	resp := &pb.GetSlpParsedScriptResponse{}
	slpMsg, err := v1parser.ParseSLP(req.GetSlpOpreturnScript())
	if err != nil {
		resp.ParsingError = err.Error()
		return resp, nil
	}
	resp.TokenType = getTokenType(slpMsg.TokenType())

	switch msg := slpMsg.(type) {
	case *v1parser.SlpGenesis:
		if slpMsg.TokenType() == v1parser.TokenTypeNft1Child41 {
			meta := &pb.GetSlpParsedScriptResponse_V1Nft1ChildGenesis{
				V1Nft1ChildGenesis: &pb.SlpV1Nft1ChildGenesisMetadata{
					Name:         msg.Name,
					Ticker:       msg.Ticker,
					DocumentUrl:  msg.DocumentURI,
					DocumentHash: msg.DocumentHash,
					Decimals:     uint32(msg.Decimals),
				},
			}
			resp.SlpMetadata = meta
			resp.SlpAction = pb.SlpAction_SLP_V1_NFT1_UNIQUE_CHILD_GENESIS
		} else {
			meta := &pb.GetSlpParsedScriptResponse_V1Genesis{
				V1Genesis: &pb.SlpV1GenesisMetadata{
					Name:          msg.Name,
					Ticker:        msg.Ticker,
					DocumentUrl:   msg.DocumentURI,
					DocumentHash:  msg.DocumentHash,
					MintAmount:    msg.Qty,
					MintBatonVout: uint32(msg.MintBatonVout),
					Decimals:      uint32(msg.Decimals),
				},
			}
			resp.SlpMetadata = meta
			resp.SlpAction = pb.SlpAction_SLP_V1_GENESIS
		}
	case *v1parser.SlpMint:
		meta := &pb.GetSlpParsedScriptResponse_V1Mint{
			V1Mint: &pb.SlpV1MintMetadata{
				MintAmount:    msg.Qty,
				MintBatonVout: uint32(msg.MintBatonVout),
			},
		}
		resp.TokenId = msg.TokenID()
		resp.SlpMetadata = meta
		resp.SlpAction = pb.SlpAction_SLP_V1_MINT
	case *v1parser.SlpSend:
		if slpMsg.TokenType() == v1parser.TokenTypeNft1Child41 {
			meta := &pb.GetSlpParsedScriptResponse_V1Nft1ChildSend{
				V1Nft1ChildSend: &pb.SlpV1Nft1ChildSendMetadata{},
			}
			resp.SlpMetadata = meta
			resp.TokenId = msg.TokenID()
			resp.SlpAction = pb.SlpAction_SLP_V1_NFT1_UNIQUE_CHILD_SEND
		} else {
			meta := &pb.GetSlpParsedScriptResponse_V1Send{
				V1Send: &pb.SlpV1SendMetadata{
					Amounts: msg.Amounts,
				},
			}
			resp.SlpMetadata = meta
			resp.TokenId = msg.TokenID()
			resp.SlpAction = pb.SlpAction_SLP_V1_SEND
		}
	}

	return resp, nil
}

// GetSlpTrustedValidation returns slp validity information about a specific token output
func (s *GrpcServer) GetSlpTrustedValidation(ctx context.Context, req *pb.GetSlpTrustedValidationRequest) (*pb.GetSlpTrustedValidationResponse, error) {
	if s.slpIndex == nil {
		return nil, status.Error(codes.Unavailable, "slpindex required")
	}

	resp := &pb.GetSlpTrustedValidationResponse{}
	results := make([]*pb.GetSlpTrustedValidationResponse_ValidityResult, len(req.Queries))

	// The graph search counts of the request, by the transaction searched
	// from and the valid hashes as the query lists them, so that queries for
	// outputs of one transaction with the same valid hashes count its search
	// once.
	counts := make(map[string]uint32)
	for i, query := range req.Queries {
		result := &pb.GetSlpTrustedValidationResponse_ValidityResult{}
		result.PrevOutHash = query.PrevOutHash
		result.PrevOutVout = query.PrevOutVout

		txid, err := chainhash.NewHash(query.PrevOutHash)
		if err != nil {
			return nil, status.Errorf(codes.InvalidArgument, "invalid trusted validation hash: %v", err)
		}

		entry, err := s.getSlpIndexEntry(txid)
		if err != nil {
			return nil, slpEntryStatus(txid, err)
		}

		if query.PrevOutVout == 0 || query.PrevOutVout > 19 {
			return nil, status.Errorf(codes.Aborted, "slp output index cannot be 0 or > 19 txo: %v:%s", txid, fmt.Sprint(query.GetPrevOutVout()))
		}

		slpMsg, err := v1parser.ParseSLP(entry.SlpOpReturn)
		if err != nil {
			return nil, status.Errorf(codes.Internal, "could not parse existing entry slp metadata scriptPubKey %s", hex.EncodeToString(entry.SlpOpReturn))
		}

		// set the proper slp version type
		switch slpMsg.TokenType() {
		case v1parser.TokenTypeFungible01:
			switch slpMsg.(type) {
			case *v1parser.SlpGenesis:
				result.SlpAction = pb.SlpAction_SLP_V1_GENESIS
			case *v1parser.SlpMint:
				result.SlpAction = pb.SlpAction_SLP_V1_MINT
			case *v1parser.SlpSend:
				result.SlpAction = pb.SlpAction_SLP_V1_SEND
			}
		case v1parser.TokenTypeNft1Child41:
			switch slpMsg.(type) {
			case *v1parser.SlpGenesis:
				result.SlpAction = pb.SlpAction_SLP_V1_NFT1_UNIQUE_CHILD_GENESIS
			case *v1parser.SlpSend:
				result.SlpAction = pb.SlpAction_SLP_V1_NFT1_UNIQUE_CHILD_SEND
			}
		case v1parser.TokenTypeNft1Group81:
			switch slpMsg.(type) {
			case *v1parser.SlpGenesis:
				result.SlpAction = pb.SlpAction_SLP_V1_NFT1_GROUP_GENESIS
			case *v1parser.SlpMint:
				result.SlpAction = pb.SlpAction_SLP_V1_NFT1_GROUP_MINT
			case *v1parser.SlpSend:
				result.SlpAction = pb.SlpAction_SLP_V1_NFT1_GROUP_SEND
			}
		default:
			return nil, status.Error(codes.Aborted, "trusted validation cannot return result for unknown slp version type")
		}

		switch msg := slpMsg.(type) {
		case *v1parser.SlpSend:
			if len(msg.Amounts) < int(query.PrevOutVout) {
				return nil, status.Error(codes.Aborted, "vout is not a valid slp output")
			}
			result.TokenId = msg.TokenID()
			result.ValidityResultType = &pb.GetSlpTrustedValidationResponse_ValidityResult_V1TokenAmount{
				V1TokenAmount: msg.Amounts[query.PrevOutVout-1],
			}
		case *v1parser.SlpMint:
			result.TokenId = msg.TokenID()
			if query.PrevOutVout == 1 {
				result.ValidityResultType = &pb.GetSlpTrustedValidationResponse_ValidityResult_V1TokenAmount{
					V1TokenAmount: msg.Qty,
				}
			} else if int(query.PrevOutVout) == msg.MintBatonVout {
				result.ValidityResultType = &pb.GetSlpTrustedValidationResponse_ValidityResult_V1MintBaton{
					V1MintBaton: true,
				}
			} else {
				return nil, status.Error(codes.Aborted, "vout is not a valid slp output")
			}
		case *v1parser.SlpGenesis:
			hash := query.PrevOutHash
			for i := len(hash) - 1; len(result.TokenId) < len(hash); i-- {
				result.TokenId = append(result.TokenId, hash[i])
			}
			if query.PrevOutVout == 1 {
				result.ValidityResultType = &pb.GetSlpTrustedValidationResponse_ValidityResult_V1TokenAmount{
					V1TokenAmount: msg.Qty,
				}
			} else if int(query.PrevOutVout) == msg.MintBatonVout {
				result.ValidityResultType = &pb.GetSlpTrustedValidationResponse_ValidityResult_V1MintBaton{
					V1MintBaton: true,
				}
			} else {
				return nil, status.Error(codes.Aborted, "vout is not a valid slp output")
			}
		}

		result.SlpTxnOpreturn = entry.SlpOpReturn

		// include graph search count if client includes any value for excludes
		if req.IncludeGraphsearchCount {
			hash, err := chainhash.NewHash(query.PrevOutHash)
			if err != nil {
				return nil, status.Errorf(codes.Aborted, "slp graph search error: %v", err)
			}

			validityCache := make(map[chainhash.Hash]struct{})
			if query.GraphsearchValidHashes != nil {
				for _, validTxid := range query.GraphsearchValidHashes {
					hash, err := chainhash.NewHash(validTxid)
					if err != nil {
						return nil, status.Errorf(codes.InvalidArgument, "invalid graph search valid hash: %v", err)
					}
					validityCache[*hash] = struct{}{}
				}
			}

			gsDb, err := s.slpIndex.GetGraphSearchDb()
			if err != nil {
				return nil, status.Error(codes.Unavailable, err.Error())
			}
			key := string(hash[:]) + string(bytes.Join(query.GraphsearchValidHashes, nil))
			count, ok := counts[key]
			if !ok {
				n, err := gsDb.Count(ctx, hash, &entry.TokenIDHash, &validityCache)
				if err != nil {
					return nil, graphSearchStatus(ctx, err)
				}
				count = uint32(n)
				counts[key] = count
			}
			log.Debugf("SLP graph search count is %s transactions for txid %v", fmt.Sprint(count), hash)
			result.GraphsearchTxnCount = count
		}

		results[i] = result
	}
	resp.Results = results
	return resp, nil
}

// GetSlpGraphSearch returns all transactions required for a client to validate locally
func (s *GrpcServer) GetSlpGraphSearch(ctx context.Context, req *pb.GetSlpGraphSearchRequest) (*pb.GetSlpGraphSearchResponse, error) {

	if s.slpIndex == nil || !s.slpIndex.GraphSearchEnabled() {
		return nil, status.Error(codes.Unavailable, "slpgraphsearch must be enabled")
	}

	if s.txIndex == nil {
		return nil, status.Error(codes.Unavailable, "slpindex and txindex must be enabled")
	}

	if _, err := s.slpIndex.GetGraphSearchDb(); err != nil {
		return nil, status.Error(codes.Unavailable, err.Error())
	}

	// check slp validity, get graph tokenId
	hash, err := chainhash.NewHash(req.GetHash())
	if err != nil {
		return nil, status.Errorf(codes.InvalidArgument, "invalid graph search hash: %v", err)
	}
	log.Debugf("received graph search for txid: %v", hash)

	entry, err := s.getSlpIndexEntry(hash)
	if err != nil {
		return nil, slpEntryStatus(hash, err)
	}

	// get map for token and do graph search
	gsDb, err := s.slpIndex.GetGraphSearchDb()
	if err != nil {
		return nil, status.Error(codes.Unavailable, err.Error())
	}

	// setup the validity cache
	validityCache := make(map[chainhash.Hash]struct{})
	for _, txHash := range req.GetValidHashes() {
		hash, err := chainhash.NewHash(txHash)
		if err != nil {
			return nil, status.Errorf(codes.InvalidArgument, "invalid graph search valid hash: %v", err)
		}
		validityCache[*hash] = struct{}{}
	}

	// perform the graph search, which stops once the client is gone or its
	// deadline has passed
	txData, err := gsDb.Find(ctx, hash, &entry.TokenIDHash, &validityCache)
	if err != nil {
		return nil, graphSearchStatus(ctx, err)
	}

	res := &pb.GetSlpGraphSearchResponse{}
	res.Txdata = txData
	log.Debugf("SLP graph search returned %s transactions for txid %v", fmt.Sprint(len(txData)), hash)

	return res, nil
}

// graphSearchStatus returns the status a graph search of the call whose
// context is ctx answers err with: that of the context once it has ended,
// NotFound for a transaction of the search that the node does not have and
// InvalidArgument for a valid hash the client gave that is not in the token's
// graph, which the client asked for, and Internal for the node's own failures.
func graphSearchStatus(ctx context.Context, err error) error {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return status.FromContextError(ctxErr).Err()
	}
	var notFound errGraphSearchTxnNotFound
	if errors.As(err, &notFound) {
		return status.Error(codes.NotFound, notFound.Error())
	}
	var notInGraph slpgraphsearch.TxnNotInGraphError
	if errors.As(err, &notInGraph) {
		return status.Error(codes.NotFound, notInGraph.Error())
	}
	var validHash slpgraphsearch.ValidHashNotInGraphError
	if errors.As(err, &validHash) {
		return status.Error(codes.InvalidArgument, validHash.Error())
	}
	return status.Errorf(codes.Internal, "%v", err)
}

func isMaybeSlpTransaction(txn *wire.MsgTx) bool {
	if len(txn.TxOut) > 0 {
		bchTagIDHex, _ := hex.DecodeString("534c5000")
		return bytes.Contains(txn.TxOut[0].PkScript, bchTagIDHex)
	}
	return false
}

// CheckSlpTransaction checks a supposed slp transaction for slp validity. The method returns the marshalled
// response including a slp validity boolean and a reason for invalid validity.
//
// Using the slp specification as a basis for validity judgement can lead to confusion for new users and
// result in accidental token burns.  use_spec_validity_judgement will cause the response's is_valid property
// to be returned according to the slp specification.  Therefore, use_spec_validity_judgement is false by
// default in order to avoid accidental token burns.  When use_spec_validity_judgement is false we return
// invalid in any case which would result in a burned token, unless the burn is explicitly included as an
// item in required_slp_burns property.
//
// When use_spec_validity_judgement is true, there are three cases where the is_valid response property
// will be returned as valid, instead of invalid, as per the slp specification.
//  1. inputs > outputs
//  2. missing transaction outputs
//  3. burned inputs from other tokens
//
// required_slp_burns is not used when use_spec_validity_judgement is set to true.
func (s *GrpcServer) CheckSlpTransaction(ctx context.Context, req *pb.CheckSlpTransactionRequest) (*pb.CheckSlpTransactionResponse, error) {

	if s.slpIndex == nil {
		return nil, status.Error(codes.Unavailable, "slpindex required")
	}

	msgTx := &wire.MsgTx{}
	if err := msgTx.BchDecode(bytes.NewReader(req.Transaction), wire.ProtocolVersion, wire.BaseEncoding); err != nil {
		return nil, status.Error(codes.InvalidArgument, "unable to deserialize transaction")
	}

	if len(msgTx.TxIn) == 0 || len(msgTx.TxOut) == 0 {
		return nil, status.Error(codes.InvalidArgument, "transaction is missing inputs or outputs")
	}

	return s.checkTransactionSlpValidity(msgTx, req.RequiredSlpBurns, true, !req.UseSpecValidityJudgement)
}

func (s *GrpcServer) checkTransactionSlpValidity(msgTx *wire.MsgTx, requiredBurns []*pb.SlpRequiredBurn, disableErrorResponse bool, useSafeValidityJudgement bool) (*pb.CheckSlpTransactionResponse, error) {

	// slpValid() and slpInvalid() are helpers to keep the return statements clean
	slpValid := func() *pb.CheckSlpTransactionResponse {
		best := s.chain.BestSnapshot()
		return &pb.CheckSlpTransactionResponse{
			IsValid:    true,
			BestHeight: best.Height,
			BestTicks:  best.Ticks,
		}
	}
	slpInvalid := func(reason string) *pb.CheckSlpTransactionResponse {
		best := s.chain.BestSnapshot()
		return &pb.CheckSlpTransactionResponse{
			IsValid:       false,
			InvalidReason: reason,
			BestHeight:    best.Height,
			BestTicks:     best.Ticks,
		}
	}

	if len(msgTx.TxOut) < 1 {
		return nil, status.Error(codes.InvalidArgument, "transaction has no outputs")
	}

	// check if the transaction is slp valid
	slpMd, err := v1parser.ParseSLP(msgTx.TxOut[0].PkScript)
	if err != nil {
		// check if transaction output index 0 contained slp magic bytes
		if isMaybeSlpTransaction(msgTx) {
			invalidReason := fmt.Sprintf("error parsing scriptPubKey as slp metadata, %v", err)
			if disableErrorResponse {
				return slpInvalid(invalidReason), nil
			}
			return nil, status.Error(codes.Aborted, invalidReason)
		}

		// check for slp burns
		for i, txIn := range msgTx.TxIn {
			idx := txIn.PreviousOutPoint.Index

			// we can always skip previous output index 0 since it cannot contain an slp token
			if idx == 0 {
				continue
			}

			// check to see if the input is a burn
			slpEntry, err := s.getSlpIndexEntryAndCheckBurnOtherToken(txIn.PreviousOutPoint, requiredBurns, nil, i)
			if slpEntry == nil {
				if err != nil {
					return nil, err
				}
				continue
			}
			if err != nil {
				invalidReason := "non-slp transaction, includes valid slp inputs"
				if disableErrorResponse {
					return slpInvalid(invalidReason), nil
				}
				return nil, status.Error(codes.Aborted, err.Error())
			}
		}

		// otherwise, we can assume this is a non-slp transaction attempt, return invalid without an error
		return slpInvalid("non-slp transaction"), nil
	}

	// check slp transactions for burn prevention
	switch md := slpMd.(type) {
	case *v1parser.SlpSend:
		inputVal := big.NewInt(0)

		// loop through inputs, accumulate input amount for tokenID, abort on slp input with wrong ID
		for i, txIn := range msgTx.TxIn {
			slpEntry, err := s.getSlpIndexEntryAndCheckBurnOtherToken(txIn.PreviousOutPoint, requiredBurns, md, i)
			if slpEntry == nil {
				if err != nil {
					return nil, err
				}
				continue
			}
			if err != nil && useSafeValidityJudgement {
				invalidReason := "transaction includes slp token burn with an input from the wrong token"
				if disableErrorResponse {
					return slpInvalid(invalidReason), nil
				}
				return nil, status.Errorf(codes.Aborted, "%s, use SlpRequiredBurn to allow burns: %v", invalidReason, err)
			}

			inputSlpMsg, err := v1parser.ParseSLP(slpEntry.SlpOpReturn)
			if err != nil {
				return nil, status.Errorf(codes.Internal, "could not parse previously stored slp entry %v having slp message %s", txIn.PreviousOutPoint.Hash, hex.EncodeToString(slpEntry.SlpOpReturn))
			}
			idx := txIn.PreviousOutPoint.Index
			amt, _ := inputSlpMsg.GetVoutValue(int(idx))
			if amt != nil {
				inputVal.Add(inputVal, amt)
			}
		}

		// check inputs != outputs (use check for explicit burn requests i.e., 'req.AllowedSlpBurns')
		outputVal, err := slpMd.TotalSlpMsgOutputValue()
		if err != nil {
			return nil, status.Errorf(codes.Internal, "an error occurred when getting total slp amount in txn: %v, with error: %v", msgTx.TxHash(), err)
		}
		if inputVal.Cmp(outputVal) < 0 {
			invalidReason := "outputs greater than inputs"
			if disableErrorResponse {
				return slpInvalid(invalidReason), nil
			}
			return nil, status.Errorf(codes.Aborted, "invalid slp: %s", invalidReason)
		} else if inputVal.Cmp(outputVal) > 0 && useSafeValidityJudgement {

			// handle the simple case where user has provided no burn instructions
			if len(requiredBurns) == 0 {
				if disableErrorResponse {
					return slpInvalid("inputs are greater than outputs"), nil
				}
				return nil, status.Errorf(codes.Aborted, "inputs greater than outputs")

			}

			// check user specified burn amounts
			burnAmt := big.NewInt(0)
			for _, burn := range requiredBurns {
				burnAmt.Add(burnAmt, new(big.Int).SetUint64(burn.GetAmount()))
			}
			inputAmtUsed := inputVal.Sub(inputVal, burnAmt)
			if inputAmtUsed.Cmp(outputVal) < 0 {
				invalidReason := fmt.Sprintf("specified burn amount %s is too high", burnAmt.String())
				if disableErrorResponse {
					return slpInvalid(invalidReason), nil
				}
				return nil, status.Errorf(codes.Aborted, "%s, use SlpRequiredBurn to allow burns", invalidReason)
			} else if inputAmtUsed.Cmp(outputVal) > 0 {
				invalidReason := fmt.Sprintf("specified burn amount %s is too low", burnAmt.String())
				if disableErrorResponse {
					return slpInvalid(invalidReason), nil
				}
				return nil, status.Errorf(codes.Aborted, "%s, use SlpRequiredBurn to allow burns", invalidReason)
			}
		}

		// prevent missing token outputs
		if useSafeValidityJudgement && len(md.Amounts) > len(msgTx.TxOut)-1 {
			invalidReason := "transaction is missing outputs"
			if disableErrorResponse {
				return slpInvalid(invalidReason), nil
			}
			return nil, status.Errorf(codes.Aborted, "transaction includes slp token burn, %s", invalidReason)
		}

		// if we made it to this point then it is valid
		return slpValid(), nil

	case *v1parser.SlpMint:
		hasBaton := false

		// loop through inputs, check for input burns, look for mint baton is included,
		for i, txIn := range msgTx.TxIn {
			slpEntry, err := s.getSlpIndexEntryAndCheckBurnOtherToken(txIn.PreviousOutPoint, requiredBurns, slpMd, i)
			if slpEntry == nil {
				if err != nil {
					return nil, err
				}
				continue
			}
			if err != nil && useSafeValidityJudgement {
				invalidReason := "transaction includes slp token burn with an input from the wrong token"
				if disableErrorResponse {
					return slpInvalid(invalidReason), nil
				}
				return nil, status.Errorf(codes.Aborted, "%s, use SlpRequiredBurn to allow burns: %v", invalidReason, err)
			}

			inpSlpMd, err := v1parser.ParseSLP(slpEntry.SlpOpReturn)
			if err != nil {
				return nil, status.Errorf(codes.Internal, "could not parse previously stored slp entry %v having slp message %s", txIn.PreviousOutPoint.Hash, hex.EncodeToString(slpEntry.SlpOpReturn))
			}

			switch md := inpSlpMd.(type) {
			case *v1parser.SlpGenesis:
				if md.MintBatonVout == int(txIn.PreviousOutPoint.Index) {
					hasBaton = true
				}
			case *v1parser.SlpMint:
				if md.MintBatonVout == int(txIn.PreviousOutPoint.Index) {
					hasBaton = true
				}
			}
		}

		if !hasBaton {
			invalidReason := "missing valid baton"
			if disableErrorResponse {
				return slpInvalid(invalidReason), nil
			}
			return nil, status.Error(codes.Aborted, invalidReason)
		}

		// check for missing bch outputs
		if useSafeValidityJudgement {

			// prevent missing token output
			if len(msgTx.TxOut) < 2 {
				invalidReason := "transaction is missing outputs"
				if disableErrorResponse {
					return slpInvalid(invalidReason), nil
				}
				return nil, status.Errorf(codes.Aborted, "transaction includes slp token burn, %s", invalidReason)
			}

			// prevent missing mint baton output
			batonVout := md.MintBatonVout
			if batonVout > 1 && batonVout > len(msgTx.TxOut)-1 {
				invalidReason := "transaction is missing mint baton output"
				if disableErrorResponse {
					return slpInvalid(invalidReason), nil
				}
				return nil, status.Errorf(codes.Aborted, "transaction includes slp token burn: %s", invalidReason)
			}
		}

		// if we made it to this point then it is valid
		return slpValid(), nil

	case *v1parser.SlpGenesis:
		// loop through inputs, check for input burns
		for i, txIn := range msgTx.TxIn {
			slpEntry, err := s.getSlpIndexEntryAndCheckBurnOtherToken(txIn.PreviousOutPoint, requiredBurns, slpMd, i)
			if slpEntry == nil {
				if err != nil {
					return nil, err
				}
				continue
			}
			if err != nil && useSafeValidityJudgement {
				invalidReason := "transaction includes slp token burn with an input from the wrong token"
				if disableErrorResponse {
					return slpInvalid(invalidReason), nil
				}
				return nil, status.Errorf(codes.Aborted, "%s, use SlpRequiredBurn to allow burns: %v", invalidReason, err)
			}

			// check for invalid nft genesis
			if i == 0 && slpMd.TokenType() == v1parser.TokenTypeNft1Child41 {
				if slpEntry.SlpVersionType != v1parser.TokenTypeNft1Group81 {
					invalidReason := "missing nft group input"
					if disableErrorResponse {
						return slpInvalid(invalidReason), nil

					}
					return nil, status.Error(codes.Aborted, invalidReason)

				}

				inpSlpMd, err := v1parser.ParseSLP(slpEntry.SlpOpReturn)
				if err != nil {
					return nil, status.Errorf(codes.Aborted, "could not parse group input in %v", msgTx.TxHash())
				}
				val, _ := inpSlpMd.GetVoutValue(int(txIn.PreviousOutPoint.Index))
				if val.Cmp(new(big.Int).SetUint64(1)) < 0 {
					invalidReason := "insufficient nft group tokens burned"
					if disableErrorResponse {
						return slpInvalid(invalidReason), nil
					}
					return nil, status.Error(codes.Aborted, invalidReason)
				}
			}
		}

		// check for missing bch outputs
		if useSafeValidityJudgement {

			// prevent missing token output
			if len(msgTx.TxOut) < 2 {
				invalidReason := "transaction is missing outputs"
				if disableErrorResponse {
					return slpInvalid(invalidReason), nil
				}
				return nil, status.Errorf(codes.Aborted, "transaction includes slp token burn, %s", invalidReason)
			}

			// prevent missing mint baton output
			batonVout := md.MintBatonVout
			if batonVout > 1 && batonVout > len(msgTx.TxOut)-1 {
				invalidReason := "transaction is missing mint baton output"
				if disableErrorResponse {
					return slpInvalid(invalidReason), nil
				}
				return nil, status.Errorf(codes.Aborted, "transaction includes slp token burn: %s", invalidReason)
			}
		}

		// if we made it to this point then it is valid
		return slpValid(), nil
	}

	return nil, status.Errorf(codes.Internal, "an unknown error occurred checking transaction %v", msgTx.TxHash())
}

// getSlpIndexEntryAndCheckBurnOtherToken checks for burns FROM OTHER TOKEN TYPES.
//
// This method does not check burn prevention for input qty > output qty, or missing vout,
// in valid slp send/mint.  Checking for burns of the same token id and versionType needs
// to be checked elsewhere.
//
// NOTE: nft1 child genesis is allowed without error as long as the burned outpoint is a
//
//	nft1 Group type and the quantity is 1.
//
// An outpoint of a transaction the slp index does not hold is not an slp
// outpoint.  An entry the index cannot read, or read but not parse, fails the
// check with an Internal error, as taking its outpoint for one that is not slp
// could find a transaction that burns tokens valid.
func (s *GrpcServer) getSlpIndexEntryAndCheckBurnOtherToken(outpoint wire.OutPoint, requiredBurns []*pb.SlpRequiredBurn, txnSlpMsg v1parser.ParseResult, inputIdx int) (*indexers.SlpTxEntry, error) {

	slpEntry, err := s.getSlpIndexEntry(&outpoint.Hash)
	if indexers.IsSlpEntryNotFound(err) {
		return nil, nil
	}
	if err != nil {
		log.Errorf("Failed to load the slp entry of the output %v an input spends: %v", outpoint, err)
		return nil, status.Error(codes.Internal, "failed to load slp index entry")
	}

	inputSlpMsg, err := v1parser.ParseSLP(slpEntry.SlpOpReturn)
	if err != nil {
		log.Errorf("Failed to parse the slp entry of the output %v an input spends: %v", outpoint, err)
		return nil, status.Error(codes.Internal, "could not parse slpMsg from and existing db entry, this should never happen")
	}

	// exit early if the outpoint is not an slp outpoint, or is a zero output slp
	amt, isBaton := inputSlpMsg.GetVoutValue(int(outpoint.Index))
	if !isBaton {
		if amt == nil {
			return nil, nil
		} else if amt.Cmp(new(big.Int).SetUint64(0)) == 0 {
			return nil, nil
		}
	}

	// exit without error if this outpoint is of the same token id/versionType
	if txnSlpMsg != nil {
		if slpEntry.SlpVersionType == txnSlpMsg.TokenType() {
			switch txnMsgData := txnSlpMsg.(type) {
			case *v1parser.SlpMint:
				switch inputMsgData := inputSlpMsg.(type) {
				case *v1parser.SlpGenesis:
					// check the input is for the same token ID and is the actual baton
					if bytes.Equal(txnMsgData.TokenID(), slpEntry.TokenIDHash[:]) &&
						inputMsgData.MintBatonVout == int(outpoint.Index) {

						// then check the mint baton is being spent as a valid mint baton
						// NOTE: We can't check vout exists here..
						if txnMsgData.MintBatonVout > 1 {
							return slpEntry, nil
						}
					}
				case *v1parser.SlpMint:
					// check the input is for the same token ID and is the actual baton
					if bytes.Equal(txnMsgData.TokenID(), slpEntry.TokenIDHash[:]) &&
						inputMsgData.MintBatonVout == int(outpoint.Index) {

						// then check the mint baton is being spent as a valid mint baton
						// NOTE: We can't check vout exists here..
						if txnMsgData.MintBatonVout > 1 {
							return slpEntry, nil
						}
					}
				}
			case *v1parser.SlpSend:
				switch inputMsgData := inputSlpMsg.(type) {
				case *v1parser.SlpGenesis:
					// check token id is the same, but make sure this isn't a minting baton
					if bytes.Equal(txnMsgData.TokenID(), slpEntry.TokenIDHash[:]) && inputMsgData.MintBatonVout != int(outpoint.Index) {
						return slpEntry, nil
					}
				case *v1parser.SlpMint:
					// check token id is the same, but make sure this isn't a minting baton
					if bytes.Equal(txnMsgData.TokenID(), slpEntry.TokenIDHash[:]) && inputMsgData.MintBatonVout != int(outpoint.Index) {
						return slpEntry, nil
					}
				case *v1parser.SlpSend:
					if bytes.Equal(txnMsgData.TokenID(), slpEntry.TokenIDHash[:]) {
						return slpEntry, nil
					}
				}
			}
		}
	}

	// exit without error if this outpoint is being spent for a nft child genesis burning 1 nft group token
	if txnSlpMsg != nil && inputIdx == 0 {
		if md, ok := txnSlpMsg.(*v1parser.SlpGenesis); ok {
			if md.TokenType() == v1parser.TokenTypeNft1Child41 && slpEntry.SlpVersionType == v1parser.TokenTypeNft1Group81 {
				val, _ := inputSlpMsg.GetVoutValue(int(outpoint.Index))
				if val != nil && val.Cmp(new(big.Int).SetUint64(1)) == 0 {
					log.Debugf("allowed nft group token burn in %s", hex.EncodeToString(txnSlpMsg.TokenID()))
					return slpEntry, nil
				}
			}
		}
	}

	canBurn := false
	for _, burn := range requiredBurns {

		// this will happen when client requires a burn associated with
		// burn of same token ID/version type where there isn't a specific outpoint being burned
		if burn.Outpoint == nil {
			continue
		}

		if bytes.Equal(burn.Outpoint.Hash, outpoint.Hash[:]) && burn.Outpoint.Index == outpoint.Index {
			// check token ID of the burn request matches the entry
			if !bytes.Equal(slpEntry.TokenIDHash[:], burn.GetTokenId()) {
				return slpEntry, status.Error(codes.InvalidArgument, "the requested burn token ID does not match the actual token ID")
			}

			// check token version type of the burn request matches the entry
			if int(slpEntry.SlpVersionType) != int(burn.GetTokenType()) {
				return slpEntry, status.Error(codes.InvalidArgument, "the requested burn token version type does not match the actual token version type")
			}

			// check burn intent (amount or mint)
			if _, isAmountBurn := burn.BurnIntention.(*pb.SlpRequiredBurn_Amount); isAmountBurn {
				amt, _ := inputSlpMsg.GetVoutValue(int(outpoint.Index))
				if amt != nil && amt.Cmp(new(big.Int).SetUint64(burn.GetAmount())) != 0 {
					return slpEntry, status.Error(codes.InvalidArgument, "the requested burn amount does not match the amount to be burned")
				}

				canBurn = true
				break
			} else if _, isMintBurn := burn.BurnIntention.(*pb.SlpRequiredBurn_MintBatonVout); isMintBurn {
				switch t := inputSlpMsg.(type) {
				case *v1parser.SlpGenesis:
					if t.MintBatonVout != int(burn.GetMintBatonVout()) {
						return slpEntry, status.Error(codes.InvalidArgument, "the requested burn minting baton vout is incorrect")
					}
				case *v1parser.SlpMint:
					if t.MintBatonVout != int(burn.GetMintBatonVout()) {
						return slpEntry, status.Error(codes.InvalidArgument, "the requested burn minting baton vout is incorrect")
					}
				default:
					return slpEntry, status.Error(codes.InvalidArgument, "the requested burn outpoint is not a minting baton")
				}

				canBurn = true
				break
			}
		}
	}

	if !canBurn {
		return slpEntry, errors.New("token burn from wrong token id")
	}

	return slpEntry, nil
}

// SubmitTransaction submits a transaction to all connected peers.
//
// If slp index is enabled it will not allow slp burns unless the burned token is
// included in req.RequiredSlpBurns, or if req.SkipSlpValidityCheck is set to true
func (s *GrpcServer) SubmitTransaction(ctx context.Context, req *pb.SubmitTransactionRequest) (*pb.SubmitTransactionResponse, error) {

	msgTx := &wire.MsgTx{}
	if err := msgTx.BchDecode(bytes.NewReader(req.Transaction), wire.ProtocolVersion, wire.BaseEncoding); err != nil {
		return nil, status.Error(codes.InvalidArgument, "unable to deserialize transaction")
	}

	if s.slpIndex != nil && !req.GetSkipSlpValidityCheck() {
		_, err := s.checkTransactionSlpValidity(msgTx, req.RequiredSlpBurns, false, true)
		if err != nil {
			return nil, err
		}
	}

	// Use 0 for the tag to represent local node.
	tx := bchutil.NewTx(msgTx)
	acceptedTxs, err := s.txMemPool.ProcessTransaction(tx, false, 0)
	if err != nil {
		// When the error is a rule error, it means the transaction was
		// simply rejected as opposed to something actually going wrong,
		// so log it as such.  Otherwise, something really did go wrong,
		// so log it as an actual error.  In both cases, a JSON-RPC
		// error is returned to the client with the deserialization
		// error code (to match bitcoind behavior).
		if _, ok := err.(mempool.RuleError); ok {
			log.Debugf("Rejected transaction %v: %v", tx.Hash(),
				err)
		} else {
			log.Errorf("Failed to process transaction %v: %v",
				tx.Hash(), err)
		}
		return nil, status.Errorf(codes.InvalidArgument, "tx rejected: %v", err)
	}

	// When the transaction was accepted it should be the first item in the
	// returned array of accepted transactions.  The only way this will not
	// be true is if the API for ProcessTransaction changes and this code is
	// not properly updated, but ensure the condition holds as a safeguard.
	//
	// Also, since an error is being returned to the caller, ensure the
	// transaction is removed from the memory pool.
	if len(acceptedTxs) == 0 || !acceptedTxs[0].Tx.Hash().IsEqual(tx.Hash()) {
		s.txMemPool.RemoveTransaction(tx, true)

		return nil, status.Errorf(codes.Internal, "transaction %v is not in accepted list", tx.Hash())
	}

	// Generate and relay inventory vectors for all newly accepted
	// transactions into the memory pool due to the original being
	// accepted.
	s.netMgr.AnnounceNewTransactions(acceptedTxs)

	// Keep track of all the sendrawtransaction request txns so that they
	// can be rebroadcast if they don't make their way into a block.
	txD := acceptedTxs[0]
	iv := wire.NewInvVect(wire.InvTypeTx, txD.Tx.Hash())
	s.netMgr.AddRebroadcastInventory(iv, txD)

	resp := &pb.SubmitTransactionResponse{
		Hash: tx.Hash().CloneBytes(),
	}
	return resp, nil
}

// SubscribeTransactions creates subscription to all relevant transactions based on
// the subscription filter.
//
// This RPC does not use bidirectional streams and therefore can be used
// with grpc-web. You will need to close and reopen the stream whenever
// you want to update the subscription filter. If you are not using grpc-web
// then SubscribeTransactionStream is more appropriate.
//
// **Requires TxIndex to receive input metadata**
func (s *GrpcServer) SubscribeTransactions(req *pb.SubscribeTransactionsRequest, stream pb.Bchrpc_SubscribeTransactionsServer) error {
	subscription, err := s.subscribeClient(stream.Context(),
		txEventKinds(req.IncludeMempool, req.IncludeInBlock))
	if err != nil {
		return err
	}
	defer s.unsubscribeClient(subscription)

	filter := newTxFilter(s.maxFilterEntries)
	if err := filter.AddRPCFilter(req.GetSubscribe(), s.chainParams); err != nil {
		return err
	}
	includeMempool := req.IncludeMempool
	includeBlocks := req.IncludeInBlock
	serializeTx := req.SerializeTx
	for {
		select {
		case event, ok := <-subscription.Events():
			if !ok {
				return subscription.closedErr()
			}

			switch event := event.(type) {
			case *rpcEventTxAccepted:
				if !includeMempool {
					continue
				}

				txDesc := event

				if s.slpIndex != nil {
					// A failure is logged, and the slp event handler checks
					// the transaction again at the next block.
					_, _ = s.checkSlpTxOnEvent(txDesc.Tx.MsgTx(), "SubscribeTransactions rpcEventTxAccepted")
				}

				if !filter.MatchAndUpdate(txDesc.Tx, s.chainParams, s.txSpentScripts(txDesc)) {
					continue
				}

				toSend := &pb.TransactionNotification{}
				toSend.Type = pb.TransactionNotification_UNCONFIRMED

				if serializeTx {
					var buf bytes.Buffer
					if err := txDesc.Tx.MsgTx().BchEncode(&buf, wire.ProtocolVersion, wire.BaseEncoding); err != nil {
						return status.Error(codes.Internal, "error serializing transaction")
					}

					toSend.Transaction = &pb.TransactionNotification_SerializedTransaction{
						SerializedTransaction: buf.Bytes(),
					}

				} else {
					respTx := marshalTransaction(txDesc.Tx, 0, 0, nil, 0, 0, s)

					if view, err := s.txMemPool.FetchInputUtxos(txDesc.Tx); err == nil {
						s.setInputMetadataFromView(respTx, txDesc, view)
					}

					toSend.Transaction = &pb.TransactionNotification_UnconfirmedTransaction{
						UnconfirmedTransaction: &pb.MempoolTransaction{
							Transaction:      respTx,
							AddedTime:        txDesc.Added.Unix(),
							Fee:              txDesc.Fee,
							FeePerKb:         txDesc.FeePerKB,
							AddedHeight:      txDesc.Height,
							AddedTicks:       txDesc.Ticks,
							StartingPriority: 0, // deprecated
						},
					}
				}

				if err := stream.Send(toSend); err != nil {
					return err
				}

			case *rpcEventBlockConnected:
				if !includeBlocks {
					continue
				}
				// Search for all transactions.
				block := event
				spent := s.blockSpentScripts(block)

				var (
					blockMetaReady     bool
					ticks              blockchain.BlockTicks
					confirmations      int32
					confirmationsTicks int64
				)

				for idx, tx := range block.Transactions() {
					if !filter.MatchAndUpdate(tx, s.chainParams, spent) {
						continue
					}

					if s.slpIndex != nil {
						// A failure is logged; the index judged the block's
						// transactions when it connected it.
						_, _ = s.checkSlpTxOnEvent(tx.MsgTx(), "SubscribeTransactions rpcEventBlockConnected")
					}

					toSend := &pb.TransactionNotification{}
					toSend.Type = pb.TransactionNotification_CONFIRMED

					if serializeTx {
						var buf bytes.Buffer
						if err := tx.MsgTx().BchEncode(&buf, wire.ProtocolVersion, wire.BaseEncoding); err != nil {
							return status.Error(codes.Internal, "error serializing transaction")
						}
						toSend.Transaction = &pb.TransactionNotification_SerializedTransaction{
							SerializedTransaction: buf.Bytes(),
						}

					} else {
						if !blockMetaReady {
							var err error
							ticks, confirmations, confirmationsTicks, err = s.chain.BlockTicksAndConfirmationsByHash(block.Hash())
							if err != nil {
								log.Debugf("SubscribeTransactions: failed to load block ticks for %v: %v", block.Hash(), err)
							}
							blockMetaReady = true
						}
						header := block.MsgBlock().Header

						respTx := marshalTransaction(tx, confirmations, confirmationsTicks, &header, block.Height(), ticks.Ticks, s)
						if s.txIndex != nil {
							if err := s.setBlockInputMetadata(respTx, block, idx); err != nil {
								return err
							}
						}
						toSend.Transaction = &pb.TransactionNotification_ConfirmedTransaction{
							ConfirmedTransaction: respTx,
						}
					}

					if err := stream.Send(toSend); err != nil {
						return err
					}
				}
			}

		case <-stream.Context().Done():
			return nil // client disconnected
		}
	}
}

// SubscribeTransactionStream subscribes to relevant transactions based on
// the subscription requests. The parameters to filter transactions on can
// be updated by sending new SubscribeTransactionsRequest objects on the stream.
//
// Because this RPC is using bi-directional streaming it cannot be used with
// grpc-web.
//
// **Requires TxIndex to receive input metadata**
func (s *GrpcServer) SubscribeTransactionStream(stream pb.Bchrpc_SubscribeTransactionStreamServer) error {
	// The call takes no events until a request says which.
	subscription, err := s.subscribeClient(stream.Context(), 0)
	if err != nil {
		return err
	}
	defer s.unsubscribeClient(subscription)

	// Put the incoming messages on a channel.  The handler can return with a
	// request still to be handed over, as on a bad filter, so the reader
	// stops once the stream's context ends, which it does as the handler
	// returns.
	requests := make(chan *pb.SubscribeTransactionsRequest)
	go func() {
		for {
			req, err := stream.Recv()
			if err != nil {
				if err != io.EOF {
					log.Debugf("Error reading from client stream: %v", err)
				}
				close(requests)
				return
			}
			select {
			case requests <- req:
			case <-stream.Context().Done():
				return
			}
		}
	}()

	filter := newTxFilter(s.maxFilterEntries)
	var includeMempool, includeBlocks, serializeTx bool
	for {
		select {
		case req := <-requests:
			if req == nil {
				return nil
			}
			includeMempool = req.IncludeMempool
			includeBlocks = req.IncludeInBlock
			serializeTx = req.SerializeTx
			subscription.setKinds(txEventKinds(includeMempool,
				includeBlocks))

			// Update filter.
			if err := filter.AddRPCFilter(req.GetSubscribe(), s.chainParams); err != nil {
				return err
			}
			if err := filter.RemoveRPCFilter(req.GetUnsubscribe(), s.chainParams); err != nil {
				return err
			}

		case event, ok := <-subscription.Events():
			if !ok {
				return subscription.closedErr()
			}

			switch event := event.(type) {
			case *rpcEventTxAccepted:
				if !includeMempool {
					continue
				}

				txDesc := event

				if s.slpIndex != nil {
					// A failure is logged, and the slp event handler checks
					// the transaction again at the next block.
					_, _ = s.checkSlpTxOnEvent(txDesc.Tx.MsgTx(), "SubscribeTransactionStream rpcEventTxAccepted")
				}

				if !filter.MatchAndUpdate(txDesc.Tx, s.chainParams, s.txSpentScripts(txDesc)) {
					continue
				}

				toSend := &pb.TransactionNotification{}
				toSend.Type = pb.TransactionNotification_UNCONFIRMED

				if serializeTx {
					var buf bytes.Buffer
					if err := txDesc.Tx.MsgTx().BchEncode(&buf, wire.ProtocolVersion, wire.BaseEncoding); err != nil {
						return status.Error(codes.Internal, "error serializing transaction")
					}

					toSend.Transaction = &pb.TransactionNotification_SerializedTransaction{
						SerializedTransaction: buf.Bytes(),
					}

				} else {
					respTx := marshalTransaction(txDesc.Tx, 0, 0, nil, 0, 0, s)

					if view, err := s.txMemPool.FetchInputUtxos(txDesc.Tx); err == nil {
						s.setInputMetadataFromView(respTx, txDesc, view)
					}

					toSend.Transaction = &pb.TransactionNotification_UnconfirmedTransaction{
						UnconfirmedTransaction: &pb.MempoolTransaction{
							Transaction:      respTx,
							AddedTime:        txDesc.Added.Unix(),
							Fee:              txDesc.Fee,
							FeePerKb:         txDesc.FeePerKB,
							AddedHeight:      txDesc.Height,
							AddedTicks:       txDesc.Ticks,
							StartingPriority: 0, // deprecated
						},
					}
				}

				if err := stream.Send(toSend); err != nil {
					return err
				}

			case *rpcEventBlockConnected:
				if !includeBlocks {
					continue
				}
				// Search for all transactions.
				block := event
				spent := s.blockSpentScripts(block)

				var (
					blockMetaReady     bool
					ticks              blockchain.BlockTicks
					confirmations      int32
					confirmationsTicks int64
				)

				for idx, tx := range block.Transactions() {
					if !filter.MatchAndUpdate(tx, s.chainParams, spent) {
						continue
					}

					if s.slpIndex != nil {
						// A failure is logged; the index judged the block's
						// transactions when it connected it.
						_, _ = s.checkSlpTxOnEvent(tx.MsgTx(), "SubscribeTransactionStream rpcEventBlockConnected")
					}

					toSend := &pb.TransactionNotification{}
					toSend.Type = pb.TransactionNotification_CONFIRMED

					if serializeTx {
						var buf bytes.Buffer
						if err := tx.MsgTx().BchEncode(&buf, wire.ProtocolVersion, wire.BaseEncoding); err != nil {
							return status.Error(codes.Internal, "error serializing transaction")
						}
						toSend.Transaction = &pb.TransactionNotification_SerializedTransaction{
							SerializedTransaction: buf.Bytes(),
						}

					} else {
						if !blockMetaReady {
							var err error
							ticks, confirmations, confirmationsTicks, err = s.chain.BlockTicksAndConfirmationsByHash(block.Hash())
							if err != nil {
								log.Debugf("SubscribeTransactions: failed to load block ticks for %v: %v", block.Hash(), err)
							}
							blockMetaReady = true
						}
						header := block.MsgBlock().Header

						respTx := marshalTransaction(tx, confirmations, confirmationsTicks, &header, block.Height(), ticks.Ticks, s)
						if s.txIndex != nil {
							if err := s.setBlockInputMetadata(respTx, block, idx); err != nil {
								return err
							}
						}
						toSend.Transaction = &pb.TransactionNotification_ConfirmedTransaction{
							ConfirmedTransaction: respTx,
						}
					}

					if err := stream.Send(toSend); err != nil {
						return err
					}
				}
			}

		case <-stream.Context().Done():
			return nil // client disconnected
		}
	}
}

// SubscribeBlocks creates a subscription for notifications of new blocks being
// connected to the blockchain or blocks being disconnected.
func (s *GrpcServer) SubscribeBlocks(req *pb.SubscribeBlocksRequest, stream pb.Bchrpc_SubscribeBlocksServer) error {
	subscription, err := s.subscribeClient(stream.Context(),
		rpcEventsBlockConnected|rpcEventsBlockDisconnected)
	if err != nil {
		return err
	}
	defer s.unsubscribeClient(subscription)

	for {
		select {
		case event, ok := <-subscription.Events():
			if !ok {
				return subscription.closedErr()
			}

			switch event := event.(type) {
			case *rpcEventBlockConnected:
				// Search for all transactions.
				block := event.Block
				toSend := &pb.BlockNotification{}
				toSend.Type = pb.BlockNotification_CONNECTED

				if req.SerializeBlock {
					bytes, err := block.Bytes()
					if err != nil {
						return status.Error(codes.Internal, "block serialization error")
					}

					toSend.Block = &pb.BlockNotification_SerializedBlock{
						SerializedBlock: bytes,
					}
					if err := stream.Send(toSend); err != nil {
						return err
					}
					continue
				}

				medianTime, err := s.chain.MedianTimeByHash(block.Hash())
				if err != nil {
					return err
				}
				ticks, confirmations, confirmationsTicks, err := s.chain.BlockTicksAndConfirmationsByHash(block.Hash())
				if err != nil {
					return err
				}

				if req.FullBlock {
					respBlock := &pb.BlockNotification_MarshaledBlock{
						MarshaledBlock: &pb.Block{
							Info: marshalBlockInfo(block, confirmations, confirmationsTicks, ticks, medianTime, s.chainParams),
						},
					}

					var spentTxos []blockchain.SpentTxOut
					var err error
					if req.FullTransactions {
						spentTxos, err = s.chain.FetchSpendJournal(block)
						if err != nil {
							return status.Error(codes.Internal, "error loading spend journal")
						}
					}

					spendIdx := 0
					for idx, tx := range block.Transactions() {
						if req.FullTransactions {
							header := block.MsgBlock().Header
							respTx := marshalTransaction(tx, confirmations, confirmationsTicks, &header, block.Height(), ticks.Ticks, s)

							for i := range tx.MsgTx().TxIn {
								if idx > 0 {
									stxo := spentTxos[spendIdx]
									pk, cashToken, err := getPbCashTokenDataFormPkScriptIfExists(stxo.PkScript)
									if err != nil {
										log.Debugf("could not parse token data for %v index: %v", tx.Hash(), uint32(i))
									}
									if err != nil || cashToken == nil {
										pk = stxo.PkScript
									} else { // cash token data exists.
										respTx.Inputs[i].CashToken = cashToken
									}

									respTx.Inputs[i].Value = stxo.Amount
									respTx.Inputs[i].PreviousScript = pk

									_, addrs, _, err := txscript.ExtractPkScriptAddrs(pk, s.chainParams)
									if err == nil && len(addrs) > 0 {
										respTx.Inputs[i].Address = addrs[0].String()
									}
									spendIdx++
								}
							}

							respBlock.MarshaledBlock.TransactionData = append(respBlock.MarshaledBlock.TransactionData, &pb.Block_TransactionData{
								TxidsOrTxs: &pb.Block_TransactionData_Transaction{
									Transaction: respTx,
								},
							})

						} else {
							respBlock.MarshaledBlock.TransactionData = append(respBlock.MarshaledBlock.TransactionData, &pb.Block_TransactionData{
								TxidsOrTxs: &pb.Block_TransactionData_TransactionHash{
									TransactionHash: tx.Hash().CloneBytes(),
								},
							})
						}
					}

					toSend.Block = respBlock

				} else {
					toSend.Block = &pb.BlockNotification_BlockInfo{
						BlockInfo: marshalBlockInfo(block, confirmations, confirmationsTicks, ticks, medianTime, s.chainParams),
					}
				}

				if err := stream.Send(toSend); err != nil {
					return err
				}

			case *rpcEventBlockDisconnected:
				// Search for all transactions.
				block := event.Block
				toSend := &pb.BlockNotification{}
				toSend.Type = pb.BlockNotification_DISCONNECTED

				if req.SerializeBlock {
					bytes, err := block.Bytes()
					if err != nil {
						return status.Error(codes.Internal, "block serialization error")
					}

					toSend.Block = &pb.BlockNotification_SerializedBlock{
						SerializedBlock: bytes,
					}
					if err := stream.Send(toSend); err != nil {
						return err
					}
					continue
				}

				medianTime, err := s.chain.MedianTimeByHash(block.Hash())
				if err != nil {
					return err
				}
				ticks, confirmations, confirmationsTicks, err := s.chain.BlockTicksAndConfirmationsByHash(block.Hash())
				if err != nil {
					return err
				}

				if req.FullBlock {
					respBlock := &pb.BlockNotification_MarshaledBlock{
						MarshaledBlock: &pb.Block{
							Info: marshalBlockInfo(block, confirmations, confirmationsTicks, ticks, medianTime, s.chainParams),
						},
					}

					var spentTxos []blockchain.SpentTxOut
					var err error
					if req.FullTransactions {
						spentTxos, err = s.chain.FetchSpendJournal(block)
						if err != nil {
							return status.Error(codes.Internal, "error loading spend journal")
						}
					}

					spendIdx := 0
					for idx, tx := range block.Transactions() {
						if req.FullTransactions {
							header := block.MsgBlock().Header
							respTx := marshalTransaction(tx, confirmations, confirmationsTicks, &header, block.Height(), ticks.Ticks, s)
							for i := range tx.MsgTx().TxIn {
								if idx > 0 {
									stxo := spentTxos[spendIdx]

									pk, cashToken, err := getPbCashTokenDataFormPkScriptIfExists(stxo.PkScript)
									if err != nil {
										log.Debugf("could not parse token data for %v index: %v", tx.Hash(), uint32(i))
									}
									if err != nil || cashToken == nil {
										pk = stxo.PkScript
									} else { // cash token data exists.
										respTx.Inputs[i].CashToken = cashToken
									}

									respTx.Inputs[i].Value = stxo.Amount
									respTx.Inputs[i].PreviousScript = pk

									_, addrs, _, err := txscript.ExtractPkScriptAddrs(pk, s.chainParams)
									if err == nil && len(addrs) > 0 {
										respTx.Inputs[i].Address = addrs[0].String()
									}
									spendIdx++
								}
							}

							respBlock.MarshaledBlock.TransactionData = append(respBlock.MarshaledBlock.TransactionData, &pb.Block_TransactionData{
								TxidsOrTxs: &pb.Block_TransactionData_Transaction{
									Transaction: respTx,
								},
							})
						} else {
							respBlock.MarshaledBlock.TransactionData = append(respBlock.MarshaledBlock.TransactionData, &pb.Block_TransactionData{
								TxidsOrTxs: &pb.Block_TransactionData_TransactionHash{
									TransactionHash: tx.Hash().CloneBytes(),
								},
							})
						}
					}

					toSend.Block = respBlock

				} else {
					toSend.Block = &pb.BlockNotification_BlockInfo{
						BlockInfo: marshalBlockInfo(block, confirmations, confirmationsTicks, ticks, medianTime, s.chainParams),
					}
				}

				if err := stream.Send(toSend); err != nil {
					return err
				}
			}

		case <-stream.Context().Done():
			return nil // client disconnected
		}
	}
}

// errGraphSearchTxnNotFound is the error for a transaction of slp graph search
// that is in neither the memory pool nor the transaction index.  The graph
// holds a transaction a block confirms before the block is committed, and
// keeps one a reorg disconnects or that leaves the memory pool unconfirmed.
type errGraphSearchTxnNotFound chainhash.Hash

// Error implements the error interface.
func (e errGraphSearchTxnNotFound) Error() string {
	return fmt.Sprintf("transaction %v of the graph search is in neither "+
		"the memory pool nor the transaction index", chainhash.Hash(e))
}

// errGraphSearchTxnLoad is the error for transactions of slp graph search that
// the database failed to load.  It leaves out the database's own error, which
// can name the node's files, as a search answers the client with it; the
// server logs that error instead.
var errGraphSearchTxnLoad = errors.New("failed to load transaction bytes")

// fetchGraphSearchTxns reads transactions of slp graph search, serialized, in
// the order of their hashes.  The graph holds a memory pool transaction before
// a block does, so one in the memory pool is read from it, and the others from
// their blocks, found in the transaction index, all in one database
// transaction.  The index holds only the blocks of the main chain, so their
// heights are not looked up.  A transaction in neither fails the read with an
// errGraphSearchTxnNotFound, and the database failing with
// errGraphSearchTxnLoad.
func (s *GrpcServer) fetchGraphSearchTxns(txnHashes []chainhash.Hash) ([][]byte, error) {
	txns := make([][]byte, len(txnHashes))
	confirmed := make([]int, 0, len(txnHashes))
	for i := range txnHashes {
		// Most transactions a search returns are confirmed, and
		// FetchTransaction allocates an error for each the memory pool
		// does not hold.
		if s.txMemPool.IsTransactionInPool(&txnHashes[i]) {
			if tx, err := s.txMemPool.FetchTransaction(&txnHashes[i]); err == nil {
				txBuf := bytes.NewBuffer(make([]byte, 0, tx.MsgTx().SerializeSize()))
				if err := tx.MsgTx().Serialize(txBuf); err != nil {
					return nil, err
				}
				txns[i] = txBuf.Bytes()
				continue
			}
		}
		confirmed = append(confirmed, i)
	}
	if len(confirmed) == 0 {
		return txns, nil
	}
	err := s.db.View(func(dbTx database.Tx) error {
		regions := make([]database.BlockRegion, len(confirmed))
		for j, i := range confirmed {
			region, err := s.txIndex.TxBlockRegionIn(dbTx, &txnHashes[i])
			if err != nil {
				return err
			}
			if region == nil {
				return errGraphSearchTxnNotFound(txnHashes[i])
			}
			regions[j] = *region
		}
		txBytes, err := dbTx.FetchBlockRegions(regions)
		if err != nil {
			return err
		}
		for j, i := range confirmed {
			txns[i] = txBytes[j]
		}
		return nil
	})
	if err != nil {
		var notFound errGraphSearchTxnNotFound
		if errors.As(err, &notFound) {
			return nil, err
		}
		log.Errorf("Failed to load graph search transactions: %v", err)
		return nil, errGraphSearchTxnLoad
	}
	return txns, nil
}

func (s *GrpcServer) fetchTransactionFromBlock(txHash *chainhash.Hash) ([]byte, int32, *chainhash.Hash, error) {
	// Look up the location of the transaction.
	blockRegion, err := s.txIndex.TxBlockRegion(txHash)
	if err != nil {
		return nil, 0, nil, status.Error(codes.InvalidArgument, "failed to retrieve transaction location")
	}
	if blockRegion == nil {
		return nil, 0, nil, status.Error(codes.NotFound, "transaction not found")
	}

	// Load the raw transaction bytes from the database.
	var txBytes []byte
	err = s.db.View(func(dbTx database.Tx) error {
		var err error
		txBytes, err = dbTx.FetchBlockRegion(blockRegion)
		return err
	})
	if err != nil {
		return nil, 0, nil, status.Error(codes.Internal, "failed to load transaction bytes")
	}

	// Grab the block height.
	blockHeight, err := s.chain.BlockHeightByHash(blockRegion.Hash)
	if err != nil {
		return nil, 0, nil, status.Error(codes.Internal, "failed to retrieve block")
	}

	return txBytes, blockHeight, blockRegion.Hash, nil
}

// txSpentScripts returns the function MatchAndUpdate looks up the outputs a
// memory pool transaction spends with.  While the transaction is in the
// memory pool they are in the pool or the utxo set.
func (s *GrpcServer) txSpentScripts(event *rpcEventTxAccepted) prevOutScriptFunc {
	return event.spent.lookup(func() map[wire.OutPoint][]byte {
		txIns := event.Tx.MsgTx().TxIn
		scripts := make(map[wire.OutPoint][]byte, len(txIns))
		for _, txIn := range txIns {
			op := txIn.PreviousOutPoint
			scripts[op] = s.fetchPrevOutScript(op)
		}
		return scripts
	})
}

// blockSpentScripts returns the function MatchAndUpdate looks up the outputs
// a connected block's transactions spend with.  They are read from the
// block's spend journal at once, or, when that fails, as when the block was
// disconnected since, looked up one at a time.
func (s *GrpcServer) blockSpentScripts(event *rpcEventBlockConnected) prevOutScriptFunc {
	return event.spent.lookup(func() map[wire.OutPoint][]byte {
		stxos, _, err := s.blockSpendJournal(event)
		scripts := make(map[wire.OutPoint][]byte, len(stxos))
		i := 0
		for _, tx := range event.Transactions()[1:] {
			for _, txIn := range tx.MsgTx().TxIn {
				op := txIn.PreviousOutPoint
				if err != nil {
					scripts[op] = s.fetchPrevOutScript(op)
					continue
				}
				// The journal holds a token output's script with
				// its token prefix.
				_, scripts[op] = wire.SplitPkScript(stxos[i].PkScript)
				i++
			}
		}
		return scripts
	})
}

// blockSpendJournal returns the outputs that the transactions of a connected
// block spend, in the order of their inputs, and the index of the first that
// each transaction spends.  The block's spend journal is read the first time
// any subscription asks for the event.
func (s *GrpcServer) blockSpendJournal(event *rpcEventBlockConnected) ([]blockchain.SpentTxOut, []int, error) {
	j := &event.journal
	j.once.Do(func() {
		j.stxos, j.err = s.chain.FetchSpendJournal(event.Block)
		if j.err != nil {
			return
		}
		txs := event.Transactions()
		j.starts = make([]int, len(txs))
		n := 0
		for i := 1; i < len(txs); i++ {
			j.starts[i] = n
			n += len(txs[i].MsgTx().TxIn)
		}
	})
	return j.stxos, j.starts, j.err
}

// fetchPrevOutScript returns the pkScript for the output referenced by op. It
// searches the mempool first, then the utxo set, then the transaction index
// when enabled, which also has spent outputs. It returns nil if the script
// cannot be resolved, which is expected for spent outputs on pruned or
// unindexed nodes.
//
// Subscription filters use it to match inputs against their funding addresses,
// allowing spends to trigger notifications even when the corresponding output
// was not previously observed.
func (s *GrpcServer) fetchPrevOutScript(op wire.OutPoint) []byte {
	if tx, err := s.txMemPool.FetchTransaction(&op.Hash); err == nil {
		if op.Index < uint32(len(tx.MsgTx().TxOut)) {
			return tx.MsgTx().TxOut[op.Index].PkScript
		}
		return nil
	}

	// The utxo cache may hold an output spent since its last flush, marked
	// spent and without its script.
	entry, err := s.chain.FetchUtxoEntryUncached(op)
	if err == nil && entry != nil && !entry.IsSpent() {
		return entry.PkScript()
	}

	if s.txIndex == nil {
		return nil
	}

	blockRegion, err := s.txIndex.TxBlockRegion(&op.Hash)
	if err != nil || blockRegion == nil {
		return nil
	}

	var txBytes []byte
	if err := s.db.View(func(dbTx database.Tx) error {
		var err error
		txBytes, err = dbTx.FetchBlockRegion(blockRegion)
		return err
	}); err != nil {
		return nil
	}

	var loadedTx wire.MsgTx
	if err := loadedTx.BchDecode(bytes.NewReader(txBytes), wire.ProtocolVersion,
		wire.BaseEncoding); err != nil {
		return nil
	}
	if op.Index >= uint32(len(loadedTx.TxOut)) {
		return nil
	}

	return loadedTx.TxOut[op.Index].PkScript
}

// setInputMetadata sets the value, previous script, token data and address of
// each input of the confirmed transactions txs from the output it spends,
// loading the transaction of that output from the transaction index.  Each
// such transaction is loaded once for all of txs, as BCHN loads each once for
// the inputs of a transaction (rpc/rawtransaction.cpp:140-199), and only the
// outputs spent are kept from it, so a call listing many transactions that
// spend from one large transaction decodes it once rather than once for each.
func (s *GrpcServer) setInputMetadata(txs ...*pb.Transaction) error {
	// The inputs spending from each transaction, which are loaded in the
	// order they are first spent from.
	spends := make(map[chainhash.Hash][]*pb.Transaction_Input)
	var prevHashes []chainhash.Hash
	for _, tx := range txs {
		for _, in := range tx.Inputs {
			ch, err := chainhash.NewHash(in.Outpoint.Hash)
			if err != nil {
				return status.Error(codes.Internal, "error marshaling chainhash")
			}
			if ch.IsEqual(&chainhash.Hash{}) { // Coinbase txs don't have an input.
				continue
			}
			if _, ok := spends[*ch]; !ok {
				prevHashes = append(prevHashes, *ch)
			}
			spends[*ch] = append(spends[*ch], in)
		}
	}

	for i := range prevHashes {
		blockRegion, err := s.txIndex.TxBlockRegion(&prevHashes[i])
		if err != nil {
			return status.Error(codes.InvalidArgument, "failed to retrieve transaction location")
		}
		if blockRegion == nil {
			return status.Error(codes.NotFound, "transaction not found")
		}

		var txBytes []byte
		err = s.db.View(func(dbTx database.Tx) error {
			var err error
			txBytes, err = dbTx.FetchBlockRegion(blockRegion)
			return err
		})
		if err != nil {
			return status.Error(codes.Internal, "failed to load transaction bytes")
		}

		loadedTx := wire.MsgTx{}
		if err := loadedTx.BchDecode(bytes.NewReader(txBytes), wire.ProtocolVersion, wire.BaseEncoding); err != nil {
			return status.Error(codes.Internal, "failed to unmarshal transaction")
		}

		for _, in := range spends[prevHashes[i]] {
			// The script is copied, as the decoded transaction holds
			// all its scripts in one buffer, which the reply would
			// otherwise keep.
			out := *loadedTx.TxOut[in.Outpoint.Index]
			out.PkScript = bytes.Clone(out.PkScript)
			s.setSpentOutput(in, &out)
		}
	}
	return nil
}

// setBlockInputMetadata sets the value, previous script, token data and
// address of each input of respTx, the transaction at index idx of the
// connected block of event, from the block's spend journal, as GetBlock does.
// The journal is read once for all the transactions of the block that the
// subscriptions send, instead of each transaction loading those it spends
// from.  The first transaction, the coinbase, spends nothing, and when the
// journal cannot be read, as for a block disconnected since, the outputs are
// loaded from the transaction index by setInputMetadata.
func (s *GrpcServer) setBlockInputMetadata(respTx *pb.Transaction, event *rpcEventBlockConnected, idx int) error {
	stxos, starts, err := s.blockSpendJournal(event)
	if err != nil || idx == 0 {
		return s.setInputMetadata(respTx)
	}
	for i, in := range respTx.Inputs {
		stxo := &stxos[starts[idx]+i]

		// The journal holds a token output's script with its token
		// prefix.
		tokenData, pkScript := wire.SplitPkScript(stxo.PkScript)
		s.setSpentOutput(in, &wire.TxOut{Value: stxo.Amount,
			PkScript: pkScript, TokenData: tokenData})
	}
	return nil
}

// setSpentOutput sets the value, previous script, token data and address of
// the input from out, the output it spends.
func (s *GrpcServer) setSpentOutput(in *pb.Transaction_Input, out *wire.TxOut) {
	if !out.TokenData.IsEmpty() {
		in.CashToken = getPbCashTokenDataFromTokenData(out.TokenData)
	}

	in.Value = out.Value
	in.PreviousScript = out.PkScript

	_, addrs, _, err := txscript.ExtractPkScriptAddrs(out.PkScript, s.chainParams)
	if err == nil && len(addrs) > 0 {
		in.Address = addrs[0].String()
		s.setInputSlpTokenAddress(in, addrs[0])
	}
}

type retrievedTx struct {
	tx          wire.MsgTx
	txBytes     []byte
	blockHeader *wire.BlockHeader
	blockHeight int32
}

// fetchTransactionsByAddress returns the address's confirmed transactions
// that GetAddressTransactions returns for the passed start height, number to
// fetch and number to skip, newest first, when count is set the number of
// confirmed transactions the address has, whatever the others, and those of
// the passed memory pool transactions of the address that the transaction
// index does not hold.  All are read in one database transaction, so they
// agree.
func (s *GrpcServer) fetchTransactionsByAddress(addr bchutil.Address, startHeight int32, nbFetch, nbSkip uint32, count bool, unconfirmed []*bchutil.Tx) ([]retrievedTx, uint32, []*bchutil.Tx, error) {
	// Override the default number of requested entries if needed.  Also,
	// just return now if the number of requested entries is zero to avoid
	// extra work.
	numRequested := uint32(100)
	if nbFetch > 0 {
		numRequested = nbFetch
	}
	if numRequested == 0 {
		return nil, 0, unconfirmed, nil
	}

	// The number of entries to skip stays unsigned, as an int would turn a
	// skip of 2^31 or more negative on 32-bit platforms.
	numToSkip := nbSkip

	// Add transactions from mempool first if client asked for reverse
	// order.  Otherwise, they will be added last (as needed depending on
	// the requested counts).
	//
	// NOTE: This code doesn't sort by dependency.  This might be something
	// to do in the future for the client's convenience, or leave it to the
	// client.
	numSkipped := uint32(0)
	addressTxns := make([]retrievedTx, 0, numRequested)
	var total uint32

	// Fetch transactions from the database in the desired order if more are
	// needed.
	if uint32(len(addressTxns)) < numRequested {
		err := s.db.View(func(dbTx database.Tx) error {
			var (
				regions   []database.BlockRegion
				dbSkipped uint32
				err       error
			)
			if count {
				regions, dbSkipped, total, err = s.addrIndex.TxRegionsAndCountForAddress(
					dbTx, addr, numToSkip-numSkipped,
					numRequested-uint32(len(addressTxns)))
			} else {
				regions, dbSkipped, err = s.addrIndex.TxRegionsForAddress(
					dbTx, addr, numToSkip-numSkipped,
					numRequested-uint32(len(addressTxns)), true)
			}
			if err != nil {
				return err
			}
			addressTxns, err = s.appendRegionTxs(addressTxns, dbTx,
				regions, startHeight)
			if err != nil {
				return err
			}
			numSkipped += dbSkipped

			// A memory pool transaction the transaction index holds
			// was confirmed by a block whose transactions the memory
			// pool has yet to remove.
			if s.txIndex == nil {
				return nil
			}
			pooled := make([]*bchutil.Tx, 0, len(unconfirmed))
			for _, tx := range unconfirmed {
				confirmed, err := s.txIndex.HasTx(dbTx, tx.Hash())
				if err != nil {
					return err
				}
				if !confirmed {
					pooled = append(pooled, tx)
				}
			}
			unconfirmed = pooled
			return nil
		})
		if err != nil {
			return nil, 0, nil, status.Error(codes.InvalidArgument, "failed to load address index entries")
		}

	}

	return addressTxns, total, unconfirmed, nil
}

// appendRegionTxs appends to txs the transactions at the regions, read with
// dbTx, but those in blocks below startHeight.
func (s *GrpcServer) appendRegionTxs(txs []retrievedTx, dbTx database.Tx, regions []database.BlockRegion, startHeight int32) ([]retrievedTx, error) {
	// Load the raw transaction bytes from the database.
	serializedTxns, err := dbTx.FetchBlockRegions(regions)
	if err != nil {
		return nil, err
	}

	// Add the transaction and the hash of the block it is contained in to
	// the list.  Note that the transaction is left serialized here since
	// the caller might have requested non-verbose output and hence there
	// would be no point in deserializing it just to reserialize it later.
	for i, serializedTx := range serializedTxns {
		blockHeight, err := s.chain.BlockHeightByHash(regions[i].Hash)
		if err != nil {
			return nil, err
		}
		if blockHeight >= startHeight {
			header, err := s.chain.HeaderByHash(regions[i].Hash)
			if err != nil {
				return nil, err
			}
			tx := wire.MsgTx{}
			if err := tx.BchDecode(bytes.NewReader(serializedTx), wire.ProtocolVersion, wire.BaseEncoding); err != nil {
				return nil, err
			}
			txs = append(txs, retrievedTx{
				tx:          tx,
				txBytes:     serializedTx,
				blockHeight: blockHeight,
				blockHeader: &header,
			})
		}
	}
	return txs, nil
}

// getSlpIndexEntry fetches an SlpIndexEntry object leveraging a cache of SlpIndexEntry items
func (s *GrpcServer) getSlpIndexEntry(hash *chainhash.Hash) (*indexers.SlpTxEntry, error) {

	if s.slpIndex == nil {
		return nil, errors.New("slpindex required")
	}

	var entry *indexers.SlpTxEntry

	// Otherwise, try to fetch from the db
	err := s.db.View(func(dbTx database.Tx) error {
		var err error
		entry, err = s.slpIndex.GetSlpIndexEntry(dbTx, hash)
		return err
	})
	if err != nil && !indexers.IsSlpEntryNotFound(err) {
		return nil, errSlpIndexFailure{err}
	}
	if err != nil {
		return nil, err
	}

	return entry, nil
}

// errSlpIndexFailure is the error getSlpIndexEntry returns when the slp index
// fails to read an entry, as opposed to holding none for the transaction.  Its
// callers pass it on as it is.
type errSlpIndexFailure struct {
	err error
}

// Error implements the error interface.
func (e errSlpIndexFailure) Error() string {
	return e.err.Error()
}

// Unwrap returns the index's error.
func (e errSlpIndexFailure) Unwrap() error {
	return e.err
}

// errSlpMsgUnparsable returns the failure of the slp index whose entry of the
// transaction hash holds an slp message that fails to parse with err, which
// only a corrupt index holds, as it stores the messages of valid transactions.
func errSlpMsgUnparsable(hash *chainhash.Hash, err error) error {
	return errSlpIndexFailure{fmt.Errorf("the slp message stored for "+
		"transaction %v does not parse: %v", hash, err)}
}

// slpEntryStatus returns the status a call answers with when it cannot read
// the slp entry of the transaction hash: NotFound for a transaction the slp
// index does not hold, and Internal for a failure of the database, without
// its error, which can name the node's files, and which is logged instead.
func slpEntryStatus(hash *chainhash.Hash, err error) error {
	if indexers.IsSlpEntryNotFound(err) {
		return status.Errorf(codes.NotFound, "transaction %v is not in the slp index", hash)
	}
	log.Errorf("Failed to load the slp entry of transaction %v: %v", hash, err)
	return status.Error(codes.Internal, "failed to load slp index entry")
}

// Get decimal amount from Genesis for convenience
func (s *GrpcServer) getDecimalsForTokenID(tokenID chainhash.Hash) (int, error) {
	var tokenIDHash []byte
	for i := len(tokenID) - 1; i >= 0; i-- {
		tokenIDHash = append(tokenIDHash, tokenID[i])
	}
	tokenIDRev, err := chainhash.NewHash(tokenIDHash)
	if err != nil {
		log.Criticalf("Failed to create chainhash from token ID from %s, with error: %v", hex.EncodeToString(tokenIDHash), err)
		return -1, err
	}
	// A SEND of zero tokens is valid whatever token ID it names, so the
	// token ID need not name a transaction, or a GENESIS.
	genEntry, err := s.getSlpIndexEntry(tokenIDRev)
	if err != nil {
		log.Debugf("No slp transaction for token ID %v: %v", tokenIDRev, err)
		return -1, err
	}
	genSlpMsg, err := v1parser.ParseSLP(genEntry.SlpOpReturn)
	if err != nil {
		return -1, errSlpMsgUnparsable(tokenIDRev, err)
	}
	genesis, ok := genSlpMsg.(*v1parser.SlpGenesis)
	if !ok {
		return -1, fmt.Errorf("token ID %v is not a GENESIS transaction", tokenIDRev)
	}
	return genesis.Decimals, nil
}

// getSlpToken fetches an SlpToken object leveraging a cache of SlpIndexEntry items
func (s *GrpcServer) getSlpToken(hash *chainhash.Hash, vout uint32, scriptPubKey []byte) (*pb.SlpToken, error) {

	if s.slpIndex == nil {
		return nil, errors.New("slpindex required")
	}

	if vout == 0 {
		return nil, errors.New("vout=0 is out of range for getSlpToken")
	}

	entry, err := s.getSlpIndexEntry(hash)
	if err != nil {
		return nil, err
	}

	var (
		isMintBaton bool
		slpAction   pb.SlpAction
		decimals    int
	)

	slpMsg, err := v1parser.ParseSLP(entry.SlpOpReturn)
	if err != nil {
		return nil, errSlpMsgUnparsable(hash, err)
	}

	// set isMintBaton and also check that vout is within proper range
	switch msg := slpMsg.(type) {
	case *v1parser.SlpGenesis:
		if msg.MintBatonVout == int(vout) {
			isMintBaton = true
		} else if vout != 1 {
			return nil, errors.New("vout is out of range for slp genesis")
		}
		if slpMsg.TokenType() == v1parser.TokenTypeFungible01 {
			slpAction = pb.SlpAction_SLP_V1_GENESIS
		} else if slpMsg.TokenType() == v1parser.TokenTypeNft1Child41 {
			slpAction = pb.SlpAction_SLP_V1_NFT1_UNIQUE_CHILD_GENESIS
		} else if slpMsg.TokenType() == v1parser.TokenTypeNft1Group81 {
			slpAction = pb.SlpAction_SLP_V1_NFT1_GROUP_GENESIS
		}
		decimals = slpMsg.(*v1parser.SlpGenesis).Decimals
	case *v1parser.SlpMint:
		if msg.MintBatonVout == int(vout) {
			isMintBaton = true
		} else if vout != 1 {
			return nil, errors.New("vout is out of range for slp mint")
		}
		if slpMsg.TokenType() == v1parser.TokenTypeFungible01 {
			slpAction = pb.SlpAction_SLP_V1_MINT
		} else if slpMsg.TokenType() == v1parser.TokenTypeNft1Group81 {
			slpAction = pb.SlpAction_SLP_V1_NFT1_GROUP_MINT
		}
		decimals, err = s.getDecimalsForTokenID(entry.TokenIDHash)
		if err != nil {
			return nil, err
		}
	case *v1parser.SlpSend:
		if int(vout) > len(msg.Amounts) {
			return nil, errors.New("vout is out of range for slp send transaction")
		}
		if slpMsg.TokenType() == v1parser.TokenTypeFungible01 {
			slpAction = pb.SlpAction_SLP_V1_SEND
		} else if slpMsg.TokenType() == v1parser.TokenTypeNft1Child41 {
			slpAction = pb.SlpAction_SLP_V1_NFT1_UNIQUE_CHILD_SEND
		} else if slpMsg.TokenType() == v1parser.TokenTypeNft1Group81 {
			slpAction = pb.SlpAction_SLP_V1_NFT1_GROUP_SEND
		}
		decimals, err = s.getDecimalsForTokenID(entry.TokenIDHash)
		if err != nil {
			return nil, err
		}
	}

	// get amount value
	amount := uint64(0)
	amt, _ := slpMsg.GetVoutValue(int(vout))
	if amt != nil {
		amount = amt.Uint64()
	}

	// set the slp address string
	var address string
	if scriptPubKey != nil {
		_, addrs, _, err := txscript.ExtractPkScriptAddrs(scriptPubKey, s.chainParams)
		if err == nil && len(addrs) == 1 {
			// An address with no slp form, such as P2SH32 or a bare
			// pubkey, is left out.
			slpAddr, err := bchutil.ConvertCashToSlpAddress(addrs[0], s.chainParams)
			if err != nil {
				log.Debugf("could not convert address %s: %v", addrs[0].String(), err)
			} else {
				address = slpAddr.String()
			}
		}
	}

	slpToken := &pb.SlpToken{
		TokenId:     entry.TokenIDHash[:],
		Amount:      amount,
		IsMintBaton: isMintBaton,
		Decimals:    uint32(decimals),
		SlpAction:   slpAction,
		TokenType:   getTokenType(slpMsg.TokenType()),
		Address:     address,
	}

	return slpToken, nil
}

// slpEventHandler handles valid slp transaction events from mempool and block
//
// NOTE: this is launched as a goroutine and does not return errors!
func (s *GrpcServer) slpEventHandler() {
	if s.slpIndex == nil {
		return
	}

	// track the first mempool event for starting certain services (e.g., graph search)
	firstMempoolTxnSeen := false

	// use this wait group to ensure sure the graph search db is created before we try to add
	// any txns to the graph search db
	initWg := sync.WaitGroup{}

	// The memory pool transactions whose check a read of the database
	// failed, which are checked again at each block event while they are in
	// the memory pool, as it may not fail again.  One whose check found a
	// corrupt entry of the slp index is not: only rebuilding the index mends
	// the entry, so the transaction is left unjudged.
	recheck := make(map[chainhash.Hash]*wire.MsgTx)

	// This subscription is not bounded, since dropping it would stop SLP
	// validation of mempool transactions.
	subscription := s.subscribeEvents(0,
		rpcEventsTxAccepted|rpcEventsBlockConnected|rpcEventsBlockDisconnected)
	defer subscription.Unsubscribe()

	for {
		event, ok := <-subscription.Events()
		if !ok {
			return
		}
		switch event := event.(type) {
		case *rpcEventTxAccepted:
			txDesc := event
			log.Debugf("new mempool txn %v", txDesc.Tx.Hash())

			// kickoff slp graph search loading here
			if !firstMempoolTxnSeen {
				firstMempoolTxnSeen = true
				if s.slpIndex.GraphSearchEnabled() {
					log.Debug("starting slp graph search")
					initWg.Add(1)
					go s.slpIndex.LoadSlpGraphSearchDb(s.fetchGraphSearchTxns, &initWg, &s.shutdown)
				}
			}

			// validate new slp txns
			isSlpValid, err := s.checkSlpTxOnEvent(txDesc.Tx.MsgTx(), "mempool")
			if err != nil && !indexers.IsSlpEntryCorrupt(err) {
				recheck[*txDesc.Tx.Hash()] = txDesc.Tx.MsgTx()
			}
			if isSlpValid && s.slpIndex.GraphSearchEnabled() {
				initWg.Wait()
				go s.slpIndex.AddGraphSearchTxn(txDesc.Tx.MsgTx())
			}

			continue
		case *rpcEventBlockConnected, *rpcEventBlockDisconnected:
			// By now the memory pool has dropped the transactions a
			// block confirms or conflicts with, and taken back those
			// of a block disconnected that it takes, so the slp cache
			// drops what the transactions not in it put there.
			s.slpIndex.RemoveMempoolSlpTxsNotIn(s.txMemPool.IsTransactionInPool)
			for hash, tx := range recheck {
				if !s.txMemPool.IsTransactionInPool(&hash) {
					delete(recheck, hash)
					continue
				}
				isSlpValid, err := s.checkSlpTxOnEvent(tx, "mempool")
				if err != nil && !indexers.IsSlpEntryCorrupt(err) {
					continue
				}
				delete(recheck, hash)
				if isSlpValid && s.slpIndex.GraphSearchEnabled() {
					initWg.Wait()
					go s.slpIndex.AddGraphSearchTxn(tx)
				}
			}
			continue
		}
	}
}

// checkSlpTxOnEvent is used to make sure slp information has been processed before
// returning subscriber event info to the client.  Without this, a race condition exists
// where the subscriber event can be returned before the slp validation is completed.
//
// It returns whether tx is valid slp, and the failure of the database that
// kept it from telling, which it logs as an error: a read of the database
// that failed, or a corrupt entry of the slp index, which it cannot read or
// whose slp message does not parse.
func (s *GrpcServer) checkSlpTxOnEvent(tx *wire.MsgTx, eventStr string) (bool, error) {
	if !isMaybeSlpTransaction(tx) {
		return false, nil
	}
	log.Debugf("possible slp transaction added %v (%s)", tx.TxHash(), eventStr)
	var (
		valid    bool
		checkErr error
	)
	err := s.db.View(func(dbTx database.Tx) error {
		valid, checkErr = s.slpIndex.AddPotentialSlpEntries(dbTx, tx)
		return checkErr
	})
	switch {
	case err != nil && (err != checkErr || indexers.IsSlpEntryCorrupt(err)):
		log.Errorf("Failed to check slp transaction %v (%s): %v", tx.TxHash(), eventStr, err)
		return false, err
	case err != nil:
		log.Debugf("invalid slp transaction %v (%s): %v", tx.TxHash(), eventStr, err)
		return false, nil
	case !valid:
		log.Debugf("invalid slp transaction in %v (%s)", tx.TxHash(), eventStr)
		return false, nil
	}
	log.Debugf("valid slp transaction %v (%s)", tx.TxHash(), eventStr)
	return true, nil
}

// errTokenNotGenesis is the error for a token ID that names an slp transaction
// other than a GENESIS, as a valid SEND of zero tokens may.
var errTokenNotGenesis = errors.New("cannot build token metadata from a non-genesis entry")

// tokenMetadataOrNil returns the metadata of the token, or nil when it cannot
// be built.  A valid SEND of zero tokens may name a token ID that is no
// GENESIS, so the metadata of a transaction or output is then just missing.
// A failure of the slp index to read it is logged and returned, for the call
// to fail with rather than answer without the metadata.
func (s *GrpcServer) tokenMetadataOrNil(tokenID chainhash.Hash) (*pb.SlpTokenMetadata, error) {
	tm, err := s.marshalTokenMetadata(tokenID)
	if _, ok := err.(errSlpIndexFailure); ok {
		log.Errorf("Failed to load slp token metadata of token ID %x: %v", tokenID[:], err)
		return nil, err
	}
	if err != nil {
		log.Debugf("No token metadata for token ID %v: %v", tokenID, err)
		return nil, nil
	}
	return tm, nil
}

// marshalTokenMetadata returns marshalled token metadata for the provided tokenID hash
func (s *GrpcServer) marshalTokenMetadata(tokenID chainhash.Hash) (*pb.SlpTokenMetadata, error) {

	if s.slpIndex == nil {
		return nil, errors.New("slpindex required")
	}

	var tokenIDHash []byte
	for i := len(tokenID) - 1; i >= 0; i-- {
		tokenIDHash = append(tokenIDHash, tokenID[i])
	}
	tokenIDRev, err := chainhash.NewHash(tokenIDHash)
	if err != nil {
		log.Criticalf("Failed to parse token ID: %s, with error: %v", hex.EncodeToString(tokenIDHash), err)
		return nil, err
	}
	entry, err := s.getSlpIndexEntry(tokenIDRev)
	if err != nil {
		log.Debugf("No slp transaction for token ID %s: %v", hex.EncodeToString(tokenIDHash), err)
		return nil, err
	}

	slpMsg, err := v1parser.ParseSLP(entry.SlpOpReturn)
	if err != nil {
		return nil, errSlpMsgUnparsable(tokenIDRev, err)
	}

	genMsg, isGenesis := slpMsg.(*v1parser.SlpGenesis)
	if !isGenesis {
		return nil, errTokenNotGenesis
	}

	tm := &pb.SlpTokenMetadata{
		TokenId:   tokenID[:],
		TokenType: getTokenType(slpMsg.TokenType()),
	}

	// A read of the database that fails is a failure of the slp index, as
	// is a metadata record it cannot read, as opposed to the index holding
	// no metadata for the token.
	var (
		dbTm  *indexers.TokenMetadata
		tmErr error
	)
	err = s.db.View(func(dbTx database.Tx) error {
		dbTm, tmErr = s.slpIndex.GetTokenMetadata(dbTx, entry)
		return tmErr
	})
	if err != nil && (err != tmErr || !indexers.IsTokenNotIndexed(err)) {
		return nil, errSlpIndexFailure{err}
	}
	if err != nil {
		return nil, err
	}

	// Mint baton hash and NFT group id may be nil so we need to check this condition before taking a slice.
	var (
		mintBatonHash []byte
		nftGroupID    []byte
	)
	if dbTm.MintBatonHash != nil {
		mintBatonHash = dbTm.MintBatonHash[:]
	}
	if dbTm.NftGroupID != nil {
		nftGroupID = dbTm.NftGroupID[:]
	}

	switch slpMsg.TokenType() {
	case v1parser.TokenTypeFungible01:
		tm.TypeMetadata = &pb.SlpTokenMetadata_V1Fungible_{
			V1Fungible: &pb.SlpTokenMetadata_V1Fungible{
				TokenTicker:       string(genMsg.Ticker),
				TokenName:         string(genMsg.Name),
				TokenDocumentUrl:  string(genMsg.DocumentURI),
				TokenDocumentHash: genMsg.DocumentHash,
				Decimals:          uint32(genMsg.Decimals),
				MintBatonHash:     mintBatonHash,
				MintBatonVout:     dbTm.MintBatonVout,
			},
		}
	case v1parser.TokenTypeNft1Child41:
		tm.TypeMetadata = &pb.SlpTokenMetadata_V1Nft1Child{
			V1Nft1Child: &pb.SlpTokenMetadata_V1NFT1Child{
				TokenTicker:       string(genMsg.Ticker),
				TokenName:         string(genMsg.Name),
				TokenDocumentUrl:  string(genMsg.DocumentURI),
				TokenDocumentHash: genMsg.DocumentHash,
				GroupId:           nftGroupID,
			},
		}
	case v1parser.TokenTypeNft1Group81:
		tm.TypeMetadata = &pb.SlpTokenMetadata_V1Nft1Group{
			V1Nft1Group: &pb.SlpTokenMetadata_V1NFT1Group{
				TokenTicker:       string(genMsg.Ticker),
				TokenName:         string(genMsg.Name),
				TokenDocumentUrl:  string(genMsg.DocumentURI),
				TokenDocumentHash: genMsg.DocumentHash,
				Decimals:          uint32(genMsg.Decimals),
				MintBatonHash:     mintBatonHash,
				MintBatonVout:     dbTm.MintBatonVout,
			},
		}
	}

	return tm, nil
}

// getDifficultyRatio returns the proof-of-work difficulty as a multiple of the
// minimum difficulty using the passed bits field from the header of a block.
func getDifficultyRatio(bits uint32, params *chaincfg.Params) float64 {
	// The minimum difficulty is the max possible proof-of-work limit bits
	// converted back to a number.  Note this is not the same as the proof of
	// work limit directly because the block difficulty is encoded in a block
	// with the compact form which loses precision.
	max := blockchain.CompactToBig(params.PowLimitBits)
	target := blockchain.CompactToBig(bits)

	difficulty := new(big.Rat).SetFrac(max, target)
	outString := difficulty.FloatString(8)
	diff, err := strconv.ParseFloat(outString, 64)
	if err != nil {
		log.Errorf("Cannot get difficulty: %v", err)
		return 0
	}
	return diff
}

func marshalBlockInfo(block *bchutil.Block, confirmations int32, confirmationsTicks int64, ticks blockchain.BlockTicks, medianTime time.Time, params *chaincfg.Params) *pb.BlockInfo {
	return &pb.BlockInfo{
		Difficulty:         getDifficultyRatio(block.MsgBlock().Header.Bits, params),
		Hash:               block.Hash().CloneBytes(),
		Height:             block.Height(),
		Ticks:              ticks.Ticks,
		Version:            block.MsgBlock().Header.Version,
		Timestamp:          block.MsgBlock().Header.Timestamp.Unix(),
		MerkleRoot:         block.MsgBlock().Header.MerkleRoot.CloneBytes(),
		Nonce:              block.MsgBlock().Header.Nonce,
		Bits:               block.MsgBlock().Header.Bits,
		PreviousBlock:      block.MsgBlock().Header.PrevBlock.CloneBytes(),
		Confirmations:      confirmations,
		ConfirmationsTicks: confirmationsTicks,
		Size:               int32(block.MsgBlock().SerializeSize()),
		MedianTime:         medianTime.Unix(),
		TargetTime:         ticks.Interval,
		NextTargetTime:     ticks.NextInterval,
	}
}

func marshalTransaction(tx *bchutil.Tx, confirmations int32, confirmationsTicks int64, blockHeader *wire.BlockHeader, blockHeight int32, blockTicks int64, s *GrpcServer) *pb.Transaction {
	respTx, _ := marshalTransactionChecked(tx, confirmations, confirmationsTicks, blockHeader, blockHeight, blockTicks, s)
	return respTx
}

// marshalTransactionChecked is marshalTransaction for a call that answers with
// the transactions alone, which fails with the slp index's error rather than
// send a transaction with its slp state unknown.  A stream sends it, as ending
// the stream for it would take more from the client than the transaction's
// slp state.
func marshalTransactionChecked(tx *bchutil.Tx, confirmations int32, confirmationsTicks int64, blockHeader *wire.BlockHeader, blockHeight int32, blockTicks int64, s *GrpcServer) (*pb.Transaction, error) {
	var (
		txid        = tx.Hash()
		slpMsg      v1parser.ParseResult
		params      = s.chainParams
		slpInfo     = &pb.SlpTransactionInfo{ValidityJudgement: pb.SlpTransactionInfo_UNKNOWN_OR_INVALID}
		inputAmount = big.NewInt(0)
		burnFlagSet = make(map[pb.SlpTransactionInfo_BurnFlags]struct{})
	)

	// always try to parse the transaction for slp attributes (even when slpindex is not enabled)
	if isMaybeSlpTransaction(tx.MsgTx()) {
		var err error
		slpMsg, err = v1parser.ParseSLP(tx.MsgTx().TxOut[0].PkScript)
		if err != nil {
			if errors.Is(err, v1parser.ErrUnsupportedSlpVersion) {
				slpInfo.SlpAction = pb.SlpAction_SLP_UNSUPPORTED_VERSION
			} else {
				slpInfo.ParseError = err.Error()
				slpInfo.SlpAction = pb.SlpAction_SLP_PARSE_ERROR
			}
		} else {
			tokenID, err := goslp.GetSlpTokenIDFromMsg(tx.MsgTx(), slpMsg)
			if err != nil {
				log.Criticalf("failed to parse token ID for transaction %v", txid)
			}
			slpInfo.TokenId = tokenID

			switch slpMsg.TokenType() {
			case v1parser.TokenTypeFungible01:
				switch msg := slpMsg.(type) {
				case *v1parser.SlpGenesis:
					slpInfo.SlpAction = pb.SlpAction_SLP_V1_GENESIS
					slpInfo.TxMetadata = &pb.SlpTransactionInfo_V1Genesis{
						V1Genesis: &pb.SlpV1GenesisMetadata{
							Name:          msg.Name,
							Ticker:        msg.Ticker,
							Decimals:      uint32(msg.Decimals),
							DocumentUrl:   msg.DocumentURI,
							DocumentHash:  msg.DocumentHash,
							MintAmount:    msg.Qty,
							MintBatonVout: uint32(msg.MintBatonVout),
						},
					}
				case *v1parser.SlpMint:
					slpInfo.SlpAction = pb.SlpAction_SLP_V1_MINT
					slpInfo.TxMetadata = &pb.SlpTransactionInfo_V1Mint{
						V1Mint: &pb.SlpV1MintMetadata{
							MintAmount:    msg.Qty,
							MintBatonVout: uint32(msg.MintBatonVout),
						},
					}
				case *v1parser.SlpSend:
					slpInfo.SlpAction = pb.SlpAction_SLP_V1_SEND
					slpInfo.TxMetadata = &pb.SlpTransactionInfo_V1Send{
						V1Send: &pb.SlpV1SendMetadata{
							Amounts: msg.Amounts,
						},
					}
				}
			case v1parser.TokenTypeNft1Child41:
				switch msg := slpMsg.(type) {
				case *v1parser.SlpGenesis:
					slpInfo.SlpAction = pb.SlpAction_SLP_V1_NFT1_UNIQUE_CHILD_GENESIS
					slpInfo.TxMetadata = &pb.SlpTransactionInfo_V1Nft1ChildGenesis{
						V1Nft1ChildGenesis: &pb.SlpV1Nft1ChildGenesisMetadata{
							Name:         msg.Name,
							Ticker:       msg.Ticker,
							Decimals:     uint32(msg.Decimals),
							DocumentUrl:  msg.DocumentURI,
							DocumentHash: msg.DocumentHash,
							GroupTokenId: nil, // NOTE: this is populated below at the validity check
						},
					}
				case *v1parser.SlpSend:
					slpInfo.SlpAction = pb.SlpAction_SLP_V1_NFT1_UNIQUE_CHILD_SEND
					slpInfo.TxMetadata = &pb.SlpTransactionInfo_V1Nft1ChildSend{
						V1Nft1ChildSend: &pb.SlpV1Nft1ChildSendMetadata{
							GroupTokenId: nil, // NOTE: this is populated below at the validity check
						},
					}
				}
			case v1parser.TokenTypeNft1Group81:
				switch msg := slpMsg.(type) {
				case *v1parser.SlpGenesis:
					slpInfo.SlpAction = pb.SlpAction_SLP_V1_NFT1_GROUP_GENESIS
					slpInfo.TxMetadata = &pb.SlpTransactionInfo_V1Genesis{
						V1Genesis: &pb.SlpV1GenesisMetadata{
							Name:          msg.Name,
							Ticker:        msg.Ticker,
							Decimals:      uint32(msg.Decimals),
							DocumentUrl:   msg.DocumentURI,
							DocumentHash:  msg.DocumentHash,
							MintAmount:    msg.Qty,
							MintBatonVout: uint32(msg.MintBatonVout),
						},
					}
				case *v1parser.SlpMint:
					slpInfo.SlpAction = pb.SlpAction_SLP_V1_NFT1_GROUP_MINT
					slpInfo.TxMetadata = &pb.SlpTransactionInfo_V1Mint{
						V1Mint: &pb.SlpV1MintMetadata{
							MintAmount:    msg.Qty,
							MintBatonVout: uint32(msg.MintBatonVout),
						},
					}
				case *v1parser.SlpSend:
					slpInfo.SlpAction = pb.SlpAction_SLP_V1_NFT1_GROUP_SEND
					slpInfo.TxMetadata = &pb.SlpTransactionInfo_V1Send{
						V1Send: &pb.SlpV1SendMetadata{
							Amounts: msg.Amounts,
						},
					}
				}
			default:
				slpInfo.SlpAction = pb.SlpAction_SLP_UNSUPPORTED_VERSION
			}
		}
	} else {
		slpInfo.SlpAction = pb.SlpAction_NON_SLP
	}

	// check slp validity
	var indexErr error
	if s.slpIndex != nil {
		var groupErr error
		err := s.db.View(func(dbTx database.Tx) error {
			entry, err := s.slpIndex.GetSlpIndexEntry(dbTx, txid)
			if err != nil {
				return err
			}
			slpInfo.ValidityJudgement = pb.SlpTransactionInfo_VALID

			// for nft children we populate the group token ID property in TxMetadata
			if entry.SlpVersionType == v1parser.TokenTypeNft1Child41 {
				// A SEND of zero tokens is valid whatever token ID it
				// names, so the token of an NFT1 child SEND may have no
				// GENESIS, and no group.
				logMissing := log.Criticalf
				if _, ok := slpMsg.(*v1parser.SlpSend); ok {
					logMissing = log.Debugf
				}
				// A metadata record the index cannot read is a
				// failure of the index, as opposed to a token it
				// holds no metadata for.
				tm, err := s.slpIndex.GetTokenMetadata(dbTx, entry)
				if err != nil && !indexers.IsTokenNotIndexed(err) {
					return err
				}
				if err != nil {
					msg := fmt.Sprintf("missing group id metadata for nft child txid %v, tokenId: %v, tokenIdHash: %v, %v", txid, entry.TokenID, hex.EncodeToString(entry.TokenIDHash[:]), err)
					logMissing("%s", msg)
					groupErr = errors.New(msg)
					return groupErr
				}
				if tm.NftGroupID != nil {
					if t, ok := slpInfo.TxMetadata.(*pb.SlpTransactionInfo_V1Nft1ChildGenesis); ok {
						t.V1Nft1ChildGenesis.GroupTokenId = tm.NftGroupID[:]
					} else if t, ok := slpInfo.TxMetadata.(*pb.SlpTransactionInfo_V1Nft1ChildSend); ok {
						t.V1Nft1ChildSend.GroupTokenId = tm.NftGroupID[:]
					} else {
						log.Criticalf("slpInfo has wrong TxMetadata type for nft child %v", txid)
					}
				} else {
					logMissing("missing group id in token metadata for nft child %v", txid)
				}
			}

			return nil
		})
		switch {
		case err == nil:
		case indexers.IsSlpEntryNotFound(err):
			log.Debugf("slp entry does not exist for %v", txid)
		case err == groupErr:
			log.Debug(err)
		default:
			indexErr = err
		}
	}

	respTx := &pb.Transaction{
		Hash:               txid.CloneBytes(),
		Confirmations:      confirmations,
		ConfirmationsTicks: confirmationsTicks,
		Version:            tx.MsgTx().Version,
		Size:               int32(tx.MsgTx().SerializeSize()),
		LockTime:           tx.MsgTx().LockTime,
		SlpTransactionInfo: slpInfo,
	}

	if blockHeader != nil {
		blockHash := blockHeader.BlockHash()
		respTx.Timestamp = blockHeader.Timestamp.Unix()
		respTx.BlockHash = blockHash.CloneBytes()
		respTx.BlockHeight = blockHeight
		respTx.BlockTicks = blockTicks
	}

	// loop through all inputs
	for i, input := range tx.MsgTx().TxIn {

		inputToken, err := s.getSlpToken(&input.PreviousOutPoint.Hash, input.PreviousOutPoint.Index, nil)
		if _, ok := err.(errSlpIndexFailure); ok {
			indexErr = err
		} else if err != nil {
			log.Debugf("error: %v (input %v:%s)", err, input.PreviousOutPoint.Hash, fmt.Sprint(input.PreviousOutPoint.Index))
		}

		in := &pb.Transaction_Input{
			Index:           uint32(i),
			SignatureScript: input.SignatureScript,
			Sequence:        input.Sequence,
			Outpoint: &pb.Transaction_Input_Outpoint{
				Index: input.PreviousOutPoint.Index,
				Hash:  input.PreviousOutPoint.Hash.CloneBytes(),
			},
			SlpToken: inputToken,
		}

		respTx.Inputs = append(respTx.Inputs, in)

		// add burn labels for destroyed slp inputs caused by wrong tokenID or invalid slp message
		//
		// NOTE: We do not add burn labels to 0 value slp inputs.
		if inputToken != nil && (inputToken.Amount > 0 || inputToken.IsMintBaton) {
			if slpInfo.ValidityJudgement == pb.SlpTransactionInfo_VALID {
				if !bytes.Equal(slpInfo.TokenId, inputToken.TokenId) || getTokenType(slpMsg.TokenType()) != inputToken.TokenType {
					burnFlagSet[pb.SlpTransactionInfo_BURNED_INPUTS_OTHER_TOKEN] = struct{}{}
				} else {
					inputAmount.Add(inputAmount, new(big.Int).SetUint64(inputToken.Amount))
				}
			} else if slpMsg == nil {
				burnFlagSet[pb.SlpTransactionInfo_BURNED_INPUTS_BAD_OPRETURN] = struct{}{}
			}
		}
	}

	// loop through outputs
	for i, output := range tx.MsgTx().TxOut {

		outputToken, err := s.getSlpToken(tx.Hash(), uint32(i), output.PkScript)
		if _, ok := err.(errSlpIndexFailure); ok {
			indexErr = err
		} else if err != nil {
			log.Debugf("no token stored for %v index: %v", txid, uint32(i))
		}

		out := &pb.Transaction_Output{
			Value:        output.Value,
			Index:        uint32(i),
			PubkeyScript: output.PkScript,
			SlpToken:     outputToken,
		}
		if !output.TokenData.IsEmpty() {
			out.CashToken = getPbCashTokenDataFromTokenData(output.TokenData)
		}

		out.ScriptClass = txscript.ScriptTypeName(output.PkScript)
		if out.ScriptClass == txscript.NullDataTy.String() {
			out.ScriptClass = "datacarrier"
		}
		_, addrs, _, err := txscript.ExtractPkScriptAddrs(output.PkScript, params)
		if err == nil && len(addrs) > 0 {
			out.Address = addrs[0].String()
		}
		disassm, err := txscript.DisasmString(output.PkScript)
		if err == nil {
			out.DisassembledScript = disassm
		}
		respTx.Outputs = append(respTx.Outputs, out)
	}

	// A failure of the slp index leaves the transaction's slp state unknown
	// rather than judged.  The proto has no value for unknown alone, so it
	// is UNKNOWN_OR_INVALID, without burn flags, which would claim tokens
	// burned, and without tokens on the inputs and outputs, which the index
	// could not all tell.
	if indexErr != nil {
		log.Errorf("Failed to load the slp data of transaction %v: %v", txid, indexErr)
		slpInfo.ValidityJudgement = pb.SlpTransactionInfo_UNKNOWN_OR_INVALID
		for _, in := range respTx.Inputs {
			in.SlpToken = nil
		}
		for _, out := range respTx.Outputs {
			out.SlpToken = nil
		}
		return respTx, indexErr
	}

	// label slp burns caused by missing bch outputs, or input amt > output amt
	//
	// NOTE: For the sake of simplicity, the BURNED_OUTPUTS_MISSING_BCH_VOUT flag will be set even
	// when the slp output burned is a 0 token amount.
	if s.slpIndex != nil {
		if slpInfo.ValidityJudgement == pb.SlpTransactionInfo_VALID {
			switch t := slpMsg.(type) {
			case *v1parser.SlpSend:
				if len(t.Amounts) > len(tx.MsgTx().TxOut)-1 {
					burnFlagSet[pb.SlpTransactionInfo_BURNED_OUTPUTS_MISSING_BCH_VOUT] = struct{}{}
				}
				outputAmount := big.NewInt(0)
				for _, amt := range t.Amounts {
					outputAmount.Add(outputAmount, new(big.Int).SetUint64(amt))
				}
				if inputAmount.Cmp(outputAmount) > 0 {
					burnFlagSet[pb.SlpTransactionInfo_BURNED_INPUTS_GREATER_THAN_OUTPUTS] = struct{}{}
				}
			case *v1parser.SlpGenesis:
				if t.MintBatonVout > len(tx.MsgTx().TxOut)-1 {
					burnFlagSet[pb.SlpTransactionInfo_BURNED_OUTPUTS_MISSING_BCH_VOUT] = struct{}{}
				}
			case *v1parser.SlpMint:
				if t.MintBatonVout > len(tx.MsgTx().TxOut)-1 {
					burnFlagSet[pb.SlpTransactionInfo_BURNED_OUTPUTS_MISSING_BCH_VOUT] = struct{}{}
				}
			}
		} else if slpMsg != nil {
			switch t := slpMsg.(type) {
			case *v1parser.SlpSend:
				if len(t.Amounts) > len(tx.MsgTx().TxOut)-1 {
					burnFlagSet[pb.SlpTransactionInfo_BURNED_OUTPUTS_MISSING_BCH_VOUT] = struct{}{}
				}
				outputAmount := big.NewInt(0)
				for _, amt := range t.Amounts {
					outputAmount.Add(outputAmount, new(big.Int).SetUint64(amt))
				}
				if inputAmount.Cmp(outputAmount) < 0 {
					burnFlagSet[pb.SlpTransactionInfo_BURNED_INPUTS_OUTPUTS_TOO_HIGH] = struct{}{}
				}
			}
		} else if isMaybeSlpTransaction(tx.MsgTx()) && inputAmount.Cmp(big.NewInt(0)) > 0 {
			burnFlagSet[pb.SlpTransactionInfo_BURNED_INPUTS_BAD_OPRETURN] = struct{}{}
		}

		// marshal the burn flags seen in this transaction
		for flag := range burnFlagSet {
			slpInfo.BurnFlags = append(slpInfo.BurnFlags, flag)
		}
	}

	return respTx, nil
}

// setInputMetadataFromView will set the value, previous script, and address for each input in the mempool transaction
// from blockchain data adjusted upon the contents of the transaction pool.
// Used when no s.txIndex is available
func (s *GrpcServer) setInputMetadataFromView(respTx *pb.Transaction, txDesc *rpcEventTxAccepted, view *blockchain.UtxoViewpoint) {
	for i, in := range txDesc.Tx.MsgTx().TxIn {
		stxo := view.LookupEntry(in.PreviousOutPoint)
		if stxo != nil {
			tokenData := stxo.TokenData()
			if !tokenData.IsEmpty() {
				respTx.Inputs[i].CashToken = getPbCashTokenDataFromTokenData(tokenData)
			}

			respTx.Inputs[i].Value = stxo.Amount()
			respTx.Inputs[i].PreviousScript = stxo.PkScript()

			_, addrs, _, err := txscript.ExtractPkScriptAddrs(stxo.PkScript(), s.chainParams)
			if err == nil && len(addrs) > 0 {
				respTx.Inputs[i].Address = addrs[0].String()
				s.setInputSlpTokenAddress(respTx.Inputs[i], addrs[0])
			}
		}
	}
}

// toCashAddress returns the passed address in the cash address format that
// the address index lookups and output matching expect.  Legacy, P2SH32 and
// pubkey addresses are rebuilt from their hash since the slp converter does
// not handle them.
func toCashAddress(addr bchutil.Address, params *chaincfg.Params) (bchutil.Address, error) {
	switch a := addr.(type) {
	case *bchutil.LegacyAddressPubKeyHash:
		if !a.IsForNet(params) {
			return nil, errors.New("address is for another network")
		}
		return bchutil.NewAddressPubKeyHash(a.Hash160()[:], params)

	case *bchutil.LegacyAddressScriptHash:
		if !a.IsForNet(params) {
			return nil, errors.New("address is for another network")
		}
		return bchutil.NewAddressScriptHashFromHash(a.Hash160()[:], params)

	case *bchutil.AddressScriptHash32:
		return bchutil.NewAddressScriptHash32FromHash(a.Hash256()[:], params)

	case *bchutil.AddressPubKey:
		// The address index files pay to pubkey outputs under the
		// P2PKH address of the key.
		return bchutil.NewAddressPubKeyHash(a.AddressPubKeyHash().Hash160()[:], params)
	}
	return bchutil.ConvertSlpToCashAddress(addr, params)
}

// setInputSlpTokenAddress is used to apply the SlpToken.Aaddress to a transaction input
func (s *GrpcServer) setInputSlpTokenAddress(input *pb.Transaction_Input, addr bchutil.Address) {
	if s.slpIndex != nil && input.SlpToken != nil {
		slpAddr, err := bchutil.ConvertCashToSlpAddress(addr, s.chainParams)
		if err != nil {
			log.Debugf("could not convert address %s: %v", addr.String(), err)
		} else {
			input.SlpToken.Address = slpAddr.String()
		}
	}
}

// getTokenType is a helper used to map token type int to pb enum type
func getTokenType(t v1parser.TokenType) pb.SlpTokenType {
	switch t {
	case v1parser.TokenTypeFungible01:
		return pb.SlpTokenType_V1_FUNGIBLE
	case v1parser.TokenTypeNft1Group81:
		return pb.SlpTokenType_V1_NFT1_GROUP
	case v1parser.TokenTypeNft1Child41:
		return pb.SlpTokenType_V1_NFT1_CHILD
	default:
		return pb.SlpTokenType_VERSION_NOT_SET
	}
}

func getPbCashTokenDataFormPkScriptIfExists(fullBytes []byte) ([]byte, *pb.CashToken, error) {
	tokenData := wire.TokenData{}
	pk, err := tokenData.SeparateTokenDataFromPKScriptIfExists(fullBytes, 0)
	if err != nil || pk == nil {
		return fullBytes, nil, err
	}

	if !tokenData.IsEmpty() {
		cashToken := &pb.CashToken{
			CategoryId: tokenData.CategoryID[:],
			Amount:     tokenData.Amount,
			Commitment: tokenData.Commitment,
			Bitfield:   []byte{tokenData.BitField},
		}
		return pk, cashToken, nil
	}
	return fullBytes, nil, nil

}

func getPbCashTokenDataFromTokenData(tokenData wire.TokenData) *pb.CashToken {
	cashTokens := &pb.CashToken{
		CategoryId: tokenData.CategoryID[:],
		Amount:     tokenData.Amount,
		Commitment: tokenData.Commitment,
		Bitfield:   []byte{tokenData.BitField},
	}
	return cashTokens
}

// queueHandler manages a queue of empty interfaces, reading from in and
// sending the oldest unsent to out.  This handler stops when either of the
// in, quit or unsubscribe channels are closed, or when more than maxQueue
// items are waiting if maxQueue is not 0, and closes out before returning,
// without waiting to send any variables still remaining in the queue.  It
// returns false when it stopped because the queue was full.
func queueHandler(in <-chan interface{}, out chan<- interface{}, quit, unsubscribe <-chan struct{}, maxQueue int) bool {
	defer close(out)

	var q []interface{}
	var dequeue chan<- interface{}
	skipQueue := out
	var next interface{}
	for {
		select {
		case n, ok := <-in:
			if !ok {
				// Sender closed input channel.
				return true
			}

			// Either send to out immediately if skipQueue is
			// non-nil (queue is empty) and reader is ready,
			// or append to the queue and send later.
			select {
			case skipQueue <- n:
			default:
				if maxQueue > 0 && len(q) >= maxQueue {
					return false
				}
				q = append(q, n)
				dequeue = out
				skipQueue = nil
				next = q[0]
			}

		case dequeue <- next:
			q[0] = nil // avoid leak
			q = q[1:]
			if len(q) == 0 {
				q = nil
				dequeue = nil
				skipQueue = out
			} else {
				next = q[0]
			}

		case <-unsubscribe:
			return true

		case <-quit:
			return true
		}
	}
}
