//go:build !darwin && !linux && !windows

package store

// unsupportedStore stands in on platforms without a secret backend; every
// call degrades the caller to the plaintext fallback path (ADR 0002).
type unsupportedStore struct{}

func newOSStore() osStore { return unsupportedStore{} }

func (unsupportedStore) Set(id, password string) error { return ErrUnsupported }
func (unsupportedStore) Get(id string) (string, error) { return "", ErrUnsupported }
func (unsupportedStore) Delete(id string) error        { return ErrUnsupported }
