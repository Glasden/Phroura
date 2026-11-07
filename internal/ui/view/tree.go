package view

import (
	"github.com/egoist/mygo/ui"

	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

// What the two trees of the right island share: the file browser's
// (§9.11.5) and the changed files' (§9.8). ui.Outline does not fit them: it
// shows the row chosen in the accent, which only means "this needs you"
// (§5.3), and a click on a row would not open it.

// treeIndent is what each level of a tree adds, the width of the arrow's
// slot: a guide runs under the arrow of each folder a row lies in.
var treeIndent = theme.Space(4)

// treeLead builds what comes before a row's icon: a guide for each level it
// lies in and the arrow's slot, which holds the arrow of a folder, open or
// closed. height is the row's: the guides of rows one under the other join.
func treeLead(c *ui.Context, t *theme.Tokens, depth int, height float32, folder, open bool) {
	ui.Row(c).Shrink(0).AlignItems(ui.Center).Children(func() {
		for range depth {
			ui.Box(c).Width(treeIndent).Height(height).Shrink(0).Padding(0, 0, 0, treeIndent/2).Children(func() {
				ui.Box(c).Width(1).Height(height).Background(t.Color.Hairline)
			})
		}
		ui.Box(c).Width(treeIndent).Shrink(0).Center().Children(func() {
			switch {
			case folder && open:
				icon(c, icons.ChevronDown, t.Icon.Small, t.Color.TextMuted)
			case folder:
				icon(c, icons.ChevronRight, t.Icon.Small, t.Color.TextMuted)
			}
		})
	})
}

// treeToggle is the button a viewer's header has for showing its files as a
// tree: *on is the setting, the same as the Settings page's switch.
func treeToggle(c *ui.Context, t *theme.Tokens, on *bool) {
	b := widget.IconButton(c, icons.ListTree, locales.In(c.Locale()).PreviewTree(), widget.Compact()).Checked(*on).Shrink(0)
	if *on {
		b.Background(t.Color.StateActive).TextColor(t.Color.Text)
	}
	if b.Clicked() {
		*on = !*on
	}
}
