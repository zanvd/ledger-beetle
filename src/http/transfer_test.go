package http

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"ledger-beetle/transfer"
)

func TestToCreateTransferResponse(t *testing.T) {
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
	got := toCreateTransferResponse(tx)
	want := CreateTransferResponse{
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
		Flags:           2,
		Timestamp:       now,
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("mismatch (-want +got):\n%s", diff)
	}
}

func TestTransferHandler_Create(t *testing.T) {
	transfers := []transfer.Transfer{baseTransfer(1), baseTransfer(2)}
	tests := []struct {
		name         string
		body         io.Reader
		mockFn       func() ([]transfer.Transfer, error)
		expectedCode int
		expectedKey  string
		expectedRes  []CreateTransferResponse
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
			mockFn:       func() ([]transfer.Transfer, error) { return transfers, nil },
			expectedCode: http.StatusCreated,
			expectedRes: []CreateTransferResponse{
				toCreateTransferResponse(transfers[0]),
				toCreateTransferResponse(transfers[1]),
			},
		},
		{
			name:         "handles an unknown data field error",
			body:         strings.NewReader("[{\"code\": 1, \"ledger\": 1, \"unknown\": 1}]"),
			mockFn:       nil,
			expectedCode: http.StatusBadRequest,
			expectedKey:  "invalid_request",
			expectedRes:  nil,
		},
		{
			name: "handles a service error",
			body: func() io.Reader {
				jb, _ := json.Marshal([]CreateTransferRequest{})
				return bytes.NewBuffer(jb)
			}(),
			mockFn:       func() ([]transfer.Transfer, error) { return nil, errors.New("service error") },
			expectedCode: http.StatusInternalServerError,
			expectedKey:  "server_error",
			expectedRes:  nil,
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
					t.Errorf("expected key %q, got %q", tt.expectedKey, he.key)
				}
				if he.validationErrors != nil {
					t.Errorf("expected nil validation errors, got %+v", he.validationErrors)
				}
			}
		})
	}
}

func TestTransferHandler_Create_Parsing(t *testing.T) {
	type fieldCase struct {
		field  string
		mutate func(*CreateTransferRequest, *string)
	}
	fieldCases := []fieldCase{
		{"debit_account_id", func(r *CreateTransferRequest, v *string) { r.DebitAccountID = v }},
		{"credit_account_id", func(r *CreateTransferRequest, v *string) { r.CreditAccountID = v }},
		{"amount", func(r *CreateTransferRequest, v *string) { r.Amount = v }},
		{"pending_id", func(r *CreateTransferRequest, v *string) { r.PendingID = v }},
		{"user_data_128", func(r *CreateTransferRequest, v *string) { r.UserData128 = v }},
	}

	str := "abc"
	neg := "-1"
	bit129 := new(big.Int).Lsh(big.NewInt(1), 128).String()
	type valueCase struct {
		errType string
		value   *string
	}
	valueCases := []valueCase{
		{"invalid", &str},
		{"negative", &neg},
		{"out_of_bounds", &bit129},
	}

	type expectedValidationErr struct {
		field string
		key   string
	}

	for _, fc := range fieldCases {
		for _, vc := range valueCases {
			t.Run(fmt.Sprintf("handles %s %s", vc.errType, fc.field), func(t *testing.T) {
				expectedValidErr := expectedValidationErr{
					field: fc.field,
					key:   fmt.Sprintf("%s_%s", vc.errType, fc.field),
				}

				h := newTransferHandler(mockTransferService{})

				txReq := CreateTransferRequest{}
				fc.mutate(&txReq, vc.value)
				jb, _ := json.Marshal([]CreateTransferRequest{txReq})
				body := bytes.NewBuffer(jb)

				r := httptest.NewRequest(http.MethodPost, "/transfer", body)
				r.Header.Set("Content-Type", "application/json")

				res, err := h.Create(r)

				if res != nil {
					t.Errorf("expected nil response, got %+v", res)
				}

				var he *handlerError
				if !errors.As(err, &he) {
					t.Fatalf("error is not a handlerError: %v", err)
				}
				if he.code != http.StatusUnprocessableEntity {
					t.Errorf("expected code %d, got %d", http.StatusUnprocessableEntity, he.code)
				}
				if he.key != "validation_error" {
					t.Errorf("expected key %q, got %q", "validation_error", he.key)
				}
				if he.validationErrors == nil {
					t.Error("expected validation errors, got nil")
				}
				var found bool
				for _, vErrs := range he.validationErrors {
					for _, vErr := range vErrs {
						if vErr.Field == expectedValidErr.field && vErr.Key == expectedValidErr.key {
							found = true
							break
						}
					}
				}
				if !found {
					t.Errorf(
						"expected validation error %+v not found in errors %+v",
						expectedValidErr,
						he.validationErrors,
					)
				}
			})
		}
	}
}

func TestToListTransferResponse(t *testing.T) {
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
	got := toListTransferResponse(tx)
	want := ListTransferResponse{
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
		Flags:           2,
		Timestamp:       now,
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("mismatch (-want +got):\n%s", diff)
	}
}

func TestTransferHandler_List(t *testing.T) {
	tests := []struct {
		name         string
		queryIDs     []string
		mockFn       func([]*big.Int) ([]transfer.Transfer, error)
		expectedCode int
		expectedKey  string
		expectedRes  []ListTransferResponse
	}{
		{
			name:     "returns transfers",
			queryIDs: []string{"1", "2"},
			mockFn: func(_ []*big.Int) ([]transfer.Transfer, error) {
				return []transfer.Transfer{baseTransfer(1), baseTransfer(2)}, nil
			},
			expectedCode: http.StatusOK,
			expectedRes: []ListTransferResponse{
				toListTransferResponse(baseTransfer(1)),
				toListTransferResponse(baseTransfer(2)),
			},
		},
		{
			name:         "returns an empty response for no result",
			queryIDs:     []string{"1"},
			mockFn:       func(_ []*big.Int) ([]transfer.Transfer, error) { return []transfer.Transfer{}, nil },
			expectedCode: http.StatusOK,
			expectedRes:  []ListTransferResponse{},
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
	createMock func() ([]transfer.Transfer, error)
	listMock   func([]*big.Int) ([]transfer.Transfer, error)
}

func (s mockTransferService) Create(_ context.Context, _ []transfer.Transfer) ([]transfer.Transfer, error) {
	return s.createMock()
}

func (s mockTransferService) List(_ context.Context, ids []*big.Int) ([]transfer.Transfer, error) {
	return s.listMock(ids)
}
