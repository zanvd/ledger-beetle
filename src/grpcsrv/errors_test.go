package grpcsrv

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/google/go-cmp/cmp"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/testing/protocmp"

	ledgerv1 "ledger-beetle/grpcsrv/gen/ledger/v1"
	"ledger-beetle/validation"
)

// statusDetails picks the two details every refused request carries out of a
// status, failing the test if either is missing — dropping one would leave a
// caller reading the other's shape none the wiser.
func statusDetails(t *testing.T, err error) (*ledgerv1.ValidationError, *errdetails.BadRequest) {
	t.Helper()

	st, ok := status.FromError(err)
	if !ok {
		t.Fatalf("expected a status error, got %v", err)
	}

	var vErr *ledgerv1.ValidationError
	var badReq *errdetails.BadRequest
	for _, d := range st.Details() {
		switch detail := d.(type) {
		case *ledgerv1.ValidationError:
			vErr = detail
		case *errdetails.BadRequest:
			badReq = detail
		default:
			t.Errorf("unexpected status detail %T", d)
		}
	}

	if vErr == nil {
		t.Fatal("expected a ledger.v1.ValidationError detail")
	}
	if badReq == nil {
		t.Fatal("expected a google.rpc.BadRequest detail")
	}
	return vErr, badReq
}

func assertStatus(t *testing.T, err error, code codes.Code, msg string) {
	t.Helper()

	st, ok := status.FromError(err)
	if !ok {
		t.Fatalf("expected a status error, got %v", err)
	}
	if st.Code() != code {
		t.Errorf("expected code %s, got %s", code, st.Code())
	}
	if st.Message() != msg {
		t.Errorf("expected message %q, got %q", msg, st.Message())
	}
}

// wantViolation is the part of a ledger.v1.ValidationError field violation a
// handler test cares about: which item of the batch was refused, the field it
// names, and the key a client switches on. The message is checked by the tests
// in this file, which own the shape of the detail itself.
type wantViolation struct {
	index int32
	field string
	key   string
}

// assertViolations checks the refusal carried exactly these violations, in
// order, on the ledger.v1.ValidationError detail — the one detail that keeps the
// batch index. statusDetails already proves the standard google.rpc.BadRequest
// travels alongside it. A handler that drops a violation, or reports it against
// the wrong index, leaves the caller unable to fix the request in one round trip.
func assertViolations(t *testing.T, err error, want []wantViolation) {
	t.Helper()

	vErr, _ := statusDetails(t, err)

	got := make([]wantViolation, 0, len(vErr.GetFieldViolations()))
	for _, v := range vErr.GetFieldViolations() {
		got = append(got, wantViolation{index: v.GetIndex(), field: v.GetField(), key: v.GetKey()})
	}

	if diff := cmp.Diff(want, got, cmp.AllowUnexported(wantViolation{})); diff != "" {
		t.Errorf("unexpected violations (-want +got):\n%s", diff)
	}
}

func TestNewValidationStatus_CarriesBothDetails(t *testing.T) {
	vErrs := []validation.FieldError{
		validation.NotAnInteger("id", "ID").AtIndex(2),
		validation.OutOfBoundsBits("code", "Code", 16),
	}

	err := newValidationStatus(context.Background(), vErrs)
	assertStatus(t, err, codes.InvalidArgument, validationMsg)

	gotValidation, gotBadRequest := statusDetails(t, err)

	wantValidation := &ledgerv1.ValidationError{
		FieldViolations: []*ledgerv1.FieldViolation{
			{
				Index:   2,
				Field:   "id",
				Key:     "invalid_id",
				Message: "ID should be a base 10 unsigned integer.",
			},
			{
				Index:   0,
				Field:   "code",
				Key:     "out_of_bounds_code",
				Message: "Code should be at most 16 bits.",
			},
		},
	}
	if diff := cmp.Diff(wantValidation, gotValidation, protocmp.Transform()); diff != "" {
		t.Errorf("unexpected validation detail (-want +got):\n%s", diff)
	}

	// Lossy on purpose: google.rpc.BadRequest has no field for the batch
	// index, and documents Reason as UPPER_SNAKE_CASE.
	wantBadRequest := &errdetails.BadRequest{
		FieldViolations: []*errdetails.BadRequest_FieldViolation{
			{
				Field:       "id",
				Description: "ID should be a base 10 unsigned integer.",
				Reason:      "INVALID_ID",
			},
			{
				Field:       "code",
				Description: "Code should be at most 16 bits.",
				Reason:      "OUT_OF_BOUNDS_CODE",
			},
		},
	}
	if diff := cmp.Diff(wantBadRequest, gotBadRequest, protocmp.Transform()); diff != "" {
		t.Errorf("unexpected bad request detail (-want +got):\n%s", diff)
	}
}

func TestNewFieldErrorStatus(t *testing.T) {
	fErr := validation.TooManyIDs(8189)

	err := newFieldErrorStatus(context.Background(), fErr)
	assertStatus(t, err, codes.InvalidArgument, fErr.Msg)

	gotValidation, gotBadRequest := statusDetails(t, err)

	wantValidation := &ledgerv1.ValidationError{
		FieldViolations: []*ledgerv1.FieldViolation{
			{Field: "id", Key: "too_many_ids", Message: fErr.Msg},
		},
	}
	if diff := cmp.Diff(wantValidation, gotValidation, protocmp.Transform()); diff != "" {
		t.Errorf("unexpected validation detail (-want +got):\n%s", diff)
	}

	wantBadRequest := &errdetails.BadRequest{
		FieldViolations: []*errdetails.BadRequest_FieldViolation{
			{Field: "id", Description: fErr.Msg, Reason: "TOO_MANY_IDS"},
		},
	}
	if diff := cmp.Diff(wantBadRequest, gotBadRequest, protocmp.Transform()); diff != "" {
		t.Errorf("unexpected bad request detail (-want +got):\n%s", diff)
	}
}

func TestStatusFromServiceError(t *testing.T) {
	refused := []validation.FieldError{
		validation.Zero("id", "Account ID"),
		validation.AboveMax("limit", "Limit", 8189),
	}

	tests := []struct {
		name        string
		err         error
		wantCode    codes.Code
		wantMsg     string
		wantDetails []validation.FieldError
	}{
		{
			name:        "a refused request names every field at once",
			err:         validation.NewError(refused),
			wantCode:    codes.InvalidArgument,
			wantMsg:     validationMsg,
			wantDetails: refused,
		},
		{
			name:        "a wrapped validation error is still recognised",
			err:         fmt.Errorf("error listing accounts: %w", validation.NewError(refused)),
			wantCode:    codes.InvalidArgument,
			wantMsg:     validationMsg,
			wantDetails: refused,
		},
		{
			name:     "anything else is internal",
			err:      errors.New("connection refused"),
			wantCode: codes.Internal,
			wantMsg:  "error listing accounts",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := statusFromServiceError(context.Background(), tt.err, "error listing accounts")
			assertStatus(t, err, tt.wantCode, tt.wantMsg)

			if tt.wantDetails == nil {
				st, _ := status.FromError(err)
				if len(st.Details()) != 0 {
					t.Errorf("expected no details on an internal error, got %v", st.Details())
				}
				return
			}

			gotValidation, _ := statusDetails(t, err)
			if diff := cmp.Diff(newProtoValidationError(tt.wantDetails), gotValidation, protocmp.Transform()); diff != "" {
				t.Errorf("unexpected validation detail (-want +got):\n%s", diff)
			}
		})
	}
}

func TestStatusFromListIDsError(t *testing.T) {
	tests := []struct {
		name       string
		err        error
		wantCode   codes.Code
		wantMsg    string
		wantDetail *validation.FieldError
	}{
		{
			name:       "the first field error becomes the message",
			err:        validation.NewError([]validation.FieldError{validation.MissingIDs()}),
			wantCode:   codes.InvalidArgument,
			wantMsg:    "no ID provided",
			wantDetail: ptrTo(validation.MissingIDs()),
		},
		{
			name: "only the first of several is reported",
			err: validation.NewError([]validation.FieldError{
				validation.TooManyIDs(8189),
				validation.Zero("id", "ID"),
			}),
			wantCode:   codes.InvalidArgument,
			wantMsg:    validation.TooManyIDs(8189).Msg,
			wantDetail: ptrTo(validation.TooManyIDs(8189)),
		},
		{
			name:     "a validation error with no fields is internal",
			err:      validation.NewError(nil),
			wantCode: codes.Internal,
			wantMsg:  "error listing accounts",
		},
		{
			name:     "anything else is internal",
			err:      errors.New("connection refused"),
			wantCode: codes.Internal,
			wantMsg:  "error listing accounts",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := statusFromListIDsError(context.Background(), tt.err, "error listing accounts")
			assertStatus(t, err, tt.wantCode, tt.wantMsg)

			if tt.wantDetail == nil {
				st, _ := status.FromError(err)
				if len(st.Details()) != 0 {
					t.Errorf("expected no details on an internal error, got %v", st.Details())
				}
				return
			}

			gotValidation, _ := statusDetails(t, err)
			want := newProtoValidationError([]validation.FieldError{*tt.wantDetail})
			if diff := cmp.Diff(want, gotValidation, protocmp.Transform()); diff != "" {
				t.Errorf("unexpected validation detail (-want +got):\n%s", diff)
			}
		})
	}
}

func TestNewValidationStatus_NoFieldErrors(t *testing.T) {
	err := newValidationStatus(context.Background(), nil)
	assertStatus(t, err, codes.InvalidArgument, validationMsg)

	gotValidation, gotBadRequest := statusDetails(t, err)
	if len(gotValidation.GetFieldViolations()) != 0 {
		t.Errorf("expected no violations, got %v", gotValidation.GetFieldViolations())
	}
	if len(gotBadRequest.GetFieldViolations()) != 0 {
		t.Errorf("expected no violations, got %v", gotBadRequest.GetFieldViolations())
	}
}
