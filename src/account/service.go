package account

import (
	"context"
	"fmt"
	"math/big"

	"ledger-beetle/event"
	"ledger-beetle/logging"
	"ledger-beetle/validation"
)

type Service struct {
	pubGroup *event.Group[Account]
	repo     repo
}

func NewService(p publisher, r repo) *Service {
	return &Service{
		pubGroup: event.NewGroup(p, CreateAccDest, "account", func(a Account) *big.Int { return a.ID }),
		repo:     r,
	}
}

type Account struct {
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

func (a Account) imported() bool {
	return a.Flags&flagImported != 0
}

func newAccountFromRepo(a account) Account {
	return Account{
		ID:             a.ID,
		DebitsPending:  a.DebitsPending,
		DebitsPosted:   a.DebitsPosted,
		CreditsPending: a.CreditsPending,
		CreditsPosted:  a.CreditsPosted,
		UserData128:    a.UserData128,
		UserData64:     a.UserData64,
		UserData32:     a.UserData32,
		Reserved:       a.Reserved,
		Ledger:         a.Ledger,
		Code:           a.Code,
		Flags:          a.Flags,
		Timestamp:      a.Timestamp,
	}
}

func (a Account) toRepo() account {
	return account{
		ID:             a.ID,
		DebitsPending:  a.DebitsPending,
		DebitsPosted:   a.DebitsPosted,
		CreditsPending: a.CreditsPending,
		CreditsPosted:  a.CreditsPosted,
		UserData128:    a.UserData128,
		UserData64:     a.UserData64,
		UserData32:     a.UserData32,
		Reserved:       a.Reserved,
		Ledger:         a.Ledger,
		Code:           a.Code,
		Flags:          a.Flags,
		Timestamp:      a.Timestamp,
	}
}

// CreateResult reports the outcome of every account in a create request.
// Every index of the request appears in exactly one of Created or Failed.
//
// Created also holds the accounts that already existed with exactly the
// fields submitted, which is what a retry of a create whose response was lost
// looks like. Existing names those, so a caller that has to tell a fresh
// account apart from a recognised retry still can, while one that only cares
// that the account is now in the ledger can ignore it.
type CreateResult struct {
	Created  []Account
	Existing []CreateExisting
	Failed   []CreateFailure
}

// CreateExisting marks one account of a create request that the ledger
// reported as already existing with exactly the fields submitted. Index is its
// position in the request; CreatedIndex is its position in
// CreateResult.Created.
type CreateExisting struct {
	Index        int
	CreatedIndex int
}

type CreateFailure struct {
	Index int
	Key   string
	Msg   string
}

// CreateAccDest is the event destination (Kafka topic / RabbitMQ queue)
// account creation events are published to. Exported so callers wiring up
// the event publisher (e.g. main.go) can declare it upfront.
//
// An account that already existed is published here again, because it is part
// of CreateResult.Created: a retried create re-emits the event its lost
// original already emitted. Consumers that must not process an account twice
// are expected to deduplicate by ID; this service does not attempt to.
var CreateAccDest = "account.create"

func validateCreate(accounts []Account) []validation.FieldError {
	var vErrs []validation.FieldError
	collect := func(fErr *validation.FieldError, i int) {
		if fErr != nil {
			vErrs = append(vErrs, fErr.AtIndex(i))
		}
	}

	for i := range accounts {
		collect(validation.Uint128(accounts[i].ID, "id", "ID"), i)
		collect(validation.Uint128(accounts[i].UserData128, "user_data_128", "User data 128"), i)

		imported := accounts[i].imported()
		switch {
		case imported && accounts[i].Timestamp == 0:
			vErrs = append(vErrs, validation.MissingTimestamp().AtIndex(i))
		case !imported && accounts[i].Timestamp != 0:
			vErrs = append(vErrs, validation.UnexpectedTimestamp().AtIndex(i))
		}
		// The first account sets the expectation the rest are held to.
		if i > 0 && imported != accounts[0].imported() {
			vErrs = append(vErrs, validation.MixedImportedBatch().AtIndex(i))
		}
	}
	return vErrs
}

func (s Service) Create(ctx context.Context, accounts []Account) (CreateResult, error) {
	logger := logging.LoggerFromContext(ctx)

	if vErrs := validateCreate(accounts); vErrs != nil {
		logger.WarnContext(ctx, "invalid create accounts request", "errors", vErrs)
		return CreateResult{}, validation.NewError(vErrs)
	}

	repoAccounts := make([]account, 0, len(accounts))
	for i := range accounts {
		repoAccounts = append(repoAccounts, accounts[i].toRepo())
	}

	repoRes, err := s.repo.create(ctx, repoAccounts)
	if err != nil {
		logger.ErrorContext(ctx, "error creating accounts", "error", err)
		return CreateResult{}, fmt.Errorf("error creating accounts: %w", err)
	}

	res := CreateResult{
		Created:  make([]Account, 0, len(repoRes.created)),
		Existing: make([]CreateExisting, 0, len(repoRes.existing)),
		Failed:   make([]CreateFailure, 0, len(repoRes.failed)),
	}
	for i := range repoRes.created {
		res.Created = append(res.Created, newAccountFromRepo(repoRes.created[i]))
	}
	for i := range repoRes.existing {
		res.Existing = append(res.Existing, CreateExisting{
			Index:        repoRes.existing[i].index,
			CreatedIndex: repoRes.existing[i].createdIndex,
		})
	}
	for i := range repoRes.failed {
		res.Failed = append(res.Failed, CreateFailure{
			Index: repoRes.failed[i].index,
			Key:   repoRes.failed[i].key,
			Msg:   repoRes.failed[i].msg,
		})
	}

	s.pubGroup.Go(ctx, res.Created)

	return res, nil
}

func (s Service) Close(ctx context.Context) error {
	return s.pubGroup.Wait(ctx)
}

func validateList(ids []*big.Int) []validation.FieldError {
	switch {
	case len(ids) == 0:
		return []validation.FieldError{validation.MissingIDs()}
	case len(ids) > MaxDataSize:
		return []validation.FieldError{validation.TooManyIDs(MaxDataSize)}
	}

	var vErrs []validation.FieldError
	for i := range ids {
		if ids[i] == nil {
			vErrs = append(vErrs, validation.NotAnInteger("id", "ID").AtIndex(i))
			continue
		}
		if fErr := validation.Uint128(ids[i], "id", "ID"); fErr != nil {
			vErrs = append(vErrs, fErr.AtIndex(i))
		}
	}
	return vErrs
}

func (s Service) List(ctx context.Context, ids []*big.Int) ([]Account, error) {
	logger := logging.LoggerFromContext(ctx)

	if vErrs := validateList(ids); vErrs != nil {
		logger.WarnContext(ctx, "invalid list accounts request", "errors", vErrs)
		return nil, validation.NewError(vErrs)
	}

	accounts, err := s.repo.list(ctx, ids)
	if err != nil {
		logger.ErrorContext(ctx, "error listing accounts", "error", err)
		return nil, fmt.Errorf("error listing accounts: %w", err)
	}

	as := make([]Account, 0, len(accounts))
	for i := range accounts {
		as = append(as, newAccountFromRepo(accounts[i]))
	}

	return as, nil
}

// Balance is a single historical balance snapshot of an account, reflecting
// its state immediately *after* the transfer identified by Timestamp
// executed (not before).
//
// Only accounts created with the "history" account flag retain these
// snapshots. An account created without it simply has none, so ListBalances
// returns an empty slice for it rather than an error — the same result as an
// account that exists but has no matching transfers, or no account at all.
type Balance struct {
	DebitsPending  *big.Int
	DebitsPosted   *big.Int
	CreditsPending *big.Int
	CreditsPosted  *big.Int
	Timestamp      uint64
}

func newBalanceFromRepo(b balance) Balance {
	return Balance{
		DebitsPending:  b.DebitsPending,
		DebitsPosted:   b.DebitsPosted,
		CreditsPending: b.CreditsPending,
		CreditsPosted:  b.CreditsPosted,
		Timestamp:      b.Timestamp,
	}
}

const defaultListLimit = 100

// BalanceFilter selects which of an account's balance snapshots ListBalances
// returns. AccountID is required; every other filter field is optional and a
// zero value disables it, Limit falling back to defaultListLimit.
//
// Debits and Credits select which side the transfer that produced the
// snapshot touched. They are tri-state: naming neither asks for both, which is
// not the same as naming both as false. Reversed returns newest-first instead of
// the chronological default.
type BalanceFilter struct {
	AccountID    *big.Int
	UserData128  *big.Int
	Debits       *bool
	Credits      *bool
	TimestampMin uint64
	TimestampMax uint64
	UserData64   uint64
	Limit        uint32
	UserData32   uint32
	Code         uint16
	Reversed     bool
}

func (f BalanceFilter) Validate() []validation.FieldError {
	var vErrs []validation.FieldError
	collect := func(fErr *validation.FieldError) {
		if fErr != nil {
			vErrs = append(vErrs, *fErr)
		}
	}

	if f.AccountID == nil || f.AccountID.Sign() == 0 {
		vErrs = append(vErrs, validation.Zero("id", "Account ID"))
	} else {
		collect(validation.Uint128(f.AccountID, "id", "Account ID"))
	}
	collect(validation.Uint128(f.UserData128, "user_data_128", "User data 128"))
	if f.Limit > MaxDataSize {
		vErrs = append(vErrs, validation.AboveMax("limit", "Limit", MaxDataSize))
	}

	return vErrs
}

func (f BalanceFilter) withDefaults() BalanceFilter {
	if f.Debits == nil && f.Credits == nil {
		debits, credits := true, true
		f.Debits, f.Credits = &debits, &credits
	}
	if f.Limit == 0 {
		f.Limit = defaultListLimit
	}
	return f
}

func (f BalanceFilter) toRepo() balanceFilter {
	return balanceFilter{
		AccountID:    f.AccountID,
		UserData128:  f.UserData128,
		TimestampMin: f.TimestampMin,
		TimestampMax: f.TimestampMax,
		UserData64:   f.UserData64,
		Limit:        f.Limit,
		UserData32:   f.UserData32,
		Code:         f.Code,
		Debits:       f.Debits != nil && *f.Debits,
		Credits:      f.Credits != nil && *f.Credits,
		Reversed:     f.Reversed,
	}
}

func (s Service) ListBalances(ctx context.Context, f BalanceFilter) ([]Balance, error) {
	logger := logging.LoggerFromContext(ctx)

	if vErrs := f.Validate(); vErrs != nil {
		logger.WarnContext(ctx, "invalid list account balances request", "errors", vErrs)
		return nil, validation.NewError(vErrs)
	}

	balances, err := s.repo.listBalances(ctx, f.withDefaults().toRepo())
	if err != nil {
		logger.ErrorContext(ctx, "error listing account balances", "error", err)
		return nil, fmt.Errorf("error listing account balances: %w", err)
	}

	bs := make([]Balance, 0, len(balances))
	for i := range balances {
		bs = append(bs, newBalanceFromRepo(balances[i]))
	}

	return bs, nil
}

// QueryFilter selects accounts by their own field values, rather than by id
// the way List does. Every field is optional and a zero value disables that
// filter, so an entirely zero filter matches every account and is bounded
// only by Limit. Reversed returns newest-first instead of the chronological
// default.
//
// A query is not a point-in-time snapshot: TigerBeetle may commit accounts
// while one is being served, so a query running concurrently with creates can
// read-skew, and paging through a moving set can miss or repeat accounts. Page
// by Timestamp (using the last result's Timestamp as the next TimestampMin) to
// keep that bounded.
type QueryFilter struct {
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

func (f QueryFilter) Validate() []validation.FieldError {
	var vErrs []validation.FieldError

	if fErr := validation.Uint128(f.UserData128, "user_data_128", "User data 128"); fErr != nil {
		vErrs = append(vErrs, *fErr)
	}
	if f.Limit > MaxDataSize {
		vErrs = append(vErrs, validation.AboveMax("limit", "Limit", MaxDataSize))
	}

	return vErrs
}

func (f QueryFilter) withDefaults() QueryFilter {
	if f.Limit == 0 {
		f.Limit = defaultListLimit
	}
	return f
}

func (f QueryFilter) toRepo() queryFilter {
	return queryFilter{
		UserData128:  f.UserData128,
		TimestampMin: f.TimestampMin,
		TimestampMax: f.TimestampMax,
		UserData64:   f.UserData64,
		Ledger:       f.Ledger,
		Limit:        f.Limit,
		UserData32:   f.UserData32,
		Code:         f.Code,
		Reversed:     f.Reversed,
	}
}

func (s Service) Query(ctx context.Context, f QueryFilter) ([]Account, error) {
	logger := logging.LoggerFromContext(ctx)

	if vErrs := f.Validate(); vErrs != nil {
		logger.WarnContext(ctx, "invalid query accounts request", "errors", vErrs)
		return nil, validation.NewError(vErrs)
	}

	accounts, err := s.repo.query(ctx, f.withDefaults().toRepo())
	if err != nil {
		logger.ErrorContext(ctx, "error querying accounts", "error", err)
		return nil, fmt.Errorf("error querying accounts: %w", err)
	}

	as := make([]Account, 0, len(accounts))
	for i := range accounts {
		as = append(as, newAccountFromRepo(accounts[i]))
	}

	return as, nil
}

type repo interface {
	create(context.Context, []account) (repoCreateResult, error)
	list(context.Context, []*big.Int) ([]account, error)
	listBalances(context.Context, balanceFilter) ([]balance, error)
	query(context.Context, queryFilter) ([]account, error)
}

type publisher interface {
	Publish(context.Context, string, []byte) error
}
