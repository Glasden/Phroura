package panes

import (
	"slices"
	"strings"
	"testing"
)

// gridMetrics are a terminal's at 13 px, with ADR-0015's table in mind: 220×59 is a
// stack filling the window, 107×59 the right half.
var gridMetrics = Metrics{CellW: 8, CellH: 22, PadX: 8, PadY: 4, Scale: 1, Bar: 40, Frame: 1, Gap: 8, CellBar: 24, Line: 1}

// rectFor is a stack with a tab-mode terminal of cols×rows.
func rectFor(m Metrics, cols, rows int) Rect {
	return Rect{
		W: float32(cols*m.CellW+2*m.PadX)/m.Scale + 2*m.Frame,
		H: float32(rows*m.CellH+2*m.PadY)/m.Scale + m.Bar + 2*m.Frame,
	}
}

func names(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = string(rune('a' + i))
	}
	return out
}

func TestGridShapes(t *testing.T) {
	for _, tc := range []struct {
		name       string
		cols, rows int // the stack's
		members    int
		wantCols   int
		wantRows   int
		wantShown  int
	}{
		{"two across a whole window", 220, 59, 2, 2, 1, 2},
		{"two down a right half", 107, 59, 2, 1, 2, 2},
		{"three across a whole window", 220, 59, 3, 2, 2, 3},
		{"four across a whole window", 220, 59, 4, 2, 2, 4},
		{"four, not three and one, however good the three", 180, 40, 4, 2, 2, 4},
		{"six across a whole window", 220, 59, 6, 3, 2, 6},
		{"three down a right half", 107, 59, 3, 1, 3, 3},
		{"four in a right half", 107, 59, 4, 2, 2, 4},
		{"two in a wide short stack", 220, 30, 2, 2, 1, 2},
		{"as many as fit in a right half", 107, 59, 20, 2, 3, 6},
		{"two in the least stack that holds them", 98, 18, 2, 2, 1, 2},
		{"a title line less than that", 98, 17, 2, 1, 1, 1},
		{"no room for two", 60, 20, 2, 1, 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := gridMetrics
			g := m.Cells(rectFor(m, tc.cols, tc.rows), names(tc.members), "a")
			if g.Cols != tc.wantCols || g.Rows != tc.wantRows || len(g.Cells) != tc.wantShown {
				t.Fatalf("%d×%d with %d cells, want %d×%d with %d", g.Cols, g.Rows, len(g.Cells), tc.wantCols, tc.wantRows, tc.wantShown)
			}
			if len(g.Cells) < 2 {
				return
			}
			for _, c := range g.Cells {
				if cols, rows := m.CellTerm(c); cols < MinCols || rows < MinRows {
					t.Errorf("%s is %d×%d, under the least size", c.Member, cols, rows)
				}
			}
		})
	}
}

// What is on a row fills it, the last row too, and nothing overlaps or leaves the
// body; the lines lie where the cells leave room.
func TestGridFillsTheBody(t *testing.T) {
	m := gridMetrics
	r := rectFor(m, 220, 59)
	w, h := m.bodyOf(r)
	g := m.Cells(r, names(5), "a")
	if g.Cols != 3 || g.Rows != 2 {
		t.Fatalf("%d×%d", g.Cols, g.Rows)
	}
	var rowW [2]float32
	for i, c := range g.Cells {
		row := i / g.Cols
		rowW[row] += c.Rect.W
		if c.Rect.X < 0 || c.Rect.Y < 0 || c.Rect.X+c.Rect.W > w+.01 || c.Rect.Y+c.Rect.H > h+.01 {
			t.Errorf("%s leaves the body: %+v", c.Member, c.Rect)
		}
	}
	if got := rowW[0] + 2*m.Line; got < w-.01 || got > w+.01 {
		t.Errorf("first row is %v wide of %v", got, w)
	}
	if got := rowW[1] + m.Line; got < w-.01 || got > w+.01 {
		t.Errorf("last row is %v wide of %v", got, w)
	}
	if last := g.Cells[4].Rect; last.W <= g.Cells[0].Rect.W {
		t.Errorf("a last row not full does not share its width: %v against %v", last.W, g.Cells[0].Rect.W)
	}
	if len(g.Lines) != 1+2+1 {
		t.Errorf("%d lines", len(g.Lines))
	}
}

// The active member always shows, taking the last place that fits; the tab order
// is left as it is, so dragging a tab decides who else shows.
func TestGridKeepsTheActiveInSight(t *testing.T) {
	m := gridMetrics
	r := rectFor(m, 107, 59)
	members := names(8)
	before := slices.Clone(members)
	shown := func(g CellGrid) string {
		var out []string
		for _, c := range g.Cells {
			out = append(out, c.Member)
		}
		return strings.Join(out, "")
	}
	if got := shown(m.Cells(r, members, "c")); got != "abcdef" {
		t.Errorf("an active member already there: %s", got)
	}
	if got := shown(m.Cells(r, members, "h")); got != "abcdeh" {
		t.Errorf("an active member past the last: %s", got)
	}
	if !slices.Equal(members, before) {
		t.Errorf("the members moved: %v", members)
	}
	if got := shown(m.Cells(rectFor(m, 60, 20), members, "h")); got != "h" {
		t.Errorf("no room for two: %s", got)
	}
	if got := shown(m.Cells(rectFor(m, 60, 20), members, "")); got != "a" {
		t.Errorf("no active member: %s", got)
	}
}

// No metrics yet, and no area: the active member alone, nothing to divide by.
func TestGridWithNoMetrics(t *testing.T) {
	var none Metrics
	if g := none.Cells(Rect{W: 1000, H: 1000}, names(2), "b"); len(g.Cells) != 1 || g.Cells[0].Member != "b" {
		t.Errorf("no metrics: %+v", g)
	}
	if none.GridFits(Rect{W: 1000, H: 1000}) {
		t.Error("no metrics fit")
	}
	if cols, rows := none.CellTerm(Cell{}); cols != 0 || rows != 0 {
		t.Errorf("no metrics: %d×%d", cols, rows)
	}
	if g := gridMetrics.Cells(Rect{}, names(2), "a"); len(g.Cells) != 1 {
		t.Errorf("no area: %+v", g)
	}
}

func TestGridFits(t *testing.T) {
	m := gridMetrics
	if !m.GridFits(rectFor(m, 107, 59)) {
		t.Error("a right half")
	}
	if m.GridFits(rectFor(m, MinCols, MinRows)) {
		t.Error("a stack of the least size")
	}
}

// Shape tells a stack's view, for what waits for the user to change the panes.
func TestShapeTellsTheView(t *testing.T) {
	l := New([]string{"a", "b", "c"}, "a")
	l.Split("c", "s1", Right)
	plain := l.Shape()
	l.SetView("s1", ViewGrid)
	grid := l.Shape()
	if grid == plain || !strings.HasPrefix(grid, plain) {
		t.Errorf("shape %q from %q", grid, plain)
	}
	l.SetView("s1", ViewTabs)
	if l.Shape() != plain {
		t.Errorf("back: %q", l.Shape())
	}
}
