package redisdb

import (
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
)

// fakeClock hands out explicit timers the test fires, per Tech_Design §12
// (the scan pipeline runs against a fake clock).
type fakeClock struct {
	mu     sync.Mutex
	timers []chan time.Time
}

func (c *fakeClock) After(time.Duration) <-chan time.Time {
	ch := make(chan time.Time, 1)
	c.mu.Lock()
	c.timers = append(c.timers, ch)
	c.mu.Unlock()
	return ch
}

// fireLatest releases the most recent timer, as one debounce period elapsed.
func (c *fakeClock) fireLatest() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.timers) == 0 {
		return
	}
	last := c.timers[len(c.timers)-1]
	c.timers = c.timers[:len(c.timers)-1]
	last <- time.Now()
}

// scanLog records scanner events.
type scanLog struct {
	mu       sync.Mutex
	rows     [][]KeyRow
	scanning []bool
	errors   []string
	capped   int
}

// newLog wires a scanLog into ScannerEvents.
func newLog() (*ScannerEvents, *scanLog) {
	l := &scanLog{}
	return &ScannerEvents{
		Rows: func(rows []KeyRow) {
			l.mu.Lock()
			l.rows = append(l.rows, rows)
			l.mu.Unlock()
		},
		Scanning: func(active bool) {
			l.mu.Lock()
			l.scanning = append(l.scanning, active)
			l.mu.Unlock()
		},
		Error: func(msg string) {
			l.mu.Lock()
			l.errors = append(l.errors, msg)
			l.mu.Unlock()
		},
		Capped: func() {
			l.mu.Lock()
			l.capped++
			l.mu.Unlock()
		},
	}, l
}

func (l *scanLog) lastRows() []KeyRow {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.rows) == 0 {
		return nil
	}
	return l.rows[len(l.rows)-1]
}

func (l *scanLog) rowUpdates() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.rows)
}

func (l *scanLog) lastError() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.errors) == 0 {
		return ""
	}
	return l.errors[len(l.errors)-1]
}

func (l *scanLog) cappedCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.capped
}

func (l *scanLog) settled() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.scanning) > 0 && !l.scanning[len(l.scanning)-1]
}

func (l *scanLog) sawEmptyResetAfter(n int) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	for i := n; i < len(l.rows); i++ {
		if len(l.rows[i]) == 0 {
			return true
		}
	}
	return false
}

// waitFor polls cond until it holds, failing with msg.
func waitFor(t *testing.T, cond func() bool, msg string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatal(msg)
}

func connectedSession(t *testing.T, mr *miniredis.Miniredis) *Session {
	t.Helper()
	s := NewSession(testProfile(mr.Addr()), nil)
	t.Cleanup(s.Close)
	if err := s.Connect(t.Context(), ""); err != nil {
		t.Fatalf("connect: %v", err)
	}
	return s
}

func (sc *Scanner) hasCursorNow() bool {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	return sc.hasCursor
}

func TestScannerScanBatches(t *testing.T) {
	mr := miniredis.RunT(t)
	for i := 0; i < 50; i++ {
		if err := mr.Set(fmt.Sprintf("key:%03d", i), "v"); err != nil {
			t.Fatal(err)
		}
	}
	s := connectedSession(t, mr)
	ev, log := newLog()
	sc := NewScanner(s, ScannerOptions{}, *ev)
	defer sc.Close()

	sc.Refresh()
	waitFor(t, log.settled, "scan did not settle")

	rows := log.lastRows()
	if len(rows) != 50 {
		t.Fatalf("rows = %d, want 50", len(rows))
	}
	if rows[0].Type != "" || rows[0].TTLKnown {
		t.Fatalf("rows should start with empty metadata: %+v", rows[0])
	}
	if sc.hasCursorNow() {
		// 50 keys < COUNT 300: the cursor must be exhausted.
		t.Fatal("cursor should be exhausted after one full batch")
	}
	// LoadMore with an exhausted cursor is a no-op.
	before := log.rowUpdates()
	sc.LoadMore()
	time.Sleep(50 * time.Millisecond)
	if log.rowUpdates() != before {
		t.Fatal("load more without a cursor appended rows")
	}
}

func TestScannerFilterSubstringAndGlob(t *testing.T) {
	mr := miniredis.RunT(t)
	for _, k := range []string{"user:1", "user:2", "session:abc", "other"} {
		if err := mr.Set(k, "v"); err != nil {
			t.Fatal(err)
		}
	}
	s := connectedSession(t, mr)
	clock := &fakeClock{}
	ev, log := newLog()
	sc := NewScanner(s, ScannerOptions{Clock: clock}, *ev)
	defer sc.Close()

	// A plain substring wraps as *substr*.
	sc.SetFilter("user")
	clock.fireLatest()
	waitFor(t, log.settled, "filtered scan did not settle")
	if got := len(log.lastRows()); got != 2 {
		t.Fatalf("rows = %d, want the two user:* keys", got)
	}

	// Glob characters pass through as typed.
	sc.SetFilter("user:[0-9]")
	clock.fireLatest()
	waitFor(t, func() bool { return log.settled() && len(log.lastRows()) == 2 }, "glob scan did not settle")

	// An empty filter matches everything again.
	sc.SetFilter("")
	clock.fireLatest()
	waitFor(t, func() bool { return log.settled() && len(log.lastRows()) == 4 }, "empty filter did not match all")
}

func TestScannerDebounceKeepsOnlyLatestFilter(t *testing.T) {
	mr := miniredis.RunT(t)
	for _, k := range []string{"alpha", "beta", "gamma"} {
		if err := mr.Set(k, "v"); err != nil {
			t.Fatal(err)
		}
	}
	s := connectedSession(t, mr)
	clock := &fakeClock{}
	ev, log := newLog()
	sc := NewScanner(s, ScannerOptions{Clock: clock}, *ev)
	defer sc.Close()

	sc.SetFilter("alp")
	sc.SetFilter("beta")
	clock.fireLatest() // releases only the latest debounce timer
	waitFor(t, log.settled, "debounced scan did not settle")

	rows := log.lastRows()
	if len(rows) != 1 || rows[0].Name != "beta" {
		t.Fatalf("rows = %v, want only beta", rows)
	}
	// The first filter's timer never fired; closing drops it.
}

// TestScannerFullIteration walks a keyspace to exhaustion and guards
// the dedupe invariant. miniredis's SCAN returns everything in one
// batch (it ignores COUNT), so real paging runs in the integration
// suite against Redis 8.
func TestScannerFullIteration(t *testing.T) {
	mr := miniredis.RunT(t)
	for i := 0; i < 1000; i++ {
		if err := mr.Set(fmt.Sprintf("k:%04d", i), "v"); err != nil {
			t.Fatal(err)
		}
	}
	s := connectedSession(t, mr)
	ev, log := newLog()
	sc := NewScanner(s, ScannerOptions{Count: 300}, *ev)
	defer sc.Close()

	sc.Refresh()
	waitFor(t, log.settled, "first batch did not settle")

	// Keep loading until the keyspace is exhausted (miniredis hands it
	// over in one batch; real servers page through the same loop).
	for i := 0; i < 10 && sc.hasCursorNow(); i++ {
		before := log.rowUpdates()
		sc.LoadMore()
		waitFor(t, func() bool { return log.settled() && log.rowUpdates() > before }, "load more did not settle")
	}
	if sc.hasCursorNow() {
		t.Fatal("cursor survived a full iteration of 1000 keys")
	}
	if len(log.lastRows()) != 1000 {
		t.Fatalf("rows = %d, want all 1000", len(log.lastRows()))
	}
	names := map[string]bool{}
	for _, r := range log.lastRows() {
		if names[r.Name] {
			t.Fatalf("duplicate row %q — SCAN duplicates must dedupe", r.Name)
		}
		names[r.Name] = true
	}
}

func TestScannerCapStopsAndBanners(t *testing.T) {
	mr := miniredis.RunT(t)
	for i := 0; i < 100; i++ {
		if err := mr.Set(fmt.Sprintf("k:%03d", i), "v"); err != nil {
			t.Fatal(err)
		}
	}
	s := connectedSession(t, mr)
	ev, log := newLog()
	sc := NewScanner(s, ScannerOptions{Count: 300, Cap: 10}, *ev)
	defer sc.Close()

	sc.Refresh()
	waitFor(t, log.settled, "capped scan did not settle")

	if got := len(log.lastRows()); got != 10 {
		t.Fatalf("rows = %d, want the cap of 10", got)
	}
	if log.cappedCount() == 0 {
		t.Fatal("cap banner did not fire")
	}
	if sc.hasCursorNow() {
		t.Fatal("cursor should drop at the cap")
	}
	before := log.rowUpdates()
	sc.LoadMore()
	time.Sleep(50 * time.Millisecond)
	if log.rowUpdates() != before {
		t.Fatal("load more ran past the cap")
	}
	if msg := log.lastError(); msg != "" {
		t.Fatalf("capped scan reported %q", msg)
	}
}

func TestScannerSetCountAndCapLive(t *testing.T) {
	mr := miniredis.RunT(t)
	for i := 0; i < 100; i++ {
		if err := mr.Set(fmt.Sprintf("k:%03d", i), "v"); err != nil {
			t.Fatal(err)
		}
	}
	s := connectedSession(t, mr)
	ev, log := newLog()
	sc := NewScanner(s, ScannerOptions{Count: 10, Cap: 30}, *ev)
	defer sc.Close()

	sc.Refresh()
	waitFor(t, log.settled, "first capped scan did not settle")
	if got := len(log.lastRows()); got != 30 {
		t.Fatalf("rows = %d, want the cap of 30", got)
	}
	if log.cappedCount() == 0 {
		t.Fatal("cap banner did not fire")
	}

	// Raising the cap live lets the next scan load further. Drive
	// load-more as the browser's EndReached does until the new cap
	// stops the cursor: the second capped emission marks it. settled()
	// can pass before the batch starts, so the loop only fires
	// LoadMore when the scanner actually waits for a page.
	sc.SetCap(60)
	if got := sc.Cap(); got != 60 {
		t.Fatalf("Cap() = %d, want 60", got)
	}
	sc.Refresh()
	deadline := time.Now().Add(3 * time.Second)
	for log.cappedCount() < 2 && time.Now().Before(deadline) {
		if log.settled() && sc.hasCursorNow() {
			sc.LoadMore()
		}
		time.Sleep(2 * time.Millisecond)
	}
	if log.cappedCount() < 2 {
		t.Fatal("second scan did not reach the raised cap")
	}
	if got := len(log.lastRows()); got != 60 {
		t.Fatalf("rows = %d, want the raised cap of 60", got)
	}

	// Zero and negative updates keep the configured count.
	sc.SetCount(0)
	sc.SetCount(-5)
	if got := sc.Count(); got != 10 {
		t.Fatalf("Count() = %d, want the original 10", got)
	}
	sc.SetCount(20)
	if got := sc.Count(); got != 20 {
		t.Fatalf("Count() = %d, want 20", got)
	}
}

func TestScannerPrefetchTypeAndTTL(t *testing.T) {
	mr := miniredis.RunT(t)
	if err := mr.Set("plain", "v"); err != nil {
		t.Fatal(err)
	}
	if err := mr.Set("temp", "v"); err != nil {
		t.Fatal(err)
	}
	mr.SetTTL("temp", 90*time.Second)
	mr.HSet("h", "f1", "a")
	if _, err := mr.RPush("l", "a", "b"); err != nil {
		t.Fatal(err)
	}
	s := connectedSession(t, mr)
	ev, log := newLog()
	sc := NewScanner(s, ScannerOptions{}, *ev)
	defer sc.Close()

	sc.Refresh()
	waitFor(t, log.settled, "scan did not settle")
	sc.Prefetch(0, 4)
	waitFor(t, func() bool {
		rows := log.lastRows()
		if len(rows) != 4 {
			return false
		}
		for _, r := range rows {
			if r.Type == "" || !r.TTLKnown {
				return false
			}
		}
		return true
	}, "prefetch did not fill every row")

	want := map[string]KeyRow{}
	for _, r := range log.lastRows() {
		want[r.Name] = r
	}
	if r := want["plain"]; r.Type != "string" || !r.NoExpiry {
		t.Fatalf("plain = %+v, want string with no expiry", r)
	}
	if r := want["temp"]; r.Type != "string" || r.TTL <= 0 || r.TTL > 90*time.Second {
		t.Fatalf("temp = %+v, want a TTL under 90s", r)
	}
	if r := want["h"]; r.Type != "hash" {
		t.Fatalf("h type = %q, want hash", r.Type)
	}
	if r := want["l"]; r.Type != "list" {
		t.Fatalf("l type = %q, want list", r.Type)
	}
}

func TestScannerPrefetchCoalesces(t *testing.T) {
	mr := miniredis.RunT(t)
	for i := 0; i < 300; i++ {
		if err := mr.Set(fmt.Sprintf("k:%03d", i), "v"); err != nil {
			t.Fatal(err)
		}
	}
	s := connectedSession(t, mr)
	ev, log := newLog()
	sc := NewScanner(s, ScannerOptions{}, *ev)
	defer sc.Close()

	sc.Refresh()
	waitFor(t, log.settled, "scan did not settle")

	// Two prefetches while the first is in flight: the wanted range wins.
	sc.Prefetch(0, 50)
	sc.Prefetch(0, 300)
	waitFor(t, func() bool {
		rows := log.lastRows()
		filled := 0
		for _, r := range rows {
			if r.Type != "" {
				filled++
			}
		}
		return len(rows) == 300 && filled == 300
	}, "coalesced prefetch did not fill all rows")
}

func TestScannerRestartClearsRows(t *testing.T) {
	mr := miniredis.RunT(t)
	for i := 0; i < 40; i++ {
		if err := mr.Set(fmt.Sprintf("k:%02d", i), "v"); err != nil {
			t.Fatal(err)
		}
	}
	s := connectedSession(t, mr)
	ev, log := newLog()
	sc := NewScanner(s, ScannerOptions{}, *ev)
	defer sc.Close()

	sc.Refresh()
	waitFor(t, log.settled, "first scan did not settle")

	// A refresh posts an empty snapshot first, then repopulates.
	updates := log.rowUpdates()
	sc.Refresh()
	waitFor(t, func() bool {
		return log.rowUpdates() > updates &&
			log.sawEmptyResetAfter(updates) &&
			len(log.lastRows()) == 40
	}, "refresh did not clear and repopulate the rows")
}

func TestScannerCloseDuringDebounceSkipsScan(t *testing.T) {
	mr := miniredis.RunT(t)
	if err := mr.Set("k", "v"); err != nil {
		t.Fatal(err)
	}
	s := connectedSession(t, mr)
	clock := &fakeClock{}
	ev, log := newLog()
	sc := NewScanner(s, ScannerOptions{Clock: clock}, *ev)
	sc.SetFilter("k")
	sc.Close()
	clock.fireLatest() // the debounce fires after Close; nothing may scan
	time.Sleep(50 * time.Millisecond)
	if log.rowUpdates() != 0 {
		t.Fatal("a scan ran after Close")
	}
}

func TestScannerSessionCloseUnwinds(t *testing.T) {
	mr := miniredis.RunT(t)
	for i := 0; i < 400; i++ {
		if err := mr.Set(fmt.Sprintf("k:%04d", i), "v"); err != nil {
			t.Fatal(err)
		}
	}
	s := NewSession(testProfile(mr.Addr()), nil)
	ev, log := newLog()
	sc := NewScanner(s, ScannerOptions{}, *ev)
	defer sc.Close()
	if err := s.Connect(t.Context(), ""); err != nil {
		t.Fatal(err)
	}

	sc.Refresh()
	waitFor(t, func() bool { return log.rowUpdates() > 0 }, "scan produced nothing")
	s.Close() // cancels the session context under any in-flight work
	waitFor(t, log.settled, "batch did not unwind after session close")
}

func TestScanPattern(t *testing.T) {
	cases := []struct{ filter, want string }{
		{"", "*"},
		{"user", "*user*"},
		{"user:1", "*user:1*"},
		{"user:*", "user:*"},
		{"h[ae]llo", "h[ae]llo"},
		{"what?", "what?"},
		{"a\\b", "a\\b"},
	}
	for _, tc := range cases {
		if got := scanPattern(tc.filter); got != tc.want {
			t.Fatalf("scanPattern(%q) = %q, want %q", tc.filter, got, tc.want)
		}
	}
}

func TestSessionRebindDB(t *testing.T) {
	mr := miniredis.RunT(t)
	s := connectedSession(t, mr)
	ctx := t.Context()

	if err := s.Client().Set(ctx, "in-db0", "v", 0).Err(); err != nil {
		t.Fatal(err)
	}
	if err := s.RebindDB(1); err != nil {
		t.Fatalf("rebind: %v", err)
	}
	// The new client lands in db 1, which is empty.
	size, err := s.Client().DBSize(ctx).Result()
	if err != nil {
		t.Fatal(err)
	}
	if size != 0 {
		t.Fatalf("dbsize in db 1 = %d, want 0", size)
	}
	if err := s.Client().Set(ctx, "in-db1", "v", 0).Err(); err != nil {
		t.Fatal(err)
	}
	if n, _ := s.Client().Get(ctx, "in-db0").Result(); n != "" {
		t.Fatal("db 0 key visible after rebinding to db 1")
	}
	// Rebinding back restores db 0's view.
	if err := s.RebindDB(0); err != nil {
		t.Fatalf("rebind back: %v", err)
	}
	if _, err := s.Client().Get(ctx, "in-db0").Result(); err != nil {
		t.Fatalf("db 0 key missing after rebinding back: %v", err)
	}

	status, msg := s.Status()
	if status != StatusConnected || msg != "" {
		t.Fatalf("status after rebind = %s %q", status, msg)
	}
}

func TestSessionRebindDBDisconnected(t *testing.T) {
	s := NewSession(testProfile("127.0.0.1:1"), nil)
	defer s.Close()
	if err := s.RebindDB(1); err == nil {
		t.Fatal("rebind on a disconnected session should fail")
	}
}

func TestScannerPrefetchViewportWidensSingleRow(t *testing.T) {
	mr := miniredis.RunT(t)
	for i := 0; i < 200; i++ {
		if err := mr.Set(fmt.Sprintf("k:%03d", i), "v"); err != nil {
			t.Fatal(err)
		}
	}
	s := connectedSession(t, mr)
	ev, log := newLog()
	sc := NewScanner(s, ScannerOptions{}, *ev)
	defer sc.Close()

	sc.Refresh()
	waitFor(t, log.settled, "scan did not settle")

	// A row-mount call names one row; the prefetch viewport widens it to
	// a 100-row block.
	sc.Prefetch(0, 1)
	waitFor(t, func() bool {
		rows := log.lastRows()
		filled := 0
		for _, r := range rows {
			if r.Type != "" {
				filled++
			}
		}
		return filled >= 100
	}, "single-row prefetch did not widen to the viewport block")
}

// TestScannerSizePrefetch: the visible-range prefetch fills MEMORY USAGE
// alongside TYPE and PTTL.
func TestScannerSizePrefetch(t *testing.T) {
	mr := miniredis.RunT(t)
	if err := mr.Set("k", strings.Repeat("x", 300)); err != nil {
		t.Fatal(err)
	}
	s := connectedSession(t, mr)
	ev, log := newLog()
	sc := NewScanner(s, ScannerOptions{}, *ev)
	defer sc.Close()

	sc.Refresh()
	waitFor(t, log.settled, "scan did not settle")
	sc.Prefetch(0, 1)
	waitFor(t, func() bool {
		rows := log.lastRows()
		return len(rows) == 1 && rows[0].SizeKnown && rows[0].Size > 0
	}, "size never prefetched")
}

// TestScannerSetFilterDedupe: writing the same filter again must not
// restart the scan — the tabbed UI writes a remembered filter back when
// a tab regains focus, and that must not retrigger the scan the scanner
// already runs.
func TestScannerSetFilterDedupe(t *testing.T) {
	mr := miniredis.RunT(t)
	for _, k := range []string{"user:1", "user:2", "session:9"} {
		if err := mr.Set(k, "v"); err != nil {
			t.Fatal(err)
		}
	}
	s := connectedSession(t, mr)
	ev, log := newLog()
	sc := NewScanner(s, ScannerOptions{}, *ev)
	defer sc.Close()

	sc.SetFilter("user:*")
	waitFor(t, log.settled, "filtered scan did not settle")
	updates := log.rowUpdates()

	sc.SetFilter("user:*") // identical to the running filter: no restart
	// A full debounce period with no new row updates proves the dedupe.
	time.Sleep(450 * time.Millisecond)
	if log.rowUpdates() != updates {
		t.Fatalf("identical SetFilter restarted the scan: %d -> %d updates", updates, log.rowUpdates())
	}

	sc.SetFilter("session:*") // a real change restarts, debounced
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		rows := log.lastRows()
		if len(rows) == 1 && rows[0].Name == "session:9" {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("changed filter did not restart")
}
