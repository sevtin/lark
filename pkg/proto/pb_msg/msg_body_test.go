package pb_msg

import (
	"bytes"
	"testing"

	"github.com/bytedance/sonic"
	"google.golang.org/protobuf/proto"
)

func TestMessageBodyBytes(t *testing.T) {
	// bytes允许非UTF-8载荷；JSON按标准Base64编码。
	want := &Message{Body: []byte{0, 0xff, 0x80}}
	wire, err := proto.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	var decoded Message
	if err := proto.Unmarshal(wire, &decoded); err != nil || !bytes.Equal(decoded.Body, want.Body) {
		t.Fatalf("protobuf body: %x, error: %v", decoded.Body, err)
	}
	data, err := sonic.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := sonic.Unmarshal(data, &fields); err != nil || fields["body"] != "AP+A" {
		t.Fatalf("JSON body: %v, error: %v", fields["body"], err)
	}
	var restored Message
	if err := sonic.Unmarshal(data, &restored); err != nil || !bytes.Equal(restored.Body, want.Body) {
		t.Fatalf("JSON roundtrip body: %x, error: %v", restored.Body, err)
	}
}
