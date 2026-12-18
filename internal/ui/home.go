package ui

import (
	"strconv"
	"time"

	"github.com/barats/keyline/internal/redisdb"
	"github.com/barats/keyline/internal/store"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// home is the connections home: the saved profiles as wide rows, the
// add-connection primary action, and the type-led empty state. A click
// on a row opens or focuses the profile's tab.
func home(st *State) {
	ui.Column().Style(s.Of(s.Width(s.Fill), s.Grow(1), s.MinHeight(0))).Children(func() {
		// The home header drags the window on its empty areas (hidden
		// title bar); Add connection keeps its press. With the sidebar
		// collapsed the leading edge reserves the system window
		// controls' room.
		ui.Row().Style(s.Of(
			s.Width(s.Fill), s.Height(headerHeight),
			s.PaddingStart(func() float32 {
				if st.sidebarCollapsed.Get() {
					return maxF(ui.Current().TitleBar().Peek().Left+10, 20)
				}
				return 20
			}),
			s.PaddingEnd(20), s.Align(s.Center), s.Gap(12),
		)).DragWindow().Children(func() {
			ui.Text("Connections").Style(s.Of(
				s.FontSize(18), s.FontWeight(s.Semibold), s.Grow(1),
			))
			primaryButton("Add connection", st.NewConnection)
		})
		hairline(false)

		ui.Show(func() bool { return len(st.profiles.Get()) == 0 }, func() {
			emptyState(
				"Add your first connection",
				"Keyline keeps profiles on this machine; secrets go to the OS keychain.",
				func() { primaryButton("Add connection", st.NewConnection) },
			)
		}, func() {
			ui.List(func() []store.Profile { return st.profiles.Get() },
				func(p store.Profile) string { return p.ID },
				func(p store.Profile, _ ui.ListRow) { homeRow(st, p) },
			).Style(s.Of(
				s.Width(s.Fill), s.Grow(1), s.MinHeight(0),
				s.MaxWidth(720), s.MarginX(20), s.PaddingY(12),
			))
		})
	})
}

// homeRow is one saved profile: dot, name, host, last connected, and the
// hover actions (connect, edit).
func homeRow(st *State, p store.Profile) {
	row := ui.Row().Style(s.Of(
		s.Width(s.Fill), s.Height(56), s.Gap(10),
		s.Padding(0, 12, 0, 12), s.Align(s.Center),
		s.Radius(radiusPane),
		s.Hover(s.Background(appPalette.hover)),
		hoverFade,
	))
	row.OnClick(func() { st.OpenTab(p.ID) })
	row.Children(func() {
		statusDot(func() s.Color { return connDotColor(st, p.ID) })
		ui.Column().Style(s.Of(s.Grow(1), s.MinWidth(0))).Children(func() {
			ui.Text(p.Name).Style(s.Of(
				s.FontSize(fontUI), s.FontWeight(s.Medium), s.NoWrap(true),
			))
			ui.Show(func() bool {
				return st.ConnState(p.ID).Status == redisdb.StatusError || p.LastError != ""
			}, func() {
				ui.Text(func() string { return lastErrorOf(st, p) }).Style(s.Of(
					s.FontSize(fontFine), s.TextColor(dangerColor), s.NoWrap(true),
				))
			})
		})
		ui.Text(firstAddr(p)).Style(s.Of(
			s.Font("monospace"), s.FontSize(fontSmall),
			s.TextColor(appPalette.muted), s.NoWrap(true),
		))
		modeHint(p)
		ui.Text(relatively(p.LastConnectedAt)).Style(s.Of(
			s.FontSize(fontFine), s.TextColor(appPalette.faint),
			s.NoWrap(true), s.Width(80),
			s.TextAlign(s.End),
		))
		ui.Row().Style(s.Of(s.Gap(2), s.Align(s.Center))).Children(func() {
			quietButtonDyn(func() string {
				if st.Tab(p.ID) != nil {
					return "Open"
				}
				return "Connect"
			}, func() { st.OpenTab(p.ID) })
			iconButton(iconPencil, 13, "Edit "+p.Name, func() { st.EditProfile(p.ID) })
		})
	})
}

// relatively renders a stored last-connected timestamp as a short
// relative string; unreadable values fall back to the raw text.
func relatively(raw string) string {
	if raw == "" {
		return "never"
	}
	t, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return raw
	}
	d := time.Since(t)
	switch {
	case d < 24*time.Hour && t.Day() == time.Now().Day():
		return "today"
	case d < 48*time.Hour:
		return "yesterday"
	case d < 30*24*time.Hour:
		return strconv.Itoa(int(d.Hours()/24)) + " days ago"
	default:
		return t.Format("Jan 2")
	}
}

// lastErrorOf prefers the live session error, then the stored one.
func lastErrorOf(st *State, p store.Profile) string {
	if cs := st.ConnState(p.ID); cs.Status == redisdb.StatusError && cs.Message != "" {
		return cs.Message
	}
	return p.LastError
}
