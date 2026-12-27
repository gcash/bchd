// Copyright (c) 2013-2017 The btcsuite developers
// Copyright (c) 2015-2018 The Decred developers
// Use of this source code is governed by an ISC
// license that can be found in the LICENSE file.

package main

import (
	"bytes"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gcash/bchd/bchrpc"

	"github.com/gcash/bchutil/gcs/builder"

	"github.com/gcash/bchd/addrmgr"
	"github.com/gcash/bchd/blockchain"
	"github.com/gcash/bchd/blockchain/indexers"
	"github.com/gcash/bchd/chaincfg"
	"github.com/gcash/bchd/chaincfg/chainhash"
	"github.com/gcash/bchd/connmgr"
	"github.com/gcash/bchd/database"
	"github.com/gcash/bchd/internal/utxoscan"
	"github.com/gcash/bchd/mempool"
	"github.com/gcash/bchd/mining"
	"github.com/gcash/bchd/mining/cpuminer"
	"github.com/gcash/bchd/netsync"
	"github.com/gcash/bchd/peer"
	"github.com/gcash/bchd/txscript"
	"github.com/gcash/bchd/version"
	"github.com/gcash/bchd/wire"
	"github.com/gcash/bchutil"
	"github.com/gcash/bchutil/bloom"
)

const (
	// defaultServices describes the default services that are supported by
	// the server.
	defaultServices = wire.SFNodeNetwork | wire.SFNodeBloom |
		wire.SFNodeCF | wire.SFNodeBitcoinCash | wire.SFNodeSHV

	// defaultRequiredServices describes the default services that are
	// required to be supported by outbound peers.
	defaultRequiredServices = wire.SFNodeNetwork

	// connectionRetryInterval is the base amount of time to wait in between
	// retries when connecting to persistent peers.  It is adjusted by the
	// number of retries such that there is a retry backoff.
	connectionRetryInterval = time.Second * 5

	// maxDirectRelayPeers specifies the maximum number of direct relay
	// peers. As part of the compact block protocol (BIP0152) we can tell
	// a remote peer to send us a block directly without first sending an
	// inv message. This is a faster relay but we may use more bandwidth
	// than necessary. For this reason we cap the number of peers we
	// allow to send us blocks directly at three.
	maxDirectRelayPeers = 3

	// maxCmpctBlocksInFlight is the number of compact blocks from one peer
	// that are reconstructed at a time.  It bounds the memory a peer can
	// make the compact blocks waiting for its transactions hold.
	maxCmpctBlocksInFlight = 2

	// maxCmpctBlockDepth is how far below the tip a block may be for a
	// getdata for its compact block to be answered with one.  A peer asking
	// for an older block gets the full block, as it is almost certain to
	// have no memory pool to match a compact block against.  It is BCHN's
	// MAX_CMPCTBLOCK_DEPTH.
	maxCmpctBlockDepth = 5
)

var (
	// cmpctTxnsTimeout is how long a compact block waits for the missing
	// transactions it asked the peer for.
	cmpctTxnsTimeout = 30 * time.Second

	// cmpctTxnsTimeoutHook, when set, is called when a compact block's wait
	// for transactions times out, before the wait ends.  It is for tests.
	cmpctTxnsTimeoutHook func()

	// banSweepInterval is how often the bans that ended are forgotten.  It
	// is how often BCHN sweeps its ban list (DUMP_BANS_INTERVAL).
	banSweepInterval = 15 * time.Minute

	// rebroadcastDelay is how long after start the first round of
	// rebroadcasts comes, and each later round comes at random within
	// rebroadcastInterval of the one before.
	rebroadcastDelay    = 5 * time.Minute
	rebroadcastInterval = 30 * time.Minute

	// userAgentName is the user agent name and is used to help identify
	// ourselves to other bitcoin peers.
	userAgentName = "/bchd"

	// userAgentVersion is the user agent version and is used to help
	// identify ourselves to other bitcoin peers.
	userAgentVersion = fmt.Sprintf("%d.%d.%d", version.AppMajor, version.AppMinor, version.AppPatch)
)

// addrMe specifies the server address to send peers.
var addrMe *wire.NetAddress

// zeroHash is the zero value hash (all zeros).  It is defined as a convenience.
//
//nolint:unused // retained for future callers
var zeroHash chainhash.Hash

// onionAddr implements the net.Addr interface and represents a tor address.
type onionAddr struct {
	addr string
}

// String returns the onion address.
//
// This is part of the net.Addr interface.
func (oa *onionAddr) String() string {
	return oa.addr
}

// Network returns "onion".
//
// This is part of the net.Addr interface.
func (oa *onionAddr) Network() string {
	return "onion"
}

// Ensure onionAddr implements the net.Addr interface.
var _ net.Addr = (*onionAddr)(nil)

// simpleAddr implements the net.Addr interface with two struct fields
type simpleAddr struct {
	net, addr string
}

// String returns the address.
//
// This is part of the net.Addr interface.
func (a simpleAddr) String() string {
	return a.addr
}

// Network returns the network.
//
// This is part of the net.Addr interface.
func (a simpleAddr) Network() string {
	return a.net
}

// Ensure simpleAddr implements the net.Addr interface.
var _ net.Addr = simpleAddr{}

// broadcastMsg provides the ability to house a bitcoin message to be broadcast
// to all connected peers except specified excluded peers.
type broadcastMsg struct {
	message      wire.Message
	excludePeers []*serverPeer
}

// broadcastInventoryAdd is a type used to declare that the InvVect it contains
// needs to be added to the rebroadcast map
type broadcastInventoryAdd relayMsg

// broadcastInventoryDel is a type used to declare that the InvVect it contains
// needs to be removed from the rebroadcast map
type broadcastInventoryDel *wire.InvVect

// relayMsg packages an inventory vector along with the newly discovered
// inventory so the relay has access to that information.
type relayMsg struct {
	invVect *wire.InvVect
	data    interface{}
}

// updatePeerHeightsMsg is a message sent from the blockmanager to the server
// after a new block has been accepted. The purpose of the message is to update
// the heights of peers that were known to announce the block before we
// connected it to the main chain or recognized it as an orphan. With these
// updates, peer heights will be kept up to date, allowing for fresh data when
// selecting sync peer candidacy.
type updatePeerHeightsMsg struct {
	newHash    *chainhash.Hash
	newHeight  int32
	originPeer *peer.Peer
}

// maybeAddDirectRelayPeerMsg holds a response chan which returns whether or
// not the peer was added to the peerstate directRelayPeers map. This will be
// true if we have less than maxDirectRelayPeers.
type maybeAddDirectRelayPeerMsg struct {
	response chan bool
	peer     *serverPeer
}

// banListFilename is the file in the data directory that keeps manual bans.
const banListFilename = "banlist.json"

// peerState maintains state of inbound, persistent, outbound peers as well
// as outbound groups.
type peerState struct {
	inboundPeers     map[int32]*serverPeer
	outboundPeers    map[int32]*serverPeer
	persistentPeers  map[int32]*serverPeer
	directRelayPeers map[int32]*serverPeer
	outboundGroups   map[string]int
	connectionCount  map[string]int
}

// Count returns the count of all known peers.
func (ps *peerState) Count() int {
	return len(ps.inboundPeers) + len(ps.outboundPeers) +
		len(ps.persistentPeers)
}

// CountLimited returns the count of the known peers that --maxpeers limits:
// the inbound and the non-persistent outbound peers.  Persistent peers, which
// the user asked for, come on top, as BCHN's added and manual connections do.
func (ps *peerState) CountLimited() int {
	return len(ps.inboundPeers) + len(ps.outboundPeers)
}

// CountIP returns the count of all peers matching the IP.
func (ps *peerState) CountIP(host string) int {
	return ps.connectionCount[host]
}

// removeIP lowers the count of peers matching the IP of a peer that is no
// longer known, unless it is persistent, as those are not counted.  A host
// whose count reaches zero is forgotten.
func (ps *peerState) removeIP(sp *serverPeer) {
	host, _, err := net.SplitHostPort(sp.Addr())
	if err != nil || sp.persistent {
		return
	}
	ps.connectionCount[host]--
	if ps.connectionCount[host] <= 0 {
		delete(ps.connectionCount, host)
	}
}

// forAllOutboundPeers is a helper function that runs closure on all outbound
// peers known to peerState.
func (ps *peerState) forAllOutboundPeers(closure func(sp *serverPeer)) {
	for _, e := range ps.outboundPeers {
		closure(e)
	}
	for _, e := range ps.persistentPeers {
		closure(e)
	}
}

// forAllPeers is a helper function that runs closure on all peers known to
// peerState.
func (ps *peerState) forAllPeers(closure func(sp *serverPeer)) {
	for _, e := range ps.inboundPeers {
		closure(e)
	}
	ps.forAllOutboundPeers(closure)
}

// cfHeaderKV is a tuple of a filter header and its associated block hash. The
// struct is used to cache cfcheckpt responses.
type cfHeaderKV struct {
	blockHash    chainhash.Hash
	filterHeader chainhash.Hash
}

// server provides a bitcoin server for handling communications to and from
// bitcoin peers.
type server struct {
	// The following variables must only be used atomically.
	// Putting the uint64s first makes them 64-bit aligned for 32-bit systems.
	bytesReceived uint64 // Total bytes received from all peers since start.
	bytesSent     uint64 // Total bytes sent by all peers since start.
	started       int32
	shutdown      int32
	shutdownSched int32
	startupTime   int64

	chainParams             *chaincfg.Params
	addrManager             *addrmgr.AddrManager
	connManager             *connmgr.ConnManager
	sigCache                *txscript.SigCache
	hashCache               *txscript.HashCache
	rpcServer               *rpcServer
	gRPCServer              *bchrpc.GrpcServer
	syncManager             *netsync.SyncManager
	chain                   *blockchain.BlockChain
	txMemPool               *mempool.TxPool
	cpuMiner                *cpuminer.CPUMiner
	modifyRebroadcastInv    chan interface{}
	newPeers                chan *serverPeer
	donePeers               chan *serverPeer
	banPeers                chan *serverPeer
	maybeAddDirectRelayPeer chan *maybeAddDirectRelayPeerMsg
	query                   chan interface{}
	relayInv                chan relayMsg
	relayCmpctBlock         chan *wire.MsgCmpctBlock
	broadcast               chan broadcastMsg
	peerHeightsUpdate       chan updatePeerHeightsMsg
	wg                      sync.WaitGroup
	quit                    chan struct{}
	nat                     NAT
	db                      database.DB
	timeSource              blockchain.MedianTimeSource
	services                wire.ServiceFlag

	// recentBlock is the block announced most recently, from which
	// getblocktxns requests are answered.  processingBlocks holds, for each
	// block relayed before it was processed, a channel that is closed once
	// it has been.
	recentBlockMtx   sync.Mutex
	recentBlock      *wire.MsgBlock
	recentBlockHash  chainhash.Hash
	processingBlocks map[chainhash.Hash]chan struct{}

	// The following fields are used for optional indexes.  They will be nil
	// if the associated index is not enabled.  These fields are set during
	// initial creation of the server and never changed afterwards, so they
	// do not need to be protected for concurrent access.
	txIndex   *indexers.TxIndex
	addrIndex *indexers.AddrIndex
	cfIndex   *indexers.CfIndex
	slpIndex  *indexers.SlpIndex
	shvIndex  *shvIndex
	bcmrIndex *indexers.BcmrIndex

	// scriptFilterIndex serves the script filter type, beside cfIndex.
	scriptFilterIndex *indexers.ScriptFilterIndex

	// rpaFilterIndex serves the input prefix filter type.
	rpaFilterIndex *indexers.RPAFilterIndex

	// The fee estimator keeps track of how long transactions are left in
	// the mempool before they are mined into blocks.
	feeEstimator *mempool.FeeEstimator

	// cfCheckptCaches stores a cached slice of filter headers for cfcheckpt
	// messages for each filter type.
	cfCheckptCaches    map[wire.FilterType][]cfHeaderKV
	cfCheckptCachesMtx sync.RWMutex

	// mempoolFilterBytes caches the regular filter of the mempool that
	// getcfmempool serves, as built when the mempool's change count was
	// mempoolFilterChanges.  mempoolFilterMtx guards both, and is held
	// while the filter is built, so that peers asking at once share one
	// build.  Each filter type has a mutex of its own, so that building
	// one doesn't hold up requests for the others.
	mempoolFilterBytes   []byte
	mempoolFilterChanges uint64
	mempoolFilterMtx     sync.Mutex

	// mempoolRPAFilterBytes caches the input prefix filter (type 2) of the
	// mempool that getcfmempool serves, as built when the mempool's change
	// count was mempoolRPAFilterChanges.  Guarded by mempoolRPAFilterMtx.
	mempoolRPAFilterBytes   []byte
	mempoolRPAFilterChanges uint64
	mempoolRPAFilterMtx     sync.Mutex

	// scriptLeaves keeps the leaves of the block last asked about, so a
	// peer that settles a disagreement over that block's script filter
	// does not make every proof read the block and its spend journal
	// again. A request for another block builds without waiting on the
	// one already in flight.
	scriptLeaves *scriptLeavesCache

	// mempoolScriptFilterBytes caches the script filter of the mempool the
	// way mempoolFilterBytes does its regular filter, guarded by
	// mempoolScriptFilterMtx.  Its build looks up the outputs every
	// mempool transaction spends.
	mempoolScriptFilterBytes   []byte
	mempoolScriptFilterChanges uint64
	mempoolScriptFilterMtx     sync.Mutex

	// mpFilters builds and serves the script filters of the transactions
	// admitted to the mempool in each short interval. It is nil when
	// script filters are off.
	mpFilters *mpFilters

	// mpFilterTxs queues the transactions the mempool admitted for
	// mpFilterTxHandler, which looks up the outputs they spend and puts
	// them in the open interval of mpFilters, so that the lookups are not
	// done where the transactions are relayed.  It is nil when mpFilters
	// is.
	mpFilterTxs chan []*mempool.TxDesc

	// agentBlacklist is a list of blacklisted substrings by which to filter
	// user agents.
	agentBlacklist []string

	// agentWhitelist is a list of whitelisted user agent substrings, no
	// whitelisting will be applied if the list is empty or nil.
	agentWhitelist []string

	// The following fields apply connection limits to inbound connections
	// when they are accepted.  They count each admitted inbound connection
	// until it disconnects, including connections still in the handshake,
	// and are protected by inboundMtx.
	inboundMtx   sync.Mutex
	inboundHosts map[string]int
	inboundTotal int

	// bans holds the banned hosts and subnets.
	bans *banList
}

// serverPeer extends the peer to maintain state shared by the server and
// the blockmanager.
type serverPeer struct {
	// The following variables must only be used atomically
	feeFilter int64

	*peer.Peer

	connReq               *connmgr.ConnReq
	server                *server
	persistent            bool
	continueHash          *chainhash.Hash
	relayMtx              sync.Mutex
	processBlockMtx       sync.Mutex
	disableRelayTx        bool
	supportsCompactBlocks bool
	cbMtx                 sync.RWMutex
	sentAddrs             bool
	isWhitelisted         bool
	releaseInbound        func()
	filter                *bloom.Filter
	addrMtx               sync.RWMutex
	knownAddresses        *knownAddrSet
	banScore              connmgr.DynamicBanScore
	quit                  chan struct{}
	// The following chans are used to sync blockmanager and server.
	txProcessed    chan struct{}
	blockProcessed chan struct{}

	// cmpctWaiters maps the hash of each compact block waiting for
	// missing transactions from the peer to the channel its reply is
	// sent on.
	cmpctWaiters    map[chainhash.Hash]chan wire.Message
	cmpctWaitersMtx sync.Mutex

	// cmpctInFlight holds a token for each compact block from the peer
	// being reconstructed.
	cmpctInFlight chan struct{}

	// blockFromPeer is the last block the peer announced or sent, and
	// headerToPeer the last block whose header this node announced to it
	// or sent it in answer to getheaders: the peer has the headers of
	// both, as of a peer's best known block and the best header sent to
	// it in BCHN (net_processing.cpp:629-640).
	knownBlocksMtx sync.Mutex
	blockFromPeer  *chainhash.Hash
	headerToPeer   *chainhash.Hash
}

// gotBlockFrom records that the peer announced or sent the block.
func (sp *serverPeer) gotBlockFrom(hash *chainhash.Hash) {
	h := *hash
	sp.knownBlocksMtx.Lock()
	sp.blockFromPeer = &h
	sp.knownBlocksMtx.Unlock()
}

// sentHeaderTo records that this node announced the block to the peer with
// its header, or sent the header in answer to getheaders.
func (sp *serverPeer) sentHeaderTo(hash *chainhash.Hash) {
	h := *hash
	sp.knownBlocksMtx.Lock()
	sp.headerToPeer = &h
	sp.knownBlocksMtx.Unlock()
}

// knowsBlock returns whether the peer is known to have the block's header: it
// announced or sent the block last, or this node sent it the block's header
// last.
func (sp *serverPeer) knowsBlock(hash *chainhash.Hash) bool {
	sp.knownBlocksMtx.Lock()
	defer sp.knownBlocksMtx.Unlock()
	return sp.blockFromPeer != nil && *sp.blockFromPeer == *hash ||
		sp.headerToPeer != nil && *sp.headerToPeer == *hash
}

// newServerPeer returns a new serverPeer instance. The peer needs to be set by
// the caller.
func newServerPeer(s *server, isPersistent bool) *serverPeer {
	return &serverPeer{
		server:         s,
		persistent:     isPersistent,
		filter:         bloom.LoadFilter(nil),
		knownAddresses: newKnownAddrSet(maxKnownAddrsPerPeer),
		quit:           make(chan struct{}),
		txProcessed:    make(chan struct{}, 1),
		blockProcessed: make(chan struct{}, 1),
		cmpctWaiters:   make(map[chainhash.Hash]chan wire.Message),
		cmpctInFlight:  make(chan struct{}, maxCmpctBlocksInFlight),
	}
}

// newestBlock returns the current best block hash and height using the format
// required by the configuration for the peer package.
func (sp *serverPeer) newestBlock() (*chainhash.Hash, int32, error) {
	best := sp.server.chain.BestSnapshot()
	return &best.Hash, best.Height, nil
}

// addKnownAddresses adds the given addresses to the set of known addresses to
// the peer to prevent sending duplicate addresses.
func (sp *serverPeer) addKnownAddresses(addresses []*wire.NetAddressV2) {
	sp.addrMtx.Lock()
	defer sp.addrMtx.Unlock()
	for _, na := range addresses {
		sp.knownAddresses.add(addrmgr.NetAddressKey(na))
	}
}

// addressKnown true if the given address is already known to the peer.
// It is safe for concurrent access.
func (sp *serverPeer) addressKnown(na *wire.NetAddressV2) bool {
	sp.addrMtx.RLock()
	defer sp.addrMtx.RUnlock()
	return sp.knownAddresses.has(addrmgr.NetAddressKey(na))
}

// setDisableRelayTx toggles relaying of transactions for the given peer.
// It is safe for concurrent access.
func (sp *serverPeer) setDisableRelayTx(disable bool) {
	sp.relayMtx.Lock()
	sp.disableRelayTx = disable
	sp.relayMtx.Unlock()
}

// setSupportsCompactBlocks marks the peer as compact blocks compatible.
// It is safe for concurrent access.
func (sp *serverPeer) setSupportsCompactBlocks(supports bool) {
	sp.cbMtx.Lock()
	sp.supportsCompactBlocks = supports
	sp.cbMtx.Unlock()
}

// compactBlocksSupported returns if compact block is supported for this peer.
// It is safe for concurrent access.
func (sp *serverPeer) compactBlocksSupported() bool {
	sp.cbMtx.Lock()
	isSupported := sp.supportsCompactBlocks
	sp.cbMtx.Unlock()

	return isSupported
}

// relayTxDisabled returns whether or not relaying of transactions for the given
// peer is disabled.
// It is safe for concurrent access.
func (sp *serverPeer) relayTxDisabled() bool {
	sp.relayMtx.Lock()
	isDisabled := sp.disableRelayTx
	sp.relayMtx.Unlock()

	return isDisabled
}

// pushAddrMsg sends an addrv2 message to a peer that asked for one with
// sendaddrv2 and an addr message to other peers, using the provided addresses.
// Addresses that don't fit in an addr message are skipped.
func (sp *serverPeer) pushAddrMsg(addresses []*wire.NetAddressV2) {
	if sp.WantsAddrV2() {
		// Filter addresses already known to the peer.
		addrs := make([]*wire.NetAddressV2, 0, len(addresses))
		for _, addr := range addresses {
			if !sp.addressKnown(addr) {
				addrs = append(addrs, addr)
			}
		}
		known, err := sp.PushAddrV2Msg(addrs)
		if err != nil {
			peerLog.Errorf("Can't push address message to %s: %v",
				sp.Peer, err)
			sp.Disconnect()
			return
		}
		sp.addKnownAddresses(known)
		return
	}

	// Filter addresses already known to the peer.
	addrs := make([]*wire.NetAddress, 0, len(addresses))
	for _, addr := range addresses {
		if lna := addr.ToLegacy(); lna != nil && !sp.addressKnown(addr) {
			addrs = append(addrs, lna)
		}
	}
	known, err := sp.PushAddrMsg(addrs)
	if err != nil {
		peerLog.Errorf("Can't push address message to %s: %v", sp.Peer, err)
		sp.Disconnect()
		return
	}
	knownV2 := make([]*wire.NetAddressV2, 0, len(known))
	for _, na := range known {
		knownV2 = append(knownV2, wire.NetAddressV2FromLegacy(na))
	}
	sp.addKnownAddresses(knownV2)
}

// addBanScore increases the persistent and decaying ban score fields by the
// values passed as parameters. If the resulting score exceeds half of the ban
// threshold, a warning is logged including the reason provided. Further, if
// the score reaches the ban threshold, the peer will be banned and
// disconnected.
func (sp *serverPeer) addBanScore(persistent, transient uint32, reason string) {
	// No warning is logged and no score is calculated if banning is disabled.
	if cfg.DisableBanning {
		return
	}
	if sp.isWhitelisted {
		peerLog.Debugf("Misbehaving whitelisted peer %s: %s", sp, reason)
		return
	}

	// A peer connected to by hand is spared, as BCHN does not discourage
	// one (net_processing.cpp:3792-3794).
	if sp.persistent {
		peerLog.Debugf("Misbehaving persistent peer %s: %s", sp, reason)
		return
	}

	warnThreshold := cfg.BanThreshold >> 1
	if transient == 0 && persistent == 0 {
		// The score is not being increased, so this is no misbehavior of
		// its own, and is only logged for debugging.
		score := sp.banScore.Int()
		if score > warnThreshold {
			peerLog.Debugf("Misbehaving peer %s: %s -- ban score is %d, "+
				"it was not increased this time", sp, reason, score)
		}
		return
	}
	score := sp.banScore.Increase(persistent, transient)
	if score > warnThreshold {
		peerLog.Warnf("Misbehaving peer %s: %s -- ban score increased to %d",
			sp, reason, score)
		if score >= cfg.BanThreshold {
			peerLog.Warnf("Misbehaving peer %s -- banning and disconnecting",
				sp)
			sp.server.BanPeer(sp)
			sp.Disconnect()
		}
	}
}

// addCmpctWaiter registers a compact block waiting for missing transactions
// from the peer and returns the channel its reply is sent on.  It returns
// false when the block is already waiting.
func (sp *serverPeer) addCmpctWaiter(hash chainhash.Hash) (chan wire.Message, bool) {
	sp.cmpctWaitersMtx.Lock()
	defer sp.cmpctWaitersMtx.Unlock()
	if _, ok := sp.cmpctWaiters[hash]; ok {
		return nil, false
	}
	ch := make(chan wire.Message, 1)
	sp.cmpctWaiters[hash] = ch
	return ch, true
}

// cmpctWaiting returns whether a compact block for hash is waiting for missing
// transactions from the peer.
func (sp *serverPeer) cmpctWaiting(hash chainhash.Hash) bool {
	sp.cmpctWaitersMtx.Lock()
	defer sp.cmpctWaitersMtx.Unlock()
	_, ok := sp.cmpctWaiters[hash]
	return ok
}

// removeCmpctWaiter stops the wait that addCmpctWaiter returned ch for, unless
// it already ended.  It returns the reply that ended the wait, if one did and
// it was not received from ch yet, as when the reply came just as the waiter
// gave up.
func (sp *serverPeer) removeCmpctWaiter(hash chainhash.Hash, ch chan wire.Message) wire.Message {
	sp.cmpctWaitersMtx.Lock()
	defer sp.cmpctWaitersMtx.Unlock()
	if sp.cmpctWaiters[hash] == ch {
		delete(sp.cmpctWaiters, hash)
		return nil
	}
	select {
	case reply := <-ch:
		return reply
	default:
		return nil
	}
}

// deliverCmpctReply sends msg to the compact block with the given hash if it
// is waiting for a reply from the peer, and returns whether it was.
func (sp *serverPeer) deliverCmpctReply(hash chainhash.Hash, msg wire.Message) bool {
	sp.cmpctWaitersMtx.Lock()
	defer sp.cmpctWaitersMtx.Unlock()
	ch, ok := sp.cmpctWaiters[hash]
	if ok {
		delete(sp.cmpctWaiters, hash)
		ch <- msg
	}
	return ok
}

// hasServices returns whether or not the provided advertised service flags have
// all of the provided desired service flags set.
func hasServices(advertised, desired wire.ServiceFlag) bool {
	return advertised&desired == desired
}

// OnVersion is invoked when a peer receives a version bitcoin message
// and is used to negotiate the protocol version details as well as kick start
// the communications.
func (sp *serverPeer) OnVersion(_ *peer.Peer, msg *wire.MsgVersion) *wire.MsgReject {
	// Update the address manager with the advertised services for outbound
	// connections in case they have changed.  This is not done for inbound
	// connections to help prevent malicious behavior and is skipped when
	// running on the simulation and regression test networks since they are
	// only intended to connect to specified peers and actively avoid
	// advertising and connecting to discovered peers.
	//
	// NOTE: This is done before rejecting peers that are too old to ensure
	// it is updated regardless in the case a new minimum protocol version is
	// enforced and the remote node has not upgraded yet.
	isInbound := sp.Inbound()
	remoteAddr := sp.NA()
	addrManager := sp.server.addrManager
	if !cfg.SimNet && !cfg.RegressionTest && !isInbound {
		addrManager.SetServices(remoteAddr, msg.Services)
	}

	// Ignore peers that have a protocol version that is too old.  The peer
	// negotiation logic will disconnect it after this callback returns.
	if msg.ProtocolVersion < int32(peer.MinAcceptableProtocolVersion) {
		return nil
	}

	// Do not allow connections to Bitcoin SV peers
	if strings.Contains(msg.UserAgent, "Bitcoin SV") {
		srvrLog.Debugf("Rejecting peer %s for running Bitcoin SV", sp.Peer)
		reason := "Not Bitcoin Cash node"
		return wire.NewMsgReject(msg.Command(), wire.RejectNonstandard, reason)
	}

	// Do not allow connections to Bitcoin ABC peers
	if strings.Contains(msg.UserAgent, "Bitcoin ABC") {
		srvrLog.Debugf("Rejecting peer %s for running Bitcoin ABC", sp.Peer)
		reason := "Not Bitcoin Cash node"
		return wire.NewMsgReject(msg.Command(), wire.RejectNonstandard, reason)
	}

	// Reject outbound peers that are not full nodes.
	wantServices := wire.SFNodeNetwork
	if !isInbound && !hasServices(msg.Services, wantServices) {
		missingServices := wantServices & ^msg.Services
		srvrLog.Debugf("Rejecting peer %s with services %v due to not "+
			"providing desired services %v", sp.Peer, msg.Services,
			missingServices)
		reason := fmt.Sprintf("required services %#x not offered",
			uint64(missingServices))
		return wire.NewMsgReject(msg.Command(), wire.RejectNonstandard, reason)
	}

	// Add the remote peer time as a sample for creating an offset against
	// the local clock to keep the network time in sync.
	sp.server.timeSource.AddTimeSample(sp.Addr(), msg.Timestamp)

	// Choose whether or not to relay transactions before a filter command
	// is received.
	sp.setDisableRelayTx(msg.DisableRelayTx)

	// Mark the sp as compatible with compact blocks.
	if msg.ProtocolVersion >= int32(wire.BIP0152Version) {
		sp.setSupportsCompactBlocks(true)
	}

	return nil
}

// OnVerAck is invoked when a peer receives a verack bitcoin message and is used
// to kick start communication with them.
func (sp *serverPeer) OnVerAck(peer *peer.Peer, msg *wire.MsgVerAck) {
	sp.server.AddPeer(sp)

	// Ask the peer to announce blocks with their headers, as BCHN does
	// (net_processing.cpp:2371-2377).
	if sp.ProtocolVersion() >= wire.SendHeadersVersion {
		sp.QueueMessage(wire.NewMsgSendHeaders(), nil)
	}

	// This peer supports the compact blocks version so we should
	// send them a sendcmpt message.
	if sp.compactBlocksSupported() {
		// The peer handler gives no direct relay slots once the server
		// quits.
		resp := make(chan bool)
		amsg := &maybeAddDirectRelayPeerMsg{response: resp, peer: sp}
		select {
		case sp.server.maybeAddDirectRelayPeer <- amsg:
		case <-sp.server.quit:
			return
		}
		announce := <-resp
		peer.SetAllowDirectBlockRelay(announce)
		sendCmpctMessage := wire.NewMsgSendCmpct(announce, wire.CompactBlocksProtocolVersion)
		sp.Peer.QueueMessage(sendCmpctMessage, nil)
	}
}

// OnXVersion is invoked when a peer receives an xversion message.
func (sp *serverPeer) OnXVersion(_ *peer.Peer, msg *wire.MsgXVersion) {
	sp.Peer.QueueMessage(wire.NewMsgXVerAck(), nil)
}

// OnMemPool is invoked when a peer receives a mempool bitcoin message.
// It creates and sends an inventory message with the contents of the memory
// pool up to the maximum inventory allowed per message.  When the peer has a
// bloom filter loaded, the contents are filtered accordingly.
func (sp *serverPeer) OnMemPool(_ *peer.Peer, msg *wire.MsgMemPool) {
	// Only allow mempool requests if the server has bloom filtering
	// enabled.
	if sp.server.services&wire.SFNodeBloom != wire.SFNodeBloom {
		peerLog.Debugf("peer %v sent mempool request with bloom "+
			"filtering disabled -- disconnecting", sp)
		sp.Disconnect()
		return
	}

	// A decaying ban score increase is applied to prevent flooding.
	// The ban score accumulates and passes the ban threshold if a burst of
	// mempool messages comes from a peer. The score decays each minute to
	// half of its value.  It lets a wallet ask for the mempool three times
	// in a row, with a getcfmempool message first, as mobile wallets ask
	// each time they start or wake.
	sp.addBanScore(0, 20, "mempool")

	// Send the inventory messages, if there is anything to send.
	for _, invMsg := range sp.mempoolInvs() {
		sp.QueueMessage(invMsg, nil)
	}
}

// maxMempoolInvs is the most transactions one of the inventory messages
// answering a mempool message lists, wire.MaxInvPerMsg.  It is a variable for
// tests.
var maxMempoolInvs = wire.MaxInvPerMsg

// mempoolInvs returns the inventory messages that answer a mempool message
// from the peer: the transactions of the memory pool that pass its fee filter
// and, if it loaded one, its bloom filter, at most maxMempoolInvs to a
// message.  As in BCHN, the whole pool is listed, and each transaction comes
// after those it spends, so a filter that adds the outputs it matches also
// matches the transactions spending them.
func (sp *serverPeer) mempoolInvs() []*wire.MsgInv {
	txMemPool := sp.server.txMemPool
	txDescs := parentsFirstDescs(txMemPool.TxDescs())

	var invMsgs []*wire.MsgInv
	var invMsg *wire.MsgInv
	feeFilter := atomic.LoadInt64(&sp.feeFilter)
	for i, txDesc := range txDescs {
		if feeFilter > 0 && txDesc.FeePerKB < feeFilter {
			continue
		}

		// Either add all transactions when there is no bloom filter,
		// or only the transactions that match the filter when there is
		// one.
		if sp.filter.IsLoaded() && !sp.filter.MatchTxAndUpdate(txDesc.Tx) {
			continue
		}

		// The NewMsgInvSizeHint function limits the passed hint to the
		// max allowed inventory per message.
		if invMsg == nil || len(invMsg.InvList) >= maxMempoolInvs {
			invMsg = wire.NewMsgInvSizeHint(uint(len(txDescs) - i))
			invMsgs = append(invMsgs, invMsg)
		}
		_ = invMsg.AddInvVect(wire.NewInvVect(wire.InvTypeTx,
			txDesc.Tx.Hash()))
	}
	return invMsgs
}

// parentsFirstDescs returns the memory pool's transactions with each one after
// those it spends, keeping their order otherwise, as netsync's parentsFirst
// does for a block's.  The transactions waiting for their parents are kept in
// a slice rather than on the goroutine's stack, as the memory pool puts no
// limit on the length of a chain of transactions.
func parentsFirstDescs(descs []*mempool.TxDesc) []*mempool.TxDesc {
	index := make(map[chainhash.Hash]int, len(descs))
	for i, desc := range descs {
		index[*desc.Tx.Hash()] = i
	}
	seen := make([]bool, len(descs))
	sorted := make([]*mempool.TxDesc, 0, len(descs))

	// Each waiting transaction is held with the next of its inputs to look
	// at.
	type waiting struct{ desc, in int }
	var stack []waiting
	for i := range descs {
		if seen[i] {
			continue
		}
		seen[i] = true
		stack = append(stack, waiting{desc: i})
		for len(stack) > 0 {
			top := &stack[len(stack)-1]
			txIns := descs[top.desc].Tx.MsgTx().TxIn
			if top.in == len(txIns) {
				sorted = append(sorted, descs[top.desc])
				stack = stack[:len(stack)-1]
				continue
			}
			prevHash := txIns[top.in].PreviousOutPoint.Hash
			top.in++
			if parent, ok := index[prevHash]; ok && !seen[parent] {
				seen[parent] = true
				stack = append(stack, waiting{desc: parent})
			}
		}
	}
	return sorted
}

// OnGetCFMemPool is invoked when a peer receives a getcfmempool bitcoin message.
// It creates a Cfilter of node's mempool and sends it to the requesting peer in a
// cfilter message.
func (sp *serverPeer) OnGetCFMemPool(_ *peer.Peer, msg *wire.MsgGetCFMempool) {
	// Only allow getcfmempool requests if the server has nodeCF enabled
	if sp.server.services&wire.SFNodeCF != wire.SFNodeCF {
		peerLog.Debugf("peer %v sent getcfmempool request with NodeCF "+
			"disabled -- disconnecting", sp)
		sp.Disconnect()
		return
	}

	// A decaying ban score increase is applied to prevent flooding.
	// The ban score accumulates and passes the ban threshold if a burst of
	// getcfmempool messages comes from a peer. The score decays each minute to
	// half of its value.  It is lower than a mempool message's, as the filter
	// is only built when the mempool changed, and wallets check it more often
	// than they fetch the mempool.
	sp.addBanScore(0, 10, "getcfmempool")

	var filterBytes []byte
	var err error
	switch {
	case msg.FilterType == wire.GCSFilterRegular:
		filterBytes, err = sp.server.mempoolFilter()

	// The script filter of the mempool is served with the mempool filters
	// by interval, for a wallet that starts.
	case msg.FilterType == wire.GCSFilterScripts && sp.server.mpFilters != nil:
		filterBytes, err = sp.server.mempoolScriptFilter()

	case msg.FilterType == wire.GCSFilterInputPrefix && !cfg.NoRPAFilters && !cfg.NoCFilters:
		filterBytes, err = sp.server.mempoolRPAFilter()

	default:
		peerLog.Debugf("Mempool filter request for unknown filter: %v",
			msg.FilterType)
		return
	}
	if err != nil {
		peerLog.Debugf("No filter of the mempool for %s: %v", sp, err)
		return
	}
	zeroHash := &chainhash.Hash{}
	resp := wire.NewMsgCFilter(msg.FilterType, zeroHash, filterBytes)
	done := make(chan struct{}, 1)
	sp.QueueMessage(resp, done)
	<-done
}

// mempoolRPAFilter returns the input prefix filter (type 2) of the mempool,
// serialized, which getcfmempool serves.  It builds the filter only when the
// mempool changed since it was last built.  Callers must not modify the bytes.
func (s *server) mempoolRPAFilter() ([]byte, error) {
	s.mempoolRPAFilterMtx.Lock()
	defer s.mempoolRPAFilterMtx.Unlock()

	changes := s.txMemPool.Changes()
	if s.mempoolRPAFilterBytes != nil && s.mempoolRPAFilterChanges == changes {
		return s.mempoolRPAFilterBytes, nil
	}

	txDescs := s.txMemPool.TxDescs()
	txs := make([]*wire.MsgTx, len(txDescs))
	for i, txDesc := range txDescs {
		txs[i] = txDesc.Tx.MsgTx()
	}
	filterBytes, err := builder.EncodeRPAFilter(builder.RPAValues(txs))
	if err != nil {
		return nil, err
	}
	s.mempoolRPAFilterBytes = filterBytes
	s.mempoolRPAFilterChanges = changes
	return filterBytes, nil
}

// mempoolFilter returns the regular filter of the mempool, serialized, which
// getcfmempool serves.  It builds the filter only when the mempool changed
// since it was last built, as mobile wallets ask for it each time they start
// or wake.  The callers must not modify the bytes, which they share.
func (s *server) mempoolFilter() ([]byte, error) {
	s.mempoolFilterMtx.Lock()
	defer s.mempoolFilterMtx.Unlock()

	// The change count is read before the pool.  A change made after it is
	// then newer than the count kept with the filter, even if the filter
	// has it, so the next request builds the filter again.
	changes := s.txMemPool.Changes()
	if s.mempoolFilterBytes != nil && s.mempoolFilterChanges == changes {
		return s.mempoolFilterBytes, nil
	}

	var txs []*wire.MsgTx
	for _, txDesc := range s.txMemPool.TxDescs() {
		txs = append(txs, txDesc.Tx.MsgTx())
	}
	filter, err := builder.BuildMempoolFilter(txs)
	if err != nil {
		return nil, err
	}
	filterBytes, err := filter.NBytes()
	if err != nil {
		return nil, err
	}
	s.mempoolFilterBytes = filterBytes
	s.mempoolFilterChanges = changes
	return filterBytes, nil
}

// OnTx is invoked when a peer receives a tx bitcoin message.  It blocks
// until the bitcoin transaction has been fully processed.  Unlock the block
// handler this does not serialize all transactions through a single thread
// transactions don't rely on the previous one in a linear fashion like blocks.
func (sp *serverPeer) OnTx(_ *peer.Peer, msg *wire.MsgTx) {
	if cfg.BlocksOnly {
		peerLog.Tracef("Ignoring tx %v from %v - blocksonly enabled",
			msg.TxHash(), sp)
		return
	}

	// Add the transaction to the known inventory for the peer.
	// Convert the raw MsgTx to a bchutil.Tx which provides some convenience
	// methods and things such as hash caching.
	tx := bchutil.NewTx(msg)
	iv := wire.NewInvVect(wire.InvTypeTx, tx.Hash())
	sp.AddKnownInventory(iv)

	// Queue the transaction up to be handled by the sync manager and
	// intentionally block further receives until the transaction is fully
	// processed and known good or bad.  This helps prevent a malicious peer
	// from queuing up a bunch of bad transactions before disconnecting (or
	// being disconnected) and wasting memory.
	sp.server.syncManager.QueueTx(tx, sp.Peer, sp.txProcessed)
	<-sp.txProcessed
}

// OnDSProof is invoked when a peer receives a dsproof-beta bitcoin message.
// Valid proofs are relayed through the memory pool's OnDSProof callback and
// invalid ones increase the peer's ban score.
func (sp *serverPeer) OnDSProof(_ *peer.Peer, msg *wire.MsgDSProof) {
	if cfg.BlocksOnly || cfg.NoDoubleSpendProof {
		return
	}

	hash := msg.ProofHash()
	sp.AddKnownInventory(wire.NewInvVect(wire.InvTypeDSProof, &hash))

	// Like a ban, blame for an orphan that expires or turns out invalid
	// does not apply to whitelisted peers.
	result, err := sp.server.txMemPool.ProcessDSProof(msg, mempool.Tag(sp.ID()),
		!sp.isWhitelisted)
	if err != nil {
		peerLog.Debugf("Rejected double spend proof %v from %s: %v", hash, sp, err)
		sp.addBanScore(10, 0, "bad-dsproof")
		return
	}
	peerLog.Debugf("Double spend proof %v (outpoint %v) from %s: %v", hash,
		msg.PrevOut, sp, result)
}

// OnBlock is invoked when a peer receives a block bitcoin message.  It
// blocks until the bitcoin block has been fully processed.
func (sp *serverPeer) OnBlock(_ *peer.Peer, msg *wire.MsgBlock, buf []byte) {
	// Convert the raw MsgBlock to a bchutil.Block which provides some
	// convenience methods and things such as hash caching.
	block := bchutil.NewBlockFromBlockAndBytes(msg, buf)

	// Add the block to the known inventory for the peer.
	iv := wire.NewInvVect(wire.InvTypeBlock, block.Hash())
	sp.AddKnownInventory(iv)
	sp.gotBlockFrom(block.Hash())

	// A peer may answer getblocktxns with the full block, which ends the
	// wait of the compact block.
	sp.deliverCmpctReply(*block.Hash(), msg)

	// Queue the block up to be handled by the block
	// manager and intentionally block further receives
	// until the bitcoin block is fully processed and known
	// good or bad.  This helps prevent a malicious peer
	// from queuing up a bunch of bad blocks before
	// disconnecting (or being disconnected) and wasting
	// memory.  Additionally, this behavior is depended on
	// by at least the block acceptance test tool as the
	// reference implementation processes blocks in the same
	// thread and therefore blocks further messages until
	// the bitcoin block has been fully processed.
	sp.server.syncManager.QueueBlock(block, sp.Peer, sp.blockProcessed)
	<-sp.blockProcessed
}

// OnCmpctBlock is invoked when a peer receives a cmpctblock bitcoin message.
// A compact block arriving while maxCmpctBlocksInFlight from the peer are
// being reconstructed is not decoded: the full block is requested instead,
// keeping its request, unless the block is known, whose request is forgotten.
func (sp *serverPeer) OnCmpctBlock(_ *peer.Peer, msg *wire.MsgCmpctBlock) {
	hash := msg.BlockHash()
	sp.gotBlockFrom(&hash)
	select {
	case sp.cmpctInFlight <- struct{}{}:
	default:
		hash := msg.BlockHash()
		if have, err := sp.server.chain.HaveBlock(&hash); err != nil || have {
			peerLog.Debugf("Ignoring cmpctblock %v from %v -- already "+
				"known", hash, sp)
			sp.server.syncManager.QueueBlockError(&hash, sp.Peer)
			return
		}
		peerLog.Debugf("Requesting block %v from %v in full -- %d of its "+
			"compact blocks are already being reconstructed", hash, sp,
			maxCmpctBlocksInFlight)
		gdmsg := wire.NewMsgGetDataSizeHint(1)
		_ = gdmsg.AddInvVect(wire.NewInvVect(wire.InvTypeBlock, &hash))
		sp.QueueMessage(gdmsg, nil)
		return
	}
	go func() {
		defer func() { <-sp.cmpctInFlight }()
		sp.processCompactBlock(msg)
	}()
}

// processCompactBlock attempts to reconstruct a full wire.MsgBlock from
// a wire.MsgCmpctBlock. This may require making another round trip to the
// peer to retrieve any missing transactions. Thus you can expect this
// function to possibly block for a long period of time so running it in
// a separate goroutine is wise.
func (sp *serverPeer) processCompactBlock(msg *wire.MsgCmpctBlock) {
	targetHash := msg.BlockHash()

	// A block the chain has in any form, as an orphan too, is not fetched
	// or reconstructed again.  This comes before the header check, which
	// may fetch the full block of one whose parent is unknown.
	if have, err := sp.server.chain.HaveBlock(&targetHash); err != nil || have {
		peerLog.Debugf("Ignoring cmpctblock %v from %v -- already known",
			targetHash, sp)
		sp.server.syncManager.QueueBlockError(&targetHash, sp.Peer)
		return
	}

	// We check the header here before proceeding, as we end up wasting
	// round trips if it turns out to be invalid.  The block is relayed to
	// peers that want direct relay before it is validated in full, but only
	// once it also passes the checks that need no inputs, below.  While the
	// chain is current, the sync manager handles the header of a block
	// whose parent is not known, as BCHN does (net_processing.cpp:
	// 3039-3049): it keeps it if it keeps the parent's header, and asks the
	// peer for the headers leading to it otherwise.  Before then, the block
	// is fetched in full, so it is processed as an orphan and its parents
	// are requested.
	current := sp.server.syncManager.IsCurrent()
	if err := sp.server.chain.CheckBlockHeaderContext(&msg.Header); err != nil {
		if rerr, ok := err.(blockchain.RuleError); ok &&
			rerr.ErrorCode == blockchain.ErrPreviousBlockUnknown {

			if current {
				peerLog.Debugf("Parent of cmpctblock %v from %v is "+
					"unknown -- handling its header", targetHash, sp)
				sp.server.syncManager.QueueCmpctHeader(&msg.Header,
					sp.Peer)
				return
			}
			peerLog.Debugf("Parent of cmpctblock %v from %v is unknown "+
				"-- requesting the full block", targetHash, sp)
			gdmsg := wire.NewMsgGetDataSizeHint(1)
			_ = gdmsg.AddInvVect(wire.NewInvVect(wire.InvTypeBlock, &targetHash))
			sp.QueueMessage(gdmsg, nil)
			return
		}
		// The peer is punished with BCHN's score for the header's rule, as
		// BCHN punishes an invalid header in a cmpctblock
		// (net_processing.cpp:3058-3070).
		peerLog.Debugf("Ignoring cmpctblock %v from %v -- "+
			"invalid header: %v", msg.Header.BlockHash(), sp, err)
		if rerr, ok := err.(blockchain.RuleError); ok {
			score, reason := netsync.HeaderBanScore(rerr.ErrorCode,
				&msg.Header, sp.server.chainParams.PowLimit)
			if score > 0 {
				sp.server.Misbehaving(sp.Peer, score, reason)
			}
			// The block may be valid soon, so the headers after the
			// tip are worth asking for again.
			if rerr.ErrorCode == blockchain.ErrTimeTooNew {
				sp.AllowRepeatedRequests()
			}
		}
		sp.server.syncManager.QueueBlockError(&targetHash, sp.Peer)
		return
	}

	// While the chain is current, a compact block with no more work than
	// the tip is not reconstructed, as BCHN does (net_processing.cpp:
	// 3115-3129): its header is kept, and the sync manager fetches the
	// block in full if it was requested from the peer.
	if current {
		header, _, err := sp.server.chain.ProcessBlockHeaders(
			[]*wire.BlockHeader{&msg.Header}, sp.ID())
		if err == nil && header.WorkCmp <= 0 {
			peerLog.Debugf("Not reconstructing cmpctblock %v from %v "+
				"-- it has no more work than the tip", targetHash, sp)
			sp.server.syncManager.QueueCmpctHeader(&msg.Header, sp.Peer)
			return
		}
	}

	// Check what is cheap to check before decoding, which takes memory
	// for every transaction the block describes and a pass over the
	// memory pool.
	limit, err := sp.server.chain.NextBlockSizeLimit(&msg.Header.PrevBlock)
	if err != nil {
		peerLog.Debugf("Ignoring cmpctblock %v from %v -- %v", targetHash,
			sp, err)
		sp.server.syncManager.QueueBlockError(&targetHash, sp.Peer)
		return
	}
	numTxs := uint64(len(msg.ShortIDs) + len(msg.PrefilledTxs))
	if maxTxs := limit / blockchain.MinTransactionSize; numTxs > maxTxs {
		peerLog.Debugf("Ignoring cmpctblock %v from %v -- %d transactions "+
			"exceed the %d that fit in the block size limit", targetHash,
			sp, numTxs, maxTxs)
		sp.server.syncManager.QueueBlockError(&targetHash, sp.Peer)
		return
	}
	if sp.cmpctWaiting(targetHash) {
		peerLog.Debugf("Ignoring cmpctblock %v from %v -- already "+
			"waiting for its transactions", targetHash, sp)
		return
	}

	msgBlock, err := sp.server.txMemPool.DecodeCompressedBlock(msg)
	if err != nil {
		peerLog.Debugf("Error decoding cmpctblock %v from %v: %v",
			msg.Header.BlockHash(), sp, err)
		sp.server.syncManager.QueueBlockError(&targetHash, sp.Peer)
		return
	}
	msgGetBlockTxns := wire.NewMsgGetBlockTxnsFromBlock(msgBlock)

	if len(msgGetBlockTxns.Indexes) > 0 {
		replyChan, ok := sp.addCmpctWaiter(targetHash)
		if !ok {
			peerLog.Debugf("Ignoring cmpctblock %v from %v -- already "+
				"waiting for its transactions", targetHash, sp)
			return
		}
		sp.QueueMessage(msgGetBlockTxns, nil)
		timeout := time.After(cmpctTxnsTimeout)
		var reply wire.Message
		select {
		case <-timeout:
			if cmpctTxnsTimeoutHook != nil {
				cmpctTxnsTimeoutHook()
			}
			// A reply that came just as the wait timed out is used.
			reply = sp.removeCmpctWaiter(targetHash, replyChan)
			if reply != nil {
				break
			}

			// The full block is requested, keeping the request, as
			// the peer may have read the getblocktxns late.  BCHN
			// answers one with the full block for any block that is
			// not its most recent one, and a blocktxns that comes
			// later is ignored.  If the peer sends nothing, the
			// block download timeout disconnects it.  A block that
			// arrived otherwise meanwhile is not requested.
			peerLog.Debugf("Peer %v timed out waiting for blocktxns for "+
				"cmpctblock %v -- requesting the full block", sp,
				targetHash)
			if have, err := sp.server.chain.HaveBlock(&targetHash); err != nil || !have {
				gdmsg := wire.NewMsgGetDataSizeHint(1)
				_ = gdmsg.AddInvVect(wire.NewInvVect(wire.InvTypeBlock, &targetHash))
				sp.QueueMessage(gdmsg, nil)
			}
			return
		case <-sp.quit:
			// The sync manager already forgot the peer's requests.
			sp.removeCmpctWaiter(targetHash, replyChan)
			return
		case reply = <-replyChan:
		}
		blockTxns, ok := reply.(*wire.MsgBlockTxns)
		if !ok {
			// The full block is processed as it arrives.
			peerLog.Debugf("Peer %v sent block %v in full in "+
				"reply to getblocktxns", sp, targetHash)
			return
		}
		indexMap, err := blockTxns.AbsoluteIndexes(msgGetBlockTxns.Indexes)
		if err != nil {
			peerLog.Debugf("blocktxns response for cmpctblock %v from peer %v "+
				"contained incorrect number of txs", msg.Header.BlockHash(), sp)
			sp.server.syncManager.QueueBlockError(&targetHash, sp.Peer)
			return
		}
		for i, tx := range indexMap {
			if i > uint32(len(msgBlock.Transactions)-1) {
				peerLog.Debugf("blocktxns response for cmpctblock %v from peer %v "+
					"contained incorrect index", msg.Header.BlockHash(), sp)
				sp.server.syncManager.QueueBlockError(&targetHash, sp.Peer)
				return
			}
			msgBlock.Transactions[i] = tx
		}
	}

	// Convert the raw MsgBlock to a bchutil.Block which provides some
	// convenience methods and things such as hash caching.
	block := bchutil.NewBlock(msgBlock)

	// The block hash covers only the header, so check the transactions
	// before relaying.  When a short ID matched the wrong transaction or
	// the peer sent wrong ones, the full block is requested instead.
	if !cmpctTxsMatch(block) {
		peerLog.Debugf("Reconstructed cmpctblock %v from %v does not "+
			"match its merkle root -- requesting the full block",
			targetHash, sp)
		gdmsg := wire.NewMsgGetDataSizeHint(1)
		_ = gdmsg.AddInvVect(wire.NewInvVect(wire.InvTypeBlock, &targetHash))
		sp.QueueMessage(gdmsg, nil)
		return
	}

	// Add the block to the known inventory for the peer.
	iv := wire.NewInvVect(wire.InvTypeBlock, block.Hash())
	sp.AddKnownInventory(iv)

	// Relay the block to peers which want direct relay if it extends the
	// best chain and passes the checks that need no inputs, as BCHN does.
	// Those peers may ask for its transactions before it is stored, which
	// the recent block answers, and for the block, whose getdata waits
	// until it was processed.
	if msg.Header.PrevBlock == sp.server.chain.BestSnapshot().Hash {
		if err := sp.server.chain.CheckBlockForRelay(block); err != nil {
			peerLog.Debugf("Not relaying cmpctblock %v from %v -- %v",
				targetHash, sp, err)
		} else {
			processed := sp.server.blockProcessing(targetHash)
			defer processed()
			sp.server.setRecentBlock(msgBlock)

			// The peer handler takes no relays once the server quits.
			select {
			case sp.server.relayCmpctBlock <- msg:
			case <-sp.server.quit:
			}
		}
	}

	// Queue the block up to be handled by the block
	// manager and intentionally block further receives
	// until the bitcoin block is fully processed and known
	// good or bad.  This helps prevent a malicious peer
	// from queuing up a bunch of bad blocks before
	// disconnecting (or being disconnected) and wasting
	// memory.  Additionally, this behavior is depended on
	// by at least the block acceptance test tool as the
	// reference implementation processes blocks in the same
	// thread and therefore blocks further messages until
	// the bitcoin block has been fully processed.
	//
	// We also lock here so that a getblocktxns from this peer
	// waits until the block is processed.  The peers the block
	// was relayed to before validation are answered from the
	// recent block instead.
	sp.processBlockMtx.Lock()
	sp.server.syncManager.QueueCompactBlock(block, sp.Peer,
		sp.blockProcessed)
	<-sp.blockProcessed
	sp.processBlockMtx.Unlock()
}

// cmpctTxsMatch returns whether the transactions of a reconstructed compact
// block match the merkle root of its header.  A repeated transaction can leave
// the root unchanged, so it is a mismatch too.
func cmpctTxsMatch(block *bchutil.Block) bool {
	txs := block.Transactions()
	merkles := blockchain.BuildMerkleTreeStore(txs)
	if !block.MsgBlock().Header.MerkleRoot.IsEqual(merkles[len(merkles)-1]) {
		return false
	}
	seen := make(map[chainhash.Hash]struct{}, len(txs))
	for _, tx := range txs {
		if _, ok := seen[*tx.Hash()]; ok {
			return false
		}
		seen[*tx.Hash()] = struct{}{}
	}
	return true
}

// OnBlockTxns is invoked when a peer receives a blocktxns bitcoin message.
// The reply goes to the compact block it is for.  One that comes after the
// compact block stopped waiting is ignored, as BCHN ignores a blocktxn it does
// not expect: the full block was requested when the wait timed out.
func (sp *serverPeer) OnBlockTxns(_ *peer.Peer, msg *wire.MsgBlockTxns) {
	if !sp.deliverCmpctReply(msg.BlockHash, msg) {
		peerLog.Debugf("Ignoring blocktxns for block %v from %v -- not "+
			"waiting for it", msg.BlockHash, sp)
	}
}

// OnGetBlockTxns is invoked when a peer receives a getblocktxns bitcoin message.
// It first waits for any compact block this peer is processing to finish.
func (sp *serverPeer) OnGetBlockTxns(_ *peer.Peer, msg *wire.MsgGetBlockTxns) {
	// We aren't interested in protecting concurrent access to this function
	// only making sure we aren't currently processing the block that is
	// being requested. So we will acquire lock but we can release it right
	// away.
	// Used as a barrier: waits for any in-progress block processing to
	// release the mutex, then releases it immediately.
	sp.processBlockMtx.Lock()
	sp.processBlockMtx.Unlock() //nolint:staticcheck // SA2001: intentional barrier

	// There is no reason to ask for no transactions.
	if len(msg.Indexes) == 0 {
		peerLog.Debugf("Peer %v sent getblocktxns for no transactions "+
			"-- disconnecting", sp)
		sp.Disconnect()
		return
	}

	// Only the most recent block is answered with its transactions, as in
	// BCHN, so a request costs no disk read.  Any other block is sent in
	// full, which BIP 152 allows.
	hash := msg.BlockHash
	doneChan := make(chan struct{}, 1)
	if block := sp.server.recentBlockByHash(&hash); block != nil {
		requestedTxs, err := msg.RequestedTransactions(block)
		if err != nil {
			// An index past the block's transactions, which BCHN
			// scores as misbehaving with 100.
			peerLog.Debugf("Peer %v sent getblocktxns with out-of-bounds "+
				"tx indices: %v", sp, err)
			sp.addBanScore(100, 0, "out-of-bound-tx-index")
			return
		}
		sp.QueueMessage(wire.NewMsgBlockTxns(hash, requestedTxs), doneChan)
	} else if err := sp.server.pushBlockMsg(sp, &hash, doneChan, nil,
		wire.BaseEncoding); err != nil {

		return
	}

	// Wait for the reply to be sent before handling anything else from
	// the peer, so that each peer has at most one reply queued.
	<-doneChan
}

// setRecentBlock records the block announced most recently, which answers
// getblocktxns requests.
func (s *server) setRecentBlock(block *wire.MsgBlock) {
	hash := block.BlockHash()
	s.recentBlockMtx.Lock()
	s.recentBlock, s.recentBlockHash = block, hash
	s.recentBlockMtx.Unlock()
}

// recentBlockByHash returns the block announced most recently if it has the
// passed hash, or nil.
func (s *server) recentBlockByHash(hash *chainhash.Hash) *wire.MsgBlock {
	s.recentBlockMtx.Lock()
	defer s.recentBlockMtx.Unlock()
	if s.recentBlock == nil || s.recentBlockHash != *hash {
		return nil
	}
	return s.recentBlock
}

// blockProcessing records that the block with the passed hash, relayed before
// it was processed, is being processed, and returns the function to call once
// it has been.  Until then a getdata for the block waits.  A block relayed
// again, for another peer, is waited for until it was processed for that peer.
func (s *server) blockProcessing(hash chainhash.Hash) (processed func()) {
	done := make(chan struct{})
	s.recentBlockMtx.Lock()
	if s.processingBlocks == nil {
		s.processingBlocks = make(map[chainhash.Hash]chan struct{})
	}
	s.processingBlocks[hash] = done
	s.recentBlockMtx.Unlock()
	return func() {
		s.recentBlockMtx.Lock()
		if s.processingBlocks[hash] == done {
			delete(s.processingBlocks, hash)
		}
		s.recentBlockMtx.Unlock()
		close(done)
	}
}

// checkBlockToSend returns an error when a getdata for the block is not to be
// answered with it.  A block relayed before it was processed is waited for, and
// a block known to be invalid is not sent: BCHN finishes validating a block
// before it answers a getdata for it, and does not send one that failed.
func (s *server) checkBlockToSend(sp *serverPeer, hash *chainhash.Hash) error {
	s.recentBlockMtx.Lock()
	processing := s.processingBlocks[*hash]
	s.recentBlockMtx.Unlock()
	if processing != nil {
		select {
		case <-processing:
		case <-sp.quit:
			return errors.New("the peer quit")
		case <-s.quit:
			return errors.New("the server quit")
		}
	}
	if _, _, invalid := s.chain.BlockValidity(hash); invalid {
		return errors.New("the block is known to be invalid")
	}
	return nil
}

// OnInv is invoked when a peer receives an inv bitcoin message and is
// used to examine the inventory being advertised by the remote peer and react
// accordingly.  We pass the message down to blockmanager which will call
// QueueMessage with any appropriate responses.
func (sp *serverPeer) OnInv(_ *peer.Peer, msg *wire.MsgInv) {
	for _, iv := range slices.Backward(msg.InvList) {
		if iv.Type == wire.InvTypeBlock {
			sp.gotBlockFrom(&iv.Hash)
			break
		}
	}
	if !cfg.BlocksOnly {
		if len(msg.InvList) > 0 {
			sp.server.syncManager.QueueInv(msg, sp.Peer)
		}
		return
	}

	newInv := wire.NewMsgInvSizeHint(uint(len(msg.InvList)))
	for _, invVect := range msg.InvList {
		if invVect.Type == wire.InvTypeDSProof {
			continue
		}
		if invVect.Type == wire.InvTypeTx {
			peerLog.Tracef("Ignoring tx %v in inv from %v -- "+
				"blocksonly enabled", invVect.Hash, sp)
			if sp.ProtocolVersion() >= wire.BIP0037Version {
				peerLog.Infof("Peer %v is announcing "+
					"transactions -- disconnecting", sp)
				sp.Disconnect()
				return
			}
			continue
		}
		err := newInv.AddInvVect(invVect)
		if err != nil {
			peerLog.Errorf("Failed to add inventory vector: %v", err)
			break
		}
	}

	if len(newInv.InvList) > 0 {
		sp.server.syncManager.QueueInv(newInv, sp.Peer)
	}
}

// OnHeaders is invoked when a peer receives a headers bitcoin
// message.  The message is passed down to the sync manager.
func (sp *serverPeer) OnHeaders(_ *peer.Peer, msg *wire.MsgHeaders) {
	if n := len(msg.Headers); n > 0 {
		hash := msg.Headers[n-1].BlockHash()
		sp.gotBlockFrom(&hash)
		sp.AddKnownInventory(wire.NewInvVect(wire.InvTypeBlock, &hash))
	}
	sp.server.syncManager.QueueHeaders(msg, sp.Peer)
}

// OnGetData is invoked when a peer receives a getdata bitcoin message and
// is used to deliver block and transaction information.
func (sp *serverPeer) OnGetData(_ *peer.Peer, msg *wire.MsgGetData) {
	notFound := wire.NewMsgNotFound()

	length := len(msg.InvList)
	// A decaying ban score increase is applied to prevent exhausting resources
	// with unusually large inventory queries.
	// Requesting more than the maximum inventory vector length within a short
	// period of time yields a score above the default ban threshold. Sustained
	// bursts of small requests are not penalized as that would potentially ban
	// peers performing IBD.
	// This incremental score decays each minute to half of its value.
	sp.addBanScore(0, uint32(length)*99/wire.MaxInvPerMsg, "getdata")

	// Every third item, queue a barrier, which the peer signals once
	// everything queued before it has been sent, and wait on it once the
	// next item is queued, so that item's database fetch overlaps the
	// sending.  This bounds what is queued at a time.  The items' own done
	// channels could not: an item with nothing to send, being unknown or
	// not found, signals its channel at once.
	var barrier chan struct{}
	for i, iv := range msg.InvList {
		// Nothing more can be sent to a peer that is gone, and queueing
		// for it signals at once, so stop rather than read the rest.
		if !sp.Connected() {
			return
		}

		var err error
		switch iv.Type {
		case wire.InvTypeTx:
			err = sp.server.pushTxMsg(sp, &iv.Hash, nil, nil, wire.BaseEncoding)
		case wire.InvTypeBlock:
			err = sp.server.pushBlockMsg(sp, &iv.Hash, nil, nil, wire.BaseEncoding)
		case wire.InvTypeCmpctBlock:
			err = sp.server.pushCmpctBlockMsg(sp, &iv.Hash, nil, nil, wire.BaseEncoding)
		case wire.InvTypeFilteredBlock:
			err = sp.server.pushMerkleBlockMsg(sp, &iv.Hash, nil, nil, wire.BaseEncoding)
		case wire.InvTypeDSProof:
			err = sp.server.pushDSProofMsg(sp, &iv.Hash, nil, nil, wire.BaseEncoding)
		default:
			peerLog.Debugf("Unknown type in inventory request %d",
				iv.Type)
		}
		if err != nil {
			_ = notFound.AddInvVect(iv)
		}

		if barrier != nil {
			<-barrier
			barrier = nil
		}
		if (i+1)%3 == 0 {
			// Buffered so as to not make the send goroutine block.
			barrier = make(chan struct{}, 1)
			sp.QueueBarrier(barrier)
		}
	}
	if len(notFound.InvList) != 0 {
		sp.QueueMessage(notFound, nil)
	}

	// Wait for messages to be sent. We can send quite a lot of data at this
	// point and this will keep the peer busy for a decent amount of time.
	// We don't process anything else by them in this time so that we
	// have an idea of when we should hear back from them - else the idle
	// timeout could fire when we were only half done sending the blocks.
	if length > 0 {
		done := make(chan struct{}, 1)
		sp.QueueBarrier(done)
		<-done
	}
}

// OnGetBlocks is invoked when a peer receives a getblocks bitcoin
// message.
func (sp *serverPeer) OnGetBlocks(_ *peer.Peer, msg *wire.MsgGetBlocks) {
	// Find the most recent known block in the best chain based on the block
	// locator and fetch all of the block hashes after it until either
	// wire.MaxBlocksPerMsg have been fetched or the provided stop hash is
	// encountered.
	//
	// Use the block after the genesis block if no other blocks in the
	// provided locator are known.  This does mean the client will start
	// over with the genesis block if unknown block locators are provided.
	//
	// This mirrors the behavior in the reference implementation.
	chain := sp.server.chain
	hashList := chain.LocateBlocks(msg.BlockLocatorHashes, &msg.HashStop,
		wire.MaxBlocksPerMsg)

	// Generate inventory message.
	invMsg := wire.NewMsgInv()
	for i := range hashList {
		iv := wire.NewInvVect(wire.InvTypeBlock, &hashList[i])
		_ = invMsg.AddInvVect(iv)
	}

	// Send the inventory message if there is anything to send.
	if len(invMsg.InvList) > 0 {
		invListLen := len(invMsg.InvList)
		if invListLen == wire.MaxBlocksPerMsg {
			// Intentionally use a copy of the final hash so there
			// is not a reference into the inventory slice which
			// would prevent the entire slice from being eligible
			// for GC as soon as it's sent.
			continueHash := invMsg.InvList[invListLen-1].Hash
			sp.continueHash = &continueHash
		}
		sp.QueueMessage(invMsg, nil)
	}

	// NOTE: Nothing is sent when there is nothing to send, which is what the
	// reference implementation does.  Do not respond with a notfound here:
	// notfound is defined as a response to getdata, peers do not associate it
	// with a getblocks request, and an empty hash list is also the normal
	// "peer is already at our tip" case rather than anything prune specific.
}

// OnGetHeaders is invoked when a peer receives a getheaders bitcoin
// message.
func (sp *serverPeer) OnGetHeaders(_ *peer.Peer, msg *wire.MsgGetHeaders) {
	// Ignore getheaders requests if not in sync.
	if !sp.server.syncManager.IsCurrent() {
		return
	}

	// Find the most recent known block in the best chain based on the block
	// locator and fetch all of the headers after it until either
	// wire.MaxBlockHeadersPerMsg have been fetched or the provided stop
	// hash is encountered.
	//
	// Use the block after the genesis block if no other blocks in the
	// provided locator are known.  This does mean the client will start
	// over with the genesis block if unknown block locators are provided.
	//
	// This mirrors the behavior in the reference implementation.
	chain := sp.server.chain
	headers := chain.LocateHeaders(msg.BlockLocatorHashes, &msg.HashStop)

	// Send found headers to the requesting peer.
	blockHeaders := make([]*wire.BlockHeader, len(headers))
	for i := range headers {
		blockHeaders[i] = &headers[i]
	}
	sp.QueueMessage(&wire.MsgHeaders{Headers: blockHeaders}, nil)
	if n := len(headers); n > 0 {
		hash := headers[n-1].BlockHash()
		sp.sentHeaderTo(&hash)
	}
}

// filterIndex is what the filter messages are served from: the committed
// filter index for the basic filter, the script filter index for the script
// filter.
type filterIndex interface {
	FiltersByBlockHashes([]*chainhash.Hash, wire.FilterType) ([][]byte, error)
	FilterHeaderByBlockHash(*chainhash.Hash, wire.FilterType) ([]byte, error)
	FilterHeadersByBlockHashes([]*chainhash.Hash, wire.FilterType) ([][]byte, error)
	FilterHashesByBlockHashes([]*chainhash.Hash, wire.FilterType) ([][]byte, error)
}

// committedFiltersServed reports whether the node keeps the committed filter
// index and advertises SFNodeCF.  The chain runs no index while it is pruned or
// fast synced, nor once it was, which prunedDB reports, so the index would
// stop at the block where it last ran.
func committedFiltersServed(cfg *config, prunedDB bool) bool {
	return !cfg.NoCFilters && !cfg.FastSync && !cfg.Prune && !prunedDB
}

// mpFiltersWanted reports whether the node serves the mempool filters by
// interval.  It does only when it serves committed filters, since getcfmempool,
// which gives a starting wallet the filter of the whole mempool, needs
// SFNodeCF.
func mpFiltersWanted(cfg *config, prunedDB bool) bool {
	return !cfg.NoScriptFilters && committedFiltersServed(cfg, prunedDB)
}

// scriptFiltersWanted reports whether the node keeps the script filter index.
// It does by default, beside the committed filter index, unless that index is
// off or the node keeps no old blocks: the script filter of a block needs the
// scripts of the outputs it spends, from the spend journal.
func scriptFiltersWanted(cfg *config) bool {
	return !cfg.NoScriptFilters && !cfg.NoCFilters && !cfg.FastSync && !cfg.Prune
}

// rpaFiltersWanted reports whether the node keeps the input prefix filter
// index. It does by default, beside the committed filter index, unless that
// index is off or the node keeps no old blocks: the index is built for every
// block from genesis.
func rpaFiltersWanted(cfg *config) bool {
	return !cfg.NoRPAFilters && !cfg.NoCFilters && !cfg.FastSync && !cfg.Prune
}

// filterIndexFor returns the index that serves a filter type, or nil when this
// node does not maintain it.
func (s *server) filterIndexFor(filterType wire.FilterType) filterIndex {
	switch filterType {
	case wire.GCSFilterRegular:
		if s.cfIndex != nil {
			return s.cfIndex
		}
	case wire.GCSFilterScripts:
		if s.scriptFilterIndex != nil {
			return s.scriptFilterIndex
		}
	case wire.GCSFilterInputPrefix:
		if s.rpaFilterIndex != nil {
			return s.rpaFilterIndex
		}
	}
	return nil
}

// scriptFilterLeaves rebuilds the leaves of the entry tree of a main chain
// block's script filter, from the block and its spend journal, as the script
// filter index did to build the root in front of the filter, or returns those
// of the block last asked about. The leaves are not stored, since they would
// take about half as much space as the blocks. built reports whether this
// call read the block and built them, which it does even when that fails
// partway.
func (s *server) scriptFilterLeaves(blockHash *chainhash.Hash) (entry *scriptLeavesOfBlock,
	built bool, err error) {

	// A block can leave the main chain while its leaves are kept, so this
	// is checked on every call, before the cache. The build itself runs
	// inside get, which does not hold its lock across the block read.
	if !s.chain.MainChainHasBlock(blockHash) {
		return nil, false, fmt.Errorf("block %v is not in the main chain", blockHash)
	}
	entry, err = s.scriptLeaves.get(blockHash, func() (*scriptLeavesOfBlock, error) {
		built = true
		block, err := s.chain.BlockByHash(blockHash)
		if err != nil {
			return nil, err
		}
		stxos, err := s.chain.FetchSpendJournal(block)
		if err != nil {
			return nil, err
		}
		prevOutScripts := make([][]byte, len(stxos))
		for i := range stxos {
			prevOutScripts[i] = stxos[i].PkScript
		}
		leaves, err := builder.ScriptLeaves(block.MsgBlock(), prevOutScripts)
		if err != nil {
			return nil, err
		}
		entry := newScriptLeavesOfBlock(block, stxos, leaves)
		filters, err := s.scriptFilterIndex.FiltersByBlockHashes(
			[]*chainhash.Hash{blockHash}, wire.GCSFilterScripts)
		if err != nil {
			return nil, err
		}
		if len(filters) != 1 || len(filters[0]) < chainhash.HashSize {
			return nil, fmt.Errorf("missing stored script filter for block %v; "+
				"rebuild the index with --dropscriptfilterindex", blockHash)
		}
		rebuiltRoot := entry.tree.Root()
		if !bytes.Equal(rebuiltRoot[:], filters[0][:chainhash.HashSize]) {
			err := fmt.Errorf("script filter entry tree root %v for block %v "+
				"does not match stored root %x; rebuild the index with "+
				"--dropscriptfilterindex", rebuiltRoot, blockHash,
				filters[0][:chainhash.HashSize])
			indxLog.Errorf("%v", err)
			return nil, err
		}
		return entry, nil
	})
	if err != nil {
		return nil, built, err
	}
	return entry, built, nil
}

const (
	// cfTreeRequestBanScore is added to the ban score of a peer for every
	// valid getcfrange or getcfproof request, including hits served from
	// the kept block, since replies can be large.
	cfTreeRequestBanScore = 1

	// cfTreeBuildBanScore is added on top of cfTreeRequestBanScore when a
	// getcfrange or getcfproof request misses the kept block and reads the
	// block and its spend journal from disk to rebuild its entry tree.
	cfTreeBuildBanScore = 10

	// cfTreePrevBlockBanScore is added on top of cfTreeRequestBanScore when
	// a getcfproof request is for a spent output whose creating transaction
	// is in another block than the one asked about, since the handler reads
	// that block and builds its Merkle tree on every request.
	cfTreePrevBlockBanScore = 5
)

// OnGetCFRange is invoked when a peer receives a getcfrange bitcoin message.
// It answers with the leaves of the block's script filter entry tree whose
// keys start with the prefix, the leaves next to them, and the hashes that
// rebuild the tree's root, so the peer can check that a tree whose leaves are
// in order has no other leaf with the prefix.
func (sp *serverPeer) OnGetCFRange(_ *peer.Peer, msg *wire.MsgGetCFRange) {
	// Only script filters have an entry tree. A peer can send this
	// regardless of the services we advertise.
	if msg.FilterType != wire.GCSFilterScripts || sp.server.scriptFilterIndex == nil {
		peerLog.Debugf("Ignoring getcfrange from %s: no entry tree for "+
			"filter type %v", sp, msg.FilterType)
		return
	}
	if !sp.server.syncManager.IsCurrent() {
		return
	}

	sp.addBanScore(0, cfTreeRequestBanScore, "getcfrange")
	entry, built, err := sp.server.scriptFilterLeaves(&msg.BlockHash)
	if built {
		// A decaying ban score increase is applied to prevent flooding.
		sp.addBanScore(0, cfTreeBuildBanScore, "getcfrange build")
	}
	if err != nil {
		peerLog.Debugf("Ignoring getcfrange from %s: %v", sp, err)
		return
	}
	r, err := entry.tree.Range(&msg.Prefix, msg.PrefixBits)
	if err != nil {
		peerLog.Debugf("Ignoring getcfrange from %s: %v", sp, err)
		return
	}

	// A range too large for one message is not answered. The peer asks
	// again with a longer prefix, which splits it.
	maxPayload := (&wire.MsgCFRange{}).MaxPayloadLength(sp.ProtocolVersion())
	reply := newCFRangeReply(msg, r, uint64(maxPayload))
	if reply == nil {
		peerLog.Debugf("Ignoring getcfrange from %s: %d leaves with the "+
			"prefix do not fit a message", sp, len(r.Run))
		return
	}

	// Wait for the reply to be sent before handling anything else from
	// the peer, so that each peer has at most one reply queued.
	done := make(chan struct{}, 1)
	sp.QueueMessage(reply, done)
	<-done
}

// newCFRangeReply returns the cfrange message that answers msg with the range
// r, or nil when it would be larger than maxPayload.  Its size is known from
// the number of leaves, so a range too large is refused before its leaves are
// copied, which for a whole tree of a large block would be tens of MB.
func newCFRangeReply(msg *wire.MsgGetCFRange, r *builder.ScriptRange,
	maxPayload uint64) *wire.MsgCFRange {

	reply := &wire.MsgCFRange{
		FilterType: msg.FilterType,
		BlockHash:  msg.BlockHash,
		LeafCount:  r.Count,
		FirstIndex: r.First,
		Hashes:     r.Hashes,
	}
	if r.Before != nil {
		before := wire.CFLeaf(r.Before.Bytes())
		reply.Before = &before
	}
	if r.After != nil {
		after := wire.CFLeaf(r.After.Bytes())
		reply.After = &after
	}
	size := uint64(reply.SerializeSize()) - uint64(wire.VarIntSerializeSize(0)) +
		uint64(wire.VarIntSerializeSize(uint64(len(r.Run)))) +
		uint64(len(r.Run))*wire.CFLeafSize
	if size > maxPayload {
		return nil
	}
	reply.Leaves = make([]wire.CFLeaf, 0, len(r.Run))
	for i := range r.Run {
		reply.Leaves = append(reply.Leaves, wire.CFLeaf(r.Run[i].Bytes()))
	}
	return reply
}

// OnGetCFProof is invoked when a peer receives a getcfproof bitcoin message.
// It answers with one leaf of the block's script filter entry tree, its
// branch, and the transaction it names with that transaction's Merkle branch.
// For a leaf of a spent output, it adds the transaction of that output, with
// its block and Merkle branch, so the peer can check the leaf's key against
// block headers it has.
func (sp *serverPeer) OnGetCFProof(_ *peer.Peer, msg *wire.MsgGetCFProof) {
	if msg.FilterType != wire.GCSFilterScripts || sp.server.scriptFilterIndex == nil {
		peerLog.Debugf("Ignoring getcfproof from %s: no entry tree for "+
			"filter type %v", sp, msg.FilterType)
		return
	}
	if !sp.server.syncManager.IsCurrent() {
		return
	}

	sp.addBanScore(0, cfTreeRequestBanScore, "getcfproof")
	entry, built, err := sp.server.scriptFilterLeaves(&msg.BlockHash)
	if built {
		// A decaying ban score increase is applied to prevent flooding.
		sp.addBanScore(0, cfTreeBuildBanScore, "getcfproof build")
	}
	if err != nil {
		peerLog.Debugf("Ignoring getcfproof from %s: %v", sp, err)
		return
	}
	block, stxos, leaves := entry.block, entry.stxos, entry.tree.Leaves()
	if msg.LeafIndex >= uint32(len(leaves)) {
		peerLog.Debugf("Ignoring getcfproof from %s: leaf %d of %d",
			sp, msg.LeafIndex, len(leaves))
		return
	}
	leaf := &leaves[msg.LeafIndex]
	leafBranch, err := entry.tree.RangeHashes(int(msg.LeafIndex), int(msg.LeafIndex)+1)
	if err != nil {
		peerLog.Errorf("Error building cfproof for %v: %v", msg.BlockHash, err)
		return
	}
	txs := block.Transactions()
	reply := &wire.MsgCFProof{
		FilterType: msg.FilterType,
		BlockHash:  msg.BlockHash,
		LeafCount:  uint32(len(leaves)),
		LeafIndex:  msg.LeafIndex,
		Leaf:       wire.CFLeaf(leaf.Bytes()),
		LeafBranch: leafBranch,
		Tx:         txs[leaf.TxIndex].MsgTx(),
		TxBranch:   entry.txBranch(int(leaf.TxIndex)),
	}

	if reply.Leaf.Spent() {
		// The spend journal lists the outputs the block's inputs spend,
		// in order, the coinbase left out.
		if leaf.TxIndex == 0 {
			peerLog.Errorf("Spent output leaf in the coinbase of %v", msg.BlockHash)
			return
		}
		spent := int(leaf.Index)
		for _, tx := range txs[1:leaf.TxIndex] {
			spent += len(tx.MsgTx().TxIn)
		}
		prevOut := &txs[leaf.TxIndex].MsgTx().TxIn[leaf.Index].PreviousOutPoint
		prevBlock, prevMerkles := block, entry.merkles
		if stxos[spent].Height != block.Height() {
			// Only the kept block's Merkle tree is kept with its
			// leaves, so reading the block that created the output is
			// charged on every request.
			sp.addBanScore(0, cfTreePrevBlockBanScore, "getcfproof spent block")
			prevBlock, err = sp.server.chain.BlockByHeight(stxos[spent].Height)
			if err != nil {
				peerLog.Errorf("Error reading the block of %v: %v", prevOut, err)
				return
			}
			prevMerkles = blockchain.BuildMerkleTreeStore(prevBlock.Transactions())
		}
		prevTxs := prevBlock.Transactions()
		found := false
		for i, tx := range prevTxs {
			if tx.Hash().IsEqual(&prevOut.Hash) {
				reply.PrevBlockHash = *prevBlock.Hash()
				reply.PrevTxIndex = uint32(i)
				reply.PrevTx = tx.MsgTx()
				reply.PrevTxBranch = blockchain.MerkleBranch(prevMerkles, i)
				found = true
				break
			}
		}
		if !found {
			peerLog.Errorf("No transaction %v in block %v at height %d",
				prevOut.Hash, prevBlock.Hash(), stxos[spent].Height)
			return
		}
	}
	// Wait for the reply to be sent before handling anything else from
	// the peer, so that each peer has at most one reply queued.
	done := make(chan struct{}, 1)
	sp.QueueMessage(reply, done)
	<-done
}

// OnGetCFilters is invoked when a peer receives a getcfilters bitcoin message.
func (sp *serverPeer) OnGetCFilters(_ *peer.Peer, msg *wire.MsgGetCFilters) {
	// Ignore the request when the index of the filter type asked for is not
	// maintained. A peer can send this regardless of the services we
	// advertise, so this must be checked rather than assumed.
	index := sp.server.filterIndexFor(msg.FilterType)
	if index == nil {
		peerLog.Debugf("Ignoring getcfilters from %s: no index for filter "+
			"type %v", sp, msg.FilterType)
		return
	}

	// Ignore getcfilters requests if not in sync.
	if !sp.server.syncManager.IsCurrent() {
		return
	}

	hashes, err := sp.server.chain.HeightToHashRange(
		int32(msg.StartHeight), &msg.StopHash, wire.MaxGetCFiltersReqRange,
	)
	if err != nil {
		peerLog.Debugf("Invalid getcfilters request: %v", err)
		return
	}

	// Create []*chainhash.Hash from []chainhash.Hash to pass to
	// FiltersByBlockHashes.
	hashPtrs := make([]*chainhash.Hash, len(hashes))
	for i := range hashes {
		hashPtrs[i] = &hashes[i]
	}

	filters, err := index.FiltersByBlockHashes(
		hashPtrs, msg.FilterType,
	)
	if err != nil {
		peerLog.Errorf("Error retrieving cfilters: %v", err)
		return
	}

	for i, filterBytes := range filters {
		if len(filterBytes) == 0 {
			peerLog.Warnf("Could not obtain cfilter for %v",
				hashes[i])
			return
		}

		filterMsg := wire.NewMsgCFilter(
			msg.FilterType, &hashes[i], filterBytes,
		)
		sp.QueueMessage(filterMsg, nil)
	}
}

// OnGetCFHeaders is invoked when a peer receives a getcfheader bitcoin message.
func (sp *serverPeer) OnGetCFHeaders(_ *peer.Peer, msg *wire.MsgGetCFHeaders) {
	// Ignore the request when the index of the filter type asked for is not
	// maintained.
	index := sp.server.filterIndexFor(msg.FilterType)
	if index == nil {
		peerLog.Debugf("Ignoring getcfheaders from %s: no index for filter "+
			"type %v", sp, msg.FilterType)
		return
	}

	// Ignore getcfilterheader requests if not in sync.
	if !sp.server.syncManager.IsCurrent() {
		return
	}

	startHeight := int32(msg.StartHeight)
	maxResults := wire.MaxCFHeadersPerMsg

	// If StartHeight is positive, fetch the predecessor block hash so we
	// can populate the PrevFilterHeader field.
	if msg.StartHeight > 0 {
		startHeight--
		maxResults++
	}

	// Fetch the hashes from the block index.
	hashList, err := sp.server.chain.HeightToHashRange(
		startHeight, &msg.StopHash, maxResults,
	)
	if err != nil {
		peerLog.Debugf("Invalid getcfheaders request: %v", err)
	}

	// This is possible if StartHeight is one greater that the height of
	// StopHash, and we pull a valid range of hashes including the previous
	// filter header.
	if len(hashList) == 0 || (msg.StartHeight > 0 && len(hashList) == 1) {
		peerLog.Debug("No results for getcfheaders request")
		return
	}

	// Create []*chainhash.Hash from []chainhash.Hash to pass to
	// FilterHeadersByBlockHashes.
	hashPtrs := make([]*chainhash.Hash, len(hashList))
	for i := range hashList {
		hashPtrs[i] = &hashList[i]
	}

	// Fetch the raw filter hash bytes from the database for all blocks.
	filterHashes, err := index.FilterHashesByBlockHashes(
		hashPtrs, msg.FilterType,
	)
	if err != nil {
		peerLog.Errorf("Error retrieving cfilter hashes: %v", err)
		return
	}

	// Generate cfheaders message and send it.
	headersMsg := wire.NewMsgCFHeaders()

	// Populate the PrevFilterHeader field.
	if msg.StartHeight > 0 {
		prevBlockHash := &hashList[0]

		// Fetch the raw committed filter header bytes from the
		// database.
		headerBytes, err := index.FilterHeaderByBlockHash(
			prevBlockHash, msg.FilterType)
		if err != nil {
			peerLog.Errorf("Error retrieving CF header: %v", err)
			return
		}
		if len(headerBytes) == 0 {
			peerLog.Warnf("Could not obtain CF header for %v", prevBlockHash)
			return
		}

		// Deserialize the hash into PrevFilterHeader.
		err = headersMsg.PrevFilterHeader.SetBytes(headerBytes)
		if err != nil {
			peerLog.Warnf("Committed filter header deserialize "+
				"failed: %v", err)
			return
		}

		hashList = hashList[1:]
		filterHashes = filterHashes[1:]
	}

	// Populate HeaderHashes.
	for i, hashBytes := range filterHashes {
		if len(hashBytes) == 0 {
			peerLog.Warnf("Could not obtain CF hash for %v", hashList[i])
			return
		}

		// Deserialize the hash.
		filterHash, err := chainhash.NewHash(hashBytes)
		if err != nil {
			peerLog.Warnf("Committed filter hash deserialize "+
				"failed: %v", err)
			return
		}

		_ = headersMsg.AddCFHash(filterHash)
	}

	headersMsg.FilterType = msg.FilterType
	headersMsg.StopHash = msg.StopHash

	sp.QueueMessage(headersMsg, nil)
}

// OnGetCFCheckpt is invoked when a peer receives a getcfcheckpt bitcoin message.
func (sp *serverPeer) OnGetCFCheckpt(_ *peer.Peer, msg *wire.MsgGetCFCheckpt) {
	// Ignore the request when the index of the filter type asked for is not
	// maintained.
	index := sp.server.filterIndexFor(msg.FilterType)
	if index == nil {
		peerLog.Debugf("Ignoring getcfcheckpt from %s: no index for filter "+
			"type %v", sp, msg.FilterType)
		return
	}

	// Ignore getcfcheckpt requests if not in sync.
	if !sp.server.syncManager.IsCurrent() {
		return
	}

	// Now that we know the client is fetching a filter that we know of,
	// we'll fetch the block hashes at each check point interval so we can
	// compare against our cache, and create new check points if necessary.
	blockHashes, err := sp.server.chain.IntervalBlockHashes(
		&msg.StopHash, wire.CFCheckptInterval,
	)
	if err != nil {
		peerLog.Debugf("Invalid getcfilters request: %v", err)
		return
	}

	checkptMsg := wire.NewMsgCFCheckpt(
		msg.FilterType, &msg.StopHash, len(blockHashes),
	)

	// Fetch the current existing cache so we can decide if we need to
	// extend it or if its adequate as is.
	sp.server.cfCheckptCachesMtx.RLock()
	checkptCache := sp.server.cfCheckptCaches[msg.FilterType]

	// If the set of block hashes is beyond the current size of the cache,
	// then we'll expand the size of the cache and also retain the write
	// lock.
	var updateCache bool
	if len(blockHashes) > len(checkptCache) {
		// Now that we know we'll need to modify the size of the cache,
		// we'll release the read lock and grab the write lock to
		// possibly expand the cache size.
		sp.server.cfCheckptCachesMtx.RUnlock()

		sp.server.cfCheckptCachesMtx.Lock()
		defer sp.server.cfCheckptCachesMtx.Unlock()

		// Now that we have the write lock, we'll check again as it's
		// possible that the cache has already been expanded.
		checkptCache = sp.server.cfCheckptCaches[msg.FilterType]

		// If we still need to expand the cache, then We'll mark that
		// we need to update the cache for below and also expand the
		// size of the cache in place.
		if len(blockHashes) > len(checkptCache) {
			updateCache = true

			additionalLength := len(blockHashes) - len(checkptCache)
			newEntries := make([]cfHeaderKV, additionalLength)

			peerLog.Infof("Growing size of checkpoint cache from %v to %v "+
				"block hashes", len(checkptCache), len(blockHashes))

			checkptCache = append(
				sp.server.cfCheckptCaches[msg.FilterType],
				newEntries...,
			)
		}
	} else {
		// Otherwise, we'll hold onto the read lock for the remainder
		// of this method.
		defer sp.server.cfCheckptCachesMtx.RUnlock()

		peerLog.Tracef("Serving stale cache of size %v",
			len(checkptCache))
	}

	// Now that we know the cache is of an appropriate size, we'll iterate
	// backwards until the find the block hash. We do this as it's possible
	// a re-org has occurred so items in the db are now in the main china
	// while the cache has been partially invalidated.
	var forkIdx int
	for forkIdx = len(blockHashes); forkIdx > 0; forkIdx-- {
		if checkptCache[forkIdx-1].blockHash == blockHashes[forkIdx-1] {
			break
		}
	}

	// Now that we know the how much of the cache is relevant for this
	// query, we'll populate our check point message with the cache as is.
	// Shortly below, we'll populate the new elements of the cache.
	for i := range forkIdx {
		_ = checkptMsg.AddCFHeader(&checkptCache[i].filterHeader)
	}

	// We'll now collect the set of hashes that are beyond our cache so we
	// can look up the filter headers to populate the final cache.
	blockHashPtrs := make([]*chainhash.Hash, 0, len(blockHashes)-forkIdx)
	for i := forkIdx; i < len(blockHashes); i++ {
		blockHashPtrs = append(blockHashPtrs, &blockHashes[i])
	}
	filterHeaders, err := index.FilterHeadersByBlockHashes(
		blockHashPtrs, msg.FilterType,
	)
	if err != nil {
		peerLog.Errorf("Error retrieving cfilter headers: %v", err)
		return
	}

	// Now that we have the full set of filter headers, we'll add them to
	// the checkpoint message, and also update our cache in line.
	for i, filterHeaderBytes := range filterHeaders {
		if len(filterHeaderBytes) == 0 {
			peerLog.Warnf("Could not obtain CF header for %v",
				blockHashPtrs[i])
			return
		}

		filterHeader, err := chainhash.NewHash(filterHeaderBytes)
		if err != nil {
			peerLog.Warnf("Committed filter header deserialize "+
				"failed: %v", err)
			return
		}

		_ = checkptMsg.AddCFHeader(filterHeader)

		// If the new main chain is longer than what's in the cache,
		// then we'll override it beyond the fork point.
		if updateCache {
			checkptCache[forkIdx+i] = cfHeaderKV{
				blockHash:    blockHashes[forkIdx+i],
				filterHeader: *filterHeader,
			}
		}
	}

	// Finally, we'll update the cache if we need to, and send the final
	// message back to the requesting peer.
	if updateCache {
		sp.server.cfCheckptCaches[msg.FilterType] = checkptCache
	}

	sp.QueueMessage(checkptMsg, nil)
}

// OnGetSHV is invoked when a peer receives a getshv bitcoin message.  It
// answers with one shv message holding one entry per request, in order, each
// with a status (CHIP-2026-02).
func (sp *serverPeer) OnGetSHV(_ *peer.Peer, msg *wire.MsgGetSHV) {
	// A node that does not advertise SHV ignores the request without a
	// word, as CHIP-2026-02 has it.
	index := sp.server.shvIndex
	if index == nil || sp.server.services&wire.SFNodeSHV == 0 {
		peerLog.Debugf("Ignoring getshv from %s: SHV is disabled", sp)
		return
	}

	// A getshv message of more requests than it may hold is answered with
	// no entries and, as in BCHN, adds 20 to the peer's ban score.
	if msg.TooMany() {
		peerLog.Debugf("getshv with %d requests from %s",
			msg.TotalRequests(), sp)
		sp.addBanScore(20, 0, "getshv with more than "+
			strconv.Itoa(wire.MaxSHVRequestsPerMsg)+" requests")
		if sp.Connected() {
			done := make(chan struct{}, 1)
			sp.QueueMessage(wire.NewMsgSHV(), done)
			<-done
		}
		return
	}

	// A request the index can't answer, as while it fails to come in
	// step with the chain, gets an shv message with no entries, so the
	// peer isn't left waiting for a reply that never comes.
	responses, ok := index.responses(msg.Requests)
	if !ok {
		peerLog.Debugf("Answering getshv from %s with no entries: SHV "+
			"index is not in step", sp)
		responses = nil
	}
	// Wait for the reply to be sent before handling anything else from
	// the peer, so that each peer has at most one reply queued.
	done := make(chan struct{}, 1)
	sp.QueueMessage(wire.NewMsgSHV(responses...), done)
	<-done
}

// enforceNodeBloomFlag disconnects the peer if the server is not configured to
// allow bloom filters.  Additionally, if the peer has negotiated to a protocol
// version  that is high enough to observe the bloom filter service support bit,
// it will be banned since it is intentionally violating the protocol.
func (sp *serverPeer) enforceNodeBloomFlag(cmd string) bool {
	if sp.server.services&wire.SFNodeBloom != wire.SFNodeBloom {
		// Ban the peer if the protocol version is high enough that the
		// peer is knowingly violating the protocol and banning is
		// enabled.
		//
		// NOTE: Even though the addBanScore function already examines
		// whether or not banning is enabled, it is checked here as well
		// to ensure the violation is logged and the peer is
		// disconnected regardless.
		if sp.ProtocolVersion() >= wire.BIP0111Version &&
			!cfg.DisableBanning {

			// Disconnect the peer regardless of whether it was
			// banned.
			sp.addBanScore(100, 0, cmd)
			sp.Disconnect()
			return false
		}

		// Disconnect the peer regardless of protocol version or banning
		// state.
		peerLog.Debugf("%s sent an unsupported %s request -- "+
			"disconnecting", sp, cmd)
		sp.Disconnect()
		return false
	}

	return true
}

// OnFeeFilter is invoked when a peer receives a feefilter bitcoin message and
// is used by remote peers to request that no transactions which have a fee rate
// lower than provided value are inventoried to them.  The peer will be
// disconnected if an invalid fee filter value is provided.
func (sp *serverPeer) OnFeeFilter(_ *peer.Peer, msg *wire.MsgFeeFilter) {
	// Check that the passed minimum fee is a valid amount.
	if msg.MinFee < 0 || msg.MinFee > bchutil.MaxSatoshi {
		peerLog.Debugf("Peer %v sent an invalid feefilter '%v' -- "+
			"disconnecting", sp, bchutil.Amount(msg.MinFee))
		sp.Disconnect()
		return
	}

	atomic.StoreInt64(&sp.feeFilter, msg.MinFee)
}

// OnFilterAdd is invoked when a peer receives a filteradd bitcoin
// message and is used by remote peers to add data to an already loaded bloom
// filter.  The peer will be disconnected if the server is not configured to
// allow bloom filters.  Without a loaded filter the data is ignored: as in
// BCHN, a peer that loaded no filter has one that matches everything, which
// additions do not change.
func (sp *serverPeer) OnFilterAdd(_ *peer.Peer, msg *wire.MsgFilterAdd) {
	// Disconnect and/or ban depending on the node bloom services flag and
	// negotiated protocol version.
	if !sp.enforceNodeBloomFlag(msg.Command()) {
		return
	}

	sp.filter.Add(msg.Data)
}

// OnFilterClear is invoked when a peer receives a filterclear bitcoin
// message and is used by remote peers to clear an already loaded bloom filter.
// As in BCHN, the peer is then sent every transaction, whether or not it had a
// filter loaded and whether or not the server allows bloom filters.
func (sp *serverPeer) OnFilterClear(_ *peer.Peer, _ *wire.MsgFilterClear) {
	sp.filter.Unload()
	sp.setDisableRelayTx(false)
}

// OnFilterLoad is invoked when a peer receives a filterload bitcoin
// message and it used to load a bloom filter that should be used for
// delivering merkle blocks and associated transactions that match the filter.
// The peer will be disconnected if the server is not configured to allow bloom
// filters.
func (sp *serverPeer) OnFilterLoad(_ *peer.Peer, msg *wire.MsgFilterLoad) {
	// Disconnect and/or ban depending on the node bloom services flag and
	// negotiated protocol version.
	if !sp.enforceNodeBloomFlag(msg.Command()) {
		return
	}

	sp.setDisableRelayTx(false)

	sp.filter.Reload(msg)
}

// OnGetAddr is invoked when a peer receives a getaddr bitcoin message
// and is used to provide the peer with known addresses from the address
// manager.
func (sp *serverPeer) OnGetAddr(_ *peer.Peer, msg *wire.MsgGetAddr) {
	// Don't return any addresses when running on the simulation and regression
	// test networks.  This helps prevent the networks from becoming another
	// public test network since they will not be able to learn about other
	// peers that have not specifically been provided.
	if cfg.SimNet || cfg.RegressionTest {
		return
	}

	// Do not accept getaddr requests from outbound peers.  This reduces
	// fingerprinting attacks.
	if !sp.Inbound() {
		peerLog.Debugf("Ignoring getaddr request from outbound peer %v", sp)
		return
	}

	// Only allow one getaddr request per connection to discourage
	// address stamping of inv announcements.
	if sp.sentAddrs {
		peerLog.Debugf("Ignoring repeated getaddr request from peer %v", sp)
		return
	}
	sp.sentAddrs = true

	// Get the current known addresses from the address manager.
	addrCache := sp.server.addrManager.AddressCache()

	// Add our best net address for peers to discover us. If the port
	// is 0 that indicates no worthy address was found, therefore
	// we do not broadcast it. We also must trim the cache by one
	// entry if we insert a record to prevent sending past the max
	// send size.
	bestAddress := sp.server.addrManager.GetBestLocalAddress(sp.NA())
	if bestAddress.Port != 0 {
		if len(addrCache) > 0 {
			addrCache = addrCache[1:]
		}
		addrCache = append(addrCache, bestAddress)
	}

	// Push the addresses.
	sp.pushAddrMsg(addrCache)
}

// OnAddr is invoked when a peer receives an addr bitcoin message and is
// used to notify the server about advertised addresses.
func (sp *serverPeer) OnAddr(_ *peer.Peer, msg *wire.MsgAddr) {
	// Ignore addresses when running on the simulation and regression test
	// networks.  This helps prevent the networks from becoming another public
	// test network since they will not be able to learn about other peers that
	// have not specifically been provided.
	if cfg.SimNet || cfg.RegressionTest {
		return
	}

	// Ignore old style addresses which don't include a timestamp.
	if sp.ProtocolVersion() < wire.NetAddressTimeVersion {
		return
	}

	// A message that has no addresses is invalid.
	if len(msg.AddrList) == 0 {
		peerLog.Errorf("Command [%s] from %s does not contain any addresses",
			msg.Command(), sp.Peer)
		sp.Disconnect()
		return
	}

	addrs := make([]*wire.NetAddressV2, 0, len(msg.AddrList))
	for _, na := range msg.AddrList {
		addrs = append(addrs, wire.NetAddressV2FromLegacy(na))
	}
	sp.addAddresses(addrs)
}

// OnAddrV2 is invoked when a peer receives an addrv2 message and is used to
// notify the server about advertised addresses.  Addresses of unknown networks
// were already skipped, so the list may be empty.
func (sp *serverPeer) OnAddrV2(_ *peer.Peer, msg *wire.MsgAddrV2) {
	// Ignore addresses on the simulation and regression test networks like
	// OnAddr does.
	if cfg.SimNet || cfg.RegressionTest {
		return
	}

	sp.addAddresses(msg.AddrList)
}

// addAddresses adds the addresses a peer advertised to the address manager.
func (sp *serverPeer) addAddresses(addrs []*wire.NetAddressV2) {
	for _, na := range addrs {
		// Don't add more address if we're disconnecting.
		if !sp.Connected() {
			return
		}

		// Set the timestamp to 5 days ago if it's more than 24 hours
		// in the future so this address is one of the first to be
		// removed when space is needed.
		now := time.Now()
		if na.Timestamp.After(now.Add(time.Minute * 10)) {
			na.Timestamp = now.Add(-1 * time.Hour * 24 * 5)
		}
	}

	// Add addresses to known addresses for this peer.
	sp.addKnownAddresses(addrs)

	// Add addresses to server address manager.  The address manager handles
	// the details of things such as preventing duplicate addresses, max
	// addresses, and last seen updates.
	// XXX bitcoind gives a 2 hour time penalty here, do we want to do the
	// same?
	sp.server.addrManager.AddAddresses(addrs, sp.NA())
}

// maxReadRejectReasonLen is the length in bytes of the longest reject reason
// BCHN reads (MAX_REJECT_MESSAGE_LENGTH, validation.h:130).
const maxReadRejectReasonLen = 111

// OnReject logs the reject messages received from the remote peer at debug
// level, as BCHN logs them only with -debug=net (net_processing.cpp:2025-2049).
// BCHN reads at most 12 bytes of the command and 111 of the reason, and logs a
// reject with a longer one as unparseable, so this does too.  The command and
// the reason are quoted, so the peer's text can't start a log line of its own.
func (sp *serverPeer) OnReject(p *peer.Peer, msg *wire.MsgReject) {
	if len(msg.Cmd) > wire.CommandSize ||
		len(msg.Reason) > maxReadRejectReasonLen {

		peerLog.Debugf("Unparseable reject message received from peer %s",
			p)
		return
	}
	hash := ""
	if msg.Cmd == wire.CmdBlock || msg.Cmd == wire.CmdTx {
		hash = ", hash: " + msg.Hash.String()
	}
	peerLog.Debugf("Received reject message from peer %s, command: %q, "+
		"code: %s, reason: %q%s", p, msg.Cmd, msg.Code, msg.Reason, hash)
}

// OnNotFound logs all not found messages received from the remote peer and
// passes them to the sync manager.
func (sp *serverPeer) OnNotFound(p *peer.Peer, msg *wire.MsgNotFound) {
	peerLog.Warnf("Received not found message from peer %s, %d not found invs", p, len(msg.InvList))
	sp.server.syncManager.QueueNotFound(msg, sp.Peer)
}

// OnRead is invoked when a peer receives a message and it is used to update
// the bytes received by the server.
func (sp *serverPeer) OnRead(_ *peer.Peer, bytesRead int, msg wire.Message, err error) {
	sp.server.AddBytesReceived(uint64(bytesRead))
}

// OnWrite is invoked when a peer sends a message and it is used to update
// the bytes sent by the server.
func (sp *serverPeer) OnWrite(_ *peer.Peer, bytesWritten int, msg wire.Message, err error) {
	sp.server.AddBytesSent(uint64(bytesWritten))
}

// randomUint16Number returns a random uint16 in a specified input range.  Note
// that the range is in zeroth ordering; if you pass it 1800, you will get
// values from 0 to 1800.
func randomUint16Number(max uint16) uint16 {
	// In order to avoid modulo bias and ensure every possible outcome in
	// [0, max) has equal probability, the random number must be sampled
	// from a random source that has a range limited to a multiple of the
	// modulus.
	var randomNumber uint16
	var limitRange = (math.MaxUint16 / max) * max
	for {
		_ = binary.Read(rand.Reader, binary.LittleEndian, &randomNumber)
		if randomNumber < limitRange {
			return (randomNumber % max)
		}
	}
}

// AddRebroadcastInventory adds 'iv' to the list of inventories to be
// rebroadcasted at random intervals until they show up in a block.
func (s *server) AddRebroadcastInventory(iv *wire.InvVect, data interface{}) {
	// Ignore if shutting down.
	if atomic.LoadInt32(&s.shutdown) != 0 {
		return
	}

	s.modifyRebroadcastInv <- broadcastInventoryAdd{invVect: iv, data: data}
}

// RemoveRebroadcastInventory removes 'iv' from the list of items to be
// rebroadcasted if present.
func (s *server) RemoveRebroadcastInventory(iv *wire.InvVect) {
	// Ignore if shutting down.
	if atomic.LoadInt32(&s.shutdown) != 0 {
		return
	}

	s.modifyRebroadcastInv <- broadcastInventoryDel(iv)
}

// relayTransactions generates and relays inventory vectors for all of the
// passed transactions to all connected peers.
func (s *server) relayTransactions(txns []*mempool.TxDesc) {
	// Put them in the open interval of the mempool filters too.
	s.queueMempoolTxs(txns)

	for _, txD := range txns {
		iv := wire.NewInvVect(wire.InvTypeTx, txD.Tx.Hash())
		s.RelayInventory(iv, txD)
	}
}

// AnnounceNewTransactions generates and relays inventory vectors and notifies
// both websocket and getblocktemplate long poll clients of the passed
// transactions.  This function should be called whenever new transactions
// are added to the mempool.
func (s *server) AnnounceNewTransactions(txns []*mempool.TxDesc) {
	// Generate and relay inventory vectors for all newly accepted
	// transactions.
	s.relayTransactions(txns)

	// Notify both websocket and getblocktemplate long poll clients of all
	// newly accepted transactions.
	if s.rpcServer != nil {
		s.rpcServer.NotifyNewTransactions(txns)
	}

	// Notify the gRPC server of the new transaction.
	if s.gRPCServer != nil {
		s.gRPCServer.NotifyNewTransactions(txns)
	}
}

// Transaction has one confirmation on the main chain. Now we can mark it as no
// longer needing rebroadcasting.
func (s *server) TransactionConfirmed(tx *bchutil.Tx) {
	// Rebroadcasting is only necessary when the RPC server is active.
	if s.rpcServer == nil {
		return
	}

	iv := wire.NewInvVect(wire.InvTypeTx, tx.Hash())
	s.RemoveRebroadcastInventory(iv)
}

// Misbehaving adds score to the ban score of the connected peer p, which sent
// an invalid transaction or block, as BCHN's Misbehaving does
// (net_processing.cpp:894-918).  It does so from a goroutine, as the sync
// manager calls this from its block handler, which must not wait for the peer
// handler.
//
// This function is safe for concurrent access and is part of the
// netsync.PeerNotifier interface implementation.
func (s *server) Misbehaving(p *peer.Peer, score uint32, reason string) {
	go s.punishPeer(p, score, reason)
}

// punishPeer adds score to the ban score of the connected peer p.  Whitelisted
// and persistent peers and --nobanning are left to addBanScore.
func (s *server) punishPeer(p *peer.Peer, score uint32, reason string) {
	reply := make(chan []*serverPeer, 1)
	connected, ok := queryPeerHandler(s, getPeersMsg{reply: reply}, reply)
	if !ok {
		return
	}
	for _, sp := range connected {
		if sp.Peer != p {
			continue
		}
		sp.addBanScore(score, 0, reason)
		return
	}
}

// pushTxMsg sends a tx message for the provided transaction hash to the
// connected peer.  An error is returned if the transaction hash is not known.
func (s *server) pushTxMsg(sp *serverPeer, hash *chainhash.Hash, doneChan chan<- struct{},
	waitChan <-chan struct{}, encoding wire.MessageEncoding) error {

	// Attempt to fetch the requested transaction from the pool.  A
	// call could be made to check for existence first, but simply trying
	// to fetch a missing transaction results in the same behavior.
	tx, err := s.txMemPool.FetchTransaction(hash)
	if err != nil {
		peerLog.Tracef("Unable to fetch tx %v from transaction "+
			"pool: %v", hash, err)

		if doneChan != nil {
			doneChan <- struct{}{}
		}
		return err
	}

	// Once we have fetched data wait for any previous operation to finish.
	if waitChan != nil {
		<-waitChan
	}

	sp.QueueMessageWithEncoding(tx.MsgTx(), doneChan, encoding)

	return nil
}

// AnnounceDSProof relays the inventory of a double spend proof that became
// associated with the memory pool transaction tx and notifies the RPC
// clients.
func (s *server) AnnounceDSProof(proof *wire.MsgDSProof, tx *bchutil.Tx) {
	// The memory pool calls this from the sync manager and peer handlers,
	// which must not wait for the peer handler, so the relay must not
	// block.
	hash := proof.ProofHash()
	iv := wire.NewInvVect(wire.InvTypeDSProof, &hash)
	go func() {
		select {
		case s.relayInv <- relayMsg{invVect: iv, data: tx}:
		case <-s.quit:
		}
	}()

	if s.rpcServer != nil {
		s.rpcServer.NotifyDSProof(proof, tx)
	}
	if s.gRPCServer != nil {
		s.gRPCServer.NotifyDSProof(proof, tx)
	}
}

// wantsDSProof returns whether the peer is told about a double spend proof
// for the memory pool transaction tx: it must accept transactions and, with
// a bloom filter loaded, the filter must match tx.
func (sp *serverPeer) wantsDSProof(tx *bchutil.Tx) bool {
	if sp.relayTxDisabled() {
		return false
	}
	return !sp.filter.IsLoaded() || sp.filter.MatchTxAndUpdate(tx)
}

// onBadDSProofs increases the ban score of the peers that sent orphan double
// spend proofs that turned out invalid.
func (s *server) onBadDSProofs(peers []mempool.Tag) {
	s.addDSProofBanScore(peers, 10, 0, "bad-dsproof")
}

// addDSProofBanScore increases the ban score of the connected peers with the
// passed ids by the persistent and transient scores times the number of times
// their id is passed, with one increase per peer.
func (s *server) addDSProofBanScore(peers []mempool.Tag, persistent, transient uint32, reason string) {
	counts := make(map[mempool.Tag]uint32, len(peers))
	for _, id := range peers {
		counts[id]++
	}
	go func() {
		// Buffered, so the peer handler's answer cannot block when this
		// gives up on shutdown.
		reply := make(chan []*serverPeer, 1)
		select {
		case s.query <- getPeersMsg{reply: reply}:
		case <-s.quit:
			return
		}
		var connected []*serverPeer
		select {
		case connected = <-reply:
		case <-s.quit:
			return
		}
		for _, sp := range connected {
			if n, ok := counts[mempool.Tag(sp.ID())]; ok {
				sp.addBanScore(n*persistent, n*transient, reason)
			}
		}
	}()
}

// dsProofCleanupHandler expires orphan double spend proofs every minute and
// increases the ban score of the peers that sent them.
//
// It must be run as a goroutine.
func (s *server) dsProofCleanupHandler() {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
out:
	for {
		select {
		case <-ticker.C:
			s.expireDSProofOrphansOnce(s.txMemPool.ExpireDSProofOrphans)
		case <-s.quit:
			break out
		}
	}
	s.wg.Done()
}

// maxDSProofExpiryScore is the most one expiry of orphan double spend proofs
// adds to the ban score of a peer.  As the score halves every minute and the
// expiry runs once a minute, expired orphans alone keep a peer's score below
// twice this, half the default ban threshold.
const maxDSProofExpiryScore = defaultBanThreshold / 4

// expireDSProofOrphansOnce expires orphan double spend proofs with expire and
// increases the ban score of the peers that sent them by one per orphan, and
// by at most maxDSProofExpiryScore per peer.  The score decays and is bounded,
// as an honest peer's proofs can expire here when this node's policy is
// stricter than the peer's, as many at once as the sender of the double
// spends likes.
func (s *server) expireDSProofOrphansOnce(expire func() []mempool.Tag) {
	counts := make(map[mempool.Tag]int)
	var blamed []mempool.Tag
	for _, id := range expire() {
		if counts[id] < maxDSProofExpiryScore {
			counts[id]++
			blamed = append(blamed, id)
		}
	}
	if len(blamed) > 0 {
		s.addDSProofBanScore(blamed, 0, 1, "dsproof-orphan-expired")
	}
}

// pushDSProofMsg sends a dsproof-beta message for the provided proof hash to
// the connected peer.  An error is returned if the proof is not known.
func (s *server) pushDSProofMsg(sp *serverPeer, hash *chainhash.Hash, doneChan chan<- struct{},
	waitChan <-chan struct{}, encoding wire.MessageEncoding) error {

	var proof *wire.MsgDSProof
	err := errors.New("double spend proofs are disabled")
	if !cfg.NoDoubleSpendProof {
		proof, err = s.txMemPool.FetchDSProof(hash)
	}
	if err != nil {
		peerLog.Tracef("Unable to fetch double spend proof %v: %v", hash, err)
		if doneChan != nil {
			doneChan <- struct{}{}
		}
		return err
	}

	// Once we have fetched data wait for any previous operation to finish.
	if waitChan != nil {
		<-waitChan
	}

	sp.QueueMessageWithEncoding(proof, doneChan, encoding)

	return nil
}

// pushBlockMsg sends a block message for the provided block hash to the
// connected peer.  An error is returned if the block hash is not known, or the
// block is not to be sent.
func (s *server) pushBlockMsg(sp *serverPeer, hash *chainhash.Hash, doneChan chan<- struct{},
	waitChan <-chan struct{}, encoding wire.MessageEncoding) error {

	if err := s.checkBlockToSend(sp, hash); err != nil {
		peerLog.Tracef("Not sending requested block hash %v: %v", hash,
			err)

		if doneChan != nil {
			doneChan <- struct{}{}
		}
		return err
	}

	// Fetch the raw block bytes from the database.
	var blockBytes []byte
	err := sp.server.db.View(func(dbTx database.Tx) error {
		var err error
		blockBytes, err = dbTx.FetchBlock(hash)
		return err
	})
	if err != nil {
		peerLog.Tracef("Unable to fetch requested block hash %v: %v",
			hash, err)

		if doneChan != nil {
			doneChan <- struct{}{}
		}
		return err
	}

	// Deserialize the block.
	var msgBlock wire.MsgBlock
	err = msgBlock.Deserialize(bytes.NewReader(blockBytes))
	if err != nil {
		peerLog.Tracef("Unable to deserialize requested block hash "+
			"%v: %v", hash, err)

		if doneChan != nil {
			doneChan <- struct{}{}
		}
		return err
	}

	// Once we have fetched data wait for any previous operation to finish.
	if waitChan != nil {
		<-waitChan
	}

	// We only send the channel for this message if we aren't sending
	// an inv straight after.
	var dc chan<- struct{}
	continueHash := sp.continueHash
	sendInv := continueHash != nil && continueHash.IsEqual(hash)
	if !sendInv {
		dc = doneChan
	}
	sp.QueueMessageWithEncoding(&msgBlock, dc, encoding)

	// When the peer requests the final block that was advertised in
	// response to a getblocks message which requested more blocks than
	// would fit into a single message, send it a new inventory message
	// to trigger it to issue another getblocks message for the next
	// batch of inventory.
	if sendInv {
		best := sp.server.chain.BestSnapshot()
		invMsg := wire.NewMsgInvSizeHint(1)
		iv := wire.NewInvVect(wire.InvTypeBlock, &best.Hash)
		_ = invMsg.AddInvVect(iv)
		sp.QueueMessage(invMsg, doneChan)
		sp.continueHash = nil
	}
	return nil
}

// pushCmpctBlockMsg sends a cmpctblock message for the provided block hash to the
// connected peer.  An error is returned if the block hash is not known, or the
// block is not to be sent.
func (s *server) pushCmpctBlockMsg(sp *serverPeer, hash *chainhash.Hash, doneChan chan<- struct{},
	waitChan <-chan struct{}, encoding wire.MessageEncoding) error {

	// This comes first, so a block relayed before it was processed is sent
	// as the tip it became.
	if err := s.checkBlockToSend(sp, hash); err != nil {
		peerLog.Tracef("Not sending requested cmpctblock hash %v: %v",
			hash, err)

		if doneChan != nil {
			doneChan <- struct{}{}
		}
		return err
	}

	// A block more than maxCmpctBlockDepth below the tip is sent in full,
	// as in BCHN, which also spares building a compact block for it.  A
	// block that is not in the main chain counts as one.
	height, err := sp.server.chain.BlockHeightByHash(hash)
	if err != nil ||
		height < sp.server.chain.BestSnapshot().Height-maxCmpctBlockDepth {

		return s.pushBlockMsg(sp, hash, doneChan, waitChan, encoding)
	}

	// Fetch the raw block bytes from the database.
	var blockBytes []byte
	err = sp.server.db.View(func(dbTx database.Tx) error {
		var err error
		blockBytes, err = dbTx.FetchBlock(hash)
		return err
	})
	if err != nil {
		peerLog.Tracef("Unable to fetch requested block hash %v: %v",
			hash, err)

		if doneChan != nil {
			doneChan <- struct{}{}
		}
		return err
	}

	// Deserialize the block.
	var msgBlock wire.MsgBlock
	err = msgBlock.Deserialize(bytes.NewReader(blockBytes))
	if err != nil {
		peerLog.Tracef("Unable to deserialize requested block hash "+
			"%v: %v", hash, err)

		if doneChan != nil {
			doneChan <- struct{}{}
		}
		return err
	}

	// Only the block's transactions are looked up in the peer's known
	// inventory, so the cost is bounded by the block.
	txHashes, err := msgBlock.TxHashes()
	var cmpctBlock *wire.MsgCmpctBlock
	if err == nil {
		cmpctBlock, err = wire.NewMsgCmpctBlockFromBlockHashes(&msgBlock,
			txHashes, sp.KnownTxs(txHashes))
	}
	if err != nil {
		peerLog.Tracef("Unable to build requested cmpctblock hash "+
			"%v: %v", hash, err)

		if doneChan != nil {
			doneChan <- struct{}{}
		}
		return err
	}

	// Once we have fetched data wait for any previous operation to finish.
	if waitChan != nil {
		<-waitChan
	}

	sp.QueueMessageWithEncoding(cmpctBlock, doneChan, encoding)
	return nil
}

// pushMerkleBlockMsg sends a merkleblock message for the provided block hash to
// the connected peer.  A peer that loaded no filter is sent the block as a
// filter that matches everything would select it, as BCHN gives every peer
// such a filter until it loads one.  An error is returned if the block hash is
// not known.
func (s *server) pushMerkleBlockMsg(sp *serverPeer, hash *chainhash.Hash,
	doneChan chan<- struct{}, waitChan <-chan struct{}, encoding wire.MessageEncoding) error {

	// Fetch the raw block bytes from the database.
	blk, err := sp.server.chain.BlockByHash(hash)
	if err != nil {
		peerLog.Tracef("Unable to fetch requested block hash %v: %v",
			hash, err)

		if doneChan != nil {
			doneChan <- struct{}{}
		}
		return err
	}

	// Generate a merkle block by filtering the requested block according
	// to the filter for the peer.  A filter with no data matches
	// everything.
	filter := sp.filter
	if !filter.IsLoaded() {
		filter = bloom.LoadFilter(wire.NewMsgFilterLoad(nil, 0, 0,
			wire.BloomUpdateNone))
	}
	merkle, matchedTxIndices := bloom.NewMerkleBlock(blk, filter)

	// Once we have fetched data wait for any previous operation to finish.
	if waitChan != nil {
		<-waitChan
	}

	// Send the merkleblock.  Only send the done channel with this message
	// if no transactions will be sent afterwards.
	var dc chan<- struct{}
	if len(matchedTxIndices) == 0 {
		dc = doneChan
	}
	sp.QueueMessage(merkle, dc)
	doneChanQueued := dc != nil

	// Finally, send any matched transactions.
	blkTransactions := blk.MsgBlock().Transactions
	for i, txIndex := range matchedTxIndices {
		// Only send the done channel on the final transaction.
		var dc chan<- struct{}
		if i == len(matchedTxIndices)-1 {
			dc = doneChan
		}
		if txIndex >= uint32(len(blkTransactions)) {
			continue
		}
		sp.QueueMessageWithEncoding(blkTransactions[txIndex], dc, encoding)
		if dc != nil {
			doneChanQueued = true
		}
	}

	// The caller blocks until the done channel is signalled, so signal it here
	// if the message that would have carried it was skipped by the bounds
	// check above.  Leaving it unsignalled hangs the peer's input handler
	// permanently while the connection stays open.
	if doneChan != nil && !doneChanQueued {
		doneChan <- struct{}{}
	}

	return nil
}

// handleUpdatePeerHeights updates the heights of all peers who were known to
// announce a block we recently accepted.
func (s *server) handleUpdatePeerHeights(state *peerState, umsg updatePeerHeightsMsg) {
	state.forAllPeers(func(sp *serverPeer) {
		// The origin peer should already have the updated height.
		if sp.Peer == umsg.originPeer {
			return
		}

		// This is a pointer to the underlying memory which doesn't
		// change.
		latestBlkHash := sp.LastAnnouncedBlock()

		// Skip this peer if it hasn't recently announced any new blocks.
		if latestBlkHash == nil {
			return
		}

		// If the peer has recently announced a block, and this block
		// matches our newly accepted block, then update their block
		// height.
		if *latestBlkHash == *umsg.newHash {
			sp.UpdateLastBlockHeight(umsg.newHeight)
			sp.UpdateLastAnnouncedBlock(nil)
		}
	})
}

// handleAddPeerMsg deals with adding new peers.  It is invoked from the
// peerHandler goroutine.
func (s *server) handleAddPeerMsg(state *peerState, sp *serverPeer) bool {
	if sp == nil || !sp.Connected() {
		return false
	}

	// Disconnect peers with unwanted user agents.
	if sp.HasUndesiredUserAgent(s.agentBlacklist, s.agentWhitelist) {
		sp.Disconnect()
		return false
	}

	// Ignore new peers if we're shutting down.
	if atomic.LoadInt32(&s.shutdown) != 0 {
		srvrLog.Infof("New peer %s ignored - server is shutting down", sp)
		sp.Disconnect()
		return false
	}

	// Disconnect banned peers.  As in BCHN, a ban doesn't apply to a peer
	// the user chose: a persistent one, which would otherwise be dialed
	// again and again, or a whitelisted one.
	host, _, err := net.SplitHostPort(sp.Addr())
	if err != nil {
		srvrLog.Debugf("can't split hostport %v", err)
		sp.Disconnect()
		return false
	}
	if banEnd, banned := s.bans.bannedUntil(host, time.Now()); banned &&
		!sp.persistent && !sp.isWhitelisted {

		srvrLog.Debugf("Peer %s is banned for another %v - disconnecting",
			host, time.Until(banEnd))
		sp.Disconnect()
		return false
	}

	// Limit max number of total peers per ip.  A local address is not
	// limited, as inbound onion peers usually come from it.
	if !isLocalHost(host) && state.CountIP(host) >= cfg.MaxPeersPerIP {
		srvrLog.Infof("Max peers per IP reached [%d] - disconnecting peer %s",
			cfg.MaxPeersPerIP, sp)
		sp.Disconnect()

		return false
	}

	// Limit max number of inbound peers, which keeps slots for the
	// outbound peers the connection manager maintains.
	if sp.Inbound() && len(state.inboundPeers) >= maxInboundPeers() {
		srvrLog.Infof("Max inbound peers reached [%d] - disconnecting "+
			"peer %s", maxInboundPeers(), sp)
		sp.Disconnect()
		return false
	}

	// Limit max number of total peers.  Persistent peers are not limited.
	if !sp.persistent && state.CountLimited() >= cfg.MaxPeers {
		srvrLog.Infof("Max peers reached [%d] - disconnecting peer %s",
			cfg.MaxPeers, sp)
		sp.Disconnect()
		return false
	}

	// Add the new peer and start it.
	srvrLog.Debugf("New peer %s", sp)

	if sp.Inbound() {
		state.inboundPeers[sp.ID()] = sp
		state.connectionCount[host]++
	} else {
		state.outboundGroups[addrmgr.GroupKey(sp.NA())]++

		if sp.persistent {
			state.persistentPeers[sp.ID()] = sp
		} else {
			state.outboundPeers[sp.ID()] = sp
			state.connectionCount[host]++
		}
	}

	// Update the address' last seen time if the peer has acknowledged
	// our version and has sent us its version as well.
	if sp.VerAckReceived() && sp.VersionKnown() && sp.NA() != nil {
		s.addrManager.Connected(sp.NA())
	}

	// Signal the sync manager this peer is a new sync candidate.  This
	// handler must not wait for the sync manager, which may be waiting for
	// it to take a relayed inventory.
	go s.syncManager.NewPeer(sp.Peer, nil)

	// Update the address manager and request known addresses from the
	// remote peer for outbound connections. This is skipped when running
	// on the simulation and regression test networks since they are only
	// intended to connect to specified peers and actively avoid advertising
	// and connecting to discovered peers.
	if !cfg.SimNet && !cfg.RegressionTest && !sp.Inbound() {
		// Advertise the local address when the server accepts incoming
		// connections and it believes itself to be close to the best
		// known tip.  The sync manager is asked in another goroutine,
		// for the same reason.
		if !cfg.DisableListen {
			go func() {
				if !s.syncManager.IsCurrent() {
					return
				}
				// Get address that best matches.
				lna := s.addrManager.GetBestLocalAddress(sp.NA())
				if addrmgr.IsRoutable(lna) {
					// Filter addresses the peer already knows
					// about.
					addresses := []*wire.NetAddressV2{lna}
					sp.pushAddrMsg(addresses)
				}
			}()
		}

		// Request known addresses if the server address manager needs
		// more and the peer has a protocol version new enough to
		// include a timestamp with addresses.
		hasTimestamp := sp.ProtocolVersion() >= wire.NetAddressTimeVersion
		if s.addrManager.NeedMoreAddresses() && hasTimestamp {
			sp.QueueMessage(wire.NewMsgGetAddr(), nil)
		}

		// Mark the address as a known good address.
		s.addrManager.Good(sp.NA())
	}

	return true
}

// handleDonePeerMsg deals with peers that have signalled they are done.  It is
// invoked from the peerHandler goroutine.
func (s *server) handleDonePeerMsg(state *peerState, sp *serverPeer) {
	var list map[int32]*serverPeer

	if sp.persistent {
		list = state.persistentPeers
	} else if sp.Inbound() {
		list = state.inboundPeers
	} else {
		list = state.outboundPeers
	}

	// Regardless of whether the peer was found in our list, we'll inform
	// our connection manager about the disconnection. This can happen if we
	// process a peer's `done` message before its `add`.
	if !sp.Inbound() {
		if sp.persistent {
			s.connManager.Disconnect(sp.connReq.ID())
		} else {
			s.connManager.Remove(sp.connReq.ID())
			go s.connManager.NewConnReq()
		}
	}

	// If this peer was one of the peers we sent the sendcmpct announce
	// message to then delete it, which frees its direct relay slot.
	delete(state.directRelayPeers, sp.ID())

	if _, ok := list[sp.ID()]; ok {
		if !sp.Inbound() && sp.VersionKnown() {
			state.outboundGroups[addrmgr.GroupKey(sp.NA())]--
		}

		delete(list, sp.ID())
		state.removeIP(sp)

		srvrLog.Debugf("Removed peer %s", sp)
	}
}

// handleBanPeerMsg deals with banning peers.  It is invoked from the
// peerHandler goroutine.
func (s *server) handleBanPeerMsg(sp *serverPeer) {
	host, _, err := net.SplitHostPort(sp.Addr())
	if err != nil {
		srvrLog.Debugf("can't split ban peer %s %v", sp.Addr(), err)
		return
	}
	direction := directionString(sp.Inbound())

	// A local address is not banned, as in BCHN: inbound onion peers
	// usually come from it, through the Tor daemon, so one misbehaving
	// peer would shut out the others.  The peer is disconnected all the
	// same.
	if isLocalHost(host) {
		srvrLog.Infof("Not banning local peer %s (%s)", sp, direction)
		return
	}
	srvrLog.Infof("Banned peer %s (%s) for %v", host, direction,
		cfg.BanDuration)
	now := time.Now()
	s.bans.banPeer(host, now, now.Add(cfg.BanDuration))
}

// handleRelayInvMsg deals with relaying inventory to peers that are not already
// known to have it.  It is invoked from the peerHandler goroutine.
func (s *server) handleRelayInvMsg(state *peerState, msg relayMsg) {
	// Track the disposition of transaction relay so an operator can tell the
	// difference between a transaction that propagated and one that was
	// accepted into the local mempool but silently dropped by every peer's
	// filters.  Without this the latter is invisible: the submitting client
	// receives a txid, the transaction sits in the mempool, and it never
	// reaches the network.
	isTx := msg.invVect.Type == wire.InvTypeTx
	var connected, relayed, relayDisabled, feeFiltered, bloomFiltered int

	// The tx hashes of a relayed block are computed once for all peers.
	var blockTxHashes []chainhash.Hash
	if block, ok := msg.data.(*wire.MsgBlock); ok &&
		msg.invVect.Type == wire.InvTypeBlock {

		s.setRecentBlock(block)
	}

	state.forAllPeers(func(sp *serverPeer) {
		if !sp.Connected() {
			return
		}
		connected++

		// If the inventory is a block we'll check some flags set on the
		// remote peer to see if we should do some special relaying or
		// just drop it into the inv queue with everything else.
		if msg.invVect.Type == wire.InvTypeBlock {
			block, ok := msg.data.(*wire.MsgBlock)
			if !ok {
				peerLog.Warnf("Underlying data for block" +
					" is not a block")
				return
			}

			// If the peer wants direct compact block relay we will set it to
			// him right away rather than sending an inv message, when it
			// doesn't have the block and is known to have the header of its
			// parent, as BCHN does (net_processing.cpp:4358-4413).  The block
			// is announced as below otherwise.
			blockHash := block.BlockHash()
			blockInv := wire.NewInvVect(wire.InvTypeBlock, &blockHash)
			if sp.WantsDirectBlockRelay() {
				// We need to check if the peer already has this block before
				// pushing it to them.
				if !sp.HasKnownInventory(blockInv) &&
					sp.knowsBlock(&block.Header.PrevBlock) {

					if blockTxHashes == nil {
						blockTxHashes, _ = block.TxHashes()
					}
					cmpctBlock, err := wire.NewMsgCmpctBlockFromBlockHashes(block,
						blockTxHashes, sp.KnownTxs(blockTxHashes))
					if err != nil {
						peerLog.Tracef("Unable to build requested cmpctblock hash "+
							"%v: %v", block.BlockHash(), err)
						return
					}
					sp.QueueMessage(cmpctBlock, nil)
					sp.sentHeaderTo(&blockHash)
					return
				}
			}

			// If the peer wants us to send block headers instead of inv messages
			// then we'll send the header here rather than the inv message, when
			// the peer doesn't have the block and is known to have the header of
			// its parent, as BCHN does (net_processing.cpp:4358-4371).  It
			// could not connect the header otherwise, so the block is announced
			// with an inv.
			if sp.WantsHeaders() && !sp.HasKnownInventory(blockInv) &&
				sp.knowsBlock(&block.Header.PrevBlock) {

				msgHeaders := wire.NewMsgHeaders()
				if err := msgHeaders.AddBlockHeader(&block.Header); err != nil {
					peerLog.Errorf("Failed to add block"+
						" header: %v", err)
					return
				}
				sp.AddKnownInventory(blockInv)
				sp.QueueMessage(msgHeaders, nil)
				sp.sentHeaderTo(&blockHash)
				return
			}
		}

		if msg.invVect.Type == wire.InvTypeTx {
			// Don't relay the transaction to the peer when it has
			// transaction relaying disabled.
			if sp.relayTxDisabled() {
				relayDisabled++
				return
			}

			txD, ok := msg.data.(*mempool.TxDesc)
			if !ok {
				peerLog.Warnf("Underlying data for tx inv "+
					"relay is not a *mempool.TxDesc: %T",
					msg.data)
				return
			}

			// Don't relay the transaction if the transaction fee-per-kb
			// is less than the peer's feefilter.
			feeFilter := atomic.LoadInt64(&sp.feeFilter)
			if feeFilter > 0 && txD.FeePerKB < feeFilter {
				peerLog.Debugf("Not relaying transaction %v to peer %s: "+
					"fee rate %d sat/kB is below the peer's fee filter of "+
					"%d sat/kB", txD.Tx.Hash(), sp, txD.FeePerKB, feeFilter)
				feeFiltered++
				return
			}

			// Don't relay the transaction if there is a bloom
			// filter loaded and the transaction doesn't match it.
			if sp.filter.IsLoaded() {
				if !sp.filter.MatchTxAndUpdate(txD.Tx) {
					bloomFiltered++
					return
				}
			}
		}

		if msg.invVect.Type == wire.InvTypeDSProof {
			tx, ok := msg.data.(*bchutil.Tx)
			if !ok {
				peerLog.Warnf("Underlying data for dsproof inv "+
					"relay is not a *bchutil.Tx: %T", msg.data)
				return
			}
			if !sp.wantsDSProof(tx) {
				return
			}
		}

		// Queue the inventory to be relayed with the next batch.
		// It will be ignored if the peer is already known to
		// have the inventory.
		sp.QueueInventory(msg.invVect)
		relayed++
	})

	// A transaction that was announced to no peer at all will not propagate,
	// even though it was accepted into the mempool and the submitting client
	// was handed a txid.  The most common cause is a fee rate below every
	// peer's advertised fee filter.  Warn so this is diagnosable rather than
	// silent.
	if isTx && relayed == 0 {
		if txD, ok := msg.data.(*mempool.TxDesc); ok {
			srvrLog.Warnf("Transaction %v (%d sat/kB) was not relayed to any "+
				"of %d connected peers (%d below peer fee filter, %d relay "+
				"disabled, %d bloom filtered). It is in the local mempool but "+
				"will not propagate unless a peer requests it.",
				txD.Tx.Hash(), txD.FeePerKB, connected, feeFiltered,
				relayDisabled, bloomFiltered)
		}
	}
}

// handleRelayCmpctBlock deals with direct relaying a compact block to
// peers which both want a compact block and accept direct relay, and are known
// to have the header of the block's parent, as BCHN's NewPoWValidBlock relays
// one (net_processing.cpp:1035-1042).
func (s *server) handleRelayCmpctBlock(state *peerState, msg *wire.MsgCmpctBlock) {
	blockHash := msg.BlockHash()
	iv := wire.NewInvVect(wire.InvTypeBlock, &blockHash)
	state.forAllPeers(func(sp *serverPeer) {
		if sp.WantsCompactBlocks() && sp.WantsDirectBlockRelay() &&
			sp.ProtocolVersion() >= wire.NoValidationRelayVersion && !sp.HasKnownInventory(iv) &&
			sp.knowsBlock(&msg.Header.PrevBlock) {

			sp.AddKnownInventory(iv)
			sp.QueueMessage(msg, nil)
			sp.sentHeaderTo(&blockHash)
		}
	})
}

// handleMaybeAddDirectRelayPeer gives the peer a direct relay slot if one is
// free and the peer is still connected.  A peer turned away at the peer limit
// can ask after its disconnect was handled, and its slot would then never be
// freed.  It is invoked from the peerHandler goroutine.
func (s *server) handleMaybeAddDirectRelayPeer(state *peerState, amsg *maybeAddDirectRelayPeerMsg) {
	if amsg.peer.Connected() && len(state.directRelayPeers) < maxDirectRelayPeers {
		state.directRelayPeers[amsg.peer.ID()] = amsg.peer
		amsg.response <- true
	} else {
		amsg.response <- false
	}
}

// handleBroadcastMsg deals with broadcasting messages to peers.  It is invoked
// from the peerHandler goroutine.
func (s *server) handleBroadcastMsg(state *peerState, bmsg *broadcastMsg) {
	state.forAllPeers(func(sp *serverPeer) {
		if !sp.Connected() {
			return
		}

		if slices.Contains(bmsg.excludePeers, sp) {
			return
		}

		sp.QueueMessage(bmsg.message, nil)
	})
}

type getConnCountMsg struct {
	reply chan int32
}

type getPeersMsg struct {
	reply chan []*serverPeer
}

// disconnectBannedMsg asks the peer handler to disconnect the peers that are
// banned.
type disconnectBannedMsg struct {
	reply chan struct{}
}

type getOutboundGroup struct {
	key   string
	reply chan int
}

type getAddedNodesMsg struct {
	reply chan []*serverPeer
}

type disconnectNodeMsg struct {
	cmp   func(*serverPeer) bool
	reply chan error
}

type connectNodeMsg struct {
	addr      string
	permanent bool
	reply     chan error
}

type removeNodeMsg struct {
	cmp   func(*serverPeer) bool
	reply chan error
}

// handleQuery is the central handler for all queries and commands from other
// goroutines related to peer state.
func (s *server) handleQuery(state *peerState, querymsg interface{}) {
	switch msg := querymsg.(type) {
	case getConnCountMsg:
		nconnected := int32(0)
		state.forAllPeers(func(sp *serverPeer) {
			if sp.Connected() {
				nconnected++
			}
		})
		msg.reply <- nconnected

	case getPeersMsg:
		peers := make([]*serverPeer, 0, state.Count())
		state.forAllPeers(func(sp *serverPeer) {
			if !sp.Connected() {
				return
			}
			peers = append(peers, sp)
		})
		msg.reply <- peers

	case connectNodeMsg:
		// TODO: duplicate oneshots?
		// Limit max number of total peers.  Persistent peers are not
		// limited, as in handleAddPeerMsg.
		if !msg.permanent && state.CountLimited() >= cfg.MaxPeers {
			msg.reply <- errors.New("max peers reached")
			return
		}
		for _, peer := range state.persistentPeers {
			if peer.Addr() == msg.addr {
				if msg.permanent {
					msg.reply <- errors.New("peer already connected")
				} else {
					msg.reply <- errors.New("peer exists as a permanent peer")
				}
				return
			}
		}

		netAddr, err := addrStringToNetAddr(msg.addr)
		if err != nil {
			msg.reply <- err
			return
		}

		// TODO: if too many, nuke a non-perm peer.
		go s.connManager.Connect(&connmgr.ConnReq{
			Addr:      netAddr,
			Permanent: msg.permanent,
		})
		msg.reply <- nil
	case removeNodeMsg:
		found := disconnectPeer(state.persistentPeers, msg.cmp, func(sp *serverPeer) {
			// Keep group counts ok since we remove from
			// the list now.
			state.outboundGroups[addrmgr.GroupKey(sp.NA())]--
		})

		if found {
			msg.reply <- nil
		} else {
			msg.reply <- errors.New("peer not found")
		}
	case getOutboundGroup:
		count, ok := state.outboundGroups[msg.key]
		if ok {
			msg.reply <- count
		} else {
			msg.reply <- 0
		}
	// Request a list of the persistent (added) peers.
	case getAddedNodesMsg:
		// Respond with a slice of the relevant peers.
		peers := make([]*serverPeer, 0, len(state.persistentPeers))
		for _, sp := range state.persistentPeers {
			peers = append(peers, sp)
		}
		msg.reply <- peers
	case disconnectBannedMsg:
		now := time.Now()
		state.forAllPeers(func(sp *serverPeer) {
			host, _, err := net.SplitHostPort(sp.Addr())
			if err != nil {
				return
			}
			if _, banned := s.bans.bannedUntil(host, now); banned {
				srvrLog.Infof("Disconnecting banned peer %s", sp)
				sp.Disconnect()
			}
		})
		msg.reply <- struct{}{}

	case disconnectNodeMsg:
		// Check inbound peers.  The per-IP count of a peer is lowered
		// now, as it is removed from its list, which its done message
		// then does not find it in.
		found := disconnectPeer(state.inboundPeers, msg.cmp, state.removeIP)
		if found {
			msg.reply <- nil
			return
		}

		// Check outbound peers.
		found = disconnectPeer(state.outboundPeers, msg.cmp, func(sp *serverPeer) {
			// Keep group and per-IP counts ok since we remove
			// from the list now.
			state.outboundGroups[addrmgr.GroupKey(sp.NA())]--
			state.removeIP(sp)
		})
		if found {
			// If there are multiple outbound connections to the same
			// ip:port, continue disconnecting them all until no such
			// peers are found.
			for found {
				found = disconnectPeer(state.outboundPeers, msg.cmp, func(sp *serverPeer) {
					state.outboundGroups[addrmgr.GroupKey(sp.NA())]--
					state.removeIP(sp)
				})
			}
			msg.reply <- nil
			return
		}

		msg.reply <- errors.New("peer not found")
	}
}

// disconnectPeer attempts to drop the connection of a targeted peer in the
// passed peer list. Targets are identified via usage of the passed
// `compareFunc`, which should return `true` if the passed peer is the target
// peer. This function returns true on success and false if the peer is unable
// to be located. If the peer is found, and the passed callback: `whenFound`
// isn't nil, we call it with the peer as the argument before it is removed
// from the peerList, and is disconnected from the server.
func disconnectPeer(peerList map[int32]*serverPeer, compareFunc func(*serverPeer) bool, whenFound func(*serverPeer)) bool {
	for addr, peer := range peerList {
		if compareFunc(peer) {
			if whenFound != nil {
				whenFound(peer)
			}

			// This is ok because we are not continuing
			// to iterate so won't corrupt the loop.
			delete(peerList, addr)
			peer.Disconnect()
			return true
		}
	}
	return false
}

// newPeerConfig returns the configuration for the given serverPeer.
func newPeerConfig(sp *serverPeer) *peer.Config {
	return &peer.Config{
		Listeners: peer.MessageListeners{
			OnVersion:      sp.OnVersion,
			OnVerAck:       sp.OnVerAck,
			OnXVersion:     sp.OnXVersion,
			OnMemPool:      sp.OnMemPool,
			OnTx:           sp.OnTx,
			OnBlock:        sp.OnBlock,
			OnCmpctBlock:   sp.OnCmpctBlock,
			OnBlockTxns:    sp.OnBlockTxns,
			OnGetBlockTxns: sp.OnGetBlockTxns,
			OnInv:          sp.OnInv,
			OnHeaders:      sp.OnHeaders,
			OnGetData:      sp.OnGetData,
			OnGetBlocks:    sp.OnGetBlocks,
			OnGetHeaders:   sp.OnGetHeaders,
			OnGetCFilters:  sp.OnGetCFilters,
			OnGetCFHeaders: sp.OnGetCFHeaders,
			OnGetCFCheckpt: sp.OnGetCFCheckpt,
			OnGetCFMempool: sp.OnGetCFMemPool,
			OnGetSHV:       sp.OnGetSHV,
			OnGetCFRange:   sp.OnGetCFRange,
			OnGetCFProof:   sp.OnGetCFProof,
			OnSendMpFilter: sp.OnSendMpFilter,
			OnGetMpFilters: sp.OnGetMpFilters,
			OnGetMpTxs:     sp.OnGetMpTxs,
			OnFeeFilter:    sp.OnFeeFilter,
			OnFilterAdd:    sp.OnFilterAdd,
			OnFilterClear:  sp.OnFilterClear,
			OnFilterLoad:   sp.OnFilterLoad,
			OnGetAddr:      sp.OnGetAddr,
			OnAddr:         sp.OnAddr,
			OnAddrV2:       sp.OnAddrV2,
			OnRead:         sp.OnRead,
			OnWrite:        sp.OnWrite,
			OnReject:       sp.OnReject,
			OnNotFound:     sp.OnNotFound,
			OnDSProof:      sp.OnDSProof,
		},
		AddrMe:            addrMe,
		NewestBlock:       sp.newestBlock,
		HostToNetAddress:  sp.server.addrManager.HostToNetAddress,
		Proxy:             cfg.Proxy,
		UserAgentName:     userAgentName,
		UserAgentVersion:  userAgentVersion,
		UserAgentComments: cfg.UserAgentComments,
		ChainParams:       sp.server.chainParams,
		Services:          sp.server.services,
		DisableRelayTx:    cfg.BlocksOnly,
		ProtocolVersion:   peer.MaxProtocolVersion,
		TrickleInterval:   cfg.TrickleInterval,
		MaxKnownInventory: uint((max(cfg.ExcessiveBlockSize, minMessageLimitsBlockSize) / 1000000) * peer.DefaultMaxKnownInventory),
	}
}

// inboundPeerConnected is invoked by the connection manager when a new inbound
// connection is established.  It initializes a new inbound server peer
// instance, associates it with the connection, and starts a goroutine to wait
// for disconnection.
//
// Connection limits and bans are applied before the handshake is started, so
// connections that would not be kept are closed without doing any further
// work.  The checks in handleAddPeerMsg still apply once the handshake
// completes.
func (s *server) inboundPeerConnected(conn net.Conn) {
	remoteAddr := conn.RemoteAddr()
	whitelisted := isWhitelisted(remoteAddr)
	var release func()
	if !whitelisted {
		release = s.admitInbound(remoteAddr)
		if release == nil {
			conn.Close()
			return
		}
	}

	sp := newServerPeer(s, false)
	sp.isWhitelisted = whitelisted
	sp.releaseInbound = release
	sp.Peer = peer.NewInboundPeer(newPeerConfig(sp))
	sp.AssociateConnection(conn)
	go s.peerDoneHandler(sp)
}

// isLocalHost returns whether host is a local address (loopback, or in
// 0.0.0.0/8), as BCHN's CNetAddr::IsLocal.  Inbound onion peers come from one
// when the Tor daemon runs on the same host, as it usually does.
func isLocalHost(host string) bool {
	ip := net.ParseIP(host)
	return ip != nil && addrmgr.IsLocal(&wire.NetAddress{IP: ip})
}

// targetOutboundPeers returns the number of outbound peers the connection
// manager maintains: --targetoutboundpeers, but no more than --maxpeers.
func targetOutboundPeers() uint32 {
	return min(cfg.TargetOutboundPeers, uint32(cfg.MaxPeers))
}

// maxInboundPeers returns the most inbound peers kept: --maxpeers less the
// outbound peers the connection manager maintains, so that inbound peers
// cannot take their slots, as BCHN keeps slots for its outbound connections.
func maxInboundPeers() int {
	return cfg.MaxPeers - int(targetOutboundPeers())
}

// admitInbound applies connection limits and bans to a new inbound connection
// from the provided address before its handshake is started.  It returns nil
// when the connection must be refused.  Otherwise the connection is counted
// until the returned function is called, which must happen once the peer has
// disconnected.  Calling the returned function more than once has no effect.
//
// Refusals are logged at the debug level since a remote host may redial
// repeatedly.  The checks in handleAddPeerMsg still apply once the handshake
// completes.
func (s *server) admitInbound(addr net.Addr) func() {
	host, _, err := net.SplitHostPort(addr.String())
	if err != nil {
		srvrLog.Debugf("can't split hostport %v", err)
		return nil
	}

	if banEnd, banned := s.bans.bannedUntil(host, time.Now()); banned {
		srvrLog.Debugf("Inbound connection from %s refused - banned for "+
			"another %v", host, time.Until(banEnd))
		return nil
	}

	s.inboundMtx.Lock()
	defer s.inboundMtx.Unlock()

	if !isLocalHost(host) && s.inboundHosts[host] >= cfg.MaxPeersPerIP {
		srvrLog.Debugf("Inbound connection from %s refused - max peers "+
			"per IP reached [%d]", host, cfg.MaxPeersPerIP)
		return nil
	}
	if s.inboundTotal >= maxInboundPeers() {
		srvrLog.Debugf("Inbound connection from %s refused - max inbound "+
			"peers reached [%d]", host, maxInboundPeers())
		return nil
	}

	s.inboundHosts[host]++
	s.inboundTotal++

	var once sync.Once
	return func() {
		once.Do(func() {
			s.inboundMtx.Lock()
			s.inboundTotal--
			s.inboundHosts[host]--
			if s.inboundHosts[host] <= 0 {
				delete(s.inboundHosts, host)
			}
			s.inboundMtx.Unlock()
		})
	}
}

// outboundPeerConnected is invoked by the connection manager when a new
// outbound connection is established.  It initializes a new outbound server
// peer instance, associates it with the relevant state such as the connection
// request instance and the connection itself, and finally notifies the address
// manager of the attempt.
func (s *server) outboundPeerConnected(c *connmgr.ConnReq, conn net.Conn) {
	sp := newServerPeer(s, c.Permanent)
	p, err := peer.NewOutboundPeer(newPeerConfig(sp), c.Addr.String())
	if err != nil {
		srvrLog.Debugf("Cannot create outbound peer %s: %v", c.Addr, err)
		if c.Permanent {
			s.connManager.Disconnect(c.ID())
		} else {
			s.connManager.Remove(c.ID())
			go s.connManager.NewConnReq()
		}
		return
	}
	sp.Peer = p
	sp.connReq = c
	sp.isWhitelisted = isWhitelisted(conn.RemoteAddr())
	sp.AssociateConnection(conn)
	go s.peerDoneHandler(sp)
}

// peerDoneHandler handles peer disconnects by notifying the server that it's
// done along with other performing other desirable cleanup.
func (s *server) peerDoneHandler(sp *serverPeer) {
	sp.WaitForDisconnect()

	// Release the slot held by inbound connections so a new connection
	// may take its place.  This is done before notifying the peerHandler so
	// a blocked send can't hold the slot.  As a result, a new connection
	// from the same host may be admitted just before the peerHandler lowers
	// its connection count, in which case the check in handleAddPeerMsg may
	// still refuse it.
	if sp.releaseInbound != nil {
		sp.releaseInbound()
	}

	// The peer handler takes no done peers once the server quits.
	select {
	case s.donePeers <- sp:
	case <-s.quit:
	}

	// Only tell sync manager we are gone if we ever told it we existed.
	if sp.VerAckReceived() {
		s.syncManager.DonePeer(sp.Peer, nil)

		// Evict any remaining orphans that were sent by the peer.
		numEvicted := s.txMemPool.RemoveOrphansByTag(mempool.Tag(sp.ID()))
		if numEvicted > 0 {
			txmpLog.Debugf("Evicted %d %s from peer %v (id %d)",
				numEvicted, pickNoun(numEvicted, "orphan",
					"orphans"), sp, sp.ID())
		}

		// And its orphan double spend proofs, so that a peer cannot
		// renew its limits for them by reconnecting.
		numEvicted = s.txMemPool.RemoveDSProofOrphansByTag(mempool.Tag(sp.ID()))
		if numEvicted > 0 {
			txmpLog.Debugf("Evicted %d orphan double spend %s from "+
				"peer %v (id %d)", numEvicted, pickNoun(numEvicted,
				"proof", "proofs"), sp, sp.ID())
		}
	}
	close(sp.quit)
}

// peerHandler is used to handle peer operations such as adding and removing
// peers to and from the server, banning peers, and broadcasting messages to
// peers.  It must be run in a goroutine.
func (s *server) peerHandler() {
	// Start the address manager and sync manager, both of which are needed
	// by peers.  This is done here since their lifecycle is closely tied
	// to this handler and rather than adding more channels to synchronize
	// things, it's easier and slightly faster to simply start and stop them
	// in this handler.
	s.addrManager.Start()
	s.syncManager.Start()

	srvrLog.Tracef("Starting peer handler")

	state := &peerState{
		inboundPeers:     make(map[int32]*serverPeer),
		persistentPeers:  make(map[int32]*serverPeer),
		outboundPeers:    make(map[int32]*serverPeer),
		directRelayPeers: make(map[int32]*serverPeer),
		outboundGroups:   make(map[string]int),
		connectionCount:  make(map[string]int),
	}

	if !cfg.DisableDNSSeed {
		// Add peers discovered through DNS to the address manager.
		connmgr.SeedFromDNS(activeNetParams.Params, defaultRequiredServices,
			bchdLookup, func(addrs []*wire.NetAddress) {
				// Bitcoind uses a lookup of the dns seeder here. This
				// is rather strange since the values looked up by the
				// DNS seed lookups will vary quite a lot.
				// to replicate this behaviour we put all addresses as
				// having come from the first one.
				addrsV2 := make([]*wire.NetAddressV2, 0, len(addrs))
				for _, na := range addrs {
					addrsV2 = append(addrsV2,
						wire.NetAddressV2FromLegacy(na))
				}
				s.addrManager.AddAddresses(addrsV2, addrsV2[0])
			})
	}
	go s.connManager.Start()

	banSweep := time.NewTicker(banSweepInterval)
	defer banSweep.Stop()

out:
	for {
		select {
		// New peers connected to the server.
		case p := <-s.newPeers:
			s.handleAddPeerMsg(state, p)

		// Disconnected peers.
		case p := <-s.donePeers:
			s.handleDonePeerMsg(state, p)

		// Block accepted in mainchain or orphan, update peer height.
		case umsg := <-s.peerHeightsUpdate:
			s.handleUpdatePeerHeights(state, umsg)

		// Peer to ban.
		case p := <-s.banPeers:
			s.handleBanPeerMsg(p)

		// New inventory to potentially be relayed to other peers.
		case invMsg := <-s.relayInv:
			s.handleRelayInvMsg(state, invMsg)

		// A compact block to relay. This should only be sent to peers
		// which want compact blocks and with version >= 70015
		case msgCmpctBlock := <-s.relayCmpctBlock:
			s.handleRelayCmpctBlock(state, msgCmpctBlock)

		// Message to broadcast to all connected peers except those
		// which are excluded by the message.
		case bmsg := <-s.broadcast:
			s.handleBroadcastMsg(state, &bmsg)

		case qmsg := <-s.query:
			s.handleQuery(state, qmsg)

		case amsg := <-s.maybeAddDirectRelayPeer:
			s.handleMaybeAddDirectRelayPeer(state, amsg)

		case <-banSweep.C:
			s.bans.sweep(time.Now())

		case <-s.quit:
			// Disconnect all peers on server shutdown.
			state.forAllPeers(func(sp *serverPeer) {
				srvrLog.Tracef("Shutdown peer %s", sp)
				sp.Disconnect()
			})
			break out
		}
	}

	srvrLog.Info("Stopping: connManager")
	s.connManager.Stop()
	srvrLog.Info("Stopped: connManager")
	srvrLog.Info("Stopping: syncManager")
	_ = s.syncManager.Stop()
	srvrLog.Info("Stopped: syncManager")
	srvrLog.Info("Stopping: addrManger")
	_ = s.addrManager.Stop()
	srvrLog.Info("Stopped: addrManager")

	// Drain channels before exiting so nothing is left waiting around
	// to send.
cleanup:
	for {
		select {
		case <-s.newPeers:
		case <-s.donePeers:
		case <-s.peerHeightsUpdate:
		case <-s.relayInv:
		case <-s.broadcast:
		case <-s.query:
		default:
			break cleanup
		}
	}
	s.wg.Done()
	srvrLog.Info("Peer handler complete")
}

// AddPeer adds a new peer that has already been connected to the server.  Once
// the server is shutting down it returns without adding it, as the peer
// handler then takes no more peers.
func (s *server) AddPeer(sp *serverPeer) {
	select {
	case s.newPeers <- sp:
	case <-s.quit:
	}
}

// BanPeer bans a peer that has already been connected to the server by ip.
// Once the server is shutting down it returns without banning it, as the peer
// handler then takes no more bans.
func (s *server) BanPeer(sp *serverPeer) {
	select {
	case s.banPeers <- sp:
	case <-s.quit:
	}
}

// RelayInventory relays the passed inventory vector to all connected peers
// that are not already known to have it.  Once the server is shutting down it
// returns without relaying, as the peer handler no longer takes relays: the
// sync manager it stops on its way out could otherwise be left waiting.
func (s *server) RelayInventory(invVect *wire.InvVect, data interface{}) {
	select {
	case s.relayInv <- relayMsg{invVect: invVect, data: data}:
	case <-s.quit:
	}
}

// BroadcastMessage sends msg to all peers currently connected to the server
// except those in the passed peers to exclude.  Once the server is shutting
// down it returns without sending it, as the peer handler then takes no more
// broadcasts.
func (s *server) BroadcastMessage(msg wire.Message, exclPeers ...*serverPeer) {
	bmsg := broadcastMsg{message: msg, excludePeers: exclPeers}
	select {
	case s.broadcast <- bmsg:
	case <-s.quit:
	}
}

// queryPeerHandler sends msg, a query whose answer comes on reply, to the peer
// handler and returns the answer and true.  Once the server is shutting down
// it returns the zero value and false, as the peer handler then answers no
// more queries.  reply must be buffered, so the peer handler's answer cannot
// block when this gives up.
func queryPeerHandler[T any](s *server, msg interface{}, reply chan T) (T, bool) {
	var none T
	select {
	case s.query <- msg:
	case <-s.quit:
		return none, false
	}
	select {
	case answer := <-reply:
		return answer, true
	case <-s.quit:
		return none, false
	}
}

// ConnectedCount returns the number of currently connected peers, or 0 once
// the server is shutting down.
func (s *server) ConnectedCount() int32 {
	replyChan := make(chan int32, 1)
	count, _ := queryPeerHandler(s, getConnCountMsg{reply: replyChan},
		replyChan)
	return count
}

// OutboundGroupCount returns the number of peers connected to the given
// outbound group key, or 0 once the server is shutting down.
func (s *server) OutboundGroupCount(key string) int {
	replyChan := make(chan int, 1)
	count, _ := queryPeerHandler(s,
		getOutboundGroup{key: key, reply: replyChan}, replyChan)
	return count
}

// AddBytesSent adds the passed number of bytes to the total bytes sent counter
// for the server.  It is safe for concurrent access.
func (s *server) AddBytesSent(bytesSent uint64) {
	atomic.AddUint64(&s.bytesSent, bytesSent)
}

// AddBytesReceived adds the passed number of bytes to the total bytes received
// counter for the server.  It is safe for concurrent access.
func (s *server) AddBytesReceived(bytesReceived uint64) {
	atomic.AddUint64(&s.bytesReceived, bytesReceived)
}

// NetTotals returns the sum of all bytes received and sent across the network
// for all peers.  It is safe for concurrent access.
func (s *server) NetTotals() (uint64, uint64) {
	return atomic.LoadUint64(&s.bytesReceived),
		atomic.LoadUint64(&s.bytesSent)
}

// UpdatePeerHeights updates the heights of all peers who have have announced
// the latest connected main chain block, or a recognized orphan. These height
// updates allow us to dynamically refresh peer heights, ensuring sync peer
// selection has access to the latest block heights for each peer.  Once the
// server is shutting down it returns without updating them, as the peer
// handler then takes no more updates.
func (s *server) UpdatePeerHeights(latestBlkHash *chainhash.Hash, latestHeight int32, updateSource *peer.Peer) {
	select {
	case s.peerHeightsUpdate <- updatePeerHeightsMsg{
		newHash:    latestBlkHash,
		newHeight:  latestHeight,
		originPeer: updateSource,
	}:
	case <-s.quit:
	}
}

// rebroadcastHandler keeps track of user submitted inventories that we have
// sent out but have not yet made it into a block. We periodically rebroadcast
// them in case our peers restarted or otherwise lost track of them.
func (s *server) rebroadcastHandler() {
	// Wait rebroadcastDelay, 5 min, before first tx rebroadcast.
	timer := time.NewTimer(rebroadcastDelay)
	pendingInvs := make(map[wire.InvVect]interface{})

out:
	for {
		select {
		case riv := <-s.modifyRebroadcastInv:
			switch msg := riv.(type) {
			// Incoming InvVects are added to our map of RPC txs.
			case broadcastInventoryAdd:
				pendingInvs[*msg.invVect] = msg.data

			// When an InvVect has been added to a block, we can
			// now remove it, if it was present.
			case broadcastInventoryDel:
				delete(pendingInvs, *msg)
			}

		case <-timer.C:
			// Any inventory we have has not made it into a block
			// yet. We periodically resubmit them until they have.
			s.rebroadcast(pendingInvs)

			// Process at a random time up to rebroadcastInterval,
			// 30mins, in the future, in steps of 1/1800 of it
			// (seconds).
			timer.Reset(rebroadcastInterval *
				time.Duration(randomUint16Number(1800)) / 1800)

		case <-s.quit:
			break out
		}
	}

	timer.Stop()

	// Drain channels before exiting so nothing is left waiting around
	// to send.
cleanup:
	for {
		select {
		case <-s.modifyRebroadcastInv:
		default:
			break cleanup
		}
	}
	s.wg.Done()
}

// rebroadcast relays the pending inventory again.  A transaction that left the
// memory pool without being mined, as when it expired or a block spent its
// inputs, is dropped instead: no block will remove it, and the node can no
// longer send it to a peer that asks.  BCHN's wallet, too, relays again only
// the transactions in its memory pool.
func (s *server) rebroadcast(pendingInvs map[wire.InvVect]interface{}) {
	for iv, data := range pendingInvs {
		if iv.Type == wire.InvTypeTx &&
			!s.txMemPool.IsTransactionInPool(&iv.Hash) {

			delete(pendingInvs, iv)
			continue
		}
		ivCopy := iv
		s.RelayInventory(&ivCopy, data)
	}
}

// Start begins accepting connections from peers.
func (s *server) Start() {
	// Already started?
	if atomic.AddInt32(&s.started, 1) != 1 {
		return
	}

	srvrLog.Trace("Starting server")

	// Start the peer handler which in turn starts the address and block
	// managers.
	s.wg.Add(1)
	go s.peerHandler()

	if s.mpFilters != nil {
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			s.mpFilters.serve(s.quit)
		}()
		s.wg.Add(1)
		go s.mpFilterTxHandler()
	}

	if !cfg.NoDoubleSpendProof {
		s.wg.Add(1)
		go s.dsProofCleanupHandler()
	}

	if s.nat != nil {
		s.wg.Add(1)
		go s.upnpUpdateThread()
	}

	if !cfg.DisableRPC {
		s.wg.Add(1)

		// Start the rebroadcastHandler, which ensures user tx received by
		// the RPC server are rebroadcast until being included in a block.
		go s.rebroadcastHandler()

		s.rpcServer.Start()
		if s.gRPCServer != nil {
			s.gRPCServer.Start()
		}
	}

	// Start the CPU miner if generation is enabled.
	if cfg.Generate {
		s.cpuMiner.Start()
	}

	// Walk behind the BCMR publications that the BCMR index left for its
	// walker, and those of the blocks to come.
	if s.bcmrIndex != nil {
		s.bcmrIndex.StartWalker()
	}
}

// Stop gracefully shuts down the server by stopping and disconnecting all
// peers and the main listener.
func (s *server) Stop() error {
	// Make sure this only happens once.
	if atomic.AddInt32(&s.shutdown, 1) != 1 {
		srvrLog.Infof("Server is already in the process of shutting down")
		return nil
	}

	srvrLog.Warnf("Server shutting down")

	// Stop the CPU miner if needed
	srvrLog.Info("Stopping: cpuMiner")
	s.cpuMiner.Stop()
	srvrLog.Info("Stopped: cpuMiner")

	if s.bcmrIndex != nil {
		srvrLog.Info("Stopping: BCMR walker")
		s.bcmrIndex.StopWalker()
		srvrLog.Info("Stopped: BCMR walker")
	}

	// Shutdown the RPC server if it's not disabled.
	if !cfg.DisableRPC {
		srvrLog.Info("Stopping: rpcServer")
		_ = s.rpcServer.Stop()
		srvrLog.Info("Stopped: rpcServer")
		if s.gRPCServer != nil {
			srvrLog.Info("Stopping: grpcServer")
			_ = s.gRPCServer.Stop()
			srvrLog.Info("Stopped: grpcServer")
		}
	}

	srvrLog.Info("Saving fee estimate to database")
	// Save fee estimator state in the database.
	if err := s.db.Update(func(tx database.Tx) error {
		metadata := tx.Metadata()
		return metadata.Put(mempool.EstimateFeeDatabaseKey, s.feeEstimator.Save())
	}); err != nil {
		srvrLog.Errorf("Failed to save fee estimate: %v", err)
	}
	srvrLog.Info("Fee estimate save complete")

	// Signal the remaining goroutines to quit.
	close(s.quit)
	return nil
}

// WaitForShutdown blocks until the main listener and peer handlers are stopped.
func (s *server) WaitForShutdown() {
	srvrLog.Info("Waiting for server waitgroup to complete")
	s.wg.Wait()
	srvrLog.Info("Server waitgroup completed")
}

// ScheduleShutdown schedules a server shutdown after the specified duration.
// It also dynamically adjusts how often to warn the server is going down based
// on remaining duration.
func (s *server) ScheduleShutdown(duration time.Duration) {
	// Don't schedule shutdown more than once.
	if atomic.AddInt32(&s.shutdownSched, 1) != 1 {
		return
	}
	srvrLog.Warnf("Server shutdown in %v", duration)
	go func() {
		remaining := duration
		tickDuration := dynamicTickDuration(remaining)
		done := time.After(remaining)
		ticker := time.NewTicker(tickDuration)
	out:
		for {
			select {
			case <-done:
				ticker.Stop()
				_ = s.Stop()
				break out
			case <-ticker.C:
				remaining = remaining - tickDuration
				if remaining < time.Second {
					continue
				}

				// Change tick duration dynamically based on remaining time.
				newDuration := dynamicTickDuration(remaining)
				if tickDuration != newDuration {
					tickDuration = newDuration
					ticker.Stop()
					ticker = time.NewTicker(tickDuration)
				}
				srvrLog.Warnf("Server shutdown in %v", remaining)
			}
		}
	}()
}

// parseListeners determines whether each listen address is IPv4 and IPv6 and
// returns a slice of appropriate net.Addrs to listen on with TCP. It also
// properly detects addresses which apply to "all interfaces" and adds the
// address as both IPv4 and IPv6.
func parseListeners(addrs []string) ([]net.Addr, error) {
	netAddrs := make([]net.Addr, 0, len(addrs)*2)
	for _, addr := range addrs {
		host, _, err := net.SplitHostPort(addr)
		if err != nil {
			// Shouldn't happen due to already being normalized.
			return nil, err
		}

		// Empty host or host of * on plan9 is both IPv4 and IPv6.
		if host == "" || (host == "*" && runtime.GOOS == "plan9") {
			netAddrs = append(netAddrs, simpleAddr{net: "tcp4", addr: addr})
			netAddrs = append(netAddrs, simpleAddr{net: "tcp6", addr: addr})
			continue
		}

		// Strip IPv6 zone id if present since net.ParseIP does not
		// handle it.
		zoneIndex := strings.LastIndex(host, "%")
		if zoneIndex > 0 {
			host = host[:zoneIndex]
		}

		// Parse the IP.
		ip := net.ParseIP(host)
		if ip == nil {
			return nil, fmt.Errorf("'%s' is not a valid IP address", host)
		}

		// To4 returns nil when the IP is not an IPv4 address, so use
		// this determine the address type.
		if ip.To4() == nil {
			netAddrs = append(netAddrs, simpleAddr{net: "tcp6", addr: addr})
		} else {
			netAddrs = append(netAddrs, simpleAddr{net: "tcp4", addr: addr})
		}
	}
	return netAddrs, nil
}

func (s *server) upnpUpdateThread() {
	// Go off immediately to prevent code duplication, thereafter we renew
	// lease every 15 minutes.
	timer := time.NewTimer(0 * time.Second)
	lport, _ := strconv.ParseInt(activeNetParams.DefaultPort, 10, 16)
	first := true
out:
	for {
		select {
		case <-timer.C:
			// TODO: pick external port  more cleverly
			// TODO: know which ports we are listening to on an external net.
			// TODO: if specific listen port doesn't work then ask for wildcard
			// listen port?
			// XXX this assumes timeout is in seconds.
			listenPort, err := s.nat.AddPortMapping("tcp", int(lport), int(lport),
				"bchd listen port", 20*60)
			if err != nil {
				srvrLog.Warnf("can't add UPnP port mapping: %v", err)
			}
			if first && err == nil {
				// TODO: look this up periodically to see if upnp domain changed
				// and so did ip.
				externalip, err := s.nat.GetExternalAddress()
				if err != nil {
					srvrLog.Warnf("UPnP can't get external address: %v", err)
					continue out
				}
				na := wire.NewNetAddressV2IPPort(externalip, uint16(listenPort),
					s.services)
				err = s.addrManager.AddLocalAddress(na, addrmgr.UpnpPrio)
				if err != nil {
					// XXX DeletePortMapping?
					srvrLog.Warnf("UPnP AddLocalAddress failed: %v", err)
					continue out
				}
				srvrLog.Warnf("Successfully bound via UPnP to %s", addrmgr.NetAddressKey(na))
				first = false
			}
			timer.Reset(time.Minute * 15)
		case <-s.quit:
			break out
		}
	}

	timer.Stop()

	if err := s.nat.DeletePortMapping("tcp", int(lport), int(lport)); err != nil {
		srvrLog.Warnf("unable to remove UPnP port mapping: %v", err)
	} else {
		srvrLog.Debugf("successfully disestablished UPnP port mapping")
	}

	s.wg.Done()
}

// rpcServerTLSConfig builds the TLS configuration used by the RPC and gRPC
// listeners. When clientCAFile is empty the server keeps its current behaviour
// and does not ask the client for a certificate. When it is set the server
// trusts only that certificate authority for client certificates and requires
// each client to present one that chains to it, so the gRPC endpoint can be
// restricted to internal services without trusting any system wide authority.
func rpcServerTLSConfig(certFile, keyFile, clientCAFile string) (*tls.Config, error) {
	keypair, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		return nil, err
	}

	tlsConfig := tls.Config{
		Certificates: []tls.Certificate{keypair},
		MinVersion:   tls.VersionTLS12,
	}

	if clientCAFile != "" {
		caCert, err := os.ReadFile(clientCAFile)
		if err != nil {
			return nil, err
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(caCert) {
			return nil, fmt.Errorf("no certificates found in client CA file %s", clientCAFile)
		}
		tlsConfig.ClientCAs = pool
		tlsConfig.ClientAuth = tls.RequireAndVerifyClientCert
	}

	return &tlsConfig, nil
}

// setupRPCListeners returns slices of listeners that are configured for use
// with the RPC server and gRPC server depending on the configuration settings
// for listen addresses and TLS.
func setupRPCListeners() ([]net.Listener, error) {
	// Setup TLS if not disabled.
	listenFunc := net.Listen
	if !cfg.DisableTLS {
		// Generate the TLS cert and key file if both don't already
		// exist.
		if !fileExists(cfg.RPCKey) && !fileExists(cfg.RPCCert) {
			err := genCertPair(cfg.RPCCert, cfg.RPCKey, cfg.ExternalIPs)
			if err != nil {
				return nil, err
			}
		}
		tlsConfig, err := rpcServerTLSConfig(cfg.RPCCert, cfg.RPCKey, cfg.RPCClientCA)
		if err != nil {
			return nil, err
		}

		// Change the standard net.Listen function to the tls one.
		listenFunc = func(net string, laddr string) (net.Listener, error) {
			return tls.Listen(net, laddr, tlsConfig)
		}
	}

	rpcNetAddrs, err := parseListeners(cfg.RPCListeners)
	if err != nil {
		return nil, err
	}

	rpcListeners := make([]net.Listener, 0, len(rpcNetAddrs))
	for _, addr := range rpcNetAddrs {
		listener, err := listenFunc(addr.Network(), addr.String())
		if err != nil {
			rpcsLog.Warnf("Can't listen on %s: %v", addr, err)
			continue
		}
		rpcListeners = append(rpcListeners, listener)
	}

	return rpcListeners, nil
}

// newServer returns a new bchd server configured to listen on addr for the
// bitcoin network type specified by chainParams.  Use start to begin accepting
// connections from peers.
func newServer(listenAddrs, agentBlacklist, agentWhitelist []string, db database.DB, chainParams *chaincfg.Params, interrupt <-chan struct{}) (*server, error) {
	services := defaultServices
	if cfg.NoPeerBloomFilters {
		services &^= wire.SFNodeBloom
	}
	// Only advertise committed filter support when the index that serves it is
	// actually maintained.  The chain runs no index once it was pruned or fast
	// synced, also after a restart without --prune or --fastsync, so
	// advertising the service then invites requests that cannot be answered.
	prunedDB, err := blockchain.IsPrunedDB(db)
	if err != nil {
		return nil, err
	}
	if !committedFiltersServed(cfg, prunedDB) {
		services &^= wire.SFNodeCF
	}
	// The SHV index only needs the block hashes, which the block index
	// holds from genesis also with --prune and --fastsync.
	if cfg.NoSHV {
		services &^= wire.SFNodeSHV
	}

	amgr := addrmgr.New(cfg.DataDir, bchdLookup)

	var listeners []net.Listener
	var nat NAT
	if !cfg.DisableListen {
		var err error
		listeners, nat, err = initListeners(amgr, listenAddrs, services)
		if err != nil {
			return nil, err
		}
		if len(listeners) == 0 {
			return nil, errors.New("no valid listen address")
		}
	}

	if len(agentBlacklist) > 0 {
		srvrLog.Infof("User-agent blacklist %s", agentBlacklist)
	}
	if len(agentWhitelist) > 0 {
		srvrLog.Infof("User-agent whitelist %s", agentWhitelist)
	}

	s := server{
		startupTime:             time.Now().Unix(),
		chainParams:             chainParams,
		addrManager:             amgr,
		newPeers:                make(chan *serverPeer, cfg.MaxPeers),
		donePeers:               make(chan *serverPeer, cfg.MaxPeers),
		banPeers:                make(chan *serverPeer, cfg.MaxPeers),
		maybeAddDirectRelayPeer: make(chan *maybeAddDirectRelayPeerMsg),

		query:                make(chan interface{}),
		relayInv:             make(chan relayMsg, cfg.MaxPeers),
		relayCmpctBlock:      make(chan *wire.MsgCmpctBlock),
		broadcast:            make(chan broadcastMsg, cfg.MaxPeers),
		quit:                 make(chan struct{}),
		modifyRebroadcastInv: make(chan interface{}),
		peerHeightsUpdate:    make(chan updatePeerHeightsMsg),
		nat:                  nat,
		db:                   db,
		timeSource:           blockchain.NewMedianTime(),
		services:             services,
		sigCache:             txscript.NewSigCache(cfg.SigCacheMaxSize),
		hashCache:            txscript.NewHashCache(cfg.SigCacheMaxSize),
		cfCheckptCaches:      make(map[wire.FilterType][]cfHeaderKV),
		agentBlacklist:       agentBlacklist,
		agentWhitelist:       agentWhitelist,
		scriptLeaves:         newScriptLeavesCache(scriptLeavesKept),
		inboundHosts:         make(map[string]int),
		bans:                 loadBanList(filepath.Join(cfg.DataDir, banListFilename), time.Now()),
	}

	// Create the transaction and address indexes if needed.
	//
	// CAUTION: the txindex needs to be first in the indexes array because
	// the addrindex uses data from the txindex during catchup.  If the
	// addrindex is run first, it may not have the transactions from the
	// current block indexed.
	var indexes []indexers.Indexer
	if cfg.TxIndex || cfg.AddrIndex {
		// Enable transaction index if address index is enabled since it
		// requires it.
		if !cfg.TxIndex {
			indxLog.Infof("Transaction index enabled because it " +
				"is required by the address index")
			cfg.TxIndex = true
		} else {
			indxLog.Info("Transaction index is enabled")
		}

		s.txIndex = indexers.NewTxIndex(db)
		indexes = append(indexes, s.txIndex)
	}
	if cfg.AddrIndex {
		indxLog.Info("Address index is enabled")
		s.addrIndex = indexers.NewAddrIndex(db, chainParams)
		indexes = append(indexes, s.addrIndex)
	}
	if cfg.SlpIndex {
		indxLog.Info("Slp index is enabled")

		slpCfg := &indexers.SlpConfig{
			AddrPrefix:            chainParams.SlpAddressPrefix,
			StartHash:             chainParams.SlpIndexStartHash,
			StartHeight:           chainParams.SlpIndexStartHeight,
			MaxCacheSize:          int(cfg.SlpCacheMaxSize),
			SlpGraphSearchEnabled: cfg.SlpGraphSearch,
		}
		s.slpIndex = indexers.NewSlpIndex(db, slpCfg)
		indexes = append(indexes, s.slpIndex)
	}
	if committedFiltersServed(cfg, prunedDB) {
		indxLog.Info("Committed filter index is enabled")
		s.cfIndex = indexers.NewCfIndex(db, chainParams)
		indexes = append(indexes, s.cfIndex)
	}
	if cfg.BcmrIndex {
		indxLog.Info("BCMR index is enabled")
		s.bcmrIndex = indexers.NewBcmrIndex(db, chainParams)
		indexes = append(indexes, s.bcmrIndex)
	}
	// Mempool filters are served only with the committed filters, since a
	// peer that doesn't advertise them is disconnected for asking for the
	// filter of the mempool, which a wallet needs when it starts.
	if mpFiltersWanted(cfg, prunedDB) {
		s.mpFilters = newMpFilters()
		s.mpFilterTxs = make(chan []*mempool.TxDesc, mpFilterTxsQueued)
	}
	if scriptFiltersWanted(cfg) {
		if prunedDB {
			indxLog.Info("Script filter index is disabled: the chain was " +
				"pruned or fast synced before")
		} else {
			indxLog.Info("Script filter index is enabled")
			s.scriptFilterIndex = indexers.NewScriptFilterIndex(db, chainParams)
			indexes = append(indexes, s.scriptFilterIndex)
		}
	}
	if rpaFiltersWanted(cfg) {
		if prunedDB {
			indxLog.Info("Input prefix filter index is disabled: the chain was " +
				"pruned or fast synced before")
		} else {
			indxLog.Info("Input prefix filter index is enabled")
			s.rpaFilterIndex = indexers.NewRPAFilterIndex(db, chainParams)
			indexes = append(indexes, s.rpaFilterIndex)
		}
	}

	// Create an index manager if any of the optional indexes are enabled.
	var indexManager blockchain.IndexManager
	if len(indexes) > 0 {
		indexManager = indexers.NewManager(db, indexes)
	}

	// Merge given checkpoints with the default ones unless they are disabled.
	var checkpoints []chaincfg.Checkpoint
	if !cfg.DisableCheckpoints {
		checkpoints = mergeCheckpoints(s.chainParams.Checkpoints, cfg.addCheckpoints)
	}
	if cfg.FastSync {
		checkpoints = fastSyncCheckpoints(checkpoints)
	}

	// A finalization delay of zero or less finalizes blocks at once, but a
	// zero duration selects the default in the chain configuration.
	finalizationDelay := time.Nanosecond
	if cfg.FinalizationDelay > 0 {
		maxDelay := int64(math.MaxInt64 / time.Second)
		finalizationDelay = time.Duration(min(cfg.FinalizationDelay,
			maxDelay)) * time.Second
	}

	// Create a new block chain instance with the appropriate configuration.
	s.chain, err = blockchain.New(&blockchain.Config{
		DB:                 s.db,
		UtxoCacheMaxSize:   uint64(cfg.UtxoCacheMaxSizeMiB) * 1024 * 1024,
		Interrupt:          interrupt,
		ChainParams:        s.chainParams,
		Checkpoints:        checkpoints,
		TimeSource:         s.timeSource,
		SigCache:           s.sigCache,
		IndexManager:       indexManager,
		HashCache:          s.hashCache,
		ExcessiveBlockSize: cfg.ExcessiveBlockSize,
		Prune:              cfg.Prune,
		PruneDepth:         cfg.PruneDepth,
		ReIndexChainState:  cfg.ReIndexChainState,
		MaxReorgTicks:      cfg.maxReorgTicks,
		FinalizationDelay:  finalizationDelay,
		FastSync:           cfg.FastSync,
		FastSyncDataDir:    cfg.DataDir,
		Proxy:              cfg.Proxy,

		NoParkDeepReorg:      cfg.NoParkDeepReorg,
		NoAutomaticUnparking: cfg.NoAutomaticUnparking,

		Upgrade2027ActivationTime:   cfg.Upgrade2027Time,
		NotifyMaxBlockSizeLookAhead: wire.SetMaxBlockSizeLookAhead,
	})
	if err != nil {
		return nil, err
	}

	// The chain keeps no indexes once it was pruned, and --prune and
	// --fastsync are only refused while they are set.
	if s.bcmrIndex != nil && s.chain.IsPruned() {
		return nil, errors.New("bcmrindex can not be used with a pruned " +
			"blockchain, and this one was pruned or fast synced before")
	}

	// Signal process shutdown when the chain state can't be written.
	go func() {
		<-s.chain.RequestedProcessShutdown()
		shutdownRequestChannel <- struct{}{}
	}()

	if s.chain.IsPruned() {
		s.services &^= wire.SFNodeNetwork
		s.services |= wire.SFNodeNetworkLimited
	}

	// Build the SHV index before the sync manager can connect blocks.
	s.initSHVIndex(s.chain)

	// Search for a FeeEstimator state in the database. If none can be found
	// or if it cannot be loaded, create a new one.
	if err := db.Update(func(tx database.Tx) error {
		metadata := tx.Metadata()
		feeEstimationData := metadata.Get(mempool.EstimateFeeDatabaseKey)
		if feeEstimationData != nil {
			// delete it from the database so that we don't try to restore the
			// same thing again somehow.
			if err := metadata.Delete(mempool.EstimateFeeDatabaseKey); err != nil {
				return err
			}

			// If there is an error, log it and make a new fee estimator.
			var err error
			s.feeEstimator, err = mempool.RestoreFeeEstimator(feeEstimationData)

			if err != nil {
				peerLog.Errorf("Failed to restore fee estimator %v", err)
			}
		}

		return nil
	}); err != nil {
		peerLog.Errorf("Failed to load fee estimator: %v", err)
	}

	// If no feeEstimator has been found, or if the one that has been found
	// is behind somehow, create a new one and start over.
	if s.feeEstimator == nil || s.feeEstimator.LastKnownHeight() != s.chain.BestSnapshot().Height {
		s.feeEstimator = mempool.NewFeeEstimator(
			mempool.DefaultEstimateFeeMaxRollback,
			mempool.DefaultEstimateFeeMinRegisteredBlocks)
	}

	txC := mempool.Config{
		Policy: mempool.Policy{
			AcceptNonStd:    cfg.RelayNonStd,
			MaxOrphanTxs:    cfg.MaxOrphanTxs,
			MaxOrphanTxSize: defaultMaxOrphanTxSize,
			LimitSigChecks:  true,
			MinRelayTxFee:   cfg.minRelayTxFee,
			MaxTxVersion:    2,
		},
		ChainParams:            chainParams,
		FetchUtxoView:          s.chain.FetchUtxoView,
		FetchUtxoEntryUncached: s.chain.FetchUtxoEntryUncached,
		BestSnapshot:           s.chain.BestSnapshot,
		CalcSequenceLock: func(tx *bchutil.Tx, view *blockchain.UtxoViewpoint) (*blockchain.SequenceLock, error) {
			return s.chain.CalcSequenceLock(tx, view, true)
		},
		IsDeploymentActive: s.chain.IsDeploymentActive,
		SigCache:           s.sigCache,
		HashCache:          s.hashCache,
		AddrIndex:          s.addrIndex,
		FeeEstimator:       s.feeEstimator,
		DisableDSProofs:    cfg.NoDoubleSpendProof,
		OnDSProof:          s.AnnounceDSProof,
		OnBadDSProofs:      s.onBadDSProofs,
	}
	s.txMemPool = mempool.New(&txC)

	// Ignore the fast sync config option if the blockchain is past
	// the last checkpoint as we can't fast sync from here.
	if s.chain.LatestCheckpoint() == nil || s.chain.BestSnapshot().Height > s.chain.LatestCheckpoint().Height {
		cfg.FastSync = false
	}

	s.syncManager, err = netsync.New(&netsync.Config{
		PeerNotifier:            &s,
		Chain:                   s.chain,
		TxMemPool:               s.txMemPool,
		ChainParams:             s.chainParams,
		DisableCheckpoints:      cfg.DisableCheckpoints,
		MaxPeers:                cfg.MaxPeers,
		FeeEstimator:            s.feeEstimator,
		MinSyncPeerNetworkSpeed: cfg.MinSyncPeerNetworkSpeed,
		FastSyncMode:            cfg.FastSync,
		RegTestSyncAnyHost:      cfg.RegressionTestAnyHost,
	})
	if err != nil {
		return nil, err
	}

	// Create the mining policy and block template generator based on the
	// configuration options.
	//
	// NOTE: The CPU miner relies on the mempool, so the mempool has to be
	// created before calling the function to create the CPU miner.
	policy := mining.Policy{
		BlockMaxSize: cfg.BlockMaxSize,
		TxMinFreeFee: cfg.minRelayTxFee,
	}
	blockTemplateGenerator := mining.NewBlkTmplGenerator(&policy,
		s.chainParams, s.txMemPool, s.chain, s.timeSource,
		s.sigCache, s.hashCache)
	s.cpuMiner = cpuminer.New(&cpuminer.Config{
		ChainParams:            chainParams,
		BlockTemplateGenerator: blockTemplateGenerator,
		MiningAddrs:            cfg.miningAddrs,
		ProcessBlock:           s.syncManager.ProcessBlock,
		ConnectedCount:         s.ConnectedCount,
		IsCurrent:              s.syncManager.IsCurrent,
	})
	mining.CoinbaseFlags = cfg.CoinbaseFlags

	// Only setup a function to return new addresses to connect to when
	// not running in connect-only mode.  The simulation and regression networks
	// are always in connect-only mode since they are only intended to connect
	// to specified peers and actively avoid advertising and connecting to
	// discovered peers in order to prevent it from becoming a public test
	// network.
	var newAddressFunc func() (net.Addr, error)
	if !cfg.SimNet && !cfg.RegressionTest && len(cfg.ConnectPeers) == 0 {
		newAddressFunc = s.newOutboundAddress
	}

	// Create a connection manager.
	cmgr, err := connmgr.New(&connmgr.Config{
		Listeners:      listeners,
		OnAccept:       s.inboundPeerConnected,
		RetryDuration:  connectionRetryInterval,
		TargetOutbound: targetOutboundPeers(),
		Dial:           bchdDial,
		OnConnection:   s.outboundPeerConnected,
		GetNewAddress:  newAddressFunc,
	})
	if err != nil {
		return nil, err
	}
	s.connManager = cmgr

	// Start up persistent peers.
	permanentPeers := cfg.ConnectPeers
	if len(permanentPeers) == 0 {
		permanentPeers = cfg.AddPeers
	}
	permanentAddrs, err := permanentPeerAddrs(permanentPeers)
	if err != nil {
		return nil, err
	}
	for _, netAddr := range permanentAddrs {
		go s.connManager.Connect(&connmgr.ConnReq{
			Addr:      netAddr,
			Permanent: true,
		})
	}

	if !cfg.DisableRPC {
		// Setup listeners for the configured RPC listen addresses and
		// TLS settings.
		rpcListeners, err := setupRPCListeners()
		if err != nil {
			return nil, err
		}
		if len(rpcListeners) == 0 {
			return nil, errors.New("RPCS: No valid listen address")
		}

		// One UTXO scan state is shared by JSON-RPC and bchrpc.
		scanTxOutSetMgr := &utxoscan.Manager{}

		s.rpcServer, err = newRPCServer(&rpcserverConfig{
			Listeners:      rpcListeners,
			StartupTime:    s.startupTime,
			ConnMgr:        &rpcConnManager{&s},
			AddrMgr:        amgr,
			SyncMgr:        &rpcSyncMgr{&s, s.syncManager},
			TimeSource:     s.timeSource,
			Chain:          s.chain,
			ChainParams:    chainParams,
			DB:             db,
			TxMemPool:      s.txMemPool,
			MaxTxFee:       cfg.maxTxFee,
			Generator:      blockTemplateGenerator,
			CPUMiner:       s.cpuMiner,
			TxIndex:        s.txIndex,
			AddrIndex:      s.addrIndex,
			CfIndex:        s.cfIndex,
			SlpIndex:       s.slpIndex,
			SHVIndex:       s.shvIndex,
			BcmrIndex:      s.bcmrIndex,
			FeeEstimator:   s.feeEstimator,
			Services:       s.services,
			RPCAuthTimeout: cfg.RPCAuthTimeout,

			ScanTxOutSet:          cfg.ScanTxOutSet,
			ScanTxOutSetAllowNets: cfg.scanTxOutSetAllowNets,
			ScanTxOutSetManager:   scanTxOutSetMgr,

			ScriptFilterIndex: s.scriptFilterIndex,
			RPAFilterIndex:    s.rpaFilterIndex,
		})
		if err != nil {
			return nil, err
		}

		gRPCNetAddrs, err := parseListeners(cfg.GrpcListeners)
		if err != nil {
			return nil, err
		}

		s.gRPCServer, err = newGrpcServer(gRPCNetAddrs, &bchrpc.GrpcServerConfig{
			TimeSource:  s.timeSource,
			Chain:       s.chain,
			ChainParams: chainParams,
			DB:          db,
			TxMemPool:   s.txMemPool,
			TxIndex:     s.txIndex,
			AddrIndex:   s.addrIndex,
			CfIndex:     s.cfIndex,
			SlpIndex:    s.slpIndex,
			BcmrIndex:   s.bcmrIndex,

			MaxSubscriptions: cfg.GrpcMaxSubscriptions,
			AuthRequired:     cfg.GrpcAuthToken != "",
			MaxFilterEntries: cfg.GrpcMaxFilterEntries,

			ScanTxOutSet:          cfg.ScanTxOutSet,
			ScanTxOutSetAllowNets: cfg.scanTxOutSetAllowNets,
			ScanTxOutSetManager:   scanTxOutSetMgr,
		}, &s)
		if err != nil {
			return nil, err
		}

		// Signal process shutdown when the RPC server requests it.
		go func() {
			<-s.rpcServer.RequestedProcessShutdown()
			shutdownRequestChannel <- struct{}{}
		}()
	}

	return &s, nil
}

// initListeners initializes the configured net listeners and adds any bound
// addresses to the address manager. Returns the listeners and a NAT interface,
// which is non-nil if UPnP is in use.
func initListeners(amgr *addrmgr.AddrManager, listenAddrs []string, services wire.ServiceFlag) ([]net.Listener, NAT, error) {
	// Listen for TCP connections at the configured addresses
	netAddrs, err := parseListeners(listenAddrs)
	if err != nil {
		return nil, nil, err
	}

	listeners := make([]net.Listener, 0, len(netAddrs))
	for _, addr := range netAddrs {
		listener, err := net.Listen(addr.Network(), addr.String())
		if err != nil {
			srvrLog.Warnf("Can't listen on %s: %v", addr, err)
			continue
		}
		listeners = append(listeners, listener)
	}

	var nat NAT
	defaultPort, err := strconv.ParseUint(activeNetParams.DefaultPort, 10, 16)
	if err != nil {
		srvrLog.Errorf("Can not parse default port %s for active chain: %v",
			activeNetParams.DefaultPort, err)
		return nil, nil, err
	}
	if len(cfg.ExternalIPs) != 0 {
		for _, sip := range cfg.ExternalIPs {
			eport := uint16(defaultPort)
			host, portstr, err := net.SplitHostPort(sip)
			if err != nil {
				// no port, use default.
				host = sip
			} else {
				port, err := strconv.ParseUint(portstr, 10, 16)
				if err != nil {
					srvrLog.Warnf("Can not parse port from %s for "+
						"externalip: %v", sip, err)
					continue
				}
				eport = uint16(port)
			}
			na, err := amgr.HostToNetAddress(host, eport, services)
			if err != nil {
				srvrLog.Warnf("Not adding %s as externalip: %v", sip, err)
				continue
			}

			// Found a valid external IP, make sure we use these details
			// so peers get the correct IP information. Since we can only
			// advertise one IP, use the first seen.
			if addrMe == nil {
				addrMe = na.ToLegacy()
			}

			err = amgr.AddLocalAddress(na, addrmgr.ManualPrio)
			if err != nil {
				amgrLog.Warnf("Skipping specified external IP: %v", err)
			}
		}
	} else {
		if cfg.Upnp {
			var err error
			nat, err = Discover()
			if err != nil {
				srvrLog.Warnf("Can't discover upnp: %v", err)
			}
			// nil nat here is fine, just means no upnp on network.

			// Found a valid external IP, make sure we use these details
			// so peers get the correct IP information.
			if nat != nil {
				addr, err := nat.GetExternalAddress()
				if err == nil {
					eport := uint16(defaultPort)
					na, err := amgr.HostToNetAddress(addr.String(), eport, services)
					if err == nil {
						if addrMe == nil {
							addrMe = na.ToLegacy()
						}
					}

				}
			}
		}

		// Add bound addresses to address manager to be advertised to peers.
		for _, listener := range listeners {
			addr := listener.Addr().String()
			err := addLocalAddress(amgr, addr, services)
			if err != nil {
				amgrLog.Warnf("Skipping bound address %s: %v", addr, err)
			}
		}
	}

	return listeners, nat, nil
}

// addrStringToNetAddr takes an address in the form of 'host:port' and returns
// a net.Addr which maps to the original address with any host names resolved
// to IP addresses.  It also handles tor addresses properly by returning a
// net.Addr that encapsulates the address.
func addrStringToNetAddr(addr string) (net.Addr, error) {
	host, strPort, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}

	port, err := strconv.Atoi(strPort)
	if err != nil {
		return nil, err
	}

	// Skip if host is already an IP address.
	if ip := net.ParseIP(host); ip != nil {
		return &net.TCPAddr{
			IP:   ip,
			Port: port,
		}, nil
	}

	// Tor addresses cannot be resolved to an IP, so just return an onion
	// address instead.
	if strings.HasSuffix(host, ".onion") {
		if cfg.NoOnion {
			return nil, errors.New("tor has been disabled")
		}
		if err := checkOnionHost(host); err != nil {
			return nil, err
		}

		return &onionAddr{addr: addr}, nil
	}

	// Attempt to look up an IP address associated with the parsed host.
	ips, err := bchdLookup(host)
	if err != nil {
		return nil, err
	}
	if len(ips) == 0 {
		return nil, fmt.Errorf("no addresses found for %s", host)
	}

	return &net.TCPAddr{
		IP:   ips[0],
		Port: port,
	}, nil
}

// checkOnionHost returns an error for an onion address that can't be connected
// to: a Tor v2 or malformed address, or any address without a proxy.
func checkOnionHost(host string) error {
	if _, err := wire.DecodeTorV3(host); err != nil {
		return err
	}
	if !onionReachable() {
		return fmt.Errorf("connecting to %s requires the --proxy or "+
			"--onion option", host)
	}
	return nil
}

// permanentPeerAddrs returns the addresses of the --connect or --addpeer
// peers.  Onion addresses that can't be connected to are skipped with a
// warning.
func permanentPeerAddrs(addrs []string) ([]net.Addr, error) {
	netAddrs := make([]net.Addr, 0, len(addrs))
	for _, addr := range addrs {
		host, _, err := net.SplitHostPort(addr)
		if err == nil && strings.HasSuffix(host, ".onion") && !cfg.NoOnion {
			if err := checkOnionHost(host); err != nil {
				srvrLog.Warnf("Skipping peer %s: %v", addr, err)
				continue
			}
		}

		netAddr, err := addrStringToNetAddr(addr)
		if err != nil {
			return nil, err
		}
		netAddrs = append(netAddrs, netAddr)
	}
	return netAddrs, nil
}

// onionReachable returns whether Tor onion addresses can be connected to,
// which needs a proxy.
func onionReachable() bool {
	return !cfg.NoOnion && (cfg.Proxy != "" || cfg.OnionProxy != "")
}

// newOutboundAddress returns an address from the address manager for the
// connection manager to connect to.
func (s *server) newOutboundAddress() (net.Addr, error) {
	for tries := range 100 {
		addr := s.addrManager.GetAddress()
		if addr == nil {
			break
		}

		// Skip networks we can't connect to.
		if !canDial(addr.NetAddress()) {
			continue
		}

		// Skip banned hosts, which are refused once connected.
		if _, banned := s.bans.bannedUntil(addr.NetAddress().Host(), time.Now()); banned {
			continue
		}

		// Address will not be invalid, local or unroutable
		// because addrmanager rejects those on addition.
		// Just check that we don't already have an address
		// in the same group so that we are not connecting
		// to the same network segment at the expense of
		// others.
		key := addrmgr.GroupKey(addr.NetAddress())
		if s.OutboundGroupCount(key) != 0 {
			continue
		}

		// only allow recent nodes (10mins) after we failed 30
		// times
		if tries < 30 && time.Since(addr.LastAttempt()) < 10*time.Minute {
			continue
		}

		// allow nondefault ports after 50 failed tries.
		if tries < 50 && fmt.Sprintf("%d", addr.NetAddress().Port) !=
			activeNetParams.DefaultPort {
			continue
		}

		// Mark an attempt for the valid address.
		s.addrManager.Attempt(addr.NetAddress())

		addrString := addrmgr.NetAddressKey(addr.NetAddress())
		return addrStringToNetAddr(addrString)
	}

	return nil, errors.New("no valid connect address")
}

// canDial returns whether an address is of a network we can connect to.
// I2P and CJDNS addresses are only stored and relayed.
func canDial(na *wire.NetAddressV2) bool {
	switch na.Network {
	case wire.NetworkIPv4, wire.NetworkIPv6:
		return true
	case wire.NetworkTorV3:
		return onionReachable()
	}
	return false
}

// addLocalAddress adds an address that this node is listening on to the
// address manager so that it may be relayed to peers.
func addLocalAddress(addrMgr *addrmgr.AddrManager, addr string, services wire.ServiceFlag) error {
	host, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		return err
	}
	port, err := strconv.ParseUint(portStr, 10, 16)
	if err != nil {
		return err
	}

	if ip := net.ParseIP(host); ip != nil && ip.IsUnspecified() {
		// If bound to unspecified address, advertise all local interfaces
		addrs, err := net.InterfaceAddrs()
		if err != nil {
			return err
		}

		for _, addr := range addrs {
			ifaceIP, _, err := net.ParseCIDR(addr.String())
			if err != nil {
				continue
			}

			// If bound to 0.0.0.0, do not add IPv6 interfaces and if bound to
			// ::, do not add IPv4 interfaces.
			if (ip.To4() == nil) != (ifaceIP.To4() == nil) {
				continue
			}

			netAddr := wire.NewNetAddressV2IPPort(ifaceIP, uint16(port), services)
			_ = addrMgr.AddLocalAddress(netAddr, addrmgr.BoundPrio)
		}
	} else {
		netAddr, err := addrMgr.HostToNetAddress(host, uint16(port), services)
		if err != nil {
			return err
		}

		_ = addrMgr.AddLocalAddress(netAddr, addrmgr.BoundPrio)
	}

	return nil
}

// dynamicTickDuration is a convenience function used to dynamically choose a
// tick duration based on remaining time.  It is primarily used during
// server shutdown to make shutdown warnings more frequent as the shutdown time
// approaches.
func dynamicTickDuration(remaining time.Duration) time.Duration {
	switch {
	case remaining <= time.Second*5:
		return time.Second
	case remaining <= time.Second*15:
		return time.Second * 5
	case remaining <= time.Minute:
		return time.Second * 15
	case remaining <= time.Minute*5:
		return time.Minute
	case remaining <= time.Minute*15:
		return time.Minute * 5
	case remaining <= time.Hour:
		return time.Minute * 15
	}
	return time.Hour
}

// isWhitelisted returns whether the IP address is included in the whitelisted
// networks and IPs.
func isWhitelisted(addr net.Addr) bool {
	if len(cfg.whitelists) == 0 {
		return false
	}

	host, _, err := net.SplitHostPort(addr.String())
	if err != nil {
		srvrLog.Warnf("Unable to SplitHostPort on '%s': %v", addr, err)
		return false
	}
	ip := net.ParseIP(host)
	if ip == nil {
		srvrLog.Warnf("Unable to parse IP '%s'", addr)
		return false
	}

	for _, ipnet := range cfg.whitelists {
		if ipnet.Contains(ip) {
			return true
		}
	}
	return false
}

// checkpointSorter implements sort.Interface to allow a slice of checkpoints to
// be sorted.
type checkpointSorter []chaincfg.Checkpoint

// Len returns the number of checkpoints in the slice.  It is part of the
// sort.Interface implementation.
func (s checkpointSorter) Len() int {
	return len(s)
}

// Swap swaps the checkpoints at the passed indices.  It is part of the
// sort.Interface implementation.
func (s checkpointSorter) Swap(i, j int) {
	s[i], s[j] = s[j], s[i]
}

// Less returns whether the checkpoint with index i should sort before the
// checkpoint with index j.  It is part of the sort.Interface implementation.
func (s checkpointSorter) Less(i, j int) bool {
	return s[i].Height < s[j].Height
}

// fastSyncCheckpoints returns the checkpoints up to the last one that has a
// UTXO set, since fast sync downloads the UTXO set of the last checkpoint.
// The checkpoints are returned unchanged if none has a UTXO set.
func fastSyncCheckpoints(checkpoints []chaincfg.Checkpoint) []chaincfg.Checkpoint {
	for i := len(checkpoints) - 1; i >= 0; i-- {
		if checkpoints[i].UtxoSetHash != nil {
			return checkpoints[:i+1]
		}
	}
	return checkpoints
}

// mergeCheckpoints returns two slices of checkpoints merged into one slice
// such that the checkpoints are sorted by height.  In the case the additional
// checkpoints contain a checkpoint with the same height as a checkpoint in the
// default checkpoints, the additional checkpoint will take precedence and
// overwrite the default one.
func mergeCheckpoints(defaultCheckpoints, additional []chaincfg.Checkpoint) []chaincfg.Checkpoint {
	// Create a map of the additional checkpoints to remove duplicates while
	// leaving the most recently-specified checkpoint.
	extra := make(map[int32]chaincfg.Checkpoint)
	for _, checkpoint := range additional {
		extra[checkpoint.Height] = checkpoint
	}

	// Add all default checkpoints that do not have an override in the
	// additional checkpoints.
	numDefault := len(defaultCheckpoints)
	checkpoints := make([]chaincfg.Checkpoint, 0, numDefault+len(extra))
	for _, checkpoint := range defaultCheckpoints {
		if _, exists := extra[checkpoint.Height]; !exists {
			checkpoints = append(checkpoints, checkpoint)
		}
	}

	// Append the additional checkpoints and return the sorted results.
	for _, checkpoint := range extra {
		checkpoints = append(checkpoints, checkpoint)
	}
	sort.Sort(checkpointSorter(checkpoints))
	return checkpoints
}

// HasUndesiredUserAgent determines whether the server should continue to pursue
// a connection with this peer based on its advertised user agent. It performs
// the following steps:
// 1) Reject the peer if it contains a blacklisted agent.
// 2) If no whitelist is provided, accept all user agents.
// 3) Accept the peer if it contains a whitelisted agent.
// 4) Reject all other peers.
func (sp *serverPeer) HasUndesiredUserAgent(blacklistedAgents,
	whitelistedAgents []string) bool {

	agent := sp.UserAgent()

	// First, if peer's user agent contains any blacklisted substring, we
	// will ignore the connection request.
	for _, blacklistedAgent := range blacklistedAgents {
		if strings.Contains(agent, blacklistedAgent) {
			srvrLog.Debugf("Ignoring peer %s, user agent "+
				"contains blacklisted user agent: %s", sp,
				agent)
			return true
		}
	}

	// If no whitelist is provided, we will accept all user agents.
	if len(whitelistedAgents) == 0 {
		return false
	}

	// Peer's user agent passed blacklist. Now check to see if it contains
	// one of our whitelisted user agents, if so accept.
	for _, whitelistedAgent := range whitelistedAgents {
		if strings.Contains(agent, whitelistedAgent) {
			return false
		}
	}

	// Otherwise, the peer's user agent was not included in our whitelist.
	// Ignore just in case it could stall the initial block download.
	srvrLog.Debugf("Ignoring peer %s, user agent: %s not found in "+
		"whitelist", sp, agent)

	return true
}
