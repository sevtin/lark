package utils

import "testing"

func TestCallerName(t *testing.T) {
	if got := CallerName(); got != "TestCallerName" {
		t.Fatal(got)
	}
}
