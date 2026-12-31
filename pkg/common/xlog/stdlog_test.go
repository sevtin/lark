package xlog

import (
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRedirectStandardLog(t *testing.T) {
	writer, flags := log.Writer(), log.Flags()
	t.Cleanup(func() {
		log.SetOutput(writer)
		log.SetFlags(flags)
	})
	filename := filepath.Join(t.TempDir(), "standard.log")
	file, err := RedirectStandardLog(filename)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { file.Close() })
	log.Print("standard message")
	if _, err := RedirectStandardLog(t.TempDir()); err == nil {
		t.Error("redirecting to a directory should fail")
	}
	log.Print("still logging")
	data, err := os.ReadFile(filename)
	if err != nil {
		t.Fatal(err)
	}
	for _, message := range []string{"standard message", "still logging"} {
		if !strings.Contains(string(data), message) {
			t.Errorf("standard log does not contain %q: %s", message, data)
		}
	}
}
