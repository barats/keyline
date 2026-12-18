package ui

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/barats/keyline/internal/store"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// sidebarWidthDefault is the tree sidebar's default; the window wraps it
// in a split with 240–360 limits (round 4). Collapsed hides it entirely.
const sidebarWidthDefault float32 = 280

// The numeric scale every view draws from (v0.2 refined system): sans UI
// text, monospace for keys, values and numbers, one fixed density.
const (
	fontTitle   float32 = 17
	fontUI      float32 = 13
	fontSmall   float32 = 12
	fontMono    float32 = 12.5
	fontFine    float32 = 11
	rowHeight   float32 = 28
	radiusCtl   float32 = 6
	radiusPane  float32 = 10
	radiusSheet float32 = 14
)

// palette is Keyline's warm design system, light and dark.
type palette struct {
	dark      bool
	bg        s.Color
	sidebar   s.Color
	text      s.Color
	muted     s.Color
	faint     s.Color
	hairline  s.Color
	hover     s.Color
	press     s.Color
	accent    s.Color
	onAccent  s.Color
	cardShade s.Color
	subtle    s.Color
}

var lightPalette = palette{
	dark:      false,
	bg:        s.Hex("#ffffff"),
	sidebar:   s.Hex("#f7f6f4"),
	text:      s.Hex("#1a1a1c"),
	muted:     s.RGBA(26, 26, 28, 0.64),
	faint:     s.RGBA(26, 26, 28, 0.38),
	hairline:  s.RGBA(0, 0, 0, 0.08),
	hover:     s.RGBA(0, 0, 0, 0.05),
	press:     s.RGBA(0, 0, 0, 0.09),
	accent:    s.Oklch(0.60, 0.20, 27),
	onAccent:  s.Hex("#ffffff"),
	cardShade: s.RGBA(0, 0, 0, 0.18),
	subtle:    s.RGBA(0, 0, 0, 0.045).Over(s.Hex("#ffffff")),
}

var darkPalette = palette{
	dark:      true,
	bg:        s.Hex("#131315"),
	sidebar:   s.Hex("#1b1b1e"),
	text:      s.Hex("#f4f4f6"),
	muted:     s.RGBA(235, 235, 245, 0.58),
	faint:     s.RGBA(235, 235, 245, 0.34),
	hairline:  s.RGBA(255, 255, 255, 0.08),
	hover:     s.RGBA(255, 255, 255, 0.065),
	press:     s.RGBA(255, 255, 255, 0.11),
	accent:    s.Oklch(0.66, 0.19, 22),
	onAccent:  s.Hex("#ffffff"),
	cardShade: s.RGBA(0, 0, 0, 0.48),
	subtle:    s.RGBA(255, 255, 255, 0.065).Over(s.Hex("#131315")),
}

// appPalette resolves to the light or dark value at paint time, so styles
// follow theme changes without bindings.
var appPalette = palette{
	bg:        s.LightDark(lightPalette.bg, darkPalette.bg),
	sidebar:   s.LightDark(lightPalette.sidebar, darkPalette.sidebar),
	text:      s.LightDark(lightPalette.text, darkPalette.text),
	muted:     s.LightDark(lightPalette.muted, darkPalette.muted),
	faint:     s.LightDark(lightPalette.faint, darkPalette.faint),
	hairline:  s.LightDark(lightPalette.hairline, darkPalette.hairline),
	hover:     s.LightDark(lightPalette.hover, darkPalette.hover),
	press:     s.LightDark(lightPalette.press, darkPalette.press),
	accent:    s.LightDark(lightPalette.accent, darkPalette.accent),
	onAccent:  s.Hex("#ffffff"),
	cardShade: s.LightDark(lightPalette.cardShade, darkPalette.cardShade),
	subtle:    s.LightDark(lightPalette.subtle, darkPalette.subtle),
}

// useAccent replaces the theme's stock blue with Keyline's red, deriving
// hover and press as mygo-music does.
func useAccent(t *ui.Theme, p palette) {
	black, white := s.Hex("#000000"), s.Hex("#ffffff")
	t.Accent, t.AccentText = p.accent, p.onAccent
	t.AccentHover, t.AccentPressed = p.accent.MixOklab(black, 0.1), p.accent.MixOklab(black, 0.2)
	if p.dark {
		t.AccentHover, t.AccentPressed = p.accent.MixOklab(white, 0.15), p.accent.MixOklab(black, 0.15)
	}
}

// appThemes builds the pinned light/dark pair: warm neutrals, red accent,
// and a quiet 10% selection instead of the solid accent rows.
func appThemes() (light, dark *ui.Theme) {
	light = ui.LightTheme()
	useAccent(light, lightPalette)
	light.Selection = lightPalette.accent.Alpha(0.12)
	dark = ui.DarkTheme()
	useAccent(dark, darkPalette)
	dark.Selection = darkPalette.accent.Alpha(0.16)
	return light, dark
}

// Motion: one restrained set (design round 3).
var (
	hoverFade = ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 120 * time.Millisecond}, Colors: true})
	snapPose  = ui.Animate(&ui.Transition{Animation: ui.Snappy, Colors: true, Pose: true})
)

// selectionTint is the quiet chosen-row color: a low alpha of the accent,
// with and without focus, in lists and tables.
var selectionTint = s.LightDark(
	lightPalette.accent.Alpha(0.12),
	darkPalette.accent.Alpha(0.16),
)

// --- reusable surfaces ----------------------------------------------------

// hairline separates stacked regions with a 1px line.
func hairline(vertical bool) ui.Element {
	line := ui.Box()
	if vertical {
		line.Style(s.Width(1), s.Height(s.Fill), s.Background(appPalette.hairline))
	} else {
		line.Style(s.Width(s.Fill), s.Height(1), s.Background(appPalette.hairline))
	}
	return line
}

// quietButton is a small text button with a soft hover wash, used for
// secondary actions (Rename, TTL, Disconnect…).
func quietButton(label string, onClick func()) ui.Element {
	b := ui.ButtonBase().Style(
		s.Height(24), s.Padding(0, 8, 0, 8), s.Radius(radiusCtl),
		s.Align(s.Center), s.Justify(s.Center),
		s.FontSize(fontSmall), s.TextColor(appPalette.muted),
		s.Background(s.Transparent),
		s.Hover(s.Background(appPalette.hover)),
		s.Pressed(s.Background(appPalette.press)),
		hoverFade,
	).Label(label)
	b.Children(func() {
		ui.Text(label).Style(s.Of(s.FontSize(fontSmall), s.NoWrap(true)))
	})
	b.OnClick(onClick)
	return b
}

// quietButtonDyn is quietButton with a reactive label.
func quietButtonDyn(label func() string, onClick func()) ui.Element {
	b := ui.ButtonBase().Style(
		s.Height(24), s.Padding(0, 8, 0, 8), s.Radius(radiusCtl),
		s.Align(s.Center), s.Justify(s.Center),
		s.FontSize(fontSmall), s.TextColor(appPalette.muted),
		s.Background(s.Transparent),
		s.Hover(s.Background(appPalette.hover)),
		s.Pressed(s.Background(appPalette.press)),
		hoverFade,
	).Label(label)
	b.Children(func() {
		ui.Text(label).Style(s.Of(s.FontSize(fontSmall), s.NoWrap(true)))
	})
	b.OnClick(onClick)
	return b
}

// quietDanger is a quietButton that reads destructive.
func quietDanger(label string, onClick func()) ui.Element {
	b := ui.ButtonBase().Style(
		s.Height(24), s.Padding(0, 8, 0, 8), s.Radius(radiusCtl),
		s.Align(s.Center), s.Justify(s.Center),
		s.FontSize(fontSmall), s.TextColor(dangerColor),
		s.Background(s.Transparent),
		s.Hover(s.Background(dangerColor.Alpha(0.1))),
		s.Pressed(s.Background(dangerColor.Alpha(0.18))),
		hoverFade,
	).Label(label)
	b.Children(func() {
		ui.Text(label).Style(s.Of(s.FontSize(fontSmall), s.NoWrap(true)))
	})
	b.OnClick(onClick)
	return b
}

var dangerColor = s.LightDark(s.Hex("#c92a2a"), s.Hex("#f0716f"))

// iconButton is a borderless square button around an icon.
func iconButton(svg *ui.SVG, size float32, label string, onClick func()) ui.Element {
	b := ui.ButtonBase().Style(
		s.Width(size+16), s.Height(size+16),
		s.Align(s.Center), s.Justify(s.Center),
		s.Radius(radiusCtl),
		s.TextColor(appPalette.muted),
		s.Background(s.Transparent),
		s.Hover(s.Background(appPalette.hover)),
		s.Pressed(s.Scale(0.92)),
		snapPose,
	).Label(label)
	b.Children(func() {
		ui.Icon(svg).Style(s.Width(size), s.Height(size))
	})
	b.OnClick(onClick)
	return b
}

// primaryButton is the one solid red action per screen.
func primaryButton(label string, onClick func()) ui.Element {
	b := ui.ButtonBase().Style(
		s.Height(30), s.Padding(0, 14, 0, 14), s.Gap(6),
		s.Radius(radiusCtl), s.Align(s.Center), s.Justify(s.Center),
		s.FontSize(fontUI), s.FontWeight(s.Semibold),
		s.TextColor(appPalette.onAccent), s.Background(appPalette.accent),
		s.Hover(s.Background(s.LightDark(
			lightPalette.accent.MixOklab(s.Hex("#000000"), 0.1),
			darkPalette.accent.MixOklab(s.Hex("#ffffff"), 0.15),
		))),
		s.Pressed(s.Scale(0.97)),
		snapPose,
	).Label(label)
	b.Children(func() {
		ui.Text(label).Style(s.Of(
			s.FontSize(fontUI), s.FontWeight(s.Semibold), s.NoWrap(true),
		))
	})
	b.OnClick(onClick)
	return b
}

// fieldBox is a bordered input-like container (the search field).
func fieldBox(children func()) ui.Element {
	return ui.Row().Style(s.Of(
		s.Width(s.Fill), s.Height(28), s.Gap(6),
		s.Padding(0, 8, 0, 8), s.Align(s.Center),
		s.Radius(radiusCtl),
		s.Background(appPalette.bg),
		s.BorderColor(appPalette.hairline), s.BorderWidth(1),
		s.FocusWithin(s.BorderColor(appPalette.accent)),
	)).Children(children)
}

// chip is a small mono stat readout (keys, memory).
func chip(label, value func() string) ui.Element {
	return ui.Row().Style(s.Of(
		s.Height(22), s.Gap(5), s.Padding(0, 8, 0, 8),
		s.Align(s.Center), s.Radius(999),
		s.Background(appPalette.subtle),
	)).Children(func() {
		ui.Text(label).Style(s.Of(s.FontSize(fontFine), s.TextColor(appPalette.faint)))
		ui.Text(value).Style(s.Of(s.FontSize(fontFine), s.Font("monospace"), s.TextColor(appPalette.muted)))
	})
}

// statusDot is the 9px connection dot.
func statusDot(color func() s.Color) ui.Element {
	return ui.Box().Style(s.Of(
		s.Width(9), s.Height(9), s.Radius(5),
		s.Background(color),
	))
}

// typeHue is one Redis type's pill identity: a hue for the text and a
// wash for the background, in both appearances.
type typeHue struct {
	text s.Color
	wash s.Color
}

var typeHues = map[string]typeHue{
	"string": {
		text: s.LightDark(s.Hex("#5f5f66"), s.Hex("#a8a8b3")),
		wash: s.LightDark(s.RGBA(95, 95, 102, 0.10), s.RGBA(168, 168, 179, 0.14)),
	},
	"hash": {
		text: s.LightDark(s.Hex("#1d6fd8"), s.Hex("#6ea8f7")),
		wash: s.LightDark(s.RGBA(29, 111, 216, 0.11), s.RGBA(110, 168, 247, 0.17)),
	},
	"list": {
		text: s.LightDark(s.Hex("#188a42"), s.Hex("#5fd38a")),
		wash: s.LightDark(s.RGBA(24, 138, 66, 0.11), s.RGBA(95, 211, 138, 0.16)),
	},
	"set": {
		text: s.LightDark(s.Hex("#7a3fd1"), s.Hex("#b295f2")),
		wash: s.LightDark(s.RGBA(122, 63, 209, 0.11), s.RGBA(178, 149, 242, 0.17)),
	},
	"zset": {
		text: s.LightDark(s.Hex("#c0308a"), s.Hex("#ef8ec9")),
		wash: s.LightDark(s.RGBA(192, 48, 138, 0.11), s.RGBA(239, 142, 201, 0.17)),
	},
	"stream": {
		text: s.LightDark(s.Hex("#b26a00"), s.Hex("#eebd60")),
		wash: s.LightDark(s.RGBA(178, 106, 0, 0.12), s.RGBA(238, 189, 96, 0.16)),
	},
	"json": {
		text: s.LightDark(s.Hex("#0f7b6c"), s.Hex("#5fd0bf")),
		wash: s.LightDark(s.RGBA(15, 123, 108, 0.11), s.RGBA(95, 208, 191, 0.16)),
	},
	"unknown": {
		text: s.LightDark(s.Hex("#8a8a92"), s.Hex("#8a8a92")),
		wash: s.LightDark(s.RGBA(138, 138, 146, 0.10), s.RGBA(138, 138, 146, 0.14)),
	},
}

// typePill is the colored badge naming a Redis type. A fixed width keeps
// the key list's column aligned. The type binds, so the inspector's pill
// follows the inspected key instead of its first one.
func typePill(redisType func() string) ui.Element {
	hue := func() typeHue {
		if h, ok := typeHues[redisType()]; ok {
			return h
		}
		return typeHues["unknown"]
	}
	return ui.Box().Style(s.Of(
		s.Width(54), s.Height(17), s.Radius(999),
		s.Align(s.Center), s.Justify(s.Center),
		s.Background(func() s.Color { return hue().wash }),
	)).Children(func() {
		ui.Text(func() string {
			if _, ok := typeHues[redisType()]; ok {
				return redisType()
			}
			return "KEY"
		}).Style(s.Of(
			s.FontSize(9), s.FontWeight(s.Semibold),
			s.LetterSpacing(0.4),
			s.TextColor(func() s.Color { return hue().text }),
		))
	})
}

// emptyState is the type-led empty state: light large headline, one muted
// line, at most one action.
func emptyState(headline, sub string, action func()) {
	ui.Column().Style(s.Of(
		s.Width(s.Fill), s.Height(s.Fill),
		s.Align(s.Center), s.Justify(s.Center), s.Gap(10),
	)).Children(func() {
		ui.Text(headline).Style(s.Of(s.FontSize(22), s.FontWeight(s.Light), s.TextColor(appPalette.text)))
		if sub != "" {
			ui.Text(sub).Style(s.Of(s.FontSize(fontSmall), s.TextColor(appPalette.muted)))
		}
		if action != nil {
			ui.Box().Style(s.MarginTop(8)).Children(func() { action() })
		}
	})
}

// --- format helpers -------------------------------------------------------

func formatBytes(n int64) string {
	switch {
	case n < 0:
		return ""
	case n < 1024:
		return fmt.Sprintf("%d B", n)
	case n < 1<<20:
		return fmt.Sprintf("%.1f KB", float64(n)/1024)
	case n < 1<<30:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	default:
		return fmt.Sprintf("%.2f GB", float64(n)/(1<<30))
	}
}

func commaCount(n int64) string {
	return humanizeComma(n)
}

// humanizeComma renders an integer with thousands separators.
func humanizeComma(n int64) string {
	sign := ""
	if n < 0 {
		sign, n = "-", -n
	}
	digits := strconv.FormatInt(n, 10)
	var parts []string
	for len(digits) > 3 {
		parts = append([]string{digits[len(digits)-3:]}, parts...)
		digits = digits[:len(digits)-3]
	}
	parts = append([]string{digits}, parts...)
	return sign + strings.Join(parts, ",")
}

// modeHint is the tiny connection-mode marker at a row's right.
func modeHint(p store.Profile) {
	label := ""
	switch p.Mode {
	case "ssh":
		label = "ssh"
	case "tls":
		label = "tls"
	case "cluster":
		label = "cluster"
	case "sentinel":
		label = "sentinel"
	}
	if label == "" {
		return
	}
	ui.Box().Style(s.Of(
		s.Height(16), s.Padding(0, 6, 0, 6), s.Radius(999),
		s.Align(s.Center), s.Justify(s.Center),
		s.Background(appPalette.subtle),
	)).Children(func() {
		ui.Text(label).Style(s.Of(
			s.FontSize(9), s.FontWeight(s.Semibold),
			s.TextColor(appPalette.faint),
		))
	})
}

// segmented is the AppKit-style segmented control, adapted from
// mygo-music: segments of one width in a small track, the chosen one
// raised on a sliding capsule.
func segmented(selected *ui.Signal[int], labels []string, onChange func(int)) {
	const height, inset, radius = 24, 2, 6
	width := float32(0)
	for _, l := range labels {
		if w := ui.ShapeText(l, s.FontSize(fontSmall), 0).Width + 20; w > width {
			width = w
		}
	}
	parts := ui.SegmentedBase(selected)
	at := ui.NewSignal(float32(selected.Peek()))
	n := len(labels)
	segTrack := s.LightDark(s.RGBA(0, 0, 0, 0.06), s.RGBA(255, 255, 255, 0.08))
	segCapsule := s.LightDark(s.RGB(255, 255, 255), s.RGBA(255, 255, 255, 0.24))
	segDivider := s.LightDark(s.RGBA(0, 0, 0, 0.13), s.RGBA(255, 255, 255, 0.13))
	total := float32(n)*width + 2*inset
	parts.Group.Style(
		s.Width(total), s.Height(height), s.Padding(inset), s.Radius(radius), s.Background(segTrack),
	).Draw(func(p *ui.Painter, r ui.Rect) {
		pos := at.Get()
		divider := ui.Current().Theme().Resolve(segDivider)
		capsule := ui.Current().Theme().Resolve(segCapsule)
		for i := 1; i < n; i++ {
			if d := float32(i) - pos; d > -1 && d < 2 {
				continue
			}
			x := r.X + inset + float32(i)*width
			p.Fill(ui.Rect{X: x - 0.5, Y: r.Y + 6, W: 1, H: r.H - 12}, divider, 0)
		}
		pill := ui.Rect{X: r.X + inset + pos*width, Y: r.Y + inset, W: width, H: r.H - 2*inset}
		p.Fill(pill, capsule, radius-1)
	}).Children(func() {
		for _, l := range labels {
			parts.Segment().Style(
				s.Width(width), s.Height(height-2*inset),
				s.Align(s.Center), s.Justify(s.Center),
				s.Radius(radius-1),
				s.Pressed(s.Background(segDivider)),
				s.Checked(s.Background(s.Transparent)),
			).Children(func() {
				ui.Text(l).Style(s.Of(
					s.FontSize(fontSmall), s.TextColor(s.Palette.Text), s.SingleLine(true),
				))
			})
		}
	})
	ui.Watch(func() int { return selected.Get() }, func(i, _ int) { at.Set(float32(i)) })
	if onChange != nil {
		parts.Group.OnChange(func() { onChange(selected.Peek()) })
	}
}

// plural returns noun or its simple plural by count.
func plural(n int64, noun string) string {
	if n == 1 {
		return noun
	}
	if strings.HasSuffix(noun, "y") && len(noun) > 1 {
		if prev := noun[len(noun)-2]; !strings.ContainsRune("aeiou", rune(prev)) {
			return strings.TrimSuffix(noun, "y") + "ies"
		}
	}
	return noun + "s"
}
