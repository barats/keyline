//go:build windows

package store

import (
	"errors"
	"fmt"
	"syscall"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

// credentialManager stores secrets as generic Windows Credential Manager
// entries through advapi32, the syscalls route ADR 0002 settled on.
// x/sys/windows ships no Cred* bindings, so this file declares the four
// calls it needs.
type credentialManager struct{}

const (
	credentialTargetPrefix  = "keyline:"
	credTypeGeneric         = 1    // CRED_TYPE_GENERIC
	credPersistLocalMachine = 2    // CRED_PERSIST_LOCAL_MACHINE
	errNotFoundCode         = 1168 // ERROR_NOT_FOUND
)

var (
	advapi32       = windows.NewLazySystemDLL("advapi32.dll")
	procCredWrite  = advapi32.NewProc("CredWriteW")
	procCredRead   = advapi32.NewProc("CredReadW")
	procCredDelete = advapi32.NewProc("CredDeleteW")
	procCredFree   = advapi32.NewProc("CredFree")
)

func newOSStore() osStore { return credentialManager{} }

// credential mirrors the C CREDENTIAL structure for generic credentials.
// Pointer-typed fields keep the CredReadW result out of uintptr so vet's
// unsafeptr check stays clean.
type credential struct {
	Flags              uint32
	Type               uint32
	TargetName         *uint16
	Comment            *uint16
	LastWritten        windows.Filetime
	CredentialBlobSize uint32
	CredentialBlob     unsafe.Pointer
	Persist            uint32
	AttributeCount     uint32
	Attributes         unsafe.Pointer
	TargetAlias        *uint16
	UserName           *uint16
}

func (credentialManager) Set(id, password string) error {
	if err := advapi32.Load(); err != nil {
		return ErrUnsupported
	}
	blob := utf16.Encode([]rune(password))
	target := utf16Ptr(credentialTargetPrefix + id)
	cred := &credential{
		Type:               credTypeGeneric,
		TargetName:         target,
		CredentialBlobSize: uint32(len(blob) * 2),
		CredentialBlob:     unsafe.Pointer(&blob[0]),
		Persist:            credPersistLocalMachine,
	}
	r1, _, callErr := procCredWrite.Call(uintptr(unsafe.Pointer(cred)), 0)
	if r1 == 0 {
		return fmt.Errorf("credential manager: write: %w", callErr)
	}
	return nil
}

func (credentialManager) Get(id string) (string, error) {
	if err := advapi32.Load(); err != nil {
		return "", ErrUnsupported
	}
	var cred *credential
	r1, _, callErr := procCredRead.Call(
		uintptr(unsafe.Pointer(utf16Ptr(credentialTargetPrefix+id))),
		credTypeGeneric,
		0,
		uintptr(unsafe.Pointer(&cred)),
	)
	if r1 == 0 {
		if isNotFound(callErr) {
			return "", ErrNotFound
		}
		return "", fmt.Errorf("credential manager: read: %w", callErr)
	}
	defer procCredFree.Call(uintptr(unsafe.Pointer(cred)))
	size := int(cred.CredentialBlobSize) / 2
	if size == 0 {
		return "", nil
	}
	runes := unsafe.Slice((*uint16)(cred.CredentialBlob), size)
	return string(utf16.Decode(runes)), nil
}

func (credentialManager) Delete(id string) error {
	if err := advapi32.Load(); err != nil {
		return ErrUnsupported
	}
	r1, _, callErr := procCredDelete.Call(
		uintptr(unsafe.Pointer(utf16Ptr(credentialTargetPrefix+id))),
		credTypeGeneric,
		0,
	)
	if r1 == 0 {
		if isNotFound(callErr) {
			return ErrNotFound
		}
		return fmt.Errorf("credential manager: delete: %w", callErr)
	}
	return nil
}

func isNotFound(callErr error) bool {
	var errno syscall.Errno
	if errors.As(callErr, &errno) {
		return errno == errNotFoundCode
	}
	return false
}

func utf16Ptr(s string) *uint16 {
	p, _ := windows.UTF16PtrFromString(s)
	return p
}
