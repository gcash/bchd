// Copyright (c) 2015-2017 The btcsuite developers
// Copyright (c) 2015-2017 The Decred developers
// Use of this source code is governed by an ISC
// license that can be found in the LICENSE file.

package main

import (
	"errors"
	"sort"
	"strings"
	"sync"

	"github.com/gcash/bchd/btcjson"
)

// helpDescsEnUS defines the English descriptions used for the help strings.
var helpDescsEnUS = map[string]string{
	// DebugLevelCmd help.
	"debuglevel--synopsis": "Dynamically changes the debug logging level.\n" +
		"The levelspec can either a debug level or of the form:\n" +
		"<subsystem>=<level>,<subsystem2>=<level2>,...\n" +
		"The valid debug levels are trace, debug, info, warn, error, and critical.\n" +
		"The valid subsystems are AMGR, ADXR, BCDB, BMGR, BCHD, CHAN, DISC, PEER, RPCS, SCRP, SRVR, and TXMP.\n" +
		"Finally the keyword 'show' will return a list of the available subsystems.",
	"debuglevel-levelspec":   "The debug level(s) to use or the keyword 'show'",
	"debuglevel--condition0": "levelspec!=show",
	"debuglevel--condition1": "levelspec=show",
	"debuglevel--result0":    "The string 'Done.'",
	"debuglevel--result1":    "The list of subsystems",

	// SetBanCmd help.
	"setban--synopsis": "Attempts to add or remove an IP address or subnet from the banned list, and disconnects the peers a new ban applies to.",
	"setban-subnet":    "The IP address, or a subnet as an IP address with a netmask, such as 192.168.0.0/24; or an onion address",
	"setban-command":   "'add' to ban it, 'remove' to lift the ban of exactly it",
	"setban-bantime":   "How long the ban lasts in seconds, or until when if absolute is set; 0 or less means the time of --banduration",
	"setban-absolute":  "Whether bantime is a time in seconds since the Unix epoch",

	// ListBcmrIdentitiesCmd help.
	"listbcmridentities--synopsis": "Returns what the BCMR index knows of the identity of each token, as getbcmridentity does, from the chain alone, a page at a time, " +
		"in the order of the bytes of their category IDs, the authbases.  Pages can be of different blocks.  Requires --bcmrindex.",
	"listbcmridentities-after": "The authbase of the last identity of the page before, or empty for the start",
	"listbcmridentities-limit": "The most identities to return, from 1; more than 1000 counts as 1000",

	// ListBcmrIdentitiesResult help.
	"listbcmridentitiesresult-identities": "The identities",
	"listbcmridentitiesresult-more":       "Whether there are more identities after these",

	// ListBannedCmd help.
	"listbanned--synopsis": "Returns the bans in force, those of setban and those of ban scores, as an array of json objects.",

	// ListBannedResult help.
	"listbannedresult-address":        "The IP address or subnet of the ban, or the onion address",
	"listbannedresult-ban_created":    "When the ban was created, in seconds since the Unix epoch",
	"listbannedresult-banned_until":   "When the ban ends, in seconds since the Unix epoch",
	"listbannedresult-ban_reason":     "'manually added' for a ban of setban, 'node misbehaving' for one of a ban score",
	"listbannedresult-ban_duration":   "How long the ban lasts in seconds",
	"listbannedresult-time_remaining": "The seconds until the ban ends",

	// ClearBannedCmd help.
	"clearbanned--synopsis": "Lifts every ban of the chosen kinds.",
	"clearbanned-manual":    "Whether to lift the bans of setban",
	"clearbanned-automatic": "Whether to lift the bans of ban scores",

	// AddNodeCmd help.
	"addnode--synopsis": "Attempts to add or remove a persistent peer.",
	"addnode-addr":      "IP address, host name or Tor v3 onion address and port of the peer to operate on",
	"addnode-subcmd":    "'add' to add a persistent peer, 'remove' to remove a persistent peer, or 'onetry' to try a single connection to a peer",

	// NodeCmd help.
	"node--synopsis":     "Attempts to add or remove a peer.",
	"node-subcmd":        "'disconnect' to remove all matching non-persistent peers, 'remove' to remove a persistent peer, or 'connect' to connect to a peer",
	"node-target":        "Either the IP address and port of the peer to operate on, or a valid peer ID.",
	"node-connectsubcmd": "'perm' to make the connected peer a permanent one, 'temp' to try a single connect to a peer",

	// TransactionInput help.
	"transactioninput-txid":     "The hash of the input transaction",
	"transactioninput-vout":     "The specific output of the input transaction to redeem",
	"transactioninput-sequence": "Optional sequence number of the input; 4294967295 when omitted, or 4294967294 with a non-zero locktime",

	// CreateRawTransactionCmd help.
	"createrawtransaction--synopsis": "Returns a new version 2 transaction spending the provided inputs and sending to the provided addresses, with the outputs in the order given.\n" +
		"The transaction inputs are not signed in the created transaction.\n" +
		"The signrawtransaction RPC command provided by wallet must be used to sign the resulting transaction.",
	"createrawtransaction-inputs":           "The inputs to the transaction",
	"createrawtransaction-amounts":          "JSON object with the destination addresses as keys and amounts as values, or, as in BCHN, an array of objects with one such member each; a value may also be an object with the amount and the output's tokenData, {\"category\":\"hex\",\"amount\":n,\"nft\":{\"capability\":\"none|mutable|minting\",\"commitment\":\"hex\"}}, and a \"data\" key with the hex of a push, or an array of them, adds a null data output with those pushes; a destination may appear only once, even in a different form, such as the plain and token-aware cashaddr of the same hash",
	"createrawtransaction-amounts--key":     "address",
	"createrawtransaction-amounts--value":   "n.nnn",
	"createrawtransaction-amounts--desc":    "The destination address as the key and the amount in BTC as the value",
	"createrawtransaction-cashtokens":       "Optional list of CashTokens to add to the outputs, at most one entry per output address; as in BCHN, a number given here, as the last param, is the locktime",
	"transactionoutputcashtoken-address":    "The output address, which must pay to the same destination as a key of the amounts object, in any form, cashaddr or legacy",
	"transactionoutputcashtoken-category":   "The token category, in the byte order used to display transaction hashes, like a txid",
	"transactionoutputcashtoken-amount":     "The fungible token amount, as an integer or a decimal string; 0 or omitted for no fungible tokens",
	"transactionoutputcashtoken-capability": "The NFT capability: none, mutable or minting; omit for no NFT",
	"transactionoutputcashtoken-commitment": "Optional hex-encoded NFT commitment of up to 128 bytes; requires a capability",
	"createrawtransaction-locktime":         "Locktime value; a non-zero value will also locktime-activate the inputs",
	"createrawtransaction--result0":         "Hex-encoded bytes of the serialized transaction",

	// ScriptSig help.
	"scriptsig-asm": "Disassembly of the script",
	"scriptsig-hex": "Hex-encoded bytes of the script",

	// PrevOut help.
	"prevout-addresses": "previous output addresses",
	"prevout-value":     "previous output value",
	"prevout-tokenData": "previous output CashTokens data as a JSON object (only if the output carries a token)",

	// VinPrevOut help.
	"vinprevout-coinbase":    "The hex-encoded bytes of the signature script (coinbase txns only)",
	"vinprevout-txid":        "The hash of the origin transaction (non-coinbase txns only)",
	"vinprevout-vout":        "The index of the output being redeemed from the origin transaction (non-coinbase txns only)",
	"vinprevout-scriptSig":   "The signature script used to redeem the origin transaction as a JSON object (non-coinbase txns only)",
	"vinprevout-txinwitness": "The witness stack of the passed input, encoded as a JSON string array",
	"vinprevout-prevOut":     "Data from the origin transaction output with index vout.",
	"vinprevout-sequence":    "The script sequence number",

	// Vin help.
	"vin-coinbase":     "The hex-encoded bytes of the signature script (coinbase txns only)",
	"vin-txid":         "The hash of the origin transaction (non-coinbase txns only)",
	"vin-vout":         "The index of the output being redeemed from the origin transaction (non-coinbase txns only)",
	"vin-scriptSig":    "The signature script used to redeem the origin transaction as a JSON object (non-coinbase txns only)",
	"vin-txinwitness":  "The witness used to redeem the input encoded as a string array of its items",
	"vin-prevout":      "The output spent by this input as a JSON object (non-coinbase txns only, only when getblock verbosity>=3)",
	"vin-value":        "The value in BCH of the output spent by this input (non-coinbase txns only, only when getrawtransaction verbosity=2)",
	"vin-scriptPubKey": "The public key script of the output spent by this input as a JSON object (non-coinbase txns only, only when getrawtransaction verbosity=2)",
	"vin-tokenData":    "The CashTokens data of the output spent by this input as a JSON object (only when getrawtransaction verbosity=2 and the output carries a token)",
	"vin-sequence":     "The script sequence number",

	// GetBlockPrevOutResult help.
	"getblockprevoutresult-generated":    "Whether the spent output was created by a coinbase transaction",
	"getblockprevoutresult-height":       "The height of the block that contains the spent output",
	"getblockprevoutresult-value":        "The value of the spent output in BCH",
	"getblockprevoutresult-scriptPubKey": "The public key script of the spent output as a JSON object",
	"getblockprevoutresult-tokenData":    "The CashTokens data of the spent output as a JSON object (only if the output carries a token)",

	// PrevOutScriptPubKeyResult help.
	"prevoutscriptpubkeyresult-asm":     "Disassembly of the script",
	"prevoutscriptpubkeyresult-hex":     "Hex-encoded bytes of the script",
	"prevoutscriptpubkeyresult-type":    "The type of the script (e.g. 'pubkeyhash')",
	"prevoutscriptpubkeyresult-address": "The address the script pays to (only if it pays to a single address)",

	// ScriptPubKeyResult help.
	"scriptpubkeyresult-asm":       "Disassembly of the script",
	"scriptpubkeyresult-hex":       "Hex-encoded bytes of the script",
	"scriptpubkeyresult-reqSigs":   "The number of required signatures",
	"scriptpubkeyresult-type":      "The type of the script (e.g. 'pubkeyhash')",
	"scriptpubkeyresult-addresses": "The bitcoin addresses associated with this script",

	// TokenDataResult help.
	"tokendataresult-category": "The token category ID, hex-encoded in the same byte order as a transaction hash",
	"tokendataresult-amount":   "The fungible token amount as a decimal string, \"0\" if the output only carries a non-fungible token",
	"tokendataresult-nft":      "The non-fungible token as a JSON object (only if the output carries one)",

	// NFTResult help.
	"nftresult-capability": "The capability of the non-fungible token: none, mutable or minting",
	"nftresult-commitment": "Hex-encoded bytes of the non-fungible token commitment",

	// Vout help.
	"vout-value":        "The amount in BTC",
	"vout-n":            "The index of this transaction output",
	"vout-scriptPubKey": "The public key script used to pay coins as a JSON object",
	"vout-tokenData":    "The CashTokens data as a JSON object (only if the output carries a token)",

	// TxRawDecodeResult help.
	"txrawdecoderesult-txid":     "The hash of the transaction",
	"txrawdecoderesult-version":  "The transaction version",
	"txrawdecoderesult-locktime": "The transaction lock time",
	"txrawdecoderesult-vin":      "The transaction inputs as JSON objects",
	"txrawdecoderesult-vout":     "The transaction outputs as JSON objects",

	// DecodeRawTransactionCmd help.
	"decoderawtransaction--synopsis": "Returns a JSON object representing the provided serialized, hex-encoded transaction.",
	"decoderawtransaction-hextx":     "Serialized, hex-encoded transaction",

	// DecodeScriptResult help.
	"decodescriptresult-asm":       "Disassembly of the script",
	"decodescriptresult-reqSigs":   "The number of required signatures",
	"decodescriptresult-type":      "The type of the script (e.g. 'pubkeyhash')",
	"decodescriptresult-addresses": "The bitcoin addresses associated with this script",
	"decodescriptresult-p2sh":      "The script hash for use in pay-to-script-hash transactions (only present if the provided redeem script is not already a pay-to-script-hash script)",
	"decodescriptresult-p2sh_32":   "The pay-to-script-hash32 address of the script, which pays to its 32-byte hash (only present if the provided redeem script is not already a pay-to-script-hash script)",

	// DecodeScriptCmd help.
	"decodescript--synopsis": "Returns a JSON object with information about the provided hex-encoded script.",
	"decodescript-hexscript": "Hex-encoded script",

	// EstimateFeeCmd help.
	"estimatefee--synopsis": "Estimate the fee per kilobyte in satoshis " +
		"required for a transaction to be mined before a certain number of " +
		"blocks have been generated.",
	"estimatefee-numblocks": "The maximum number of blocks which can be " +
		"generated before the transaction is mined.",
	"estimatefee--result0": "Estimated fee per kilobyte in satoshis for a block to " +
		"be mined in the next NumBlocks blocks.",

	// GenerateCmd help
	"generate--synopsis": "Generates a set number of blocks (simnet or regtest only) and returns a JSON\n" +
		" array of their hashes.",
	"generate-numblocks": "Number of blocks to generate",
	"generate--result0":  "The hashes, in order, of blocks generated by the call",

	// GetAddedNodeInfoResultAddr help.
	"getaddednodeinforesultaddr-address":   "The ip address for this DNS entry",
	"getaddednodeinforesultaddr-connected": "The connection 'direction' (inbound/outbound/false)",

	// GetAddedNodeInfoResult help.
	"getaddednodeinforesult-addednode": "The ip address or domain of the added peer",
	"getaddednodeinforesult-connected": "Whether or not the peer is currently connected",
	"getaddednodeinforesult-addresses": "DNS lookup and connection information about the peer",

	// GetAddedNodeInfo help.
	"getaddednodeinfo--synopsis":   "Returns information about manually added (persistent) peers.",
	"getaddednodeinfo-dns":         "Specifies whether the returned data is a JSON object including DNS and connection information, or just a list of added peers",
	"getaddednodeinfo-node":        "Only return information about this specific peer instead of all added peers",
	"getaddednodeinfo--condition0": "dns=false",
	"getaddednodeinfo--condition1": "dns=true",
	"getaddednodeinfo--result0":    "List of added peers",

	// GetBcmrIdentityCmd help.
	"getbcmridentity--synopsis": "Returns what the BCMR index knows of an identity, as CHIP-BCMR defines it, " +
		"a token's or that of any transaction of an authchain the index tracks, " +
		"with the links of its authchain in the mempool: the authhead, the BCMR publication to read and a token's genesis supply, " +
		"and on request the authchain itself with a merkle proof. The index tracks every token's authchain and, " +
		"from where it begins, every authchain that holds a publication, unless more than 100,000 transactions it doesn't " +
		"otherwise track are behind the publication; it finds the transactions behind a publication in the background, " +
		"once the publication's block is connected. Requires --bcmrindex.",
	"getbcmridentity-authbase":         "The identity's authbase: a token's category ID, or any transaction of an authchain the index tracks",
	"getbcmridentity-includeauthchain": "Also return the authchain's transactions, from the authbase, or from the link after the one given in after",
	"getbcmridentity-after":            "The txid of a link of the authchain, which the client knows the authchain up to, to return the links after it, or empty for the start, with includeauthchain; a link a reorganization took off the authchain is an error",
	"getbcmridentity-limit":            "The most links to return, from 1, with includeauthchain; more than 1000 counts as 1000, and an answer also holds no more after the link that takes its transactions to 1 MB",

	// GetBcmrIdentityResult help.
	"getbcmridentityresult-authbase":             "The identity's authbase",
	"getbcmridentityresult-status":               "active, or burned if the authhead spent the identity output to a data-carrier output",
	"getbcmridentityresult-head":                 "The authhead, the newest link of the authchain, confirmed or in the mempool",
	"getbcmridentityresult-publication":          "The BCMR publication to read: the authhead's if it has a well-formed one, or else the newest earlier link's (only if a link has one)",
	"getbcmridentityresult-genesissupply":        "The number of fungible tokens the token's genesis created, as a decimal string (only for a token's identity)",
	"getbcmridentityresult-identityoutput":       "The CashTokens data of the authhead's identity output, output 0, as it is (only if it carries a token)",
	"getbcmridentityresult-authchain":            "The authchain's transactions, keyed by their index from the authbase as 0, in the shape of CHIP-BCMR's authchain extension (only with includeauthchain)",
	"getbcmridentityresult-authchain--key":       "index",
	"getbcmridentityresult-authchain--value":     "transaction",
	"getbcmridentityresult-authchain--desc":      "The link's hex-encoded transaction",
	"getbcmridentityresult-authchaininfo":        "The height, block and publication of each link in authchain, keyed the same way (only with includeauthchain)",
	"getbcmridentityresult-authchaininfo--key":   "index",
	"getbcmridentityresult-authchaininfo--value": "link",
	"getbcmridentityresult-authchaininfo--desc":  "The link",
	"getbcmridentityresult-more":                 "Whether later links didn't fit in the answer, to ask for with after set to the last one (only with includeauthchain)",
	"getbcmridentityresult-proof":                "A merkle proof of the newest confirmed link, which proves the earlier links too, since each spends the one before (only when the answer's links reach the authhead and a link is confirmed)",

	// BcmrLinkResult help.
	"bcmrlinkresult-txid":        "The link's txid",
	"bcmrlinkresult-height":      "The height of the link's block, or 0 while it is in the mempool",
	"bcmrlinkresult-blockhash":   "The hash of the link's block (only if it is confirmed)",
	"bcmrlinkresult-publication": "The link's BCMR publication output (only if it has one)",

	// BcmrPublicationOutputResult help.
	"bcmrpublicationoutputresult-output":    "The index of the publication output",
	"bcmrpublicationoutputresult-malformed": "Whether the output starts with the publication prefix but is malformed, and has no hash or URIs here",
	"bcmrpublicationoutputresult-hash":      "The SHA-256 of the registry, hex-encoded in the byte order it was pushed in, which SHA-256 tools print",
	"bcmrpublicationoutputresult-uris":      "The URIs pushed after the hash, as they are, which may be none (only if well-formed)",

	// BcmrPublicationResult help.
	"bcmrpublicationresult-txid":    "The txid of the link with the publication",
	"bcmrpublicationresult-height":  "The height of its block, or 0 while it is in the mempool",
	"bcmrpublicationresult-output":  "The index of the publication output",
	"bcmrpublicationresult-hash":    "The SHA-256 of the registry, hex-encoded in the byte order it was pushed in, which SHA-256 tools print",
	"bcmrpublicationresult-uris":    "The URIs pushed after the hash, as they are",
	"bcmrpublicationresult-current": "Whether it is the authhead's publication; if not, it is the newest earlier one, which may be out of date",

	// BcmrProofResult help.
	"bcmrproofresult-index":       "The index of the proven link in the authchain",
	"bcmrproofresult-merkleblock": "The proof, hex-encoded as gettxoutproof encodes one, which verifytxoutproof checks",

	// GetBestBlockResult help.
	"getbestblockresult-hash":   "Hex-encoded bytes of the best block hash",
	"getbestblockresult-height": "Height of the best block",

	// GetBestBlockCmd help.
	"getbestblock--synopsis": "Get block height and hash of best block in the main chain.",
	"getbestblock--result0":  "Get block height and hash of best block in the main chain.",

	// GetBestBlockHashCmd help.
	"getbestblockhash--synopsis": "Returns the hash of the of the best (most recent) block in the longest block chain.",
	"getbestblockhash--result0":  "The hex-encoded block hash",

	// GetBlockCmd help.
	"getblock--synopsis":   "Returns information about a block given its hash.",
	"getblock-hash":        "The hash of the block",
	"getblock-verbosity":   "Specifies whether the block data should be returned as a hex-encoded string (0), as parsed data with a slice of TXIDs (1), as parsed data with parsed transaction data and the fee of each transaction (2), or as parsed data with parsed transaction data that also includes the output spent by each input (3); a higher verbosity is treated as 3",
	"getblock--condition0": "verbosity=0",
	"getblock--condition1": "verbosity=1 or verbosity=2",
	"getblock--condition2": "verbosity>=3",
	"getblock--result0":    "Hex-encoded bytes of the serialized block",
	"getblock--result1":    "JSON object with information about the block",
	"getblock--result2":    "JSON object with information about the block and each transaction, including the output spent by each input and the fee",

	// GetBlockChainInfoCmd help.
	"getblockchaininfo--synopsis": "Returns information about the current blockchain state and the status of any active soft-fork deployments.",

	// GetBlockChainInfoResult help.
	"getblockchaininforesult-chain":                 "The name of the chain the daemon is on (testnet, mainnet, etc)",
	"getblockchaininforesult-blocks":                "The number of blocks in the best known chain",
	"getblockchaininforesult-blocks_ticks":          "The ticks (seconds) of the best block: the sum of the target intervals of the blocks up to and including it",
	"getblockchaininforesult-headers":               "The height of the best header: of the block with the most work among the tip, the best parked chain and the blocks whose validated headers the node keeps until the blocks arrive, leaving out a chain with an invalid block",
	"getblockchaininforesult-headers_ticks":         "The ticks (seconds) of the best header: the sum of the target intervals of the blocks up to and including it",
	"getblockchaininforesult-target_time":           "The target time in seconds used to mine the best block",
	"getblockchaininforesult-next_target_time":      "The target time in seconds which will be used for the next block",
	"getblockchaininforesult-upgrade_status":        "Details about the next scheduled upgrade",
	"getblockchaininforesult-bestblockhash":         "The block hash for the latest block in the main chain",
	"getblockchaininforesult-difficulty":            "The current chain difficulty",
	"getblockchaininforesult-mediantime":            "The median time from the PoV of the best block in the chain",
	"getblockchaininforesult-verificationprogress":  "An estimate for how much of the best known chain the node has verified, from 0 to 1: the number of blocks over the height of the sync peer's chain or of the best header, whichever is higher, or 0 when neither is above the genesis block",
	"getblockchaininforesult-initialblockdownload":  "Whether the node is still in its initial block download: true until the best chain is current for the first time (after the latest checkpoint, with the minimum chain work, and a tip less than 24 hours old), then false",
	"getblockchaininforesult-syncheight":            "The block height obtained from the best peer",
	"getblockchaininforesult-pruned":                "Whether the node runs with --prune, deleting blocks deeper than --prunedepth",
	"getblockchaininforesult-automatic_pruning":     "With --prune, true, as in BCHN for a node that prunes as it goes: bchd always does, by depth, and so gives no prune_target_size",
	"getblockchaininforesult-pruneheight":           "With --prune, the height of the lowest block whose data is still stored, left out while it is 0",
	"getblockchaininforesult-chainwork":             "The total cumulative work in the best chain, as 64 hexadecimal digits",
	"getblockchaininforesult-softforks":             "The status of the super-majority soft-forks",
	"getblockchaininforesult-bip9_softforks":        "JSON object describing active BIP0009 deployments",
	"getblockchaininforesult-bip9_softforks--key":   "bip9_softforks",
	"getblockchaininforesult-bip9_softforks--value": "An object describing a particular BIP009 deployment",
	"getblockchaininforesult-bip9_softforks--desc":  "The status of any defined BIP0009 soft-fork deployments",

	// UpgradeStatus help.
	"upgradestatus-name":                        "Human-readable upgrade name",
	"upgradestatus-mempool_activated":           "Whether the upgrade has activated for the mempool, that is for the next block",
	"upgradestatus-mempool_activation_mtp":      "The median time past at which the upgrade activates",
	"upgradestatus-block_preactivation_height":  "The height of the last block before the upgrade applies, or null before activation",
	"upgradestatus-block_preactivation_hash":    "The hash of the preactivation block, or null before activation",
	"upgradestatus-block_postactivation_height": "The height of the first block the upgrade applies to, or null until it is mined",
	"upgradestatus-block_postactivation_hash":   "The hash of the postactivation block, or null until it is mined",
	"upgradestatus-software_expiration_time":    "The time this build of the node expires in seconds since 1 Jan 1970 GMT; always null, as BCHD does not expire",

	// SoftForkDescription help.
	"softforkdescription-reject":  "The current activation status of the softfork",
	"softforkdescription-version": "The block version that signals enforcement of this softfork",
	"softforkdescription-id":      "The string identifier for the soft fork",
	"-status":                     "A bool which indicates if the soft fork is active",

	// TxRawResult help.
	"txrawresult-hex":                 "Hex-encoded transaction",
	"txrawresult-txid":                "The hash of the transaction",
	"txrawresult-version":             "The transaction version",
	"txrawresult-locktime":            "The transaction lock time",
	"txrawresult-vin":                 "The transaction inputs as JSON objects",
	"txrawresult-vout":                "The transaction outputs as JSON objects",
	"txrawresult-fee":                 "The transaction fee in BCH (non-coinbase txns only, only when getblock verbosity>=2 or getrawtransaction verbosity=2)",
	"txrawresult-blockhash":           "Hash of the block the transaction is part of",
	"txrawresult-confirmations":       "Number of confirmations of the block, 0 for a block off the main chain",
	"txrawresult-confirmations_ticks": "The confirmations in ticks (seconds): the sum of the target intervals of the block and of the blocks after it up to the tip, 0 for a block off the main chain",
	"txrawresult-time":                "Transaction time in seconds since 1 Jan 1970 GMT",
	"txrawresult-blocktime":           "Block time in seconds since the 1 Jan 1970 GMT",
	"txrawresult-size":                "The size of the transaction in bytes",
	"txrawresult-vsize":               "The virtual size of the transaction in bytes",
	"txrawresult-hash":                "The wtxid of the transaction",
	"txrawresult-in_active_chain":     "Whether the block is in the main chain (only when getrawtransaction is given a block hash)",

	// SearchRawTransactionsResult help.
	"searchrawtransactionsresult-hex":           "Hex-encoded transaction",
	"searchrawtransactionsresult-txid":          "The hash of the transaction",
	"searchrawtransactionsresult-hash":          "The wxtid of the transaction",
	"searchrawtransactionsresult-version":       "The transaction version",
	"searchrawtransactionsresult-locktime":      "The transaction lock time",
	"searchrawtransactionsresult-vin":           "The transaction inputs as JSON objects",
	"searchrawtransactionsresult-vout":          "The transaction outputs as JSON objects",
	"searchrawtransactionsresult-blockhash":     "Hash of the block the transaction is part of",
	"searchrawtransactionsresult-confirmations": "Number of confirmations of the block",
	"searchrawtransactionsresult-time":          "Transaction time in seconds since 1 Jan 1970 GMT",
	"searchrawtransactionsresult-blocktime":     "Block time in seconds since the 1 Jan 1970 GMT",
	"searchrawtransactionsresult-size":          "The size of the transaction in bytes",
	"searchrawtransactionsresult-vsize":         "The virtual size of the transaction in bytes",

	// GetBlockVerboseResult help.
	"getblockverboseresult-hash":                "The hash of the block (same as provided)",
	"getblockverboseresult-confirmations":       "The number of confirmations, or -1 if the block is not in the main chain",
	"getblockverboseresult-confirmations_ticks": "The confirmations in ticks (seconds): the sum of the target intervals of the block and of the blocks after it up to the tip, or -1 if the block is not in the main chain",
	"getblockverboseresult-ticks":               "The ticks (seconds) of the block: the sum of the target intervals of the blocks up to and including it",
	"getblockverboseresult-target_time":         "The target time in seconds for this block",
	"getblockverboseresult-next_target_time":    "The target time in seconds for the next block",
	"getblockverboseresult-size":                "The size of the block",
	"getblockverboseresult-height":              "The height of the block in the block chain",
	"getblockverboseresult-version":             "The block version",
	"getblockverboseresult-versionHex":          "The block version in hexadecimal",
	"getblockverboseresult-merkleroot":          "Root hash of the merkle tree",
	"getblockverboseresult-tx":                  "The transaction hashes (only when verbosity=1)",
	"getblockverboseresult-rawtx":               "The transactions as JSON objects (only when verbosity=2)",
	"getblockverboseresult-time":                "The block time in seconds since 1 Jan 1970 GMT",
	"getblockverboseresult-mediantime":          "The median time past of the block: the median of the times of the block and the 10 before it",
	"getblockverboseresult-nonce":               "The block nonce",
	"getblockverboseresult-bits":                "The bits which represent the block difficulty",
	"getblockverboseresult-difficulty":          "The proof-of-work difficulty as a multiple of the minimum difficulty",
	"getblockverboseresult-chainwork":           "The expected number of hashes needed to produce the chain up to and including the block, as 64 hexadecimal digits",
	"getblockverboseresult-nTx":                 "The number of transactions in the block",
	"getblockverboseresult-previousblockhash":   "The hash of the previous block",
	"getblockverboseresult-nextblockhash":       "The hash of the next block in the main chain (only if there is one)",
	"getblockverboseresult-strippedsize":        "Always 0, as Bitcoin Cash blocks have no witness data",
	"getblockverboseresult-shvroot":             "The root of the Simplified Header Verification commitment at the block's height, as getshv gives it (only if SHV is enabled)",

	// GetBlockVerboseTxResult help.
	"getblockverbosetxresult-hash":                "The hash of the block (same as provided)",
	"getblockverbosetxresult-confirmations":       "The number of confirmations, or -1 if the block is not in the main chain",
	"getblockverbosetxresult-confirmations_ticks": "The confirmations in ticks (seconds): the sum of the target intervals of the block and of the blocks after it up to the tip, or -1 if the block is not in the main chain",
	"getblockverbosetxresult-ticks":               "The ticks (seconds) of the block: the sum of the target intervals of the blocks up to and including it",
	"getblockverbosetxresult-target_time":         "The target time in seconds for this block",
	"getblockverbosetxresult-next_target_time":    "The target time in seconds for the next block",
	"getblockverbosetxresult-strippedsize":        "Always 0, as Bitcoin Cash blocks have no witness data",
	"getblockverbosetxresult-size":                "The size of the block",
	"getblockverbosetxresult-height":              "The height of the block in the block chain",
	"getblockverbosetxresult-version":             "The block version",
	"getblockverbosetxresult-versionHex":          "The block version in hexadecimal",
	"getblockverbosetxresult-merkleroot":          "Root hash of the merkle tree",
	"getblockverbosetxresult-tx":                  "The transactions as JSON objects, with the output spent by each input and the fee of each transaction",
	"getblockverbosetxresult-time":                "The block time in seconds since 1 Jan 1970 GMT",
	"getblockverbosetxresult-mediantime":          "The median time past of the block: the median of the times of the block and the 10 before it",
	"getblockverbosetxresult-nonce":               "The block nonce",
	"getblockverbosetxresult-bits":                "The bits which represent the block difficulty",
	"getblockverbosetxresult-difficulty":          "The proof-of-work difficulty as a multiple of the minimum difficulty",
	"getblockverbosetxresult-chainwork":           "The expected number of hashes needed to produce the chain up to and including the block, as 64 hexadecimal digits",
	"getblockverbosetxresult-nTx":                 "The number of transactions in the block",
	"getblockverbosetxresult-previousblockhash":   "The hash of the previous block",
	"getblockverbosetxresult-nextblockhash":       "The hash of the next block in the main chain (only if there is one)",
	"getblockverbosetxresult-shvroot":             "The root of the Simplified Header Verification commitment at the block's height, as getshv gives it (only if SHV is enabled)",

	// GetBlockCountCmd help.
	"getblockcount--synopsis": "Returns the number of blocks in the longest block chain.",
	"getblockcount--result0":  "The current block count",

	// GetBlockHashCmd help.
	"getblockhash--synopsis": "Returns hash of the block in best block chain at the given height.",
	"getblockhash-index":     "The block height",
	"getblockhash--result0":  "The block hash",

	// GetBlockHeaderCmd help.
	"getblockheader--synopsis":   "Returns information about a block header given its hash.",
	"getblockheader-hash":        "The hash of the block",
	"getblockheader-verbose":     "Specifies the block header is returned as a JSON object instead of hex-encoded string",
	"getblockheader--condition0": "verbose=false",
	"getblockheader--condition1": "verbose=true",
	"getblockheader--result0":    "The block header hash",

	// GetBlockHeaderVerboseResult help.
	"getblockheaderverboseresult-hash":                "The hash of the block (same as provided)",
	"getblockheaderverboseresult-confirmations":       "The number of confirmations, or -1 if the block is not in the main chain",
	"getblockheaderverboseresult-confirmations_ticks": "The confirmations in ticks (seconds): the sum of the target intervals of the block and of the blocks after it up to the tip, or -1 if the block is not in the main chain",
	"getblockheaderverboseresult-ticks":               "The ticks (seconds) of the block: the sum of the target intervals of the blocks up to and including it",
	"getblockheaderverboseresult-target_time":         "The target time in seconds for this block",
	"getblockheaderverboseresult-next_target_time":    "The target time in seconds for the next block",
	"getblockheaderverboseresult-height":              "The height of the block in the block chain",
	"getblockheaderverboseresult-version":             "The block version",
	"getblockheaderverboseresult-versionHex":          "The block version in hexadecimal",
	"getblockheaderverboseresult-merkleroot":          "Root hash of the merkle tree",
	"getblockheaderverboseresult-time":                "The block time in seconds since 1 Jan 1970 GMT",
	"getblockheaderverboseresult-mediantime":          "The median time past of the block: the median of the times of the block and the 10 before it",
	"getblockheaderverboseresult-nonce":               "The block nonce",
	"getblockheaderverboseresult-bits":                "The bits which represent the block difficulty",
	"getblockheaderverboseresult-difficulty":          "The proof-of-work difficulty as a multiple of the minimum difficulty",
	"getblockheaderverboseresult-chainwork":           "The expected number of hashes needed to produce the chain up to and including the block, as 64 hexadecimal digits",
	"getblockheaderverboseresult-nTx":                 "The number of transactions in the block, or 0 when the node doesn't have the block's data, as for a pruned block",
	"getblockheaderverboseresult-previousblockhash":   "The hash of the previous block",
	"getblockheaderverboseresult-nextblockhash":       "The hash of the next block in the main chain (only if there is one)",
	"getblockheaderverboseresult-shvroot":             "The root of the Simplified Header Verification commitment at the block's height, as getshv gives it (only if SHV is enabled)",

	// GetBlockStatsCmd help.
	"getblockstats--synopsis":    "Computes statistics of a block of the main chain, as Bitcoin Cash Node does. All amounts are in BCH. The fees and the outputs the block spends are read from its spend journal, so no transaction index is needed, but a block pruned away has no statistics.",
	"getblockstats-hashorheight": "The hash or height of the block",
	"getblockstats-stats":        "The statistics to return, by default all of them (see the result); with statistics named, an object of only those is returned",

	// GetBlockStatsResult help.
	"getblockstatsresult-avgfee":              "Average fee of the transactions but the coinbase",
	"getblockstatsresult-avgfeerate":          "Average fee rate, in BCH per byte",
	"getblockstatsresult-avgtxsize":           "Average transaction size, the coinbase not counted",
	"getblockstatsresult-blockhash":           "The block hash (to check for potential reorgs)",
	"getblockstatsresult-feerate_percentiles": "Fee rates at the 10th, 25th, 50th, 75th and 90th percentile of the size of the transactions, in BCH per byte",
	"getblockstatsresult-height":              "The height of the block",
	"getblockstatsresult-ticks":               "The ticks (seconds) of the block: the sum of the target intervals of the blocks up to and including it",
	"getblockstatsresult-ins":                 "The number of inputs, the coinbase's not counted",
	"getblockstatsresult-maxfee":              "Maximum fee in the block",
	"getblockstatsresult-maxfeerate":          "Maximum fee rate, in BCH per byte",
	"getblockstatsresult-maxtxsize":           "Maximum transaction size",
	"getblockstatsresult-medianfee":           "Truncated median fee in the block",
	"getblockstatsresult-mediantime":          "The block median time past",
	"getblockstatsresult-mediantxsize":        "Truncated median transaction size",
	"getblockstatsresult-minfee":              "Minimum fee in the block",
	"getblockstatsresult-minfeerate":          "Minimum fee rate, in BCH per byte",
	"getblockstatsresult-mintxsize":           "Minimum transaction size",
	"getblockstatsresult-outs":                "The number of outputs",
	"getblockstatsresult-subsidy":             "The block subsidy",
	"getblockstatsresult-time":                "The block time",
	"getblockstatsresult-target_time":         "The target time in seconds for this block",
	"getblockstatsresult-next_target_time":    "The target time in seconds for the next block",
	"getblockstatsresult-total_out":           "Total amount in all outputs, the coinbase's (the subsidy and fees) not counted",
	"getblockstatsresult-total_size":          "Total size of all transactions but the coinbase",
	"getblockstatsresult-totalfee":            "The fee total",
	"getblockstatsresult-txs":                 "The number of transactions, the coinbase counted",
	"getblockstatsresult-utxo_increase":       "The increase or decrease in the number of unspent outputs",
	"getblockstatsresult-utxo_size_inc":       "The increase or decrease in the size of the unspent outputs, as Bitcoin Cash Node estimates it: each output's serialized size plus 41 bytes, OP_RETURN outputs too",

	// TemplateRequest help.
	"templaterequest-mode":         "This is 'template', 'proposal', or omitted",
	"templaterequest-capabilities": "List of capabilities",
	"templaterequest-longpollid":   "The long poll ID of a job to monitor for expiration; required and valid only for long poll requests ",
	"templaterequest-sigoplimit":   "Number of signature operations allowed in blocks (this parameter is ignored)",
	"templaterequest-sizelimit":    "Number of bytes allowed in blocks (this parameter is ignored)",
	"templaterequest-maxversion":   "Highest supported block version number (this parameter is ignored)",
	"templaterequest-target":       "The desired target for the block template (this parameter is ignored)",
	"templaterequest-data":         "Hex-encoded block data (only for mode=proposal)",
	"templaterequest-workid":       "The server provided workid if provided in block template (not applicable)",

	// GetBlockTemplateResultTx help.
	"getblocktemplateresulttx-data":      "Hex-encoded transaction data (byte-for-byte)",
	"getblocktemplateresulttx-txid":      "The transaction id, the same as hash, as in BCHN",
	"getblocktemplateresulttx-hash":      "Hex-encoded transaction hash (little endian if treated as a 256-bit number)",
	"getblocktemplateresulttx-depends":   "Other transactions (by 1-based index in the 'transactions' list) that must be present in the final block if this one is",
	"getblocktemplateresulttx-fee":       "Difference in value between transaction inputs and outputs (in Satoshi)",
	"getblocktemplateresulttx-sigops":    "The number of signature checks, the same as sigchecks, under the name BCHN keeps",
	"getblocktemplateresulttx-sigchecks": "Total number of signature checks as counted for purposes of block limits",
	"getblocktemplateresulttx-size":      "The size of the transaction",

	// GetBlockTemplateResultAux help.
	"getblocktemplateresultaux-flags": "Hex-encoded byte-for-byte data to include in the coinbase signature script",

	// GetBlockTemplateResult help.
	"getblocktemplateresult-bits":                       "Hex-encoded compressed difficulty",
	"getblocktemplateresult-curtime":                    "Current time as seen by the server (recommended for block time); must fall within mintime/maxtime rules",
	"getblocktemplateresult-height":                     "Height of the block to be solved",
	"getblocktemplateresult-ticks":                      "The ticks (seconds) of the block to be solved: the sum of the target intervals of the blocks up to and including it",
	"getblocktemplateresult-target_time":                "The target time (block interval) in seconds of the block to be solved",
	"getblocktemplateresult-previousblockhash":          "Hex-encoded big-endian hash of the previous block",
	"getblocktemplateresult-sigoplimit":                 "The maximum number of signature checks allowed by the consensus rules, the same as sigchecklimit, under the name BCHN keeps",
	"getblocktemplateresult-sizelimit":                  "Number of bytes allowed in blocks",
	"getblocktemplateresult-transactions":               "Array of transactions as JSON objects",
	"getblocktemplateresult-version":                    "The block version",
	"getblocktemplateresult-coinbaseaux":                "Data that should be included in the coinbase signature script",
	"getblocktemplateresult-coinbasetxn":                "Information about the coinbase transaction",
	"getblocktemplateresult-coinbasevalue":              "Total amount available for the coinbase in Satoshi",
	"getblocktemplateresult-workid":                     "This value must be returned with result if provided (not provided)",
	"getblocktemplateresult-longpollid":                 "Identifier for long poll request which allows monitoring for expiration",
	"getblocktemplateresult-longpolluri":                "An alternate URI to use for long poll requests if provided (not provided)",
	"getblocktemplateresult-submitold":                  "Not applicable",
	"getblocktemplateresult-target":                     "Hex-encoded big-endian number which valid results must be less than",
	"getblocktemplateresult-expires":                    "Maximum number of seconds (starting from when the server sent the response) this work is valid for",
	"getblocktemplateresult-maxtime":                    "The latest block time this node accepts, in seconds since 1 Jan 1970 GMT; stays pinned at mintime while the parent's median time past is ahead of the 12-minute future-time limit",
	"getblocktemplateresult-mintime":                    "Minimum allowed time",
	"getblocktemplateresult-mutable":                    "List of mutations the server explicitly allows ('time' is omitted when mintime equals maxtime)",
	"getblocktemplateresult-noncerange":                 "Two concatenated hex-encoded big-endian 32-bit integers which represent the valid ranges of nonces the miner may scan",
	"getblocktemplateresult-capabilities":               "List of server capabilities including 'proposal' to indicate support for block proposals",
	"getblocktemplateresult-reject-reason":              "Reason the proposal was invalid as-is (only applies to proposal responses)",
	"getblocktemplateresult-sigchecktotal":              "The total number of signature checks in the block template",
	"getblocktemplateresult-sigchecklimit":              "The maximum number of signature checks allowed by the consensus rules",
	"getblocktemplateresult-default_witness_commitment": "The witness commitment itself. Will be populated if the block has witness data",

	// GetBlockTemplateCmd help.
	"getblocktemplate--synopsis": "Returns a JSON object with information necessary to construct a block to mine or accepts a proposal to validate.\n" +
		"See BIP0022 and BIP0023 for the full specification.",
	"getblocktemplate-request":     "Request object which controls the mode and several parameters",
	"getblocktemplate--condition0": "mode=template",
	"getblocktemplate--condition1": "mode=proposal, rejected",
	"getblocktemplate--condition2": "mode=proposal, accepted",
	"getblocktemplate--result1":    "An error string which represents why the proposal was rejected or nothing if accepted",

	// GetCFilterCmd help.
	"getcfilter--synopsis":  "Returns a block's committed filter given its hash.",
	"getcfilter-filtertype": "The type of filter to return (0=regular, 1=script, 2=input prefix)",
	"getcfilter-hash":       "The hash of the block",
	"getcfilter--result0":   "The block's committed filter",

	// GetCFilterHeaderCmd help.
	"getcfilterheader--synopsis":  "Returns a block's compact filter header given its hash.",
	"getcfilterheader-filtertype": "The type of filter header to return (0=regular, 1=script, 2=input prefix)",
	"getcfilterheader-hash":       "The hash of the block",
	"getcfilterheader--result0":   "The block's gcs filter header",

	// GetChainTipsCmd help.
	"getchaintips--synopsis": "Returns every tip of the block tree, as in Bitcoin Cash Node: the tip of the main chain, and each block or header off the main chain that nothing builds on, the highest first.",

	// GetChainTipsResult help.
	"getchaintipsresult-height":          "The height of the tip",
	"getchaintipsresult-ticks":           "The ticks (seconds) of the tip: the sum of the target intervals of the blocks up to and including it",
	"getchaintipsresult-hash":            "The hash of the tip",
	"getchaintipsresult-branchlen":       "The number of blocks from where the tip's branch forks off the main chain to the tip, zero for the main chain",
	"getchaintipsresult-branchlen_ticks": "The length of the branch in ticks (seconds) from where it forks off the main chain to the tip, zero for the main chain",
	"getchaintipsresult-status": "The status of the branch: 'active' for the tip of the main chain, " +
		"'valid-fork' for a branch off it whose blocks were all fully validated, " +
		"'valid-headers' for one whose blocks the node has but has not all fully validated, " +
		"'headers-only' for one whose valid headers the node has but not every block, also when it builds on a parked block, " +
		"'parked' for one with a parked block, " +
		"'invalid' for one with a block known to be invalid",

	// GetConnectionCountCmd help.
	"getconnectioncount--synopsis": "Returns the number of active connections to other peers.",
	"getconnectioncount--result0":  "The number of connections",

	// GetCurrentNetCmd help.
	"getcurrentnet--synopsis": "Get bitcoin network the server is running on.",
	"getcurrentnet--result0":  "The network identifier",

	// GetDifficultyCmd help.
	"getdifficulty--synopsis": "Returns the proof-of-work difficulty as a multiple of the minimum difficulty.",
	"getdifficulty--result0":  "The difficulty",

	// GetDSProofCmd help.
	"getdsproof--synopsis": "Returns a double spend proof, looked up by its id, by the transaction it is for (or one of its unconfirmed descendants), or by the double spent output.\n" +
		"Returns null when no proof is found.",
	"getdsproof-query":     "The proof id, a transaction id, or an outpoint object with the keys txid (string) and vout (numeric)",
	"getdsproof-verbosity": "0 or 1 returns the serialized proof and the txid, 2 (or true) returns the id, txid and outpoint, 3 adds the two spenders",
	"getdsproof-recursive": "When looking up by txid, also search the transaction's unconfirmed ancestors, depth first; a search past 1000 of them fails",
	"getdsproof--result0":  "The proof",

	// GetDSProofListCmd help.
	"getdsprooflist--synopsis":      "Lists the double spend proofs for memory pool transactions.",
	"getdsprooflist-verbosity":      "0 (or false) returns the proof ids, 1 to 3 return objects as getdsproof does",
	"getdsprooflist-includeorphans": "Also list the proofs whose transaction is not in the memory pool",
	"getdsprooflist--condition0":    "verbosity=0",
	"getdsprooflist--condition1":    "verbosity>0",
	"getdsprooflist--result0":       "The proof ids",

	// GetDSProofScoreCmd help.
	"getdsproofscore--synopsis": "Returns how far a memory pool transaction can be trusted not to be double spent.\n" +
		"1.0 means neither it nor an unconfirmed ancestor has a double spend proof and one is possible for all of them.\n" +
		"0.0 means one of them has a proof, or one of them spends an output a proof is not possible for (not pay-to-pubkey-hash).\n" +
		"0.25 means an input of one of them does not sign all inputs and outputs, or there are too many unconfirmed ancestors to check.",
	"getdsproofscore-txid":     "The hash of the memory pool transaction",
	"getdsproofscore--result0": "The score",

	// GetDSProofResult help.
	"getdsproofresult-hex":         "The serialized proof (verbosity 0 and 1)",
	"getdsproofresult-dspid":       "The proof id (verbosity 2 and 3)",
	"getdsproofresult-txid":        "The memory pool transaction spending the double spent output, or null for an orphan proof",
	"getdsproofresult-outpoint":    "The double spent output (verbosity 2 and 3)",
	"getdsproofresult-path":        "When looking up by txid with recursive set, the transactions from the one looked up to the one with the proof",
	"getdsproofresult-descendants": "The transaction with the proof and its memory pool descendants, at most the 1000 nearest (getdsproof at verbosity 1 and above only)",
	"getdsproofresult-spenders":    "The two spenders (verbosity 3)",

	// DSProofOutPoint help.
	"dsproofoutpoint-txid": "The hash of the transaction",
	"dsproofoutpoint-vout": "The index of the output",

	// DSProofSpender help.
	"dsproofspender-txversion":       "The transaction version",
	"dsproofspender-sequence":        "The input sequence number",
	"dsproofspender-locktime":        "The transaction lock time",
	"dsproofspender-hashprevoutputs": "The hash of the outpoints spent by the transaction",
	"dsproofspender-hashsequence":    "The hash of the input sequence numbers",
	"dsproofspender-hashoutputs":     "The hash of the outputs",
	"dsproofspender-pushdata":        "The data the input pushed",

	// DSProofPushData help.
	"dsproofpushdata-asm": "Disassembly of the pushes",
	"dsproofpushdata-hex": "Hex-encoded pushes",

	// GetGenerateCmd help.
	"getgenerate--synopsis": "Returns if the server is set to generate coins (mine) or not.",
	"getgenerate--result0":  "True if mining, false if not",

	// GetHashesPerSecCmd help.
	"gethashespersec--synopsis": "Returns a recent hashes per second performance measurement while generating coins (mining).",
	"gethashespersec--result0":  "The number of hashes per second",

	// InfoChainResult help.
	"infochainresult-version":         "The version of the server",
	"infochainresult-protocolversion": "The latest supported protocol version",
	"infochainresult-blocks":          "The number of blocks processed",
	"infochainresult-timeoffset":      "The time offset",
	"infochainresult-connections":     "The number of connected peers",
	"infochainresult-proxy":           "The proxy used by the server",
	"infochainresult-difficulty":      "The current target difficulty",
	"infochainresult-testnet":         "Whether or not server is on a public test network (testnet3, testnet4 or chipnet)",
	"infochainresult-relayfee":        "The minimum relay fee for transactions in BTC/KB",
	"infochainresult-errors":          "Any current errors",

	// InfoWalletResult help.
	"infowalletresult-version":         "The version of the server",
	"infowalletresult-protocolversion": "The latest supported protocol version",
	"infowalletresult-walletversion":   "The version of the wallet server",
	"infowalletresult-balance":         "The total bitcoin balance of the wallet",
	"infowalletresult-blocks":          "The number of blocks processed",
	"infowalletresult-timeoffset":      "The time offset",
	"infowalletresult-connections":     "The number of connected peers",
	"infowalletresult-proxy":           "The proxy used by the server",
	"infowalletresult-difficulty":      "The current target difficulty",
	"infowalletresult-testnet":         "Whether or not server is using testnet",
	"infowalletresult-keypoololdest":   "Seconds since 1 Jan 1970 GMT of the oldest pre-generated key in the key pool",
	"infowalletresult-keypoolsize":     "The number of new keys that are pre-generated",
	"infowalletresult-unlocked_until":  "The timestamp in seconds since 1 Jan 1970 GMT that the wallet is unlocked for transfers, or 0 if the wallet is locked",
	"infowalletresult-paytxfee":        "The transaction fee set in BTC/KB",
	"infowalletresult-relayfee":        "The minimum relay fee for transactions in BTC/KB",
	"infowalletresult-errors":          "Any current errors",

	// GetHeadersCmd help.
	"getheaders--synopsis":     "Returns block headers starting with the first known block hash from the request",
	"getheaders-blocklocators": "JSON array of hex-encoded hashes of blocks.  Headers are returned starting from the first known hash in this list",
	"getheaders-hashstop":      "Block hash to stop including block headers for; if not found, all headers to the latest known block are returned.",
	"getheaders--result0":      "Serialized block headers of all located blocks, limited to some arbitrary maximum number of hashes (currently 2000, which matches the wire protocol headers message, but this is not guaranteed)",

	// GetIndexInfoCmd help.
	"getindexinfo--synopsis":       "Returns the status of one or all of the indexes the node runs: txindex, addrindex, cfindex, scriptfilterindex, rpafilterindex, slpindex and bcmrindex, each named as the option that enables or drops it.",
	"getindexinfo-indexname":       "Only the index of this name, or none if the node doesn't run it; an empty name lists all of them",
	"getindexinfo--result0--desc":  "The status of each index, keyed by its name",
	"getindexinfo--result0--key":   "The name of the index",
	"getindexinfo--result0--value": "The status of the index",

	// GetIndexInfoResult help.
	"getindexinforesult-synced":            "Whether the index has indexed the best block of the chain, and for the BCMR index whether its walker has also walked behind every publication",
	"getindexinforesult-best_block_height": "The height of the latest block the index has indexed, or, for an index that starts after a later block, that block's height until the chain reaches it",
	"getindexinforesult-best_block_ticks":  "The ticks (seconds) of the latest block the index has indexed, or 0 until the chain reaches an index that starts after a later block",

	// GetInfoCmd help.
	"getinfo--synopsis": "Returns a JSON object containing various state info.",

	// GetMempoolEntryCmd help.
	"getmempoolentry--synopsis": "Returns the memory pool entry of a transaction, as getrawmempool gives it when verbose is true.",
	"getmempoolentry-txid":      "The hash of the transaction, which must be in the memory pool",

	// GetMempoolInfoCmd help.
	"getmempoolinfo--synopsis": "Returns memory pool information.\n" +
		"BCHN's usage and maxmempool are not given, since bchd neither counts the memory its memory pool uses nor limits it.",

	// GetMempoolInfoResult help.
	"getmempoolinforesult-loaded":             "Whether the mempool is loaded, always true since bchd does not keep the mempool on disk",
	"getmempoolinforesult-bytes":              "Size in bytes of the mempool",
	"getmempoolinforesult-size":               "Number of transactions in the mempool",
	"getmempoolinforesult-mempoolminfee":      "Minimum fee rate in BCH/kB for a transaction to be accepted, the minimum relay fee rate since the mempool has no size limit",
	"getmempoolinforesult-minrelaytxfee":      "Minimum relay fee rate in BCH/kB for transactions",
	"getmempoolinforesult-permitbaremultisig": "Whether the mempool accepts transactions with bare multisig outputs",
	"getmempoolinforesult-maxdatacarriersize": "Maximum total size in bytes of the data outputs of a transaction in the mempool",
	"getmempoolinforesult-total_fee":          "Total fee of the transactions in the mempool in BCH",

	// GetMiningInfoResult help.
	"getmininginforesult-blocks":               "Height of the latest best block",
	"getmininginforesult-blocks_ticks":         "The ticks (seconds) of the latest best block: the sum of the target intervals of the blocks up to and including it",
	"getmininginforesult-currentblocksize":     "Size of the latest best block",
	"getmininginforesult-currentblocktx":       "Number of transactions in the latest best block",
	"getmininginforesult-difficulty":           "Current target difficulty",
	"getmininginforesult-miningblocksizelimit": "The most bytes a block on the tip is built with: blockmaxsize scaled to the interval of the next block, but no more than the block size limit",
	"getmininginforesult-target_time":          "The target time in seconds used to mine the latest best block",
	"getmininginforesult-next_target_time":     "The target time in seconds which will be used for the next block",
	"getmininginforesult-errors":               "Any current errors",
	"getmininginforesult-generate":             "Whether or not server is set to generate coins",
	"getmininginforesult-genproclimit":         "Number of processors to use for coin generation (-1 when disabled)",
	"getmininginforesult-hashespersec":         "Recent hashes per second performance measurement while generating coins",
	"getmininginforesult-networkhashps":        "Estimated network hashes per second for the most recent blocks",
	"getmininginforesult-pooledtx":             "Number of transactions in the memory pool",
	"getmininginforesult-testnet":              "Whether or not server is on a public test network (testnet3, testnet4 or chipnet)",

	// GetMiningInfoCmd help.
	"getmininginfo--synopsis": "Returns a JSON object containing mining-related information.",

	// GetNetworkHashPSCmd help.
	"getnetworkhashps--synopsis": "Returns the estimated network hashes per second for the block heights provided by the parameters.",
	"getnetworkhashps-blocks":    "The number of blocks, or -1 for blocks since last difficulty change",
	"getnetworkhashps-height":    "Perform estimate ending with this height or -1 for current best chain block height",
	"getnetworkhashps--result0":  "Estimated hashes per second",

	// GetNetworkInfo help.
	"getnetworkinfo--synopsis": "Returns an object containing various state info regarding P2P networking.",

	// GetNetworkInfoResult help.
	"getnetworkinforesult-version":         "The server version",
	"getnetworkinforesult-subversion":      "The server subversion string",
	"getnetworkinforesult-protocolversion": "The protocol version",
	"getnetworkinforesult-localservices":   "The services we offer to the network",
	"getnetworkinforesult-localrelay":      "True if transaction relay is requested from peers",
	"getnetworkinforesult-timeoffset":      "The time offset",
	"getnetworkinforesult-connections":     "The number of connections",
	"getnetworkinforesult-networkactive":   "Whether p2p networking is enabled",
	"getnetworkinforesult-networks":        "Information per network",
	"getnetworkinforesult-relayfee":        "Minimum relay fee for transactions in BTC/kB",
	"getnetworkinforesult-incrementalfee":  "Minimum fee increment for mempool limiting or BIP 125 replacement in BTC/kB",
	"getnetworkinforesult-localaddresses":  "List of local addresses",
	"getnetworkinforesult-warnings":        "Any network and blockchain warnings",

	// NetworksResult help.
	"networksresult-name":                        "The network (ipv4, ipv6 or onion)",
	"networksresult-limited":                     "Always false, as bchd has no option like BCHN's -onlynet to limit the networks",
	"networksresult-reachable":                   "Whether the network is reachable",
	"networksresult-proxy":                       "The proxy used for this network, or empty if none",
	"networksresult-proxy_randomize_credentials": "Whether randomized credentials are used",

	// LocalAddressesResult help.
	"localaddressesresult-address": "The network address",
	"localaddressesresult-port":    "The network port",
	"localaddressesresult-score":   "The relative score",

	// GetNetTotalsCmd help.
	"getnettotals--synopsis": "Returns a JSON object containing network traffic statistics.",

	// GetNetTotalsResult help.
	"getnettotalsresult-totalbytesrecv": "Total bytes received",
	"getnettotalsresult-totalbytessent": "Total bytes sent",
	"getnettotalsresult-timemillis":     "Number of milliseconds since 1 Jan 1970 GMT",

	// GetPeerInfoResult help.
	"getpeerinforesult-id":             "A unique node ID",
	"getpeerinforesult-addr":           "The ip address and port of the peer",
	"getpeerinforesult-addrlocal":      "Local address",
	"getpeerinforesult-services":       "Services bitmask which represents the services supported by the peer",
	"getpeerinforesult-servicesStr":    "Services string which represents the services supported by the peer",
	"getpeerinforesult-relaytxes":      "Peer has requested transactions be relayed to it",
	"getpeerinforesult-lastsend":       "Time the last message was received in seconds since 1 Jan 1970 GMT",
	"getpeerinforesult-lastrecv":       "Time the last message was sent in seconds since 1 Jan 1970 GMT",
	"getpeerinforesult-bytessent":      "Total bytes sent",
	"getpeerinforesult-bytesrecv":      "Total bytes received",
	"getpeerinforesult-conntime":       "Time the connection was made in seconds since 1 Jan 1970 GMT",
	"getpeerinforesult-timeoffset":     "The time offset of the peer",
	"getpeerinforesult-pingtime":       "Number of microseconds the last ping took",
	"getpeerinforesult-pingwait":       "Number of microseconds a queued ping has been waiting for a response",
	"getpeerinforesult-version":        "The protocol version of the peer",
	"getpeerinforesult-subver":         "The user agent of the peer",
	"getpeerinforesult-inbound":        "Whether or not the peer is an inbound connection",
	"getpeerinforesult-startingheight": "The latest block height the peer knew about when the connection was established",
	"getpeerinforesult-currentheight":  "The current height of the peer",
	"getpeerinforesult-banscore":       "The ban score",
	"getpeerinforesult-whitelisted":    "Peer IP is whitelisted",
	"getpeerinforesult-feefilter":      "The requested minimum fee a transaction must have to be announced to the peer",
	"getpeerinforesult-syncnode":       "Whether or not the peer is the sync peer",

	// GetPeerInfoCmd help.
	"getpeerinfo--synopsis": "Returns data about each connected network peer as an array of json objects.",

	// MempoolFeesResult help.
	"mempoolfeesresult-base":     "Transaction fee in BCH",
	"mempoolfeesresult-modified": "Transaction fee with fee deltas in BCH, the same as the fee since bchd has no fee deltas",

	// GetRawMempoolVerboseResult help.
	"getrawmempoolverboseresult-fees":             "The fees of the transaction as a JSON object",
	"getrawmempoolverboseresult-spentby":          "Unconfirmed transactions spending outputs of this transaction",
	"getrawmempoolverboseresult-size":             "Transaction size in bytes",
	"getrawmempoolverboseresult-fee":              "Transaction fee in bitcoins",
	"getrawmempoolverboseresult-time":             "Local time transaction entered pool in seconds since 1 Jan 1970 GMT",
	"getrawmempoolverboseresult-height":           "Block height when transaction entered the pool",
	"getrawmempoolverboseresult-startingpriority": "Deprecated, always 0",
	"getrawmempoolverboseresult-currentpriority":  "Deprecated, always 0",
	"getrawmempoolverboseresult-depends":          "Unconfirmed transactions used as inputs for this transaction",
	"getrawmempoolverboseresult-vsize":            "The virtual size of a transaction",

	// GetRawMempoolCmd help.
	"getrawmempool--synopsis":   "Returns information about all of the transactions currently in the memory pool.",
	"getrawmempool-verbose":     "Returns a JSON object with an entry for each transaction hash when true or an array of transaction hashes when false",
	"getrawmempool--condition0": "verbose=false",
	"getrawmempool--condition1": "verbose=true, the entry for each transaction hash",
	"getrawmempool--result0":    "Array of transaction hashes",

	// GetRawTransactionCmd help.
	"getrawtransaction--synopsis": "Returns information about a transaction given its hash.\n" +
		"Without a block hash the transaction is looked for in the memory pool and then, with --txindex, in the block chain.\n" +
		"With a block hash only that block is searched, so the transaction index is not needed.",
	"getrawtransaction-txid":        "The hash of the transaction",
	"getrawtransaction-verbose":     "The verbosity level: 0 or false for a hex-encoded string, 1 or true for a JSON object, and 2 for a JSON object with the output each input spends and the fee",
	"getrawtransaction-blockhash":   "The hash of the block in which to look for the transaction, or \"\" to look as without one",
	"getrawtransaction-patterns":    "Byte code patterns are not supported, so only false is accepted",
	"getrawtransaction--condition0": "verbose=0",
	"getrawtransaction--condition1": "verbose=1 or verbose=2",
	"getrawtransaction--result0":    "Hex-encoded bytes of the serialized transaction",

	// GetSHVCmd help.
	"getshv--synopsis": "Returns the proof of Simplified Header Verification (CHIP-2026-02) that the main chain's block selected by blockheightorhash is in the commitment at commitmentheight, the Merkle Mountain Range of the block hashes up to that height.\n" +
		"Fails with code -1 when the node runs with --noshv.",
	"getshv-type":              `The proof's target: "root" for the root of the commitment, which is Bitcoin's Merkle root over the block hashes, or "peak" for the peak of the block's mountain`,
	"getshv-commitmentheight":  "The height of the commitment's last block",
	"getshv-blockheightorhash": "The height (numeric) or 64-character hex hash (string) of the main-chain block to prove, at most commitment_height",
	"getshv--result0":          "The block's header, height, proof, target and commitment hash",

	// GetSHVResult help.
	"getshvresult-branch":         "The siblings on the path from the block's hash up to the target, from the bottom up",
	"getshvresult-header":         "The hex-encoded block header, which hashes to the leaf proven",
	"getshvresult-blockheight":    "The height of the proven block on the main chain",
	"getshvresult-root":           "The root of the commitment (only for type root)",
	"getshvresult-peak":           "The peak of the block's mountain (only for type peak)",
	"getshvresult-commitmenthash": "The hash of the main chain's block at commitment_height",

	// GetTxOutResult help.
	"gettxoutresult-bestblock":           "The hash of the best block",
	"gettxoutresult-confirmations":       "The number of confirmations",
	"gettxoutresult-confirmations_ticks": "The confirmations in ticks (seconds): the sum of the target intervals of the block and of the blocks after it up to the tip, 0 for an output of a mempool transaction",
	"gettxoutresult-value":               "The transaction amount in BTC",
	"gettxoutresult-scriptPubKey":        "The public key script used to pay coins as a JSON object",
	"gettxoutresult-tokenData":           "The CashTokens data as a JSON object (only if the output carries a token)",
	"gettxoutresult-version":             "The transaction version",
	"gettxoutresult-coinbase":            "Whether or not the transaction is a coinbase",

	// GetTxOutCmd help.
	"gettxout--synopsis":      "Returns information about an unspent transaction output.",
	"gettxout-txid":           "The hash of the transaction",
	"gettxout-vout":           "The index of the output",
	"gettxout-includemempool": "Include the mempool when true, so that the outputs of its transactions are found and the outputs they spend are not",

	// ScantxoutsetCmd help.
	"scantxoutset--synopsis":                        "Scans the unspent transaction output set for entries that match the given output descriptors, with no index, as BCHN does.  Disabled unless the node runs with --scantxoutset, and only callers allowed by --scantxoutsetallowip (loopback by default) are answered.  Behind a reverse proxy every caller has the address of the proxy.  The caller names the scripts it looks for, so this call is for clients the operator runs against their own node.",
	"scantxoutset-action":                           "The action to execute: \"start\" starts a scan and returns its result, \"abort\" aborts the running scan and returns whether one was running, and \"status\" returns the progress of the running scan, or null when none is running",
	"scantxoutset-scanobjects":                      "Array of scan objects, for \"start\".  Each is a string descriptor or an object with a descriptor and an optional range",
	"scantxoutset--condition0":                      "action=start",
	"scantxoutset--condition1":                      "action=status, scan in progress",
	"scantxoutset--condition2":                      "action=abort",
	"scantxoutset--condition3":                      "action=status, no scan in progress",
	"scantxoutset--result2":                         "Whether a scan was running to be aborted",
	"scantxoutsetresult-success":                    "Whether the scan finished; false when it was aborted",
	"scantxoutsetresult-searched_items":             "How many unspent outputs were visited",
	"scantxoutsetresult-height":                     "The height of the tip whose unspent output set was scanned",
	"scantxoutsetresult-ticks":                      "The ticks (seconds) of that tip: the sum of the target intervals of the blocks up to and including it",
	"scantxoutsetresult-bestblock":                  "The hash of that tip",
	"scantxoutsetresult-unspents":                   "The unspent outputs found",
	"scantxoutsetresult-total_amount":               "The total amount of all found unspent outputs in BCH",
	"scantxoutsetresult-token_total_amounts":        "The total fungible amount of each token category found.  Only fungible amounts are counted: a category of which only NFTs without a fungible amount were found is absent, and the field too when there is no other",
	"scantxoutsetresult-token_total_amounts--key":   "category",
	"scantxoutsetresult-token_total_amounts--value": "n",
	"scantxoutsetresult-token_total_amounts--desc":  "A token category ID, hex-encoded in the same byte order as a transaction hash, and the total fungible amount of it as a decimal string",
	"scantxoutsetunspent-txid":                      "The hash of the transaction",
	"scantxoutsetunspent-vout":                      "The index of the output",
	"scantxoutsetunspent-scriptPubKey":              "The locking script of the output, hex-encoded",
	"scantxoutsetunspent-amount":                    "The amount of the output in BCH",
	"scantxoutsetunspent-coinbase":                  "Whether the output is of a coinbase transaction",
	"scantxoutsetunspent-height":                    "The height of the block holding the output",
	"scantxoutsetunspent-ticks":                     "The ticks (seconds) of that block: the sum of the target intervals of the blocks up to and including it",
	"scantxoutsetunspent-blockhash":                 "The hash of that block",
	"scantxoutsetunspent-confirmations":             "The number of confirmations of the output when the scan was done",
	"scantxoutsetunspent-confirmations_ticks":       "The confirmations in ticks (seconds): the sum of the target intervals of the block and of the blocks after it up to the tip",
	"scantxoutsetunspent-tokenData":                 "The CashTokens data as a JSON object (only if the output carries a token)",
	"scantxoutsetstatusresult-progress":             "How far the running scan has got, in percent",
	"scantxoutsetscanobject-desc":                   "An output descriptor: raw(<hex script>), addr(<address>), combo(<key>), pk(<key>), pkh(<key>), multi(<n>,<key>,...) of up to 3 keys, sh() around pk(), pkh() or a multi() of up to 20 keys, or tok(<category>).  A key is a public key in hex, a WIF key or an extended key, with an optional origin and, for an extended key, a derivation path and trailing wildcard",
	"scantxoutsetscanobject-range":                  "For a ranged descriptor, the highest wildcard index to derive, from 0 (default 1000); ignored for a descriptor without a wildcard",

	// GetTxOutProofCmd help.
	"gettxoutproof--synopsis": "Returns hex encoded merkle proof for a given transaction set",
	"gettxoutproof-txids":     "A list of transaction hashes to generate proof for",
	"gettxoutproof-blockhash": "The block hash the transactions are in; without it the block is found with the transaction index, or else from an unspent output of the first transaction",
	"gettxoutproof--result0":  "Hex encoded merkle proof",

	// VerifyTxOutProofCmd help.
	"verifytxoutproof--synopsis": "Verifies that a proof points to a transaction in a block, returning the transaction it commits to and throwing an RPC error if the block is not in our best chain",
	"verifytxoutproof-proof":     "The hex-encoded proof generated by gettxoutproof",
	"verifytxoutproof--result0":  "Serialized list of txid(s) which the proof commits to, or empty array if the proof is invalid",

	// HelpCmd help.
	"help--synopsis":   "Returns a list of all commands or help for a specified command.",
	"help-command":     "The command to retrieve help for",
	"help--condition0": "no command provided",
	"help--condition1": "command specified",
	"help--result0":    "List of commands",
	"help--result1":    "Help for specified command",

	// PingCmd help.
	"ping--synopsis": "Queues a ping to be sent to each connected peer.\n" +
		"Ping times are provided by getpeerinfo via the pingtime and pingwait fields.",

	// SearchRawTransactionsCmd help.
	"searchrawtransactions--synopsis": "Returns raw data for transactions involving the passed address.\n" +
		"Returned transactions are pulled from both the database, and transactions currently in the mempool.\n" +
		"Transactions pulled from the mempool will have the 'confirmations' field set to 0.\n" +
		"Usage of this RPC requires the optional --addrindex flag to be activated, otherwise all responses will simply return with an error stating the address index has not yet been built.\n" +
		"Similarly, until the address index has caught up with the current best height, all requests will return an error response in order to avoid serving stale data.",
	"searchrawtransactions-address":     "The Bitcoin address to search for",
	"searchrawtransactions-verbose":     "Specifies the transaction is returned as a JSON object instead of hex-encoded string",
	"searchrawtransactions--condition0": "verbose=0",
	"searchrawtransactions--condition1": "verbose=1",
	"searchrawtransactions-skip":        "The number of leading transactions to leave out of the final response",
	"searchrawtransactions-count":       "The maximum number of transactions to return (at most 10000)",
	"searchrawtransactions-vinextra":    "Specify that extra data from previous output will be returned in vin",
	"searchrawtransactions-reverse":     "Specifies that the transactions should be returned in reverse chronological order",
	"searchrawtransactions-filteraddrs": "Address list.  Only inputs or outputs with matching address will be returned",
	"searchrawtransactions--result0":    "Hex-encoded serialized transaction",

	// SendRawTransactionCmd help.
	"sendrawtransaction--synopsis": "Submits the serialized, hex-encoded transaction to the local peer and relays it to the network.\n" +
		"A transaction already in the mempool is relayed again.\n" +
		"A rejected transaction fails with code -26 and, as in BCHN, the reason, the description and the reject code.",
	"sendrawtransaction-hextx":         "Serialized, hex-encoded signed transaction",
	"sendrawtransaction-allowhighfees": "Allow a fee above the --maxtxfee option",
	"sendrawtransaction--result0":      "The hash of the transaction",

	// TestMempoolAcceptCmd help.
	"testmempoolaccept--synopsis":     "Returns whether the raw transaction would be accepted by the mempool, without adding it.",
	"testmempoolaccept-rawtxs":        "An array with exactly one serialized, hex-encoded transaction",
	"testmempoolaccept-allowhighfees": "Allow a fee above the --maxtxfee option",

	// TestMempoolAcceptResult help.
	"testmempoolacceptresult-txid":           "The hash of the transaction",
	"testmempoolacceptresult-allowed":        "Whether the mempool would accept the transaction",
	"testmempoolacceptresult-size":           "The serialized size of the transaction in bytes (only present when allowed)",
	"testmempoolacceptresult-vsize":          "The size used for fee calculations, which is larger than the size for transactions with many signature checks (only present when allowed)",
	"testmempoolacceptresult-fees":           "The fees of the transaction (only present when allowed)",
	"testmempoolacceptresult-reject-reason":  "The reject code and BCHN's short reason, such as 18: txn-mempool-conflict, or missing-inputs (only present when not allowed)",
	"testmempoolacceptresult-reject-details": "The reason followed by the description (only present when not allowed, except for missing inputs)",

	// TestMempoolAcceptFees help.
	"testmempoolacceptfees-base":              "The fee of the transaction in BCH",
	"testmempoolacceptfees-effective-feerate": "The fee rate in BCH per kB of virtual size",

	// ReconsiderBlockCmd
	"reconsiderblock--synopsis": "Reconsider a block for validation.",
	"reconsiderblock-blockhash": "Hash of the block you want to reconsider",

	// FinalizeBlockCmd
	"finalizeblock--synopsis": "Treats a block as final, so that the chain can't be reorganized below it.\n" +
		"When the block is not in the main chain, the main chain is disconnected down to the fork point and the block's chain is connected.\n" +
		"Used on a chain with less work, this takes the node out of consensus.",
	"finalizeblock-blockhash": "Hash of the block to finalize",

	// GetFinalizedBlockHashCmd
	"getfinalizedblockhash--synopsis": "Returns the hash of the finalized block, below which the chain can't be reorganized, or an empty string if no block is finalized.",
	"getfinalizedblockhash--result0":  "The hex-encoded block hash, or an empty string",

	// InvalidateBlockCmd
	"invalidateblock--synopsis": "Invalidate a block.",
	"invalidateblock-blockhash": "Hash of the block you want to invalidate",

	// ParkBlockCmd
	"parkblock--synopsis": "Parks a block, so that its chain is not connected until it has enough more work than the main chain or is unparked.\n" +
		"When the block is in the main chain, the main chain is disconnected down to its parent.\n" +
		"While automatic unparking is on, the default, the block's chain is connected again at once, since the main chain then has no work past the fork, so a parked block only stays off with --noautomaticunparking.\n" +
		"A block of which the node only has the header can be parked too, and is then parked when it arrives.",
	"parkblock-blockhash": "Hash of the block to park",

	// UnparkBlockCmd
	"unparkblock--synopsis": "Unparks a block, the blocks between it and the main chain, and the blocks built on it, and connects the best chain among them if it has more work than the main chain.  A block of which the node only has the header can be given too.",
	"unparkblock-blockhash": "Hash of the block to unpark",

	// SetGenerateCmd help.
	"setgenerate--synopsis":    "Set the server to generate coins (mine) or not.",
	"setgenerate-generate":     "Use true to enable generation, false to disable it",
	"setgenerate-genproclimit": "The number of processors (cores) to limit generation to or -1 for default",

	// StopCmd help.
	"stop--synopsis": "Shutdown bchd.",
	"stop--result0":  "The string 'bchd stopping.'",

	// SubmitBlockOptions help.
	"submitblockoptions-workid": "This parameter is currently ignored",

	// SubmitBlockCmd help.
	"submitblock--synopsis":   "Attempts to submit a new serialized, hex-encoded block to the network.",
	"submitblock-hexblock":    "Serialized, hex-encoded block",
	"submitblock-options":     "This parameter is currently ignored",
	"submitblock--condition0": "Block successfully submitted",
	"submitblock--condition1": "Block not accepted",
	"submitblock--result1":    "The BIP22 reason the block was not accepted, such as duplicate, inconclusive for a valid block that is not on the main chain, or the reason it is invalid",

	// ValidateAddressResult help.
	"validateaddresschainresult-isvalid":      "Whether or not the address is valid",
	"validateaddresschainresult-address":      "The address validated, as a cashaddr, in its token-aware form for a token-aware cashaddr; a legacy address is shown as the cashaddr of the same destination, as in BCHN, and a public key as the cashaddr of its key hash (only when isvalid is true)",
	"validateaddresschainresult-scriptPubKey": "The hex-encoded script the address pays to (only when isvalid is true)",
	"validateaddresschainresult-isscript":     "Whether the address pays to a script (only when isvalid is true)",
	"validateaddresschainresult-istokenaware": "Whether the address is a token-aware cashaddr, which signals that it can receive CashTokens (only when isvalid is true)",

	// ValidateAddressCmd help.
	"validateaddress--synopsis": "Verify an address is valid.",
	"validateaddress-address":   "Bitcoin address to validate",

	// VerifyChainCmd help.
	"verifychain--synopsis": "Verifies the block chain database.\n" +
		"The actual checks performed by the checklevel parameter are implementation specific.\n" +
		"For bchd this is:\n" +
		"checklevel=0 - Look up each block and ensure it can be loaded from the database.\n" +
		"checklevel=1 - Perform basic context-free sanity checks on each block.",
	"verifychain-checklevel": "How thorough the block verification is",
	"verifychain-checkdepth": "The number of blocks to check",
	"verifychain--result0":   "Whether or not the chain verified",

	// VerifyMessageCmd help.
	"verifymessage--synopsis": "Verify a signed message.",
	"verifymessage-address":   "The P2PKH address, cashaddr or legacy, to use for the signature",
	"verifymessage-signature": "The base-64 encoded signature provided by the signer",
	"verifymessage-message":   "The signed message",
	"verifymessage--result0":  "Whether or not the signature verified",

	// -------- Websocket-specific help --------

	// Session help.
	"session--synopsis":       "Return details regarding a websocket client's current connection session.",
	"sessionresult-sessionid": "The unique session ID for a client's websocket connection.",

	// NotifyBlocksCmd help.
	"notifyblocks--synopsis": "Request notifications for whenever a block is connected or disconnected from the main (best) chain.",

	// StopNotifyBlocksCmd help.
	"stopnotifyblocks--synopsis": "Cancel registered notifications for whenever a block is connected or disconnected from the main (best) chain.",

	// NotifyNewTransactionsCmd help.
	"notifynewtransactions--synopsis": "Send either a txaccepted or a txacceptedverbose notification when a new transaction is accepted into the mempool.",
	"notifynewtransactions-verbose":   "Specifies which type of notification to receive. If verbose is true, then the caller receives txacceptedverbose, otherwise the caller receives txaccepted",

	// StopNotifyNewTransactionsCmd help.
	"stopnotifynewtransactions--synopsis": "Stop sending either a txaccepted or a txacceptedverbose notification when a new transaction is accepted into the mempool.",

	// NotifyDSProofsCmd help.
	"notifydsproofs--synopsis": "Send a dsproof notification when a double spend proof becomes associated with a memory pool transaction.\n" +
		"The proofs already in the memory pool are sent when the client subscribes, not when it calls again while subscribed, so a proof that arrives while subscribing can be sent twice.",
	"notifydsproofs-verbosity": "0 or 1 sends the serialized proof and the txid, 2 (the default) the id, txid and outpoint, 3 adds the two spenders, as getdsproof does",

	// StopNotifyDSProofsCmd help.
	"stopnotifydsproofs--synopsis": "Stop sending dsproof notifications.",

	// NotifyReceivedCmd help.
	"notifyreceived--synopsis": "Send a recvtx notification when a transaction added to mempool or appears in a newly-attached block contains a txout pkScript sending to any of the passed addresses.\n" +
		"Matching outpoints are automatically registered for redeemingtx notifications.",
	"notifyreceived-addresses": "List of address to receive notifications about",

	// StopNotifyReceivedCmd help.
	"stopnotifyreceived--synopsis": "Cancel registered receive notifications for each passed address.",
	"stopnotifyreceived-addresses": "List of address to cancel receive notifications for",

	// OutPoint help.
	"outpoint-hash":  "The hex-encoded bytes of the outpoint hash",
	"outpoint-index": "The index of the outpoint",

	// NotifySpentCmd help.
	"notifyspent--synopsis": "Send a redeemingtx notification when a transaction spending an outpoint appears in mempool (if relayed to this bchd instance) and when such a transaction first appears in a newly-attached block.",
	"notifyspent-outpoints": "List of transaction outpoints to monitor.",

	// StopNotifySpentCmd help.
	"stopnotifyspent--synopsis": "Cancel registered spending notifications for each passed outpoint.",
	"stopnotifyspent-outpoints": "List of transaction outpoints to stop monitoring.",

	// LoadTxFilterCmd help.
	"loadtxfilter--synopsis": "Load, add to, or reload a websocket client's transaction filter for mempool transactions, new blocks and rescanblocks.",
	"loadtxfilter-reload":    "Load a new filter instead of adding data to an existing one",
	"loadtxfilter-addresses": "Array of addresses to add to the transaction filter",
	"loadtxfilter-outpoints": "Array of outpoints to add to the transaction filter",

	// Rescan help.
	"rescan--synopsis": "Rescan block chain for transactions to addresses.\n" +
		"When the endblock parameter is omitted, the rescan continues through the best block in the main chain.\n" +
		"Rescan results are sent as recvtx and redeemingtx notifications.\n" +
		"This call returns once the rescan completes.",
	"rescan-beginblock": "Hash of the first block to begin rescanning",
	"rescan-addresses":  "List of addresses to include in the rescan",
	"rescan-outpoints":  "List of transaction outpoints to include in the rescan",
	"rescan-endblock":   "Hash of final block to rescan",

	// RescanBlocks help.
	"rescanblocks--synopsis":   "Rescan blocks for transactions matching the loaded transaction filter.",
	"rescanblocks-blockhashes": "List of hashes to rescan.  Each next block must be a child of the previous.",
	"rescanblocks--result0":    "List of matching blocks.",

	// RescannedBlock help.
	"rescannedblock-hash":         "Hash of the matching block.",
	"rescannedblock-transactions": "List of matching transactions, serialized and hex-encoded.",

	// Uptime help.
	"uptime--synopsis": "Returns the total uptime of the server.",
	"uptime--result0":  "The number of seconds that the server has been running",

	// Version help.
	"version--synopsis":       "Returns the JSON-RPC API version (semver)",
	"version--result0--desc":  "Version objects keyed by the program or API name",
	"version--result0--key":   "Program or API name",
	"version--result0--value": "Object containing the semantic version",

	// VersionResult help.
	"versionresult-versionstring": "The JSON-RPC API version (semver)",
	"versionresult-major":         "The major component of the JSON-RPC API version",
	"versionresult-minor":         "The minor component of the JSON-RPC API version",
	"versionresult-patch":         "The patch component of the JSON-RPC API version",
	"versionresult-prerelease":    "Prerelease info about the current build",
	"versionresult-buildmetadata": "Metadata about the current build",
}

// rpcResultTypes specifies the result types that each RPC command can return.
// This information is used to generate the help.  Each result type must be a
// pointer to the type (or nil to indicate no return value).
var rpcResultTypes = map[string][]interface{}{
	"addnode":               nil,
	"clearbanned":           nil,
	"listbanned":            {(*[]btcjson.ListBannedResult)(nil)},
	"listbcmridentities":    {(*btcjson.ListBcmrIdentitiesResult)(nil)},
	"setban":                nil,
	"createrawtransaction":  {(*string)(nil)},
	"debuglevel":            {(*string)(nil), (*string)(nil)},
	"decoderawtransaction":  {(*btcjson.TxRawDecodeResult)(nil)},
	"decodescript":          {(*btcjson.DecodeScriptResult)(nil)},
	"estimatefee":           {(*float64)(nil)},
	"finalizeblock":         nil,
	"generate":              {(*[]string)(nil)},
	"getaddednodeinfo":      {(*[]string)(nil), (*[]btcjson.GetAddedNodeInfoResult)(nil)},
	"getbcmridentity":       {(*btcjson.GetBcmrIdentityResult)(nil)},
	"getbestblock":          {(*btcjson.GetBestBlockResult)(nil)},
	"getbestblockhash":      {(*string)(nil)},
	"getblock":              {(*string)(nil), (*btcjson.GetBlockVerboseResult)(nil), (*btcjson.GetBlockVerboseTxResult)(nil)},
	"getblockcount":         {(*int64)(nil)},
	"getblockhash":          {(*string)(nil)},
	"getblockheader":        {(*string)(nil), (*btcjson.GetBlockHeaderVerboseResult)(nil)},
	"getblockstats":         {(*btcjson.GetBlockStatsResult)(nil)},
	"getblocktemplate":      {(*btcjson.GetBlockTemplateResult)(nil), (*string)(nil), nil},
	"getblockchaininfo":     {(*btcjson.GetBlockChainInfoResult)(nil)},
	"getcfilter":            {(*string)(nil)},
	"getcfilterheader":      {(*string)(nil)},
	"getchaintips":          {(*[]btcjson.GetChainTipsResult)(nil)},
	"getconnectioncount":    {(*int32)(nil)},
	"getcurrentnet":         {(*uint32)(nil)},
	"getdifficulty":         {(*float64)(nil)},
	"getdsproof":            {(*btcjson.GetDSProofResult)(nil)},
	"getdsprooflist":        {(*[]string)(nil), (*[]btcjson.GetDSProofResult)(nil)},
	"getdsproofscore":       {(*float64)(nil)},
	"getfinalizedblockhash": {(*string)(nil)},
	"getgenerate":           {(*bool)(nil)},
	"gethashespersec":       {(*float64)(nil)},
	"getheaders":            {(*[]string)(nil)},
	"getindexinfo":          {(*map[string]btcjson.GetIndexInfoResult)(nil)},
	"getinfo":               {(*btcjson.InfoChainResult)(nil)},
	"getmempoolentry":       {(*btcjson.GetRawMempoolVerboseResult)(nil)},
	"getmempoolinfo":        {(*btcjson.GetMempoolInfoResult)(nil)},
	"getmininginfo":         {(*btcjson.GetMiningInfoResult)(nil)},
	"getnettotals":          {(*btcjson.GetNetTotalsResult)(nil)},
	"getnetworkhashps":      {(*float64)(nil)},
	"getnetworkinfo":        {(*btcjson.GetNetworkInfoResult)(nil)},
	"getpeerinfo":           {(*[]btcjson.GetPeerInfoResult)(nil)},
	"getrawmempool":         {(*[]string)(nil), (*btcjson.GetRawMempoolVerboseResult)(nil)},
	"getrawtransaction":     {(*string)(nil), (*btcjson.TxRawResult)(nil)},
	"getshv":                {(*btcjson.GetSHVResult)(nil)},
	"gettxout":              {(*btcjson.GetTxOutResult)(nil)},
	"gettxoutproof":         {(*string)(nil)},
	"node":                  nil,
	"help":                  {(*string)(nil), (*string)(nil)},
	"invalidateblock":       nil,
	"parkblock":             nil,
	"ping":                  nil,
	"reconsiderblock":       nil,
	"scantxoutset":          {(*btcjson.ScantxoutsetResult)(nil), (*btcjson.ScantxoutsetStatusResult)(nil), (*bool)(nil), nil},
	"searchrawtransactions": {(*string)(nil), (*[]btcjson.SearchRawTransactionsResult)(nil)},
	"sendrawtransaction":    {(*string)(nil)},
	"setgenerate":           nil,
	"stop":                  {(*string)(nil)},
	"submitblock":           {nil, (*string)(nil)},
	"testmempoolaccept":     {(*[]btcjson.TestMempoolAcceptResult)(nil)},
	"unparkblock":           nil,
	"uptime":                {(*int64)(nil)},
	"validateaddress":       {(*btcjson.ValidateAddressChainResult)(nil)},
	"verifychain":           {(*bool)(nil)},
	"verifymessage":         {(*bool)(nil)},
	"verifytxoutproof":      {(*[]string)(nil)},
	"version":               {(*map[string]btcjson.VersionResult)(nil)},

	// Websocket commands.
	"loadtxfilter":              nil,
	"session":                   {(*btcjson.SessionResult)(nil)},
	"notifyblocks":              nil,
	"stopnotifyblocks":          nil,
	"notifynewtransactions":     nil,
	"notifydsproofs":            nil,
	"stopnotifydsproofs":        nil,
	"stopnotifynewtransactions": nil,
	"notifyreceived":            nil,
	"stopnotifyreceived":        nil,
	"notifyspent":               nil,
	"stopnotifyspent":           nil,
	"rescan":                    nil,
	"rescanblocks":              {(*[]btcjson.RescannedBlock)(nil)},
}

// helpCacher provides a concurrent safe type that provides help and usage for
// the RPC server commands and caches the results for future calls.
type helpCacher struct {
	sync.Mutex
	usage      string
	methodHelp map[string]string
}

// rpcMethodHelp returns an RPC help string for the provided method.
//
// This function is safe for concurrent access.
func (c *helpCacher) rpcMethodHelp(method string) (string, error) {
	c.Lock()
	defer c.Unlock()

	// Return the cached method help if it exists.
	if help, exists := c.methodHelp[method]; exists {
		return help, nil
	}

	// Look up the result types for the method.
	resultTypes, ok := rpcResultTypes[method]
	if !ok {
		return "", errors.New("no result types specified for method " +
			method)
	}

	// Generate, cache, and return the help.
	help, err := btcjson.GenerateHelp(method, helpDescsEnUS, resultTypes...)
	if err != nil {
		return "", err
	}
	c.methodHelp[method] = help
	return help, nil
}

// rpcUsage returns one-line usage for all support RPC commands.
//
// This function is safe for concurrent access.
func (c *helpCacher) rpcUsage(includeWebsockets bool) (string, error) {
	c.Lock()
	defer c.Unlock()

	// Return the cached usage if it is available.
	if c.usage != "" {
		return c.usage, nil
	}

	// Generate a list of one-line usage for every command.
	usageTexts := make([]string, 0, len(rpcHandlers))
	for k := range rpcHandlers {
		usage, err := btcjson.MethodUsageText(k)
		if err != nil {
			return "", err
		}
		usageTexts = append(usageTexts, usage)
	}

	// Include websockets commands if requested.
	if includeWebsockets {
		for k := range wsHandlers {
			usage, err := btcjson.MethodUsageText(k)
			if err != nil {
				return "", err
			}
			usageTexts = append(usageTexts, usage)
		}
	}

	sort.Strings(usageTexts)
	c.usage = strings.Join(usageTexts, "\n")
	return c.usage, nil
}

// newHelpCacher returns a new instance of a help cacher which provides help and
// usage for the RPC server commands and caches the results for future calls.
func newHelpCacher() *helpCacher {
	return &helpCacher{
		methodHelp: make(map[string]string),
	}
}
