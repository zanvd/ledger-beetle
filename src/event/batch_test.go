package event

import (
	"context"
	"encoding/json"
	"errors"
	"math/big"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// batchItem stands in for the domain types (accounts, transfers) a Batch
// publishes. failMarshal lets a test force a marshal error for one item
// without affecting the others.
type batchItem struct {
	ID          *big.Int
	Name        string
	failMarshal bool
}

func (i batchItem) MarshalJSON() ([]byte, error) {
	if i.failMarshal {
		return nil, errors.New("marshal failed")
	}
	// Shed MarshalJSON so this doesn't recurse.
	type item batchItem
	return json.Marshal(item(i))
}

func batchItemID(i batchItem) *big.Int { return i.ID }

type mockPublisher struct {
	publishMock func(ctx context.Context, dest string, payload []byte) error
}

func (p *mockPublisher) Publish(ctx context.Context, dest string, payload []byte) error {
	if p.publishMock == nil {
		return nil
	}
	return p.publishMock(ctx, dest, payload)
}

func TestBatch_Go(t *testing.T) {
	t.Run("items are published to the configured destination", func(t *testing.T) {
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
			b := NewBatch(p, "item.create", "item", batchItemID)

			want := []batchItem{
				{ID: big.NewInt(1), Name: "one"},
				{ID: big.NewInt(2), Name: "two"},
			}
			b.Go(context.Background(), want)

			synctest.Wait() // let the publish goroutine drain into calls
			for i := range want {
				select {
				case c := <-calls:
					if c.dest != "item.create" {
						t.Errorf("call %d: got dest %q, want %q", i, c.dest, "item.create")
					}
					var published batchItem
					if err := json.Unmarshal(c.payload, &published); err != nil {
						t.Fatalf("call %d: failed to unmarshal payload: %v", i, err)
					}
					if published.ID.Cmp(want[i].ID) != 0 || published.Name != want[i].Name {
						t.Errorf("call %d: got published item %+v, want %+v", i, published, want[i])
					}
				default:
					t.Fatalf("no publish call recorded for index %d", i)
				}
			}
		})
	})
	t.Run("publishing does not block the caller", func(t *testing.T) {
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
			b := NewBatch(p, "item.create", "item", batchItemID)

			// Go returns even though the publish below is still blocked.
			b.Go(context.Background(), []batchItem{{ID: big.NewInt(1)}})

			synctest.Wait()
			select {
			case <-called:
			default:
				t.Fatal("Publish was not called")
			}

			close(release)
		})
	})
	t.Run("nothing is published for an empty batch", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			called := false
			p := &mockPublisher{
				publishMock: func(context.Context, string, []byte) error {
					called = true
					return nil
				},
			}
			b := NewBatch(p, "item.create", "item", batchItemID)

			b.Go(context.Background(), nil)

			synctest.Wait()
			if called {
				t.Error("Publish was called for an empty batch")
			}
			if err := b.Wait(context.Background()); err != nil {
				t.Errorf("got %v error, want nil error", err)
			}
		})
	})
	t.Run("a publish error does not stop the rest of the batch", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			calls := make(chan []byte, 3)
			p := &mockPublisher{
				publishMock: func(_ context.Context, _ string, payload []byte) error {
					calls <- payload
					return errors.New("publish failed")
				},
			}
			b := NewBatch(p, "item.create", "item", batchItemID)

			b.Go(context.Background(), []batchItem{
				{ID: big.NewInt(1)},
				{ID: big.NewInt(2)},
				{ID: big.NewInt(3)},
			})

			synctest.Wait()
			if got := len(calls); got != 3 {
				t.Errorf("got %d publish calls, want 3", got)
			}
		})
	})
	t.Run("a marshal error skips only the offending item", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			calls := make(chan []byte, 3)
			p := &mockPublisher{
				publishMock: func(_ context.Context, _ string, payload []byte) error {
					calls <- payload
					return nil
				},
			}
			b := NewBatch(p, "item.create", "item", batchItemID)

			b.Go(context.Background(), []batchItem{
				{ID: big.NewInt(1), Name: "one"},
				{ID: big.NewInt(2), Name: "two", failMarshal: true},
				{ID: big.NewInt(3), Name: "three"},
			})

			synctest.Wait()
			if got := len(calls); got != 2 {
				t.Fatalf("got %d publish calls, want 2", got)
			}
			for _, wantName := range []string{"one", "three"} {
				var published batchItem
				if err := json.Unmarshal(<-calls, &published); err != nil {
					t.Fatalf("failed to unmarshal payload: %v", err)
				}
				if published.Name != wantName {
					t.Errorf("got published item %q, want %q", published.Name, wantName)
				}
			}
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
			b := NewBatch(p, "item.create", "item", batchItemID)

			b.Go(context.Background(), []batchItem{{ID: big.NewInt(1)}})

			synctest.Wait()
			select {
			case <-panicked:
			default:
				t.Fatal("Publish was not called")
			}

			// The recover must still release the in-flight accounting,
			// otherwise a panic would wedge Wait until its context expires.
			if err := b.Wait(context.Background()); err != nil {
				t.Errorf("got %v error after a recovered panic, want nil error", err)
			}
		})
	})
	t.Run("publishing outlives the caller's context but keeps its values", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			type ctxKey struct{}
			release := make(chan struct{})
			gotCtx := make(chan context.Context, 1)
			p := &mockPublisher{
				publishMock: func(ctx context.Context, _ string, _ []byte) error {
					<-release
					gotCtx <- ctx
					return nil
				},
			}
			b := NewBatch(p, "item.create", "item", batchItemID)

			ctx, cancel := context.WithCancel(context.WithValue(context.Background(), ctxKey{}, "value"))
			b.Go(ctx, []batchItem{{ID: big.NewInt(1)}})

			// The request that produced the item is over, but the item is
			// already committed, so publishing it must still go ahead.
			cancel()
			close(release)

			synctest.Wait()
			select {
			case got := <-gotCtx:
				if err := got.Err(); err != nil {
					t.Errorf("got publish context error %v, want nil", err)
				}
				if v := got.Value(ctxKey{}); v != "value" {
					t.Errorf("got context value %v, want %q", v, "value")
				}
			default:
				t.Fatal("Publish was not called")
			}
		})
	})
}

func TestBatch_Wait(t *testing.T) {
	t.Run("waits for an in-flight publish to finish", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			release := make(chan struct{})
			p := &mockPublisher{
				publishMock: func(context.Context, string, []byte) error {
					<-release
					return nil
				},
			}
			b := NewBatch(p, "item.create", "item", batchItemID)

			b.Go(context.Background(), []batchItem{{ID: big.NewInt(1)}})

			waitErr := make(chan error, 1)
			go func() { waitErr <- b.Wait(context.Background()) }()

			synctest.Wait() // let Wait settle onto its wg.Wait/ctx.Done select
			select {
			case err := <-waitErr:
				t.Fatalf("Wait returned %v before the in-flight publish finished", err)
			default:
			}

			close(release)
			synctest.Wait() // let the publish, then Wait, run to completion
			select {
			case err := <-waitErr:
				if err != nil {
					t.Errorf("got %v error, want nil error", err)
				}
			default:
				t.Fatal("Wait did not return after the in-flight publish finished")
			}
		})
	})
	t.Run("waits for every batch started by Go", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			release := make(chan struct{})
			p := &mockPublisher{
				publishMock: func(context.Context, string, []byte) error {
					<-release
					return nil
				},
			}
			b := NewBatch(p, "item.create", "item", batchItemID)

			b.Go(context.Background(), []batchItem{{ID: big.NewInt(1)}})
			b.Go(context.Background(), []batchItem{{ID: big.NewInt(2)}})

			waitErr := make(chan error, 1)
			go func() { waitErr <- b.Wait(context.Background()) }()

			synctest.Wait()
			select {
			case err := <-waitErr:
				t.Fatalf("Wait returned %v with publishes still in flight", err)
			default:
			}

			close(release)
			synctest.Wait()
			select {
			case err := <-waitErr:
				if err != nil {
					t.Errorf("got %v error, want nil error", err)
				}
			default:
				t.Fatal("Wait did not return after both batches finished")
			}
		})
	})
	t.Run("returns an error naming the item type if the context expires first", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			release := make(chan struct{})
			defer close(release)
			p := &mockPublisher{
				publishMock: func(context.Context, string, []byte) error {
					<-release
					return nil
				},
			}
			b := NewBatch(p, "item.create", "widget", batchItemID)

			b.Go(context.Background(), []batchItem{{ID: big.NewInt(1)}})

			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
			defer cancel()

			err := b.Wait(ctx)
			if err == nil {
				t.Fatal("got nil error, want an error")
			}
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("got %v, want it to wrap context.DeadlineExceeded", err)
			}
			if !strings.Contains(err.Error(), "widget") {
				t.Errorf("got %q, want it to name the item type %q", err.Error(), "widget")
			}
		})
	})
	t.Run("returns immediately when nothing is in flight", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			b := NewBatch(&mockPublisher{}, "item.create", "item", batchItemID)

			if err := b.Wait(context.Background()); err != nil {
				t.Errorf("got %v error, want nil error", err)
			}
		})
	})
}
