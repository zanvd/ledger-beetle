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

		got, gotErr := s.ListByAccount(ctx, AccountFilter{AccountID: big.NewInt(1), Limit: 10, Debits: true})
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

		got, gotErr := s.ListByAccount(ctx, AccountFilter{AccountID: big.NewInt(1), Limit: 10, Debits: true})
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

		got, gotErr := s.ListByAccount(ctx, AccountFilter{AccountID: big.NewInt(1), Limit: 10, Debits: true})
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
			Debits:       true,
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
		if got.Debits != want.Debits || got.Credits != want.Credits || got.Reversed != want.Reversed {
			t.Errorf(
				"expected flags debits=%t credits=%t reversed=%t, got debits=%t credits=%t reversed=%t",
				want.Debits, want.Credits, want.Reversed, got.Debits, got.Credits, got.Reversed,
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
