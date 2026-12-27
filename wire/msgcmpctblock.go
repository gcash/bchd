package wire

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"io"
	"math"

	"github.com/dchest/siphash"
	"github.com/gcash/bchd/chaincfg/chainhash"
)

// ShortIDSize is the number of bytes in a short ID.
const ShortIDSize = 6

// PrefilledTx is a transaction that is sent along with the compact block.
// The index is included so we know where it the block it belongs.
type PrefilledTx struct {
	Index uint32
	Tx    *MsgTx
}

// MsgCmpctBlock implements the Message interface and represents a Bitcoin cmpctblock
// message.  When using protocol versions equal to or greater than BIP0152Version we
// save bandwidth on the wire by sending a compact block rather than a full block.
type MsgCmpctBlock struct {
	Header       BlockHeader
	Nonce        uint64
	ShortIDs     [][ShortIDSize]byte
	PrefilledTxs []*PrefilledTx
}

// BchDecode decodes r using the bitcoin protocol encoding into the receiver.
// This is part of the Message interface implementation.
func (msg *MsgCmpctBlock) BchDecode(r io.Reader, pver uint32, enc MessageEncoding) error {
	if pver < BIP0152Version {
		str := fmt.Sprintf("cmpctblock message invalid for protocol "+
			"version %d", pver)
		return messageError("MsgCmpctBlock.BchDecode", str)
	}

	if err := readBlockHeader(r, pver, &msg.Header); err != nil {
		return err
	}

	if err := readElement(r, &msg.Nonce); err != nil {
		return err
	}

	shortIDCount, err := ReadVarInt(r, pver)
	if err != nil {
		return err
	}

	// Prevent more transactions than could possibly fit in a block.  The
	// entries are appended as they are read, so memory use grows with the
	// data actually received rather than with the counts.
	if shortIDCount > uint64(maxTxPerBlock()) {
		str := fmt.Sprintf("too many short ids for message "+
			"[count %d, max %d]", shortIDCount, maxTxPerBlock())
		return messageError("MsgCmpctBlock.BchDecode", str)
	}

	for range shortIDCount {
		shortIDBytes := make([]byte, ShortIDSize)
		_, err = io.ReadFull(r, shortIDBytes)
		if err != nil {
			return err
		}

		var shortID [ShortIDSize]byte
		copy(shortID[:], shortIDBytes[:ShortIDSize])
		msg.ShortIDs = append(msg.ShortIDs, shortID)
	}

	prefilledTxCount, err := ReadVarInt(r, pver)
	if err != nil {
		return err
	}
	if prefilledTxCount > uint64(maxTxPerBlock())-shortIDCount {
		str := fmt.Sprintf("too many transactions for message "+
			"[count %d, max %d]", shortIDCount+prefilledTxCount,
			maxTxPerBlock())
		return messageError("MsgCmpctBlock.BchDecode", str)
	}

	for range prefilledTxCount {
		index, err := ReadVarInt(r, pver)
		if err != nil {
			return err
		}
		if index > math.MaxUint32 {
			str := fmt.Sprintf("prefilled transaction index %d "+
				"overflows 32 bits", index)
			return messageError("MsgCmpctBlock.BchDecode", str)
		}
		tx := MsgTx{}
		err = tx.BchDecode(r, pver, enc)
		if err != nil {
			return err
		}
		ptx := &PrefilledTx{
			Index: uint32(index),
			Tx:    &tx,
		}
		msg.PrefilledTxs = append(msg.PrefilledTxs, ptx)
	}
	return nil
}

// BchEncode encodes the receiver to w using the bitcoin protocol encoding.
// This is part of the Message interface implementation.
func (msg *MsgCmpctBlock) BchEncode(w io.Writer, pver uint32, enc MessageEncoding) error {
	if pver < BIP0152Version {
		str := fmt.Sprintf("cmpctblock message invalid for protocol "+
			"version %d", pver)
		return messageError("MsgCmpctBlock.BchDecode", str)
	}

	if err := writeBlockHeader(w, pver, &msg.Header); err != nil {
		return err
	}
	if err := writeElement(w, &msg.Nonce); err != nil {
		return err
	}

	if err := WriteVarInt(w, pver, uint64(len(msg.ShortIDs))); err != nil {
		return err
	}

	for _, shortID := range msg.ShortIDs {
		if _, err := w.Write(shortID[:]); err != nil {
			return err
		}
	}

	if err := WriteVarInt(w, pver, uint64(len(msg.PrefilledTxs))); err != nil {
		return err
	}

	for _, ptx := range msg.PrefilledTxs {
		if err := WriteVarInt(w, pver, uint64(ptx.Index)); err != nil {
			return err
		}
		if err := ptx.Tx.BchEncode(w, pver, enc); err != nil {
			return err
		}
	}
	return nil
}

// Command returns the protocol command string for the message.  This is part
// of the Message interface implementation.
func (msg *MsgCmpctBlock) Command() string {
	return CmdCmpctBlock
}

// MaxPayloadLength returns the maximum length the payload can be for the
// receiver.  This is part of the Message interface implementation.
func (msg *MsgCmpctBlock) MaxPayloadLength(pver uint32) uint32 {
	// The largest is the largest block with every transaction prefilled:
	// the block + nonce 8 bytes + short ID count (varInt) 1 byte + a one
	// byte differential index for every transaction.
	return MaxBlockPayload() + 9 + maxTxPerBlock()
}

// BlockHash computes the block identifier hash for this block.
func (msg *MsgCmpctBlock) BlockHash() chainhash.Hash {
	return msg.Header.BlockHash()
}

// TotalTransactions returns the total number of transactions in
// the block.
func (msg *MsgCmpctBlock) TotalTransactions() int {
	return len(msg.ShortIDs) + len(msg.PrefilledTxs)
}

// MaxPrefilledTxBytes is the size of the transactions a cmpctblock message
// built here prefills, past an unknown coinbase, which is prefilled whatever
// its size.  BIP 152 says senders SHOULD limit prefilledtxn to 10KB of
// transactions.
const MaxPrefilledTxBytes = 10000

// NewMsgCmpctBlockFromBlock builds a cmpctblock message from a block
// using a known inventory map. Transactions that are not in the known
// inventory map are appended as a PrefilledTx: the coinbase, and the others
// while their size and that of those before them stays within
// MaxPrefilledTxBytes.  The
// others get the short ID of the transaction, which the peer asks for with
// getblocktxn if its mempool doesn't have them.
func NewMsgCmpctBlockFromBlock(block *MsgBlock, knownInventory map[chainhash.Hash]bool) (*MsgCmpctBlock, error) {
	txHashes, err := block.TxHashes()
	if err != nil {
		return nil, err
	}
	return NewMsgCmpctBlockFromBlockHashes(block, txHashes, knownInventory)
}

// NewMsgCmpctBlockFromBlockHashes is NewMsgCmpctBlockFromBlock with the
// hashes of the block's transactions, in order, so they are not recomputed
// for every peer.
func NewMsgCmpctBlockFromBlockHashes(block *MsgBlock, txHashes []chainhash.Hash,
	knownInventory map[chainhash.Hash]bool) (*MsgCmpctBlock, error) {

	if len(txHashes) != len(block.Transactions) {
		str := fmt.Sprintf("got %d tx hashes for %d transactions",
			len(txHashes), len(block.Transactions))
		return nil, messageError("NewMsgCmpctBlockFromBlockHashes", str)
	}
	nonce, err := RandomUint64()
	if err != nil {
		return nil, err
	}
	msg := &MsgCmpctBlock{
		Header: block.Header,
		Nonce:  nonce,
	}

	var buf bytes.Buffer
	if err := block.Header.Serialize(&buf); err != nil {
		return nil, err
	}

	// To calculate the siphash keys we need to append the little endian
	// nonce to the block header.
	nonceBytes := make([]byte, 8)
	binary.LittleEndian.PutUint64(nonceBytes, msg.Nonce)
	headerWithNonce := append(buf.Bytes(), nonceBytes...)

	// Hash the result once with sha256
	headerHash := sha256.Sum256(headerWithNonce)

	// The keys are the first two little endian uint64s in the resulting
	// byte array.
	key0 := binary.LittleEndian.Uint64(headerHash[0:8])
	key1 := binary.LittleEndian.Uint64(headerHash[8:16])

	lastIndex := 0
	prefilledBytes := 0
	for i, tx := range block.Transactions {
		// A transaction the other peer doesn't know is sent in full
		// while the prefilled transactions stay within
		// MaxPrefilledTxBytes, and the coinbase, which no peer has in
		// its mempool, whatever its size.
		var prefill bool
		if !knownInventory[txHashes[i]] {
			prefill = i == 0 ||
				prefilledBytes+tx.SerializeSize() <= MaxPrefilledTxBytes
		}
		if prefill {
			ptx := &PrefilledTx{
				Index: uint32(i - lastIndex),
				Tx:    tx,
			}
			lastIndex = i + 1
			prefilledBytes += tx.SerializeSize()
			msg.PrefilledTxs = append(msg.PrefilledTxs, ptx)
			continue
		}
		sum64 := siphash.Hash(key0, key1, txHashes[i][:])
		shortIDBytes := make([]byte, 8)
		binary.LittleEndian.PutUint64(shortIDBytes, sum64)
		var shortID [ShortIDSize]byte
		copy(shortID[:], shortIDBytes[:ShortIDSize])
		msg.ShortIDs = append(msg.ShortIDs, shortID)
	}
	return msg, nil
}

// NewMsgCmpctBlock returns a new bitcoin cmpctblock message that conforms to the
// Message interface using the passed parameters and defaults for the remaining
// fields.
func NewMsgCmpctBlock(blockHeader *BlockHeader) *MsgCmpctBlock {
	return &MsgCmpctBlock{
		Header:       *blockHeader,
		ShortIDs:     make([][ShortIDSize]byte, 0, defaultTransactionAlloc),
		PrefilledTxs: make([]*PrefilledTx, 0, defaultTransactionAlloc),
	}
}
