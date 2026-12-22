// Copyright (c) 2026 The bchd developers
// Use of this source code is governed by an ISC
// license that can be found in the LICENSE file.

package main

import (
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"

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

// handleScantxoutset handles scantxoutset commands.
func handleScantxoutset(s *rpcServer, cmd interface{}, closeNotifier <-chan struct{}) (interface{}, error) {
	c := cmd.(*btcjson.ScantxoutsetCmd)
	mgr := s.scanTxOutSetManager()

	switch c.Action {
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

	if c.ScanObjects == nil {
		return nil, rpcInvalidError("scanobjects is required for start")
	}
	objects := make([]utxoscan.ScanObject, 0, len(*c.ScanObjects))
	for _, object := range *c.ScanObjects {
		objects = append(objects, utxoscan.ScanObject(object))
	}

	scanResult, err := mgr.Start(s.cfg.Chain, s.cfg.ChainParams, objects,
		closeNotifier)
	if err != nil {
		return nil, scanTxOutSetError(err, objects)
	}

	reply := &btcjson.ScantxoutsetResult{
		Success:       scanResult.Success,
		SearchedItems: scanResult.SearchedItems,
		Unspents:      make([]btcjson.ScantxoutsetUnspent, 0, len(scanResult.Unspents)),
		TotalAmount:   bchutil.Amount(scanResult.TotalAmount()).ToBCH(),
	}
	for _, unspent := range scanResult.Unspents {
		reply.Unspents = append(reply.Unspents, btcjson.ScantxoutsetUnspent{
			Txid:         unspent.OutPoint.Hash.String(),
			Vout:         unspent.OutPoint.Index,
			ScriptPubKey: hex.EncodeToString(unspent.PkScript),
			Amount:       bchutil.Amount(unspent.Amount).ToBCH(),
			Height:       unspent.Height,
			TokenData:    createTokenDataResult(&unspent.TokenData),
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
// failed, with the codes and messages of BCHN.
func scanTxOutSetError(err error, objects []utxoscan.ScanObject) error {
	var objectErr *utxoscan.ScanObjectError
	switch {
	case errors.Is(err, utxoscan.ErrScanInProgress):
		return rpcInvalidError("Scan already in progress, use action " +
			"\"abort\" or \"status\"")

	case errors.Is(err, utxoscan.ErrRange):
		return rpcInvalidError("range out of range")

	case errors.As(err, &objectErr):
		format := "Invalid descriptor '%s'"
		if errors.Is(err, utxoscan.ErrDerive) {
			format = "Cannot derive script without private keys: '%s'"
		}
		return &btcjson.RPCError{
			Code:    btcjson.ErrRPCInvalidAddressOrKey,
			Message: fmt.Sprintf(format, objects[objectErr.Index].Desc),
		}

	case errors.Is(err, utxoscan.ErrShuttingDown):
		return &btcjson.RPCError{
			Code:    btcjson.ErrRPCMisc,
			Message: err.Error(),
		}
	}
	return internalRPCError(err.Error(),
		"Failed to scan the unspent output set")
}
