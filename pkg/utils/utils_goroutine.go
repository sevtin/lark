package utils

import (
	"runtime"
	"strconv"
	"strings"
)

// GoroutineID extracts the ID from runtime diagnostics; Go provides no stable ID API.
func GoroutineID() int {
	var buf [64]byte
	n := runtime.Stack(buf[:], false)
	fields := strings.Fields(string(buf[:n]))
	if len(fields) < 2 {
		return 0
	}
	id, _ := strconv.Atoi(fields[1])
	return id
}
