package mev_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/KyberNetwork/tradinglib/pkg/backrunproxy"
	"github.com/KyberNetwork/tradinglib/pkg/mev"
	tltypes "github.com/KyberNetwork/tradinglib/pkg/types"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/stretchr/testify/require"
)

func newNovaTestSender(t *testing.T, h http.HandlerFunc) *mev.NovaProxySender {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	s, err := mev.NewNovaProxySender(srv.Client(), srv.URL+"/", "dexdex-arb")
	require.NoError(t, err)
	return s
}

func TestNovaProxySenderAccepted(t *testing.T) {
	var got []backrunproxy.SubmitRequest
	s := newNovaTestSender(t, func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, http.MethodPost, r.Method)
		require.Equal(t, backrunproxy.SubmitPath, r.URL.Path)
		body, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		var req backrunproxy.SubmitRequest
		require.NoError(t, json.Unmarshal(body, &req))
		got = append(got, req)
		_, _ = w.Write([]byte(`{"status":"accepted","bundleHash":"0xbeef","upstreamMs":3}`))
	})

	tx := servoTestTx(t)
	victims := []common.Hash{common.HexToHash("0x02"), common.HexToHash("0x01")}
	for range 2 {
		resp, err := s.SendBackrunBundle(context.Background(), nil, 100, 102, victims, nil, nil, tx)
		require.NoError(t, err)
		require.Equal(t, "0xbeef", resp.Result.BundleHash)
	}

	raw, err := tx.MarshalBinary()
	require.NoError(t, err)
	require.Len(t, got, 2)
	req := got[0]
	require.Equal(t, "dexdex-arb", req.Caller)
	require.Equal(t, tltypes.Nova, req.Source)
	require.Equal(t, []string{victims[0].Hex(), victims[1].Hex()}, req.VictimTxHashes)
	require.Equal(t, []string{hexutil.Encode(raw)}, req.RawTxs)
	require.Equal(t, uint64(100), req.TargetBlock)
	require.NotEmpty(t, req.RequestID)
	require.Equal(t, req.RequestID, got[1].RequestID)

	_, err = s.SendBackrunBundle(context.Background(), nil, 101, 102, victims, nil, nil, tx)
	require.NoError(t, err)
	require.NotEqual(t, req.RequestID, got[2].RequestID)
}

func TestNovaProxySenderErrorCodes(t *testing.T) {
	cases := []struct {
		code backrunproxy.ErrorCode
		sent bool
		want error
	}{
		{backrunproxy.CodeInvalidRequest, false, mev.ErrNovaProxyNotSent},
		{backrunproxy.CodeVictimUnknown, false, mev.ErrNovaProxyNotSent},
		{backrunproxy.CodeSessionRotated, false, mev.ErrNovaProxyNotSent},
		{backrunproxy.CodeDuplicateBid, false, mev.ErrNovaProxyOutcomeUnknown},
		{backrunproxy.CodeDuplicateBid, true, mev.ErrNovaProxyOutcomeUnknown},
		{backrunproxy.CodeSourceUnsupported, false, mev.ErrNovaProxyNotSent},
		{backrunproxy.CodeSourceUnavailable, false, mev.ErrNovaProxyNotSent},
		{backrunproxy.CodeUpstreamRejected, true, mev.ErrNovaProxyRejected},
		{backrunproxy.CodeUpstreamTimeout, true, mev.ErrNovaProxyOutcomeUnknown},
	}
	for _, tc := range cases {
		t.Run(fmt.Sprintf("%s/sent=%t", tc.code, tc.sent), func(t *testing.T) {
			body, err := json.Marshal(backrunproxy.ErrorResponse{Code: tc.code, Message: "m", Sent: &tc.sent})
			require.NoError(t, err)
			s := newNovaTestSender(t, func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.code.HTTPStatus())
				_, _ = w.Write(body)
			})
			_, err = s.SendBackrunBundle(context.Background(), nil, 100, 0,
				[]common.Hash{common.HexToHash("0x01")}, nil, nil, servoTestTx(t))
			require.ErrorIs(t, err, tc.want)

			var proxyErr *mev.NovaProxyError
			require.ErrorAs(t, err, &proxyErr)
			require.Equal(t, tc.code, proxyErr.Response.Code)
			require.Equal(t, tc.code.HTTPStatus(), proxyErr.StatusCode)
		})
	}
}

func TestNovaProxySenderMissingSentIsOutcomeUnknown(t *testing.T) {
	for _, body := range []string{
		`{"code":"victim_unknown","message":"m"}`,
		`{"code":"victim_unknown","message":"m","sent":null}`,
	} {
		s := newNovaTestSender(t, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(body))
		})
		_, err := s.SendBackrunBundle(context.Background(), nil, 100, 0,
			[]common.Hash{common.HexToHash("0x01")}, nil, nil, servoTestTx(t))
		require.ErrorIs(t, err, mev.ErrNovaProxyOutcomeUnknown, body)
		require.NotErrorIs(t, err, mev.ErrNovaProxyNotSent, body)
	}
}

func TestNovaProxySenderRequestIDCoversVictims(t *testing.T) {
	var got []backrunproxy.SubmitRequest
	s := newNovaTestSender(t, func(w http.ResponseWriter, r *http.Request) {
		var req backrunproxy.SubmitRequest
		require.NoError(t, json.NewDecoder(r.Body).Decode(&req))
		got = append(got, req)
		_, _ = w.Write([]byte(`{"status":"accepted","bundleHash":"0xbeef"}`))
	})

	tx := servoTestTx(t)
	h1, h2 := common.HexToHash("0x01"), common.HexToHash("0x02")
	for _, victims := range [][]common.Hash{{h1}, {h2}, {h1, h2}, {h2, h1}, {h1, h1, h1}} {
		_, err := s.SendBackrunBundle(context.Background(), nil, 100, 0, victims, nil, nil, tx)
		require.NoError(t, err)
	}

	require.Len(t, got, 5)
	ids := make(map[string]struct{}, len(got))
	for _, req := range got {
		ids[req.RequestID] = struct{}{}
	}
	require.Len(t, ids, len(got))
	require.Equal(t, []string{h1.Hex(), h1.Hex(), h1.Hex()}, got[4].VictimTxHashes)
}

func TestNovaProxySenderUnstructuredErrorIsOutcomeUnknown(t *testing.T) {
	s := newNovaTestSender(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte("bad gateway"))
	})
	_, err := s.SendBackrunBundle(context.Background(), nil, 100, 0,
		[]common.Hash{common.HexToHash("0x01")}, nil, nil, servoTestTx(t))
	require.ErrorIs(t, err, mev.ErrNovaProxyOutcomeUnknown)
}

func TestNovaProxySenderTimeout(t *testing.T) {
	release := make(chan struct{})
	s := newNovaTestSender(t, func(_ http.ResponseWriter, _ *http.Request) {
		<-release
	})
	defer close(release)

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, err := s.SendBackrunBundle(ctx, nil, 100, 0,
		[]common.Hash{common.HexToHash("0x01")}, nil, nil, servoTestTx(t))
	require.ErrorIs(t, err, mev.ErrNovaProxyOutcomeUnknown)
	require.ErrorIs(t, err, context.DeadlineExceeded)
}

func TestNovaProxySenderInvalidInputIsNotSent(t *testing.T) {
	s := newNovaTestSender(t, func(_ http.ResponseWriter, _ *http.Request) {
		t.Fatal("proxy must not be called")
	})
	tx := servoTestTx(t)
	victims := []common.Hash{common.HexToHash("0x01")}

	_, err := s.SendBackrunBundle(context.Background(), nil, 100, 0, nil, nil, nil, tx)
	require.ErrorIs(t, err, mev.ErrNovaProxyNotSent)
	require.ErrorIs(t, err, mev.ErrMissingPendingTxs)

	_, err = s.SendBackrunBundle(context.Background(), nil, 100, 0, victims, nil, nil)
	require.ErrorIs(t, err, mev.ErrNovaProxyNotSent)

	_, err = s.SendBackrunBundle(context.Background(), nil, 0, 0, victims, nil, nil, tx)
	require.ErrorIs(t, err, mev.ErrNovaProxyNotSent)
	require.ErrorIs(t, err, mev.ErrMissingBlockNumber)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = s.SendBackrunBundle(ctx, nil, 100, 0, victims, nil, nil, tx)
	require.ErrorIs(t, err, mev.ErrNovaProxyNotSent)
	require.True(t, errors.Is(err, context.Canceled))
}

func TestNewNovaProxySenderValidation(t *testing.T) {
	_, err := mev.NewNovaProxySender(http.DefaultClient, "", "c")
	require.ErrorIs(t, err, mev.ErrMissingEndpoint)
	_, err = mev.NewNovaProxySender(http.DefaultClient, "http://x", "")
	require.ErrorIs(t, err, mev.ErrMissingCaller)

	s, err := mev.NewNovaProxySender(http.DefaultClient, "http://x", "c")
	require.NoError(t, err)
	require.Equal(t, mev.BundleSenderTypeNova, s.GetSenderType())
}
