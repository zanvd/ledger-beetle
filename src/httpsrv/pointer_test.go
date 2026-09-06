package httpsrv

import (
	"testing"
)

func TestDerefOr(t *testing.T) {
	t.Run("string", func(t *testing.T) {
		t.Run("returns value when pointer is non-nil", func(t *testing.T) {
			s := "hello"
			if got := derefOr(&s, "fallback"); got != "hello" {
				t.Errorf("got %q, want %q", got, "hello")
			}
		})
		t.Run("returns fallback when pointer is nil", func(t *testing.T) {
			var s *string
			if got := derefOr(s, "fallback"); got != "fallback" {
				t.Errorf("got %q, want %q", got, "fallback")
			}
		})
		t.Run("returns zero value string when pointer is nil and fallback is empty", func(t *testing.T) {
			var s *string
			if got := derefOr(s, ""); got != "" {
				t.Errorf("got %q, want %q", got, "")
			}
		})
	})

	t.Run("int", func(t *testing.T) {
		t.Run("returns value when pointer is non-nil", func(t *testing.T) {
			v := 7
			if got := derefOr(&v, 0); got != 7 {
				t.Errorf("got %d, want %d", got, 7)
			}
		})
		t.Run("returns fallback when pointer is nil", func(t *testing.T) {
			var v *int
			if got := derefOr(v, 0); got != 0 {
				t.Errorf("got %d, want %d", got, 0)
			}
		})
	})

	t.Run("uint64", func(t *testing.T) {
		t.Run("returns value when pointer is non-nil", func(t *testing.T) {
			v := uint64(42)
			if got := derefOr(&v, uint64(0)); got != 42 {
				t.Errorf("got %d, want %d", got, 42)
			}
		})
		t.Run("returns fallback when pointer is nil", func(t *testing.T) {
			var v *uint64
			if got := derefOr(v, uint64(99)); got != 99 {
				t.Errorf("got %d, want %d", got, 99)
			}
		})
	})

	t.Run("pointer to pointer", func(t *testing.T) {
		t.Run("returns inner pointer when outer is non-nil", func(t *testing.T) {
			s := "deep"
			inner := &s
			if got := derefOr(&inner, nil); got != inner {
				t.Errorf("got %v, want %v", got, inner)
			}
		})
		t.Run("returns nil fallback when outer is nil", func(t *testing.T) {
			var p **string
			if got := derefOr(p, nil); got != nil {
				t.Errorf("got %v, want nil", got)
			}
		})
	})
}
