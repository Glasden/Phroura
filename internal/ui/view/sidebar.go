package view

import (
	"cmp"
	"slices"

	"github.com/egoist/mygo/ui"

	"phroura/internal/proto"
	"phroura/internal/textsafe"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

// The items of a session row's menu (§9.16), in this order.
const (
	menuOpen = iota
	menuRename
	menuCopyName
	_ // the separator
	menuClose
)

// The items of a resumable row's menu (§9.2), in this order.
const (
	resumableResume = iota
	_               // the separator
	resumableForget
)

// sidebar builds the left column (§2.1, §9.13, ADR-0032): add project and
// settings on top, then the projects with their sessions, then Other.
func sidebar(c *ui.Context, t *theme.Tokens, m *Model, slot ui.Element) {
	if len(m.Servers) > 1 {
		serversSidebar(c, t, m, slot)
		return
	}
	tx := locales.In(c.Locale())
	menu := sessionMenu(tx, m)
	room := t.Focus.Room()
	// The pointer on the column holds the cards SessionsOnly would fold away
	// (ADR-0116).
	hover := slot.Hovered()
	// The rows line up with the islands' gap from the window's edge, the
	// focus ring's room inside the scroll included.
	slot.Column().Padding(theme.Space(1), 0, theme.Space(2), t.Layout.Gap-room).Gap(theme.Space(.5)).Children(func() {
		ui.Row(c).Height(t.Height.Control+theme.Space(1)).Shrink(0).Padding(0, room, 0, room+theme.Space(2)).
			AlignItems(ui.Center).Children(func() {
			text(c, tx.SidebarProjects(), t.Type.Caption, t.Color.TextMuted).FontWeight(theme.Medium).Grow(1)
			if addButton(c, m).Clicked() {
				toggleAdd(m, addFromSidebar)
			}
			if widget.IconButton(c, icons.Settings, tx.SidebarSettings()).Clicked() {
				m.Page = PageSettings
			}
		})
		// Before the first connection, the sessions are only the ones asked
		// for at start, not yet the server's; after it, only part of them
		// until the first list.
		ready := !m.Start && !m.ListHeld
		if !ready || len(m.Groups) == 0 {
			// The groups are not built: none of them shows to be held.
			m.idleKept = nil
		}
		if ready && len(m.Groups) == 0 && !m.NoTmux {
			// No project, no session (ADR-0032): what the column is for.
			ui.Column(c.Key("no-projects")).Grow(1).Shrink(1).MinHeight(0).Children(func() {
				b := empty(c, t, icons.Folder, tx.ProjectsEmptyTitle(), tx.ProjectsEmptyDesc(), tx.SidebarAddProject(), func() {
					toggleAdd(m, addFromEmpty)
				})
				if b.Valid() {
					addProjectPopover(c, t, m, b, addFromEmpty)
				}
			})
			return
		}
		list := ui.Scroll(c.Key("projects")).Grow(1).Shrink(1).MinHeight(0)
		list.Children(func() {
			ui.Column(c).Padding(0, room).Gap(t.ProjectCard.Gap).Children(func() {
				if !ready {
					return
				}
				// The list's items come and go with Motion.List: each group,
				// and in a group its rows and its history (§9).
				if m.NoTmux {
					ui.Column(c.Key("no-tmux")).Transition(t.Motion.List()).Children(func() { noTmux(c, t) })
				}
				sidebarGroups(c, t, m, menu, hover)
			})
		})
		// Where no row or header has a menu of its own.
		listMenu(c, m, list)
	})
}

// sessionMenu is a session row's menu. Without tmux, a session cannot be
// renamed or closed apart from the connection (§9.13).
func sessionMenu(tx locales.Messages, m *Model) []widget.MenuItem {
	return []widget.MenuItem{
		{Icon: icons.SquareTerminal, Label: tx.SessionMenuOpen()},
		{Icon: icons.Pencil, Label: tx.SessionMenuRename(), Disabled: m.NoTmux},
		{Icon: icons.Copy, Label: tx.SessionMenuCopyName()},
		{Separator: true},
		{Icon: icons.Trash2, Label: tx.SessionMenuClose(), Danger: true, Disabled: m.NoTmux},
	}
}

// listMenu opens the left column's own menu on target, where no row or
// header has one of its own (§9.16): add a project, and list only the
// projects with sessions, or all of them again (ADR-0116).
func listMenu(c *ui.Context, m *Model, target ui.Element) {
	tx := locales.In(c.Locale())
	switch widget.ContextMenu(c, target, []widget.MenuItem{{Icon: icons.Plus, Label: tx.ProjectsAddMenu()}, sessionsOnlyItem(tx, m)}) {
	case 0:
		toggleAdd(m, addFromSidebar)
	case 1:
		toggleSessionsOnly(m)
	}
}

// sessionsOnlyItem is the menu item that turns SessionsOnly over
// (ADR-0116).
func sessionsOnlyItem(tx locales.Messages, m *Model) widget.MenuItem {
	if m.SessionsOnly {
		return widget.MenuItem{Icon: icons.Eye, Label: tx.ProjectsShowAll()}
	}
	return widget.MenuItem{Icon: icons.ListFilter, Label: tx.ProjectsSessionsOnly()}
}

// toggleSessionsOnly asks for the projects with sessions alone, or all of
// them again (ADR-0116).
func toggleSessionsOnly(m *Model) {
	m.do(Action{Kind: DoSessionsOnly, On: !m.SessionsOnly})
}

// splitIdle parts m's groups into those the list shows and those
// SessionsOnly folds under the line at its end (ADR-0116): the projects with
// no session row that are not pinned (ADR-0117), but for those the list
// showed in the last frame while the pointer is on the left column (hover),
// lest the list shrink under it as a project's last session goes or it is
// unpinned. Turning SessionsOnly on folds them at once: the user asked for
// it.
func (m *Model) splitIdle(hover bool) (shown, idle []Group) {
	if !m.SessionsOnly {
		m.idleOpen, m.idleKept = false, nil
		return m.Groups, nil
	}
	kept := make(map[string]bool, len(m.Groups))
	for _, g := range m.Groups {
		if g.Other || g.Pinned || len(g.Sessions) > 0 || hover && m.idleKept[g.Dir] {
			shown = append(shown, g)
			if !g.Other {
				kept[g.Dir] = true
			}
			continue
		}
		idle = append(idle, g)
	}
	m.idleKept = kept
	return shown, idle
}

// sidebarGroups builds the left column's groups (ADR-0032), those with no
// session and no pin folded under a line at the end while SessionsOnly is on
// (ADR-0116, ADR-0117, hover as splitIdle takes it). Projects are pinned and
// moved from their menus only (ADR-0033). It reports whether something in
// them folds, unfolds, comes or goes, which moves what comes after them in
// every frame.
func sidebarGroups(c *ui.Context, t *theme.Tokens, m *Model, menu []widget.MenuItem, hover bool) bool {
	// Two projects of one name: their paths tell them apart.
	names := map[string]int{}
	for _, g := range m.Groups {
		if !g.Other {
			names[cmp.Or(g.Label, g.Project)]++
		}
	}
	pinned := m.pinned()
	shown, idle := m.splitIdle(hover)
	var nav listNav
	// follow: a card before folds or unfolds, moving the ones after it in
	// every frame.
	follow := false
	card := func(g Group, nav *listNav) {
		// Without tmux, Other holds the one shell: a card as a project's, on
		// top under the line saying so, open, with no header to fold it by.
		plain := g.Other && m.NoTmux
		box := projectCard(c.Key(groupBox{g.Dir, g.Other}), t, !g.Other || m.NoTmux, follow)
		f := foldOf(t, box, !g.Collapsed || plain)
		h := head{name: groupName(locales.In(c.Locale()), g), at: -1, pinned: len(pinned)}
		if !g.Other && names[h.name] > 1 {
			h.name = textsafe.MiddlePath(g.Dir, 32)
		}
		if g.Pinned && !g.Other {
			// Its place among the pinned.
			h.at = slices.Index(pinned, g.Dir)
		}
		box.Children(func() {
			if group(c, t, m, g, h, f, menu, nav) {
				follow = true
			}
		})
	}
	for _, g := range shown {
		card(g, &nav)
	}
	if idleProjects(c, t, m, idle, follow, &nav, card) {
		follow = true
	}
	return follow
}

// idleBox keys the line of the projects SessionsOnly folds away, and what
// folds under it.
type idleBox struct{}

// idleProjects builds at the list's end the line of the projects
// SessionsOnly folds away (ADR-0116), as a card's history line is built,
// which opens and closes their cards under it, built by card in their
// usual order. A project the user added folds there with no session to
// show: the line opens, and the card's header scrolls to it once it is
// open. It reports whether something in it folds, unfolds, comes or goes.
func idleProjects(c *ui.Context, t *theme.Tokens, m *Model, idle []Group, follow bool, nav *listNav, card func(Group, *listNav)) bool {
	if len(idle) == 0 {
		return false
	}
	tx := locales.In(c.Locale())
	reveal := m.forms.project.reveal
	revealing := reveal != "" && slices.ContainsFunc(idle, func(g Group) bool { return g.Dir == reveal })
	if revealing {
		m.idleOpen = true
	}
	tr := t.Motion.List()
	if follow {
		tr = t.Motion.Follow()
	}
	moving := false
	ui.Column(c.Key(idleBox{})).Transition(tr).Children(func() {
		n, open := len(idle), m.idleOpen
		// Its icon lines up with a history line's in a card.
		b := ui.ButtonBase(c.Key("line")).Height(t.Height.Control).Radius(t.Radius.Md).
			Padding(0, t.ProjectCard.Padding+theme.Space(2)+1).Gap(theme.Space(2)).AlignItems(ui.Center).
			TextColor(t.Color.TextMuted).Label(tx.SidebarIdleProjects(n)).Expanded(open)
		nav.row(b)
		if b.Hovered() {
			b.Background(t.Color.StateHover)
		}
		if b.Clicked() {
			open = !open
			m.idleOpen = open
		}
		f := foldOf(t, b, open)
		b.Children(func() {
			icons.Icon(c, icons.ListFilter, t.Icon.Small)
			text(c, tx.SidebarIdleProjects(n), t.Type.Caption, t.Color.TextMuted).Grow(1)
			icons.Icon(c, icons.ChevronRight, t.Icon.Small).Rotate(90 * f.progress)
		})
		if !open {
			// Folding away, its cards are out of the arrows' way.
			nav = &listNav{}
		}
		body := f.body(c, foldBody{}, t.ProjectCard.Gap, func(ui.Element) {
			for _, g := range idle {
				card(g, nav)
			}
		})
		if !open && body.Valid() && body.FocusWithin() {
			b.Focus()
		}
		if revealing && f.progress < 1 {
			// Scrolled to before the cards are in place, the header would
			// end below the view: again in each frame until they are.
			m.forms.project.reveal = reveal
		}
		moving = f.moving
	})
	return moving
}

// groupBox identifies a group in the left column.
type groupBox struct {
	dir   string
	other bool
}

// head is what a group's header shows beside the group: its name, and for
// a pinned project its place among the pinned ones, at, of pinned; at is -1
// for the others.
type head struct {
	name       string
	at, pinned int
}

// listNav moves the keyboard's focus along the session list's rows with
// the up and down arrows (§9, §9.17): the sessions' rows, the history's
// button and rows, in the order they are built in a frame, across the
// groups. The group headers' buttons are Tab's.
type listNav struct {
	prev ui.Element
	has  bool
	// next: Down was pressed on the row before, whose next row takes the
	// focus as it is built.
	next bool
}

// row adds the next row of the list, a control that takes the focus.
func (n *listNav) row(row ui.Element) {
	if n.next {
		row.Focus().ScrollIntoView()
		n.next = false
	}
	if row.Shortcut(0, ui.KeyDown) {
		n.next = true
	}
	if row.Shortcut(0, ui.KeyUp) && n.has {
		n.prev.Focus().ScrollIntoView()
	}
	n.prev, n.has = row, true
}

// projectCard is the card a group's header and rows lie on (§9.13, ADR-0092),
// coming and going with Motion.List, or with Motion.Follow while a card before
// it folds or unfolds (follow): a project's on the card's color, Other's the
// outline alone, as it is no project.
func projectCard(c *ui.Context, t *theme.Tokens, filled, follow bool) ui.Element {
	pc := t.ProjectCard
	tr := t.Motion.List()
	if follow {
		tr = t.Motion.Follow()
	}
	// No gap: the items under the header bring theirs (sideItems).
	card := ui.Column(c).Padding(pc.Padding).Radius(pc.Radius).Border(1, pc.Border).Transition(tr)
	if filled {
		card.Background(pc.Background)
	}
	return card
}

// group builds one group (§9.13, ADR-0032): its header, then its sessions,
// and for a project its history, which fold away under the header as f
// closes, their rows taking their places in nav while it is open. It reports
// whether something in it folds, unfolds, comes or goes.
func group(c *ui.Context, t *theme.Tokens, m *Model, g Group, h head, f sideFold, menu []widget.MenuItem, nav *listNav) bool {
	// Without tmux, Other holds the one shell, with no header to fold it by.
	var fold ui.Element
	if !(g.Other && m.NoTmux) {
		fold = groupHeader(c, t, m, g, h, f)
	}
	if !f.open {
		// Folding away, its rows are out of the arrows' way.
		nav = &listNav{}
	}
	moving := false
	// Built while it is empty too, so that the first session coming to the
	// project unfolds, and the last going folds away.
	body := f.body(c, foldBody{}, 0, func(in ui.Element) {
		items := groupItems(locales.In(c.Locale()), m, g, menu, &moving)
		moving = sideItems(c, t, in, theme.Space(.5), items, nav) || moving
	})
	if !f.open && fold.Valid() && body.Valid() && body.FocusWithin() {
		// It folds away with the keyboard in it: the header's name takes it,
		// as a Chat's fold's line does.
		fold.Focus()
	}
	return f.moving || moving
}

// groupItems are what a group's header folds (§9.13): its sessions' rows,
// under their worktrees' labels where it has worktrees, then for a project
// the line of its history, which its rows fold under. *moving is set while
// the history folds or unfolds or its rows come or go.
func groupItems(tx locales.Messages, m *Model, g Group, menu []widget.MenuItem, moving *bool) []sideItem {
	// A resumable row's session is gone: resuming makes another (§9.2).
	resumable := []widget.MenuItem{
		{Icon: icons.RotateCcw, Label: tx.SessionResume(), Disabled: m.NoTmux},
		{Separator: true},
		{Icon: icons.X, Label: tx.SessionForget()},
	}
	var items []sideItem
	// Each row is an item keyed by its session's name (widget.SessionRow).
	row := func(s widget.Session, dir string) {
		items = append(items, sideItem{s.Name, func(c *ui.Context, t *theme.Tokens, nav *listNav, live bool) {
			groupSessionRow(c, t, m, g, s, dir, menu, resumable, nav, live)
		}})
	}
	if len(g.Worktrees) == 0 {
		for _, s := range g.Sessions {
			row(s, g.Dir)
		}
	} else {
		shown := make(map[string]bool, len(g.Sessions))
		for _, wt := range g.Worktrees {
			items = append(items, sideItem{worktreeHeadKey{g.Dir, wt.Path}, func(c *ui.Context, t *theme.Tokens, _ *listNav, live bool) {
				worktreeSubHeader(c, t, m, g, wt, live)
			}})
			// An idle worktree is its label alone (ADR-0092).
			for _, s := range g.Sessions {
				if g.SessionWorktrees[s.Name] != wt.Path {
					continue
				}
				shown[s.Name] = true
				row(s, wt.Path)
			}
		}
		for _, s := range g.Sessions {
			if !shown[s.Name] {
				row(s, g.Dir)
			}
		}
	}
	if len(g.History) > 0 {
		items = append(items, sideItem{"history-" + g.Dir, func(c *ui.Context, t *theme.Tokens, nav *listNav, live bool) {
			if historyItem(c, t, m, g, nav, live) {
				*moving = true
			}
		}})
	}
	return items
}

// historyItem builds a project's history (§9.13): its line, which opens and
// closes it, and under it the history's rows, folding. It reports whether
// they fold, unfold, come or go.
func historyItem(c *ui.Context, t *theme.Tokens, m *Model, g Group, nav *listNav, live bool) bool {
	tx := locales.In(c.Locale())
	n := len(g.History)
	open := m.history[g.Dir]
	b := ui.ButtonBase(c).Height(t.Height.Control).Radius(t.Radius.Md).Padding(0, theme.Space(2)).
		Gap(theme.Space(2)).AlignItems(ui.Center).TextColor(t.Color.TextMuted).
		Label(tx.SidebarHistory(n)).Expanded(open)
	nav.row(b)
	if b.Hovered() {
		b.Background(t.Color.StateHover)
	}
	if live && b.Clicked() {
		open = !open
		if m.history == nil {
			m.history = map[string]bool{}
		}
		m.history[g.Dir] = open
		if open {
			m.do(Action{Kind: DoHistory, Project: g.Project, Dir: g.Dir})
		}
	}
	hf := foldOf(t, b, open)
	b.Children(func() {
		icons.Icon(c, icons.History, t.Icon.Small)
		text(c, tx.SidebarHistory(n), t.Type.Caption, t.Color.TextMuted).Grow(1)
		icons.Icon(c, icons.ChevronRight, t.Icon.Small).Rotate(90 * hf.progress)
	})
	if !open {
		nav = &listNav{}
	}
	rows := false
	hf.body(c, historyBody(g.Dir), 0, func(in ui.Element) {
		rows = sideItems(c, t, in, theme.Space(.5), historyItems(tx, m, g), nav)
	})
	return hf.moving || rows
}

// historyItems are the rows of a project's open history (§9.13), and how
// many more there are.
func historyItems(tx locales.Messages, m *Model, g Group) []sideItem {
	n := len(g.History)
	shown := g.History[:min(n, maxHistoryRows)]
	items := make([]sideItem, 0, len(shown)+1)
	for _, h := range shown {
		items = append(items, sideItem{"h-" + g.Dir + "-" + h.Agent + "-" + h.ID, func(c *ui.Context, t *theme.Tokens, nav *listNav, live bool) {
			row := historyRow(c, t, m, g, h, live)
			// Without tmux the rows are off, and take no focus.
			if !m.NoTmux {
				nav.row(row)
			}
		}})
	}
	if more := n - len(shown); more > 0 {
		items = append(items, sideItem{"more-" + g.Dir, func(c *ui.Context, t *theme.Tokens, _ *listNav, _ bool) {
			text(c, tx.SidebarHistoryMore(more), t.Type.Caption, t.Color.TextMuted).
				Padding(theme.Space(1), theme.Space(2), theme.Space(1), theme.Space(7))
		}})
	}
	return items
}

// historyBody keys a project's history's rows, which fold under its line.
type historyBody string

// groupSessionRow builds a session's row (§9.2), live while it is in the
// list: gone, it shows as it was and does nothing.
func groupSessionRow(c *ui.Context, t *theme.Tokens, m *Model, g Group, s widget.Session, resumeDir string, menu, resumable []widget.MenuItem, nav *listNav, live bool) {
	s = m.withParent(s)
	s.Coordinator = m.SessionRoles[s.Name] == proto.RoleCoordinator
	if cv, ok := g.Resumes[s.Name]; ok && s.State == widget.SessionResumable {
		// Like a history row, the whole row resumes (§9.13): there is no
		// session left to show.
		s.Coordinator = cv.Role == proto.RoleCoordinator
		r := widget.SessionRow(c, s, m.selected(s.Name), resumable)
		if !live {
			return
		}
		nav.row(r.Row)
		switch {
		case (r.Row.Clicked() || r.Resume || r.Menu == resumableResume) && !m.NoTmux:
			m.do(Action{Kind: DoResume, Session: s.Name, Project: g.Project, Dir: cmp.Or(cv.CWD, resumeDir), Agent: cv.Agent, ID: cv.ID, Role: cv.Role})
		case r.Menu == resumableForget:
			m.do(Action{Kind: DoForgetSession, Session: s.Name})
		}
		return
	}
	r := widget.SessionRow(c, s, m.selected(s.Name), menu)
	if !live {
		return
	}
	nav.row(r.Row)
	switch {
	case r.Row.Clicked() || r.Menu == menuOpen:
		show(m, s.Name)
	case r.Menu == menuRename:
		askRename(m, s.Name)
	case r.Menu == menuCopyName:
		c.WriteClipboard(s.Name)
	case r.Menu == menuClose:
		askClose(m, s.Name)
	}
}

// groupHeader builds a group's header, the head of its card (ADR-0032,
// ADR-0092): its name, which collapses the group and opens it again, a pin
// for a pinned project, and while it is collapsed the most urgent of its
// sessions' markers, lest a red dot hide; then for a project Browse files and
// a button for each quick-area entry, lined up with the rows' … buttons, which
// show while the pointer or the keyboard's focus is on the header and are
// else out of the way. A project's secondary click opens its menu, the only
// way to pin or move it: the header does not drag (ADR-0033). Collapsed over
// the shown session, it shows as that row would, chosen. Its chevron turns as
// f opens and closes. It returns the name's button.
func groupHeader(c *ui.Context, t *theme.Tokens, m *Model, g Group, h head, f sideFold) ui.Element {
	tx := locales.In(c.Locale())
	collapsed := !f.open
	// Control high and outlined whether chosen or not, lest the card's rows
	// move as the buttons show or the header is chosen.
	row := ui.Row(c.Key(groupHead{g.Dir, g.Other})).Height(t.Height.Control).
		Padding(0, theme.Space(2)).Gap(theme.Space(1)).AlignItems(ui.Center).
		Radius(t.Radius.Md).Border(1, ui.Transparent).Transition(t.Motion.Colors())
	// keys: the keyboard's focus was on the header's name or one of its
	// buttons in the last frame, which then show as they do for the pointer.
	keys := ui.Local(row, groupHead{}, func() bool { return false })
	hovered := row.Hovered()
	// Chosen once it has folded, lest it show chosen beside the row folding.
	chosen := collapsed && f.progress == 0 && !m.behind && hasSession(g, m.Shown)
	nameCol := t.Color.Text
	if g.Other {
		nameCol = t.Color.TextMuted
	}
	switch {
	case chosen:
		row.Background(t.SessionRow.Selected).Border(1, t.SessionRow.SelectedBorder)
		nameCol = t.Color.Text
	case hovered:
		row.Background(t.Color.StateHover)
		if g.Other {
			nameCol = t.Color.TextSecondary
		}
	}
	focused := false
	var fold ui.Element
	row.Children(func() {
		label := tx.GroupExpand(h.name)
		if !collapsed {
			label = tx.GroupCollapse(h.name)
		}
		fold = ui.ButtonBase(c.Key("fold")).Grow(1).Shrink(1).MinWidth(0).AlignSelf(ui.Stretch).
			Gap(theme.Space(1)).AlignItems(ui.Center).Justify(ui.Start).Label(label).Expanded(!collapsed)
		if !g.Other {
			fold.Tooltip(textsafe.Line(g.Dir, 0))
		}
		focused = fold.FocusVisible()
		if fold.Clicked() {
			m.do(Action{Kind: DoCollapseProject, Dir: g.Dir, On: !collapsed})
		}
		fold.Children(func() {
			name := textsafe.Line(h.name, 64)
			if g.Other {
				name = tx.SidebarOtherCount(len(g.Sessions))
			}
			text(c, name, t.Type.Body, nameCol).FontWeight(theme.Medium).SingleLine().Shrink(1).MinWidth(0)
			if g.Pinned && !g.Other {
				icon(c, icons.Pin, t.Icon.Small, t.Color.TextMuted).Shrink(0)
			}
			if collapsed {
				ui.Box(c.Key("marker")).Shrink(0).Children(func() { widget.GroupMarker(c, g.Sessions) })
			}
			// Last, so that nothing moves as it shows.
			if collapsed || hovered || focused || f.moving {
				foldChevron(c, t, f, t.Color.TextMuted)
			}
		})
		if g.Other {
			return
		}
		acts := ui.Row(c.Key("actions")).Shrink(0).AlignItems(ui.Center)
		menuOpen := false
		acts.Children(func() {
			if g.Dir != "" {
				focused = browseProjectButton(c, t, m, g, h.name) || focused
			}
			ui.Row(c).Gap(theme.Space(1)).AlignItems(ui.Center).Children(func() {
				f, open := quickButtons(c, t, m, g)
				focused = f || focused
				menuOpen = open
			})
		})
		if !hovered && !*keys && !menuOpen {
			// Out of the way: no room, the name taking it, until the pointer
			// comes. Hidden, they stay in Tab's way, to show as Tab comes to
			// them.
			acts.Width(0).Clip().Opacity(0)
		}
	})
	if g.Other {
		// No menu of its own: the list's, which its button would hide.
		listMenu(c, m, fold)
	} else {
		// A secondary click goes to the innermost control under the
		// pointer: the name's button, else the header around it. The
		// button's menu is the keyboard's too.
		items := projectMenu(tx, g, h.at, h.pinned)
		for _, target := range []ui.Element{fold, row} {
			if i := widget.ContextMenu(c, target, items); i >= 0 {
				projectChosen(c, m, g, i, h.at)
			}
		}
	}
	if m.forms.project.reveal == g.Dir && !g.Other {
		row.ScrollIntoView()
		m.forms.project.reveal = ""
	}
	if focused != *keys {
		*keys = focused
		c.Invalidate()
	}
	return fold
}

// hasSession reports whether g holds the session named name.
func hasSession(g Group, name string) bool {
	for _, s := range g.Sessions {
		if s.Name == name {
			return true
		}
	}
	return false
}

// quickButtons builds a project header's buttons making a session in it,
// one for each quick-area entry, and a … opening the new-session popover
// with the project chosen, for the rest, the coordinator's card and another
// worktree (§9.13, ADR-0135). It reports whether the keyboard's focus is on
// one of them, and whether the popover is open from the ….
func quickButtons(c *ui.Context, t *theme.Tokens, m *Model, g Group) (focused, menuOpen bool) {
	tx := locales.In(c.Locale())
	newSession := func(e quickEntry) {
		m.do(Action{Kind: DoNewSession, Project: g.Project, Dir: g.Dir, Agent: e.agent()})
	}
	quiet := func(b ui.Element) {
		focused = focused || b.FocusVisible()
		if !b.Hovered() && !b.Pressed() {
			// As quiet as the project's name until the pointer comes.
			b.TextColor(t.Color.TextMuted)
		}
	}
	for _, kind := range m.Settings.Quick {
		if !quickOnRow(&m.Settings, kind) {
			continue
		}
		e := quickEntryOf(&m.Settings, tx, kind)
		label := e.newSessionLabel(tx)
		if m.NoTmux {
			label = tx.SidebarNoTmuxDisabled()
		}
		b := widget.IconButton(c.Key("new-"+kind), e.Icon, label, widget.Compact(), widget.Disabled(m.NoTmux)).
			Shrink(0)
		quiet(b)
		if b.Clicked() {
			newSession(e)
		}
	}
	// Always there: with every agent on the row, the popover still has the
	// coordinator's card and the worktrees, which a project without a linked
	// one has no header for.
	label := tx.SidebarMoreShortcuts()
	if m.NoTmux {
		label = tx.SidebarNoTmuxDisabled()
	}
	b := widget.IconButton(c.Key("new-more"), icons.Ellipsis, label, widget.Compact(), widget.Disabled(m.NoTmux)).
		Shrink(0)
	at := projectNewAt{g.Dir}
	open := newShowsAt(m, at)
	focused = focused || b.FocusVisible()
	if !b.Hovered() && !b.Pressed() && !open {
		b.TextColor(t.Color.TextMuted)
	}
	if m.forms.newAt == at {
		newSessionPopover(c, t, m, b, newFromWorktree)
	}
	if b.Clicked() && !m.NoTmux {
		toggleNewIn(m, at, g.Dir)
	}
	return focused, open || newShowsAt(m, at)
}

// projectNewAt is a project header's …, by the project's directory, as where
// the new-session popover opens from (sessionForms.newAt).
type projectNewAt struct{ dir string }

// browseProjectButton builds a project header's Browse files (§9.13) and
// the line between it and the agents' buttons, which show and hide with them.
// It reports whether the keyboard's focus is on it.
func browseProjectButton(c *ui.Context, t *theme.Tokens, m *Model, g Group, name string) bool {
	tx := locales.In(c.Locale())
	b := widget.IconButton(c.Key("browse"), icons.FolderOpen, tx.OpenBrowseProject(textsafe.Line(name, 64)), widget.Compact()).
		Shrink(0)
	if !b.Hovered() && !b.Pressed() {
		// As quiet as the agents' buttons beside it until the pointer comes
		// to it.
		b.TextColor(t.Color.TextMuted)
	}
	if b.Clicked() {
		m.do(Action{Kind: DoBrowseProject, Project: g.Project, Dir: g.Dir})
	}
	ui.Box(c).Size(1, theme.Space(3)).Shrink(0).Margin(0, theme.Space(.75)).Background(t.Color.Border)
	return b.FocusVisible()
}

// resumeOf returns the conversation that resumes the session named name,
// gone from tmux (§9.2), and its group.
func (m *Model) resumeOf(name string) (Group, Conversation, bool) {
	for _, g := range m.Groups {
		if cv, ok := g.Resumes[name]; ok {
			return g, cv, true
		}
	}
	return Group{}, Conversation{}, false
}

// groupHead keys a group's header, and its state.
type groupHead struct {
	dir   string
	other bool
}

// moreKey keys whether a worktree header's … menu is open.
type moreKey struct{}

// maxHistoryRows is how many conversations an open history lists.
const maxHistoryRows = 20

// historyRow is one conversation of a project's history (§9.13): the
// agent's mark, its title and the day it was last updated. The row is
// Resume, which makes a session in the project resuming it, and a Resume
// button takes the day's place while the pointer or the keyboard focus is
// on the row, as a session row's … does. Its title is the server's. Gone
// from the list (live false), it does nothing. It returns the row.
func historyRow(c *ui.Context, t *theme.Tokens, m *Model, g Group, h Conversation, live bool) ui.Element {
	tx := locales.In(c.Locale())
	title := textsafe.Line(h.Title, 64)
	col := t.Color.Text
	if title == "" {
		title, col = tx.SidebarHistoryUntitled(), t.Color.TextMuted
	}
	// Off without tmux, as making a session is (§9.13).
	row := ui.ButtonBase(c).Disabled(m.NoTmux).Height(t.Height.Control).Radius(t.Radius.Md).
		Padding(0, theme.Space(1), 0, theme.Space(4)).Gap(theme.Space(2)).AlignItems(ui.Center).
		Label(tx.SidebarHistoryResume(title))
	hovered := row.Hovered()
	if hovered {
		row.Background(t.Color.StateHover)
	}
	resume := live && row.Clicked()
	row.Children(func() {
		mark := h.Mark
		if mark == 0 {
			mark = icons.Bot
		}
		icon(c, mark, t.Icon.Small, t.Color.TextMuted).Shrink(0)
		ui.Row(c).Grow(1).Shrink(1).MinWidth(0).Gap(theme.Space(1)).AlignItems(ui.Center).Children(func() {
			text(c, title, t.Type.Small, col).SingleLine().Shrink(1).MinWidth(0)
			if h.Role == proto.RoleCoordinator {
				icon(c, icons.Network, t.Icon.Small, t.Color.TextMuted).Shrink(0).Label(tx.SessionCoordinator()).Tooltip(tx.SessionCoordinator())
			}
		})
		// The day and the button share the row's end, the button's width,
		// so that the row does not reflow as the pointer comes. A hidden
		// button takes no focus: it shows as Tab reaches the row, for the
		// next Tab to reach it.
		ui.Box(c).Shrink(0).Children(func() {
			b := widget.Button(c, widget.Secondary, tx.SessionResume(), widget.Compact(), widget.Disabled(m.NoTmux))
			shown := hovered || row.FocusVisible() || b.FocusVisible()
			if !shown {
				b.Opacity(0).IgnoreInput(true)
			}
			resume = resume || live && b.Clicked()
			if !shown && !h.Updated.IsZero() {
				ui.Row(c).Absolute().Top(0).Bottom(0).Right(0).AlignItems(ui.Center).Children(func() {
					text(c, day(c.Locale(), h.Updated), t.Type.Caption, t.Color.TextMuted).SingleLine()
				})
			}
		})
	})
	if resume {
		m.do(Action{Kind: DoResume, Project: g.Project, Dir: cmp.Or(h.CWD, g.Dir), Agent: h.Agent, ID: h.ID, Role: h.Role})
	}
	return row
}

// plusButton is the + that opens the new-session popover, off without tmux
// (§9.13), of which the window has one popover for each place it opens
// from: another stack's + moves the focus there first.
func plusButton(c *ui.Context, m *Model) ui.Element {
	tx := locales.In(c.Locale())
	label := tx.SidebarNewSession()
	if m.NoTmux {
		label = tx.SidebarNoTmuxDisabled()
	}
	// Before the first connection there is no server to make it on.
	return widget.IconButton(c, icons.Plus, label, widget.Disabled(m.NoTmux || m.Start))
}

// noTmux is the line on top of the sessions while the server has no tmux
// (§9.13).
func noTmux(c *ui.Context, t *theme.Tokens) {
	tx := locales.In(c.Locale())
	ui.Row(c).Padding(theme.Space(1), theme.Space(2), theme.Space(2), theme.Space(2)).Gap(theme.Space(2)).
		AlignItems(ui.Start).Children(func() {
		ui.Box(c).Height(t.Type.Small.Size * t.Type.LineHeight).Center().Children(func() {
			icon(c, icons.TriangleAlert, t.Icon.Small, t.Color.Warning)
		})
		para(c, tx.SidebarNoTmux(), t.Type.Small, t.Color.Warning).LineHeight(t.Type.LineHeight).
			Grow(1).Shrink(1).MinWidth(0)
	})
}

// show shows session name in the center, giving it a tab if it has none;
// another server's makes that server the current one (ADR-0088).
func show(m *Model, name string) {
	mounted := contains(m.Mounted, name)
	m.ShowForUser(name)
	switch {
	case !mounted:
		m.do(Action{Kind: DoOpenSession, Session: name})
	case m.behind:
		m.do(Action{Kind: DoChooseServer})
	}
}

// selected reports whether the row of the session named name shows as
// chosen: the shown session's, in the current server's section only, as
// another server's shown one has no one looking at it (§9.13).
func (m *Model) selected(name string) bool {
	return !m.behind && name != "" && name == m.win().shownOf(m)
}

// session returns the session named name, with what its parent's row is called.
func (m *Model) session(name string) (widget.Session, bool) {
	s, ok := m.findSession(name)
	return m.withParent(s), ok
}

func (m *Model) findSession(name string) (widget.Session, bool) {
	for _, g := range m.Groups {
		for _, s := range g.Sessions {
			if s.Name == name {
				return s, true
			}
		}
	}
	return widget.Session{}, false
}

// withParent is s with what its parent's row is called, for its tooltip.
func (m *Model) withParent(s widget.Session) widget.Session {
	if s.Parent != "" {
		if p, ok := m.findSession(s.Parent); ok {
			s.ParentTitle = p.DisplayName()
		}
	}
	return s
}

// SessionTitle is what name's session is called in its row and its tab, and
// so in its notifications (§9.6): name itself while no row has it.
func (m *Model) SessionTitle(name string) string {
	if s, ok := m.session(name); ok {
		return s.DisplayName()
	}
	return name
}
