package store

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestLoadConsoleHistoryMissing(t *testing.T) {
	h, err := LoadConsoleHistory(filepath.Join(t.TempDir(), "console_history.json"))
	if err != nil {
		t.Fatalf("load missing: %v", err)
	}
	if h.Version != consoleHistoryVersion || len(h.Profiles) != 0 {
		t.Fatalf("unexpected empty history: %+v", h)
	}
	if h.Entries("any") != nil {
		t.Fatal("missing history should have no entries")
	}
}

func TestConsoleHistoryRoundTripAndPerms(t *testing.T) {
	path := filepath.Join(t.TempDir(), "console_history.json")
	h := NewConsoleHistory()
	h.Append("p1", "GET greeting", 500)
	h.Append("p1", "SET greeting\n\"hello\"", 500)
	h.Append("p2", "PING", 500)
	if err := SaveConsoleHistory(path, h); err != nil {
		t.Fatalf("save: %v", err)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Fatalf("console_history.json perms = %o, want 600", perm)
		}
	}
	out, err := LoadConsoleHistory(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	p1 := out.Entries("p1")
	if len(p1) != 2 || p1[0] != "GET greeting" || p1[1] != "SET greeting\n\"hello\"" {
		t.Fatalf("p1 entries = %q", p1)
	}
	if p2 := out.Entries("p2"); len(p2) != 1 || p2[0] != "PING" {
		t.Fatalf("p2 entries = %q", p2)
	}
}

func TestConsoleHistoryAppendTrimsAndIgnoresBlank(t *testing.T) {
	h := NewConsoleHistory()
	h.Append("p1", "", 2)
	h.Append("p1", "   ", 2)
	if len(h.Profiles["p1"]) != 0 {
		t.Fatalf("blank commands were stored: %q", h.Profiles["p1"])
	}
	for _, cmd := range []string{"one", "two", "three", "four"} {
		h.Append("p1", cmd, 2)
	}
	got := h.Entries("p1")
	if len(got) != 2 || got[0] != "three" || got[1] != "four" {
		t.Fatalf("trimmed entries = %q, want [three four]", got)
	}
}

func TestConsoleHistoryEntriesAreCopies(t *testing.T) {
	h := NewConsoleHistory()
	h.Append("p1", "GET a", 10)
	entries := h.Entries("p1")
	entries[0] = "mutated"
	if again := h.Entries("p1"); again[0] != "GET a" {
		t.Fatalf("Entries exposed internal slice: %q", again)
	}
}

func TestConsoleHistoryClear(t *testing.T) {
	h := NewConsoleHistory()
	h.Append("p1", "PING", 10)
	h.Append("p2", "PING", 10)
	h.Clear("p1")
	if h.Entries("p1") != nil {
		t.Fatal("p1 history not cleared")
	}
	if len(h.Entries("p2")) != 1 {
		t.Fatal("clear affected another profile")
	}
}

func TestLoadConsoleHistoryMalformedDegradesToEmpty(t *testing.T) {
	path := filepath.Join(t.TempDir(), "console_history.json")
	if err := os.WriteFile(path, []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	h, err := LoadConsoleHistory(path)
	if err == nil {
		t.Fatal("expected an error for malformed JSON")
	}
	if h == nil || len(h.Profiles) != 0 {
		t.Fatalf("malformed history should degrade to empty, got %+v", h)
	}
}

func TestLoadConsoleHistoryRefusesNewerVersion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "console_history.json")
	original := []byte(`{"version":9,"profiles":{"p1":["PING"]}}`)
	if err := os.WriteFile(path, original, 0o600); err != nil {
		t.Fatal(err)
	}
	h, err := LoadConsoleHistory(path)
	if !errors.Is(err, ErrNewerVersion) {
		t.Fatalf("error = %v, want ErrNewerVersion", err)
	}
	if len(h.Profiles) != 0 {
		t.Fatalf("newer-version history should load empty, got %+v", h)
	}
}
