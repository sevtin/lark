package utils

import (
	"bytes"
	"testing"
)

func TestAESEncryptDecrypt(t *testing.T) {
	key := []byte("1234567890123456")
	for _, plaintext := range [][]byte{nil, []byte("hello, 世界")} {
		ciphertext, err := AESEncrypt(key, plaintext)
		if err != nil {
			t.Fatal(err)
		}
		original := bytes.Clone(ciphertext)
		decoded, err := AESDecrypt(key, ciphertext)
		if err != nil || !bytes.Equal(decoded, plaintext) {
			t.Fatalf("%q: %v", decoded, err)
		}
		if !bytes.Equal(ciphertext, original) {
			t.Fatal("decrypt modified ciphertext")
		}
	}
	if _, err := AESDecrypt(key, []byte("short")); err == nil {
		t.Fatal("expected short ciphertext error")
	}
	if _, err := AESEncrypt(nil, nil); err == nil {
		t.Fatal("expected invalid key error")
	}
}

func TestRC4Errors(t *testing.T) {
	if _, err := RC4Encrypt("value", nil); err == nil {
		t.Fatal("expected invalid key error")
	}
	if _, err := RC4Decrypt("invalid hex", []byte("key")); err == nil {
		t.Fatal("expected invalid hex error")
	}
	encoded, err := RC4Encrypt("hello", []byte("key"))
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := RC4Decrypt(encoded, []byte("key"))
	if err != nil || decoded != "hello" {
		t.Fatalf("%q: %v", decoded, err)
	}
}
