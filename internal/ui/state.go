// Package ui holds Keyline's view code and the app model (signals and the
// actions behind them). It never imports go-redis; every Redis call goes
// through internal/redisdb (ADR 0003). Milestone 1 keeps the views in one
// package; browser/, inspector/ and console/ arrive with their milestones.
package ui

import (
	"context"
	"errors"
	"fmt"
	"net"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/barats/keyline/internal/redisdb"
	"github.com/barats/keyline/internal/store"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

// ConnState is what a profile's sidebar dot and row show.
type ConnState struct {
	Status  redisdb.Status
	Message string
}

// TestState is the connection editor's Test Connection result.
type TestState struct {
	Running bool
	OK      bool
	Message string
}

// Config builds a State. Tests inject a temp profiles path and a fake
// secret store.
type Config struct {
	// ProfilesPath is where profiles.json lives.
	ProfilesPath string
	// SettingsPath is where settings.json lives; empty keeps defaults
	// in memory only.
	SettingsPath string
	// ConsoleHistoryPath is where console_history.json lives; empty
	// keeps history in memory only.
	ConsoleHistoryPath string
	// Secrets is the secret service (ADR 0002).
	Secrets *store.Secrets
	// Settings holds the tunables (scan count, window cap); zero takes
	// the defaults from Tech_Design §3.
	Settings store.Settings
	// Logger receives connection events; nil disables logging.
	Logger redisdb.Logger
	// Root is the app's root context; closing it cancels connects.
	Root context.Context
}

// State is the app's model: the signals the views read and the actions the
// handlers call. Public action methods are the UI's only entry points; they
// run on the main thread (view handlers) and marshal goroutine results back
// through the window context.
type State struct {
	cfg          Config
	settings     store.Settings
	settingsPath string
	doc          *store.Document
	root         context.Context
	logger       redisdb.Logger
	consoleHist  *store.ConsoleHistory
	browserView  *ui.Signal[string]
	browserSort  *ui.Signal[ui.SortOrder]
	browserSel   *ui.Set[string]
	bulkTTLOpen  *ui.Signal[bool]
	bulkTTLDraft *ui.Signal[string]
	bulkTTLErr   *ui.Signal[string]
	stringJSON   *ui.Signal[string]
	stringTree   *ui.Signal[map[string]bool]
	createA      *ui.Signal[string]
	createB      *ui.Signal[string]
	createTTL    *ui.Signal[string]
	paletteOpen  *ui.Signal[bool]
	paletteQuery *ui.Signal[string]
	paletteIndex *ui.Signal[int]

	// ctx is the window context, captured by the root view for Post.
	ctx *ui.Context

	// Streams (v0.3): window, consumer groups, selected group details and
	// the composer/trim/group forms.
	streamWin            *ui.Signal[redisdb.StreamWindow]
	streamLoading        *ui.Signal[bool]
	streamErr            *ui.Signal[string]
	streamSel            *ui.Signal[string]
	streamGroups         *ui.Signal[[]redisdb.StreamGroup]
	streamGroupsLoaded   *ui.Signal[bool]
	streamGroupsErr      *ui.Signal[string]
	streamGroupSel       *ui.Signal[string]
	streamConsumers      *ui.Signal[[]redisdb.StreamConsumer]
	streamConsumersErr   *ui.Signal[string]
	streamPending        *ui.Signal[redisdb.StreamPendingPage]
	streamPendingLoading *ui.Signal[bool]
	streamPendingErr     *ui.Signal[string]
	streamPendingSel     *ui.Signal[string]
	streamAddID          *ui.Signal[string]
	streamAddField       *ui.Signal[string]
	streamAddValue       *ui.Signal[string]
	streamDraftFields    *ui.Signal[[]redisdb.HashEntry]
	streamTrimOpen       *ui.Signal[bool]
	streamTrimMode       *ui.Signal[string]
	streamTrimThreshold  *ui.Signal[string]
	streamTrimApprox     *ui.Signal[bool]
	streamTrimErr        *ui.Signal[string]
	streamGroupCreate    *ui.Signal[bool]
	streamGroupName      *ui.Signal[string]
	streamGroupStart     *ui.Signal[string]
	streamGroupErr       *ui.Signal[string]
	streamSetIDDraft     *ui.Signal[string]

	// Tools (v0.3): one overlay sheet over the active workspace.
	toolsOpen        *ui.Signal[bool]
	toolsTab         *ui.Signal[string]
	toolsProfile     string // profile the panel is scoped to (main thread)
	toolsDB          int
	slowLoading      *ui.Signal[bool]
	slowErr          *ui.Signal[string]
	slowEntries      *ui.Signal[[]redisdb.SlowLogEntry]
	slowTotal        *ui.Signal[int64]
	slowConfig       *ui.Signal[redisdb.SlowLogConfig]
	slowLimit        *ui.Signal[int]
	slowResetErr     *ui.Signal[string]
	pubKind          *ui.Signal[string]
	pubTarget        *ui.Signal[string]
	pubSubscribed    *ui.Signal[bool]
	pubErr           *ui.Signal[string]
	pubMessages      *ui.Signal[[]pubMessage]
	pubDropped       *ui.Signal[int]
	pubPublishCh     *ui.Signal[string]
	pubPublishBody   *ui.Signal[string]
	pubPublishStatus *ui.Signal[string]
	pubPublishErr    *ui.Signal[string]
	pubMsgExpanded   *ui.Signal[string]
	pubOpening       bool
	pubSub           *redisdb.Subscriber
	pubCancel        context.CancelFunc
	pubQueue         chan redisdb.PubSubMessage
	pubDropCount     atomic.Int64
	pubGen           atomic.Uint64
	slowGen          atomic.Uint64
	infoGen          atomic.Uint64
	memoryInfo       *ui.Signal[redisdb.MemoryInfo]
	memoryInfoErr    *ui.Signal[string]
	memoryScanResult *ui.Signal[redisdb.MemoryScanResult]
	memoryScanning   *ui.Signal[bool]
	memoryProgress   *ui.Signal[int]
	memoryScanErr    *ui.Signal[string]
	memoryCancel     context.CancelFunc
	memoryGen        atomic.Uint64
	replicaByProfile *ui.Signal[map[string]redisdb.ReplicationInfo]

	// Data workflows (v0.3): JSON capability, export/import, duplicate.
	jsonAvail       *ui.Signal[map[string]bool]
	importOpen      *ui.Signal[bool]
	importBusy      *ui.Signal[bool]
	importFile      *ui.Signal[string]
	importDoc       *ui.Signal[redisdb.ExportDocument]
	importPlan      *ui.Signal[[]redisdb.ImportPlanItem]
	importOverwrite *ui.Signal[bool]
	importErr       *ui.Signal[string]
	importResult    *ui.Signal[redisdb.ImportResult]
	importDone      *ui.Signal[bool]
	exportBusy      *ui.Signal[bool]
	duplicateOpen   *ui.Signal[bool]
	duplicateDraft  *ui.Signal[string]
	duplicateErr    *ui.Signal[string]
	duplicateBusy   *ui.Signal[bool]
	duplicateSource string

	// Optional test hooks overriding the native file dialogs (v0.3).
	// nil means the app's default mygo.Dialog implementation.
	pickSavePath func(defaultName string) (string, bool)
	pickOpenPath func() (string, bool)

	// mu guards sessions, scanners, which goroutines touch too.
	mu       sync.Mutex
	sessions map[string]*redisdb.Session
	scanners map[string]*redisdb.Scanner

	// consoleQueues holds one command worker per profile so console
	// commands execute in submission order (console_backend.go).
	consoleQueues map[string]chan consoleJob

	// Inspector load bookkeeping. inspectorGen bumps on every open and
	// close so a late goroutine's Post drops; writes happen on the main
	// thread, and goroutines check it atomically. loadCancel cancels the
	// open key's in-flight load (main-thread only). ttlStop ends the
	// countdown ticker. stringEditor backs the string view
	// (inspector_state.go); stringEditorReady flips when the editor is
	// first created, so the view's guard reacts to the async load.
	inspectorGen      atomic.Uint64
	loadCancel        context.CancelFunc
	ttlStop           chan struct{}
	stringEditor      *editor.State
	stringEditorReady *ui.Signal[bool]

	// Sidebar signals.
	profiles   *ui.Signal[[]store.Profile]
	selectedID *ui.Signal[string]
	connStates *ui.Signal[map[string]ConnState]

	// Key browser signals (the selected profile's view).
	browserFilter   *ui.Signal[string]
	browserDB       *ui.Signal[string]
	browserRows     *ui.Signal[[]redisdb.KeyRow]
	browserScanning *ui.Signal[bool]
	browserCapped   *ui.Signal[bool]
	browserErr      *ui.Signal[string]
	browserSelected *ui.Signal[string]
	browserRebind   *ui.Signal[bool] // a db switch is in flight

	// Inspector signals (Tech_Design §6); initInspectorSignals makes
	// them, and inspector_state.go owns the actions behind them.
	inspectorKey     *ui.Signal[string]
	inspectorType    *ui.Signal[string]
	inspectorLoading *ui.Signal[bool]
	inspectorMeta    *ui.Signal[redisdb.ValueMeta]
	inspectorWin     *ui.Signal[redisdb.ValueWindow]
	inspectorErr     *ui.Signal[string]
	inspectorOpErr   *ui.Signal[string]
	inspectorSaving  *ui.Signal[bool]
	inspectorSel     *ui.Signal[string]
	inspectorCreate  *ui.Signal[bool]
	createType       *ui.Signal[string]
	createName       *ui.Signal[string]
	createErr        *ui.Signal[string]
	renameOpen       *ui.Signal[bool]
	renameDraft      *ui.Signal[string]
	ttlEditOpen      *ui.Signal[bool]
	ttlDraft         *ui.Signal[string]
	ttlLeft          *ui.Signal[string]
	stringMode       *ui.Signal[string]
	stringNote       *ui.Signal[string]
	hashSort         *ui.Signal[ui.SortOrder]
	zsetSort         *ui.Signal[ui.SortOrder]
	hashRows         *ui.Memo[[]redisdb.HashEntry]
	listRows         *ui.Memo[[]redisdb.ListEntry]
	setRows          *ui.Memo[[]string]
	zsetRows         *ui.Memo[[]redisdb.ZSetEntry]
	addA             *ui.Signal[string]
	addB             *ui.Signal[string]
	editDraft        *ui.Signal[string]
	splitWidth       *ui.Signal[float32] // browser | inspector split

	// Tab shell (the new UI): UI memory per open tab over the shared
	// signals, plus the tree, console and theme surfaces.
	createPanelOpen *ui.Signal[bool]
	settingsWin     interface {
		Show()
		Hide()
	}
	aboutWin *mygo.Window
	// Branded confirmations (confirm.go); callbacks are main-thread only.
	confirmOpen      *ui.Signal[bool]
	confirmReq       *ui.Signal[confirmRequest]
	confirmAction    func()
	confirmCancel    func()
	uiTabs           *ui.Signal[[]*TabMemory]
	activeTabID      *ui.Signal[string]
	treeOpen         *ui.Signal[map[string]bool]
	sidebarCollapsed *ui.Signal[bool]
	sidebarWidth     *ui.Signal[float32]
	inspectorWidth   *ui.Signal[float32]
	consoleOpen      *ui.Signal[bool]
	consoleHeight    *ui.Signal[float64]
	consoleSeq       int
	// Typed-confirmation gate for flush-class console commands
	// (ADR 0005). gatePending/gateLine/gateTabID/gateVerb live on the
	// main thread; the signals drive the modal.
	gateOpen      *ui.Signal[bool]
	gateDraft     *ui.Signal[string]
	gateTabID     string
	gateLine      string
	gateVerb      string
	gatePending   []string
	dbSizes       *ui.Signal[map[string]map[int]int64]
	memoryBytes   *ui.Signal[map[string]int64]
	themeOverride *ui.Signal[string]

	// Connection editor signals.
	editorOpen   *ui.Signal[bool]
	editingID    *ui.Signal[string] // "" = a new connection
	editorError  *ui.Signal[string]
	testState    *ui.Signal[TestState]
	draftURI     *ui.Signal[string]
	draftURIOpen *ui.Signal[bool]
	draftName    *ui.Signal[string]
	draftHost    *ui.Signal[string]
	draftPort    *ui.Signal[string]
	draftUser    *ui.Signal[string]
	draftPass    *ui.Signal[string]
	draftDB      *ui.Signal[string]
	draftMode    *ui.Signal[string]
	draftTLS     *ui.Signal[bool]
	draftSNI     *ui.Signal[string]
	draftNoTLSV  *ui.Signal[bool]
}

// NewState loads profiles.json and returns the model.
func NewState(cfg Config) (*State, error) {
	doc, err := store.LoadDocument(cfg.ProfilesPath)
	if err != nil {
		return nil, err
	}
	root := cfg.Root
	if root == nil {
		root = context.Background()
	}
	settings := cfg.Settings
	if settings.ScanCount == 0 && settings.LoadedWindowCap == 0 {
		settings = store.DefaultSettings()
	}
	st := &State{
		cfg:           cfg,
		settings:      settings,
		settingsPath:  cfg.SettingsPath,
		doc:           doc,
		root:          root,
		logger:        cfg.Logger,
		sessions:      map[string]*redisdb.Session{},
		scanners:      map[string]*redisdb.Scanner{},
		consoleQueues: map[string]chan consoleJob{},
	}
	st.initTabSignals()
	st.themeOverride = ui.NewSignal(settings.Theme)
	st.createPanelOpen = ui.NewSignal(false)
	st.settingsWin = nil
	st.aboutWin = nil
	st.confirmOpen = ui.NewSignal(false)
	st.confirmReq = ui.NewSignal(confirmRequest{})
	equal := func(a, b []store.Profile) bool {
		if len(a) != len(b) {
			return false
		}
		for i := range a {
			if !reflect.DeepEqual(a[i], b[i]) {
				return false
			}
		}
		return true
	}
	st.profiles = ui.NewSignalFunc(append([]store.Profile(nil), doc.Profiles...), equal)
	st.selectedID = ui.NewSignal("")
	mapEqual := func(a, b map[string]ConnState) bool {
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
	st.connStates = ui.NewSignalFunc(map[string]ConnState{}, mapEqual)

	st.editorOpen = ui.NewSignal(false)
	st.editingID = ui.NewSignal("")
	st.editorError = ui.NewSignal("")
	st.testState = ui.NewSignal(TestState{})
	st.draftURI = ui.NewSignal("")
	st.draftURIOpen = ui.NewSignal(false)
	st.draftName = ui.NewSignal("")
	st.draftHost = ui.NewSignal("")
	st.draftPort = ui.NewSignal("6379")
	st.draftUser = ui.NewSignal("")
	st.draftPass = ui.NewSignal("")
	st.draftDB = ui.NewSignal("0")
	st.draftMode = ui.NewSignal(store.ModeDirect)
	st.draftTLS = ui.NewSignal(false)
	st.draftSNI = ui.NewSignal("")
	st.draftNoTLSV = ui.NewSignal(false)

	st.browserFilter = ui.NewSignal("")
	st.browserDB = ui.NewSignal("0")
	st.browserRows = ui.NewSignalFunc([]redisdb.KeyRow{}, rowsEqual)
	st.browserScanning = ui.NewSignal(false)
	st.browserCapped = ui.NewSignal(false)
	st.browserErr = ui.NewSignal("")
	st.browserSelected = ui.NewSignal("")
	st.browserRebind = ui.NewSignal(false)
	st.splitWidth = ui.NewSignal(float32(380))
	st.browserView = ui.NewSignal("list")
	st.browserSort = ui.NewSignal(ui.SortOrder{})
	st.browserSel = ui.NewSet[string]()
	st.bulkTTLOpen = ui.NewSignal(false)
	st.bulkTTLDraft = ui.NewSignal("")
	st.bulkTTLErr = ui.NewSignal("")
	st.stringJSON = ui.NewSignal("pretty")
	st.stringTree = ui.NewSignalFunc(map[string]bool{}, mapEqualBool)
	st.paletteOpen = ui.NewSignal(false)
	st.paletteQuery = ui.NewSignal("")
	st.paletteIndex = ui.NewSignal(0)
	st.initInspectorSignals()
	st.initStreamSignals()
	st.initToolsSignals()
	st.initDataSignals()
	if cfg.ConsoleHistoryPath != "" {
		h, err := store.LoadConsoleHistory(cfg.ConsoleHistoryPath)
		if err != nil && cfg.Logger != nil {
			cfg.Logger.Logf("console history is unreadable (%v); starting with an empty history", err)
		}
		st.consoleHist = h
	} else {
		st.consoleHist = store.NewConsoleHistory()
	}
	return st, nil
}

// rowsEqual compares browser row snapshots so unchanged batches do not
// wake bindings.
func rowsEqual(a, b []redisdb.KeyRow) bool {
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

// Post marshals fn onto the window's main thread. Before the window exists
// (tests driving State directly) it runs fn synchronously.
func (s *State) Post(fn func()) {
	if s.ctx != nil {
		s.ctx.Post(fn)
		return
	}
	fn()
}

func (s *State) logf(format string, args ...any) {
	if s.logger != nil {
		s.logger.Logf(format, args...)
	}
}

// Profiles returns the profiles signal for the sidebar list.
func (s *State) Profiles() *ui.Signal[[]store.Profile] { return s.profiles }

// SelectedID returns the selected profile's id signal.
func (s *State) SelectedID() *ui.Signal[string] { return s.selectedID }

// ConnStates returns the per-profile connection state signal.
func (s *State) ConnStates() *ui.Signal[map[string]ConnState] { return s.connStates }

// ConnState reports one profile's connection state. It reads with Get so
// bindings made during view building subscribe to changes.
func (s *State) ConnState(id string) ConnState {
	return s.connStates.Get()[id]
}

func (s *State) setConnState(id string, cs ConnState) {
	next := map[string]ConnState{}
	for k, v := range s.connStates.Peek() {
		next[k] = v
	}
	next[id] = cs
	s.connStates.Set(next)
}

// refresh pushes the document into the profiles signal and persists it.
func (s *State) refresh() error {
	s.profiles.Set(append([]store.Profile(nil), s.doc.Profiles...))
	return store.SaveDocument(s.cfg.ProfilesPath, s.doc)
}

// profile finds the profile for id.
func (s *State) profile(id string) (store.Profile, bool) {
	return s.doc.Profile(id)
}

// --- actions -----------------------------------------------------------

// NewConnection opens the editor with an empty draft.
func (s *State) NewConnection() {
	s.editingID.Set("")
	s.setDraft(store.Profile{})
	s.editorError.Set("")
	s.testState.Set(TestState{})
	s.editorOpen.Set(true)
}

// EditProfile opens the editor for an existing profile. The password field
// starts empty; saving without one keeps the stored secret.
func (s *State) EditProfile(id string) {
	p, ok := s.profile(id)
	if !ok {
		return
	}
	s.editingID.Set(id)
	s.setDraft(p)
	s.editorError.Set("")
	s.testState.Set(TestState{})
	s.editorOpen.Set(true)
}

// CancelEditor closes the editor without saving.
func (s *State) CancelEditor() {
	s.editorOpen.Set(false)
	s.draftURIOpen.Set(false)
}

func (s *State) setDraft(p store.Profile) {
	s.draftURI.Set("")
	s.draftURIOpen.Set(false)
	s.draftName.Set(p.Name)
	host, port := splitAddr("")
	if len(p.Addrs) > 0 {
		host, port = splitAddr(p.Addrs[0])
	}
	s.draftHost.Set(host)
	s.draftPort.Set(port)
	s.draftUser.Set(p.Username)
	s.draftPass.Set("")
	s.draftDB.Set(strconv.Itoa(p.DB))
	s.draftMode.Set(p.Mode)
	if p.Mode == "" {
		s.draftMode.Set(store.ModeDirect)
	}
	s.draftTLS.Set(p.TLS.Enabled)
	s.draftSNI.Set(p.TLS.ServerName)
	s.draftNoTLSV.Set(p.TLS.InsecureSkipVerify)
}

// SelectProfile selects a profile row and restores its browser state.
func (s *State) SelectProfile(id string) {
	if s.selectedID.Get() == id {
		return
	}
	// The tools sheet is scoped to one connection; a switch ends it.
	s.CloseTools()
	// The inspector belongs to the profile's view; a switch ends it.
	s.closeInspector()
	s.selectedID.Set(id)
	s.browserSelected.Set("")
	s.browserSel.Clear()
	s.browserErr.Set("")
	s.mu.Lock()
	sc := s.scanners[id]
	p, _ := s.doc.Profile(id)
	s.mu.Unlock()
	if sc == nil {
		s.resetBrowser(strconv.Itoa(p.DB), 0)
		return
	}
	snap := sc.Snapshot()
	s.browserDB.Set(strconv.Itoa(p.DB))
	s.browserRows.Set(snap.Rows)
	s.browserScanning.Set(snap.Scanning)
	s.browserCapped.Set(snap.Capped)
}

// resetBrowser clears the browser signals; db empty keeps the current one.
func (s *State) resetBrowser(db string, _ int) {
	if db != "" {
		s.browserDB.Set(db)
	}
	s.browserRows.Set([]redisdb.KeyRow{})
	s.browserScanning.Set(false)
	s.browserCapped.Set(false)
	s.browserErr.Set("")
	s.browserSelected.Set("")
}

// startBrowser creates the profile's scanner, resets the view and starts
// the first scan. It runs on the main thread from the connect flow.
func (s *State) startBrowser(id string) {
	s.mu.Lock()
	sess := s.sessions[id]
	s.mu.Unlock()
	if sess == nil {
		return
	}
	p, ok := s.profile(id)
	if !ok {
		return
	}
	if _, exists := s.scanners[id]; exists {
		return
	}

	s.browserDB.Set(strconv.Itoa(p.DB))
	s.browserSelected.Set("")
	s.browserSel.Clear()
	s.browserSort.Set(ui.SortOrder{})
	s.browserErr.Set("")
	s.browserCapped.Set(false)

	sc := redisdb.NewScanner(sess, redisdb.ScannerOptions{
		Count: s.settings.ScanCount,
		Cap:   s.settings.LoadedWindowCap,
	}, redisdb.ScannerEvents{
		Rows: func(rows []redisdb.KeyRow) {
			s.Post(func() {
				if s.scannerFor(id) != nil {
					s.browserRows.Set(rows)
				}
			})
		},
		Scanning: func(active bool) {
			s.Post(func() {
				if s.scannerFor(id) != nil {
					s.browserScanning.Set(active)
				}
			})
		},
		Error: func(msg string) {
			s.Post(func() {
				if s.scannerFor(id) != nil {
					s.browserErr.Set(msg)
					s.logf("scan failed for %s: %s", p.Name, msg)
				}
			})
		},
		Capped: func() {
			s.Post(func() {
				if s.scannerFor(id) != nil {
					s.browserCapped.Set(true)
				}
			})
		},
	})
	s.mu.Lock()
	// A disconnect may have raced the connect result; only keep the
	// scanner when the session is still the live one.
	if s.sessions[id] != sess {
		s.mu.Unlock()
		sc.Close()
		return
	}
	s.scanners[id] = sc
	s.mu.Unlock()
	sc.Refresh()
	// The active connection expands to its databases in the sidebar, so
	// their key counts load with the session.
	s.fetchDBSizes(id)
}

// scannerFor returns the profile's live scanner, or nil.
func (s *State) scannerFor(id string) *redisdb.Scanner {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.scanners[id]
}

// SetBrowserFilter debounces a new filter into the selected profile's
// scan. The view calls it from a Watch on the filter signal.
func (s *State) SetBrowserFilter(filter string) {
	s.browserSel.Clear()
	s.browserSort.Set(ui.SortOrder{})
	sc := s.scannerFor(s.selectedID.Get())
	if sc == nil {
		return
	}
	sc.SetFilter(filter)
}

// SetBrowserDB switches the selected profile's logical database and
// restarts its scan. The rebind dials the server, so it runs off-thread.
func (s *State) SetBrowserDB(db string) {
	id := s.selectedID.Get()
	sc := s.scannerFor(id)
	if sc == nil || s.browserRebind.Get() {
		return
	}
	if s.toolsOpen.Get() {
		s.CloseTools()
	}
	n, err := strconv.Atoi(db)
	if err != nil || n < 0 || n > 15 {
		return
	}
	s.browserRebind.Set(true)
	s.browserErr.Set("")
	s.logf("switching %s to database %d", id, n)
	go func() {
		s.mu.Lock()
		sess := s.sessions[id]
		s.mu.Unlock()
		var err error
		if sess == nil {
			err = errors.New("the connection is closed")
		} else {
			err = sess.RebindDB(n)
		}
		s.Post(func() {
			s.browserRebind.Set(false)
			if err != nil {
				s.browserErr.Set(err.Error())
				s.logf("db switch failed for %s: %v", id, err)
				return
			}
			s.browserDB.Set(db)
			s.browserSelected.Set("")
			s.browserSel.Clear()
			s.browserSort.Set(ui.SortOrder{})
			sc.Refresh()
		})
	}()
}

// BrowserLoadMore continues the selected profile's scan from its cursor.
func (s *State) BrowserLoadMore() {
	sc := s.scannerFor(s.selectedID.Get())
	if sc != nil {
		sc.LoadMore()
	}
}

// BrowserRefresh restarts the selected profile's scan keeping the filter;
// the multi-selection and local sort reset with the fresh window.
func (s *State) BrowserRefresh() {
	s.browserSel.Clear()
	s.browserSort.Set(ui.SortOrder{})
	id := s.selectedID.Get()
	sc := s.scannerFor(id)
	if sc != nil {
		sc.Refresh()
	}
	if id != "" {
		s.refreshReplication(id)
	}
}

// BrowserPrefetch fills TYPE/TTL for the visible row range plus one
// viewport (ADR 0004); the view calls it from an Effect on the visible
// range.
func (s *State) BrowserPrefetch(first, last int) {
	sc := s.scannerFor(s.selectedID.Get())
	if sc != nil {
		sc.Prefetch(first, last)
	}
}

// ConnectProfile opens (or focuses) the profile's tab and starts a
// session when none is running. Failures surface as the row's last
// error, stored on the profile.
func (s *State) ConnectProfile(id string) {
	s.ensureTab(id)
	s.activeTabID.Set(id)
	s.mu.Lock()
	_, open := s.sessions[id]
	s.mu.Unlock()
	s.SelectProfile(id)
	t := s.Tab(id)
	if t != nil {
		s.browserFilter.Set(t.Filter)
		s.restoreTabKey(t)
	}
	if open {
		return
	}
	p, ok := s.profile(id)
	if !ok {
		return
	}
	password, err := s.secrets().ResolvePassword(p)
	if err != nil {
		msg := describeSecretError(err)
		s.setConnState(id, ConnState{Status: redisdb.StatusError, Message: msg})
		s.markFailed(id, msg)
		return
	}

	s.logf("connecting to %s (%s)", firstAddr(p), p.Name)
	sess := redisdb.NewSession(p, func(status redisdb.Status, msg string) {
		s.Post(func() { s.setConnState(id, ConnState{Status: status, Message: msg}) })
	})
	s.mu.Lock()
	s.sessions[id] = sess
	s.mu.Unlock()
	s.setConnState(id, ConnState{Status: redisdb.StatusConnecting})

	go func() {
		err := sess.Connect(sess.Context(), password)
		if err == nil {
			probeCtx, probeCancel := context.WithTimeout(sess.Context(), 5*time.Second)
			sess.HasJSON(probeCtx)
			probeCancel()
		}
		s.Post(func() {
			if err == nil {
				s.logf("connected to %s (%s)", firstAddr(p), p.Name)
				s.setJSONAvail(id, sess.JSONAvailable())
				s.markConnected(id)
				s.startBrowser(id)
				s.refreshReplication(id)
			} else {
				s.logf("connection to %s failed: %v", firstAddr(p), err)
				s.setConnState(id, ConnState{Status: redisdb.StatusError, Message: err.Error()})
				s.markFailed(id, err.Error())
			}
		})
	}()
}

// DisconnectProfile closes the profile's session.
func (s *State) DisconnectProfile(id string) {
	if s.toolsProfile == id || s.toolsOpen.Peek() {
		s.CloseTools()
	}
	s.dropReplication(id)
	s.dropJSONAvail(id)
	s.closeConsoleQueues(id)
	s.mu.Lock()
	sess := s.sessions[id]
	delete(s.sessions, id)
	sc := s.scanners[id]
	delete(s.scanners, id)
	s.mu.Unlock()
	if sc != nil {
		sc.Close()
	}
	if sess == nil {
		return
	}
	s.logf("disconnecting from profile %s", id)
	sess.Close()
	s.setConnState(id, ConnState{Status: redisdb.StatusDisconnected})
	if s.selectedID.Get() == id {
		s.closeInspector()
		s.resetBrowser("", 0)
	}
}

// DisconnectSelected closes the selected profile's session.
func (s *State) DisconnectSelected() { s.DisconnectProfile(s.selectedID.Get()) }

func (s *State) secrets() *store.Secrets { return s.cfg.Secrets }

func (s *State) markConnected(id string) {
	p, ok := s.profile(id)
	if !ok {
		return
	}
	p.LastConnectedAt = store.Now()
	p.LastError = ""
	s.doc.Upsert(p)
	if err := s.refresh(); err != nil {
		s.logf("saving profiles.json failed: %v", err)
	}
	s.fetchMemory(id)
}

// fetchMemory reads used_memory off-thread for the header's memory chip.
func (s *State) fetchMemory(id string) {
	sess := s.sessionFor(id)
	if sess == nil {
		return
	}
	go func() {
		// The session can close while this fetch is in flight; a closed
		// session's client is nil, and Info on nil panics. A client
		// captured before the close only reports an error.
		cl := sess.Client()
		if cl == nil {
			return
		}
		ctx, cancel := context.WithTimeout(sess.Context(), 5*time.Second)
		defer cancel()
		info, err := cl.Info(ctx, "memory").Result()
		used := int64(0)
		if err == nil {
			for _, line := range strings.Split(info, "\r\n") {
				if strings.HasPrefix(line, "used_memory:") {
					if n, err := strconv.ParseInt(strings.TrimPrefix(line, "used_memory:"), 10, 64); err == nil {
						used = n
					}
				}
			}
		}
		s.Post(func() {
			if s.sessionFor(id) == nil {
				return
			}
			next := make(map[string]int64, len(s.memoryBytes.Get())+1)
			for k, v := range s.memoryBytes.Get() {
				next[k] = v
			}
			next[id] = used
			s.memoryBytes.Set(next)
		})
	}()
}

func (s *State) markFailed(id string, msg string) {
	p, ok := s.profile(id)
	if !ok {
		return
	}
	p.LastError = msg
	s.doc.Upsert(p)
	if err := s.refresh(); err != nil {
		s.logf("saving profiles.json failed: %v", err)
	}
}

// ImportURI fills the draft from a pasted redis:// or rediss:// URI
// (Tech_Design §3): scheme → TLS, path → db.
func (s *State) ImportURI() {
	raw := strings.TrimSpace(s.draftURI.Get())
	if raw == "" {
		return
	}
	u, err := store.ParseRedisURI(raw)
	if err != nil {
		s.editorError.Set(err.Error())
		return
	}
	host, port := splitAddr(u.Addr)
	s.draftHost.Set(host)
	s.draftPort.Set(port)
	s.draftTLS.Set(u.TLS)
	if u.Username != "" {
		s.draftUser.Set(u.Username)
	}
	if u.Password != "" {
		s.draftPass.Set(u.Password)
	}
	if u.HasDB {
		s.draftDB.Set(strconv.Itoa(u.DB))
	}
	s.draftURI.Set("")
	s.draftURIOpen.Set(false)
	s.editorError.Set("")
}

// TestConnection dials the draft as it would be saved, without touching
// the stored profile.
func (s *State) TestConnection() {
	if s.testState.Get().Running {
		return
	}
	p, msg, ok := s.draftAsProfile()
	if !ok {
		s.editorError.Set(msg)
		return
	}
	password := s.draftPass.Get()
	if password == "" {
		if id := s.editingID.Get(); id != "" {
			if existing, found := s.profile(id); found {
				if stored, err := s.secrets().ResolvePassword(existing); err == nil {
					password = stored
				}
			}
		}
	}
	s.editorError.Set("")
	s.testState.Set(TestState{Running: true})
	s.logf("testing connection to %s", firstAddr(p))
	go func() {
		err := redisdb.TestConnection(context.Background(), p, password)
		s.Post(func() {
			if err != nil {
				s.testState.Set(TestState{OK: false, Message: err.Error()})
			} else {
				s.testState.Set(TestState{OK: true, Message: "Connected."})
			}
		})
	}()
}

// SaveConnection validates the draft, stores the password per ADR 0002,
// persists the profile, and closes the editor.
func (s *State) SaveConnection() {
	p, msg, ok := s.draftAsProfile()
	if !ok {
		s.editorError.Set(msg)
		return
	}

	// Secrets (ADR 0002): an empty password clears the stored secret; a
	// filled one goes to the OS store, or into the profile when the OS
	// store is unavailable and the settings allow the fallback.
	oldRef := ""
	editing := false
	if id := s.editingID.Get(); id != "" {
		if existing, found := s.profile(id); found {
			editing = true
			oldRef = existing.SecretRef
			p.ID = existing.ID
			p.CreatedAt = existing.CreatedAt
		}
	}
	if p.ID == "" {
		p.ID = store.NewID()
		p.CreatedAt = store.Now()
	}

	password := s.draftPass.Get()
	switch password {
	case "":
		if err := s.secrets().DeleteRef(oldRef); err != nil {
			s.logf("clearing the old secret failed: %v", err)
		}
		p.SecretRef = ""
		p.Password = ""
	default:
		ref, plaintext, err := s.secrets().Put(p.ID, password)
		if err != nil {
			s.editorError.Set(err.Error())
			return
		}
		p.SecretRef = ref
		if plaintext {
			p.Password = password
			s.logf("OS secret store unavailable for %s; password kept in profiles.json", p.Name)
		} else {
			p.Password = ""
		}
		// The old OS-store ref pointed at the same id, so Put replaced
		// it; a leftover file-fallback secret is cleared below.
	}

	if oldRef != "" && strings.HasPrefix(oldRef, store.SecretRefFile) && p.SecretRef != oldRef {
		p.Password = "" // moved out of the file fallback
	}

	s.doc.Upsert(p)
	if err := s.refresh(); err != nil {
		s.editorError.Set(err.Error())
		return
	}
	s.logf("saved profile %s (%s)", p.Name, firstAddr(p))
	s.editorOpen.Set(false)
	s.selectedID.Set(p.ID)
	if editing && p.LastError != "" {
		// The address may have changed; the stale error is cleared and
		// the next connect re-reports.
		p.LastError = ""
		s.doc.Upsert(p)
		_ = s.refresh()
	}
}

// DeleteProfile removes a profile after a destructive-button confirm
// (ADR 0005); it closes any session and deletes the stored secret.
func (s *State) DeleteProfile(id string, confirm func() bool) {
	p, ok := s.profile(id)
	if !ok {
		return
	}
	if confirm != nil && !confirm() {
		return
	}
	s.DisconnectProfile(id)
	if err := s.secrets().DeleteRef(p.SecretRef); err != nil {
		s.logf("deleting the stored secret failed: %v", err)
	}
	if err := s.doc.Remove(id); err != nil {
		return
	}
	if err := s.refresh(); err != nil {
		s.logf("saving profiles.json failed: %v", err)
	}
	if s.selectedID.Get() == id {
		s.selectedID.Set("")
	}
	if s.editingID.Get() == id {
		s.editorOpen.Set(false)
	}
	s.logf("deleted profile %s", p.Name)
}

// Shutdown cancels every open session and scanner; the app calls it on quit.
func (s *State) Shutdown() {
	s.CloseTools()
	s.stopTTLTicker()
	s.mu.Lock()
	sessions := s.sessions
	scanners := s.scanners
	queues := s.consoleQueues
	s.sessions = map[string]*redisdb.Session{}
	s.scanners = map[string]*redisdb.Scanner{}
	s.consoleQueues = map[string]chan consoleJob{}
	s.mu.Unlock()
	for id := range queues {
		close(queues[id])
	}
	for _, sc := range scanners {
		sc.Close()
	}
	for _, sess := range sessions {
		sess.Close()
	}
}

// draftAsProfile validates the editor draft and builds the profile fields
// for save and test. It returns an error message when a required field is
// missing or malformed.
func (s *State) draftAsProfile() (p store.Profile, msg string, ok bool) {
	name := strings.TrimSpace(s.draftName.Get())
	if name == "" {
		return p, "Name is required", false
	}
	addr, err := normalizeHostPort(s.draftHost.Get(), s.draftPort.Get())
	if err != nil {
		return p, err.Error(), false
	}
	mode := s.draftMode.Get()
	if mode != store.ModeDirect {
		return p, "Only direct connections are supported in v0.2 — Sentinel and Cluster arrive in a later release", false
	}
	db, err := parseDB(s.draftDB.Get())
	if err != nil {
		return p, err.Error(), false
	}
	p.Name = name
	p.Mode = mode
	p.Addrs = []string{addr}
	p.Username = strings.TrimSpace(s.draftUser.Get())
	p.DB = db
	p.TLS = store.TLS{
		Enabled:            s.draftTLS.Get(),
		ServerName:         strings.TrimSpace(s.draftSNI.Get()),
		InsecureSkipVerify: s.draftNoTLSV.Get(),
	}
	return p, "", true
}

// splitAddr splits a saved address into the editor's host and port;
// an address without a port takes the Redis default.
func splitAddr(addr string) (host, port string) {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		return "", "6379"
	}
	if h, p, err := net.SplitHostPort(addr); err == nil {
		return h, p
	}
	return strings.TrimSuffix(strings.TrimPrefix(addr, "["), "]"), "6379"
}

// normalizeHostPort validates the editor's host and port and returns the
// address the profile stores, bracketing IPv6 hosts as Redis URLs do.
func normalizeHostPort(host, port string) (string, error) {
	host = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(host, "["), "]"))
	port = strings.TrimSpace(port)
	if host == "" {
		return "", fmt.Errorf("host is required")
	}
	if strings.ContainsAny(host, " \t") {
		return "", fmt.Errorf("host must not contain spaces")
	}
	if port == "" {
		port = "6379"
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return "", fmt.Errorf("port must be a number from 1 to 65535")
	}
	if strings.Contains(host, ":") {
		return net.JoinHostPort(host, port), nil
	}
	return host + ":" + port, nil
}

func parseDB(raw string) (int, error) {
	db := strings.TrimSpace(raw)
	if db == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(db)
	if err != nil || n < 0 || n > 15 {
		return 0, fmt.Errorf("database must be a number from 0 to 15")
	}
	return n, nil
}

func firstAddr(p store.Profile) string {
	if len(p.Addrs) > 0 {
		return p.Addrs[0]
	}
	return "(no address)"
}

// describeSecretError renders secret-store failures for the sidebar.
func describeSecretError(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
