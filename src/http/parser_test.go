package http

import (
	"math/big"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/go-cmp/cmp"

	"ledger-beetle/account"
	"ledger-beetle/transfer"
)

func TestParseStrToBigInt(t *testing.T) {
	// 2^128 - 1
	max128 := new(big.Int).SetBit(new(big.Int), 128, 1)
	max128.Sub(max128, big.NewInt(1))

	tests := []struct {
		name         string
		input        string
		fieldKey     string
		fieldName    string
		wantVal      *big.Int
		wantErrField string
		wantErrKey   string
	}{
		{
			name:      "valid zero",
			input:     "0",
			fieldKey:  "amount",
			fieldName: "Amount",
			wantVal:   big.NewInt(0),
		},
		{
			name:      "valid positive integer",
			input:     "7",
			fieldKey:  "amount",
			fieldName: "Amount",
			wantVal:   big.NewInt(7),
		},
		{
			name:      "valid max 128-bit value",
			input:     max128.String(),
			fieldKey:  "amount",
			fieldName: "Amount",
			wantVal:   max128,
		},
		{
			name:         "invalid non-numeric string",
			input:        "abc",
			fieldKey:     "amount",
			fieldName:    "Amount",
			wantErrField: "amount",
			wantErrKey:   "invalid_amount",
		},
		{
			name:         "invalid empty string",
			input:        "",
			fieldKey:     "amount",
			fieldName:    "Amount",
			wantErrField: "amount",
			wantErrKey:   "invalid_amount",
		},
		{
			name:         "invalid float string",
			input:        "3.14",
			fieldKey:     "amount",
			fieldName:    "Amount",
			wantErrField: "amount",
			wantErrKey:   "invalid_amount",
		},
		{
			name:         "invalid hex string",
			input:        "0xFF",
			fieldKey:     "amount",
			fieldName:    "Amount",
			wantErrField: "amount",
			wantErrKey:   "invalid_amount",
		},
		{
			name:         "negative integer",
			input:        "-1",
			fieldKey:     "amount",
			fieldName:    "Amount",
			wantErrField: "amount",
			wantErrKey:   "negative_amount",
		},
		{
			name:         "out of bounds 129-bit value",
			input:        new(big.Int).SetBit(new(big.Int), 128, 1).String(), // 2^129
			fieldKey:     "amount",
			fieldName:    "Amount",
			wantErrField: "amount",
			wantErrKey:   "out_of_bounds_amount",
		},
		{
			name:      "fieldKey and fieldName reflected in result",
			input:     "100",
			fieldKey:  "debit_limit",
			fieldName: "Debit Limit",
			wantVal:   big.NewInt(100),
		},
		{
			name:         "fieldKey used in error keys",
			input:        "not-a-number",
			fieldKey:     "credit_limit",
			fieldName:    "Credit Limit",
			wantErrField: "credit_limit",
			wantErrKey:   "invalid_credit_limit",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotVal, gotErr := parseStrToBigInt(tt.input, tt.fieldKey, tt.fieldName)

			if tt.wantErrKey == "" {
				if gotErr != nil {
					t.Fatalf("expected no error, got %+v", gotErr)
				}
				if gotVal == nil {
					t.Fatalf("expected value %q, got nil", tt.wantVal.String())
				}
				if gotVal.Cmp(tt.wantVal) != 0 {
					t.Errorf("value mismatch: got %q, want %q", gotVal.String(), tt.wantVal.String())
				}
			} else {
				if gotErr == nil {
					t.Fatalf("expected error with key %q, got nil (value=%v)", tt.wantErrKey, gotVal)
				}
				if gotErr.Field != tt.wantErrField {
					t.Errorf("expected error field %q, got %q", tt.wantErrField, gotErr.Field)
				}
				if gotErr.Key != tt.wantErrKey {
					t.Errorf("expected error key %q, got %q", tt.wantErrKey, gotErr.Key)
				}
			}
		})
	}
}

func TestParseStrToUint64(t *testing.T) {
	tests := []struct {
		name         string
		input        string
		wantVal      uint64
		wantErrField string
		wantErrKey   string
	}{
		{name: "valid zero", input: "0", wantVal: 0},
		{name: "valid nanosecond timestamp", input: "1700000000000000000", wantVal: 1700000000000000000},
		{name: "valid max 64-bit value", input: "18446744073709551615", wantVal: 18446744073709551615},
		{name: "invalid non-numeric string", input: "abc", wantErrField: "timestamp", wantErrKey: "invalid_timestamp"},
		{name: "invalid empty string", input: "", wantErrField: "timestamp", wantErrKey: "invalid_timestamp"},
		{name: "invalid float string", input: "3.14", wantErrField: "timestamp", wantErrKey: "invalid_timestamp"},
		{name: "invalid hex string", input: "0xFF", wantErrField: "timestamp", wantErrKey: "invalid_timestamp"},
		{name: "invalid leading plus", input: "+1", wantErrField: "timestamp", wantErrKey: "invalid_timestamp"},
		{name: "negative integer", input: "-1", wantErrField: "timestamp", wantErrKey: "negative_timestamp"},
		{
			name:         "out of bounds 65-bit value",
			input:        "18446744073709551616", // 2^64
			wantErrField: "timestamp",
			wantErrKey:   "out_of_bounds_timestamp",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotVal, gotErr := parseStrToUint64(tt.input, "timestamp", "Timestamp")

			if tt.wantErrKey == "" {
				if gotErr != nil {
					t.Fatalf("expected no error, got %+v", gotErr)
				}
				if gotVal != tt.wantVal {
					t.Errorf("value mismatch: got %d, want %d", gotVal, tt.wantVal)
				}
				return
			}

			if gotErr == nil {
				t.Fatalf("expected error with key %q, got nil (value=%d)", tt.wantErrKey, gotVal)
			}
			if gotErr.Field != tt.wantErrField {
				t.Errorf("expected error field %q, got %q", tt.wantErrField, gotErr.Field)
			}
			if gotErr.Key != tt.wantErrKey {
				t.Errorf("expected error key %q, got %q", tt.wantErrKey, gotErr.Key)
			}
		})
	}
}

func TestParseStrToUint64_KeysMatchBigInt(t *testing.T) {
	for _, input := range []string{"abc", "-1", ""} {
		t.Run(input, func(t *testing.T) {
			_, uintErr := parseStrToUint64(input, "field", "Field")
			_, bigErr := parseStrToBigInt(input, "field", "Field")

			if uintErr == nil || bigErr == nil {
				t.Fatalf("expected both parsers to fail, got %+v and %+v", uintErr, bigErr)
			}
			if uintErr.Key != bigErr.Key {
				t.Errorf("key mismatch: uint64 %q, big.Int %q", uintErr.Key, bigErr.Key)
			}
			if uintErr.Field != bigErr.Field {
				t.Errorf("field mismatch: uint64 %q, big.Int %q", uintErr.Field, bigErr.Field)
			}
		})
	}
}

func TestParseCreateTimestamp(t *testing.T) {
	tests := []struct {
		name       string
		raw        *string
		imported   bool
		wantVal    uint64
		wantErrKey string
	}{
		{name: "absent and not imported", raw: nil, imported: false},
		{
			name:     "supplied and imported",
			raw:      ptrTo("1700000000000000000"),
			imported: true,
			wantVal:  1700000000000000000,
		},
		{
			name:       "absent but imported",
			raw:        nil,
			imported:   true,
			wantErrKey: "missing_timestamp",
		},
		{
			name:       "explicitly zero but imported",
			raw:        ptrTo("0"),
			imported:   true,
			wantErrKey: "missing_timestamp",
		},
		{
			name:       "supplied but not imported",
			raw:        ptrTo("1700000000000000000"),
			imported:   false,
			wantErrKey: "unexpected_timestamp",
		},
		{
			name:     "explicitly zero and not imported",
			raw:      ptrTo("0"),
			imported: false,
		},
		{
			name:       "malformed reports the parse error, not the flag mismatch",
			raw:        ptrTo("abc"),
			imported:   true,
			wantErrKey: "invalid_timestamp",
		},
		{
			name:       "malformed while not imported still reports the parse error",
			raw:        ptrTo("abc"),
			imported:   false,
			wantErrKey: "invalid_timestamp",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, gotErr := parseCreateTimestamp(tt.raw, tt.imported)

			if tt.wantErrKey == "" {
				if gotErr != nil {
					t.Fatalf("expected no error, got %+v", gotErr)
				}
				if got != tt.wantVal {
					t.Errorf("expected timestamp %d, got %d", tt.wantVal, got)
				}
				return
			}

			if gotErr == nil {
				t.Fatalf("expected error with key %q, got nil (value=%d)", tt.wantErrKey, got)
			}
			if gotErr.Key != tt.wantErrKey {
				t.Errorf("expected error key %q, got %q", tt.wantErrKey, gotErr.Key)
			}
			if gotErr.Field != "timestamp" {
				t.Errorf("expected error field %q, got %q", "timestamp", gotErr.Field)
			}
			if got != 0 {
				t.Errorf("expected a zero timestamp alongside an error, got %d", got)
			}
		})
	}
}

func ptrTo[T any](v T) *T {
	return &v
}

func TestParseUintQuery(t *testing.T) {
	tests := []struct {
		name       string
		raw        string
		bitSize    int
		want       uint64
		wantErrKey string
	}{
		{name: "a plain value", raw: "42", bitSize: 32, want: 42},
		{name: "zero", raw: "0", bitSize: 32, want: 0},
		{
			name:    "an empty string yields zero, not an error",
			raw:     "",
			bitSize: 32,
			want:    0,
		},
		{name: "the largest value for the bit size", raw: "65535", bitSize: 16, want: 65535},
		{
			name:       "a value one past the bit size is rejected",
			raw:        "65536",
			bitSize:    16,
			wantErrKey: "invalid_field",
		},
		{name: "non-numeric", raw: "abc", bitSize: 64, wantErrKey: "invalid_field"},
		{
			name:       "a negative value is rejected rather than wrapping",
			raw:        "-1",
			bitSize:    64,
			wantErrKey: "invalid_field",
		},
		{name: "whitespace is not trimmed", raw: " 1", bitSize: 64, wantErrKey: "invalid_field"},
		{name: "a fractional value is rejected", raw: "1.5", bitSize: 64, wantErrKey: "invalid_field"},
		{
			name:       "a value past uint64 is rejected",
			raw:        "18446744073709551616",
			bitSize:    64,
			wantErrKey: "invalid_field",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, gotErr := parseUintQuery(tt.raw, tt.bitSize, "field", "Field")

			if tt.wantErrKey == "" {
				if gotErr != nil {
					t.Fatalf("expected no error, got %+v", gotErr)
				}
				if got != tt.want {
					t.Errorf("got %d, want %d", got, tt.want)
				}
				return
			}
			if gotErr == nil {
				t.Fatalf("expected error with key %q, got nil (value=%d)", tt.wantErrKey, got)
			}
			if gotErr.Field != "field" {
				t.Errorf("expected error field %q, got %q", "field", gotErr.Field)
			}
			if gotErr.Key != tt.wantErrKey {
				t.Errorf("expected error key %q, got %q", tt.wantErrKey, gotErr.Key)
			}
		})
	}
}

func TestParseBoolQuery(t *testing.T) {
	tests := []struct {
		name       string
		raw        string
		want       bool
		wantErrKey string
	}{
		{name: "true", raw: "true", want: true},
		{name: "false", raw: "false", want: false},
		{name: "1 is true", raw: "1", want: true},
		{name: "0 is false", raw: "0", want: false},
		{name: "TRUE is accepted", raw: "TRUE", want: true},
		{name: "t is accepted", raw: "t", want: true},
		{
			name: "an empty string yields false, not an error",
			raw:  "",
			want: false,
		},
		{name: "an arbitrary word is rejected", raw: "yes", wantErrKey: "invalid_field"},
		{name: "whitespace is not trimmed", raw: " true", wantErrKey: "invalid_field"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, gotErr := parseBoolQuery(tt.raw, "field", "Field")

			if tt.wantErrKey == "" {
				if gotErr != nil {
					t.Fatalf("expected no error, got %+v", gotErr)
				}
				if got != tt.want {
					t.Errorf("got %t, want %t", got, tt.want)
				}
				return
			}
			if gotErr == nil {
				t.Fatalf("expected error with key %q, got nil (value=%t)", tt.wantErrKey, got)
			}
			if gotErr.Field != "field" {
				t.Errorf("expected error field %q, got %q", "field", gotErr.Field)
			}
			if gotErr.Key != tt.wantErrKey {
				t.Errorf("expected error key %q, got %q", tt.wantErrKey, gotErr.Key)
			}
		})
	}
}

func TestParseIDListQuery(t *testing.T) {
	tests := []struct {
		name       string
		raw        string
		wantIDs    []*big.Int
		wantErrKey string
	}{
		{
			name:    "a single id",
			raw:     "1",
			wantIDs: []*big.Int{big.NewInt(1)},
		},
		{
			name:    "multiple comma-separated ids",
			raw:     "1,2,3",
			wantIDs: []*big.Int{big.NewInt(1), big.NewInt(2), big.NewInt(3)},
		},
		{
			name:    "surrounding and inter-id whitespace is trimmed",
			raw:     "  1 , 2  ,3  ",
			wantIDs: []*big.Int{big.NewInt(1), big.NewInt(2), big.NewInt(3)},
		},
		{
			name:    "empty entries are skipped",
			raw:     "1,,2",
			wantIDs: []*big.Int{big.NewInt(1), big.NewInt(2)},
		},
		{
			name:    "an empty string yields no ids, not an error",
			raw:     "",
			wantIDs: []*big.Int{},
		},
		{
			name:    "whitespace-only entries yield no ids, not an error",
			raw:     "  ,  ",
			wantIDs: []*big.Int{},
		},
		{
			name:       "a malformed id fails fast with the shared parseStrToBigInt error",
			raw:        "1,abc,3",
			wantErrKey: "invalid_id",
		},
		{
			name:       "a negative id is rejected instead of reaching TigerBeetle",
			raw:        "-1",
			wantErrKey: "negative_id",
		},
		{
			name:       "an id exceeding 128 bits is rejected instead of reaching TigerBeetle",
			raw:        new(big.Int).Lsh(big.NewInt(1), 128).String(),
			wantErrKey: "out_of_bounds_id",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotIDs, gotErr := parseIDListQuery(tt.raw)

			if tt.wantErrKey == "" {
				if gotErr != nil {
					t.Fatalf("expected no error, got %+v", gotErr)
				}
				if len(gotIDs) != len(tt.wantIDs) {
					t.Fatalf("got %d ids, want %d", len(gotIDs), len(tt.wantIDs))
				}
				for i, want := range tt.wantIDs {
					if gotIDs[i].Cmp(want) != 0 {
						t.Errorf("id[%d]: got %q, want %q", i, gotIDs[i], want)
					}
				}
			} else {
				if gotErr == nil {
					t.Fatalf("expected error with key %q, got nil (ids=%v)", tt.wantErrKey, gotIDs)
				}
				if gotErr.Field != "id" {
					t.Errorf("expected error field %q, got %q", "id", gotErr.Field)
				}
				if gotErr.Key != tt.wantErrKey {
					t.Errorf("expected error key %q, got %q", tt.wantErrKey, gotErr.Key)
				}
			}
		})
	}
}

func TestNewQueryRequest(t *testing.T) {
	r := httptest.NewRequest(
		http.MethodGet,
		"/transfer/query?user_data_128=1&user_data_64=2&user_data_32=3&ledger=4&code=5"+
			"&timestamp_min=6&timestamp_max=7&limit=8&reversed=true&something_unknown=ignored",
		nil,
	)

	want := queryRequest{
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
	if diff := cmp.Diff(want, newQueryRequest(r)); diff != "" {
		t.Errorf("mismatch (-want +got):\n%s", diff)
	}
}

func TestNewByAccountRequest(t *testing.T) {
	r := httptest.NewRequest(
		http.MethodGet,
		"/account/1/transfer?user_data_128=2&user_data_64=3&user_data_32=4&code=5"+
			"&timestamp_min=6&timestamp_max=7&limit=8&debits=true&credits=false&reversed=true"+
			"&something_unknown=ignored",
		nil,
	)
	r.SetPathValue("id", "1")

	want := byAccountRequest{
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
	if diff := cmp.Diff(want, newByAccountRequest(r)); diff != "" {
		t.Errorf("mismatch (-want +got):\n%s", diff)
	}
}

type wantErr struct {
	Field string
	Key   string
}

func TestByAccountRequest_Parse(t *testing.T) {
	bounds := []struct {
		name         string
		maxLimit     uint64
		defaultLimit uint64
	}{
		{"account", account.MaxDataSize, defaultAccountListLimit},
		{"transfer", transfer.MaxDataSize, defaultTransferListLimit},
	}

	tests := []struct {
		name string
		req  byAccountRequest
		// expected is the filter a valid request parses to. A zero Limit
		// stands for the caller's default limit, which is what an absent or
		// zero limit falls back to and is never a parse result itself.
		expected     byAccountFilter
		limitAtCap   bool
		expectedErrs []wantErr
	}{
		{
			name: "parses every filter",
			req: byAccountRequest{
				AccountID:    "1",
				UserData128:  "2",
				UserData64:   "3",
				UserData32:   "4",
				Code:         "5",
				TimestampMin: "6",
				TimestampMax: "7",
				Limit:        "8",
				Debits:       "true",
				Credits:      "true",
				Reversed:     "true",
			},
			expected: byAccountFilter{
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
			name: "an id alone matches everything under the default limit",
			req:  byAccountRequest{AccountID: "1"},
			expected: byAccountFilter{
				AccountID: big.NewInt(1),
				Debits:    true,
				Credits:   true,
			},
		},
		{
			name: "surrounding whitespace on the id is trimmed",
			req:  byAccountRequest{AccountID: "  1  "},
			expected: byAccountFilter{
				AccountID: big.NewInt(1),
				Debits:    true,
				Credits:   true,
			},
		},
		{
			name: "explicit zero filters are treated as disabled",
			req: byAccountRequest{
				AccountID:    "1",
				UserData64:   "0",
				UserData32:   "0",
				Code:         "0",
				TimestampMin: "0",
				TimestampMax: "0",
			},
			expected: byAccountFilter{
				AccountID: big.NewInt(1),
				Debits:    true,
				Credits:   true,
			},
		},
		{
			name: "an explicit zero limit falls back to the default",
			req:  byAccountRequest{AccountID: "1", Limit: "0"},
			expected: byAccountFilter{
				AccountID: big.NewInt(1),
				Debits:    true,
				Credits:   true,
			},
		},
		{
			name:       "a limit at the cap is left alone",
			req:        byAccountRequest{AccountID: "1", Limit: "8189"},
			limitAtCap: true,
			expected: byAccountFilter{
				AccountID: big.NewInt(1),
				Debits:    true,
				Credits:   true,
			},
		},
		{
			name: "a limit below the cap is passed through untouched",
			req:  byAccountRequest{AccountID: "1", Limit: "7"},
			expected: byAccountFilter{
				AccountID: big.NewInt(1),
				Limit:     7,
				Debits:    true,
				Credits:   true,
			},
		},
		{
			name: "debits and credits default to both when neither is named",
			req:  byAccountRequest{AccountID: "1"},
			expected: byAccountFilter{
				AccountID: big.NewInt(1),
				Debits:    true,
				Credits:   true,
			},
		},
		{
			name: "blank sides count as unnamed and still default to both",
			req:  byAccountRequest{AccountID: "1", Debits: "", Credits: ""},
			expected: byAccountFilter{
				AccountID: big.NewInt(1),
				Debits:    true,
				Credits:   true,
			},
		},
		{
			name: "naming only debits leaves credits off",
			req:  byAccountRequest{AccountID: "1", Debits: "true"},
			expected: byAccountFilter{
				AccountID: big.NewInt(1),
				Debits:    true,
			},
		},
		{
			name: "naming only credits leaves debits off",
			req:  byAccountRequest{AccountID: "1", Credits: "true"},
			expected: byAccountFilter{
				AccountID: big.NewInt(1),
				Credits:   true,
			},
		},
		{
			name: "an explicit false on one side disables both rather than defaulting",
			req:  byAccountRequest{AccountID: "1", Debits: "false"},
			expected: byAccountFilter{
				AccountID: big.NewInt(1),
			},
		},
		{
			name: "both sides explicitly off are honoured",
			req:  byAccountRequest{AccountID: "1", Debits: "false", Credits: "false"},
			expected: byAccountFilter{
				AccountID: big.NewInt(1),
			},
		},
		{
			name: "an explicitly disabled reversed stays false",
			req:  byAccountRequest{AccountID: "1", Reversed: "false"},
			expected: byAccountFilter{
				AccountID: big.NewInt(1),
				Debits:    true,
				Credits:   true,
			},
		},
		{
			name: "an inverted timestamp range is accepted",
			req:  byAccountRequest{AccountID: "1", TimestampMin: "10", TimestampMax: "5"},
			expected: byAccountFilter{
				AccountID:    big.NewInt(1),
				TimestampMin: 10,
				TimestampMax: 5,
				Debits:       true,
				Credits:      true,
			},
		},
		{
			name:         "a zero id is rejected",
			req:          byAccountRequest{AccountID: "0"},
			expectedErrs: []wantErr{{"id", "zero_id"}},
		},
		{
			name:         "a non-numeric id is rejected",
			req:          byAccountRequest{AccountID: "abc"},
			expectedErrs: []wantErr{{"id", "invalid_id"}},
		},
		{
			name:         "an absent id is rejected",
			req:          byAccountRequest{},
			expectedErrs: []wantErr{{"id", "invalid_id"}},
		},
		{
			name:         "a negative id is rejected",
			req:          byAccountRequest{AccountID: "-1"},
			expectedErrs: []wantErr{{"id", "negative_id"}},
		},
		{
			name:         "an id past 128 bits is rejected",
			req:          byAccountRequest{AccountID: new(big.Int).Lsh(big.NewInt(1), 128).String()},
			expectedErrs: []wantErr{{"id", "out_of_bounds_id"}},
		},
		{
			name:         "a non-numeric user_data_128 is rejected",
			req:          byAccountRequest{AccountID: "1", UserData128: "abc"},
			expectedErrs: []wantErr{{"user_data_128", "invalid_user_data_128"}},
		},
		{
			name:         "a user_data_128 past 128 bits is rejected",
			req:          byAccountRequest{AccountID: "1", UserData128: new(big.Int).Lsh(big.NewInt(1), 128).String()},
			expectedErrs: []wantErr{{"user_data_128", "out_of_bounds_user_data_128"}},
		},
		{
			name:         "a non-numeric user_data_64 is rejected",
			req:          byAccountRequest{AccountID: "1", UserData64: "abc"},
			expectedErrs: []wantErr{{"user_data_64", "invalid_user_data_64"}},
		},
		{
			name:         "a negative user_data_64 is rejected",
			req:          byAccountRequest{AccountID: "1", UserData64: "-1"},
			expectedErrs: []wantErr{{"user_data_64", "invalid_user_data_64"}},
		},
		{
			name:         "a user_data_32 past uint32 is rejected",
			req:          byAccountRequest{AccountID: "1", UserData32: "4294967296"},
			expectedErrs: []wantErr{{"user_data_32", "invalid_user_data_32"}},
		},
		{
			name:         "a code past uint16 is rejected",
			req:          byAccountRequest{AccountID: "1", Code: "65536"},
			expectedErrs: []wantErr{{"code", "invalid_code"}},
		},
		{
			name:         "a non-numeric timestamp_min is rejected",
			req:          byAccountRequest{AccountID: "1", TimestampMin: "abc"},
			expectedErrs: []wantErr{{"timestamp_min", "invalid_timestamp_min"}},
		},
		{
			name:         "a non-numeric timestamp_max is rejected",
			req:          byAccountRequest{AccountID: "1", TimestampMax: "abc"},
			expectedErrs: []wantErr{{"timestamp_max", "invalid_timestamp_max"}},
		},
		{
			name:         "a limit past uint32 is rejected",
			req:          byAccountRequest{AccountID: "1", Limit: "4294967296"},
			expectedErrs: []wantErr{{"limit", "invalid_limit"}},
		},
		{
			name:         "a limit one past the cap is rejected rather than capped",
			req:          byAccountRequest{AccountID: "1", Limit: "8190"},
			expectedErrs: []wantErr{{"limit", "out_of_bounds_limit"}},
		},
		{
			name:         "a limit far above the cap is rejected",
			req:          byAccountRequest{AccountID: "1", Limit: "100000"},
			expectedErrs: []wantErr{{"limit", "out_of_bounds_limit"}},
		},
		{
			name:         "a non-boolean debits is rejected",
			req:          byAccountRequest{AccountID: "1", Debits: "yes please"},
			expectedErrs: []wantErr{{"debits", "invalid_debits"}},
		},
		{
			name:         "a non-boolean credits is rejected",
			req:          byAccountRequest{AccountID: "1", Credits: "maybe"},
			expectedErrs: []wantErr{{"credits", "invalid_credits"}},
		},
		{
			name:         "a non-boolean reversed is rejected",
			req:          byAccountRequest{AccountID: "1", Reversed: "nope"},
			expectedErrs: []wantErr{{"reversed", "invalid_reversed"}},
		},
		{
			name: "an over-cap limit is aggregated with the other failures",
			req:  byAccountRequest{AccountID: "0", Limit: "100000"},
			expectedErrs: []wantErr{
				{"id", "zero_id"},
				{"limit", "out_of_bounds_limit"},
			},
		},
		{
			name: "every problem is collected at once, in field order",
			req: byAccountRequest{
				AccountID:    "0",
				UserData128:  "abc",
				UserData64:   "-1",
				UserData32:   "nope",
				Code:         "70000",
				TimestampMin: "abc",
				TimestampMax: "abc",
				Limit:        "nope",
				Debits:       "maybe",
				Credits:      "perhaps",
				Reversed:     "possibly",
			},
			expectedErrs: []wantErr{
				{"id", "zero_id"},
				{"user_data_128", "invalid_user_data_128"},
				{"user_data_64", "invalid_user_data_64"},
				{"user_data_32", "invalid_user_data_32"},
				{"code", "invalid_code"},
				{"timestamp_min", "invalid_timestamp_min"},
				{"timestamp_max", "invalid_timestamp_max"},
				{"limit", "invalid_limit"},
				{"debits", "invalid_debits"},
				{"credits", "invalid_credits"},
				{"reversed", "invalid_reversed"},
			},
		},
	}

	for _, b := range bounds {
		t.Run(b.name, func(t *testing.T) {
			for _, tt := range tests {
				t.Run(tt.name, func(t *testing.T) {
					got, vErrs := tt.req.parse(b.maxLimit, b.defaultLimit)

					if tt.expectedErrs != nil {
						gotErrs := make([]wantErr, 0, len(vErrs))
						for _, vErr := range vErrs {
							gotErrs = append(gotErrs, wantErr{vErr.Field, vErr.Key})
						}
						if diff := cmp.Diff(tt.expectedErrs, gotErrs); diff != "" {
							t.Errorf("validation errors mismatch (-want +got):\n%s", diff)
						}
						if diff := cmp.Diff(byAccountFilter{}, got, cmpHTTPBigInt); diff != "" {
							t.Errorf("expected a zero filter alongside validation errors:\n%s", diff)
						}
						return
					}

					if vErrs != nil {
						t.Fatalf("expected no validation errors, got %+v", vErrs)
					}

					expected := tt.expected
					switch {
					case tt.limitAtCap:
						expected.Limit = uint32(b.maxLimit)
					case expected.Limit == 0:
						expected.Limit = uint32(b.defaultLimit)
					}
					if diff := cmp.Diff(expected, got, cmpHTTPBigInt); diff != "" {
						t.Errorf("mismatch (-want +got):\n%s", diff)
					}
				})
			}
		})
	}
}

func TestByAccountRequest_ParseLimitBounds(t *testing.T) {
	const maxLimit, defaultLimit = 5, 3

	t.Run("a limit above the caller's cap is rejected and the cap named", func(t *testing.T) {
		got, vErrs := byAccountRequest{AccountID: "1", Limit: "6"}.parse(maxLimit, defaultLimit)
		if diff := cmp.Diff(byAccountFilter{}, got, cmpHTTPBigInt); diff != "" {
			t.Errorf("expected a zero filter:\n%s", diff)
		}
		if len(vErrs) != 1 {
			t.Fatalf("expected 1 validation error, got %d: %v", len(vErrs), vErrs)
		}
		if vErrs[0].Field != "limit" || vErrs[0].Key != "out_of_bounds_limit" {
			t.Errorf("expected an out_of_bounds_limit error on limit, got %+v", vErrs[0])
		}
		if vErrs[0].Msg != "Limit should be at most 5." {
			t.Errorf("expected the caller's cap in the message, got %q", vErrs[0].Msg)
		}
	})

	t.Run("a limit at the caller's cap is left alone", func(t *testing.T) {
		got, vErrs := byAccountRequest{AccountID: "1", Limit: "5"}.parse(maxLimit, defaultLimit)
		if vErrs != nil {
			t.Fatalf("expected no validation errors, got %v", vErrs)
		}
		if got.Limit != maxLimit {
			t.Errorf("expected limit %d, got %d", maxLimit, got.Limit)
		}
	})

	t.Run("an absent or zero limit falls back to the caller's default", func(t *testing.T) {
		for _, raw := range []string{"", "0"} {
			got, vErrs := byAccountRequest{AccountID: "1", Limit: raw}.parse(maxLimit, defaultLimit)
			if vErrs != nil {
				t.Fatalf("expected no validation errors for limit %q, got %v", raw, vErrs)
			}
			if got.Limit != defaultLimit {
				t.Errorf("expected limit %d for %q, got %d", defaultLimit, raw, got.Limit)
			}
		}
	})
}

func TestByAccountRequest_ParseZeroIDMessage(t *testing.T) {
	_, vErrs := byAccountRequest{AccountID: "0"}.parse(account.MaxDataSize, defaultAccountListLimit)
	if len(vErrs) != 1 {
		t.Fatalf("expected 1 validation error, got %d: %v", len(vErrs), vErrs)
	}
	if vErrs[0].Msg != "Account ID should not be zero." {
		t.Errorf("unexpected message: %q", vErrs[0].Msg)
	}
}

func TestQueryRequest_Parse(t *testing.T) {
	bounds := []struct {
		name         string
		maxLimit     uint64
		defaultLimit uint64
	}{
		{"account", account.MaxDataSize, defaultAccountListLimit},
		{"transfer", transfer.MaxDataSize, defaultTransferListLimit},
	}

	tests := []struct {
		name string
		req  queryRequest
		// expected is the filter a valid request parses to. A zero Limit
		// stands for the caller's default limit, which is what an absent or
		// zero limit falls back to and is never a parse result itself.
		expected     queryFilter
		limitAtCap   bool
		expectedErrs []wantErr
	}{
		{
			name: "parses every filter",
			req: queryRequest{
				UserData128:  "1",
				UserData64:   "2",
				UserData32:   "3",
				Ledger:       "4",
				Code:         "5",
				TimestampMin: "6",
				TimestampMax: "7",
				Limit:        "8",
				Reversed:     "true",
			},
			expected: queryFilter{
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
			name:     "an empty request matches everything under the default limit",
			req:      queryRequest{},
			expected: queryFilter{},
		},
		{
			name: "explicit zero filters are treated as disabled",
			req: queryRequest{
				UserData64:   "0",
				UserData32:   "0",
				Ledger:       "0",
				Code:         "0",
				TimestampMin: "0",
				TimestampMax: "0",
			},
			expected: queryFilter{},
		},
		{
			name:     "an explicit zero limit falls back to the default",
			req:      queryRequest{Limit: "0"},
			expected: queryFilter{},
		},
		{
			name:       "a limit at the cap is left alone",
			req:        queryRequest{Limit: "8189"},
			limitAtCap: true,
		},
		{
			name:     "reversed defaults to false",
			req:      queryRequest{Ledger: "1"},
			expected: queryFilter{Ledger: 1},
		},
		{
			name:     "an explicitly disabled reversed stays false",
			req:      queryRequest{Reversed: "false"},
			expected: queryFilter{},
		},
		{
			name:     "an inverted timestamp range is accepted",
			req:      queryRequest{TimestampMin: "10", TimestampMax: "5"},
			expected: queryFilter{TimestampMin: 10, TimestampMax: 5},
		},
		{
			name:         "a non-numeric user_data_128 is rejected",
			req:          queryRequest{UserData128: "abc"},
			expectedErrs: []wantErr{{"user_data_128", "invalid_user_data_128"}},
		},
		{
			name:         "a negative user_data_128 is rejected",
			req:          queryRequest{UserData128: "-1"},
			expectedErrs: []wantErr{{"user_data_128", "negative_user_data_128"}},
		},
		{
			name:         "a user_data_128 past 128 bits is rejected",
			req:          queryRequest{UserData128: new(big.Int).Lsh(big.NewInt(1), 128).String()},
			expectedErrs: []wantErr{{"user_data_128", "out_of_bounds_user_data_128"}},
		},
		{
			name:         "a non-numeric user_data_64 is rejected",
			req:          queryRequest{UserData64: "abc"},
			expectedErrs: []wantErr{{"user_data_64", "invalid_user_data_64"}},
		},
		{
			name:         "a user_data_32 past uint32 is rejected",
			req:          queryRequest{UserData32: "4294967296"},
			expectedErrs: []wantErr{{"user_data_32", "invalid_user_data_32"}},
		},
		{
			name:         "a ledger past uint32 is rejected",
			req:          queryRequest{Ledger: "4294967296"},
			expectedErrs: []wantErr{{"ledger", "invalid_ledger"}},
		},
		{
			name:         "a negative ledger is rejected",
			req:          queryRequest{Ledger: "-1"},
			expectedErrs: []wantErr{{"ledger", "invalid_ledger"}},
		},
		{
			name:         "a code past uint16 is rejected",
			req:          queryRequest{Code: "65536"},
			expectedErrs: []wantErr{{"code", "invalid_code"}},
		},
		{
			name:         "a non-numeric timestamp_min is rejected",
			req:          queryRequest{TimestampMin: "abc"},
			expectedErrs: []wantErr{{"timestamp_min", "invalid_timestamp_min"}},
		},
		{
			name:         "a non-numeric timestamp_max is rejected",
			req:          queryRequest{TimestampMax: "abc"},
			expectedErrs: []wantErr{{"timestamp_max", "invalid_timestamp_max"}},
		},
		{
			name:         "a limit past uint32 is rejected",
			req:          queryRequest{Limit: "4294967296"},
			expectedErrs: []wantErr{{"limit", "invalid_limit"}},
		},
		{
			name:         "a limit one past the cap is rejected rather than capped",
			req:          queryRequest{Limit: "8190"},
			expectedErrs: []wantErr{{"limit", "out_of_bounds_limit"}},
		},
		{
			name:         "a limit far above the cap is rejected",
			req:          queryRequest{Limit: "100000"},
			expectedErrs: []wantErr{{"limit", "out_of_bounds_limit"}},
		},
		{
			name:         "a non-boolean reversed is rejected",
			req:          queryRequest{Reversed: "maybe"},
			expectedErrs: []wantErr{{"reversed", "invalid_reversed"}},
		},
		{
			name: "every problem is collected at once, in field order",
			req: queryRequest{
				UserData128:  "abc",
				UserData64:   "-1",
				UserData32:   "nope",
				Ledger:       "nope",
				Code:         "70000",
				TimestampMin: "abc",
				TimestampMax: "abc",
				Limit:        "100000",
				Reversed:     "maybe",
			},
			expectedErrs: []wantErr{
				{"user_data_128", "invalid_user_data_128"},
				{"user_data_64", "invalid_user_data_64"},
				{"user_data_32", "invalid_user_data_32"},
				{"ledger", "invalid_ledger"},
				{"code", "invalid_code"},
				{"timestamp_min", "invalid_timestamp_min"},
				{"timestamp_max", "invalid_timestamp_max"},
				{"limit", "out_of_bounds_limit"},
				{"reversed", "invalid_reversed"},
			},
		},
	}

	for _, b := range bounds {
		t.Run(b.name, func(t *testing.T) {
			for _, tt := range tests {
				t.Run(tt.name, func(t *testing.T) {
					got, vErrs := tt.req.parse(b.maxLimit, b.defaultLimit)

					if tt.expectedErrs != nil {
						gotErrs := make([]wantErr, 0, len(vErrs))
						for _, vErr := range vErrs {
							gotErrs = append(gotErrs, wantErr{vErr.Field, vErr.Key})
						}
						if diff := cmp.Diff(tt.expectedErrs, gotErrs); diff != "" {
							t.Errorf("validation errors mismatch (-want +got):\n%s", diff)
						}
						if diff := cmp.Diff(queryFilter{}, got, cmpHTTPBigInt); diff != "" {
							t.Errorf("expected a zero filter alongside validation errors:\n%s", diff)
						}
						return
					}

					if vErrs != nil {
						t.Fatalf("expected no validation errors, got %+v", vErrs)
					}

					expected := tt.expected
					switch {
					case tt.limitAtCap:
						expected.Limit = uint32(b.maxLimit)
					case expected.Limit == 0:
						expected.Limit = uint32(b.defaultLimit)
					}
					if diff := cmp.Diff(expected, got, cmpHTTPBigInt); diff != "" {
						t.Errorf("mismatch (-want +got):\n%s", diff)
					}
				})
			}
		})
	}
}

func TestQueryRequest_ParseLimitBounds(t *testing.T) {
	const maxLimit, defaultLimit = 5, 3

	t.Run("a limit above the caller's cap is rejected and the cap named", func(t *testing.T) {
		got, vErrs := queryRequest{Limit: "6"}.parse(maxLimit, defaultLimit)
		if got != (queryFilter{}) {
			t.Errorf("expected a zero filter, got %+v", got)
		}
		if len(vErrs) != 1 {
			t.Fatalf("expected 1 validation error, got %d: %v", len(vErrs), vErrs)
		}
		if vErrs[0].Field != "limit" || vErrs[0].Key != "out_of_bounds_limit" {
			t.Errorf("expected an out_of_bounds_limit error on limit, got %+v", vErrs[0])
		}
		if vErrs[0].Msg != "Limit should be at most 5." {
			t.Errorf("expected the caller's cap in the message, got %q", vErrs[0].Msg)
		}
	})

	t.Run("a limit at the caller's cap is left alone", func(t *testing.T) {
		got, vErrs := queryRequest{Limit: "5"}.parse(maxLimit, defaultLimit)
		if vErrs != nil {
			t.Fatalf("expected no validation errors, got %v", vErrs)
		}
		if got.Limit != maxLimit {
			t.Errorf("expected limit %d, got %d", maxLimit, got.Limit)
		}
	})

	t.Run("an absent or zero limit falls back to the caller's default", func(t *testing.T) {
		for _, raw := range []string{"", "0"} {
			got, vErrs := queryRequest{Limit: raw}.parse(maxLimit, defaultLimit)
			if vErrs != nil {
				t.Fatalf("expected no validation errors for limit %q, got %v", raw, vErrs)
			}
			if got.Limit != defaultLimit {
				t.Errorf("expected limit %d for %q, got %d", defaultLimit, raw, got.Limit)
			}
		}
	})
}
