package transfer

import (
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
	tests := []struct {
		name        string
		mockFn      func() ([]beetle.CreateTransferResult, error)
		expectedErr error
	}{
		{
			name: "a nil is returned",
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
			expectedErr: nil,
		},
		{
			name: "a ledger error is handled",
			mockFn: func() ([]beetle.CreateTransferResult, error) {
				return nil, errors.New("ledger error")
			},
			expectedErr: LedgerError,
		},
		{
			name: "a ledger error is handled",
			mockFn: func() ([]beetle.CreateTransferResult, error) {
				return []beetle.CreateTransferResult{
					{
						Status: beetle.TransferExists,
					},
				}, nil
			},
			expectedErr: ResultError,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l := &mockLedger{createTransfersMock: tt.mockFn}
			r := newRepository(l)

			got := r.Create(sampleTransfers())
			if !errors.Is(got, tt.expectedErr) {
				t.Errorf("expected error %v, got %v", tt.expectedErr, got)
			}
		})
	}
}

func TestRepository_list(t *testing.T) {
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
			expectedErr: LedgerError,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l := &mockLedger{listTransfersMock: tt.mockFn}
			r := newRepository(l)

			got, gotErr := r.List([]big.Int{*big.NewInt(1), *big.NewInt(2), *big.NewInt(3)})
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
