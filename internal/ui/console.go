package ui

import (
	"strconv"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// consoleDrawer slides up from the bottom strip: scrollback above, the
// input line below, mono throughout. Content belongs to the active tab;
// commands run against that tab's session through the gates
// (console_backend.go). The drawer stays mounted and slides via a
// spring pose; the top edge is a scrub handle that drags the height.
func consoleDrawer(st *State) {
	slide := ui.AnimateTo(func() float32 {
		if st.consoleOpen.Get() {
			return 0
		}
		return 1
	}, ui.Animation{Spring: ui.SpringOptions{Duration: 340 * time.Millisecond, Bounce: 0.18}})
	drawer := ui.Column().Style(s.Of(
		s.Position(s.Absolute), s.Bottom(bottomStripH),
		s.Left(0), s.Right(0),
		s.Height(func() float32 { return float32(st.consoleHeight.Get()) }),
		s.Background(appPalette.bg),
		s.Radius(radiusSheet, radiusSheet, 0, 0),
		s.Shadow(s.BoxShadow{Y: -6, Blur: 24, Color: appPalette.cardShade}),
		ui.LiveOpacity(func() float32 { return 1 - slide.Get() }),
		ui.LivePose(func() s.Transform {
			return s.Transform{Y: slide.Get() * (float32(st.consoleHeight.Get()) + 30)}
		}),
	))
	drawer.Children(func() {
		ui.Show(func() bool { return st.consoleOpen.Get() }, func() {
			// Scrub handle: drag to resize.
			handle := ui.Column().Style(s.Of(
				s.Width(s.Fill), s.Height(10),
				s.Align(s.Center), s.Justify(s.Center),
				s.Cursor(s.CursorResizeNS),
			)).Scrub(st.consoleHeight, 140, 560, 1, ui.ScrubOptions{Axis: s.Vertical, Pixels: 2})
			handle.Children(func() {
				ui.Box().Style(s.Of(
					s.Width(36), s.Height(3), s.Radius(2),
					s.Background(appPalette.hairline),
				))
			})
			// Scrollback, following the end as replies land. The drawer
			// stays mounted through tab switches and the home, so its
			// bindings survive a moment with no active tab.
			ui.List(func() []ConsoleLine { return activeConsoleLines(st) },
				func(ln ConsoleLine) string { return strconv.Itoa(ln.Seq) },
				func(ln ConsoleLine, _ ui.ListRow) { consoleEntry(ln) },
			).FollowEnd().
				Style(s.Of(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Padding(4, 14, 6, 14)))
			hairline(false)
			// Input line.
			ui.Row().Style(s.Of(
				s.Width(s.Fill), s.Height(34),
				s.Padding(0, 14, 0, 14), s.Align(s.Center), s.Gap(8),
			)).Children(func() {
				ui.Text(">_").Style(s.Of(
					s.Font("monospace"), s.FontSize(fontMono),
					s.FontWeight(s.Semibold), s.TextColor(appPalette.accent),
				))
				ui.TextInput(activeConsoleInput(st)).
					Placeholder("redis command").
					OnSubmit(func() {
						t := st.A()
						if t != nil {
							st.RunConsole(t.Input().Get())
							t.Input().Set("")
						}
					}).
					Style(s.Of(
						s.Grow(1), s.Height(26), s.MinHeight(26),
						s.Background(s.Transparent), s.BorderWidth(0), s.Radius(0),
						s.Font("monospace"), s.FontSize(fontMono),
					))
				iconButton(iconX, 12, "Clear console", func() {
					if t := st.A(); t != nil {
						t.Lines().Set(nil)
					}
				})
			})
		})
	})
}

// activeConsoleLines safely reads the active tab's scrollback: the
// drawer stays mounted through the home state where no tab exists.
func activeConsoleLines(st *State) []ConsoleLine {
	if t := st.A(); t != nil {
		return t.Lines().Get()
	}
	return nil
}

func activeConsoleInput(st *State) *ui.Signal[string] {
	if t := st.A(); t != nil {
		return t.Input()
	}
	return ui.NewSignal("")
}

// consoleEntry renders one command + reply pair.
func consoleEntry(ln ConsoleLine) {
	ui.Column().Style(s.Of(s.Width(s.Fill), s.Gap(2))).Children(func() {
		ui.Row().Style(s.Of(s.Width(s.Fill), s.Align(s.Center), s.Gap(8))).Children(func() {
			ui.Text(">").Style(s.Of(
				s.Font("monospace"), s.FontSize(fontMono),
				s.FontWeight(s.Semibold), s.TextColor(appPalette.accent),
			))
			ui.Text(ln.Cmd).Style(s.Of(
				s.Font("monospace"), s.FontSize(fontMono),
				s.TextColor(appPalette.text), s.Grow(1), s.MinWidth(0),
			))
		})
		ui.Text(ln.Reply).Style(s.Of(
			s.Font("monospace"), s.FontSize(fontMono),
			s.TextColor(func() s.Color {
				if ln.IsErr {
					return dangerColor
				}
				return appPalette.muted
			}),
			s.PaddingStart(14),
		))
	})
}
