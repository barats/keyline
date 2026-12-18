package ui

// The tabbed shell's UI-side memory, layered over the shared signals.
// State's model keeps one visible browser keyed to the selected profile
// (state.go) — the per-profile scanners hold every open connection's
// rows and filter underneath. A tab is UI memory: the folder scope, the
// remembered filter and open key, the console scrollback. Switching a
// tab calls SelectProfile, which swaps the shared signals to that
// profile's scanner; the tab's memory restores what the shared signals
// cannot carry.

import (
	"strings"

	"github.com/barats/keyline/internal/redisdb"
	"github.com/barats/keyline/internal/store"
	"github.com/egoist/mygo/ui"
)

// TabMemory is one open tab's UI-side state.
type TabMemory struct {
	ProfileID string
	Filter    string // restored into browserFilter on focus
	OpenKey   string // remembered across switches; re-opened on focus

	scope *ui.Signal[string] // client-side folder prefix on the workbench
	lines *ui.Signal[[]ConsoleLine]
	input *ui.Signal[string]

	// In-session input history (Tech_Design §7), main-thread only.
	history   []string
	histPos   int
	histDraft string
}

// ScopeSignal exposes the tab's folder-scope signal.
func (t *TabMemory) ScopeSignal() *ui.Signal[string] {
	if t.scope == nil {
		t.scope = ui.NewSignal("")
	}
	return t.scope
}

// Scope reads the tab's current folder prefix (reactive in bindings).
func (t *TabMemory) Scope() string { return t.ScopeSignal().Get() }

// SetScope sets the tab's folder prefix.
func (t *TabMemory) SetScope(scope string) { t.ScopeSignal().Set(scope) }

// Lines exposes the tab's console scrollback signal.
func (t *TabMemory) Lines() *ui.Signal[[]ConsoleLine] {
	if t.lines == nil {
		t.lines = ui.NewSignalFunc([]ConsoleLine{}, sliceEqualLines)
	}
	return t.lines
}

// Input exposes the tab's console input signal.
func (t *TabMemory) Input() *ui.Signal[string] {
	if t.input == nil {
		t.input = ui.NewSignal("")
	}
	return t.input
}

func sliceEqualLines(a, b []ConsoleLine) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// ConsoleLine is one console round-trip.
type ConsoleLine struct {
	Seq   int
	Cmd   string
	Reply string
	IsErr bool
}

// PushHistory records a submitted console line for up/down recall
// (Tech_Design §7). Consecutive duplicates collapse and cap bounds the
// kept entries; cap 0 or less keeps no history.
func (t *TabMemory) PushHistory(line string, cap int) {
	if cap <= 0 {
		return
	}
	if n := len(t.history); n > 0 && t.history[n-1] == line {
		t.histPos = n
		return
	}
	t.history = append(t.history, line)
	if n := len(t.history); n > cap {
		t.history = t.history[n-cap:]
	}
	t.histPos = len(t.history)
}

// HistoryUp steps back through the history. The first step remembers the
// typed draft so HistoryDown can restore it; at the oldest entry it
// stops.
func (t *TabMemory) HistoryUp(current string) (string, bool) {
	if t.histPos <= 0 {
		return "", false
	}
	if t.histPos == len(t.history) {
		t.histDraft = current
	}
	t.histPos--
	return t.history[t.histPos], true
}

// HistoryDown steps forward through the history; past the newest entry
// it restores the draft the user was typing.
func (t *TabMemory) HistoryDown() (string, bool) {
	if t.histPos >= len(t.history) {
		return "", false
	}
	t.histPos++
	if t.histPos == len(t.history) {
		return t.histDraft, true
	}
	return t.history[t.histPos], true
}

// initTabSignals wires the tab shell's signals; NewState calls it.
func (s *State) initTabSignals() {
	s.uiTabs = ui.NewSignalFunc([]*TabMemory{}, sliceEqualPtr)
	s.activeTabID = ui.NewSignal("")
	s.treeOpen = ui.NewSignalFunc(map[string]bool{}, mapEqualBool)
	s.sidebarCollapsed = ui.NewSignal(false)
	s.consoleOpen = ui.NewSignal(false)
	consoleH := s.settings.ConsoleHeight
	if consoleH <= 0 {
		consoleH = 220
	}
	s.consoleHeight = ui.NewSignal(float64(consoleH))
	inspectorW := s.settings.InspectorWidth
	if inspectorW <= 0 {
		inspectorW = 380
	}
	s.inspectorWidth = ui.NewSignal(float32(inspectorW))
	s.consoleSeq = 0
	s.gateOpen = ui.NewSignal(false)
	s.gateDraft = ui.NewSignal("")
	s.dbSizes = ui.NewSignalFunc(map[string]map[int]int64{}, mapEqualNested)
	s.memoryBytes = ui.NewSignalFunc(map[string]int64{}, func(a, b map[string]int64) bool {
		if len(a) != len(b) {
			return false
		}
		for k, v := range a {
			if b[k] != v {
				return false
			}
		}
		return true
	})
	s.sidebarWidth = ui.NewSignal(sidebarWidthDefault)
}

func sliceEqualPtr(a, b []*TabMemory) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func mapEqualBool(a, b map[string]bool) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

func mapEqualNested(a, b map[string]map[int]int64) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		w, ok := b[k]
		if !ok || len(v) != len(w) {
			return false
		}
		for kk, vv := range v {
			if w[kk] != vv {
				return false
			}
		}
	}
	return true
}

// Tab returns the memory of an open tab, or nil. Utility reads peek:
// callers are actions and remount points, not tracked bindings — the
// tab strip reads the signal reactively in its own ui.Dynamic.
func (s *State) Tab(id string) *TabMemory {
	for _, t := range s.uiTabs.Peek() {
		if t.ProfileID == id {
			return t
		}
	}
	return nil
}

// A returns the active tab's memory, or nil when the home shows.
func (s *State) A() *TabMemory { return s.Tab(s.activeTabID.Get()) }

// tabIDs lists the open tabs in order.
func (s *State) tabIDs() []string {
	var out []string
	for _, t := range s.uiTabs.Peek() {
		out = append(out, t.ProfileID)
	}
	return out
}

// OpenTab focuses a profile's tab, opening one when needed. The whole
// flow lives in ConnectProfile so tests and views share one entry point.
func (s *State) OpenTab(id string) {
	s.ConnectProfile(id)
}

// ensureTab creates the tab's UI memory when missing.
func (s *State) ensureTab(id string) {
	if s.Tab(id) != nil {
		return
	}
	t := &TabMemory{ProfileID: id}
	t.Lines() // bind the signals on the main thread
	t.Input()
	t.ScopeSignal()
	if s.consoleHist != nil {
		if entries := s.consoleHist.Entries(id); len(entries) > 0 {
			t.history = entries
			t.histPos = len(entries)
		}
	}
	s.uiTabs.Set(append(s.uiTabs.Get(), t))
}

// restoreTabKey re-opens the tab's remembered key; SelectProfile closes
// the inspector on every switch, so the key reloads from the server.
func (s *State) restoreTabKey(t *TabMemory) {
	if t.OpenKey == "" {
		return
	}
	for _, row := range s.browserRows.Get() {
		if row.Name == t.OpenKey {
			s.OpenKeyRow(row)
			return
		}
	}
	t.OpenKey = ""
}

// CloseTab disconnects the profile (the saved profile stays) and focuses
// a neighbor. Called from the tab's × and ⌘W, which confirm first.
func (s *State) CloseTab(id string) {
	for i, t := range s.uiTabs.Get() {
		if t.ProfileID == id {
			rest := append(append([]*TabMemory{}, s.uiTabs.Get()[:i]...), s.uiTabs.Get()[i+1:]...)
			s.uiTabs.Set(rest)
			break
		}
	}
	s.DisconnectProfile(id)
	if s.activeTabID.Get() == id {
		next := ""
		if ids := s.tabIDs(); len(ids) > 0 {
			next = ids[len(ids)-1]
			s.SelectProfile(next)
		}
		s.activeTabID.Set(next)
	}
}

// CloseActiveTab closes the focused tab behind a destructive confirm.
func (s *State) CloseActiveTab() {
	id := s.activeTabID.Get()
	if id == "" {
		return
	}
	name := id
	if p, ok := s.profile(id); ok {
		name = p.Name
	}
	s.AskConfirm(confirmRequest{
		Title:   "Close connection?",
		Message: "Disconnect " + name + "?",
		Detail:  "The tab closes and the connection drops; the profile stays saved.",
		Action:  "Disconnect",
	}, func() {
		s.CloseTab(id)
	}, nil)
}

// CycleTab moves to the next (delta 1) or previous (delta -1) tab.
func (s *State) CycleTab(delta int) {
	ids := s.tabIDs()
	if len(ids) < 2 {
		return
	}
	cur := 0
	for i, id := range ids {
		if id == s.activeTabID.Get() {
			cur = i
			break
		}
	}
	s.ConnectProfile(ids[(cur+delta+len(ids))%len(ids)])
}

// SelectTabN focuses the nth open tab (⌘1–⌘9).
func (s *State) SelectTabN(n int) {
	ids := s.tabIDs()
	if n < 0 || n >= len(ids) {
		return
	}
	s.ConnectProfile(ids[n])
}

// RememberFilter stores the active tab's filter as the shared signal
// changes; the toolbar's Watch calls it.
func (s *State) RememberFilter(filter string) {
	if t := s.A(); t != nil {
		t.Filter = filter
	}
}

// RememberOpenKey stores the active tab's open key.
func (s *State) RememberOpenKey(key string) {
	if t := s.A(); t != nil {
		t.OpenKey = key
	}
}

// ToggleTree flips a tree node's expansion. Expanding a connection
// fetches its per-database key counts once per session.
func (s *State) ToggleTree(node string) {
	open := s.treeOpen.Get()
	next := make(map[string]bool, len(open)+1)
	for k, v := range open {
		next[k] = v
	}
	next[node] = !next[node]
	s.treeOpen.Set(next)
	if strings.HasPrefix(node, "conn:") {
		if id := strings.TrimPrefix(node, "conn:"); next[node] {
			s.fetchDBSizes(id)
		}
	}
}

// sessionFor returns the profile's live session, or nil.
func (s *State) sessionFor(id string) *redisdb.Session {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sessions[id]
}

// fetchDBSizes fills the tree's per-database counts off-thread.
func (s *State) fetchDBSizes(id string) {
	s.mu.Lock()
	sess := s.sessions[id]
	p, _ := s.doc.Profile(id)
	s.mu.Unlock()
	if sess == nil {
		return
	}
	dbs := []int{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15}
	go func() {
		sizes, err := sess.DBSizes(sess.Context(), dbs)
		s.Post(func() {
			if s.sessionFor(id) == nil {
				return
			}
			next := make(map[string]map[int]int64, len(s.dbSizes.Get())+1)
			for k, v := range s.dbSizes.Get() {
				next[k] = v
			}
			if err != nil {
				// Partial results still show; the error is quiet —
				// the tree falls back to dashes per node.
				s.logf("db sizes for %s: %v", p.Name, err)
			}
			next[id] = sizes
			s.dbSizes.Set(next)
		})
	}()
}

// DBCount reports a tree node's cached key count; ok is false before
// the fetch lands.
func (s *State) DBCount(pid string, db int) (int64, bool) {
	m := s.dbSizes.Get()[pid]
	if m == nil {
		return 0, false
	}
	n, ok := m[db]
	return n, ok
}

// MemoryOf reports the profile's used-memory bytes from the INFO fetch
// at connect, or -1 when the server has not reported one (the chip then
// shows a dash instead of a false 0 B).
func (s *State) MemoryOf(id string) int64 {
	if b, ok := s.memoryBytes.Get()[id]; ok {
		return b
	}
	return -1
}

// saveSettings persists the in-memory settings when a path is
// configured; tests with an in-memory State skip the write.
func (s *State) saveSettings() {
	if s.settingsPath == "" {
		return
	}
	if err := store.SaveSettings(s.settingsPath, s.settings); err != nil {
		s.logf("saving settings failed: %v", err)
	}
}

// SetThemeOverride pins light or dark, or follows the system again, and
// persists the choice.
func (s *State) SetThemeOverride(v string) {
	s.settings.Theme = v
	s.themeOverride.Set(v)
	s.saveSettings()
}

// SaveLayoutSetting applies fn to the settings and persists them without
// touching the running scanners (remembered pane sizes, console height).
func (s *State) SaveLayoutSetting(fn func(*store.Settings)) {
	fn(&s.settings)
	s.saveSettings()
}

// SaveSettingsFields applies fn to the settings, persists them, and
// re-applies the scanner tunables to every running browser — settings
// changes apply live (Tech_Design §13). Other settings read s.settings
// at their point of use and need no re-application.
func (s *State) SaveSettingsFields(fn func(*store.Settings)) {
	fn(&s.settings)
	s.saveSettings()
	s.mu.Lock()
	scanners := make([]*redisdb.Scanner, 0, len(s.scanners))
	for _, sc := range s.scanners {
		scanners = append(scanners, sc)
	}
	s.mu.Unlock()
	for _, sc := range scanners {
		sc.SetCount(s.settings.ScanCount)
		sc.SetCap(s.settings.LoadedWindowCap)
	}
}

// ToggleConsole opens or closes the console drawer.
func (s *State) ToggleConsole() {
	s.consoleOpen.Set(!s.consoleOpen.Get())
}

// CloseNewKey closes the create-key panel.
func (s *State) CloseNewKey() {
	s.createPanelOpen.Set(false)
	s.CancelCreateKey()
}
