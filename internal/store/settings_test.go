package store

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestDefaultSettings(t *testing.T) {
	s := DefaultSettings()
	if s.ScanCount != 300 || s.LoadedWindowCap != 200000 || s.LargeValueBytes != 1<<20 ||
		s.LargeValueElements != 10000 || s.ConsoleHistory != 500 {
		t.Fatalf("unexpected defaults: %+v", s)
	}
	if !s.ConsoleGateConfirm || s.ConsoleBlockDangerous || !s.ConfirmDelete {
		t.Fatalf("safety defaults wrong: %+v", s)
	}
	if s.Theme != "system" || s.ForbidPlaintextSecrets {
		t.Fatalf("theme/secret defaults wrong: %+v", s)
	}
	if s.Version != settingsVersion || s.ConsoleHeight != 220 || s.InspectorWidth != 380 {
		t.Fatalf("v0.2 defaults wrong: %+v", s)
	}
}

func TestSettingsRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	in := DefaultSettings()
	in.ScanCount = 500
	in.Theme = "dark"
	in.ForbidPlaintextSecrets = true
	if err := SaveSettings(path, in); err != nil {
		t.Fatalf("save: %v", err)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	// Windows does not expose POSIX modes, so the check is POSIX-only.
	if runtime.GOOS != "windows" {
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Fatalf("settings.json perms = %o, want 600", perm)
		}
	}

	out, err := LoadSettings(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if out != in {
		t.Fatalf("round trip mismatch:\n in: %+v\nout: %+v", in, out)
	}
}

func TestLoadSettingsMissingFileGivesDefaults(t *testing.T) {
	out, err := LoadSettings(filepath.Join(t.TempDir(), "settings.json"))
	if err != nil {
		t.Fatalf("load missing: %v", err)
	}
	if out != DefaultSettings() {
		t.Fatalf("missing file did not give defaults: %+v", out)
	}
}

func TestLoadSettingsPartialFileFillsDefaults(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	// Only the fields that were ever written by an older version.
	if err := os.WriteFile(path, []byte(`{"scan_count": 42}`), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := LoadSettings(path)
	if err != nil {
		t.Fatalf("load partial: %v", err)
	}
	if out.ScanCount != 42 || out.LoadedWindowCap != 200000 || !out.ConsoleGateConfirm {
		t.Fatalf("defaults not merged over partial file: %+v", out)
	}
}

func TestLoadSettingsMalformed(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte("nope"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadSettings(path); err == nil {
		t.Fatal("expected an error for malformed JSON")
	}
}
