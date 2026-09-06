//go:build e2e

package e2e

import (
	"context"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"

	ledgerv1 "ledger-beetle/grpcsrv/gen/ledger/v1"
)

type grpcClient struct {
	accounts  ledgerv1.AccountServiceClient
	transfers ledgerv1.TransferServiceClient
}

func newGRPCClient(t *testing.T, addr string) *grpcClient {
	t.Helper()

	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatalf("error creating a gRPC client for %s: %v", addr, err)
	}
	t.Cleanup(func() { conn.Close() })

	return &grpcClient{
		accounts:  ledgerv1.NewAccountServiceClient(conn),
		transfers: ledgerv1.NewTransferServiceClient(conn),
	}
}

func (c *grpcClient) createAccounts(ctx context.Context, t *testing.T, accounts []*ledgerv1.CreateAccount) *ledgerv1.CreateAccountsResponse {
	t.Helper()

	res, err := c.accounts.CreateAccounts(ctx, &ledgerv1.CreateAccountsRequest{Accounts: accounts})
	if err != nil {
		t.Fatalf("error creating accounts: %v", err)
	}
	return res
}

func (c *grpcClient) createAccountsErr(ctx context.Context, t *testing.T, accounts []*ledgerv1.CreateAccount) *status.Status {
	t.Helper()

	_, err := c.accounts.CreateAccounts(ctx, &ledgerv1.CreateAccountsRequest{Accounts: accounts})
	return requireStatus(t, err)
}

func (c *grpcClient) listAccounts(ctx context.Context, t *testing.T, ids ...string) []*ledgerv1.Account {
	t.Helper()

	res, err := c.accounts.ListAccounts(ctx, &ledgerv1.ListAccountsRequest{Ids: ids})
	if err != nil {
		t.Fatalf("error listing accounts: %v", err)
	}
	return res.GetAccounts()
}

func (c *grpcClient) listAccountsErr(ctx context.Context, t *testing.T, ids ...string) *status.Status {
	t.Helper()

	_, err := c.accounts.ListAccounts(ctx, &ledgerv1.ListAccountsRequest{Ids: ids})
	return requireStatus(t, err)
}

func (c *grpcClient) listAccountBalances(ctx context.Context, t *testing.T, filter *ledgerv1.AccountFilter) []*ledgerv1.AccountBalance {
	t.Helper()

	res, err := c.accounts.ListAccountBalances(ctx, &ledgerv1.ListAccountBalancesRequest{Filter: filter})
	if err != nil {
		t.Fatalf("error listing account balances: %v", err)
	}
	return res.GetBalances()
}

func (c *grpcClient) listAccountBalancesErr(ctx context.Context, t *testing.T, filter *ledgerv1.AccountFilter) *status.Status {
	t.Helper()

	_, err := c.accounts.ListAccountBalances(ctx, &ledgerv1.ListAccountBalancesRequest{Filter: filter})
	return requireStatus(t, err)
}

func (c *grpcClient) queryAccounts(ctx context.Context, t *testing.T, filter *ledgerv1.QueryFilter) []*ledgerv1.Account {
	t.Helper()

	res, err := c.accounts.QueryAccounts(ctx, &ledgerv1.QueryAccountsRequest{Filter: filter})
	if err != nil {
		t.Fatalf("error querying accounts: %v", err)
	}
	return res.GetAccounts()
}

func (c *grpcClient) queryAccountsErr(ctx context.Context, t *testing.T, filter *ledgerv1.QueryFilter) *status.Status {
	t.Helper()

	_, err := c.accounts.QueryAccounts(ctx, &ledgerv1.QueryAccountsRequest{Filter: filter})
	return requireStatus(t, err)
}

func (c *grpcClient) createTransfers(ctx context.Context, t *testing.T, transfers []*ledgerv1.CreateTransfer) *ledgerv1.CreateTransfersResponse {
	t.Helper()

	res, err := c.transfers.CreateTransfers(ctx, &ledgerv1.CreateTransfersRequest{Transfers: transfers})
	if err != nil {
		t.Fatalf("error creating transfers: %v", err)
	}
	return res
}

func (c *grpcClient) createTransfersErr(ctx context.Context, t *testing.T, transfers []*ledgerv1.CreateTransfer) *status.Status {
	t.Helper()

	_, err := c.transfers.CreateTransfers(ctx, &ledgerv1.CreateTransfersRequest{Transfers: transfers})
	return requireStatus(t, err)
}

func (c *grpcClient) listTransfers(ctx context.Context, t *testing.T, ids ...string) []*ledgerv1.Transfer {
	t.Helper()

	res, err := c.transfers.ListTransfers(ctx, &ledgerv1.ListTransfersRequest{Ids: ids})
	if err != nil {
		t.Fatalf("error listing transfers: %v", err)
	}
	return res.GetTransfers()
}

func (c *grpcClient) listAccountTransfers(ctx context.Context, t *testing.T, filter *ledgerv1.AccountFilter) []*ledgerv1.Transfer {
	t.Helper()

	res, err := c.transfers.ListAccountTransfers(ctx, &ledgerv1.ListAccountTransfersRequest{Filter: filter})
	if err != nil {
		t.Fatalf("error listing account transfers: %v", err)
	}
	return res.GetTransfers()
}

func (c *grpcClient) queryTransfers(ctx context.Context, t *testing.T, filter *ledgerv1.QueryFilter) []*ledgerv1.Transfer {
	t.Helper()

	res, err := c.transfers.QueryTransfers(ctx, &ledgerv1.QueryTransfersRequest{Filter: filter})
	if err != nil {
		t.Fatalf("error querying transfers: %v", err)
	}
	return res.GetTransfers()
}

func (c *grpcClient) queryTransfersErr(ctx context.Context, t *testing.T, filter *ledgerv1.QueryFilter) *status.Status {
	t.Helper()

	_, err := c.transfers.QueryTransfers(ctx, &ledgerv1.QueryTransfersRequest{Filter: filter})
	return requireStatus(t, err)
}

func requireStatus(t *testing.T, err error) *status.Status {
	t.Helper()

	if err == nil {
		t.Fatal("expected the call to be refused, got no error")
	}
	st, ok := status.FromError(err)
	if !ok {
		t.Fatalf("expected a gRPC status error, got %T (%v)", err, err)
	}
	return st
}

// assertInvalidArgument checks a refusal carries InvalidArgument and the
// expected validation keys, in order. The keys live on the custom
// ledger.v1.ValidationError detail rather than the standard
// google.rpc.BadRequest one, which has no room for them.
func assertInvalidArgument(t *testing.T, st *status.Status, wantKeys ...string) {
	t.Helper()

	if st.Code() != codes.InvalidArgument {
		t.Errorf("got code %s, want %s (%s)", st.Code(), codes.InvalidArgument, st.Message())
	}

	var vErr *ledgerv1.ValidationError
	for _, d := range st.Details() {
		if detail, ok := d.(*ledgerv1.ValidationError); ok {
			vErr = detail
		}
	}
	if vErr == nil {
		t.Fatalf("expected a ledger.v1.ValidationError detail, got %v", st.Details())
	}

	got := make([]string, 0, len(vErr.GetFieldViolations()))
	for _, v := range vErr.GetFieldViolations() {
		got = append(got, v.GetKey())
	}
	if len(got) != len(wantKeys) {
		t.Fatalf("got violation keys %v, want %v", got, wantKeys)
	}
	for i, want := range wantKeys {
		if got[i] != want {
			t.Errorf("got violation key %q at index %d, want %q", got[i], i, want)
		}
	}
}
