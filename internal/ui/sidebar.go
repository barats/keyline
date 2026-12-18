package ui

import (
	"github.com/barats/keyline/internal/redisdb"
	"github.com/barats/keyline/internal/store"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// sidebar is the left pane (v0.2): drag strip with the traffic lights,
// then a flat list of saved connections, then the settings footer. The
// active connection expands one level to its databases; keys and prefix
// folders live in the browser (Tech_Design §8).
func sidebar(st *State) {
	col := ui.Column().Style(s.Of(
		s.Width(s.Fill), s.Height(s.Fill),
		s.Align(s.Stretch),
		s.Background(appPalette.sidebar),
	))
	col.Children(func() {
		sidebarStrip(st)
		ui.Box().Style(s.Of(s.Width(s.Fill), s.Padding(14, 14, 4, 14))).Children(func() {
			ui.Text("Connections").Style(s.Of(
				s.FontSize(fontFine), s.FontWeight(s.Semibold),
				s.TextColor(appPalette.faint),
			))
		})
		ui.List(func() []sideRow { return st.sideRows() },
			func(r sideRow) string { return r.id },
			func(r sideRow, _ ui.ListRow) { sideRowView(st, r) },
		).Style(s.Of(
			s.Width(s.Fill), s.Grow(1), s.MinHeight(0),
			s.PaddingX(8), s.PaddingBottom(8), s.Gap(1),
		))
		sidebarFooter(st)
	})
}

// sideRow is one flattened sidebar row: a connection or one of the
// active connection's databases.
type sideRow struct {
	id      string
	kind    rowKind
	level   int
	label   string
	count   int64
	countOK bool
	active  bool
	profile store.Profile
	pid     string
	db      int
}

type rowKind int

const (
	kindConn rowKind = iota
	kindDB
)

// sideRows lists the saved connections; the active, connected connection
// expands one level to its databases with key counts.
func (st *State) sideRows() []sideRow {
	out := []sideRow{}
	activeID := st.activeTabID.Get()
	for _, p := range st.profiles.Get() {
		connected := st.ConnState(p.ID).Status == redisdb.StatusConnected
		active := activeID == p.ID
		out = append(out, sideRow{
			id: "conn:" + p.ID, kind: kindConn, level: 0,
			label: p.Name, profile: p, pid: p.ID,
			active: active, countOK: true,
		})
		if !active || !connected {
			continue
		}
		out = append(out, st.dbRowsFor(p)...)
	}
	return out
}

// dbRowsFor lists one connection's databases: 0–15 for standalone and
// sentinel, a single keyspace for cluster.
func (st *State) dbRowsFor(p store.Profile) []sideRow {
	dbs := []int{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15}
	if p.Mode == store.ModeCluster {
		dbs = []int{st.currentDBFor(p.ID)}
	}
	rows := make([]sideRow, 0, len(dbs))
	for _, db := range dbs {
		count, ok := st.DBCount(p.ID, db)
		label := "DB " + fmtItoa(db)
		if p.Mode == store.ModeCluster {
			label = "keyspace"
		}
		rows = append(rows, sideRow{
			id: "db:" + p.ID + "#" + fmtItoa(db), kind: kindDB, level: 1,
			label: label, count: count, countOK: ok,
			active: st.activeTabID.Get() == p.ID && st.browserDB.Get() == fmtItoa(db),
			pid:    p.ID, db: db,
		})
	}
	return rows
}

// sideRowView renders one sidebar row by kind.
func sideRowView(st *State, r sideRow) {
	switch r.kind {
	case kindConn:
		connRowView(st, r)
	case kindDB:
		dbRowView(st, r)
	}
}

// connRowHasError reports whether a connection row shows an inline error
// (live session failure or the profile's stored last error).
func connRowHasError(st *State, p store.Profile) bool {
	cs := st.ConnState(p.ID)
	return (cs.Status == redisdb.StatusError && cs.Message != "") || p.LastError != ""
}

// connRowError prefers the live session error, then the stored one.
func connRowError(st *State, p store.Profile) string {
	if cs := st.ConnState(p.ID); cs.Status == redisdb.StatusError && cs.Message != "" {
		return cs.Message
	}
	return p.LastError
}

// connRowView is a top-level connection: status dot, name, inline last
// error when present, mode hint, and a hover edit action. Clicking opens
// or focuses the profile's tab.
func connRowView(st *State, r sideRow) {
	row := ui.Row().Style(s.Of(
		s.Width(s.Fill),
		s.Height(func() float32 {
			if connRowHasError(st, r.profile) {
				return 44
			}
			return 30
		}),
		s.PaddingStart(8), s.PaddingEnd(6),
		s.Align(s.Center), s.Gap(8),
		s.Radius(radiusCtl),
		s.Background(func() s.Color {
			if r.active {
				return appPalette.accent.Alpha(0.1)
			}
			return s.Transparent
		}),
		s.Hover(s.Background(appPalette.hover)),
		hoverFade,
	)).Group()
	row.OnClick(func() { st.OpenTab(r.profile.ID) })
	row.Children(func() {
		statusDot(func() s.Color { return connDotColor(st, r.profile.ID) })
		ui.Column().Style(s.Of(s.Grow(1), s.MinWidth(0), s.Gap(1))).Children(func() {
			ui.Text(r.label).Style(s.Of(
				s.FontSize(fontUI), s.FontWeight(s.Medium),
				s.TextColor(appPalette.text), s.NoWrap(true),
			))
			ui.Show(func() bool { return connRowHasError(st, r.profile) }, func() {
				ui.Text(func() string { return connRowError(st, r.profile) }).Style(s.Of(
					s.FontSize(fontFine), s.TextColor(dangerColor),
					s.NoWrap(true), s.Ellipsis("…"),
				))
			})
		})
		modeHint(r.profile)
		// Hover-revealed edit action; the wrapper fades with the row's
		// group hover while the button keeps its own press.
		ui.Box().Style(s.Of(
			s.Opacity(0), s.GroupHover(s.Opacity(1)),
		)).Children(func() {
			iconButton(iconPencil, 12, "Edit "+r.profile.Name, func() {
				st.EditProfile(r.profile.ID)
			})
		})
	})
}

// connDotColor maps the live connection state to the sidebar dot.
func connDotColor(st *State, id string) s.Color {
	switch st.ConnState(id).Status {
	case redisdb.StatusConnected:
		return s.LightDark(s.Hex("#2f9e5f"), s.Hex("#57c98a"))
	case redisdb.StatusConnecting:
		return s.LightDark(s.Hex("#b26a00"), s.Hex("#eebd60"))
	case redisdb.StatusError:
		return dangerColor
	default:
		return s.LightDark(s.RGBA(26, 26, 28, 0.4), s.RGBA(235, 235, 245, 0.3))
	}
}

// dbRowView is one database under the active connection: label and key
// count; clicking switches the active tab's database and clears any
// folder scope.
func dbRowView(st *State, r sideRow) {
	row := ui.Row().Style(s.Of(
		s.Width(s.Fill), s.Height(26),
		s.PaddingStart(26), s.PaddingEnd(8),
		s.Align(s.Center), s.Gap(6),
		s.Radius(radiusCtl),
		s.Background(func() s.Color {
			if r.active {
				return appPalette.accent.Alpha(0.1)
			}
			return s.Transparent
		}),
		s.Hover(s.Background(appPalette.hover)),
		hoverFade,
	))
	row.OnClick(func() {
		st.OpenTab(r.pid)
		if st.activeTabID.Get() == r.pid {
			st.SetBrowserDB(fmtItoa(r.db))
			st.setTabScope(r.pid, "")
		}
	})
	row.Children(func() {
		ui.Text(r.label).Style(s.Of(
			s.FontSize(fontSmall), s.FontWeight(func() s.Weight {
				if r.active {
					return s.Semibold
				}
				return s.Medium
			}),
			s.TextColor(func() s.Color {
				if r.active {
					return appPalette.text
				}
				return appPalette.muted
			}),
			s.Grow(1), s.MinWidth(0), s.NoWrap(true),
		))
		countText := "…"
		if r.countOK {
			countText = commaCount(r.count)
		}
		ui.Text(countText).Style(s.Of(
			s.Font("monospace"), s.FontSize(fontFine), s.TextColor(appPalette.faint),
		))
	})
}

// sidebarStrip is the 46px top strip: a drag region hosting the traffic
// lights (macOS) or system controls (Linux, Windows), plus the app name.
func sidebarStrip(st *State) {
	c := ui.Current()
	tb := c.TitleBar()
	ui.Box().Style(s.Of(
		s.Width(s.Fill), s.Height(maxF(stripHeight, tb.Peek().Height)),
		s.PaddingStart(maxF(tb.Peek().Left+10, 12)),
		s.PaddingEnd(maxF(tb.Peek().Right+10, 12)),
		s.Align(s.Center),
	)).DragWindow().Children(func() {
		ui.Text("Keyline").Style(s.Of(
			s.FontSize(fontUI), s.FontWeight(s.Semibold),
			s.TextColor(appPalette.muted),
		))
	})
}

// sidebarFooter holds the settings gear and the version note.
func sidebarFooter(st *State) {
	ui.Row().Style(s.Of(
		s.Width(s.Fill), s.Height(40),
		s.Padding(0, 12, 0, 12), s.Align(s.Center), s.Gap(8),
	)).Children(func() {
		ui.Spacer().Style(s.Grow(1))
		ui.Text(Version).Style(s.Of(
			s.FontSize(10), s.TextColor(appPalette.faint),
		))
		iconButton(iconSettings, 14, "Settings", func() { openSettings(st) })
	})
}

func minF(a, b float32) float32 {
	if a < b {
		return a
	}
	return b
}

func maxF(a, b float32) float32 {
	if a > b {
		return a
	}
	return b
}
