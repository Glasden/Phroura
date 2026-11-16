package view

import (
	"path"
	"strings"

	"github.com/egoist/mygo/ui"

	"phroura/internal/textsafe"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

// The file browser's selection (§9.11.5, ADR-0059): several entries chosen
// for the writes that take several. The list and the tree share it; each
// gives its entries as they are listed, top to bottom.

// pickedRow is an entry as the list or the tree lists it.
type pickedRow struct {
	path  string
	entry Entry
}

// prunePicks drops from the selection what rows no longer lists: an entry
// that went, was filtered out, or whose folder closed is not acted on
// unseen.
func (b *Browse) prunePicks(rows []pickedRow) {
	if len(b.Picked) == 0 {
		return
	}
	listed := make(map[string]bool, len(rows))
	for _, r := range rows {
		listed[r.path] = true
	}
	for p := range b.Picked {
		if !listed[p] {
			delete(b.Picked, p)
		}
	}
}

// ClearPicks empties the selection.
func (b *Browse) ClearPicks() {
	clear(b.Picked)
	b.pickAnchor = ""
}

func pickIndex(rows []pickedRow, p string) int {
	for i, r := range rows {
		if r.path == p {
			return i
		}
	}
	return -1
}

// pickToggle adds the row at i to the selection, or takes it out, as
// Ctrl+click does. The cursor's row, chosen before by a plain click or
// the keys, is part of what is added to.
func (b *Browse) pickToggle(rows []pickedRow, i int, cursor string) {
	if i < 0 || i >= len(rows) {
		return
	}
	if b.Picked == nil {
		b.Picked = map[string]bool{}
	}
	if len(b.Picked) == 0 && cursor != "" && cursor != rows[i].path && pickIndex(rows, cursor) >= 0 {
		b.Picked[cursor] = true
	}
	p := rows[i].path
	if b.Picked[p] {
		delete(b.Picked, p)
	} else {
		b.Picked[p] = true
	}
	b.pickAnchor = p
}

// pickRange selects the rows from where the range starts to the row at i,
// as Shift+click and Shift with the arrows do: from the anchor of the last
// click, else from the cursor.
func (b *Browse) pickRange(rows []pickedRow, i int, cursor string) {
	if i < 0 || i >= len(rows) {
		return
	}
	from := pickIndex(rows, b.pickAnchor)
	if from < 0 {
		from = pickIndex(rows, cursor)
	}
	if from < 0 {
		from = i
	}
	b.pickAnchor = rows[from].path
	if b.Picked == nil {
		b.Picked = map[string]bool{}
	}
	clear(b.Picked)
	for k := min(from, i); k <= max(from, i); k++ {
		b.Picked[rows[k].path] = true
	}
}

// pickAll selects every row.
func (b *Browse) pickAll(rows []pickedRow) {
	if b.Picked == nil {
		b.Picked = map[string]bool{}
	}
	for _, r := range rows {
		b.Picked[r.path] = true
	}
}

// pickItems are the selected entries as rows lists them, top to bottom,
// without those inside a selected folder: the folder takes them along.
func (b *Browse) pickItems(rows []pickedRow) []BrowseItem {
	var items []BrowseItem
	for _, r := range rows {
		if !b.Picked[r.path] {
			continue
		}
		inside := false
		for _, it := range items {
			if it.Kind == BrowseItemDir && strings.HasPrefix(r.path, it.Path+"/") {
				inside = true
				break
			}
		}
		if !inside {
			items = append(items, r.entry.Item(r.path))
		}
	}
	return items
}

// several reports whether the menu and the keys of the row at p act on the
// selection: it is selected, with others.
func (b *Browse) several(p string) bool { return len(b.Picked) > 1 && b.Picked[p] }

// pickClick is a click on the row at i with mods held. It reports whether
// the click chose rows, the selection's doing, instead of opening the
// entry.
func (b *Browse) pickClick(rows []pickedRow, i int, mods ui.Modifiers, cursor string) bool {
	switch {
	case mods&ui.Ctrl != 0:
		b.pickToggle(rows, i, cursor)
	case mods&ui.Shift != 0:
		b.pickRange(rows, i, cursor)
	default:
		b.ClearPicks()
		return false
	}
	return true
}

// askDest opens the folder picker for where items go, moved or copied: at
// start, the folder the browser shows.
func (m *Model) askDest(tab string, copying bool, items []BrowseItem, start string) {
	if len(items) == 0 {
		return
	}
	m.forms.pick = dirPick{open: true, follow: true, dest: &pickDest{tab: tab, copying: copying, items: items}}
	m.Picker = nil
	m.do(Action{Kind: DoPickerGo, Path: start})
}

// pickDest is what the folder picker chooses a folder for, opened from
// the file browser: where items are moved or copied.
type pickDest struct {
	tab     string
	copying bool
	items   []BrowseItem
}

// send moves or copies the items into dir.
func (d *pickDest) send(m *Model, dir string) {
	k := DoBrowseMove
	if d.copying {
		k = DoBrowseCopy
	}
	items := d.items
	m.do(Action{Kind: k, Tab: d.tab, Path: dir, Items: &items})
}

// same reports whether dir is where every item already lies: nothing to
// move there.
func (d *pickDest) same(dir string) bool {
	for _, it := range d.items {
		if path.Dir(it.Path) != dir {
			return false
		}
	}
	return true
}

// batchMenu is the menu of the selection, opened on one of its rows: the
// writes that take several, the one that destroys last (§9.16).
func batchMenu(c *ui.Context, m *Model, id string, b *Browse, items []BrowseItem) ([]widget.MenuItem, func(int)) {
	tx := locales.In(c.Locale())
	menu := []widget.MenuItem{
		{Icon: icons.FolderInput, Label: tx.BrowseMoveTo()},
		{Icon: icons.Copy, Label: tx.BrowseCopyTo()},
		{Separator: true},
		{Icon: icons.Copy, Label: tx.BrowseCopyPaths()},
		{Separator: true},
		{Icon: icons.Trash2, Label: tx.BrowseRemove(), Shortcut: "Del", Danger: true},
	}
	return menu, func(i int) {
		switch i {
		case 0:
			m.askDest(id, false, items, b.Dir)
		case 1:
			m.askDest(id, true, items, b.Dir)
		case 3:
			paths := make([]string, len(items))
			for k, it := range items {
				paths[k] = it.Path
			}
			c.WriteClipboard(strings.Join(paths, "\n"))
		case 5:
			m.do(Action{Kind: DoBrowseRemoveAsk, Tab: id, Items: &items})
		}
	}
}

// browsePickBar is the bar under the list while several entries are
// selected (§9.11.5): how many, and what can be done with them. Neutral:
// a selection is the user's own doing (§5.3).
func browsePickBar(c *ui.Context, t *theme.Tokens, m *Model, id string, b *Browse, items []BrowseItem) {
	if len(b.Picked) < 2 {
		return
	}
	tx := locales.In(c.Locale())
	busy := b.Op != nil && b.Op.State == BrowseOpRunning
	ui.Row(c.Key("browse-picked")).Shrink(0).Margin(0, theme.Space(2.5), theme.Space(1.5), theme.Space(2.5)).
		Padding(theme.Space(1), theme.Space(1), theme.Space(1), theme.Space(2.5)).MinHeight(t.Height.Control).Gap(theme.Space(1)).
		AlignItems(ui.Center).Radius(t.Radius.Md).Background(t.Color.Base).Border(1, t.Color.Hairline).Children(func() {
		text(c, tx.BrowsePicked(len(b.Picked)), t.Type.Small, t.Color.Text).FontWeight(theme.Medium).Shrink(0)
		grow(c)
		if widget.Button(c, widget.Ghost, tx.BrowseMoveTo(), widget.Compact(), widget.Disabled(busy)).Shrink(0).Clicked() {
			m.askDest(id, false, items, b.Dir)
		}
		if widget.Button(c, widget.Ghost, tx.BrowseCopyTo(), widget.Compact(), widget.Disabled(busy)).Shrink(0).Clicked() {
			m.askDest(id, true, items, b.Dir)
		}
		if widget.IconButton(c, icons.Trash2, tx.BrowseRemove(), widget.Compact(), widget.Disabled(busy)).Shrink(0).Clicked() {
			m.do(Action{Kind: DoBrowseRemoveAsk, Tab: id, Items: &items})
		}
		if widget.IconButton(c, icons.X, tx.BrowsePickClear(), widget.Compact()).Shrink(0).Clicked() {
			b.ClearPicks()
		}
	})
}

// browseDrop takes the files of this computer dropped on zone, a list of
// the browser's or a folder's row, for folder dir, and reports whether
// files are dragged over it.
func browseDrop(m *Model, id string, zone ui.Element, dir string) bool {
	if files := zone.DroppedFiles(); len(files) > 0 {
		m.do(Action{Kind: DoBrowseDropFiles, Tab: id, Path: dir, Files: &files})
	}
	return zone.FileDragOver()
}

// browseDropNote lies over the list while files are dragged over it: where
// they go.
func browseDropNote(c *ui.Context, t *theme.Tokens, dir string) {
	tx := locales.In(c.Locale())
	ui.Column(c.Key("browse-drop")).Absolute().Top(0).Left(0).Right(0).Bottom(0).Center().IgnoreInput(true).
		Radius(t.Radius.Md).Background(t.Color.StateHover).Border(1, t.Color.Border).Children(func() {
		ui.Row(c).Height(t.Height.Control).Padding(0, theme.Space(3)).Gap(theme.Space(2)).AlignItems(ui.Center).
			Radius(t.Radius.Pill).Background(t.Color.Raised).Border(1, t.Color.Hairline).Shrink(1).MinWidth(0).Children(func() {
			icon(c, icons.Upload, t.Icon.Small, t.Color.TextSecondary)
			text(c, tx.BrowseDropHere(textsafe.Line(path.Base(dir), 40)), t.Type.Small, t.Color.Text).Shrink(1).MinWidth(0)
		})
	})
}
