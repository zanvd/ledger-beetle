package event

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestRetryWithJitter(t *testing.T) {
	ctx := context.Background()

	t.Run("succeeds without retrying when fn succeeds", func(t *testing.T) {
		attempts := 0
		fn := func() error {
			attempts++
			return nil
		}

		if err := retryWithJitter(ctx, 5, time.Millisecond, time.Millisecond, fn); err != nil {
			t.Fatalf("got %v error, want nil error", err)
		}
		if attempts != 1 {
			t.Errorf("got %d attempts, want 1", attempts)
		}
	})
	t.Run("retries until fn succeeds", func(t *testing.T) {
		attempts := 0
		fn := func() error {
			attempts++
			if attempts < 3 {
				return errors.New("connection refused")
			}
			return nil
		}

		if err := retryWithJitter(ctx, 5, time.Millisecond, time.Millisecond, fn); err != nil {
			t.Fatalf("got %v error, want nil error", err)
		}
		if attempts != 3 {
			t.Errorf("got %d attempts, want 3", attempts)
		}
	})
	t.Run("gives up after the max attempts and returns the last error", func(t *testing.T) {
		attempts := 0
		fn := func() error {
			attempts++
			return errors.New("connection refused")
		}

		err := retryWithJitter(ctx, 3, time.Millisecond, time.Millisecond, fn)
		if err == nil {
			t.Fatal("got nil error, want an error")
		}
		if attempts != 3 {
			t.Errorf("got %d attempts, want 3", attempts)
		}
	})
	t.Run("stops retrying when the context is canceled", func(t *testing.T) {
		cancelCtx, cancel := context.WithCancel(ctx)
		attempts := 0
		fn := func() error {
			attempts++
			if attempts == 1 {
				cancel()
			}
			return errors.New("connection refused")
		}

		err := retryWithJitter(cancelCtx, 5, time.Millisecond, time.Millisecond, fn)
		if err == nil {
			t.Fatal("got nil error, want an error")
		}
		if attempts != 1 {
			t.Errorf("got %d attempts, want 1", attempts)
		}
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
