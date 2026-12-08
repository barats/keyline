package ui

import (
	"github.com/barats/keyline/internal/redisdb"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Root composes the milestone-1 window: sidebar on the left, the content
// pane on the right. The key browser takes the content pane's other half
// at milestone 2.
func Root(st *State) {
	st.ctx = ui.Current()

	sidebarWidth := ui.NewSignal(float32(260))
	ui.Split(sidebarWidth, func() { sidebar(st) }, func() { content(st) }).
		Limits(ui.SplitLimits{FirstMin: 200, FirstMax: 480}).
		Style(s.Width(s.Fill), s.Height(s.Fill))
}

// content switches between the connection editor and the main pane.
func content(st *State) {
	ui.Show(st.editorOpen, func() { editorView(st) }, func() { mainPane(st) })
}

// mainPane shows the selected profile's connection, or the welcome state.
func mainPane(st *State) {
	hasSelection := func() bool { return st.selectedID.Get() != "" }
	ui.Show(hasSelection, func() { connectedPane(st) }, func() { emptyState(st) })
}

// connectedPane shows the key browser for an open connection and the
// connection's status otherwise.
func connectedPane(st *State) {
	connected := func() bool {
		return st.ConnState(st.selectedID.Get()).Status == redisdb.StatusConnected
	}
	ui.Show(connected, func() { browserPane(st) }, func() { connectionStatus(st) })
}

// browserPane is the browser alone, or beside the inspector in a split
// once a key is open (Tech_Design §8: the content pane's two regions).
func browserPane(st *State) {
	open := func() bool {
		return st.inspectorKey.Get() != "" || st.inspectorCreate.Get()
	}
	ui.Show(open, func() {
		ui.Split(st.splitWidth, func() { browserView(st) }, func() { inspectorPane(st) }).
			Limits(ui.SplitLimits{FirstMin: 280, FirstMax: 760}).
			Style(s.Of(s.Width(s.Fill), s.Height(s.Fill)))
	}, func() { browserView(st) })
}

// connectionStatus is the pre-browser state of a selected profile:
// connecting, failed, or disconnected.
func connectionStatus(st *State) {
	name := func() string {
		if p, ok := st.profile(st.selectedID.Get()); ok {
			return p.Name
		}
		return ""
	}
	cs := func() ConnState { return st.ConnState(st.selectedID.Get()) }
	line := func() string {
		addr := firstAddrOf(st)
		switch c := cs(); c.Status {
		case redisdb.StatusConnecting:
			return "Connecting to " + addr + "…"
		case redisdb.StatusError:
			if c.Message != "" {
				return c.Message
			}
			return "Connection failed."
		default:
			return "Disconnected."
		}
	}
	lineColor := func() s.Color {
		switch cs().Status {
		case redisdb.StatusError:
			return s.Palette.Danger
		case redisdb.StatusConnecting:
			return s.Palette.Warning
		default:
			return s.Palette.TextMuted
		}
	}

	centered := s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(10))
	ui.Column().Style(centered).Children(func() {
		ui.Text(name).Style(s.Of(s.FontSize(20), s.FontWeight(s.Bold)))
		ui.Text(line).Style(s.TextColor(lineColor))
	})
}

func firstAddrOf(st *State) string {
	if p, ok := st.profile(st.selectedID.Get()); ok {
		return firstAddr(p)
	}
	return ""
}

// emptyState is the no-profiles call to action (Tech_Design §8).
func emptyState(st *State) {
	centered := s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(12))
	ui.Column().Style(centered).Children(func() {
		ui.Text("Welcome to Keyline").Style(s.Of(s.FontSize(22), s.FontWeight(s.Bold)))
		ui.Text("Connect to a Redis server to browse its keys.").
			Style(s.TextColor(s.Palette.TextMuted))
		ui.PrimaryButton("New Connection").OnClick(st.NewConnection)
	})
}
