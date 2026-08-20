package http

import (
	"fmt"
	"math/big"
	"strconv"
	"strings"
)

func parseStrToBigInt(str string, fieldKey string, fieldName string) (*big.Int, *validationErr) {
	bigInt, ok := new(big.Int).SetString(str, 10)
	switch {
	case !ok:
		return bigInt, &validationErr{
			Field: fieldKey,
			Key:   fmt.Sprintf("invalid_%s", fieldKey),
			Msg:   fmt.Sprintf("%s should be a base 10 unsigned integer.", fieldName),
		}
	case bigInt.BitLen() > 128:
		return bigInt, &validationErr{
			Field: fieldKey,
			Key:   fmt.Sprintf("out_of_bounds_%s", fieldKey),
			Msg:   fmt.Sprintf("%s should be at most 128 bits.", fieldName),
		}
	case bigInt.Sign() < 0:
		return bigInt, &validationErr{
			Field: fieldKey,
			Key:   fmt.Sprintf("negative_%s", fieldKey),
			Msg:   fmt.Sprintf("%s should not be negative.", fieldName),
		}
	}
	return bigInt, nil
}

// parseUintQuery parses an optional unsigned integer query parameter. An
// absent (empty) value yields zero, which is how TigerBeetle spells "this
// filter is disabled", so omitting a parameter is not an error. bitSize
// bounds the value so the caller can narrow the result without truncating.
func parseUintQuery(raw string, bitSize int, fieldKey string, fieldName string) (uint64, *validationErr) {
	if raw == "" {
		return 0, nil
	}
	v, err := strconv.ParseUint(raw, 10, bitSize)
	if err != nil {
		return 0, &validationErr{
			Field: fieldKey,
			Key:   fmt.Sprintf("invalid_%s", fieldKey),
			Msg:   fmt.Sprintf("%s should be a base 10 unsigned integer of at most %d bits.", fieldName, bitSize),
		}
	}
	return v, nil
}

// parseBoolQuery parses an optional boolean query parameter, accepting the
// same spellings as strconv.ParseBool ("true"/"false", "1"/"0", ...). An
// absent (empty) value yields false without an error, so a caller can tell
// "not requested" apart from "explicitly disabled" by checking the raw
// string itself.
func parseBoolQuery(raw string, fieldKey string, fieldName string) (bool, *validationErr) {
	if raw == "" {
		return false, nil
	}
	v, err := strconv.ParseBool(raw)
	if err != nil {
		return false, &validationErr{
			Field: fieldKey,
			Key:   fmt.Sprintf("invalid_%s", fieldKey),
			Msg:   fmt.Sprintf("%s should be a boolean.", fieldName),
		}
	}
	return v, nil
}

// parseIDListQuery parses a comma-separated list of ids from a query
// parameter, e.g. "1, 2,3". Empty entries (including an entirely empty or
// whitespace-only raw string) are skipped rather than rejected, so callers
// can distinguish "no ids provided" from "an id failed to parse" and report
// them with distinct error keys.
func parseIDListQuery(raw string) ([]*big.Int, *validationErr) {
	parts := strings.Split(strings.TrimSpace(raw), ",")
	ids := make([]*big.Int, 0, len(parts))
	for _, p := range parts {
		idStr := strings.TrimSpace(p)
		if idStr == "" {
			continue
		}
		id, vErr := parseStrToBigInt(idStr, "id", "ID")
		if vErr != nil {
			return nil, vErr
		}
		ids = append(ids, id)
	}
	return ids, nil
}
