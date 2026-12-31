package xlog

import (
	"compress/gzip"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"go.uber.org/zap"
)

type reentrantMessage struct{ run func() }

func (m reentrantMessage) String() string {
	m.run()
	return "outer message"
}

func TestReentrantFormatting(t *testing.T) {
	if os.Getenv("XLOG_TEST_REENTRANT") == "1" {
		cfg := Config{Path: t.TempDir(), Encoder: "json"}
		if err := Init(cfg); err != nil {
			t.Fatal(err)
		}
		defer Close()
		message := reentrantMessage{run: func() {
			Info("nested message")
			if err := Close(); err != nil {
				t.Fatal(err)
			}
			if err := Init(cfg); err != nil {
				t.Fatal(err)
			}
		}}
		for _, log := range []func(...any){Debug, Info, Warn, Error} {
			log(message)
		}
		for _, log := range []func(string, ...any){Debugf, Infof, Warnf, Errorf} {
			log("value: %s", message)
		}
		data, err := os.ReadFile(filepath.Join(cfg.Path, "info.log"))
		if err != nil || !strings.Contains(string(data), "outer message") {
			t.Fatalf("outer log missing: %q, error=%v", data, err)
		}
		return
	}
	// Bound deadlocks to a child process so regressions cannot hang the test suite.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, executable, "-test.run=^TestReentrantFormatting$")
	cmd.Env = append(os.Environ(), "XLOG_TEST_REENTRANT=1")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("reentrant logging failed: %v, timeout=%v\n%s", err, ctx.Err(), output)
	}
}

func rotationWorkers() int {
	stack := make([]byte, 1<<20)
	n := runtime.Stack(stack, true)
	return strings.Count(string(stack[:n]), ").millRun(")
}

func TestRepeatedInitStopsRotationWorkers(t *testing.T) {
	previous := defaultLogger.logger
	defaultLogger.logger = &Logger{SugaredLogger: zap.NewNop().Sugar()}
	t.Cleanup(func() { Close(); defaultLogger.logger = previous })
	before := rotationWorkers()
	cfg := Config{Path: t.TempDir(), Rotation: RotationConfig{MaxBackups: 1, Compress: true}}
	for range 20 {
		if err := Init(cfg); err != nil {
			t.Fatal(err)
		}
		Info("start rotation worker")
	}
	if err := Close(); err != nil {
		t.Fatal(err)
	}
	if after := rotationWorkers(); after != before {
		t.Fatalf("rotation workers leaked: before=%d after=%d", before, after)
	}
}

func TestRotationCompressesAndCleansLegacyBackups(t *testing.T) {
	root := t.TempDir()
	// The old implementation used this archive naming convention. Retention
	// must keep recognizing these files after the dependency change.
	legacy := filepath.Join(root, "info-"+time.Now().UTC().Add(-48*time.Hour).Format("2006-01-02T15-04-05.000")+".log")
	if err := os.WriteFile(legacy, []byte("expired backup"), 0600); err != nil {
		t.Fatal(err)
	}
	logger, err := New(Config{Path: root, Rotation: RotationConfig{MaxSize: 1, MaxAge: 1, MaxBackups: 1, Compress: true}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { logger.Close() })
	first := "first " + strings.Repeat("x", 600_000)
	second := "second " + strings.Repeat("y", 600_000)
	logger.Info(first)
	logger.Info(second)
	if err := logger.Sync(); err != nil {
		t.Fatal(err)
	}
	// Close must wait for the pending compression/retention work to finish.
	if err := logger.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(legacy); !os.IsNotExist(err) {
		t.Fatalf("legacy backup was not removed: %v", err)
	}
	backups, err := filepath.Glob(filepath.Join(root, "info-*.log.gz"))
	if err != nil || len(backups) != 1 {
		t.Fatalf("want one compressed backup, got %v, error=%v", backups, err)
	}
	file, err := os.Open(backups[0])
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	archive, err := gzip.NewReader(file)
	if err != nil {
		t.Fatal(err)
	}
	defer archive.Close()
	data, err := io.ReadAll(archive)
	if err != nil || !strings.Contains(string(data), first) {
		t.Fatalf("compressed backup is incomplete: error=%v", err)
	}
	data, err = os.ReadFile(filepath.Join(root, "info.log"))
	if err != nil || !strings.Contains(string(data), second) {
		t.Fatalf("active log is incomplete: error=%v", err)
	}
}
