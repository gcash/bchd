// Copyright (c) 2026 The bchd developers
// Use of this source code is governed by an ISC
// license that can be found in the LICENSE file.

package main

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"

	"github.com/gcash/bchd/blockchain"
	"github.com/gcash/bchd/btcjson"
	"github.com/gcash/bchd/chaincfg/chainhash"
	"github.com/gcash/bchd/internal/utxoscan"
	"github.com/gcash/bchutil"
)

// scanTxOutSetManager returns the scan coordinator shared with bchrpc,
// creating one for a server built without newRPCServer (tests).
func (s *rpcServer) scanTxOutSetManager() *utxoscan.Manager {
	if s.scanTxOutSetMgr == nil {
		s.scanTxOutSetMgr = &utxoscan.Manager{}
	}
	return s.scanTxOutSetMgr
}

// checkScanTxOutSetAccess enforces that scantxoutset is enabled and that the
// caller is one the operator allowed.
func (s *rpcServer) checkScanTxOutSetAccess(remoteAddr string) error {
	err := utxoscan.CheckAccess(s.cfg.ScanTxOutSet,
		s.cfg.ScanTxOutSetAllowNets, remoteAddr)
	if err == nil {
		return nil
	}
	return &btcjson.RPCError{
		Code:    btcjson.ErrRPCMethodDisabled,
		Message: err.Error(),
	}
}

// scanTxOutSetRequest is a scantxoutset command with its scan objects, nil when
// not given, as they were sent.
type scanTxOutSetRequest struct {
	action  string
	objects *[]json.RawMessage
}

// jsonTypeName returns the name BCHN gives the type of a JSON value.
func jsonTypeName(raw json.RawMessage) string {
	switch firstJSONByte(raw) {
	case 'n':
		return "null"
	case 't':
		return "true"
	case 'f':
		return "false"
	case '{':
		return "object"
	case '[':
		return "array"
	case '"':
		return "string"
	}
	return "number"
}

// parseScanTxOutSet parses the parameters of a scantxoutset command, all but the
// scan objects.
func parseScanTxOutSet(params []json.RawMessage) (*scanTxOutSetRequest, *btcjson.RPCError) {
	if len(params) < 1 || len(params) > 2 {
		return nil, rpcInvalidError("Failed to parse request: wrong "+
			"number of params (expected between 1 and 2, received %d)",
			len(params))
	}
	for i, want := range []string{"string", "array"}[:len(params)] {
		if got := jsonTypeName(params[i]); got != want {
			return nil, btcjson.NewRPCError(btcjson.ErrRPCType,
				fmt.Sprintf("Expected type %s at index %d, got %s",
					want, i, got))
		}
	}

	// The request was decoded, so these are a valid string and array.
	req := &scanTxOutSetRequest{}
	_ = json.Unmarshal(params[0], &req.action)
	if len(params) > 1 {
		req.objects = &[]json.RawMessage{}
		_ = json.Unmarshal(params[1], req.objects)
	}
	return req, nil
}

// parseScanObject parses a scan object, a descriptor or an object with one and
// an optional range, with the errors of BCHN.  Those of a member of another type
// come from univalue there, to which its RPC server gives code -1.
func parseScanObject(raw json.RawMessage) (utxoscan.ScanObject, error) {
	var object utxoscan.ScanObject
	desc := raw
	switch jsonTypeName(raw) {
	case "string":
	case "object":
		var members map[string]json.RawMessage
		_ = json.Unmarshal(raw, &members)
		desc = members["desc"]
		if len(desc) == 0 || jsonTypeName(desc) == "null" {
			return object, rpcInvalidError("Descriptor needs to be " +
				"provided in scan object")
		}
		if jsonTypeName(desc) != "string" {
			return object, btcjson.NewRPCError(btcjson.ErrRPCMisc,
				"JSON value is not a string as expected")
		}
		maxIndex := members["range"]
		if len(maxIndex) == 0 || jsonTypeName(maxIndex) == "null" {
			break
		}
		if jsonTypeName(maxIndex) != "number" {
			return object, btcjson.NewRPCError(btcjson.ErrRPCMisc,
				"JSON value is not an integer as expected")
		}
		value, err := strconv.ParseInt(string(maxIndex), 10, 32)
		if err != nil {
			return object, btcjson.NewRPCError(btcjson.ErrRPCMisc,
				"JSON integer out of range")
		}
		object.Range = new(int)
		*object.Range = int(value)
	default:
		return object, rpcInvalidError("Scan object needs to be either a " +
			"string or an object")
	}
	_ = json.Unmarshal(desc, &object.Desc)
	return object, nil
}

// handleScantxoutset handles scantxoutset commands.
func handleScantxoutset(s *rpcServer, cmd interface{}, closeNotifier <-chan struct{}) (interface{}, error) {
	c := cmd.(*scanTxOutSetRequest)
	mgr := s.scanTxOutSetManager()

	switch c.action {
	case "status":
		running, progress := mgr.Status()
		if !running {
			// No scan is in progress, which BCHN answers with null.
			return nil, nil
		}
		return &btcjson.ScantxoutsetStatusResult{Progress: progress}, nil

	case "abort":
		return mgr.Abort(), nil

	case "start":
	default:
		return nil, rpcInvalidError("Invalid command")
	}

	var desc string // of the scan object being added
	addObjects := func(filter *utxoscan.Filter) error {
		if c.objects == nil {
			return rpcInvalidError("scanobjects is required for start")
		}
		for _, raw := range *c.objects {
			object, err := parseScanObject(raw)
			if err != nil {
				return err
			}
			desc = object.Desc
			if err := filter.Add(object); err != nil {
				return err
			}
		}
		return nil
	}
	scanResult, err := mgr.Start(s.cfg.Chain, s.cfg.ChainParams, addObjects,
		closeNotifier)
	if err != nil {
		return nil, scanTxOutSetError(err, desc)
	}

	reply := &btcjson.ScantxoutsetResult{
		Success:       scanResult.Success,
		SearchedItems: scanResult.SearchedItems,
		Height:        scanResult.Height,
		Ticks:         scanResult.Ticks,
		BestBlock:     scanResult.BestBlock.String(),
		Unspents:      make([]btcjson.ScantxoutsetUnspent, 0, len(scanResult.Unspents)),
		TotalAmount:   bchutil.Amount(scanResult.TotalAmount()).ToBCH(),
	}
	for _, unspent := range scanResult.Unspents {
		reply.Unspents = append(reply.Unspents, btcjson.ScantxoutsetUnspent{
			Txid:               unspent.OutPoint.Hash.String(),
			Vout:               unspent.OutPoint.Index,
			ScriptPubKey:       hex.EncodeToString(unspent.PkScript),
			Amount:             bchutil.Amount(unspent.Amount).ToBCH(),
			Coinbase:           unspent.Coinbase,
			Height:             unspent.Height,
			Ticks:              unspent.Ticks,
			BlockHash:          unspent.BlockHash.String(),
			Confirmations:      int64(unspent.Confirmations),
			ConfirmationsTicks: unspent.ConfirmationsTicks,
			TokenData:          createTokenDataResult(&unspent.TokenData),
		})
	}
	if totals := scanResult.TokenTotals(); len(totals) > 0 {
		reply.TokenTotalAmounts = make(map[string]string, len(totals))
		for category, amount := range totals {
			reply.TokenTotalAmounts[chainhash.Hash(category).String()] =
				strconv.FormatUint(amount, 10)
		}
	}
	return reply, nil
}

// scanTxOutSetError returns the RPC error of a scan that did not start or
// failed, with the codes and messages of BCHN.  desc is the descriptor of the
// scan object it failed at, if any.
func scanTxOutSetError(err error, desc string) error {
	var rpcErr *btcjson.RPCError
	switch {
	case errors.As(err, &rpcErr):
		return rpcErr

	case errors.Is(err, utxoscan.ErrScanInProgress):
		return rpcInvalidError("Scan already in progress, use action " +
			"\"abort\" or \"status\"")

	case errors.Is(err, utxoscan.ErrRange):
		return rpcInvalidError("range out of range")

	case errors.Is(err, utxoscan.ErrDescriptor):
		return btcjson.NewRPCError(btcjson.ErrRPCInvalidAddressOrKey,
			fmt.Sprintf("Invalid descriptor '%s'", desc))

	case errors.Is(err, utxoscan.ErrDerive):
		return btcjson.NewRPCError(btcjson.ErrRPCInvalidAddressOrKey,
			fmt.Sprintf("Cannot derive script without private keys: "+
				"'%s'", desc))

	case errors.Is(err, blockchain.ErrFastSyncUnfinished):
		return btcjson.NewRPCError(btcjson.ErrRPCClientInInitialDownload,
			err.Error())

	case errors.Is(err, utxoscan.ErrShuttingDown):
		return &btcjson.RPCError{
			Code:    btcjson.ErrRPCMisc,
			Message: err.Error(),
		}
	}
	return internalRPCError(err.Error(),
		"Failed to scan the unspent output set")
}
