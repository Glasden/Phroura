package view

import (
	"cmp"
	"slices"
	"unicode"

	"github.com/egoist/mygo/ui"

	"phroura/internal/panes"
	"phroura/internal/textsafe"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

// paletteRows is how many whole rows the palette shows before it scrolls;
// half of another, cut off, says there are more.
const paletteRows = 10

// paletteState is the command palette from frame to frame (§9.9). hi is the
// row highlighted among those shown. ptr is where the pointer was over the
// list in the last frame, over whether it was, and seen whether there was a
// last frame since the palette opened: they tell a pointer moving from rows
// scrolling under it, as the font picker's do.
type paletteState struct {
	open, wasOpen bool
	query         string
	hi            int
	list          ui.ListState
	ptr           [2]float32
	over, seen    bool
}

// paletteKey keys the palette's overlay while it shows (AGENTS.md pitfalls).
type paletteKey struct{}

// The palette's groups, in the order they list with nothing typed.
const (
	paletteCommands = iota
	paletteSessions
	paletteSettings
	paletteGroups
)

// paletteItem is one row of the palette. name is what it shows, and also
// the second name it answers to: the English one, so that "new" finds it in
// any language, or a session's tmux name under its title.
type paletteItem struct {
	group int
	id    any
	icon  icons.Name // 0 with a dot instead
	dot   ui.Color   // a session's state
	name  string
	also  string
	keys  string
	run   func()

	score int
	hits  []int // the runes of name that matched, to bold
}

// paletteItems is what the palette offers now. What cannot be done now is
// left out, not listed disabled (§9.9).
func paletteItems(c *ui.Context, t *theme.Tokens, m *Model) []paletteItem {
	tx, en := locales.In(c.Locale()), locales.In("en")
	var items []paletteItem
	add := func(n icons.Name, name, also, action string, run func()) {
		keys := ""
		if action != "" {
			keys = m.Settings.ShortcutFor(action).String()
		}
		items = append(items, paletteItem{group: paletteCommands, id: "c" + also, icon: n, name: name, also: also, keys: keys, run: func() {
			// The settings page has none of what they act on.
			m.Page = PageMain
			run()
		}})
	}
	connected := m.Host.State == ConnConnected
	live := canSearch(m)
	if connected && !m.NoTmux {
		add(icons.Plus, tx.ShortcutNewSession(), en.ShortcutNewSession(), ShortcutNewSession, func() { newSession(m) })
	}
	if live {
		add(icons.Search, tx.ShortcutSearch(), en.ShortcutSearch(), ShortcutSearch, func() { openSearch(c, m) })
	}
	if m.chatEntry(m.Watched()) {
		name := m.Shown
		if m.ChatOn(name) {
			add(icons.SquareTerminal, tx.PaletteShowTerminal(), en.PaletteShowTerminal(), "", func() { m.setChat(name, false) })
		} else {
			add(icons.MessageSquareText, tx.PaletteShowChat(), en.PaletteShowChat(), "", func() { m.setChat(name, true) })
		}
	}
	// The current server's projects (ADR-0116).
	if !m.Start && slices.ContainsFunc(m.Groups, func(g Group) bool { return !g.Other }) {
		if m.SessionsOnly {
			add(icons.Eye, tx.ProjectsShowAll(), en.ProjectsShowAll(), "", func() { toggleSessionsOnly(m) })
		} else {
			add(icons.ListFilter, tx.ProjectsSessionsOnly(), en.ProjectsSessionsOnly(), "", func() { toggleSessionsOnly(m) })
		}
	}
	if g, ok := m.groupOf(m.Shown); ok && g.Dir != "" {
		add(icons.FolderSearch, tx.ShortcutBrowse(), en.ShortcutBrowse(), ShortcutBrowse, func() { browseShownProject(m) })
		add(icons.GitCompare, tx.PaletteChanges(), en.PaletteChanges(), "", func() {
			m.Panes.RightHidden = false
			m.do(Action{Kind: DoOpenChanges})
		})
	}
	// The shown session's subagents (ADR-0067), for an agent whose record it knows.
	if m.chatEntry(m.Shown) {
		name := m.Shown
		add(icons.Bot, tx.PaletteAgents(), en.PaletteAgents(), "", func() { m.do(Action{Kind: DoAgentsShow, Session: name}) })
	}
	// Its data (ADR-0101), for an agent whose records the data tab reads.
	if m.statsEntry(m.Shown) {
		name := m.Shown
		add(icons.Activity, tx.PaletteStats(), en.PaletteStats(), "", func() { m.do(Action{Kind: DoStatsShow, Session: name}) })
	}
	if live && connected {
		add(icons.Upload, tx.PaletteUploadImage(), en.PaletteUploadImage(), "", func() {
			m.do(Action{Kind: DoUploadClipboardImage, Session: m.Shown})
		})
	}
	// The stacks (§2.3). The two questions also say no for a stack with one tab,
	// which splitting would leave as it was, for what has no tabs and without
	// tmux.
	stack := m.FocusStackID()
	if !m.Start && m.CanSplitTab(m.win().shown(), stack, panes.Right) {
		add(icons.Columns2, tx.PaletteSplitRight(), en.PaletteSplitRight(), "", func() { m.SplitShown(panes.Right) })
	}
	if !m.Start && m.CanSplitTab(m.win().shown(), stack, panes.Bottom) {
		add(icons.Rows2, tx.PaletteSplitDown(), en.PaletteSplitDown(), "", func() { m.SplitShown(panes.Bottom) })
	}
	if !m.Start && m.canSwitchView(m.focusMembers()) {
		now := m.win().layout().FocusStack().Shows()
		for _, v := range viewChoices {
			if v == now || !m.CanStackView(stack, v) {
				continue
			}
			switch v {
			case panes.ViewOverview:
				add(icons.LayoutGrid, tx.PaletteViewOverview(), en.PaletteViewOverview(), "", func() { m.SetFocusStackView(v) })
			case panes.ViewGrid:
				add(icons.Columns2, tx.PaletteViewGrid(), en.PaletteViewGrid(), "", func() { m.SetFocusStackView(v) })
			default:
				add(icons.PanelTop, tx.PaletteViewTabs(), en.PaletteViewTabs(), "", func() { m.SetFocusStackView(v) })
			}
		}
	}
	if m.splitUp() {
		add(icons.ArrowRight, tx.ShortcutFocusNextPane(), en.ShortcutFocusNextPane(), ActionFocusNextPane, func() { m.FocusNextStack(1) })
		add(icons.ArrowLeft, tx.ShortcutFocusPrevPane(), en.ShortcutFocusPrevPane(), ActionFocusPrevPane, func() { m.FocusNextStack(-1) })
	}
	if !m.Start {
		// The popover hangs from the left column's +: the column shows for it.
		add(icons.Plus, tx.SidebarAddProject(), en.SidebarAddProject(), "", func() {
			m.Panes.LeftHidden = false
			m.forms.project.addOpen = [addFroms]bool{addFromSidebar: true}
		})
	}
	add(icons.PanelLeft, tx.ShortcutToggleLeft(), en.ShortcutToggleLeft(), ShortcutToggleLeft, func() { m.Panes.LeftHidden = !m.Panes.LeftHidden })
	add(icons.PanelRight, tx.ShortcutToggleRight(), en.ShortcutToggleRight(), ShortcutToggleRight, func() { m.Panes.RightHidden = !m.Panes.RightHidden })
	add(icons.Server, tx.PaletteSwitchHost(), en.PaletteSwitchHost(), "", func() { m.switcher.open = true })
	switch {
	case m.Host.State == ConnReconnecting:
		add(icons.RotateCw, tx.ConnRetryNow(), en.ConnRetryNow(), "", func() { m.do(Action{Kind: DoRetryConnection}) })
	case m.Host.State == ConnDisconnected && !m.Start:
		add(icons.RotateCw, tx.ConnReconnect(), en.ConnReconnect(), "", func() { m.do(Action{Kind: DoRetryConnection}) })
	}

	for _, g := range m.Groups {
		for _, s := range g.Sessions {
			title := cmp.Or(s.Title, s.Name)
			cv, resume := g.Resumes[s.Name]
			resume = resume && s.State == widget.SessionResumable
			if resume && m.NoTmux {
				continue
			}
			items = append(items, paletteItem{
				group: paletteSessions, id: "s" + s.Name, dot: sessionDot(t, s),
				// Server text (§8): the project first, and clean.
				name: textsafe.Line(m.placeOf(s.Name), 32) + " · " + textsafe.Line(title, 48),
				also: textsafe.Line(s.Name, 64),
				run: func() {
					m.Page = PageMain
					if resume {
						// Like its row in the left column, the session is gone.
						m.do(Action{Kind: DoResume, Session: s.Name, Project: g.Project, Dir: g.Dir, Agent: cv.Agent, ID: cv.ID, Role: cv.Role})
						return
					}
					show(m, s.Name)
				},
			})
		}
	}

	setting := func(name, also string, group int) {
		items = append(items, paletteItem{group: paletteSettings, id: "g" + also, icon: icons.Settings, name: name, also: also, run: func() {
			m.Page = PageSettings
			if group >= 0 {
				m.openGroup(group)
			}
		}})
	}
	setting(tx.PaletteOpenSettings(), en.PaletteOpenSettings(), -1)
	names, english := settingsGroupNames(tx), settingsGroupNames(en)
	for i := range names {
		setting(names[i], english[i], i)
	}
	return items
}

// sessionDot is the color of s's state, as its row's marker tells it (§9.2).
func sessionDot(t *theme.Tokens, s widget.Session) ui.Color {
	r := t.SessionRow
	switch s.State {
	case widget.SessionPending, widget.SessionWaiting:
		return r.PendingDot
	case widget.SessionError:
		return r.ErrorDot
	case widget.SessionRunning:
		return r.Spinner
	case widget.SessionResumable:
		return t.Color.Border
	}
	if s.Updated || s.Unread > 0 {
		return r.UpdatedDot
	}
	return t.Color.TextMuted
}

// foldRunes is s in lower case, a rune for a rune.
func foldRunes(s string) []rune {
	r := []rune(s)
	for i := range r {
		r[i] = unicode.ToLower(r[i])
	}
	return r
}

// paletteQuery is what was typed as paletteMatch takes it: spaces only part
// the words typed, and the names match in order anyway.
func paletteQuery(s string) []rune {
	return slices.DeleteFunc(foldRunes(s), unicode.IsSpace)
}

// The scores of a match: a rune at the name's start or a word's and a rune
// right after the last are worth more, so that those rank first (§9.9). A run
// beats the same runes scattered over words' starts.
const (
	matchRune        = 1
	matchNameStart   = 6
	matchWordStart   = 3
	matchConsecutive = 6
)

// wordBreak reports whether a word starts after r.
func wordBreak(r rune) bool {
	return unicode.IsSpace(r) || unicode.IsPunct(r) || unicode.IsSymbol(r)
}

// paletteMatch finds q's runes in name, in order and whatever their case,
// the best way there is, and returns how good it is and the runes of name it
// used. It reports false if q is not there. q is from paletteQuery.
func paletteMatch(q []rune, name string) (int, []int, bool) {
	n := foldRunes(name)
	// Most names have not got it: no need to score those.
	left := q
	for _, r := range n {
		if len(left) > 0 && r == left[0] {
			left = left[1:]
		}
	}
	if len(left) > 0 || len(q) == 0 {
		return 0, nil, false
	}
	worth := func(i int) int {
		switch {
		case i == 0:
			return matchRune + matchNameStart
		case wordBreak(n[i-1]):
			return matchRune + matchWordStart
		}
		return matchRune
	}
	const none = -1
	// last[i] is the best score of q so far with its last rune at i; from
	// says, by rune of q and of name, where the rune before it was then.
	last, cur := make([]int, len(n)), make([]int, len(n))
	from := make([]int, len(q)*len(n))
	for j, r := range q {
		best, bestAt := none, none
		for i := range n {
			cur[i] = none
			if j > 0 && i > 0 && last[i-1] > best {
				best, bestAt = last[i-1], i-1
			}
			if n[i] != r {
				continue
			}
			switch {
			case j == 0:
				cur[i] = worth(i)
			case best != none:
				cur[i], from[j*len(n)+i] = best+worth(i), bestAt
				if last[i-1] != none && last[i-1]+worth(i)+matchConsecutive > cur[i] {
					cur[i], from[j*len(n)+i] = last[i-1]+worth(i)+matchConsecutive, i-1
				}
			}
		}
		last, cur = cur, last
	}
	end := 0
	for i := range last {
		if last[i] > last[end] {
			end = i
		}
	}
	hits := make([]int, len(q))
	at := end
	for j := len(q) - 1; j >= 0; j-- {
		hits[j] = at
		at = from[j*len(n)+at]
	}
	return last[end], hits, true
}

// filterPalette is items as the palette lists them for query: nothing
// typed, all of them; else those that match, better ones first, a group's
// rows together, and the group of the best row first. Equal ones stay in
// order.
func filterPalette(items []paletteItem, query string) []paletteItem {
	q := paletteQuery(query)
	if len(q) == 0 {
		return items
	}
	var groups [paletteGroups]struct {
		best int
		rows []paletteItem
	}
	for _, it := range items {
		score, hits, ok := paletteMatch(q, it.name)
		if it.also != "" && it.also != it.name {
			if also, _, alsoOK := paletteMatch(q, it.also); alsoOK {
				// Bolding runes of another name would mean nothing.
				score, ok = max(score, also), true
			}
		}
		if !ok {
			continue
		}
		it.score, it.hits = score, hits
		g := &groups[it.group]
		g.best = max(g.best, score)
		g.rows = append(g.rows, it)
	}
	slices.SortStableFunc(groups[:], func(a, b struct {
		best int
		rows []paletteItem
	}) int {
		return cmp.Compare(b.best, a.best)
	})
	var out []paletteItem
	for _, g := range groups {
		slices.SortStableFunc(g.rows, func(a, b paletteItem) int { return cmp.Compare(b.score, a.score) })
		out = append(out, g.rows...)
	}
	return out
}

// togglePalette opens the palette, or closes it.
func togglePalette(m *Model) { m.palette.open = !m.palette.open }

// commandPalette shows the command palette while it is open (§9.9): the top middle
// of the window, over the Scrim, on DialogBase, which gives the focus back
// as it closes.
func commandPalette(c *ui.Context, t *theme.Tokens, m *Model) {
	st := &m.palette
	tx := locales.In(c.Locale())
	opening := st.open && !st.wasOpen
	if opening {
		st.query, st.hi, st.seen = "", 0, false
		st.list.ScrollTo(0, ui.Start)
	}
	dc := c
	if st.open {
		dc = c.Key(paletteKey{})
	}
	var chosen func()
	var field ui.Element
	cp := t.CommandPalette
	ui.DialogBase(dc, &st.open, func(backdrop, panel ui.Element) {
		backdrop.Background(t.Color.Scrim).Transition(t.Motion.Fade()).Justify(ui.Start).
			Padding((t.Layout.TitleBar-t.Layout.CommandEntry.Height)/2, 0, 0, 0)
		cp.Elevation.Apply(panel.Width(cp.Width).MaxWidthPercent(90).Radius(cp.Radius).Background(t.Color.Overlay)).Clip()
		panel.Children(func() {
			ui.Row(c).Height(cp.RowHeight+theme.Space(2)).Shrink(0).Padding(0, theme.Space(3.5)).Gap(theme.Space(2.5)).AlignItems(ui.Center).
				BorderWidth(0, 0, 1, 0).BorderColor(t.Color.Hairline).Children(func() {
				icon(c, icons.Search, t.Icon.Medium, t.Color.TextMuted)
				field = ui.TextInputBase(c, &st.query).Grow(1).Shrink(1).MinWidth(0).
					Label(tx.PalettePlaceholder()).Placeholder(tx.PalettePlaceholder()).
					FontSize(t.Type.Body.Size).TextColor(t.Color.Text)
			})
			items := filterPalette(paletteItems(c, t, m), st.query)
			if field.Changed() {
				// What was typed changed the rows: the best match.
				st.hi = 0
				st.list.ScrollTo(0, ui.Start)
			}
			st.hi = max(0, min(st.hi, len(items)-1))
			rows, rowOf := paletteEntries(tx, items)
			paletteKeys(field, st, len(items), rowOf)
			if field.Submitted() && st.hi < len(items) {
				chosen = items[st.hi].run
			}
			if run := paletteList(c, t, tx, st, items, rows); run != nil {
				chosen = run
			}
			ui.Row(c).Shrink(0).Padding(theme.Space(2), theme.Space(3.5)).BorderWidth(1, 0, 0, 0).BorderColor(t.Color.Hairline).Children(func() {
				text(c, tx.PaletteHint(), t.Type.Caption, t.Color.TextMuted)
			})
		})
	})
	if opening && st.open {
		// After DialogBase noted the focus it came with, to give it back
		// (§8 rule 6).
		field.Focus()
	}
	// Its own key closes it: the window's shortcuts do not run behind a
	// dialog.
	if st.open {
		if k := m.Settings.ShortcutFor(ShortcutPalette); field.Shortcut(k.Mods, k.Key) {
			st.open = false
		}
	}
	if chosen != nil {
		st.open = false
		chosen()
	}
	st.wasOpen = st.open
}

// paletteEntry is a row of the list: a group's heading, or the item at
// index item.
type paletteEntry struct {
	heading string
	item    int
}

// paletteEntries lays out items with their groups' headings, and says which
// row of the list each item is.
func paletteEntries(tx locales.Messages, items []paletteItem) ([]paletteEntry, []int) {
	rows := make([]paletteEntry, 0, len(items)+paletteGroups)
	rowOf := make([]int, len(items))
	last := -1
	for i, it := range items {
		if it.group != last {
			last = it.group
			rows = append(rows, paletteEntry{heading: paletteHeading(tx, it.group), item: -1})
		}
		rowOf[i] = len(rows)
		rows = append(rows, paletteEntry{item: i})
	}
	return rows, rowOf
}

func paletteHeading(tx locales.Messages, group int) string {
	switch group {
	case paletteCommands:
		return tx.PaletteGroupCommands()
	case paletteSessions:
		return tx.PaletteGroupSessions()
	}
	return tx.PaletteGroupSettings()
}

// paletteKeys gives the field the list's keys.
func paletteKeys(field ui.Element, st *paletteState, n int, rowOf []int) {
	move := func(to int) {
		if n == 0 {
			return
		}
		st.hi = max(0, min(to, n-1))
		if st.hi == 0 {
			// With its group's heading.
			st.list.ScrollTo(0, ui.Start)
			return
		}
		st.list.ScrollIntoView(rowOf[st.hi])
	}
	page := paletteRows - 1
	switch {
	case field.Shortcut(0, ui.KeyDown):
		move(st.hi + 1)
	case field.Shortcut(0, ui.KeyUp):
		move(st.hi - 1)
	case field.Shortcut(0, ui.KeyPageDown):
		move(st.hi + page)
	case field.Shortcut(0, ui.KeyPageUp):
		move(st.hi - page)
	}
}

// paletteList builds the list and returns what the row clicked runs, nil for
// none.
func paletteList(c *ui.Context, t *theme.Tokens, tx locales.Messages, st *paletteState, items []paletteItem, rows []paletteEntry) func() {
	cp := t.CommandPalette
	var chosen func()
	hover := -1
	st.list.Key = func(i int) any {
		if e := rows[i]; e.item >= 0 {
			return items[e.item].id
		}
		return "heading-" + rows[i].heading
	}
	list := ui.List(c, &st.list, len(rows), func(i int) {
		e := rows[i]
		if e.item < 0 {
			ui.Box(c).Padding(theme.Space(2), theme.Space(2.5), theme.Space(1), theme.Space(2.5)).Children(func() {
				text(c, e.heading, t.Type.Caption, t.Color.TextMuted)
			})
			return
		}
		it := items[e.item]
		row := ui.Row(c).Label(it.name).Height(cp.RowHeight).Padding(0, theme.Space(2.5)).Gap(theme.Space(2.5)).
			Radius(t.Radius.Md).AlignItems(ui.Center)
		if row.Hovered() {
			hover = e.item
		}
		if row.Clicked() {
			chosen = it.run
		}
		active := e.item == st.hi
		if active {
			row.Background(cp.Highlight)
		}
		row.Children(func() {
			ui.Box(c).Size(t.Icon.Medium, t.Icon.Medium).Shrink(0).Center().Children(func() {
				if it.icon != 0 {
					// Muted text is too faint on the highlight (§5.2).
					col := t.Color.TextMuted
					if active {
						col = cp.HighlightText
					}
					icon(c, it.icon, t.Icon.Medium, col)
					return
				}
				dot(c, t.SessionRow.Dot, it.dot)
			})
			paletteName(c, t, it).Grow(1).Shrink(1).MinWidth(0)
			if it.keys != "" {
				kbd(c, t, it.keys)
			}
		})
	}).Margin(theme.Space(1)).MaxHeight((paletteRows + .5) * cp.RowHeight)
	list.Children(func() {
		if len(rows) == 0 {
			ui.Box(c).Padding(theme.Space(3), theme.Space(2.5)).Children(func() {
				text(c, tx.PaletteNoMatch(), t.Type.Body, t.Color.TextSecondary)
			})
		}
	})
	// As the font picker's: the pointer moves the highlight as it moves over
	// a row, not as rows scroll under it, nor as the list shows under it.
	x, y, over := list.PointerPosition()
	ptr := [2]float32{x, y}
	moved := st.seen && (over != st.over || over && ptr != st.ptr)
	if moved && hover >= 0 && hover != st.hi {
		st.hi = hover
		c.Invalidate()
	}
	st.ptr, st.over, st.seen = ptr, over, true
	return chosen
}

// paletteName builds a row's name, its matched runes bold.
func paletteName(c *ui.Context, t *theme.Tokens, it paletteItem) ui.Element {
	if len(it.hits) == 0 {
		return text(c, it.name, t.Type.Body, t.Color.Text)
	}
	var spans []ui.Span
	runes := []rune(it.name)
	flush := func(from, to int, weight int) {
		if from < to {
			spans = append(spans, ui.Span{Text: string(runes[from:to]), Weight: weight})
		}
	}
	at := 0
	for i := 0; i < len(it.hits); {
		// Runs of hits, so that shaping sees a word whole.
		end := i + 1
		for end < len(it.hits) && it.hits[end] == it.hits[end-1]+1 {
			end++
		}
		flush(at, it.hits[i], t.Type.Body.Weight)
		flush(it.hits[i], it.hits[end-1]+1, theme.Semibold)
		at, i = it.hits[end-1]+1, end
	}
	flush(at, len(runes), t.Type.Body.Weight)
	return ui.RichText(c, spans...).SingleLine().FontSize(t.Type.Body.Size).TextColor(t.Color.Text)
}
