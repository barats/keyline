package ui

import "strconv"

// Layout constants shared by the shell's views.

const (
	stripHeight  float32 = 46 // the sidebar's traffic-light strip
	stripH       float32 = 36 // the tab strip
	headerHeight float32 = 48 // the workspace context header
	bottomStripH float32 = 26 // the bottom hairline strip

	// Version is the app version the sidebar footer and About show.
	Version = "0.2.0"
)

func fmtItoa(n int) string {
	return strconv.Itoa(n)
}
