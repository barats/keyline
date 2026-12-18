package redisdb

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	miniserver "github.com/alicebob/miniredis/v2/server"
)

func TestParseReplicationInfo(t *testing.T) {
	master := ParseReplicationInfo("# Replication\r\nrole:master\r\nconnected_slaves:2\r\nslave0:ip=10.0.0.2,port=6379,state=online,offset=10,lag=0\r\nslave1:ip=10.0.0.3,port=6379,state=online,offset=10,lag=0\r\nmaster_failover_state:no-failover\r\nmaster_replid:abc\r\n")
	if !master.Available || master.Role != "master" || master.Replicas != 2 || master.IsReplica() {
		t.Fatalf("master = %+v", master)
	}
	if master.Primary != "" || master.LinkKnown {
		t.Fatalf("master primary/link = %q/%v", master.Primary, master.LinkKnown)
	}

	// Replica: master_port before master_host and link down.
	replica := ParseReplicationInfo("role:slave\r\nmaster_host:10.0.1.9\r\nmaster_port:6380\r\nmaster_link_status:down\r\n")
	if replica.Role != "slave" || !replica.IsReplica() || replica.Primary != "10.0.1.9:6380" {
		t.Fatalf("replica = %+v", replica)
	}
	if !replica.LinkKnown || replica.LinkUp {
		t.Fatalf("replica link = known:%v up:%v, want known/down", replica.LinkKnown, replica.LinkUp)
	}

	// master_port arrives before master_host in this payload.
	reversed := ParseReplicationInfo("role:replica\r\nmaster_port:6381\r\nmaster_host:primary.local\r\nmaster_link_status:up\r\n")
	if reversed.Role != "replica" || !reversed.IsReplica() || reversed.Primary != "primary.local:6381" {
		t.Fatalf("reversed = %+v", reversed)
	}
	if !reversed.LinkKnown || !reversed.LinkUp {
		t.Fatalf("reversed link = %+v", reversed)
	}

	// connected_slaves absent: count slaveN lines.
	fallback := ParseReplicationInfo("role:master\r\nslave0:ip=a\r\nslave2:ip=b\r\n")
	if fallback.Replicas != 2 {
		t.Fatalf("fallback replicas = %d, want 2", fallback.Replicas)
	}

	if none := ParseReplicationInfo("# nothing here\r\n"); none.Available || none.Role != "" {
		t.Fatalf("empty info = %+v, want unavailable zero", none)
	}
}

func TestParseMemoryInfo(t *testing.T) {
	info := ParseMemoryInfo("# Memory\r\nused_memory:1048576\r\nused_memory_human:1.00M\r\nmaxmemory:0\r\nmaxmemory_policy:noeviction\r\nmem_fragmentation_ratio:1.25\r\n")
	if !info.Available || info.UsedMemory != 1048576 || info.MaxMemory != 0 || info.MaxMemoryPolicy != "noeviction" || info.FragmentationRatio != 1.25 {
		t.Fatalf("memory info = %+v", info)
	}
	if empty := ParseMemoryInfo("# Memory\r\n"); empty.Available {
		t.Fatalf("empty memory info should be unavailable: %+v", empty)
	}
}

func TestParseSlowLogReplyShapes(t *testing.T) {
	reply := []any{
		[]any{int64(14), int64(1700000000), int64(2500), []any{"GET", "secret-token"}, "127.0.0.1:5555", "app"},
		[]any{"15", "1700000001", "300", []any{"SET", "k", "v"}, nil, ""},
	}
	entries := parseSlowLog(reply)
	if len(entries) != 2 {
		t.Fatalf("entries = %d, want 2", len(entries))
	}
	e := entries[0]
	if e.ID != 14 || !e.Timestamp.Equal(time.Unix(1700000000, 0)) || e.Duration != 2500*time.Microsecond {
		t.Fatalf("entry header = %+v", e)
	}
	if strings.Join(e.Args, " ") != "GET secret-token" || e.ClientAddr != "127.0.0.1:5555" || e.ClientName != "app" {
		t.Fatalf("entry body = %+v", e)
	}
	if entries[1].ID != 15 || entries[1].Duration != 300*time.Microsecond || entries[1].ClientAddr != "" {
		t.Fatalf("second entry = %+v", entries[1])
	}
}

func TestSlowLogCommandsAndConfigDenial(t *testing.T) {
	s, mr := newTestSession(t)
	ctx := context.Background()
	var resetCalls atomic.Int64
	mr.Server().SetPreHook(func(p *miniserver.Peer, cmd string, args ...string) bool {
		switch strings.ToUpper(cmd) {
		case "SLOWLOG":
			sub := strings.ToUpper(strings.Join(args, " "))
			switch {
			case strings.HasPrefix(sub, "GET"):
				p.WriteRaw("*1\r\n*6\r\n:7\r\n:1700000000\r\n:1500\r\n*2\r\n$3\r\nGET\r\n$6\r\nsecret\r\n$14\r\n127.0.0.1:6379\r\n$3\r\napp\r\n")
			case sub == "LEN":
				p.WriteInt(42)
			case sub == "RESET":
				resetCalls.Add(1)
				p.WriteOK()
			default:
				p.WriteError("ERR unknown subcommand")
			}
			return true
		case "CONFIG":
			p.WriteError("NOPERM this user has no permissions to run the 'config|get' command")
			return true
		}
		return false
	})
	page, err := s.SlowLog(ctx, 128)
	if err != nil {
		t.Fatalf("slow log: %v", err)
	}
	if page.Total != 42 || len(page.Entries) != 1 || page.Entries[0].ID != 7 {
		t.Fatalf("page = %+v", page)
	}
	if strings.Join(page.Entries[0].Args, " ") != "GET secret" {
		t.Fatalf("args = %v", page.Entries[0].Args)
	}
	if page.Config.Available {
		t.Fatalf("denied CONFIG should leave config unavailable: %+v", page.Config)
	}
	if err := s.SlowLogReset(ctx); err != nil {
		t.Fatalf("reset: %v", err)
	}
	if resetCalls.Load() != 1 {
		t.Fatalf("reset calls = %d, want 1", resetCalls.Load())
	}
}

func TestSlowLogConfigVisibleWhenAllowed(t *testing.T) {
	s, mr := newTestSession(t)
	mr.Server().SetPreHook(func(p *miniserver.Peer, cmd string, args ...string) bool {
		switch strings.ToUpper(cmd) {
		case "SLOWLOG":
			if strings.EqualFold(args[0], "GET") {
				p.WriteRaw("*0\r\n")
			} else {
				p.WriteInt(0)
			}
			return true
		case "CONFIG":
			p.WriteRaw("*4\r\n$23\r\nslowlog-log-slower-than\r\n$6\r\n100000\r\n$15\r\nslowlog-max-len\r\n$3\r\n128\r\n")
			return true
		}
		return false
	})
	page, err := s.SlowLog(context.Background(), 0)
	if err != nil {
		t.Fatalf("slow log: %v", err)
	}
	if !page.Config.Available || page.Config.ThresholdMS != "100000" || page.Config.MaxLen != "128" {
		t.Fatalf("config = %+v", page.Config)
	}
}

func TestMemoryScanHonorsDBAndCaps(t *testing.T) {
	s, mr := newTestSession(t)
	ctx := context.Background()
	if err := mr.Set("str", "hello"); err != nil {
		t.Fatal(err)
	}
	mr.HSet("hash", "f1", "v1", "f2", "v2")
	if _, err := mr.RPush("list", "a", "b", "c"); err != nil {
		t.Fatal(err)
	}
	if _, err := mr.SAdd("set", "x", "y"); err != nil {
		t.Fatal(err)
	}
	if _, err := mr.ZAdd("zset", 1, "one"); err != nil {
		t.Fatal(err)
	}
	if _, err := mr.XAdd("stream", "1-1", []string{"k", "v"}); err != nil {
		t.Fatal(err)
	}
	if err := mr.DB(1).Set("other", "zz"); err != nil {
		t.Fatal(err)
	}

	// Explicit DB 1 uses a scoped client and never sees DB 0's keys.
	res, err := s.ScanMemory(ctx, MemoryScanOptions{DB: 1, Chunk: 2})
	if err != nil {
		t.Fatalf("scan db 1: %v", err)
	}
	if res.Total != 1 || len(res.Keys) != 1 || res.Keys[0].Key != "other" || res.Keys[0].Type != "string" {
		t.Fatalf("db 1 scan = %+v", res)
	}
	if res.Keys[0].Bytes <= 0 {
		t.Fatalf("db 1 memory usage = %d, want > 0", res.Keys[0].Bytes)
	}
	if len(res.Collections) != 1 || res.Collections[0].Key != "other" || res.Collections[0].Elements != 2 {
		t.Fatalf("db 1 collections = %+v", res.Collections)
	}
	if res.MemoryUnsupported {
		t.Fatalf("miniredis supports MEMORY USAGE: %+v", res)
	}

	// DB 0 with a key cap: partial, progress reported, top 100 cap.
	var progress []int
	res, err = s.ScanMemory(ctx, MemoryScanOptions{DB: 0, Cap: 2, Chunk: 1, Progress: func(n int) { progress = append(progress, n) }})
	if err != nil {
		t.Fatalf("scan cap: %v", err)
	}
	if !res.Partial || len(res.Keys) != 2 || res.Total != 2 {
		t.Fatalf("capped scan = %+v", res)
	}
	if len(progress) != 2 || progress[1] != 2 {
		t.Fatalf("progress = %v, want [1 2]", progress)
	}
	for i := 1; i < len(res.Keys); i++ {
		if res.Keys[i-1].Bytes < res.Keys[i].Bytes {
			t.Fatalf("keys not sorted by memory: %+v", res.Keys)
		}
	}
	for i := 1; i < len(res.Collections); i++ {
		if res.Collections[i-1].Elements < res.Collections[i].Elements {
			t.Fatalf("collections not sorted by size: %+v", res.Collections)
		}
	}
	for _, c := range res.Collections {
		want := map[string]int64{"string": 5, "hash": 2, "list": 3, "set": 2, "zset": 1, "stream": 1}[c.Type]
		if want == 0 {
			t.Fatalf("unexpected collection type: %+v", c)
		}
	}
}

func TestMemoryScanUnsupportedDegrades(t *testing.T) {
	mr := miniredis.RunT(t)
	if err := mr.Set("a", "hello"); err != nil {
		t.Fatal(err)
	}
	mr.HSet("h", "f", "v")
	mr.Server().SetPreHook(func(p *miniserver.Peer, cmd string, args ...string) bool {
		if strings.EqualFold(cmd, "MEMORY") && len(args) > 0 && strings.EqualFold(args[0], "USAGE") {
			p.WriteError("ERR unknown command 'memory|usage'")
			return true
		}
		return false
	})
	s := NewSession(testProfile(mr.Addr()), nil)
	t.Cleanup(s.Close)
	if err := s.Connect(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	res, err := s.ScanMemory(context.Background(), MemoryScanOptions{DB: 0})
	if err != nil {
		t.Fatalf("scan with unsupported MEMORY USAGE should degrade, not fail: %v", err)
	}
	if !res.MemoryUnsupported {
		t.Fatalf("MemoryUnsupported = false, want true: %+v", res)
	}
	if len(res.Keys) != 0 {
		t.Fatalf("keys = %+v, want none when usage unavailable", res.Keys)
	}
	if len(res.Collections) != 2 {
		t.Fatalf("collections = %+v, want counts despite unavailable usage", res.Collections)
	}
}

func TestMemoryScanCanceledContext(t *testing.T) {
	s, mr := newTestSession(t)
	if err := mr.Set("a", "1"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.ScanMemory(ctx, MemoryScanOptions{DB: 0}); err == nil {
		t.Fatal("canceled context should fail the scan")
	}
}

func TestReplicationRefreshCachesAndDropsOnClose(t *testing.T) {
	s, mr := newTestSession(t)
	mr.Server().SetPreHook(func(p *miniserver.Peer, cmd string, args ...string) bool {
		if strings.EqualFold(cmd, "INFO") && len(args) > 0 && strings.EqualFold(args[0], "replication") {
			p.WriteBulk("role:master\r\nconnected_slaves:3\r\n")
			return true
		}
		return false
	})
	if _, ok := s.CachedReplication(); ok {
		t.Fatal("cached replication before first read should be unknown")
	}
	info, err := s.RefreshReplication(context.Background())
	if err != nil {
		t.Fatalf("refresh replication: %v", err)
	}
	if !info.Available || info.Replicas != 3 {
		t.Fatalf("replication = %+v", info)
	}
	cached, ok := s.CachedReplication()
	if !ok || cached.Replicas != 3 {
		t.Fatalf("cached = %+v ok=%v", cached, ok)
	}
	mr.Close()
	s.Close()
	if _, ok := s.CachedReplication(); ok {
		t.Fatal("closing the session should drop cached replication")
	}
}

func TestPubSubRoundTripAndCleanup(t *testing.T) {
	s, mr := newTestSession(t)
	ctx := context.Background()
	if _, err := s.Subscribe(ctx, nil, nil, nil, nil); err == nil {
		t.Fatal("subscribe with no channel or pattern should fail")
	}

	msgs := make(chan PubSubMessage, 8)
	errs := make(chan string, 4)
	sub, err := s.Subscribe(ctx, []string{"news"}, nil, func(m PubSubMessage) { msgs <- m }, func(e string) { errs <- e })
	if err != nil {
		t.Fatalf("subscribe: %v", err)
	}
	if n, err := s.Publish(ctx, "news", "hello"); err != nil || n < 1 {
		t.Fatalf("publish = %d, %v", n, err)
	}
	select {
	case m := <-msgs:
		if m.Kind != "message" || m.Channel != "news" || m.Payload != "hello" {
			t.Fatalf("message = %+v", m)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no message delivered")
	}
	// Idempotent close: Done closes and onError is not called for a
	// deliberate close.
	sub.Close()
	sub.Close()
	select {
	case <-sub.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("subscriber goroutine did not exit on close")
	}
	select {
	case e := <-errs:
		t.Fatalf("deliberate close reported error %q", e)
	default:
	}

	// Pattern subscription.
	pmsgs := make(chan PubSubMessage, 4)
	psub, err := s.Subscribe(ctx, nil, []string{"events.*"}, func(m PubSubMessage) { pmsgs <- m }, nil)
	if err != nil {
		t.Fatalf("psubscribe: %v", err)
	}
	defer psub.Close()
	if n, err := s.Publish(ctx, "events.one", "p"); err != nil || n < 1 {
		t.Fatalf("publish pattern = %d, %v", n, err)
	}
	select {
	case m := <-pmsgs:
		if m.Kind != "pmessage" || m.Pattern != "events.*" || m.Channel != "events.one" || m.Payload != "p" {
			t.Fatalf("pattern message = %+v", m)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no pattern message delivered")
	}

	// Dropped connection: reports inline error and closes Done, no
	// auto-reconnect.
	derr := make(chan string, 1)
	dsub, err := s.Subscribe(ctx, []string{"news"}, nil, nil, func(e string) { derr <- e })
	if err != nil {
		t.Fatalf("subscribe for drop: %v", err)
	}
	defer dsub.Close()
	mr.Close()
	select {
	case e := <-derr:
		if e == "" {
			t.Fatal("empty error for dropped connection")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("dropped subscriber did not report an error")
	}
	select {
	case <-dsub.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("dropped subscriber goroutine did not exit")
	}
}

func TestMemoryInfoSession(t *testing.T) {
	s, mr := newTestSession(t)
	mr.Server().SetPreHook(func(p *miniserver.Peer, cmd string, args ...string) bool {
		if strings.EqualFold(cmd, "INFO") && len(args) > 0 && strings.EqualFold(args[0], "memory") {
			p.WriteBulk("used_memory:2048\r\nmaxmemory:4096\r\nmaxmemory_policy:allkeys-lru\r\nmem_fragmentation_ratio:1.5\r\n")
			return true
		}
		return false
	})
	info, err := s.MemoryInfo(context.Background())
	if err != nil {
		t.Fatalf("memory info: %v", err)
	}
	if !info.Available || info.UsedMemory != 2048 || info.MaxMemory != 4096 || info.MaxMemoryPolicy != "allkeys-lru" || info.FragmentationRatio != 1.5 {
		t.Fatalf("memory info = %+v", info)
	}
}
