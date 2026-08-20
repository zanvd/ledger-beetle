//go:build e2e

package e2e

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"testing"

	lbhttp "ledger-beetle/http"
)

const testLedger = 1

func TestAccountCreateAndList(t *testing.T) {
	ctx := context.Background()
	c := newClient(baseURL)

	t.Run("accounts are created and can be listed by id", func(t *testing.T) {
		res := c.createAccounts(ctx, t, []lbhttp.CreateAccountReq{
			{Ledger: testLedger, Code: 1},
			{Ledger: testLedger, Code: 2},
		})
		if len(res.Created) != 2 {
			t.Fatalf("got %d created accounts, want 2 (failed: %+v)", len(res.Created), res.Failed)
		}

		ids := []string{res.Created[0].ID, res.Created[1].ID}
		listed := c.listAccounts(ctx, t, ids...)
		if len(listed) != 2 {
			t.Fatalf("got %d listed accounts, want 2", len(listed))
		}

		got := map[string]bool{listed[0].ID: true, listed[1].ID: true}
		for _, id := range ids {
			if !got[id] {
				t.Errorf("listed accounts missing id %q", id)
			}
		}
	})

	t.Run("an invalid create request is rejected", func(t *testing.T) {
		status, body := c.do(ctx, t, http.MethodPost, "/account", []map[string]any{
			{"ledger": testLedger, "code": 1, "user_data_128": "not a number"},
		})
		if status != http.StatusUnprocessableEntity {
			t.Fatalf("got status %d, want %d (body: %s)", status, http.StatusUnprocessableEntity, body)
		}
	})

	t.Run("listing without an id is rejected", func(t *testing.T) {
		status, body := c.do(ctx, t, http.MethodGet, "/account", nil)
		if status != http.StatusBadRequest {
			t.Errorf("got status %d, want %d (body: %s)", status, http.StatusBadRequest, body)
		}
	})

	t.Run("an account with a zero ledger is rejected by TigerBeetle", func(t *testing.T) {
		res := c.createAccounts(ctx, t, []lbhttp.CreateAccountReq{
			{Ledger: 0, Code: 1},
		})
		if len(res.Created) != 0 {
			t.Fatalf("got %d created accounts, want 0", len(res.Created))
		}
		if len(res.Failed) != 1 {
			t.Fatalf("got %d failures, want 1", len(res.Failed))
		}
		if res.Failed[0].Key != "account_ledger_must_not_be_zero" {
			t.Errorf("got failure key %q, want %q", res.Failed[0].Key, "account_ledger_must_not_be_zero")
		}
	})

	t.Run("listing tolerates ids that don't exist", func(t *testing.T) {
		res := c.createAccounts(ctx, t, []lbhttp.CreateAccountReq{{Ledger: testLedger, Code: 1}})
		if len(res.Created) != 1 {
			t.Fatalf("got %d created accounts, want 1 (failed: %+v)", len(res.Created), res.Failed)
		}

		listed := c.listAccounts(ctx, t, res.Created[0].ID, randomID())
		if len(listed) != 1 {
			t.Fatalf("got %d listed accounts, want 1", len(listed))
		}
		if listed[0].ID != res.Created[0].ID {
			t.Errorf("got listed account id %q, want %q", listed[0].ID, res.Created[0].ID)
		}
	})

	t.Run("account flags round-trip through create and list", func(t *testing.T) {
		res := c.createAccounts(ctx, t, []lbhttp.CreateAccountReq{
			{
				Ledger: testLedger,
				Code:   1,
				Flags:  lbhttp.AccountFlags{DebitsMustNotExceedCredits: true, History: true},
			},
		})
		if len(res.Created) != 1 {
			t.Fatalf("got %d created accounts, want 1 (failed: %+v)", len(res.Created), res.Failed)
		}
		want := lbhttp.AccountFlags{DebitsMustNotExceedCredits: true, History: true}
		if res.Created[0].Flags != want {
			t.Errorf("got created flags %+v, want %+v", res.Created[0].Flags, want)
		}

		listed := c.listAccounts(ctx, t, res.Created[0].ID)
		if len(listed) != 1 {
			t.Fatalf("got %d listed accounts, want 1", len(listed))
		}
		if listed[0].Flags != want {
			t.Errorf("got listed flags %+v, want %+v", listed[0].Flags, want)
		}
	})

	t.Run("a history account's balances reflect each transfer", func(t *testing.T) {
		res := c.createAccounts(ctx, t, []lbhttp.CreateAccountReq{
			{Ledger: testLedger, Code: 1, Flags: lbhttp.AccountFlags{History: true}},
			{Ledger: testLedger, Code: 1},
		})
		if len(res.Created) != 2 {
			t.Fatalf("got %d created accounts, want 2 (failed: %+v)", len(res.Created), res.Failed)
		}
		historyID, otherID := res.Created[0].ID, res.Created[1].ID

		amount := "100"
		txRes := c.createTransfers(ctx, t, []lbhttp.CreateTransferRequest{
			{
				DebitAccountID:  &historyID,
				CreditAccountID: &otherID,
				Amount:          &amount,
				Ledger:          ptr(uint32(testLedger)),
				Code:            ptr(uint16(1)),
			},
		})
		if len(txRes.Created) != 1 {
			t.Fatalf("got %d created transfers, want 1 (failed: %+v)", len(txRes.Created), txRes.Failed)
		}

		balances := c.getAccountBalances(ctx, t, historyID, "")
		if len(balances) != 1 {
			t.Fatalf("got %d balances, want 1", len(balances))
		}
		// Each snapshot is taken after its transfer executed, so the timestamps line up exactly.
		if balances[0].Timestamp != txRes.Created[0].Timestamp {
			t.Errorf("got balance timestamp %d, want %d", balances[0].Timestamp, txRes.Created[0].Timestamp)
		}
		if balances[0].DebitsPosted != amount {
			t.Errorf("got debits_posted %q, want %q", balances[0].DebitsPosted, amount)
		}
		if balances[0].CreditsPosted != "0" {
			t.Errorf("got credits_posted %q, want %q", balances[0].CreditsPosted, "0")
		}

		t.Run("the credits filter excludes a debit-only transfer", func(t *testing.T) {
			got := c.getAccountBalances(ctx, t, historyID, "debits=false&credits=true")
			if len(got) != 0 {
				t.Errorf("got %d balances, want 0", len(got))
			}
		})

		t.Run("an account without the history flag has no balances", func(t *testing.T) {
			got := c.getAccountBalances(ctx, t, otherID, "")
			if len(got) != 0 {
				t.Errorf("got %d balances, want 0", len(got))
			}
		})

		t.Run("an id that doesn't exist has no balances", func(t *testing.T) {
			got := c.getAccountBalances(ctx, t, randomID(), "")
			if len(got) != 0 {
				t.Errorf("got %d balances, want 0", len(got))
			}
		})

		t.Run("a limit at the ledger maximum is accepted", func(t *testing.T) {
			got := c.getAccountBalances(ctx, t, historyID, "limit=8189")
			if len(got) != 1 {
				t.Errorf("got %d balances, want 1", len(got))
			}
		})

		t.Run("a limit above the ledger maximum is rejected", func(t *testing.T) {
			status, body := c.do(ctx, t, http.MethodGet, "/account/"+historyID+"/balance?limit=100000", nil)
			if status != http.StatusUnprocessableEntity {
				t.Errorf("got status %d, want %d (body: %s)", status, http.StatusUnprocessableEntity, body)
			}
		})

		t.Run("an invalid filter is rejected", func(t *testing.T) {
			status, body := c.do(ctx, t, http.MethodGet, "/account/"+historyID+"/balance?code=70000", nil)
			if status != http.StatusUnprocessableEntity {
				t.Errorf("got status %d, want %d (body: %s)", status, http.StatusUnprocessableEntity, body)
			}
		})

		t.Run("a zero id is rejected", func(t *testing.T) {
			status, body := c.do(ctx, t, http.MethodGet, "/account/0/balance", nil)
			if status != http.StatusUnprocessableEntity {
				t.Errorf("got status %d, want %d (body: %s)", status, http.StatusUnprocessableEntity, body)
			}
		})
	})

	t.Run("mutually exclusive flags are rejected by TigerBeetle", func(t *testing.T) {
		res := c.createAccounts(ctx, t, []lbhttp.CreateAccountReq{
			{
				Ledger: testLedger,
				Code:   1,
				Flags:  lbhttp.AccountFlags{DebitsMustNotExceedCredits: true, CreditsMustNotExceedDebits: true},
			},
		})
		if len(res.Created) != 0 {
			t.Fatalf("got %d created accounts, want 0", len(res.Created))
		}
		if len(res.Failed) != 1 {
			t.Fatalf("got %d failures, want 1", len(res.Failed))
		}
		if res.Failed[0].Key != "account_flags_are_mutually_exclusive" {
			t.Errorf("got failure key %q, want %q", res.Failed[0].Key, "account_flags_are_mutually_exclusive")
		}
	})
}

func TestAccountQuery(t *testing.T) {
	ctx := context.Background()
	c := newClient(baseURL)

	// A ledger of its own keeps these assertions independent of accounts
	// other tests in this package create.
	const queryLedger = 7000
	const queryCode = 77

	res := c.createAccounts(ctx, t, []lbhttp.CreateAccountReq{
		{Ledger: queryLedger, Code: queryCode, UserData64: ptr(uint64(11))},
		{Ledger: queryLedger, Code: queryCode, UserData64: ptr(uint64(22))},
	})
	if len(res.Created) != 2 {
		t.Fatalf("got %d created accounts, want 2 (failed: %+v)", len(res.Created), res.Failed)
	}
	first, second := res.Created[0], res.Created[1]

	t.Run("accounts are returned in commit order with their timestamps", func(t *testing.T) {
		got := c.queryAccounts(ctx, t, url.Values{
			"ledger": {strconv.Itoa(queryLedger)},
			"code":   {strconv.Itoa(queryCode)},
		})
		if len(got) != 2 {
			t.Fatalf("got %d accounts, want 2", len(got))
		}
		if got[0].ID != first.ID || got[1].ID != second.ID {
			t.Errorf("got ids %q, %q, want %q, %q", got[0].ID, got[1].ID, first.ID, second.ID)
		}
		if got[0].Timestamp == 0 || got[1].Timestamp == 0 {
			t.Fatalf("expected non-zero timestamps, got %d and %d", got[0].Timestamp, got[1].Timestamp)
		}
		if got[0].Timestamp >= got[1].Timestamp {
			t.Errorf("expected ascending timestamps, got %d then %d", got[0].Timestamp, got[1].Timestamp)
		}
	})

	t.Run("reversed flips the order", func(t *testing.T) {
		got := c.queryAccounts(ctx, t, url.Values{
			"ledger":   {strconv.Itoa(queryLedger)},
			"reversed": {"true"},
		})
		if len(got) != 2 {
			t.Fatalf("got %d accounts, want 2", len(got))
		}
		if got[0].ID != second.ID {
			t.Errorf("got first id %q, want %q", got[0].ID, second.ID)
		}
	})

	t.Run("a user_data_64 filter narrows the result", func(t *testing.T) {
		got := c.queryAccounts(ctx, t, url.Values{
			"ledger":       {strconv.Itoa(queryLedger)},
			"user_data_64": {"11"},
		})
		if len(got) != 1 {
			t.Fatalf("got %d accounts, want 1", len(got))
		}
		if got[0].ID != first.ID {
			t.Errorf("got id %q, want %q", got[0].ID, first.ID)
		}
	})

	t.Run("limit bounds the result and timestamp_min pages past it", func(t *testing.T) {
		page := c.queryAccounts(ctx, t, url.Values{
			"ledger": {strconv.Itoa(queryLedger)},
			"limit":  {"1"},
		})
		if len(page) != 1 {
			t.Fatalf("got %d accounts, want 1", len(page))
		}

		next := c.queryAccounts(ctx, t, url.Values{
			"ledger":        {strconv.Itoa(queryLedger)},
			"timestamp_min": {strconv.FormatUint(page[0].Timestamp+1, 10)},
		})
		if len(next) != 1 {
			t.Fatalf("got %d accounts on the second page, want 1", len(next))
		}
		if next[0].ID == page[0].ID {
			t.Errorf("second page repeated id %q", next[0].ID)
		}
	})

	t.Run("a ledger that matches nothing returns an empty list", func(t *testing.T) {
		got := c.queryAccounts(ctx, t, url.Values{"ledger": {"6999"}})
		if len(got) != 0 {
			t.Errorf("got %d accounts, want 0", len(got))
		}
	})

	t.Run("an empty query is allowed and bounded by the default limit", func(t *testing.T) {
		got := c.queryAccounts(ctx, t, nil)
		if len(got) == 0 {
			t.Error("got 0 accounts, want at least the ones created here")
		}
		if len(got) > 100 {
			t.Errorf("got %d accounts, want at most the default limit of 100", len(got))
		}
	})

	t.Run("a limit above the ledger maximum is rejected", func(t *testing.T) {
		status, apiErr := c.queryAccountsErr(ctx, t, url.Values{"limit": {"100000"}})
		if status != http.StatusUnprocessableEntity {
			t.Errorf("got status %d, want %d", status, http.StatusUnprocessableEntity)
		}
		if apiErr.Key != "validation_error" {
			t.Errorf("got key %q, want %q", apiErr.Key, "validation_error")
		}
	})

	t.Run("an invalid filter is rejected", func(t *testing.T) {
		status, apiErr := c.queryAccountsErr(ctx, t, url.Values{"code": {"70000"}})
		if status != http.StatusUnprocessableEntity {
			t.Errorf("got status %d, want %d", status, http.StatusUnprocessableEntity)
		}
		if apiErr.Key != "validation_error" {
			t.Errorf("got key %q, want %q", apiErr.Key, "validation_error")
		}
	})
}
