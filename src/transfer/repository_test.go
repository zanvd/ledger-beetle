package transfer

import (
	"context"
	"errors"
	"math/big"
	"testing"

	beetle "github.com/tigerbeetle/tigerbeetle-go"
)

func sampleTransfers() []transfer {
	return []transfer{
		{
			ID:              big.NewInt(1),
			DebitAccountID:  big.NewInt(10),
			CreditAccountID: big.NewInt(20),
			Amount:          big.NewInt(123),
		},
		{
			ID:              big.NewInt(2),
			DebitAccountID:  big.NewInt(11),
			CreditAccountID: big.NewInt(21),
			Amount:          big.NewInt(123),
		},
		{
			ID:              big.NewInt(3),
			DebitAccountID:  big.NewInt(12),
			CreditAccountID: big.NewInt(22),
			Amount:          big.NewInt(123),
		},
	}
}

func TestRepository_create(t *testing.T) {
	ctx := context.Background()
	ledgerErr := errors.New("ledger error")

	tests := []struct {
		name              string
		mockFn            func() ([]beetle.CreateTransferResult, error)
		expectedTxCount   int
		expectedResErrKey string
		expectErr         bool
	}{
		{
			name: "transfers are created",
			mockFn: func() ([]beetle.CreateTransferResult, error) {
				return []beetle.CreateTransferResult{
					{
						Status: beetle.TransferCreated,
					},
					{
						Status: beetle.TransferCreated,
					},
					{
						Status: beetle.TransferCreated,
					},
				}, nil
			},
			expectedTxCount: 3,
			expectErr:       false,
		},
		{
			name: "a ledger error is handled",
			mockFn: func() ([]beetle.CreateTransferResult, error) {
				return nil, ledgerErr
			},
			expectedTxCount: 0,
			expectErr:       true,
		},
		{
			name: "a result error is handled",
			mockFn: func() ([]beetle.CreateTransferResult, error) {
				return []beetle.CreateTransferResult{
					{
						Status: beetle.TransferCreated,
					},
					{
						Status: beetle.TransferExists,
					},
					{
						Status: beetle.TransferCreated,
					},
				}, nil
			},
			expectedTxCount:   2,
			expectedResErrKey: "transfer_exists",
			expectErr:         false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l := &mockLedger{createTransfersMock: tt.mockFn}
			r := NewRepository(l)

			res, gotErr := r.create(ctx, sampleTransfers())
			if tt.expectedTxCount != len(res.created) {
				t.Errorf("expected %d transfers, got %d", tt.expectedTxCount, len(res.created))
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
	transfers := sampleTransfers()

	tests := []struct {
		name        string
		mockFn      func() ([]beetle.Transfer, error)
		expectedRes []transfer
		expectedErr error
	}{
		{
			name: "transfers are returned",
			mockFn: func() ([]beetle.Transfer, error) {
				ledgerTransfers := make([]beetle.Transfer, 0, len(transfers))
				for _, tx := range transfers {
					tx.initDefaults()
					ledgerTransfers = append(ledgerTransfers, tx.toLedger())
				}
				return ledgerTransfers, nil
			},
			expectedRes: transfers,
			expectedErr: nil,
		},
		{
			name: "an error is handled",
			mockFn: func() ([]beetle.Transfer, error) {
				return nil, errors.New("ledger error")
			},
			expectedRes: nil,
			expectedErr: ledgerError,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l := &mockLedger{listTransfersMock: tt.mockFn}
			r := NewRepository(l)

			got, gotErr := r.list(ctx, []*big.Int{big.NewInt(1), big.NewInt(2), big.NewInt(3)})
			if !errors.Is(gotErr, tt.expectedErr) {
				t.Errorf("expected error %v, got %v", tt.expectedErr, gotErr)
			}
			if len(got) != len(tt.expectedRes) {
				t.Errorf("number of transfers doesn't match, got %d, want %d", len(got), len(tt.expectedRes))
			}
		})
	}
}

type mockLedger struct {
	createTransfersMock func() ([]beetle.CreateTransferResult, error)
	listTransfersMock   func() ([]beetle.Transfer, error)
}

func (l mockLedger) CreateTransfers(_ []beetle.Transfer) ([]beetle.CreateTransferResult, error) {
	return l.createTransfersMock()
}

func (l mockLedger) LookupTransfers(_ []beetle.Uint128) ([]beetle.Transfer, error) {
	return l.listTransfersMock()
}
