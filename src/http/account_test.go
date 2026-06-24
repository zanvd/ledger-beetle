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
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"ledger-beetle/account"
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
	type expectedValidationErr struct {
		field string
		key   string
	}

	accounts := []account.Account{baseAccount(1), baseAccount(2)}
	tests := []struct {
		name             string
		body             io.Reader
		mockFn           func() ([]account.Account, error)
		expectedCode     int
		expectedKey      string
		expectedValidErr *expectedValidationErr
		expectedRes      []CreateAccountResponse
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
			mockFn:       func() ([]account.Account, error) { return accounts, nil },
			expectedCode: http.StatusCreated,
			expectedRes: []CreateAccountResponse{
				toCrateAccountResponse(accounts[0]),
				toCrateAccountResponse(accounts[1]),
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
			name: "handles a UserData128 conversion error",
			body: func() io.Reader {
				ud128 := "abc"
				jb, _ := json.Marshal([]CreateAccountReq{
					{UserData128: &ud128, Ledger: 1, Code: 10},
				})
				return bytes.NewBuffer(jb)
			}(),
			mockFn:           nil,
			expectedCode:     http.StatusUnprocessableEntity,
			expectedKey:      "validation_error",
			expectedValidErr: &expectedValidationErr{field: "user_data_128", key: "invalid_user_data_128"},
			expectedRes:      nil,
		},
		{
			name: "handles a negative UserData128",
			body: func() io.Reader {
				ud128 := "-1"
				jb, _ := json.Marshal([]CreateAccountReq{
					{
						UserData128: &ud128,
						Ledger:      1,
						Code:        10,
					},
				})
				return bytes.NewBuffer(jb)
			}(),
			mockFn:           nil,
			expectedCode:     http.StatusUnprocessableEntity,
			expectedKey:      "validation_error",
			expectedValidErr: &expectedValidationErr{field: "user_data_128", key: "negative_user_data_128"},
			expectedRes:      nil,
		},
		{
			name: "handles a UserData128 exceeding 128 bits",
			body: func() io.Reader {
				ud128 := new(big.Int).Lsh(big.NewInt(1), 128).String()
				jb, _ := json.Marshal([]CreateAccountReq{
					{
						UserData128: &ud128,
						Ledger:      1,
						Code:        10,
					},
				})
				return bytes.NewBuffer(jb)
			}(),
			mockFn:           nil,
			expectedCode:     http.StatusUnprocessableEntity,
			expectedKey:      "validation_error",
			expectedValidErr: &expectedValidationErr{field: "user_data_128", key: "out_of_bounds_user_data_128"},
			expectedRes:      nil,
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
			mockFn: func() ([]account.Account, error) {
				return nil, errors.New("service error")
			},
			expectedCode:     http.StatusInternalServerError,
			expectedKey:      "server_error",
			expectedValidErr: nil,
			expectedRes:      nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newAccountHandler(mockAccountService{createMock: tt.mockFn})

			r := httptest.NewRequest(http.MethodPost, "/account", tt.body)
			r.Header.Set("Content-Type", "application/json")

			res, err := h.Create(r)

			if tt.expectedRes != nil {
				if res.Code != tt.expectedCode {
					t.Errorf("expected code %d, got %d", tt.expectedCode, res.Code)
				}
				if diff := cmp.Diff(tt.expectedRes, res.Data); diff != "" {
					t.Errorf("response mismatch (-want +got):\n%s", diff)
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
					for _, vErrs := range he.validationErrors {
						for _, vErr := range vErrs {
							if vErr.Field == tt.expectedValidErr.field && vErr.Key == tt.expectedValidErr.key {
								found = true
								break
							}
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
		name         string
		queryIDs     []string
		mockFn       func([]*big.Int) ([]account.Account, error)
		expectedCode int
		expectedKey  string
		expectedRes  []ListAccountResponse
	}{
		{
			name:     "returns accounts",
			queryIDs: []string{"1", "2"},
			mockFn: func(_ []*big.Int) ([]account.Account, error) {
				return []account.Account{baseAccount(1), baseAccount(2)}, nil
			},
			expectedCode: http.StatusOK,
			expectedRes: []ListAccountResponse{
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
			expectedCode: http.StatusOK,
			expectedRes:  []ListAccountResponse{},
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
			mockFn: func(_ []*big.Int) ([]account.Account, error) {
				return nil, errors.New("service error")
			},
			expectedCode: http.StatusInternalServerError,
			expectedKey:  "server_error",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newAccountHandler(mockAccountService{listMock: tt.mockFn})

			r := httptest.NewRequest(http.MethodGet, "/account", nil)
			q := r.URL.Query()
			q.Set("id", strings.Join(tt.queryIDs, ","))
			r.URL.RawQuery = q.Encode()

			res, err := h.List(r)

			if tt.expectedRes != nil {

			}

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

func (s mockAccountService) Create(_ context.Context, _ []account.Account) ([]account.Account, error) {
	return s.createMock()
}

func (s mockAccountService) List(_ context.Context, ids []*big.Int) ([]account.Account, error) {
	return s.listMock(ids)
}
