package redisdb

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/barats/keyline/internal/store"
	"github.com/redis/go-redis/v9"
)

// The integration suite runs against real servers (Redis 8 primary, Valkey
// secondary), env-gated per ADR 0006:
//
//	KEYLINE_INTEGRATION=1 go test ./internal/redisdb -run Integration
//
// Locally, scripts/dev-redis.sh starts the containers. Env:
//
//	KEYLINE_REDIS_ADDR    default 127.0.0.1:6379
//	KEYLINE_VALKEY_ADDR   default 127.0.0.1:6380
//	KEYLINE_AUTH_ADDR + KEYLINE_AUTH_PASSWORD   server with requirepass
//	KEYLINE_TLS_ADDR      TLS server (skip-verify profile path)
func integrationEnabled() bool { return os.Getenv("KEYLINE_INTEGRATION") == "1" }

func addrFromEnv(t *testing.T, env, fallback string) string {
	t.Helper()
	if v := os.Getenv(env); v != "" {
		return v
	}
	return fallback
}

func TestIntegrationRedis(t *testing.T) {
	if !integrationEnabled() {
		t.Skip("set KEYLINE_INTEGRATION=1 to run against real servers")
	}
	p := testProfile(addrFromEnv(t, "KEYLINE_REDIS_ADDR", "127.0.0.1:6379"))
	s := NewSession(p, nil)
	defer s.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := s.Connect(ctx, ""); err != nil {
		t.Fatalf("connect: %v", err)
	}
	c := s.Client()
	if err := c.Set(ctx, "keyline:integration", "ok", 0).Err(); err != nil {
		t.Fatalf("set: %v", err)
	}
	if got, err := c.Get(ctx, "keyline:integration").Result(); err != nil || got != "ok" {
		t.Fatalf("get = %q, %v", got, err)
	}
	info, err := c.Info(ctx, "server").Result()
	if err != nil {
		t.Fatalf("info: %v", err)
	}
	if !strings.Contains(info, "redis_version:") {
		t.Fatalf("INFO did not report redis_version: %.200s", info)
	}
	// DB selector groundwork: SELECT works on standalone servers.
	if err := c.Do(ctx, "SELECT", 2).Err(); err != nil {
		t.Fatalf("select db 2: %v", err)
	}
	if got, err := c.Do(ctx, "DBSIZE").Result(); err != nil {
		t.Fatalf("dbsize: %v", err)
	} else if got.(int64) != 0 {
		t.Logf("db 2 holds %d keys", got.(int64))
	}
}

func TestIntegrationValkey(t *testing.T) {
	if !integrationEnabled() {
		t.Skip("set KEYLINE_INTEGRATION=1 to run against real servers")
	}
	p := testProfile(addrFromEnv(t, "KEYLINE_VALKEY_ADDR", "127.0.0.1:6380"))
	s := NewSession(p, nil)
	defer s.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := s.Connect(ctx, ""); err != nil {
		t.Fatalf("connect: %v", err)
	}
	info, err := s.Client().Info(ctx, "server").Result()
	if err != nil {
		t.Fatalf("info: %v", err)
	}
	if !strings.Contains(info, "valkey_version:") {
		t.Fatalf("server did not report valkey_version: %.200s", info)
	}
	// Protocol drift check: RESP3 must work the same.
	if err := s.Client().Set(ctx, "keyline:integration", "ok", 0).Err(); err != nil {
		t.Fatalf("set: %v", err)
	}
}

func TestIntegrationAuthFailure(t *testing.T) {
	if !integrationEnabled() {
		t.Skip("set KEYLINE_INTEGRATION=1 to run against real servers")
	}
	authAddr := os.Getenv("KEYLINE_AUTH_ADDR")
	if authAddr == "" || os.Getenv("KEYLINE_AUTH_PASSWORD") == "" {
		t.Skip("set KEYLINE_AUTH_ADDR and KEYLINE_AUTH_PASSWORD to test auth")
	}
	// The right password connects.
	right := NewSession(testProfile(authAddr), nil)
	defer right.Close()
	if err := right.Connect(context.Background(), os.Getenv("KEYLINE_AUTH_PASSWORD")); err != nil {
		t.Fatalf("connect with the right password: %v", err)
	}
	// A wrong password produces the inline auth message.
	wrong := NewSession(testProfile(authAddr), nil)
	defer wrong.Close()
	err := wrong.Connect(context.Background(), "definitely-wrong")
	if err == nil || !strings.Contains(err.Error(), "authentication") {
		t.Fatalf("err = %v, want the friendly auth message", err)
	}
}

func TestIntegrationTLS(t *testing.T) {
	if !integrationEnabled() {
		t.Skip("set KEYLINE_INTEGRATION=1 to run against real servers")
	}
	tlsAddr := os.Getenv("KEYLINE_TLS_ADDR")
	if tlsAddr == "" {
		t.Skip("set KEYLINE_TLS_ADDR to test TLS (self-signed servers use the skip-verify profile path)")
	}
	p := testProfile(tlsAddr)
	p.TLS = store.TLS{Enabled: true, InsecureSkipVerify: true}
	s := NewSession(p, nil)
	defer s.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := s.Connect(ctx, ""); err != nil {
		t.Fatalf("connect over TLS: %v", err)
	}
	if _, err := s.Client().Ping(ctx).Result(); err != nil {
		t.Fatalf("ping: %v", err)
	}
}

func TestIntegrationTLSVerificationRejectsSelfSigned(t *testing.T) {
	if !integrationEnabled() {
		t.Skip("set KEYLINE_INTEGRATION=1 to run against real servers")
	}
	tlsAddr := os.Getenv("KEYLINE_TLS_ADDR")
	if tlsAddr == "" {
		t.Skip("set KEYLINE_TLS_ADDR to test TLS")
	}
	// Verification stays on: a self-signed cert must fail with the TLS
	// message, never silently connect.
	p := testProfile(tlsAddr)
	p.TLS = store.TLS{Enabled: true}
	s := NewSession(p, nil)
	defer s.Close()

	err := s.Connect(context.Background(), "")
	if err == nil {
		t.Fatal("connect succeeded against a self-signed certificate with verification on")
	}
	if !strings.Contains(err.Error(), "TLS") {
		t.Fatalf("err = %v, want a TLS message", err)
	}
}

// TestIntegrationScanPaging exercises cursor paging the way real servers
// page: COUNT is a hint, batches arrive one per scan, and load-more walks
// the cursor to exhaustion. miniredis cannot fake this (its SCAN returns
// everything at once), so it runs only against the real servers.
func TestIntegrationScanPaging(t *testing.T) {
	if !integrationEnabled() {
		t.Skip("set KEYLINE_INTEGRATION=1 to run against real servers")
	}
	p := testProfile(addrFromEnv(t, "KEYLINE_REDIS_ADDR", "127.0.0.1:6379"))
	s := NewSession(p, nil)
	defer s.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := s.Connect(ctx, ""); err != nil {
		t.Fatalf("connect: %v", err)
	}

	// Isolate on db 7 and clear it defensively.
	if err := s.RebindDB(7); err != nil {
		t.Fatalf("rebind to db 7: %v", err)
	}
	dbClient := s.Client()
	if err := dbClient.FlushDB(ctx).Err(); err != nil {
		t.Fatalf("flush: %v", err)
	}
	t.Cleanup(func() { _ = dbClient.FlushDB(context.Background()).Err() })

	pipe := s.Client().Pipeline()
	for i := 0; i < 1000; i++ {
		pipe.Set(ctx, fmt.Sprintf("page:%04d", i), "v", 0)
	}
	if _, err := pipe.Exec(ctx); err != nil {
		t.Fatalf("seed: %v", err)
	}

	ev, log := newLog()
	sc := NewScanner(s, ScannerOptions{Count: 300}, *ev)
	defer sc.Close()

	sc.Refresh()
	waitForIntegration(t, log.settled, "first batch did not settle")
	first := len(log.lastRows())
	if first == 0 || first >= 1000 {
		t.Fatalf("first batch = %d rows, want one page of a 1000-key keyspace", first)
	}

	for i := 0; i < 10 && sc.hasCursorNow(); i++ {
		before := log.rowUpdates()
		sc.LoadMore()
		waitForIntegration(t, func() bool { return log.settled() && log.rowUpdates() > before }, "load more did not settle")
	}
	if sc.hasCursorNow() {
		t.Fatal("cursor survived a full iteration")
	}
	if len(log.lastRows()) != 1000 {
		t.Fatalf("rows = %d, want all 1000", len(log.lastRows()))
	}
	if msg := log.lastError(); msg != "" {
		t.Fatalf("paging reported %q", msg)
	}
}

// TestIntegrationHundredKKeyspace is the milestone-2 bar (Tech_Design
// §13): a 100k+ keyspace scans and pages promptly. It measures the
// pipeline, not the UI frames; the owner's manual pass covers scrolling.
func TestIntegrationHundredKKeyspace(t *testing.T) {
	if !integrationEnabled() {
		t.Skip("set KEYLINE_INTEGRATION=1 to run against real servers")
	}
	if testing.Short() {
		t.Skip("short mode skips the 100k seeding")
	}
	p := testProfile(addrFromEnv(t, "KEYLINE_REDIS_ADDR", "127.0.0.1:6379"))
	s := NewSession(p, nil)
	defer s.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	if err := s.Connect(ctx, ""); err != nil {
		t.Fatalf("connect: %v", err)
	}

	if err := s.RebindDB(8); err != nil {
		t.Fatalf("rebind to db 8: %v", err)
	}
	dbClient := s.Client()
	if err := dbClient.FlushDB(ctx).Err(); err != nil {
		t.Fatalf("flush: %v", err)
	}
	t.Cleanup(func() { _ = dbClient.FlushDB(context.Background()).Err() })

	seedStart := time.Now()
	for base := 0; base < 100000; base += 1000 {
		pipe := s.Client().Pipeline()
		for i := base; i < base+1000; i++ {
			pipe.Set(ctx, fmt.Sprintf("app:%03d:item:%06d", i%50, i), "payload", 0)
		}
		if _, err := pipe.Exec(ctx); err != nil {
			t.Fatalf("seed at %d: %v", base, err)
		}
	}
	t.Logf("seeded 100k keys in %s", time.Since(seedStart))

	ev, log := newLog()
	sc := NewScanner(s, ScannerOptions{}, *ev)
	defer sc.Close()

	start := time.Now()
	sc.Refresh()
	waitForIntegration(t, log.settled, "first batch did not settle")
	t.Logf("first batch of %d rows in %s", len(log.lastRows()), time.Since(start))

	loaded := len(log.lastRows())
	start = time.Now()
	for i := 0; i < 50 && sc.hasCursorNow() && loaded < 10000; i++ {
		before := log.rowUpdates()
		sc.LoadMore()
		waitForIntegration(t, func() bool { return log.settled() && log.rowUpdates() > before }, "load more stalled")
		loaded = len(log.lastRows())
	}
	elapsed := time.Since(start)
	t.Logf("loaded %d rows via load-more in %s", loaded, elapsed)
	if loaded < 10000 {
		t.Fatalf("loaded only %d rows", loaded)
	}
	if elapsed > 10*time.Second {
		t.Fatalf("paging 10k rows took %s", elapsed)
	}
	if msg := log.lastError(); msg != "" {
		t.Fatalf("scale run reported %q", msg)
	}
}

// waitForIntegration polls cond for the integration suite's longer budget.
func waitForIntegration(t *testing.T, cond func() bool, msg string) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal(msg)
}

// TestIntegrationInspectorWindows drives the typed layer against real
// Redis 8 (RESP3): meta with OBJECT ENCODING and MEMORY USAGE, and
// HSCAN cursor paging that miniredis cannot exercise (its SCAN family
// returns everything per call).
func TestIntegrationInspectorWindows(t *testing.T) {
	if !integrationEnabled() {
		t.Skip("set KEYLINE_INTEGRATION=1 to run against real servers")
	}
	p := testProfile(addrFromEnv(t, "KEYLINE_REDIS_ADDR", "127.0.0.1:6379"))
	s := NewSession(p, nil)
	defer s.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := s.Connect(ctx, ""); err != nil {
		t.Fatalf("connect: %v", err)
	}
	if err := s.RebindDB(8); err != nil {
		t.Fatalf("rebind to db 8: %v", err)
	}
	c := s.Client()
	if err := c.FlushDB(ctx).Err(); err != nil {
		t.Fatalf("flush: %v", err)
	}
	t.Cleanup(func() { _ = c.FlushDB(context.Background()).Err() })

	// Seed: a 600-field hash (pages), a 1200-element list, a zset.
	pipe := c.Pipeline()
	for i := 0; i < 600; i++ {
		pipe.HSet(ctx, "big:hash", fmt.Sprintf("f%04d", i), fmt.Sprintf("v%d", i))
	}
	for i := 0; i < 1200; i++ {
		pipe.RPush(ctx, "big:list", fmt.Sprintf("e%d", i))
	}
	pipe.ZAdd(ctx, "scores", redis.Z{Score: 1.5, Member: "m1"}, redis.Z{Score: -2, Member: "m0"})
	pipe.Expire(ctx, "big:hash", 10*time.Minute)
	if _, err := pipe.Exec(ctx); err != nil {
		t.Fatalf("seed: %v", err)
	}

	meta, err := s.LoadMeta(ctx, "big:hash")
	if err != nil {
		t.Fatalf("meta: %v", err)
	}
	if meta.Type != "hash" || meta.Total != 600 {
		t.Fatalf("meta = %+v", meta)
	}
	if meta.Encoding == "" {
		t.Fatal("OBJECT ENCODING empty on Redis 8")
	}
	if meta.MemoryUsage <= 0 {
		t.Fatalf("memory usage = %d, want bytes", meta.MemoryUsage)
	}
	if !meta.TTLKnown || meta.TTL <= 0 {
		t.Fatalf("ttl known = %v value = %v, want ~10m", meta.TTLKnown, meta.TTL)
	}

	w, err := s.LoadWindow(ctx, "big:hash", "hash", 0, 0)
	if err != nil {
		t.Fatalf("first window: %v", err)
	}
	// COUNT is a hint: the window accumulates to at least 500 entries,
	// with page overshoot depending on the server's scan buckets.
	if len(w.Hash) < InspectorWindowSize || !w.HasMore || w.Cursor == 0 {
		t.Fatalf("first window: %d entries more=%v cursor=%d", len(w.Hash), w.HasMore, w.Cursor)
	}
	w2, err := s.LoadWindow(ctx, "big:hash", "hash", w.Cursor, 0)
	if err != nil {
		t.Fatalf("second window: %v", err)
	}
	if len(w.Hash)+len(w2.Hash) != 600 || w2.HasMore {
		t.Fatalf("paged windows = %d + %d, more=%v", len(w.Hash), len(w2.Hash), w2.HasMore)
	}

	lw, err := s.LoadWindow(ctx, "big:list", "list", 0, 500)
	if err != nil {
		t.Fatalf("list window: %v", err)
	}
	if len(lw.List) != InspectorWindowSize || lw.List[0].Index != 500 {
		t.Fatalf("list window = %d entries at %d", len(lw.List), lw.List[0].Index)
	}

	zw, err := s.LoadWindow(ctx, "scores", "zset", 0, 0)
	if err != nil {
		t.Fatalf("zset window: %v", err)
	}
	if len(zw.ZSet) != 2 || zw.ZSet[0].Member != "m0" {
		t.Fatalf("zset window = %+v, want m0 before m1", zw.ZSet)
	}
}
