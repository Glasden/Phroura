package view

import (
	"strconv"

	"github.com/egoist/mygo/ui"

	"phroura/internal/panes"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

// viewChoices are the views the switch on a stack's bar offers, in its order.
var viewChoices = []panes.View{panes.ViewTabs, panes.ViewOverview, panes.ViewGrid}

// canSwitchView says whether a stack's members can be shown another way: one member
// has nothing to lay out, and without tmux nothing splits (ADR-0017).
func (m *Model) canSwitchView(members []string) bool {
	return len(members) >= 2 && !m.win().anyPlain(m, members)
}

// focusMembers are the focus stack's members, the window's one's too.
func (m *Model) focusMembers() []string {
	w := m.win()
	if s := w.layout().FocusStack(); s != nil {
		return s.Members
	}
	return w.mounted()
}

// viewSwitch is the control at the end of a stack's bar choosing how it shows its
// members. It waits for the stacks to be built: the first change of the window's
// one stack makes a tree.
func viewSwitch(c *ui.Context, t *theme.Tokens, m *Model, s stackPane, row ui.Element) {
	tx := locales.In(c.Locale())
	segs := make([]widget.IconSegment, len(viewChoices))
	now := ui.Local(row, "view", func() int { return 0 })
	*now = 0
	for i, v := range viewChoices {
		switch v {
		case panes.ViewOverview:
			segs[i] = widget.IconSegment{Icon: icons.LayoutGrid, Label: tx.PaneViewOverview()}
		case panes.ViewGrid:
			segs[i] = widget.IconSegment{Icon: icons.Columns2, Label: tx.PaneViewGrid()}
			if !m.win().paneMetrics.GridFits(s.rect) {
				segs[i].Why = tx.PaneGridNoRoom(panes.MinCols, panes.MinRows)
			}
		default:
			segs[i] = widget.IconSegment{Icon: icons.PanelTop, Label: tx.PaneViewTabs()}
		}
		if v == s.chosen {
			*now = i
		}
	}
	track := widget.IconSegmented(c, now, segs).Label(tx.PaneView()).Margin(0, 0, 0, theme.Space(1.5))
	if track.Changed() {
		v := viewChoices[*now]
		m.afterStacks(func() {
			m.userView(s.id, v)
			m.FocusStack(s.id)
		})
	}
}

// cardGrid is where a stack's cards lie in its body.
type cardGrid struct {
	cols int
	// w is a card's width, and x and y where the first lies.
	w, x, y float32
	// height is what the cards take with their inset: past the body's, it scrolls.
	height float32
}

// layoutCards lays n cards out in a body of w×h: as many columns as cards of the
// least width fit, and no more than there are cards, each as wide as that leaves up
// to the most, all together in the middle of the body. It is worked out from the
// stack's rectangle, not read back from the frame before, so that a window opening
// on it does not show them moving.
func layoutCards(sc theme.SessionCard, w, h float32, n int) cardGrid {
	room := max(w-2*sc.Inset, 0)
	cols := max(min(int((room+sc.Gap)/(sc.MinWidth+sc.Gap)), n), 1)
	width := min((room-float32(cols-1)*sc.Gap)/float32(cols), sc.MaxWidth)
	rows := (n + cols - 1) / cols
	used := float32(rows)*sc.Height + float32(max(rows-1, 0))*sc.Gap
	g := cardGrid{cols: cols, w: width, height: used + 2*sc.Inset}
	g.x = max((w-float32(cols)*width-float32(cols-1)*sc.Gap)/2, 0)
	g.y = max((h-used)/2, sc.Inset)
	g.height = max(g.y+used+sc.Inset, h)
	return g
}

// at is where card i lies.
func (g cardGrid) at(sc theme.SessionCard, i int) (x, y float32) {
	return g.x + float32(i%g.cols)*(g.w+sc.Gap), g.y + float32(i/g.cols)*(sc.Height+sc.Gap)
}

// stackOverview builds a stack's body as its cards (ADR-0017): the terminals stay
// attached and are not built, as a hidden member's are not. A card clicked goes back
// to the tabs, showing it. The selected member's card holds the handle of the stack's
// terminal, so the keyboard comes to it as it would to the terminal (standIn).
func stackOverview(c *ui.Context, t *theme.Tokens, m *Model, s stackPane) {
	sc := t.SessionCard
	frame := m.win().paneMetrics.Frame
	bw, bh := s.rect.W-2*frame, s.rect.H-2*frame-t.Height.TabBar
	g := layoutCards(sc, bw, bh, len(s.members))
	w := m.win()
	ui.Scroll(c.Key("overview")).Grow(1).Shrink(1).MinHeight(0).Children(func() {
		ui.Box(c).Height(g.height).Shrink(0).Children(func() {
			for i, key := range s.members {
				st := w.session(key)
				om, name := w.member(key)
				ended, noSlot := om != nil && om.Ended[name], om != nil && om.NoSlot[name]
				x, y := g.at(sc, i)
				ui.Box(c.Key("card-"+key)).Absolute().Left(x).Top(y).Size(g.w, sc.Height).Children(func() {
					card := widget.SessionCard(c, st, widget.SessionCardOptions{
						Selected: key == s.active, Ended: ended, NoSlot: noSlot, Server: w.serverLabel(key),
					}).Fill()
					if key == s.active {
						card.Bind(m.termHandle(s.id))
					}
					if card.Clicked() {
						m.later(func() { m.expandMember(s.id, key) })
					}
				})
			}
		})
	})
	if w.allOffline(m, s.members) {
		offline(c, t, t.Height.TabBar)
	}
}

// stackGrid builds a stack's body as a cell for each member that fits (ADR-0017),
// flat in one parent and keyed, so that a terminal keeps its element as the others
// come and go and only changes size. The lines come after the cells, over them.
func stackGrid(c *ui.Context, t *theme.Tokens, m *Model, s stackPane) {
	w := m.win()
	g := w.paneMetrics.Cells(s.rect, s.members, s.active)
	ui.Box(c.Key("grid")).Grow(1).Shrink(1).MinHeight(0).Children(func() {
		for _, cell := range g.Cells {
			gridCell(c, t, m, s, cell)
		}
		for i, l := range g.Lines {
			ui.Box(c.Key("grid-line-"+strconv.Itoa(i))).Absolute().Left(l.X).Top(l.Y).Size(l.W, l.H).
				Background(t.Color.Hairline).PassThrough()
		}
	})
	if w.allOffline(m, s.members) {
		offline(c, t, t.Height.TabBar)
	}
}

// gridCell is a member's cell: a title line, which only takes clicks, over its
// terminal or what stands for it. A click on the line selects the cell and sends
// the keyboard into it. A click in the terminal has the keyboard there already: the
// selection and the focus stack follow it, and nothing moves it again.
func gridCell(c *ui.Context, t *theme.Tokens, m *Model, s stackPane, cell panes.Cell) {
	key, r := cell.Member, cell.Rect
	selected := key == s.active
	root := ui.Column(c.Key("cell-" + key)).Absolute().Left(r.X).Top(r.Y).Width(r.W).Height(r.H).Clip()
	had := ui.Local(root, "hadFocus", func() bool { return false })
	within := root.FocusWithin()
	if within && !*had && !(selected && s.focus) {
		m.win().paneOps = append(m.win().paneOps, func() {
			m.ActivateTab(s.id, key)
			m.win().focus.stack = s.id
		})
	}
	*had = within
	root.Children(func() {
		w := m.win()
		om, name := w.member(key)
		bar := widget.SessionCellBar(c, w.session(key), widget.SessionCellOptions{
			Selected: selected, Inactive: !s.focus, Ended: om != nil && om.Ended[name], NoSlot: om != nil && om.NoSlot[name],
			Server: w.serverLabel(key),
		})
		if bar.Clicked() {
			m.later(func() { m.ActivateTab(s.id, key) })
		}
		memberView(c, t, m, s, key, t.Height.Compact, selected)
	})
}
