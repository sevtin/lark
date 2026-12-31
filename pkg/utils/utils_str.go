package utils

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/cases"
	"golang.org/x/text/language"
)

func AssembleKey(symbol string, tp string) string {
	return fmt.Sprintf("%s@%s", symbol, tp)
}

// SnakeToPascal joins underscore-separated words in PascalCase.
func SnakeToPascal(str string) string {
	parts := strings.Split(str, "_")
	for i, part := range parts {
		parts[i] = TitleCase(part)
	}
	return strings.Join(parts, "")
}

// TitleCase capitalizes words while preserving the case of the remaining letters.
func TitleCase(s string) string {
	if s == "" {
		return ""
	}
	c := cases.Title(language.English, cases.NoLower)
	return c.String(s)
}

func UpperFirst(s string) string {
	if s == "" {
		return ""
	}
	r, size := utf8.DecodeRuneInString(s)
	return string(unicode.ToUpper(r)) + s[size:]
}

func LowerFirst(s string) string {
	if s == "" {
		return ""
	}
	r, size := utf8.DecodeRuneInString(s)
	return string(unicode.ToLower(r)) + s[size:]
}

func CamelToSnake(input string) string {
	if input == "" {
		return ""
	}
	var buffer strings.Builder
	for i, r := range input {
		if unicode.IsUpper(r) {
			if i > 0 {
				buffer.WriteRune('_')
			}
			buffer.WriteRune(unicode.ToLower(r))
		} else {
			buffer.WriteRune(r)
		}
	}
	return buffer.String()
}

// LineAt returns the line at a one-based position and treats lower positions as one.
func LineAt(src string, n int) (str string) {
	if n < 1 {
		n = 1
	}
	lines := strings.Split(src, "\n")
	if len(lines) < n {
		return
	}
	str = lines[n-1]
	return
}
