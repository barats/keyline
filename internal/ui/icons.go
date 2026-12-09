package ui

import (
	_ "embed"

	"github.com/egoist/mygo/ui"
)

// Lucide stroke icons, 24×24 viewBox, currentColor. The type glyphs come
// from the existing ui package's set; the shell icons are hand-kept in
// the same style (stroke 2, round caps and joins).
var (
	//go:embed icons/type.svg
	typeSVG []byte
	//go:embed icons/hash.svg
	hashSVG []byte
	//go:embed icons/list.svg
	listSVG []byte
	//go:embed icons/layers.svg
	layersSVG []byte
	//go:embed icons/arrow-down-wide-narrow.svg
	zsetSVG []byte
	//go:embed icons/waves.svg
	streamSVG []byte
	//go:embed icons/key.svg
	keySVG []byte
	//go:embed icons/search.svg
	searchSVG []byte
	//go:embed icons/terminal.svg
	terminalSVG []byte
	//go:embed icons/settings.svg
	settingsSVG []byte
	//go:embed icons/x.svg
	xSVG []byte
	//go:embed icons/refresh.svg
	refreshSVG []byte
	//go:embed icons/chevron-right.svg
	chevronRightSVG []byte
	//go:embed icons/chevron-down.svg
	chevronDownSVG []byte
	//go:embed icons/copy.svg
	copySVG []byte
	//go:embed icons/plus.svg
	plusSVG []byte
	//go:embed icons/pencil.svg
	pencilSVG []byte
	//go:embed icons/plug.svg
	plugSVG []byte
	//go:embed icons/list-tree.svg
	listTreeSVG []byte
	//go:embed icons/rows.svg
	rowsSVG []byte
)

var (
	iconString   = ui.MustParseSVG(typeSVG)
	iconHash     = ui.MustParseSVG(hashSVG)
	iconList     = ui.MustParseSVG(listSVG)
	iconSet      = ui.MustParseSVG(layersSVG)
	iconZSet     = ui.MustParseSVG(zsetSVG)
	iconStream   = ui.MustParseSVG(streamSVG)
	iconKey      = ui.MustParseSVG(keySVG)
	iconSearch   = ui.MustParseSVG(searchSVG)
	iconTerminal = ui.MustParseSVG(terminalSVG)
	iconSettings = ui.MustParseSVG(settingsSVG)
	iconX        = ui.MustParseSVG(xSVG)
	iconRefresh  = ui.MustParseSVG(refreshSVG)
	iconChevronR = ui.MustParseSVG(chevronRightSVG)
	iconChevronD = ui.MustParseSVG(chevronDownSVG)
	iconCopy     = ui.MustParseSVG(copySVG)
	iconPlus     = ui.MustParseSVG(plusSVG)
	iconPencil   = ui.MustParseSVG(pencilSVG)
	iconPlug     = ui.MustParseSVG(plugSVG)
	iconListTree = ui.MustParseSVG(listTreeSVG)
	iconRows     = ui.MustParseSVG(rowsSVG)
)

// typeGlyph maps a Redis type to its icon.
func typeGlyph(redisType string) *ui.SVG {
	switch redisType {
	case "string":
		return iconString
	case "hash":
		return iconHash
	case "list":
		return iconList
	case "set":
		return iconSet
	case "zset":
		return iconZSet
	case "stream":
		return iconStream
	default:
		return iconKey
	}
}
