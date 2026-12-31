package utils

import (
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cast"
)

func Join[T any](values []T, separator string) string {
	var b strings.Builder
	for i, value := range values {
		if i > 0 {
			b.WriteString(separator)
		}
		b.WriteString(cast.ToString(value))
	}
	return b.String()
}

// Unique removes duplicates while preserving the order of first occurrence.
func Unique[T comparable](values []T) []T {
	seen := make(map[T]struct{}, len(values))
	result := make([]T, 0, len(values))
	for _, value := range values {
		if _, ok := seen[value]; !ok {
			seen[value] = struct{}{}
			result = append(result, value)
		}
	}
	return result
}

// Concat returns a new slice containing both inputs, including duplicates.
func Concat[T any](first, second []T) []T {
	result := make([]T, len(first)+len(second))
	copy(result, first)
	copy(result[len(first):], second)
	return result
}

// Intersect keeps values from second that appear in first, including duplicates.
func Intersect[T comparable](first, second []T) []T {
	seen := make(map[T]struct{}, len(first))
	for _, value := range first {
		seen[value] = struct{}{}
	}
	result := make([]T, 0)
	for _, value := range second {
		if _, ok := seen[value]; ok {
			result = append(result, value)
		}
	}
	return result
}

// Difference keeps values from first that do not appear in second.
func Difference[T comparable](first, second []T) []T {
	excluded := make(map[T]struct{}, len(second))
	for _, value := range second {
		excluded[value] = struct{}{}
	}
	result := make([]T, 0)
	for _, value := range first {
		if _, ok := excluded[value]; !ok {
			result = append(result, value)
		}
	}
	return result
}

// Reverse reverses the slice in place and returns it.
func Reverse[T any](values []T) []T {
	slices.Reverse(values)
	return values
}

func Contains[T comparable](value T, values []T) bool {
	return slices.Contains(values, value)
}

// ParseIntRows parses comma-separated integers and reports invalid values.
func ParseIntRows(rows []string) ([][]int, error) {
	result := make([][]int, len(rows))
	for i, row := range rows {
		fields := strings.Split(row, ",")
		result[i] = make([]int, len(fields))
		for j, field := range fields {
			value, err := strconv.Atoi(strings.TrimSpace(field))
			if err != nil {
				return nil, err
			}
			result[i][j] = value
		}
	}
	return result, nil
}
