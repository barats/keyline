// Package app is Keyline's shell: it owns the data paths, the support
// log and the window, and hands the services to the ui model
// (Tech_Design §2).
package app

import (
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/barats/keyline/internal/store"
	"github.com/barats/keyline/internal/ui"
	"github.com/egoist/mygo"
	mui "github.com/egoist/mygo/ui"
)

// launchStart is when the process began, the base of the startup line in
// the log (README numbers measure from it).
var launchStart = time.Now()

// App wires the services together for main.
type App struct {
	state *ui.State
	log   *Log
	win   *mygo.Window
	lock  *instanceLock
}

// New resolves paths, loads stores and builds the model. A malformed
// profiles.json is moved aside so the app starts with a clean slate
// instead of dying on launch; the incident lands in the log.
func New() (*App, error) {
	log := NewLog()

	profilesPath, err := store.DefaultPath()
	if err != nil {
		return nil, fmt.Errorf("resolve profiles path: %w", err)
	}
	settingsPath, err := store.DefaultSettingsPath()
	if err != nil {
		return nil, fmt.Errorf("resolve settings path: %w", err)
	}
	historyPath, err := store.DefaultConsoleHistoryPath()
	if err != nil {
		return nil, fmt.Errorf("resolve console history path: %w", err)
	}

	if err := recoverCorruptProfiles(profilesPath, log); err != nil {
		return nil, err
	}
	doc, err := store.LoadDocument(profilesPath)
	if err != nil {
		return nil, err
	}
	settings, err := store.LoadSettings(settingsPath)
	if err != nil {
		// Bad settings only cost the overrides; the defaults stand.
		log.Logf("settings.json is unreadable (%v); using defaults", err)
	}

	secrets := store.DefaultSecrets(func() bool {
		s, err := store.LoadSettings(settingsPath)
		if err != nil {
			return false
		}
		return s.ForbidPlaintextSecrets
	})

	state, err := ui.NewState(ui.Config{
		ProfilesPath:       profilesPath,
		SettingsPath:       settingsPath,
		ConsoleHistoryPath: historyPath,
		Secrets:            secrets,
		Settings:           settings,
		Logger:             log,
	})
	if err != nil {
		return nil, err
	}
	log.Logf("Keyline starting; %d saved profile(s), data in %s", len(doc.Profiles), profilesPath)
	return &App{state: state, log: log}, nil
}

// recoverCorruptProfiles moves a malformed profiles.json aside so the app
// starts with a clean slate; the user's file is preserved for inspection.
func recoverCorruptProfiles(profilesPath string, log *Log) error {
	_, statErr := os.Stat(profilesPath)
	if statErr != nil {
		return nil // no file, nothing to recover
	}
	if _, err := store.LoadDocument(profilesPath); err == nil {
		return nil
	}
	aside := profilesPath + ".corrupt"
	log.Logf("profiles.json is malformed; moving it to %s and starting fresh", aside)
	_ = os.Remove(aside) // keep only one generation
	if err := os.Rename(profilesPath, aside); err != nil {
		return fmt.Errorf("cannot move malformed profiles.json aside: %w", err)
	}
	return nil
}

// Run enforces the single-instance rule, sets the app identity and the
// menu bar, opens the main window and blocks in the native event loop.
// A second launch signals the running one to focus and exits quietly.
func (a *App) Run() error {
	mygo.App.SetName("Keyline")
	lock, err := acquireInstance(func() {
		if a.win != nil {
			a.win.Focus() // best-effort focus forwarding (Tech_Design §11)
		}
	})
	if errors.Is(err, ErrAnotherInstance) {
		a.log.Logf("another Keyline instance is running; asked it to focus")
		return nil
	}
	if err != nil {
		return fmt.Errorf("single-instance lock: %w", err)
	}
	a.lock = lock

	mygo.App.WhenReady(func() {
		mygo.App.SetMenu(buildMenu(a.state, a.log))
		a.win = mygo.NewWindow(mygo.WindowOptions{
			Title:     "Keyline",
			Width:     1180,
			Height:    760,
			MinWidth:  880,
			MinHeight: 560,
			StateKey:  "main",
			// Hidden title bar: the page draws its own drag strip and
			// the traffic lights sit inset over the sidebar, as
			// music.egoist.dev does. Vibrancy returns in the polish
			// pass on macOS 26 if wanted; the solid warm sidebar reads
			// the same everywhere today.
			TitleBarStyle:        mygo.TitleBarHidden,
			TitleBarHeight:       46,
			TrafficLightPosition: &mygo.Point{X: 20, Y: 20},
			BackgroundColor:      "light-dark(#ffffff, #131315)",
			Content:              mui.View(func() { ui.Root(a.state) }),
		})
		a.win.OnReadyToShow(func() {
			a.log.Logf("startup: first frame after %d ms", time.Since(launchStart).Milliseconds())
		})
	})
	return mygo.App.Run()
}

// Shutdown releases the instance lock, cancels open sessions and closes
// the log; call after Run returns.
func (a *App) Shutdown() {
	if a.lock != nil {
		a.lock.Release()
	}
	a.state.Shutdown()
	a.log.Close()
}
