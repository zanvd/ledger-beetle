package grpcsrv

import (
	"context"
	"errors"
	"math/big"
	"testing"

	"github.com/google/go-cmp/cmp"
	"google.golang.org/grpc/codes"
	"google.golang.org/protobuf/testing/protocmp"

	"ledger-beetle/account"
	ledgerv1 "ledger-beetle/grpcsrv/gen/ledger/v1"
	"ledger-beetle/validation"
)

// wantViolation is the part of a ledger.v1.ValidationError violation a handler
// test cares about: which item of the request was refused, and why. The message
// is left to errors_test.go, which owns the shape of the detail itself.
type wantViolation struct {
	index int32
	field string
	key   string
}

// assertViolations checks the refusal named exactly these violations, in order.
// A handler that drops one, or reports it against the wrong batch index, leaves
// the caller unable to correct the request in a single round trip.
func assertViolations(t *testing.T, err error, want []wantViolation) {
	t.Helper()

	gotDetail, _ := statusDetails(t, err)

	got := make([]wantViolation, 0, len(gotDetail.GetFieldViolations()))
	for _, v := range gotDetail.GetFieldViolations() {
		got = append(got, wantViolation{index: v.GetIndex(), field: v.GetField(), key: v.GetKey()})
	}

	if diff := cmp.Diff(want, got, cmp.AllowUnexported(wantViolation{})); diff != "" {
		t.Errorf("unexpected violations (-want +got):\n%s", diff)
	}
}

func TestAccountServer_CreateAccounts(t *testing.T) {
	accounts := []account.Account{baseAccount(1), baseAccount(2), baseAccount(3)}

	validReq := func(n int) *ledgerv1.CreateAccountsRequest {
		reqAccounts := make([]*ledgerv1.CreateAccount, 0, n)
		for range n {
			reqAccounts = append(reqAccounts, &ledgerv1.CreateAccount{Ledger: 1, Code: 10})
		}
		return &ledgerv1.CreateAccountsRequest{Accounts: reqAccounts}
	}

	tests := []struct {
		name         string
		req          *ledgerv1.CreateAccountsRequest
		mockFn       func() (account.CreateResult, error)
		expectedCode codes.Code
		expectedMsg  string
		expectedErrs []wantViolation
		expectedRes  *ledgerv1.CreateAccountsResponse
	}{
		{
			name: "creates accounts, reporting a per-item rejection rather than failing the call",
			req:  validReq(3),
			mockFn: func() (account.CreateResult, error) {
				return account.CreateResult{
					Created:  []account.Account{accounts[0], accounts[1]},
					Existing: []account.CreateExisting{{Index: 1, CreatedIndex: 1}},
					Failed: []account.CreateFailure{
						{
							Index: 2,
							Key:   "account_exists",
							Msg:   "an account already exists with the same id but a different ledger",
						},
					},
				}, nil
			},
			expectedRes: &ledgerv1.CreateAccountsResponse{
				Created:  []*ledgerv1.Account{newProtoAccount(accounts[0]), newProtoAccount(accounts[1])},
				Existing: []*ledgerv1.CreateExisting{{Index: 1, CreatedIndex: 1}},
				Failed: []*ledgerv1.CreateFailure{
					{
						Index:   2,
						Key:     "account_exists",
						Message: "an account already exists with the same id but a different ledger",
					},
				},
			},
		},
		{
			name: "handles a user_data_128 conversion error",
			req: &ledgerv1.CreateAccountsRequest{
				Accounts: []*ledgerv1.CreateAccount{
					{UserData_128: ptrTo("abc"), Ledger: 1, Code: 10},
				},
			},
			expectedCode: codes.InvalidArgument,
			expectedMsg:  validationMsg,
			expectedErrs: []wantViolation{{index: 0, field: "user_data_128", key: "invalid_user_data_128"}},
		},
		{
			name: "a validation error in a later batch item reports its original index",
			req: &ledgerv1.CreateAccountsRequest{
				Accounts: []*ledgerv1.CreateAccount{
					{Ledger: 1, Code: 10},
					{Ledger: 1, Code: 10},
					{UserData_128: ptrTo("not-a-number"), Ledger: 1, Code: 10},
				},
			},
			expectedCode: codes.InvalidArgument,
			expectedMsg:  validationMsg,
			expectedErrs: []wantViolation{{index: 2, field: "user_data_128", key: "invalid_user_data_128"}},
		},
		{
			name: "handles a code too wide for the ledger's uint16",
			req: &ledgerv1.CreateAccountsRequest{
				Accounts: []*ledgerv1.CreateAccount{{Ledger: 1, Code: 70000}},
			},
			expectedCode: codes.InvalidArgument,
			expectedMsg:  validationMsg,
			expectedErrs: []wantViolation{{index: 0, field: "code", key: "out_of_bounds_code"}},
		},
		{
			name: "reports every malformed field of an item at once",
			req: &ledgerv1.CreateAccountsRequest{
				Accounts: []*ledgerv1.CreateAccount{
					{Ledger: 1, Code: 10},
					{Id: ptrTo("nope"), UserData_128: ptrTo("also-nope"), Ledger: 1, Code: 70000},
				},
			},
			expectedCode: codes.InvalidArgument,
			expectedMsg:  validationMsg,
			expectedErrs: []wantViolation{
				{index: 1, field: "id", key: "invalid_id"},
				{index: 1, field: "user_data_128", key: "invalid_user_data_128"},
				{index: 1, field: "code", key: "out_of_bounds_code"},
			},
		},
		{
			name: "reports a request the service refuses field by field",
			req:  validReq(2),
			mockFn: func() (account.CreateResult, error) {
				return account.CreateResult{}, validation.NewError([]validation.FieldError{
					validation.MissingTimestamp(),
					validation.MixedImportedBatch().AtIndex(1),
				})
			},
			expectedCode: codes.InvalidArgument,
			expectedMsg:  validationMsg,
			expectedErrs: []wantViolation{
				{index: 0, field: "timestamp", key: "missing_timestamp"},
				{index: 1, field: "flags.imported", key: "mixed_imported_batch"},
			},
		},
		{
			name: "handles a service error",
			req:  validReq(1),
			mockFn: func() (account.CreateResult, error) {
				return account.CreateResult{}, errors.New("service error")
			},
			expectedCode: codes.Internal,
			expectedMsg:  "error creating accounts",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := &accountServer{accountService: mockAccountService{createMock: tt.mockFn}}

			res, err := s.CreateAccounts(context.Background(), tt.req)

			if tt.expectedRes != nil {
				if err != nil {
					t.Fatalf("expected no error, got %v", err)
				}
				if diff := cmp.Diff(tt.expectedRes, res, protocmp.Transform()); diff != "" {
					t.Errorf("response mismatch (-want +got):\n%s", diff)
				}
				return
			}

			if res != nil {
				t.Errorf("expected no response alongside an error, got %v", res)
			}
			assertStatus(t, err, tt.expectedCode, tt.expectedMsg)
			if tt.expectedErrs != nil {
				assertViolations(t, err, tt.expectedErrs)
			}
		})
	}
}

func TestAccountServer_CreateAccounts_reachesService(t *testing.T) {
	t.Run("decodes every field of the request", func(t *testing.T) {
		var got []account.Account
		s := &accountServer{accountService: mockAccountService{
			createMock:    func() (account.CreateResult, error) { return account.CreateResult{}, nil },
			createCapture: func(as []account.Account) { got = as },
		}}

		_, err := s.CreateAccounts(context.Background(), &ledgerv1.CreateAccountsRequest{
			Accounts: []*ledgerv1.CreateAccount{
				{
					Id:           ptrTo("7"),
					UserData_128: ptrTo(maxUint128),
					UserData_64:  42,
					UserData_32:  10,
					Ledger:       1,
					Code:         10,
					Flags:        &ledgerv1.AccountFlags{Imported: true},
					Timestamp:    ptrTo(uint64(1700000000000000000)),
				},
				{Ledger: 2, Code: 20},
			},
		})
		if err != nil {
			t.Fatalf("expected no error, got %v", err)
		}

		want := []account.Account{
			{
				ID:          big.NewInt(7),
				UserData128: mustBigInt(t, maxUint128),
				UserData64:  42,
				UserData32:  10,
				Ledger:      1,
				Code:        10,
				Flags:       accountFlagsFromProto(&ledgerv1.AccountFlags{Imported: true}),
				Timestamp:   1700000000000000000,
			},
			{Ledger: 2, Code: 20},
		}
		if diff := cmp.Diff(want, got, cmpBigInt); diff != "" {
			t.Errorf("accounts reaching the service mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("an empty request is the service's to refuse", func(t *testing.T) {
		var called bool
		s := &accountServer{accountService: mockAccountService{
			createMock: func() (account.CreateResult, error) {
				called = true
				return account.CreateResult{}, nil
			},
		}}

		if _, err := s.CreateAccounts(context.Background(), &ledgerv1.CreateAccountsRequest{}); err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
		if !called {
			t.Error("expected an empty request to reach the service")
		}
	})
}

func TestAccountServer_ListAccounts(t *testing.T) {
	tooManyIDs := make([]string, account.MaxDataSize+1)
	for i := range tooManyIDs {
		tooManyIDs[i] = "1"
	}

	refuse := func(fErr validation.FieldError) func([]*big.Int) ([]account.Account, error) {
		return func([]*big.Int) ([]account.Account, error) {
			return nil, validation.NewError([]validation.FieldError{fErr})
		}
	}

	tests := []struct {
		name         string
		ids          []string
		mockFn       func([]*big.Int) ([]account.Account, error)
		expectedCode codes.Code
		expectedKey  string
		expectedRes  []*ledgerv1.Account
	}{
		{
			name: "returns accounts",
			ids:  []string{"1", "2"},
			mockFn: func(_ []*big.Int) ([]account.Account, error) {
				return []account.Account{baseAccount(1), baseAccount(2)}, nil
			},
			expectedRes: []*ledgerv1.Account{
				newProtoAccount(baseAccount(1)),
				newProtoAccount(baseAccount(2)),
			},
		},
		{
			name:        "returns an empty response for no result",
			ids:         []string{"1"},
			mockFn:      func(_ []*big.Int) ([]account.Account, error) { return []account.Account{}, nil },
			expectedRes: []*ledgerv1.Account{},
		},
		{
			name:         "refuses an unusable id",
			ids:          []string{"1", "invalid"},
			expectedCode: codes.InvalidArgument,
			expectedKey:  "invalid_id",
		},
		{
			name:         "leaves an empty list to the service",
			ids:          nil,
			mockFn:       refuse(validation.MissingIDs()),
			expectedCode: codes.InvalidArgument,
			expectedKey:  "missing_id",
		},
		{
			name:         "leaves blank ids to the service",
			ids:          []string{"  ", ""},
			mockFn:       refuse(validation.MissingIDs()),
			expectedCode: codes.InvalidArgument,
			expectedKey:  "missing_id",
		},
		{
			name:         "reports a negative id",
			ids:          []string{"-1"},
			mockFn:       refuse(validation.Negative("id", "ID")),
			expectedCode: codes.InvalidArgument,
			expectedKey:  "negative_id",
		},
		{
			name:         "reports an id exceeding 128 bits",
			ids:          []string{new(big.Int).Lsh(big.NewInt(1), 128).String()},
			mockFn:       refuse(validation.OutOfBoundsBits("id", "ID", 128)),
			expectedCode: codes.InvalidArgument,
			expectedKey:  "out_of_bounds_id",
		},
		{
			name:         "reports more ids than TigerBeetle's max batch size",
			ids:          tooManyIDs,
			mockFn:       refuse(validation.TooManyIDs(account.MaxDataSize)),
			expectedCode: codes.InvalidArgument,
			expectedKey:  "too_many_ids",
		},
		{
			name:         "handles a service error",
			ids:          []string{"1"},
			mockFn:       func(_ []*big.Int) ([]account.Account, error) { return nil, errors.New("service error") },
			expectedCode: codes.Internal,
			expectedKey:  "",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := &accountServer{accountService: mockAccountService{listMock: tt.mockFn}}

			res, err := s.ListAccounts(context.Background(), &ledgerv1.ListAccountsRequest{Ids: tt.ids})

			if tt.expectedRes != nil {
				if err != nil {
					t.Fatalf("expected no error, got %v", err)
				}
				want := &ledgerv1.ListAccountsResponse{Accounts: tt.expectedRes}
				if diff := cmp.Diff(want, res, protocmp.Transform()); diff != "" {
					t.Errorf("response mismatch (-want +got):\n%s", diff)
				}
				return
			}

			if res != nil {
				t.Errorf("expected no response alongside an error, got %v", res)
			}
			if tt.expectedCode == codes.Internal {
				assertStatus(t, err, codes.Internal, "error listing accounts")
				return
			}
			assertViolations(t, err, []wantViolation{{index: 0, field: "id", key: tt.expectedKey}})
		})
	}
}

func TestAccountServer_ListAccounts_reachesService(t *testing.T) {
	var got []*big.Int
	s := &accountServer{accountService: mockAccountService{
		listMock: func(ids []*big.Int) ([]account.Account, error) {
			got = ids
			return nil, nil
		},
	}}

	_, err := s.ListAccounts(context.Background(), &ledgerv1.ListAccountsRequest{
		Ids: []string{"1", " ", maxUint128},
	})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}

	want := []*big.Int{big.NewInt(1), mustBigInt(t, maxUint128)}
	if diff := cmp.Diff(want, got, cmpBigInt); diff != "" {
		t.Errorf("ids reaching the service mismatch (-want +got):\n%s", diff)
	}
}

func TestAccountServer_ListAccountBalances(t *testing.T) {
	tests := []struct {
		name         string
		filter       *ledgerv1.AccountFilter
		mockFn       func(account.BalanceFilter) ([]account.Balance, error)
		expectedCode codes.Code
		expectedMsg  string
		expectedErrs []wantViolation
		expectedRes  []*ledgerv1.AccountBalance
	}{
		{
			name:   "returns balances",
			filter: &ledgerv1.AccountFilter{AccountId: "1", Debits: ptrTo(true), Credits: ptrTo(true)},
			mockFn: func(_ account.BalanceFilter) ([]account.Balance, error) {
				return []account.Balance{baseBalance(100), baseBalance(200)}, nil
			},
			expectedRes: []*ledgerv1.AccountBalance{
				newProtoAccountBalance(baseBalance(100)),
				newProtoAccountBalance(baseBalance(200)),
			},
		},
		{
			name:        "returns an empty response for an account without history",
			filter:      &ledgerv1.AccountFilter{AccountId: "1"},
			mockFn:      func(_ account.BalanceFilter) ([]account.Balance, error) { return []account.Balance{}, nil },
			expectedRes: []*ledgerv1.AccountBalance{},
		},
		{
			name:         "refuses an unusable account id",
			filter:       &ledgerv1.AccountFilter{AccountId: "abc"},
			expectedCode: codes.InvalidArgument,
			expectedMsg:  validationMsg,
			expectedErrs: []wantViolation{{field: "id", key: "invalid_id"}},
		},
		{
			name:         "refuses an omitted filter",
			filter:       nil,
			expectedCode: codes.InvalidArgument,
			expectedMsg:  validationMsg,
			expectedErrs: []wantViolation{{field: "id", key: "invalid_id"}},
		},
		{
			name:         "refuses a code too wide for the ledger's uint16",
			filter:       &ledgerv1.AccountFilter{AccountId: "1", Code: 70000},
			expectedCode: codes.InvalidArgument,
			expectedMsg:  validationMsg,
			expectedErrs: []wantViolation{{field: "code", key: "out_of_bounds_code"}},
		},
		{
			name:   "reports a zero id the service refuses",
			filter: &ledgerv1.AccountFilter{AccountId: "0"},
			mockFn: func(_ account.BalanceFilter) ([]account.Balance, error) {
				return nil, validation.NewError([]validation.FieldError{validation.Zero("id", "Account ID")})
			},
			expectedCode: codes.InvalidArgument,
			expectedMsg:  validationMsg,
			expectedErrs: []wantViolation{{field: "id", key: "zero_id"}},
		},
		{
			name:   "reports an over-cap limit the service refuses",
			filter: &ledgerv1.AccountFilter{AccountId: "1", Limit: account.MaxDataSize + 1},
			mockFn: func(_ account.BalanceFilter) ([]account.Balance, error) {
				return nil, validation.NewError([]validation.FieldError{
					validation.AboveMax("limit", "Limit", account.MaxDataSize),
				})
			},
			expectedCode: codes.InvalidArgument,
			expectedMsg:  validationMsg,
			expectedErrs: []wantViolation{{field: "limit", key: "out_of_bounds_limit"}},
		},
		{
			name:   "handles a service error",
			filter: &ledgerv1.AccountFilter{AccountId: "1"},
			mockFn: func(_ account.BalanceFilter) ([]account.Balance, error) {
				return nil, errors.New("service error")
			},
			expectedCode: codes.Internal,
			expectedMsg:  "error listing account balances",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := &accountServer{accountService: mockAccountService{listBalancesMock: tt.mockFn}}

			req := &ledgerv1.ListAccountBalancesRequest{Filter: tt.filter}
			res, err := s.ListAccountBalances(context.Background(), req)

			if tt.expectedRes != nil {
				if err != nil {
					t.Fatalf("expected no error, got %v", err)
				}
				want := &ledgerv1.ListAccountBalancesResponse{Balances: tt.expectedRes}
				if diff := cmp.Diff(want, res, protocmp.Transform()); diff != "" {
					t.Errorf("response mismatch (-want +got):\n%s", diff)
				}
				return
			}

			if res != nil {
				t.Errorf("expected no response alongside an error, got %v", res)
			}
			assertStatus(t, err, tt.expectedCode, tt.expectedMsg)
			if tt.expectedErrs != nil {
				assertViolations(t, err, tt.expectedErrs)
			}
		})
	}
}

func TestAccountServer_ListAccountBalances_reachesService(t *testing.T) {
	var got account.BalanceFilter
	s := &accountServer{accountService: mockAccountService{
		listBalancesMock: func(f account.BalanceFilter) ([]account.Balance, error) {
			got = f
			return nil, nil
		},
	}}

	_, err := s.ListAccountBalances(context.Background(), &ledgerv1.ListAccountBalancesRequest{
		Filter: &ledgerv1.AccountFilter{
			AccountId:    "1",
			UserData_128: "2",
			UserData_64:  3,
			UserData_32:  4,
			Code:         5,
			TimestampMin: 6,
			TimestampMax: 7,
			Limit:        8,
			Debits:       ptrTo(false),
			Reversed:     true,
		},
	})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}

	want := account.BalanceFilter{
		AccountID:    big.NewInt(1),
		UserData128:  big.NewInt(2),
		UserData64:   3,
		UserData32:   4,
		Code:         5,
		TimestampMin: 6,
		TimestampMax: 7,
		Limit:        8,
		Debits:       ptrTo(false),
		Reversed:     true,
	}
	if diff := cmp.Diff(want, got, cmpBigInt); diff != "" {
		t.Errorf("filter reaching the service mismatch (-want +got):\n%s", diff)
	}
}

func TestAccountServer_QueryAccounts(t *testing.T) {
	tests := []struct {
		name         string
		filter       *ledgerv1.QueryFilter
		mockFn       func(account.QueryFilter) ([]account.Account, error)
		expectedCode codes.Code
		expectedMsg  string
		expectedErrs []wantViolation
		expectedRes  []*ledgerv1.Account
	}{
		{
			name:   "returns accounts",
			filter: &ledgerv1.QueryFilter{Ledger: 1},
			mockFn: func(_ account.QueryFilter) ([]account.Account, error) {
				return []account.Account{baseAccount(1), baseAccount(2)}, nil
			},
			expectedRes: []*ledgerv1.Account{
				newProtoAccount(baseAccount(1)),
				newProtoAccount(baseAccount(2)),
			},
		},
		{
			name:        "returns an empty response when nothing matches",
			filter:      &ledgerv1.QueryFilter{Ledger: 99},
			mockFn:      func(_ account.QueryFilter) ([]account.Account, error) { return []account.Account{}, nil },
			expectedRes: []*ledgerv1.Account{},
		},
		{
			name:        "answers an omitted filter",
			filter:      nil,
			mockFn:      func(_ account.QueryFilter) ([]account.Account, error) { return []account.Account{}, nil },
			expectedRes: []*ledgerv1.Account{},
		},
		{
			name:         "refuses a code too wide for the ledger's uint16",
			filter:       &ledgerv1.QueryFilter{Code: 70000},
			expectedCode: codes.InvalidArgument,
			expectedMsg:  validationMsg,
			expectedErrs: []wantViolation{{field: "code", key: "out_of_bounds_code"}},
		},
		{
			name:         "refuses an unusable user_data_128",
			filter:       &ledgerv1.QueryFilter{UserData_128: "abc"},
			expectedCode: codes.InvalidArgument,
			expectedMsg:  validationMsg,
			expectedErrs: []wantViolation{{field: "user_data_128", key: "invalid_user_data_128"}},
		},
		{
			name:   "reports an over-cap limit the service refuses",
			filter: &ledgerv1.QueryFilter{Limit: account.MaxDataSize + 1},
			mockFn: func(_ account.QueryFilter) ([]account.Account, error) {
				return nil, validation.NewError([]validation.FieldError{
					validation.AboveMax("limit", "Limit", account.MaxDataSize),
				})
			},
			expectedCode: codes.InvalidArgument,
			expectedMsg:  validationMsg,
			expectedErrs: []wantViolation{{field: "limit", key: "out_of_bounds_limit"}},
		},
		{
			name:   "handles a service error",
			filter: &ledgerv1.QueryFilter{Ledger: 1},
			mockFn: func(_ account.QueryFilter) ([]account.Account, error) {
				return nil, errors.New("service error")
			},
			expectedCode: codes.Internal,
			expectedMsg:  "error querying accounts",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := &accountServer{accountService: mockAccountService{queryMock: tt.mockFn}}

			req := &ledgerv1.QueryAccountsRequest{Filter: tt.filter}
			res, err := s.QueryAccounts(context.Background(), req)

			if tt.expectedRes != nil {
				if err != nil {
					t.Fatalf("expected no error, got %v", err)
				}
				want := &ledgerv1.QueryAccountsResponse{Accounts: tt.expectedRes}
				if diff := cmp.Diff(want, res, protocmp.Transform()); diff != "" {
					t.Errorf("response mismatch (-want +got):\n%s", diff)
				}
				return
			}

			if res != nil {
				t.Errorf("expected no response alongside an error, got %v", res)
			}
			assertStatus(t, err, tt.expectedCode, tt.expectedMsg)
			if tt.expectedErrs != nil {
				assertViolations(t, err, tt.expectedErrs)
			}
		})
	}
}

func TestAccountServer_QueryAccounts_reachesService(t *testing.T) {
	var got account.QueryFilter
	s := &accountServer{accountService: mockAccountService{
		queryMock: func(f account.QueryFilter) ([]account.Account, error) {
			got = f
			return nil, nil
		},
	}}

	_, err := s.QueryAccounts(context.Background(), &ledgerv1.QueryAccountsRequest{
		Filter: &ledgerv1.QueryFilter{
			UserData_128: "1",
			UserData_64:  2,
			UserData_32:  3,
			Ledger:       4,
			Code:         5,
			TimestampMin: 6,
			TimestampMax: 7,
			Limit:        8,
			Reversed:     true,
		},
	})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}

	want := account.QueryFilter{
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

var baseAccount = func(id int64) account.Account {
	return account.Account{
		ID:             big.NewInt(id),
		DebitsPending:  big.NewInt(0),
		DebitsPosted:   big.NewInt(100),
		CreditsPending: big.NewInt(0),
		CreditsPosted:  big.NewInt(200),
		UserData128:    big.NewInt(123),
		UserData64:     42,
		UserData32:     10,
		Reserved:       0,
		Ledger:         1,
		Code:           10,
		Flags:          0,
	}
}

var baseBalance = func(timestamp uint64) account.Balance {
	return account.Balance{
		DebitsPending:  big.NewInt(1),
		DebitsPosted:   big.NewInt(2),
		CreditsPending: big.NewInt(3),
		CreditsPosted:  big.NewInt(4),
		Timestamp:      timestamp,
	}
}

type mockAccountService struct {
	createMock func() (account.CreateResult, error)
	// createCapture, when set, receives the accounts Create was called with,
	// for tests asserting on what the handler passed down rather than on what
	// it returned.
	createCapture    func([]account.Account)
	listMock         func([]*big.Int) ([]account.Account, error)
	listBalancesMock func(account.BalanceFilter) ([]account.Balance, error)
	queryMock        func(account.QueryFilter) ([]account.Account, error)
}

func (s mockAccountService) Create(_ context.Context, as []account.Account) (account.CreateResult, error) {
	if s.createCapture != nil {
		s.createCapture(as)
	}
	return s.createMock()
}

func (s mockAccountService) List(_ context.Context, ids []*big.Int) ([]account.Account, error) {
	return s.listMock(ids)
}

func (s mockAccountService) ListBalances(_ context.Context, f account.BalanceFilter) ([]account.Balance, error) {
	return s.listBalancesMock(f)
}

func (s mockAccountService) Query(_ context.Context, f account.QueryFilter) ([]account.Account, error) {
	return s.queryMock(f)
}
