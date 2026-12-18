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

	// Esc cascade: confirm → palette → Tools → duplicate → import → editor →
	// create-key panel → console gate → bulk TTL → clear multi-selection →
	// console → inspector.
	ui.Shortcut(0, ui.KeyEscape, func() {
		switch {
		case st.confirmOpen.Get():
			st.ConfirmCancelled()
		case st.paletteOpen.Get():
			st.ClosePalette()
		case st.toolsOpen.Get():
			st.CloseTools()
		case st.duplicateOpen.Get():
			st.CancelDuplicate()
		case st.importOpen.Get():
			st.CancelImport()
		case st.editorOpen.Get():
			st.CancelEditor()
		case st.createPanelOpen.Get():
			st.CancelCreateKey()
		case st.gateOpen.Get():
			st.CancelConsoleGate()
		case st.bulkTTLOpen.Get():
			st.CancelBulkTTL()
		case st.browserSel.Len() > 1:
			st.ClearBrowserSelection()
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
	ui.Shortcut(ui.Cmd, ui.KeyP, st.OpenPalette)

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
		bulkTTLPanel(st)
		palettePanel(st)
		consoleGatePanel(st)
		confirmDialog(st)
		duplicateDialog(st)
		importPanel(st)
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
	toolsSheet(st)
}

// newKeyPanel is the type-aware create-key panel (Tech_Design §6):
// name, type, optional TTL and a type-specific starting entry. With a
// starting entry the key is created atomically and opened; with an empty
// entry the inspector opens on a pending key and the first edit creates
// it.
func newKeyPanel(st *State) {
	ui.Show(func() bool { return st.createPanelOpen.Get() }, func() {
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
					ui.Text("New key").Style(s.Of(
						s.FontSize(15), s.FontWeight(s.Semibold), s.Grow(1),
					))
					iconButton(iconX, 13, "Close panel", st.CancelCreateKey)
				})
				ui.Field("Key name", func() {
					ui.TextInput(st.createName).Placeholder("session:12345").OnSubmit(st.ConfirmCreateKey).
						Style(s.Height(28))
				}).Description("With a starting entry the key is created now; leave it empty to create it on first edit.")
				ui.Field("Type", func() {
					ui.Select(st.createType, st.createTypeOptions).
						Style(s.Height(28))
				})
				ui.Field("TTL", func() {
					ui.TextInput(st.createTTL).Placeholder("Optional — 300, 90s, 5m, 2d").
						Style(s.Height(28))
				})
				ui.Show(func() bool { return st.createType.Get() == "string" }, func() {
					ui.Field("Starting value", func() {
						ui.TextInput(st.createA).Placeholder("hello").Style(s.Height(28))
					})
				})
				ui.Show(func() bool { return st.createType.Get() == "hash" }, func() {
					ui.Field("Field", func() {
						ui.TextInput(st.createA).Placeholder("field").Style(s.Height(28))
					})
					ui.Field("Value", func() {
						ui.TextInput(st.createB).Placeholder("value").Style(s.Height(28))
					})
				})
				ui.Show(func() bool { return st.createType.Get() == "list" }, func() {
					ui.Field("First item", func() {
						ui.TextInput(st.createA).Placeholder("item").Style(s.Height(28))
					})
				})
				ui.Show(func() bool { return st.createType.Get() == "set" }, func() {
					ui.Field("First member", func() {
						ui.TextInput(st.createA).Placeholder("member").Style(s.Height(28))
					})
				})
				ui.Show(func() bool { return st.createType.Get() == "zset" }, func() {
					ui.Field("Member", func() {
						ui.TextInput(st.createA).Placeholder("member").Style(s.Height(28))
					})
					ui.Field("Score", func() {
						ui.TextInput(st.createB).Placeholder("1.5").Style(s.Height(28))
					})
				})
				ui.Show(func() bool { return st.createType.Get() == "stream" }, func() {
					ui.Field("Starting field", func() {
						ui.TextInput(st.createA).Placeholder("field").Style(s.Height(28))
					})
					ui.Field("Starting value", func() {
						ui.TextInput(st.createB).Placeholder("value").Style(s.Height(28))
					})
				})
				ui.Show(func() bool { return st.createType.Get() == "json" }, func() {
					ui.Field("Starting JSON", func() {
						ui.TextInput(st.createA).Placeholder("{}").Style(s.Height(28))
					})
				})
				ui.Show(func() bool { return st.createErr.Get() != "" }, func() {
					ui.Text(st.createErr).Style(s.Of(
						s.FontSize(fontSmall), s.TextColor(dangerColor),
					))
				})
				ui.Row().Style(s.Of(s.Width(s.Fill), s.Align(s.Center), s.Gap(8))).Children(func() {
					ui.Spacer().Style(s.Grow(1))
					quietButton("Cancel", st.CancelCreateKey)
					primaryButton("Create", st.ConfirmCreateKey)
				})
			})
		})
	})
}
