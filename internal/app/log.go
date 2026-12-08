package app

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"
)

// Log is the plain-text support log (Tech_Design §10): info level,
// connection events and errors, secrets never included. It rotates at
// 5 MB into one kept-aside file. Failures to write are swallowed: a
// broken log path must not break the app.
type Log struct {
	mu     sync.Mutex
	path   string
	file   *os.File
	maxRun int64
}

const (
	logName    = "keyline.log"
	logRotated = "keyline.log.1"
	logMaxSize = 5 << 20
)

// NewLog opens the log file at the platform location from §10.
func NewLog() *Log {
	dir, err := logDir()
	if err != nil {
		return &Log{path: ""}
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return &Log{path: ""}
	}
	path := filepath.Join(dir, logName)
	return &Log{path: path, maxRun: logMaxSize}
}

// Logf writes one timestamped line.
func (l *Log) Logf(format string, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.path == "" {
		return
	}
	if l.file == nil {
		f, err := os.OpenFile(l.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			l.path = "" // give up quietly for the rest of the run
			return
		}
		l.file = f
	}
	if err := l.rotateIfNeeded(); err != nil {
		return
	}
	// A write failure on a broken log path must not break the app.
	_, _ = fmt.Fprintf(l.file, "%s %s\n", time.Now().UTC().Format("2006-01-02T15:04:05.000Z"), fmt.Sprintf(format, args...))
}

// Path returns the log file path, empty when the log could not be opened.
func (l *Log) Path() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.path
}

// Close flushes and closes the file.
func (l *Log) Close() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.file != nil {
		_ = l.file.Close()
		l.file = nil
	}
}

func (l *Log) rotateIfNeeded() error {
	if l.file == nil {
		return nil
	}
	info, err := l.file.Stat()
	if err != nil || info.Size() < l.maxRun {
		return nil
	}
	_ = l.file.Close()
	l.file = nil
	// One kept-aside generation, replaced on the next rotation.
	aside := filepath.Join(filepath.Dir(l.path), logRotated)
	_ = os.Remove(aside)
	if err := os.Rename(l.path, aside); err != nil {
		return err
	}
	f, err := os.OpenFile(l.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		l.path = ""
		return err
	}
	l.file = f
	return nil
}

// logDir per §10: ~/Library/Logs/keyline on macOS, ${XDG_STATE_HOME or
// ~/.local/state}/keyline on Linux, %LOCALAPPDATA%\keyline\logs on Windows.
func logDir() (string, error) {
	switch runtime.GOOS {
	case "darwin":
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		return filepath.Join(home, "Library", "Logs", "keyline"), nil
	case "windows":
		base := os.Getenv("LocalAppData")
		if base == "" {
			home, err := os.UserHomeDir()
			if err != nil {
				return "", err
			}
			base = filepath.Join(home, "AppData", "Local")
		}
		return filepath.Join(base, "keyline", "logs"), nil
	default:
		state := os.Getenv("XDG_STATE_HOME")
		if state == "" {
			home, err := os.UserHomeDir()
			if err != nil {
				return "", err
			}
			state = filepath.Join(home, ".local", "state")
		}
		return filepath.Join(state, "keyline"), nil
	}
}
