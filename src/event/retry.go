package event

import (
	"context"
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

// retryWithJitter calls fn until it succeeds or maxAttempts is reached,
// backing off exponentially between attempts with full jitter (see
// https://aws.amazon.com/blogs/architecture/exponential-backoff-and-jitter/)
// so that concurrently retrying clients don't all retry in lockstep.
func retryWithJitter(ctx context.Context, maxAttempts int, initialDelay, maxDelay time.Duration, fn func() error) error {
	delay := initialDelay

	var err error
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		if err = fn(); err == nil {
			return nil
		}
		if attempt == maxAttempts {
			break
		}

		// Check ctx.Done() non-blockingly first: if it's already closed,
		// select below could otherwise race it against the timer and,
		// since select picks uniformly among ready cases, occasionally
		// choose to wait out the timer instead of honoring cancellation.
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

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

	return fmt.Errorf("failed after %d attempts: %w", maxAttempts, err)
}

// jitter picks a random duration in [0, d).
func jitter(d time.Duration) time.Duration {
	if d <= 0 {
		return 0
	}
	return time.Duration(rand.Int64N(int64(d)))
}
