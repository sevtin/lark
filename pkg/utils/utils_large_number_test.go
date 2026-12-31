package utils

import (
	"encoding/json"
	"math"
	"testing"
)

func TestToDecimal(t *testing.T) {
	for _, test := range []struct {
		value any
		want  string
	}{{42, "42"}, {int64(-42), "-42"}, {uint64(math.MaxUint64), "18446744073709551615"}, {float32(1.2), "1.2"}, {1.25, "1.25"}, {json.Number("9007199254740993.01"), "9007199254740993.01"}, {"0.001", "0.001"}} {
		got, err := ToDecimal(test.value)
		if err != nil || got.String() != test.want {
			t.Fatalf("%v: %s, %v", test.value, got, err)
		}
	}
	for _, value := range []any{nil, struct{}{}, "invalid", math.NaN(), math.Inf(1)} {
		if _, err := ToDecimal(value); err == nil {
			t.Fatalf("accepted %v", value)
		}
	}
}
