// Copyright (c) 2026 The bchd developers
// Use of this source code is governed by an ISC
// license that can be found in the LICENSE file.

package shv

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/bits"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/gcash/bchd/chaincfg/chainhash"
	"github.com/gcash/bchd/wire"
)

type p2pVectorRequest struct {
	Type             uint8  `json:"type"`
	CommitmentHeight uint64 `json:"commitment_height"`
	BlockHeight      uint64 `json:"block_height"`
	BlockHash        string `json:"block_hash"`
}

func (r p2pVectorRequest) toWire(t *testing.T) wire.SHVRequest {
	t.Helper()
	if r.Type&wire.SHVByHash != 0 {
		h := mustHash(t, r.BlockHash)
		req := wire.NewSHVRequestByHash(r.Type&wire.SHVProofToRoot != 0,
			r.CommitmentHeight, &h)
		req.Type = r.Type
		return req
	}
	req := wire.NewSHVRequestByHeight(r.Type&wire.SHVProofToRoot != 0,
		r.CommitmentHeight, r.BlockHeight)
	req.Type = r.Type
	return req
}

type p2pVectorResponse struct {
	Type             uint8    `json:"type"`
	Status           uint8    `json:"status"`
	CommitmentHeight uint64   `json:"commitment_height"`
	BlockHeight      uint64   `json:"block_height"`
	CommitmentHash   string   `json:"commitment_hash"`
	Header           string   `json:"header"`
	Proof            []string `json:"proof"`
	Target           string   `json:"target"`
}

type p2pVectorSection struct {
	Vectors map[string]struct {
		GetSHV struct {
			Requests []p2pVectorRequest `json:"requests"`
			Repeat   *struct {
				Request p2pVectorRequest `json:"request"`
				Count   int              `json:"count"`
			} `json:"repeat"`
		} `json:"getshv"`
		GetSHVHex string `json:"getshv_hex"`
		SHVHex    string `json:"shv_hex"`
		SHV       struct {
			Responses []p2pVectorResponse `json:"responses"`
		} `json:"shv"`
	} `json:"vectors"`
}

type rpcResultVectorSection struct {
	Results map[string]struct {
		Args   []json.RawMessage `json:"args"`
		Result struct {
			Branch         []string `json:"branch"`
			Header         string   `json:"header"`
			BlockHeight    uint64   `json:"blockheight"`
			Root           string   `json:"root"`
			Peak           string   `json:"peak"`
			CommitmentHash string   `json:"commitmenthash"`
		} `json:"result"`
	} `json:"results"`
}

// testVectors holds the canonical CHIP-2026-02 v1.1.0 test vectors from the
// CHIP repository's test_vectors/mmr_test_vectors.json.  Hashes are in display
// order, as RPCs and Electrum show them, while wire hex fields use internal
// order.
type testVectors struct {
	Version       *int `json:"version"`
	FormatVersion *int `json:"format_version"`
	Blocks        map[string]struct {
		MerkleRoot string   `json:"merkleroot"`
		Tx         []string `json:"tx"`
	} `json:"blocks"`
	HeaderSegments map[string]struct {
		StartHeight  int      `json:"start_height"`
		HeaderHashes []string `json:"header_hashes"`
	} `json:"header_segments"`
	ElectrumProofs map[string]struct {
		Height   uint64   `json:"height"`
		CPHeight uint64   `json:"cp_height"`
		Branch   []string `json:"branch"`
		Header   string   `json:"header"`
		Root     string   `json:"root"`
	} `json:"electrum_proofs"`
	CVE20122459 struct {
		RealLeafCount   uint64 `json:"real_leaf_count"`
		ForgedLeafCount uint64 `json:"forged_leaf_count"`
		Root            string `json:"root"`
		Mappings        []struct {
			ForgedIndex uint64 `json:"forged_index"`
			RealIndex   uint64 `json:"real_index"`
			ProofKey    string `json:"proof_key"`
		} `json:"forged_proof_mappings"`
		RightEdgeCases struct {
			TruncatedLeafCount struct {
				ProofKey         string `json:"proof_key"`
				ClaimedLeafCount uint64 `json:"claimed_leaf_count"`
			} `json:"truncated_leaf_count"`
			CorruptedBootstrapOdd struct {
				ProofKey            string `json:"proof_key"`
				CorruptSiblingIndex int    `json:"corrupt_sibling_index"`
				ReplacementHash     string `json:"replacement_hash"`
			} `json:"corrupted_bootstrap_odd"`
			CorruptedBootstrapEven struct {
				ProofKey            string `json:"proof_key"`
				CorruptSiblingIndex int    `json:"corrupt_sibling_index"`
				ReplacementHash     string `json:"replacement_hash"`
			} `json:"corrupted_bootstrap_even"`
			PositiveControls []string `json:"positive_controls"`
		} `json:"right_edge_cases"`
	} `json:"cve_2012_2459"`
	P2PMessages      p2pVectorSection       `json:"p2p_messages"`
	P2PMessagesCP999 p2pVectorSection       `json:"p2p_messages_cp999"`
	RPCResults       rpcResultVectorSection `json:"rpc_results"`
	RPCResultsCP999  rpcResultVectorSection `json:"rpc_results_cp999"`
}

// parseTestVectors decodes and checks the version header of a CHIP-2026-02
// test vector file.
func parseTestVectors(data []byte) (*testVectors, error) {
	var vectors testVectors
	if err := json.Unmarshal(data, &vectors); err != nil {
		return nil, err
	}
	if vectors.Version == nil {
		return nil, errors.New("test vector file has no version")
	}
	if *vectors.Version != 1 {
		return nil, fmt.Errorf("unsupported test vector version %d",
			*vectors.Version)
	}
	if vectors.FormatVersion != nil && *vectors.FormatVersion != 1 {
		return nil, fmt.Errorf("unsupported test vector format_version %d",
			*vectors.FormatVersion)
	}
	return &vectors, nil
}

// loadTestVectors reads the CHIP-2026-02 test vectors.
func loadTestVectors(t *testing.T) *testVectors {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata",
		"mmr_test_vectors.json"))
	if err != nil {
		t.Fatal(err)
	}
	vectors, err := parseTestVectors(data)
	if err != nil {
		t.Fatal(err)
	}
	return vectors
}

// TestLoadTestVectorsVersionRequired ensures vector files without a version
// or with an unsupported version are rejected.
func TestLoadTestVectorsVersionRequired(t *testing.T) {
	if _, err := parseTestVectors([]byte(`{}`)); err == nil {
		t.Error("vector file without version accepted")
	}
	if _, err := parseTestVectors([]byte(`{"version":2}`)); err == nil {
		t.Error("vector file with unsupported version 2 accepted")
	}
	if _, err := parseTestVectors([]byte(`{"version":1,"format_version":2}`)); err == nil {
		t.Error("vector file with unsupported format_version 2 accepted")
	}
	if _, err := parseTestVectors([]byte(`{"version":1}`)); err != nil {
		t.Errorf("valid version 1 rejected: %v", err)
	}
}

// mustHash returns the hash shown by the display-order hex string.
func mustHash(t *testing.T, s string) chainhash.Hash {
	t.Helper()
	hash, err := chainhash.NewHashFromStr(s)
	if err != nil {
		t.Fatalf("%q: %v", s, err)
	}
	return *hash
}

// mustHashes returns the hashes shown by the display-order hex strings.
func mustHashes(t *testing.T, strs []string) []chainhash.Hash {
	t.Helper()
	hashes := make([]chainhash.Hash, len(strs))
	for i, s := range strs {
		hashes[i] = mustHash(t, s)
	}
	return hashes
}

// sliceLeaves returns a LeafFunc that reads the passed leaves.
func sliceLeaves(leaves []chainhash.Hash) LeafFunc {
	return func(index uint64) (chainhash.Hash, error) {
		if index >= uint64(len(leaves)) {
			return chainhash.Hash{}, ErrLeafIndex
		}
		return leaves[index], nil
	}
}

// buildMMR returns the MMR of the passed leaves.
func buildMMR(leaves []chainhash.Hash) *MMR {
	var m MMR
	m.Grow(uint64(len(leaves)))
	for i := range leaves {
		var prev chainhash.Hash
		if i > 0 {
			prev = leaves[i-1]
		}
		m.Append(&leaves[i], &prev)
	}
	return &m
}

// buildAccumulator returns the accumulator of the passed leaves.
func buildAccumulator(t *testing.T, leaves []chainhash.Hash) *Accumulator {
	t.Helper()
	var a Accumulator
	for i := range leaves {
		if err := a.Extend(&leaves[i]); err != nil {
			t.Fatal(err)
		}
	}
	return &a
}

// TestVectorMerkleRoots ensures the roots of an MMR and of an accumulator over
// the transaction hashes of the vectors' blocks, of 8, 10 and 11
// transactions, are the blocks' Merkle roots: one, two and three peaks.
func TestVectorMerkleRoots(t *testing.T) {
	vectors := loadTestVectors(t)
	if len(vectors.Blocks) != 3 {
		t.Fatalf("got %d blocks, want 3", len(vectors.Blocks))
	}
	for height, block := range vectors.Blocks {
		leaves := mustHashes(t, block.Tx)
		want := mustHash(t, block.MerkleRoot)

		acc := buildAccumulator(t, leaves)
		if got := acc.Root(); got != want {
			t.Errorf("block %s: accumulator root %v, want %v", height,
				got, want)
		}
		if got, want := len(acc.Peaks()),
			popcount(uint64(len(leaves))); got != want {

			t.Errorf("block %s: %d peaks, want %d", height, got, want)
		}

		m := buildMMR(leaves)
		got, err := m.Root(uint64(len(leaves)), sliceLeaves(leaves))
		if err != nil {
			t.Fatalf("block %s: %v", height, err)
		}
		if got != want {
			t.Errorf("block %s: MMR root %v, want %v", height, got, want)
		}
	}
}

// popcount returns the number of bits set in n.
func popcount(n uint64) int {
	count := 0
	for ; n != 0; n &= n - 1 {
		count++
	}
	return count
}

// mustHex returns the decoded bytes of a hex string.
func mustHex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatalf("%q: %v", s, err)
	}
	return b
}

// mustHeader deserializes an 80-byte raw block header from hex.
func mustHeader(t *testing.T, s string) wire.BlockHeader {
	t.Helper()
	var header wire.BlockHeader
	if err := header.Deserialize(bytes.NewReader(mustHex(t, s))); err != nil {
		t.Fatalf("%q: %v", s, err)
	}
	return header
}

// bootstrap999 initializes an accumulator of 1000 leaves from proof_999_999.
func bootstrap999(t *testing.T, vectors *testVectors) *Accumulator {
	t.Helper()
	vec, ok := vectors.ElectrumProofs["proof_999_999"]
	if !ok {
		t.Fatal("missing proof_999_999 vector")
	}
	header := mustHeader(t, vec.Header)
	leaf := header.BlockHash()
	acc, err := Bootstrap(vec.CPHeight+1, &leaf, mustHashes(t, vec.Branch))
	if err != nil {
		t.Fatalf("bootstrap proof_999_999: %v", err)
	}
	wantRoot := mustHash(t, vec.Root)
	if acc.Root() != wantRoot {
		t.Fatalf("proof_999_999 root %v, want %v", acc.Root(), wantRoot)
	}
	return acc
}

// TestVectorElectrumProofs ensures an MMR over the first 16 block hashes gives
// the branches and roots of the vectors' Electrum proofs, that each header
// hashes to its block hash, that the accumulator at the commitment verifies
// each proof, and that the cp_height 999 vectors bootstrap and verify.
func TestVectorElectrumProofs(t *testing.T) {
	vectors := loadTestVectors(t)
	hashes := mustHashes(t,
		vectors.HeaderSegments["first_16"].HeaderHashes)
	if len(hashes) != 16 {
		t.Fatalf("got %d header hashes, want 16", len(hashes))
	}
	m := buildMMR(hashes)
	leafAt := sliceLeaves(hashes)
	acc999 := bootstrap999(t, vectors)

	if len(vectors.ElectrumProofs) != 14 {
		t.Fatalf("got %d Electrum proofs, want 14",
			len(vectors.ElectrumProofs))
	}
	for name, vector := range vectors.ElectrumProofs {
		header := mustHeader(t, vector.Header)
		leaf := header.BlockHash()
		leafCount := vector.CPHeight + 1
		wantBranch := mustHashes(t, vector.Branch)
		wantRoot := mustHash(t, vector.Root)

		if vector.CPHeight >= uint64(len(hashes)) {
			if !acc999.VerifyProofToRoot(vector.Height, &leaf, wantBranch) {
				t.Errorf("%s: proof to the root not verified", name)
			}
			if !VerifyProofToRoot(&wantRoot, leafCount, vector.Height,
				&leaf, wantBranch) {

				t.Errorf("%s: proof not verified against the root", name)
			}
			mountainHeight := bits.Len64(vector.Height^leafCount) - 1
			if !acc999.VerifyProofToPeak(vector.Height, &leaf,
				wantBranch[:mountainHeight]) {

				t.Errorf("%s: proof to the peak not verified", name)
			}
			continue
		}

		if leaf != hashes[vector.Height] {
			t.Errorf("%s: header hashes to %v, want %v", name, leaf,
				hashes[vector.Height])
		}

		branch, root, err := m.ProofToRoot(vector.Height, leafCount, leafAt)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !slices.Equal(branch, wantBranch) || root != wantRoot {
			t.Errorf("%s: got branch %v root %v, want %v %v", name,
				branch, root, wantBranch, wantRoot)
		}

		acc := buildAccumulator(t, hashes[:leafCount])
		if acc.Root() != wantRoot {
			t.Errorf("%s: accumulator root %v, want %v", name,
				acc.Root(), wantRoot)
		}
		if !acc.VerifyProofToRoot(vector.Height, &leaf, wantBranch) {
			t.Errorf("%s: proof to the root not verified", name)
		}
		if !VerifyProofToRoot(&wantRoot, leafCount, vector.Height, &leaf,
			wantBranch) {

			t.Errorf("%s: proof not verified against the root", name)
		}

		// The proof to the leaf's peak is the start of the proof to
		// the root.
		toPeak, peak, err := m.ProofToPeak(vector.Height, leafCount, leafAt)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !slices.Equal(toPeak, wantBranch[:len(toPeak)]) {
			t.Errorf("%s: proof to the peak %v is not the start of %v",
				name, toPeak, wantBranch)
		}
		if !slices.Contains(acc.Peaks(), peak) {
			t.Errorf("%s: peak %v is not one of %v", name, peak,
				acc.Peaks())
		}
		if !acc.VerifyProofToPeak(vector.Height, &leaf, toPeak) {
			t.Errorf("%s: proof to the peak not verified", name)
		}
	}
}

// TestVectorDuplicateSubtree ensures the CVE-2012-2459 vectors' forged MMR of
// 16 leaves, whose last five repeat earlier leaves, has the root of the real
// MMR of 11 leaves, so that its proofs would pass without the duplicate
// subtree check, and that verifying proofs to the root and bootstrapping
// refuse them.
func TestVectorDuplicateSubtree(t *testing.T) {
	vectors := loadTestVectors(t)
	cve := vectors.CVE20122459
	hashes := mustHashes(t,
		vectors.HeaderSegments["first_16"].HeaderHashes)
	forged := mustHashes(t,
		vectors.HeaderSegments["first_16_forged"].HeaderHashes)
	root := mustHash(t, cve.Root)
	if cve.RealLeafCount != 11 || cve.ForgedLeafCount != 16 {
		t.Fatalf("leaf counts %d and %d, want 11 and 16",
			cve.RealLeafCount, cve.ForgedLeafCount)
	}

	real11 := buildAccumulator(t, hashes[:11])
	forged16 := buildAccumulator(t, forged)
	forged15 := buildAccumulator(t, forged[:15])
	if real11.Root() != root || forged16.Root() != root ||
		forged15.Root() != root {

		t.Fatalf("roots %v, %v and %v, want all %v", real11.Root(),
			forged16.Root(), forged15.Root(), root)
	}

	// The roots match, but the peaks don't: proofs to a peak are not
	// open to the attack.
	if slices.Equal(real11.Peaks(), forged15.Peaks()) {
		t.Error("the forged MMR of 15 leaves has the real one's peaks")
	}

	for _, mapping := range cve.Mappings {
		if forged[mapping.ForgedIndex] != forged[mapping.RealIndex] {
			t.Fatalf("forged leaf %d is not leaf %d",
				mapping.ForgedIndex, mapping.RealIndex)
		}
		proofVector := vectors.ElectrumProofs[mapping.ProofKey]
		proof := mustHashes(t, proofVector.Branch)
		leaf := forged[mapping.ForgedIndex]

		// Without the check, the real proof climbs from the phantom
		// leaf to the root.
		if climb(mapping.ForgedIndex, leaf, proof) != root {
			t.Errorf("forged leaf %d: proof %s does not reach the root",
				mapping.ForgedIndex, mapping.ProofKey)
		}
		if VerifyProofToRoot(&root, cve.ForgedLeafCount,
			mapping.ForgedIndex, &leaf, proof) {

			t.Errorf("forged leaf %d: proof %s verified",
				mapping.ForgedIndex, mapping.ProofKey)
		}
		if forged16.VerifyProofToRoot(mapping.ForgedIndex, &leaf, proof) {
			t.Errorf("forged leaf %d: proof %s verified by the forged "+
				"accumulator", mapping.ForgedIndex, mapping.ProofKey)
		}

		// The same proof is good for the real leaf.
		realCount := proofVector.CPHeight + 1
		if !VerifyProofToRoot(&root, realCount, mapping.RealIndex,
			&hashes[mapping.RealIndex], proof) {

			t.Errorf("real leaf %d: proof %s not verified",
				mapping.RealIndex, mapping.ProofKey)
		}
	}

	// Bootstrapping from the proof of the real last leaf gives the real
	// accumulator, but from the same proof as the proof of the last leaf of
	// the forged MMR of 16 leaves fails.
	proof10 := mustHashes(t, vectors.ElectrumProofs["proof_10_10"].Branch)
	acc, err := Bootstrap(11, &hashes[10], proof10)
	if err != nil || !acc.Equal(real11) {
		t.Errorf("bootstrap of 11 leaves: %v, %v", acc, err)
	}
	if _, err := Bootstrap(16, &forged[15], proof10); err != ErrDuplicateSubtree {
		t.Errorf("forged bootstrap of 16 leaves: got %v, want %v", err,
			ErrDuplicateSubtree)
	}
	proof15 := mustHashes(t, vectors.ElectrumProofs["proof_15_15"].Branch)
	acc, err = Bootstrap(16, &hashes[15], proof15)
	if err != nil || !acc.Equal(buildAccumulator(t, hashes)) {
		t.Errorf("bootstrap of 16 leaves: %v, %v", acc, err)
	}

	// Right-edge padding check from the canonical vector cases: truncated
	// leaf count and corrupted bagging duplicates on odd and even trees.
	re := cve.RightEdgeCases
	for _, key := range re.PositiveControls {
		pv := vectors.ElectrumProofs[key]
		header := mustHeader(t, pv.Header)
		leaf := header.BlockHash()
		branch := mustHashes(t, pv.Branch)
		wantRoot := mustHash(t, pv.Root)
		if !VerifyProofToRoot(&wantRoot, pv.CPHeight+1, pv.Height, &leaf,
			branch) {

			t.Errorf("positive control %s failed VerifyProofToRoot", key)
		}
	}

	truncVec := vectors.ElectrumProofs[re.TruncatedLeafCount.ProofKey]
	truncHeader := mustHeader(t, truncVec.Header)
	truncLeaf := truncHeader.BlockHash()
	truncBranch := mustHashes(t, truncVec.Branch)
	climbed := climb(truncVec.Height, truncLeaf, truncBranch)
	if VerifyProofToRoot(&climbed, re.TruncatedLeafCount.ClaimedLeafCount,
		truncVec.Height, &truncLeaf, truncBranch) {

		t.Errorf("%s verified at truncated leafCount = %d",
			re.TruncatedLeafCount.ProofKey,
			re.TruncatedLeafCount.ClaimedLeafCount)
	}
	if real11.VerifyProofToRoot(truncVec.Height, &truncLeaf, truncBranch) {
		t.Error("11-leaf accumulator verified 12-leaf proof for leaf 10")
	}

	for _, boot := range []struct {
		name  string
		key   string
		index int
		hash  string
	}{
		{"corrupted_bootstrap_odd", re.CorruptedBootstrapOdd.ProofKey,
			re.CorruptedBootstrapOdd.CorruptSiblingIndex,
			re.CorruptedBootstrapOdd.ReplacementHash},
		{"corrupted_bootstrap_even", re.CorruptedBootstrapEven.ProofKey,
			re.CorruptedBootstrapEven.CorruptSiblingIndex,
			re.CorruptedBootstrapEven.ReplacementHash},
	} {
		pv := vectors.ElectrumProofs[boot.key]
		header := mustHeader(t, pv.Header)
		lastLeaf := header.BlockHash()
		branch := mustHashes(t, pv.Branch)
		acc, err := Bootstrap(pv.CPHeight+1, &lastLeaf, branch)
		if err != nil || !acc.Equal(buildAccumulator(t, hashes[:pv.CPHeight+1])) {
			t.Fatalf("%s control: %v, %v", boot.name, acc, err)
		}
		branch[boot.index] = mustHash(t, boot.hash)
		if _, err := Bootstrap(pv.CPHeight+1, &lastLeaf, branch); err != ErrDuplicateSubtree {
			t.Errorf("%s: got %v, want %v", boot.name, err,
				ErrDuplicateSubtree)
		}
	}
}

// TestVectorP2PAndRPC ensures the canonical CHIP-2026-02 v1.1.0 P2P wire
// vectors decode, encode byte-identically, match their structured fields, and
// verify against the accumulator, and that the RPC result vectors verify.
func TestVectorP2PAndRPC(t *testing.T) {
	vectors := loadTestVectors(t)
	hashes := mustHashes(t,
		vectors.HeaderSegments["first_16"].HeaderHashes)
	acc999 := bootstrap999(t, vectors)
	accFor := func(commitmentHeight uint64) *Accumulator {
		if commitmentHeight < uint64(len(hashes)) {
			return buildAccumulator(t, hashes[:commitmentHeight+1])
		}
		if commitmentHeight == 999 {
			return acc999
		}
		t.Fatalf("unexpected commitment height %d", commitmentHeight)
		return nil
	}

	if got := len(vectors.P2PMessages.Vectors); got != 8 {
		t.Fatalf("p2p_messages: got %d vectors, want 8", got)
	}
	if got := len(vectors.P2PMessagesCP999.Vectors); got != 6 {
		t.Fatalf("p2p_messages_cp999: got %d vectors, want 6", got)
	}
	if got := len(vectors.RPCResults.Results); got != 7 {
		t.Fatalf("rpc_results: got %d results, want 7", got)
	}
	if got := len(vectors.RPCResultsCP999.Results); got != 4 {
		t.Fatalf("rpc_results_cp999: got %d results, want 4", got)
	}

	for _, sec := range []p2pVectorSection{vectors.P2PMessages, vectors.P2PMessagesCP999} {
		for name, vec := range sec.Vectors {
			if vec.GetSHVHex != "" {
				rawGet := mustHex(t, vec.GetSHVHex)
				var getMsg wire.MsgGetSHV
				if err := getMsg.BchDecode(bytes.NewReader(rawGet), 0,
					wire.BaseEncoding); err != nil {

					t.Fatalf("%s getshv decode: %v", name, err)
				}
				wantReqs := make([]wire.SHVRequest, len(vec.GetSHV.Requests))
				for i, r := range vec.GetSHV.Requests {
					wantReqs[i] = r.toWire(t)
				}
				if !slices.Equal(getMsg.Requests, wantReqs) {
					t.Errorf("%s getshv decoded requests %+v, want %+v",
						name, getMsg.Requests, wantReqs)
				}
				var reencoded bytes.Buffer
				if err := getMsg.BchEncode(&reencoded, 0,
					wire.BaseEncoding); err != nil {

					t.Fatalf("%s getshv encode: %v", name, err)
				}
				if !bytes.Equal(reencoded.Bytes(), rawGet) {
					t.Errorf("%s getshv round-trip mismatch", name)
				}
			} else if vec.GetSHV.Repeat != nil {
				rep := vec.GetSHV.Repeat
				baseReq := rep.Request.toWire(t)
				expanded := make([]wire.SHVRequest, rep.Count)
				for i := range expanded {
					expanded[i] = baseReq
				}
				var buf bytes.Buffer
				if err := wire.NewMsgGetSHV(expanded...).BchEncode(&buf, 0,
					wire.BaseEncoding); err != nil {

					t.Fatalf("%s repeat encode: %v", name, err)
				}
				var decoded wire.MsgGetSHV
				if err := decoded.BchDecode(bytes.NewReader(buf.Bytes()), 0,
					wire.BaseEncoding); err != nil {

					t.Fatalf("%s repeat decode: %v", name, err)
				}
				if !decoded.TooMany() ||
					decoded.TotalRequests() != uint64(rep.Count) ||
					len(decoded.Requests) != wire.MaxSHVRequestsPerMsg ||
					!slices.Equal(decoded.Requests, expanded[:wire.MaxSHVRequestsPerMsg]) {

					t.Errorf("%s repeat decoded tooMany=%v total=%d len=%d",
						name, decoded.TooMany(), decoded.TotalRequests(),
						len(decoded.Requests))
				}
			} else {
				t.Errorf("%s: missing both getshv_hex and repeat", name)
			}

			rawSHV := mustHex(t, vec.SHVHex)
			var shvMsg wire.MsgSHV
			if err := shvMsg.BchDecode(bytes.NewReader(rawSHV), 0,
				wire.BaseEncoding); err != nil {

				t.Fatalf("%s shv decode: %v", name, err)
			}
			var reencodedSHV bytes.Buffer
			if err := shvMsg.BchEncode(&reencodedSHV, 0,
				wire.BaseEncoding); err != nil {

				t.Fatalf("%s shv encode: %v", name, err)
			}
			if !bytes.Equal(reencodedSHV.Bytes(), rawSHV) {
				t.Errorf("%s shv round-trip mismatch", name)
			}
			if len(shvMsg.Responses) != len(vec.SHV.Responses) {
				t.Fatalf("%s got %d responses, want %d", name,
					len(shvMsg.Responses), len(vec.SHV.Responses))
			}

			for i, got := range shvMsg.Responses {
				want := vec.SHV.Responses[i]
				if got.Type != want.Type || got.Status != want.Status ||
					got.CommitmentHeight != want.CommitmentHeight {

					t.Errorf("%s[%d] prefix got (%d,%d,%d), want (%d,%d,%d)",
						name, i, got.Type, got.Status, got.CommitmentHeight,
						want.Type, want.Status, want.CommitmentHeight)
				}
				if want.Status == wire.SHVStatusFound ||
					want.Status == wire.SHVStatusAboveCommitment {

					if got.BlockHeight != want.BlockHeight {
						t.Errorf("%s[%d] blockHeight got %d, want %d",
							name, i, got.BlockHeight, want.BlockHeight)
					}
				}
				if want.Status <= wire.SHVStatusAboveCommitment {
					if got.CommitmentHash != mustHash(t, want.CommitmentHash) {
						t.Errorf("%s[%d] commitmentHash mismatch", name, i)
					}
				}
				if want.Status == wire.SHVStatusFound {
					if got.Target != mustHash(t, want.Target) ||
						!slices.Equal(got.Proof, mustHashes(t, want.Proof)) {

						t.Errorf("%s[%d] proof/target mismatch", name, i)
					}
					leaf := got.Header.BlockHash()
					acc := accFor(got.CommitmentHeight)
					if got.Type&wire.SHVProofToRoot != 0 {
						if got.Target != acc.Root() ||
							!acc.VerifyProofToRoot(got.BlockHeight, &leaf, got.Proof) {

							t.Errorf("%s[%d] root proof failed", name, i)
						}
					} else if !acc.VerifyProofToPeak(got.BlockHeight, &leaf,
						got.Proof) {

						t.Errorf("%s[%d] peak proof failed", name, i)
					}
				}
			}
		}
	}

	for _, sec := range []rpcResultVectorSection{vectors.RPCResults, vectors.RPCResultsCP999} {
		for name, vec := range sec.Results {
			var commitmentHeight uint64
			if err := json.Unmarshal(vec.Args[1], &commitmentHeight); err != nil {
				t.Fatalf("%s commitment arg: %v", name, err)
			}
			header := mustHeader(t, vec.Result.Header)
			leaf := header.BlockHash()
			branch := mustHashes(t, vec.Result.Branch)
			acc := accFor(commitmentHeight)
			if vec.Result.Root != "" {
				wantRoot := mustHash(t, vec.Result.Root)
				if wantRoot != acc.Root() ||
					!acc.VerifyProofToRoot(vec.Result.BlockHeight, &leaf, branch) {

					t.Errorf("rpc %s root proof failed", name)
				}
			} else {
				if !acc.VerifyProofToPeak(vec.Result.BlockHeight, &leaf, branch) {
					t.Errorf("rpc %s peak proof failed", name)
				}
			}
		}
	}
}

// climb returns the hash a proof climbs to from the leaf at index, without
// the duplicate subtree check.
func climb(index uint64, leaf chainhash.Hash, proof []chainhash.Hash) chainhash.Hash {
	for i := range proof {
		if index&1 == 1 {
			leaf = nodeHash(&proof[i], &leaf)
		} else {
			leaf = nodeHash(&leaf, &proof[i])
		}
		index >>= 1
	}
	return leaf
}
