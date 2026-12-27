// Copyright (c) 2026 The bchd developers
// Use of this source code is governed by an ISC
// license that can be found in the LICENSE file.

package indexers

import (
	"testing"

	"github.com/gcash/bchd/chaincfg/chainhash"
	"github.com/gcash/bchd/database"
	"github.com/gcash/bchd/wire"
)

// TestBcmrCache ensures a query reads the segments of a long authchain from
// the database only while the cache holds nothing of its generation, that a
// change to the index raises the generation so the cache isn't used for the
// new state, and that a query of an earlier generation doesn't replace what
// the cache holds.
func TestBcmrCache(t *testing.T) {
	c := newBcmrTestChain(t, 0)
	const n = 10000
	head := chainhash.Hash{3}
	err := c.db.Update(func(dbTx database.Tx) error {
		w, err := newBcmrWriter(dbTx)
		if err != nil {
			return err
		}
		for id := uint64(1); id <= n; id++ {
			s := &bcmrSegment{length: 1, next: id + 1}
			if id == n {
				s.next, s.head = 0, head
			}
			if err := w.putSegment(id, s); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	var cache bcmrCache
	suffix := func(what string) (*bcmrSuffix, uint64, error) {
		t.Helper()
		var got *bcmrSuffix
		var generation uint64
		err := c.db.View(func(dbTx database.Tx) error {
			w, err := newBcmrWriter(dbTx)
			if err != nil {
				return err
			}
			reads := newBcmrReads(dbTx, &cache)
			generation = reads.generation
			got, err = reads.suffix(w, 1)
			if err == nil {
				reads.share()
			}
			return err
		})
		return got, generation, err
	}
	got, generation, err := suffix("first")
	if err != nil {
		t.Fatal(err)
	}
	if got.segments != n || got.length != n || got.head != head {
		t.Fatalf("suffix %+v, want %d segments to %v", *got, n, head)
	}
	if generation == 0 {
		t.Fatal("writing segments left the generation at 0")
	}

	// Without the segments in the database, but at the same generation,
	// the cache answers.
	err = c.db.Update(func(dbTx database.Tx) error {
		w, err := newBcmrWriter(dbTx)
		if err != nil {
			return err
		}
		for id := uint64(2); id <= n; id++ {
			if err := w.buckets[bcmrSegments].Delete(bcmrSegmentKey(id)); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if got, _, err := suffix("cached"); err != nil || got.segments != n {
		t.Fatalf("from the cache: %+v, %v, want %d segments", got, err, n)
	}

	// A change raises the generation, and the cache isn't used: the
	// segments it would need are gone from the database.
	err = c.db.Update(func(dbTx database.Tx) error {
		w, err := newBcmrWriter(dbTx)
		if err != nil {
			return err
		}
		return w.putSegment(1, &bcmrSegment{length: 1, next: 2})
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, later, err := suffix("changed"); err == nil {
		t.Fatalf("generation %d after %d used the cache", later, generation)
	}

	// A query of an earlier generation leaves the cache as it is.
	cache.mtx.Lock()
	cache.generation = generation + 5
	cache.mtx.Unlock()
	stale := &bcmrReads{cache: &cache, generation: generation,
		suffixes: map[uint64]*bcmrSuffix{n + 7: {}}}
	stale.share()
	cache.mtx.Lock()
	defer cache.mtx.Unlock()
	if _, ok := cache.suffixes[n+7]; ok || cache.generation != generation+5 {
		t.Fatal("a query of an earlier generation changed the cache")
	}
}

// TestBcmrGenerationRaised ensures connecting and disconnecting a block that
// changes the index raise its generation.
func TestBcmrGenerationRaised(t *testing.T) {
	c := newBcmrTestChain(t, 0)
	generation := func() uint64 {
		var g uint64
		if err := c.db.View(func(dbTx database.Tx) error {
			g = fetchBcmrGeneration(dbTx)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		return g
	}
	before := generation()
	authbase := bcmrTestTx([]wire.OutPoint{c.funding()}, bcmrOut())
	c.connect(false, authbase, bcmrTestTx(
		[]wire.OutPoint{bcmrOutPoint(authbase)}, bcmrOut(), bcmrPub(1)))
	connected := generation()
	if connected <= before {
		t.Fatalf("connecting left the generation at %d", connected)
	}
	c.disconnect()
	if got := generation(); got <= connected {
		t.Fatalf("disconnecting left the generation at %d, after %d", got,
			connected)
	}
}
