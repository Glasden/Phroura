package panes

import (
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"slices"
	"testing"
)

func leaf(id string, members ...string) *Node {
	s := &Stack{ID: id, Members: members}
	if len(members) > 0 {
		s.Active = members[0]
	}
	return &Node{Stack: s}
}

func branch(dir Dir, ratio float32, a, b *Node) *Node {
	return &Node{Dir: dir, Ratio: ratio, A: a, B: b}
}

func fixture() *Layout {
	return &Layout{Root: branch(Row, .4, leaf("s1", "a", "b", "c"), branch(Col, .6, leaf("s2", "d"), leaf("s3", "e", "f"))), Focus: "s1"}
}

func requireEqual[T any](t *testing.T, got, want T) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v, want %#v", got, want)
	}
}

func TestNil(t *testing.T) {
	var l *Layout
	if l.Clone() != nil || !Equal(l, nil) || Equal(l, &Layout{}) || l.Stack("s1") != nil || l.StackOf("a") != nil || l.FocusStack() != nil || l.Single() {
		t.Fatal("nil read returned a nonzero value")
	}
	if l.Stacks() != nil || l.Members() != nil || l.Visible() != nil || l.NextFocus(1) != "" || l.Clean(nil) != nil {
		t.Fatal("nil collection returned a nonzero value")
	}
	l.Open("a")
	l.Reorder("s1", 0, 1)
	l.Rename("a", "b")
	if l.Activate("s1", "a") || l.SetFocus("s1") || l.Close("a") || l.Move("a", "s1", 0) || l.Tile("s1") {
		t.Fatal("nil mutation succeeded")
	}
	id, ok := l.Split("a", "s1", Right)
	if id != "" || ok {
		t.Fatal("nil split succeeded")
	}
}

func TestNewAndReads(t *testing.T) {
	members := []string{"one", "two"}
	l := New(members, "two")
	members[0] = "outside"
	if !l.Single() || l.Focus != "s1" || l.FocusStack().Active != "two" {
		t.Fatal("incorrect initial stack")
	}
	requireEqual(t, l.Members(), []string{"one", "two"})
	requireEqual(t, New([]string{"a"}, "missing").Visible(), []string{"a"})
	requireEqual(t, New(nil, "missing").Visible(), []string{""})
	l = fixture()
	requireEqual(t, l.Members(), []string{"a", "b", "c", "d", "e", "f"})
	requireEqual(t, l.Visible(), []string{"a", "d", "e"})
	if l.Single() || l.Stack("missing") != nil || l.StackOf("missing") != nil || l.StackOf("f") != l.Stack("s3") {
		t.Fatal("incorrect stack lookup")
	}
	copy := l.Clone()
	if !Equal(l, copy) || copy == l || copy.Root == l.Root || copy.Stack("s1") == l.Stack("s1") {
		t.Fatal("clone is not an independent equal tree")
	}
	copy.Stack("s1").Members[0] = "changed"
	if Equal(l, copy) || l.Stack("s1").Members[0] != "a" {
		t.Fatal("clone shares members")
	}
	for _, change := range []func(*Layout){
		func(l *Layout) { l.Focus = "s2" },
		func(l *Layout) { l.Root.Ratio = math.Nextafter32(l.Root.Ratio, 1) },
		func(l *Layout) { l.Root.Dir = Col },
		func(l *Layout) { l.Root.A = nil },
		func(l *Layout) { l.Stack("s1").ID = "other" },
		func(l *Layout) { l.Stack("s1").Active = "b" },
	} {
		copy := l.Clone()
		change(copy)
		if Equal(l, copy) {
			t.Fatal("deep change was equal")
		}
	}
	if !Equal(&Layout{}, &Layout{}) || Equal(l, &Layout{}) {
		t.Fatal("empty root comparison")
	}
}

func TestOpenActivateAndFocus(t *testing.T) {
	l := fixture()
	before := l.Clone()
	if l.Activate("s1", "d") || l.Activate("missing", "a") || l.SetFocus("missing") || !Equal(before, l) {
		t.Fatal("invalid selection changed layout")
	}
	if !l.SetFocus("s3") || l.FocusStack().Active != "e" {
		t.Fatal("focus changed the active member")
	}
	l.Open("new")
	requireEqual(t, l.Stack("s3").Members, []string{"e", "f", "new"})
	l.Open("b")
	if l.Focus != "s1" || l.FocusStack().Active != "b" {
		t.Fatal("existing member was not activated")
	}
	if !l.Activate("s3", "f") || l.Focus != "s3" || l.FocusStack().Active != "f" {
		t.Fatal("activation did not move focus")
	}
	for _, tc := range []struct {
		delta int
		want  string
	}{{1, "s1"}, {-1, "s3"}, {4, "s1"}, {-4, "s3"}, {0, "s3"}} {
		requireEqual(t, l.NextFocus(tc.delta), tc.want)
	}
	empty := &Layout{}
	empty.Open("a")
	if !Equal(empty, New([]string{"a"}, "a")) {
		t.Fatal("opening an empty layout")
	}
}

func TestClose(t *testing.T) {
	for _, tc := range []struct{ active, close, want string }{
		{"a", "a", "b"}, {"b", "b", "c"}, {"c", "c", "b"}, {"b", "a", "b"},
	} {
		t.Run(tc.active+tc.close, func(t *testing.T) {
			l := New([]string{"a", "b", "c"}, tc.active)
			if !l.Close(tc.close) || l.FocusStack().Active != tc.want || l.Close("absent") {
				t.Fatal("incorrect close neighbor")
			}
		})
	}
	for _, tc := range []struct{ close, focus, want string }{
		{"a", "s1", "s2"}, {"d", "s2", "s3"}, {"e", "s3", "s2"}, {"e", "s1", "s1"},
	} {
		t.Run(tc.close+tc.focus, func(t *testing.T) {
			l := fixture()
			l.Stack("s1").Members = []string{"a"}
			l.Stack("s3").Members = []string{"e"}
			l.Focus = tc.focus
			l.Close(tc.close)
			requireEqual(t, l.Focus, tc.want)
			if l.StackOf(tc.close) != nil || len(l.Stacks()) != 2 {
				t.Fatal("empty leaf was not collapsed")
			}
		})
	}
	// Removing B selects the last leaf of its sibling subtree, not its first.
	l := &Layout{Root: branch(Row, .5, branch(Col, .5, leaf("s1", "a"), leaf("s2", "b")), leaf("s3", "c")), Focus: "s3"}
	l.Close("c")
	requireEqual(t, l.Focus, "s2")
	l = New([]string{"last"}, "last")
	l.Close("last")
	if l.Root != nil || l.Focus != "" || l.Single() {
		t.Fatal("last close did not empty layout")
	}
}

func TestReorder(t *testing.T) {
	for _, tc := range []struct {
		from, to int
		want     []string
	}{
		{0, 3, []string{"b", "c", "a"}}, {2, 0, []string{"c", "a", "b"}},
		{0, 2, []string{"b", "a", "c"}}, {1, 2, []string{"a", "b", "c"}},
		{1, 1, []string{"a", "b", "c"}}, {-1, 1, []string{"a", "b", "c"}},
		{3, 1, []string{"a", "b", "c"}}, {0, -1, []string{"a", "b", "c"}}, {0, 4, []string{"a", "b", "c"}},
	} {
		t.Run(fmt.Sprint(tc.from, tc.to), func(t *testing.T) {
			l := New([]string{"a", "b", "c"}, "b")
			l.Reorder("s1", tc.from, tc.to)
			l.Reorder("missing", 0, 1)
			requireEqual(t, l.Members(), tc.want)
			requireEqual(t, l.FocusStack().Active, "b")
		})
	}
}

func TestMove(t *testing.T) {
	for _, tc := range []struct {
		name, target string
		at           int
		want         []string
		stacks       int
	}{
		{"a", "s3", -2, []string{"a", "e", "f"}, 3},
		{"a", "s3", 99, []string{"e", "f", "a"}, 3},
		{"d", "s1", 1, []string{"a", "d", "b", "c"}, 2},
		{"a", "s1", 99, []string{"b", "c", "a"}, 3},
		{"b", "s1", -3, []string{"b", "a", "c"}, 3},
	} {
		t.Run(fmt.Sprint(tc), func(t *testing.T) {
			l := fixture()
			if !l.Move(tc.name, tc.target, tc.at) {
				t.Fatal("valid move rejected")
			}
			requireEqual(t, l.Stack(tc.target).Members, tc.want)
			requireEqual(t, l.Focus, tc.target)
			requireEqual(t, l.FocusStack().Active, tc.name)
			requireEqual(t, len(l.Stacks()), tc.stacks)
		})
	}
	l := fixture()
	before := l.Clone()
	if l.Move("absent", "s1", 0) || l.Move("a", "absent", 0) || !Equal(l, before) {
		t.Fatal("invalid move changed layout")
	}
}

func TestSplit(t *testing.T) {
	for _, tc := range []struct {
		side  Side
		dir   Dir
		first bool
	}{{Left, Row, true}, {Right, Row, false}, {Top, Col, true}, {Bottom, Col, false}} {
		t.Run(fmt.Sprint(tc.side), func(t *testing.T) {
			l := New([]string{"a", "b"}, "a")
			id, ok := l.Split("a", "s1", tc.side)
			if !ok || id != "s2" || l.Focus != id || l.Root.Dir != tc.dir || l.Root.Ratio != .5 || l.Stack("s1").Active != "b" {
				t.Fatal("incorrect split")
			}
			first := l.Root.A.Stack.ID == id
			requireEqual(t, first, tc.first)
		})
	}
	for _, tc := range []struct {
		name, target string
		side         Side
	}{
		{"absent", "s1", Right}, {"a", "absent", Right}, {"d", "s2", Right}, {"a", "s1", Side(9)},
	} {
		l := fixture()
		before := l.Clone()
		id, ok := l.Split(tc.name, tc.target, tc.side)
		if ok || id != "" || !Equal(l, before) {
			t.Fatalf("invalid split changed state: %+v", tc)
		}
	}
	l := fixture()
	l.Stack("s2").ID = "s99"
	id, ok := l.Split("d", "s3", Right)
	if !ok || id != "s100" || len(l.Stacks()) != 3 || l.Stack("s99") != nil {
		t.Fatal("split did not allocate before source collapse")
	}
	l.Stack("s100").ID = "s9999999999999999999999999"
	id, ok = l.Split("a", "s1", Right)
	if !ok || id != "s10000000000000000000000000" {
		t.Fatal("ID sequence overflowed")
	}
}

func TestRenameSwap(t *testing.T) {
	l := fixture()
	l.Rename("a", "\x00swap")
	l.Rename("d", "a")
	l.Rename("\x00swap", "d")
	requireEqual(t, l.Members(), []string{"d", "b", "c", "a", "e", "f"})
	requireEqual(t, l.Visible(), []string{"d", "a", "e"})
	requireEqual(t, l.Focus, "s1")
}

func TestTile(t *testing.T) {
	for _, tc := range []struct {
		n      int
		shape  string
		ratios []float32
	}{
		{2, "row(s1,s2)", []float32{.5}},
		{3, "col(row(s1,s2),s3)", []float32{.5, .5}},
		{4, "col(row(s1,s2),row(s3,s4))", []float32{.5, .5, .5}},
		{5, "col(row(s1,row(s2,s3)),row(s4,s5))", []float32{.5, 1. / 3, .5, .5}},
		{7, "col(row(s1,row(s2,s3)),col(row(s4,row(s5,s6)),s7))", []float32{1. / 3, 1. / 3, .5, .5, 1. / 3, .5}},
	} {
		t.Run(fmt.Sprint(tc.n), func(t *testing.T) {
			var members []string
			for i := range tc.n {
				members = append(members, fmt.Sprintf("m%d", i))
			}
			l := New(members, members[tc.n-1])
			if !l.Tile("s1") {
				t.Fatal("tile rejected")
			}
			requireEqual(t, shape(l.Root), tc.shape)
			requireEqual(t, ratios(l.Root), tc.ratios)
			requireEqual(t, l.Members(), members)
			requireEqual(t, l.FocusStack().Active, members[tc.n-1])
			if l.Clean(nil) == nil {
				t.Fatal("tile produced invalid tree")
			}
		})
	}
	l := fixture()
	if !l.Tile("s3") || l.StackOf("e").ID != "s3" || l.StackOf("f").ID != "s4" || l.Focus != "s3" {
		t.Fatal("nested tile did not retain original ID and follow active")
	}
	before := l.Clone()
	if l.Tile("s2") || l.Tile("missing") || !Equal(before, l) || New(nil, "").Tile("s1") {
		t.Fatal("invalid tile changed state")
	}
}

func shape(n *Node) string {
	if n.Stack != nil {
		return n.Stack.ID
	}
	return string(n.Dir) + "(" + shape(n.A) + "," + shape(n.B) + ")"
}

func ratios(n *Node) []float32 {
	if n.Stack != nil {
		return nil
	}
	return append(append([]float32{n.Ratio}, ratios(n.A)...), ratios(n.B)...)
}

func TestClean(t *testing.T) {
	l := fixture()
	l.Focus = "missing"
	l.Stack("s1").Active = "missing"
	before := l.Clone()
	out := l.Clean(func(s string) bool { return s == "b" || s == "f" })
	if !Equal(l, before) || out == nil || out.Focus != "s1" || len(out.Stacks()) != 2 || out.FocusStack().Active != "b" || out.Stack("s3").Active != "f" {
		t.Fatal("clean did not repair selection and collapse removed leaves")
	}
	out.Stack("s1").Members[0] = "outside"
	if !Equal(l, before) || l.Clean(func(string) bool { return false }) != nil {
		t.Fatal("clean mutated input or retained an empty tree")
	}
	l.Focus = "s3"
	requireEqual(t, l.Clean(func(s string) bool { return s != "e" && s != "f" }).Focus, "s1")
	for _, tc := range []struct {
		name   string
		change func(*Layout)
	}{
		{"duplicate member", func(l *Layout) { l.Stack("s3").Members[0] = "a" }},
		{"duplicate within stack", func(l *Layout) { l.Stack("s1").Members = []string{"a", "a"} }},
		{"duplicate ID", func(l *Layout) { l.Stack("s3").ID = "s1" }},
		{"empty ID", func(l *Layout) { l.Stack("s3").ID = "" }},
		{"stack and children", func(l *Layout) { l.Root.Stack = &Stack{ID: "s0"} }},
		{"empty node", func(l *Layout) { l.Root.A = &Node{} }},
		{"missing child", func(l *Layout) { l.Root.B = nil }},
		{"invalid direction", func(l *Layout) { l.Root.Dir = "diagonal" }},
		{"zero ratio", func(l *Layout) { l.Root.Ratio = 0 }},
		{"one ratio", func(l *Layout) { l.Root.Ratio = 1 }},
		{"negative ratio", func(l *Layout) { l.Root.Ratio = -.1 }},
		{"NaN", func(l *Layout) { l.Root.Ratio = float32(math.NaN()) }},
		{"infinity", func(l *Layout) { l.Root.Ratio = float32(math.Inf(1)) }},
		{"cycle", func(l *Layout) { l.Root.B = l.Root }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := fixture()
			tc.change(l)
			if l.Clean(nil) != nil || l.Clean(func(string) bool { return false }) != nil {
				t.Fatal("invalid structure survived validation")
			}
		})
	}
}

func TestCleanLimitsAndDecode(t *testing.T) {
	deep := leaf("s1", "m1")
	for i := 2; i <= maxDepth; i++ {
		deep = branch(Row, .5, deep, leaf(fmt.Sprint("s", i), fmt.Sprint("m", i)))
	}
	l := &Layout{Root: deep}
	if l.Clean(nil) == nil {
		t.Fatal("tree at depth limit rejected")
	}
	l.Root = branch(Row, .5, l.Root, leaf("s-extra", "m-extra"))
	if l.Clean(nil) != nil {
		t.Fatal("overdeep tree accepted")
	}
	var makeTree func(int, *int) *Node
	makeTree = func(depth int, id *int) *Node {
		if depth == 0 {
			*id++
			return leaf(fmt.Sprint("s", *id), fmt.Sprint("m", *id))
		}
		return branch(Row, .5, makeTree(depth-1, id), makeTree(depth-1, id))
	}
	id := 0
	l.Root = makeTree(9, &id)
	if l.Clean(nil) == nil {
		t.Fatal("tree at node limit rejected")
	}
	l.Root = branch(Row, .5, l.Root, leaf("extra", "extra"))
	if l.Clean(nil) != nil {
		t.Fatal("oversized tree accepted")
	}
	for _, raw := range []string{"", "null", "7", "[]", "{}", `{"root":{}}`, `{"root":"bad"}`, `{"focus":3}`, `{"root":{"stack":{"id":"s1","members":3}}}`} {
		if Decode([]byte(raw)) != nil {
			t.Fatalf("decoded invalid input %q", raw)
		}
	}
	raw, err := json.Marshal(fixture())
	if err != nil || !Equal(Decode(raw), fixture()) {
		t.Fatalf("JSON round trip failed: %v", err)
	}
	good := Decode([]byte(`{"future":true,"root":{"stack":{"id":"s1","members":["a"],"active":"gone"}},"focus":"gone"}`))
	if good == nil || good.Focus != "s1" || good.FocusStack().Active != "a" || !slices.Equal(good.Members(), []string{"a"}) {
		t.Fatal("unknown fields or stale selection prevented decoding")
	}
}

func TestShape(t *testing.T) {
	var none *Layout
	for _, tc := range []struct {
		name string
		l    *Layout
		want string
	}{
		{"no tree", none, ""},
		{"no root", &Layout{}, ""},
		{"one stack", New([]string{"a", "b"}, "a"), "1:"},
		{"columns", &Layout{Root: branch(Row, .5, leaf("s1", "a"), leaf("s2", "b"))}, "2:row"},
		{"rows", &Layout{Root: branch(Col, .5, leaf("s1", "a"), leaf("s2", "b"))}, "2:col"},
		{"preorder", fixture(), "3:row,col"},
		{"preorder the other way", &Layout{Root: branch(Col, .5, branch(Row, .5, leaf("s1", "a"), leaf("s2", "b")), leaf("s3", "c"))}, "3:col,row"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requireEqual(t, tc.l.Shape(), tc.want)
		})
	}
	// What the user does within the form leaves it, and what changes the form
	// changes it.
	l := fixture()
	was := l.Shape()
	l.Root.Ratio = .7
	l.Move("b", "s2", 0)
	l.Rename("a", "z")
	l.SetFocus("s3")
	requireEqual(t, l.Shape(), was)
	if _, ok := l.Split("b", "s2", Bottom); !ok {
		t.Fatal("no split")
	}
	requireEqual(t, l.Shape(), "4:row,col,col")
	l.Close("b")
	requireEqual(t, l.Shape(), was)
}
