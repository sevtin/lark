package utils

import (
	"encoding/csv"
	"os"
)

// ReadCSV reads all rows after the header.
func ReadCSV(path string) ([][]string, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	reader := csv.NewReader(file)
	if _, err := reader.Read(); err != nil {
		return nil, err
	}
	return reader.ReadAll()
}
