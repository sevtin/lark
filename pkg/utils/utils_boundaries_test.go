package utils

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"testing/iotest"
	"time"
)

func TestMIMETypeByExtAcceptsDottedAndBareSuffix(t *testing.T) {
	for _, suffix := range []string{"png", ".png", ".PNG"} {
		if got := MIMETypeByExt(suffix); got != "image/png" {
			t.Errorf("MIMETypeByExt(%q) = %q", suffix, got)
		}
	}
	if got := MIMETypeByExt("unknown"); got != "application/octet-stream" {
		t.Errorf("unknown suffix: %q", got)
	}
}

func TestBusinessTimeRoundTripWithMilliseconds(t *testing.T) {
	location := time.FixedZone("test", 9*int(time.Hour/time.Second))
	date := time.Date(2026, time.December, 15, 9, 1, 2, int(3*time.Millisecond), location)
	const wire = "20261215090102003"
	if got := FormatBusinessTime(date); got != wire {
		t.Errorf("format = %q", got)
	}
	if got := FormatBusinessMillis(date.UnixMilli(), location); got != wire {
		t.Errorf("format from milliseconds = %q", got)
	}
	if got := ParseBusinessTime(wire, location); !got.Equal(date) {
		t.Errorf("parse = %v", got)
	}
	if got := ParseBusinessTime(wire, nil); !got.IsZero() {
		t.Errorf("nil location returned %v", got)
	}
}

func TestCopyDirClaimsDestinationOnlyOnce(t *testing.T) {
	parent := t.TempDir()
	source := filepath.Join(parent, "source")
	target := filepath.Join(parent, "new", "target")
	if err := os.Mkdir(source, DirectoryMode); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "data"), []byte("contents"), FileMode); err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	results := make(chan error, 2)
	for range 2 {
		go func() {
			<-start
			results <- CopyDir(source, target)
		}()
	}
	close(start)
	successes := 0
	for range 2 {
		err := <-results
		if err == nil {
			successes++
		} else if !errors.Is(err, os.ErrExist) {
			t.Fatal(err)
		}
	}
	if successes != 1 {
		t.Fatalf("successful copies = %d", successes)
	}
	contents, err := os.ReadFile(filepath.Join(target, "data"))
	if err != nil || string(contents) != "contents" {
		t.Fatalf("data = %q, error = %v", contents, err)
	}
}

func TestVideoMetadataAndCancellation(t *testing.T) {
	video, err := parseVideoInfo([]byte("1920,1080,1.5\n"))
	if err != nil || *video != (Video{Width: 1920, Height: 1080, Duration: 1.5}) {
		t.Fatalf("metadata = %+v, error = %v", video, err)
	}
	if _, err := parseVideoInfo([]byte("1920,1080,N/A")); err == nil {
		t.Fatal("invalid duration was accepted")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := ReadVideoInfoContext(ctx, "unused.mp4"); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled probe returned %v", err)
	}
}

func TestVerificationEntropyIsControllable(t *testing.T) {
	entropyErr := errors.New("entropy unavailable")
	if _, err := randomDigits(iotest.ErrReader(entropyErr), 1); !errors.Is(err, entropyErr) {
		t.Fatalf("randomDigits error = %v", err)
	}
	if _, err := verificationCode(iotest.ErrReader(entropyErr)); !errors.Is(err, entropyErr) {
		t.Fatalf("verificationCode error = %v", err)
	}
	zeroes := bytes.NewReader(make([]byte, 32))
	if code, err := verificationCode(zeroes); err != nil || code != "100000" {
		t.Fatalf("verificationCode = %q, %v", code, err)
	}
}
