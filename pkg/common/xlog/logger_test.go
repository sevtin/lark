package xlog

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"go.uber.org/zap"
)

func TestNewRoutesLevelsAndReportsCaller(t *testing.T) {
	root := t.TempDir()
	logger, err := New(Config{Path: root, Directory: "service", Encoder: "json", ShowLine: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { logger.Close() })
	logger.Debug("debug message")
	logger.Infof("info %s", "message")
	logger.Warn("warn message")
	logger.Error("error message")
	logger.DPanic("dpanic message")
	func() {
		defer func() {
			if recover() == nil {
				t.Error("Panic did not panic")
			}
		}()
		logger.Panic("panic message")
	}()
	if err := logger.Sync(); err != nil {
		t.Fatal(err)
	}
	for _, level := range []string{"debug", "info", "warn", "error", "panic"} {
		data, err := os.ReadFile(filepath.Join(root, "service", level+".log"))
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(strings.TrimSpace(string(data)), "\n")
		wantCount := 1
		if level == "panic" {
			wantCount = 2
		}
		if len(lines) != wantCount {
			t.Fatalf("%s: got %d entries, want %d", level, len(lines), wantCount)
		}
		for _, line := range lines {
			var entry map[string]any
			if err := json.Unmarshal([]byte(line), &entry); err != nil {
				t.Fatal(err)
			}
			gotLevel := entry["level"]
			if gotLevel != level && !(level == "panic" && gotLevel == "dpanic") {
				t.Errorf("%s contains entry with level %v", level, gotLevel)
			}
			caller, _ := entry["caller"].(string)
			if !strings.Contains(caller, "xlog/logger_test.go:") {
				t.Errorf("incorrect caller: %q", caller)
			}
		}
	}
}

func TestLoadConfig(t *testing.T) {
	filename := filepath.Join(t.TempDir(), "logger.yaml")
	if err := os.WriteFile(filename, []byte("encoder: json\nsegment:\n  max_size: 10\n  compress: true\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfig(filename)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Encoder != "json" || cfg.Rotation.MaxSize != 10 || !cfg.Rotation.Compress {
		t.Fatalf("unexpected config: %+v", cfg)
	}
	if err := os.WriteFile(filename, []byte("segment: ["), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadConfig(filename); err == nil {
		t.Error("invalid YAML should fail")
	}
	if _, err := LoadConfig(filename + ".missing"); err == nil {
		t.Error("missing config should fail")
	}
}

func TestNewErrors(t *testing.T) {
	root := t.TempDir()
	filename := filepath.Join(root, "file")
	if err := os.WriteFile(filename, nil, 0600); err != nil {
		t.Fatal(err)
	}
	for _, cfg := range []Config{
		{Path: filename},
		{Path: root, Encoder: "invalid"},
		{Path: root, Rotation: RotationConfig{MaxSize: -1}},
		{Path: root, Rotation: RotationConfig{MaxAge: -1}},
		{Path: root, Rotation: RotationConfig{MaxBackups: -1}},
	} {
		if _, err := New(cfg); err == nil {
			t.Errorf("expected error for %+v", cfg)
		}
	}
}

func TestInitCallerAndFailure(t *testing.T) {
	previous := defaultLogger.logger
	t.Cleanup(func() { defaultLogger.logger.Close(); defaultLogger.logger = previous })
	root := t.TempDir()
	if err := Init(Config{Path: root, Encoder: "json", ShowLine: true}); err != nil {
		t.Fatal(err)
	}
	current := defaultLogger.logger
	if err := Init(Config{Encoder: "invalid"}); err == nil {
		t.Fatal("expected initialization to fail")
	}
	if defaultLogger.logger != current {
		t.Fatal("failed initialization replaced the default logger")
	}
	Infof("hello %s", "world")
	if err := Sync(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(root, "info.log"))
	if err != nil {
		t.Fatal(err)
	}
	var entry map[string]any
	if err := json.Unmarshal(data, &entry); err != nil {
		t.Fatal(err)
	}
	caller, _ := entry["caller"].(string)
	if entry["message"] != "hello world" || !strings.Contains(caller, "xlog/logger_test.go:") {
		t.Fatalf("unexpected entry: %s", data)
	}
}

func TestConcurrentInitAndLogging(t *testing.T) {
	previous := defaultLogger.logger
	defaultLogger.logger = &Logger{SugaredLogger: zap.NewNop().Sugar()}
	t.Cleanup(func() { defaultLogger.logger.Close(); defaultLogger.logger = previous })
	root := t.TempDir()
	var workers sync.WaitGroup
	for range 4 {
		workers.Go(func() {
			for range 50 {
				Debug("debug")
				Infof("info %d", 1)
				Warn("warn")
				Errorf("error %d", 1)
			}
		})
	}
	for range 10 {
		if err := Init(Config{Path: root}); err != nil {
			t.Error(err)
		}
	}
	workers.Wait()
}

func TestConfiguredStacktrace(t *testing.T) {
	for _, key := range []string{"", "trace"} {
		t.Run("key="+key, func(t *testing.T) {
			root := t.TempDir()
			logger, err := New(Config{Path: root, Encoder: "json", StacktraceKey: key})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { logger.Close() })
			logger.Warn("warning")
			logger.Error("error")
			for _, level := range []string{"warn", "error"} {
				data, err := os.ReadFile(filepath.Join(root, level+".log"))
				if err != nil {
					t.Fatal(err)
				}
				var entry map[string]any
				if err := json.Unmarshal(data, &entry); err != nil {
					t.Fatal(err)
				}
				trace, present := entry["trace"]
				want := key != "" && level == "error"
				if present != want {
					t.Fatalf("%s stacktrace present=%v, want %v: %s", level, present, want, data)
				}
				if want && !strings.Contains(trace.(string), "xlog.TestConfiguredStacktrace") {
					t.Fatalf("stacktrace does not contain the caller: %v", trace)
				}
			}
		})
	}
}
