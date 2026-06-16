package transfer

import (
	"fmt"
	"math/big"
)

type Service struct {
	repo repo
}

func NewService(r repo) *Service {
	return &Service{repo: r}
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

func (s Service) Create(transfers []Transfer) ([]Transfer, error) {
	ts := make([]transfer, 0, len(transfers))
	for i := range transfers {
		ts = append(ts, transfers[i].toRepo())
	}

	repoTransfers, err := s.repo.create(ts)
	if err != nil {
		return nil, fmt.Errorf("error creating transfers: %w", err)
	}

	res := make([]Transfer, len(repoTransfers))
	for i := range repoTransfers {
		res[i] = newTransferFromRepo(repoTransfers[i])
	}

	return res, nil
}

func (s Service) List(ids []*big.Int) ([]Transfer, error) {
	transfers, err := s.repo.list(ids)
	if err != nil {
		return nil, fmt.Errorf("error listing transfers: %w", err)
	}

	ts := make([]Transfer, 0, len(transfers))
	for i := range transfers {
		ts = append(ts, newTransferFromRepo(transfers[i]))
	}

	return ts, nil
}

type repo interface {
	create([]transfer) ([]transfer, error)
	list([]*big.Int) ([]transfer, error)
}
