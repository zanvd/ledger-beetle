package event

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

func TestRetryWithJitter(t *testing.T) {
	t.Run("succeeds without retrying when fn succeeds", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			attempts := 0
			fn := func() error {
				attempts++
				return nil
			}

			start := time.Now()
			if err := retryWithJitter(t.Context(), 5, defaultConnectInitialDelay, defaultConnectMaxDelay, fn); err != nil {
				t.Fatalf("got %v error, want nil error", err)
			}
			if attempts != 1 {
				t.Errorf("got %d attempts, want 1", attempts)
			}
			// The first attempt is made immediately, without any backoff.
			if elapsed := time.Since(start); elapsed != 0 {
				t.Errorf("got %v elapsed, want 0", elapsed)
			}
		})
	})
	t.Run("retries until fn succeeds", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			attempts := 0
			fn := func() error {
				attempts++
				if attempts < 3 {
					return errors.New("connection refused")
				}
				return nil
			}

			start := time.Now()
			if err := retryWithJitter(t.Context(), 5, defaultConnectInitialDelay, defaultConnectMaxDelay, fn); err != nil {
				t.Fatalf("got %v error, want nil error", err)
			}
			if attempts != 3 {
				t.Errorf("got %d attempts, want 3", attempts)
			}
			// Two backoffs, of jitter(250ms) and jitter(500ms) respectively.
			if elapsed, max := time.Since(start), 750*time.Millisecond; elapsed >= max {
				t.Errorf("got %v elapsed, want less than %v", elapsed, max)
			}
		})
	})
	t.Run("gives up after the max attempts and returns the last error", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			attempts := 0
			fn := func() error {
				attempts++
				return errors.New("connection refused")
			}

			err := retryWithJitter(t.Context(), 3, defaultConnectInitialDelay, defaultConnectMaxDelay, fn)
			if err == nil {
				t.Fatal("got nil error, want an error")
			}
			if attempts != 3 {
				t.Errorf("got %d attempts, want 3", attempts)
			}
		})
	})
	t.Run("does not call fn when the context is already canceled", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			canceledCtx, cancel := context.WithCancel(t.Context())
			cancel()

			attempts := 0
			fn := func() error {
				attempts++
				return nil
			}

			start := time.Now()
			err := retryWithJitter(canceledCtx, 5, defaultConnectInitialDelay, defaultConnectMaxDelay, fn)
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("got %v, want it to wrap context.Canceled", err)
			}
			if attempts != 0 {
				t.Errorf("got %d attempts, want 0", attempts)
			}
			// No attempt was made, so no backoff should have been waited out.
			if elapsed := time.Since(start); elapsed != 0 {
				t.Errorf("got %v elapsed, want 0", elapsed)
			}
		})
	})
	t.Run("does not call fn when the context deadline has already passed", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			expiredCtx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			time.Sleep(2 * time.Second)

			attempts := 0
			fn := func() error {
				attempts++
				return nil
			}

			start := time.Now()
			err := retryWithJitter(expiredCtx, 5, defaultConnectInitialDelay, defaultConnectMaxDelay, fn)
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("got %v, want it to wrap context.DeadlineExceeded", err)
			}
			if attempts != 0 {
				t.Errorf("got %d attempts, want 0", attempts)
			}
			// No attempt was made, so no backoff should have been waited out.
			if elapsed := time.Since(start); elapsed != 0 {
				t.Errorf("got %v elapsed, want 0", elapsed)
			}
		})
	})
	t.Run("stops retrying when fn returns ErrPublisherClosed", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			attempts := 0
			fn := func() error {
				attempts++
				return ErrPublisherClosed
			}

			start := time.Now()
			err := retryWithJitter(t.Context(), 5, defaultConnectInitialDelay, defaultConnectMaxDelay, fn)
			if !errors.Is(err, ErrPublisherClosed) {
				t.Fatalf("got %v, want it to wrap ErrPublisherClosed", err)
			}
			if attempts != 1 {
				t.Errorf("got %d attempts, want 1", attempts)
			}
			// A closed publisher won't open back up on the next attempt, so
			// this must not wait out a backoff before giving up.
			if elapsed := time.Since(start); elapsed != 0 {
				t.Errorf("got %v elapsed, want 0", elapsed)
			}
		})
	})
	t.Run("stops retrying when the context is canceled", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			cancelCtx, cancel := context.WithCancel(t.Context())
			attempts := 0
			fn := func() error {
				attempts++
				if attempts == 1 {
					cancel()
				}
				return errors.New("connection refused")
			}

			err := retryWithJitter(cancelCtx, 5, defaultConnectInitialDelay, defaultConnectMaxDelay, fn)
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("got %v, want it to wrap context.Canceled", err)
			}
			if attempts != 1 {
				t.Errorf("got %d attempts, want 1", attempts)
			}
		})
	})
}

func TestJitter(t *testing.T) {
	t.Run("returns zero for a non-positive duration", func(t *testing.T) {
		if got := jitter(0); got != 0 {
			t.Errorf("got %v, want 0", got)
		}
		if got := jitter(-time.Second); got != 0 {
			t.Errorf("got %v, want 0", got)
		}
	})
	t.Run("returns a value within [0, d)", func(t *testing.T) {
		d := 250 * time.Millisecond
		for range 100 {
			got := jitter(d)
			if got < 0 || got >= d {
				t.Fatalf("got %v, want a value in [0, %v)", got, d)
			}
		}
	})
}
