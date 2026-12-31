package ws

import (
	"encoding/json"
	"testing"
)

func TestStreamDecodePreservesNumber(t *testing.T) {
	var stream Stream
	if err := stream.decode([]byte(`{"method":"CUSTOM","data":9007199254740993}`)); err != nil {
		t.Fatal(err)
	}
	number, ok := stream.Data.(json.Number)
	if !ok || number.String() != "9007199254740993" {
		t.Fatalf("numeric application data lost precision: %#v", stream.Data)
	}
}

func FuzzStreamDecodeRejectsInvalidJSON(f *testing.F) {
	for _, payload := range []string{
		`{"method":"CUSTOM","data":["A"]}`,
		`{"method":"CUSTOM"}garbage`,
		`{"method":"CUSTOM"}{"method":"OTHER"}`,
		"{}\x00", "{}]", "{} \n\t", "null",
	} {
		f.Add([]byte(payload))
	}
	f.Fuzz(func(t *testing.T, payload []byte) {
		var stream Stream
		if err := stream.decode(payload); err == nil && !json.Valid(payload) {
			t.Fatalf("accepted invalid JSON: %q", payload)
		}
	})
}

func BenchmarkStreamDecode(b *testing.B) {
	payload := []byte(`{"method":"CUSTOM","data":["first","second"]}`)
	b.ReportAllocs()
	for b.Loop() {
		var stream Stream
		if err := stream.decode(payload); err != nil {
			b.Fatal(err)
		}
	}
}
