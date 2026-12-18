package redisdb

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

func TestStreamWindowNewestFirstAndCursor(t *testing.T) {
	s, mr := newTestSession(t)
	ctx := context.Background()
	for i := 1; i <= 105; i++ {
		id := fmt.Sprintf("%d-%d", 1000+i, 0)
		if _, err := mr.XAdd("s", id, []string{"n", fmt.Sprintf("%d", i)}); err != nil {
			t.Fatal(err)
		}
	}
	w, err := s.LoadStreamWindow(ctx, "s", "", StreamWindowSize)
	if err != nil {
		t.Fatalf("window: %v", err)
	}
	if w.Total != 105 {
		t.Fatalf("total = %d, want 105", w.Total)
	}
	if len(w.Entries) != 100 {
		t.Fatalf("entries = %d, want 100", len(w.Entries))
	}
	if !w.HasMore {
		t.Fatal("HasMore = false, want true")
	}
	if w.Entries[0].ID != "1105-0" {
		t.Fatalf("newest = %s, want 1105-0", w.Entries[0].ID)
	}
	if w.Entries[99].ID != "1006-0" {
		t.Fatalf("oldest loaded = %s, want 1006-0", w.Entries[99].ID)
	}
	if w.Cursor != "1006-0" {
		t.Fatalf("cursor = %q, want 1006-0", w.Cursor)
	}
	old, err := s.LoadStreamWindow(ctx, "s", w.Cursor, StreamWindowSize)
	if err != nil {
		t.Fatalf("older window: %v", err)
	}
	if len(old.Entries) != 5 || old.HasMore {
		t.Fatalf("older = %d entries hasMore=%v, want 5/false", len(old.Entries), old.HasMore)
	}
	if old.Entries[0].ID != "1005-0" || old.Entries[4].ID != "1001-0" {
		t.Fatalf("older ids = %s..%s", old.Entries[0].ID, old.Entries[4].ID)
	}
	if len(old.Entries[0].Fields) != 1 || old.Entries[0].Fields[0].Field != "n" || old.Entries[0].Fields[0].Value != "5" {
		t.Fatalf("fields = %+v", old.Entries[0].Fields)
	}
}

func TestStreamAddDeleteTrim(t *testing.T) {
	s, mr := newTestSession(t)
	ctx := context.Background()
	id, err := s.AddStreamEntry(ctx, "s", "", []HashEntry{{Field: "a", Value: "1"}})
	if err != nil || id == "" {
		t.Fatalf("add auto: id=%q err=%v", id, err)
	}
	id2, err := s.AddStreamEntry(ctx, "s", "9999999999999-0", []HashEntry{{Field: "b", Value: "2"}, {Field: "c", Value: "3"}})
	if err != nil || id2 != "9999999999999-0" {
		t.Fatalf("add explicit: id=%q err=%v", id2, err)
	}
	if _, err := s.AddStreamEntry(ctx, "s", "4-0", []HashEntry{{Field: "x", Value: "y"}}); err == nil {
		t.Fatal("adding a smaller explicit id should fail")
	}
	if _, err := s.AddStreamEntry(ctx, "s", "", []HashEntry{{Field: "", Value: "y"}}); err == nil {
		t.Fatal("adding an empty field should fail")
	}
	if _, err := s.DeleteStreamEntry(ctx, "s", "9999999999999-0"); err != nil {
		t.Fatal(err)
	}
	if n, err := s.TrimStream(ctx, "s", "maxlen", "abc", false); err == nil || n != 0 {
		t.Fatal("non-numeric MAXLEN should fail")
	}
	if _, err := s.AddStreamEntry(ctx, "s", "", []HashEntry{{Field: "d", Value: "4"}}); err != nil {
		t.Fatal(err)
	}
	if n, err := s.TrimStream(ctx, "s", "MAXLEN", "1", false); err != nil || n != 1 {
		t.Fatalf("trim maxlen: n=%d err=%v", n, err)
	}
	if mr.Exists("s") != true {
		t.Fatal("stream should still exist")
	}
}

func TestStreamGroupsPendingAckAndSetID(t *testing.T) {
	s, mr := newTestSession(t)
	ctx := context.Background()
	if _, err := mr.XAdd("s", "1000-0", []string{"f", "v1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := mr.XAdd("s", "2000-0", []string{"f", "v2"}); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateStreamGroup(ctx, "s", "g1", "0"); err != nil {
		t.Fatalf("create group: %v", err)
	}
	groups, err := s.StreamGroups(ctx, "s")
	if err != nil {
		t.Fatalf("groups: %v", err)
	}
	if len(groups) != 1 || groups[0].Name != "g1" {
		t.Fatalf("groups = %+v", groups)
	}
	// Read the first entry into consumer c1 so it becomes pending.
	msgs, err := s.Client().XReadGroup(ctx, &redis.XReadGroupArgs{
		Group: "g1", Consumer: "c1", Streams: []string{"s", ">"}, Count: 1,
	}).Result()
	if err != nil || len(msgs) != 1 {
		t.Fatalf("xreadgroup: msgs=%v err=%v", msgs, err)
	}
	consumers, err := s.StreamConsumers(ctx, "s", "g1")
	if err != nil || len(consumers) != 1 || consumers[0].Name != "c1" || consumers[0].Pending != 1 {
		t.Fatalf("consumers = %+v err=%v", consumers, err)
	}
	page, err := s.StreamPending(ctx, "s", "g1", "", StreamWindowSize)
	if err != nil {
		t.Fatalf("pending: %v", err)
	}
	if page.Summary.Count != 1 || len(page.Entries) != 1 || page.Entries[0].ID != "1000-0" || page.Entries[0].Consumer != "c1" {
		t.Fatalf("pending page = %+v", page)
	}
	if page.Summary.Consumers[0].Name != "c1" || page.Summary.Consumers[0].Count != 1 {
		t.Fatalf("pending summary consumers = %+v", page.Summary.Consumers)
	}
	n, err := s.AckStreamPending(ctx, "s", "g1", "1000-0")
	if err != nil || n != 1 {
		t.Fatalf("ack n=%d err=%v", n, err)
	}
	if err := s.SetStreamGroupID(ctx, "s", "g1", "0"); err != nil && !strings.Contains(strings.ToLower(err.Error()), "not supported") {
		t.Fatalf("setid: %v", err)
	}
	if err := s.DeleteStreamGroup(ctx, "s", "g1"); err != nil {
		t.Fatalf("delete group: %v", err)
	}
	if err := s.DeleteStreamGroup(ctx, "s", "g1"); err == nil {
		t.Fatal("deleting a missing group should fail")
	}
}

func TestStreamReplyHelpers(t *testing.T) {
	// RESP2 array form for XRANGE/XREVRANGE entries.
	resp2 := []any{
		[]any{"10-0", []any{"a", "1", "b", "2"}},
	}
	entries, err := parseStreamEntries(resp2)
	if err != nil || len(entries) != 1 || len(entries[0].Fields) != 2 || entries[0].Fields[1].Value != "2" {
		t.Fatalf("resp2 parse = %+v err=%v", entries, err)
	}
	// RESP3 map fields get stable sorted order.
	resp3 := []any{
		[]any{"11-0", map[string]any{"b": "2", "a": "1"}},
	}
	entries, err = parseStreamEntries(resp3)
	if err != nil || len(entries) != 1 || entries[0].Fields[0].Field != "a" {
		t.Fatalf("resp3 parse = %+v err=%v", entries, err)
	}
	summary := parsePendingSummary([]any{"2", "10-0", "20-0", []any{[]any{"c", "2"}}, nil})
	if summary.Count != 2 || summary.Lower != "10-0" || summary.Higher != "20-0" || len(summary.Consumers) != 1 {
		t.Fatalf("summary = %+v", summary)
	}
	if got := nextStreamID("10-5"); got != "10-6" {
		t.Fatalf("nextStreamID = %s", got)
	}
}

func TestReplicationAndMemoryParsers(t *testing.T) {
	info := ParseReplicationInfo("role:master\r\nconnected_slaves:2\r\nslave0:ip=1.2.3.4,port=6379\r\n")
	if !info.Available || info.Role != "master" || info.Replicas != 2 {
		t.Fatalf("primary = %+v", info)
	}
	rep := ParseReplicationInfo("# Replication\r\nrole:slave\r\nmaster_host:10.0.0.1\r\nmaster_port:6380\r\nmaster_link_status:down\r\n")
	if !rep.IsReplica() || rep.Primary != "10.0.0.1:6380" || rep.LinkUp || !rep.LinkKnown {
		t.Fatalf("replica = %+v", rep)
	}
	if (ReplicationInfo{}).Available {
		t.Fatal("zero replication info must be unavailable")
	}
	mem := ParseMemoryInfo("# Memory\r\nused_memory:2048\r\nmaxmemory:4096\r\nmaxmemory_policy:allkeys-lru\r\nmem_fragmentation_ratio:1.50\r\n")
	if !mem.Available || mem.UsedMemory != 2048 || mem.MaxMemory != 4096 || mem.MaxMemoryPolicy != "allkeys-lru" || mem.FragmentationRatio != 1.5 {
		t.Fatalf("memory = %+v", mem)
	}
	_ = time.Second
}
