package grpcsrv

import (
	"math"
	"math/big"
	"testing"

	"github.com/google/go-cmp/cmp"
	"google.golang.org/protobuf/testing/protocmp"

	"ledger-beetle/account"
	ledgerv1 "ledger-beetle/grpcsrv/gen/ledger/v1"
	"ledger-beetle/transfer"
	"ledger-beetle/validation"
)

// maxUint128 is the widest value the ledger holds. It is used throughout to
// prove the 128-bit fields survive the trip as decimal strings rather than
// being truncated to something protobuf has a native type for.
const maxUint128 = "340282366920938463463374607431768211455"

// cmpBigInt compares by value: two big.Ints holding the same number are equal
// however they were built, and cmp.Diff would otherwise panic on the type's
// unexported fields.
var cmpBigInt = cmp.Comparer(func(x, y *big.Int) bool {
	if x == nil || y == nil {
		return x == y
	}
	return x.Cmp(y) == 0
})

func ptrTo[T any](v T) *T {
	return &v
}

func mustBigInt(t *testing.T, s string) *big.Int {
	t.Helper()

	v, ok := new(big.Int).SetString(s, 10)
	if !ok {
		t.Fatalf("invalid big.Int literal %q", s)
	}
	return v
}

func TestNewProtoAccount(t *testing.T) {
	got := newProtoAccount(account.Account{
		ID:             mustBigInt(t, maxUint128),
		DebitsPending:  big.NewInt(1),
		DebitsPosted:   big.NewInt(2),
		CreditsPending: big.NewInt(3),
		CreditsPosted:  big.NewInt(4),
		UserData128:    mustBigInt(t, "170141183460469231731687303715884105727"),
		UserData64:     math.MaxUint64,
		UserData32:     math.MaxUint32,
		Reserved:       0,
		Ledger:         700,
		Code:           math.MaxUint16,
		Flags:          1<<3 | 1<<4,
		Timestamp:      1700000000000000000,
	})

	want := &ledgerv1.Account{
		Id:             maxUint128,
		DebitsPending:  "1",
		DebitsPosted:   "2",
		CreditsPending: "3",
		CreditsPosted:  "4",
		UserData_128:   "170141183460469231731687303715884105727",
		UserData_64:    math.MaxUint64,
		UserData_32:    math.MaxUint32,
		Reserved:       0,
		Ledger:         700,
		Code:           math.MaxUint16,
		Flags:          &ledgerv1.AccountFlags{History: true, Imported: true},
		Timestamp:      1700000000000000000,
	}

	if diff := cmp.Diff(want, got, protocmp.Transform()); diff != "" {
		t.Errorf("unexpected account (-want +got):\n%s", diff)
	}
}

func TestNewProtoAccountBalance(t *testing.T) {
	got := newProtoAccountBalance(account.Balance{
		DebitsPending:  big.NewInt(10),
		DebitsPosted:   big.NewInt(20),
		CreditsPending: big.NewInt(30),
		CreditsPosted:  mustBigInt(t, maxUint128),
		Timestamp:      1700000000000000001,
	})

	want := &ledgerv1.AccountBalance{
		DebitsPending:  "10",
		DebitsPosted:   "20",
		CreditsPending: "30",
		CreditsPosted:  maxUint128,
		Timestamp:      1700000000000000001,
	}

	if diff := cmp.Diff(want, got, protocmp.Transform()); diff != "" {
		t.Errorf("unexpected balance (-want +got):\n%s", diff)
	}
}

func TestNewProtoTransfer(t *testing.T) {
	got := newProtoTransfer(transfer.Transfer{
		ID:              mustBigInt(t, maxUint128),
		DebitAccountID:  big.NewInt(1),
		CreditAccountID: big.NewInt(2),
		Amount:          mustBigInt(t, "18446744073709551616"),
		PendingID:       big.NewInt(3),
		UserData128:     big.NewInt(4),
		UserData64:      math.MaxUint64,
		UserData32:      math.MaxUint32,
		Timeout:         60,
		Ledger:          700,
		Code:            math.MaxUint16,
		Flags:           1 << 8,
		Timestamp:       1700000000000000000,
	})

	want := &ledgerv1.Transfer{
		Id:              maxUint128,
		DebitAccountId:  "1",
		CreditAccountId: "2",
		Amount:          "18446744073709551616",
		PendingId:       "3",
		UserData_128:    "4",
		UserData_64:     math.MaxUint64,
		UserData_32:     math.MaxUint32,
		Timeout:         60,
		Ledger:          700,
		Code:            math.MaxUint16,
		Flags:           &ledgerv1.TransferFlags{Imported: true},
		Timestamp:       1700000000000000000,
	}

	if diff := cmp.Diff(want, got, protocmp.Transform()); diff != "" {
		t.Errorf("unexpected transfer (-want +got):\n%s", diff)
	}
}

func TestNewProtoCreateAccountsResponse(t *testing.T) {
	got := newProtoCreateAccountsResponse(account.CreateResult{
		Created: []account.Account{{
			ID:             big.NewInt(1),
			DebitsPending:  big.NewInt(0),
			DebitsPosted:   big.NewInt(0),
			CreditsPending: big.NewInt(0),
			CreditsPosted:  big.NewInt(0),
			UserData128:    big.NewInt(0),
			Ledger:         700,
			Code:           10,
			Timestamp:      42,
		}},
		Existing: []account.CreateExisting{{Index: 3, CreatedIndex: 0}},
		Failed:   []account.CreateFailure{{Index: 1, Key: "exists_with_different_ledger", Msg: "already exists"}},
	})

	want := &ledgerv1.CreateAccountsResponse{
		Created: []*ledgerv1.Account{{
			Id:             "1",
			DebitsPending:  "0",
			DebitsPosted:   "0",
			CreditsPending: "0",
			CreditsPosted:  "0",
			UserData_128:   "0",
			Ledger:         700,
			Code:           10,
			Flags:          &ledgerv1.AccountFlags{},
			Timestamp:      42,
		}},
		Existing: []*ledgerv1.CreateExisting{{Index: 3, CreatedIndex: 0}},
		Failed:   []*ledgerv1.CreateFailure{{Index: 1, Key: "exists_with_different_ledger", Message: "already exists"}},
	}

	if diff := cmp.Diff(want, got, protocmp.Transform()); diff != "" {
		t.Errorf("unexpected response (-want +got):\n%s", diff)
	}
}

func TestNewProtoCreateAccountsResponse_EmptyListsAreNotNil(t *testing.T) {
	got := newProtoCreateAccountsResponse(account.CreateResult{})

	if got.Created == nil || got.Existing == nil || got.Failed == nil {
		t.Errorf("expected empty lists rather than nil ones, got %+v", got)
	}
}

func TestNewProtoCreateTransfersResponse(t *testing.T) {
	got := newProtoCreateTransfersResponse(transfer.CreateResult{
		Created: []transfer.Transfer{{
			ID:              big.NewInt(1),
			DebitAccountID:  big.NewInt(2),
			CreditAccountID: big.NewInt(3),
			Amount:          big.NewInt(100),
			PendingID:       big.NewInt(0),
			UserData128:     big.NewInt(0),
			Ledger:          700,
			Code:            10,
			Timestamp:       42,
		}},
		Existing: []transfer.CreateExisting{{Index: 2, CreatedIndex: 0}},
		Failed:   []transfer.CreateFailure{{Index: 1, Key: "exceeds_credits", Msg: "exceeds credits"}},
	})

	want := &ledgerv1.CreateTransfersResponse{
		Created: []*ledgerv1.Transfer{{
			Id:              "1",
			DebitAccountId:  "2",
			CreditAccountId: "3",
			Amount:          "100",
			PendingId:       "0",
			UserData_128:    "0",
			Ledger:          700,
			Code:            10,
			Flags:           &ledgerv1.TransferFlags{},
			Timestamp:       42,
		}},
		Existing: []*ledgerv1.CreateExisting{{Index: 2, CreatedIndex: 0}},
		Failed:   []*ledgerv1.CreateFailure{{Index: 1, Key: "exceeds_credits", Message: "exceeds credits"}},
	}

	if diff := cmp.Diff(want, got, protocmp.Transform()); diff != "" {
		t.Errorf("unexpected response (-want +got):\n%s", diff)
	}
}

func TestNewProtoCreateTransfersResponse_EmptyListsAreNotNil(t *testing.T) {
	got := newProtoCreateTransfersResponse(transfer.CreateResult{})

	if got.Created == nil || got.Existing == nil || got.Failed == nil {
		t.Errorf("expected empty lists rather than nil ones, got %+v", got)
	}
}

func TestNewAccountFromProto(t *testing.T) {
	tests := []struct {
		name     string
		req      *ledgerv1.CreateAccount
		want     account.Account
		wantErrs []validation.FieldError
	}{
		{
			name: "every field set",
			req: &ledgerv1.CreateAccount{
				Id:           ptrTo(maxUint128),
				UserData_128: ptrTo("42"),
				UserData_64:  math.MaxUint64,
				UserData_32:  math.MaxUint32,
				Ledger:       700,
				Code:         math.MaxUint16,
				Flags:        &ledgerv1.AccountFlags{Imported: true, History: true},
				Timestamp:    ptrTo(uint64(1700000000000000000)),
			},
			want: account.Account{
				ID:          mustBigInt(t, maxUint128),
				UserData128: big.NewInt(42),
				UserData64:  math.MaxUint64,
				UserData32:  math.MaxUint32,
				Ledger:      700,
				Code:        math.MaxUint16,
				Flags:       1<<3 | 1<<4,
				Timestamp:   1700000000000000000,
			},
		},
		{
			name: "omitted optionals stay unset",
			req: &ledgerv1.CreateAccount{
				Ledger: 700,
				Code:   10,
			},
			want: account.Account{
				ID:          nil,
				UserData128: nil,
				Ledger:      700,
				Code:        10,
			},
		},
		{
			name: "explicit zero id is kept",
			req: &ledgerv1.CreateAccount{
				Id:        ptrTo("0"),
				Timestamp: ptrTo(uint64(0)),
			},
			want: account.Account{ID: big.NewInt(0)},
		},
		{
			name: "malformed id",
			req:  &ledgerv1.CreateAccount{Id: ptrTo("not-a-number"), Ledger: 700},
			want: account.Account{Ledger: 700},
			wantErrs: []validation.FieldError{
				validation.NotAnInteger("id", "ID"),
			},
		},
		{
			name: "malformed user data 128",
			req:  &ledgerv1.CreateAccount{Id: ptrTo("1"), UserData_128: ptrTo("0x2a")},
			want: account.Account{ID: big.NewInt(1)},
			wantErrs: []validation.FieldError{
				validation.NotAnInteger("user_data_128", "User data 128"),
			},
		},
		{
			name: "code wider than the ledger holds",
			req:  &ledgerv1.CreateAccount{Code: math.MaxUint16 + 1},
			want: account.Account{Code: 0},
			wantErrs: []validation.FieldError{
				validation.OutOfBoundsBits("code", "Code", 16),
			},
		},
		{
			name: "every malformed field is reported at once",
			req: &ledgerv1.CreateAccount{
				Id:           ptrTo("one"),
				UserData_128: ptrTo("two"),
				Code:         math.MaxUint32,
			},
			want: account.Account{},
			wantErrs: []validation.FieldError{
				validation.NotAnInteger("id", "ID"),
				validation.NotAnInteger("user_data_128", "User data 128"),
				validation.OutOfBoundsBits("code", "Code", 16),
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, gotErrs := newAccountFromProto(tt.req)

			if diff := cmp.Diff(tt.wantErrs, gotErrs); diff != "" {
				t.Errorf("unexpected validation errors (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(tt.want, got, cmpBigInt); diff != "" {
				t.Errorf("unexpected account (-want +got):\n%s", diff)
			}
		})
	}
}

func TestNewTransferFromProto(t *testing.T) {
	tests := []struct {
		name     string
		req      *ledgerv1.CreateTransfer
		want     transfer.Transfer
		wantErrs []validation.FieldError
	}{
		{
			name: "every field set",
			req: &ledgerv1.CreateTransfer{
				Id:              ptrTo("1"),
				DebitAccountId:  ptrTo("2"),
				CreditAccountId: ptrTo("3"),
				Amount:          ptrTo(maxUint128),
				PendingId:       ptrTo("4"),
				UserData_128:    ptrTo("5"),
				UserData_64:     6,
				UserData_32:     7,
				Timeout:         60,
				Ledger:          700,
				Code:            10,
				Flags:           &ledgerv1.TransferFlags{Pending: true},
				Timestamp:       ptrTo(uint64(99)),
			},
			want: transfer.Transfer{
				ID:              big.NewInt(1),
				DebitAccountID:  big.NewInt(2),
				CreditAccountID: big.NewInt(3),
				Amount:          mustBigInt(t, maxUint128),
				PendingID:       big.NewInt(4),
				UserData128:     big.NewInt(5),
				UserData64:      6,
				UserData32:      7,
				Timeout:         60,
				Ledger:          700,
				Code:            10,
				Flags:           1 << 1,
				Timestamp:       99,
			},
		},
		{
			name: "omitted optionals stay unset",
			req:  &ledgerv1.CreateTransfer{Ledger: 700, Code: 10},
			want: transfer.Transfer{Ledger: 700, Code: 10},
		},
		{
			name: "malformed amount",
			req:  &ledgerv1.CreateTransfer{Id: ptrTo("1"), Amount: ptrTo("1.5")},
			want: transfer.Transfer{ID: big.NewInt(1)},
			wantErrs: []validation.FieldError{
				validation.NotAnInteger("amount", "Amount"),
			},
		},
		{
			name: "code wider than the ledger holds",
			req:  &ledgerv1.CreateTransfer{Code: math.MaxUint16 + 1},
			wantErrs: []validation.FieldError{
				validation.OutOfBoundsBits("code", "Code", 16),
			},
		},
		{
			name: "every malformed field is reported at once",
			req: &ledgerv1.CreateTransfer{
				Id:              ptrTo("a"),
				DebitAccountId:  ptrTo("b"),
				CreditAccountId: ptrTo("c"),
				Amount:          ptrTo("d"),
				PendingId:       ptrTo("e"),
				UserData_128:    ptrTo("f"),
				Code:            math.MaxUint16 + 1,
			},
			wantErrs: []validation.FieldError{
				validation.NotAnInteger("id", "ID"),
				validation.NotAnInteger("debit_account_id", "Debit account ID"),
				validation.NotAnInteger("credit_account_id", "Credit account ID"),
				validation.NotAnInteger("amount", "Amount"),
				validation.NotAnInteger("pending_id", "Pending ID"),
				validation.NotAnInteger("user_data_128", "User data 128"),
				validation.OutOfBoundsBits("code", "Code", 16),
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, gotErrs := newTransferFromProto(tt.req)

			if diff := cmp.Diff(tt.wantErrs, gotErrs); diff != "" {
				t.Errorf("unexpected validation errors (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(tt.want, got, cmpBigInt); diff != "" {
				t.Errorf("unexpected transfer (-want +got):\n%s", diff)
			}
		})
	}
}

func TestNewFromProto_NilItemReadsAsEmpty(t *testing.T) {
	a, vErrs := newAccountFromProto(nil)
	if vErrs != nil {
		t.Errorf("expected no validation errors, got %v", vErrs)
	}
	if diff := cmp.Diff(account.Account{}, a, cmpBigInt); diff != "" {
		t.Errorf("unexpected account (-want +got):\n%s", diff)
	}

	tr, vErrs := newTransferFromProto(nil)
	if vErrs != nil {
		t.Errorf("expected no validation errors, got %v", vErrs)
	}
	if diff := cmp.Diff(transfer.Transfer{}, tr, cmpBigInt); diff != "" {
		t.Errorf("unexpected transfer (-want +got):\n%s", diff)
	}
}

func TestNewIDsFromProto(t *testing.T) {
	tests := []struct {
		name    string
		raw     []string
		want    []*big.Int
		wantErr *validation.FieldError
	}{
		{
			name: "several ids",
			raw:  []string{"1", "2", maxUint128},
			want: []*big.Int{big.NewInt(1), big.NewInt(2), mustBigInt(t, maxUint128)},
		},
		{
			name: "surrounding whitespace is trimmed",
			raw:  []string{" 1 ", "\t2"},
			want: []*big.Int{big.NewInt(1), big.NewInt(2)},
		},
		{
			name: "empty entries are skipped",
			raw:  []string{"", "  ", "3"},
			want: []*big.Int{big.NewInt(3)},
		},
		{
			name: "no ids at all",
			raw:  nil,
			want: []*big.Int{},
		},
		{
			name: "only empty entries",
			raw:  []string{"", " "},
			want: []*big.Int{},
		},
		{
			name:    "stops at the first malformed id",
			raw:     []string{"1", "nope", "also-nope"},
			wantErr: ptrTo(validation.NotAnInteger("id", "ID")),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, gotErr := newIDsFromProto(tt.raw)

			if diff := cmp.Diff(tt.wantErr, gotErr); diff != "" {
				t.Errorf("unexpected validation error (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(tt.want, got, cmpBigInt); diff != "" {
				t.Errorf("unexpected ids (-want +got):\n%s", diff)
			}
		})
	}
}

func fullAccountFilter() *ledgerv1.AccountFilter {
	return &ledgerv1.AccountFilter{
		AccountId:    maxUint128,
		UserData_128: "42",
		UserData_64:  1,
		UserData_32:  2,
		Code:         math.MaxUint16,
		TimestampMin: 10,
		TimestampMax: 20,
		Limit:        50,
		Debits:       ptrTo(true),
		Credits:      ptrTo(false),
		Reversed:     true,
	}
}

func TestNewBalanceFilterFromProto(t *testing.T) {
	got, vErrs := newBalanceFilterFromProto(fullAccountFilter())
	if vErrs != nil {
		t.Fatalf("expected no validation errors, got %v", vErrs)
	}

	want := account.BalanceFilter{
		AccountID:    mustBigInt(t, maxUint128),
		UserData128:  big.NewInt(42),
		Debits:       ptrTo(true),
		Credits:      ptrTo(false),
		TimestampMin: 10,
		TimestampMax: 20,
		UserData64:   1,
		Limit:        50,
		UserData32:   2,
		Code:         math.MaxUint16,
		Reversed:     true,
	}

	if diff := cmp.Diff(want, got, cmpBigInt); diff != "" {
		t.Errorf("unexpected filter (-want +got):\n%s", diff)
	}
}

func TestNewTransferAccountFilterFromProto(t *testing.T) {
	got, vErrs := newTransferAccountFilterFromProto(fullAccountFilter())
	if vErrs != nil {
		t.Fatalf("expected no validation errors, got %v", vErrs)
	}

	want := transfer.AccountFilter{
		AccountID:    mustBigInt(t, maxUint128),
		UserData128:  big.NewInt(42),
		Debits:       ptrTo(true),
		Credits:      ptrTo(false),
		UserData64:   1,
		UserData32:   2,
		Code:         math.MaxUint16,
		TimestampMin: 10,
		TimestampMax: 20,
		Limit:        50,
		Reversed:     true,
	}

	if diff := cmp.Diff(want, got, cmpBigInt); diff != "" {
		t.Errorf("unexpected filter (-want +got):\n%s", diff)
	}
}

func TestNewByAccountFilterFromProto_Errors(t *testing.T) {
	tests := []struct {
		name     string
		filter   *ledgerv1.AccountFilter
		wantErrs []validation.FieldError
	}{
		{
			name:   "omitted filter",
			filter: nil,
			wantErrs: []validation.FieldError{
				validation.NotAnInteger("id", "Account ID"),
			},
		},
		{
			name:   "missing account id",
			filter: &ledgerv1.AccountFilter{Limit: 10},
			wantErrs: []validation.FieldError{
				validation.NotAnInteger("id", "Account ID"),
			},
		},
		{
			name:   "malformed account id and user data 128",
			filter: &ledgerv1.AccountFilter{AccountId: "one", UserData_128: "two"},
			wantErrs: []validation.FieldError{
				validation.NotAnInteger("id", "Account ID"),
				validation.NotAnInteger("user_data_128", "User data 128"),
			},
		},
		{
			name:   "code wider than the ledger holds",
			filter: &ledgerv1.AccountFilter{AccountId: "1", Code: math.MaxUint16 + 1},
			wantErrs: []validation.FieldError{
				validation.OutOfBoundsBits("code", "Code", 16),
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, gotErrs := newBalanceFilterFromProto(tt.filter)
			if diff := cmp.Diff(tt.wantErrs, gotErrs); diff != "" {
				t.Errorf("unexpected validation errors (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(account.BalanceFilter{}, got, cmpBigInt); diff != "" {
				t.Errorf("unexpected balance filter (-want +got):\n%s", diff)
			}

			gotTransfer, gotErrs := newTransferAccountFilterFromProto(tt.filter)
			if diff := cmp.Diff(tt.wantErrs, gotErrs); diff != "" {
				t.Errorf("unexpected validation errors (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(transfer.AccountFilter{}, gotTransfer, cmpBigInt); diff != "" {
				t.Errorf("unexpected account filter (-want +got):\n%s", diff)
			}
		})
	}
}

func TestNewByAccountFilterFromProto_TriStateSides(t *testing.T) {
	tests := []struct {
		name        string
		filter      *ledgerv1.AccountFilter
		wantDebits  *bool
		wantCredits *bool
	}{
		{"neither named", &ledgerv1.AccountFilter{AccountId: "1"}, nil, nil},
		{
			"both named as false",
			&ledgerv1.AccountFilter{AccountId: "1", Debits: ptrTo(false), Credits: ptrTo(false)},
			ptrTo(false), ptrTo(false),
		},
		{
			"only debits named",
			&ledgerv1.AccountFilter{AccountId: "1", Debits: ptrTo(true)},
			ptrTo(true), nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, vErrs := newBalanceFilterFromProto(tt.filter)
			if vErrs != nil {
				t.Fatalf("expected no validation errors, got %v", vErrs)
			}

			if diff := cmp.Diff(tt.wantDebits, got.Debits); diff != "" {
				t.Errorf("unexpected debits (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(tt.wantCredits, got.Credits); diff != "" {
				t.Errorf("unexpected credits (-want +got):\n%s", diff)
			}
		})
	}
}

func TestNewByAccountFilterFromProto_DoesNotAliasRequest(t *testing.T) {
	req := &ledgerv1.AccountFilter{AccountId: "1", Debits: ptrTo(true), Credits: ptrTo(true)}

	got, vErrs := newBalanceFilterFromProto(req)
	if vErrs != nil {
		t.Fatalf("expected no validation errors, got %v", vErrs)
	}

	if got.Debits == req.Debits || got.Credits == req.Credits {
		t.Error("expected the filter to hold its own copy of the tri-state sides")
	}
}

func TestNewByAccountFilterFromProto_EmptyUserData128DisablesFilter(t *testing.T) {
	got, vErrs := newBalanceFilterFromProto(&ledgerv1.AccountFilter{AccountId: "1", UserData_128: ""})
	if vErrs != nil {
		t.Fatalf("expected no validation errors, got %v", vErrs)
	}
	if got.UserData128 != nil {
		t.Errorf("expected an empty user data 128 to disable the filter, got %s", got.UserData128)
	}

	got, vErrs = newBalanceFilterFromProto(&ledgerv1.AccountFilter{AccountId: "1", UserData_128: "0"})
	if vErrs != nil {
		t.Fatalf("expected no validation errors, got %v", vErrs)
	}
	if got.UserData128 == nil || got.UserData128.Sign() != 0 {
		t.Errorf("expected an explicit zero to be kept, got %v", got.UserData128)
	}
}

func fullQueryFilter() *ledgerv1.QueryFilter {
	return &ledgerv1.QueryFilter{
		UserData_128: maxUint128,
		UserData_64:  1,
		UserData_32:  2,
		Ledger:       700,
		Code:         math.MaxUint16,
		TimestampMin: 10,
		TimestampMax: 20,
		Limit:        50,
		Reversed:     true,
	}
}

func TestNewAccountQueryFilterFromProto(t *testing.T) {
	got, vErrs := newAccountQueryFilterFromProto(fullQueryFilter())
	if vErrs != nil {
		t.Fatalf("expected no validation errors, got %v", vErrs)
	}

	want := account.QueryFilter{
		UserData128:  mustBigInt(t, maxUint128),
		TimestampMin: 10,
		TimestampMax: 20,
		UserData64:   1,
		Ledger:       700,
		Limit:        50,
		UserData32:   2,
		Code:         math.MaxUint16,
		Reversed:     true,
	}

	if diff := cmp.Diff(want, got, cmpBigInt); diff != "" {
		t.Errorf("unexpected filter (-want +got):\n%s", diff)
	}
}

func TestNewTransferQueryFilterFromProto(t *testing.T) {
	got, vErrs := newTransferQueryFilterFromProto(fullQueryFilter())
	if vErrs != nil {
		t.Fatalf("expected no validation errors, got %v", vErrs)
	}

	want := transfer.QueryFilter{
		UserData128:  mustBigInt(t, maxUint128),
		UserData64:   1,
		UserData32:   2,
		Ledger:       700,
		Code:         math.MaxUint16,
		TimestampMin: 10,
		TimestampMax: 20,
		Limit:        50,
		Reversed:     true,
	}

	if diff := cmp.Diff(want, got, cmpBigInt); diff != "" {
		t.Errorf("unexpected filter (-want +got):\n%s", diff)
	}
}

func TestNewQueryFilterFromProto_OmittedFilterIsEmpty(t *testing.T) {
	got, vErrs := newAccountQueryFilterFromProto(nil)
	if vErrs != nil {
		t.Fatalf("expected no validation errors, got %v", vErrs)
	}
	if diff := cmp.Diff(account.QueryFilter{}, got, cmpBigInt); diff != "" {
		t.Errorf("unexpected filter (-want +got):\n%s", diff)
	}

	gotTransfer, vErrs := newTransferQueryFilterFromProto(nil)
	if vErrs != nil {
		t.Fatalf("expected no validation errors, got %v", vErrs)
	}
	if diff := cmp.Diff(transfer.QueryFilter{}, gotTransfer, cmpBigInt); diff != "" {
		t.Errorf("unexpected filter (-want +got):\n%s", diff)
	}
}

func TestNewQueryFilterFromProto_Errors(t *testing.T) {
	tests := []struct {
		name     string
		filter   *ledgerv1.QueryFilter
		wantErrs []validation.FieldError
	}{
		{
			name:   "malformed user data 128",
			filter: &ledgerv1.QueryFilter{UserData_128: "nope"},
			wantErrs: []validation.FieldError{
				validation.NotAnInteger("user_data_128", "User data 128"),
			},
		},
		{
			name:   "code wider than the ledger holds",
			filter: &ledgerv1.QueryFilter{Code: math.MaxUint32},
			wantErrs: []validation.FieldError{
				validation.OutOfBoundsBits("code", "Code", 16),
			},
		},
		{
			name:   "every malformed field is reported at once",
			filter: &ledgerv1.QueryFilter{UserData_128: "nope", Code: math.MaxUint16 + 1},
			wantErrs: []validation.FieldError{
				validation.NotAnInteger("user_data_128", "User data 128"),
				validation.OutOfBoundsBits("code", "Code", 16),
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, gotErrs := newAccountQueryFilterFromProto(tt.filter)
			if diff := cmp.Diff(tt.wantErrs, gotErrs); diff != "" {
				t.Errorf("unexpected validation errors (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(account.QueryFilter{}, got, cmpBigInt); diff != "" {
				t.Errorf("unexpected filter (-want +got):\n%s", diff)
			}

			gotTransfer, gotErrs := newTransferQueryFilterFromProto(tt.filter)
			if diff := cmp.Diff(tt.wantErrs, gotErrs); diff != "" {
				t.Errorf("unexpected validation errors (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(transfer.QueryFilter{}, gotTransfer, cmpBigInt); diff != "" {
				t.Errorf("unexpected filter (-want +got):\n%s", diff)
			}
		})
	}
}

func TestParseCode(t *testing.T) {
	tests := []struct {
		name    string
		raw     uint32
		want    uint16
		wantErr *validation.FieldError
	}{
		{name: "zero", raw: 0, want: 0},
		{name: "widest the ledger holds", raw: math.MaxUint16, want: math.MaxUint16},
		{
			name:    "one past the widest",
			raw:     math.MaxUint16 + 1,
			wantErr: ptrTo(validation.OutOfBoundsBits("code", "Code", 16)),
		},
		{
			name:    "widest a uint32 holds",
			raw:     math.MaxUint32,
			wantErr: ptrTo(validation.OutOfBoundsBits("code", "Code", 16)),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, gotErr := parseCode(tt.raw, "code", "Code")

			if diff := cmp.Diff(tt.wantErr, gotErr); diff != "" {
				t.Errorf("unexpected validation error (-want +got):\n%s", diff)
			}
			if got != tt.want {
				t.Errorf("expected code %d, got %d", tt.want, got)
			}
		})
	}
}

func TestParseBigInt(t *testing.T) {
	tests := []struct {
		name    string
		raw     string
		want    *big.Int
		wantErr *validation.FieldError
	}{
		{name: "zero", raw: "0", want: big.NewInt(0)},
		{name: "widest the ledger holds", raw: maxUint128, want: mustBigInt(t, maxUint128)},
		{
			name: "negative parses",
			raw:  "-1",
			want: big.NewInt(-1),
		},
		{
			name: "wider than the ledger holds parses",
			raw:  "680564733841876926926749214863536422910",
			want: mustBigInt(t, "680564733841876926926749214863536422910"),
		},
		{name: "empty", raw: "", wantErr: ptrTo(validation.NotAnInteger("id", "ID"))},
		{name: "not a number", raw: "abc", wantErr: ptrTo(validation.NotAnInteger("id", "ID"))},
		{name: "hexadecimal", raw: "0x2a", wantErr: ptrTo(validation.NotAnInteger("id", "ID"))},
		{name: "fractional", raw: "1.5", wantErr: ptrTo(validation.NotAnInteger("id", "ID"))},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, gotErr := parseBigInt(tt.raw, "id", "ID")

			if diff := cmp.Diff(tt.wantErr, gotErr); diff != "" {
				t.Errorf("unexpected validation error (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(tt.want, got, cmpBigInt); diff != "" {
				t.Errorf("unexpected value (-want +got):\n%s", diff)
			}
		})
	}
}
