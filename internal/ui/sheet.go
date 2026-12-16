package ui

// The connection editor: a centered modal over the window, with
// Server / Authentication / Security sections, Host and Port as separate
// fields, a working URI import, and a pinned footer that carries Test
// connection and the form actions. Everything binds State's editor
// signals (state.go), which carry the draft, validation and secret
// handling (ADR 0002).

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// connectionSheet is the connection editor modal.
func connectionSheet(st *State) {
	editing := ui.NewMemo(func() bool { return st.editingID.Get() != "" })
	size := ui.Current().Size()

	ui.Show(func() bool { return st.editorOpen.Get() }, func() {
		ui.Box().Style(s.Of(
			s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0),
			s.Align(s.Center), s.Justify(s.Center),
			s.Background(appPalette.cardShade),
		)).OnClick(func() {}).Children(func() {
			ui.Column().Style(s.Of(
				s.Width(func() float32 { return minF(560, size.Get().Width-48) }),
				s.Height(func() float32 { return minF(580, size.Get().Height-48) }),
				s.Background(appPalette.bg),
				s.Radius(radiusSheet),
				s.Shadow(s.BoxShadow{Y: 12, Blur: 44, Color: appPalette.cardShade}),
				s.Overflow(s.Clip),
			)).Role(ui.RoleDialog).Label(func() string {
				if editing.Get() {
					return "Edit connection"
				}
				return "New connection"
			}).Children(func() {
				connectionHeader(st, editing)
				hairline(false)
				ui.ScrollView().Style(s.Of(s.Width(s.Fill), s.Grow(1), s.MinHeight(0))).Children(func() {
					ui.Column().Style(s.Of(
						s.Width(s.Fill), s.Padding(22, 18), s.Gap(20),
					)).Children(func() {
						editorSection("SERVER", func() {
							editorRow("Name", func() {
								ui.TextInput(st.draftName).Placeholder("local").
									Style(s.Width(s.Fill), s.Height(30))
							}, "")
							editorRow("Host", func() {
								ui.TextInput(st.draftHost).Placeholder("127.0.0.1").
									Style(s.Grow(1), s.Height(30), s.MinWidth(0))
								ui.Text("Port").Style(s.Of(
									s.FontSize(fontSmall), s.TextColor(appPalette.muted), s.NoShrink(true),
								))
								ui.TextInput(st.draftPort).Placeholder("6379").Label("Port").
									Style(s.Width(76), s.Height(30), s.NoShrink(true))
							}, "The port defaults to 6379.")
							editorRow("Database", func() {
								ui.TextInput(st.draftDB).Placeholder("0").
									Style(s.Width(90), s.Height(30))
								ui.Spacer().Style(s.Grow(1))
								quietButtonDyn(func() string {
									if st.draftURIOpen.Get() {
										return "Hide URI import"
									}
									return "Import from URI…"
								}, func() { st.draftURIOpen.Set(!st.draftURIOpen.Get()) })
							}, "")
							ui.Show(st.draftURIOpen.Get, func() {
								editorRow("Connection URI", func() {
									ui.TextInput(st.draftURI).Placeholder("rediss://user:pass@host:6390/3").
										OnSubmit(st.ImportURI).
										Style(s.Grow(1), s.Height(30), s.MinWidth(0))
									quietButton("Use URI", st.ImportURI)
								}, "rediss:// turns on TLS; the path sets the database.")
							})
						})

						editorSection("AUTHENTICATION", func() {
							editorRow("Username", func() {
								ui.TextInput(st.draftUser).Placeholder("default").
									Style(s.Width(s.Fill), s.Height(30))
							}, "")
							editorRow("Password", func() {
								ui.TextInput(st.draftPass).Password(true).
									Style(s.Width(s.Fill), s.Height(30))
							}, "Saved to the OS keychain when available; empty keeps the stored one.")
						})

						editorSection("SECURITY", func() {
							editorRow("Use TLS", func() {
								ui.Row().Style(s.Of(s.Width(s.Fill), s.Justify(s.End))).Children(func() {
									ui.Switch(st.draftTLS, "").Label("Use TLS")
								})
							}, "Encrypt the connection; rediss:// turns it on.")
							ui.Show(st.draftTLS.Get, func() {
								editorRow("SNI override", func() {
									ui.TextInput(st.draftSNI).Placeholder("redis.example.com").
										Style(s.Width(s.Fill), s.Height(30))
								}, "The server name TLS verifies.")
								editorRow("Skip verification", func() {
									ui.Row().Style(s.Of(s.Width(s.Fill), s.Justify(s.End))).Children(func() {
										ui.Switch(st.draftNoTLSV, "").Label("Skip certificate verification")
									})
								}, "Trust any certificate. Use only for local testing.")
							})
						})

						ui.Show(func() bool { return st.editorError.Get() != "" }, func() {
							ui.Text(st.editorError).Style(s.Of(
								s.FontSize(fontSmall), s.TextColor(dangerColor),
							))
						})
						ui.Show(func() bool { return testFailed(st) }, func() {
							ui.Text(func() string { return st.testState.Get().Message }).Style(s.Of(
								s.FontSize(fontSmall), s.TextColor(dangerColor),
								s.MaxLines(2), s.Ellipsis("…"),
							))
						})
					})
				})
				hairline(false)
				connectionFooter(st, editing)
			})
		})
	})
}

// connectionHeader shows the title, the one-line purpose and the close
// button.
func connectionHeader(st *State, editing *ui.Memo[bool]) {
	ui.Row().Style(s.Of(
		s.Width(s.Fill), s.Padding(22, 16), s.Gap(12), s.Align(s.Center),
	)).Children(func() {
		brandMark(30)
		ui.Column().Style(s.Of(s.Grow(1), s.MinWidth(0), s.Gap(2))).Children(func() {
			ui.Text(func() string {
				if editing.Get() {
					return "Edit connection"
				}
				return "New connection"
			}).Style(s.Of(s.FontSize(17), s.FontWeight(s.Semibold)))
			ui.Text(func() string {
				if editing.Get() {
					return "Changes apply the next time this connection opens."
				}
				return "Connect to a Redis server."
			}).Style(s.Of(s.FontSize(fontSmall), s.TextColor(appPalette.muted)))
		})
		iconButton(iconX, 13, "Close sheet", st.CancelEditor)
	})
}

// connectionFooter pins Test connection and the form actions to the
// bottom of the modal.
func connectionFooter(st *State, editing *ui.Memo[bool]) {
	ui.Row().Style(s.Of(
		s.Width(s.Fill), s.Padding(16, 14), s.Gap(8), s.Align(s.Center),
	)).Children(func() {
		ui.Show(editing.Get, func() {
			quietDanger("Delete connection", func() {
				name := st.draftName.Get()
				st.AskConfirm(confirmRequest{
					Title:       "Delete connection?",
					Message:     "Delete " + name + "?",
					Detail:      "The profile and its stored secret are removed. This cannot be undone.",
					Action:      "Delete",
					Destructive: true,
				}, func() {
					st.DeleteProfile(st.editingID.Get(), nil)
					st.CancelEditor()
				}, nil)
			})
		})
		quietButton("Test connection", st.TestConnection)
		ui.Show(func() bool { return st.testState.Get().Running }, func() {
			ui.Spinner().Style(s.Height(12))
		})
		ui.Show(func() bool { return testDone(st) }, func() {
			ok := st.testState.Get().OK
			color := dangerColor
			label := "Failed"
			if ok {
				color = s.LightDark(s.Hex("#188a42"), s.Hex("#5fd38a"))
				label = "Connected"
			}
			ui.Row().Style(s.Of(s.Align(s.Center), s.Gap(6))).Children(func() {
				statusDot(func() s.Color { return color })
				ui.Text(label).Style(s.Of(
					s.FontSize(fontSmall), s.TextColor(color), s.NoWrap(true),
				))
			})
		})
		ui.Spacer().Style(s.Grow(1))
		quietButton("Cancel", st.CancelEditor)
		primaryButton("Save", func() {
			st.SaveConnection()
			if !st.editorOpen.Get() && st.selectedID.Get() != "" {
				st.OpenTab(st.selectedID.Get())
			}
		})
	})
}

// testDone reports a finished test with something to say.
func testDone(st *State) bool {
	ts := st.testState.Get()
	return !ts.Running && ts.Message != ""
}

// testFailed reports a finished test that failed, whose message the body
// shows whole.
func testFailed(st *State) bool {
	ts := st.testState.Get()
	return !ts.Running && ts.Message != "" && !ts.OK
}

// editorSection is a captioned group of editor rows.
func editorSection(title string, rows func()) {
	ui.Column().Style(s.Of(s.Width(s.Fill), s.Gap(10))).Children(func() {
		ui.Text(title).Style(s.Of(
			s.FontSize(fontFine), s.FontWeight(s.Semibold),
			s.TextColor(appPalette.faint),
		))
		ui.Column().Style(s.Of(s.Width(s.Fill), s.Gap(12))).Children(rows)
	})
}

// editorLabelWidth lines the editor's labels up in one column.
const editorLabelWidth float32 = 104

// editorRow is one labelled editor control, with its description under
// the control.
func editorRow(label string, control func(), description string) {
	ui.Column().Style(s.Of(s.Width(s.Fill), s.Gap(4))).Children(func() {
		ui.Row().Style(s.Of(s.Width(s.Fill), s.Align(s.Center), s.Gap(14))).Children(func() {
			ui.Text(label).Style(s.Of(
				s.Width(editorLabelWidth), s.NoShrink(true),
				s.FontSize(fontUI), s.TextColor(appPalette.muted),
			))
			ui.Row().Style(s.Of(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(8))).Children(control)
		})
		if description != "" {
			ui.Row().Style(s.Of(s.Width(s.Fill))).Children(func() {
				ui.Box().Style(s.Of(s.Width(editorLabelWidth+14), s.NoShrink(true)))
				ui.Text(description).Style(s.Of(
					s.Grow(1), s.MinWidth(0),
					s.FontSize(fontSmall), s.TextColor(appPalette.faint),
				))
			})
		}
	})
}
