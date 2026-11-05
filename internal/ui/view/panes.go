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
		l = panes.New(m.Mounted, m.Shown)
		if stackID == "" {
			stackID = l.Focus
		}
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
		l = panes.New(m.Mounted, m.Shown)
		if stackID == "" {
			stackID = l.Focus
		}
	}
	if !l.CanTile(stackID, m.paneArea, m.paneMetrics) || !l.Tile(stackID) {
		return false
	}
	m.Layout = l
	m.syncTabs()
	return true
}

func (m *Model) RenameTab(old, name string) {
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
	m.paneArea = panes.Rect{W: widget.CenterWidth(c, m.Panes, w), H: h - t.Layout.TitleBar - t.Layout.StatusBar}
}
