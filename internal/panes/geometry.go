package panes

import "math"

type Rect struct{ X, Y, W, H float32 }

// Metrics are what a stack's rectangle needs to tell its grid: the terminal's
// cell and padding in device pixels, the device pixels to a DIP, and in DIPs
// the tab bar's height, the island's border on each side, and the gap between
// stacks; for a stack's grid (ADR-0017), a cell's title line and the hairline
// between cells.
type Metrics struct {
	CellW, CellH int
	PadX, PadY   int
	Scale        float32
	Bar          float32
	Frame        float32
	Gap          float32
	CellBar      float32
	Line         float32
}

func (m Metrics) valid() bool {
	return m.CellW > 0 && m.CellH > 0 && m.Scale > 0 && !math.IsInf(float64(m.Scale), 0)
}

// Grid mirrors terminal.view.layout: round the body to device pixels before
// subtracting pixel padding and dividing by the pixel cell size.
func (m Metrics) Grid(r Rect) (cols, rows int) {
	if !m.valid() {
		return 0, 0
	}
	w := int(math.Round(float64((r.W-2*m.Frame)*m.Scale))) - 2*m.PadX
	h := int(math.Round(float64((r.H-m.Bar-2*m.Frame)*m.Scale))) - 2*m.PadY
	return max(w/m.CellW, 1), max(h/m.CellH, 1)
}

func (m Metrics) Min() (w, h float32) {
	if !m.valid() {
		return 0, 0
	}
	return float32(MinCols*m.CellW+2*m.PadX)/m.Scale + 2*m.Frame,
		float32(MinRows*m.CellH+2*m.PadY)/m.Scale + m.Bar + 2*m.Frame
}

type Splitter struct {
	Key    string
	Dir    Dir
	Rect   Rect
	Lo, Hi float32
	node   *Node
	span   float32
}

func (s Splitter) Ratio() float32 {
	if s.node == nil {
		return 0
	}
	return s.node.Ratio
}

// Set moves the gap within its range. A gap with no range has no room to move:
// the ratio stays what it was, for the window to grow back to.
func (s Splitter) Set(ratio float32) {
	if s.node != nil && s.Lo < s.Hi && !math.IsNaN(float64(ratio)) {
		s.node.Ratio = max(s.Lo, min(ratio, s.Hi))
	}
}

func (s Splitter) Span() float32 { return s.span }

func (l *Layout) Place(area Rect, m Metrics) map[string]Rect {
	if l == nil || l.Root == nil {
		return nil
	}
	out := map[string]Rect{}
	l.geometry(area, m, func(s *Stack, r Rect) { out[s.ID] = r }, nil)
	return out
}

func (l *Layout) Fits(area Rect, m Metrics) bool {
	if l == nil || l.Root == nil || !m.valid() {
		return false
	}
	for _, r := range l.Place(area, m) {
		cols, rows := m.Grid(r)
		if cols < MinCols || rows < MinRows {
			return false
		}
	}
	return true
}

func (l *Layout) CanSplit(name, stackID string, side Side, area Rect, m Metrics) bool {
	copy := l.Clone()
	_, ok := copy.Split(name, stackID, side)
	return ok && copy.Fits(area, m)
}

// CanSplitDoc is CanSplit for a doc (ADR-0108).
func (l *Layout) CanSplitDoc(doc, stackID string, side Side, area Rect, m Metrics) bool {
	copy := l.Clone()
	_, ok := copy.SplitDoc(doc, stackID, side)
	return ok && copy.Fits(area, m)
}

func (l *Layout) Splitters(area Rect, m Metrics) []Splitter {
	var out []Splitter
	l.geometry(area, m, nil, func(s Splitter) { out = append(out, s) })
	return out
}

// geometry shares the same clamped allocation for placement and splitter hit boxes.
// Stored ratios stay intact so a larger window restores the user's proportions.
func (l *Layout) geometry(area Rect, m Metrics, leaf func(*Stack, Rect), split func(Splitter)) {
	if l == nil {
		return
	}
	minimum := map[*Node]Rect{}
	var measure func(*Node) Rect
	measure = func(n *Node) Rect {
		if n == nil {
			return Rect{}
		}
		var r Rect
		if n.Stack != nil {
			r.W, r.H = m.Min()
		} else {
			a, b := measure(n.A), measure(n.B)
			if n.Dir == Row {
				r.W, r.H = a.W+b.W+m.Gap, max(a.H, b.H)
			} else {
				r.W, r.H = max(a.W, b.W), a.H+b.H+m.Gap
			}
		}
		minimum[n] = r
		return r
	}
	measure(l.Root)
	var place func(*Node, Rect)
	place = func(n *Node, r Rect) {
		if n == nil {
			return
		}
		if n.Stack != nil {
			if leaf != nil {
				leaf(n.Stack, r)
			}
			return
		}
		length, minA, minB := r.W, minimum[n.A].W, minimum[n.B].W
		if n.Dir == Col {
			length, minA, minB = r.H, minimum[n.A].H, minimum[n.B].H
		}
		avail := max(length-m.Gap, 0)
		a := n.Ratio * avail
		lo, hi := n.Ratio, n.Ratio
		switch {
		case avail <= 0:
		case minA+minB <= avail:
			a = max(minA, min(a, avail-minB))
			// Rounding must not turn an exact fit into an empty range past itself.
			lo, hi = minA/avail, max(minA/avail, 1-minB/avail)
		default:
			// Short of the least sizes, whatever the ratio: each side gets its
			// share of what there is by those, so that nothing jumps as the
			// window gets here, and every stack below stays in sight.
			a = avail * minA / (minA + minB)
			lo, hi = a/avail, a/avail
		}
		ra, rb, gap := r, r, r
		if n.Dir == Col {
			ra.H, rb.Y, rb.H = a, r.Y+a+m.Gap, avail-a
			gap.Y, gap.H = r.Y+a, m.Gap
		} else {
			ra.W, rb.X, rb.W = a, r.X+a+m.Gap, avail-a
			gap.X, gap.W = r.X+a, m.Gap
		}
		if split != nil {
			split(Splitter{Key: "split-" + edgeStack(n.A, false) + "-" + edgeStack(n.B, false), Dir: n.Dir, Rect: gap, Lo: lo, Hi: hi, node: n, span: avail})
		}
		place(n.A, ra)
		place(n.B, rb)
	}
	place(l.Root, area)
}
