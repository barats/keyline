package ui

import (
	"strings"

	"github.com/barats/keyline/internal/redisdb"
	"github.com/barats/keyline/internal/store"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// sidebar is the left pane: drag strip with the traffic lights, then the
// connections tree (round 4), then the settings footer.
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

// sideRow is one flattened tree row: connection, database, prefix
// folder, or key.
type sideRow struct {
	id       string
	kind     rowKind
	level    int
	label    string
	count    int64
	countOK  bool
	expanded bool
	active   bool
	profile  store.Profile
	pid      string
	db       int
	key      redisdb.KeyRow
}

type rowKind int

const (
	kindConn rowKind = iota
	kindDB
	kindFolder
	kindKey
)

// sideRows flattens the whole tree: one row per saved connection; open
// connections expand to their DBs; expanded DBs to prefix folders;
// expanded folders to their children. Folder keys come from the active
// connection's live browser rows and from the other open connections'
// scanner snapshots.
func (st *State) sideRows() []sideRow {
	open := st.treeOpen.Get()
	out := []sideRow{}
	for _, p := range st.profiles.Get() {
		connKey := "conn:" + p.ID
		hasTab := st.Tab(p.ID) != nil
		connected := st.ConnState(p.ID).Status == redisdb.StatusConnected
		expandable := hasTab && connected
		row := sideRow{
			id: connKey, kind: kindConn, level: 0,
			label: p.Name, profile: p, pid: p.ID,
			active:  st.activeTabID.Get() == p.ID,
			countOK: true,
		}
		if expandable {
			row.expanded = open[connKey]
		}
		out = append(out, row)
		if !expandable || !open[connKey] {
			continue
		}
		out = append(out, st.dbRowsFor(p, open)...)
	}
	return out
}

// dbRowsFor flattens one connection's DB level. Cluster servers have one
// keyspace; standalone and sentinel show the sixteen logical databases
// with their cached key counts.
func (st *State) dbRowsFor(p store.Profile, open map[string]bool) []sideRow {
	dbs := []int{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15}
	if p.Mode == store.ModeCluster {
		dbs = []int{st.currentDBFor(p.ID)}
	}
	rows := make([]sideRow, 0, len(dbs)*2)
	for _, db := range dbs {
		key := "db:" + p.ID + "#" + strconvItoa(db)
		expanded := open[key]
		count, ok := st.DBCount(p.ID, db)
		label := "DB " + strconvItoa(db)
		if p.Mode == store.ModeCluster {
			label = "keyspace"
		}
		rows = append(rows, sideRow{
			id: key, kind: kindDB, level: 1,
			label: label, count: count, countOK: ok,
			expanded: expanded,
			active:   st.activeTabID.Get() == p.ID && st.browserDB.Get() == strconvItoa(db),
			pid:      p.ID, db: db,
		})
		if expanded {
			rows = append(rows, st.folderRowsFor(p, db, "", 2, open)...)
		}
	}
	return rows
}

// rowsFor returns the keyspace rows a connection's tree draws from: the
// live browser rows for the active connection, the scanner's snapshot
// for the other open ones.
func (st *State) rowsFor(pid string) []redisdb.KeyRow {
	if st.activeTabID.Get() == pid {
		return st.browserRows.Get()
	}
	if sc := st.scannerFor(pid); sc != nil {
		return sc.Snapshot().Rows
	}
	return nil
}

// folderRows flattens one level of the prefix tree under a db. The
// scanner serves one DB, so only the DB the workbench is on has keys to
// show; other DBs expand empty instead of rendering the active DB's
// rows as if they were theirs.
func (st *State) folderRowsFor(p store.Profile, db int, prefix string, level int, open map[string]bool) []sideRow {
	if db != st.currentDBFor(p.ID) {
		return nil
	}
	all := st.rowsFor(p.ID)
	type folder struct {
		count int
	}
	folders := map[string]*folder{}
	var here []redisdb.KeyRow
	for _, k := range all {
		if prefix != "" && !strings.HasPrefix(k.Name, prefix) {
			continue
		}
		rest := strings.TrimPrefix(k.Name, prefix)
		if i := strings.IndexByte(rest, ':'); i > 0 {
			seg := prefix + rest[:i+1]
			f := folders[seg]
			if f == nil {
				f = &folder{}
				folders[seg] = f
			}
			f.count++
		} else {
			here = append(here, k)
		}
	}
	segs := make([]string, 0, len(folders))
	for seg := range folders {
		segs = append(segs, seg)
	}
	sortStrings(segs)
	out := make([]sideRow, 0, len(segs)+len(here))
	for _, seg := range segs {
		key := "folder:" + p.ID + "#" + strconvItoa(db) + "#" + seg
		expanded := open[key]
		last := strings.TrimSuffix(seg, ":")
		if i := strings.LastIndexByte(last, ':'); i >= 0 {
			last = last[i+1:]
		}
		out = append(out, sideRow{
			id: key, kind: kindFolder, level: level,
			label: last, count: int64(folders[seg].count), countOK: true,
			expanded: expanded, pid: p.ID, db: db,
		})
		if expanded {
			out = append(out, st.folderRowsFor(p, db, seg, level+1, open)...)
		}
	}
	sortRows(here)
	t := st.Tab(p.ID)
	selected := ""
	if t != nil {
		selected = t.OpenKey
	}
	dbStr := strconvItoa(db)
	for _, k := range here {
		label := strings.TrimPrefix(k.Name, prefix)
		if i := strings.LastIndexByte(label, ':'); i >= 0 {
			label = label[i+1:]
		}
		isSelected := st.activeTabID.Get() == p.ID && st.browserDB.Get() == dbStr && st.browserSelected.Get() == k.Name
		out = append(out, sideRow{
			id: "key:" + p.ID + "#" + dbStr + "#" + k.Name, kind: kindKey,
			level: level, label: label,
			active: isSelected || (selected == k.Name && st.activeTabID.Get() == p.ID),
			pid:    p.ID, db: db, key: k,
		})
	}
	return out
}

func strconvItoa(n int) string {
	return fmtItoa(n)
}

func sortStrings(v []string) {
	for i := 1; i < len(v); i++ {
		for j := i; j > 0 && v[j] < v[j-1]; j-- {
			v[j], v[j-1] = v[j-1], v[j]
		}
	}
}

func sortRows(v []redisdb.KeyRow) {
	for i := 1; i < len(v); i++ {
		for j := i; j > 0 && v[j].Name < v[j-1].Name; j-- {
			v[j], v[j-1] = v[j-1], v[j]
		}
	}
}

// --- row views -------------------------------------------------------------

// sideRowView renders one tree row by kind.
func sideRowView(st *State, r sideRow) {
	switch r.kind {
	case kindConn:
		connRowView(st, r)
	case kindDB:
		dbRowView(st, r)
	case kindFolder:
		folderRowView(st, r)
	case kindKey:
		keyTreeRowView(st, r)
	}
}

// chevron is the disclosure glyph; collapsed shows right, expanded down.
func chevron(expanded bool) ui.Element {
	return ui.Box().Style(s.Of(s.Width(11), s.Height(11))).Children(func() {
		ui.Show(func() bool { return expanded }, func() {
			ui.Icon(iconChevronD).Style(s.Of(s.Width(11), s.Height(11), s.TextColor(appPalette.faint)))
		}, func() {
			ui.Icon(iconChevronR).Style(s.Of(s.Width(11), s.Height(11), s.TextColor(appPalette.faint)))
		})
	})
}

// treeRowBox is the shared row shell with per-level indent.
func treeRowBox(r sideRow, tinted bool, onClick func(), children func()) {
	row := ui.Row().Style(s.Of(
		s.Width(s.Fill), s.Height(26),
		s.PaddingStart(float32(r.level)*14+8), s.PaddingEnd(8),
		s.Align(s.Center), s.Gap(6),
		s.Radius(radiusCtl),
		s.Background(func() s.Color {
			if tinted {
				return appPalette.accent.Alpha(0.1)
			}
			return s.Transparent
		}),
		s.Hover(s.Background(appPalette.hover)),
		hoverFade,
	))
	row.OnClick(onClick)
	row.Children(children)
}

// connRowView is a top-level connection: dot, name, mode hint, chevron
// when it is open and connected. The row opens or focuses the tab; the
// chevron expands its DBs.
func connRowView(st *State, r sideRow) {
	hasTab := st.Tab(r.profile.ID) != nil
	expandable := hasTab && st.ConnState(r.profile.ID).Status == redisdb.StatusConnected
	treeRowBox(r, r.active, func() { st.OpenTab(r.profile.ID) }, func() {
		statusDot(func() s.Color { return connDotColor(st, r.profile.ID) })
		ui.Text(r.label).Style(s.Of(
			s.FontSize(fontUI), s.FontWeight(s.Medium),
			s.Grow(1), s.MinWidth(0), s.NoWrap(true),
		))
		modeHint(r.profile)
		ui.Show(func() bool { return expandable }, func() {
			box := ui.Box().Style(s.Of(
				s.Width(18), s.Height(18), s.Align(s.Center), s.Justify(s.Center),
				s.Radius(4),
				s.Hover(s.Background(appPalette.press)),
			))
			box.OnClick(func() { st.ToggleTree("conn:" + r.profile.ID) })
			box.Children(func() { chevron(r.expanded) })
		})
	})
}

// connDotColor maps the live connection state to the tree dot.
func connDotColor(st *State, id string) s.Color {
	switch st.ConnState(id).Status {
	case redisdb.StatusConnected:
		return s.LightDark(s.Hex("#2f9e5f"), s.Hex("#57c98a"))
	case redisdb.StatusConnecting:
		return s.LightDark(s.Hex("#b26a00"), s.Hex("#eebd60"))
	case redisdb.StatusError:
		return dangerColor
	default:
		return s.LightDark(s.RGBA(60, 60, 67, 0.4), s.RGBA(235, 235, 245, 0.3))
	}
}

// dbRowView is a DB node: label + key count; click switches the active
// tab's db (the rebind restarts its scan) and scopes the workbench to
// the whole database.
func dbRowView(st *State, r sideRow) {
	treeRowBox(r, r.active, func() {
		st.OpenTab(r.pid)
		if st.activeTabID.Get() == r.pid {
			st.SetBrowserDB(strconvItoa(r.db))
			st.setTabScope(r.pid, "")
			if !st.treeOpen.Get()[r.id] {
				st.ToggleTree(r.id)
			}
		}
	}, func() {
		box := ui.Box().Style(s.Of(
			s.Width(18), s.Height(18), s.Align(s.Center), s.Justify(s.Center),
			s.Radius(4),
			s.Hover(s.Background(appPalette.press)),
		))
		box.OnClick(func() { st.ToggleTree(r.id) })
		box.Children(func() { chevron(r.expanded) })
		ui.Text(r.label).Style(s.Of(
			s.FontSize(fontSmall), s.FontWeight(func() s.Weight {
				if r.active {
					return s.Semibold
				}
				return s.Medium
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

// folderRowView is a prefix folder: chevron, segment, count; click
// expands it and scopes the active tab's workbench to the prefix.
func folderRowView(st *State, r sideRow) {
	treeRowBox(r, false, func() {
		st.ToggleTree(r.id)
		st.OpenTab(r.pid)
		if st.activeTabID.Get() == r.pid {
			st.setTabScope(r.pid, folderPrefix(r.id))
		}
	}, func() {
		chevron(r.expanded)
		ui.Text(r.label).Style(s.Of(
			s.FontSize(fontSmall), s.FontWeight(s.Medium),
			s.Grow(1), s.MinWidth(0), s.NoWrap(true),
		))
		ui.Text(commaCount(r.count)).Style(s.Of(
			s.Font("monospace"), s.FontSize(fontFine), s.TextColor(appPalette.faint),
		))
	})
}

// keyTreeRowView is a key leaf: type glyph + last segment; click opens
// the inspector.
func keyTreeRowView(st *State, r sideRow) {
	treeRowBox(r, r.active, func() {
		st.OpenTab(r.pid)
		if st.activeTabID.Get() == r.pid && st.browserDB.Get() == strconvItoa(r.db) {
			st.OpenKeyRow(r.key)
		}
	}, func() {
		ui.Icon(typeGlyph(r.key.Type)).Style(s.Of(
			s.Width(12), s.Height(12), s.TextColor(appPalette.muted),
		))
		ui.Text(r.label).Style(s.Of(
			s.FontSize(fontSmall),
			s.Grow(1), s.MinWidth(0), s.NoWrap(true),
		))
	})
}

// folderPrefix reconstructs the folder's key prefix from its tree id:
// "folder:<pid>#<db>#<prefix>".
func folderPrefix(id string) string {
	i := strings.IndexByte(id, '#')
	if i < 0 {
		return ""
	}
	j := strings.IndexByte(id[i+1:], '#')
	if j < 0 {
		return ""
	}
	return id[i+1+j+1:]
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
