//go:build e2e

package e2e

import (
	"context"
	"net/http"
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
