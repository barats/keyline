package ui

// v0.3 feature tests: stream inspector/actions, the Tools overlay
// (slow log, pub/sub, memory scan, replica chip), RedisJSON editing,
// export/import and duplicate key. Model-driven with the tester pumping
// frames so off-thread results posted to the window context surface.

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	miniserver "github.com/alicebob/miniredis/v2/server"
	"github.com/barats/keyline/internal/redisdb"
	"github.com/barats/keyline/internal/store"
	"github.com/egoist/mygo/ui"
)

// --- streams ----------------------------------------------------------------

func TestStreamInspectorEntriesAndActions(t *testing.T) {
	mr := miniredis.RunT(t)
	for _, id := range []string{"1000-0", "2000-0", "3000-0"} {
		if _, err := mr.XAdd("events", id, []string{"kind", "v"}); err != nil {
			t.Fatal(err)
		}
	}
	st, _ := newTestState(t)
	tr := newTester(st)
	defer tr.Close()

	p := store.NewProfile("local")
	p.Addrs = []string{mr.Addr()}
	connectTestProfile(t, st, tr, p)

	st.OpenKeyRow(redisdb.KeyRow{Name: "events", Type: "stream"})
	eventually(t, tr, func() bool {
		return st.inspectorKey.Get() == "events" && !st.inspectorLoading.Get() &&
			len(st.streamWin.Get().Entries) == 3 && st.streamGroupsLoaded.Get()
	}, "stream inspector did not load")
	w := st.streamWin.Get()
	if w.Entries[0].ID != "3000-0" || w.Entries[2].ID != "1000-0" {
		t.Fatalf("stream entries = %+v, want newest first", w.Entries)
	}
	if !tr.HasText("Entries (newest first)") || !tr.HasText("Consumer groups") {
		t.Fatalf("stream view missing headings: %v", tr.Texts())
	}

	// Add an entry with field/value through the composer.
	st.streamAddField.Set("kind")
	st.streamAddValue.Set("fresh")
	st.StreamAddEntry()
	eventually(t, tr, func() bool {
		return len(st.streamWin.Get().Entries) == 4 && mr.Exists("events") &&
			!st.inspectorSaving.Get()
	}, "stream entry was not added")
	eventually(t, tr, func() bool {
		entries, _ := mr.Stream("events")
		return len(entries) == 4
	}, "stream entry did not reach the server")

	// Delete one entry behind the confirm gate.
	st.AskDeleteStreamEntry("1000-0")
	tr.Frame()
	if !st.confirmOpen.Get() {
		t.Fatal("deleting a stream entry did not ask for confirmation")
	}
	st.ConfirmChosen()
	eventually(t, tr, func() bool {
		entries, _ := mr.Stream("events")
		return len(entries) == 3 && !st.inspectorSaving.Get()
	}, "stream entry was not deleted")

	// Trim MAXLEN to 1 behind the destructive confirm, naming the rule.
	st.OpenStreamTrim()
	st.streamTrimMode.Set("MAXLEN")
	st.streamTrimThreshold.Set("1")
	st.ConfirmStreamTrim()
	tr.Frame()
	if !st.confirmOpen.Get() || !strings.Contains(st.confirmReq.Get().Message, "XTRIM MAXLEN 1") {
		t.Fatalf("trim confirm = %+v open=%v", st.confirmReq.Get(), st.confirmOpen.Get())
	}
	st.ConfirmChosen()
	eventually(t, tr, func() bool {
		entries, _ := mr.Stream("events")
		return len(entries) == 1 && !st.streamTrimOpen.Get() && !st.inspectorSaving.Get()
	}, "stream trim did not run")

	// Create a consumer group and inspect its (empty) pending view.
	st.OpenCreateStreamGroup()
	st.streamGroupName.Set("workers")
	st.streamGroupStart.Set("0")
	st.ConfirmCreateStreamGroup()
	eventually(t, tr, func() bool {
		groups, _ := st.sessionFor(p.ID).StreamGroups(context.Background(), "events")
		return len(groups) == 1 && len(st.streamGroups.Get()) == 1 &&
			st.streamGroups.Get()[0].Name == "workers"
	}, "stream group was not created")
	st.SelectStreamGroup("workers")
	eventually(t, tr, func() bool {
		return st.streamGroupSel.Get() == "workers" && !st.streamPendingLoading.Get()
	}, "group detail did not load")
	tr.Frame()
	if !tr.HasText("No pending entries.") || !tr.HasText("Group workers") {
		t.Fatalf("group detail missing pending empty state: %v", tr.Texts())
	}

	// Delete the group behind its confirm.
	st.AskDeleteStreamGroup("workers")
	tr.Frame()
	if !st.confirmOpen.Get() {
		t.Fatal("deleting a group did not ask for confirmation")
	}
	st.ConfirmChosen()
	eventually(t, tr, func() bool {
		groups, _ := st.sessionFor(p.ID).StreamGroups(context.Background(), "events")
		return len(groups) == 0 && len(st.streamGroups.Get()) == 0
	}, "stream group was not deleted")
}

func TestCreateKeyStreamType(t *testing.T) {
	mr := miniredis.RunT(t)
	st, _ := newTestState(t)
	tr := newTester(st)
	defer tr.Close()

	p := store.NewProfile("local")
	p.Addrs = []string{mr.Addr()}
	connectTestProfile(t, st, tr, p)

	st.OpenCreateKey()
	st.createName.Set("fresh:stream")
	st.createType.Set("stream")
	st.createA.Set("field")
	st.createB.Set("value")
	st.ConfirmCreateKey()
	eventually(t, tr, func() bool {
		return st.inspectorKey.Get() == "fresh:stream" && !st.createPanelOpen.Get()
	}, "stream create did not open the inspector")
	eventually(t, tr, func() bool {
		entries, err := mr.Stream("fresh:stream")
		return err == nil && len(entries) == 1
	}, "created stream missing from the server")

	// Stream with no starting field stays pending until the first XADD.
	st.OpenCreateKey()
	st.createName.Set("pending:stream")
	st.createType.Set("stream")
	st.createA.Set("")
	st.ConfirmCreateKey()
	tr.Frame()
	if !st.inspectorCreate.Get() || mr.Exists("pending:stream") {
		t.Fatalf("pending stream: create=%v exists=%v", st.inspectorCreate.Get(), mr.Exists("pending:stream"))
	}
	st.streamAddField.Set("f")
	st.streamAddValue.Set("v")
	st.StreamAddEntry()
	eventually(t, tr, func() bool {
		entries, err := mr.Stream("pending:stream")
		return err == nil && len(entries) == 1 && !st.inspectorCreate.Get()
	}, "first stream entry did not create the pending key")
}

// --- tools ------------------------------------------------------------------

func TestToolsSlowLogMemoryAndReplicaChip(t *testing.T) {
	mr := miniredis.RunT(t)
	if err := mr.Set("greeting", "hello"); err != nil {
		t.Fatal(err)
	}
	mr.HSet("profile", "a", "1", "b", "2")
	if _, err := mr.RPush("queue", "x", "y", "z"); err != nil {
		t.Fatal(err)
	}

	var repl atomic.Value
	repl.Store("role:master\r\nconnected_slaves:2\r\n")
	var resets atomic.Int64
	var configDenied atomic.Bool
	configDenied.Store(true)
	mr.Server().SetPreHook(func(p *miniserver.Peer, cmd string, args ...string) bool {
		switch strings.ToUpper(cmd) {
		case "INFO":
			if len(args) == 0 {
				return false
			}
			switch strings.ToLower(args[0]) {
			case "replication":
				p.WriteBulk(repl.Load().(string))
				return true
			case "memory":
				p.WriteBulk("used_memory:1048576\r\nmaxmemory:2097152\r\nmaxmemory_policy:allkeys-lru\r\nmem_fragmentation_ratio:1.25\r\n")
				return true
			}
		case "SLOWLOG":
			sub := ""
			if len(args) > 0 {
				sub = strings.ToUpper(args[0])
			}
			switch sub {
			case "GET":
				p.WriteRaw("*1\r\n*6\r\n:7\r\n:1700000000\r\n:1500\r\n*2\r\n$3\r\nGET\r\n$6\r\nsecret\r\n$14\r\n127.0.0.1:6379\r\n$3\r\napp\r\n")
			case "LEN":
				p.WriteInt(5)
			case "RESET":
				resets.Add(1)
				p.WriteOK()
			default:
				p.WriteError("ERR unknown slowlog subcommand")
			}
			return true
		case "CONFIG":
			if configDenied.Load() {
				p.WriteError("NOPERM this user has no permissions to run the 'config|get' command")
				return true
			}
		}
		return false
	})

	st, _ := newTestState(t)
	tr := newTester(st)
	defer tr.Close()

	p := store.NewProfile("local")
	p.Addrs = []string{mr.Addr()}
	connectTestProfile(t, st, tr, p)

	// Replica chip comes from INFO replication on connect.
	eventually(t, tr, func() bool {
		label, danger := st.ReplicaChip(p.ID)
		return label == "primary · 2 replicas" && !danger
	}, "primary replica chip did not load")
	if !tr.HasText("primary · 2 replicas") {
		t.Fatalf("replica chip not rendered: %v", tr.Texts())
	}

	// Open Tools with the context-header button.
	waitClickable(t, tr, "Tools")
	if err := tr.Click("Tools"); err != nil {
		t.Fatalf("open tools: %v", err)
	}
	eventually(t, tr, func() bool {
		return st.toolsOpen.Get() && !st.slowLoading.Get() && len(st.slowEntries.Get()) == 1 &&
			st.memoryInfo.Get().Available
	}, "tools slow log / memory summary did not load")
	if st.slowTotal.Get() != 5 {
		t.Fatalf("slow log total = %d, want 5", st.slowTotal.Get())
	}
	if st.slowConfig.Get().Available {
		t.Fatalf("denied CONFIG surfaced values: %+v", st.slowConfig.Get())
	}
	if got := strings.Join(st.slowEntries.Get()[0].Args, " "); got != "GET secret" {
		t.Fatalf("slow log args = %q", got)
	}
	tr.Frame()
	if !tr.HasText("Recent slow commands (newest first)") || !tr.HasText("sensitive values") {
		t.Fatalf("slow log tab text missing: %v", tr.Texts())
	}
	if tr.HasText("slowlog-log-slower-than") {
		t.Fatalf("denied CONFIG still rendered: %v", tr.Texts())
	}

	// Reset the slow log behind a confirm and reload.
	st.ToolsAskResetSlowLog()
	tr.Frame()
	if !st.confirmOpen.Get() || st.confirmReq.Get().Title != "Reset slow log?" {
		t.Fatalf("slow log reset did not confirm: %+v", st.confirmReq.Get())
	}
	st.ConfirmChosen()
	eventually(t, tr, func() bool {
		return resets.Load() == 1 && !st.slowLoading.Get() && len(st.slowEntries.Get()) == 1
	}, "slow log reset did not complete")

	// Memory tab: summary + explicit scan only.
	st.SelectToolsTab(toolsTabMemory)
	eventually(t, tr, func() bool {
		info := st.memoryInfo.Get()
		return info.Available && info.UsedMemory == 1048576 && info.MaxMemory == 2097152 &&
			info.MaxMemoryPolicy == "allkeys-lru"
	}, "memory summary did not load")
	if st.memoryScanResult.Get().Keys != nil || st.memoryScanning.Get() {
		t.Fatal("memory scan ran without an explicit request")
	}
	tr.Frame()
	if !tr.HasText("Server memory") || !tr.HasText("Scan DB 0") {
		t.Fatalf("memory tab text missing: %v", tr.Texts())
	}

	// Starting then cancelling discards results and explains the cancel.
	st.ToolsStartMemoryScan()
	if !st.memoryScanning.Get() {
		t.Fatal("scan did not start")
	}
	st.ToolsCancelMemoryScan()
	if st.memoryScanning.Get() || !strings.Contains(st.memoryScanErr.Get(), "cancelled") {
		t.Fatalf("scan cancel: scanning=%v err=%q", st.memoryScanning.Get(), st.memoryScanErr.Get())
	}

	// Run the scan to completion (3 keys, all collections counted).
	st.ToolsStartMemoryScan()
	eventually(t, tr, func() bool {
		res := st.memoryScanResult.Get()
		return !st.memoryScanning.Get() && len(res.Keys) == 3 && len(res.Collections) == 3
	}, "memory scan did not complete")
	res := st.memoryScanResult.Get()
	for i := 1; i < len(res.Keys); i++ {
		if res.Keys[i-1].Bytes < res.Keys[i].Bytes {
			t.Fatalf("memory keys not sorted descending: %+v", res.Keys)
		}
	}
	if res.Keys[0].Bytes <= 0 || res.MemoryUnsupported {
		t.Fatalf("memory scan result = %+v", res)
	}
	eventually(t, tr, func() bool {
		return tr.HasText("Top keys by memory") && tr.HasText("Largest collections by element count")
	}, "memory results not rendered")

	// Opening a result closes Tools and opens the key in the inspector.
	st.ToolsOpenKey("greeting", "string")
	eventually(t, tr, func() bool {
		return !st.toolsOpen.Get() && st.inspectorKey.Get() == "greeting" &&
			!st.inspectorLoading.Get()
	}, "Tools open-key did not open the inspector")

	// Replica link down turns the chip into a danger replica chip on refresh.
	repl.Store("role:replica\r\nmaster_host:10.0.0.5\r\nmaster_port:6380\r\nmaster_link_status:down\r\n")
	st.BrowserRefresh()
	eventually(t, tr, func() bool {
		label, danger := st.ReplicaChip(p.ID)
		return label == "replica · 10.0.0.5:6380" && danger
	}, "replica chip did not update on refresh")
	eventually(t, tr, func() bool { return tr.HasText("replica · 10.0.0.5:6380") },
		"danger replica chip not rendered")

	st.DisconnectProfile(p.ID)
	tr.Frame()
	if label, _ := st.ReplicaChip(p.ID); label != "" {
		t.Fatalf("replica chip survived disconnect: %q", label)
	}
}

func TestToolsPubSubSubscribePublishAndCleanup(t *testing.T) {
	mr := miniredis.RunT(t)
	st, _ := newTestState(t)
	tr := newTester(st)
	defer tr.Close()

	p := store.NewProfile("local")
	p.Addrs = []string{mr.Addr()}
	connectTestProfile(t, st, tr, p)
	eventually(t, tr, func() bool { return st.browserRows.Get() != nil },
		"browser did not start")

	st.OpenToolsTo(toolsTabPubSub)
	eventually(t, tr, func() bool { return st.toolsOpen.Get() && st.toolsTab.Get() == toolsTabPubSub },
		"pubsub tab did not open")
	tr.Frame()
	if !tr.HasText("Subscribe to a channel or pattern") {
		t.Fatalf("pubsub empty state missing: %v", tr.Texts())
	}

	// Empty target is rejected inline.
	st.ToolsSubscribe()
	tr.Frame()
	if !strings.Contains(st.pubErr.Get(), "Enter a channel") {
		t.Fatalf("empty target error = %q", st.pubErr.Get())
	}

	st.pubTarget.Set("news")
	st.ToolsSubscribe()
	eventually(t, tr, func() bool { return st.pubSubscribed.Get() },
		"subscriber did not subscribe")

	st.pubPublishCh.Set("news")
	st.pubPublishBody.Set("hello")
	st.ToolsPublish()
	eventually(t, tr, func() bool {
		msgs := st.pubMessages.Get()
		return len(msgs) == 1 && msgs[0].Payload == "hello" && msgs[0].Channel == "news" &&
			msgs[0].Kind == "message"
	}, "published message did not reach the ring buffer")
	eventually(t, tr, func() bool {
		return strings.Contains(st.pubPublishStatus.Get(), "Delivered to 1 subscriber")
	}, "publish status missing")
	tr.Frame()
	if !tr.HasText("hello") || !tr.HasText("1 message") {
		t.Fatalf("pubsub message view missing: %v", tr.Texts())
	}

	// Expand shows the full payload.
	if err := tr.Click("Expand"); err != nil {
		t.Fatalf("expand message: %v", err)
	}
	eventually(t, tr, func() bool { return tr.HasText("Collapse") },
		"expanded row lost Collapse control")
	// Clear empties the in-memory ring but keeps the subscription live.
	st.ToolsClearPubSub()
	tr.Frame()
	if len(st.pubMessages.Get()) != 0 || !st.pubSubscribed.Get() {
		t.Fatalf("clear: msgs=%d subscribed=%v", len(st.pubMessages.Get()), st.pubSubscribed.Get())
	}

	// Publish more than the 500-message ring; oldest are dropped and counted.
	for i := 0; i < 505; i++ {
		st.pubPublishCh.Set("news")
		st.pubPublishBody.Set("m")
		st.ToolsPublish()
	}
	eventually(t, tr, func() bool {
		return len(st.pubMessages.Get()) == pubRingSize && st.pubDropped.Get() >= 5
	}, "pubsub ring did not cap at 500 with dropped count")
	tr.Frame()
	if !tr.HasText("500 messages") || !tr.HasText("dropped") {
		t.Fatalf("ring cap view missing dropped label: %v", tr.Texts())
	}

	// Unsubscribe stops the subscriber; no auto-reconnect on close.
	st.ToolsStopPubSub()
	if st.pubSubscribed.Get() {
		t.Fatal("subscriber still marked subscribed after stop")
	}
	st.ToolsSubscribe()
	eventually(t, tr, func() bool { return st.pubSubscribed.Get() },
		"resubscribe failed")
	st.CloseTools()
	tr.Frame()
	if st.toolsOpen.Get() || st.pubSubscribed.Get() {
		t.Fatalf("close tools left state: open=%v subscribed=%v", st.toolsOpen.Get(), st.pubSubscribed.Get())
	}
	if len(st.pubMessages.Get()) != 0 {
		t.Fatalf("messages survived close: %d", len(st.pubMessages.Get()))
	}
}

// --- JSON -------------------------------------------------------------------

func TestJSONInspectorSaveTTLAndCreateGate(t *testing.T) {
	mr := miniredis.RunT(t)
	if err := mr.Set("doc", `{"a":1}`); err != nil {
		t.Fatal(err)
	}
	mr.SetTTL("doc", 5*time.Minute)

	var jsonGet, jsonSet atomic.Int64
	var savedArgs atomic.Value
	mr.Server().SetPreHook(func(p *miniserver.Peer, cmd string, args ...string) bool {
		switch strings.ToUpper(cmd) {
		case "COMMAND":
			// Advertise JSON.GET so the capability probe succeeds.
			p.WriteRaw("*1\r\n*2\r\n$4\r\njson\r\n*1\r\n+readonly\r\n")
			return true
		case "MODULE":
			p.WriteRaw("*0\r\n")
			return true
		case "TYPE":
			if len(args) == 1 && args[0] == "doc" {
				p.WriteInline("ReJSON-RL")
				return true
			}
		case "JSON.GET":
			jsonGet.Add(1)
			p.WriteBulk(`{"a":1}`)
			return true
		case "JSON.SET":
			jsonSet.Add(1)
			savedArgs.Store(strings.Join(args, "|"))
			p.WriteOK()
			return true
		}
		return false
	})

	st, _ := newTestState(t)
	tr := newTester(st)
	defer tr.Close()

	p := store.NewProfile("local")
	p.Addrs = []string{mr.Addr()}
	connectTestProfile(t, st, tr, p)
	eventually(t, tr, func() bool { return st.JSONAvailableFor(p.ID) },
		"RedisJSON capability was not cached on connect")

	if opts := st.createTypeOptions(); len(opts) == 0 || opts[len(opts)-1] != "json" {
		t.Fatalf("create types with JSON available = %v, want trailing json", opts)
	}

	st.OpenKeyRow(redisdb.KeyRow{Name: "doc", Type: "json"})
	eventually(t, tr, func() bool {
		return st.inspectorKey.Get() == "doc" && !st.inspectorLoading.Get() &&
			st.inspectorWin.Get().String == `{"a":1}` && st.inspectorType.Get() == "json"
	}, "JSON inspector did not load")
	if jsonGet.Load() == 0 || st.stringEditor == nil {
		t.Fatalf("JSON.GET calls=%d editor=%v", jsonGet.Load(), st.stringEditor != nil)
	}
	tr.Frame()
	if !tr.HasText("doc") || !tr.HasText("json") {
		t.Fatalf("JSON header/pill missing: %v", tr.Texts())
	}

	// Invalid JSON is rejected before JSON.SET.
	st.stringEditor.Buffer.Set("{not json")
	st.SaveJSONValue()
	tr.Frame()
	if !strings.Contains(st.stringNote.Get(), "not valid JSON") || jsonSet.Load() != 0 {
		t.Fatalf("invalid JSON: note=%q setCalls=%d", st.stringNote.Get(), jsonSet.Load())
	}

	// Valid root save writes JSON.SET key $ value and marks saved.
	st.stringEditor.Buffer.Set(`{"a":2,"b":true}`)
	st.SaveJSONValue()
	eventually(t, tr, func() bool {
		return jsonSet.Load() == 1 && st.stringNote.Get() == "Saved" && !st.inspectorSaving.Get()
	}, "JSON save did not complete")
	if got := savedArgs.Load().(string); got != `doc|$|{"a":2,"b":true}` {
		t.Fatalf("JSON.SET args = %q", got)
	}
	if got := st.inspectorWin.Get().String; got != `{"a":2,"b":true}` {
		t.Fatalf("inspector window after save = %q", got)
	}
	if ttl := mr.TTL("doc"); ttl <= 0 {
		t.Fatalf("TTL after JSON save = %v, want kept", ttl)
	}

	// Tree view renders the saved root and hides the raw Save button.
	st.stringJSON.Set("tree")
	tr.Frame()
	for _, want := range []string{"a", "b", "true"} {
		if !tr.HasText(want) {
			t.Fatalf("JSON tree missing %q: %v", want, tr.Texts())
		}
	}

	// Creating a JSON key from the create panel uses default {} and JSON.SET.
	st.OpenCreateKey()
	st.createName.Set("newdoc")
	st.createType.Set("json")
	st.createA.Set("")
	st.ConfirmCreateKey()
	eventually(t, tr, func() bool {
		return st.inspectorKey.Get() == "newdoc" && !st.createPanelOpen.Get()
	}, "JSON create did not open inspector")
	eventually(t, tr, func() bool {
		return jsonSet.Load() == 2 && strings.HasPrefix(savedArgs.Load().(string), "newdoc|$|")
	}, "JSON create did not JSON.SET the default value")
}

func TestJSONAbsentHidesTypeAndRejectsCreate(t *testing.T) {
	mr := miniredis.RunT(t)
	st, _ := newTestState(t)
	tr := newTester(st)
	defer tr.Close()

	p := store.NewProfile("local")
	p.Addrs = []string{mr.Addr()}
	connectTestProfile(t, st, tr, p)

	if st.JSONAvailableFor(p.ID) {
		t.Fatal("JSON reported available on plain miniredis")
	}
	for _, opt := range st.createTypeOptions() {
		if opt == "json" {
			t.Fatalf("json offered without RedisJSON: %v", st.createTypeOptions())
		}
	}
	st.OpenCreateKey()
	st.createName.Set("nope")
	st.createType.Set("json")
	st.createA.Set("{}")
	st.ConfirmCreateKey()
	tr.Frame()
	if !strings.Contains(st.createErr.Get(), "RedisJSON is not available") {
		t.Fatalf("json create error = %q", st.createErr.Get())
	}
	if mr.Exists("nope") {
		t.Fatal("JSON key created without module")
	}
}

// --- export / import --------------------------------------------------------

func TestExportInspectorAndBulkSelectionFiles(t *testing.T) {
	mr := miniredis.RunT(t)
	if err := mr.Set("alpha", "hello"); err != nil {
		t.Fatal(err)
	}
	mr.HSet("beta", "b", "2", "a", "1")
	if _, err := mr.RPush("gamma", "x", "y"); err != nil {
		t.Fatal(err)
	}

	st, _ := newTestState(t)
	tr := newTester(st)
	defer tr.Close()

	p := store.NewProfile("local")
	p.Addrs = []string{mr.Addr()}
	connectTestProfile(t, st, tr, p)
	eventually(t, tr, func() bool { return len(st.browserRows.Get()) == 3 },
		"rows did not load")

	// Inspector Export button writes keyline-export v1 atomically at 0600.
	out := filepath.Join(t.TempDir(), "export.json")
	st.pickSavePath = func(defaultName string) (string, bool) {
		if defaultName == "" {
			t.Errorf("save dialog default name empty")
		}
		return out, true
	}
	st.OpenKeyRow(redisdb.KeyRow{Name: "alpha", Type: "string"})
	eventually(t, tr, func() bool {
		return st.inspectorKey.Get() == "alpha" && !st.inspectorLoading.Get()
	}, "inspector did not load alpha")
	waitClickable(t, tr, "Export")
	if err := tr.Click("Export"); err != nil {
		// The bulk bar shares the label only while selecting; inspector Export is unique here.
		t.Fatalf("click inspector Export: %v", err)
	}
	eventually(t, tr, func() bool {
		_, err := os.Stat(out)
		return err == nil && !st.exportBusy.Get()
	}, "inspector export did not write the file")
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := redisdb.ParseExportDocument(data)
	if err != nil {
		t.Fatalf("export file invalid: %v", err)
	}
	if doc.Format != redisdb.ExportFormat || doc.Version != redisdb.ExportVersion || len(doc.Keys) != 1 || doc.Keys[0].Key != "alpha" {
		t.Fatalf("export doc = %+v", doc)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(out)
		if err != nil {
			t.Fatal(err)
		}
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Fatalf("export perms = %o, want 600", perm)
		}
	}

	// Bulk bar Export writes the sorted multi-selection.
	st.CloseInspector()
	tr.Frame()
	tr.HoldModifiers(ui.Cmd)
	if err := tr.Click("gamma"); err != nil {
		t.Fatalf("select gamma: %v", err)
	}
	if err := tr.Click("beta"); err != nil {
		t.Fatalf("select beta: %v", err)
	}
	tr.HoldModifiers(0)
	tr.Frame()
	if st.browserSel.Len() != 2 {
		t.Fatalf("selection = %d, want 2", st.browserSel.Len())
	}
	out2 := filepath.Join(t.TempDir(), "bulk.json")
	st.pickSavePath = func(string) (string, bool) { return out2, true }
	waitClickable(t, tr, "Export")
	if err := tr.Click("Export"); err != nil {
		t.Fatalf("click bulk Export: %v", err)
	}
	eventually(t, tr, func() bool {
		_, err := os.Stat(out2)
		return err == nil && !st.exportBusy.Get()
	}, "bulk export did not write the file")
	data, err = os.ReadFile(out2)
	if err != nil {
		t.Fatal(err)
	}
	doc, err = redisdb.ParseExportDocument(data)
	if err != nil {
		t.Fatalf("bulk export invalid: %v", err)
	}
	if len(doc.Keys) != 2 || doc.Keys[0].Key != "beta" || doc.Keys[1].Key != "gamma" {
		t.Fatalf("bulk export keys = %+v, want sorted beta, gamma", doc.Keys)
	}
	var hashVal []struct {
		Field string `json:"field"`
		Value string `json:"value"`
	}
	if err := json.Unmarshal(doc.Keys[0].Value, &hashVal); err != nil {
		t.Fatalf("hash export value not valid JSON: %v (%s)", err, doc.Keys[0].Value)
	}
	if len(hashVal) != 2 || hashVal[0].Field != "a" || hashVal[1].Field != "b" {
		t.Fatalf("hash export fields = %+v, want sorted a, b", hashVal)
	}
}

func TestExportLargeValueGuardAndCancel(t *testing.T) {
	mr := miniredis.RunT(t)
	if err := mr.Set("big", strings.Repeat("x", 64)); err != nil {
		t.Fatal(err)
	}
	st, _ := newTestState(t)
	tr := newTester(st)
	defer tr.Close()

	p := store.NewProfile("local")
	p.Addrs = []string{mr.Addr()}
	connectTestProfile(t, st, tr, p)
	st.settings.LargeValueBytes = 8

	out := filepath.Join(t.TempDir(), "guarded.json")
	st.pickSavePath = func(string) (string, bool) { return out, true }
	st.exportKeys([]string{"big"})
	eventually(t, tr, func() bool { return st.confirmOpen.Get() },
		"large export did not ask for confirmation")
	if st.confirmReq.Get().Title != "Export large values?" {
		t.Fatalf("large export confirm = %+v", st.confirmReq.Get())
	}
	if _, err := os.Stat(out); err == nil {
		t.Fatal("export wrote the file before confirmation")
	}
	st.ConfirmChosen()
	eventually(t, tr, func() bool {
		_, err := os.Stat(out)
		return err == nil && !st.exportBusy.Get()
	}, "confirmed large export did not write")

	// Dialog cancel writes nothing and clears the busy flag.
	cancelled := filepath.Join(t.TempDir(), "cancelled.json")
	st.pickSavePath = func(string) (string, bool) { return "", false }
	st.exportKeys([]string{"big"})
	eventually(t, tr, func() bool { return !st.exportBusy.Get() },
		"cancelled export left busy set")
	if _, err := os.Stat(cancelled); err == nil {
		t.Fatal("cancelled export wrote a file")
	}
}

func TestImportPreviewSkipOverwriteAndInvalid(t *testing.T) {
	mr := miniredis.RunT(t)
	if err := mr.Set("collide", "old"); err != nil {
		t.Fatal(err)
	}
	st, _ := newTestState(t)
	tr := newTester(st)
	defer tr.Close()

	p := store.NewProfile("local")
	p.Addrs = []string{mr.Addr()}
	connectTestProfile(t, st, tr, p)

	dir := t.TempDir()
	importPath := filepath.Join(dir, "in.json")
	doc := `{"format":"keyline-export","version":1,"keys":[
		{"key":"fresh","type":"string","ttl_ms":60000,"value":"hello"},
		{"key":"collide","type":"string","value":"new"},
		{"key":"h","type":"hash","value":[{"field":"a","value":"1"}]}
	]}`
	if err := os.WriteFile(importPath, []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}
	st.pickOpenPath = func() (string, bool) { return importPath, true }
	st.OpenImport()
	eventually(t, tr, func() bool {
		return st.importOpen.Get() && !st.importBusy.Get() && len(st.importPlan.Get()) == 3
	}, "import preview did not open")
	plan := st.importPlan.Get()
	if plan[0].Key != "fresh" || plan[0].Exists || !plan[1].Exists || plan[2].Key != "h" {
		t.Fatalf("import plan = %+v", plan)
	}
	tr.Frame()
	if !tr.HasText("Import keys") || !tr.HasText("already exist") || !tr.HasText("exists") {
		t.Fatalf("import preview text missing: %v", tr.Texts())
	}
	if mr.Exists("fresh") {
		t.Fatal("preview wrote keys before confirm")
	}

	// Default import skips existing keys.
	st.ConfirmImport()
	eventually(t, tr, func() bool {
		res := st.importResult.Get()
		return st.importDone.Get() && res.Imported == 2 && res.Skipped == 1 && res.Failed == 0
	}, "skip import did not finish")
	if got, _ := mr.Get("collide"); got != "old" {
		t.Fatalf("existing key changed without overwrite: %q", got)
	}
	if got, _ := mr.Get("fresh"); got != "hello" {
		t.Fatalf("fresh key = %q, want hello", got)
	}
	if ttl := mr.TTL("fresh"); ttl <= 0 || ttl > time.Minute {
		t.Fatalf("fresh TTL = %v, want ~60s", ttl)
	}
	tr.Frame()
	if !tr.HasText("Imported 2 · Skipped 1 · Failed 0") {
		t.Fatalf("import summary missing: %v", tr.Texts())
	}
	st.CancelImport()
	tr.Frame()
	if st.importOpen.Get() {
		t.Fatal("import sheet stayed open after Done")
	}

	// Re-open, enable overwrite: confirmation must name the collision
	// count (only collide exists now), not the total key count.
	mr.Del("fresh")
	mr.Del("h")
	st.OpenImport()
	eventually(t, tr, func() bool {
		return st.importOpen.Get() && !st.importBusy.Get() && len(st.importPlan.Get()) == 3
	}, "second import preview did not open")
	st.importOverwrite.Set(true)
	st.ConfirmImport()
	tr.Frame()
	if !st.confirmOpen.Get() || st.confirmReq.Get().Title != "Overwrite existing keys?" {
		t.Fatalf("overwrite confirm = %+v open=%v", st.confirmReq.Get(), st.confirmOpen.Get())
	}
	if msg := st.confirmReq.Get().Message; !strings.Contains(msg, "1 existing key") {
		t.Fatalf("overwrite confirm message = %q, want collision count", msg)
	}
	if got, _ := mr.Get("collide"); got != "old" {
		t.Fatal("overwrite ran before confirmation")
	}
	st.ConfirmChosen()
	eventually(t, tr, func() bool {
		res := st.importResult.Get()
		return st.importDone.Get() && res.Imported == 3 && res.Skipped == 0 && res.Failed == 0
	}, "overwrite import did not finish")
	if got, _ := mr.Get("collide"); got != "new" {
		t.Fatalf("overwrite collide = %q, want new", got)
	}
	st.CancelImport()
	tr.Frame()

	// Invalid file: inline error, preview never reaches apply, no writes.
	badPath := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(badPath, []byte(`{"format":"keyline-export","version":1,"keys":[{"key":"ghost","type":"string","value":"x"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	st.pickOpenPath = func() (string, bool) { return badPath, true }
	st.OpenImport()
	eventually(t, tr, func() bool {
		return st.importOpen.Get() && !st.importBusy.Get() && st.importErr.Get() != ""
	}, "invalid import did not surface its error")
	if mr.Exists("ghost") {
		t.Fatal("invalid import wrote a key")
	}
	tr.Frame()
	if !tr.HasText("This file cannot be imported") || !tr.HasText("No keys were written.") {
		t.Fatalf("invalid import view missing: %v", tr.Texts())
	}
	st.CancelImport()
	tr.Frame()
	if st.importOpen.Get() {
		t.Fatal("invalid import sheet stayed open")
	}
}

func TestImportJSONAbsentAndUnsupportedTypesFailPerKey(t *testing.T) {
	mr := miniredis.RunT(t)
	st, _ := newTestState(t)
	tr := newTester(st)
	defer tr.Close()

	p := store.NewProfile("local")
	p.Addrs = []string{mr.Addr()}
	connectTestProfile(t, st, tr, p)

	path := filepath.Join(t.TempDir(), "types.json")
	doc := `{"format":"keyline-export","version":1,"keys":[
		{"key":"doc","type":"json","value":{"a":1}},
		{"key":"future","type":"futuretype","value":42},
		{"key":"ok","type":"string","value":"yes"}
	]}`
	if err := os.WriteFile(path, []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}
	st.pickOpenPath = func() (string, bool) { return path, true }
	st.OpenImport()
	eventually(t, tr, func() bool {
		return st.importOpen.Get() && !st.importBusy.Get() && len(st.importPlan.Get()) == 3
	}, "import preview did not open")
	st.ConfirmImport()
	eventually(t, tr, func() bool {
		res := st.importResult.Get()
		return st.importDone.Get() && res.Imported == 1 && res.Failed == 2
	}, "mixed import did not finish")
	res := st.importResult.Get()
	reasons := map[string]string{}
	for _, it := range res.Items {
		reasons[it.Key] = it.Status + ":" + it.Reason
	}
	if !strings.Contains(reasons["doc"], "failed:") || !strings.Contains(reasons["doc"], "RedisJSON") {
		t.Fatalf("json import reason = %q", reasons["doc"])
	}
	if !strings.Contains(reasons["future"], "failed:") || !strings.Contains(reasons["future"], "not supported") {
		t.Fatalf("future type reason = %q", reasons["future"])
	}
	if got, _ := mr.Get("ok"); got != "yes" {
		t.Fatalf("supported key = %q, want yes", got)
	}
	tr.Frame()
	if !tr.HasText("Imported 1 · Skipped 0 · Failed 2") {
		t.Fatalf("mixed summary missing: %v", tr.Texts())
	}
}

// --- duplicate --------------------------------------------------------------

func TestDuplicateKeyPromptCopyAndErrors(t *testing.T) {
	mr := miniredis.RunT(t)
	if err := mr.Set("orig", "value"); err != nil {
		t.Fatal(err)
	}
	mr.SetTTL("orig", time.Minute)
	st, _ := newTestState(t)
	tr := newTester(st)
	defer tr.Close()

	p := store.NewProfile("local")
	p.Addrs = []string{mr.Addr()}
	connectTestProfile(t, st, tr, p)
	st.OpenKeyRow(redisdb.KeyRow{Name: "orig", Type: "string"})
	eventually(t, tr, func() bool {
		return st.inspectorKey.Get() == "orig" && !st.inspectorLoading.Get()
	}, "inspector did not open orig")

	// Prompt is prefilled with <key>-copy.
	waitClickable(t, tr, "Duplicate…")
	if err := tr.Click("Duplicate…"); err != nil {
		t.Fatalf("open duplicate: %v", err)
	}
	tr.Frame()
	if !st.duplicateOpen.Get() || st.duplicateDraft.Get() != "orig-copy" {
		t.Fatalf("duplicate prompt: open=%v draft=%q", st.duplicateOpen.Get(), st.duplicateDraft.Get())
	}
	if !tr.HasText("Duplicate key") {
		t.Fatalf("duplicate dialog not rendered: %v", tr.Texts())
	}
	st.ConfirmDuplicate()
	eventually(t, tr, func() bool {
		v, err := mr.Get("orig-copy")
		return err == nil && v == "value" && !st.duplicateOpen.Get() &&
			st.inspectorKey.Get() == "orig-copy" && !st.inspectorLoading.Get() && !st.duplicateBusy.Get()
	}, "duplicate did not copy and open the target")
	if ttl := mr.TTL("orig-copy"); ttl <= 0 || ttl > time.Minute {
		t.Fatalf("copy TTL = %v, want preserved near a minute", ttl)
	}

	// Collision is refused inline without touching the target.
	st.OpenDuplicateKey()
	st.duplicateDraft.Set("orig")
	st.ConfirmDuplicate()
	eventually(t, tr, func() bool { return st.duplicateErr.Get() != "" && !st.duplicateBusy.Get() },
		"collision error did not surface")
	if !strings.Contains(st.duplicateErr.Get(), "already exists") {
		t.Fatalf("collision error = %q", st.duplicateErr.Get())
	}
	if got, _ := mr.Get("orig"); got != "value" {
		t.Fatalf("collision changed orig to %q", got)
	}
	st.duplicateDraft.Set("orig-copy")
	st.ConfirmDuplicate()
	eventually(t, tr, func() bool {
		return strings.Contains(st.duplicateErr.Get(), "must differ") && !st.duplicateBusy.Get()
	}, "same-name error did not surface")
	st.CancelDuplicate()
	tr.Frame()

	// Servers without COPY get a clear unsupported error.
	mr.Server().SetPreHook(func(p *miniserver.Peer, cmd string, args ...string) bool {
		if strings.EqualFold(cmd, "COPY") {
			p.WriteError("ERR unknown command 'COPY'")
			return true
		}
		return false
	})
	st.OpenDuplicateKey()
	st.duplicateDraft.Set("copy-fail")
	st.ConfirmDuplicate()
	eventually(t, tr, func() bool {
		return strings.Contains(st.duplicateErr.Get(), "does not support COPY") && !st.duplicateBusy.Get()
	}, "unsupported COPY error did not surface")
	if mr.Exists("copy-fail") {
		t.Fatal("failed duplicate still created a key")
	}
	// Esc closes the duplicate prompt.
	tr.Key(0, ui.KeyEscape)
	tr.Frame()
	if st.duplicateOpen.Get() {
		t.Fatal("Esc did not close the duplicate prompt")
	}
}
