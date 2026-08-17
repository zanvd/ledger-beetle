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

type mockTransferService struct {
	createMock func() (transfer.CreateResult, error)
	listMock   func([]*big.Int) ([]transfer.Transfer, error)
}

func (s mockTransferService) Create(_ context.Context, _ []transfer.Transfer) (transfer.CreateResult, error) {
	return s.createMock()
}

func (s mockTransferService) List(_ context.Context, ids []*big.Int) ([]transfer.Transfer, error) {
	return s.listMock(ids)
}
