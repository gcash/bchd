// Copyright (c) 2014-2017 The btcsuite developers
// Use of this source code is governed by an ISC
// license that can be found in the LICENSE file.

package btcjson

import "encoding/json"

// GetBlockHeaderVerboseResult models the data from the getblockheader command when
// the verbose flag is set.  When the verbose flag is not set, getblockheader
// returns a hex-encoded string.
type GetBlockHeaderVerboseResult struct {
	Hash               string  `json:"hash"`
	Confirmations      int64   `json:"confirmations"`
	ConfirmationsTicks int64   `json:"confirmations_ticks"`
	Height             int32   `json:"height"`
	Ticks              int64   `json:"ticks"`
	Version            int32   `json:"version"`
	VersionHex         string  `json:"versionHex"`
	MerkleRoot         string  `json:"merkleroot"`
	Time               int64   `json:"time"`
	MedianTime         int64   `json:"mediantime"`
	Nonce              uint64  `json:"nonce"`
	Bits               string  `json:"bits"`
	Difficulty         float64 `json:"difficulty"`
	ChainWork          string  `json:"chainwork"`
	NTx                uint64  `json:"nTx"`
	TargetTime         int64   `json:"target_time"`
	NextTargetTime     int64   `json:"next_target_time"`
	PreviousHash       string  `json:"previousblockhash,omitempty"`
	NextHash           string  `json:"nextblockhash,omitempty"`
	SHVRoot            string  `json:"shvroot,omitempty"`
}

// GetBlockVerboseResult models the data from the getblock command when the
// verbose flag is set to 1.  When the verbose flag is set to 0, getblock returns a
// hex-encoded string. When the verbose flag is set to 1, getblock returns an object
// whose tx field is an array of transaction hashes. When the verbose flag is set to 2,
// getblock returns an object whose tx field is an array of raw transactions.
// Use GetBlockVerboseTxResult to unmarshal data received from passing verbose=2 to getblock.
type GetBlockVerboseResult struct {
	Hash               string        `json:"hash"`
	Confirmations      int64         `json:"confirmations"`
	ConfirmationsTicks int64         `json:"confirmations_ticks"`
	StrippedSize       int32         `json:"strippedsize"`
	Size               int32         `json:"size"`
	Height             int64         `json:"height"`
	Ticks              int64         `json:"ticks"`
	Version            int32         `json:"version"`
	VersionHex         string        `json:"versionHex"`
	MerkleRoot         string        `json:"merkleroot"`
	Tx                 []string      `json:"tx,omitempty"`
	RawTx              []TxRawResult `json:"rawtx,omitempty"` // Note: this field is always empty when verbose != 2.
	Time               int64         `json:"time"`
	MedianTime         int64         `json:"mediantime"`
	Nonce              uint32        `json:"nonce"`
	Bits               string        `json:"bits"`
	Difficulty         float64       `json:"difficulty"`
	ChainWork          string        `json:"chainwork"`
	NTx                uint64        `json:"nTx"`
	TargetTime         int64         `json:"target_time"`
	NextTargetTime     int64         `json:"next_target_time"`
	PreviousHash       string        `json:"previousblockhash"`
	NextHash           string        `json:"nextblockhash,omitempty"`
	SHVRoot            string        `json:"shvroot,omitempty"`
}

// GetBlockVerboseTxResult models the data from the getblock command when the
// verbose flag is set to 2.  When the verbose flag is set to 0, getblock returns a
// hex-encoded string. When the verbose flag is set to 1, getblock returns an object
// whose tx field is an array of transaction hashes. When the verbose flag is set to 2,
// getblock returns an object whose tx field is an array of raw transactions.
// Use GetBlockVerboseResult to unmarshal data received from passing verbose=1 to getblock.
// Verbosity 3 also returns this structure, with prevouts and fees.
type GetBlockVerboseTxResult struct {
	Hash               string        `json:"hash"`
	Confirmations      int64         `json:"confirmations"`
	ConfirmationsTicks int64         `json:"confirmations_ticks"`
	StrippedSize       int32         `json:"strippedsize"`
	Size               int32         `json:"size"`
	Height             int64         `json:"height"`
	Ticks              int64         `json:"ticks"`
	Version            int32         `json:"version"`
	VersionHex         string        `json:"versionHex"`
	MerkleRoot         string        `json:"merkleroot"`
	Tx                 []TxRawResult `json:"tx,omitempty"`
	Time               int64         `json:"time"`
	MedianTime         int64         `json:"mediantime"`
	Nonce              uint32        `json:"nonce"`
	Bits               string        `json:"bits"`
	Difficulty         float64       `json:"difficulty"`
	ChainWork          string        `json:"chainwork"`
	NTx                uint64        `json:"nTx"`
	TargetTime         int64         `json:"target_time"`
	NextTargetTime     int64         `json:"next_target_time"`
	PreviousHash       string        `json:"previousblockhash"`
	NextHash           string        `json:"nextblockhash,omitempty"`
	SHVRoot            string        `json:"shvroot,omitempty"`
}

// GetBlockStatsResult models the data from the getblockstats command when no
// statistics are selected.  Amounts are in BCH and fee rates in BCH per byte,
// as in Bitcoin Cash Node.  With statistics selected, the command returns an
// object of only those.
type GetBlockStatsResult struct {
	AvgFee             float64   `json:"avgfee"`
	AvgFeeRate         float64   `json:"avgfeerate"`
	AvgTxSize          int64     `json:"avgtxsize"`
	BlockHash          string    `json:"blockhash"`
	FeeRatePercentiles []float64 `json:"feerate_percentiles"`
	Height             int64     `json:"height"`
	Ticks              int64     `json:"ticks"`
	Ins                int64     `json:"ins"`
	MaxFee             float64   `json:"maxfee"`
	MaxFeeRate         float64   `json:"maxfeerate"`
	MaxTxSize          int64     `json:"maxtxsize"`
	MedianFee          float64   `json:"medianfee"`
	MedianTime         int64     `json:"mediantime"`
	MedianTxSize       int64     `json:"mediantxsize"`
	MinFee             float64   `json:"minfee"`
	MinFeeRate         float64   `json:"minfeerate"`
	MinTxSize          int64     `json:"mintxsize"`
	Outs               int64     `json:"outs"`
	Subsidy            float64   `json:"subsidy"`
	Time               int64     `json:"time"`
	TargetTime         int64     `json:"target_time"`
	NextTargetTime     int64     `json:"next_target_time"`
	TotalOut           float64   `json:"total_out"`
	TotalSize          int64     `json:"total_size"`
	TotalFee           float64   `json:"totalfee"`
	Txs                int64     `json:"txs"`
	UTXOIncrease       int64     `json:"utxo_increase"`
	UTXOSizeIncrease   int64     `json:"utxo_size_inc"`
}

// AddMultisigAddressResult models the data returned from the addmultisigaddress
// command.
type AddMultisigAddressResult struct {
	Address      string `json:"address"`
	RedeemScript string `json:"redeemScript"`
}

// CreateMultiSigResult models the data returned from the createmultisig
// command.
type CreateMultiSigResult struct {
	Address      string `json:"address"`
	RedeemScript string `json:"redeemScript"`
}

// DecodeScriptResult models the data returned from the decodescript command.
type DecodeScriptResult struct {
	Asm       string   `json:"asm"`
	ReqSigs   int32    `json:"reqSigs,omitempty"`
	Type      string   `json:"type"`
	Addresses []string `json:"addresses,omitempty"`
	P2sh      string   `json:"p2sh,omitempty"`
	P2sh32    string   `json:"p2sh_32,omitempty"`
}

// GetAddedNodeInfoResultAddr models the data of the addresses portion of the
// getaddednodeinfo command.
type GetAddedNodeInfoResultAddr struct {
	Address   string `json:"address"`
	Connected string `json:"connected"`
}

// GetAddedNodeInfoResult models the data from the getaddednodeinfo command.
type GetAddedNodeInfoResult struct {
	AddedNode string                        `json:"addednode"`
	Connected *bool                         `json:"connected,omitempty"`
	Addresses *[]GetAddedNodeInfoResultAddr `json:"addresses,omitempty"`
}

// SoftForkDescription describes the current state of a soft-fork which was
// deployed using a super-majority block signalling.
type SoftForkDescription struct {
	ID      string `json:"id"`
	Version uint32 `json:"version"`
	Reject  struct {
		Status bool `json:"status"`
	} `json:"reject"`
}

// Bip9SoftForkDescription describes the current state of a defined BIP0009
// version bits soft-fork.
type Bip9SoftForkDescription struct {
	Status    string `json:"status"`
	Bit       uint8  `json:"bit"`
	StartTime int64  `json:"startTime"`
	Timeout   int64  `json:"timeout"`
	Since     int32  `json:"since"`
}

// GetBlockChainInfoResult models the data returned from the getblockchaininfo
// command.
type GetBlockChainInfoResult struct {
	Chain                string                              `json:"chain"`
	Blocks               int32                               `json:"blocks"`
	BlocksTicks          int64                               `json:"blocks_ticks"`
	Headers              int32                               `json:"headers"`
	HeadersTicks         int64                               `json:"headers_ticks"`
	BestBlockHash        string                              `json:"bestblockhash"`
	Difficulty           float64                             `json:"difficulty"`
	TargetTime           int64                               `json:"target_time"`
	NextTargetTime       int64                               `json:"next_target_time"`
	MedianTime           int64                               `json:"mediantime"`
	VerificationProgress float64                             `json:"verificationprogress"`
	InitialBlockDownload bool                                `json:"initialblockdownload"`
	ChainWork            string                              `json:"chainwork,omitempty"`
	SyncHeight           uint64                              `json:"syncheight,omitempty"`
	Pruned               bool                                `json:"pruned"`
	PruneHeight          int32                               `json:"pruneheight,omitempty"`
	AutomaticPruning     *bool                               `json:"automatic_pruning,omitempty"`
	SoftForks            []*SoftForkDescription              `json:"softforks"`
	Bip9SoftForks        map[string]*Bip9SoftForkDescription `json:"bip9_softforks"`
	UpgradeStatus        *UpgradeStatus                      `json:"upgrade_status,omitempty"`
}

// UpgradeStatus models the upgrade_status field of the getblockchaininfo
// command, which describes the next scheduled network upgrade.  The block
// fields are null until the upgrade has activated on the main chain.
type UpgradeStatus struct {
	Name                      string  `json:"name"`
	MempoolActivated          bool    `json:"mempool_activated"`
	MempoolActivationMTP      uint64  `json:"mempool_activation_mtp"`
	BlockPreActivationHeight  *int32  `json:"block_preactivation_height"`
	BlockPreActivationHash    *string `json:"block_preactivation_hash"`
	BlockPostActivationHeight *int32  `json:"block_postactivation_height"`
	BlockPostActivationHash   *string `json:"block_postactivation_hash"`

	// SoftwareExpirationTime is when the build of the node expires, in unix
	// seconds, or null when it doesn't, as BCHD's never does.
	SoftwareExpirationTime *int64 `json:"software_expiration_time"`
}

// GetChainTipsResult models each tip of the block tree the getchaintips
// command returns.
type GetChainTipsResult struct {
	Height         int32  `json:"height"`
	Ticks          int64  `json:"ticks"`
	Hash           string `json:"hash"`
	BranchLen      int32  `json:"branchlen"`
	BranchLenTicks int64  `json:"branchlen_ticks"`
	Status         string `json:"status"`
}

// GetBlockTemplateResultTx models the transactions field of the
// getblocktemplate command.
type GetBlockTemplateResultTx struct {
	Data      string  `json:"data"`
	TxID      string  `json:"txid"`
	Hash      string  `json:"hash"`
	Depends   []int64 `json:"depends"`
	Fee       int64   `json:"fee"`
	SigOps    int64   `json:"sigops"` // The sigchecks, under BCHN's name
	SigChecks int64   `json:"sigchecks"`
	Size      int64   `json:"size"`
}

// GetBlockTemplateResultAux models the coinbaseaux field of the
// getblocktemplate command.
type GetBlockTemplateResultAux struct {
	Flags string `json:"flags"`
}

// GetBlockTemplateResult models the data returned from the getblocktemplate
// command.
type GetBlockTemplateResult struct {
	// Base fields from BIP 0022.  CoinbaseAux is optional.  One of
	// CoinbaseTxn or CoinbaseValue must be specified, but not both.
	Bits          string                     `json:"bits"`
	CurTime       int64                      `json:"curtime"`
	Height        int64                      `json:"height"`
	Ticks         int64                      `json:"ticks"`
	TargetTime    int64                      `json:"target_time"`
	PreviousHash  string                     `json:"previousblockhash"`
	SigOpLimit    int64                      `json:"sigoplimit,omitempty"` // The sigchecks limit, under BCHN's name
	SizeLimit     int64                      `json:"sizelimit,omitempty"`
	SigCheckLimit int64                      `json:"sigchecklimit,omitempty"`
	SigCheckTotal int64                      `json:"sigchecktotal,omitempty"`
	Transactions  []GetBlockTemplateResultTx `json:"transactions"`
	Version       int32                      `json:"version"`
	CoinbaseAux   *GetBlockTemplateResultAux `json:"coinbaseaux,omitempty"`
	CoinbaseTxn   *GetBlockTemplateResultTx  `json:"coinbasetxn,omitempty"`
	CoinbaseValue *int64                     `json:"coinbasevalue,omitempty"`
	WorkID        string                     `json:"workid,omitempty"`

	// Optional long polling from BIP 0022.
	LongPollID  string `json:"longpollid,omitempty"`
	LongPollURI string `json:"longpolluri,omitempty"`
	SubmitOld   *bool  `json:"submitold,omitempty"`

	// Basic pool extension from BIP 0023.
	Target  string `json:"target,omitempty"`
	Expires int64  `json:"expires,omitempty"`

	// Mutations from BIP 0023.
	MaxTime    int64    `json:"maxtime,omitempty"`
	MinTime    int64    `json:"mintime,omitempty"`
	Mutable    []string `json:"mutable,omitempty"`
	NonceRange string   `json:"noncerange,omitempty"`

	// Block proposal from BIP 0023.
	Capabilities  []string `json:"capabilities,omitempty"`
	RejectReasion string   `json:"reject-reason,omitempty"`
}

// MempoolFeesResult models the fees of a mempool entry, as BCHN gives them.
type MempoolFeesResult struct {
	Base     float64 `json:"base"`
	Modified float64 `json:"modified"`
}

// GetMempoolEntryResult models the data returned from the getmempoolentry
// command, as rpcclient reads it from nodes that each give some of these
// fields.  bchd gives a GetRawMempoolVerboseResult.
type GetMempoolEntryResult struct {
	Fees             MempoolFeesResult `json:"fees"`
	Size             int32             `json:"size"`
	Fee              float64           `json:"fee"`
	ModifiedFee      float64           `json:"modifiedfee"`
	Time             int64             `json:"time"`
	Height           int64             `json:"height"`
	StartingPriority float64           `json:"startingpriority"`
	CurrentPriority  float64           `json:"currentpriority"`
	DescendantCount  int64             `json:"descendantcount"`
	DescendantSize   int64             `json:"descendantsize"`
	DescendantFees   float64           `json:"descendantfees"`
	AncestorCount    int64             `json:"ancestorcount"`
	AncestorSize     int64             `json:"ancestorsize"`
	AncestorFees     float64           `json:"ancestorfees"`
	Depends          []string          `json:"depends"`
	SpentBy          []string          `json:"spentby"`
}

// DSProofOutPoint models the outpoint of a double spend proof.
type DSProofOutPoint struct {
	TxID string `json:"txid"`
	Vout uint32 `json:"vout"`
}

// DSProofPushData models the data a double spend proof spender pushed.
type DSProofPushData struct {
	Asm string `json:"asm"`
	Hex string `json:"hex"`
}

// DSProofSpender models one of the two spenders of a double spend proof.
type DSProofSpender struct {
	TxVersion       uint32          `json:"txversion"`
	Sequence        uint32          `json:"sequence"`
	LockTime        uint32          `json:"locktime"`
	HashPrevOutputs string          `json:"hashprevoutputs"`
	HashSequence    string          `json:"hashsequence"`
	HashOutputs     string          `json:"hashoutputs"`
	PushData        DSProofPushData `json:"pushdata"`
}

// GetDSProofResult models a double spend proof returned by the getdsproof
// and getdsprooflist commands.  Which fields are set depends on the
// verbosity.  TxID is null for orphan proofs.
type GetDSProofResult struct {
	Hex         string           `json:"hex,omitempty"`
	DSPID       string           `json:"dspid,omitempty"`
	TxID        *string          `json:"txid"`
	OutPoint    *DSProofOutPoint `json:"outpoint,omitempty"`
	Path        []string         `json:"path,omitempty"`
	Descendants []string         `json:"descendants,omitempty"`
	Spenders    []DSProofSpender `json:"spenders,omitempty"`
}

// GetIndexInfoResult models the data of an index returned from the
// getindexinfo command, which keys it by the name of the index.
type GetIndexInfoResult struct {
	Synced          bool  `json:"synced"`
	BestBlockHeight int32 `json:"best_block_height"`
	BestBlockTicks  int64 `json:"best_block_ticks"`
}

// GetMempoolInfoResult models the data returned from the getmempoolinfo
// command.  The fields are those of BCHN, but for usage and maxmempool, since
// bchd neither counts the memory its mempool uses nor limits it.  Fee rates
// are in BCH/kB.
type GetMempoolInfoResult struct {
	Loaded             bool    `json:"loaded"`
	Size               int64   `json:"size"`
	Bytes              int64   `json:"bytes"`
	MempoolMinFee      float64 `json:"mempoolminfee"`
	MinRelayTxFee      float64 `json:"minrelaytxfee"`
	PermitBareMultisig bool    `json:"permitbaremultisig"`
	MaxDataCarrierSize int64   `json:"maxdatacarriersize"`
	TotalFee           float64 `json:"total_fee"`
}

// NetworksResult models the networks data from the getnetworkinfo command.
type NetworksResult struct {
	Name                      string `json:"name"`
	Limited                   bool   `json:"limited"`
	Reachable                 bool   `json:"reachable"`
	Proxy                     string `json:"proxy"`
	ProxyRandomizeCredentials bool   `json:"proxy_randomize_credentials"`
}

// LocalAddressesResult models the localaddresses data from the getnetworkinfo
// command.
type LocalAddressesResult struct {
	Address string `json:"address"`
	Port    uint16 `json:"port"`
	Score   int32  `json:"score"`
}

// GetNetworkInfoResult models the data returned from the getnetworkinfo
// command.
type GetNetworkInfoResult struct {
	Version         int32                  `json:"version"`
	SubVersion      string                 `json:"subversion"`
	ProtocolVersion int32                  `json:"protocolversion"`
	LocalServices   string                 `json:"localservices"`
	LocalRelay      bool                   `json:"localrelay"`
	TimeOffset      int64                  `json:"timeoffset"`
	Connections     int32                  `json:"connections"`
	NetworkActive   bool                   `json:"networkactive"`
	Networks        []NetworksResult       `json:"networks"`
	RelayFee        float64                `json:"relayfee"`
	IncrementalFee  float64                `json:"incrementalfee"`
	LocalAddresses  []LocalAddressesResult `json:"localaddresses"`
	Warnings        string                 `json:"warnings"`
}

// ListBannedResult models the data of a ban returned from the listbanned
// command.
type ListBannedResult struct {
	Address       string `json:"address"`
	BanCreated    int64  `json:"ban_created"`
	BannedUntil   int64  `json:"banned_until"`
	BanReason     string `json:"ban_reason"`
	BanDuration   int64  `json:"ban_duration"`
	TimeRemaining int64  `json:"time_remaining"`
}

// ListBcmrIdentitiesResult models the data returned from the listbcmridentities
// command.
type ListBcmrIdentitiesResult struct {
	Identities []GetBcmrIdentityResult `json:"identities"`
	More       bool                    `json:"more"`
}

// GetPeerInfoResult models the data returned from the getpeerinfo command.
type GetPeerInfoResult struct {
	ID             int32   `json:"id"`
	Addr           string  `json:"addr"`
	AddrLocal      string  `json:"addrlocal,omitempty"`
	Services       string  `json:"services"`
	ServicesStr    string  `json:"servicesStr"`
	RelayTxes      bool    `json:"relaytxes"`
	LastSend       int64   `json:"lastsend"`
	LastRecv       int64   `json:"lastrecv"`
	BytesSent      uint64  `json:"bytessent"`
	BytesRecv      uint64  `json:"bytesrecv"`
	ConnTime       int64   `json:"conntime"`
	TimeOffset     int64   `json:"timeoffset"`
	PingTime       float64 `json:"pingtime"`
	PingWait       float64 `json:"pingwait,omitempty"`
	Version        uint32  `json:"version"`
	SubVer         string  `json:"subver"`
	Inbound        bool    `json:"inbound"`
	StartingHeight int32   `json:"startingheight"`
	CurrentHeight  int32   `json:"currentheight,omitempty"`
	BanScore       int32   `json:"banscore"`
	Whitelisted    bool    `json:"whitelisted"`
	FeeFilter      int64   `json:"feefilter"`
	SyncNode       bool    `json:"syncnode"`
}

// GetRawMempoolVerboseResult models the data returned from the getrawmempool
// command when the verbose flag is set, and from the getmempoolentry command.
// When the verbose flag is not set, getrawmempool returns an array of
// transaction hashes.  Fees and SpentBy are BCHN's, beside bchd's own fields.
type GetRawMempoolVerboseResult struct {
	Fees             MempoolFeesResult `json:"fees"`
	Size             int32             `json:"size"`
	Fee              float64           `json:"fee"`
	Time             int64             `json:"time"`
	Height           int64             `json:"height"`
	StartingPriority float64           `json:"startingpriority"`
	CurrentPriority  float64           `json:"currentpriority"`
	Depends          []string          `json:"depends"`
	SpentBy          []string          `json:"spentby"`
}

// ScriptPubKeyResult models the scriptPubKey data of a tx script.  It is
// defined separately since it is used by multiple commands.
type ScriptPubKeyResult struct {
	Asm       string   `json:"asm"`
	Hex       string   `json:"hex,omitempty"`
	ReqSigs   int32    `json:"reqSigs,omitempty"`
	Type      string   `json:"type"`
	Addresses []string `json:"addresses,omitempty"`
}

// NFTResult models the non-fungible token data of a TokenDataResult.
type NFTResult struct {
	Capability string `json:"capability"`
	Commitment string `json:"commitment"`
}

// TokenDataResult models the CashTokens data of a transaction output.  The
// amount is a decimal string so values above 2^53 stay exact.
type TokenDataResult struct {
	Category string     `json:"category"`
	Amount   string     `json:"amount"`
	NFT      *NFTResult `json:"nft,omitempty"`
}

// GetSHVResult models the data from the getshv command: the header of the
// block, hex-encoded, its height, the siblings on the path from its hash up to
// the target, the target (root or peak), and the hash of the block at the
// commitment height.  The hashes are in the order RPCs show block hashes.
type GetSHVResult struct {
	Branch         []string `json:"branch"`
	Header         string   `json:"header"`
	BlockHeight    uint64   `json:"blockheight"`
	Root           string   `json:"root,omitempty"`
	Peak           string   `json:"peak,omitempty"`
	CommitmentHash string   `json:"commitmenthash"`
}

// BcmrPublicationOutputResult models a link's BCMR publication output in the
// getbcmridentity command's answer.
type BcmrPublicationOutputResult struct {
	Output    uint32    `json:"output"`
	Malformed bool      `json:"malformed,omitempty"`
	Hash      string    `json:"hash,omitempty"`
	URIs      *[]string `json:"uris,omitempty"`
}

// BcmrLinkResult models a link of an authchain in the getbcmridentity
// command's answer.
type BcmrLinkResult struct {
	Txid        string                       `json:"txid"`
	Height      int32                        `json:"height"`
	BlockHash   string                       `json:"blockhash,omitempty"`
	Publication *BcmrPublicationOutputResult `json:"publication,omitempty"`
}

// BcmrPublicationResult models the publication to read in the getbcmridentity
// command's answer.
type BcmrPublicationResult struct {
	Txid    string   `json:"txid"`
	Height  int32    `json:"height"`
	Output  uint32   `json:"output"`
	Hash    string   `json:"hash"`
	URIs    []string `json:"uris"`
	Current bool     `json:"current"`
}

// BcmrProofResult models the merkle proof in the getbcmridentity command's
// answer.
type BcmrProofResult struct {
	Index       string `json:"index"`
	MerkleBlock string `json:"merkleblock"`
}

// GetBcmrIdentityResult models the data from the getbcmridentity command.
// The genesis supply is a decimal string so values above 2^53 stay exact.  The authchain
// and its info are there, even empty, whenever they were asked for.
type GetBcmrIdentityResult struct {
	Authbase       string                     `json:"authbase"`
	Status         string                     `json:"status"`
	Head           BcmrLinkResult             `json:"head"`
	Publication    *BcmrPublicationResult     `json:"publication,omitempty"`
	GenesisSupply  string                     `json:"genesissupply,omitempty"`
	IdentityOutput *TokenDataResult           `json:"identityoutput,omitempty"`
	Authchain      *map[string]string         `json:"authchain,omitempty"`
	AuthchainInfo  *map[string]BcmrLinkResult `json:"authchaininfo,omitempty"`
	More           *bool                      `json:"more,omitempty"`
	Proof          *BcmrProofResult           `json:"proof,omitempty"`
}

// GetTxOutResult models the data from the gettxout command.
type GetTxOutResult struct {
	BestBlock          string             `json:"bestblock"`
	Confirmations      int64              `json:"confirmations"`
	ConfirmationsTicks int64              `json:"confirmations_ticks"`
	Value              float64            `json:"value"`
	ScriptPubKey       ScriptPubKeyResult `json:"scriptPubKey"`
	TokenData          *TokenDataResult   `json:"tokenData,omitempty"`
	Coinbase           bool               `json:"coinbase"`
}

// ScantxoutsetUnspent models one unspent output found by scantxoutset.
type ScantxoutsetUnspent struct {
	Txid               string           `json:"txid"`
	Vout               uint32           `json:"vout"`
	ScriptPubKey       string           `json:"scriptPubKey"`
	Amount             float64          `json:"amount"`
	Coinbase           bool             `json:"coinbase"`
	Height             int32            `json:"height"`
	Ticks              int64            `json:"ticks"`
	BlockHash          string           `json:"blockhash"`
	Confirmations      int64            `json:"confirmations"`
	ConfirmationsTicks int64            `json:"confirmations_ticks"`
	TokenData          *TokenDataResult `json:"tokenData,omitempty"`
}

// ScantxoutsetResult models the data returned by scantxoutset action "start".
type ScantxoutsetResult struct {
	Success           bool                  `json:"success"`
	SearchedItems     int64                 `json:"searched_items"`
	Height            int32                 `json:"height"`
	Ticks             int64                 `json:"ticks"`
	BestBlock         string                `json:"bestblock"`
	Unspents          []ScantxoutsetUnspent `json:"unspents"`
	TotalAmount       float64               `json:"total_amount"`
	TokenTotalAmounts map[string]string     `json:"token_total_amounts,omitempty"`
}

// ScantxoutsetStatusResult models the data returned by scantxoutset action
// "status" while a scan is in progress.
type ScantxoutsetStatusResult struct {
	Progress int32 `json:"progress"`
}

// GetNetTotalsResult models the data returned from the getnettotals command.
type GetNetTotalsResult struct {
	TotalBytesRecv uint64 `json:"totalbytesrecv"`
	TotalBytesSent uint64 `json:"totalbytessent"`
	TimeMillis     int64  `json:"timemillis"`
}

// ScriptSig models a signature script.  It is defined separately since it only
// applies to non-coinbase.  Therefore the field in the Vin structure needs
// to be a pointer.
type ScriptSig struct {
	Asm string `json:"asm"`
	Hex string `json:"hex"`
}

// PrevOutScriptPubKeyResult models the script of a getblock prevout.
type PrevOutScriptPubKeyResult struct {
	Asm     string `json:"asm"`
	Hex     string `json:"hex"`
	Type    string `json:"type"`
	Address string `json:"address,omitempty"`
}

// GetBlockPrevOutResult models the output spent by an input in getblock
// verbosity 3.
type GetBlockPrevOutResult struct {
	Generated    bool                      `json:"generated"`
	Height       int32                     `json:"height"`
	Value        float64                   `json:"value"`
	ScriptPubKey PrevOutScriptPubKeyResult `json:"scriptPubKey"`
	TokenData    *TokenDataResult          `json:"tokenData,omitempty"`
}

// Vin models parts of the tx data.  It is defined separately since
// getrawtransaction, decoderawtransaction, and searchrawtransaction use the
// same structure.
//
// The output an input spends is given under PrevOut by getblock at verbosity
// 3, and by getrawtransaction at verbosity 2 as Value, ScriptPubKey and
// TokenData in the input itself, as BCHN gives them.
type Vin struct {
	Coinbase     string                     `json:"coinbase"`
	Txid         string                     `json:"txid"`
	Vout         uint32                     `json:"vout"`
	ScriptSig    *ScriptSig                 `json:"scriptSig"`
	PrevOut      *GetBlockPrevOutResult     `json:"prevout,omitempty"`
	Value        *float64                   `json:"value,omitempty"`
	ScriptPubKey *PrevOutScriptPubKeyResult `json:"scriptPubKey,omitempty"`
	TokenData    *TokenDataResult           `json:"tokenData,omitempty"`
	Sequence     uint32                     `json:"sequence"`
}

// IsCoinBase returns a bool to show if a Vin is a Coinbase one or not.
func (v *Vin) IsCoinBase() bool {
	return len(v.Coinbase) > 0
}

// MarshalJSON provides a custom Marshal method for Vin.
func (v *Vin) MarshalJSON() ([]byte, error) {
	if v.IsCoinBase() {
		coinbaseStruct := struct {
			Coinbase string `json:"coinbase"`
			Sequence uint32 `json:"sequence"`
		}{
			Coinbase: v.Coinbase,
			Sequence: v.Sequence,
		}
		return json.Marshal(coinbaseStruct)
	}

	txStruct := struct {
		Txid         string                     `json:"txid"`
		Vout         uint32                     `json:"vout"`
		ScriptSig    *ScriptSig                 `json:"scriptSig"`
		PrevOut      *GetBlockPrevOutResult     `json:"prevout,omitempty"`
		Value        *float64                   `json:"value,omitempty"`
		ScriptPubKey *PrevOutScriptPubKeyResult `json:"scriptPubKey,omitempty"`
		TokenData    *TokenDataResult           `json:"tokenData,omitempty"`
		Sequence     uint32                     `json:"sequence"`
	}{
		Txid:         v.Txid,
		Vout:         v.Vout,
		ScriptSig:    v.ScriptSig,
		PrevOut:      v.PrevOut,
		Value:        v.Value,
		ScriptPubKey: v.ScriptPubKey,
		TokenData:    v.TokenData,
		Sequence:     v.Sequence,
	}
	return json.Marshal(txStruct)
}

// PrevOut represents previous output for an input Vin.
type PrevOut struct {
	Addresses []string         `json:"addresses,omitempty"`
	Value     float64          `json:"value"`
	TokenData *TokenDataResult `json:"tokenData,omitempty"`
}

// VinPrevOut is like Vin except it includes PrevOut.  It is used by searchrawtransaction
type VinPrevOut struct {
	Coinbase  string     `json:"coinbase"`
	Txid      string     `json:"txid"`
	Vout      uint32     `json:"vout"`
	ScriptSig *ScriptSig `json:"scriptSig"`
	PrevOut   *PrevOut   `json:"prevOut"`
	Sequence  uint32     `json:"sequence"`
}

// IsCoinBase returns a bool to show if a Vin is a Coinbase one or not.
func (v *VinPrevOut) IsCoinBase() bool {
	return len(v.Coinbase) > 0
}

// MarshalJSON provides a custom Marshal method for VinPrevOut.
func (v *VinPrevOut) MarshalJSON() ([]byte, error) {
	if v.IsCoinBase() {
		coinbaseStruct := struct {
			Coinbase string `json:"coinbase"`
			Sequence uint32 `json:"sequence"`
		}{
			Coinbase: v.Coinbase,
			Sequence: v.Sequence,
		}
		return json.Marshal(coinbaseStruct)
	}

	txStruct := struct {
		Txid      string     `json:"txid"`
		Vout      uint32     `json:"vout"`
		ScriptSig *ScriptSig `json:"scriptSig"`
		PrevOut   *PrevOut   `json:"prevOut,omitempty"`
		Sequence  uint32     `json:"sequence"`
	}{
		Txid:      v.Txid,
		Vout:      v.Vout,
		ScriptSig: v.ScriptSig,
		PrevOut:   v.PrevOut,
		Sequence:  v.Sequence,
	}
	return json.Marshal(txStruct)
}

// Vout models parts of the tx data.  It is defined separately since both
// getrawtransaction and decoderawtransaction use the same structure.
type Vout struct {
	Value        float64            `json:"value"`
	N            uint32             `json:"n"`
	ScriptPubKey ScriptPubKeyResult `json:"scriptPubKey"`
	TokenData    *TokenDataResult   `json:"tokenData,omitempty"`
}

// GetMiningInfoResult models the data from the getmininginfo command.
type GetMiningInfoResult struct {
	Blocks               int64   `json:"blocks"`
	BlocksTicks          int64   `json:"blocks_ticks"`
	CurrentBlockSize     uint64  `json:"currentblocksize"`
	CurrentBlockTx       uint64  `json:"currentblocktx"`
	Difficulty           float64 `json:"difficulty"`
	MiningBlockSizeLimit uint64  `json:"miningblocksizelimit"`
	TargetTime           int64   `json:"target_time"`
	NextTargetTime       int64   `json:"next_target_time"`
	Errors               string  `json:"errors"`
	Generate             bool    `json:"generate"`
	GenProcLimit         int32   `json:"genproclimit"`
	HashesPerSec         int64   `json:"hashespersec"`
	NetworkHashPS        float64 `json:"networkhashps"`
	PooledTx             uint64  `json:"pooledtx"`
	TestNet              bool    `json:"testnet"`
}

// GetWorkResult models the data from the getwork command.
type GetWorkResult struct {
	Data     string `json:"data"`
	Hash1    string `json:"hash1"`
	Midstate string `json:"midstate"`
	Target   string `json:"target"`
}

// InfoChainResult models the data returned by the chain server getinfo command.
type InfoChainResult struct {
	Version         int32   `json:"version"`
	ProtocolVersion int32   `json:"protocolversion"`
	Blocks          int32   `json:"blocks"`
	TimeOffset      int64   `json:"timeoffset"`
	Connections     int32   `json:"connections"`
	Proxy           string  `json:"proxy"`
	Difficulty      float64 `json:"difficulty"`
	TestNet         bool    `json:"testnet"`
	RelayFee        float64 `json:"relayfee"`
	Errors          string  `json:"errors"`
}

// TxRawResult models the data from the getrawtransaction command.
type TxRawResult struct {
	Hex                string   `json:"hex,omitempty"`
	Txid               string   `json:"txid"`
	Hash               string   `json:"hash,omitempty"`
	Size               int32    `json:"size,omitempty"`
	Version            int32    `json:"version"`
	LockTime           uint32   `json:"locktime"`
	Vin                []Vin    `json:"vin"`
	Vout               []Vout   `json:"vout"`
	Fee                *float64 `json:"fee,omitempty"`
	BlockHash          string   `json:"blockhash,omitempty"`
	Confirmations      uint64   `json:"confirmations,omitempty"`
	ConfirmationsTicks int64    `json:"confirmations_ticks,omitempty"`
	Time               int64    `json:"time,omitempty"`
	Blocktime          int64    `json:"blocktime,omitempty"`
	InActiveChain      *bool    `json:"in_active_chain,omitempty"`
}

// SearchRawTransactionsResult models the data from the searchrawtransaction
// command.
type SearchRawTransactionsResult struct {
	Hex           string       `json:"hex,omitempty"`
	Txid          string       `json:"txid"`
	Hash          string       `json:"hash"`
	Size          string       `json:"size"`
	Vsize         string       `json:"vsize"`
	Version       int32        `json:"version"`
	LockTime      uint32       `json:"locktime"`
	Vin           []VinPrevOut `json:"vin"`
	Vout          []Vout       `json:"vout"`
	BlockHash     string       `json:"blockhash,omitempty"`
	Confirmations uint64       `json:"confirmations,omitempty"`
	Time          int64        `json:"time,omitempty"`
	Blocktime     int64        `json:"blocktime,omitempty"`
}

// TxRawDecodeResult models the data from the decoderawtransaction command.
type TxRawDecodeResult struct {
	Txid     string `json:"txid"`
	Version  int32  `json:"version"`
	Locktime uint32 `json:"locktime"`
	Vin      []Vin  `json:"vin"`
	Vout     []Vout `json:"vout"`
}

// TestMempoolAcceptFees models the fees of a transaction in the
// testmempoolaccept command.
type TestMempoolAcceptFees struct {
	Base             float64 `json:"base"`
	EffectiveFeeRate float64 `json:"effective-feerate"`
}

// TestMempoolAcceptResult models the data returned by the testmempoolaccept
// command for each transaction.
type TestMempoolAcceptResult struct {
	Txid          string                 `json:"txid"`
	Allowed       bool                   `json:"allowed"`
	Size          int64                  `json:"size,omitempty"`
	Vsize         int64                  `json:"vsize,omitempty"`
	Fees          *TestMempoolAcceptFees `json:"fees,omitempty"`
	RejectReason  string                 `json:"reject-reason,omitempty"`
	RejectDetails string                 `json:"reject-details,omitempty"`
}

// ValidateAddressChainResult models the data returned by the chain server
// validateaddress command.
type ValidateAddressChainResult struct {
	IsValid      bool   `json:"isvalid"`
	Address      string `json:"address,omitempty"`
	ScriptPubKey string `json:"scriptPubKey,omitempty"`
	IsScript     *bool  `json:"isscript,omitempty"`
	IsTokenAware *bool  `json:"istokenaware,omitempty"`
}
