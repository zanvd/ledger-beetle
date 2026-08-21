package event

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"time"
)

const (
	defaultConnectMaxAttempts  = 5
	defaultConnectInitialDelay = 250 * time.Millisecond
	defaultConnectMaxDelay     = 5 * time.Second

	defaultPublishMaxAttempts  = 3
	defaultPublishInitialDelay = 100 * time.Millisecond
	defaultPublishMaxDelay     = 2 * time.Second
)

// ErrPublisherClosed reports an attempt to use a publisher that has been shut down.
var ErrPublisherClosed = errors.New("publisher is closed")

// retryWithJitter calls fn until it succeeds or maxAttempts is reached,
// backing off exponentially between attempts with full jitter (see
// https://aws.amazon.com/blogs/architecture/exponential-backoff-and-jitter/)
// so that concurrently retrying clients don't all retry in lockstep.
//
// fn is never called once ctx is done, so an already-canceled or expired
// context short-circuits immediately with ctx.Err() and no attempts.
func retryWithJitter(ctx context.Context, maxAttempts int, initialDelay, maxDelay time.Duration, fn func() error) error {
	delay := initialDelay

	var err error
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		if attempt > 1 {
			select {
			case <-time.After(jitter(delay)):
			case <-ctx.Done():
				return ctx.Err()
			}

			delay *= 2
			if delay > maxDelay {
				delay = maxDelay
			}
		}

		// fn typically performs a real network call, so never start one
		// under a context that is already done. Checking here also settles
		// the race in the select above: since select picks uniformly among
		// ready cases, a short jittered delay can win over an already-closed
		// Done channel, and cancellation is then honored here instead.
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		if err = fn(); err == nil {
			return nil
		} else if errors.Is(err, ErrPublisherClosed) {
			return err
		}
	}

	return fmt.Errorf("failed after %d attempts: %w", maxAttempts, err)
}

// jitter picks a random duration in [0, d).
func jitter(d time.Duration) time.Duration {
	if d <= 0 {
		return 0
	}
	return time.Duration(rand.Int64N(int64(d)))
}
