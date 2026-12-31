package utils

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
)

// ToString 获取变量的字符串值
// 浮点型 3.0将会转换成字符串3, "3"
// 非数值或字符类型的变量将会被转换成JSON格式字符串
func ToString(value interface{}) string {
	var key string
	if value == nil {
		return key
	}
	switch v := value.(type) {
	case string:
		key = v
	case float64:
		key = strconv.FormatFloat(v, 'f', -1, 64)
	case float32:
		key = strconv.FormatFloat(float64(v), 'f', -1, 32)
	case int:
		key = strconv.Itoa(v)
	case uint:
		key = strconv.FormatUint(uint64(v), 10)
	case int8:
		key = strconv.Itoa(int(v))
	case uint8:
		key = strconv.FormatUint(uint64(v), 10)
	case int16:
		key = strconv.Itoa(int(v))
	case uint16:
		key = strconv.FormatUint(uint64(v), 10)
	case int32:
		key = strconv.Itoa(int(v))
	case uint32:
		key = strconv.FormatUint(uint64(v), 10)
	case int64:
		key = strconv.FormatInt(v, 10)
	case uint64:
		key = strconv.FormatUint(v, 10)
	case []byte:
		key = string(v)
	default:
		key, _ = JSONEncodeString(value)
	}
	return key
}

func ToInt(value any) (int, error) {
	result, err := toSignedInteger(value, strconv.IntSize)
	return int(result), err
}

func ToInt64(value any) (int64, error) {
	return toSignedInteger(value, 64)
}

func ToInt32(value any) (int32, error) {
	result, err := toSignedInteger(value, 32)
	return int32(result), err
}

// toSignedInteger preserves truncation of finite floats but rejects overflow.
func toSignedInteger(value any, bits int) (int64, error) {
	var result int64
	switch v := value.(type) {
	case int:
		result = int64(v)
	case int8:
		result = int64(v)
	case int16:
		result = int64(v)
	case int32:
		result = int64(v)
	case int64:
		result = v
	case uint:
		return toSignedInteger(uint64(v), bits)
	case uint8:
		return toSignedInteger(uint64(v), bits)
	case uint16:
		return toSignedInteger(uint64(v), bits)
	case uint32:
		return toSignedInteger(uint64(v), bits)
	case uint64:
		if v > math.MaxInt64 {
			return 0, fmt.Errorf("value %v overflows int%d", v, bits)
		}
		result = int64(v)
	case float32:
		return toSignedInteger(float64(v), bits)
	case float64:
		truncated := math.Trunc(v)
		limit := math.Exp2(float64(bits - 1))
		if math.IsNaN(v) || truncated < -limit || truncated >= limit {
			return 0, fmt.Errorf("value %v overflows int%d", v, bits)
		}
		return int64(truncated), nil
	case string:
		return strconv.ParseInt(v, 10, bits)
	case json.Number:
		return strconv.ParseInt(v.String(), 10, bits)
	default:
		return 0, fmt.Errorf("cannot convert %T to int%d", value, bits)
	}
	minimum := int64(-1) << (bits - 1)
	if result < minimum || result > ^minimum {
		return 0, fmt.Errorf("value %v overflows int%d", value, bits)
	}
	return result, nil
}

func ToFloat64(value any) (float64, error) {
	switch v := value.(type) {
	case float64:
		return v, nil
	case float32:
		return float64(v), nil
	case int:
		return float64(v), nil
	case int8:
		return float64(v), nil
	case int16:
		return float64(v), nil
	case int32:
		return float64(v), nil
	case int64:
		return float64(v), nil
	case uint:
		return float64(v), nil
	case uint8:
		return float64(v), nil
	case uint16:
		return float64(v), nil
	case uint32:
		return float64(v), nil
	case uint64:
		return float64(v), nil
	case string:
		return strconv.ParseFloat(v, 64)
	case json.Number:
		return v.Float64()
	default:
		return 0, fmt.Errorf("cannot convert %T to float64", value)
	}
}

// TryToInt returns zero for invalid, overflowing, or fractional values.
func TryToInt(value any) int {
	switch v := value.(type) {
	case float64:
		if math.Trunc(v) != v {
			return 0
		}
	case float32:
		if math.Trunc(float64(v)) != float64(v) {
			return 0
		}
	}
	result, err := ToInt(value)
	if err != nil {
		return 0
	}
	return result
}
