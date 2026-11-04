package view

import (
	"github.com/egoist/mygo/ui"

	"phroura/internal/textsafe"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

// center builds the terminal island (§2.1, §9.12): the sessions' tabs and
// the shown session's terminal, and, while the right island is hidden, the
// oldest pending card floating at its bottom right (§3.1).
func center(c *ui.Context, t *theme.Tokens, m *Model, slot ui.Element) {
	tx := locales.In(c.Locale())
	ti := t.TerminalIsland
	ti.Elevation.Apply(slot.Background(ti.Background).Radius(ti.Radius)).Clip().Column().Children(func() {
		if m.Start {
			// No connection yet: no tabs to show, nor sessions to make.
			startPage(c, t, m)
			return
		}
		ui.Row(c).Height(t.Height.TabBar).Shrink(0).AlignItems(ui.Center).Padding(0, theme.Space(2), 0, 0).
			BorderWidth(0, 0, 1, 0).BorderColor(t.Color.Hairline).Children(func() {
			tabs := make([]widget.Tab, len(m.Mounted))
			chosen := -1
			for i, name := range m.Mounted {
				s, _ := m.session(name)
				tabs[i] = widget.Tab{
					Title:    textsafe.Line(name, 64),
					Pending:  s.State == widget.SessionPending || s.State == widget.SessionWaiting,
					Closable: true,
					Movable:  true,
					ID:       name,
				}
				if name == m.Shown {
					chosen = i
				}
			}
			was := chosen
			r := widget.TabStrip(c, &chosen, tabs)
			r.Bar.Shrink(1).MinWidth(0)
			closed := r.Closed
			if chosen != was && chosen >= 0 {
				m.Shown = m.Mounted[chosen]
			}
			if r.MoveFrom >= 0 {
				// The user's order (§9.12), kept with the window's tabs
				// (§2.2); the tab shown stays shown.
				m.Mounted = widget.Moved(m.Mounted, r.MoveFrom, r.MoveTo)
				closed = -1
			}
			if closed >= 0 {
				// Closing a tab detaches; the session keeps running (§9.12).
				m.do(Action{Kind: DoDetach, Session: m.Mounted[closed]})
				m.Mounted = append(m.Mounted[:closed:closed], m.Mounted[closed+1:]...)
				if m.Shown != "" && !contains(m.Mounted, m.Shown) {
					m.Shown = ""
					if len(m.Mounted) > 0 {
						m.Shown = m.Mounted[min(closed, len(m.Mounted)-1)]
					}
				}
			}
			if b := newButton(c, m, newFromTabBar); b.Clicked() {
				toggleNew(m, newFromTabBar)
			}
			grow(c)
			if m.Branch != "" {
				ui.Row(c).Gap(theme.Space(1)).AlignItems(ui.Center).Shrink(0).Children(func() {
					icon(c, icons.GitBranch, t.Icon.Small, t.Color.TextMuted)
					text(c, textsafe.Line(m.Branch, 48), t.Type.Small, t.Color.TextMuted)
				})
			}
		})
		// The terminal and the empty states alternate here: each has a key
		// of its own, and each session's terminal too (AGENTS.md pitfalls).
		switch {
		case m.Shown != "" && m.Ended[m.Shown]:
			// The tmux session exited: its tab stays until the user closes
			// it (§9.12).
			name := m.Shown
			ui.Column(c.Key("ended-" + name)).Grow(1).Shrink(1).MinHeight(0).Children(func() {
				if g, cv, ok := m.resumeOf(name); ok && !m.NoTmux {
					// The agent's conversation is known: resuming it beats
					// a new shell of the same name (§9.12).
					empty(c, t, icons.SquareTerminal, tx.TerminalSessionEnded(), tx.TerminalSessionEndedDesc(), tx.TerminalResumeAgent(), func() {
						m.do(Action{Kind: DoResume, Session: name, Project: g.Project, Dir: g.Dir, Agent: cv.Agent, ID: cv.ID})
					})
					return
				}
				empty(c, t, icons.SquareTerminal, tx.TerminalSessionEnded(), tx.TerminalSessionEndedDesc(), tx.TerminalReopen(), func() {
					m.do(Action{Kind: DoOpenSession, Session: name})
				})
			})
		case m.Shown != "" && m.NoSlot[m.Shown]:
			// The server refused one more session: nothing ended (§9.12).
			name := m.Shown
			ui.Column(c.Key("no-slot-" + name)).Grow(1).Shrink(1).MinHeight(0).Children(func() {
				empty(c, t, icons.SquareTerminal, tx.TerminalNoSlot(), tx.TerminalNoSlotDesc(), tx.TerminalNoSlotRetry(), func() {
					m.do(Action{Kind: DoOpenSession, Session: name})
				})
			})
		case m.Terminal != nil && m.Shown != "":
			// The user showed it, opening the window, choosing the session or
			// leaving the settings: typing goes there (§8 rule 6).
			slot := ui.Box(c.Key("terminal-" + m.Shown)).Grow(1).Shrink(1).MinHeight(0)
			term := m.Terminal(c, slot).AutoFocus().Bind(&m.focus.term)
			if m.Host.State == ConnDisconnected || m.Host.State == ConnReconnecting {
				offline(c, t)
			}
			if m.Search.Open && m.Search.Session == m.Shown {
				searchBar(c, t, m)
			}
			// Over the bar as well: files dragged onto it go up all the same.
			fileDrop(c, t, m, term)
		default:
			ui.Column(c.Key("no-tab")).Grow(1).Shrink(1).MinHeight(0).Children(func() {
				action := tx.SidebarNewSession()
				if m.NoTmux {
					action = ""
				}
				b := empty(c, t, icons.SquareTerminal, tx.EmptyNoTabTitle(), tx.EmptyNoTabDesc(), action, func() {
					toggleNew(m, newFromEmpty)
				})
				if b.Valid() {
					newSessionPopover(c, t, m, b, newFromEmpty)
				}
			})
		}
		floatingCards(c, t, m)
	})
}

// offline lies over the terminal, under the tab bar, while the connection
// is down (§9.12): the terminal keeps its content under a Scrim, and a
// banner at its top says that typing goes nowhere. It takes no pointer:
// the user can still select and copy what the terminal shows.
func offline(c *ui.Context, t *theme.Tokens) {
	tx := locales.In(c.Locale())
	ui.Column(c.Key("offline")).Absolute().Top(t.Height.TabBar).Left(0).Right(0).Bottom(0).
		Background(t.TerminalIsland.Offline).PassThrough().AlignItems(ui.Center).
		Padding(theme.Space(3), theme.Space(3), 0, theme.Space(3)).Transition(t.Motion.Fade()).Children(func() {
		ui.Row(c).Height(t.Height.Control).Padding(0, theme.Space(3)).Gap(theme.Space(2)).AlignItems(ui.Center).
			Radius(t.Radius.Pill).Background(t.Color.Raised).Border(1, t.Color.Hairline).Shrink(1).MinWidth(0).
			Children(func() {
				icon(c, icons.WifiOff, t.Icon.Small, t.Color.Danger)
				text(c, tx.TerminalOffline(), t.Type.Small, t.Color.Text).Shrink(1).MinWidth(0)
			})
	})
}

// floating returns the request to float over the terminal while the right
// island is hidden: the oldest of the shown session's, nil for none.
func (m *Model) floating() *Request {
	for i := range m.Pending {
		r := &m.Pending[i]
		if r.Session == m.Shown && !r.Expired {
			return r
		}
	}
	return nil
}

func contains(s []string, v string) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}

// empty builds an empty state centered in its parent (§9.15): an icon, a
// title, a description and at most one primary button.
func empty(c *ui.Context, t *theme.Tokens, n icons.Name, title, desc, action string, do func()) ui.Element {
	var b ui.Element
	ui.Column(c).Fill().Center().Gap(theme.Space(2)).Padding(theme.Space(6)).Children(func() {
		icon(c, n, t.Icon.Large, t.Color.TextMuted)
		para(c, title, t.Type.Heading, t.Color.Text).TextAlign(ui.Center).MaxWidth(360)
		if desc != "" {
			para(c, desc, t.Type.Small, t.Color.TextMuted).TextAlign(ui.Center).MaxWidth(360)
		}
		if action != "" {
			ui.Box(c).Padding(theme.Space(2), 0, 0, 0).Children(func() {
				b = widget.Button(c, widget.Primary, action)
				if b.Clicked() && do != nil {
					do()
				}
			})
		}
	})
	return b
}
