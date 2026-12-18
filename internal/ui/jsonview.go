package ui

// JSON tree view for the string inspector (v0.2): JSON mode offers a
// Pretty / Tree toggle; the tree is read-only and collapsible.

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// SetStringJSONView switches the JSON mode between the pretty editor and
// the read-only tree.
func (s *State) SetStringJSONView(view string) {
	if view != "pretty" && view != "tree" {
		return
	}
	s.stringJSON.Set(view)
}

func (s *State) jsonNodeExpanded(path string) bool {
	v, ok := s.stringTree.Get()[path]
	if !ok {
		return true
	}
	return v
}

func (s *State) toggleJSONNode(path string) {
	expanded := s.jsonNodeExpanded(path)
	cur := s.stringTree.Peek()
	next := make(map[string]bool, len(cur)+1)
	for k, v := range cur {
		next[k] = v
	}
	next[path] = !expanded
	s.stringTree.Set(next)
}

// jsonTreeView parses the string value and renders the collapsible tree.
func jsonTreeView(st *State) {
	raw := st.inspectorWin.Get().String
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.UseNumber()
	var root any
	if err := dec.Decode(&root); err != nil {
		emptyState("Invalid JSON", err.Error(), nil)
		return
	}
	ui.ScrollView().Style(s.Of(
		s.Width(s.Fill), s.Grow(1), s.MinHeight(0),
		s.Padding(8, 12, 12, 12),
	)).Children(func() {
		ui.Column().Style(s.Of(s.Width(s.Fill), s.Gap(2))).Children(func() {
			jsonTreeNode(st, root, "", "$", 0)
		})
	})
}

func jsonTreeNode(st *State, v any, key, path string, depth int) {
	switch node := v.(type) {
	case map[string]any:
		keys := make([]string, 0, len(node))
		for k := range node {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		jsonBranch(st, key, path, depth, "{", "}", len(node), func() {
			for i, k := range keys {
				jsonTreeNode(st, node[k], k, fmt.Sprintf("%s.%s", path, k), depth+1)
				_ = i
			}
		})
	case []any:
		jsonBranch(st, key, path, depth, "[", "]", len(node), func() {
			for i, item := range node {
				jsonTreeNode(st, item, fmt.Sprintf("%d", i), fmt.Sprintf("%s[%d]", path, i), depth+1)
			}
		})
	default:
		jsonScalarRow(key, node, depth)
	}
}

func jsonBranch(st *State, key, path string, depth int, open, close string, count int, children func()) {
	expanded := func() bool { return st.jsonNodeExpanded(path) }
	row := ui.Row().Style(s.Of(
		s.Width(s.Fill), s.Height(22),
		s.PaddingStart(float32(depth)*14),
		s.Align(s.Center), s.Gap(4),
		s.Hover(s.Background(appPalette.hover)),
		s.Radius(4),
	))
	if count > 0 {
		row.OnClick(func() { st.toggleJSONNode(path) })
	}
	row.Children(func() {
		if count > 0 {
			ui.Text(func() string {
				if expanded() {
					return "▾"
				}
				return "▸"
			}).Style(s.Of(
				s.FontSize(fontFine), s.TextColor(appPalette.faint), s.Width(12),
			))
		} else {
			ui.Box().Style(s.Width(12))
		}
		if key != "" {
			ui.Text(key).Style(s.Of(
				s.Font("monospace"), s.FontSize(fontMono),
				s.FontWeight(s.Medium), s.TextColor(appPalette.text),
			))
			ui.Text(":").Style(s.Of(
				s.Font("monospace"), s.FontSize(fontMono), s.TextColor(appPalette.faint),
			))
		}
		ui.Text(fmt.Sprintf("%s %d %s", open, count, close)).Style(s.Of(
			s.Font("monospace"), s.FontSize(fontFine), s.TextColor(appPalette.faint),
		))
	})
	if count == 0 {
		return
	}
	ui.Show(func() bool { return expanded() }, func() {
		ui.Column().Style(s.Of(s.Width(s.Fill), s.Gap(2))).Children(children)
	})
}

func jsonScalarRow(key string, v any, depth int) {
	var text string
	color := appPalette.text
	switch val := v.(type) {
	case nil:
		text = "null"
		color = appPalette.faint
	case string:
		text = fmt.Sprintf("%q", val)
	case json.Number:
		text = val.String()
		color = appPalette.accent
	case bool:
		text = fmt.Sprintf("%t", val)
		color = appPalette.accent
	default:
		text = fmt.Sprintf("%v", val)
	}
	ui.Row().Style(s.Of(
		s.Width(s.Fill), s.Height(22),
		s.PaddingStart(float32(depth)*14+16),
		s.Align(s.Center), s.Gap(4),
	)).Children(func() {
		if key != "" {
			ui.Text(key).Style(s.Of(
				s.Font("monospace"), s.FontSize(fontMono),
				s.FontWeight(s.Medium), s.TextColor(appPalette.text),
			))
			ui.Text(":").Style(s.Of(
				s.Font("monospace"), s.FontSize(fontMono), s.TextColor(appPalette.faint),
			))
		}
		ui.Text(text).Style(s.Of(
			s.Font("monospace"), s.FontSize(fontMono), s.TextColor(color),
			s.NoWrap(true),
		))
	})
}
