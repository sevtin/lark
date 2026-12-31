package utils

import (
	"fmt"
)

type integer interface {
	~int | ~int8 | ~int16 | ~int32 | ~int64 | ~uint | ~uint8 | ~uint16 | ~uint32 | ~uint64 | ~uintptr
}

func MarketPartitionSuffix[T integer](marketId T) string {
	return fmt.Sprintf("_%v", marketId%10)
}

func ServerPartitionSuffix[T integer](svrId T) string {
	return fmt.Sprintf("_%v", svrId%10)
}
