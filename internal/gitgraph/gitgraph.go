// Package gitgraph lays out the lanes of a commit graph (ADR-0031): which
// column each commit of a list sits in and which lines run through its row.
// It knows nothing of git or of drawing: it takes hashes and parents, in an
// order where every commit comes before all its parents (git.log's,
// protocol §6.8), and is fed page by page.
package gitgraph

// Commit is one commit of the list: its hash and its parents', the first
// parent first.
type Commit struct {
	Hash    string
	Parents []string
}

// Edge is a line across half a row, from lane From at the half's top to
// lane To at its bottom. Color numbers the lane the line belongs to: the
// same number is the same lane, and the numbers only grow, so a palette is
// indexed with Color modulo its length.
type Edge struct {
	From, To, Color int
}

// Row is a commit's row. The commit's dot sits in Lane, at the middle of
// the row. In are the lines of the upper half: those that pass by, From
// equal to To, and those that end at the dot, To equal to Lane. Out are the
// lower half's: those that pass by, and those that leave the dot for a
// parent's lane, From equal to Lane.
type Row struct {
	Lane  int
	Color int
	In    []Edge
	Out   []Edge
}

// Width is how many lanes the row spans: one more than the rightmost lane
// its dot or one of its lines touches.
func (r Row) Width() int {
	w := r.Lane + 1
	for _, edges := range [][]Edge{r.In, r.Out} {
		for _, e := range edges {
			w = max(w, e.From+1, e.To+1)
		}
	}
	return w
}

// lane is a column: the line of commits that goes down it.
type lane struct {
	want  string // the commit it waits for next, "" while the lane is free
	color int
}

// held keeps a lane taken while its commit's parents are given theirs. No
// hash is it.
const held = "\x00"

// Layout holds the lanes between two rows, so that the rows of a page
// continue those of the page before. The zero Layout starts a graph.
type Layout struct {
	lanes []lane
	color int // the next lane's color
}

// Append lays out the next commits and returns their rows. The rows before
// them do not change: a line whose commit is not listed yet runs off the
// bottom of the last row, and the next page takes it up.
func (l *Layout) Append(commits []Commit) []Row {
	rows := make([]Row, 0, len(commits))
	for _, c := range commits {
		rows = append(rows, l.next(c))
	}
	return rows
}

// Open counts the lines that run off the bottom of the last row: the lanes
// that wait for a commit not listed yet.
func (l *Layout) Open() int {
	n := 0
	for _, ln := range l.lanes {
		if ln.want != "" {
			n++
		}
	}
	return n
}

func (l *Layout) next(c Commit) Row {
	var row Row
	// Above the dot. The commit takes the leftmost lane that waits for it,
	// and the other lanes that wait for it end at its dot too: the commit
	// is where those branches forked. A commit nothing waits for is a tip
	// and opens a lane.
	col := l.waiting(c.Hash)
	if c.Hash == "" || col < 0 {
		col = l.open(held)
	}
	row.Lane, row.Color = col, l.lanes[col].color
	for i, ln := range l.lanes {
		switch ln.want {
		case "", held:
		case c.Hash:
			row.In = append(row.In, Edge{i, col, ln.color})
			l.lanes[i].want = ""
		default:
			row.In = append(row.In, Edge{i, i, ln.color})
			row.Out = append(row.Out, Edge{i, i, ln.color})
		}
	}
	// Below the dot. Its lane goes on to the first parent, even when
	// another lane waits for that parent already: the two meet at the
	// parent's dot. Every other parent is reached by a line to the lane
	// that waits for it, or to a new one.
	l.lanes[col].want = held
	first := ""
	seen := map[string]bool{}
	for _, p := range c.Parents {
		if p == "" || p == c.Hash || seen[p] {
			continue
		}
		seen[p] = true
		if first == "" {
			first = p
			row.Out = append(row.Out, Edge{col, col, row.Color})
			continue
		}
		to := l.waiting(p)
		if to < 0 {
			to = l.open(p)
		}
		row.Out = append(row.Out, Edge{col, to, l.lanes[to].color})
	}
	l.lanes[col].want = first
	for n := len(l.lanes); n > 0 && l.lanes[n-1].want == ""; n-- {
		l.lanes = l.lanes[:n-1]
	}
	return row
}

// waiting is the leftmost lane that waits for hash, -1 for none.
func (l *Layout) waiting(hash string) int {
	for i, ln := range l.lanes {
		if ln.want == hash {
			return i
		}
	}
	return -1
}

// open gives the leftmost free lane, with a new color, to hash.
func (l *Layout) open(hash string) int {
	i := l.waiting("")
	if i < 0 {
		l.lanes = append(l.lanes, lane{})
		i = len(l.lanes) - 1
	}
	l.lanes[i] = lane{want: hash, color: l.color}
	l.color++
	return i
}
