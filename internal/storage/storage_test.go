package storage

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestFilename(t *testing.T) {
	now := time.Date(2026, time.August, 24, 15, 33, 0, 0, time.UTC)

	tests := []struct {
		videoID, kind, ext string
		want               string
	}{
		{videoID: "dQw4w9WgXcQ", kind: "transcript", ext: "json", want: "dQw4w9WgXcQ-transcript-20260824-1533.json"},
		{videoID: "dQw4w9WgXcQ", kind: "transcript", ext: "jsonl", want: "dQw4w9WgXcQ-transcript-20260824-1533.jsonl"},
		{videoID: "dQw4w9WgXcQ", kind: "comments", ext: "jsonl", want: "dQw4w9WgXcQ-comments-20260824-1533.jsonl"},
	}

	for _, tt := range tests {
		t.Run(tt.want, func(t *testing.T) {
			if got := Filename(tt.videoID, tt.kind, tt.ext, now); got != tt.want {
				t.Errorf("Filename(%q, %q, %q, %v) = %q, expected %q",
					tt.videoID, tt.kind, tt.ext, now, got, tt.want)
			}
		})
	}
}

func TestDataDir(t *testing.T) {
	got := DataDir(filepath.Join("C:", "Users", "x"))
	want := filepath.Join("C:", "Users", "x", ".ytils", "data")
	if got != want {
		t.Errorf("DataDir = %q, expected %q", got, want)
	}
}

func TestResolvePathExplicit(t *testing.T) {
	path, auto, err := ResolvePath("out.json", "vid", "transcript", "json")
	if err != nil {
		t.Fatalf("ResolvePath: %v", err)
	}
	if auto {
		t.Error("auto = true, expected false for an explicit path")
	}
	if path != "out.json" {
		t.Errorf("path = %q, expected the explicit path verbatim", path)
	}
}

// TestResolvePathAuto sets both HOME and USERPROFILE to a temp dir —
// os.UserHomeDir checks USERPROFILE on Windows and HOME elsewhere, so setting
// both keeps this test portable.
func TestResolvePathAuto(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	path, auto, err := ResolvePath("", "vid", "transcript", "json")
	if err != nil {
		t.Fatalf("ResolvePath: %v", err)
	}
	if !auto {
		t.Error("auto = false, expected true when -o is not given")
	}

	wantDir := filepath.Join(home, ".ytils", "data")
	if dir := filepath.Dir(path); dir != wantDir {
		t.Errorf("directory = %q, expected %q", dir, wantDir)
	}
	if info, err := os.Stat(wantDir); err != nil || !info.IsDir() {
		t.Errorf("expected %q to have been created as a directory: %v", wantDir, err)
	}

	base := filepath.Base(path)
	if !strings.HasPrefix(base, "vid-transcript-") || !strings.HasSuffix(base, ".json") {
		t.Errorf("filename = %q, expected vid-transcript-<timestamp>.json", base)
	}
}
