// Copyright (c) 2026 The bchd developers
// Use of this source code is governed by an ISC
// license that can be found in the LICENSE file.

package wire

import (
	"fmt"
	"io"

	"github.com/gcash/bchd/chaincfg/chainhash"
)

const (
	// MaxSHVProofLength is the most hashes an SHV proof can have: a proof
	// to the root of a commitment of 2^64 - 1 blocks has 64.
	MaxSHVProofLength = 64

	// SHVStatusFound is an shv entry that carries the block height, the
	// commitment hash, the header, the proof and the target.
	SHVStatusFound uint8 = 0

	// SHVStatusNotFound is an shv entry whose requested block hash is not
	// on the main chain.  It carries the commitment hash.
	SHVStatusNotFound uint8 = 1

	// SHVStatusAboveCommitment is an shv entry whose block is above the
	// commitment height.  It carries the block height and the commitment
	// hash.
	SHVStatusAboveCommitment uint8 = 2

	// SHVStatusCommitmentAboveTip is an shv entry whose commitment height
	// is above the index's tip.  It carries only the common prefix.
	SHVStatusCommitmentAboveTip uint8 = 3

	// SHVStatusReservedType is an shv entry whose request set a reserved
	// type bit, bits 2 to 7.  It carries only the common prefix.
	SHVStatusReservedType uint8 = 4

	// minSHVResponsePayload is the size of the smallest SHV response, an
	// entry carrying only the common prefix: the type byte, the status
	// byte and a one-byte commitment height.
	minSHVResponsePayload = 1 + 1 + 1
)

// SHVResponse is one entry of an shv message.  Every entry begins with a
// common prefix: Type, Status and CommitmentHeight, echoed from the request.
// Status says which fields follow:
//   - SHVStatusFound (0): BlockHeight, CommitmentHash, Header, Proof, Target
//   - SHVStatusNotFound (1): CommitmentHash
//   - SHVStatusAboveCommitment (2): BlockHeight, CommitmentHash
//   - SHVStatusCommitmentAboveTip (3): none
//   - SHVStatusReservedType (4): none
type SHVResponse struct {
	// Type is the type byte echoed from the request answered.
	Type uint8

	// Status is the outcome of the request this entry answers.
	Status uint8

	// CommitmentHeight is the commitment height echoed from the request
	// answered.
	CommitmentHeight uint64

	// BlockHeight is the height of the block, echoed from a by-height
	// request or resolved on the main chain for a by-hash request.  It is
	// present when Status is SHVStatusFound or SHVStatusAboveCommitment.
	BlockHeight uint64

	// CommitmentHash is the hash of the main chain's block at
	// CommitmentHeight.  It is present when Status is SHVStatusFound,
	// SHVStatusNotFound or SHVStatusAboveCommitment.
	CommitmentHash chainhash.Hash

	// Header is the block's header, whose hash is the leaf proven.  It is
	// present when Status is SHVStatusFound.
	Header BlockHeader

	// Proof holds the siblings on the path from the leaf up to the target,
	// from the bottom up.  The bits of BlockHeight say which side each is
	// on: a 1 bit puts the sibling on the left.  It is present when Status
	// is SHVStatusFound.
	Proof []chainhash.Hash

	// Target is the peak of the block's mountain, or the root of the
	// commitment if the request's type has SHVProofToRoot set.  It is
	// present when Status is SHVStatusFound.
	Target chainhash.Hash
}

// SerializeSize returns the number of bytes the response takes in an shv
// message.
func (resp *SHVResponse) SerializeSize() int {
	size := 1 + 1 + VarIntSerializeSize(resp.CommitmentHeight)
	switch resp.Status {
	case SHVStatusFound:
		return size + VarIntSerializeSize(resp.BlockHeight) +
			chainhash.HashSize + blockHeaderLen +
			VarIntSerializeSize(uint64(len(resp.Proof))) +
			len(resp.Proof)*chainhash.HashSize + chainhash.HashSize
	case SHVStatusNotFound:
		return size + chainhash.HashSize
	case SHVStatusAboveCommitment:
		return size + VarIntSerializeSize(resp.BlockHeight) +
			chainhash.HashSize
	default:
		return size
	}
}

// readSHVResponse reads an SHV response from r.
func readSHVResponse(r io.Reader, pver uint32, resp *SHVResponse) error {
	typ, err := binarySerializer.Uint8(r)
	if err != nil {
		return err
	}
	status, err := binarySerializer.Uint8(r)
	if err != nil {
		return err
	}
	if status > SHVStatusReservedType {
		str := fmt.Sprintf("unknown SHV status [status %d]", status)
		return messageError("MsgSHV.BchDecode", str)
	}
	commitmentHeight, err := ReadVarInt(r, pver)
	if err != nil {
		return err
	}
	resp.Type = typ
	resp.Status = status
	resp.CommitmentHeight = commitmentHeight

	switch status {
	case SHVStatusCommitmentAboveTip, SHVStatusReservedType:
		return nil

	case SHVStatusNotFound:
		return readElement(r, &resp.CommitmentHash)

	case SHVStatusAboveCommitment:
		resp.BlockHeight, err = ReadVarInt(r, pver)
		if err != nil {
			return err
		}
		return readElement(r, &resp.CommitmentHash)
	}

	resp.BlockHeight, err = ReadVarInt(r, pver)
	if err != nil {
		return err
	}
	if err := readElement(r, &resp.CommitmentHash); err != nil {
		return err
	}
	if err := readBlockHeader(r, pver, &resp.Header); err != nil {
		return err
	}

	count, err := ReadVarInt(r, pver)
	if err != nil {
		return err
	}
	if count > MaxSHVProofLength {
		str := fmt.Sprintf("too many hashes in proof [count %v, max %v]",
			count, MaxSHVProofLength)
		return messageError("MsgSHV.BchDecode", str)
	}
	resp.Proof = make([]chainhash.Hash, 0, allocCount(r, count,
		chainhash.HashSize, MaxSHVProofLength))
	for range count {
		var hash chainhash.Hash
		if err := readElement(r, &hash); err != nil {
			return err
		}
		resp.Proof = append(resp.Proof, hash)
	}

	return readElement(r, &resp.Target)
}

// writeSHVResponse writes an SHV response to w.
func writeSHVResponse(w io.Writer, pver uint32, resp *SHVResponse) error {
	if resp.Status > SHVStatusReservedType {
		str := fmt.Sprintf("unknown SHV status [status %d]", resp.Status)
		return messageError("MsgSHV.BchEncode", str)
	}
	if err := binarySerializer.PutUint8(w, resp.Type); err != nil {
		return err
	}
	if err := binarySerializer.PutUint8(w, resp.Status); err != nil {
		return err
	}
	if err := WriteVarInt(w, pver, resp.CommitmentHeight); err != nil {
		return err
	}

	switch resp.Status {
	case SHVStatusCommitmentAboveTip, SHVStatusReservedType:
		return nil

	case SHVStatusNotFound:
		return writeElement(w, &resp.CommitmentHash)

	case SHVStatusAboveCommitment:
		if err := WriteVarInt(w, pver, resp.BlockHeight); err != nil {
			return err
		}
		return writeElement(w, &resp.CommitmentHash)
	}

	if err := WriteVarInt(w, pver, resp.BlockHeight); err != nil {
		return err
	}
	if err := writeElement(w, &resp.CommitmentHash); err != nil {
		return err
	}
	if err := writeBlockHeader(w, pver, &resp.Header); err != nil {
		return err
	}

	count := len(resp.Proof)
	if count > MaxSHVProofLength {
		str := fmt.Sprintf("too many hashes in proof [count %v, max %v]",
			count, MaxSHVProofLength)
		return messageError("MsgSHV.BchEncode", str)
	}
	if err := WriteVarInt(w, pver, uint64(count)); err != nil {
		return err
	}
	for i := range resp.Proof {
		if err := writeElement(w, &resp.Proof[i]); err != nil {
			return err
		}
	}

	return writeElement(w, &resp.Target)
}

// MsgSHV implements the Message interface and represents an shv message, from
// CHIP-2026-02, Simplified Header Verification.  It answers one getshv message
// with one entry per request, in the same order.
type MsgSHV struct {
	Responses []SHVResponse
}

// BchDecode decodes r using the bitcoin protocol encoding into the receiver.
// This is part of the Message interface implementation.
func (msg *MsgSHV) BchDecode(r io.Reader, pver uint32, enc MessageEncoding) error {
	count, err := ReadVarInt(r, pver)
	if err != nil {
		return err
	}

	// An shv message answers no more requests than a getshv message may
	// hold.
	if count > MaxSHVRequestsPerMsg {
		str := fmt.Sprintf("too many responses for message "+
			"[count %v, max %v]", count, MaxSHVRequestsPerMsg)
		return messageError("MsgSHV.BchDecode", str)
	}

	// Bound the allocation by the payload.
	msg.Responses = make([]SHVResponse, 0, allocCount(r, count,
		minSHVResponsePayload, MaxSHVRequestsPerMsg))
	for range count {
		var resp SHVResponse
		if err := readSHVResponse(r, pver, &resp); err != nil {
			return err
		}
		msg.Responses = append(msg.Responses, resp)
	}
	return nil
}

// BchEncode encodes the receiver to w using the bitcoin protocol encoding.
// This is part of the Message interface implementation.
func (msg *MsgSHV) BchEncode(w io.Writer, pver uint32, enc MessageEncoding) error {
	count := len(msg.Responses)
	if count > MaxSHVRequestsPerMsg {
		str := fmt.Sprintf("too many responses for message "+
			"[count %v, max %v]", count, MaxSHVRequestsPerMsg)
		return messageError("MsgSHV.BchEncode", str)
	}

	if err := WriteVarInt(w, pver, uint64(count)); err != nil {
		return err
	}
	for i := range msg.Responses {
		if err := writeSHVResponse(w, pver, &msg.Responses[i]); err != nil {
			return err
		}
	}
	return nil
}

// Command returns the protocol command string for the message.  This is part
// of the Message interface implementation.
func (msg *MsgSHV) Command() string {
	return CmdSHV
}

// MaxPayloadLength returns the maximum length the payload can be for the
// receiver.  This is part of the Message interface implementation.
func (msg *MsgSHV) MaxPayloadLength(pver uint32) uint32 {
	// One shv message answers one getshv message in full: up to
	// MaxSHVRequestsPerMsg found responses, each with a proof of
	// MaxSHVProofLength hashes and heights at their longest compact size.
	// The limit is the larger of that size and maxProtocolMessageLength,
	// which BCHN applies to every message but block, cmpctblock and
	// blocktxn, so the whole answer fits in one message.
	entry := 1 + 1 + 2*VarIntSerializeSize(^uint64(0)) +
		chainhash.HashSize + blockHeaderLen +
		VarIntSerializeSize(MaxSHVProofLength) +
		MaxSHVProofLength*chainhash.HashSize + chainhash.HashSize
	full := VarIntSerializeSize(MaxSHVRequestsPerMsg) +
		MaxSHVRequestsPerMsg*entry
	if full > int(maxProtocolMessageLength) {
		return uint32(full)
	}
	return maxProtocolMessageLength
}

// NewMsgSHV returns a new shv message that conforms to the Message interface,
// with the passed responses.
func NewMsgSHV(responses ...SHVResponse) *MsgSHV {
	return &MsgSHV{Responses: responses}
}
