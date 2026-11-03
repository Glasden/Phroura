// Package appicon holds the app icon's SVG sources (docs/DESIGN.md §9.18):
// scripts/appicon/build.py renders them into the executable's icon, and
// the About page shows the idle one.
package appicon

import (
	_ "embed"
	"sync"

	"github.com/egoist/mygo/ui"
)

//go:embed idle.svg
var idle []byte

var parsed = sync.OnceValue(func() *ui.SVG { return ui.MustParseSVG(idle) })

// Idle is the icon as it stands when nothing waits for the user, in its
// own colors, which do not follow the color mode (§9.18).
func Idle() *ui.SVG { return parsed() }
