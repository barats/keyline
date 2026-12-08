package store

import (
	"errors"
	"testing"
)

// fakeOSStore records calls so tests can assert the backend was used.
type fakeOSStore struct {
	setErr    error
	getErr    error
	deleteErr error
	stored    map[string]string
}

func newFakeOSStore() *fakeOSStore {
	return &fakeOSStore{stored: map[string]string{}}
}

func (f *fakeOSStore) Set(id, password string) error {
	if f.setErr != nil {
		return f.setErr
	}
	f.stored[id] = password
	return nil
}

func (f *fakeOSStore) Get(id string) (string, error) {
	if f.getErr != nil {
		return "", f.getErr
	}
	pw, ok := f.stored[id]
	if !ok {
		return "", ErrNotFound
	}
	return pw, nil
}

func (f *fakeOSStore) Delete(id string) error {
	if f.deleteErr != nil {
		return f.deleteErr
	}
	delete(f.stored, id)
	return nil
}

func TestSecretsPutUsesOSStore(t *testing.T) {
	os := newFakeOSStore()
	s := NewSecrets(os, func() bool { return false })

	ref, plaintext, err := s.Put("p1", "s3cret")
	if err != nil {
		t.Fatalf("put: %v", err)
	}
	if plaintext {
		t.Fatal("used the fallback although the OS store worked")
	}
	if ref != SecretRefStore+"p1" {
		t.Fatalf("ref = %q", ref)
	}
	if os.stored["p1"] != "s3cret" {
		t.Fatal("password did not reach the backend")
	}

	got, err := s.ResolvePassword(Profile{ID: "p1", SecretRef: ref})
	if err != nil || got != "s3cret" {
		t.Fatalf("resolve = %q, %v", got, err)
	}
}

func TestSecretsPutEmptyPassword(t *testing.T) {
	os := newFakeOSStore()
	s := NewSecrets(os, func() bool { return false })

	ref, plaintext, err := s.Put("p1", "")
	if err != nil || plaintext || ref != "" {
		t.Fatalf("put empty = %q, %v, %v", ref, plaintext, err)
	}
	if len(os.stored) != 0 {
		t.Fatal("empty password was stored")
	}
}

func TestSecretsPutFallsBackToFileWhenUnsupported(t *testing.T) {
	os := newFakeOSStore()
	os.setErr = ErrUnsupported
	s := NewSecrets(os, func() bool { return false })

	ref, plaintext, err := s.Put("p1", "s3cret")
	if err != nil {
		t.Fatalf("put: %v", err)
	}
	if !plaintext || ref != SecretRefFile+"p1" {
		t.Fatalf("ref = %q, plaintext = %v", ref, plaintext)
	}

	p := Profile{ID: "p1", SecretRef: ref, Password: "s3cret"}
	got, err := s.ResolvePassword(p)
	if err != nil || got != "s3cret" {
		t.Fatalf("resolve = %q, %v", got, err)
	}
}

func TestSecretsPutRefusesFallbackWhenForbidden(t *testing.T) {
	os := newFakeOSStore()
	os.setErr = ErrUnsupported
	s := NewSecrets(os, func() bool { return true })

	if _, _, err := s.Put("p1", "s3cret"); !errors.Is(err, ErrPlaintextForbidden) {
		t.Fatalf("err = %v, want ErrPlaintextForbidden", err)
	}
}

func TestSecretsPutSurfacesBackendErrors(t *testing.T) {
	os := newFakeOSStore()
	os.setErr = errors.New("keychain denied")
	s := NewSecrets(os, func() bool { return false })

	_, _, err := s.Put("p1", "s3cret")
	if err == nil || errors.Is(err, ErrUnsupported) {
		t.Fatalf("err = %v, want the backend error surfaced", err)
	}
}

func TestSecretsResolveUnknownRefIsEmpty(t *testing.T) {
	s := NewSecrets(newFakeOSStore(), nil)
	got, err := s.ResolvePassword(Profile{ID: "p1"})
	if err != nil || got != "" {
		t.Fatalf("resolve = %q, %v", got, err)
	}
}

func TestSecretsResolveMissingStoreSecret(t *testing.T) {
	s := NewSecrets(newFakeOSStore(), nil)
	if _, err := s.ResolvePassword(Profile{ID: "p1", SecretRef: SecretRefStore + "p1"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

func TestSecretsDeleteRef(t *testing.T) {
	os := newFakeOSStore()
	s := NewSecrets(os, func() bool { return false })
	os.stored["p1"] = "s3cret"

	if err := s.DeleteRef(SecretRefFile + "p1"); err != nil {
		t.Fatalf("file ref delete: %v", err)
	}
	if err := s.DeleteRef(SecretRefStore + "p1"); err != nil {
		t.Fatalf("store ref delete: %v", err)
	}
	if _, ok := os.stored["p1"]; ok {
		t.Fatal("stored secret survived DeleteRef")
	}
	// Deleting an absent store ref is not an error.
	if err := s.DeleteRef(SecretRefStore + "gone"); err != nil {
		t.Fatalf("delete absent: %v", err)
	}
}

func TestSecretsBackendErrorsPassThroughResolve(t *testing.T) {
	os := newFakeOSStore()
	os.getErr = ErrUnsupported
	s := NewSecrets(os, nil)
	if _, err := s.ResolvePassword(Profile{ID: "p1", SecretRef: SecretRefStore + "p1"}); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("err = %v, want ErrUnsupported", err)
	}
}
