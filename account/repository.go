package account

import (
	"errors"
	"fmt"
	"log"
	"math/big"

	"github.com/tigerbeetle/tigerbeetle-go/pkg/types"
)

var LedgerError = errors.New("ledger error")
var ResultError = errors.New("result error")

type account struct {
	ID             big.Int
	DebitsPending  big.Int
	DebitsPosted   big.Int
	CreditsPending big.Int
	CreditsPosted  big.Int
	UserData128    big.Int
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
		ID:             a.ID.BigInt(),
		DebitsPending:  a.DebitsPending.BigInt(),
		DebitsPosted:   a.DebitsPosted.BigInt(),
		CreditsPending: a.CreditsPending.BigInt(),
		CreditsPosted:  a.CreditsPosted.BigInt(),
		UserData128:    a.UserData128.BigInt(),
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
		ID:             types.BigIntToUint128(a.ID),
		DebitsPending:  types.BigIntToUint128(a.DebitsPending),
		DebitsPosted:   types.BigIntToUint128(a.DebitsPosted),
		CreditsPending: types.BigIntToUint128(a.CreditsPending),
		CreditsPosted:  types.BigIntToUint128(a.CreditsPosted),
		UserData128:    types.BigIntToUint128(a.UserData128),
		UserData64:     a.UserData64,
		UserData32:     a.UserData32,
		Reserved:       a.Reserved,
		Ledger:         a.Ledger,
		Code:           a.Code,
		Flags:          a.Flags,
		Timestamp:      a.Timestamp,
	}
}

type Repository struct {
	ledger ledger
}

func NewRepository(l ledger) *Repository {
	return &Repository{ledger: l}
}

func (r Repository) Create(accounts []account) error {
	dbAccounts := make([]types.Account, 0, len(accounts))
	for _, a := range accounts {
		dbAccounts = append(dbAccounts, a.toLedger())
	}

	results, err := r.ledger.createAccounts(dbAccounts)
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

func (r Repository) List(ids []big.Int) ([]account, error) {
	dbIDs := make([]types.Uint128, 0, len(ids))
	for _, id := range ids {
		dbIDs = append(dbIDs, types.BigIntToUint128(id))
	}

	accounts, err := r.ledger.listAccounts(dbIDs)
	if err != nil {
		return nil, fmt.Errorf("error listing accounts: %w: %v", LedgerError, err)
	}

	res := make([]account, 0, len(accounts))
	for _, a := range accounts {
		res = append(res, newAccountFromLedger(a))
	}

	return res, nil
}

type ledger interface {
	createAccounts([]types.Account) ([]types.AccountEventResult, error)
	listAccounts([]types.Uint128) ([]types.Account, error)
}
