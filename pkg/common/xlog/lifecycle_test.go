package xlog

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

func TestInitAndCloseLifecycle(t *testing.T) {
	previous := defaultLogger.logger
	defaultLogger.logger = &Logger{SugaredLogger: zap.NewNop().Sugar()}
	t.Cleanup(func() { Close(); defaultLogger.logger = previous })
	cfg := Config{Path: t.TempDir()}
	for range 20 {
		if err := Init(cfg); err != nil {
			t.Fatal(err)
		}
		Info("new logger")
	}
	if err := Close(); err != nil {
		t.Fatal(err)
	}
	if err := Close(); err != nil {
		t.Fatal(err)
	}
	if err := Init(cfg); err != nil {
		t.Fatalf("reinitialize after Close: %v", err)
	}
	Info("reinitialized")
}

// Like the official integration, creating a logger does not open its files.
func TestNewOpensFilesOnFirstWrite(t *testing.T) {
	root := t.TempDir()
	logger, err := New(Config{Path: root})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { logger.Close() })
	filename := filepath.Join(root, "info.log")
	if _, err := os.Stat(filename); !os.IsNotExist(err) {
		t.Fatalf("file exists before first write: %v", err)
	}
	logger.Info("first write")
	if _, err := os.Stat(filename); err != nil {
		t.Fatal(err)
	}
}

func TestConsoleReportsSyncAndWriteErrors(t *testing.T) {
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	defer writer.Close()
	logger := zap.New(newConsoleCore(Config{}, writer)).Sugar()
	logger.Info("pipe message")
	if err := logger.Sync(); err == nil {
		t.Fatal("expected Sync to report the unsupported pipe operation")
	}
	buffer := make([]byte, 1024)
	n, err := reader.Read(buffer)
	if err != nil || !strings.Contains(string(buffer[:n]), "pipe message") {
		t.Fatalf("pipe output: %q, error=%v", buffer[:n], err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := logger.Desugar().Core().Write(zapcore.Entry{Level: zap.InfoLevel, Message: "closed pipe"}, nil); err == nil {
		t.Error("console writer swallowed a write error")
	}
}
