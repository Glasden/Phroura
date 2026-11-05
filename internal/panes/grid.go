package panes

import (
	"math"
	"slices"
)

// Cell is where a member lies in a stack's grid, in DIPs from the top left of the
// stack's body, what its island's border and its tab bar leave.
type Cell struct {
	Member string
	Rect   Rect
}

// CellGrid is a stack's grid in its rectangle (ADR-0017). It is worked out, not
// stored: the rectangle and the terminal's cell size decide it.
type CellGrid struct {
	Cols, Rows int
	// Cells are the members that fit, in rows from the top.
	Cells []Cell
	// Lines are the hairlines between the cells.
	Lines []Rect
}

// bodyOf is the room a stack's members share.
func (m Metrics) bodyOf(r Rect) (w, h float32) {
	return r.W - 2*m.Frame, r.H - m.Bar - 2*m.Frame
}

// terminalIn is the size in device pixels of a cell's terminal, with what its title
// line and padding take from a cell of w×h DIPs.
func (m Metrics) terminalIn(w, h float32) (pw, ph int) {
	return int(math.Round(float64(w*m.Scale))) - 2*m.PadX, int(math.Round(float64((h-m.CellBar)*m.Scale))) - 2*m.PadY
}

// CellTerm is a cell's terminal grid, as Grid is a stack's.
func (m Metrics) CellTerm(c Cell) (cols, rows int) {
	if !m.valid() {
		return 0, 0
	}
	pw, ph := m.terminalIn(c.Rect.W, c.Rect.H)
	return max(pw/m.CellW, 1), max(ph/m.CellH, 1)
}

// cellSize is a cell's size in a grid cols×rows in a body of w×h.
func (m Metrics) cellSize(w, h float32, cols, rows int) (cw, ch float32) {
	return (w - float32(cols-1)*m.Line) / float32(cols), (h - float32(rows-1)*m.Line) / float32(rows)
}

// gridShape picks the columns for n cells in a body of w×h: of the forms whose
// every cell keeps the least size, the one whose farthest terminal is nearest in
// shape to 80×24, more columns first where two are as near. It says false when none
// fits.
func (m Metrics) gridShape(w, h float32, n int) (cols, rows int, ok bool) {
	if !m.valid() || n <= 0 {
		return 0, 0, false
	}
	target := math.Log(float64(80*m.CellW) / float64(24*m.CellH))
	best := math.Inf(1)
	for c := n; c >= 1; c-- {
		r := (n + c - 1) / c
		cw, ch := m.cellSize(w, h, c, r)
		pw, ph := m.terminalIn(cw, ch)
		if pw/m.CellW < MinCols || ph/m.CellH < MinRows {
			continue
		}
		d := math.Abs(math.Log(float64(pw)/float64(ph)) - target)
		// A last row not full has wider cells, and every cell counts: three and one
		// is no form for four, however good the three.
		if last := n - (r-1)*c; last < c {
			lw, _ := m.cellSize(w, h, last, r)
			wide, _ := m.terminalIn(lw, ch)
			d = max(d, math.Abs(math.Log(float64(wide)/float64(ph))-target))
		}
		// Within a rounding error is as near: more columns came first.
		if d < best-1e-9 {
			best, cols, rows, ok = d, c, r, true
		}
	}
	return cols, rows, ok
}

// GridFits says that a stack in r has room for a grid at all: for two cells.
func (m Metrics) GridFits(r Rect) bool {
	w, h := m.bodyOf(r)
	_, _, ok := m.gridShape(w, h, 2)
	return ok
}

// Cells lays members out in r. As many as keep the least size show, the first of
// them; the others stay on the tab bar only, so that no window is too small and no
// member refused. The active member always shows, in the place of the last that
// would. A last row not full shares the width among its cells. With no room for
// two, or no metrics yet, the one cell is the active member's.
func (m Metrics) Cells(r Rect, members []string, active string) CellGrid {
	w, h := m.bodyOf(r)
	n := len(members)
	cols, rows, ok := 0, 0, false
	for ; n > 1; n-- {
		if cols, rows, ok = m.gridShape(w, h, n); ok {
			break
		}
	}
	if !ok {
		only := Cell{Member: active, Rect: Rect{W: w, H: h}}
		if active == "" && len(members) > 0 {
			only.Member = members[0]
		}
		return CellGrid{Cols: 1, Rows: 1, Cells: []Cell{only}}
	}
	shown := slices.Clone(members[:n])
	if slices.Contains(members, active) && !slices.Contains(shown, active) {
		shown[n-1] = active
	}
	g := CellGrid{Cols: cols, Rows: rows, Cells: make([]Cell, 0, n)}
	_, ch := m.cellSize(w, h, cols, rows)
	for row := range rows {
		first := row * cols
		in := min(cols, n-first)
		cw, _ := m.cellSize(w, h, in, rows)
		y := float32(row) * (ch + m.Line)
		if row > 0 {
			g.Lines = append(g.Lines, Rect{Y: y - m.Line, W: w, H: m.Line})
		}
		for col := range in {
			x := float32(col) * (cw + m.Line)
			if col > 0 {
				g.Lines = append(g.Lines, Rect{X: x - m.Line, Y: y, W: m.Line, H: ch})
			}
			g.Cells = append(g.Cells, Cell{Member: shown[first+col], Rect: Rect{X: x, Y: y, W: cw, H: ch}})
		}
	}
	return g
}
