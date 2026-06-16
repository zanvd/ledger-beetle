package http

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"ledger-beetle/account"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestToCreateAccountResponse(t *testing.T) {
	acc := account.Account{
		ID:             big.NewInt(1),
		DebitsPending:  big.NewInt(0),
		DebitsPosted:   big.NewInt(100),
		CreditsPending: big.NewInt(0),
		CreditsPosted:  big.NewInt(200),
		UserData128:    big.NewInt(0),
		UserData64:     42,
		UserData32:     10,
		Reserved:       0,
		Ledger:         1,
		Code:           10,
		Flags:          0,
	}
	got := toCrateAccountResponse(acc)
	want := CreateAccountResponse{
		ID:             "1",
		DebitsPending:  "0",
		DebitsPosted:   "100",
		CreditsPending: "0",
		CreditsPosted:  "200",
		UserData128:    "0",
		UserData64:     uint64(42),
		UserData32:     uint32(10),
		Reserved:       0,
		Ledger:         1,
		Code:           10,
		Flags:          0,
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("mismatch (-want +got):\n%s", diff)
	}
}

func TestAccountHandler_Create(t *testing.T) {
	accounts := []account.Account{baseAccount(1), baseAccount(2)}
	tests := []struct {
		name           string
		body           io.Reader
		mockFn         func() ([]account.Account, error)
		expectedStatus int
		expectedKey    string
		expectedRes    func() []CreateAccountResponse
	}{
		{
			name: "successfully creates accounts",
			body: func() io.Reader {
				ud128 := accounts[0].UserData128.String()
				ud64 := accounts[0].UserData64
				ud32 := accounts[0].UserData32

				accounts[1].Ledger = 2
				accounts[1].Code = 20

				jb, _ := json.Marshal([]CreateAccountReq{
					{
						UserData128: &ud128,
						UserData64:  &ud64,
						UserData32:  &ud32,
						Ledger:      accounts[0].Ledger,
						Code:        accounts[0].Code,
					},
					{
						UserData128: &ud128,
						UserData64:  &ud64,
						UserData32:  &ud32,
						Ledger:      accounts[1].Ledger,
						Code:        accounts[1].Code,
					},
				})
				return bytes.NewBuffer(jb)
			}(),
			mockFn:         func() ([]account.Account, error) { return accounts, nil },
			expectedStatus: http.StatusCreated,
			expectedKey:    "",
			expectedRes: func() []CreateAccountResponse {
				res := make([]CreateAccountResponse, 0, len(accounts))
				for _, a := range accounts {
					res = append(res, toCrateAccountResponse(a))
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
			expectedRes:    func() []CreateAccountResponse { return nil },
		},
		{
			name: "handles a UserData128 conversion error",
			body: func() io.Reader {
				ud128 := "abc"
				jb, _ := json.Marshal([]CreateAccountReq{
					{
						UserData128: &ud128,
						Ledger:      1,
						Code:        10,
					},
				})
				return bytes.NewBuffer(jb)
			}(),
			mockFn:         nil,
			expectedStatus: http.StatusUnprocessableEntity,
			expectedKey:    "invalid_user_data_128",
			expectedRes:    func() []CreateAccountResponse { return nil },
		},
		{
			name: "handles a service error",
			body: func() io.Reader {
				jb, _ := json.Marshal([]CreateAccountReq{
					{
						Ledger: 1,
						Code:   10,
					},
				})
				return bytes.NewBuffer(jb)
			}(),
			mockFn:         func() ([]account.Account, error) { return nil, errors.New("service error") },
			expectedStatus: http.StatusInternalServerError,
			expectedRes:    func() []CreateAccountResponse { return nil },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newAccountHandler(mockAccountService{createMock: tt.mockFn})

			r := httptest.NewRequest(http.MethodPost, "/account", tt.body)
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
				fmt.Println(b)
				if b.Key != tt.expectedKey {
					t.Errorf("expected key %s, got %s", tt.expectedKey, b.Key)
				}
			}
			if expectedRes := tt.expectedRes(); expectedRes != nil {
				var got []CreateAccountResponse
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

func TestToListAccountResponse(t *testing.T) {
	acc := account.Account{
		ID:             big.NewInt(1),
		DebitsPending:  big.NewInt(0),
		DebitsPosted:   big.NewInt(100),
		CreditsPending: big.NewInt(0),
		CreditsPosted:  big.NewInt(200),
		UserData128:    big.NewInt(0),
		UserData64:     42,
		UserData32:     10,
		Reserved:       0,
		Ledger:         1,
		Code:           10,
		Flags:          0,
	}
	got := toListAccountResponse(acc)
	want := ListAccountResponse{
		ID:             "1",
		DebitsPending:  "0",
		DebitsPosted:   "100",
		CreditsPending: "0",
		CreditsPosted:  "200",
		UserData128:    "0",
		UserData64:     uint64(42),
		UserData32:     uint32(10),
		Reserved:       0,
		Ledger:         1,
		Code:           10,
		Flags:          0,
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("mismatch (-want +got):\n%s", diff)
	}
}

func TestAccountHandler_List(t *testing.T) {
	tests := []struct {
		name           string
		queryIDs       []string
		mockFn         func([]*big.Int) ([]account.Account, error)
		expectedStatus int
		expectedResp   []ListAccountResponse
	}{
		{
			name:     "returns accounts",
			queryIDs: []string{"1", "2"},
			mockFn: func(_ []*big.Int) ([]account.Account, error) {
				return []account.Account{baseAccount(1), baseAccount(2)}, nil
			},
			expectedStatus: http.StatusOK,
			expectedResp: []ListAccountResponse{
				toListAccountResponse(baseAccount(1)),
				toListAccountResponse(baseAccount(2)),
			},
		},
		{
			name:     "returns an empty response for no result",
			queryIDs: []string{"1"},
			mockFn: func(_ []*big.Int) ([]account.Account, error) {
				return []account.Account{}, nil
			},
			expectedStatus: http.StatusOK,
			expectedResp:   []ListAccountResponse{},
		},
		{
			name:     "returns an empty response for no result",
			queryIDs: []string{"1"},
			mockFn: func(_ []*big.Int) ([]account.Account, error) {
				return []account.Account{}, nil
			},
			expectedStatus: http.StatusOK,
			expectedResp:   []ListAccountResponse{},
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
			mockFn: func(_ []*big.Int) ([]account.Account, error) {
				return nil, errors.New("service error")
			},
			expectedStatus: http.StatusInternalServerError,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newAccountHandler(mockAccountService{listMock: tt.mockFn})

			r := httptest.NewRequest(http.MethodGet, "/account", nil)
			q := r.URL.Query()
			q.Set("id", strings.Join(tt.queryIDs, ","))
			r.URL.RawQuery = q.Encode()
			rr := httptest.NewRecorder()

			h.List(rr, r)

			if rr.Code != tt.expectedStatus {
				t.Errorf("expected status %d, got %d", tt.expectedStatus, rr.Code)
			}

			if tt.expectedResp != nil {
				var got []ListAccountResponse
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

type mockAccountService struct {
	createMock func() ([]account.Account, error)
	listMock   func([]*big.Int) ([]account.Account, error)
}

func (s mockAccountService) Create(_ []account.Account) ([]account.Account, error) {
	return s.createMock()
}

func (s mockAccountService) List(ids []*big.Int) ([]account.Account, error) {
	return s.listMock(ids)
}
