package panes

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func requireDocInvariants(t *testing.T, l *Layout) {
	t.Helper()
	names := map[string]bool{}
	for _, s := range l.Stacks() {
		if s.Doc != "" && !slices.Contains(s.Docs, s.Doc) {
			t.Fatalf("selected document missing from stack: %+v", s)
		}
		if len(s.Members) == 0 && (s.Active != "" || s.Doc == "") {
			t.Fatalf("invalid document-only or empty stack: %+v", s)
		}
		for _, name := range s.Members {
			if names[name] {
				t.Fatalf("repeated session or document %q", name)
			}
			names[name] = true
		}
		for _, doc := range s.Docs {
			if doc == "" || names[doc] {
				t.Fatalf("empty or repeated document %q", doc)
			}
			names[doc] = true
		}
	}
}

func openDoc(t *testing.T, l *Layout, doc, stackID string) {
	t.Helper()
	if !l.OpenDoc(doc, stackID) {
		t.Fatalf("could not open %q in %q", doc, stackID)
	}
	requireDocInvariants(t, l)
}

func TestOpenAndSelectDocs(t *testing.T) {
	l := fixture()
	openDoc(t, l, "notes", "s3")
	openDoc(t, l, "diff", "")
	l.Focus = "missing"
	openDoc(t, l, "readme", "")
	requireEqual(t, l.Docs(), []string{"readme", "notes", "diff"})
	if l.Focus != "s1" || l.StackOfDoc("notes") != l.Stack("s3") || l.StackOfDoc("missing") != nil {
		t.Fatal("wrong document lookup or fallback stack")
	}
	if l.StackOf("notes") != nil || !slices.Equal(l.Members(), fixture().Members()) {
		t.Fatal("documents entered the session list")
	}
	openDoc(t, l, "notes", "missing")
	requireEqual(t, l.Stack("s3").Docs, []string{"notes", "diff"})
	if l.Focus != "s3" || l.FocusStack().Doc != "notes" {
		t.Fatal("opening an existing document did not select its own stack")
	}
	if !l.ShowDoc("s1", "readme") || l.Focus != "s1" || l.FocusStack().Doc != "readme" ||
		!l.HideDoc("s3") || l.Focus != "s1" || l.Stack("s3").Doc != "" || l.Stack("s3").Active != "e" {
		t.Fatal("show or hide changed the wrong selection")
	}
	before := l.Clone()
	if l.OpenDoc("", "s1") || l.OpenDoc("a", "s3") || l.OpenDoc("new", "missing") ||
		l.ShowDoc("s1", "notes") || l.ShowDoc("s1", "") || l.ShowDoc("missing", "readme") ||
		l.HideDoc("missing") || l.CloseDoc("a") || !Equal(l, before) {
		t.Fatal("invalid document action changed layout")
	}

	for _, stackID := range []string{"", "missing"} {
		empty := &Layout{Focus: "gone"}
		openDoc(t, empty, "only", stackID)
		s := empty.FocusStack()
		if s.ID != FirstStack || s.Doc != "only" || s.Active != "" || len(s.Members) != 0 ||
			empty.HideDoc(s.ID) || empty.Plain() {
			t.Fatalf("invalid document-only stack: %+v", s)
		}
	}
}

func TestNilDocs(t *testing.T) {
	var l *Layout
	l.ReorderDocs("s1", 0, 1)
	if l.Docs() != nil || l.StackOfDoc("doc") != nil || l.StripDocs() != nil ||
		l.OpenDoc("doc", "s1") || l.ShowDoc("s1", "doc") || l.HideDoc("s1") ||
		l.CloseDoc("doc") || l.MoveDoc("doc", "s1", 0) {
		t.Fatal("nil layout accepted a document action or returned a document")
	}
	if id, ok := l.SplitDoc("doc", "s1", Right); ok || id != "" {
		t.Fatal("nil layout accepted a split")
	}
}

func TestCloseDocs(t *testing.T) {
	l := New([]string{"shell"}, "")
	for _, doc := range []string{"first", "middle", "last"} {
		openDoc(t, l, doc, "")
	}
	l.ShowDoc("s1", "middle")
	for _, tc := range []struct{ close, want string }{
		{"middle", "last"}, {"last", "first"}, {"first", ""},
	} {
		if !l.CloseDoc(tc.close) || l.FocusStack().Doc != tc.want || l.FocusStack().Active != "shell" {
			t.Fatalf("closing %q did not select %q", tc.close, tc.want)
		}
		requireDocInvariants(t, l)
	}
	if !l.Plain() {
		t.Fatal("closing all documents did not restore the plain layout")
	}

	l = fixture()
	openDoc(t, l, "notes", "s3")
	if !l.Close("e") || !l.Close("f") {
		t.Fatal("could not remove sessions from the document stack")
	}
	requireDocInvariants(t, l)
	if l.Focus != "s3" || l.FocusStack().Doc != "notes" {
		t.Fatal("closing the last session changed the focused document")
	}
	if !l.CloseDoc("notes") || l.Stack("s3") != nil || l.Focus != "s2" {
		t.Fatal("closing a focused document-only stack did not select its neighbor")
	}
	requireDocInvariants(t, l)
	openDoc(t, l, "last doc", "s1")
	openDoc(t, l, "background", "s1")
	l.ShowDoc("s1", "last doc")
	l.SetFocus("s2")
	if !l.CloseDoc("background") || l.Stack("s1").Doc != "last doc" || l.Focus != "s2" {
		t.Fatal("closing a background document changed selection or focus")
	}

	l = &Layout{}
	openDoc(t, l, "only", "")
	if !l.CloseDoc("only") || l.Root != nil || l.Focus != "" || l.CloseDoc("only") {
		t.Fatal("closing the only document did not empty the layout")
	}
}

func TestReorderAndMoveDocs(t *testing.T) {
	l := fixture()
	for _, doc := range []string{"one", "two", "three"} {
		openDoc(t, l, doc, "s2")
	}
	l.SetFocus("s1")
	l.ReorderDocs("s2", 0, 3)
	requireEqual(t, l.Stack("s2").Docs, []string{"two", "three", "one"})
	if l.Focus != "s1" || l.Stack("s2").Doc != "three" {
		t.Fatal("reordering changed selection or focus")
	}
	before := l.Clone()
	l.ReorderDocs("missing", 0, 2)
	for _, indices := range [][2]int{{-1, 2}, {3, 2}, {0, -1}, {0, 4}, {1, 1}, {1, 2}} {
		l.ReorderDocs("s2", indices[0], indices[1])
	}
	if l.MoveDoc("d", "s2", 0) || l.MoveDoc("one", "missing", 0) || !Equal(l, before) {
		t.Fatal("invalid reorder or move changed layout")
	}
	if !l.MoveDoc("one", "s2", -7) || l.Focus != "s2" || l.FocusStack().Doc != "one" {
		t.Fatal("within-stack move did not select the document")
	}
	requireEqual(t, l.FocusStack().Docs, []string{"one", "two", "three"})
	requireDocInvariants(t, l)

	openDoc(t, l, "four", "s1")
	l.Close("d")
	if !l.MoveDoc("one", "s1", 99) || l.Focus != "s1" || l.FocusStack().Doc != "one" ||
		l.FocusStack().Active != "a" || l.Stack("s2").Doc != "two" {
		t.Fatal("moving a selected document across stacks did not update both selections")
	}
	requireEqual(t, l.FocusStack().Docs, []string{"four", "one"})
	requireDocInvariants(t, l)
	if !l.MoveDoc("two", "s1", 1) || l.Stack("s2").Doc != "three" {
		t.Fatal("moving the next document did not preserve the source stack")
	}
	requireDocInvariants(t, l)
	if !l.MoveDoc("three", "s1", 0) || l.Stack("s2") != nil || l.Focus != "s1" || l.FocusStack().Doc != "three" {
		t.Fatal("moving the last document did not collapse its stack")
	}
	requireEqual(t, l.FocusStack().Docs, []string{"three", "four", "two", "one"})
	requireDocInvariants(t, l)
}

func TestSplitDocs(t *testing.T) {
	l := New([]string{"shell"}, "")
	openDoc(t, l, "notes", "")
	id, ok := l.SplitDoc("notes", "s1", Top)
	if !ok || id != "s2" || l.Focus != id || l.Root.Dir != Col || l.Root.Ratio != .5 ||
		l.Root.A.Stack.ID != id || l.FocusStack().Doc != "notes" ||
		l.Stack("s1").Doc != "" || l.Stack("s1").Active != "shell" {
		t.Fatal("could not split a document above its session")
	}
	requireDocInvariants(t, l)
	before := l.Clone()
	for _, tc := range []struct {
		doc, target string
		side        Side
	}{{"shell", "s1", Right}, {"notes", "missing", Right}, {"notes", "s1", Side(9)}, {"notes", id, Right}} {
		if id, ok := l.SplitDoc(tc.doc, tc.target, tc.side); ok || id != "" || !Equal(l, before) {
			t.Fatalf("invalid split changed layout: %+v", tc)
		}
	}
	id, ok = l.SplitDoc("notes", "s1", Right)
	if !ok || id != "s3" || l.Stack("s2") != nil || l.Focus != id || l.Root.Dir != Row ||
		l.Root.B.Stack.ID != id || l.FocusStack().Doc != "notes" {
		t.Fatal("split did not collapse its emptied source or allocate before removing it")
	}
	requireDocInvariants(t, l)
	openDoc(t, l, "diff", id)
	if _, ok := l.SplitDoc("diff", id, Bottom); !ok || l.Stack(id).Doc != "notes" || l.FocusStack().Doc != "diff" {
		t.Fatal("could not split between two documents")
	}
	requireDocInvariants(t, l)
}

func TestSessionOperationsWithDocs(t *testing.T) {
	l := New([]string{"shell"}, "")
	openDoc(t, l, "first", "")
	openDoc(t, l, "second", "")
	l.SetView("s1", ViewGrid)
	s := l.FocusStack()
	before := l.Clone()
	l.Open("first")
	l.Rename("shell", "second")
	if _, ok := l.Insert([]string{"candidate", "first"}, "s1", Right, ViewTabs); ok ||
		l.Activate("s1", "first") || !l.Join([]string{"second"}, "s1") || !Equal(l, before) {
		t.Fatal("a session operation accepted a document name")
	}
	l.Open("more")
	l.Rename("more", "renamed")
	if s.Doc != "second" || s.Active != "renamed" || s.Shows() != ViewGrid ||
		!l.Activate("s1", "shell") || s.Doc != "second" {
		t.Fatal("session activation, rename or display mode interfered with the document")
	}
	requireDocInvariants(t, l)
	l.Close("renamed")
	target, ok := l.Insert([]string{"target"}, "s1", Right, ViewTabs)
	if !ok || l.Focus != "s1" || s.Doc != "second" {
		t.Fatal("inserting a session stack changed the document selection")
	}
	openDoc(t, l, "third", target)
	l.HideDoc("s1")
	if !l.Move("shell", target, 1) || l.Focus != target || l.FocusStack().Doc != "" ||
		l.FocusStack().Active != "shell" || s.Active != "" || s.Doc != "first" {
		t.Fatal("session move did not reveal the session and preserve the source documents")
	}
	requireDocInvariants(t, l)
	l.ShowDoc(target, "third")
	if !l.Move("shell", target, 0) || l.FocusStack().Doc != "" || l.FocusStack().Active != "shell" {
		t.Fatal("same-stack session move did not reveal the moved session")
	}
	requireDocInvariants(t, l)
	l.Rename("", "ghost")
	if s.Active != "" {
		t.Fatal("rename assigned an active session to a document-only stack")
	}
	if !l.Join([]string{"joined"}, "s1") || s.Doc != "first" || s.Active != "joined" || l.Focus != target {
		t.Fatal("joining a document-only stack did not select a backing session")
	}
	l.HideDoc("s1")
	id, ok := l.Split("joined", "s1", Left)
	if !ok || l.Focus != id || l.FocusStack().Active != "joined" || s.Active != "" || s.Doc != "first" {
		t.Fatal("could not split the last session from its document stack")
	}
	requireDocInvariants(t, l)
}

func TestCleanDocs(t *testing.T) {
	l := fixture()
	openDoc(t, l, "first", "s1")
	openDoc(t, l, "second", "s1")
	openDoc(t, l, "third", "s2")
	l.HideDoc("s1")
	l.Close("d")
	l.Stack("s2").Active = "stale"
	before := l.Clone()
	var filtered []string
	// Docs are kept as members are: a part of the tree keeps its own.
	clean := l.Clean(func(name string) bool {
		filtered = append(filtered, name)
		return name == "f" || name == "first" || name == "third"
	})
	requireEqual(t, filtered, []string{"first", "second", "a", "b", "c", "third", "e", "f"})
	if clean == nil || clean.Focus != "s2" || clean.Stack("s1").Doc != "first" ||
		clean.FocusStack().Doc != "third" || clean.Stack("s3").Active != "f" {
		t.Fatal("cleaning did not repair selections or preserve document stacks")
	}
	requireEqual(t, clean.Docs(), []string{"first", "third"})
	requireDocInvariants(t, clean)
	clean.Stack("s1").Docs[0] = "updated"
	if !Equal(l, before) {
		t.Fatal("cleaning shared or mutated the input")
	}
	stripped := l.StripDocs()
	for _, tc := range []struct {
		name   string
		mutate func(*Layout)
	}{
		{"duplicate in one stack", func(l *Layout) { l.Stack("s1").Docs[1] = "first" }},
		{"duplicate across stacks", func(l *Layout) { l.Stack("s1").Docs[1] = "third" }},
		{"same stack session", func(l *Layout) { l.Stack("s1").Docs[1] = "a" }},
		{"earlier session", func(l *Layout) { l.Stack("s2").Docs = append(l.Stack("s2").Docs, "a") }},
		{"later session", func(l *Layout) { l.Stack("s1").Docs[1] = "e" }},
		{"document selected in wrong stack", func(l *Layout) { l.Stack("s1").Doc = "third" }},
		{"empty document", func(l *Layout) { l.Stack("s1").Docs[1] = "" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			invalid := l.Clone()
			tc.mutate(invalid)
			if invalid.Clean(func(string) bool {
				t.Fatal("filter called before document validation")
				return false
			}) != nil {
				t.Fatal("invalid documents survived cleaning")
			}
			if !Equal(invalid.StripDocs(), stripped) {
				t.Fatal("discarded documents affected the session projection")
			}
		})
	}
}

func TestCloneEqualAndPlainWithDocs(t *testing.T) {
	l := New([]string{"shell"}, "")
	openDoc(t, l, "notes", "")
	openDoc(t, l, "more", "")
	clone := l.Clone()
	if !Equal(clone, l) || !clone.HideDoc("s1") || Equal(clone, l) || clone.Plain() {
		t.Fatal("equal missed document selection or plain ignored hidden documents")
	}
	clone = l.Clone()
	clone.ReorderDocs("s1", 0, 2)
	if Equal(clone, l) || l.FocusStack().Doc != "more" {
		t.Fatal("equal missed document order or clone shared selection")
	}
	requireEqual(t, l.Docs(), []string{"notes", "more"})
}

func TestStripDocsAndDecode(t *testing.T) {
	l := fixture()
	openDoc(t, l, "keep-for-this-run", "s1")
	openDoc(t, l, "discard-on-save", "s3")
	l.Close("e")
	l.Close("f")
	before := l.Clone()
	want := fixture()
	want.Close("e")
	want.Close("f")
	stripped := l.StripDocs()
	if !Equal(stripped, want) || !Equal(l, before) {
		t.Fatal("strip did not collapse the document-only stack and focus the first survivor")
	}
	stripped.Stack("s1").Members[0] = "updated"
	if !Equal(l, before) {
		t.Fatal("strip shared session data with the input")
	}
	raw, err := json.Marshal(l)
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{`"doc"`, `"docs"`, "keep-for-this-run", "discard-on-save"} {
		if strings.Contains(string(raw), value) {
			t.Fatalf("%q was serialized in %s", value, raw)
		}
	}
	if !Equal(Decode(raw), want) {
		t.Fatalf("decode did not return the session layout: %s", raw)
	}
	only := &Layout{}
	openDoc(t, only, "ephemeral", "")
	raw, err = json.Marshal(only)
	if err != nil || only.StripDocs() != nil || Decode(raw) != nil || only.FocusStack().Doc != "ephemeral" {
		t.Fatalf("document-only layout did not project to nil: %s, %v", raw, err)
	}
}

// TestCloseGoesBack: a stack losing the tab it shows, closed or moved away, shows
// the one it showed last of those left, a session's or a doc's, and goes by place
// only with none of them shown (DESIGN §2.3).
func TestCloseGoesBack(t *testing.T) {
	type stack struct{ active, doc string }
	for _, tc := range []struct {
		what  string
		was   stack
		seen  []string // shown in this order, the last as it is now
		op    func(l *Layout) bool
		want  stack
		focus string
	}{
		{"from a to c, back to a", stack{"c", ""}, []string{"a", "c"},
			func(l *Layout) bool { return l.Close("c") }, stack{"a", ""}, "s1"},
		{"none left shown: by place", stack{"b", ""}, []string{"b"},
			func(l *Layout) bool { return l.Close("b") }, stack{"c", ""}, "s1"},
		{"a session back to a doc", stack{"b", ""}, []string{"a", "x", "b"},
			func(l *Layout) bool { return l.Close("b") }, stack{"a", "x"}, "s1"},
		{"a doc back to a session", stack{"b", "y"}, []string{"x", "b", "y"},
			func(l *Layout) bool { return l.CloseDoc("y") }, stack{"b", ""}, "s1"},
		{"a doc back to another session", stack{"b", "y"}, []string{"c", "y"},
			func(l *Layout) bool { return l.CloseDoc("y") }, stack{"c", ""}, "s1"},
		{"a doc back to a doc", stack{"a", "y"}, []string{"a", "x", "y"},
			func(l *Layout) bool { return l.CloseDoc("y") }, stack{"a", "x"}, "s1"},
		{"a doc, none left shown: the nearest doc", stack{"a", "x"}, []string{"x"},
			func(l *Layout) bool { return l.CloseDoc("x") }, stack{"a", "y"}, "s1"},
		{"the session under a doc: the doc stays", stack{"b", "x"}, []string{"c", "b", "x"},
			func(l *Layout) bool { return l.Close("b") }, stack{"c", "x"}, "s1"},
		{"a tab not shown: what shows stays", stack{"a", ""}, []string{"c", "a"},
			func(l *Layout) bool { return l.Close("c") }, stack{"a", ""}, "s1"},
		{"split away", stack{"c", ""}, []string{"a", "c"},
			func(l *Layout) bool { _, ok := l.Split("c", "s1", Right); return ok }, stack{"a", ""}, "s2"},
		{"a doc split away", stack{"a", "y"}, []string{"x", "a", "y"},
			func(l *Layout) bool { _, ok := l.SplitDoc("y", "s1", Right); return ok }, stack{"a", ""}, "s2"},
	} {
		t.Run(tc.what, func(t *testing.T) {
			l := New([]string{"a", "b", "c"}, tc.was.active)
			s := l.FocusStack()
			s.Docs, s.Doc = []string{"x", "y"}, tc.was.doc
			l.Seen = map[string]uint64{}
			for i, k := range tc.seen {
				l.Seen[k] = uint64(i + 1)
			}
			if !tc.op(l) {
				t.Fatal("refused")
			}
			requireDocInvariants(t, l)
			s = l.Stack("s1")
			if got := (stack{s.Active, s.Doc}); got != tc.want || l.Focus != tc.focus {
				t.Fatalf("shows %+v, focus %q; want %+v, %q", got, l.Focus, tc.want, tc.focus)
			}
		})
	}
	// Moved into another stack, which shows it: the one it left goes back.
	l := fixture()
	l.Stack("s1").Active = "c"
	l.Seen = map[string]uint64{"a": 1, "c": 2}
	if !l.Move("c", "s2", 0) || l.Stack("s1").Active != "a" || l.Stack("s2").Active != "c" {
		t.Fatalf("moved: s1 shows %q, s2 %q", l.Stack("s1").Active, l.Stack("s2").Active)
	}
	if c := l.Clone(); c.Seen["a"] != 1 || !Equal(c, &Layout{Root: c.Root, Focus: c.Focus}) {
		t.Fatal("a copy does not share Seen, or Equal compares it")
	}
}
