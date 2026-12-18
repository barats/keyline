package redisdb

// v0.3 integration coverage (Tech_Design §12): streams and consumer
// groups, slow log and on-demand memory scan, pub/sub over a dedicated
// subscriber, COPY duplication, RedisJSON when present, and the
// keyline-export round trip. Env-gated like the rest of the suite.

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

type integrationTarget struct {
	name     string
	env      string
	fallback string
}

func integrationV03Targets() []integrationTarget {
	return []integrationTarget{
		{name: "redis", env: "KEYLINE_REDIS_ADDR", fallback: "127.0.0.1:6379"},
		{name: "valkey", env: "KEYLINE_VALKEY_ADDR", fallback: "127.0.0.1:6380"},
	}
}

// v03Session connects to a target and isolates the test on DB 9.
func v03Session(t *testing.T, target integrationTarget) (*Session, context.Context, func()) {
	t.Helper()
	p := testProfile(addrFromEnv(t, target.env, target.fallback))
	s := NewSession(p, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	if err := s.Connect(ctx, ""); err != nil {
		cancel()
		s.Close()
		t.Fatalf("connect %s: %v", target.name, err)
	}
	if err := s.RebindDB(9); err != nil {
		cancel()
		s.Close()
		t.Fatalf("rebind db 9 on %s: %v", target.name, err)
	}
	if err := s.Client().FlushDB(ctx).Err(); err != nil {
		cancel()
		s.Close()
		t.Fatalf("flush db 9 on %s: %v", target.name, err)
	}
	cleanup := func() {
		flushCtx, flushCancel := context.WithTimeout(context.Background(), 10*time.Second)
		_ = s.Client().FlushDB(flushCtx).Err()
		flushCancel()
		cancel()
		s.Close()
	}
	return s, ctx, cleanup
}

func TestIntegrationV03Streams(t *testing.T) {
	if !integrationEnabled() {
		t.Skip("set KEYLINE_INTEGRATION=1 to run against real servers")
	}
	for _, target := range integrationV03Targets() {
		t.Run(target.name, func(t *testing.T) {
			s, ctx, cleanup := v03Session(t, target)
			defer cleanup()
			key := "v03:stream"

			for i := 0; i < 3; i++ {
				if _, err := s.AddStreamEntry(ctx, key, "", []HashEntry{{Field: "n", Value: fmt.Sprint(i)}}); err != nil {
					t.Fatalf("add entry %d: %v", i, err)
				}
			}
			w, err := s.LoadStreamWindow(ctx, key, "", 100)
			if err != nil {
				t.Fatalf("window: %v", err)
			}
			if len(w.Entries) != 3 || w.Total != 3 {
				t.Fatalf("window entries=%d total=%d, want 3/3", len(w.Entries), w.Total)
			}
			if w.Entries[0].ID <= w.Entries[1].ID || w.Entries[1].ID <= w.Entries[2].ID {
				t.Fatalf("entries not newest first: %+v", w.Entries)
			}
			if len(w.Entries[0].Fields) != 1 || w.Entries[0].Fields[0].Field != "n" || w.Entries[0].Fields[0].Value != "2" {
				t.Fatalf("newest entry fields = %+v", w.Entries[0].Fields)
			}

			// Delete an entry, then trim behind the MAXLEN rule.
			removed, err := s.DeleteStreamEntry(ctx, key, w.Entries[0].ID)
			if err != nil || removed != 1 {
				t.Fatalf("delete entry = %d, %v", removed, err)
			}
			trimmed, err := s.TrimStream(ctx, key, "MAXLEN", "1", false)
			if err != nil || trimmed != 1 {
				t.Fatalf("trim = %d, %v", trimmed, err)
			}
			w, err = s.LoadStreamWindow(ctx, key, "", 100)
			if err != nil || len(w.Entries) != 1 {
				t.Fatalf("after trim: entries=%d err=%v", len(w.Entries), err)
			}

			// Group lifecycle: create, read pending, inspect, ack, setid, delete.
			if _, err := s.AddStreamEntry(ctx, key, "", []HashEntry{{Field: "n", Value: "last"}}); err != nil {
				t.Fatalf("add before group: %v", err)
			}
			if err := s.CreateStreamGroup(ctx, key, "workers", "0"); err != nil {
				t.Fatalf("create group: %v", err)
			}
			groups, err := s.StreamGroups(ctx, key)
			if err != nil || len(groups) != 1 || groups[0].Name != "workers" {
				t.Fatalf("groups = %+v, %v", groups, err)
			}
			_, err = s.Client().XReadGroup(ctx, &redis.XReadGroupArgs{
				Group: "workers", Consumer: "c1", Streams: []string{key, ">"}, Count: 10,
			}).Result()
			if err != nil {
				t.Fatalf("xreadgroup: %v", err)
			}
			page, err := s.StreamPending(ctx, key, "workers", "", 100)
			if err != nil {
				t.Fatalf("pending: %v", err)
			}
			if page.Summary.Count != 2 || len(page.Entries) != 2 {
				t.Fatalf("pending summary=%+v entries=%d, want 2", page.Summary, len(page.Entries))
			}
			if page.Entries[0].Consumer != "c1" || page.Entries[0].DeliveryCount != 1 {
				t.Fatalf("pending entry = %+v", page.Entries[0])
			}
			consumers, err := s.StreamConsumers(ctx, key, "workers")
			if err != nil || len(consumers) != 1 || consumers[0].Name != "c1" || consumers[0].Pending != 2 {
				t.Fatalf("consumers = %+v, %v", consumers, err)
			}
			acked, err := s.AckStreamPending(ctx, key, "workers", page.Entries[0].ID)
			if err != nil || acked != 1 {
				t.Fatalf("ack = %d, %v", acked, err)
			}
			if err := s.SetStreamGroupID(ctx, key, "workers", "$"); err != nil {
				t.Fatalf("setid: %v", err)
			}
			if err := s.DeleteStreamGroup(ctx, key, "workers"); err != nil {
				t.Fatalf("destroy group: %v", err)
			}
			groups, err = s.StreamGroups(ctx, key)
			if err != nil || len(groups) != 0 {
				t.Fatalf("groups after destroy = %+v, %v", groups, err)
			}
		})
	}
}

func TestIntegrationV03SlowLogAndMemory(t *testing.T) {
	if !integrationEnabled() {
		t.Skip("set KEYLINE_INTEGRATION=1 to run against real servers")
	}
	for _, target := range integrationV03Targets() {
		t.Run(target.name, func(t *testing.T) {
			s, ctx, cleanup := v03Session(t, target)
			defer cleanup()
			client := s.Client()

			// Slow log read and reset.
			page, err := s.SlowLog(ctx, 128)
			if err != nil {
				t.Fatalf("slowlog get: %v", err)
			}
			if len(page.Entries) > 128 || page.Total < int64(len(page.Entries)) {
				t.Fatalf("slowlog page entries=%d total=%d", len(page.Entries), page.Total)
			}
			if err := s.SlowLogReset(ctx); err != nil {
				t.Fatalf("slowlog reset: %v", err)
			}
			after, err := s.SlowLog(ctx, 128)
			if err != nil {
				t.Fatalf("slowlog after reset: %v", err)
			}
			if after.Total != 0 {
				t.Fatalf("slowlog total after reset = %d, want 0", after.Total)
			}

			// INFO memory summary.
			info, err := s.MemoryInfo(ctx)
			if err != nil || !info.Available || info.UsedMemory <= 0 {
				t.Fatalf("memory info = %+v, %v", info, err)
			}

			// Seed keys and run the explicit on-demand scan.
			pipe := client.Pipeline()
			for i := 0; i < 20; i++ {
				pipe.Set(ctx, fmt.Sprintf("v03:mem:%02d", i), strings.Repeat("x", 32+i), 0)
			}
			pipe.HSet(ctx, "v03:coll:hash", "a", "1", "b", "2", "c", "3")
			pipe.RPush(ctx, "v03:coll:list", "a", "b")
			pipe.SAdd(ctx, "v03:coll:set", "a", "b")
			pipe.ZAdd(ctx, "v03:coll:zset", redis.Z{Score: 1, Member: "a"}, redis.Z{Score: 2, Member: "b"})
			if _, err := pipe.Exec(ctx); err != nil {
				t.Fatalf("seed memory keys: %v", err)
			}
			var progress int
			res, err := s.ScanMemory(ctx, MemoryScanOptions{
				DB: 9, Cap: 100000, Chunk: 10,
				Progress: func(n int) { progress = n },
			})
			if err != nil {
				t.Fatalf("scan memory: %v", err)
			}
			if res.MemoryUnsupported {
				t.Fatalf("MEMORY USAGE unsupported on %s", target.name)
			}
			if len(res.Keys) != 24 {
				t.Fatalf("scan keys = %d, want 24", len(res.Keys))
			}
			if progress <= 0 {
				t.Fatalf("scan progress = %d, want > 0", progress)
			}
			for i := 1; i < len(res.Keys); i++ {
				if res.Keys[i-1].Bytes < res.Keys[i].Bytes {
					t.Fatalf("keys not sorted descending: %+v", res.Keys)
				}
			}
			counts := map[string]int64{}
			for _, c := range res.Collections {
				counts[c.Key] = c.Elements
			}
			if counts["v03:coll:hash"] != 3 || counts["v03:coll:list"] != 2 ||
				counts["v03:coll:set"] != 2 || counts["v03:coll:zset"] != 2 {
				t.Fatalf("collection counts = %+v", counts)
			}
		})
	}
}

func TestIntegrationV03PubSub(t *testing.T) {
	if !integrationEnabled() {
		t.Skip("set KEYLINE_INTEGRATION=1 to run against real servers")
	}
	for _, target := range integrationV03Targets() {
		t.Run(target.name, func(t *testing.T) {
			s, ctx, cleanup := v03Session(t, target)
			defer cleanup()

			msgs := make(chan PubSubMessage, 8)
			errs := make(chan string, 4)
			sub, err := s.Subscribe(ctx, []string{"v03:chan"}, nil,
				func(m PubSubMessage) { msgs <- m },
				func(e string) { errs <- e },
			)
			if err != nil {
				t.Fatalf("subscribe: %v", err)
			}
			n, err := s.Publish(ctx, "v03:chan", "hello")
			if err != nil || n != 1 {
				t.Fatalf("publish = %d, %v, want 1 subscriber", n, err)
			}
			select {
			case m := <-msgs:
				if m.Kind != "message" || m.Channel != "v03:chan" || m.Payload != "hello" {
					t.Fatalf("message = %+v", m)
				}
			case e := <-errs:
				t.Fatalf("subscriber error: %s", e)
			case <-time.After(5 * time.Second):
				t.Fatal("timed out waiting for pub/sub message")
			}
			sub.Close()
			sub.Close()
			select {
			case <-sub.Done():
			case <-time.After(5 * time.Second):
				t.Fatal("subscriber did not stop after Close")
			}

			// Pattern subscriptions and pmessage rendering.
			patMsgs := make(chan PubSubMessage, 4)
			pat, err := s.Subscribe(ctx, nil, []string{"v03:pat:*"},
				func(m PubSubMessage) { patMsgs <- m },
				nil,
			)
			if err != nil {
				t.Fatalf("psubscribe: %v", err)
			}
			defer pat.Close()
			if _, err := s.Publish(ctx, "v03:pat:one", "p"); err != nil {
				t.Fatalf("publish pattern: %v", err)
			}
			select {
			case m := <-patMsgs:
				if m.Kind != "pmessage" || m.Pattern != "v03:pat:*" || m.Channel != "v03:pat:one" || m.Payload != "p" {
					t.Fatalf("pattern message = %+v", m)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("timed out waiting for published message")
			}
		})
	}
}

func TestIntegrationV03Data(t *testing.T) {
	if !integrationEnabled() {
		t.Skip("set KEYLINE_INTEGRATION=1 to run against real servers")
	}
	for _, target := range integrationV03Targets() {
		t.Run(target.name, func(t *testing.T) {
			s, ctx, cleanup := v03Session(t, target)
			defer cleanup()
			client := s.Client()

			// Duplicate key preserves value and TTL (COPY).
			if err := client.Set(ctx, "v03:dup", "value", 5*time.Minute).Err(); err != nil {
				t.Fatal(err)
			}
			dupStream := "v03:dup:stream"
			if _, err := s.AddStreamEntry(ctx, dupStream, "1000-0", []HashEntry{{Field: "a", Value: "1"}}); err != nil {
				t.Fatalf("seed stream for duplicate: %v", err)
			}
			if err := s.DuplicateKey(ctx, "v03:dup", "v03:dup:copy"); err != nil {
				t.Fatalf("duplicate string: %v", err)
			}
			if got, err := client.Get(ctx, "v03:dup:copy").Result(); err != nil || got != "value" {
				t.Fatalf("copy value = %q, %v", got, err)
			}
			if ttl, err := client.PTTL(ctx, "v03:dup:copy").Result(); err != nil || ttl <= 0 || ttl > 5*time.Minute {
				t.Fatalf("copy ttl = %v, %v", ttl, err)
			}
			if err := s.DuplicateKey(ctx, dupStream, dupStream+":copy"); err != nil {
				t.Fatalf("duplicate stream: %v", err)
			}
			w, err := s.LoadStreamWindow(ctx, dupStream+":copy", "", 100)
			if err != nil || len(w.Entries) != 1 || w.Entries[0].ID != "1000-0" {
				t.Fatalf("copied stream = %+v, %v", w, err)
			}
			if err := s.DuplicateKey(ctx, "v03:dup", "v03:dup:copy"); err == nil {
				t.Fatal("duplicate onto existing target succeeded")
			}

			// Seed every exportable type for a full export/import round trip.
			seed := "v03:data:"
			pipe := client.Pipeline()
			pipe.Set(ctx, seed+"string", "hello", 0)
			pipe.HSet(ctx, seed+"hash", "b", "2", "a", "1")
			pipe.RPush(ctx, seed+"list", "l1", "l2", "l3")
			pipe.SAdd(ctx, seed+"set", "s2", "s1")
			pipe.ZAdd(ctx, seed+"zset", redis.Z{Score: 1.5, Member: "z1"}, redis.Z{Score: -2, Member: "z0"})
			if _, err := pipe.Exec(ctx); err != nil {
				t.Fatalf("seed data: %v", err)
			}
			if _, err := s.AddStreamEntry(ctx, seed+"stream", "2000-0", []HashEntry{{Field: "f", Value: "v"}}); err != nil {
				t.Fatal(err)
			}
			if err := client.PExpire(ctx, seed+"hash", 10*time.Minute).Err(); err != nil {
				t.Fatal(err)
			}
			hasJSON := s.HasJSON(ctx)
			jsonKey := seed + "json"
			if hasJSON {
				if err := client.Do(ctx, "JSON.SET", jsonKey, "$", `{"a":[1,2,3],"b":true}`).Err(); err != nil {
					t.Fatalf("seed RedisJSON key: %v", err)
				}
				if got := s.DisplayType("ReJSON-RL"); got != "json" {
					t.Fatalf("DisplayType(ReJSON-RL) = %q, want json", got)
				}
			} else if got := s.DisplayType("ReJSON-RL"); got != "ReJSON-RL" {
				t.Fatalf("DisplayType without module = %q", got)
			}

			keys := []string{
				seed + "string", seed + "hash", seed + "list", seed + "set",
				seed + "zset", seed + "stream",
			}
			if hasJSON {
				keys = append(keys, jsonKey)
			}
			doc, report, err := s.ReadExportKeys(ctx, keys)
			if err != nil {
				t.Fatalf("export: %v", err)
			}
			if len(report.Skipped) != 0 {
				t.Fatalf("export skipped = %+v", report.Skipped)
			}
			if len(doc.Keys) != len(keys) {
				t.Fatalf("export keys = %d, want %d", len(doc.Keys), len(keys))
			}
			for i := 1; i < len(doc.Keys); i++ {
				if doc.Keys[i-1].Key >= doc.Keys[i].Key {
					t.Fatalf("export keys not sorted: %s >= %s", doc.Keys[i-1].Key, doc.Keys[i].Key)
				}
			}
			data, err := EncodeExport(doc)
			if err != nil {
				t.Fatalf("encode: %v", err)
			}
			parsed, err := ParseExportDocument(data)
			if err != nil {
				t.Fatalf("parse exported doc: %v", err)
			}
			if _, err := client.Del(ctx, keys...).Result(); err != nil {
				t.Fatalf("delete before import: %v", err)
			}
			plan, err := s.PlanImport(ctx, parsed)
			if err != nil {
				t.Fatalf("plan import: %v", err)
			}
			for _, item := range plan {
				if item.Exists {
					t.Fatalf("plan sees existing key %q after delete", item.Key)
				}
			}
			res, err := s.ApplyImport(ctx, parsed, ImportOptions{})
			if err != nil {
				t.Fatalf("apply import: %v", err)
			}
			if res.Imported != len(parsed.Keys) || res.Skipped != 0 || res.Failed != 0 {
				t.Fatalf("import result = %+v", res)
			}
			if got, err := client.Get(ctx, seed+"string").Result(); err != nil || got != "hello" {
				t.Fatalf("imported string = %q, %v", got, err)
			}
			h, err := client.HGetAll(ctx, seed+"hash").Result()
			if err != nil || len(h) != 2 || h["a"] != "1" || h["b"] != "2" {
				t.Fatalf("imported hash = %+v, %v", h, err)
			}
			if ttl, err := client.PTTL(ctx, seed+"hash").Result(); err != nil || ttl <= 0 || ttl > 10*time.Minute {
				t.Fatalf("imported hash ttl = %v, %v", ttl, err)
			}
			lst, err := client.LRange(ctx, seed+"list", 0, -1).Result()
			if err != nil || len(lst) != 3 || lst[0] != "l1" || lst[2] != "l3" {
				t.Fatalf("imported list = %v, %v", lst, err)
			}
			w, err = s.LoadStreamWindow(ctx, seed+"stream", "", 100)
			if err != nil || len(w.Entries) != 1 || w.Entries[0].ID != "2000-0" {
				t.Fatalf("imported stream = %+v, %v", w, err)
			}
			if hasJSON {
				got, err := s.LoadJSON(ctx, jsonKey)
				if err != nil || !strings.Contains(got, `"b":true`) {
					t.Fatalf("imported JSON = %q, %v", got, err)
				}
				if err := s.SaveJSON(ctx, jsonKey, `{"updated":1}`); err != nil {
					t.Fatalf("save JSON: %v", err)
				}
				got, err = s.LoadJSON(ctx, jsonKey)
				if err != nil || !strings.Contains(got, `"updated"`) {
					t.Fatalf("saved JSON = %q, %v", got, err)
				}
			} else {
				// Without the module, a JSON key fails per key with a clear reason.
				jsonDoc := ExportDocument{Format: ExportFormat, Version: 1, Keys: []ExportKey{
					{Key: seed + "absent-json", Type: "json", Value: []byte(`{"a":1}`)},
				}}
				out, err := s.ApplyImport(ctx, jsonDoc, ImportOptions{})
				if err != nil {
					t.Fatalf("apply JSON-less import: %v", err)
				}
				if out.Failed != 1 || len(out.Items) != 1 || !strings.Contains(out.Items[0].Reason, "RedisJSON") {
					t.Fatalf("JSON-less import result = %+v", out)
				}
			}
		})
	}
}
