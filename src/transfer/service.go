package transfer

import (
	"context"
	"encoding/json"
	"fmt"
	"math/big"
	"sync"

	"ledger-beetle/logging"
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

type Transfer struct {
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

func newTransferFromRepo(t transfer) Transfer {
	return Transfer{
		ID:              t.ID,
		DebitAccountID:  t.DebitAccountID,
		CreditAccountID: t.CreditAccountID,
		Amount:          t.Amount,
		PendingID:       t.PendingID,
		UserData128:     t.UserData128,
		UserData64:      t.UserData64,
		UserData32:      t.UserData32,
		Timeout:         t.Timeout,
		Ledger:          t.Ledger,
		Code:            t.Code,
		Flags:           t.Flags,
		Timestamp:       t.Timestamp,
	}
}

func (t Transfer) toRepo() transfer {
	return transfer{
		ID:              t.ID,
		DebitAccountID:  t.DebitAccountID,
		CreditAccountID: t.CreditAccountID,
		Amount:          t.Amount,
		PendingID:       t.PendingID,
		UserData128:     t.UserData128,
		UserData64:      t.UserData64,
		UserData32:      t.UserData32,
		Timeout:         t.Timeout,
		Ledger:          t.Ledger,
		Code:            t.Code,
		Flags:           t.Flags,
		Timestamp:       t.Timestamp,
	}
}

type CreateResult struct {
	Created []Transfer
	Failed  []CreateFailure
}

type CreateFailure struct {
	Index int
	Key   string
	Msg   string
}

// CreateTransferDest is the event destination (Kafka topic / RabbitMQ
// queue) transfer creation events are published to. Exported so callers
// wiring up the event publisher (e.g. main.go) can declare it upfront.
var CreateTransferDest = "transfer.create"

func (s Service) Create(ctx context.Context, transfers []Transfer) (CreateResult, error) {
	logger := logging.LoggerFromContext(ctx)

	ts := make([]transfer, 0, len(transfers))
	for i := range transfers {
		ts = append(ts, transfers[i].toRepo())
	}

	repoRes, err := s.repo.create(ctx, ts)
	if err != nil {
		logger.ErrorContext(ctx, "error creating transfers", "error", err)
		return CreateResult{}, fmt.Errorf("error creating transfers: %w", err)
	}

	res := CreateResult{
		Created: make([]Transfer, 0, len(repoRes.created)),
		Failed:  make([]CreateFailure, 0, len(repoRes.failed)),
	}
	for i := range repoRes.created {
		res.Created = append(res.Created, newTransferFromRepo(repoRes.created[i]))
	}
	for i := range repoRes.failed {
		res.Failed = append(res.Failed, CreateFailure{
			Index: repoRes.failed[i].index,
			Key:   repoRes.failed[i].key,
			Msg:   repoRes.failed[i].msg,
		})
	}

	s.publisherWg.Add(1)
	go func(pubCtx context.Context, createdTransfers []Transfer) {
		defer s.publisherWg.Done()
		defer func() {
			if r := recover(); r != nil {
				logger.ErrorContext(pubCtx, "panic while publishing transfers", "panic", r)
			}
		}()

		for i := range createdTransfers {
			t, err := json.Marshal(createdTransfers[i])
			if err != nil {
				logger.ErrorContext(pubCtx, "error marshaling transfer", "id", createdTransfers[i].ID, "error", err)
				continue
			}
			if err := s.publisher.Publish(pubCtx, CreateTransferDest, t); err != nil {
				logger.ErrorContext(pubCtx, "error publishing transfer", "id", createdTransfers[i].ID, "error", err)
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
		return fmt.Errorf("timed out waiting for transfer publishes to finish: %w", ctx.Err())
	}
}

func (s Service) List(ctx context.Context, ids []*big.Int) ([]Transfer, error) {
	logger := logging.LoggerFromContext(ctx)

	transfers, err := s.repo.list(ctx, ids)
	if err != nil {
		logger.ErrorContext(ctx, "error listing transfers", "error", err)
		return nil, fmt.Errorf("error listing transfers: %w", err)
	}

	ts := make([]Transfer, 0, len(transfers))
	for i := range transfers {
		ts = append(ts, newTransferFromRepo(transfers[i]))
	}

	return ts, nil
}

type repo interface {
	create(context.Context, []transfer) (repoCreateResult, error)
	list(context.Context, []*big.Int) ([]transfer, error)
}

type publisher interface {
	Publish(context.Context, string, []byte) error
}
