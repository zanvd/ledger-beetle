package account

import (
	"context"
	"errors"
	"fmt"
	"math/big"

	beetle "github.com/tigerbeetle/tigerbeetle-go"

	"ledger-beetle/chunk"
	"ledger-beetle/logging"
)

// MaxDataSize is how many events TigerBeetle handles in one request,
// both asked for and sent. Exceeding it is a hard error (ErrTooMuchData)
// rather than a truncated response, so a query has to be capped and a
// creation split before it goes out. Exported so the layer accepting a
// client-supplied limit caps it against the same number this package enforces.
const MaxDataSize = 8189

// flagImported is the bit TigerBeetle spells "imported" with in an account's
// flags bitmask. Taken from the binding rather than written out as 1 << 4 so
// it cannot drift from the ledger's own encoding.
var flagImported = beetle.AccountFlags{Imported: true}.ToUint16()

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
		Reserved:       a.Reserved,
		Ledger:         a.Ledger,
		Code:           a.Code,
		Flags:          a.Flags,
		Timestamp:      a.Timestamp,
	}
}

func (a *account) initDefaults() {
	if a.ID == nil {
		a.ID = beetle.ID().BigInt()
	}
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

// createError is the per-item reason an account was not created, as reported
// back to the caller. Most come from a TigerBeetle status, the rest from a
// batch this package could not submit or could not confirm.
type createError struct {
	key string
	msg string
}

var (
	// errChainTooLong covers a linked chain that outgrows a single
	// TigerBeetle batch. Splitting it would drop the all-or-nothing
	// guarantee the chain was asking for, so it is failed instead.
	errChainTooLong = createError{
		key: "account_chain_too_long",
		msg: "the account is part of a linked chain too long to be created in a single batch",
	}
	// errBatchUnconfirmed covers a batch whose outcome is unknown. Safe to
	// resubmit only with a caller-supplied ID - a server-generated one would
	// duplicate it instead.
	errBatchUnconfirmed = createError{
		key: "account_batch_unconfirmed",
		msg: "the ledger did not confirm the batch this account was submitted in, so whether it was created is unknown; safe to resubmit only with a caller-supplied id, otherwise retrying duplicates it",
	}
)

var createAccountErrors = map[beetle.CreateAccountStatus]createError{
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

// repoCreateExisting marks one submitted account that TigerBeetle reported as
// already existing with exactly the fields submitted — a successful idempotent
// retry rather than a failure. index is the account's position in the whole
// create request; createdIndex is its position in repoCreateResult.created,
// where it is reported alongside the accounts this request actually created.
type repoCreateExisting struct {
	index        int
	createdIndex int
}

type repoCreateResult struct {
	created  []account
	existing []repoCreateExisting
	failed   []repoCreateFailure
}

// failRange marks every index the range covers as failed for the same reason,
// for a batch that failed or was never submitted as a whole.
func (r *repoCreateResult) failRange(rng chunk.Range, e createError) {
	for i := rng.Start; i < rng.End; i++ {
		r.failed = append(r.failed, repoCreateFailure{index: i, key: e.key, msg: e.msg})
	}
}

// create submits the transfers to the ledger and reports the outcome of every
// one of them, by its index in transfers.
//
// A request larger than a single TigerBeetle batch goes out as several, split
// so that no linked chain is broken up. That split is invisible to the caller
// except in how failures are reported: a request that fits one batch keeps
// reporting a failed ledger call as a bare error, while a split one folds the
// failure into the result instead, since transfers created by the batches
// before it are real and must not be thrown away with it.
//
// An account TigerBeetle reports as already existing with exactly the fields
// submitted is counted as created rather than failed: that is what a retry of
// a create whose response was lost looks like, which is the entire reason the
// caller gets to choose the ID. It is also listed in result.existing so a
// caller that needs to tell the two apart still can.
func (r Repository) create(ctx context.Context, accounts []account) (repoCreateResult, error) {
	logger := logging.LoggerFromContext(ctx)

	ledgerAccounts := make([]beetle.Account, 0, len(accounts))
	for i := range accounts {
		accounts[i].initDefaults()
		ledgerAccounts = append(ledgerAccounts, accounts[i].toLedger())
	}

	chunks, oversized := chunk.Plan(len(accounts), MaxDataSize, func(i int) bool {
		return ledgerAccounts[i].AccountFlags().Linked
	})
	singleBatch := len(chunks) <= 1 && len(oversized) == 0

	res := repoCreateResult{
		created:  make([]account, 0, len(accounts)),
		existing: make([]repoCreateExisting, 0),
		failed:   make([]repoCreateFailure, 0),
	}

	unconfirmed := false
	ci, oi := 0, 0
	for ci < len(chunks) || oi < len(oversized) {
		if oi < len(oversized) && (ci == len(chunks) || oversized[oi].Start < chunks[ci].Start) {
			res.failRange(oversized[oi], errChainTooLong)
			logger.WarnContext(
				ctx,
				"linked account chain too long to be created",
				"startIndex", oversized[oi].Start,
				"count", oversized[oi].Len(),
			)
			oi++
			continue
		}

		c := chunks[ci]
		ci++

		// A ledger that just dropped a batch is unlikely to recover within
		// the same request, so the rest is unsubmitted reported rather than attempted.
		if unconfirmed {
			res.failRange(c, errBatchUnconfirmed)
			continue
		}

		ledgerRes, err := r.ledger.CreateAccounts(ledgerAccounts[c.Start:c.End])
		if err != nil {
			if singleBatch {
				return repoCreateResult{}, fmt.Errorf("error creating accounts: %v", err)
			}

			unconfirmed = true
			res.failRange(c, errBatchUnconfirmed)
			logger.ErrorContext(
				ctx,
				"error creating account batch",
				"error", err,
				"batchStart", c.Start,
				"batchEnd", c.End,
			)
			continue
		}

		for i := range ledgerRes {
			ix := c.Start + i
			switch ledgerRes[i].Status {
			case beetle.AccountCreated, beetle.AccountExists:
				if ledgerRes[i].Status == beetle.AccountExists {
					res.existing = append(res.existing, repoCreateExisting{
						index:        ix,
						createdIndex: len(res.created),
					})
					logger.InfoContext(
						ctx,
						"account already existed",
						"id", accounts[ix].ID,
						"index", ix,
					)
				}
				a := accounts[ix]
				a.Timestamp = ledgerRes[i].Timestamp
				res.created = append(res.created, a)
			default:
				e := mapCreateAccountError(ix, ledgerRes[i].Status)
				res.failed = append(res.failed, e)
				logger.WarnContext(
					ctx,
					"error creating account",
					"id", accounts[ix].ID,
					"resultError", e,
					"originalStatus", ledgerRes[i].Status.String(),
				)
			}
		}
	}

	return res, nil
}

func (r Repository) list(_ context.Context, ids []*big.Int) ([]account, error) {
	ledgerIDs := make([]beetle.Uint128, 0, len(ids))
	for i := range ids {
		ledgerIDs = append(ledgerIDs, beetle.BigIntToUint128(ids[i]))
	}

	accounts, err := r.ledger.LookupAccounts(ledgerIDs)
	if err != nil {
		return nil, fmt.Errorf("error listing accounts: %w: %v", ledgerError, err)
	}

	res := make([]account, 0, len(accounts))
	for i := range accounts {
		res = append(res, newAccountFromLedger(accounts[i]))
	}

	return res, nil
}

// balance is a single historical balance snapshot of an account, as it
// stood immediately *after* the transfer identified by Timestamp executed.
//
// TigerBeetle only retains these snapshots for accounts created with the
// "history" flag set; an account without it yields no snapshots at all
// rather than an error, so callers cannot distinguish "not a history
// account" from "no transfers yet" here.
type balance struct {
	DebitsPending  *big.Int
	DebitsPosted   *big.Int
	CreditsPending *big.Int
	CreditsPosted  *big.Int
	Timestamp      uint64
}

func newBalanceFromLedger(b beetle.AccountBalance) balance {
	return balance{
		DebitsPending:  b.DebitsPending.BigInt(),
		DebitsPosted:   b.DebitsPosted.BigInt(),
		CreditsPending: b.CreditsPending.BigInt(),
		CreditsPosted:  b.CreditsPosted.BigInt(),
		Timestamp:      b.Timestamp,
	}
}

// balanceFilter selects which of an account's balance snapshots to return.
// AccountID and Limit are required; every other filter field is optional and
// a zero value disables it, mirroring TigerBeetle's own semantics.
//
// Debits and Credits select which side the producing transfer touched; with
// neither set TigerBeetle matches nothing and returns an empty result rather
// than an error, so callers are expected to set at least one.
type balanceFilter struct {
	AccountID    *big.Int
	UserData128  *big.Int
	TimestampMin uint64
	TimestampMax uint64
	UserData64   uint64
	Limit        uint32
	UserData32   uint32
	Code         uint16
	Debits       bool
	Credits      bool
	Reversed     bool
}

func (f balanceFilter) toLedger() beetle.AccountFilter {
	limit := f.Limit
	if limit > MaxDataSize {
		limit = MaxDataSize
	}

	accountID := f.AccountID
	if accountID == nil {
		accountID = new(big.Int)
	}
	userData128 := f.UserData128
	if userData128 == nil {
		userData128 = new(big.Int)
	}

	return beetle.AccountFilter{
		AccountID:    beetle.BigIntToUint128(accountID),
		UserData128:  beetle.BigIntToUint128(userData128),
		UserData64:   f.UserData64,
		UserData32:   f.UserData32,
		Code:         f.Code,
		TimestampMin: f.TimestampMin,
		TimestampMax: f.TimestampMax,
		Limit:        limit,
		Flags: beetle.AccountFilterFlags{
			Debits:   f.Debits,
			Credits:  f.Credits,
			Reversed: f.Reversed,
		}.ToUint32(),
	}
}

func (r Repository) listBalances(_ context.Context, f balanceFilter) ([]balance, error) {
	balances, err := r.ledger.GetAccountBalances(f.toLedger())
	if err != nil {
		return nil, fmt.Errorf("error listing account balances: %w: %v", ledgerError, err)
	}

	res := make([]balance, 0, len(balances))
	for i := range balances {
		res = append(res, newBalanceFromLedger(balances[i]))
	}

	return res, nil
}

// queryFilter selects accounts by their own field values, rather than by id
// the way list does. Every field is optional and a zero value disables that
// filter, mirroring TigerBeetle's own semantics, so an entirely zero filter
// matches every account and is bounded only by Limit.
//
// Reversed returns newest-first instead of the chronological default. Unlike
// balanceFilter there is no Debits/Credits pair: those bits exist only on
// TigerBeetle's AccountFilter, not on QueryFilter.
type queryFilter struct {
	UserData128  *big.Int
	TimestampMin uint64
	TimestampMax uint64
	UserData64   uint64
	Ledger       uint32
	Limit        uint32
	UserData32   uint32
	Code         uint16
	Reversed     bool
}

func (f queryFilter) toLedger() beetle.QueryFilter {
	limit := f.Limit
	if limit > MaxDataSize {
		limit = MaxDataSize
	}

	userData128 := f.UserData128
	if userData128 == nil {
		userData128 = new(big.Int)
	}

	return beetle.QueryFilter{
		UserData128:  beetle.BigIntToUint128(userData128),
		UserData64:   f.UserData64,
		UserData32:   f.UserData32,
		Ledger:       f.Ledger,
		Code:         f.Code,
		TimestampMin: f.TimestampMin,
		TimestampMax: f.TimestampMax,
		Limit:        limit,
		Flags:        beetle.QueryFilterFlags{Reversed: f.Reversed}.ToUint32(),
	}
}

func (r Repository) query(_ context.Context, f queryFilter) ([]account, error) {
	accounts, err := r.ledger.QueryAccounts(f.toLedger())
	if err != nil {
		return nil, fmt.Errorf("error querying accounts: %w: %v", ledgerError, err)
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
	GetAccountBalances(beetle.AccountFilter) ([]beetle.AccountBalance, error)
	QueryAccounts(beetle.QueryFilter) ([]beetle.Account, error)
}
