package transfer

import (
	"context"
	"encoding/json"
	"errors"
	"math/big"
	"testing"
	"testing/synctest"
	"time"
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
	createMock func() (repoCreateResult, error)
	listMock   func() ([]transfer, error)
}

func (r mockRepo) create(_ context.Context, _ []transfer) (repoCreateResult, error) {
	return r.createMock()
}

func (r mockRepo) list(_ context.Context, _ []*big.Int) ([]transfer, error) {
	return r.listMock()
}
