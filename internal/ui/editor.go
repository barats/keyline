package ui

import (
	"github.com/barats/keyline/internal/store"
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

var modeOptions = []string{store.ModeDirect, store.ModeSentinel, store.ModeCluster}

// editorView is the connection editor: URI import and the form scroll in
// the middle; the error, test result and actions stay pinned at the foot
// so Save is reachable at any window height.
func editorView(st *State) {
	editing := st.editingID.Get()
	title := "New connection"
	if editing != "" {
		if p, ok := st.profile(editing); ok {
			title = "Edit " + p.Name
		} else {
			title = "Edit connection"
		}
	}

	ui.Column().Style(s.Of(s.Width(s.Fill), s.Height(s.Fill))).Children(func() {
		ui.ScrollView().Style(s.Of(s.Width(s.Fill), s.Grow(1))).Children(func() {
			ui.Column().Style(s.Of(s.Width(s.Fill), s.MaxWidth(460), s.Padding(16), s.Gap(10))).Children(func() {
				ui.Text(title).Style(s.Of(s.FontSize(18), s.FontWeight(s.Bold)))

				// URI import (Tech_Design §3).
				ui.Field("Import URI", func() {
					ui.Row().Style(s.Of(s.Width(s.Fill), s.Gap(8))).Children(func() {
						ui.TextInput(st.draftURI).
							Placeholder("redis://:password@host:6379/0").
							OnSubmit(st.ImportURI).
							Style(s.Grow(1))
						ui.Button("Import").OnClick(st.ImportURI)
					})
				}).Description("Pasting a redis:// or rediss:// URI fills the form below.")

				ui.Field("Name", func() { ui.TextInput(st.draftName) }).
					Style(s.Width(s.Fill))
				ui.Field("Address", func() { ui.TextInput(st.draftAddr) }).
					Style(s.Width(s.Fill)).
					Description("host:port — the port defaults to 6379.")
				ui.Field("Username", func() { ui.TextInput(st.draftUser) }).
					Style(s.Width(s.Fill)).
					Description("Leave empty unless the server uses ACL users.")
				ui.Field("Password", func() {
					ui.TextInput(st.draftPass).Password(true)
				}).Style(s.Width(s.Fill)).Description(passwordDescription(st))
				ui.Field("Database", func() { ui.TextInput(st.draftDB) }).
					Style(s.Width(s.Fill)).
					Description("Logical DB 0–15 for standalone servers.")
				ui.Field("Mode", func() { ui.Select(st.draftMode, modeOptions) }).
					Style(s.Width(s.Fill)).
					Description("Sentinel and Cluster arrive in 0.2.")

				ui.Row().Style(s.Gap(10)).Children(func() {
					ui.Toggle(st.draftTLS, "Use TLS")
				})
				ui.Show(st.draftTLS, func() {
					ui.Column().Style(s.Of(s.Gap(8), s.PaddingStart(18))).Children(func() {
						ui.Field("TLS server name", func() { ui.TextInput(st.draftSNI) }).
							Style(s.Width(s.Fill)).
							Description("Leave empty to verify against the address's host.")
						ui.Column().Style(s.Gap(4)).Children(func() {
							ui.Toggle(st.draftNoTLSV, "Skip certificate verification")
							ui.Show(st.draftNoTLSV, func() {
								ui.Text("Connects without checking the server's certificate — only for self-signed servers.").
									Style(s.Of(s.TextColor(s.Palette.Warning), s.FontSize(11)))
							})
						})
					})
				})
			})
		})

		ui.Column().Style(s.Of(s.Width(s.Fill), s.Padding(12), s.Gap(8), s.Background(s.Palette.Surface))).Children(func() {
			ui.Show(func() bool { return st.editorError.Get() != "" }, func() {
				ui.Text(st.editorError).Style(s.Of(s.TextColor(s.Palette.Danger), s.FontSize(12)))
			})
			testResultRow(st)
			ui.Row().Style(s.Gap(8)).Children(func() {
				ui.PrimaryButton("Save").OnClick(st.SaveConnection)
				ui.Button("Test Connection").OnClick(st.TestConnection)
				ui.Spacer().Style(s.Grow(1))
				ui.Show(func() bool { return editing != "" }, func() {
					ui.Button("Delete…").OnClick(func() { confirmDelete(st, editing) })
				})
				ui.Button("Cancel").OnClick(st.CancelEditor)
			})
		})
	})
}

func passwordDescription(st *State) string {
	if st.editingID.Get() != "" {
		return "Leave empty to keep the saved password."
	}
	return "Leave empty for servers without a password."
}

// testResultRow shows the spinner while a test is running and its verdict.
func testResultRow(st *State) {
	ui.Row().Style(s.Of(s.Gap(8), s.Align(s.Center))).Children(func() {
		ui.Show(func() bool { return st.testState.Get().Running }, func() {
			ui.Spinner()
		})
		ui.Show(func() bool {
			ts := st.testState.Get()
			return !ts.Running && ts.Message != ""
		}, func() {
			ui.Text(func() string { return st.testState.Get().Message }).
				Style(s.TextColor(func() s.Color {
					if st.testState.Get().OK {
						return s.Palette.Success
					}
					return s.Palette.Danger
				}))
		})
	})
}

// confirmDelete shows the native destructive confirm (ADR 0005) and
// deletes on approval.
func confirmDelete(st *State, id string) {
	p, ok := st.profile(id)
	if !ok {
		return
	}
	result, err := mygo.Dialog.Message(mygo.MessageOptions{
		Type:               mygo.MessageWarning,
		Title:              "Delete connection",
		Message:            "Delete " + p.Name + "?",
		Detail:             "The saved profile and its stored password are removed. Keys on the server are untouched.",
		Buttons:            []string{"Delete", "Cancel"},
		DefaultButton:      1,
		CancelButton:       1,
		DestructiveButtons: []int{0},
	})
	if err != nil || result.Button != 0 {
		return
	}
	st.DeleteProfile(id, nil)
}
