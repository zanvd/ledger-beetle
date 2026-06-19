package account

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math/big"

	beetle "github.com/tigerbeetle/tigerbeetle-go"

	"ledger-beetle/logging"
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

func newAccountFromLedger(a beetle.Account) account {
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

func (a *account) initDefaults() {
	a.ID = beetle.ID().BigInt()
	if a.DebitsPending == nil {
		a.DebitsPending = new(big.Int)
	}
	if a.DebitsPosted == nil {
		a.DebitsPosted = new(big.Int)
	}
	if a.CreditsPending == nil {
		a.CreditsPending = new(big.Int)
	}
	if a.CreditsPosted == nil {
		a.CreditsPosted = new(big.Int)
	}
	if a.UserData128 == nil {
		a.UserData128 = new(big.Int)
	}
}

func (a *account) toLedger() beetle.Account {
	return beetle.Account{
		ID:             beetle.BigIntToUint128(a.ID),
		DebitsPending:  beetle.BigIntToUint128(a.DebitsPending),
		DebitsPosted:   beetle.BigIntToUint128(a.DebitsPosted),
		CreditsPending: beetle.BigIntToUint128(a.CreditsPending),
		CreditsPosted:  beetle.BigIntToUint128(a.CreditsPosted),
		UserData128:    beetle.BigIntToUint128(a.UserData128),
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

func (r Repository) create(ctx context.Context, accounts []account) ([]account, error) {
	logger := logging.LoggerFromContext(ctx)

	ledgerAccounts := make([]beetle.Account, 0, len(accounts))
	for i := range accounts {
		accounts[i].initDefaults()
		ledgerAccounts = append(ledgerAccounts, accounts[i].toLedger())
	}

	results, err := r.ledger.CreateAccounts(ledgerAccounts)
	if err != nil {
		return nil, fmt.Errorf("error creating accounts: %w: %v", LedgerError, err)
	}
	hasErr := false
	for i := range results {
		if results[i].Status != beetle.AccountCreated {
			hasErr = true
			logger.WarnContext(ctx, "error creating account", "id", accounts[i].ID, "result", results[i].Status.String())
			log.Printf("error creating account %s: %s", accounts[i].ID.String(), results[i].Status.String())
		}
	}
	if hasErr {
		return nil, fmt.Errorf("%w: creating accounts", ResultError)
	}

	return accounts, nil
}

func (r Repository) list(ctx context.Context, ids []*big.Int) ([]account, error) {
	logger := logging.LoggerFromContext(ctx)

	ledgerIDs := make([]beetle.Uint128, 0, len(ids))
	for i := range ids {
		ledgerIDs = append(ledgerIDs, beetle.BigIntToUint128(ids[i]))
	}

	accounts, err := r.ledger.LookupAccounts(ledgerIDs)
	if err != nil {
		logger.ErrorContext(ctx, "error listing accounts", "ids", ids, "error", err)
		return nil, fmt.Errorf("error listing accounts: %w: %v", LedgerError, err)
	}

	res := make([]account, 0, len(accounts))
	for i := range accounts {
		res = append(res, newAccountFromLedger(accounts[i]))
	}

	return res, nil
}

type ledger interface {
	CreateAccounts([]beetle.Account) ([]beetle.CreateAccountResult, error)
	LookupAccounts([]beetle.Uint128) ([]beetle.Account, error)
}
