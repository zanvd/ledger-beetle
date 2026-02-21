package account

import (
	"errors"
	"math/big"
	"testing"
)

func TestService_Create(t *testing.T) {
	t.Run("no error is returned", func(t *testing.T) {
		s := NewService(&MockRepo{})
		got := s.Create([]Account{})
		if got != nil {
			t.Errorf("got %v, want nil", got)
		}
	})
	t.Run("an error is returned", func(t *testing.T) {
		s := NewService(&MockRepo{
			err: errors.New("repo error"),
		})
		got := s.Create([]Account{})
		if got == nil {
			t.Error("got nil, want an error")
		}
	})
}

func TestService_List(t *testing.T) {
	accounts := []Account{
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
	t.Run("accounts are returned", func(t *testing.T) {
		r := &MockRepo{
			listRes: func() []account {
				repoAccounts := make([]account, 0, len(accounts))
				for _, a := range accounts {
					repoAccounts = append(repoAccounts, a.toRepo())
				}
				return repoAccounts
			}(),
		}
		s := NewService(r)

		got, gotErr := s.List([]big.Int{*big.NewInt(int64(1)), *big.NewInt(int64(2)), *big.NewInt(int64(3))})
		if gotErr != nil {
			t.Errorf("got %v, want nil", gotErr)
		}
		if len(got) > len(accounts) {
			t.Errorf("too many accounts returned, got %d, want %d", len(got), len(accounts))
			for _, g := range got {
				found := false
				for _, a := range accounts {
					if g.ID.Cmp(&a.ID) == 0 {
						found = true
						break
					}
				}
				if !found {
					t.Errorf("account %v not in mocked ledger", g.ID)
				}
			}
		}
		if len(got) < len(accounts) {
			t.Errorf("too few accounts returned, got %d, want %d", len(got), len(accounts))
			for _, a := range accounts {
				found := false
				for _, g := range got {
					if a.ID.Cmp(&g.ID) == 0 {
						found = true
						break
					}
				}
				if !found {
					t.Errorf("account %v not in results", a.ID)
				}
			}
		}
	})
}

type MockRepo struct {
	err     error
	listRes []account
}

func (r *MockRepo) create(accounts []account) error {
	return r.err
}

func (r *MockRepo) list(ids []big.Int) ([]account, error) { return r.listRes, r.err }
