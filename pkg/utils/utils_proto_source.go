package utils

import (
	"bytes"
	"errors"
	"fmt"
	"go/token"
	"os"
	"regexp"
)

var protoCommentsAndStrings = regexp.MustCompile(`(?s)/\*.*?\*/|//[^\n]*|"(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'`)

func AddRPCMethod(filePath, service, api string) error {
	if !token.IsIdentifier(service) || !token.IsIdentifier(api) {
		return errors.New("invalid service or RPC name")
	}
	content, err := os.ReadFile(filePath)
	if err != nil {
		return err
	}
	// Mask comments and strings without changing offsets before locating declarations.
	masked := protoCommentsAndStrings.ReplaceAllFunc(content, func(match []byte) []byte {
		return bytes.Repeat([]byte(" "), len(match))
	})
	declaration := regexp.MustCompile(`\bservice\s+` + regexp.QuoteMeta(service) + `\s*\{`)
	location := declaration.FindIndex(masked)
	if location == nil {
		return fmt.Errorf("service %s not found", service)
	}
	start := location[1]
	depth, end := 1, start
	for ; end < len(masked); end++ {
		if masked[end] == '{' {
			depth++
		}
		if masked[end] == '}' {
			depth--
			if depth == 0 {
				break
			}
		}
	}
	if depth != 0 {
		return errors.New("unterminated service declaration")
	}
	rpc := regexp.MustCompile(`\brpc\s+` + regexp.QuoteMeta(api) + `\s*\(`)
	if rpc.Match(masked[start:end]) {
		return nil
	}
	addition := fmt.Sprintf("\n  rpc %s(%sReq) returns(%sResp);", api, api, api)
	updated := string(content[:start]) + addition + string(content[start:])
	return os.WriteFile(filePath, []byte(updated), FileMode)
}
