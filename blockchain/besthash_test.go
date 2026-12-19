// Copyright (c) 2026 The bchd developers
// Use of this source code is governed by an ISC
// license that can be found in the LICENSE file.

package blockchain

import (
	"path/filepath"
	"testing"

	"github.com/gcash/bchd/chaincfg"
	"github.com/gcash/bchd/chaincfg/chainhash"
	"github.com/gcash/bchd/database"
)

// TestDBFetchBestHash ensures DBFetchBestHash gives the best block as the
// chain stored it, at the genesis block and after a reorganization.
func TestDBFetchBestHash(t *testing.T) {
	params := chaincfg.RegressionNetParams
	check := func(db database.DB, want *chainhash.Hash) {
		t.Helper()
		err := db.View(func(dbTx database.Tx) error {
			hash, err := DBFetchBestHash(dbTx)
			if err != nil {
				return err
			}
			if *hash != *want {
				t.Errorf("best hash %v, want %v", hash, want)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}

	chain, db, err := openTestChain(t, filepath.Join(t.TempDir(), "db"), &params)
	if err != nil {
		t.Fatalf("failed to open chain: %v", err)
	}
	check(db, &chain.BestSnapshot().Hash)
	check(db, params.GenesisHash)
	db.Close()

	r := newReorgTest(t, filepath.Join(t.TempDir(), "db"), &params)
	defer r.db.Close()
	check(r.db, r.branch[2].Hash())
}
