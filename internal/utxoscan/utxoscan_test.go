// Copyright (c) 2026 The bchd developers
// Use of this source code is governed by an ISC
// license that can be found in the LICENSE file.

package utxoscan

import (
	"bytes"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/gcash/bchd/bchec"
	"github.com/gcash/bchd/chaincfg"
	"github.com/gcash/bchd/chaincfg/chainhash"
	"github.com/gcash/bchd/txscript"
	"github.com/gcash/bchutil"
	"github.com/gcash/bchutil/hdkeychain"
)

func testPrivKey(t *testing.T, seed byte) *bchec.PrivateKey {
	t.Helper()
	key, _ := bchec.PrivKeyFromBytes(bchec.S256(), bytes.Repeat([]byte{seed}, 32))
	return key
}

func TestParseDescriptorScripts(t *testing.T) {
	params := &chaincfg.MainNetParams
	key1 := testPrivKey(t, 1)
	pub1 := key1.PubKey().SerializeCompressed()
	pub1Hex := hex.EncodeToString(pub1)
	key2 := testPrivKey(t, 2)
	pub2 := key2.PubKey().SerializeCompressed()
	pub2Hex := hex.EncodeToString(pub2)

	pkhScript, err := payToPubKeyHashScript(pub1)
	if err != nil {
		t.Fatal(err)
	}
	p2pkScript, err := payToPubKeyScript(pub1)
	if err != nil {
		t.Fatal(err)
	}

	addr, err := bchutil.NewAddressPubKeyHash(bchutil.Hash160(pub1), params)
	if err != nil {
		t.Fatal(err)
	}
	addrScript, err := txscript.PayToAddrScript(addr)
	if err != nil {
		t.Fatal(err)
	}

	redeem, err := multiSigScript(2, [][]byte{pub1, pub2})
	if err != nil {
		t.Fatal(err)
	}
	shScript, err := payToScriptHashScript(redeem)
	if err != nil {
		t.Fatal(err)
	}

	rawScript := []byte{txscript.OP_2, txscript.OP_DROP, txscript.OP_TRUE}
	category := chainhash.Hash{0xaa, 0xbb, 0xcc, 0xdd}
	categoryHex := category.String()

	tests := []struct {
		name string
		desc string
		want [][]byte
	}{
		{"raw", "raw(" + hex.EncodeToString(rawScript) + ")", [][]byte{rawScript}},
		{"addr", "addr(" + addr.EncodeAddress() + ")", [][]byte{addrScript}},
		{"pkh literal", "pkh(" + pub1Hex + ")", [][]byte{pkhScript}},
		{"combo literal", "combo(" + pub1Hex + ")", [][]byte{p2pkScript, pkhScript}},
		{"sh multi", "sh(multi(2," + pub1Hex + "," + pub2Hex + "))", [][]byte{shScript}},
	}
	for _, test := range tests {
		desc, err := ParseDescriptor(test.desc, params)
		if err != nil {
			t.Errorf("%s: parse: %v", test.name, err)
			continue
		}
		got, err := desc.ScriptsAt(0)
		if err != nil {
			t.Errorf("%s: expand: %v", test.name, err)
			continue
		}
		if len(got) != len(test.want) {
			t.Errorf("%s: got %d scripts, want %d", test.name,
				len(got), len(test.want))
			continue
		}
		for i := range got {
			if !bytes.Equal(got[i], test.want[i]) {
				t.Errorf("%s: script %d = %x, want %x", test.name, i,
					got[i], test.want[i])
			}
		}
	}

	desc, err := ParseDescriptor("tok("+categoryHex+")", params)
	if err != nil {
		t.Fatal(err)
	}
	var wantCategory [32]byte
	copy(wantCategory[:], category[:])
	if desc.TokenCategory == nil || *desc.TokenCategory != wantCategory {
		t.Fatalf("tok descriptor parsed to %x, want %x",
			desc.TokenCategory, wantCategory)
	}
	if got := chainhash.Hash(*desc.TokenCategory).String(); got != categoryHex {
		t.Fatalf("token category displays as %s, want %s", got, categoryHex)
	}
	scripts, err := desc.ScriptsAt(0)
	if err != nil || len(scripts) != 0 {
		t.Fatalf("tok scripts = %x, err %v; want none", scripts, err)
	}
}

func TestParseDescriptorHDKeys(t *testing.T) {
	params := &chaincfg.MainNetParams
	seed := bytes.Repeat([]byte{0x42}, 32)
	rootPriv, err := hdkeychain.NewMaster(seed, params)
	if err != nil {
		t.Fatal(err)
	}
	rootPub, err := rootPriv.Neuter()
	if err != nil {
		t.Fatal(err)
	}
	xprv := rootPriv.String()
	xpub := rootPub.String()

	// Derive the expected keys through the library directly.
	childPriv, err := rootPriv.Child(0)
	if err != nil {
		t.Fatal(err)
	}
	childPriv, err = childPriv.Child(1)
	if err != nil {
		t.Fatal(err)
	}
	childPubBytes, err := childPriv.ECPubKey()
	if err != nil {
		t.Fatal(err)
	}
	wantPub := childPubBytes.SerializeCompressed()
	wantScript, err := payToPubKeyHashScript(wantPub)
	if err != nil {
		t.Fatal(err)
	}

	for _, descStr := range []string{
		"pkh(" + xprv + "/0/1)",
		"pkh(" + xpub + "/0/1)",
		"pkh([deadbeef/1h/2']" + xpub + "/0/1)",
	} {
		desc, err := ParseDescriptor(descStr, params)
		if err != nil {
			t.Fatalf("%s: parse: %v", descStr, err)
		}
		if desc.Ranged {
			t.Fatalf("%s: descriptor should not be ranged", descStr)
		}
		scripts, err := desc.ScriptsAt(0)
		if err != nil || len(scripts) != 1 ||
			!bytes.Equal(scripts[0], wantScript) {
			t.Fatalf("%s: got %x, err %v; want %x", descStr, scripts,
				err, wantScript)
		}
	}

	// The same derivation through a wildcard at index 1.
	for _, descStr := range []string{
		"pkh(" + xpub + "/0/*)",
		"pkh(" + xprv + "/0/*)",
	} {
		desc, err := ParseDescriptor(descStr, params)
		if err != nil {
			t.Fatalf("%s: parse: %v", descStr, err)
		}
		if !desc.Ranged {
			t.Fatalf("%s: descriptor should be ranged", descStr)
		}
		scripts, err := desc.ScriptsAt(1)
		if err != nil || len(scripts) != 1 ||
			!bytes.Equal(scripts[0], wantScript) {
			t.Fatalf("%s: got %x, err %v; want %x", descStr, scripts,
				err, wantScript)
		}
	}

	// A hardened wildcard derives with the private key.
	hardChild, err := rootPriv.Child(0 + hdkeychain.HardenedKeyStart)
	if err != nil {
		t.Fatal(err)
	}
	hardChild, err = hardChild.Child(7 + hdkeychain.HardenedKeyStart)
	if err != nil {
		t.Fatal(err)
	}
	hardPub, err := hardChild.ECPubKey()
	if err != nil {
		t.Fatal(err)
	}
	wantHardScript, err := payToPubKeyHashScript(hardPub.SerializeCompressed())
	if err != nil {
		t.Fatal(err)
	}
	desc, err := ParseDescriptor("pkh("+xprv+"/0'/*')", params)
	if err != nil {
		t.Fatal(err)
	}
	scripts, err := desc.ScriptsAt(7)
	if err != nil || len(scripts) != 1 || !bytes.Equal(scripts[0], wantHardScript) {
		t.Fatalf("hardened wildcard: got %x, err %v; want %x",
			scripts, err, wantHardScript)
	}

	// Hardened derivation from a public extended key fails at expansion.
	desc, err = ParseDescriptor("pkh("+xpub+"/0')", params)
	if err != nil {
		t.Fatalf("parse hardened public path: %v", err)
	}
	if _, err := desc.ScriptsAt(0); err == nil {
		t.Fatal("expected hardened derivation from xpub to fail")
	}
}

func TestParseDescriptorErrors(t *testing.T) {
	params := &chaincfg.MainNetParams
	key := testPrivKey(t, 9)
	pubHex := hex.EncodeToString(key.PubKey().SerializeCompressed())
	root, err := hdkeychain.NewMaster(bytes.Repeat([]byte{7}, 32), params)
	if err != nil {
		t.Fatal(err)
	}
	rootPub, err := root.Neuter()
	if err != nil {
		t.Fatal(err)
	}
	xpub := rootPub.String()

	bad := []string{
		"",
		"foo(x)",
		"raw()",
		"raw(zz)",
		"raw(00)extra",
		"addr(notanaddress)",
		"addr(" + pubHex + ")",
		"pkh(",
		"pkh()",
		"pkh(zz)",
		"pkh(" + pubHex + "/0)",
		"pkh([deadbeef" + xpub + ")",
		"pkh([]" + xpub + ")",
		"pkh([deadbe]" + xpub + ")",
		"pkh([deadbeef00]" + xpub + ")",
		"pkh([deadbeef/]" + xpub + ")",
		"pkh([deadbeef/x]" + xpub + ")",
		"pkh([deadbeef])",
		"pkh(" + xpub + "/)",
		"pkh(" + xpub + "/0H)",
		"pkh(" + xpub + "/0h')",
		"pkh(" + xpub + "/*H)",
		"sh(multi(0," + pubHex + "))",
		"sh(multi(2," + pubHex + "))",
		"sh(multi(1x," + pubHex + "))",
		"sh(pkh(" + pubHex + "))",
		"tok(" + pubHex + ")",
		"tok(" + xpub + ")",
		"pkh(" + xpub + "/0/*/1)",
		"pkh(" + xpub + "/*/0)",
		"pkh(" + xpub + "/*/*)",
		"pkh(" + xpub + "/2147483648)",
	}
	for _, desc := range bad {
		if _, err := ParseDescriptor(desc, params); err == nil {
			t.Errorf("descriptor %q parsed without error", desc)
		}
	}
}

func TestAccessGate(t *testing.T) {
	if err := CheckAccess(false, nil, "127.0.0.1:1234"); err != ErrDisabled {
		t.Fatalf("disabled access: got %v, want %v", err, ErrDisabled)
	}

	for _, allowed := range []string{"127.0.0.1:1234", "127.0.0.2:1", "[::1]:9"} {
		if err := CheckAccess(true, nil, allowed); err != nil {
			t.Errorf("default loopback denied %s: %v", allowed, err)
		}
	}
	for _, denied := range []string{"10.0.0.1:1234", "[2001:db8::1]:1", "", "bad"} {
		if err := CheckAccess(true, nil, denied); err != ErrNotAllowed {
			t.Errorf("default access allowed %q: %v", denied, err)
		}
	}

	allowedNets, err := ParseAllowNets([]string{"10.0.0.5", "2001:db8::7"})
	if err != nil {
		t.Fatal(err)
	}
	for _, allowed := range []string{"10.0.0.5:1", "[2001:db8::7]:2"} {
		if err := CheckAccess(true, allowedNets, allowed); err != nil {
			t.Errorf("allowlist denied %s: %v", allowed, err)
		}
	}
	for _, denied := range []string{"10.0.0.6:1", "127.0.0.1:1", "[2001:db8::8]:2"} {
		if err := CheckAccess(true, allowedNets, denied); err != ErrNotAllowed {
			t.Errorf("allowlist allowed %s", denied)
		}
	}

	for _, bad := range [][]string{{"10.0.0.0/24"}, {"*"}, {"127.0.0.*"}, {""}} {
		if _, err := ParseAllowNets(bad); err == nil {
			t.Errorf("allowlist parsed invalid %q", bad)
		}
	}

	if ip := RemoteIP("127.0.0.1:8334"); ip == nil || !ip.Equal(net.ParseIP("127.0.0.1")) {
		t.Errorf("RemoteIP parsed %v", ip)
	}
}

// TestMultiLimits checks both sides of the most keys multi() takes.
func TestMultiLimits(t *testing.T) {
	params := &chaincfg.MainNetParams
	pubKey := hex.EncodeToString(testPrivKey(t, 9).PubKey().SerializeCompressed())
	multi := func(threshold, keys int) string {
		return fmt.Sprintf("sh(multi(%d%s))", threshold,
			strings.Repeat(","+pubKey, keys))
	}
	for _, desc := range []string{multi(1, 20), multi(20, 20)} {
		if _, err := ParseDescriptor(desc, params); err != nil {
			t.Errorf("%.12s of 20 keys: %v", desc, err)
		}
	}
	for _, desc := range []string{multi(1, 21), multi(20, 19), multi(21, 21)} {
		if _, err := ParseDescriptor(desc, params); err == nil {
			t.Errorf("%.12s parsed without error", desc)
		}
	}
}

// TestNewFilter checks the scripts a filter gets at the bounds of a range and
// the errors of refused scan objects.
func TestNewFilter(t *testing.T) {
	params := &chaincfg.MainNetParams
	root, err := hdkeychain.NewMaster(bytes.Repeat([]byte{7}, 32), params)
	if err != nil {
		t.Fatal(err)
	}
	rootPub, err := root.Neuter()
	if err != nil {
		t.Fatal(err)
	}
	ranged := "pkh(" + rootPub.String() + "/0/*)"
	never := func() bool { return false }
	intPtr := func(v int) *int { return &v }

	for _, test := range []struct {
		object ScanObject
		want   int
	}{
		{ScanObject{Desc: "raw(51)"}, 1},
		{ScanObject{Desc: "raw(51)", Range: intPtr(9)}, 1},
		{ScanObject{Desc: "raw(51)", Range: intPtr(maxRange)}, 1},
		{ScanObject{Desc: ranged, Range: intPtr(0)}, 1},
		{ScanObject{Desc: ranged, Range: intPtr(1)}, 2},
		{ScanObject{Desc: ranged}, defaultRange + 1},
	} {
		filter, err := newFilter([]ScanObject{test.object}, params, never)
		if err != nil || len(filter.Scripts) != test.want {
			t.Errorf("%+v: %+v, %v; want %d scripts", test.object,
				filter, err, test.want)
		}
	}

	for _, test := range []struct {
		object ScanObject
		want   error
	}{
		{ScanObject{Desc: "raw(51)", Range: intPtr(-1)}, ErrRange},
		{ScanObject{Desc: "raw(51)", Range: intPtr(maxRange + 1)}, ErrRange},
		{ScanObject{Desc: "nope(x)"}, ErrDescriptor},
		{ScanObject{Desc: "pkh(" + rootPub.String() + "/0')"}, ErrDerive},
	} {
		_, err := newFilter([]ScanObject{{Desc: "raw(51)"}, test.object},
			params, never)
		var objectErr *ScanObjectError
		if !errors.As(err, &objectErr) || objectErr.Index != 1 ||
			!errors.Is(err, test.want) {
			t.Errorf("%+v: error %v, want %v", test.object, err, test.want)
		}
	}

	if _, err := newFilter([]ScanObject{{Desc: "raw(51)"}}, params,
		func() bool { return true }); err != errAborted {
		t.Errorf("aborted filter: error %v", err)
	}
}

func TestManagerState(t *testing.T) {
	var m Manager
	if running, progress := m.Status(); running || progress != 0 {
		t.Errorf("idle status = %v, %d", running, progress)
	}
	if m.Abort() {
		t.Error("abort on idle reported true")
	}
	if err := m.reserve(); err != nil {
		t.Fatalf("reserve on idle: %v", err)
	}
	m.progress.Store(37)
	if running, progress := m.Status(); !running || progress != 37 {
		t.Errorf("running status = %v, %d; want true, 37", running, progress)
	}
	if !m.Abort() || !m.abort.Load() {
		t.Error("abort on a running scan did not mark it")
	}
	if err := m.reserve(); err != ErrScanInProgress {
		t.Errorf("second reserve: %v, want %v", err, ErrScanInProgress)
	}
	m.release()
	if m.Abort() {
		t.Error("abort after release reported true")
	}

	// The next scan starts with neither the abort nor the progress of the
	// one before.
	if err := m.reserve(); err != nil {
		t.Fatalf("reserve after release: %v", err)
	}
	if running, progress := m.Status(); !running || progress != 0 ||
		m.abort.Load() {
		t.Errorf("new scan: running %v, progress %d, abort %v", running,
			progress, m.abort.Load())
	}
	m.release()

	m.Stop()
	if err := m.reserve(); err != ErrShuttingDown {
		t.Errorf("reserve after stop: %v, want %v", err, ErrShuttingDown)
	}
}

// TestManagerStartEnds checks that each of an abort, a caller that is gone and
// a node shutdown ends a scan early.
func TestManagerStartEnds(t *testing.T) {
	params := &chaincfg.MainNetParams
	root, err := hdkeychain.NewMaster(bytes.Repeat([]byte{7}, 32), params)
	if err != nil {
		t.Fatal(err)
	}
	// So many keys that the scan is still deriving them when it is ended.
	keys := maxRange
	objects := []ScanObject{{Desc: "pkh(" + root.String() + "/*)", Range: &keys}}

	for _, test := range []struct {
		name string
		end  func(m *Manager, gone chan struct{})
	}{
		{"abort", func(m *Manager, _ chan struct{}) { m.Abort() }},
		{"caller gone", func(_ *Manager, gone chan struct{}) { close(gone) }},
		{"stop", func(m *Manager, _ chan struct{}) { m.Stop() }},
	} {
		var m Manager
		gone := make(chan struct{})
		ended := make(chan error, 1)
		go func() {
			result, err := m.Start(nil, params, objects, gone)
			if err == nil && (result.Success || len(result.Unspents) != 0) {
				err = fmt.Errorf("result %+v", result)
			}
			ended <- err
		}()
		for running := false; !running; running, _ = m.Status() {
			time.Sleep(time.Millisecond)
		}
		test.end(&m, gone)
		select {
		case err := <-ended:
			if err != nil {
				t.Errorf("%s: %v", test.name, err)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("%s did not end the scan", test.name)
		}
		if running, _ := m.Status(); running {
			t.Errorf("%s: scan still running", test.name)
		}
	}
}
