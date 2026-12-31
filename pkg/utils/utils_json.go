package utils

import "github.com/bytedance/sonic"

var jsonWithNumbers = sonic.Config{UseNumber: true, CopyString: true, ValidateString: true}.Froze()

func JSONEncodeString(value any) (string, error) {
	return sonic.ConfigStd.MarshalToString(value)
}

func JSONEncode(value any) ([]byte, error) {
	return sonic.ConfigStd.Marshal(value)
}

// JSONDecode preserves numbers as json.Number when decoding into any.
func JSONDecode(data []byte, target any) error {
	return jsonWithNumbers.Unmarshal(data, target)
}

func JSONDecodeString(data string, target any) error {
	return jsonWithNumbers.UnmarshalFromString(data, target)
}

// CopyJSON copies JSON-compatible values through serialization.
func CopyJSON(source, target any) error {
	data, err := JSONEncode(source)
	if err != nil {
		return err
	}
	return JSONDecode(data, target)
}

func JSONMap(value any) (map[string]any, error) {
	var result map[string]any
	err := CopyJSON(value, &result)
	return result, err
}
