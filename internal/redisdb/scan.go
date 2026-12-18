package redisdb

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
)

// KeyRow is one row of the key browser. Type and TTL start empty and fill
// in from the visible-range prefetch (ADR 0004); rows never block the
// scan waiting for them.
type KeyRow struct {
	Name      string
	Type      string        // "" until prefetched
	TTL       time.Duration // second resolution; valid when TTLKnown
	TTLKnown  bool          // PTTL has been fetched
	NoExpiry  bool          // PTTL returned -1: the key persists
	Size      int64         // bytes; valid when SizeKnown
	SizeKnown bool          // MEMORY USAGE has been fetched
}

// ScannerEvents are the callbacks the scanner fires from its goroutines.
// They never run on the main thread; the caller marshals to the UI
// itself (Context.Post in the ui package).
type ScannerEvents struct {
	// Rows delivers the authoritative row snapshot after every change:
	// a scan batch, a prefetch fill, or a restart's reset.
	Rows func(rows []KeyRow)
	// Scanning reports whether a scan batch is in flight.
	Scanning func(active bool)
	// Error reports a described scan or prefetch failure.
	Error func(msg string)
	// Capped reports that the loaded window hit the cap with more keys
	// left behind the cursor.
	Capped func()
}

// Clock abstracts the debounce timer so tests drive it (Tech_Design §12).
type Clock interface {
	After(d time.Duration) <-chan time.Time
}

type realClock struct{}

func (realClock) After(d time.Duration) <-chan time.Time { return time.After(d) }

// ScannerOptions bounds the pipeline. Zero fields take the design's
// defaults (Tech_Design §3/§5).
type ScannerOptions struct {
	Count    int           // SCAN COUNT (default 300)
	Cap      int           // loaded-window cap (default 200,000)
	Debounce time.Duration // filter debounce (default 300 ms)
	// PrefetchViewport widens prefetch requests to at least this many
	// rows so row-mount triggers keep the pipelines chunky (default
	// 100; ADR 0004).
	PrefetchViewport int
	Clock            Clock // default time.After
}

// Scanner feeds one profile's key browser: debounced SCAN runs that
// append batches, cursor-preserving load-more under the loaded-window
// cap, and TYPE/PTTL prefetch for the visible range plus one viewport.
// Every Redis call derives from the session context, so closing or
// rebinding the session cancels everything in flight (ADR 0003).
type Scanner struct {
	sess *Session
	opts ScannerOptions
	ev   ScannerEvents

	mu        sync.Mutex
	rows      []KeyRow
	seen      map[string]struct{}
	filter    string
	cursor    uint64
	hasCursor bool
	scanning  bool
	capped    bool
	closed    bool
	done      chan struct{} // closed by Close; wakes debounce timers

	gen         uint64 // scan generation; bumps on every restart
	batchCancel context.CancelFunc

	prefetching bool
	pending     [2]int // wanted prefetch range while one is in flight
	hasPending  bool
	prefetchGen uint64 // bumped by restarts; stale prefetches drop results
}

// NewScanner starts a scanner for the session. It does not scan until
// SetFilter or Refresh is called.
func NewScanner(sess *Session, opts ScannerOptions, ev ScannerEvents) *Scanner {
	if opts.Count <= 0 {
		opts.Count = 300
	}
	if opts.Cap <= 0 {
		opts.Cap = 200000
	}
	if opts.Debounce <= 0 {
		opts.Debounce = 300 * time.Millisecond
	}
	if opts.PrefetchViewport <= 0 {
		opts.PrefetchViewport = 100
	}
	if opts.Clock == nil {
		opts.Clock = realClock{}
	}
	return &Scanner{
		sess: sess,
		opts: opts,
		ev:   ev,
		seen: map[string]struct{}{},
		done: make(chan struct{}),
	}
}

// SetFilter debounces a filter change: any in-flight batch is canceled
// and a new full scan starts after the debounce (Tech_Design §5.1). An
// unchanged filter is a no-op — the tabbed UI writes the remembered
// filter back into its signal when a tab regains focus, and that must
// not retrigger the scan the scanner already runs.
func (sc *Scanner) SetFilter(filter string) {
	sc.mu.Lock()
	same := sc.filter == filter || (sc.filter == "" && filter == "")
	sc.mu.Unlock()
	if same {
		return
	}
	sc.restart(filter, false)
}

// Refresh restarts the scan from the beginning immediately, keeping the
// filter and resetting the cursor and rows.
func (sc *Scanner) Refresh() {
	sc.mu.Lock()
	filter := sc.filter
	sc.mu.Unlock()
	sc.restart(filter, true)
}

// LoadMore continues the scan from the stored cursor (Tech_Design §5.4).
// It is a no-op while a batch runs, without a cursor, or at the cap.
func (sc *Scanner) LoadMore() {
	sc.mu.Lock()
	if sc.closed || sc.scanning || !sc.hasCursor || sc.capped {
		sc.mu.Unlock()
		return
	}
	gen := sc.gen
	sc.mu.Unlock()
	go sc.scanBatch(gen, true)
}

// Prefetch fills TYPE and PTTL for the rows in [first, last) plus a
// viewport beyond, pipelined in chunks of 100 (ADR 0004). Row mounts
// call it with a one-row range; the request widens to the prefetch
// viewport so the pipelines stay chunky. Calls while a prefetch runs
// are coalesced into the wanted range.
func (sc *Scanner) Prefetch(first, last int) {
	sc.mu.Lock()
	if sc.closed {
		sc.mu.Unlock()
		return
	}
	if sc.prefetching {
		sc.pending = [2]int{first, last}
		sc.hasPending = true
		sc.mu.Unlock()
		return
	}
	targets := sc.missingInRangeLocked(first, last)
	if len(targets) == 0 {
		sc.mu.Unlock()
		return
	}
	sc.prefetching = true
	sc.prefetchGen++
	gen := sc.prefetchGen
	sc.mu.Unlock()

	go sc.prefetch(targets, gen)
}

// SetCount updates SCAN COUNT; the next scan and load-more pick it up
// (Tech_Design §13: the shell milestone applies settings changes live).
// Zero or negative values are ignored, keeping the configured one.
func (sc *Scanner) SetCount(n int) {
	if n <= 0 {
		return
	}
	sc.mu.Lock()
	sc.opts.Count = n
	sc.mu.Unlock()
}

// SetCap updates the loaded-window cap. Lowering it below the loaded
// row count stops load-more on the next check; existing rows stay.
func (sc *Scanner) SetCap(n int) {
	if n <= 0 {
		return
	}
	sc.mu.Lock()
	sc.opts.Cap = n
	sc.mu.Unlock()
}

// Count reports the configured SCAN COUNT.
func (sc *Scanner) Count() int {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	return sc.opts.Count
}

// Cap reports the configured loaded-window cap.
func (sc *Scanner) Cap() int {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	return sc.opts.Cap
}

// Snapshot returns the scanner's current view state for switching the
// browser between profiles without losing a loaded window.
type Snapshot struct {
	Rows     []KeyRow
	Scanning bool
	Capped   bool
}

// Snapshot returns a copy of the scanner's state.
func (sc *Scanner) Snapshot() Snapshot {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	return Snapshot{
		Rows:     append([]KeyRow(nil), sc.rows...),
		Scanning: sc.scanning,
		Capped:   sc.capped,
	}
}

// Close stops the scanner; goroutines drain without posting.
func (sc *Scanner) Close() {
	sc.mu.Lock()
	if sc.closed {
		sc.mu.Unlock()
		return
	}
	sc.closed = true
	cancel := sc.batchCancel
	sc.batchCancel = nil
	close(sc.done)
	sc.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// restart cancels whatever runs and schedules a new full scan: at once
// when now is true, else after the debounce. Rows reset when the new
// batch starts, not here, so a canceled batch never posts stale rows.
func (sc *Scanner) restart(filter string, now bool) {
	sc.mu.Lock()
	if sc.closed {
		sc.mu.Unlock()
		return
	}
	sc.filter = filter
	if sc.batchCancel != nil {
		sc.batchCancel()
	}
	sc.gen++
	sc.prefetchGen++
	gen := sc.gen
	sc.mu.Unlock()

	if now {
		go sc.scanBatch(gen, false)
		return
	}
	// The timer registers synchronously so a filter change always
	// schedules within the caller's turn; the goroutine only waits.
	timer := sc.opts.Clock.After(sc.opts.Debounce)
	go func() {
		select {
		case <-timer:
			sc.mu.Lock()
			current := !sc.closed && sc.gen == gen
			sc.mu.Unlock()
			if current {
				sc.scanBatch(gen, false)
			}
		case <-sc.done:
		}
	}()
}

// scanBatch runs one SCAN page. gen must be the scanner's current
// generation; a stale call exits without touching anything. cont
// continues from the stored cursor; otherwise rows and cursor reset.
func (sc *Scanner) scanBatch(gen uint64, cont bool) {
	ctx, cancel := context.WithCancel(sc.sess.Context())
	defer cancel()

	sc.mu.Lock()
	if sc.closed || sc.gen != gen {
		sc.mu.Unlock()
		return
	}
	sc.batchCancel = cancel
	if !cont {
		sc.rows = nil
		sc.seen = map[string]struct{}{}
		sc.cursor = 0
		sc.hasCursor = false
		sc.capped = false
	}
	start := sc.cursor
	match := scanPattern(sc.filter)
	count := sc.opts.Count
	client := sc.sess.Client()
	rowsSnapshot := append([]KeyRow(nil), sc.rows...)
	sc.scanning = true
	sc.mu.Unlock()

	if !cont {
		sc.emitRows(rowsSnapshot) // the reset clears the browser
	}
	sc.emitScanning(true)

	if client == nil {
		sc.endBatch(gen, nil, false, "the connection is closed")
		return
	}
	page, next, err := client.Scan(ctx, start, match, int64(count)).Result()
	if err != nil {
		if ctx.Err() != nil || errors.Is(err, context.Canceled) {
			sc.endBatch(gen, nil, false, "")
			return
		}
		sc.endBatch(gen, nil, false, DescribeError(err, sc.sess.addr()))
		return
	}

	sc.mu.Lock()
	canceled := sc.closed || sc.gen != gen
	if !canceled {
		dropped := false
		for _, name := range page {
			if _, dup := sc.seen[name]; dup {
				continue
			}
			if len(sc.rows) >= sc.opts.Cap {
				dropped = true
				break
			}
			sc.seen[name] = struct{}{}
			sc.rows = append(sc.rows, KeyRow{Name: name})
		}
		sc.cursor = next
		sc.hasCursor = next != 0
		// The cap disables load-more and raises the banner only when
		// keys remain unseen; a keyspace that fits the cap exactly
		// needs no banner.
		if len(sc.rows) >= sc.opts.Cap && (dropped || next != 0) {
			sc.capped = true
			sc.hasCursor = false
		}
		rowsSnapshot = append([]KeyRow(nil), sc.rows...)
		capped := sc.capped
		sc.scanning = false
		sc.mu.Unlock()

		sc.emitRows(rowsSnapshot)
		sc.emitScanning(false)
		if capped {
			sc.emitCapped()
		}
		return
	}
	sc.scanning = false
	sc.mu.Unlock()
}

// endBatch ends a batch that produced nothing (no client, error).
func (sc *Scanner) endBatch(gen uint64, _ []KeyRow, _ bool, errMsg string) {
	sc.mu.Lock()
	canceled := sc.closed || sc.gen != gen
	sc.scanning = false
	sc.mu.Unlock()
	if canceled {
		return
	}
	sc.emitScanning(false)
	if errMsg != "" {
		sc.emitError(errMsg)
	}
}

// missingInRangeLocked returns the row indexes in [first, last) plus a
// viewport past last whose type or TTL is still unknown. The viewport is
// the request's span, widened to at least the prefetch viewport so
// single-row triggers cover a block (ADR 0004). Callers hold mu.
func (sc *Scanner) missingInRangeLocked(first, last int) []int {
	n := len(sc.rows)
	if n == 0 {
		return nil
	}
	if first < 0 {
		first = 0
	}
	if last > n {
		last = n
	}
	if first >= last {
		return nil
	}
	viewport := last - first
	if viewport < sc.opts.PrefetchViewport {
		viewport = sc.opts.PrefetchViewport
	}
	end := last + viewport
	if end > n {
		end = n
	}
	var out []int
	for i := first; i < end; i++ {
		if sc.rows[i].Type == "" || !sc.rows[i].TTLKnown {
			out = append(out, i)
		}
	}
	return out
}

// prefetch pipelines TYPE and PTTL for the target indexes in chunks of
// 100, posting rows after each chunk. gen guards against restarts: a
// superseded prefetch drops its results without posting.
func (sc *Scanner) prefetch(targets []int, gen uint64) {
	client := sc.sess.Client()
	if client == nil {
		sc.endPrefetch(false)
		return
	}
	ctx := sc.sess.Context()
	const chunk = 100
	for start := 0; start < len(targets); start += chunk {
		end := min(start+chunk, len(targets))
		group := targets[start:end]

		type metaCmd struct {
			typ  *redis.StatusCmd
			pttl *redis.DurationCmd
			mem  *redis.IntCmd
		}
		pipe := client.Pipeline()
		cmds := make([]metaCmd, len(group))
		sc.mu.Lock()
		if sc.closed || sc.prefetchGen != gen {
			// A restart superseded this prefetch mid-flight; drop it.
			sc.mu.Unlock()
			return
		}
		for i, idx := range group {
			if idx >= len(sc.rows) {
				// The rows shrank between the target scan and this read
				// (a restart cleared them); the gen check after the exec
				// drops the results.
				continue
			}
			name := sc.rows[idx].Name
			cmds[i].typ = pipe.Type(ctx, name)
			cmds[i].pttl = pipe.PTTL(ctx, name)
			cmds[i].mem = pipe.MemoryUsage(ctx, name)
		}
		sc.mu.Unlock()

		if _, err := pipe.Exec(ctx); err != nil && ctx.Err() == nil {
			// TYPE on a missing key answers "none", not an error, so a
			// transport failure is the only reason to land here.
			sc.emitError(DescribeError(err, sc.sess.addr()))
		}

		sc.mu.Lock()
		if sc.closed || sc.prefetchGen != gen {
			sc.mu.Unlock()
			return
		}
		for i, idx := range group {
			if idx >= len(sc.rows) {
				continue
			}
			row := sc.rows[idx]
			if t, err := cmds[i].typ.Result(); err == nil && t != "" && t != "none" {
				row.Type = sc.sess.DisplayType(t)
			}
			if d, err := cmds[i].pttl.Result(); err == nil {
				row.TTLKnown = true
				// go-redis returns -1 (no expiry) and -2 (missing key)
				// as raw negative durations; positives carry the
				// command's millisecond precision.
				switch d {
				case -1:
					row.NoExpiry = true
				case -2:
					// The key is gone; the row stays until the next
					// refresh prunes it.
					row.TTL = 0
				default:
					row.TTL = d.Truncate(time.Second)
				}
			}
			if b, err := cmds[i].mem.Result(); err == nil && b >= 0 {
				row.SizeKnown = true
				row.Size = b
			}
			sc.rows[idx] = row
		}
		rowsSnapshot := append([]KeyRow(nil), sc.rows...)
		sc.mu.Unlock()
		sc.emitRows(rowsSnapshot)

		if ctx.Err() != nil {
			return
		}
	}
	sc.endPrefetch(true)
}

// endPrefetch marks the prefetch done and runs the coalesced range.
func (sc *Scanner) endPrefetch(rerun bool) {
	sc.mu.Lock()
	sc.prefetching = false
	pending := sc.hasPending && !sc.closed
	first, last := sc.pending[0], sc.pending[1]
	sc.hasPending = false
	sc.mu.Unlock()
	if rerun && pending {
		sc.Prefetch(first, last)
	}
}

func (sc *Scanner) emitRows(rows []KeyRow) {
	if sc.ev.Rows != nil {
		sc.ev.Rows(rows)
	}
}

func (sc *Scanner) emitScanning(active bool) {
	if sc.ev.Scanning != nil {
		sc.ev.Scanning(active)
	}
}

func (sc *Scanner) emitError(msg string) {
	if sc.ev.Error != nil {
		sc.ev.Error(msg)
	}
}

func (sc *Scanner) emitCapped() {
	if sc.ev.Capped != nil {
		sc.ev.Capped()
	}
}

// scanPattern turns the filter into a MATCH pattern: glob characters pass
// through as typed, plain text becomes a substring match (Tech_Design §5.2).
func scanPattern(filter string) string {
	if filter == "" {
		return "*"
	}
	if strings.ContainsAny(filter, "*?[\\") {
		return filter
	}
	return "*" + filter + "*"
}
