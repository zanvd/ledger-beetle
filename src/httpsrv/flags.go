package httpsrv

// flagBit pairs a boolean flag field with the TigerBeetle bit position it
// occupies. Flags structs (AccountFlags, TransferFlags) build a []flagBit
// from their fields and hand it to encodeFlags/decodeFlags, so each bit
// position is declared exactly once and the encode/decode directions can't
// drift out of sync with each other.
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
