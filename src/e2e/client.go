//go:build e2e

package e2e

import (
	"bytes"
	"context"
	crand "crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"

	lbhttp "ledger-beetle/httpsrv"
)

type apiResponse[T any] struct {
	Code int `json:"code"`
	Data T   `json:"data"`
}

type apiError struct {
	Status int    `json:"-"`
	Key    string `json:"key"`
	Msg    string `json:"message"`
}

func (e apiError) Error() string {
	return fmt.Sprintf("status %d, %s: %s", e.Status, e.Key, e.Msg)
}

type client struct {
	baseURL string
	http    *http.Client
}

func newClient(baseURL string) *client {
	return &client{baseURL: baseURL, http: &http.Client{}}
}

// do sends a JSON request and returns the raw status code and body,
// leaving success/failure interpretation to the caller.
func (c *client) do(ctx context.Context, t *testing.T, method, path string, body any) (int, []byte) {
	t.Helper()

	var reqBody io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("error marshaling request body: %v", err)
		}
		reqBody = bytes.NewReader(b)
	}

	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, reqBody)
	if err != nil {
		t.Fatalf("error creating request: %v", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	res, err := c.http.Do(req)
	if err != nil {
		t.Fatalf("error performing request: %v", err)
	}
	defer res.Body.Close()

	respBody, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatalf("error reading response body: %v", err)
	}

	return res.StatusCode, respBody
}

// decode sends a request, requires a successful response, and decodes its
// "data" field into out.
func (c *client) decode(ctx context.Context, t *testing.T, method, path string, body, out any) {
	t.Helper()

	status, respBody := c.do(ctx, t, method, path, body)
	if status >= 400 {
		var apiErr apiError
		_ = json.Unmarshal(respBody, &apiErr)
		apiErr.Status = status
		t.Fatalf("got error response: %v (body: %s)", apiErr, respBody)
	}

	var env apiResponse[json.RawMessage]
	if err := json.Unmarshal(respBody, &env); err != nil {
		t.Fatalf("error unmarshaling response envelope: %v (body: %s)", err, respBody)
	}
	if err := json.Unmarshal(env.Data, out); err != nil {
		t.Fatalf("error unmarshaling response data: %v (body: %s)", err, respBody)
	}
}

func (c *client) createAccounts(ctx context.Context, t *testing.T, reqs []lbhttp.CreateAccountReq) lbhttp.CreateAccountResponse {
	t.Helper()
	var out lbhttp.CreateAccountResponse
	c.decode(ctx, t, http.MethodPost, "/account", reqs, &out)
	return out
}

func (c *client) listAccounts(ctx context.Context, t *testing.T, ids ...string) []lbhttp.Account {
	t.Helper()
	var out []lbhttp.Account
	c.decode(ctx, t, http.MethodGet, "/account?id="+strings.Join(ids, ","), nil, &out)
	return out
}

func (c *client) getAccountBalances(ctx context.Context, t *testing.T, id string, query string) []lbhttp.AccountBalance {
	t.Helper()
	path := "/account/" + id + "/balance"
	if query != "" {
		path += "?" + query
	}
	var out []lbhttp.AccountBalance
	c.decode(ctx, t, http.MethodGet, path, nil, &out)
	return out
}

func (c *client) createTransfers(ctx context.Context, t *testing.T, reqs []lbhttp.CreateTransferRequest) lbhttp.CreateTransferResponse {
	t.Helper()
	var out lbhttp.CreateTransferResponse
	c.decode(ctx, t, http.MethodPost, "/transfer", reqs, &out)
	return out
}

func (c *client) listTransfers(ctx context.Context, t *testing.T, ids ...string) []lbhttp.Transfer {
	t.Helper()
	var out []lbhttp.Transfer
	c.decode(ctx, t, http.MethodGet, "/transfer?id="+strings.Join(ids, ","), nil, &out)
	return out
}

func (c *client) listAccountTransfers(ctx context.Context, t *testing.T, accountID string, query url.Values) []lbhttp.Transfer {
	t.Helper()
	path := "/account/" + accountID + "/transfer"
	if len(query) > 0 {
		path += "?" + query.Encode()
	}
	var out []lbhttp.Transfer
	c.decode(ctx, t, http.MethodGet, path, nil, &out)
	return out
}

func (c *client) listAccountTransfersErr(ctx context.Context, t *testing.T, accountID string, query url.Values) (int, apiError) {
	t.Helper()
	path := "/account/" + accountID + "/transfer"
	if len(query) > 0 {
		path += "?" + query.Encode()
	}
	status, body := c.do(ctx, t, http.MethodGet, path, nil)

	var apiErr apiError
	if err := json.Unmarshal(body, &apiErr); err != nil {
		t.Fatalf("error unmarshaling error body: %v (body: %s)", err, body)
	}
	apiErr.Status = status
	return status, apiErr
}

func (c *client) queryTransfers(ctx context.Context, t *testing.T, query url.Values) []lbhttp.Transfer {
	t.Helper()
	path := "/transfer/query"
	if len(query) > 0 {
		path += "?" + query.Encode()
	}
	var out []lbhttp.Transfer
	c.decode(ctx, t, http.MethodGet, path, nil, &out)
	return out
}

func (c *client) queryTransfersErr(ctx context.Context, t *testing.T, query url.Values) (int, apiError) {
	t.Helper()
	path := "/transfer/query"
	if len(query) > 0 {
		path += "?" + query.Encode()
	}
	status, body := c.do(ctx, t, http.MethodGet, path, nil)

	var apiErr apiError
	if err := json.Unmarshal(body, &apiErr); err != nil {
		t.Fatalf("error unmarshaling error body: %v (body: %s)", err, body)
	}
	apiErr.Status = status
	return status, apiErr
}

func (c *client) queryAccounts(ctx context.Context, t *testing.T, query url.Values) []lbhttp.Account {
	t.Helper()
	path := "/account/query"
	if len(query) > 0 {
		path += "?" + query.Encode()
	}
	var out []lbhttp.Account
	c.decode(ctx, t, http.MethodGet, path, nil, &out)
	return out
}

func (c *client) queryAccountsErr(ctx context.Context, t *testing.T, query url.Values) (int, apiError) {
	t.Helper()
	path := "/account/query"
	if len(query) > 0 {
		path += "?" + query.Encode()
	}
	status, body := c.do(ctx, t, http.MethodGet, path, nil)

	var apiErr apiError
	if err := json.Unmarshal(body, &apiErr); err != nil {
		t.Fatalf("error unmarshaling error body: %v (body: %s)", err, body)
	}
	apiErr.Status = status
	return status, apiErr
}

func ptr[T any](v T) *T {
	return &v
}

func parseTimestamp(t *testing.T, raw string) uint64 {
	t.Helper()

	v, err := strconv.ParseUint(raw, 10, 64)
	if err != nil {
		t.Fatalf("error parsing timestamp %q: %v", raw, err)
	}
	return v
}

// randomID returns a decimal string that (with overwhelming probability)
// doesn't match any TigerBeetle-assigned id, for exercising "not found"
// paths without depending on IDs the tests didn't create themselves.
func randomID() string {
	max := new(big.Int).Lsh(big.NewInt(1), 128)
	n, err := crand.Int(crand.Reader, max)
	if err != nil {
		panic(err)
	}
	return n.String()
}
