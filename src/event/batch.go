package event

import (
	"context"
	"encoding/json"
	"fmt"
	"math/big"
	"sync"

	"ledger-beetle/logging"
)

type Publisher interface {
	Publish(context.Context, string, []byte) error
}

// Batch publishes JSON-marshaled items of type T to a fixed destination
// from a background goroutine, tracking the publishes still in flight so
// that shutdown can drain them.
type Batch[T any] struct {
	publisher Publisher
	dest      string
	noun      string
	id        func(T) *big.Int
	wg        sync.WaitGroup
}

// NewBatch returns a Batch publishing to dest. noun names the item type in
// log records, and id must return the item's ID, also for log context.
func NewBatch[T any](p Publisher, dest, noun string, id func(T) *big.Int) *Batch[T] {
	return &Batch[T]{
		publisher: p,
		dest:      dest,
		noun:      noun,
		id:        id,
	}
}

// Go publishes items from a background goroutine and returns immediately,
// so that publishing never blocks the caller's request path.
//
// The goroutine deliberately outlives ctx's cancellation — the items it
// publishes are already committed, so they must still be published once the
// request that produced them is done.
// Use Wait to bound how long those goroutines may run for.
//
// An item that fails to marshal or publish is logged and skipped, leaving
// the rest of the batch to be attempted, and a panic is recovered so that
// one bad item can neither take the process down nor wedge Wait.
func (b *Batch[T]) Go(ctx context.Context, items []T) {
	logger := logging.LoggerFromContext(ctx)

	b.wg.Add(1)
	go func(pubCtx context.Context, items []T) {
		defer b.wg.Done()
		defer func() {
			if r := recover(); r != nil {
				logger.ErrorContext(pubCtx, "panic while publishing events", "type", b.noun, "panic", r)
			}
		}()

		for i := range items {
			payload, err := json.Marshal(items[i])
			if err != nil {
				logger.ErrorContext(pubCtx, "error marshaling event", "type", b.noun, "id", b.id(items[i]), "error", err)
				continue
			}
			if err := b.publisher.Publish(pubCtx, b.dest, payload); err != nil {
				logger.ErrorContext(pubCtx, "error publishing event", "type", b.noun, "id", b.id(items[i]), "error", err)
			}
		}
	}(context.WithoutCancel(ctx), items)
}

func (b *Batch[T]) Wait(ctx context.Context) error {
	done := make(chan struct{})
	go func() {
		b.wg.Wait()
		close(done)
	}()

	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("timed out waiting for %s publishes to finish: %w", b.noun, ctx.Err())
	}
}
