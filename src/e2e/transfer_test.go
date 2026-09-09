//go:build e2e

package e2e

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"testing"

	lbhttp "ledger-beetle/httpsrv"
)

func TestTransferCreateAndList(t *testing.T) {
	ctx := context.Background()
	c := newClient(baseURL)

	accRes := c.createAccounts(ctx, t, []lbhttp.AccountCreateRequest{
		{Ledger: testLedger, Code: 1},
		{Ledger: testLedger, Code: 1},
	})
	if len(accRes.Created) != 2 {
		t.Fatalf("got %d created accounts, want 2 (failed: %+v)", len(accRes.Created), accRes.Failed)
	}
	debitID, creditID := accRes.Created[0].ID, accRes.Created[1].ID

	t.Run("a transfer moves balance between two accounts and can be listed", func(t *testing.T) {
		amount := "100"
		txRes := c.createTransfers(ctx, t, []lbhttp.TransferCreateRequest{
			{
				DebitAccountID:  &debitID,
				CreditAccountID: &creditID,
				Amount:          &amount,
				Ledger:          ptr(uint32(testLedger)),
				Code:            ptr(uint16(1)),
			},
		})
		if len(txRes.Created) != 1 {
			t.Fatalf("got %d created transfers, want 1 (failed: %+v)", len(txRes.Created), txRes.Failed)
		}

		listed := c.listTransfers(ctx, t, txRes.Created[0].ID)
		if len(listed) != 1 {
			t.Fatalf("got %d listed transfers, want 1", len(listed))
		}
		if listed[0].Amount != amount {
			t.Errorf("got amount %q, want %q", listed[0].Amount, amount)
		}

		accs := c.listAccounts(ctx, t, debitID, creditID)
		if len(accs) != 2 {
			t.Fatalf("got %d listed accounts, want 2", len(accs))
		}

		balances := make(map[string]lbhttp.Account, len(accs))
		for _, a := range accs {
			balances[a.ID] = a
		}
		if got := balances[debitID].DebitsPosted; got != amount {
			t.Errorf("got debit account debits_posted %q, want %q", got, amount)
		}
		if got := balances[creditID].CreditsPosted; got != amount {
			t.Errorf("got credit account credits_posted %q, want %q", got, amount)
		}
	})
}

func TestTransferFailureCases(t *testing.T) {
	ctx := context.Background()
	c := newClient(baseURL)

	t.Run("a transfer to a non-existent debit account fails", func(t *testing.T) {
		accRes := c.createAccounts(ctx, t, []lbhttp.AccountCreateRequest{{Ledger: testLedger, Code: 1}})
		if len(accRes.Created) != 1 {
			t.Fatalf("got %d created accounts, want 1 (failed: %+v)", len(accRes.Created), accRes.Failed)
		}
		creditID := accRes.Created[0].ID
		debitID := randomID()
		amount := "10"

		txRes := c.createTransfers(ctx, t, []lbhttp.TransferCreateRequest{
			{
				DebitAccountID:  &debitID,
				CreditAccountID: &creditID,
				Amount:          &amount,
				Ledger:          ptr(uint32(testLedger)),
				Code:            ptr(uint16(1)),
			},
		})
		if len(txRes.Created) != 0 {
			t.Fatalf("got %d created transfers, want 0", len(txRes.Created))
		}
		if len(txRes.Failed) != 1 {
			t.Fatalf("got %d failures, want 1", len(txRes.Failed))
		}
		if txRes.Failed[0].Key != "transfer_debit_account_not_found" {
			t.Errorf("got failure key %q, want %q", txRes.Failed[0].Key, "transfer_debit_account_not_found")
		}
	})

	t.Run("a transfer between accounts on different ledgers fails", func(t *testing.T) {
		accRes := c.createAccounts(ctx, t, []lbhttp.AccountCreateRequest{
			{Ledger: testLedger, Code: 1},
			{Ledger: testLedger + 1, Code: 1},
		})
		if len(accRes.Created) != 2 {
			t.Fatalf("got %d created accounts, want 2 (failed: %+v)", len(accRes.Created), accRes.Failed)
		}
		debitID, creditID := accRes.Created[0].ID, accRes.Created[1].ID
		amount := "10"

		txRes := c.createTransfers(ctx, t, []lbhttp.TransferCreateRequest{
			{
				DebitAccountID:  &debitID,
				CreditAccountID: &creditID,
				Amount:          &amount,
				Ledger:          ptr(uint32(testLedger)),
				Code:            ptr(uint16(1)),
			},
		})
		if len(txRes.Created) != 0 {
			t.Fatalf("got %d created transfers, want 0", len(txRes.Created))
		}
		if len(txRes.Failed) != 1 {
			t.Fatalf("got %d failures, want 1", len(txRes.Failed))
		}
		if txRes.Failed[0].Key != "transfer_accounts_must_have_the_same_ledger" {
			t.Errorf("got failure key %q, want %q", txRes.Failed[0].Key, "transfer_accounts_must_have_the_same_ledger")
		}
	})

	t.Run("a transfer from a closed account fails", func(t *testing.T) {
		accRes := c.createAccounts(ctx, t, []lbhttp.AccountCreateRequest{
			{Ledger: testLedger, Code: 1, Flags: lbhttp.AccountFlags{Closed: true}},
			{Ledger: testLedger, Code: 1},
		})
		if len(accRes.Created) != 2 {
			t.Fatalf("got %d created accounts, want 2 (failed: %+v)", len(accRes.Created), accRes.Failed)
		}
		debitID, creditID := accRes.Created[0].ID, accRes.Created[1].ID
		amount := "10"

		txRes := c.createTransfers(ctx, t, []lbhttp.TransferCreateRequest{
			{
				DebitAccountID:  &debitID,
				CreditAccountID: &creditID,
				Amount:          &amount,
				Ledger:          ptr(uint32(testLedger)),
				Code:            ptr(uint16(1)),
			},
		})
		if len(txRes.Created) != 0 {
			t.Fatalf("got %d created transfers, want 0", len(txRes.Created))
		}
		if len(txRes.Failed) != 1 {
			t.Fatalf("got %d failures, want 1", len(txRes.Failed))
		}
		if txRes.Failed[0].Key != "transfer_debit_account_already_closed" {
			t.Errorf("got failure key %q, want %q", txRes.Failed[0].Key, "transfer_debit_account_already_closed")
		}
	})

	t.Run("mutually exclusive flags are rejected by TigerBeetle", func(t *testing.T) {
		accRes := c.createAccounts(ctx, t, []lbhttp.AccountCreateRequest{
			{Ledger: testLedger, Code: 1},
			{Ledger: testLedger, Code: 1},
		})
		if len(accRes.Created) != 2 {
			t.Fatalf("got %d created accounts, want 2 (failed: %+v)", len(accRes.Created), accRes.Failed)
		}
		debitID, creditID := accRes.Created[0].ID, accRes.Created[1].ID
		amount := "10"

		txRes := c.createTransfers(ctx, t, []lbhttp.TransferCreateRequest{
			{
				DebitAccountID:  &debitID,
				CreditAccountID: &creditID,
				Amount:          &amount,
				Ledger:          ptr(uint32(testLedger)),
				Code:            ptr(uint16(1)),
				Flags:           lbhttp.TransferFlags{PostPendingTransfer: true, VoidPendingTransfer: true},
			},
		})
		if len(txRes.Created) != 0 {
			t.Fatalf("got %d created transfers, want 0", len(txRes.Created))
		}
		if len(txRes.Failed) != 1 {
			t.Fatalf("got %d failures, want 1", len(txRes.Failed))
		}
		if txRes.Failed[0].Key != "transfer_flags_are_mutually_exclusive" {
			t.Errorf("got failure key %q, want %q", txRes.Failed[0].Key, "transfer_flags_are_mutually_exclusive")
		}
	})
}

func TestTransferPendingLifecycle(t *testing.T) {
	ctx := context.Background()
	c := newClient(baseURL)

	accRes := c.createAccounts(ctx, t, []lbhttp.AccountCreateRequest{
		{Ledger: testLedger, Code: 1},
		{Ledger: testLedger, Code: 1},
	})
	if len(accRes.Created) != 2 {
		t.Fatalf("got %d created accounts, want 2 (failed: %+v)", len(accRes.Created), accRes.Failed)
	}
	debitID, creditID := accRes.Created[0].ID, accRes.Created[1].ID

	t.Run("a pending transfer reserves funds until it is posted", func(t *testing.T) {
		amount := "50"
		pendingRes := c.createTransfers(ctx, t, []lbhttp.TransferCreateRequest{
			{
				DebitAccountID:  &debitID,
				CreditAccountID: &creditID,
				Amount:          &amount,
				Ledger:          ptr(uint32(testLedger)),
				Code:            ptr(uint16(1)),
				Timeout:         ptr(uint32(60)),
				Flags:           lbhttp.TransferFlags{Pending: true},
			},
		})
		if len(pendingRes.Created) != 1 {
			t.Fatalf("got %d created transfers, want 1 (failed: %+v)", len(pendingRes.Created), pendingRes.Failed)
		}
		pending := pendingRes.Created[0]
		if !pending.Flags.Pending {
			t.Errorf("got flags %+v, want Pending set", pending.Flags)
		}

		accs := c.listAccounts(ctx, t, debitID, creditID)
		balances := make(map[string]lbhttp.Account, len(accs))
		for _, a := range accs {
			balances[a.ID] = a
		}
		if got := balances[debitID].DebitsPending; got != amount {
			t.Errorf("got debit account debits_pending %q, want %q", got, amount)
		}

		postRes := c.createTransfers(ctx, t, []lbhttp.TransferCreateRequest{
			{
				DebitAccountID:  &debitID,
				CreditAccountID: &creditID,
				PendingID:       &pending.ID,
				// TigerBeetle posts this amount against the pending
				// reservation; only AMOUNT_MAX means "the full pending
				// amount" here (unlike void_pending_transfer, where 0
				// does), so match the original amount explicitly.
				Amount: &amount,
				Ledger: ptr(uint32(testLedger)),
				Code:   ptr(uint16(1)),
				Flags:  lbhttp.TransferFlags{PostPendingTransfer: true},
			},
		})
		if len(postRes.Created) != 1 {
			t.Fatalf("got %d created transfers, want 1 (failed: %+v)", len(postRes.Created), postRes.Failed)
		}
		if !postRes.Created[0].Flags.PostPendingTransfer {
			t.Errorf("got flags %+v, want PostPendingTransfer set", postRes.Created[0].Flags)
		}

		accs = c.listAccounts(ctx, t, debitID, creditID)
		for _, a := range accs {
			balances[a.ID] = a
		}
		if got := balances[debitID].DebitsPending; got != "0" {
			t.Errorf("got debit account debits_pending %q, want %q", got, "0")
		}
		if got := balances[debitID].DebitsPosted; got != amount {
			t.Errorf("got debit account debits_posted %q, want %q", got, amount)
		}
	})

	t.Run("voiding a pending transfer without repeating the account IDs succeeds", func(t *testing.T) {
		accsBefore := c.listAccounts(ctx, t, debitID, creditID)
		balancesBefore := make(map[string]lbhttp.Account, len(accsBefore))
		for _, a := range accsBefore {
			balancesBefore[a.ID] = a
		}
		debitsPostedBefore := balancesBefore[debitID].DebitsPosted

		amount := "30"
		pendingRes := c.createTransfers(ctx, t, []lbhttp.TransferCreateRequest{
			{
				DebitAccountID:  &debitID,
				CreditAccountID: &creditID,
				Amount:          &amount,
				Ledger:          ptr(uint32(testLedger)),
				Code:            ptr(uint16(1)),
				Timeout:         ptr(uint32(60)),
				Flags:           lbhttp.TransferFlags{Pending: true},
			},
		})
		if len(pendingRes.Created) != 1 {
			t.Fatalf("got %d created transfers, want 1 (failed: %+v)", len(pendingRes.Created), pendingRes.Failed)
		}
		pending := pendingRes.Created[0]

		// debit_account_id/credit_account_id are intentionally omitted:
		// TigerBeetle inherits them from the referenced pending transfer.
		voidRes := c.createTransfers(ctx, t, []lbhttp.TransferCreateRequest{
			{
				PendingID: &pending.ID,
				Ledger:    ptr(uint32(testLedger)),
				Code:      ptr(uint16(1)),
				Flags:     lbhttp.TransferFlags{VoidPendingTransfer: true},
			},
		})
		if len(voidRes.Created) != 1 {
			t.Fatalf("got %d created transfers, want 1 (failed: %+v)", len(voidRes.Created), voidRes.Failed)
		}
		void := voidRes.Created[0]
		if !void.Flags.VoidPendingTransfer {
			t.Errorf("got flags %+v, want VoidPendingTransfer set", void.Flags)
		}
		// TigerBeetle echoes back what was submitted, not the resolved
		// accounts, so the created record still reports "0" here; the
		// account IDs are only resolved internally for the balance update,
		// which the assertions below verify actually happened.
		if void.DebitAccountID != "0" {
			t.Errorf("got void debit_account_id %q, want %q (as submitted)", void.DebitAccountID, "0")
		}
		if void.CreditAccountID != "0" {
			t.Errorf("got void credit_account_id %q, want %q (as submitted)", void.CreditAccountID, "0")
		}

		accs := c.listAccounts(ctx, t, debitID, creditID)
		balances := make(map[string]lbhttp.Account, len(accs))
		for _, a := range accs {
			balances[a.ID] = a
		}
		// Voiding releases the pending reservation without posting it, so
		// pending funds return to zero and posted debits stay unchanged.
		if got := balances[debitID].DebitsPending; got != "0" {
			t.Errorf("got debit account debits_pending %q, want %q", got, "0")
		}
		if got := balances[debitID].DebitsPosted; got != debitsPostedBefore {
			t.Errorf("got debit account debits_posted %q after void, want unchanged %q", got, debitsPostedBefore)
		}
	})
}

func TestTransferListByAccount(t *testing.T) {
	ctx := context.Background()
	c := newClient(baseURL)

	accRes := c.createAccounts(ctx, t, []lbhttp.AccountCreateRequest{
		{Ledger: testLedger, Code: 1},
		{Ledger: testLedger, Code: 1},
	})
	if len(accRes.Created) != 2 {
		t.Fatalf("got %d created accounts, want 2 (failed: %+v)", len(accRes.Created), accRes.Failed)
	}
	debitID, creditID := accRes.Created[0].ID, accRes.Created[1].ID

	amount1, amount2 := "10", "20"
	txRes := c.createTransfers(ctx, t, []lbhttp.TransferCreateRequest{
		{DebitAccountID: &debitID, CreditAccountID: &creditID, Amount: &amount1, Ledger: ptr(uint32(testLedger)), Code: ptr(uint16(1))},
		{DebitAccountID: &debitID, CreditAccountID: &creditID, Amount: &amount2, Ledger: ptr(uint32(testLedger)), Code: ptr(uint16(2))},
	})
	if len(txRes.Created) != 2 {
		t.Fatalf("got %d created transfers, want 2 (failed: %+v)", len(txRes.Created), txRes.Failed)
	}
	first, second := txRes.Created[0].ID, txRes.Created[1].ID

	t.Run("both sides are returned by default, oldest first", func(t *testing.T) {
		listed := c.listAccountTransfers(ctx, t, debitID, nil)
		if len(listed) != 2 {
			t.Fatalf("got %d transfers, want 2", len(listed))
		}
		if listed[0].ID != first || listed[1].ID != second {
			t.Errorf("got order [%s %s], want [%s %s]", listed[0].ID, listed[1].ID, first, second)
		}
	})

	t.Run("the credit side sees the same transfers", func(t *testing.T) {
		listed := c.listAccountTransfers(ctx, t, creditID, nil)
		if len(listed) != 2 {
			t.Fatalf("got %d transfers, want 2", len(listed))
		}
	})

	t.Run("reversed returns newest first", func(t *testing.T) {
		listed := c.listAccountTransfers(ctx, t, debitID, url.Values{"reversed": {"true"}})
		if len(listed) != 2 {
			t.Fatalf("got %d transfers, want 2", len(listed))
		}
		if listed[0].ID != second || listed[1].ID != first {
			t.Errorf("got order [%s %s], want [%s %s]", listed[0].ID, listed[1].ID, second, first)
		}
	})

	t.Run("credits only excludes an account's debits", func(t *testing.T) {
		listed := c.listAccountTransfers(ctx, t, debitID, url.Values{"credits": {"true"}})
		if len(listed) != 0 {
			t.Fatalf("got %d transfers, want 0", len(listed))
		}
	})

	t.Run("limit caps the result", func(t *testing.T) {
		listed := c.listAccountTransfers(ctx, t, debitID, url.Values{"limit": {"1"}})
		if len(listed) != 1 {
			t.Fatalf("got %d transfers, want 1", len(listed))
		}
	})

	t.Run("code filters to the matching transfer", func(t *testing.T) {
		listed := c.listAccountTransfers(ctx, t, debitID, url.Values{"code": {"2"}})
		if len(listed) != 1 {
			t.Fatalf("got %d transfers, want 1", len(listed))
		}
		if listed[0].ID != second {
			t.Errorf("got transfer %s, want %s", listed[0].ID, second)
		}
	})

	t.Run("a limit above TigerBeetle's batch cap is rejected", func(t *testing.T) {
		status, apiErr := c.listAccountTransfersErr(ctx, t, debitID, url.Values{"limit": {"100000"}})
		if status != http.StatusUnprocessableEntity {
			t.Errorf("got status %d, want %d", status, http.StatusUnprocessableEntity)
		}
		if apiErr.Key != "validation_error" {
			t.Errorf("got key %q, want %q", apiErr.Key, "validation_error")
		}
	})

	t.Run("a limit at TigerBeetle's batch cap is accepted", func(t *testing.T) {
		listed := c.listAccountTransfers(ctx, t, debitID, url.Values{"limit": {"8189"}})
		if len(listed) != 2 {
			t.Fatalf("got %d transfers, want 2", len(listed))
		}
	})

	t.Run("an unknown account returns an empty list, not an error", func(t *testing.T) {
		listed := c.listAccountTransfers(ctx, t, randomID(), nil)
		if len(listed) != 0 {
			t.Fatalf("got %d transfers, want 0", len(listed))
		}
	})

	t.Run("an inverted timestamp range returns an empty list, not an error", func(t *testing.T) {
		listed := c.listAccountTransfers(ctx, t, debitID, url.Values{
			"timestamp_min": {"10"},
			"timestamp_max": {"5"},
		})
		if len(listed) != 0 {
			t.Fatalf("got %d transfers, want 0", len(listed))
		}
	})

	t.Run("unknown query parameters are ignored", func(t *testing.T) {
		listed := c.listAccountTransfers(ctx, t, debitID, url.Values{"not_a_filter": {"x"}})
		if len(listed) != 2 {
			t.Fatalf("got %d transfers, want 2", len(listed))
		}
	})

	t.Run("a malformed query is rejected with a validation error", func(t *testing.T) {
		status, apiErr := c.listAccountTransfersErr(ctx, t, debitID, url.Values{
			"limit":    {"abc"},
			"reversed": {"perhaps"},
		})
		if status != http.StatusUnprocessableEntity {
			t.Errorf("got status %d, want %d", status, http.StatusUnprocessableEntity)
		}
		if apiErr.Key != "validation_error" {
			t.Errorf("got key %q, want %q", apiErr.Key, "validation_error")
		}
	})

	t.Run("a zero account id is rejected", func(t *testing.T) {
		status, apiErr := c.listAccountTransfersErr(ctx, t, "0", nil)
		if status != http.StatusUnprocessableEntity {
			t.Errorf("got status %d, want %d", status, http.StatusUnprocessableEntity)
		}
		if apiErr.Key != "validation_error" {
			t.Errorf("got key %q, want %q", apiErr.Key, "validation_error")
		}
	})
}

func TestTransferQuery(t *testing.T) {
	ctx := context.Background()
	c := newClient(baseURL)

	accRes := c.createAccounts(ctx, t, []lbhttp.AccountCreateRequest{
		{Ledger: testLedger, Code: 1},
		{Ledger: testLedger, Code: 1},
	})
	if len(accRes.Created) != 2 {
		t.Fatalf("got %d created accounts, want 2 (failed: %+v)", len(accRes.Created), accRes.Failed)
	}
	debitID, creditID := accRes.Created[0].ID, accRes.Created[1].ID

	// The e2e data directory survives between runs and other tests write to
	// the same ledger, so every transfer here carries a per-run random
	// user_data_128 that the queries filter on. Without it the assertions
	// would count transfers left behind by earlier runs.
	tag := randomID()
	amount1, amount2 := "10", "20"
	txRes := c.createTransfers(ctx, t, []lbhttp.TransferCreateRequest{
		{
			DebitAccountID: &debitID, CreditAccountID: &creditID, Amount: &amount1,
			UserData128: &tag, Ledger: ptr(uint32(testLedger)), Code: ptr(uint16(1)),
		},
		{
			DebitAccountID: &debitID, CreditAccountID: &creditID, Amount: &amount2,
			UserData128: &tag, Ledger: ptr(uint32(testLedger)), Code: ptr(uint16(2)),
		},
	})
	if len(txRes.Created) != 2 {
		t.Fatalf("got %d created transfers, want 2 (failed: %+v)", len(txRes.Created), txRes.Failed)
	}
	first, second := txRes.Created[0].ID, txRes.Created[1].ID

	t.Run("a user_data_128 filter returns the tagged transfers, oldest first", func(t *testing.T) {
		listed := c.queryTransfers(ctx, t, url.Values{"user_data_128": {tag}})
		if len(listed) != 2 {
			t.Fatalf("got %d transfers, want 2", len(listed))
		}
		if listed[0].ID != first || listed[1].ID != second {
			t.Errorf("got order [%s %s], want [%s %s]", listed[0].ID, listed[1].ID, first, second)
		}
	})

	t.Run("reversed returns newest first", func(t *testing.T) {
		listed := c.queryTransfers(ctx, t, url.Values{"user_data_128": {tag}, "reversed": {"true"}})
		if len(listed) != 2 {
			t.Fatalf("got %d transfers, want 2", len(listed))
		}
		if listed[0].ID != second || listed[1].ID != first {
			t.Errorf("got order [%s %s], want [%s %s]", listed[0].ID, listed[1].ID, second, first)
		}
	})

	t.Run("filters combine", func(t *testing.T) {
		listed := c.queryTransfers(ctx, t, url.Values{
			"user_data_128": {tag},
			"ledger":        {"1"},
			"code":          {"2"},
		})
		if len(listed) != 1 {
			t.Fatalf("got %d transfers, want 1", len(listed))
		}
		if listed[0].ID != second {
			t.Errorf("got transfer %s, want %s", listed[0].ID, second)
		}
	})

	t.Run("limit caps the result", func(t *testing.T) {
		listed := c.queryTransfers(ctx, t, url.Values{"user_data_128": {tag}, "limit": {"1"}})
		if len(listed) != 1 {
			t.Fatalf("got %d transfers, want 1", len(listed))
		}
	})

	t.Run("a filter matching nothing returns an empty list, not an error", func(t *testing.T) {
		listed := c.queryTransfers(ctx, t, url.Values{"user_data_128": {randomID()}})
		if len(listed) != 0 {
			t.Fatalf("got %d transfers, want 0", len(listed))
		}
	})

	t.Run("an unfiltered query is allowed and bounded by the limit", func(t *testing.T) {
		listed := c.queryTransfers(ctx, t, url.Values{"limit": {"3"}})
		if len(listed) == 0 {
			t.Fatal("got 0 transfers, want at least 1")
		}
		if len(listed) > 3 {
			t.Fatalf("got %d transfers, want at most 3", len(listed))
		}
	})

	t.Run("an inverted timestamp range returns an empty list, not an error", func(t *testing.T) {
		listed := c.queryTransfers(ctx, t, url.Values{
			"user_data_128": {tag},
			"timestamp_min": {"10"},
			"timestamp_max": {"5"},
		})
		if len(listed) != 0 {
			t.Fatalf("got %d transfers, want 0", len(listed))
		}
	})

	t.Run("unknown query parameters are ignored", func(t *testing.T) {
		listed := c.queryTransfers(ctx, t, url.Values{"user_data_128": {tag}, "not_a_filter": {"x"}})
		if len(listed) != 2 {
			t.Fatalf("got %d transfers, want 2", len(listed))
		}
	})

	t.Run("a limit at TigerBeetle's batch cap is accepted", func(t *testing.T) {
		listed := c.queryTransfers(ctx, t, url.Values{"user_data_128": {tag}, "limit": {"8189"}})
		if len(listed) != 2 {
			t.Fatalf("got %d transfers, want 2", len(listed))
		}
	})

	t.Run("a limit above TigerBeetle's batch cap is rejected", func(t *testing.T) {
		status, apiErr := c.queryTransfersErr(ctx, t, url.Values{"limit": {"100000"}})
		if status != http.StatusUnprocessableEntity {
			t.Errorf("got status %d, want %d", status, http.StatusUnprocessableEntity)
		}
		if apiErr.Key != "validation_error" {
			t.Errorf("got key %q, want %q", apiErr.Key, "validation_error")
		}
	})

	t.Run("a malformed query is rejected with a validation error", func(t *testing.T) {
		status, apiErr := c.queryTransfersErr(ctx, t, url.Values{
			"ledger":   {"abc"},
			"reversed": {"perhaps"},
		})
		if status != http.StatusUnprocessableEntity {
			t.Errorf("got status %d, want %d", status, http.StatusUnprocessableEntity)
		}
		if apiErr.Key != "validation_error" {
			t.Errorf("got key %q, want %q", apiErr.Key, "validation_error")
		}
	})
}

func TestTransferBatchCreateAndList(t *testing.T) {
	ctx := context.Background()
	c := newClient(baseURL)

	accRes := c.createAccounts(ctx, t, []lbhttp.AccountCreateRequest{
		{Ledger: testLedger, Code: 1},
		{Ledger: testLedger, Code: 1},
		{Ledger: testLedger, Code: 1},
		{Ledger: testLedger, Code: 1},
	})
	if len(accRes.Created) != 4 {
		t.Fatalf("got %d created accounts, want 4 (failed: %+v)", len(accRes.Created), accRes.Failed)
	}
	debit1, credit1 := accRes.Created[0].ID, accRes.Created[1].ID
	debit2, credit2 := accRes.Created[2].ID, accRes.Created[3].ID
	amount1, amount2 := "10", "20"

	txRes := c.createTransfers(ctx, t, []lbhttp.TransferCreateRequest{
		{DebitAccountID: &debit1, CreditAccountID: &credit1, Amount: &amount1, Ledger: ptr(uint32(testLedger)), Code: ptr(uint16(1))},
		{DebitAccountID: &debit2, CreditAccountID: &credit2, Amount: &amount2, Ledger: ptr(uint32(testLedger)), Code: ptr(uint16(1))},
	})
	if len(txRes.Created) != 2 {
		t.Fatalf("got %d created transfers, want 2 (failed: %+v)", len(txRes.Created), txRes.Failed)
	}

	listed := c.listTransfers(ctx, t, txRes.Created[0].ID, txRes.Created[1].ID)
	if len(listed) != 2 {
		t.Fatalf("got %d listed transfers, want 2", len(listed))
	}
}

func TestTransferChunkedCreate(t *testing.T) {
	ctx := context.Background()
	c := newClient(baseURL)

	accRes := c.createAccounts(ctx, t, []lbhttp.AccountCreateRequest{
		{Ledger: testLedger, Code: 1},
		{Ledger: testLedger, Code: 1},
	})
	if len(accRes.Created) != 2 {
		t.Fatalf("got %d created accounts, want 2 (failed: %+v)", len(accRes.Created), accRes.Failed)
	}
	debitID, creditID := accRes.Created[0].ID, accRes.Created[1].ID

	// More transfers than TigerBeetle takes in one batch, so the server has
	// to split the request. The linked chain straddles where that split
	// would otherwise fall: TigerBeetle only honors a chain within a single
	// batch and rejects one left open at a batch's end, so the whole chain
	// has to move into the second batch for every transfer here to succeed.
	const n = maxBatchSize + 11
	const chainStart, chainEnd = maxBatchSize - 4, maxBatchSize + 1

	amount := "1"
	reqs := make([]lbhttp.TransferCreateRequest, n)
	for i := range reqs {
		reqs[i] = lbhttp.TransferCreateRequest{
			DebitAccountID:  &debitID,
			CreditAccountID: &creditID,
			Amount:          &amount,
			UserData64:      ptr(uint64(i)),
			Ledger:          ptr(uint32(testLedger)),
			Code:            ptr(uint16(1)),
		}
		if i >= chainStart && i < chainEnd-1 {
			reqs[i].Flags = lbhttp.TransferFlags{Linked: true}
		}
	}

	txRes := c.createTransfers(ctx, t, reqs)
	if len(txRes.Failed) != 0 {
		t.Fatalf("got %d failed transfers, want 0 (first: %+v)", len(txRes.Failed), txRes.Failed[0])
	}
	if len(txRes.Created) != n {
		t.Fatalf("got %d created transfers, want %d", len(txRes.Created), n)
	}

	sample := []int{0, chainStart - 1, chainStart, chainEnd - 1, n - 1}

	t.Run("created transfers keep the request's order across the split", func(t *testing.T) {
		for _, i := range sample {
			got := txRes.Created[i]
			if got.UserData64 != uint64(i) {
				t.Errorf("got user_data_64 %d at index %d, want %d", got.UserData64, i, uint64(i))
			}
			want := i >= chainStart && i < chainEnd-1
			if got.Flags.Linked != want {
				t.Errorf("got linked %t at index %d, want %t", got.Flags.Linked, i, want)
			}
		}
	})

	t.Run("every created transfer has a distinct id", func(t *testing.T) {
		ids := make(map[string]bool, n)
		for _, tr := range txRes.Created {
			if tr.ID == "0" {
				t.Fatalf("got a zero id at user_data_64 %d", tr.UserData64)
			}
			if ids[tr.ID] {
				t.Fatalf("got duplicate id %q", tr.ID)
			}
			ids[tr.ID] = true
		}
	})

	t.Run("transfers from either side of the split can be listed", func(t *testing.T) {
		ids := make([]string, 0, len(sample))
		for _, i := range sample {
			ids = append(ids, txRes.Created[i].ID)
		}

		listed := c.listTransfers(ctx, t, ids...)
		if len(listed) != len(sample) {
			t.Fatalf("got %d listed transfers, want %d", len(listed), len(sample))
		}

		byID := make(map[string]lbhttp.Transfer, len(listed))
		for _, tr := range listed {
			byID[tr.ID] = tr
		}
		for _, i := range sample {
			got, ok := byID[txRes.Created[i].ID]
			if !ok {
				t.Errorf("listed transfers missing index %d (id %q)", i, txRes.Created[i].ID)
				continue
			}
			if got.UserData64 != uint64(i) {
				t.Errorf("got listed user_data_64 %d at index %d, want %d", got.UserData64, i, uint64(i))
			}
			if got.Amount != amount {
				t.Errorf("got listed amount %q at index %d, want %q", got.Amount, i, amount)
			}
		}
	})

	t.Run("both accounts' balances account for every transfer", func(t *testing.T) {
		accs := c.listAccounts(ctx, t, debitID, creditID)
		if len(accs) != 2 {
			t.Fatalf("got %d listed accounts, want 2", len(accs))
		}

		balances := make(map[string]lbhttp.Account, len(accs))
		for _, a := range accs {
			balances[a.ID] = a
		}
		// The accounts are this test's own, so every transfer of amount 1
		// that actually reached TigerBeetle, in either batch, is counted here.
		want := strconv.Itoa(n)
		if got := balances[debitID].DebitsPosted; got != want {
			t.Errorf("got debit account debits_posted %q, want %q", got, want)
		}
		if got := balances[creditID].CreditsPosted; got != want {
			t.Errorf("got credit account credits_posted %q, want %q", got, want)
		}
	})
}

func TestTransferCallerSuppliedID(t *testing.T) {
	ctx := context.Background()
	c := newClient(baseURL)

	accRes := c.createAccounts(ctx, t, []lbhttp.AccountCreateRequest{
		{Ledger: testLedger, Code: 1},
		{Ledger: testLedger, Code: 1},
	})
	if len(accRes.Created) != 2 {
		t.Fatalf("got %d created accounts, want 2 (failed: %+v)", len(accRes.Created), accRes.Failed)
	}
	debitID, creditID := accRes.Created[0].ID, accRes.Created[1].ID

	newTransfer := func(id *string, amount string) lbhttp.TransferCreateRequest {
		return lbhttp.TransferCreateRequest{
			ID:              id,
			DebitAccountID:  &debitID,
			CreditAccountID: &creditID,
			Amount:          &amount,
			Ledger:          ptr(uint32(testLedger)),
			Code:            ptr(uint16(1)),
		}
	}

	t.Run("resubmitting the identical request moves the money only once", func(t *testing.T) {
		id := randomID()
		req := []lbhttp.TransferCreateRequest{newTransfer(&id, "100")}

		first := c.createTransfers(ctx, t, req)
		if len(first.Created) != 1 {
			t.Fatalf("got %d created transfers, want 1 (failed: %+v)", len(first.Created), first.Failed)
		}
		if first.Created[0].ID != id {
			t.Errorf("got id %q, want the supplied %q", first.Created[0].ID, id)
		}
		if len(first.Existing) != 0 {
			t.Errorf("got %d existing entries on a first create, want 0", len(first.Existing))
		}

		before := c.listAccounts(ctx, t, debitID)
		if len(before) != 1 {
			t.Fatalf("got %d accounts, want 1", len(before))
		}

		second := c.createTransfers(ctx, t, req)
		if len(second.Failed) != 0 {
			t.Fatalf("got failures on a retry, want none: %+v", second.Failed)
		}
		if len(second.Created) != 1 {
			t.Fatalf("got %d created transfers on a retry, want 1", len(second.Created))
		}
		if len(second.Existing) != 1 {
			t.Fatalf("got %d existing entries on a retry, want 1", len(second.Existing))
		}
		if second.Existing[0].Index != 0 || second.Existing[0].CreatedIndex != 0 {
			t.Errorf("got existing %+v, want {Index:0 CreatedIndex:0}", second.Existing[0])
		}
		if second.Created[0].Timestamp != first.Created[0].Timestamp {
			t.Errorf(
				"got timestamp %q on a retry, want the original %q",
				second.Created[0].Timestamp, first.Created[0].Timestamp,
			)
		}

		listed := c.listTransfers(ctx, t, id)
		if len(listed) != 1 {
			t.Fatalf("got %d transfers with id %q, want exactly 1", len(listed), id)
		}
		after := c.listAccounts(ctx, t, debitID)
		if len(after) != 1 {
			t.Fatalf("got %d accounts, want 1", len(after))
		}
		if after[0].DebitsPosted != before[0].DebitsPosted {
			t.Errorf(
				"debits_posted moved from %q to %q on a retry, want it unchanged",
				before[0].DebitsPosted, after[0].DebitsPosted,
			)
		}
	})

	t.Run("reusing an id with a different amount is a failure, not a retry", func(t *testing.T) {
		id := randomID()
		if res := c.createTransfers(ctx, t, []lbhttp.TransferCreateRequest{
			newTransfer(&id, "10"),
		}); len(res.Created) != 1 {
			t.Fatalf("got %d created transfers, want 1 (failed: %+v)", len(res.Created), res.Failed)
		}

		res := c.createTransfers(ctx, t, []lbhttp.TransferCreateRequest{
			newTransfer(&id, "11"),
		})
		if len(res.Created) != 0 {
			t.Errorf("got %d created transfers for a conflicting id, want 0", len(res.Created))
		}
		if len(res.Existing) != 0 {
			t.Errorf("got %d existing entries for a conflicting id, want 0", len(res.Existing))
		}
		if len(res.Failed) != 1 {
			t.Fatalf("got %d failures for a conflicting id, want 1", len(res.Failed))
		}
		if res.Failed[0].Key != "transfer_exists" {
			t.Errorf("got key %q, want %q", res.Failed[0].Key, "transfer_exists")
		}
	})

	t.Run("a batch mixes caller-supplied, omitted and already-existing ids", func(t *testing.T) {
		retried := randomID()
		if res := c.createTransfers(ctx, t, []lbhttp.TransferCreateRequest{
			newTransfer(&retried, "5"),
		}); len(res.Created) != 1 {
			t.Fatalf("got %d created transfers, want 1 (failed: %+v)", len(res.Created), res.Failed)
		}

		fresh := randomID()
		res := c.createTransfers(ctx, t, []lbhttp.TransferCreateRequest{
			newTransfer(&fresh, "5"),   // index 0: new, caller's id
			newTransfer(nil, "5"),      // index 1: new, server's id
			newTransfer(&retried, "5"), // index 2: already there
		})
		if len(res.Failed) != 0 {
			t.Fatalf("got failures, want none: %+v", res.Failed)
		}
		if len(res.Created) != 3 {
			t.Fatalf("got %d created transfers, want 3", len(res.Created))
		}
		if res.Created[0].ID != fresh {
			t.Errorf("got id %q at index 0, want the supplied %q", res.Created[0].ID, fresh)
		}
		if res.Created[1].ID == "" || res.Created[1].ID == fresh || res.Created[1].ID == retried {
			t.Errorf("got id %q at index 1, want a distinct server-generated one", res.Created[1].ID)
		}
		if res.Created[2].ID != retried {
			t.Errorf("got id %q at index 2, want the supplied %q", res.Created[2].ID, retried)
		}
		if len(res.Existing) != 1 {
			t.Fatalf("got %d existing entries, want 1: %+v", len(res.Existing), res.Existing)
		}
		if res.Existing[0].Index != 2 || res.Existing[0].CreatedIndex != 2 {
			t.Errorf("got existing %+v, want {Index:2 CreatedIndex:2}", res.Existing[0])
		}
	})

	t.Run("a zero id is rejected by the ledger, per item", func(t *testing.T) {
		zero := "0"
		res := c.createTransfers(ctx, t, []lbhttp.TransferCreateRequest{
			newTransfer(&zero, "1"),
			newTransfer(nil, "1"),
		})
		if len(res.Created) != 1 {
			t.Fatalf("got %d created transfers, want 1 (failed: %+v)", len(res.Created), res.Failed)
		}
		if len(res.Failed) != 1 {
			t.Fatalf("got %d failures, want 1", len(res.Failed))
		}
		if res.Failed[0].Index != 0 {
			t.Errorf("got failure index %d, want 0", res.Failed[0].Index)
		}
		if res.Failed[0].Key != "transfer_id_must_not_be_zero" {
			t.Errorf("got key %q, want %q", res.Failed[0].Key, "transfer_id_must_not_be_zero")
		}
	})

	t.Run("a malformed id is rejected as a validation error", func(t *testing.T) {
		status, body := c.do(ctx, t, http.MethodPost, "/transfer", []map[string]any{
			{"id": "not a number", "ledger": testLedger, "code": 1},
		})
		if status != http.StatusUnprocessableEntity {
			t.Fatalf("got status %d, want %d (body: %s)", status, http.StatusUnprocessableEntity, body)
		}
	})
}
