package grpcsrv

import (
	"testing"

	"github.com/google/go-cmp/cmp"
	"google.golang.org/protobuf/testing/protocmp"

	ledgerv1 "ledger-beetle/grpcsrv/gen/ledger/v1"
)

func TestAccountFlags_RoundTrip(t *testing.T) {
	tests := []struct {
		name  string
		proto *ledgerv1.AccountFlags
		flags uint16
	}{
		{"none", &ledgerv1.AccountFlags{}, 0},
		{"linked", &ledgerv1.AccountFlags{Linked: true}, 1 << 0},
		{"debits must not exceed credits", &ledgerv1.AccountFlags{DebitsMustNotExceedCredits: true}, 1 << 1},
		{"credits must not exceed debits", &ledgerv1.AccountFlags{CreditsMustNotExceedDebits: true}, 1 << 2},
		{"history", &ledgerv1.AccountFlags{History: true}, 1 << 3},
		{"imported", &ledgerv1.AccountFlags{Imported: true}, 1 << 4},
		{"closed", &ledgerv1.AccountFlags{Closed: true}, 1 << 5},
		{
			name: "all",
			proto: &ledgerv1.AccountFlags{
				Linked:                     true,
				DebitsMustNotExceedCredits: true,
				CreditsMustNotExceedDebits: true,
				History:                    true,
				Imported:                   true,
				Closed:                     true,
			},
			flags: 0b111111,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := accountFlagsFromProto(tt.proto); got != tt.flags {
				t.Errorf("expected flags %06b, got %06b", tt.flags, got)
			}
			if diff := cmp.Diff(tt.proto, newProtoAccountFlags(tt.flags), protocmp.Transform()); diff != "" {
				t.Errorf("unexpected flags message (-want +got):\n%s", diff)
			}
		})
	}
}

func TestAccountFlagsFromProto_NilIsNoFlags(t *testing.T) {
	if got := accountFlagsFromProto(nil); got != 0 {
		t.Errorf("expected an omitted flags message to set no flag, got %06b", got)
	}
}

func TestNewProtoAccountFlags_IgnoresUndefinedBits(t *testing.T) {
	got := newProtoAccountFlags(1<<15 | 1<<6)
	if diff := cmp.Diff(&ledgerv1.AccountFlags{}, got, protocmp.Transform()); diff != "" {
		t.Errorf("unexpected flags message (-want +got):\n%s", diff)
	}
}

func TestTransferFlags_RoundTrip(t *testing.T) {
	tests := []struct {
		name  string
		proto *ledgerv1.TransferFlags
		flags uint16
	}{
		{"none", &ledgerv1.TransferFlags{}, 0},
		{"linked", &ledgerv1.TransferFlags{Linked: true}, 1 << 0},
		{"pending", &ledgerv1.TransferFlags{Pending: true}, 1 << 1},
		{"post pending transfer", &ledgerv1.TransferFlags{PostPendingTransfer: true}, 1 << 2},
		{"void pending transfer", &ledgerv1.TransferFlags{VoidPendingTransfer: true}, 1 << 3},
		{"balancing debit", &ledgerv1.TransferFlags{BalancingDebit: true}, 1 << 4},
		{"balancing credit", &ledgerv1.TransferFlags{BalancingCredit: true}, 1 << 5},
		{"closing debit", &ledgerv1.TransferFlags{ClosingDebit: true}, 1 << 6},
		{"closing credit", &ledgerv1.TransferFlags{ClosingCredit: true}, 1 << 7},
		{"imported", &ledgerv1.TransferFlags{Imported: true}, 1 << 8},
		{
			name: "all",
			proto: &ledgerv1.TransferFlags{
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
			flags: 0b111111111,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := transferFlagsFromProto(tt.proto); got != tt.flags {
				t.Errorf("expected flags %09b, got %09b", tt.flags, got)
			}
			if diff := cmp.Diff(tt.proto, newProtoTransferFlags(tt.flags), protocmp.Transform()); diff != "" {
				t.Errorf("unexpected flags message (-want +got):\n%s", diff)
			}
		})
	}
}

func TestTransferFlagsFromProto_NilIsNoFlags(t *testing.T) {
	if got := transferFlagsFromProto(nil); got != 0 {
		t.Errorf("expected an omitted flags message to set no flag, got %09b", got)
	}
}

func TestFlagsFromProto_AccountAndTransferBitsAreDistinct(t *testing.T) {
	if got := accountFlagsFromProto(&ledgerv1.AccountFlags{Imported: true}); got != 1<<4 {
		t.Errorf("expected an imported account to be %06b, got %06b", 1<<4, got)
	}
	if got := transferFlagsFromProto(&ledgerv1.TransferFlags{Imported: true}); got != 1<<8 {
		t.Errorf("expected an imported transfer to be %09b, got %09b", 1<<8, got)
	}
}
