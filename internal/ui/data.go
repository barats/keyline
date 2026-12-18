package ui

// Data workflows (v0.3, Tech_Design §16): RedisJSON awareness and
// editing, JSON export/import of selected keys, and duplicate key via
// COPY. Redis calls go through internal/redisdb; file dialogs go through
// mygo.Dialog (or test hooks).

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/barats/keyline/internal/redisdb"
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

func (s *State) initDataSignals() {
	s.jsonAvail = ui.NewSignalFunc(map[string]bool{}, func(a, b map[string]bool) bool {
		if len(a) != len(b) {
			return false
		}
		for k, v := range a {
			if b[k] != v {
				return false
			}
		}
		return true
	})
	s.importOpen = ui.NewSignal(false)
	s.importBusy = ui.NewSignal(false)
	s.importFile = ui.NewSignal("")
	s.importDoc = ui.NewSignalFunc(redisdb.ExportDocument{}, func(a, b redisdb.ExportDocument) bool { return false })
	s.importPlan = ui.NewSignalFunc([]redisdb.ImportPlanItem{}, func(a, b []redisdb.ImportPlanItem) bool { return false })
	s.importOverwrite = ui.NewSignal(false)
	s.importErr = ui.NewSignal("")
	s.importResult = ui.NewSignalFunc(redisdb.ImportResult{}, func(a, b redisdb.ImportResult) bool { return false })
	s.importDone = ui.NewSignal(false)
	s.exportBusy = ui.NewSignal(false)
	s.duplicateOpen = ui.NewSignal(false)
	s.duplicateDraft = ui.NewSignal("")
	s.duplicateErr = ui.NewSignal("")
	s.duplicateBusy = ui.NewSignal(false)
}

// --- JSON capability -------------------------------------------------------

func (s *State) setJSONAvail(id string, avail bool) {
	next := map[string]bool{}
	for k, v := range s.jsonAvail.Peek() {
		next[k] = v
	}
	next[id] = avail
	s.jsonAvail.Set(next)
}

func (s *State) dropJSONAvail(id string) {
	cur := s.jsonAvail.Peek()
	if _, ok := cur[id]; !ok {
		return
	}
	next := map[string]bool{}
	for k, v := range cur {
		if k != id {
			next[k] = v
		}
	}
	s.jsonAvail.Set(next)
}

func (s *State) activeJSONAvailable() bool {
	id := s.activeTabID.Peek()
	if id == "" {
		id = s.selectedID.Peek()
	}
	if id == "" {
		return false
	}
	return s.jsonAvail.Peek()[id]
}

// JSONAvailableFor reports the cached RedisJSON capability for a profile.
func (s *State) JSONAvailableFor(id string) bool {
	return s.jsonAvail.Get()[id]
}

// --- JSON inspector --------------------------------------------------------

func formatJSONText(raw string) string {
	var buf bytes.Buffer
	if err := json.Indent(&buf, []byte(raw), "", "  "); err == nil {
		return buf.String() + "\n"
	}
	return raw
}

func (s *State) resetJSONEditor(value string) {
	s.stringMode.Set(StringModeRaw)
	s.stringNote.Set("")
	s.stringJSON.Set("pretty")
	s.stringTree.Set(map[string]bool{})
	s.setStringEditorText(formatJSONText(value))
	s.applyStringEditorMode(StringModeRaw)
}

// SaveJSONValue validates the editor text and writes the root with
// JSON.SET key $ value, leaving TTL untouched.
func (s *State) SaveJSONValue() {
	if s.inspectorSaving.Get() || s.stringEditor == nil {
		return
	}
	sess := s.inspectorSession()
	key := s.inspectorKey.Get()
	if sess == nil || key == "" {
		return
	}
	value := s.stringEditor.Buffer.String()
	if !json.Valid([]byte(value)) {
		s.stringNote.Set("The value is not valid JSON — fix it before saving.")
		return
	}
	s.stringNote.Set("")
	s.saveOp(func(ctx context.Context) error { return sess.SaveJSON(ctx, key, value) }, func() {
		w := s.inspectorWin.Get()
		w.String = value
		s.inspectorWin.Set(w)
		s.stringEditor.Buffer.MarkSaved()
		s.stringNote.Set("Saved")
	}, key)
}

// jsonEditor shows the JSON root with the existing Pretty/Tree toggle;
// Save validates and writes through JSON.SET.
func jsonEditor(st *State) {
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
	ui.Column().Style(s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Stretch))).Children(func() {
		ui.Row().Style(s.Of(
			s.Width(s.Fill), s.Height(36),
			s.Padding(0, 14, 0, 14), s.Align(s.Center), s.Gap(8),
		)).Children(func() {
			ui.Box().Children(func() {
				segmented(jsonIdx, []string{"Pretty", "Tree"}, func(i int) {
					if i == 0 {
						st.SetStringJSONView("pretty")
					} else {
						st.SetStringJSONView("tree")
					}
				})
			})
			ui.Show(func() bool { return st.stringNote.Get() != "" }, func() {
				ui.Text(st.stringNote).Style(s.Of(
					s.FontSize(fontFine), s.TextColor(appPalette.muted), s.Grow(1),
				))
			})
			ui.Spacer().Style(s.Grow(1))
			ui.Show(func() bool { return st.stringJSON.Get() == "pretty" }, func() {
				primaryButton("Save", st.SaveJSONValue)
			})
		})
		ui.Show(func() bool { return st.stringJSON.Get() == "tree" }, func() {
			jsonTreeView(st)
		}, func() {
			ui.Show(func() bool { return st.stringEditorReady.Get() }, func() {
				editor.View(st.stringEditor).Style(s.Of(s.Width(s.Fill), s.Height(s.Fill)))
			})
		})
	})
}

// --- file dialogs ----------------------------------------------------------

func (s *State) chooseSavePath(defaultName string) (string, bool) {
	if s.pickSavePath != nil {
		return s.pickSavePath(defaultName)
	}
	path, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
		Title:       "Export keys",
		DefaultPath: defaultName,
		ButtonLabel: "Export",
		Filters:     []mygo.FileFilter{{Name: "JSON", Extensions: []string{"json"}}},
	})
	if err != nil || path == "" {
		return "", false
	}
	return path, true
}

func (s *State) chooseOpenPath() (string, bool) {
	if s.pickOpenPath != nil {
		return s.pickOpenPath()
	}
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Title:   "Import keys",
		Filters: []mygo.FileFilter{{Name: "JSON", Extensions: []string{"json"}}},
	})
	if err != nil || len(paths) == 0 || paths[0] == "" {
		return "", false
	}
	return paths[0], true
}

// --- export ----------------------------------------------------------------

// ExportSelected exports the multi-selection.
func (s *State) ExportSelected() {
	keys := s.selectedKeys()
	if len(keys) == 0 {
		return
	}
	s.exportKeys(keys)
}

// ExportInspectorKey exports the open inspector key.
func (s *State) ExportInspectorKey() {
	key := s.inspectorKey.Get()
	if key == "" {
		return
	}
	s.exportKeys([]string{key})
}

func (s *State) exportKeys(keys []string) {
	if s.exportBusy.Get() || len(keys) == 0 {
		return
	}
	sess := s.inspectorSession()
	if sess == nil {
		return
	}
	s.exportBusy.Set(true)
	profile := s.selectedID.Peek()
	go func() {
		path, ok := s.chooseSavePath("keyline-export.json")
		if !ok || path == "" {
			s.Post(func() { s.exportBusy.Set(false) })
			return
		}
		ctx, cancel := context.WithTimeout(sess.Context(), 30*time.Second)
		large := false
		var largeNames []string
		for _, k := range keys {
			meta, err := sess.LoadMeta(ctx, k)
			if err == nil && !meta.Missing && s.valueOverLimit(meta) {
				large = true
				largeNames = append(largeNames, k)
			}
		}
		cancel()
		if large {
			s.Post(func() {
				s.exportBusy.Set(false)
				if s.selectedID.Peek() != profile {
					return
				}
				s.AskConfirm(confirmRequest{
					Title:   "Export large values?",
					Message: fmt.Sprintf("Export %d large %s anyway?", len(largeNames), plural(int64(len(largeNames)), "key")),
					Detail:  "The selected keys exceed the large-value threshold. Reading their full values may take a while.",
					Action:  "Export anyway",
				}, func() { s.writeExport(keys, path, sess) }, nil)
			})
			return
		}
		s.Post(func() {
			s.exportBusy.Set(false)
			if s.selectedID.Peek() != profile {
				return
			}
			s.writeExport(keys, path, sess)
		})
	}()
}

func (s *State) writeExport(keys []string, path string, sess *redisdb.Session) {
	if s.exportBusy.Get() {
		return
	}
	s.exportBusy.Set(true)
	profile := s.selectedID.Peek()
	go func() {
		ctx, cancel := context.WithTimeout(sess.Context(), 5*time.Minute)
		defer cancel()
		doc, report, err := sess.ReadExportKeys(ctx, keys)
		var data []byte
		if err == nil {
			data, err = redisdb.EncodeExport(doc)
		}
		if err == nil {
			err = writeExportFile(path, data)
		}
		s.Post(func() {
			s.exportBusy.Set(false)
			if s.selectedID.Peek() != profile {
				return
			}
			if err != nil {
				s.toast("Export failed — " + err.Error())
				s.logf("export failed for %d keys: %v", len(keys), err)
				return
			}
			msg := fmt.Sprintf("Exported %d %s", len(doc.Keys), plural(int64(len(doc.Keys)), "key"))
			if len(report.Skipped) > 0 {
				msg += fmt.Sprintf(" · %d skipped", len(report.Skipped))
			}
			s.toast(msg)
			s.logf("exported %d keys to %s", len(doc.Keys), path)
		})
	}()
}

func (s *State) toast(msg string) {
	if s.ctx != nil {
		s.ctx.Toast(msg)
	}
}

// writeExportFile writes atomically at 0600: temp file in the same
// directory, chmod, sync, close, rename.
func writeExportFile(path string, data []byte) error {
	dir := filepath.Dir(path)
	if dir == "" {
		dir = "."
	}
	tmp, err := os.CreateTemp(dir, ".keyline-export-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	if err := tmp.Chmod(0o600); err != nil {
		cleanup()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

// --- import ----------------------------------------------------------------

func (s *State) resetImportState() {
	s.importFile.Set("")
	s.importDoc.Set(redisdb.ExportDocument{})
	s.importPlan.Set([]redisdb.ImportPlanItem{})
	s.importOverwrite.Set(false)
	s.importErr.Set("")
	s.importResult.Set(redisdb.ImportResult{})
	s.importDone.Set(false)
}

// OpenImport picks a file, parses/validates and plans it off-thread, then
// opens the preview sheet. Invalid files write nothing and show the error.
func (s *State) OpenImport() {
	if s.importBusy.Get() {
		return
	}
	sess := s.inspectorSession()
	if sess == nil {
		return
	}
	s.resetImportState()
	s.importBusy.Set(true)
	profile := s.selectedID.Peek()
	go func() {
		path, ok := s.chooseOpenPath()
		if !ok || path == "" {
			s.Post(func() { s.importBusy.Set(false) })
			return
		}
		var doc redisdb.ExportDocument
		var plan []redisdb.ImportPlanItem
		var err error
		info, statErr := os.Stat(path)
		if statErr != nil {
			err = statErr
		} else if info.Size() > redisdb.MaxExportBytes {
			err = errors.New("the file is over the 64 MiB import cap")
		} else {
			var data []byte
			data, err = os.ReadFile(path)
			if err == nil {
				doc, err = redisdb.ParseExportDocument(data)
			}
			if err == nil {
				ctx, cancel := context.WithTimeout(sess.Context(), 30*time.Second)
				plan, err = sess.PlanImport(ctx, doc)
				cancel()
			}
		}
		s.Post(func() {
			s.importBusy.Set(false)
			if s.selectedID.Peek() != profile {
				return
			}
			s.importFile.Set(path)
			if err != nil {
				s.importErr.Set(err.Error())
				s.importOpen.Set(true)
				return
			}
			s.importDoc.Set(doc)
			s.importPlan.Set(plan)
			s.importOverwrite.Set(false)
			s.importErr.Set("")
			s.importDone.Set(false)
			s.importOpen.Set(true)
		})
	}()
}

// CancelImport closes the preview sheet unless an import is running.
func (s *State) CancelImport() {
	if s.importBusy.Get() {
		return
	}
	s.importOpen.Set(false)
	s.importErr.Set("")
}

// ConfirmImport applies the previewed import. Overwriting collisions is
// explicit and confirmed, naming the count.
func (s *State) ConfirmImport() {
	if s.importBusy.Get() || s.importDone.Get() {
		return
	}
	doc := s.importDoc.Peek()
	if len(doc.Keys) == 0 {
		return
	}
	overwrite := s.importOverwrite.Peek()
	collisions := 0
	for _, item := range s.importPlan.Peek() {
		if item.Exists {
			collisions++
		}
	}
	if overwrite && collisions > 0 {
		s.AskConfirm(confirmRequest{
			Title:       "Overwrite existing keys?",
			Message:     fmt.Sprintf("Overwrite %d existing %s?", collisions, plural(int64(collisions), "key")),
			Detail:      "Existing keys named in the file are deleted and replaced with the imported values. This cannot be undone.",
			Action:      "Overwrite",
			Destructive: true,
		}, func() { s.applyImport(true) }, nil)
		return
	}
	s.applyImport(overwrite)
}

func (s *State) applyImport(overwrite bool) {
	if s.importBusy.Get() {
		return
	}
	sess := s.inspectorSession()
	if sess == nil {
		return
	}
	doc := s.importDoc.Peek()
	s.importBusy.Set(true)
	s.importErr.Set("")
	profile := s.selectedID.Peek()
	go func() {
		ctx, cancel := context.WithTimeout(sess.Context(), 5*time.Minute)
		defer cancel()
		res, err := sess.ApplyImport(ctx, doc, redisdb.ImportOptions{Overwrite: overwrite})
		s.Post(func() {
			s.importBusy.Set(false)
			if s.selectedID.Peek() != profile {
				return
			}
			if err != nil {
				s.importErr.Set(err.Error())
				return
			}
			s.importResult.Set(res)
			s.importDone.Set(true)
			s.BrowserRefresh()
			s.refreshInspectorMeta()
		})
	}()
}

// --- duplicate -------------------------------------------------------------

// OpenDuplicateKey opens the duplicate prompt for the open inspector key
// (or the browser's single selected key).
func (s *State) OpenDuplicateKey() {
	source := s.inspectorKey.Get()
	if source == "" {
		source = s.browserSelected.Get()
	}
	if source == "" {
		return
	}
	s.duplicateSource = source
	s.duplicateDraft.Set(source + "-copy")
	s.duplicateErr.Set("")
	s.duplicateOpen.Set(true)
}

// CancelDuplicate closes the duplicate prompt.
func (s *State) CancelDuplicate() {
	if s.duplicateBusy.Get() {
		return
	}
	s.duplicateOpen.Set(false)
	s.duplicateErr.Set("")
}

// ConfirmDuplicate copies the source key to the draft target with COPY,
// then refreshes the browser and opens the copy.
func (s *State) ConfirmDuplicate() {
	if s.duplicateBusy.Get() {
		return
	}
	sess := s.inspectorSession()
	source := s.duplicateSource
	target := strings.TrimSpace(s.duplicateDraft.Get())
	if sess == nil || source == "" {
		return
	}
	if target == "" {
		s.duplicateErr.Set("Enter a target key name.")
		return
	}
	if target == source {
		s.duplicateErr.Set("The target name must differ from the source key.")
		return
	}
	s.duplicateErr.Set("")
	s.duplicateBusy.Set(true)
	profile := s.selectedID.Peek()
	go func() {
		ctx, cancel := context.WithTimeout(sess.Context(), 15*time.Second)
		defer cancel()
		err := sess.DuplicateKey(ctx, source, target)
		s.Post(func() {
			s.duplicateBusy.Set(false)
			if s.selectedID.Peek() != profile {
				return
			}
			if err != nil {
				s.duplicateErr.Set(err.Error())
				return
			}
			s.duplicateOpen.Set(false)
			s.logf("duplicated %s to %s", source, target)
			s.BrowserRefresh()
			s.OpenKeyRow(redisdb.KeyRow{Name: target})
		})
	}()
}

// --- views -----------------------------------------------------------------

// importPanel is the preview / result sheet for import.
func importPanel(st *State) {
	ui.Show(func() bool { return st.importOpen.Get() }, func() {
		ui.Box().Style(s.Of(
			s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0),
			s.Align(s.Center), s.Justify(s.Center),
			s.Background(appPalette.cardShade),
		)).Children(func() {
			ui.Column().Style(s.Of(
				s.Width(func() float32 {
					w := ui.Current().Size().Peek().Width - 80
					if w < 460 {
						w = 460
					}
					if w > 720 {
						w = 720
					}
					return w
				}),
				s.Height(func() float32 {
					h := ui.Current().Size().Peek().Height - 100
					if h < 360 {
						h = 360
					}
					if h > 600 {
						h = 600
					}
					return h
				}),
				s.Background(appPalette.bg),
				s.Radius(radiusSheet),
				s.Shadow(s.BoxShadow{Y: 12, Blur: 44, Color: appPalette.cardShade}),
				s.Overflow(s.Clip),
			)).Role(ui.RoleDialog).Label("Import keys").Children(func() {
				ui.Row().Style(s.Of(
					s.Width(s.Fill), s.Height(44), s.Padding(0, 14, 0, 14),
					s.Align(s.Center), s.Gap(10),
				)).Children(func() {
					ui.Text("Import keys").Style(s.Of(
						s.FontSize(15), s.FontWeight(s.Semibold), s.Grow(1),
					))
					ui.Show(func() bool { return !st.importBusy.Get() }, func() {
						iconButton(iconX, 13, "Close import", st.CancelImport)
					})
				})
				hairline(false)
				ui.Show(func() bool { return st.importErr.Get() != "" && !st.importDone.Get() }, func() {
					ui.Column().Style(s.Of(
						s.Width(s.Fill), s.Padding(16, 14), s.Gap(10),
					)).Children(func() {
						ui.Text("This file cannot be imported").Style(s.Of(
							s.FontSize(fontUI), s.FontWeight(s.Semibold), s.TextColor(dangerColor),
						))
						ui.Text(st.importErr).Style(s.Of(
							s.FontSize(fontSmall), s.TextColor(appPalette.muted),
						))
						ui.Text("No keys were written.").Style(s.Of(
							s.FontSize(fontFine), s.TextColor(appPalette.faint),
						))
						ui.Row().Children(func() {
							ui.Spacer().Style(s.Grow(1))
							quietButton("Close", st.CancelImport)
						})
					})
				})
				ui.Show(func() bool { return st.importErr.Get() == "" && !st.importDone.Get() }, func() {
					importPreview(st)
				})
				ui.Show(func() bool { return st.importDone.Get() }, func() {
					importSummary(st)
				})
			})
		})
	})
}

func importPreview(st *State) {
	items := st.importPlan.Get()
	collisions := 0
	for _, it := range items {
		if it.Exists {
			collisions++
		}
	}
	ui.Column().Style(s.Of(
		s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Gap(8), s.Padding(12, 14, 12, 14),
	)).Children(func() {
		ui.Text(func() string {
			label := fmt.Sprintf("%d %s in %s", len(items), plural(int64(len(items)), "key"), filepath.Base(st.importFile.Get()))
			if collisions > 0 {
				label += fmt.Sprintf(" · %d already exist", collisions)
			}
			return label
		}).Style(s.Of(s.FontSize(fontSmall), s.TextColor(appPalette.muted)))
		ui.Text("Export files can contain sensitive values. Nothing is written until you confirm.").Style(s.Of(
			s.FontSize(fontFine), s.TextColor(appPalette.faint),
		))
		ui.ScrollView().Style(s.Of(s.Width(s.Fill), s.Grow(1), s.MinHeight(0))).Children(func() {
			ui.Column().Style(s.Of(s.Width(s.Fill), s.Gap(2))).Children(func() {
				for _, it := range items {
					importPlanRow(it)
				}
			})
		})
		ui.Row().Style(s.Of(s.Width(s.Fill), s.Align(s.Center), s.Gap(8))).Children(func() {
			ui.Switch(st.importOverwrite, "").Label("Overwrite existing keys")
			ui.Text("Existing keys are skipped unless overwriting is on.").Style(s.Of(
				s.FontSize(fontFine), s.TextColor(appPalette.faint),
			))
		})
		errorLine(func() string { return st.importErr.Get() })
		ui.Row().Style(s.Of(s.Width(s.Fill), s.Align(s.Center), s.Gap(8))).Children(func() {
			ui.Show(func() bool { return st.importBusy.Get() }, func() {
				ui.Spinner().Style(s.Height(12))
				ui.Text("Importing…").Style(s.Of(s.FontSize(fontFine), s.TextColor(appPalette.muted)))
			})
			ui.Spacer().Style(s.Grow(1))
			ui.Show(func() bool { return !st.importBusy.Get() }, func() {
				quietButton("Cancel", st.CancelImport)
				primaryButton("Import", st.ConfirmImport)
			})
		})
	})
}

func importPlanRow(it redisdb.ImportPlanItem) {
	ui.Row().Style(s.Of(
		s.Width(s.Fill), s.Height(24), s.Padding(0, 6, 0, 6),
		s.Align(s.Center), s.Gap(8), s.Radius(radiusCtl),
		s.Hover(s.Background(appPalette.hover)),
	)).Children(func() {
		ui.Text(it.Key).Style(s.Of(
			s.Font("monospace"), s.FontSize(fontSmall), s.TextColor(appPalette.text),
			s.Grow(1), s.MinWidth(0), s.NoWrap(true), s.Ellipsis("…"),
		))
		typePill(func() string { return it.Type })
		ui.Text(importTTLLabel(it.TTLMS)).Style(s.Of(
			s.Font("monospace"), s.FontSize(fontFine), s.TextColor(appPalette.faint),
		))
		if it.Exists {
			ui.Text("exists").Style(s.Of(
				s.FontSize(fontFine), s.TextColor(dangerColor),
			))
		}
	})
}

func importTTLLabel(ttl *int64) string {
	if ttl == nil || *ttl < 0 {
		return "∞"
	}
	d := time.Duration(*ttl) * time.Millisecond
	if d < time.Second {
		return fmt.Sprintf("%dms TTL", *ttl)
	}
	if d < time.Minute {
		return fmt.Sprintf("%ds TTL", int64(d.Seconds()))
	}
	if d < time.Hour {
		return fmt.Sprintf("%dm TTL", int64(d.Minutes()))
	}
	return fmt.Sprintf("%dh TTL", int64(d.Hours()))
}

func importSummary(st *State) {
	res := st.importResult.Get()
	ui.Column().Style(s.Of(
		s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Gap(8), s.Padding(12, 14, 12, 14),
	)).Children(func() {
		ui.Text(fmt.Sprintf("Imported %d · Skipped %d · Failed %d", res.Imported, res.Skipped, res.Failed)).Style(s.Of(
			s.FontSize(fontUI), s.FontWeight(s.Semibold), s.TextColor(appPalette.text),
		))
		ui.Show(func() bool { return len(res.Items) > 0 }, func() {
			ui.ScrollView().Style(s.Of(s.Width(s.Fill), s.Grow(1), s.MinHeight(0))).Children(func() {
				ui.Column().Style(s.Of(s.Width(s.Fill), s.Gap(2))).Children(func() {
					for _, it := range res.Items {
						ui.Row().Style(s.Of(
							s.Width(s.Fill), s.Height(24), s.Padding(0, 6, 0, 6),
							s.Align(s.Center), s.Gap(8),
						)).Children(func() {
							ui.Text(it.Key).Style(s.Of(
								s.Font("monospace"), s.FontSize(fontSmall), s.TextColor(appPalette.text),
								s.Grow(1), s.MinWidth(0), s.NoWrap(true), s.Ellipsis("…"),
							))
							typePill(func() string { return it.Type })
							ui.Text(func() string {
								if it.Reason != "" {
									return it.Status + " — " + it.Reason
								}
								return it.Status
							}).Style(s.Of(
								s.FontSize(fontFine),
								s.TextColor(func() s.Color {
									if it.Status == "failed" {
										return dangerColor
									}
									return appPalette.muted
								}),
								s.NoWrap(true), s.MaxWidth(320),
							))
						})
					}
				})
			})
		})
		ui.Row().Style(s.Of(s.Width(s.Fill), s.Align(s.Center), s.Gap(8))).Children(func() {
			ui.Spacer().Style(s.Grow(1))
			primaryButton("Done", st.CancelImport)
		})
	})
}

// duplicateDialog is the single-key duplicate prompt.
func duplicateDialog(st *State) {
	ui.Show(func() bool { return st.duplicateOpen.Get() }, func() {
		ui.Box().Style(s.Of(
			s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0),
			s.Align(s.Center), s.Justify(s.Center),
			s.Background(appPalette.cardShade),
		)).Children(func() {
			ui.Column().Style(s.Of(
				s.Width(420), s.Background(appPalette.bg),
				s.Radius(radiusSheet),
				s.Shadow(s.BoxShadow{Y: 10, Blur: 40, Color: appPalette.cardShade}),
				s.Padding(18), s.Gap(12),
			)).Role(ui.RoleDialog).Label("Duplicate key").Children(func() {
				ui.Row().Style(s.Of(s.Width(s.Fill), s.Align(s.Center), s.Gap(8))).Children(func() {
					ui.Text("Duplicate key").Style(s.Of(
						s.FontSize(15), s.FontWeight(s.Semibold), s.Grow(1),
					))
					ui.Show(func() bool { return !st.duplicateBusy.Get() }, func() {
						iconButton(iconX, 13, "Close duplicate prompt", st.CancelDuplicate)
					})
				})
				ui.Text(func() string { return "Copy " + st.duplicateSource + " to a new key." }).Style(s.Of(
					s.Font("monospace"), s.FontSize(fontSmall), s.TextColor(appPalette.muted),
					s.NoWrap(true), s.Ellipsis("…"),
				))
				ui.Field("Target key name", func() {
					ui.TextInput(st.duplicateDraft).OnSubmit(st.ConfirmDuplicate).
						Style(s.Height(28))
				}).Description("COPY preserves type, value, TTL and encoding; streams and JSON keys copy too.")
				errorLine(func() string { return st.duplicateErr.Get() })
				ui.Row().Style(s.Of(s.Width(s.Fill), s.Align(s.Center), s.Gap(8))).Children(func() {
					ui.Show(func() bool { return st.duplicateBusy.Get() }, func() {
						ui.Spinner().Style(s.Height(12))
						ui.Text("Duplicating…").Style(s.Of(s.FontSize(fontFine), s.TextColor(appPalette.muted)))
					})
					ui.Spacer().Style(s.Grow(1))
					ui.Show(func() bool { return !st.duplicateBusy.Get() }, func() {
						quietButton("Cancel", st.CancelDuplicate)
						primaryButton("Duplicate", st.ConfirmDuplicate)
					})
				})
			})
		})
	})
}
