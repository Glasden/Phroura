package view

import (
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"phroura/internal/panes"
	"phroura/internal/ui/locales"
)

// docModel is the main window with README.md in the center, shown over the
// focus stack's session (ADR-0108).
func docModel(t testing.TB, l lang, now time.Time) *Model {
	m := mainModel(t, l, now, false)
	code, hidden := codeState("README.md", readmeMD())
	m.Docs = RightPane{Chosen: -1, Tabs: []RightTab{{ID: "file_9", Kind: TabFile, Title: "README.md", File: &File{
		Path: "/home/dev/atlas-web/README.md", Root: "/home/dev/atlas-web",
		State: FileLoaded, Size: int64(len(readmeMD())), Lang: "Markdown", Code: code, Hidden: hidden, ReadOnly: FileEditable,
	}}}}
	m.OpenDoc("file_9")
	return m
}

var docScreens = []screen{
	{name: "doc-center", w: 1440, h: 900, model: docModel,
		want: func(tx locales.Messages) []string { return []string{"README.md", "Getting started", "ph-atlas-2"} }},
	// The doc parted from its stack, beside the terminal.
	{name: "doc-split", w: 1600, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := docModel(t, l, now)
			m.Panes.RightHidden = true
			// The geometry is not known before the first frame: split the tree.
			if _, ok := m.Layout.SplitDoc(docName("file_9"), m.Layout.Focus, panes.Right); !ok {
				t.Fatal("no split")
			}
			m.syncTabs()
			return m
		},
		want: func(tx locales.Messages) []string { return []string{"README.md", "Getting started"} }},
	// The question where a file opens, at the pointer.
	{name: "open-ask", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := mainModel(t, l, now, false)
			m.OpenAsk = &OpenAsk{ID: 1, Title: "src/lib/search.ts"}
			return m
		},
		want: func(tx locales.Messages) []string {
			return []string{tx.OpenInRight(), tx.OpenInCenter(), tx.OpenAskRemember()}
		}},
}

func TestDocScreens(t *testing.T) { runScreens(t, docScreens) }

// TestDocNotASession: a doc is in no list of sessions the app reads (ADR-0108
// §1): not Mounted, Shown, VisibleSessions, AttachOrder, nor the tree it keeps.
func TestDocNotASession(t *testing.T) {
	m := mainModel(t, "en", time.Now(), false)
	mounted, shown := slices.Clone(m.Mounted), m.Shown
	m.Docs = RightPane{Chosen: -1, Tabs: []RightTab{{ID: "file_1", Kind: TabFile, Title: "a.go", File: &File{Path: "/a.go"}}}}
	m.OpenDoc("file_1")
	if !m.DocOpen("file_1") || m.Layout == nil {
		t.Fatal("the doc is not in the center")
	}
	if !slices.Equal(m.Mounted, mounted) || m.Shown != shown {
		t.Fatalf("Mounted %v, Shown %q; want %v, %q", m.Mounted, m.Shown, mounted, shown)
	}
	for _, name := range append(m.VisibleSessions(), m.AttachOrder()...) {
		if isDoc(name) {
			t.Fatalf("a doc among the sessions: %q", name)
		}
	}
	if slices.Contains(m.VisibleSessions(), shown) {
		t.Fatal("the session under the doc counts as showing")
	}
	saved := m.Layout.Clean(func(name string) bool { return slices.Contains(mounted, name) })
	if saved != nil && len(saved.Docs()) > 0 {
		t.Fatalf("the tree kept holds docs: %v", saved.Docs())
	}
	// Its session's tab shows the session again; the doc stays.
	m.ActivateTab(m.FocusStackID(), shown)
	if s := m.Layout.FocusStack(); s.Doc != "" || !m.DocOpen("file_1") {
		t.Fatalf("after the session's tab: doc %q, open %v", s.Doc, m.DocOpen("file_1"))
	}
}

// TestDocOnlyStackKeepsShown: the focus going to a stack of docs alone leaves
// the session shown as it was: the right island stays its (ADR-0108 §1).
func TestDocOnlyStackKeepsShown(t *testing.T) {
	m := mainModel(t, "en", time.Now(), false)
	m.Panes.RightHidden = true
	shown := m.Shown
	m.Docs = RightPane{Chosen: -1, Tabs: []RightTab{{ID: "file_1", Kind: TabFile, Title: "a.go", File: &File{Path: "/a.go"}}}}
	m.OpenDoc("file_1")
	l := m.Layout
	id, ok := l.SplitDoc(docName("file_1"), l.Focus, panes.Right)
	if !ok {
		t.Fatal("no split")
	}
	m.syncTabs()
	if l.Focus != id || m.Shown != shown {
		t.Fatalf("focus %q (want %q), Shown %q (want %q)", l.Focus, id, m.Shown, shown)
	}
}

// TestDocPruned: a doc the app takes out of Docs leaves the tree, and the tree,
// as plain as before, goes too.
func TestDocPruned(t *testing.T) {
	tt, m, _ := run(t, func(now time.Time) *Model { return docModel(t, "en", now) })
	tt.Frame()
	if m.Layout == nil || !m.DocOpen("file_9") {
		t.Fatal("no doc")
	}
	m.Docs.Tabs = nil
	tt.Frame()
	if m.DocOpen("file_9") || m.Layout != nil {
		t.Fatalf("the doc stayed: layout %+v", m.Layout)
	}
}

// TestDocTabActions: a doc's tab closes as the user asks, and its menu moves it
// to the right island; a right tab's moves it to the center.
func TestDocTabActions(t *testing.T) {
	var did []Action
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := docModel(t, "en", now)
		m.Do = func(a Action) { did = append(did, a) }
		return m
	})
	tx := locales.In("en")
	tt.Frame()
	if err := tt.RightClick("README.md"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click(tx.DocToRight()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(did) == 0 || did[len(did)-1].Kind != DoTabToRight || did[len(did)-1].Tab != "file_9" {
		t.Fatalf("the menu did %+v", did)
	}
	did = nil
	// Closing it: the doc goes, and the app is told.
	m.closeDoc(docName("file_9"))
	if m.DocOpen("file_9") || len(m.Docs.Tabs) != 0 || len(did) != 1 || did[0].Kind != DoCloseTab {
		t.Fatalf("closing did %+v, docs %v", did, m.Docs.Tabs)
	}
}

// TestDocDirtyAsks: a doc with unsaved changes asks before it closes (ADR-0059).
func TestDocDirtyAsks(t *testing.T) {
	m := docModel(t, "en", time.Now())
	var did []Action
	m.Do = func(a Action) { did = append(did, a) }
	f := m.Docs.Tabs[0].File
	f.Edit = &FileEdit{}
	f.Code.Buffer.Edit(editor.Edit{Text: "x"})
	if !f.Dirty() {
		t.Fatal("the file is not dirty")
	}
	m.closeDoc(docName("file_9"))
	if !m.DocOpen("file_9") || len(did) != 0 || !m.Docs.leave.open {
		t.Fatalf("closed without asking: %+v", did)
	}
}

// TestRightTabToCenter: a right file tab's menu moves it to the center.
func TestRightTabToCenter(t *testing.T) {
	var did []Action
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := fileModel(t, "en", now)
		m.Do = func(a Action) { did = append(did, a) }
		return m
	})
	tx := locales.In("en")
	tt.Frame()
	tb := m.Right.Tabs[m.Right.Chosen]
	if err := tt.RightClick(tabTitle(tx, tb)); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click(tx.TabToCenter()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(did) == 0 || did[len(did)-1].Kind != DoTabToCenter || did[len(did)-1].Tab != tb.ID {
		t.Fatalf("the menu did %+v", did)
	}
}

// TestOpenAskAnswers: the question's items answer it, "Remember" makes the
// choice the setting, and Escape goes without choosing.
func TestOpenAskAnswers(t *testing.T) {
	tx := locales.In("en")
	for _, c := range []struct {
		name     string
		click    string
		remember bool
		want     string
	}{
		{"right", tx.OpenInRight(), false, OpenInRight},
		{"center remembered", tx.OpenInCenter(), true, OpenInCenter},
		{"escape", "", false, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			var did []Action
			tt, m, _ := run(t, func(now time.Time) *Model {
				m := mainModel(t, "en", now, false)
				m.OpenAsk = &OpenAsk{ID: 7, Title: "a.go"}
				m.Do = func(a Action) { did = append(did, a) }
				return m
			})
			tt.Frame()
			if c.remember {
				if err := tt.Click(tx.OpenAskRemember()); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
			}
			if c.click != "" {
				if err := tt.Click(c.click); err != nil {
					t.Fatal(err)
				}
			} else {
				tt.Key(0, ui.KeyEscape)
			}
			tt.Frame()
			if len(did) != 1 || did[0].Kind != DoOpenWhere || did[0].Item != 7 || did[0].Name != c.want {
				t.Fatalf("did %+v", did)
			}
			if m.OpenAsk != nil {
				t.Fatal("the question stays")
			}
			if want := map[bool]string{true: c.want, false: OpenInAsk}[c.remember]; m.Settings.OpenIn != want {
				t.Fatalf("setting %q, want %q", m.Settings.OpenIn, want)
			}
		})
	}
}
