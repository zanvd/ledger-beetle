//go:build e2e

package e2e

import (
	"context"
	"slices"
	"testing"

	"google.golang.org/grpc/status"

	ledgerv1 "ledger-beetle/grpcsrv/gen/ledger/v1"
)

func TestGRPCTransferCreateAndList(t *testing.T) {
	ctx := context.Background()
	c := newGRPCClient(t, grpcAddr)

	debitID, creditID := newGRPCAccountPair(ctx, t, c, testLedger)

	t.Run("a transfer moves balance between two accounts and can be listed", func(t *testing.T) {
		const amount = "100"
		txRes := c.createTransfers(ctx, t, []*ledgerv1.CreateTransfer{
			{
				DebitAccountId:  &debitID,
				CreditAccountId: &creditID,
				Amount:          ptr(amount),
				Ledger:          testLedger,
				Code:            1,
			},
		})
		if len(txRes.GetCreated()) != 1 {
			t.Fatalf("got %d created transfers, want 1 (failed: %+v)", len(txRes.GetCreated()), txRes.GetFailed())
		}

		listed := c.listTransfers(ctx, t, txRes.GetCreated()[0].GetId())
		if len(listed) != 1 {
			t.Fatalf("got %d listed transfers, want 1", len(listed))
		}
		if listed[0].GetAmount() != amount {
			t.Errorf("got amount %q, want %q", listed[0].GetAmount(), amount)
		}

		accs := c.listAccounts(ctx, t, debitID, creditID)
		if len(accs) != 2 {
			t.Fatalf("got %d listed accounts, want 2", len(accs))
		}

		byID := make(map[string]*ledgerv1.Account, len(accs))
		for _, a := range accs {
			byID[a.GetId()] = a
		}
		if got := byID[debitID].GetDebitsPosted(); got != amount {
			t.Errorf("got debit account debits_posted %q, want %q", got, amount)
		}
		if got := byID[creditID].GetCreditsPosted(); got != amount {
			t.Errorf("got credit account credits_posted %q, want %q", got, amount)
		}
	})

	t.Run("an account's transfers can be listed by id", func(t *testing.T) {
		got := c.listAccountTransfers(ctx, t, &ledgerv1.AccountFilter{AccountId: debitID})
		if len(got) != 1 {
			t.Fatalf("got %d transfers, want 1", len(got))
		}
		if got[0].GetDebitAccountId() != debitID {
			t.Errorf("got debit_account_id %q, want %q", got[0].GetDebitAccountId(), debitID)
		}

		credits := c.listAccountTransfers(ctx, t, &ledgerv1.AccountFilter{
			AccountId: debitID,
			Debits:    ptr(false),
			Credits:   ptr(true),
		})
		if len(credits) != 0 {
			t.Errorf("got %d credit-side transfers, want 0", len(credits))
		}
	})
}

func TestGRPCTransferFailureCases(t *testing.T) {
	ctx := context.Background()
	c := newGRPCClient(t, grpcAddr)

	t.Run("a transfer to a non-existent debit account fails, per item", func(t *testing.T) {
		res := c.createAccounts(ctx, t, []*ledgerv1.CreateAccount{{Ledger: testLedger, Code: 1}})
		if len(res.GetCreated()) != 1 {
			t.Fatalf("got %d created accounts, want 1 (failed: %+v)", len(res.GetCreated()), res.GetFailed())
		}
		creditID := res.GetCreated()[0].GetId()
		debitID := randomID()

		txRes := c.createTransfers(ctx, t, []*ledgerv1.CreateTransfer{
			{
				DebitAccountId:  &debitID,
				CreditAccountId: &creditID,
				Amount:          ptr("10"),
				Ledger:          testLedger,
				Code:            1,
			},
		})
		if len(txRes.GetCreated()) != 0 {
			t.Fatalf("got %d created transfers, want 0", len(txRes.GetCreated()))
		}
		if len(txRes.GetFailed()) != 1 {
			t.Fatalf("got %d failures, want 1", len(txRes.GetFailed()))
		}
		if got := txRes.GetFailed()[0].GetKey(); got != "transfer_debit_account_not_found" {
			t.Errorf("got failure key %q, want %q", got, "transfer_debit_account_not_found")
		}
	})

	t.Run("a malformed amount is refused before the ledger", func(t *testing.T) {
		st := c.createTransfersErr(ctx, t, []*ledgerv1.CreateTransfer{
			{
				DebitAccountId:  ptr(randomID()),
				CreditAccountId: ptr(randomID()),
				Amount:          ptr("not a number"),
				Ledger:          testLedger,
				Code:            1,
			},
		})
		assertInvalidArgument(t, st, "invalid_amount")
	})

	t.Run("a batch names every bad item at once, by index", func(t *testing.T) {
		st := c.createTransfersErr(ctx, t, []*ledgerv1.CreateTransfer{
			{DebitAccountId: ptr(randomID()), CreditAccountId: ptr(randomID()), Amount: ptr("1"), Ledger: testLedger, Code: 1},
			{DebitAccountId: ptr("not a number"), CreditAccountId: ptr(randomID()), Amount: ptr("1"), Ledger: testLedger, Code: 1},
			{DebitAccountId: ptr(randomID()), CreditAccountId: ptr(randomID()), Amount: ptr("1"), Ledger: testLedger, Code: 70000},
		})
		assertInvalidArgument(t, st, "invalid_debit_account_id", "out_of_bounds_code")
		assertViolationIndexes(t, st, 1, 2)
	})
}

func TestGRPCTransferQuery(t *testing.T) {
	ctx := context.Background()
	c := newGRPCClient(t, grpcAddr)

	// A ledger of its own, plus a per-run tag, keeps these assertions clear of
	// what other tests and earlier runs left in the surviving data directory.
	const queryLedger = 7200
	const queryCode = 88
	tag := randomID()

	debitID, creditID := newGRPCAccountPair(ctx, t, c, queryLedger)

	txRes := c.createTransfers(ctx, t, []*ledgerv1.CreateTransfer{
		{
			DebitAccountId:  &debitID,
			CreditAccountId: &creditID,
			Amount:          ptr("10"),
			UserData_128:    &tag,
			Ledger:          queryLedger,
			Code:            queryCode,
		},
		{
			DebitAccountId:  &debitID,
			CreditAccountId: &creditID,
			Amount:          ptr("20"),
			UserData_128:    &tag,
			Ledger:          queryLedger,
			Code:            queryCode,
		},
	})
	if len(txRes.GetCreated()) != 2 {
		t.Fatalf("got %d created transfers, want 2 (failed: %+v)", len(txRes.GetCreated()), txRes.GetFailed())
	}
	first, second := txRes.GetCreated()[0], txRes.GetCreated()[1]

	t.Run("transfers are returned in commit order", func(t *testing.T) {
		got := c.queryTransfers(ctx, t, &ledgerv1.QueryFilter{
			Ledger:       queryLedger,
			Code:         queryCode,
			UserData_128: tag,
		})
		if len(got) != 2 {
			t.Fatalf("got %d transfers, want 2", len(got))
		}
		if got[0].GetId() != first.GetId() || got[1].GetId() != second.GetId() {
			t.Errorf("got ids %q, %q, want %q, %q", got[0].GetId(), got[1].GetId(), first.GetId(), second.GetId())
		}
		if got[0].GetTimestamp() >= got[1].GetTimestamp() {
			t.Errorf("expected ascending timestamps, got %d then %d", got[0].GetTimestamp(), got[1].GetTimestamp())
		}
	})

	t.Run("reversed flips the order", func(t *testing.T) {
		got := c.queryTransfers(ctx, t, &ledgerv1.QueryFilter{
			Ledger:       queryLedger,
			UserData_128: tag,
			Reversed:     true,
		})
		if len(got) != 2 {
			t.Fatalf("got %d transfers, want 2", len(got))
		}
		if got[0].GetId() != second.GetId() {
			t.Errorf("got first id %q, want %q", got[0].GetId(), second.GetId())
		}
	})

	t.Run("a limit above the ledger maximum is refused", func(t *testing.T) {
		st := c.queryTransfersErr(ctx, t, &ledgerv1.QueryFilter{Limit: 100000})
		assertInvalidArgument(t, st, "out_of_bounds_limit")
	})
}

// newGRPCAccountPair creates two accounts on the given ledger and returns
// their ids, for the tests that only need somewhere for money to move.
func newGRPCAccountPair(ctx context.Context, t *testing.T, c *grpcClient, ledger uint32) (string, string) {
	t.Helper()

	res := c.createAccounts(ctx, t, []*ledgerv1.CreateAccount{
		{Ledger: ledger, Code: 1},
		{Ledger: ledger, Code: 1},
	})
	if len(res.GetCreated()) != 2 {
		t.Fatalf("got %d created accounts, want 2 (failed: %+v)", len(res.GetCreated()), res.GetFailed())
	}
	return res.GetCreated()[0].GetId(), res.GetCreated()[1].GetId()
}

// assertViolationIndexes checks which items of a batch a refusal blamed. The
// index only survives on the custom ledger.v1.ValidationError detail — the
// standard google.rpc.BadRequest one has nowhere to put it — so this is the
// part a client attributing an error to the right item depends on.
func assertViolationIndexes(t *testing.T, st *status.Status, want ...int32) {
	t.Helper()

	var vErr *ledgerv1.ValidationError
	for _, d := range st.Details() {
		if detail, ok := d.(*ledgerv1.ValidationError); ok {
			vErr = detail
		}
	}
	if vErr == nil {
		t.Fatalf("expected a ledger.v1.ValidationError detail, got %v", st.Details())
	}

	got := make([]int32, 0, len(vErr.GetFieldViolations()))
	for _, v := range vErr.GetFieldViolations() {
		got = append(got, v.GetIndex())
	}
	if !slices.Equal(got, want) {
		t.Errorf("got violation indexes %v, want %v", got, want)
	}
}
