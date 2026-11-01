package theme

import (
	"sync"

	"github.com/egoist/mygo/plugins/terminal"
)

// Terminal holds what the terminal takes from the theme (docs/DESIGN.md
// §2.1, §5.4).
type Terminal struct {
	Colors TerminalColors
	// Theme is the terminal plugin's theme for this mode. The plugin
	// tells a changed theme by its pointer: the pointer stays the same
	// while the tokens do (Resolve caches them), so pass it every frame
	// without making the plugin apply its palette again.
	Theme *terminal.Theme
	// Font is the family list of terminal.Options.Font.
	Font string
	// Padding is terminal.Options.Padding, a build-time constant.
	Padding terminal.Padding
}

// basePalettes are the plugin's built-in Ghostty themes the terminal
// colors override, looked up once.
var basePalettes = sync.OnceValue(func() [2]terminal.Theme {
	get := func(name string, fallback func() *terminal.Theme) terminal.Theme {
		th, err := terminal.GhosttyTheme(name)
		if err != nil {
			th = fallback()
		}
		return *th
	}
	return [2]terminal.Theme{
		get("Claude Light", terminal.LightTheme),
		get("Claude Dark", terminal.DarkTheme),
	}
})

// terminalTheme returns the plugin theme of the terminal colors: the
// built-in "Claude Dark" or "Claude Light" palette with §5.4's table over
// it. The ANSI colors the table leaves out keep the palette's values.
func terminalTheme(tc TerminalColors, dark bool) *terminal.Theme {
	i := 0
	if dark {
		i = 1
	}
	th := basePalettes()[i] // a copy
	th.Foreground = tc.Foreground
	th.Background = tc.Background
	th.Cursor = tc.Cursor
	th.Selection = tc.Selection
	th.Palette[1] = tc.Red
	th.Palette[2] = tc.Green
	th.Palette[3] = tc.Yellow
	th.Palette[4] = tc.Blue
	th.Palette[5] = tc.Magenta
	th.Palette[6] = tc.Cyan
	th.Palette[8] = tc.BrightBlack
	return &th
}
