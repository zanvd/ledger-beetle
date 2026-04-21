package transfer

import (
	"errors"
	"math/big"
	"testing"
)

func TestService_Create(t *testing.T) {
	t.Run("no error is returned", func(t *testing.T) {
		s := NewService(&mockRepo{
			createMock: func() error {
				return nil
			},
		})
		got := s.Create([]Transfer{})
		if got != nil {
			t.Errorf("got %v, want nil", got)
		}
	})
	t.Run("an error is returned", func(t *testing.T) {
		s := NewService(&mockRepo{
			createMock: func() error {
				return errors.New("repo error")
			},
		})
		got := s.Create([]Transfer{})
		if got == nil {
			t.Error("got nil, want an error")
		}
	})
}

func TestService_List(t *testing.T) {
	transfers := []Transfer{
		{
			ID: big.NewInt(int64(1)),
		},
		{
			ID: big.NewInt(int64(2)),
		},
		{
			ID: big.NewInt(int64(3)),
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

		got, gotErr := s.List([]big.Int{*big.NewInt(int64(1)), *big.NewInt(int64(2)), *big.NewInt(int64(3))})
		if gotErr != nil {
			t.Errorf("got %v, want nil", gotErr)
		}
		if len(got) != len(transfers) {
			t.Errorf("number of transfers doesn't match, got %d, want %d", len(got), len(transfers))
		}
	})
}

type mockRepo struct {
	createMock func() error
	listMock   func() ([]transfer, error)
}

func (r mockRepo) create(_ []transfer) error {
	return r.createMock()
}

func (r mockRepo) list(_ []big.Int) ([]transfer, error) {
	return r.listMock()
}
