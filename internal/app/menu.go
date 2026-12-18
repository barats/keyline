package app

// The menu bar (Tech_Design §8): File, View, Help plus the app and Edit
// menus the platforms expect. The menu carries the accelerator map's
// menu bindings — ⌘N, ⌘R, ⌘J and ⌘, (§9); the window-only bindings
// (Esc, ⌘K, ⌘W, Ctrl+Tab, ⌘1–9, ⌘⌫) stay in ui.Root.

import (
	"os/exec"
	"path/filepath"
	"runtime"

	"github.com/barats/keyline/internal/ui"
	"github.com/egoist/mygo"
)

// buildMenu assembles the application menu from templates wired to the
// model's actions.
func buildMenu(st *ui.State, log *Log) *mygo.Menu {
	openLog := func(*mygo.MenuItem, *mygo.Window) {
		if path := log.Path(); path != "" {
			_ = revealInFileManager(path)
		}
	}
	return mygo.NewMenu([]*mygo.MenuItem{
		{
			// The first item is the app menu on macOS.
			Label: "Keyline",
			Submenu: []*mygo.MenuItem{
				{Label: "About Keyline", ID: "about", Click: func(*mygo.MenuItem, *mygo.Window) { st.OpenAbout() }},
				mygo.Separator(),
				{Role: mygo.RoleHide},
				{Role: mygo.RoleQuit},
			},
		},
		{
			Label: "File",
			Submenu: []*mygo.MenuItem{
				{Label: "New Connection", ID: "new-connection", Accelerator: "CmdOrCtrl+N",
					Click: func(*mygo.MenuItem, *mygo.Window) { st.NewConnection() }},
				{Label: "Settings…", ID: "settings", Accelerator: "CmdOrCtrl+,",
					Click: func(*mygo.MenuItem, *mygo.Window) { st.OpenSettings() }},
				mygo.Separator(),
				{Label: "Import Keys…", ID: "import-keys",
					Click: func(*mygo.MenuItem, *mygo.Window) { st.OpenImport() }},
				{Label: "Export Selected Keys…", ID: "export-keys",
					Click: func(*mygo.MenuItem, *mygo.Window) { st.ExportSelected() }},
			},
		},
		{
			Label: "Edit",
			Submenu: []*mygo.MenuItem{
				{Role: mygo.RoleUndo},
				{Role: mygo.RoleRedo},
				mygo.Separator(),
				{Role: mygo.RoleCut},
				{Role: mygo.RoleCopy},
				{Role: mygo.RolePaste},
				{Role: mygo.RoleSelectAll},
			},
		},
		{
			Label: "View",
			Submenu: []*mygo.MenuItem{
				{Label: "Command Palette", ID: "command-palette", Accelerator: "CmdOrCtrl+P",
					Click: func(*mygo.MenuItem, *mygo.Window) { st.OpenPalette() }},
				mygo.Separator(),
				{Label: "Toggle Console", ID: "toggle-console", Accelerator: "CmdOrCtrl+J",
					Click: func(*mygo.MenuItem, *mygo.Window) { st.ToggleConsole() }},
				{Label: "Refresh", ID: "refresh", Accelerator: "CmdOrCtrl+R",
					Click: func(*mygo.MenuItem, *mygo.Window) { st.BrowserRefresh() }},
				mygo.Separator(),
				{Label: "Tools: Slow log", ID: "tools-slowlog",
					Click: func(*mygo.MenuItem, *mygo.Window) { st.OpenToolsTo("slowlog") }},
				{Label: "Tools: Pub/Sub", ID: "tools-pubsub",
					Click: func(*mygo.MenuItem, *mygo.Window) { st.OpenToolsTo("pubsub") }},
				{Label: "Tools: Memory", ID: "tools-memory",
					Click: func(*mygo.MenuItem, *mygo.Window) { st.OpenToolsTo("memory") }},
			},
		},
		{
			Label: "Help",
			Submenu: []*mygo.MenuItem{
				{Label: "Open Log", ID: "open-log", Click: openLog},
			},
		},
	})
}

// revealInFileManager shows the file in the platform's file manager.
func revealInFileManager(path string) error {
	switch runtime.GOOS {
	case "darwin":
		return exec.Command("open", "-R", path).Start()
	case "windows":
		return exec.Command("explorer", "/select,"+path).Start()
	default:
		return exec.Command("xdg-open", filepath.Dir(path)).Start()
	}
}
