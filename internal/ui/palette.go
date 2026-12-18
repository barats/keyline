package ui

// The ⌘P command palette (v0.2, Tech_Design §5/§8): fuzzy search over
// actions, connections, databases and the keys in the loaded scan
// window. It never starts its own scan.

import (
	"sort"
	"strconv"
	"strings"

	"github.com/barats/keyline/internal/redisdb"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type paletteKind int

const (
	paletteAction paletteKind = iota
	paletteConnection
	paletteDatabase
	paletteKey
)

func (k paletteKind) label() string {
	switch k {
	case paletteConnection:
		return "Connection"
	case paletteDatabase:
		return "Database"
	case paletteKey:
		return "Key"
	default:
		return "Action"
	}
}

type paletteItem struct {
	id     string
	kind   paletteKind
	label  string
	detail string
	run    func()
}

// OpenPalette opens the command palette with an empty query.
func (s *State) OpenPalette() {
	s.paletteQuery.Set("")
	s.paletteIndex.Set(0)
	s.paletteOpen.Set(true)
}

// ClosePalette closes the command palette.
func (s *State) ClosePalette() {
	s.paletteOpen.Set(false)
}

// MovePalette moves the highlighted result by delta, clamped.
func (s *State) MovePalette(delta int) {
	items := paletteItems(s)
	if len(items) == 0 {
		return
	}
	idx := s.paletteIndex.Peek() + delta
	if idx < 0 {
		idx = 0
	}
	if idx >= len(items) {
		idx = len(items) - 1
	}
	s.paletteIndex.Set(idx)
}

// RunPaletteAt closes the palette and runs the item at index i.
func (s *State) RunPaletteAt(i int) {
	items := paletteItems(s)
	if i < 0 || i >= len(items) {
		return
	}
	item := items[i]
	s.ClosePalette()
	if item.run != nil {
		item.run()
	}
}

// RunPaletteSelected runs the highlighted palette result.
func (s *State) RunPaletteSelected() {
	s.RunPaletteAt(s.paletteIndex.Peek())
}

// paletteItems builds the searchable items and filters them by the
// current query. An empty query lists actions, connections and
// databases; keys appear once the query has text.
func paletteItems(st *State) []paletteItem {
	var all []paletteItem
	add := func(id string, kind paletteKind, label, detail string, run func()) {
		all = append(all, paletteItem{id: id, kind: kind, label: label, detail: detail, run: run})
	}

	add("action:new-key", paletteAction, "New key", "Create a key", st.OpenCreateKey)
	add("action:new-connection", paletteAction, "New connection", "Open the connection editor", st.NewConnection)
	add("action:toggle-console", paletteAction, "Toggle console", "Show or hide the console", st.ToggleConsole)
	add("action:tools-slowlog", paletteAction, "Tools: Slow log", "Inspect recent slow commands", func() { st.OpenToolsTo(toolsTabSlow) })
	add("action:tools-pubsub", paletteAction, "Tools: Pub/Sub", "Subscribe, publish and watch messages", func() { st.OpenToolsTo(toolsTabPubSub) })
	add("action:tools-memory", paletteAction, "Tools: Memory", "Server memory summary and on-demand scan", func() { st.OpenToolsTo(toolsTabMemory) })
	add("action:refresh", paletteAction, "Refresh scan", "Restart the SCAN window", st.BrowserRefresh)
	add("action:import", paletteAction, "Import keys…", "Import a keyline-export JSON file", st.OpenImport)
	add("action:export-selected", paletteAction, "Export selected keys", "Save the selection as keyline-export JSON", st.ExportSelected)
	add("action:duplicate-key", paletteAction, "Duplicate key", "Copy the open or selected key with COPY", st.OpenDuplicateKey)
	add("action:settings", paletteAction, "Settings…", "Appearance, browser and safety", st.OpenSettings)
	add("action:theme-light", paletteAction, "Switch theme: Light", "Pin the light appearance", func() { st.SetThemeOverride("light") })
	add("action:theme-dark", paletteAction, "Switch theme: Dark", "Pin the dark appearance", func() { st.SetThemeOverride("dark") })
	add("action:theme-system", paletteAction, "Switch theme: System", "Follow the OS appearance", func() { st.SetThemeOverride("system") })
	add("action:view-list", paletteAction, "Switch to List view", "Show keys as a sortable table", func() { st.SetBrowserView("list") })
	add("action:view-folders", paletteAction, "Switch to Folders view", "Browse keys by prefix", func() { st.SetBrowserView("folders") })

	for _, p := range st.profiles.Get() {
		p := p
		add("conn:"+p.ID, paletteConnection, p.Name, firstAddr(p), func() { st.OpenTab(p.ID) })
	}

	if id := st.activeTabID.Get(); id != "" {
		if p, ok := st.profile(id); ok && st.ConnState(id).Status == redisdb.StatusConnected {
			dbs := []int{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15}
			if p.Mode == "cluster" {
				dbs = []int{st.currentDBFor(id)}
			}
			for _, db := range dbs {
				db := db
				label := "DB " + strconv.Itoa(db)
				if p.Mode == "cluster" {
					label = "keyspace"
				}
				add("db:"+id+"#"+strconv.Itoa(db), paletteDatabase, label, p.Name, func() {
					st.OpenTab(id)
					st.SetBrowserDB(strconv.Itoa(db))
				})
			}
		}
	}

	q := strings.TrimSpace(st.paletteQuery.Get())
	if q != "" {
		for _, k := range st.browserRows.Get() {
			k := k
			detail := k.Type
			if detail == "" {
				detail = "key"
			}
			add("key:"+k.Name, paletteKey, k.Name, detail, func() {
				st.OpenKeyRow(k)
				st.RememberOpenKey(k.Name)
			})
		}
	}

	if q == "" {
		return all
	}
	type scored struct {
		item  paletteItem
		score int
	}
	var matches []scored
	for _, it := range all {
		best := 0
		ok := false
		for _, field := range []string{it.label, it.detail, it.kind.label()} {
			if sc, hit := fuzzyScore(q, field); hit && (!ok || sc > best) {
				best, ok = sc, true
			}
		}
		if ok {
			matches = append(matches, scored{item: it, score: best})
		}
	}
	sort.SliceStable(matches, func(i, j int) bool { return matches[i].score > matches[j].score })
	const limit = 40
	if len(matches) > limit {
		matches = matches[:limit]
	}
	out := make([]paletteItem, len(matches))
	for i, m := range matches {
		out[i] = m.item
	}
	return out
}

// fuzzyScore matches query as a case-insensitive prefix, substring, or
// subsequence of text; higher scores rank prefix matches first.
func fuzzyScore(query, text string) (int, bool) {
	q := strings.ToLower(query)
	t := strings.ToLower(text)
	if q == "" {
		return 0, true
	}
	if strings.HasPrefix(t, q) {
		return 1000, true
	}
	if idx := strings.Index(t, q); idx >= 0 {
		return 800 - idx, true
	}
	qi, score, last := 0, 0, -2
	for i := 0; i < len(t) && qi < len(q); i++ {
		if t[i] == q[qi] {
			score += 10
			if i == last+1 {
				score += 5
			}
			last = i
			qi++
		}
	}
	if qi == len(q) {
		return score, true
	}
	return 0, false
}

// palettePanel renders the palette modal over the main area.
func palettePanel(st *State) {
	ui.Show(func() bool { return st.paletteOpen.Get() }, func() {
		items := ui.NewMemoFunc(func() []paletteItem { return paletteItems(st) },
			func(a, b []paletteItem) bool { return false })
		ui.Watch(func() int { return len(items.Get()) }, func(n, _ int) {
			if n == 0 {
				st.paletteIndex.Set(0)
				return
			}
			if st.paletteIndex.Peek() >= n {
				st.paletteIndex.Set(n - 1)
			}
		})
		ui.Watch(st.paletteQuery.Get, func(_, _ string) {
			st.paletteIndex.Set(0)
		})
		ui.Box().Style(s.Of(
			s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0),
			s.Align(s.Center), s.Justify(s.Center),
			s.Background(appPalette.cardShade),
		)).Children(func() {
			ui.Column().Style(s.Of(
				s.Width(540), s.MaxHeight(440),
				s.Background(appPalette.bg),
				s.Radius(radiusSheet),
				s.Shadow(s.BoxShadow{Y: 10, Blur: 48, Color: appPalette.cardShade}),
				s.Padding(12), s.Gap(8),
			)).Children(func() {
				ui.Row().Style(s.Of(
					s.Width(s.Fill), s.Height(34), s.Align(s.Center), s.Gap(8),
					s.Padding(0, 6, 0, 6),
				)).Children(func() {
					ui.Icon(iconSearch).Style(s.Of(
						s.Width(14), s.Height(14), s.TextColor(appPalette.faint),
					))
					ui.TextInput(st.paletteQuery).
						Placeholder("Search keys, connections, actions…").
						OnKey(func(k ui.KeyEvent) bool {
							switch k.Key {
							case ui.KeyDown:
								st.MovePalette(1)
								return true
							case ui.KeyUp:
								st.MovePalette(-1)
								return true
							case ui.KeyEnter:
								st.RunPaletteSelected()
								return true
							}
							return false
						}).
						Style(s.Of(
							s.Grow(1), s.MinWidth(40),
							s.Background(s.Transparent), s.BorderWidth(0), s.Radius(0),
							s.FontSize(fontUI),
						)).
						AutoFocus()
					iconButton(iconX, 12, "Close palette", st.ClosePalette)
				})
				hairline(false)
				ui.Show(func() bool { return len(items.Get()) == 0 }, func() {
					ui.Text("No matches").Style(s.Of(
						s.FontSize(fontSmall), s.TextColor(appPalette.faint),
						s.Padding(12, 10, 12, 10),
					))
				}, func() {
					ui.ScrollView().Style(s.Of(
						s.Width(s.Fill), s.MaxHeight(330), s.MinHeight(0),
					)).Children(func() {
						ui.Column().Style(s.Of(s.Width(s.Fill), s.Gap(1))).Children(func() {
							for i, it := range items.Get() {
								paletteRow(st, i, it)
							}
						})
					})
				})
			})
		})
	})
}

func paletteRow(st *State, index int, it paletteItem) {
	row := ui.Row().Style(s.Of(
		s.Width(s.Fill), s.Height(32),
		s.Padding(0, 8, 0, 8), s.Align(s.Center), s.Gap(10),
		s.Radius(radiusCtl),
		s.Background(func() s.Color {
			if st.paletteIndex.Get() == index {
				return selectionTint
			}
			return s.Transparent
		}),
		s.Hover(s.Background(appPalette.hover)),
	))
	row.OnClick(func() { st.RunPaletteAt(index) })
	row.Children(func() {
		ui.Text(it.kind.label()).Style(s.Of(
			s.FontSize(9), s.FontWeight(s.Semibold), s.TextColor(appPalette.faint),
			s.Width(64),
		))
		ui.Text(it.label).Style(s.Of(
			s.FontSize(fontUI), s.TextColor(appPalette.text),
			s.Grow(1), s.MinWidth(0), s.NoWrap(true),
		))
		if it.detail != "" {
			ui.Text(it.detail).Style(s.Of(
				s.Font("monospace"), s.FontSize(fontFine),
				s.TextColor(appPalette.muted), s.NoWrap(true),
			))
		}
	})
}
