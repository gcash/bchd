// Copyright (c) 2026 The bchd developers
// Use of this source code is governed by an ISC
// license that can be found in the LICENSE file.

package main

import (
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gcash/bchd/chaincfg/chainhash"
	"github.com/gcash/bchd/mempool"
	"github.com/gcash/bchd/peer"
	"github.com/gcash/bchd/wire"
	"github.com/gcash/bchutil"
	"github.com/gcash/bchutil/gcs/builder"
)

const (
	// mpFilterInterval is how long the node gathers the transactions it
	// admits to its mempool before it builds their filter, so a wallet
	// hears of a payment within about that long.
	mpFilterInterval = 5 * time.Second

	// mpFilterMaxTxs and mpFilterMaxBytes close an interval early, so that
	// its filter and its transactions stay small enough to send however
	// many transactions the node admits.
	mpFilterMaxTxs   = 10000
	mpFilterMaxBytes = 8000000

	// mpFilterKeep is how many closed intervals the node keeps for wallets
	// that reconnect: an hour of them at one every mpFilterInterval.
	mpFilterKeep = 720

	// mpFilterMaxKeptBytes bounds the memory held by kept interval txids
	// and filters under heavy load, alongside mpFilterKeep.
	mpFilterMaxKeptBytes = 16 * 1024 * 1024

	// mpFilterBanScore and mpTxsBanScore are added to the ban score of a
	// peer for a getmpfilters and a getmptxs message.  A wallet that
	// downloads every interval, as one that hides what it watches does
	// while intervals are small, sends a getmptxs every mpFilterInterval,
	// which at 2 each settles at a score near 35.
	mpFilterBanScore = 10
	mpTxsBanScore    = 2

	// mpFiltersMaxPerReq bounds how many mpfilter messages a single
	// getmpfilters request can return. A wallet that was offline longer
	// asks again from the next sequence number.
	mpFiltersMaxPerReq = 128
)

// mpTxsMaxBytes is how many bytes of transactions, and of the IDs of those the
// mempool no longer has, one getmptxs is answered with before stopping prior
// to the interval that would cross the limit. The peer
// sees which intervals came, and asks for the rest.
var mpTxsMaxBytes = 8000000

// mpInterval is a closed interval of transactions the node admitted to its
// mempool. It keeps their IDs, not the transactions, which are read from the
// mempool when a peer asks for them.
type mpInterval struct {
	seq    uint32
	time   int64
	hash   chainhash.Hash
	txids  []chainhash.Hash
	filter []byte
}

// memSize returns an estimate of the memory retained by the interval.
func (iv *mpInterval) memSize() int {
	return len(iv.txids)*chainhash.HashSize + len(iv.filter) + 128
}

// msg returns the mpfilter message of the interval.
func (iv *mpInterval) msg() *wire.MsgMpFilter {
	return &wire.MsgMpFilter{
		FilterType:   wire.GCSFilterScripts,
		Seq:          iv.seq,
		Time:         iv.time,
		IntervalHash: iv.hash,
		TxCount:      uint32(len(iv.txids)),
		Data:         iv.filter,
	}
}

// mpPendingBatch holds a closed open interval waiting to have its filter built
// off the hot path and outside mpFilters.mtx.
type mpPendingBatch struct {
	txs            []*wire.MsgTx
	prevOutScripts [][]byte
}

// mpFilters gathers the transactions the node admits to its mempool into
// short intervals, builds the script filter (filter type 1, gcash/bchd#767)
// of each, sends it to the peers that asked with sendmpfilter, and keeps the
// latest for those that reconnect. A wallet matches each filter with its own
// scripts and token categories and asks for an interval's transactions only
// when it matches, so nothing it watches reaches the node.
type mpFilters struct {
	mtx sync.Mutex

	// buildMtx serializes filter builds in drainPending so intervals are
	// numbered and appended in order without holding mtx.
	buildMtx sync.Mutex

	// The open interval: its transactions, the scripts of the outputs they
	// spend, in order, and their size.
	txs            []*wire.MsgTx
	prevOutScripts [][]byte
	bytes          int

	// pending holds closed batches queued for drainPending to build.
	pending []mpPendingBatch

	// flushCh wakes serve when add closes a full interval.
	flushCh chan struct{}

	// nextSeq numbers the next interval that closes. It starts from the
	// time the node started, in seconds, so it keeps growing across
	// restarts while intervals close less than once a second on average.
	// A number is skipped when gathering restarts after there were no
	// subscribers and when an interval's filter can't be built, so a gap
	// tells a wallet that asks with getmpfilters that it missed intervals
	// and should ask for getcfmempool.
	nextSeq uint32

	// kept holds the latest closed intervals, oldest first, and keptBytes
	// tracks the sum of their memSize().
	kept      []*mpInterval
	keptBytes int

	// subscribers are the peers that sent sendmpfilter.
	subscribers map[*serverPeer]struct{}

	// subscriberCount mirrors len(subscribers) so addMempoolTxs can skip
	// UTXO lookups lock-free when no peer is subscribed.
	subscriberCount atomic.Int32

	now func() time.Time
}

// newMpFilters returns an empty mpFilters.
func newMpFilters() *mpFilters {
	return &mpFilters{
		flushCh:     make(chan struct{}, 1),
		nextSeq:     uint32(time.Now().Unix()),
		subscribers: make(map[*serverPeer]struct{}),
		now:         time.Now,
	}
}

// hasSubscribers reports whether at least one peer has subscribed with
// sendmpfilter.
func (m *mpFilters) hasSubscribers() bool {
	return m.subscriberCount.Load() > 0
}

// pruneSubscribersLocked removes disconnected peers and updates
// subscriberCount. It must be called with m.mtx held.
func (m *mpFilters) pruneSubscribersLocked() {
	for sp := range m.subscribers {
		if !sp.Connected() {
			delete(m.subscribers, sp)
		}
	}
	m.subscriberCount.Store(int32(len(m.subscribers)))
}

// add puts a transaction the mempool admitted in the open interval, with the
// scripts of the outputs it spends, each with its token prefix in front. When
// the interval fills, it moves the batch to pending and signals serve without
// building the filter under the lock or on the caller's goroutine.
func (m *mpFilters) add(tx *wire.MsgTx, prevOutScripts [][]byte) {
	m.mtx.Lock()
	m.txs = append(m.txs, tx)
	m.prevOutScripts = append(m.prevOutScripts, prevOutScripts...)
	m.bytes += tx.SerializeSize()
	flush := false
	if len(m.txs) >= mpFilterMaxTxs || m.bytes >= mpFilterMaxBytes {
		m.pending = append(m.pending, mpPendingBatch{
			txs:            m.txs,
			prevOutScripts: m.prevOutScripts,
		})
		m.txs, m.prevOutScripts, m.bytes = nil, nil, 0
		flush = true
	}
	m.mtx.Unlock()

	if flush {
		select {
		case m.flushCh <- struct{}{}:
		default:
		}
	}
}

// tick closes the open interval and builds any queued intervals outside the
// lock. When no subscribers remain after pruning, open and pending batches are
// dropped with no filter build. It is called every mpFilterInterval.
func (m *mpFilters) tick() {
	m.mtx.Lock()
	m.pruneSubscribersLocked()
	if len(m.subscribers) == 0 {
		m.txs, m.prevOutScripts, m.bytes = nil, nil, 0
		m.pending = nil
		m.mtx.Unlock()
		return
	}
	if len(m.txs) > 0 {
		m.pending = append(m.pending, mpPendingBatch{
			txs:            m.txs,
			prevOutScripts: m.prevOutScripts,
		})
		m.txs, m.prevOutScripts, m.bytes = nil, nil, 0
	}
	m.mtx.Unlock()

	m.drainPending()
}

// drainPending builds and publishes all queued batches in FIFO order with the
// expensive hash and GCS filter construction done outside m.mtx.
func (m *mpFilters) drainPending() {
	m.buildMtx.Lock()
	defer m.buildMtx.Unlock()

	for {
		m.mtx.Lock()
		m.pruneSubscribersLocked()
		if len(m.subscribers) == 0 {
			m.txs, m.prevOutScripts, m.bytes = nil, nil, 0
			m.pending = nil
			m.mtx.Unlock()
			return
		}
		if len(m.pending) == 0 {
			m.mtx.Unlock()
			return
		}
		batch := m.pending[0]
		m.pending[0] = mpPendingBatch{}
		m.pending = m.pending[1:]
		if len(m.pending) == 0 {
			m.pending = nil
		}
		m.mtx.Unlock()

		iv := &mpInterval{
			time:  m.now().Unix(),
			txids: make([]chainhash.Hash, len(batch.txs)),
		}
		for i, tx := range batch.txs {
			iv.txids[i] = tx.TxHash()
		}
		iv.hash = wire.MpIntervalHash(iv.txids)
		filter, err := builder.BuildTxScriptFilter(&iv.hash, batch.txs, batch.prevOutScripts)
		if err == nil {
			iv.filter, err = filter.NBytes()
		}
		if err != nil {
			peerLog.Errorf("Could not build the mempool filter of %d "+
				"transactions: %v", len(iv.txids), err)
			m.mtx.Lock()
			m.nextSeq++
			m.mtx.Unlock()
			continue
		}

		m.mtx.Lock()
		iv.seq = m.nextSeq
		m.nextSeq++
		m.appendKeptLocked(iv)
		m.pruneSubscribersLocked()
		subs := make([]*serverPeer, 0, len(m.subscribers))
		for sp := range m.subscribers {
			subs = append(subs, sp)
		}
		m.mtx.Unlock()

		msg := iv.msg()
		for _, sp := range subs {
			sp.QueueMessage(msg, nil)
		}
	}
}

// appendKeptLocked appends iv to m.kept and evicts the oldest entries to stay
// within both mpFilterKeep and mpFilterMaxKeptBytes (always keeping at least
// the newest interval). It must be called with m.mtx held.
func (m *mpFilters) appendKeptLocked(iv *mpInterval) {
	m.kept = append(m.kept, iv)
	m.keptBytes += iv.memSize()

	drop := 0
	for len(m.kept)-drop > mpFilterKeep ||
		(len(m.kept)-drop > 1 && m.keptBytes > mpFilterMaxKeptBytes) {
		m.keptBytes -= m.kept[drop].memSize()
		m.kept[drop] = nil
		drop++
	}
	if drop > 0 {
		m.kept = m.kept[drop:]
		if cap(m.kept) > 2*len(m.kept)+16 {
			compacted := make([]*mpInterval, len(m.kept))
			copy(compacted, m.kept)
			m.kept = compacted
		}
	}
}

// subscribe adds a peer to those that get each interval's filter. When no
// peer was subscribed before, it skips a sequence number so that a gap tells a
// wallet that reconnects that intervals may have been missed while nobody was
// subscribed, and it should ask for getcfmempool.
func (m *mpFilters) subscribe(sp *serverPeer) {
	m.mtx.Lock()
	m.pruneSubscribersLocked()
	if len(m.subscribers) == 0 {
		m.nextSeq++
	}
	m.subscribers[sp] = struct{}{}
	m.subscriberCount.Store(int32(len(m.subscribers)))
	m.mtx.Unlock()
}

// since returns the kept intervals numbered startSeq or above, oldest first.
func (m *mpFilters) since(startSeq uint32) []*mpInterval {
	m.mtx.Lock()
	defer m.mtx.Unlock()
	for i, iv := range m.kept {
		if iv.seq >= startSeq {
			return append([]*mpInterval(nil), m.kept[i:]...)
		}
	}
	return nil
}

// interval returns the kept interval numbered seq, or nil.
func (m *mpFilters) interval(seq uint32) *mpInterval {
	if ivs := m.run(seq, seq); len(ivs) == 1 {
		return ivs[0]
	}
	return nil
}

// run returns the kept intervals numbered firstSeq to lastSeq, oldest first.
func (m *mpFilters) run(firstSeq, lastSeq uint32) []*mpInterval {
	m.mtx.Lock()
	defer m.mtx.Unlock()
	var ivs []*mpInterval
	for _, iv := range m.kept {
		if iv.seq >= firstSeq && iv.seq <= lastSeq {
			ivs = append(ivs, iv)
		}
	}
	return ivs
}

// serve closes the open interval every mpFilterInterval and drains full
// batches signalled by add until quit closes.
func (m *mpFilters) serve(quit <-chan struct{}) {
	ticker := time.NewTicker(mpFilterInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			m.tick()
		case <-m.flushCh:
			m.drainPending()
		case <-quit:
			return
		}
	}
}

// mpFilterTxsQueued is how many batches of admitted transactions wait for
// mpFilterTxHandler before queueing another waits for it.  The batches are
// pointers to transactions the mempool already holds.
const mpFilterTxsQueued = 1000

// queueMempoolTxs queues transactions the mempool just admitted for
// mpFilterTxHandler, which puts them in the open interval of the mempool
// filters.  The transactions are relayed from the goroutine that admitted
// them, as the sync manager's, which then does not look up the outputs they
// spend a second time.  When no peer has subscribed with sendmpfilter,
// nothing is queued.  A server with no queue adds them at once.
func (s *server) queueMempoolTxs(txns []*mempool.TxDesc) {
	if s.mpFilters == nil || !s.mpFilters.hasSubscribers() {
		return
	}
	if s.mpFilterTxs == nil {
		s.addMempoolTxs(txns)
		return
	}
	select {
	case s.mpFilterTxs <- txns:
	case <-s.quit:
	}
}

// mpFilterTxHandler puts the transactions queueMempoolTxs queued in the open
// interval of the mempool filters, in the order they were queued, until the
// server quits.  It must be run as a goroutine.
func (s *server) mpFilterTxHandler() {
	defer s.wg.Done()
	for {
		select {
		case txns := <-s.mpFilterTxs:
			s.addMempoolTxs(txns)
		case <-s.quit:
			return
		}
	}
}

// addMempoolTxs puts transactions the mempool just admitted in the open
// interval of the mempool filters. When no peer has subscribed with
// sendmpfilter, no UTXO lookups or interval work is done. A transaction whose
// spent outputs can't all be found any more, as when a block took it
// meanwhile, is left out.
func (s *server) addMempoolTxs(txns []*mempool.TxDesc) {
	if s.mpFilters == nil || !s.mpFilters.hasSubscribers() {
		return
	}
	for _, txDesc := range txns {
		prevOutScripts, err := s.spentScripts(txDesc.Tx)
		if err != nil {
			// Any other failure leaves a transaction that is still in
			// the mempool out of every interval, which a wallet can't
			// tell, so it is logged.
			if !errors.Is(err, errSpentOutputGone) {
				peerLog.Warnf("Transaction %v is in no mempool filter: %v",
					txDesc.Tx.Hash(), err)
			}
			continue
		}
		s.mpFilters.add(txDesc.Tx.MsgTx(), prevOutScripts)
	}
}

// errSpentOutputGone is returned by spentScripts for a transaction that spends
// an output found in neither the UTXO set nor the mempool, as when a block
// took the transaction meanwhile.
var errSpentOutputGone = errors.New("an output the transaction spends is gone")

// spentScripts returns the scripts of the outputs a mempool transaction
// spends, in order, from the UTXO set and the mempool, as the script filter
// builder takes them: the script of an output that carries tokens has its
// token prefix in front, as the spend journal keeps it. It returns
// errSpentOutputGone when an output can't be found any more, and the error of
// the lookup when that fails.
func (s *server) spentScripts(tx *bchutil.Tx) ([][]byte, error) {
	view, err := s.txMemPool.FetchInputUtxos(tx)
	if err != nil {
		return nil, err
	}
	msgTx := tx.MsgTx()
	prevOutScripts := make([][]byte, 0, len(msgTx.TxIn))
	for _, txIn := range msgTx.TxIn {
		entry := view.LookupEntry(txIn.PreviousOutPoint)
		if entry == nil {
			return nil, errSpentOutputGone
		}
		script := entry.PkScript()
		if tokenData := entry.TokenData(); !tokenData.IsEmpty() {
			prefix := tokenData.TokenDataBuffer()
			script = append(prefix.Bytes(), script...)
		}
		prevOutScripts = append(prevOutScripts, script)
	}
	return prevOutScripts, nil
}

// mempoolScriptFilter returns the script filter of the whole mempool, keyed
// by the zero hash as the regular filter of the mempool is. A wallet asks for
// it when it starts, for the transactions admitted before the intervals the
// node still keeps, and to compare what two peers show. It is built again
// only when the mempool changed.
func (s *server) mempoolScriptFilter() ([]byte, error) {
	s.mempoolScriptFilterMtx.Lock()
	defer s.mempoolScriptFilterMtx.Unlock()

	changes := s.txMemPool.Changes()
	if s.mempoolScriptFilterBytes != nil && s.mempoolScriptFilterChanges == changes {
		return s.mempoolScriptFilterBytes, nil
	}
	filterBytes, err := mempoolScriptFilterOf(s.txMemPool.TxDescs(), s.spentScripts)
	if err != nil {
		return nil, err
	}
	s.mempoolScriptFilterBytes = filterBytes
	s.mempoolScriptFilterChanges = changes
	return filterBytes, nil
}

// mempoolScriptFilterOf builds the script filter of the given mempool
// transactions, keyed by the zero hash. spent returns the scripts of the
// outputs a transaction spends, as spentScripts does. A transaction whose
// spent outputs are gone has left the mempool, and is left out. Any other
// failure gives no filter: one without a transaction that is still in the
// mempool would be taken for the whole of it, and kept until the mempool
// changed.
func mempoolScriptFilterOf(txDescs []*mempool.TxDesc,
	spent func(*bchutil.Tx) ([][]byte, error)) ([]byte, error) {

	var txs []*wire.MsgTx
	var prevOutScripts [][]byte
	for _, txDesc := range txDescs {
		scripts, err := spent(txDesc.Tx)
		if errors.Is(err, errSpentOutputGone) {
			continue
		}
		if err != nil {
			return nil, err
		}
		txs = append(txs, txDesc.Tx.MsgTx())
		prevOutScripts = append(prevOutScripts, scripts...)
	}
	filter, err := builder.BuildTxScriptFilter(&chainhash.Hash{}, txs, prevOutScripts)
	if err != nil {
		return nil, err
	}
	return filter.NBytes()
}

// mpFiltersFor returns the mempool filters when the node keeps them and the
// filter type is the script filter's, the only one they are built for.
func (sp *serverPeer) mpFiltersFor(filterType wire.FilterType, command string) *mpFilters {
	if sp.server.mpFilters == nil || filterType != wire.GCSFilterScripts {
		peerLog.Debugf("Ignoring %s from %s: no mempool filters of type %v",
			command, sp, filterType)
		return nil
	}
	return sp.server.mpFilters
}

// OnSendMpFilter is invoked when a peer receives a sendmpfilter bitcoin
// message. From then on the peer gets the filter of each interval of
// transactions the node admits to its mempool, as the interval closes.
func (sp *serverPeer) OnSendMpFilter(_ *peer.Peer, msg *wire.MsgSendMpFilter) {
	if m := sp.mpFiltersFor(msg.FilterType, "sendmpfilter"); m != nil {
		m.subscribe(sp)
	}
}

// OnGetMpFilters is invoked when a peer receives a getmpfilters bitcoin
// message. It sends up to mpFiltersMaxPerReq filters of the intervals the node
// still keeps from the sequence number asked for, waiting for each reply to
// go out before queueing the next.
func (sp *serverPeer) OnGetMpFilters(_ *peer.Peer, msg *wire.MsgGetMpFilters) {
	m := sp.mpFiltersFor(msg.FilterType, "getmpfilters")
	if m == nil {
		return
	}
	sp.addBanScore(0, mpFilterBanScore, "getmpfilters")
	ivs := m.since(msg.StartSeq)
	if len(ivs) > mpFiltersMaxPerReq {
		ivs = ivs[:mpFiltersMaxPerReq]
	}
	for _, iv := range ivs {
		if !sp.Connected() {
			break
		}
		done := make(chan struct{}, 1)
		sp.QueueMessage(iv.msg(), done)
		<-done
	}
}

// OnGetMpTxs is invoked when a peer receives a getmptxs bitcoin message. It
// sends every transaction of each interval in the run asked for, so the node
// doesn't learn which one the peer wants: the transaction while the mempool
// has it, or only its ID once it was mined or dropped. Each reply is waited
// on before queueing the next, and replies stop before crossing mpTxsMaxBytes.
func (sp *serverPeer) OnGetMpTxs(_ *peer.Peer, msg *wire.MsgGetMpTxs) {
	m := sp.mpFiltersFor(msg.FilterType, "getmptxs")
	if m == nil {
		return
	}
	sp.addBanScore(0, mpTxsBanScore, "getmptxs")
	sent := 0
	for _, iv := range m.run(msg.FirstSeq, msg.LastSeq) {
		if !sp.Connected() {
			break
		}
		reply := &wire.MsgMpTxs{
			FilterType: msg.FilterType,
			Seq:        iv.seq,
			Txs:        make([]wire.MpTx, len(iv.txids)),
		}
		// Each entry is counted as it is sent: a flag, then the
		// transaction, or only its ID once the mempool no longer has it,
		// so that a run of IDs is held to the limit too.
		ivBytes := 0
		for i := range iv.txids {
			reply.Txs[i].TxID = iv.txids[i]
			entryBytes := 1 + chainhash.HashSize
			if sp.server.txMemPool != nil {
				if tx, err := sp.server.txMemPool.FetchTransaction(&iv.txids[i]); err == nil {
					reply.Txs[i].Tx = tx.MsgTx()
					entryBytes = 1 + tx.MsgTx().SerializeSize()
				}
			}
			ivBytes += entryBytes
		}
		if sent > 0 && sent+ivBytes > mpTxsMaxBytes {
			break
		}
		sent += ivBytes
		done := make(chan struct{}, 1)
		sp.QueueMessage(reply, done)
		<-done
	}
}
