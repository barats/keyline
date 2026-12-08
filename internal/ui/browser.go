package ui

import (
	"fmt"
	"strings"
	"time"

	"github.com/barats/keyline/internal/redisdb"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// dbOptions are the logical databases a standalone server offers
// (Tech_Design §5.6); the selector stays hidden for the single-keyspace
// modes arriving in 0.2.
var dbOptions = []string{"0", "1", "2", "3", "4", "5", "6", "7", "8", "9", "10", "11", "12", "13", "14", "15"}

// browserView is the selected profile's key browser: a filter with the db
// selector over a virtualized list fed by the scanner (Tech_Design §5, §8).
func browserView(st *State) {
	var filterField ui.Element

	ui.Column().Style(s.Of(s.Width(s.Fill), s.Height(s.Fill))).Children(func() {
		// Header: identity and the way out.
		ui.Row().Style(s.Of(s.Width(s.Fill), s.Align(s.Center), s.Gap(8), s.Padding(10, 12))).Children(func() {
			ui.Box().Style(s.Of(
				s.Width(9), s.Height(9), s.Radius(5),
				s.Background(func() s.Color { return dotColor(st, st.selectedID.Get()) }),
			))
			ui.Text(profileName(st)).Style(s.Of(s.FontWeight(s.Bold), s.Grow(1), s.NoWrap(true)))
			ui.Button("Disconnect").OnClick(st.DisconnectSelected)
		})

		// Toolbar: filter, db selector, scan indicator.
		ui.Row().Style(s.Of(s.Width(s.Fill), s.Align(s.Center), s.Gap(8), s.PaddingX(12))).Children(func() {
			ui.Icon(iconSearch).Style(s.Of(s.Width(15), s.Height(15), s.TextColor(s.Palette.TextMuted)))
			ui.TextInput(st.browserFilter).
				Placeholder("Filter keys").
				Ref(&filterField).
				Style(s.Of(s.Grow(1), s.MaxWidth(360)))
			ui.Select(st.browserDB, dbOptions).
				Label("Database").
				Disabled(func() bool { return st.browserRebind.Get() })
			ui.Spacer().Style(s.Grow(1))
			ui.Show(func() bool { return st.browserScanning.Get() }, func() {
				ui.Row().Style(s.Of(s.Align(s.Center), s.Gap(6))).Children(func() {
					ui.Spinner()
					ui.Text("Scanning").Style(s.Of(s.FontSize(11), s.TextColor(s.Palette.TextMuted)))
				})
			})
		})
		// ⌘K focuses the filter (Tech_Design §9); the binding lives as
		// long as the browser does. ⌘⌫ deletes the open or selected key
		// behind a confirm.
		ui.Shortcut(ui.Cmd, ui.KeyK, func() { filterField.Focus() })
		ui.Shortcut(ui.Cmd, ui.KeyBackspace, func() { confirmDeleteKey(st) })
		// Typing debounces into the scanner (Tech_Design §5.1).
		ui.Watch(st.browserFilter.Get, func(filter, _ string) { st.SetBrowserFilter(filter) })
		// The selector writes the signal on a user choice; programmatic
		// writes always match the session's db, so they pass through.
		ui.Watch(st.browserDB.Get, func(db, _ string) {
			if st.currentDB() != db {
				st.SetBrowserDB(db)
			}
		})

		ui.Show(func() bool { return st.browserErr.Get() != "" }, func() {
			ui.Text(st.browserErr).
				Style(s.Of(s.TextColor(s.Palette.Danger), s.FontSize(12), s.PaddingX(12)))
		})

		ui.Show(func() bool { return st.browserCapped.Get() }, func() {
			ui.Row().Style(s.Of(
				s.Width(s.Fill), s.Align(s.Center), s.Gap(8),
				s.MarginX(12), s.Padding(8, 10), s.Radius(6),
				s.Background(s.Palette.Surface),
			)).Children(func() {
				ui.Text(capBannerText(st)).
					Style(s.Of(s.FontSize(12), s.TextColor(s.Palette.Warning), s.Grow(1), s.NoWrap(true)))
			})
		})

		ui.Show(func() bool {
			return len(st.browserRows.Get()) == 0 && !st.browserScanning.Get()
		}, func() { browserEmpty(st) }, func() { browserList(st) })
	})
}

// browserList is the virtualized key list with row-mount prefetch and
// cursor-preserving load-more.
func browserList(st *State) {
	ui.List(st.browserRows,
		func(r redisdb.KeyRow) string { return r.Name },
		func(r redisdb.KeyRow, row ui.ListRow) {
			// A row's mount means it entered the view: the trigger the
			// prefetch follows (ADR 0004). The scanner widens it to a
			// viewport block and skips filled rows, keeping the
			// pipelines to a handful per screenful.
			st.BrowserPrefetch(row.Index(), row.Index()+1)
			browserRow(st, r)
		}).
		RowHeight(26).
		Select(st.browserSelected).
		RowLabel(func(r redisdb.KeyRow) string { return r.Name }).
		NearEnd(20).
		EndReached(func(int) { st.BrowserLoadMore() }).
		OnActivate(func(r redisdb.KeyRow) { st.OpenKeyRow(r) }).
		Style(s.Of(s.Width(s.Fill), s.Grow(1)))
}

// browserRow lays one key row out: type glyph, name, TTL.
func browserRow(st *State, r redisdb.KeyRow) {
	ui.Row().Style(s.Of(
		s.Width(s.Fill), s.Height(s.Fill),
		s.Align(s.Center), s.Gap(8), s.PaddingX(12),
	)).Children(func() {
		muted := r.Type == ""
		ui.Icon(typeGlyph(r.Type)).Style(s.Of(
			s.Width(14), s.Height(14),
			s.TextColor(func() s.Color {
				if muted {
					return s.Palette.TextMuted
				}
				return s.Palette.Text
			}),
		))
		ui.Text(r.Name).Style(s.Of(s.NoWrap(true), s.Grow(1)))
		ui.Text(formatTTL(r)).Style(s.Of(
			s.FontSize(11), s.NoWrap(true),
			s.TextColor(s.Palette.TextMuted),
		))
	})
}

// browserEmpty is the no-rows state: an empty keyspace points at the db
// index, a filter with no matches says so (Tech_Design §8).
func browserEmpty(st *State) {
	filtered := st.browserFilter.Get() != ""
	centered := s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(8))
	ui.Column().Style(centered).Children(func() {
		if filtered {
			ui.Textf("No keys match %q", st.browserFilter.Get()).
				Style(s.FontWeight(s.Bold))
			ui.Text("Wildcard filters accept * ? and [ranges]; anything else matches as a substring.").
				Style(s.Of(s.FontSize(12), s.TextColor(s.Palette.TextMuted)))
			return
		}
		ui.Text(func() string {
			return "Database " + st.browserDB.Get() + " is empty"
		}).Style(s.FontWeight(s.Bold))
		ui.Text("Keys stored under another database index do not show here — pick the index above.").
			Style(s.Of(s.FontSize(12), s.TextColor(s.Palette.TextMuted)))
	})
}

// capBannerText explains the loaded-window cap (ADR 0004).
func capBannerText(st *State) string {
	return fmt.Sprintf("Loaded the first %s keys — the rest of this keyspace stays behind the cursor. Refine the filter to narrow the scan.",
		commaCount(st.settings.LoadedWindowCap))
}

// formatTTL renders the prefetched TTL; unknown stays blank.
func formatTTL(r redisdb.KeyRow) string {
	switch {
	case !r.TTLKnown:
		return ""
	case r.NoExpiry:
		return "∞"
	case r.TTL <= 0:
		// PTTL -2: the key vanished between the scan and the prefetch.
		return "gone"
	case r.TTL < time.Minute:
		return fmt.Sprintf("%ds", int(r.TTL.Seconds()))
	case r.TTL < time.Hour:
		return fmt.Sprintf("%dm", int(r.TTL.Minutes()))
	case r.TTL < 24*time.Hour:
		return fmt.Sprintf("%dh", int(r.TTL.Hours()))
	default:
		return fmt.Sprintf("%dd", int(r.TTL.Hours()/24))
	}
}

// commaCount renders a row count with thousands separators.
func commaCount(n int) string {
	digits := fmt.Sprintf("%d", n)
	var parts []string
	for len(digits) > 3 {
		parts = append([]string{digits[len(digits)-3:]}, parts...)
		digits = digits[:len(digits)-3]
	}
	parts = append([]string{digits}, parts...)
	return strings.Join(parts, ",")
}

func profileName(st *State) string {
	if p, ok := st.profile(st.selectedID.Get()); ok {
		return p.Name
	}
	return ""
}
