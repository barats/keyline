package ui

// Inspector tests drive the model through the same flows the views
// call, with the tester pumping frames so goroutine results posted via
// the window context surface (ADR 0006: no automated UI suite in 0.1;
// these cover the state machine and the render, not pixel layout).

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/barats/keyline/internal/redisdb"
	"github.com/barats/keyline/internal/store"
	"github.com/egoist/mygo/ui"
	"github.com/redis/go-redis/v9"
)

// openInspectorKey connects a profile and opens the inspector on the
// key, pumping until the value window lands.
func openInspectorKey(t *testing.T, st *State, tr *ui.Tester, mr *miniredis.Miniredis, key string) {
	t.Helper()
	p := store.NewProfile("local")
	p.Addrs = []string{mr.Addr()}
	connectTestProfile(t, st, tr, p)
	st.OpenKeyRow(redisdb.KeyRow{Name: key})
	eventually(t, tr, func() bool {
		return st.inspectorKey.Get() == key && !st.inspectorLoading.Get()
	}, "inspector did not finish loading")
}

// waitIdle pumps until no inspector op is in flight, so rapid test
// steps do not hit the saving guard.
func waitIdle(t *testing.T, st *State, tr *ui.Tester) {
	t.Helper()
	eventually(t, tr, func() bool {
		return !st.inspectorSaving.Get() && !st.inspectorLoading.Get()
	}, "an inspector op never settled")
}

func TestInspectorOpensStringKey(t *testing.T) {
	mr := miniredis.RunT(t)
	if err := mr.Set("greeting", "hello world"); err != nil {
		t.Fatal(err)
	}
	st, _ := newTestState(t)
	tr := newTester(st)
	defer tr.Close()

	openInspectorKey(t, st, tr, mr, "greeting")

	if got := st.inspectorType.Get(); got != "string" {
		t.Fatalf("type = %q, want string", got)
	}
	if got := st.inspectorWin.Get().String; got != "hello world" {
		t.Fatalf("window string = %q", got)
	}
	if st.stringEditor == nil || st.stringEditor.Buffer.String() != "hello world" {
		t.Fatalf("string editor not seeded: %v", st.stringEditor)
	}
	if !tr.HasText("greeting") || !tr.HasText("string") {
		t.Fatalf("header missing the key or the type badge: %v", tr.Texts())
	}

	st.CloseInspector()
	tr.Frame()
	if st.inspectorKey.Get() != "" {
		t.Fatal("inspector stayed open after CloseInspector")
	}
}

func TestInspectorStringEditorMountsOnFirstOpen(t *testing.T) {
	// The editor pane builds once, when the type lands; its guard must
	// react to the editor being created by the async window load, or
	// the first string key of a session shows an empty editor.
	mr := miniredis.RunT(t)
	if err := mr.Set("greeting", "hello world"); err != nil {
		t.Fatal(err)
	}
	st, _ := newTestState(t)
	tr := newTester(st)
	defer tr.Close()

	openInspectorKey(t, st, tr, mr, "greeting")

	if st.stringEditor == nil {
		t.Fatal("string editor state missing after load")
	}
	if !st.stringEditorReady.Get() {
		t.Fatal("string editor ready signal did not flip on the first load")
	}
	tr.Frame()
	// The editor draws its buffer on the canvas; its a11y label is what
	// the render can assert.
	if !tr.HasText("Code editor") {
		t.Fatalf("string editor view missing on first open: %v", tr.Texts())
	}
}

func TestInspectorStringSaveKeepsTTL(t *testing.T) {
	mr := miniredis.RunT(t)
	if err := mr.Set("cfg", "old"); err != nil {
		t.Fatal(err)
	}
	mr.SetTTL("cfg", 5*time.Minute)
	st, _ := newTestState(t)
	tr := newTester(st)
	defer tr.Close()

	openInspectorKey(t, st, tr, mr, "cfg")

	st.stringEditor.Buffer.Set("new value")
	st.SaveStringValue()
	eventually(t, tr, func() bool {
		v, _ := mr.Get("cfg")
		return v == "new value"
	}, "saved value did not reach the server")

	ttl := mr.TTL("cfg")
	if ttl <= 0 {
		t.Fatalf("TTL = %v, want it kept by KEEPTTL", ttl)
	}
}

func TestInspectorEditsHashField(t *testing.T) {
	mr := miniredis.RunT(t)
	mr.HSet("h", "keep", "1", "edit", "before")
	st, _ := newTestState(t)
	tr := newTester(st)
	defer tr.Close()

	openInspectorKey(t, st, tr, mr, "h")
	if got := st.inspectorType.Get(); got != "hash" {
		t.Fatalf("type = %q, want hash", got)
	}
	if len(st.inspectorWin.Get().Hash) != 2 {
		t.Fatalf("window = %+v", st.inspectorWin.Get().Hash)
	}

	st.SelectInspectorEntry("edit")
	eventually(t, tr, func() bool { return st.editDraft.Get() == "before" },
		"edit draft did not fill from the selection")
	st.editDraft.Set("after")
	st.SaveSelectedHashField()
	eventually(t, tr, func() bool {
		v := mr.HGet("h", "edit")
		return v == "after"
	}, "edited field did not reach the server")
	waitIdle(t, st, tr)

	// The window patched in place, keeping the other field.
	eventually(t, tr, func() bool {
		for _, e := range st.inspectorWin.Get().Hash {
			if e.Field == "edit" {
				return e.Value == "after"
			}
		}
		return false
	}, "window did not patch the edited field")
	if !tr.HasText("after") {
		t.Fatalf("edited value missing from the table: %v", tr.Texts())
	}
}

func TestInspectorAddAndDeleteHashField(t *testing.T) {
	mr := miniredis.RunT(t)
	mr.HSet("h", "seed", "1")
	st, _ := newTestState(t)
	tr := newTester(st)
	defer tr.Close()

	openInspectorKey(t, st, tr, mr, "h")

	st.addA.Set("name")
	st.addB.Set("keyline")
	st.AddHashField()
	eventually(t, tr, func() bool {
		return mr.HGet("h", "name") == "keyline"
	}, "added field did not reach the server")
	waitIdle(t, st, tr)
	eventually(t, tr, func() bool {
		return len(st.inspectorWin.Get().Hash) == 2
	}, "window did not grow with the added field")
	if !tr.HasText("keyline") {
		t.Fatalf("added field missing from the table: %v", tr.Texts())
	}

	st.SelectInspectorEntry("name")
	st.DeleteSelectedHashField()
	eventually(t, tr, func() bool {
		return mr.HGet("h", "name") == ""
	}, "HDEL did not reach the server")
	waitIdle(t, st, tr)
	eventually(t, tr, func() bool {
		return len(st.inspectorWin.Get().Hash) == 1
	}, "window did not shrink with the deleted field")
}

func TestInspectorSetAndClearTTL(t *testing.T) {
	mr := miniredis.RunT(t)
	if err := mr.Set("k", "v"); err != nil {
		t.Fatal(err)
	}
	st, _ := newTestState(t)
	tr := newTester(st)
	defer tr.Close()

	openInspectorKey(t, st, tr, mr, "k")

	st.ttlDraft.Set("90")
	st.SetKeyTTL()
	eventually(t, tr, func() bool {
		return mr.TTL("k") > 0
	}, "TTL did not reach the server")
	waitIdle(t, st, tr)
	eventually(t, tr, func() bool {
		meta := st.inspectorMeta.Get()
		return meta.TTLKnown && meta.TTL > 0
	}, "meta did not refresh with the TTL")
	eventually(t, tr, func() bool { return st.ttlLeft.Get() != "" },
		"countdown did not start")

	st.ClearKeyTTL()
	eventually(t, tr, func() bool {
		return mr.TTL("k") == 0
	}, "PERSIST did not clear the TTL")
	eventually(t, tr, func() bool {
		return st.inspectorMeta.Get().NoExpiry
	}, "meta did not refresh after PERSIST")
}

func TestInspectorTTLInputParsing(t *testing.T) {
	for raw, want := range map[string]time.Duration{
		"90":    90 * time.Second,
		"90s":   90 * time.Second,
		"5m":    5 * time.Minute,
		"1h30m": 90 * time.Minute,
		"2d":    48 * time.Hour,
	} {
		got, err := parseTTLInput(raw)
		if err != nil || got != want {
			t.Errorf("parseTTLInput(%q) = %v, %v; want %v", raw, got, err, want)
		}
	}
	for _, raw := range []string{"", "0", "-5", "abc"} {
		if _, err := parseTTLInput(raw); err == nil {
			t.Errorf("parseTTLInput(%q) accepted a bad value", raw)
		}
	}
}

func TestInspectorDeleteKey(t *testing.T) {
	mr := miniredis.RunT(t)
	if err := mr.Set("doomed", "v"); err != nil {
		t.Fatal(err)
	}
	st, _ := newTestState(t)
	tr := newTester(st)
	defer tr.Close()

	p := store.NewProfile("local")
	p.Addrs = []string{mr.Addr()}
	connectTestProfile(t, st, tr, p)
	st.browserSelected.Set("doomed")
	waitIdle(t, st, tr)

	// ⌘⌫ with the inspector closed deletes the selected row.
	st.DeleteCurrentKey()
	eventually(t, tr, func() bool {
		return !mr.Exists("doomed")
	}, "UNLINK did not reach the server")
	eventually(t, tr, func() bool { return st.inspectorKey.Get() == "" },
		"delete opened the inspector")
}

func TestInspectorRenameKey(t *testing.T) {
	mr := miniredis.RunT(t)
	if err := mr.Set("old", "v"); err != nil {
		t.Fatal(err)
	}
	st, _ := newTestState(t)
	tr := newTester(st)
	defer tr.Close()

	openInspectorKey(t, st, tr, mr, "old")

	st.renameDraft.Set("new")
	st.RenameCurrentKey()
	eventually(t, tr, func() bool {
		v, _ := mr.Get("new")
		return v == "v"
	}, "RENAME did not reach the server")
	eventually(t, tr, func() bool { return st.inspectorKey.Get() == "" },
		"inspector stayed open after rename")
	if mr.Exists("old") {
		t.Fatal("old key survived the rename")
	}

	// Renaming onto an existing name is refused.
	if err := mr.Set("victim", "keep"); err != nil {
		t.Fatal(err)
	}
	st.OpenKeyRow(redisdb.KeyRow{Name: "new"})
	eventually(t, tr, func() bool { return st.inspectorKey.Get() == "new" }, "reopen failed")
	st.renameDraft.Set("victim")
	st.RenameCurrentKey()
	eventually(t, tr, func() bool {
		return st.inspectorOpErr.Get() != ""
	}, "collision did not surface")
	if v, _ := mr.Get("victim"); v != "keep" {
		t.Fatalf("collision overwrote the target: %q", v)
	}
}

func TestInspectorListPatching(t *testing.T) {
	mr := miniredis.RunT(t)
	if _, err := mr.RPush("l", "a", "b", "c"); err != nil {
		t.Fatal(err)
	}
	st, _ := newTestState(t)
	tr := newTester(st)
	defer tr.Close()

	openInspectorKey(t, st, tr, mr, "l")
	// The window covers the whole list, so pushes and pops patch it.
	st.addA.Set("head")
	st.ListPush(true)
	eventually(t, tr, func() bool {
		w := st.inspectorWin.Get()
		return w.List[0].Value == "head" && w.List[1].Index == 1 && w.Total == 4
	}, "LPUSH did not patch the window head")
	st.addA.Set("tail")
	st.ListPush(false)
	eventually(t, tr, func() bool {
		w := st.inspectorWin.Get()
		last := w.List[len(w.List)-1]
		return last.Value == "tail" && last.Index == 4 && w.Total == 5
	}, "RPUSH did not patch the window tail")

	st.ListPop(true)
	eventually(t, tr, func() bool {
		w := st.inspectorWin.Get()
		return w.List[0].Value == "a" && w.List[0].Index == 0 && w.Total == 4
	}, "LPOP did not patch the window head")

	// Edit by index.
	st.SelectInspectorEntry("2")
	eventually(t, tr, func() bool { return st.editDraft.Get() == "c" }, "edit draft did not fill")
	st.editDraft.Set("C")
	st.SaveSelectedListIndex()
	eventually(t, tr, func() bool {
		v, _ := mr.List("l")
		return len(v) == 4 && v[2] == "C"
	}, "LSET did not reach the server")
	waitIdle(t, st, tr)

	// Remove by value reloads the window (duplicates make local patches
	// unreliable).
	st.SelectInspectorEntry("1")
	st.ListRemoveSelected()
	eventually(t, tr, func() bool {
		v, _ := mr.List("l")
		return len(v) == 3 && v[1] == "C"
	}, "LREM did not reach the server")
	eventually(t, tr, func() bool {
		w := st.inspectorWin.Get()
		return len(w.List) == 3 && w.List[1].Value == "C"
	}, "window did not reload after LREM")
}

func TestInspectorListLoadMore(t *testing.T) {
	mr := miniredis.RunT(t)
	vals := make([]string, 1200)
	for i := range vals {
		vals[i] = fmt.Sprintf("e%d", i)
	}
	if _, err := mr.RPush("list", vals...); err != nil {
		t.Fatal(err)
	}
	st, _ := newTestState(t)
	tr := newTester(st)
	defer tr.Close()

	openInspectorKey(t, st, tr, mr, "list")
	if got := len(st.inspectorWin.Get().List); got != redisdb.InspectorWindowSize {
		t.Fatalf("first window = %d entries", got)
	}

	st.InspectorLoadMore()
	eventually(t, tr, func() bool {
		return len(st.inspectorWin.Get().List) == 2*redisdb.InspectorWindowSize
	}, "load more did not land")
	if !st.inspectorWin.Get().HasMore {
		t.Fatal("HasMore cleared while 200 elements remain")
	}

	// A push to the tail of a partly loaded list leaves the window as
	// it is; the total still moves.
	st.addA.Set("tail-value")
	st.ListPush(false)
	waitIdle(t, st, tr)
	eventually(t, tr, func() bool {
		w := st.inspectorWin.Get()
		return w.Total == 1201 && len(w.List) == 2*redisdb.InspectorWindowSize
	}, "RPUSH on a partly loaded list mispatched the window")

	st.ListPop(true)
	eventually(t, tr, func() bool {
		v, _ := mr.List("list")
		return len(v) == 1200 && v[0] == "e1"
	}, "LPOP did not remove the head")
}

func TestInspectorSetEdits(t *testing.T) {
	mr := miniredis.RunT(t)
	if _, err := mr.SAdd("s", "a", "b"); err != nil {
		t.Fatal(err)
	}
	st, _ := newTestState(t)
	tr := newTester(st)
	defer tr.Close()

	openInspectorKey(t, st, tr, mr, "s")

	st.addA.Set("c")
	st.SetAddMember()
	eventually(t, tr, func() bool {
		members, _ := mr.SMembers("s")
		return len(members) == 3
	}, "SADD did not reach the server")
	eventually(t, tr, func() bool {
		return len(st.inspectorWin.Get().Set) == 3
	}, "window did not grow with the added member")

	waitIdle(t, st, tr)
	st.SelectInspectorEntry("b")
	st.SetRemoveSelected()
	eventually(t, tr, func() bool {
		members, _ := mr.SMembers("s")
		return len(members) == 2
	}, "SREM did not reach the server")
	eventually(t, tr, func() bool {
		return len(st.inspectorWin.Get().Set) == 2
	}, "window did not shrink with the removed member")
}

func TestInspectorZSetEdits(t *testing.T) {
	mr := miniredis.RunT(t)
	if _, err := mr.ZAdd("z", 1, "one"); err != nil {
		t.Fatal(err)
	}
	if _, err := mr.ZAdd("z", 3, "three"); err != nil {
		t.Fatal(err)
	}
	st, _ := newTestState(t)
	tr := newTester(st)
	defer tr.Close()

	openInspectorKey(t, st, tr, mr, "z")

	st.addA.Set("two")
	st.addB.Set("2.5")
	st.ZSetAddMember(st.addA.Get(), st.addB.Get())
	eventually(t, tr, func() bool {
		score, err := mr.ZScore("z", "two")
		return err == nil && score == 2.5
	}, "ZADD did not reach the server")
	waitIdle(t, st, tr)
	// The window re-sorts by score: one, two, three.
	eventually(t, tr, func() bool {
		w := st.inspectorWin.Get()
		return len(w.ZSet) == 3 && w.ZSet[1].Member == "two"
	}, "added member did not re-sort into the window")

	st.SelectInspectorEntry("two")
	eventually(t, tr, func() bool { return st.editDraft.Get() == "2.5" }, "score draft did not fill")
	st.editDraft.Set("0.5")
	waitIdle(t, st, tr)
	st.ZSetAddMember(st.inspectorSel.Get(), st.editDraft.Get())
	eventually(t, tr, func() bool {
		w := st.inspectorWin.Get()
		return len(w.ZSet) > 0 && w.ZSet[0].Member == "two" && w.ZSet[0].Score == 0.5
	}, "score edit did not re-sort the window")
}

func TestInspectorCreateKeyFlow(t *testing.T) {
	mr := miniredis.RunT(t)
	st, _ := newTestState(t)
	tr := newTester(st)
	defer tr.Close()

	p := store.NewProfile("local")
	p.Addrs = []string{mr.Addr()}
	connectTestProfile(t, st, tr, p)

	st.OpenCreateKey()
	tr.Frame()
	if !tr.HasText("New key") {
		t.Fatalf("create view missing: %v", tr.Texts())
	}
	st.createName.Set("fresh:hash")
	st.createType.Set("hash")
	st.ConfirmCreateKey()
	eventually(t, tr, func() bool {
		return st.inspectorKey.Get() == "fresh:hash" && st.inspectorCreate.Get()
	}, "create flow did not open the editor")

	st.addA.Set("first")
	st.addB.Set("field")
	st.AddHashField()
	eventually(t, tr, func() bool {
		v := mr.HGet("fresh:hash", "first")
		return v == "field"
	}, "first field did not create the key")
	waitIdle(t, st, tr)
	eventually(t, tr, func() bool {
		meta := st.inspectorMeta.Get()
		return !meta.Missing && meta.Total == 1
	}, "meta did not refresh after the key came into being")

	// A colliding name is refused before anything is written.
	st.CloseInspector()
	st.OpenCreateKey()
	st.createName.Set("fresh:hash")
	st.ConfirmCreateKey()
	eventually(t, tr, func() bool { return st.createErr.Get() != "" },
		"collision did not surface in the create flow")
}

func TestInspectorSizeGuardUnit(t *testing.T) {
	st, _ := newTestState(t)
	st.settings.LargeValueBytes = 1 << 20
	st.settings.LargeValueElements = 10000

	for _, tc := range []struct {
		meta redisdb.ValueMeta
		want bool
	}{
		{redisdb.ValueMeta{Type: "string", Total: 1 << 20}, true},
		{redisdb.ValueMeta{Type: "string", Total: (1 << 20) - 1}, false},
		{redisdb.ValueMeta{Type: "hash", Total: 10000}, true},
		{redisdb.ValueMeta{Type: "hash", Total: 9999, MemoryUsage: 1 << 20}, true},
		{redisdb.ValueMeta{Type: "hash", Total: 9999, MemoryUsage: (1 << 20) - 1}, false},
		{redisdb.ValueMeta{Type: "hash", Total: -1}, false},
	} {
		if got := st.valueOverLimit(tc.meta); got != tc.want {
			t.Errorf("valueOverLimit(%+v) = %v, want %v", tc.meta, got, tc.want)
		}
	}
}

func TestInspectorMissingKeyState(t *testing.T) {
	mr := miniredis.RunT(t)
	st, _ := newTestState(t)
	tr := newTester(st)
	defer tr.Close()

	p := store.NewProfile("local")
	p.Addrs = []string{mr.Addr()}
	connectTestProfile(t, st, tr, p)

	st.OpenKeyRow(redisdb.KeyRow{Name: "vanished"})
	eventually(t, tr, func() bool {
		return st.inspectorMeta.Get().Missing && !st.inspectorLoading.Get()
	}, "missing key did not surface")
	if !tr.HasText("This key no longer exists.") {
		t.Fatalf("missing-key state missing: %v", tr.Texts())
	}
}

func TestInspectorFormatHelpers(t *testing.T) {
	for raw, want := range map[int64]string{
		512:     "512 B",
		2048:    "2.0 KB",
		5 << 20: "5.0 MB",
	} {
		if got := formatBytes(raw); got != want {
			t.Errorf("formatBytes(%d) = %q, want %q", raw, got, want)
		}
	}
	if got := formatCountdown(59); got != "59s" {
		t.Errorf("formatCountdown(59) = %q", got)
	}
	if got := formatCountdown(125); got != "2m05s" {
		t.Errorf("formatCountdown(125) = %q", got)
	}
	if got := hexdump([]byte("AB")); got == "" || !strings.Contains(got, "41 42") || !strings.Contains(got, "|AB|") {
		t.Errorf("hexdump = %q", got)
	}
}

// Deleting a collection's last element deletes the key server-side; the
// meta refresh notices and closes the inspector.
func TestInspectorLastFieldDeleteClosesInspector(t *testing.T) {
	mr := miniredis.RunT(t)
	mr.HSet("only", "f", "1")
	st, _ := newTestState(t)
	tr := newTester(st)
	defer tr.Close()

	p := store.NewProfile("local")
	p.Addrs = []string{mr.Addr()}
	connectTestProfile(t, st, tr, p)
	st.OpenKeyRow(redisdb.KeyRow{Name: "only", Type: "hash"})
	eventually(t, tr, func() bool {
		return st.inspectorKey.Get() == "only" && !st.inspectorLoading.Get()
	}, "inspector did not open")

	st.SelectInspectorEntry("f")
	st.DeleteSelectedHashField()
	eventually(t, tr, func() bool { return st.inspectorKey.Get() == "" },
		"inspector stayed open after the key vanished")
	if mr.Exists("only") {
		t.Fatal("empty hash survived on the server")
	}
}

// TestIntegrationInspectorDailyLoop is the milestone-3 bar (Tech_Design
// §13) against real Redis 8: find → read → edit a hash field → set TTL,
// without touching the console. Env-gated per ADR 0006.
func TestIntegrationInspectorDailyLoop(t *testing.T) {
	if os.Getenv("KEYLINE_INTEGRATION") != "1" {
		t.Skip("set KEYLINE_INTEGRATION=1 to run against real servers")
	}
	addr := os.Getenv("KEYLINE_REDIS_ADDR")
	if addr == "" {
		addr = "127.0.0.1:6379"
	}
	probe := redis.NewClient(&redis.Options{Addr: addr})
	defer func() { _ = probe.Close() }()
	ctx := context.Background()
	if err := probe.Ping(ctx).Err(); err != nil {
		t.Fatalf("redis not reachable: %v", err)
	}
	if err := probe.Do(ctx, "SELECT", "9").Err(); err != nil {
		t.Fatalf("select db 9: %v", err)
	}
	if err := probe.FlushDB(ctx).Err(); err != nil {
		t.Fatalf("flush: %v", err)
	}
	t.Cleanup(func() { _ = probe.FlushDB(context.Background()).Err() })

	if err := probe.HSet(ctx, "daily:hash", "host", "redis-1", "port", "6379").Err(); err != nil {
		t.Fatal(err)
	}
	if err := probe.Set(ctx, "daily:note", "hello", 0).Err(); err != nil {
		t.Fatal(err)
	}

	st, _ := newTestState(t)
	tr := newTester(st)
	defer tr.Close()

	p := store.NewProfile("daily")
	p.Addrs = []string{addr}
	p.DB = 9
	connectTestProfile(t, st, tr, p)

	// Find: the filter narrows the scan; the row shows up.
	st.SetBrowserFilter("daily:")
	eventually(t, tr, func() bool {
		rows := st.browserRows.Get()
		return len(rows) == 2
	}, "filter did not narrow to the daily keys")
	waitIdle(t, st, tr)

	// Read: open the hash, the meta and both fields land.
	st.OpenKeyRow(redisdb.KeyRow{Name: "daily:hash"})
	eventually(t, tr, func() bool {
		return st.inspectorType.Get() == "hash" && len(st.inspectorWin.Get().Hash) == 2
	}, "hash did not load")

	// Edit a hash field.
	st.SelectInspectorEntry("port")
	eventually(t, tr, func() bool { return st.editDraft.Get() == "6379" }, "draft did not fill")
	st.editDraft.Set("6400")
	st.SaveSelectedHashField()
	waitIdle(t, st, tr)
	if v := probe.HGet(ctx, "daily:hash", "port").Val(); v != "6400" {
		t.Fatalf("server field = %q, want 6400", v)
	}

	// Set TTL and see it land in the header meta.
	st.ttlDraft.Set("120")
	st.SetKeyTTL()
	waitIdle(t, st, tr)
	if ttl := probe.PTTL(ctx, "daily:hash").Val(); ttl <= 0 {
		t.Fatalf("server TTL = %v", ttl)
	}
	eventually(t, tr, func() bool {
		meta := st.inspectorMeta.Get()
		return meta.TTLKnown && meta.TTL > 0
	}, "meta did not show the TTL")

	// Read the string next: switching keys cancels and reloads.
	st.OpenKeyRow(redisdb.KeyRow{Name: "daily:note"})
	eventually(t, tr, func() bool {
		return st.inspectorType.Get() == "string" && st.inspectorWin.Get().String == "hello"
	}, "string did not load after switching keys")

	// Delete the open key from the inspector.
	waitIdle(t, st, tr)
	st.DeleteCurrentKey()
	eventually(t, tr, func() bool {
		return st.inspectorKey.Get() == "" && probe.Exists(ctx, "daily:note").Val() == 0
	}, "delete did not clear the key and the inspector")
}

// Switching or disconnecting the profile ends the inspector with the
// rest of the browser state (the pane belongs to the connection).
func TestInspectorClosesOnProfileSwitchAndDisconnect(t *testing.T) {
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
	st.OpenKeyRow(redisdb.KeyRow{Name: "k"})
	eventually(t, tr, func() bool { return st.inspectorKey.Get() == "k" }, "inspector did not open")

	// A second profile to switch to.
	mr2 := miniredis.RunT(t)
	p2 := store.NewProfile("other")
	p2.Addrs = []string{mr2.Addr()}
	st.doc.Upsert(p2)
	if err := st.refresh(); err != nil {
		t.Fatal(err)
	}
	tr.Frame()

	st.SelectProfile(p2.ID)
	eventually(t, tr, func() bool { return st.inspectorKey.Get() == "" },
		"inspector stayed open across the profile switch")

	// Reopen and disconnect the profile.
	st.SelectProfile(p.ID)
	eventually(t, tr, func() bool {
		return st.ConnState(p.ID).Status == redisdb.StatusConnected
	}, "profile did not reconnect")
	st.OpenKeyRow(redisdb.KeyRow{Name: "k"})
	eventually(t, tr, func() bool { return st.inspectorKey.Get() == "k" }, "inspector did not reopen")
	st.DisconnectProfile(p.ID)
	eventually(t, tr, func() bool { return st.inspectorKey.Get() == "" },
		"inspector stayed open after disconnect")
}
