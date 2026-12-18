package ui

// Command palette (⌘P) tests: open/filter/run, keyboard navigation and
// the Esc cascade.

import (
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/barats/keyline/internal/store"
	"github.com/egoist/mygo/ui"
)

func TestPaletteOpensFiltersAndOpensKey(t *testing.T) {
	mr := miniredis.RunT(t)
	if err := mr.Set("greeting", "hello"); err != nil {
		t.Fatal(err)
	}
	st, _ := newTestState(t)
	tr := newTester(st)
	defer tr.Close()

	p := store.NewProfile("local")
	p.Addrs = []string{mr.Addr()}
	connectTestProfile(t, st, tr, p)
	eventually(t, tr, func() bool { return len(st.browserRows.Get()) == 1 },
		"rows did not reach the browser")

	tr.Key(ui.Cmd, ui.KeyP)
	tr.Frame()
	if !st.paletteOpen.Get() {
		t.Fatal("⌘P did not open the palette")
	}
	if !tr.HasText("Action") || !tr.HasText("Connection") {
		t.Fatalf("empty palette missing categories: %v", tr.Texts())
	}
	tr.Type("greeting")
	tr.Frame()
	if !tr.HasText("greeting") || !tr.HasText("Key") {
		t.Fatalf("palette did not find the loaded key: %v", tr.Texts())
	}
	tr.Key(0, ui.KeyEnter)
	eventually(t, tr, func() bool {
		return !st.paletteOpen.Get() && st.inspectorKey.Get() == "greeting"
	}, "Enter did not run the palette key result")
}

func TestPaletteKeyboardNavigationRunsAction(t *testing.T) {
	st, _ := newTestState(t)
	tr := newTester(st)
	defer tr.Close()

	st.OpenPalette()
	tr.Frame()
	tr.Type("switch theme")
	tr.Frame()
	if got := st.paletteIndex.Get(); got != 0 {
		t.Fatalf("initial index = %d, want 0", got)
	}
	tr.Key(0, ui.KeyDown)
	tr.Frame()
	if got := st.paletteIndex.Get(); got != 1 {
		t.Fatalf("index after Down = %d, want 1", got)
	}
	tr.Key(0, ui.KeyUp)
	tr.Frame()
	if got := st.paletteIndex.Get(); got != 0 {
		t.Fatalf("index after Up = %d, want 0", got)
	}
	tr.Key(0, ui.KeyDown)
	tr.Key(0, ui.KeyEnter)
	eventually(t, tr, func() bool {
		return !st.paletteOpen.Get() && st.settings.Theme == "dark"
	}, "Enter did not run the highlighted theme action")
}

func TestPaletteEscapeCloses(t *testing.T) {
	st, _ := newTestState(t)
	tr := newTester(st)
	defer tr.Close()

	st.OpenPalette()
	tr.Frame()
	if !st.paletteOpen.Get() {
		t.Fatal("palette did not open")
	}
	tr.Key(0, ui.KeyEscape)
	tr.Frame()
	if st.paletteOpen.Get() {
		t.Fatal("Esc did not close the palette")
	}
}

func TestPaletteActionsAndDatabases(t *testing.T) {
	mr := miniredis.RunT(t)
	st, _ := newTestState(t)
	tr := newTester(st)
	defer tr.Close()

	p := store.NewProfile("local")
	p.Addrs = []string{mr.Addr()}
	connectTestProfile(t, st, tr, p)

	st.OpenPalette()
	tr.Frame()
	tr.Type("new key")
	tr.Frame()
	if !tr.HasText("New key") {
		t.Fatalf("action search missing New key: %v", tr.Texts())
	}
	tr.Key(0, ui.KeyEnter)
	tr.Frame()
	if !st.createPanelOpen.Get() || st.paletteOpen.Get() {
		t.Fatalf("New key action did not open the create panel (panel=%v palette=%v)",
			st.createPanelOpen.Get(), st.paletteOpen.Get())
	}
	st.CancelCreateKey()

	st.OpenPalette()
	tr.Frame()
	tr.Type("DB 3")
	tr.Frame()
	if !tr.HasText("DB 3") || !tr.HasText("Database") {
		t.Fatalf("database search missing DB 3: %v", tr.Texts())
	}
	tr.Key(0, ui.KeyEnter)
	eventually(t, tr, func() bool { return st.browserDB.Get() == "3" },
		"database result did not switch the active DB")
}
