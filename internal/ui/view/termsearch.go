package view

import (
	"slices"
	"strconv"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

// searchBarState is the search bar from frame to frame (§9.12): whether the
// focus was in it, for the app closing it to give the focus back, and
// whether its field is to take the focus again.
type searchBarState struct {
	bar, field        ui.Handle
	refocus           bool
	wasOpen, hadFocus bool
}

// canSearch reports whether the focus stack shows a terminal to search.
func canSearch(m *Model) bool { return canSearchIn(m, m.Shown) }

// canSearchIn reports whether some stack shows session, in a terminal to
// search: the focus moving to another stack takes nothing from it (§9.12).
func canSearchIn(m *Model, session string) bool {
	return session != "" && m.Terminal != nil && !m.chatOn(session) && !m.Ended[session] && !m.NoSlot[session] &&
		slices.Contains(m.VisibleSessions(), session)
}

// searchTerminal is the handle of the terminal the search is over, or, its
// session gone from every stack, of the focus stack's, where the user works.
func (m *Model) searchTerminal() *ui.Handle {
	if s := m.win().layout().StackOf(m.win().key(m, m.Search.Session)); s != nil {
		return m.termHandle(s.ID)
	}
	return m.termFocus()
}

// openSearch opens the search bar on the shown session, or, open, takes the
// focus back to it with what it holds selected, to type over.
func openSearch(c *ui.Context, m *Model) {
	if !canSearch(m) {
		return
	}
	if m.Search.Open && m.Search.Session == m.Shown {
		m.searchBar.refocus = true
		c.Invalidate()
		return
	}
	// One search at a time: another stack's goes as this one comes, while the
	// app still knows it by its session, another server's too.
	for _, om := range m.win().models {
		if om.Search.Open {
			om.do(Action{Kind: DoSearchEnd, Session: om.Search.Session})
			if om != m {
				om.Search.Open = false
			}
		}
	}
	m.Search = TermSearch{Open: true, Session: m.Shown}
	m.searchBar.refocus = true
	// Nothing to find yet: the app says what can be searched, for the
	// placeholder to tell.
	m.do(Action{Kind: DoSearchText, Session: m.Shown})
}

// closeSearch is the user closing the search bar: the terminal it was over
// gets the focus back.
func closeSearch(c *ui.Context, m *Model) {
	m.Search.Open = false
	m.do(Action{Kind: DoSearchEnd, Session: m.Search.Session})
	m.searchTerminal().Focus(c)
}

// syncSearch ends the search as its terminal goes from view, and gives the
// terminal back the focus the bar had as the app closes it: the user left
// copy-mode, or the connection dropped (§9.12).
func syncSearch(c *ui.Context, m *Model, page Page) {
	s, st := &m.Search, &m.searchBar
	if s.Open && (page != PageMain || !canSearchIn(m, s.Session)) {
		s.Open, st.hadFocus = false, false
		m.do(Action{Kind: DoSearchEnd, Session: s.Session})
	}
	if st.wasOpen && !s.Open && st.hadFocus {
		m.searchTerminal().Focus(c)
	}
	st.wasOpen = s.Open
	if !s.Open {
		st.hadFocus = false
	}
}

// searchCount is how the bar tells what was found, "" while there is no
// answer for the text as it is.
func searchCount(tx locales.Messages, s *TermSearch) string {
	switch {
	case s.Text == "" || s.Searched != s.Text:
		return ""
	case s.Total == 0:
		return tx.SearchNoResults()
	case s.Selected > 0:
		return strconv.Itoa(s.Selected) + "/" + strconv.Itoa(s.Total)
	}
	return tx.SearchTotal(s.Total)
}

// searchBar floats at the top right of the terminal (§9.12), over it and
// not taking room from it, which starts top DIPs down its parent. Up goes to
// older matches, which is up the terminal, as Enter does; down to newer ones,
// as Shift+Enter does.
func searchBar(c *ui.Context, t *theme.Tokens, m *Model, top float32) {
	tx := locales.In(c.Locale())
	s, st := &m.Search, &m.searchBar
	session := s.Session
	// Its stack changing builds it anew: it keeps the keyboard it has, and takes none.
	// As of now, and not the last frame: a click may have moved that since.
	kept := st.bar.FocusWithin(c)
	hint := tx.SearchHistory()
	if s.Screen {
		hint = tx.SearchScreen()
	}
	bar := ui.Row(c.Key("term-search")).Absolute().Top(top+theme.Space(2)).Right(theme.Space(3)).
		Width(t.Layout.TermSearch).Padding(theme.Space(1), theme.Space(1), theme.Space(1), theme.Space(3)).Gap(theme.Space(1)).
		AlignItems(ui.Center).Radius(t.Radius.Lg).Background(t.Color.Overlay).Transition(t.Motion.Fade()).Bind(&st.bar)
	t.Elevation.Pop.Apply(bar).Children(func() {
		icon(c, icons.Search, t.Icon.Small, t.Color.TextMuted).Margin(0, theme.Space(1), 0, 0)
		field := ui.TextInputBase(c, &s.Text).Grow(1).Shrink(1).MinWidth(0).Label(hint).Placeholder(hint).
			FontSize(t.Type.Body.Size).TextColor(t.Color.Text).Bind(&st.field)
		if kept {
			field.AutoFocus()
		}
		// Enter submits whatever Shift says; only this tells them apart.
		field.OnTextKey(func(k ui.TextKey) bool {
			if k.Key != ui.KeyEnter || k.Mods != ui.Shift {
				return false
			}
			m.do(Action{Kind: DoSearchPrevious, Session: session})
			return true
		})
		if field.Changed() {
			m.do(Action{Kind: DoSearchText, Session: session, Name: s.Text})
		}
		if field.Submitted() {
			m.do(Action{Kind: DoSearchNext, Session: session})
		}
		if st.refocus {
			st.refocus = false
			field.Focus().SetTextSelection(0, utf8.RuneCountInString(s.Text))
		}
		if n := searchCount(tx, s); n != "" {
			mono(c, t, n, t.Type.Caption, t.Color.TextMuted).Shrink(0).Margin(0, theme.Space(1))
		}
		none := s.Text == "" || s.Searched == s.Text && s.Total == 0
		hop := func(n icons.Name, label string, kind ActionKind) {
			if widget.IconButton(c, n, label, widget.Compact(), widget.Disabled(none)).Clicked() {
				m.do(Action{Kind: kind, Session: session})
				// Enter goes on from there, and typing changes the text.
				st.field.Focus(c)
			}
		}
		hop(icons.ChevronUp, tx.SearchNext(), DoSearchNext)
		hop(icons.ChevronDown, tx.SearchPrevious(), DoSearchPrevious)
		if widget.IconButton(c, icons.X, tx.SearchClose(), widget.Compact()).Clicked() {
			closeSearch(c, m)
		}
	})
	if bar.Shortcut(0, ui.KeyEscape) {
		closeSearch(c, m)
	}
	st.hadFocus = st.bar.FocusWithin(c)
}
