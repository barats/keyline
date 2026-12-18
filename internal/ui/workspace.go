package ui

import (
	"strings"

	"github.com/barats/keyline/internal/redisdb"
	"github.com/barats/keyline/internal/store"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// workspace is one open tab's main area: tab strip, context header,
// toolbar, key browser beside the inspector, bottom strip, console
// drawer. It is remounted per active tab (DynamicOn in root.go), so the
// shared browser signals it binds belong to that tab's scanner.
func workspace(st *State, t *TabMemory) {
	ui.Column().Style(s.Of(s.Width(s.Fill), s.Grow(1), s.MinHeight(0))).Children(func() {
		tabStrip(st)
		hairline(false)
		contextHeader(st, t)
		ui.Show(func() bool { return st.ConnState(t.ProfileID).Status == redisdb.StatusError }, func() {
			ui.Text(func() string {
				cs := st.ConnState(t.ProfileID)
				if cs.Message != "" {
					return cs.Message
				}
				if p, ok := st.profile(t.ProfileID); ok {
					return p.LastError
				}
				return "Connection failed."
			}).Style(s.Of(
				s.Width(s.Fill), s.Padding(6, 14, 6, 14),
				s.FontSize(fontSmall), s.TextColor(dangerColor),
			))
		})
		hairline(false)
		toolbar(st, t)
		browserArea(st, t)
		consoleDrawer(st)
		bottomStrip(st, t)
	})
}

// tabStrip holds one tab per open connection (round 4): dot, name,
// close; a ＋ opens the connection editor; the leftmost button collapses
// the sidebar. Its empty areas drag the window (hidden title bar);
// tabs and buttons keep their own presses. With the sidebar collapsed
// the leading edge reserves the system window controls' room, which
// would otherwise sit on the toggle button. The tabs are a horizontal
// Dynamic row — ui.List would stack them vertically and clip every tab
// after the first.
func tabStrip(st *State) {
	tb := ui.Current().TitleBar()
	ui.Row().Style(s.Of(
		s.Width(s.Fill), s.Height(stripH),
		s.PaddingStart(func() float32 {
			if st.sidebarCollapsed.Get() {
				return maxF(tb.Peek().Left+10, 12)
			}
			return 8
		}),
		s.PaddingEnd(8), s.Align(s.Center), s.Gap(4),
	)).DragWindow().Children(func() {
		iconButton(iconRows, 13, "Toggle sidebar", func() {
			st.sidebarCollapsed.Set(!st.sidebarCollapsed.Get())
		})
		ui.Row().Style(s.Of(s.Grow(1), s.MinWidth(0), s.Height(stripH), s.Align(s.Center))).Children(func() {
			ui.Dynamic(func() {
				for _, t := range st.uiTabs.Get() {
					tabView(st, t)
				}
			})
		})
		iconButton(iconPlus, 13, "New connection", st.NewConnection)
	})
}

// tabView is one connection tab.
func tabView(st *State, t *TabMemory) {
	p, ok := st.profile(t.ProfileID)
	name := t.ProfileID
	if ok {
		name = p.Name
	}
	active := ui.NewMemo(func() bool { return st.activeTabID.Get() == t.ProfileID })
	tab := ui.Row().Style(s.Of(
		s.Height(28), s.MaxWidth(220), s.Padding(0, 8, 0, 8),
		s.Align(s.Center), s.Gap(7),
		s.Shrink(1), s.MinWidth(0),
		s.Radius(radiusCtl),
		s.Background(func() s.Color {
			if active.Get() {
				return appPalette.subtle
			}
			return s.Transparent
		}),
		s.Hover(s.Background(appPalette.hover)),
		hoverFade,
	))
	tab.OnClick(func() { st.OpenTab(t.ProfileID) })
	tab.Children(func() {
		statusDot(func() s.Color { return connDotColor(st, t.ProfileID) })
		ui.Text(name).Style(s.Of(
			s.FontSize(fontSmall), s.FontWeight(s.Medium),
			s.NoWrap(true),
			s.TextColor(func() s.Color {
				if active.Get() {
					return appPalette.text
				}
				return appPalette.muted
			}),
		))
		closeBtn := ui.ButtonBase().Style(s.Of(
			s.Width(16), s.Height(16), s.Radius(4),
			s.Align(s.Center), s.Justify(s.Center),
			s.TextColor(appPalette.faint),
			s.Background(s.Transparent),
			s.Hover(s.Background(appPalette.press)),
		)).Label("Close " + name)
		closeBtn.Children(func() {
			ui.Icon(iconX).Style(s.Of(s.Width(10), s.Height(10)))
		})
		closeBtn.OnClick(func() { st.CloseTab(t.ProfileID) })
	})
}

// contextHeader answers "where am I and what's the server doing":
// connection name, keys + memory chips, disconnect. Its empty areas
// drag the window (hidden title bar); Disconnect keeps its press.
func contextHeader(st *State, t *TabMemory) {
	ui.Row().Style(s.Of(
		s.Width(s.Fill), s.Height(headerHeight),
		s.Padding(0, 12, 0, 12), s.Align(s.Center), s.Gap(10),
	)).DragWindow().Children(func() {
		statusDot(func() s.Color { return connDotColor(st, t.ProfileID) })
		ui.Text(func() string {
			if p, ok := st.profile(t.ProfileID); ok {
				return p.Name
			}
			return t.ProfileID
		}).Style(s.Of(
			s.FontSize(fontUI), s.FontWeight(s.Semibold), s.NoWrap(true),
		))
		ui.Spacer().Style(s.Grow(1))
		chip(
			func() string { return "keys" },
			func() string { return commaCount(int64(len(scopedRows(st, t)))) },
		)
		chip(
			func() string { return "memory" },
			func() string {
				if b := st.MemoryOf(t.ProfileID); b >= 0 {
					return formatBytes(b)
				}
				return "—"
			},
		)
		replicaChip(st, t.ProfileID)
		quietButton("Tools", st.OpenTools)
		quietButton("Close", st.CloseActiveTab)
	})
}

// toolbar holds the filter, the folder-scope chip, create-key and
// refresh. ⌘K focuses the filter; ⌘⌫ deletes the selected key behind a
// confirm (Tech_Design §9).
func toolbar(st *State, t *TabMemory) {
	var filterField ui.Element
	ui.Row().Style(s.Of(
		s.Width(s.Fill), s.Height(36),
		s.Padding(0, 12, 0, 12), s.Align(s.Center), s.Gap(8),
	)).Children(func() {
		fieldBox(func() {
			ui.Icon(iconSearch).Style(s.Of(
				s.Width(13), s.Height(13), s.TextColor(appPalette.faint),
			))
			ui.TextInput(st.browserFilter).Placeholder("Filter keys").
				Ref(&filterField).
				Style(s.Of(
					s.Grow(1), s.Height(26), s.MinHeight(26), s.MinWidth(40),
					s.Background(s.Transparent), s.BorderWidth(0), s.Radius(0),
					s.FontSize(fontUI),
				))
		})
		ui.Shortcut(ui.Cmd, ui.KeyK, func() { filterField.Focus() })
		ui.Watch(st.browserFilter.Get, func(f, _ string) {
			st.SetBrowserFilter(f)
			st.RememberFilter(f)
		})
		viewIdx := ui.NewSignal(0)
		if st.browserView.Peek() == "folders" {
			viewIdx.Set(1)
		}
		ui.Watch(st.browserView.Get, func(v, _ string) {
			if v == "folders" {
				viewIdx.Set(1)
			} else {
				viewIdx.Set(0)
			}
		})
		ui.Box().Children(func() {
			segmented(viewIdx, []string{"List", "Folders"}, func(i int) {
				if i == 0 {
					st.SetBrowserView("list")
				} else {
					st.SetBrowserView("folders")
				}
			})
		})
		ui.Show(func() bool { return st.browserSort.Get().Column != "" }, func() {
			ui.Text("sorted within loaded keys").Style(s.Of(
				s.FontSize(fontFine), s.TextColor(appPalette.faint), s.NoWrap(true),
			))
		})
		ui.Show(func() bool { return t.Scope() != "" }, func() {
			scopeChip(st, t)
		})
		ui.Show(func() bool { return st.browserSel.Len() > 1 }, func() {
			bulkBar(st)
		}, func() {
			quietButton("New key", st.OpenCreateKey)
			iconButton(iconRefresh, 13, "Refresh scan", st.BrowserRefresh)
		})
	})
}

// scopeChip shows the folder prefix the workbench is scoped to, with a
// clear button.
func scopeChip(st *State, t *TabMemory) {
	ui.Row().Style(s.Of(
		s.Height(24), s.Gap(4), s.Padding(0, 4, 0, 10),
		s.Align(s.Center), s.Radius(999),
		s.Background(appPalette.accent.Alpha(0.1)),
	)).Children(func() {
		ui.Text(func() string { return t.Scope() }).Style(s.Of(
			s.Font("monospace"), s.FontSize(fontFine),
			s.TextColor(appPalette.accent),
		))
		clearBtn := ui.ButtonBase().Style(s.Of(
			s.Width(16), s.Height(16), s.Radius(999),
			s.Align(s.Center), s.Justify(s.Center),
			s.TextColor(appPalette.accent),
			s.Background(s.Transparent),
			s.Hover(s.Background(appPalette.accent.Alpha(0.15))),
		)).Label("Clear folder scope")
		clearBtn.Children(func() {
			ui.Icon(iconX).Style(s.Of(s.Width(9), s.Height(9)))
		})
		clearBtn.OnClick(func() { st.setTabScope(t.ProfileID, "") })
	})
}

// scopedRows applies the tab's folder prefix to the shared browser rows.
func scopedRows(st *State, t *TabMemory) []redisdb.KeyRow {
	rows := st.browserRows.Get()
	scope := t.Scope()
	if scope == "" {
		return rows
	}
	out := make([]redisdb.KeyRow, 0, len(rows)/8)
	for _, k := range rows {
		if strings.HasPrefix(k.Name, scope) {
			out = append(out, k)
		}
	}
	return out
}

// browserArea is the full-height browser alone, or beside the
// full-height inspector in a split. The split measures the inspector
// pane (Second) so its remembered width in settings stays stable as the
// window grows; the split's limits clamp it when the window narrows.
func browserArea(st *State, t *TabMemory) {
	ui.Watch(st.inspectorWidth.Get, func(w, _ float32) {
		if w <= 0 {
			return
		}
		st.SaveLayoutSetting(func(set *store.Settings) { set.InspectorWidth = int(w) })
	})
	open := func() bool { return st.inspectorKey.Get() != "" || st.inspectorCreate.Get() }
	ui.Show(open, func() {
		ui.Split(st.inspectorWidth,
			func() { keyBrowser(st, t) },
			func() { inspectorPane(st) },
		).Second().
			Limits(ui.SplitLimits{FirstMin: 320, SecondMin: 280, SecondMax: 760}).
			Style(s.Of(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)))
	}, func() { keyBrowser(st, t) })
}

// keyBrowser is the browser area: the sortable List table (v0.2) or the
// Folders drill-down, with the scan-state banner and empty states shared.
func keyBrowser(st *State, t *TabMemory) {
	ui.Column().Style(s.Of(s.Width(s.Fill), s.Grow(1), s.MinHeight(0))).Children(func() {
		ui.Show(func() bool { return st.browserErr.Get() != "" }, func() {
			ui.Text(st.browserErr).
				Style(s.Of(s.TextColor(dangerColor), s.FontSize(fontSmall), s.PaddingX(12)))
		})
		ui.Show(func() bool { return st.browserCapped.Get() }, func() {
			ui.Row().Style(s.Of(
				s.Width(s.Fill), s.Align(s.Center), s.Gap(8),
				s.MarginX(12), s.Padding(8, 10), s.Radius(radiusCtl),
				s.Background(appPalette.subtle),
			)).Children(func() {
				ui.Text(capBannerText(st)).
					Style(s.Of(s.FontSize(fontFine), s.TextColor(appPalette.muted), s.Grow(1), s.NoWrap(true)))
			})
		})
		ui.Show(func() bool { return st.browserView.Get() == "folders" }, func() {
			folderBrowser(st, t)
		}, func() {
			ui.Show(func() bool { return len(scopedRows(st, t)) == 0 && !st.browserScanning.Get() }, func() {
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
				ui.Column().Style(s.Of(s.Width(s.Fill), s.Grow(1), s.MinHeight(0))).Children(func() {
					browserHeader(st)
					flatList(st, t)
				})
			})
		})
	})
}

// flatList is the workbench table with row-mount prefetch (ADR 0004) and
// multi-select (v0.2).
func flatList(st *State, t *TabMemory) {
	rows := ui.NewMemoFunc(func() []redisdb.KeyRow {
		return sortedKeyRows(scopedRows(st, t), st.browserSort.Get())
	}, func(a, b []redisdb.KeyRow) bool { return false })
	ui.List(rows,
		func(k redisdb.KeyRow) string { return k.Name },
		func(k redisdb.KeyRow, row ui.ListRow) {
			st.BrowserPrefetch(row.Index(), row.Index()+1)
			keyRowView(st, k, row)
		}).
		RowHeight(rowHeight).
		Select(st.browserSelected).
		SelectMany(st.browserSel).
		SelectionColor(selectionTint).
		RowLabel(func(k redisdb.KeyRow) string { return k.Name }).
		NearEnd(20).
		EndReached(func(int) { st.BrowserLoadMore() }).
		OnActivate(func(k redisdb.KeyRow) {
			st.OpenKeyRow(k)
			st.RememberOpenKey(k.Name)
		}).
		Style(s.Of(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)))
}

// keyRowView is one key row: type pill, sans name, mono TTL and size.
func keyRowView(st *State, k redisdb.KeyRow, row ui.ListRow) {
	r := ui.Row().Style(s.Of(
		s.Width(s.Fill), s.Height(s.Fill),
		s.PaddingStart(12), s.PaddingEnd(12),
		s.Align(s.Center), s.Gap(8),
		s.Hover(s.Background(appPalette.hover)),
	))
	r.Children(func() {
		typePill(func() string { return k.Type })
		ui.Text(k.Name).Style(s.Of(
			s.Font("monospace"), s.FontSize(fontMono), s.Grow(1), s.MinWidth(0),
			s.NoWrap(true), s.TextColor(appPalette.text),
		))
		ui.Text(formatTTLRow(k)).Style(s.Of(
			s.Font("monospace"), s.FontSize(fontFine),
			s.TextColor(appPalette.faint), s.NoWrap(true), s.Width(44),
		))
		ui.Text(formatSizeRow(k)).Style(s.Of(
			s.Font("monospace"), s.FontSize(fontFine),
			s.TextColor(appPalette.faint), s.NoWrap(true),
			s.TextAlign(s.End), s.Width(64),
		))
	})
}

// bottomStrip is the 26px hairline strip: scan state left, console right.
func bottomStrip(st *State, t *TabMemory) {
	open := ui.NewMemo(func() bool { return st.consoleOpen.Get() })
	ui.Row().Style(s.Of(
		s.Width(s.Fill), s.Height(bottomStripH),
		s.Padding(0, 12, 0, 12), s.Align(s.Center), s.Gap(10),
		s.Background(appPalette.bg),
	)).Children(func() {
		ui.Show(func() bool { return st.browserScanning.Get() }, func() {
			ui.Row().Style(s.Of(s.Align(s.Center), s.Gap(6))).Children(func() {
				ui.Spinner().Style(s.Height(12))
				ui.Text("Scanning…").Style(s.Of(
					s.Font("monospace"), s.FontSize(fontFine), s.TextColor(appPalette.muted),
				))
			})
		}, func() {
			ui.Text(func() string {
				n := int64(len(scopedRows(st, t)))
				return commaCount(n) + " " + plural(n, "key") + " · DB " + st.browserDB.Get()
			}).Style(s.Of(
				s.Font("monospace"), s.FontSize(fontFine), s.TextColor(appPalette.faint),
			))
		})
		ui.Spacer().Style(s.Grow(1))
		cliBtn := ui.ButtonBase().Style(s.Of(
			s.Height(20), s.Padding(0, 8, 0, 8), s.Gap(6),
			s.Radius(radiusCtl), s.Align(s.Center),
			s.FontSize(fontFine),
			s.TextColor(func() s.Color {
				if open.Get() {
					return appPalette.accent
				}
				return appPalette.muted
			}),
			s.Background(func() s.Color {
				if open.Get() {
					return appPalette.accent.Alpha(0.1)
				}
				return s.Transparent
			}),
			s.Hover(s.Background(appPalette.hover)),
			hoverFade,
		)).Label("CLI")
		cliBtn.Children(func() {
			ui.Icon(iconTerminal).Style(s.Of(s.Width(11), s.Height(11)))
			ui.Text("CLI").Style(s.Of(
				s.FontSize(10), s.FontWeight(s.Semibold),
			))
		})
		cliBtn.OnClick(st.ToggleConsole)
	})
}

// capBannerText explains the loaded-window cap (ADR 0004).
func capBannerText(st *State) string {
	return "Loaded the first " + commaCount(int64(st.settings.LoadedWindowCap)) +
		" keys — the rest of this keyspace stays behind the cursor. Refine the filter to narrow the scan."
}
