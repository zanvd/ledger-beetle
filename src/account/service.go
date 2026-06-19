package account

import (
	"context"
	"fmt"
	"math/big"

	"ledger-beetle/logging"
)

type Service struct {
	repo repo
}

func NewService(r repo) *Service {
	return &Service{repo: r}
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

func (s Service) Create(ctx context.Context, accounts []Account) ([]Account, error) {
	logger := logging.LoggerFromContext(ctx)

	repoAccounts := make([]account, 0, len(accounts))
	for i := range accounts {
		repoAccounts = append(repoAccounts, accounts[i].toRepo())
	}

	repoAccounts, err := s.repo.create(ctx, repoAccounts)
	if err != nil {
		logger.ErrorContext(ctx, "error creating accounts", "error", err)
		return nil, fmt.Errorf("error creating accounts: %w", err)
	}

	res := make([]Account, 0, len(repoAccounts))
	for i := range repoAccounts {
		res = append(res, newAccountFromRepo(repoAccounts[i]))
	}

	return res, nil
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

type repo interface {
	create(context.Context, []account) ([]account, error)
	list(context.Context, []*big.Int) ([]account, error)
}
