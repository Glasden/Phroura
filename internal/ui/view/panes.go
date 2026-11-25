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
func (m *Model) syncTabs() { m.win().syncTabs() }

func (w *Center) syncTabs() {
	if l := w.layout(); l != nil {
		w.setMounted(l.Members())
		front := ""
		if s := l.FocusStack(); s != nil {
			front = s.Active
			// A stack of docs alone leaves the session shown as it was: the right
			// island, the status bar and the drawer stay its (ADR-0108 §1).
			if front == "" && len(s.Docs) > 0 && slices.Contains(l.Members(), w.shown()) {
				front = w.shown()
			}
		}
		w.setShown(front)
		if l.Root == nil || l.Plain() {
			w.soleStack = ""
			if s := l.FocusStack(); s != nil {
				w.soleStack = s.ID
			}
			w.setLayout(nil)
		}
	}
	w.noteShown()
	w.project()
}

// StackNow follows a stack a tree named as the tree goes and leaves it the window's
// one, which has no id, and as that grows a tree again, with it as the first stack.
// It says whether the stack stands: a stack's id can come back on another later.
func (m *Model) StackNow(id string) (string, bool) {
	w := m.win()
	if l := w.layout(); l != nil {
		if id == "" {
			id = panes.FirstStack
		}
		return id, l.Stack(id) != nil
	}
	return "", (id == "" || id == w.soleStack) && len(w.mounted()) > 0
}

func (m *Model) ShowTab(name string) {
	w := m.win()
	// The user opening one closed while it waited: it is open again.
	delete(w.dropped, MemberKey(m.server, name))
	w.showTab(w.key(m, name))
}

func (w *Center) showTab(k string) {
	delete(w.held, k)
	delete(w.dropped, k)
	if l := w.layout(); l != nil {
		l.Open(k)
		// The session, not a doc over it (ADR-0108 §1).
		if s := l.StackOf(k); s != nil {
			l.HideDoc(s.ID)
		}
		w.syncTabs()
		return
	}
	w.setShown(k)
	if !slices.Contains(w.mounted(), k) {
		w.setMounted(append(w.mounted(), k))
	}
	w.syncTabs()
}

// ShowRestored is ShowTab for what the app opens by itself: the remembered
// tabs, the first session, plain shells for a server with no tmux. In a window
// several servers share it changes nothing the user looks at (ADR-0089 §5): a
// tab already there stays where it is, shown or not, and a new one joins the
// focus stack behind the one it shows; only a window with no tabs shows it.
func (m *Model) ShowRestored(name string) {
	w := m.win()
	if !w.Shared() {
		m.ShowTab(name)
		return
	}
	if m.ClosedWhileHeld(name) {
		return
	}
	k := w.key(m, name)
	m.quietly(func() {
		delete(w.held, k)
		if !slices.Contains(w.mounted(), k) {
			if l := w.layout(); l != nil {
				l.Join([]string{k}, w.joinTarget(l))
			} else {
				w.setMounted(append(w.mounted(), k))
			}
		}
		if w.layout() == nil && w.shown() == "" {
			w.setShown(k)
		}
		w.syncTabs()
	})
}

// ReleaseHeld lets go of m's members the window still holds from the last
// run (ADR-0089 §5), for its server opening none of its remembered tabs: none
// is left on it, or it remembered none.
func (m *Model) ReleaseHeld() {
	w := m.win()
	var gone []string
	for _, k := range w.mounted() {
		if w.held[k] && serverOf(k) == m.server {
			gone = append(gone, k)
		}
	}
	if len(gone) == 0 {
		return
	}
	m.quietly(func() {
		for _, k := range gone {
			w.closeTab(k)
		}
	})
}

// FocusOwn moves the focus to a cell of m's server when it is another's, for
// the user choosing m's server (ADR-0089 §3): the one m shows if it is drawn,
// else another of m's drawn, else m's tab brought forward in its stack. With
// none of its tabs in the window, the focus stays and only the current server
// changes.
func (m *Model) FocusOwn() {
	w := m.win()
	if !w.Shared() {
		return
	}
	if _, ok := w.own(m, w.shown()); ok {
		return
	}
	pick := ""
	visible := w.visible()
	if m.Shown != "" && slices.Contains(visible, w.key(m, m.Shown)) {
		pick = w.key(m, m.Shown)
	}
	for _, k := range visible {
		if _, ok := w.own(m, k); ok && pick == "" {
			pick = k
		}
	}
	if pick == "" && m.Shown != "" {
		pick = w.key(m, m.Shown)
	}
	if pick == "" && len(m.Mounted) > 0 {
		pick = w.key(m, m.Mounted[0])
	}
	if pick == "" {
		return
	}
	// The user's choice: the keyboard goes to the cell (followFocus).
	w.focus.back = true
	if l := w.layout(); l != nil {
		if s := l.StackOf(pick); s != nil {
			l.Activate(s.ID, pick)
			l.SetFocus(s.ID)
		}
	} else {
		w.setShown(pick)
	}
	w.syncTabs()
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
// and none appears to take it. The window's current server goes along (ADR-0089 §3).
func (m *Model) ForUser(name string) {
	w := m.win()
	w.focus.held = ""
	defer w.userMoved()
	switch s := w.layout().StackOf(w.key(m, name)); s.Shows() {
	case panes.ViewOverview:
		m.SetStackView(s.ID, panes.ViewTabs)
	case panes.ViewGrid:
		w.focus.back = true
	}
}

// expandMember is a card or a tab of an overview clicked: the stack goes to its
// tabs, showing that member.
func (m *Model) expandMember(stackID, key string) {
	m.ActivateTab(stackID, key)
	m.SetStackView(stackID, panes.ViewTabs)
}

// CanStackView reports whether SetStackView would do it, by the same rules, with
// nothing changed: a grid needs room for two cells to start with, and no member's
// server may lack tmux.
func (m *Model) CanStackView(stackID string, v panes.View) bool {
	w := m.win()
	l := w.layout()
	if l == nil {
		if stackID != "" || v != panes.ViewTabs && w.anyPlain(m, w.mounted()) {
			return false
		}
		l = w.newTree()
		stackID = l.Focus
	}
	s := l.Stack(stackID)
	if s == nil || v != panes.ViewTabs && w.anyPlain(m, s.Members) {
		return false
	}
	return v != panes.ViewGrid || w.paneMetrics.GridFits(l.Place(w.paneArea, w.paneMetrics)[stackID])
}

// SetStackView has a stack show its members as v (ADR-0017). The window's one stack
// gets a tree to hold anything but its tabs, and goes back to none with them.
func (m *Model) SetStackView(stackID string, v panes.View) bool {
	if !m.CanStackView(stackID, v) {
		return false
	}
	w := m.win()
	l := w.layout()
	if l == nil {
		l = w.newTree()
		stackID = l.Focus
	}
	l.SetView(stackID, v)
	w.setLayout(l)
	w.syncTabs()
	return true
}

// userView is SetStackView for the user's own doing, which a grid's terminals
// narrowing has the right island give way to (ADR-0017).
func (m *Model) userView(stackID string, v panes.View) bool {
	ok := m.SetStackView(stackID, v)
	m.win().weighRight = m.win().weighRight || ok && v == panes.ViewGrid
	return ok
}

// SetFocusStackView is userView for the commands on the focus stack, which sends
// the keyboard back to it.
func (m *Model) SetFocusStackView(v panes.View) {
	if m.userView(m.FocusStackID(), v) {
		m.win().focus.back = true
	}
}

// viewOf is how a stack in r shows its members now: a grid with no room for two
// cells draws as its tabs, its one cell being all there is to show.
func (m *Model) viewOf(s *panes.Stack, r panes.Rect) panes.View {
	v := s.Shows()
	if v == panes.ViewGrid && len(m.win().paneMetrics.Cells(r, s.Members, s.Active).Cells) < 2 {
		return panes.ViewTabs
	}
	return v
}

// focusOverview says that the focus stack shows its cards and no terminal.
func (m *Model) focusOverview() bool {
	return m.win().layout().FocusStack().Shows() == panes.ViewOverview
}

// Watched is the session the user is looking at, "" for none: Shown, unless the
// focus stack shows its cards, or what it shows is another server's. Shown goes on
// naming its selected member then, for the right island and the left column, but
// what happens in it is news (ADR-0017, ADR-0089 §4).
func (m *Model) Watched() string {
	if m.focusOverview() {
		return ""
	}
	if s := m.win().layout().FocusStack(); s != nil && s.Doc != "" {
		return ""
	}
	return m.win().shownOf(m)
}

// ActivateTab shows a member in its stack, which takes the focus: only the user
// does that.
func (m *Model) ActivateTab(stackID, key string) {
	w := m.win()
	defer w.userMoved()
	if l := w.layout(); l != nil {
		l.Activate(stackID, key)
		// A session's tab clicked shows the session again, over a doc too
		// (ADR-0108 §1).
		l.HideDoc(stackID)
		w.syncTabs()
		return
	}
	if stackID == "" && slices.Contains(w.mounted(), key) {
		w.setShown(key)
	}
	w.syncTabs()
}

func (m *Model) CloseTab(name string) {
	w := m.win()
	w.closeTab(w.key(m, name))
}

func (w *Center) closeTab(k string) {
	delete(w.held, k)
	if l := w.layout(); l != nil {
		l.Close(k)
		w.syncTabs()
		return
	}
	mounted := w.mounted()
	i := slices.Index(mounted, k)
	if i < 0 {
		return
	}
	mounted = append(mounted[:i:i], mounted[i+1:]...)
	w.setMounted(mounted)
	if s := w.shown(); s != "" && !slices.Contains(mounted, s) {
		// The tab shown before it, as a stack of the tree does (DESIGN §2.3).
		next := panes.LastShown(w.seen, mounted)
		if next == "" && len(mounted) > 0 {
			next = mounted[min(i, len(mounted)-1)]
		}
		w.setShown(next)
	}
	w.syncTabs()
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
	w := m.win()
	k := w.key(m, name)
	if k == w.shown() {
		return false
	}
	if l := w.layout(); l != nil {
		s := l.StackOf(k)
		if s != nil && len(s.Members) == 1 && m.overTerminal() {
			return false
		}
		if s != nil && s.ID == l.Focus && len(s.Members) == 2 &&
			(s.View == panes.ViewOverview || s.View == panes.ViewGrid && m.overTerminal()) {
			return false
		}
	}
	was := m.FocusStackID()
	m.KeepKeyboard = true
	w.closeTab(k)
	if w.focus.stack == was {
		w.focus.stack = m.FocusStackID()
	}
	return true
}

func (m *Model) ReorderTab(stackID string, from, to int) {
	w := m.win()
	if l := w.layout(); l != nil {
		l.Reorder(stackID, from, to)
		w.syncTabs()
		return
	}
	if stackID == "" {
		w.setMounted(widget.Moved(w.mounted(), from, to))
		w.syncTabs()
	}
}

func (m *Model) MoveTab(key, stackID string, at int) {
	w := m.win()
	if l := w.layout(); l != nil {
		if isDoc(key) {
			// at counts the stack's tabs, its sessions' first (ADR-0108 §1).
			if s := l.Stack(stackID); s != nil {
				l.MoveDoc(key, stackID, at-len(s.Members))
			}
		} else {
			l.Move(key, stackID, at)
		}
		w.syncTabs()
		return
	}
	mounted := w.mounted()
	if stackID != "" || !slices.Contains(mounted, key) {
		return
	}
	m.ReorderTab("", slices.Index(mounted, key), max(0, min(at, len(mounted))))
	m.ActivateTab("", key)
}

func (m *Model) SplitTab(key, stackID string, side panes.Side) bool {
	w := m.win()
	if w.anyPlain(m, []string{key}) {
		return false
	}
	l := w.layout()
	if l == nil {
		// Any other ID is a stack that went earlier in this frame, not the new
		// tree's first, which only shares it.
		if stackID != "" {
			return false
		}
		l = w.newTree()
		stackID = l.Focus
	}
	if isDoc(key) {
		if !l.CanSplitDoc(key, stackID, side, w.paneArea, w.paneMetrics) {
			return false
		}
		if _, ok := l.SplitDoc(key, stackID, side); !ok {
			return false
		}
	} else {
		if !l.CanSplit(key, stackID, side, w.paneArea, w.paneMetrics) {
			return false
		}
		if _, ok := l.Split(key, stackID, side); !ok {
			return false
		}
	}
	w.setLayout(l)
	w.syncTabs()
	w.userMoved()
	return true
}

// RenameTab gives a session's tab its new name. A tab kept under that name, its
// session ended, gives way: the name is the live session's now, and one name twice
// is no tree (Clean drops it, and the whole layout from what is remembered).
func (m *Model) RenameTab(old, name string) {
	w := m.win()
	// A closed one keeps its closing under its new name; an open one taking a
	// closed one's name is open.
	if co, cn := MemberKey(m.server, old), MemberKey(m.server, name); w.dropped[co] {
		delete(w.dropped, co)
		w.dropped[cn] = true
	} else {
		delete(w.dropped, cn)
	}
	ko, kn := w.key(m, old), w.key(m, name)
	if ko != kn && slices.Contains(w.mounted(), ko) && slices.Contains(w.mounted(), kn) {
		// A focus stack going with the tab moves the focus. On the server's word the
		// keyboard does not follow it (followFocus), unless the user moved it since.
		was := m.FocusStackID()
		w.closeTab(kn)
		if m.KeepKeyboard && w.focus.stack == was {
			w.focus.stack = m.FocusStackID()
		}
		if w.focus.session == kn {
			w.focus.session = ""
		}
	}
	if w.focus.session == ko {
		w.focus.session = kn
	}
	if w.focus.held == ko {
		w.focus.held = kn
	}
	if w.movedTo == ko {
		w.movedTo = kn
	}
	// One its server has not opened yet stays out of its tabs (ADR-0089 §5).
	if w.held[ko] {
		delete(w.held, ko)
		w.hold(kn)
	}
	// It was shown when it was, under either name.
	if t, ok := w.seen[ko]; ok && ko != kn {
		delete(w.seen, ko)
		w.seen[kn] = t
	}
	if l := w.layout(); l != nil {
		l.Rename(ko, kn)
		w.syncTabs()
		return
	}
	mounted := w.mounted()
	for i, n := range mounted {
		if n == ko {
			mounted[i] = kn
		}
	}
	if w.shown() == ko {
		w.setShown(kn)
	}
	w.syncTabs()
}

// RestoreTabs owns its snapshot. Tabs absent from a valid tree are added to
// its focused stack, including tabs opened while disk or server reads waited.
// In a window whose other servers have tabs already, or held for them, the
// tree is the window's: this server's tabs that went leave it, and those not in
// it join the focus stack, which goes on showing what it does (ADR-0089 §5).
func (m *Model) RestoreTabs(l *panes.Layout, mounted []string, shown string) {
	w := m.win()
	// What the user closed while it waited stays closed (ADR-0089 §5), with the
	// window shared or since gone back to this server alone.
	mounted = slices.DeleteFunc(slices.Clone(mounted), m.ClosedWhileHeld)
	keys := w.keys(m, mounted)
	if w.solo == nil && !w.onlyOwn(m) {
		m.quietly(func() {
			w.rejoin(m, keys)
			if m.NoTmux {
				w.gather(m)
			}
		})
		return
	}
	apply := func() {
		tree := w.keyed(m, l).Clean(func(k string) bool { return slices.Contains(keys, k) })
		w.setLayout(tree)
		w.setMounted(keys)
		front := w.key(m, shown)
		if m.ClosedWhileHeld(shown) {
			front = ""
			if tree != nil {
				front = tree.FocusStack().Active
			} else if len(keys) > 0 {
				front = keys[0]
			}
		}
		w.setShown(front)
		for _, k := range keys {
			if tree != nil && tree.StackOf(k) == nil {
				tree.Open(k)
			}
		}
		w.syncTabs()
	}
	// Shared, the window has only this server's tabs, though another may be the
	// current one, the keyboard in its controls.
	if w.solo == nil {
		m.quietly(apply)
		return
	}
	apply()
}

func (m *Model) FocusStack(stackID string) {
	w := m.win()
	if l := w.layout(); l != nil {
		l.SetFocus(stackID)
		w.syncTabs()
		w.userMoved()
	}
}

// ClosedWhileHeld says that the user closed the session's tab while it waited for
// its server, which then does not open it (ADR-0089 §5).
func (m *Model) ClosedWhileHeld(name string) bool {
	return m.win().dropped[MemberKey(m.server, name)]
}

// focusHere is the user's focus coming to a stack, the single one too: what it
// shows becomes the current server's (ADR-0089 §3).
func (m *Model) focusHere(stackID string) {
	if m.win().layout() == nil {
		m.win().userMoved()
		return
	}
	m.FocusStack(stackID)
}

// splitUp says that the center has more than one stack.
func (m *Model) splitUp() bool { l := m.win().layout(); return l != nil && !l.Single() }

// FocusNextStack moves the focus delta stacks along the tree, and the keyboard
// with it as the next frame builds (followFocus), and returns the stack it is
// in. It is for the user's keys; with one stack it does nothing.
func (m *Model) FocusNextStack(delta int) string {
	w := m.win()
	l := w.layout()
	if l == nil {
		return ""
	}
	id := l.NextFocus(delta)
	w.syncTabs()
	w.userMoved()
	return id
}

// FocusStackID is the ID of the stack with the focus, "" for the single stack.
func (m *Model) FocusStackID() string {
	if s := m.win().layout().FocusStack(); s != nil {
		return s.ID
	}
	return ""
}

// CanSplitTab reports whether SplitTab would split, by the same rules, with
// nothing changed: the drop zones (§9.12) and whoever offers a split ask it.
func (m *Model) CanSplitTab(key, stackID string, side panes.Side) bool {
	w := m.win()
	if w.anyPlain(m, []string{key}) {
		return false
	}
	l := w.layout()
	if l == nil {
		l = w.newTree()
		if stackID == "" {
			stackID = l.Focus
		}
	}
	if isDoc(key) {
		return l.CanSplitDoc(key, stackID, side, w.paneArea, w.paneMetrics)
	}
	return l.CanSplit(key, stackID, side, w.paneArea, w.paneMetrics)
}

// SplitShown splits the focus stack's shown member off to side of its stack: what
// the user's keys and menus do.
func (m *Model) SplitShown(side panes.Side) bool {
	return m.userSplit(m.win().shown(), m.FocusStackID(), side)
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
	w := m.win()
	kp, ks := w.key(m, parent), w.keys(m, names)
	if !slices.Contains(w.visible(), kp) {
		return "", false
	}
	if w.layout() == nil && m.overTerminal() {
		return "", false
	}
	l := w.layout()
	if l == nil {
		l = w.newTree()
	}
	s := l.StackOf(kp)
	if s == nil {
		return "", false
	}
	r := l.Place(w.paneArea, w.paneMetrics)[s.ID]
	sides := []panes.Side{panes.Right, panes.Bottom}
	if r.H > r.W {
		sides = []panes.Side{panes.Bottom, panes.Right}
	}
	for _, side := range sides {
		next := l.Clone()
		id, ok := next.Insert(ks, s.ID, side, v)
		if !ok || !next.Fits(w.paneArea, w.paneMetrics) {
			continue
		}
		was := m.FocusStackID()
		m.KeepKeyboard = true
		w.setLayout(next)
		w.syncTabs()
		if w.focus.stack == was {
			w.focus.stack = m.FocusStackID()
		}
		return id, true
	}
	return "", false
}

// overTerminal says that a card or the search bar is over the window's one stack, or
// a dialog that gives the keyboard back to it as it closes. Making or losing its tree
// builds all of that anew: what is typed in it goes, and the keyboard with nowhere to
// go back to. The cards are the current server's, the dialogs and the search bars any
// of the window's.
func (m *Model) overTerminal() bool {
	w := m.win()
	cur := w.current(m)
	return w.searching() || cur.Panes.RightHidden && cur.floating() != nil || w.dialogOpen()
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
	w := m.win()
	ks := w.keys(m, names)
	l := w.layout()
	if l == nil {
		if stackID != "" {
			return false
		}
		mounted := w.mounted()
		for _, k := range ks {
			if k != "" && !slices.Contains(mounted, k) {
				mounted = append(mounted, k)
			}
		}
		w.setMounted(mounted)
		w.syncTabs()
		return true
	}
	s := l.Stack(stackID)
	alone := s != nil && stackID == l.Focus && s.Shows() == panes.ViewTabs
	keep := alone && s.View == panes.ViewOverview
	if keep && l.Single() && m.overTerminal() {
		return false
	}
	if alone && s.View == panes.ViewGrid && w.dialogOpen() {
		return false
	}
	if !l.Join(ks, stackID) {
		return false
	}
	if keep && s.Shows() == panes.ViewOverview {
		l.SetView(stackID, panes.ViewTabs)
	}
	was := m.FocusStackID()
	m.KeepKeyboard = true
	w.syncTabs()
	if w.focus.stack == was {
		w.focus.stack = m.FocusStackID()
	}
	return true
}

// PaneArea is the room the stacks share, in DIPs, as this frame's layout had it.
func (m *Model) PaneArea() panes.Rect { return m.win().paneArea }

// PaneMetrics is what sizes the stacks, as this frame's layout had it.
func (m *Model) PaneMetrics() panes.Metrics { return m.win().paneMetrics }

// autoCollapseCols is how many columns the right island gives way to, with
// AutoCollapseRight on (ADR-0015): a terminal's usual width, which agents' TUIs
// are comfortable at.
const autoCollapseCols = 80

// The user's own changes to the tree, the only ones the right island gives way
// to (ADR-0015 rule 1): userSplit, userView to a grid, and userClose and userMove
// when a stack goes with its last tab. The app's and agents' changes do not come
// through here: only the user moves the right island.

func (m *Model) userSplit(key, stackID string, side panes.Side) bool {
	ok := m.SplitTab(key, stackID, side)
	m.win().weighRight = m.win().weighRight || ok
	return ok
}

// userClose closes a tab, which detaches: the session keeps running (§9.12), on
// its own server.
func (m *Model) userClose(key string) {
	w := m.win()
	stacks := len(w.layout().Stacks())
	// Before the detach, which closes the tab at once on its server's word.
	front, held := w.shown() == key, w.held[key]
	if om, name := w.member(key); om != nil && !held {
		om.do(Action{Kind: DoDetach, Session: name})
	}
	w.closeTab(key)
	if held {
		// One closed before its server opened its tabs stays closed then.
		w.drop(key)
	}
	if front {
		// The tab the focus stack shows next may be another server's (ADR-0089 §3).
		w.userMoved()
	}
	w.weighRight = w.weighRight || len(w.layout().Stacks()) < stacks
}

func (m *Model) userMove(key, stackID string, at int) {
	w := m.win()
	stacks := len(w.layout().Stacks())
	m.MoveTab(key, stackID, at)
	w.userMoved()
	w.weighRight = w.weighRight || len(w.layout().Stacks()) < stacks
}

// syncRightIsland hides the right island by itself as ADR-0015 says. It runs as
// the frame starts, before anything takes the island's width, so that the
// terminals change size once, for the user's change and the hiding together
// (§2.2). The floor came earlier: SplitTab and a grid's cells keep to what fits with
// the island as it is, so nothing hides to make room. Here it hides only if that
// brings every terminal to autoCollapseCols, which four columns on a window 2560
// wide never reach.
func (m *Model) syncRightIsland(c *ui.Context, width, height float32) {
	w := m.win()
	if w.autoCollapsed && !m.Panes.RightHidden {
		// The user wants it after all, for this form of the tree.
		w.autoCollapsed, w.keptShape = false, w.layout().Shape()
	}
	if w.keptShape != "" && w.keptShape != w.layout().Shape() {
		w.keptShape = ""
	}
	weigh := w.weighRight
	w.weighRight = false
	if !weigh || !m.Settings.AutoCollapseRight || w.layout() == nil || m.Panes.RightHidden || w.keptShape != "" {
		return
	}
	// Computed, not read from the terminals: they take a frame to follow.
	hidden := m.Panes
	hidden.RightHidden = true
	if m.fewestCols(panes.Rect{W: widget.CenterWidth(c, m.Panes, width), H: height}) < autoCollapseCols &&
		m.fewestCols(panes.Rect{W: widget.CenterWidth(c, hidden, width), H: height}) >= autoCollapseCols {
		m.Panes.RightHidden, w.autoCollapsed = true, true
	}
}

// fewestCols is how many columns the narrowest terminal of the tree has in area,
// a grid's cells each being one; a stack's cards are none.
func (m *Model) fewestCols(area panes.Rect) int {
	w := m.win()
	fewest := 0
	see := func(cols int) {
		if fewest == 0 || cols < fewest {
			fewest = cols
		}
	}
	l := w.layout()
	rects := l.Place(area, w.paneMetrics)
	for _, s := range l.Stacks() {
		r := rects[s.ID]
		switch m.viewOf(s, r) {
		case panes.ViewOverview:
		case panes.ViewGrid:
			for _, cell := range w.paneMetrics.Cells(r, s.Members, s.Active).Cells {
				cols, _ := w.paneMetrics.CellTerm(cell)
				see(cols)
			}
		default:
			cols, _ := w.paneMetrics.Grid(r)
			see(cols)
		}
	}
	return fewest
}

// termHandle is the handle of a stack's terminal, kept as long as the stack.
func (m *Model) termHandle(stackID string) *ui.Handle {
	w := m.win()
	h := w.focus.terms[stackID]
	if h == nil {
		if w.focus.terms == nil {
			w.focus.terms = map[string]*ui.Handle{}
		}
		h = &ui.Handle{}
		w.focus.terms[stackID] = h
	}
	return h
}

// termFocus is the handle of the focus stack's terminal.
func (m *Model) termFocus() *ui.Handle { return m.termHandle(m.FocusStackID()) }

// terminalHasFocus reports whether some stack's terminal has the keyboard: not the
// button or the card a stack shows in its place (standIn), which hold the same
// handle, and do nothing with the Esc this is asked about.
func (m *Model) terminalHasFocus(c *ui.Context) bool {
	w := m.win()
	for id, h := range w.focus.terms {
		if h.FocusWithin(c) && !w.noTerminal(m.activeOf(id)) && w.layout().Stack(id).Shows() != panes.ViewOverview {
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
// It names the member: the left column, built first, can still show another for the
// user, and that one takes the keyboard as ever.
func (m *Model) holdKeyboard(c *ui.Context) {
	w := m.win()
	front := w.shown()
	w.focus.quiet = ""
	if w.keepKeyboard() && (w.focus.session == "" || w.focus.session != front || !w.focus.handle.FocusWithin(c)) {
		w.focus.quiet = front
	}
	w.focus.session, w.focus.handle = "", m.termFocus()
	if (!w.noTerminal(front) || w.ChatOn(front)) && !m.focusOverview() {
		w.focus.session = front
	}
}

// activeOf is the member a stack shows: the shown one for the single stack.
func (m *Model) activeOf(stackID string) string {
	w := m.win()
	if s := w.layout().Stack(stackID); s != nil {
		return s.Active
	}
	return w.shown()
}

// noTerminal reports whether a tab shows what stands for its terminal instead.
func (m *Model) noTerminal(session string) bool {
	return m.ChatOn(session) || m.Ended[session] || m.NoSlot[session]
}

// VisibleSessions are this server's sessions whose terminals show (ADR-0017,
// ADR-0089 §4): a stack's cards show none, and its grid every cell.
func (m *Model) VisibleSessions() []string {
	w := m.win()
	var out []string
	for _, k := range w.visible() {
		if name, ok := w.own(m, k); ok {
			out = append(out, name)
		}
	}
	return out
}

// visible are the members whose terminals show, whichever server's; one still
// held shows none (ADR-0089 §5).
func (w *Center) visible() []string {
	out := w.drawn()
	return slices.DeleteFunc(out, func(k string) bool { return w.held[k] })
}

// drawn are the members whose cells show, terminals or not.
func (w *Center) drawn() []string {
	l := w.layout()
	if l == nil {
		if w.shown() == "" {
			return nil
		}
		return []string{w.shown()}
	}
	var out []string
	rects := l.Place(w.paneArea, w.paneMetrics)
	for _, s := range l.Stacks() {
		r := rects[s.ID]
		switch v := s.Shows(); {
		case s.Doc != "":
			// A doc lies over its members (ADR-0108 §1).
		case v == panes.ViewOverview:
		case v == panes.ViewGrid && len(w.paneMetrics.Cells(r, s.Members, s.Active).Cells) >= 2:
			for _, cell := range w.paneMetrics.Cells(r, s.Members, s.Active).Cells {
				out = append(out, cell.Member)
			}
		default:
			out = append(out, s.Active)
		}
	}
	return out
}

func (m *Model) StackIDOf(session string) string {
	w := m.win()
	if s := w.layout().StackOf(w.key(m, session)); s != nil {
		return s.ID
	}
	return ""
}

func (m *Model) GridOf(session string) (cols, rows int, ok bool) {
	w := m.win()
	if w.paneArea.W <= 0 || w.paneArea.H <= 0 {
		return 0, 0, false
	}
	r := w.paneArea
	if l := w.layout(); l != nil {
		k := w.key(m, session)
		s := l.StackOf(k)
		// A newly created session will enter the focused stack.
		if s == nil {
			s = l.FocusStack()
		}
		if s == nil {
			return 0, 0, false
		}
		r = l.Place(w.paneArea, w.paneMetrics)[s.ID]
		if m.viewOf(s, r) == panes.ViewGrid {
			// A session joining the grid changes it, and one past what fits
			// takes the size of the last place when it comes to show.
			members := s.Members
			if !slices.Contains(members, k) {
				members = append(slices.Clone(members), k)
			}
			cells := w.paneMetrics.Cells(r, members, k).Cells
			if i := slices.IndexFunc(cells, func(c panes.Cell) bool { return c.Member == k }); i >= 0 {
				cols, rows = w.paneMetrics.CellTerm(cells[i])
				return cols, rows, cols > 0 && rows > 0
			}
		}
	}
	cols, rows = w.paneMetrics.Grid(r)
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
	scale := m.win().scale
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
	if key != m.win().paneFont {
		m.win().paneFont = key
		f := ui.Font{Family: font.Family, Size: font.Size, Weight: font.Weight}
		fm := f.Metrics()
		var adv float32
		const asciiPrintable = " !\"#$%&'()*+,-./0123456789:;<=>?@ABCDEFGHIJKLMNOPQRSTUVWXYZ[\\]^_`abcdefghijklmnopqrstuvwxyz{|}~"
		for _, g := range ui.Shape(asciiPrintable, f) {
			adv = max(adv, g.Advance)
		}
		m.win().paneMetrics.CellW = max(int(math.Ceil(float64(adv*scale-0.05))), 1)
		m.win().paneMetrics.CellH = max(int(math.Ceil(float64((fm.Ascent+fm.Descent+fm.LineGap)*font.LineHeight*scale-0.05))), 1)
	}
	m.win().paneMetrics.Scale = scale
	m.win().paneMetrics.PadX = int(math.Round(float64(t.Layout.TerminalPadding.X * scale)))
	m.win().paneMetrics.PadY = int(math.Round(float64(t.Layout.TerminalPadding.Y * scale)))
	m.win().paneMetrics.Bar, m.win().paneMetrics.Gap = t.Height.TabBar, t.Layout.Gap
	m.win().paneMetrics.Frame = 1 // theme.Elevation.Apply's border
	m.win().paneMetrics.CellBar, m.win().paneMetrics.Line = t.Height.Compact, 1
	w, h := c.Size()
	h -= t.Layout.TitleBar + t.Layout.StatusBar
	m.syncRightIsland(c, w, h)
	m.win().paneArea = panes.Rect{W: widget.CenterWidth(c, m.Panes, w), H: h}
}
