package validation

import (
	"errors"
	"fmt"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestConstructors(t *testing.T) {
	tests := []struct {
		name string
		got  FieldError
		want FieldError
	}{
		{
			name: "not an integer",
			got:  NotAnInteger("amount", "Amount"),
			want: FieldError{
				Field: "amount",
				Key:   "invalid_amount",
				Msg:   "Amount should be a base 10 unsigned integer.",
			},
		},
		{
			name: "not an integer of a given width",
			got:  NotAnIntegerOfBits("code", "Code", 16),
			want: FieldError{
				Field: "code",
				Key:   "invalid_code",
				Msg:   "Code should be a base 10 unsigned integer of at most 16 bits.",
			},
		},
		{
			name: "not a bool",
			got:  NotABool("reversed", "Reversed"),
			want: FieldError{
				Field: "reversed",
				Key:   "invalid_reversed",
				Msg:   "Reversed should be a boolean.",
			},
		},
		{
			name: "out of bounds for the field's width",
			got:  OutOfBoundsBits("user_data_128", "User data 128", 128),
			want: FieldError{
				Field: "user_data_128",
				Key:   "out_of_bounds_user_data_128",
				Msg:   "User data 128 should be at most 128 bits.",
			},
		},
		{
			name: "negative",
			got:  Negative("timestamp", "Timestamp"),
			want: FieldError{
				Field: "timestamp",
				Key:   "negative_timestamp",
				Msg:   "Timestamp should not be negative.",
			},
		},
		{
			name: "zero",
			got:  Zero("id", "Account ID"),
			want: FieldError{
				Field: "id",
				Key:   "zero_id",
				Msg:   "Account ID should not be zero.",
			},
		},
		{
			name: "above the maximum",
			got:  AboveMax("limit", "Limit", 8189),
			want: FieldError{
				Field: "limit",
				Key:   "out_of_bounds_limit",
				Msg:   "Limit should be at most 8189.",
			},
		},
		{
			name: "missing timestamp",
			got:  MissingTimestamp(),
			want: FieldError{
				Field: "timestamp",
				Key:   "missing_timestamp",
				Msg:   "Timestamp is required, and must not be zero, when the imported flag is set.",
			},
		},
		{
			name: "unexpected timestamp",
			got:  UnexpectedTimestamp(),
			want: FieldError{
				Field: "timestamp",
				Key:   "unexpected_timestamp",
				Msg:   "Timestamp may only be set when the imported flag is set.",
			},
		},
		{
			name: "mixed imported batch",
			got:  MixedImportedBatch(),
			want: FieldError{
				Field: "flags.imported",
				Key:   "mixed_imported_batch",
				Msg:   "Every item of a create request must either all set the imported flag or all leave it unset.",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.got != tt.want {
				t.Errorf("got %+v, want %+v", tt.got, tt.want)
			}
		})
	}
}

func TestIndexIsTheCallersToSet(t *testing.T) {
	all := []FieldError{
		NotAnInteger("amount", "Amount"),
		NotAnIntegerOfBits("code", "Code", 16),
		NotABool("reversed", "Reversed"),
		OutOfBoundsBits("amount", "Amount", 128),
		Negative("amount", "Amount"),
		Zero("id", "Account ID"),
		AboveMax("limit", "Limit", 8189),
		MissingTimestamp(),
		UnexpectedTimestamp(),
		MixedImportedBatch(),
	}

	for _, vErr := range all {
		if vErr.Index != 0 {
			t.Errorf("%s: expected a zero index, got %d", vErr.Key, vErr.Index)
		}
		if got := vErr.AtIndex(3); got.Index != 3 {
			t.Errorf("%s: expected index 3, got %d", vErr.Key, got.Index)
		}
		if vErr.Index != 0 {
			t.Errorf("%s: AtIndex mutated its receiver", vErr.Key)
		}
	}
}

func TestError(t *testing.T) {
	t.Run("carries every field error through", func(t *testing.T) {
		fErrs := []FieldError{
			MissingTimestamp().AtIndex(0),
			MixedImportedBatch().AtIndex(1),
		}

		err := NewError(fErrs)
		if diff := cmp.Diff(fErrs, err.FieldErrors); diff != "" {
			t.Errorf("field errors mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("names the failed rules in its message", func(t *testing.T) {
		err := NewError([]FieldError{MissingTimestamp(), MixedImportedBatch()})

		want := "validation failed: missing_timestamp, mixed_imported_batch"
		if err.Error() != want {
			t.Errorf("got %q, want %q", err.Error(), want)
		}
	})

	t.Run("is recognisable through errors.As", func(t *testing.T) {
		wrapped := fmt.Errorf("creating accounts: %w", NewError([]FieldError{MissingTimestamp()}))

		var vErr *Error
		if !errors.As(wrapped, &vErr) {
			t.Fatalf("expected a *validation.Error, got %v", wrapped)
		}
		if len(vErr.FieldErrors) != 1 {
			t.Errorf("got %d field errors, want 1", len(vErr.FieldErrors))
		}
	})
}
