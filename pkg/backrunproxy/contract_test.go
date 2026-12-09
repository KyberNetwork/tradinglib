package backrunproxy_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/KyberNetwork/tradinglib/pkg/backrunproxy"
	"github.com/KyberNetwork/tradinglib/pkg/types"
	"github.com/stretchr/testify/require"
)

func TestSubmitRequestJSONRoundTrip(t *testing.T) {
	req := backrunproxy.SubmitRequest{
		RequestID:      "abc",
		Caller:         "dexdex-arb",
		Source:         types.Nova,
		VictimTxHashes: []string{"0x01", "0x02"},
		RawTxs:         []string{"0x02f8"},
		TargetBlock:    123,
	}
	data, err := json.Marshal(req)
	require.NoError(t, err)
	require.JSONEq(t, `{"requestId":"abc","caller":"dexdex-arb","source":11,`+
		`"victimTxHashes":["0x01","0x02"],"rawTxs":["0x02f8"],"targetBlock":123}`, string(data))

	var got backrunproxy.SubmitRequest
	require.NoError(t, json.Unmarshal(data, &got))
	require.Equal(t, req, got)
}

func TestSubmitResponseJSONRoundTrip(t *testing.T) {
	resp := backrunproxy.SubmitResponse{Status: backrunproxy.StatusAccepted, BundleHash: "0xabc", UpstreamMs: 7}
	data, err := json.Marshal(resp)
	require.NoError(t, err)
	require.JSONEq(t, `{"status":"accepted","bundleHash":"0xabc","upstreamMs":7}`, string(data))

	var got backrunproxy.SubmitResponse
	require.NoError(t, json.Unmarshal(data, &got))
	require.Equal(t, resp, got)
}

func TestErrorResponseJSONRoundTrip(t *testing.T) {
	sent := true
	resp := backrunproxy.ErrorResponse{Code: backrunproxy.CodeUpstreamTimeout, Message: "slow", Sent: &sent}
	data, err := json.Marshal(resp)
	require.NoError(t, err)
	require.JSONEq(t, `{"code":"upstream_timeout","message":"slow","sent":true}`, string(data))

	var got backrunproxy.ErrorResponse
	require.NoError(t, json.Unmarshal(data, &got))
	require.Equal(t, resp, got)

	for _, body := range []string{`{"code":"upstream_timeout"}`, `{"code":"upstream_timeout","sent":null}`} {
		var missing backrunproxy.ErrorResponse
		require.NoError(t, json.Unmarshal([]byte(body), &missing))
		require.Nil(t, missing.Sent, body)
	}
}

func TestErrorCodeHTTPStatus(t *testing.T) {
	cases := map[backrunproxy.ErrorCode]int{
		backrunproxy.CodeInvalidRequest:    http.StatusBadRequest,
		backrunproxy.CodeVictimUnknown:     http.StatusNotFound,
		backrunproxy.CodeSessionRotated:    http.StatusConflict,
		backrunproxy.CodeDuplicateBid:      http.StatusConflict,
		backrunproxy.CodeSourceUnsupported: http.StatusUnprocessableEntity,
		backrunproxy.CodeSourceUnavailable: http.StatusServiceUnavailable,
		backrunproxy.CodeUpstreamRejected:  http.StatusBadGateway,
		backrunproxy.CodeUpstreamTimeout:   http.StatusGatewayTimeout,
		"something_else":                   http.StatusInternalServerError,
	}
	for code, want := range cases {
		require.Equal(t, want, code.HTTPStatus(), code)
	}
}
