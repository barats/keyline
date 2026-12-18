package ui

// Streams (v0.3, Tech_Design §6/§16): the stream inspector — newest-first
// entry windows (100 per page), entry composer, delete/trim, and consumer
// group inspection/actions under the entries.

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/barats/keyline/internal/redisdb"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (s *State) initStreamSignals() {
	s.streamWin = ui.NewSignalFunc(redisdb.StreamWindow{}, func(a, b redisdb.StreamWindow) bool { return false })
	s.streamLoading = ui.NewSignal(false)
	s.streamErr = ui.NewSignal("")
	s.streamSel = ui.NewSignal("")
	s.streamGroups = ui.NewSignalFunc([]redisdb.StreamGroup{}, func(a, b []redisdb.StreamGroup) bool { return false })
	s.streamGroupsLoaded = ui.NewSignal(false)
	s.streamGroupsErr = ui.NewSignal("")
	s.streamGroupSel = ui.NewSignal("")
	s.streamConsumers = ui.NewSignalFunc([]redisdb.StreamConsumer{}, func(a, b []redisdb.StreamConsumer) bool { return false })
	s.streamConsumersErr = ui.NewSignal("")
	s.streamPending = ui.NewSignalFunc(redisdb.StreamPendingPage{}, func(a, b redisdb.StreamPendingPage) bool { return false })
	s.streamPendingLoading = ui.NewSignal(false)
	s.streamPendingErr = ui.NewSignal("")
	s.streamPendingSel = ui.NewSignal("")
	s.streamAddID = ui.NewSignal("")
	s.streamAddField = ui.NewSignal("")
	s.streamAddValue = ui.NewSignal("")
	s.streamDraftFields = ui.NewSignalFunc([]redisdb.HashEntry{}, func(a, b []redisdb.HashEntry) bool { return false })
	s.streamTrimOpen = ui.NewSignal(false)
	s.streamTrimMode = ui.NewSignal("MAXLEN")
	s.streamTrimThreshold = ui.NewSignal("")
	s.streamTrimApprox = ui.NewSignal(false)
	s.streamTrimErr = ui.NewSignal("")
	s.streamGroupCreate = ui.NewSignal(false)
	s.streamGroupName = ui.NewSignal("")
	s.streamGroupStart = ui.NewSignal("0")
	s.streamGroupErr = ui.NewSignal("")
	s.streamSetIDDraft = ui.NewSignal("")
}

func (s *State) resetStreamState() {
	s.streamWin.Set(redisdb.StreamWindow{})
	s.streamLoading.Set(false)
	s.streamErr.Set("")
	s.streamSel.Set("")
	s.streamGroups.Set([]redisdb.StreamGroup{})
	s.streamGroupsLoaded.Set(false)
	s.streamGroupsErr.Set("")
	s.streamGroupSel.Set("")
	s.streamConsumers.Set([]redisdb.StreamConsumer{})
	s.streamConsumersErr.Set("")
	s.streamPending.Set(redisdb.StreamPendingPage{})
	s.streamPendingLoading.Set(false)
	s.streamPendingErr.Set("")
	s.streamPendingSel.Set("")
	s.streamAddID.Set("")
	s.streamAddField.Set("")
	s.streamAddValue.Set("")
	s.streamDraftFields.Set([]redisdb.HashEntry{})
	s.streamTrimOpen.Set(false)
	s.streamTrimMode.Set("MAXLEN")
	s.streamTrimThreshold.Set("")
	s.streamTrimApprox.Set(false)
	s.streamTrimErr.Set("")
	s.streamGroupCreate.Set(false)
	s.streamGroupName.Set("")
	s.streamGroupStart.Set("0")
	s.streamGroupErr.Set("")
	s.streamSetIDDraft.Set("")
}

// --- loads -----------------------------------------------------------------

// loadStreamInto loads the newest window and the group list for a key.
func (s *State) loadStreamInto(sess *redisdb.Session, ctx context.Context, key string, gen uint64) {
	w, err := sess.LoadStreamWindow(ctx, key, "", redisdb.StreamWindowSize)
	groups, gerr := sess.StreamGroups(ctx, key)
	s.Post(func() {
		if s.inspectorGen.Load() != gen || s.inspectorKey.Get() != key {
			return
		}
		s.inspectorLoading.Set(false)
		s.streamLoading.Set(false)
		if err != nil {
			s.streamErr.Set(err.Error())
			s.inspectorErr.Set(err.Error())
			s.logf("loading stream %s failed: %v", key, err)
			return
		}
		s.streamWin.Set(w)
		s.streamGroups.Set(groups)
		s.streamGroupsLoaded.Set(true)
		if gerr != nil {
			s.streamGroupsErr.Set(gerr.Error())
		} else {
			s.streamGroupsErr.Set("")
		}
	})
}

// InspectorStreamLoadOlder appends the next older page from the cursor.
func (s *State) InspectorStreamLoadOlder() {
	if s.streamLoading.Get() || s.inspectorLoading.Get() {
		return
	}
	sess := s.inspectorSession()
	key := s.inspectorKey.Get()
	if sess == nil || key == "" || s.inspectorType.Get() != "stream" {
		return
	}
	w := s.streamWin.Get()
	if !w.HasMore || w.Cursor == "" {
		return
	}
	gen := s.inspectorGen.Load()
	s.streamLoading.Set(true)
	ctx, cancel := context.WithCancel(sess.Context())
	s.loadCancel = cancel
	go func() {
		more, err := sess.LoadStreamWindow(ctx, key, w.Cursor, redisdb.StreamWindowSize)
		s.Post(func() {
			if s.inspectorGen.Load() != gen || s.inspectorKey.Get() != key {
				return
			}
			s.streamLoading.Set(false)
			if err != nil {
				s.streamErr.Set(err.Error())
				return
			}
			merged := w
			merged.Entries = append(append([]redisdb.StreamEntry{}, w.Entries...), more.Entries...)
			merged.Total = more.Total
			merged.HasMore = more.HasMore
			merged.Cursor = more.Cursor
			if merged.Cursor == "" && len(merged.Entries) > 0 {
				merged.Cursor = merged.Entries[len(merged.Entries)-1].ID
			}
			s.streamWin.Set(merged)
		})
	}()
}

// StreamRefresh reloads the newest window, groups and meta.
func (s *State) StreamRefresh() {
	sess := s.inspectorSession()
	key := s.inspectorKey.Get()
	if sess == nil || key == "" || s.inspectorType.Get() != "stream" {
		return
	}
	gen := s.inspectorGen.Load()
	s.streamErr.Set("")
	s.inspectorOpErr.Set("")
	s.inspectorSaving.Set(false)
	s.streamLoading.Set(true)
	go func() {
		ctx, cancel := context.WithTimeout(sess.Context(), 15*time.Second)
		defer cancel()
		s.loadStreamInto(sess, ctx, key, gen)
	}()
}

// --- entry actions ---------------------------------------------------------

// StreamAppendDraftField moves the composer's field/value into the pending
// field list so one XADD can carry several pairs.
func (s *State) StreamAppendDraftField() {
	field := strings.TrimSpace(s.streamAddField.Get())
	if field == "" {
		s.streamErr.Set("Enter a field name.")
		return
	}
	next := append(append([]redisdb.HashEntry{}, s.streamDraftFields.Get()...), redisdb.HashEntry{
		Field: field, Value: s.streamAddValue.Get(),
	})
	s.streamDraftFields.Set(next)
	s.streamAddField.Set("")
	s.streamAddValue.Set("")
}

// StreamRemoveDraftField removes one pending field row.
func (s *State) StreamRemoveDraftField(i int) {
	cur := s.streamDraftFields.Get()
	if i < 0 || i >= len(cur) {
		return
	}
	next := append(append([]redisdb.HashEntry{}, cur[:i]...), cur[i+1:]...)
	s.streamDraftFields.Set(next)
}

// StreamAddEntry appends one entry (XADD) to the open stream. Draft fields
// plus the composer's pair are sent; an empty ID asks for an auto ID.
func (s *State) StreamAddEntry() {
	sess := s.inspectorSession()
	key := s.inspectorKey.Get()
	if sess == nil || key == "" || s.inspectorSaving.Get() {
		return
	}
	fields := append([]redisdb.HashEntry{}, s.streamDraftFields.Get()...)
	if f := strings.TrimSpace(s.streamAddField.Get()); f != "" {
		fields = append(fields, redisdb.HashEntry{Field: f, Value: s.streamAddValue.Get()})
	}
	if len(fields) == 0 {
		s.streamErr.Set("Add at least one field and value.")
		return
	}
	id := strings.TrimSpace(s.streamAddID.Get())
	if id == "" {
		id = "*"
	}
	gen := s.inspectorGen.Load()
	wasCreate := s.inspectorCreate.Get()
	s.streamErr.Set("")
	s.inspectorOpErr.Set("")
	s.inspectorSaving.Set(true)
	go func() {
		ctx, cancel := context.WithTimeout(sess.Context(), 10*time.Second)
		defer cancel()
		newID, err := sess.AddStreamEntry(ctx, key, id, fields)
		s.Post(func() {
			if s.inspectorGen.Load() != gen || s.inspectorKey.Get() != key {
				return
			}
			s.inspectorSaving.Set(false)
			if err != nil {
				s.streamErr.Set(err.Error())
				return
			}
			s.logf("added stream entry %s to %s", newID, key)
			s.streamDraftFields.Set([]redisdb.HashEntry{})
			s.streamAddID.Set("")
			s.streamAddField.Set("")
			s.streamAddValue.Set("")
			if wasCreate {
				s.inspectorCreate.Set(false)
				s.BrowserRefresh()
			}
			s.StreamRefresh()
			s.refreshInspectorMeta()
		})
	}()
}

// AskDeleteStreamEntry deletes one entry (XDEL), confirmed per the
// confirm-on-delete setting.
func (s *State) AskDeleteStreamEntry(id string) {
	if id == "" {
		return
	}
	if s.settings.ConfirmDelete {
		s.AskConfirm(confirmRequest{
			Title:       "Delete stream entry?",
			Message:     "Delete entry " + id + "?",
			Detail:      "XDEL removes the entry from the stream. This cannot be undone.",
			Action:      "Delete",
			Destructive: true,
		}, func() { s.DeleteStreamEntry(id) }, nil)
		return
	}
	s.DeleteStreamEntry(id)
}

func (s *State) DeleteStreamEntry(id string) {
	sess := s.inspectorSession()
	key := s.inspectorKey.Get()
	if sess == nil || key == "" || s.inspectorSaving.Get() {
		return
	}
	gen := s.inspectorGen.Load()
	s.streamErr.Set("")
	s.inspectorSaving.Set(true)
	go func() {
		ctx, cancel := context.WithTimeout(sess.Context(), 10*time.Second)
		defer cancel()
		_, err := sess.DeleteStreamEntry(ctx, key, id)
		s.Post(func() {
			if s.inspectorGen.Load() != gen || s.inspectorKey.Get() != key {
				return
			}
			s.inspectorSaving.Set(false)
			if err != nil {
				s.streamErr.Set(err.Error())
				return
			}
			s.streamSel.Set("")
			s.StreamRefresh()
			s.refreshInspectorMeta()
		})
	}()
}

// OpenStreamTrim shows the trim form (MAXLEN / MINID, threshold, approx).
func (s *State) OpenStreamTrim() {
	s.streamTrimMode.Set("MAXLEN")
	s.streamTrimThreshold.Set("")
	s.streamTrimApprox.Set(false)
	s.streamTrimErr.Set("")
	s.streamTrimOpen.Set(true)
}

// CancelStreamTrim hides the trim form.
func (s *State) CancelStreamTrim() { s.streamTrimOpen.Set(false) }

// ConfirmStreamTrim confirms and runs XTRIM with the form's rule.
func (s *State) ConfirmStreamTrim() {
	mode := strings.ToUpper(strings.TrimSpace(s.streamTrimMode.Get()))
	if mode != "MAXLEN" && mode != "MINID" {
		s.streamTrimErr.Set("Pick MAXLEN or MINID.")
		return
	}
	threshold := strings.TrimSpace(s.streamTrimThreshold.Get())
	if threshold == "" {
		s.streamTrimErr.Set("Enter a trim threshold.")
		return
	}
	approx := s.streamTrimApprox.Get()
	s.streamTrimErr.Set("")
	rule := "XTRIM " + mode
	if approx {
		rule += " ~"
	}
	rule += " " + threshold
	s.AskConfirm(confirmRequest{
		Title:       "Trim stream?",
		Message:     "Run " + rule + "?",
		Detail:      "Trimming permanently removes stream entries and cannot be undone.",
		Action:      "Trim",
		Destructive: true,
	}, func() { s.TrimStream(mode, threshold, approx) }, nil)
}

// TrimStream executes XTRIM after confirmation and reloads the stream.
func (s *State) TrimStream(mode, threshold string, approx bool) {
	sess := s.inspectorSession()
	key := s.inspectorKey.Get()
	if sess == nil || key == "" || s.inspectorSaving.Get() {
		return
	}
	gen := s.inspectorGen.Load()
	s.streamErr.Set("")
	s.inspectorSaving.Set(true)
	go func() {
		ctx, cancel := context.WithTimeout(sess.Context(), 15*time.Second)
		defer cancel()
		_, err := sess.TrimStream(ctx, key, mode, threshold, approx)
		s.Post(func() {
			if s.inspectorGen.Load() != gen || s.inspectorKey.Get() != key {
				return
			}
			s.inspectorSaving.Set(false)
			if err != nil {
				s.streamTrimErr.Set(err.Error())
				s.streamErr.Set(err.Error())
				return
			}
			s.streamTrimOpen.Set(false)
			s.StreamRefresh()
			s.refreshInspectorMeta()
		})
	}()
}

// --- group actions ---------------------------------------------------------

// OpenCreateStreamGroup shows the group create form.
func (s *State) OpenCreateStreamGroup() {
	s.streamGroupName.Set("")
	s.streamGroupStart.Set("0")
	s.streamGroupErr.Set("")
	s.streamGroupCreate.Set(true)
}

// CancelCreateStreamGroup hides the group create form.
func (s *State) CancelCreateStreamGroup() {
	s.streamGroupCreate.Set(false)
	s.streamGroupErr.Set("")
}

// ConfirmCreateStreamGroup creates a consumer group (XGROUP CREATE).
func (s *State) ConfirmCreateStreamGroup() {
	sess := s.inspectorSession()
	key := s.inspectorKey.Get()
	if sess == nil || key == "" || s.inspectorSaving.Get() {
		return
	}
	name := strings.TrimSpace(s.streamGroupName.Get())
	if name == "" {
		s.streamGroupErr.Set("Enter a consumer group name.")
		return
	}
	start := strings.TrimSpace(s.streamGroupStart.Get())
	if start == "" {
		start = "0"
	}
	gen := s.inspectorGen.Load()
	s.streamGroupErr.Set("")
	s.inspectorSaving.Set(true)
	go func() {
		ctx, cancel := context.WithTimeout(sess.Context(), 10*time.Second)
		defer cancel()
		err := sess.CreateStreamGroup(ctx, key, name, start)
		s.Post(func() {
			if s.inspectorGen.Load() != gen || s.inspectorKey.Get() != key {
				return
			}
			s.inspectorSaving.Set(false)
			if err != nil {
				s.streamGroupErr.Set(err.Error())
				return
			}
			s.streamGroupCreate.Set(false)
			s.streamGroupsErr.Set("")
			s.reloadStreamGroups(sess, key, gen)
			s.refreshInspectorMeta()
		})
	}()
}

// AskDeleteStreamGroup destroys the named group after confirmation.
func (s *State) AskDeleteStreamGroup(name string) {
	if name == "" {
		return
	}
	s.AskConfirm(confirmRequest{
		Title:       "Delete consumer group?",
		Message:     "Delete group " + name + "?",
		Detail:      "XGROUP DESTROY removes the group and its pending entries. This cannot be undone.",
		Action:      "Delete group",
		Destructive: true,
	}, func() { s.DeleteStreamGroup(name) }, nil)
}

// DeleteStreamGroup runs XGROUP DESTROY and reloads groups.
func (s *State) DeleteStreamGroup(name string) {
	sess := s.inspectorSession()
	key := s.inspectorKey.Get()
	if sess == nil || key == "" || s.inspectorSaving.Get() {
		return
	}
	gen := s.inspectorGen.Load()
	s.streamGroupsErr.Set("")
	s.inspectorSaving.Set(true)
	go func() {
		ctx, cancel := context.WithTimeout(sess.Context(), 10*time.Second)
		defer cancel()
		err := sess.DeleteStreamGroup(ctx, key, name)
		s.Post(func() {
			if s.inspectorGen.Load() != gen || s.inspectorKey.Get() != key {
				return
			}
			s.inspectorSaving.Set(false)
			if err != nil {
				s.streamGroupsErr.Set(err.Error())
				return
			}
			if s.streamGroupSel.Get() == name {
				s.streamGroupSel.Set("")
				s.streamConsumers.Set([]redisdb.StreamConsumer{})
				s.streamPending.Set(redisdb.StreamPendingPage{})
				s.streamSetIDDraft.Set("")
			}
			s.reloadStreamGroups(sess, key, gen)
		})
	}()
}

// reloadStreamGroups fetches XINFO GROUPS and updates the signal.
func (s *State) reloadStreamGroups(sess *redisdb.Session, key string, gen uint64) {
	go func() {
		ctx, cancel := context.WithTimeout(sess.Context(), 10*time.Second)
		defer cancel()
		groups, err := sess.StreamGroups(ctx, key)
		s.Post(func() {
			if s.inspectorGen.Load() != gen || s.inspectorKey.Get() != key {
				return
			}
			if err != nil {
				s.streamGroupsErr.Set(err.Error())
				return
			}
			s.streamGroupsErr.Set("")
			s.streamGroups.Set(groups)
			s.streamGroupsLoaded.Set(true)
		})
	}()
}

// SelectStreamGroup loads a group's consumers and pending page.
func (s *State) SelectStreamGroup(name string) {
	s.streamGroupSel.Set(name)
	s.streamConsumers.Set([]redisdb.StreamConsumer{})
	s.streamConsumersErr.Set("")
	s.streamPending.Set(redisdb.StreamPendingPage{})
	s.streamPendingErr.Set("")
	s.streamPendingSel.Set("")
	s.streamSetIDDraft.Set("")
	if name == "" {
		return
	}
	sess := s.inspectorSession()
	key := s.inspectorKey.Get()
	if sess == nil || key == "" {
		return
	}
	gen := s.inspectorGen.Load()
	s.streamPendingLoading.Set(true)
	go func() {
		ctx, cancel := context.WithTimeout(sess.Context(), 10*time.Second)
		defer cancel()
		consumers, cerr := sess.StreamConsumers(ctx, key, name)
		page, perr := sess.StreamPending(ctx, key, name, "", redisdb.StreamWindowSize)
		s.Post(func() {
			if s.inspectorGen.Load() != gen || s.inspectorKey.Get() != key || s.streamGroupSel.Get() != name {
				return
			}
			s.streamPendingLoading.Set(false)
			s.streamConsumers.Set(consumers)
			if cerr != nil {
				s.streamConsumersErr.Set(cerr.Error())
			} else {
				s.streamConsumersErr.Set("")
			}
			if perr != nil {
				s.streamPendingErr.Set(perr.Error())
				return
			}
			s.streamPendingErr.Set("")
			s.streamPending.Set(page)
		})
	}()
}

// StreamPendingLoadMore appends the next page of pending entries.
func (s *State) StreamPendingLoadMore() {
	if s.streamPendingLoading.Get() {
		return
	}
	sess := s.inspectorSession()
	key, group := s.inspectorKey.Get(), s.streamGroupSel.Get()
	if sess == nil || key == "" || group == "" {
		return
	}
	cur := s.streamPending.Get()
	if !cur.HasMore || cur.Start == "" {
		return
	}
	gen := s.inspectorGen.Load()
	s.streamPendingLoading.Set(true)
	go func() {
		ctx, cancel := context.WithTimeout(sess.Context(), 10*time.Second)
		defer cancel()
		next, err := sess.StreamPending(ctx, key, group, cur.Start, redisdb.StreamWindowSize)
		s.Post(func() {
			if s.inspectorGen.Load() != gen || s.inspectorKey.Get() != key || s.streamGroupSel.Get() != group {
				return
			}
			s.streamPendingLoading.Set(false)
			if err != nil {
				s.streamPendingErr.Set(err.Error())
				return
			}
			merged := cur
			merged.Entries = append(append([]redisdb.StreamPendingEntry{}, cur.Entries...), next.Entries...)
			merged.HasMore = next.HasMore
			merged.Start = next.Start
			merged.Summary = next.Summary
			s.streamPending.Set(merged)
		})
	}()
}

// AckStreamPending acknowledges one or more pending entries (XACK).
func (s *State) AckStreamPending(ids ...string) {
	var clean []string
	for _, id := range ids {
		if strings.TrimSpace(id) != "" {
			clean = append(clean, id)
		}
	}
	sess := s.inspectorSession()
	key, group := s.inspectorKey.Get(), s.streamGroupSel.Get()
	if sess == nil || key == "" || group == "" || len(clean) == 0 || s.streamPendingLoading.Get() {
		return
	}
	gen := s.inspectorGen.Load()
	s.streamPendingErr.Set("")
	s.streamPendingLoading.Set(true)
	go func() {
		ctx, cancel := context.WithTimeout(sess.Context(), 10*time.Second)
		defer cancel()
		_, err := sess.AckStreamPending(ctx, key, group, clean...)
		s.Post(func() {
			if s.inspectorGen.Load() != gen || s.inspectorKey.Get() != key || s.streamGroupSel.Get() != group {
				return
			}
			s.streamPendingLoading.Set(false)
			if err != nil {
				s.streamPendingErr.Set(err.Error())
				return
			}
			s.streamPendingSel.Set("")
			s.reloadStreamGroups(sess, key, gen)
			s.reloadStreamPending(sess, key, group, gen)
		})
	}()
}

// AckSelectedStreamPending acknowledges the selected pending row.
func (s *State) AckSelectedStreamPending() {
	if id := s.streamPendingSel.Get(); id != "" {
		s.AckStreamPending(id)
	}
}

func (s *State) reloadStreamPending(sess *redisdb.Session, key, group string, gen uint64) {
	s.streamPendingLoading.Set(true)
	go func() {
		ctx, cancel := context.WithTimeout(sess.Context(), 10*time.Second)
		defer cancel()
		page, err := sess.StreamPending(ctx, key, group, "", redisdb.StreamWindowSize)
		s.Post(func() {
			if s.inspectorGen.Load() != gen || s.inspectorKey.Get() != key || s.streamGroupSel.Get() != group {
				return
			}
			s.streamPendingLoading.Set(false)
			if err != nil {
				s.streamPendingErr.Set(err.Error())
				return
			}
			s.streamPendingErr.Set("")
			s.streamPending.Set(page)
		})
	}()
}

// AskSetStreamGroupID confirms and resets a group's last-delivered ID.
func (s *State) AskSetStreamGroupID(name string) {
	id := strings.TrimSpace(s.streamSetIDDraft.Get())
	if name == "" || id == "" {
		s.streamPendingErr.Set("Enter a stream ID, 0 or $.")
		return
	}
	s.AskConfirm(confirmRequest{
		Title:       "Reset last-delivered ID?",
		Message:     "Set group " + name + " to " + id + "?",
		Detail:      "XGROUP SETID changes where the group resumes; entries may be replayed or skipped.",
		Action:      "Reset ID",
		Destructive: true,
	}, func() { s.SetStreamGroupID(name, id) }, nil)
}

// SetStreamGroupID runs XGROUP SETID and reloads groups/pending.
func (s *State) SetStreamGroupID(group, id string) {
	sess := s.inspectorSession()
	key := s.inspectorKey.Get()
	if sess == nil || key == "" || group == "" || s.inspectorSaving.Get() {
		return
	}
	gen := s.inspectorGen.Load()
	s.streamPendingErr.Set("")
	s.inspectorSaving.Set(true)
	go func() {
		ctx, cancel := context.WithTimeout(sess.Context(), 10*time.Second)
		defer cancel()
		err := sess.SetStreamGroupID(ctx, key, group, id)
		s.Post(func() {
			if s.inspectorGen.Load() != gen || s.inspectorKey.Get() != key {
				return
			}
			s.inspectorSaving.Set(false)
			if err != nil {
				s.streamPendingErr.Set(err.Error())
				return
			}
			s.reloadStreamGroups(sess, key, gen)
			s.reloadStreamPending(sess, key, group, gen)
		})
	}()
}

// --- view ------------------------------------------------------------------

// streamEditor replaces the v0.2 placeholder: composer, trim form, entry
// list, and the consumer groups section.
func streamEditor(st *State) {
	ui.Column().Style(s.Of(
		s.Width(s.Fill), s.Height(s.Fill), s.Gap(8),
		s.Padding(0, 14, 10, 14), s.MinHeight(0),
	)).Children(func() {
		ui.Show(func() bool { return st.inspectorErr.Get() != "" }, func() {
			ui.Text(st.inspectorErr).Style(s.Of(s.FontSize(fontSmall), s.TextColor(dangerColor)))
		})
		ui.Show(func() bool { return st.streamErr.Get() != "" }, func() {
			ui.Text(st.streamErr).Style(s.Of(s.FontSize(fontSmall), s.TextColor(dangerColor)))
		})
		streamComposer(st)
		ui.Show(func() bool { return st.streamTrimOpen.Get() }, func() { streamTrimForm(st) })
		streamEntriesView(st)
		hairline(false)
		streamGroupsView(st)
	})
}

func streamComposer(st *State) {
	ui.Column().Style(s.Of(s.Width(s.Fill), s.Gap(4))).Children(func() {
		ui.Row().Style(s.Of(s.Width(s.Fill), s.Align(s.Center), s.Gap(6))).Children(func() {
			ui.TextInput(st.streamAddID).Placeholder("ID (blank = *)").Style(s.Of(s.Width(110)))
			ui.TextInput(st.streamAddField).Placeholder("Field").Style(s.Of(s.Width(110)))
			ui.TextInput(st.streamAddValue).Placeholder("Value").Style(s.Of(s.Grow(1), s.MinWidth(60)))
			quietButton("+ Field", st.StreamAppendDraftField)
			primaryButton("Add entry", st.StreamAddEntry)
		})
		ui.Show(func() bool { return len(st.streamDraftFields.Get()) > 0 }, func() {
			ui.Dynamic(func() {
				fields := st.streamDraftFields.Get()
				if len(fields) == 0 {
					return
				}
				ui.Row().Style(s.Of(s.Width(s.Fill), s.Align(s.Center), s.Gap(4), s.Wrap(true))).Children(func() {
					for i, f := range fields {
						i := i
						quietButton(f.Field+"="+f.Value+" ×", func() { st.StreamRemoveDraftField(i) })
					}
				})
			})
		})
	})
}

func streamTrimForm(st *State) {
	ui.Column().Style(s.Of(
		s.Width(s.Fill), s.Gap(6), s.Padding(8), s.Radius(radiusCtl),
		s.Background(appPalette.subtle),
	)).Children(func() {
		ui.Row().Style(s.Of(s.Width(s.Fill), s.Align(s.Center), s.Gap(6))).Children(func() {
			modeIdx := ui.NewSignal(0)
			if st.streamTrimMode.Peek() == "MINID" {
				modeIdx.Set(1)
			}
			ui.Watch(st.streamTrimMode.Get, func(v, _ string) {
				if v == "MINID" {
					modeIdx.Set(1)
				} else {
					modeIdx.Set(0)
				}
			})
			segmented(modeIdx, []string{"MAXLEN", "MINID"}, func(i int) {
				if i == 0 {
					st.streamTrimMode.Set("MAXLEN")
				} else {
					st.streamTrimMode.Set("MINID")
				}
			})
			ui.TextInput(st.streamTrimThreshold).Placeholder("Threshold").Style(s.Of(s.Grow(1), s.MinWidth(60)))
			ui.Row().Style(s.Of(s.Align(s.Center), s.Gap(4))).Children(func() {
				ui.Switch(st.streamTrimApprox, "").Label("Approximate (~)")
				ui.Text("~").Style(s.Of(s.FontSize(fontSmall), s.TextColor(appPalette.muted)))
			})
			quietDanger("Trim", st.ConfirmStreamTrim)
			quietButton("Cancel", st.CancelStreamTrim)
		})
		ui.Show(func() bool { return st.streamTrimErr.Get() != "" }, func() {
			ui.Text(st.streamTrimErr).Style(s.Of(s.FontSize(fontSmall), s.TextColor(dangerColor)))
		})
	})
}

func streamEntriesView(st *State) {
	ui.Row().Style(s.Of(s.Width(s.Fill), s.Align(s.Center), s.Gap(8))).Children(func() {
		ui.Text("Entries (newest first)").Style(s.Of(
			s.FontSize(fontSmall), s.FontWeight(s.Semibold), s.TextColor(appPalette.muted), s.Grow(1),
		))
		ui.Show(func() bool { return st.streamLoading.Get() || st.inspectorLoading.Get() }, func() {
			ui.Spinner().Style(s.Height(12))
		})
		quietButton("Trim…", st.OpenStreamTrim)
		quietButton("Refresh", st.StreamRefresh)
	})
	ui.Show(func() bool { return len(st.streamWin.Get().Entries) == 0 }, func() {
		ui.Text("No entries yet — add one above.").Style(s.Of(
			s.FontSize(fontSmall), s.TextColor(appPalette.faint), s.Padding(8, 0, 8, 0),
		))
	}, func() {
		ui.List(func() []redisdb.StreamEntry { return st.streamWin.Get().Entries },
			func(e redisdb.StreamEntry) string { return e.ID },
			func(e redisdb.StreamEntry, _ ui.ListRow) { streamEntryRow(st, e) }).
			RowHeight(rowHeight + 14).
			Select(st.streamSel).
			SelectionColor(selectionTint).
			RowLabel(func(e redisdb.StreamEntry) string { return e.ID }).
			Style(s.Of(s.Width(s.Fill), s.Grow(1), s.MinHeight(80)))
	})
	ui.Show(func() bool { return st.streamSel.Get() != "" }, func() {
		strip := selStrip()
		strip.Children(func() {
			ui.Text(func() string { return "Entry " + st.streamSel.Get() }).Style(s.Of(
				s.Font("monospace"), s.FontSize(fontSmall), s.Grow(1), s.NoWrap(true),
			))
			quietDanger("Delete entry", func() { st.AskDeleteStreamEntry(st.streamSel.Get()) })
		})
	})
	ui.Show(func() bool {
		w := st.streamWin.Get()
		return w.HasMore || w.Total > 0
	}, func() {
		ui.Row().Style(s.Of(s.Width(s.Fill), s.Align(s.Center), s.Gap(8))).Children(func() {
			ui.Text(func() string {
				w := st.streamWin.Get()
				return commaCount(w.Total) + " " + plural(w.Total, "entry")
			}).Style(s.Of(s.Font("monospace"), s.FontSize(fontFine), s.TextColor(appPalette.faint), s.Grow(1)))
			ui.Show(func() bool { return st.streamWin.Get().HasMore }, func() {
				quietButton("Load older", st.InspectorStreamLoadOlder)
			})
		})
	})
}

func streamEntryRow(st *State, e redisdb.StreamEntry) {
	ui.Column().Style(s.Of(
		s.Width(s.Fill), s.Height(s.Fill), s.Gap(2),
		s.Padding(4, 6, 4, 6), s.Justify(s.Center),
		s.Hover(s.Background(appPalette.hover)),
	)).Children(func() {
		ui.Row().Style(s.Of(s.Width(s.Fill), s.Align(s.Center), s.Gap(8))).Children(func() {
			ui.Text(e.ID).Style(s.Of(
				s.Font("monospace"), s.FontSize(fontSmall), s.TextColor(appPalette.text),
			))
			ui.Text(streamTimestamp(e.ID)).Style(s.Of(
				s.FontSize(fontFine), s.TextColor(appPalette.faint),
			))
		})
		ui.Text(streamFieldsLine(e.Fields)).Style(s.Of(
			s.Font("monospace"), s.FontSize(fontFine), s.TextColor(appPalette.muted),
			s.NoWrap(true), s.Ellipsis("…"),
		))
	})
}

// streamTimestamp derives the wall-clock time from the ID's millisecond
// prefix.
func streamTimestamp(id string) string {
	ms, _, _ := strings.Cut(id, "-")
	n, err := strconvParseInt(ms)
	if err != nil || n <= 0 {
		return ""
	}
	return time.UnixMilli(n).Format("2006-01-02 15:04:05")
}

func streamFieldsLine(fields []redisdb.HashEntry) string {
	parts := make([]string, 0, len(fields))
	for _, f := range fields {
		parts = append(parts, f.Field+"="+f.Value)
	}
	return strings.Join(parts, " · ")
}

func streamGroupsView(st *State) {
	ui.Row().Style(s.Of(s.Width(s.Fill), s.Align(s.Center), s.Gap(8))).Children(func() {
		ui.Text("Consumer groups").Style(s.Of(
			s.FontSize(fontSmall), s.FontWeight(s.Semibold), s.TextColor(appPalette.muted), s.Grow(1),
		))
		quietButton("New group", st.OpenCreateStreamGroup)
	})
	ui.Show(func() bool { return st.streamGroupCreate.Get() }, func() { streamGroupCreateForm(st) })
	ui.Show(func() bool { return st.streamGroupsErr.Get() != "" }, func() {
		ui.Text(st.streamGroupsErr).Style(s.Of(s.FontSize(fontSmall), s.TextColor(dangerColor)))
	})
	ui.Dynamic(func() {
		groups := st.streamGroups.Get()
		if len(groups) == 0 {
			ui.Text("No consumer groups on this stream.").Style(s.Of(
				s.FontSize(fontSmall), s.TextColor(appPalette.faint),
			))
			return
		}
		ui.ScrollView().Style(s.Of(s.Width(s.Fill), s.MinHeight(60), s.MaxHeight(150))).Children(func() {
			ui.Column().Style(s.Of(s.Width(s.Fill), s.Gap(2))).Children(func() {
				for _, g := range groups {
					streamGroupRow(st, g)
				}
			})
		})
	})
	ui.DynamicOn(func() string { return st.streamGroupSel.Get() }, func(name string) {
		if name == "" {
			return
		}
		streamGroupDetail(st, name)
	})
}

func streamGroupRow(st *State, g redisdb.StreamGroup) {
	sel := func() bool { return st.streamGroupSel.Get() == g.Name }
	row := ui.Column().Style(s.Of(
		s.Width(s.Fill), s.Height(42), s.Padding(4, 6, 4, 6),
		s.Gap(2), s.Justify(s.Center), s.Radius(radiusCtl),
		s.Background(func() s.Color {
			if sel() {
				return selectionTint
			}
			return s.Transparent
		}),
		s.Hover(s.Background(appPalette.hover)),
	))
	row.OnClick(func() { st.SelectStreamGroup(g.Name) })
	row.Children(func() {
		ui.Row().Style(s.Of(s.Width(s.Fill), s.Align(s.Center), s.Gap(8))).Children(func() {
			ui.Text(g.Name).Style(s.Of(
				s.Font("monospace"), s.FontSize(fontSmall), s.TextColor(appPalette.text),
				s.Grow(1), s.MinWidth(0), s.NoWrap(true), s.Ellipsis("…"),
			))
			ui.Show(func() bool { return g.HasEntriesRead }, func() {
				ui.Text(fmt.Sprintf("read %s", commaCount(g.EntriesRead))).Style(s.Of(
					s.Font("monospace"), s.FontSize(fontFine), s.TextColor(appPalette.faint),
				))
			})
			ui.Show(func() bool { return g.HasLag }, func() {
				ui.Text(fmt.Sprintf("lag %s", commaCount(g.Lag))).Style(s.Of(
					s.Font("monospace"), s.FontSize(fontFine), s.TextColor(appPalette.faint),
				))
			})
		})
		ui.Text(fmt.Sprintf("%s %s · %s pending · last %s",
			commaCount(g.Consumers), plural(g.Consumers, "consumer"),
			commaCount(g.Pending), g.LastDeliveredID)).Style(s.Of(
			s.Font("monospace"), s.FontSize(fontFine), s.TextColor(appPalette.muted),
			s.NoWrap(true), s.Ellipsis("…"),
		))
	})
}

func streamGroupCreateForm(st *State) {
	ui.Row().Style(s.Of(s.Width(s.Fill), s.Align(s.Center), s.Gap(6))).Children(func() {
		ui.TextInput(st.streamGroupName).Placeholder("Group name").Style(s.Of(s.Width(130)))
		ui.TextInput(st.streamGroupStart).Placeholder("Start: 0, $ or ID").Style(s.Of(s.Width(110)))
		primaryButton("Create group", st.ConfirmCreateStreamGroup)
		quietButton("Cancel", st.CancelCreateStreamGroup)
	})
	ui.Show(func() bool { return st.streamGroupErr.Get() != "" }, func() {
		ui.Text(st.streamGroupErr).Style(s.Of(s.FontSize(fontSmall), s.TextColor(dangerColor)))
	})
}

func streamGroupDetail(st *State, name string) {
	ui.Column().Style(s.Of(
		s.Width(s.Fill), s.Gap(6), s.Padding(8), s.Radius(radiusPane),
		s.Background(appPalette.subtle),
	)).Children(func() {
		ui.Row().Style(s.Of(s.Width(s.Fill), s.Align(s.Center), s.Gap(6))).Children(func() {
			ui.Text("Group " + name).Style(s.Of(
				s.Font("monospace"), s.FontSize(fontSmall), s.FontWeight(s.Semibold), s.Grow(1), s.NoWrap(true),
			))
			ui.Show(func() bool { return st.streamPendingLoading.Get() }, func() {
				ui.Spinner().Style(s.Height(12))
			})
			quietDanger("Delete group", func() { st.AskDeleteStreamGroup(name) })
		})
		ui.Row().Style(s.Of(s.Width(s.Fill), s.Align(s.Center), s.Gap(6))).Children(func() {
			ui.Text("Reset last-delivered ID").Style(s.Of(
				s.FontSize(fontFine), s.TextColor(appPalette.muted),
			))
			ui.TextInput(st.streamSetIDDraft).Placeholder("0, $ or ID").Style(s.Of(s.Width(110)))
			quietButton("Reset ID", func() { st.AskSetStreamGroupID(name) })
		})
		ui.Show(func() bool { return st.streamConsumersErr.Get() != "" }, func() {
			ui.Text(st.streamConsumersErr).Style(s.Of(s.FontSize(fontFine), s.TextColor(dangerColor)))
		})
		ui.Dynamic(func() {
			cons := st.streamConsumers.Get()
			if len(cons) == 0 {
				return
			}
			ui.Column().Style(s.Of(s.Width(s.Fill), s.Gap(2))).Children(func() {
				ui.Text("Consumers").Style(s.Of(s.FontSize(fontFine), s.TextColor(appPalette.faint)))
				for _, c := range cons {
					line := fmt.Sprintf("%s · %s pending", c.Name, commaCount(c.Pending))
					if c.HasIdle {
						line += " · idle " + c.Idle.Round(time.Second).String()
					}
					if c.HasInactive {
						line += " · inactive " + c.Inactive.Round(time.Second).String()
					}
					ui.Text(line).Style(s.Of(
						s.Font("monospace"), s.FontSize(fontFine), s.TextColor(appPalette.muted), s.NoWrap(true),
					))
				}
			})
		})
		ui.Show(func() bool { return st.streamPendingErr.Get() != "" }, func() {
			ui.Text(st.streamPendingErr).Style(s.Of(s.FontSize(fontFine), s.TextColor(dangerColor)))
		})
		ui.Text(func() string {
			page := st.streamPending.Get()
			if page.Summary.Count == 0 {
				return "No pending entries."
			}
			return fmt.Sprintf("%s pending · %s – %s", commaCount(page.Summary.Count), page.Summary.Lower, page.Summary.Higher)
		}).Style(s.Of(s.FontSize(fontFine), s.TextColor(appPalette.muted)))
		ui.Show(func() bool { return len(st.streamPending.Get().Entries) > 0 }, func() {
			ui.List(func() []redisdb.StreamPendingEntry { return st.streamPending.Get().Entries },
				func(e redisdb.StreamPendingEntry) string { return e.ID },
				func(e redisdb.StreamPendingEntry, _ ui.ListRow) {
					ui.Row().Style(s.Of(
						s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Gap(8), s.PaddingX(6),
					)).Children(func() {
						ui.Text(e.ID).Style(s.Of(
							s.Font("monospace"), s.FontSize(fontFine), s.TextColor(appPalette.text),
						))
						ui.Text(e.Consumer).Style(s.Of(
							s.Font("monospace"), s.FontSize(fontFine), s.TextColor(appPalette.muted), s.Grow(1), s.MinWidth(0),
							s.NoWrap(true),
						))
						ui.Text(fmt.Sprintf("deliveries %s · idle %s",
							commaCount(e.DeliveryCount), e.Idle.Round(time.Second))).Style(s.Of(
							s.Font("monospace"), s.FontSize(fontFine), s.TextColor(appPalette.faint),
						))
					})
				}).
				RowHeight(24).
				Select(st.streamPendingSel).
				SelectionColor(selectionTint).
				RowLabel(func(e redisdb.StreamPendingEntry) string { return e.ID }).
				Style(s.Of(s.Width(s.Fill), s.MaxHeight(120), s.MinHeight(40)))
		})
		ui.Row().Style(s.Of(s.Width(s.Fill), s.Align(s.Center), s.Gap(6))).Children(func() {
			ui.Show(func() bool { return st.streamPending.Get().HasMore }, func() {
				quietButton("Load more pending", st.StreamPendingLoadMore)
			})
			ui.Spacer().Style(s.Grow(1))
			ui.Show(func() bool { return len(st.streamPending.Get().Entries) > 0 }, func() {
				quietButton("ACK selected", st.AckSelectedStreamPending)
			})
		})
	})
}

// strconvParseInt avoids another direct strconv import in files that do
// not need it; ids parse as decimal milliseconds.
func strconvParseInt(raw string) (int64, error) {
	var n int64
	if raw == "" {
		return 0, fmt.Errorf("empty")
	}
	for _, r := range raw {
		if r < '0' || r > '9' {
			return 0, fmt.Errorf("bad number")
		}
		n = n*10 + int64(r-'0')
	}
	return n, nil
}

// createTypeOptions lists the create-key types; json is appended only
// when the active connection has RedisJSON cached.
func (s *State) createTypeOptions() []string {
	opts := []string{"string", "hash", "list", "set", "zset", "stream"}
	if s.activeJSONAvailable() {
		opts = append(opts, "json")
	}
	return opts
}
