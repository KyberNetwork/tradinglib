package mev

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"strconv"
	"strings"

	"github.com/KyberNetwork/tradinglib/pkg/backrunproxy"
	tltypes "github.com/KyberNetwork/tradinglib/pkg/types"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/flashbots/mev-share-node/mevshare"
)

const novaProxyMaxResponseBytes = 1 << 20

// nolint: gochecknoglobals
var (
	// ErrNovaProxyNotSent means nothing reached Nova; the bid can be treated as never placed.
	ErrNovaProxyNotSent = fmt.Errorf("nova proxy: backrun not sent")
	// ErrNovaProxyRejected means Nova received the bid and refused it.
	ErrNovaProxyRejected = fmt.Errorf("nova proxy: backrun rejected upstream")
	// ErrNovaProxyOutcomeUnknown means the bid may or may not have reached Nova.
	ErrNovaProxyOutcomeUnknown = fmt.Errorf("nova proxy: backrun outcome unknown")
	ErrMissingCaller           = fmt.Errorf("missing caller")
)

// NovaProxyError is a structured error reply of the backrun proxy. It unwraps to
// ErrNovaProxyNotSent only for an explicit "sent": false; duplicate_bid is never NotSent
// because the earlier bid with that RequestID may have reached Nova.
type NovaProxyError struct {
	StatusCode int
	Response   backrunproxy.ErrorResponse
}

func (e *NovaProxyError) Error() string {
	sent := "unknown"
	if e.Response.Sent != nil {
		sent = strconv.FormatBool(*e.Response.Sent)
	}
	return fmt.Sprintf("nova proxy error, status: [%d], code: [%s], sent: [%s], message: [%s]",
		e.StatusCode, e.Response.Code, sent, e.Response.Message)
}

func (e *NovaProxyError) Unwrap() error {
	switch {
	case e.Response.Code == backrunproxy.CodeDuplicateBid, e.Response.Sent == nil:
		return ErrNovaProxyOutcomeUnknown
	case !*e.Response.Sent:
		return ErrNovaProxyNotSent
	case e.Response.Code == backrunproxy.CodeUpstreamRejected:
		return ErrNovaProxyRejected
	default:
		return ErrNovaProxyOutcomeUnknown
	}
}

// NovaProxySender submits Nova backruns through mempool-explorer's backrun proxy, which
// forwards them over the WebSocket that delivered the victim.
type NovaProxySender struct {
	c         *http.Client
	submitURL string
	caller    string
}

func NewNovaProxySender(c *http.Client, proxyBaseURL, caller string) (*NovaProxySender, error) {
	if proxyBaseURL == "" {
		return nil, ErrMissingEndpoint
	}
	if caller == "" {
		return nil, ErrMissingCaller
	}
	return &NovaProxySender{
		c:         c,
		submitURL: strings.TrimRight(proxyBaseURL, "/") + backrunproxy.SubmitPath,
		caller:    caller,
	}, nil
}

// SendBackrunBundle submits one bid targeting blockNumber, without retries.
// uuid, maxBlockNumber, targetBuilders and coinbaseProfit are ignored.
func (s *NovaProxySender) SendBackrunBundle(
	ctx context.Context,
	_ *string,
	blockNumber uint64,
	_ uint64,
	pendingTxHashes []common.Hash,
	_ []string,
	_ *big.Int,
	txs ...*types.Transaction,
) (SendBundleResponse, error) {
	reqBody, err := s.buildSubmitRequest(blockNumber, pendingTxHashes, txs)
	if err != nil {
		return SendBundleResponse{}, fmt.Errorf("%w: %w", ErrNovaProxyNotSent, err)
	}
	if err := ctx.Err(); err != nil {
		return SendBundleResponse{}, fmt.Errorf("%w: %w", ErrNovaProxyNotSent, err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, s.submitURL, bytes.NewReader(reqBody))
	if err != nil {
		return SendBundleResponse{}, fmt.Errorf("%w: new http request: %w", ErrNovaProxyNotSent, err)
	}
	for _, h := range defaultHeaders {
		httpReq.Header.Set(h[0], h[1])
	}

	httpResp, err := s.c.Do(httpReq)
	if err != nil {
		return SendBundleResponse{}, fmt.Errorf("%w: do request: %w", ErrNovaProxyOutcomeUnknown, err)
	}
	defer httpResp.Body.Close()

	respBody, err := io.ReadAll(io.LimitReader(httpResp.Body, novaProxyMaxResponseBytes))
	if err != nil {
		return SendBundleResponse{}, fmt.Errorf("%w: read response: %w", ErrNovaProxyOutcomeUnknown, err)
	}

	return decodeNovaProxyResponse(httpResp.StatusCode, respBody)
}

func (s *NovaProxySender) buildSubmitRequest(
	blockNumber uint64, pendingTxHashes []common.Hash, txs []*types.Transaction,
) ([]byte, error) {
	if len(pendingTxHashes) == 0 {
		return nil, ErrMissingPendingTxs
	}
	if len(txs) == 0 {
		return nil, ErrInvalidLenTx
	}
	if blockNumber == 0 {
		return nil, ErrMissingBlockNumber
	}

	idHash := sha256.New()
	_ = binary.Write(idHash, binary.BigEndian, blockNumber)
	_ = binary.Write(idHash, binary.BigEndian, uint64(len(pendingTxHashes)))
	victims := make([]string, 0, len(pendingTxHashes))
	for _, h := range pendingTxHashes {
		idHash.Write(h.Bytes())
		victims = append(victims, h.Hex())
	}
	rawTxs := make([]string, 0, len(txs))
	for _, tx := range txs {
		raw, err := tx.MarshalBinary()
		if err != nil {
			return nil, fmt.Errorf("marshal tx: %w", err)
		}
		idHash.Write(raw)
		rawTxs = append(rawTxs, hexutil.Encode(raw))
	}

	body, err := json.Marshal(backrunproxy.SubmitRequest{
		RequestID:      hex.EncodeToString(idHash.Sum(nil)),
		Caller:         s.caller,
		Source:         tltypes.Nova,
		VictimTxHashes: victims,
		RawTxs:         rawTxs,
		TargetBlock:    blockNumber,
	})
	if err != nil {
		return nil, fmt.Errorf("marshal json: %w", err)
	}
	return body, nil
}

func decodeNovaProxyResponse(statusCode int, body []byte) (SendBundleResponse, error) {
	if statusCode != http.StatusOK {
		var errResp backrunproxy.ErrorResponse
		if err := json.Unmarshal(body, &errResp); err != nil || errResp.Code == "" {
			return SendBundleResponse{}, fmt.Errorf("%w: status: [%d], data: [%s]",
				ErrNovaProxyOutcomeUnknown, statusCode, string(body))
		}
		return SendBundleResponse{}, &NovaProxyError{StatusCode: statusCode, Response: errResp}
	}

	var resp backrunproxy.SubmitResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		return SendBundleResponse{}, fmt.Errorf("%w: unmarshal response: %w, data: [%s]",
			ErrNovaProxyOutcomeUnknown, err, string(body))
	}
	if resp.Status != backrunproxy.StatusAccepted {
		return SendBundleResponse{}, fmt.Errorf("%w: unexpected status: [%s]",
			ErrNovaProxyOutcomeUnknown, resp.Status)
	}

	return SendBundleResponse{Result: SendBundleResult{BundleHash: resp.BundleHash}}, nil
}

func (s *NovaProxySender) MevSimulateBundle(
	_ context.Context, _ uint64, _ common.Hash, _ *types.Transaction,
) (*mevshare.SimMevBundleResponse, error) {
	return nil, ErrMethodNotSupport
}

func (s *NovaProxySender) GetSenderType() BundleSenderType {
	return BundleSenderTypeNova
}
