package account

import (
	"context"
	"fmt"
	"math/big"

	"ledger-beetle/event"
	"ledger-beetle/logging"
)

type Service struct {
	pubBatch *event.Batch[Account]
	repo     repo
}

func NewService(p publisher, r repo) *Service {
	return &Service{
		pubBatch: event.NewBatch(p, CreateAccDest, "account", func(a Account) *big.Int { return a.ID }),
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
	}
}

type CreateResult struct {
	Created []Account
	Failed  []CreateFailure
}

type CreateFailure struct {
	Index int
	Key   string
	Msg   string
}

// CreateAccDest is the event destination (Kafka topic / RabbitMQ queue)
// account creation events are published to. Exported so callers wiring up
// the event publisher (e.g. main.go) can declare it upfront.
var CreateAccDest = "account.create"

func (s Service) Create(ctx context.Context, accounts []Account) (CreateResult, error) {
	logger := logging.LoggerFromContext(ctx)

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
		Created: make([]Account, 0, len(repoRes.created)),
		Failed:  make([]CreateFailure, 0, len(repoRes.failed)),
	}
	for i := range repoRes.created {
		res.Created = append(res.Created, newAccountFromRepo(repoRes.created[i]))
	}
	for i := range repoRes.failed {
		res.Failed = append(res.Failed, CreateFailure{
			Index: repoRes.failed[i].index,
			Key:   repoRes.failed[i].key,
			Msg:   repoRes.failed[i].msg,
		})
	}

	s.pubBatch.Go(ctx, res.Created)

	return res, nil
}

func (s Service) Close(ctx context.Context) error {
	return s.pubBatch.Wait(ctx)
}

func (s Service) List(ctx context.Context, ids []*big.Int) ([]Account, error) {
	logger := logging.LoggerFromContext(ctx)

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

// BalanceFilter selects which of an account's balance snapshots ListBalances
// returns. AccountID and Limit are required; every other filter field is
// optional and a zero value disables it.
//
// Debits and Credits select which side the transfer that produced the
// snapshot touched, and Reversed returns newest-first instead of the
// chronological default. With neither Debits nor Credits set nothing
// matches, so callers are expected to set at least one.
type BalanceFilter struct {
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
		Debits:       f.Debits,
		Credits:      f.Credits,
		Reversed:     f.Reversed,
	}
}

func (s Service) ListBalances(ctx context.Context, f BalanceFilter) ([]Balance, error) {
	logger := logging.LoggerFromContext(ctx)

	balances, err := s.repo.listBalances(ctx, f.toRepo())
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

type repo interface {
	create(context.Context, []account) (repoCreateResult, error)
	list(context.Context, []*big.Int) ([]account, error)
	listBalances(context.Context, balanceFilter) ([]balance, error)
}

type publisher interface {
	Publish(context.Context, string, []byte) error
}
