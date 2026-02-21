package account

import (
	"errors"
	"math/big"
	"testing"

	"github.com/tigerbeetle/tigerbeetle-go/pkg/types"
)

func TestRepository_create(t *testing.T) {
	accounts := []account{{ID: *big.NewInt(int64(1))}, {ID: *big.NewInt(int64(2))}, {ID: *big.NewInt(int64(3))}}

	t.Run("no error is returned", func(t *testing.T) {
		l := &MockLedger{
			createRes: []types.AccountEventResult{
				{
					Index:  0,
					Result: types.AccountOK,
				},
				{
					Index:  1,
					Result: types.AccountOK,
				},
				{
					Index:  2,
					Result: types.AccountOK,
				},
			},
		}
		r := newRepository(l)

		got := r.Create(accounts)
		if got != nil {
			t.Errorf("got %q, want \"nil\"", got)
		}
	})
	t.Run("a ledger error is handled", func(t *testing.T) {
		l := &MockLedger{
			err: errors.New("test error"),
		}
		r := newRepository(l)

		want := LedgerError
		got := r.Create(accounts)
		if !errors.Is(got, want) {
			t.Errorf("got %q, want %q", got, want)
		}
	})
	t.Run("a result error is handled", func(t *testing.T) {
		l := &MockLedger{
			createRes: []types.AccountEventResult{
				{
					Index:  1,
					Result: types.AccountExists,
				},
			},
		}
		r := newRepository(l)

		want := ResultError
		got := r.Create(accounts)
		if !errors.Is(got, want) {
			t.Errorf("got %q, want %q", got, want)
		}
	})
}

func TestRepository_list(t *testing.T) {
	accounts := []account{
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
		l := &MockLedger{
			listRes: func() []types.Account {
				ledgerAccounts := make([]types.Account, 0, len(accounts))
				for _, a := range accounts {
					ledgerAccounts = append(ledgerAccounts, a.toLedger())
				}
				return ledgerAccounts
			}(),
		}
		r := newRepository(l)

		got, gotErr := r.List([]big.Int{*big.NewInt(int64(1)), *big.NewInt(int64(2)), *big.NewInt(int64(3))})
		if gotErr != nil {
			t.Errorf("got %q, want \"nil\"", gotErr)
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
	t.Run("an error is handled", func(t *testing.T) {
		l := &MockLedger{
			err: errors.New("test error"),
		}
		r := newRepository(l)

		want := LedgerError
		res, got := r.List([]big.Int{*big.NewInt(int64(1))})
		if res != nil {
			t.Errorf("got %v result, want nil", res)
		}
		if !errors.Is(got, want) {
			t.Errorf("got %q, want %q", got, want)
		}
	})
}

type MockLedger struct {
	err       error
	createRes []types.AccountEventResult
	listRes   []types.Account
}

func (l MockLedger) createAccounts(_ []types.Account) ([]types.AccountEventResult, error) {
	return l.createRes, l.err
}

func (l MockLedger) listAccounts(_ []types.Uint128) ([]types.Account, error) {
	return l.listRes, l.err
}
