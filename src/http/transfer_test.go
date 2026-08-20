package http

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"ledger-beetle/transfer"
)

func TestTransferHandler_Create(t *testing.T) {
	type expectedValidationErr struct {
		index int
		field string
		key   string
	}

	transfers := []transfer.Transfer{baseTransfer(1), baseTransfer(2)}
	tests := []struct {
		name             string
		body             io.Reader
		mockFn           func() (transfer.CreateResult, error)
		expectedCode     int
		expectedKey      string
		expectedValidErr *expectedValidationErr
		expectedRes      *CreateTransferResponse
	}{
		{
			name: "successfully creates transfers",
			body: func() io.Reader {
				ud128 := transfers[0].UserData128.String()
				ud64 := transfers[0].UserData64
				ud32 := transfers[0].UserData32
				ledger := transfers[0].Ledger
				code := transfers[0].Code

				jb, _ := json.Marshal([]CreateTransferRequest{
					{
						UserData128: &ud128,
						UserData64:  &ud64,
						UserData32:  &ud32,
						Ledger:      &ledger,
						Code:        &code,
					},
					{
						UserData128: &ud128,
						UserData64:  &ud64,
						UserData32:  &ud32,
						Ledger:      &ledger,
						Code:        &code,
					},
				})
				return bytes.NewBuffer(jb)
			}(),
			mockFn: func() (transfer.CreateResult, error) {
				return transfer.CreateResult{
					Created: []transfer.Transfer{transfers[0]},
					Failed: []transfer.CreateFailure{
						{Index: 1, Key: "transfer_exists", Msg: "a transfer already exists with this id"},
					},
				}, nil
			},
			expectedCode:     http.StatusCreated,
			expectedValidErr: nil,
			expectedRes: &CreateTransferResponse{
				Created: []Transfer{
					newTransferFromService(transfers[0]),
				},
				Failed: []CreateFailure{
					{Index: 1, Key: "transfer_exists", Message: "a transfer already exists with this id"},
				},
			},
		},
		{
			name:             "handles an unknown data field error",
			body:             strings.NewReader("[{\"code\": 1, \"ledger\": 1, \"unknown\": 1}]"),
			mockFn:           nil,
			expectedCode:     http.StatusBadRequest,
			expectedKey:      "invalid_request",
			expectedValidErr: nil,
			expectedRes:      nil,
		},
		{
			name: "handles a DebitAccountID conversion error",
			body: func() io.Reader {
				debAccID := "abc"
				jb, _ := json.Marshal([]CreateTransferRequest{
					{DebitAccountID: &debAccID},
				})
				return bytes.NewBuffer(jb)
			}(),
			mockFn:           nil,
			expectedCode:     http.StatusUnprocessableEntity,
			expectedKey:      "validation_error",
			expectedValidErr: &expectedValidationErr{index: 0, field: "debit_account_id", key: "invalid_debit_account_id"},
			expectedRes:      nil,
		},
		{
			name: "handles a negative DebitAccountID",
			body: func() io.Reader {
				debAccID := "-1"
				jb, _ := json.Marshal([]CreateTransferRequest{
					{DebitAccountID: &debAccID},
				})
				return bytes.NewBuffer(jb)
			}(),
			mockFn:           nil,
			expectedCode:     http.StatusUnprocessableEntity,
			expectedKey:      "validation_error",
			expectedValidErr: &expectedValidationErr{index: 0, field: "debit_account_id", key: "negative_debit_account_id"},
			expectedRes:      nil,
		},
		{
			name: "handles a DebitAccountID exceeding 128 bits",
			body: func() io.Reader {
				debAccID := new(big.Int).Lsh(big.NewInt(1), 128).String()
				jb, _ := json.Marshal([]CreateTransferRequest{
					{DebitAccountID: &debAccID},
				})
				return bytes.NewBuffer(jb)
			}(),
			mockFn:           nil,
			expectedCode:     http.StatusUnprocessableEntity,
			expectedKey:      "validation_error",
			expectedValidErr: &expectedValidationErr{index: 0, field: "debit_account_id", key: "out_of_bounds_debit_account_id"},
			expectedRes:      nil,
		},
		{
			name: "handles a CreditAccountID conversion error",
			body: func() io.Reader {
				credAccID := "abc"
				jb, _ := json.Marshal([]CreateTransferRequest{
					{CreditAccountID: &credAccID},
				})
				return bytes.NewBuffer(jb)
			}(),
			mockFn:           nil,
			expectedCode:     http.StatusUnprocessableEntity,
			expectedKey:      "validation_error",
			expectedValidErr: &expectedValidationErr{index: 0, field: "credit_account_id", key: "invalid_credit_account_id"},
			expectedRes:      nil,
		},
		{
			name: "handles a negative CreditAccountID",
			body: func() io.Reader {
				credAccID := "-1"
				jb, _ := json.Marshal([]CreateTransferRequest{
					{CreditAccountID: &credAccID},
				})
				return bytes.NewBuffer(jb)
			}(),
			mockFn:           nil,
			expectedCode:     http.StatusUnprocessableEntity,
			expectedKey:      "validation_error",
			expectedValidErr: &expectedValidationErr{index: 0, field: "credit_account_id", key: "negative_credit_account_id"},
			expectedRes:      nil,
		},
		{
			name: "handles a CreditAccountID exceeding 128 bits",
			body: func() io.Reader {
				credAccID := new(big.Int).Lsh(big.NewInt(1), 128).String()
				jb, _ := json.Marshal([]CreateTransferRequest{
					{CreditAccountID: &credAccID},
				})
				return bytes.NewBuffer(jb)
			}(),
			mockFn:           nil,
			expectedCode:     http.StatusUnprocessableEntity,
			expectedKey:      "validation_error",
			expectedValidErr: &expectedValidationErr{index: 0, field: "credit_account_id", key: "out_of_bounds_credit_account_id"},
			expectedRes:      nil,
		},
		{
			name: "handles an Amount conversion error",
			body: func() io.Reader {
				amount := "abc"
				jb, _ := json.Marshal([]CreateTransferRequest{
					{Amount: &amount},
				})
				return bytes.NewBuffer(jb)
			}(),
			mockFn:           nil,
			expectedCode:     http.StatusUnprocessableEntity,
			expectedKey:      "validation_error",
			expectedValidErr: &expectedValidationErr{index: 0, field: "amount", key: "invalid_amount"},
			expectedRes:      nil,
		},
		{
			name: "handles a negative Amount",
			body: func() io.Reader {
				amount := "-1"
				jb, _ := json.Marshal([]CreateTransferRequest{
					{Amount: &amount},
				})
				return bytes.NewBuffer(jb)
			}(),
			mockFn:           nil,
			expectedCode:     http.StatusUnprocessableEntity,
			expectedKey:      "validation_error",
			expectedValidErr: &expectedValidationErr{index: 0, field: "amount", key: "negative_amount"},
			expectedRes:      nil,
		},
		{
			name: "handles an Amount exceeding 128 bits",
			body: func() io.Reader {
				amount := new(big.Int).Lsh(big.NewInt(1), 128).String()
				jb, _ := json.Marshal([]CreateTransferRequest{
					{Amount: &amount},
				})
				return bytes.NewBuffer(jb)
			}(),
			mockFn:           nil,
			expectedCode:     http.StatusUnprocessableEntity,
			expectedKey:      "validation_error",
			expectedValidErr: &expectedValidationErr{index: 0, field: "amount", key: "out_of_bounds_amount"},
			expectedRes:      nil,
		},
		{
			name: "handles a PendingID conversion error",
			body: func() io.Reader {
				pendingID := "abc"
				jb, _ := json.Marshal([]CreateTransferRequest{
					{PendingID: &pendingID},
				})
				return bytes.NewBuffer(jb)
			}(),
			mockFn:           nil,
			expectedCode:     http.StatusUnprocessableEntity,
			expectedKey:      "validation_error",
			expectedValidErr: &expectedValidationErr{index: 0, field: "pending_id", key: "invalid_pending_id"},
			expectedRes:      nil,
		},
		{
			name: "handles a negative PendingID",
			body: func() io.Reader {
				pendingID := "-1"
				jb, _ := json.Marshal([]CreateTransferRequest{
					{PendingID: &pendingID},
				})
				return bytes.NewBuffer(jb)
			}(),
			mockFn:           nil,
			expectedCode:     http.StatusUnprocessableEntity,
			expectedKey:      "validation_error",
			expectedValidErr: &expectedValidationErr{index: 0, field: "pending_id", key: "negative_pending_id"},
			expectedRes:      nil,
		},
		{
			name: "handles a PendingID exceeding 128 bits",
			body: func() io.Reader {
				pendingID := new(big.Int).Lsh(big.NewInt(1), 128).String()
				jb, _ := json.Marshal([]CreateTransferRequest{
					{PendingID: &pendingID},
				})
				return bytes.NewBuffer(jb)
			}(),
			mockFn:           nil,
			expectedCode:     http.StatusUnprocessableEntity,
			expectedKey:      "validation_error",
			expectedValidErr: &expectedValidationErr{index: 0, field: "pending_id", key: "out_of_bounds_pending_id"},
			expectedRes:      nil,
		},
		{
			name: "handles a UserData128 conversion error",
			body: func() io.Reader {
				ud128 := "abc"
				jb, _ := json.Marshal([]CreateTransferRequest{
					{UserData128: &ud128},
				})
				return bytes.NewBuffer(jb)
			}(),
			mockFn:           nil,
			expectedCode:     http.StatusUnprocessableEntity,
			expectedKey:      "validation_error",
			expectedValidErr: &expectedValidationErr{index: 0, field: "user_data_128", key: "invalid_user_data_128"},
			expectedRes:      nil,
		},
		{
			name: "handles a negative UserData128",
			body: func() io.Reader {
				ud128 := "-1"
				jb, _ := json.Marshal([]CreateTransferRequest{
					{UserData128: &ud128},
				})
				return bytes.NewBuffer(jb)
			}(),
			mockFn:           nil,
			expectedCode:     http.StatusUnprocessableEntity,
			expectedKey:      "validation_error",
			expectedValidErr: &expectedValidationErr{index: 0, field: "user_data_128", key: "negative_user_data_128"},
			expectedRes:      nil,
		},
		{
			name: "handles a UserData128 exceeding 128 bits",
			body: func() io.Reader {
				ud128 := new(big.Int).Lsh(big.NewInt(1), 128).String()
				jb, _ := json.Marshal([]CreateTransferRequest{
					{UserData128: &ud128},
				})
				return bytes.NewBuffer(jb)
			}(),
			mockFn:           nil,
			expectedCode:     http.StatusUnprocessableEntity,
			expectedKey:      "validation_error",
			expectedValidErr: &expectedValidationErr{index: 0, field: "user_data_128", key: "out_of_bounds_user_data_128"},
			expectedRes:      nil,
		},
		{
			name: "a validation error in a later batch item reports its original index",
			body: func() io.Reader {
				ledger := uint32(1)
				code := uint16(1)
				amount := "10"
				badAmount := "not-a-number"
				jb, _ := json.Marshal([]CreateTransferRequest{
					{Amount: &amount, Ledger: &ledger, Code: &code},
					{Amount: &amount, Ledger: &ledger, Code: &code},
					{Amount: &badAmount, Ledger: &ledger, Code: &code},
				})
				return bytes.NewBuffer(jb)
			}(),
			mockFn:           nil,
			expectedCode:     http.StatusUnprocessableEntity,
			expectedKey:      "validation_error",
			expectedValidErr: &expectedValidationErr{index: 2, field: "amount", key: "invalid_amount"},
			expectedRes:      nil,
		},
		{
			name: "handles a service error",
			body: func() io.Reader {
				jb, _ := json.Marshal([]CreateTransferRequest{})
				return bytes.NewBuffer(jb)
			}(),
			mockFn: func() (transfer.CreateResult, error) {
				return transfer.CreateResult{}, errors.New("service error")
			},
			expectedCode:     http.StatusInternalServerError,
			expectedKey:      "server_error",
			expectedValidErr: nil,
			expectedRes:      nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newTransferHandler(mockTransferService{createMock: tt.mockFn})

			r := httptest.NewRequest(http.MethodPost, "/transfer", tt.body)
			r.Header.Set("Content-Type", "application/json")

			res, err := h.Create(r)

			if tt.expectedRes != nil {
				if res.Code != tt.expectedCode {
					t.Errorf("expected code %d, got %d", tt.expectedCode, res.Code)
				}
				if diff := cmp.Diff(*tt.expectedRes, res.Data); diff != "" {
					t.Errorf("mismatch (-want +got):\n%s", diff)
				}
			} else {
				var he *handlerError
				if !errors.As(err, &he) {
					t.Fatalf("error is not a handlerError: %v", err)
				}
				if he.code != tt.expectedCode {
					t.Errorf("expected code %d, got %d", tt.expectedCode, he.code)
				}
				if he.key != tt.expectedKey {
					t.Errorf("expected key %q, got %q", tt.expectedKey, he.key)
				}
				if tt.expectedValidErr != nil {
					var found bool
					for _, vErr := range he.validationErrors {
						if vErr.Index == tt.expectedValidErr.index &&
							vErr.Field == tt.expectedValidErr.field &&
							vErr.Key == tt.expectedValidErr.key {
							found = true
							break
						}
					}
					if !found {
						t.Errorf(
							"expected validation error %+v not found in errors %+v",
							tt.expectedValidErr,
							he.validationErrors,
						)
					}
				} else if he.validationErrors != nil {
					t.Errorf("expected no validation errors, got %+v", he.validationErrors)
				}
			}
		})
	}
}

// TestTransferFlags_RoundTrip guards against toUint16 and
// transferFlagsFromUint16 drifting apart (e.g. a bit position changed in one
// but not the other) by checking every possible TransferFlags value survives
// an encode/decode round trip.
func TestTransferFlags_RoundTrip(t *testing.T) {
	n := reflect.TypeOf(TransferFlags{}).NumField()
	for i := range 1 << n {
		var f TransferFlags
		v := reflect.ValueOf(&f).Elem()
		for j := range n {
			v.Field(j).SetBool(i&(1<<j) != 0)
		}
		if got := transferFlagsFromUint16(f.toUint16()); got != f {
			t.Errorf("round trip mismatch for %+v: got %+v", f, got)
		}
	}
}

func TestNewTransferFromService(t *testing.T) {
	now := uint64(time.Now().Unix())
	tx := transfer.Transfer{
		ID:              big.NewInt(1),
		DebitAccountID:  big.NewInt(2),
		CreditAccountID: big.NewInt(3),
		Amount:          big.NewInt(123),
		PendingID:       big.NewInt(4),
		UserData128:     big.NewInt(0),
		UserData64:      uint64(42),
		UserData32:      uint32(10),
		Timeout:         uint32(1000),
		Ledger:          uint32(5),
		Code:            uint16(1),
		Flags:           uint16(2),
		Timestamp:       now,
	}
	got := newTransferFromService(tx)
	want := Transfer{
		ID:              "1",
		DebitAccountID:  "2",
		CreditAccountID: "3",
		Amount:          "123",
		PendingID:       "4",
		UserData128:     "0",
		UserData64:      42,
		UserData32:      10,
		Timeout:         1000,
		Ledger:          5,
		Code:            1,
		Flags:           TransferFlags{Pending: true},
		Timestamp:       now,
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("mismatch (-want +got):\n%s", diff)
	}
}

func TestCreateTransferRequest_Parse(t *testing.T) {
	ledger := uint32(7)
	code := uint16(3)
	req := CreateTransferRequest{
		Ledger: &ledger,
		Code:   &code,
		Flags:  TransferFlags{Pending: true, BalancingCredit: true},
	}

	got, vErrs := req.parse()
	if vErrs != nil {
		t.Fatalf("got validation errors %+v, want none", vErrs)
	}
	if got.Ledger != 7 {
		t.Errorf("got ledger %d, want 7", got.Ledger)
	}
	if got.Code != 3 {
		t.Errorf("got code %d, want 3", got.Code)
	}

	wantFlags := TransferFlags{Pending: true, BalancingCredit: true}.toUint16()
	if got.Flags != wantFlags {
		t.Errorf("got flags %016b, want %016b", got.Flags, wantFlags)
	}
}

func TestCreateTransferRequest_Parse_omittedAccountIDs(t *testing.T) {
	// debit_account_id/credit_account_id are optional: a
	// post_pending_transfer/void_pending_transfer inherits them from the
	// referenced pending transfer. Omitting them must parse cleanly (nil,
	// no validation error) rather than fail - the repository layer is
	// responsible for defaulting the nils before they reach TigerBeetle.
	pendingID := "4"
	req := CreateTransferRequest{
		PendingID: &pendingID,
		Flags:     TransferFlags{PostPendingTransfer: true},
	}

	got, vErrs := req.parse()
	if vErrs != nil {
		t.Fatalf("got validation errors %+v, want none", vErrs)
	}
	if got.DebitAccountID != nil {
		t.Errorf("got DebitAccountID %v, want nil", got.DebitAccountID)
	}
	if got.CreditAccountID != nil {
		t.Errorf("got CreditAccountID %v, want nil", got.CreditAccountID)
	}
}

func TestTransferFlags_ToUint16(t *testing.T) {
	tests := []struct {
		name  string
		flags TransferFlags
		want  uint16
	}{
		{name: "no flags", flags: TransferFlags{}, want: 0},
		{name: "linked", flags: TransferFlags{Linked: true}, want: 1 << 0},
		{name: "pending", flags: TransferFlags{Pending: true}, want: 1 << 1},
		{name: "post pending transfer", flags: TransferFlags{PostPendingTransfer: true}, want: 1 << 2},
		{name: "void pending transfer", flags: TransferFlags{VoidPendingTransfer: true}, want: 1 << 3},
		{name: "balancing debit", flags: TransferFlags{BalancingDebit: true}, want: 1 << 4},
		{name: "balancing credit", flags: TransferFlags{BalancingCredit: true}, want: 1 << 5},
		{name: "closing debit", flags: TransferFlags{ClosingDebit: true}, want: 1 << 6},
		{name: "closing credit", flags: TransferFlags{ClosingCredit: true}, want: 1 << 7},
		{
			name: "all flags combined",
			flags: TransferFlags{
				Linked:              true,
				Pending:             true,
				PostPendingTransfer: true,
				VoidPendingTransfer: true,
				BalancingDebit:      true,
				BalancingCredit:     true,
				ClosingDebit:        true,
				ClosingCredit:       true,
			},
			want: 1<<0 | 1<<1 | 1<<2 | 1<<3 | 1<<4 | 1<<5 | 1<<6 | 1<<7,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.flags.toUint16(); got != tt.want {
				t.Errorf("got %016b, want %016b", got, tt.want)
			}
		})
	}
}

func TestTransferFlagsFromUint16(t *testing.T) {
	tests := []struct {
		name  string
		flags uint16
		want  TransferFlags
	}{
		{name: "no flags", flags: 0, want: TransferFlags{}},
		{name: "linked", flags: 1 << 0, want: TransferFlags{Linked: true}},
		{name: "pending", flags: 1 << 1, want: TransferFlags{Pending: true}},
		{name: "post pending transfer", flags: 1 << 2, want: TransferFlags{PostPendingTransfer: true}},
		{name: "void pending transfer", flags: 1 << 3, want: TransferFlags{VoidPendingTransfer: true}},
		{name: "balancing debit", flags: 1 << 4, want: TransferFlags{BalancingDebit: true}},
		{name: "balancing credit", flags: 1 << 5, want: TransferFlags{BalancingCredit: true}},
		{name: "closing debit", flags: 1 << 6, want: TransferFlags{ClosingDebit: true}},
		{name: "closing credit", flags: 1 << 7, want: TransferFlags{ClosingCredit: true}},
		{name: "the imported bit is ignored", flags: 1 << 8, want: TransferFlags{}},
		{
			name:  "all supported flags combined",
			flags: 1<<0 | 1<<1 | 1<<2 | 1<<3 | 1<<4 | 1<<5 | 1<<6 | 1<<7,
			want: TransferFlags{
				Linked:              true,
				Pending:             true,
				PostPendingTransfer: true,
				VoidPendingTransfer: true,
				BalancingDebit:      true,
				BalancingCredit:     true,
				ClosingDebit:        true,
				ClosingCredit:       true,
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := transferFlagsFromUint16(tt.flags); got != tt.want {
				t.Errorf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestTransferHandler_List(t *testing.T) {
	tests := []struct {
		name         string
		queryIDs     []string
		mockFn       func([]*big.Int) ([]transfer.Transfer, error)
		expectedCode int
		expectedKey  string
		expectedRes  []Transfer
	}{
		{
			name:     "returns transfers",
			queryIDs: []string{"1", "2"},
			mockFn: func(_ []*big.Int) ([]transfer.Transfer, error) {
				return []transfer.Transfer{baseTransfer(1), baseTransfer(2)}, nil
			},
			expectedCode: http.StatusOK,
			expectedRes: []Transfer{
				newTransferFromService(baseTransfer(1)),
				newTransferFromService(baseTransfer(2)),
			},
		},
		{
			name:         "returns an empty response for no result",
			queryIDs:     []string{"1"},
			mockFn:       func(_ []*big.Int) ([]transfer.Transfer, error) { return []transfer.Transfer{}, nil },
			expectedCode: http.StatusOK,
			expectedRes:  []Transfer{},
		},
		{
			name:         "returns a bad request for no ids",
			queryIDs:     []string{},
			mockFn:       nil,
			expectedCode: http.StatusBadRequest,
			expectedKey:  "missing_id",
		},
		{
			name:         "returns a bad request for spaces instead of ids",
			queryIDs:     []string{"  ,  "},
			mockFn:       nil,
			expectedCode: http.StatusBadRequest,
			expectedKey:  "missing_id",
		},
		{
			name:         "returns a bad request for invalid ids",
			queryIDs:     []string{"invalid"},
			mockFn:       nil,
			expectedCode: http.StatusBadRequest,
			expectedKey:  "invalid_id",
		},
		{
			name:         "returns a bad request for a negative id",
			queryIDs:     []string{"-1"},
			mockFn:       nil,
			expectedCode: http.StatusBadRequest,
			expectedKey:  "negative_id",
		},
		{
			name:         "returns a bad request for an id exceeding 128 bits",
			queryIDs:     []string{new(big.Int).Lsh(big.NewInt(1), 128).String()},
			mockFn:       nil,
			expectedCode: http.StatusBadRequest,
			expectedKey:  "out_of_bounds_id",
		},
		{
			name:     "returns an internal server error on a service error",
			queryIDs: []string{"1"},
			mockFn: func(_ []*big.Int) ([]transfer.Transfer, error) {
				return []transfer.Transfer{}, errors.New("service error")
			},
			expectedCode: http.StatusInternalServerError,
			expectedKey:  "server_error",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newTransferHandler(mockTransferService{listMock: tt.mockFn})

			r := httptest.NewRequest(http.MethodGet, "/transfer", nil)
			q := r.URL.Query()
			q.Set("id", strings.Join(tt.queryIDs, ","))
			r.URL.RawQuery = q.Encode()

			res, err := h.List(r)

			if tt.expectedRes != nil {
				if res.Code != tt.expectedCode {
					t.Errorf("expected code %d, got %d", tt.expectedCode, res.Code)
				}
				if diff := cmp.Diff(tt.expectedRes, res.Data); diff != "" {
					t.Errorf("mismatch (-want +got):\n%s", diff)
				}
			} else {
				var he *handlerError
				if !errors.As(err, &he) {
					t.Fatalf("error is not a handlerError: %v", err)
				}
				if he.code != tt.expectedCode {
					t.Errorf("expected code %d, got %d", tt.expectedCode, he.code)
				}
				if he.key != tt.expectedKey {
					t.Errorf("expected key %s, got %s", tt.expectedKey, he.key)
				}
			}
		})
	}
}

var baseTransfer = func(id int64) transfer.Transfer {
	return transfer.Transfer{
		ID:              big.NewInt(id),
		DebitAccountID:  big.NewInt(2),
		CreditAccountID: big.NewInt(3),
		Amount:          big.NewInt(123),
		PendingID:       big.NewInt(4),
		UserData128:     big.NewInt(0),
		UserData64:      uint64(42),
		UserData32:      uint32(10),
		Timeout:         uint32(1000),
		Ledger:          uint32(5),
		Code:            uint16(1),
		Flags:           uint16(2),
		Timestamp:       uint64(time.Now().Unix()),
	}
}

func TestListByAccountRequest_Parse(t *testing.T) {
	t.Run("a full query is parsed", func(t *testing.T) {
		got, vErrs := ListByAccountRequest{
			AccountID:    "42",
			UserData128:  "43",
			UserData64:   "44",
			UserData32:   "45",
			Code:         "46",
			TimestampMin: "47",
			TimestampMax: "48",
			Limit:        "49",
			Debits:       "true",
			Credits:      "false",
			Reversed:     "1",
		}.parse()
		if vErrs != nil {
			t.Fatalf("expected no validation errors, got %v", vErrs)
		}

		if got.AccountID.Cmp(big.NewInt(42)) != 0 {
			t.Errorf("expected AccountID 42, got %s", got.AccountID)
		}
		if got.UserData128.Cmp(big.NewInt(43)) != 0 {
			t.Errorf("expected UserData128 43, got %s", got.UserData128)
		}
		if got.UserData64 != 44 {
			t.Errorf("expected UserData64 44, got %d", got.UserData64)
		}
		if got.UserData32 != 45 {
			t.Errorf("expected UserData32 45, got %d", got.UserData32)
		}
		if got.Code != 46 {
			t.Errorf("expected Code 46, got %d", got.Code)
		}
		if got.TimestampMin != 47 {
			t.Errorf("expected TimestampMin 47, got %d", got.TimestampMin)
		}
		if got.TimestampMax != 48 {
			t.Errorf("expected TimestampMax 48, got %d", got.TimestampMax)
		}
		if got.Limit != 49 {
			t.Errorf("expected Limit 49, got %d", got.Limit)
		}
		if !got.Debits || got.Credits || !got.Reversed {
			t.Errorf("expected debits+reversed only, got debits=%t credits=%t reversed=%t", got.Debits, got.Credits, got.Reversed)
		}
	})

	t.Run("omitted filters are left disabled", func(t *testing.T) {
		got, vErrs := ListByAccountRequest{AccountID: "1"}.parse()
		if vErrs != nil {
			t.Fatalf("expected no validation errors, got %v", vErrs)
		}
		if got.UserData128 != nil {
			t.Errorf("expected a nil UserData128, got %s", got.UserData128)
		}
		if got.UserData64 != 0 || got.UserData32 != 0 || got.Code != 0 {
			t.Error("expected the user data and code filters to stay zero")
		}
		if got.TimestampMin != 0 || got.TimestampMax != 0 {
			t.Error("expected the timestamp filters to stay zero")
		}
		if got.Reversed {
			t.Error("expected reversed to default to false")
		}
	})

	t.Run("debits and credits default to both when neither is named", func(t *testing.T) {
		got, vErrs := ListByAccountRequest{AccountID: "1"}.parse()
		if vErrs != nil {
			t.Fatalf("expected no validation errors, got %v", vErrs)
		}
		if !got.Debits || !got.Credits {
			t.Errorf("expected both sides, got debits=%t credits=%t", got.Debits, got.Credits)
		}
	})

	t.Run("naming one side does not default the other", func(t *testing.T) {
		tests := []struct {
			name            string
			req             ListByAccountRequest
			debits, credits bool
		}{
			{"debits only", ListByAccountRequest{AccountID: "1", Debits: "true"}, true, false},
			{"credits only", ListByAccountRequest{AccountID: "1", Credits: "true"}, false, true},
			{"debits explicitly off", ListByAccountRequest{AccountID: "1", Debits: "false"}, false, false},
			{"both explicitly off", ListByAccountRequest{AccountID: "1", Debits: "false", Credits: "false"}, false, false},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				got, vErrs := tt.req.parse()
				if vErrs != nil {
					t.Fatalf("expected no validation errors, got %v", vErrs)
				}
				if got.Debits != tt.debits || got.Credits != tt.credits {
					t.Errorf(
						"expected debits=%t credits=%t, got debits=%t credits=%t",
						tt.debits, tt.credits, got.Debits, got.Credits,
					)
				}
			})
		}
	})

	t.Run("an absent or zero limit falls back to the default", func(t *testing.T) {
		for _, raw := range []string{"", "0"} {
			got, vErrs := ListByAccountRequest{AccountID: "1", Limit: raw}.parse()
			if vErrs != nil {
				t.Fatalf("expected no validation errors for limit %q, got %v", raw, vErrs)
			}
			if got.Limit != defaultTransferListLimit {
				t.Errorf("expected limit %d for %q, got %d", defaultTransferListLimit, raw, got.Limit)
			}
		}
	})

	t.Run("a limit above the cap is rejected rather than capped", func(t *testing.T) {
		for _, raw := range []string{"8190", "100000", "4294967295"} {
			got, vErrs := ListByAccountRequest{AccountID: "1", Limit: raw}.parse()
			if got != nil {
				t.Errorf("expected no filter for limit %q, got %+v", raw, got)
			}
			if len(vErrs) != 1 {
				t.Fatalf("expected 1 validation error for limit %q, got %d: %v", raw, len(vErrs), vErrs)
			}
			if vErrs[0].Field != "limit" || vErrs[0].Key != "out_of_bounds_limit" {
				t.Errorf("expected an out_of_bounds_limit error on limit, got %+v", vErrs[0])
			}
		}
	})

	t.Run("a limit at the cap is left alone", func(t *testing.T) {
		got, vErrs := ListByAccountRequest{AccountID: "1", Limit: "8189"}.parse()
		if vErrs != nil {
			t.Fatalf("expected no validation errors, got %v", vErrs)
		}
		if got.Limit != transfer.MaxFilterLimit {
			t.Errorf("expected limit %d, got %d", transfer.MaxFilterLimit, got.Limit)
		}
	})

	t.Run("a limit below the cap is passed through untouched", func(t *testing.T) {
		got, vErrs := ListByAccountRequest{AccountID: "1", Limit: "7"}.parse()
		if vErrs != nil {
			t.Fatalf("expected no validation errors, got %v", vErrs)
		}
		if got.Limit != 7 {
			t.Errorf("expected limit 7, got %d", got.Limit)
		}
	})

	t.Run("an inverted timestamp range is accepted", func(t *testing.T) {
		got, vErrs := ListByAccountRequest{AccountID: "1", TimestampMin: "10", TimestampMax: "5"}.parse()
		if vErrs != nil {
			t.Fatalf("expected no validation errors, got %v", vErrs)
		}
		if got.TimestampMin != 10 || got.TimestampMax != 5 {
			t.Errorf("expected the range left as-is, got min=%d max=%d", got.TimestampMin, got.TimestampMax)
		}
	})

	t.Run("invalid values are rejected", func(t *testing.T) {
		tests := []struct {
			name  string
			req   ListByAccountRequest
			field string
			key   string
		}{
			{"non-numeric id", ListByAccountRequest{AccountID: "abc"}, "id", "invalid_id"},
			{"negative id", ListByAccountRequest{AccountID: "-1"}, "id", "negative_id"},
			{"empty id", ListByAccountRequest{AccountID: ""}, "id", "invalid_id"},
			{"zero id", ListByAccountRequest{AccountID: "0"}, "id", "missing_id"},
			{
				"id over 128 bits",
				ListByAccountRequest{AccountID: new(big.Int).Lsh(big.NewInt(1), 128).String()},
				"id", "out_of_bounds_id",
			},
			{
				"non-numeric user_data_128",
				ListByAccountRequest{AccountID: "1", UserData128: "abc"},
				"user_data_128", "invalid_user_data_128",
			},
			{
				"user_data_128 over 128 bits",
				ListByAccountRequest{AccountID: "1", UserData128: new(big.Int).Lsh(big.NewInt(1), 128).String()},
				"user_data_128", "out_of_bounds_user_data_128",
			},
			{"non-numeric user_data_64", ListByAccountRequest{AccountID: "1", UserData64: "abc"}, "user_data_64", "invalid_user_data_64"},
			{"negative user_data_64", ListByAccountRequest{AccountID: "1", UserData64: "-1"}, "user_data_64", "invalid_user_data_64"},
			{"oversized user_data_32", ListByAccountRequest{AccountID: "1", UserData32: "4294967296"}, "user_data_32", "invalid_user_data_32"},
			{"oversized code", ListByAccountRequest{AccountID: "1", Code: "65536"}, "code", "invalid_code"},
			{"non-numeric timestamp_min", ListByAccountRequest{AccountID: "1", TimestampMin: "abc"}, "timestamp_min", "invalid_timestamp_min"},
			{"non-numeric timestamp_max", ListByAccountRequest{AccountID: "1", TimestampMax: "abc"}, "timestamp_max", "invalid_timestamp_max"},
			{"limit past uint32", ListByAccountRequest{AccountID: "1", Limit: "4294967296"}, "limit", "invalid_limit"},
			{"limit past the batch cap", ListByAccountRequest{AccountID: "1", Limit: "8190"}, "limit", "out_of_bounds_limit"},
			{"non-boolean debits", ListByAccountRequest{AccountID: "1", Debits: "yes please"}, "debits", "invalid_debits"},
			{"non-boolean credits", ListByAccountRequest{AccountID: "1", Credits: "maybe"}, "credits", "invalid_credits"},
			{"non-boolean reversed", ListByAccountRequest{AccountID: "1", Reversed: "nope"}, "reversed", "invalid_reversed"},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				got, vErrs := tt.req.parse()
				if got != nil {
					t.Errorf("expected no filter, got %+v", got)
				}
				if len(vErrs) != 1 {
					t.Fatalf("expected 1 validation error, got %d: %v", len(vErrs), vErrs)
				}
				if vErrs[0].Field != tt.field {
					t.Errorf("expected field %s, got %s", tt.field, vErrs[0].Field)
				}
				if vErrs[0].Key != tt.key {
					t.Errorf("expected key %s, got %s", tt.key, vErrs[0].Key)
				}
			})
		}
	})

	t.Run("every failure is collected, not just the first", func(t *testing.T) {
		_, vErrs := ListByAccountRequest{
			AccountID: "abc",
			Code:      "not a number",
			Limit:     "nope",
			Reversed:  "perhaps",
		}.parse()

		gotKeys := make([]string, 0, len(vErrs))
		for _, vErr := range vErrs {
			gotKeys = append(gotKeys, vErr.Key)
		}
		wantKeys := []string{"invalid_id", "invalid_code", "invalid_limit", "invalid_reversed"}
		if diff := cmp.Diff(wantKeys, gotKeys); diff != "" {
			t.Errorf("mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("an over-cap limit is aggregated with the other failures", func(t *testing.T) {
		_, vErrs := ListByAccountRequest{AccountID: "0", Limit: "100000"}.parse()

		gotKeys := make([]string, 0, len(vErrs))
		for _, vErr := range vErrs {
			gotKeys = append(gotKeys, vErr.Key)
		}
		wantKeys := []string{"missing_id", "out_of_bounds_limit"}
		if diff := cmp.Diff(wantKeys, gotKeys); diff != "" {
			t.Errorf("mismatch (-want +got):\n%s", diff)
		}
	})
}

func TestNewListByAccountRequest(t *testing.T) {
	r := httptest.NewRequest(
		http.MethodGet,
		"/account/1/transfer?user_data_128=2&user_data_64=3&user_data_32=4&code=5"+
			"&timestamp_min=6&timestamp_max=7&limit=8&debits=true&credits=false&reversed=true"+
			"&something_unknown=ignored",
		nil,
	)
	r.SetPathValue("id", "1")

	want := ListByAccountRequest{
		AccountID:    "1",
		UserData128:  "2",
		UserData64:   "3",
		UserData32:   "4",
		Code:         "5",
		TimestampMin: "6",
		TimestampMax: "7",
		Limit:        "8",
		Debits:       "true",
		Credits:      "false",
		Reversed:     "true",
	}
	if diff := cmp.Diff(want, newListByAccountRequest(r)); diff != "" {
		t.Errorf("mismatch (-want +got):\n%s", diff)
	}
}

func TestTransferHandler_ListByAccount(t *testing.T) {
	t.Run("returns transfers", func(t *testing.T) {
		h := newTransferHandler(mockTransferService{
			listByAccountMock: func(_ transfer.AccountFilter) ([]transfer.Transfer, error) {
				return []transfer.Transfer{baseTransfer(1), baseTransfer(2)}, nil
			},
		})

		r := httptest.NewRequest(http.MethodGet, "/account/1/transfer", nil)
		r.SetPathValue("id", "1")

		res, err := h.ListByAccount(r)
		if err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
		if res.Code != http.StatusOK {
			t.Errorf("expected code %d, got %d", http.StatusOK, res.Code)
		}
		want := []Transfer{
			newTransferFromService(baseTransfer(1)),
			newTransferFromService(baseTransfer(2)),
		}
		if diff := cmp.Diff(want, res.Data); diff != "" {
			t.Errorf("mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("returns an empty list for no matches", func(t *testing.T) {
		h := newTransferHandler(mockTransferService{
			listByAccountMock: func(_ transfer.AccountFilter) ([]transfer.Transfer, error) {
				return []transfer.Transfer{}, nil
			},
		})

		r := httptest.NewRequest(http.MethodGet, "/account/1/transfer", nil)
		r.SetPathValue("id", "1")

		res, err := h.ListByAccount(r)
		if err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
		if diff := cmp.Diff([]Transfer{}, res.Data); diff != "" {
			t.Errorf("mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("passes the parsed filter to the service", func(t *testing.T) {
		var got transfer.AccountFilter
		h := newTransferHandler(mockTransferService{
			listByAccountMock: func(f transfer.AccountFilter) ([]transfer.Transfer, error) {
				got = f
				return nil, nil
			},
		})

		r := httptest.NewRequest(http.MethodGet, "/account/9/transfer?limit=5&credits=true&reversed=true", nil)
		r.SetPathValue("id", "9")

		if _, err := h.ListByAccount(r); err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
		if got.AccountID.Cmp(big.NewInt(9)) != 0 {
			t.Errorf("expected AccountID 9, got %s", got.AccountID)
		}
		if got.Limit != 5 {
			t.Errorf("expected Limit 5, got %d", got.Limit)
		}
		if got.Debits || !got.Credits || !got.Reversed {
			t.Errorf("expected credits+reversed only, got debits=%t credits=%t reversed=%t", got.Debits, got.Credits, got.Reversed)
		}
	})

	t.Run("a limit above the cap never reaches the service", func(t *testing.T) {
		h := newTransferHandler(mockTransferService{
			listByAccountMock: func(_ transfer.AccountFilter) ([]transfer.Transfer, error) {
				t.Error("expected the service not to be called")
				return nil, nil
			},
		})

		r := httptest.NewRequest(http.MethodGet, "/account/1/transfer?limit=100000", nil)
		r.SetPathValue("id", "1")

		_, err := h.ListByAccount(r)

		var he *handlerError
		if !errors.As(err, &he) {
			t.Fatalf("error is not a handlerError: %v", err)
		}
		if he.code != http.StatusUnprocessableEntity {
			t.Errorf("expected code %d, got %d", http.StatusUnprocessableEntity, he.code)
		}
		if len(he.validationErrors) != 1 {
			t.Fatalf("expected 1 validation error, got %d: %v", len(he.validationErrors), he.validationErrors)
		}
		if he.validationErrors[0].Key != "out_of_bounds_limit" {
			t.Errorf("expected key out_of_bounds_limit, got %s", he.validationErrors[0].Key)
		}
	})

	t.Run("returns a validation error for a bad query", func(t *testing.T) {
		h := newTransferHandler(mockTransferService{})

		r := httptest.NewRequest(http.MethodGet, "/account/0/transfer?limit=abc", nil)
		r.SetPathValue("id", "0")

		_, err := h.ListByAccount(r)

		var he *handlerError
		if !errors.As(err, &he) {
			t.Fatalf("error is not a handlerError: %v", err)
		}
		if he.code != http.StatusUnprocessableEntity {
			t.Errorf("expected code %d, got %d", http.StatusUnprocessableEntity, he.code)
		}
		if he.key != "validation_error" {
			t.Errorf("expected key validation_error, got %s", he.key)
		}
		if len(he.validationErrors) != 2 {
			t.Fatalf("expected 2 validation errors, got %d: %v", len(he.validationErrors), he.validationErrors)
		}
	})

	t.Run("returns an internal server error on a service error", func(t *testing.T) {
		h := newTransferHandler(mockTransferService{
			listByAccountMock: func(_ transfer.AccountFilter) ([]transfer.Transfer, error) {
				return nil, errors.New("service error")
			},
		})

		r := httptest.NewRequest(http.MethodGet, "/account/1/transfer", nil)
		r.SetPathValue("id", "1")

		_, err := h.ListByAccount(r)

		var he *handlerError
		if !errors.As(err, &he) {
			t.Fatalf("error is not a handlerError: %v", err)
		}
		if he.code != http.StatusInternalServerError {
			t.Errorf("expected code %d, got %d", http.StatusInternalServerError, he.code)
		}
		if he.key != "server_error" {
			t.Errorf("expected key server_error, got %s", he.key)
		}
	})
}

func TestQueryTransfersRequest_Parse(t *testing.T) {
	t.Run("a full query is parsed", func(t *testing.T) {
		got, vErrs := QueryTransfersRequest{
			UserData128:  "42",
			UserData64:   "43",
			UserData32:   "44",
			Ledger:       "45",
			Code:         "46",
			TimestampMin: "47",
			TimestampMax: "48",
			Limit:        "49",
			Reversed:     "true",
		}.parse()
		if vErrs != nil {
			t.Fatalf("expected no validation errors, got %v", vErrs)
		}

		if got.UserData128.Cmp(big.NewInt(42)) != 0 {
			t.Errorf("expected UserData128 42, got %s", got.UserData128)
		}
		if got.UserData64 != 43 {
			t.Errorf("expected UserData64 43, got %d", got.UserData64)
		}
		if got.UserData32 != 44 {
			t.Errorf("expected UserData32 44, got %d", got.UserData32)
		}
		if got.Ledger != 45 {
			t.Errorf("expected Ledger 45, got %d", got.Ledger)
		}
		if got.Code != 46 {
			t.Errorf("expected Code 46, got %d", got.Code)
		}
		if got.TimestampMin != 47 {
			t.Errorf("expected TimestampMin 47, got %d", got.TimestampMin)
		}
		if got.TimestampMax != 48 {
			t.Errorf("expected TimestampMax 48, got %d", got.TimestampMax)
		}
		if got.Limit != 49 {
			t.Errorf("expected Limit 49, got %d", got.Limit)
		}
		if !got.Reversed {
			t.Error("expected reversed to be set")
		}
	})

	t.Run("an entirely empty query is valid", func(t *testing.T) {
		got, vErrs := QueryTransfersRequest{}.parse()
		if vErrs != nil {
			t.Fatalf("expected no validation errors, got %v", vErrs)
		}
		if got.UserData128 != nil {
			t.Errorf("expected a nil UserData128, got %s", got.UserData128)
		}
		if got.UserData64 != 0 || got.UserData32 != 0 || got.Ledger != 0 || got.Code != 0 {
			t.Error("expected every equality filter to stay zero")
		}
		if got.TimestampMin != 0 || got.TimestampMax != 0 {
			t.Error("expected the timestamp filters to stay zero")
		}
		if got.Reversed {
			t.Error("expected reversed to default to false")
		}
		if got.Limit != defaultTransferListLimit {
			t.Errorf("expected the default limit %d, got %d", defaultTransferListLimit, got.Limit)
		}
	})

	t.Run("an absent or zero limit falls back to the default", func(t *testing.T) {
		for _, raw := range []string{"", "0"} {
			got, vErrs := QueryTransfersRequest{Limit: raw}.parse()
			if vErrs != nil {
				t.Fatalf("expected no validation errors for limit %q, got %v", raw, vErrs)
			}
			if got.Limit != defaultTransferListLimit {
				t.Errorf("expected limit %d for %q, got %d", defaultTransferListLimit, raw, got.Limit)
			}
		}
	})

	t.Run("a limit above the cap is rejected rather than capped", func(t *testing.T) {
		for _, raw := range []string{"8190", "100000", "4294967295"} {
			got, vErrs := QueryTransfersRequest{Limit: raw}.parse()
			if got != nil {
				t.Errorf("expected no filter for limit %q, got %+v", raw, got)
			}
			if len(vErrs) != 1 {
				t.Fatalf("expected 1 validation error for limit %q, got %d: %v", raw, len(vErrs), vErrs)
			}
			if vErrs[0].Field != "limit" || vErrs[0].Key != "out_of_bounds_limit" {
				t.Errorf("expected an out_of_bounds_limit error on limit, got %+v", vErrs[0])
			}
		}
	})

	t.Run("a limit at the cap is left alone", func(t *testing.T) {
		got, vErrs := QueryTransfersRequest{Limit: "8189"}.parse()
		if vErrs != nil {
			t.Fatalf("expected no validation errors, got %v", vErrs)
		}
		if got.Limit != transfer.MaxFilterLimit {
			t.Errorf("expected limit %d, got %d", transfer.MaxFilterLimit, got.Limit)
		}
	})

	t.Run("an inverted timestamp range is accepted", func(t *testing.T) {
		got, vErrs := QueryTransfersRequest{TimestampMin: "10", TimestampMax: "5"}.parse()
		if vErrs != nil {
			t.Fatalf("expected no validation errors, got %v", vErrs)
		}
		if got.TimestampMin != 10 || got.TimestampMax != 5 {
			t.Errorf("expected the range left as-is, got min=%d max=%d", got.TimestampMin, got.TimestampMax)
		}
	})

	t.Run("invalid values are rejected", func(t *testing.T) {
		tests := []struct {
			name  string
			req   QueryTransfersRequest
			field string
			key   string
		}{
			{"non-numeric user_data_128", QueryTransfersRequest{UserData128: "abc"}, "user_data_128", "invalid_user_data_128"},
			{
				"user_data_128 over 128 bits",
				QueryTransfersRequest{UserData128: new(big.Int).Lsh(big.NewInt(1), 128).String()},
				"user_data_128", "out_of_bounds_user_data_128",
			},
			{"negative user_data_128", QueryTransfersRequest{UserData128: "-1"}, "user_data_128", "negative_user_data_128"},
			{"non-numeric user_data_64", QueryTransfersRequest{UserData64: "abc"}, "user_data_64", "invalid_user_data_64"},
			{"oversized user_data_32", QueryTransfersRequest{UserData32: "4294967296"}, "user_data_32", "invalid_user_data_32"},
			{"oversized ledger", QueryTransfersRequest{Ledger: "4294967296"}, "ledger", "invalid_ledger"},
			{"negative ledger", QueryTransfersRequest{Ledger: "-1"}, "ledger", "invalid_ledger"},
			{"oversized code", QueryTransfersRequest{Code: "65536"}, "code", "invalid_code"},
			{"non-numeric timestamp_min", QueryTransfersRequest{TimestampMin: "abc"}, "timestamp_min", "invalid_timestamp_min"},
			{"non-numeric timestamp_max", QueryTransfersRequest{TimestampMax: "abc"}, "timestamp_max", "invalid_timestamp_max"},
			{"limit past uint32", QueryTransfersRequest{Limit: "4294967296"}, "limit", "invalid_limit"},
			{"limit past the batch cap", QueryTransfersRequest{Limit: "8190"}, "limit", "out_of_bounds_limit"},
			{"non-boolean reversed", QueryTransfersRequest{Reversed: "perhaps"}, "reversed", "invalid_reversed"},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				got, vErrs := tt.req.parse()
				if got != nil {
					t.Errorf("expected no filter, got %+v", got)
				}
				if len(vErrs) != 1 {
					t.Fatalf("expected 1 validation error, got %d: %v", len(vErrs), vErrs)
				}
				if vErrs[0].Field != tt.field {
					t.Errorf("expected field %s, got %s", tt.field, vErrs[0].Field)
				}
				if vErrs[0].Key != tt.key {
					t.Errorf("expected key %s, got %s", tt.key, vErrs[0].Key)
				}
			})
		}
	})

	t.Run("every failure is collected, not just the first", func(t *testing.T) {
		_, vErrs := QueryTransfersRequest{
			Ledger:   "not a number",
			Code:     "nope",
			Limit:    "100000",
			Reversed: "perhaps",
		}.parse()

		gotKeys := make([]string, 0, len(vErrs))
		for _, vErr := range vErrs {
			gotKeys = append(gotKeys, vErr.Key)
		}
		wantKeys := []string{"invalid_ledger", "invalid_code", "out_of_bounds_limit", "invalid_reversed"}
		if diff := cmp.Diff(wantKeys, gotKeys); diff != "" {
			t.Errorf("mismatch (-want +got):\n%s", diff)
		}
	})
}

func TestNewQueryTransfersRequest(t *testing.T) {
	r := httptest.NewRequest(
		http.MethodGet,
		"/transfer/query?user_data_128=1&user_data_64=2&user_data_32=3&ledger=4&code=5"+
			"&timestamp_min=6&timestamp_max=7&limit=8&reversed=true&something_unknown=ignored",
		nil,
	)

	want := QueryTransfersRequest{
		UserData128:  "1",
		UserData64:   "2",
		UserData32:   "3",
		Ledger:       "4",
		Code:         "5",
		TimestampMin: "6",
		TimestampMax: "7",
		Limit:        "8",
		Reversed:     "true",
	}
	if diff := cmp.Diff(want, newQueryTransfersRequest(r)); diff != "" {
		t.Errorf("mismatch (-want +got):\n%s", diff)
	}
}

func TestTransferHandler_Query(t *testing.T) {
	t.Run("returns transfers", func(t *testing.T) {
		h := newTransferHandler(mockTransferService{
			queryMock: func(_ transfer.QueryFilter) ([]transfer.Transfer, error) {
				return []transfer.Transfer{baseTransfer(1), baseTransfer(2)}, nil
			},
		})

		res, err := h.Query(httptest.NewRequest(http.MethodGet, "/transfer/query", nil))
		if err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
		if res.Code != http.StatusOK {
			t.Errorf("expected code %d, got %d", http.StatusOK, res.Code)
		}
		want := []Transfer{
			newTransferFromService(baseTransfer(1)),
			newTransferFromService(baseTransfer(2)),
		}
		if diff := cmp.Diff(want, res.Data); diff != "" {
			t.Errorf("mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("returns an empty list for no matches", func(t *testing.T) {
		h := newTransferHandler(mockTransferService{
			queryMock: func(_ transfer.QueryFilter) ([]transfer.Transfer, error) {
				return []transfer.Transfer{}, nil
			},
		})

		res, err := h.Query(httptest.NewRequest(http.MethodGet, "/transfer/query", nil))
		if err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
		if diff := cmp.Diff([]Transfer{}, res.Data); diff != "" {
			t.Errorf("mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("passes the parsed filter to the service", func(t *testing.T) {
		var got transfer.QueryFilter
		h := newTransferHandler(mockTransferService{
			queryMock: func(f transfer.QueryFilter) ([]transfer.Transfer, error) {
				got = f
				return nil, nil
			},
		})

		r := httptest.NewRequest(http.MethodGet, "/transfer/query?ledger=3&code=7&limit=5&reversed=true", nil)
		if _, err := h.Query(r); err != nil {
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
		if !got.Reversed {
			t.Error("expected reversed to be set")
		}
	})

	t.Run("a limit above the cap never reaches the service", func(t *testing.T) {
		h := newTransferHandler(mockTransferService{
			queryMock: func(_ transfer.QueryFilter) ([]transfer.Transfer, error) {
				t.Error("expected the service not to be called")
				return nil, nil
			},
		})

		_, err := h.Query(httptest.NewRequest(http.MethodGet, "/transfer/query?limit=100000", nil))

		var he *handlerError
		if !errors.As(err, &he) {
			t.Fatalf("error is not a handlerError: %v", err)
		}
		if he.code != http.StatusUnprocessableEntity {
			t.Errorf("expected code %d, got %d", http.StatusUnprocessableEntity, he.code)
		}
		if len(he.validationErrors) != 1 {
			t.Fatalf("expected 1 validation error, got %d: %v", len(he.validationErrors), he.validationErrors)
		}
		if he.validationErrors[0].Key != "out_of_bounds_limit" {
			t.Errorf("expected key out_of_bounds_limit, got %s", he.validationErrors[0].Key)
		}
	})

	t.Run("returns a validation error for a bad query", func(t *testing.T) {
		h := newTransferHandler(mockTransferService{})

		_, err := h.Query(httptest.NewRequest(http.MethodGet, "/transfer/query?ledger=abc&reversed=maybe", nil))

		var he *handlerError
		if !errors.As(err, &he) {
			t.Fatalf("error is not a handlerError: %v", err)
		}
		if he.code != http.StatusUnprocessableEntity {
			t.Errorf("expected code %d, got %d", http.StatusUnprocessableEntity, he.code)
		}
		if he.key != "validation_error" {
			t.Errorf("expected key validation_error, got %s", he.key)
		}
		if len(he.validationErrors) != 2 {
			t.Fatalf("expected 2 validation errors, got %d: %v", len(he.validationErrors), he.validationErrors)
		}
	})

	t.Run("returns an internal server error on a service error", func(t *testing.T) {
		h := newTransferHandler(mockTransferService{
			queryMock: func(_ transfer.QueryFilter) ([]transfer.Transfer, error) {
				return nil, errors.New("service error")
			},
		})

		_, err := h.Query(httptest.NewRequest(http.MethodGet, "/transfer/query", nil))

		var he *handlerError
		if !errors.As(err, &he) {
			t.Fatalf("error is not a handlerError: %v", err)
		}
		if he.code != http.StatusInternalServerError {
			t.Errorf("expected code %d, got %d", http.StatusInternalServerError, he.code)
		}
		if he.key != "server_error" {
			t.Errorf("expected key server_error, got %s", he.key)
		}
	})
}

type mockTransferService struct {
	createMock        func() (transfer.CreateResult, error)
	listMock          func([]*big.Int) ([]transfer.Transfer, error)
	listByAccountMock func(transfer.AccountFilter) ([]transfer.Transfer, error)
	queryMock         func(transfer.QueryFilter) ([]transfer.Transfer, error)
}

func (s mockTransferService) ListByAccount(_ context.Context, f transfer.AccountFilter) ([]transfer.Transfer, error) {
	return s.listByAccountMock(f)
}

func (s mockTransferService) Query(_ context.Context, f transfer.QueryFilter) ([]transfer.Transfer, error) {
	return s.queryMock(f)
}

func (s mockTransferService) Create(_ context.Context, _ []transfer.Transfer) (transfer.CreateResult, error) {
	return s.createMock()
}

func (s mockTransferService) List(_ context.Context, ids []*big.Int) ([]transfer.Transfer, error) {
	return s.listMock(ids)
}
