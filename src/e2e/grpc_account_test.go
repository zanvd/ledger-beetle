//go:build e2e

package e2e

import (
	"context"
	"testing"

	ledgerv1 "ledger-beetle/grpcsrv/gen/ledger/v1"
)

func TestGRPCAccountCreateAndList(t *testing.T) {
	ctx := context.Background()
	c := newGRPCClient(t, grpcAddr)

	t.Run("accounts are created and can be listed by id", func(t *testing.T) {
		res := c.createAccounts(ctx, t, []*ledgerv1.CreateAccount{
			{Ledger: testLedger, Code: 1},
			{Ledger: testLedger, Code: 2},
		})
		if len(res.GetCreated()) != 2 {
			t.Fatalf("got %d created accounts, want 2 (failed: %+v)", len(res.GetCreated()), res.GetFailed())
		}

		ids := []string{res.GetCreated()[0].GetId(), res.GetCreated()[1].GetId()}
		listed := c.listAccounts(ctx, t, ids...)
		if len(listed) != 2 {
			t.Fatalf("got %d listed accounts, want 2", len(listed))
		}

		got := map[string]bool{listed[0].GetId(): true, listed[1].GetId(): true}
		for _, id := range ids {
			if !got[id] {
				t.Errorf("listed accounts missing id %q", id)
			}
		}
	})

	t.Run("account flags round-trip through create and list", func(t *testing.T) {
		want := &ledgerv1.AccountFlags{DebitsMustNotExceedCredits: true, History: true}

		res := c.createAccounts(ctx, t, []*ledgerv1.CreateAccount{
			{Ledger: testLedger, Code: 1, Flags: want},
		})
		if len(res.GetCreated()) != 1 {
			t.Fatalf("got %d created accounts, want 1 (failed: %+v)", len(res.GetCreated()), res.GetFailed())
		}
		assertAccountFlags(t, res.GetCreated()[0].GetFlags(), want)

		listed := c.listAccounts(ctx, t, res.GetCreated()[0].GetId())
		if len(listed) != 1 {
			t.Fatalf("got %d listed accounts, want 1", len(listed))
		}
		assertAccountFlags(t, listed[0].GetFlags(), want)
	})

	t.Run("listing tolerates ids that don't exist", func(t *testing.T) {
		res := c.createAccounts(ctx, t, []*ledgerv1.CreateAccount{{Ledger: testLedger, Code: 1}})
		if len(res.GetCreated()) != 1 {
			t.Fatalf("got %d created accounts, want 1 (failed: %+v)", len(res.GetCreated()), res.GetFailed())
		}

		listed := c.listAccounts(ctx, t, res.GetCreated()[0].GetId(), randomID())
		if len(listed) != 1 {
			t.Fatalf("got %d listed accounts, want 1", len(listed))
		}
		if listed[0].GetId() != res.GetCreated()[0].GetId() {
			t.Errorf("got listed account id %q, want %q", listed[0].GetId(), res.GetCreated()[0].GetId())
		}
	})

	t.Run("an account with a zero ledger is rejected by TigerBeetle, per item", func(t *testing.T) {
		res := c.createAccounts(ctx, t, []*ledgerv1.CreateAccount{
			{Ledger: 0, Code: 1},
			{Ledger: testLedger, Code: 1},
		})
		if len(res.GetCreated()) != 1 {
			t.Fatalf("got %d created accounts, want 1 (failed: %+v)", len(res.GetCreated()), res.GetFailed())
		}
		if len(res.GetFailed()) != 1 {
			t.Fatalf("got %d failures, want 1", len(res.GetFailed()))
		}
		if res.GetFailed()[0].GetIndex() != 0 {
			t.Errorf("got failure index %d, want 0", res.GetFailed()[0].GetIndex())
		}
		if got := res.GetFailed()[0].GetKey(); got != "account_ledger_must_not_be_zero" {
			t.Errorf("got failure key %q, want %q", got, "account_ledger_must_not_be_zero")
		}
	})

	t.Run("a malformed user_data_128 is refused before the ledger", func(t *testing.T) {
		st := c.createAccountsErr(ctx, t, []*ledgerv1.CreateAccount{
			{Ledger: testLedger, Code: 1, UserData_128: ptr("not a number")},
		})
		assertInvalidArgument(t, st, "invalid_user_data_128")
	})

	t.Run("a code above 16 bits is refused", func(t *testing.T) {
		st := c.createAccountsErr(ctx, t, []*ledgerv1.CreateAccount{
			{Ledger: testLedger, Code: 70000},
		})
		assertInvalidArgument(t, st, "out_of_bounds_code")
	})

	t.Run("listing without an id is refused", func(t *testing.T) {
		st := c.listAccountsErr(ctx, t)
		assertInvalidArgument(t, st, "missing_id")
	})
}

func TestGRPCAccountBalances(t *testing.T) {
	ctx := context.Background()
	c := newGRPCClient(t, grpcAddr)

	res := c.createAccounts(ctx, t, []*ledgerv1.CreateAccount{
		{Ledger: testLedger, Code: 1, Flags: &ledgerv1.AccountFlags{History: true}},
		{Ledger: testLedger, Code: 1},
	})
	if len(res.GetCreated()) != 2 {
		t.Fatalf("got %d created accounts, want 2 (failed: %+v)", len(res.GetCreated()), res.GetFailed())
	}
	historyID, otherID := res.GetCreated()[0].GetId(), res.GetCreated()[1].GetId()

	const amount = "100"
	txRes := c.createTransfers(ctx, t, []*ledgerv1.CreateTransfer{
		{
			DebitAccountId:  &historyID,
			CreditAccountId: &otherID,
			Amount:          ptr(amount),
			Ledger:          testLedger,
			Code:            1,
		},
	})
	if len(txRes.GetCreated()) != 1 {
		t.Fatalf("got %d created transfers, want 1 (failed: %+v)", len(txRes.GetCreated()), txRes.GetFailed())
	}

	t.Run("a history account's balances reflect each transfer", func(t *testing.T) {
		balances := c.listAccountBalances(ctx, t, &ledgerv1.AccountFilter{AccountId: historyID})
		if len(balances) != 1 {
			t.Fatalf("got %d balances, want 1", len(balances))
		}
		if balances[0].GetTimestamp() != txRes.GetCreated()[0].GetTimestamp() {
			t.Errorf("got balance timestamp %d, want %d", balances[0].GetTimestamp(), txRes.GetCreated()[0].GetTimestamp())
		}
		if balances[0].GetDebitsPosted() != amount {
			t.Errorf("got debits_posted %q, want %q", balances[0].GetDebitsPosted(), amount)
		}
		if balances[0].GetCreditsPosted() != "0" {
			t.Errorf("got credits_posted %q, want %q", balances[0].GetCreditsPosted(), "0")
		}
	})

	t.Run("the credits filter excludes a debit-only transfer", func(t *testing.T) {
		got := c.listAccountBalances(ctx, t, &ledgerv1.AccountFilter{
			AccountId: historyID,
			Debits:    ptr(false),
			Credits:   ptr(true),
		})
		if len(got) != 0 {
			t.Errorf("got %d balances, want 0", len(got))
		}
	})

	t.Run("an account without the history flag has no balances", func(t *testing.T) {
		got := c.listAccountBalances(ctx, t, &ledgerv1.AccountFilter{AccountId: otherID})
		if len(got) != 0 {
			t.Errorf("got %d balances, want 0", len(got))
		}
	})

	t.Run("a limit above the ledger maximum is refused", func(t *testing.T) {
		st := c.listAccountBalancesErr(ctx, t, &ledgerv1.AccountFilter{AccountId: historyID, Limit: 100000})
		assertInvalidArgument(t, st, "out_of_bounds_limit")
	})

	t.Run("a zero account id is refused", func(t *testing.T) {
		st := c.listAccountBalancesErr(ctx, t, &ledgerv1.AccountFilter{AccountId: "0"})
		assertInvalidArgument(t, st, "zero_id")
	})
}

func TestGRPCAccountQuery(t *testing.T) {
	ctx := context.Background()
	c := newGRPCClient(t, grpcAddr)

	// A ledger of its own keeps these assertions independent of accounts other
	// tests create. The e2e data directory survives between runs, though, so a
	// per-run tag keeps this ledger's own accounts apart from what earlier runs
	// left behind on it.
	const queryLedger = 7100
	const queryCode = 77
	tag := randomID()

	res := c.createAccounts(ctx, t, []*ledgerv1.CreateAccount{
		{Ledger: queryLedger, Code: queryCode, UserData_64: 11, UserData_128: &tag},
		{Ledger: queryLedger, Code: queryCode, UserData_64: 22, UserData_128: &tag},
	})
	if len(res.GetCreated()) != 2 {
		t.Fatalf("got %d created accounts, want 2 (failed: %+v)", len(res.GetCreated()), res.GetFailed())
	}
	first, second := res.GetCreated()[0], res.GetCreated()[1]

	t.Run("accounts are returned in commit order with their timestamps", func(t *testing.T) {
		got := c.queryAccounts(ctx, t, &ledgerv1.QueryFilter{
			Ledger:       queryLedger,
			Code:         queryCode,
			UserData_128: tag,
		})
		if len(got) != 2 {
			t.Fatalf("got %d accounts, want 2", len(got))
		}
		if got[0].GetId() != first.GetId() || got[1].GetId() != second.GetId() {
			t.Errorf("got ids %q, %q, want %q, %q", got[0].GetId(), got[1].GetId(), first.GetId(), second.GetId())
		}
		if got[0].GetTimestamp() == 0 || got[1].GetTimestamp() == 0 {
			t.Fatalf("expected non-zero timestamps, got %d and %d", got[0].GetTimestamp(), got[1].GetTimestamp())
		}
		if got[0].GetTimestamp() >= got[1].GetTimestamp() {
			t.Errorf("expected ascending timestamps, got %d then %d", got[0].GetTimestamp(), got[1].GetTimestamp())
		}
	})

	t.Run("reversed flips the order", func(t *testing.T) {
		got := c.queryAccounts(ctx, t, &ledgerv1.QueryFilter{
			Ledger:       queryLedger,
			UserData_128: tag,
			Reversed:     true,
		})
		if len(got) != 2 {
			t.Fatalf("got %d accounts, want 2", len(got))
		}
		if got[0].GetId() != second.GetId() {
			t.Errorf("got first id %q, want %q", got[0].GetId(), second.GetId())
		}
	})

	t.Run("limit bounds the result and timestamp_min pages past it", func(t *testing.T) {
		page := c.queryAccounts(ctx, t, &ledgerv1.QueryFilter{
			Ledger:       queryLedger,
			UserData_128: tag,
			Limit:        1,
		})
		if len(page) != 1 {
			t.Fatalf("got %d accounts, want 1", len(page))
		}

		next := c.queryAccounts(ctx, t, &ledgerv1.QueryFilter{
			Ledger:       queryLedger,
			UserData_128: tag,
			TimestampMin: page[0].GetTimestamp() + 1,
		})
		if len(next) != 1 {
			t.Fatalf("got %d accounts on the second page, want 1", len(next))
		}
		if next[0].GetId() == page[0].GetId() {
			t.Errorf("second page repeated id %q", next[0].GetId())
		}
	})

	t.Run("a ledger that matches nothing returns an empty list", func(t *testing.T) {
		got := c.queryAccounts(ctx, t, &ledgerv1.QueryFilter{Ledger: queryLedger - 1})
		if len(got) != 0 {
			t.Errorf("got %d accounts, want 0", len(got))
		}
	})

	t.Run("a limit above the ledger maximum is refused", func(t *testing.T) {
		st := c.queryAccountsErr(ctx, t, &ledgerv1.QueryFilter{Limit: 100000})
		assertInvalidArgument(t, st, "out_of_bounds_limit")
	})
}

func TestGRPCAccountCallerSuppliedID(t *testing.T) {
	ctx := context.Background()
	c := newGRPCClient(t, grpcAddr)

	t.Run("resubmitting the identical request is recognised, not duplicated", func(t *testing.T) {
		id := randomID()
		req := []*ledgerv1.CreateAccount{{Id: &id, Ledger: testLedger, Code: 1}}

		first := c.createAccounts(ctx, t, req)
		if len(first.GetCreated()) != 1 {
			t.Fatalf("got %d created accounts, want 1 (failed: %+v)", len(first.GetCreated()), first.GetFailed())
		}
		if first.GetCreated()[0].GetId() != id {
			t.Errorf("got id %q, want the supplied %q", first.GetCreated()[0].GetId(), id)
		}
		if len(first.GetExisting()) != 0 {
			t.Errorf("got %d existing entries on a first create, want 0", len(first.GetExisting()))
		}

		second := c.createAccounts(ctx, t, req)
		if len(second.GetFailed()) != 0 {
			t.Fatalf("got failures on a retry, want none: %+v", second.GetFailed())
		}
		if len(second.GetExisting()) != 1 {
			t.Fatalf("got %d existing entries on a retry, want 1", len(second.GetExisting()))
		}
		// The timestamp is the original account's, not the retry's.
		if second.GetCreated()[0].GetTimestamp() != first.GetCreated()[0].GetTimestamp() {
			t.Errorf(
				"got timestamp %d on a retry, want the original %d",
				second.GetCreated()[0].GetTimestamp(), first.GetCreated()[0].GetTimestamp(),
			)
		}

		if listed := c.listAccounts(ctx, t, id); len(listed) != 1 {
			t.Fatalf("got %d accounts with id %q, want exactly 1", len(listed), id)
		}
	})

	t.Run("an omitted id is told apart from an explicit zero", func(t *testing.T) {
		zero := "0"
		res := c.createAccounts(ctx, t, []*ledgerv1.CreateAccount{
			{Id: &zero, Ledger: testLedger, Code: 1},
			{Ledger: testLedger, Code: 1},
		})
		if len(res.GetCreated()) != 1 {
			t.Fatalf("got %d created accounts, want 1 (failed: %+v)", len(res.GetCreated()), res.GetFailed())
		}
		if res.GetCreated()[0].GetId() == "0" {
			t.Error("got a zero id for the account without one, want a generated id")
		}
		if len(res.GetFailed()) != 1 {
			t.Fatalf("got %d failures, want 1", len(res.GetFailed()))
		}
		if got := res.GetFailed()[0].GetKey(); got != "account_id_must_not_be_zero" {
			t.Errorf("got key %q, want %q", got, "account_id_must_not_be_zero")
		}
	})
}

func TestGRPCAccountChunkedCreate(t *testing.T) {
	ctx := context.Background()
	c := newGRPCClient(t, grpcAddr)

	const n = maxBatchSize + 11
	const chainStart, chainEnd = maxBatchSize - 4, maxBatchSize + 1

	tag := randomID()
	reqs := make([]*ledgerv1.CreateAccount, n)
	for i := range reqs {
		reqs[i] = &ledgerv1.CreateAccount{
			Ledger:       testLedger,
			Code:         1,
			UserData_128: &tag,
			UserData_64:  uint64(i),
		}
		if i >= chainStart && i < chainEnd-1 {
			reqs[i].Flags = &ledgerv1.AccountFlags{Linked: true}
		}
	}

	res := c.createAccounts(ctx, t, reqs)
	if len(res.GetFailed()) != 0 {
		t.Fatalf("got %d failed accounts, want 0 (first: %+v)", len(res.GetFailed()), res.GetFailed()[0])
	}
	if len(res.GetCreated()) != n {
		t.Fatalf("got %d created accounts, want %d", len(res.GetCreated()), n)
	}

	sample := []int{0, chainStart - 1, chainStart, chainEnd - 1, n - 1}

	t.Run("created accounts keep the request's order across the split", func(t *testing.T) {
		for _, i := range sample {
			got := res.GetCreated()[i]
			if got.GetUserData_64() != uint64(i) {
				t.Errorf("got user_data_64 %d at index %d, want %d", got.GetUserData_64(), i, uint64(i))
			}
			want := i >= chainStart && i < chainEnd-1
			if got.GetFlags().GetLinked() != want {
				t.Errorf("got linked %t at index %d, want %t", got.GetFlags().GetLinked(), i, want)
			}
		}
	})

	t.Run("accounts from either side of the split can be listed", func(t *testing.T) {
		ids := make([]string, 0, len(sample))
		for _, i := range sample {
			ids = append(ids, res.GetCreated()[i].GetId())
		}

		listed := c.listAccounts(ctx, t, ids...)
		if len(listed) != len(sample) {
			t.Fatalf("got %d listed accounts, want %d", len(listed), len(sample))
		}

		byID := make(map[string]*ledgerv1.Account, len(listed))
		for _, a := range listed {
			byID[a.GetId()] = a
		}
		for _, i := range sample {
			got, ok := byID[res.GetCreated()[i].GetId()]
			if !ok {
				t.Errorf("listed accounts missing index %d (id %q)", i, res.GetCreated()[i].GetId())
				continue
			}
			if got.GetUserData_64() != uint64(i) {
				t.Errorf("got listed user_data_64 %d at index %d, want %d", got.GetUserData_64(), i, uint64(i))
			}
			if got.GetUserData_128() != tag {
				t.Errorf("got listed user_data_128 %q at index %d, want %q", got.GetUserData_128(), i, tag)
			}
		}
	})
}

func assertAccountFlags(t *testing.T, got, want *ledgerv1.AccountFlags) {
	t.Helper()

	if got.GetLinked() != want.GetLinked() ||
		got.GetDebitsMustNotExceedCredits() != want.GetDebitsMustNotExceedCredits() ||
		got.GetCreditsMustNotExceedDebits() != want.GetCreditsMustNotExceedDebits() ||
		got.GetHistory() != want.GetHistory() ||
		got.GetImported() != want.GetImported() ||
		got.GetClosed() != want.GetClosed() {
		t.Errorf("got flags %+v, want %+v", got, want)
	}
}
