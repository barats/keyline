package store

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestLoadDocumentMissingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "profiles.json")
	doc, err := LoadDocument(path)
	if err != nil {
		t.Fatalf("load missing: %v", err)
	}
	if doc.Version != documentVersion || len(doc.Profiles) != 0 {
		t.Fatalf("unexpected default document: %+v", doc)
	}
}

func TestDocumentRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "profiles.json")

	in := &Document{Version: documentVersion, Profiles: []Profile{
		{
			ID: "abc", Name: "staging", Mode: ModeDirect,
			Addrs: []string{"127.0.0.1:6379"}, Username: "", DB: 2,
			TLS:       TLS{Enabled: true, ServerName: "redis.internal"},
			SecretRef: SecretRefStore + "abc",
			CreatedAt: Now(),
		},
		{
			ID: "def", Name: "local-fallback", Mode: ModeDirect,
			Addrs: []string{"127.0.0.1:6380"}, SecretRef: SecretRefFile + "def",
			Password: "plaintext-fallback", CreatedAt: Now(),
		},
	}}
	if err := SaveDocument(path, in); err != nil {
		t.Fatalf("save: %v", err)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	// The plaintext fallback may live in this file; it must stay private.
	// Windows does not expose POSIX modes, so the check is POSIX-only.
	if runtime.GOOS != "windows" {
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Fatalf("profiles.json perms = %o, want 600", perm)
		}
	}

	out, err := LoadDocument(path)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if len(out.Profiles) != 2 {
		t.Fatalf("got %d profiles, want 2", len(out.Profiles))
	}
	if got := out.Profiles[0]; got.Name != "staging" || got.TLS.ServerName != "redis.internal" || got.DB != 2 {
		t.Fatalf("profile round-trip mismatch: %+v", got)
	}
	if got := out.Profiles[1]; got.Password != "plaintext-fallback" {
		t.Fatalf("plaintext fallback lost: %+v", got)
	}
}

func TestSaveDocumentCreatesDirsAndAtomicallyReplaces(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "dir", "profiles.json")
	if err := SaveDocument(path, &Document{}); err != nil {
		t.Fatalf("save into new dirs: %v", err)
	}
	if _, err := LoadDocument(path); err != nil {
		t.Fatalf("reload: %v", err)
	}
	// No temp leftovers.
	entries, _ := os.ReadDir(filepath.Dir(path))
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".tmp") {
			t.Fatalf("temp file left behind: %s", e.Name())
		}
	}
}

func TestLoadDocumentMalformed(t *testing.T) {
	path := filepath.Join(t.TempDir(), "profiles.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadDocument(path); err == nil {
		t.Fatal("expected an error for malformed JSON")
	}
}

func TestDocumentUpsertRemove(t *testing.T) {
	doc := &Document{}
	p := NewProfile("one")
	doc.Upsert(p)
	p.Name = "one-renamed"
	doc.Upsert(p)
	if len(doc.Profiles) != 1 || doc.Profiles[0].Name != "one-renamed" {
		t.Fatalf("upsert did not replace: %+v", doc.Profiles)
	}
	if _, ok := doc.Profile(p.ID); !ok {
		t.Fatal("Profile() missed the stored id")
	}
	if err := doc.Remove(p.ID); err != nil {
		t.Fatalf("remove: %v", err)
	}
	if err := doc.Remove(p.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("removing twice: %v", err)
	}
}

func TestNewProfileShape(t *testing.T) {
	p := NewProfile("fresh")
	if p.ID == "" || p.Mode != ModeDirect || p.CreatedAt == "" {
		t.Fatalf("unexpected new profile: %+v", p)
	}
	if NewProfile("other").ID == p.ID {
		t.Fatal("ids are not unique")
	}
}
