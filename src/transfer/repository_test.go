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

func TestAccountFilter_toLedger(t *testing.T) {
	t.Run("every field is carried over", func(t *testing.T) {
		got := accountFilter{
			AccountID:    big.NewInt(7),
			UserData128:  big.NewInt(8),
			UserData64:   9,
			UserData32:   10,
			Code:         11,
			TimestampMin: 12,
			TimestampMax: 13,
			Limit:        14,
			Debits:       true,
			Credits:      true,
			Reversed:     true,
		}.toLedger()

		if got.AccountID != beetle.ToUint128(7) {
			t.Errorf("expected AccountID 7, got %v", got.AccountID.BigInt())
		}
		if got.UserData128 != beetle.ToUint128(8) {
			t.Errorf("expected UserData128 8, got %v", got.UserData128.BigInt())
		}
		if got.UserData64 != 9 {
			t.Errorf("expected UserData64 9, got %d", got.UserData64)
		}
		if got.UserData32 != 10 {
			t.Errorf("expected UserData32 10, got %d", got.UserData32)
		}
		if got.Code != 11 {
			t.Errorf("expected Code 11, got %d", got.Code)
		}
		if got.TimestampMin != 12 {
			t.Errorf("expected TimestampMin 12, got %d", got.TimestampMin)
		}
		if got.TimestampMax != 13 {
			t.Errorf("expected TimestampMax 13, got %d", got.TimestampMax)
		}
		if got.Limit != 14 {
			t.Errorf("expected Limit 14, got %d", got.Limit)
		}
		if got.Flags != 0b111 {
			t.Errorf("expected all three flag bits set, got %03b", got.Flags)
		}
	})

	t.Run("flags map to their TigerBeetle bit positions", func(t *testing.T) {
		tests := []struct {
			name     string
			filter   accountFilter
			expected uint32
		}{
			{"none", accountFilter{}, 0},
			{"debits", accountFilter{Debits: true}, 1 << 0},
			{"credits", accountFilter{Credits: true}, 1 << 1},
			{"reversed", accountFilter{Reversed: true}, 1 << 2},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				if got := tt.filter.toLedger().Flags; got != tt.expected {
					t.Errorf("expected flags %03b, got %03b", tt.expected, got)
				}
			})
		}
	})

	t.Run("a limit above TigerBeetle's batch cap is clamped", func(t *testing.T) {
		got := accountFilter{AccountID: big.NewInt(1), Limit: MaxFilterLimit + 1}.toLedger()
		if got.Limit != MaxFilterLimit {
			t.Errorf("expected limit clamped to %d, got %d", MaxFilterLimit, got.Limit)
		}
	})

	t.Run("a limit at the batch cap is left alone", func(t *testing.T) {
		got := accountFilter{AccountID: big.NewInt(1), Limit: MaxFilterLimit}.toLedger()
		if got.Limit != MaxFilterLimit {
			t.Errorf("expected limit %d, got %d", MaxFilterLimit, got.Limit)
		}
	})

	t.Run("nil big.Ints become zero instead of panicking", func(t *testing.T) {
		got := accountFilter{}.toLedger()
		if got.AccountID != (beetle.Uint128{}) {
			t.Errorf("expected a zero AccountID, got %v", got.AccountID.BigInt())
		}
		if got.UserData128 != (beetle.Uint128{}) {
			t.Errorf("expected a zero UserData128, got %v", got.UserData128.BigInt())
		}
	})

	t.Run("reserved bytes are left zero", func(t *testing.T) {
		got := accountFilter{AccountID: big.NewInt(1), Limit: 10}.toLedger()
		if got.Reserved != ([58]uint8{}) {
			t.Errorf("expected zeroed reserved bytes, got %v", got.Reserved)
		}
	})
}

func TestRepository_listByAccount(t *testing.T) {
	ctx := context.Background()
	transfers := sampleTransfers()

	tests := []struct {
		name        string
		mockFn      func(beetle.AccountFilter) ([]beetle.Transfer, error)
		expectedLen int
		expectedErr error
	}{
		{
			name: "transfers are returned",
			mockFn: func(_ beetle.AccountFilter) ([]beetle.Transfer, error) {
				ledgerTransfers := make([]beetle.Transfer, 0, len(transfers))
				for _, tx := range transfers {
					tx.initDefaults()
					ledgerTransfers = append(ledgerTransfers, tx.toLedger())
				}
				return ledgerTransfers, nil
			},
			expectedLen: len(transfers),
		},
		{
			name: "no match is an empty result, not an error",
			mockFn: func(_ beetle.AccountFilter) ([]beetle.Transfer, error) {
				return []beetle.Transfer{}, nil
			},
			expectedLen: 0,
		},
		{
			name: "an error is handled",
			mockFn: func(_ beetle.AccountFilter) ([]beetle.Transfer, error) {
				return nil, errors.New("ledger error")
			},
			expectedLen: 0,
			expectedErr: ledgerError,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l := &mockLedger{getAccountTransfersMock: tt.mockFn}
			r := NewRepository(l)

			got, gotErr := r.listByAccount(ctx, accountFilter{AccountID: big.NewInt(1), Limit: 10, Debits: true})
			if !errors.Is(gotErr, tt.expectedErr) {
				t.Errorf("expected error %v, got %v", tt.expectedErr, gotErr)
			}
			if len(got) != tt.expectedLen {
				t.Errorf("number of transfers doesn't match, got %d, want %d", len(got), tt.expectedLen)
			}
		})
	}

	t.Run("the filter reaches the ledger", func(t *testing.T) {
		var got beetle.AccountFilter
		l := &mockLedger{getAccountTransfersMock: func(f beetle.AccountFilter) ([]beetle.Transfer, error) {
			got = f
			return nil, nil
		}}

		_, err := NewRepository(l).listByAccount(ctx, accountFilter{
			AccountID: big.NewInt(42),
			Code:      7,
			Limit:     5,
			Credits:   true,
		})
		if err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
		if got.AccountID != beetle.ToUint128(42) {
			t.Errorf("expected AccountID 42, got %v", got.AccountID.BigInt())
		}
		if got.Code != 7 {
			t.Errorf("expected Code 7, got %d", got.Code)
		}
		if got.Limit != 5 {
			t.Errorf("expected Limit 5, got %d", got.Limit)
		}
		if got.Flags != 1<<1 {
			t.Errorf("expected only the credits bit set, got %03b", got.Flags)
		}
	})
}

func TestQueryFilter_toLedger(t *testing.T) {
	t.Run("every field is carried over", func(t *testing.T) {
		got := queryFilter{
			UserData128:  big.NewInt(8),
			UserData64:   9,
			UserData32:   10,
			Ledger:       11,
			Code:         12,
			TimestampMin: 13,
			TimestampMax: 14,
			Limit:        15,
			Reversed:     true,
		}.toLedger()

		if got.UserData128 != beetle.ToUint128(8) {
			t.Errorf("expected UserData128 8, got %v", got.UserData128.BigInt())
		}
		if got.UserData64 != 9 {
			t.Errorf("expected UserData64 9, got %d", got.UserData64)
		}
		if got.UserData32 != 10 {
			t.Errorf("expected UserData32 10, got %d", got.UserData32)
		}
		if got.Ledger != 11 {
			t.Errorf("expected Ledger 11, got %d", got.Ledger)
		}
		if got.Code != 12 {
			t.Errorf("expected Code 12, got %d", got.Code)
		}
		if got.TimestampMin != 13 {
			t.Errorf("expected TimestampMin 13, got %d", got.TimestampMin)
		}
		if got.TimestampMax != 14 {
			t.Errorf("expected TimestampMax 14, got %d", got.TimestampMax)
		}
		if got.Limit != 15 {
			t.Errorf("expected Limit 15, got %d", got.Limit)
		}
		if got.Flags != 1 {
			t.Errorf("expected the reversed bit set, got %b", got.Flags)
		}
	})

	t.Run("reversed is the only flag bit", func(t *testing.T) {
		if got := (queryFilter{}).toLedger().Flags; got != 0 {
			t.Errorf("expected no flags, got %b", got)
		}
		if got := (queryFilter{Reversed: true}).toLedger().Flags; got != 1<<0 {
			t.Errorf("expected flags %b, got %b", 1<<0, got)
		}
	})

	t.Run("a limit above TigerBeetle's batch cap is clamped", func(t *testing.T) {
		got := queryFilter{Limit: MaxFilterLimit + 1}.toLedger()
		if got.Limit != MaxFilterLimit {
			t.Errorf("expected limit clamped to %d, got %d", MaxFilterLimit, got.Limit)
		}
	})

	t.Run("a limit at the batch cap is left alone", func(t *testing.T) {
		got := queryFilter{Limit: MaxFilterLimit}.toLedger()
		if got.Limit != MaxFilterLimit {
			t.Errorf("expected limit %d, got %d", MaxFilterLimit, got.Limit)
		}
	})

	t.Run("a nil UserData128 becomes zero instead of panicking", func(t *testing.T) {
		got := queryFilter{}.toLedger()
		if got.UserData128 != (beetle.Uint128{}) {
			t.Errorf("expected a zero UserData128, got %v", got.UserData128.BigInt())
		}
	})

	t.Run("reserved bytes are left zero", func(t *testing.T) {
		got := queryFilter{Limit: 10}.toLedger()
		if got.Reserved != ([6]uint8{}) {
			t.Errorf("expected zeroed reserved bytes, got %v", got.Reserved)
		}
	})
}

func TestRepository_query(t *testing.T) {
	ctx := context.Background()
	transfers := sampleTransfers()

	tests := []struct {
		name        string
		mockFn      func(beetle.QueryFilter) ([]beetle.Transfer, error)
		expectedLen int
		expectedErr error
	}{
		{
			name: "transfers are returned",
			mockFn: func(_ beetle.QueryFilter) ([]beetle.Transfer, error) {
				ledgerTransfers := make([]beetle.Transfer, 0, len(transfers))
				for _, tx := range transfers {
					tx.initDefaults()
					ledgerTransfers = append(ledgerTransfers, tx.toLedger())
				}
				return ledgerTransfers, nil
			},
			expectedLen: len(transfers),
		},
		{
			name: "no match is an empty result, not an error",
			mockFn: func(_ beetle.QueryFilter) ([]beetle.Transfer, error) {
				return []beetle.Transfer{}, nil
			},
			expectedLen: 0,
		},
		{
			name: "an error is handled",
			mockFn: func(_ beetle.QueryFilter) ([]beetle.Transfer, error) {
				return nil, errors.New("ledger error")
			},
			expectedLen: 0,
			expectedErr: ledgerError,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l := &mockLedger{queryTransfersMock: tt.mockFn}
			r := NewRepository(l)

			got, gotErr := r.query(ctx, queryFilter{Limit: 10, Code: 1})
			if !errors.Is(gotErr, tt.expectedErr) {
				t.Errorf("expected error %v, got %v", tt.expectedErr, gotErr)
			}
			if len(got) != tt.expectedLen {
				t.Errorf("number of transfers doesn't match, got %d, want %d", len(got), tt.expectedLen)
			}
		})
	}

	t.Run("the filter reaches the ledger", func(t *testing.T) {
		var got beetle.QueryFilter
		l := &mockLedger{queryTransfersMock: func(f beetle.QueryFilter) ([]beetle.Transfer, error) {
			got = f
			return nil, nil
		}}

		_, err := NewRepository(l).query(ctx, queryFilter{
			Ledger:   3,
			Code:     7,
			Limit:    5,
			Reversed: true,
		})
		if err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
		if got.Ledger != 3 {
			t.Errorf("expected Ledger 3, got %d", got.Ledger)
		}
		if got.Code != 7 {
			t.Errorf("expected Code 7, got %d", got.Code)
		}
		if got.Limit != 5 {
			t.Errorf("expected Limit 5, got %d", got.Limit)
		}
		if got.Flags != 1 {
			t.Errorf("expected the reversed bit set, got %b", got.Flags)
		}
	})

	t.Run("an unfiltered query is passed through as an all-zero filter", func(t *testing.T) {
		var got beetle.QueryFilter
		l := &mockLedger{queryTransfersMock: func(f beetle.QueryFilter) ([]beetle.Transfer, error) {
			got = f
			return nil, nil
		}}

		if _, err := NewRepository(l).query(ctx, queryFilter{Limit: 10}); err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
		if got.UserData64 != 0 || got.UserData32 != 0 || got.Ledger != 0 || got.Code != 0 {
			t.Errorf("expected every filter field zeroed, got %+v", got)
		}
		if got.Limit != 10 {
			t.Errorf("expected Limit 10, got %d", got.Limit)
		}
	})
}

type mockLedger struct {
	createTransfersMock     func() ([]beetle.CreateTransferResult, error)
	listTransfersMock       func() ([]beetle.Transfer, error)
	getAccountTransfersMock func(beetle.AccountFilter) ([]beetle.Transfer, error)
	queryTransfersMock      func(beetle.QueryFilter) ([]beetle.Transfer, error)
}

func (l mockLedger) GetAccountTransfers(f beetle.AccountFilter) ([]beetle.Transfer, error) {
	return l.getAccountTransfersMock(f)
}

func (l mockLedger) QueryTransfers(f beetle.QueryFilter) ([]beetle.Transfer, error) {
	return l.queryTransfersMock(f)
}

func (l mockLedger) CreateTransfers(_ []beetle.Transfer) ([]beetle.CreateTransferResult, error) {
	return l.createTransfersMock()
}

func (l mockLedger) LookupTransfers(_ []beetle.Uint128) ([]beetle.Transfer, error) {
	return l.listTransfersMock()
}
