package ui

import (
	"github.com/barats/keyline/internal/redisdb"
	"github.com/barats/keyline/internal/store"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// sidebar lists the saved profiles with their status dot and last error,
// plus the New Connection button (Tech_Design §8).
func sidebar(st *State) {
	ui.Column().Style(s.Of(
		s.Width(s.Fill), s.Height(s.Fill),
		s.Padding(10), s.Gap(8),
		s.Background(s.Palette.Surface),
	)).Children(func() {
		ui.Row().Style(s.Of(s.Width(s.Fill), s.Align(s.Center), s.Gap(8))).Children(func() {
			ui.Text("Connections").Style(s.Of(s.FontWeight(s.Bold), s.Grow(1)))
			ui.PrimaryButton("＋ New").Label("New Connection").
				OnClick(st.NewConnection)
		})

		ui.List(st.profiles, func(p store.Profile) string { return p.ID }, func(p store.Profile, _ ui.ListRow) {
			ui.Column().Style(s.Of(s.Width(s.Fill), s.Gap(2), s.PaddingY(2))).Children(func() {
				ui.Row().Style(s.Of(s.Width(s.Fill), s.Align(s.Center), s.Gap(8))).Children(func() {
					ui.Box().Style(s.Of(
						s.Width(9), s.Height(9), s.Radius(5),
						s.Background(func() s.Color { return dotColor(st, p.ID) }),
					))
					ui.Text(p.Name).Style(s.Grow(1))
				})
				ui.Show(func() bool {
					c := st.ConnState(p.ID)
					if c.Status == redisdb.StatusConnected {
						return false
					}
					return c.Message != "" || p.LastError != ""
				}, func() {
					ui.Row().Style(s.Gap(8)).Children(func() {
						ui.Spacer().Style(s.Width(17))
						ui.Text(func() string { return lastErrorOf(st, p) }).
							Style(s.Of(s.TextColor(s.Palette.Danger), s.FontSize(11), s.Grow(1)))
					})
				})
			})
		}).
			Select(st.selectedID).
			OnActivate(func(p store.Profile) { st.ConnectProfile(p.ID) }).
			RowLabel(func(p store.Profile) string { return p.Name }).
			Style(s.Of(s.Width(s.Fill), s.Grow(1)))
	})
}

// dotColor maps a profile's connection state to its sidebar dot.
func dotColor(st *State, id string) s.Color {
	switch st.ConnState(id).Status {
	case redisdb.StatusConnected:
		return s.Palette.Success
	case redisdb.StatusConnecting:
		return s.Palette.Warning
	case redisdb.StatusError:
		return s.Palette.Danger
	default:
		return s.Palette.TextMuted
	}
}

// lastErrorOf prefers the live session error, then the stored last error.
func lastErrorOf(st *State, p store.Profile) string {
	if c := st.ConnState(p.ID); c.Status == redisdb.StatusError && c.Message != "" {
		return c.Message
	}
	return p.LastError
}
