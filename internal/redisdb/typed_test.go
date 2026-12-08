package redisdb

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
)

// newTestSession opens a session against a fresh miniredis.
func newTestSession(t *testing.T) (*Session, *miniredis.Miniredis) {
	t.Helper()
	mr := miniredis.RunT(t)
	s := NewSession(testProfile(mr.Addr()), nil)
	t.Cleanup(s.Close)
	if err := s.Connect(context.Background(), ""); err != nil {
		t.Fatalf("connect: %v", err)
	}
	return s, mr
}

func TestLoadMetaPerType(t *testing.T) {
	s, mr := newTestSession(t)
	ctx := context.Background()

	if err := mr.Set("str", "hello"); err != nil {
		t.Fatal(err)
	}
	mr.HSet("hash", "f1", "v1", "f2", "v2")
	_, _ = mr.RPush("list", "a", "b", "c")
	_, _ = mr.SAdd("set", "x", "y")
	_, _ = mr.ZAdd("zset", 1, "one")
	_, _ = mr.ZAdd("zset", 2, "two")
	_, _ = mr.XAdd("stream", "1-1", []string{"k", "v"})

	for _, tc := range []struct {
		key, typ string
		total    int64
	}{
		{"str", "string", 5},
		{"hash", "hash", 2},
		{"list", "list", 3},
		{"set", "set", 2},
		{"zset", "zset", 2},
		{"stream", "stream", 1},
	} {
		meta, err := s.LoadMeta(ctx, tc.key)
		if err != nil {
			t.Fatalf("%s: load meta: %v", tc.key, err)
		}
		if meta.Type != tc.typ {
			t.Errorf("%s: type = %q, want %q", tc.key, meta.Type, tc.typ)
		}
		if meta.Total != tc.total {
			t.Errorf("%s: total = %d, want %d", tc.key, meta.Total, tc.total)
		}
		if !meta.NoExpiry {
			t.Errorf("%s: NoExpiry = false, want true for a key without TTL", tc.key)
		}
		// miniredis implements MEMORY USAGE; OBJECT ENCODING arrives
		// degraded to "" on servers without it.
		if meta.MemoryUsage <= 0 {
			t.Errorf("%s: memory usage = %d, want bytes", tc.key, meta.MemoryUsage)
		}
	}
}

func TestLoadMetaMissingKey(t *testing.T) {
	s, _ := newTestSession(t)
	meta, err := s.LoadMeta(context.Background(), "gone")
	if err != nil {
		t.Fatalf("load meta: %v", err)
	}
	if !meta.Missing || meta.Type != "none" {
		t.Fatalf("meta = %+v, want a missing key", meta)
	}
}

func TestLoadMetaTTL(t *testing.T) {
	s, mr := newTestSession(t)
	ctx := context.Background()

	if err := mr.Set("exp", "v"); err != nil {
		t.Fatal(err)
	}
	mr.SetTTL("exp", 90*time.Second)
	meta, err := s.LoadMeta(ctx, "exp")
	if err != nil {
		t.Fatalf("load meta: %v", err)
	}
	if !meta.TTLKnown || meta.TTL <= 0 || meta.TTL > 91*time.Second {
		t.Fatalf("ttl = %v known=%v, want ~90s", meta.TTL, meta.TTLKnown)
	}

	if err := s.PersistKey(ctx, "exp"); err != nil {
		t.Fatalf("persist: %v", err)
	}
	meta, err = s.LoadMeta(ctx, "exp")
	if err != nil {
		t.Fatalf("load meta after persist: %v", err)
	}
	if !meta.NoExpiry {
		t.Fatalf("NoExpiry = false after PERSIST")
	}
}

func TestLoadWindowString(t *testing.T) {
	s, mr := newTestSession(t)
	ctx := context.Background()

	if err := mr.Set("k", "a value"); err != nil {
		t.Fatal(err)
	}
	w, err := s.LoadWindow(ctx, "k", "string", 0, 0)
	if err != nil {
		t.Fatalf("load window: %v", err)
	}
	if w.String != "a value" || w.HasMore {
		t.Fatalf("window = %+v", w)
	}
}

func TestLoadWindowMissingKeys(t *testing.T) {
	s, _ := newTestSession(t)
	ctx := context.Background()

	for _, typ := range []string{"string", "hash", "list", "set", "zset"} {
		w, err := s.LoadWindow(ctx, "gone", typ, 0, 0)
		if err != nil {
			t.Fatalf("%s: load window: %v", typ, err)
		}
		if w.HasMore {
			t.Fatalf("%s: window of a missing key reports more", typ)
		}
	}
}

// miniredis answers HSCAN with everything at once (no COUNT paging, as
// with SCAN), so the cursor-paging path runs in the integration suite;
// here the one-page case must still come back complete.
func TestLoadWindowHashSinglePage(t *testing.T) {
	s, mr := newTestSession(t)
	ctx := context.Background()

	flat := make([]string, 0, 1200)
	for i := 0; i < 600; i++ {
		flat = append(flat, fmt.Sprintf("f%04d", i), fmt.Sprintf("v%d", i))
	}
	mr.HSet("big", flat...)

	w, err := s.LoadWindow(ctx, "big", "hash", 0, 0)
	if err != nil {
		t.Fatalf("load window: %v", err)
	}
	if len(w.Hash) != 600 || w.HasMore || w.Cursor != 0 {
		t.Fatalf("window: %d entries, more=%v cursor=%d", len(w.Hash), w.HasMore, w.Cursor)
	}
	if w.Total != 600 {
		t.Fatalf("total = %d, want 600", w.Total)
	}
	for _, e := range w.Hash {
		if !strings.HasPrefix(e.Field, "f") || e.Value == "" {
			t.Fatalf("entry = %+v", e)
		}
	}
}

func TestLoadWindowListPaging(t *testing.T) {
	s, mr := newTestSession(t)
	ctx := context.Background()

	vals := make([]string, 1200)
	for i := range vals {
		vals[i] = fmt.Sprintf("e%d", i)
	}
	_, _ = mr.RPush("list", vals...)

	w, err := s.LoadWindow(ctx, "list", "list", 0, 0)
	if err != nil {
		t.Fatalf("first window: %v", err)
	}
	if len(w.List) != InspectorWindowSize || !w.HasMore || w.Offset != InspectorWindowSize {
		t.Fatalf("first window: %d entries offset=%d more=%v", len(w.List), w.Offset, w.HasMore)
	}
	if w.List[0].Index != 0 || w.List[0].Value != "e0" {
		t.Fatalf("first entry = %+v", w.List[0])
	}

	w2, err := s.LoadWindow(ctx, "list", "list", 0, w.Offset)
	if err != nil {
		t.Fatalf("second window: %v", err)
	}
	if len(w2.List) != InspectorWindowSize || w2.List[0].Index != 500 || w2.List[0].Value != "e500" {
		t.Fatalf("second window first = %+v (%d entries)", w2.List[0], len(w2.List))
	}

	w3, err := s.LoadWindow(ctx, "list", "list", 0, w2.Offset)
	if err != nil {
		t.Fatalf("third window: %v", err)
	}
	if len(w3.List) != 200 || w3.HasMore {
		t.Fatalf("third window: %d entries, more=%v", len(w3.List), w3.HasMore)
	}
	if w3.List[len(w3.List)-1].Value != "e1199" {
		t.Fatalf("last entry = %+v", w3.List[len(w3.List)-1])
	}
}

func TestLoadWindowSet(t *testing.T) {
	s, mr := newTestSession(t)
	ctx := context.Background()

	for i := 0; i < 300; i++ {
		_, _ = mr.SAdd("set", fmt.Sprintf("m%04d", i))
	}
	w, err := s.LoadWindow(ctx, "set", "set", 0, 0)
	if err != nil {
		t.Fatalf("load window: %v", err)
	}
	if len(w.Set) != 300 || w.HasMore {
		t.Fatalf("window: %d members, more=%v", len(w.Set), w.HasMore)
	}
	if w.Total != 300 {
		t.Fatalf("total = %d, want 300", w.Total)
	}
}

func TestLoadWindowZSetSorted(t *testing.T) {
	s, mr := newTestSession(t)
	ctx := context.Background()

	for _, z := range []struct {
		m string
		s float64
	}{{"c", 3}, {"a", 1}, {"b", 2}, {"neg", -1.5}} {
		if _, err := mr.ZAdd("z", z.s, z.m); err != nil {
			t.Fatalf("zadd: %v", err)
		}
	}
	w, err := s.LoadWindow(ctx, "z", "zset", 0, 0)
	if err != nil {
		t.Fatalf("load window: %v", err)
	}
	if len(w.ZSet) != 4 {
		t.Fatalf("%d entries, want 4", len(w.ZSet))
	}
	sorted := append([]ZSetEntry{}, w.ZSet...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].Score < sorted[j].Score })
	for i := range sorted {
		if w.ZSet[i] != sorted[i] {
			t.Fatalf("window not sorted by score: %+v", w.ZSet)
		}
	}
}

func TestLoadWindowStreamPlaceholder(t *testing.T) {
	s, mr := newTestSession(t)
	ctx := context.Background()

	_, _ = mr.XAdd("st", "1-1", []string{"k", "v"})
	w, err := s.LoadWindow(ctx, "st", "stream", 0, 0)
	if err != nil {
		t.Fatalf("load window: %v", err)
	}
	if w.Total != 1 || w.HasMore {
		t.Fatalf("stream window = %+v, want XLEN with no entries", w)
	}
}

func TestLoadWindowUnknownType(t *testing.T) {
	s, _ := newTestSession(t)
	_, err := s.LoadWindow(context.Background(), "k", "module-type", 0, 0)
	if err == nil || !strings.Contains(err.Error(), "module-type") {
		t.Fatalf("err = %v, want an unsupported-type message", err)
	}
}

func TestLoadWindowClosedSession(t *testing.T) {
	s, _ := newTestSession(t)
	s.Close()
	_, err := s.LoadWindow(context.Background(), "k", "string", 0, 0)
	if err == nil || !strings.Contains(err.Error(), "closed") {
		t.Fatalf("err = %v, want a closed-session message", err)
	}
}

func TestSetStringKeepsTTL(t *testing.T) {
	s, mr := newTestSession(t)
	ctx := context.Background()

	if err := mr.Set("k", "old"); err != nil {
		t.Fatal(err)
	}
	mr.SetTTL("k", time.Minute)
	if err := s.SetString(ctx, "k", "new"); err != nil {
		t.Fatalf("set string: %v", err)
	}
	got, _ := mr.Get("k")
	if got != "new" {
		t.Fatalf("value = %q, want new", got)
	}
	ttl := mr.TTL("k")
	if ttl <= 0 {
		t.Fatalf("TTL = %v, want it kept", ttl)
	}
}

func TestHashFieldEdits(t *testing.T) {
	s, mr := newTestSession(t)
	ctx := context.Background()

	mr.HSet("h", "keep", "1")

	if err := s.HSetField(ctx, "h", "f", "first"); err != nil {
		t.Fatalf("add field: %v", err)
	}
	if err := s.HSetField(ctx, "h", "f", "second"); err != nil {
		t.Fatalf("update field: %v", err)
	}
	if v := mr.HGet("h", "f"); v != "second" {
		t.Fatalf("field = %q, want second", v)
	}
	if err := s.HDelFields(ctx, "h", "f"); err != nil {
		t.Fatalf("delete field: %v", err)
	}
	if v := mr.HGet("h", "f"); v != "" {
		t.Fatalf("field survived HDEL: %q", v)
	}
	if v := mr.HGet("h", "keep"); v != "1" {
		t.Fatalf("other field = %q, want 1", v)
	}
}

func TestListEdits(t *testing.T) {
	s, mr := newTestSession(t)
	ctx := context.Background()

	_, _ = mr.RPush("l", "a", "b", "c")

	if err := s.ListSet(ctx, "l", 1, "B"); err != nil {
		t.Fatalf("lset: %v", err)
	}
	if v, _ := mr.List("l"); v[1] != "B" {
		t.Fatalf("lset result = %v", v)
	}
	if err := s.ListSet(ctx, "l", 9, "x"); err == nil {
		t.Fatal("out-of-range LSET succeeded")
	}

	if err := s.ListPush(ctx, "l", "head", true); err != nil {
		t.Fatalf("lpush: %v", err)
	}
	if err := s.ListPush(ctx, "l", "tail", false); err != nil {
		t.Fatalf("rpush: %v", err)
	}
	if v, _ := mr.List("l"); len(v) != 5 || v[0] != "head" || v[4] != "tail" {
		t.Fatalf("pushes = %v", v)
	}

	if err := s.ListRemove(ctx, "l", "B"); err != nil {
		t.Fatalf("lrem: %v", err)
	}
	if v, _ := mr.List("l"); len(v) != 4 {
		t.Fatalf("after LREM = %v", v)
	}

	if err := s.ListPop(ctx, "l", true); err != nil {
		t.Fatalf("lpop: %v", err)
	}
	if err := s.ListPop(ctx, "l", false); err != nil {
		t.Fatalf("rpop: %v", err)
	}
	if v, _ := mr.List("l"); len(v) != 2 {
		t.Fatalf("len = %d, want 2", len(v))
	}
	for _, head := range []bool{true, true, true} {
		// The last pop answers nil: an emptied or missing list is not
		// an error (redis.Nil swallowed).
		if err := s.ListPop(ctx, "l", head); err != nil {
			t.Fatalf("pop on emptied list: %v", err)
		}
	}
}

func TestSetEdits(t *testing.T) {
	s, mr := newTestSession(t)
	ctx := context.Background()

	if err := s.SetAdd(ctx, "s", "a", "b"); err != nil {
		t.Fatalf("sadd: %v", err)
	}
	if !mr.Exists("s") {
		t.Fatal("SADD did not create the key")
	}
	if err := s.SetAdd(ctx, "s", "a"); err != nil {
		t.Fatalf("re-add: %v", err)
	}
	if n, _ := mr.SCard("s"); n != 2 {
		t.Fatalf("card = %d, want 2", n)
	}
	if err := s.SetRemove(ctx, "s", "b"); err != nil {
		t.Fatalf("srem: %v", err)
	}
	if err := s.SetRemove(ctx, "s", "missing"); err != nil {
		t.Fatalf("srem missing member: %v", err)
	}
}

func TestZSetEdits(t *testing.T) {
	s, mr := newTestSession(t)
	ctx := context.Background()

	if err := s.ZSetAdd(ctx, "z", "m", 1.5); err != nil {
		t.Fatalf("zadd: %v", err)
	}
	if score, _ := mr.ZScore("z", "m"); score != 1.5 {
		t.Fatalf("score = %v, want 1.5", score)
	}
	if err := s.ZSetAdd(ctx, "z", "m", -2); err != nil {
		t.Fatalf("zadd update: %v", err)
	}
	if score, _ := mr.ZScore("z", "m"); score != -2 {
		t.Fatalf("updated score = %v, want -2", score)
	}
	if err := s.ZSetRemove(ctx, "z", "m"); err != nil {
		t.Fatalf("zrem: %v", err)
	}
	// Removing the last member deletes the key.
	if members, err := mr.ZMembers("z"); err == nil && len(members) != 0 {
		t.Fatalf("members = %v, want none", members)
	}
}

func TestKeyOps(t *testing.T) {
	s, mr := newTestSession(t)
	ctx := context.Background()

	if err := mr.Set("a", "1"); err != nil {
		t.Fatal(err)
	}
	if err := mr.Set("b", "2"); err != nil {
		t.Fatal(err)
	}

	exists, err := s.KeyExists(ctx, "a")
	if err != nil || !exists {
		t.Fatalf("KeyExists(a) = %v, %v", exists, err)
	}

	if err := s.RenameKey(ctx, "a", "b"); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("rename onto existing = %v, want a collision error", err)
	}
	if err := s.RenameKey(ctx, "a", "c"); err != nil {
		t.Fatalf("rename: %v", err)
	}
	if v, _ := mr.Get("c"); v != "1" {
		t.Fatalf("renamed key value = %q", v)
	}

	if err := s.ExpireKey(ctx, "c", 30*time.Second); err != nil {
		t.Fatalf("expire: %v", err)
	}
	if ttl := mr.TTL("c"); ttl <= 0 {
		t.Fatalf("TTL = %v, want ~30s", ttl)
	}
	if err := s.PersistKey(ctx, "c"); err != nil {
		t.Fatalf("persist: %v", err)
	}
	if ttl := mr.TTL("c"); ttl != 0 {
		t.Fatalf("TTL after persist = %v, want 0", ttl)
	}

	if err := s.ExpireKey(ctx, "missing", time.Second); err == nil || !strings.Contains(err.Error(), "no longer exists") {
		t.Fatalf("expire missing = %v, want a not-exists error", err)
	}

	if err := s.DeleteKey(ctx, "c"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if mr.Exists("c") {
		t.Fatal("key survived UNLINK")
	}
	if err := s.DeleteKey(ctx, "c"); err != nil {
		t.Fatalf("delete of a missing key: %v", err)
	}
}

func TestLoadMetaContextCanceled(t *testing.T) {
	s, _ := newTestSession(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.LoadMeta(ctx, "k"); err == nil {
		t.Fatal("canceled context did not fail the load")
	}
}
