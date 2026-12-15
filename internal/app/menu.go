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
	about := func(*mygo.MenuItem, *mygo.Window) {
		_, _ = mygo.Dialog.Message(mygo.MessageOptions{
			Type:    mygo.MessageInfo,
			Title:   "About Keyline",
			Message: "Keyline " + ui.Version,
			Detail:  "A native, Redis-only desktop client. MIT licensed.",
		})
	}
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
				{Role: mygo.RoleAbout},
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
				{Label: "Toggle Console", ID: "toggle-console", Accelerator: "CmdOrCtrl+J",
					Click: func(*mygo.MenuItem, *mygo.Window) { st.ToggleConsole() }},
				{Label: "Refresh", ID: "refresh", Accelerator: "CmdOrCtrl+R",
					Click: func(*mygo.MenuItem, *mygo.Window) { st.BrowserRefresh() }},
			},
		},
		{
			Label: "Help",
			Submenu: []*mygo.MenuItem{
				{Label: "About Keyline", ID: "about", Click: about},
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
