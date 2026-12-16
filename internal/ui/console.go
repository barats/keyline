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
	// The drawer never grows past the room the workspace leaves it, so
	// shrinking the window cannot let it cover the browser.
	size := ui.Current().Size()
	limit := func() float64 {
		room := float64(size.Get().Height - stripH - headerHeight - 36 - bottomStripH - 120)
		if room < 140 {
			return 140
		}
		return room
	}
	ui.Watch(st.consoleHeight.Get, func(h, _ float64) {
		if h > limit() {
			st.consoleHeight.Set(limit())
		}
	})
	ui.Watch(size.Get, func(_, _ ui.Size) {
		if st.consoleHeight.Get() > limit() {
			st.consoleHeight.Set(limit())
		}
	})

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
					)).
					// Up/down walk the tab's in-session history; the
					// first Up keeps the draft typed so far (OnKey is
					// last — it returns a plain Element).
					OnKey(func(k ui.KeyEvent) bool {
						if k.Mods != 0 {
							return false
						}
						t := st.A()
						if t == nil {
							return false
						}
						switch k.Key {
						case ui.KeyUp:
							if line, ok := t.HistoryUp(t.Input().Get()); ok {
								t.Input().Set(line)
							}
							return true
						case ui.KeyDown:
							if line, ok := t.HistoryDown(); ok {
								t.Input().Set(line)
							}
							return true
						}
						return false
					})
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

// consoleGatePanel is the flush-class confirmation (ADR 0005): the
// command runs once its name is typed back. Centered over the window,
// sibling of the new-key panel. The run action stays a no-op until the
// draft matches the command name; arming swaps the button into danger.
func consoleGatePanel(st *State) {
	ui.Show(st.gateOpen.Get, func() {
		armed := ui.NewMemo(func() bool { return st.gateArmed() })
		ui.Box().Style(s.Of(
			s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0),
			s.Align(s.Center), s.Justify(s.Center),
			s.Background(appPalette.cardShade),
		)).Children(func() {
			ui.Column().Style(s.Of(
				s.Width(400),
				s.Background(appPalette.bg),
				s.Radius(radiusSheet),
				s.Shadow(s.BoxShadow{Y: 8, Blur: 40, Color: appPalette.cardShade}),
				s.Padding(18), s.Gap(12),
			)).Children(func() {
				ui.Row().Style(s.Of(s.Width(s.Fill), s.Align(s.Center), s.Gap(8))).Children(func() {
					ui.Text("Dangerous command").Style(s.Of(
						s.FontSize(15), s.FontWeight(s.Semibold), s.Grow(1),
					))
					iconButton(iconX, 13, "Cancel command", st.CancelConsoleGate)
				})
				ui.Row().Style(s.Of(s.Width(s.Fill), s.Align(s.Center), s.Gap(6))).Children(func() {
					ui.Text("Type").Style(s.Of(s.FontSize(fontUI), s.TextColor(appPalette.muted)))
					ui.Text(st.gateVerb).Style(s.Of(
						s.Font("monospace"), s.FontSize(fontUI),
						s.FontWeight(s.Semibold), s.TextColor(dangerColor),
					))
					ui.Text("to run it.").Style(s.Of(s.FontSize(fontUI), s.TextColor(appPalette.muted)))
				})
				ui.Text("This command can destroy data. Flush-class commands always ask.").Style(s.Of(
					s.FontSize(fontSmall), s.TextColor(appPalette.faint),
				))
				ui.Field("Command name", func() {
					ui.TextInput(st.gateDraft).Placeholder(st.gateVerb).OnSubmit(st.ConfirmConsoleGate).
						Style(s.Height(28))
				})
				ui.Row().Style(s.Of(s.Width(s.Fill), s.Align(s.Center), s.Gap(8))).Children(func() {
					ui.Spacer().Style(s.Grow(1))
					quietButton("Cancel", st.CancelConsoleGate)
					// Armed: solid danger. Unarmed: quiet, and the
					// click guards do the work.
					runBtn := ui.ButtonBase().Style(
						s.Height(30), s.Padding(0, 14, 0, 14),
						s.Radius(radiusCtl), s.Align(s.Center), s.Justify(s.Center),
						s.FontSize(fontUI), s.FontWeight(s.Semibold),
						s.TextColor(func() s.Color {
							if armed.Get() {
								return appPalette.onAccent
							}
							return appPalette.faint
						}),
						s.Background(func() s.Color {
							if armed.Get() {
								return dangerColor
							}
							return appPalette.subtle
						}),
						hoverFade,
					).Label(func() string { return "Run " + st.gateVerb })
					runBtn.Children(func() {
						ui.Text(func() string { return "Run " + st.gateVerb }).Style(s.Of(
							s.FontSize(fontUI), s.FontWeight(s.Semibold), s.NoWrap(true),
						))
					})
					runBtn.OnClick(st.ConfirmConsoleGate)
				})
			})
		})
	})
}
