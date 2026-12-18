package ui

// Tools (v0.3, Tech_Design §16): one in-window overlay sheet with Slow
// log, Pub/Sub and Memory tabs scoped to the active tab's connection and
// database. All state is in memory only and discarded on close; nothing
// here logs payloads or slow-log arguments.

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/barats/keyline/internal/redisdb"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	toolsTabSlow   = "slowlog"
	toolsTabPubSub = "pubsub"
	toolsTabMemory = "memory"
	pubRingSize    = 500
	slowLogStep    = 128
	slowLogMax     = 1000
)

type pubMessage struct {
	ID      int64
	At      time.Time
	Kind    string
	Channel string
	Pattern string
	Payload string
}

func (s *State) initToolsSignals() {
	s.toolsOpen = ui.NewSignal(false)
	s.toolsTab = ui.NewSignal(toolsTabSlow)
	s.slowLoading = ui.NewSignal(false)
	s.slowErr = ui.NewSignal("")
	s.slowEntries = ui.NewSignalFunc([]redisdb.SlowLogEntry{}, func(a, b []redisdb.SlowLogEntry) bool { return false })
	s.slowTotal = ui.NewSignal(int64(0))
	s.slowConfig = ui.NewSignal(redisdb.SlowLogConfig{})
	s.slowLimit = ui.NewSignal(slowLogStep)
	s.slowResetErr = ui.NewSignal("")
	s.pubKind = ui.NewSignal("channel")
	s.pubTarget = ui.NewSignal("")
	s.pubSubscribed = ui.NewSignal(false)
	s.pubErr = ui.NewSignal("")
	s.pubMessages = ui.NewSignalFunc([]pubMessage{}, func(a, b []pubMessage) bool { return false })
	s.pubDropped = ui.NewSignal(0)
	s.pubPublishCh = ui.NewSignal("")
	s.pubPublishBody = ui.NewSignal("")
	s.pubPublishStatus = ui.NewSignal("")
	s.pubPublishErr = ui.NewSignal("")
	s.pubMsgExpanded = ui.NewSignal("")
	s.memoryInfo = ui.NewSignal(redisdb.MemoryInfo{})
	s.memoryInfoErr = ui.NewSignal("")
	s.memoryScanResult = ui.NewSignalFunc(redisdb.MemoryScanResult{}, func(a, b redisdb.MemoryScanResult) bool { return false })
	s.memoryScanning = ui.NewSignal(false)
	s.memoryProgress = ui.NewSignal(0)
	s.memoryScanErr = ui.NewSignal("")
	s.replicaByProfile = ui.NewSignalFunc(map[string]redisdb.ReplicationInfo{}, func(a, b map[string]redisdb.ReplicationInfo) bool {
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
}

// OpenTools opens the overlay for the active tab's connection and DB.
func (s *State) OpenTools() {
	id := s.activeTabID.Get()
	if id == "" {
		return
	}
	sess := s.sessionFor(id)
	if sess == nil {
		return
	}
	s.toolsProfile = id
	s.toolsDB = s.currentDBFor(id)
	s.stopPubSub()
	s.cancelMemoryScan()
	s.resetToolsState()
	s.toolsOpen.Set(true)
	s.toolsTab.Set(toolsTabSlow)
	s.loadSlowLog(slowLogStep)
	s.loadMemoryInfo()
}

// CloseTools closes the overlay and stops everything it owns.
func (s *State) CloseTools() {
	s.stopPubSub()
	s.cancelMemoryScan()
	s.toolsOpen.Set(false)
	s.toolsProfile = ""
	s.resetToolsState()
}

// resetToolsState clears the overlay's in-memory data and invalidates any
// in-flight goroutines from a previous open.
func (s *State) resetToolsState() {
	s.slowGen.Add(1)
	s.infoGen.Add(1)
	s.memoryGen.Add(1)
	s.slowLoading.Set(false)
	s.slowErr.Set("")
	s.slowEntries.Set([]redisdb.SlowLogEntry{})
	s.slowTotal.Set(0)
	s.slowConfig.Set(redisdb.SlowLogConfig{})
	s.slowLimit.Set(slowLogStep)
	s.slowResetErr.Set("")
	s.pubKind.Set("channel")
	s.pubTarget.Set("")
	s.pubSubscribed.Set(false)
	s.pubErr.Set("")
	s.pubMessages.Set([]pubMessage{})
	s.pubDropped.Set(0)
	s.pubPublishStatus.Set("")
	s.pubPublishErr.Set("")
	s.pubMsgExpanded.Set("")
	s.memoryInfo.Set(redisdb.MemoryInfo{})
	s.memoryInfoErr.Set("")
	s.memoryScanResult.Set(redisdb.MemoryScanResult{})
	s.memoryScanning.Set(false)
	s.memoryProgress.Set(0)
	s.memoryScanErr.Set("")
}

// SelectToolsTab switches the overlay tab and lazily loads its data.
func (s *State) SelectToolsTab(tab string) {
	switch tab {
	case toolsTabSlow, toolsTabPubSub, toolsTabMemory:
	default:
		return
	}
	s.toolsTab.Set(tab)
	switch tab {
	case toolsTabSlow:
		if len(s.slowEntries.Peek()) == 0 && !s.slowLoading.Peek() {
			s.loadSlowLog(s.slowLimit.Peek())
		}
	case toolsTabMemory:
		if !s.memoryInfo.Peek().Available && s.memoryInfoErr.Peek() == "" {
			s.loadMemoryInfo()
		}
	}
}

// toolsSession returns the session the overlay is scoped to.
func (s *State) toolsSession() *redisdb.Session {
	if s.toolsProfile == "" {
		return nil
	}
	return s.sessionFor(s.toolsProfile)
}

// --- replica indicator -----------------------------------------------------

// refreshReplication reads INFO replication on connect/refresh and caches
// it per session; never polled.
func (s *State) refreshReplication(id string) {
	sess := s.sessionFor(id)
	if sess == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(sess.Context(), 5*time.Second)
		defer cancel()
		info, err := sess.RefreshReplication(ctx)
		if err != nil {
			info = redisdb.ReplicationInfo{}
		}
		s.Post(func() {
			if s.sessionFor(id) != sess {
				return
			}
			next := map[string]redisdb.ReplicationInfo{}
			for k, v := range s.replicaByProfile.Peek() {
				next[k] = v
			}
			if info.Available {
				next[id] = info
			} else {
				delete(next, id)
			}
			s.replicaByProfile.Set(next)
		})
	}()
}

// ReplicaChip returns the header chip label for a profile, or "" when
// replication info is unavailable.
func (s *State) ReplicaChip(id string) (label string, danger bool) {
	info, ok := s.replicaByProfile.Get()[id]
	if !ok || !info.Available {
		return "", false
	}
	if info.IsReplica() {
		primary := info.Primary
		if primary == "" {
			primary = "primary"
		}
		danger = info.LinkKnown && !info.LinkUp
		return "replica · " + primary, danger
	}
	return fmt.Sprintf("primary · %d %s", info.Replicas, plural(int64(info.Replicas), "replica")), false
}

func (s *State) dropReplication(id string) {
	cur := s.replicaByProfile.Peek()
	if _, ok := cur[id]; !ok {
		return
	}
	next := map[string]redisdb.ReplicationInfo{}
	for k, v := range cur {
		if k != id {
			next[k] = v
		}
	}
	s.replicaByProfile.Set(next)
}

// --- slow log --------------------------------------------------------------

func (s *State) loadSlowLog(limit int) {
	sess := s.toolsSession()
	if sess == nil {
		return
	}
	if limit <= 0 {
		limit = slowLogStep
	}
	if limit > slowLogMax {
		limit = slowLogMax
	}
	s.slowLimit.Set(limit)
	s.slowLoading.Set(true)
	s.slowErr.Set("")
	s.slowResetErr.Set("")
	profile := s.toolsProfile
	gen := s.slowGen.Add(1)
	go func() {
		ctx, cancel := context.WithTimeout(sess.Context(), 15*time.Second)
		defer cancel()
		page, err := sess.SlowLog(ctx, limit)
		s.Post(func() {
			if s.slowGen.Load() != gen || !s.toolsOpen.Get() || s.toolsProfile != profile {
				return
			}
			s.slowLoading.Set(false)
			if err != nil {
				s.slowErr.Set(err.Error())
				return
			}
			s.slowEntries.Set(page.Entries)
			s.slowTotal.Set(page.Total)
			s.slowConfig.Set(page.Config)
		})
	}()
}

// ToolsRefreshSlowLog reloads with the current limit.
func (s *State) ToolsRefreshSlowLog() {
	if s.slowLoading.Get() {
		return
	}
	s.loadSlowLog(s.slowLimit.Peek())
}

// ToolsLoadMoreSlowLog raises the limit by 128 up to 1,000 and reloads.
func (s *State) ToolsLoadMoreSlowLog() {
	if s.slowLoading.Get() || s.slowLimit.Peek() >= slowLogMax {
		return
	}
	s.loadSlowLog(s.slowLimit.Peek() + slowLogStep)
}

// ToolsAskResetSlowLog confirms and clears the slow log.
func (s *State) ToolsAskResetSlowLog() {
	s.AskConfirm(confirmRequest{
		Title:       "Reset slow log?",
		Message:     "Clear the server's slow log?",
		Detail:      "SLOWLOG RESET discards all recorded slow commands. This cannot be undone.",
		Action:      "Reset slow log",
		Destructive: true,
	}, func() { s.resetSlowLog() }, nil)
}

func (s *State) resetSlowLog() {
	sess := s.toolsSession()
	if sess == nil {
		return
	}
	profile := s.toolsProfile
	gen := s.slowGen.Add(1)
	go func() {
		ctx, cancel := context.WithTimeout(sess.Context(), 10*time.Second)
		defer cancel()
		err := sess.SlowLogReset(ctx)
		s.Post(func() {
			if s.slowGen.Load() != gen || !s.toolsOpen.Get() || s.toolsProfile != profile {
				return
			}
			if err != nil {
				s.slowResetErr.Set(err.Error())
				return
			}
			s.slowResetErr.Set("")
			s.loadSlowLog(slowLogStep)
		})
	}()
}

// --- pub/sub ---------------------------------------------------------------

// ToolsSubscribe opens the dedicated subscriber connection for the
// current target off-thread. Errors are inline; no auto-reconnect.
func (s *State) ToolsSubscribe() {
	sess := s.toolsSession()
	if sess == nil || s.pubSubscribed.Get() || s.pubOpening {
		return
	}
	target := strings.TrimSpace(s.pubTarget.Get())
	if target == "" {
		s.pubErr.Set("Enter a channel or pattern to subscribe to.")
		return
	}
	s.pubErr.Set("")
	s.stopPubSub()
	s.pubOpening = true
	kind := s.pubKind.Get()
	var channels, patterns []string
	if kind == "pattern" {
		patterns = []string{target}
	} else {
		channels = []string{target}
	}
	profile := s.toolsProfile
	gen := s.pubGen.Add(1)
	ctx, cancel := context.WithCancel(sess.Context())
	queue := make(chan redisdb.PubSubMessage, 1024)
	s.pubCancel = cancel
	s.pubQueue = queue
	s.pubDropCount.Store(0)

	// Batcher coalesces messages to the UI.
	go func() {
		ticker := time.NewTicker(50 * time.Millisecond)
		defer ticker.Stop()
		var batch []redisdb.PubSubMessage
		flush := func() {
			if len(batch) == 0 {
				return
			}
			out := append([]redisdb.PubSubMessage(nil), batch...)
			batch = batch[:0]
			s.Post(func() {
				if s.pubGen.Load() != gen || !s.toolsOpen.Get() || s.toolsProfile != profile {
					return
				}
				msgs := append([]pubMessage(nil), s.pubMessages.Peek()...)
				missed := s.pubDropped.Peek() + int(s.pubDropCount.Swap(0))
				for _, m := range out {
					msgs = append(msgs, pubMessage{
						ID:      s.nextPubID(msgs),
						At:      m.At,
						Kind:    m.Kind,
						Channel: m.Channel,
						Pattern: m.Pattern,
						Payload: m.Payload,
					})
				}
				if len(msgs) > pubRingSize {
					drop := len(msgs) - pubRingSize
					msgs = msgs[drop:]
					missed += drop
				}
				s.pubMessages.Set(msgs)
				if missed > 0 {
					s.pubDropped.Set(missed)
				}
			})
		}
		for {
			select {
			case m, ok := <-queue:
				if !ok {
					flush()
					return
				}
				batch = append(batch, m)
				if len(batch) >= 100 {
					flush()
				}
			case <-ticker.C:
				flush()
			case <-ctx.Done():
				flush()
				return
			}
		}
	}()

	go func() {
		subscriber, err := sess.Subscribe(ctx, channels, patterns, func(m redisdb.PubSubMessage) {
			select {
			case queue <- m:
			default:
				s.pubDropCount.Add(1)
			}
		}, func(msg string) {
			s.Post(func() {
				if s.pubGen.Load() != gen || !s.toolsOpen.Get() || s.toolsProfile != profile {
					return
				}
				s.pubErr.Set(msg)
				s.pubSubscribed.Set(false)
				// The subscriber connection already closed itself; end
				// the batcher and drop the dead handle (no reconnect).
				if s.pubCancel != nil {
					s.pubCancel()
					s.pubCancel = nil
				}
				s.pubSub = nil
			})
		})
		s.Post(func() {
			s.pubOpening = false
			if s.pubGen.Load() != gen || !s.toolsOpen.Get() || s.toolsProfile != profile {
				if subscriber != nil {
					subscriber.Close()
				}
				cancel()
				return
			}
			if err != nil {
				s.pubSubscribed.Set(false)
				s.pubErr.Set(err.Error())
				cancel()
				return
			}
			s.pubSub = subscriber
			s.pubSubscribed.Set(true)
			s.pubErr.Set("")
		})
	}()
}

func (s *State) nextPubID(msgs []pubMessage) int64 {
	var maxID int64
	for _, m := range msgs {
		if m.ID > maxID {
			maxID = m.ID
		}
	}
	return maxID + 1
}

// ToolsStopPubSub unsubscribes and closes the dedicated connection.
func (s *State) ToolsStopPubSub() {
	s.stopPubSub()
	s.pubSubscribed.Set(false)
}

func (s *State) stopPubSub() {
	s.pubOpening = false
	s.pubGen.Add(1)
	if s.pubCancel != nil {
		s.pubCancel()
		s.pubCancel = nil
	}
	if s.pubSub != nil {
		s.pubSub.Close()
		s.pubSub = nil
	}
	s.pubQueue = nil
	s.pubDropCount.Store(0)
}

// ToolsClearPubSub clears the in-memory message ring.
func (s *State) ToolsClearPubSub() {
	s.pubMessages.Set([]pubMessage{})
	s.pubDropped.Set(0)
	s.pubMsgExpanded.Set("")
}

// ToolsPublish sends a message on the main client and reports how many
// subscribers received it.
func (s *State) ToolsPublish() {
	sess := s.toolsSession()
	if sess == nil {
		return
	}
	channel := strings.TrimSpace(s.pubPublishCh.Get())
	if channel == "" {
		s.pubPublishErr.Set("Enter a channel to publish to.")
		return
	}
	payload := s.pubPublishBody.Get()
	s.pubPublishErr.Set("")
	s.pubPublishStatus.Set("")
	profile := s.toolsProfile
	go func() {
		ctx, cancel := context.WithTimeout(sess.Context(), 10*time.Second)
		defer cancel()
		n, err := sess.Publish(ctx, channel, payload)
		s.Post(func() {
			if !s.toolsOpen.Get() || s.toolsProfile != profile {
				return
			}
			if err != nil {
				s.pubPublishErr.Set(err.Error())
				return
			}
			s.pubPublishStatus.Set(fmt.Sprintf("Delivered to %d %s", n, plural(n, "subscriber")))
		})
	}()
}

// --- memory ----------------------------------------------------------------

func (s *State) loadMemoryInfo() {
	sess := s.toolsSession()
	if sess == nil {
		return
	}
	profile := s.toolsProfile
	gen := s.infoGen.Add(1)
	s.memoryInfoErr.Set("")
	go func() {
		ctx, cancel := context.WithTimeout(sess.Context(), 10*time.Second)
		defer cancel()
		info, err := sess.MemoryInfo(ctx)
		s.Post(func() {
			if s.infoGen.Load() != gen || !s.toolsOpen.Get() || s.toolsProfile != profile {
				return
			}
			if err != nil {
				s.memoryInfoErr.Set(err.Error())
				return
			}
			s.memoryInfo.Set(info)
		})
	}()
}

// ToolsRefreshMemory reloads the INFO memory summary.
func (s *State) ToolsRefreshMemory() { s.loadMemoryInfo() }

// ToolsStartMemoryScan starts the explicit on-demand SCAN + MEMORY USAGE
// scan for the scoped DB (never auto-starts).
func (s *State) ToolsStartMemoryScan() {
	sess := s.toolsSession()
	if sess == nil || s.memoryScanning.Get() {
		return
	}
	s.cancelMemoryScan()
	ctx, cancel := context.WithCancel(sess.Context())
	s.memoryCancel = cancel
	gen := s.memoryGen.Add(1)
	s.memoryScanning.Set(true)
	s.memoryScanErr.Set("")
	s.memoryProgress.Set(0)
	s.memoryScanResult.Set(redisdb.MemoryScanResult{})
	profile := s.toolsProfile
	db := s.toolsDB
	go func() {
		res, err := sess.ScanMemory(ctx, redisdb.MemoryScanOptions{
			DB:    db,
			Cap:   100000,
			Chunk: 100,
			Progress: func(scanned int) {
				s.Post(func() {
					if s.memoryGen.Load() != gen || !s.toolsOpen.Get() || s.toolsProfile != profile {
						return
					}
					s.memoryProgress.Set(scanned)
				})
			},
		})
		s.Post(func() {
			if s.memoryGen.Load() != gen || !s.toolsOpen.Get() || s.toolsProfile != profile {
				return
			}
			s.memoryScanning.Set(false)
			s.memoryCancel = nil
			if err != nil {
				if ctx.Err() != nil {
					s.memoryScanErr.Set("Scan cancelled.")
				} else {
					s.memoryScanErr.Set(err.Error())
				}
				return
			}
			s.memoryScanResult.Set(res)
		})
	}()
}

// ToolsCancelMemoryScan cancels the running scan; partial results are
// discarded and the panel explains it was cancelled.
func (s *State) ToolsCancelMemoryScan() {
	s.memoryGen.Add(1)
	s.cancelMemoryScan()
	if s.memoryScanning.Peek() {
		s.memoryScanning.Set(false)
		s.memoryScanErr.Set("Scan cancelled.")
	}
}

func (s *State) cancelMemoryScan() {
	if s.memoryCancel != nil {
		s.memoryCancel()
		s.memoryCancel = nil
	}
}

// ToolsOpenKey closes the overlay and opens the key in the inspector.
func (s *State) ToolsOpenKey(key, typ string) {
	s.CloseTools()
	if key == "" {
		return
	}
	s.OpenKeyRow(redisdb.KeyRow{Name: key, Type: typ})
}

// --- view ------------------------------------------------------------------

// toolsSheet is the in-window overlay over the active workspace.
func toolsSheet(st *State) {
	ui.Show(func() bool { return st.toolsOpen.Get() }, func() {
		ui.Box().Style(s.Of(
			s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0),
			s.Align(s.Center), s.Justify(s.Center),
			s.Background(appPalette.cardShade),
		)).Children(func() {
			ui.Column().Style(s.Of(
				s.Width(func() float32 { return 780 }),
				s.Height(func() float32 {
					h := ui.Current().Size().Peek().Height - 80
					if h < 380 {
						h = 380
					}
					if h > 620 {
						h = 620
					}
					return h
				}),
				s.Background(appPalette.bg),
				s.Radius(radiusSheet),
				s.Shadow(s.BoxShadow{Y: 12, Blur: 44, Color: appPalette.cardShade}),
				s.Overflow(s.Clip),
			)).Role(ui.RoleDialog).Label("Tools").Children(func() {
				ui.Row().Style(s.Of(
					s.Width(s.Fill), s.Height(44), s.Padding(0, 14, 0, 14),
					s.Align(s.Center), s.Gap(10),
				)).Children(func() {
					ui.Text("Tools").Style(s.Of(
						s.FontSize(15), s.FontWeight(s.Semibold),
					))
					ui.Text(func() string {
						name := st.toolsProfile
						if p, ok := st.profile(st.toolsProfile); ok {
							name = p.Name
						}
						return fmt.Sprintf("%s · DB %d", name, st.toolsDB)
					}).Style(s.Of(
						s.Font("monospace"), s.FontSize(fontFine), s.TextColor(appPalette.muted),
					))
					ui.Spacer().Style(s.Grow(1))
					iconButton(iconX, 13, "Close tools", st.CloseTools)
				})
				hairline(false)
				toolsTabBar(st)
				hairline(false)
				ui.Show(func() bool { return st.toolsTab.Get() == toolsTabSlow }, func() { slowLogTab(st) })
				ui.Show(func() bool { return st.toolsTab.Get() == toolsTabPubSub }, func() { pubSubTab(st) })
				ui.Show(func() bool { return st.toolsTab.Get() == toolsTabMemory }, func() { memoryTab(st) })
			})
		})
	})
}

func toolsTabBar(st *State) {
	idx := ui.NewSignal(0)
	sync := func(tab string) {
		switch tab {
		case toolsTabPubSub:
			idx.Set(1)
		case toolsTabMemory:
			idx.Set(2)
		default:
			idx.Set(0)
		}
	}
	sync(st.toolsTab.Peek())
	ui.Watch(st.toolsTab.Get, func(v, _ string) { sync(v) })
	ui.Row().Style(s.Of(
		s.Width(s.Fill), s.Padding(8, 14, 8, 14), s.Align(s.Center), s.Gap(8),
	)).Children(func() {
		segmented(idx, []string{"Slow log", "Pub/Sub", "Memory"}, func(i int) {
			st.SelectToolsTab([]string{toolsTabSlow, toolsTabPubSub, toolsTabMemory}[i])
		})
	})
}

func errorLine(text func() string) {
	ui.Show(func() bool { return text() != "" }, func() {
		ui.Text(func() string { return text() }).Style(s.Of(
			s.FontSize(fontSmall), s.TextColor(dangerColor),
		))
	})
}

func slowLogTab(st *State) {
	ui.Column().Style(s.Of(
		s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Gap(8), s.Padding(12, 14, 12, 14),
	)).Children(func() {
		ui.Row().Style(s.Of(s.Width(s.Fill), s.Align(s.Center), s.Gap(8))).Children(func() {
			ui.Text("Recent slow commands (newest first)").Style(s.Of(
				s.FontSize(fontSmall), s.TextColor(appPalette.muted), s.Grow(1),
			))
			ui.Show(func() bool { return st.slowLoading.Get() }, func() {
				ui.Spinner().Style(s.Height(12))
			})
			quietButton("Refresh", st.ToolsRefreshSlowLog)
			quietDanger("Reset…", st.ToolsAskResetSlowLog)
		})
		ui.Text("Command arguments may contain sensitive values. Entries live in memory only and are never logged or saved.").Style(s.Of(
			s.FontSize(fontFine), s.TextColor(appPalette.faint),
		))
		ui.Show(func() bool { return st.slowConfig.Get().Available }, func() {
			ui.Text(func() string {
				cfg := st.slowConfig.Get()
				return fmt.Sprintf("slowlog-log-slower-than %s µs · slowlog-max-len %s", cfg.ThresholdMS, cfg.MaxLen)
			}).Style(s.Of(
				s.Font("monospace"), s.FontSize(fontFine), s.TextColor(appPalette.muted),
			))
		})
		errorLine(func() string { return st.slowErr.Get() })
		errorLine(func() string { return st.slowResetErr.Get() })
		ui.Show(func() bool { return len(st.slowEntries.Get()) == 0 }, func() {
			ui.Text("No slow log entries.").Style(s.Of(
				s.FontSize(fontSmall), s.TextColor(appPalette.faint),
			))
		}, func() {
			ui.Dynamic(func() {
				entries := st.slowEntries.Get()
				if len(entries) == 0 {
					return
				}
				ui.ScrollView().Style(s.Of(s.Width(s.Fill), s.Grow(1), s.MinHeight(0))).Children(func() {
					ui.Column().Style(s.Of(s.Width(s.Fill), s.Gap(4))).Children(func() {
						for _, e := range entries {
							slowLogRow(e)
						}
					})
				})
			})
		})
		ui.Row().Style(s.Of(s.Width(s.Fill), s.Align(s.Center), s.Gap(8))).Children(func() {
			ui.Text(func() string {
				n := int64(len(st.slowEntries.Get()))
				total := st.slowTotal.Get()
				return fmt.Sprintf("Showing %s of %s · limit %d", commaCount(n), commaCount(total), st.slowLimit.Get())
			}).Style(s.Of(
				s.Font("monospace"), s.FontSize(fontFine), s.TextColor(appPalette.faint), s.Grow(1),
			))
			ui.Show(func() bool {
				return st.slowLimit.Get() < slowLogMax && st.slowLimit.Get() < int(maxInt64(st.slowTotal.Get(), int64(len(st.slowEntries.Get()))))
			}, func() {
				quietButton("Load more", st.ToolsLoadMoreSlowLog)
			})
		})
	})
}

func maxInt64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

func slowLogRow(e redisdb.SlowLogEntry) {
	ui.Column().Style(s.Of(
		s.Width(s.Fill), s.Gap(2), s.Padding(6, 8, 6, 8),
		s.Radius(radiusCtl), s.Background(appPalette.subtle),
	)).Children(func() {
		ui.Row().Style(s.Of(s.Width(s.Fill), s.Align(s.Center), s.Gap(8))).Children(func() {
			ui.Text(fmt.Sprintf("#%d", e.ID)).Style(s.Of(
				s.Font("monospace"), s.FontSize(fontFine), s.TextColor(appPalette.muted),
			))
			ui.Text(func() string {
				if e.Timestamp.IsZero() {
					return ""
				}
				return e.Timestamp.Format("2006-01-02 15:04:05")
			}).Style(s.Of(s.Font("monospace"), s.FontSize(fontFine), s.TextColor(appPalette.faint)))
			ui.Text(e.Duration.Round(time.Microsecond).String()).Style(s.Of(
				s.Font("monospace"), s.FontSize(fontFine), s.TextColor(appPalette.muted),
			))
			ui.Text(func() string {
				client := e.ClientAddr
				if e.ClientName != "" {
					if client != "" {
						client += " "
					}
					client += e.ClientName
				}
				return client
			}).Style(s.Of(s.Font("monospace"), s.FontSize(fontFine), s.TextColor(appPalette.faint), s.Grow(1)))
		})
		ui.Text(strings.Join(e.Args, " ")).Style(s.Of(
			s.Font("monospace"), s.FontSize(fontFine), s.TextColor(appPalette.text),
			s.NoWrap(true), s.Ellipsis("…"),
		))
	})
}

func pubSubTab(st *State) {
	ui.Column().Style(s.Of(
		s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Gap(8), s.Padding(12, 14, 12, 14),
	)).Children(func() {
		// Subscribe row.
		ui.Row().Style(s.Of(s.Width(s.Fill), s.Align(s.Center), s.Gap(6))).Children(func() {
			kindIdx := ui.NewSignal(0)
			if st.pubKind.Peek() == "pattern" {
				kindIdx.Set(1)
			}
			ui.Watch(st.pubKind.Get, func(v, _ string) {
				if v == "pattern" {
					kindIdx.Set(1)
				} else {
					kindIdx.Set(0)
				}
			})
			ui.Box().Children(func() {
				segmented(kindIdx, []string{"Channel", "Pattern"}, func(i int) {
					if i == 0 {
						st.pubKind.Set("channel")
					} else {
						st.pubKind.Set("pattern")
					}
				})
			})
			ui.TextInput(st.pubTarget).Placeholder("news").Style(s.Of(s.Grow(1), s.MinWidth(60), s.Height(26)))
			ui.Show(func() bool { return !st.pubSubscribed.Get() }, func() {
				primaryButton("Subscribe", st.ToolsSubscribe)
			}, func() {
				quietDanger("Unsubscribe", st.ToolsStopPubSub)
			})
		})
		errorLine(func() string { return st.pubErr.Get() })
		// Publish row.
		ui.Row().Style(s.Of(s.Width(s.Fill), s.Align(s.Center), s.Gap(6))).Children(func() {
			ui.TextInput(st.pubPublishCh).Placeholder("Channel").Style(s.Of(s.Width(150), s.Height(26)))
			ui.TextInput(st.pubPublishBody).Placeholder("Payload").Style(s.Of(s.Grow(1), s.MinWidth(60), s.Height(26)))
			quietButton("Publish", st.ToolsPublish)
		})
		ui.Show(func() bool { return st.pubPublishStatus.Get() != "" || st.pubPublishErr.Get() != "" }, func() {
			ui.Show(func() bool { return st.pubPublishErr.Get() != "" }, func() {
				ui.Text(st.pubPublishErr).Style(s.Of(s.FontSize(fontFine), s.TextColor(dangerColor)))
			}, func() {
				ui.Text(st.pubPublishStatus).Style(s.Of(s.FontSize(fontFine), s.TextColor(appPalette.muted)))
			})
		})
		ui.Row().Style(s.Of(s.Width(s.Fill), s.Align(s.Center), s.Gap(8))).Children(func() {
			ui.Text(func() string {
				label := fmt.Sprintf("%d %s", len(st.pubMessages.Get()), plural(int64(len(st.pubMessages.Get())), "message"))
				if d := st.pubDropped.Get(); d > 0 {
					label += fmt.Sprintf(" · %d dropped", d)
				}
				return label
			}).Style(s.Of(s.Font("monospace"), s.FontSize(fontFine), s.TextColor(appPalette.faint), s.Grow(1)))
			quietButton("Clear", st.ToolsClearPubSub)
		})
		ui.Show(func() bool { return len(st.pubMessages.Get()) > 0 }, func() {
			ui.Dynamic(func() {
				msgs := st.pubMessages.Get()
				if len(msgs) == 0 {
					return
				}
				ui.ScrollView().Style(s.Of(s.Width(s.Fill), s.Grow(1), s.MinHeight(0))).Children(func() {
					ui.Column().Style(s.Of(s.Width(s.Fill), s.Gap(4))).Children(func() {
						for _, m := range msgs {
							pubMessageRow(st, m)
						}
					})
				})
			})
		}, func() {
			ui.Text("Subscribe to a channel or pattern to see live messages.").Style(s.Of(
				s.FontSize(fontSmall), s.TextColor(appPalette.faint),
			))
		})
	})
}

func pubMessageRow(st *State, m pubMessage) {
	ui.DynamicOn(func() bool { return st.pubMsgExpanded.Get() == fmt.Sprintf("%d", m.ID) }, func(expanded bool) {
		ui.Column().Style(s.Of(
			s.Width(s.Fill), s.Gap(2), s.Padding(6, 8, 6, 8),
			s.Radius(radiusCtl), s.Background(appPalette.subtle),
		)).Children(func() {
			ui.Row().Style(s.Of(s.Width(s.Fill), s.Align(s.Center), s.Gap(8))).Children(func() {
				ui.Text(m.At.Format("15:04:05.000")).Style(s.Of(
					s.Font("monospace"), s.FontSize(fontFine), s.TextColor(appPalette.faint),
				))
				ui.Text(m.Kind).Style(s.Of(
					s.Font("monospace"), s.FontSize(fontFine), s.TextColor(appPalette.muted),
				))
				target := m.Channel
				if m.Pattern != "" {
					target = m.Pattern + " → " + m.Channel
				}
				ui.Text(target).Style(s.Of(
					s.Font("monospace"), s.FontSize(fontFine), s.TextColor(appPalette.accent), s.Grow(1),
					s.NoWrap(true), s.Ellipsis("…"),
				))
				quietButton("Copy", func() {
					if st.ctx != nil {
						st.ctx.Clipboard().SetText(m.Payload)
						st.ctx.Toast("Payload copied")
					}
				})
				label := "Expand"
				if expanded {
					label = "Collapse"
				}
				quietButton(label, func() {
					if expanded {
						st.pubMsgExpanded.Set("")
					} else {
						st.pubMsgExpanded.Set(fmt.Sprintf("%d", m.ID))
					}
				})
			})
			text := m.Payload
			if !expanded && len(text) > 160 {
				text = text[:160] + "…"
			}
			ui.Text(text).Style(s.Of(
				s.Font("monospace"), s.FontSize(fontFine), s.TextColor(appPalette.text),
				s.MaxLines(func() int {
					if expanded {
						return 40
					}
					return 1
				}()),
				s.NoWrap(!expanded), s.Ellipsis("…"),
			))
		})
	})
}

func memoryTab(st *State) {
	ui.Column().Style(s.Of(
		s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Gap(8), s.Padding(12, 14, 12, 14),
	)).Children(func() {
		// Summary.
		ui.Row().Style(s.Of(s.Width(s.Fill), s.Align(s.Center), s.Gap(8))).Children(func() {
			ui.Text("Server memory").Style(s.Of(
				s.FontSize(fontSmall), s.FontWeight(s.Semibold), s.TextColor(appPalette.muted), s.Grow(1),
			))
			quietButton("Refresh", st.ToolsRefreshMemory)
		})
		errorLine(func() string { return st.memoryInfoErr.Get() })
		ui.Show(func() bool { return st.memoryInfo.Get().Available }, func() {
			ui.Dynamic(func() {
				info := st.memoryInfo.Get()
				ui.Row().Style(s.Of(s.Width(s.Fill), s.Align(s.Center), s.Gap(8))).Children(func() {
					chip(func() string { return "used" }, func() string { return formatBytes(info.UsedMemory) })
					chip(func() string { return "max" }, func() string {
						if info.MaxMemory <= 0 {
							return "unlimited"
						}
						return formatBytes(info.MaxMemory)
					})
					chip(func() string { return "policy" }, func() string {
						if info.MaxMemoryPolicy == "" {
							return "—"
						}
						return info.MaxMemoryPolicy
					})
					chip(func() string { return "frag" }, func() string {
						return fmt.Sprintf("%.2f", info.FragmentationRatio)
					})
				})
			})
		})
		// Scan controls.
		ui.Row().Style(s.Of(s.Width(s.Fill), s.Align(s.Center), s.Gap(8))).Children(func() {
			label := fmt.Sprintf("Scan DB %d", st.toolsDB)
			ui.Show(func() bool { return !st.memoryScanning.Get() }, func() {
				quietButton(label, st.ToolsStartMemoryScan)
			}, func() {
				ui.Spinner().Style(s.Height(12))
				ui.Text(func() string { return fmt.Sprintf("Scanning… %s keys", commaCount(int64(st.memoryProgress.Get()))) }).Style(s.Of(
					s.Font("monospace"), s.FontSize(fontFine), s.TextColor(appPalette.muted),
				))
				quietDanger("Cancel", st.ToolsCancelMemoryScan)
			})
			ui.Spacer().Style(s.Grow(1))
			ui.Show(func() bool { return st.memoryScanResult.Get().Partial }, func() {
				ui.Text("Partial results: capped at 100,000 keys").Style(s.Of(
					s.FontSize(fontFine), s.TextColor(appPalette.muted),
				))
			})
		})
		ui.Text("Sizes and collection counts are scanned on demand; nothing runs automatically.").Style(s.Of(
			s.FontSize(fontFine), s.TextColor(appPalette.faint),
		))
		errorLine(func() string { return st.memoryScanErr.Get() })
		ui.Show(func() bool { return st.memoryScanResult.Get().MemoryUnsupported }, func() {
			ui.Text("MEMORY USAGE is not supported on this server — key sizes are unavailable.").Style(s.Of(
				s.FontSize(fontSmall), s.TextColor(appPalette.muted),
			))
		})
		ui.Dynamic(func() {
			res := st.memoryScanResult.Get()
			if len(res.Keys) == 0 && len(res.Collections) == 0 && !st.memoryScanning.Get() {
				return
			}
			ui.ScrollView().Style(s.Of(s.Width(s.Fill), s.Grow(1), s.MinHeight(0))).Children(func() {
				ui.Column().Style(s.Of(s.Width(s.Fill), s.Gap(10))).Children(func() {
					if len(res.Keys) > 0 {
						ui.Text("Top keys by memory").Style(s.Of(
							s.FontSize(fontFine), s.FontWeight(s.Semibold), s.TextColor(appPalette.muted),
						))
						for _, k := range res.Keys {
							memoryKeyRow(st, k)
						}
					}
					if len(res.Collections) > 0 {
						ui.Text("Largest collections by element count").Style(s.Of(
							s.FontSize(fontFine), s.FontWeight(s.Semibold), s.TextColor(appPalette.muted),
						))
						for _, c := range res.Collections {
							memoryCollectionRow(st, c)
						}
					}
				})
			})
		})
	})
}

func memoryKeyRow(st *State, k redisdb.MemoryKeyUsage) {
	row := ui.Row().Style(s.Of(
		s.Width(s.Fill), s.Height(26), s.Padding(0, 6, 0, 6),
		s.Align(s.Center), s.Gap(8), s.Radius(radiusCtl),
		s.Hover(s.Background(appPalette.hover)),
	))
	row.OnClick(func() { st.ToolsOpenKey(k.Key, k.Type) })
	row.Children(func() {
		ui.Text(k.Key).Style(s.Of(
			s.Font("monospace"), s.FontSize(fontSmall), s.TextColor(appPalette.text),
			s.Grow(1), s.MinWidth(0), s.NoWrap(true), s.Ellipsis("…"),
		))
		typePill(func() string { return k.Type })
		ui.Text(formatBytes(k.Bytes)).Style(s.Of(
			s.Font("monospace"), s.FontSize(fontFine), s.TextColor(appPalette.muted),
		))
		quietButton("Open", func() { st.ToolsOpenKey(k.Key, k.Type) })
	})
}

func memoryCollectionRow(st *State, c redisdb.MemoryCollection) {
	row := ui.Row().Style(s.Of(
		s.Width(s.Fill), s.Height(26), s.Padding(0, 6, 0, 6),
		s.Align(s.Center), s.Gap(8), s.Radius(radiusCtl),
		s.Hover(s.Background(appPalette.hover)),
	))
	row.OnClick(func() { st.ToolsOpenKey(c.Key, c.Type) })
	row.Children(func() {
		ui.Text(c.Key).Style(s.Of(
			s.Font("monospace"), s.FontSize(fontSmall), s.TextColor(appPalette.text),
			s.Grow(1), s.MinWidth(0), s.NoWrap(true), s.Ellipsis("…"),
		))
		typePill(func() string { return c.Type })
		ui.Text(commaCount(c.Elements) + " elements").Style(s.Of(
			s.Font("monospace"), s.FontSize(fontFine), s.TextColor(appPalette.muted),
		))
		quietButton("Open", func() { st.ToolsOpenKey(c.Key, c.Type) })
	})
}

// OpenToolsTo opens the overlay directly on one tab.
func (s *State) OpenToolsTo(tab string) {
	s.OpenTools()
	if s.toolsOpen.Get() {
		s.SelectToolsTab(tab)
	}
}

// replicaChip renders the context-header replication chip when INFO
// replication was available on connect/refresh.
func replicaChip(st *State, id string) {
	ui.Dynamic(func() {
		label, danger := st.ReplicaChip(id)
		if label == "" {
			return
		}
		ui.Row().Style(s.Of(
			s.Height(22), s.Gap(5), s.Padding(0, 8, 0, 8),
			s.Align(s.Center), s.Radius(999),
			s.Background(func() s.Color {
				if danger {
					return dangerColor.Alpha(0.14)
				}
				return appPalette.subtle
			}),
		)).Children(func() {
			ui.Text(label).Style(s.Of(
				s.Font("monospace"), s.FontSize(fontFine),
				s.TextColor(func() s.Color {
					if danger {
						return dangerColor
					}
					return appPalette.muted
				}),
			))
		})
	})
}
