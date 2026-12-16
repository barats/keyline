package ui

// The settings window: grouped, aligned fields bound to the real settings
// store (store.Settings), with the theme override applied live and the
// window's bounds remembered.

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
		Width:     680,
		Height:    600,
		MinWidth:  600,
		MinHeight: 460,
		StateKey:  "settings",
		Content:   ui.View(func() { settingsView(st) }),
	})
}

// settingsView is the settings window's content: a centered column of
// grouped fields, so widening the window keeps the form readable.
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
	largeValue := ui.NewSignal(settingsChoiceBytes(st.settings.LargeValueBytes))
	blockDanger := ui.NewSignal(st.settings.ConsoleBlockDangerous)
	gateConfirm := ui.NewSignal(st.settings.ConsoleGateConfirm)
	confirmDelete := ui.NewSignal(st.settings.ConfirmDelete)

	ui.ScrollView().Style(s.Of(s.Width(s.Fill), s.Height(s.Fill))).Children(func() {
		ui.Row().Style(s.Of(s.Width(s.Fill), s.Justify(s.Center))).Children(func() {
			ui.Column().Style(s.Of(
				s.Width(s.Fill), s.MaxWidth(640), s.Padding(28, 24), s.Gap(18),
			)).Children(func() {
				ui.Row().Style(s.Of(s.Width(s.Fill), s.Align(s.Center), s.Gap(12))).Children(func() {
					ui.Text("Settings").Style(s.Of(s.FontSize(20), s.FontWeight(s.Semibold)))
					ui.Spacer().Style(s.Grow(1))
					ui.Text("Changes save automatically.").Style(s.Of(
						s.FontSize(fontSmall), s.TextColor(appPalette.faint),
					))
				})

				settingsSection("APPEARANCE", func() {
					settingsRow("Theme", func() {
						segmented(themeIdx, []string{"Light", "Dark", "System"}, func(i int) {
							st.SetThemeOverride([]string{"light", "dark", "system"}[i])
						})
					}, "System follows the OS appearance.")
				})

				settingsSection("BROWSER", func() {
					settingsRow("Scan count", func() {
						ui.Select(scanCount, []string{"100", "300", "500", "1000"}).
							Style(s.Width(160), s.Height(28))
					}, "How many keys each SCAN step fetches. Applies immediately to open connections.")
					settingsRow("Large-value threshold", func() {
						ui.Select(largeValue, largeValueChoices).
							Style(s.Width(160), s.Height(28))
					}, "Values over this size ask before loading.")
				})

				settingsSection("CONSOLE & SAFETY", func() {
					settingsSwitch("Confirm dangerous console commands", gateConfirm,
						"FLUSHDB, FLUSHALL, DEBUG, SHUTDOWN and CONFIG ask every time.")
					settingsSwitch("Block dangerous console commands outright", blockDanger,
						"Refuses them without asking.")
					settingsSwitch("Confirm key deletes", confirmDelete,
						"UNLINK asks before it removes a key.")
				})

				ui.Text("Keyline " + Version + " · MIT licensed").Style(s.Of(
					s.FontSize(fontFine), s.TextColor(appPalette.faint),
				))
			})
		})
	})

	// Persist changes as they happen.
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
	ui.Watch(largeValue.Get, func(v, _ string) {
		if n, ok := bytesFromChoice(v); ok {
			st.SaveSettingsFields(func(set *store.Settings) { set.LargeValueBytes = n })
		}
	})
}

// settingsSection groups rows under a quiet caption.
func settingsSection(title string, rows func()) {
	ui.Column().Style(s.Of(s.Width(s.Fill), s.Gap(10))).Children(func() {
		ui.Text(title).Style(s.Of(
			s.FontSize(fontFine), s.FontWeight(s.Semibold),
			s.TextColor(appPalette.faint),
		))
		ui.Column().Style(s.Of(s.Width(s.Fill), s.Gap(14))).Children(rows)
	})
}

// settingsLabelWidth keeps labels in one left-aligned column, as macOS
// settings forms do; the control column takes the rest.
const settingsLabelWidth float32 = 250

// settingsRow is one label and control, with the description under the
// control so it reads as part of the setting.
func settingsRow(label string, control func(), description string) {
	ui.Column().Style(s.Of(s.Width(s.Fill), s.Gap(4))).Children(func() {
		ui.Row().Style(s.Of(s.Width(s.Fill), s.Align(s.Start), s.Gap(16))).Children(func() {
			ui.Text(label).Style(s.Of(
				s.Width(settingsLabelWidth), s.NoShrink(true),
				s.FontSize(fontUI), s.FontWeight(s.Medium),
				s.TextColor(appPalette.text),
			))
			ui.Box().Style(s.Of(s.Grow(1), s.MinWidth(0))).Children(control)
		})
		if description != "" {
			ui.Row().Style(s.Of(s.Width(s.Fill))).Children(func() {
				ui.Box().Style(s.Of(s.Width(settingsLabelWidth+16), s.NoShrink(true)))
				ui.Text(description).Style(s.Of(
					s.Grow(1), s.MinWidth(0),
					s.FontSize(fontSmall), s.TextColor(appPalette.muted),
				))
			})
		}
	})
}

// settingsSwitch is a labelled switch aligned to the control column's
// right edge, with its description under it.
func settingsSwitch(label string, on *ui.Signal[bool], description string) {
	settingsRow(label, func() {
		ui.Row().Style(s.Of(s.Width(s.Fill), s.Justify(s.End))).Children(func() {
			ui.Switch(on, "").Label(label)
		})
	}, description)
}

func settingsChoice(n int) string {
	return strconv.Itoa(n)
}

var largeValueChoices = []string{"256 KB", "1 MB", "10 MB", "50 MB"}

// settingsChoiceBytes names the largest option that does not exceed n, so
// the select shows a setting it would save back unchanged.
func settingsChoiceBytes(n int64) string {
	switch {
	case n <= 256<<10:
		return "256 KB"
	case n <= 1<<20:
		return "1 MB"
	case n <= 10<<20:
		return "10 MB"
	default:
		return "50 MB"
	}
}

// bytesFromChoice maps a large-value option back to its byte threshold.
func bytesFromChoice(choice string) (int64, bool) {
	switch choice {
	case "256 KB":
		return 256 << 10, true
	case "1 MB":
		return 1 << 20, true
	case "10 MB":
		return 10 << 20, true
	case "50 MB":
		return 50 << 20, true
	}
	return 0, false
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
