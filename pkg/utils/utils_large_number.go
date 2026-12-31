package utils

import (
	"encoding/json"
	"fmt"

	"github.com/shopspring/decimal"
)

// ToDecimal preserves decimal strings and reports invalid or nonfinite numbers.
func ToDecimal(value any) (decimal.Decimal, error) {
	switch v := value.(type) {
	case decimal.Decimal:
		return v, nil
	case json.Number:
		return decimal.NewFromString(v.String())
	case string:
		return decimal.NewFromString(v)
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64:
		return decimal.NewFromString(ToString(v))
	default:
		return decimal.Zero, fmt.Errorf("cannot convert %T to decimal", value)
	}
}
