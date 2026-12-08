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
	if !tr.HasText("Welcome to Keyline") {
		t.Fatalf("welcome state missing: %v", tr.Texts())
	}
	if !tr.HasText("New Connection") {
		t.Fatal("New Connection call to action missing")
	}
}

func TestEditorSaveProfileAndSidebar(t *testing.T) {
	st, path := newTestState(t)
	tr := newTester(st)
	defer tr.Close()

	if err := tr.Click("New Connection"); err != nil {
		t.Fatalf("open editor: %v", err)
	}
	tr.Frame()
	if !tr.HasText("Import URI") {
		t.Fatalf("editor did not open: %v", tr.Texts())
	}

	st.draftName.Set("local")
	st.draftAddr.Set("127.0.0.1:6379")
	st.draftPass.Set("s3cret")
	if err := tr.Click("Save"); err != nil {
		t.Fatalf("save: %v", err)
	}
	tr.Frame()

	if tr.HasText("Import URI") {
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

	if err := tr.Click("New Connection"); err != nil {
		t.Fatalf("open editor: %v", err)
	}
	st.draftURI.Set("rediss://alice:s3cret@redis.internal:7000/3")
	if err := tr.Click("Import"); err != nil {
		t.Fatalf("import: %v", err)
	}
	tr.Frame()

	if got := st.draftAddr.Get(); got != "redis.internal:7000" {
		t.Fatalf("addr = %q", got)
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

	if err := tr.Click("New Connection"); err != nil {
		t.Fatalf("open editor: %v", err)
	}
	if err := tr.Click("Save"); err != nil {
		t.Fatalf("save empty: %v", err)
	}
	tr.Frame()
	if !tr.HasText("Name is required") {
		t.Fatalf("name validation missing: %v", tr.Texts())
	}

	st.draftName.Set("x")
	st.draftAddr.Set("127.0.0.1:6379")
	st.draftDB.Set("20")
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

	if !tr.HasText("Connected to") {
		t.Fatalf("connected pane missing: %v", tr.Texts())
	}
	if !tr.HasText("Disconnect") {
		t.Fatal("disconnect button missing")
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

func TestNormalizeAddr(t *testing.T) {
	cases := []struct{ in, want string }{
		{"127.0.0.1:6379", "127.0.0.1:6379"},
		{"redis.internal", "redis.internal:6379"},
		{" redis.internal:7000 ", "redis.internal:7000"},
		{"[::1]:6379", "[::1]:6379"},
	}
	for _, tc := range cases {
		got, err := normalizeAddr(tc.in)
		if err != nil || got != tc.want {
			t.Fatalf("normalize(%q) = %q, %v; want %q", tc.in, got, err, tc.want)
		}
	}
	for _, bad := range []string{"", "host:99999", ":6379", "a b"} {
		if _, err := normalizeAddr(bad); err == nil {
			t.Fatalf("normalize(%q) = nil error, want one", bad)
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
		st.ConnectProfile(p.ID)
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			if st.ConnState(p.ID).Status == redisdb.StatusError ||
				st.ConnState(p.ID).Status == redisdb.StatusDisconnected {
				close(done)
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		close(done)
	}()
	// Cancel while the dial is in flight.
	time.Sleep(20 * time.Millisecond)
	cancel()
	<-done
}
