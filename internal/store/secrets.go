package store

import (
	"errors"
	"fmt"
	"strings"
)

// ErrUnsupported reports that no OS secret store is reachable on this
// platform or machine (ADR 0002).
var ErrUnsupported = errors.New("store: no OS secret store available")

// ErrPlaintextForbidden reports that the settings refuse the plaintext
// fallback and the OS secret store is unavailable, so the password cannot
// be saved.
var ErrPlaintextForbidden = errors.New("store: plaintext secrets are forbidden in settings and no OS secret store is available")

// osStore is the platform secret backend, implemented per GOOS.
type osStore interface {
	Set(id, password string) error
	Get(id string) (string, error)
	Delete(id string) error
}

// Secrets stores connection passwords (ADR 0002): the OS secret store when
// reachable through a pure-Go route, otherwise the plaintext fallback that
// keeps the password in profiles.json under a "file:" reference.
type Secrets struct {
	os              osStore
	forbidPlaintext func() bool
}

// DefaultSecrets returns a Secrets using the platform's native backend.
func DefaultSecrets(forbidPlaintext func() bool) *Secrets {
	return NewSecrets(newOSStore(), forbidPlaintext)
}

// NewSecrets builds a Secrets on an explicit backend; tests inject fakes.
func NewSecrets(os osStore, forbidPlaintext func() bool) *Secrets {
	return &Secrets{os: os, forbidPlaintext: forbidPlaintext}
}

// Put saves password for profile id and returns the secret_ref to store on
// the profile. filePlaintext reports that the OS store was unavailable and
// the caller must keep password in the profile's Password field (the
// plaintext fallback). An empty password stores nothing and yields an
// empty ref.
func (s *Secrets) Put(id, password string) (ref string, filePlaintext bool, err error) {
	if password == "" {
		return "", false, nil
	}
	err = s.os.Set(id, password)
	if err == nil {
		return SecretRefStore + id, false, nil
	}
	if !errors.Is(err, ErrUnsupported) {
		return "", false, fmt.Errorf("store: save secret: %w", err)
	}
	if s.forbidPlaintext != nil && s.forbidPlaintext() {
		return "", false, ErrPlaintextForbidden
	}
	return SecretRefFile + id, true, nil
}

// ResolvePassword returns the password a profile's SecretRef points at:
// from the OS store for a "store:" ref, from the profile's own Password
// field for the plaintext fallback.
func (s *Secrets) ResolvePassword(p Profile) (string, error) {
	switch {
	case strings.HasPrefix(p.SecretRef, SecretRefStore):
		return s.os.Get(strings.TrimPrefix(p.SecretRef, SecretRefStore))
	case strings.HasPrefix(p.SecretRef, SecretRefFile):
		return p.Password, nil
	default:
		return "", nil
	}
}

// DeleteRef removes the stored secret behind a ref. File refs have nothing
// separate to delete; the caller clears the profile's Password field.
func (s *Secrets) DeleteRef(ref string) error {
	if strings.HasPrefix(ref, SecretRefStore) {
		if err := s.os.Delete(strings.TrimPrefix(ref, SecretRefStore)); err != nil && !errors.Is(err, ErrNotFound) {
			return fmt.Errorf("store: delete secret: %w", err)
		}
	}
	return nil
}
