package rpcsafe

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"

	"github.com/ethereum/go-ethereum/rpc"
)

type Client struct {
	*rpc.Client
}

func Dial(ctx context.Context, endpoint string, options ...rpc.ClientOption) (*Client, error) {
	httpClient := &http.Client{
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	// Keep an explicitly supplied HTTP client and the caller's other options.
	options = append([]rpc.ClientOption{rpc.WithHTTPClient(httpClient)}, options...)
	client, err := rpc.DialOptions(ctx, endpoint, options...)
	if err != nil {
		return nil, Sanitize(err)
	}
	return &Client{client}, nil
}

func (c *Client) CallContext(ctx context.Context, result any, method string, args ...any) error {
	return Sanitize(c.Client.CallContext(ctx, result, method, args...))
}

type responseError struct {
	code int
}

func (e responseError) Error() string  { return fmt.Sprintf("MegaFuel RPC error (code %d)", e.code) }
func (e responseError) ErrorCode() int { return e.code }

// Sanitize preserves safe error classifications without retaining the original
// error, which can contain an authenticated URL, response data, or request data.
func Sanitize(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, context.Canceled):
		return context.Canceled
	case errors.Is(err, context.DeadlineExceeded):
		return context.DeadlineExceeded
	case errors.Is(err, rpc.ErrClientQuit):
		return rpc.ErrClientQuit
	case errors.Is(err, rpc.ErrNoResult):
		return rpc.ErrNoResult
	}

	var httpErr rpc.HTTPError
	if errors.As(err, &httpErr) {
		return rpc.HTTPError{
			StatusCode: httpErr.StatusCode,
			Status:     fmt.Sprintf("%d %s", httpErr.StatusCode, http.StatusText(httpErr.StatusCode)),
		}
	}
	var rpcErr rpc.Error
	if errors.As(err, &rpcErr) {
		return responseError{code: rpcErr.ErrorCode()}
	}
	var networkErr net.Error
	if errors.As(err, &networkErr) && networkErr.Timeout() {
		return context.DeadlineExceeded
	}
	return errors.New("MegaFuel RPC request failed")
}
