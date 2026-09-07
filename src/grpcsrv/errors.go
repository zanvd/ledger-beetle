package grpcsrv

import (
	"context"
	"errors"
	"strings"

	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	ledgerv1 "ledger-beetle/grpcsrv/gen/ledger/v1"
	"ledger-beetle/logging"
	"ledger-beetle/validation"
)

const validationMsg = "failed to validate request"

// newProtoValidationError restates the violations losslessly. A gRPC status
// message is a single string, so unlike the HTTP's JSON body it has
// nowhere to put the machine-readable key or the batch index; this detail is
// where they survive.
func newProtoValidationError(vErrs []validation.FieldError) *ledgerv1.ValidationError {
	violations := make([]*ledgerv1.FieldViolation, 0, len(vErrs))
	for _, vErr := range vErrs {
		violations = append(violations, &ledgerv1.FieldViolation{
			Index:   int32(vErr.Index),
			Field:   vErr.Field,
			Key:     vErr.Key,
			Message: vErr.Msg,
		})
	}
	return &ledgerv1.ValidationError{FieldViolations: violations}
}

// newBadRequest restates the same violations in the shape generic gRPC tooling
// understands. It is lossy on purpose: google.rpc.BadRequest has no field for
// the batch index, and documents Reason as UPPER_SNAKE_CASE, so the key is
// upper-cased to match the convention such tooling expects. The
// ledgerv1.ValidationError attached alongside carries both verbatim.
func newBadRequest(vErrs []validation.FieldError) *errdetails.BadRequest {
	violations := make([]*errdetails.BadRequest_FieldViolation, 0, len(vErrs))
	for _, vErr := range vErrs {
		violations = append(violations, &errdetails.BadRequest_FieldViolation{
			Field:       vErr.Field,
			Description: vErr.Msg,
			Reason:      strings.ToUpper(vErr.Key),
		})
	}
	return &errdetails.BadRequest{FieldViolations: violations}
}

// newInvalidArgument builds the status a refused request is answered with,
// carrying the violations twice: once in the ledger's own detail, once in the
// standard one.
func newInvalidArgument(ctx context.Context, msg string, vErrs []validation.FieldError) error {
	st := status.New(codes.InvalidArgument, msg)

	withDetails, err := st.WithDetails(newProtoValidationError(vErrs), newBadRequest(vErrs))
	if err != nil {
		// The code and the message are what the caller acts on, so a failure
		// to marshal the breakdown is worth recording but not worth answering
		// with a different error than the request earned.
		logging.LoggerFromContext(ctx).ErrorContext(ctx, "failed to attach validation error details", "error", err)
		return st.Err()
	}

	return withDetails.Err()
}

func newValidationStatus(ctx context.Context, vErrs []validation.FieldError) error {
	return newInvalidArgument(ctx, validationMsg, vErrs)
}

func newFieldErrorStatus(ctx context.Context, fErr validation.FieldError) error {
	return newInvalidArgument(ctx, fErr.Msg, []validation.FieldError{fErr})
}

func statusFromServiceError(ctx context.Context, err error, msg string) error {
	if vErr, ok := errors.AsType[*validation.Error](err); ok {
		return newValidationStatus(ctx, vErr.FieldErrors)
	}

	logging.LoggerFromContext(ctx).ErrorContext(ctx, msg, "error", err)
	return status.Error(codes.Internal, msg)
}

func statusFromListIDsError(ctx context.Context, err error, msg string) error {
	if vErr, ok := errors.AsType[*validation.Error](err); ok && len(vErr.FieldErrors) > 0 {
		return newFieldErrorStatus(ctx, vErr.FieldErrors[0])
	}

	logging.LoggerFromContext(ctx).ErrorContext(ctx, msg, "error", err)
	return status.Error(codes.Internal, msg)
}
