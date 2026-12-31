package xlog

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestRedirectStderr(t *testing.T) {
	// Run in a child process to preserve the test runner's stderr descriptor.
	if filename := os.Getenv("XLOG_TEST_STDERR"); filename != "" {
		if err := RedirectStderr(filename); err != nil {
			t.Fatal(err)
		}
		os.Stderr.WriteString("stderr message\n")
		panic("runtime panic message")
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	filename := filepath.Join(t.TempDir(), "stderr.log")
	cmd := exec.Command(executable, "-test.run=^TestRedirectStderr$")
	cmd.Env = append(os.Environ(), "XLOG_TEST_STDERR="+filename)
	if output, err := cmd.CombinedOutput(); err == nil {
		t.Fatalf("expected child process to panic: %s", output)
	}
	data, err := os.ReadFile(filename)
	if err != nil {
		t.Fatal(err)
	}
	for _, message := range []string{"stderr message", "runtime panic message"} {
		if !strings.Contains(string(data), message) {
			t.Errorf("stderr log does not contain %q: %s", message, data)
		}
	}
}

func TestRedirectClosedStderr(t *testing.T) {
	if filename := os.Getenv("XLOG_TEST_CLOSED_STDERR"); filename != "" {
		if err := unix.Close(unix.Stderr); err != nil {
			t.Fatal(err)
		}
		if err := RedirectStderr(filename); err != nil {
			t.Fatal(err)
		}
		// Force finalizers to run before writing, guarding against an os.File
		// wrapper accidentally retaining ownership of the reused descriptor.
		runtime.GC()
		if _, err := os.Stderr.WriteString("restored stderr\n"); err != nil {
			t.Fatal(err)
		}
		flags, err := unix.FcntlInt(uintptr(unix.Stderr), unix.F_GETFD, 0)
		if err != nil || flags&unix.FD_CLOEXEC != 0 {
			t.Fatalf("stderr would be lost on exec: flags=%d error=%v", flags, err)
		}
		return
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	filename := filepath.Join(t.TempDir(), "closed-stderr.log")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, executable, "-test.run=^TestRedirectClosedStderr$")
	cmd.Env = append(os.Environ(), "XLOG_TEST_CLOSED_STDERR="+filename)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("child failed: %v\n%s", err, output)
	}
	data, err := os.ReadFile(filename)
	if err != nil || !strings.Contains(string(data), "restored stderr") {
		t.Fatalf("stderr was not restored: data=%q error=%v", data, err)
	}
}

func TestRedirectStderrOpenError(t *testing.T) {
	if err := RedirectStderr(t.TempDir()); err == nil {
		t.Error("redirecting to a directory should fail")
	}
}
