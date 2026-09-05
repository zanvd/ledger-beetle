package grpcsrv

import (
	"context"

	"ledger-beetle/account"
	ledgerv1 "ledger-beetle/grpcsrv/gen/ledger/v1"
	"ledger-beetle/logging"
	"ledger-beetle/validation"
)

// CreateAccounts creates every account of the request, reporting the outcome of
// each rather than failing the call for one of them: an account the ledger
// rejects lands in the response's failed list, so a partially bad batch still
// tells the caller exactly which items were committed.
//
// A request that cannot be read at all is a different matter — it never reaches
// the ledger, and is refused whole, naming every field that is wrong at once.
func (s *accountServer) CreateAccounts(
	ctx context.Context,
	req *ledgerv1.CreateAccountsRequest,
) (*ledgerv1.CreateAccountsResponse, error) {
	logger := logging.LoggerFromContext(ctx)

	protoAccounts := req.GetAccounts()

	var vErrs []validation.FieldError
	accounts := make([]account.Account, 0, len(protoAccounts))
	for i := range protoAccounts {
		if a, aErrs := newAccountFromProto(protoAccounts[i]); aErrs != nil {
			logger.WarnContext(ctx, "error parsing account", "index", i, "error", aErrs)
			for _, vErr := range aErrs {
				vErrs = append(vErrs, vErr.AtIndex(i))
			}
		} else {
			accounts = append(accounts, a)
		}
	}
	if vErrs != nil {
		return nil, newValidationStatus(ctx, vErrs)
	}

	res, err := s.accountService.Create(ctx, accounts)
	if err != nil {
		return nil, statusFromServiceError(ctx, err, "error creating accounts")
	}

	return newProtoCreateAccountsResponse(res), nil
}

func (s *accountServer) ListAccounts(
	ctx context.Context,
	req *ledgerv1.ListAccountsRequest,
) (*ledgerv1.ListAccountsResponse, error) {
	logger := logging.LoggerFromContext(ctx)

	ids, fErr := newIDsFromProto(req.GetIds())
	if fErr != nil {
		logger.WarnContext(ctx, "invalid id", "field", fErr.Field, "key", fErr.Key)
		return nil, newFieldErrorStatus(ctx, *fErr)
	}

	accounts, err := s.accountService.List(ctx, ids)
	if err != nil {
		return nil, statusFromListIDsError(ctx, err, "error listing accounts")
	}

	res := make([]*ledgerv1.Account, 0, len(accounts))
	for i := range accounts {
		res = append(res, newProtoAccount(accounts[i]))
	}

	return &ledgerv1.ListAccountsResponse{Accounts: res}, nil
}

func (s *accountServer) ListAccountBalances(
	ctx context.Context,
	req *ledgerv1.ListAccountBalancesRequest,
) (*ledgerv1.ListAccountBalancesResponse, error) {
	logger := logging.LoggerFromContext(ctx)

	filter, vErrs := newBalanceFilterFromProto(req.GetFilter())
	if vErrs != nil {
		logger.WarnContext(ctx, "error parsing account balance filter", "error", vErrs)
		return nil, newValidationStatus(ctx, vErrs)
	}

	balances, err := s.accountService.ListBalances(ctx, filter)
	if err != nil {
		return nil, statusFromServiceError(ctx, err, "error listing account balances")
	}

	res := make([]*ledgerv1.AccountBalance, 0, len(balances))
	for i := range balances {
		res = append(res, newProtoAccountBalance(balances[i]))
	}

	return &ledgerv1.ListAccountBalancesResponse{Balances: res}, nil
}

func (s *accountServer) QueryAccounts(
	ctx context.Context,
	req *ledgerv1.QueryAccountsRequest,
) (*ledgerv1.QueryAccountsResponse, error) {
	logger := logging.LoggerFromContext(ctx)

	filter, vErrs := newAccountQueryFilterFromProto(req.GetFilter())
	if vErrs != nil {
		logger.WarnContext(ctx, "error parsing account query filter", "error", vErrs)
		return nil, newValidationStatus(ctx, vErrs)
	}

	accounts, err := s.accountService.Query(ctx, filter)
	if err != nil {
		return nil, statusFromServiceError(ctx, err, "error querying accounts")
	}

	res := make([]*ledgerv1.Account, 0, len(accounts))
	for i := range accounts {
		res = append(res, newProtoAccount(accounts[i]))
	}

	return &ledgerv1.QueryAccountsResponse{Accounts: res}, nil
}
