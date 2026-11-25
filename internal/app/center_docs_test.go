package app

import (
	"slices"
	"testing"
	"time"

	"phroura/internal/localstate"
	"phroura/internal/panes"
	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

func TestDocumentOpenPlacement(t *testing.T) {
	for _, where := range []string{view.OpenInCenter, view.OpenInRight} {
		t.Run(where, func(t *testing.T) {
			a, p, _ := fileApp(t, &fileServer{data: map[string][]byte{"/project/a.txt": []byte("content")}})
			a.m.RestoreTabs(nil, []string{"one"}, "one")
			a.m.Settings.OpenIn = where
			a.do(view.Action{Kind: view.DoOpenPath, Path: "/project/a.txt"})
			until(t, p.drain, func() bool { return len(a.rightTabs) != 0 })
			if a.m.OpenAsk != nil {
				t.Fatal("fixed preference asked")
			}
			if where == view.OpenInCenter {
				if len(a.m.Docs.Tabs) != 1 || !a.m.DocOpen(a.m.Docs.Tabs[0].ID) || a.m.Docs.Chosen != -1 || len(a.m.Right.Tabs) != 0 {
					t.Fatalf("center %+v, right %+v", a.m.Docs, a.m.Right)
				}
			} else if len(a.m.Docs.Tabs) != 0 || len(a.m.Right.Tabs) != 1 || a.m.Right.Chosen != 0 {
				t.Fatalf("center %+v, right %+v", a.m.Docs, a.m.Right)
			}
		})
	}
}

func TestDocumentOpenAskAnswers(t *testing.T) {
	for _, answer := range []string{view.OpenInRight, view.OpenInCenter, ""} {
		t.Run(answer, func(t *testing.T) {
			a, p, _ := fileApp(t, &fileServer{data: map[string][]byte{"/first": {}, "/second": {}}})
			a.m.RestoreTabs(nil, []string{"one"}, "one")
			a.m.Settings.OpenIn = view.OpenInAsk
			open := func(name string) int {
				t.Helper()
				a.do(view.Action{Kind: view.DoOpenPath, Path: "/" + name})
				until(t, p.drain, func() bool { return a.m.OpenAsk != nil && a.m.OpenAsk.Title == name })
				if len(a.rightTabs) != 0 {
					t.Fatal("file opened before the answer")
				}
				return a.m.OpenAsk.ID
			}
			old, current := open("first"), open("second")
			a.do(view.Action{Kind: view.DoOpenWhere, Item: old, Name: view.OpenInCenter})
			if old == current || a.m.OpenAsk == nil || a.m.OpenAsk.ID != current || len(a.rightTabs) != 0 {
				t.Fatal("replaced answer affected the current request")
			}
			a.m.OpenAsk = nil // The view clears the menu before dispatch.
			a.do(view.Action{Kind: view.DoOpenWhere, Item: current, Name: answer})
			a.do(view.Action{Kind: view.DoOpenWhere, Item: current, Name: view.OpenInRight})
			switch answer {
			case view.OpenInRight:
				if a.fileIn("one", "/second") == nil || len(a.rightTabs) != 1 {
					t.Fatal("right answer did not open the requested file")
				}
			case view.OpenInCenter:
				tab := a.fileIn(centerOwner, "/second")
				if tab == nil || !a.m.DocOpen(tab.id) || len(a.rightTabs) != 1 {
					t.Fatal("center answer did not open the requested file")
				}
			default:
				if len(a.rightTabs) != 0 {
					t.Fatal("cancellation opened a file")
				}
			}
		})
	}
}

func TestDocumentOpenAskFallsBackAfterStat(t *testing.T) {
	a, p, _ := fileApp(t, &fileServer{data: map[string][]byte{"/slow": {}}})
	a.m.RestoreTabs(nil, []string{"one"}, "one")
	a.m.Settings.OpenIn = view.OpenInAsk
	now := time.Unix(1, 0)
	a.now = func() time.Time { return now }
	a.do(view.Action{Kind: view.DoOpenPath, Path: "/slow"})
	a.workers.Wait()
	now = now.Add(2*time.Second + time.Millisecond)
	p.drain()
	if a.m.OpenAsk != nil || a.fileIn("one", "/slow") == nil || len(a.m.Docs.Tabs) != 0 {
		t.Fatal("late stat did not use the right pane")
	}
}

func TestDocumentOpenAskIsSharedByServers(t *testing.T) {
	s, p := testShell(t, shellOptions(t))
	first, second := connectTwo(t, s, p)
	first.openFile("one", "/first", 0, true)
	if first.m.OpenAsk == nil {
		t.Fatal("first server did not ask")
	}
	old := first.m.OpenAsk.ID
	second.openFile("two", "/second", 0, true)
	if first.m.OpenAsk != nil || second.m.OpenAsk == nil || second.m.OpenAsk.ID == old {
		t.Fatal("each server kept its own question or reused the same ID")
	}
	first.m.Do(view.Action{Kind: view.DoOpenWhere, Item: old, Name: view.OpenInCenter})
	if len(first.m.Docs.Tabs) != 0 {
		t.Fatal("a superseded question opened a document")
	}
}

func TestDocumentOpenFromBrowserUsesExplicitPlacement(t *testing.T) {
	a, p, _, browse, root := writeFixture(t, nil)
	a.m.RestoreTabs(nil, []string{"one"}, "one")
	a.m.Settings.OpenIn = view.OpenInCenter
	right := root + "/a.txt"
	a.do(view.Action{Kind: view.DoBrowseOpen, Tab: browse.id, Path: right, Name: view.OpenInRight})
	until(t, p.drain, func() bool { return a.fileIn("one", right) != nil })
	a.m.Settings.OpenIn = view.OpenInAsk
	center := root + "/b.txt"
	a.do(view.Action{Kind: view.DoBrowseOpen, Tab: browse.id, Path: center, Name: view.OpenInCenter})
	until(t, p.drain, func() bool { return len(a.m.Docs.Tabs) != 0 })
	if a.fileIn(centerOwner, center) == nil || !a.m.DocOpen(a.m.Docs.Tabs[0].ID) || a.m.OpenAsk != nil {
		t.Fatal("explicit placement ignored or asked")
	}
	a.openFile("one", right, 0, true)
	a.openFile("one", center, 0, true)
	if len(a.rightTabs) != 3 || a.m.OpenAsk != nil {
		t.Fatal("reopening visible documents asked or registered another tab")
	}
}

func TestDocumentOpenPathCanUseSourceAfterSessionEnds(t *testing.T) {
	a, p, _ := diffFixtureFiles(t, &diffServe{}, &fileServer{data: map[string][]byte{
		"/project/readme.md": {}, "/project/notes.md": {},
	}})
	a.m.RestoreTabs(nil, []string{"one", "two"}, "one")
	a.m.Settings.OpenIn = view.OpenInCenter
	a.openFile("one", "/project/readme.md", 0, true)
	source := a.fileIn(centerOwner, "/project/readme.md")
	if source == nil || source.file.Root != "/project" {
		t.Fatal("source did not retain its root")
	}
	a.dropSession("one")
	a.do(view.Action{Kind: view.DoOpenPath, Path: "/project/notes.md", Tab: source.id})
	until(t, p.drain, func() bool { return len(a.m.Docs.Tabs) == 2 })
	tab := a.fileIn(centerOwner, "/project/notes.md")
	if tab == nil || tab.session != "one" || tab.file.Root != source.file.Root || !a.m.DocOpen(tab.id) {
		t.Fatal("relative file link lost its opening document's context")
	}
}

// TestDocumentLinkToRightGoesToShownIsland: a link of a doc of the center the
// user opens in the right island goes to the island in sight, the shown
// session's, not to that of the session that opened the doc.
func TestDocumentLinkToRightGoesToShownIsland(t *testing.T) {
	a, p, _ := diffFixtureFiles(t, &diffServe{}, &fileServer{data: map[string][]byte{
		"/project/readme.md": {}, "/project/notes.md": {},
	}})
	a.m.RestoreTabs(nil, []string{"one", "two"}, "one")
	a.m.Settings.OpenIn = view.OpenInCenter
	a.openFile("one", "/project/readme.md", 0, true)
	source := a.fileIn(centerOwner, "/project/readme.md")
	if source == nil {
		t.Fatal("no doc")
	}
	a.m.ShowTab("two")
	a.AfterFrame()
	if a.m.Shown != "two" {
		t.Fatalf("shown %q", a.m.Shown)
	}
	a.m.Settings.OpenIn = view.OpenInRight
	a.do(view.Action{Kind: view.DoOpenPath, Path: "/project/notes.md", Tab: source.id})
	until(t, p.drain, func() bool { return a.fileIn("two", "/project/notes.md") != nil })
	if a.fileIn("one", "/project/notes.md") != nil {
		t.Fatal("the link went to the opener's island")
	}
}

func TestAgentDocumentsDoNotTakeOver(t *testing.T) {
	f := &diffServe{result: proto.GitChangesResult{Root: "/project"}}
	a, p, c := diffFixtureFiles(t, f, &fileServer{data: map[string][]byte{
		"/project/a.txt": []byte("one\ntwo\n"), "/project/b.txt": {},
	}})
	layout := panes.New([]string{"one", "two"}, "one")
	layout.Split("two", layout.Focus, panes.Right)
	layout.Activate(layout.StackOf("one").ID, "one")
	a.m.RestoreTabs(layout, []string{"one", "two"}, "one")
	a.m.Settings.OpenIn = view.OpenInCenter
	a.openFile("one", "/project/a.txt", 0, true)
	tab := a.fileIn(centerOwner, "/project/a.txt")
	if tab == nil {
		t.Fatal("file missing from center")
	}
	until(t, p.drain, func() bool { return tab.file.State == view.FileLoaded })
	a.do(view.Action{Kind: view.DoFileEdit, Tab: tab.id})
	typed(tab, "unsaved\n")
	tab.file.Line, tab.file.Column, tab.file.Target = 1, 5, false
	a.m.ActivateTab(a.m.StackIDOf("two"), "two")
	a.AfterFrame()
	before := a.m.Layout.Clone()
	if a.m.FocusStackID() != a.m.StackIDOf("two") || a.m.Shown != "two" {
		t.Fatal("fixture did not focus the second session")
	}
	owner := &proto.SessionInfo{Name: "two"}
	opener := connectionFiles{a, c}
	awaitAgentFile(t, p, func() error {
		line, column := 2, 3
		return opener.ShowFile(t.Context(), proto.FileOpenParams{Path: tab.file.Path, Line: &line, Column: &column}, proto.Origin{}, owner)
	})
	if len(a.m.Docs.Tabs) != 1 || len(a.m.Right.Tabs) != 0 || a.rightTabs[tab.id] != tab ||
		tab.file.Line != 1 || tab.file.Column != 5 || tab.file.Target || !tab.file.Dirty() {
		t.Fatal("agent did not reuse the edited document without moving its caret")
	}
	awaitAgentFile(t, p, func() error {
		return opener.ShowFile(t.Context(), proto.FileOpenParams{Path: "/project/b.txt"}, proto.Origin{}, owner)
	})
	awaitAgentFile(t, p, func() error {
		_, err := opener.ShowDiff(t.Context(), proto.DiffOpenParams{Repo: "/project"}, proto.Origin{}, owner)
		return err
	})
	if !panes.Equal(before, a.m.Layout) || len(a.m.Docs.Tabs) != 1 || a.m.Right.Chosen != -1 ||
		a.fileIn("two", "/project/b.txt") == nil || a.diffIn("two", "/project") == nil {
		t.Fatal("agent opens changed focus or used the center")
	}
	a.m.Settings.OpenIn = view.OpenInAsk
	a.openFile("two", tab.file.Path, 0, true)
	if a.m.OpenAsk != nil || len(a.rightTabs) != 3 || a.m.FocusStackID() != a.m.StackIDOf("one") || a.rightTabs[tab.id] != tab {
		t.Fatal("user did not show the existing document in its group")
	}
}

func TestGitTabStaysRightAcrossOpenSettings(t *testing.T) {
	f := &diffServe{result: proto.GitChangesResult{Root: "/project"}}
	a, p, _ := diffFixture(t, f)
	a.m.RestoreTabs(nil, []string{"one"}, "one")
	for _, where := range []string{view.OpenInCenter, view.OpenInAsk, view.OpenInRight} {
		a.m.Settings.OpenIn = where
		a.do(view.Action{Kind: view.DoOpenChanges, Dir: "/project"})
		tab := awaitDiff(t, a, p, "one")
		a.do(view.Action{Kind: view.DoOpenChanges, Dir: "/project/sub"})
		until(t, p.drain, func() bool { return len(a.m.Right.Tabs) == 1 })
		a.do(view.Action{Kind: view.DoTabToCenter, Tab: tab.id})
		if a.m.DocOpen(tab.id) || len(a.m.Docs.Tabs) != 0 || a.m.OpenAsk != nil ||
			tab.owner != "one" || a.rightTabs[tab.id] != tab || chosenRightTab(a) != tab.id {
			t.Fatalf("Git tab did not stay in the session's right pane for %q", where)
		}
		a.do(view.Action{Kind: view.DoCloseTab, Tab: tab.id})
	}
}

func TestDocumentMovePreservesResourceAndSession(t *testing.T) {
	a, p, _, tab, _ := editFixture(t, "text\n")
	a.m.RestoreTabs(nil, []string{"one", "two"}, "one")
	a.do(view.Action{Kind: view.DoFileEdit, Tab: tab.id})
	typed(tab, "unsaved\n")
	generation, order := tab.generation, tab.order
	a.do(view.Action{Kind: view.DoTabToCenter, Tab: tab.id})
	if tab.session != "one" || tab.owner != centerOwner || a.fileIn("one", tab.file.Path) != nil || !a.m.DocOpen(tab.id) || a.rightTabs[tab.id] != tab {
		t.Fatal("move to center changed the registration or lost the source session")
	}
	a.renameView("one", "renamed")
	if tab.session != "renamed" || !a.m.DocOpen(tab.id) {
		t.Fatal("session rename lost the document's origin")
	}
	a.m.ActivateTab(a.m.StackIDOf("two"), "two")
	a.m.Panes.RightHidden = true
	a.do(view.Action{Kind: view.DoTabToRight, Tab: tab.id})
	p.drain()
	if tab.owner != "two" || tab.session != "" || a.m.DocOpen(tab.id) || len(a.m.Docs.Tabs) != 0 ||
		a.rightTabs[tab.id] != tab || a.m.Right.Chosen != 0 || a.m.Right.Tabs[0].ID != tab.id ||
		a.m.Panes.RightHidden || tab.generation != generation || tab.order != order || !tab.file.Dirty() {
		t.Fatal("move to right changed the registration, contents or selection")
	}
}

func TestDocumentMoveReusesExistingCenterDocument(t *testing.T) {
	a, p, _ := fileApp(t, &fileServer{data: map[string][]byte{"/picture.png": {}}})
	a.m.RestoreTabs(nil, []string{"one", "two"}, "one")
	a.openFile("one", "/picture.png", 0, true)
	a.openFile("two", "/picture.png", 0, true)
	first, second := a.fileIn("one", "/picture.png"), a.fileIn("two", "/picture.png")
	if first == nil || second == nil || first.image == nil || second.image == nil {
		t.Fatal("fixture did not open both images")
	}
	a.do(view.Action{Kind: view.DoTabToCenter, Tab: first.id})
	a.m.ActivateTab(a.m.StackIDOf("two"), "two")
	a.do(view.Action{Kind: view.DoTabToCenter, Tab: second.id})
	p.drain()
	if len(a.m.Docs.Tabs) != 1 || !a.m.DocOpen(first.id) || first.owner != centerOwner ||
		second.owner != "two" || a.fileIn("two", second.file.Path) != second || a.rightTabs[second.id] != second {
		t.Fatal("move duplicated the document or removed the right tab")
	}
}

func TestDocumentSurvivesSessionAndAsksOnDisconnect(t *testing.T) {
	s, p := testShell(t, shellOptions(t))
	a, _, _, tab, _ := editFixture(t, "text\n")
	a.o.Platform = p
	adopt(s, a)
	a.m.RestoreTabs(nil, []string{"one"}, "one")
	a.do(view.Action{Kind: view.DoFileEdit, Tab: tab.id})
	typed(tab, "unsaved\n")
	a.do(view.Action{Kind: view.DoTabToCenter, Tab: tab.id})
	a.do(view.Action{Kind: view.DoDetach, Session: "one"})
	a.dropSession("one")
	if a.m.Shown != "" || !a.m.DocOpen(tab.id) || a.rightTabs[tab.id] != tab || !tab.file.Dirty() {
		t.Fatal("detach or session end closed the document")
	}
	a.do(view.Action{Kind: view.DoTabToRight, Tab: tab.id})
	if a.rightTabs[tab.id] != tab || tab.owner != centerOwner {
		t.Fatal("moved the document when no session was shown")
	}
	a.m.Settings.CloseAction = view.CloseQuit
	if s.BeforeClose() || a.m.Unsaved == nil || !a.m.Unsaved.Open {
		t.Fatal("window close missed unsaved document")
	}
	a.m.Unsaved.Open = false
	s.doFrom(a, view.Action{Kind: view.DoDisconnectServer})
	if s.app != a || a.m.Unsaved == nil || !a.m.Unsaved.Open || !tab.file.Dirty() {
		t.Fatal("server disconnected without asking about the document")
	}
	a.do(view.Action{Kind: view.DoUnsavedDiscard})
	if s.app != nil || a.rightTabs[tab.id] != nil || len(a.m.Docs.Tabs) != 0 {
		t.Fatal("disconnect did not clear the document")
	}
}

func TestDocumentTabMemoryStripsDocumentStacks(t *testing.T) {
	a, _, _ := fileApp(t, &fileServer{})
	l := appPaneLayout()
	a.m.RestoreTabs(l, l.Members(), "two")
	a.m.Settings.OpenIn = view.OpenInCenter
	a.openFile("two", "/document", 0, true)
	layout := a.m.Layout
	if docs := layout.Docs(); len(docs) != 1 {
		t.Fatal("document missing from the live tree")
	} else if _, ok := layout.SplitDoc(docs[0], layout.Focus, panes.Right); !ok {
		t.Fatal("could not construct a document-only stack")
	}
	var saved localstate.Tabs
	a.tabsReady = true
	a.o.TabsChanged = func(tabs localstate.Tabs) { saved = tabs }
	a.syncTabMemory()
	if saved.Panes == nil || len(saved.Panes.Docs()) != 0 || len(saved.Panes.Stacks()) != 2 ||
		!slices.Equal(saved.Sessions, l.Members()) || len(layout.Docs()) != 1 || len(layout.Stacks()) != 3 {
		t.Fatal("persistence retained documents or changed the live tree")
	}
}
