// Copyright (c) 2013-2017 The btcsuite developers
// Use of this source code is governed by an ISC
// license that can be found in the LICENSE file.

package blockchain

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"math/big"
	"time"

	"github.com/gcash/bchd/chaincfg"
	"github.com/gcash/bchd/chaincfg/chainhash"
	"github.com/gcash/bchd/txscript"
	"github.com/gcash/bchd/wire"
	"github.com/gcash/bchutil"
)

const (
	// semantic helpers
	oneMegabyte = 1000000

	// MaxTimeOffsetSeconds is the maximum number of seconds a block time
	// is allowed to be ahead of the current time before the upgrade to
	// 1-minute blocks.  This is 2 hours.
	MaxTimeOffsetSeconds = 2 * 60 * 60

	// Upgrade2027MaxTimeOffsetSeconds is the maximum number of seconds a
	// block time is allowed to be ahead of the current time once 1-minute
	// blocks apply to it.  This is 12 minutes.
	Upgrade2027MaxTimeOffsetSeconds = 12 * 60

	// MinCoinbaseScriptLen is the minimum length a coinbase script can be.
	MinCoinbaseScriptLen = 2

	// MaxCoinbaseScriptLen is the maximum length a coinbase script can be.
	MaxCoinbaseScriptLen = 100

	// medianTimeBlocks is the number of previous blocks which should be
	// used to calculate the median time used to validate block timestamps.
	medianTimeBlocks = 11

	// serializedHeightVersion is the block version which changed block
	// coinbases to start with the serialized block height.
	serializedHeightVersion = 2

	// baseSubsidy is the starting subsidy amount for mined blocks.  This
	// value is halved every SubsidyReductionInterval chunks of 600 ticks.
	baseSubsidy = 50 * bchutil.SatoshiPerBitcoin

	// lockTimeUnitTicks is the number of ticks in one unit of a
	// height-based lock time or relative lock, and in one block of the
	// coinbase maturity.  It stays 600 when blocks become shorter, so a
	// lock never releases earlier than it did before.
	lockTimeUnitTicks = legacyBlockInterval

	// LegacyMaxBlockSize is the maximum number of bytes allowed in a block
	// prior to the August 1st, 2018 UAHF hardfork
	LegacyMaxBlockSize = 1000000

	// MaxTransactionSize is the maximum allowable size of a transaction
	// after the UAHF hard fork
	MaxTransactionSize = oneMegabyte

	// MagneticAnomalyMinTransactionSize is the minimum transaction size allowed on the
	// network after the magneticanomaly hardfork
	MagneticAnomalyMinTransactionSize = 100

	// MinTransactionSize is the minimum transaction size allowed on the
	// network after the upgrade9 hardfork
	MinTransactionSize = 65

	// BlockMaxBytesMaxSigChecksRatio is the ratio between the maximum allowable
	// block size and the maximum allowable * SigChecks (executed signature check
	// operations) in the block. (network rule).
	BlockMaxBytesMaxSigChecksRatio = 141

	// MaxTransactionSigChecks is the maximum number of sig checks per transaction.
	MaxTransactionSigChecks = 3000

	// forbiddenCoinbaseValue is the least a coinbase of the forbidden shape
	// pays: the least any coinbase before BIP0034 could repeat paid.
	forbiddenCoinbaseValue = 25 * bchutil.SatoshiPerBitcoin

	// coinbaseShapeMainnetHeight is the first mainnet height at which the
	// forbidden coinbase shape rule applies.
	coinbaseShapeMainnetHeight = 3708179

	// coinbaseBanHeight is the mainnet height at which the coinbase of
	// block 164384 could appear again, as its script starts with a push of
	// that height.
	coinbaseBanHeight = 1983702
)

var (
	// zeroHash is the zero value for a chainhash.Hash and is defined as
	// a package level variable to avoid the need to create a new instance
	// every time a check is needed.
	zeroHash chainhash.Hash

	// block91842Hash is one of the two nodes which violate the rules
	// set forth in BIP0030.  It is defined as a package level variable to
	// avoid the need to create a new instance every time a check is needed.
	block91842Hash = newHashFromStr("00000000000a4d0a398161ffc163c503763b1f4360639393e0e4c8e300e0caec")

	// block91880Hash is one of the two nodes which violate the rules
	// set forth in BIP0030.  It is defined as a package level variable to
	// avoid the need to create a new instance every time a check is needed.
	block91880Hash = newHashFromStr("00000000000743f190a18c5577a3c2d2a1f610ae9601ac046a38084ccb7cd721")

	// bannedCoinbaseHash is the coinbase of block 164384, which is invalid
	// at coinbaseBanHeight on mainnet.
	bannedCoinbaseHash = newHashFromStr("3aa03753fc238b38f4db9e5889362f3a6f0900d602baa8c9a7e789cb13ca1462")
)

// MaxBlockSize returns the is the maximum number of bytes allowed in
// the block after the tip. If the UAHF hardfork is active the returned value
// is the network's floor of the block size limit, see networkSizeFloor, or
// with ABLA active the limit after the tip when that is larger, both scaled
// to the interval of the block. Otherwise it's the legacy blocksize.
func (b *BlockChain) MaxBlockSize(uahfActive bool, ablaActive bool) uint64 {
	if uahfActive {
		interval := nextBlockInterval(b.bestChain.Tip())
		floor := scaleSizeFloor(b.networkSizeFloor(), interval)
		if !ablaActive {
			return floor
		} else {
			return max(floor, b.ablaState.blockSizeLimitAt(interval))
		}
	}
	return LegacyMaxBlockSize
}

// isNullOutpoint determines whether or not a previous transaction output point
// is set.
func isNullOutpoint(outpoint *wire.OutPoint) bool {
	if outpoint.Index == math.MaxUint32 && outpoint.Hash == zeroHash {
		return true
	}
	return false
}

// ShouldHaveSerializedBlockHeight determines if a block should have a
// serialized block height embedded within the scriptSig of its
// coinbase transaction. Judgement is based on the block version in the block
// header. Blocks with version 2 and above satisfy this criteria. See BIP0034
// for further information.
func ShouldHaveSerializedBlockHeight(header *wire.BlockHeader) bool {
	return header.Version >= serializedHeightVersion
}

// IsCoinBaseTx determines whether or not a transaction is a coinbase.  A coinbase
// is a special transaction created by miners that has no inputs.  This is
// represented in the block chain by a transaction with a single input that has
// a previous output transaction index set to the maximum value along with a
// zero hash.
//
// This function only differs from IsCoinBase in that it works with a raw wire
// transaction as opposed to a higher level util transaction.
func IsCoinBaseTx(msgTx *wire.MsgTx) bool {
	// A coin base must only have one transaction input.
	if len(msgTx.TxIn) != 1 {
		return false
	}

	// The previous output of a coin base must have a max value index and
	// a zero hash.
	prevOut := &msgTx.TxIn[0].PreviousOutPoint
	if prevOut.Index != math.MaxUint32 || prevOut.Hash != zeroHash {
		return false
	}

	return true
}

// IsCoinBase determines whether or not a transaction is a coinbase.  A coinbase
// is a special transaction created by miners that has no inputs.  This is
// represented in the block chain by a transaction with a single input that has
// a previous output transaction index set to the maximum value along with a
// zero hash.
//
// This function only differs from IsCoinBaseTx in that it works with a higher
// level util transaction as opposed to a raw wire transaction.
func IsCoinBase(tx *bchutil.Tx) bool {
	return IsCoinBaseTx(tx.MsgTx())
}

// SequenceLockActive determines if a transaction's sequence locks have been
// met in a block with the passed ticks, meaning that all the inputs of a
// given transaction have reached a tick or time sufficient for their relative
// lock-time maturity.
func SequenceLockActive(sequenceLock *SequenceLock, blockTicks int64,
	medianTimePast time.Time) bool {

	// If either the seconds, or tick relative-lock time has not yet
	// reached, then the transaction is not yet mature according to its
	// sequence locks.
	if sequenceLock.Seconds >= medianTimePast.Unix() ||
		sequenceLock.BlockTicks >= blockTicks {
		return false
	}

	return true
}

// IsFinalizedTransaction determines whether or not a transaction is finalized
// in a block with the passed ticks and time.  A height-based lock time counts
// units of 600 ticks.  Once the upgrade to 1-minute blocks applies to the
// block, a coinbase is always final.
func IsFinalizedTransaction(tx *bchutil.Tx, blockTicks int64,
	blockTime time.Time, upgrade2027Active bool) bool {

	msgTx := tx.MsgTx()

	// Lock time of zero means the transaction is finalized.
	lockTime := msgTx.LockTime
	if lockTime == 0 {
		return true
	}

	// The lock time field of a transaction is either a block height at
	// which the transaction is finalized or a timestamp depending on if the
	// value is before the txscript.LockTimeThreshold.  When it is under the
	// threshold it is a block height.
	if lockTime < txscript.LockTimeThreshold {
		if int64(lockTime)*lockTimeUnitTicks < blockTicks {
			return true
		}
	} else if int64(lockTime) < blockTime.Unix() {
		return true
	}

	// Once 1-minute blocks apply a coinbase is final whatever its lock
	// time and sequences, as a lock time set to the height would otherwise
	// lock it.
	if upgrade2027Active && IsCoinBase(tx) {
		return true
	}

	// At this point, the transaction's lock time hasn't occurred yet, but
	// the transaction might still be finalized if the sequence number
	// for all transaction inputs is maxed out.
	for _, txIn := range msgTx.TxIn {
		if txIn.Sequence != math.MaxUint32 {
			return false
		}
	}
	return true
}

// isBIP0030Node returns whether or not the passed node represents one of the
// two blocks that violate the BIP0030 rule which prevents transactions from
// overwriting old ones.
func isBIP0030Node(node *blockNode) bool {
	if node.height == 91842 && node.hash.IsEqual(block91842Hash) {
		return true
	}

	if node.height == 91880 && node.hash.IsEqual(block91880Hash) {
		return true
	}

	return false
}

// CalcBlockSubsidy returns the subsidy amount of a block with the passed
// ticks and target interval in ticks.  This is mainly used for determining how
// much the coinbase for newly generated blocks awards as well as validating
// the coinbase for blocks has the expected value.
//
// The subsidy is halved every SubsidyReductionInterval chunks of 600 ticks,
// which is approximately every 4 years, and scaled by the interval:
// (baseSubsidy >> (ceil(ticks/600) / SubsidyReductionInterval)) * interval / 600
//
// The halving count follows the 600-tick chunk the block's interval lies in,
// so halvings stay on the boundaries of 10-minute blocks.  Halving before the
// scaling is part of the rule, and so is the truncation it leaves.  The
// interval must divide 600.
func CalcBlockSubsidy(ticks, interval int64, chainParams *chaincfg.Params) int64 {
	var halvings int64
	if chainParams.SubsidyReductionInterval != 0 {
		chunk := (ticks + legacyBlockInterval - 1) / legacyBlockInterval
		halvings = chunk / int64(chainParams.SubsidyReductionInterval)
	}
	if halvings >= 64 {
		return 0
	}
	return (baseSubsidy >> uint(halvings)) * interval / legacyBlockInterval
}

// CheckTransactionSanity performs some preliminary checks on a transaction to
// ensure it is sane.  These checks are context free.
func CheckTransactionSanity(tx *bchutil.Tx, magneticAnomalyActive bool, upgrade9Active bool, scriptFlags txscript.ScriptFlags) error {
	// A transaction must have at least one input.
	msgTx := tx.MsgTx()
	if len(msgTx.TxIn) == 0 {
		return ruleError(ErrNoTxInputs, "transaction has no inputs")
	}

	// A transaction must have at least one output.
	if len(msgTx.TxOut) == 0 {
		return ruleError(ErrNoTxOutputs, "transaction has no outputs")
	}

	// A transaction must not exceed the maximum allowed block payload when
	// serialized.
	serializedTxSize := tx.MsgTx().SerializeSize()
	if serializedTxSize > MaxTransactionSize {
		str := fmt.Sprintf("serialized transaction is too big - got "+
			"%d, max %d", serializedTxSize, MaxTransactionSize)
		return ruleError(ErrTxTooBig, str)
	}

	if magneticAnomalyActive || upgrade9Active {
		minTxSize := MagneticAnomalyMinTransactionSize
		if upgrade9Active {
			minTxSize = MinTransactionSize
		}
		if serializedTxSize < minTxSize {

			str := fmt.Sprintf("serialized transaction is too small - got "+
				"%d, min %d", serializedTxSize, minTxSize)
			return ruleError(ErrTxTooSmall, str)
		}
	}

	// Ensure the transaction amounts are in range.  Each transaction
	// output must not be negative or more than the max allowed per
	// transaction.  Also, the total of all outputs must abide by the same
	// restrictions.  All amounts in a transaction are in a unit value known
	// as a satoshi.  One bitcoin is a quantity of satoshi as defined by the
	// SatoshiPerBitcoin constant.
	var totalSatoshi int64
	for _, txOut := range msgTx.TxOut {
		satoshi := txOut.Value
		if satoshi < 0 {
			str := fmt.Sprintf("transaction output has negative "+
				"value of %v", satoshi)
			return ruleError(ErrTxOutValueNegative, str)
		}
		if satoshi > bchutil.MaxSatoshi {
			str := fmt.Sprintf("transaction output value of %v is "+
				"higher than max allowed value of %v", satoshi,
				bchutil.MaxSatoshi)
			return ruleError(ErrTxOutValueTooHigh, str)
		}

		// Two's complement int64 overflow guarantees that any overflow
		// is detected and reported.  This is impossible for Bitcoin, but
		// perhaps possible if an alt increases the total money supply.
		totalSatoshi += satoshi
		if totalSatoshi < 0 {
			str := fmt.Sprintf("total value of all transaction "+
				"outputs exceeds max allowed value of %v",
				bchutil.MaxSatoshi)
			return ruleError(ErrTxOutTotalTooHigh, str)
		}
		if totalSatoshi > bchutil.MaxSatoshi {
			str := fmt.Sprintf("total value of all transaction "+
				"outputs is %v which is higher than max "+
				"allowed value of %v", totalSatoshi,
				bchutil.MaxSatoshi)
			return ruleError(ErrTxOutTotalTooHigh, str)
		}
	}

	// Check for duplicate transaction inputs.
	existingTxOut := make(map[wire.OutPoint]struct{}, len(msgTx.TxIn))
	for _, txIn := range msgTx.TxIn {
		if _, exists := existingTxOut[txIn.PreviousOutPoint]; exists {
			return ruleError(ErrDuplicateTxInputs, "transaction "+
				"contains duplicate inputs")
		}
		existingTxOut[txIn.PreviousOutPoint] = struct{}{}
	}

	// Coinbase script length must be between min and max length.
	if IsCoinBase(tx) {
		slen := len(msgTx.TxIn[0].SignatureScript)
		if slen < MinCoinbaseScriptLen || slen > MaxCoinbaseScriptLen {
			str := fmt.Sprintf("coinbase transaction script length "+
				"of %d is out of range (min: %d, max: %d)",
				slen, MinCoinbaseScriptLen, MaxCoinbaseScriptLen)
			return ruleError(ErrBadCoinbaseScriptLen, str)
		}
	} else {
		// Previous transaction outputs referenced by the inputs to this
		// transaction must not be null.
		for _, txIn := range msgTx.TxIn {
			if isNullOutpoint(&txIn.PreviousOutPoint) {
				return ruleError(ErrBadTxInput, "transaction "+
					"input refers to previous output that "+
					"is null")
			}
		}
	}

	return nil
}

// checkProofOfWork ensures the block header bits which indicate the target
// difficulty is in min/max range and that the block hash is less than the
// target difficulty as claimed.
//
// The flags modify the behavior of this function as follows:
//   - BFNoPoWCheck: The check to ensure the block hash is less than the target
//     difficulty is not performed.
func checkProofOfWork(header *wire.BlockHeader, powLimit *big.Int, flags BehaviorFlags) error {
	// The target difficulty must be larger than zero.
	target := CompactToBig(header.Bits)
	if target.Sign() <= 0 {
		str := fmt.Sprintf("block target difficulty of %064x is too low",
			target)
		return ruleError(ErrUnexpectedDifficulty, str)
	}

	// The target difficulty must be less than the maximum allowed.
	if target.Cmp(powLimit) > 0 {
		str := fmt.Sprintf("block target difficulty of %064x is "+
			"higher than max of %064x", target, powLimit)
		return ruleError(ErrUnexpectedDifficulty, str)
	}

	// The block hash must be less than the claimed target unless the flag
	// to avoid proof of work checks is set.
	if !flags.HasFlag(BFNoPoWCheck) {
		// The block hash must be less than the claimed target.
		hash := header.BlockHash()
		hashNum := HashToBig(&hash)
		if hashNum.Cmp(target) > 0 {
			str := fmt.Sprintf("block hash of %064x is higher than "+
				"expected max of %064x", hashNum, target)
			return ruleError(ErrHighHash, str)
		}
	}

	return nil
}

// CheckProofOfWork ensures the block header bits which indicate the target
// difficulty is in min/max range and that the block hash is less than the
// target difficulty as claimed.
func CheckProofOfWork(block *bchutil.Block, powLimit *big.Int) error {
	return checkProofOfWork(&block.MsgBlock().Header, powLimit, BFNone)
}

// CheckHeaderProofOfWork ensures the passed block header bits which indicate
// the target difficulty is in min/max range and that the header hash is less
// than the target difficulty as claimed.  It is the same check as
// CheckProofOfWork, but it works on a header alone.
func CheckHeaderProofOfWork(header *wire.BlockHeader, powLimit *big.Int) error {
	return checkProofOfWork(header, powLimit, BFNone)
}

// checkBlockHeaderSanity performs some preliminary checks on a block header to
// ensure it is sane before continuing with processing.  These checks are
// context free.
//
// The flags do not modify the behavior of this function directly, however they
// are needed to pass along to checkProofOfWork.
func checkBlockHeaderSanity(header *wire.BlockHeader, powLimit *big.Int, timeSource MedianTimeSource, flags BehaviorFlags) error {
	// Ensure the proof of work bits in the block header is in min/max range
	// and the block hash is less than the target value described by the
	// bits.
	err := checkProofOfWork(header, powLimit, flags)
	if err != nil {
		return err
	}

	// A block timestamp must not have a greater precision than one second.
	// This check is necessary because Go time.Time values support
	// nanosecond precision whereas the consensus rules only apply to
	// seconds and it's much nicer to deal with standard Go time values
	// instead of converting to seconds everywhere.
	if !header.Timestamp.Equal(time.Unix(header.Timestamp.Unix(), 0)) {
		str := fmt.Sprintf("block timestamp of %v has a higher "+
			"precision than one second", header.Timestamp)
		return ruleError(ErrInvalidTime, str)
	}

	// Ensure the block time is not too far in the future.  A nil time
	// source leaves this to checkBlockHeaderContext.
	if timeSource == nil {
		return nil
	}
	maxTimestamp := timeSource.AdjustedTime().Add(time.Second *
		MaxTimeOffsetSeconds)
	if header.Timestamp.After(maxTimestamp) {
		str := fmt.Sprintf("block timestamp of %v is too far in the "+
			"future", header.Timestamp)
		return ruleError(ErrTimeTooNew, str)
	}

	return nil
}

// CalcMaxBlockTime returns the latest timestamp accepted for a block when the
// clock reads now, given the parent's median time past and whether the May
// 2027 upgrade to 1-minute blocks applies to the block.  It is now plus 2
// hours before the upgrade, and now plus 12 minutes after it.  When
// prevMedianTime is already beyond that limit after the upgrade, only the
// earliest timestamp it allows (prevMedianTime + 1s) is accepted so the chain
// can still be extended while its lead shrinks, capped at now plus 2 hours.
// prevMedianTime is only read when upgrade2027Active is true.
func CalcMaxBlockTime(now, prevMedianTime time.Time, upgrade2027Active bool) time.Time {
	now = time.Unix(now.Unix(), 0)
	legacyLimit := now.Add(MaxTimeOffsetSeconds * time.Second)
	if !upgrade2027Active {
		return legacyLimit
	}
	limit := now.Add(Upgrade2027MaxTimeOffsetSeconds * time.Second)
	medianTime := time.Unix(prevMedianTime.Unix(), 0)
	if medianTime.After(limit) {
		earliest := medianTime.Add(time.Second)
		if earliest.After(legacyLimit) {
			return legacyLimit
		}
		return earliest
	}
	return limit
}

// maxBlockTime returns the latest timestamp of a block on prevNode that is
// accepted when the clock reads now.
func maxBlockTime(prevNode *blockNode, now time.Time) time.Time {
	if !isUpgrade2027Active(prevNode) {
		return CalcMaxBlockTime(now, time.Time{}, false)
	}
	return CalcMaxBlockTime(now, prevNode.CalcPastMedianTime(), true)
}

// MaxBlockTime returns the latest timestamp of a block on the block with the
// passed hash that is accepted at the current time.
//
// This function is safe for concurrent access.
func (b *BlockChain) MaxBlockTime(prevHash *chainhash.Hash) (time.Time, error) {
	prevNode := b.index.LookupNode(prevHash)
	if prevNode == nil {
		return time.Time{}, fmt.Errorf("block %s is not known", prevHash)
	}
	return maxBlockTime(prevNode, b.timeSource.AdjustedTime()), nil
}

// checkBlockSanity performs some preliminary checks on a block to ensure it is
// sane before continuing with block processing.  These checks are context free.
//
// The flags do not modify the behavior of this function directly, however they
// are needed to pass along to checkBlockHeaderSanity.
func checkBlockSanity(block *bchutil.Block, powLimit *big.Int, timeSource MedianTimeSource, flags BehaviorFlags) error {
	msgBlock := block.MsgBlock()
	header := &msgBlock.Header
	err := checkBlockHeaderSanity(header, powLimit, timeSource, flags)
	if err != nil {
		return err
	}

	// A block must have at least one transaction.
	numTx := len(msgBlock.Transactions)
	if numTx == 0 {
		return ruleError(ErrNoTransactions, "block does not contain "+
			"any transactions")
	}

	// The first transaction in a block must be a coinbase.
	transactions := block.Transactions()
	if !IsCoinBase(transactions[0]) {
		return ruleError(ErrFirstTxNotCoinbase, "first transaction in "+
			"block is not a coinbase")
	}

	// A block must not have more than one coinbase.
	for i, tx := range transactions[1:] {
		if IsCoinBase(tx) {
			str := fmt.Sprintf("block contains second coinbase at "+
				"index %d", i+1)
			return ruleError(ErrMultipleCoinbases, str)
		}
	}

	magneticAnomaly := flags.HasFlag(BFMagneticAnomaly)

	upgrade9 := flags.HasFlag(BFUpgrade9)

	// Do some preliminary checks on each transaction to ensure they are
	// sane before continuing.
	//
	// NOTE: CheckTransactionSanity performs context-free structural checks
	// only and never evaluates scripts, so it does not consult its script
	// flags parameter.  No flags are passed rather than a partial set that
	// would imply otherwise; script verification flags are built in full by
	// the caller of checkBlockScripts.  The parameter is retained for API
	// compatibility and should be dropped at the next major version.
	var lastTxid *chainhash.Hash
	for i, tx := range transactions {
		// If MagneticAnomaly is active validate the CTOR consensus rule, skipping
		// the coinbase transaction.
		if magneticAnomaly && i > 1 && lastTxid.Compare(tx.Hash()) >= 0 {
			return ruleError(ErrInvalidTxOrder, "transactions are not in lexicographical order")
		}
		lastTxid = tx.Hash()
		err := CheckTransactionSanity(tx, magneticAnomaly, upgrade9, 0)
		if err != nil {
			return err
		}
	}

	// Build merkle tree and ensure the calculated merkle root matches the
	// entry in the block header.  This also has the effect of caching all
	// of the transaction hashes in the block to speed up future hash
	// checks.  Bitcoind builds the tree here and checks the merkle root
	// after the following checks, but there is no reason not to check the
	// merkle root matches here.
	merkles := BuildMerkleTreeStore(block.Transactions())
	calculatedMerkleRoot := merkles[len(merkles)-1]
	if !header.MerkleRoot.IsEqual(calculatedMerkleRoot) {
		str := fmt.Sprintf("block merkle root is invalid - block "+
			"header indicates %v, but calculated value is %v",
			header.MerkleRoot, calculatedMerkleRoot)
		return ruleError(ErrBadMerkleRoot, str)
	}

	// Check for duplicate transactions.  This check will be fairly quick
	// since the transaction hashes are already cached due to building the
	// merkle tree above.
	existingTxHashes := make(map[chainhash.Hash]struct{}, len(transactions))
	for _, tx := range transactions {
		hash := tx.Hash()
		if _, exists := existingTxHashes[*hash]; exists {
			str := fmt.Sprintf("block contains duplicate "+
				"transaction %v", hash)
			return ruleError(ErrDuplicateTx, str)
		}
		existingTxHashes[*hash] = struct{}{}
	}

	return nil
}

// CheckBlockSanity performs some preliminary checks on a block to ensure it is
// sane before continuing with block processing.  These checks are context free.
func CheckBlockSanity(block *bchutil.Block, powLimit *big.Int, timeSource MedianTimeSource, magneticAnomalyActive bool, upgrade9Active bool) error {
	behaviorFlags := BFNone

	if magneticAnomalyActive {
		behaviorFlags |= BFMagneticAnomaly
	}
	if upgrade9Active {
		behaviorFlags |= BFUpgrade9
	}

	return checkBlockSanity(block, powLimit, timeSource, behaviorFlags)
}

// ExtractCoinbaseHeight attempts to extract the height of the block from the
// scriptSig of a coinbase transaction.  Coinbase heights are only present in
// blocks of version 2 or later.  This was added as part of BIP0034.
func ExtractCoinbaseHeight(coinbaseTx *bchutil.Tx) (int32, error) {
	sigScript := coinbaseTx.MsgTx().TxIn[0].SignatureScript
	if len(sigScript) < 1 {
		str := "the coinbase signature script for blocks of " +
			"version %d or greater must start with the " +
			"length of the serialized block height"
		str = fmt.Sprintf(str, serializedHeightVersion)
		return 0, ruleError(ErrMissingCoinbaseHeight, str)
	}

	// Detect the case when the block height is a small integer encoded with
	// as single byte.
	opcode := int(sigScript[0])
	if opcode == txscript.OP_0 {
		return 0, nil
	}
	if opcode >= txscript.OP_1 && opcode <= txscript.OP_16 {
		return int32(opcode - (txscript.OP_1 - 1)), nil
	}

	// Otherwise, the opcode is the length of the following bytes which
	// encode in the block height.
	serializedLen := int(sigScript[0])
	if len(sigScript[1:]) < serializedLen {
		str := "the coinbase signature script for blocks of " +
			"version %d or greater must start with the " +
			"serialized block height"
		str = fmt.Sprintf(str, serializedLen)
		return 0, ruleError(ErrMissingCoinbaseHeight, str)
	}

	serializedHeightBytes := make([]byte, 8)
	copy(serializedHeightBytes, sigScript[1:serializedLen+1])
	serializedHeight := binary.LittleEndian.Uint64(serializedHeightBytes)

	return int32(serializedHeight), nil
}

// checkSerializedHeight checks if the signature script in the passed
// transaction starts with the minimal serialized block height of wantHeight.
// Heights 0 to 16 are pushed with OP_0 to OP_16.
func checkSerializedHeight(coinbaseTx *bchutil.Tx, wantHeight int32) error {
	serializedHeight, err := ExtractCoinbaseHeight(coinbaseTx)
	if err != nil {
		return err
	}

	expected, err := txscript.NewScriptBuilder().AddInt64(int64(wantHeight)).Script()
	if err != nil {
		return err
	}
	sigScript := coinbaseTx.MsgTx().TxIn[0].SignatureScript
	if !bytes.HasPrefix(sigScript, expected) {
		str := fmt.Sprintf("the coinbase signature script does not "+
			"start with the minimal serialized block height %d "+
			"(found %d)", wantHeight, serializedHeight)
		return ruleError(ErrBadCoinbaseHeight, str)
	}
	return nil
}

// CheckBlockHeaderContext checks the passed block header against its parent,
// as it would be checked when the block is processed.  ErrPreviousBlockUnknown
// is returned when the parent is not known, and ErrInvalidAncestorBlock when it
// is known to be invalid.
//
// This function is safe for concurrent access.
func (b *BlockChain) CheckBlockHeaderContext(header *wire.BlockHeader) error {
	b.chainLock.Lock()
	defer b.chainLock.Unlock()

	flags := BFNone

	// The future-time check runs last in checkBlockHeaderContext so a
	// header that is otherwise invalid is not exempted from peer
	// penalization by ErrTimeTooNew.
	err := checkBlockHeaderSanity(header, b.chainParams.PowLimit, nil, flags)
	if err != nil {
		return err
	}

	prevNode := b.index.LookupNode(&header.PrevBlock)
	if prevNode == nil {
		str := fmt.Sprintf("previous block %s is unknown", header.PrevBlock)
		return ruleError(ErrPreviousBlockUnknown, str)
	} else if b.index.NodeStatus(prevNode).KnownInvalid() {
		str := fmt.Sprintf("previous block %s is known to be invalid",
			header.PrevBlock)
		return ruleError(ErrInvalidAncestorBlock, str)
	}

	return b.checkBlockHeaderContext(header, prevNode, flags)
}

// CheckBlockForRelay runs the checks of a block that need neither its inputs
// nor its scripts: those of checkBlockSanity, and those of checkBlockContext
// against its parent, which must be known.  BCHN relays a compact block only
// once it passes the same checks.
//
// This function is safe for concurrent access.
func (b *BlockChain) CheckBlockForRelay(block *bchutil.Block) error {
	header := &block.MsgBlock().Header
	b.chainLock.Lock()
	prevNode := b.index.LookupNode(&header.PrevBlock)
	var flags BehaviorFlags
	if prevNode != nil {
		flags = b.heightFlags(prevNode.height+1, BFNone)
	}
	b.chainLock.Unlock()
	if prevNode == nil {
		str := fmt.Sprintf("previous block %s is unknown", header.PrevBlock)
		return ruleError(ErrPreviousBlockUnknown, str)
	}
	block.SetHeight(prevNode.height + 1)

	// The sanity checks need no chain state, so they run without the lock.
	// Future-time validation is deferred to checkBlockContext so invalid
	// blocks are not exempted from peer penalization by ErrTimeTooNew.
	err := checkBlockSanity(block, b.chainParams.PowLimit, nil, flags)
	if err != nil {
		return err
	}

	b.chainLock.Lock()
	defer b.chainLock.Unlock()
	return b.checkBlockContext(block, prevNode, flags)
}

// checkHeaderBitsAndTime checks the difficulty bits of the header and that its
// time is after the median time past.
//
// This function MUST be called with the chain state lock held (for writes).
func (b *BlockChain) checkHeaderBitsAndTime(header *wire.BlockHeader, prevNode *blockNode) error {
	// Ensure the difficulty specified in the block header matches
	// the calculated difficulty based on the previous block and
	// difficulty retarget rules.
	alg := b.SelectDifficultyAdjustmentAlgorithm(prevNode)
	expectedDifficulty, err := b.calcNextRequiredDifficulty(prevNode,
		header.Timestamp, alg)
	if err == errAsertAnchorTicks {
		str := fmt.Sprintf("no difficulty for the block after "+
			"height %d: %v", prevNode.height, err)
		return ruleError(ErrUnexpectedDifficulty, str)
	}
	if err != nil {
		return err
	}
	blockDifficulty := header.Bits
	if blockDifficulty != expectedDifficulty {
		str := "block difficulty of %d is not the expected value of %d"
		str = fmt.Sprintf(str, blockDifficulty, expectedDifficulty)
		return ruleError(ErrUnexpectedDifficulty, str)
	}

	// Ensure the timestamp for the block header is after the
	// median time of the last several blocks (medianTimeBlocks).
	medianTime := prevNode.CalcPastMedianTime()
	if !header.Timestamp.After(medianTime) {
		str := "block timestamp of %v is not after expected %v"
		str = fmt.Sprintf(str, header.Timestamp, medianTime)
		return ruleError(ErrTimeTooOld, str)
	}
	return nil
}

// checkBlockHeaderContext performs several validation checks on the block header
// which depend on its position within the block chain.
//
// The flags modify the behavior of this function as follows:
//   - BFFastAdd: The difficulty bits and the median time past are not checked.
//     The finalized block, the checkpoints, the block version and the latest
//     accepted time still are.
//
// This function MUST be called with the chain state lock held (for writes).
func (b *BlockChain) checkBlockHeaderContext(header *wire.BlockHeader, prevNode *blockNode, flags BehaviorFlags) error {
	// The height of this block is one more than the referenced previous
	// block.
	blockHeight := prevNode.height + 1

	if !flags.HasFlag(BFFastAdd) {
		err := b.checkHeaderBitsAndTime(header, prevNode)
		if err != nil {
			return err
		}
	}

	// Reject blocks that fork the chain below the finalized block.
	if b.forksBeforeFinalized(prevNode) {
		str := fmt.Sprintf("block at height %d forks the chain before "+
			"the finalized block at height %d", blockHeight,
			b.finalizedNode.height)
		return ruleError(ErrForkBeforeFinalized, str)
	}

	// Ensure chain matches up to predetermined checkpoints.
	blockHash := header.BlockHash()
	if !b.verifyCheckpoint(blockHeight, &blockHash) {
		str := fmt.Sprintf("block at height %d does not match "+
			"checkpoint hash", blockHeight)
		return ruleError(ErrBadCheckpoint, str)
	}

	// Find the previous checkpoint and prevent blocks which fork the main
	// chain before it.  This prevents storage of new, otherwise valid,
	// blocks which build off of old blocks that are likely at a much easier
	// difficulty and therefore could be used to waste cache and disk space.
	checkpointNode, err := b.findPreviousCheckpoint()
	if err != nil {
		return err
	}
	if checkpointNode != nil && blockHeight < checkpointNode.height {
		str := fmt.Sprintf("block at height %d forks the main chain "+
			"before the previous checkpoint at height %d",
			blockHeight, checkpointNode.height)
		return ruleError(ErrForkTooOld, str)
	}

	// Reject outdated block versions once a majority of the network
	// has upgraded.  These were originally voted on by BIP0034,
	// BIP0065, and BIP0066.
	params := b.chainParams
	if header.Version < 2 && blockHeight >= params.BIP0034Height ||
		header.Version < 3 && blockHeight >= params.BIP0066Height ||
		header.Version < 4 && blockHeight >= params.BIP0065Height {

		str := "new blocks with version %d are no longer valid"
		str = fmt.Sprintf(str, header.Version)
		return ruleError(ErrBlockVersionTooOld, str)
	}

	// Ensure the block time is not too far in the future for its parent.
	// Checked last, as in Bitcoin Cash Node, so a header refused only as
	// too new is otherwise valid and does not exempt an invalid version
	// from being penalized.
	maxTimestamp := maxBlockTime(prevNode, b.timeSource.AdjustedTime())
	if header.Timestamp.After(maxTimestamp) {
		str := fmt.Sprintf("block timestamp of %v is after the latest "+
			"accepted timestamp %v", header.Timestamp, maxTimestamp)
		return ruleError(ErrTimeTooNew, str)
	}

	return nil
}

// checkBlockContext performs several validation checks on the block which depend
// on its position within the block chain.
//
// The flags modify the behavior of this function as follows:
//   - BFFastAdd: The transactions are not checked to see if they are finalized
//     and the somewhat expensive BIP0034 validation and the coinbase shape
//     check are not performed.
//
// The flags are also passed to checkBlockHeaderContext.  See its documentation
// for how the flags modify its behavior.
//
// This function MUST be called with the chain state lock held (for writes).
func (b *BlockChain) checkBlockContext(block *bchutil.Block, prevNode *blockNode, flags BehaviorFlags) error {
	// Perform all block header related validation checks.
	header := &block.MsgBlock().Header
	err := b.checkBlockHeaderContext(header, prevNode, flags)
	if err != nil {
		return err
	}
	return b.checkBlockBodyContext(block, prevNode, flags)
}

// recheckBlockContext repeats the checks of checkBlockContext that the upgrade
// to 1-minute blocks changed, for a stored block that a release without the
// upgrade may have accepted.  It leaves out those that depend on when the
// block arrived: the finalized block, the checkpoints and the latest accepted
// time.
//
// This function MUST be called with the chain state lock held (for writes).
func (b *BlockChain) recheckBlockContext(block *bchutil.Block, prevNode *blockNode) error {
	err := b.checkHeaderBitsAndTime(&block.MsgBlock().Header, prevNode)
	if err != nil {
		return err
	}
	return b.checkBlockBodyContext(block, prevNode, BFNone)
}

// checkBlockBodyContext performs the checks of checkBlockContext on the block
// other than those on its header.  See its documentation for how the flags
// modify its behavior.
//
// This function MUST be called with the chain state lock held (for writes).
func (b *BlockChain) checkBlockBodyContext(block *bchutil.Block, prevNode *blockNode, flags BehaviorFlags) error {
	header := &block.MsgBlock().Header

	// A block must not have more transactions than the max block payload or
	// else it is certainly over the size limit.
	// We need to check the blocksize here rather than in checkBlockSanity
	// because after the Uahf activation it is not longer context free as
	// the max size depends on whether Uahf has activated or not.
	maxBlockSize, err := b.blockSizeLimit(prevNode, prevNode.height+1,
		b.networkSizeFloor())
	if err != nil {
		return err
	}
	numTx := len(block.MsgBlock().Transactions)
	if uint64(numTx) > maxBlockSize {
		str := fmt.Sprintf("block contains too many transactions - "+
			"got %d, max %d", numTx, maxBlockSize)
		return ruleError(ErrBlockTooBig, str)
	}

	// The August 1st, 2017 (Uahf) hardfork has a consensus rule which
	// says the first block after the fork date must be larger than 1MB.
	// We can skip this check on regtest and simnet.
	if (b.chainParams == &chaincfg.MainNetParams || b.chainParams == &chaincfg.TestNet3Params) &&
		block.Height() == b.chainParams.UahfForkHeight+1 {
		if block.MsgBlock().SerializeSize() <= LegacyMaxBlockSize {
			str := "the first block after uahf fork block is not greater than 1MB"
			return ruleError(ErrBlockTooSmall, str)
		}
	}

	// A block must not exceed the maximum allowed block payload when
	// serialized.
	serializedSize := block.MsgBlock().SerializeSize()
	if uint64(serializedSize) > maxBlockSize {
		str := fmt.Sprintf("serialized block is too big - got %d, "+
			"max %d", serializedSize, maxBlockSize)
		return ruleError(ErrBlockTooBig, str)
	}

	// Once Upgrade9 is active the version of every transaction, the
	// coinbase included, must be within the allowed range, and the
	// coinbase must not have token outputs.
	if prevNode.height+1 > b.chainParams.Upgrade9ForkHeight {
		for _, tx := range block.Transactions() {
			if err := CheckTransactionVersion(tx); err != nil {
				return err
			}
		}
		if err := checkCoinbaseTokens(block.Transactions()[0]); err != nil {
			return err
		}
	}

	fastAdd := flags.HasFlag(BFFastAdd)
	if !fastAdd {
		// Obtain the latest state of the deployed CSV soft-fork in
		// order to properly guard the new validation behavior based on
		// the current BIP 9 version bits state.
		csvState, err := b.deploymentState(prevNode, chaincfg.DeploymentCSV)
		if err != nil {
			return err
		}

		// Once the CSV soft-fork is fully active, we'll switch to
		// using the current median time past of the past block's
		// timestamps for all lock-time based checks.
		blockTime := header.Timestamp
		if csvState == ThresholdActive {
			blockTime = prevNode.CalcPastMedianTime()
		}

		// The height of this block is one more than the referenced
		// previous block.
		blockHeight := prevNode.height + 1
		blockTicks := prevNode.ticks + int64(prevNode.nextInterval)
		upgrade2027Active := isUpgrade2027Active(prevNode)

		// Ensure all transactions in the block are finalized.
		for _, tx := range block.Transactions() {
			if !IsFinalizedTransaction(tx, blockTicks, blockTime,
				upgrade2027Active) {

				str := fmt.Sprintf("block contains unfinalized "+
					"transaction %v", tx.Hash())
				return ruleError(ErrUnfinalizedTx, str)
			}
		}

		// Ensure coinbase starts with serialized block heights for
		// blocks whose version is the serializedHeightVersion or newer
		// once a majority of the network has upgraded.  This is part of
		// BIP0034.
		if ShouldHaveSerializedBlockHeight(header) &&
			blockHeight >= b.chainParams.BIP0034Height {

			coinbaseTx := block.Transactions()[0]
			err := checkSerializedHeight(coinbaseTx, blockHeight)
			if err != nil {
				return err
			}
		}

		err = checkCoinbaseShape(b.chainParams,
			block.Transactions()[0], blockHeight, upgrade2027Active)
		if err != nil {
			return err
		}
	}

	return nil
}

// CheckTransactionVersion ensures the version of the transaction is within
// the range allowed once Upgrade9 is active.
func CheckTransactionVersion(tx *bchutil.Tx) error {
	version := tx.MsgTx().Version
	if version < txscript.MinTxVersion || version > txscript.MaxTxVersion {
		str := fmt.Sprintf("transaction %v has version %d which is "+
			"not in the valid range of %d-%d", tx.Hash(), version,
			txscript.MinTxVersion, txscript.MaxTxVersion)
		return ruleError(ErrBadTxVersion, str)
	}
	return nil
}

// checkCoinbaseTokens ensures no output of the coinbase transaction has a
// token prefix, whether or not the prefix is valid token data.
func checkCoinbaseTokens(tx *bchutil.Tx) error {
	for i, txOut := range tx.MsgTx().TxOut {
		if txOut.TokenData.BitField != 0 || (len(txOut.PkScript) > 0 &&
			txOut.PkScript[0] == wire.PREFIX_BYTE) {

			str := fmt.Sprintf("coinbase transaction %v output %d "+
				"has a token prefix", tx.Hash(), i)
			return ruleError(ErrCoinbaseHasTokens, str)
		}
	}
	return nil
}

// hasForbiddenCoinbaseShape returns whether the coinbase transaction has
// version 1, lock time 0, a final input sequence and outputs worth at least
// forbiddenCoinbaseValue, the shape of the coinbases from before BIP0034 that
// a later coinbase could repeat.
func hasForbiddenCoinbaseShape(tx *wire.MsgTx) bool {
	if tx.Version != 1 || tx.LockTime != 0 ||
		tx.TxIn[0].Sequence != wire.MaxTxInSequenceNum {

		return false
	}
	var total int64
	for _, txOut := range tx.TxOut {
		total += txOut.Value
	}
	return total >= forbiddenCoinbaseValue
}

// coinbaseShapeExempt returns whether the coinbase with the passed hash at the
// given height is exempt from the forbidden shape rule.  Networks with the
// exemption apply the rule from coinbaseShapeMainnetHeight, and before it only
// reject the coinbase of block 164384 at the one height it could appear again.
func coinbaseShapeExempt(params *chaincfg.Params, hash *chainhash.Hash,
	height int32) bool {

	if !params.CoinbaseShapeExemption ||
		height >= coinbaseShapeMainnetHeight {

		return false
	}
	if height == coinbaseBanHeight {
		return !hash.IsEqual(bannedCoinbaseHash)
	}
	return true
}

// checkCoinbaseShape ensures a coinbase does not have the forbidden shape once
// the 2027 upgrade applies, so it cannot repeat the hash of a coinbase from
// before BIP0034.  The upgrade applies from the block after the activation
// block.
func checkCoinbaseShape(params *chaincfg.Params, tx *bchutil.Tx,
	height int32, upgrade2027Active bool) error {

	if !upgrade2027Active || !hasForbiddenCoinbaseShape(tx.MsgTx()) ||
		coinbaseShapeExempt(params, tx.Hash(), height) {

		return nil
	}
	str := fmt.Sprintf("coinbase transaction %v has version 1, lock time "+
		"0, a final sequence and pays at least %v", tx.Hash(),
		bchutil.Amount(forbiddenCoinbaseValue))
	return ruleError(ErrBadCoinbaseShape, str)
}

// checkBIP0030 ensures blocks do not contain duplicate transactions which
// 'overwrite' older transactions that are not fully spent.  This prevents an
// attack where a coinbase and all of its dependent transactions could be
// duplicated to effectively revert the overwritten transactions to a single
// confirmation thereby making them vulnerable to a double spend.
//
// For more details, see
// https://github.com/bitcoin/bips/blob/master/bip-0030.mediawiki and
// http://r6.ca/blog/20120206T005236Z.html.
//
// This function MUST be called with the chain state lock held (for reads).
func (b *BlockChain) checkBIP0030(block *bchutil.Block, view *UtxoViewpoint) error {
	// Fetch utxos for all of the transaction outputs in this block.
	// Typically, there will not be any utxos for any of the outputs.
	for _, tx := range block.Transactions() {
		prevOut := wire.OutPoint{Hash: *tx.Hash()}
		for txOutIdx := range tx.MsgTx().TxOut {
			prevOut.Index = uint32(txOutIdx)

			// First check if the view has the entry, otherwise fetch from state.
			utxo := view.LookupEntry(prevOut)
			if utxo == nil {
				var err error
				utxo, err = b.utxoCache.FetchEntry(prevOut)
				if err != nil {
					return err
				}
			}
			if utxo != nil && !utxo.IsSpent() {
				str := fmt.Sprintf("tried to overwrite transaction %v "+
					"at block height %d that is not fully spent",
					prevOut.Hash, utxo.BlockHeight())
				return ruleError(ErrOverwriteTx, str)
			}
		}
	}

	return nil
}

// coinbaseMature returns whether a coinbase output created in a block with
// coinTicks ticks has the passed maturity in a block with spendTicks ticks.
func coinbaseMature(spendTicks, coinTicks, maturity int64) bool {
	var depth int64
	if spendTicks > coinTicks {
		depth = spendTicks - coinTicks
	}
	return depth >= maturity
}

// CheckTransactionInputs performs a series of checks on the inputs to a
// transaction to ensure they are valid.  An example of some of the checks
// include verifying all inputs exist, ensuring the coinbase seasoning
// requirements are met, detecting double spends, validating all values and fees
// are in the legal range and the total output amount doesn't exceed the input
// amount, and verifying the signatures to prove the spender was the owner of
// the bitcoins and therefore allowed to spend them.  As it checks the inputs,
// it also calculates the total fees for the transaction and returns that value.
//
// The transaction is checked for the block the passed tick schedule was built
// for, and the schedule maps the heights of the spent coins to ticks.
//
// NOTE: The transaction MUST have already been sanity checked with the
// CheckTransactionSanity function prior to calling this function.
func CheckTransactionInputs(tx *bchutil.Tx, sched TickSchedule, utxoView *UtxoViewpoint, chainParams *chaincfg.Params) (int64, error) {
	// Coinbase transactions have no inputs.
	if IsCoinBase(tx) {
		return 0, nil
	}

	txHash := tx.Hash()
	var totalSatoshiIn int64
	for txInIndex, txIn := range tx.MsgTx().TxIn {
		// Ensure the referenced input transaction is available.
		utxo := utxoView.LookupEntry(txIn.PreviousOutPoint)
		if utxo == nil {
			str := fmt.Sprintf("output %v referenced from "+
				"transaction %s:%d does not exist", txIn.PreviousOutPoint,
				tx.Hash(), txInIndex)
			return 0, ruleError(ErrMissingTxOut, str)
		} else if utxo.IsSpent() {
			str := fmt.Sprintf("output %v referenced from "+
				"transaction %s:%d has already been spent", txIn.PreviousOutPoint,
				tx.Hash(), txInIndex)
			return 0, ruleError(ErrSpentTxOut, str)
		}

		// Ensure the transaction is not spending coins which have not
		// yet reached the required coinbase maturity.
		if utxo.IsCoinBase() {
			originHeight := utxo.BlockHeight()
			originTicks := sched.CoinTicks(originHeight)
			spendTicks := sched.NextBlockTicks()
			maturity := int64(chainParams.CoinbaseMaturity) *
				lockTimeUnitTicks
			if !coinbaseMature(spendTicks, originTicks, maturity) {
				str := fmt.Sprintf("tried to spend coinbase "+
					"transaction output %v from height %v "+
					"(tick %v) at height %v (tick %v) "+
					"before required maturity of %v ticks",
					txIn.PreviousOutPoint, originHeight,
					originTicks, sched.NextHeight(),
					spendTicks, maturity)
				return 0, ruleError(ErrImmatureSpend, str)
			}
		}

		// Ensure the transaction amounts are in range.  Each of the
		// output values of the input transactions must not be negative
		// or more than the max allowed per transaction.  All amounts in
		// a transaction are in a unit value known as a satoshi.  One
		// bitcoin is a quantity of satoshi as defined by the
		// SatoshiPerBitcoin constant.
		originTxSatoshi := utxo.Amount()
		if originTxSatoshi < 0 {
			str := fmt.Sprintf("transaction output has negative "+
				"value of %v", bchutil.Amount(originTxSatoshi))
			return 0, ruleError(ErrTxInValueOutOfRange, str)
		}
		if originTxSatoshi > bchutil.MaxSatoshi {
			str := fmt.Sprintf("transaction output value of %v is "+
				"higher than max allowed value of %v",
				bchutil.Amount(originTxSatoshi),
				bchutil.MaxSatoshi)
			return 0, ruleError(ErrTxInValueOutOfRange, str)
		}

		// The total of all outputs must not be more than the max
		// allowed per transaction.  Also, we could potentially overflow
		// the accumulator so check for overflow.
		lastSatoshiIn := totalSatoshiIn
		totalSatoshiIn += originTxSatoshi
		if totalSatoshiIn < lastSatoshiIn ||
			totalSatoshiIn > bchutil.MaxSatoshi {
			str := fmt.Sprintf("total value of all transaction "+
				"inputs is %v which is higher than max "+
				"allowed value of %v", totalSatoshiIn,
				bchutil.MaxSatoshi)
			return 0, ruleError(ErrTxInValueOutOfRange, str)
		}
	}

	// Calculate the total output amount for this transaction.  It is safe
	// to ignore overflow and out of range errors here because those error
	// conditions would have already been caught by checkTransactionSanity.
	var totalSatoshiOut int64
	for _, txOut := range tx.MsgTx().TxOut {
		totalSatoshiOut += txOut.Value
	}

	// Ensure the transaction does not spend more than its inputs.
	if totalSatoshiIn < totalSatoshiOut {
		str := fmt.Sprintf("total value of all transaction inputs for "+
			"transaction %v is %v which is less than the amount "+
			"spent of %v", txHash, totalSatoshiIn, totalSatoshiOut)
		return 0, ruleError(ErrSpendTooHigh, str)
	}

	// NOTE: bitcoind checks if the transaction fees are < 0 here, but that
	// is an impossible condition because of the check above that ensures
	// the inputs are >= the outputs.
	txFeeInSatoshi := totalSatoshiIn - totalSatoshiOut
	return txFeeInSatoshi, nil
}

// nextBlockScriptFlags returns the script flags of the upgrades that apply to
// the block after prevNode by its height or by the median time past of
// prevNode.  The flags of the earlier soft forks, which also depend on the
// block itself, are left to checkConnectBlock.
//
// Every upgrade that changes the script flags belongs here, as the memory pool
// is checked again when they change, see changesNextBlockRules.
func (b *BlockChain) nextBlockScriptFlags(prevNode *blockNode) txscript.ScriptFlags {
	params := b.chainParams
	height := prevNode.height + 1
	medianTime := prevNode.pastMedianTime()

	var scriptFlags txscript.ScriptFlags

	// If Uahf is active we must enforce strict encoding on all signatures and enforce
	// the replay protected sighash.
	if height > params.UahfForkHeight {
		scriptFlags |= txscript.ScriptVerifyStrictEncoding | txscript.ScriptVerifyBip143SigHash
	}

	// If Daa is active enforce Low S and Nullfail script validation rules.
	if height > params.DaaForkHeight {
		scriptFlags |= txscript.ScriptVerifyLowS | txscript.ScriptVerifyNullFail
	}

	// If MagneticAnomaly hardfork is active we must enforce PushOnly and CleanStack
	// and enable OP_CHECKDATASIG and OP_CHECKDATASIGVERIFY.
	if height > params.MagneticAnonomalyForkHeight {
		scriptFlags |= txscript.ScriptVerifySigPushOnly |
			txscript.ScriptVerifyCleanStack |
			txscript.ScriptVerifyCheckDataSig
	}

	// If GreatWall hardfork is active enforce Schnorr and AllowSegwitRecovery script flags.
	if height > params.GreatWallForkHeight {
		scriptFlags |= txscript.ScriptVerifySchnorr | txscript.ScriptVerifyAllowSegwitRecovery
	}

	// If Graviton hardfork is active enforce MinimalData and SchnorrMultisig script flag.
	if height > params.GravitonForkHeight {
		scriptFlags |= txscript.ScriptVerifyMinimalData | txscript.ScriptVerifySchnorrMultisig
	}

	// If Phonon hardfork is active we need to check the sig checks for both blocks and
	// transactions as well as activate OP_REVERSEBYTES.
	if height > params.PhononForkHeight {
		scriptFlags |= txscript.ScriptReportSigChecks | txscript.ScriptVerifyReverseBytes
	}

	// If CosmicInflation hardfork is active enforce 64BitIntegers and NativeIntrospection
	if medianTime >= int64(params.CosmicInflationActivationTime) {
		scriptFlags |= txscript.ScriptVerify64BitIntegers | txscript.ScriptVerifyNativeIntrospection
	}

	if height > params.Upgrade9ForkHeight {
		scriptFlags |= txscript.ScriptAllowCashTokens
	}

	if medianTime >= int64(params.Upgrade11ActivationTime) {
		scriptFlags |= txscript.ScriptAllowMay2025
	}

	if medianTime >= int64(params.Upgrade12ActivationTime) {
		scriptFlags |= txscript.ScriptAllowMay2026
	}
	return scriptFlags
}

// changesNextBlockRules returns whether the rules for the transactions of the
// block after node differ from those for node itself: the target interval, as
// at the block that activates 1-minute blocks, or the script flags.
func (b *BlockChain) changesNextBlockRules(node *blockNode) bool {
	return node.changesInterval() || node.parent != nil &&
		b.nextBlockScriptFlags(node) != b.nextBlockScriptFlags(node.parent)
}

// checkConnectBlock performs several checks to confirm connecting the passed
// block to the chain represented by the passed view does not violate any rules.
// In addition, the passed view is updated to spend all of the referenced
// outputs and add all of the new utxos created by block.  Thus, the view will
// represent the state of the chain as if the block were actually connected and
// consequently the best hash for the view is also updated to passed block.
//
// An example of some of the checks performed are ensuring connecting the block
// would not cause any duplicate transaction hashes for old transactions that
// aren't already fully spent, double spends, exceeding the maximum allowed
// signature operations per block, invalid values in relation to the expected
// block subsidy, or fail transaction script validation.
//
// The CheckConnectBlockTemplate function makes use of this function to perform
// the bulk of its work.  The only difference is this function accepts a node
// which may or may not require reorganization to connect it to the main chain
// whereas CheckConnectBlockTemplate creates a new node which specifically
// connects to the end of the current main chain and then calls this function
// with that node.
//
// This function MUST be called with the chain state lock held (for writes).
func (b *BlockChain) checkConnectBlock(node *blockNode, block *bchutil.Block, view *UtxoViewpoint, stxos *[]SpentTxOut) error {
	// If the side chain blocks end up in the database, a call to
	// CheckBlockSanity should be done here in case a previous version
	// allowed a block that is no longer valid.  However, since the
	// implementation only currently uses memory for the side chain blocks,
	// it isn't currently necessary.

	// The coinbase for the Genesis block is not spendable, so just return
	// an error now.
	if node.hash.IsEqual(b.chainParams.GenesisHash) {
		str := "the coinbase for the genesis block is not spendable"
		return ruleError(ErrMissingTxOut, str)
	}

	// If MagneticAnomaly hardfork is active we must enforce CTOR.
	magneticAnomalyActive := node.height > b.chainParams.MagneticAnonomalyForkHeight

	// BIP0030 added a rule to prevent blocks which contain duplicate
	// transactions that 'overwrite' older transactions which are not fully
	// spent.  See the documentation for checkBIP0030 for more details.
	//
	// There are two blocks in the chain which violate this rule, so the
	// check must be skipped for those blocks.  The isBIP0030Node function
	// is used to determine if this block is one of the two blocks that must
	// be skipped.
	//
	// In addition, as of BIP0034, duplicate coinbases are no longer
	// possible due to its requirement for including the block height in the
	// coinbase and thus it is no longer possible to create transactions
	// that 'overwrite' older ones.  Therefore, only enforce the rule if
	// BIP0034 is not yet active.  This is a useful optimization because the
	// BIP0030 check is expensive since it involves a ton of cache misses in
	// the utxoset.
	if !isBIP0030Node(node) && (node.height < b.chainParams.BIP0034Height) {
		err := b.checkBIP0030(block, view)
		if err != nil {
			return err
		}
	}

	// Load all of the utxos referenced by the inputs for all transactions
	// in the block don't already exist in the utxo view from the cache.
	//
	// These utxo entries are needed for verification of things such as
	// transaction inputs, counting pay-to-script-hashes, and scripts.
	err := view.addInputUtxos(b.utxoCache, block, magneticAnomalyActive)
	if err != nil {
		return err
	}

	// BIP0016 describes a pay-to-script-hash type that is considered a
	// "standard" type.  The rules for this BIP only apply to transactions
	// after the timestamp defined by txscript.Bip16Activation.  See
	// https://en.bitcoin.it/wiki/BIP_0016 for more details.
	//
	// The clean stack rule needs it, so it also applies to every block
	// after Magnetic Anomaly.  That only changes anything on regtest, where
	// a block may carry a timestamp from before the activation time.
	enforceBIP0016 := node.timestamp >= txscript.Bip16Activation.Unix() ||
		magneticAnomalyActive

	// The flags of the upgrades are those every block after the parent
	// gets.  Blocks created after the BIP0016 activation time need to have
	// the pay-to-script-hash checks enabled.
	scriptFlags := b.nextBlockScriptFlags(node.parent)
	if enforceBIP0016 {
		scriptFlags |= txscript.ScriptBip16
	}

	// Enforce DER signatures for block versions 3+ once the historical
	// activation threshold has been reached.  This is part of BIP0066.
	blockHeader := &block.MsgBlock().Header
	if blockHeader.Version >= 3 && node.height >= b.chainParams.BIP0066Height {
		scriptFlags |= txscript.ScriptVerifyDERSignatures
	}

	// Enforce CHECKLOCKTIMEVERIFY for block versions 4+ once the historical
	// activation threshold has been reached.  This is part of BIP0065.
	if blockHeader.Version >= 4 && node.height >= b.chainParams.BIP0065Height {
		scriptFlags |= txscript.ScriptVerifyCheckLockTimeVerify
	}

	// Perform several checks on the inputs for each transaction.  Also
	// accumulate the total fees.  This could technically be combined with
	// the loop above instead of running another loop over the transactions,
	// but by separating it we can avoid running the more expensive (though
	// still relatively cheap as compared to running the scripts) checks
	// against all the inputs when the signature operations are out of
	// bounds.
	transactions := block.Transactions()

	// With canonical ordering a transaction may spend the outputs of any
	// other transaction in the block, so all outputs are added first.  The
	// inputs are then checked and spent one transaction at a time so that
	// an output spent twice within the block is detected.
	if magneticAnomalyActive {
		for _, tx := range transactions {
			if err := addTxOuts(view, tx, node.height, false); err != nil {
				return err
			}
		}
	}

	var totalFees int64
	sched := b.tickSchedule(node.parent)
	for _, tx := range transactions {
		txFee, err := CheckTransactionInputs(tx, sched, view, b.chainParams)
		if err != nil {
			return err
		}

		// Sum the total fees and ensure we don't overflow the
		// accumulator.
		lastTotalFees := totalFees
		totalFees += txFee
		if totalFees < lastTotalFees {
			return ruleError(ErrBadFees, "total fees for block "+
				"overflows accumulator")
		}

		// Spend the inputs of this transaction and, without canonical
		// ordering, add its outputs which are not provably unspendable
		// as available utxos.  Connecting each transaction one at a time
		// validates the topological order in the process.  Also, the
		// passed spent txos slice is updated to contain an entry for
		// each spent txout in the order each transaction spends them.
		if magneticAnomalyActive {
			if !IsCoinBase(tx) {
				err = spendTransactionInputs(view, tx, stxos)
			}
		} else {
			err = connectTransaction(view, tx, node.height, stxos, false)
		}
		if err != nil {
			return err
		}
	}

	// The total output values of the coinbase transaction must not exceed
	// the expected subsidy value plus total transaction fees gained from
	// mining the block.  It is safe to ignore overflow and out of range
	// errors here because those error conditions would have already been
	// caught by checkTransactionSanity.
	var totalSatoshiOut int64
	for _, txOut := range transactions[0].MsgTx().TxOut {
		totalSatoshiOut += txOut.Value
	}
	expectedSatoshiOut := CalcBlockSubsidy(node.ticks, blockInterval(node),
		b.chainParams) + totalFees
	if totalSatoshiOut > expectedSatoshiOut {
		str := fmt.Sprintf("coinbase transaction for block pays %v "+
			"which is more than expected value of %v",
			totalSatoshiOut, expectedSatoshiOut)
		return ruleError(ErrBadCoinbaseValue, str)
	}

	// Don't run scripts if this node is before the latest known good
	// checkpoint since the validity is verified via the checkpoints (all
	// transactions are included in the merkle root hash and any changes
	// will therefore be detected by the next checkpoint).  This is a huge
	// optimization because running the scripts is the most time consuming
	// portion of block handling.
	checkpoint := b.LatestCheckpoint()
	runScripts := true
	if checkpoint != nil && node.height <= checkpoint.Height {
		runScripts = false
	}

	// Enforce CHECKSEQUENCEVERIFY during all block validation checks once
	// the soft-fork deployment is fully active.
	csvState, err := b.deploymentState(node.parent, chaincfg.DeploymentCSV)
	if err != nil {
		return err
	}
	if csvState == ThresholdActive {
		// If the CSV soft-fork is now active, then modify the
		// scriptFlags to ensure that the CSV op code is properly
		// validated during the script checks bleow.
		scriptFlags |= txscript.ScriptVerifyCheckSequenceVerify

		// We obtain the MTP of the *previous* block in order to
		// determine if transactions in the current block are final.
		medianTime := node.parent.CalcPastMedianTime()

		// Additionally, if the CSV soft-fork package is now active,
		// then we also enforce the relative sequence number based
		// lock-times within the inputs of all transactions in this
		// candidate block.
		for _, tx := range block.Transactions() {
			// A transaction can only be included within a block
			// once the sequence locks of *all* its inputs are
			// active.
			sequenceLock, err := b.calcSequenceLock(node, tx, view,
				false)
			if err != nil {
				return err
			}
			if !SequenceLockActive(sequenceLock, node.ticks,
				medianTime) {
				str := fmt.Sprintf("block contains " +
					"transaction whose input sequence " +
					"locks are not met")
				return ruleError(ErrUnfinalizedTx, str)
			}
		}
	}

	// Now that the inexpensive checks are done and have passed, verify the
	// transactions are actually allowed to spend the coins by running the
	// expensive ECDSA signature check scripts.  Doing this last helps
	// prevent CPU exhaustion attacks.
	if runScripts {
		maxBlockSize, err := b.blockSizeLimit(node.parent, node.height,
			b.networkSizeFloor())
		if err != nil {
			return err
		}
		maxSigChecks := uint32(min(maxBlockSize/BlockMaxBytesMaxSigChecksRatio,
			math.MaxUint32))
		err = checkBlockScripts(block, view, scriptFlags, b.sigCache,
			b.hashCache, maxSigChecks, b.chainParams.Upgrade9ForkHeight)
		if err != nil {
			return err
		}
	}

	return nil
}

// CheckConnectBlockTemplate fully validates that connecting the passed block to
// the main chain does not violate any consensus rules, aside from the proof of
// work requirement. The block must connect to the current tip of the main chain.
//
// This function is safe for concurrent access.
func (b *BlockChain) CheckConnectBlockTemplate(block *bchutil.Block) error {
	b.chainLock.Lock()
	defer b.chainLock.Unlock()

	// Skip the proof of work check as this is just a block template.
	flags := BFNoPoWCheck

	// This only checks whether the block can be connected to the tip of the
	// current chain.
	tip := b.bestChain.Tip()
	header := block.MsgBlock().Header
	if tip.hash != header.PrevBlock {
		str := fmt.Sprintf("previous block must be the current chain tip %v, "+
			"instead got %v", tip.hash, header.PrevBlock)
		return ruleError(ErrPrevBlockNotBest, str)
	}

	// The template extends the tip, so check it at that height even when
	// the caller has not set one.
	block.SetHeight(tip.height + 1)

	// If MagneticAnomaly is active make sure the block sanity is checked using the
	// new rule set.
	if block.Height() > b.chainParams.MagneticAnonomalyForkHeight {
		flags |= BFMagneticAnomaly
	}
	if block.Height() > b.chainParams.Upgrade9ForkHeight {
		flags |= BFUpgrade9
	}

	err := checkBlockSanity(block, b.chainParams.PowLimit, nil, flags)
	if err != nil {
		return err
	}

	err = b.checkBlockContext(block, tip, flags)
	if err != nil {
		return err
	}

	// Leave the spent txouts entry nil in the state since the information
	// is not needed and thus extra work can be avoided.
	view := NewUtxoViewpoint()
	newNode := newBlockNode(&header, tip, b.upgrade2027ActivationTime)
	return b.checkConnectBlock(newNode, block, view, nil)
}
