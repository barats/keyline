//go:build darwin || linux

package app

// The single-instance lock for macOS and Linux (Tech_Design §11): a
// Unix socket in the data directory. The first launch binds and
// listens; a later launch dials it, sends "focus" and exits. A socket
// left behind by a crash dials nowhere and is removed before rebinding.

import (
	"io"
	"net"
	"os"
	"path/filepath"

	"github.com/barats/keyline/internal/store"
)

const instanceSocket = "keyline.sock"

// instanceLock owns the lock socket for the app's lifetime.
type instanceLock struct {
	ln   net.Listener
	path string
}

// acquireInstance enforces the one-instance rule. Another instance is
// signaled to focus and ErrAnotherInstance returns; otherwise the
// returned lock listens for focus requests until Release.
func acquireInstance(onFocus func()) (*instanceLock, error) {
	profilesPath, err := store.DefaultPath()
	if err != nil {
		return nil, err
	}
	return acquireInstanceAt(filepath.Dir(profilesPath), onFocus)
}

// acquireInstanceAt binds the lock in dir; tests point it at a temp
// directory so the suite never touches the user's data directory.
func acquireInstanceAt(dir string, onFocus func()) (*instanceLock, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, instanceSocket)
	// Another instance? Its socket accepts; signal focus and give up.
	if c, err := net.Dial("unix", path); err == nil {
		_, _ = c.Write([]byte("focus\n"))
		_ = c.Close()
		return nil, ErrAnotherInstance
	}
	// A leftover socket from a crash dials nowhere; clear it.
	_ = os.Remove(path)
	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	// The socket file inherits the umask; only this user talks to it.
	if err := os.Chmod(path, 0o600); err != nil {
		_ = ln.Close()
		return nil, err
	}
	lock := &instanceLock{ln: ln, path: path}
	go lock.serve(onFocus)
	return lock, nil
}

// serve reads focus requests from later launches until Release closes
// the listener.
func (l *instanceLock) serve(onFocus func()) {
	for {
		c, err := l.ln.Accept()
		if err != nil {
			return
		}
		_, _ = io.Copy(io.Discard, c) // drain until the launcher hangs up
		_ = c.Close()
		if onFocus != nil {
			onFocus()
		}
	}
}

// Release stops listening and removes the socket; the app calls it on
// quit.
func (l *instanceLock) Release() {
	_ = l.ln.Close()
	_ = os.Remove(l.path)
}
