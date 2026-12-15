//go:build darwin || linux

package app

// The single-instance lock against a temp directory: the second launch
// gets ErrAnotherInstance after signaling focus, a stale socket file is
// cleared, and Release frees the path for a new lock.

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// shortTestDir keeps the socket path under macOS's ~104-character
// Unix-socket limit, which t.TempDir()'s long test-name paths exceed.
func shortTestDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "keyline")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

func TestAcquireInstanceSecondLaunchSignalsFocus(t *testing.T) {
	dir := shortTestDir(t)
	focused := make(chan struct{}, 4)
	lock, err := acquireInstanceAt(dir, func() { focused <- struct{}{} })
	if err != nil {
		t.Fatalf("first acquire: %v", err)
	}
	defer lock.Release()

	second, err := acquireInstanceAt(dir, nil)
	if !errors.Is(err, ErrAnotherInstance) {
		t.Fatalf("second acquire err = %v, want ErrAnotherInstance", err)
	}
	if second != nil {
		t.Fatal("second acquire returned a lock")
	}
	select {
	case <-focused:
	case <-time.After(3 * time.Second):
		t.Fatal("focus signal never reached the running instance")
	}
}

func TestAcquireInstanceReleaseAllowsRelock(t *testing.T) {
	dir := shortTestDir(t)
	lock, err := acquireInstanceAt(dir, nil)
	if err != nil {
		t.Fatalf("first acquire: %v", err)
	}
	lock.Release()

	lock2, err := acquireInstanceAt(dir, nil)
	if err != nil {
		t.Fatalf("re-acquire after release: %v", err)
	}
	lock2.Release()
}

func TestAcquireInstanceClearsStaleSocket(t *testing.T) {
	dir := shortTestDir(t)
	stale := filepath.Join(dir, instanceSocket)
	if err := os.WriteFile(stale, []byte("junk"), 0o600); err != nil {
		t.Fatal(err)
	}
	lock, err := acquireInstanceAt(dir, nil)
	if err != nil {
		t.Fatalf("acquire over a stale socket file: %v", err)
	}
	defer lock.Release()

	// The stale file is gone; the path now serves the lock.
	info, err := os.Stat(stale)
	if err != nil {
		t.Fatalf("lock socket missing: %v", err)
	}
	if info.Mode()&os.ModeSocket == 0 {
		t.Fatalf("lock path is %v, want a socket", info.Mode())
	}
}
