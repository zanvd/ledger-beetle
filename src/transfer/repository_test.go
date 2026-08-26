package transfer

import (
	"context"
	"errors"
	"math/big"
	"testing"

	"github.com/google/go-cmp/cmp"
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

	t.Run("a caller-supplied ID is preserved", func(t *testing.T) {
		tx := transfer{ID: big.NewInt(42), Ledger: 1, Code: 1}
		tx.initDefaults()

		if tx.ID.Cmp(big.NewInt(42)) != 0 {
			t.Errorf("expected ID to stay 42, got %s", tx.ID)
		}
	})

	t.Run("generated IDs are distinct across a batch", func(t *testing.T) {
		seen := make(map[string]struct{}, 100)
		for range 100 {
			tx := transfer{Ledger: 1, Code: 1}
			tx.initDefaults()
			if _, dup := seen[tx.ID.String()]; dup {
				t.Fatalf("generated a duplicate ID %s", tx.ID)
			}
			seen[tx.ID.String()] = struct{}{}
		}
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
		mockFn            func([]beetle.Transfer) ([]beetle.CreateTransferResult, error)
		expectedTxCount   int
		expectedResErrKey string
		expectErr         bool
	}{
		{
			name: "transfers are created",
			mockFn: func(_ []beetle.Transfer) ([]beetle.CreateTransferResult, error) {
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
			mockFn: func(_ []beetle.Transfer) ([]beetle.CreateTransferResult, error) {
				return nil, ledgerErr
			},
			expectedTxCount: 0,
			expectErr:       true,
		},
		{
			name: "a result error is handled",
			mockFn: func(_ []beetle.Transfer) ([]beetle.CreateTransferResult, error) {
				return []beetle.CreateTransferResult{
					{
						Status: beetle.TransferCreated,
					},
					{
						Status: beetle.TransferExistsWithDifferentAmount,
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
	l := &mockLedger{createTransfersMock: func(_ []beetle.Transfer) ([]beetle.CreateTransferResult, error) {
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

// batchTransfers builds n transfers, with the Linked flag set on every index
// listed in linkedAt so a test can lay out chains across batch boundaries.
func batchTransfers(n int, linkedAt ...int) []transfer {
	linkedFlag := beetle.TransferFlags{Linked: true}.ToUint16()

	ts := make([]transfer, n)
	for i := range ts {
		ts[i] = transfer{
			ID:              big.NewInt(int64(i + 1)),
			DebitAccountID:  big.NewInt(10),
			CreditAccountID: big.NewInt(20),
			Amount:          big.NewInt(1),
			Ledger:          1,
			Code:            1,
		}
	}
	for _, i := range linkedAt {
		ts[i].Flags |= linkedFlag
	}
	return ts
}

func linkedRange(start, end int) []int {
	linked := make([]int, 0, end-start-1)
	for i := start; i < end-1; i++ {
		linked = append(linked, i)
	}
	return linked
}

func assertFailures(t *testing.T, failed []repoCreateFailure, firstIndex, count int, key string) {
	t.Helper()

	if len(failed) != count {
		t.Fatalf("expected %d failures, got %d", count, len(failed))
	}
	for i, f := range failed {
		if f.index != firstIndex+i {
			t.Fatalf("expected failure %d to carry index %d, got %d", i, firstIndex+i, f.index)
		}
		if f.key != key {
			t.Fatalf("expected failure %d to carry key %q, got %q", i, key, f.key)
		}
	}
}

// assertCreateResultInvariants checks the two guarantees the create result
// makes, for any mix of created, existing and failed transfers:
//   - every index of the request lands in exactly one of created or failed,
//     never both and never neither; and
//   - every existing entry points at the created transfer that the request item
//     at its own index asked for.
//
// It relies on transfers carrying distinct IDs (see batchTransfers) to match a
// created transfer back to its request index.
func assertCreateResultInvariants(t *testing.T, transfers []transfer, res repoCreateResult) {
	t.Helper()

	indexOfID := make(map[string]int, len(transfers))
	for i := range transfers {
		indexOfID[transfers[i].ID.String()] = i
	}

	accountedFor := make(map[int]string, len(transfers))
	claim := func(ix int, where string) {
		if prev, ok := accountedFor[ix]; ok {
			t.Errorf("index %d reported both in %s and in %s", ix, prev, where)
			return
		}
		accountedFor[ix] = where
	}

	for i := range res.created {
		ix, ok := indexOfID[res.created[i].ID.String()]
		if !ok {
			t.Errorf("created transfer %d has ID %s, which was never requested", i, res.created[i].ID)
			continue
		}
		claim(ix, "created")
	}
	for i := range res.failed {
		claim(res.failed[i].index, "failed")
	}

	for ix := range transfers {
		if _, ok := accountedFor[ix]; !ok {
			t.Errorf("index %d was reported in neither created nor failed", ix)
		}
	}

	for i := range res.existing {
		e := res.existing[i]
		if e.index < 0 || e.index >= len(transfers) {
			t.Errorf("existing entry %d has out-of-range index %d", i, e.index)
			continue
		}
		if e.createdIndex < 0 || e.createdIndex >= len(res.created) {
			t.Errorf("existing entry %d has createdIndex %d outside created (len %d)", i, e.createdIndex, len(res.created))
			continue
		}
		if got, want := res.created[e.createdIndex].ID, transfers[e.index].ID; got.Cmp(want) != 0 {
			t.Errorf(
				"existing entry %d points at created transfer with ID %s, want the request item's ID %s",
				i, got, want,
			)
		}
	}
}

func TestRepository_create_existing(t *testing.T) {
	ctx := context.Background()

	t.Run("an exact-match exists counts as created, not failed", func(t *testing.T) {
		transfers := batchTransfers(1)
		l := newBatchLedger()
		l.statuses = map[int]beetle.CreateTransferStatus{0: beetle.TransferExists}

		res, err := l.repository().create(ctx, transfers)
		if err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
		if len(res.failed) != 0 {
			t.Fatalf("expected no failures, got %+v", res.failed)
		}
		if len(res.created) != 1 {
			t.Fatalf("expected 1 created transfer, got %d", len(res.created))
		}
		if len(res.existing) != 1 {
			t.Fatalf("expected 1 existing entry, got %d", len(res.existing))
		}
		if res.existing[0].index != 0 || res.existing[0].createdIndex != 0 {
			t.Errorf("expected existing{index:0, createdIndex:0}, got %+v", res.existing[0])
		}
		if res.created[0].Timestamp != 1 {
			t.Errorf("expected the stored transfer's timestamp 1, got %d", res.created[0].Timestamp)
		}
		assertCreateResultInvariants(t, transfers, res)
	})

	t.Run("a conflicting exists is still a failure", func(t *testing.T) {
		conflicts := map[string]beetle.CreateTransferStatus{
			"flags":             beetle.TransferExistsWithDifferentFlags,
			"pending_id":        beetle.TransferExistsWithDifferentPendingID,
			"timeout":           beetle.TransferExistsWithDifferentTimeout,
			"debit_account_id":  beetle.TransferExistsWithDifferentDebitAccountID,
			"credit_account_id": beetle.TransferExistsWithDifferentCreditAccountID,
			"amount":            beetle.TransferExistsWithDifferentAmount,
			"user_data_128":     beetle.TransferExistsWithDifferentUserData128,
			"user_data_64":      beetle.TransferExistsWithDifferentUserData64,
			"user_data_32":      beetle.TransferExistsWithDifferentUserData32,
			"ledger":            beetle.TransferExistsWithDifferentLedger,
			"code":              beetle.TransferExistsWithDifferentCode,
		}
		for name, status := range conflicts {
			t.Run(name, func(t *testing.T) {
				transfers := batchTransfers(1)
				l := newBatchLedger()
				l.statuses = map[int]beetle.CreateTransferStatus{0: status}

				res, err := l.repository().create(ctx, transfers)
				if err != nil {
					t.Fatalf("expected no error, got %v", err)
				}
				if len(res.created) != 0 {
					t.Errorf("expected no created transfers, got %d", len(res.created))
				}
				if len(res.existing) != 0 {
					t.Errorf("expected no existing entries, got %d", len(res.existing))
				}
				assertFailures(t, res.failed, 0, 1, "transfer_exists")
				assertCreateResultInvariants(t, transfers, res)
			})
		}
	})

	t.Run("a mixed batch reports each transfer under its own outcome", func(t *testing.T) {
		transfers := batchTransfers(5)
		l := newBatchLedger()
		l.statuses = map[int]beetle.CreateTransferStatus{
			1: beetle.TransferExists,
			3: beetle.TransferCodeMustNotBeZero,
			4: beetle.TransferExists,
		}

		res, err := l.repository().create(ctx, transfers)
		if err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
		if len(res.created) != 4 {
			t.Fatalf("expected 4 created transfers, got %d", len(res.created))
		}
		assertFailures(t, res.failed, 3, 1, "transfer_code_must_not_be_zero")

		want := []repoCreateExisting{{index: 1, createdIndex: 1}, {index: 4, createdIndex: 3}}
		if diff := cmp.Diff(want, res.existing, cmp.AllowUnexported(repoCreateExisting{})); diff != "" {
			t.Errorf("unexpected existing entries (-want +got):\n%s", diff)
		}
		assertCreateResultInvariants(t, transfers, res)
	})

	t.Run("no existing entries are reported when nothing existed", func(t *testing.T) {
		transfers := batchTransfers(3)
		l := newBatchLedger()

		res, err := l.repository().create(ctx, transfers)
		if err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
		if len(res.existing) != 0 {
			t.Errorf("expected no existing entries, got %+v", res.existing)
		}
		assertCreateResultInvariants(t, transfers, res)
	})
}

func TestRepository_create_batching(t *testing.T) {
	ctx := context.Background()
	ledgerErr := errors.New("ledger error")

	t.Run("a request within the cap goes out as one batch", func(t *testing.T) {
		l := newBatchLedger()

		res, err := l.repository().create(ctx, batchTransfers(MaxDataSize))
		if err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
		if diff := cmp.Diff([]int{MaxDataSize}, l.sizes); diff != "" {
			t.Errorf("unexpected batch sizes (-want +got):\n%s", diff)
		}
		if len(res.created) != MaxDataSize {
			t.Errorf("expected %d created transfers, got %d", MaxDataSize, len(res.created))
		}
	})

	t.Run("an empty request is not sent to the ledger at all", func(t *testing.T) {
		l := newBatchLedger()

		res, err := l.repository().create(ctx, nil)
		if err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
		if len(l.sizes) != 0 {
			t.Errorf("expected no ledger call, got %d", len(l.sizes))
		}
		if len(res.created) != 0 || len(res.failed) != 0 {
			t.Errorf("expected an empty result, got %+v", res)
		}
	})

	t.Run("a request above the cap is split into batches", func(t *testing.T) {
		l := newBatchLedger()
		transfers := batchTransfers(MaxDataSize + 1)

		res, err := l.repository().create(ctx, transfers)
		if err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
		if diff := cmp.Diff([]int{MaxDataSize, 1}, l.sizes); diff != "" {
			t.Errorf("unexpected batch sizes (-want +got):\n%s", diff)
		}
		if len(res.created) != len(transfers) {
			t.Errorf("expected %d created transfers, got %d", len(transfers), len(res.created))
		}
		if len(res.failed) != 0 {
			t.Errorf("expected no failures, got %d", len(res.failed))
		}
	})

	t.Run("a failure in a later batch keeps the caller's index", func(t *testing.T) {
		l := newBatchLedger()
		l.statuses = map[int]beetle.CreateTransferStatus{
			MaxDataSize + 1: beetle.TransferExistsWithDifferentAmount,
		}

		res, err := l.repository().create(ctx, batchTransfers(MaxDataSize+2))
		if err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
		if len(res.created) != MaxDataSize+1 {
			t.Errorf("expected %d created transfers, got %d", MaxDataSize+1, len(res.created))
		}
		assertFailures(t, res.failed, MaxDataSize+1, 1, "transfer_exists")
	})

	t.Run("an existing transfer in a later batch keeps a flat created index", func(t *testing.T) {
		transfers := batchTransfers(MaxDataSize + 2)
		l := newBatchLedger()
		l.statuses = map[int]beetle.CreateTransferStatus{
			1:               beetle.TransferExists,
			MaxDataSize + 1: beetle.TransferExists,
		}

		res, err := l.repository().create(ctx, transfers)
		if err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
		if diff := cmp.Diff([]int{MaxDataSize, 2}, l.sizes); diff != "" {
			t.Errorf("unexpected batch sizes (-want +got):\n%s", diff)
		}
		if len(res.failed) != 0 {
			t.Fatalf("expected no failures, got %+v", res.failed)
		}
		want := []repoCreateExisting{
			{index: 1, createdIndex: 1},
			{index: MaxDataSize + 1, createdIndex: MaxDataSize + 1},
		}
		if diff := cmp.Diff(want, res.existing, cmp.AllowUnexported(repoCreateExisting{})); diff != "" {
			t.Errorf("unexpected existing entries (-want +got):\n%s", diff)
		}
		assertCreateResultInvariants(t, transfers, res)
	})

	t.Run("a failure before an existing transfer shifts its created index", func(t *testing.T) {
		transfers := batchTransfers(MaxDataSize + 3)
		l := newBatchLedger()
		l.statuses = map[int]beetle.CreateTransferStatus{
			0:               beetle.TransferCodeMustNotBeZero,
			MaxDataSize + 2: beetle.TransferExists,
		}

		res, err := l.repository().create(ctx, transfers)
		if err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
		assertFailures(t, res.failed, 0, 1, "transfer_code_must_not_be_zero")
		want := []repoCreateExisting{{index: MaxDataSize + 2, createdIndex: MaxDataSize + 1}}
		if diff := cmp.Diff(want, res.existing, cmp.AllowUnexported(repoCreateExisting{})); diff != "" {
			t.Errorf("unexpected existing entries (-want +got):\n%s", diff)
		}
		assertCreateResultInvariants(t, transfers, res)
	})

	t.Run("a failed batch does not discard the batches before it", func(t *testing.T) {
		l := newBatchLedger()
		l.failAt, l.err = 1, ledgerErr

		res, err := l.repository().create(ctx, batchTransfers(3*MaxDataSize))
		if err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
		if diff := cmp.Diff([]int{MaxDataSize, MaxDataSize}, l.sizes); diff != "" {
			t.Errorf("unexpected batch sizes (-want +got):\n%s", diff)
		}
		if len(res.created) != MaxDataSize {
			t.Errorf("expected %d created transfers, got %d", MaxDataSize, len(res.created))
		}
		assertFailures(t, res.failed, MaxDataSize, 2*MaxDataSize, "transfer_batch_unconfirmed")
	})

	t.Run("a chain longer than the cap fails as a whole", func(t *testing.T) {
		l := newBatchLedger()
		n := MaxDataSize + 1

		res, err := l.repository().create(ctx, batchTransfers(n, linkedRange(0, n)...))
		if err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
		if len(l.sizes) != 0 {
			t.Errorf("expected no ledger call, got %d", len(l.sizes))
		}
		if len(res.created) != 0 {
			t.Errorf("expected no created transfers, got %d", len(res.created))
		}
		assertFailures(t, res.failed, 0, n, "transfer_chain_too_long")
	})

	t.Run("a chain longer than the cap leaves its neighbors alone", func(t *testing.T) {
		l := newBatchLedger()
		chainEnd := MaxDataSize + 2
		transfers := batchTransfers(chainEnd+1, linkedRange(1, chainEnd)...)

		res, err := l.repository().create(ctx, transfers)
		if err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
		if diff := cmp.Diff([]int{1, 1}, l.sizes); diff != "" {
			t.Errorf("unexpected batch sizes (-want +got):\n%s", diff)
		}
		if len(res.created) != 2 {
			t.Errorf("expected 2 created transfers, got %d", len(res.created))
		}
		assertFailures(t, res.failed, 1, chainEnd-1, "transfer_chain_too_long")
	})
}

// importedTransfers builds n imported transfers carrying ascending historical
// timestamps, with the Linked flag set on every index listed in linkedAt so a
// test can lay out an imported chain across batch boundaries.
func importedTransfers(n int, linkedAt ...int) []transfer {
	const firstTimestamp = 1700000000000000000

	importedFlag := beetle.TransferFlags{Imported: true}.ToUint16()
	linkedFlag := beetle.TransferFlags{Linked: true}.ToUint16()

	ts := make([]transfer, n)
	for i := range ts {
		ts[i] = transfer{
			ID:              big.NewInt(int64(i + 1)),
			DebitAccountID:  big.NewInt(10),
			CreditAccountID: big.NewInt(20),
			Amount:          big.NewInt(1),
			Ledger:          1,
			Code:            1,
			Flags:           importedFlag,
			Timestamp:       firstTimestamp + uint64(i),
		}
	}
	for _, i := range linkedAt {
		ts[i].Flags |= linkedFlag
	}
	return ts
}

func TestRepository_create_imported(t *testing.T) {
	ctx := context.Background()

	t.Run("a supplied timestamp reaches the ledger untouched", func(t *testing.T) {
		transfers := importedTransfers(2)
		l := newBatchLedger()

		if _, err := l.repository().create(ctx, transfers); err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
		if len(l.submitted) != 2 {
			t.Fatalf("expected 2 submitted transfers, got %d", len(l.submitted))
		}
		for i, want := range []uint64{1700000000000000000, 1700000000000000001} {
			if l.submitted[i].Timestamp != want {
				t.Errorf("transfer %d: got timestamp %d, want %d", i, l.submitted[i].Timestamp, want)
			}
			if !l.submitted[i].TransferFlags().Imported {
				t.Errorf("transfer %d: expected the imported flag to survive toLedger", i)
			}
		}
	})

	t.Run("initDefaults leaves a supplied timestamp and id alone", func(t *testing.T) {
		tx := transfer{ID: big.NewInt(7), Timestamp: 1700000000000000000}
		tx.initDefaults()

		if tx.Timestamp != 1700000000000000000 {
			t.Errorf("got timestamp %d, want 1700000000000000000", tx.Timestamp)
		}
		if tx.ID.Cmp(big.NewInt(7)) != 0 {
			t.Errorf("got id %v, want 7", tx.ID)
		}
	})

	t.Run("a non-imported transfer is submitted with a zero timestamp", func(t *testing.T) {
		l := newBatchLedger()

		if _, err := l.repository().create(ctx, batchTransfers(1)); err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
		if len(l.submitted) != 1 {
			t.Fatalf("expected 1 submitted transfer, got %d", len(l.submitted))
		}
		if l.submitted[0].Timestamp != 0 {
			t.Errorf("got timestamp %d, want 0", l.submitted[0].Timestamp)
		}
	})

	t.Run("an oversized imported linked chain fails as a whole", func(t *testing.T) {
		l := newBatchLedger()
		n := MaxDataSize + 1

		res, err := l.repository().create(ctx, importedTransfers(n, linkedRange(0, n)...))
		if err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
		if len(l.sizes) != 0 {
			t.Errorf("expected no ledger call, got %d", len(l.sizes))
		}
		if len(res.created) != 0 {
			t.Errorf("expected no created transfers, got %d", len(res.created))
		}
		assertFailures(t, res.failed, 0, n, "transfer_chain_too_long")
	})

	t.Run("an oversized imported linked chain leaves its neighbors alone", func(t *testing.T) {
		l := newBatchLedger()
		chainEnd := MaxDataSize + 2

		res, err := l.repository().create(ctx, importedTransfers(chainEnd+1, linkedRange(1, chainEnd)...))
		if err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
		if diff := cmp.Diff([]int{1, 1}, l.sizes); diff != "" {
			t.Errorf("unexpected batch sizes (-want +got):\n%s", diff)
		}
		if len(res.created) != 2 {
			t.Errorf("expected 2 created transfers, got %d", len(res.created))
		}
		assertFailures(t, res.failed, 1, chainEnd-1, "transfer_chain_too_long")
	})

	t.Run("the imported statuses map to their own keys", func(t *testing.T) {
		statuses := map[beetle.CreateTransferStatus]string{
			beetle.TransferImportedEventExpected:                           "transfer_imported_event_expected",
			beetle.TransferImportedEventNotExpected:                        "transfer_imported_event_not_expected",
			beetle.TransferImportedEventTimestampOutOfRange:                "transfer_imported_event_timestamp_out_of_range",
			beetle.TransferImportedEventTimestampMustNotAdvance:            "transfer_imported_event_timestamp_must_not_advance",
			beetle.TransferImportedEventTimestampMustNotRegress:            "transfer_imported_event_timestamp_must_not_regress",
			beetle.TransferImportedEventTimestampMustPostdateDebitAccount:  "transfer_imported_event_timestamp_must_postdate_debit_account",
			beetle.TransferImportedEventTimestampMustPostdateCreditAccount: "transfer_imported_event_timestamp_must_postdate_credit_account",
			beetle.TransferImportedEventTimeoutMustBeZero:                  "transfer_imported_event_timeout_must_be_zero",
			beetle.TransferTimestampMustBeZero:                             "transfer_timestamp_must_be_zero",
		}
		for status, wantKey := range statuses {
			t.Run(wantKey, func(t *testing.T) {
				transfers := importedTransfers(1)
				l := newBatchLedger()
				l.statuses = map[int]beetle.CreateTransferStatus{0: status}

				res, err := l.repository().create(ctx, transfers)
				if err != nil {
					t.Fatalf("expected no error, got %v", err)
				}
				if len(res.created) != 0 {
					t.Errorf("expected no created transfers, got %d", len(res.created))
				}
				assertFailures(t, res.failed, 0, 1, wantKey)
				assertCreateResultInvariants(t, transfers, res)
			})
		}
	})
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
		got := accountFilter{AccountID: big.NewInt(1), Limit: MaxDataSize + 1}.toLedger()
		if got.Limit != MaxDataSize {
			t.Errorf("expected limit clamped to %d, got %d", MaxDataSize, got.Limit)
		}
	})

	t.Run("a limit at the batch cap is left alone", func(t *testing.T) {
		got := accountFilter{AccountID: big.NewInt(1), Limit: MaxDataSize}.toLedger()
		if got.Limit != MaxDataSize {
			t.Errorf("expected limit %d, got %d", MaxDataSize, got.Limit)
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
		got := queryFilter{Limit: MaxDataSize + 1}.toLedger()
		if got.Limit != MaxDataSize {
			t.Errorf("expected limit clamped to %d, got %d", MaxDataSize, got.Limit)
		}
	})

	t.Run("a limit at the batch cap is left alone", func(t *testing.T) {
		got := queryFilter{Limit: MaxDataSize}.toLedger()
		if got.Limit != MaxDataSize {
			t.Errorf("expected limit %d, got %d", MaxDataSize, got.Limit)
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
	createTransfersMock     func([]beetle.Transfer) ([]beetle.CreateTransferResult, error)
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

func (l mockLedger) CreateTransfers(ts []beetle.Transfer) ([]beetle.CreateTransferResult, error) {
	return l.createTransfersMock(ts)
}

// batchLedger creates every transfer handed to it, one CreateTransfers call at
// a time, so a test can drive a request split across several batches. It
// records the size of each batch it is given, reports the statuses listed for
// individual indices in the whole request rather than in the batch, and fails
// the call at index failAt (-1 to never fail).
type batchLedger struct {
	sizes []int
	// submitted accumulates every transfer handed to the ledger, in order, so
	// a test can assert on what actually crossed toLedger rather than only on
	// what came back.
	submitted []beetle.Transfer
	statuses  map[int]beetle.CreateTransferStatus
	err       error
	failAt    int
}

func newBatchLedger() *batchLedger {
	return &batchLedger{failAt: -1}
}

func (l *batchLedger) create(ts []beetle.Transfer) ([]beetle.CreateTransferResult, error) {
	start := 0
	for _, s := range l.sizes {
		start += s
	}
	l.sizes = append(l.sizes, len(ts))
	l.submitted = append(l.submitted, ts...)

	if len(l.sizes)-1 == l.failAt {
		return nil, l.err
	}

	res := make([]beetle.CreateTransferResult, len(ts))
	for i := range ts {
		status := beetle.TransferCreated
		if s, ok := l.statuses[start+i]; ok {
			status = s
		}
		res[i] = beetle.CreateTransferResult{Status: status, Timestamp: uint64(start + i + 1)}
	}
	return res, nil
}

func (l *batchLedger) repository() *Repository {
	return NewRepository(&mockLedger{createTransfersMock: l.create})
}

func (l mockLedger) LookupTransfers(_ []beetle.Uint128) ([]beetle.Transfer, error) {
	return l.listTransfersMock()
}
