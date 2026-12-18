package redisdb

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	miniserver "github.com/alicebob/miniredis/v2/server"
)

func TestHasJSONProbeAndDisplayType(t *testing.T) {
	// Absent module: probe caches the absence and types pass through.
	s, mr := newTestSession(t)
	ctx := context.Background()
	var commandCalls, moduleCalls atomic.Int64
	mr.Server().SetPreHook(func(p *miniserver.Peer, cmd string, args ...string) bool {
		switch strings.ToUpper(cmd) {
		case "COMMAND":
			commandCalls.Add(1)
			p.WriteNull()
			return true
		case "MODULE":
			moduleCalls.Add(1)
			p.WriteRaw("*0\r\n")
			return true
		}
		return false
	})
	if s.JSONAvailable() {
		t.Fatal("JSONAvailable before probe should be false")
	}
	if s.HasJSON(ctx) {
		t.Fatal("HasJSON = true with no module")
	}
	if commandCalls.Load() != 1 || moduleCalls.Load() != 1 {
		t.Fatalf("probe calls command=%d module=%d, want 1/1", commandCalls.Load(), moduleCalls.Load())
	}
	// Cached: a second probe makes no calls.
	if s.HasJSON(ctx) {
		t.Fatal("second HasJSON = true")
	}
	if commandCalls.Load() != 1 || moduleCalls.Load() != 1 {
		t.Fatalf("cached probe made extra calls: command=%d module=%d", commandCalls.Load(), moduleCalls.Load())
	}
	if s.JSONAvailable() {
		t.Fatal("JSONAvailable after absent probe = true")
	}
	if got := s.DisplayType("ReJSON-RL"); got != "ReJSON-RL" {
		t.Fatalf("absent DisplayType(ReJSON-RL) = %q", got)
	}
	if got := s.DisplayType("json"); got != "json" {
		t.Fatalf("absent DisplayType(json) = %q", got)
	}
	if got := s.DisplayType("string"); got != "string" {
		t.Fatalf("DisplayType(string) = %q", got)
	}

	// MODULE LIST fallback recognizes ReJSON.
	moduleHook := func(p *miniserver.Peer, cmd string, args ...string) bool {
		switch strings.ToUpper(cmd) {
		case "COMMAND":
			p.WriteNull()
			return true
		case "MODULE":
			p.WriteRaw("*1\r\n*4\r\n$4\r\nname\r\n$9\r\nReJSON-RL\r\n$3\r\nver\r\n$5\r\n2.6.0\r\n")
			return true
		}
		return false
	}
	s2, mr2 := newTestSession(t)
	mr2.Server().SetPreHook(moduleHook)
	if !s2.HasJSON(ctx) || !s2.JSONAvailable() {
		t.Fatal("MODULE LIST fallback did not detect ReJSON")
	}
	if got := s2.DisplayType("ReJSON-RL"); got != "json" {
		t.Fatalf("available DisplayType(ReJSON-RL) = %q, want json", got)
	}
	if got := s2.DisplayType("json"); got != "json" {
		t.Fatalf("available DisplayType(json) = %q, want json", got)
	}

	// COMMAND INFO JSON.GET present wins without MODULE LIST.
	commandCalls.Store(0)
	moduleCalls.Store(0)
	commandHook := func(p *miniserver.Peer, cmd string, args ...string) bool {
		switch strings.ToUpper(cmd) {
		case "COMMAND":
			commandCalls.Add(1)
			p.WriteRaw("*1\r\n*2\r\n$4\r\njson\r\n*1\r\n+readonly\r\n")
			return true
		case "MODULE":
			moduleCalls.Add(1)
			p.WriteRaw("*0\r\n")
			return true
		}
		return false
	}
	s3, mr3 := newTestSession(t)
	mr3.Server().SetPreHook(commandHook)
	if !s3.HasJSON(ctx) {
		t.Fatal("COMMAND INFO detection failed")
	}
	if moduleCalls.Load() != 0 {
		t.Fatalf("module fallback called %d times after COMMAND INFO hit", moduleCalls.Load())
	}
}

func TestLoadJSONAndSaveJSON(t *testing.T) {
	s, mr := newTestSession(t)
	ctx := context.Background()
	var savedArgs []string
	var setCalls atomic.Int64
	mr.Server().SetPreHook(func(p *miniserver.Peer, cmd string, args ...string) bool {
		switch strings.ToUpper(cmd) {
		case "JSON.GET":
			p.WriteBulk(`{"a":1}`)
			return true
		case "JSON.SET":
			setCalls.Add(1)
			savedArgs = append([]string(nil), args...)
			p.WriteOK()
			return true
		case "COMMAND":
			p.WriteRaw("*1\r\n*2\r\n$4\r\njson\r\n*1\r\n+readonly\r\n")
			return true
		case "MODULE":
			p.WriteRaw("*0\r\n")
			return true
		}
		return false
	})
	val, err := s.LoadJSON(ctx, "doc")
	if err != nil || val != `{"a":1}` {
		t.Fatalf("LoadJSON = %q, %v", val, err)
	}
	if err := s.SaveJSON(ctx, "doc", "{not json"); err == nil {
		t.Fatal("SaveJSON accepted invalid JSON")
	}
	if setCalls.Load() != 0 {
		t.Fatal("invalid JSON should not reach JSON.SET")
	}
	if err := s.SaveJSON(ctx, "doc", `{"a":2}`); err != nil {
		t.Fatalf("SaveJSON valid: %v", err)
	}
	if setCalls.Load() != 1 || len(savedArgs) != 3 {
		t.Fatalf("JSON.SET calls=%d args=%v", setCalls.Load(), savedArgs)
	}
	if savedArgs[0] != "doc" || savedArgs[1] != "$" || savedArgs[2] != `{"a":2}` {
		t.Fatalf("JSON.SET args = %v, want [doc $ {value}]", savedArgs)
	}
	// JSON.SET error surfaces described.
	mr.Server().SetPreHook(func(p *miniserver.Peer, cmd string, args ...string) bool {
		if strings.EqualFold(cmd, "JSON.SET") {
			p.WriteError("WRONGTYPE key does not hold a JSON value")
			return true
		}
		return false
	})
	if err := s.SaveJSON(ctx, "doc", `{}`); err == nil || !strings.Contains(err.Error(), "WRONGTYPE") {
		t.Fatalf("JSON.SET error = %v, want WRONGTYPE surfaced", err)
	}
}

func TestDuplicateKeyCOPY(t *testing.T) {
	s, mr := newTestSession(t)
	ctx := context.Background()
	if err := mr.Set("src", "value"); err != nil {
		t.Fatal(err)
	}
	// TTL is preserved by COPY.
	mr.SetTTL("src", time.Minute)
	if err := s.DuplicateKey(ctx, "src", "dst"); err != nil {
		t.Fatalf("duplicate: %v", err)
	}
	if got, err := mr.Get("dst"); err != nil || got != "value" {
		t.Fatalf("dst = %q, %v", got, err)
	}
	if ttl := mr.TTL("dst"); ttl <= 0 || ttl > time.Minute {
		t.Fatalf("dst TTL = %v, want preserved near minute", ttl)
	}

	// Collision refuses and leaves the target untouched.
	if err := mr.Set("taken", "keep"); err != nil {
		t.Fatal(err)
	}
	if err := s.DuplicateKey(ctx, "src", "taken"); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("collision error = %v, want already exists", err)
	}
	if got, _ := mr.Get("taken"); got != "keep" {
		t.Fatalf("existing target changed to %q", got)
	}
	if err := s.DuplicateKey(ctx, "src", "src"); err == nil {
		t.Fatal("same-name duplicate should fail")
	}
	if err := s.DuplicateKey(ctx, "src", "   "); err == nil {
		t.Fatal("blank target should fail")
	}
	// Missing source reports an error instead of silently succeeding.
	if err := s.DuplicateKey(ctx, "ghost", "ghost-copy"); err == nil {
		t.Fatal("duplicating a missing source should fail")
	}

	// Servers without COPY get a clear unsupported message.
	mr.Server().SetPreHook(func(p *miniserver.Peer, cmd string, args ...string) bool {
		if strings.EqualFold(cmd, "COPY") {
			p.WriteError("ERR unknown command 'COPY'")
			return true
		}
		return false
	})
	if err := s.DuplicateKey(ctx, "src", "dst2"); err == nil || !strings.Contains(err.Error(), "does not support COPY") {
		t.Fatalf("unsupported COPY error = %v", err)
	}

	// Streams copy too.
	mr.Server().SetPreHook(nil)
	if _, err := mr.XAdd("stream", "1-0", []string{"f", "v"}); err != nil {
		t.Fatal(err)
	}
	if err := s.DuplicateKey(ctx, "stream", "stream-copy"); err != nil {
		t.Fatalf("stream duplicate: %v", err)
	}
	if entries, err := mr.Stream("stream-copy"); err != nil || len(entries) != 1 {
		t.Fatalf("copied stream missing: entries=%v err=%v", entries, err)
	}
}

func seedExportKeys(t *testing.T, mr *miniredis.Miniredis) {
	t.Helper()
	if err := mr.Set("z-string", "hello"); err != nil {
		t.Fatal(err)
	}
	mr.HSet("a-hash", "b", "2", "a", "1")
	if _, err := mr.RPush("b-list", "first", "second", "third"); err != nil {
		t.Fatal(err)
	}
	if _, err := mr.SAdd("c-set", "beta", "alpha"); err != nil {
		t.Fatal(err)
	}
	if _, err := mr.ZAdd("d-zset", 2, "two"); err != nil {
		t.Fatal(err)
	}
	if _, err := mr.ZAdd("d-zset", 1, "one"); err != nil {
		t.Fatal(err)
	}
	if _, err := mr.ZAdd("d-zset", 2, "another"); err != nil {
		t.Fatal(err)
	}
	if _, err := mr.XAdd("e-stream", "1-0", []string{"kind", "x"}); err != nil {
		t.Fatal(err)
	}
	if _, err := mr.XAdd("e-stream", "2-0", []string{"kind", "y"}); err != nil {
		t.Fatal(err)
	}
	mr.SetTTL("z-string", 2*time.Minute)
}

func TestReadExportKeysDeterministicFullValues(t *testing.T) {
	s, mr := newTestSession(t)
	ctx := context.Background()
	seedExportKeys(t, mr)

	input := []string{"z-string", "a-hash", "b-list", "c-set", "d-zset", "e-stream", "a-hash", "missing"}
	doc, report, err := s.ReadExportKeys(ctx, input)
	if err != nil {
		t.Fatalf("read export: %v", err)
	}
	if len(report.Skipped) != 1 || report.Skipped[0].Key != "missing" {
		t.Fatalf("report = %+v, want missing skipped", report)
	}
	wantOrder := []string{"a-hash", "b-list", "c-set", "d-zset", "e-stream", "z-string"}
	if len(doc.Keys) != len(wantOrder) {
		t.Fatalf("keys = %d, want %d", len(doc.Keys), len(wantOrder))
	}
	for i, k := range wantOrder {
		if doc.Keys[i].Key != k {
			t.Fatalf("keys[%d] = %q, want %q", i, doc.Keys[i].Key, k)
		}
	}
	if doc.Format != ExportFormat || doc.Version != ExportVersion {
		t.Fatalf("header = %q/%d", doc.Format, doc.Version)
	}
	// Every key carries its exact value shape.
	byKey := map[string]ExportKey{}
	for _, k := range doc.Keys {
		byKey[k.Key] = k
	}
	if got := byKey["z-string"]; string(got.Value) != `"hello"` || got.TTLMS == nil || *got.TTLMS <= 0 || *got.TTLMS > int64((2*time.Minute)/time.Millisecond) {
		t.Fatalf("string export = %+v ttl=%v", got, got.TTLMS)
	}
	if got := string(byKey["a-hash"].Value); got != `[{"field":"a","value":"1"},{"field":"b","value":"2"}]` {
		t.Fatalf("hash value = %s, want fields sorted", got)
	}
	if got := string(byKey["c-set"].Value); got != `["alpha","beta"]` {
		t.Fatalf("set value = %s, want sorted members", got)
	}
	var zs []exportZSet
	if err := json.Unmarshal(byKey["d-zset"].Value, &zs); err != nil {
		t.Fatal(err)
	}
	if len(zs) != 3 || zs[0].Score != 1 || zs[1].Score != 2 || zs[1].Member != "another" || zs[2].Member != "two" {
		t.Fatalf("zset export = %+v", zs)
	}
	if got := string(byKey["b-list"].Value); got != `["first","second","third"]` {
		t.Fatalf("list value = %s, want order preserved", got)
	}
	if got := string(byKey["e-stream"].Value); !strings.Contains(got, `"id":"1-0"`) || strings.Index(got, `"id":"1-0"`) > strings.Index(got, `"id":"2-0"`) {
		t.Fatalf("stream value = %s, want id order preserved", got)
	}
	// No TTL means omitted/-1.
	if byKey["a-hash"].TTLMS != nil && *byKey["a-hash"].TTLMS != -1 {
		t.Fatalf("hash TTL = %v, want omitted or -1", byKey["a-hash"].TTLMS)
	}

	// Re-encoding the same doc is byte-for-byte stable.
	out1, err := EncodeExport(doc)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	doc2, _, err := s.ReadExportKeys(ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	// TTL is relative and may tick; compare deterministic key content with
	// TTL normalized to the first doc.
	for i := range doc2.Keys {
		doc2.Keys[i].TTLMS = doc.Keys[i].TTLMS
	}
	out2, err := EncodeExport(doc2)
	if err != nil {
		t.Fatal(err)
	}
	if string(out1) != string(out2) {
		t.Fatalf("export encoding is not deterministic:\n%s\n---\n%s", out1, out2)
	}
	parsed, err := ParseExportDocument(out1)
	if err != nil {
		t.Fatalf("round-trip parse: %v", err)
	}
	if len(parsed.Keys) != len(doc.Keys) {
		t.Fatalf("round-trip keys = %d", len(parsed.Keys))
	}
}

func TestEncodeExportValidationAndCap(t *testing.T) {
	doc := ExportDocument{Format: "other", Version: 1, Keys: []ExportKey{}}
	if _, err := EncodeExport(doc); err == nil {
		t.Fatal("wrong format should fail to encode")
	}
	doc = ExportDocument{Format: ExportFormat, Version: 2, Keys: []ExportKey{}}
	if _, err := EncodeExport(doc); err == nil {
		t.Fatal("wrong version should fail to encode")
	}
	// Empty format/version default for convenience (used by tests/callers).
	data, err := EncodeExport(ExportDocument{})
	if err != nil {
		t.Fatal(err)
	}
	var got ExportDocument
	if err := json.Unmarshal(data, &got); err != nil || got.Format != ExportFormat || got.Version != ExportVersion || got.Keys == nil {
		t.Fatalf("default encode = %s (%+v, %v)", data, got, err)
	}

	// Over the 64 MiB cap: EncodeExport reports narrowing hint.
	huge := ExportDocument{Keys: []ExportKey{{Key: "big", Type: "string", Value: json.RawMessage(`"` + strings.Repeat("a", MaxExportBytes) + `"`)}}}
	if _, err := EncodeExport(huge); err == nil || !strings.Contains(err.Error(), "64 MiB") {
		t.Fatalf("oversized encode error = %v", err)
	}
	// ParseExportDocument rejects over-cap input before unmarshalling.
	if _, err := ParseExportDocument(make([]byte, MaxExportBytes+1)); err == nil || !strings.Contains(err.Error(), "64 MiB") {
		t.Fatalf("oversized parse error = %v", err)
	}
}

func TestParseExportDocumentValidation(t *testing.T) {
	valid := `{
		"format":"keyline-export","version":1,
		"keys":[
			{"key":"s","type":"string","value":"hello"},
			{"key":"h","type":"hash","ttl_ms":1000,"value":[{"field":"a","value":"1"}]},
			{"key":"l","type":"list","value":["a","b"]},
			{"key":"set","type":"set","value":["x"]},
			{"key":"z","type":"zset","value":[{"member":"m","score":1.5}]},
			{"key":"st","type":"stream","value":[{"id":"1-0","fields":[{"field":"f","value":"v"}]}]},
			{"key":"j","type":"json","ttl_ms":-1,"value":{"a":[1,2]}},
			{"key":"unknown","type":"future","value":42}
		]
	}`
	doc, err := ParseExportDocument([]byte(valid))
	if err != nil {
		t.Fatalf("valid document rejected: %v", err)
	}
	if len(doc.Keys) != 8 || doc.Keys[0].TTLMS != nil || *doc.Keys[1].TTLMS != 1000 || *doc.Keys[6].TTLMS != -1 {
		t.Fatalf("parsed doc = %+v", doc)
	}

	cases := []struct {
		name string
		body string
		want string
	}{
		{"invalid json", `{`, "not a valid keyline export"},
		{"wrong format", `{"format":"other","version":1,"keys":[]}`, "unsupported file format"},
		{"wrong version", `{"format":"keyline-export","version":2,"keys":[]}`, "unsupported export version"},
		{"empty key", `{"format":"keyline-export","version":1,"keys":[{"key":" ","type":"string","value":"x"}]}`, "empty name"},
		{"duplicate key", `{"format":"keyline-export","version":1,"keys":[{"key":"a","type":"string","value":"x"},{"key":"a","type":"string","value":"y"}]}`, "duplicate key name"},
		{"bad ttl", `{"format":"keyline-export","version":1,"keys":[{"key":"a","type":"string","ttl_ms":-2,"value":"x"}]}`, "invalid ttl_ms"},
		{"missing value", `{"format":"keyline-export","version":1,"keys":[{"key":"a","type":"string"}]}`, "has no value"},
		{"null value", `{"format":"keyline-export","version":1,"keys":[{"key":"a","type":"string","value":null}]}`, "has no value"},
		{"missing type", `{"format":"keyline-export","version":1,"keys":[{"key":"a","value":"x"}]}`, "type is missing"},
		{"string shape", `{"format":"keyline-export","version":1,"keys":[{"key":"a","type":"string","value":123}]}`, "must be a JSON string"},
		{"hash shape", `{"format":"keyline-export","version":1,"keys":[{"key":"a","type":"hash","value":{"a":"b"}}]}`, "hash value"},
		{"hash empty field", `{"format":"keyline-export","version":1,"keys":[{"key":"a","type":"hash","value":[{"field":"","value":"x"}]}]}`, "field names must not be empty"},
		{"list shape", `{"format":"keyline-export","version":1,"keys":[{"key":"a","type":"list","value":[1]}]}`, "list value"},
		{"set shape", `{"format":"keyline-export","version":1,"keys":[{"key":"a","type":"set","value":"x"}]}`, "set value"},
		{"zset shape", `{"format":"keyline-export","version":1,"keys":[{"key":"a","type":"zset","value":[{"member":"m","score":"x"}]}]}`, "zset value"},
		{"zset empty member", `{"format":"keyline-export","version":1,"keys":[{"key":"a","type":"zset","value":[{"member":"","score":1}]}]}`, "member names must not be empty"},
		{"stream shape", `{"format":"keyline-export","version":1,"keys":[{"key":"a","type":"stream","value":{}}]}`, "stream value"},
		{"stream no id", `{"format":"keyline-export","version":1,"keys":[{"key":"a","type":"stream","value":[{"id":"","fields":[{"field":"f","value":"v"}]}]}]}`, "need an id"},
		{"stream no fields", `{"format":"keyline-export","version":1,"keys":[{"key":"a","type":"stream","value":[{"id":"1-0","fields":[]}]}]}`, "at least one field"},
		{"json invalid", `{"format":"keyline-export","version":1,"keys":[{"key":"a","type":"json","value":{"a":}}]}`, "not a valid keyline export"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ParseExportDocument([]byte(tc.body)); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want containing %q", err, tc.want)
			}
		})
	}
}

func TestPlanImportMarksCollisions(t *testing.T) {
	s, mr := newTestSession(t)
	if err := mr.Set("existing", "old"); err != nil {
		t.Fatal(err)
	}
	ttl := int64(5000)
	doc := ExportDocument{Format: ExportFormat, Version: 1, Keys: []ExportKey{
		{Key: "existing", Type: "string", TTLMS: &ttl, Value: json.RawMessage(`"new"`)},
		{Key: "fresh", Type: "string", Value: json.RawMessage(`"v"`)},
	}}
	plan, err := s.PlanImport(context.Background(), doc)
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	if len(plan) != 2 || !plan[0].Exists || plan[1].Exists {
		t.Fatalf("plan = %+v", plan)
	}
	if plan[0].Type != "string" || plan[0].TTLMS == nil || *plan[0].TTLMS != 5000 {
		t.Fatalf("plan item metadata = %+v", plan[0])
	}
}

func fullImportDoc() ExportDocument {
	ttl := int64(30000)
	return ExportDocument{Format: ExportFormat, Version: 1, Keys: []ExportKey{
		{Key: "imp-string", Type: "string", TTLMS: &ttl, Value: json.RawMessage(`"hello"`)},
		{Key: "imp-hash", Type: "hash", Value: json.RawMessage(`[{"field":"a","value":"1"},{"field":"b","value":"2"}]`)},
		{Key: "imp-list", Type: "list", Value: json.RawMessage(`["x","y"]`)},
		{Key: "imp-set", Type: "set", Value: json.RawMessage(`["s1","s2"]`)},
		{Key: "imp-zset", Type: "zset", Value: json.RawMessage(`[{"member":"m1","score":1.5},{"member":"m2","score":2}]`)},
		{Key: "imp-stream", Type: "stream", Value: json.RawMessage(`[{"id":"10-0","fields":[{"field":"f","value":"v1"}]},{"id":"20-0","fields":[{"field":"f","value":"v2"}]}]`)},
	}}
}

func TestApplyImportSupportedTypesSkipAndTTL(t *testing.T) {
	s, mr := newTestSession(t)
	ctx := context.Background()
	if err := mr.Set("imp-string", "keep-me"); err != nil {
		t.Fatal(err)
	}
	doc := fullImportDoc()
	plan, err := s.PlanImport(ctx, doc)
	if err != nil {
		t.Fatal(err)
	}
	if !plan[0].Exists || plan[1].Exists {
		t.Fatalf("plan = %+v", plan)
	}
	res, err := s.ApplyImport(ctx, doc, ImportOptions{})
	if err != nil {
		t.Fatalf("apply skip: %v", err)
	}
	if res.Imported != 5 || res.Skipped != 1 || res.Failed != 0 {
		t.Fatalf("summary = %+v, want 5/1/0", res)
	}
	statuses := map[string]ImportItemResult{}
	for _, it := range res.Items {
		statuses[it.Key] = it
	}
	if statuses["imp-string"].Status != "skipped" || statuses["imp-string"].Reason != "key already exists" {
		t.Fatalf("skip item = %+v", statuses["imp-string"])
	}
	if got, _ := mr.Get("imp-string"); got != "keep-me" {
		t.Fatalf("skipped key overwritten: %q", got)
	}
	if a, b := mr.HGet("imp-hash", "a"), mr.HGet("imp-hash", "b"); a != "1" || b != "2" {
		t.Fatalf("hash fields = %q/%q, want 1/2", a, b)
	}
	if vals, _ := mr.List("imp-list"); len(vals) != 2 || vals[0] != "x" || vals[1] != "y" {
		t.Fatalf("list = %v", vals)
	}
	if members, _ := mr.Members("imp-set"); len(members) != 2 {
		t.Fatalf("set = %v", members)
	}
	if score, _ := mr.ZScore("imp-zset", "m1"); score != 1.5 {
		t.Fatalf("zset m1 score = %v", score)
	}
	entries, err := mr.Stream("imp-stream")
	if err != nil || len(entries) != 2 || entries[0].ID != "10-0" || entries[1].ID != "20-0" {
		t.Fatalf("stream = %+v err=%v", entries, err)
	}
	// A skipped key keeps its original no-expiry; a key without ttl_ms
	// also has no expiry.
	if ttl := mr.TTL("imp-string"); ttl != 0 {
		t.Fatalf("skipped key gained TTL %v", ttl)
	}
	if ttl := mr.TTL("imp-hash"); ttl != 0 {
		t.Fatalf("hash without ttl_ms got TTL %v", ttl)
	}

	// Overwrite replaces existing key and applies TTL.
	res, err = s.ApplyImport(ctx, doc, ImportOptions{Overwrite: true})
	if err != nil {
		t.Fatalf("apply overwrite: %v", err)
	}
	if res.Imported != 6 || res.Skipped != 0 || res.Failed != 0 {
		t.Fatalf("overwrite summary = %+v", res)
	}
	if got, _ := mr.Get("imp-string"); got != "hello" {
		t.Fatalf("overwritten string = %q", got)
	}
	if ttl := mr.TTL("imp-string"); ttl <= 0 || ttl > 30*time.Second {
		t.Fatalf("overwritten TTL = %v, want relative ~30s", ttl)
	}
}

func TestApplyImportTTLZeroPersistsAndJSONGate(t *testing.T) {
	s, mr := newTestSession(t)
	ctx := context.Background()
	var jsonSetCalls atomic.Int64
	mr.Server().SetPreHook(func(p *miniserver.Peer, cmd string, args ...string) bool {
		switch strings.ToUpper(cmd) {
		case "COMMAND":
			p.WriteNull()
			return true
		case "MODULE":
			p.WriteRaw("*0\r\n")
			return true
		case "JSON.SET":
			jsonSetCalls.Add(1)
			p.WriteOK()
			return true
		}
		return false
	})
	zero := int64(0)
	neg := int64(-1)
	doc := ExportDocument{Keys: []ExportKey{
		{Key: "zero-ttl", Type: "string", TTLMS: &zero, Value: json.RawMessage(`"v"`)},
		{Key: "no-ttl", Type: "string", TTLMS: &neg, Value: json.RawMessage(`"v"`)},
		{Key: "doc", Type: "json", Value: json.RawMessage(`{"a":1}`)},
		{Key: "future", Type: "futuretype", Value: json.RawMessage(`42`)},
		{Key: "empty-hash", Type: "hash", Value: json.RawMessage(`[]`)},
	}}
	res, err := s.ApplyImport(ctx, doc, ImportOptions{})
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if res.Imported != 2 || res.Failed != 3 || res.Skipped != 0 {
		t.Fatalf("summary = %+v, want 2 imported 3 failed", res)
	}
	reasons := map[string]string{}
	for _, it := range res.Items {
		reasons[it.Key] = it.Status + ":" + it.Reason
	}
	if !strings.HasPrefix(reasons["doc"], "failed:") || !strings.Contains(reasons["doc"], "RedisJSON") {
		t.Fatalf("json without module = %q", reasons["doc"])
	}
	if !strings.Contains(reasons["future"], "not supported") {
		t.Fatalf("unknown type = %q", reasons["future"])
	}
	if !strings.HasPrefix(reasons["zero-ttl"], "imported") {
		t.Fatalf("zero TTL key = %q", reasons["zero-ttl"])
	}
	if jsonSetCalls.Load() != 0 {
		t.Fatal("JSON.SET should not fire when module is absent")
	}

	// With RedisJSON present, JSON imports via JSON.SET root.
	mr.Server().SetPreHook(func(p *miniserver.Peer, cmd string, args ...string) bool {
		switch strings.ToUpper(cmd) {
		case "COMMAND":
			p.WriteRaw("*1\r\n*2\r\n$4\r\njson\r\n*1\r\n+readonly\r\n")
			return true
		case "JSON.SET":
			jsonSetCalls.Add(1)
			if len(args) != 3 || args[1] != "$" || args[2] != `{"a":1}` {
				p.WriteError("ERR bad JSON.SET args " + strings.Join(args, " "))
				return true
			}
			p.WriteOK()
			return true
		}
		return false
	})
	// New session for a fresh capability cache.
	s2 := NewSession(testProfile(mr.Addr()), nil)
	t.Cleanup(s2.Close)
	if err := s2.Connect(ctx, ""); err != nil {
		t.Fatal(err)
	}
	res, err = s2.ApplyImport(ctx, ExportDocument{Keys: []ExportKey{{Key: "doc", Type: "json", Value: json.RawMessage(`{"a":1}`)}}}, ImportOptions{})
	if err != nil || res.Imported != 1 {
		t.Fatalf("json import = %+v, %v", res, err)
	}
	if jsonSetCalls.Load() != 1 {
		t.Fatalf("JSON.SET calls = %d, want 1", jsonSetCalls.Load())
	}
}

func TestImportErrorsWhenClosed(t *testing.T) {
	s, _ := newTestSession(t)
	s.Close()
	ctx := context.Background()
	if err := s.DuplicateKey(ctx, "a", "b"); err == nil {
		t.Fatal("duplicate on closed session should fail")
	}
	if _, err := s.PlanImport(ctx, ExportDocument{}); err == nil {
		t.Fatal("plan on closed session should fail")
	}
	if _, err := s.ApplyImport(ctx, ExportDocument{}, ImportOptions{}); err == nil {
		t.Fatal("apply on closed session should fail")
	}
	if _, err := s.LoadJSON(ctx, "k"); err == nil {
		t.Fatal("load JSON on closed session should fail")
	}
	if err := s.SaveJSON(ctx, "k", "{}"); err == nil {
		t.Fatal("save JSON on closed session should fail")
	}
}
