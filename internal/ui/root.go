package ui

// Root composes the redesigned window: tree sidebar (traffic lights,
// drag strip) | tabbed main area. Overlays live inside main.

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Root composes the redesigned window: the tree sidebar on the left, the
// tabbed workspace (or the connections home) on the right, with the
// connection editor, the new-key panel and branded dialogs over it.
func Root(st *State) {
	st.ctx = ui.Current()
	c := ui.Current()

	lightT, darkT := appThemes()
	c.SetThemes(lightT, darkT)

	// The theme setting pins light or dark, or follows the system.
	ui.Watch(st.themeOverride.Get, func(v, _ string) {
		switch v {
		case "light":
			c.SetTheme(lightT)
		case "dark":
			c.SetTheme(darkT)
		default:
			c.SetTheme(nil)
		}
	})

	// Esc cascade: sheet → new-key panel → console gate → console →
	// inspector.
	ui.Shortcut(0, ui.KeyEscape, func() {
		switch {
		case st.confirmOpen.Get():
			st.ConfirmCancelled()
		case st.editorOpen.Get():
			st.CancelEditor()
		case st.inspectorCreate.Get():
			st.CancelCreateKey()
		case st.gateOpen.Get():
			st.CancelConsoleGate()
		case st.consoleOpen.Get():
			st.ToggleConsole()
		default:
			st.CloseInspector()
		}
	})
	// Tab keyboard (design round 4) and the browser's delete shortcut.
	// The menu-covered bindings (⌘N, ⌘R, ⌘J, ⌘,) live in the menu bar.
	ui.Shortcut(ui.Cmd, ui.KeyW, st.CloseActiveTab)
	ui.Shortcut(ui.Ctrl, ui.KeyTab, func() { st.CycleTab(1) })
	for i := range 9 {
		n := i
		ui.Shortcut(ui.Cmd, ui.Key1+ui.Key(n), func() { st.SelectTabN(n) })
	}
	ui.Shortcut(ui.Cmd, ui.KeyBackspace, func() { confirmDeleteKey(st) })

	root := ui.Row().Style(s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch)))
	root.Children(func() {
		// The sidebar collapses entirely (round 4); shown, it is a
		// resizable 240–360 pane.
		ui.Show(func() bool { return !st.sidebarCollapsed.Get() }, func() {
			ui.Split(st.sidebarWidth,
				func() { sidebar(st) },
				func() { mainArea(st) },
			).Limits(ui.SplitLimits{FirstMin: 240, FirstMax: 360}).
				Style(s.Of(s.Width(s.Fill), s.Height(s.Fill)))
		}, func() { mainArea(st) })
		connectionSheet(st)
		newKeyPanel(st)
		consoleGatePanel(st)
		confirmDialog(st)
	})
}

// mainArea is the tabbed workspace, or the connections home when no tab
// is open. The workspace remounts per active tab, so every signal
// binding belongs to that tab.
func mainArea(st *State) {
	ui.Show(func() bool { return st.activeTabID.Get() != "" }, func() {
		ui.DynamicOn(func() string { return st.activeTabID.Get() }, func(id string) {
			workspace(st, st.Tab(id))
		})
	}, func() { home(st) })
}

// newKeyPanel is the create-key panel (Tech_Design §6): name and type,
// collision-checked against the server, then the inspector opens on the
// empty key — the first edit creates it.
func newKeyPanel(st *State) {
	ui.Show(func() bool { return st.createPanelOpen.Get() }, func() {
		ui.Box().Style(s.Of(
			s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0),
			s.Align(s.Center), s.Justify(s.Center),
			s.Background(appPalette.cardShade),
		)).Children(func() {
			ui.Column().Style(s.Of(
				s.Width(380),
				s.Background(appPalette.bg),
				s.Radius(radiusSheet),
				s.Shadow(s.BoxShadow{Y: 8, Blur: 40, Color: appPalette.cardShade}),
				s.Padding(18), s.Gap(12),
			)).Children(func() {
				ui.Row().Style(s.Of(s.Width(s.Fill), s.Align(s.Center), s.Gap(8))).Children(func() {
					ui.Text("New key").Style(s.Of(
						s.FontSize(15), s.FontWeight(s.Semibold), s.Grow(1),
					))
					iconButton(iconX, 13, "Close panel", st.CancelCreateKey)
				})
				ui.Field("Key name", func() {
					ui.TextInput(st.createName).Placeholder("session:12345").OnSubmit(st.ConfirmCreateKey).
						Style(s.Height(28))
				}).Description("The first edit creates it on the server.")
				ui.Field("Type", func() {
					ui.Select(st.createType, []string{"string", "hash", "list", "set", "zset"}).
						Style(s.Height(28))
				})
				ui.Show(func() bool { return st.createErr.Get() != "" }, func() {
					ui.Text(st.createErr).Style(s.Of(
						s.FontSize(fontSmall), s.TextColor(dangerColor),
					))
				})
				ui.Row().Style(s.Of(s.Width(s.Fill), s.Align(s.Center), s.Gap(8))).Children(func() {
					ui.Spacer().Style(s.Grow(1))
					quietButton("Cancel", st.CancelCreateKey)
					primaryButton("Create", func() {
						name := st.createName.Get()
						st.ConfirmCreateKey()
						// The flow succeeded when the inspector took the name.
						if st.inspectorKey.Get() == name {
							st.CloseNewKey()
						}
					})
				})
			})
		})
	})
}
