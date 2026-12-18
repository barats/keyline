package store

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestLoadSettingsMigratesV1WithBackup(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	original := []byte(`{"theme":"dark","scan_count":42,"console_gate_confirm":false}`)
	if err := os.WriteFile(path, original, 0o600); err != nil {
		t.Fatal(err)
	}

	out, err := LoadSettings(path)
	if err != nil {
		t.Fatalf("load v1: %v", err)
	}
	if out.Version != settingsVersion {
		t.Fatalf("version = %d, want %d", out.Version, settingsVersion)
	}
	if out.Theme != "dark" || out.ScanCount != 42 || out.ConsoleGateConfirm {
		t.Fatalf("v1 values lost in migration: %+v", out)
	}
	if out.ConsoleHeight != 220 || out.InspectorWidth != 380 || out.LoadedWindowCap != 200000 {
		t.Fatalf("new/default fields wrong: %+v", out)
	}

	bak := path + ".v1.bak"
	bakData, err := os.ReadFile(bak)
	if err != nil {
		t.Fatalf("backup missing: %v", err)
	}
	if string(bakData) != string(original) {
		t.Fatalf("backup content = %q, want original %q", bakData, original)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(bak)
		if err != nil {
			t.Fatal(err)
		}
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Fatalf("backup perms = %o, want 600", perm)
		}
	}

	// The migrated file is written as version 2 and reloads identically.
	var raw map[string]any
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	if got, _ := raw["version"].(float64); int(got) != settingsVersion {
		t.Fatalf("rewritten settings version = %v, want %d", raw["version"], settingsVersion)
	}
	again, err := LoadSettings(path)
	if err != nil {
		t.Fatalf("reload migrated: %v", err)
	}
	if again != out {
		t.Fatalf("reload mismatch:\nfirst:  %+v\nsecond: %+v", out, again)
	}
}

func TestBackupKeepsFirstOriginal(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	first := []byte(`{"scan_count":1}`)
	if err := os.WriteFile(path, first, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadSettings(path); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	// A second older file arriving later must not clobber the original backup.
	if err := os.WriteFile(path, []byte(`{"scan_count":2}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadSettings(path); err != nil {
		t.Fatalf("second migrate: %v", err)
	}
	bak, err := os.ReadFile(path + ".v1.bak")
	if err != nil {
		t.Fatal(err)
	}
	if string(bak) != string(first) {
		t.Fatalf("backup overwritten: %q, want %q", bak, first)
	}
}

func TestLoadSettingsRefusesNewerVersion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	original := []byte(`{"version":99,"scan_count":42}`)
	if err := os.WriteFile(path, original, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadSettings(path); !errors.Is(err, ErrNewerVersion) {
		t.Fatalf("error = %v, want ErrNewerVersion", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != string(original) {
		t.Fatal("newer settings file was modified")
	}
}

func TestLoadDocumentRefusesNewerVersion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "profiles.json")
	original := []byte(`{"version":2,"profiles":[]}`)
	if err := os.WriteFile(path, original, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadDocument(path); !errors.Is(err, ErrNewerVersion) {
		t.Fatalf("error = %v, want ErrNewerVersion", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != string(original) {
		t.Fatal("newer profiles file was modified")
	}
}

func TestLoadDocumentV1Preserved(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "profiles.json")
	original := []byte(`{"version":1,"profiles":[{"id":"abc","name":"local","mode":"direct","addrs":["127.0.0.1:6379"]}]}`)
	if err := os.WriteFile(path, original, 0o600); err != nil {
		t.Fatal(err)
	}
	doc, err := LoadDocument(path)
	if err != nil {
		t.Fatalf("load v1 profiles: %v", err)
	}
	if doc.Version != documentVersion || len(doc.Profiles) != 1 || doc.Profiles[0].Name != "local" {
		t.Fatalf("unexpected document: %+v", doc)
	}
	// No schema change in v0.2: the file is not rewritten on load.
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != string(original) {
		t.Fatal("v1 profiles file was rewritten on load")
	}
	if _, err := os.Stat(path + ".v1.bak"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unexpected backup for unchanged v1 profiles: %v", err)
	}
}
