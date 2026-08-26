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
		Debits:       true,
		Credits:      true,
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
