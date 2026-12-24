// package: pb
// file: bchrpc.proto

import * as jspb from "google-protobuf";

export class GetMempoolInfoRequest extends jspb.Message {
  serializeBinary(): Uint8Array;
  toObject(includeInstance?: boolean): GetMempoolInfoRequest.AsObject;
  static toObject(includeInstance: boolean, msg: GetMempoolInfoRequest): GetMempoolInfoRequest.AsObject;
  static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
  static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
  static serializeBinaryToWriter(message: GetMempoolInfoRequest, writer: jspb.BinaryWriter): void;
  static deserializeBinary(bytes: Uint8Array): GetMempoolInfoRequest;
  static deserializeBinaryFromReader(message: GetMempoolInfoRequest, reader: jspb.BinaryReader): GetMempoolInfoRequest;
}

export namespace GetMempoolInfoRequest {
  export type AsObject = {
  }
}

export class GetMempoolInfoResponse extends jspb.Message {
  getSize(): number;
  setSize(value: number): void;

  getBytes(): number;
  setBytes(value: number): void;

  serializeBinary(): Uint8Array;
  toObject(includeInstance?: boolean): GetMempoolInfoResponse.AsObject;
  static toObject(includeInstance: boolean, msg: GetMempoolInfoResponse): GetMempoolInfoResponse.AsObject;
  static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
  static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
  static serializeBinaryToWriter(message: GetMempoolInfoResponse, writer: jspb.BinaryWriter): void;
  static deserializeBinary(bytes: Uint8Array): GetMempoolInfoResponse;
  static deserializeBinaryFromReader(message: GetMempoolInfoResponse, reader: jspb.BinaryReader): GetMempoolInfoResponse;
}

export namespace GetMempoolInfoResponse {
  export type AsObject = {
    size: number,
    bytes: number,
  }
}

export class GetMempoolRequest extends jspb.Message {
  getFullTransactions(): boolean;
  setFullTransactions(value: boolean): void;

  serializeBinary(): Uint8Array;
  toObject(includeInstance?: boolean): GetMempoolRequest.AsObject;
  static toObject(includeInstance: boolean, msg: GetMempoolRequest): GetMempoolRequest.AsObject;
  static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
  static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
  static serializeBinaryToWriter(message: GetMempoolRequest, writer: jspb.BinaryWriter): void;
  static deserializeBinary(bytes: Uint8Array): GetMempoolRequest;
  static deserializeBinaryFromReader(message: GetMempoolRequest, reader: jspb.BinaryReader): GetMempoolRequest;
}

export namespace GetMempoolRequest {
  export type AsObject = {
    fullTransactions: boolean,
  }
}

export class GetMempoolResponse extends jspb.Message {
  clearTransactionDataList(): void;
  getTransactionDataList(): Array<GetMempoolResponse.TransactionData>;
  setTransactionDataList(value: Array<GetMempoolResponse.TransactionData>): void;
  addTransactionData(value?: GetMempoolResponse.TransactionData, index?: number): GetMempoolResponse.TransactionData;

  serializeBinary(): Uint8Array;
  toObject(includeInstance?: boolean): GetMempoolResponse.AsObject;
  static toObject(includeInstance: boolean, msg: GetMempoolResponse): GetMempoolResponse.AsObject;
  static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
  static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
  static serializeBinaryToWriter(message: GetMempoolResponse, writer: jspb.BinaryWriter): void;
  static deserializeBinary(bytes: Uint8Array): GetMempoolResponse;
  static deserializeBinaryFromReader(message: GetMempoolResponse, reader: jspb.BinaryReader): GetMempoolResponse;
}

export namespace GetMempoolResponse {
  export type AsObject = {
    transactionDataList: Array<GetMempoolResponse.TransactionData.AsObject>,
  }

  export class TransactionData extends jspb.Message {
    hasTransactionHash(): boolean;
    clearTransactionHash(): void;
    getTransactionHash(): Uint8Array | string;
    getTransactionHash_asU8(): Uint8Array;
    getTransactionHash_asB64(): string;
    setTransactionHash(value: Uint8Array | string): void;

    hasTransaction(): boolean;
    clearTransaction(): void;
    getTransaction(): Transaction | undefined;
    setTransaction(value?: Transaction): void;

    getTxidsOrTxsCase(): TransactionData.TxidsOrTxsCase;
    serializeBinary(): Uint8Array;
    toObject(includeInstance?: boolean): TransactionData.AsObject;
    static toObject(includeInstance: boolean, msg: TransactionData): TransactionData.AsObject;
    static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
    static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
    static serializeBinaryToWriter(message: TransactionData, writer: jspb.BinaryWriter): void;
    static deserializeBinary(bytes: Uint8Array): TransactionData;
    static deserializeBinaryFromReader(message: TransactionData, reader: jspb.BinaryReader): TransactionData;
  }

  export namespace TransactionData {
    export type AsObject = {
      transactionHash: Uint8Array | string,
      transaction?: Transaction.AsObject,
    }

    export enum TxidsOrTxsCase {
      TXIDS_OR_TXS_NOT_SET = 0,
      TRANSACTION_HASH = 1,
      TRANSACTION = 2,
    }
  }
}

export class GetBlockchainInfoRequest extends jspb.Message {
  serializeBinary(): Uint8Array;
  toObject(includeInstance?: boolean): GetBlockchainInfoRequest.AsObject;
  static toObject(includeInstance: boolean, msg: GetBlockchainInfoRequest): GetBlockchainInfoRequest.AsObject;
  static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
  static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
  static serializeBinaryToWriter(message: GetBlockchainInfoRequest, writer: jspb.BinaryWriter): void;
  static deserializeBinary(bytes: Uint8Array): GetBlockchainInfoRequest;
  static deserializeBinaryFromReader(message: GetBlockchainInfoRequest, reader: jspb.BinaryReader): GetBlockchainInfoRequest;
}

export namespace GetBlockchainInfoRequest {
  export type AsObject = {
  }
}

export class GetBlockchainInfoResponse extends jspb.Message {
  getBitcoinNet(): GetBlockchainInfoResponse.BitcoinNetMap[keyof GetBlockchainInfoResponse.BitcoinNetMap];
  setBitcoinNet(value: GetBlockchainInfoResponse.BitcoinNetMap[keyof GetBlockchainInfoResponse.BitcoinNetMap]): void;

  getBestHeight(): number;
  setBestHeight(value: number): void;

  getBestBlockHash(): Uint8Array | string;
  getBestBlockHash_asU8(): Uint8Array;
  getBestBlockHash_asB64(): string;
  setBestBlockHash(value: Uint8Array | string): void;

  getDifficulty(): number;
  setDifficulty(value: number): void;

  getMedianTime(): number;
  setMedianTime(value: number): void;

  getTxIndex(): boolean;
  setTxIndex(value: boolean): void;

  getAddrIndex(): boolean;
  setAddrIndex(value: boolean): void;

  getSlpIndex(): boolean;
  setSlpIndex(value: boolean): void;

  getSlpGraphsearch(): boolean;
  setSlpGraphsearch(value: boolean): void;

  getBcmrIndex(): boolean;
  setBcmrIndex(value: boolean): void;

  getBestTicks(): number;
  setBestTicks(value: number): void;

  getTargetTime(): number;
  setTargetTime(value: number): void;

  getNextTargetTime(): number;
  setNextTargetTime(value: number): void;

  getHeaders(): number;
  setHeaders(value: number): void;

  getHeadersTicks(): number;
  setHeadersTicks(value: number): void;

  hasUpgradeStatus(): boolean;
  clearUpgradeStatus(): void;
  getUpgradeStatus(): UpgradeStatus | undefined;
  setUpgradeStatus(value?: UpgradeStatus): void;

  serializeBinary(): Uint8Array;
  toObject(includeInstance?: boolean): GetBlockchainInfoResponse.AsObject;
  static toObject(includeInstance: boolean, msg: GetBlockchainInfoResponse): GetBlockchainInfoResponse.AsObject;
  static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
  static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
  static serializeBinaryToWriter(message: GetBlockchainInfoResponse, writer: jspb.BinaryWriter): void;
  static deserializeBinary(bytes: Uint8Array): GetBlockchainInfoResponse;
  static deserializeBinaryFromReader(message: GetBlockchainInfoResponse, reader: jspb.BinaryReader): GetBlockchainInfoResponse;
}

export namespace GetBlockchainInfoResponse {
  export type AsObject = {
    bitcoinNet: GetBlockchainInfoResponse.BitcoinNetMap[keyof GetBlockchainInfoResponse.BitcoinNetMap],
    bestHeight: number,
    bestBlockHash: Uint8Array | string,
    difficulty: number,
    medianTime: number,
    txIndex: boolean,
    addrIndex: boolean,
    slpIndex: boolean,
    slpGraphsearch: boolean,
    bcmrIndex: boolean,
    bestTicks: number,
    targetTime: number,
    nextTargetTime: number,
    headers: number,
    headersTicks: number,
    upgradeStatus?: UpgradeStatus.AsObject,
  }

  export interface BitcoinNetMap {
    MAINNET: 0;
    REGTEST: 1;
    TESTNET3: 2;
    SIMNET: 3;
    TESTNET4: 4;
    CHIPNET: 5;
  }

  export const BitcoinNet: BitcoinNetMap;
}

export class UpgradeStatus extends jspb.Message {
  getName(): string;
  setName(value: string): void;

  getMempoolActivated(): boolean;
  setMempoolActivated(value: boolean): void;

  getMempoolActivationMtp(): number;
  setMempoolActivationMtp(value: number): void;

  hasBlockPreactivation(): boolean;
  clearBlockPreactivation(): void;
  getBlockPreactivation(): UpgradeStatus.ActivationBlock | undefined;
  setBlockPreactivation(value?: UpgradeStatus.ActivationBlock): void;

  hasBlockPostactivation(): boolean;
  clearBlockPostactivation(): void;
  getBlockPostactivation(): UpgradeStatus.ActivationBlock | undefined;
  setBlockPostactivation(value?: UpgradeStatus.ActivationBlock): void;

  getSoftwareExpirationTime(): number;
  setSoftwareExpirationTime(value: number): void;

  serializeBinary(): Uint8Array;
  toObject(includeInstance?: boolean): UpgradeStatus.AsObject;
  static toObject(includeInstance: boolean, msg: UpgradeStatus): UpgradeStatus.AsObject;
  static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
  static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
  static serializeBinaryToWriter(message: UpgradeStatus, writer: jspb.BinaryWriter): void;
  static deserializeBinary(bytes: Uint8Array): UpgradeStatus;
  static deserializeBinaryFromReader(message: UpgradeStatus, reader: jspb.BinaryReader): UpgradeStatus;
}

export namespace UpgradeStatus {
  export type AsObject = {
    name: string,
    mempoolActivated: boolean,
    mempoolActivationMtp: number,
    blockPreactivation?: UpgradeStatus.ActivationBlock.AsObject,
    blockPostactivation?: UpgradeStatus.ActivationBlock.AsObject,
    softwareExpirationTime: number,
  }

  export class ActivationBlock extends jspb.Message {
    getHeight(): number;
    setHeight(value: number): void;

    getHash(): Uint8Array | string;
    getHash_asU8(): Uint8Array;
    getHash_asB64(): string;
    setHash(value: Uint8Array | string): void;

    serializeBinary(): Uint8Array;
    toObject(includeInstance?: boolean): ActivationBlock.AsObject;
    static toObject(includeInstance: boolean, msg: ActivationBlock): ActivationBlock.AsObject;
    static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
    static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
    static serializeBinaryToWriter(message: ActivationBlock, writer: jspb.BinaryWriter): void;
    static deserializeBinary(bytes: Uint8Array): ActivationBlock;
    static deserializeBinaryFromReader(message: ActivationBlock, reader: jspb.BinaryReader): ActivationBlock;
  }

  export namespace ActivationBlock {
    export type AsObject = {
      height: number,
      hash: Uint8Array | string,
    }
  }
}

export class GetBlockInfoRequest extends jspb.Message {
  hasHash(): boolean;
  clearHash(): void;
  getHash(): Uint8Array | string;
  getHash_asU8(): Uint8Array;
  getHash_asB64(): string;
  setHash(value: Uint8Array | string): void;

  hasHeight(): boolean;
  clearHeight(): void;
  getHeight(): number;
  setHeight(value: number): void;

  getHashOrHeightCase(): GetBlockInfoRequest.HashOrHeightCase;
  serializeBinary(): Uint8Array;
  toObject(includeInstance?: boolean): GetBlockInfoRequest.AsObject;
  static toObject(includeInstance: boolean, msg: GetBlockInfoRequest): GetBlockInfoRequest.AsObject;
  static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
  static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
  static serializeBinaryToWriter(message: GetBlockInfoRequest, writer: jspb.BinaryWriter): void;
  static deserializeBinary(bytes: Uint8Array): GetBlockInfoRequest;
  static deserializeBinaryFromReader(message: GetBlockInfoRequest, reader: jspb.BinaryReader): GetBlockInfoRequest;
}

export namespace GetBlockInfoRequest {
  export type AsObject = {
    hash: Uint8Array | string,
    height: number,
  }

  export enum HashOrHeightCase {
    HASH_OR_HEIGHT_NOT_SET = 0,
    HASH = 1,
    HEIGHT = 2,
  }
}

export class GetBlockInfoResponse extends jspb.Message {
  hasInfo(): boolean;
  clearInfo(): void;
  getInfo(): BlockInfo | undefined;
  setInfo(value?: BlockInfo): void;

  serializeBinary(): Uint8Array;
  toObject(includeInstance?: boolean): GetBlockInfoResponse.AsObject;
  static toObject(includeInstance: boolean, msg: GetBlockInfoResponse): GetBlockInfoResponse.AsObject;
  static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
  static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
  static serializeBinaryToWriter(message: GetBlockInfoResponse, writer: jspb.BinaryWriter): void;
  static deserializeBinary(bytes: Uint8Array): GetBlockInfoResponse;
  static deserializeBinaryFromReader(message: GetBlockInfoResponse, reader: jspb.BinaryReader): GetBlockInfoResponse;
}

export namespace GetBlockInfoResponse {
  export type AsObject = {
    info?: BlockInfo.AsObject,
  }
}

export class GetBlockRequest extends jspb.Message {
  hasHash(): boolean;
  clearHash(): void;
  getHash(): Uint8Array | string;
  getHash_asU8(): Uint8Array;
  getHash_asB64(): string;
  setHash(value: Uint8Array | string): void;

  hasHeight(): boolean;
  clearHeight(): void;
  getHeight(): number;
  setHeight(value: number): void;

  getFullTransactions(): boolean;
  setFullTransactions(value: boolean): void;

  getHashOrHeightCase(): GetBlockRequest.HashOrHeightCase;
  serializeBinary(): Uint8Array;
  toObject(includeInstance?: boolean): GetBlockRequest.AsObject;
  static toObject(includeInstance: boolean, msg: GetBlockRequest): GetBlockRequest.AsObject;
  static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
  static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
  static serializeBinaryToWriter(message: GetBlockRequest, writer: jspb.BinaryWriter): void;
  static deserializeBinary(bytes: Uint8Array): GetBlockRequest;
  static deserializeBinaryFromReader(message: GetBlockRequest, reader: jspb.BinaryReader): GetBlockRequest;
}

export namespace GetBlockRequest {
  export type AsObject = {
    hash: Uint8Array | string,
    height: number,
    fullTransactions: boolean,
  }

  export enum HashOrHeightCase {
    HASH_OR_HEIGHT_NOT_SET = 0,
    HASH = 1,
    HEIGHT = 2,
  }
}

export class GetBlockResponse extends jspb.Message {
  hasBlock(): boolean;
  clearBlock(): void;
  getBlock(): Block | undefined;
  setBlock(value?: Block): void;

  serializeBinary(): Uint8Array;
  toObject(includeInstance?: boolean): GetBlockResponse.AsObject;
  static toObject(includeInstance: boolean, msg: GetBlockResponse): GetBlockResponse.AsObject;
  static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
  static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
  static serializeBinaryToWriter(message: GetBlockResponse, writer: jspb.BinaryWriter): void;
  static deserializeBinary(bytes: Uint8Array): GetBlockResponse;
  static deserializeBinaryFromReader(message: GetBlockResponse, reader: jspb.BinaryReader): GetBlockResponse;
}

export namespace GetBlockResponse {
  export type AsObject = {
    block?: Block.AsObject,
  }
}

export class GetRawBlockRequest extends jspb.Message {
  hasHash(): boolean;
  clearHash(): void;
  getHash(): Uint8Array | string;
  getHash_asU8(): Uint8Array;
  getHash_asB64(): string;
  setHash(value: Uint8Array | string): void;

  hasHeight(): boolean;
  clearHeight(): void;
  getHeight(): number;
  setHeight(value: number): void;

  getHashOrHeightCase(): GetRawBlockRequest.HashOrHeightCase;
  serializeBinary(): Uint8Array;
  toObject(includeInstance?: boolean): GetRawBlockRequest.AsObject;
  static toObject(includeInstance: boolean, msg: GetRawBlockRequest): GetRawBlockRequest.AsObject;
  static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
  static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
  static serializeBinaryToWriter(message: GetRawBlockRequest, writer: jspb.BinaryWriter): void;
  static deserializeBinary(bytes: Uint8Array): GetRawBlockRequest;
  static deserializeBinaryFromReader(message: GetRawBlockRequest, reader: jspb.BinaryReader): GetRawBlockRequest;
}

export namespace GetRawBlockRequest {
  export type AsObject = {
    hash: Uint8Array | string,
    height: number,
  }

  export enum HashOrHeightCase {
    HASH_OR_HEIGHT_NOT_SET = 0,
    HASH = 1,
    HEIGHT = 2,
  }
}

export class GetRawBlockResponse extends jspb.Message {
  getBlock(): Uint8Array | string;
  getBlock_asU8(): Uint8Array;
  getBlock_asB64(): string;
  setBlock(value: Uint8Array | string): void;

  serializeBinary(): Uint8Array;
  toObject(includeInstance?: boolean): GetRawBlockResponse.AsObject;
  static toObject(includeInstance: boolean, msg: GetRawBlockResponse): GetRawBlockResponse.AsObject;
  static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
  static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
  static serializeBinaryToWriter(message: GetRawBlockResponse, writer: jspb.BinaryWriter): void;
  static deserializeBinary(bytes: Uint8Array): GetRawBlockResponse;
  static deserializeBinaryFromReader(message: GetRawBlockResponse, reader: jspb.BinaryReader): GetRawBlockResponse;
}

export namespace GetRawBlockResponse {
  export type AsObject = {
    block: Uint8Array | string,
  }
}

export class GetBlockFilterRequest extends jspb.Message {
  hasHash(): boolean;
  clearHash(): void;
  getHash(): Uint8Array | string;
  getHash_asU8(): Uint8Array;
  getHash_asB64(): string;
  setHash(value: Uint8Array | string): void;

  hasHeight(): boolean;
  clearHeight(): void;
  getHeight(): number;
  setHeight(value: number): void;

  getHashOrHeightCase(): GetBlockFilterRequest.HashOrHeightCase;
  serializeBinary(): Uint8Array;
  toObject(includeInstance?: boolean): GetBlockFilterRequest.AsObject;
  static toObject(includeInstance: boolean, msg: GetBlockFilterRequest): GetBlockFilterRequest.AsObject;
  static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
  static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
  static serializeBinaryToWriter(message: GetBlockFilterRequest, writer: jspb.BinaryWriter): void;
  static deserializeBinary(bytes: Uint8Array): GetBlockFilterRequest;
  static deserializeBinaryFromReader(message: GetBlockFilterRequest, reader: jspb.BinaryReader): GetBlockFilterRequest;
}

export namespace GetBlockFilterRequest {
  export type AsObject = {
    hash: Uint8Array | string,
    height: number,
  }

  export enum HashOrHeightCase {
    HASH_OR_HEIGHT_NOT_SET = 0,
    HASH = 1,
    HEIGHT = 2,
  }
}

export class GetBlockFilterResponse extends jspb.Message {
  getFilter(): Uint8Array | string;
  getFilter_asU8(): Uint8Array;
  getFilter_asB64(): string;
  setFilter(value: Uint8Array | string): void;

  serializeBinary(): Uint8Array;
  toObject(includeInstance?: boolean): GetBlockFilterResponse.AsObject;
  static toObject(includeInstance: boolean, msg: GetBlockFilterResponse): GetBlockFilterResponse.AsObject;
  static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
  static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
  static serializeBinaryToWriter(message: GetBlockFilterResponse, writer: jspb.BinaryWriter): void;
  static deserializeBinary(bytes: Uint8Array): GetBlockFilterResponse;
  static deserializeBinaryFromReader(message: GetBlockFilterResponse, reader: jspb.BinaryReader): GetBlockFilterResponse;
}

export namespace GetBlockFilterResponse {
  export type AsObject = {
    filter: Uint8Array | string,
  }
}

export class GetHeadersRequest extends jspb.Message {
  clearBlockLocatorHashesList(): void;
  getBlockLocatorHashesList(): Array<Uint8Array | string>;
  getBlockLocatorHashesList_asU8(): Array<Uint8Array>;
  getBlockLocatorHashesList_asB64(): Array<string>;
  setBlockLocatorHashesList(value: Array<Uint8Array | string>): void;
  addBlockLocatorHashes(value: Uint8Array | string, index?: number): Uint8Array | string;

  getStopHash(): Uint8Array | string;
  getStopHash_asU8(): Uint8Array;
  getStopHash_asB64(): string;
  setStopHash(value: Uint8Array | string): void;

  serializeBinary(): Uint8Array;
  toObject(includeInstance?: boolean): GetHeadersRequest.AsObject;
  static toObject(includeInstance: boolean, msg: GetHeadersRequest): GetHeadersRequest.AsObject;
  static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
  static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
  static serializeBinaryToWriter(message: GetHeadersRequest, writer: jspb.BinaryWriter): void;
  static deserializeBinary(bytes: Uint8Array): GetHeadersRequest;
  static deserializeBinaryFromReader(message: GetHeadersRequest, reader: jspb.BinaryReader): GetHeadersRequest;
}

export namespace GetHeadersRequest {
  export type AsObject = {
    blockLocatorHashesList: Array<Uint8Array | string>,
    stopHash: Uint8Array | string,
  }
}

export class GetHeadersResponse extends jspb.Message {
  clearHeadersList(): void;
  getHeadersList(): Array<BlockInfo>;
  setHeadersList(value: Array<BlockInfo>): void;
  addHeaders(value?: BlockInfo, index?: number): BlockInfo;

  serializeBinary(): Uint8Array;
  toObject(includeInstance?: boolean): GetHeadersResponse.AsObject;
  static toObject(includeInstance: boolean, msg: GetHeadersResponse): GetHeadersResponse.AsObject;
  static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
  static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
  static serializeBinaryToWriter(message: GetHeadersResponse, writer: jspb.BinaryWriter): void;
  static deserializeBinary(bytes: Uint8Array): GetHeadersResponse;
  static deserializeBinaryFromReader(message: GetHeadersResponse, reader: jspb.BinaryReader): GetHeadersResponse;
}

export namespace GetHeadersResponse {
  export type AsObject = {
    headersList: Array<BlockInfo.AsObject>,
  }
}

export class GetTransactionRequest extends jspb.Message {
  getHash(): Uint8Array | string;
  getHash_asU8(): Uint8Array;
  getHash_asB64(): string;
  setHash(value: Uint8Array | string): void;

  getIncludeTokenMetadata(): boolean;
  setIncludeTokenMetadata(value: boolean): void;

  serializeBinary(): Uint8Array;
  toObject(includeInstance?: boolean): GetTransactionRequest.AsObject;
  static toObject(includeInstance: boolean, msg: GetTransactionRequest): GetTransactionRequest.AsObject;
  static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
  static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
  static serializeBinaryToWriter(message: GetTransactionRequest, writer: jspb.BinaryWriter): void;
  static deserializeBinary(bytes: Uint8Array): GetTransactionRequest;
  static deserializeBinaryFromReader(message: GetTransactionRequest, reader: jspb.BinaryReader): GetTransactionRequest;
}

export namespace GetTransactionRequest {
  export type AsObject = {
    hash: Uint8Array | string,
    includeTokenMetadata: boolean,
  }
}

export class GetTransactionResponse extends jspb.Message {
  hasTransaction(): boolean;
  clearTransaction(): void;
  getTransaction(): Transaction | undefined;
  setTransaction(value?: Transaction): void;

  hasTokenMetadata(): boolean;
  clearTokenMetadata(): void;
  getTokenMetadata(): SlpTokenMetadata | undefined;
  setTokenMetadata(value?: SlpTokenMetadata): void;

  serializeBinary(): Uint8Array;
  toObject(includeInstance?: boolean): GetTransactionResponse.AsObject;
  static toObject(includeInstance: boolean, msg: GetTransactionResponse): GetTransactionResponse.AsObject;
  static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
  static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
  static serializeBinaryToWriter(message: GetTransactionResponse, writer: jspb.BinaryWriter): void;
  static deserializeBinary(bytes: Uint8Array): GetTransactionResponse;
  static deserializeBinaryFromReader(message: GetTransactionResponse, reader: jspb.BinaryReader): GetTransactionResponse;
}

export namespace GetTransactionResponse {
  export type AsObject = {
    transaction?: Transaction.AsObject,
    tokenMetadata?: SlpTokenMetadata.AsObject,
  }
}

export class GetRawTransactionRequest extends jspb.Message {
  getHash(): Uint8Array | string;
  getHash_asU8(): Uint8Array;
  getHash_asB64(): string;
  setHash(value: Uint8Array | string): void;

  serializeBinary(): Uint8Array;
  toObject(includeInstance?: boolean): GetRawTransactionRequest.AsObject;
  static toObject(includeInstance: boolean, msg: GetRawTransactionRequest): GetRawTransactionRequest.AsObject;
  static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
  static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
  static serializeBinaryToWriter(message: GetRawTransactionRequest, writer: jspb.BinaryWriter): void;
  static deserializeBinary(bytes: Uint8Array): GetRawTransactionRequest;
  static deserializeBinaryFromReader(message: GetRawTransactionRequest, reader: jspb.BinaryReader): GetRawTransactionRequest;
}

export namespace GetRawTransactionRequest {
  export type AsObject = {
    hash: Uint8Array | string,
  }
}

export class GetRawTransactionResponse extends jspb.Message {
  getTransaction(): Uint8Array | string;
  getTransaction_asU8(): Uint8Array;
  getTransaction_asB64(): string;
  setTransaction(value: Uint8Array | string): void;

  serializeBinary(): Uint8Array;
  toObject(includeInstance?: boolean): GetRawTransactionResponse.AsObject;
  static toObject(includeInstance: boolean, msg: GetRawTransactionResponse): GetRawTransactionResponse.AsObject;
  static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
  static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
  static serializeBinaryToWriter(message: GetRawTransactionResponse, writer: jspb.BinaryWriter): void;
  static deserializeBinary(bytes: Uint8Array): GetRawTransactionResponse;
  static deserializeBinaryFromReader(message: GetRawTransactionResponse, reader: jspb.BinaryReader): GetRawTransactionResponse;
}

export namespace GetRawTransactionResponse {
  export type AsObject = {
    transaction: Uint8Array | string,
  }
}

export class GetAddressTransactionsRequest extends jspb.Message {
  getAddress(): string;
  setAddress(value: string): void;

  getNbSkip(): number;
  setNbSkip(value: number): void;

  getNbFetch(): number;
  setNbFetch(value: number): void;

  hasHash(): boolean;
  clearHash(): void;
  getHash(): Uint8Array | string;
  getHash_asU8(): Uint8Array;
  getHash_asB64(): string;
  setHash(value: Uint8Array | string): void;

  hasHeight(): boolean;
  clearHeight(): void;
  getHeight(): number;
  setHeight(value: number): void;

  getStartBlockCase(): GetAddressTransactionsRequest.StartBlockCase;
  serializeBinary(): Uint8Array;
  toObject(includeInstance?: boolean): GetAddressTransactionsRequest.AsObject;
  static toObject(includeInstance: boolean, msg: GetAddressTransactionsRequest): GetAddressTransactionsRequest.AsObject;
  static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
  static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
  static serializeBinaryToWriter(message: GetAddressTransactionsRequest, writer: jspb.BinaryWriter): void;
  static deserializeBinary(bytes: Uint8Array): GetAddressTransactionsRequest;
  static deserializeBinaryFromReader(message: GetAddressTransactionsRequest, reader: jspb.BinaryReader): GetAddressTransactionsRequest;
}

export namespace GetAddressTransactionsRequest {
  export type AsObject = {
    address: string,
    nbSkip: number,
    nbFetch: number,
    hash: Uint8Array | string,
    height: number,
  }

  export enum StartBlockCase {
    START_BLOCK_NOT_SET = 0,
    HASH = 4,
    HEIGHT = 5,
  }
}

export class GetAddressTransactionsResponse extends jspb.Message {
  clearConfirmedTransactionsList(): void;
  getConfirmedTransactionsList(): Array<Transaction>;
  setConfirmedTransactionsList(value: Array<Transaction>): void;
  addConfirmedTransactions(value?: Transaction, index?: number): Transaction;

  clearUnconfirmedTransactionsList(): void;
  getUnconfirmedTransactionsList(): Array<MempoolTransaction>;
  setUnconfirmedTransactionsList(value: Array<MempoolTransaction>): void;
  addUnconfirmedTransactions(value?: MempoolTransaction, index?: number): MempoolTransaction;

  getConfirmedCount(): number;
  setConfirmedCount(value: number): void;

  serializeBinary(): Uint8Array;
  toObject(includeInstance?: boolean): GetAddressTransactionsResponse.AsObject;
  static toObject(includeInstance: boolean, msg: GetAddressTransactionsResponse): GetAddressTransactionsResponse.AsObject;
  static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
  static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
  static serializeBinaryToWriter(message: GetAddressTransactionsResponse, writer: jspb.BinaryWriter): void;
  static deserializeBinary(bytes: Uint8Array): GetAddressTransactionsResponse;
  static deserializeBinaryFromReader(message: GetAddressTransactionsResponse, reader: jspb.BinaryReader): GetAddressTransactionsResponse;
}

export namespace GetAddressTransactionsResponse {
  export type AsObject = {
    confirmedTransactionsList: Array<Transaction.AsObject>,
    unconfirmedTransactionsList: Array<MempoolTransaction.AsObject>,
    confirmedCount: number,
  }
}

export class GetRawAddressTransactionsRequest extends jspb.Message {
  getAddress(): string;
  setAddress(value: string): void;

  getNbSkip(): number;
  setNbSkip(value: number): void;

  getNbFetch(): number;
  setNbFetch(value: number): void;

  hasHash(): boolean;
  clearHash(): void;
  getHash(): Uint8Array | string;
  getHash_asU8(): Uint8Array;
  getHash_asB64(): string;
  setHash(value: Uint8Array | string): void;

  hasHeight(): boolean;
  clearHeight(): void;
  getHeight(): number;
  setHeight(value: number): void;

  getStartBlockCase(): GetRawAddressTransactionsRequest.StartBlockCase;
  serializeBinary(): Uint8Array;
  toObject(includeInstance?: boolean): GetRawAddressTransactionsRequest.AsObject;
  static toObject(includeInstance: boolean, msg: GetRawAddressTransactionsRequest): GetRawAddressTransactionsRequest.AsObject;
  static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
  static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
  static serializeBinaryToWriter(message: GetRawAddressTransactionsRequest, writer: jspb.BinaryWriter): void;
  static deserializeBinary(bytes: Uint8Array): GetRawAddressTransactionsRequest;
  static deserializeBinaryFromReader(message: GetRawAddressTransactionsRequest, reader: jspb.BinaryReader): GetRawAddressTransactionsRequest;
}

export namespace GetRawAddressTransactionsRequest {
  export type AsObject = {
    address: string,
    nbSkip: number,
    nbFetch: number,
    hash: Uint8Array | string,
    height: number,
  }

  export enum StartBlockCase {
    START_BLOCK_NOT_SET = 0,
    HASH = 4,
    HEIGHT = 5,
  }
}

export class GetRawAddressTransactionsResponse extends jspb.Message {
  clearConfirmedTransactionsList(): void;
  getConfirmedTransactionsList(): Array<Uint8Array | string>;
  getConfirmedTransactionsList_asU8(): Array<Uint8Array>;
  getConfirmedTransactionsList_asB64(): Array<string>;
  setConfirmedTransactionsList(value: Array<Uint8Array | string>): void;
  addConfirmedTransactions(value: Uint8Array | string, index?: number): Uint8Array | string;

  clearUnconfirmedTransactionsList(): void;
  getUnconfirmedTransactionsList(): Array<Uint8Array | string>;
  getUnconfirmedTransactionsList_asU8(): Array<Uint8Array>;
  getUnconfirmedTransactionsList_asB64(): Array<string>;
  setUnconfirmedTransactionsList(value: Array<Uint8Array | string>): void;
  addUnconfirmedTransactions(value: Uint8Array | string, index?: number): Uint8Array | string;

  getConfirmedCount(): number;
  setConfirmedCount(value: number): void;

  serializeBinary(): Uint8Array;
  toObject(includeInstance?: boolean): GetRawAddressTransactionsResponse.AsObject;
  static toObject(includeInstance: boolean, msg: GetRawAddressTransactionsResponse): GetRawAddressTransactionsResponse.AsObject;
  static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
  static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
  static serializeBinaryToWriter(message: GetRawAddressTransactionsResponse, writer: jspb.BinaryWriter): void;
  static deserializeBinary(bytes: Uint8Array): GetRawAddressTransactionsResponse;
  static deserializeBinaryFromReader(message: GetRawAddressTransactionsResponse, reader: jspb.BinaryReader): GetRawAddressTransactionsResponse;
}

export namespace GetRawAddressTransactionsResponse {
  export type AsObject = {
    confirmedTransactionsList: Array<Uint8Array | string>,
    unconfirmedTransactionsList: Array<Uint8Array | string>,
    confirmedCount: number,
  }
}

export class GetAddressUnspentOutputsRequest extends jspb.Message {
  getAddress(): string;
  setAddress(value: string): void;

  getIncludeMempool(): boolean;
  setIncludeMempool(value: boolean): void;

  getIncludeTokenMetadata(): boolean;
  setIncludeTokenMetadata(value: boolean): void;

  serializeBinary(): Uint8Array;
  toObject(includeInstance?: boolean): GetAddressUnspentOutputsRequest.AsObject;
  static toObject(includeInstance: boolean, msg: GetAddressUnspentOutputsRequest): GetAddressUnspentOutputsRequest.AsObject;
  static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
  static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
  static serializeBinaryToWriter(message: GetAddressUnspentOutputsRequest, writer: jspb.BinaryWriter): void;
  static deserializeBinary(bytes: Uint8Array): GetAddressUnspentOutputsRequest;
  static deserializeBinaryFromReader(message: GetAddressUnspentOutputsRequest, reader: jspb.BinaryReader): GetAddressUnspentOutputsRequest;
}

export namespace GetAddressUnspentOutputsRequest {
  export type AsObject = {
    address: string,
    includeMempool: boolean,
    includeTokenMetadata: boolean,
  }
}

export class GetAddressUnspentOutputsResponse extends jspb.Message {
  clearOutputsList(): void;
  getOutputsList(): Array<UnspentOutput>;
  setOutputsList(value: Array<UnspentOutput>): void;
  addOutputs(value?: UnspentOutput, index?: number): UnspentOutput;

  clearTokenMetadataList(): void;
  getTokenMetadataList(): Array<SlpTokenMetadata>;
  setTokenMetadataList(value: Array<SlpTokenMetadata>): void;
  addTokenMetadata(value?: SlpTokenMetadata, index?: number): SlpTokenMetadata;

  serializeBinary(): Uint8Array;
  toObject(includeInstance?: boolean): GetAddressUnspentOutputsResponse.AsObject;
  static toObject(includeInstance: boolean, msg: GetAddressUnspentOutputsResponse): GetAddressUnspentOutputsResponse.AsObject;
  static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
  static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
  static serializeBinaryToWriter(message: GetAddressUnspentOutputsResponse, writer: jspb.BinaryWriter): void;
  static deserializeBinary(bytes: Uint8Array): GetAddressUnspentOutputsResponse;
  static deserializeBinaryFromReader(message: GetAddressUnspentOutputsResponse, reader: jspb.BinaryReader): GetAddressUnspentOutputsResponse;
}

export namespace GetAddressUnspentOutputsResponse {
  export type AsObject = {
    outputsList: Array<UnspentOutput.AsObject>,
    tokenMetadataList: Array<SlpTokenMetadata.AsObject>,
  }
}

export class GetUnspentOutputRequest extends jspb.Message {
  getHash(): Uint8Array | string;
  getHash_asU8(): Uint8Array;
  getHash_asB64(): string;
  setHash(value: Uint8Array | string): void;

  getIndex(): number;
  setIndex(value: number): void;

  getIncludeMempool(): boolean;
  setIncludeMempool(value: boolean): void;

  getIncludeTokenMetadata(): boolean;
  setIncludeTokenMetadata(value: boolean): void;

  serializeBinary(): Uint8Array;
  toObject(includeInstance?: boolean): GetUnspentOutputRequest.AsObject;
  static toObject(includeInstance: boolean, msg: GetUnspentOutputRequest): GetUnspentOutputRequest.AsObject;
  static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
  static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
  static serializeBinaryToWriter(message: GetUnspentOutputRequest, writer: jspb.BinaryWriter): void;
  static deserializeBinary(bytes: Uint8Array): GetUnspentOutputRequest;
  static deserializeBinaryFromReader(message: GetUnspentOutputRequest, reader: jspb.BinaryReader): GetUnspentOutputRequest;
}

export namespace GetUnspentOutputRequest {
  export type AsObject = {
    hash: Uint8Array | string,
    index: number,
    includeMempool: boolean,
    includeTokenMetadata: boolean,
  }
}

export class GetUnspentOutputResponse extends jspb.Message {
  hasOutpoint(): boolean;
  clearOutpoint(): void;
  getOutpoint(): Transaction.Input.Outpoint | undefined;
  setOutpoint(value?: Transaction.Input.Outpoint): void;

  getPubkeyScript(): Uint8Array | string;
  getPubkeyScript_asU8(): Uint8Array;
  getPubkeyScript_asB64(): string;
  setPubkeyScript(value: Uint8Array | string): void;

  getValue(): number;
  setValue(value: number): void;

  getIsCoinbase(): boolean;
  setIsCoinbase(value: boolean): void;

  getBlockHeight(): number;
  setBlockHeight(value: number): void;

  hasSlpToken(): boolean;
  clearSlpToken(): void;
  getSlpToken(): SlpToken | undefined;
  setSlpToken(value?: SlpToken): void;

  hasTokenMetadata(): boolean;
  clearTokenMetadata(): void;
  getTokenMetadata(): SlpTokenMetadata | undefined;
  setTokenMetadata(value?: SlpTokenMetadata): void;

  hasCashToken(): boolean;
  clearCashToken(): void;
  getCashToken(): CashToken | undefined;
  setCashToken(value?: CashToken): void;

  getBlockTicks(): number;
  setBlockTicks(value: number): void;

  serializeBinary(): Uint8Array;
  toObject(includeInstance?: boolean): GetUnspentOutputResponse.AsObject;
  static toObject(includeInstance: boolean, msg: GetUnspentOutputResponse): GetUnspentOutputResponse.AsObject;
  static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
  static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
  static serializeBinaryToWriter(message: GetUnspentOutputResponse, writer: jspb.BinaryWriter): void;
  static deserializeBinary(bytes: Uint8Array): GetUnspentOutputResponse;
  static deserializeBinaryFromReader(message: GetUnspentOutputResponse, reader: jspb.BinaryReader): GetUnspentOutputResponse;
}

export namespace GetUnspentOutputResponse {
  export type AsObject = {
    outpoint?: Transaction.Input.Outpoint.AsObject,
    pubkeyScript: Uint8Array | string,
    value: number,
    isCoinbase: boolean,
    blockHeight: number,
    slpToken?: SlpToken.AsObject,
    tokenMetadata?: SlpTokenMetadata.AsObject,
    cashToken?: CashToken.AsObject,
    blockTicks: number,
  }
}

export class GetMerkleProofRequest extends jspb.Message {
  getTransactionHash(): Uint8Array | string;
  getTransactionHash_asU8(): Uint8Array;
  getTransactionHash_asB64(): string;
  setTransactionHash(value: Uint8Array | string): void;

  serializeBinary(): Uint8Array;
  toObject(includeInstance?: boolean): GetMerkleProofRequest.AsObject;
  static toObject(includeInstance: boolean, msg: GetMerkleProofRequest): GetMerkleProofRequest.AsObject;
  static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
  static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
  static serializeBinaryToWriter(message: GetMerkleProofRequest, writer: jspb.BinaryWriter): void;
  static deserializeBinary(bytes: Uint8Array): GetMerkleProofRequest;
  static deserializeBinaryFromReader(message: GetMerkleProofRequest, reader: jspb.BinaryReader): GetMerkleProofRequest;
}

export namespace GetMerkleProofRequest {
  export type AsObject = {
    transactionHash: Uint8Array | string,
  }
}

export class GetMerkleProofResponse extends jspb.Message {
  hasBlock(): boolean;
  clearBlock(): void;
  getBlock(): BlockInfo | undefined;
  setBlock(value?: BlockInfo): void;

  clearHashesList(): void;
  getHashesList(): Array<Uint8Array | string>;
  getHashesList_asU8(): Array<Uint8Array>;
  getHashesList_asB64(): Array<string>;
  setHashesList(value: Array<Uint8Array | string>): void;
  addHashes(value: Uint8Array | string, index?: number): Uint8Array | string;

  getFlags(): Uint8Array | string;
  getFlags_asU8(): Uint8Array;
  getFlags_asB64(): string;
  setFlags(value: Uint8Array | string): void;

  serializeBinary(): Uint8Array;
  toObject(includeInstance?: boolean): GetMerkleProofResponse.AsObject;
  static toObject(includeInstance: boolean, msg: GetMerkleProofResponse): GetMerkleProofResponse.AsObject;
  static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
  static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
  static serializeBinaryToWriter(message: GetMerkleProofResponse, writer: jspb.BinaryWriter): void;
  static deserializeBinary(bytes: Uint8Array): GetMerkleProofResponse;
  static deserializeBinaryFromReader(message: GetMerkleProofResponse, reader: jspb.BinaryReader): GetMerkleProofResponse;
}

export namespace GetMerkleProofResponse {
  export type AsObject = {
    block?: BlockInfo.AsObject,
    hashesList: Array<Uint8Array | string>,
    flags: Uint8Array | string,
  }
}

export class SubmitTransactionRequest extends jspb.Message {
  getTransaction(): Uint8Array | string;
  getTransaction_asU8(): Uint8Array;
  getTransaction_asB64(): string;
  setTransaction(value: Uint8Array | string): void;

  getSkipSlpValidityCheck(): boolean;
  setSkipSlpValidityCheck(value: boolean): void;

  clearRequiredSlpBurnsList(): void;
  getRequiredSlpBurnsList(): Array<SlpRequiredBurn>;
  setRequiredSlpBurnsList(value: Array<SlpRequiredBurn>): void;
  addRequiredSlpBurns(value?: SlpRequiredBurn, index?: number): SlpRequiredBurn;

  serializeBinary(): Uint8Array;
  toObject(includeInstance?: boolean): SubmitTransactionRequest.AsObject;
  static toObject(includeInstance: boolean, msg: SubmitTransactionRequest): SubmitTransactionRequest.AsObject;
  static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
  static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
  static serializeBinaryToWriter(message: SubmitTransactionRequest, writer: jspb.BinaryWriter): void;
  static deserializeBinary(bytes: Uint8Array): SubmitTransactionRequest;
  static deserializeBinaryFromReader(message: SubmitTransactionRequest, reader: jspb.BinaryReader): SubmitTransactionRequest;
}

export namespace SubmitTransactionRequest {
  export type AsObject = {
    transaction: Uint8Array | string,
    skipSlpValidityCheck: boolean,
    requiredSlpBurnsList: Array<SlpRequiredBurn.AsObject>,
  }
}

export class SubmitTransactionResponse extends jspb.Message {
  getHash(): Uint8Array | string;
  getHash_asU8(): Uint8Array;
  getHash_asB64(): string;
  setHash(value: Uint8Array | string): void;

  serializeBinary(): Uint8Array;
  toObject(includeInstance?: boolean): SubmitTransactionResponse.AsObject;
  static toObject(includeInstance: boolean, msg: SubmitTransactionResponse): SubmitTransactionResponse.AsObject;
  static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
  static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
  static serializeBinaryToWriter(message: SubmitTransactionResponse, writer: jspb.BinaryWriter): void;
  static deserializeBinary(bytes: Uint8Array): SubmitTransactionResponse;
  static deserializeBinaryFromReader(message: SubmitTransactionResponse, reader: jspb.BinaryReader): SubmitTransactionResponse;
}

export namespace SubmitTransactionResponse {
  export type AsObject = {
    hash: Uint8Array | string,
  }
}

export class CheckSlpTransactionRequest extends jspb.Message {
  getTransaction(): Uint8Array | string;
  getTransaction_asU8(): Uint8Array;
  getTransaction_asB64(): string;
  setTransaction(value: Uint8Array | string): void;

  clearRequiredSlpBurnsList(): void;
  getRequiredSlpBurnsList(): Array<SlpRequiredBurn>;
  setRequiredSlpBurnsList(value: Array<SlpRequiredBurn>): void;
  addRequiredSlpBurns(value?: SlpRequiredBurn, index?: number): SlpRequiredBurn;

  getUseSpecValidityJudgement(): boolean;
  setUseSpecValidityJudgement(value: boolean): void;

  serializeBinary(): Uint8Array;
  toObject(includeInstance?: boolean): CheckSlpTransactionRequest.AsObject;
  static toObject(includeInstance: boolean, msg: CheckSlpTransactionRequest): CheckSlpTransactionRequest.AsObject;
  static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
  static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
  static serializeBinaryToWriter(message: CheckSlpTransactionRequest, writer: jspb.BinaryWriter): void;
  static deserializeBinary(bytes: Uint8Array): CheckSlpTransactionRequest;
  static deserializeBinaryFromReader(message: CheckSlpTransactionRequest, reader: jspb.BinaryReader): CheckSlpTransactionRequest;
}

export namespace CheckSlpTransactionRequest {
  export type AsObject = {
    transaction: Uint8Array | string,
    requiredSlpBurnsList: Array<SlpRequiredBurn.AsObject>,
    useSpecValidityJudgement: boolean,
  }
}

export class CheckSlpTransactionResponse extends jspb.Message {
  getIsValid(): boolean;
  setIsValid(value: boolean): void;

  getInvalidReason(): string;
  setInvalidReason(value: string): void;

  getBestHeight(): number;
  setBestHeight(value: number): void;

  getBestTicks(): number;
  setBestTicks(value: number): void;

  serializeBinary(): Uint8Array;
  toObject(includeInstance?: boolean): CheckSlpTransactionResponse.AsObject;
  static toObject(includeInstance: boolean, msg: CheckSlpTransactionResponse): CheckSlpTransactionResponse.AsObject;
  static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
  static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
  static serializeBinaryToWriter(message: CheckSlpTransactionResponse, writer: jspb.BinaryWriter): void;
  static deserializeBinary(bytes: Uint8Array): CheckSlpTransactionResponse;
  static deserializeBinaryFromReader(message: CheckSlpTransactionResponse, reader: jspb.BinaryReader): CheckSlpTransactionResponse;
}

export namespace CheckSlpTransactionResponse {
  export type AsObject = {
    isValid: boolean,
    invalidReason: string,
    bestHeight: number,
    bestTicks: number,
  }
}

export class SubscribeTransactionsRequest extends jspb.Message {
  hasSubscribe(): boolean;
  clearSubscribe(): void;
  getSubscribe(): TransactionFilter | undefined;
  setSubscribe(value?: TransactionFilter): void;

  hasUnsubscribe(): boolean;
  clearUnsubscribe(): void;
  getUnsubscribe(): TransactionFilter | undefined;
  setUnsubscribe(value?: TransactionFilter): void;

  getIncludeMempool(): boolean;
  setIncludeMempool(value: boolean): void;

  getIncludeInBlock(): boolean;
  setIncludeInBlock(value: boolean): void;

  getSerializeTx(): boolean;
  setSerializeTx(value: boolean): void;

  serializeBinary(): Uint8Array;
  toObject(includeInstance?: boolean): SubscribeTransactionsRequest.AsObject;
  static toObject(includeInstance: boolean, msg: SubscribeTransactionsRequest): SubscribeTransactionsRequest.AsObject;
  static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
  static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
  static serializeBinaryToWriter(message: SubscribeTransactionsRequest, writer: jspb.BinaryWriter): void;
  static deserializeBinary(bytes: Uint8Array): SubscribeTransactionsRequest;
  static deserializeBinaryFromReader(message: SubscribeTransactionsRequest, reader: jspb.BinaryReader): SubscribeTransactionsRequest;
}

export namespace SubscribeTransactionsRequest {
  export type AsObject = {
    subscribe?: TransactionFilter.AsObject,
    unsubscribe?: TransactionFilter.AsObject,
    includeMempool: boolean,
    includeInBlock: boolean,
    serializeTx: boolean,
  }
}

export class SubscribeBlocksRequest extends jspb.Message {
  getFullBlock(): boolean;
  setFullBlock(value: boolean): void;

  getFullTransactions(): boolean;
  setFullTransactions(value: boolean): void;

  getSerializeBlock(): boolean;
  setSerializeBlock(value: boolean): void;

  serializeBinary(): Uint8Array;
  toObject(includeInstance?: boolean): SubscribeBlocksRequest.AsObject;
  static toObject(includeInstance: boolean, msg: SubscribeBlocksRequest): SubscribeBlocksRequest.AsObject;
  static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
  static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
  static serializeBinaryToWriter(message: SubscribeBlocksRequest, writer: jspb.BinaryWriter): void;
  static deserializeBinary(bytes: Uint8Array): SubscribeBlocksRequest;
  static deserializeBinaryFromReader(message: SubscribeBlocksRequest, reader: jspb.BinaryReader): SubscribeBlocksRequest;
}

export namespace SubscribeBlocksRequest {
  export type AsObject = {
    fullBlock: boolean,
    fullTransactions: boolean,
    serializeBlock: boolean,
  }
}

export class GetDoubleSpendProofRequest extends jspb.Message {
  hasProofHash(): boolean;
  clearProofHash(): void;
  getProofHash(): Uint8Array | string;
  getProofHash_asU8(): Uint8Array;
  getProofHash_asB64(): string;
  setProofHash(value: Uint8Array | string): void;

  hasTransactionHash(): boolean;
  clearTransactionHash(): void;
  getTransactionHash(): Uint8Array | string;
  getTransactionHash_asU8(): Uint8Array;
  getTransactionHash_asB64(): string;
  setTransactionHash(value: Uint8Array | string): void;

  hasOutpoint(): boolean;
  clearOutpoint(): void;
  getOutpoint(): Transaction.Input.Outpoint | undefined;
  setOutpoint(value?: Transaction.Input.Outpoint): void;

  getExcludeAncestors(): boolean;
  setExcludeAncestors(value: boolean): void;

  getQueryCase(): GetDoubleSpendProofRequest.QueryCase;
  serializeBinary(): Uint8Array;
  toObject(includeInstance?: boolean): GetDoubleSpendProofRequest.AsObject;
  static toObject(includeInstance: boolean, msg: GetDoubleSpendProofRequest): GetDoubleSpendProofRequest.AsObject;
  static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
  static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
  static serializeBinaryToWriter(message: GetDoubleSpendProofRequest, writer: jspb.BinaryWriter): void;
  static deserializeBinary(bytes: Uint8Array): GetDoubleSpendProofRequest;
  static deserializeBinaryFromReader(message: GetDoubleSpendProofRequest, reader: jspb.BinaryReader): GetDoubleSpendProofRequest;
}

export namespace GetDoubleSpendProofRequest {
  export type AsObject = {
    proofHash: Uint8Array | string,
    transactionHash: Uint8Array | string,
    outpoint?: Transaction.Input.Outpoint.AsObject,
    excludeAncestors: boolean,
  }

  export enum QueryCase {
    QUERY_NOT_SET = 0,
    PROOF_HASH = 1,
    TRANSACTION_HASH = 2,
    OUTPOINT = 3,
  }
}

export class GetDoubleSpendProofResponse extends jspb.Message {
  hasProof(): boolean;
  clearProof(): void;
  getProof(): DoubleSpendProof | undefined;
  setProof(value?: DoubleSpendProof): void;

  clearPathList(): void;
  getPathList(): Array<Uint8Array | string>;
  getPathList_asU8(): Array<Uint8Array>;
  getPathList_asB64(): Array<string>;
  setPathList(value: Array<Uint8Array | string>): void;
  addPath(value: Uint8Array | string, index?: number): Uint8Array | string;

  clearDescendantsList(): void;
  getDescendantsList(): Array<Uint8Array | string>;
  getDescendantsList_asU8(): Array<Uint8Array>;
  getDescendantsList_asB64(): Array<string>;
  setDescendantsList(value: Array<Uint8Array | string>): void;
  addDescendants(value: Uint8Array | string, index?: number): Uint8Array | string;

  serializeBinary(): Uint8Array;
  toObject(includeInstance?: boolean): GetDoubleSpendProofResponse.AsObject;
  static toObject(includeInstance: boolean, msg: GetDoubleSpendProofResponse): GetDoubleSpendProofResponse.AsObject;
  static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
  static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
  static serializeBinaryToWriter(message: GetDoubleSpendProofResponse, writer: jspb.BinaryWriter): void;
  static deserializeBinary(bytes: Uint8Array): GetDoubleSpendProofResponse;
  static deserializeBinaryFromReader(message: GetDoubleSpendProofResponse, reader: jspb.BinaryReader): GetDoubleSpendProofResponse;
}

export namespace GetDoubleSpendProofResponse {
  export type AsObject = {
    proof?: DoubleSpendProof.AsObject,
    pathList: Array<Uint8Array | string>,
    descendantsList: Array<Uint8Array | string>,
  }
}

export class GetDoubleSpendProofsRequest extends jspb.Message {
  getIncludeOrphans(): boolean;
  setIncludeOrphans(value: boolean): void;

  serializeBinary(): Uint8Array;
  toObject(includeInstance?: boolean): GetDoubleSpendProofsRequest.AsObject;
  static toObject(includeInstance: boolean, msg: GetDoubleSpendProofsRequest): GetDoubleSpendProofsRequest.AsObject;
  static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
  static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
  static serializeBinaryToWriter(message: GetDoubleSpendProofsRequest, writer: jspb.BinaryWriter): void;
  static deserializeBinary(bytes: Uint8Array): GetDoubleSpendProofsRequest;
  static deserializeBinaryFromReader(message: GetDoubleSpendProofsRequest, reader: jspb.BinaryReader): GetDoubleSpendProofsRequest;
}

export namespace GetDoubleSpendProofsRequest {
  export type AsObject = {
    includeOrphans: boolean,
  }
}

export class GetDoubleSpendProofsResponse extends jspb.Message {
  clearProofsList(): void;
  getProofsList(): Array<DoubleSpendProof>;
  setProofsList(value: Array<DoubleSpendProof>): void;
  addProofs(value?: DoubleSpendProof, index?: number): DoubleSpendProof;

  serializeBinary(): Uint8Array;
  toObject(includeInstance?: boolean): GetDoubleSpendProofsResponse.AsObject;
  static toObject(includeInstance: boolean, msg: GetDoubleSpendProofsResponse): GetDoubleSpendProofsResponse.AsObject;
  static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
  static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
  static serializeBinaryToWriter(message: GetDoubleSpendProofsResponse, writer: jspb.BinaryWriter): void;
  static deserializeBinary(bytes: Uint8Array): GetDoubleSpendProofsResponse;
  static deserializeBinaryFromReader(message: GetDoubleSpendProofsResponse, reader: jspb.BinaryReader): GetDoubleSpendProofsResponse;
}

export namespace GetDoubleSpendProofsResponse {
  export type AsObject = {
    proofsList: Array<DoubleSpendProof.AsObject>,
  }
}

export class GetDoubleSpendProofScoreRequest extends jspb.Message {
  getTransactionHash(): Uint8Array | string;
  getTransactionHash_asU8(): Uint8Array;
  getTransactionHash_asB64(): string;
  setTransactionHash(value: Uint8Array | string): void;

  serializeBinary(): Uint8Array;
  toObject(includeInstance?: boolean): GetDoubleSpendProofScoreRequest.AsObject;
  static toObject(includeInstance: boolean, msg: GetDoubleSpendProofScoreRequest): GetDoubleSpendProofScoreRequest.AsObject;
  static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
  static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
  static serializeBinaryToWriter(message: GetDoubleSpendProofScoreRequest, writer: jspb.BinaryWriter): void;
  static deserializeBinary(bytes: Uint8Array): GetDoubleSpendProofScoreRequest;
  static deserializeBinaryFromReader(message: GetDoubleSpendProofScoreRequest, reader: jspb.BinaryReader): GetDoubleSpendProofScoreRequest;
}

export namespace GetDoubleSpendProofScoreRequest {
  export type AsObject = {
    transactionHash: Uint8Array | string,
  }
}

export class GetDoubleSpendProofScoreResponse extends jspb.Message {
  getScore(): number;
  setScore(value: number): void;

  serializeBinary(): Uint8Array;
  toObject(includeInstance?: boolean): GetDoubleSpendProofScoreResponse.AsObject;
  static toObject(includeInstance: boolean, msg: GetDoubleSpendProofScoreResponse): GetDoubleSpendProofScoreResponse.AsObject;
  static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
  static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
  static serializeBinaryToWriter(message: GetDoubleSpendProofScoreResponse, writer: jspb.BinaryWriter): void;
  static deserializeBinary(bytes: Uint8Array): GetDoubleSpendProofScoreResponse;
  static deserializeBinaryFromReader(message: GetDoubleSpendProofScoreResponse, reader: jspb.BinaryReader): GetDoubleSpendProofScoreResponse;
}

export namespace GetDoubleSpendProofScoreResponse {
  export type AsObject = {
    score: number,
  }
}

export class SubscribeDoubleSpendProofsRequest extends jspb.Message {
  getIncludeMempool(): boolean;
  setIncludeMempool(value: boolean): void;

  serializeBinary(): Uint8Array;
  toObject(includeInstance?: boolean): SubscribeDoubleSpendProofsRequest.AsObject;
  static toObject(includeInstance: boolean, msg: SubscribeDoubleSpendProofsRequest): SubscribeDoubleSpendProofsRequest.AsObject;
  static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
  static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
  static serializeBinaryToWriter(message: SubscribeDoubleSpendProofsRequest, writer: jspb.BinaryWriter): void;
  static deserializeBinary(bytes: Uint8Array): SubscribeDoubleSpendProofsRequest;
  static deserializeBinaryFromReader(message: SubscribeDoubleSpendProofsRequest, reader: jspb.BinaryReader): SubscribeDoubleSpendProofsRequest;
}

export namespace SubscribeDoubleSpendProofsRequest {
  export type AsObject = {
    includeMempool: boolean,
  }
}

export class GetSlpTokenMetadataRequest extends jspb.Message {
  clearTokenIdsList(): void;
  getTokenIdsList(): Array<Uint8Array | string>;
  getTokenIdsList_asU8(): Array<Uint8Array>;
  getTokenIdsList_asB64(): Array<string>;
  setTokenIdsList(value: Array<Uint8Array | string>): void;
  addTokenIds(value: Uint8Array | string, index?: number): Uint8Array | string;

  serializeBinary(): Uint8Array;
  toObject(includeInstance?: boolean): GetSlpTokenMetadataRequest.AsObject;
  static toObject(includeInstance: boolean, msg: GetSlpTokenMetadataRequest): GetSlpTokenMetadataRequest.AsObject;
  static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
  static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
  static serializeBinaryToWriter(message: GetSlpTokenMetadataRequest, writer: jspb.BinaryWriter): void;
  static deserializeBinary(bytes: Uint8Array): GetSlpTokenMetadataRequest;
  static deserializeBinaryFromReader(message: GetSlpTokenMetadataRequest, reader: jspb.BinaryReader): GetSlpTokenMetadataRequest;
}

export namespace GetSlpTokenMetadataRequest {
  export type AsObject = {
    tokenIdsList: Array<Uint8Array | string>,
  }
}

export class GetSlpTokenMetadataResponse extends jspb.Message {
  clearTokenMetadataList(): void;
  getTokenMetadataList(): Array<SlpTokenMetadata>;
  setTokenMetadataList(value: Array<SlpTokenMetadata>): void;
  addTokenMetadata(value?: SlpTokenMetadata, index?: number): SlpTokenMetadata;

  serializeBinary(): Uint8Array;
  toObject(includeInstance?: boolean): GetSlpTokenMetadataResponse.AsObject;
  static toObject(includeInstance: boolean, msg: GetSlpTokenMetadataResponse): GetSlpTokenMetadataResponse.AsObject;
  static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
  static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
  static serializeBinaryToWriter(message: GetSlpTokenMetadataResponse, writer: jspb.BinaryWriter): void;
  static deserializeBinary(bytes: Uint8Array): GetSlpTokenMetadataResponse;
  static deserializeBinaryFromReader(message: GetSlpTokenMetadataResponse, reader: jspb.BinaryReader): GetSlpTokenMetadataResponse;
}

export namespace GetSlpTokenMetadataResponse {
  export type AsObject = {
    tokenMetadataList: Array<SlpTokenMetadata.AsObject>,
  }
}

export class GetSlpParsedScriptRequest extends jspb.Message {
  getSlpOpreturnScript(): Uint8Array | string;
  getSlpOpreturnScript_asU8(): Uint8Array;
  getSlpOpreturnScript_asB64(): string;
  setSlpOpreturnScript(value: Uint8Array | string): void;

  serializeBinary(): Uint8Array;
  toObject(includeInstance?: boolean): GetSlpParsedScriptRequest.AsObject;
  static toObject(includeInstance: boolean, msg: GetSlpParsedScriptRequest): GetSlpParsedScriptRequest.AsObject;
  static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
  static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
  static serializeBinaryToWriter(message: GetSlpParsedScriptRequest, writer: jspb.BinaryWriter): void;
  static deserializeBinary(bytes: Uint8Array): GetSlpParsedScriptRequest;
  static deserializeBinaryFromReader(message: GetSlpParsedScriptRequest, reader: jspb.BinaryReader): GetSlpParsedScriptRequest;
}

export namespace GetSlpParsedScriptRequest {
  export type AsObject = {
    slpOpreturnScript: Uint8Array | string,
  }
}

export class GetSlpParsedScriptResponse extends jspb.Message {
  getParsingError(): string;
  setParsingError(value: string): void;

  getTokenId(): Uint8Array | string;
  getTokenId_asU8(): Uint8Array;
  getTokenId_asB64(): string;
  setTokenId(value: Uint8Array | string): void;

  getSlpAction(): SlpActionMap[keyof SlpActionMap];
  setSlpAction(value: SlpActionMap[keyof SlpActionMap]): void;

  getTokenType(): SlpTokenTypeMap[keyof SlpTokenTypeMap];
  setTokenType(value: SlpTokenTypeMap[keyof SlpTokenTypeMap]): void;

  hasV1Genesis(): boolean;
  clearV1Genesis(): void;
  getV1Genesis(): SlpV1GenesisMetadata | undefined;
  setV1Genesis(value?: SlpV1GenesisMetadata): void;

  hasV1Mint(): boolean;
  clearV1Mint(): void;
  getV1Mint(): SlpV1MintMetadata | undefined;
  setV1Mint(value?: SlpV1MintMetadata): void;

  hasV1Send(): boolean;
  clearV1Send(): void;
  getV1Send(): SlpV1SendMetadata | undefined;
  setV1Send(value?: SlpV1SendMetadata): void;

  hasV1Nft1ChildGenesis(): boolean;
  clearV1Nft1ChildGenesis(): void;
  getV1Nft1ChildGenesis(): SlpV1Nft1ChildGenesisMetadata | undefined;
  setV1Nft1ChildGenesis(value?: SlpV1Nft1ChildGenesisMetadata): void;

  hasV1Nft1ChildSend(): boolean;
  clearV1Nft1ChildSend(): void;
  getV1Nft1ChildSend(): SlpV1Nft1ChildSendMetadata | undefined;
  setV1Nft1ChildSend(value?: SlpV1Nft1ChildSendMetadata): void;

  getSlpMetadataCase(): GetSlpParsedScriptResponse.SlpMetadataCase;
  serializeBinary(): Uint8Array;
  toObject(includeInstance?: boolean): GetSlpParsedScriptResponse.AsObject;
  static toObject(includeInstance: boolean, msg: GetSlpParsedScriptResponse): GetSlpParsedScriptResponse.AsObject;
  static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
  static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
  static serializeBinaryToWriter(message: GetSlpParsedScriptResponse, writer: jspb.BinaryWriter): void;
  static deserializeBinary(bytes: Uint8Array): GetSlpParsedScriptResponse;
  static deserializeBinaryFromReader(message: GetSlpParsedScriptResponse, reader: jspb.BinaryReader): GetSlpParsedScriptResponse;
}

export namespace GetSlpParsedScriptResponse {
  export type AsObject = {
    parsingError: string,
    tokenId: Uint8Array | string,
    slpAction: SlpActionMap[keyof SlpActionMap],
    tokenType: SlpTokenTypeMap[keyof SlpTokenTypeMap],
    v1Genesis?: SlpV1GenesisMetadata.AsObject,
    v1Mint?: SlpV1MintMetadata.AsObject,
    v1Send?: SlpV1SendMetadata.AsObject,
    v1Nft1ChildGenesis?: SlpV1Nft1ChildGenesisMetadata.AsObject,
    v1Nft1ChildSend?: SlpV1Nft1ChildSendMetadata.AsObject,
  }

  export enum SlpMetadataCase {
    SLP_METADATA_NOT_SET = 0,
    V1_GENESIS = 5,
    V1_MINT = 6,
    V1_SEND = 7,
    V1_NFT1_CHILD_GENESIS = 8,
    V1_NFT1_CHILD_SEND = 9,
  }
}

export class GetSlpTrustedValidationRequest extends jspb.Message {
  clearQueriesList(): void;
  getQueriesList(): Array<GetSlpTrustedValidationRequest.Query>;
  setQueriesList(value: Array<GetSlpTrustedValidationRequest.Query>): void;
  addQueries(value?: GetSlpTrustedValidationRequest.Query, index?: number): GetSlpTrustedValidationRequest.Query;

  getIncludeGraphsearchCount(): boolean;
  setIncludeGraphsearchCount(value: boolean): void;

  serializeBinary(): Uint8Array;
  toObject(includeInstance?: boolean): GetSlpTrustedValidationRequest.AsObject;
  static toObject(includeInstance: boolean, msg: GetSlpTrustedValidationRequest): GetSlpTrustedValidationRequest.AsObject;
  static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
  static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
  static serializeBinaryToWriter(message: GetSlpTrustedValidationRequest, writer: jspb.BinaryWriter): void;
  static deserializeBinary(bytes: Uint8Array): GetSlpTrustedValidationRequest;
  static deserializeBinaryFromReader(message: GetSlpTrustedValidationRequest, reader: jspb.BinaryReader): GetSlpTrustedValidationRequest;
}

export namespace GetSlpTrustedValidationRequest {
  export type AsObject = {
    queriesList: Array<GetSlpTrustedValidationRequest.Query.AsObject>,
    includeGraphsearchCount: boolean,
  }

  export class Query extends jspb.Message {
    getPrevOutHash(): Uint8Array | string;
    getPrevOutHash_asU8(): Uint8Array;
    getPrevOutHash_asB64(): string;
    setPrevOutHash(value: Uint8Array | string): void;

    getPrevOutVout(): number;
    setPrevOutVout(value: number): void;

    clearGraphsearchValidHashesList(): void;
    getGraphsearchValidHashesList(): Array<Uint8Array | string>;
    getGraphsearchValidHashesList_asU8(): Array<Uint8Array>;
    getGraphsearchValidHashesList_asB64(): Array<string>;
    setGraphsearchValidHashesList(value: Array<Uint8Array | string>): void;
    addGraphsearchValidHashes(value: Uint8Array | string, index?: number): Uint8Array | string;

    serializeBinary(): Uint8Array;
    toObject(includeInstance?: boolean): Query.AsObject;
    static toObject(includeInstance: boolean, msg: Query): Query.AsObject;
    static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
    static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
    static serializeBinaryToWriter(message: Query, writer: jspb.BinaryWriter): void;
    static deserializeBinary(bytes: Uint8Array): Query;
    static deserializeBinaryFromReader(message: Query, reader: jspb.BinaryReader): Query;
  }

  export namespace Query {
    export type AsObject = {
      prevOutHash: Uint8Array | string,
      prevOutVout: number,
      graphsearchValidHashesList: Array<Uint8Array | string>,
    }
  }
}

export class GetSlpTrustedValidationResponse extends jspb.Message {
  clearResultsList(): void;
  getResultsList(): Array<GetSlpTrustedValidationResponse.ValidityResult>;
  setResultsList(value: Array<GetSlpTrustedValidationResponse.ValidityResult>): void;
  addResults(value?: GetSlpTrustedValidationResponse.ValidityResult, index?: number): GetSlpTrustedValidationResponse.ValidityResult;

  serializeBinary(): Uint8Array;
  toObject(includeInstance?: boolean): GetSlpTrustedValidationResponse.AsObject;
  static toObject(includeInstance: boolean, msg: GetSlpTrustedValidationResponse): GetSlpTrustedValidationResponse.AsObject;
  static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
  static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
  static serializeBinaryToWriter(message: GetSlpTrustedValidationResponse, writer: jspb.BinaryWriter): void;
  static deserializeBinary(bytes: Uint8Array): GetSlpTrustedValidationResponse;
  static deserializeBinaryFromReader(message: GetSlpTrustedValidationResponse, reader: jspb.BinaryReader): GetSlpTrustedValidationResponse;
}

export namespace GetSlpTrustedValidationResponse {
  export type AsObject = {
    resultsList: Array<GetSlpTrustedValidationResponse.ValidityResult.AsObject>,
  }

  export class ValidityResult extends jspb.Message {
    getPrevOutHash(): Uint8Array | string;
    getPrevOutHash_asU8(): Uint8Array;
    getPrevOutHash_asB64(): string;
    setPrevOutHash(value: Uint8Array | string): void;

    getPrevOutVout(): number;
    setPrevOutVout(value: number): void;

    getTokenId(): Uint8Array | string;
    getTokenId_asU8(): Uint8Array;
    getTokenId_asB64(): string;
    setTokenId(value: Uint8Array | string): void;

    getSlpAction(): SlpActionMap[keyof SlpActionMap];
    setSlpAction(value: SlpActionMap[keyof SlpActionMap]): void;

    getTokenType(): SlpTokenTypeMap[keyof SlpTokenTypeMap];
    setTokenType(value: SlpTokenTypeMap[keyof SlpTokenTypeMap]): void;

    hasV1TokenAmount(): boolean;
    clearV1TokenAmount(): void;
    getV1TokenAmount(): string;
    setV1TokenAmount(value: string): void;

    hasV1MintBaton(): boolean;
    clearV1MintBaton(): void;
    getV1MintBaton(): boolean;
    setV1MintBaton(value: boolean): void;

    getSlpTxnOpreturn(): Uint8Array | string;
    getSlpTxnOpreturn_asU8(): Uint8Array;
    getSlpTxnOpreturn_asB64(): string;
    setSlpTxnOpreturn(value: Uint8Array | string): void;

    getGraphsearchTxnCount(): number;
    setGraphsearchTxnCount(value: number): void;

    getValidityResultTypeCase(): ValidityResult.ValidityResultTypeCase;
    serializeBinary(): Uint8Array;
    toObject(includeInstance?: boolean): ValidityResult.AsObject;
    static toObject(includeInstance: boolean, msg: ValidityResult): ValidityResult.AsObject;
    static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
    static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
    static serializeBinaryToWriter(message: ValidityResult, writer: jspb.BinaryWriter): void;
    static deserializeBinary(bytes: Uint8Array): ValidityResult;
    static deserializeBinaryFromReader(message: ValidityResult, reader: jspb.BinaryReader): ValidityResult;
  }

  export namespace ValidityResult {
    export type AsObject = {
      prevOutHash: Uint8Array | string,
      prevOutVout: number,
      tokenId: Uint8Array | string,
      slpAction: SlpActionMap[keyof SlpActionMap],
      tokenType: SlpTokenTypeMap[keyof SlpTokenTypeMap],
      v1TokenAmount: string,
      v1MintBaton: boolean,
      slpTxnOpreturn: Uint8Array | string,
      graphsearchTxnCount: number,
    }

    export enum ValidityResultTypeCase {
      VALIDITY_RESULT_TYPE_NOT_SET = 0,
      V1_TOKEN_AMOUNT = 6,
      V1_MINT_BATON = 7,
    }
  }
}

export class GetSlpGraphSearchRequest extends jspb.Message {
  getHash(): Uint8Array | string;
  getHash_asU8(): Uint8Array;
  getHash_asB64(): string;
  setHash(value: Uint8Array | string): void;

  clearValidHashesList(): void;
  getValidHashesList(): Array<Uint8Array | string>;
  getValidHashesList_asU8(): Array<Uint8Array>;
  getValidHashesList_asB64(): Array<string>;
  setValidHashesList(value: Array<Uint8Array | string>): void;
  addValidHashes(value: Uint8Array | string, index?: number): Uint8Array | string;

  serializeBinary(): Uint8Array;
  toObject(includeInstance?: boolean): GetSlpGraphSearchRequest.AsObject;
  static toObject(includeInstance: boolean, msg: GetSlpGraphSearchRequest): GetSlpGraphSearchRequest.AsObject;
  static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
  static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
  static serializeBinaryToWriter(message: GetSlpGraphSearchRequest, writer: jspb.BinaryWriter): void;
  static deserializeBinary(bytes: Uint8Array): GetSlpGraphSearchRequest;
  static deserializeBinaryFromReader(message: GetSlpGraphSearchRequest, reader: jspb.BinaryReader): GetSlpGraphSearchRequest;
}

export namespace GetSlpGraphSearchRequest {
  export type AsObject = {
    hash: Uint8Array | string,
    validHashesList: Array<Uint8Array | string>,
  }
}

export class GetSlpGraphSearchResponse extends jspb.Message {
  clearTxdataList(): void;
  getTxdataList(): Array<Uint8Array | string>;
  getTxdataList_asU8(): Array<Uint8Array>;
  getTxdataList_asB64(): Array<string>;
  setTxdataList(value: Array<Uint8Array | string>): void;
  addTxdata(value: Uint8Array | string, index?: number): Uint8Array | string;

  serializeBinary(): Uint8Array;
  toObject(includeInstance?: boolean): GetSlpGraphSearchResponse.AsObject;
  static toObject(includeInstance: boolean, msg: GetSlpGraphSearchResponse): GetSlpGraphSearchResponse.AsObject;
  static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
  static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
  static serializeBinaryToWriter(message: GetSlpGraphSearchResponse, writer: jspb.BinaryWriter): void;
  static deserializeBinary(bytes: Uint8Array): GetSlpGraphSearchResponse;
  static deserializeBinaryFromReader(message: GetSlpGraphSearchResponse, reader: jspb.BinaryReader): GetSlpGraphSearchResponse;
}

export namespace GetSlpGraphSearchResponse {
  export type AsObject = {
    txdataList: Array<Uint8Array | string>,
  }
}

export class BlockNotification extends jspb.Message {
  getType(): BlockNotification.TypeMap[keyof BlockNotification.TypeMap];
  setType(value: BlockNotification.TypeMap[keyof BlockNotification.TypeMap]): void;

  hasBlockInfo(): boolean;
  clearBlockInfo(): void;
  getBlockInfo(): BlockInfo | undefined;
  setBlockInfo(value?: BlockInfo): void;

  hasMarshaledBlock(): boolean;
  clearMarshaledBlock(): void;
  getMarshaledBlock(): Block | undefined;
  setMarshaledBlock(value?: Block): void;

  hasSerializedBlock(): boolean;
  clearSerializedBlock(): void;
  getSerializedBlock(): Uint8Array | string;
  getSerializedBlock_asU8(): Uint8Array;
  getSerializedBlock_asB64(): string;
  setSerializedBlock(value: Uint8Array | string): void;

  getBlockCase(): BlockNotification.BlockCase;
  serializeBinary(): Uint8Array;
  toObject(includeInstance?: boolean): BlockNotification.AsObject;
  static toObject(includeInstance: boolean, msg: BlockNotification): BlockNotification.AsObject;
  static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
  static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
  static serializeBinaryToWriter(message: BlockNotification, writer: jspb.BinaryWriter): void;
  static deserializeBinary(bytes: Uint8Array): BlockNotification;
  static deserializeBinaryFromReader(message: BlockNotification, reader: jspb.BinaryReader): BlockNotification;
}

export namespace BlockNotification {
  export type AsObject = {
    type: BlockNotification.TypeMap[keyof BlockNotification.TypeMap],
    blockInfo?: BlockInfo.AsObject,
    marshaledBlock?: Block.AsObject,
    serializedBlock: Uint8Array | string,
  }

  export interface TypeMap {
    CONNECTED: 0;
    DISCONNECTED: 1;
  }

  export const Type: TypeMap;

  export enum BlockCase {
    BLOCK_NOT_SET = 0,
    BLOCK_INFO = 2,
    MARSHALED_BLOCK = 3,
    SERIALIZED_BLOCK = 4,
  }
}

export class TransactionNotification extends jspb.Message {
  getType(): TransactionNotification.TypeMap[keyof TransactionNotification.TypeMap];
  setType(value: TransactionNotification.TypeMap[keyof TransactionNotification.TypeMap]): void;

  hasConfirmedTransaction(): boolean;
  clearConfirmedTransaction(): void;
  getConfirmedTransaction(): Transaction | undefined;
  setConfirmedTransaction(value?: Transaction): void;

  hasUnconfirmedTransaction(): boolean;
  clearUnconfirmedTransaction(): void;
  getUnconfirmedTransaction(): MempoolTransaction | undefined;
  setUnconfirmedTransaction(value?: MempoolTransaction): void;

  hasSerializedTransaction(): boolean;
  clearSerializedTransaction(): void;
  getSerializedTransaction(): Uint8Array | string;
  getSerializedTransaction_asU8(): Uint8Array;
  getSerializedTransaction_asB64(): string;
  setSerializedTransaction(value: Uint8Array | string): void;

  getTransactionCase(): TransactionNotification.TransactionCase;
  serializeBinary(): Uint8Array;
  toObject(includeInstance?: boolean): TransactionNotification.AsObject;
  static toObject(includeInstance: boolean, msg: TransactionNotification): TransactionNotification.AsObject;
  static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
  static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
  static serializeBinaryToWriter(message: TransactionNotification, writer: jspb.BinaryWriter): void;
  static deserializeBinary(bytes: Uint8Array): TransactionNotification;
  static deserializeBinaryFromReader(message: TransactionNotification, reader: jspb.BinaryReader): TransactionNotification;
}

export namespace TransactionNotification {
  export type AsObject = {
    type: TransactionNotification.TypeMap[keyof TransactionNotification.TypeMap],
    confirmedTransaction?: Transaction.AsObject,
    unconfirmedTransaction?: MempoolTransaction.AsObject,
    serializedTransaction: Uint8Array | string,
  }

  export interface TypeMap {
    UNCONFIRMED: 0;
    CONFIRMED: 1;
  }

  export const Type: TypeMap;

  export enum TransactionCase {
    TRANSACTION_NOT_SET = 0,
    CONFIRMED_TRANSACTION = 2,
    UNCONFIRMED_TRANSACTION = 3,
    SERIALIZED_TRANSACTION = 4,
  }
}

export class DoubleSpendProofNotification extends jspb.Message {
  hasProof(): boolean;
  clearProof(): void;
  getProof(): DoubleSpendProof | undefined;
  setProof(value?: DoubleSpendProof): void;

  serializeBinary(): Uint8Array;
  toObject(includeInstance?: boolean): DoubleSpendProofNotification.AsObject;
  static toObject(includeInstance: boolean, msg: DoubleSpendProofNotification): DoubleSpendProofNotification.AsObject;
  static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
  static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
  static serializeBinaryToWriter(message: DoubleSpendProofNotification, writer: jspb.BinaryWriter): void;
  static deserializeBinary(bytes: Uint8Array): DoubleSpendProofNotification;
  static deserializeBinaryFromReader(message: DoubleSpendProofNotification, reader: jspb.BinaryReader): DoubleSpendProofNotification;
}

export namespace DoubleSpendProofNotification {
  export type AsObject = {
    proof?: DoubleSpendProof.AsObject,
  }
}

export class DoubleSpendProof extends jspb.Message {
  getHash(): Uint8Array | string;
  getHash_asU8(): Uint8Array;
  getHash_asB64(): string;
  setHash(value: Uint8Array | string): void;

  getTransactionHash(): Uint8Array | string;
  getTransactionHash_asU8(): Uint8Array;
  getTransactionHash_asB64(): string;
  setTransactionHash(value: Uint8Array | string): void;

  hasOutpoint(): boolean;
  clearOutpoint(): void;
  getOutpoint(): Transaction.Input.Outpoint | undefined;
  setOutpoint(value?: Transaction.Input.Outpoint): void;

  hasFirstSpender(): boolean;
  clearFirstSpender(): void;
  getFirstSpender(): DoubleSpendProof.Spender | undefined;
  setFirstSpender(value?: DoubleSpendProof.Spender): void;

  hasDoubleSpender(): boolean;
  clearDoubleSpender(): void;
  getDoubleSpender(): DoubleSpendProof.Spender | undefined;
  setDoubleSpender(value?: DoubleSpendProof.Spender): void;

  getSerializedProof(): Uint8Array | string;
  getSerializedProof_asU8(): Uint8Array;
  getSerializedProof_asB64(): string;
  setSerializedProof(value: Uint8Array | string): void;

  serializeBinary(): Uint8Array;
  toObject(includeInstance?: boolean): DoubleSpendProof.AsObject;
  static toObject(includeInstance: boolean, msg: DoubleSpendProof): DoubleSpendProof.AsObject;
  static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
  static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
  static serializeBinaryToWriter(message: DoubleSpendProof, writer: jspb.BinaryWriter): void;
  static deserializeBinary(bytes: Uint8Array): DoubleSpendProof;
  static deserializeBinaryFromReader(message: DoubleSpendProof, reader: jspb.BinaryReader): DoubleSpendProof;
}

export namespace DoubleSpendProof {
  export type AsObject = {
    hash: Uint8Array | string,
    transactionHash: Uint8Array | string,
    outpoint?: Transaction.Input.Outpoint.AsObject,
    firstSpender?: DoubleSpendProof.Spender.AsObject,
    doubleSpender?: DoubleSpendProof.Spender.AsObject,
    serializedProof: Uint8Array | string,
  }

  export class Spender extends jspb.Message {
    getVersion(): number;
    setVersion(value: number): void;

    getSequence(): number;
    setSequence(value: number): void;

    getLockTime(): number;
    setLockTime(value: number): void;

    getHashPrevOutputs(): Uint8Array | string;
    getHashPrevOutputs_asU8(): Uint8Array;
    getHashPrevOutputs_asB64(): string;
    setHashPrevOutputs(value: Uint8Array | string): void;

    getHashSequence(): Uint8Array | string;
    getHashSequence_asU8(): Uint8Array;
    getHashSequence_asB64(): string;
    setHashSequence(value: Uint8Array | string): void;

    getHashOutputs(): Uint8Array | string;
    getHashOutputs_asU8(): Uint8Array;
    getHashOutputs_asB64(): string;
    setHashOutputs(value: Uint8Array | string): void;

    clearPushDataList(): void;
    getPushDataList(): Array<Uint8Array | string>;
    getPushDataList_asU8(): Array<Uint8Array>;
    getPushDataList_asB64(): Array<string>;
    setPushDataList(value: Array<Uint8Array | string>): void;
    addPushData(value: Uint8Array | string, index?: number): Uint8Array | string;

    serializeBinary(): Uint8Array;
    toObject(includeInstance?: boolean): Spender.AsObject;
    static toObject(includeInstance: boolean, msg: Spender): Spender.AsObject;
    static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
    static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
    static serializeBinaryToWriter(message: Spender, writer: jspb.BinaryWriter): void;
    static deserializeBinary(bytes: Uint8Array): Spender;
    static deserializeBinaryFromReader(message: Spender, reader: jspb.BinaryReader): Spender;
  }

  export namespace Spender {
    export type AsObject = {
      version: number,
      sequence: number,
      lockTime: number,
      hashPrevOutputs: Uint8Array | string,
      hashSequence: Uint8Array | string,
      hashOutputs: Uint8Array | string,
      pushDataList: Array<Uint8Array | string>,
    }
  }
}

export class BlockInfo extends jspb.Message {
  getHash(): Uint8Array | string;
  getHash_asU8(): Uint8Array;
  getHash_asB64(): string;
  setHash(value: Uint8Array | string): void;

  getHeight(): number;
  setHeight(value: number): void;

  getVersion(): number;
  setVersion(value: number): void;

  getPreviousBlock(): Uint8Array | string;
  getPreviousBlock_asU8(): Uint8Array;
  getPreviousBlock_asB64(): string;
  setPreviousBlock(value: Uint8Array | string): void;

  getMerkleRoot(): Uint8Array | string;
  getMerkleRoot_asU8(): Uint8Array;
  getMerkleRoot_asB64(): string;
  setMerkleRoot(value: Uint8Array | string): void;

  getTimestamp(): number;
  setTimestamp(value: number): void;

  getBits(): number;
  setBits(value: number): void;

  getNonce(): number;
  setNonce(value: number): void;

  getConfirmations(): number;
  setConfirmations(value: number): void;

  getDifficulty(): number;
  setDifficulty(value: number): void;

  getNextBlockHash(): Uint8Array | string;
  getNextBlockHash_asU8(): Uint8Array;
  getNextBlockHash_asB64(): string;
  setNextBlockHash(value: Uint8Array | string): void;

  getSize(): number;
  setSize(value: number): void;

  getMedianTime(): number;
  setMedianTime(value: number): void;

  getTicks(): number;
  setTicks(value: number): void;

  getConfirmationsTicks(): number;
  setConfirmationsTicks(value: number): void;

  getTargetTime(): number;
  setTargetTime(value: number): void;

  getNextTargetTime(): number;
  setNextTargetTime(value: number): void;

  serializeBinary(): Uint8Array;
  toObject(includeInstance?: boolean): BlockInfo.AsObject;
  static toObject(includeInstance: boolean, msg: BlockInfo): BlockInfo.AsObject;
  static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
  static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
  static serializeBinaryToWriter(message: BlockInfo, writer: jspb.BinaryWriter): void;
  static deserializeBinary(bytes: Uint8Array): BlockInfo;
  static deserializeBinaryFromReader(message: BlockInfo, reader: jspb.BinaryReader): BlockInfo;
}

export namespace BlockInfo {
  export type AsObject = {
    hash: Uint8Array | string,
    height: number,
    version: number,
    previousBlock: Uint8Array | string,
    merkleRoot: Uint8Array | string,
    timestamp: number,
    bits: number,
    nonce: number,
    confirmations: number,
    difficulty: number,
    nextBlockHash: Uint8Array | string,
    size: number,
    medianTime: number,
    ticks: number,
    confirmationsTicks: number,
    targetTime: number,
    nextTargetTime: number,
  }
}

export class Block extends jspb.Message {
  hasInfo(): boolean;
  clearInfo(): void;
  getInfo(): BlockInfo | undefined;
  setInfo(value?: BlockInfo): void;

  clearTransactionDataList(): void;
  getTransactionDataList(): Array<Block.TransactionData>;
  setTransactionDataList(value: Array<Block.TransactionData>): void;
  addTransactionData(value?: Block.TransactionData, index?: number): Block.TransactionData;

  serializeBinary(): Uint8Array;
  toObject(includeInstance?: boolean): Block.AsObject;
  static toObject(includeInstance: boolean, msg: Block): Block.AsObject;
  static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
  static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
  static serializeBinaryToWriter(message: Block, writer: jspb.BinaryWriter): void;
  static deserializeBinary(bytes: Uint8Array): Block;
  static deserializeBinaryFromReader(message: Block, reader: jspb.BinaryReader): Block;
}

export namespace Block {
  export type AsObject = {
    info?: BlockInfo.AsObject,
    transactionDataList: Array<Block.TransactionData.AsObject>,
  }

  export class TransactionData extends jspb.Message {
    hasTransactionHash(): boolean;
    clearTransactionHash(): void;
    getTransactionHash(): Uint8Array | string;
    getTransactionHash_asU8(): Uint8Array;
    getTransactionHash_asB64(): string;
    setTransactionHash(value: Uint8Array | string): void;

    hasTransaction(): boolean;
    clearTransaction(): void;
    getTransaction(): Transaction | undefined;
    setTransaction(value?: Transaction): void;

    getTxidsOrTxsCase(): TransactionData.TxidsOrTxsCase;
    serializeBinary(): Uint8Array;
    toObject(includeInstance?: boolean): TransactionData.AsObject;
    static toObject(includeInstance: boolean, msg: TransactionData): TransactionData.AsObject;
    static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
    static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
    static serializeBinaryToWriter(message: TransactionData, writer: jspb.BinaryWriter): void;
    static deserializeBinary(bytes: Uint8Array): TransactionData;
    static deserializeBinaryFromReader(message: TransactionData, reader: jspb.BinaryReader): TransactionData;
  }

  export namespace TransactionData {
    export type AsObject = {
      transactionHash: Uint8Array | string,
      transaction?: Transaction.AsObject,
    }

    export enum TxidsOrTxsCase {
      TXIDS_OR_TXS_NOT_SET = 0,
      TRANSACTION_HASH = 1,
      TRANSACTION = 2,
    }
  }
}

export class Transaction extends jspb.Message {
  getHash(): Uint8Array | string;
  getHash_asU8(): Uint8Array;
  getHash_asB64(): string;
  setHash(value: Uint8Array | string): void;

  getVersion(): number;
  setVersion(value: number): void;

  clearInputsList(): void;
  getInputsList(): Array<Transaction.Input>;
  setInputsList(value: Array<Transaction.Input>): void;
  addInputs(value?: Transaction.Input, index?: number): Transaction.Input;

  clearOutputsList(): void;
  getOutputsList(): Array<Transaction.Output>;
  setOutputsList(value: Array<Transaction.Output>): void;
  addOutputs(value?: Transaction.Output, index?: number): Transaction.Output;

  getLockTime(): number;
  setLockTime(value: number): void;

  getSize(): number;
  setSize(value: number): void;

  getTimestamp(): number;
  setTimestamp(value: number): void;

  getConfirmations(): number;
  setConfirmations(value: number): void;

  getBlockHeight(): number;
  setBlockHeight(value: number): void;

  getBlockHash(): Uint8Array | string;
  getBlockHash_asU8(): Uint8Array;
  getBlockHash_asB64(): string;
  setBlockHash(value: Uint8Array | string): void;

  hasSlpTransactionInfo(): boolean;
  clearSlpTransactionInfo(): void;
  getSlpTransactionInfo(): SlpTransactionInfo | undefined;
  setSlpTransactionInfo(value?: SlpTransactionInfo): void;

  getConfirmationsTicks(): number;
  setConfirmationsTicks(value: number): void;

  getBlockTicks(): number;
  setBlockTicks(value: number): void;

  serializeBinary(): Uint8Array;
  toObject(includeInstance?: boolean): Transaction.AsObject;
  static toObject(includeInstance: boolean, msg: Transaction): Transaction.AsObject;
  static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
  static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
  static serializeBinaryToWriter(message: Transaction, writer: jspb.BinaryWriter): void;
  static deserializeBinary(bytes: Uint8Array): Transaction;
  static deserializeBinaryFromReader(message: Transaction, reader: jspb.BinaryReader): Transaction;
}

export namespace Transaction {
  export type AsObject = {
    hash: Uint8Array | string,
    version: number,
    inputsList: Array<Transaction.Input.AsObject>,
    outputsList: Array<Transaction.Output.AsObject>,
    lockTime: number,
    size: number,
    timestamp: number,
    confirmations: number,
    blockHeight: number,
    blockHash: Uint8Array | string,
    slpTransactionInfo?: SlpTransactionInfo.AsObject,
    confirmationsTicks: number,
    blockTicks: number,
  }

  export class Input extends jspb.Message {
    getIndex(): number;
    setIndex(value: number): void;

    hasOutpoint(): boolean;
    clearOutpoint(): void;
    getOutpoint(): Transaction.Input.Outpoint | undefined;
    setOutpoint(value?: Transaction.Input.Outpoint): void;

    getSignatureScript(): Uint8Array | string;
    getSignatureScript_asU8(): Uint8Array;
    getSignatureScript_asB64(): string;
    setSignatureScript(value: Uint8Array | string): void;

    getSequence(): number;
    setSequence(value: number): void;

    getValue(): number;
    setValue(value: number): void;

    getPreviousScript(): Uint8Array | string;
    getPreviousScript_asU8(): Uint8Array;
    getPreviousScript_asB64(): string;
    setPreviousScript(value: Uint8Array | string): void;

    getAddress(): string;
    setAddress(value: string): void;

    hasSlpToken(): boolean;
    clearSlpToken(): void;
    getSlpToken(): SlpToken | undefined;
    setSlpToken(value?: SlpToken): void;

    hasCashToken(): boolean;
    clearCashToken(): void;
    getCashToken(): CashToken | undefined;
    setCashToken(value?: CashToken): void;

    serializeBinary(): Uint8Array;
    toObject(includeInstance?: boolean): Input.AsObject;
    static toObject(includeInstance: boolean, msg: Input): Input.AsObject;
    static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
    static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
    static serializeBinaryToWriter(message: Input, writer: jspb.BinaryWriter): void;
    static deserializeBinary(bytes: Uint8Array): Input;
    static deserializeBinaryFromReader(message: Input, reader: jspb.BinaryReader): Input;
  }

  export namespace Input {
    export type AsObject = {
      index: number,
      outpoint?: Transaction.Input.Outpoint.AsObject,
      signatureScript: Uint8Array | string,
      sequence: number,
      value: number,
      previousScript: Uint8Array | string,
      address: string,
      slpToken?: SlpToken.AsObject,
      cashToken?: CashToken.AsObject,
    }

    export class Outpoint extends jspb.Message {
      getHash(): Uint8Array | string;
      getHash_asU8(): Uint8Array;
      getHash_asB64(): string;
      setHash(value: Uint8Array | string): void;

      getIndex(): number;
      setIndex(value: number): void;

      serializeBinary(): Uint8Array;
      toObject(includeInstance?: boolean): Outpoint.AsObject;
      static toObject(includeInstance: boolean, msg: Outpoint): Outpoint.AsObject;
      static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
      static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
      static serializeBinaryToWriter(message: Outpoint, writer: jspb.BinaryWriter): void;
      static deserializeBinary(bytes: Uint8Array): Outpoint;
      static deserializeBinaryFromReader(message: Outpoint, reader: jspb.BinaryReader): Outpoint;
    }

    export namespace Outpoint {
      export type AsObject = {
        hash: Uint8Array | string,
        index: number,
      }
    }
  }

  export class Output extends jspb.Message {
    getIndex(): number;
    setIndex(value: number): void;

    getValue(): number;
    setValue(value: number): void;

    getPubkeyScript(): Uint8Array | string;
    getPubkeyScript_asU8(): Uint8Array;
    getPubkeyScript_asB64(): string;
    setPubkeyScript(value: Uint8Array | string): void;

    getAddress(): string;
    setAddress(value: string): void;

    getScriptClass(): string;
    setScriptClass(value: string): void;

    getDisassembledScript(): string;
    setDisassembledScript(value: string): void;

    hasSlpToken(): boolean;
    clearSlpToken(): void;
    getSlpToken(): SlpToken | undefined;
    setSlpToken(value?: SlpToken): void;

    hasCashToken(): boolean;
    clearCashToken(): void;
    getCashToken(): CashToken | undefined;
    setCashToken(value?: CashToken): void;

    serializeBinary(): Uint8Array;
    toObject(includeInstance?: boolean): Output.AsObject;
    static toObject(includeInstance: boolean, msg: Output): Output.AsObject;
    static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
    static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
    static serializeBinaryToWriter(message: Output, writer: jspb.BinaryWriter): void;
    static deserializeBinary(bytes: Uint8Array): Output;
    static deserializeBinaryFromReader(message: Output, reader: jspb.BinaryReader): Output;
  }

  export namespace Output {
    export type AsObject = {
      index: number,
      value: number,
      pubkeyScript: Uint8Array | string,
      address: string,
      scriptClass: string,
      disassembledScript: string,
      slpToken?: SlpToken.AsObject,
      cashToken?: CashToken.AsObject,
    }
  }
}

export class MempoolTransaction extends jspb.Message {
  hasTransaction(): boolean;
  clearTransaction(): void;
  getTransaction(): Transaction | undefined;
  setTransaction(value?: Transaction): void;

  getAddedTime(): number;
  setAddedTime(value: number): void;

  getAddedHeight(): number;
  setAddedHeight(value: number): void;

  getFee(): number;
  setFee(value: number): void;

  getFeePerKb(): number;
  setFeePerKb(value: number): void;

  getStartingPriority(): number;
  setStartingPriority(value: number): void;

  getAddedTicks(): number;
  setAddedTicks(value: number): void;

  serializeBinary(): Uint8Array;
  toObject(includeInstance?: boolean): MempoolTransaction.AsObject;
  static toObject(includeInstance: boolean, msg: MempoolTransaction): MempoolTransaction.AsObject;
  static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
  static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
  static serializeBinaryToWriter(message: MempoolTransaction, writer: jspb.BinaryWriter): void;
  static deserializeBinary(bytes: Uint8Array): MempoolTransaction;
  static deserializeBinaryFromReader(message: MempoolTransaction, reader: jspb.BinaryReader): MempoolTransaction;
}

export namespace MempoolTransaction {
  export type AsObject = {
    transaction?: Transaction.AsObject,
    addedTime: number,
    addedHeight: number,
    fee: number,
    feePerKb: number,
    startingPriority: number,
    addedTicks: number,
  }
}

export class UnspentOutput extends jspb.Message {
  hasOutpoint(): boolean;
  clearOutpoint(): void;
  getOutpoint(): Transaction.Input.Outpoint | undefined;
  setOutpoint(value?: Transaction.Input.Outpoint): void;

  getPubkeyScript(): Uint8Array | string;
  getPubkeyScript_asU8(): Uint8Array;
  getPubkeyScript_asB64(): string;
  setPubkeyScript(value: Uint8Array | string): void;

  getValue(): number;
  setValue(value: number): void;

  getIsCoinbase(): boolean;
  setIsCoinbase(value: boolean): void;

  getBlockHeight(): number;
  setBlockHeight(value: number): void;

  hasSlpToken(): boolean;
  clearSlpToken(): void;
  getSlpToken(): SlpToken | undefined;
  setSlpToken(value?: SlpToken): void;

  hasCashToken(): boolean;
  clearCashToken(): void;
  getCashToken(): CashToken | undefined;
  setCashToken(value?: CashToken): void;

  getBlockTicks(): number;
  setBlockTicks(value: number): void;

  serializeBinary(): Uint8Array;
  toObject(includeInstance?: boolean): UnspentOutput.AsObject;
  static toObject(includeInstance: boolean, msg: UnspentOutput): UnspentOutput.AsObject;
  static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
  static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
  static serializeBinaryToWriter(message: UnspentOutput, writer: jspb.BinaryWriter): void;
  static deserializeBinary(bytes: Uint8Array): UnspentOutput;
  static deserializeBinaryFromReader(message: UnspentOutput, reader: jspb.BinaryReader): UnspentOutput;
}

export namespace UnspentOutput {
  export type AsObject = {
    outpoint?: Transaction.Input.Outpoint.AsObject,
    pubkeyScript: Uint8Array | string,
    value: number,
    isCoinbase: boolean,
    blockHeight: number,
    slpToken?: SlpToken.AsObject,
    cashToken?: CashToken.AsObject,
    blockTicks: number,
  }
}

export class TransactionFilter extends jspb.Message {
  clearAddressesList(): void;
  getAddressesList(): Array<string>;
  setAddressesList(value: Array<string>): void;
  addAddresses(value: string, index?: number): string;

  clearOutpointsList(): void;
  getOutpointsList(): Array<Transaction.Input.Outpoint>;
  setOutpointsList(value: Array<Transaction.Input.Outpoint>): void;
  addOutpoints(value?: Transaction.Input.Outpoint, index?: number): Transaction.Input.Outpoint;

  clearDataElementsList(): void;
  getDataElementsList(): Array<Uint8Array | string>;
  getDataElementsList_asU8(): Array<Uint8Array>;
  getDataElementsList_asB64(): Array<string>;
  setDataElementsList(value: Array<Uint8Array | string>): void;
  addDataElements(value: Uint8Array | string, index?: number): Uint8Array | string;

  getAllTransactions(): boolean;
  setAllTransactions(value: boolean): void;

  getAllSlpTransactions(): boolean;
  setAllSlpTransactions(value: boolean): void;

  clearSlpTokenIdsList(): void;
  getSlpTokenIdsList(): Array<Uint8Array | string>;
  getSlpTokenIdsList_asU8(): Array<Uint8Array>;
  getSlpTokenIdsList_asB64(): Array<string>;
  setSlpTokenIdsList(value: Array<Uint8Array | string>): void;
  addSlpTokenIds(value: Uint8Array | string, index?: number): Uint8Array | string;

  serializeBinary(): Uint8Array;
  toObject(includeInstance?: boolean): TransactionFilter.AsObject;
  static toObject(includeInstance: boolean, msg: TransactionFilter): TransactionFilter.AsObject;
  static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
  static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
  static serializeBinaryToWriter(message: TransactionFilter, writer: jspb.BinaryWriter): void;
  static deserializeBinary(bytes: Uint8Array): TransactionFilter;
  static deserializeBinaryFromReader(message: TransactionFilter, reader: jspb.BinaryReader): TransactionFilter;
}

export namespace TransactionFilter {
  export type AsObject = {
    addressesList: Array<string>,
    outpointsList: Array<Transaction.Input.Outpoint.AsObject>,
    dataElementsList: Array<Uint8Array | string>,
    allTransactions: boolean,
    allSlpTransactions: boolean,
    slpTokenIdsList: Array<Uint8Array | string>,
  }
}

export class CashToken extends jspb.Message {
  getCategoryId(): Uint8Array | string;
  getCategoryId_asU8(): Uint8Array;
  getCategoryId_asB64(): string;
  setCategoryId(value: Uint8Array | string): void;

  getAmount(): string;
  setAmount(value: string): void;

  getCommitment(): Uint8Array | string;
  getCommitment_asU8(): Uint8Array;
  getCommitment_asB64(): string;
  setCommitment(value: Uint8Array | string): void;

  getBitfield(): Uint8Array | string;
  getBitfield_asU8(): Uint8Array;
  getBitfield_asB64(): string;
  setBitfield(value: Uint8Array | string): void;

  serializeBinary(): Uint8Array;
  toObject(includeInstance?: boolean): CashToken.AsObject;
  static toObject(includeInstance: boolean, msg: CashToken): CashToken.AsObject;
  static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
  static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
  static serializeBinaryToWriter(message: CashToken, writer: jspb.BinaryWriter): void;
  static deserializeBinary(bytes: Uint8Array): CashToken;
  static deserializeBinaryFromReader(message: CashToken, reader: jspb.BinaryReader): CashToken;
}

export namespace CashToken {
  export type AsObject = {
    categoryId: Uint8Array | string,
    amount: string,
    commitment: Uint8Array | string,
    bitfield: Uint8Array | string,
  }
}

export class SlpToken extends jspb.Message {
  getTokenId(): Uint8Array | string;
  getTokenId_asU8(): Uint8Array;
  getTokenId_asB64(): string;
  setTokenId(value: Uint8Array | string): void;

  getAmount(): string;
  setAmount(value: string): void;

  getIsMintBaton(): boolean;
  setIsMintBaton(value: boolean): void;

  getAddress(): string;
  setAddress(value: string): void;

  getDecimals(): number;
  setDecimals(value: number): void;

  getSlpAction(): SlpActionMap[keyof SlpActionMap];
  setSlpAction(value: SlpActionMap[keyof SlpActionMap]): void;

  getTokenType(): SlpTokenTypeMap[keyof SlpTokenTypeMap];
  setTokenType(value: SlpTokenTypeMap[keyof SlpTokenTypeMap]): void;

  serializeBinary(): Uint8Array;
  toObject(includeInstance?: boolean): SlpToken.AsObject;
  static toObject(includeInstance: boolean, msg: SlpToken): SlpToken.AsObject;
  static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
  static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
  static serializeBinaryToWriter(message: SlpToken, writer: jspb.BinaryWriter): void;
  static deserializeBinary(bytes: Uint8Array): SlpToken;
  static deserializeBinaryFromReader(message: SlpToken, reader: jspb.BinaryReader): SlpToken;
}

export namespace SlpToken {
  export type AsObject = {
    tokenId: Uint8Array | string,
    amount: string,
    isMintBaton: boolean,
    address: string,
    decimals: number,
    slpAction: SlpActionMap[keyof SlpActionMap],
    tokenType: SlpTokenTypeMap[keyof SlpTokenTypeMap],
  }
}

export class SlpTransactionInfo extends jspb.Message {
  getSlpAction(): SlpActionMap[keyof SlpActionMap];
  setSlpAction(value: SlpActionMap[keyof SlpActionMap]): void;

  getValidityJudgement(): SlpTransactionInfo.ValidityJudgementMap[keyof SlpTransactionInfo.ValidityJudgementMap];
  setValidityJudgement(value: SlpTransactionInfo.ValidityJudgementMap[keyof SlpTransactionInfo.ValidityJudgementMap]): void;

  getParseError(): string;
  setParseError(value: string): void;

  getTokenId(): Uint8Array | string;
  getTokenId_asU8(): Uint8Array;
  getTokenId_asB64(): string;
  setTokenId(value: Uint8Array | string): void;

  clearBurnFlagsList(): void;
  getBurnFlagsList(): Array<SlpTransactionInfo.BurnFlagsMap[keyof SlpTransactionInfo.BurnFlagsMap]>;
  setBurnFlagsList(value: Array<SlpTransactionInfo.BurnFlagsMap[keyof SlpTransactionInfo.BurnFlagsMap]>): void;
  addBurnFlags(value: SlpTransactionInfo.BurnFlagsMap[keyof SlpTransactionInfo.BurnFlagsMap], index?: number): SlpTransactionInfo.BurnFlagsMap[keyof SlpTransactionInfo.BurnFlagsMap];

  hasV1Genesis(): boolean;
  clearV1Genesis(): void;
  getV1Genesis(): SlpV1GenesisMetadata | undefined;
  setV1Genesis(value?: SlpV1GenesisMetadata): void;

  hasV1Mint(): boolean;
  clearV1Mint(): void;
  getV1Mint(): SlpV1MintMetadata | undefined;
  setV1Mint(value?: SlpV1MintMetadata): void;

  hasV1Send(): boolean;
  clearV1Send(): void;
  getV1Send(): SlpV1SendMetadata | undefined;
  setV1Send(value?: SlpV1SendMetadata): void;

  hasV1Nft1ChildGenesis(): boolean;
  clearV1Nft1ChildGenesis(): void;
  getV1Nft1ChildGenesis(): SlpV1Nft1ChildGenesisMetadata | undefined;
  setV1Nft1ChildGenesis(value?: SlpV1Nft1ChildGenesisMetadata): void;

  hasV1Nft1ChildSend(): boolean;
  clearV1Nft1ChildSend(): void;
  getV1Nft1ChildSend(): SlpV1Nft1ChildSendMetadata | undefined;
  setV1Nft1ChildSend(value?: SlpV1Nft1ChildSendMetadata): void;

  getTxMetadataCase(): SlpTransactionInfo.TxMetadataCase;
  serializeBinary(): Uint8Array;
  toObject(includeInstance?: boolean): SlpTransactionInfo.AsObject;
  static toObject(includeInstance: boolean, msg: SlpTransactionInfo): SlpTransactionInfo.AsObject;
  static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
  static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
  static serializeBinaryToWriter(message: SlpTransactionInfo, writer: jspb.BinaryWriter): void;
  static deserializeBinary(bytes: Uint8Array): SlpTransactionInfo;
  static deserializeBinaryFromReader(message: SlpTransactionInfo, reader: jspb.BinaryReader): SlpTransactionInfo;
}

export namespace SlpTransactionInfo {
  export type AsObject = {
    slpAction: SlpActionMap[keyof SlpActionMap],
    validityJudgement: SlpTransactionInfo.ValidityJudgementMap[keyof SlpTransactionInfo.ValidityJudgementMap],
    parseError: string,
    tokenId: Uint8Array | string,
    burnFlagsList: Array<SlpTransactionInfo.BurnFlagsMap[keyof SlpTransactionInfo.BurnFlagsMap]>,
    v1Genesis?: SlpV1GenesisMetadata.AsObject,
    v1Mint?: SlpV1MintMetadata.AsObject,
    v1Send?: SlpV1SendMetadata.AsObject,
    v1Nft1ChildGenesis?: SlpV1Nft1ChildGenesisMetadata.AsObject,
    v1Nft1ChildSend?: SlpV1Nft1ChildSendMetadata.AsObject,
  }

  export interface ValidityJudgementMap {
    UNKNOWN_OR_INVALID: 0;
    VALID: 1;
  }

  export const ValidityJudgement: ValidityJudgementMap;

  export interface BurnFlagsMap {
    BURNED_INPUTS_OUTPUTS_TOO_HIGH: 0;
    BURNED_INPUTS_BAD_OPRETURN: 1;
    BURNED_INPUTS_OTHER_TOKEN: 2;
    BURNED_OUTPUTS_MISSING_BCH_VOUT: 3;
    BURNED_INPUTS_GREATER_THAN_OUTPUTS: 4;
  }

  export const BurnFlags: BurnFlagsMap;

  export enum TxMetadataCase {
    TX_METADATA_NOT_SET = 0,
    V1_GENESIS = 6,
    V1_MINT = 7,
    V1_SEND = 8,
    V1_NFT1_CHILD_GENESIS = 9,
    V1_NFT1_CHILD_SEND = 10,
  }
}

export class SlpV1GenesisMetadata extends jspb.Message {
  getName(): Uint8Array | string;
  getName_asU8(): Uint8Array;
  getName_asB64(): string;
  setName(value: Uint8Array | string): void;

  getTicker(): Uint8Array | string;
  getTicker_asU8(): Uint8Array;
  getTicker_asB64(): string;
  setTicker(value: Uint8Array | string): void;

  getDocumentUrl(): Uint8Array | string;
  getDocumentUrl_asU8(): Uint8Array;
  getDocumentUrl_asB64(): string;
  setDocumentUrl(value: Uint8Array | string): void;

  getDocumentHash(): Uint8Array | string;
  getDocumentHash_asU8(): Uint8Array;
  getDocumentHash_asB64(): string;
  setDocumentHash(value: Uint8Array | string): void;

  getDecimals(): number;
  setDecimals(value: number): void;

  getMintBatonVout(): number;
  setMintBatonVout(value: number): void;

  getMintAmount(): string;
  setMintAmount(value: string): void;

  serializeBinary(): Uint8Array;
  toObject(includeInstance?: boolean): SlpV1GenesisMetadata.AsObject;
  static toObject(includeInstance: boolean, msg: SlpV1GenesisMetadata): SlpV1GenesisMetadata.AsObject;
  static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
  static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
  static serializeBinaryToWriter(message: SlpV1GenesisMetadata, writer: jspb.BinaryWriter): void;
  static deserializeBinary(bytes: Uint8Array): SlpV1GenesisMetadata;
  static deserializeBinaryFromReader(message: SlpV1GenesisMetadata, reader: jspb.BinaryReader): SlpV1GenesisMetadata;
}

export namespace SlpV1GenesisMetadata {
  export type AsObject = {
    name: Uint8Array | string,
    ticker: Uint8Array | string,
    documentUrl: Uint8Array | string,
    documentHash: Uint8Array | string,
    decimals: number,
    mintBatonVout: number,
    mintAmount: string,
  }
}

export class SlpV1MintMetadata extends jspb.Message {
  getMintBatonVout(): number;
  setMintBatonVout(value: number): void;

  getMintAmount(): string;
  setMintAmount(value: string): void;

  serializeBinary(): Uint8Array;
  toObject(includeInstance?: boolean): SlpV1MintMetadata.AsObject;
  static toObject(includeInstance: boolean, msg: SlpV1MintMetadata): SlpV1MintMetadata.AsObject;
  static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
  static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
  static serializeBinaryToWriter(message: SlpV1MintMetadata, writer: jspb.BinaryWriter): void;
  static deserializeBinary(bytes: Uint8Array): SlpV1MintMetadata;
  static deserializeBinaryFromReader(message: SlpV1MintMetadata, reader: jspb.BinaryReader): SlpV1MintMetadata;
}

export namespace SlpV1MintMetadata {
  export type AsObject = {
    mintBatonVout: number,
    mintAmount: string,
  }
}

export class SlpV1SendMetadata extends jspb.Message {
  clearAmountsList(): void;
  getAmountsList(): Array<string>;
  setAmountsList(value: Array<string>): void;
  addAmounts(value: string, index?: number): string;

  serializeBinary(): Uint8Array;
  toObject(includeInstance?: boolean): SlpV1SendMetadata.AsObject;
  static toObject(includeInstance: boolean, msg: SlpV1SendMetadata): SlpV1SendMetadata.AsObject;
  static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
  static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
  static serializeBinaryToWriter(message: SlpV1SendMetadata, writer: jspb.BinaryWriter): void;
  static deserializeBinary(bytes: Uint8Array): SlpV1SendMetadata;
  static deserializeBinaryFromReader(message: SlpV1SendMetadata, reader: jspb.BinaryReader): SlpV1SendMetadata;
}

export namespace SlpV1SendMetadata {
  export type AsObject = {
    amountsList: Array<string>,
  }
}

export class SlpV1Nft1ChildGenesisMetadata extends jspb.Message {
  getName(): Uint8Array | string;
  getName_asU8(): Uint8Array;
  getName_asB64(): string;
  setName(value: Uint8Array | string): void;

  getTicker(): Uint8Array | string;
  getTicker_asU8(): Uint8Array;
  getTicker_asB64(): string;
  setTicker(value: Uint8Array | string): void;

  getDocumentUrl(): Uint8Array | string;
  getDocumentUrl_asU8(): Uint8Array;
  getDocumentUrl_asB64(): string;
  setDocumentUrl(value: Uint8Array | string): void;

  getDocumentHash(): Uint8Array | string;
  getDocumentHash_asU8(): Uint8Array;
  getDocumentHash_asB64(): string;
  setDocumentHash(value: Uint8Array | string): void;

  getDecimals(): number;
  setDecimals(value: number): void;

  getGroupTokenId(): Uint8Array | string;
  getGroupTokenId_asU8(): Uint8Array;
  getGroupTokenId_asB64(): string;
  setGroupTokenId(value: Uint8Array | string): void;

  serializeBinary(): Uint8Array;
  toObject(includeInstance?: boolean): SlpV1Nft1ChildGenesisMetadata.AsObject;
  static toObject(includeInstance: boolean, msg: SlpV1Nft1ChildGenesisMetadata): SlpV1Nft1ChildGenesisMetadata.AsObject;
  static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
  static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
  static serializeBinaryToWriter(message: SlpV1Nft1ChildGenesisMetadata, writer: jspb.BinaryWriter): void;
  static deserializeBinary(bytes: Uint8Array): SlpV1Nft1ChildGenesisMetadata;
  static deserializeBinaryFromReader(message: SlpV1Nft1ChildGenesisMetadata, reader: jspb.BinaryReader): SlpV1Nft1ChildGenesisMetadata;
}

export namespace SlpV1Nft1ChildGenesisMetadata {
  export type AsObject = {
    name: Uint8Array | string,
    ticker: Uint8Array | string,
    documentUrl: Uint8Array | string,
    documentHash: Uint8Array | string,
    decimals: number,
    groupTokenId: Uint8Array | string,
  }
}

export class SlpV1Nft1ChildSendMetadata extends jspb.Message {
  getGroupTokenId(): Uint8Array | string;
  getGroupTokenId_asU8(): Uint8Array;
  getGroupTokenId_asB64(): string;
  setGroupTokenId(value: Uint8Array | string): void;

  serializeBinary(): Uint8Array;
  toObject(includeInstance?: boolean): SlpV1Nft1ChildSendMetadata.AsObject;
  static toObject(includeInstance: boolean, msg: SlpV1Nft1ChildSendMetadata): SlpV1Nft1ChildSendMetadata.AsObject;
  static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
  static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
  static serializeBinaryToWriter(message: SlpV1Nft1ChildSendMetadata, writer: jspb.BinaryWriter): void;
  static deserializeBinary(bytes: Uint8Array): SlpV1Nft1ChildSendMetadata;
  static deserializeBinaryFromReader(message: SlpV1Nft1ChildSendMetadata, reader: jspb.BinaryReader): SlpV1Nft1ChildSendMetadata;
}

export namespace SlpV1Nft1ChildSendMetadata {
  export type AsObject = {
    groupTokenId: Uint8Array | string,
  }
}

export class SlpTokenMetadata extends jspb.Message {
  getTokenId(): Uint8Array | string;
  getTokenId_asU8(): Uint8Array;
  getTokenId_asB64(): string;
  setTokenId(value: Uint8Array | string): void;

  getTokenType(): SlpTokenTypeMap[keyof SlpTokenTypeMap];
  setTokenType(value: SlpTokenTypeMap[keyof SlpTokenTypeMap]): void;

  hasV1Fungible(): boolean;
  clearV1Fungible(): void;
  getV1Fungible(): SlpTokenMetadata.V1Fungible | undefined;
  setV1Fungible(value?: SlpTokenMetadata.V1Fungible): void;

  hasV1Nft1Group(): boolean;
  clearV1Nft1Group(): void;
  getV1Nft1Group(): SlpTokenMetadata.V1NFT1Group | undefined;
  setV1Nft1Group(value?: SlpTokenMetadata.V1NFT1Group): void;

  hasV1Nft1Child(): boolean;
  clearV1Nft1Child(): void;
  getV1Nft1Child(): SlpTokenMetadata.V1NFT1Child | undefined;
  setV1Nft1Child(value?: SlpTokenMetadata.V1NFT1Child): void;

  getTypeMetadataCase(): SlpTokenMetadata.TypeMetadataCase;
  serializeBinary(): Uint8Array;
  toObject(includeInstance?: boolean): SlpTokenMetadata.AsObject;
  static toObject(includeInstance: boolean, msg: SlpTokenMetadata): SlpTokenMetadata.AsObject;
  static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
  static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
  static serializeBinaryToWriter(message: SlpTokenMetadata, writer: jspb.BinaryWriter): void;
  static deserializeBinary(bytes: Uint8Array): SlpTokenMetadata;
  static deserializeBinaryFromReader(message: SlpTokenMetadata, reader: jspb.BinaryReader): SlpTokenMetadata;
}

export namespace SlpTokenMetadata {
  export type AsObject = {
    tokenId: Uint8Array | string,
    tokenType: SlpTokenTypeMap[keyof SlpTokenTypeMap],
    v1Fungible?: SlpTokenMetadata.V1Fungible.AsObject,
    v1Nft1Group?: SlpTokenMetadata.V1NFT1Group.AsObject,
    v1Nft1Child?: SlpTokenMetadata.V1NFT1Child.AsObject,
  }

  export class V1Fungible extends jspb.Message {
    getTokenTicker(): string;
    setTokenTicker(value: string): void;

    getTokenName(): string;
    setTokenName(value: string): void;

    getTokenDocumentUrl(): string;
    setTokenDocumentUrl(value: string): void;

    getTokenDocumentHash(): Uint8Array | string;
    getTokenDocumentHash_asU8(): Uint8Array;
    getTokenDocumentHash_asB64(): string;
    setTokenDocumentHash(value: Uint8Array | string): void;

    getDecimals(): number;
    setDecimals(value: number): void;

    getMintBatonHash(): Uint8Array | string;
    getMintBatonHash_asU8(): Uint8Array;
    getMintBatonHash_asB64(): string;
    setMintBatonHash(value: Uint8Array | string): void;

    getMintBatonVout(): number;
    setMintBatonVout(value: number): void;

    serializeBinary(): Uint8Array;
    toObject(includeInstance?: boolean): V1Fungible.AsObject;
    static toObject(includeInstance: boolean, msg: V1Fungible): V1Fungible.AsObject;
    static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
    static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
    static serializeBinaryToWriter(message: V1Fungible, writer: jspb.BinaryWriter): void;
    static deserializeBinary(bytes: Uint8Array): V1Fungible;
    static deserializeBinaryFromReader(message: V1Fungible, reader: jspb.BinaryReader): V1Fungible;
  }

  export namespace V1Fungible {
    export type AsObject = {
      tokenTicker: string,
      tokenName: string,
      tokenDocumentUrl: string,
      tokenDocumentHash: Uint8Array | string,
      decimals: number,
      mintBatonHash: Uint8Array | string,
      mintBatonVout: number,
    }
  }

  export class V1NFT1Group extends jspb.Message {
    getTokenTicker(): string;
    setTokenTicker(value: string): void;

    getTokenName(): string;
    setTokenName(value: string): void;

    getTokenDocumentUrl(): string;
    setTokenDocumentUrl(value: string): void;

    getTokenDocumentHash(): Uint8Array | string;
    getTokenDocumentHash_asU8(): Uint8Array;
    getTokenDocumentHash_asB64(): string;
    setTokenDocumentHash(value: Uint8Array | string): void;

    getDecimals(): number;
    setDecimals(value: number): void;

    getMintBatonHash(): Uint8Array | string;
    getMintBatonHash_asU8(): Uint8Array;
    getMintBatonHash_asB64(): string;
    setMintBatonHash(value: Uint8Array | string): void;

    getMintBatonVout(): number;
    setMintBatonVout(value: number): void;

    serializeBinary(): Uint8Array;
    toObject(includeInstance?: boolean): V1NFT1Group.AsObject;
    static toObject(includeInstance: boolean, msg: V1NFT1Group): V1NFT1Group.AsObject;
    static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
    static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
    static serializeBinaryToWriter(message: V1NFT1Group, writer: jspb.BinaryWriter): void;
    static deserializeBinary(bytes: Uint8Array): V1NFT1Group;
    static deserializeBinaryFromReader(message: V1NFT1Group, reader: jspb.BinaryReader): V1NFT1Group;
  }

  export namespace V1NFT1Group {
    export type AsObject = {
      tokenTicker: string,
      tokenName: string,
      tokenDocumentUrl: string,
      tokenDocumentHash: Uint8Array | string,
      decimals: number,
      mintBatonHash: Uint8Array | string,
      mintBatonVout: number,
    }
  }

  export class V1NFT1Child extends jspb.Message {
    getTokenTicker(): string;
    setTokenTicker(value: string): void;

    getTokenName(): string;
    setTokenName(value: string): void;

    getTokenDocumentUrl(): string;
    setTokenDocumentUrl(value: string): void;

    getTokenDocumentHash(): Uint8Array | string;
    getTokenDocumentHash_asU8(): Uint8Array;
    getTokenDocumentHash_asB64(): string;
    setTokenDocumentHash(value: Uint8Array | string): void;

    getGroupId(): Uint8Array | string;
    getGroupId_asU8(): Uint8Array;
    getGroupId_asB64(): string;
    setGroupId(value: Uint8Array | string): void;

    serializeBinary(): Uint8Array;
    toObject(includeInstance?: boolean): V1NFT1Child.AsObject;
    static toObject(includeInstance: boolean, msg: V1NFT1Child): V1NFT1Child.AsObject;
    static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
    static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
    static serializeBinaryToWriter(message: V1NFT1Child, writer: jspb.BinaryWriter): void;
    static deserializeBinary(bytes: Uint8Array): V1NFT1Child;
    static deserializeBinaryFromReader(message: V1NFT1Child, reader: jspb.BinaryReader): V1NFT1Child;
  }

  export namespace V1NFT1Child {
    export type AsObject = {
      tokenTicker: string,
      tokenName: string,
      tokenDocumentUrl: string,
      tokenDocumentHash: Uint8Array | string,
      groupId: Uint8Array | string,
    }
  }

  export enum TypeMetadataCase {
    TYPE_METADATA_NOT_SET = 0,
    V1_FUNGIBLE = 3,
    V1_NFT1_GROUP = 4,
    V1_NFT1_CHILD = 5,
  }
}

export class SlpRequiredBurn extends jspb.Message {
  hasOutpoint(): boolean;
  clearOutpoint(): void;
  getOutpoint(): Transaction.Input.Outpoint | undefined;
  setOutpoint(value?: Transaction.Input.Outpoint): void;

  getTokenId(): Uint8Array | string;
  getTokenId_asU8(): Uint8Array;
  getTokenId_asB64(): string;
  setTokenId(value: Uint8Array | string): void;

  getTokenType(): SlpTokenTypeMap[keyof SlpTokenTypeMap];
  setTokenType(value: SlpTokenTypeMap[keyof SlpTokenTypeMap]): void;

  hasAmount(): boolean;
  clearAmount(): void;
  getAmount(): string;
  setAmount(value: string): void;

  hasMintBatonVout(): boolean;
  clearMintBatonVout(): void;
  getMintBatonVout(): number;
  setMintBatonVout(value: number): void;

  getBurnIntentionCase(): SlpRequiredBurn.BurnIntentionCase;
  serializeBinary(): Uint8Array;
  toObject(includeInstance?: boolean): SlpRequiredBurn.AsObject;
  static toObject(includeInstance: boolean, msg: SlpRequiredBurn): SlpRequiredBurn.AsObject;
  static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
  static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
  static serializeBinaryToWriter(message: SlpRequiredBurn, writer: jspb.BinaryWriter): void;
  static deserializeBinary(bytes: Uint8Array): SlpRequiredBurn;
  static deserializeBinaryFromReader(message: SlpRequiredBurn, reader: jspb.BinaryReader): SlpRequiredBurn;
}

export namespace SlpRequiredBurn {
  export type AsObject = {
    outpoint?: Transaction.Input.Outpoint.AsObject,
    tokenId: Uint8Array | string,
    tokenType: SlpTokenTypeMap[keyof SlpTokenTypeMap],
    amount: string,
    mintBatonVout: number,
  }

  export enum BurnIntentionCase {
    BURN_INTENTION_NOT_SET = 0,
    AMOUNT = 4,
    MINT_BATON_VOUT = 5,
  }
}

export class GetBcmrIdentityRequest extends jspb.Message {
  getAuthbase(): Uint8Array | string;
  getAuthbase_asU8(): Uint8Array;
  getAuthbase_asB64(): string;
  setAuthbase(value: Uint8Array | string): void;

  getIncludeAuthchain(): boolean;
  setIncludeAuthchain(value: boolean): void;

  getAfter(): Uint8Array | string;
  getAfter_asU8(): Uint8Array;
  getAfter_asB64(): string;
  setAfter(value: Uint8Array | string): void;

  getLimit(): number;
  setLimit(value: number): void;

  serializeBinary(): Uint8Array;
  toObject(includeInstance?: boolean): GetBcmrIdentityRequest.AsObject;
  static toObject(includeInstance: boolean, msg: GetBcmrIdentityRequest): GetBcmrIdentityRequest.AsObject;
  static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
  static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
  static serializeBinaryToWriter(message: GetBcmrIdentityRequest, writer: jspb.BinaryWriter): void;
  static deserializeBinary(bytes: Uint8Array): GetBcmrIdentityRequest;
  static deserializeBinaryFromReader(message: GetBcmrIdentityRequest, reader: jspb.BinaryReader): GetBcmrIdentityRequest;
}

export namespace GetBcmrIdentityRequest {
  export type AsObject = {
    authbase: Uint8Array | string,
    includeAuthchain: boolean,
    after: Uint8Array | string,
    limit: number,
  }
}

export class GetBcmrIdentityResponse extends jspb.Message {
  getAuthbase(): Uint8Array | string;
  getAuthbase_asU8(): Uint8Array;
  getAuthbase_asB64(): string;
  setAuthbase(value: Uint8Array | string): void;

  getStatus(): GetBcmrIdentityResponse.StatusMap[keyof GetBcmrIdentityResponse.StatusMap];
  setStatus(value: GetBcmrIdentityResponse.StatusMap[keyof GetBcmrIdentityResponse.StatusMap]): void;

  hasHead(): boolean;
  clearHead(): void;
  getHead(): GetBcmrIdentityResponse.Link | undefined;
  setHead(value?: GetBcmrIdentityResponse.Link): void;

  hasPublication(): boolean;
  clearPublication(): void;
  getPublication(): GetBcmrIdentityResponse.Link | undefined;
  setPublication(value?: GetBcmrIdentityResponse.Link): void;

  getPublicationCurrent(): boolean;
  setPublicationCurrent(value: boolean): void;

  getGenesisSupply(): string;
  setGenesisSupply(value: string): void;

  getHasGenesisSupply(): boolean;
  setHasGenesisSupply(value: boolean): void;

  hasIdentityOutput(): boolean;
  clearIdentityOutput(): void;
  getIdentityOutput(): CashToken | undefined;
  setIdentityOutput(value?: CashToken): void;

  getFirstIndex(): number;
  setFirstIndex(value: number): void;

  clearAuthchainList(): void;
  getAuthchainList(): Array<GetBcmrIdentityResponse.Link>;
  setAuthchainList(value: Array<GetBcmrIdentityResponse.Link>): void;
  addAuthchain(value?: GetBcmrIdentityResponse.Link, index?: number): GetBcmrIdentityResponse.Link;

  getMore(): boolean;
  setMore(value: boolean): void;

  hasProof(): boolean;
  clearProof(): void;
  getProof(): GetBcmrIdentityResponse.Proof | undefined;
  setProof(value?: GetBcmrIdentityResponse.Proof): void;

  serializeBinary(): Uint8Array;
  toObject(includeInstance?: boolean): GetBcmrIdentityResponse.AsObject;
  static toObject(includeInstance: boolean, msg: GetBcmrIdentityResponse): GetBcmrIdentityResponse.AsObject;
  static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
  static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
  static serializeBinaryToWriter(message: GetBcmrIdentityResponse, writer: jspb.BinaryWriter): void;
  static deserializeBinary(bytes: Uint8Array): GetBcmrIdentityResponse;
  static deserializeBinaryFromReader(message: GetBcmrIdentityResponse, reader: jspb.BinaryReader): GetBcmrIdentityResponse;
}

export namespace GetBcmrIdentityResponse {
  export type AsObject = {
    authbase: Uint8Array | string,
    status: GetBcmrIdentityResponse.StatusMap[keyof GetBcmrIdentityResponse.StatusMap],
    head?: GetBcmrIdentityResponse.Link.AsObject,
    publication?: GetBcmrIdentityResponse.Link.AsObject,
    publicationCurrent: boolean,
    genesisSupply: string,
    hasGenesisSupply: boolean,
    identityOutput?: CashToken.AsObject,
    firstIndex: number,
    authchainList: Array<GetBcmrIdentityResponse.Link.AsObject>,
    more: boolean,
    proof?: GetBcmrIdentityResponse.Proof.AsObject,
  }

  export class Publication extends jspb.Message {
    getOutput(): number;
    setOutput(value: number): void;

    getMalformed(): boolean;
    setMalformed(value: boolean): void;

    getHash(): Uint8Array | string;
    getHash_asU8(): Uint8Array;
    getHash_asB64(): string;
    setHash(value: Uint8Array | string): void;

    clearUrisList(): void;
    getUrisList(): Array<string>;
    setUrisList(value: Array<string>): void;
    addUris(value: string, index?: number): string;

    serializeBinary(): Uint8Array;
    toObject(includeInstance?: boolean): Publication.AsObject;
    static toObject(includeInstance: boolean, msg: Publication): Publication.AsObject;
    static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
    static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
    static serializeBinaryToWriter(message: Publication, writer: jspb.BinaryWriter): void;
    static deserializeBinary(bytes: Uint8Array): Publication;
    static deserializeBinaryFromReader(message: Publication, reader: jspb.BinaryReader): Publication;
  }

  export namespace Publication {
    export type AsObject = {
      output: number,
      malformed: boolean,
      hash: Uint8Array | string,
      urisList: Array<string>,
    }
  }

  export class Link extends jspb.Message {
    getHash(): Uint8Array | string;
    getHash_asU8(): Uint8Array;
    getHash_asB64(): string;
    setHash(value: Uint8Array | string): void;

    getHeight(): number;
    setHeight(value: number): void;

    getBlockHash(): Uint8Array | string;
    getBlockHash_asU8(): Uint8Array;
    getBlockHash_asB64(): string;
    setBlockHash(value: Uint8Array | string): void;

    hasPublication(): boolean;
    clearPublication(): void;
    getPublication(): GetBcmrIdentityResponse.Publication | undefined;
    setPublication(value?: GetBcmrIdentityResponse.Publication): void;

    getTransaction(): Uint8Array | string;
    getTransaction_asU8(): Uint8Array;
    getTransaction_asB64(): string;
    setTransaction(value: Uint8Array | string): void;

    getTicks(): number;
    setTicks(value: number): void;

    serializeBinary(): Uint8Array;
    toObject(includeInstance?: boolean): Link.AsObject;
    static toObject(includeInstance: boolean, msg: Link): Link.AsObject;
    static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
    static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
    static serializeBinaryToWriter(message: Link, writer: jspb.BinaryWriter): void;
    static deserializeBinary(bytes: Uint8Array): Link;
    static deserializeBinaryFromReader(message: Link, reader: jspb.BinaryReader): Link;
  }

  export namespace Link {
    export type AsObject = {
      hash: Uint8Array | string,
      height: number,
      blockHash: Uint8Array | string,
      publication?: GetBcmrIdentityResponse.Publication.AsObject,
      transaction: Uint8Array | string,
      ticks: number,
    }
  }

  export class Proof extends jspb.Message {
    getIndex(): number;
    setIndex(value: number): void;

    hasBlock(): boolean;
    clearBlock(): void;
    getBlock(): BlockInfo | undefined;
    setBlock(value?: BlockInfo): void;

    clearHashesList(): void;
    getHashesList(): Array<Uint8Array | string>;
    getHashesList_asU8(): Array<Uint8Array>;
    getHashesList_asB64(): Array<string>;
    setHashesList(value: Array<Uint8Array | string>): void;
    addHashes(value: Uint8Array | string, index?: number): Uint8Array | string;

    getFlags(): Uint8Array | string;
    getFlags_asU8(): Uint8Array;
    getFlags_asB64(): string;
    setFlags(value: Uint8Array | string): void;

    getTransactions(): number;
    setTransactions(value: number): void;

    serializeBinary(): Uint8Array;
    toObject(includeInstance?: boolean): Proof.AsObject;
    static toObject(includeInstance: boolean, msg: Proof): Proof.AsObject;
    static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
    static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
    static serializeBinaryToWriter(message: Proof, writer: jspb.BinaryWriter): void;
    static deserializeBinary(bytes: Uint8Array): Proof;
    static deserializeBinaryFromReader(message: Proof, reader: jspb.BinaryReader): Proof;
  }

  export namespace Proof {
    export type AsObject = {
      index: number,
      block?: BlockInfo.AsObject,
      hashesList: Array<Uint8Array | string>,
      flags: Uint8Array | string,
      transactions: number,
    }
  }

  export interface StatusMap {
    ACTIVE: 0;
    BURNED: 1;
  }

  export const Status: StatusMap;
}

export class ScanTxOutSetRequest extends jspb.Message {
  getAction(): string;
  setAction(value: string): void;

  clearScanObjectsList(): void;
  getScanObjectsList(): Array<ScanTxOutSetScanObject>;
  setScanObjectsList(value: Array<ScanTxOutSetScanObject>): void;
  addScanObjects(value?: ScanTxOutSetScanObject, index?: number): ScanTxOutSetScanObject;

  serializeBinary(): Uint8Array;
  toObject(includeInstance?: boolean): ScanTxOutSetRequest.AsObject;
  static toObject(includeInstance: boolean, msg: ScanTxOutSetRequest): ScanTxOutSetRequest.AsObject;
  static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
  static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
  static serializeBinaryToWriter(message: ScanTxOutSetRequest, writer: jspb.BinaryWriter): void;
  static deserializeBinary(bytes: Uint8Array): ScanTxOutSetRequest;
  static deserializeBinaryFromReader(message: ScanTxOutSetRequest, reader: jspb.BinaryReader): ScanTxOutSetRequest;
}

export namespace ScanTxOutSetRequest {
  export type AsObject = {
    action: string,
    scanObjectsList: Array<ScanTxOutSetScanObject.AsObject>,
  }
}

export class ScanTxOutSetScanObject extends jspb.Message {
  getDesc(): string;
  setDesc(value: string): void;

  hasRange(): boolean;
  clearRange(): void;
  getRange(): number;
  setRange(value: number): void;

  getRangeEndCase(): ScanTxOutSetScanObject.RangeEndCase;
  serializeBinary(): Uint8Array;
  toObject(includeInstance?: boolean): ScanTxOutSetScanObject.AsObject;
  static toObject(includeInstance: boolean, msg: ScanTxOutSetScanObject): ScanTxOutSetScanObject.AsObject;
  static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
  static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
  static serializeBinaryToWriter(message: ScanTxOutSetScanObject, writer: jspb.BinaryWriter): void;
  static deserializeBinary(bytes: Uint8Array): ScanTxOutSetScanObject;
  static deserializeBinaryFromReader(message: ScanTxOutSetScanObject, reader: jspb.BinaryReader): ScanTxOutSetScanObject;
}

export namespace ScanTxOutSetScanObject {
  export type AsObject = {
    desc: string,
    range: number,
  }

  export enum RangeEndCase {
    RANGE_END_NOT_SET = 0,
    RANGE = 2,
  }
}

export class ScanTxOutSetResponse extends jspb.Message {
  hasStart(): boolean;
  clearStart(): void;
  getStart(): ScanTxOutSetResult | undefined;
  setStart(value?: ScanTxOutSetResult): void;

  hasStatus(): boolean;
  clearStatus(): void;
  getStatus(): ScanTxOutSetStatus | undefined;
  setStatus(value?: ScanTxOutSetStatus): void;

  hasAborted(): boolean;
  clearAborted(): void;
  getAborted(): ScanTxOutSetAbort | undefined;
  setAborted(value?: ScanTxOutSetAbort): void;

  getResultCase(): ScanTxOutSetResponse.ResultCase;
  serializeBinary(): Uint8Array;
  toObject(includeInstance?: boolean): ScanTxOutSetResponse.AsObject;
  static toObject(includeInstance: boolean, msg: ScanTxOutSetResponse): ScanTxOutSetResponse.AsObject;
  static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
  static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
  static serializeBinaryToWriter(message: ScanTxOutSetResponse, writer: jspb.BinaryWriter): void;
  static deserializeBinary(bytes: Uint8Array): ScanTxOutSetResponse;
  static deserializeBinaryFromReader(message: ScanTxOutSetResponse, reader: jspb.BinaryReader): ScanTxOutSetResponse;
}

export namespace ScanTxOutSetResponse {
  export type AsObject = {
    start?: ScanTxOutSetResult.AsObject,
    status?: ScanTxOutSetStatus.AsObject,
    aborted?: ScanTxOutSetAbort.AsObject,
  }

  export enum ResultCase {
    RESULT_NOT_SET = 0,
    START = 1,
    STATUS = 2,
    ABORTED = 3,
  }
}

export class ScanTxOutSetResult extends jspb.Message {
  getSuccess(): boolean;
  setSuccess(value: boolean): void;

  getSearchedItems(): number;
  setSearchedItems(value: number): void;

  clearUnspentsList(): void;
  getUnspentsList(): Array<ScanTxOutSetUnspent>;
  setUnspentsList(value: Array<ScanTxOutSetUnspent>): void;
  addUnspents(value?: ScanTxOutSetUnspent, index?: number): ScanTxOutSetUnspent;

  getTotalAmount(): number;
  setTotalAmount(value: number): void;

  clearTokenTotalAmountsList(): void;
  getTokenTotalAmountsList(): Array<ScanTxOutSetTokenTotal>;
  setTokenTotalAmountsList(value: Array<ScanTxOutSetTokenTotal>): void;
  addTokenTotalAmounts(value?: ScanTxOutSetTokenTotal, index?: number): ScanTxOutSetTokenTotal;

  getBestHeight(): number;
  setBestHeight(value: number): void;

  getBestTicks(): number;
  setBestTicks(value: number): void;

  getBestBlockHash(): Uint8Array | string;
  getBestBlockHash_asU8(): Uint8Array;
  getBestBlockHash_asB64(): string;
  setBestBlockHash(value: Uint8Array | string): void;

  serializeBinary(): Uint8Array;
  toObject(includeInstance?: boolean): ScanTxOutSetResult.AsObject;
  static toObject(includeInstance: boolean, msg: ScanTxOutSetResult): ScanTxOutSetResult.AsObject;
  static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
  static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
  static serializeBinaryToWriter(message: ScanTxOutSetResult, writer: jspb.BinaryWriter): void;
  static deserializeBinary(bytes: Uint8Array): ScanTxOutSetResult;
  static deserializeBinaryFromReader(message: ScanTxOutSetResult, reader: jspb.BinaryReader): ScanTxOutSetResult;
}

export namespace ScanTxOutSetResult {
  export type AsObject = {
    success: boolean,
    searchedItems: number,
    unspentsList: Array<ScanTxOutSetUnspent.AsObject>,
    totalAmount: number,
    tokenTotalAmountsList: Array<ScanTxOutSetTokenTotal.AsObject>,
    bestHeight: number,
    bestTicks: number,
    bestBlockHash: Uint8Array | string,
  }
}

export class ScanTxOutSetUnspent extends jspb.Message {
  getTxid(): Uint8Array | string;
  getTxid_asU8(): Uint8Array;
  getTxid_asB64(): string;
  setTxid(value: Uint8Array | string): void;

  getVout(): number;
  setVout(value: number): void;

  getPubkeyScript(): Uint8Array | string;
  getPubkeyScript_asU8(): Uint8Array;
  getPubkeyScript_asB64(): string;
  setPubkeyScript(value: Uint8Array | string): void;

  getValue(): number;
  setValue(value: number): void;

  getBlockHeight(): number;
  setBlockHeight(value: number): void;

  hasCashToken(): boolean;
  clearCashToken(): void;
  getCashToken(): CashToken | undefined;
  setCashToken(value?: CashToken): void;

  getIsCoinbase(): boolean;
  setIsCoinbase(value: boolean): void;

  getBlockTicks(): number;
  setBlockTicks(value: number): void;

  getBlockHash(): Uint8Array | string;
  getBlockHash_asU8(): Uint8Array;
  getBlockHash_asB64(): string;
  setBlockHash(value: Uint8Array | string): void;

  getConfirmations(): number;
  setConfirmations(value: number): void;

  getConfirmationsTicks(): number;
  setConfirmationsTicks(value: number): void;

  serializeBinary(): Uint8Array;
  toObject(includeInstance?: boolean): ScanTxOutSetUnspent.AsObject;
  static toObject(includeInstance: boolean, msg: ScanTxOutSetUnspent): ScanTxOutSetUnspent.AsObject;
  static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
  static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
  static serializeBinaryToWriter(message: ScanTxOutSetUnspent, writer: jspb.BinaryWriter): void;
  static deserializeBinary(bytes: Uint8Array): ScanTxOutSetUnspent;
  static deserializeBinaryFromReader(message: ScanTxOutSetUnspent, reader: jspb.BinaryReader): ScanTxOutSetUnspent;
}

export namespace ScanTxOutSetUnspent {
  export type AsObject = {
    txid: Uint8Array | string,
    vout: number,
    pubkeyScript: Uint8Array | string,
    value: number,
    blockHeight: number,
    cashToken?: CashToken.AsObject,
    isCoinbase: boolean,
    blockTicks: number,
    blockHash: Uint8Array | string,
    confirmations: number,
    confirmationsTicks: number,
  }
}

export class ScanTxOutSetTokenTotal extends jspb.Message {
  getCategoryId(): Uint8Array | string;
  getCategoryId_asU8(): Uint8Array;
  getCategoryId_asB64(): string;
  setCategoryId(value: Uint8Array | string): void;

  getAmount(): string;
  setAmount(value: string): void;

  serializeBinary(): Uint8Array;
  toObject(includeInstance?: boolean): ScanTxOutSetTokenTotal.AsObject;
  static toObject(includeInstance: boolean, msg: ScanTxOutSetTokenTotal): ScanTxOutSetTokenTotal.AsObject;
  static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
  static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
  static serializeBinaryToWriter(message: ScanTxOutSetTokenTotal, writer: jspb.BinaryWriter): void;
  static deserializeBinary(bytes: Uint8Array): ScanTxOutSetTokenTotal;
  static deserializeBinaryFromReader(message: ScanTxOutSetTokenTotal, reader: jspb.BinaryReader): ScanTxOutSetTokenTotal;
}

export namespace ScanTxOutSetTokenTotal {
  export type AsObject = {
    categoryId: Uint8Array | string,
    amount: string,
  }
}

export class ScanTxOutSetStatus extends jspb.Message {
  getRunning(): boolean;
  setRunning(value: boolean): void;

  getProgress(): number;
  setProgress(value: number): void;

  serializeBinary(): Uint8Array;
  toObject(includeInstance?: boolean): ScanTxOutSetStatus.AsObject;
  static toObject(includeInstance: boolean, msg: ScanTxOutSetStatus): ScanTxOutSetStatus.AsObject;
  static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
  static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
  static serializeBinaryToWriter(message: ScanTxOutSetStatus, writer: jspb.BinaryWriter): void;
  static deserializeBinary(bytes: Uint8Array): ScanTxOutSetStatus;
  static deserializeBinaryFromReader(message: ScanTxOutSetStatus, reader: jspb.BinaryReader): ScanTxOutSetStatus;
}

export namespace ScanTxOutSetStatus {
  export type AsObject = {
    running: boolean,
    progress: number,
  }
}

export class ScanTxOutSetAbort extends jspb.Message {
  getWasRunning(): boolean;
  setWasRunning(value: boolean): void;

  serializeBinary(): Uint8Array;
  toObject(includeInstance?: boolean): ScanTxOutSetAbort.AsObject;
  static toObject(includeInstance: boolean, msg: ScanTxOutSetAbort): ScanTxOutSetAbort.AsObject;
  static extensions: {[key: number]: jspb.ExtensionFieldInfo<jspb.Message>};
  static extensionsBinary: {[key: number]: jspb.ExtensionFieldBinaryInfo<jspb.Message>};
  static serializeBinaryToWriter(message: ScanTxOutSetAbort, writer: jspb.BinaryWriter): void;
  static deserializeBinary(bytes: Uint8Array): ScanTxOutSetAbort;
  static deserializeBinaryFromReader(message: ScanTxOutSetAbort, reader: jspb.BinaryReader): ScanTxOutSetAbort;
}

export namespace ScanTxOutSetAbort {
  export type AsObject = {
    wasRunning: boolean,
  }
}

export interface SlpTokenTypeMap {
  VERSION_NOT_SET: 0;
  V1_FUNGIBLE: 1;
  V1_NFT1_CHILD: 65;
  V1_NFT1_GROUP: 129;
}

export const SlpTokenType: SlpTokenTypeMap;

export interface SlpActionMap {
  NON_SLP: 0;
  NON_SLP_BURN: 1;
  SLP_PARSE_ERROR: 2;
  SLP_UNSUPPORTED_VERSION: 3;
  SLP_V1_GENESIS: 4;
  SLP_V1_MINT: 5;
  SLP_V1_SEND: 6;
  SLP_V1_NFT1_GROUP_GENESIS: 7;
  SLP_V1_NFT1_GROUP_MINT: 8;
  SLP_V1_NFT1_GROUP_SEND: 9;
  SLP_V1_NFT1_UNIQUE_CHILD_GENESIS: 10;
  SLP_V1_NFT1_UNIQUE_CHILD_SEND: 11;
}

export const SlpAction: SlpActionMap;

