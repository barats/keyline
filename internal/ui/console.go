package ui

import (
	"strconv"

	"github.com/barats/keyline/internal/store"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// consoleDrawer is the docked bottom drawer (v0.2): it spans the full
// workspace width below the browser and inspector, above the bottom
// strip. The header carries the title and Clear, the top edge is a
// scrub handle that drags the height, and the height is remembered in
// settings. Content belongs to the active tab; commands run against that
// tab's session through the gates (console_backend.go).
func consoleDrawer(st *State) {
	ui.Show(st.consoleOpen.Get, func() {
		// The drawer never grows past the room the workspace leaves it,
		// so shrinking the window cannot squeeze the browser out.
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
				return
			}
			st.SaveLayoutSetting(func(set *store.Settings) { set.ConsoleHeight = int(h) })
		})
		ui.Watch(size.Get, func(_, _ ui.Size) {
			if st.consoleHeight.Get() > limit() {
				st.consoleHeight.Set(limit())
			}
		})

		ui.Column().Style(s.Of(
			s.Width(s.Fill),
			s.Height(func() float32 { return float32(st.consoleHeight.Get()) }),
			s.Background(appPalette.bg),
			s.Shrink(0),
		)).Children(func() {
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
			hairline(false)
			// Header: title and Clear.
			ui.Row().Style(s.Of(
				s.Width(s.Fill), s.Height(28),
				s.Padding(0, 14, 0, 14), s.Align(s.Center), s.Gap(8),
			)).Children(func() {
				ui.Text("Console").Style(s.Of(
					s.FontSize(fontFine), s.FontWeight(s.Semibold),
					s.TextColor(appPalette.faint),
				))
				ui.Spacer().Style(s.Grow(1))
				quietButton("Clear", func() {
					if t := st.A(); t != nil {
						t.Lines().Set(nil)
					}
				})
			})
			hairline(false)
			// Scrollback, following the end as replies land.
			ui.List(func() []ConsoleLine { return activeConsoleLines(st) },
				func(ln ConsoleLine) string { return strconv.Itoa(ln.Seq) },
				func(ln ConsoleLine, _ ui.ListRow) { consoleEntry(ln) },
			).FollowEnd().
				Style(s.Of(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Padding(4, 14, 6, 14)))
			hairline(false)
			// Input area: multiline (Enter runs, Shift+Enter inserts a
			// newline) with persisted history on Up/Down.
			ui.Row().Style(s.Of(
				s.Width(s.Fill),
				s.Padding(4, 14, 4, 14), s.Align(s.Start), s.Gap(8),
			)).Children(func() {
				ui.Text(">_").Style(s.Of(
					s.Font("monospace"), s.FontSize(fontMono),
					s.FontWeight(s.Semibold), s.TextColor(appPalette.accent),
					s.MarginTop(4),
				))
				ui.TextArea(activeConsoleInput(st)).
					Lines(1, 6).
					Placeholder("redis command").
					OnTextKey(func(k ui.TextKey) bool {
						t := st.A()
						if t == nil {
							return false
						}
						if k.Key == ui.KeyEnter {
							if k.Mods != 0 {
								// Shift+Enter (or another modifier) breaks
								// the line as a text area normally does.
								return false
							}
							line := k.Text()
							k.SetText("")
							st.RunConsole(line)
							return true
						}
						if k.Mods != 0 {
							return false
						}
						switch k.Key {
						case ui.KeyUp:
							if line, ok := t.HistoryUp(k.Text()); ok {
								k.SetText(line)
							}
							return true
						case ui.KeyDown:
							if line, ok := t.HistoryDown(); ok {
								k.SetText(line)
							}
							return true
						}
						return false
					}).
					Style(s.Of(
						s.Grow(1), s.MinHeight(26), s.MinWidth(80),
						s.Background(s.Transparent), s.BorderWidth(0), s.Radius(0),
						s.Font("monospace"), s.FontSize(fontMono),
					))
				iconButton(iconX, 12, "Close console", st.ToggleConsole)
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
