package ui

// The settings window: six rows bound to the real settings store
// (store.Settings), with the theme override applied live.

import (
	"strconv"

	"github.com/barats/keyline/internal/store"
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// openSettings shows the settings window, creating it on first use.
// OpenSettings shows the settings window (the ⌘, shortcut and the menu
// item land here).
func (s *State) OpenSettings() { openSettings(s) }

func openSettings(st *State) {
	if st.settingsWin != nil {
		st.settingsWin.Show()
		return
	}
	st.settingsWin = mygo.NewWindow(mygo.WindowOptions{
		Title:     "Keyline Settings",
		Width:     560,
		Height:    480,
		MinWidth:  480,
		MinHeight: 400,
		Content:   ui.View(func() { settingsView(st) }),
	})
}

// settingsView is the settings window's content.
func settingsView(st *State) {
	c := ui.Current()
	lightT, darkT := appThemes()
	c.SetThemes(lightT, darkT)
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

	themeIdx := ui.NewSignal(0)
	ui.Watch(st.themeOverride.Get, func(v, _ string) {
		themeIdx.Set(map[string]int{"light": 0, "dark": 1, "system": 2}[v])
	})
	scanCount := ui.NewSignal(settingsChoice(st.settings.ScanCount))
	blockDanger := ui.NewSignal(st.settings.ConsoleBlockDangerous)
	gateConfirm := ui.NewSignal(st.settings.ConsoleGateConfirm)
	confirmDelete := ui.NewSignal(st.settings.ConfirmDelete)

	ui.ScrollView().Style(s.Of(s.Width(s.Fill), s.Height(s.Fill))).Children(func() {
		ui.Column().Style(s.Of(
			s.Width(s.Fill), s.Padding(24), s.Gap(18), s.MaxWidth(560),
		)).Children(func() {
			ui.Text("Settings").Style(s.Of(s.FontSize(15), s.FontWeight(s.Semibold)))

			ui.Field("Theme", func() {
				ui.Box().Children(func() {
					segmented(themeIdx, []string{"Light", "Dark", "System"}, func(i int) {
						st.SetThemeOverride([]string{"light", "dark", "system"}[i])
					})
				})
			}).Description("System follows the OS appearance.")

			ui.Field("Scan count", func() {
				ui.Select(scanCount, []string{"100", "300", "500", "1000"}).Style(s.Height(28))
			}).Description("How many keys each SCAN step fetches. Applies immediately to open connections.")

			ui.Field("Large-value threshold", func() {
				ui.Select(ui.NewSignal(settingsChoiceBytes(st.settings.LargeValueBytes)),
					[]string{"256 KB", "1 MB", "10 MB", "50 MB"}).Style(s.Height(28))
			}).Description("Values over this size ask before loading.")

			ui.Toggle(gateConfirm, "Confirm dangerous console commands")
			ui.Text("FLUSHDB, FLUSHALL, DEBUG, SHUTDOWN and CONFIG ask every time.").Style(s.Of(
				s.FontSize(fontFine), s.TextColor(appPalette.faint), s.PaddingStart(16),
			))
			ui.Toggle(blockDanger, "Block dangerous console commands outright")

			ui.Toggle(confirmDelete, "Confirm key deletes")

			// Persist toggles as they change.
			ui.Watch(blockDanger.Get, func(v, _ bool) {
				st.SaveSettingsFields(func(set *store.Settings) { set.ConsoleBlockDangerous = v })
			})
			ui.Watch(gateConfirm.Get, func(v, _ bool) {
				st.SaveSettingsFields(func(set *store.Settings) { set.ConsoleGateConfirm = v })
			})
			ui.Watch(confirmDelete.Get, func(v, _ bool) {
				st.SaveSettingsFields(func(set *store.Settings) { set.ConfirmDelete = v })
			})
			ui.Watch(scanCount.Get, func(v, _ string) {
				if n, err := strconvAtoi(v); err == nil {
					st.SaveSettingsFields(func(set *store.Settings) { set.ScanCount = n })
				}
			})
		})
	})
}

func settingsChoice(n int) string {
	return strconv.Itoa(n)
}

func settingsChoiceBytes(n int64) string {
	switch {
	case n < 1<<20:
		return "256 KB"
	case n < 10<<20:
		return "1 MB"
	case n < 50<<20:
		return "10 MB"
	default:
		return "50 MB"
	}
}

func strconvAtoi(s string) (int, error) {
	n := 0
	for _, r := range s {
		if r < '0' || r > '9' {
			return 0, errNotNumber
		}
		n = n*10 + int(r-'0')
	}
	return n, nil
}

type errNotNumberT struct{}

func (errNotNumberT) Error() string { return "not a number" }

var errNotNumber error = errNotNumberT{}
