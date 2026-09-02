package transfer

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
				created: []transfer{{Ledger: 1, Code: 1}},
				failed: []repoCreateFailure{
					{index: 1, key: "transfer_exists", msg: "a transfer already exists with this id"},
				},
			}, nil
		}})
		got, gotErr := s.Create(ctx, []Transfer{{Ledger: 1, Code: 1}, {Ledger: 1, Code: 2}})
		if len(got.Created) != 1 {
			t.Errorf("got %d created transfers, want 1", len(got.Created))
		}
		if len(got.Failed) != 1 {
			t.Errorf("got %d failed transfers, want 1", len(got.Failed))
		}
		if gotErr != nil {
			t.Errorf("got %v error, want nil error", gotErr)
		}
	})
	t.Run("existing transfers are carried through", func(t *testing.T) {
		s := NewService(&mockPublisher{}, &mockRepo{createMock: func() (repoCreateResult, error) {
			return repoCreateResult{
				created:  []transfer{{Ledger: 1, Code: 1}, {Ledger: 1, Code: 2}},
				existing: []repoCreateExisting{{index: 1, createdIndex: 1}},
			}, nil
		}})
		got, gotErr := s.Create(ctx, []Transfer{{Ledger: 1, Code: 1}, {Ledger: 1, Code: 2}})
		if gotErr != nil {
			t.Fatalf("got %v error, want nil error", gotErr)
		}
		if len(got.Created) != 2 {
			t.Errorf("got %d created transfers, want 2", len(got.Created))
		}
		if len(got.Failed) != 0 {
			t.Errorf("got %d failed transfers, want 0", len(got.Failed))
		}
		if len(got.Existing) != 1 {
			t.Fatalf("got %d existing entries, want 1", len(got.Existing))
		}
		if got.Existing[0] != (CreateExisting{Index: 1, CreatedIndex: 1}) {
			t.Errorf("got existing %+v, want {Index:1 CreatedIndex:1}", got.Existing[0])
		}
	})
	t.Run("an error is handled", func(t *testing.T) {
		s := NewService(&mockPublisher{}, &mockRepo{
			createMock: func() (repoCreateResult, error) {
				return repoCreateResult{}, errors.New("repo error")
			},
		})
		got, gotErr := s.Create(ctx, []Transfer{})
		if len(got.Created) != 0 {
			t.Errorf("got %v created transfers, want nil", got)
		}
		if len(got.Failed) != 0 {
			t.Errorf("got %v failures, want nil", got)
		}
		if gotErr == nil {
			t.Error("got nil error, want an error")
		}
	})
	t.Run("created transfers are published", func(t *testing.T) {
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
					created: []transfer{{Ledger: 1, Code: 1}, {Ledger: 1, Code: 2}},
				}, nil
			}})

			got, gotErr := s.Create(context.Background(), []Transfer{{Ledger: 1, Code: 1}, {Ledger: 1, Code: 2}})
			if gotErr != nil {
				t.Fatalf("got %v error, want nil error", gotErr)
			}

			synctest.Wait() // let the publish goroutine drain into calls
			for i, want := range got.Created {
				select {
				case c := <-calls:
					if c.dest != CreateTransferDest {
						t.Errorf("call %d: got dest %q, want %q", i, c.dest, CreateTransferDest)
					}
					var published Transfer
					if err := json.Unmarshal(c.payload, &published); err != nil {
						t.Fatalf("call %d: failed to unmarshal payload: %v", i, err)
					}
					if published.Ledger != want.Ledger || published.Code != want.Code {
						t.Errorf("call %d: got published transfer %+v, want %+v", i, published, want)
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
				return repoCreateResult{created: []transfer{{Ledger: 1, Code: 1}}}, nil
			}})

			if _, err := s.Create(context.Background(), []Transfer{{Ledger: 1, Code: 1}}); err != nil {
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
				return repoCreateResult{created: []transfer{{Ledger: 1, Code: 1}}}, nil
			}})

			got, gotErr := s.Create(context.Background(), []Transfer{{Ledger: 1, Code: 1}})
			if gotErr != nil {
				t.Fatalf("got %v error, want nil error", gotErr)
			}
			if len(got.Created) != 1 {
				t.Fatalf("got %d created transfers, want 1", len(got.Created))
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

	imported := func(timestamp uint64) Transfer {
		return Transfer{Ledger: 1, Code: 1, Flags: flagImported, Timestamp: timestamp}
	}
	plain := func(timestamp uint64) Transfer {
		return Transfer{Ledger: 1, Code: 1, Timestamp: timestamp}
	}
	newService := func(submitted *bool) *Service {
		return NewService(&mockPublisher{}, &mockRepo{createMock: func() (repoCreateResult, error) {
			*submitted = true
			return repoCreateResult{}, nil
		}})
	}

	t.Run("the timestamp and the imported flag have to agree", func(t *testing.T) {
		tests := []struct {
			name      string
			transfers []Transfer
			wantKey   string
		}{
			{name: "imported with a timestamp", transfers: []Transfer{imported(historical)}},
			{name: "not imported without one", transfers: []Transfer{plain(0)}},
			{
				name:      "imported without a timestamp",
				transfers: []Transfer{imported(0)},
				wantKey:   "missing_timestamp",
			},
			{
				name:      "not imported with a timestamp",
				transfers: []Transfer{plain(historical)},
				wantKey:   "unexpected_timestamp",
			},
		}

		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				var submitted bool
				_, err := newService(&submitted).Create(ctx, tt.transfers)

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

		fields := []struct {
			field string
			name  string
			set   func(*Transfer, *big.Int)
		}{
			{"id", "ID", func(t *Transfer, v *big.Int) { t.ID = v }},
			{"debit_account_id", "Debit account ID", func(t *Transfer, v *big.Int) { t.DebitAccountID = v }},
			{"credit_account_id", "Credit account ID", func(t *Transfer, v *big.Int) { t.CreditAccountID = v }},
			{"amount", "Amount", func(t *Transfer, v *big.Int) { t.Amount = v }},
			{"pending_id", "Pending ID", func(t *Transfer, v *big.Int) { t.PendingID = v }},
			{"user_data_128", "User data 128", func(t *Transfer, v *big.Int) { t.UserData128 = v }},
		}
		values := []struct {
			name string
			v    *big.Int
			want func(field string, name string) validation.FieldError
		}{
			{"negative", negative, validation.Negative},
			{
				"past 128 bits",
				tooWide,
				func(field string, name string) validation.FieldError {
					return validation.OutOfBoundsBits(field, name, 128)
				},
			},
		}

		for _, f := range fields {
			for _, v := range values {
				t.Run(f.field+" "+v.name, func(t *testing.T) {
					offending := Transfer{}
					f.set(&offending, v.v)

					var submitted bool
					_, err := newService(&submitted).Create(ctx, []Transfer{plain(0), offending})

					if submitted {
						t.Error("expected a refused request never to reach the ledger")
					}
					want := []validation.FieldError{v.want(f.field, f.name).AtIndex(1)}
					if diff := cmp.Diff(want, fieldErrors(t, err)); diff != "" {
						t.Errorf("field errors mismatch (-want +got):\n%s", diff)
					}
				})
			}
		}
	})

	t.Run("an unset 128-bit field is left for the ledger to fill in", func(t *testing.T) {
		var submitted bool
		if _, err := newService(&submitted).Create(ctx, []Transfer{{Ledger: 1, Code: 1}}); err != nil {
			t.Fatalf("got error %v, want none", err)
		}
		if !submitted {
			t.Error("expected the request to reach the ledger")
		}
	})

	t.Run("every transfer disagreeing with the first about the imported flag is named", func(t *testing.T) {
		tests := []struct {
			name     string
			imported []bool
			want     []int
		}{
			{name: "empty request", imported: nil},
			{name: "a single non-imported transfer", imported: []bool{false}},
			{name: "a single imported transfer", imported: []bool{true}},
			{name: "all non-imported", imported: []bool{false, false, false}},
			{name: "all imported", imported: []bool{true, true, true}},
			{name: "one imported among non-imported", imported: []bool{false, true, false}, want: []int{1}},
			{name: "one non-imported among imported", imported: []bool{true, false, true}, want: []int{1}},
			{name: "several disagree", imported: []bool{false, true, false, true, true}, want: []int{1, 3, 4}},
			{name: "the first transfer sets the expectation", imported: []bool{true, false, false}, want: []int{1, 2}},
		}

		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				transfers := make([]Transfer, 0, len(tt.imported))
				for _, imp := range tt.imported {
					if imp {
						transfers = append(transfers, imported(historical))
					} else {
						transfers = append(transfers, plain(0))
					}
				}

				var submitted bool
				_, err := newService(&submitted).Create(ctx, transfers)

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

	t.Run("a per-transfer error and the uniformity error are both reported", func(t *testing.T) {
		var submitted bool
		_, err := newService(&submitted).Create(ctx, []Transfer{imported(0), plain(0)})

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
		return NewService(&mockPublisher{}, &mockRepo{listMock: func() ([]transfer, error) {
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

func TestAccountFilter_Validate(t *testing.T) {
	overflow := new(big.Int).Lsh(big.NewInt(1), 128)

	tests := []struct {
		name   string
		filter AccountFilter
		want   []validation.FieldError
	}{
		{
			name:   "an id alone",
			filter: AccountFilter{AccountID: big.NewInt(1)},
		},
		{
			name: "every field at once",
			filter: AccountFilter{
				AccountID:    big.NewInt(1),
				UserData128:  big.NewInt(2),
				UserData64:   3,
				UserData32:   4,
				Code:         5,
				TimestampMin: 6,
				TimestampMax: 7,
				Limit:        8,
				Reversed:     true,
			},
		},
		{
			name:   "a limit at the cap",
			filter: AccountFilter{AccountID: big.NewInt(1), Limit: MaxDataSize},
		},
		{
			name:   "an inverted timestamp range is left to the ledger",
			filter: AccountFilter{AccountID: big.NewInt(1), TimestampMin: 10, TimestampMax: 5},
		},
		{
			name:   "a zero id",
			filter: AccountFilter{AccountID: big.NewInt(0)},
			want:   []validation.FieldError{validation.Zero("id", "Account ID")},
		},
		{
			name:   "no id at all",
			filter: AccountFilter{},
			want:   []validation.FieldError{validation.Zero("id", "Account ID")},
		},
		{
			name:   "a negative id",
			filter: AccountFilter{AccountID: big.NewInt(-1)},
			want:   []validation.FieldError{validation.Negative("id", "Account ID")},
		},
		{
			name:   "an id past 128 bits",
			filter: AccountFilter{AccountID: overflow},
			want:   []validation.FieldError{validation.OutOfBoundsBits("id", "Account ID", 128)},
		},
		{
			name:   "a user_data_128 past 128 bits",
			filter: AccountFilter{AccountID: big.NewInt(1), UserData128: overflow},
			want:   []validation.FieldError{validation.OutOfBoundsBits("user_data_128", "User data 128", 128)},
		},
		{
			name:   "a negative user_data_128",
			filter: AccountFilter{AccountID: big.NewInt(1), UserData128: big.NewInt(-1)},
			want:   []validation.FieldError{validation.Negative("user_data_128", "User data 128")},
		},
		{
			name:   "a limit one past the cap is refused rather than capped",
			filter: AccountFilter{AccountID: big.NewInt(1), Limit: MaxDataSize + 1},
			want:   []validation.FieldError{validation.AboveMax("limit", "Limit", MaxDataSize)},
		},
		{
			name:   "every problem is collected at once, in field order",
			filter: AccountFilter{AccountID: big.NewInt(0), UserData128: overflow, Limit: MaxDataSize + 1},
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

func TestAccountFilter_WithDefaults(t *testing.T) {
	tests := []struct {
		name        string
		filter      AccountFilter
		wantLimit   uint32
		wantDebits  bool
		wantCredits bool
	}{
		{
			name:        "naming neither side asks for both",
			filter:      AccountFilter{},
			wantLimit:   defaultListLimit,
			wantDebits:  true,
			wantCredits: true,
		},
		{
			name:       "naming only debits leaves credits off",
			filter:     AccountFilter{Debits: ptrTo(true)},
			wantLimit:  defaultListLimit,
			wantDebits: true,
		},
		{
			name:        "naming only credits leaves debits off",
			filter:      AccountFilter{Credits: ptrTo(true)},
			wantLimit:   defaultListLimit,
			wantCredits: true,
		},
		{
			name:      "an explicit false on one side disables both rather than defaulting",
			filter:    AccountFilter{Debits: ptrTo(false)},
			wantLimit: defaultListLimit,
		},
		{
			name:      "both sides explicitly off are honoured",
			filter:    AccountFilter{Debits: ptrTo(false), Credits: ptrTo(false)},
			wantLimit: defaultListLimit,
		},
		{
			name:        "a limit of its own is left alone",
			filter:      AccountFilter{Limit: 7},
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

	t.Run("list by account", func(t *testing.T) {
		submitted := false
		s := NewService(&mockPublisher{}, &mockRepo{
			listByAccountMock: func(accountFilter) ([]transfer, error) {
				submitted = true
				return nil, nil
			},
		})

		_, err := s.ListByAccount(ctx, AccountFilter{})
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
			queryMock: func(queryFilter) ([]transfer, error) {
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

	t.Run("list by account", func(t *testing.T) {
		var got accountFilter
		s := NewService(&mockPublisher{}, &mockRepo{
			listByAccountMock: func(f accountFilter) ([]transfer, error) {
				got = f
				return nil, nil
			},
		})

		if _, err := s.ListByAccount(ctx, AccountFilter{AccountID: big.NewInt(1)}); err != nil {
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
			queryMock: func(f queryFilter) ([]transfer, error) {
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

func TestTransfer_TimestampCrossesBothPaths(t *testing.T) {
	t.Run("the read path keeps it", func(t *testing.T) {
		got := newTransferFromRepo(transfer{ID: big.NewInt(1), Timestamp: 4242})
		if got.Timestamp != 4242 {
			t.Errorf("expected timestamp 4242, got %d", got.Timestamp)
		}
	})

	t.Run("the create path keeps it", func(t *testing.T) {
		got := Transfer{ID: big.NewInt(1), Timestamp: 4242}.toRepo()
		if got.Timestamp != 4242 {
			t.Errorf("expected timestamp 4242, got %d", got.Timestamp)
		}
	})

	t.Run("a create that supplies no timestamp stays zero", func(t *testing.T) {
		got := Transfer{ID: big.NewInt(1)}.toRepo()
		if got.Timestamp != 0 {
			t.Errorf("expected timestamp 0, got %d", got.Timestamp)
		}
	})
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
				return repoCreateResult{created: []transfer{{Ledger: 1, Code: 1}}}, nil
			}})

			if _, err := s.Create(context.Background(), []Transfer{{Ledger: 1, Code: 1}}); err != nil {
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
				return repoCreateResult{created: []transfer{{Ledger: 1, Code: 1}}}, nil
			}})

			if _, err := s.Create(context.Background(), []Transfer{{Ledger: 1, Code: 1}}); err != nil {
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

	transfers := []Transfer{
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
	t.Run("transfers are returned", func(t *testing.T) {
		r := &mockRepo{
			listMock: func() ([]transfer, error) {
				repoTransfers := make([]transfer, 0, len(transfers))
				for _, tx := range transfers {
					repoTransfers = append(repoTransfers, tx.toRepo())
				}
				return repoTransfers, nil
			},
		}
		s := NewService(&mockPublisher{}, r)

		got, gotErr := s.List(ctx, []*big.Int{big.NewInt(1), big.NewInt(2), big.NewInt(3)})
		if gotErr != nil {
			t.Errorf("got %v, want nil", gotErr)
		}
		if len(got) != len(transfers) {
			t.Errorf("number of transfers doesn't match, got %d, want %d", len(got), len(transfers))
		}
	})
}

func TestService_ListByAccount(t *testing.T) {
	ctx := context.Background()

	t.Run("transfers are returned", func(t *testing.T) {
		transfers := []Transfer{{ID: big.NewInt(1)}, {ID: big.NewInt(2)}}
		r := &mockRepo{
			listByAccountMock: func(_ accountFilter) ([]transfer, error) {
				repoTransfers := make([]transfer, 0, len(transfers))
				for _, tx := range transfers {
					repoTransfers = append(repoTransfers, tx.toRepo())
				}
				return repoTransfers, nil
			},
		}
		s := NewService(&mockPublisher{}, r)

		got, gotErr := s.ListByAccount(ctx, AccountFilter{AccountID: big.NewInt(1), Limit: 10, Debits: ptrTo(true)})
		if gotErr != nil {
			t.Errorf("got %v, want nil", gotErr)
		}
		if len(got) != len(transfers) {
			t.Errorf("number of transfers doesn't match, got %d, want %d", len(got), len(transfers))
		}
	})

	t.Run("no match yields an empty, non-nil result", func(t *testing.T) {
		r := &mockRepo{
			listByAccountMock: func(_ accountFilter) ([]transfer, error) { return []transfer{}, nil },
		}
		s := NewService(&mockPublisher{}, r)

		got, gotErr := s.ListByAccount(ctx, AccountFilter{AccountID: big.NewInt(1), Limit: 10, Debits: ptrTo(true)})
		if gotErr != nil {
			t.Errorf("got %v, want nil", gotErr)
		}
		if got == nil {
			t.Error("expected an empty slice, got nil")
		}
		if len(got) != 0 {
			t.Errorf("expected no transfers, got %d", len(got))
		}
	})

	t.Run("a repository error is propagated", func(t *testing.T) {
		r := &mockRepo{
			listByAccountMock: func(_ accountFilter) ([]transfer, error) {
				return nil, errors.New("repo error")
			},
		}
		s := NewService(&mockPublisher{}, r)

		got, gotErr := s.ListByAccount(ctx, AccountFilter{AccountID: big.NewInt(1), Limit: 10, Debits: ptrTo(true)})
		if gotErr == nil {
			t.Error("expected an error, got nil")
		}
		if got != nil {
			t.Errorf("expected no transfers, got %d", len(got))
		}
	})

	t.Run("the filter reaches the repository", func(t *testing.T) {
		var got accountFilter
		r := &mockRepo{
			listByAccountMock: func(f accountFilter) ([]transfer, error) {
				got = f
				return nil, nil
			},
		}
		s := NewService(&mockPublisher{}, r)

		want := AccountFilter{
			AccountID:    big.NewInt(42),
			UserData128:  big.NewInt(43),
			UserData64:   44,
			UserData32:   45,
			Code:         46,
			TimestampMin: 47,
			TimestampMax: 48,
			Limit:        49,
			Debits:       ptrTo(true),
			Reversed:     true,
		}
		if _, err := s.ListByAccount(ctx, want); err != nil {
			t.Fatalf("expected no error, got %v", err)
		}

		// Compared field by field rather than with cmp.Diff, which panics on
		// big.Int's unexported fields.
		if got.AccountID.Cmp(want.AccountID) != 0 {
			t.Errorf("expected AccountID %s, got %s", want.AccountID, got.AccountID)
		}
		if got.UserData128.Cmp(want.UserData128) != 0 {
			t.Errorf("expected UserData128 %s, got %s", want.UserData128, got.UserData128)
		}
		if got.UserData64 != want.UserData64 {
			t.Errorf("expected UserData64 %d, got %d", want.UserData64, got.UserData64)
		}
		if got.UserData32 != want.UserData32 {
			t.Errorf("expected UserData32 %d, got %d", want.UserData32, got.UserData32)
		}
		if got.Code != want.Code {
			t.Errorf("expected Code %d, got %d", want.Code, got.Code)
		}
		if got.TimestampMin != want.TimestampMin {
			t.Errorf("expected TimestampMin %d, got %d", want.TimestampMin, got.TimestampMin)
		}
		if got.TimestampMax != want.TimestampMax {
			t.Errorf("expected TimestampMax %d, got %d", want.TimestampMax, got.TimestampMax)
		}
		if got.Limit != want.Limit {
			t.Errorf("expected Limit %d, got %d", want.Limit, got.Limit)
		}
		if !got.Debits || got.Credits || got.Reversed != want.Reversed {
			t.Errorf(
				"expected flags debits=true credits=false reversed=%t, got debits=%t credits=%t reversed=%t",
				want.Reversed, got.Debits, got.Credits, got.Reversed,
			)
		}
	})
}

func TestService_Query(t *testing.T) {
	ctx := context.Background()

	t.Run("transfers are returned", func(t *testing.T) {
		transfers := []Transfer{{ID: big.NewInt(1)}, {ID: big.NewInt(2)}}
		r := &mockRepo{
			queryMock: func(_ queryFilter) ([]transfer, error) {
				repoTransfers := make([]transfer, 0, len(transfers))
				for _, tx := range transfers {
					repoTransfers = append(repoTransfers, tx.toRepo())
				}
				return repoTransfers, nil
			},
		}
		s := NewService(&mockPublisher{}, r)

		got, gotErr := s.Query(ctx, QueryFilter{Limit: 10, Code: 1})
		if gotErr != nil {
			t.Errorf("got %v, want nil", gotErr)
		}
		if len(got) != len(transfers) {
			t.Errorf("number of transfers doesn't match, got %d, want %d", len(got), len(transfers))
		}
	})

	t.Run("no match yields an empty, non-nil result", func(t *testing.T) {
		r := &mockRepo{
			queryMock: func(_ queryFilter) ([]transfer, error) { return []transfer{}, nil },
		}
		s := NewService(&mockPublisher{}, r)

		got, gotErr := s.Query(ctx, QueryFilter{Limit: 10})
		if gotErr != nil {
			t.Errorf("got %v, want nil", gotErr)
		}
		if got == nil {
			t.Error("expected an empty slice, got nil")
		}
		if len(got) != 0 {
			t.Errorf("expected no transfers, got %d", len(got))
		}
	})

	t.Run("a repository error is propagated", func(t *testing.T) {
		r := &mockRepo{
			queryMock: func(_ queryFilter) ([]transfer, error) {
				return nil, errors.New("repo error")
			},
		}
		s := NewService(&mockPublisher{}, r)

		got, gotErr := s.Query(ctx, QueryFilter{Limit: 10})
		if gotErr == nil {
			t.Error("expected an error, got nil")
		}
		if got != nil {
			t.Errorf("expected no transfers, got %d", len(got))
		}
	})

	t.Run("the filter reaches the repository", func(t *testing.T) {
		var got queryFilter
		r := &mockRepo{
			queryMock: func(f queryFilter) ([]transfer, error) {
				got = f
				return nil, nil
			},
		}
		s := NewService(&mockPublisher{}, r)

		want := QueryFilter{
			UserData128:  big.NewInt(43),
			UserData64:   44,
			UserData32:   45,
			Ledger:       46,
			Code:         47,
			TimestampMin: 48,
			TimestampMax: 49,
			Limit:        50,
			Reversed:     true,
		}
		if _, err := s.Query(ctx, want); err != nil {
			t.Fatalf("expected no error, got %v", err)
		}

		// Compared field by field rather than with cmp.Diff, which panics on
		// big.Int's unexported fields.
		if got.UserData128.Cmp(want.UserData128) != 0 {
			t.Errorf("expected UserData128 %s, got %s", want.UserData128, got.UserData128)
		}
		if got.UserData64 != want.UserData64 {
			t.Errorf("expected UserData64 %d, got %d", want.UserData64, got.UserData64)
		}
		if got.UserData32 != want.UserData32 {
			t.Errorf("expected UserData32 %d, got %d", want.UserData32, got.UserData32)
		}
		if got.Ledger != want.Ledger {
			t.Errorf("expected Ledger %d, got %d", want.Ledger, got.Ledger)
		}
		if got.Code != want.Code {
			t.Errorf("expected Code %d, got %d", want.Code, got.Code)
		}
		if got.TimestampMin != want.TimestampMin {
			t.Errorf("expected TimestampMin %d, got %d", want.TimestampMin, got.TimestampMin)
		}
		if got.TimestampMax != want.TimestampMax {
			t.Errorf("expected TimestampMax %d, got %d", want.TimestampMax, got.TimestampMax)
		}
		if got.Limit != want.Limit {
			t.Errorf("expected Limit %d, got %d", want.Limit, got.Limit)
		}
		if got.Reversed != want.Reversed {
			t.Errorf("expected Reversed %t, got %t", want.Reversed, got.Reversed)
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
	createMock        func() (repoCreateResult, error)
	listMock          func() ([]transfer, error)
	listByAccountMock func(accountFilter) ([]transfer, error)
	queryMock         func(queryFilter) ([]transfer, error)
}

func (r mockRepo) listByAccount(_ context.Context, f accountFilter) ([]transfer, error) {
	return r.listByAccountMock(f)
}

func (r mockRepo) query(_ context.Context, f queryFilter) ([]transfer, error) {
	return r.queryMock(f)
}

func (r mockRepo) create(_ context.Context, _ []transfer) (repoCreateResult, error) {
	return r.createMock()
}

func (r mockRepo) list(_ context.Context, _ []*big.Int) ([]transfer, error) {
	return r.listMock()
}
