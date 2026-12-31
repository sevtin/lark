package xgin

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
)

// parseInteger accepts decimal integer values without coercing booleans,
// truncating fractions or wrapping values outside the requested bit size.
func parseInteger(value any, bitSize int) (int64, error) {
	var text string
	switch v := value.(type) {
	case string, json.Number, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		text = fmt.Sprint(v)
	case float64:
		if math.Trunc(v) != v {
			return 0, fmt.Errorf("invalid integer value %v", value)
		}
		text = strconv.FormatFloat(v, 'f', 0, 64)
	case float32:
		return parseInteger(float64(v), bitSize)
	default:
		return 0, fmt.Errorf("unsupported integer value %T", value)
	}
	return strconv.ParseInt(text, 10, bitSize)
}
