package ui

import (
	_ "embed"

	"github.com/egoist/mygo/ui"
)

// Lucide type glyphs for Redis key types (Tech_Design §8). Icons parse
// once outside the views and inherit the text color.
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
)

var (
	iconString = ui.MustParseSVG(typeSVG)
	iconHash   = ui.MustParseSVG(hashSVG)
	iconList   = ui.MustParseSVG(listSVG)
	iconSet    = ui.MustParseSVG(layersSVG)
	iconZSet   = ui.MustParseSVG(zsetSVG)
	iconStream = ui.MustParseSVG(streamSVG)
	iconKey    = ui.MustParseSVG(keySVG)
	iconSearch = ui.MustParseSVG(searchSVG)
)

// typeGlyph maps a Redis type to its icon; unknown and not-yet-prefetched
// types show the generic key glyph (ADR 0004 placeholder).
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
