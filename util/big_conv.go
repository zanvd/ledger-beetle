package util

import (
	"math/big"
)

func BigIntOrZeroFromPointer(i *big.Int) big.Int {
	if i == nil {
		return *big.NewInt(0)
	}
	return *i
}

func BigIntPointer(i big.Int) *big.Int {
	return &i
}
