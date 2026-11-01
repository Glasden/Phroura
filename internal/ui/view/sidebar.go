package view

import (
	"github.com/egoist/mygo/ui"

	"glaterm/internal/textsafe"
	"glaterm/internal/ui/icons"
	"glaterm/internal/ui/locales"
	"glaterm/internal/ui/theme"
	"glaterm/internal/ui/widget"
)

// The items of a session row's menu (§9.16), in this order.
const (
	menuOpen = iota
	menuRename
	menuCopyName
	_ // the separator
	menuClose
)

// sidebar builds the left column (§2.1, §9.13): new session and settings
// on top, then the sessions by project.
func sidebar(c *ui.Context, t *theme.Tokens, m *Model, slot ui.Element) {
	tx := locales.In(c.Locale())
	menu := []widget.MenuItem{
		{Icon: icons.SquareTerminal, Label: tx.SessionMenuOpen()},
		{Icon: icons.Pencil, Label: tx.SessionMenuRename()},
		{Icon: icons.Copy, Label: tx.SessionMenuCopyName()},
		{Separator: true},
		{Icon: icons.Trash2, Label: tx.SessionMenuClose(), Danger: true},
	}
	room := t.Focus.Room()
	// The rows line up with the islands' gap from the window's edge, the
	// focus ring's room inside the scroll included.
	slot.Column().Padding(theme.Space(1), 0, theme.Space(2), t.Layout.Gap-room).Gap(theme.Space(.5)).Children(func() {
		ui.Row(c).Height(t.Height.Control+theme.Space(1)).Shrink(0).Padding(0, room, 0, room+theme.Space(2)).
			AlignItems(ui.Center).Children(func() {
			text(c, tx.SidebarSessions(), t.Type.Caption, t.Color.TextMuted).FontWeight(theme.Medium).Grow(1)
			if widget.IconButton(c, icons.Plus, tx.SidebarNewSession()).Clicked() {
				m.do(Action{Kind: DoNewSession})
			}
			if widget.IconButton(c, icons.Settings, tx.SidebarSettings()).Clicked() {
				m.Page = PageSettings
			}
		})
		ui.Scroll(c).Grow(1).Shrink(1).MinHeight(0).Children(func() {
			ui.Column(c).Padding(0, room).Gap(theme.Space(.5)).Children(func() {
				for i, g := range m.Groups {
					group(c, t, m, g, i == 0, menu)
				}
			})
		})
	})
}

// group builds one project's sessions under its name and its agents'
// one-click buttons, and its collapsed history (§9.13).
func group(c *ui.Context, t *theme.Tokens, m *Model, g Group, first bool, menu []widget.MenuItem) {
	tx := locales.In(c.Locale())
	top := theme.Space(3)
	if first {
		top = theme.Space(1)
	}
	// The project's name, and a button for each agent shown on the rows,
	// lined up with the rows' … buttons.
	ui.Row(c).Padding(top, theme.Space(2), theme.Space(1), theme.Space(2)).Gap(theme.Space(1)).
		AlignItems(ui.Center).Children(func() {
		text(c, textsafe.Line(g.Project, 64), t.Type.Caption, t.Color.TextMuted).FontWeight(theme.Medium).
			SingleLine().Grow(1).Shrink(1).MinWidth(0)
		for _, a := range m.Settings.Agents {
			if !a.Shown {
				continue
			}
			b := widget.IconButton(c.Key("new-"+a.Kind), a.Icon, tx.SidebarNewAgentSession(a.Name), widget.Compact()).
				Shrink(0)
			if !b.Hovered() && !b.Pressed() {
				// As quiet as the project's name until the pointer comes.
				b.TextColor(t.Color.TextMuted)
			}
			if b.Clicked() {
				m.do(Action{Kind: DoNewSession, Project: g.Project, Dir: g.Dir, Agent: a.Kind})
			}
		}
	})
	for _, s := range g.Sessions {
		r := widget.SessionRow(c.Key(s.Name), s, s.Name == m.Shown, menu)
		switch {
		case r.Row.Clicked() || r.Menu == menuOpen:
			show(m, s.Name)
		case r.Menu == menuRename:
			m.do(Action{Kind: DoRenameSession, Session: s.Name})
		case r.Menu == menuCopyName:
			c.WriteClipboard(s.Name)
		case r.Menu == menuClose:
			m.do(Action{Kind: DoCloseSession, Session: s.Name})
		}
	}
	if g.History > 0 {
		b := ui.ButtonBase(c).Height(t.Height.Control).Radius(t.Radius.Md).Padding(0, theme.Space(2)).
			Gap(theme.Space(2)).AlignItems(ui.Center).TextColor(t.Color.TextMuted).
			Label(tx.SidebarHistory(g.History))
		if b.Hovered() {
			b.Background(t.Color.StateHover)
		}
		if b.Clicked() {
			m.do(Action{Kind: DoHistory, Project: g.Project})
		}
		b.Children(func() {
			icons.Icon(c, icons.History, t.Icon.Small)
			text(c, tx.SidebarHistory(g.History), t.Type.Small, t.Color.TextMuted).Grow(1)
			icons.Icon(c, icons.ChevronRight, t.Icon.Small)
		})
	}
}

// show shows session name in the center, giving it a tab if it has none.
func show(m *Model, name string) {
	m.Shown = name
	for _, n := range m.Mounted {
		if n == name {
			return
		}
	}
	m.Mounted = append(m.Mounted, name)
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
