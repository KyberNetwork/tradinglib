package mev_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/KyberNetwork/tradinglib/pkg/mev"
	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/require"
)

// TestSendEndOfBlockBundle_BuilderNetSendsTargetedBundle: the same request reaches
// BuilderNet as eth_sendBundle v2 AnyPosition with the pools as targetAddresses, and
// every other builder as eth_sendEndOfBlockBundle.
func TestSendEndOfBlockBundle_BuilderNetSendsTargetedBundle(t *testing.T) {
	t.Parallel()
	pool := common.HexToAddress("0x88e6A0c2dDD26FEEb64F039a2c41296FcB3f5640")
	req := mev.SendEndOfBlockBundleRequest{TargetPools: []common.Address{pool}, BlockNumber: 0x10}

	for _, tc := range []struct {
		senderType mev.BundleSenderType
		method     string
		want       map[string]any
		absent     string
	}{
		{mev.BundleSenderTypeBuilderNet, mev.ETHSendBundleMethod, map[string]any{
			"txs": []any{}, "blockNumber": "0x10", "version": "v2",
			"desiredState": "AnyPosition", "targetAddresses": []any{pool.Hex()},
		}, "targetPools"},
		{mev.BundleSenderTypeTitan, mev.ETHSendEndOfBlockBundleMethod, map[string]any{
			"txs": []any{}, "blockNumber": "0x10", "targetPools": []any{pool.Hex()},
		}, "desiredState"},
	} {
		var method string
		var params map[string]any
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, err := io.ReadAll(r.Body)
			require.NoError(t, err)
			var parsed struct {
				Method string           `json:"method"`
				Params []map[string]any `json:"params"`
			}
			require.NoError(t, json.Unmarshal(body, &parsed))
			method, params = parsed.Method, parsed.Params[0]
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"bundleHash":"0xdead"}}`))
		}))

		c, err := mev.NewClient(srv.Client(), srv.URL, nil, tc.senderType, false)
		require.NoError(t, err)
		_, err = c.SendEndOfBlockBundle(context.Background(), req)
		srv.Close()
		require.NoError(t, err)

		require.Equal(t, tc.method, method, tc.senderType)
		for k, v := range tc.want {
			require.Equal(t, v, params[k], "%s %s", tc.senderType, k)
		}
		require.NotContains(t, params, tc.absent, tc.senderType)
	}
}
