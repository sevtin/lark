package utils

import "testing"

func TestBase64(t *testing.T) {
	str := Base64Encode([]byte("1234567890123456"))
	buf, err := Base64Decode(str)
	if err != nil {
		t.Fatal(err)
	}
	if string(buf) != "1234567890123456" {
		t.Fatal("not equal")
	}
}
