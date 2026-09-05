package grpcsrv

import (
	ledgerv1 "ledger-beetle/grpcsrv/gen/ledger/v1"
)

// flagBit pairs a boolean flag field with the TigerBeetle bit position it
// occupies. The flag messages (ledgerv1.AccountFlags, ledgerv1.TransferFlags)
// have a []flagBit built from their fields and handed to
// encodeFlags/decodeFlags, so each bit position is declared exactly once and
// the encode/decode directions can't drift out of sync with each other.
type flagBit struct {
	bit uint
	val *bool
}

func encodeFlags(bits []flagBit) uint16 {
	var flags uint16
	for _, b := range bits {
		if *b.val {
			flags |= 1 << b.bit
		}
	}
	return flags
}

func decodeFlags(flags uint16, bits []flagBit) {
	for _, b := range bits {
		*b.val = flags&(1<<b.bit) != 0
	}
}

// accountFlagBits pairs each field of f with its TigerBeetle bit position (see
// https://docs.tigerbeetle.com/reference/account/#flags). The protobuf field
// numbers in account.proto are unrelated to these positions, so this is the
// only place the two are tied together.
func accountFlagBits(f *ledgerv1.AccountFlags) []flagBit {
	return []flagBit{
		{0, &f.Linked},
		{1, &f.DebitsMustNotExceedCredits},
		{2, &f.CreditsMustNotExceedDebits},
		{3, &f.History},
		{4, &f.Imported},
		{5, &f.Closed},
	}
}

// accountFlagsFromProto reads the flags message a caller sent. An omitted one
// decodes to nil, which means no flag is set — the same as an empty message.
func accountFlagsFromProto(f *ledgerv1.AccountFlags) uint16 {
	if f == nil {
		return 0
	}
	return encodeFlags(accountFlagBits(f))
}

func newProtoAccountFlags(flags uint16) *ledgerv1.AccountFlags {
	f := &ledgerv1.AccountFlags{}
	decodeFlags(flags, accountFlagBits(f))
	return f
}

// transferFlagBits pairs each field of f with its TigerBeetle bit position (see
// https://docs.tigerbeetle.com/reference/transfer/#flags). See accountFlagBits.
func transferFlagBits(f *ledgerv1.TransferFlags) []flagBit {
	return []flagBit{
		{0, &f.Linked},
		{1, &f.Pending},
		{2, &f.PostPendingTransfer},
		{3, &f.VoidPendingTransfer},
		{4, &f.BalancingDebit},
		{5, &f.BalancingCredit},
		{6, &f.ClosingDebit},
		{7, &f.ClosingCredit},
		{8, &f.Imported},
	}
}

// transferFlagsFromProto reads the flags message a caller sent. An omitted one
// decodes to nil, which means no flag is set — the same as an empty message.
func transferFlagsFromProto(f *ledgerv1.TransferFlags) uint16 {
	if f == nil {
		return 0
	}
	return encodeFlags(transferFlagBits(f))
}

func newProtoTransferFlags(flags uint16) *ledgerv1.TransferFlags {
	f := &ledgerv1.TransferFlags{}
	decodeFlags(flags, transferFlagBits(f))
	return f
}
