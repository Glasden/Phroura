package widget

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"phroura/internal/ui/theme"
)

// §2.1: the side panes' widths within their ranges, and the right island,
// then the left column, giving way to keep the terminal island CenterMin
// wide.
func TestPaneWidths(t *testing.T) {
	l := theme.Resolve(true, ui.Preferences{TextScale: 1}, theme.Settings{}).Layout
	for _, tc := range []struct {
		name        string
		st          Panes
		w           float32
		left, right float32
	}{
		{"defaults", Panes{}, 1600, 240, 492},
		{"kept widths", Panes{Left: 300, Right: 600}, 1600, 300, 600},
		{"kept widths clamped", Panes{Left: 999, Right: 100}, 1600, 360, 360},
		{"right at half the window", Panes{Right: 900}, 1600, 240, 800},
		{"right gives way", Panes{}, 1000, 240, 376},
		{"left gives way after right", Panes{}, 900, 200, 360},
		{"both at their minimums", Panes{}, 600, 200, 360},
		{"right hidden", Panes{RightHidden: true}, 600, 224, 0},
		{"left hidden", Panes{LeftHidden: true}, 1000, 0, 492},
		{"both hidden", Panes{LeftHidden: true, RightHidden: true}, 800, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			left, right := paneWidths(l, tc.st, tc.w)
			if left != tc.left || right != tc.right {
				t.Errorf("widths %v, %v; want %v, %v", left, right, tc.left, tc.right)
			}
			center := tc.w - left - right - paneGaps(l, tc.st)
			if center < l.CenterMin && (left > l.Sidebar.Min && !tc.st.LeftHidden || right > l.RightPane.Min && !tc.st.RightHidden) {
				t.Errorf("center %v narrower than %v while a side pane could give way", center, l.CenterMin)
			}
		})
	}
}
