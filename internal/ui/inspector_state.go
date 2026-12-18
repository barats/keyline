package ui

// The inspector's model: signals for the header chrome and per-type
// editors, and the actions behind them. Every Redis call goes through
// internal/redisdb; loads run in cancelable goroutines and post results
// back onto the main thread (Tech_Design §4, §6).

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/barats/keyline/internal/redisdb"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

// String view modes (Tech_Design §6: raw / pretty-JSON / hex in
// ui/editor). Hex is read-only: binary bytes edited as text corrupt.
const (
	StringModeRaw  = "raw"
	StringModeJSON = "json"
	StringModeHex  = "hex"
)

// --- signal setup -------------------------------------------------------

func (s *State) initInspectorSignals() {
	s.inspectorKey = ui.NewSignal("")
	s.inspectorType = ui.NewSignal("")
	s.inspectorLoading = ui.NewSignal(false)
	s.inspectorMeta = ui.NewSignal(redisdb.ValueMeta{})
	s.inspectorWin = ui.NewSignalFunc(redisdb.ValueWindow{}, func(a, b redisdb.ValueWindow) bool { return false })
	s.inspectorErr = ui.NewSignal("")
	s.inspectorOpErr = ui.NewSignal("")
	s.inspectorSaving = ui.NewSignal(false)
	s.inspectorSel = ui.NewSignal("")
	s.inspectorCreate = ui.NewSignal(false)
	s.createType = ui.NewSignal("string")
	s.createName = ui.NewSignal("")
	s.createErr = ui.NewSignal("")
	s.createA = ui.NewSignal("")
	s.createB = ui.NewSignal("")
	s.createTTL = ui.NewSignal("")
	s.renameOpen = ui.NewSignal(false)
	s.renameDraft = ui.NewSignal("")
	s.ttlEditOpen = ui.NewSignal(false)
	s.ttlDraft = ui.NewSignal("")
	s.ttlLeft = ui.NewSignal("")
	s.stringMode = ui.NewSignal(StringModeRaw)
	s.stringNote = ui.NewSignal("")
	s.stringEditorReady = ui.NewSignal(false)
	s.hashSort = ui.NewSignal(ui.SortOrder{})
	s.zsetSort = ui.NewSignal(ui.SortOrder{})
	// Derived row views the editors render: sorted copies of the window
	// recomputed when the window or its sort order changes.
	s.hashRows = ui.NewMemoFunc(
		func() []redisdb.HashEntry { return sortedHash(s.inspectorWin.Get().Hash, s.hashSort.Get()) },
		func(a, b []redisdb.HashEntry) bool { return false })
	s.listRows = ui.NewMemoFunc(
		func() []redisdb.ListEntry { return s.inspectorWin.Get().List },
		func(a, b []redisdb.ListEntry) bool { return false })
	s.setRows = ui.NewMemoFunc(
		func() []string { return s.inspectorWin.Get().Set },
		func(a, b []string) bool { return false })
	s.zsetRows = ui.NewMemoFunc(
		func() []redisdb.ZSetEntry { return sortedZSet(s.inspectorWin.Get().ZSet, s.zsetSort.Get()) },
		func(a, b []redisdb.ZSetEntry) bool { return false })
	s.addA = ui.NewSignal("")
	s.addB = ui.NewSignal("")
	s.editDraft = ui.NewSignal("")
}

// --- open / close -------------------------------------------------------

// OpenKeyRow opens the inspector for a browser row; the row's prefetched
// type seeds the header until LoadMeta reports.
func (s *State) OpenKeyRow(row redisdb.KeyRow) { s.openKey(row.Name, row.Type, false) }

// closeInspector drops the inspector view. The caller runs on the
// main thread.
func (s *State) closeInspector() {
	s.inspectorGen.Add(1)
	s.stopTTLTicker()
	if s.loadCancel != nil {
		s.loadCancel()
		s.loadCancel = nil
	}
	s.inspectorKey.Set("")
	s.inspectorType.Set("")
	s.inspectorLoading.Set(false)
	s.inspectorErr.Set("")
	s.inspectorOpErr.Set("")
	s.inspectorSaving.Set(false)
	s.inspectorSel.Set("")
	s.inspectorCreate.Set(false)
	s.resetStreamState()
	s.renameOpen.Set(false)
	s.ttlEditOpen.Set(false)
	s.ttlLeft.Set("")
	s.stringNote.Set("")
	s.browserSelected.Set("")
}

// CloseInspector closes the inspector (Esc, the close button, and the
// flows that end it).
func (s *State) CloseInspector() {
	if s.inspectorKey.Get() == "" {
		return
	}
	s.closeInspector()
}

// --- load ---------------------------------------------------------------

// inspectorSession returns the session of the selected profile, or nil.
func (s *State) inspectorSession() *redisdb.Session {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sessions[s.selectedID.Get()]
}

// openKey loads a key's meta, applies the size guard, then loads the
// first window. create skips the load: the key does not exist yet, and
// the editors' first save creates it. Every reset lands before the key
// signal flips, so the view's first build already sees the new state.
func (s *State) openKey(name, typ string, create bool) {
	sess := s.inspectorSession()
	if sess == nil {
		return
	}
	s.inspectorGen.Add(1)
	s.stopTTLTicker()
	gen := s.inspectorGen.Load()
	if s.loadCancel != nil {
		// Cancel the previous key's in-flight load.
		s.loadCancel()
		s.loadCancel = nil
	}
	s.inspectorType.Set(typ)
	s.inspectorLoading.Set(!create)
	s.inspectorMeta.Set(redisdb.ValueMeta{Type: typ, MemoryUsage: -1, Total: -1})
	s.inspectorWin.Set(redisdb.ValueWindow{})
	s.inspectorErr.Set("")
	s.inspectorOpErr.Set("")
	s.inspectorSaving.Set(false)
	s.inspectorSel.Set("")
	s.inspectorCreate.Set(create)
	s.resetStreamState()
	s.renameOpen.Set(false)
	s.ttlEditOpen.Set(false)
	s.ttlDraft.Set("")
	s.ttlLeft.Set("")
	s.stringNote.Set("")
	s.addA.Set("")
	s.addB.Set("")
	s.editDraft.Set("")
	s.stringMode.Set(StringModeRaw)
	s.stringJSON.Set("pretty")
	s.stringTree.Set(map[string]bool{})
	s.inspectorKey.Set(name)

	if create {
		return
	}

	ctx, cancel := context.WithCancel(sess.Context())
	s.loadCancel = cancel
	go func() {
		meta, err := sess.LoadMeta(ctx, name)
		s.Post(func() {
			if s.inspectorGen.Load() != gen || s.inspectorKey.Get() != name {
				return
			}
			if err != nil {
				s.inspectorLoading.Set(false)
				s.inspectorErr.Set(err.Error())
				s.logf("inspecting %s failed: %v", name, err)
				return
			}
			s.applyMeta(meta)
			if meta.Missing {
				s.inspectorLoading.Set(false)
				return
			}
			if s.valueOverLimit(meta) {
				// ADR 0005: over the threshold, loading is the user's
				// call.
				s.AskConfirm(confirmRequest{
					Title:   "Large value",
					Message: "Load " + name + " anyway?",
					Detail: fmt.Sprintf("This %s reports %d bytes / %d elements, over the large-value threshold. Loading it may take a while.",
						meta.Type, meta.MemoryUsage, meta.Total),
					Action: "Load anyway",
				}, func() {
					if s.inspectorGen.Load() != gen || s.inspectorKey.Get() != name {
						return
					}
					s.loadInspectorWindow(sess, ctx, name, meta.Type, gen)
				}, func() {
					if s.inspectorGen.Load() == gen && s.inspectorKey.Get() == name {
						s.CloseInspector()
					}
				})
				return
			}
			s.loadInspectorWindow(sess, ctx, name, meta.Type, gen)
		})
	}()
}

// valueOverLimit reports whether the reported size is over the large-
// value threshold: bytes and elements, whichever hits first (ADR 0005).
// Strings guard on bytes only; collections on elements, or bytes when
// MEMORY USAGE reported.
func (s *State) valueOverLimit(meta redisdb.ValueMeta) bool {
	if meta.Total < 0 {
		return false
	}
	if meta.Type == "string" {
		return meta.Total >= s.settings.LargeValueBytes
	}
	if meta.MemoryUsage >= 0 && meta.MemoryUsage >= s.settings.LargeValueBytes {
		return true
	}
	return meta.Total >= s.settings.LargeValueElements
}

// applyMeta stores the meta, syncs the type and keeps the countdown
// ticking.
func (s *State) applyMeta(meta redisdb.ValueMeta) {
	s.inspectorMeta.Set(meta)
	if meta.Type != "" {
		s.inspectorType.Set(meta.Type)
	}
	if meta.TTLKnown && meta.TTL > 0 {
		s.startTTLTicker(time.Now().Add(meta.TTL))
	} else {
		s.stopTTLTicker()
		s.ttlLeft.Set("")
	}
}

// loadInspectorWindow loads the first window of the key's value.
func (s *State) loadInspectorWindow(sess *redisdb.Session, ctx context.Context, key, typ string, gen uint64) {
	if typ == "stream" {
		s.loadStreamInto(sess, ctx, key, gen)
		return
	}
	w, err := sess.LoadWindow(ctx, key, typ, 0, 0)
	s.Post(func() {
		if s.inspectorGen.Load() != gen || s.inspectorKey.Get() != key {
			return
		}
		s.inspectorLoading.Set(false)
		if err != nil {
			s.inspectorErr.Set(err.Error())
			s.logf("loading %s failed: %v", key, err)
			return
		}
		s.setWindow(w)
	})
}

// setWindow stores a freshly loaded window and resets the per-type
// editing state around it.
func (s *State) setWindow(w redisdb.ValueWindow) {
	s.inspectorWin.Set(w)
	s.inspectorSel.Set("")
	s.addA.Set("")
	s.addB.Set("")
	s.editDraft.Set("")
	if w.Type == "string" {
		s.resetStringEditor(w.String)
	}
	if w.Type == "json" {
		s.resetJSONEditor(w.String)
	}
}

// InspectorLoadMore continues the window: cursor pages for hash, set
// and sorted set, the next offset for lists (Tech_Design §6).
func (s *State) InspectorLoadMore() {
	if s.inspectorLoading.Get() || s.inspectorSaving.Get() {
		return
	}
	sess := s.inspectorSession()
	if sess == nil {
		return
	}
	key, typ := s.inspectorKey.Get(), s.inspectorType.Get()
	if key == "" {
		return
	}
	if typ == "stream" {
		s.InspectorStreamLoadOlder()
		return
	}
	w := s.inspectorWin.Get()
	gen := s.inspectorGen.Load()
	s.inspectorLoading.Set(true)
	ctx, cancel := context.WithCancel(sess.Context())
	s.loadCancel = cancel
	go func() {
		more, err := sess.LoadWindow(ctx, key, typ, w.Cursor, w.Offset)
		s.Post(func() {
			if s.inspectorGen.Load() != gen || s.inspectorKey.Get() != key {
				return
			}
			s.inspectorLoading.Set(false)
			if err != nil {
				s.inspectorErr.Set(err.Error())
				return
			}
			s.inspectorWin.Set(mergeWindow(w, more))
		})
	}()
}

// mergeWindow appends a load-more page to the loaded window.
func mergeWindow(base, more redisdb.ValueWindow) redisdb.ValueWindow {
	out := base
	switch base.Type {
	case "hash":
		out.Hash = append(append([]redisdb.HashEntry{}, base.Hash...), more.Hash...)
	case "list":
		out.List = append(append([]redisdb.ListEntry{}, base.List...), more.List...)
	case "set":
		seen := map[string]bool{}
		for _, m := range base.Set {
			seen[m] = true
		}
		out.Set = append([]string{}, base.Set...)
		for _, m := range more.Set {
			if !seen[m] {
				seen[m] = true
				out.Set = append(out.Set, m)
			}
		}
	case "zset":
		out.ZSet = sortedZSet(append(append([]redisdb.ZSetEntry{}, base.ZSet...), more.ZSet...), ui.SortOrder{})
	}
	out.Cursor = more.Cursor
	out.Offset = more.Offset
	out.HasMore = more.HasMore
	out.Total = more.Total
	return out
}

// sortedZSet orders entries by score ascending, stable so equal scores
// keep scan order; a table sort order re-sorts the copy for display.
func sortedZSet(entries []redisdb.ZSetEntry, order ui.SortOrder) []redisdb.ZSetEntry {
	if order.Column == "" {
		for i := 1; i < len(entries); i++ {
			for j := i; j > 0 && entries[j].Score < entries[j-1].Score; j-- {
				entries[j], entries[j-1] = entries[j-1], entries[j]
			}
		}
		return entries
	}
	out := append([]redisdb.ZSetEntry{}, entries...)
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		less := func() bool {
			if order.Column == "member" {
				return a.Member < b.Member
			}
			return a.Score < b.Score
		}
		equal := func() bool {
			if order.Column == "member" {
				return a.Member == b.Member
			}
			return a.Score == b.Score
		}
		if equal() {
			return false
		}
		if order.Descending {
			return !less()
		}
		return less()
	})
	return out
}

// sortedHash applies a table sort order to a copy of the loaded fields.
func sortedHash(entries []redisdb.HashEntry, order ui.SortOrder) []redisdb.HashEntry {
	if order.Column == "" {
		return entries
	}
	out := append([]redisdb.HashEntry{}, entries...)
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		less := func() bool {
			if order.Column == "value" {
				return a.Value < b.Value
			}
			return a.Field < b.Field
		}
		equal := func() bool {
			if order.Column == "value" {
				return a.Value == b.Value
			}
			return a.Field == b.Field
		}
		if equal() {
			return false
		}
		if order.Descending {
			return !less()
		}
		return less()
	})
	return out
}

// --- meta refresh -------------------------------------------------------

// refreshInspectorMeta re-reads the header meta after a value or key
// operation. A key that vanished (Redis deletes empty collections)
// closes the inspector and refreshes the browser.
func (s *State) refreshInspectorMeta() {
	sess := s.inspectorSession()
	if sess == nil {
		return
	}
	key := s.inspectorKey.Get()
	if key == "" {
		return
	}
	gen := s.inspectorGen.Load()
	go func() {
		ctx, cancel := context.WithTimeout(sess.Context(), 5*time.Second)
		defer cancel()
		meta, err := sess.LoadMeta(ctx, key)
		s.Post(func() {
			if s.inspectorGen.Load() != gen || s.inspectorKey.Get() != key {
				return
			}
			if err != nil {
				s.inspectorOpErr.Set(err.Error())
				return
			}
			if meta.Missing {
				// The last element's delete or an outside UNLINK removed
				// the key.
				s.CloseInspector()
				s.BrowserRefresh()
				return
			}
			s.applyMeta(meta)
		})
	}()
}

// --- TTL countdown ------------------------------------------------------

// startTTLTicker posts the remaining seconds once a second until the
// key switches, the meta refreshes, or the inspector closes.
func (s *State) startTTLTicker(deadline time.Time) {
	s.stopTTLTicker()
	stop := make(chan struct{})
	s.ttlStop = stop
	gen := s.inspectorGen.Load()
	key := s.inspectorKey.Get()
	go func() {
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				if s.inspectorGen.Load() != gen {
					return
				}
				left := int64(time.Until(deadline).Seconds())
				if left < 0 {
					left = 0
				}
				s.Post(func() {
					if s.inspectorGen.Load() == gen && s.inspectorKey.Get() == key {
						s.ttlLeft.Set(formatCountdown(left))
					}
				})
			}
		}
	}()
}

func (s *State) stopTTLTicker() {
	if s.ttlStop != nil {
		close(s.ttlStop)
		s.ttlStop = nil
	}
}

// formatCountdown renders remaining seconds as a compact countdown.
func formatCountdown(seconds int64) string {
	switch {
	case seconds <= 0:
		return "expired"
	case seconds < 60:
		return fmt.Sprintf("%ds", seconds)
	case seconds < 3600:
		return fmt.Sprintf("%dm%02ds", seconds/60, seconds%60)
	case seconds < 24*3600:
		return fmt.Sprintf("%dh%02dm", seconds/3600, seconds%60/60)
	default:
		return fmt.Sprintf("%dd %dh", seconds/86400, seconds%86400/3600)
	}
}

// --- string editor ------------------------------------------------------

// resetStringEditor rebuilds the string editor for a value, opening in
// hex when the bytes are not text (Tech_Design §6).
func (s *State) resetStringEditor(value string) {
	mode := StringModeRaw
	if !utf8.ValidString(value) {
		mode = StringModeHex
	}
	s.stringMode.Set(mode)
	s.stringNote.Set("")
	s.setStringEditorText(stringText(value, mode))
	s.applyStringEditorMode(mode)
}

// applyStringEditorMode makes the hex view read-only: binary bytes
// edited as text corrupt on the way back.
func (s *State) applyStringEditorMode(mode string) {
	if s.stringEditor == nil {
		return
	}
	s.stringEditor.ReadOnly = mode == StringModeHex
	s.stringEditor.Refresh()
}

// setStringEditorText swaps the editor buffer's text, dropping edits —
// mode switches reload the saved value.
func (s *State) setStringEditorText(text string) {
	if s.stringEditor == nil {
		s.stringEditor = &editor.State{Buffer: editor.NewBuffer(text)}
		s.stringEditorReady.Set(true)
		return
	}
	s.stringEditor.Buffer.Reset(text)
	s.stringEditor.Buffer.MarkSaved()
}

// stringText renders the value for a mode: the text itself, indented
// JSON, or a hexdump.
func stringText(value, mode string) string {
	switch mode {
	case StringModeJSON:
		var buf bytes.Buffer
		if err := json.Indent(&buf, []byte(value), "", "  "); err == nil {
			return buf.String() + "\n"
		}
		return value
	case StringModeHex:
		return hexdump([]byte(value))
	default:
		return value
	}
}

// SetStringMode switches the string view. Edits reload from the saved
// value; a dirty buffer confirms first (the dialog runs on the main
// thread, as the other native confirms here).
func (s *State) SetStringMode(mode string) {
	if s.stringMode.Get() == mode {
		return
	}
	value := s.inspectorWin.Get().String
	if mode == StringModeJSON {
		var buf bytes.Buffer
		if err := json.Indent(&buf, []byte(value), "", "  "); err != nil {
			s.stringNote.Set("The value is not valid JSON — pretty view needs JSON text.")
			return
		}
	}
	if s.stringEditor != nil && s.stringEditor.Buffer.Modified() {
		s.AskConfirm(confirmRequest{
			Title:   "Switch view?",
			Message: "Switch to the " + mode + " view?",
			Detail:  "Switching views reloads the saved value; unsaved edits are discarded.",
			Action:  "Switch",
		}, func() {
			s.applyStringMode(mode, value)
		}, nil)
		return
	}
	s.applyStringMode(mode, value)
}

// applyStringMode switches the editor once any dirty buffer is resolved.
func (s *State) applyStringMode(mode, value string) {
	s.stringMode.Set(mode)
	s.stringNote.Set("")
	s.setStringEditorText(stringText(value, mode))
	s.applyStringEditorMode(mode)
}

// SaveStringValue writes the editor text back with SET … KEEPTTL. Hex
// mode is read-only, so its Save never fires.
func (s *State) SaveStringValue() {
	if s.inspectorSaving.Get() {
		return
	}
	if s.stringEditor == nil {
		return
	}
	sess := s.inspectorSession()
	if sess == nil {
		return
	}
	key := s.inspectorKey.Get()
	if key == "" {
		return
	}
	value := s.stringEditor.Buffer.String()
	if s.stringMode.Get() == StringModeHex {
		s.stringNote.Set("Hex view is read-only — switch to raw to edit.")
		return
	}
	s.saveOp(func(ctx context.Context) error { return sess.SetString(ctx, key, value) }, func() {
		w := s.inspectorWin.Get()
		w.String = value
		s.inspectorWin.Set(w)
		s.stringEditor.Buffer.MarkSaved()
	}, key)
}

// saveOp runs one value mutation off-thread with a timeout, showing the
// saving state and either the operation error or the patch + meta
// refresh. onDone runs on the main thread after the command succeeded.
func (s *State) saveOp(op func(context.Context) error, onDone func(), key string) {
	sess := s.inspectorSession()
	if sess == nil {
		return
	}
	gen := s.inspectorGen.Load()
	wasMissing := s.inspectorMeta.Get().Missing
	s.inspectorOpErr.Set("")
	s.inspectorSaving.Set(true)
	go func() {
		ctx, cancel := context.WithTimeout(sess.Context(), 5*time.Second)
		defer cancel()
		err := op(ctx)
		s.Post(func() {
			if s.inspectorGen.Load() != gen || s.inspectorKey.Get() != key {
				return
			}
			s.inspectorSaving.Set(false)
			if err != nil {
				s.inspectorOpErr.Set(err.Error())
				s.logf("edit on %s failed: %v", key, err)
				return
			}
			if onDone != nil {
				onDone()
			}
			if wasMissing {
				// First save created the key; the browser lists it now.
				s.BrowserRefresh()
			}
			s.refreshInspectorMeta()
		})
	}()
}

// --- hash edits ---------------------------------------------------------

// AddHashField creates or updates a hash field from the add form.
func (s *State) AddHashField() {
	sess := s.inspectorSession()
	if sess == nil || s.inspectorSaving.Get() {
		return
	}
	key := s.inspectorKey.Get()
	field := strings.TrimSpace(s.addA.Get())
	if field == "" {
		s.inspectorOpErr.Set("Enter a field name.")
		return
	}
	value := s.addB.Get()
	fieldName := field
	s.saveOp(func(ctx context.Context) error {
		return sess.HSetField(ctx, key, fieldName, value)
	}, func() {
		w := s.inspectorWin.Get()
		found := false
		for i := range w.Hash {
			if w.Hash[i].Field == fieldName {
				w.Hash[i].Value = value
				found = true
				break
			}
		}
		if !found {
			w.Hash = append(w.Hash, redisdb.HashEntry{Field: fieldName, Value: value})
			w.Total++
		}
		s.inspectorWin.Set(w)
		s.addA.Set("")
		s.addB.Set("")
	}, key)
}

// SaveSelectedHashField writes the edit form's value to the selected
// field (HSET).
func (s *State) SaveSelectedHashField() {
	sess := s.inspectorSession()
	if sess == nil || s.inspectorSaving.Get() {
		return
	}
	field := s.inspectorSel.Get()
	if field == "" {
		return
	}
	key := s.inspectorKey.Get()
	value := s.editDraft.Get()
	s.saveOp(func(ctx context.Context) error {
		return sess.HSetField(ctx, key, field, value)
	}, func() {
		w := s.inspectorWin.Get()
		for i := range w.Hash {
			if w.Hash[i].Field == field {
				w.Hash[i].Value = value
			}
		}
		s.inspectorWin.Set(w)
	}, key)
}

// DeleteSelectedHashField removes the selected field (HDEL).
func (s *State) DeleteSelectedHashField() {
	sess := s.inspectorSession()
	if sess == nil || s.inspectorSaving.Get() {
		return
	}
	field := s.inspectorSel.Get()
	if field == "" {
		return
	}
	key := s.inspectorKey.Get()
	s.saveOp(func(ctx context.Context) error {
		return sess.HDelFields(ctx, key, field)
	}, func() {
		w := s.inspectorWin.Get()
		kept := w.Hash[:0]
		for _, e := range w.Hash {
			if e.Field != field {
				kept = append(kept, e)
			}
		}
		w.Hash = append([]redisdb.HashEntry{}, kept...)
		w.Total--
		s.inspectorWin.Set(w)
		s.inspectorSel.Set("")
		s.editDraft.Set("")
	}, key)
}

// --- list edits ---------------------------------------------------------

// SaveSelectedListIndex writes the edit form's value to the selected
// index (LSET).
func (s *State) SaveSelectedListIndex() {
	sess := s.inspectorSession()
	if sess == nil || s.inspectorSaving.Get() {
		return
	}
	idx, err := strconv.Atoi(s.inspectorSel.Get())
	if err != nil {
		return
	}
	key := s.inspectorKey.Get()
	value := s.editDraft.Get()
	s.saveOp(func(ctx context.Context) error {
		return sess.ListSet(ctx, key, int64(idx), value)
	}, func() {
		w := s.inspectorWin.Get()
		for i := range w.List {
			if w.List[i].Index == idx {
				w.List[i].Value = value
			}
		}
		s.inspectorWin.Set(w)
	}, key)
}

// ListPush adds the add form's value to the head or the tail (LPUSH /
// RPUSH). The window patches locally when it covers the affected end.
func (s *State) ListPush(head bool) {
	sess := s.inspectorSession()
	if sess == nil || s.inspectorSaving.Get() {
		return
	}
	key := s.inspectorKey.Get()
	value := s.addA.Get()
	if value == "" {
		s.inspectorOpErr.Set("Enter a value to push.")
		return
	}
	s.saveOp(func(ctx context.Context) error {
		return sess.ListPush(ctx, key, value, head)
	}, func() {
		w := s.inspectorWin.Get()
		coversEnd := len(w.List) == int(w.Total)
		if head {
			rows := make([]redisdb.ListEntry, 0, len(w.List)+1)
			rows = append(rows, redisdb.ListEntry{Index: 0, Value: value})
			for _, e := range w.List {
				rows = append(rows, redisdb.ListEntry{Index: e.Index + 1, Value: e.Value})
			}
			w.List = rows
		} else if coversEnd {
			w.List = append(w.List, redisdb.ListEntry{Index: int(w.Total), Value: value})
		}
		w.Total++
		w.Offset = len(w.List)
		w.HasMore = int64(len(w.List)) < w.Total
		s.inspectorWin.Set(w)
		s.addA.Set("")
	}, key)
}

// ListPop removes the head or the tail element (LPOP / RPOP). The tail
// patch only works when the window covers it; otherwise the window
// reloads.
func (s *State) ListPop(head bool) {
	sess := s.inspectorSession()
	if sess == nil || s.inspectorSaving.Get() {
		return
	}
	key := s.inspectorKey.Get()
	if s.inspectorMeta.Get().Total <= 0 {
		return
	}
	reload := !head && len(s.inspectorWin.Get().List) != int(s.inspectorMeta.Get().Total)
	s.saveOp(func(ctx context.Context) error {
		return sess.ListPop(ctx, key, head)
	}, func() {
		if reload {
			s.reloadListWindow(sess, key)
			return
		}
		w := s.inspectorWin.Get()
		if head {
			w.List = append(w.List[:0], w.List[1:]...)
			for i := range w.List {
				w.List[i].Index--
			}
		} else {
			w.List = w.List[:len(w.List)-1]
		}
		w.Total--
		w.Offset = len(w.List)
		w.HasMore = int64(len(w.List)) < w.Total
		s.inspectorWin.Set(w)
		s.inspectorSel.Set("")
		s.editDraft.Set("")
	}, key)
}

// ListRemoveSelected removes the selected element by value (LREM key 1
// value). Duplicate members make a local patch unreliable, so the
// window reloads after the command.
func (s *State) ListRemoveSelected() {
	sess := s.inspectorSession()
	if sess == nil || s.inspectorSaving.Get() {
		return
	}
	idx, err := strconv.Atoi(s.inspectorSel.Get())
	if err != nil {
		return
	}
	w := s.inspectorWin.Get()
	if idx < 0 || idx >= len(w.List) {
		return
	}
	value := w.List[idx].Value
	key := s.inspectorKey.Get()
	s.saveOp(func(ctx context.Context) error {
		return sess.ListRemove(ctx, key, value)
	}, func() {
		s.reloadListWindow(sess, key)
	}, key)
}

// reloadListWindow refetches as many elements as the window had loaded,
// in window-size pages.
func (s *State) reloadListWindow(sess *redisdb.Session, key string) {
	w := s.inspectorWin.Get()
	loaded := len(w.List)
	if loaded == 0 {
		loaded = int(w.Total)
		if loaded > redisdb.InspectorWindowSize {
			loaded = redisdb.InspectorWindowSize
		}
	}
	ctx, cancel := context.WithTimeout(sess.Context(), 10*time.Second)
	defer cancel()
	merged := redisdb.ValueWindow{Type: "list", Total: w.Total}
	for offset := 0; offset < loaded; offset += redisdb.InspectorWindowSize {
		page, err := sess.LoadWindow(ctx, key, "list", 0, offset)
		if err != nil {
			s.inspectorOpErr.Set(err.Error())
			return
		}
		merged.List = append(merged.List, page.List...)
		merged.Total = page.Total
		if !page.HasMore {
			break
		}
	}
	merged.Offset = len(merged.List)
	merged.HasMore = int64(merged.Offset) < merged.Total
	s.inspectorWin.Set(merged)
	s.inspectorSel.Set("")
	s.editDraft.Set("")
}

// --- set and sorted-set edits ------------------------------------------

// SetAddMember adds the add form's member (SADD).
func (s *State) SetAddMember() {
	sess := s.inspectorSession()
	if sess == nil || s.inspectorSaving.Get() {
		return
	}
	key := s.inspectorKey.Get()
	member := s.addA.Get()
	if member == "" {
		s.inspectorOpErr.Set("Enter a member to add.")
		return
	}
	s.saveOp(func(ctx context.Context) error {
		return sess.SetAdd(ctx, key, member)
	}, func() {
		w := s.inspectorWin.Get()
		for _, m := range w.Set {
			if m == member {
				s.addA.Set("")
				return
			}
		}
		w.Set = append(w.Set, member)
		w.Total++
		s.inspectorWin.Set(w)
		s.addA.Set("")
	}, key)
}

// SetRemoveSelected removes the selected member (SREM).
func (s *State) SetRemoveSelected() {
	sess := s.inspectorSession()
	if sess == nil || s.inspectorSaving.Get() {
		return
	}
	member := s.inspectorSel.Get()
	if member == "" {
		return
	}
	key := s.inspectorKey.Get()
	s.saveOp(func(ctx context.Context) error {
		return sess.SetRemove(ctx, key, member)
	}, func() {
		w := s.inspectorWin.Get()
		kept := make([]string, 0, len(w.Set))
		for _, m := range w.Set {
			if m != member {
				kept = append(kept, m)
			}
		}
		w.Set = kept
		w.Total--
		s.inspectorWin.Set(w)
		s.inspectorSel.Set("")
	}, key)
}

// ZSetAddMember adds or updates the add form's member with its score
// (ZADD). Editing a selected member's score goes through the same
// command.
func (s *State) ZSetAddMember(member, scoreText string) {
	sess := s.inspectorSession()
	if sess == nil || s.inspectorSaving.Get() {
		return
	}
	score, err := strconv.ParseFloat(strings.TrimSpace(scoreText), 64)
	if err != nil {
		s.inspectorOpErr.Set("The score must be a number, like 3.5 or -2.")
		return
	}
	if member == "" {
		s.inspectorOpErr.Set("Enter a member.")
		return
	}
	key := s.inspectorKey.Get()
	s.saveOp(func(ctx context.Context) error {
		return sess.ZSetAdd(ctx, key, member, score)
	}, func() {
		w := s.inspectorWin.Get()
		found := false
		for i := range w.ZSet {
			if w.ZSet[i].Member == member {
				w.ZSet[i].Score = score
				found = true
				break
			}
		}
		if !found {
			w.ZSet = append(w.ZSet, redisdb.ZSetEntry{Member: member, Score: score})
		}
		w.ZSet = sortedZSet(w.ZSet, ui.SortOrder{})
		if !found {
			w.Total++
		}
		s.inspectorWin.Set(w)
		s.addA.Set("")
		s.addB.Set("")
	}, key)
}

// ZSetRemoveSelected removes the selected member (ZREM).
func (s *State) ZSetRemoveSelected() {
	sess := s.inspectorSession()
	if sess == nil || s.inspectorSaving.Get() {
		return
	}
	member := s.inspectorSel.Get()
	if member == "" {
		return
	}
	key := s.inspectorKey.Get()
	s.saveOp(func(ctx context.Context) error {
		return sess.ZSetRemove(ctx, key, member)
	}, func() {
		w := s.inspectorWin.Get()
		kept := make([]redisdb.ZSetEntry, 0, len(w.ZSet))
		for _, e := range w.ZSet {
			if e.Member != member {
				kept = append(kept, e)
			}
		}
		w.ZSet = kept
		w.Total--
		s.inspectorWin.Set(w)
		s.inspectorSel.Set("")
	}, key)
}

// --- key operations -----------------------------------------------------

// OpenRename shows the rename form (Tech_Design §6: RENAME with a
// collision check on the target name).
func (s *State) OpenRename() {
	s.renameDraft.Set(s.inspectorKey.Get())
	s.renameOpen.Set(true)
	s.ttlEditOpen.Set(false)
}

// CancelRename hides the rename form.
func (s *State) CancelRename() { s.renameOpen.Set(false) }

// RenameCurrentKey renames the open key to the draft name.
func (s *State) RenameCurrentKey() {
	sess := s.inspectorSession()
	if sess == nil || s.inspectorSaving.Get() {
		return
	}
	from := s.inspectorKey.Get()
	to := strings.TrimSpace(s.renameDraft.Get())
	if to == "" || to == from {
		s.renameOpen.Set(false)
		return
	}
	s.inspectorOpErr.Set("")
	s.inspectorSaving.Set(true)
	gen := s.inspectorGen.Load()
	go func() {
		ctx, cancel := context.WithTimeout(sess.Context(), 5*time.Second)
		defer cancel()
		err := sess.RenameKey(ctx, from, to)
		s.Post(func() {
			if s.inspectorGen.Load() != gen {
				return
			}
			s.inspectorSaving.Set(false)
			if err != nil {
				s.inspectorOpErr.Set(err.Error())
				return
			}
			s.logf("renamed %s to %s", from, to)
			s.CloseInspector()
			s.BrowserRefresh()
		})
	}()
}

// OpenTTLEdit shows the TTL form.
func (s *State) OpenTTLEdit() {
	if ttl := s.inspectorMeta.Get().TTL; s.inspectorMeta.Get().TTLKnown && ttl > 0 {
		s.ttlDraft.Set(formatCountdown(int64(ttl.Seconds())))
	} else {
		s.ttlDraft.Set("")
	}
	s.ttlEditOpen.Set(true)
	s.renameOpen.Set(false)
}

// CancelTTLEdit hides the TTL form.
func (s *State) CancelTTLEdit() { s.ttlEditOpen.Set(false) }

// SetKeyTTL applies the TTL form's duration (EXPIRE).
func (s *State) SetKeyTTL() {
	sess := s.inspectorSession()
	if sess == nil || s.inspectorSaving.Get() {
		return
	}
	ttl, err := parseTTLInput(s.ttlDraft.Get())
	if err != nil {
		s.inspectorOpErr.Set(err.Error())
		return
	}
	key := s.inspectorKey.Get()
	s.inspectorOpErr.Set("")
	s.inspectorSaving.Set(true)
	gen := s.inspectorGen.Load()
	go func() {
		ctx, cancel := context.WithTimeout(sess.Context(), 5*time.Second)
		defer cancel()
		err := sess.ExpireKey(ctx, key, ttl)
		s.Post(func() {
			if s.inspectorGen.Load() != gen {
				return
			}
			s.inspectorSaving.Set(false)
			if err != nil {
				s.inspectorOpErr.Set(err.Error())
				return
			}
			s.ttlEditOpen.Set(false)
			s.BrowserRefresh()
			s.refreshInspectorMeta()
		})
	}()
}

// ClearKeyTTL removes the key's expiry (PERSIST).
func (s *State) ClearKeyTTL() {
	sess := s.inspectorSession()
	if sess == nil || s.inspectorSaving.Get() {
		return
	}
	key := s.inspectorKey.Get()
	s.inspectorOpErr.Set("")
	s.inspectorSaving.Set(true)
	gen := s.inspectorGen.Load()
	go func() {
		ctx, cancel := context.WithTimeout(sess.Context(), 5*time.Second)
		defer cancel()
		err := sess.PersistKey(ctx, key)
		s.Post(func() {
			if s.inspectorGen.Load() != gen {
				return
			}
			s.inspectorSaving.Set(false)
			if err != nil {
				s.inspectorOpErr.Set(err.Error())
				return
			}
			s.ttlEditOpen.Set(false)
			s.BrowserRefresh()
			s.refreshInspectorMeta()
		})
	}()
}

// DeleteCurrentKey unlinks the open key, or the browser's selected key
// when the inspector is closed (⌘⌫, Tech_Design §9). confirm, when
// given, decides; the caller honors the confirm-on-delete setting.
func (s *State) DeleteCurrentKey() {
	sess := s.inspectorSession()
	if sess == nil || s.inspectorSaving.Get() {
		return
	}
	key := s.inspectorKey.Get()
	if key == "" {
		key = s.browserSelected.Get()
	}
	if key == "" {
		return
	}
	wasSelected := s.browserSelected.Get()
	s.inspectorSaving.Set(true)
	go func() {
		ctx, cancel := context.WithTimeout(sess.Context(), 5*time.Second)
		defer cancel()
		err := sess.DeleteKey(ctx, key)
		s.Post(func() {
			s.inspectorSaving.Set(false)
			if err != nil {
				if s.inspectorKey.Get() == key {
					s.inspectorOpErr.Set(err.Error())
				} else {
					s.browserErr.Set(err.Error())
				}
				s.logf("deleting %s failed: %v", key, err)
				return
			}
			s.logf("deleted key %s", key)
			if s.inspectorKey.Get() == key {
				s.CloseInspector()
			} else if wasSelected == key {
				s.browserSelected.Set("")
			}
			s.BrowserRefresh()
		})
	}()
}

// --- create-key flow ----------------------------------------------------

// OpenCreateKey starts the create-key flow: the type-aware panel opens
// with name, type, optional TTL and a type-specific starting entry
// (Tech_Design §6).
func (s *State) OpenCreateKey() {
	s.createName.Set("")
	s.createType.Set("string")
	s.createErr.Set("")
	s.createA.Set("")
	s.createB.Set("")
	s.createTTL.Set("")
	s.createPanelOpen.Set(true)
}

// CancelCreateKey backs out of the create flow.
func (s *State) CancelCreateKey() {
	s.createPanelOpen.Set(false)
	s.inspectorCreate.Set(false)
	s.inspectorKey.Set("")
	s.createErr.Set("")
}

// ConfirmCreateKey validates the name, refuses collisions, and either
// creates the key atomically with its starting entry (and opens the
// inspector on it) or opens the pending-key editor when the entry is
// empty (first edit creates it).
func (s *State) ConfirmCreateKey() {
	sess := s.inspectorSession()
	if sess == nil {
		return
	}
	name := strings.TrimSpace(s.createName.Get())
	if name == "" {
		s.createErr.Set("Enter a key name.")
		return
	}
	typ := s.createType.Get()
	switch typ {
	case "string", "hash", "list", "set", "zset", "stream":
	case "json":
		if !s.activeJSONAvailable() {
			s.createErr.Set("RedisJSON is not available on this server.")
			return
		}
	default:
		s.createErr.Set("Pick a type to edit.")
		return
	}
	ttlRaw := strings.TrimSpace(s.createTTL.Get())
	var ttl time.Duration
	if ttlRaw != "" {
		d, err := parseTTLInput(ttlRaw)
		if err != nil {
			s.createErr.Set(err.Error())
			return
		}
		ttl = d
	}
	a := s.createA.Get()
	b := s.createB.Get()
	if typ == "json" {
		if strings.TrimSpace(a) == "" {
			a = "{}"
		}
		if !json.Valid([]byte(a)) {
			s.createErr.Set("The starting value must be valid JSON.")
			return
		}
	}
	if typ == "zset" && a != "" {
		if _, err := strconv.ParseFloat(strings.TrimSpace(b), 64); err != nil {
			s.createErr.Set("The score must be a number, like 3.5 or -2.")
			return
		}
		b = strings.TrimSpace(b)
	}
	s.createErr.Set("")
	ctx, cancel := context.WithTimeout(sess.Context(), 5*time.Second)
	defer cancel()
	exists, err := sess.KeyExists(ctx, name)
	if err != nil {
		s.createErr.Set(err.Error())
		return
	}
	if exists {
		s.createErr.Set(fmt.Sprintf("A key named %q already exists — rename it instead.", name))
		return
	}
	if a != "" {
		if err := sess.CreateKey(ctx, name, typ, a, b, ttl); err != nil {
			s.createErr.Set(err.Error())
			return
		}
		s.createPanelOpen.Set(false)
		s.openKey(name, typ, false)
		s.BrowserRefresh()
		return
	}
	s.createPanelOpen.Set(false)
	s.openKey(name, typ, true)
}

// --- copy actions -------------------------------------------------------

// CopyInspectorKey puts the open key's name on the clipboard.
func (s *State) CopyInspectorKey() {
	key := s.inspectorKey.Get()
	if key == "" || s.ctx == nil {
		return
	}
	s.ctx.Clipboard().SetText(key)
}

// CopyInspectorValue puts the value on the clipboard: the string's
// text, or the selected row's value. Nothing selected in a collection
// copies nothing.
func (s *State) CopyInspectorValue() {
	if s.ctx == nil || s.inspectorKey.Get() == "" {
		return
	}
	w := s.inspectorWin.Get()
	sel := s.inspectorSel.Get()
	var text string
	switch w.Type {
	case "string":
		text = w.String
	case "hash":
		for _, e := range w.Hash {
			if e.Field == sel {
				text = e.Value
			}
		}
	case "list":
		if idx, err := strconv.Atoi(sel); err == nil && idx >= 0 && idx < len(w.List) {
			text = w.List[idx].Value
		}
	case "set":
		text = sel
	case "zset":
		text = sel
	}
	if text == "" {
		return
	}
	s.ctx.Clipboard().SetText(text)
}

// SelectInspectorEntry stores the selected row's identity and fills the
// edit draft with its current value. listKey is the row's index as a
// decimal string; the collections key by field name or member.
func (s *State) SelectInspectorEntry(key string) {
	s.inspectorSel.Set(key)
	w := s.inspectorWin.Get()
	switch w.Type {
	case "hash":
		for _, e := range w.Hash {
			if e.Field == key {
				s.editDraft.Set(e.Value)
			}
		}
	case "list":
		if idx, err := strconv.Atoi(key); err == nil && idx >= 0 && idx < len(w.List) {
			s.editDraft.Set(w.List[idx].Value)
		}
	case "zset":
		for _, e := range w.ZSet {
			if e.Member == key {
				s.editDraft.Set(formatScore(e.Score))
			}
		}
	default:
		s.editDraft.Set("")
	}
}

func formatScore(score float64) string {
	return strconv.FormatFloat(score, 'f', -1, 64)
}

// --- input helpers ------------------------------------------------------

// parseTTLInput reads a TTL as seconds ("300"), a Go duration ("90s",
// "5m", "1h30m"), or days ("2d").
func parseTTLInput(raw string) (time.Duration, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, errors.New("enter a duration like 300, 90s, 5m or 2d")
	}
	if strings.HasSuffix(raw, "d") {
		if n, err := strconv.ParseFloat(strings.TrimSuffix(raw, "d"), 64); err == nil && n > 0 {
			return time.Duration(n * 24 * float64(time.Hour)), nil
		}
	}
	if d, err := time.ParseDuration(raw); err == nil {
		if d <= 0 {
			return 0, errors.New("the TTL must be positive — clearing it is the PERSIST button's job")
		}
		return d, nil
	}
	if n, err := strconv.Atoi(raw); err == nil {
		if n <= 0 {
			return 0, errors.New("the TTL must be positive — clearing it is the PERSIST button's job")
		}
		return time.Duration(n) * time.Second, nil
	}
	return 0, errors.New("enter a duration like 300, 90s, 5m or 2d")
}

// hexdump renders bytes in hexdump -C layout, the standard view for
// binary values.
func hexdump(data []byte) string {
	var out strings.Builder
	for off := 0; off < len(data); off += 16 {
		end := min(off+16, len(data))
		chunk := data[off:end]
		fmt.Fprintf(&out, "%08x  ", off)
		for i := 0; i < 16; i++ {
			if i == 8 {
				out.WriteByte(' ')
			}
			if i < len(chunk) {
				fmt.Fprintf(&out, "%02x ", chunk[i])
			} else {
				out.WriteString("   ")
			}
		}
		out.WriteString(" |")
		for _, b := range chunk {
			if b >= 0x20 && b < 0x7f {
				out.WriteByte(b)
			} else {
				out.WriteByte('.')
			}
		}
		out.WriteString("|\n")
	}
	return out.String()
}
