// Copyright (c) 2026 The bchd developers
// Use of this source code is governed by an ISC
// license that can be found in the LICENSE file.

package main

import (
	"bytes"
	"testing"
	"time"

	"github.com/gcash/bchd/peer"
	"github.com/gcash/bchd/wire"
	"github.com/gcash/bchutil"
	"github.com/gcash/bchutil/bloom"
	"github.com/gcash/bchutil/gcs/builder"
)

// TestMempoolFilterCache ensures that the filter of the mempool that
// getcfmempool serves is built once while the mempool stays the same, and
// built again after each change, matching a filter built fresh from the pool.
func TestMempoolFilterCache(t *testing.T) {
	h := newMempoolTestHarness(t, 1)
	pool := h.server.cfg.TxMemPool
	s := &server{txMemPool: pool}

	fresh := func() []byte {
		t.Helper()
		var txs []*wire.MsgTx
		for _, txDesc := range pool.TxDescs() {
			txs = append(txs, txDesc.Tx.MsgTx())
		}
		filter, err := builder.BuildMempoolFilter(txs)
		if err != nil {
			t.Fatal(err)
		}
		filterBytes, err := filter.NBytes()
		if err != nil {
			t.Fatal(err)
		}
		return filterBytes
	}
	served := func() []byte {
		t.Helper()
		filterBytes, err := s.mempoolFilter()
		if err != nil {
			t.Fatal(err)
		}
		return filterBytes
	}

	empty := served()
	if !bytes.Equal(empty, fresh()) {
		t.Fatal("the filter served for the empty mempool is not its own")
	}
	if again := served(); &again[0] != &empty[0] {
		t.Fatal("the filter was built again for an unchanged mempool")
	}

	tx := bchutil.NewTx(h.spend(t, h.outputs[0], 1000))
	if _, err := pool.ProcessTransaction(tx, false, 0); err != nil {
		t.Fatal(err)
	}
	added := served()
	if bytes.Equal(added, empty) || !bytes.Equal(added, fresh()) {
		t.Fatal("the filter served after a transaction joined the " +
			"mempool is not the mempool's")
	}
	if again := served(); &again[0] != &added[0] {
		t.Fatal("the filter was built again for an unchanged mempool")
	}

	pool.RemoveTransaction(tx, false)
	removed := served()
	if &removed[0] == &added[0] || !bytes.Equal(removed, fresh()) {
		t.Fatal("the filter served after a transaction left the " +
			"mempool is not the mempool's")
	}
}

// TestMempoolFiltersBuildApart ensures that a build of the mempool's script
// filter, which looks up the outputs every mempool transaction spends, doesn't
// hold up requests for its regular and input prefix filters, and that each of
// those doesn't hold up the others.
func TestMempoolFiltersBuildApart(t *testing.T) {
	h := newMempoolTestHarness(t, 1)
	s := &server{txMemPool: h.server.cfg.TxMemPool}

	builds := []struct {
		name  string
		mtx   func() func()
		build func() ([]byte, error)
	}{{
		name: "regular",
		mtx: func() func() {
			s.mempoolFilterMtx.Lock()
			return s.mempoolFilterMtx.Unlock
		},
		build: s.mempoolFilter,
	}, {
		name: "input prefix",
		mtx: func() func() {
			s.mempoolRPAFilterMtx.Lock()
			return s.mempoolRPAFilterMtx.Unlock
		},
		build: s.mempoolRPAFilter,
	}, {
		name: "script",
		mtx: func() func() {
			s.mempoolScriptFilterMtx.Lock()
			return s.mempoolScriptFilterMtx.Unlock
		},
		build: s.mempoolScriptFilter,
	}}
	for _, busy := range builds {
		// Holding a filter's mutex stands for a build of it in progress.
		unlock := busy.mtx()
		for _, other := range builds {
			if other.name == busy.name {
				continue
			}
			done := make(chan error, 1)
			go func() {
				_, err := other.build()
				done <- err
			}()
			select {
			case err := <-done:
				if err != nil {
					unlock()
					t.Fatalf("%s filter: %v", other.name, err)
				}
			case <-time.After(5 * time.Second):
				unlock()
				t.Fatalf("the %s filter waited for a build of the %s "+
					"filter", other.name, busy.name)
			}
		}
		unlock()
	}
}

// TestMempoolRequestBanScores ensures that a peer can ask for the mempool's
// filter and then for the mempool three times in a row without being banned,
// as a mobile wallet asks each time it starts or wakes, and that it is banned
// the fourth time.
func TestMempoolRequestBanScores(t *testing.T) {
	useTestConfig(t, &config{BanThreshold: defaultBanThreshold})
	h := newMempoolTestHarness(t, 1)
	sp := &serverPeer{
		Peer: peer.NewInboundPeer(&peer.Config{}),
		server: &server{
			services:  wire.SFNodeBloom | wire.SFNodeCF,
			txMemPool: h.server.cfg.TxMemPool,
			banPeers:  make(chan *serverPeer, 2),
			quit:      make(chan struct{}),
		},
		filter: bloom.LoadFilter(nil),
	}
	request := func() {
		sp.OnGetCFMemPool(nil, wire.NewMsgGetCFMempool(wire.GCSFilterRegular))
		sp.OnMemPool(nil, wire.NewMsgMemPool())
	}

	for i := 1; i <= 3; i++ {
		request()
		if len(sp.server.banPeers) != 0 {
			t.Fatalf("banned after %d requests in a row", i)
		}
	}
	request()
	if len(sp.server.banPeers) == 0 {
		t.Fatal("not banned after four requests in a row")
	}
}
