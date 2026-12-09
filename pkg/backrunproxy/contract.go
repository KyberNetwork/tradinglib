// Package backrunproxy is the wire contract of the internal backrun submit proxy that
// mempool-explorer serves for sources whose backruns must ride the victim's own
// connection (Nova). It holds no go-ethereum types on purpose.
package backrunproxy

import (
	"net/http"

	"github.com/KyberNetwork/tradinglib/pkg/types"
)

const SubmitPath = "/api/v1/backrun/submit"

const StatusAccepted = "accepted"

type SubmitRequest struct {
	RequestID string              `json:"requestId"`
	Caller    string              `json:"caller"`
	Source    types.MempoolSource `json:"source"`
	// VictimTxHashes lists every victim member hash in arrival order. Every member of a
	// Nova bundle carries the same generated bundle hash, so repeats are valid.
	VictimTxHashes []string `json:"victimTxHashes"`
	RawTxs         []string `json:"rawTxs"`
	TargetBlock    uint64   `json:"targetBlock"`
}

type SubmitResponse struct {
	Status     string `json:"status"`
	BundleHash string `json:"bundleHash"`
	UpstreamMs int64  `json:"upstreamMs"`
}

type ErrorCode string

const (
	CodeInvalidRequest    ErrorCode = "invalid_request"
	CodeVictimUnknown     ErrorCode = "victim_unknown"
	CodeSessionRotated    ErrorCode = "session_rotated"
	CodeDuplicateBid      ErrorCode = "duplicate_bid"
	CodeSourceUnsupported ErrorCode = "source_unsupported"
	CodeSourceUnavailable ErrorCode = "source_unavailable"
	CodeUpstreamRejected  ErrorCode = "upstream_rejected"
	CodeUpstreamTimeout   ErrorCode = "upstream_timeout"
)

// ErrorResponse is the body of every non-200 reply. Sent reports whether anything
// left the proxy towards the upstream; nil means the proxy did not say.
type ErrorResponse struct {
	Code    ErrorCode `json:"code"`
	Message string    `json:"message"`
	Sent    *bool     `json:"sent"`
}

// HTTPStatus returns the status the proxy replies with for c; unknown codes map to 500.
func (c ErrorCode) HTTPStatus() int {
	switch c {
	case CodeInvalidRequest:
		return http.StatusBadRequest
	case CodeVictimUnknown:
		return http.StatusNotFound
	case CodeSessionRotated, CodeDuplicateBid:
		return http.StatusConflict
	case CodeSourceUnsupported:
		return http.StatusUnprocessableEntity
	case CodeSourceUnavailable:
		return http.StatusServiceUnavailable
	case CodeUpstreamRejected:
		return http.StatusBadGateway
	case CodeUpstreamTimeout:
		return http.StatusGatewayTimeout
	default:
		return http.StatusInternalServerError
	}
}
