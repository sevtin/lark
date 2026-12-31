package utils

import (
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
)

// WriteCSV writes the slice of map[string]interface{} to a CSV file.
// It flattens values using fmt.Sprint() and ensures consistent column order.
func WriteCSV(filename string, data []map[string]interface{}) (err error) {
	if len(data) == 0 {
		return errors.New("data is empty")
	}

	// 创建文件
	file, err := os.Create(filename)
	if err != nil {
		return fmt.Errorf("failed to create file: %w", err)
	}
	defer func() {
		if closeErr := file.Close(); err == nil {
			err = closeErr
		}
	}()

	return writeCSV(file, data)
}

func writeCSV(output io.Writer, data []map[string]interface{}) error {
	// 收集字段名并排序
	headerSet := make(map[string]struct{})
	for _, row := range data {
		for key := range row {
			headerSet[key] = struct{}{}
		}
	}

	headers := make([]string, 0, len(headerSet))
	for key := range headerSet {
		headers = append(headers, key)
	}
	sort.Strings(headers)

	writer := csv.NewWriter(output)

	// 写入表头
	if err := writer.Write(headers); err != nil {
		return fmt.Errorf("failed to write headers: %w", err)
	}

	// 写入每行
	for _, row := range data {
		record := make([]string, len(headers))
		for i, key := range headers {
			if val, ok := row[key]; ok {
				record[i] = fmt.Sprint(val)
			} else {
				record[i] = ""
			}
		}
		if err := writer.Write(record); err != nil {
			return fmt.Errorf("failed to write row: %w", err)
		}
	}
	writer.Flush()
	return writer.Error()
}
