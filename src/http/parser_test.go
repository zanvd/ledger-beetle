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
