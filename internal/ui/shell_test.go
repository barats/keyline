package ui

// v0.2 shell tests: remembered layout fields load from settings and
// persist when the docked console or inspector pane is resized.

import (
	"path/filepath"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/barats/keyline/internal/redisdb"
	"github.com/barats/keyline/internal/store"
)

func TestShellLoadsRememberedLayout(t *testing.T) {
	settings := store.DefaultSettings()
	settings.ConsoleHeight = 260
	settings.InspectorWidth = 420
	st, err := NewState(Config{
		ProfilesPath: filepath.Join(t.TempDir(), "profiles.json"),
		Secrets:      store.NewSecrets(newFakeOS(), func() bool { return false }),
		Settings:     settings,
	})
	if err != nil {
		t.Fatalf("new state: %v", err)
	}
	if got := st.consoleHeight.Get(); got != 260 {
		t.Fatalf("console height = %v, want 260", got)
	}
	if got := st.inspectorWidth.Get(); got != 420 {
		t.Fatalf("inspector width = %v, want 420", got)
	}
}

func TestShellPersistsLayoutChanges(t *testing.T) {
	mr := miniredis.RunT(t)
	mr.HSet("h", "f", "a")
	dir := t.TempDir()
	settingsPath := filepath.Join(dir, "settings.json")
	st, err := NewState(Config{
		ProfilesPath: filepath.Join(dir, "profiles.json"),
		SettingsPath: settingsPath,
		Secrets:      store.NewSecrets(newFakeOS(), func() bool { return false }),
		Settings:     store.DefaultSettings(),
	})
	if err != nil {
		t.Fatalf("new state: %v", err)
	}
	tr := newTester(st)
	defer tr.Close()

	p := store.NewProfile("local")
	p.Addrs = []string{mr.Addr()}
	connectTestProfile(t, st, tr, p)
	st.OpenKeyRow(redisdb.KeyRow{Name: "h", Type: "hash"})
	eventually(t, tr, func() bool { return st.inspectorKey.Get() == "h" },
		"inspector did not open")
	st.ToggleConsole()
	tr.Frame()

	st.inspectorWidth.Set(450)
	st.consoleHeight.Set(300)
	tr.Frame()

	out, err := store.LoadSettings(settingsPath)
	if err != nil {
		t.Fatalf("load settings: %v", err)
	}
	if out.InspectorWidth != 450 {
		t.Fatalf("persisted inspector width = %d, want 450", out.InspectorWidth)
	}
	if out.ConsoleHeight != 300 {
		t.Fatalf("persisted console height = %d, want 300", out.ConsoleHeight)
	}
}
