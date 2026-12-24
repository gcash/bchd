// Copyright (c) 2026 The bchd developers
// Use of this source code is governed by an ISC
// license that can be found in the LICENSE file.

// Package utxoscan holds the descriptor parsing, caller allowlist and scan
// coordinator shared by the JSON-RPC scantxoutset and its bchrpc method.
package utxoscan

import (
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/gcash/bchd/bchec"
	"github.com/gcash/bchd/blockchain"
	"github.com/gcash/bchd/chaincfg"
	"github.com/gcash/bchd/chaincfg/chainhash"
	"github.com/gcash/bchd/txscript"
	"github.com/gcash/bchutil"
	"github.com/gcash/bchutil/hdkeychain"
)

// ErrDisabled is returned when scantxoutset is not enabled by the operator.
var ErrDisabled = errors.New("scantxoutset is disabled; enable it with --scantxoutset")

// ErrNotAllowed is returned when the caller is not one the operator allowed.
var ErrNotAllowed = errors.New("scantxoutset is not allowed for this client")

// ErrScanInProgress is returned when a start is asked while a scan runs.
var ErrScanInProgress = errors.New("scan already in progress, use action \"abort\" or \"status\"")

// ErrShuttingDown is returned when a start is asked while the node stops.
var ErrShuttingDown = errors.New("server shutting down")

// The reasons Filter.Add refuses a scan object.  They do not hold the
// descriptor, which names what the caller looks for.
var (
	ErrRange      = errors.New("range out of range")
	ErrDescriptor = errors.New("invalid descriptor")
	ErrDerive     = errors.New("cannot derive script without private keys")
)

// errAborted ends the derivation of scripts when the scan is to stop.
var errAborted = errors.New("scan aborted")

const (
	// defaultRange is the highest wildcard index derived for a ranged
	// descriptor given without a range, matching BCHN.
	defaultRange = 1000

	// maxRange is the highest range a scan object may give, matching BCHN.
	maxRange = 1000000

	// maxBareMultiKeys is the most keys of a multi() that is not in sh(),
	// matching BCHN.
	maxBareMultiKeys = 3
)

// descriptorKey is a public key in a scan descriptor: either a literal public
// key or an extended key with a derivation path and possibly a trailing
// wildcard child.
type descriptorKey struct {
	literal          []byte
	extKey           *hdkeychain.ExtendedKey // derived down path once used
	path             []uint32
	wildcard         bool
	wildcardHardened bool
}

// pubKeyAt returns the public key bytes at the given wildcard index.
func (k *descriptorKey) pubKeyAt(index uint32) ([]byte, error) {
	if k.literal != nil {
		return k.literal, nil
	}
	// The path is the same for every wildcard index, so derive it once.
	for len(k.path) > 0 {
		child, err := k.extKey.Child(k.path[0])
		if err != nil {
			return nil, err
		}
		k.extKey, k.path = child, k.path[1:]
	}
	key := k.extKey
	if k.wildcard {
		step := index
		if k.wildcardHardened {
			step += hdkeychain.HardenedKeyStart
		}
		child, err := key.Child(step)
		if err != nil {
			return nil, err
		}
		key = child
	}
	pubKey, err := key.ECPubKey()
	if err != nil {
		return nil, err
	}
	return pubKey.SerializeCompressed(), nil
}

// Descriptor is a parsed scantxoutset scan object.
type Descriptor struct {
	Kind          string // "raw", "addr", "pk", "pkh", "combo", "multi", "tok"
	Ranged        bool
	TokenCategory *[32]byte

	p2sh          bool // whether the script is the redeem script in sh()
	staticScripts [][]byte
	key           *descriptorKey
	threshold     int
	multiKeys     []*descriptorKey
}

// ScriptsAt returns the scripts the descriptor expands to at the given
// wildcard index.  It returns none for a tok descriptor.
func (d *Descriptor) ScriptsAt(index uint32) ([][]byte, error) {
	switch d.Kind {
	case "raw", "addr":
		return d.staticScripts, nil
	case "tok":
		return nil, nil
	case "combo":
		pubKey, err := d.key.pubKeyAt(index)
		if err != nil {
			return nil, err
		}
		pkhScript, err := payToPubKeyHashScript(pubKey)
		if err != nil {
			return nil, err
		}
		p2pkScript, err := payToPubKeyScript(pubKey)
		if err != nil {
			return nil, err
		}
		return [][]byte{p2pkScript, pkhScript}, nil
	}

	script, err := d.scriptAt(index)
	if err == nil && d.p2sh {
		script, err = payToScriptHashScript(script)
	}
	if err != nil {
		return nil, err
	}
	return [][]byte{script}, nil
}

// scriptAt returns the script of a pk, pkh or multi descriptor at the given
// wildcard index, which is the redeem script when the descriptor is in sh().
func (d *Descriptor) scriptAt(index uint32) ([]byte, error) {
	if d.Kind == "multi" {
		pubKeys := make([][]byte, 0, len(d.multiKeys))
		for _, key := range d.multiKeys {
			pubKey, err := key.pubKeyAt(index)
			if err != nil {
				return nil, err
			}
			pubKeys = append(pubKeys, pubKey)
		}
		return multiSigScript(d.threshold, pubKeys)
	}

	pubKey, err := d.key.pubKeyAt(index)
	if err != nil {
		return nil, err
	}
	if d.Kind == "pk" {
		return payToPubKeyScript(pubKey)
	}
	return payToPubKeyHashScript(pubKey)
}

func payToPubKeyHashScript(pubKey []byte) ([]byte, error) {
	return txscript.NewScriptBuilder().
		AddOp(txscript.OP_DUP).
		AddOp(txscript.OP_HASH160).
		AddData(bchutil.Hash160(pubKey)).
		AddOp(txscript.OP_EQUALVERIFY).
		AddOp(txscript.OP_CHECKSIG).
		Script()
}

func payToPubKeyScript(pubKey []byte) ([]byte, error) {
	return txscript.NewScriptBuilder().
		AddData(pubKey).
		AddOp(txscript.OP_CHECKSIG).
		Script()
}

func payToScriptHashScript(redeemScript []byte) ([]byte, error) {
	return txscript.NewScriptBuilder().
		AddOp(txscript.OP_HASH160).
		AddData(bchutil.Hash160(redeemScript)).
		AddOp(txscript.OP_EQUAL).
		Script()
}

func multiSigScript(threshold int, pubKeys [][]byte) ([]byte, error) {
	builder := txscript.NewScriptBuilder().AddInt64(int64(threshold))
	for _, pubKey := range pubKeys {
		builder.AddData(pubKey)
	}
	builder.AddInt64(int64(len(pubKeys))).AddOp(txscript.OP_CHECKMULTISIG)
	return builder.Script()
}

// parsePathElement parses one derivation path element, with ' or h marking a
// hardened one.
func parsePathElement(elem string) (uint32, error) {
	index := strings.TrimSuffix(strings.TrimSuffix(elem, "'"), "h")
	if len(elem)-len(index) > 1 || index == "" || index[0] == '+' {
		return 0, errors.New("invalid derivation path element")
	}
	value, err := strconv.ParseUint(index, 10, 32)
	if err != nil || value >= hdkeychain.HardenedKeyStart {
		return 0, errors.New("invalid derivation path element")
	}
	step := uint32(value)
	if index != elem {
		step += hdkeychain.HardenedKeyStart
	}
	return step, nil
}

// checkKeyOrigin checks a key origin, the fingerprint of the master key in
// eight hex digits and the derivation path from it.
func checkKeyOrigin(origin string) error {
	parts := strings.Split(origin, "/")
	if fingerprint, err := hex.DecodeString(parts[0]); err != nil ||
		len(fingerprint) != 4 {
		return errors.New("invalid key origin")
	}
	for _, elem := range parts[1:] {
		if _, err := parsePathElement(elem); err != nil {
			return errors.New("invalid key origin")
		}
	}
	return nil
}

// parseWIF returns the public key of a private key in wallet import format, or
// nil when wif is not one of the network.
func parseWIF(wif string, params *chaincfg.Params) []byte {
	key, err := bchutil.DecodeWIF(wif)
	if err != nil || !key.IsForNet(params) || key.PrivKey.D.Sign() == 0 ||
		key.PrivKey.D.Cmp(bchec.S256().N) >= 0 {

		return nil
	}
	return key.SerializePubKey()
}

// parseDescriptorKey parses a literal public key, a private key in wallet
// import format or an extended key of the network with an optional derivation
// path and trailing wildcard, each with an optional origin.
func parseDescriptorKey(raw string, params *chaincfg.Params) (*descriptorKey, error) {
	if raw == "" {
		return nil, fmt.Errorf("empty key")
	}

	// An origin declaration such as [abcdef88/1/2'] only records where the
	// extended key came from; it does not change the derived scripts.
	if raw[0] == '[' {
		end := strings.IndexByte(raw, ']')
		if end < 0 {
			return nil, fmt.Errorf("invalid key origin")
		}
		if err := checkKeyOrigin(raw[1:end]); err != nil {
			return nil, err
		}
		raw = raw[end+1:]
		if raw == "" {
			return nil, fmt.Errorf("missing key after origin")
		}
	}

	parts := strings.Split(raw, "/")
	base := parts[0]

	// A literal public key is 33 or 65 bytes of hex.
	if decoded, err := hex.DecodeString(base); err == nil &&
		(len(decoded) == 33 || len(decoded) == 65) {
		if _, err := bchec.ParsePubKey(decoded, bchec.S256()); err == nil {
			if len(parts) != 1 {
				return nil, fmt.Errorf("derivation path on literal key")
			}
			return &descriptorKey{literal: decoded}, nil
		}
	}
	if len(parts) == 1 {
		if pubKey := parseWIF(base, params); pubKey != nil {
			return &descriptorKey{literal: pubKey}, nil
		}
	}

	extKey, err := hdkeychain.NewKeyFromString(base)
	if err != nil {
		return nil, err
	}
	// NewKeyFromString takes any version bytes.  The key encodes to the same
	// string with those of the network only when it has them, the public ones
	// for a public key and the private ones for a private key.
	extKey.SetNet(params)
	if extKey.String() != base {
		return nil, fmt.Errorf("extended key is not for this network")
	}
	key := &descriptorKey{extKey: extKey}
	for i, elem := range parts[1:] {
		if elem == "*" || elem == "*'" || elem == "*h" {
			if i != len(parts)-2 {
				return nil, fmt.Errorf("wildcard must be the last path element")
			}
			key.wildcard = true
			key.wildcardHardened = len(elem) > 1
			break
		}
		step, err := parsePathElement(elem)
		if err != nil {
			return nil, err
		}
		key.path = append(key.path, step)
	}
	return key, nil
}

// decodeAddress decodes an addr() descriptor's address and returns the script
// that pays to it.
func decodeAddress(encodedAddr string, params *chaincfg.Params) ([]byte, error) {
	addr, err := bchutil.DecodeAddress(encodedAddr, params)
	if err != nil || !addr.IsForNet(params) {
		return nil, fmt.Errorf("invalid address")
	}
	// As in BCHN, addr() does not include pay-to-pubkey.
	switch addr.(type) {
	case *bchutil.AddressPubKeyHash:
	case *bchutil.AddressScriptHash:
	case *bchutil.AddressScriptHash32:
	case *bchutil.LegacyAddressPubKeyHash:
	case *bchutil.LegacyAddressScriptHash:
	default:
		return nil, fmt.Errorf("unsupported address type")
	}
	return txscript.PayToAddrScript(addr)
}

// splitCall splits name(body).
func splitCall(desc string) (name, body string, err error) {
	open := strings.IndexByte(desc, '(')
	if open <= 0 || !strings.HasSuffix(desc, ")") {
		return "", "", fmt.Errorf("invalid descriptor")
	}
	return desc[:open], desc[open+1 : len(desc)-1], nil
}

// parseScript parses a descriptor that may stand alone or in sh(): pk(<pubkey>),
// pkh(<pubkey>) or multi(<n>,<pubkey>,...) with at most maxKeys keys.
func parseScript(name, body string, maxKeys int,
	params *chaincfg.Params) (*Descriptor, error) {

	switch name {
	case "pk", "pkh":
		key, err := parseDescriptorKey(body, params)
		if err != nil {
			return nil, err
		}
		return &Descriptor{Kind: name, Ranged: key.wildcard, key: key}, nil

	case "multi":
		parts := strings.Split(body, ",")
		threshold, err := strconv.Atoi(parts[0])
		if err != nil || threshold < 1 ||
			parts[0] != strconv.Itoa(threshold) {
			return nil, fmt.Errorf("invalid multi() threshold")
		}
		if threshold > len(parts)-1 || len(parts)-1 > maxKeys {
			return nil, fmt.Errorf("invalid number of multi() keys")
		}
		desc := &Descriptor{Kind: "multi", threshold: threshold}
		for _, part := range parts[1:] {
			key, err := parseDescriptorKey(part, params)
			if err != nil {
				return nil, err
			}
			desc.multiKeys = append(desc.multiKeys, key)
			desc.Ranged = desc.Ranged || key.wildcard
		}
		return desc, nil
	}
	return nil, fmt.Errorf("unknown descriptor")
}

// ParseDescriptor parses one scan object, one of raw(<hex>), addr(<address>),
// combo(<pubkey>), pk(<pubkey>), pkh(<pubkey>), multi(<n>,<pubkey>,...), sh()
// of one of the last three, or tok(<category>).
func ParseDescriptor(desc string, params *chaincfg.Params) (*Descriptor, error) {
	name, body, err := splitCall(desc)
	if err != nil {
		return nil, err
	}

	switch name {
	case "raw":
		if strings.ContainsAny(body, "()") {
			return nil, fmt.Errorf("invalid raw descriptor")
		}
		script, err := hex.DecodeString(body)
		if err != nil || len(script) == 0 {
			return nil, fmt.Errorf("invalid raw script")
		}
		return &Descriptor{
			Kind:          "raw",
			staticScripts: [][]byte{script},
		}, nil

	case "addr":
		if strings.ContainsAny(body, "()") {
			return nil, fmt.Errorf("invalid addr descriptor")
		}
		script, err := decodeAddress(body, params)
		if err != nil {
			return nil, err
		}
		return &Descriptor{
			Kind:          "addr",
			staticScripts: [][]byte{script},
		}, nil

	case "combo":
		key, err := parseDescriptorKey(body, params)
		if err != nil {
			return nil, err
		}
		return &Descriptor{Kind: name, Ranged: key.wildcard, key: key}, nil

	case "sh":
		name, body, err := splitCall(body)
		if err != nil {
			return nil, err
		}
		// BCHN stops at 520 bytes of script, but since the 2025 upgrade a
		// larger one can be spent too, up to the most keys consensus takes.
		script, err := parseScript(name, body,
			txscript.MaxPubKeysPerMultiSig, params)
		if err != nil {
			return nil, err
		}
		script.p2sh = true
		return script, nil

	case "tok":
		if len(body) != 64 {
			return nil, fmt.Errorf("invalid token category")
		}
		hash, err := chainhash.NewHashFromStr(body)
		if err != nil {
			return nil, fmt.Errorf("invalid token category")
		}
		var category [32]byte
		copy(category[:], hash[:])
		return &Descriptor{
			Kind:          "tok",
			TokenCategory: &category,
		}, nil
	}
	return parseScript(name, body, maxBareMultiKeys, params)
}

// DefaultAllowNets returns the networks scantxoutset answers when the operator
// enables the call without naming any allowed network: loopback.
func DefaultAllowNets() []*net.IPNet {
	_, v4, _ := net.ParseCIDR("127.0.0.0/8")
	_, v6, _ := net.ParseCIDR("::1/128")
	return []*net.IPNet{v4, v6}
}

// ParseAllowNets parses the scantxoutsetallowip option values into networks.
// Each value is one IP address, with no wildcard or range, as the caller names
// each allowed client.  With none given, loopback is allowed.
func ParseAllowNets(allowed []string) ([]*net.IPNet, error) {
	if len(allowed) == 0 {
		return DefaultAllowNets(), nil
	}
	nets := make([]*net.IPNet, 0, len(allowed))
	for _, addr := range allowed {
		ip := net.ParseIP(addr)
		if ip == nil {
			return nil, fmt.Errorf("invalid address %q", addr)
		}
		bits := 128
		if ip.To4() != nil {
			ip = ip.To4()
			bits = 32
		}
		nets = append(nets, &net.IPNet{
			IP:   ip,
			Mask: net.CIDRMask(bits, bits),
		})
	}
	return nets, nil
}

// RemoteIP parses the IP from an RPC caller's remote address.
func RemoteIP(remoteAddr string) net.IP {
	host := remoteAddr
	if h, _, err := net.SplitHostPort(remoteAddr); err == nil {
		host = h
	}
	if zone := strings.IndexByte(host, '%'); zone >= 0 {
		host = host[:zone]
	}
	return net.ParseIP(host)
}

// CheckAccess enforces that scantxoutset is enabled and that the caller is one
// the operator allowed.
func CheckAccess(enabled bool, allowed []*net.IPNet, remoteAddr string) error {
	if !enabled {
		return ErrDisabled
	}
	ip := RemoteIP(remoteAddr)
	if ip == nil {
		return ErrNotAllowed
	}
	if v4 := ip.To4(); v4 != nil {
		ip = v4
	}
	if len(allowed) == 0 {
		allowed = DefaultAllowNets()
	}
	for _, network := range allowed {
		if network.Contains(ip) {
			return nil
		}
	}
	return ErrNotAllowed
}

// ScanObject is one scan object of a start request: an output descriptor and,
// for a ranged one, the highest wildcard index to derive, 1000 when nil.
type ScanObject struct {
	Desc  string
	Range *int
}

// Filter collects what the scan objects of a start request look for.
type Filter struct {
	utxos   blockchain.UtxoScanFilter
	params  *chaincfg.Params
	aborted func() bool
}

// Add adds the scripts or the token category a scan object names.  It fails
// with ErrRange, ErrDescriptor or ErrDerive when the scan object is refused, and
// with an error that the caller must return to Manager.Start when the scan is to
// stop.  Each script is kept once, however many scan objects derive it.
func (f *Filter) Add(object ScanObject) error {
	maxIndex := defaultRange
	if object.Range != nil {
		maxIndex = *object.Range
		if maxIndex < 0 || maxIndex > maxRange {
			return ErrRange
		}
	}
	desc, err := ParseDescriptor(object.Desc, f.params)
	if err != nil {
		return ErrDescriptor
	}
	if desc.TokenCategory != nil {
		f.utxos.AddTokenCategory(*desc.TokenCategory)
		return nil
	}
	if !desc.Ranged {
		maxIndex = 0
	}
	for index := 0; index <= maxIndex; index++ {
		if f.aborted() {
			return errAborted
		}
		scripts, err := desc.ScriptsAt(uint32(index))
		if err != nil {
			return ErrDerive
		}
		for _, script := range scripts {
			f.utxos.AddScript(script)
		}
	}
	return nil
}

// Manager runs one UTXO scan at a time and holds its progress and abort flag,
// shared by every RPC frontend of a node.
type Manager struct {
	mtx      sync.Mutex
	active   bool
	stopped  bool
	progress atomic.Int32
	abort    atomic.Bool
}

// reserve marks a scan as in progress, or fails with ErrScanInProgress when one
// is and with ErrShuttingDown after Stop.  A successful caller must call release
// when it finishes, also on error.
func (m *Manager) reserve() error {
	m.mtx.Lock()
	defer m.mtx.Unlock()
	if m.stopped {
		return ErrShuttingDown
	}
	if m.active {
		return ErrScanInProgress
	}
	m.active = true
	m.abort.Store(false)
	m.progress.Store(0)
	return nil
}

// release marks that no scan is in progress.
func (m *Manager) release() {
	m.mtx.Lock()
	m.active = false
	m.mtx.Unlock()
}

// Abort marks a running scan to abort and reports whether one was running.
func (m *Manager) Abort() bool {
	m.mtx.Lock()
	defer m.mtx.Unlock()
	if m.active {
		m.abort.Store(true)
	}
	return m.active
}

// Stop aborts a running scan and refuses new ones.  A scan holds a database
// transaction open, which the database waits for when it closes, so the node
// must call it when it shuts down.
func (m *Manager) Stop() {
	m.mtx.Lock()
	m.stopped = true
	m.abort.Store(true)
	m.mtx.Unlock()
}

// Status returns whether a scan is running and, if so, its progress in
// percent.
func (m *Manager) Status() (bool, int32) {
	m.mtx.Lock()
	defer m.mtx.Unlock()
	if !m.active {
		return false, 0
	}
	return true, m.progress.Load()
}

// Start scans the UTXO set for the scan objects that addObjects adds to the
// filter and returns what it found.  addObjects runs once the scan is reserved,
// so a caller reads its scan objects there: while another scan runs they are not
// looked at.  The scan stops early, with Success false, on Abort, on Stop and
// when done is closed, which tells that the caller is gone.  A nil done never
// closes.
//
// It fails with ErrScanInProgress, ErrShuttingDown, the error of addObjects or
// an error of the scan itself.
func (m *Manager) Start(chain *blockchain.BlockChain, params *chaincfg.Params,
	addObjects func(*Filter) error, done <-chan struct{}) (*blockchain.UtxoScanResult, error) {

	if err := m.reserve(); err != nil {
		return nil, err
	}
	defer m.release()

	aborted := func() bool {
		select {
		case <-done:
			return true
		default:
			return m.abort.Load()
		}
	}
	filter := &Filter{params: params, aborted: aborted}
	// A scan aborted while its scripts are derived stops in ScanUtxos, which
	// gives the tip.
	if err := addObjects(filter); err != nil && !errors.Is(err, errAborted) {
		return nil, err
	}
	return chain.ScanUtxos(&filter.utxos, aborted, m.progress.Store)
}
