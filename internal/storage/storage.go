// Package storage resolves where ytils writes its output files when the
// caller does not pass -o: a flat directory under the user's home
// directory, shared by both the transcript and comments commands.
package storage

import (
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// DataDir returns the flat directory ytils saves output files into when -o
// is not given: <home>/.ytils/data. No per-type or per-video subfolders.
func DataDir(home string) string {
	return filepath.Join(home, ".ytils", "data")
}

// Filename builds "<videoID>-<kind>-<YYYYMMDD>-<HHMM>.<ext>".
func Filename(videoID, kind, ext string, now time.Time) string {
	return fmt.Sprintf("%s-%s-%s.%s", videoID, kind, now.Format("20060102-1504"), ext)
}

// ResolvePath returns the path a command should write to: explicit verbatim
// if given (auto=false, existing -o behaviour, unchanged), otherwise a fresh
// path under DataDir (created if missing) and auto=true.
func ResolvePath(explicit, videoID, kind, ext string) (path string, auto bool, err error) {
	if explicit != "" {
		return explicit, false, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", false, fmt.Errorf("resolve home directory for autosave: %w", err)
	}
	dir := DataDir(home)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", false, fmt.Errorf("create autosave directory %s: %w", dir, err)
	}
	return filepath.Join(dir, Filename(videoID, kind, ext, time.Now())), true, nil
}
