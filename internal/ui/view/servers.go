package view

import (
	"github.com/egoist/mygo/ui"

	"phroura/internal/textsafe"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

// The left column with the window's servers in sections, and what the window
// builds of its other servers (ADR-0088, DESIGN §9.13).

// serverBox identifies a server's section in the left column.
type serverBox string

// serversSidebar is the left column while the window has two or more
// servers: under the heading, each server's section in the order they came,
// its header and then its projects and sessions as the column shows one
// server's.
func serversSidebar(c *ui.Context, t *theme.Tokens, m *Model, slot ui.Element) {
	tx := locales.In(c.Locale())
	room := t.Focus.Room()
	// The pointer on the column holds the cards SessionsOnly would fold away
	// (ADR-0116), in every section.
	hover := slot.Hovered()
	slot.Column().Padding(theme.Space(1), 0, theme.Space(2), t.Layout.Gap-room).Gap(theme.Space(.5)).Children(func() {
		ui.Row(c).Height(t.Height.Control+theme.Space(1)).Shrink(0).Padding(0, room, 0, room+theme.Space(2)).
			AlignItems(ui.Center).Children(func() {
			// Projects are each server's: their + is in the server's header.
			text(c, tx.SidebarServers(), t.Type.Caption, t.Color.TextMuted).FontWeight(theme.Medium).Grow(1)
			if widget.IconButton(c, icons.Settings, tx.SidebarSettings()).Clicked() {
				m.Page = PageSettings
			}
		})
		ui.Scroll(c.Key("servers")).Grow(1).Shrink(1).MinHeight(0).Children(func() {
			ui.Column(c).Padding(0, room).Gap(theme.Space(.5)).Children(func() {
				first := true
				// follow: something in a section before folds, unfolds, comes
				// or goes, moving the ones after it in every frame, which
				// they follow as it is. Else they slide where the sections
				// before them move them, as a project's card comes or goes.
				follow := false
				for _, s := range m.Servers {
					if s.Model == nil {
						continue
					}
					box := ui.Column(c.Key(serverBox(s.Key))).Gap(t.ProjectCard.Gap)
					if !follow {
						box.Transition(t.Motion.Move())
					}
					box.Children(func() {
						if serverSection(c, t, m, s, first, hover) {
							follow = true
						}
					})
					first = false
				}
			})
		})
	})
}

// serverSection is one server's section: its header, then what the column
// shows of one server, or before its first connection a line saying where it
// is, folding away under the header as one piece (§9.13). It reports whether
// something in it folds, unfolds, comes or goes.
func serverSection(c *ui.Context, t *theme.Tokens, win *Model, s ServerSection, first, hover bool) bool {
	f, name := serverHeader(c, t, win, s, first)
	// Unless its groups are built in this frame, none of them shows to be
	// held (ADR-0116).
	kept := s.Model.idleKept
	s.Model.idleKept = nil
	if serverBodyEmpty(s) {
		return f.moving
	}
	moving := false
	body := f.body(c, foldBody{}, t.ProjectCard.Gap, func(ui.Element) {
		s.Model.idleKept = kept
		moving = serverBody(c, t, s, hover)
	})
	if !f.open && body.Valid() && body.FocusWithin() {
		// It folds away with the keyboard in it: the header's name takes it.
		name.Focus()
	}
	return f.moving || moving
}

// serverBodyEmpty reports whether a server's header has nothing under it to
// fold: its sessions' first list is still to come.
func serverBodyEmpty(s ServerSection) bool {
	sm := s.Model
	return sm.ListHeld && !sm.Start && (sm.Host.Passphrase == nil || s.Current)
}

// serverBody builds what a server's header folds: what the column shows of
// one server, or before its first connection a line saying where it is. It
// reports whether something in it folds, unfolds, comes or goes.
func serverBody(c *ui.Context, t *theme.Tokens, s ServerSection, hover bool) bool {
	tx := locales.In(c.Locale())
	sm := s.Model
	line := func(msg string) {
		para(c, msg, t.Type.Small, t.Color.TextMuted).LineHeight(t.Type.LineHeight).
			Padding(theme.Space(.5), theme.Space(2), theme.Space(1), theme.Space(2))
	}
	switch {
	case sm.Host.Passphrase != nil && !s.Current:
		line(tx.ConnNeedPassphrase())
		if sm.Start {
			return false
		}
	case sm.Start && sm.Host.State == ConnDisconnected:
		line(problemText(tx, sm.Host.Problem, textsafe.Line(sm.Host.Alias, 64)))
		return false
	case sm.Start:
		line(tx.ServerConnectingLine())
		return false
	}
	if sm.NoTmux {
		ui.Column(c.Key("no-tmux")).Transition(t.Motion.List()).Children(func() { noTmux(c, t) })
	}
	if len(sm.Groups) == 0 && !sm.NoTmux {
		line(tx.ProjectsEmptyTitle())
		return false
	}
	return sidebarGroups(c, t, sm, sessionMenu(tx, sm), hover)
}

// serverHeader is a server's header (§9.13, ADR-0092): the connection's dot,
// the server's name, which folds the section, and while it is not connected
// a word saying where it is; folded, the most urgent of its sessions'
// markers. Then + to add a project on it and its menu's button, shown while
// the pointer or the keyboard's focus is on the header, or the menu or the
// add popover is open, and else out of the way. It returns the section's
// fold, which its name opens and closes and its chevron follows, and the
// name's button.
func serverHeader(c *ui.Context, t *theme.Tokens, win *Model, s ServerSection, first bool) (sideFold, ui.Element) {
	tx := locales.In(c.Locale())
	sm := s.Model
	name := textsafe.Line(s.Name, 64)
	folded := sm.serverFolded
	top := theme.Space(4)
	if first {
		top = theme.Space(1)
	}
	// Control high whether its buttons show or not.
	row := ui.Row(c.Key("server-head")).Margin(top-theme.Space(.5), 0, 0, 0).Height(t.Height.Control).
		Padding(0, theme.Space(2)).Gap(theme.Space(1)).AlignItems(ui.Center).
		Radius(t.Radius.Md).Transition(t.Motion.Colors())
	// keys: the keyboard's focus was on the header's name or one of its
	// buttons in the last frame, which then show as they do for the pointer.
	keys := ui.Local(row, serverKeys{}, func() bool { return false })
	open := ui.Local(row, serverMenuKey{}, func() bool { return false })
	hovered := row.Hovered()
	if hovered {
		row.Background(t.Color.StateHover)
	}
	nameCol := t.Color.TextSecondary
	if s.Current {
		nameCol = t.Color.Text
	}
	quiet := func(b ui.Element) {
		if !b.Hovered() && !b.Pressed() {
			b.TextColor(t.Color.TextMuted)
		}
	}
	var fold, more ui.Element
	var f sideFold
	focused := false
	row.Children(func() {
		fold = ui.ButtonBase(c.Key("fold")).Grow(1).Shrink(1).MinWidth(0).AlignSelf(ui.Stretch).
			Gap(theme.Space(1.5)).AlignItems(ui.Center).Justify(ui.Start)
		focused = fold.FocusVisible()
		if fold.Clicked() {
			folded = !folded
			sm.serverFolded = folded
		}
		label := tx.GroupCollapse(name)
		if folded {
			label = tx.GroupExpand(name)
		}
		fold.Label(label).Expanded(!folded)
		f = foldOf(t, fold, !folded)
		fold.Children(func() {
			dot(c, 6, connColor(t, sm.Host.State))
			text(c, name, t.Type.Title, nameCol).SingleLine().Shrink(1).MinWidth(0)
			if w := serverStateWord(tx, sm); w != "" {
				text(c, w, t.Type.Caption, t.Color.TextMuted).SingleLine().Shrink(0)
			}
			if folded {
				ui.Box(c.Key("marker")).Shrink(0).Children(func() { widget.GroupMarker(c, sm.allSessions()) })
			}
			if folded || hovered || fold.FocusVisible() || f.moving {
				foldChevron(c, t, f, nameCol)
			}
		})
		acts := ui.Row(c.Key("actions")).Shrink(0).Gap(theme.Space(1)).AlignItems(ui.Center)
		acts.Children(func() {
			// Before its first connection there is no server to choose
			// folders on.
			add := widget.IconButton(c.Key("add"), icons.Plus, tx.ServerAddProject(name), widget.Compact(), widget.Disabled(sm.Start)).
				Shrink(0)
			quiet(add)
			if add.Clicked() {
				toggleAdd(sm, addFromSidebar)
			}
			addProjectPopover(c, t, sm, add, addFromSidebar)
			more = widget.IconButton(c.Key("more"), icons.Ellipsis, tx.ServerMore(name), widget.Compact()).Shrink(0)
			if !*open {
				quiet(more)
			}
			focused = focused || add.FocusVisible() || more.FocusVisible()
		})
		if !hovered && !*keys && !*open && !sm.forms.project.addOpen[addFromSidebar] {
			// Out of the way, the name taking their room; hidden, they stay
			// in Tab's way, to show as Tab comes to them.
			acts.Width(0).Clip().Opacity(0)
		}
	})
	items, run := serverMenu(tx, win, s)
	if more.Clicked() {
		*open = !*open
	}
	if i := widget.Menu(c, more, open, items); i >= 0 {
		run[i]()
	}
	// A secondary click goes to the innermost control under the pointer:
	// the name's button, else the header around it.
	for _, target := range []ui.Element{fold, row} {
		if i := widget.ContextMenu(c, target, items); i >= 0 {
			run[i]()
		}
	}
	if focused != *keys {
		*keys = focused
		c.Invalidate()
	}
	return f, fold
}

// serverMenuKey keys the open state of a server header's menu, and
// serverKeys whether the keyboard's focus was on the header.
type (
	serverMenuKey struct{}
	serverKeys    struct{}
)

// serverMenu is a server header's menu, and what each item does (§9.13):
// while it is not connected retrying, as the status bar does, and the
// failure's details; the server's settings; and taking it out of the window,
// with no confirmation: its sessions go on, and adding it again brings them
// back.
func serverMenu(tx locales.Messages, win *Model, s ServerSection) ([]widget.MenuItem, []func()) {
	sm := s.Model
	var items []widget.MenuItem
	var acts []func()
	add := func(item widget.MenuItem, act func()) {
		items, acts = append(items, item), append(acts, act)
	}
	if sm.Host.Passphrase != nil && !s.Current {
		// Its dialog shows with the server (connDialogsView).
		add(widget.MenuItem{Icon: icons.KeyRound, Label: tx.PassphraseTitle()}, func() { sm.do(Action{Kind: DoChooseServer}) })
	}
	switch {
	case sm.Host.State == ConnReconnecting:
		add(widget.MenuItem{Icon: icons.RotateCw, Label: tx.ConnRetryNow()}, func() { sm.do(Action{Kind: DoRetryConnection}) })
	case sm.Host.State == ConnDisconnected && sm.Start:
		// Never connected: made again, as the start page's host rows do.
		add(widget.MenuItem{Icon: icons.RotateCw, Label: tx.ConnReconnect()}, func() { sm.do(Action{Kind: DoConnect, Name: sm.Host.Alias}) })
	case sm.Host.State == ConnDisconnected:
		add(widget.MenuItem{Icon: icons.RotateCw, Label: tx.ConnReconnect()}, func() { sm.do(Action{Kind: DoRetryConnection}) })
	}
	if sm.Host.State == ConnDisconnected && sm.Host.Detail != nil {
		add(widget.MenuItem{Icon: icons.Info, Label: tx.ConnDetails()}, func() { sm.conn.details = true })
	}
	add(sessionsOnlyItem(tx, sm), func() { toggleSessionsOnly(sm) })
	add(widget.MenuItem{Icon: icons.Settings, Label: tx.ServerMenuSettings()}, func() {
		// The page goes along to the server chosen (ADR-0088 §2).
		win.Page = PageSettings
		if !s.Current {
			sm.do(Action{Kind: DoChooseServer})
		}
	})
	add(widget.MenuItem{Separator: true}, func() {})
	add(widget.MenuItem{Icon: icons.Unplug, Label: tx.ServerMenuDisconnect()}, func() { sm.do(Action{Kind: DoDisconnectServer}) })
	return items, acts
}

// settingsServerHeading heads the navigation's server group (ADR-0105): the
// current server's name, and what holds it from connecting; with several in
// the window, the list of them in its place.
func settingsServerHeading(c *ui.Context, t *theme.Tokens, m *Model) {
	tx := locales.In(c.Locale())
	if len(m.Servers) > 1 {
		ui.Column(c).Shrink(0).Margin(theme.Space(3), 0, 0, 0).Children(func() {
			settingsServerPick(c, t, m)
		})
		return
	}
	navHeading(c, t, func() {
		navHeadingText(c, t, currentServerName(tx, m))
		if w := serverStateWord(tx, m); w != "" && m.Host.Alias != "" {
			text(c, w, t.Type.Caption, t.Color.TextMuted).Shrink(0)
		}
	})
}

// settingsServerPick is the list of the window's servers heading the
// navigation's server group (§11, ADR-0088, ADR-0105): choosing one shows it,
// as a click on one of its sessions does, and the page stays, editing the
// settings kept for it.
func settingsServerPick(c *ui.Context, t *theme.Tokens, m *Model) {
	tx := locales.In(c.Locale())
	options := make([]widget.Option[string], 0, len(m.Servers))
	for _, s := range m.Servers {
		if s.Model == nil {
			continue
		}
		if s.Current {
			m.serverPick = s.Key
		}
		options = append(options, widget.Option[string]{Value: s.Key, Label: textsafe.Line(s.Name, 64), Detail: serverStateWord(tx, s.Model)})
	}
	ui.Column(c.Key("server-pick")).Shrink(0).Children(func() {
		widget.Select(c, &m.serverPick, options).Label(tx.SettingsServerPick())
	})
	for _, s := range m.Servers {
		if s.Model != nil && !s.Current && s.Key == m.serverPick {
			s.Model.do(Action{Kind: DoChooseServer})
		}
	}
}

// serverStateWord is the word after a server's name while it is not
// connected (§9.13), "" while it is.
func serverStateWord(tx locales.Messages, m *Model) string {
	if m.Host.Passphrase != nil {
		return tx.ConnNeedPassphrase()
	}
	switch m.Host.State {
	case ConnConnecting:
		return tx.ServerStateConnecting()
	case ConnReconnecting:
		return tx.ServerStateReconnecting()
	case ConnDisconnected:
		if m.Start {
			return tx.ServerStateUnreachable()
		}
		return tx.ServerStateDisconnected()
	}
	return ""
}

// allSessions are the sessions of all of m's groups.
func (m *Model) allSessions() []widget.Session {
	var ss []widget.Session
	for _, g := range m.Groups {
		ss = append(ss, g.Sessions...)
	}
	return ss
}

// markBehind marks the window's other servers' models as behind the current
// one, m, for this frame (ADR-0088).
func markBehind(m *Model) {
	m.behind = false
	for _, s := range m.Servers {
		if s.Model != nil && s.Model != m {
			s.Model.behind = true
		}
	}
}

// behindMounts mounts the captures and the agent-driven web tabs of the
// window's other servers, which go on behind the one shown (ADR-0088): in a
// row of no height under the title bar, as captureMount does the current
// one's. The row is there in every frame, lest the elements after it change
// identity as it comes and goes.
func behindMounts(c *ui.Context, t *theme.Tokens, m *Model) {
	box := ui.Column(c.Key("behind-mounts")).Height(0).Shrink(0)
	if len(m.Servers) < 2 {
		return
	}
	box.Children(func() {
		for _, s := range m.Servers {
			if s.Model == nil || s.Model == m {
				continue
			}
			ui.Column(c.Key(serverBox(s.Key))).Height(0).Shrink(0).Children(func() {
				captureMount(c, t, s.Model)
				browserMounts(c, t, s.Model)
			})
		}
	})
}

// behindDialogs builds the dialogs of the window's other servers, which
// their sections of the left column open: a session's renaming and closing,
// and the files with unsaved changes that closing asks about, a project's,
// and their connections' details. A passphrase or a host key's question
// waits till the user shows the server (connDialogsView).
func behindDialogs(c *ui.Context, t *theme.Tokens, m *Model) {
	for _, s := range m.Servers {
		if s.Model == nil || s.Model == m {
			continue
		}
		sessionDialogs(c, t, s.Model)
		connDialogsView(c, t, s.Model)
		unsavedDialog(c, s.Model)
	}
}

// noticeScope begins the IDs of m's toasts: its server's, the same in front
// and behind, so a download begun on one and ended on the other takes the
// place of its own toast, and another server's toasts keep theirs.
func noticeScope(m *Model) string { return m.Host.Alias + "\x00" }

// behindNotices shows the toasts of the window's other servers, each of its
// own server: their actions go to it, their keys apart from the others'.
func behindNotices(c *ui.Context, m *Model) {
	for _, s := range m.Servers {
		if s.Model != nil && s.Model != m {
			showNotices(c, s.Model, noticeScope(s.Model))
		}
	}
}
