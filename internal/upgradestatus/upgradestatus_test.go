// Copyright (c) 2026 The bchd developers
// Use of this source code is governed by an ISC
// license that can be found in the LICENSE file.

package upgradestatus

import (
	"testing"

	"github.com/gcash/bchd/chaincfg"
)

// TestNetName ensures the name of the upgrade gives each network the
// name other nodes give it.
func TestNetName(t *testing.T) {
	for _, test := range []struct {
		params *chaincfg.Params
		want   string
	}{
		{&chaincfg.MainNetParams, "mainnet"},
		{&chaincfg.TestNet3Params, "testnet"},
		{&chaincfg.TestNet4Params, "test4net"},
		{&chaincfg.ChipNetParams, "chipnet"},
		{&chaincfg.RegressionNetParams, "regtestnet"},
		{&chaincfg.SimNetParams, "simnet"},
	} {
		if got := netName(test.params); got != test.want {
			t.Errorf("%s: got %q, want %q", test.params.Name, got,
				test.want)
		}
	}
}
