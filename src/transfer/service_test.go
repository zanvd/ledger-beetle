package transfer

import (
	"context"
	"errors"
	"math/big"
	"testing"
)

func TestService_Create(t *testing.T) {
	ctx := context.Background()

	t.Run("no error is returned", func(t *testing.T) {
		s := NewService(&mockRepo{
			createMock: func() ([]transfer, error) {
				return []transfer{{Ledger: 1, Code: 1}}, nil
			},
		})
		got, gotErr := s.Create(ctx, []Transfer{})
		if len(got) != 1 {
			t.Errorf("got %d transfers, want 1", len(got))
		}
		if gotErr != nil {
			t.Errorf("got %v, want nil", gotErr)
		}
	})
	t.Run("an error is returned", func(t *testing.T) {
		s := NewService(&mockRepo{
			createMock: func() ([]transfer, error) {
				return nil, errors.New("repo error")
			},
		})
		got, gotErr := s.Create(ctx, []Transfer{})
		if got != nil {
			t.Errorf("got %v, want nil", got)
		}
		if gotErr == nil {
			t.Error("got nil, want an error")
		}
	})
}

func TestService_List(t *testing.T) {
	ctx := context.Background()

	transfers := []Transfer{
		{
			ID: big.NewInt(1),
		},
		{
			ID: big.NewInt(2),
		},
		{
			ID: big.NewInt(3),
		},
	}
	t.Run("transfers are returned", func(t *testing.T) {
		r := &mockRepo{
			listMock: func() ([]transfer, error) {
				repoTransfers := make([]transfer, 0, len(transfers))
				for _, tx := range transfers {
					repoTransfers = append(repoTransfers, tx.toRepo())
				}
				return repoTransfers, nil
			},
		}
		s := NewService(r)

		got, gotErr := s.List(ctx, []*big.Int{big.NewInt(1), big.NewInt(2), big.NewInt(3)})
		if gotErr != nil {
			t.Errorf("got %v, want nil", gotErr)
		}
		if len(got) != len(transfers) {
			t.Errorf("number of transfers doesn't match, got %d, want %d", len(got), len(transfers))
		}
	})
}

type mockRepo struct {
	createMock func() ([]transfer, error)
	listMock   func() ([]transfer, error)
}

func (r mockRepo) create(_ context.Context, _ []transfer) ([]transfer, error) {
	return r.createMock()
}

func (r mockRepo) list(_ context.Context, _ []*big.Int) ([]transfer, error) {
	return r.listMock()
}
