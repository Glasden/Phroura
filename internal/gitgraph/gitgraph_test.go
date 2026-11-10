package gitgraph

import (
	"fmt"
	"math/rand"
	"reflect"
	"slices"
	"testing"
)

func commit(hash string, parents ...string) Commit { return Commit{Hash: hash, Parents: parents} }

func layout(commits ...Commit) []Row {
	var l Layout
	return l.Append(commits)
}

func sorted(edges []Edge) []Edge {
	out := slices.Clone(edges)
	slices.SortFunc(out, func(a, b Edge) int {
		if a.From != b.From {
			return a.From - b.From
		}
		return a.To - b.To
	})
	return out
}

func check(t *testing.T, got []Row, want []Row) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%d rows, want %d", len(got), len(want))
	}
	for i := range got {
		g, w := got[i], want[i]
		if g.Lane != w.Lane || g.Color != w.Color || !reflect.DeepEqual(sorted(g.In), sorted(w.In)) || !reflect.DeepEqual(sorted(g.Out), sorted(w.Out)) {
			t.Errorf("row %d:\n got %+v\nwant %+v", i, g, w)
		}
	}
}

func TestLinear(t *testing.T) {
	check(t, layout(commit("c", "b"), commit("b", "a"), commit("a")), []Row{
		{Lane: 0, Color: 0, Out: []Edge{{0, 0, 0}}},
		{Lane: 0, Color: 0, In: []Edge{{0, 0, 0}}, Out: []Edge{{0, 0, 0}}},
		{Lane: 0, Color: 0, In: []Edge{{0, 0, 0}}},
	})
}

// Two branches off a: each keeps its lane down to a, where the second
// one's line ends at the dot.
func TestFork(t *testing.T) {
	var l Layout
	rows := l.Append([]Commit{commit("d", "a"), commit("c", "b"), commit("b", "a"), commit("a")})
	check(t, rows, []Row{
		{Lane: 0, Color: 0, Out: []Edge{{0, 0, 0}}},
		{Lane: 1, Color: 1, In: []Edge{{0, 0, 0}}, Out: []Edge{{0, 0, 0}, {1, 1, 1}}},
		{Lane: 1, Color: 1, In: []Edge{{0, 0, 0}, {1, 1, 1}}, Out: []Edge{{0, 0, 0}, {1, 1, 1}}},
		{Lane: 0, Color: 0, In: []Edge{{0, 0, 0}, {1, 0, 1}}},
	})
	if l.Open() != 0 {
		t.Fatalf("%d lanes left open", l.Open())
	}
	if w := []int{rows[0].Width(), rows[1].Width(), rows[3].Width()}; !reflect.DeepEqual(w, []int{1, 2, 2}) {
		t.Fatalf("widths %v", w)
	}
}

// A merge's second parent gets a lane of its own, in a new color, until it
// meets the first parent's line again.
func TestMerge(t *testing.T) {
	check(t, layout(commit("m", "b", "c"), commit("c", "a"), commit("b", "a"), commit("a")), []Row{
		{Lane: 0, Color: 0, Out: []Edge{{0, 0, 0}, {0, 1, 1}}},
		{Lane: 1, Color: 1, In: []Edge{{0, 0, 0}, {1, 1, 1}}, Out: []Edge{{0, 0, 0}, {1, 1, 1}}},
		{Lane: 0, Color: 0, In: []Edge{{0, 0, 0}, {1, 1, 1}}, Out: []Edge{{0, 0, 0}, {1, 1, 1}}},
		{Lane: 0, Color: 0, In: []Edge{{0, 0, 0}, {1, 0, 1}}},
	})
}

// A merge's second parent that a lane already waits for is reached by a
// line to that lane: no lane is opened for it.
func TestMergeIntoWaitingLane(t *testing.T) {
	check(t, layout(commit("x", "p"), commit("m", "q", "p"), commit("q", "p"), commit("p")), []Row{
		{Lane: 0, Color: 0, Out: []Edge{{0, 0, 0}}},
		{Lane: 1, Color: 1, In: []Edge{{0, 0, 0}}, Out: []Edge{{0, 0, 0}, {1, 1, 1}, {1, 0, 0}}},
		{Lane: 1, Color: 1, In: []Edge{{0, 0, 0}, {1, 1, 1}}, Out: []Edge{{0, 0, 0}, {1, 1, 1}}},
		{Lane: 0, Color: 0, In: []Edge{{0, 0, 0}, {1, 0, 1}}},
	})
}

// A lane that ended is given to the next tip, in a new color.
func TestLaneReuse(t *testing.T) {
	rows := layout(commit("a2", "a1"), commit("b1"), commit("a1"), commit("c1"))
	check(t, rows, []Row{
		{Lane: 0, Color: 0, Out: []Edge{{0, 0, 0}}},
		{Lane: 1, Color: 1, In: []Edge{{0, 0, 0}}, Out: []Edge{{0, 0, 0}}},
		{Lane: 0, Color: 0, In: []Edge{{0, 0, 0}}},
		{Lane: 0, Color: 2},
	})
}

// A parent listed twice, the commit itself and the empty hash are no
// parents; an octopus merge opens a lane for each further parent.
func TestOddParents(t *testing.T) {
	check(t, layout(commit("m", "a", "a", "m", "", "b", "c")), []Row{
		{Lane: 0, Color: 0, Out: []Edge{{0, 0, 0}, {0, 1, 1}, {0, 2, 2}}},
	})
}

// The lines whose commits are not listed run off the bottom, and the next
// page takes them up: the rows of two pages are those of one.
func TestPages(t *testing.T) {
	commits := []Commit{commit("m", "b", "c"), commit("c", "a"), commit("b", "a"), commit("a", "z")}
	whole := layout(commits...)
	for split := range len(commits) + 1 {
		var l Layout
		rows := append(l.Append(commits[:split]), l.Append(commits[split:])...)
		check(t, rows, whole)
		if l.Open() != 1 {
			t.Fatalf("split %d: %d open, want the line to z", split, l.Open())
		}
	}
}

// history makes commits in an order that lists each before its parents:
// commit i's parents are among the commits after it.
func history(r *rand.Rand, n int) []Commit {
	commits := make([]Commit, n)
	for i := range commits {
		commits[i].Hash = fmt.Sprint("h", i)
		for range r.Intn(3) {
			if p := i + 1 + r.Intn(8); p < n {
				commits[i].Parents = append(commits[i].Parents, fmt.Sprint("h", p))
			}
		}
	}
	return commits
}

// The lines are continuous: whatever leaves the bottom of a row enters the
// top of the next in the same lane and color, one line a lane. A commit
// with children has a line end at its dot, at most one a child (children
// that merge it share the lane that waits for it), and a line leaves its
// dot for each parent.
func TestContinuity(t *testing.T) {
	for seed := range int64(200) {
		commits := history(rand.New(rand.NewSource(seed)), 60)
		var l Layout
		rows := l.Append(commits)
		children := map[string]int{}
		for i, c := range commits {
			row := rows[i]
			top := map[int]int{}
			ends := 0
			for _, e := range row.In {
				if _, dup := top[e.From]; dup {
					t.Fatalf("seed %d row %d: two lines enter lane %d", seed, i, e.From)
				}
				top[e.From] = e.Color
				if e.To == row.Lane {
					ends++
				} else if e.To != e.From {
					t.Fatalf("seed %d row %d: %+v neither passes by nor ends at the dot", seed, i, e)
				}
			}
			if i == 0 && len(top) != 0 {
				t.Fatalf("seed %d: lines above the first row", seed)
			}
			if i > 0 {
				bottom := map[int]int{}
				for _, e := range rows[i-1].Out {
					if color, dup := bottom[e.To]; dup && color != e.Color {
						t.Fatalf("seed %d row %d: lane %d leaves in two colors", seed, i-1, e.To)
					}
					bottom[e.To] = e.Color
				}
				if !reflect.DeepEqual(top, bottom) {
					t.Fatalf("seed %d row %d: enters %v, the row above leaves %v", seed, i, top, bottom)
				}
			}
			if n := children[c.Hash]; ends > n || ends == 0 && n > 0 {
				t.Fatalf("seed %d row %d: %d lines end at the dot, %d children", seed, i, ends, n)
			}
			seen := map[string]bool{}
			for _, p := range c.Parents {
				if !seen[p] {
					seen[p] = true
					children[p]++
				}
			}
			leaves := 0
			for _, e := range row.Out {
				if e.From == row.Lane {
					leaves++
				} else if e.To != e.From {
					t.Fatalf("seed %d row %d: %+v neither passes by nor leaves the dot", seed, i, e)
				}
			}
			if leaves != len(seen) {
				t.Fatalf("seed %d row %d: %d lines leave the dot, %d parents", seed, i, leaves, len(seen))
			}
		}
	}
}
