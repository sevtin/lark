package utils

import (
	"math"
	"strconv"
	"strings"
)

func Int64ToString(val int64) string {
	return strconv.FormatInt(val, 10)
}

func Int32ToString(val int32) string {
	return strconv.FormatInt(int64(val), 10)
}

func IntToString(val int) string {
	return strconv.Itoa(val)
}

func ParseInt64(value string) (int64, error) {
	return strconv.ParseInt(value, 10, 64)
}

func ParseUint8(value string) (uint8, error) {
	result, err := strconv.ParseUint(value, 10, 8)
	return uint8(result), err
}

func ParseInt64s(values []string) ([]int64, error) {
	result := make([]int64, len(values))
	for i, value := range values {
		parsed, err := ParseInt64(value)
		if err != nil {
			return nil, err
		}
		result[i] = parsed
	}
	return result, nil
}

func SplitInt64s(value, separator string) ([]int64, error) {
	return ParseInt64s(strings.Split(value, separator))
}

func FormatInt64s(values []int64) []string {
	result := make([]string, len(values))
	for i, value := range values {
		result[i] = Int64ToString(value)
	}
	return result
}

// FloatToString rounds to two decimal places and omits a trailing zero.
// Values that are already integers are formatted without a decimal point.
func FloatToString(value float64) string {
	if value == math.Trunc(value) {
		return strconv.FormatFloat(value, 'f', 0, 64)
	}
	rounded := math.Round(value*100) / 100
	return strings.TrimSuffix(strconv.FormatFloat(rounded, 'f', 2, 64), "0")
}
