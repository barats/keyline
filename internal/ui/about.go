package ui

// The About window: the key mark, the version and the license, branded
// the same way in a development build and in a packaged app.

import (
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// OpenAbout shows the About window, creating it on first use.
func (s *State) OpenAbout() {
	if s.aboutWin != nil {
		s.aboutWin.Show()
		return
	}
	s.aboutWin = mygo.NewWindow(mygo.WindowOptions{
		Title:     "About Keyline",
		Width:     400,
		Height:    380,
		MinWidth:  360,
		MinHeight: 340,
		Content:   ui.View(func() { aboutView(s) }),
	})
	s.aboutWin.OnClosed(func() { s.aboutWin = nil })
}

func aboutView(st *State) {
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

	ui.Column().Style(s.Of(
		s.Width(s.Fill), s.Height(s.Fill), s.Background(appPalette.bg),
		s.Align(s.Center), s.Justify(s.Center), s.Gap(8), s.Padding(28),
	)).Children(func() {
		brandMark(76)
		ui.Text("Keyline").Style(s.Of(
			s.FontSize(22), s.FontWeight(s.Semibold), s.PaddingStart(0),
		))
		ui.Text("Version " + Version).Style(s.Of(
			s.FontSize(fontSmall), s.TextColor(appPalette.muted),
		))
		ui.Text("A native, Redis-only desktop client.").Style(s.Of(
			s.FontSize(fontUI), s.TextColor(appPalette.text),
		))
		ui.Box().Style(s.Of(
			s.Width(72), s.Height(1), s.Background(appPalette.hairline),
			s.MarginY(10),
		))
		ui.Text("MIT licensed · github.com/barats/keyline").Style(s.Of(
			s.FontSize(fontFine), s.TextColor(appPalette.faint),
		))
		primaryButton("Close", func() {
			if st.aboutWin != nil {
				st.aboutWin.Hide()
			}
		})
	})
}
