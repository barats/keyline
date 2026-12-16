package ui

// Tests for the UI polish pass: grouped settings, the branded confirms,
// Host/Port editing, and the resize clamps.

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestSettingsLargeValueChoices(t *testing.T) {
	cases := []struct {
		choice string
		bytes  int64
	}{
		{"256 KB", 256 << 10},
		{"1 MB", 1 << 20},
		{"10 MB", 10 << 20},
		{"50 MB", 50 << 20},
	}
	for _, tc := range cases {
		if got, ok := bytesFromChoice(tc.choice); !ok || got != tc.bytes {
			t.Fatalf("bytesFromChoice(%q) = %d, %v; want %d", tc.choice, got, ok, tc.bytes)
		}
		if got := settingsChoiceBytes(tc.bytes); got != tc.choice {
			t.Fatalf("settingsChoiceBytes(%d) = %q; want %q", tc.bytes, got, tc.choice)
		}
	}
	if got := settingsChoiceBytes(512 << 10); got != "1 MB" {
		t.Fatalf("settingsChoiceBytes(512 KB) = %q; want 1 MB", got)
	}
}

func TestSettingsLargeValueSelectSaves(t *testing.T) {
	st, _ := newTestState(t)
	tr := ui.NewTester(func() { settingsView(st) }, 680, 600)
	defer tr.Close()
	tr.Frame()

	if err := tr.Click("1 MB"); err != nil {
		t.Fatalf("open large-value select: %v", err)
	}
	tr.Frame()
	if err := tr.Click("10 MB"); err != nil {
		t.Fatalf("choose 10 MB: %v", err)
	}
	tr.Frame()
	if got := st.settings.LargeValueBytes; got != 10<<20 {
		t.Fatalf("large-value threshold = %d, want %d", got, 10<<20)
	}
}

func TestSettingsSwitchesPersist(t *testing.T) {
	st, _ := newTestState(t)
	tr := ui.NewTester(func() { settingsView(st) }, 680, 600)
	defer tr.Close()
	tr.Frame()

	info, ok := tr.AccessByRole(ui.RoleSwitch, "Block dangerous console commands outright")
	if !ok {
		t.Fatal("safety preference is not a switch")
	}
	if _, ok := tr.AccessByRole(ui.RoleToggleButton, "Block dangerous console commands outright"); ok {
		t.Fatal("full-width toggle button still present")
	}
	tr.ClickAt(ui.Point{X: info.Bounds.X + info.Bounds.W/2, Y: info.Bounds.Y + info.Bounds.H/2})
	tr.Frame()
	if !st.settings.ConsoleBlockDangerous {
		t.Fatal("switch did not persist the setting")
	}
}

func TestAboutViewBranded(t *testing.T) {
	st, _ := newTestState(t)
	tr := ui.NewTester(func() { aboutView(st) }, 400, 380)
	defer tr.Close()
	tr.Frame()
	for _, text := range []string{"Keyline", "Version " + Version, "MIT licensed"} {
		if !tr.HasText(text) {
			t.Fatalf("About is missing %q: %v", text, tr.Texts())
		}
	}
}

func TestDeleteKeyOpensBrandedConfirm(t *testing.T) {
	st, _ := newTestState(t)
	st.settings.ConfirmDelete = true
	st.inspectorKey.Set("user:42")
	confirmDeleteKey(st)
	if !st.confirmOpen.Get() {
		t.Fatal("delete did not ask for confirmation")
	}
	if got := st.confirmReq.Get().Title; got != "Delete key?" {
		t.Fatalf("confirm title = %q", got)
	}
	st.ConfirmCancelled()
	if st.confirmOpen.Get() {
		t.Fatal("cancel did not close the confirmation")
	}
}

func TestSettingsRowsFitAtDefaultSize(t *testing.T) {
	st, _ := newTestState(t)
	tr := ui.NewTester(func() { settingsView(st) }, 680, 600)
	defer tr.Close()
	tr.Frame()

	for _, label := range []string{
		"Theme", "Scan count", "Large-value threshold",
		"Confirm dangerous console commands", "Confirm key deletes",
	} {
		rect, ok := tr.Find(label)
		if !ok {
			t.Fatalf("%q missing from settings: %v", label, tr.Texts())
		}
		if rect.X < 0 || rect.X+rect.W > 680 || rect.Y < 0 || rect.Y+rect.H > 600 {
			t.Fatalf("%q outside the default window: %+v", label, rect)
		}
	}

	// Widening centers the form instead of pinning it to the left edge.
	narrow, _ := tr.Find("Theme")
	tr.Resize(900, 700)
	tr.Frame()
	wide, ok := tr.Find("Scan count")
	if !ok {
		t.Fatal("Scan count missing after resize")
	}
	if wide.X <= narrow.X {
		t.Fatalf("settings did not follow the wider window: %+v", wide)
	}
}

func TestConfirmDialogRunsAction(t *testing.T) {
	st, _ := newTestState(t)
	tr := newTester(st)
	defer tr.Close()

	confirmed, canceled := false, false
	st.AskConfirm(confirmRequest{
		Title:       "Delete key?",
		Message:     "Delete user:42?",
		Detail:      "This cannot be undone.",
		Action:      "Delete",
		Destructive: true,
	}, func() { confirmed = true }, func() { canceled = true })
	tr.Frame()
	if !st.confirmOpen.Get() {
		t.Fatal("confirmation did not open")
	}
	if !tr.HasText("Delete key?") {
		t.Fatalf("dialog title missing: %v", tr.Texts())
	}
	if err := tr.Click("Delete"); err != nil {
		t.Fatalf("confirm: %v", err)
	}
	eventually(t, tr, func() bool { return confirmed && !st.confirmOpen.Get() },
		"confirmation did not run its action")
	if canceled {
		t.Fatal("confirm ran the cancel path")
	}
}

func TestConfirmDialogEscapeCancels(t *testing.T) {
	st, _ := newTestState(t)
	tr := newTester(st)
	defer tr.Close()

	canceled := false
	st.AskConfirm(confirmRequest{
		Title:  "Close connection?",
		Action: "Disconnect",
	}, nil, func() { canceled = true })
	tr.Frame()
	tr.Key(0, ui.KeyEscape)
	eventually(t, tr, func() bool { return canceled && !st.confirmOpen.Get() },
		"Escape did not cancel the confirmation")
}

func TestConnectionEditorRejectsBadPort(t *testing.T) {
	st, _ := newTestState(t)
	tr := newTester(st)
	defer tr.Close()

	if err := tr.Click("Add connection"); err != nil {
		t.Fatalf("open editor: %v", err)
	}
	st.draftName.Set("local")
	st.draftHost.Set("127.0.0.1")
	st.draftPort.Set("99999")
	waitClickable(t, tr, "Save")
	if err := tr.Click("Save"); err != nil {
		t.Fatalf("save: %v", err)
	}
	tr.Frame()
	if !tr.HasText("port must be a number from 1 to 65535") {
		t.Fatalf("port validation missing: %v", tr.Texts())
	}
	if !st.editorOpen.Get() {
		t.Fatal("editor closed on invalid port")
	}
}

func TestConsoleHeightClampsOnResize(t *testing.T) {
	st, tr, _, _ := consoleTest(t)

	st.consoleHeight.Set(560)
	tr.Frame()
	full := st.consoleHeight.Get()
	if full > 560 {
		t.Fatalf("console height = %v, want ≤ 560", full)
	}
	// The tester's window is 1080×680; it leaves 414 for the drawer.
	if full > 414 {
		t.Fatalf("console height = %v, want ≤ 414 in a 680-high window", full)
	}

	tr.Resize(880, 560)
	eventually(t, tr, func() bool {
		return st.consoleHeight.Get() <= 294
	}, "console drawer did not clamp at 880×560")

	// Shrinking never leaves the browser with less than its minimum.
	if got := st.consoleHeight.Get(); got < 140 {
		t.Fatalf("console height = %v, want ≥ 140", got)
	}
}
