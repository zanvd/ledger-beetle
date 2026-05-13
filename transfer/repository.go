package transfer

import (
	"errors"
	"fmt"
	"ledger-beetle/util"
	"log"
	"math/big"

	"github.com/tigerbeetle/tigerbeetle-go/pkg/types"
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

func newTransferFromLedger(t types.Transfer) transfer {
	return transfer{
		ID:              util.BigIntPointer(t.ID.BigInt()),
		DebitAccountID:  util.BigIntPointer(t.DebitAccountID.BigInt()),
		CreditAccountID: util.BigIntPointer(t.CreditAccountID.BigInt()),
		Amount:          util.BigIntPointer(t.Amount.BigInt()),
		PendingID:       util.BigIntPointer(t.PendingID.BigInt()),
		UserData128:     util.BigIntPointer(t.UserData128.BigInt()),
		UserData64:      t.UserData64,
		UserData32:      t.UserData32,
		Timeout:         t.Timeout,
		Ledger:          t.Ledger,
		Code:            t.Code,
		Flags:           t.Flags,
		Timestamp:       t.Timestamp,
	}
}

func (t transfer) toLedger() types.Transfer {
	return types.Transfer{
		ID:              types.BigIntToUint128(util.BigIntOrZeroFromPointer(t.ID)),
		DebitAccountID:  types.BigIntToUint128(util.BigIntOrZeroFromPointer(t.DebitAccountID)),
		CreditAccountID: types.BigIntToUint128(util.BigIntOrZeroFromPointer(t.CreditAccountID)),
		Amount:          types.BigIntToUint128(util.BigIntOrZeroFromPointer(t.Amount)),
		PendingID:       types.BigIntToUint128(util.BigIntOrZeroFromPointer(t.PendingID)),
		UserData128:     types.BigIntToUint128(util.BigIntOrZeroFromPointer(t.UserData128)),
		UserData64:      t.UserData64,
		UserData32:      t.UserData32,
		Timeout:         t.Timeout,
		Ledger:          t.Ledger,
		Code:            t.Code,
		Flags:           t.Flags,
		Timestamp:       t.Timestamp,
	}
}

type repository struct {
	ledger ledger
}

func newRepository(l ledger) *repository {
	return &repository{ledger: l}
}

func (r repository) Create(transfers []transfer) error {
	ledgerTransfers := make([]types.Transfer, len(transfers))
	for i := 0; i < len(transfers); i++ {
		ledgerTransfers[i] = transfers[i].toLedger()
	}

	results, err := r.ledger.CreateTransfers(ledgerTransfers)
	if err != nil {
		return fmt.Errorf("error creating transfers: %w: %v", LedgerError, err)
	}
	hasErr := false
	for _, res := range results {
		if res.Result != types.TransferOK {
			hasErr = true
			log.Printf("error creating transfer %s: %s", transfers[res.Index].ID.String(), res.Result)
		}
	}
	if hasErr {
		return fmt.Errorf("%w: creating transfers", ResultError)
	}

	return nil
}

func (r repository) List(ids []big.Int) ([]transfer, error) {
	ledgerIDs := make([]types.Uint128, 0, len(ids))
	for i := 0; i < len(ids); i++ {
		ledgerIDs = append(ledgerIDs, types.BigIntToUint128(ids[i]))
	}

	transfers, err := r.ledger.LookupTransfers(ledgerIDs)
	if err != nil {
		return nil, fmt.Errorf("error listing transfers: %w: %v", LedgerError, err)
	}

	res := make([]transfer, 0, len(transfers))
	for i := 0; i < len(transfers); i++ {
		res = append(res, newTransferFromLedger(transfers[i]))
	}

	return res, nil
}

type ledger interface {
	CreateTransfers([]types.Transfer) ([]types.TransferEventResult, error)
	LookupTransfers([]types.Uint128) ([]types.Transfer, error)
}
