package grpcsrv

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"math/big"
	"testing"

	"github.com/google/go-cmp/cmp"
	"google.golang.org/grpc/codes"
	"google.golang.org/protobuf/testing/protocmp"

	ledgerv1 "ledger-beetle/grpcsrv/gen/ledger/v1"
	"ledger-beetle/logging"
	"ledger-beetle/transfer"
	"ledger-beetle/validation"
)

// testCtx carries a discarding logger, so the warn lines the handlers emit on a
// refused request do not end up in the test output.
func testCtx() context.Context {
	return logging.CtxWithLogger(context.Background(), slog.New(slog.DiscardHandler))
}

func baseTransfer(id int64) transfer.Transfer {
	return transfer.Transfer{
		ID:              big.NewInt(id),
		DebitAccountID:  big.NewInt(2),
		CreditAccountID: big.NewInt(3),
		Amount:          big.NewInt(123),
		PendingID:       big.NewInt(4),
		UserData128:     big.NewInt(0),
		UserData64:      42,
		UserData32:      10,
		Timeout:         1000,
		Ledger:          5,
		Code:            1,
		Flags:           2,
		Timestamp:       1700000000000000000,
	}
}

func TestTransferServer_CreateTransfers(t *testing.T) {
	created := []transfer.Transfer{baseTransfer(1), baseTransfer(2)}

	validItem := func() *ledgerv1.CreateTransfer {
		return &ledgerv1.CreateTransfer{
			DebitAccountId:  ptrTo("2"),
			CreditAccountId: ptrTo("3"),
			Amount:          ptrTo("123"),
			Ledger:          5,
			Code:            1,
		}
	}

	tests := []struct {
		name           string
		req            *ledgerv1.CreateTransfersRequest
		mockFn         func() (transfer.CreateResult, error)
		wantRes        *ledgerv1.CreateTransfersResponse
		wantCode       codes.Code
		wantMsg        string
		wantViolations []wantViolation
	}{
		{
			name: "creates transfers, reporting a per-item rejection in the response",
			req: &ledgerv1.CreateTransfersRequest{
				Transfers: []*ledgerv1.CreateTransfer{validItem(), validItem()},
			},
			mockFn: func() (transfer.CreateResult, error) {
				return transfer.CreateResult{
					Created: created[:1],
					Failed: []transfer.CreateFailure{
						{Index: 1, Key: "transfer_exists", Msg: "a transfer already exists with the same id but a different amount"},
					},
				}, nil
			},
			wantRes: &ledgerv1.CreateTransfersResponse{
				Created:  []*ledgerv1.Transfer{newProtoTransfer(created[0])},
				Existing: []*ledgerv1.CreateExisting{},
				Failed: []*ledgerv1.CreateFailure{
					{
						Index:   1,
						Key:     "transfer_exists",
						Message: "a transfer already exists with the same id but a different amount",
					},
				},
			},
		},
		{
			name: "names a recognised retry as existing",
			req: &ledgerv1.CreateTransfersRequest{
				Transfers: []*ledgerv1.CreateTransfer{validItem(), validItem()},
			},
			mockFn: func() (transfer.CreateResult, error) {
				return transfer.CreateResult{
					Created:  created,
					Existing: []transfer.CreateExisting{{Index: 1, CreatedIndex: 1}},
				}, nil
			},
			wantRes: &ledgerv1.CreateTransfersResponse{
				Created:  []*ledgerv1.Transfer{newProtoTransfer(created[0]), newProtoTransfer(created[1])},
				Existing: []*ledgerv1.CreateExisting{{Index: 1, CreatedIndex: 1}},
				Failed:   []*ledgerv1.CreateFailure{},
			},
		},
		{
			name: "an empty batch reaches the service",
			req:  &ledgerv1.CreateTransfersRequest{},
			mockFn: func() (transfer.CreateResult, error) {
				return transfer.CreateResult{}, nil
			},
			wantRes: &ledgerv1.CreateTransfersResponse{
				Created:  []*ledgerv1.Transfer{},
				Existing: []*ledgerv1.CreateExisting{},
				Failed:   []*ledgerv1.CreateFailure{},
			},
		},
		{
			name: "reports every malformed field of an item at once",
			req: &ledgerv1.CreateTransfersRequest{
				Transfers: []*ledgerv1.CreateTransfer{
					{
						Id:              ptrTo("abc"),
						DebitAccountId:  ptrTo("def"),
						CreditAccountId: ptrTo("3"),
						Amount:          ptrTo("ghi"),
						PendingId:       ptrTo("jkl"),
						UserData_128:    ptrTo("mno"),
						Code:            math.MaxUint16 + 1,
					},
				},
			},
			wantCode: codes.InvalidArgument,
			wantMsg:  validationMsg,
			wantViolations: []wantViolation{
				{index: 0, field: "id", key: "invalid_id"},
				{index: 0, field: "debit_account_id", key: "invalid_debit_account_id"},
				{index: 0, field: "amount", key: "invalid_amount"},
				{index: 0, field: "pending_id", key: "invalid_pending_id"},
				{index: 0, field: "user_data_128", key: "invalid_user_data_128"},
				{index: 0, field: "code", key: "out_of_bounds_code"},
			},
		},
		{
			name: "a violation in a later batch item reports its own index",
			req: &ledgerv1.CreateTransfersRequest{
				Transfers: []*ledgerv1.CreateTransfer{
					validItem(),
					validItem(),
					{Amount: ptrTo("not-a-number"), Ledger: 5, Code: 1},
				},
			},
			wantCode:       codes.InvalidArgument,
			wantMsg:        validationMsg,
			wantViolations: []wantViolation{{index: 2, field: "amount", key: "invalid_amount"}},
		},
		{
			name: "a nil item is read as an empty one",
			req: &ledgerv1.CreateTransfersRequest{
				Transfers: []*ledgerv1.CreateTransfer{nil},
			},
			mockFn: func() (transfer.CreateResult, error) {
				return transfer.CreateResult{}, nil
			},
			wantRes: &ledgerv1.CreateTransfersResponse{
				Created:  []*ledgerv1.Transfer{},
				Existing: []*ledgerv1.CreateExisting{},
				Failed:   []*ledgerv1.CreateFailure{},
			},
		},
		{
			name: "a batch the service refuses is reported field by field",
			req: &ledgerv1.CreateTransfersRequest{
				Transfers: []*ledgerv1.CreateTransfer{validItem(), validItem()},
			},
			mockFn: func() (transfer.CreateResult, error) {
				return transfer.CreateResult{}, validation.NewError([]validation.FieldError{
					validation.MissingTimestamp(),
					validation.MixedImportedBatch().AtIndex(1),
				})
			},
			wantCode: codes.InvalidArgument,
			wantMsg:  validationMsg,
			wantViolations: []wantViolation{
				{index: 0, field: "timestamp", key: "missing_timestamp"},
				{index: 1, field: "flags.imported", key: "mixed_imported_batch"},
			},
		},
		{
			name: "returns an internal error on a service error",
			req: &ledgerv1.CreateTransfersRequest{
				Transfers: []*ledgerv1.CreateTransfer{validItem()},
			},
			mockFn: func() (transfer.CreateResult, error) {
				return transfer.CreateResult{}, errors.New("service error")
			},
			wantCode: codes.Internal,
			wantMsg:  "error creating transfers",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := &transferServer{transferService: mockTransferService{createMock: tt.mockFn}}

			res, err := s.CreateTransfers(testCtx(), tt.req)

			if tt.wantRes != nil {
				if err != nil {
					t.Fatalf("expected no error, got %v", err)
				}
				if diff := cmp.Diff(tt.wantRes, res, protocmp.Transform()); diff != "" {
					t.Errorf("response mismatch (-want +got):\n%s", diff)
				}
				return
			}

			if res != nil {
				t.Errorf("expected no response alongside an error, got %+v", res)
			}
			assertStatus(t, err, tt.wantCode, tt.wantMsg)
			if tt.wantViolations != nil {
				assertViolations(t, err, tt.wantViolations)
			}
		})
	}
}

func TestTransferServer_CreateTransfers_PassesTransfersToService(t *testing.T) {
	var got []transfer.Transfer
	s := &transferServer{transferService: mockTransferService{
		createMock:    func() (transfer.CreateResult, error) { return transfer.CreateResult{}, nil },
		createCapture: func(ts []transfer.Transfer) { got = ts },
	}}

	req := &ledgerv1.CreateTransfersRequest{
		Transfers: []*ledgerv1.CreateTransfer{
			{
				DebitAccountId:  ptrTo("2"),
				CreditAccountId: ptrTo("3"),
				Amount:          ptrTo("123"),
				Ledger:          5,
				Code:            1,
			},
			{
				Id:           ptrTo(maxUint128),
				Amount:       ptrTo("0"),
				PendingId:    ptrTo("4"),
				UserData_128: ptrTo("7"),
				UserData_64:  42,
				UserData_32:  10,
				Timeout:      1000,
				Ledger:       5,
				Code:         1,
				Flags:        &ledgerv1.TransferFlags{Imported: true},
				Timestamp:    ptrTo(uint64(1700000000000000000)),
			},
		},
	}

	if _, err := s.CreateTransfers(testCtx(), req); err != nil {
		t.Fatalf("expected no error, got %v", err)
	}

	want := []transfer.Transfer{
		{
			DebitAccountID:  big.NewInt(2),
			CreditAccountID: big.NewInt(3),
			Amount:          big.NewInt(123),
			Ledger:          5,
			Code:            1,
		},
		{
			ID:          mustBigInt(t, maxUint128),
			Amount:      big.NewInt(0),
			PendingID:   big.NewInt(4),
			UserData128: big.NewInt(7),
			UserData64:  42,
			UserData32:  10,
			Timeout:     1000,
			Ledger:      5,
			Code:        1,
			Flags:       transferFlagsFromProto(&ledgerv1.TransferFlags{Imported: true}),
			Timestamp:   1700000000000000000,
		},
	}
	if diff := cmp.Diff(want, got, cmpBigInt); diff != "" {
		t.Errorf("transfers reaching the service mismatch (-want +got):\n%s", diff)
	}
}

func TestTransferServer_ListTransfers(t *testing.T) {
	refuse := func(fErr validation.FieldError) func([]*big.Int) ([]transfer.Transfer, error) {
		return func([]*big.Int) ([]transfer.Transfer, error) {
			return nil, validation.NewError([]validation.FieldError{fErr})
		}
	}

	tooManyIDs := make([]string, transfer.MaxDataSize+1)
	for i := range tooManyIDs {
		tooManyIDs[i] = "1"
	}

	tests := []struct {
		name     string
		ids      []string
		mockFn   func([]*big.Int) ([]transfer.Transfer, error)
		wantRes  []*ledgerv1.Transfer
		wantCode codes.Code
		wantMsg  string
	}{
		{
			name: "returns transfers",
			ids:  []string{"1", "2"},
			mockFn: func([]*big.Int) ([]transfer.Transfer, error) {
				return []transfer.Transfer{baseTransfer(1), baseTransfer(2)}, nil
			},
			wantRes: []*ledgerv1.Transfer{
				newProtoTransfer(baseTransfer(1)),
				newProtoTransfer(baseTransfer(2)),
			},
		},
		{
			name:    "returns an empty list for no result",
			ids:     []string{"1"},
			mockFn:  func([]*big.Int) ([]transfer.Transfer, error) { return nil, nil },
			wantRes: []*ledgerv1.Transfer{},
		},
		{
			name:     "refuses a malformed id",
			ids:      []string{"1", "invalid"},
			wantCode: codes.InvalidArgument,
			wantMsg:  validation.NotAnInteger("id", "ID").Msg,
		},
		{
			name:     "leaves an empty request to the service",
			ids:      nil,
			mockFn:   refuse(validation.MissingIDs()),
			wantCode: codes.InvalidArgument,
			wantMsg:  validation.MissingIDs().Msg,
		},
		{
			name:     "leaves blank ids to the service",
			ids:      []string{"  ", ""},
			mockFn:   refuse(validation.MissingIDs()),
			wantCode: codes.InvalidArgument,
			wantMsg:  validation.MissingIDs().Msg,
		},
		{
			name:     "leaves a negative id to the service",
			ids:      []string{"-1"},
			mockFn:   refuse(validation.Negative("id", "ID")),
			wantCode: codes.InvalidArgument,
			wantMsg:  validation.Negative("id", "ID").Msg,
		},
		{
			name:     "leaves an id wider than 128 bits to the service",
			ids:      []string{new(big.Int).Lsh(big.NewInt(1), 128).String()},
			mockFn:   refuse(validation.OutOfBoundsBits("id", "ID", 128)),
			wantCode: codes.InvalidArgument,
			wantMsg:  validation.OutOfBoundsBits("id", "ID", 128).Msg,
		},
		{
			name:     "leaves more ids than one batch holds to the service",
			ids:      tooManyIDs,
			mockFn:   refuse(validation.TooManyIDs(transfer.MaxDataSize)),
			wantCode: codes.InvalidArgument,
			wantMsg:  validation.TooManyIDs(transfer.MaxDataSize).Msg,
		},
		{
			name: "returns an internal error on a service error",
			ids:  []string{"1"},
			mockFn: func([]*big.Int) ([]transfer.Transfer, error) {
				return nil, errors.New("service error")
			},
			wantCode: codes.Internal,
			wantMsg:  "error listing transfers",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := &transferServer{transferService: mockTransferService{listMock: tt.mockFn}}

			res, err := s.ListTransfers(testCtx(), &ledgerv1.ListTransfersRequest{Ids: tt.ids})

			if tt.wantRes != nil {
				if err != nil {
					t.Fatalf("expected no error, got %v", err)
				}
				want := &ledgerv1.ListTransfersResponse{Transfers: tt.wantRes}
				if diff := cmp.Diff(want, res, protocmp.Transform()); diff != "" {
					t.Errorf("response mismatch (-want +got):\n%s", diff)
				}
				return
			}

			if res != nil {
				t.Errorf("expected no response alongside an error, got %+v", res)
			}
			assertStatus(t, err, tt.wantCode, tt.wantMsg)
		})
	}
}

func TestTransferServer_ListTransfers_PassesIDsToService(t *testing.T) {
	var got []*big.Int
	s := &transferServer{transferService: mockTransferService{
		listMock: func(ids []*big.Int) ([]transfer.Transfer, error) {
			got = ids
			return nil, nil
		},
	}}

	req := &ledgerv1.ListTransfersRequest{Ids: []string{" 1 ", "", maxUint128}}
	if _, err := s.ListTransfers(testCtx(), req); err != nil {
		t.Fatalf("expected no error, got %v", err)
	}

	want := []*big.Int{big.NewInt(1), mustBigInt(t, maxUint128)}
	if diff := cmp.Diff(want, got, cmpBigInt); diff != "" {
		t.Errorf("ids reaching the service mismatch (-want +got):\n%s", diff)
	}
}

func TestTransferServer_ListAccountTransfers(t *testing.T) {
	tests := []struct {
		name           string
		filter         *ledgerv1.AccountFilter
		mockFn         func(transfer.AccountFilter) ([]transfer.Transfer, error)
		wantRes        []*ledgerv1.Transfer
		wantCode       codes.Code
		wantMsg        string
		wantViolations []wantViolation
	}{
		{
			name:   "returns transfers",
			filter: &ledgerv1.AccountFilter{AccountId: "1"},
			mockFn: func(transfer.AccountFilter) ([]transfer.Transfer, error) {
				return []transfer.Transfer{baseTransfer(1), baseTransfer(2)}, nil
			},
			wantRes: []*ledgerv1.Transfer{
				newProtoTransfer(baseTransfer(1)),
				newProtoTransfer(baseTransfer(2)),
			},
		},
		{
			name:    "returns an empty list for no matches",
			filter:  &ledgerv1.AccountFilter{AccountId: "1"},
			mockFn:  func(transfer.AccountFilter) ([]transfer.Transfer, error) { return nil, nil },
			wantRes: []*ledgerv1.Transfer{},
		},
		{
			name:     "refuses a filter naming no account",
			filter:   nil,
			wantCode: codes.InvalidArgument,
			wantMsg:  validationMsg,
			wantViolations: []wantViolation{
				{index: 0, field: "id", key: "invalid_id"},
			},
		},
		{
			name: "reports every malformed filter field at once",
			filter: &ledgerv1.AccountFilter{
				AccountId:    "abc",
				UserData_128: "def",
				Code:         math.MaxUint16 + 1,
			},
			wantCode: codes.InvalidArgument,
			wantMsg:  validationMsg,
			wantViolations: []wantViolation{
				{index: 0, field: "id", key: "invalid_id"},
				{index: 0, field: "user_data_128", key: "invalid_user_data_128"},
				{index: 0, field: "code", key: "out_of_bounds_code"},
			},
		},
		{
			name:   "a limit the service refuses is reported as a field violation",
			filter: &ledgerv1.AccountFilter{AccountId: "1", Limit: 100000},
			mockFn: func(transfer.AccountFilter) ([]transfer.Transfer, error) {
				return nil, validation.NewError([]validation.FieldError{
					validation.AboveMax("limit", "Limit", transfer.MaxDataSize),
				})
			},
			wantCode: codes.InvalidArgument,
			wantMsg:  validationMsg,
			wantViolations: []wantViolation{
				{index: 0, field: "limit", key: "out_of_bounds_limit"},
			},
		},
		{
			name:   "returns an internal error on a service error",
			filter: &ledgerv1.AccountFilter{AccountId: "1"},
			mockFn: func(transfer.AccountFilter) ([]transfer.Transfer, error) {
				return nil, errors.New("service error")
			},
			wantCode: codes.Internal,
			wantMsg:  "error listing account transfers",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := &transferServer{transferService: mockTransferService{listByAccountMock: tt.mockFn}}

			req := &ledgerv1.ListAccountTransfersRequest{Filter: tt.filter}
			res, err := s.ListAccountTransfers(testCtx(), req)

			if tt.wantRes != nil {
				if err != nil {
					t.Fatalf("expected no error, got %v", err)
				}
				want := &ledgerv1.ListAccountTransfersResponse{Transfers: tt.wantRes}
				if diff := cmp.Diff(want, res, protocmp.Transform()); diff != "" {
					t.Errorf("response mismatch (-want +got):\n%s", diff)
				}
				return
			}

			if res != nil {
				t.Errorf("expected no response alongside an error, got %+v", res)
			}
			assertStatus(t, err, tt.wantCode, tt.wantMsg)
			if tt.wantViolations != nil {
				assertViolations(t, err, tt.wantViolations)
			}
		})
	}
}

func TestTransferServer_ListAccountTransfers_PassesFilterToService(t *testing.T) {
	var got transfer.AccountFilter
	s := &transferServer{transferService: mockTransferService{
		listByAccountMock: func(f transfer.AccountFilter) ([]transfer.Transfer, error) {
			got = f
			return nil, nil
		},
	}}

	req := &ledgerv1.ListAccountTransfersRequest{Filter: &ledgerv1.AccountFilter{
		AccountId:    "42",
		UserData_128: "43",
		UserData_64:  44,
		UserData_32:  45,
		Code:         46,
		TimestampMin: 47,
		TimestampMax: 48,
		Limit:        49,
		Credits:      ptrTo(false),
		Reversed:     true,
	}}
	if _, err := s.ListAccountTransfers(testCtx(), req); err != nil {
		t.Fatalf("expected no error, got %v", err)
	}

	want := transfer.AccountFilter{
		AccountID:    big.NewInt(42),
		UserData128:  big.NewInt(43),
		UserData64:   44,
		UserData32:   45,
		Code:         46,
		TimestampMin: 47,
		TimestampMax: 48,
		Limit:        49,
		Credits:      ptrTo(false),
		Reversed:     true,
	}
	if diff := cmp.Diff(want, got, cmpBigInt); diff != "" {
		t.Errorf("filter reaching the service mismatch (-want +got):\n%s", diff)
	}
}

func TestTransferServer_QueryTransfers(t *testing.T) {
	tests := []struct {
		name           string
		filter         *ledgerv1.QueryFilter
		mockFn         func(transfer.QueryFilter) ([]transfer.Transfer, error)
		wantRes        []*ledgerv1.Transfer
		wantCode       codes.Code
		wantMsg        string
		wantViolations []wantViolation
	}{
		{
			name:   "returns transfers",
			filter: &ledgerv1.QueryFilter{Ledger: 5},
			mockFn: func(transfer.QueryFilter) ([]transfer.Transfer, error) {
				return []transfer.Transfer{baseTransfer(1), baseTransfer(2)}, nil
			},
			wantRes: []*ledgerv1.Transfer{
				newProtoTransfer(baseTransfer(1)),
				newProtoTransfer(baseTransfer(2)),
			},
		},
		{
			name:    "an omitted filter returns an empty list for no matches",
			filter:  nil,
			mockFn:  func(transfer.QueryFilter) ([]transfer.Transfer, error) { return nil, nil },
			wantRes: []*ledgerv1.Transfer{},
		},
		{
			name: "reports every malformed filter field at once",
			filter: &ledgerv1.QueryFilter{
				UserData_128: "abc",
				Code:         math.MaxUint16 + 1,
			},
			wantCode: codes.InvalidArgument,
			wantMsg:  validationMsg,
			wantViolations: []wantViolation{
				{index: 0, field: "user_data_128", key: "invalid_user_data_128"},
				{index: 0, field: "code", key: "out_of_bounds_code"},
			},
		},
		{
			name:   "a limit the service refuses is reported as a field violation",
			filter: &ledgerv1.QueryFilter{Limit: 100000},
			mockFn: func(transfer.QueryFilter) ([]transfer.Transfer, error) {
				return nil, validation.NewError([]validation.FieldError{
					validation.AboveMax("limit", "Limit", transfer.MaxDataSize),
				})
			},
			wantCode: codes.InvalidArgument,
			wantMsg:  validationMsg,
			wantViolations: []wantViolation{
				{index: 0, field: "limit", key: "out_of_bounds_limit"},
			},
		},
		{
			name:   "returns an internal error on a service error",
			filter: &ledgerv1.QueryFilter{},
			mockFn: func(transfer.QueryFilter) ([]transfer.Transfer, error) {
				return nil, errors.New("service error")
			},
			wantCode: codes.Internal,
			wantMsg:  "error querying transfers",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := &transferServer{transferService: mockTransferService{queryMock: tt.mockFn}}

			res, err := s.QueryTransfers(testCtx(), &ledgerv1.QueryTransfersRequest{Filter: tt.filter})

			if tt.wantRes != nil {
				if err != nil {
					t.Fatalf("expected no error, got %v", err)
				}
				want := &ledgerv1.QueryTransfersResponse{Transfers: tt.wantRes}
				if diff := cmp.Diff(want, res, protocmp.Transform()); diff != "" {
					t.Errorf("response mismatch (-want +got):\n%s", diff)
				}
				return
			}

			if res != nil {
				t.Errorf("expected no response alongside an error, got %+v", res)
			}
			assertStatus(t, err, tt.wantCode, tt.wantMsg)
			if tt.wantViolations != nil {
				assertViolations(t, err, tt.wantViolations)
			}
		})
	}
}

func TestTransferServer_QueryTransfers_PassesFilterToService(t *testing.T) {
	var got transfer.QueryFilter
	s := &transferServer{transferService: mockTransferService{
		queryMock: func(f transfer.QueryFilter) ([]transfer.Transfer, error) {
			got = f
			return nil, nil
		},
	}}

	req := &ledgerv1.QueryTransfersRequest{Filter: &ledgerv1.QueryFilter{
		UserData_128: "1",
		UserData_64:  2,
		UserData_32:  3,
		Ledger:       4,
		Code:         5,
		TimestampMin: 6,
		TimestampMax: 7,
		Limit:        8,
		Reversed:     true,
	}}
	if _, err := s.QueryTransfers(testCtx(), req); err != nil {
		t.Fatalf("expected no error, got %v", err)
	}

	want := transfer.QueryFilter{
		UserData128:  big.NewInt(1),
		UserData64:   2,
		UserData32:   3,
		Ledger:       4,
		Code:         5,
		TimestampMin: 6,
		TimestampMax: 7,
		Limit:        8,
		Reversed:     true,
	}
	if diff := cmp.Diff(want, got, cmpBigInt); diff != "" {
		t.Errorf("filter reaching the service mismatch (-want +got):\n%s", diff)
	}
}

// mockTransferService records what the handlers pass down and answers with
// whatever the test under way needs. Only the method a test exercises has to be
// set.
type mockTransferService struct {
	createMock func() (transfer.CreateResult, error)
	// createCapture, when set, receives the transfers Create was called with,
	// for tests asserting on what the handler passed down rather than on what
	// it returned.
	createCapture     func([]transfer.Transfer)
	listMock          func([]*big.Int) ([]transfer.Transfer, error)
	listByAccountMock func(transfer.AccountFilter) ([]transfer.Transfer, error)
	queryMock         func(transfer.QueryFilter) ([]transfer.Transfer, error)
}

func (s mockTransferService) Create(_ context.Context, ts []transfer.Transfer) (transfer.CreateResult, error) {
	if s.createCapture != nil {
		s.createCapture(ts)
	}
	return s.createMock()
}

func (s mockTransferService) List(_ context.Context, ids []*big.Int) ([]transfer.Transfer, error) {
	return s.listMock(ids)
}

func (s mockTransferService) ListByAccount(_ context.Context, f transfer.AccountFilter) ([]transfer.Transfer, error) {
	return s.listByAccountMock(f)
}

func (s mockTransferService) Query(_ context.Context, f transfer.QueryFilter) ([]transfer.Transfer, error) {
	return s.queryMock(f)
}
