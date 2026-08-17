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

	"github.com/google/go-cmp/cmp"

	"ledger-beetle/account"
)

func TestAccountHandler_Create(t *testing.T) {
	type expectedValidationErr struct {
		index int
		field string
		key   string
	}

	accounts := []account.Account{baseAccount(1), baseAccount(2), baseAccount(3)}
	tests := []struct {
		name             string
		body             io.Reader
		mockFn           func() (account.CreateResult, error)
		expectedCode     int
		expectedKey      string
		expectedValidErr *expectedValidationErr
		expectedRes      *CreateAccountResponse
	}{
		{
			name: "successfully creates accounts",
			body: func() io.Reader {
				ud128 := accounts[0].UserData128.String()
				ud64 := accounts[0].UserData64
				ud32 := accounts[0].UserData32

				accounts[1].Ledger = 2
				accounts[1].Code = 20

				accounts[2].Ledger = 3
				accounts[2].Code = 30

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
					{
						UserData128: &ud128,
						UserData64:  &ud64,
						UserData32:  &ud32,
						Ledger:      accounts[2].Ledger,
						Code:        accounts[2].Code,
					},
				})
				return bytes.NewBuffer(jb)
			}(),
			mockFn: func() (account.CreateResult, error) {
				return account.CreateResult{
					Created: []account.Account{
						accounts[0],
						accounts[1],
					},
					Failed: []account.CreateFailure{
						{
							Index: 2,
							Key:   "account_exists",
							Msg:   "an account already exists with this id",
						},
					},
				}, nil
			},
			expectedCode: http.StatusCreated,
			expectedRes: &CreateAccountResponse{
				Created: []Account{
					newAccountFromService(accounts[0]),
					newAccountFromService(accounts[1]),
				},
				Failed: []CreateFailure{
					{
						Index:   2,
						Key:     "account_exists",
						Message: "an account already exists with this id",
					},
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
			expectedValidErr: &expectedValidationErr{index: 0, field: "user_data_128", key: "invalid_user_data_128"},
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
			expectedValidErr: &expectedValidationErr{index: 0, field: "user_data_128", key: "negative_user_data_128"},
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
			expectedValidErr: &expectedValidationErr{index: 0, field: "user_data_128", key: "out_of_bounds_user_data_128"},
			expectedRes:      nil,
		},
		{
			name: "a validation error in a later batch item reports its original index",
			body: func() io.Reader {
				badUD128 := "not-a-number"
				jb, _ := json.Marshal([]CreateAccountReq{
					{Ledger: 1, Code: 10},
					{Ledger: 1, Code: 10},
					{UserData128: &badUD128, Ledger: 1, Code: 10},
				})
				return bytes.NewBuffer(jb)
			}(),
			mockFn:           nil,
			expectedCode:     http.StatusUnprocessableEntity,
			expectedKey:      "validation_error",
			expectedValidErr: &expectedValidationErr{index: 2, field: "user_data_128", key: "invalid_user_data_128"},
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
			mockFn: func() (account.CreateResult, error) {
				return account.CreateResult{}, errors.New("service error")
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
				if diff := cmp.Diff(*tt.expectedRes, res.Data); diff != "" {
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

func TestCreateAccountReq_Parse(t *testing.T) {
	req := CreateAccountReq{
		Ledger: 7,
		Code:   3,
		Flags:  AccountFlags{DebitsMustNotExceedCredits: true, History: true},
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

	wantFlags := AccountFlags{DebitsMustNotExceedCredits: true, History: true}.toUint16()
	if got.Flags != wantFlags {
		t.Errorf("got flags %016b, want %016b", got.Flags, wantFlags)
	}
}

func TestAccountFlags_ToUint16(t *testing.T) {
	tests := []struct {
		name  string
		flags AccountFlags
		want  uint16
	}{
		{name: "no flags", flags: AccountFlags{}, want: 0},
		{name: "linked", flags: AccountFlags{Linked: true}, want: 1 << 0},
		{name: "debits must not exceed credits", flags: AccountFlags{DebitsMustNotExceedCredits: true}, want: 1 << 1},
		{name: "credits must not exceed debits", flags: AccountFlags{CreditsMustNotExceedDebits: true}, want: 1 << 2},
		{name: "history", flags: AccountFlags{History: true}, want: 1 << 3},
		{name: "closed", flags: AccountFlags{Closed: true}, want: 1 << 5},
		{
			name: "all flags combined",
			flags: AccountFlags{
				Linked:                     true,
				DebitsMustNotExceedCredits: true,
				CreditsMustNotExceedDebits: true,
				History:                    true,
				Closed:                     true,
			},
			want: 1<<0 | 1<<1 | 1<<2 | 1<<3 | 1<<5,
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

func TestAccountFlagsFromUint16(t *testing.T) {
	tests := []struct {
		name  string
		flags uint16
		want  AccountFlags
	}{
		{name: "no flags", flags: 0, want: AccountFlags{}},
		{name: "linked", flags: 1 << 0, want: AccountFlags{Linked: true}},
		{name: "debits must not exceed credits", flags: 1 << 1, want: AccountFlags{DebitsMustNotExceedCredits: true}},
		{name: "credits must not exceed debits", flags: 1 << 2, want: AccountFlags{CreditsMustNotExceedDebits: true}},
		{name: "history", flags: 1 << 3, want: AccountFlags{History: true}},
		{name: "closed", flags: 1 << 5, want: AccountFlags{Closed: true}},
		{name: "the imported bit is ignored", flags: 1 << 4, want: AccountFlags{}},
		{
			name:  "all supported flags combined",
			flags: 1<<0 | 1<<1 | 1<<2 | 1<<3 | 1<<5,
			want: AccountFlags{
				Linked:                     true,
				DebitsMustNotExceedCredits: true,
				CreditsMustNotExceedDebits: true,
				History:                    true,
				Closed:                     true,
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := accountFlagsFromUint16(tt.flags); got != tt.want {
				t.Errorf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

// TestAccountFlags_RoundTrip guards against toUint16 and accountFlagsFromUint16
// drifting apart (e.g. a bit position changed in one but not the other) by
// checking every possible AccountFlags value survives an encode/decode
// round trip.
func TestAccountFlags_RoundTrip(t *testing.T) {
	n := reflect.TypeOf(AccountFlags{}).NumField()
	for i := range 1 << n {
		var f AccountFlags
		v := reflect.ValueOf(&f).Elem()
		for j := range n {
			v.Field(j).SetBool(i&(1<<j) != 0)
		}
		if got := accountFlagsFromUint16(f.toUint16()); got != f {
			t.Errorf("round trip mismatch for %+v: got %+v", f, got)
		}
	}
}

func TestNewAccountFromService(t *testing.T) {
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
	got := newAccountFromService(acc)
	want := Account{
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
		Flags:          AccountFlags{},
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
		expectedRes  []Account
	}{
		{
			name:     "returns accounts",
			queryIDs: []string{"1", "2"},
			mockFn: func(_ []*big.Int) ([]account.Account, error) {
				return []account.Account{baseAccount(1), baseAccount(2)}, nil
			},
			expectedCode: http.StatusOK,
			expectedRes: []Account{
				newAccountFromService(baseAccount(1)),
				newAccountFromService(baseAccount(2)),
			},
		},
		{
			name:     "returns an empty response for no result",
			queryIDs: []string{"1"},
			mockFn: func(_ []*big.Int) ([]account.Account, error) {
				return []account.Account{}, nil
			},
			expectedCode: http.StatusOK,
			expectedRes:  []Account{},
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
	createMock func() (account.CreateResult, error)
	listMock   func([]*big.Int) ([]account.Account, error)
}

func (s mockAccountService) Create(_ context.Context, _ []account.Account) (account.CreateResult, error) {
	return s.createMock()
}

func (s mockAccountService) List(_ context.Context, ids []*big.Int) ([]account.Account, error) {
	return s.listMock(ids)
}
