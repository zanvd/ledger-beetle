package transfer

import (
	"errors"
	"math/big"
	"testing"
)

func TestService_Create(t *testing.T) {
	t.Run("no error is returned", func(t *testing.T) {
		s := NewService(&MockRepo{})
		got := s.Create([]Transfer{})
		if got != nil {
			t.Errorf("got %v, want nil", got)
		}
	})
	t.Run("an error is returned", func(t *testing.T) {
		s := NewService(&MockRepo{
			err: errors.New("repo error"),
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
			ID: *big.NewInt(int64(1)),
		},
		{
			ID: *big.NewInt(int64(2)),
		},
		{
			ID: *big.NewInt(int64(3)),
		},
	}
	t.Run("transfers are returned", func(t *testing.T) {
		r := &MockRepo{
			listRes: func() []transfer {
				repoTransfers := make([]transfer, 0, len(transfers))
				for _, tx := range transfers {
					repoTransfers = append(repoTransfers, tx.toRepo())
				}
				return repoTransfers
			}(),
		}
		s := NewService(r)

		got, gotErr := s.List([]big.Int{*big.NewInt(int64(1)), *big.NewInt(int64(2)), *big.NewInt(int64(3))})
		if gotErr != nil {
			t.Errorf("got %v, want nil", gotErr)
		}
		if len(got) > len(transfers) {
			t.Errorf("too many transfers returned, got %d, want %d", len(got), len(transfers))
			for _, g := range got {
				found := false
				for _, tx := range transfers {
					if g.ID.Cmp(&tx.ID) == 0 {
						found = true
						break
					}
				}
				if !found {
					t.Errorf("transfer %v not in mocked ledger", g.ID)
				}
			}
		}
		if len(got) < len(transfers) {
			t.Errorf("too few transfers returned, got %d, want %d", len(got), len(transfers))
			for _, tx := range transfers {
				found := false
				for _, g := range got {
					if tx.ID.Cmp(&g.ID) == 0 {
						found = true
						break
					}
				}
				if !found {
					t.Errorf("transfer %v not in results", tx.ID)
				}
			}
		}
	})
}

type MockRepo struct {
	err     error
	listRes []transfer
}

func (r *MockRepo) create(_ []transfer) error {
	return r.err
}

func (r *MockRepo) list(_ []big.Int) ([]transfer, error) { return r.listRes, r.err }
