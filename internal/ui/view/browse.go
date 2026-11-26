package view

import (
	"cmp"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/proto"
	"phroura/internal/textsafe"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

// The file browser (§9.11.5): a session's project directory, read-only,
// one level at a time. What it lists comes from the server: names are
// made safe for display (internal/textsafe), and the paths it sends are
// joined with path, never path/filepath (AGENTS.md invariant 1).

// browseState is a file browser's state from frame to frame, the view's
// own besides the fields of Browse it owns. It lives while the tab shows.
type browseState struct {
	list ui.ListState
	seen bool
	dir  string // the directory the cursor and the filter are for
	// active: a click, a key or the app's Select chose the cursor's row in
	// dir, which then lies on StateActive; before that, only while it has
	// the focus.
	active bool
	// follow gives the cursor's row the focus as it is built: the keys
	// moved the cursor, a click chose it, or the directory changed under
	// the focus. focusIn tells that the rows had the focus in the last
	// frame.
	follow, focusIn bool
	more            bool // the More menu
	newMenu         bool // the New menu
	details         bool // the details of a server without SFTP
	crumbs          crumbFold
	// editFocus tells that the field of the name being typed (Browse.Edit)
	// had the focus in the last frame: as the name is taken or left, the
	// focus goes back to the rows.
	editFocus bool
}

type browseKey struct{}

// The list's columns (§9.11.5): the icon is Icon.Medium wide, the name
// takes the rest.
var (
	colGit  = theme.Space(3.5)
	colSize = theme.Space(14.5)
	colTime = theme.Space(22)
	colGap  = theme.Space(2.5)
	// rowPad is a row's padding inside the list's, the columns' header
	// lines up with: listPad + rowPad from the island's edge.
	rowPad  = theme.Space(2.5)
	listPad = theme.Space(1.5)
)

// browseView builds the file browser of the right island's tab id
// (§9.11.5): the path and the header's buttons, the working tree's
// banner, the entries, and the footer; or why there are none.
func browseView(c *ui.Context, t *theme.Tokens, m *Model, id string, b *Browse) {
	root := ui.Column(c).Grow(1).Shrink(1).MinHeight(0)
	st := ui.Local(root, browseKey{}, func() browseState { return browseState{} })
	if st.seen && st.dir != b.Dir {
		// Another directory: the cursor and the filter start over, and the
		// focus the rows had goes to the new ones.
		b.Cursor, b.Filter, b.TreeCursor = 0, "", ""
		b.ClearPicks()
		st.active, st.details = false, false
		st.follow = st.follow || st.focusIn
		st.crumbs.menu = false
		st.list.ScrollTo(0, ui.Start)
	}
	st.seen, st.dir = true, b.Dir
	root.Children(func() {
		browseHeader(c, t, m, id, b, st)
		switch b.State {
		case BrowseLoading:
			// Nothing for the first 300 ms, lest it flash (§9.11.5).
			if b.Skeleton {
				browseSkeleton(c, t)
			}
		case BrowseLoaded:
			if m.Settings.BrowseTree {
				browseTree(c, t, m, id, b, st)
			} else {
				browseList(c, t, m, id, b, st)
			}
		default:
			browseProblem(c, t, m, id, b, st)
		}
		browseDialogs(c, t, m, id, b)
	})
}

// browseHeader is the browser's header (§9.11.5): the path, then Go to
// the terminal's folder, Refresh and More, whose menu hides or shows
// hidden files.
func browseHeader(c *ui.Context, t *theme.Tokens, m *Model, id string, b *Browse, st *browseState) {
	tx := locales.In(c.Locale())
	ui.Row(c).Height(theme.Space(9)).Shrink(0).Padding(0, theme.Space(1.5), 0, theme.Space(1)).Gap(theme.Space(.5)).
		AlignItems(ui.Center).Children(func() {
		crumbBar(c, t, browseCrumbs(m, b), &st.crumbs, func(p string) {
			m.do(Action{Kind: DoBrowseGo, Tab: id, Path: p})
		})
		browseNewButton(c, t, m, id, b, st)
		if widget.IconButton(c, icons.SquareTerminal, tx.BrowseTermDir(), widget.Compact()).Shrink(0).Clicked() {
			m.do(Action{Kind: DoBrowseTermDir, Tab: id})
		}
		if widget.IconButton(c, icons.RotateCw, tx.BrowseRefresh(), widget.Compact()).Shrink(0).Clicked() {
			m.do(Action{Kind: DoBrowseRefresh, Tab: id})
		}
		// In a row of its own, always there: what follows keeps its identity
		// as the folder comes in and out of a repository.
		ui.Row(c).Shrink(0).Children(func() {
			if b.Git != nil && widget.IconButton(c, icons.GitCompare, tx.BrowseOpenGit(), widget.Compact()).Shrink(0).Clicked() {
				m.do(Action{Kind: DoBrowseChanges, Tab: id})
			}
		})
		treeToggle(c, t, &m.Settings.BrowseTree)
		more := widget.IconButton(c, icons.Ellipsis, tx.BrowseMore(), widget.Compact()).Shrink(0)
		if st.more {
			more.Background(t.Color.StateActive).TextColor(t.Color.Text)
		}
		if more.Clicked() {
			st.more = !st.more
		}
		hidden := widget.MenuItem{Icon: icons.EyeOff, Label: tx.BrowseHideHidden()}
		if b.HideHidden {
			hidden = widget.MenuItem{Icon: icons.Eye, Label: tx.BrowseShowHidden()}
		}
		ignored := widget.MenuItem{Icon: icons.EyeOff, Label: tx.BrowseHideIgnored()}
		if b.HideIgnored {
			ignored = widget.MenuItem{Icon: icons.Eye, Label: tx.BrowseShowIgnored()}
		}
		items := []widget.MenuItem{hidden, ignored}
		if m.Settings.BrowseTree && len(b.Expanded) > 0 {
			items = append(items, widget.MenuItem{Icon: icons.ChevronsDownUp, Label: tx.BrowseCollapseAll()})
		}
		switch widget.Menu(c, more, &st.more, items) {
		case 0:
			b.HideHidden = !b.HideHidden
		case 1:
			b.HideIgnored = !b.HideIgnored
		case 2:
			m.do(Action{Kind: DoBrowseCollapseAll, Tab: id})
		}
	})
}

// crumb is one step of a path bar: its name, made safe, and its absolute
// path on the server.
type crumb struct {
	label string
	path  string
	home  bool // the "~" crumb
	// git marks the project's directory in a repository.
	git bool
}

// browseCrumbs is the browser's path (§9.11.5): inside the project, "~"
// then the project's name and the folders under it; outside it, the full
// path, from "~" under the home directory, else from "/".
func browseCrumbs(m *Model, b *Browse) []crumb {
	var cs []crumb
	switch {
	case b.Root != "" && within(b.Dir, b.Root):
		// The way out of the project: "~", or "/" for one outside home,
		// lest "~" pass it off as under home.
		switch {
		case b.Home == "" || b.Root == b.Home || b.Root == "/":
		case within(b.Root, b.Home):
			cs = append(cs, crumb{label: "~", path: b.Home, home: true})
		default:
			cs = append(cs, crumb{label: "/", path: "/"})
		}
		cs = append(cs, crumb{label: browseProject(m, b), path: b.Root, home: b.Root == b.Home, git: b.Git != nil})
		cs = appendCrumbs(cs, b.Root, b.Dir)
	default:
		cs = pathCrumbs(b.Home, b.Dir)
	}
	return cs
}

// pathCrumbs is dir's path from "~" when it is under home, else from "/".
func pathCrumbs(home, dir string) []crumb {
	if home != "" && within(dir, home) {
		return appendCrumbs([]crumb{{label: "~", path: home, home: true}}, home, dir)
	}
	return appendCrumbs([]crumb{{label: "/", path: "/"}}, "/", dir)
}

// appendCrumbs appends a crumb for each folder from base, exclusive, to
// dir, inclusive.
func appendCrumbs(cs []crumb, base, dir string) []crumb {
	p := base
	for _, seg := range strings.Split(relPath(dir, base), "/") {
		if seg == "" {
			continue
		}
		p = path.Join(p, seg)
		cs = append(cs, crumb{label: textsafe.Line(seg, 64), path: p})
	}
	return cs
}

// within reports whether p is dir or lies under it.
func within(p, dir string) bool {
	return p == dir || strings.HasPrefix(p, strings.TrimSuffix(dir, "/")+"/")
}

// relPath is p from dir, which it lies within: "" for dir itself.
func relPath(p, dir string) string {
	if p == dir {
		return ""
	}
	return strings.TrimPrefix(p, strings.TrimSuffix(dir, "/")+"/")
}

// tilde writes p from "~" when it lies within home.
func tilde(home, p string) string {
	if home == "" || !within(p, home) {
		return p
	}
	if r := relPath(p, home); r != "" {
		return "~/" + r
	}
	return "~"
}

// browseProject is the name of the browser's project: its group's, else
// its directory's last element, made safe.
func browseProject(m *Model, b *Browse) string {
	for _, g := range m.Groups {
		if !g.Other && g.Dir == b.Root && g.Project != "" {
			return textsafe.Line(cmp.Or(g.Label, g.Project), 64)
		}
	}
	if b.Root == b.Home {
		return "~"
	}
	return textsafe.Line(path.Base(b.Root), 64)
}

// crumbFold is a path bar's state from frame to frame: the menu of the
// crumbs folded into "…", and the width its crumbs were folded for.
type crumbFold struct {
	menu       bool
	navW       float32
	winW, winH float32
}

// crumbBar builds a path bar of cs, which takes the room its row leaves:
// a click on a crumb but the last, where the user is, goes to its path.
// Where the crumbs do not fit, those after the first fold into "…", from
// the left, whose menu lists them (§9.11.5).
func crumbBar(c *ui.Context, t *theme.Tokens, cs []crumb, st *crumbFold, goTo func(path string)) {
	tx := locales.In(c.Locale())
	room := t.Focus.Room()
	nav := ui.Row(c).Grow(1).Shrink(1).MinWidth(0).Padding(room).Gap(theme.Space(.25)).AlignItems(ui.Center).Clip()
	// The crumbs fold for the width the bar had in the last frame; a frame
	// more follows as it or the window changes, to fold them for the new
	// one.
	avail := nav.LayoutBounds().W - 2*room
	ww, wh := c.Size()
	if avail != st.navW || ww != st.winW || wh != st.winH {
		st.navW, st.winW, st.winH = avail, ww, wh
		c.Invalidate()
	}
	folded := foldCrumbs(c, t, cs, avail)
	if folded == 0 {
		st.menu = false
	}
	nav.Children(func() {
		for i := 0; i < len(cs); i++ {
			if i > 0 {
				icon(c, icons.ChevronRight, t.Icon.Small, t.Color.TextMuted)
			}
			if i == 1 && folded > 0 {
				b := crumbButton(c.Key("fold"), t, crumb{label: "…"}).Label(tx.BrowseFolded())
				if b.Clicked() {
					st.menu = !st.menu
				}
				items := make([]widget.MenuItem, folded)
				for k := range items {
					items[k] = widget.MenuItem{Icon: icons.Folder, Label: cs[1+k].label}
				}
				if k := widget.Menu(c, b, &st.menu, items); k >= 0 {
					goTo(cs[1+k].path)
				}
				i += folded - 1
				continue
			}
			cr := cs[i]
			if i == len(cs)-1 {
				// Where the user is: no link. It gives way last.
				ui.Row(c.Key("here")).Height(t.Height.Compact).Shrink(1).MinWidth(0).Padding(0, theme.Space(1.5)).
					Gap(theme.Space(1.25)).AlignItems(ui.Center).TextColor(t.Color.Text).Children(func() {
					if cr.git {
						icons.Icon(c, icons.GitBranch, t.Icon.Small).Shrink(0)
					}
					text(c, cr.label, t.Type.Label, t.Color.Text).Shrink(1).MinWidth(0)
				})
				continue
			}
			b := crumbButton(c.Key("crumb-"+cr.path), t, cr)
			if cr.home {
				b.Label(tx.BrowseHome())
			}
			if b.Clicked() {
				goTo(cr.path)
			}
		}
	})
}

// crumbButton builds a crumb that is a link: TextSecondary, "~" muted,
// brightening as hovered.
func crumbButton(c *ui.Context, t *theme.Tokens, cr crumb) ui.Element {
	b := ui.ButtonBase(c).Height(t.Height.Compact).Shrink(0).Padding(0, theme.Space(1.5)).Gap(theme.Space(1.25)).
		Radius(t.Radius.Sm).AlignItems(ui.Center).Label(cr.label).Transition(t.Motion.Colors())
	col := t.Color.TextSecondary
	if cr.home && cr.label == "~" {
		col = t.Color.TextMuted
	}
	if b.Hovered() {
		b.Background(t.Color.StateHover)
		col = t.Color.Text
	}
	b.TextColor(col).Children(func() {
		if cr.git {
			icons.Icon(c, icons.GitBranch, t.Icon.Small).Shrink(0)
		}
		text(c, cr.label, t.Type.Label, col).FontWeight(t.Type.Body.Weight)
	})
	return b
}

// foldCrumbs returns how many crumbs after the first fold into "…" for
// cs to fit avail DIPs: none where they fit or the width is unknown.
func foldCrumbs(c *ui.Context, t *theme.Tokens, cs []crumb, avail float32) int {
	if avail <= 0 || len(cs) <= 2 {
		return 0
	}
	sep := t.Icon.Small + 2*theme.Space(.25)
	widths := make([]float32, len(cs))
	total := sep * float32(len(cs)-1)
	for i, cr := range cs {
		widths[i] = crumbWidth(c, t, cr, i == len(cs)-1)
		total += widths[i]
	}
	folded := 0
	for total > avail && folded < len(cs)-2 {
		if folded == 0 {
			total += crumbWidth(c, t, crumb{label: "…"}, false) + sep
		}
		total -= widths[1+folded] + sep
		folded++
	}
	return folded
}

// crumbWidth is how wide crumbButton draws cr, or the last crumb when
// last is set.
func crumbWidth(c *ui.Context, t *theme.Tokens, cr crumb, last bool) float32 {
	weight := t.Type.Body.Weight
	if last {
		weight = t.Type.Label.Weight
	}
	w, _ := c.MeasureText(0, ui.Span{Text: cr.label, Font: t.Font.UI, Size: t.Type.Label.Size, Weight: weight})
	w += 2 * theme.Space(1.5)
	if cr.git {
		w += t.Icon.Small + theme.Space(1.25)
	}
	return w
}

// browseProblem is what the browser shows for a directory it could not
// list (§9.15): no permission or gone, with Back to the project; no SFTP
// on the server, with its details; anything else, with Retry.
func browseProblem(c *ui.Context, t *theme.Tokens, m *Model, id string, b *Browse, st *browseState) {
	tx := locales.In(c.Locale())
	// Short enough for one line in the island: elided, not wrapped too.
	where := textsafe.MiddlePath(tilde(b.Home, b.Dir), 44)
	action, do := "", func() {}
	if b.Root != "" && b.Dir != b.Root {
		action = tx.BrowseBackTo(browseProject(m, b))
		do = func() { m.do(Action{Kind: DoBrowseGo, Tab: id, Path: b.Root}) }
	}
	ui.Column(c.Key("problem")).Grow(1).Shrink(1).MinHeight(0).Children(func() {
		switch b.State {
		case BrowseNoPermission:
			empty(c, t, icons.Lock, tx.BrowseNoPermission(), where, action, do)
		case BrowseNotFound:
			empty(c, t, icons.FolderSearch, tx.BrowseNotFound(), where, action, do)
		case BrowseNoSFTP:
			// Details shows the app's words for what went wrong, in place.
			desc, action := "", ""
			switch {
			case st.details:
				desc = textsafe.Line(b.Failure, 300)
			case b.Failure != "":
				action = tx.ConnDetails()
			}
			empty(c, t, icons.Info, tx.FileNoSFTP(), desc, action, func() { st.details = true })
		default:
			empty(c, t, icons.TriangleAlert, tx.BrowseFailed(), textsafe.Line(b.Failure, 200), tx.FileRetry(), func() {
				m.do(Action{Kind: DoBrowseRefresh, Tab: id})
			})
		}
	})
}

// browseSkeleton is three rows standing in for the entries while they load
// for more than 300 ms (§9.11.5).
func browseSkeleton(c *ui.Context, t *theme.Tokens) {
	tx := locales.In(c.Locale())
	bar := theme.Space(2.5)
	ui.Column(c.Key("skeleton")).Shrink(0).Padding(t.Focus.Room(), listPad).Label(tx.FileLoading()).Children(func() {
		for i, w := range []float32{.55, .72, .4} {
			ui.Row(c.Key(i)).Height(t.Height.Control).Padding(0, rowPad).Gap(colGap).AlignItems(ui.Center).Children(func() {
				ui.Box(c).Width(t.Icon.Medium).Shrink(0).Center().Children(func() {
					ui.Box(c).Size(t.Icon.Small, t.Icon.Small).Radius(t.Radius.Xs).Background(t.Color.StateHover)
				})
				ui.Row(c).Grow(1).Shrink(1).MinWidth(0).Children(func() {
					ui.Box(c).Height(bar).Grow(w).Radius(bar / 2).Background(t.Color.StateHover)
					ui.Box(c).Grow(1 - w)
				})
				ui.Box(c).Size(theme.Space(8.5), bar).Shrink(0).Radius(bar / 2).Background(t.Color.StateHover)
			})
		}
	})
}

// browseShown returns the indices of the entries the browser lists:
// hidden and ignored ones while it hides them, and those whose names hold
// the filter.
func browseShown(b *Browse) []int {
	filter := strings.ToLower(b.Filter)
	shown := make([]int, 0, len(b.Entries))
	for i, e := range b.Entries {
		if b.HideHidden && e.Hidden || b.HideIgnored && e.Ignored || filter != "" && !strings.Contains(strings.ToLower(e.Name), filter) {
			continue
		}
		shown = append(shown, i)
	}
	return shown
}

// browseList builds a directory listed (§9.11.5): the working tree's
// banner, the banner of another worktree's changes, the banner of a directory
// with more entries than listed and its filter, the columns' names, the
// entries and the footer. ↑ ↓ move the cursor, Enter opens its entry,
// Backspace goes up a level; a click opens an entry, a secondary click its
// menu (§9.16).
func browseList(c *ui.Context, t *theme.Tokens, m *Model, id string, b *Browse, st *browseState) {
	if b.Cursor < 0 || b.Cursor >= len(b.Entries) {
		b.Cursor = 0
	}
	// The app's choice, as Reveal in file browser makes it (§9.11.3): the
	// entry shows, even hidden or filtered out, and is chosen.
	reveal := false
	if b.Select != "" {
		for k, e := range b.Entries {
			if e.Name != b.Select {
				continue
			}
			if e.Hidden && b.HideHidden {
				b.HideHidden = false
			}
			if e.Ignored && b.HideIgnored {
				b.HideIgnored = false
			}
			if b.Filter != "" && !strings.Contains(strings.ToLower(e.Name), strings.ToLower(b.Filter)) {
				b.Filter = ""
			}
			b.Cursor, st.active, reveal = k, true, true
			break
		}
		b.Select, b.TreeSelect = "", ""
	}
	filter := browseBanners(c, t, m, id, b)
	shown := browseShown(b)
	cur := indexOf(shown, b.Cursor)
	// The selection (ADR-0059) is of the entries listed.
	picks := make([]pickedRow, len(shown))
	for i, k := range shown {
		picks[i] = pickedRow{path.Join(b.Dir, b.Entries[k].Name), b.Entries[k]}
	}
	b.prunePicks(picks)
	cursorPath := ""
	if cur >= 0 && st.active {
		cursorPath = picks[cur].path
	}
	// The name being typed (ADR-0059): a new entry's row leads the list, a
	// renamed entry's takes its place. While it is typed, the keys are the
	// field's.
	off := 0
	if browseEditIn(b, b.Dir) != nil {
		off = 1
	}
	editing := b.Edit != nil
	if st.editFocus && !editing {
		st.follow = true
	}
	st.editFocus = false
	if reveal && cur >= 0 {
		st.list.ScrollTo(cur+off, ui.Center)
	}
	open := func(e Entry) {
		m.do(Action{Kind: DoBrowseOpen, Tab: id, Path: path.Join(b.Dir, e.Name)})
	}
	moveTo := func(k int, focus bool) {
		if len(shown) == 0 {
			return
		}
		cur = max(0, min(k, len(shown)-1))
		b.Cursor, st.active = shown[cur], true
		st.follow = st.follow || focus
		st.list.ScrollIntoView(cur + off)
	}
	step := func(d int, focus bool) {
		if cur < 0 {
			moveTo(0, focus)
		} else {
			moveTo(cur+d, focus)
		}
	}
	if filter.Valid() {
		// The filter's field moves the cursor too, and Enter opens its
		// entry, the first one listed before the keys moved it.
		down, up := filter.Shortcut(0, ui.KeyDown), filter.Shortcut(0, ui.KeyUp)
		switch {
		case down:
			step(1, false)
		case up:
			step(-1, false)
		case filter.Submitted() && len(shown) > 0:
			open(b.Entries[shown[max(cur, 0)]])
		}
	}
	if len(shown) == 0 && off == 0 {
		browseEmptyZone(c, t, m, id, b)
		browseOpLine(c, t, m, id, b)
		return
	}
	columnNames(c, t)
	body := ui.Column(c.Key("rows")).Grow(1).Shrink(1).MinHeight(0)
	// The rows' keys, asked of their column so that they are known before
	// the rows are built: the row the cursor moves to takes the focus in
	// the same frame. None while a name is typed.
	var down, up, first, last, enter, back, rename, remove bool
	var moreDown, moreUp, all, none, paste bool
	if !editing {
		down, up = body.Shortcut(0, ui.KeyDown), body.Shortcut(0, ui.KeyUp)
		first, last = body.Shortcut(0, ui.KeyHome), body.Shortcut(0, ui.KeyEnd)
		enter, back = body.Shortcut(0, ui.KeyEnter), body.Shortcut(0, ui.KeyBackspace)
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
		if cur >= 0 {
			b.pickRange(picks, cur, cursorPath)
		}
	case all:
		b.pickAll(picks)
	case none:
		b.ClearPicks()
	case paste:
		m.do(Action{Kind: DoBrowsePaste, Tab: id, Path: b.Dir})
	case down:
		step(1, true)
	case up:
		step(-1, true)
	case first:
		moveTo(0, true)
	case last:
		moveTo(len(shown)-1, true)
	case enter && len(shown) > 0:
		open(b.Entries[shown[max(cur, 0)]])
	case back:
		if b.Dir != "/" && b.Dir != "" {
			m.do(Action{Kind: DoBrowseGo, Tab: id, Path: path.Dir(b.Dir)})
		}
	case rename && cur >= 0 && st.active && len(b.Picked) <= 1:
		m.do(Action{Kind: DoBrowseRename, Tab: id, Path: path.Join(b.Dir, b.Entries[shown[cur]].Name)})
	case remove && len(b.Picked) > 0:
		items := b.pickItems(picks)
		m.do(Action{Kind: DoBrowseRemoveAsk, Tab: id, Items: &items})
	case remove && cur >= 0 && st.active:
		e := b.Entries[shown[cur]]
		askRemove(m, id, path.Join(b.Dir, e.Name), e)
	}
	// What the selection's menu and bar act on, as listed now.
	var batch []BrowseItem
	if len(b.Picked) > 1 {
		batch = b.pickItems(picks)
	}
	// Files of this computer dragged over the rows go into the folder shown,
	// over a folder's row into it.
	over := browseDrop(m, id, body, b.Dir)
	// One stop of Tab: the cursor's row takes the focus, the first row
	// while the cursor's is not listed.
	stop := max(cur, 0)
	look := browseEditLook{height: t.Height.Control, style: t.Type.Body, icon: t.Icon.Medium, gap: colGap, pad: rowPad}
	st.list.Key = func(i int) any {
		if i < off {
			return browseEditKey{}
		}
		return b.Entries[shown[i-off]].Name
	}
	// Where the name is typed, by what is listed: the list builds only the
	// rows in sight.
	editAt := off - 1
	if editing && off == 0 {
		editAt = slices.IndexFunc(shown, func(k int) bool { return browseRenaming(b, path.Join(b.Dir, b.Entries[k].Name)) })
	}
	if editAt >= 0 && !b.Edit.asked {
		st.list.ScrollIntoView(editAt)
	}
	body.Children(func() {
		ui.List(c, &st.list, len(shown)+off, func(i int) {
			if i < off {
				browseEditRow(c, t, m, id, b, st, look, nil)
				return
			}
			i -= off
			k := shown[i]
			e := b.Entries[k]
			if browseRenaming(b, path.Join(b.Dir, e.Name)) {
				browseEditRow(c, t, m, id, b, st, look, nil)
				return
			}
			full := picks[i].path
			row := entryRow(c, t, b, e, i == stop, i == cur && st.active || b.Picked[full], st)
			if row.Clicked() {
				// With Ctrl or Shift the click selects; alone it opens.
				chose := b.pickClick(picks, i, row.ClickModifiers(), cursorPath)
				b.Cursor, st.active, st.follow = k, true, true
				if !chose {
					open(e)
				}
			}
			if row.RightClicked() {
				// The menu acts on the row it opened on, which shows chosen,
				// or on the selection the row is of.
				if !b.Picked[full] {
					b.ClearPicks()
				}
				b.Cursor, st.active = k, true
			}
			items, act := entryMenu(c, m, id, b, b.Dir, e, nil)
			if b.several(full) {
				items, act = batchMenu(c, m, id, b, batch)
			}
			if j := widget.ContextMenu(c, row, items); j >= 0 {
				act(j)
			}
			if e.Dir && browseDrop(m, id, row, full) {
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
		// It has no row, as the entry went or is filtered out.
		m.do(Action{Kind: DoBrowseEditCancel, Tab: id})
	}
	st.focusIn = body.FocusWithin()
	browsePickBar(c, t, m, id, b, batch)
	browseOpLine(c, t, m, id, b)
	dirs, changed := 0, 0
	for _, k := range shown {
		e := b.Entries[k]
		if e.Dir {
			dirs++
		}
		if gitLetter(e.Git) != 0 || e.Changed {
			changed++
		}
	}
	browseFooter(c, t, b, len(shown), dirs, changed)
}

// browseBanners builds what lies over a directory's entries, as a list or a
// tree (§9.11.5): the working tree's banner, the banner of another worktree's
// changes, and the banner of a directory with more entries than listed, whose
// filter it returns. A clean tree has nothing to tell: Git still says it is a
// repository. The banners come and go as the server tells, the keys keeping
// the filter and its focus in place.
func browseBanners(c *ui.Context, t *theme.Tokens, m *Model, id string, b *Browse) ui.Element {
	if b.Git != nil && b.Git.Changes > 0 {
		gitBanner(c.Key("git-banner"), t, m, id, b.Git)
	}
	if b.OtherWorktree != nil {
		otherWorktreeBanner(c.Key("worktree-banner"), t, m, id, b)
	}
	var filter ui.Element
	if b.Total > len(b.Entries) {
		filter = tooManyBanner(c.Key("too-many-banner"), t, b)
	}
	return filter
}

// browseEmptyZone is a folder listing nothing: it still takes the files
// dropped on it, and has the folder's own menu.
func browseEmptyZone(c *ui.Context, t *theme.Tokens, m *Model, id string, b *Browse) {
	zone := ui.Column(c.Key("empty-zone")).Grow(1).Shrink(1).MinHeight(0)
	over := browseDrop(m, id, zone, b.Dir)
	zone.Children(func() {
		browseEmpty(c, t, b)
		if over {
			browseDropNote(c, t, b.Dir)
		}
	})
	if b.State != BrowseLoaded {
		return
	}
	if items, do := browseNewItems(c, m, id, b.Dir); true {
		if j := widget.ContextMenu(c, zone, items); j >= 0 {
			do(j)
		}
	}
}

// browseEmpty is what a directory shows without a row to list: nothing
// matches the filter, all is hidden, or it is empty.
func browseEmpty(c *ui.Context, t *theme.Tokens, b *Browse) {
	tx := locales.In(c.Locale())
	ui.Column(c.Key("empty")).Grow(1).Shrink(1).MinHeight(0).Children(func() {
		switch {
		case b.Filter != "":
			empty(c, t, icons.SearchX, tx.BrowseNoMatch(), "", "", nil)
		case len(b.Entries) > 0:
			// All hidden: not empty, and one click shows them.
			show := tx.BrowseShowHidden()
			if !b.HideHidden {
				show = tx.BrowseShowIgnored()
			}
			empty(c, t, icons.EyeOff, "", "", show, func() { b.HideHidden, b.HideIgnored = false, false })
		default:
			empty(c, t, icons.Folder, tx.BrowseEmpty(), "", "", nil)
		}
	})
}

// entryRow builds an entry's row: its icon, its name, muted for a hidden
// one, its git status, size and time. The row the keys start from takes
// the focus (stop); the cursor's row, chosen, lies on StateActive, as
// does a row that has the focus.
func entryRow(c *ui.Context, t *theme.Tokens, b *Browse, e Entry, stop, chosen bool, st *browseState) ui.Element {
	tx := locales.In(c.Locale())
	name := textsafe.Line(e.Name, 200)
	row := ui.Row(c).Height(t.Height.Control).Padding(0, rowPad).Gap(colGap).AlignItems(ui.Center).
		Radius(t.Radius.Md).Label(name).Transition(t.Motion.Colors())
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
		ui.Box(c).Width(t.Icon.Medium).Shrink(0).Center().Children(func() {
			icon(c, entryIcon(e), t.Icon.Medium, iconCol)
		})
		text(c, name, t.Type.Body, nameCol).Grow(1).Shrink(1).MinWidth(0)
		entryGit(c, t, e)
		sz := ""
		if !e.Dir {
			sz = size(c.Locale(), e.Size)
		}
		mono(c, t, sz, t.Type.Caption, t.Color.TextMuted).Width(colSize).Shrink(0).TextAlign(ui.End)
		// Tabular figures, which line up as monospace ones, in the UI's
		// font, in which "12 minutes ago" fits the column.
		text(c, browseWhen(c, tx, e.Time), t.Type.Caption, t.Color.TextMuted).FontFeatures(t.Type.Tabular...).
			Width(colTime).Shrink(0).TextAlign(ui.End)
	})
	return row
}

// entryGit is an entry's cell of its git status: its letter, or a dot for a
// folder with changes inside. Status colors alone, never the accent: an agent
// changing a file is nothing the user must see to (§5.3).
func entryGit(c *ui.Context, t *theme.Tokens, e Entry) {
	g := ui.Box(c).Width(colGit).Shrink(0).Center()
	g.Children(func() {
		switch letter := gitLetter(e.Git); {
		case letter != 0:
			mono(c, t, string(rune(letter)), t.Type.Caption, statusColor(t, letter)).FontWeight(theme.Medium)
		case e.Changed:
			g.Tooltip(locales.In(c.Locale()).BrowseChangedInside())
			dot(c, theme.Space(1.25), t.Color.Warning)
		}
	})
}

// gitLetter is s when it is a status letter git.changes reports, else 0.
func gitLetter(s byte) byte {
	if strings.IndexByte("MADR?", s) >= 0 && s != 0 {
		return s
	}
	return 0
}

// entryIcon is an entry's icon, by its kind and extension.
func entryIcon(e Entry) icons.Name {
	switch {
	case e.Dir:
		return icons.Folder
	case e.Link:
		return icons.Link
	}
	switch ext := strings.ToLower(path.Ext(e.Name)); ext {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".bmp", ".ico", ".avif":
		return icons.Image
	case ".json", ".jsonc", ".json5", ".jsonl", ".lock":
		return icons.FileJson
	case ".md", ".markdown", ".txt", ".log", ".rst", ".csv", ".ini", ".conf", ".cfg", ".env", ".example":
		return icons.FileText
	case ".go", ".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs", ".svelte", ".vue", ".py", ".rb", ".rs",
		".java", ".kt", ".c", ".h", ".cc", ".cpp", ".hpp", ".cs", ".php", ".sh", ".bash", ".zsh", ".fish",
		".html", ".htm", ".css", ".scss", ".less", ".sql", ".yaml", ".yml", ".toml", ".xml", ".svg",
		".swift", ".lua", ".dart", ".ex", ".exs", ".zig", ".tf", ".proto", ".graphql", ".mod", ".sum":
		return icons.FileCode
	}
	if strings.HasPrefix(e.Name, ".") {
		// Dotfiles are mostly settings, as .gitignore and .editorconfig.
		return icons.FileText
	}
	return icons.File
}

// entryMenu is the menu (§9.16) of an entry of dir and what its items do:
// Open, or for a folder in the tree, whether it shows open being *open, Expand
// or Collapse and Open alone; Create project here, for a folder no project
// is; Insert path, in the terminal or the Chat's box (insertItem), unless its path holds a line break or another
// control character, which would run what follows; Show changes, for a
// changed file; the paths to copy; Download, for a file.
func entryMenu(c *ui.Context, m *Model, id string, b *Browse, dir string, e Entry, open *bool) ([]widget.MenuItem, func(int)) {
	tx := locales.In(c.Locale())
	full := path.Join(dir, e.Name)
	var items []widget.MenuItem
	var acts []func()
	add := func(it widget.MenuItem, f func()) {
		items = append(items, it)
		acts = append(acts, f)
	}
	send := func(k ActionKind) func() {
		return func() { m.do(Action{Kind: k, Tab: id, Path: full}) }
	}
	openIcon := icons.File
	if e.Dir {
		openIcon = icons.FolderOpen
	}
	switch {
	case open != nil && e.Dir && *open:
		add(widget.MenuItem{Icon: icons.ChevronRight, Label: tx.MenuCollapse(), Shortcut: "Enter"}, send(DoBrowseCollapse))
		add(widget.MenuItem{Icon: openIcon, Label: tx.MenuOpenAsRoot()}, send(DoBrowseGo))
	case open != nil && e.Dir:
		add(widget.MenuItem{Icon: icons.ChevronDown, Label: tx.MenuExpand(), Shortcut: "Enter"}, send(DoBrowseExpand))
		add(widget.MenuItem{Icon: openIcon, Label: tx.MenuOpenAsRoot()}, send(DoBrowseGo))
	case e.Dir:
		add(widget.MenuItem{Icon: openIcon, Label: tx.MenuOpen(), Shortcut: "Enter"}, send(DoBrowseOpen))
	default:
		// A file says where it goes (ADR-0108 §3); Enter goes as the setting
		// says, the right island when it asks.
		in := func(where string) func() {
			return func() { m.do(Action{Kind: DoBrowseOpen, Tab: id, Path: full, Name: where}) }
		}
		center := m.Settings.OpenIn == OpenInCenter
		right, mid := "Enter", ""
		if center {
			right, mid = "", "Enter"
		}
		add(widget.MenuItem{Icon: icons.PanelRight, Label: tx.OpenInRight(), Shortcut: right}, in(OpenInRight))
		add(widget.MenuItem{Icon: icons.PanelTop, Label: tx.OpenInCenter(), Shortcut: mid}, in(OpenInCenter))
	}
	if e.Dir && m.groupForSessionDir(full) == nil {
		// As a folder chosen in the add-project popover (§9.13): added
		// unpinned, and the left column scrolls to it.
		add(widget.MenuItem{Icon: icons.Plus, Label: tx.MenuAddProject(), Disabled: m.projectsFull()}, func() {
			m.forms.project.reveal = full
			m.do(Action{Kind: DoAddProject, Dir: full})
		})
	}
	if proto.ValidInputLine(full) {
		add(insertItem(m, tx.MenuInsertPath(), tx.MenuInsertPathChat()), send(DoInsertPath))
	}
	if !e.Dir && gitLetter(e.Git) != 0 {
		add(widget.MenuItem{Icon: icons.GitCompare, Label: tx.MenuShowChanges()}, send(DoBrowseChanges))
	}
	// A folder's row makes them in it, a file's beside it.
	in := dir
	if e.Dir {
		in = full
	}
	add(widget.MenuItem{Separator: true}, nil)
	add(widget.MenuItem{Icon: icons.FilePlus, Label: tx.BrowseNewFile()}, func() { m.do(Action{Kind: DoBrowseNewFile, Tab: id, Path: in}) })
	add(widget.MenuItem{Icon: icons.FolderPlus, Label: tx.BrowseNewDir()}, func() { m.do(Action{Kind: DoBrowseNewDir, Tab: id, Path: in}) })
	add(widget.MenuItem{Icon: icons.Upload, Label: tx.BrowseUploadHere()}, func() { m.do(Action{Kind: DoBrowseUpload, Tab: id, Path: in}) })
	add(widget.MenuItem{Separator: true}, nil)
	add(widget.MenuItem{Icon: icons.Copy, Label: tx.MenuCopyRelPath()}, func() { c.WriteClipboard(projectPath(b.Root, full)) })
	add(widget.MenuItem{Icon: icons.Copy, Label: tx.MenuCopyFullPath()}, func() { c.WriteClipboard(full) })
	if !e.Dir {
		add(widget.MenuItem{Icon: icons.Download, Label: tx.MenuDownload()}, send(DoDownload))
	}
	add(widget.MenuItem{Separator: true}, nil)
	add(widget.MenuItem{Icon: icons.Pencil, Label: tx.BrowseRename(), Shortcut: "F2"}, send(DoBrowseRename))
	one := []BrowseItem{e.Item(full)}
	add(widget.MenuItem{Icon: icons.Copy, Label: tx.BrowseDuplicate()}, func() { m.do(Action{Kind: DoBrowseDuplicate, Tab: id, Items: &one}) })
	add(widget.MenuItem{Icon: icons.FolderInput, Label: tx.BrowseMoveTo()}, func() { m.askDest(id, false, one, dir) })
	add(widget.MenuItem{Icon: icons.Copy, Label: tx.BrowseCopyTo()}, func() { m.askDest(id, true, one, dir) })
	if !e.Link {
		// chmod would change what a link points to.
		add(widget.MenuItem{Icon: icons.Lock, Label: tx.BrowsePermissions()}, func() { b.perm.ask(full, e) })
	}
	// The one that destroys, last (§9.16).
	add(widget.MenuItem{Separator: true}, nil)
	add(widget.MenuItem{Icon: icons.Trash2, Label: tx.BrowseRemove(), Shortcut: "Del", Danger: true}, func() { askRemove(m, id, full, e) })
	return items, func(i int) {
		if i >= 0 && i < len(acts) && acts[i] != nil {
			acts[i]()
		}
	}
}

// projectPath is p from the project's directory root, "." for root
// itself; p whole outside it.
func projectPath(root, p string) string {
	if root == "" || !within(p, root) {
		return p
	}
	if r := relPath(p, root); r != "" {
		return r
	}
	return "."
}

// browseWhen writes when an entry or the working tree last changed: "x
// minutes ago" within the hour, "x hours ago" within the day, then the
// date.
func browseWhen(c *ui.Context, tx locales.Messages, tm time.Time) string {
	if tm.IsZero() {
		return ""
	}
	switch d := c.Now().Sub(tm); {
	case d < -time.Minute:
		// From the future, as the server's clock runs ahead.
		return day(c.Locale(), tm)
	case d < time.Minute:
		return tx.AgoNow()
	case d < time.Hour:
		return tx.AgoMinutes(int(d / time.Minute))
	case d < 24*time.Hour:
		return tx.AgoHours(int(d / time.Hour))
	}
	return day(c.Locale(), tm)
}

// browseBanner builds a banner over the list: StateHover, Small text.
func browseBanner(c *ui.Context, t *theme.Tokens, fn func()) {
	ui.Row(c).MinHeight(t.Height.Field).Shrink(0).Margin(0, theme.Space(2.5), theme.Space(1.5), theme.Space(2.5)).
		Padding(theme.Space(1), theme.Space(1.5), theme.Space(1), theme.Space(2.5)).Gap(theme.Space(2)).
		AlignItems(ui.Center).Radius(t.Radius.Md).Background(t.Color.StateHover).Children(fn)
}

// gitBanner is the working tree's banner (§9.11.5): how many changes and
// when the latest was made, the counts by status, and Show changes.
func gitBanner(c *ui.Context, t *theme.Tokens, m *Model, id string, g *BrowseGit) {
	tx := locales.In(c.Locale())
	browseBanner(c, t, func() {
		icon(c, icons.GitCompare, t.Icon.Small, t.Color.TextMuted)
		// When goes under the count where the island is too narrow for
		// both.
		ui.Row(c).Grow(1).Shrink(1).MinWidth(0).GapX(theme.Space(1)).GapY(theme.Space(.5)).AlignItems(ui.Center).Wrap().Children(func() {
			text(c, tx.BrowseGit(g.Changes), t.Type.Small, t.Color.TextSecondary).Shrink(1).MinWidth(0)
			if !g.Last.IsZero() {
				text(c, "· "+tx.BrowseGitLast(browseWhen(c, tx, g.Last)), t.Type.Small, t.Color.TextMuted).
					Shrink(1).MinWidth(0)
			}
		})
		ui.Row(c).Shrink(0).Gap(theme.Space(1.5)).AlignItems(ui.Center).Children(func() {
			for _, s := range []struct {
				letter byte
				n      int
			}{{'M', g.Modified}, {'A', g.Added}, {'D', g.Deleted}, {'R', g.Renamed}, {'?', g.Untracked}} {
				if s.n > 0 {
					mono(c, t, string(rune(s.letter))+" "+strconv.Itoa(s.n), t.Type.Caption, statusColor(t, s.letter)).
						FontWeight(theme.Medium)
				}
			}
		})
		if widget.Button(c, widget.Ghost, tx.BrowseShowChanges(), widget.Compact()).Shrink(0).Clicked() {
			m.do(Action{Kind: DoBrowseChanges, Tab: id})
		}
	})
}

// otherWorktreeBanner tells of the changes in another of the repository's
// worktrees, and goes there (§9.11.5). It has less to tell than the working
// tree's banner: the branch and how many changes.
func otherWorktreeBanner(c *ui.Context, t *theme.Tokens, m *Model, id string, b *Browse) {
	tx := locales.In(c.Locale())
	w := b.OtherWorktree
	browseBanner(c, t, func() {
		icon(c, icons.GitBranch, t.Icon.Small, t.Color.TextMuted)
		ui.Row(c).Grow(1).Shrink(1).MinWidth(0).GapX(theme.Space(1)).GapY(theme.Space(.5)).AlignItems(ui.Center).Wrap().Children(func() {
			text(c, tx.BrowseOtherWorktree(), t.Type.Small, t.Color.TextSecondary).Shrink(1).MinWidth(0)
			if name := diffWorktreeName(*w); name != "" {
				text(c, "· "+name, t.Type.Small, t.Color.TextMuted).Shrink(1).MinWidth(0)
			}
		})
		text(c, tx.DiffWorktreeChanges(w.Changes), t.Type.Caption, t.Color.TextMuted).Shrink(0)
		if widget.Button(c, widget.Ghost, tx.BrowseOtherWorktreeGo(), widget.Compact()).Shrink(0).
			Tooltip(textsafe.MiddlePath(tilde(b.Home, w.Path), 96)).Clicked() {
			m.do(Action{Kind: DoBrowseGo, Tab: id, Path: w.Path})
		}
	})
}

// tooManyBanner is the banner of a directory with more entries than the
// app listed (§9.11.5), with the field filtering them by name, which it
// returns.
func tooManyBanner(c *ui.Context, t *theme.Tokens, b *Browse) ui.Element {
	tx := locales.In(c.Locale())
	var in ui.Element
	browseBanner(c, t, func() {
		icon(c, icons.ListFilter, t.Icon.Small, t.Color.TextMuted)
		para(c, tx.BrowseTooMany(b.Total, len(b.Entries)), t.Type.Small, t.Color.TextSecondary).
			LineHeight(t.Type.LineHeight).Grow(1).Shrink(1).MinWidth(0)
		ui.Row(c).Height(t.Height.Compact).Width(theme.Space(36)).Shrink(0).Radius(t.Radius.Md).
			Background(t.Color.Raised).Border(1, t.Color.Border).Padding(0, theme.Space(2)).Gap(theme.Space(1.5)).
			AlignItems(ui.Center).Children(func() {
			icon(c, icons.Search, t.Icon.Small, t.Color.TextMuted)
			in = ui.TextInputBase(c, &b.Filter).Grow(1).Shrink(1).MinWidth(0).FontSize(t.Type.Small.Size).
				TextColor(t.Color.Text).Label(tx.BrowseFilter()).Placeholder(tx.BrowseFilter())
		})
	})
	return in
}

// columnNames heads the list's columns, lined up with the rows'.
func columnNames(c *ui.Context, t *theme.Tokens) {
	tx := locales.In(c.Locale())
	ui.Row(c).Height(t.Height.Compact).Shrink(0).Padding(0, listPad+rowPad).Gap(colGap).AlignItems(ui.Center).Children(func() {
		ui.Box(c).Width(t.Icon.Medium).Shrink(0)
		text(c, tx.BrowseColName(), t.Type.Caption, t.Color.TextMuted).Grow(1).Shrink(1).MinWidth(0)
		ui.Box(c).Width(colGit).Shrink(0)
		text(c, tx.BrowseColSize(), t.Type.Caption, t.Color.TextMuted).Width(colSize).Shrink(0).TextAlign(ui.End)
		text(c, tx.BrowseColTime(), t.Type.Caption, t.Color.TextMuted).Width(colTime).Shrink(0).TextAlign(ui.End)
	})
}

// browseFooter is the line under the list (§9.11.5): how many entries it
// lists, how many are folders and have changes, and how they are sorted.
func browseFooter(c *ui.Context, t *theme.Tokens, b *Browse, shown, dirs, changed int) {
	tx := locales.In(c.Locale())
	s := tx.BrowseFooter(shown, dirs)
	if b.Git != nil && changed > 0 {
		s += " · " + tx.BrowseFooterChanged(changed)
	}
	ui.Row(c).Height(theme.Space(6.5)).Shrink(0).Padding(0, listPad+rowPad).Gap(theme.Space(2)).AlignItems(ui.Center).
		BorderWidth(1, 0, 0, 0).BorderColor(t.Color.Hairline).Children(func() {
		text(c, s, t.Type.Caption, t.Color.TextMuted).Shrink(1).MinWidth(0)
		grow(c)
		text(c, tx.BrowseSort(), t.Type.Caption, t.Color.TextMuted).Shrink(1).MinWidth(0)
	})
}
