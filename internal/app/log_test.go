package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLogWritesTimestampedLines(t *testing.T) {
	dir := t.TempDir()
	l := &Log{path: filepath.Join(dir, "keyline.log"), maxRun: logMaxSize}
	l.Logf("connection to %s failed: %s", "127.0.0.1:6379", "refused")
	l.Close()

	data, err := os.ReadFile(l.path)
	if err != nil {
		t.Fatal(err)
	}
	line := strings.TrimSpace(string(data))
	if !strings.HasPrefix(line, "2026-") || !strings.Contains(line, "connection to 127.0.0.1:6379 failed: refused") {
		t.Fatalf("log line = %q", line)
	}
	if strings.Count(line, " ") < 2 {
		t.Fatalf("log line lacks a timestamp: %q", line)
	}
}

func TestLogRotatesAtLimit(t *testing.T) {
	dir := t.TempDir()
	l := &Log{path: filepath.Join(dir, "keyline.log"), maxRun: 512}
	for i := 0; i < 40; i++ {
		l.Logf("line %03d %s", i, strings.Repeat("x", 64))
	}
	l.Close()

	if _, err := os.Stat(l.path); err != nil {
		t.Fatalf("new log missing: %v", err)
	}
	rotated := filepath.Join(dir, logRotated)
	data, err := os.ReadFile(rotated)
	if err != nil {
		t.Fatalf("rotated log missing: %v", err)
	}
	if !strings.Contains(string(data), "line ") {
		t.Fatalf("rotated log empty: %.120s", data)
	}
	if strings.Contains(string(data), "line 039") {
		t.Fatalf("rotation kept the newest lines too: %.120s", data)
	}
}

func TestLogBadPathDegradesSilently(t *testing.T) {
	l := &Log{path: "/proc/does/not/exist/keyline.log"}
	l.Logf("nothing to see here") // must not panic
	l.Close()
	if l.Path() != "" {
		t.Fatalf("path = %q, want empty after failure", l.Path())
	}
}

func TestLogDirLayout(t *testing.T) {
	dir, err := logDir()
	if err != nil {
		t.Skip("no home dir in this environment")
	}
	// filepath.ToSlash makes the suffixes match Windows' backslash paths.
	switch slashed := filepath.ToSlash(dir); {
	case strings.HasSuffix(slashed, "Library/Logs/keyline"):
	case strings.HasSuffix(slashed, "keyline/logs"):
	case strings.HasSuffix(slashed, ".local/state/keyline"):
	default:
		t.Fatalf("unexpected log dir %q", dir)
	}
}
