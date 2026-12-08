//go:build darwin

package store

import (
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

// keychain talks to the macOS Keychain through the security CLI, the
// pure-Go route ADR 0002 settled on.
type keychain struct{}

const keychainService = "keyline"

func newOSStore() osStore { return keychain{} }

func (keychain) Set(id, password string) error {
	// -U updates the item when it already exists.
	out, err := exec.Command("security", "add-generic-password",
		"-s", keychainService, "-a", id, "-w", password, "-U").CombinedOutput()
	if err != nil {
		return fmt.Errorf("keychain: add: %s: %w", firstLine(out), err)
	}
	return nil
}

func (keychain) Get(id string) (string, error) {
	out, err := exec.Command("security", "find-generic-password",
		"-s", keychainService, "-a", id, "-w").Output()
	if err != nil {
		if isKeychainMissing(err, out) {
			return "", ErrNotFound
		}
		return "", fmt.Errorf("keychain: find: %s: %w", firstLine(out), err)
	}
	return strings.TrimRight(string(out), "\n"), nil
}

func (keychain) Delete(id string) error {
	out, err := exec.Command("security", "delete-generic-password",
		"-s", keychainService, "-a", id).CombinedOutput()
	if err != nil {
		if isKeychainMissing(err, out) {
			return ErrNotFound
		}
		return fmt.Errorf("keychain: delete: %s: %w", firstLine(out), err)
	}
	return nil
}

func isKeychainMissing(err error, out []byte) bool {
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		return false
	}
	// security exits 44 for "The specified item could not be found".
	return exitErr.ExitCode() == 44 || strings.Contains(string(out), "could not be found")
}

func firstLine(b []byte) string {
	line := strings.TrimSpace(string(b))
	if i := strings.IndexByte(line, '\n'); i >= 0 {
		line = line[:i]
	}
	return line
}
