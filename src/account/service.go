package account

import (
	"context"
	"encoding/json"
	"fmt"
	"ledger-beetle/logging"
	"math/big"
	"sync"
)

type Service struct {
	publisher   publisher
	publisherWg *sync.WaitGroup
	repo        repo
}

func NewService(p publisher, r repo) *Service {
	return &Service{
		publisher:   p,
		publisherWg: &sync.WaitGroup{},
		repo:        r,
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

	s.publisherWg.Add(1)
	go func(pubCtx context.Context, createdAccounts []Account) {
		defer s.publisherWg.Done()
		defer func() {
			if r := recover(); r != nil {
				logger.ErrorContext(pubCtx, "panic while publishing accounts", "panic", r)
			}
		}()

		for i := range createdAccounts {
			a, err := json.Marshal(createdAccounts[i])
			if err != nil {
				logger.ErrorContext(pubCtx, "error marshaling account", "id", createdAccounts[i].ID, "error", err)
				continue
			}
			if err := s.publisher.Publish(pubCtx, CreateAccDest, a); err != nil {
				logger.ErrorContext(pubCtx, "error publishing account", "id", createdAccounts[i].ID, "error", err)
			}
		}
	}(context.WithoutCancel(ctx), res.Created)

	return res, nil
}

func (s Service) Close(ctx context.Context) error {
	done := make(chan struct{})
	go func() {
		s.publisherWg.Wait()
		close(done)
	}()

	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("timed out waiting for account publishes to finish: %w", ctx.Err())
	}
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
	create(context.Context, []account) (repoCreateResult, error)
	list(context.Context, []*big.Int) ([]account, error)
}

type publisher interface {
	Publish(context.Context, string, []byte) error
}
