package utils

import (
	"bytes"
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"lark/pkg/proto/pb_msg"
)

func TestRandomIntFullRange(t *testing.T) {
	for _, r := range []Range{{0, math.MaxInt}, {math.MinInt, math.MaxInt}, {-1, math.MaxInt}, {math.MinInt, 0}, {7, 7}, {9, 2}} {
		t.Run(IntToString(r.Begin)+":"+IntToString(r.End), func(t *testing.T) {
			seenOther := false
			for i := 0; i < 64; i++ {
				value := RandomInt(r)
				if r.Begin >= r.End {
					if value != r.Begin {
						t.Fatalf("invalid range returned %d", value)
					}
				} else if value < r.Begin || value > r.End {
					t.Fatalf("%d outside %+v", value, r)
				}
				seenOther = seenOther || value != r.Begin
			}
			if r.Begin < r.End && !seenOther {
				t.Fatal("nonempty range always returned its lower bound")
			}
		})
	}
}

func TestNumericOverflowErrors(t *testing.T) {
	for _, value := range []any{int64(math.MaxInt32) + 1, int64(math.MinInt32) - 1, float64(math.MaxInt32) + 1, math.NaN(), math.Inf(1)} {
		if got, err := ToInt32(value); err == nil {
			t.Errorf("ToInt32(%v) = %d without error", value, got)
		}
	}
	for _, value := range []float64{math.NaN(), math.Inf(1), math.Inf(-1), math.Exp2(63)} {
		if got, err := ToInt64(value); err == nil {
			t.Errorf("ToInt64(%v) = %d without error", value, got)
		}
		if got, err := ToInt(value); err == nil {
			t.Errorf("ToInt(%v) = %d without error", value, got)
		}
	}
}

func TestAgeAtBirthdayBoundary(t *testing.T) {
	birthday := time.Date(2000, time.December, 15, 0, 0, 0, 0, time.UTC)
	anniversary := birthday.AddDate(20, 0, 0)
	if got := AgeAt(birthday, anniversary.AddDate(0, 0, -1)); got != 19 {
		t.Errorf("before birthday = %d", got)
	}
	if got := AgeAt(birthday, anniversary); got != 20 {
		t.Errorf("on birthday = %d", got)
	}
}

func TestJSONRejectsTrailingData(t *testing.T) {
	for _, source := range []string{`{"a":1}{"b":2}`, `{"a":1}garbage`, `null true`} {
		var target any
		if err := JSONDecode([]byte(source), &target); err == nil {
			t.Errorf("JSONDecode accepted %q", source)
		}
		if err := JSONDecodeString(source, &target); err == nil {
			t.Errorf("JSONDecodeString accepted %q", source)
		}
	}
}

func TestCommonFileSignatures(t *testing.T) {
	for _, test := range []struct {
		data []byte
		want string
	}{
		{[]byte{0xff, 0xd8, 0xff, 0xe1, 0, 0x20}, "jpg"},
		{[]byte("GIF87a\x01\x00\x01\x00"), "gif"},
		{[]byte("GIF89a\x01\x00\x01\x00"), "gif"},
		{[]byte("%PDF-1.7\n"), "pdf"},
		{[]byte("RIFF\x20\x00\x00\x00WAVE"), "wav"},
		{[]byte("RIFF\x20\x00\x00\x00AVI "), "avi"},
		{[]byte("RIFF\x20\x00\x00\x00WEBP"), ""},
	} {
		if got := DetectFileExt(test.data); got != test.want {
			t.Errorf("%x: got %q, want %q", test.data, got, test.want)
		}
	}
}

func TestFileTypeByExtReturnsMessageType(t *testing.T) {
	for _, test := range []struct {
		ext  string
		want pb_msg.MsgType
	}{
		{".PNG", pb_msg.MsgType_MSG_TYPE_IMAGE},
		{"mp3", pb_msg.MsgType_MSG_TYPE_VOICE},
		{"mp4", pb_msg.MsgType_MSG_TYPE_VIDEO},
		{"pdf", pb_msg.MsgType_MSG_TYPE_FILE},
		{"", pb_msg.MsgType_MSG_TYPE_FILE},
	} {
		if got := FileTypeByExt(test.ext); got != test.want {
			t.Errorf("FileTypeByExt(%q) = %v, want %v", test.ext, got, test.want)
		}
	}
}

func TestDistanceAcrossDateLine(t *testing.T) {
	if got := GeoDistanceMeters(179.9, 0, -179.9, 0); math.Abs(got-22239) > 5 {
		t.Fatalf("distance = %f meters", got)
	}
}

func TestGIFRejectsPixelCountMismatch(t *testing.T) {
	data := GenerateGIFData(2, 2, 1)
	// Each generated frame has one pixel. Claim a 2x2 frame instead.
	binary.LittleEndian.PutUint16(data[24:], 2)
	binary.LittleEndian.PutUint16(data[26:], 2)
	if _, err := CountGIFFrames(bytes.NewReader(data)); err == nil {
		t.Fatal("accepted a four-pixel frame with one pixel of data")
	}
}

func TestCopyDirRejectsSymlinkDescendant(t *testing.T) {
	directory := t.TempDir()
	source := filepath.Join(directory, "source")
	if err := os.Mkdir(source, 0755); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(directory, "alias")
	if err := os.Symlink(source, alias); err != nil {
		t.Fatal(err)
	}
	destination := filepath.Join(alias, "nested", "target")
	if err := CopyDir(source, destination); err == nil {
		t.Fatal("accepted descendant through a symlink")
	}
	if _, err := os.Stat(filepath.Join(source, "nested")); !os.IsNotExist(err) {
		t.Fatalf("created destination inside source: %v", err)
	}
}

func TestRepositoryURLValidation(t *testing.T) {
	for _, input := range []string{"https://github.com/owner/repo/", " https://github.com/owner/repo.git?tab=readme "} {
		full, owner, repo := ParseGitHubURL(input)
		if full != "owner/repo" || owner != "owner" || repo != "repo" {
			t.Fatalf("%q: %q %q %q", input, full, owner, repo)
		}
	}
	for _, input := range []string{"https://example.com/https://github.com/owner/repo", "https://github.com/owner/", "https://github.com//repo", "https://github.com/owner/repo/tree/main", "https://github.com/owner/re po"} {
		full, owner, repo := ParseGitHubURL(input)
		if full != "" || owner != "" || repo != "" {
			t.Fatalf("accepted %q", input)
		}
	}
}

func TestMessageGatewayInvalidConfig(t *testing.T) {
	for _, input := range []string{"", "gateway:x:7301", "gateway:1:0", "gateway:1:65536", "gateway:-1:7301"} {
		name, id, port := ParseMessageGateway(input)
		if name != "lark_msg_gateway_server" || id != 1 || port != 7301 {
			t.Fatalf("invalid config %q: %s/%d/%d", input, name, id, port)
		}
	}
	name, id, port := ParseMessageGateway("gateway:2:7302")
	if name != "gateway" || id != 2 || port != 7302 {
		t.Fatalf("%s/%d/%d", name, id, port)
	}
}

func TestCopyFileRejectsDirectoryBeforeTruncating(t *testing.T) {
	directory := t.TempDir()
	destination := filepath.Join(t.TempDir(), "existing")
	if err := os.WriteFile(destination, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := CopyFile(directory, destination); err == nil {
		t.Fatal("accepted directory as a file")
	}
	data, err := os.ReadFile(destination)
	if err != nil || string(data) != "keep" {
		t.Fatalf("destination was truncated: %q, %v", data, err)
	}
}

func TestCopyDirPreservesReadOnlyPermissions(t *testing.T) {
	directory := t.TempDir()
	source, destination := filepath.Join(directory, "source"), filepath.Join(directory, "destination")
	if err := os.Mkdir(source, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "file"), []byte("data"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(source, 0555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(source, 0755); _ = os.Chmod(destination, 0755) })
	if err := CopyDir(source, destination); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(destination)
	if err != nil || info.Mode().Perm() != 0555 {
		t.Fatalf("permissions: %v, %v", info, err)
	}
}

func TestGIFValidFrames(t *testing.T) {
	for _, count := range []int{1, 2, 10} {
		data := GenerateGIFData(2, 2, count)
		got, err := CountGIFFrames(bytes.NewReader(data))
		if err != nil || got != count {
			t.Fatalf("%d frames: %d, %v", count, got, err)
		}
	}
}
