package account

import (
	"context"
	"errors"
	"math/big"
	"testing"
)

func TestService_Create(t *testing.T) {
	ctx := context.Background()

	t.Run("result is handled", func(t *testing.T) {
		s := NewService(&mockRepo{createMock: func() (repoCreateResult, error) {
			return repoCreateResult{
				created: []account{{Ledger: 1, Code: 1}},
				failed: []repoCreateFailure{
					{index: 1, key: "account_exists", msg: "an account already exists with this id"},
				},
			}, nil
		}})
		got, gotErr := s.Create(ctx, []Account{{Ledger: 1, Code: 1}, {Ledger: 1, Code: 2}})
		if len(got.Created) != 1 {
			t.Errorf("got %d created accounts, want 1", len(got.Created))
		}
		if len(got.Failed) != 1 {
			t.Errorf("got %d failed accounts, want 1", len(got.Failed))
		}
		if gotErr != nil {
			t.Errorf("got %v error, want nil error", gotErr)
		}
	})
	t.Run("an error is handled", func(t *testing.T) {
		s := NewService(&mockRepo{
			createMock: func() (repoCreateResult, error) {
				return repoCreateResult{}, errors.New("repo error")
			},
		})
		got, gotErr := s.Create(ctx, []Account{})
		if len(got.Created) != 0 {
			t.Errorf("got %v created accounts, want nil", got)
		}
		if len(got.Failed) != 0 {
			t.Errorf("got %v failures, want nil", got)
		}
		if gotErr == nil {
			t.Error("got nil error, want an error")
		}
	})
}

func TestService_List(t *testing.T) {
	ctx := context.Background()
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

		got, gotErr := s.List(ctx, []*big.Int{big.NewInt(1), big.NewInt(2), big.NewInt(3)})
		if gotErr != nil {
			t.Errorf("got %v, want nil", gotErr)
		}
		if len(got) != len(accounts) {
			t.Errorf("number of accounts doesn't match, got %d, want %d", len(got), len(accounts))
		}
	})
}

type mockRepo struct {
	createMock func() (repoCreateResult, error)
	listMock   func() ([]account, error)
}

func (r *mockRepo) create(_ context.Context, _ []account) (repoCreateResult, error) {
	return r.createMock()
}

func (r *mockRepo) list(_ context.Context, _ []*big.Int) ([]account, error) {
	return r.listMock()
}
