package panes

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestViewSwitchChangesOnlyTheView(t *testing.T) {
	l := New([]string{"a", "b", "c"}, "b")
	if _, ok := l.Split("c", "s1", Right); !ok {
		t.Fatal("split")
	}
	l.SetFocus("s1")
	before := l.Clone()
	if !l.SetView("s1", ViewOverview) {
		t.Fatal("set view")
	}
	if Equal(l, before) {
		t.Error("Equal does not see the view: a change of it alone would not be saved")
	}
	if l.Focus != before.Focus || l.Root.Ratio != before.Root.Ratio || shape(l.Root) != shape(before.Root) {
		t.Errorf("the tree changed: %+v", l)
	}
	if s := l.Stack("s1"); s.Active != "b" || !slices.Equal(s.Members, []string{"a", "b"}) {
		t.Errorf("the stack changed: %+v", s)
	}
	if l.Stack("s2").View != ViewTabs {
		t.Error("the other stack changed")
	}
	if l.SetView("missing", ViewGrid) {
		t.Error("a stack that is not there")
	}
}

func TestShowsNeedsTwoMembers(t *testing.T) {
	var none *Stack
	if none.Shows() != ViewTabs {
		t.Error("no stack")
	}
	l := New([]string{"a", "b"}, "a")
	l.SetView("s1", ViewOverview)
	s := l.Stack("s1")
	if s.Shows() != ViewOverview {
		t.Errorf("two members: %q", s.Shows())
	}
	l.Close("b")
	if s.Shows() != ViewTabs || s.View != ViewOverview {
		t.Errorf("one member shows %q, keeps %q", s.Shows(), s.View)
	}
	l.Open("c")
	if s.Shows() != ViewOverview {
		t.Errorf("a second member back: %q", s.Shows())
	}
}

func TestPlain(t *testing.T) {
	var none *Layout
	if none.Plain() {
		t.Error("no tree")
	}
	l := New([]string{"a", "b"}, "a")
	if !l.Plain() {
		t.Error("one stack in its tabs")
	}
	l.SetView("s1", ViewOverview)
	if l.Plain() {
		t.Error("one stack with a view has to stay a tree")
	}
	l.SetView("s1", ViewTabs)
	l.Split("b", "s1", Right)
	if l.Plain() {
		t.Error("two stacks")
	}
}

func TestViewPersists(t *testing.T) {
	l := New([]string{"a", "b"}, "a")
	l.SetView("s1", ViewOverview)
	raw, err := json.Marshal(l)
	if err != nil {
		t.Fatal(err)
	}
	if got := Decode(raw); !Equal(got, l) {
		t.Errorf("round trip: %s", raw)
	}
	for _, tc := range []struct {
		name, raw string
		want      View
	}{
		{"old file", `{"root":{"stack":{"id":"s1","members":["a","b"],"active":"a"}},"focus":"s1"}`, ViewTabs},
		{"unknown", `{"root":{"stack":{"id":"s1","members":["a","b"],"active":"a","view":"carousel"}},"focus":"s1"}`, ViewTabs},
		{"grid", `{"root":{"stack":{"id":"s1","members":["a","b"],"active":"a","view":"grid"}},"focus":"s1"}`, ViewGrid},
	} {
		got := Decode([]byte(tc.raw))
		if got == nil || got.Stack("s1").View != tc.want {
			t.Errorf("%s: %+v", tc.name, got)
		}
	}
	if raw, _ := json.Marshal(New([]string{"a"}, "a")); strings.Contains(string(raw), "view") {
		t.Errorf("a stack in its tabs writes no view: %s", raw)
	}
	// The view goes with the stack through what changes the tree around it.
	l = New([]string{"a", "b", "c"}, "a")
	l.SetView("s1", ViewOverview)
	l.Split("c", "s1", Right)
	if l.Stack("s1").View != ViewOverview || l.Stack("s2").View != ViewTabs {
		t.Errorf("split: %+v %+v", l.Stack("s1"), l.Stack("s2"))
	}
	if got := l.Clone(); got.Stack("s1").View != ViewOverview {
		t.Error("clone")
	}
	if got := l.Clean(func(name string) bool { return name != "c" }); got.Stack("s1").View != ViewOverview {
		t.Error("clean")
	}
}

// Growing the tree for what no one in the window asked for moves no focus and shows
// nothing else (ADR-0017), unlike Split.
func TestInsertAndJoinMoveNoFocus(t *testing.T) {
	l := New([]string{"a", "b"}, "b")
	id, ok := l.Insert([]string{"c", "d"}, "s1", Bottom, ViewGrid)
	if !ok || l.Focus != "s1" || l.Stack("s1").Active != "b" {
		t.Fatalf("id %q, focus %q, active %q", id, l.Focus, l.Stack("s1").Active)
	}
	s := l.Stack(id)
	if s == nil || !slices.Equal(s.Members, []string{"c", "d"}) || s.Active != "c" || s.View != ViewGrid {
		t.Fatalf("stack %+v", s)
	}
	if l.Root.Dir != Col || l.Root.A.Stack == nil || l.Root.A.Stack.ID != "s1" {
		t.Fatalf("root %+v", l.Root)
	}
	if !l.Join([]string{"e", "a"}, id) || l.Focus != "s1" || s.Active != "c" || !slices.Equal(s.Members, []string{"c", "d", "e"}) {
		t.Fatalf("after Join: focus %q, stack %+v", l.Focus, s)
	}
	if !slices.Contains(l.Stack("s1").Members, "a") {
		t.Error("Join took a member from another stack")
	}
	for name, ok := range map[string]bool{
		"no stack":  func() bool { _, ok := l.Insert([]string{"x"}, "s9", Right, ViewTabs); return ok }(),
		"no one":    func() bool { _, ok := l.Insert(nil, "s1", Right, ViewTabs); return ok }(),
		"held":      func() bool { _, ok := l.Insert([]string{"a"}, "s1", Right, ViewTabs); return ok }(),
		"join none": l.Join([]string{"x"}, "s9"),
	} {
		if ok {
			t.Errorf("%s went through", name)
		}
	}
}
