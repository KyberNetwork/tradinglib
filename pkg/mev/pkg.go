package mev

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"strings"
	"time"

	"github.com/ethereum/go-ethereum"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/ethclient/gethclient"
	"github.com/flashbots/mev-share-node/mevshare"
)

// alternative way
// 1. go install github.com/dmarkham/enumer@latest
// 2. enumer -type=BundleSenderType -linecomment

//go:generate go run -mod=vendor github.com/dmarkham/enumer -type=BundleSenderType -linecomment
type BundleSenderType int

const (
	BundleSenderTypeFlashbot BundleSenderType = iota + 1
	BundleSenderTypeBeaver
	BundleSenderTypeRsync
	BundleSenderTypeTitan
	BundleSenderTypeBloxroute
	BundleSenderTypeAll
	BundleSenderTypeMevShare
	BundleSenderTypeBackrunPublic
	BundleSenderTypeMevBlocker
	BundleSenderTypeBlink
	BundleSenderTypeMerkle
	BundleSenderTypeJetbldr
	BundleSenderTypePenguin
	BundleSenderTypeLoki
	BundleSenderTypeQuasar
	BundleSenderTypeBuilderNet
	BundleSenderTypeBTCS
	BundleSenderTypeEureka
	BundleSenderTypeL2
	BundleSenderTypeBloxrouteBackrunme
	BundleSenderTypePublicMempool
	BundleSenderTypeBobTheBuilder
	BundleSenderTypeInternalMempool
	BundleSenderTypeQuickNode
	BundleSenderType48Club
	BundleSenderTypeBlockRazor
	BundleSenderTypeNodeReal
	BundleSenderTypeBombora
	BundleSenderTypeUltrasound
	BundleSenderTypeServo
	BundleSenderTypeEthGas
	BundleSenderTypeNova
	BundleSenderTypeZeus
)

const (
	JSONRPC2                        = "2.0"
	GetBundleStatsID                = 1
	SendBundleID                    = 1
	BloxrouteSubmitBundleMethod     = "blxr_submit_bundle"
	BloxrouteSimulationBundleMethod = "blxr_simulate_bundle"
	// FlashbotGetBundleStatsMethod
	// nolint: gosec
	FlashbotGetBundleStatsMethod  = "flashbots_getBundleStatsV2"
	ETHSendBundleMethod           = "eth_sendBundle"
	EthCallBundleMethod           = "eth_callBundle"
	ETHCancelBundleMethod         = "eth_cancelBundle"
	ETHEstimateGasBundleMethod    = "eth_estimateGasBundle"
	ETHSendPrivateRawTransaction  = "eth_sendPrivateRawTransaction"
	MevSendBundleMethod           = "mev_sendBundle"
	FlashbotGetUserStats          = "flashbots_getUserStats"
	FlashbotGetUserStatsV2        = "flashbots_getUserStatsV2"
	TitanGetUserStats             = "titan_getUserStats"
	ETHSendRawTransaction         = "eth_sendRawTransaction"
	ETHSendMevBundle              = "eth_sendMevBundle"
	ETHSendEndOfBlockBundleMethod = "eth_sendEndOfBlockBundle"
	MaxBlockFromTarget            = 3
)

// BuilderNet eth_sendBundle v2 placement. https://buildernet.org/docs/api
const (
	BuilderNetBundleVersionV2           = "v2"
	BuilderNetDesiredStateBottomOfBlock = "BottomOfBlock"
	BuilderNetDesiredStateAnyPosition   = "AnyPosition"
)

type ISendRawTransaction interface {
	SendRawTransaction(
		ctx context.Context,
		tx *types.Transaction,
	) (SendRawTransactionResponse, error)
}

type SendRawTransactionResponse struct {
	Jsonrpc string        `json:"jsonrpc"`
	ID      int           `json:"id"`
	Result  string        `json:"result"`
	Error   ErrorResponse `json:"error"`
}

type IBackrunSender interface {
	SendBackrunBundle(
		ctx context.Context,
		uuid *string,
		blockNumber uint64,
		maxBlockNumber uint64,
		pendingTxHashes []common.Hash,
		targetBuilders []string,
		// coinbaseProfit is the wei amount paid to the BackRunMe contract, reported to
		// bloxroute via submit_arb_only_bundle. nil for non-bloxroute senders (ignored).
		coinbaseProfit *big.Int,
		tx ...*types.Transaction,
	) (SendBundleResponse, error)
	// MevSimulateBundle only use for backrun simulate with pending tx hash
	MevSimulateBundle(
		ctx context.Context,
		blockNumber uint64,
		pendingTxHash common.Hash,
		tx *types.Transaction,
	) (*mevshare.SimMevBundleResponse, error)
	GetSenderType() BundleSenderType
}

type IBundleSender interface {
	SendBundle(
		ctx context.Context,
		uuid *string,
		blockNumber uint64,
		tx ...*types.Transaction,
	) (SendBundleResponse, error)
	SendBundleV2(
		ctx context.Context,
		req SendBundleV2Request,
		txs ...*types.Transaction,
	) (SendBundleResponse, error)
	SendBundleHex(
		ctx context.Context,
		uuid *string,
		blockNumber uint64,
		hexEncodedTxs ...string,
	) (SendBundleResponse, error)
	CancelBundle(
		ctx context.Context, bundleUUID string,
	) error
	SendPrivateRawTransaction(
		ctx context.Context,
		tx *types.Transaction,
	) (SendPrivateRawTransactionResponse, error)
	SimulateBundle(ctx context.Context, blockNumber uint64, txs ...*types.Transaction) (SendBundleResponse, error)
	GetSenderType() BundleSenderType
	GetBundleStats(
		ctx context.Context, blockNumber uint64, bundleHash common.Hash,
	) (GetBundleStatsResponse, error)
	GetUserStats(
		ctx context.Context,
		useV2 bool,
		blockNumber uint64,
	) (map[string]any, error)
}

type IGasBundleEstimator interface {
	// EstimateBundleGas is used to estimate the gas for a bundle of transactions
	// Note that this method is expected only works with custom ethereum node which
	// supports estimate bundles gas via CallMsgs,
	// and using eth_estimateGasBundle method.
	EstimateBundleGas(
		ctx context.Context,
		messages []ethereum.CallMsg,
		overrides *map[common.Address]gethclient.OverrideAccount,
	) ([]uint64, error)
}

var (
	_ IBundleSender = &Client{}
	_ IBundleSender = &BloxrouteClient{}
)

var defaultHeaders = [][2]string{ // nolint: gochecknoglobals
	{"Content-Type", "application/json"},
	{"Accept", "application/json"},
}

// func txToRlp(tx *types.Transaction) string {
// 	var buff bytes.Buffer
// 	_ = tx.EncodeRLP(&buff)

// 	rlp := hex.EncodeToString(buff.Bytes())

// 	switch rlp[:2] {
// 	case "b9":
// 		rlp = rlp[6:]
// 	case "b8":
// 	}
// 	if rlp[:2] == "b9" {
// 		rlp = rlp[4:]
// 	}

// 	return rlp
// }

func doRequest[T any](c *http.Client, req *http.Request, headers ...[2]string) (T, error) {
	var t T

	for _, h := range defaultHeaders {
		req.Header.Add(h[0], h[1])
	}
	for _, h := range headers {
		req.Header.Add(h[0], h[1])
	}
	httpResp, err := c.Do(req)
	if err != nil {
		return t, fmt.Errorf("do request error: %w", err)
	}
	defer httpResp.Body.Close()

	respBody, err := io.ReadAll(httpResp.Body)
	if err != nil {
		return t, fmt.Errorf("read response error: %w", err)
	}

	if httpResp.StatusCode != http.StatusOK {
		return t, fmt.Errorf("not OK status, status: [%d], data: [%s]",
			httpResp.StatusCode, string(respBody))
	}

	if err := json.Unmarshal(respBody, &t); err != nil {
		return t, fmt.Errorf("unmarshal response error: %w, data: [%s]", err, string(respBody))
	}

	return t, nil
}

type GetBundleStatsResult struct {
	IsHighPriority bool      `json:"isHighPriority,omitempty"`
	IsSimulated    bool      `json:"isSimulated,omitempty"`
	SimulatedAt    time.Time `json:"simulatedAt"`
	ReceivedAt     time.Time `json:"receivedAt"`

	ConsideredByBuildersAt []*struct {
		Pubkey    string    `json:"pubkey,omitempty"`
		Timestamp time.Time `json:"timestamp"`
	} `json:"consideredByBuildersAt,omitempty"`
	SealedByBuildersAt []*struct {
		Pubkey    string    `json:"pubkey,omitempty"`
		Timestamp time.Time `json:"timestamp"`
	} `json:"sealedByBuildersAt,omitempty"`
}

type GetBundleStatsResponse struct {
	Jsonrpc string               `json:"jsonrpc,omitempty"`
	ID      int                  `json:"id,omitempty"`
	Result  GetBundleStatsResult `json:"result"`
	Error   GetBundleStatsError  `json:"error"`
}

type SendBundleResponse struct {
	Jsonrpc string           `json:"jsonrpc,omitempty"`
	ID      int              `json:"id,omitempty"`
	Result  SendBundleResult `json:"result"`
	Error   ErrorResponse    `json:"error"`
}

type SendPrivateRawTransactionResponse struct {
	Jsonrpc string        `json:"jsonrpc"`
	ID      int           `json:"id"`
	Result  string        `json:"result"`
	Error   ErrorResponse `json:"error"`
}

type MerkleSendBundleResponse struct {
	Jsonrpc string        `json:"jsonrpc,omitempty"`
	ID      int           `json:"id,omitempty"`
	Result  string        `json:"result,omitempty"`
	Error   ErrorResponse `json:"error"`
}

type ErrorResponse struct {
	Code     int    `json:"code,omitempty"`
	Messange string `json:"message,omitempty"`
}

type GetBundleStatsError struct {
	Code     int    `json:"code,omitempty"`
	Messange string `json:"message,omitempty"`
}

type SendBundleResult struct {
	BundleGasPrice    string              `json:"bundleGasPrice,omitempty"`
	BundleHash        string              `json:"bundleHash,omitempty"`
	CoinbaseDiff      string              `json:"coinbaseDiff,omitempty"`
	EthSentToCoinbase string              `json:"ethSentToCoinbase,omitempty"`
	GasFees           string              `json:"gasFees,omitempty"`
	Results           []SendBundleResults `json:"results,omitempty"`
	StateBlockNumber  int                 `json:"stateBlockNumber,omitempty"`
	TotalGasUsed      int                 `json:"totalGasUsed,omitempty"`
	Message           string              `json:"message,omitempty"`
}

func (r *SendBundleResult) UnmarshalJSON(b []byte) error {
	if str := string(b); r != nil {
		switch {
		case (str == "\"nil\"" || str == "\"null\""):
			*r = SendBundleResult{}
			return nil

		// handle Blink sendBundle
		case strings.HasPrefix(str, "\"0x"):
			*r = SendBundleResult{
				BundleHash: str,
			}
			return nil
		}
	}

	// Otherwise, unmarshal the data as usual
	// disable this UnmarshalJSON function
	type Alias SendBundleResult
	alias := &struct {
		*Alias
	}{
		Alias: (*Alias)(r),
	}

	return json.Unmarshal(b, &alias)
}

type SendBundleResults struct {
	GasUsed int    `json:"gasUsed,omitempty"`
	TxHash  string `json:"txHash,omitempty"`
	Value   string `json:"value,omitempty"`
}

type FlashbotCancelBundleResponse struct {
	Jsonrpc string        `json:"jsonrpc,omitempty"`
	ID      int           `json:"id,omitempty"`
	Result  []string      `json:"result,omitempty"`
	Error   ErrorResponse `json:"error"`
}

func (resp FlashbotCancelBundleResponse) ToSendBundleResponse() SendBundleResponse {
	r := SendBundleResponse{
		Jsonrpc: resp.Jsonrpc,
		ID:      resp.ID,
		Error:   resp.Error,
	}
	if len(resp.Result) != 0 {
		r.Result.BundleHash = resp.Result[0]
	}

	return r
}

type TitanCancelBundleResponse struct {
	Jsonrpc string        `json:"jsonrpc,omitempty"`
	ID      int           `json:"id,omitempty"`
	Result  int           `json:"result,omitempty"`
	Error   ErrorResponse `json:"error"`
}

func ToCallArg(msg ethereum.CallMsg) any {
	arg := map[string]any{
		"from": msg.From,
		"to":   msg.To,
	}
	if len(msg.Data) > 0 {
		arg["input"] = hexutil.Bytes(msg.Data)
	}
	if msg.Value != nil {
		arg["value"] = (*hexutil.Big)(msg.Value)
	}
	if msg.Gas != 0 {
		arg["gas"] = hexutil.Uint64(msg.Gas)
	}
	if msg.GasPrice != nil {
		arg["gasPrice"] = (*hexutil.Big)(msg.GasPrice)
	}
	return arg
}

func CleanBundleHash(hash string) string {
	// First remove escaped quotes if they exist
	hash = strings.ReplaceAll(hash, "\\\"", "")

	// Then remove any remaining regular quotes
	hash = strings.Trim(hash, "\"")

	return hash
}

type SendBundleV2Request struct {
	BlockNumber    *uint64 `json:"blockNumber,omitempty"`
	MaxBlockNumber *uint64 `json:"maxBlockNumber,omitempty"`

	// (Optional) Number, the minimum timestamp for which this bundle is valid, in seconds since the unix epoch
	MinTimestamp *uint64 `json:"minTimestamp,omitempty"`
	// (Optional) Number, the maximum timestamp for which this bundle is valid, in seconds since the unix epoch
	MaxTimestamp *uint64 `json:"maxTimestamp,omitempty"`
	// (Optional) Array[String], A list of tx hashes that are allowed to revert
	RevertingTxs *[]string `json:"revertingTxHashes,omitempty"`
	// (Optional) Array[String], A list of tx hashes that may be omitted from the bundle,
	// but must never be included in a reverted state. Bombora, EthGas and Ultrasound only.
	DroppingTxs *[]string `json:"droppingTxHashes,omitempty"`
	// (Optional) Number, monotonically increasing sequence number for bundles sharing
	// one replacement UUID. Bombora and EthGas only.
	ReplacementSeqNumber *uint64 `json:"replacementSeqNumber,omitempty"`
	// (Optional) Number, percentage of the bundle MEV profit to refund, 0 to 99. Bombora, EthGas and Ultrasound only.
	RefundPercent *uint64 `json:"refundPercent,omitempty"`
	// (Optional) String, the address that receives the refund. Bombora, EthGas and Ultrasound only.
	RefundRecipient string `json:"refundRecipient,omitempty"`
	// (Optional) Array[String], one tx hash that anchors the refund calculation. Bombora, EthGas and Ultrasound only.
	RefundTxHashes *[]string `json:"refundTxHashes,omitempty"`
	// (Optional) String, UUID that can be used to cancel/replace this bundle
	ReplacementUUID *string `json:"ReplacementUuid,omitempty"`
	// (Optional) String, UUID that can be used to cancel/replace this bundle (For beaverbuild)
	UUID *string `json:"uuid,omitempty"`
	// (Optional) Bool, forbid the builder from merging this bundle with others. 48Club only;
	// unset means false, which is the higher-inclusion setting.
	NoMerge *bool `json:"noMerge,omitempty"`
	// (Optional) Bool, order strictly by priority fee instead of letting a late bundle be
	// appended to the block tail. 48Club only.
	PositionFirst *bool `json:"positionFirst,omitempty"`
}
