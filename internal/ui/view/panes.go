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
// A single remaining stack goes back to the legacy representation.
func (m *Model) syncTabs() {
	if m.Layout == nil {
		return
	}
	m.Mounted = m.Layout.Members()
	m.Shown = ""
	if s := m.Layout.FocusStack(); s != nil {
		m.Shown = s.Active
	}
	if m.Layout.Root == nil || m.Layout.Single() {
		m.Layout = nil
	}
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

func (m *Model) TileStack(stackID string) bool {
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
	if !l.CanTile(stackID, m.paneArea, m.paneMetrics) || !l.Tile(stackID) {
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

// CanTileStack reports whether TileStack would spread the stack, by the same
// rules, with nothing changed.
func (m *Model) CanTileStack(stackID string) bool {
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
	return l.CanTile(stackID, m.paneArea, m.paneMetrics)
}

// SplitShown splits the focus stack's shown member off to side of its stack,
// and TileFocusStack spreads that stack: what the user's keys and menus do.
func (m *Model) SplitShown(side panes.Side) bool {
	return m.userSplit(m.Shown, m.FocusStackID(), side)
}

func (m *Model) TileFocusStack() bool { return m.userTile(m.FocusStackID()) }

// autoCollapseCols is how many columns the right island gives way to, with
// AutoCollapseRight on (ADR-0015): a terminal's usual width, which agents' TUIs
// are comfortable at.
const autoCollapseCols = 80

// The user's own changes to the tree, the only ones the right island gives way
// to (ADR-0015 rule 1): userSplit and userTile as the others, userClose and
// userMove when a stack goes with its last tab. The app's and agents' changes do
// not come through here: only the user moves the right island.

func (m *Model) userSplit(name, stackID string, side panes.Side) bool {
	ok := m.SplitTab(name, stackID, side)
	m.weighRight = m.weighRight || ok
	return ok
}

func (m *Model) userTile(stackID string) bool {
	ok := m.TileStack(stackID)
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
// (§2.2). The floor came earlier: SplitTab and TileStack refuse what does not fit
// with the island as it is, so nothing hides to make room. Here it hides only if
// that brings every stack to autoCollapseCols, which four columns on a window
// 2560 wide never reach.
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

// fewestCols is how many columns the narrowest stack of the tree has in area.
func (m *Model) fewestCols(area panes.Rect) int {
	fewest := 0
	for _, r := range m.Layout.Place(area, m.paneMetrics) {
		if cols, _ := m.paneMetrics.Grid(r); fewest == 0 || cols < fewest {
			fewest = cols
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
// button a stack shows in its place (standIn), which holds the same handle, and
// does nothing with the Esc this is asked about.
func (m *Model) terminalHasFocus(c *ui.Context) bool {
	for id, h := range m.focus.terms {
		if h.FocusWithin(c) && !m.noTerminal(m.activeOf(id)) {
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
	if !m.noTerminal(m.Shown) {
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
func (m *Model) noTerminal(session string) bool { return m.Ended[session] || m.NoSlot[session] }

func (m *Model) VisibleSessions() []string {
	if m.Layout != nil {
		return m.Layout.Visible()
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
	w, h := c.Size()
	h -= t.Layout.TitleBar + t.Layout.StatusBar
	m.syncRightIsland(c, w, h)
	m.paneArea = panes.Rect{W: widget.CenterWidth(c, m.Panes, w), H: h}
}
