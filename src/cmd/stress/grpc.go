package main

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"

	ledgerv1 "ledger-beetle/grpcsrv/gen/ledger/v1"
)

// grpcLabels names each operation by the RPC that carries it, so the report
// reads as the methods the run actually called.
var grpcLabels = [numOps]string{
	opAccountCreate:         "CreateAccounts",
	opAccountList:           "ListAccounts",
	opAccountQuery:          "QueryAccounts",
	opAccountBalance:        "ListAccountBalances",
	opAccountCreateChunked:  "CreateAccounts (chunked)",
	opTransferCreate:        "CreateTransfers",
	opTransferList:          "ListTransfers",
	opTransferQuery:         "QueryTransfers",
	opTransferByAccount:     "ListAccountTransfers",
	opTransferCreateChunked: "CreateTransfers (chunked)",
}

// grpcTransport drives the gRPC API over a small pool of client connections.
//
// grpc-go multiplexes every call made through one ClientConn onto a single
// HTTP/2 connection, whose frames are serialised by a single writer goroutine.
// A busy run funnelled through one connection therefore measures that writer,
// not the server — which is the opposite of what this tool is for. Spreading
// the workers over a handful of connections keeps the client out of the way.
// More than a handful buys nothing: the server sets no MaxConcurrentStreams,
// so it advertises no per-connection stream limit to work around.
type grpcTransport struct {
	// The transport is itself the caller the warm-up uses; the load phase gets
	// one of callers per worker from forWorker.
	*grpcCaller

	conns   []*grpc.ClientConn
	callers []*grpcCaller
}

// grpcCaller is the pair of service clients riding one connection.
type grpcCaller struct {
	cfg       config
	accounts  ledgerv1.AccountServiceClient
	transfers ledgerv1.TransferServiceClient
}

// grpcConnCount returns how many connections the transport opens: -grpc-conns
// when set, otherwise one per worker up to maxAutoGRPCConns. Sizing off
// -concurrency means a small run doesn't pay for connections it can't use, and
// a large one never has all its workers queued behind one frame writer.
func grpcConnCount(cfg config) int {
	if cfg.grpcConns > 0 {
		return cfg.grpcConns
	}
	return max(1, min(cfg.concurrency, maxAutoGRPCConns))
}

func newGRPCTransport(cfg config) (*grpcTransport, error) {
	n := grpcConnCount(cfg)

	// grpc-go's own message-size limits are left alone: a -chunk-batch-size
	// large enough to outgrow them is a real property of the request the tool
	// was told to send, and the call coming back ResourceExhausted (counted
	// under that name in the report) says so plainly.
	opts := []grpc.DialOption{
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	}

	t := &grpcTransport{
		conns:   make([]*grpc.ClientConn, 0, n),
		callers: make([]*grpcCaller, 0, n),
	}
	for i := 0; i < n; i++ {
		conn, err := grpc.NewClient(cfg.target, opts...)
		if err != nil {
			t.close()
			return nil, fmt.Errorf("creating a gRPC client for %s: %w", cfg.target, err)
		}
		t.conns = append(t.conns, conn)
		t.callers = append(t.callers, &grpcCaller{
			cfg:       cfg,
			accounts:  ledgerv1.NewAccountServiceClient(conn),
			transfers: ledgerv1.NewTransferServiceClient(conn),
		})
	}
	t.grpcCaller = t.callers[0]

	return t, nil
}

func (t *grpcTransport) forWorker(i int) caller { return t.callers[i%len(t.callers)] }

func (t *grpcTransport) close() error {
	var err error
	for _, conn := range t.conns {
		if cerr := conn.Close(); cerr != nil && err == nil {
			err = cerr
		}
	}
	return err
}

// classifyErr buckets a failed call by its status code, reusing the names the
// HTTP transport's classifier produces wherever the two mean the same thing, so
// a report from either transport counts the same failure under the same word.
func (t *grpcTransport) classifyErr(err error) string {
	st, ok := status.FromError(err)
	if !ok {
		return classifyErrMsg(err)
	}
	switch code := st.Code(); code {
	case codes.DeadlineExceeded:
		return "timeout"
	case codes.Unavailable:
		return "unavailable"
	case codes.Canceled:
		return "canceled"
	case codes.ResourceExhausted:
		return "resource_exhausted"
	default:
		return snakeCase(code.String())
	}
}

// snakeCase turns gRPC's CamelCase code names ("InvalidArgument") into the
// lower_snake_case the report's other error buckets are spelled in
// ("invalid_argument").
func snakeCase(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 4)
	for i, r := range s {
		if i > 0 && unicode.IsUpper(r) {
			b.WriteByte('_')
		}
		b.WriteRune(unicode.ToLower(r))
	}
	return b.String()
}

func (c *grpcCaller) label(o op) string { return grpcLabels[o] }

// call runs one unary RPC under the per-request timeout and times it. The HTTP
// transport gets that timeout from http.Client.Timeout; gRPC has to put it on
// the context.
func (c *grpcCaller) call(ctx context.Context, fn func(context.Context) error) result {
	ctx, cancel := context.WithTimeout(ctx, c.cfg.timeout)
	defer cancel()

	start := time.Now()
	err := fn(ctx)
	return result{latency: time.Since(start), success: err == nil, err: err}
}

func (c *grpcCaller) createAccounts(ctx context.Context, specs []accountSpec) ([]string, result) {
	accounts := make([]*ledgerv1.CreateAccount, len(specs))
	for i := range specs {
		accounts[i] = &ledgerv1.CreateAccount{
			Ledger: uint32(c.cfg.ledger),
			Code:   uint32(specs[i].code),
		}
	}

	var res *ledgerv1.CreateAccountsResponse
	r := c.call(ctx, func(ctx context.Context) error {
		var err error
		res, err = c.accounts.CreateAccounts(ctx, &ledgerv1.CreateAccountsRequest{Accounts: accounts})
		return err
	})
	if !r.success {
		return nil, r
	}

	created := res.GetCreated()
	ids := make([]string, 0, len(created))
	for _, a := range created {
		ids = append(ids, a.GetId())
	}
	// "existing" is ignored for the same reason the HTTP transport ignores it:
	// it indexes into "created" rather than naming IDs of its own, an item the
	// ledger recognised as an identical retry being in the ledger either way.
	r.bizFailed = len(res.GetFailed())
	return ids, r
}

func (c *grpcCaller) listAccounts(ctx context.Context, ids []string) result {
	return c.call(ctx, func(ctx context.Context) error {
		_, err := c.accounts.ListAccounts(ctx, &ledgerv1.ListAccountsRequest{Ids: ids})
		return err
	})
}

func (c *grpcCaller) queryAccounts(ctx context.Context) result {
	return c.call(ctx, func(ctx context.Context) error {
		_, err := c.accounts.QueryAccounts(ctx, &ledgerv1.QueryAccountsRequest{
			Filter: &ledgerv1.QueryFilter{Ledger: uint32(c.cfg.ledger), Limit: queryLimit},
		})
		return err
	})
}

func (c *grpcCaller) accountBalances(ctx context.Context, id string) result {
	return c.call(ctx, func(ctx context.Context) error {
		_, err := c.accounts.ListAccountBalances(ctx, &ledgerv1.ListAccountBalancesRequest{
			Filter: &ledgerv1.AccountFilter{AccountId: id, Limit: queryLimit},
		})
		return err
	})
}

func (c *grpcCaller) createTransfers(ctx context.Context, specs []transferSpec) ([]string, result) {
	transfers := make([]*ledgerv1.CreateTransfer, len(specs))
	for i := range specs {
		transfers[i] = &ledgerv1.CreateTransfer{
			DebitAccountId:  &specs[i].debit,
			CreditAccountId: &specs[i].credit,
			Amount:          &specs[i].amount,
			Ledger:          uint32(c.cfg.ledger),
			Code:            1,
		}
	}

	var res *ledgerv1.CreateTransfersResponse
	r := c.call(ctx, func(ctx context.Context) error {
		var err error
		res, err = c.transfers.CreateTransfers(ctx, &ledgerv1.CreateTransfersRequest{Transfers: transfers})
		return err
	})
	if !r.success {
		return nil, r
	}

	created := res.GetCreated()
	ids := make([]string, 0, len(created))
	for _, t := range created {
		ids = append(ids, t.GetId())
	}
	r.bizFailed = len(res.GetFailed())
	return ids, r
}

func (c *grpcCaller) listTransfers(ctx context.Context, ids []string) result {
	return c.call(ctx, func(ctx context.Context) error {
		_, err := c.transfers.ListTransfers(ctx, &ledgerv1.ListTransfersRequest{Ids: ids})
		return err
	})
}

func (c *grpcCaller) queryTransfers(ctx context.Context) result {
	return c.call(ctx, func(ctx context.Context) error {
		_, err := c.transfers.QueryTransfers(ctx, &ledgerv1.QueryTransfersRequest{
			Filter: &ledgerv1.QueryFilter{Ledger: uint32(c.cfg.ledger), Limit: queryLimit},
		})
		return err
	})
}

func (c *grpcCaller) transfersByAccount(ctx context.Context, id string) result {
	return c.call(ctx, func(ctx context.Context) error {
		_, err := c.transfers.ListAccountTransfers(ctx, &ledgerv1.ListAccountTransfersRequest{
			Filter: &ledgerv1.AccountFilter{AccountId: id, Limit: queryLimit},
		})
		return err
	})
}
