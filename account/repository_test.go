package account

import (
	"errors"
	"math/big"
	"testing"

	"github.com/tigerbeetle/tigerbeetle-go/pkg/types"
)

func TestRepository_create(t *testing.T) {
	accounts := []account{{Ledger: 1, Code: 1}, {Ledger: 1, Code: 2}, {Ledger: 2, Code: 1}}

	tests := []struct {
		name        string
		mockFn      func() ([]types.AccountEventResult, error)
		expectedErr error
	}{
		{
			name: "a nil is returned",
			mockFn: func() ([]types.AccountEventResult, error) {
				return []types.AccountEventResult{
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
				}, nil
			},
			expectedErr: nil,
		},
		{
			name: "a ledger error is handled",
			mockFn: func() ([]types.AccountEventResult, error) {
				return nil, errors.New("ledger error")
			},
			expectedErr: LedgerError,
		},
		{
			name: "a result error is handled",
			mockFn: func() ([]types.AccountEventResult, error) {
				return []types.AccountEventResult{
					{
						Index:  1,
						Result: types.AccountExists,
					},
				}, nil
			},
			expectedErr: ResultError,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l := &mockLedger{createAccountsMock: tt.mockFn}
			r := newRepository(l)

			got := r.Create(accounts)
			if !errors.Is(got, tt.expectedErr) {
				t.Errorf("expected error %v, got %v", tt.expectedErr, got)
			}
		})
	}
}

func TestRepository_list(t *testing.T) {
	accounts := []account{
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

	tests := []struct {
		name        string
		mockFn      func() ([]types.Account, error)
		expectedRes []account
		expectedErr error
	}{
		{
			name: "accounts are returned",
			mockFn: func() ([]types.Account, error) {
				ledgerAccounts := make([]types.Account, 0, len(accounts))
				for _, a := range accounts {
					ledgerAccounts = append(ledgerAccounts, a.toLedger())
				}
				return ledgerAccounts, nil
			},
			expectedRes: accounts,
			expectedErr: nil,
		},
		{
			name: "an error is handled",
			mockFn: func() ([]types.Account, error) {
				return nil, errors.New("ledger error")
			},
			expectedRes: nil,
			expectedErr: LedgerError,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l := &mockLedger{listAccountsMock: tt.mockFn}
			r := newRepository(l)

			got, gotErr := r.List([]big.Int{*big.NewInt(int64(1)), *big.NewInt(int64(2)), *big.NewInt(int64(3))})
			if !errors.Is(gotErr, tt.expectedErr) {
				t.Errorf("expected error %v, got %v", tt.expectedErr, gotErr)
			}
			if len(got) != len(tt.expectedRes) {
				t.Errorf("number of accounts doesn't match, got %d, want %d", len(got), len(tt.expectedRes))
			}
		})
	}
}

type mockLedger struct {
	createAccountsMock func() ([]types.AccountEventResult, error)
	listAccountsMock   func() ([]types.Account, error)
}

func (l mockLedger) CreateAccounts(_ []types.Account) ([]types.AccountEventResult, error) {
	return l.createAccountsMock()
}

func (l mockLedger) LookupAccounts(_ []types.Uint128) ([]types.Account, error) {
	return l.listAccountsMock()
}
