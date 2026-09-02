package validation

import (
	"fmt"
	"math/big"
	"strings"
)

// FieldError describes a single field failing validation.
//
// Field is the field's name as the caller spells it ("user_data_128"), Key a
// stable machine-readable reason ("invalid_user_data_128") a client can switch
// on without parsing prose, and Msg that same reason as a sentence.
//
// Index identifies which item of a batch request (e.g. a create carrying
// several accounts) the error belongs to, so a client can attribute it to the
// right item even when the rest of the batch is valid. It stays zero for a
// request that is not a batch, and is filled in by whoever knows the item's
// position — a constructor below only sets it when the rule is about the item's
// place in the batch to begin with.
type FieldError struct {
	Index int
	Field string
	Key   string
	Msg   string
}

// AtIndex attributes the error to item index of a batch request.
func (e FieldError) AtIndex(index int) FieldError {
	e.Index = index
	return e
}

type Error struct {
	FieldErrors []FieldError
}

func NewError(fieldErrors []FieldError) *Error {
	return &Error{FieldErrors: fieldErrors}
}

func (e *Error) Error() string {
	keys := make([]string, 0, len(e.FieldErrors))
	for _, fErr := range e.FieldErrors {
		keys = append(keys, fErr.Key)
	}
	return fmt.Sprintf("validation failed: %s", strings.Join(keys, ", "))
}

func Uint128(v *big.Int, field string, name string) *FieldError {
	if v == nil {
		return nil
	}
	switch {
	case v.BitLen() > 128:
		fErr := OutOfBoundsBits(field, name, 128)
		return &fErr
	case v.Sign() < 0:
		fErr := Negative(field, name)
		return &fErr
	}
	return nil
}

func NotAnInteger(field string, name string) FieldError {
	return FieldError{
		Field: field,
		Key:   fmt.Sprintf("invalid_%s", field),
		Msg:   fmt.Sprintf("%s should be a base 10 unsigned integer.", name),
	}
}

func NotAnIntegerOfBits(field string, name string, bits int) FieldError {
	return FieldError{
		Field: field,
		Key:   fmt.Sprintf("invalid_%s", field),
		Msg:   fmt.Sprintf("%s should be a base 10 unsigned integer of at most %d bits.", name, bits),
	}
}

func NotABool(field string, name string) FieldError {
	return FieldError{
		Field: field,
		Key:   fmt.Sprintf("invalid_%s", field),
		Msg:   fmt.Sprintf("%s should be a boolean.", name),
	}
}

func OutOfBoundsBits(field string, name string, bits int) FieldError {
	return FieldError{
		Field: field,
		Key:   fmt.Sprintf("out_of_bounds_%s", field),
		Msg:   fmt.Sprintf("%s should be at most %d bits.", name, bits),
	}
}

func Negative(field string, name string) FieldError {
	return FieldError{
		Field: field,
		Key:   fmt.Sprintf("negative_%s", field),
		Msg:   fmt.Sprintf("%s should not be negative.", name),
	}
}

func Zero(field string, name string) FieldError {
	return FieldError{
		Field: field,
		Key:   fmt.Sprintf("zero_%s", field),
		Msg:   fmt.Sprintf("%s should not be zero.", name),
	}
}

func AboveMax(field string, name string, max uint64) FieldError {
	return FieldError{
		Field: field,
		Key:   fmt.Sprintf("out_of_bounds_%s", field),
		Msg:   fmt.Sprintf("%s should be at most %d.", name, max),
	}
}

func MissingIDs() FieldError {
	return FieldError{
		Field: "id",
		Key:   "missing_id",
		Msg:   "no ID provided",
	}
}

func TooManyIDs(max int) FieldError {
	return FieldError{
		Field: "id",
		Key:   "too_many_ids",
		Msg:   fmt.Sprintf("at most %d IDs may be requested at once", max),
	}
}

// MissingTimestamp reports a create item that sets the imported flag without
// the timestamp that flag requires: an imported event commits at the
// timestamp the caller supplies, so there is nothing to commit it at.
func MissingTimestamp() FieldError {
	return FieldError{
		Field: "timestamp",
		Key:   "missing_timestamp",
		Msg:   "Timestamp is required, and must not be zero, when the imported flag is set.",
	}
}

// UnexpectedTimestamp reports a create item carrying a timestamp without the
// imported flag: a normal create takes its timestamp from the cluster clock,
// and TigerBeetle refuses a non-zero one outright.
func UnexpectedTimestamp() FieldError {
	return FieldError{
		Field: "timestamp",
		Key:   "unexpected_timestamp",
		Msg:   "Timestamp may only be set when the imported flag is set.",
	}
}

// MixedImportedBatch reports a create item disagreeing with the rest of its
// request about the imported flag, which TigerBeetle requires every event of
// one request to agree on.
func MixedImportedBatch() FieldError {
	return FieldError{
		Field: "flags.imported",
		Key:   "mixed_imported_batch",
		Msg:   "Every item of a create request must either all set the imported flag or all leave it unset.",
	}
}
