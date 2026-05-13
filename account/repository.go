package account

import (
	"errors"
	"fmt"
	"log"
	"math/big"

	"github.com/tigerbeetle/tigerbeetle-go/pkg/types"

	"ledger-beetle/util"
)

var LedgerError = errors.New("ledger error")
var ResultError = errors.New("result error")

type account struct {
	ID             *big.Int
	DebitsPending  *big.Int
	DebitsPosted   *big.Int
	CreditsPending *big.Int
	CreditsPosted  *big.Int
	UserData128    *big.Int
	UserData64     uint64
	UserData32     uint32
	Reserved       uint32
	Ledger         uint32
	Code           uint16
	Flags          uint16
	Timestamp      uint64
}

func newAccountFromLedger(a types.Account) account {
	return account{
		ID:             util.BigIntPointer(a.ID.BigInt()),
		DebitsPending:  util.BigIntPointer(a.DebitsPending.BigInt()),
		DebitsPosted:   util.BigIntPointer(a.DebitsPosted.BigInt()),
		CreditsPending: util.BigIntPointer(a.CreditsPending.BigInt()),
		CreditsPosted:  util.BigIntPointer(a.CreditsPosted.BigInt()),
		UserData128:    util.BigIntPointer(a.UserData128.BigInt()),
		UserData64:     a.UserData64,
		UserData32:     a.UserData32,
		Ledger:         a.Ledger,
		Code:           a.Code,
		Flags:          a.Flags,
		Timestamp:      a.Timestamp,
	}
}

func (a account) toLedger() types.Account {
	return types.Account{
		ID:             types.BigIntToUint128(util.BigIntOrZeroFromPointer(a.ID)),
		DebitsPending:  types.BigIntToUint128(util.BigIntOrZeroFromPointer(a.DebitsPending)),
		DebitsPosted:   types.BigIntToUint128(util.BigIntOrZeroFromPointer(a.DebitsPosted)),
		CreditsPending: types.BigIntToUint128(util.BigIntOrZeroFromPointer(a.CreditsPending)),
		CreditsPosted:  types.BigIntToUint128(util.BigIntOrZeroFromPointer(a.CreditsPosted)),
		UserData128:    types.BigIntToUint128(util.BigIntOrZeroFromPointer(a.UserData128)),
		UserData64:     a.UserData64,
		UserData32:     a.UserData32,
		Reserved:       a.Reserved,
		Ledger:         a.Ledger,
		Code:           a.Code,
		Flags:          a.Flags,
		Timestamp:      a.Timestamp,
	}
}

type repository struct {
	ledger ledger
}

func newRepository(l ledger) *repository {
	return &repository{ledger: l}
}

func (r repository) Create(accounts []account) error {
	ledgerAccounts := make([]types.Account, 0, len(accounts))
	for i := 0; i < len(accounts); i++ {
		la := accounts[i].toLedger()
		la.ID = types.ID()
		ledgerAccounts = append(ledgerAccounts, la)
	}

	results, err := r.ledger.CreateAccounts(ledgerAccounts)
	if err != nil {
		return fmt.Errorf("error creating accounts: %w: %v", LedgerError, err)
	}
	hasErr := false
	for _, res := range results {
		if res.Result != types.AccountOK {
			hasErr = true
			log.Printf("error creating account %s: %s", accounts[res.Index].ID.String(), res.Result)
		}
	}
	if hasErr {
		return fmt.Errorf("%w: creating accounts", ResultError)
	}

	return nil
}

func (r repository) List(ids []big.Int) ([]account, error) {
	ledgerIDs := make([]types.Uint128, 0, len(ids))
	for i := 0; i < len(ids); i++ {
		ledgerIDs = append(ledgerIDs, types.BigIntToUint128(ids[i]))
	}

	accounts, err := r.ledger.LookupAccounts(ledgerIDs)
	if err != nil {
		return nil, fmt.Errorf("error listing accounts: %w: %v", LedgerError, err)
	}

	res := make([]account, 0, len(accounts))
	for i := 0; i < len(accounts); i++ {
		res = append(res, newAccountFromLedger(accounts[i]))
	}

	return res, nil
}

type ledger interface {
	CreateAccounts([]types.Account) ([]types.AccountEventResult, error)
	LookupAccounts([]types.Uint128) ([]types.Account, error)
}
