package account

import (
	"context"
	"errors"
	"math/big"
	"testing"

	"github.com/google/go-cmp/cmp"
	beetle "github.com/tigerbeetle/tigerbeetle-go"
)

func TestRepository_create(t *testing.T) {
	ctx := context.Background()
	accounts := []account{{Ledger: 1, Code: 1}, {Ledger: 1, Code: 2}, {Ledger: 2, Code: 1}}
	ledgerErr := errors.New("ledger error")

	tests := []struct {
		name              string
		mockFn            func() ([]beetle.CreateAccountResult, error)
		expectedAccCount  int
		expectedResErrKey string
		expectErr         bool
	}{
		{
			name: "accounts are created",
			mockFn: func() ([]beetle.CreateAccountResult, error) {
				return []beetle.CreateAccountResult{
					{
						Status: beetle.AccountCreated,
					},
					{
						Status: beetle.AccountCreated,
					},
					{
						Status: beetle.AccountCreated,
					},
				}, nil
			},
			expectedAccCount: 3,
			expectErr:        false,
		},
		{
			name: "a ledger error is handled",
			mockFn: func() ([]beetle.CreateAccountResult, error) {
				return nil, ledgerErr
			},
			expectedAccCount: 0,
			expectErr:        true,
		},
		{
			name: "a result error is handled",
			mockFn: func() ([]beetle.CreateAccountResult, error) {
				return []beetle.CreateAccountResult{
					{
						Status: beetle.AccountCreated,
					},
					{
						Status: beetle.AccountCodeMustNotBeZero,
					},
				}, nil
			},
			expectedAccCount:  1,
			expectedResErrKey: "account_code_must_not_be_zero",
			expectErr:         false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l := &mockLedger{createAccountsMock: tt.mockFn}
			r := NewRepository(l)

			res, gotErr := r.create(ctx, accounts)
			if len(res.created) != tt.expectedAccCount {
				t.Errorf("expected %d accounts, got %d", tt.expectedAccCount, len(res.created))
			}
			if tt.expectedResErrKey != "" {
				if len(res.failed) == 0 {
					t.Errorf("expected result failure, got none")
				} else if res.failed[0].key != tt.expectedResErrKey {
					t.Errorf("expected result failure key %q, got %q", tt.expectedResErrKey, res.failed[0].key)
				}
			}
			if tt.expectErr && gotErr == nil {
				t.Errorf("expected error, got none")
			} else if !tt.expectErr && gotErr != nil {
				t.Errorf("expected no error, got %v", gotErr)
			}
		})
	}
}

func TestRepository_list(t *testing.T) {
	ctx := context.Background()
	accounts := []account{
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

	tests := []struct {
		name        string
		mockFn      func() ([]beetle.Account, error)
		expectedRes []account
		expectedErr error
	}{
		{
			name: "accounts are returned",
			mockFn: func() ([]beetle.Account, error) {
				ledgerAccounts := make([]beetle.Account, 0, len(accounts))
				for _, a := range accounts {
					a.initDefaults()
					ledgerAccounts = append(ledgerAccounts, a.toLedger())
				}
				return ledgerAccounts, nil
			},
			expectedRes: accounts,
			expectedErr: nil,
		},
		{
			name: "an error is handled",
			mockFn: func() ([]beetle.Account, error) {
				return nil, errors.New("ledger error")
			},
			expectedRes: nil,
			expectedErr: ledgerError,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l := &mockLedger{listAccountsMock: tt.mockFn}
			r := NewRepository(l)

			got, gotErr := r.list(ctx, []*big.Int{big.NewInt(1), big.NewInt(2), big.NewInt(3)})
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
	createAccountsMock func() ([]beetle.CreateAccountResult, error)
	listAccountsMock   func() ([]beetle.Account, error)
}

func (l mockLedger) CreateAccounts(_ []beetle.Account) ([]beetle.CreateAccountResult, error) {
	return l.createAccountsMock()
}

func (l mockLedger) LookupAccounts(_ []beetle.Uint128) ([]beetle.Account, error) {
	return l.listAccountsMock()
}
