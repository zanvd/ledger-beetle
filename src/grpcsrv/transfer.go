package grpcsrv

import (
	"context"

	ledgerv1 "ledger-beetle/grpcsrv/gen/ledger/v1"
	"ledger-beetle/logging"
	"ledger-beetle/transfer"
	"ledger-beetle/validation"
)

// CreateTransfers creates every transfer of the request, reporting the outcome
// of each rather than failing the call for one of them: a transfer the ledger
// rejects lands in the response's failed list, so a partially bad batch still
// tells the caller exactly which items were committed.
//
// A request that cannot be read at all is a different matter — it never reaches
// the ledger, and is refused whole, naming every field that is wrong at once.
func (s *transferServer) CreateTransfers(
	ctx context.Context,
	req *ledgerv1.CreateTransfersRequest,
) (*ledgerv1.CreateTransfersResponse, error) {
	logger := logging.LoggerFromContext(ctx)

	reqTransfers := req.GetTransfers()

	var vErrs []validation.FieldError
	transfers := make([]transfer.Transfer, 0, len(reqTransfers))
	for i := range reqTransfers {
		if t, itemErrs := newTransferFromProto(reqTransfers[i]); itemErrs != nil {
			logger.WarnContext(ctx, "error parsing transfer", "index", i, "error", itemErrs)
			for _, vErr := range itemErrs {
				vErrs = append(vErrs, vErr.AtIndex(i))
			}
		} else {
			transfers = append(transfers, t)
		}
	}
	if vErrs != nil {
		return nil, newValidationStatus(ctx, vErrs)
	}

	res, err := s.transferService.Create(ctx, transfers)
	if err != nil {
		return nil, statusFromServiceError(ctx, err, "error creating transfers")
	}

	return newProtoCreateTransfersResponse(res), nil
}

func (s *transferServer) ListTransfers(
	ctx context.Context,
	req *ledgerv1.ListTransfersRequest,
) (*ledgerv1.ListTransfersResponse, error) {
	logger := logging.LoggerFromContext(ctx)

	ids, fErr := newIDsFromProto(req.GetIds())
	if fErr != nil {
		logger.WarnContext(ctx, "invalid id", "field", fErr.Field, "key", fErr.Key)
		return nil, newFieldErrorStatus(ctx, *fErr)
	}

	transfers, err := s.transferService.List(ctx, ids)
	if err != nil {
		return nil, statusFromListIDsError(ctx, err, "error listing transfers")
	}

	return &ledgerv1.ListTransfersResponse{Transfers: newProtoTransfers(transfers)}, nil
}

func (s *transferServer) ListAccountTransfers(
	ctx context.Context,
	req *ledgerv1.ListAccountTransfersRequest,
) (*ledgerv1.ListAccountTransfersResponse, error) {
	logger := logging.LoggerFromContext(ctx)

	filter, vErrs := newTransferAccountFilterFromProto(req.GetFilter())
	if vErrs != nil {
		logger.WarnContext(ctx, "error parsing account transfers filter", "error", vErrs)
		return nil, newValidationStatus(ctx, vErrs)
	}

	transfers, err := s.transferService.ListByAccount(ctx, filter)
	if err != nil {
		return nil, statusFromServiceError(ctx, err, "error listing account transfers")
	}

	return &ledgerv1.ListAccountTransfersResponse{Transfers: newProtoTransfers(transfers)}, nil
}

func (s *transferServer) QueryTransfers(
	ctx context.Context,
	req *ledgerv1.QueryTransfersRequest,
) (*ledgerv1.QueryTransfersResponse, error) {
	logger := logging.LoggerFromContext(ctx)

	filter, vErrs := newTransferQueryFilterFromProto(req.GetFilter())
	if vErrs != nil {
		logger.WarnContext(ctx, "error parsing transfer query filter", "error", vErrs)
		return nil, newValidationStatus(ctx, vErrs)
	}

	transfers, err := s.transferService.Query(ctx, filter)
	if err != nil {
		return nil, statusFromServiceError(ctx, err, "error querying transfers")
	}

	return &ledgerv1.QueryTransfersResponse{Transfers: newProtoTransfers(transfers)}, nil
}

func newProtoTransfers(ts []transfer.Transfer) []*ledgerv1.Transfer {
	transfers := make([]*ledgerv1.Transfer, 0, len(ts))
	for i := range ts {
		transfers = append(transfers, newProtoTransfer(ts[i]))
	}
	return transfers
}
