// Package fonts embeds the interface and terminal fonts (docs/DESIGN.md
// §6.1): subsets of Inter 4.1 (400, 500, 600) and JetBrains Mono 2.304
// (400, 700), renamed to theme.SansFamily and theme.MonoFamily so that a
// full Inter or JetBrains Mono the user installed is not shadowed by the
// subset. scripts/fonts/build.py makes the files from the pinned
// releases; OFL.txt is their license and ships with them.
package fonts

import (
	"embed"
	"fmt"
	"sync"

	"github.com/egoist/mygo/ui"

	"glaterm/internal/ui/theme"
)

//go:embed *.ttf OFL.txt
var files embed.FS

// A Face is one embedded font file.
type Face struct {
	Family string // the family it registers under, theme.SansFamily or theme.MonoFamily
	Weight int    // its OS/2 weight class
	File   string // its name in this directory
}

// Faces are the embedded fonts, in the order they register.
var Faces = []Face{
	{theme.SansFamily, 400, "glaterm-sans-regular.ttf"},
	{theme.SansFamily, 500, "glaterm-sans-medium.ttf"},
	{theme.SansFamily, 600, "glaterm-sans-semibold.ttf"},
	{theme.MonoFamily, 400, "glaterm-mono-regular.ttf"},
	{theme.MonoFamily, 700, "glaterm-mono-bold.ttf"},
}

// Data returns the bytes of an embedded font file.
func (f Face) Data() []byte {
	b, err := files.ReadFile(f.File)
	if err != nil {
		panic("fonts: " + err.Error()) // the files are embedded
	}
	return b
}

// License returns the text of the fonts' license, for the About page
// (docs/DESIGN.md §11.2).
func License() string {
	b, err := files.ReadFile("OFL.txt")
	if err != nil {
		panic("fonts: " + err.Error())
	}
	return string(b)
}

var register = sync.OnceValue(func() error {
	for _, f := range Faces {
		if err := ui.RegisterFont(f.Data(), f.Family); err != nil {
			return fmt.Errorf("fonts: register %s: %w", f.File, err)
		}
	}
	return nil
})

// Register registers the embedded fonts with mygo under their families.
// Call it once at startup, before the first window opens; later calls
// return the first call's result. mygo copies the data. It fails on
// Windows before 10 version 1703, where the interface falls back to the
// rest of the theme's font list.
func Register() error { return register() }
