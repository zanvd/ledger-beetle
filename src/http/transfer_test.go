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
	"strconv"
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
						{Index: 1, Key: "transfer_exists", Msg: "a transfer already exists with the same id but a different amount"},
					},
				}, nil
			},
			expectedCode:     http.StatusCreated,
			expectedValidErr: nil,
			expectedRes: &CreateTransferResponse{
				Created: []Transfer{
					newTransferFromService(transfers[0]),
				},
				Existing: []CreateExisting{},
				Failed: []CreateFailure{
					{Index: 1, Key: "transfer_exists", Message: "a transfer already exists with the same id but a different amount"},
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
		Timestamp:       strconv.FormatUint(now, 10),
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

func TestCreateTransferRequest_Parse_timestamp(t *testing.T) {
	const historical = "1700000000000000000"

	t.Run("an imported transfer carries its timestamp and flag through", func(t *testing.T) {
		ts := historical
		req := CreateTransferRequest{
			Flags:     TransferFlags{Imported: true},
			Timestamp: &ts,
		}

		got, vErrs := req.parse()
		if vErrs != nil {
			t.Fatalf("got validation errors %+v, want none", vErrs)
		}
		if got.Timestamp != 1700000000000000000 {
			t.Errorf("got timestamp %d, want 1700000000000000000", got.Timestamp)
		}
		if !transferFlagsFromUint16(got.Flags).Imported {
			t.Errorf("got flags %016b, want the imported bit set", got.Flags)
		}
	})

	t.Run("a non-imported transfer parses to a zero timestamp", func(t *testing.T) {
		req := CreateTransferRequest{}

		got, vErrs := req.parse()
		if vErrs != nil {
			t.Fatalf("got validation errors %+v, want none", vErrs)
		}
		if got.Timestamp != 0 {
			t.Errorf("got timestamp %d, want 0", got.Timestamp)
		}
	})

	t.Run("a timestamp without the imported flag is rejected", func(t *testing.T) {
		ts := historical
		req := CreateTransferRequest{Timestamp: &ts}

		_, vErrs := req.parse()
		if len(vErrs) != 1 {
			t.Fatalf("got %d validation errors, want 1: %+v", len(vErrs), vErrs)
		}
		if vErrs[0].Field != "timestamp" || vErrs[0].Key != "unexpected_timestamp" {
			t.Errorf("got %+v, want an unexpected_timestamp error on \"timestamp\"", vErrs[0])
		}
	})

	t.Run("the imported flag without a timestamp is rejected", func(t *testing.T) {
		req := CreateTransferRequest{Flags: TransferFlags{Imported: true}}

		_, vErrs := req.parse()
		if len(vErrs) != 1 {
			t.Fatalf("got %d validation errors, want 1: %+v", len(vErrs), vErrs)
		}
		if vErrs[0].Field != "timestamp" || vErrs[0].Key != "missing_timestamp" {
			t.Errorf("got %+v, want a missing_timestamp error on \"timestamp\"", vErrs[0])
		}
	})

	t.Run("a malformed timestamp is rejected", func(t *testing.T) {
		tests := []struct {
			name string
			ts   string
			key  string
		}{
			{"not a number", "abc", "invalid_timestamp"},
			{"empty", "", "invalid_timestamp"},
			{"negative", "-1", "negative_timestamp"},
			{"above 64 bits", "18446744073709551616", "out_of_bounds_timestamp"},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				req := CreateTransferRequest{
					Flags:     TransferFlags{Imported: true},
					Timestamp: &tt.ts,
				}

				_, vErrs := req.parse()
				if len(vErrs) != 1 {
					t.Fatalf("got %d validation errors, want 1: %+v", len(vErrs), vErrs)
				}
				if vErrs[0].Field != "timestamp" {
					t.Errorf("got field %q, want \"timestamp\"", vErrs[0].Field)
				}
				if vErrs[0].Key != tt.key {
					t.Errorf("got key %q, want %q", vErrs[0].Key, tt.key)
				}
			})
		}
	})

	t.Run("a timeout on an imported transfer is left to the ledger", func(t *testing.T) {
		ts := historical
		timeout := uint32(30)
		req := CreateTransferRequest{
			Flags:     TransferFlags{Imported: true},
			Timestamp: &ts,
			Timeout:   &timeout,
		}

		got, vErrs := req.parse()
		if vErrs != nil {
			t.Fatalf("got validation errors %+v, want none", vErrs)
		}
		if got.Timeout != 30 {
			t.Errorf("got timeout %d, want 30", got.Timeout)
		}
	})
}

func TestTransferHandler_Create_imported(t *testing.T) {
	const historical = "1700000000000000000"

	body := func(reqs ...CreateTransferRequest) io.Reader {
		jb, err := json.Marshal(reqs)
		if err != nil {
			t.Fatalf("error marshalling request: %v", err)
		}
		return bytes.NewBuffer(jb)
	}

	t.Run("a uniformly imported batch reaches the service with its timestamps", func(t *testing.T) {
		var got []transfer.Transfer
		h := newTransferHandler(mockTransferService{
			createMock: func() (transfer.CreateResult, error) {
				return transfer.CreateResult{}, nil
			},
			createCapture: func(ts []transfer.Transfer) { got = ts },
		})

		first, second := historical, "1700000000000000001"
		r := httptest.NewRequest(http.MethodPost, "/transfer", body(
			CreateTransferRequest{Flags: TransferFlags{Imported: true}, Timestamp: &first},
			CreateTransferRequest{Flags: TransferFlags{Imported: true}, Timestamp: &second},
		))

		if _, err := h.Create(r); err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
		if len(got) != 2 {
			t.Fatalf("expected 2 transfers to reach the service, got %d", len(got))
		}
		if got[0].Timestamp != 1700000000000000000 || got[1].Timestamp != 1700000000000000001 {
			t.Errorf("got timestamps %d and %d, want 1700000000000000000 and 1700000000000000001",
				got[0].Timestamp, got[1].Timestamp)
		}
	})

	t.Run("a batch mixing imported and non-imported transfers is refused", func(t *testing.T) {
		called := false
		h := newTransferHandler(mockTransferService{
			createMock: func() (transfer.CreateResult, error) {
				called = true
				return transfer.CreateResult{}, nil
			},
		})

		ts := historical
		r := httptest.NewRequest(http.MethodPost, "/transfer", body(
			CreateTransferRequest{Flags: TransferFlags{Imported: true}, Timestamp: &ts},
			CreateTransferRequest{},
		))

		_, err := h.Create(r)
		if called {
			t.Error("expected the ledger never to be called for a mixed batch")
		}

		var he *handlerError
		if !errors.As(err, &he) {
			t.Fatalf("error is not a handlerError: %v", err)
		}
		if he.code != http.StatusUnprocessableEntity {
			t.Errorf("expected code %d, got %d", http.StatusUnprocessableEntity, he.code)
		}
		want := []validationErr{{
			Index: 1,
			Field: "flags.imported",
			Key:   "mixed_imported_batch",
			Msg:   "Every item of a create request must either all set the imported flag or all leave it unset.",
		}}
		if diff := cmp.Diff(want, he.validationErrors); diff != "" {
			t.Errorf("validation errors mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("every item disagreeing with the first is named", func(t *testing.T) {
		h := newTransferHandler(mockTransferService{})

		r := httptest.NewRequest(http.MethodPost, "/transfer", body(
			CreateTransferRequest{},
			CreateTransferRequest{Flags: TransferFlags{Imported: true}, Timestamp: ptrTo(historical)},
			CreateTransferRequest{},
			CreateTransferRequest{Flags: TransferFlags{Imported: true}, Timestamp: ptrTo(historical)},
		))

		_, err := h.Create(r)

		var he *handlerError
		if !errors.As(err, &he) {
			t.Fatalf("error is not a handlerError: %v", err)
		}
		gotIndexes := make([]int, 0, len(he.validationErrors))
		for _, vErr := range he.validationErrors {
			gotIndexes = append(gotIndexes, vErr.Index)
		}
		if diff := cmp.Diff([]int{1, 3}, gotIndexes); diff != "" {
			t.Errorf("offending indexes mismatch (-want +got):\n%s", diff)
		}
	})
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

func TestCreateTransferRequest_Parse_id(t *testing.T) {
	t.Run("a supplied id is parsed", func(t *testing.T) {
		id := "340282366920938463463374607431768211454"
		req := CreateTransferRequest{ID: &id}

		got, vErrs := req.parse()
		if vErrs != nil {
			t.Fatalf("got validation errors %+v, want none", vErrs)
		}
		if got.ID == nil {
			t.Fatal("got nil ID, want the supplied one")
		}
		if got.ID.String() != id {
			t.Errorf("got ID %s, want %s", got.ID, id)
		}
	})

	t.Run("an omitted id parses to nil", func(t *testing.T) {
		req := CreateTransferRequest{}

		got, vErrs := req.parse()
		if vErrs != nil {
			t.Fatalf("got validation errors %+v, want none", vErrs)
		}
		if got.ID != nil {
			t.Errorf("got ID %v, want nil", got.ID)
		}
	})

	t.Run("a malformed id is rejected", func(t *testing.T) {
		tests := []struct {
			name string
			id   string
			key  string
		}{
			{"not a number", "abc", "invalid_id"},
			{"empty", "", "invalid_id"},
			{"negative", "-1", "negative_id"},
			{"above 128 bits", new(big.Int).Lsh(big.NewInt(1), 128).String(), "out_of_bounds_id"},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				req := CreateTransferRequest{ID: &tt.id}

				_, vErrs := req.parse()
				if len(vErrs) != 1 {
					t.Fatalf("got %d validation errors, want 1: %+v", len(vErrs), vErrs)
				}
				if vErrs[0].Field != "id" {
					t.Errorf("got field %q, want \"id\"", vErrs[0].Field)
				}
				if vErrs[0].Key != tt.key {
					t.Errorf("got key %q, want %q", vErrs[0].Key, tt.key)
				}
			})
		}
	})

	t.Run("a zero id is left to the ledger", func(t *testing.T) {
		id := "0"
		req := CreateTransferRequest{ID: &id}

		got, vErrs := req.parse()
		if vErrs != nil {
			t.Fatalf("got validation errors %+v, want none", vErrs)
		}
		if got.ID == nil || got.ID.Sign() != 0 {
			t.Errorf("got ID %v, want 0", got.ID)
		}
	})

	t.Run("a mixed batch keeps each item's own id", func(t *testing.T) {
		id := "7"
		supplied, vErrs := CreateTransferRequest{ID: &id}.parse()
		if vErrs != nil {
			t.Fatalf("got validation errors %+v, want none", vErrs)
		}
		omitted, vErrs := CreateTransferRequest{}.parse()
		if vErrs != nil {
			t.Fatalf("got validation errors %+v, want none", vErrs)
		}
		if supplied.ID == nil || supplied.ID.Cmp(big.NewInt(7)) != 0 {
			t.Errorf("got ID %v for the supplied item, want 7", supplied.ID)
		}
		if omitted.ID != nil {
			t.Errorf("got ID %v for the omitted item, want nil", omitted.ID)
		}
	})
}

func TestTransferHandler_Create_existing(t *testing.T) {
	transfers := []transfer.Transfer{baseTransfer(1), baseTransfer(2)}
	h := newTransferHandler(mockTransferService{createMock: func() (transfer.CreateResult, error) {
		return transfer.CreateResult{
			Created:  transfers,
			Existing: []transfer.CreateExisting{{Index: 1, CreatedIndex: 1}},
		}, nil
	}})

	id := "2"
	jb, _ := json.Marshal([]CreateTransferRequest{
		{},
		{ID: &id},
	})
	r := httptest.NewRequest(http.MethodPost, "/transfer", bytes.NewBuffer(jb))
	r.Header.Set("Content-Type", "application/json")

	res, err := h.Create(r)
	if err != nil {
		t.Fatalf("got error %v, want none", err)
	}
	if res.Code != http.StatusCreated {
		t.Errorf("got code %d, want %d", res.Code, http.StatusCreated)
	}
	want := CreateTransferResponse{
		Created: []Transfer{
			newTransferFromService(transfers[0]),
			newTransferFromService(transfers[1]),
		},
		Existing: []CreateExisting{{Index: 1, CreatedIndex: 1}},
		Failed:   []CreateFailure{},
	}
	if diff := cmp.Diff(want, res.Data); diff != "" {
		t.Errorf("response mismatch (-want +got):\n%s", diff)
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
		{name: "imported", flags: TransferFlags{Imported: true}, want: 1 << 8},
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
				Imported:            true,
			},
			want: 1<<0 | 1<<1 | 1<<2 | 1<<3 | 1<<4 | 1<<5 | 1<<6 | 1<<7 | 1<<8,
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
		{name: "imported", flags: 1 << 8, want: TransferFlags{Imported: true}},
		{
			name:  "all supported flags combined",
			flags: 1<<0 | 1<<1 | 1<<2 | 1<<3 | 1<<4 | 1<<5 | 1<<6 | 1<<7 | 1<<8,
			want: TransferFlags{
				Linked:              true,
				Pending:             true,
				PostPendingTransfer: true,
				VoidPendingTransfer: true,
				BalancingDebit:      true,
				BalancingCredit:     true,
				ClosingDebit:        true,
				ClosingCredit:       true,
				Imported:            true,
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
	tooManyIDs := make([]string, transfer.MaxDataSize+1)
	for i := range tooManyIDs {
		tooManyIDs[i] = "1"
	}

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
			name:         "returns a bad request for more ids than TigerBeetle's max batch size",
			queryIDs:     tooManyIDs,
			mockFn:       nil,
			expectedCode: http.StatusBadRequest,
			expectedKey:  "too_many_ids",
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
	t.Run("maps every filter onto the account filter", func(t *testing.T) {
		r := httptest.NewRequest(
			http.MethodGet,
			"/account/42/transfer?user_data_128=43&user_data_64=44&user_data_32=45&code=46"+
				"&timestamp_min=47&timestamp_max=48&limit=49&debits=true&credits=false&reversed=1",
			nil,
		)
		r.SetPathValue("id", "42")

		got, vErrs := newListByAccountRequest(r).parse()
		if vErrs != nil {
			t.Fatalf("expected no validation errors, got %+v", vErrs)
		}

		expected := transfer.AccountFilter{
			AccountID:    big.NewInt(42),
			UserData128:  big.NewInt(43),
			UserData64:   44,
			UserData32:   45,
			Code:         46,
			TimestampMin: 47,
			TimestampMax: 48,
			Limit:        49,
			Debits:       true,
			Reversed:     true,
		}
		if diff := cmp.Diff(expected, *got, cmpHTTPBigInt); diff != "" {
			t.Errorf("mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("an id alone falls back to the transfer default limit and both sides", func(t *testing.T) {
		got, vErrs := ListByAccountRequest{AccountID: "1"}.parse()
		if vErrs != nil {
			t.Fatalf("expected no validation errors, got %+v", vErrs)
		}

		expected := transfer.AccountFilter{
			AccountID: big.NewInt(1),
			Limit:     defaultTransferListLimit,
			Debits:    true,
			Credits:   true,
		}
		if diff := cmp.Diff(expected, *got, cmpHTTPBigInt); diff != "" {
			t.Errorf("mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("the transfer cap bounds the limit", func(t *testing.T) {
		got, vErrs := ListByAccountRequest{AccountID: "1", Limit: "8189"}.parse()
		if vErrs != nil {
			t.Fatalf("expected no validation errors, got %+v", vErrs)
		}
		if got.Limit != transfer.MaxDataSize {
			t.Errorf("expected limit %d, got %d", transfer.MaxDataSize, got.Limit)
		}

		got, vErrs = ListByAccountRequest{AccountID: "1", Limit: "8190"}.parse()
		if got != nil {
			t.Errorf("expected no filter alongside validation errors, got %+v", got)
		}
		if len(vErrs) != 1 || vErrs[0].Key != "out_of_bounds_limit" {
			t.Fatalf("expected a single out_of_bounds_limit error, got %+v", vErrs)
		}
	})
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
	t.Run("maps every filter onto the transfer filter", func(t *testing.T) {
		r := httptest.NewRequest(
			http.MethodGet,
			"/transfer/query?user_data_128=1&user_data_64=2&user_data_32=3&ledger=4&code=5"+
				"&timestamp_min=6&timestamp_max=7&limit=8&reversed=true",
			nil,
		)

		got, vErrs := newQueryTransfersRequest(r).parse()
		if vErrs != nil {
			t.Fatalf("expected no validation errors, got %+v", vErrs)
		}

		expected := transfer.QueryFilter{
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
		if diff := cmp.Diff(expected, *got, cmpHTTPBigInt); diff != "" {
			t.Errorf("mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("an empty query falls back to the transfer default limit", func(t *testing.T) {
		got, vErrs := QueryTransfersRequest{}.parse()
		if vErrs != nil {
			t.Fatalf("expected no validation errors, got %+v", vErrs)
		}
		if diff := cmp.Diff(transfer.QueryFilter{Limit: defaultTransferListLimit}, *got, cmpHTTPBigInt); diff != "" {
			t.Errorf("mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("the transfer cap bounds the limit", func(t *testing.T) {
		got, vErrs := QueryTransfersRequest{Limit: "8189"}.parse()
		if vErrs != nil {
			t.Fatalf("expected no validation errors, got %+v", vErrs)
		}
		if got.Limit != transfer.MaxDataSize {
			t.Errorf("expected limit %d, got %d", transfer.MaxDataSize, got.Limit)
		}

		got, vErrs = QueryTransfersRequest{Limit: "8190"}.parse()
		if got != nil {
			t.Errorf("expected no filter alongside validation errors, got %+v", got)
		}
		if len(vErrs) != 1 || vErrs[0].Key != "out_of_bounds_limit" {
			t.Fatalf("expected a single out_of_bounds_limit error, got %+v", vErrs)
		}
	})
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
	createMock func() (transfer.CreateResult, error)
	// createCapture, when set, receives the transfers Create was called with,
	// for tests asserting on what the handler passed down rather than on what
	// it returned.
	createCapture     func([]transfer.Transfer)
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

func (s mockTransferService) Create(_ context.Context, ts []transfer.Transfer) (transfer.CreateResult, error) {
	if s.createCapture != nil {
		s.createCapture(ts)
	}
	return s.createMock()
}

func (s mockTransferService) List(_ context.Context, ids []*big.Int) ([]transfer.Transfer, error) {
	return s.listMock(ids)
}
