package ui

import (
	"strconv"
	"strings"
	"time"

	"github.com/barats/keyline/internal/redisdb"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

// The inspector pane (Tech_Design §6): header chrome with the key name,
// type pill, meta line and a live TTL countdown, then the per-type
// editor. Every action goes through State's model (inspector_state.go).

// inspectorPane hosts the inspector beside the browser in a split.
func inspectorPane(st *State) {
	ui.Column().Style(s.Of(
		s.Width(s.Fill), s.Height(s.Fill),
		s.Background(appPalette.bg),
	)).Children(func() {
		inspectorHeader(st)
		hairline(false)
		inspectorEditor(st)
	})
}

// inspectorHeader: pill, copyable key name, meta line, actions.
func inspectorHeader(st *State) {
	ui.Column().Style(s.Of(
		s.Width(s.Fill), s.Gap(8),
		s.Padding(12, 14, 10, 14),
	)).Children(func() {
		ui.Row().Style(s.Of(s.Width(s.Fill), s.Align(s.Center), s.Gap(8))).Children(func() {
			ui.Icon(func() *ui.SVG { return typeGlyph(st.inspectorType.Get()) }).Style(s.Of(
				s.Width(14), s.Height(14), s.TextColor(appPalette.muted),
			))
			ui.Text(st.inspectorKey).Style(s.Of(
				s.Font("monospace"), s.FontSize(fontMono), s.FontWeight(s.Semibold),
				s.Grow(1), s.MinWidth(0), s.NoWrap(true),
			))
			ui.Show(st.inspectorLoading.Get, func() { ui.Spinner().Style(s.Height(14)) })
			iconButton(iconCopy, 13, "Copy key", st.CopyInspectorKey)
			iconButton(iconX, 13, "Close inspector", st.CloseInspector)
		})

		ui.Row().Style(s.Of(s.Width(s.Fill), s.Align(s.Center), s.Gap(8))).Children(func() {
			ui.Show(func() bool { return st.inspectorType.Get() != "" }, func() {
				typePill(st.inspectorType.Get)
			})
			ui.Text(func() string { return metaLine(st) }).Style(s.Of(
				s.Font("monospace"), s.FontSize(fontFine),
				s.TextColor(appPalette.muted),
				s.Grow(1), s.MinWidth(0),
				s.MaxLines(2), s.Ellipsis("…"),
			))
		})

		ui.Row().Style(s.Of(s.Width(s.Fill), s.Align(s.Center), s.Gap(4))).Children(func() {
			quietButton("Rename…", st.OpenRename)
			quietButton("TTL…", st.OpenTTLEdit)
			ui.Spacer().Style(s.Grow(1))
			quietDanger("Delete", func() { confirmDeleteKey(st) })
		})

		ui.Show(st.renameOpen.Get, renameForm(st))
		ui.Show(st.ttlEditOpen.Get, ttlForm(st))
		ui.Show(func() bool { return st.inspectorSaving.Get() }, func() {
			ui.Row().Style(s.Of(s.Align(s.Center), s.Gap(6))).Children(func() {
				ui.Spinner().Style(s.Height(12))
				ui.Text("Saving…").Style(s.Of(
					s.FontSize(fontFine), s.TextColor(appPalette.muted),
				))
			})
		})
		ui.Show(func() bool { return st.inspectorOpErr.Get() != "" }, func() {
			ui.Text(st.inspectorOpErr).Style(s.Of(
				s.FontSize(fontSmall), s.TextColor(dangerColor),
			))
		})
	})
}

// metaLine composes encoding · memory · size · TTL countdown.
func metaLine(st *State) string {
	m := st.inspectorMeta.Get()
	var parts []string
	if m.Encoding != "" {
		parts = append(parts, m.Encoding)
	}
	if m.MemoryUsage >= 0 {
		parts = append(parts, formatBytes(m.MemoryUsage))
	}
	if m.Total >= 0 {
		switch m.Type {
		case "string":
			parts = append(parts, formatBytes(m.Total))
		case "hash":
			parts = append(parts, commaCount(m.Total)+" "+plural(m.Total, "field"))
		case "list":
			parts = append(parts, commaCount(m.Total)+" "+plural(m.Total, "element"))
		case "set", "zset":
			parts = append(parts, commaCount(m.Total)+" "+plural(m.Total, "member"))
		case "stream":
			parts = append(parts, commaCount(m.Total)+" "+plural(m.Total, "entry"))
		}
	}
	if m.TTLKnown {
		if m.NoExpiry {
			parts = append(parts, "no expiry")
		} else if left := st.ttlLeft.Get(); left != "" {
			parts = append(parts, "expires in "+left)
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return strings.Join(parts, " · ")
}

// renameForm and ttlForm are the inline action forms.
func renameForm(st *State) func() {
	return func() {
		ui.Row().Style(s.Of(s.Width(s.Fill), s.Align(s.Center), s.Gap(8))).Children(func() {
			ui.TextInput(st.renameDraft).Placeholder("New key name").OnSubmit(st.RenameCurrentKey).
				Style(s.Of(s.Grow(1), s.MinWidth(40)))
			primaryButton("Rename", st.RenameCurrentKey)
			quietButton("Cancel", st.CancelRename)
		})
	}
}

func ttlForm(st *State) func() {
	return func() {
		ui.Row().Style(s.Of(s.Width(s.Fill), s.Align(s.Center), s.Gap(8))).Children(func() {
			ui.TextInput(st.ttlDraft).Placeholder("300, 90s, 5m, 2d").OnSubmit(st.SetKeyTTL).
				Style(s.Of(s.Grow(1), s.MaxWidth(220), s.MinWidth(60)))
			primaryButton("Set TTL", st.SetKeyTTL)
			quietButton("Clear", st.ClearKeyTTL)
			quietButton("Cancel", st.CancelTTLEdit)
		})
	}
}

// inspectorEditor shows the per-type editor. The type arrives with the
// async metadata (the row's prefetch only seeds the header), so the
// editors mount reactively — a build-time switch would bake in the
// empty type and never recover.
func inspectorEditor(st *State) {
	ui.Show(func() bool { return st.inspectorLoading.Get() && !st.inspectorCreate.Get() }, func() {
		emptyState("Loading value…", "", nil)
	})
	ui.Show(func() bool {
		return st.inspectorMeta.Get().Missing && !st.inspectorCreate.Get() && !st.inspectorLoading.Get()
	}, func() {
		emptyState(
			"This key no longer exists.",
			"It was deleted by another client, or it expired.",
			nil,
		)
	})
	ui.Show(func() bool { return st.inspectorType.Get() == "string" }, func() { stringEditor(st) })
	ui.Show(func() bool { return st.inspectorType.Get() == "hash" }, func() { hashEditor(st) })
	ui.Show(func() bool { return st.inspectorType.Get() == "list" }, func() { listEditor(st) })
	ui.Show(func() bool { return st.inspectorType.Get() == "set" }, func() { setEditor(st) })
	ui.Show(func() bool { return st.inspectorType.Get() == "zset" }, func() { zsetEditor(st) })
	ui.Show(func() bool { return st.inspectorType.Get() == "stream" }, func() { streamEditor(st) })
}

// --- string ---------------------------------------------------------------

// stringEditor is the value in ui/editor with the raw / json / hex
// toolbar above it (Tech_Design §6).
func stringEditor(st *State) {
	strIdx := ui.NewSignal(0)
	ui.Watch(st.stringMode.Get, func(m, _ string) {
		strIdx.Set(map[string]int{StringModeRaw: 0, StringModeJSON: 1, StringModeHex: 2}[m])
	})

	ui.Column().Style(s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch))).Children(func() {
		ui.Row().Style(s.Of(
			s.Width(s.Fill), s.Height(36),
			s.Padding(0, 14, 0, 14), s.Align(s.Center), s.Gap(8),
		)).Children(func() {
			ui.Box().Children(func() {
				segmented(strIdx, []string{"Raw", "JSON", "Hex"}, func(i int) {
					st.SetStringMode([]string{StringModeRaw, StringModeJSON, StringModeHex}[i])
				})
			})
			ui.Show(func() bool { return st.stringMode.Get() == StringModeJSON }, func() {
				jsonIdx := ui.NewSignal(0)
				if st.stringJSON.Peek() == "tree" {
					jsonIdx.Set(1)
				}
				ui.Watch(st.stringJSON.Get, func(v, _ string) {
					if v == "tree" {
						jsonIdx.Set(1)
					} else {
						jsonIdx.Set(0)
					}
				})
				ui.Box().Children(func() {
					segmented(jsonIdx, []string{"Pretty", "Tree"}, func(i int) {
						if i == 0 {
							st.SetStringJSONView("pretty")
						} else {
							st.SetStringJSONView("tree")
						}
					})
				})
			})
			ui.Show(func() bool { return st.stringNote.Get() != "" }, func() {
				ui.Text(st.stringNote).Style(s.Of(
					s.FontSize(fontFine), s.TextColor(appPalette.muted), s.Grow(1),
				))
			})
			ui.Spacer().Style(s.Grow(1))
			ui.Show(func() bool {
				if st.stringMode.Get() == StringModeHex {
					return false
				}
				return st.stringMode.Get() != StringModeJSON || st.stringJSON.Get() != "tree"
			}, func() {
				primaryButton("Save", st.SaveStringValue)
			})
		})
		ui.Show(func() bool {
			return st.stringMode.Get() == StringModeJSON && st.stringJSON.Get() == "tree"
		}, func() {
			jsonTreeView(st)
		}, func() {
			ui.Show(func() bool { return st.stringEditorReady.Get() }, func() {
				editor.View(st.stringEditor).Style(s.Of(s.Width(s.Fill), s.Height(s.Fill)))
			})
		})
	})
}

// --- collection editors ----------------------------------------------------

// editorColumn is the shared editor shell: add row, view, selection
// strip, window footer.
func editorColumn(addRow, view, selStrip, foot func()) {
	ui.Column().Style(s.Of(
		s.Width(s.Fill), s.Height(s.Fill), s.Gap(8), s.PaddingX(14),
	)).Children(func() {
		addRow()
		view()
		selStrip()
		foot()
	})
}

// selStripStyle is the shared look of the selection edit strip.
func selStrip() ui.Element {
	return ui.Row().Style(s.Of(
		s.Width(s.Fill), s.Align(s.Center), s.Gap(8),
		s.Padding(6), s.Radius(radiusPane),
		s.Background(appPalette.subtle),
	))
}

func hashEditor(st *State) {
	editing := ui.NewMemo(func() string { return st.inspectorSel.Get() })
	ui.Watch(st.inspectorSel.Get, func(sel, _ string) { st.SelectInspectorEntry(sel) })
	editorColumn(
		func() {
			ui.Row().Style(s.Of(s.Width(s.Fill), s.Align(s.Center), s.Gap(8))).Children(func() {
				ui.TextInput(st.addA).Placeholder("Field").Style(s.Of(s.Width(160)))
				ui.TextInput(st.addB).Placeholder("Value").Style(s.Of(s.Grow(1), s.MinWidth(60)))
				primaryButton("Add field", st.AddHashField)
			})
		},
		func() {
			ui.Table(st.hashRows,
				func(e redisdb.HashEntry) string { return e.Field },
				[]ui.TableColumn{
					{Title: "Field", ID: "field", Width: 220},
					{Title: "Value", ID: "value"},
				},
				func(e redisdb.HashEntry, col int) {
					switch col {
					case 0:
						ui.Text(e.Field).Style(s.FontSize(fontSmall))
					case 1:
						ui.Text(e.Value).Style(s.Of(
							s.Font("monospace"), s.FontSize(fontSmall),
							s.TextColor(appPalette.muted),
						))
					}
				}).
				Select(st.inspectorSel).
				RowHeight(rowHeight).
				Style(s.Of(s.Width(s.Fill), s.Grow(1)))
		},
		func() {
			ui.Show(func() bool { return editing.Get() != "" }, func() {
				strip := selStrip()
				strip.Children(func() {
					ui.Text(func() string { return "Field " + editing.Get() }).Style(s.Of(
						s.FontSize(fontSmall), s.FontWeight(s.Semibold), s.NoWrap(true),
					))
					ui.TextInput(st.editDraft).Placeholder("Value").
						Style(s.Of(s.Grow(1), s.MinWidth(60)))
					primaryButton("Save", st.SaveSelectedHashField)
					quietDanger("Delete field", st.DeleteSelectedHashField)
				})
			})
		},
		func() { inspectorFooter(st, "field") },
	)
}

func listEditor(st *State) {
	editing := ui.NewMemo(func() string { return st.inspectorSel.Get() })
	ui.Watch(st.inspectorSel.Get, func(sel, _ string) { st.SelectInspectorEntry(sel) })
	editorColumn(
		func() {
			ui.Row().Style(s.Of(s.Width(s.Fill), s.Align(s.Center), s.Gap(8))).Children(func() {
				ui.TextInput(st.addA).Placeholder("Value").Style(s.Of(s.Grow(1), s.MinWidth(60)))
				quietButton("Push head", func() { st.ListPush(true) })
				primaryButton("Push tail", func() { st.ListPush(false) })
			})
		},
		func() {
			ui.List(st.listRows,
				func(e redisdb.ListEntry) string { return strconv.Itoa(e.Index) },
				func(e redisdb.ListEntry, _ ui.ListRow) {
					ui.Row().Style(s.Of(
						s.Width(s.Fill), s.Height(s.Fill),
						s.Align(s.Center), s.Gap(10), s.PaddingX(6),
					)).Children(func() {
						ui.Text(strconv.Itoa(e.Index)).Style(s.Of(
							s.Font("monospace"), s.FontSize(fontFine),
							s.TextColor(appPalette.faint), s.Width(44),
							s.TextAlign(s.End),
						))
						ui.Text(e.Value).Style(s.Of(
							s.Font("monospace"), s.FontSize(fontSmall),
							s.Grow(1), s.MinWidth(0), s.NoWrap(true),
						))
					})
				}).
				RowHeight(rowHeight).
				Select(st.inspectorSel).
				SelectionColor(selectionTint).
				RowLabel(func(e redisdb.ListEntry) string { return e.Value }).
				Style(s.Of(s.Width(s.Fill), s.Grow(1)))
		},
		func() {
			ui.Show(func() bool { return editing.Get() != "" }, func() {
				strip := selStrip()
				strip.Children(func() {
					ui.Text(func() string { return "Index " + editing.Get() }).Style(s.Of(
						s.FontSize(fontSmall), s.FontWeight(s.Semibold), s.NoWrap(true),
					))
					ui.TextInput(st.editDraft).Placeholder("Value").
						Style(s.Of(s.Grow(1), s.MinWidth(60)))
					primaryButton("Save", st.SaveSelectedListIndex)
					quietDanger("Remove", st.ListRemoveSelected)
				})
			})
		},
		func() { inspectorFooter(st, "element") },
	)
}

func setEditor(st *State) {
	editing := ui.NewMemo(func() string { return st.inspectorSel.Get() })
	editorColumn(
		func() {
			ui.Row().Style(s.Of(s.Width(s.Fill), s.Align(s.Center), s.Gap(8))).Children(func() {
				ui.TextInput(st.addA).Placeholder("Member").OnSubmit(st.SetAddMember).
					Style(s.Of(s.Grow(1), s.MinWidth(60)))
				primaryButton("Add member", st.SetAddMember)
			})
		},
		func() {
			ui.List(st.setRows,
				func(m string) string { return m },
				func(m string, _ ui.ListRow) {
					ui.Row().Style(s.Of(
						s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.PaddingX(6),
					)).Children(func() {
						ui.Text(m).Style(s.Of(
							s.Font("monospace"), s.FontSize(fontSmall),
							s.Grow(1), s.MinWidth(0), s.NoWrap(true),
						))
					})
				}).
				RowHeight(rowHeight).
				Select(st.inspectorSel).
				SelectionColor(selectionTint).
				RowLabel(func(m string) string { return m }).
				Style(s.Of(s.Width(s.Fill), s.Grow(1)))
		},
		func() {
			ui.Show(func() bool { return editing.Get() != "" }, func() {
				strip := selStrip()
				strip.Children(func() {
					ui.Text(editing).Style(s.Of(
						s.Font("monospace"), s.FontSize(fontSmall), s.Grow(1), s.MinWidth(0), s.NoWrap(true),
					))
					quietDanger("Remove member", st.SetRemoveSelected)
				})
			})
		},
		func() { inspectorFooter(st, "member") },
	)
}

func zsetEditor(st *State) {
	editing := ui.NewMemo(func() string { return st.inspectorSel.Get() })
	ui.Watch(st.inspectorSel.Get, func(sel, _ string) { st.SelectInspectorEntry(sel) })
	editorColumn(
		func() {
			ui.Row().Style(s.Of(s.Width(s.Fill), s.Align(s.Center), s.Gap(8))).Children(func() {
				ui.TextInput(st.addA).Placeholder("Member").Style(s.Of(s.Grow(1), s.MinWidth(60)))
				ui.TextInput(st.addB).Placeholder("Score").Style(s.Of(s.Width(110)))
				primaryButton("Add member", func() { st.ZSetAddMember(st.addA.Get(), st.addB.Get()) })
			})
		},
		func() {
			ui.Table(st.zsetRows,
				func(e redisdb.ZSetEntry) string { return e.Member },
				[]ui.TableColumn{
					{Title: "Score", ID: "score", Width: 120},
					{Title: "Member", ID: "member"},
				},
				func(e redisdb.ZSetEntry, col int) {
					switch col {
					case 0:
						ui.Text(formatScore(e.Score)).Style(s.Of(
							s.Font("monospace"), s.FontSize(fontSmall),
							s.TextColor(appPalette.muted),
						))
					case 1:
						ui.Text(e.Member).Style(s.FontSize(fontSmall))
					}
				}).
				Sort(st.zsetSort).
				Select(st.inspectorSel).
				RowHeight(rowHeight).
				Style(s.Of(s.Width(s.Fill), s.Grow(1)))
		},
		func() {
			ui.Show(func() bool { return editing.Get() != "" }, func() {
				strip := selStrip()
				strip.Children(func() {
					ui.Text(func() string { return "Member " + editing.Get() }).Style(s.Of(
						s.FontSize(fontSmall), s.FontWeight(s.Semibold), s.NoWrap(true),
					))
					ui.TextInput(st.editDraft).Placeholder("Score").Style(s.Of(s.Width(160)))
					primaryButton("Update score", func() {
						st.ZSetAddMember(st.inspectorSel.Get(), st.editDraft.Get())
					})
					quietDanger("Remove", st.ZSetRemoveSelected)
				})
			})
		},
		func() { inspectorFooter(st, "member") },
	)
}

// streamEditor is the designed read-only stream view; stream editing
// arrives after v0.2, and the meta line already shows the entry count.
func streamEditor(st *State) {
	emptyState(
		"Streams arrive after 0.2",
		"XADD, XRANGE and the entry table are designed; the meta line above already shows the entry count.",
		nil,
	)
}

// inspectorFooter is the loaded-window line under the collection views.
func inspectorFooter(st *State, noun string) {
	w := st.inspectorWin.Get()
	ui.Show(func() bool {
		return w.HasMore || w.Total > 0
	}, func() {
		ui.Row().Style(s.Of(s.Width(s.Fill), s.Align(s.Center), s.Gap(8))).Children(func() {
			ui.Text(func() string {
				return commaCount(w.Total) + " " + plural(w.Total, noun)
			}).Style(s.Of(
				s.Font("monospace"), s.FontSize(fontFine),
				s.TextColor(appPalette.faint), s.Grow(1),
			))
			ui.Show(func() bool { return w.HasMore }, func() {
				ui.Show(func() bool { return !st.inspectorLoading.Get() }, func() {
					quietButton("Load more", st.InspectorLoadMore)
				}, func() {
					ui.Spinner().Style(s.Height(12))
				})
			})
		})
	})
}

// confirmDeleteKey asks before UNLINK (ADR 0005), honoring the
// confirm-on-delete setting, and deletes the open or selected key.
func confirmDeleteKey(st *State) {
	key := st.inspectorKey.Get()
	if key == "" {
		key = st.browserSelected.Get()
	}
	if key == "" {
		return
	}
	if st.settings.ConfirmDelete {
		st.AskConfirm(confirmRequest{
			Title:       "Delete key?",
			Message:     "Delete " + key + "?",
			Detail:      "UNLINK removes the key from the server. This cannot be undone.",
			Action:      "Delete",
			Destructive: true,
		}, func() {
			st.DeleteCurrentKey()
			st.ctx.Toast("Key deleted")
		}, nil)
		return
	}
	st.DeleteCurrentKey()
	st.ctx.Toast("Key deleted")
}

// formatTTLRow renders a workbench row's TTL; unknown stays blank.
func formatTTLRow(k redisdb.KeyRow) string {
	switch {
	case !k.TTLKnown:
		return ""
	case k.NoExpiry:
		return "∞"
	case k.TTL <= 0:
		return "gone"
	case k.TTL < time.Minute:
		return strconv.FormatInt(int64(k.TTL.Seconds()), 10) + "s"
	case k.TTL < time.Hour:
		return strconv.FormatInt(int64(k.TTL.Minutes()), 10) + "m"
	case k.TTL < 24*time.Hour:
		return strconv.FormatInt(int64(k.TTL.Hours()), 10) + "h"
	default:
		return strconv.FormatInt(int64(k.TTL.Hours()/24), 10) + "d"
	}
}

// formatSizeRow renders a row's prefetched size; unknown stays blank.
func formatSizeRow(k redisdb.KeyRow) string {
	if !k.SizeKnown {
		return ""
	}
	return formatBytes(k.Size)
}

// setTabScope scopes the workbench list to a folder prefix and clears
// the multi-selection (the visible set changed).
func (s *State) setTabScope(pid, scope string) {
	if t := s.Tab(pid); t != nil {
		if t.Scope() != scope {
			s.browserSel.Clear()
		}
		t.SetScope(scope)
	}
}

// currentDBFor reports the session's current logical database, or the
// profile's saved one when nothing is open.
func (s *State) currentDBFor(id string) int {
	if sess := s.sessionFor(id); sess != nil {
		return sess.DB()
	}
	if p, ok := s.profile(id); ok {
		return p.DB
	}
	return 0
}
