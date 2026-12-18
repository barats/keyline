package ui

// v0.2 feature tests: sortable List table, multi-select bulk actions,
// Folders drill-down, type-aware create-key, JSON tree view, multiline
// console parsing and persisted history.

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/barats/keyline/internal/redisdb"
	"github.com/barats/keyline/internal/store"
	"github.com/egoist/mygo/ui"
)

func TestBrowserSortAndHint(t *testing.T) {
	mr := miniredis.RunT(t)
	for _, k := range []string{"beta", "alpha", "gamma"} {
		if err := mr.Set(k, "v"); err != nil {
			t.Fatal(err)
		}
	}
	st, _ := newTestState(t)
	tr := newTester(st)
	defer tr.Close()

	p := store.NewProfile("local")
	p.Addrs = []string{mr.Addr()}
	connectTestProfile(t, st, tr, p)
	eventually(t, tr, func() bool { return len(st.browserRows.Get()) == 3 },
		"rows did not reach the browser")

	if err := tr.Click("Sort by Key"); err != nil {
		t.Fatalf("sort by key: %v", err)
	}
	tr.Frame()
	if got := st.browserSort.Get(); got.Column != "key" || got.Descending {
		t.Fatalf("sort after click = %+v, want key ascending", got)
	}
	if !tr.HasText("sorted within loaded keys") {
		t.Fatalf("local-sort hint missing: %v", tr.Texts())
	}
	rows := sortedKeyRows(st.browserRows.Get(), st.browserSort.Get())
	if rows[0].Name != "alpha" || rows[1].Name != "beta" || rows[2].Name != "gamma" {
		t.Fatalf("sorted order = %v", []string{rows[0].Name, rows[1].Name, rows[2].Name})
	}

	if err := tr.Click("Sort by Key"); err != nil {
		t.Fatalf("sort again: %v", err)
	}
	tr.Frame()
	if got := st.browserSort.Get(); !got.Descending {
		t.Fatalf("second click = %+v, want descending", got)
	}
	rows = sortedKeyRows(st.browserRows.Get(), st.browserSort.Get())
	if rows[0].Name != "gamma" {
		t.Fatalf("descending first row = %q, want gamma", rows[0].Name)
	}

	// Refresh resets the local sort and clears the hint.
	st.BrowserRefresh()
	tr.Frame()
	if got := st.browserSort.Get(); got.Column != "" {
		t.Fatalf("sort after refresh = %+v, want reset", got)
	}
}

func TestBrowserMultiSelectAndBulkDelete(t *testing.T) {
	mr := miniredis.RunT(t)
	for _, k := range []string{"k1", "k2", "k3"} {
		if err := mr.Set(k, "v"); err != nil {
			t.Fatal(err)
		}
	}
	st, _ := newTestState(t)
	tr := newTester(st)
	defer tr.Close()

	p := store.NewProfile("local")
	p.Addrs = []string{mr.Addr()}
	connectTestProfile(t, st, tr, p)
	eventually(t, tr, func() bool { return len(st.browserRows.Get()) == 3 },
		"rows did not reach the browser")

	tr.HoldModifiers(ui.Cmd)
	if err := tr.Click("k1"); err != nil {
		t.Fatalf("cmd-click k1: %v", err)
	}
	if err := tr.Click("k2"); err != nil {
		t.Fatalf("cmd-click k2: %v", err)
	}
	tr.HoldModifiers(0)
	tr.Frame()
	if got := st.browserSel.Len(); got != 2 {
		t.Fatalf("selection = %d keys (%v), want 2", got, st.browserSel.PeekKeys())
	}
	if !tr.HasText("2 selected") {
		t.Fatalf("bulk bar missing: %v", tr.Texts())
	}

	if err := tr.Click("Copy names"); err != nil {
		t.Fatalf("copy names: %v", err)
	}
	if got := tr.Clipboard(); got != "k1\nk2" {
		t.Fatalf("clipboard = %q, want k1\\nk2", got)
	}

	st.AskBulkDelete()
	tr.Frame()
	if !st.confirmOpen.Get() {
		t.Fatal("bulk delete did not ask for confirmation")
	}
	if got := st.confirmReq.Get().Message; got != "Delete 2 keys?" {
		t.Fatalf("confirm message = %q", got)
	}
	st.ConfirmChosen()
	eventually(t, tr, func() bool {
		return !mr.Exists("k1") && !mr.Exists("k2") && mr.Exists("k3")
	}, "bulk delete did not remove the selected keys")
	eventually(t, tr, func() bool { return st.browserSel.Len() == 0 },
		"selection did not clear after bulk delete")
}

func TestBrowserBulkTTLAndEscapeClearsSelection(t *testing.T) {
	mr := miniredis.RunT(t)
	for _, k := range []string{"k1", "k2"} {
		if err := mr.Set(k, "v"); err != nil {
			t.Fatal(err)
		}
	}
	st, _ := newTestState(t)
	tr := newTester(st)
	defer tr.Close()

	p := store.NewProfile("local")
	p.Addrs = []string{mr.Addr()}
	connectTestProfile(t, st, tr, p)
	eventually(t, tr, func() bool { return len(st.browserRows.Get()) == 2 },
		"rows did not reach the browser")

	tr.HoldModifiers(ui.Cmd)
	if err := tr.Click("k1"); err != nil {
		t.Fatalf("cmd-click k1: %v", err)
	}
	if err := tr.Click("k2"); err != nil {
		t.Fatalf("cmd-click k2: %v", err)
	}
	tr.HoldModifiers(0)
	tr.Frame()

	// Esc clears the multi-selection first.
	tr.Key(0, ui.KeyEscape)
	tr.Frame()
	if got := st.browserSel.Len(); got != 0 {
		t.Fatalf("Esc left %d keys selected", got)
	}

	tr.HoldModifiers(ui.Cmd)
	if err := tr.Click("k1"); err != nil {
		t.Fatalf("cmd-click k1: %v", err)
	}
	if err := tr.Click("k2"); err != nil {
		t.Fatalf("cmd-click k2: %v", err)
	}
	tr.HoldModifiers(0)
	tr.Frame()

	if err := tr.Click("Set TTL"); err != nil {
		t.Fatalf("open bulk TTL: %v", err)
	}
	tr.Frame()
	if !st.bulkTTLOpen.Get() {
		t.Fatal("bulk TTL dialog did not open")
	}
	st.bulkTTLDraft.Set("nonsense")
	st.ConfirmBulkTTL()
	tr.Frame()
	if st.bulkTTLErr.Get() == "" {
		t.Fatal("invalid bulk TTL was accepted")
	}
	st.bulkTTLDraft.Set("60s")
	st.ConfirmBulkTTL()
	eventually(t, tr, func() bool {
		return mr.TTL("k1") == time.Minute && mr.TTL("k2") == time.Minute
	}, "bulk TTL was not applied")
	eventually(t, tr, func() bool { return !st.bulkTTLOpen.Get() },
		"bulk TTL dialog did not close")
}

func TestBrowserFoldersDrillDown(t *testing.T) {
	mr := miniredis.RunT(t)
	for _, k := range []string{"user:1", "user:2", "session:abc", "greeting"} {
		if err := mr.Set(k, "v"); err != nil {
			t.Fatal(err)
		}
	}
	st, _ := newTestState(t)
	tr := newTester(st)
	defer tr.Close()

	p := store.NewProfile("local")
	p.Addrs = []string{mr.Addr()}
	connectTestProfile(t, st, tr, p)
	eventually(t, tr, func() bool { return len(st.browserRows.Get()) == 4 },
		"rows did not reach the browser")

	if err := tr.Click("Folders"); err != nil {
		t.Fatalf("switch to folders: %v", err)
	}
	tr.Frame()
	if got := st.browserView.Get(); got != "folders" {
		t.Fatalf("view = %q, want folders", got)
	}
	for _, want := range []string{"user", "session", "greeting"} {
		if !tr.HasText(want) {
			t.Fatalf("folders view missing %q: %v", want, tr.Texts())
		}
	}
	if err := tr.Click("user"); err != nil {
		t.Fatalf("drill into user: %v", err)
	}
	tr.Frame()
	if got := st.Tab(p.ID).Scope(); got != "user:" {
		t.Fatalf("scope = %q, want user:", got)
	}
	if !tr.HasText("All keys") || !tr.HasText("1") || !tr.HasText("2") {
		t.Fatalf("drilled folder missing breadcrumb/keys: %v", tr.Texts())
	}
	if tr.HasText("session") {
		t.Fatalf("keys outside the scope still show: %v", tr.Texts())
	}
	if err := tr.Click("All keys"); err != nil {
		t.Fatalf("clear scope: %v", err)
	}
	tr.Frame()
	if got := st.Tab(p.ID).Scope(); got != "" {
		t.Fatalf("scope after All keys = %q, want empty", got)
	}
}

func TestCreateKeyTypeAwareAtomic(t *testing.T) {
	mr := miniredis.RunT(t)
	st, _ := newTestState(t)
	tr := newTester(st)
	defer tr.Close()

	p := store.NewProfile("local")
	p.Addrs = []string{mr.Addr()}
	connectTestProfile(t, st, tr, p)

	st.OpenCreateKey()
	tr.Frame()
	if !st.createPanelOpen.Get() {
		t.Fatal("create panel did not open")
	}
	if !tr.HasText("Starting value") {
		t.Fatalf("string starting field missing: %v", tr.Texts())
	}
	st.createName.Set("greeting")
	st.createA.Set("hello")
	st.createTTL.Set("120")
	st.ConfirmCreateKey()
	eventually(t, tr, func() bool {
		return st.inspectorKey.Get() == "greeting" && !st.inspectorCreate.Get() &&
			!st.createPanelOpen.Get()
	}, "atomic string create did not open the loaded inspector")
	if got, err := mr.Get("greeting"); err != nil || got != "hello" {
		t.Fatalf("created value = %q, %v", got, err)
	}
	if got := mr.TTL("greeting"); got != 120*time.Second {
		t.Fatalf("created TTL = %v, want 120s", got)
	}
	waitIdle(t, st, tr)
	eventually(t, tr, func() bool { return st.inspectorWin.Get().String == "hello" },
		"inspector did not load the created value")

	// Hash with a starting field/value pair.
	st.OpenCreateKey()
	st.createName.Set("user:1")
	st.createType.Set("hash")
	st.createA.Set("name")
	st.createB.Set("ada")
	tr.Frame()
	if !tr.HasText("Field") || !tr.HasText("Value") {
		t.Fatalf("hash starting fields missing: %v", tr.Texts())
	}
	st.ConfirmCreateKey()
	eventually(t, tr, func() bool { return mr.HGet("user:1", "name") == "ada" },
		"atomic hash create did not write the field")

	// Zset rejects a non-numeric score.
	st.OpenCreateKey()
	st.createName.Set("scores")
	st.createType.Set("zset")
	st.createA.Set("m")
	st.createB.Set("not-a-number")
	st.ConfirmCreateKey()
	tr.Frame()
	if !strings.Contains(st.createErr.Get(), "score") {
		t.Fatalf("bad score error = %q", st.createErr.Get())
	}
	if mr.Exists("scores") {
		t.Fatal("zset with bad score was created")
	}

	// Empty starting entry keeps the pending-key flow.
	st.OpenCreateKey()
	st.createName.Set("pending:list")
	st.createType.Set("list")
	st.createA.Set("")
	st.ConfirmCreateKey()
	tr.Frame()
	if st.inspectorKey.Get() != "pending:list" || !st.inspectorCreate.Get() {
		t.Fatalf("pending flow: key=%q create=%v", st.inspectorKey.Get(), st.inspectorCreate.Get())
	}
	if mr.Exists("pending:list") {
		t.Fatal("pending key was created before its first edit")
	}
}

func TestJSONTreeToggle(t *testing.T) {
	mr := miniredis.RunT(t)
	if err := mr.Set("doc", `{"b":2,"a":{"x":"hi"},"arr":[1,2]}`); err != nil {
		t.Fatal(err)
	}
	st, _ := newTestState(t)
	tr := newTester(st)
	defer tr.Close()

	p := store.NewProfile("local")
	p.Addrs = []string{mr.Addr()}
	connectTestProfile(t, st, tr, p)
	openInspectorKey(t, st, tr, mr, "doc")
	eventually(t, tr, func() bool { return st.inspectorWin.Get().String != "" },
		"string value did not load")

	st.SetStringMode(StringModeJSON)
	eventually(t, tr, func() bool { return st.stringMode.Get() == StringModeJSON },
		"JSON mode did not switch")
	st.SetStringJSONView("tree")
	tr.Frame()
	for _, want := range []string{"a", "x", `"hi"`, "arr", "b"} {
		if !tr.HasText(want) {
			t.Fatalf("JSON tree missing %q: %v", want, tr.Texts())
		}
	}
	// Collapsing the object hides its children.
	st.toggleJSONNode("$.a")
	tr.Frame()
	if tr.HasText(`"hi"`) {
		t.Fatalf("collapsed node still shows its children: %v", tr.Texts())
	}
	if !tr.HasText("a") {
		t.Fatalf("collapsed node row disappeared: %v", tr.Texts())
	}
	// Expanding restores them.
	st.toggleJSONNode("$.a")
	tr.Frame()
	if !tr.HasText(`"hi"`) {
		t.Fatalf("expanded node did not restore its children: %v", tr.Texts())
	}
}

func TestParseConsoleLineMultiline(t *testing.T) {
	args, err := parseConsoleLine("SET greeting\n\"hello world\"")
	if err != nil {
		t.Fatalf("parse multiline: %v", err)
	}
	if len(args) != 3 || args[0] != "SET" || args[1] != "greeting" || args[2] != "hello world" {
		t.Fatalf("args = %q", args)
	}
}

func TestConsoleHistoryPersistsPerProfile(t *testing.T) {
	mr := miniredis.RunT(t)
	dir := t.TempDir()
	profilesPath := filepath.Join(dir, "profiles.json")
	historyPath := filepath.Join(dir, "console_history.json")
	secrets := store.NewSecrets(newFakeOS(), func() bool { return false })

	st, err := NewState(Config{
		ProfilesPath:       profilesPath,
		ConsoleHistoryPath: historyPath,
		Secrets:            secrets,
		Settings:           store.DefaultSettings(),
	})
	if err != nil {
		t.Fatalf("new state: %v", err)
	}
	tr := newTester(st)
	defer tr.Close()

	p := store.NewProfile("local")
	p.Addrs = []string{mr.Addr()}
	connectTestProfile(t, st, tr, p)
	st.RunConsole("SET greeting hello")
	eventually(t, tr, func() bool { return len(st.Tab(p.ID).Lines().Get()) == 1 },
		"console command did not run")

	h, err := store.LoadConsoleHistory(historyPath)
	if err != nil {
		t.Fatalf("load history: %v", err)
	}
	if got := h.Entries(p.ID); len(got) != 1 || got[0] != "SET greeting hello" {
		t.Fatalf("persisted history = %q", got)
	}

	// A fresh State over the same files restores the profile's history.
	st2, err := NewState(Config{
		ProfilesPath:       profilesPath,
		ConsoleHistoryPath: historyPath,
		Secrets:            secrets,
		Settings:           store.DefaultSettings(),
	})
	if err != nil {
		t.Fatalf("new state 2: %v", err)
	}
	st2.ensureTab(p.ID)
	if line, ok := st2.Tab(p.ID).HistoryUp(""); !ok || line != "SET greeting hello" {
		t.Fatalf("restored history up = %q, %v", line, ok)
	}
	_ = redisdb.KeyRow{}
}
