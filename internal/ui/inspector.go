package ui

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/barats/keyline/internal/redisdb"
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

// The inspector pane (Tech_Design §6, §8): header chrome with the key
// name, type, encoding, memory usage and a live TTL countdown, then the
// per-type editor. Hashes and sorted sets render as sortable tables;
// the string editor is ui/editor with raw / JSON / hex views.

// stringModes are the string editor's view modes (Tech_Design §6).
var stringModes = []string{"raw", "json", "hex"}

var typeNouns = map[string]string{
	"hash":   "fields",
	"list":   "elements",
	"set":    "members",
	"zset":   "members",
	"stream": "entries",
}

// inspectorPane hosts the inspector beside the browser in a split, or
// alone when a key is closed (the composition lives in browserPane).
func inspectorPane(st *State) {
	// Keyboard map fixed at the inspector milestone (Tech_Design §9):
	// Esc closes the editor, and copy-key / copy-value stay reachable
	// while it is open.
	ui.Shortcut(0, ui.KeyEscape, st.CloseInspector)
	ui.Shortcut(ui.Cmd|ui.Alt, ui.KeyC, st.CopyInspectorValue)
	ui.Shortcut(ui.Cmd|ui.Alt, ui.KeyK, st.CopyInspectorKey)

	ui.Show(func() bool { return st.inspectorCreate.Get() && st.inspectorKey.Get() == "" },
		func() { createKeyView(st) },
		func() { inspectorView(st) })
}

// inspectorView is the open key's pane.
func inspectorView(st *State) {
	ui.Column().Style(s.Of(s.Width(s.Fill), s.Height(s.Fill))).Children(func() {
		inspectorHeader(st)

		ui.Show(func() bool { return st.inspectorOpErr.Get() != "" }, func() {
			ui.Text(st.inspectorOpErr).
				Style(s.Of(s.TextColor(s.Palette.Danger), s.FontSize(12), s.PaddingX(12)))
		})

		ui.Show(func() bool { return st.inspectorErr.Get() != "" }, func() {
			ui.Column().Style(s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(10))).Children(func() {
				ui.Text(st.inspectorErr).Style(s.Of(s.TextColor(s.Palette.Danger), s.MaxWidth(520), s.Wrap(true)))
				ui.Button("Try again").OnClick(func() {
					st.OpenKeyRow(redisdb.KeyRow{Name: st.inspectorKey.Get(), Type: st.inspectorType.Get()})
				})
			})
		})

		ui.Show(func() bool {
			return st.inspectorErr.Get() == "" && st.inspectorMeta.Get().Missing && !st.inspectorCreate.Get()
		}, func() {
			ui.Column().Style(s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(10))).Children(func() {
				ui.Text("This key no longer exists.").Style(s.FontWeight(s.Bold))
				ui.Text("It was deleted by another client, or it expired.").
					Style(s.Of(s.FontSize(12), s.TextColor(s.Palette.TextMuted)))
				ui.Button("Close").OnClick(st.CloseInspector)
			})
		})

		ui.Show(func() bool {
			return st.inspectorErr.Get() == "" && !st.inspectorMeta.Get().Missing
		}, func() { inspectorEditor(st) })
	})
}

// inspectorHeader lays out the key name, the meta line and the actions.
func inspectorHeader(st *State) {
	missing := func() bool { return st.inspectorMeta.Get().Missing && !st.inspectorCreate.Get() }
	ui.Column().Style(s.Of(s.Width(s.Fill), s.Gap(6), s.Padding(12, 12, 8))).Children(func() {
		ui.Row().Style(s.Of(s.Width(s.Fill), s.Align(s.Center), s.Gap(8))).Children(func() {
			ui.Icon(typeGlyph(st.inspectorType.Get())).Style(s.Of(s.Width(16), s.Height(16)))
			ui.Text(st.inspectorKey).
				Style(s.Of(s.FontSize(15), s.FontWeight(s.Bold), s.Grow(1), s.NoWrap(true)))
			ui.Show(st.inspectorLoading, func() { ui.Spinner() })
			ui.Button("Close").OnClick(st.CloseInspector)
		})

		ui.Row().Style(s.Of(s.Width(s.Fill), s.Align(s.Center), s.Gap(8))).Children(func() {
			// Both lines read signals, so their closures keep them live
			// as the meta lands and the TTL ticks.
			ui.Text(func() string { return inspectorTypeBadge(st) }).
				Style(s.Of(s.FontSize(11), s.TextColor(s.Palette.TextMuted)))
			ui.Text(func() string { return inspectorMetaLine(st) }).
				Style(s.Of(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.Grow(1), s.NoWrap(true)))
		})

		ui.Show(func() bool { return !missing() }, func() {
			inspectorActions(st)
			ui.Show(st.renameOpen, func() { renameForm(st) })
			ui.Show(st.ttlEditOpen, func() { ttlForm(st) })
		})
	})
}

// inspectorTypeBadge renders the key's type, or a placeholder while the
// meta loads.
func inspectorTypeBadge(st *State) string {
	typ := st.inspectorType.Get()
	if typ == "" {
		return "…"
	}
	return strings.ToUpper(typ)
}

// inspectorMetaLine composes the encoding · memory · size · TTL line.
func inspectorMetaLine(st *State) string {
	meta := st.inspectorMeta.Get()
	if st.inspectorCreate.Get() && meta.Total < 0 {
		return "New key — the first edit creates it."
	}
	var parts []string
	if meta.Encoding != "" {
		parts = append(parts, meta.Encoding)
	}
	if meta.MemoryUsage >= 0 {
		parts = append(parts, formatBytes(meta.MemoryUsage))
	}
	if meta.Total >= 0 {
		if meta.Type == "string" {
			parts = append(parts, formatBytes(meta.Total))
		} else {
			parts = append(parts, fmt.Sprintf("%s %s", commaCount(int(meta.Total)), typeNouns[meta.Type]))
		}
	}
	if meta.TTLKnown {
		if meta.NoExpiry {
			parts = append(parts, "no expiry")
		} else {
			left := st.ttlLeft.Get()
			if left == "" {
				left = formatCountdown(int64(meta.TTL.Seconds()))
			}
			parts = append(parts, "expires in "+left)
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return strings.Join(parts, " · ")
}

// inspectorActions is the header's action row.
func inspectorActions(st *State) {
	ui.Row().Style(s.Of(s.Width(s.Fill), s.Align(s.Center), s.Gap(6))).Children(func() {
		ui.Button("Copy value").OnClick(st.CopyInspectorValue)
		ui.Button("Copy key").OnClick(st.CopyInspectorKey)
		ui.Button("Rename…").OnClick(st.OpenRename)
		ui.Button("TTL…").OnClick(st.OpenTTLEdit)
		ui.Spacer().Style(s.Grow(1))
		danger := ui.Button("Delete").OnClick(func() { confirmDeleteKey(st) })
		danger.Style(s.TextColor(s.Palette.Danger))
	})
}

// renameForm renames the open key (RENAME behind an EXISTS check).
func renameForm(st *State) {
	ui.Row().Style(s.Of(s.Width(s.Fill), s.Align(s.Center), s.Gap(8), s.PaddingTop(4))).Children(func() {
		ui.TextInput(st.renameDraft).
			Placeholder("New key name").
			OnSubmit(st.RenameCurrentKey).
			Style(s.Of(s.Grow(1), s.MaxWidth(420)))
		ui.PrimaryButton("Rename").OnClick(st.RenameCurrentKey)
		ui.Button("Cancel").OnClick(st.CancelRename)
	})
}

// ttlForm sets or clears the key's TTL (EXPIRE / PERSIST).
func ttlForm(st *State) {
	hasTTL := func() bool {
		meta := st.inspectorMeta.Get()
		return meta.TTLKnown && !meta.NoExpiry
	}
	ui.Row().Style(s.Of(s.Width(s.Fill), s.Align(s.Center), s.Gap(8), s.PaddingTop(4))).Children(func() {
		ui.TextInput(st.ttlDraft).
			Placeholder("300, 90s, 5m, 2d").
			OnSubmit(st.SetKeyTTL).
			Style(s.Of(s.Grow(1), s.MaxWidth(220)))
		ui.PrimaryButton("Set TTL").OnClick(st.SetKeyTTL)
		ui.Show(hasTTL, func() { ui.Button("Clear TTL").OnClick(st.ClearKeyTTL) })
		ui.Button("Cancel").OnClick(st.CancelTTLEdit)
	})
}

// --- per-type editors ---------------------------------------------------

// inspectorEditor switches on the key's type.
func inspectorEditor(st *State) {
	ui.Show(func() bool { return st.inspectorLoading.Get() }, func() {
		ui.Column().Style(s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(10))).Children(func() {
			ui.Spinner()
			ui.Text("Loading value…").Style(s.TextColor(s.Palette.TextMuted))
		})
	}, func() {
		ui.Show(func() bool { return st.inspectorType.Get() == "string" }, func() { stringEditorView(st) })
		ui.Show(func() bool { return st.inspectorType.Get() == "hash" }, func() { hashEditorView(st) })
		ui.Show(func() bool { return st.inspectorType.Get() == "list" }, func() { listEditorView(st) })
		ui.Show(func() bool { return st.inspectorType.Get() == "set" }, func() { setEditorView(st) })
		ui.Show(func() bool { return st.inspectorType.Get() == "zset" }, func() { zsetEditorView(st) })
		ui.Show(func() bool { return st.inspectorType.Get() == "stream" }, func() { streamEditorView(st) })
	})
}

// stringEditorView is the string value in ui/editor with the mode
// toolbar above it (Tech_Design §6).
func stringEditorView(st *State) {
	ui.Show(func() bool { return st.stringEditor != nil }, func() {
		ui.Row().Style(s.Of(s.Width(s.Fill), s.Align(s.Center), s.Gap(8), s.Padding(8, 12))).Children(func() {
			ui.Select(st.stringMode, stringModes).Label("View")
			ui.Show(func() bool { return st.stringNote.Get() != "" }, func() {
				ui.Text(st.stringNote).
					Style(s.Of(s.FontSize(11), s.TextColor(s.Palette.Warning), s.Grow(1)))
			})
			ui.Spacer().Style(s.Grow(1))
			ui.Show(func() bool { return st.stringMode.Get() != "hex" }, func() {
				ui.PrimaryButton("Save").OnClick(st.SaveStringValue)
			})
		})
		editor.View(st.stringEditor).Style(s.Of(s.Width(s.Fill), s.Height(s.Fill)))
	})
}

// hashEditorView is the hash's sortable field table with the add form,
// the selected-field editor and load-more (Tech_Design §6).
func hashEditorView(st *State) {
	// A selection fills the edit form; writing it back is a no-op when
	// the value is unchanged.
	ui.Watch(st.inspectorSel.Get, func(sel, _ string) { st.SelectInspectorEntry(sel) })
	// The table's rows re-sort whenever the window or the sort changes.
	ui.Effect(func() {
		st.hashRows.Set(sortedHash(st.inspectorWin.Get().Hash, st.hashSort.Get()))
	})

	ui.Column().Style(s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Gap(8), s.PaddingX(12))).Children(func() {
		ui.Row().Style(s.Of(s.Width(s.Fill), s.Align(s.Center), s.Gap(8))).Children(func() {
			ui.TextInput(st.addA).Placeholder("Field").Style(s.Of(s.Width(180)))
			ui.TextInput(st.addB).Placeholder("Value").Style(s.Of(s.Grow(1), s.MaxWidth(420)))
			ui.PrimaryButton("Add field").OnClick(st.AddHashField)
		})

		ui.Show(func() bool { return len(st.inspectorWin.Get().Hash) == 0 }, func() {
			inspectorEmpty(st, "This hash is empty — add the first field above.")
		}, func() {
			ui.Table(st.hashRows,
				func(e redisdb.HashEntry) string { return e.Field },
				[]ui.TableColumn{
					{Title: "Field", ID: "field", Sortable: true, Width: 260},
					{Title: "Value", ID: "value", Sortable: true},
				},
				func(e redisdb.HashEntry, col int) {
					switch col {
					case 0:
						ui.Text(e.Field)
					case 1:
						ui.Text(e.Value).Style(s.TextColor(s.Palette.TextMuted))
					}
				}).
				Sort(st.hashSort).
				Select(st.inspectorSel).
				RowHeight(26).
				Style(s.Of(s.Width(s.Fill), s.Grow(1)))
			inspectorFooter(st)
		})

		ui.Show(func() bool { return st.inspectorSel.Get() != "" }, func() {
			ui.Row().Style(s.Of(s.Width(s.Fill), s.Align(s.Center), s.Gap(8))).Children(func() {
				ui.Text(func() string { return "Field " + st.inspectorSel.Get() }).
					Style(s.Of(s.FontWeight(s.Bold), s.NoWrap(true)))
				ui.TextInput(st.editDraft).Placeholder("Value").Style(s.Of(s.Grow(1), s.MaxWidth(420)))
				ui.PrimaryButton("Save").OnClick(st.SaveSelectedHashField)
				ui.Button("Delete field").OnClick(st.DeleteSelectedHashField).
					Style(s.TextColor(s.Palette.Danger))
			})
		})
	})
}

// listEditorView is the list's index/value rows with the edit, push,
// pop and remove actions (Tech_Design §6).
func listEditorView(st *State) {
	ui.Watch(st.inspectorSel.Get, func(sel, _ string) { st.SelectInspectorEntry(sel) })
	ui.Effect(func() {
		st.listRows.Set(st.inspectorWin.Get().List)
	})

	ui.Column().Style(s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Gap(8), s.PaddingX(12))).Children(func() {
		ui.Row().Style(s.Of(s.Width(s.Fill), s.Align(s.Center), s.Gap(8))).Children(func() {
			ui.TextInput(st.addA).Placeholder("Value").Style(s.Of(s.Grow(1), s.MaxWidth(420)))
			ui.Button("Push head").OnClick(func() { st.ListPush(true) })
			ui.PrimaryButton("Push tail").OnClick(func() { st.ListPush(false) })
			ui.Button("Pop head").OnClick(func() { st.ListPop(true) })
			ui.Button("Pop tail").OnClick(func() { st.ListPop(false) })
		})

		ui.Show(func() bool { return len(st.inspectorWin.Get().List) == 0 }, func() {
			inspectorEmpty(st, "This list is empty — push the first element above.")
		}, func() {
			ui.List(st.listRows,
				func(e redisdb.ListEntry) string { return strconv.Itoa(e.Index) },
				func(e redisdb.ListEntry, row ui.ListRow) {
					ui.Row().Style(s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Gap(8))).Children(func() {
						ui.Text(strconv.Itoa(e.Index)).Style(s.Of(
							s.Width(48), s.TextColor(s.Palette.TextMuted), s.FontSize(11),
						))
						ui.Text(e.Value).Style(s.Grow(1))
					})
				}).
				RowHeight(26).
				Select(st.inspectorSel).
				RowLabel(func(e redisdb.ListEntry) string { return e.Value }).
				Style(s.Of(s.Width(s.Fill), s.Grow(1)))
			inspectorFooter(st)
		})

		ui.Show(func() bool { return st.inspectorSel.Get() != "" }, func() {
			ui.Row().Style(s.Of(s.Width(s.Fill), s.Align(s.Center), s.Gap(8))).Children(func() {
				ui.Text(func() string { return "Index " + st.inspectorSel.Get() }).
					Style(s.Of(s.FontWeight(s.Bold), s.NoWrap(true)))
				ui.TextInput(st.editDraft).Placeholder("Value").Style(s.Of(s.Grow(1), s.MaxWidth(420)))
				ui.PrimaryButton("Save").OnClick(st.SaveSelectedListIndex)
				ui.Button("Remove element").OnClick(st.ListRemoveSelected).
					Style(s.TextColor(s.Palette.Danger))
			})
		})
	})
}

// setEditorView is the set's member rows with add and remove
// (Tech_Design §6).
func setEditorView(st *State) {
	ui.Effect(func() {
		st.setRows.Set(st.inspectorWin.Get().Set)
	})

	ui.Column().Style(s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Gap(8), s.PaddingX(12))).Children(func() {
		ui.Row().Style(s.Of(s.Width(s.Fill), s.Align(s.Center), s.Gap(8))).Children(func() {
			ui.TextInput(st.addA).Placeholder("Member").
				OnSubmit(st.SetAddMember).
				Style(s.Of(s.Grow(1), s.MaxWidth(420)))
			ui.PrimaryButton("Add member").OnClick(st.SetAddMember)
		})

		ui.Show(func() bool { return len(st.inspectorWin.Get().Set) == 0 }, func() {
			inspectorEmpty(st, "This set is empty — add the first member above.")
		}, func() {
			ui.List(st.setRows,
				func(member string) string { return member },
				func(member string, _ ui.ListRow) {
					ui.Row().Style(s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.PaddingX(4))).Children(func() {
						ui.Text(member).Style(s.Grow(1))
					})
				}).
				RowHeight(26).
				Select(st.inspectorSel).
				RowLabel(func(member string) string { return member }).
				Style(s.Of(s.Width(s.Fill), s.Grow(1)))
			inspectorFooter(st)
		})

		ui.Show(func() bool { return st.inspectorSel.Get() != "" }, func() {
			ui.Row().Style(s.Of(s.Width(s.Fill), s.Align(s.Center), s.Gap(8))).Children(func() {
				ui.Text("Selected member").Style(s.FontWeight(s.Bold))
				ui.Text(st.inspectorSel).Style(s.Of(s.Grow(1), s.NoWrap(true)))
				ui.Button("Remove member").OnClick(st.SetRemoveSelected).
					Style(s.TextColor(s.Palette.Danger))
			})
		})
	})
}

// zsetEditorView is the sorted set's score/member table with add,
// score edit and remove (Tech_Design §6); rows sort by score.
func zsetEditorView(st *State) {
	ui.Watch(st.inspectorSel.Get, func(sel, _ string) { st.SelectInspectorEntry(sel) })
	ui.Effect(func() {
		st.zsetRows.Set(sortedZSet(st.inspectorWin.Get().ZSet, st.zsetSort.Get()))
	})

	ui.Column().Style(s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Gap(8), s.PaddingX(12))).Children(func() {
		ui.Row().Style(s.Of(s.Width(s.Fill), s.Align(s.Center), s.Gap(8))).Children(func() {
			ui.TextInput(st.addA).Placeholder("Member").Style(s.Of(s.Grow(1), s.MaxWidth(300)))
			ui.TextInput(st.addB).Placeholder("Score").Style(s.Of(s.Width(120)))
			ui.PrimaryButton("Add member").OnClick(func() { st.ZSetAddMember(st.addA.Get(), st.addB.Get()) })
		})

		ui.Show(func() bool { return len(st.inspectorWin.Get().ZSet) == 0 }, func() {
			inspectorEmpty(st, "This sorted set is empty — add the first member above.")
		}, func() {
			ui.Table(st.zsetRows,
				func(e redisdb.ZSetEntry) string { return e.Member },
				[]ui.TableColumn{
					{Title: "Score", ID: "score", Sortable: true, Width: 140},
					{Title: "Member", ID: "member", Sortable: true},
				},
				func(e redisdb.ZSetEntry, col int) {
					switch col {
					case 0:
						ui.Text(formatScore(e.Score)).Style(s.TextColor(s.Palette.TextMuted))
					case 1:
						ui.Text(e.Member)
					}
				}).
				Sort(st.zsetSort).
				Select(st.inspectorSel).
				RowHeight(26).
				Style(s.Of(s.Width(s.Fill), s.Grow(1)))
			inspectorFooter(st)
		})

		ui.Show(func() bool { return st.inspectorSel.Get() != "" }, func() {
			ui.Row().Style(s.Of(s.Width(s.Fill), s.Align(s.Center), s.Gap(8))).Children(func() {
				ui.Text(func() string { return "Member " + st.inspectorSel.Get() }).
					Style(s.Of(s.FontWeight(s.Bold), s.NoWrap(true)))
				ui.TextInput(st.editDraft).Placeholder("Score").Style(s.Of(s.Width(160)))
				ui.PrimaryButton("Update score").OnClick(func() {
					st.ZSetAddMember(st.inspectorSel.Get(), st.editDraft.Get())
				})
				ui.Button("Remove member").OnClick(st.ZSetRemoveSelected).
					Style(s.TextColor(s.Palette.Danger))
			})
		})
	})
}

// streamEditorView is the 0.2 placeholder (Tech_Design §6).
func streamEditorView(st *State) {
	ui.Column().Style(s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(8))).Children(func() {
		ui.Text(streamPlaceholder).Style(s.TextColor(s.Palette.TextMuted))
	})
}

// inspectorEmpty is a collection's empty window.
func inspectorEmpty(st *State, message string) {
	ui.Column().Style(s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(8))).Children(func() {
		ui.Text(message).Style(s.TextColor(s.Palette.TextMuted))
	})
}

// windowLength reports how many entries the window holds.
func windowLength(w redisdb.ValueWindow) int {
	switch w.Type {
	case "hash":
		return len(w.Hash)
	case "list":
		return len(w.List)
	case "set":
		return len(w.Set)
	case "zset":
		return len(w.ZSet)
	default:
		return 0
	}
}

// inspectorFooter is the loaded-window line under the collection views.
func inspectorFooter(st *State) {
	ui.Show(func() bool {
		w := st.inspectorWin.Get()
		return w.HasMore || w.Total > int64(windowLength(w))
	}, func() {
		ui.Row().Style(s.Of(s.Width(s.Fill), s.Align(s.Center), s.Gap(8))).Children(func() {
			ui.Text(func() string {
				w := st.inspectorWin.Get()
				return fmt.Sprintf("Showing %s of %s %s",
					commaCount(windowLength(w)), commaCount(int(max(w.Total, 0))), typeNouns[w.Type])
			}).Style(s.Of(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.Grow(1)))
			ui.Show(func() bool { return st.inspectorWin.Get().HasMore }, func() {
				ui.Show(func() bool { return !st.inspectorLoading.Get() }, func() {
					ui.Button("Load more").OnClick(st.InspectorLoadMore)
				}, func() {
					ui.Spinner()
				})
			})
		})
	})
}

// --- create-key flow ----------------------------------------------------

// createKeyView is the type chooser before the minimal editor
// (Tech_Design §6): name and type, then the inspector opens on the new
// key and the first edit creates it.
func createKeyView(st *State) {
	ui.Column().Style(s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(10))).Children(func() {
		ui.Text("New key").Style(s.Of(s.FontSize(18), s.FontWeight(s.Bold)))
		ui.Text("The first edit creates it on the server.").
			Style(s.Of(s.FontSize(12), s.TextColor(s.Palette.TextMuted)))

		ui.Column().Style(s.Of(s.Width(380), s.Gap(8))).Children(func() {
			ui.Field("Key name", func() {
				ui.TextInput(st.createName).
					Placeholder("e.g. session:12345").
					OnSubmit(st.ConfirmCreateKey)
			})
			ui.Field("Type", func() {
				ui.Select(st.createType, []string{"string", "hash", "list", "set", "zset"})
			}).Description("Streams arrive in 0.2.")
			ui.Show(func() bool { return st.createErr.Get() != "" }, func() {
				ui.Text(st.createErr).Style(s.Of(s.TextColor(s.Palette.Danger), s.FontSize(12)))
			})
			ui.Row().Style(s.Of(s.Align(s.Center), s.Gap(8))).Children(func() {
				ui.PrimaryButton("Create").OnClick(st.ConfirmCreateKey)
				ui.Button("Cancel").OnClick(st.CancelCreateKey)
			})
		})
	})
}

// --- dialogs ------------------------------------------------------------

// confirmLoadAnyway is the size guard's dialog (ADR 0005): the reported
// size is over the threshold, loading is the user's call.
func confirmLoadAnyway(name string, meta redisdb.ValueMeta) bool {
	var size string
	if meta.Type == "string" {
		size = formatBytes(meta.Total)
	} else {
		size = fmt.Sprintf("%s %s", commaCount(int(meta.Total)), typeNouns[meta.Type])
	}
	result, err := mygo.Dialog.Message(mygo.MessageOptions{
		Type:          mygo.MessageWarning,
		Title:         "Large value",
		Message:       "Load " + name + " anyway?",
		Detail:        fmt.Sprintf("This %s reports %s, over the large-value threshold. Loading it may take a while.", meta.Type, size),
		Buttons:       []string{"Load anyway", "Cancel"},
		DefaultButton: 1,
		CancelButton:  1,
	})
	return err == nil && result.Button == 0
}

// confirmDiscardStringEdits guards the mode switch, which reloads the
// saved value and drops edits.
func confirmDiscardStringEdits(mode string) bool {
	result, err := mygo.Dialog.Message(mygo.MessageOptions{
		Type:          mygo.MessageWarning,
		Title:         "Switch view",
		Message:       "Switch to the " + mode + " view?",
		Detail:        "Switching views reloads the saved value; unsaved edits are discarded.",
		Buttons:       []string{"Switch", "Cancel"},
		DefaultButton: 1,
		CancelButton:  1,
	})
	return err == nil && result.Button == 0
}

// confirmDeleteKey asks before UNLINK (ADR 0005), honoring the
// confirm-on-delete setting, and deletes the open or selected key.
func confirmDeleteKey(st *State) {
	name := st.inspectorKey.Get()
	if name == "" {
		name = st.browserSelected.Get()
	}
	if name == "" {
		return
	}
	if st.settings.ConfirmDelete {
		result, err := mygo.Dialog.Message(mygo.MessageOptions{
			Type:               mygo.MessageWarning,
			Title:              "Delete key",
			Message:            "Delete " + name + "?",
			Detail:             "UNLINK removes the key from the server. This cannot be undone.",
			Buttons:            []string{"Delete", "Cancel"},
			DefaultButton:      1,
			CancelButton:       1,
			DestructiveButtons: []int{0},
		})
		if err != nil || result.Button != 0 {
			return
		}
	}
	st.DeleteCurrentKey()
}

// --- format helpers -----------------------------------------------------

// formatBytes renders a byte count compactly.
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
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	}
}
