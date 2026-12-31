package rpcsafe_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"

	"github.com/ethereum/go-ethereum/rpc"
	"github.com/stretchr/testify/require"

	"github.com/node-real/megafuel-go-sdk/internal/rpcsafe"
	"github.com/node-real/megafuel-go-sdk/pkg/paymasterclient"
	"github.com/node-real/megafuel-go-sdk/pkg/sponsorclient"
)

func TestSDKClientsRejectRedirects(t *testing.T) {
	tests := map[string]func(context.Context, string) error{
		"Sponsor": func(ctx context.Context, endpoint string) error {
			client, err := sponsorclient.New(ctx, endpoint)
			if err != nil {
				return err
			}
			_, err = client.GetWhitelist(ctx, sponsorclient.GetWhitelistArgs{})
			return err
		},
		"Paymaster": func(ctx context.Context, endpoint string) error {
			client, err := paymasterclient.New(ctx, endpoint)
			if err != nil {
				return err
			}
			_, err = client.ChainID(ctx)
			return err
		},
		"PrivatePaymaster": func(ctx context.Context, endpoint string) error {
			client, err := paymasterclient.NewPrivatePaymaster(ctx, endpoint, "test-policy")
			if err != nil {
				return err
			}
			_, err = client.SendRawTransaction(ctx, []byte{0}, nil)
			return err
		},
	}
	for name, call := range tests {
		t.Run(name, func(t *testing.T) {
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				requests.Add(1)
				if req.URL.Path == "/fixture-endpoint" {
					w.Header().Set("Location", "/unexpected-destination")
					w.WriteHeader(http.StatusTemporaryRedirect)
					fmt.Fprint(w, "fixture-response-details")
					return
				}
				w.WriteHeader(http.StatusBadRequest)
			}))
			defer server.Close()

			err := call(context.Background(), server.URL+"/fixture-endpoint")
			var httpErr rpc.HTTPError
			require.ErrorAs(t, err, &httpErr)
			require.Equal(t, http.StatusTemporaryRedirect, httpErr.StatusCode)
			require.Empty(t, httpErr.Body)
			require.EqualValues(t, 1, requests.Load())
		})
	}
}

func TestSDKPreservesSafeRPCCode(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"jsonrpc":"2.0","id":1,"error":{"code":-32042,"message":"fixture-message","data":"fixture-data"}}`)
	}))
	defer server.Close()
	ctx := context.Background()
	client, err := sponsorclient.New(ctx, server.URL)
	require.NoError(t, err)

	_, err = client.GetWhitelist(ctx, sponsorclient.GetWhitelistArgs{})
	var rpcErr rpc.Error
	require.ErrorAs(t, err, &rpcErr)
	require.Equal(t, -32042, rpcErr.ErrorCode())
	require.EqualError(t, err, "MegaFuel RPC error (code -32042)")
	require.Nil(t, errors.Unwrap(err))
}

func TestTransportErrorSanitization(t *testing.T) {
	urlErr := &url.Error{Op: "Post", URL: "https://rpc.invalid/fixture", Err: errors.New("fixture")}
	err := rpcsafe.Sanitize(urlErr)
	require.EqualError(t, err, "MegaFuel RPC request failed")
	require.Nil(t, errors.Unwrap(err))

	urlErr.Err = context.Canceled
	require.ErrorIs(t, rpcsafe.Sanitize(urlErr), context.Canceled)
	urlErr.Err = context.DeadlineExceeded
	require.ErrorIs(t, rpcsafe.Sanitize(urlErr), context.DeadlineExceeded)
}

type fixtureTransport func(*http.Request) (*http.Response, error)

func (f fixtureTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestCustomHTTPClientRemainsSupported(t *testing.T) {
	var requests atomic.Int32
	transport := fixtureTransport(func(req *http.Request) (*http.Response, error) {
		requests.Add(1)
		return nil, errors.New("fixture transport failure")
	})
	ctx := context.Background()
	client, err := paymasterclient.New(ctx, "https://rpc.invalid/fixture", rpc.WithHTTPClient(&http.Client{Transport: transport}))
	require.NoError(t, err)
	_, err = client.ChainID(ctx)
	require.EqualError(t, err, "MegaFuel RPC request failed")
	require.Positive(t, requests.Load())
}
