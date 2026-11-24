package app

import (
	"regexp"
	"strconv"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"

	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
)

// lineSuffix is the :line or :line:col mygo leaves at the end of a path
// it finds in the terminal.
var lineSuffix = regexp.MustCompile(`:(\d{1,9})(?::\d{1,9})?$`)

// linkTip shows "Ctrl+click to open", with the line a path goes to, under
// the link Ctrl is held over in the terminal (DESIGN §9.12), into slot,
// the terminal's. mygo finds links only while Ctrl is held, and gives no
// pointer cell without it, so the tip waits for Ctrl until mygo says more
// (DESIGN §13). Links the app discards get no tip.
func linkTip(c *ui.Context, slot ui.Element, term *terminal.Terminal) {
	link, isPath, at := term.HoveredLink()
	if link == "" {
		return
	}
	kind, _ := classifyLink(link)
	// mygo takes a file: URL for a web address; it opens as a path.
	_, fileURL := fileURLText(link)
	if kind == linkDiscard || (kind == linkPath && !fileURL) != isPath {
		return
	}
	tx := locales.In(c.Locale())
	tip := tx.LinkTip()
	if m := lineSuffix.FindStringSubmatch(link); isPath && m != nil {
		if n, err := strconv.Atoi(m[1]); err == nil && n > 0 {
			tip = tx.LinkTipLine(n)
		}
	}
	t := theme.Of(c)
	x := at.X
	if w := slot.Bounds().W; w > 0 {
		// Room for the tip at the right edge; it is never wider than this.
		x = max(0, min(x, w-theme.Space(60)))
	}
	t.Elevation.Pop.Apply(ui.Row(c.Key("link-tip")).Absolute().Left(x).Top(at.Y+at.H+theme.Space(1)).PassThrough().
		Height(t.Height.Chip+theme.Space(1)).Padding(0, theme.Space(2)).AlignItems(ui.Center).Radius(t.Radius.Md).
		Background(t.Color.Overlay).Border(1, t.Color.Hairline)).Children(func() {
		ui.Text(c, tip).SingleLine().FontSize(t.Type.Caption.Size).TextColor(t.Color.TextSecondary)
	})
}
