package http

import (
	"fmt"
	"math/big"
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
