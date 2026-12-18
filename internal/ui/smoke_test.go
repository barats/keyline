package ui

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/barats/keyline/internal/redisdb"
	"github.com/barats/keyline/internal/store"
	"github.com/egoist/mygo/ui"
)

// fakeOS is a memory secret store standing in for the OS backend.
type fakeOS struct{ m map[string]string }

func newFakeOS() *fakeOS { return &fakeOS{m: map[string]string{}} }

func (f *fakeOS) Set(id, password string) error { f.m[id] = password; return nil }
func (f *fakeOS) Get(id string) (string, error) {
	v, ok := f.m[id]
	if !ok {
		return "", store.ErrNotFound
	}
	return v, nil
}
func (f *fakeOS) Delete(id string) error { delete(f.m, id); return nil }

func newTestState(t *testing.T) (*State, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "profiles.json")
	st, err := NewState(Config{
		ProfilesPath: path,
		Secrets:      store.NewSecrets(newFakeOS(), func() bool { return false }),
	})
	if err != nil {
		t.Fatalf("new state: %v", err)
	}
	return st, path
}

func newTester(st *State) *ui.Tester {
	return ui.NewTester(func() { Root(st) }, 1080, 680)
}

// waitClickable pumps frames until the labeled element sits inside the
// window: a modal's layout and buttons need a frame before a click lands.
func waitClickable(t *testing.T, tr *ui.Tester, label string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		tr.Frame()
		if rect, ok := tr.Find(label); ok && rect.X >= 0 && rect.X+rect.W <= 1080 {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("%q never became clickable", label)
}

// eventually pumps frames until cond holds, so goroutine results posted
// through the window context surface.
func eventually(t *testing.T, tr *ui.Tester, cond func() bool, msg string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		tr.Frame()
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("%s (texts on screen: %v)", msg, tr.Texts())
}

func TestRootRendersEmptyState(t *testing.T) {
	st, _ := newTestState(t)
	tr := newTester(st)
	defer tr.Close()

	if !tr.HasText("Connections") {
		t.Fatalf("sidebar header missing: %v", tr.Texts())
	}
	if !tr.HasText("Add your first connection") {
		t.Fatalf("welcome state missing: %v", tr.Texts())
	}
	if !tr.HasText("Add connection") {
		t.Fatal("Add connection call to action missing")
	}
}

func TestEditorSaveProfileAndSidebar(t *testing.T) {
	st, path := newTestState(t)
	tr := newTester(st)
	defer tr.Close()

	if err := tr.Click("Add connection"); err != nil {
		t.Fatalf("open editor: %v", err)
	}
	tr.Frame()
	if !tr.HasText("Import from URI…") {
		t.Fatalf("editor did not open: %v", tr.Texts())
	}

	st.draftName.Set("local")
	st.draftHost.Set("127.0.0.1")
	st.draftPort.Set("6379")
	st.draftPass.Set("s3cret")
	waitClickable(t, tr, "Save")
	if err := tr.Click("Save"); err != nil {
		t.Fatalf("save: %v", err)
	}
	tr.Frame()

	if st.editorOpen.Get() {
		t.Fatal("editor stayed open after save")
	}
	if !tr.HasText("local") {
		t.Fatalf("saved profile missing from the sidebar: %v", tr.Texts())
	}

	// The profile persisted with the password behind a store ref.
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"local"`) || !strings.Contains(string(data), store.SecretRefStore) {
		t.Fatalf("profiles.json wrong: %s", data)
	}
	if strings.Contains(string(data), `"s3cret"`) {
		t.Fatal("the password leaked into profiles.json although the OS store was available")
	}
}

func TestImportURIFillsForm(t *testing.T) {
	st, _ := newTestState(t)
	tr := newTester(st)
	defer tr.Close()

	if err := tr.Click("Add connection"); err != nil {
		t.Fatalf("open editor: %v", err)
	}
	waitClickable(t, tr, "Import from URI…")
	if err := tr.Click("Import from URI…"); err != nil {
		t.Fatalf("open URI import: %v", err)
	}
	st.draftURI.Set("rediss://alice:s3cret@redis.internal:7000/3")
	waitClickable(t, tr, "Use URI")
	if err := tr.Click("Use URI"); err != nil {
		t.Fatalf("import: %v", err)
	}
	tr.Frame()

	if got := st.draftHost.Get(); got != "redis.internal" {
		t.Fatalf("host = %q", got)
	}
	if got := st.draftPort.Get(); got != "7000" {
		t.Fatalf("port = %q", got)
	}
	if st.draftURIOpen.Get() {
		t.Fatal("URI import stayed open")
	}
	if !st.draftTLS.Get() {
		t.Fatal("rediss scheme did not enable TLS")
	}
	if got := st.draftUser.Get(); got != "alice" {
		t.Fatalf("user = %q", got)
	}
	if got := st.draftPass.Get(); got != "s3cret" {
		t.Fatalf("password = %q", got)
	}
	if got := st.draftDB.Get(); got != "3" {
		t.Fatalf("db = %q", got)
	}
	if got := st.draftURI.Get(); got != "" {
		t.Fatalf("URI field not cleared: %q", got)
	}
}

func TestEditorValidation(t *testing.T) {
	st, _ := newTestState(t)
	tr := newTester(st)
	defer tr.Close()

	if err := tr.Click("Add connection"); err != nil {
		t.Fatalf("open editor: %v", err)
	}
	waitClickable(t, tr, "Save")
	if err := tr.Click("Save"); err != nil {
		t.Fatalf("save empty: %v", err)
	}
	tr.Frame()
	if !tr.HasText("Name is required") {
		t.Fatalf("name validation missing: %v", tr.Texts())
	}

	st.draftName.Set("x")
	st.draftHost.Set("127.0.0.1")
	st.draftPort.Set("6379")
	st.draftDB.Set("20")
	waitClickable(t, tr, "Save")
	if err := tr.Click("Save"); err != nil {
		t.Fatal(err)
	}
	tr.Frame()
	if !tr.HasText("database must be a number from 0 to 15") {
		t.Fatalf("db validation missing: %v", tr.Texts())
	}
}

func TestConnectFlow(t *testing.T) {
	mr := miniredis.RunT(t)
	st, path := newTestState(t)
	tr := newTester(st)
	defer tr.Close()

	p := store.NewProfile("local")
	p.Addrs = []string{mr.Addr()}
	st.doc.Upsert(p)
	if err := st.refresh(); err != nil {
		t.Fatal(err)
	}
	tr.Frame()

	st.ConnectProfile(p.ID)
	eventually(t, tr, func() bool {
		return st.ConnState(p.ID).Status == redisdb.StatusConnected
	}, "profile did not connect")

	// The browser replaces the placeholder: close lives in the header,
	// the db in the bottom strip. (TextInput placeholders do not appear
	// in the tester's text capture.)
	if !tr.HasText("Close") {
		t.Fatal("header close button missing")
	}
	if !tr.HasText("DB 0") {
		t.Fatalf("db indicator missing: %v", tr.Texts())
	}

	// The successful connect is persisted.
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"last_connected_at"`) {
		t.Fatalf("last_connected_at not persisted: %s", data)
	}

	st.DisconnectSelected()
	eventually(t, tr, func() bool {
		return st.ConnState(p.ID).Status == redisdb.StatusDisconnected
	}, "profile did not disconnect")
}

func TestConnectBadPasswordShowsInlineError(t *testing.T) {
	mr := miniredis.RunT(t)
	mr.RequireAuth("real-password")
	st, path := newTestState(t)
	tr := newTester(st)
	defer tr.Close()

	p := store.NewProfile("secured")
	p.Addrs = []string{mr.Addr()}
	st.doc.Upsert(p)
	if err := st.refresh(); err != nil {
		t.Fatal(err)
	}

	st.ConnectProfile(p.ID)
	eventually(t, tr, func() bool {
		return st.ConnState(p.ID).Status == redisdb.StatusError
	}, "connect attempt did not fail")

	if !tr.HasText("authentication failed") {
		t.Fatalf("inline auth error missing: %v", tr.Texts())
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "authentication failed") {
		t.Fatalf("last_error not persisted: %s", data)
	}
}

func TestDeleteProfile(t *testing.T) {
	st, path := newTestState(t)

	p := store.NewProfile("doomed")
	p.Addrs = []string{"127.0.0.1:6379"}
	st.doc.Upsert(p)
	if err := st.refresh(); err != nil {
		t.Fatal(err)
	}

	st.DeleteProfile(p.ID, func() bool { return true })
	if len(st.profiles.Peek()) != 0 {
		t.Fatalf("profile list = %d, want 0", len(st.profiles.Peek()))
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "doomed") {
		t.Fatalf("profile survived deletion: %s", data)
	}
}

func TestNormalizeHostPort(t *testing.T) {
	cases := []struct{ host, port, want string }{
		{"127.0.0.1", "6379", "127.0.0.1:6379"},
		{"redis.internal", "", "redis.internal:6379"},
		{" redis.internal ", "7000", "redis.internal:7000"},
		{"::1", "6379", "[::1]:6379"},
		{"[::1]", "6379", "[::1]:6379"},
	}
	for _, tc := range cases {
		got, err := normalizeHostPort(tc.host, tc.port)
		if err != nil || got != tc.want {
			t.Fatalf("normalizeHostPort(%q, %q) = %q, %v; want %q",
				tc.host, tc.port, got, err, tc.want)
		}
	}
	for _, bad := range []struct{ host, port string }{
		{"", "6379"}, {"a b", "6379"}, {"host", "99999"}, {"host", "x"},
	} {
		if _, err := normalizeHostPort(bad.host, bad.port); err == nil {
			t.Fatalf("normalizeHostPort(%q, %q) = nil error, want one", bad.host, bad.port)
		}
	}
}

func TestSplitAddr(t *testing.T) {
	cases := []struct{ in, host, port string }{
		{"127.0.0.1:6379", "127.0.0.1", "6379"},
		{"redis.internal", "redis.internal", "6379"},
		{"[::1]:6379", "::1", "6379"},
		{"", "", "6379"},
	}
	for _, tc := range cases {
		host, port := splitAddr(tc.in)
		if host != tc.host || port != tc.port {
			t.Fatalf("splitAddr(%q) = %q, %q; want %q, %q",
				tc.in, host, port, tc.host, tc.port)
		}
	}
}

func TestParseDBField(t *testing.T) {
	if n, err := parseDB("3"); err != nil || n != 3 {
		t.Fatalf("parseDB(3) = %d, %v", n, err)
	}
	if n, err := parseDB(""); err != nil || n != 0 {
		t.Fatalf("parseDB(empty) = %d, %v", n, err)
	}
	for _, bad := range []string{"16", "-1", "x"} {
		if _, err := parseDB(bad); err == nil {
			t.Fatalf("parseDB(%q) = nil error, want one", bad)
		}
	}
}

// TestContextCanceledRoot shuts the root context while a connect is in
// flight; the session must report an error, not hang.
func TestRootContextCancelsConnect(t *testing.T) {
	root, cancel := context.WithCancel(context.Background())
	path := filepath.Join(t.TempDir(), "profiles.json")
	st, err := NewState(Config{
		ProfilesPath: path,
		Secrets:      store.NewSecrets(newFakeOS(), func() bool { return false }),
		Root:         root,
	})
	if err != nil {
		t.Fatal(err)
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()

	p := store.NewProfile("slow")
	p.Addrs = []string{addr}
	st.doc.Upsert(p)

	done := make(chan struct{})
	go func() {
		defer close(done)
		st.ConnectProfile(p.ID)
	}()
	// Cancel while the dial is in flight.
	time.Sleep(20 * time.Millisecond)
	cancel()
	<-done

	// The dial aborts with the canceled context and the session lands in
	// a terminal state. Session.Status reads under the session's mutex,
	// so polling it here stays race-free against the connect goroutine;
	// the UI signals belong to the main thread and no test goroutine may
	// read them concurrently (the tester-backed tests cover that path).
	st.mu.Lock()
	sess := st.sessions[p.ID]
	st.mu.Unlock()
	if sess == nil {
		t.Fatal("no session for the canceled connect")
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		status, _ := sess.Status()
		if status == redisdb.StatusError || status == redisdb.StatusDisconnected {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("canceled connect settled at %s, want error or disconnected", status)
		}
		time.Sleep(5 * time.Millisecond)
	}

	// ConnectProfile's goroutine posts the failure to the state's
	// signals once the dial aborts; with no window in this test the
	// post runs inline on that goroutine, and touching the reactive
	// globals races the next test's engine mount. The post persists the
	// failure to profiles.json, so waiting on a non-empty last_error
	// waits on the goroutine itself.
	deadline = time.Now().Add(5 * time.Second)
	for {
		data, err := os.ReadFile(path)
		// MarshalIndent writes "key": value, hence the space.
		if err == nil && strings.Contains(string(data), `"last_error": "`) &&
			!strings.Contains(string(data), `"last_error": ""`) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the failed connect never persisted its error: %s", data)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func connectTestProfile(t *testing.T, st *State, tr *ui.Tester, p store.Profile) {
	t.Helper()
	st.doc.Upsert(p)
	if err := st.refresh(); err != nil {
		t.Fatal(err)
	}
	tr.Frame()
	st.ConnectProfile(p.ID)
	eventually(t, tr, func() bool {
		return st.ConnState(p.ID).Status == redisdb.StatusConnected
	}, "profile did not connect")
	eventually(t, tr, func() bool {
		return st.scanners[p.ID] != nil
	}, "scanner did not start")
}

func TestBrowserShowsKeys(t *testing.T) {
	mr := miniredis.RunT(t)
	for _, k := range []string{"user:1", "user:2", "session:abc"} {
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

	eventually(t, tr, func() bool {
		return tr.HasText("user:1") && tr.HasText("session:abc")
	}, "keys did not reach the list")
}

func TestBrowserFilterRestartsScan(t *testing.T) {
	mr := miniredis.RunT(t)
	for _, k := range []string{"user:1", "user:2", "session:abc"} {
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

	st.browserFilter.Set("user")
	eventually(t, tr, func() bool {
		rows := st.browserRows.Get()
		return len(rows) == 2 && tr.HasText("user:1")
	}, "filter did not narrow the rows")

	// Mid-scan restarts stay clean: change the filter while the previous
	// debounced scan may still run.
	st.browserFilter.Set("session")
	eventually(t, tr, func() bool {
		rows := st.browserRows.Get()
		return len(rows) == 1 && rows[0].Name == "session:abc"
	}, "second filter did not restart cleanly")
}

func TestBrowserEmptyKeyspaceState(t *testing.T) {
	mr := miniredis.RunT(t)
	st, _ := newTestState(t)
	tr := newTester(st)
	defer tr.Close()

	p := store.NewProfile("empty")
	p.Addrs = []string{mr.Addr()}
	connectTestProfile(t, st, tr, p)

	eventually(t, tr, func() bool {
		return tr.HasText("Nothing in DB 0")
	}, "empty keyspace state missing")
}

func TestBrowserPrefetchFillsTypes(t *testing.T) {
	mr := miniredis.RunT(t)
	if err := mr.Set("plain", "v"); err != nil {
		t.Fatal(err)
	}
	mr.HSet("h", "f", "a")
	st, _ := newTestState(t)
	tr := newTester(st)
	defer tr.Close()

	p := store.NewProfile("local")
	p.Addrs = []string{mr.Addr()}
	connectTestProfile(t, st, tr, p)

	// The visible-range prefetch fills TYPE for the rendered rows.
	eventually(t, tr, func() bool {
		rows := st.browserRows.Get()
		if len(rows) != 2 {
			return false
		}
		for _, r := range rows {
			if r.Type == "" {
				return false
			}
		}
		return true
	}, "prefetch did not fill row types")
}

func TestBrowserProfileSwitchRestoresRows(t *testing.T) {
	mr := miniredis.RunT(t)
	for _, k := range []string{"alpha:1", "alpha:2"} {
		if err := mr.Set(k, "v"); err != nil {
			t.Fatal(err)
		}
	}
	mr.Select(1)
	for _, k := range []string{"beta:1"} {
		if err := mr.Set(k, "v"); err != nil {
			t.Fatal(err)
		}
	}
	mr.Select(0)

	st, _ := newTestState(t)
	tr := newTester(st)
	defer tr.Close()

	pa := store.NewProfile("alpha")
	pa.Addrs = []string{mr.Addr()}
	pb := store.NewProfile("beta")
	pb.Addrs = []string{mr.Addr()}
	pb.DB = 1
	connectTestProfile(t, st, tr, pa)
	connectTestProfile(t, st, tr, pb)

	// Both connections are open; switching restores each scanner's rows.
	eventually(t, tr, func() bool {
		rows := st.browserRows.Get()
		return len(rows) == 1 && rows[0].Name == "beta:1"
	}, "beta's rows missing after connect")
	st.SelectProfile(pa.ID)
	eventually(t, tr, func() bool {
		rows := st.browserRows.Get()
		return len(rows) == 2 && rows[0].Name == "alpha:1"
	}, "alpha's rows did not come back on switch")
	st.SelectProfile(pb.ID)
	eventually(t, tr, func() bool {
		rows := st.browserRows.Get()
		return len(rows) == 1 && rows[0].Name == "beta:1"
	}, "beta's rows did not come back on switch")
}

func TestBrowserDbSwitch(t *testing.T) {
	mr := miniredis.RunT(t)
	if err := mr.Set("only-db0", "v"); err != nil {
		t.Fatal(err)
	}
	st, _ := newTestState(t)
	tr := newTester(st)
	defer tr.Close()

	p := store.NewProfile("local")
	p.Addrs = []string{mr.Addr()}
	connectTestProfile(t, st, tr, p)

	eventually(t, tr, func() bool {
		return tr.HasText("only-db0")
	}, "db0 key missing")

	st.SetBrowserDB("1")
	eventually(t, tr, func() bool {
		rows := st.browserRows.Get()
		return st.browserDB.Get() == "1" && len(rows) == 0 && !st.browserRebind.Get()
	}, "db switch did not complete")
	eventually(t, tr, func() bool {
		return tr.HasText("Nothing in DB 1")
	}, "db 1 empty state missing")
}

func TestBrowserDisconnectClearsBrowser(t *testing.T) {
	mr := miniredis.RunT(t)
	if err := mr.Set("k", "v"); err != nil {
		t.Fatal(err)
	}
	st, _ := newTestState(t)
	tr := newTester(st)
	defer tr.Close()

	p := store.NewProfile("local")
	p.Addrs = []string{mr.Addr()}
	connectTestProfile(t, st, tr, p)
	eventually(t, tr, func() bool { return len(st.browserRows.Get()) == 1 }, "rows missing")

	st.DisconnectSelected()
	eventually(t, tr, func() bool {
		return len(st.browserRows.Get()) == 0 &&
			st.ConnState(p.ID).Status == redisdb.StatusDisconnected
	}, "disconnect did not clear the browser")
}

func TestBrowserShortcutKFocusesFilter(t *testing.T) {
	mr := miniredis.RunT(t)
	st, _ := newTestState(t)
	tr := newTester(st)
	defer tr.Close()

	p := store.NewProfile("local")
	p.Addrs = []string{mr.Addr()}
	connectTestProfile(t, st, tr, p)

	tr.Key(ui.Cmd, ui.KeyK)
	tr.Frame()
	if !tr.Focused("Filter keys") {
		t.Fatal("⌘K did not focus the filter field")
	}
}

// TestWindowDragRegions presses the empty areas of every top strip —
// sidebar strip, home header, tab strip, context header — and expects
// the window-drag handle to take each press and each double click,
// while buttons inside the strips still take theirs (hidden title bar,
// app.go TitleBarHidden).
func TestWindowDragRegions(t *testing.T) {
	mr := miniredis.RunT(t)
	st, _ := newTestState(t)
	tr := newTester(st)
	defer tr.Close()

	// The sidebar strip (traffic lights, "Keyline") was already a drag
	// region; it stays one.
	tr.Frame()
	if !tr.DragRegionAt(ui.Point{X: 140, Y: 23}) {
		t.Fatal("sidebar strip is not a drag region")
	}
	drags := tr.WindowDrags()
	tr.PressButton(ui.Point{X: 140, Y: 23}, 0, 1)
	tr.ReleaseButton(ui.Point{X: 140, Y: 23}, 0)
	tr.Frame()
	if got := tr.WindowDrags(); got != drags+1 {
		t.Fatalf("press on the sidebar strip started %d drags, want 1", got-drags)
	}

	// The home header's empty middle drags the window too.
	if !tr.DragRegionAt(ui.Point{X: 600, Y: 20}) {
		t.Fatal("home header is not a drag region")
	}
	drags = tr.WindowDrags()
	tr.PressButton(ui.Point{X: 600, Y: 20}, 0, 1)
	tr.ReleaseButton(ui.Point{X: 600, Y: 20}, 0)
	tr.Frame()
	if got := tr.WindowDrags(); got != drags+1 {
		t.Fatalf("press on the home header started %d drags, want 1", got-drags)
	}

	// A double click on a drag region is the title-bar double click
	// (zoom, per the system setting), as on the real window.
	doubles := tr.TitleBarDoubleClicks()
	tr.PressButton(ui.Point{X: 600, Y: 20}, 0, 2)
	tr.ReleaseButton(ui.Point{X: 600, Y: 20}, 0)
	tr.Frame()
	if got := tr.TitleBarDoubleClicks(); got != doubles+1 {
		t.Fatalf("double click on the home header counted %d, want 1", got-doubles)
	}

	// With a tab open, the tab strip and the context header drag on
	// their empty areas; the key list below stays a plain click/scroll
	// surface.
	p := store.NewProfile("local")
	p.Addrs = []string{mr.Addr()}
	connectTestProfile(t, st, tr, p)
	tr.Frame()

	if !tr.DragRegionAt(ui.Point{X: 700, Y: 18}) {
		t.Fatal("tab strip is not a drag region")
	}
	drags = tr.WindowDrags()
	tr.PressButton(ui.Point{X: 700, Y: 18}, 0, 1)
	tr.ReleaseButton(ui.Point{X: 700, Y: 18}, 0)
	tr.Frame()
	if got := tr.WindowDrags(); got != drags+1 {
		t.Fatalf("press on the tab strip started %d drags, want 1", got-drags)
	}
	if tr.DragRegionAt(ui.Point{X: 500, Y: 300}) {
		t.Fatal("the key browser area became a drag region")
	}

	if !tr.DragRegionAt(ui.Point{X: 700, Y: 60}) {
		t.Fatal("context header is not a drag region")
	}

	// A button inside a drag container keeps its press: the ＋ in the
	// tab strip opens the connection sheet (the header's Close opens a
	// blocking native confirm, which a headless tester cannot answer,
	// so it stays unclicked here).
	drags = tr.WindowDrags()
	if err := tr.Click("New connection"); err != nil {
		t.Fatalf("new connection: %v", err)
	}
	if got := tr.WindowDrags(); got != drags {
		t.Fatal("clicking the tab strip's ＋ started a window drag")
	}
	waitClickable(t, tr, "Save")
	if !st.editorOpen.Get() {
		t.Fatal("the tab strip's ＋ did not open the connection sheet")
	}
	tr.Key(0, ui.KeyEscape)
	tr.Frame()
	if st.editorOpen.Get() {
		t.Fatal("esc did not close the connection sheet")
	}
}

// TestSidebarShowsConnectionsAndDatabasesOnly: v0.2's sidebar is a flat
// connection list; the active connection expands one level to its
// databases with counts, and keys/prefix folders stay in the browser.
func TestSidebarShowsConnectionsAndDatabasesOnly(t *testing.T) {
	mr := miniredis.RunT(t)
	for _, k := range []string{"user:1", "user:2"} {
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
		"the DB 0 rows did not reach the browser")

	rows := st.sideRows()
	conns, dbs := 0, 0
	for _, r := range rows {
		switch r.kind {
		case kindConn:
			conns++
		case kindDB:
			dbs++
		default:
			t.Fatalf("unexpected sidebar row kind %d", r.kind)
		}
	}
	if conns != 1 || dbs != 16 {
		t.Fatalf("sidebar rows = %d connections, %d databases; want 1 and 16", conns, dbs)
	}
	// The active database row is highlighted and carries the fetched count.
	eventually(t, tr, func() bool {
		for _, r := range st.sideRows() {
			if r.kind == kindDB && r.db == 0 {
				return r.countOK && r.count == 2 && r.active
			}
		}
		return false
	}, "DB 0 row did not receive its count")

	// Keys never appear as sidebar rows.
	for _, r := range st.sideRows() {
		if strings.Contains(r.id, "user:") || strings.Contains(r.label, "user:") {
			t.Fatalf("key leaked into the sidebar rows: %+v", r)
		}
	}
}

// TestSidebarShowsInlineLastError: a failed connection shows its error
// inline on the sidebar row.
func TestSidebarShowsInlineLastError(t *testing.T) {
	st, _ := newTestState(t)
	tr := newTester(st)
	defer tr.Close()

	p := store.NewProfile("broken")
	p.LastError = "WRONGPASS invalid username-password pair"
	st.doc.Profiles = append(st.doc.Profiles, p)
	if err := st.refresh(); err != nil {
		t.Fatal(err)
	}
	tr.Frame()
	if !tr.HasText("WRONGPASS invalid username-password pair") {
		t.Fatalf("inline last error missing from sidebar: %v", tr.Texts())
	}
}

// TestInspectorStaysOnWindowAtMinimumSize: the persisted split width
// clamps when the window narrows, keeping the inspector's actions
// reachable at the advertised minimum.
func TestInspectorStaysOnWindowAtMinimumSize(t *testing.T) {
	mr := miniredis.RunT(t)
	mr.HSet("h", "f", "a")
	st, _ := newTestState(t)
	tr := newTester(st)
	defer tr.Close()

	p := store.NewProfile("local")
	p.Addrs = []string{mr.Addr()}
	connectTestProfile(t, st, tr, p)
	st.OpenKeyRow(redisdb.KeyRow{Name: "h", Type: "hash"})
	eventually(t, tr, func() bool { return st.inspectorKey.Get() == "h" },
		"inspector did not open")

	tr.Resize(880, 560)
	deadline := time.Now().Add(3 * time.Second)
	for {
		tr.Frame()
		rect, ok := tr.Find("Delete")
		if ok && rect.X >= 0 && rect.X+rect.W <= 880 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the inspector's Delete button never fit the window: %+v", rect)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// TestMemoryOfUnknownIsNegative: an unserved profile is unknown, not 0.
func TestMemoryOfUnknownIsNegative(t *testing.T) {
	st, _ := newTestState(t)
	if got := st.MemoryOf("absent"); got != -1 {
		t.Fatalf("MemoryOf(absent) = %d, want -1", got)
	}
}

// TestTabStripReservesWindowControlsWhenCollapsed: with the sidebar
// hidden, the toggle button clears the system traffic lights instead of
// sitting under them.
func TestTabStripReservesWindowControlsWhenCollapsed(t *testing.T) {
	mr := miniredis.RunT(t)
	st, _ := newTestState(t)
	tr := newTester(st)
	defer tr.Close()

	p := store.NewProfile("local")
	p.Addrs = []string{mr.Addr()}
	connectTestProfile(t, st, tr, p)
	tr.SetTitleBar(ui.TitleBar{Height: 46, Left: 76, Right: 8, Bottom: 26})

	st.sidebarCollapsed.Set(true)
	tr.Frame()
	rect, ok := tr.Find("Toggle sidebar")
	if !ok {
		t.Fatal("toggle button missing with the sidebar collapsed")
	}
	if rect.X < 76 {
		t.Fatalf("toggle button at x=%.0f sits under the traffic lights (left 76)", rect.X)
	}
}

// Settings changes apply live: a running scanner picks up the new scan
// count and window cap without a reconnect (Tech_Design §13).
func TestSettingsApplyToRunningScanner(t *testing.T) {
	mr := miniredis.RunT(t)
	st, _ := newTestState(t)
	tr := newTester(st)
	defer tr.Close()

	p := store.NewProfile("local")
	p.Addrs = []string{mr.Addr()}
	connectTestProfile(t, st, tr, p)

	sc := st.scanners[p.ID]
	if sc == nil {
		t.Fatal("no scanner for the connected profile")
	}

	st.SaveSettingsFields(func(set *store.Settings) {
		set.ScanCount = 42
		set.LoadedWindowCap = 1234
	})
	if got := sc.Count(); got != 42 {
		t.Fatalf("running scanner count = %d, want 42", got)
	}
	if got := sc.Cap(); got != 1234 {
		t.Fatalf("running scanner cap = %d, want 1234", got)
	}
	if st.settings.ScanCount != 42 || st.settings.LoadedWindowCap != 1234 {
		t.Fatalf("settings = %+v, want the saved values", st.settings)
	}
}
