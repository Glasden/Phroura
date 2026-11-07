package view

import (
	"math"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"phroura/internal/panes"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

// TerminalFont keeps geometry independent of whether a terminal has attached.
// Its zero values match terminal.Font's defaults.
type TerminalFont struct {
	Family     string
	Size       float32
	Weight     int
	LineHeight float32
}

type paneFontKey struct {
	TerminalFont
	scale float32
}

// syncTabs publishes the focused member and a copy of the tree's tab order.
// A single remaining stack in its tabs goes back to the legacy representation:
// one with another view keeps its tree, which holds that (ADR-0017).
func (m *Model) syncTabs() {
	if m.Layout == nil {
		return
	}
	m.Mounted = m.Layout.Members()
	m.Shown = ""
	if s := m.Layout.FocusStack(); s != nil {
		m.Shown = s.Active
	}
	if m.Layout.Root == nil || m.Layout.Plain() {
		m.soleStack = ""
		if s := m.Layout.FocusStack(); s != nil {
			m.soleStack = s.ID
		}
		m.Layout = nil
	}
}

// StackNow follows a stack a tree named as the tree goes and leaves it the window's
// one, which has no id, and as that grows a tree again, with it as the first stack.
// It says whether the stack stands: a stack's id can come back on another later.
func (m *Model) StackNow(id string) (string, bool) {
	if m.Layout != nil {
		if id == "" {
			id = panes.FirstStack
		}
		return id, m.Layout.Stack(id) != nil
	}
	return "", (id == "" || id == m.soleStack) && len(m.Mounted) > 0
}

func (m *Model) ShowTab(name string) {
	if m.Layout != nil {
		m.Layout.Open(name)
		m.syncTabs()
		return
	}
	m.Shown = name
	if !slices.Contains(m.Mounted, name) {
		m.Mounted = append(m.Mounted, name)
	}
}

// ShowForUser is ShowTab for the user asking to see the session, from the left
// column or by making it. Restoring a layout and what an agent does come through
// ShowTab, and leave the rest.
func (m *Model) ShowForUser(name string) {
	m.ShowTab(name)
	m.ForUser(name)
}

// ForUser is what the user asking to see a session does to its stack (ADR-0017): cards
// give way to the tabs, and a cell takes the keyboard, as its terminal stands already
// and none appears to take it.
func (m *Model) ForUser(name string) {
	m.focus.held = ""
	switch s := m.Layout.StackOf(name); s.Shows() {
	case panes.ViewOverview:
		m.SetStackView(s.ID, panes.ViewTabs)
	case panes.ViewGrid:
		m.focus.back = true
	}
}

// expandMember is a card or a tab of an overview clicked: the stack goes to its
// tabs, showing that member.
func (m *Model) expandMember(stackID, name string) {
	m.ActivateTab(stackID, name)
	m.SetStackView(stackID, panes.ViewTabs)
}

// CanStackView reports whether SetStackView would do it, by the same rules, with
// nothing changed: a grid needs room for two cells to start with.
func (m *Model) CanStackView(stackID string, v panes.View) bool {
	if m.NoTmux {
		return false
	}
	l := m.Layout
	if l == nil {
		if stackID != "" {
			return false
		}
		l = panes.New(m.Mounted, m.Shown)
		stackID = l.Focus
	}
	if l.Stack(stackID) == nil {
		return false
	}
	return v != panes.ViewGrid || m.paneMetrics.GridFits(l.Place(m.paneArea, m.paneMetrics)[stackID])
}

// SetStackView has a stack show its members as v (ADR-0017). The window's one stack
// gets a tree to hold anything but its tabs, and goes back to none with them.
func (m *Model) SetStackView(stackID string, v panes.View) bool {
	if !m.CanStackView(stackID, v) {
		return false
	}
	l := m.Layout
	if l == nil {
		l = panes.New(m.Mounted, m.Shown)
		stackID = l.Focus
	}
	l.SetView(stackID, v)
	m.Layout = l
	m.syncTabs()
	return true
}

// userView is SetStackView for the user's own doing, which a grid's terminals
// narrowing has the right island give way to (ADR-0017).
func (m *Model) userView(stackID string, v panes.View) bool {
	ok := m.SetStackView(stackID, v)
	m.weighRight = m.weighRight || ok && v == panes.ViewGrid
	return ok
}

// SetFocusStackView is userView for the commands on the focus stack, which sends
// the keyboard back to it.
func (m *Model) SetFocusStackView(v panes.View) {
	if m.userView(m.FocusStackID(), v) {
		m.focus.back = true
	}
}

// viewOf is how a stack in r shows its members now: a grid with no room for two
// cells draws as its tabs, its one cell being all there is to show.
func (m *Model) viewOf(s *panes.Stack, r panes.Rect) panes.View {
	v := s.Shows()
	if v == panes.ViewGrid && len(m.paneMetrics.Cells(r, s.Members, s.Active).Cells) < 2 {
		return panes.ViewTabs
	}
	return v
}

// focusOverview says that the focus stack shows its cards and no terminal.
func (m *Model) focusOverview() bool {
	return m.Layout.FocusStack().Shows() == panes.ViewOverview
}

// Watched is the session the user is looking at, "" for none: Shown, unless the
// focus stack shows its cards. Shown goes on naming its selected member then, for the
// right island and the left column, but what happens in it is news (ADR-0017).
func (m *Model) Watched() string {
	if m.focusOverview() {
		return ""
	}
	return m.Shown
}

func (m *Model) ActivateTab(stackID, name string) {
	if m.Layout != nil {
		m.Layout.Activate(stackID, name)
		m.syncTabs()
		return
	}
	if stackID == "" && slices.Contains(m.Mounted, name) {
		m.Shown = name
	}
}

func (m *Model) CloseTab(name string) {
	if m.Layout != nil {
		m.Layout.Close(name)
		m.syncTabs()
		return
	}
	i := slices.Index(m.Mounted, name)
	if i < 0 {
		return
	}
	m.Mounted = append(m.Mounted[:i:i], m.Mounted[i+1:]...)
	if m.Shown != "" && !slices.Contains(m.Mounted, m.Shown) {
		m.Shown = ""
		if len(m.Mounted) > 0 {
			m.Shown = m.Mounted[min(i, len(m.Mounted)-1)]
		}
	}
}

// CloseEnded closes the tab of a child whose session ended, which nobody here asked
// for and an agent can bring about (ADR-0019, invariant 4), and says whether it did.
// The keyboard stays as it is, so what it could not stay through stays open for the
// user: the member the focus stack shows, as the keyboard would come down in another
// session; a stack's last member under a card, the search bar or a dialog, as a stack
// going builds them anew (overTerminal); and the last but one of the focus stack,
// where its one member goes back to its tabs: from an overview the card with the
// keyboard would turn into a terminal, and from a grid the cell's terminal is built
// anew, with what is over it to go back to it.
func (m *Model) CloseEnded(name string) bool {
	if name == m.Shown {
		return false
	}
	if m.Layout != nil {
		s := m.Layout.StackOf(name)
		if s != nil && len(s.Members) == 1 && m.overTerminal() {
			return false
		}
		if s != nil && s.ID == m.Layout.Focus && len(s.Members) == 2 &&
			(s.View == panes.ViewOverview || s.View == panes.ViewGrid && m.overTerminal()) {
			return false
		}
	}
	was := m.FocusStackID()
	m.KeepKeyboard = true
	m.CloseTab(name)
	if m.focus.stack == was {
		m.focus.stack = m.FocusStackID()
	}
	return true
}

func (m *Model) ReorderTab(stackID string, from, to int) {
	if m.Layout != nil {
		m.Layout.Reorder(stackID, from, to)
		m.syncTabs()
		return
	}
	if stackID == "" {
		m.Mounted = widget.Moved(m.Mounted, from, to)
	}
}

func (m *Model) MoveTab(name, stackID string, at int) {
	if m.Layout != nil {
		m.Layout.Move(name, stackID, at)
		m.syncTabs()
		return
	}
	if stackID != "" || !slices.Contains(m.Mounted, name) {
		return
	}
	m.ReorderTab("", slices.Index(m.Mounted, name), max(0, min(at, len(m.Mounted))))
	m.ActivateTab("", name)
}

func (m *Model) SplitTab(name, stackID string, side panes.Side) bool {
	if m.NoTmux {
		return false
	}
	l := m.Layout
	if l == nil {
		// Any other ID is a stack that went earlier in this frame, not the new
		// tree's first, which only shares it.
		if stackID != "" {
			return false
		}
		l = panes.New(m.Mounted, m.Shown)
		stackID = l.Focus
	}
	if !l.CanSplit(name, stackID, side, m.paneArea, m.paneMetrics) {
		return false
	}
	if _, ok := l.Split(name, stackID, side); !ok {
		return false
	}
	m.Layout = l
	m.syncTabs()
	return true
}

// RenameTab gives a session's tab its new name. A tab kept under that name, its
// session ended, gives way: the name is the live session's now, and one name twice
// is no tree (Clean drops it, and the whole layout from what is remembered).
func (m *Model) RenameTab(old, name string) {
	if old != name && slices.Contains(m.Mounted, old) && slices.Contains(m.Mounted, name) {
		// A focus stack going with the tab moves the focus. On the server's word the
		// keyboard does not follow it (followFocus), unless the user moved it since.
		was := m.FocusStackID()
		m.CloseTab(name)
		if m.KeepKeyboard && m.focus.stack == was {
			m.focus.stack = m.FocusStackID()
		}
		if m.focus.session == name {
			m.focus.session = ""
		}
	}
	if m.focus.session == old {
		m.focus.session = name
	}
	if m.focus.held == old {
		m.focus.held = name
	}
	if m.Layout != nil {
		m.Layout.Rename(old, name)
		m.syncTabs()
		return
	}
	for i, n := range m.Mounted {
		if n == old {
			m.Mounted[i] = name
		}
	}
	if m.Shown == old {
		m.Shown = name
	}
}

// RestoreTabs owns its snapshot. Tabs absent from a valid tree are added to
// its focused stack, including tabs opened while disk or server reads waited.
func (m *Model) RestoreTabs(l *panes.Layout, mounted []string, shown string) {
	m.Layout = l.Clean(func(name string) bool { return slices.Contains(mounted, name) })
	m.Mounted, m.Shown = slices.Clone(mounted), shown
	if m.Layout == nil {
		return
	}
	for _, name := range mounted {
		if m.Layout.StackOf(name) == nil {
			m.Layout.Open(name)
		}
	}
	m.syncTabs()
}

func (m *Model) FocusStack(stackID string) {
	if m.Layout != nil {
		m.Layout.SetFocus(stackID)
		m.syncTabs()
	}
}

// splitUp says that the center has more than one stack.
func (m *Model) splitUp() bool { return m.Layout != nil && !m.Layout.Single() }

// FocusNextStack moves the focus delta stacks along the tree, and the keyboard
// with it as the next frame builds (followFocus), and returns the stack it is
// in. It is for the user's keys; with one stack it does nothing.
func (m *Model) FocusNextStack(delta int) string {
	if m.Layout == nil {
		return ""
	}
	id := m.Layout.NextFocus(delta)
	m.syncTabs()
	return id
}

// FocusStackID is the ID of the stack with the focus, "" for the single stack.
func (m *Model) FocusStackID() string {
	if s := m.Layout.FocusStack(); s != nil {
		return s.ID
	}
	return ""
}

// CanSplitTab reports whether SplitTab would split, by the same rules, with
// nothing changed: the drop zones (§9.12) and whoever offers a split ask it.
func (m *Model) CanSplitTab(name, stackID string, side panes.Side) bool {
	if m.NoTmux {
		return false
	}
	l := m.Layout
	if l == nil {
		l = panes.New(m.Mounted, m.Shown)
		if stackID == "" {
			stackID = l.Focus
		}
	}
	return l.CanSplit(name, stackID, side, m.paneArea, m.paneMetrics)
}

// SplitShown splits the focus stack's shown member off to side of its stack: what
// the user's keys and menus do.
func (m *Model) SplitShown(side panes.Side) bool {
	return m.userSplit(m.Shown, m.FocusStackID(), side)
}

// OpenBeside opens names, what a session's agent just started, in a stack of their
// own beside the stack that session shows in, along the longer side of that stack or
// else the other (ADR-0017). It says false, and changes nothing, unless the session's
// terminal shows and the stacks keep their least size. Neither the keyboard nor what
// any stack shows moves. A window of one stack makes a tree here, which names that
// stack and rebuilds its terminal: followFocus takes neither for the user's doing. A
// card or a search bar over that terminal would lose what is typed in it, so that it
// waits for the next batch instead.
func (m *Model) OpenBeside(parent string, names []string, v panes.View) (string, bool) {
	if !slices.Contains(m.VisibleSessions(), parent) {
		return "", false
	}
	if m.Layout == nil && m.overTerminal() {
		return "", false
	}
	l := m.Layout
	if l == nil {
		l = panes.New(m.Mounted, m.Shown)
	}
	s := l.StackOf(parent)
	if s == nil {
		return "", false
	}
	r := l.Place(m.paneArea, m.paneMetrics)[s.ID]
	sides := []panes.Side{panes.Right, panes.Bottom}
	if r.H > r.W {
		sides = []panes.Side{panes.Bottom, panes.Right}
	}
	for _, side := range sides {
		next := l.Clone()
		id, ok := next.Insert(names, s.ID, side, v)
		if !ok || !next.Fits(m.paneArea, m.paneMetrics) {
			continue
		}
		was := m.FocusStackID()
		m.KeepKeyboard = true
		m.Layout = next
		m.syncTabs()
		if m.focus.stack == was {
			m.focus.stack = m.FocusStackID()
		}
		return id, true
	}
	return "", false
}

// overTerminal says that a card or the search bar is over the window's one stack, or
// a dialog that gives the keyboard back to it as it closes. Making or losing its tree
// builds all of that anew: what is typed in it goes, and the keyboard with nowhere to
// go back to.
func (m *Model) overTerminal() bool {
	return m.Search.Open || m.Panes.RightHidden && m.floating() != nil || m.dialogOpen()
}

// JoinStack adds what a session's agent started later to the stack opened for the
// first, as long as that stands. Its rectangle stays; a grid gives them cells while
// it has room, which builds the terminal that had its tabs anew: that moves no
// keyboard. One member shows in its tabs whatever the view, and a user in there keeps
// the terminal: cards in its place would be the agent's doing. That can leave the
// window with no tree, for the next batch while a card waits (OpenBeside). A dialog
// up over a grid's one member keeps them out for now: it goes back to that terminal
// as it closes, which their cells would have built anew.
func (m *Model) JoinStack(stackID string, names []string) bool {
	if m.Layout == nil {
		if stackID != "" {
			return false
		}
		for _, name := range names {
			if name != "" && !slices.Contains(m.Mounted, name) {
				m.Mounted = append(m.Mounted, name)
			}
		}
		return true
	}
	s := m.Layout.Stack(stackID)
	alone := s != nil && stackID == m.Layout.Focus && s.Shows() == panes.ViewTabs
	keep := alone && s.View == panes.ViewOverview
	if keep && m.Layout.Single() && m.overTerminal() {
		return false
	}
	if alone && s.View == panes.ViewGrid && m.dialogOpen() {
		return false
	}
	if !m.Layout.Join(names, stackID) {
		return false
	}
	if keep && s.Shows() == panes.ViewOverview {
		m.Layout.SetView(stackID, panes.ViewTabs)
	}
	was := m.FocusStackID()
	m.KeepKeyboard = true
	m.syncTabs()
	if m.focus.stack == was {
		m.focus.stack = m.FocusStackID()
	}
	return true
}

// PaneArea is the room the stacks share, in DIPs, as this frame's layout had it.
func (m *Model) PaneArea() panes.Rect { return m.paneArea }

// PaneMetrics is what sizes the stacks, as this frame's layout had it.
func (m *Model) PaneMetrics() panes.Metrics { return m.paneMetrics }

// autoCollapseCols is how many columns the right island gives way to, with
// AutoCollapseRight on (ADR-0015): a terminal's usual width, which agents' TUIs
// are comfortable at.
const autoCollapseCols = 80

// The user's own changes to the tree, the only ones the right island gives way
// to (ADR-0015 rule 1): userSplit, userView to a grid, and userClose and userMove
// when a stack goes with its last tab. The app's and agents' changes do not come
// through here: only the user moves the right island.

func (m *Model) userSplit(name, stackID string, side panes.Side) bool {
	ok := m.SplitTab(name, stackID, side)
	m.weighRight = m.weighRight || ok
	return ok
}

// userClose closes a tab, which detaches: the session keeps running (§9.12).
func (m *Model) userClose(name string) {
	stacks := len(m.Layout.Stacks())
	m.do(Action{Kind: DoDetach, Session: name})
	m.CloseTab(name)
	m.weighRight = m.weighRight || len(m.Layout.Stacks()) < stacks
}

func (m *Model) userMove(name, stackID string, at int) {
	stacks := len(m.Layout.Stacks())
	m.MoveTab(name, stackID, at)
	m.weighRight = m.weighRight || len(m.Layout.Stacks()) < stacks
}

// syncRightIsland hides the right island by itself as ADR-0015 says. It runs as
// the frame starts, before anything takes the island's width, so that the
// terminals change size once, for the user's change and the hiding together
// (§2.2). The floor came earlier: SplitTab and a grid's cells keep to what fits with
// the island as it is, so nothing hides to make room. Here it hides only if that
// brings every terminal to autoCollapseCols, which four columns on a window 2560
// wide never reach.
func (m *Model) syncRightIsland(c *ui.Context, w, h float32) {
	if m.autoCollapsed && !m.Panes.RightHidden {
		// The user wants it after all, for this form of the tree.
		m.autoCollapsed, m.keptShape = false, m.Layout.Shape()
	}
	if m.keptShape != "" && m.keptShape != m.Layout.Shape() {
		m.keptShape = ""
	}
	weigh := m.weighRight
	m.weighRight = false
	if !weigh || !m.Settings.AutoCollapseRight || m.Layout == nil || m.Panes.RightHidden || m.keptShape != "" {
		return
	}
	// Computed, not read from the terminals: they take a frame to follow.
	hidden := m.Panes
	hidden.RightHidden = true
	if m.fewestCols(panes.Rect{W: widget.CenterWidth(c, m.Panes, w), H: h}) < autoCollapseCols &&
		m.fewestCols(panes.Rect{W: widget.CenterWidth(c, hidden, w), H: h}) >= autoCollapseCols {
		m.Panes.RightHidden, m.autoCollapsed = true, true
	}
}

// fewestCols is how many columns the narrowest terminal of the tree has in area,
// a grid's cells each being one; a stack's cards are none.
func (m *Model) fewestCols(area panes.Rect) int {
	fewest := 0
	see := func(cols int) {
		if fewest == 0 || cols < fewest {
			fewest = cols
		}
	}
	rects := m.Layout.Place(area, m.paneMetrics)
	for _, s := range m.Layout.Stacks() {
		r := rects[s.ID]
		switch m.viewOf(s, r) {
		case panes.ViewOverview:
		case panes.ViewGrid:
			for _, cell := range m.paneMetrics.Cells(r, s.Members, s.Active).Cells {
				cols, _ := m.paneMetrics.CellTerm(cell)
				see(cols)
			}
		default:
			cols, _ := m.paneMetrics.Grid(r)
			see(cols)
		}
	}
	return fewest
}

// termHandle is the handle of a stack's terminal, kept as long as the stack.
func (m *Model) termHandle(stackID string) *ui.Handle {
	h := m.focus.terms[stackID]
	if h == nil {
		if m.focus.terms == nil {
			m.focus.terms = map[string]*ui.Handle{}
		}
		h = &ui.Handle{}
		m.focus.terms[stackID] = h
	}
	return h
}

// termFocus is the handle of the focus stack's terminal.
func (m *Model) termFocus() *ui.Handle { return m.termHandle(m.FocusStackID()) }

// terminalHasFocus reports whether some stack's terminal has the keyboard: not the
// button or the card a stack shows in its place (standIn), which hold the same
// handle, and do nothing with the Esc this is asked about.
func (m *Model) terminalHasFocus(c *ui.Context) bool {
	for id, h := range m.focus.terms {
		if h.FocusWithin(c) && !m.noTerminal(m.activeOf(id)) && m.Layout.Stack(id).Shows() != panes.ViewOverview {
			return true
		}
	}
	return false
}

// holdKeyboard reads KeepKeyboard for this build, before it, while the handles stand
// for what the last one built. A session's terminal that had the keyboard takes it
// again as its new name builds it anew, in a stack or alone in the window. If it did
// not, what the focus stack shows now stays without it (stackView): another session's
// in the place of a tab that went, or the renamed one's with the keyboard elsewhere.
// It names the session: the left column, built first, can still show another for the
// user, and that one takes the keyboard as ever.
func (m *Model) holdKeyboard(c *ui.Context) {
	m.focus.quiet = ""
	if m.KeepKeyboard && (m.focus.session == "" || m.focus.session != m.Shown || !m.focus.handle.FocusWithin(c)) {
		m.focus.quiet = m.Shown
	}
	m.KeepKeyboard = false
	m.focus.session, m.focus.handle = "", m.termFocus()
	if (!m.noTerminal(m.Shown) || m.chatOn(m.Shown)) && !m.focusOverview() {
		m.focus.session = m.Shown
	}
}

// activeOf is the session a stack shows: the shown one for the single stack.
func (m *Model) activeOf(stackID string) string {
	if s := m.Layout.Stack(stackID); s != nil {
		return s.Active
	}
	return m.Shown
}

// noTerminal reports whether a tab shows what stands for its terminal instead.
func (m *Model) noTerminal(session string) bool {
	return m.chatOn(session) || m.Ended[session] || m.NoSlot[session]
}

// VisibleSessions are the sessions whose terminals show (ADR-0017): a stack's cards
// show none, and its grid every cell.
func (m *Model) VisibleSessions() []string {
	if m.Layout != nil {
		var out []string
		rects := m.Layout.Place(m.paneArea, m.paneMetrics)
		for _, s := range m.Layout.Stacks() {
			r := rects[s.ID]
			switch m.viewOf(s, r) {
			case panes.ViewOverview:
			case panes.ViewGrid:
				for _, cell := range m.paneMetrics.Cells(r, s.Members, s.Active).Cells {
					out = append(out, cell.Member)
				}
			default:
				out = append(out, s.Active)
			}
		}
		return out
	}
	if m.Shown == "" {
		return nil
	}
	return []string{m.Shown}
}

func (m *Model) StackIDOf(session string) string {
	if s := m.Layout.StackOf(session); s != nil {
		return s.ID
	}
	return ""
}

func (m *Model) GridOf(session string) (cols, rows int, ok bool) {
	if m.paneArea.W <= 0 || m.paneArea.H <= 0 {
		return 0, 0, false
	}
	r := m.paneArea
	if m.Layout != nil {
		s := m.Layout.StackOf(session)
		// A newly created session will enter the focused stack.
		if s == nil {
			s = m.Layout.FocusStack()
		}
		if s == nil {
			return 0, 0, false
		}
		r = m.Layout.Place(m.paneArea, m.paneMetrics)[s.ID]
		if m.viewOf(s, r) == panes.ViewGrid {
			// A session joining the grid changes it, and one past what fits
			// takes the size of the last place when it comes to show.
			members := s.Members
			if !slices.Contains(members, session) {
				members = append(slices.Clone(members), session)
			}
			cells := m.paneMetrics.Cells(r, members, session).Cells
			if i := slices.IndexFunc(cells, func(c panes.Cell) bool { return c.Member == session }); i >= 0 {
				cols, rows = m.paneMetrics.CellTerm(cells[i])
				return cols, rows, cols > 0 && rows > 0
			}
		}
	}
	cols, rows = m.paneMetrics.Grid(r)
	return cols, rows, cols > 0 && rows > 0
}

func (m *Model) AttachOrder() []string {
	var out []string
	add := func(name string) {
		if name != "" && !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	add(m.Shown)
	for _, name := range m.VisibleSessions() {
		add(name)
	}
	for _, name := range m.Mounted {
		add(name)
	}
	return out
}

// syncPaneGeometry mirrors the terminal plugin's pixel rounding. Shape only
// runs when the font or device scale changes, even before terminals exist.
func (m *Model) syncPaneGeometry(c *ui.Context, t *theme.Tokens) {
	scale := m.scale
	if scale <= 0 {
		scale = c.Zoom()
	}
	font := m.TermFont
	if strings.TrimSpace(font.Family) == "" {
		font.Family = "monospace"
	}
	if font.Size <= 0 {
		font.Size = 13
	}
	if font.Weight <= 0 {
		font.Weight = 400
	}
	font.Weight = max(100, min(font.Weight, 900))
	if font.LineHeight <= 0 {
		font.LineHeight = 1
	}
	key := paneFontKey{font, scale}
	if key != m.paneFont {
		m.paneFont = key
		f := ui.Font{Family: font.Family, Size: font.Size, Weight: font.Weight}
		fm := f.Metrics()
		var adv float32
		const asciiPrintable = " !\"#$%&'()*+,-./0123456789:;<=>?@ABCDEFGHIJKLMNOPQRSTUVWXYZ[\\]^_`abcdefghijklmnopqrstuvwxyz{|}~"
		for _, g := range ui.Shape(asciiPrintable, f) {
			adv = max(adv, g.Advance)
		}
		m.paneMetrics.CellW = max(int(math.Ceil(float64(adv*scale-0.05))), 1)
		m.paneMetrics.CellH = max(int(math.Ceil(float64((fm.Ascent+fm.Descent+fm.LineGap)*font.LineHeight*scale-0.05))), 1)
	}
	m.paneMetrics.Scale = scale
	m.paneMetrics.PadX = int(math.Round(float64(t.Layout.TerminalPadding.X * scale)))
	m.paneMetrics.PadY = int(math.Round(float64(t.Layout.TerminalPadding.Y * scale)))
	m.paneMetrics.Bar, m.paneMetrics.Gap = t.Height.TabBar, t.Layout.Gap
	m.paneMetrics.Frame = 1 // theme.Elevation.Apply's border
	m.paneMetrics.CellBar, m.paneMetrics.Line = t.Height.Compact, 1
	w, h := c.Size()
	h -= t.Layout.TitleBar + t.Layout.StatusBar
	m.syncRightIsland(c, w, h)
	m.paneArea = panes.Rect{W: widget.CenterWidth(c, m.Panes, w), H: h}
}
