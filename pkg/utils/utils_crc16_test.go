package utils

import "testing"

func TestCRC16(t *testing.T) {
	if got := CRC16([]byte("123456789")); got != 0x31c3 {
		t.Fatalf("CRC16 = %x", got)
	}
}

func TestClusterSlot(t *testing.T) {
	for _, test := range []struct {
		key  string
		slot uint16
	}{{"1722830", 1372}, {"1722826", 5803}, {"1721060", 2260}, {"1721067", 14387}, {"rt:r:{1722830}", 1372}} {
		if got := ClusterSlot(test.key); got != test.slot {
			t.Fatalf("%q: %d, want %d", test.key, got, test.slot)
		}
	}
	for _, key := range []string{"{}", "foo{bar", "foo{}{bar}"} {
		if got := ClusterSlot(key); got != CRC16([]byte(key))%16384 {
			t.Fatalf("invalid hash tag: %q", key)
		}
	}
}
