package view

import (
	"slices"

	"github.com/egoist/mygo/ui"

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

// sidebar builds the left column (§2.1, §9.13): new session and settings
// on top, then the sessions by project.
func sidebar(c *ui.Context, t *theme.Tokens, m *Model, slot ui.Element) {
	tx := locales.In(c.Locale())
	// Without tmux, a session cannot be renamed or closed apart from the
	// connection (§9.13).
	menu := []widget.MenuItem{
		{Icon: icons.SquareTerminal, Label: tx.SessionMenuOpen()},
		{Icon: icons.Pencil, Label: tx.SessionMenuRename(), Disabled: m.NoTmux},
		{Icon: icons.Copy, Label: tx.SessionMenuCopyName()},
		{Separator: true},
		{Icon: icons.Trash2, Label: tx.SessionMenuClose(), Danger: true, Disabled: m.NoTmux},
	}
	room := t.Focus.Room()
	// The rows line up with the islands' gap from the window's edge, the
	// focus ring's room inside the scroll included.
	slot.Column().Padding(theme.Space(1), 0, theme.Space(2), t.Layout.Gap-room).Gap(theme.Space(.5)).Children(func() {
		ui.Row(c).Height(t.Height.Control+theme.Space(1)).Shrink(0).Padding(0, room, 0, room+theme.Space(2)).
			AlignItems(ui.Center).Children(func() {
			text(c, tx.SidebarSessions(), t.Type.Caption, t.Color.TextMuted).FontWeight(theme.Medium).Grow(1)
			if b := newButton(c, m, newFromSidebar); b.Clicked() {
				toggleNew(m, newFromSidebar)
			}
			if widget.IconButton(c, icons.Settings, tx.SidebarSettings()).Clicked() {
				m.Page = PageSettings
			}
		})
		ui.Scroll(c).Grow(1).Shrink(1).MinHeight(0).Children(func() {
			ui.Column(c).Padding(0, room).Gap(theme.Space(.5)).Children(func() {
				if m.Start || m.ListHeld {
					// Before the first connection, the sessions are only the
					// ones asked for at start, not yet the server's; after
					// it, only part of them until the first list.
					return
				}
				// The list's items come and go with Motion.List: each group,
				// and in a group its rows and its history (§9).
				if m.NoTmux {
					ui.Column(c.Key("no-tmux")).Transition(t.Motion.List()).Children(func() { noTmux(c, t) })
				}
				var nav listNav
				for i, g := range m.Groups {
					ui.Column(c.Key(groupBox{g.Project, g.Dir})).Gap(theme.Space(.5)).Transition(t.Motion.List()).Children(func() {
						group(c, t, m, g, i == 0, menu, &nav)
					})
				}
			})
		})
	})
}

// groupBox identifies a project's group in the session list.
type groupBox struct{ project, dir string }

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

// item builds an item of the session list, keyed by key, which comes and
// goes with Motion.List.
func item(c *ui.Context, t *theme.Tokens, key any, build func()) {
	ui.Column(c.Key(key)).Transition(t.Motion.List()).Children(build)
}

// group builds one project's sessions, ordered quick buttons and collapsed
// history (§9.13), its rows taking their places in nav.
func group(c *ui.Context, t *theme.Tokens, m *Model, g Group, first bool, menu []widget.MenuItem, nav *listNav) {
	tx := locales.In(c.Locale())
	top := theme.Space(3)
	if first {
		top = theme.Space(1)
	}
	// The project's name, and a button for each quick-area entry,
	// lined up with the rows' … buttons. The header is Control high, with
	// the room above it the same as before it lit up as the pointer came.
	head := ui.Row(c.Key(groupHead{g.Project, g.Dir})).Margin(top-theme.Space(.5), 0, theme.Space(.5), 0).
		Padding(theme.Space(.5), theme.Space(2)).Gap(theme.Space(1)).AlignItems(ui.Center).
		Radius(t.Radius.Md).Transition(t.Motion.Colors())
	// keys: the keyboard's focus was on one of the header's buttons in the
	// last frame, which then show Browse files as the pointer does.
	keys := ui.Local(head, groupHead{}, func() bool { return false })
	hovered := head.Hovered()
	if hovered {
		head.Background(t.Color.StateHover)
	}
	nameCol := t.Color.TextMuted
	if hovered {
		nameCol = t.Color.TextSecondary
	}
	focused := false
	head.Children(func() {
		text(c, textsafe.Line(g.Project, 64), t.Type.Caption, nameCol).FontWeight(theme.Medium).
			SingleLine().Grow(1).Shrink(1).MinWidth(0)
		ui.Row(c).Shrink(0).AlignItems(ui.Center).Children(func() {
			if g.Dir != "" {
				focused = browseProjectButton(c, t, m, g, hovered || *keys)
			}
			ui.Row(c).Gap(theme.Space(1)).AlignItems(ui.Center).Children(func() {
				newSession := func(e quickEntry) {
					kind := e.Kind
					if kind == QuickShell {
						kind = ""
					}
					m.do(Action{Kind: DoNewSession, Project: g.Project, Dir: g.Dir, Agent: kind})
				}
				quiet := func(b ui.Element) {
					focused = focused || b.FocusVisible()
					if !b.Hovered() && !b.Pressed() {
						// As quiet as the project's name until the pointer comes.
						b.TextColor(t.Color.TextMuted)
					}
				}
				for _, kind := range m.Settings.Quick {
					if kind != QuickShell && !slices.ContainsFunc(m.Settings.Agents, func(a Agent) bool { return a.Kind == kind }) {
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
				// The rest, behind a … (§9.13).
				if rest := quickRest(&m.Settings, tx); len(rest) > 0 {
					label := tx.SidebarMoreShortcuts()
					if m.NoTmux {
						label = tx.SidebarNoTmuxDisabled()
					}
					b := widget.IconButton(c.Key("new-more"), icons.Ellipsis, label, widget.Compact(), widget.Disabled(m.NoTmux)).
						Shrink(0)
					quiet(b)
					open := ui.Local(b, moreKey{}, func() bool { return false })
					if b.Clicked() {
						*open = !*open
					}
					items := make([]widget.MenuItem, len(rest))
					for i, e := range rest {
						items[i] = widget.MenuItem{Icon: e.Icon, Label: e.newSessionLabel(tx)}
					}
					if i := widget.Menu(c, b, open, items); i >= 0 {
						newSession(rest[i])
					}
				}
			})
		})
	})
	if focused != *keys {
		*keys = focused
		c.Invalidate()
	}
	// A resumable row's session is gone: resuming makes another (§9.2).
	resumable := []widget.MenuItem{
		{Icon: icons.RotateCcw, Label: tx.SessionResume(), Disabled: m.NoTmux},
		{Separator: true},
		{Icon: icons.X, Label: tx.SessionForget()},
	}
	// Each row is an item keyed by its session's name (widget.SessionRow).
	for _, s := range g.Sessions {
		item(c, t, s.Name, func() {
			if cv, ok := g.Resumes[s.Name]; ok && s.State == widget.SessionResumable {
				// Like a history row, the whole row resumes (§9.13): there is
				// no session left to show.
				r := widget.SessionRow(c, s, s.Name == m.Shown, resumable)
				nav.row(r.Row)
				switch {
				case (r.Row.Clicked() || r.Resume || r.Menu == resumableResume) && !m.NoTmux:
					m.do(Action{Kind: DoResume, Session: s.Name, Project: g.Project, Dir: g.Dir, Agent: cv.Agent, ID: cv.ID})
				case r.Menu == resumableForget:
					m.do(Action{Kind: DoForgetSession, Session: s.Name})
				}
				return
			}
			r := widget.SessionRow(c, s, s.Name == m.Shown, menu)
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
		})
	}
	n := len(g.History)
	if n == 0 {
		return
	}
	open := m.history[g.Dir]
	item(c, t, "history-"+g.Dir, func() {
		b := ui.ButtonBase(c).Height(t.Height.Control).Radius(t.Radius.Md).Padding(0, theme.Space(2)).
			Gap(theme.Space(2)).AlignItems(ui.Center).TextColor(t.Color.TextMuted).
			Label(tx.SidebarHistory(n)).Expanded(open)
		nav.row(b)
		if b.Hovered() {
			b.Background(t.Color.StateHover)
		}
		if b.Clicked() {
			open = !open
			if m.history == nil {
				m.history = map[string]bool{}
			}
			m.history[g.Dir] = open
			if open {
				m.do(Action{Kind: DoHistory, Project: g.Project, Dir: g.Dir})
			}
		}
		chevron := icons.ChevronRight
		if open {
			chevron = icons.ChevronDown
		}
		b.Children(func() {
			icons.Icon(c, icons.History, t.Icon.Small)
			text(c, tx.SidebarHistory(n), t.Type.Small, t.Color.TextMuted).Grow(1)
			icons.Icon(c, chevron, t.Icon.Small)
		})
	})
	if !open {
		return
	}
	shown := g.History[:min(n, maxHistoryRows)]
	for _, h := range shown {
		item(c, t, "h-"+g.Dir+"-"+h.Agent+"-"+h.ID, func() {
			row := historyRow(c, t, m, g, h)
			// Without tmux the rows are off, and take no focus.
			if !m.NoTmux {
				nav.row(row)
			}
		})
	}
	if n > len(shown) {
		item(c, t, "more-"+g.Dir, func() {
			text(c, tx.SidebarHistoryMore(n-len(shown)), t.Type.Caption, t.Color.TextMuted).
				Padding(theme.Space(1), theme.Space(2), theme.Space(1), theme.Space(7))
		})
	}
}

// browseProjectButton builds a group header's Browse files (§9.13) and the
// line between it and the agents' buttons, shown while the pointer or the
// keyboard's focus is on the header, else out of the way, lest it crowd:
// it takes no room then, and the name gives way to it as it shows. Hidden,
// it stays in Tab's way, to show as Tab comes to it. It reports whether
// the keyboard's focus is on it.
func browseProjectButton(c *ui.Context, t *theme.Tokens, m *Model, g Group, show bool) bool {
	tx := locales.In(c.Locale())
	focused := false
	wrap := ui.Row(c.Key("browse")).Shrink(0).AlignItems(ui.Center)
	wrap.Children(func() {
		b := widget.IconButton(c, icons.FolderOpen, tx.OpenBrowseProject(textsafe.Line(g.Project, 64)), widget.Compact()).
			Shrink(0)
		if !b.Hovered() && !b.Pressed() {
			// As quiet as the agents' buttons beside it until the pointer
			// comes to it.
			b.TextColor(t.Color.TextMuted)
		}
		focused = b.FocusVisible()
		show = show || focused
		if b.Clicked() {
			m.do(Action{Kind: DoBrowseProject, Project: g.Project, Dir: g.Dir})
		}
		if show {
			ui.Box(c).Size(1, theme.Space(3)).Shrink(0).Margin(0, theme.Space(.75)).Background(t.Color.Border)
		}
	})
	if !show {
		wrap.Width(0).Clip().Opacity(0)
	}
	return focused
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
type groupHead struct{ project, dir string }

// moreKey keys whether a group header's … menu is open.
type moreKey struct{}

// maxHistoryRows is how many conversations an open history lists.
const maxHistoryRows = 20

// historyRow is one conversation of a project's history (§9.13): the
// agent's mark, its title and the day it was last updated. The row is
// Resume, which makes a session in the project resuming it, and a Resume
// button takes the day's place while the pointer or the keyboard focus is
// on the row, as a session row's … does. Its title is the server's. It
// returns the row.
func historyRow(c *ui.Context, t *theme.Tokens, m *Model, g Group, h Conversation) ui.Element {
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
	resume := row.Clicked()
	row.Children(func() {
		mark := h.Mark
		if mark == 0 {
			mark = icons.Bot
		}
		icon(c, mark, t.Icon.Small, t.Color.TextMuted).Shrink(0)
		text(c, title, t.Type.Small, col).SingleLine().Grow(1).Shrink(1).MinWidth(0)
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
			resume = resume || b.Clicked()
			if !shown && !h.Updated.IsZero() {
				ui.Row(c).Absolute().Top(0).Bottom(0).Right(0).AlignItems(ui.Center).Children(func() {
					text(c, day(c.Locale(), h.Updated), t.Type.Caption, t.Color.TextMuted).SingleLine()
				})
			}
		})
	})
	if resume {
		m.do(Action{Kind: DoResume, Project: g.Project, Dir: g.Dir, Agent: h.Agent, ID: h.ID})
	}
	return row
}

// newButton builds a + that opens the new-session popover from from, off
// without tmux (§9.13), and the popover below it.
func newButton(c *ui.Context, m *Model, from newFrom) ui.Element {
	b := plusButton(c, m)
	newSessionPopover(c, theme.Of(c), m, b, from)
	return b
}

// plusButton is newButton without its popover, of which the window has one for
// each place it opens from: another stack's + moves the focus there first.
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

// show shows session name in the center, giving it a tab if it has none.
func show(m *Model, name string) {
	mounted := contains(m.Mounted, name)
	m.ShowForUser(name)
	if mounted {
		return
	}
	m.do(Action{Kind: DoOpenSession, Session: name})
}

// session returns the session named name.
func (m *Model) session(name string) (widget.Session, bool) {
	for _, g := range m.Groups {
		for _, s := range g.Sessions {
			if s.Name == name {
				return s, true
			}
		}
	}
	return widget.Session{}, false
}
