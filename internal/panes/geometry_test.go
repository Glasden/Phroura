package panes

import (
	"math"
	"testing"
)

var metrics = Metrics{CellW: 8, CellH: 19, PadX: 16, PadY: 12, Scale: 1, Bar: 40, Gap: 8}

func near(t *testing.T, got, want float32) {
	t.Helper()
	if math.Abs(float64(got-want)) > .0001 {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestGridAndMin(t *testing.T) {
	for _, tc := range []struct {
		name       string
		m          Metrics
		r          Rect
		cols, rows int
	}{
		{"minimum", metrics, Rect{W: 416, H: 368}, 48, 16},
		{"below pixel midpoint", metrics, Rect{W: 415.49, H: 367.49}, 47, 15},
		{"at pixel midpoint", metrics, Rect{W: 415.5, H: 367.5}, 48, 16},
		{"small box", metrics, Rect{}, 1, 1},
		{"fractional scale", Metrics{CellW: 10, CellH: 24, PadX: 20, PadY: 15, Scale: 1.25, Bar: 40}, Rect{W: 416, H: 371.2}, 48, 16},
		{"zero metrics", Metrics{}, Rect{W: 100, H: 100}, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cols, rows := tc.m.Grid(tc.r)
			requireEqual(t, [2]int{cols, rows}, [2]int{tc.cols, tc.rows})
		})
	}
	for _, m := range []Metrics{metrics, {CellW: 10, CellH: 24, PadX: 20, PadY: 15, Scale: 1.25, Bar: 40}} {
		w, h := m.Min()
		cols, rows := m.Grid(Rect{W: w, H: h})
		requireEqual(t, [2]int{cols, rows}, [2]int{MinCols, MinRows})
	}
	w, h := (Metrics{}).Min()
	if w != 0 || h != 0 {
		t.Fatal("invalid metrics have a minimum")
	}
}

func TestPlaceClampAndRestore(t *testing.T) {
	l := &Layout{Root: branch(Row, .1, leaf("s1", "a"), leaf("s2", "b")), Focus: "s1"}
	before := l.Clone()
	small := l.Place(Rect{X: 20, Y: 30, W: 1000, H: 500}, metrics)
	requireEqual(t, small["s1"], Rect{20, 30, 416, 500})
	requireEqual(t, small["s2"], Rect{444, 30, 576, 500})
	large := l.Place(Rect{W: 5000, H: 500}, metrics)
	near(t, large["s1"].W, 499.2)
	if !Equal(l, before) {
		t.Fatal("placing clamped stored ratio")
	}
	undersized := l.Place(Rect{W: 600, H: 500}, metrics)
	near(t, undersized["s1"].W, 296)
	if l.Fits(Rect{W: 600, H: 500}, metrics) || !l.Fits(Rect{W: 840, H: 368}, metrics) || l.Fits(Rect{W: 840, H: 367}, metrics) {
		t.Fatal("minimum fit check")
	}
	l.Root.Dir = Col
	placed := l.Place(Rect{X: 2, Y: 3, W: 500, H: 1000}, metrics)
	requireEqual(t, placed["s1"], Rect{2, 3, 500, 368})
	requireEqual(t, placed["s2"], Rect{2, 379, 500, 624})
	if !l.Fits(Rect{W: 416, H: 744}, metrics) {
		t.Fatal("vertical minimum fit check")
	}
}

func TestPlaceSubtreeMinimum(t *testing.T) {
	l := &Layout{Root: branch(Row, .9,
		branch(Col, .1, leaf("s1", "a"), leaf("s2", "b")),
		branch(Row, .9, leaf("s3", "c"), leaf("s4", "d")))}
	area := Rect{W: 1264, H: 744}
	placed := l.Place(area, metrics)
	for _, id := range []string{"s1", "s2", "s3", "s4"} {
		near(t, placed[id].W, 416)
	}
	near(t, placed["s1"].H, 368)
	near(t, placed["s2"].H, 368)
	near(t, placed["s3"].H, 744)
	if !l.Fits(area, metrics) {
		t.Fatal("nested minimum does not fit")
	}
	for _, width := range []float32{0, 4, 800} {
		if l.Fits(Rect{W: width, H: 744}, metrics) {
			t.Fatalf("undersized layout fits width %v", width)
		}
	}
}

func TestSplitters(t *testing.T) {
	l := fixture()
	area := Rect{X: 2, Y: 3, W: 1200, H: 1000}
	splitters := l.Splitters(area, metrics)
	requireEqual(t, len(splitters), 2)
	s := splitters[0]
	requireEqual(t, s.Key, "split-s1-s2")
	requireEqual(t, s.Dir, Row)
	near(t, s.Span(), 1192)
	near(t, s.Ratio(), .4)
	near(t, s.Lo, 416./1192)
	near(t, s.Hi, 1-416./1192)
	placed := l.Place(area, metrics)
	requireEqual(t, s.Rect, Rect{X: placed["s1"].X + placed["s1"].W, Y: 3, W: 8, H: 1000})
	s.Set(-1)
	near(t, s.Ratio(), s.Lo)
	s.Set(2)
	near(t, s.Ratio(), s.Hi)
	s.Set(.5)
	near(t, l.Root.Ratio, .5)
	s.Set(float32(math.NaN()))
	near(t, l.Root.Ratio, .5)
	v := splitters[1]
	requireEqual(t, v.Key, "split-s2-s3")
	requireEqual(t, v.Dir, Col)
	near(t, v.Span(), 992)
	near(t, v.Rect.H, 8)
	near(t, v.Lo, 368./992)
	near(t, v.Hi, 1-368./992)
	v.Set(0)
	near(t, l.Root.B.Ratio, v.Lo)
	for _, s := range l.Splitters(Rect{W: 300, H: 300}, metrics) {
		near(t, s.Lo, s.Hi)
		before := s.Ratio()
		s.Set(.9)
		near(t, s.Ratio(), before)
	}
	var zero Splitter
	zero.Set(.5)
	if zero.Ratio() != 0 || zero.Span() != 0 {
		t.Fatal("zero splitter is not safe")
	}
}

func TestCanTransform(t *testing.T) {
	l := New([]string{"a", "b", "c", "d"}, "b")
	before := l.Clone()
	for _, tc := range []struct {
		area        Rect
		split, tile bool
	}{
		{Rect{W: 840, H: 744}, true, true},
		{Rect{W: 839, H: 744}, true, true},
		{Rect{W: 838, H: 744}, false, false},
		{Rect{W: 840, H: 368}, true, false},
	} {
		requireEqual(t, l.CanSplit("a", "s1", Right, tc.area, metrics), tc.split)
		requireEqual(t, l.CanTile("s1", tc.area, metrics), tc.tile)
	}
	if !Equal(l, before) || l.CanSplit("missing", "s1", Right, Rect{W: 2000, H: 1000}, metrics) || l.CanTile("missing", Rect{W: 2000, H: 1000}, metrics) {
		t.Fatal("preview changed input or accepted invalid operation")
	}
	// The untouched left stack is undersized; the right operation must still fail.
	l = &Layout{Root: branch(Row, .1, leaf("s1", "a"), leaf("s2", "b", "c")), Focus: "s2"}
	if l.CanSplit("c", "s2", Right, Rect{W: 1000, H: 800}, metrics) || l.CanTile("s2", Rect{W: 1000, H: 800}, metrics) {
		t.Fatal("operation ignored another undersized stack")
	}
}

func TestNilGeometry(t *testing.T) {
	for _, l := range []*Layout{nil, {}} {
		if l.Place(Rect{}, metrics) != nil || l.Splitters(Rect{}, metrics) != nil || l.Fits(Rect{}, metrics) || l.CanSplit("a", "s1", Right, Rect{}, metrics) || l.CanTile("s1", Rect{}, metrics) {
			t.Fatal("empty geometry returned a nonzero result")
		}
	}
	if New([]string{"a"}, "a").Fits(Rect{W: 2000, H: 1000}, Metrics{}) {
		t.Fatal("invalid metrics fit")
	}
}

func TestSpikeThreeColumns(t *testing.T) {
	// Reconstruct the spike's 2560x1392 client area, 240/492 sidebars,
	// 8 DIP gaps, 44/32 title/status bars and 40 DIP stack bars. At zoom
	// 1.25 the client area in DIPs shrinks; device cell sizes must scale too.
	for _, tc := range []struct {
		name         string
		scale        float32
		right        bool
		cellW, cellH int
		want         [3][2]int
	}{
		{"100-open-specified", 1, true, 8, 19, [3][2]int{{70, 65}, {70, 65}, {70, 65}}},
		{"100-closed-specified", 1, false, 8, 19, [3][2]int{{91, 65}, {90, 65}, {90, 65}}},
		{"125-open-specified", 1.25, true, 8, 19, [3][2]int{{61, 64}, {60, 64}, {60, 64}}},
		{"125-closed-specified", 1.25, false, 8, 19, [3][2]int{{87, 64}, {86, 64}, {86, 64}}},
		// These device cell sizes reproduce the Windows table, including its
		// one-column differences. They are table-derived, not measured here.
		{"100-open-table", 1, true, 8, 21, [3][2]int{{70, 59}, {70, 59}, {70, 59}}},
		{"100-closed-table", 1, false, 8, 21, [3][2]int{{91, 59}, {90, 59}, {90, 59}}},
		{"125-open-table", 1.25, true, 10, 26, [3][2]int{{49, 46}, {48, 46}, {48, 46}}},
		{"125-closed-table", 1.25, false, 10, 26, [3][2]int{{70, 46}, {69, 46}, {69, 46}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := Metrics{CellW: tc.cellW, CellH: tc.cellH, PadX: int(math.Round(float64(16 * tc.scale))), PadY: int(math.Round(float64(12 * tc.scale))), Scale: tc.scale, Bar: 40, Gap: 8}
			area := Rect{W: 2560/tc.scale - 240 - 24, H: 1392/tc.scale - 44 - 32}
			if tc.right {
				area.W -= 500
			}
			l := &Layout{Root: branch(Row, 1./3, leaf("s1", "a"), branch(Row, .5, leaf("s2", "b"), leaf("s3", "c")))}
			placed := l.Place(area, m)
			for i, s := range l.Stacks() {
				cols, rows := m.Grid(placed[s.ID])
				requireEqual(t, [2]int{cols, rows}, tc.want[i])
			}
			if !l.Fits(area, m) {
				t.Fatal("three columns must pass the 48x16 floor")
			}
		})
	}
}

func TestGridAndMinCountTheIslandsBorder(t *testing.T) {
	m := Metrics{CellW: 8, CellH: 21, PadX: 16, PadY: 12, Scale: 1, Bar: 40, Frame: 1, Gap: 8}
	w, h := m.Min()
	if cols, rows := m.Grid(Rect{W: w, H: h}); cols != MinCols || rows != MinRows {
		t.Fatalf("Min() %vx%v gives %dx%d", w, h, cols, rows)
	}
	if cols, _ := m.Grid(Rect{W: w - 1, H: h}); cols != MinCols-1 {
		t.Fatalf("a DIP less gives %d columns: the border did not count", cols)
	}
}

// Short of the least sizes the stacks share what there is in proportion to them:
// with no jump where that starts, no negative size however deep the tree or wild
// the ratio, and what the user set back as the window grows. A gap there moves
// nothing, nor forgets what it would be.
func TestPlaceShortOfRoom(t *testing.T) {
	for _, ratio := range []float32{.001, .1, .5, .8, .999} {
		l := &Layout{Root: branch(Row, ratio, leaf("s1", "a"), leaf("s2", "b")), Focus: "s1"}
		var last map[string]Rect
		for w := float32(1400); w >= 0; w-- {
			at := l.Place(Rect{W: w, H: 500}, metrics)
			a, b := at["s1"], at["s2"]
			if a.W < 0 || b.W < 0 {
				t.Fatalf("ratio %v, %v wide: %+v %+v", ratio, w, a, b)
			}
			if last != nil && (a.W > last["s1"].W+.01 || b.W > last["s2"].W+.01 || a.W < last["s1"].W-1.01 || b.W < last["s2"].W-1.01) {
				t.Fatalf("ratio %v, %v wide jumps: %+v %+v after %+v %+v", ratio, w, a, b, last["s1"], last["s2"])
			}
			last = at
			for _, s := range l.Splitters(Rect{W: w, H: 500}, metrics) {
				if s.Lo > s.Hi {
					t.Fatalf("ratio %v, %v wide: Lo %v over Hi %v", ratio, w, s.Lo, s.Hi)
				}
			}
		}
	}

	deep := &Layout{Root: branch(Row, .999, leaf("s1", "a"), branch(Row, .5, leaf("s2", "b"), leaf("s3", "c"))), Focus: "s1"}
	at := deep.Place(Rect{W: 600, H: 500}, metrics)
	for _, id := range []string{"s1", "s2", "s3"} {
		if at[id].W <= 150 || at[id].W >= 210 {
			t.Errorf("%s is %v wide of 600 among three", id, at[id].W)
		}
	}

	for _, s := range deep.Splitters(Rect{W: 600, H: 500}, metrics) {
		before := s.Ratio()
		s.Set(.2)
		if s.Ratio() != before {
			t.Errorf("a gap with no room to move set the ratio to %v", s.Ratio())
		}
	}
	if deep.Root.Ratio != .999 {
		t.Errorf("placing changed the ratio to %v", deep.Root.Ratio)
	}
}

// A gap's key comes from the stacks beside it: IDs that read as two of them would
// give two gaps one key.
func TestGapKeysAreUnique(t *testing.T) {
	l := &Layout{Root: branch(Row, .5,
		branch(Row, .5, leaf("a", "1"), leaf("b-c", "2")),
		branch(Row, .5, leaf("a-b", "3"), leaf("c", "4")),
	), Focus: "a"}
	if l.Clean(nil) != nil {
		t.Error("kept IDs that make gaps' keys ambiguous")
	}
}
