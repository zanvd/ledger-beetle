package account

import (
	"context"
	"encoding/json"
	"errors"
	"math/big"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/go-cmp/cmp"

	"ledger-beetle/validation"
)

func TestService_Create(t *testing.T) {
	ctx := context.Background()

	t.Run("result is handled", func(t *testing.T) {
		s := NewService(&mockPublisher{}, &mockRepo{createMock: func() (repoCreateResult, error) {
			return repoCreateResult{
				created: []account{{Ledger: 1, Code: 1}},
				failed: []repoCreateFailure{
					{index: 1, key: "account_exists", msg: "an account already exists with this id"},
				},
			}, nil
		}})
		got, gotErr := s.Create(ctx, []Account{{Ledger: 1, Code: 1}, {Ledger: 1, Code: 2}})
		if len(got.Created) != 1 {
			t.Errorf("got %d created accounts, want 1", len(got.Created))
		}
		if len(got.Failed) != 1 {
			t.Errorf("got %d failed accounts, want 1", len(got.Failed))
		}
		if gotErr != nil {
			t.Errorf("got %v error, want nil error", gotErr)
		}
	})
	t.Run("existing accounts are carried through", func(t *testing.T) {
		s := NewService(&mockPublisher{}, &mockRepo{createMock: func() (repoCreateResult, error) {
			return repoCreateResult{
				created:  []account{{Ledger: 1, Code: 1}, {Ledger: 1, Code: 2}},
				existing: []repoCreateExisting{{index: 1, createdIndex: 1}},
			}, nil
		}})
		got, gotErr := s.Create(ctx, []Account{{Ledger: 1, Code: 1}, {Ledger: 1, Code: 2}})
		if gotErr != nil {
			t.Fatalf("got %v error, want nil error", gotErr)
		}
		if len(got.Created) != 2 {
			t.Errorf("got %d created accounts, want 2", len(got.Created))
		}
		if len(got.Failed) != 0 {
			t.Errorf("got %d failed accounts, want 0", len(got.Failed))
		}
		want := []CreateExisting{{Index: 1, CreatedIndex: 1}}
		if diff := cmp.Diff(want, got.Existing); diff != "" {
			t.Errorf("unexpected existing entries (-want +got):\n%s", diff)
		}
	})
	t.Run("an error is handled", func(t *testing.T) {
		s := NewService(&mockPublisher{}, &mockRepo{
			createMock: func() (repoCreateResult, error) {
				return repoCreateResult{}, errors.New("repo error")
			},
		})
		got, gotErr := s.Create(ctx, []Account{})
		if len(got.Created) != 0 {
			t.Errorf("got %v created accounts, want nil", got)
		}
		if len(got.Failed) != 0 {
			t.Errorf("got %v failures, want nil", got)
		}
		if gotErr == nil {
			t.Error("got nil error, want an error")
		}
	})
	t.Run("created accounts are published", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			type call struct {
				dest    string
				payload []byte
			}
			calls := make(chan call, 2)
			p := &mockPublisher{
				publishMock: func(_ context.Context, dest string, payload []byte) error {
					calls <- call{dest: dest, payload: payload}
					return nil
				},
			}
			s := NewService(p, &mockRepo{createMock: func() (repoCreateResult, error) {
				return repoCreateResult{
					created: []account{{Ledger: 1, Code: 1}, {Ledger: 1, Code: 2}},
				}, nil
			}})

			got, gotErr := s.Create(context.Background(), []Account{{Ledger: 1, Code: 1}, {Ledger: 1, Code: 2}})
			if gotErr != nil {
				t.Fatalf("got %v error, want nil error", gotErr)
			}

			synctest.Wait() // let the publish goroutine drain into calls
			for i, want := range got.Created {
				select {
				case c := <-calls:
					if c.dest != CreateAccDest {
						t.Errorf("call %d: got dest %q, want %q", i, c.dest, CreateAccDest)
					}
					var published Account
					if err := json.Unmarshal(c.payload, &published); err != nil {
						t.Fatalf("call %d: failed to unmarshal payload: %v", i, err)
					}
					if published.Ledger != want.Ledger || published.Code != want.Code {
						t.Errorf("call %d: got published account %+v, want %+v", i, published, want)
					}
				default:
					t.Fatalf("no publish call recorded for index %d", i)
				}
			}
		})
	})
	t.Run("publishing does not block Create", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			release := make(chan struct{})
			called := make(chan struct{})
			p := &mockPublisher{
				publishMock: func(context.Context, string, []byte) error {
					close(called)
					<-release
					return nil
				},
			}
			s := NewService(p, &mockRepo{createMock: func() (repoCreateResult, error) {
				return repoCreateResult{created: []account{{Ledger: 1, Code: 1}}}, nil
			}})

			if _, err := s.Create(context.Background(), []Account{{Ledger: 1, Code: 1}}); err != nil {
				t.Errorf("got %v error, want nil error", err)
			}

			synctest.Wait()
			select {
			case <-called:
			default:
				t.Fatal("Publish was not called")
			}

			close(release)
		})
	})
	t.Run("a panic while publishing is recovered", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			panicked := make(chan struct{})
			p := &mockPublisher{
				publishMock: func(context.Context, string, []byte) error {
					defer close(panicked)
					panic("boom")
				},
			}
			s := NewService(p, &mockRepo{createMock: func() (repoCreateResult, error) {
				return repoCreateResult{created: []account{{Ledger: 1, Code: 1}}}, nil
			}})

			got, gotErr := s.Create(context.Background(), []Account{{Ledger: 1, Code: 1}})
			if gotErr != nil {
				t.Fatalf("got %v error, want nil error", gotErr)
			}
			if len(got.Created) != 1 {
				t.Fatalf("got %d created accounts, want 1", len(got.Created))
			}

			synctest.Wait()
			select {
			case <-panicked:
			default:
				t.Fatal("Publish was not called")
			}
		})
	})
}

func TestService_Create_validation(t *testing.T) {
	ctx := context.Background()
	const historical = 1700000000000000000

	imported := func(timestamp uint64) Account {
		return Account{Ledger: 1, Code: 1, Flags: flagImported, Timestamp: timestamp}
	}
	plain := func(timestamp uint64) Account {
		return Account{Ledger: 1, Code: 1, Timestamp: timestamp}
	}
	newService := func(submitted *bool) *Service {
		return NewService(&mockPublisher{}, &mockRepo{createMock: func() (repoCreateResult, error) {
			*submitted = true
			return repoCreateResult{}, nil
		}})
	}

	t.Run("the timestamp and the imported flag have to agree", func(t *testing.T) {
		tests := []struct {
			name     string
			accounts []Account
			wantKey  string
		}{
			{name: "imported with a timestamp", accounts: []Account{imported(historical)}},
			{name: "not imported without one", accounts: []Account{plain(0)}},
			{
				name:     "imported without a timestamp",
				accounts: []Account{imported(0)},
				wantKey:  "missing_timestamp",
			},
			{
				name:     "not imported with a timestamp",
				accounts: []Account{plain(historical)},
				wantKey:  "unexpected_timestamp",
			},
		}

		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				var submitted bool
				_, err := newService(&submitted).Create(ctx, tt.accounts)

				if tt.wantKey == "" {
					if err != nil {
						t.Fatalf("got error %v, want none", err)
					}
					if !submitted {
						t.Error("expected the request to reach the ledger")
					}
					return
				}

				if submitted {
					t.Error("expected a refused request never to reach the ledger")
				}
				fErrs := fieldErrors(t, err)
				if len(fErrs) != 1 {
					t.Fatalf("got %d field errors, want 1: %+v", len(fErrs), fErrs)
				}
				if fErrs[0].Field != "timestamp" || fErrs[0].Key != tt.wantKey {
					t.Errorf("got %+v, want a %s error on \"timestamp\"", fErrs[0], tt.wantKey)
				}
			})
		}
	})

	t.Run("a 128-bit field has to fit the ledger", func(t *testing.T) {
		negative, tooWide := big.NewInt(-1), new(big.Int).Lsh(big.NewInt(1), 128)

		tests := []struct {
			name    string
			account Account
			want    validation.FieldError
		}{
			{
				name:    "a negative id",
				account: Account{ID: negative},
				want:    validation.Negative("id", "ID"),
			},
			{
				name:    "an id past 128 bits",
				account: Account{ID: tooWide},
				want:    validation.OutOfBoundsBits("id", "ID", 128),
			},
			{
				name:    "a negative user_data_128",
				account: Account{UserData128: negative},
				want:    validation.Negative("user_data_128", "User data 128"),
			},
			{
				name:    "a user_data_128 past 128 bits",
				account: Account{UserData128: tooWide},
				want:    validation.OutOfBoundsBits("user_data_128", "User data 128", 128),
			},
		}

		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				var submitted bool
				_, err := newService(&submitted).Create(ctx, []Account{plain(0), tt.account})

				if submitted {
					t.Error("expected a refused request never to reach the ledger")
				}
				want := []validation.FieldError{tt.want.AtIndex(1)}
				if diff := cmp.Diff(want, fieldErrors(t, err)); diff != "" {
					t.Errorf("field errors mismatch (-want +got):\n%s", diff)
				}
			})
		}
	})

	t.Run("an unset 128-bit field is left for the ledger to fill in", func(t *testing.T) {
		var submitted bool
		if _, err := newService(&submitted).Create(ctx, []Account{{Ledger: 1, Code: 1}}); err != nil {
			t.Fatalf("got error %v, want none", err)
		}
		if !submitted {
			t.Error("expected the request to reach the ledger")
		}
	})

	t.Run("every account disagreeing with the first about the imported flag is named", func(t *testing.T) {
		tests := []struct {
			name     string
			imported []bool
			want     []int
		}{
			{name: "empty request", imported: nil},
			{name: "a single non-imported account", imported: []bool{false}},
			{name: "a single imported account", imported: []bool{true}},
			{name: "all non-imported", imported: []bool{false, false, false}},
			{name: "all imported", imported: []bool{true, true, true}},
			{name: "one imported among non-imported", imported: []bool{false, true, false}, want: []int{1}},
			{name: "one non-imported among imported", imported: []bool{true, false, true}, want: []int{1}},
			{name: "several disagree", imported: []bool{false, true, false, true, true}, want: []int{1, 3, 4}},
			{name: "the first account sets the expectation", imported: []bool{true, false, false}, want: []int{1, 2}},
		}

		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				accounts := make([]Account, 0, len(tt.imported))
				for _, imp := range tt.imported {
					if imp {
						accounts = append(accounts, imported(historical))
					} else {
						accounts = append(accounts, plain(0))
					}
				}

				var submitted bool
				_, err := newService(&submitted).Create(ctx, accounts)

				if tt.want == nil {
					if err != nil {
						t.Fatalf("got error %v, want none", err)
					}
					return
				}

				if submitted {
					t.Error("expected a mixed batch never to reach the ledger")
				}
				gotIndexes := make([]int, 0, len(tt.want))
				for _, fErr := range fieldErrors(t, err) {
					if fErr.Field != "flags.imported" || fErr.Key != "mixed_imported_batch" {
						t.Errorf("got %+v, want a mixed_imported_batch error on \"flags.imported\"", fErr)
					}
					gotIndexes = append(gotIndexes, fErr.Index)
				}
				if diff := cmp.Diff(tt.want, gotIndexes); diff != "" {
					t.Errorf("indexes mismatch (-want +got):\n%s", diff)
				}
			})
		}
	})

	t.Run("a per-account error and the uniformity error are both reported", func(t *testing.T) {
		var submitted bool
		_, err := newService(&submitted).Create(ctx, []Account{imported(0), plain(0)})

		want := []validation.FieldError{
			{
				Index: 0,
				Field: "timestamp",
				Key:   "missing_timestamp",
				Msg:   "Timestamp is required, and must not be zero, when the imported flag is set.",
			},
			{
				Index: 1,
				Field: "flags.imported",
				Key:   "mixed_imported_batch",
				Msg:   "Every item of a create request must either all set the imported flag or all leave it unset.",
			},
		}
		if diff := cmp.Diff(want, fieldErrors(t, err)); diff != "" {
			t.Errorf("field errors mismatch (-want +got):\n%s", diff)
		}
	})
}

func TestService_List_validation(t *testing.T) {
	ctx := context.Background()

	ids := func(n int) []*big.Int {
		out := make([]*big.Int, 0, n)
		for i := range n {
			out = append(out, big.NewInt(int64(i+1)))
		}
		return out
	}
	newService := func(submitted *bool) *Service {
		return NewService(&mockPublisher{}, &mockRepo{listMock: func() ([]account, error) {
			*submitted = true
			return nil, nil
		}})
	}

	tests := []struct {
		name    string
		ids     []*big.Int
		wantKey string
	}{
		{name: "a single id", ids: ids(1)},
		{name: "as many ids as one request carries", ids: ids(MaxDataSize)},
		{name: "no ids at all", ids: nil, wantKey: "missing_id"},
		{name: "an empty list", ids: []*big.Int{}, wantKey: "missing_id"},
		{name: "one id past the cap", ids: ids(MaxDataSize + 1), wantKey: "too_many_ids"},
		{
			name:    "an id past 128 bits",
			ids:     []*big.Int{new(big.Int).Lsh(big.NewInt(1), 128)},
			wantKey: "out_of_bounds_id",
		},
		{name: "a negative id", ids: []*big.Int{big.NewInt(-1)}, wantKey: "negative_id"},
		{name: "a missing id", ids: []*big.Int{nil}, wantKey: "invalid_id"},
		{name: "a zero id", ids: []*big.Int{big.NewInt(0)}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var submitted bool
			_, err := newService(&submitted).List(ctx, tt.ids)

			if tt.wantKey == "" {
				if err != nil {
					t.Fatalf("got error %v, want none", err)
				}
				if !submitted {
					t.Error("expected the request to reach the ledger")
				}
				return
			}

			if submitted {
				t.Error("expected a refused request never to reach the ledger")
			}
			fErrs := fieldErrors(t, err)
			if len(fErrs) != 1 {
				t.Fatalf("got %d field errors, want 1: %+v", len(fErrs), fErrs)
			}
			if fErrs[0].Field != "id" || fErrs[0].Key != tt.wantKey {
				t.Errorf("got %+v, want a %s error on \"id\"", fErrs[0], tt.wantKey)
			}
		})
	}

	t.Run("the cap is named in the message", func(t *testing.T) {
		var submitted bool
		_, err := newService(&submitted).List(ctx, ids(MaxDataSize+1))

		want := "at most 8189 IDs may be requested at once"
		if got := fieldErrors(t, err)[0].Msg; got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	})

	t.Run("every unusable id is named, by its position", func(t *testing.T) {
		var submitted bool
		_, err := newService(&submitted).List(ctx, []*big.Int{
			big.NewInt(1),
			big.NewInt(-1),
			new(big.Int).Lsh(big.NewInt(1), 128),
		})

		want := []validation.FieldError{
			validation.Negative("id", "ID").AtIndex(1),
			validation.OutOfBoundsBits("id", "ID", 128).AtIndex(2),
		}
		if diff := cmp.Diff(want, fieldErrors(t, err)); diff != "" {
			t.Errorf("field errors mismatch (-want +got):\n%s", diff)
		}
	})
}

func TestBalanceFilter_Validate(t *testing.T) {
	overflow := new(big.Int).Lsh(big.NewInt(1), 128)

	tests := []struct {
		name   string
		filter BalanceFilter
		want   []validation.FieldError
	}{
		{
			name:   "an id alone",
			filter: BalanceFilter{AccountID: big.NewInt(1)},
		},
		{
			name: "every field at once",
			filter: BalanceFilter{
				AccountID:    big.NewInt(1),
				UserData128:  big.NewInt(2),
				TimestampMin: 3,
				TimestampMax: 4,
				UserData64:   5,
				Limit:        6,
				UserData32:   7,
				Code:         8,
				Reversed:     true,
			},
		},
		{
			name:   "a limit at the cap",
			filter: BalanceFilter{AccountID: big.NewInt(1), Limit: MaxDataSize},
		},
		{
			name:   "an inverted timestamp range is left to the ledger",
			filter: BalanceFilter{AccountID: big.NewInt(1), TimestampMin: 10, TimestampMax: 5},
		},
		{
			name:   "a zero id",
			filter: BalanceFilter{AccountID: big.NewInt(0)},
			want:   []validation.FieldError{validation.Zero("id", "Account ID")},
		},
		{
			name:   "no id at all",
			filter: BalanceFilter{},
			want:   []validation.FieldError{validation.Zero("id", "Account ID")},
		},
		{
			name:   "a negative id",
			filter: BalanceFilter{AccountID: big.NewInt(-1)},
			want:   []validation.FieldError{validation.Negative("id", "Account ID")},
		},
		{
			name:   "an id past 128 bits",
			filter: BalanceFilter{AccountID: overflow},
			want:   []validation.FieldError{validation.OutOfBoundsBits("id", "Account ID", 128)},
		},
		{
			name:   "a user_data_128 past 128 bits",
			filter: BalanceFilter{AccountID: big.NewInt(1), UserData128: overflow},
			want:   []validation.FieldError{validation.OutOfBoundsBits("user_data_128", "User data 128", 128)},
		},
		{
			name:   "a negative user_data_128",
			filter: BalanceFilter{AccountID: big.NewInt(1), UserData128: big.NewInt(-1)},
			want:   []validation.FieldError{validation.Negative("user_data_128", "User data 128")},
		},
		{
			name:   "a limit one past the cap is refused rather than capped",
			filter: BalanceFilter{AccountID: big.NewInt(1), Limit: MaxDataSize + 1},
			want:   []validation.FieldError{validation.AboveMax("limit", "Limit", MaxDataSize)},
		},
		{
			name:   "every problem is collected at once, in field order",
			filter: BalanceFilter{AccountID: big.NewInt(0), UserData128: overflow, Limit: MaxDataSize + 1},
			want: []validation.FieldError{
				validation.Zero("id", "Account ID"),
				validation.OutOfBoundsBits("user_data_128", "User data 128", 128),
				validation.AboveMax("limit", "Limit", MaxDataSize),
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if diff := cmp.Diff(tt.want, tt.filter.Validate()); diff != "" {
				t.Errorf("field errors mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestBalanceFilter_WithDefaults(t *testing.T) {
	tests := []struct {
		name        string
		filter      BalanceFilter
		wantLimit   uint32
		wantDebits  bool
		wantCredits bool
	}{
		{
			name:        "naming neither side asks for both",
			filter:      BalanceFilter{},
			wantLimit:   defaultListLimit,
			wantDebits:  true,
			wantCredits: true,
		},
		{
			name:       "naming only debits leaves credits off",
			filter:     BalanceFilter{Debits: ptrTo(true)},
			wantLimit:  defaultListLimit,
			wantDebits: true,
		},
		{
			name:        "naming only credits leaves debits off",
			filter:      BalanceFilter{Credits: ptrTo(true)},
			wantLimit:   defaultListLimit,
			wantCredits: true,
		},
		{
			name:      "an explicit false on one side disables both rather than defaulting",
			filter:    BalanceFilter{Debits: ptrTo(false)},
			wantLimit: defaultListLimit,
		},
		{
			name:      "both sides explicitly off are honoured",
			filter:    BalanceFilter{Debits: ptrTo(false), Credits: ptrTo(false)},
			wantLimit: defaultListLimit,
		},
		{
			name:        "a limit of its own is left alone",
			filter:      BalanceFilter{Limit: 7},
			wantLimit:   7,
			wantDebits:  true,
			wantCredits: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := tt.filter.withDefaults().toRepo()

			if got.Limit != tt.wantLimit {
				t.Errorf("got limit %d, want %d", got.Limit, tt.wantLimit)
			}
			if got.Debits != tt.wantDebits || got.Credits != tt.wantCredits {
				t.Errorf(
					"got debits=%t credits=%t, want debits=%t credits=%t",
					got.Debits, got.Credits, tt.wantDebits, tt.wantCredits,
				)
			}
		})
	}
}

func TestQueryFilter_Validate(t *testing.T) {
	overflow := new(big.Int).Lsh(big.NewInt(1), 128)

	tests := []struct {
		name   string
		filter QueryFilter
		want   []validation.FieldError
	}{
		{
			name:   "an empty filter matches everything",
			filter: QueryFilter{},
		},
		{
			name:   "a limit at the cap",
			filter: QueryFilter{Limit: MaxDataSize},
		},
		{
			name:   "a user_data_128 past 128 bits",
			filter: QueryFilter{UserData128: overflow},
			want:   []validation.FieldError{validation.OutOfBoundsBits("user_data_128", "User data 128", 128)},
		},
		{
			name:   "a negative user_data_128",
			filter: QueryFilter{UserData128: big.NewInt(-1)},
			want:   []validation.FieldError{validation.Negative("user_data_128", "User data 128")},
		},
		{
			name:   "a limit one past the cap is refused rather than capped",
			filter: QueryFilter{Limit: MaxDataSize + 1},
			want:   []validation.FieldError{validation.AboveMax("limit", "Limit", MaxDataSize)},
		},
		{
			name:   "every problem is collected at once, in field order",
			filter: QueryFilter{UserData128: overflow, Limit: MaxDataSize + 1},
			want: []validation.FieldError{
				validation.OutOfBoundsBits("user_data_128", "User data 128", 128),
				validation.AboveMax("limit", "Limit", MaxDataSize),
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if diff := cmp.Diff(tt.want, tt.filter.Validate()); diff != "" {
				t.Errorf("field errors mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestService_readsRefuseAnInvalidFilter(t *testing.T) {
	ctx := context.Background()

	t.Run("list balances", func(t *testing.T) {
		submitted := false
		s := NewService(&mockPublisher{}, &mockRepo{
			listBalancesMock: func(balanceFilter) ([]balance, error) {
				submitted = true
				return nil, nil
			},
		})

		_, err := s.ListBalances(ctx, BalanceFilter{})
		if submitted {
			t.Error("expected a refused filter never to reach the ledger")
		}
		if got := fieldErrors(t, err); len(got) != 1 || got[0].Key != "zero_id" {
			t.Errorf("got %+v, want a single zero_id error", got)
		}
	})

	t.Run("query", func(t *testing.T) {
		submitted := false
		s := NewService(&mockPublisher{}, &mockRepo{
			queryMock: func(queryFilter) ([]account, error) {
				submitted = true
				return nil, nil
			},
		})

		_, err := s.Query(ctx, QueryFilter{Limit: MaxDataSize + 1})
		if submitted {
			t.Error("expected a refused filter never to reach the ledger")
		}
		if got := fieldErrors(t, err); len(got) != 1 || got[0].Key != "out_of_bounds_limit" {
			t.Errorf("got %+v, want a single out_of_bounds_limit error", got)
		}
	})
}

func TestService_readsApplyDefaults(t *testing.T) {
	ctx := context.Background()

	t.Run("list balances", func(t *testing.T) {
		var got balanceFilter
		s := NewService(&mockPublisher{}, &mockRepo{
			listBalancesMock: func(f balanceFilter) ([]balance, error) {
				got = f
				return nil, nil
			},
		})

		if _, err := s.ListBalances(ctx, BalanceFilter{AccountID: big.NewInt(1)}); err != nil {
			t.Fatalf("got error %v, want none", err)
		}
		if got.Limit != defaultListLimit {
			t.Errorf("got limit %d, want %d", got.Limit, defaultListLimit)
		}
		if !got.Debits || !got.Credits {
			t.Errorf("got debits=%t credits=%t, want both", got.Debits, got.Credits)
		}
	})

	t.Run("query", func(t *testing.T) {
		var got queryFilter
		s := NewService(&mockPublisher{}, &mockRepo{
			queryMock: func(f queryFilter) ([]account, error) {
				got = f
				return nil, nil
			},
		})

		if _, err := s.Query(ctx, QueryFilter{}); err != nil {
			t.Fatalf("got error %v, want none", err)
		}
		if got.Limit != defaultListLimit {
			t.Errorf("got limit %d, want %d", got.Limit, defaultListLimit)
		}
	})
}

func ptrTo[T any](v T) *T {
	return &v
}

func fieldErrors(t *testing.T, err error) []validation.FieldError {
	t.Helper()

	var vErr *validation.Error
	if !errors.As(err, &vErr) {
		t.Fatalf("expected a *validation.Error, got %v", err)
	}
	return vErr.FieldErrors
}

func TestService_Close(t *testing.T) {
	t.Run("waits for an in-flight publish to finish", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			release := make(chan struct{})
			p := &mockPublisher{
				publishMock: func(context.Context, string, []byte) error {
					<-release
					return nil
				},
			}
			s := NewService(p, &mockRepo{createMock: func() (repoCreateResult, error) {
				return repoCreateResult{created: []account{{Ledger: 1, Code: 1}}}, nil
			}})

			if _, err := s.Create(context.Background(), []Account{{Ledger: 1, Code: 1}}); err != nil {
				t.Fatalf("got %v error, want nil error", err)
			}

			closeErr := make(chan error, 1)
			go func() { closeErr <- s.Close(context.Background()) }()

			synctest.Wait() // let Close settle onto its wg.Wait/ctx.Done select
			select {
			case err := <-closeErr:
				t.Fatalf("Close returned %v before the in-flight publish finished", err)
			default:
			}

			close(release)
			synctest.Wait() // let the publish, then Close, run to completion
			select {
			case err := <-closeErr:
				if err != nil {
					t.Errorf("got %v error, want nil error", err)
				}
			default:
				t.Fatal("Close did not return after the in-flight publish finished")
			}
		})
	})
	t.Run("returns an error if the context expires first", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			release := make(chan struct{})
			defer close(release)
			p := &mockPublisher{
				publishMock: func(context.Context, string, []byte) error {
					<-release
					return nil
				},
			}
			s := NewService(p, &mockRepo{createMock: func() (repoCreateResult, error) {
				return repoCreateResult{created: []account{{Ledger: 1, Code: 1}}}, nil
			}})

			if _, err := s.Create(context.Background(), []Account{{Ledger: 1, Code: 1}}); err != nil {
				t.Fatalf("got %v error, want nil error", err)
			}

			timeoutCtx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
			defer cancel()
			if err := s.Close(timeoutCtx); err == nil {
				t.Error("got nil error, want an error")
			}
		})
	})
	t.Run("returns immediately when nothing is in flight", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			s := NewService(&mockPublisher{}, &mockRepo{})

			if err := s.Close(context.Background()); err != nil {
				t.Errorf("got %v error, want nil error", err)
			}
		})
	})
}

func TestService_List(t *testing.T) {
	ctx := context.Background()
	accounts := []Account{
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
	t.Run("accounts are returned", func(t *testing.T) {
		r := &mockRepo{
			listMock: func() ([]account, error) {
				repoAccounts := make([]account, 0, len(accounts))
				for _, a := range accounts {
					repoAccounts = append(repoAccounts, a.toRepo())
				}
				return repoAccounts, nil
			},
		}
		s := NewService(&mockPublisher{}, r)

		got, gotErr := s.List(ctx, []*big.Int{big.NewInt(1), big.NewInt(2), big.NewInt(3)})
		if gotErr != nil {
			t.Errorf("got %v, want nil", gotErr)
		}
		if len(got) != len(accounts) {
			t.Errorf("number of accounts doesn't match, got %d, want %d", len(got), len(accounts))
		}
	})
}

func TestService_ListBalances(t *testing.T) {
	ctx := context.Background()
	filter := BalanceFilter{
		AccountID:    big.NewInt(1),
		UserData128:  big.NewInt(2),
		TimestampMin: 3,
		TimestampMax: 4,
		UserData64:   5,
		Limit:        6,
		UserData32:   7,
		Code:         8,
		Debits:       ptrTo(true),
		Credits:      ptrTo(true),
		Reversed:     true,
	}

	t.Run("balances are returned", func(t *testing.T) {
		var got balanceFilter
		r := &mockRepo{
			listBalancesMock: func(f balanceFilter) ([]balance, error) {
				got = f
				return []balance{
					{
						DebitsPending:  big.NewInt(1),
						DebitsPosted:   big.NewInt(2),
						CreditsPending: big.NewInt(3),
						CreditsPosted:  big.NewInt(4),
						Timestamp:      100,
					},
				}, nil
			},
		}
		s := NewService(&mockPublisher{}, r)

		bs, gotErr := s.ListBalances(ctx, filter)
		if gotErr != nil {
			t.Fatalf("got %v, want nil", gotErr)
		}

		want := []Balance{
			{
				DebitsPending:  big.NewInt(1),
				DebitsPosted:   big.NewInt(2),
				CreditsPending: big.NewInt(3),
				CreditsPosted:  big.NewInt(4),
				Timestamp:      100,
			},
		}
		if diff := cmp.Diff(want, bs, cmpBigInt); diff != "" {
			t.Errorf("mismatch (-want +got):\n%s", diff)
		}
		if diff := cmp.Diff(filter.toRepo(), got, cmpBigInt); diff != "" {
			t.Errorf("filter mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("an empty result is returned as an empty slice", func(t *testing.T) {
		r := &mockRepo{
			listBalancesMock: func(_ balanceFilter) ([]balance, error) {
				return []balance{}, nil
			},
		}
		s := NewService(&mockPublisher{}, r)

		bs, gotErr := s.ListBalances(ctx, filter)
		if gotErr != nil {
			t.Fatalf("got %v, want nil", gotErr)
		}
		if bs == nil {
			t.Fatal("got nil, want an empty slice")
		}
		if len(bs) != 0 {
			t.Errorf("got %d balances, want 0", len(bs))
		}
	})

	t.Run("an error is handled", func(t *testing.T) {
		repoErr := errors.New("repo error")
		r := &mockRepo{
			listBalancesMock: func(_ balanceFilter) ([]balance, error) {
				return nil, repoErr
			},
		}
		s := NewService(&mockPublisher{}, r)

		bs, gotErr := s.ListBalances(ctx, filter)
		if !errors.Is(gotErr, repoErr) {
			t.Errorf("got %v, want %v", gotErr, repoErr)
		}
		if bs != nil {
			t.Errorf("got %v, want nil", bs)
		}
	})
}

// Timestamp is the cursor a caller pages a query with, so it has to survive
// the read path — but must not ride along on a create, which TigerBeetle
// rejects unless the timestamp is zero.
func TestAccount_TimestampCrossesBothPaths(t *testing.T) {
	t.Run("the read path keeps it", func(t *testing.T) {
		got := newAccountFromRepo(account{ID: big.NewInt(1), Timestamp: 4242})
		if got.Timestamp != 4242 {
			t.Errorf("expected timestamp 4242, got %d", got.Timestamp)
		}
	})

	t.Run("the create path keeps it", func(t *testing.T) {
		got := Account{ID: big.NewInt(1), Timestamp: 4242}.toRepo()
		if got.Timestamp != 4242 {
			t.Errorf("expected timestamp 4242, got %d", got.Timestamp)
		}
	})

	t.Run("a create that supplies no timestamp stays zero", func(t *testing.T) {
		got := Account{ID: big.NewInt(1)}.toRepo()
		if got.Timestamp != 0 {
			t.Errorf("expected timestamp 0, got %d", got.Timestamp)
		}
	})
}

func TestService_Query(t *testing.T) {
	ctx := context.Background()
	filter := QueryFilter{
		UserData128:  big.NewInt(1),
		TimestampMin: 2,
		TimestampMax: 3,
		UserData64:   4,
		Ledger:       5,
		Limit:        6,
		UserData32:   7,
		Code:         8,
		Reversed:     true,
	}

	t.Run("accounts are returned and the filter is passed through", func(t *testing.T) {
		var got queryFilter
		r := &mockRepo{
			queryMock: func(f queryFilter) ([]account, error) {
				got = f
				return []account{
					{ID: big.NewInt(1), Ledger: 5, Code: 8, Timestamp: 100},
					{ID: big.NewInt(2), Ledger: 5, Code: 8, Timestamp: 200},
				}, nil
			},
		}
		s := NewService(&mockPublisher{}, r)

		as, gotErr := s.Query(ctx, filter)
		if gotErr != nil {
			t.Fatalf("got %v, want nil", gotErr)
		}
		if len(as) != 2 {
			t.Fatalf("got %d accounts, want 2", len(as))
		}
		if as[0].Timestamp != 100 || as[1].Timestamp != 200 {
			t.Errorf("timestamps did not survive: %d, %d", as[0].Timestamp, as[1].Timestamp)
		}
		if diff := cmp.Diff(filter.toRepo(), got, cmpBigInt); diff != "" {
			t.Errorf("filter mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("an empty result is returned as an empty slice", func(t *testing.T) {
		r := &mockRepo{
			queryMock: func(_ queryFilter) ([]account, error) {
				return []account{}, nil
			},
		}
		s := NewService(&mockPublisher{}, r)

		as, gotErr := s.Query(ctx, filter)
		if gotErr != nil {
			t.Fatalf("got %v, want nil", gotErr)
		}
		if as == nil {
			t.Fatal("got nil, want an empty slice")
		}
		if len(as) != 0 {
			t.Errorf("got %d accounts, want 0", len(as))
		}
	})

	t.Run("an error is handled", func(t *testing.T) {
		repoErr := errors.New("repo error")
		r := &mockRepo{
			queryMock: func(_ queryFilter) ([]account, error) {
				return nil, repoErr
			},
		}
		s := NewService(&mockPublisher{}, r)

		as, gotErr := s.Query(ctx, filter)
		if !errors.Is(gotErr, repoErr) {
			t.Errorf("got %v, want %v", gotErr, repoErr)
		}
		if as != nil {
			t.Errorf("got %v, want nil", as)
		}
	})
}

type mockPublisher struct {
	publishMock func(ctx context.Context, dest string, payload []byte) error
}

func (p *mockPublisher) Publish(ctx context.Context, dest string, payload []byte) error {
	if p.publishMock == nil {
		return nil
	}
	return p.publishMock(ctx, dest, payload)
}

type mockRepo struct {
	createMock       func() (repoCreateResult, error)
	listMock         func() ([]account, error)
	listBalancesMock func(balanceFilter) ([]balance, error)
	queryMock        func(queryFilter) ([]account, error)
}

func (r *mockRepo) query(_ context.Context, f queryFilter) ([]account, error) {
	return r.queryMock(f)
}

func (r *mockRepo) listBalances(_ context.Context, f balanceFilter) ([]balance, error) {
	return r.listBalancesMock(f)
}

func (r *mockRepo) create(_ context.Context, _ []account) (repoCreateResult, error) {
	return r.createMock()
}

func (r *mockRepo) list(_ context.Context, _ []*big.Int) ([]account, error) {
	return r.listMock()
}
