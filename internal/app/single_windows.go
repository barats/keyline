//go:build windows

package app

// The single-instance lock for Windows (Tech_Design §11): a named
// mutex. A second launch exits without focus forwarding, which is 0.2
// polish.

import (
	"errors"
	"syscall"
	"unsafe"
)

var (
	kernel32         = syscall.NewLazyDLL("kernel32.dll")
	procCreateMutexW = kernel32.NewProc("CreateMutexW")
	procCloseHandle  = kernel32.NewProc("CloseHandle")
)

const mutexName = `Local\keyline-single-instance`

// instanceLock owns the lock mutex for the app's lifetime.
type instanceLock struct {
	handle syscall.Handle
}

// acquireInstance enforces the one-instance rule; the returned lock's
// mutex lives until Release or process exit.
func acquireInstance(onFocus func()) (*instanceLock, error) {
	name, err := syscall.UTF16PtrFromString(mutexName)
	if err != nil {
		return nil, err
	}
	handle, _, callErr := procCreateMutexW.Call(0, 0, uintptr(unsafe.Pointer(name)))
	if handle != 0 && errors.Is(callErr, syscall.ERROR_ALREADY_EXISTS) {
		// The mutex opens successfully when it already exists; the
		// last error tells which launch owns it.
		procCloseHandle.Call(handle)
		return nil, ErrAnotherInstance
	}
	if handle == 0 {
		if callErr == nil {
			callErr = errors.New("CreateMutexW failed")
		}
		return nil, callErr
	}
	return &instanceLock{handle: syscall.Handle(handle)}, nil
}

// Release closes the mutex handle; Windows drops it at process exit
// regardless.
func (l *instanceLock) Release() {
	procCloseHandle.Call(uintptr(l.handle))
}
