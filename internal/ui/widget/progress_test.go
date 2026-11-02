package widget_test

import (
	"image/color"
	"testing"

	"github.com/egoist/mygo/ui"

	"phroura/internal/ui/theme"
	"phroura/internal/ui/theme/colorx"
	"phroura/internal/ui/uitest"
	"phroura/internal/ui/widget"
)

// The fill covers the given share of the track, held between 0 and 1, and
// a fill just begun is still a pill.
func TestProgress(t *testing.T) {
	const left, top, width, gap = 16, 16, 100, 12
	values := []float64{-1, 0, .01, .5, 1, 2}
	for _, dark := range []bool{false, true} {
		tok := theme.Resolve(dark, ui.Preferences{TextScale: 1}, theme.Settings{})
		tt := uitest.New(t, uitest.Env{Dark: dark, Locale: "en"}, 200, 140, func(c *ui.Context, tok *theme.Tokens) {
			ui.Column(c).Fill().Background(tok.Color.Base).Padding(top, 0, 0, left).Gap(gap).Children(func() {
				for i, v := range values {
					widget.Progress(c.Key(i), width, v)
				}
			})
		})
		img := tt.Image()
		track := colorx.Over(tok.Progress.Track, tok.Color.Base)
		fill := colorx.Over(tok.Progress.Fill, tok.Color.Base)
		at := func(i, x int) color.RGBA {
			return img.RGBAAt(left+x, top+i*(int(tok.Progress.Height)+gap)+int(tok.Progress.Height)/2)
		}
		check := func(i, x int, want ui.Color, what string) {
			t.Helper()
			if got := at(i, x); !near(got, want) {
				t.Errorf("dark %v, value %v, x %d: %v, want the %s %v", dark, values[i], x, got, what, want)
			}
		}
		check(0, 25, track, "track")
		check(1, 25, track, "track")
		check(2, 2, fill, "fill")
		check(2, 25, track, "track")
		check(3, 25, fill, "fill")
		check(3, 75, track, "track")
		check(4, 75, fill, "fill")
		check(5, 75, fill, "fill")
		check(5, width+8, tok.Color.Base, "background")
	}
}
