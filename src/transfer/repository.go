package transfer

import (
	"context"
	"errors"
	"fmt"
	"math/big"

	beetle "github.com/tigerbeetle/tigerbeetle-go"

	"ledger-beetle/logging"
)

var LedgerError = errors.New("ledger error")
var ResultError = errors.New("result error")

type transfer struct {
	ID              *big.Int
	DebitAccountID  *big.Int
	CreditAccountID *big.Int
	Amount          *big.Int
	PendingID       *big.Int
	UserData128     *big.Int
	UserData64      uint64
	UserData32      uint32
	Timeout         uint32
	Ledger          uint32
	Code            uint16
	Flags           uint16
	Timestamp       uint64
}

func newTransferFromLedger(t beetle.Transfer) transfer {
	return transfer{
		ID:              t.ID.BigInt(),
		DebitAccountID:  t.DebitAccountID.BigInt(),
		CreditAccountID: t.CreditAccountID.BigInt(),
		Amount:          t.Amount.BigInt(),
		PendingID:       t.PendingID.BigInt(),
		UserData128:     t.UserData128.BigInt(),
		UserData64:      t.UserData64,
		UserData32:      t.UserData32,
		Timeout:         t.Timeout,
		Ledger:          t.Ledger,
		Code:            t.Code,
		Flags:           t.Flags,
		Timestamp:       t.Timestamp,
	}
}

func (t *transfer) initDefaults() {
	t.ID = beetle.ID().BigInt()
	if t.PendingID == nil {
		t.PendingID = new(big.Int)
	}
	if t.UserData128 == nil {
		t.UserData128 = new(big.Int)
	}
}

func (t *transfer) toLedger() beetle.Transfer {
	return beetle.Transfer{
		ID:              beetle.BigIntToUint128(t.ID),
		DebitAccountID:  beetle.BigIntToUint128(t.DebitAccountID),
		CreditAccountID: beetle.BigIntToUint128(t.CreditAccountID),
		Amount:          beetle.BigIntToUint128(t.Amount),
		PendingID:       beetle.BigIntToUint128(t.PendingID),
		UserData128:     beetle.BigIntToUint128(t.UserData128),
		UserData64:      t.UserData64,
		UserData32:      t.UserData32,
		Timeout:         t.Timeout,
		Ledger:          t.Ledger,
		Code:            t.Code,
		Flags:           t.Flags,
		Timestamp:       t.Timestamp,
	}
}

type Repository struct {
	ledger ledger
}

func NewRepository(l ledger) *Repository {
	return &Repository{ledger: l}
}

func (r Repository) create(ctx context.Context, transfers []transfer) ([]transfer, error) {
	logger := logging.LoggerFromContext(ctx)

	ledgerTransfers := make([]beetle.Transfer, len(transfers))
	for i := range transfers {
		transfers[i].initDefaults()
		ledgerTransfers[i] = transfers[i].toLedger()
	}

	results, err := r.ledger.CreateTransfers(ledgerTransfers)
	if err != nil {
		logger.ErrorContext(ctx, "error creating transfers", "error", err)
		return nil, fmt.Errorf("error creating transfers: %w: %v", LedgerError, err)
	}
	hasErr := false
	for i := range results {
		if results[i].Status != beetle.TransferCreated {
			hasErr = true
			logger.WarnContext(ctx, "error creating transfer", "id", transfers[i].ID.String(), "result", results[i].Status.String())
		}
	}
	if hasErr {
		return nil, fmt.Errorf("%w: creating transfers", ResultError)
	}

	return transfers, nil
}

func (r Repository) list(ctx context.Context, ids []*big.Int) ([]transfer, error) {
	logger := logging.LoggerFromContext(ctx)

	ledgerIDs := make([]beetle.Uint128, 0, len(ids))
	for i := range ids {
		ledgerIDs = append(ledgerIDs, beetle.BigIntToUint128(ids[i]))
	}

	transfers, err := r.ledger.LookupTransfers(ledgerIDs)
	if err != nil {
		logger.ErrorContext(ctx, "error listing transfers", "ids", ids, "error", err)
		return nil, fmt.Errorf("error listing transfers: %w: %v", LedgerError, err)
	}

	res := make([]transfer, 0, len(transfers))
	for i := range transfers {
		res = append(res, newTransferFromLedger(transfers[i]))
	}

	return res, nil
}

type ledger interface {
	CreateTransfers([]beetle.Transfer) ([]beetle.CreateTransferResult, error)
	LookupTransfers([]beetle.Uint128) ([]beetle.Transfer, error)
}
