package http

import (
	"fmt"
	"math/big"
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
