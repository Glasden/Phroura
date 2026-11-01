package view

import (
	"github.com/egoist/mygo/ui"

	"glaterm/internal/textsafe"
	"glaterm/internal/ui/icons"
	"glaterm/internal/ui/locales"
	"glaterm/internal/ui/theme"
	"glaterm/internal/ui/widget"
)

// center builds the terminal island (§2.1, §9.12): the sessions' tabs and
// the shown session's terminal, and, while the right island is hidden, the
// oldest pending card floating at its bottom right (§3.1).
func center(c *ui.Context, t *theme.Tokens, m *Model, slot ui.Element) {
	tx := locales.In(c.Locale())
	ti := t.TerminalIsland
	ti.Elevation.Apply(slot.Background(ti.Background).Radius(ti.Radius)).Clip().Column().Children(func() {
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
				}
				if name == m.Shown {
					chosen = i
				}
			}
			was := chosen
			bar, closed := widget.TabBar(c, &chosen, tabs)
			bar.Shrink(1).MinWidth(0)
			if chosen != was && chosen >= 0 {
				m.Shown = m.Mounted[chosen]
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
			if widget.IconButton(c, icons.Plus, tx.SidebarNewSession()).Clicked() {
				m.do(Action{Kind: DoNewSession})
			}
			grow(c)
			if m.Branch != "" {
				ui.Row(c).Gap(theme.Space(1)).AlignItems(ui.Center).Shrink(0).Children(func() {
					icon(c, icons.GitBranch, t.Icon.Small, t.Color.TextMuted)
					text(c, textsafe.Line(m.Branch, 48), t.Type.Small, t.Color.TextMuted)
				})
			}
		})
		// The terminal and the empty state alternate here: each has a key of
		// its own, and each session's terminal too (AGENTS.md pitfalls).
		if m.Terminal != nil && m.Shown != "" {
			// The user showed it, opening the window, choosing the session or
			// leaving the settings: typing goes there (§8 rule 6).
			slot := ui.Box(c.Key("terminal-" + m.Shown)).Grow(1).Shrink(1).MinHeight(0)
			m.Terminal(c, slot).AutoFocus().Bind(&m.focus.term)
		} else {
			ui.Column(c.Key("no-tab")).Grow(1).Shrink(1).MinHeight(0).Children(func() {
				empty(c, t, icons.SquareTerminal, tx.EmptyNoTabTitle(), tx.EmptyNoTabDesc(), tx.SidebarNewSession(), func() {
					m.do(Action{Kind: DoNewSession})
				})
			})
		}
		if m.Panes.RightHidden {
			if r := m.floating(); r != nil {
				cd := t.Card
				ui.Box(c.Key("floating-card")).Absolute().Right(cd.Inset).Bottom(cd.Inset).Width(cd.Width).
					Children(func() { requestCard(c, t, m, r, cardFloating) })
			}
		}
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
func empty(c *ui.Context, t *theme.Tokens, n icons.Name, title, desc, action string, do func()) {
	ui.Column(c).Fill().Center().Gap(theme.Space(2)).Padding(theme.Space(6)).Children(func() {
		icon(c, n, t.Icon.Large, t.Color.TextMuted)
		para(c, title, t.Type.Heading, t.Color.Text).TextAlign(ui.Center).MaxWidth(360)
		if desc != "" {
			para(c, desc, t.Type.Small, t.Color.TextMuted).TextAlign(ui.Center).MaxWidth(360)
		}
		if action != "" {
			ui.Box(c).Padding(theme.Space(2), 0, 0, 0).Children(func() {
				if widget.Button(c, widget.Primary, action).Clicked() && do != nil {
					do()
				}
			})
		}
	})
}
