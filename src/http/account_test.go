package http

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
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
		Timestamp:      4242,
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
		Timestamp:      4242,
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

func TestParseBalanceFilter(t *testing.T) {
	tests := []struct {
		name         string
		id           string
		query        string
		expected     account.BalanceFilter
		expectedKeys []string
	}{
		{
			name:  "parses every filter",
			id:    "1",
			query: "user_data_128=2&user_data_64=3&user_data_32=4&code=5&timestamp_min=6&timestamp_max=7&limit=8&debits=true&credits=true&reversed=true",
			expected: account.BalanceFilter{
				AccountID:    big.NewInt(1),
				UserData128:  big.NewInt(2),
				UserData64:   3,
				UserData32:   4,
				Code:         5,
				TimestampMin: 6,
				TimestampMax: 7,
				Limit:        8,
				Debits:       true,
				Credits:      true,
				Reversed:     true,
			},
		},
		{
			name:  "defaults debits and credits when neither is given",
			id:    "1",
			query: "",
			expected: account.BalanceFilter{
				AccountID: big.NewInt(1),
				Limit:     defaultAccountListLimit,
				Debits:    true,
				Credits:   true,
			},
		},
		{
			name:  "honours an explicit false when only one side is given",
			id:    "1",
			query: "debits=false",
			expected: account.BalanceFilter{
				AccountID: big.NewInt(1),
				Limit:     defaultAccountListLimit,
				Debits:    false,
				Credits:   false,
			},
		},
		{
			name:  "defaults when the given sides are blank",
			id:    "1",
			query: "debits=&credits=",
			expected: account.BalanceFilter{
				AccountID: big.NewInt(1),
				Limit:     defaultAccountListLimit,
				Debits:    true,
				Credits:   true,
			},
		},
		{
			name:  "does not default when only credits is given",
			id:    "1",
			query: "credits=true",
			expected: account.BalanceFilter{
				AccountID: big.NewInt(1),
				Limit:     defaultAccountListLimit,
				Debits:    false,
				Credits:   true,
			},
		},
		{
			name:  "defaults an absent limit",
			id:    "1",
			query: "debits=true&credits=true",
			expected: account.BalanceFilter{
				AccountID: big.NewInt(1),
				Limit:     defaultAccountListLimit,
				Debits:    true,
				Credits:   true,
			},
		},
		{
			name:  "defaults an explicit zero limit",
			id:    "1",
			query: "limit=0&debits=true&credits=true",
			expected: account.BalanceFilter{
				AccountID: big.NewInt(1),
				Limit:     defaultAccountListLimit,
				Debits:    true,
				Credits:   true,
			},
		},
		{
			name:         "rejects a limit above the ledger maximum",
			id:           "1",
			query:        "limit=100000&debits=true&credits=true",
			expectedKeys: []string{"out_of_bounds_limit"},
		},
		{
			name:         "rejects a limit one past the ledger maximum",
			id:           "1",
			query:        "limit=8190&debits=true&credits=true",
			expectedKeys: []string{"out_of_bounds_limit"},
		},
		{
			name:  "keeps a limit at the ledger maximum",
			id:    "1",
			query: "limit=8189&debits=true&credits=true",
			expected: account.BalanceFilter{
				AccountID: big.NewInt(1),
				Limit:     account.MaxFilterLimit,
				Debits:    true,
				Credits:   true,
			},
		},
		{
			name:  "treats explicit zero filters as disabled",
			id:    "1",
			query: "user_data_64=0&user_data_32=0&code=0&timestamp_min=0&timestamp_max=0&debits=true&credits=true",
			expected: account.BalanceFilter{
				AccountID: big.NewInt(1),
				Limit:     defaultAccountListLimit,
				Debits:    true,
				Credits:   true,
			},
		},
		{
			name:         "rejects a zero id",
			id:           "0",
			expectedKeys: []string{"zero_id"},
		},
		{
			name:         "rejects a non-numeric id",
			id:           "abc",
			expectedKeys: []string{"invalid_id"},
		},
		{
			name:         "rejects a negative id",
			id:           "-1",
			expectedKeys: []string{"negative_id"},
		},
		{
			name:         "rejects an id exceeding 128 bits",
			id:           new(big.Int).Lsh(big.NewInt(1), 128).String(),
			expectedKeys: []string{"out_of_bounds_id"},
		},
		{
			name:         "rejects an invalid user_data_128",
			id:           "1",
			query:        "user_data_128=abc",
			expectedKeys: []string{"invalid_user_data_128"},
		},
		{
			name:         "rejects an invalid code",
			id:           "1",
			query:        "code=70000",
			expectedKeys: []string{"invalid_code"},
		},
		{
			name:         "rejects an invalid boolean",
			id:           "1",
			query:        "reversed=maybe",
			expectedKeys: []string{"invalid_reversed"},
		},
		{
			name:  "collects every problem at once",
			id:    "0",
			query: "user_data_128=abc&user_data_64=-1&code=70000&limit=nope&debits=maybe",
			expectedKeys: []string{
				"zero_id",
				"invalid_user_data_128",
				"invalid_user_data_64",
				"invalid_code",
				"invalid_limit",
				"invalid_debits",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			q, err := url.ParseQuery(tt.query)
			if err != nil {
				t.Fatalf("error parsing test query: %v", err)
			}

			got, vErrs := parseBalanceFilter(tt.id, q)

			if tt.expectedKeys != nil {
				gotKeys := make([]string, 0, len(vErrs))
				for _, vErr := range vErrs {
					gotKeys = append(gotKeys, vErr.Key)
				}
				if diff := cmp.Diff(tt.expectedKeys, gotKeys); diff != "" {
					t.Errorf("validation error keys mismatch (-want +got):\n%s", diff)
				}
				if !reflect.DeepEqual(got, account.BalanceFilter{}) {
					t.Errorf("expected a zero filter alongside validation errors, got %+v", got)
				}
				return
			}

			if vErrs != nil {
				t.Fatalf("expected no validation errors, got %+v", vErrs)
			}
			if diff := cmp.Diff(tt.expected, got, cmpHTTPBigInt); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestNewAccountBalanceFromService(t *testing.T) {
	got := newAccountBalanceFromService(baseBalance(100))

	want := AccountBalance{
		DebitsPending:  "1",
		DebitsPosted:   "2",
		CreditsPending: "3",
		CreditsPosted:  "4",
		Timestamp:      100,
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("mismatch (-want +got):\n%s", diff)
	}
}

func TestAccountHandler_ListBalances(t *testing.T) {
	tests := []struct {
		name         string
		id           string
		query        string
		mockFn       func(account.BalanceFilter) ([]account.Balance, error)
		expectedCode int
		expectedKey  string
		expectedRes  []AccountBalance
	}{
		{
			name:  "returns balances",
			id:    "1",
			query: "debits=true&credits=true",
			mockFn: func(_ account.BalanceFilter) ([]account.Balance, error) {
				return []account.Balance{baseBalance(100), baseBalance(200)}, nil
			},
			expectedCode: http.StatusOK,
			expectedRes: []AccountBalance{
				newAccountBalanceFromService(baseBalance(100)),
				newAccountBalanceFromService(baseBalance(200)),
			},
		},
		{
			name:  "returns an empty response for an account without history",
			id:    "1",
			query: "debits=true&credits=true",
			mockFn: func(_ account.BalanceFilter) ([]account.Balance, error) {
				return []account.Balance{}, nil
			},
			expectedCode: http.StatusOK,
			expectedRes:  []AccountBalance{},
		},
		{
			name:         "returns a validation error for a zero id",
			id:           "0",
			mockFn:       nil,
			expectedCode: http.StatusUnprocessableEntity,
			expectedKey:  "validation_error",
		},
		{
			name:         "returns a validation error for an invalid id",
			id:           "abc",
			mockFn:       nil,
			expectedCode: http.StatusUnprocessableEntity,
			expectedKey:  "validation_error",
		},
		{
			name:         "returns a validation error for an invalid filter",
			id:           "1",
			query:        "limit=nope",
			mockFn:       nil,
			expectedCode: http.StatusUnprocessableEntity,
			expectedKey:  "validation_error",
		},
		{
			name:  "returns an internal server error on a service error",
			id:    "1",
			query: "debits=true",
			mockFn: func(_ account.BalanceFilter) ([]account.Balance, error) {
				return nil, errors.New("service error")
			},
			expectedCode: http.StatusInternalServerError,
			expectedKey:  "server_error",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newAccountHandler(mockAccountService{listBalancesMock: tt.mockFn})

			r := httptest.NewRequest(http.MethodGet, "/account/"+tt.id+"/balance?"+tt.query, nil)
			r.SetPathValue("id", tt.id)

			res, err := h.ListBalances(r)

			if tt.expectedRes != nil {
				if err != nil {
					t.Fatalf("expected no error, got %v", err)
				}
				if res.Code != tt.expectedCode {
					t.Errorf("expected code %d, got %d", tt.expectedCode, res.Code)
				}
				if diff := cmp.Diff(tt.expectedRes, res.Data); diff != "" {
					t.Errorf("mismatch (-want +got):\n%s", diff)
				}
				return
			}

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
			if tt.expectedCode == http.StatusUnprocessableEntity && len(he.validationErrors) == 0 {
				t.Error("expected validation errors to be reported")
			}
		})
	}
}

func TestServer_ListBalancesRoute(t *testing.T) {
	var gotFilter account.BalanceFilter
	as := mockAccountService{
		listBalancesMock: func(f account.BalanceFilter) ([]account.Balance, error) {
			gotFilter = f
			return []account.Balance{baseBalance(100)}, nil
		},
	}
	srv := NewServer(slog.New(slog.DiscardHandler), as, mockTransferService{}, "", ServerTimeouts{})

	w := httptest.NewRecorder()
	srv.Mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/account/123/balance?limit=5&debits=true", nil))

	if w.Code != http.StatusOK {
		t.Fatalf("expected code %d, got %d (body: %s)", http.StatusOK, w.Code, w.Body)
	}
	if gotFilter.AccountID == nil || gotFilter.AccountID.Cmp(big.NewInt(123)) != 0 {
		t.Errorf("expected account id 123, got %v", gotFilter.AccountID)
	}
	if gotFilter.Limit != 5 {
		t.Errorf("expected limit 5, got %d", gotFilter.Limit)
	}

	var res response[[]AccountBalance]
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		t.Fatalf("error unmarshaling response: %v", err)
	}
	if diff := cmp.Diff([]AccountBalance{newAccountBalanceFromService(baseBalance(100))}, res.Data); diff != "" {
		t.Errorf("mismatch (-want +got):\n%s", diff)
	}
}

// cmpHTTPBigInt compares *big.Int by value; cmp refuses to walk big.Int's
// unexported fields, and a nil field (a disabled filter) has to compare
// equal to nil rather than panic.
var cmpHTTPBigInt = cmp.Comparer(func(x, y *big.Int) bool {
	if x == nil || y == nil {
		return x == y
	}
	return x.Cmp(y) == 0
})

var baseBalance = func(timestamp uint64) account.Balance {
	return account.Balance{
		DebitsPending:  big.NewInt(1),
		DebitsPosted:   big.NewInt(2),
		CreditsPending: big.NewInt(3),
		CreditsPosted:  big.NewInt(4),
		Timestamp:      timestamp,
	}
}

func TestQueryAccountsRequest_Parse(t *testing.T) {
	tests := []struct {
		name         string
		query        string
		expected     account.QueryFilter
		expectedKeys []string
	}{
		{
			name:  "parses every filter",
			query: "user_data_128=1&user_data_64=2&user_data_32=3&ledger=4&code=5&timestamp_min=6&timestamp_max=7&limit=8&reversed=true",
			expected: account.QueryFilter{
				UserData128:  big.NewInt(1),
				UserData64:   2,
				UserData32:   3,
				Ledger:       4,
				Code:         5,
				TimestampMin: 6,
				TimestampMax: 7,
				Limit:        8,
				Reversed:     true,
			},
		},
		{
			name:  "an empty query matches everything under the default limit",
			query: "",
			expected: account.QueryFilter{
				Limit: defaultAccountListLimit,
			},
		},
		{
			name:  "explicit zero filters are treated as disabled",
			query: "user_data_64=0&user_data_32=0&ledger=0&code=0&timestamp_min=0&timestamp_max=0",
			expected: account.QueryFilter{
				Limit: defaultAccountListLimit,
			},
		},
		{
			name:  "an explicit zero limit falls back to the default",
			query: "limit=0",
			expected: account.QueryFilter{
				Limit: defaultAccountListLimit,
			},
		},
		{
			name:  "a limit at the cap is left alone",
			query: "limit=8189",
			expected: account.QueryFilter{
				Limit: account.MaxFilterLimit,
			},
		},
		{
			name:  "reversed defaults to false",
			query: "ledger=1",
			expected: account.QueryFilter{
				Ledger: 1,
				Limit:  defaultAccountListLimit,
			},
		},
		{
			name:         "a limit above the cap is rejected rather than capped",
			query:        "limit=100000",
			expectedKeys: []string{"out_of_bounds_limit"},
		},
		{
			name:         "a limit one past the cap is rejected",
			query:        "limit=8190",
			expectedKeys: []string{"out_of_bounds_limit"},
		},
		{
			name:         "an invalid user_data_128 is rejected",
			query:        "user_data_128=abc",
			expectedKeys: []string{"invalid_user_data_128"},
		},
		{
			name:         "a negative user_data_128 is rejected",
			query:        "user_data_128=-1",
			expectedKeys: []string{"negative_user_data_128"},
		},
		{
			name:         "a user_data_128 past 128 bits is rejected",
			query:        "user_data_128=" + new(big.Int).Lsh(big.NewInt(1), 128).String(),
			expectedKeys: []string{"out_of_bounds_user_data_128"},
		},
		{
			name:         "a ledger past uint32 is rejected",
			query:        "ledger=4294967296",
			expectedKeys: []string{"invalid_ledger"},
		},
		{
			name:         "a code past uint16 is rejected",
			query:        "code=70000",
			expectedKeys: []string{"invalid_code"},
		},
		{
			name:         "a non-boolean reversed is rejected",
			query:        "reversed=maybe",
			expectedKeys: []string{"invalid_reversed"},
		},
		{
			name:  "every problem is collected at once",
			query: "user_data_128=abc&user_data_64=-1&ledger=nope&code=70000&limit=100000&reversed=maybe",
			expectedKeys: []string{
				"invalid_user_data_128",
				"invalid_user_data_64",
				"invalid_ledger",
				"invalid_code",
				"out_of_bounds_limit",
				"invalid_reversed",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, "/account/query?"+tt.query, nil)

			got, vErrs := newQueryAccountsRequest(r).parse()

			if tt.expectedKeys != nil {
				gotKeys := make([]string, 0, len(vErrs))
				for _, vErr := range vErrs {
					gotKeys = append(gotKeys, vErr.Key)
				}
				if diff := cmp.Diff(tt.expectedKeys, gotKeys); diff != "" {
					t.Errorf("validation error keys mismatch (-want +got):\n%s", diff)
				}
				if got != nil {
					t.Errorf("expected a nil filter alongside validation errors, got %+v", got)
				}
				return
			}

			if vErrs != nil {
				t.Fatalf("expected no validation errors, got %+v", vErrs)
			}
			if diff := cmp.Diff(tt.expected, *got, cmpHTTPBigInt); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestAccountHandler_Query(t *testing.T) {
	tests := []struct {
		name         string
		query        string
		mockFn       func(account.QueryFilter) ([]account.Account, error)
		expectedCode int
		expectedKey  string
		expectedRes  []Account
	}{
		{
			name:  "returns accounts",
			query: "ledger=1",
			mockFn: func(_ account.QueryFilter) ([]account.Account, error) {
				return []account.Account{baseAccount(1), baseAccount(2)}, nil
			},
			expectedCode: http.StatusOK,
			expectedRes: []Account{
				newAccountFromService(baseAccount(1)),
				newAccountFromService(baseAccount(2)),
			},
		},
		{
			name:  "returns an empty response when nothing matches",
			query: "ledger=99",
			mockFn: func(_ account.QueryFilter) ([]account.Account, error) {
				return []account.Account{}, nil
			},
			expectedCode: http.StatusOK,
			expectedRes:  []Account{},
		},
		{
			name:         "returns a validation error for an invalid filter",
			query:        "code=70000",
			mockFn:       nil,
			expectedCode: http.StatusUnprocessableEntity,
			expectedKey:  "validation_error",
		},
		{
			name:  "returns an internal server error on a service error",
			query: "ledger=1",
			mockFn: func(_ account.QueryFilter) ([]account.Account, error) {
				return nil, errors.New("service error")
			},
			expectedCode: http.StatusInternalServerError,
			expectedKey:  "server_error",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newAccountHandler(mockAccountService{queryMock: tt.mockFn})

			r := httptest.NewRequest(http.MethodGet, "/account/query?"+tt.query, nil)

			res, err := h.Query(r)

			if tt.expectedRes != nil {
				if err != nil {
					t.Fatalf("expected no error, got %v", err)
				}
				if res.Code != tt.expectedCode {
					t.Errorf("expected code %d, got %d", tt.expectedCode, res.Code)
				}
				if diff := cmp.Diff(tt.expectedRes, res.Data); diff != "" {
					t.Errorf("mismatch (-want +got):\n%s", diff)
				}
				return
			}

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
			if tt.expectedCode == http.StatusUnprocessableEntity && len(he.validationErrors) == 0 {
				t.Error("expected validation errors to be reported")
			}
		})
	}
}

// /account/query is a literal path sharing a prefix with /account/{id}/...,
// so check the mux routes it to Query rather than treating "query" as an id.
func TestServer_QueryRoute(t *testing.T) {
	var gotFilter account.QueryFilter
	as := mockAccountService{
		queryMock: func(f account.QueryFilter) ([]account.Account, error) {
			gotFilter = f
			return []account.Account{baseAccount(1)}, nil
		},
	}
	srv := NewServer(slog.New(slog.DiscardHandler), as, mockTransferService{}, "", ServerTimeouts{})

	w := httptest.NewRecorder()
	srv.Mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/account/query?ledger=7&limit=5&reversed=true", nil))

	if w.Code != http.StatusOK {
		t.Fatalf("expected code %d, got %d (body: %s)", http.StatusOK, w.Code, w.Body)
	}
	if gotFilter.Ledger != 7 {
		t.Errorf("expected ledger 7, got %d", gotFilter.Ledger)
	}
	if gotFilter.Limit != 5 {
		t.Errorf("expected limit 5, got %d", gotFilter.Limit)
	}
	if !gotFilter.Reversed {
		t.Error("expected reversed to be true")
	}

	var res response[[]Account]
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		t.Fatalf("error unmarshaling response: %v", err)
	}
	if diff := cmp.Diff([]Account{newAccountFromService(baseAccount(1))}, res.Data); diff != "" {
		t.Errorf("mismatch (-want +got):\n%s", diff)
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
	createMock       func() (account.CreateResult, error)
	listMock         func([]*big.Int) ([]account.Account, error)
	listBalancesMock func(account.BalanceFilter) ([]account.Balance, error)
	queryMock        func(account.QueryFilter) ([]account.Account, error)
}

func (s mockAccountService) Query(_ context.Context, f account.QueryFilter) ([]account.Account, error) {
	return s.queryMock(f)
}

func (s mockAccountService) ListBalances(_ context.Context, f account.BalanceFilter) ([]account.Balance, error) {
	return s.listBalancesMock(f)
}

func (s mockAccountService) Create(_ context.Context, _ []account.Account) (account.CreateResult, error) {
	return s.createMock()
}

func (s mockAccountService) List(_ context.Context, ids []*big.Int) ([]account.Account, error) {
	return s.listMock(ids)
}
