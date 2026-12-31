package utils

import (
	"regexp"
	"testing"
)

func TestNewUUID(t *testing.T) {
	pattern := regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	first, second := NewUUID(), NewUUID()
	if !pattern.MatchString(first) || !pattern.MatchString(second) || first == second {
		t.Fatalf("invalid UUIDs: %q, %q", first, second)
	}
}
