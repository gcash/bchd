// Copyright (c) 2014-2017 The btcsuite developers
// Use of this source code is governed by an ISC
// license that can be found in the LICENSE file.

// NOTE: This file is intended to house the RPC commands that are supported by
// a chain server.

package btcjson

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/gcash/bchd/chaincfg/chainhash"
	"github.com/gcash/bchd/wire"
)

// AddNodeSubCmd defines the type used in the addnode JSON-RPC command for the
// sub command field.
type AddNodeSubCmd string

const (
	// ANAdd indicates the specified host should be added as a persistent
	// peer.
	ANAdd AddNodeSubCmd = "add"

	// ANRemove indicates the specified peer should be removed.
	ANRemove AddNodeSubCmd = "remove"

	// ANOneTry indicates the specified host should try to connect once,
	// but it should not be made persistent.
	ANOneTry AddNodeSubCmd = "onetry"
)

// AddNodeCmd defines the addnode JSON-RPC command.
type AddNodeCmd struct {
	Addr   string
	SubCmd AddNodeSubCmd `jsonrpcusage:"\"add|remove|onetry\""`
}

// NewAddNodeCmd returns a new instance which can be used to issue an addnode
// JSON-RPC command.
func NewAddNodeCmd(addr string, subCmd AddNodeSubCmd) *AddNodeCmd {
	return &AddNodeCmd{
		Addr:   addr,
		SubCmd: subCmd,
	}
}

// SetBanSubCmd defines the type used in the setban JSON-RPC command for the
// command field.
type SetBanSubCmd string

const (
	// SBAdd indicates the specified host or subnet should be banned.
	SBAdd SetBanSubCmd = "add"

	// SBRemove indicates the ban of the specified host or subnet should be
	// lifted.
	SBRemove SetBanSubCmd = "remove"
)

// SetBanCmd defines the setban JSON-RPC command.
type SetBanCmd struct {
	Subnet   string
	Command  SetBanSubCmd `jsonrpcusage:"\"add|remove\""`
	BanTime  *int64       `jsonrpcdefault:"0"`
	Absolute *bool        `jsonrpcdefault:"false"`
}

// NewSetBanCmd returns a new instance which can be used to issue a setban
// JSON-RPC command.
//
// The parameters which are pointers indicate they are optional.  Passing nil
// for optional parameters will use the default value.
func NewSetBanCmd(subnet string, command SetBanSubCmd, banTime *int64, absolute *bool) *SetBanCmd {
	// The parameters end at the first nil, so a later one needs this one.
	if banTime == nil && absolute != nil {
		banTime = Int64(0)
	}
	return &SetBanCmd{
		Subnet:   subnet,
		Command:  command,
		BanTime:  banTime,
		Absolute: absolute,
	}
}

// ListBannedCmd defines the listbanned JSON-RPC command.
type ListBannedCmd struct{}

// NewListBannedCmd returns a new instance which can be used to issue a
// listbanned JSON-RPC command.
func NewListBannedCmd() *ListBannedCmd {
	return &ListBannedCmd{}
}

// ClearBannedCmd defines the clearbanned JSON-RPC command.
type ClearBannedCmd struct {
	Manual    *bool `jsonrpcdefault:"true"`
	Automatic *bool `jsonrpcdefault:"true"`
}

// NewClearBannedCmd returns a new instance which can be used to issue a
// clearbanned JSON-RPC command.
//
// The parameters which are pointers indicate they are optional.  Passing nil
// for optional parameters will use the default value.
func NewClearBannedCmd(manual, automatic *bool) *ClearBannedCmd {
	// The parameters end at the first nil, so a later one needs this one.
	if manual == nil && automatic != nil {
		manual = Bool(true)
	}
	return &ClearBannedCmd{
		Manual:    manual,
		Automatic: automatic,
	}
}

// TransactionInput represents the inputs to a transaction.  Specifically a
// transaction hash and output number pair, and, for createrawtransaction,
// optionally the sequence number of the input.
type TransactionInput struct {
	Txid     string  `json:"txid"`
	Vout     uint32  `json:"vout"`
	Sequence *uint32 `json:"sequence,omitempty"`
}

// TransactionOutputCashToken is an entry of createrawtransaction's cashtokens
// param.  It is marshalled with the names the server documents, without the
// capability and the commitment when they are empty, as for no NFT.  Names
// are matched without regard to case when it is unmarshalled, so entries with
// Go's field names, as earlier clients sent them, still decode.
type TransactionOutputCashToken struct {
	Address    string `json:"address"`
	Category   string `json:"category"` // hex
	Amount     uint64 `json:"amount"`
	Capability string `json:"capability,omitempty"` // none, mutable or minting
	Commitment string `json:"commitment,omitempty"` // hex
}

// UnmarshalJSON reads the token amount from a JSON integer or a string of
// decimal digits, as Bitcoin Cash Node does, so clients that can't hold an
// integer above 2^53 in a JSON number can still pass any amount exactly.
func (t *TransactionOutputCashToken) UnmarshalJSON(b []byte) error {
	// The raw amount has the amount field's name, so it takes the place of
	// the uint64 field, which would refuse a string.
	type tokenOutput TransactionOutputCashToken
	aux := struct {
		*tokenOutput
		Amount json.RawMessage `json:"amount"`
	}{tokenOutput: (*tokenOutput)(t)}
	if err := json.Unmarshal(b, &aux); err != nil {
		return err
	}

	amount := string(aux.Amount)
	if amount == "" || amount == "null" {
		return nil
	}
	if amount[0] == '"' {
		if err := json.Unmarshal(aux.Amount, &amount); err != nil {
			return err
		}
	}
	value, err := strconv.ParseUint(amount, 10, 64)
	if err != nil {
		return fmt.Errorf("invalid token amount %s", aux.Amount)
	}
	t.Amount = value
	return nil
}

// CreateRawTransactionCmd defines the createrawtransaction JSON-RPC command.
// The server also takes BCHN's form, with the outputs as an array of objects
// of one member each and the locktime as the third and last param, which
// the command cannot hold; its usage gives both forms as alternatives.
type CreateRawTransactionCmd struct {
	Inputs     []TransactionInput
	Amounts    map[string]float64            `jsonrpcusage:"{\"address\":amount,...}|[{\"address\":amount},{\"data\":\"hex\"},...]"` // In BTC
	CashTokens *[]TransactionOutputCashToken `jsonrpcusage:"[{\"address\":\"value\",\"category\":\"value\",\"amount\":n,\"capability\":\"value\",\"commitment\":\"value\"},...]|locktime"`
	LockTime   *int64
}

// NewCreateRawTransactionCmd returns a new instance which can be used to issue
// a createrawtransaction JSON-RPC command.
//
// Amounts are in BTC.
func NewCreateRawTransactionCmd(inputs []TransactionInput, amounts map[string]float64,
	cashTokens *[]TransactionOutputCashToken, lockTime *int64) *CreateRawTransactionCmd {

	// To make sure we're serializing this to the empty list and not null, we
	// explicitly initialize the list
	if inputs == nil {
		inputs = []TransactionInput{}
	}
	if cashTokens == nil {
		cashTokens = &[]TransactionOutputCashToken{}
	}

	return &CreateRawTransactionCmd{
		Inputs:     inputs,
		Amounts:    amounts,
		CashTokens: cashTokens,
		LockTime:   lockTime,
	}
}

// DecodeRawTransactionCmd defines the decoderawtransaction JSON-RPC command.
type DecodeRawTransactionCmd struct {
	HexTx string
}

// NewDecodeRawTransactionCmd returns a new instance which can be used to issue
// a decoderawtransaction JSON-RPC command.
func NewDecodeRawTransactionCmd(hexTx string) *DecodeRawTransactionCmd {
	return &DecodeRawTransactionCmd{
		HexTx: hexTx,
	}
}

// DecodeScriptCmd defines the decodescript JSON-RPC command.
type DecodeScriptCmd struct {
	HexScript string
}

// NewDecodeScriptCmd returns a new instance which can be used to issue a
// decodescript JSON-RPC command.
func NewDecodeScriptCmd(hexScript string) *DecodeScriptCmd {
	return &DecodeScriptCmd{
		HexScript: hexScript,
	}
}

// GetAddedNodeInfoCmd defines the getaddednodeinfo JSON-RPC command.
type GetAddedNodeInfoCmd struct {
	DNS  bool
	Node *string
}

// NewGetAddedNodeInfoCmd returns a new instance which can be used to issue a
// getaddednodeinfo JSON-RPC command.
//
// The parameters which are pointers indicate they are optional.  Passing nil
// for optional parameters will use the default value.
func NewGetAddedNodeInfoCmd(dns bool, node *string) *GetAddedNodeInfoCmd {
	return &GetAddedNodeInfoCmd{
		DNS:  dns,
		Node: node,
	}
}

// FinalizeBlockCmd defines the finalizeblock JSON-RPC command.
type FinalizeBlockCmd struct {
	BlockHash string
}

// NewFinalizeBlockCmd returns a new instance which can be used to issue a
// finalizeblock JSON-RPC command.
func NewFinalizeBlockCmd(blockHash string) *FinalizeBlockCmd {
	return &FinalizeBlockCmd{
		BlockHash: blockHash,
	}
}

// ListBcmrIdentitiesCmd defines the listbcmridentities JSON-RPC command.
type ListBcmrIdentitiesCmd struct {
	After *string
	Limit *int
}

// NewListBcmrIdentitiesCmd returns a new instance which can be used to issue a
// listbcmridentities JSON-RPC command.
//
// The parameters which are pointers indicate they are optional.  Passing nil
// for optional parameters will use the default value.
func NewListBcmrIdentitiesCmd(after *string, limit *int) *ListBcmrIdentitiesCmd {
	// The parameters end at the first nil, so limit needs after, which
	// means the start when it is empty.
	if after == nil && limit != nil {
		after = String("")
	}
	return &ListBcmrIdentitiesCmd{
		After: after,
		Limit: limit,
	}
}

// GetBcmrIdentityCmd defines the getbcmridentity JSON-RPC command.
type GetBcmrIdentityCmd struct {
	Authbase         string
	IncludeAuthchain *bool `jsonrpcdefault:"false"`
	After            *string
	Limit            *int
}

// NewGetBcmrIdentityCmd returns a new instance which can be used to issue a
// getbcmridentity JSON-RPC command.
//
// The parameters which are pointers indicate they are optional.  Passing nil
// for optional parameters will use the default value.
func NewGetBcmrIdentityCmd(authbase string, includeAuthchain *bool, after *string,
	limit *int) *GetBcmrIdentityCmd {

	return &GetBcmrIdentityCmd{
		Authbase:         authbase,
		IncludeAuthchain: includeAuthchain,
		After:            after,
		Limit:            limit,
	}
}

// GetBestBlockHashCmd defines the getbestblockhash JSON-RPC command.
type GetBestBlockHashCmd struct{}

// NewGetBestBlockHashCmd returns a new instance which can be used to issue a
// getbestblockhash JSON-RPC command.
func NewGetBestBlockHashCmd() *GetBestBlockHashCmd {
	return &GetBestBlockHashCmd{}
}

// GetFinalizedBlockHashCmd defines the getfinalizedblockhash JSON-RPC command.
type GetFinalizedBlockHashCmd struct{}

// NewGetFinalizedBlockHashCmd returns a new instance which can be used to
// issue a getfinalizedblockhash JSON-RPC command.
func NewGetFinalizedBlockHashCmd() *GetFinalizedBlockHashCmd {
	return &GetFinalizedBlockHashCmd{}
}

// VerbosityLevel is a type that can unmarshal a bool or an int into an int field!
// This allows the raw API to receive either an int or a bool.
type VerbosityLevel int

// UnmarshalJSON allows the VerbosityLevel to unmarshal either bool or int.
func (v *VerbosityLevel) UnmarshalJSON(dat []byte) error {
	switch string(dat) {
	case "0", "false":
		*v = 0
	case "1", "true":
		*v = 1
	case "2":
		*v = 2
	default:
		// Accept any level above 2.  The getblock command treats all
		// of them as level 3.
		level, err := strconv.ParseInt(string(dat), 10, 32)
		if err != nil || level < 3 {
			return errors.New("invalid VerbosityLevel value")
		}
		*v = VerbosityLevel(level)
	}
	return nil
}

// VerboseLevel is a type that can unmarshal a bool or an int into an int field!
// This allows the raw API to receive either an int or a bool.
type VerboseLevel int

// UnmarshalJSON allows the VerbosityLevel to unmarshal either bool or int.
// Any integer is accepted, as in BCHN, so that each command can refuse the
// levels it does not take with its own error.
func (v *VerboseLevel) UnmarshalJSON(dat []byte) error {
	switch string(dat) {
	case "false":
		*v = 0
	case "true":
		*v = 1
	default:
		level, err := strconv.ParseInt(string(dat), 10, 32)
		if err != nil {
			return errors.New("invalid VerboseLevel value")
		}
		*v = VerboseLevel(level)
	}
	return nil
}

// GetBlockCmd defines the getblock JSON-RPC command.
type GetBlockCmd struct {
	Hash      string
	Verbosity *VerbosityLevel `jsonrpcdefault:"1"`
}

// NewGetBlockCmd returns a new instance which can be used to issue a getblock
// JSON-RPC command.
//
// The parameters which are pointers indicate they are optional.  Passing nil
// for optional parameters will use the default value.
func NewGetBlockCmd(hash string, verbosity *VerbosityLevel) *GetBlockCmd {
	return &GetBlockCmd{
		Hash:      hash,
		Verbosity: verbosity,
	}
}

// GetBlockChainInfoCmd defines the getblockchaininfo JSON-RPC command.
type GetBlockChainInfoCmd struct{}

// NewGetBlockChainInfoCmd returns a new instance which can be used to issue a
// getblockchaininfo JSON-RPC command.
func NewGetBlockChainInfoCmd() *GetBlockChainInfoCmd {
	return &GetBlockChainInfoCmd{}
}

// GetBlockCountCmd defines the getblockcount JSON-RPC command.
type GetBlockCountCmd struct{}

// NewGetBlockCountCmd returns a new instance which can be used to issue a
// getblockcount JSON-RPC command.
func NewGetBlockCountCmd() *GetBlockCountCmd {
	return &GetBlockCountCmd{}
}

// GetBlockHashCmd defines the getblockhash JSON-RPC command.
type GetBlockHashCmd struct {
	Index int64
}

// NewGetBlockHashCmd returns a new instance which can be used to issue a
// getblockhash JSON-RPC command.
func NewGetBlockHashCmd(index int64) *GetBlockHashCmd {
	return &GetBlockHashCmd{
		Index: index,
	}
}

// GetBlockHeaderCmd defines the getblockheader JSON-RPC command.
type GetBlockHeaderCmd struct {
	Hash    string
	Verbose *bool `jsonrpcdefault:"true"`
}

// NewGetBlockHeaderCmd returns a new instance which can be used to issue a
// getblockheader JSON-RPC command.
func NewGetBlockHeaderCmd(hash string, verbose *bool) *GetBlockHeaderCmd {
	return &GetBlockHeaderCmd{
		Hash:    hash,
		Verbose: verbose,
	}
}

// HashOrHeight is a block hash, which is a JSON string, or a block height,
// which is a JSON number, as the getblockstats command takes.  Value holds a
// string or an int.
type HashOrHeight struct {
	Value interface{}
}

// MarshalJSON marshals the hash or height as a JSON string or number.
func (h HashOrHeight) MarshalJSON() ([]byte, error) {
	return json.Marshal(h.Value)
}

// UnmarshalJSON unmarshals a JSON string as a hash and a JSON number, which
// must be an integer, as a height.
func (h *HashOrHeight) UnmarshalJSON(data []byte) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var value interface{}
	if err := dec.Decode(&value); err != nil {
		return err
	}
	switch value := value.(type) {
	case string:
		h.Value = value
	case json.Number:
		height, err := strconv.ParseInt(value.String(), 10, 32)
		if err != nil {
			return fmt.Errorf("invalid block height %s", value)
		}
		h.Value = int(height)
	default:
		return errors.New("expected a block hash or height")
	}
	return nil
}

// GetBlockStatsCmd defines the getblockstats JSON-RPC command.
type GetBlockStatsCmd struct {
	HashOrHeight HashOrHeight `jsonrpcusage:"hash_or_height"`
	Stats        *[]string
}

// NewGetBlockStatsCmd returns a new instance which can be used to issue a
// getblockstats JSON-RPC command.  The hash or height holds a block hash as a
// string or a block height as an int.
//
// The parameters which are pointers indicate they are optional.  Passing nil
// for optional parameters will use the default value.
func NewGetBlockStatsCmd(hashOrHeight HashOrHeight, stats *[]string) *GetBlockStatsCmd {
	return &GetBlockStatsCmd{
		HashOrHeight: hashOrHeight,
		Stats:        stats,
	}
}

// TemplateRequest is a request object as defined in BIP22
// (https://en.bitcoin.it/wiki/BIP_0022), it is optionally provided as an
// pointer argument to GetBlockTemplateCmd.
type TemplateRequest struct {
	Mode         string   `json:"mode,omitempty"`
	Capabilities []string `json:"capabilities,omitempty"`

	// Optional long polling.
	LongPollID string `json:"longpollid,omitempty"`

	// Optional template tweaking.  SigOpLimit and SizeLimit can be int64
	// or bool.
	SigOpLimit interface{} `json:"sigoplimit,omitempty"`
	SizeLimit  interface{} `json:"sizelimit,omitempty"`
	MaxVersion uint32      `json:"maxversion,omitempty"`

	// Basic pool extension from BIP 0023.
	Target string `json:"target,omitempty"`

	// Block proposal from BIP 0023.  Data is only provided when Mode is
	// "proposal".
	Data   string `json:"data,omitempty"`
	WorkID string `json:"workid,omitempty"`
}

// convertTemplateRequestField potentially converts the provided value as
// needed.
func convertTemplateRequestField(fieldName string, iface interface{}) (interface{}, error) {
	switch val := iface.(type) {
	case nil:
		return nil, nil
	case bool:
		return val, nil
	case float64:
		if val == float64(int64(val)) {
			return int64(val), nil
		}
	}

	str := fmt.Sprintf("the %s field must be unspecified, a boolean, or "+
		"a 64-bit integer", fieldName)
	return nil, makeError(ErrInvalidType, str)
}

// UnmarshalJSON provides a custom Unmarshal method for TemplateRequest.  This
// is necessary because the SigOpLimit and SizeLimit fields can only be specific
// types.
func (t *TemplateRequest) UnmarshalJSON(data []byte) error {
	type templateRequest TemplateRequest

	request := (*templateRequest)(t)
	if err := json.Unmarshal(data, &request); err != nil {
		return err
	}

	// The SigOpLimit field can only be nil, bool, or int64.
	val, err := convertTemplateRequestField("sigoplimit", request.SigOpLimit)
	if err != nil {
		return err
	}
	request.SigOpLimit = val

	// The SizeLimit field can only be nil, bool, or int64.
	val, err = convertTemplateRequestField("sizelimit", request.SizeLimit)
	if err != nil {
		return err
	}
	request.SizeLimit = val

	return nil
}

// GetBlockTemplateCmd defines the getblocktemplate JSON-RPC command.
type GetBlockTemplateCmd struct {
	Request *TemplateRequest
}

// NewGetBlockTemplateCmd returns a new instance which can be used to issue a
// getblocktemplate JSON-RPC command.
//
// The parameters which are pointers indicate they are optional.  Passing nil
// for optional parameters will use the default value.
func NewGetBlockTemplateCmd(request *TemplateRequest) *GetBlockTemplateCmd {
	return &GetBlockTemplateCmd{
		Request: request,
	}
}

// GetCFilterCmd defines the getcfilter JSON-RPC command.
type GetCFilterCmd struct {
	Hash       string
	FilterType wire.FilterType
}

// NewGetCFilterCmd returns a new instance which can be used to issue a
// getcfilter JSON-RPC command.
func NewGetCFilterCmd(hash string, filterType wire.FilterType) *GetCFilterCmd {
	return &GetCFilterCmd{
		Hash:       hash,
		FilterType: filterType,
	}
}

// GetCFilterHeaderCmd defines the getcfilterheader JSON-RPC command.
type GetCFilterHeaderCmd struct {
	Hash       string
	FilterType wire.FilterType
}

// NewGetCFilterHeaderCmd returns a new instance which can be used to issue a
// getcfilterheader JSON-RPC command.
func NewGetCFilterHeaderCmd(hash string,
	filterType wire.FilterType) *GetCFilterHeaderCmd {
	return &GetCFilterHeaderCmd{
		Hash:       hash,
		FilterType: filterType,
	}
}

// GetChainTipsCmd defines the getchaintips JSON-RPC command.
type GetChainTipsCmd struct{}

// NewGetChainTipsCmd returns a new instance which can be used to issue a
// getchaintips JSON-RPC command.
func NewGetChainTipsCmd() *GetChainTipsCmd {
	return &GetChainTipsCmd{}
}

// GetConnectionCountCmd defines the getconnectioncount JSON-RPC command.
type GetConnectionCountCmd struct{}

// NewGetConnectionCountCmd returns a new instance which can be used to issue a
// getconnectioncount JSON-RPC command.
func NewGetConnectionCountCmd() *GetConnectionCountCmd {
	return &GetConnectionCountCmd{}
}

// DSProofVerbosity is the verbosity of the double spend proof commands.  It
// unmarshals from a number, or from a bool where false is 0 and true is 2.
type DSProofVerbosity int

// UnmarshalJSON allows the DSProofVerbosity to unmarshal either bool or int.
func (v *DSProofVerbosity) UnmarshalJSON(dat []byte) error {
	switch string(dat) {
	case "false":
		*v = 0
	case "true":
		*v = 2
	default:
		level, err := strconv.ParseInt(string(dat), 10, 32)
		if err != nil {
			return errors.New("invalid DSProofVerbosity value")
		}
		*v = DSProofVerbosity(level)
	}
	return nil
}

// DSProofQuery is the first parameter of the getdsproof command: a proof id
// or transaction id, or an outpoint object with "txid" and "vout" keys,
// which is kept as its JSON text.
type DSProofQuery string

// DSProofQueryOutPoint is the outpoint form of a DSProofQuery.
type DSProofQueryOutPoint struct {
	TxID string `json:"txid"`
	Vout int64  `json:"vout"`
}

// IsOutPoint returns whether the query is an outpoint object.
func (q DSProofQuery) IsOutPoint() bool {
	return strings.HasPrefix(strings.TrimSpace(string(q)), "{")
}

// OutPoint parses the outpoint form of the query.
func (q DSProofQuery) OutPoint() (*DSProofQueryOutPoint, error) {
	var op struct {
		TxID *string      `json:"txid"`
		Vout *json.Number `json:"vout"`
	}
	if err := json.Unmarshal([]byte(q), &op); err != nil {
		return nil, err
	}
	if op.TxID == nil {
		return nil, errors.New("missing txid in outpoint")
	}
	if op.Vout == nil {
		return nil, errors.New("missing vout in outpoint")
	}
	vout, err := op.Vout.Int64()
	if err != nil {
		return nil, errors.New("vout must be an integer")
	}
	return &DSProofQueryOutPoint{TxID: *op.TxID, Vout: vout}, nil
}

// MarshalJSON marshals the query as a string or an outpoint object.
func (q DSProofQuery) MarshalJSON() ([]byte, error) {
	if q.IsOutPoint() {
		var buf bytes.Buffer
		if err := json.Compact(&buf, []byte(q)); err != nil {
			return nil, err
		}
		return buf.Bytes(), nil
	}
	return json.Marshal(string(q))
}

// UnmarshalJSON unmarshals a string or an outpoint object.
func (q *DSProofQuery) UnmarshalJSON(dat []byte) error {
	trimmed := bytes.TrimSpace(dat)
	if len(trimmed) > 0 && trimmed[0] == '{' {
		var buf bytes.Buffer
		if err := json.Compact(&buf, trimmed); err != nil {
			return err
		}
		*q = DSProofQuery(buf.String())
		return nil
	}
	var str string
	if err := json.Unmarshal(trimmed, &str); err != nil {
		return errors.New("expected a dspid, a txid or an outpoint object")
	}
	*q = DSProofQuery(str)
	return nil
}

// DSProofVerbosityPtr returns a pointer to a DSProofVerbosity.
func DSProofVerbosityPtr(v int) *DSProofVerbosity {
	d := DSProofVerbosity(v)
	return &d
}

// GetDSProofCmd defines the getdsproof JSON-RPC command.
type GetDSProofCmd struct {
	Query     DSProofQuery
	Verbosity *DSProofVerbosity `jsonrpcdefault:"2"`
	Recursive *bool             `jsonrpcdefault:"true"`
}

// NewGetDSProofCmd returns a new instance which can be used to issue a
// getdsproof JSON-RPC command.
func NewGetDSProofCmd(query DSProofQuery, verbosity *DSProofVerbosity, recursive *bool) *GetDSProofCmd {
	return &GetDSProofCmd{
		Query:     query,
		Verbosity: verbosity,
		Recursive: recursive,
	}
}

// GetDSProofListCmd defines the getdsprooflist JSON-RPC command.
type GetDSProofListCmd struct {
	Verbosity      *DSProofVerbosity `jsonrpcdefault:"0"`
	IncludeOrphans *bool             `jsonrpcdefault:"false"`
}

// NewGetDSProofListCmd returns a new instance which can be used to issue a
// getdsprooflist JSON-RPC command.
func NewGetDSProofListCmd(verbosity *DSProofVerbosity, includeOrphans *bool) *GetDSProofListCmd {
	return &GetDSProofListCmd{
		Verbosity:      verbosity,
		IncludeOrphans: includeOrphans,
	}
}

// GetDSProofScoreCmd defines the getdsproofscore JSON-RPC command.
type GetDSProofScoreCmd struct {
	TxID string
}

// NewGetDSProofScoreCmd returns a new instance which can be used to issue a
// getdsproofscore JSON-RPC command.
func NewGetDSProofScoreCmd(txID string) *GetDSProofScoreCmd {
	return &GetDSProofScoreCmd{
		TxID: txID,
	}
}

// GetDifficultyCmd defines the getdifficulty JSON-RPC command.
type GetDifficultyCmd struct{}

// NewGetDifficultyCmd returns a new instance which can be used to issue a
// getdifficulty JSON-RPC command.
func NewGetDifficultyCmd() *GetDifficultyCmd {
	return &GetDifficultyCmd{}
}

// GetGenerateCmd defines the getgenerate JSON-RPC command.
type GetGenerateCmd struct{}

// NewGetGenerateCmd returns a new instance which can be used to issue a
// getgenerate JSON-RPC command.
func NewGetGenerateCmd() *GetGenerateCmd {
	return &GetGenerateCmd{}
}

// GetHashesPerSecCmd defines the gethashespersec JSON-RPC command.
type GetHashesPerSecCmd struct{}

// NewGetHashesPerSecCmd returns a new instance which can be used to issue a
// gethashespersec JSON-RPC command.
func NewGetHashesPerSecCmd() *GetHashesPerSecCmd {
	return &GetHashesPerSecCmd{}
}

// GetIndexInfoCmd defines the getindexinfo JSON-RPC command.
type GetIndexInfoCmd struct {
	IndexName *string
}

// NewGetIndexInfoCmd returns a new instance which can be used to issue a
// getindexinfo JSON-RPC command.
//
// The parameters which are pointers indicate they are optional.  Passing nil
// for optional parameters will use the default value.
func NewGetIndexInfoCmd(indexName *string) *GetIndexInfoCmd {
	return &GetIndexInfoCmd{
		IndexName: indexName,
	}
}

// GetInfoCmd defines the getinfo JSON-RPC command.
type GetInfoCmd struct{}

// NewGetInfoCmd returns a new instance which can be used to issue a
// getinfo JSON-RPC command.
func NewGetInfoCmd() *GetInfoCmd {
	return &GetInfoCmd{}
}

// GetMempoolEntryCmd defines the getmempoolentry JSON-RPC command.
type GetMempoolEntryCmd struct {
	TxID string
}

// NewGetMempoolEntryCmd returns a new instance which can be used to issue a
// getmempoolentry JSON-RPC command.
func NewGetMempoolEntryCmd(txHash string) *GetMempoolEntryCmd {
	return &GetMempoolEntryCmd{
		TxID: txHash,
	}
}

// GetMempoolInfoCmd defines the getmempoolinfo JSON-RPC command.
type GetMempoolInfoCmd struct{}

// NewGetMempoolInfoCmd returns a new instance which can be used to issue a
// getmempool JSON-RPC command.
func NewGetMempoolInfoCmd() *GetMempoolInfoCmd {
	return &GetMempoolInfoCmd{}
}

// GetMiningInfoCmd defines the getmininginfo JSON-RPC command.
type GetMiningInfoCmd struct{}

// NewGetMiningInfoCmd returns a new instance which can be used to issue a
// getmininginfo JSON-RPC command.
func NewGetMiningInfoCmd() *GetMiningInfoCmd {
	return &GetMiningInfoCmd{}
}

// GetNetworkInfoCmd defines the getnetworkinfo JSON-RPC command.
type GetNetworkInfoCmd struct{}

// NewGetNetworkInfoCmd returns a new instance which can be used to issue a
// getnetworkinfo JSON-RPC command.
func NewGetNetworkInfoCmd() *GetNetworkInfoCmd {
	return &GetNetworkInfoCmd{}
}

// GetNetTotalsCmd defines the getnettotals JSON-RPC command.
type GetNetTotalsCmd struct{}

// NewGetNetTotalsCmd returns a new instance which can be used to issue a
// getnettotals JSON-RPC command.
func NewGetNetTotalsCmd() *GetNetTotalsCmd {
	return &GetNetTotalsCmd{}
}

// GetNetworkHashPSCmd defines the getnetworkhashps JSON-RPC command.
type GetNetworkHashPSCmd struct {
	Blocks *int `jsonrpcdefault:"120"`
	Height *int `jsonrpcdefault:"-1"`
}

// NewGetNetworkHashPSCmd returns a new instance which can be used to issue a
// getnetworkhashps JSON-RPC command.
//
// The parameters which are pointers indicate they are optional.  Passing nil
// for optional parameters will use the default value.
func NewGetNetworkHashPSCmd(numBlocks, height *int) *GetNetworkHashPSCmd {
	return &GetNetworkHashPSCmd{
		Blocks: numBlocks,
		Height: height,
	}
}

// GetPeerInfoCmd defines the getpeerinfo JSON-RPC command.
type GetPeerInfoCmd struct{}

// NewGetPeerInfoCmd returns a new instance which can be used to issue a getpeer
// JSON-RPC command.
func NewGetPeerInfoCmd() *GetPeerInfoCmd {
	return &GetPeerInfoCmd{}
}

// GetRawMempoolCmd defines the getmempool JSON-RPC command.
type GetRawMempoolCmd struct {
	Verbose *bool `jsonrpcdefault:"false"`
}

// NewGetRawMempoolCmd returns a new instance which can be used to issue a
// getrawmempool JSON-RPC command.
//
// The parameters which are pointers indicate they are optional.  Passing nil
// for optional parameters will use the default value.
func NewGetRawMempoolCmd(verbose *bool) *GetRawMempoolCmd {
	return &GetRawMempoolCmd{
		Verbose: verbose,
	}
}

// GetRawTransactionCmd defines the getrawtransaction JSON-RPC command.
//
// Verbose is the verbosity level of BCHN: 0 or false for the serialized
// transaction, 1 or true for a JSON object, and 2 for the JSON object with the
// outputs its inputs spend and its fee.  BlockHash, when not empty, is the only
// block the transaction is looked for in.  Patterns asks for BCHN's byte code
// patterns, which are not supported, so only false is accepted.
type GetRawTransactionCmd struct {
	Txid      string
	Verbose   *VerboseLevel `jsonrpcdefault:"0"`
	BlockHash *string
	Patterns  *bool
}

// NewGetRawTransactionCmd returns a new instance which can be used to issue a
// getrawtransaction JSON-RPC command.
//
// The parameters which are pointers indicate they are optional.  Passing nil
// for optional parameters will use the default value.
func NewGetRawTransactionCmd(txHash string, verbose *VerboseLevel, blockHash *string, patterns *bool) *GetRawTransactionCmd {
	return &GetRawTransactionCmd{
		Txid:      txHash,
		Verbose:   verbose,
		BlockHash: blockHash,
		Patterns:  patterns,
	}
}

// SHVBlockSelector is the third parameter of the getshv command: a
// non-negative block height (JSON integer) or a 64-character hex block hash
// (JSON string), kept as its JSON text so earlier parameters are checked first
// and a numeric height is distinguished from a string such as "0".
type SHVBlockSelector string

// NewSHVBlockHeight returns an SHVBlockSelector for a block height.
func NewSHVBlockHeight(height int64) SHVBlockSelector {
	return SHVBlockSelector(strconv.FormatInt(height, 10))
}

// NewSHVBlockHash returns an SHVBlockSelector for a block hash string.
func NewSHVBlockHash(hash string) SHVBlockSelector {
	raw, _ := json.Marshal(hash)
	return SHVBlockSelector(raw)
}

// MarshalJSON marshals the selector as its raw JSON number or string.
func (s SHVBlockSelector) MarshalJSON() ([]byte, error) {
	trimmed := strings.TrimSpace(string(s))
	if trimmed == "" {
		return []byte("null"), nil
	}
	if json.Valid([]byte(trimmed)) {
		return []byte(trimmed), nil
	}
	return json.Marshal(string(s))
}

// UnmarshalJSON stores the raw JSON token for validation by the RPC handler.
func (s *SHVBlockSelector) UnmarshalJSON(dat []byte) error {
	*s = SHVBlockSelector(bytes.TrimSpace(dat))
	return nil
}

// Parse decodes the selector into either a non-negative uint64 height
// (byHash=false) or a 64-character hex block hash (byHash=true).  It returns
// ok=false for any other JSON value, including negative integers, floats,
// booleans, null and strings that are not 64 hex digits.
func (s SHVBlockSelector) Parse() (height uint64, hash *chainhash.Hash, byHash, ok bool) {
	raw := strings.TrimSpace(string(s))
	if raw == "" {
		return 0, nil, false, false
	}
	if raw[0] == '"' {
		var str string
		if err := json.Unmarshal([]byte(raw), &str); err != nil ||
			len(str) != chainhash.MaxHashStringSize {

			return 0, nil, true, false
		}
		h, err := chainhash.NewHashFromStr(str)
		if err != nil {
			return 0, nil, true, false
		}
		return 0, h, true, true
	}
	if len(raw) > 1 && raw[0] == '0' {
		return 0, nil, false, false
	}
	for i := range len(raw) {
		if raw[i] < '0' || raw[i] > '9' {
			return 0, nil, false, false
		}
	}
	val, err := strconv.ParseUint(raw, 10, 64)
	if err != nil {
		return 0, nil, false, false
	}
	return val, nil, false, true
}

// GetSHVCmd defines the getshv JSON-RPC command, which returns the proof of
// CHIP-2026-02, Simplified Header Verification, that the main chain's block
// selected by BlockHeightOrHash is in the commitment at CommitmentHeight.
// Type is "root" for a proof to the commitment's root and "peak" for one to
// the peak of the block's mountain.
type GetSHVCmd struct {
	Type              string
	CommitmentHeight  int64
	BlockHeightOrHash SHVBlockSelector `jsonrpcusage:"blockheightorhash"`
}

// NewGetSHVCmd returns a new instance which can be used to issue a getshv
// JSON-RPC command by block height.
func NewGetSHVCmd(proofType string, commitmentHeight, blockHeight int64) *GetSHVCmd {
	return &GetSHVCmd{
		Type:              proofType,
		CommitmentHeight:  commitmentHeight,
		BlockHeightOrHash: NewSHVBlockHeight(blockHeight),
	}
}

// NewGetSHVByHashCmd returns a new instance which can be used to issue a
// getshv JSON-RPC command by block hash.
func NewGetSHVByHashCmd(proofType string, commitmentHeight int64, blockHash string) *GetSHVCmd {
	return &GetSHVCmd{
		Type:              proofType,
		CommitmentHeight:  commitmentHeight,
		BlockHeightOrHash: NewSHVBlockHash(blockHash),
	}
}

// GetTxOutCmd defines the gettxout JSON-RPC command.
type GetTxOutCmd struct {
	Txid           string
	Vout           uint32
	IncludeMempool *bool `jsonrpcdefault:"true"`
}

// NewGetTxOutCmd returns a new instance which can be used to issue a gettxout
// JSON-RPC command.
//
// The parameters which are pointers indicate they are optional.  Passing nil
// for optional parameters will use the default value.
func NewGetTxOutCmd(txHash string, vout uint32, includeMempool *bool) *GetTxOutCmd {
	return &GetTxOutCmd{
		Txid:           txHash,
		Vout:           vout,
		IncludeMempool: includeMempool,
	}
}

// GetTxOutProofCmd defines the gettxoutproof JSON-RPC command.
type GetTxOutProofCmd struct {
	TxIDs     []string
	BlockHash *string
}

// NewGetTxOutProofCmd returns a new instance which can be used to issue a
// gettxoutproof JSON-RPC command.
//
// The parameters which are pointers indicate they are optional.  Passing nil
// for optional parameters will use the default value.
func NewGetTxOutProofCmd(txIDs []string, blockHash *string) *GetTxOutProofCmd {
	return &GetTxOutProofCmd{
		TxIDs:     txIDs,
		BlockHash: blockHash,
	}
}

// GetTxOutSetInfoCmd defines the gettxoutsetinfo JSON-RPC command.
type GetTxOutSetInfoCmd struct{}

// NewGetTxOutSetInfoCmd returns a new instance which can be used to issue a
// gettxoutsetinfo JSON-RPC command.
func NewGetTxOutSetInfoCmd() *GetTxOutSetInfoCmd {
	return &GetTxOutSetInfoCmd{}
}

// ScantxoutsetScanObject defines one scan object of the scantxoutset command.
// It is given to the server as a string descriptor or as an object with a
// "desc" member and an optional "range" member.
type ScantxoutsetScanObject struct {
	Desc  string `json:"desc"`
	Range *int   `json:"range,omitempty"`
}

// UnmarshalJSON accepts either a descriptor string or an object with "desc"
// and "range" members, as BCHN's scantxoutset does.
func (o *ScantxoutsetScanObject) UnmarshalJSON(b []byte) error {
	trimmed := bytes.TrimSpace(b)
	if len(trimmed) > 0 && trimmed[0] == '"' {
		return json.Unmarshal(trimmed, &o.Desc)
	}
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return errors.New("scan object needs to be either a string or an object")
	}

	var obj struct {
		Desc  *string `json:"desc"`
		Range *int    `json:"range"`
	}
	if err := json.Unmarshal(trimmed, &obj); err != nil {
		return err
	}
	if obj.Desc == nil {
		return errors.New("descriptor needs to be provided in scan object")
	}
	o.Desc = *obj.Desc
	o.Range = obj.Range
	return nil
}

// MarshalJSON writes the object form when a range is set and the descriptor
// string otherwise.
func (o ScantxoutsetScanObject) MarshalJSON() ([]byte, error) {
	if o.Range == nil {
		return json.Marshal(o.Desc)
	}
	return json.Marshal(struct {
		Desc  string `json:"desc"`
		Range *int   `json:"range"`
	}{o.Desc, o.Range})
}

// ScantxoutsetCmd defines the scantxoutset JSON-RPC command.
type ScantxoutsetCmd struct {
	Action      string
	ScanObjects *[]ScantxoutsetScanObject
}

// NewScantxoutsetCmd returns a new instance which can be used to issue a
// scantxoutset JSON-RPC command.
func NewScantxoutsetCmd(action string, scanObjects []ScantxoutsetScanObject) *ScantxoutsetCmd {
	cmd := &ScantxoutsetCmd{Action: action}
	if scanObjects != nil {
		cmd.ScanObjects = &scanObjects
	}
	return cmd
}

// GetWorkCmd defines the getwork JSON-RPC command.
type GetWorkCmd struct {
	Data *string
}

// NewGetWorkCmd returns a new instance which can be used to issue a getwork
// JSON-RPC command.
//
// The parameters which are pointers indicate they are optional.  Passing nil
// for optional parameters will use the default value.
func NewGetWorkCmd(data *string) *GetWorkCmd {
	return &GetWorkCmd{
		Data: data,
	}
}

// HelpCmd defines the help JSON-RPC command.
type HelpCmd struct {
	Command *string
}

// NewHelpCmd returns a new instance which can be used to issue a help JSON-RPC
// command.
//
// The parameters which are pointers indicate they are optional.  Passing nil
// for optional parameters will use the default value.
func NewHelpCmd(command *string) *HelpCmd {
	return &HelpCmd{
		Command: command,
	}
}

// InvalidateBlockCmd defines the invalidateblock JSON-RPC command.
type InvalidateBlockCmd struct {
	BlockHash string
}

// NewInvalidateBlockCmd returns a new instance which can be used to issue a
// invalidateblock JSON-RPC command.
func NewInvalidateBlockCmd(blockHash string) *InvalidateBlockCmd {
	return &InvalidateBlockCmd{
		BlockHash: blockHash,
	}
}

// ParkBlockCmd defines the parkblock JSON-RPC command.
type ParkBlockCmd struct {
	BlockHash string
}

// NewParkBlockCmd returns a new instance which can be used to issue a
// parkblock JSON-RPC command.
func NewParkBlockCmd(blockHash string) *ParkBlockCmd {
	return &ParkBlockCmd{
		BlockHash: blockHash,
	}
}

// UnparkBlockCmd defines the unparkblock JSON-RPC command.
type UnparkBlockCmd struct {
	BlockHash string
}

// NewUnparkBlockCmd returns a new instance which can be used to issue an
// unparkblock JSON-RPC command.
func NewUnparkBlockCmd(blockHash string) *UnparkBlockCmd {
	return &UnparkBlockCmd{
		BlockHash: blockHash,
	}
}

// PingCmd defines the ping JSON-RPC command.
type PingCmd struct{}

// NewPingCmd returns a new instance which can be used to issue a ping JSON-RPC
// command.
func NewPingCmd() *PingCmd {
	return &PingCmd{}
}

// PreciousBlockCmd defines the preciousblock JSON-RPC command.
type PreciousBlockCmd struct {
	BlockHash string
}

// NewPreciousBlockCmd returns a new instance which can be used to issue a
// preciousblock JSON-RPC command.
func NewPreciousBlockCmd(blockHash string) *PreciousBlockCmd {
	return &PreciousBlockCmd{
		BlockHash: blockHash,
	}
}

// ReconsiderBlockCmd defines the reconsiderblock JSON-RPC command.
type ReconsiderBlockCmd struct {
	BlockHash string
}

// NewReconsiderBlockCmd returns a new instance which can be used to issue a
// reconsiderblock JSON-RPC command.
func NewReconsiderBlockCmd(blockHash string) *ReconsiderBlockCmd {
	return &ReconsiderBlockCmd{
		BlockHash: blockHash,
	}
}

// SearchRawTransactionsCmd defines the searchrawtransactions JSON-RPC command.
type SearchRawTransactionsCmd struct {
	Address     string
	Verbose     *VerboseLevel `jsonrpcdefault:"1"`
	Skip        *int          `jsonrpcdefault:"0"`
	Count       *int          `jsonrpcdefault:"100"`
	VinExtra    *int          `jsonrpcdefault:"0"`
	Reverse     *bool         `jsonrpcdefault:"false"`
	FilterAddrs *[]string
}

// NewSearchRawTransactionsCmd returns a new instance which can be used to issue a
// sendrawtransaction JSON-RPC command.
//
// The parameters which are pointers indicate they are optional.  Passing nil
// for optional parameters will use the default value.
func NewSearchRawTransactionsCmd(address string, verbose *VerboseLevel, skip, count *int, vinExtra *int, reverse *bool, filterAddrs *[]string) *SearchRawTransactionsCmd {
	return &SearchRawTransactionsCmd{
		Address:     address,
		Verbose:     verbose,
		Skip:        skip,
		Count:       count,
		VinExtra:    vinExtra,
		Reverse:     reverse,
		FilterAddrs: filterAddrs,
	}
}

// SendRawTransactionCmd defines the sendrawtransaction JSON-RPC command.
type SendRawTransactionCmd struct {
	HexTx         string
	AllowHighFees *bool `jsonrpcdefault:"false"`
}

// NewSendRawTransactionCmd returns a new instance which can be used to issue a
// sendrawtransaction JSON-RPC command.
//
// The parameters which are pointers indicate they are optional.  Passing nil
// for optional parameters will use the default value.
func NewSendRawTransactionCmd(hexTx string, allowHighFees *bool) *SendRawTransactionCmd {
	return &SendRawTransactionCmd{
		HexTx:         hexTx,
		AllowHighFees: allowHighFees,
	}
}

// SetGenerateCmd defines the setgenerate JSON-RPC command.
type SetGenerateCmd struct {
	Generate     bool
	GenProcLimit *int `jsonrpcdefault:"-1"`
}

// NewSetGenerateCmd returns a new instance which can be used to issue a
// setgenerate JSON-RPC command.
//
// The parameters which are pointers indicate they are optional.  Passing nil
// for optional parameters will use the default value.
func NewSetGenerateCmd(generate bool, genProcLimit *int) *SetGenerateCmd {
	return &SetGenerateCmd{
		Generate:     generate,
		GenProcLimit: genProcLimit,
	}
}

// StopCmd defines the stop JSON-RPC command.
type StopCmd struct{}

// NewStopCmd returns a new instance which can be used to issue a stop JSON-RPC
// command.
func NewStopCmd() *StopCmd {
	return &StopCmd{}
}

// SubmitBlockOptions represents the optional options struct provided with a
// SubmitBlockCmd command.
type SubmitBlockOptions struct {
	// must be provided if server provided a workid with template.
	WorkID string `json:"workid,omitempty"`
}

// SubmitBlockCmd defines the submitblock JSON-RPC command.
type SubmitBlockCmd struct {
	HexBlock string
	Options  *SubmitBlockOptions
}

// NewSubmitBlockCmd returns a new instance which can be used to issue a
// submitblock JSON-RPC command.
//
// The parameters which are pointers indicate they are optional.  Passing nil
// for optional parameters will use the default value.
func NewSubmitBlockCmd(hexBlock string, options *SubmitBlockOptions) *SubmitBlockCmd {
	return &SubmitBlockCmd{
		HexBlock: hexBlock,
		Options:  options,
	}
}

// TestMempoolAcceptCmd defines the testmempoolaccept JSON-RPC command.
type TestMempoolAcceptCmd struct {
	RawTxs        []string
	AllowHighFees *bool `jsonrpcdefault:"false"`
}

// NewTestMempoolAcceptCmd returns a new instance which can be used to issue a
// testmempoolaccept JSON-RPC command.
//
// The parameters which are pointers indicate they are optional.  Passing nil
// for optional parameters will use the default value.
func NewTestMempoolAcceptCmd(rawTxs []string, allowHighFees *bool) *TestMempoolAcceptCmd {
	return &TestMempoolAcceptCmd{
		RawTxs:        rawTxs,
		AllowHighFees: allowHighFees,
	}
}

// UptimeCmd defines the uptime JSON-RPC command.
type UptimeCmd struct{}

// NewUptimeCmd returns a new instance which can be used to issue an uptime JSON-RPC command.
func NewUptimeCmd() *UptimeCmd {
	return &UptimeCmd{}
}

// ValidateAddressCmd defines the validateaddress JSON-RPC command.
type ValidateAddressCmd struct {
	Address string
}

// NewValidateAddressCmd returns a new instance which can be used to issue a
// validateaddress JSON-RPC command.
func NewValidateAddressCmd(address string) *ValidateAddressCmd {
	return &ValidateAddressCmd{
		Address: address,
	}
}

// VerifyChainCmd defines the verifychain JSON-RPC command.
type VerifyChainCmd struct {
	CheckLevel *int32 `jsonrpcdefault:"3"`
	CheckDepth *int32 `jsonrpcdefault:"288"` // 0 = all
}

// NewVerifyChainCmd returns a new instance which can be used to issue a
// verifychain JSON-RPC command.
//
// The parameters which are pointers indicate they are optional.  Passing nil
// for optional parameters will use the default value.
func NewVerifyChainCmd(checkLevel, checkDepth *int32) *VerifyChainCmd {
	return &VerifyChainCmd{
		CheckLevel: checkLevel,
		CheckDepth: checkDepth,
	}
}

// VerifyMessageCmd defines the verifymessage JSON-RPC command.
type VerifyMessageCmd struct {
	Address   string
	Signature string
	Message   string
}

// NewVerifyMessageCmd returns a new instance which can be used to issue a
// verifymessage JSON-RPC command.
func NewVerifyMessageCmd(address, signature, message string) *VerifyMessageCmd {
	return &VerifyMessageCmd{
		Address:   address,
		Signature: signature,
		Message:   message,
	}
}

// VerifyTxOutProofCmd defines the verifytxoutproof JSON-RPC command.
type VerifyTxOutProofCmd struct {
	Proof string
}

// NewVerifyTxOutProofCmd returns a new instance which can be used to issue a
// verifytxoutproof JSON-RPC command.
func NewVerifyTxOutProofCmd(proof string) *VerifyTxOutProofCmd {
	return &VerifyTxOutProofCmd{
		Proof: proof,
	}
}

func init() {
	// No special flags for commands in this file.
	flags := UsageFlag(0)

	MustRegisterCmd("addnode", (*AddNodeCmd)(nil), flags)
	MustRegisterCmd("clearbanned", (*ClearBannedCmd)(nil), flags)
	MustRegisterCmd("listbanned", (*ListBannedCmd)(nil), flags)
	MustRegisterCmd("listbcmridentities", (*ListBcmrIdentitiesCmd)(nil), flags)
	MustRegisterCmd("setban", (*SetBanCmd)(nil), flags)
	MustRegisterCmd("createrawtransaction", (*CreateRawTransactionCmd)(nil), flags)
	MustRegisterCmd("decoderawtransaction", (*DecodeRawTransactionCmd)(nil), flags)
	MustRegisterCmd("decodescript", (*DecodeScriptCmd)(nil), flags)
	MustRegisterCmd("finalizeblock", (*FinalizeBlockCmd)(nil), flags)
	MustRegisterCmd("getaddednodeinfo", (*GetAddedNodeInfoCmd)(nil), flags)
	MustRegisterCmd("getbcmridentity", (*GetBcmrIdentityCmd)(nil), flags)
	MustRegisterCmd("getbestblockhash", (*GetBestBlockHashCmd)(nil), flags)
	MustRegisterCmd("getblock", (*GetBlockCmd)(nil), flags)
	MustRegisterCmd("getblockchaininfo", (*GetBlockChainInfoCmd)(nil), flags)
	MustRegisterCmd("getblockcount", (*GetBlockCountCmd)(nil), flags)
	MustRegisterCmd("getblockhash", (*GetBlockHashCmd)(nil), flags)
	MustRegisterCmd("getblockheader", (*GetBlockHeaderCmd)(nil), flags)
	MustRegisterCmd("getblockstats", (*GetBlockStatsCmd)(nil), flags)
	MustRegisterCmd("getblocktemplate", (*GetBlockTemplateCmd)(nil), flags)
	MustRegisterCmd("getcfilter", (*GetCFilterCmd)(nil), flags)
	MustRegisterCmd("getcfilterheader", (*GetCFilterHeaderCmd)(nil), flags)
	MustRegisterCmd("getchaintips", (*GetChainTipsCmd)(nil), flags)
	MustRegisterCmd("getconnectioncount", (*GetConnectionCountCmd)(nil), flags)
	MustRegisterCmd("getdifficulty", (*GetDifficultyCmd)(nil), flags)
	MustRegisterCmd("getdsproof", (*GetDSProofCmd)(nil), flags)
	MustRegisterCmd("getdsprooflist", (*GetDSProofListCmd)(nil), flags)
	MustRegisterCmd("getdsproofscore", (*GetDSProofScoreCmd)(nil), flags)
	MustRegisterCmd("getfinalizedblockhash", (*GetFinalizedBlockHashCmd)(nil), flags)
	MustRegisterCmd("getgenerate", (*GetGenerateCmd)(nil), flags)
	MustRegisterCmd("gethashespersec", (*GetHashesPerSecCmd)(nil), flags)
	MustRegisterCmd("getindexinfo", (*GetIndexInfoCmd)(nil), flags)
	MustRegisterCmd("getinfo", (*GetInfoCmd)(nil), flags)
	MustRegisterCmd("getmempoolentry", (*GetMempoolEntryCmd)(nil), flags)
	MustRegisterCmd("getmempoolinfo", (*GetMempoolInfoCmd)(nil), flags)
	MustRegisterCmd("getmininginfo", (*GetMiningInfoCmd)(nil), flags)
	MustRegisterCmd("getnetworkinfo", (*GetNetworkInfoCmd)(nil), flags)
	MustRegisterCmd("getnettotals", (*GetNetTotalsCmd)(nil), flags)
	MustRegisterCmd("getnetworkhashps", (*GetNetworkHashPSCmd)(nil), flags)
	MustRegisterCmd("getpeerinfo", (*GetPeerInfoCmd)(nil), flags)
	MustRegisterCmd("getrawmempool", (*GetRawMempoolCmd)(nil), flags)
	MustRegisterCmd("getrawtransaction", (*GetRawTransactionCmd)(nil), flags)
	MustRegisterCmd("getshv", (*GetSHVCmd)(nil), flags)
	MustRegisterCmd("gettxout", (*GetTxOutCmd)(nil), flags)
	MustRegisterCmd("gettxoutproof", (*GetTxOutProofCmd)(nil), flags)
	MustRegisterCmd("gettxoutsetinfo", (*GetTxOutSetInfoCmd)(nil), flags)
	MustRegisterCmd("getwork", (*GetWorkCmd)(nil), flags)
	MustRegisterCmd("help", (*HelpCmd)(nil), flags)
	MustRegisterCmd("invalidateblock", (*InvalidateBlockCmd)(nil), flags)
	MustRegisterCmd("parkblock", (*ParkBlockCmd)(nil), flags)
	MustRegisterCmd("ping", (*PingCmd)(nil), flags)
	MustRegisterCmd("preciousblock", (*PreciousBlockCmd)(nil), flags)
	MustRegisterCmd("reconsiderblock", (*ReconsiderBlockCmd)(nil), flags)
	MustRegisterCmd("scantxoutset", (*ScantxoutsetCmd)(nil), flags)
	MustRegisterCmd("searchrawtransactions", (*SearchRawTransactionsCmd)(nil), flags)
	MustRegisterCmd("sendrawtransaction", (*SendRawTransactionCmd)(nil), flags)
	MustRegisterCmd("setgenerate", (*SetGenerateCmd)(nil), flags)
	MustRegisterCmd("stop", (*StopCmd)(nil), flags)
	MustRegisterCmd("submitblock", (*SubmitBlockCmd)(nil), flags)
	MustRegisterCmd("testmempoolaccept", (*TestMempoolAcceptCmd)(nil), flags)
	MustRegisterCmd("unparkblock", (*UnparkBlockCmd)(nil), flags)
	MustRegisterCmd("uptime", (*UptimeCmd)(nil), flags)
	MustRegisterCmd("validateaddress", (*ValidateAddressCmd)(nil), flags)
	MustRegisterCmd("verifychain", (*VerifyChainCmd)(nil), flags)
	MustRegisterCmd("verifymessage", (*VerifyMessageCmd)(nil), flags)
	MustRegisterCmd("verifytxoutproof", (*VerifyTxOutProofCmd)(nil), flags)
}
