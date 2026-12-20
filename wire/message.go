// Copyright (c) 2013-2016 The btcsuite developers
// Use of this source code is governed by an ISC
// license that can be found in the LICENSE file.

package wire

import (
	"bytes"
	"fmt"
	"io"
	"math"
	"sync/atomic"
	"unicode/utf8"

	"github.com/gcash/bchd/chaincfg/chainhash"
)

// MessageHeaderSize is the number of bytes in a bitcoin message header.
// Bitcoin network (magic) 4 bytes + command 12 bytes + payload length 4 bytes +
// checksum 4 bytes.
const MessageHeaderSize = 24

// CommandSize is the fixed size of all commands in the common bitcoin message
// header.  Shorter commands must be zero padded.
const CommandSize = 12

// maxBlockPayloadLimit is the most the block message limit can be, 2 GB, the
// largest block ABLA allows, as BCHN's MAX_CONSENSUS_BLOCK_SIZE.  It keeps the
// limits computed from the block message limit within 32 bits.
const maxBlockPayloadLimit = 2000000000

// maxProtocolMessageLength is the most a message other than block, cmpctblock
// and blocktxn may be, BCHN's MAX_PROTOCOL_MESSAGE_LENGTH.  bchd's own compact
// filter messages, which BCHN does not have, and merkleblock, which BCHN never
// reads, have limits of their own.
const maxProtocolMessageLength = 2 * 1024 * 1024

// The block message limit, from which the other limits are computed, is the
// larger of the two.  They are read by every peer's goroutines and set while
// they run, so they are atomic.
var (
	// blockPayloadFloor is the block message limit SetLimits sets.
	blockPayloadFloor atomic.Uint32

	// blockPayloadLookAhead is the block message limit
	// SetMaxBlockSizeLookAhead sets, which follows the block size limit as
	// ABLA raises it.
	blockPayloadLookAhead atomic.Uint32
)

// The limits start at those for the default excessive block size, 32 MB.
func init() {
	SetLimits(32000000)
}

// SetLimits adjusts various message limits based on max block size
// configuration.  A block message may be four times the passed size, up to
// maxBlockPayloadLimit.
func SetLimits(excessiveBlockSize uint32) {
	blockPayloadFloor.Store(uint32(min(uint64(excessiveBlockSize)*4,
		maxBlockPayloadLimit)))
}

// SetMaxBlockSizeLookAhead sets the largest size a block can have within the
// next 2048 blocks, which the chain computes from ABLA whenever its tip
// changes.  As in Bitcoin Cash Node, a block message may then be twice that
// size, so the limit follows the block size limit as it grows; it never drops
// below the limit SetLimits sets, nor passes maxBlockPayloadLimit.
func SetMaxBlockSizeLookAhead(size uint64) {
	blockPayloadLookAhead.Store(uint32(min(size, maxBlockPayloadLimit/2) * 2))
}

// MaxMessagePayload returns is the maximum bytes a message can be regardless of other
// individual limits imposed by messages themselves.
func maxMessagePayload() uint32 {
	return ((MaxBlockPayload() / 1000000) * 1024 * 1024) * 2
}

// Commands used in bitcoin message headers which describe the type of message.
const (
	CmdVersion      = "version"
	CmdXVersion     = "xversion"
	CmdVerAck       = "verack"
	CmdXVerAck      = "xverack"
	CmdGetAddr      = "getaddr"
	CmdAddr         = "addr"
	CmdGetBlocks    = "getblocks"
	CmdInv          = "inv"
	CmdGetData      = "getdata"
	CmdNotFound     = "notfound"
	CmdBlock        = "block"
	CmdTx           = "tx"
	CmdGetHeaders   = "getheaders"
	CmdHeaders      = "headers"
	CmdPing         = "ping"
	CmdPong         = "pong"
	CmdMemPool      = "mempool"
	CmdFilterAdd    = "filteradd"
	CmdFilterClear  = "filterclear"
	CmdFilterLoad   = "filterload"
	CmdMerkleBlock  = "merkleblock"
	CmdReject       = "reject"
	CmdSendHeaders  = "sendheaders"
	CmdFeeFilter    = "feefilter"
	CmdGetCFilters  = "getcfilters"
	CmdGetCFHeaders = "getcfheaders"
	CmdGetCFCheckpt = "getcfcheckpt"
	CmdGetCFMempool = "getcfmempool"
	CmdCFilter      = "cfilter"
	CmdCFHeaders    = "cfheaders"
	CmdCFCheckpt    = "cfcheckpt"
	CmdGetCFRange   = "getcfrange"
	CmdCFRange      = "cfrange"
	CmdGetCFProof   = "getcfproof"
	CmdCFProof      = "cfproof"
	CmdSendMpFilter = "sendmpfilter"
	CmdGetMpFilters = "getmpfilters"
	CmdMpFilter     = "mpfilter"
	CmdGetMpTxs     = "getmptxs"
	CmdMpTxs        = "mptxs"
	CmdSendCmpct    = "sendcmpct"
	CmdCmpctBlock   = "cmpctblock"
	CmdGetBlockTxns = "getblocktxn"
	CmdBlockTxns    = "blocktxn"
	CmdSendAddrV2   = "sendaddrv2"
	CmdAddrV2       = "addrv2"
	CmdDSProof      = "dsproof-beta"
	CmdGetSHV       = "getshv"
	CmdSHV          = "shv"
)

// MessageEncoding represents the wire message encoding format to be used.
type MessageEncoding uint32

const (
	// BaseEncoding encodes all messages in the default format specified
	// for the Bitcoin wire protocol.
	BaseEncoding MessageEncoding = 1 << iota
)

// LatestEncoding is the most recently specified encoding for the Bitcoin wire
// protocol.
var LatestEncoding = BaseEncoding

// Message is an interface that describes a bitcoin message.  A type that
// implements Message has complete control over the representation of its data
// and may therefore contain additional or fewer fields than those which
// are used directly in the protocol encoded message.
type Message interface {
	BchDecode(io.Reader, uint32, MessageEncoding) error
	BchEncode(io.Writer, uint32, MessageEncoding) error
	Command() string
	MaxPayloadLength(uint32) uint32
}

// makeEmptyMessage creates a message of the appropriate concrete type based
// on the command.
func makeEmptyMessage(command string) (Message, error) {
	var msg Message
	switch command {
	case CmdVersion:
		msg = &MsgVersion{}

	case CmdXVersion:
		msg = &MsgXVersion{}

	case CmdVerAck:
		msg = &MsgVerAck{}

	case CmdSendAddrV2:
		msg = &MsgSendAddrV2{}

	case CmdXVerAck:
		msg = &MsgXVerAck{}

	case CmdGetAddr:
		msg = &MsgGetAddr{}

	case CmdAddr:
		msg = &MsgAddr{}

	case CmdAddrV2:
		msg = &MsgAddrV2{}

	case CmdGetBlocks:
		msg = &MsgGetBlocks{}

	case CmdBlock:
		msg = &MsgBlock{}

	case CmdInv:
		msg = &MsgInv{}

	case CmdGetData:
		msg = &MsgGetData{}

	case CmdNotFound:
		msg = &MsgNotFound{}

	case CmdTx:
		msg = &MsgTx{}

	case CmdPing:
		msg = &MsgPing{}

	case CmdPong:
		msg = &MsgPong{}

	case CmdGetHeaders:
		msg = &MsgGetHeaders{}

	case CmdHeaders:
		msg = &MsgHeaders{}

	case CmdMemPool:
		msg = &MsgMemPool{}

	case CmdFilterAdd:
		msg = &MsgFilterAdd{}

	case CmdFilterClear:
		msg = &MsgFilterClear{}

	case CmdFilterLoad:
		msg = &MsgFilterLoad{}

	case CmdMerkleBlock:
		msg = &MsgMerkleBlock{}

	case CmdReject:
		msg = &MsgReject{}

	case CmdSendHeaders:
		msg = &MsgSendHeaders{}

	case CmdFeeFilter:
		msg = &MsgFeeFilter{}

	case CmdGetCFilters:
		msg = &MsgGetCFilters{}

	case CmdGetCFHeaders:
		msg = &MsgGetCFHeaders{}

	case CmdGetCFCheckpt:
		msg = &MsgGetCFCheckpt{}

	case CmdCFilter:
		msg = &MsgCFilter{}

	case CmdCFHeaders:
		msg = &MsgCFHeaders{}

	case CmdCFCheckpt:
		msg = &MsgCFCheckpt{}

	case CmdGetCFRange:
		msg = &MsgGetCFRange{}

	case CmdCFRange:
		msg = &MsgCFRange{}

	case CmdGetCFProof:
		msg = &MsgGetCFProof{}

	case CmdCFProof:
		msg = &MsgCFProof{}

	case CmdSendMpFilter:
		msg = &MsgSendMpFilter{}

	case CmdGetMpFilters:
		msg = &MsgGetMpFilters{}

	case CmdMpFilter:
		msg = &MsgMpFilter{}

	case CmdGetMpTxs:
		msg = &MsgGetMpTxs{}

	case CmdMpTxs:
		msg = &MsgMpTxs{}

	case CmdGetCFMempool:
		msg = &MsgGetCFMempool{}

	case CmdSendCmpct:
		msg = &MsgSendCmpct{}

	case CmdCmpctBlock:
		msg = &MsgCmpctBlock{}

	case CmdGetBlockTxns:
		msg = &MsgGetBlockTxns{}

	case CmdBlockTxns:
		msg = &MsgBlockTxns{}

	case CmdDSProof:
		msg = &MsgDSProof{}

	case CmdGetSHV:
		msg = &MsgGetSHV{}

	case CmdSHV:
		msg = &MsgSHV{}

	default:
		return nil, fmt.Errorf("unhandled command [%s]", command)
	}
	return msg, nil
}

// messageHeader defines the header structure for all bitcoin protocol messages.
type messageHeader struct {
	magic    BitcoinNet // 4 bytes
	command  string     // 12 bytes
	length   uint32     // 4 bytes
	checksum [4]byte    // 4 bytes
}

// readMessageHeader reads a bitcoin message header from r.
func readMessageHeader(r io.Reader) (int, *messageHeader, error) {
	// Since readElements doesn't return the amount of bytes read, attempt
	// to read the entire header into a buffer first in case there is a
	// short read so the proper amount of read bytes are known.  This works
	// since the header is a fixed size.
	var headerBytes [MessageHeaderSize]byte
	n, err := io.ReadFull(r, headerBytes[:])
	if err != nil {
		return n, nil, err
	}
	hr := bytes.NewReader(headerBytes[:])

	// Create and populate a messageHeader struct from the raw header bytes.
	hdr := messageHeader{}
	var command [CommandSize]byte
	if err := readElements(hr, &hdr.magic, &command, &hdr.length, &hdr.checksum); err != nil {
		return n, nil, err
	}

	// Strip trailing zeros from command string.
	hdr.command = string(bytes.TrimRight(command[:], string(rune(0))))

	return n, &hdr, nil
}

// discardInput reads n bytes from reader r in chunks and discards the read
// bytes.  This is used to skip payloads when various errors occur and helps
// prevent rogue nodes from causing massive memory allocation through forging
// header length.
func discardInput(r io.Reader, n uint32) {
	maxSize := uint32(10 * 1024) // 10k at a time
	numReads := n / maxSize
	bytesRemaining := n % maxSize
	if n > 0 {
		buf := make([]byte, maxSize)
		for range numReads {
			_, _ = io.ReadFull(r, buf)
		}
	}
	if bytesRemaining > 0 {
		buf := make([]byte, bytesRemaining)
		_, _ = io.ReadFull(r, buf)
	}
}

// WriteMessageN writes a bitcoin Message to w including the necessary header
// information and returns the number of bytes written.    This function is the
// same as WriteMessage except it also returns the number of bytes written.
func WriteMessageN(w io.Writer, msg Message, pver uint32, bchnet BitcoinNet) (int, error) {
	return WriteMessageWithEncodingN(w, msg, pver, bchnet, BaseEncoding)
}

// WriteMessage writes a bitcoin Message to w including the necessary header
// information.  This function is the same as WriteMessageN except it doesn't
// doesn't return the number of bytes written.  This function is mainly provided
// for backwards compatibility with the original API, but it's also useful for
// callers that don't care about byte counts.
func WriteMessage(w io.Writer, msg Message, pver uint32, bchnet BitcoinNet) error {
	_, err := WriteMessageN(w, msg, pver, bchnet)
	return err
}

// WriteMessageWithEncodingN writes a bitcoin Message to w including the
// necessary header information and returns the number of bytes written.
// This function is the same as WriteMessageN except it also allows the caller
// to specify the message encoding format to be used when serializing wire
// messages.
func WriteMessageWithEncodingN(w io.Writer, msg Message, pver uint32,
	bchnet BitcoinNet, encoding MessageEncoding) (int, error) {

	totalBytes := 0

	// Enforce max command size.
	var command [CommandSize]byte
	cmd := msg.Command()
	if len(cmd) > CommandSize {
		str := fmt.Sprintf("command [%s] is too long [max %v]",
			cmd, CommandSize)
		return totalBytes, messageError("WriteMessage", str)
	}
	copy(command[:], []byte(cmd))

	// Encode the message payload.
	var bw bytes.Buffer
	err := msg.BchEncode(&bw, pver, encoding)
	if err != nil {
		return totalBytes, err
	}
	payload := bw.Bytes()
	lenp := len(payload)

	// Enforce maximum overall message payload.
	if uint64(lenp) > uint64(maxMessagePayload()) {
		str := fmt.Sprintf("message payload is too large - encoded "+
			"%d bytes, but maximum message payload is %d bytes",
			lenp, maxMessagePayload())
		return totalBytes, messageError("WriteMessage", str)
	}

	// Enforce maximum message payload based on the message type.
	mpl := msg.MaxPayloadLength(pver)
	if uint32(lenp) > mpl {
		str := fmt.Sprintf("message payload is too large - encoded "+
			"%d bytes, but maximum message payload size for "+
			"messages of type [%s] is %d.", lenp, cmd, mpl)
		return totalBytes, messageError("WriteMessage", str)
	}

	// Create header for the message.
	hdr := messageHeader{}
	hdr.magic = bchnet
	hdr.command = cmd
	hdr.length = uint32(lenp)
	copy(hdr.checksum[:], chainhash.DoubleHashB(payload)[0:4])

	// Encode the header for the message.  This is done to a buffer
	// rather than directly to the writer since writeElements doesn't
	// return the number of bytes written.
	hw := bytes.NewBuffer(make([]byte, 0, MessageHeaderSize))
	_ = writeElements(hw, hdr.magic, command, hdr.length, hdr.checksum)

	// Write header.
	n, err := w.Write(hw.Bytes())
	totalBytes += n
	if err != nil {
		return totalBytes, err
	}

	// Only write the payload if there is one, e.g., verack messages don't
	// have one.
	if len(payload) > 0 {
		n, err = w.Write(payload)
		totalBytes += n
	}
	return totalBytes, err
}

// initialPayloadAlloc is the largest buffer allocated for a message payload
// before any of its bytes have been read.  The buffer grows from there as the
// payload arrives.
const initialPayloadAlloc = 32 * 1024

// readPayload reads exactly length bytes from r and returns them along with
// the number of bytes read.  The length comes from the message header, which
// the remote peer controls, so rather than allocating the full length up
// front, the buffer starts at no more than initialPayloadAlloc bytes and
// doubles in size each time it fills, up to length.  This way memory use
// tracks the bytes actually received.  The errors match those of io.ReadFull
// for a buffer of the full length: io.EOF if no bytes were read and
// io.ErrUnexpectedEOF if only some were.
func readPayload(r io.Reader, length uint32) ([]byte, int, error) {
	payload := make([]byte, min(length, initialPayloadAlloc))
	total := 0
	for {
		n, err := io.ReadFull(r, payload[total:])
		total += n
		if err != nil {
			if err == io.EOF && total > 0 {
				err = io.ErrUnexpectedEOF
			}
			return nil, total, err
		}
		if uint32(total) == length {
			return payload, total, nil
		}

		grown := make([]byte, nextPayloadSize(len(payload), length))
		copy(grown, payload)
		payload = grown
	}
}

// nextPayloadSize returns the size readPayload grows a full buffer of size
// bytes to: twice the size, at most length.  It is computed in 64 bits, as
// twice a buffer over 1 GiB overflows a 32-bit int; length is at most
// math.MaxInt, which ReadMessageWithEncodingN checks, so the result fits.
func nextPayloadSize(size int, length uint32) int {
	return int(min(2*uint64(size), uint64(length)))
}

// ReadMessageWithEncodingN reads, validates, and parses the next bitcoin Message
// from r for the provided protocol version and bitcoin network.  It returns the
// number of bytes read in addition to the parsed Message and raw bytes which
// comprise the message.  This function is the same as ReadMessageN except it
// allows the caller to specify which message encoding is to to consult when
// decoding wire messages.
func ReadMessageWithEncodingN(r io.Reader, pver uint32, bchnet BitcoinNet,
	enc MessageEncoding) (int, Message, []byte, error) {

	totalBytes := 0
	n, hdr, err := readMessageHeader(r)
	totalBytes += n
	if err != nil {
		return totalBytes, nil, nil, err
	}

	// Enforce maximum message payload.
	if hdr.length > maxMessagePayload() {
		str := fmt.Sprintf("message payload is too large - header "+
			"indicates %d bytes, but max message payload is %d "+
			"bytes.", hdr.length, maxMessagePayload())
		return totalBytes, nil, nil, messageError("ReadMessage", str)

	}

	// The payload is read into a byte slice, whose length is an int, so on
	// 32-bit platforms it must be less than 2 GiB.
	if uint64(hdr.length) > math.MaxInt {
		str := fmt.Sprintf("message payload is too large - header "+
			"indicates %d bytes, but at most %d bytes can be held on "+
			"this platform.", hdr.length, math.MaxInt)
		return totalBytes, nil, nil, messageError("ReadMessage", str)
	}

	// Check for messages from the wrong bitcoin network.
	if hdr.magic != bchnet {
		discardInput(r, hdr.length)
		str := fmt.Sprintf("message from other network [%v]", hdr.magic)
		return totalBytes, nil, nil, messageError("ReadMessage", str)
	}

	// Check for malformed commands.
	command := hdr.command
	if !utf8.ValidString(command) {
		discardInput(r, hdr.length)
		str := fmt.Sprintf("invalid command %v", []byte(command))
		return totalBytes, nil, nil, messageError("ReadMessage", str)
	}

	// Create struct of appropriate message type based on the command.
	msg, err := makeEmptyMessage(command)
	if err != nil {
		discardInput(r, hdr.length)
		return totalBytes, nil, nil, messageError("ReadMessage",
			err.Error())
	}

	// Check for maximum length based on the message type as a malicious client
	// could otherwise create a well-formed header and set the length to max
	// numbers in order to exhaust the machine's memory.
	mpl := msg.MaxPayloadLength(pver)
	if hdr.length > mpl {
		discardInput(r, hdr.length)
		str := fmt.Sprintf("payload exceeds max length - header "+
			"indicates %v bytes, but max payload size for "+
			"messages of type [%v] is %v.", hdr.length, command, mpl)
		return totalBytes, nil, nil, messageError("ReadMessage", str)
	}

	// Read payload.
	payload, n, err := readPayload(r, hdr.length)
	totalBytes += n
	if err != nil {
		return totalBytes, nil, nil, err
	}

	// Test checksum.
	checksum := chainhash.DoubleHashB(payload)[0:4]
	if !bytes.Equal(checksum[:], hdr.checksum[:]) {
		str := fmt.Sprintf("payload checksum failed - header "+
			"indicates %v, but actual checksum is %v.",
			hdr.checksum, checksum)
		return totalBytes, nil, nil, messageError("ReadMessage", str)
	}

	// Unmarshal message.  NOTE: This must be a *bytes.Buffer since the
	// MsgVersion BchDecode function requires it.
	pr := bytes.NewBuffer(payload)
	err = msg.BchDecode(pr, pver, enc)
	if err != nil {
		return totalBytes, nil, nil, err
	}

	return totalBytes, msg, payload, nil
}

// ReadMessageN reads, validates, and parses the next bitcoin Message from r for
// the provided protocol version and bitcoin network.  It returns the number of
// bytes read in addition to the parsed Message and raw bytes which comprise the
// message.  This function is the same as ReadMessage except it also returns the
// number of bytes read.
func ReadMessageN(r io.Reader, pver uint32, bchnet BitcoinNet) (int, Message, []byte, error) {
	return ReadMessageWithEncodingN(r, pver, bchnet, BaseEncoding)
}

// ReadMessage reads, validates, and parses the next bitcoin Message from r for
// the provided protocol version and bitcoin network.  It returns the parsed
// Message and raw bytes which comprise the message.  This function only differs
// from ReadMessageN in that it doesn't return the number of bytes read.  This
// function is mainly provided for backwards compatibility with the original
// API, but it's also useful for callers that don't care about byte counts.
func ReadMessage(r io.Reader, pver uint32, bchnet BitcoinNet) (Message, []byte, error) {
	_, msg, buf, err := ReadMessageN(r, pver, bchnet)
	return msg, buf, err
}
