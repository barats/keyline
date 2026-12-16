package ui

// Keyline's brand marks: the key tile used by About and the branded
// confirmation dialogs, drawn from the same Lucide key as the type pills.

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// brandMark draws the key in a rounded accent tile. It is the compact
// form of the app icon, so dialogs carry the same mark in dev and in a
// packaged build.
func brandMark(size float32) ui.Element {
	return ui.Box().Style(s.Of(
		s.Width(size), s.Height(size), s.Radius(size*0.22),
		s.Background(appPalette.accent),
		s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
	)).Children(func() {
		ui.Icon(iconKeyMark).Style(s.Of(
			s.Width(size*0.56), s.Height(size*0.56),
			s.TextColor(appPalette.onAccent),
		))
	})
}
