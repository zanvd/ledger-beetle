package account

import (
	"context"
	"errors"
	"math/big"
	"testing"

	"github.com/google/go-cmp/cmp"
	beetle "github.com/tigerbeetle/tigerbeetle-go"
)

func TestRepository_create(t *testing.T) {
	ctx := context.Background()
	accounts := []account{{Ledger: 1, Code: 1}, {Ledger: 1, Code: 2}, {Ledger: 2, Code: 1}}
	ledgerErr := errors.New("ledger error")

	tests := []struct {
		name              string
		mockFn            func([]beetle.Account) ([]beetle.CreateAccountResult, error)
		expectedAccCount  int
		expectedResErrKey string
		expectErr         bool
	}{
		{
			name: "accounts are created",
			mockFn: func(_ []beetle.Account) ([]beetle.CreateAccountResult, error) {
				return []beetle.CreateAccountResult{
					{
						Status: beetle.AccountCreated,
					},
					{
						Status: beetle.AccountCreated,
					},
					{
						Status: beetle.AccountCreated,
					},
				}, nil
			},
			expectedAccCount: 3,
			expectErr:        false,
		},
		{
			name: "a ledger error is handled",
			mockFn: func(_ []beetle.Account) ([]beetle.CreateAccountResult, error) {
				return nil, ledgerErr
			},
			expectedAccCount: 0,
			expectErr:        true,
		},
		{
			name: "a result error is handled",
			mockFn: func(_ []beetle.Account) ([]beetle.CreateAccountResult, error) {
				return []beetle.CreateAccountResult{
					{
						Status: beetle.AccountCreated,
					},
					{
						Status: beetle.AccountCodeMustNotBeZero,
					},
				}, nil
			},
			expectedAccCount:  1,
			expectedResErrKey: "account_code_must_not_be_zero",
			expectErr:         false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l := &mockLedger{createAccountsMock: tt.mockFn}
			r := NewRepository(l)

			res, gotErr := r.create(ctx, accounts)
			if len(res.created) != tt.expectedAccCount {
				t.Errorf("expected %d accounts, got %d", tt.expectedAccCount, len(res.created))
			}
			if tt.expectedResErrKey != "" {
				if len(res.failed) == 0 {
					t.Errorf("expected result failure, got none")
				} else if res.failed[0].key != tt.expectedResErrKey {
					t.Errorf("expected result failure key %q, got %q", tt.expectedResErrKey, res.failed[0].key)
				}
			}
			if tt.expectErr && gotErr == nil {
				t.Errorf("expected error, got none")
			} else if !tt.expectErr && gotErr != nil {
				t.Errorf("expected no error, got %v", gotErr)
			}
		})
	}
}

// batchAccounts builds n accounts, with the Linked flag set on every index
// listed in linkedAt so a test can lay out chains across batch boundaries.
func batchAccounts(n int, linkedAt ...int) []account {
	linkedFlag := beetle.AccountFlags{Linked: true}.ToUint16()

	as := make([]account, n)
	for i := range as {
		as[i] = account{Ledger: 1, Code: 1}
	}
	for _, i := range linkedAt {
		as[i].Flags |= linkedFlag
	}
	return as
}

func linkedRange(start, end int) []int {
	linked := make([]int, 0, end-start-1)
	for i := start; i < end-1; i++ {
		linked = append(linked, i)
	}
	return linked
}

func assertFailures(t *testing.T, failed []repoCreateFailure, firstIndex, count int, key string) {
	t.Helper()

	if len(failed) != count {
		t.Fatalf("expected %d failures, got %d", count, len(failed))
	}
	for i, f := range failed {
		if f.index != firstIndex+i {
			t.Fatalf("expected failure %d to carry index %d, got %d", i, firstIndex+i, f.index)
		}
		if f.key != key {
			t.Fatalf("expected failure %d to carry key %q, got %q", i, key, f.key)
		}
	}
}

func TestAccount_initDefaults(t *testing.T) {
	t.Run("an omitted ID is generated", func(t *testing.T) {
		a := account{Ledger: 1, Code: 1}
		a.initDefaults()

		if a.ID == nil {
			t.Fatal("expected ID to be assigned, got nil")
		}
		if a.ID.Sign() == 0 {
			t.Error("expected a non-zero generated ID")
		}

		a.toLedger()
	})

	t.Run("a caller-supplied ID is preserved", func(t *testing.T) {
		a := account{ID: big.NewInt(42), Ledger: 1, Code: 1}
		a.initDefaults()

		if a.ID.Cmp(big.NewInt(42)) != 0 {
			t.Errorf("expected ID to stay 42, got %s", a.ID)
		}
	})

	t.Run("generated IDs are distinct across a batch", func(t *testing.T) {
		seen := make(map[string]struct{}, 100)
		for range 100 {
			a := account{Ledger: 1, Code: 1}
			a.initDefaults()
			if _, dup := seen[a.ID.String()]; dup {
				t.Fatalf("generated a duplicate ID %s", a.ID)
			}
			seen[a.ID.String()] = struct{}{}
		}
	})
}

// idAccounts builds n accounts each carrying a distinct caller-supplied ID, so
// a test can match a created account back to the request index it came from.
func idAccounts(n int) []account {
	as := make([]account, n)
	for i := range as {
		as[i] = account{ID: big.NewInt(int64(i + 1)), Ledger: 1, Code: 1}
	}
	return as
}

// assertCreateResultInvariants checks the two guarantees the create result
// makes, for any mix of created, existing and failed accounts:
//   - every index of the request lands in exactly one of created or failed,
//     never both and never neither; and
//   - every existing entry points at the created account that the request item
//     at its own index asked for.
//
// It relies on accounts carrying distinct IDs (see idAccounts) to match a
// created account back to its request index.
func assertCreateResultInvariants(t *testing.T, accounts []account, res repoCreateResult) {
	t.Helper()

	indexOfID := make(map[string]int, len(accounts))
	for i := range accounts {
		indexOfID[accounts[i].ID.String()] = i
	}

	accountedFor := make(map[int]string, len(accounts))
	claim := func(ix int, where string) {
		if prev, ok := accountedFor[ix]; ok {
			t.Errorf("index %d reported both in %s and in %s", ix, prev, where)
			return
		}
		accountedFor[ix] = where
	}

	for i := range res.created {
		ix, ok := indexOfID[res.created[i].ID.String()]
		if !ok {
			t.Errorf("created account %d has ID %s, which was never requested", i, res.created[i].ID)
			continue
		}
		claim(ix, "created")
	}
	for i := range res.failed {
		claim(res.failed[i].index, "failed")
	}

	for ix := range accounts {
		if _, ok := accountedFor[ix]; !ok {
			t.Errorf("index %d was reported in neither created nor failed", ix)
		}
	}

	for i := range res.existing {
		e := res.existing[i]
		if e.index < 0 || e.index >= len(accounts) {
			t.Errorf("existing entry %d has out-of-range index %d", i, e.index)
			continue
		}
		if e.createdIndex < 0 || e.createdIndex >= len(res.created) {
			t.Errorf("existing entry %d has createdIndex %d outside created (len %d)", i, e.createdIndex, len(res.created))
			continue
		}
		if got, want := res.created[e.createdIndex].ID, accounts[e.index].ID; got.Cmp(want) != 0 {
			t.Errorf(
				"existing entry %d points at created account with ID %s, want the request item's ID %s",
				i, got, want,
			)
		}
	}
}

func TestRepository_create_existing(t *testing.T) {
	ctx := context.Background()

	t.Run("an exact-match exists counts as created, not failed", func(t *testing.T) {
		accounts := idAccounts(1)
		l := newBatchLedger()
		l.statuses = map[int]beetle.CreateAccountStatus{0: beetle.AccountExists}

		res, err := l.repository().create(ctx, accounts)
		if err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
		if len(res.failed) != 0 {
			t.Fatalf("expected no failures, got %+v", res.failed)
		}
		if len(res.created) != 1 {
			t.Fatalf("expected 1 created account, got %d", len(res.created))
		}
		if len(res.existing) != 1 {
			t.Fatalf("expected 1 existing entry, got %d", len(res.existing))
		}
		if res.existing[0].index != 0 || res.existing[0].createdIndex != 0 {
			t.Errorf("expected existing{index:0, createdIndex:0}, got %+v", res.existing[0])
		}
		if res.created[0].Timestamp != 1 {
			t.Errorf("expected the stored account's timestamp 1, got %d", res.created[0].Timestamp)
		}
		assertCreateResultInvariants(t, accounts, res)
	})

	t.Run("a conflicting exists is still a failure", func(t *testing.T) {
		conflicts := map[string]beetle.CreateAccountStatus{
			"flags":         beetle.AccountExistsWithDifferentFlags,
			"user_data_128": beetle.AccountExistsWithDifferentUserData128,
			"user_data_64":  beetle.AccountExistsWithDifferentUserData64,
			"user_data_32":  beetle.AccountExistsWithDifferentUserData32,
			"ledger":        beetle.AccountExistsWithDifferentLedger,
			"code":          beetle.AccountExistsWithDifferentCode,
		}
		for name, status := range conflicts {
			t.Run(name, func(t *testing.T) {
				accounts := idAccounts(1)
				l := newBatchLedger()
				l.statuses = map[int]beetle.CreateAccountStatus{0: status}

				res, err := l.repository().create(ctx, accounts)
				if err != nil {
					t.Fatalf("expected no error, got %v", err)
				}
				if len(res.created) != 0 {
					t.Errorf("expected no created accounts, got %d", len(res.created))
				}
				if len(res.existing) != 0 {
					t.Errorf("expected no existing entries, got %d", len(res.existing))
				}
				assertFailures(t, res.failed, 0, 1, "account_exists")
				assertCreateResultInvariants(t, accounts, res)
			})
		}
	})

	t.Run("a mixed batch reports each account under its own outcome", func(t *testing.T) {
		accounts := idAccounts(5)
		l := newBatchLedger()
		l.statuses = map[int]beetle.CreateAccountStatus{
			1: beetle.AccountExists,
			3: beetle.AccountCodeMustNotBeZero,
			4: beetle.AccountExists,
		}

		res, err := l.repository().create(ctx, accounts)
		if err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
		if len(res.created) != 4 {
			t.Fatalf("expected 4 created accounts, got %d", len(res.created))
		}
		assertFailures(t, res.failed, 3, 1, "account_code_must_not_be_zero")

		want := []repoCreateExisting{{index: 1, createdIndex: 1}, {index: 4, createdIndex: 3}}
		if diff := cmp.Diff(want, res.existing, cmp.AllowUnexported(repoCreateExisting{})); diff != "" {
			t.Errorf("unexpected existing entries (-want +got):\n%s", diff)
		}
		assertCreateResultInvariants(t, accounts, res)
	})

	t.Run("no existing entries are reported when nothing existed", func(t *testing.T) {
		accounts := idAccounts(3)
		l := newBatchLedger()

		res, err := l.repository().create(ctx, accounts)
		if err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
		if len(res.existing) != 0 {
			t.Errorf("expected no existing entries, got %+v", res.existing)
		}
		assertCreateResultInvariants(t, accounts, res)
	})
}

func TestRepository_create_batching(t *testing.T) {
	ctx := context.Background()
	ledgerErr := errors.New("ledger error")

	t.Run("a request within the cap goes out as one batch", func(t *testing.T) {
		l := newBatchLedger()

		res, err := l.repository().create(ctx, batchAccounts(MaxDataSize))
		if err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
		if diff := cmp.Diff([]int{MaxDataSize}, l.sizes); diff != "" {
			t.Errorf("unexpected batch sizes (-want +got):\n%s", diff)
		}
		if len(res.created) != MaxDataSize {
			t.Errorf("expected %d created accounts, got %d", MaxDataSize, len(res.created))
		}
	})

	t.Run("an empty request is not sent to the ledger at all", func(t *testing.T) {
		l := newBatchLedger()

		res, err := l.repository().create(ctx, nil)
		if err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
		if len(l.sizes) != 0 {
			t.Errorf("expected no ledger call, got %d", len(l.sizes))
		}
		if len(res.created) != 0 || len(res.failed) != 0 {
			t.Errorf("expected an empty result, got %+v", res)
		}
	})

	t.Run("a request above the cap is split into batches", func(t *testing.T) {
		l := newBatchLedger()
		accounts := batchAccounts(MaxDataSize + 1)

		res, err := l.repository().create(ctx, accounts)
		if err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
		if diff := cmp.Diff([]int{MaxDataSize, 1}, l.sizes); diff != "" {
			t.Errorf("unexpected batch sizes (-want +got):\n%s", diff)
		}
		if len(res.created) != len(accounts) {
			t.Errorf("expected %d created accounts, got %d", len(accounts), len(res.created))
		}
		if len(res.failed) != 0 {
			t.Errorf("expected no failures, got %d", len(res.failed))
		}
	})

	t.Run("a failure in a later batch keeps the caller's index", func(t *testing.T) {
		l := newBatchLedger()
		l.statuses = map[int]beetle.CreateAccountStatus{
			MaxDataSize + 1: beetle.AccountExistsWithDifferentLedger,
		}

		res, err := l.repository().create(ctx, batchAccounts(MaxDataSize+2))
		if err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
		if len(res.created) != MaxDataSize+1 {
			t.Errorf("expected %d created accounts, got %d", MaxDataSize+1, len(res.created))
		}
		assertFailures(t, res.failed, MaxDataSize+1, 1, "account_exists")
	})

	t.Run("an existing account in a later batch keeps a flat created index", func(t *testing.T) {
		accounts := idAccounts(MaxDataSize + 2)
		l := newBatchLedger()
		l.statuses = map[int]beetle.CreateAccountStatus{
			1:               beetle.AccountExists,
			MaxDataSize + 1: beetle.AccountExists,
		}

		res, err := l.repository().create(ctx, accounts)
		if err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
		if diff := cmp.Diff([]int{MaxDataSize, 2}, l.sizes); diff != "" {
			t.Errorf("unexpected batch sizes (-want +got):\n%s", diff)
		}
		if len(res.failed) != 0 {
			t.Fatalf("expected no failures, got %+v", res.failed)
		}
		// Nothing failed, so created holds the whole request in order and
		// each createdIndex simply equals its request index.
		want := []repoCreateExisting{
			{index: 1, createdIndex: 1},
			{index: MaxDataSize + 1, createdIndex: MaxDataSize + 1},
		}
		if diff := cmp.Diff(want, res.existing, cmp.AllowUnexported(repoCreateExisting{})); diff != "" {
			t.Errorf("unexpected existing entries (-want +got):\n%s", diff)
		}
		assertCreateResultInvariants(t, accounts, res)
	})

	t.Run("a failure before an existing account shifts its created index", func(t *testing.T) {
		accounts := idAccounts(MaxDataSize + 3)
		l := newBatchLedger()
		l.statuses = map[int]beetle.CreateAccountStatus{
			0:               beetle.AccountCodeMustNotBeZero,
			MaxDataSize + 2: beetle.AccountExists,
		}

		res, err := l.repository().create(ctx, accounts)
		if err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
		assertFailures(t, res.failed, 0, 1, "account_code_must_not_be_zero")
		want := []repoCreateExisting{{index: MaxDataSize + 2, createdIndex: MaxDataSize + 1}}
		if diff := cmp.Diff(want, res.existing, cmp.AllowUnexported(repoCreateExisting{})); diff != "" {
			t.Errorf("unexpected existing entries (-want +got):\n%s", diff)
		}
		assertCreateResultInvariants(t, accounts, res)
	})

	t.Run("a failed batch does not discard the batches before it", func(t *testing.T) {
		l := newBatchLedger()
		l.failAt, l.err = 1, ledgerErr

		res, err := l.repository().create(ctx, batchAccounts(3*MaxDataSize))
		if err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
		if diff := cmp.Diff([]int{MaxDataSize, MaxDataSize}, l.sizes); diff != "" {
			t.Errorf("unexpected batch sizes (-want +got):\n%s", diff)
		}
		if len(res.created) != MaxDataSize {
			t.Errorf("expected %d created accounts, got %d", MaxDataSize, len(res.created))
		}
		assertFailures(t, res.failed, MaxDataSize, 2*MaxDataSize, "account_batch_unconfirmed")
	})

	t.Run("a chain longer than the cap fails as a whole", func(t *testing.T) {
		l := newBatchLedger()
		n := MaxDataSize + 1

		res, err := l.repository().create(ctx, batchAccounts(n, linkedRange(0, n)...))
		if err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
		if len(l.sizes) != 0 {
			t.Errorf("expected no ledger call, got %d", len(l.sizes))
		}
		if len(res.created) != 0 {
			t.Errorf("expected no created accounts, got %d", len(res.created))
		}
		assertFailures(t, res.failed, 0, n, "account_chain_too_long")
	})

	t.Run("a chain longer than the cap leaves its neighbors alone", func(t *testing.T) {
		l := newBatchLedger()
		chainEnd := MaxDataSize + 2
		accounts := batchAccounts(chainEnd+1, linkedRange(1, chainEnd)...)

		res, err := l.repository().create(ctx, accounts)
		if err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
		if diff := cmp.Diff([]int{1, 1}, l.sizes); diff != "" {
			t.Errorf("unexpected batch sizes (-want +got):\n%s", diff)
		}
		if len(res.created) != 2 {
			t.Errorf("expected 2 created accounts, got %d", len(res.created))
		}
		assertFailures(t, res.failed, 1, chainEnd-1, "account_chain_too_long")
	})
}

// importedAccounts builds n imported accounts carrying ascending historical
// timestamps, with the Linked flag set on every index listed in linkedAt so a
// test can lay out an imported chain across batch boundaries.
func importedAccounts(n int, linkedAt ...int) []account {
	const firstTimestamp = 1700000000000000000

	importedFlag := beetle.AccountFlags{Imported: true}.ToUint16()
	linkedFlag := beetle.AccountFlags{Linked: true}.ToUint16()

	as := make([]account, n)
	for i := range as {
		as[i] = account{
			ID:        big.NewInt(int64(i + 1)),
			Ledger:    1,
			Code:      1,
			Flags:     importedFlag,
			Timestamp: firstTimestamp + uint64(i),
		}
	}
	for _, i := range linkedAt {
		as[i].Flags |= linkedFlag
	}
	return as
}

func TestRepository_create_imported(t *testing.T) {
	ctx := context.Background()

	t.Run("a supplied timestamp reaches the ledger untouched", func(t *testing.T) {
		accounts := importedAccounts(2)
		l := newBatchLedger()

		if _, err := l.repository().create(ctx, accounts); err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
		if len(l.submitted) != 2 {
			t.Fatalf("expected 2 submitted accounts, got %d", len(l.submitted))
		}
		for i, want := range []uint64{1700000000000000000, 1700000000000000001} {
			if l.submitted[i].Timestamp != want {
				t.Errorf("account %d: got timestamp %d, want %d", i, l.submitted[i].Timestamp, want)
			}
			if !l.submitted[i].AccountFlags().Imported {
				t.Errorf("account %d: expected the imported flag to survive toLedger", i)
			}
		}
	})

	t.Run("initDefaults leaves a supplied timestamp and id alone", func(t *testing.T) {
		a := account{ID: big.NewInt(7), Timestamp: 1700000000000000000}
		a.initDefaults()

		if a.Timestamp != 1700000000000000000 {
			t.Errorf("got timestamp %d, want 1700000000000000000", a.Timestamp)
		}
		if a.ID.Cmp(big.NewInt(7)) != 0 {
			t.Errorf("got id %v, want 7", a.ID)
		}
	})

	t.Run("a non-imported account is submitted with a zero timestamp", func(t *testing.T) {
		l := newBatchLedger()

		if _, err := l.repository().create(ctx, batchAccounts(1)); err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
		if len(l.submitted) != 1 {
			t.Fatalf("expected 1 submitted account, got %d", len(l.submitted))
		}
		if l.submitted[0].Timestamp != 0 {
			t.Errorf("got timestamp %d, want 0", l.submitted[0].Timestamp)
		}
	})

	t.Run("an oversized imported linked chain fails as a whole", func(t *testing.T) {
		l := newBatchLedger()
		n := MaxDataSize + 1

		res, err := l.repository().create(ctx, importedAccounts(n, linkedRange(0, n)...))
		if err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
		if len(l.sizes) != 0 {
			t.Errorf("expected no ledger call, got %d", len(l.sizes))
		}
		if len(res.created) != 0 {
			t.Errorf("expected no created accounts, got %d", len(res.created))
		}
		assertFailures(t, res.failed, 0, n, "account_chain_too_long")
	})

	t.Run("an oversized imported linked chain leaves its neighbors alone", func(t *testing.T) {
		l := newBatchLedger()
		chainEnd := MaxDataSize + 2

		res, err := l.repository().create(ctx, importedAccounts(chainEnd+1, linkedRange(1, chainEnd)...))
		if err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
		if diff := cmp.Diff([]int{1, 1}, l.sizes); diff != "" {
			t.Errorf("unexpected batch sizes (-want +got):\n%s", diff)
		}
		if len(res.created) != 2 {
			t.Errorf("expected 2 created accounts, got %d", len(res.created))
		}
		assertFailures(t, res.failed, 1, chainEnd-1, "account_chain_too_long")
	})

	t.Run("the imported statuses map to their own keys", func(t *testing.T) {
		statuses := map[beetle.CreateAccountStatus]string{
			beetle.AccountImportedEventExpected:                "account_imported_event_expected",
			beetle.AccountImportedEventNotExpected:             "account_imported_event_not_expected",
			beetle.AccountImportedEventTimestampOutOfRange:     "account_imported_event_timestamp_out_of_range",
			beetle.AccountImportedEventTimestampMustNotAdvance: "account_imported_event_timestamp_must_not_advance",
			beetle.AccountImportedEventTimestampMustNotRegress: "account_imported_event_timestamp_must_not_regress",
			beetle.AccountTimestampMustBeZero:                  "account_timestamp_must_be_zero",
		}
		for status, wantKey := range statuses {
			t.Run(wantKey, func(t *testing.T) {
				accounts := importedAccounts(1)
				l := newBatchLedger()
				l.statuses = map[int]beetle.CreateAccountStatus{0: status}

				res, err := l.repository().create(ctx, accounts)
				if err != nil {
					t.Fatalf("expected no error, got %v", err)
				}
				if len(res.created) != 0 {
					t.Errorf("expected no created accounts, got %d", len(res.created))
				}
				assertFailures(t, res.failed, 0, 1, wantKey)
				assertCreateResultInvariants(t, accounts, res)
			})
		}
	})
}

func TestRepository_list(t *testing.T) {
	ctx := context.Background()
	accounts := []account{
		{
			ID: big.NewInt(1),
		},
		{
			ID: big.NewInt(2),
		},
		{
			ID: big.NewInt(3),
		},
	}

	tests := []struct {
		name        string
		mockFn      func() ([]beetle.Account, error)
		expectedRes []account
		expectedErr error
	}{
		{
			name: "accounts are returned",
			mockFn: func() ([]beetle.Account, error) {
				ledgerAccounts := make([]beetle.Account, 0, len(accounts))
				for _, a := range accounts {
					a.initDefaults()
					ledgerAccounts = append(ledgerAccounts, a.toLedger())
				}
				return ledgerAccounts, nil
			},
			expectedRes: accounts,
			expectedErr: nil,
		},
		{
			name: "an error is handled",
			mockFn: func() ([]beetle.Account, error) {
				return nil, errors.New("ledger error")
			},
			expectedRes: nil,
			expectedErr: ledgerError,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l := &mockLedger{listAccountsMock: tt.mockFn}
			r := NewRepository(l)

			got, gotErr := r.list(ctx, []*big.Int{big.NewInt(1), big.NewInt(2), big.NewInt(3)})
			if !errors.Is(gotErr, tt.expectedErr) {
				t.Errorf("expected error %v, got %v", tt.expectedErr, gotErr)
			}
			if len(got) != len(tt.expectedRes) {
				t.Errorf("number of accounts doesn't match, got %d, want %d", len(got), len(tt.expectedRes))
			}
		})
	}
}

func TestRepository_listBalances(t *testing.T) {
	ctx := context.Background()

	tests := []struct {
		name        string
		filter      balanceFilter
		mockFn      func(beetle.AccountFilter) ([]beetle.AccountBalance, error)
		expectedRes []balance
		expectedErr error
	}{
		{
			name:   "balances are returned",
			filter: balanceFilter{AccountID: big.NewInt(1), Limit: 10, Debits: true, Credits: true},
			mockFn: func(_ beetle.AccountFilter) ([]beetle.AccountBalance, error) {
				return []beetle.AccountBalance{
					{
						DebitsPending:  beetle.ToUint128(1),
						DebitsPosted:   beetle.ToUint128(2),
						CreditsPending: beetle.ToUint128(3),
						CreditsPosted:  beetle.ToUint128(4),
						Timestamp:      100,
					},
					{
						DebitsPending:  beetle.ToUint128(5),
						DebitsPosted:   beetle.ToUint128(6),
						CreditsPending: beetle.ToUint128(7),
						CreditsPosted:  beetle.ToUint128(8),
						Timestamp:      200,
					},
				}, nil
			},
			expectedRes: []balance{
				{
					DebitsPending:  big.NewInt(1),
					DebitsPosted:   big.NewInt(2),
					CreditsPending: big.NewInt(3),
					CreditsPosted:  big.NewInt(4),
					Timestamp:      100,
				},
				{
					DebitsPending:  big.NewInt(5),
					DebitsPosted:   big.NewInt(6),
					CreditsPending: big.NewInt(7),
					CreditsPosted:  big.NewInt(8),
					Timestamp:      200,
				},
			},
		},
		{
			name:   "an account without history yields an empty result",
			filter: balanceFilter{AccountID: big.NewInt(1), Limit: 10, Debits: true, Credits: true},
			mockFn: func(_ beetle.AccountFilter) ([]beetle.AccountBalance, error) {
				return []beetle.AccountBalance{}, nil
			},
			expectedRes: []balance{},
		},
		{
			name:   "an error is handled",
			filter: balanceFilter{AccountID: big.NewInt(1), Limit: 10},
			mockFn: func(_ beetle.AccountFilter) ([]beetle.AccountBalance, error) {
				return nil, errors.New("ledger error")
			},
			expectedRes: nil,
			expectedErr: ledgerError,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l := &mockLedger{getAccountBalancesMock: tt.mockFn}
			r := NewRepository(l)

			got, gotErr := r.listBalances(ctx, tt.filter)
			if !errors.Is(gotErr, tt.expectedErr) {
				t.Errorf("expected error %v, got %v", tt.expectedErr, gotErr)
			}
			if diff := cmp.Diff(tt.expectedRes, got, cmpBigInt); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// cmpBigInt compares *big.Int by value. cmp refuses to walk big.Int's
// unexported fields, and a nil field (a disabled filter) has to compare
// equal to nil rather than panic.
var cmpBigInt = cmp.Comparer(func(x, y *big.Int) bool {
	if x == nil || y == nil {
		return x == y
	}
	return x.Cmp(y) == 0
})

func TestRepository_listBalances_NilBigIntsAreZeroed(t *testing.T) {
	var got beetle.AccountFilter
	l := &mockLedger{
		getAccountBalancesMock: func(f beetle.AccountFilter) ([]beetle.AccountBalance, error) {
			got = f
			return nil, nil
		},
	}
	r := NewRepository(l)

	if _, err := r.listBalances(context.Background(), balanceFilter{Limit: 10}); err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if want := beetle.ToUint128(0); got.AccountID != want {
		t.Errorf("expected zero account id, got %v", got.AccountID)
	}
	if want := beetle.ToUint128(0); got.UserData128 != want {
		t.Errorf("expected zero user data 128, got %v", got.UserData128)
	}
}

func TestBalanceFilter_toLedger(t *testing.T) {
	f := balanceFilter{
		AccountID:    big.NewInt(7),
		UserData128:  big.NewInt(8),
		TimestampMin: 10,
		TimestampMax: 20,
		UserData64:   30,
		Limit:        40,
		UserData32:   50,
		Code:         60,
		Debits:       true,
		Credits:      false,
		Reversed:     true,
	}

	got := f.toLedger()

	want := beetle.AccountFilter{
		AccountID:    beetle.ToUint128(7),
		UserData128:  beetle.ToUint128(8),
		UserData64:   30,
		UserData32:   50,
		Code:         60,
		TimestampMin: 10,
		TimestampMax: 20,
		Limit:        40,
		// bit 0 (debits) + bit 2 (reversed)
		Flags: 0b101,
	}
	if got != want {
		t.Errorf("expected %+v, got %+v", want, got)
	}
	if got.Reserved != ([58]uint8{}) {
		t.Errorf("expected a zero reserved field, got %v", got.Reserved)
	}
}

func TestBalanceFilter_toLedger_ClampsLimit(t *testing.T) {
	t.Run("a limit above the maximum is clamped", func(t *testing.T) {
		got := balanceFilter{AccountID: big.NewInt(1), Limit: MaxDataSize + 1}.toLedger()
		if got.Limit != MaxDataSize {
			t.Errorf("expected limit clamped to %d, got %d", MaxDataSize, got.Limit)
		}
	})

	t.Run("a limit at the maximum is kept", func(t *testing.T) {
		got := balanceFilter{AccountID: big.NewInt(1), Limit: MaxDataSize}.toLedger()
		if got.Limit != MaxDataSize {
			t.Errorf("expected limit %d, got %d", MaxDataSize, got.Limit)
		}
	})
}

func TestRepository_query(t *testing.T) {
	ctx := context.Background()

	tests := []struct {
		name        string
		mockFn      func(beetle.QueryFilter) ([]beetle.Account, error)
		expectedLen int
		expectedErr error
	}{
		{
			name: "accounts are returned",
			mockFn: func(_ beetle.QueryFilter) ([]beetle.Account, error) {
				return []beetle.Account{
					{ID: beetle.ToUint128(1), Ledger: 1, Code: 2, Timestamp: 100},
					{ID: beetle.ToUint128(2), Ledger: 1, Code: 2, Timestamp: 200},
				}, nil
			},
			expectedLen: 2,
		},
		{
			name: "no matches yield an empty result",
			mockFn: func(_ beetle.QueryFilter) ([]beetle.Account, error) {
				return []beetle.Account{}, nil
			},
			expectedLen: 0,
		},
		{
			name: "an error is handled",
			mockFn: func(_ beetle.QueryFilter) ([]beetle.Account, error) {
				return nil, errors.New("ledger error")
			},
			expectedLen: 0,
			expectedErr: ledgerError,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l := &mockLedger{queryAccountsMock: tt.mockFn}
			r := NewRepository(l)

			got, gotErr := r.query(ctx, queryFilter{Ledger: 1, Limit: 10})
			if !errors.Is(gotErr, tt.expectedErr) {
				t.Errorf("expected error %v, got %v", tt.expectedErr, gotErr)
			}
			if len(got) != tt.expectedLen {
				t.Errorf("expected %d accounts, got %d", tt.expectedLen, len(got))
			}
		})
	}
}

// The timestamp is the cursor a caller pages a query with, so it has to
// survive the trip out of the ledger.
func TestRepository_query_PreservesTimestamp(t *testing.T) {
	l := &mockLedger{
		queryAccountsMock: func(_ beetle.QueryFilter) ([]beetle.Account, error) {
			return []beetle.Account{{ID: beetle.ToUint128(1), Timestamp: 4242}}, nil
		},
	}
	r := NewRepository(l)

	got, err := r.query(context.Background(), queryFilter{Limit: 10})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("expected 1 account, got %d", len(got))
	}
	if got[0].Timestamp != 4242 {
		t.Errorf("expected timestamp 4242, got %d", got[0].Timestamp)
	}
}

func TestQueryFilter_toLedger(t *testing.T) {
	t.Run("every field maps across", func(t *testing.T) {
		got := queryFilter{
			UserData128:  big.NewInt(8),
			TimestampMin: 10,
			TimestampMax: 20,
			UserData64:   30,
			Ledger:       40,
			Limit:        50,
			UserData32:   60,
			Code:         70,
			Reversed:     true,
		}.toLedger()

		want := beetle.QueryFilter{
			UserData128:  beetle.ToUint128(8),
			UserData64:   30,
			UserData32:   60,
			Ledger:       40,
			Code:         70,
			TimestampMin: 10,
			TimestampMax: 20,
			Limit:        50,
			// bit 0 (reversed)
			Flags: 0b1,
		}
		if got != want {
			t.Errorf("expected %+v, got %+v", want, got)
		}
		if got.Reserved != ([6]uint8{}) {
			t.Errorf("expected a zero reserved field, got %v", got.Reserved)
		}
	})

	t.Run("an empty filter is all zeroes", func(t *testing.T) {
		got := queryFilter{}.toLedger()
		if got.Flags != 0 {
			t.Errorf("expected zero flags, got %d", got.Flags)
		}
		if got.UserData128 != beetle.ToUint128(0) {
			t.Errorf("expected zero user data 128, got %v", got.UserData128)
		}
	})

	t.Run("a limit above the maximum is clamped", func(t *testing.T) {
		got := queryFilter{Limit: MaxDataSize + 1}.toLedger()
		if got.Limit != MaxDataSize {
			t.Errorf("expected limit clamped to %d, got %d", MaxDataSize, got.Limit)
		}
	})

	t.Run("a limit at the maximum is kept", func(t *testing.T) {
		got := queryFilter{Limit: MaxDataSize}.toLedger()
		if got.Limit != MaxDataSize {
			t.Errorf("expected limit %d, got %d", MaxDataSize, got.Limit)
		}
	})
}

type mockLedger struct {
	createAccountsMock     func([]beetle.Account) ([]beetle.CreateAccountResult, error)
	listAccountsMock       func() ([]beetle.Account, error)
	getAccountBalancesMock func(beetle.AccountFilter) ([]beetle.AccountBalance, error)
	queryAccountsMock      func(beetle.QueryFilter) ([]beetle.Account, error)
}

func (l mockLedger) QueryAccounts(f beetle.QueryFilter) ([]beetle.Account, error) {
	return l.queryAccountsMock(f)
}

func (l mockLedger) GetAccountBalances(f beetle.AccountFilter) ([]beetle.AccountBalance, error) {
	return l.getAccountBalancesMock(f)
}

func (l mockLedger) CreateAccounts(as []beetle.Account) ([]beetle.CreateAccountResult, error) {
	return l.createAccountsMock(as)
}

// batchLedger creates every account handed to it, one CreateAccounts call at
// a time, so a test can drive a request split across several batches. It
// records the size of each batch it is given, reports the statuses listed for
// individual indices in the whole request rather than in the batch, and fails
// the call at index failAt (-1 to never fail).
type batchLedger struct {
	sizes []int
	// submitted accumulates every account handed to the ledger, in order, so a
	// test can assert on what actually crossed toLedger rather than only on
	// what came back.
	submitted []beetle.Account
	statuses  map[int]beetle.CreateAccountStatus
	err       error
	failAt    int
}

func newBatchLedger() *batchLedger {
	return &batchLedger{failAt: -1}
}

func (l *batchLedger) create(as []beetle.Account) ([]beetle.CreateAccountResult, error) {
	start := 0
	for _, s := range l.sizes {
		start += s
	}
	l.sizes = append(l.sizes, len(as))
	l.submitted = append(l.submitted, as...)

	if len(l.sizes)-1 == l.failAt {
		return nil, l.err
	}

	res := make([]beetle.CreateAccountResult, len(as))
	for i := range as {
		status := beetle.AccountCreated
		if s, ok := l.statuses[start+i]; ok {
			status = s
		}
		res[i] = beetle.CreateAccountResult{Status: status, Timestamp: uint64(start + i + 1)}
	}
	return res, nil
}

func (l *batchLedger) repository() *Repository {
	return NewRepository(&mockLedger{createAccountsMock: l.create})
}

func (l mockLedger) LookupAccounts(_ []beetle.Uint128) ([]beetle.Account, error) {
	return l.listAccountsMock()
}
