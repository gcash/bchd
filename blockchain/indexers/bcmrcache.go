// Copyright (c) 2026 The bchd developers
// Use of this source code is governed by an ISC
// license that can be found in the LICENSE file.

package indexers

import (
	"sync"

	"github.com/gcash/bchd/database"
)

// bcmrGenerationKey is the key, in the index's bucket, of the index's
// generation, which every database transaction that changes the index's
// entries raises by one.  It is not in the undo records, so disconnecting a
// block raises it too, and two states of the index never share a generation.
// An index without it is at generation 0.
var bcmrGenerationKey = []byte("generation")

// bcmrCacheMaxEntries bounds the segments and the suffixes the cache keeps,
// and those a single query keeps on its way, of which it then shares as many
// as fit.  A segment or a suffix takes about 150 bytes with its map entry.
const bcmrCacheMaxEntries = 1 << 17

// fetchBcmrGeneration returns the generation of the index in dbTx.
func fetchBcmrGeneration(dbTx database.Tx) uint64 {
	top := dbTx.Metadata().Bucket(bcmrIndexKey)
	if top == nil {
		return 0
	}
	raw := top.Get(bcmrGenerationKey)
	if len(raw) != 8 {
		return 0
	}
	return byteOrder.Uint64(raw)
}

// raiseGeneration raises the index's generation by one, the first time the
// writer changes the index.
func (w *bcmrWriter) raiseGeneration() error {
	if w.raised {
		return nil
	}
	var generation uint64
	if raw := w.buckets[bcmrTop].Get(bcmrGenerationKey); len(raw) == 8 {
		generation = byteOrder.Uint64(raw)
	}
	value := make([]byte, 8)
	byteOrder.PutUint64(value, generation+1)
	if err := w.buckets[bcmrTop].Put(bcmrGenerationKey, value); err != nil {
		return err
	}
	w.raised = true
	return nil
}

// bcmrCache keeps the segments and the suffixes that queries read, of one
// generation of the index, so that a query reads the segments of a long
// authchain from the database only once while the index stays as it is.
// Every query is answered from a database snapshot whose generation it reads,
// and it uses what the cache holds only when that is of the same generation,
// so an answer never mixes two states of the index.
type bcmrCache struct {
	mtx        sync.Mutex
	generation uint64
	segments   map[uint64]*bcmrSegment
	suffixes   map[uint64]*bcmrSuffix
}

// bcmrReads is what a query reads of the segments in its database snapshot,
// with the cache's segments and suffixes of the snapshot's generation.  The
// segments and suffixes it holds are never changed once read, as other
// queries share them.
type bcmrReads struct {
	cache      *bcmrCache
	generation uint64
	segments   map[uint64]*bcmrSegment
	suffixes   map[uint64]*bcmrSuffix
}

// newBcmrReads returns the reads of a query in the snapshot of dbTx, which use
// cache, unless it is nil.
func newBcmrReads(dbTx database.Tx, cache *bcmrCache) *bcmrReads {
	r := &bcmrReads{
		cache:    cache,
		segments: make(map[uint64]*bcmrSegment),
		suffixes: make(map[uint64]*bcmrSuffix),
	}
	if dbTx != nil {
		r.generation = fetchBcmrGeneration(dbTx)
	}
	return r
}

// segment returns the segment with the passed ID, which the index must hold.
func (r *bcmrReads) segment(w *bcmrWriter, id uint64) (*bcmrSegment, error) {
	if s, ok := r.segments[id]; ok {
		return s, nil
	}
	if r.cache != nil {
		r.cache.mtx.Lock()
		s, ok := r.cache.segments[id]
		if r.cache.generation != r.generation {
			ok = false
		}
		r.cache.mtx.Unlock()
		if ok {
			return s, nil
		}
	}
	s, err := readBcmrSegment(w, id)
	if err != nil {
		return nil, err
	}
	if len(r.segments) < bcmrCacheMaxEntries {
		r.segments[id] = s
	}
	return s, nil
}

// lookupSuffix returns the suffix of the segments from the passed one on, if
// the query or the cache holds it.
func (r *bcmrReads) lookupSuffix(id uint64) (*bcmrSuffix, bool) {
	if s, ok := r.suffixes[id]; ok {
		return s, true
	}
	if r.cache == nil {
		return nil, false
	}
	r.cache.mtx.Lock()
	defer r.cache.mtx.Unlock()
	if r.cache.generation != r.generation {
		return nil, false
	}
	s, ok := r.cache.suffixes[id]
	return s, ok
}

// addSuffix keeps the suffix of the segments from the passed one on, while
// the query holds fewer than bcmrCacheMaxEntries.
func (r *bcmrReads) addSuffix(id uint64, s *bcmrSuffix) {
	if len(r.suffixes) < bcmrCacheMaxEntries {
		r.suffixes[id] = s
	}
}

// share adds what the query read to the cache, which drops what it holds
// when the query's generation is later, and keeps what it holds when it is
// earlier, as the query then read a state of the index that is gone.
func (r *bcmrReads) share() {
	c := r.cache
	if c == nil || len(r.segments) == 0 && len(r.suffixes) == 0 {
		return
	}
	c.mtx.Lock()
	defer c.mtx.Unlock()
	switch {
	case r.generation < c.generation:
		return
	case r.generation > c.generation || c.segments == nil:
		c.generation = r.generation
		c.segments = make(map[uint64]*bcmrSegment)
		c.suffixes = make(map[uint64]*bcmrSuffix)
	}
	for id, s := range r.segments {
		if len(c.segments) >= bcmrCacheMaxEntries {
			break
		}
		c.segments[id] = s
	}
	for id, s := range r.suffixes {
		if len(c.suffixes) >= bcmrCacheMaxEntries {
			break
		}
		c.suffixes[id] = s
	}
}
