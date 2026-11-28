package view

import (
	"cmp"
	"slices"

	"github.com/egoist/mygo/ui"

	"phroura/internal/panes"
	"phroura/internal/textsafe"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

// stackPane is a stack as the view builds it, shared by the two ways of laying
// the center out: a stack of the tree, or, with no tree, the window's one
// stack, whose ID is "".
type stackPane struct {
	id      string
	members []string
	active  string
	// docs are the files and Git tabs it holds after its members, and doc the one
	// it shows over them, "" for its members (ADR-0108 §1).
	docs []string
	doc  string
	// view is how it shows its members now (viewOf), and chosen what the user
	// has it at, which a grid with no room for two cells draws as its tabs.
	view, chosen panes.View
	// focus is set for the stack with the focus, as the only stack always is;
	// many says it has others beside it.
	focus, many bool
	// rect is where it lies in the center.
	rect panes.Rect
	// arrived says the keyboard focus just came into it from outside, while
	// it is not the focus stack: the user clicked in it.
	arrived bool
}

// tabValue is what a tab dragged out of its bar carries (§9.12). The right
// island's bars carry none, so that their tabs land nowhere here.
type tabValue struct{ Session string }

// tabDrag is a tab on its way to another place in the center (§9.12), which
// every stack builds drop zones for, its own and the single one too.
type tabDrag struct {
	// Session is the tab's, and From the stack it left.
	Session, From string
	// ended is set in the frame the pointer let go: the frame that delivers
	// the drop, to zones that have to stay built through it, whichever stack
	// is built first. live says that a bar still tells of the drag: a tab whose
	// whole stack went tells nothing, and the drag ends with it.
	ended, live bool
}

// center builds the terminal column (§2.1, §2.3, §9.12): one island with no
// tree, as the start page has too, or one island for each stack of the tree.
// These lie flat in the slot, at the rectangles the tree gives them, so that a
// split changes no stack's parent and what the elements of the others hold
// stays (ADR-0015); every stack is built in every frame for the same reason.
func center(c *ui.Context, t *theme.Tokens, m *Model, slot ui.Element) {
	w := m.win()
	w.pruneDocs()
	m.followFocus(c)
	ti := t.TerminalIsland
	// A server not connected yet has the start page, unless the window has
	// others' tabs to show: its own cells say it is connecting (ADR-0089 §5).
	start := m.Start && (!w.Shared() || len(w.mounted()) == 0)
	if start || w.layout() == nil {
		ti.Elevation.Apply(slot.Background(ti.Background).Radius(ti.Radius)).Clip().Column().Children(func() {
			if start {
				// No connection yet: no tabs to show, nor sessions to make.
				startPage(c, t, m)
				return
			}
			stackView(c, t, m, stackPane{members: w.mounted(), active: w.shown(), focus: true, rect: w.paneArea})
		})
	} else {
		l := w.layout()
		rects := l.Place(w.paneArea, w.paneMetrics)
		focus := l.FocusStack()
		slot.Children(func() {
			// The focus stack last: its shadow falls on the others, not under them.
			for _, s := range l.Stacks() {
				if s != focus {
					stackRoot(c, t, m, s, rects[s.ID])
				}
			}
			if focus != nil {
				stackRoot(c, t, m, focus, rects[focus.ID])
			}
			stackGaps(c, t, m)
		})
	}
	m.endStacks(c)
	m.followCurrent()
}

// followCurrent takes the window's current server along to the focus cell's, as the
// user's doing moved the focus there (ADR-0089 §3): the right island, the status bar
// and the drawer show it. An agent's doing moves no focus, nor the server with it.
func (m *Model) followCurrent() {
	w := m.win()
	if !w.moved {
		return
	}
	// What the user moved to, not what shows by now: its server may have
	// dropped it since, as it opened its tabs.
	target := w.movedTo
	w.moved, w.movedTo = false, ""
	if !slices.Contains(w.mounted(), target) {
		return
	}
	if om, _ := w.member(target); om != nil && om != m {
		om.do(Action{Kind: DoChooseServer})
	}
}

// stackRoot builds a stack of the tree as an island of its own, raised while it
// has the focus (§2.3).
func stackRoot(c *ui.Context, t *theme.Tokens, m *Model, s *panes.Stack, r panes.Rect) {
	ti := t.TerminalIsland
	l := m.win().layout()
	focused := s.ID == l.Focus
	raised := ti.Blurred
	if focused {
		raised = ti.Elevation
	}
	root := ui.Column(c.Key("stack-" + s.ID)).Absolute().Left(r.X).Top(r.Y).Width(r.W).Height(r.H).
		Background(ti.Background).Radius(ti.Radius).Clip()
	raised.Apply(root)
	// Only as it comes: a row of the left column moves the focus stack with the
	// keyboard still in this one, which must not take it back.
	had := ui.Local(root, "hadFocus", func() bool { return false })
	within := root.FocusWithin()
	arrived := within && !*had && !focused
	*had = within
	root.Children(func() {
		stackView(c, t, m, stackPane{id: s.ID, members: s.Members, active: s.Active, docs: s.Docs, doc: s.Doc, view: m.viewOf(s, r), chosen: s.Shows(), focus: focused, many: !l.Single(), rect: r, arrived: arrived})
	})
}

// stackGaps makes the gaps between the stacks handles (§2.3): dragging one sets
// its split's ratio at once, within what the stacks' least sizes leave, and a
// double click halves it. They leave the keyboard where it is.
func stackGaps(c *ui.Context, t *theme.Tokens, m *Model) {
	for _, s := range m.win().layout().Splitters(m.win().paneArea, m.win().paneMetrics) {
		axis := ui.Horizontal
		if s.Dir == panes.Col {
			axis = ui.Vertical
		}
		g := widget.GapHandle(c, t, s.Key, axis, ui.Rect{X: s.Rect.X, Y: s.Rect.Y, W: s.Rect.W, H: s.Rect.H})
		start := ui.Local(g.Handle, "start", func() float32 { return 0 })
		if g.Began {
			// As it shows: a window made smaller shows the ratio clamped, and
			// the drag starts from there, with no dead stretch first.
			*start = max(s.Lo, min(s.Ratio(), s.Hi))
		}
		was := s.Ratio()
		if g.Moving && s.Span() > 0 {
			s.Set(*start + g.Moved/s.Span())
		}
		if g.DoubleClicked {
			s.Set(.5)
		}
		if s.Ratio() != was {
			c.Invalidate()
			// Each server's part keeps the ratio, for its own tabs' memory.
			m.win().project()
		}
	}
}

// later does what the user did with a stack. With no tree, at once, as nothing
// else is built from it; with one, once all the stacks are built: this frame
// built those before from the tree as it was, and those after must not be built
// from one that lost them. The focus comes back to the terminal then, as what
// was clicked may be gone.
func (m *Model) later(f func()) {
	if m.win().layout() == nil {
		f()
		return
	}
	m.afterStacks(f)
}

// afterStacks is later for what a drop does, which waits with no tree too: it
// may make one, in the middle of building the single stack.
func (m *Model) afterStacks(f func()) {
	m.win().paneOps = append(m.win().paneOps, func() {
		f()
		m.win().focus.back = true
	})
}

// endStacks ends a build of the stacks: the drag once it ended, then what the
// user did. A drop reads as this frame's outcome: delivering it has mygo build
// the view again at once, from what this leaves.
func (m *Model) endStacks(c *ui.Context) {
	if d := m.win().tabDrag; d != nil {
		if d.ended || !d.live {
			m.win().tabDrag = nil
			c.AnimationFrame()
		} else {
			d.live = false
		}
	}
	if ops := m.win().paneOps; len(ops) > 0 {
		m.win().paneOps = nil
		for _, op := range ops {
			op()
		}
		c.Invalidate()
	}
	for id := range m.win().focus.terms {
		if id != "" && m.win().layout().Stack(id) == nil {
			delete(m.win().focus.terms, id)
		}
	}
}

// followFocus takes the keyboard to the terminal of the stack the focus moved
// to, as a row of the left column, a key or closing a stack moved it, or back to
// the focus stack's where the user acted on a stack. Only the user's doing moves
// the focus stack (§8), and a terminal not there yet takes the focus as it
// appears instead. A dialog has the keyboard, and would give it back to where it
// came from as it closes: this waits for that, and comes first, unless the session
// it was for went meanwhile, on the server's word: another takes no keyboard for it.
func (m *Model) followFocus(c *ui.Context) {
	w := m.win()
	id := m.FocusStackID()
	if id == w.focus.stack && !w.focus.back {
		return
	}
	front := w.shown()
	if w.dialogOpen() {
		if w.focus.held == "" {
			w.focus.held = front
		}
		return
	}
	held := w.focus.held
	w.focus.stack, w.focus.back, w.focus.held = id, false, ""
	if f := w.layout().FocusStack(); f != nil && f.Doc != "" {
		// A doc over the stack takes it (docView holds the handle).
		m.termFocus().Focus(c)
		return
	}
	om, name := w.member(front)
	// One its server has not opened has nothing to take the keyboard: asked
	// now, the handle would wait and take it from wherever it is then, as the
	// terminal comes (§8 rule 6, ADR-0089 §5).
	if om == nil || om.Terminal == nil || front == "" || held != "" && held != front || w.held[front] {
		return
	}
	// In a tree, what stands for a terminal takes the keyboard too (standIn): left
	// where it was, it would type into the stack or the cell the focus left.
	if w.layout() != nil || !om.Ended[name] && !om.NoSlot[name] {
		m.termFocus().Focus(c)
	}
}

// dialogOpen says that one of the window's dialogs is up, which a click on a
// notification can come behind.
func (m *Model) dialogOpen() bool {
	return m.Closing || m.forms.closeOpen || m.forms.renameOpen || m.forms.pick.open || m.conn.details || m.conn.pass ||
		m.palette.open || m.zoom.open || m.graph.open || m.chatLinkAsking()
}

// standIn lets the button in the place of a stack's terminal take the keyboard as
// the focus comes to its stack or its cell, if it is the member the stack's handle
// goes to. Alone in the window with no tree it need not: the terminal that had the
// keyboard is gone with the tab.
func (m *Model) standIn(s stackPane, own bool, b ui.Element) {
	if own && s.id != "" && b.Valid() {
		b.Bind(m.termHandle(s.id))
	}
}

// stackView builds what a stack shows, whichever way it is laid out: its tabs,
// then its members as its view has them, and what lies over them.
func stackView(c *ui.Context, t *theme.Tokens, m *Model, s stackPane) {
	stackStrip(c, t, m, s)
	if s.id == "" {
		s.active = m.win().shown() // the strip chooses at once with no tree
	}
	switch {
	case s.doc != "":
		docView(c, t, m, s)
	case s.view == panes.ViewOverview:
		stackOverview(c, t, m, s)
	case s.view == panes.ViewGrid:
		stackGrid(c, t, m, s)
	default:
		memberView(c, t, m, s, s.active, t.Height.TabBar, true)
	}
	floatingCards(c, t, m, s)
	dropZones(c, t, m, s)
}

// memberView builds a member's terminal or what stands for it, under what lies top
// DIPs high over its parent. own says that it is the member the stack's handle goes
// to, the one with the stack's keyboard: the shown member, or a grid's selected cell.
// What it builds is the member's server's (ADR-0089 §2): m is the window's.
func memberView(c *ui.Context, t *theme.Tokens, m *Model, s stackPane, key string, top float32, own bool) {
	tx := locales.In(c.Locale())
	w := m.win()
	om, name := w.member(key)
	if om == nil && key == "" {
		// An empty stack: the current server's, whose + makes a session there
		// (ADR-0089 §7).
		om = m
	}
	// The offline veil of a grid lies over all its cells while all of them are its
	// server's (stackGrid), and over each of the down server's otherwise.
	veil := func() {
		if om.isOffline() && (s.view != panes.ViewGrid || !w.allOffline(m, s.members)) {
			offline(c, t, top)
		}
	}
	// The terminal and the empty states alternate here: each has a key
	// of its own, and each session's terminal too (AGENTS.md pitfalls).
	switch {
	case key != "" && (om == nil || w.held[key]):
		// Its server has not opened its tabs yet (ADR-0089 §5).
		ui.Column(c.Key("held-" + key)).Grow(1).Shrink(1).MinHeight(0).Children(func() {
			m.standIn(s, own, heldCell(c, t, om))
		})
	case name != "" && om.Ended[name]:
		// The tmux session exited: its tab stays until the user closes
		// it (§9.12).
		ui.Column(c.Key("ended-" + key)).Grow(1).Shrink(1).MinHeight(0).Children(func() {
			if g, cv, ok := om.resumeOf(name); ok && !om.NoTmux {
				// The agent's conversation is known: resuming it beats
				// a new shell of the same name (§9.12).
				m.standIn(s, own, empty(c, t, icons.SquareTerminal, tx.TerminalSessionEnded(), tx.TerminalSessionEndedDesc(), tx.TerminalResumeAgent(), func() {
					om.do(Action{Kind: DoResume, Session: name, Project: g.Project, Dir: g.Dir, Agent: cv.Agent, ID: cv.ID, Role: cv.Role})
				}))
				return
			}
			m.standIn(s, own, empty(c, t, icons.SquareTerminal, tx.TerminalSessionEnded(), tx.TerminalSessionEndedDesc(), tx.TerminalReopen(), func() {
				om.do(Action{Kind: DoOpenSession, Session: name})
			}))
		})
	case name != "" && om.NoSlot[name]:
		// The server refused one more session: nothing ended (§9.12).
		ui.Column(c.Key("no-slot-" + key)).Grow(1).Shrink(1).MinHeight(0).Children(func() {
			m.standIn(s, own, empty(c, t, icons.SquareTerminal, tx.TerminalNoSlot(), tx.TerminalNoSlotDesc(), tx.TerminalNoSlotRetry(), func() {
				om.do(Action{Kind: DoOpenSession, Session: name})
			}))
		})
	case name != "" && om.ChatOn(name):
		chatView(c, t, om, s, name, own)
		veil()
	case om.Terminal != nil && name != "":
		slot := ui.Box(c.Key("terminal-" + key)).Grow(1).Shrink(1).MinHeight(0)
		term := om.Terminal(c, slot, name)
		if own {
			term.Bind(m.termHandle(s.id))
		}
		// Pressed while another server is the current one, as the keyboard stays
		// in it: the user takes this one up (ADR-0089 §3). Asked only then, as
		// asking makes it clickable; a terminal's keys reach it first all the same.
		if om != m && key == s.active && term != slot && term.Pressed() {
			m.later(func() { m.focusHere(s.id) })
		}
		if slot.FocusWithin() {
			m.zoomFocus = ZoomTerminal
		}
		// Local, as a click has mygo build twice in its frame, and AutoFocus goes by
		// the frame: for the second build too this was born of what the first saw. A
		// slot with the keyboard has it from the user, who chose it with no PTY yet,
		// and the terminal appearing takes it from there.
		quiet := *ui.Local(slot, "quiet", func() bool { return key == w.focus.quiet })
		if own && s.focus && (!quiet || slot.FocusWithin()) {
			// The user showed it, opening the window, choosing the session or
			// leaving the settings: typing goes there (§8 rule 6). Only the
			// focus stack's: stacks restored in one frame would fight for it,
			// and only the selected cell of a grid (ADR-0017).
			term.AutoFocus()
		}
		veil()
		if om.Search.Open && om.Search.Session == name {
			searchBar(c, t, om, top)
		}
		// Over the bar as well: files dragged onto it go up all the same.
		fileDrop(c, t, om, slot, term, name, top)
	default:
		ui.Column(c.Key("no-tab")).Grow(1).Shrink(1).MinHeight(0).Children(func() {
			action := tx.SidebarNewSession()
			if m.NoTmux {
				action = ""
			}
			b := empty(c, t, icons.SquareTerminal, tx.EmptyNoTabTitle(), tx.EmptyNoTabDesc(), action, func() {
				if s.focus {
					toggleNew(m, newFromEmpty)
					return
				}
				m.later(func() {
					m.FocusStack(s.id)
					toggleNew(m, newFromEmpty)
				})
			})
			if b.Valid() && s.focus {
				newSessionPopover(c, t, m, b, newFromEmpty)
			}
		})
	}
}

// isOffline says that the connection is down, which offline shows.
func (m *Model) isOffline() bool {
	return m.Host.State == ConnDisconnected || m.Host.State == ConnReconnecting
}

// stackStrip builds a stack's tab bar (§9.12): its members' tabs, what makes a
// session in it, and, while a tab is dragged out of a bar, where it would go in
// this one.
func stackStrip(c *ui.Context, t *theme.Tokens, m *Model, s stackPane) {
	row := ui.Row(c).Height(t.Height.TabBar).Shrink(0).AlignItems(ui.Center).Padding(0, theme.Space(2), 0, 0).
		BorderWidth(0, 0, 1, 0).BorderColor(t.Color.Hairline)
	w := m.win()
	row.Children(func() {
		compact, left := false, float32(0)
		tx := locales.In(c.Locale())
		if s.many || s.view != panes.ViewTabs {
			compact, left = m.tabsFit(t, tx, s)
		}
		tabs := make([]widget.Tab, len(s.members))
		chosen := -1
		for i, key := range s.members {
			st := w.session(key)
			tabs[i] = widget.Tab{
				Title:    w.tabTitle(tx, key),
				Server:   w.serverLabel(key),
				Pending:  st.State == widget.SessionPending || st.State == widget.SessionWaiting,
				Closable: true,
				Movable:  true,
				ID:       key,
				Menu:     m.centerTabMenu(tx, s, key),
			}
			if compact {
				tabs[i].Icon = st.Icon
				if tabs[i].Icon == 0 {
					tabs[i].Icon = icons.SquareTerminal
				}
			}
			// In an overview no tab is chosen, so that each is one to click: its
			// card says which is selected.
			if key == s.active && s.view != panes.ViewOverview && s.doc == "" {
				chosen = i
			}
		}
		// The docs after the members (ADR-0108 §1), with their icons always.
		nm := len(s.members)
		for i, key := range s.docs {
			tabs = append(tabs, m.docTab(tx, s, key))
			if key == s.doc {
				chosen = nm + i
			}
		}
		was := chosen
		o := widget.TabStripOptions{Compact: compact, Inactive: s.many && !s.focus}
		// Without tmux nothing splits, and one tab alone has nowhere to go: a
		// tab of a server with none stays in its bar (ADR-0089 §7).
		if s.many || len(tabs) > 1 {
			o.Handoff = func(i int) any {
				key := s.tabKey(i)
				if w.anyPlain(m, []string{key}) {
					return nil
				}
				return tabValue{key}
			}
		}
		r := widget.TabStripWith(c, &chosen, tabs, o)
		r.Bar.Shrink(1).MinWidth(0)
		switch {
		case r.Canceled:
			// Stacks built before this bar built their zones in this frame: the
			// bar asks for the next, which builds none.
			m.win().tabDrag = nil
		case r.HandEnded:
			if d := m.win().tabDrag; d != nil {
				d.ended, d.live = true, true
			}
		case r.Handing:
			if m.win().tabDrag == nil {
				m.win().tabDrag = &tabDrag{From: s.id}
			}
			m.win().tabDrag.Session, m.win().tabDrag.live = s.tabKey(r.Handed), true
		}
		closed := r.Closed
		if r.MenuTab >= nm {
			m.docTabMenuChosen(s, s.docs[r.MenuTab-nm], r.MenuItem, len(tabs[r.MenuTab].Menu))
		} else if r.MenuTab >= 0 {
			closed = m.centerTabMenuChosen(s, r.MenuTab, r.MenuItem, len(tabs[r.MenuTab].Menu), closed)
		}
		if chosen != was && chosen >= nm {
			key := s.docs[chosen-nm]
			m.later(func() { m.showDoc(s.id, key) })
		} else if chosen != was && chosen >= 0 {
			name := s.members[chosen]
			if s.view == panes.ViewOverview {
				m.later(func() { m.expandMember(s.id, name) })
			} else {
				m.later(func() { m.ActivateTab(s.id, name) })
			}
		}
		// Another server's tab clicked as it shows: the user takes it up all the
		// same (ADR-0089 §3).
		if i := r.Reselected; i >= 0 && i < nm {
			if om, _ := w.member(s.members[i]); om != nil && om != m {
				m.later(func() {
					m.focusHere(s.id)
					// From the tab to its terminal, as a tab chosen anew (followFocus).
					m.win().focus.back = true
				})
			}
		}
		if r.MoveFrom >= 0 {
			// The user's order (§9.12), kept with the window's tabs
			// (§2.2); the tab shown stays shown. Sessions stay before docs.
			from, to := r.MoveFrom, r.MoveTo
			switch {
			case from < nm && to <= nm:
				m.later(func() { m.ReorderTab(s.id, from, to) })
			case from >= nm && to >= nm:
				m.later(func() { m.reorderDocs(s.id, from-nm, to-nm) })
			}
			closed = -1
		}
		if closed >= nm {
			key := s.docs[closed-nm]
			m.later(func() { m.closeDoc(key) })
		} else if closed >= 0 {
			name := s.members[closed]
			m.later(func() { m.userClose(name) })
		}
		b := plusButton(c, w.owner(m, s.active))
		// One popover at a time, under the focus stack's +: another stack's
		// moves the focus first.
		if s.focus {
			newSessionPopover(c, t, m, b, newFromTabBar)
		}
		if b.Clicked() {
			// It makes a session on the server of what the stack shows, which
			// becomes the current one first (ADR-0089 §7).
			if nm := w.owner(m, s.active); s.focus && nm == m {
				toggleNew(m, newFromTabBar)
			} else {
				m.later(func() {
					m.focusHere(s.id)
					toggleNew(nm, newFromTabBar)
				})
			}
		}
		grow(c)
		// The chip of the shown member's subagents (ADR-0067), before the branch;
		// beside other stacks only where the tabs leave it room, as the branch.
		om, active := w.member(s.active)
		if s.view != panes.ViewOverview && s.doc == "" && om != nil && !w.held[s.active] {
			if ch, ok := om.agentsChipOf(tx, active); ok {
				if need := m.agentsChipWidth(t, ch); !s.many || need <= left {
					agentsChip(c, t, om, s, ch)
					left -= need
				}
			}
		}
		if s.focus && m.Branch != "" {
			branch := textsafe.Line(m.Branch, 48)
			need := m.textWidth(t, branch, t.Type.Small) + t.Icon.Small + theme.Space(5)
			if m.BranchSync.Known() {
				need += theme.Space(1) + m.gitSyncWidth(t, m.BranchSync)
			}
			// Beside other stacks the tabs need the room first: what they
			// show must not depend on where the focus is.
			if !s.many || need <= left {
				branchButton(c, t, m, branch)
			}
		}
		// While a doc shows, what its members show is not for here (ADR-0108 §1).
		if s.view != panes.ViewOverview && s.doc == "" && om != nil && !w.held[s.active] && om.chatEntry(active) {
			chatSwitch(c, t, om, s, row)
		}
		if s.doc == "" && m.canSwitchView(s.members) {
			viewSwitch(c, t, m, s, row)
		}
		if m.win().tabDrag != nil {
			x, _, _ := r.Bar.PointerPosition()
			at, line := tabInsert(r.Boxes, x)
			if _, over := ui.DragOver[tabValue](row); over {
				bar, box := r.Bar.Bounds(), row.Bounds()
				line = max(0, min(line, bar.W)) + bar.X - box.X
				ui.Box(c.Key("tab-insert")).Absolute().Left(line-1).Top((t.Height.TabBar-t.Height.Control)/2).
					Size(2, t.Height.Control).Radius(t.Radius.Pill).Background(t.Color.TextMuted).PassThrough()
			}
			if v, ok := ui.Drop[tabValue](row); ok {
				m.afterStacks(func() { m.userMove(v.Session, s.id, at) })
			}
		}
	})
	if s.arrived {
		// On the tab bar's own controls, which leave the terminal unfocused
		// (§8 rule 6): the terminal takes it. Elsewhere in the stack, as in its
		// search bar, the keyboard stays where the user put it.
		toTerminal := row.FocusWithin()
		m.win().paneOps = append(m.win().paneOps, func() {
			m.FocusStack(s.id)
			if !toTerminal {
				m.win().focus.stack = s.id
			}
		})
	}
	// The blank of the bar, what its tabs and buttons leave: it takes no focus,
	// so nothing arrives, and the press cleared the keyboard wherever it was.
	if s.many && row.Clicked() {
		m.later(func() { m.FocusStack(s.id) })
	}
}

// tabKey is the key of the stack's tab i: its members' first, then its docs'.
func (s stackPane) tabKey(i int) string {
	if i < len(s.members) {
		return s.members[i]
	}
	return s.docs[i-len(s.members)]
}

// reorderDocs moves a stack's doc tab from before tab to, among its docs, at the
// user's doing (§9.12).
func (m *Model) reorderDocs(stackID string, from, to int) {
	w := m.win()
	if l := w.layout(); l != nil {
		l.ReorderDocs(stackID, from, to)
		w.syncTabs()
	}
}

// The items of a center tab's menu that part a stack's tabs: first, as far as the
// stack has tabs to part.
const (
	tabMenuSplitRight = iota
	tabMenuSplitDown
)

// centerTabMenu is the context menu of a center tab, key's (§9.12): a stack with
// one tab has nothing to part, and without tmux nothing splits, so only closing
// is listed then, for the tab of a server with none whatever its stack holds
// (ADR-0089 §7); what would not fit (§2.3) is there, disabled.
func (m *Model) centerTabMenu(tx locales.Messages, s stackPane, key string) []widget.MenuItem {
	closeTab := widget.MenuItem{Icon: icons.X, Label: tx.PaneMenuClose()}
	if m.win().anyPlain(m, []string{key}) || len(s.members) < 2 {
		return []widget.MenuItem{closeTab}
	}
	return []widget.MenuItem{
		tabMenuSplitRight: {Icon: icons.Columns2, Label: tx.PaneMenuSplitRight(), Disabled: !m.CanSplitTab(key, s.id, panes.Right)},
		tabMenuSplitDown:  {Icon: icons.Rows2, Label: tx.PaneMenuSplitDown(), Disabled: !m.CanSplitTab(key, s.id, panes.Bottom)},
		2:                 {Separator: true},
		3:                 closeTab,
	}
}

// centerTabMenuChosen does item of tab i's menu, of n items, and returns the tab
// to close now, closed when it is none of the menu's. What parts the stack waits
// with no tree too: it makes one.
func (m *Model) centerTabMenuChosen(s stackPane, i, item, n, closed int) int {
	if item == n-1 {
		return i
	}
	name := s.members[i]
	switch item {
	case tabMenuSplitRight:
		m.afterStacks(func() { m.userSplit(name, s.id, panes.Right) })
	case tabMenuSplitDown:
		m.afterStacks(func() { m.userSplit(name, s.id, panes.Bottom) })
	}
	return closed
}

// tabInsert returns where a tab dropped at x in a bar goes among the tabs at
// boxes, by their middles, and the x of the line that shows it: between two tabs,
// or past the last.
func tabInsert(boxes []ui.Rect, x float32) (at int, line float32) {
	at = len(boxes)
	for i, b := range boxes {
		if x < b.X+b.W/2 {
			at = i
			break
		}
	}
	switch {
	case len(boxes) == 0:
	case at == len(boxes):
		last := boxes[at-1]
		line = last.X + last.W + theme.Space(.25)
	default:
		line = boxes[at].X - theme.Space(.25)
	}
	return at, line
}

// tabWidthKey is what a text's width depends on.
type tabWidthKey struct {
	text, family string
	size         float32
	weight       int
}

// maxTabWidths bounds what textWidth keeps: titles are few, but names change.
const maxTabWidths = 256

// textWidth is how wide text is in the interface's font, kept: tabs are measured
// in every frame, and shaping them is not free.
// branchButton is the focus stack's branch at the tab bar's end, with how
// it stands to its upstream: the way to the session's Git tab (§9.8), as the
// palette's Show changes. Quiet as the text it was until the pointer comes.
func branchButton(c *ui.Context, t *theme.Tokens, m *Model, branch string) {
	tx := locales.In(c.Locale())
	b := ui.ButtonBase(c.Key("branch")).Height(t.Chip.Height).Shrink(0).Padding(0, theme.Space(1.5)).Gap(theme.Space(1)).
		AlignItems(ui.Center).Radius(t.Chip.Radius).Label(tx.BranchOpenGit(branch)).Tooltip(tx.BranchOpenGitTip())
	// The arrows' words: a button's name is all assistive technology hears
	// of what it holds.
	if words := gitSyncWords(tx, m.BranchSync); words != "" {
		b.Description(words)
	}
	fg := t.Color.TextMuted
	if b.Hovered() {
		b.Background(t.Color.StateHover)
		fg = t.Color.TextSecondary
	}
	b.Children(func() {
		icon(c, icons.GitBranch, t.Icon.Small, fg)
		text(c, branch, t.Type.Small, fg)
		// Its own row: the Git tab's spacing, the arrows apart.
		if m.BranchSync.Known() {
			ui.Row(c).Gap(theme.Space(1)).Margin(0, 0, 0, theme.Space(1)).AlignItems(ui.Center).Shrink(0).Children(func() {
				gitSync(c, t, m.BranchSync)
			})
		}
	})
	if b.Clicked() {
		m.do(Action{Kind: DoOpenChanges})
	}
}

func (m *Model) textWidth(t *theme.Tokens, text string, style theme.TextStyle) float32 {
	k := tabWidthKey{text, t.Font.UI, style.Size, style.Weight}
	if w, ok := m.win().tabWidths[k]; ok {
		return w
	}
	if m.win().tabWidths == nil || len(m.win().tabWidths) >= maxTabWidths {
		m.win().tabWidths = map[tabWidthKey]float32{}
	}
	w, _ := ui.ShapeText(text, ui.Font{Family: k.family, Size: k.size, Weight: k.weight}, 0).Size()
	m.win().tabWidths[k] = w
	return w
}

// tabTitle is a session's tab's title (§9.12): what its row shows, shorter. A
// delegation past its first round says which it is in (ADR-0027): a new round
// is a new session, and its tab would otherwise read as the last one's.
func (m *Model) tabTitle(tx locales.Messages, name string) string {
	st, _ := m.session(name)
	title := cmp.Or(st.DisplayName(), name)
	if st.Round > 1 {
		return textsafe.Line(title, 16) + " · " + tx.DelegationRound(st.Round)
	}
	return textsafe.Line(title, 24)
}

// tabsFit says whether a stack's tabs show as icons (§2.3), as their titles do
// not fit its bar or it shows its members in the body, and how much of the bar
// they leave. It asks of each tab what it could take at most, with a status dot
// and in the chosen tab's weight: an agent starting to wait or the user choosing
// another tab must not turn the bar to icons and back.
func (m *Model) tabsFit(t *theme.Tokens, tx locales.Messages, s stackPane) (compact bool, left float32) {
	// The bar's padding on the right, the + and the view switch.
	w := m.win()
	room := s.rect.W - 2*w.paneMetrics.Frame - theme.Space(2) - t.Button.Height
	if m.canSwitchView(s.members) {
		room -= widget.IconSegmentedWidth(t, len(viewChoices)) + theme.Space(1.5)
	}
	if om, active := w.member(s.active); s.view != panes.ViewOverview && s.doc == "" && om != nil && !w.held[s.active] && om.chatEntry(active) {
		room -= widget.IconSegmentedWidth(t, 2) + theme.Space(1.5)
	}
	n := float32(len(s.members) + len(s.docs))
	list := 2*theme.Space(1.5) + theme.Space(.5)*max(n-1, 0)
	const dot = 6
	tabGap, closeButton := theme.Space(1.5), t.Height.Control-2*theme.Space(1.25)
	want := list
	for _, key := range s.members {
		want += theme.Space(2.5) + dot + tabGap + m.textWidth(t, w.tabTitle(tx, key), t.Type.Label) + tabGap + closeButton + theme.Space(1)
		if server := w.serverLabel(key); server != "" {
			want += m.textWidth(t, server, t.Type.Label) + tabGap
		}
	}
	for _, key := range s.docs {
		title := ""
		if _, tb := w.doc(key); tb != nil {
			title = tabTitle(tx, *tb)
		}
		want += theme.Space(2.5) + t.Icon.Small + tabGap + m.textWidth(t, title, t.Type.Label) + tabGap + closeButton + theme.Space(1)
		if server := w.serverLabel(key); server != "" {
			want += m.textWidth(t, server, t.Type.Label) + tabGap
		}
	}
	if want <= room && (s.view == panes.ViewTabs || s.doc != "") {
		return false, room - want
	}
	return true, room - list - n*t.Height.Control
}

// dropZone is where a tab dragged lands in a stack's body (§9.12), and what it
// would take there, both in percent of the body: its middle joins the stack, its
// edges make a new stack on that side.
type dropZone struct {
	key        string
	join       bool
	side       panes.Side
	x, y, w, h float32
	area       [4]float32
}

var dropZoneTable = []dropZone{
	{key: "join", join: true, x: 25, y: 25, w: 50, h: 50, area: [4]float32{0, 0, 100, 100}},
	{key: "left", side: panes.Left, w: 25, h: 100, area: [4]float32{0, 0, 50, 100}},
	{key: "right", side: panes.Right, x: 75, w: 25, h: 100, area: [4]float32{50, 0, 50, 100}},
	{key: "top", side: panes.Top, x: 25, w: 50, h: 25, area: [4]float32{0, 0, 100, 50}},
	{key: "bottom", side: panes.Bottom, x: 25, y: 75, w: 50, h: 25, area: [4]float32{0, 50, 100, 50}},
}

func (z dropZone) label(tx locales.Messages) string {
	switch {
	case z.join:
		return tx.PaneDropJoin()
	case z.side == panes.Left:
		return tx.PaneDropLeft()
	case z.side == panes.Right:
		return tx.PaneDropRight()
	case z.side == panes.Top:
		return tx.PaneDropTop()
	}
	return tx.PaneDropBottom()
}

// dropZones lies over a stack's body while a tab is dragged (§9.12): an empty
// box for each place it can land, and over them, taking no pointer, the part of
// the body the tab would take from where the pointer is. A tab's own stack has no
// middle to join, and an edge it would not fit on (§2.3) is not built at all, so
// it neither shows nor takes the tab. Last of what the stack builds: it covers
// the cards and the search bar too, which take no tab.
func dropZones(c *ui.Context, t *theme.Tokens, m *Model, s stackPane) {
	d := m.win().tabDrag
	if d == nil {
		return
	}
	tx := locales.In(c.Locale())
	ti := t.TerminalIsland
	ui.Box(c.Key("drop-zones")).Absolute().Top(t.Height.TabBar).Left(0).Right(0).Bottom(0).PassThrough().Children(func() {
		var area *[4]float32
		for i := range dropZoneTable {
			z := &dropZoneTable[i]
			if z.join && s.id == d.From || !z.join && !m.CanSplitTab(d.Session, s.id, z.side) {
				continue
			}
			e := ui.Box(c.Key("drop-" + z.key)).Absolute().LeftPercent(z.x).TopPercent(z.y).WidthPercent(z.w).HeightPercent(z.h).
				Label(z.label(tx))
			if _, over := ui.DragOver[tabValue](e); over {
				area = &z.area
			}
			if v, ok := ui.Drop[tabValue](e); ok {
				zone := *z
				m.afterStacks(func() {
					if zone.join {
						m.userMove(v.Session, s.id, len(s.members)+len(s.docs))
					} else {
						m.userSplit(v.Session, s.id, zone.side)
					}
				})
			}
		}
		if area != nil {
			a := *area
			ui.Box(c.Key("drop-area")).Absolute().LeftPercent(a[0]).TopPercent(a[1]).WidthPercent(a[2]).HeightPercent(a[3]).
				Padding(theme.Space(1)).PassThrough().Children(func() {
				ui.Box(c).Fill().PassThrough().Radius(t.Radius.Md).Background(ti.DropFill).Border(1, ti.DropBorder)
			})
		}
	})
}

// offline lies over the terminal, under the tab bar, while the connection
// is down (§9.12): the terminal keeps its content under a Scrim, and a
// banner at its top says that typing goes nowhere. It takes no pointer:
// the user can still select and copy what the terminal shows.
func offline(c *ui.Context, t *theme.Tokens, top float32) {
	tx := locales.In(c.Locale())
	ui.Column(c.Key("offline")).Absolute().Top(top).Left(0).Right(0).Bottom(0).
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
