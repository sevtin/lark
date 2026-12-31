package utils

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"testing"
)

func TestSliceOperations(t *testing.T) {
	if got := Unique([]int{3, 1, 3, 2, 1}); !reflect.DeepEqual(got, []int{3, 1, 2}) {
		t.Fatal(got)
	}
	if got := Intersect([]int{1, 2}, []int{2, 2, 3}); !reflect.DeepEqual(got, []int{2, 2}) {
		t.Fatal(got)
	}
	if got := Difference([]int{1, 1, 2, 3}, []int{2}); !reflect.DeepEqual(got, []int{1, 1, 3}) {
		t.Fatal(got)
	}
	first := []int{1, 2}
	got := Concat(first, []int{3})
	got[0] = 9
	if first[0] != 1 {
		t.Fatal("Concat modified input")
	}
	if _, err := ParseIntRows([]string{"1,invalid"}); err == nil {
		t.Fatal("expected parse error")
	}
}

func TestJSONNumbers(t *testing.T) {
	result, err := JSONMap(struct{ ID int64 }{9007199254740993})
	if err != nil {
		t.Fatal(err)
	}
	if result["ID"] != json.Number("9007199254740993") {
		t.Fatal(result)
	}
	if _, err := JSONMap(make(chan int)); err == nil {
		t.Fatal("expected encoding error")
	}
	if _, err := ToInt64("invalid"); err == nil {
		t.Fatal("expected numeric parse error")
	}
	if got := ToString(uint64(math.MaxUint64)); got != "18446744073709551615" {
		t.Fatal(got)
	}
	if got := ToString(float32(1.2)); got != "1.2" {
		t.Fatal(got)
	}
}

func TestCompression(t *testing.T) {
	for _, codec := range []struct {
		name       string
		compress   func([]byte) ([]byte, error)
		decompress func([]byte) ([]byte, error)
	}{{"gzip", GzipCompress, GzipDecompress}, {"zlib", ZlibCompress, ZlibDecompress}} {
		t.Run(codec.name, func(t *testing.T) {
			for _, input := range [][]byte{nil, []byte("hello, 世界")} {
				encoded, err := codec.compress(input)
				if err != nil {
					t.Fatal(err)
				}
				decoded, err := codec.decompress(encoded)
				if err != nil || !bytes.Equal(input, decoded) {
					t.Fatalf("decoded %q: %v", decoded, err)
				}
			}
			if _, err := codec.decompress([]byte("invalid")); err == nil {
				t.Fatal("expected error")
			}
		})
	}
}

func TestByteConversionsCopy(t *testing.T) {
	data := []byte("hello")
	value := BytesToString(data)
	data[0] = 'x'
	if value != "hello" {
		t.Fatal("string aliases input")
	}
	converted := StringToBytes(value)
	converted[0] = 'y'
	if value != "hello" {
		t.Fatal("bytes alias input")
	}
	if got := BytesToInt32(Int32ToBytes(math.MinInt32)); got != math.MinInt32 {
		t.Fatal(got)
	}
}

func TestFieldTags(t *testing.T) {
	type record struct {
		A string `field:"a"`
		B int
		C string `field:"c"`
		D bool
	}
	for _, value := range []any{record{}, &record{}, (*record)(nil)} {
		if got := FieldTags(value); got != "a,c" {
			t.Fatal(got)
		}
	}
	for _, value := range []any{nil, 42, "text"} {
		if got := FieldTags(value); got != "" {
			t.Fatal(got)
		}
	}
}

func TestFileHelpers(t *testing.T) {
	directory := t.TempDir()
	source := filepath.Join(directory, "source")
	if err := os.WriteFile(source, []byte("unchanged"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := CopyFile(source, source); err == nil {
		t.Fatal("expected self-copy error")
	}
	data, err := os.ReadFile(source)
	if err != nil || string(data) != "unchanged" {
		t.Fatalf("source corrupted: %q %v", data, err)
	}
	if err := CopyDir(directory, filepath.Join(directory, "nested")); err == nil {
		t.Fatal("expected nested destination error")
	}
	for _, test := range []struct {
		input    string
		limit    int64
		exceeded bool
	}{{"ab", 3, false}, {"abc", 3, false}, {"abcd", 3, true}, {"a", 0, true}} {
		_, err := io.ReadAll(NewSizeLimitedReader(bytes.NewBufferString(test.input), test.limit))
		if errors.Is(err, ErrSizeLimitExceeded) != test.exceeded {
			t.Fatalf("%+v: %v", test, err)
		}
	}
	if got := DetectFileExt(nil); got != "" {
		t.Fatal(got)
	}
	if got := DetectFileExt([]byte{0x89}); got != "" {
		t.Fatal(got)
	}
	if got := DetectFileExt([]byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0, 0}); got != "png" {
		t.Fatal(got)
	}
}

func TestRandomValues(t *testing.T) {
	digits, err := RandomDigits(32)
	if err != nil || !regexp.MustCompile(`^[0-9]{32}$`).MatchString(digits) {
		t.Fatalf("%q: %v", digits, err)
	}
	if _, err := RandomDigits(-1); err == nil {
		t.Fatal("expected invalid length error")
	}
	code, err := VerificationCode()
	if err != nil || !regexp.MustCompile(`^[1-9][0-9]{5}$`).MatchString(code) {
		t.Fatalf("%q: %v", code, err)
	}
}

func TestNumericParsing(t *testing.T) {
	if value, err := ParseInt64("9223372036854775807"); err != nil || value != math.MaxInt64 {
		t.Fatalf("%d: %v", value, err)
	}
	for _, input := range []string{"invalid", "9223372036854775808"} {
		if _, err := ParseInt64(input); err == nil {
			t.Fatalf("accepted %q", input)
		}
	}
	if value, err := ParseUint8("255"); err != nil || value != 255 {
		t.Fatalf("%d: %v", value, err)
	}
	for _, input := range []string{"-1", "256", "invalid"} {
		if _, err := ParseUint8(input); err == nil {
			t.Fatalf("accepted %q", input)
		}
	}
	if _, err := ParseInt64s([]string{"1", "invalid"}); err == nil {
		t.Fatal("expected slice parse error")
	}
	values, err := SplitInt64s("1,-2,3", ",")
	if err != nil || !reflect.DeepEqual(values, []int64{1, -2, 3}) {
		t.Fatalf("%v: %v", values, err)
	}
	for _, test := range []struct {
		value float64
		want  string
	}{{42, "42"}, {1.2, "1.2"}, {1.234, "1.23"}, {1.999, "2.0"}, {-1.235, "-1.24"}, {1e20, "100000000000000000000"}} {
		if got := FloatToString(test.value); got != test.want {
			t.Fatalf("%v: %q, want %q", test.value, got, test.want)
		}
	}
}
