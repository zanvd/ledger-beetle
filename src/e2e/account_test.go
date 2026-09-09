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

const testLedger = 1

// maxBatchSize is how many events TigerBeetle handles in one batch. A create
// request larger than this is split into several by the server, transparently
// to the caller.
const maxBatchSize = 8189

func TestAccountCreateAndList(t *testing.T) {
	ctx := context.Background()
	c := newClient(baseURL)

	t.Run("accounts are created and can be listed by id", func(t *testing.T) {
		res := c.createAccounts(ctx, t, []lbhttp.AccountCreateRequest{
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
		res := c.createAccounts(ctx, t, []lbhttp.AccountCreateRequest{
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
		res := c.createAccounts(ctx, t, []lbhttp.AccountCreateRequest{{Ledger: testLedger, Code: 1}})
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
		res := c.createAccounts(ctx, t, []lbhttp.AccountCreateRequest{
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
		res := c.createAccounts(ctx, t, []lbhttp.AccountCreateRequest{
			{Ledger: testLedger, Code: 1, Flags: lbhttp.AccountFlags{History: true}},
			{Ledger: testLedger, Code: 1},
		})
		if len(res.Created) != 2 {
			t.Fatalf("got %d created accounts, want 2 (failed: %+v)", len(res.Created), res.Failed)
		}
		historyID, otherID := res.Created[0].ID, res.Created[1].ID

		amount := "100"
		txRes := c.createTransfers(ctx, t, []lbhttp.TransferCreateRequest{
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
			t.Errorf("got balance timestamp %q, want %q", balances[0].Timestamp, txRes.Created[0].Timestamp)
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
		res := c.createAccounts(ctx, t, []lbhttp.AccountCreateRequest{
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

func TestAccountChunkedCreate(t *testing.T) {
	ctx := context.Background()
	c := newClient(baseURL)

	// More accounts than TigerBeetle takes in one batch, so the server has
	// to split the request. The linked chain straddles where that split
	// would otherwise fall: TigerBeetle only honors a chain within a single
	// batch and rejects one left open at a batch's end, so the whole chain
	// has to move into the second batch for every account here to succeed.
	const n = maxBatchSize + 11
	const chainStart, chainEnd = maxBatchSize - 4, maxBatchSize + 1

	// The e2e data directory survives between runs, so a per-run tag keeps
	// these accounts apart from the ones earlier runs left behind.
	tag := randomID()
	reqs := make([]lbhttp.AccountCreateRequest, n)
	for i := range reqs {
		reqs[i] = lbhttp.AccountCreateRequest{
			Ledger:      testLedger,
			Code:        1,
			UserData128: &tag,
			UserData64:  ptr(uint64(i)),
		}
		if i >= chainStart && i < chainEnd-1 {
			reqs[i].Flags = lbhttp.AccountFlags{Linked: true}
		}
	}

	res := c.createAccounts(ctx, t, reqs)
	if len(res.Failed) != 0 {
		t.Fatalf("got %d failed accounts, want 0 (first: %+v)", len(res.Failed), res.Failed[0])
	}
	if len(res.Created) != n {
		t.Fatalf("got %d created accounts, want %d", len(res.Created), n)
	}

	sample := []int{0, chainStart - 1, chainStart, chainEnd - 1, n - 1}

	t.Run("created accounts keep the request's order across the split", func(t *testing.T) {
		for _, i := range sample {
			got := res.Created[i]
			if got.UserData64 != uint64(i) {
				t.Errorf("got user_data_64 %d at index %d, want %d", got.UserData64, i, uint64(i))
			}
			want := i >= chainStart && i < chainEnd-1
			if got.Flags.Linked != want {
				t.Errorf("got linked %t at index %d, want %t", got.Flags.Linked, i, want)
			}
		}
	})

	t.Run("every created account has a distinct id", func(t *testing.T) {
		ids := make(map[string]bool, n)
		for _, a := range res.Created {
			if a.ID == "0" {
				t.Fatalf("got a zero id at user_data_64 %d", a.UserData64)
			}
			if ids[a.ID] {
				t.Fatalf("got duplicate id %q", a.ID)
			}
			ids[a.ID] = true
		}
	})

	t.Run("accounts from either side of the split can be listed", func(t *testing.T) {
		ids := make([]string, 0, len(sample))
		for _, i := range sample {
			ids = append(ids, res.Created[i].ID)
		}

		listed := c.listAccounts(ctx, t, ids...)
		if len(listed) != len(sample) {
			t.Fatalf("got %d listed accounts, want %d", len(listed), len(sample))
		}

		byID := make(map[string]lbhttp.Account, len(listed))
		for _, a := range listed {
			byID[a.ID] = a
		}
		for _, i := range sample {
			got, ok := byID[res.Created[i].ID]
			if !ok {
				t.Errorf("listed accounts missing index %d (id %q)", i, res.Created[i].ID)
				continue
			}
			if got.UserData64 != uint64(i) {
				t.Errorf("got listed user_data_64 %d at index %d, want %d", got.UserData64, i, uint64(i))
			}
			if got.UserData128 != tag {
				t.Errorf("got listed user_data_128 %q at index %d, want %q", got.UserData128, i, tag)
			}
		}
	})
}

func TestAccountQuery(t *testing.T) {
	ctx := context.Background()
	c := newClient(baseURL)

	// A ledger of its own keeps these assertions independent of accounts
	// other tests in this package create. The e2e data directory survives
	// between runs, though, so a per-run tag keeps this ledger's own
	// accounts apart from what earlier runs left behind on it.
	const queryLedger = 7000
	const queryCode = 77
	tag := randomID()

	res := c.createAccounts(ctx, t, []lbhttp.AccountCreateRequest{
		{Ledger: queryLedger, Code: queryCode, UserData64: ptr(uint64(11)), UserData128: &tag},
		{Ledger: queryLedger, Code: queryCode, UserData64: ptr(uint64(22)), UserData128: &tag},
	})
	if len(res.Created) != 2 {
		t.Fatalf("got %d created accounts, want 2 (failed: %+v)", len(res.Created), res.Failed)
	}
	first, second := res.Created[0], res.Created[1]

	t.Run("accounts are returned in commit order with their timestamps", func(t *testing.T) {
		got := c.queryAccounts(ctx, t, url.Values{
			"ledger":        {strconv.Itoa(queryLedger)},
			"code":          {strconv.Itoa(queryCode)},
			"user_data_128": {tag},
		})
		if len(got) != 2 {
			t.Fatalf("got %d accounts, want 2", len(got))
		}
		if got[0].ID != first.ID || got[1].ID != second.ID {
			t.Errorf("got ids %q, %q, want %q, %q", got[0].ID, got[1].ID, first.ID, second.ID)
		}
		firstTS, secondTS := parseTimestamp(t, got[0].Timestamp), parseTimestamp(t, got[1].Timestamp)
		if firstTS == 0 || secondTS == 0 {
			t.Fatalf("expected non-zero timestamps, got %d and %d", firstTS, secondTS)
		}
		if firstTS >= secondTS {
			t.Errorf("expected ascending timestamps, got %d then %d", firstTS, secondTS)
		}
	})

	t.Run("reversed flips the order", func(t *testing.T) {
		got := c.queryAccounts(ctx, t, url.Values{
			"ledger":        {strconv.Itoa(queryLedger)},
			"user_data_128": {tag},
			"reversed":      {"true"},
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
			"ledger":        {strconv.Itoa(queryLedger)},
			"user_data_128": {tag},
			"user_data_64":  {"11"},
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
			"ledger":        {strconv.Itoa(queryLedger)},
			"user_data_128": {tag},
			"limit":         {"1"},
		})
		if len(page) != 1 {
			t.Fatalf("got %d accounts, want 1", len(page))
		}

		next := c.queryAccounts(ctx, t, url.Values{
			"ledger":        {strconv.Itoa(queryLedger)},
			"user_data_128": {tag},
			"timestamp_min": {strconv.FormatUint(parseTimestamp(t, page[0].Timestamp)+1, 10)},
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

func TestAccountCallerSuppliedID(t *testing.T) {
	ctx := context.Background()
	c := newClient(baseURL)

	t.Run("an account is created with the id the caller chose", func(t *testing.T) {
		id := randomID()
		res := c.createAccounts(ctx, t, []lbhttp.AccountCreateRequest{
			{ID: &id, Ledger: testLedger, Code: 1},
		})
		if len(res.Created) != 1 {
			t.Fatalf("got %d created accounts, want 1 (failed: %+v)", len(res.Created), res.Failed)
		}
		if res.Created[0].ID != id {
			t.Errorf("got id %q, want the supplied %q", res.Created[0].ID, id)
		}
		if len(res.Existing) != 0 {
			t.Errorf("got %d existing entries on a first create, want 0", len(res.Existing))
		}
	})

	t.Run("resubmitting the identical request is recognised, not duplicated", func(t *testing.T) {
		id := randomID()
		req := []lbhttp.AccountCreateRequest{{ID: &id, Ledger: testLedger, Code: 1}}

		first := c.createAccounts(ctx, t, req)
		if len(first.Created) != 1 {
			t.Fatalf("got %d created accounts, want 1 (failed: %+v)", len(first.Created), first.Failed)
		}

		second := c.createAccounts(ctx, t, req)
		if len(second.Failed) != 0 {
			t.Fatalf("got failures on a retry, want none: %+v", second.Failed)
		}
		if len(second.Created) != 1 {
			t.Fatalf("got %d created accounts on a retry, want 1", len(second.Created))
		}
		if second.Created[0].ID != id {
			t.Errorf("got id %q on a retry, want %q", second.Created[0].ID, id)
		}
		if len(second.Existing) != 1 {
			t.Fatalf("got %d existing entries on a retry, want 1", len(second.Existing))
		}
		if second.Existing[0].Index != 0 || second.Existing[0].CreatedIndex != 0 {
			t.Errorf("got existing %+v, want {Index:0 CreatedIndex:0}", second.Existing[0])
		}
		// The timestamp is the original account's, not the retry's.
		if second.Created[0].Timestamp != first.Created[0].Timestamp {
			t.Errorf(
				"got timestamp %q on a retry, want the original %q",
				second.Created[0].Timestamp, first.Created[0].Timestamp,
			)
		}

		listed := c.listAccounts(ctx, t, id)
		if len(listed) != 1 {
			t.Fatalf("got %d accounts with id %q, want exactly 1", len(listed), id)
		}
	})

	t.Run("reusing an id with different fields is a failure, not a retry", func(t *testing.T) {
		id := randomID()
		if res := c.createAccounts(ctx, t, []lbhttp.AccountCreateRequest{
			{ID: &id, Ledger: testLedger, Code: 1},
		}); len(res.Created) != 1 {
			t.Fatalf("got %d created accounts, want 1 (failed: %+v)", len(res.Created), res.Failed)
		}

		res := c.createAccounts(ctx, t, []lbhttp.AccountCreateRequest{
			{ID: &id, Ledger: testLedger, Code: 2},
		})
		if len(res.Created) != 0 {
			t.Errorf("got %d created accounts for a conflicting id, want 0", len(res.Created))
		}
		if len(res.Existing) != 0 {
			t.Errorf("got %d existing entries for a conflicting id, want 0", len(res.Existing))
		}
		if len(res.Failed) != 1 {
			t.Fatalf("got %d failures for a conflicting id, want 1", len(res.Failed))
		}
		if res.Failed[0].Key != "account_exists" {
			t.Errorf("got key %q, want %q", res.Failed[0].Key, "account_exists")
		}
	})

	t.Run("a batch mixes caller-supplied, omitted and already-existing ids", func(t *testing.T) {
		retried := randomID()
		if res := c.createAccounts(ctx, t, []lbhttp.AccountCreateRequest{
			{ID: &retried, Ledger: testLedger, Code: 1},
		}); len(res.Created) != 1 {
			t.Fatalf("got %d created accounts, want 1 (failed: %+v)", len(res.Created), res.Failed)
		}

		fresh := randomID()
		res := c.createAccounts(ctx, t, []lbhttp.AccountCreateRequest{
			{ID: &fresh, Ledger: testLedger, Code: 1},   // index 0: new, caller's id
			{Ledger: testLedger, Code: 1},               // index 1: new, server's id
			{ID: &retried, Ledger: testLedger, Code: 1}, // index 2: already there
		})
		if len(res.Failed) != 0 {
			t.Fatalf("got failures, want none: %+v", res.Failed)
		}
		if len(res.Created) != 3 {
			t.Fatalf("got %d created accounts, want 3", len(res.Created))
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
		res := c.createAccounts(ctx, t, []lbhttp.AccountCreateRequest{
			{ID: &zero, Ledger: testLedger, Code: 1},
			{Ledger: testLedger, Code: 1},
		})
		if len(res.Created) != 1 {
			t.Fatalf("got %d created accounts, want 1 (failed: %+v)", len(res.Created), res.Failed)
		}
		if len(res.Failed) != 1 {
			t.Fatalf("got %d failures, want 1", len(res.Failed))
		}
		if res.Failed[0].Index != 0 {
			t.Errorf("got failure index %d, want 0", res.Failed[0].Index)
		}
		if res.Failed[0].Key != "account_id_must_not_be_zero" {
			t.Errorf("got key %q, want %q", res.Failed[0].Key, "account_id_must_not_be_zero")
		}
	})

	t.Run("a malformed id is rejected as a validation error", func(t *testing.T) {
		status, body := c.do(ctx, t, http.MethodPost, "/account", []map[string]any{
			{"id": "not a number", "ledger": testLedger, "code": 1},
		})
		if status != http.StatusUnprocessableEntity {
			t.Fatalf("got status %d, want %d (body: %s)", status, http.StatusUnprocessableEntity, body)
		}
	})
}
