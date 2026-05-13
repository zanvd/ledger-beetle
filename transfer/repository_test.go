package transfer

import (
	"errors"
	"math/big"
	"testing"

	"github.com/tigerbeetle/tigerbeetle-go/pkg/types"
)

func TestRepository_create(t *testing.T) {
	transfers := []transfer{{ID: big.NewInt(int64(1))}, {ID: big.NewInt(int64(2))}, {ID: big.NewInt(int64(3))}}

	tests := []struct {
		name        string
		mockFn      func() ([]types.TransferEventResult, error)
		expectedErr error
	}{
		{
			name: "a nil is returned",
			mockFn: func() ([]types.TransferEventResult, error) {
				return []types.TransferEventResult{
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
				}, nil
			},
			expectedErr: nil,
		},
		{
			name: "a ledger error is handled",
			mockFn: func() ([]types.TransferEventResult, error) {
				return nil, errors.New("ledger error")
			},
			expectedErr: LedgerError,
		},
		{
			name: "a ledger error is handled",
			mockFn: func() ([]types.TransferEventResult, error) {
				return []types.TransferEventResult{
					{
						Index:  1,
						Result: types.TransferExists,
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

			got := r.Create(transfers)
			if !errors.Is(got, tt.expectedErr) {
				t.Errorf("expected error %v, got %v", tt.expectedErr, got)
			}
		})
	}
}

func TestRepository_list(t *testing.T) {
	transfers := []transfer{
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
		mockFn      func() ([]types.Transfer, error)
		expectedRes []transfer
		expectedErr error
	}{
		{
			name: "transfers are returned",
			mockFn: func() ([]types.Transfer, error) {
				ledgerTransfers := make([]types.Transfer, 0, len(transfers))
				for _, tx := range transfers {
					ledgerTransfers = append(ledgerTransfers, tx.toLedger())
				}
				return ledgerTransfers, nil
			},
			expectedRes: transfers,
			expectedErr: nil,
		},
		{
			name: "an error is handled",
			mockFn: func() ([]types.Transfer, error) {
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

			got, gotErr := r.List([]big.Int{*big.NewInt(int64(1)), *big.NewInt(int64(2)), *big.NewInt(int64(3))})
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
	createTransfersMock func() ([]types.TransferEventResult, error)
	listTransfersMock   func() ([]types.Transfer, error)
}

func (l mockLedger) CreateTransfers(_ []types.Transfer) ([]types.TransferEventResult, error) {
	return l.createTransfersMock()
}

func (l mockLedger) LookupTransfers(_ []types.Uint128) ([]types.Transfer, error) {
	return l.listTransfersMock()
}
