package utils

import (
	"runtime"
	"strings"
)

// CallerName returns the calling function's unqualified name.
func CallerName() string {
	pc, _, _, ok := runtime.Caller(1)
	if !ok {
		return ""
	}
	function := runtime.FuncForPC(pc)
	if function == nil {
		return ""
	}
	name := function.Name()
	return name[strings.LastIndexByte(name, '.')+1:]
}
