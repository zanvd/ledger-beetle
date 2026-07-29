package account

import (
	"context"
	"errors"
	"fmt"
	"math/big"

	beetle "github.com/tigerbeetle/tigerbeetle-go"

	"ledger-beetle/logging"
)

var ledgerError = errors.New("ledger error")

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

type repoCreateFailure struct {
	index int
	key   string
	msg   string
}

var createAccountErrors = map[beetle.CreateAccountStatus]struct {
	key string
	msg string
}{
	beetle.AccountLinkedEventFailed:                    {"account_linked_event_failed", "a linked event in the same batch failed"},
	beetle.AccountLinkedEventChainOpen:                 {"account_linked_event_chain_open", "the account is part of an incomplete linked event chain"},
	beetle.AccountImportedEventExpected:                {"account_imported_event_expected", "an imported event was expected but not provided"},
	beetle.AccountImportedEventNotExpected:             {"account_imported_event_not_expected", "an imported event was provided but not expected"},
	beetle.AccountTimestampMustBeZero:                  {"account_timestamp_must_be_zero", "the account timestamp must be zero"},
	beetle.AccountImportedEventTimestampOutOfRange:     {"account_imported_event_timestamp_out_of_range", "the imported event timestamp is out of range"},
	beetle.AccountImportedEventTimestampMustNotAdvance: {"account_imported_event_timestamp_must_not_advance", "the imported event timestamp must not advance"},
	beetle.AccountReservedField:                        {"account_reserved_field", "the account has a non-zero value in a reserved field"},
	beetle.AccountReservedFlag:                         {"account_reserved_flag", "the account has a reserved flag set"},
	beetle.AccountIDMustNotBeZero:                      {"account_id_must_not_be_zero", "the account id must not be zero"},
	beetle.AccountIDMustNotBeIntMax:                    {"account_id_must_not_be_int_max", "the account id must not be the maximum integer value"},
	beetle.AccountExistsWithDifferentFlags:             {"account_exists", "an account already exists with the same id but different flags"},
	beetle.AccountExistsWithDifferentUserData128:       {"account_exists", "an account already exists with the same id but different user_data_128"},
	beetle.AccountExistsWithDifferentUserData64:        {"account_exists", "an account already exists with the same id but different user_data_64"},
	beetle.AccountExistsWithDifferentUserData32:        {"account_exists", "an account already exists with the same id but different user_data_32"},
	beetle.AccountExistsWithDifferentLedger:            {"account_exists", "an account already exists with the same id but a different ledger"},
	beetle.AccountExistsWithDifferentCode:              {"account_exists", "an account already exists with the same id but a different code"},
	beetle.AccountExists:                               {"account_exists", "an account already exists with this id"},
	beetle.AccountFlagsAreMutuallyExclusive:            {"account_flags_are_mutually_exclusive", "the provided account flags are mutually exclusive"},
	beetle.AccountDebitsPendingMustBeZero:              {"account_invalid_field", "debits_pending must be zero on creation"},
	beetle.AccountDebitsPostedMustBeZero:               {"account_invalid_field", "debits_posted must be zero on creation"},
	beetle.AccountCreditsPendingMustBeZero:             {"account_invalid_field", "credits_pending must be zero on creation"},
	beetle.AccountCreditsPostedMustBeZero:              {"account_invalid_field", "credits_posted must be zero on creation"},
	beetle.AccountLedgerMustNotBeZero:                  {"account_ledger_must_not_be_zero", "the account ledger must not be zero"},
	beetle.AccountCodeMustNotBeZero:                    {"account_code_must_not_be_zero", "the account code must not be zero"},
	beetle.AccountImportedEventTimestampMustNotRegress: {"account_imported_event_timestamp_must_not_regress", "the imported event timestamp must not regress"},
}

func mapCreateAccountError(ix int, s beetle.CreateAccountStatus) repoCreateFailure {
	if e, ok := createAccountErrors[s]; ok {
		return repoCreateFailure{index: ix, key: e.key, msg: e.msg}
	}
	return repoCreateFailure{
		index: ix,
		key:   "account_creation_failed",
		msg:   fmt.Sprintf("account creation failed with an unknown status: %s", s),
	}
}

type repoCreateResult struct {
	created []account
	failed  []repoCreateFailure
}

func (r Repository) create(ctx context.Context, accounts []account) (repoCreateResult, error) {
	logger := logging.LoggerFromContext(ctx)

	ledgerAccounts := make([]beetle.Account, 0, len(accounts))
	for i := range accounts {
		accounts[i].initDefaults()
		ledgerAccounts = append(ledgerAccounts, accounts[i].toLedger())
	}

	ledgerRes, err := r.ledger.CreateAccounts(ledgerAccounts)
	if err != nil {
		return repoCreateResult{}, fmt.Errorf("error creating accounts: %v", err)
	}
	res := repoCreateResult{
		created: make([]account, 0),
		failed:  make([]repoCreateFailure, 0),
	}
	for i := range ledgerRes {
		if ledgerRes[i].Status == beetle.AccountCreated {
			a := accounts[i]
			a.Timestamp = ledgerRes[i].Timestamp
			res.created = append(res.created, a)
		} else {
			e := mapCreateAccountError(i, ledgerRes[i].Status)
			res.failed = append(res.failed, e)
			logger.WarnContext(
				ctx,
				"error creating account",
				"id", accounts[i].ID,
				"resultError", e,
				"originalStatus", ledgerRes[i].Status.String(),
			)
		}
	}

	return res, nil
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
		return nil, fmt.Errorf("error listing accounts: %w: %v", ledgerError, err)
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
