package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// httpLabels names each operation the way the HTTP API spells it, so the
// report reads as the routes the run actually hit.
var httpLabels = [numOps]string{
	opAccountCreate:         "POST /account",
	opAccountList:           "GET /account",
	opAccountQuery:          "GET /account/query",
	opAccountBalance:        "GET /account/{id}/balance",
	opAccountCreateChunked:  "POST /account (chunked)",
	opTransferCreate:        "POST /transfer",
	opTransferList:          "GET /transfer",
	opTransferQuery:         "GET /transfer/query",
	opTransferByAccount:     "GET /account/{id}/transfer",
	opTransferCreateChunked: "POST /transfer (chunked)",
}

// httpTransport drives the JSON API. One http.Client serves every worker: it
// pools connections internally, sized off -concurrency, so there is nothing
// per-worker to hand out.
type httpTransport struct {
	cfg     config
	baseURL string
	client  *http.Client
}

func newHTTPTransport(cfg config) *httpTransport {
	return &httpTransport{
		cfg:     cfg,
		baseURL: strings.TrimRight(cfg.target, "/"),
		client: &http.Client{
			Timeout: cfg.timeout,
			Transport: &http.Transport{
				MaxIdleConns:        cfg.concurrency * 2,
				MaxIdleConnsPerHost: cfg.concurrency * 2,
				IdleConnTimeout:     90 * time.Second,
			},
		},
	}
}

func (t *httpTransport) label(o op) string { return httpLabels[o] }

func (t *httpTransport) classifyErr(err error) string { return classifyErrMsg(err) }

func (t *httpTransport) forWorker(int) caller { return t }

func (t *httpTransport) close() error {
	t.client.CloseIdleConnections()
	return nil
}

func (t *httpTransport) do(ctx context.Context, method, url string, body []byte) result {
	status, _, lat, err := doRequest(ctx, t.client, method, url, body)
	return result{latency: lat, status: status, success: err == nil && status == http.StatusOK, err: err}
}

func (t *httpTransport) createAccounts(ctx context.Context, specs []accountSpec) ([]string, result) {
	reqs := make([]map[string]any, len(specs))
	for i := range reqs {
		reqs[i] = map[string]any{"ledger": t.cfg.ledger, "code": specs[i].code}
	}
	body, _ := json.Marshal(reqs)

	status, respBody, lat, err := doRequest(ctx, t.client, http.MethodPost, t.baseURL+"/account", body)
	res := result{latency: lat, status: status, err: err}
	if err != nil {
		return nil, res
	}
	res.success = status == http.StatusCreated
	if !res.success {
		return nil, res
	}
	ids, bizFailed := parseCreateEnvelope(respBody)
	res.bizFailed = bizFailed
	return ids, res
}

func (t *httpTransport) listAccounts(ctx context.Context, ids []string) result {
	return t.do(ctx, http.MethodGet, t.baseURL+"/account?id="+strings.Join(ids, ","), nil)
}

func (t *httpTransport) queryAccounts(ctx context.Context) result {
	url := fmt.Sprintf("%s/account/query?ledger=%d&limit=%d", t.baseURL, t.cfg.ledger, queryLimit)
	return t.do(ctx, http.MethodGet, url, nil)
}

func (t *httpTransport) accountBalances(ctx context.Context, id string) result {
	url := fmt.Sprintf("%s/account/%s/balance?limit=%d", t.baseURL, id, queryLimit)
	return t.do(ctx, http.MethodGet, url, nil)
}

func (t *httpTransport) createTransfers(ctx context.Context, specs []transferSpec) ([]string, result) {
	reqs := make([]map[string]any, len(specs))
	for i := range reqs {
		reqs[i] = map[string]any{
			"debit_account_id":  specs[i].debit,
			"credit_account_id": specs[i].credit,
			"amount":            specs[i].amount,
			"ledger":            t.cfg.ledger,
			"code":              1,
		}
	}
	body, _ := json.Marshal(reqs)

	status, respBody, lat, err := doRequest(ctx, t.client, http.MethodPost, t.baseURL+"/transfer", body)
	res := result{latency: lat, status: status, err: err}
	if err != nil {
		return nil, res
	}
	res.success = status == http.StatusCreated
	if !res.success {
		return nil, res
	}
	ids, bizFailed := parseCreateEnvelope(respBody)
	res.bizFailed = bizFailed
	return ids, res
}

func (t *httpTransport) listTransfers(ctx context.Context, ids []string) result {
	return t.do(ctx, http.MethodGet, t.baseURL+"/transfer?id="+strings.Join(ids, ","), nil)
}

func (t *httpTransport) queryTransfers(ctx context.Context) result {
	url := fmt.Sprintf("%s/transfer/query?ledger=%d&limit=%d", t.baseURL, t.cfg.ledger, queryLimit)
	return t.do(ctx, http.MethodGet, url, nil)
}

func (t *httpTransport) transfersByAccount(ctx context.Context, id string) result {
	url := fmt.Sprintf("%s/account/%s/transfer?limit=%d", t.baseURL, id, queryLimit)
	return t.do(ctx, http.MethodGet, url, nil)
}

func doRequest(ctx context.Context, client *http.Client, method, url string, body []byte) (status int, respBody []byte, latency time.Duration, err error) {
	var bodyReader io.Reader
	if body != nil {
		bodyReader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, bodyReader)
	if err != nil {
		return 0, nil, 0, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	start := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, time.Since(start), err
	}
	defer resp.Body.Close()
	b, rerr := io.ReadAll(resp.Body)
	latency = time.Since(start)
	if rerr != nil {
		return resp.StatusCode, nil, latency, rerr
	}
	return resp.StatusCode, b, latency, nil
}

type createEnvelope struct {
	Data struct {
		Created []struct {
			ID string `json:"id"`
		} `json:"created"`
		Failed []json.RawMessage `json:"failed"`
	} `json:"data"`
}

// parseCreateEnvelope pulls the created IDs and the per-item rejection count
// out of a create response. A body that won't decode reports neither rather
// than failing the call, which already succeeded on the wire.
//
// The response's "existing" list is ignored on purpose: it indexes into
// "created" rather than naming IDs of its own, because an item the ledger
// recognised as an identical retry is in the ledger either way.
func parseCreateEnvelope(body []byte) (ids []string, bizFailed int) {
	var env createEnvelope
	if err := json.Unmarshal(body, &env); err != nil {
		return nil, 0
	}
	ids = make([]string, 0, len(env.Data.Created))
	for _, c := range env.Data.Created {
		ids = append(ids, c.ID)
	}
	return ids, len(env.Data.Failed)
}
