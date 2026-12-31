package xlog

import (
	"fmt"
	"log"
	"os"
)

// RedirectStandardLog sends the standard library logger to filename.
// The caller owns the returned file and should close it after logging stops.
func RedirectStandardLog(filename string) (*os.File, error) {
	file, err := os.OpenFile(filename, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
	if err != nil {
		return nil, fmt.Errorf("open standard log: %w", err)
	}
	log.SetOutput(file)
	log.SetFlags(log.LstdFlags | log.Lmicroseconds)
	return file, nil
}
