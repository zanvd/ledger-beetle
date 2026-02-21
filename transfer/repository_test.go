package transfer

import (
	"errors"
	"math/big"
	"testing"

	"github.com/tigerbeetle/tigerbeetle-go/pkg/types"
)

func TestRepository_create(t *testing.T) {
	transfers := []transfer{{ID: *big.NewInt(int64(1))}, {ID: *big.NewInt(int64(2))}, {ID: *big.NewInt(int64(3))}}

	t.Run("no error is returned", func(t *testing.T) {
		l := &MockLedger{
			createRes: []types.TransferEventResult{
				{
					Index:  0,
					Result: types.TransferOK,
				},
				{
					Index:  1,
					Result: types.TransferOK,
				},
				{
					Index:  2,
					Result: types.TransferOK,
				},
			},
		}
		r := newRepository(l)

		got := r.Create(transfers)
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
		got := r.Create(transfers)
		if !errors.Is(got, want) {
			t.Errorf("got %q, want %q", got, want)
		}
	})
	t.Run("a result error is handled", func(t *testing.T) {
		l := &MockLedger{
			createRes: []types.TransferEventResult{
				{
					Index:  1,
					Result: types.TransferExists,
				},
			},
		}
		r := newRepository(l)

		want := ResultError
		got := r.Create(transfers)
		if !errors.Is(got, want) {
			t.Errorf("got %q, want %q", got, want)
		}
	})
}

func TestRepository_list(t *testing.T) {
	transfers := []transfer{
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
		l := &MockLedger{
			listRes: func() []types.Transfer {
				ledgerTransfers := make([]types.Transfer, 0, len(transfers))
				for _, tx := range transfers {
					ledgerTransfers = append(ledgerTransfers, tx.toLedger())
				}
				return ledgerTransfers
			}(),
		}
		r := newRepository(l)

		got, gotErr := r.List([]big.Int{*big.NewInt(int64(1)), *big.NewInt(int64(2)), *big.NewInt(int64(3))})
		if gotErr != nil {
			t.Errorf("got %q, want \"nil\"", gotErr)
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
	createRes []types.TransferEventResult
	listRes   []types.Transfer
}

func (l MockLedger) createTransfers(_ []types.Transfer) ([]types.TransferEventResult, error) {
	return l.createRes, l.err
}

func (l MockLedger) listTransfers(_ []types.Uint128) ([]types.Transfer, error) {
	return l.listRes, l.err
}
