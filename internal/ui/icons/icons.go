// Package icons embeds a subset of Lucide from the pinned lucide-static npm
// release (DESIGN §7.1). LICENSE contains the upstream ISC license and the MIT
// notices for icons derived from Feather. Regenerate with
// python3 scripts/icons/build.py after editing names.txt. SVGs use a 24-unit
// viewBox and stroke-width 1.5; Icon inherits the surrounding text color.
package icons

import (
	"embed"
	"fmt"
	"sync"

	"github.com/egoist/mygo/ui"
)

//go:embed svg/*.svg LICENSE
var files embed.FS

var parsed [len(lucideNames)]struct {
	once sync.Once
	svg  *ui.SVG
}

// String returns the Lucide name, or Name(n) for an invalid value.
func (n Name) String() string {
	if n == 0 || int(n) >= len(lucideNames) {
		return fmt.Sprintf("Name(%d)", uint16(n))
	}
	return lucideNames[n]
}

// SVG returns the shared, lazily parsed SVG. It is safe to call concurrently.
// An invalid Name panics because it cannot identify an embedded icon.
func SVG(n Name) *ui.SVG {
	if n == 0 || int(n) >= len(lucideNames) {
		panic(fmt.Sprintf("icons: invalid %s: no embedded icon", n))
	}
	entry := &parsed[n]
	entry.once.Do(func() {
		data, err := files.ReadFile("svg/" + n.String() + ".svg")
		if err != nil {
			panic("icons: " + err.Error())
		}
		entry.svg, err = ui.ParseSVG(data)
		if err != nil {
			panic(fmt.Sprintf("icons: parse %s: %v", n, err))
		}
	})
	return entry.svg
}

// Icon draws n in the surrounding text color. The caller supplies size from
// its theme's Icon.Small, Icon.Medium or Icon.Large token.
func Icon(c *ui.Context, n Name, size float32) ui.Element {
	return ui.Icon(c, SVG(n)).Size(size, size)
}

// Names returns all icon names in numeric order, in a new slice.
func Names() []Name {
	names := make([]Name, len(lucideNames)-1)
	for i := range names {
		names[i] = Name(i + 1)
	}
	return names
}

// License returns the complete upstream license for the About page.
func License() string {
	data, err := files.ReadFile("LICENSE")
	if err != nil {
		panic("icons: " + err.Error())
	}
	return string(data)
}
