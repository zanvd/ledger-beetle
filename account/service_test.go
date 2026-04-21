package account

import (
	"errors"
	"math/big"
	"testing"
)

func TestService_Create(t *testing.T) {
	t.Run("no error is returned", func(t *testing.T) {
		s := NewService(&mockRepo{createMock: func() error {
			return nil
		}})
		got := s.Create([]Account{})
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
		got := s.Create([]Account{})
		if got == nil {
			t.Error("got nil, want an error")
		}
	})
}

func TestService_List(t *testing.T) {
	accounts := []Account{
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

		got, gotErr := s.List([]big.Int{*big.NewInt(int64(1)), *big.NewInt(int64(2)), *big.NewInt(int64(3))})
		if gotErr != nil {
			t.Errorf("got %v, want nil", gotErr)
		}
		if len(got) != len(accounts) {
			t.Errorf("number of accounts doesn't match, got %d, want %d", len(got), len(accounts))
		}
	})
}

type mockRepo struct {
	createMock func() error
	listMock   func() ([]account, error)
}

func (r *mockRepo) create(_ []account) error {
	return r.createMock()
}

func (r *mockRepo) list(_ []big.Int) ([]account, error) {
	return r.listMock()
}
