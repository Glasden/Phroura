package view

import (
	"path"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"phroura/internal/textsafe"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

// The file browser as a tree (§9.11.5), from Browse.Dir: folders open in
// place, read as they open. A narrow column has no room for sizes and times,
// which a row's tooltip tells instead.

// browseRowKind is what a row of the tree is.
type browseRowKind int

const (
	browseRowEntry   browseRowKind = iota
	browseRowLoading               // a folder's listing, loading for more than 300 ms
	browseRowProblem               // why a folder has no listing
	browseRowEmpty                 // a folder without entries
	browseRowMore                  // a folder with more entries than listed
	// browseRowEdit is the name being typed (Browse.Edit): a new entry's,
	// first in its folder, or in place of the entry renamed, whose entry
	// it keeps.
	browseRowEdit
)

// browseRow is one row of the tree.
type browseRow struct {
	kind browseRowKind
	// key is the row's identity in the list, its path from Browse.Dir.
	key string
	// path is an entry's absolute path, the folder's for the other kinds.
	path   string
	entry  Entry
	depth  int
	open   bool // an entry: a folder showing its entries
	parent int  // the row of the folder it lies in, -1 at the top
	state  BrowseState
	more   int // browseRowMore: how many are not listed
}

// browseRowHidden reports whether the browser hides e: hidden and ignored
// ones while it hides them, and at the top, those whose names lack the
// filter.
func browseRowHidden(b *Browse, e Entry, top bool) bool {
	return b.HideHidden && e.Hidden || b.HideIgnored && e.Ignored ||
		top && b.Filter != "" && !strings.Contains(strings.ToLower(e.Name), strings.ToLower(b.Filter))
}

// browseTreeRows lists the rows of the tree: the entries of Dir and of the
// open folders under it.
func browseTreeRows(b *Browse) []browseRow {
	rows := make([]browseRow, 0, len(b.Entries))
	// adding puts the row of a new entry's name first in its folder dir.
	adding := func(dir string, depth, parent int) bool {
		if browseEditIn(b, dir) == nil {
			return false
		}
		rows = append(rows, browseRow{kind: browseRowEdit, key: "\x00edit", path: dir, depth: depth, parent: parent})
		return true
	}
	var walk func(dir string, entries []Entry, depth, parent int)
	walk = func(dir string, entries []Entry, depth, parent int) {
		for _, e := range entries {
			p := path.Join(dir, e.Name)
			renaming := browseRenaming(b, p)
			// The entry whose new name is typed shows whatever is hidden.
			if browseRowHidden(b, e, depth == 0) && !renaming {
				continue
			}
			open := e.Dir && b.Expanded[p]
			key := relPath(p, b.Dir)
			at := len(rows)
			rows = append(rows, browseRow{key: key, path: p, entry: e, depth: depth, open: open, parent: parent})
			if renaming {
				rows[at].kind = browseRowEdit
			}
			if !open {
				continue
			}
			note := browseRow{path: p, depth: depth + 1, parent: at}
			sub := b.Subdirs[p]
			added := adding(p, depth+1, at)
			switch {
			case sub == nil || sub.State == BrowseLoading:
				// Nothing for the first 300 ms, lest it flash.
				if sub != nil && sub.Skeleton {
					note.kind, note.key = browseRowLoading, "\x00loading/"+key
					rows = append(rows, note)
				}
			case sub.State != BrowseLoaded:
				note.kind, note.key, note.state = browseRowProblem, "\x00problem/"+key, sub.State
				rows = append(rows, note)
			case sub.Total == 0 && len(sub.Entries) == 0:
				// Not "empty" under the name of what is about to be in it.
				if !added {
					note.kind, note.key = browseRowEmpty, "\x00empty/"+key
					rows = append(rows, note)
				}
			default:
				walk(p, sub.Entries, depth+1, at)
				if sub.Total > len(sub.Entries) {
					note.kind, note.key, note.more = browseRowMore, "\x00more/"+key, sub.Total-len(sub.Entries)
					rows = append(rows, note)
				}
			}
		}
	}
	adding(b.Dir, 0, -1)
	walk(b.Dir, b.Entries, 0, -1)
	return rows
}

// browseRowAt returns the row showing absolute path p, -1 for none.
func browseRowAt(rows []browseRow, p string) int {
	for i, r := range rows {
		if r.kind == browseRowEntry && r.path == p {
			return i
		}
	}
	return -1
}

// browseTreeReveal chooses the path the app wants chosen once its row shows,
// as Reveal in file browser does (§9.11.3), showing it even hidden or
// filtered out: it returns the rows, and the row it chose, -1 for none. The
// listings on the way may still be loading: it waits for them. It gives up on
// a path gone from them.
func browseTreeReveal(b *Browse, rows []browseRow) ([]browseRow, int) {
	want := b.TreeSelect
	if want == "" {
		return rows, -1
	}
	if !within(want, b.Dir) || want == b.Dir {
		b.TreeSelect = ""
		return rows, -1
	}
	at := browseRowAt(rows, want)
	if at < 0 {
		dir, entries := b.Dir, b.Entries
		for _, name := range strings.Split(relPath(want, b.Dir), "/") {
			e, ok := entryNamed(entries, name)
			if !ok {
				b.TreeSelect = ""
				return rows, -1
			}
			if e.Hidden && b.HideHidden {
				b.HideHidden = false
			}
			if e.Ignored && b.HideIgnored {
				b.HideIgnored = false
			}
			if dir == b.Dir && browseRowHidden(b, e, true) {
				b.Filter = ""
			}
			dir = path.Join(dir, name)
			if dir == want {
				break
			}
			sub := b.Subdirs[dir]
			if sub == nil || sub.State == BrowseLoading {
				return rows, -1
			}
			if sub.State != BrowseLoaded {
				b.TreeSelect = ""
				return rows, -1
			}
			entries = sub.Entries
		}
		rows = browseTreeRows(b)
		if at = browseRowAt(rows, want); at < 0 {
			return rows, -1
		}
	}
	b.TreeSelect, b.Select, b.TreeCursor = "", "", want
	return rows, at
}

// browseCursor returns the row of the cursor, -1 for none. A folder closing
// around it moves it to the folder, with the focus it had.
func browseCursor(b *Browse, rows []browseRow, st *browseState) int {
	if b.TreeCursor == "" {
		return -1
	}
	cur := browseRowAt(rows, b.TreeCursor)
	for p := b.TreeCursor; cur < 0 && p != b.Dir && within(p, b.Dir); {
		p = path.Dir(p)
		cur = browseRowAt(rows, p)
	}
	switch {
	case cur < 0:
		b.TreeCursor = ""
	case rows[cur].path != b.TreeCursor:
		b.TreeCursor = rows[cur].path
		st.follow = st.follow || st.focusIn
	}
	return cur
}

// entryNamed returns the entry named name.
func entryNamed(entries []Entry, name string) (Entry, bool) {
	for _, e := range entries {
		if e.Name == name {
			return e, true
		}
	}
	return Entry{}, false
}

// browseTree builds a directory listed, as a tree: the banners and filter of
// browseList, the rows and the footer. ↑ ↓ move the cursor, Enter opens a file
// and opens or closes a folder, → opens a folder or goes to its first entry,
// ← closes it or goes to the folder it lies in, Backspace goes up a level; a
// click does as Enter, a secondary click opens a row's menu (§9.16).
func browseTree(c *ui.Context, t *theme.Tokens, m *Model, id string, b *Browse, st *browseState) {
	rows, revealed := browseTreeReveal(b, browseTreeRows(b))
	filter := browseBanners(c, t, m, id, b)
	if revealed >= 0 {
		st.active = true
		st.list.ScrollTo(revealed, ui.Center)
	}
	cur := browseCursor(b, rows, st)
	// The selection (ADR-0059) is of the entries listed: pickAt is where a
	// row is among them, -1 for a row that is no entry.
	var picks []pickedRow
	pickAt := make([]int, len(rows))
	for i, r := range rows {
		pickAt[i] = -1
		if r.kind == browseRowEntry {
			pickAt[i] = len(picks)
			picks = append(picks, pickedRow{r.path, r.entry})
		}
	}
	b.prunePicks(picks)
	cursorPath := ""
	if cur >= 0 && st.active {
		cursorPath = rows[cur].path
	}
	// While a name is typed (ADR-0059), the keys are its field's.
	editing := b.Edit != nil
	if st.editFocus && !editing {
		st.follow = true
	}
	st.editFocus = false
	act := func(k ActionKind, p string) { m.do(Action{Kind: k, Tab: id, Path: p}) }
	toggle := func(r browseRow) {
		if r.open {
			act(DoBrowseCollapse, r.path)
		} else {
			act(DoBrowseExpand, r.path)
		}
		c.Invalidate()
	}
	activate := func(r browseRow) {
		if r.entry.Dir {
			toggle(r)
		} else {
			act(DoBrowseOpen, r.path)
		}
	}
	moveTo := func(k int, focus bool) {
		if k < 0 || k >= len(rows) {
			return
		}
		cur = k
		b.TreeCursor, st.active = rows[k].path, true
		st.follow = st.follow || focus
		st.list.ScrollIntoView(k)
	}
	// step moves to the next row the keys stop on, d being the way.
	step := func(d int, focus bool) {
		if cur < 0 {
			d = 1
		}
		for k := cur + d; k >= 0 && k < len(rows); k += d {
			if rows[k].kind == browseRowEntry {
				moveTo(k, focus)
				return
			}
		}
	}
	if filter.Valid() {
		// The filter's field moves the cursor too, and Enter acts on its
		// entry, the first one listed before the keys moved it.
		down, up := filter.Shortcut(0, ui.KeyDown), filter.Shortcut(0, ui.KeyUp)
		switch {
		case down:
			step(1, false)
		case up:
			step(-1, false)
		case filter.Submitted() && len(rows) > 0:
			activate(rows[max(cur, 0)])
		}
	}
	if len(rows) == 0 {
		browseEmptyZone(c, t, m, id, b)
		browseOpLine(c, t, m, id, b)
		return
	}
	body := ui.Column(c.Key("rows")).Grow(1).Shrink(1).MinHeight(0)
	var down, up, first, last, enter, back, right, left, rename, remove bool
	var moreDown, moreUp, all, none, paste bool
	if !editing {
		down, up = body.Shortcut(0, ui.KeyDown), body.Shortcut(0, ui.KeyUp)
		first, last = body.Shortcut(0, ui.KeyHome), body.Shortcut(0, ui.KeyEnd)
		enter, back = body.Shortcut(0, ui.KeyEnter), body.Shortcut(0, ui.KeyBackspace)
		right, left = body.Shortcut(0, ui.KeyRight), body.Shortcut(0, ui.KeyLeft)
		rename, remove = body.Shortcut(0, ui.KeyF2), body.Shortcut(0, ui.KeyDelete)
		moreDown, moreUp = body.Shortcut(ui.Shift, ui.KeyDown), body.Shortcut(ui.Shift, ui.KeyUp)
		all, paste = body.Shortcut(ui.Ctrl, ui.KeyA), body.Shortcut(ui.Ctrl, ui.KeyV)
		// Esc is the selection's only while there is one.
		none = len(b.Picked) > 0 && body.Shortcut(0, ui.KeyEscape)
	}
	if down || up || first || last {
		// The keys alone choose one row.
		b.ClearPicks()
	}
	switch {
	case moreDown, moreUp:
		d := 1
		if moreUp {
			d = -1
		}
		step(d, true)
		if cur >= 0 && pickAt[cur] >= 0 {
			b.pickRange(picks, pickAt[cur], cursorPath)
		}
	case all:
		b.pickAll(picks)
	case none:
		b.ClearPicks()
	case paste:
		// Into the folder the cursor is in, the one shown without one.
		dir := b.Dir
		if cur >= 0 && st.active {
			dir = path.Dir(rows[cur].path)
			if rows[cur].kind == browseRowEntry && rows[cur].entry.Dir && rows[cur].open {
				dir = rows[cur].path
			}
		}
		act(DoBrowsePaste, dir)
	case down:
		step(1, true)
	case up:
		step(-1, true)
	case first:
		cur = -1
		step(1, true)
	case last:
		cur = len(rows)
		step(-1, true)
	case enter:
		if r := rows[max(cur, 0)]; r.kind == browseRowEntry {
			activate(r)
		}
	case back:
		if b.Dir != "/" && b.Dir != "" {
			act(DoBrowseGo, path.Dir(b.Dir))
		}
	case rename && cur >= 0 && st.active && len(b.Picked) <= 1:
		act(DoBrowseRename, rows[cur].path)
	case remove && len(b.Picked) > 0:
		items := b.pickItems(picks)
		m.do(Action{Kind: DoBrowseRemoveAsk, Tab: id, Items: &items})
	case remove && cur >= 0 && st.active:
		askRemove(m, id, rows[cur].path, rows[cur].entry)
	case right && cur >= 0 && rows[cur].entry.Dir:
		switch r := rows[cur]; {
		case !r.open:
			toggle(r)
		case cur+1 < len(rows) && rows[cur+1].parent == cur && rows[cur+1].kind == browseRowEntry:
			moveTo(cur+1, true)
		}
	case left && cur >= 0:
		switch r := rows[cur]; {
		case r.open:
			toggle(r)
		case r.parent >= 0:
			moveTo(r.parent, true)
		}
	}
	// One stop of Tab: the cursor's row takes the focus, the first entry
	// while the cursor's is not listed.
	stop := cur
	if stop < 0 {
		for i, r := range rows {
			if r.kind == browseRowEntry {
				stop = i
				break
			}
		}
	}
	// What the selection's menu and bar act on, as listed now.
	var batch []BrowseItem
	if len(b.Picked) > 1 {
		batch = b.pickItems(picks)
	}
	// Files of this computer dragged over the rows go into the folder shown,
	// over a folder's row into it.
	over := browseDrop(m, id, body, b.Dir)
	st.list.Key = func(i int) any { return rows[i].key }
	// Where the name is typed, by what is listed: the list builds only the
	// rows in sight.
	editAt := slices.IndexFunc(rows, func(r browseRow) bool { return r.kind == browseRowEdit })
	if editAt >= 0 && !b.Edit.asked {
		st.list.ScrollIntoView(editAt)
	}
	body.Children(func() {
		ui.List(c, &st.list, len(rows), func(i int) {
			r := rows[i]
			if r.kind == browseRowEdit {
				height := t.Height.Compact
				look := browseEditLook{height: height, style: t.Type.Small, icon: t.Icon.Small, gap: theme.Space(1.5), pad: theme.Space(1.5)}
				browseEditRow(c, t, m, id, b, st, look, func() { treeLead(c, t, r.depth, height, false, false) })
				return
			}
			if r.kind != browseRowEntry {
				browseTreeNote(c, t, m, id, r)
				return
			}
			row := browseTreeEntry(c, t, r, i == stop, i == cur && st.active || b.Picked[r.path], st)
			if row.Clicked() {
				// With Ctrl or Shift the click selects; alone it opens.
				chose := b.pickClick(picks, pickAt[i], row.ClickModifiers(), cursorPath)
				b.TreeCursor, st.active, st.follow = r.path, true, true
				if !chose {
					activate(r)
				}
			}
			if row.RightClicked() {
				// The menu acts on the row it opened on, which shows chosen,
				// or on the selection the row is of.
				if !b.Picked[r.path] {
					b.ClearPicks()
				}
				b.TreeCursor, st.active = r.path, true
			}
			open := r.open
			items, do := entryMenu(c, m, id, b, path.Dir(r.path), r.entry, &open)
			if b.several(r.path) {
				items, do = batchMenu(c, m, id, b, batch)
			}
			if j := widget.ContextMenu(c, row, items); j >= 0 {
				do(j)
			}
			if r.entry.Dir && browseDrop(m, id, row, r.path) {
				row.Background(t.Color.StateActive)
			}
		}).Grow(1).Shrink(1).MinHeight(0).Padding(t.Focus.Room(), listPad).Label(textsafe.Line(path.Base(b.Dir), 64))
		if over {
			browseDropNote(c, t, b.Dir)
		}
	})
	// Under the rows, the folder's own menu.
	if items, do := browseNewItems(c, m, id, b.Dir); true {
		if j := widget.ContextMenu(c, body, items); j >= 0 {
			do(j)
		}
	}
	if editing && editAt < 0 {
		// It has no row, as its folder closed or went.
		act(DoBrowseEditCancel, "")
	}
	st.focusIn = body.FocusWithin()
	browsePickBar(c, t, m, id, b, batch)
	browseOpLine(c, t, m, id, b)
	dirs, changed, n := 0, 0, 0
	for _, r := range rows {
		if r.kind != browseRowEntry {
			continue
		}
		n++
		if r.entry.Dir {
			dirs++
		}
		if gitLetter(r.entry.Git) != 0 || r.entry.Changed {
			changed++
		}
	}
	browseFooter(c, t, b, n, dirs, changed)
}

// browseTreeEntry builds an entry's row: the guides and arrow, its icon, its
// name, muted for a hidden one, and its git status; its size and time are the
// row's tooltip. The row the keys start from takes the focus (stop); the
// cursor's row, chosen, lies on StateActive, as does a row that has the focus.
func browseTreeEntry(c *ui.Context, t *theme.Tokens, r browseRow, stop, chosen bool, st *browseState) ui.Element {
	tx := locales.In(c.Locale())
	e := r.entry
	name := textsafe.Line(e.Name, 200)
	height := t.Height.Compact
	row := ui.Row(c).Height(height).Padding(0, theme.Space(1.5)).AlignItems(ui.Center).
		Radius(t.Radius.Sm).Label(name).Transition(t.Motion.Colors())
	if e.Dir {
		row.Expanded(r.open)
	}
	if when := browseWhen(c, tx, e.Time); e.Dir && when != "" {
		row.Tooltip(when)
	} else if !e.Dir && when != "" {
		row.Tooltip(size(c.Locale(), e.Size) + " · " + when)
	}
	if stop {
		row.Focusable()
		if st.follow {
			row.Focus()
			st.follow = false
		}
	}
	switch {
	case chosen || stop && row.Focused():
		row.Background(t.Color.StateActive)
	case row.Hovered():
		row.Background(t.Color.StateHover)
	}
	nameCol, iconCol := t.Color.Text, t.Color.TextMuted
	switch {
	case e.Hidden || e.Ignored:
		nameCol = t.Color.TextMuted
	case e.Dir:
		iconCol = t.Color.TextSecondary
	}
	row.Children(func() {
		treeLead(c, t, r.depth, height, e.Dir, r.open)
		ui.Row(c).Grow(1).Shrink(1).MinWidth(0).Gap(theme.Space(1.5)).AlignItems(ui.Center).Children(func() {
			ic := entryIcon(e)
			if e.Dir && r.open {
				ic = icons.FolderOpen
			}
			icon(c, ic, t.Icon.Small, iconCol)
			text(c, name, t.Type.Small, nameCol).Grow(1).Shrink(1).MinWidth(0)
			entryGit(c, t, e)
		})
	})
	return row
}

// browseTreeNote builds a row saying what a folder shows in place of its
// entries, or that it has more than listed, which a click goes to.
func browseTreeNote(c *ui.Context, t *theme.Tokens, m *Model, id string, r browseRow) {
	tx := locales.In(c.Locale())
	height := t.Height.Compact
	row := ui.Row(c).Height(height).Padding(0, theme.Space(1.5)).AlignItems(ui.Center).Radius(t.Radius.Sm)
	switch r.kind {
	case browseRowLoading:
		row.Label(tx.FileLoading())
	case browseRowMore:
		row.Label(tx.BrowseTreeMore(r.more))
		if row.Clicked() {
			m.do(Action{Kind: DoBrowseGo, Tab: id, Path: r.path})
		}
		if row.Hovered() {
			row.Background(t.Color.StateHover)
		}
	}
	row.Children(func() {
		treeLead(c, t, r.depth, height, false, false)
		switch r.kind {
		case browseRowLoading:
			bar := theme.Space(2.5)
			ui.Box(c).Size(theme.Space(24), bar).Shrink(1).MinWidth(0).Radius(bar / 2).Background(t.Color.StateHover)
		case browseRowEmpty:
			text(c, tx.BrowseEmpty(), t.Type.Small, t.Color.TextMuted).Shrink(1).MinWidth(0)
		case browseRowMore:
			text(c, tx.BrowseTreeMore(r.more), t.Type.Small, t.Color.TextSecondary).Shrink(1).MinWidth(0)
		case browseRowProblem:
			s := tx.BrowseFailed()
			switch r.state {
			case BrowseNoPermission:
				s = tx.BrowseNoPermission()
			case BrowseNotFound:
				s = tx.BrowseNotFound()
			}
			text(c, s, t.Type.Small, t.Color.TextMuted).Shrink(1).MinWidth(0)
		}
	})
}
