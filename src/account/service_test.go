package account

import (
	"errors"
	"math/big"
	"testing"
)

func TestService_Create(t *testing.T) {
	t.Run("no error is returned", func(t *testing.T) {
		s := NewService(&mockRepo{createMock: func() ([]account, error) {
			return []account{{Ledger: 1, Code: 1}}, nil
		}})
		got, gotErr := s.Create([]Account{{Ledger: 1, Code: 1}})
		if len(got) != 1 {
			t.Errorf("got %d accounts, want 1", len(got))
		}
		if gotErr != nil {
			t.Errorf("got %v error, want nil error", gotErr)
		}
	})
	t.Run("an error is returned", func(t *testing.T) {
		s := NewService(&mockRepo{
			createMock: func() ([]account, error) {
				return nil, errors.New("repo error")
			},
		})
		got, gotErr := s.Create([]Account{})
		if got != nil {
			t.Errorf("got %v, want nil", got)
		}
		if gotErr == nil {
			t.Error("got nil error, want an error")
		}
	})
}

func TestService_List(t *testing.T) {
	accounts := []Account{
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
	t.Run("accounts are returned", func(t *testing.T) {
		r := &mockRepo{
			listMock: func() ([]account, error) {
				repoAccounts := make([]account, 0, len(accounts))
				for _, a := range accounts {
					repoAccounts = append(repoAccounts, a.toRepo())
				}
				return repoAccounts, nil
			},
		}
		s := NewService(r)

		got, gotErr := s.List([]*big.Int{big.NewInt(1), big.NewInt(2), big.NewInt(3)})
		if gotErr != nil {
			t.Errorf("got %v, want nil", gotErr)
		}
		if len(got) != len(accounts) {
			t.Errorf("number of accounts doesn't match, got %d, want %d", len(got), len(accounts))
		}
	})
}

type mockRepo struct {
	createMock func() ([]account, error)
	listMock   func() ([]account, error)
}

func (r *mockRepo) create(_ []account) ([]account, error) {
	return r.createMock()
}

func (r *mockRepo) list(_ []*big.Int) ([]account, error) {
	return r.listMock()
}
