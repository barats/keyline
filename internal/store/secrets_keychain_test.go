//go:build darwin

package store

import (
	"os"
	"testing"
)

// TestKeychainLive exercises the real macOS security CLI. It is opt-in
// because it writes to the user's login keychain:
//
//	KEYLINE_KEYCHAIN_TEST=1 go test ./internal/store -run TestKeychainLive
func TestKeychainLive(t *testing.T) {
	if os.Getenv("KEYLINE_KEYCHAIN_TEST") != "1" {
		t.Skip("set KEYLINE_KEYCHAIN_TEST=1 to run against the real keychain")
	}

	id := "keyline-test-" + NewID()
	os := keychain{}
	if err := os.Set(id, "s3cret"); err != nil {
		t.Fatalf("set: %v", err)
	}
	got, err := os.Get(id)
	if err != nil || got != "s3cret" {
		t.Fatalf("get = %q, %v", got, err)
	}
	// -U replaces instead of duplicating.
	if err := os.Set(id, "changed"); err != nil {
		t.Fatalf("update: %v", err)
	}
	if got, err = os.Get(id); err != nil || got != "changed" {
		t.Fatalf("get after update = %q, %v", got, err)
	}
	if err := os.Delete(id); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := os.Get(id); err != ErrNotFound {
		t.Fatalf("get after delete: %v, want ErrNotFound", err)
	}
}
