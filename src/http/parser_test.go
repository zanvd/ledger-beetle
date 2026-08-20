package http

import (
	"math/big"
	"testing"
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
