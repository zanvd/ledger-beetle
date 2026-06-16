package http

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"ledger-beetle/transfer"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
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
		name           string
		body           io.Reader
		mockFn         func() ([]transfer.Transfer, error)
		expectedStatus int
		expectedKey    string
		expectedRes    func() []CreateTransferResponse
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
			mockFn:         func() ([]transfer.Transfer, error) { return transfers, nil },
			expectedStatus: http.StatusCreated,
			expectedKey:    "",
			expectedRes: func() []CreateTransferResponse {
				res := make([]CreateTransferResponse, 0, len(transfers))
				for _, tx := range transfers {
					res = append(res, toCreateTransferResponse(tx))
				}
				return res
			},
		},
		{
			name:           "handles an unknown data field error",
			body:           strings.NewReader("[{\"code\": 1, \"ledger\": 1, \"unknown\": 1}]"),
			mockFn:         nil,
			expectedStatus: http.StatusBadRequest,
			expectedKey:    "invalid_request",
			expectedRes:    func() []CreateTransferResponse { return nil },
		},
		{
			name: "handles a DebitAccountID conversion error",
			body: func() io.Reader {
				accID := "abc"
				jb, _ := json.Marshal([]CreateTransferRequest{
					{
						DebitAccountID: &accID,
					},
				})
				return bytes.NewBuffer(jb)
			}(),
			mockFn:         nil,
			expectedStatus: http.StatusUnprocessableEntity,
			expectedKey:    "invalid_debit_account_id",
			expectedRes:    func() []CreateTransferResponse { return nil },
		},
		{
			name: "handles a CreditAccountID conversion error",
			body: func() io.Reader {
				accID := "abc"
				jb, _ := json.Marshal([]CreateTransferRequest{
					{
						CreditAccountID: &accID,
					},
				})
				return bytes.NewBuffer(jb)
			}(),
			mockFn:         nil,
			expectedStatus: http.StatusUnprocessableEntity,
			expectedKey:    "invalid_credit_account_id",
			expectedRes:    func() []CreateTransferResponse { return nil },
		},
		{
			name: "handles an Amount conversion error",
			body: func() io.Reader {
				amount := "abc"
				jb, _ := json.Marshal([]CreateTransferRequest{
					{
						Amount: &amount,
					},
				})
				return bytes.NewBuffer(jb)
			}(),
			mockFn:         nil,
			expectedStatus: http.StatusUnprocessableEntity,
			expectedKey:    "invalid_amount",
			expectedRes:    func() []CreateTransferResponse { return nil },
		},
		{
			name: "handles a PendingID conversion error",
			body: func() io.Reader {
				pendingID := "abc"
				jb, _ := json.Marshal([]CreateTransferRequest{
					{
						PendingID: &pendingID,
					},
				})
				return bytes.NewBuffer(jb)
			}(),
			mockFn:         nil,
			expectedStatus: http.StatusUnprocessableEntity,
			expectedKey:    "invalid_pending_id",
			expectedRes:    func() []CreateTransferResponse { return nil },
		},
		{
			name: "handles a UserData128 conversion error",
			body: func() io.Reader {
				ud128 := "abc"
				jb, _ := json.Marshal([]CreateTransferRequest{
					{
						UserData128: &ud128,
					},
				})
				return bytes.NewBuffer(jb)
			}(),
			mockFn:         nil,
			expectedStatus: http.StatusUnprocessableEntity,
			expectedKey:    "invalid_user_data_128",
			expectedRes:    func() []CreateTransferResponse { return nil },
		},
		{
			name: "handles a service error",
			body: func() io.Reader {
				jb, _ := json.Marshal([]CreateTransferRequest{})
				return bytes.NewBuffer(jb)
			}(),
			mockFn:         func() ([]transfer.Transfer, error) { return nil, errors.New("service error") },
			expectedStatus: http.StatusInternalServerError,
			expectedKey:    "server_error",
			expectedRes:    func() []CreateTransferResponse { return nil },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newTransferHandler(mockTransferService{createMock: tt.mockFn})

			r := httptest.NewRequest(http.MethodPost, "/transfer", tt.body)
			r.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()

			h.Create(w, r)

			if w.Code != tt.expectedStatus {
				t.Errorf("expected status %d, got %d", tt.expectedStatus, w.Code)
			}
			if tt.expectedKey != "" {
				var b errorBody
				if err := json.NewDecoder(w.Body).Decode(&b); err != nil {
					t.Fatalf("failed to decode body: %v", err)
				}
				if b.Key != tt.expectedKey {
					t.Errorf("expected key %s, got %s", tt.expectedKey, b.Key)
				}
			}
			if expectedRes := tt.expectedRes(); expectedRes != nil {
				var got []CreateTransferResponse
				if err := json.NewDecoder(w.Body).Decode(&got); err != nil {
					t.Fatalf("failed to decode response: %v", err)
				}
				if diff := cmp.Diff(expectedRes, got); diff != "" {
					t.Errorf("mismatch (-want +got):\n%s", diff)
				}
			}
		})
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
		name           string
		queryIDs       []string
		mockFn         func([]*big.Int) ([]transfer.Transfer, error)
		expectedStatus int
		expectedResp   []ListTransferResponse
	}{
		{
			name:     "returns transfers",
			queryIDs: []string{"1", "2"},
			mockFn: func(_ []*big.Int) ([]transfer.Transfer, error) {
				return []transfer.Transfer{baseTransfer(1), baseTransfer(2)}, nil
			},
			expectedStatus: http.StatusOK,
			expectedResp: []ListTransferResponse{
				toListTransferResponse(baseTransfer(1)),
				toListTransferResponse(baseTransfer(2)),
			},
		},
		{
			name:           "returns an empty response for no result",
			queryIDs:       []string{"1"},
			mockFn:         func(_ []*big.Int) ([]transfer.Transfer, error) { return []transfer.Transfer{}, nil },
			expectedStatus: http.StatusOK,
			expectedResp:   []ListTransferResponse{},
		},
		{
			name:           "returns a bad request for no ids",
			queryIDs:       []string{},
			mockFn:         nil,
			expectedStatus: http.StatusBadRequest,
		},
		{
			name:           "returns a bad request for spaces instead of ids",
			queryIDs:       []string{"  ,  "},
			mockFn:         nil,
			expectedStatus: http.StatusBadRequest,
		},
		{
			name:           "returns a bad request for invalid ids",
			queryIDs:       []string{"invalid"},
			mockFn:         nil,
			expectedStatus: http.StatusBadRequest,
		},
		{
			name:     "returns an internal server error on a service error",
			queryIDs: []string{"1"},
			mockFn: func(_ []*big.Int) ([]transfer.Transfer, error) {
				return []transfer.Transfer{}, errors.New("service error")
			},
			expectedStatus: http.StatusInternalServerError,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newTransferHandler(mockTransferService{listMock: tt.mockFn})

			r := httptest.NewRequest(http.MethodGet, "/transfer", nil)
			q := r.URL.Query()
			q.Set("id", strings.Join(tt.queryIDs, ","))
			r.URL.RawQuery = q.Encode()
			rr := httptest.NewRecorder()

			h.List(rr, r)

			if rr.Code != tt.expectedStatus {
				t.Errorf("expected status %d, got %d", tt.expectedStatus, rr.Code)
			}

			if tt.expectedResp != nil {
				var got []ListTransferResponse
				if err := json.NewDecoder(rr.Body).Decode(&got); err != nil {
					t.Fatalf("failed to decode response: %v", err)
				}
				if diff := cmp.Diff(tt.expectedResp, got); diff != "" {
					t.Errorf("mismatch (-want +got):\n%s", diff)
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

func (s mockTransferService) Create(_ []transfer.Transfer) ([]transfer.Transfer, error) {
	return s.createMock()
}

func (s mockTransferService) List(ids []*big.Int) ([]transfer.Transfer, error) {
	return s.listMock(ids)
}
