package ui

// The connection sheet (round 4): right-side slide-in over the main
// area, grouped Connection / Auth sections open, TLS / topology behind
// a disclosure, an inline Test connection row, and the footer actions.
// Everything binds State's editor signals (state.go), which carry the
// draft, the validation and the secret handling (ADR 0002).

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"time"
)

// connectionSheet slides over the main area's right side.
func connectionSheet(st *State) {
	slide := ui.AnimateTo(func() float32 {
		if st.editorOpen.Get() {
			return 0
		}
		return 1
	}, ui.Animation{Spring: ui.SpringOptions{Duration: 340 * time.Millisecond, Bounce: 0.18}})
	editing := ui.NewMemo(func() bool { return st.editingID.Get() != "" })
	advOpen := ui.NewSignal(false)

	// A dim under the sheet while it is open: marks the editor as
	// modal and keeps the main area's buttons from painting through
	// the sliding sheet.
	ui.Show(st.editorOpen.Get, func() {
		ui.Box().Style(s.Of(
			s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0),
			s.Background(appPalette.cardShade),
		))
	})

	sheet := ui.Column().Style(s.Of(
		s.Position(s.Absolute), s.Top(0), s.Right(0), s.Bottom(0),
		s.Width(480),
		s.Background(appPalette.bg),
		s.Radius(radiusSheet, 0, 0, radiusSheet),
		s.Shadow(s.BoxShadow{X: -8, Blur: 32, Color: appPalette.cardShade}),
		s.Padding(20),
		s.Gap(14),
		ui.LiveOpacity(func() float32 { return 1 - slide.Get() }),
		ui.LivePose(func() s.Transform {
			return s.Transform{X: slide.Get() * 490}
		}),
	))
	sheet.Children(func() {
		ui.Show(func() bool { return st.editorOpen.Get() }, func() {
			ui.Row().Style(s.Of(s.Width(s.Fill), s.Align(s.Center), s.Gap(8))).Children(func() {
				ui.Text(func() string {
					if editing.Get() {
						return "Edit connection"
					}
					return "New connection"
				}).Style(s.Of(s.FontSize(15), s.FontWeight(s.Semibold), s.Grow(1)))
				iconButton(iconX, 13, "Close sheet", st.CancelEditor)
			})

			ui.ScrollView().Style(s.Of(s.Width(s.Fill), s.Grow(1))).Children(func() {
				ui.Column().Style(s.Of(s.Width(s.Fill), s.Gap(12))).Children(func() {
					// Connection.
					ui.Field("Name", func() {
						ui.TextInput(st.draftName).Placeholder("local").Style(s.Height(28))
					})
					ui.Row().Style(s.Of(s.Width(s.Fill), s.Align(s.Center), s.Gap(6))).Children(func() {
						ui.Field("Address", func() {
							ui.TextInput(st.draftAddr).Placeholder("127.0.0.1:6379").Style(s.Height(28))
						}).Description("Host and port; the port defaults to 6379.")
						quietButton("Import URI", st.ImportURI)
					})
					ui.Show(func() bool { return st.draftURI.Get() != "" }, func() {
						ui.Field("Import URI", func() {
							ui.TextInput(st.draftURI).Placeholder("rediss://user:pass@host:6390/3").Style(s.Height(28))
						}).Description("Scheme sets TLS, the path sets the database.")
					})

					hairline(false)

					// Auth.
					ui.Field("Username", func() {
						ui.TextInput(st.draftUser).Placeholder("default").Style(s.Height(28))
					})
					ui.Field("Password", func() {
						ui.TextInput(st.draftPass).Password(true).Style(s.Height(28))
					}).Description("Saved to the OS keychain; empty keeps the stored one.")
					ui.Field("Database", func() {
						ui.TextInput(st.draftDB).Placeholder("0").Style(s.Height(28))
					})

					hairline(false)

					// TLS + topology, collapsed behind the disclosure.
					ui.Row().Style(s.Of(s.Width(s.Fill), s.Align(s.Center), s.Gap(8))).Children(func() {
						quietButtonDyn(func() string {
							if advOpen.Get() {
								return "Hide TLS and topology"
							}
							return "TLS, topology…"
						}, func() { advOpen.Set(!advOpen.Get()) })
						ui.Spacer().Style(s.Grow(1))
					})
					ui.Show(advOpen.Get, func() {
						ui.Column().Style(s.Of(s.Width(s.Fill), s.Gap(12), s.PaddingStart(4))).Children(func() {
							ui.Field("Mode", func() {
								ui.Select(st.draftMode, []string{"direct", "sentinel", "cluster"}).Style(s.Height(28))
							}).Description("Sentinel and cluster arrive in 0.2.")
							ui.Toggle(st.draftTLS, "Use TLS")
							ui.Show(st.draftTLS.Get, func() {
								ui.Column().Style(s.Of(s.Width(s.Fill), s.Gap(12))).Children(func() {
									ui.Field("SNI override", func() {
										ui.TextInput(st.draftSNI).Placeholder("redis.example.com").Style(s.Height(28))
									})
									ui.Toggle(st.draftNoTLSV, "Skip certificate verification")
								})
							})
						})
					})

					hairline(false)

					// Test connection row.
					ui.Row().Style(s.Of(s.Width(s.Fill), s.Align(s.Center), s.Gap(10))).Children(func() {
						quietButton("Test connection", st.TestConnection)
						ui.Show(func() bool { return st.testState.Get().Running }, func() {
							ui.Spinner().Style(s.Height(12))
						})
						ui.Show(func() bool { return st.testState.Get().Message != "" }, func() {
							ui.Text(func() string { return st.testState.Get().Message }).Style(s.Of(
								s.Font("monospace"), s.FontSize(fontSmall),
								s.TextColor(func() s.Color {
									if st.testState.Get().OK {
										return s.LightDark(s.Hex("#188a42"), s.Hex("#5fd38a"))
									}
									if st.testState.Get().Running {
										return appPalette.muted
									}
									return dangerColor
								}),
							))
						})
					})

					ui.Show(func() bool { return st.editorError.Get() != "" }, func() {
						ui.Text(st.editorError).Style(s.Of(
							s.FontSize(fontSmall), s.TextColor(dangerColor),
						))
					})
				})
			})

			// Footer.
			ui.Row().Style(s.Of(s.Width(s.Fill), s.Align(s.Center), s.Gap(8))).Children(func() {
				ui.Show(editing.Get, func() {
					quietDanger("Delete connection", func() {
						ok, err := mygoDialogConfirm(
							"Delete connection", "Delete "+st.draftName.Get()+"?",
							"The profile and its stored secret are removed. This cannot be undone.",
							"Delete")
						if err != nil || !ok {
							return
						}
						st.DeleteProfile(st.editingID.Get(), nil)
						st.CancelEditor()
					})
				})
				ui.Spacer().Style(s.Grow(1))
				quietButton("Cancel", st.CancelEditor)
				primaryButton("Save", func() {
					st.SaveConnection()
					// A saved connection opens or focuses its tab.
					if !st.editorOpen.Get() && st.selectedID.Get() != "" {
						st.OpenTab(st.selectedID.Get())
					}
				})
			})
		})
	})
}
