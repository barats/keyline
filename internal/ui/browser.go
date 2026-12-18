package ui

// v0.2 browser: sortable List table with multi-select bulk actions, and
// the Folders drill-down mode (Tech_Design §5).

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/barats/keyline/internal/redisdb"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// SetBrowserView switches between the flat List table and Folders.
func (s *State) SetBrowserView(view string) {
	if view != "list" && view != "folders" {
		return
	}
	if s.browserView.Get() == view {
		return
	}
	s.browserView.Set(view)
	s.browserSel.Clear()
}

// ToggleBrowserSort sorts the loaded rows by col, reversing on a second
// click. Sorting is local to the loaded window; the scan cursor stays
// authoritative for pagination.
func (s *State) ToggleBrowserSort(col string) {
	cur := s.browserSort.Get()
	if cur.Column == col {
		s.browserSort.Set(ui.SortOrder{Column: col, Descending: !cur.Descending})
		return
	}
	s.browserSort.Set(ui.SortOrder{Column: col})
}

// ClearBrowserSelection empties the multi-selection.
func (s *State) ClearBrowserSelection() { s.browserSel.Clear() }

// sortedKeyRows returns rows sorted by the given order; an empty column
// keeps the scan order.
func sortedKeyRows(rows []redisdb.KeyRow, order ui.SortOrder) []redisdb.KeyRow {
	if order.Column == "" {
		return rows
	}
	out := append([]redisdb.KeyRow(nil), rows...)
	sort.SliceStable(out, func(i, j int) bool {
		c := compareKeyRows(out[i], out[j], order.Column)
		if order.Descending {
			return c > 0
		}
		return c < 0
	})
	return out
}

func compareKeyRows(a, b redisdb.KeyRow, col string) int {
	switch col {
	case "key":
		return strings.Compare(a.Name, b.Name)
	case "type":
		return strings.Compare(a.Type, b.Type)
	case "ttl":
		return cmpInt64(ttlRank(a), ttlRank(b))
	case "size":
		return cmpInt64(sizeRank(a), sizeRank(b))
	}
	return 0
}

func cmpInt64(a, b int64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

func ttlRank(k redisdb.KeyRow) int64 {
	if !k.TTLKnown {
		return 1<<62 - 1
	}
	if k.NoExpiry {
		return 1 << 62
	}
	return int64(k.TTL)
}

func sizeRank(k redisdb.KeyRow) int64 {
	if !k.SizeKnown {
		return -1
	}
	return k.Size
}

// --- Folders mode ----------------------------------------------------------

// folderEntry is one row of the Folders view: a prefix group or a leaf
// key at the current scope.
type folderEntry struct {
	id     string
	folder bool
	label  string
	scope  string
	key    redisdb.KeyRow
	count  int
}

// folderEntries groups the rows in the current scope by their next
// colon-separated segment; keys without a further colon are leaves.
func folderEntries(st *State, t *TabMemory) []folderEntry {
	scope := t.Scope()
	rows := scopedRows(st, t)
	counts := map[string]int{}
	var leaves []redisdb.KeyRow
	for _, k := range rows {
		rest := strings.TrimPrefix(k.Name, scope)
		if i := strings.IndexByte(rest, ':'); i > 0 {
			counts[scope+rest[:i+1]]++
		} else {
			leaves = append(leaves, k)
		}
	}
	scopes := make([]string, 0, len(counts))
	for sc := range counts {
		scopes = append(scopes, sc)
	}
	sort.Strings(scopes)
	out := make([]folderEntry, 0, len(scopes)+len(leaves))
	for _, sc := range scopes {
		seg := strings.TrimSuffix(strings.TrimPrefix(sc, scope), ":")
		out = append(out, folderEntry{
			id: "folder:" + sc, folder: true, label: seg, scope: sc, count: counts[sc],
		})
	}
	sort.SliceStable(leaves, func(i, j int) bool { return leaves[i].Name < leaves[j].Name })
	for _, k := range leaves {
		out = append(out, folderEntry{
			id: "key:" + k.Name, label: strings.TrimPrefix(k.Name, scope), scope: scope, key: k,
		})
	}
	return out
}

// folderBrowser renders the Folders mode: breadcrumb, folder groups and
// leaf keys at the current scope.
func folderBrowser(st *State, t *TabMemory) {
	entries := ui.NewMemoFunc(func() []folderEntry { return folderEntries(st, t) },
		func(a, b []folderEntry) bool { return false })
	ui.Column().Style(s.Of(s.Width(s.Fill), s.Grow(1), s.MinHeight(0))).Children(func() {
		ui.Show(func() bool { return t.Scope() != "" }, func() { breadcrumb(st, t) })
		ui.Show(func() bool { return len(entries.Get()) == 0 && !st.browserScanning.Get() }, func() {
			if st.browserFilter.Get() != "" || t.Scope() != "" {
				emptyState(
					"No keys match",
					"Wildcard filters accept * ? and [ranges]; anything else matches as a substring.",
					nil,
				)
				return
			}
			emptyState(
				"Nothing in DB "+st.browserDB.Get(),
				"This database has no keys. Switch the index in the sidebar, or create one with New key.",
				nil,
			)
		}, func() {
			ui.List(entries,
				func(e folderEntry) string { return e.id },
				func(e folderEntry, _ ui.ListRow) {
					if e.folder {
						folderRowView(st, t, e)
					} else {
						folderKeyRow(st, t, e)
					}
				},
			).RowHeight(rowHeight).
				RowLabel(func(e folderEntry) string { return e.label }).
				Style(s.Of(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)))
		})
	})
}

func folderRowView(st *State, t *TabMemory, e folderEntry) {
	row := ui.Row().Style(s.Of(
		s.Width(s.Fill), s.Height(s.Fill),
		s.PaddingStart(12), s.PaddingEnd(12),
		s.Align(s.Center), s.Gap(8),
		s.Hover(s.Background(appPalette.hover)),
		hoverFade,
	))
	row.OnClick(func() { st.setTabScope(t.ProfileID, e.scope) })
	row.Children(func() {
		ui.Text("▸").Style(s.Of(
			s.FontSize(fontSmall), s.TextColor(appPalette.faint),
		))
		ui.Text(e.label).Style(s.Of(
			s.Font("monospace"), s.FontSize(fontMono), s.Grow(1), s.MinWidth(0),
			s.NoWrap(true), s.TextColor(appPalette.text),
		))
		ui.Text(commaCount(int64(e.count))).Style(s.Of(
			s.Font("monospace"), s.FontSize(fontFine), s.TextColor(appPalette.faint),
		))
	})
}

func folderKeyRow(st *State, t *TabMemory, e folderEntry) {
	row := ui.Row().Style(s.Of(
		s.Width(s.Fill), s.Height(s.Fill),
		s.PaddingStart(12), s.PaddingEnd(12),
		s.Align(s.Center), s.Gap(8),
		s.Hover(s.Background(appPalette.hover)),
		hoverFade,
	))
	row.Children(func() {
		typePill(func() string { return e.key.Type })
		ui.Text(e.label).Style(s.Of(
			s.Font("monospace"), s.FontSize(fontMono), s.Grow(1), s.MinWidth(0),
			s.NoWrap(true), s.TextColor(appPalette.text),
		))
		ui.Text(formatTTLRow(e.key)).Style(s.Of(
			s.Font("monospace"), s.FontSize(fontFine),
			s.TextColor(appPalette.faint), s.NoWrap(true), s.Width(44),
		))
		ui.Text(formatSizeRow(e.key)).Style(s.Of(
			s.Font("monospace"), s.FontSize(fontFine),
			s.TextColor(appPalette.faint), s.NoWrap(true),
			s.TextAlign(s.End), s.Width(64),
		))
	})
}

// breadcrumb shows the current folder scope; each segment jumps back to
// its prefix and "All keys" clears the scope.
func breadcrumb(st *State, t *TabMemory) {
	ui.Row().Style(s.Of(
		s.Width(s.Fill), s.Height(28),
		s.Padding(0, 12, 0, 12), s.Align(s.Center), s.Gap(2),
	)).Children(func() {
		crumbButton("All keys", func() { st.setTabScope(t.ProfileID, "") })
		scope := t.Scope()
		prefix := ""
		for _, seg := range strings.Split(strings.TrimSuffix(scope, ":"), ":") {
			if seg == "" {
				continue
			}
			prefix += seg + ":"
			p := prefix
			ui.Text("/").Style(s.Of(s.FontSize(fontFine), s.TextColor(appPalette.faint)))
			crumbButton(seg, func() { st.setTabScope(t.ProfileID, p) })
		}
	})
}

func crumbButton(label string, onClick func()) {
	b := ui.ButtonBase().Style(
		s.Height(20), s.Padding(0, 6, 0, 6), s.Radius(4),
		s.Align(s.Center), s.Justify(s.Center),
		s.Hover(s.Background(appPalette.hover)),
	).Label(label)
	b.Children(func() {
		ui.Text(label).Style(s.Of(
			s.Font("monospace"), s.FontSize(fontFine), s.TextColor(appPalette.muted),
		))
	})
	b.OnClick(onClick)
}

// --- List table header -----------------------------------------------------

// browserHeader is the clickable Type / Key / TTL / Size header over the
// List table; the active column shows a sort arrow.
func browserHeader(st *State) {
	ui.Row().Style(s.Of(
		s.Width(s.Fill), s.Height(26),
		s.PaddingStart(12), s.PaddingEnd(12), s.Gap(8), s.Align(s.Center),
	)).Children(func() {
		sortHeader(st, "type", "Type", 54, false)
		sortHeader(st, "key", "Key", 0, false)
		sortHeader(st, "ttl", "TTL", 44, true)
		sortHeader(st, "size", "Size", 64, true)
	})
}

func sortHeader(st *State, col, label string, width float32, right bool) {
	attrs := []s.Attr{
		s.Height(20), s.Radius(4), s.Padding(0, 4, 0, 4),
		s.Align(s.Center), s.Gap(3),
		s.Hover(s.Background(appPalette.hover)),
	}
	if width > 0 {
		attrs = append(attrs, s.Width(width))
	} else {
		attrs = append(attrs, s.Grow(1), s.MinWidth(0))
	}
	if right {
		attrs = append(attrs, s.Justify(s.End))
	}
	b := ui.ButtonBase().Style(attrs...).Label("Sort by " + label)
	b.Children(func() {
		active := st.browserSort.Get().Column == col
		ui.Text(label).Style(s.Of(
			s.FontSize(fontFine), s.FontWeight(s.Semibold),
			s.TextColor(func() s.Color {
				if active {
					return appPalette.accent
				}
				return appPalette.faint
			}),
		))
		if active {
			arrow := "▲"
			if st.browserSort.Get().Descending {
				arrow = "▼"
			}
			ui.Text(arrow).Style(s.Of(
				s.FontSize(8), s.TextColor(appPalette.accent),
			))
		}
	})
	b.OnClick(func() { st.ToggleBrowserSort(col) })
}

// bulkBar replaces the toolbar's right side while more than one row is
// selected (Tech_Design §5).
func bulkBar(st *State) {
	ui.Row().Style(s.Of(s.Align(s.Center), s.Gap(4))).Children(func() {
		ui.Text(func() string { return strconv.Itoa(st.browserSel.Len()) + " selected" }).Style(s.Of(
			s.Font("monospace"), s.FontSize(fontSmall), s.TextColor(appPalette.muted),
		))
		quietButton("Set TTL", st.OpenBulkTTL)
		quietButton("Export", st.ExportSelected)
		quietButton("Copy names", st.CopySelectedNames)
		quietDanger("Delete", st.AskBulkDelete)
		quietButton("Clear", st.ClearBrowserSelection)
	})
}

// --- bulk actions ----------------------------------------------------------

func (s *State) selectedKeys() []string {
	keys := s.browserSel.PeekKeys()
	sort.Strings(keys)
	return keys
}

// CopySelectedNames copies the selected key names, one per line.
func (s *State) CopySelectedNames() {
	keys := s.selectedKeys()
	if len(keys) == 0 || s.ctx == nil {
		return
	}
	s.ctx.Clipboard().SetText(strings.Join(keys, "\n"))
	s.ctx.Toast(fmt.Sprintf("Copied %d key names", len(keys)))
}

// AskBulkDelete confirms deleting the multi-selection (count, not typed).
func (s *State) AskBulkDelete() {
	keys := s.selectedKeys()
	if len(keys) == 0 {
		return
	}
	n := int64(len(keys))
	s.AskConfirm(confirmRequest{
		Title:       "Delete keys?",
		Message:     fmt.Sprintf("Delete %s %s?", commaCount(n), plural(n, "key")),
		Detail:      "UNLINK removes the selected keys from the server. This cannot be undone.",
		Action:      "Delete",
		Destructive: true,
	}, func() {
		s.deleteKeys(keys)
	}, nil)
}

func (s *State) deleteKeys(keys []string) {
	sess := s.inspectorSession()
	if sess == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(sess.Context(), 30*time.Second)
		defer cancel()
		n, err := sess.DeleteKeys(ctx, keys)
		s.Post(func() {
			if err != nil {
				s.logf("bulk delete failed: %v", err)
			}
			s.browserSel.Clear()
			s.BrowserRefresh()
			msg := fmt.Sprintf("Deleted %d %s", n, plural(int64(n), "key"))
			if err != nil {
				msg += " — " + err.Error()
			}
			if s.ctx != nil {
				s.ctx.Toast(msg)
			}
		})
	}()
}

// OpenBulkTTL opens the bulk TTL dialog for the multi-selection.
func (s *State) OpenBulkTTL() {
	if s.browserSel.PeekLen() == 0 {
		return
	}
	s.bulkTTLDraft.Set("")
	s.bulkTTLErr.Set("")
	s.bulkTTLOpen.Set(true)
}

// CancelBulkTTL closes the bulk TTL dialog.
func (s *State) CancelBulkTTL() {
	s.bulkTTLOpen.Set(false)
	s.bulkTTLErr.Set("")
}

// ConfirmBulkTTL applies the dialog's duration to the selection.
func (s *State) ConfirmBulkTTL() {
	ttl, err := parseTTLInput(s.bulkTTLDraft.Get())
	if err != nil {
		s.bulkTTLErr.Set(err.Error())
		return
	}
	s.applyBulkTTL(ttl, false)
}

// ConfirmBulkClearTTL clears the TTL on the selection (PERSIST).
func (s *State) ConfirmBulkClearTTL() { s.applyBulkTTL(0, true) }

func (s *State) applyBulkTTL(ttl time.Duration, clear bool) {
	keys := s.selectedKeys()
	sess := s.inspectorSession()
	if len(keys) == 0 || sess == nil {
		return
	}
	s.bulkTTLErr.Set("")
	go func() {
		ctx, cancel := context.WithTimeout(sess.Context(), 30*time.Second)
		defer cancel()
		var n int
		var err error
		if clear {
			n, err = sess.PersistKeys(ctx, keys)
		} else {
			n, err = sess.ExpireKeys(ctx, keys, ttl)
		}
		s.Post(func() {
			if err != nil {
				s.logf("bulk TTL failed: %v", err)
			}
			s.bulkTTLOpen.Set(false)
			s.browserSel.Clear()
			s.BrowserRefresh()
			msg := fmt.Sprintf("Updated TTL on %d %s", n, plural(int64(n), "key"))
			if err != nil {
				msg += " — " + err.Error()
			}
			if s.ctx != nil {
				s.ctx.Toast(msg)
			}
		})
	}()
}

// bulkTTLPanel is the small modal for setting or clearing the TTL on the
// multi-selection.
func bulkTTLPanel(st *State) {
	ui.Show(func() bool { return st.bulkTTLOpen.Get() }, func() {
		ui.Box().Style(s.Of(
			s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0),
			s.Align(s.Center), s.Justify(s.Center),
			s.Background(appPalette.cardShade),
		)).Children(func() {
			ui.Column().Style(s.Of(
				s.Width(380),
				s.Background(appPalette.bg),
				s.Radius(radiusSheet),
				s.Shadow(s.BoxShadow{Y: 8, Blur: 40, Color: appPalette.cardShade}),
				s.Padding(18), s.Gap(12),
			)).Children(func() {
				ui.Row().Style(s.Of(s.Width(s.Fill), s.Align(s.Center), s.Gap(8))).Children(func() {
					ui.Text(func() string {
						return fmt.Sprintf("Set TTL on %d %s", st.browserSel.Len(), plural(int64(st.browserSel.Len()), "key"))
					}).Style(s.Of(s.FontSize(15), s.FontWeight(s.Semibold), s.Grow(1)))
					iconButton(iconX, 13, "Close TTL dialog", st.CancelBulkTTL)
				})
				ui.Field("TTL", func() {
					ui.TextInput(st.bulkTTLDraft).Placeholder("300, 90s, 5m, 2d").
						OnSubmit(st.ConfirmBulkTTL).Style(s.Height(28))
				}).Description("Applies to every selected key; Clear expiry runs PERSIST.")
				ui.Show(func() bool { return st.bulkTTLErr.Get() != "" }, func() {
					ui.Text(st.bulkTTLErr).Style(s.Of(
						s.FontSize(fontSmall), s.TextColor(dangerColor),
					))
				})
				ui.Row().Style(s.Of(s.Width(s.Fill), s.Align(s.Center), s.Gap(8))).Children(func() {
					quietButton("Clear expiry", st.ConfirmBulkClearTTL)
					ui.Spacer().Style(s.Grow(1))
					quietButton("Cancel", st.CancelBulkTTL)
					primaryButton("Set TTL", st.ConfirmBulkTTL)
				})
			})
		})
	})
}
