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

func TestTransfer_initDefaults(t *testing.T) {
	t.Run("nil optional fields are defaulted to zero, not left nil", func(t *testing.T) {
		tx := transfer{Ledger: 1, Code: 1}
		tx.initDefaults()

		if tx.ID == nil {
			t.Fatal("expected ID to be assigned, got nil")
		}
		for name, got := range map[string]*big.Int{
			"DebitAccountID":  tx.DebitAccountID,
			"CreditAccountID": tx.CreditAccountID,
			"PendingID":       tx.PendingID,
			"UserData128":     tx.UserData128,
			"Amount":          tx.Amount,
		} {
			if got == nil {
				t.Errorf("expected %s to be defaulted to zero, got nil", name)
			} else if got.Sign() != 0 {
				t.Errorf("expected %s to default to 0, got %s", name, got)
			}
		}

		// The whole point of defaulting instead of leaving nil is that
		// toLedger() must not panic converting these fields to Uint128
		// (see beetle.BigIntToUint128, which panics on a nil *big.Int).
		tx.toLedger()
	})

	t.Run("explicit values are preserved", func(t *testing.T) {
		tx := transfer{
			DebitAccountID:  big.NewInt(10),
			CreditAccountID: big.NewInt(20),
			PendingID:       big.NewInt(30),
			UserData128:     big.NewInt(40),
			Amount:          big.NewInt(50),
		}
		tx.initDefaults()

		if tx.DebitAccountID.Cmp(big.NewInt(10)) != 0 {
			t.Errorf("expected DebitAccountID to stay 10, got %s", tx.DebitAccountID)
		}
		if tx.CreditAccountID.Cmp(big.NewInt(20)) != 0 {
			t.Errorf("expected CreditAccountID to stay 20, got %s", tx.CreditAccountID)
		}
		if tx.PendingID.Cmp(big.NewInt(30)) != 0 {
			t.Errorf("expected PendingID to stay 30, got %s", tx.PendingID)
		}
		if tx.UserData128.Cmp(big.NewInt(40)) != 0 {
			t.Errorf("expected UserData128 to stay 40, got %s", tx.UserData128)
		}
		if tx.Amount.Cmp(big.NewInt(50)) != 0 {
			t.Errorf("expected Amount to stay 50, got %s", tx.Amount)
		}
	})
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

// TestRepository_create_nilAccountIDs is a regression test: a
// post_pending_transfer/void_pending_transfer is allowed to omit
// DebitAccountID/CreditAccountID (they're inherited from the referenced
// pending transfer), which left them nil all the way to
// beetle.BigIntToUint128 and panicked. create() must handle this without
// panicking.
func TestRepository_create_nilAccountIDs(t *testing.T) {
	ctx := context.Background()
	l := &mockLedger{createTransfersMock: func() ([]beetle.CreateTransferResult, error) {
		return []beetle.CreateTransferResult{{Status: beetle.TransferCreated}}, nil
	}}
	r := NewRepository(l)

	txs := []transfer{
		{
			ID:        big.NewInt(1),
			PendingID: big.NewInt(1),
			Ledger:    1,
			Code:      1,
			Flags:     1 << 2, // post_pending_transfer
		},
	}

	res, err := r.create(ctx, txs)
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if len(res.created) != 1 {
		t.Fatalf("expected 1 created transfer, got %d", len(res.created))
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
