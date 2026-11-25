package app

import (
	"context"
	"slices"
	"testing"
	"time"

	"phroura/internal/chanb"
	"phroura/internal/panes"
	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

func openChangeForTest(t *testing.T, a *App, tab *diffTab, file string, staged bool, item int) *changeDoc {
	t.Helper()
	a.do(view.Action{Kind: view.DoChangeOpen, Tab: tab.id, Path: file, On: staged, Item: item})
	if len(a.m.Docs.Tabs) == 0 {
		t.Fatal("no change document")
	}
	doc, ok := a.rightTabs[a.m.Docs.Tabs[len(a.m.Docs.Tabs)-1].ID].(*changeDoc)
	if !ok || doc.change.File.Path != file || doc.change.File.Staged != staged {
		t.Fatalf("unexpected document: %+v", doc)
	}
	return doc
}

func TestChangeDocOpensOnceAndKeepsListFocus(t *testing.T) {
	f := &diffServe{versions: map[string]proto.GitFileVersionsResult{"b": {
		Old: textPointer("old\n"), New: textPointer("new\n"), OldID: "o1", NewID: "n1", Hunks: true,
	}}}
	a, p, _, tab := gitWriteFixture(t, f)
	layout := panes.New([]string{"one", "two"}, "one")
	layout.Split("two", layout.Focus, panes.Right)
	layout.Activate(layout.StackOf("one").ID, "one")
	a.m.RestoreTabs(layout, []string{"one", "two"}, "one")
	a.m.Settings.OpenIn = view.OpenInCenter
	tab.auto = true
	doc := openChangeForTest(t, a, tab, "b", false, 0)
	ch := doc.change
	until(t, p.drain, func() bool { return ch.Body.State == view.FileLoaded })
	model := a.m.Docs.Tabs[0]
	if model.Kind != view.TabChange || model.Title != "b" || model.Change != ch ||
		doc.owner != centerOwner || doc.session != "one" || doc.git != tab || ch.Git != tab.diff || tab.auto ||
		ch.Repo != "/project" || ch.File != entry(tab.diff, "b", false) || ch.Turn || ch.Commit != "" || ch.Base != "" || ch.Fork ||
		!ch.Split || !ch.Write || ch.Gone || ch.Body.Code.New.String() != "new\n" ||
		!ch.Body.Hunks || ch.Body.OldID != "o1" || ch.Body.NewID != "n1" || !a.m.DocOpen(doc.id) {
		t.Fatalf("document %+v, body %+v, tab %+v", ch, ch.Body, model)
	}
	_, reads, _ := f.calls()
	if got := reads[len(reads)-1]; got != (proto.GitFileVersionsParams{Repo: "/project", Path: "b", Base: "HEAD", Split: true}) {
		t.Fatalf("file versions requested with %+v", got)
	}
	one, two := a.m.StackIDOf("one"), a.m.StackIDOf("two")
	a.m.ActivateTab(one, "one") // Put the document behind its session.
	a.m.ActivateTab(two, "two")
	openChangeForTest(t, a, tab, "b", false, 0)
	if len(a.m.Docs.Tabs) != 1 || a.m.FocusStackID() != two || a.m.Shown != "two" || a.m.Layout.Stack(one).Doc == "" {
		t.Fatal("revealing the document did not keep the other group focused")
	}
	openChangeForTest(t, a, tab, "b", false, 1)
	if len(a.m.Docs.Tabs) != 1 || a.m.FocusStackID() != one || a.m.Shown != "one" {
		t.Fatal("opening the existing document did not focus its group")
	}
	a.do(view.Action{Kind: view.DoTabToRight, Tab: doc.id})
	a.do(view.Action{Kind: view.DoChangeOpen, Tab: tab.id, Path: "b", On: true})
	if len(a.m.Docs.Tabs) != 1 || !a.m.DocOpen(doc.id) {
		t.Fatal("moving the document or selecting a missing group changed placement")
	}
}

func TestChangeDocClosesWithGitTab(t *testing.T) {
	for _, how := range []string{"close", "worktree", "session"} {
		t.Run(how, func(t *testing.T) {
			f := &diffServe{worktrees: func(string) (proto.GitWorktreesResult, error) {
				return listing("/project", worktree("/project", 1, ""), worktree("/other", 1, "")), nil
			}}
			a, p, _, tab := gitWriteFixture(t, f)
			a.m.RestoreTabs(nil, []string{"one"}, "one")
			doc := openChangeForTest(t, a, tab, "b", false, 0)
			switch how {
			case "close":
				a.do(view.Action{Kind: view.DoCloseTab, Tab: tab.id})
			case "worktree":
				a.do(view.Action{Kind: view.DoDiffWorktree, Tab: tab.id, Path: "/other"})
				if tab.requestRepo != "/other" || a.rightTabs[tab.id] != tab {
					t.Fatal("Git tab did not turn to the other worktree")
				}
			case "session":
				a.dropSession("one")
			}
			a.workers.Wait()
			p.drain()
			if a.rightTabs[doc.id] != nil || a.m.DocOpen(doc.id) || len(a.m.Docs.Tabs) != 0 {
				t.Fatal("the Git tab's document remained open")
			}
		})
	}
}

func TestChangeDocRefreshesRenamedFileAndRecovers(t *testing.T) {
	before := proto.GitChange{Path: "b", Status: "R", OldPath: textPointer("old-b"), Additions: 2, Deletions: 1}
	staged := change("a", true, 1)
	listed := func(entries ...proto.GitChange) proto.GitChangesResult {
		return proto.GitChangesResult{Root: "/project", Files: append([]proto.GitChange{staged}, entries...)}
	}
	f := &diffServe{result: listed(before), versions: map[string]proto.GitFileVersionsResult{"b": {New: textPointer("before")}}}
	a, p, c, tab := gitWriteFixture(t, f)
	doc := openChangeForTest(t, a, tab, "b", false, 0)
	ch := doc.change
	until(t, p.drain, func() bool { return ch.Body.State == view.FileLoaded })
	var watch string
	until(t, p.drain, func() bool {
		for _, w := range c.watches {
			if w.dir == "/project" && w.recursive && w.id != "" {
				watch = w.id
				return true
			}
		}
		return false
	})
	now := a.now()
	a.now = func() time.Time { return now }
	event := func(p string) {
		now = tab.next
		a.dispatchFS(c, chanb.FSEvent{Watch: watch, Paths: []string{p}})
	}
	gate := make(chan struct{})
	defer func() {
		if gate != nil {
			close(gate)
		}
	}()
	f.mu.Lock()
	f.versions["b"] = proto.GitFileVersionsResult{New: textPointer("after")}
	f.versionsGate = gate
	f.mu.Unlock()
	after := before
	after.Additions, after.Deletions = 7, 3
	f.setResult(listed(after), nil)
	_, reads, _ := f.calls()
	event("old-b")
	until(t, p.drain, func() bool {
		_, recent, _ := f.calls()
		return len(recent) > len(reads)
	})
	if ch.Body.State != view.FileLoaded || ch.Body.Code.New.String() != "before" ||
		ch.File.Added != 7 || ch.File.Removed != 3 || ch.File.Old != "old-b" {
		t.Fatalf("refresh replaced the previous body early or lost metadata: %+v", ch)
	}
	f.mu.Lock()
	f.versionsGate = nil
	f.mu.Unlock()
	close(gate)
	gate = nil
	until(t, p.drain, func() bool { return ch.Body.Code.New.String() == "after" })

	f.setResult(listed(), nil)
	event("b")
	until(t, p.drain, func() bool { return ch.Gone })
	f.setResult(listed(change("b", false, 8)), nil)
	f.mu.Lock()
	f.versions["b"] = proto.GitFileVersionsResult{New: textPointer("returned")}
	f.mu.Unlock()
	event("unrelated")
	until(t, p.drain, func() bool { return !ch.Gone && ch.Body.Code.New.String() == "returned" })
	if ch.File.Status != 'M' || ch.File.Added != 8 || !a.m.DocOpen(doc.id) {
		t.Fatal("restored document did not follow the new entry")
	}
}

func TestChangeDocHunkWritesUsingItsOwnVersions(t *testing.T) {
	f := &diffServe{versions: map[string]proto.GitFileVersionsResult{
		"a": {OldID: "a-old", NewID: "a-new", Hunks: true},
		"b": {OldID: "b-old", NewID: "b-new", Hunks: true},
	}}
	a, p, _, tab := gitWriteFixture(t, f)
	doc := openChangeForTest(t, a, tab, "b", false, 0)
	ch := doc.change
	until(t, p.drain, func() bool { return ch.Body.Hunks })
	h := &view.GitHunkRef{Op: proto.GitRunStage, OldEnd: 1, NewEnd: 1, OldID: "b-old", NewID: "b-new"}
	act := view.Action{Kind: view.DoGitHunk, Tab: doc.id, Dir: ch.Repo, Path: ch.File.Path, Hunk: h}
	ch.Gone = true
	a.do(act)
	ch.Gone = false
	h.NewID = "a-new"
	a.do(act)
	h.NewID, h.Op = "b-new", proto.GitRunUnstage
	a.do(act)
	if tab.diff.Job != nil {
		t.Fatal("accepted a gone, stale, or wrong-group hunk")
	}
	h.Op = proto.GitRunStage
	a.do(act)
	if ch.Git.Job == nil || ch.Git.Job != tab.diff.Job || ch.Git.Job.State != view.GitJobRunning || tab.diff.Body.NewID != "a-new" {
		t.Fatal("write did not run on the owning Git tab independently of its selection")
	}
	a.do(act) // The owning tab has one job in flight.
	until(t, p.drain, func() bool { return tab.write.job == "gj_1" })
	runs, _ := f.gitCalls()
	if len(runs) != 1 {
		t.Fatalf("ran %d writes", len(runs))
	}
	r := runs[0]
	if r.Repo != "/project" || r.Path != "b" || r.Op != proto.GitRunStage || r.Hunk == nil || *r.Hunk != (proto.GitHunk{OldEnd: 1, NewEnd: 1}) ||
		r.Versions == nil || *r.Versions != (proto.GitVersions{Old: "b-old", New: "b-new"}) {
		t.Fatalf("write requested %+v", r)
	}
}

func TestChangeDocsAgentAndAutoStayRight(t *testing.T) {
	for _, agent := range []bool{true, false} {
		t.Run(map[bool]string{true: "agent", false: "auto"}[agent], func(t *testing.T) {
			f := &diffServe{result: proto.GitChangesResult{Root: "/project", Files: []proto.GitChange{change("b", false, 2)}}}
			a, p, c := diffFixture(t, f)
			a.m.RestoreTabs(nil, []string{"one"}, "one")
			a.m.Settings.OpenIn = view.OpenInCenter
			if agent {
				awaitAgentFile(t, p, func() error {
					_, err := (connectionFiles{a, c}).ShowDiff(t.Context(), proto.DiffOpenParams{Repo: "/project", Path: "b"}, proto.Origin{}, &proto.SessionInfo{Name: "one"})
					return err
				})
			} else {
				a.autoShowChanges(a.autoFor("one"), "/project")
			}
			tab := awaitDiff(t, a, p, "one")
			if a.m.DocOpen(tab.id) || len(a.m.Docs.Tabs) != 0 || a.m.OpenAsk != nil ||
				len(a.m.Right.Tabs) != 1 || a.m.Right.Tabs[0].ID != tab.id || agent && a.m.Right.Chosen >= 0 {
				t.Fatal("automatic or agent open showed a center document")
			}
		})
	}
}

func TestChangeDocOutsideFilePlacement(t *testing.T) {
	for _, placement := range []string{"center", "ask center", "ask right", "ask late", "missing"} {
		t.Run(placement, func(t *testing.T) {
			f := &diffServe{result: proto.GitChangesResult{Root: "/project", Files: []proto.GitChange{
				change("other", false, 1), change("sub/b", true, 1), change("sub/b", false, 2), change("sub/absent/child", false, 1),
			}}}
			a, p, _ := diffFixture(t, f)
			a.m.RestoreTabs(nil, []string{"one"}, "one")
			a.m.Settings.OpenIn = view.OpenInAsk
			if placement == "center" || placement == "missing" {
				a.m.Settings.OpenIn = view.OpenInCenter
			}
			now := time.Unix(100, 0)
			a.now = func() time.Time { return now }
			target := "/project/sub/b"
			if placement == "missing" {
				target = "/project/sub/absent"
			}
			act := view.Action{Kind: view.DoOpenChanges, Dir: "/project/sub", Path: target}
			a.do(act)
			switch placement {
			case "ask late":
				a.workers.Wait()
				now = now.Add(openAskTimeout + time.Millisecond)
				p.drain()
			case "ask center", "ask right":
				until(t, p.drain, func() bool { return a.m.OpenAsk != nil })
				if len(a.m.Right.Tabs) != 0 || len(a.m.Docs.Tabs) != 0 || a.m.OpenAsk.Title != "b" {
					t.Fatal("placement was applied before answering")
				}
				where := view.OpenInCenter
				if placement == "ask right" {
					where = view.OpenInRight
				}
				a.do(view.Action{Kind: view.DoOpenWhere, Item: a.m.OpenAsk.ID, Name: where})
			}
			tab := awaitDiff(t, a, p, "one")
			chosen, _ := selectedDiff(tab.diff)
			want := "sub/b"
			if placement == "missing" {
				want = "sub/absent/child"
			}
			if a.m.OpenAsk != nil || chosen.Path != want || (placement != "missing" && chosen.Staged) || chosenRightTab(a) != tab.id {
				t.Fatalf("wrong Git selection: %+v", chosen)
			}
			if placement != "center" && placement != "ask center" {
				if len(a.m.Docs.Tabs) != 0 {
					t.Fatal("opened a change document without a center answer and exact target")
				}
				return
			}
			if len(a.m.Docs.Tabs) != 1 || a.m.Docs.Tabs[0].Change.File != chosen || !a.m.DocOpen(a.m.Docs.Tabs[0].ID) {
				t.Fatal("center did not open the exact unstaged entry")
			}
			a.m.Settings.OpenIn = view.OpenInAsk
			a.do(act)
			a.workers.Wait()
			p.drain()
			if a.m.OpenAsk != nil || len(a.m.Docs.Tabs) != 1 || len(a.m.Right.Tabs) != 1 {
				t.Fatal("reopening through a subdirectory did not reuse the working-tree document")
			}
		})
	}
}

func TestChangeDocFileViewerAndBrowser(t *testing.T) {
	for _, source := range []string{"viewer", "browser file", "browser directory"} {
		t.Run(source, func(t *testing.T) {
			f := &diffServe{result: proto.GitChangesResult{Root: "/project", Files: []proto.GitChange{
				change("a", false, 1), change("sub/nested/b", false, 2),
			}}}
			a, p, _ := diffFixture(t, f)
			a.m.RestoreTabs(nil, []string{"one"}, "one")
			var act view.Action
			if source == "viewer" {
				a.openFile("one", "/project/sub/nested/b", 0, true)
				act = view.Action{Kind: view.DoFileDiff, Tab: chosenRightTab(a)}
			} else {
				browse := &browseTab{rightTabState: rightTabState{id: "browser", owner: "one"}, browse: &view.Browse{
					Dir: "/project", State: view.BrowseLoaded,
					Subdirs: map[string]*view.BrowseDir{"/project/sub": {State: view.BrowseLoaded, Entries: []view.Entry{{Name: "nested", Dir: true}}}},
				}}
				if err := a.registerRightTab(browse, view.RightTab{ID: browse.id, Kind: view.TabBrowse, Browse: browse.browse}); err != nil {
					t.Fatal(err)
				}
				act = view.Action{Kind: view.DoBrowseChanges, Tab: browse.id, Path: "/project/sub/nested/b"}
				if source == "browser directory" {
					act.Path = "/project/sub/nested"
				}
			}
			a.m.Settings.OpenIn = view.OpenInCenter
			if source == "browser directory" {
				a.m.Settings.OpenIn = view.OpenInAsk
			}
			a.do(act)
			tab := awaitDiff(t, a, p, "one")
			file, _ := selectedDiff(tab.diff)
			if file.Path != "sub/nested/b" || a.m.OpenAsk != nil || chosenRightTab(a) != tab.id {
				t.Fatalf("wrong Git tab or selection: %+v", file)
			}
			if source == "browser directory" {
				if len(a.m.Docs.Tabs) != 0 {
					t.Fatal("directory target opened a document")
				}
			} else if len(a.m.Docs.Tabs) != 1 || a.m.Docs.Tabs[0].Change.File != file {
				t.Fatal("file target did not open the selected change document")
			}
		})
	}
}

func TestChangeDocLatestChatFileUsesTurn(t *testing.T) {
	f := turnServe()
	a, p, _, _ := turnFixture(t, f)
	a.m.RestoreTabs(nil, []string{"one"}, "one")
	a.m.Settings.OpenIn = view.OpenInCenter
	a.do(view.Action{Kind: view.DoOpenChanges, Dir: "/project", Path: "/project/b.go", On: true})
	tab := awaitTurn(t, a, p, true)
	if len(a.m.Docs.Tabs) != 1 {
		t.Fatal("latest Chat file did not open a change document")
	}
	ch := a.m.Docs.Tabs[0].Change
	until(t, p.drain, func() bool { return ch.Body.State == view.FileLoaded })
	if ch.Repo != "/project" || ch.Git != tab.diff || !ch.Turn || ch.Split || ch.Write || ch.Body.Code.Old.String() != "b\n" || ch.Body.Code.New.String() != "b\nc\n" {
		t.Fatalf("latest Chat document %+v", ch)
	}
	a.do(view.Action{Kind: view.DoOpenChanges, Dir: "/project"})
	awaitTurn(t, a, p, false)
	_, turnReads := f.turnCalls()
	if ch.Gone || !ch.Turn || len(turnReads) < 2 ||
		!slices.Equal(turnReads[1].Changes, []proto.ChatTurnChange{{Offset: 220, ToolID: "t2"}, {Offset: 260, ToolID: "t4"}}) {
		t.Fatalf("document lost its turn after the Git tab returned to the working tree: %+v, reads %+v", ch, turnReads)
	}
}

func TestChangeDocKeepsComparisonAndPinsCommit(t *testing.T) {
	f := &diffServe{versions: map[string]proto.GitFileVersionsResult{"b": {New: textPointer("initial")}}}
	a, p, _, tab := gitWriteFixture(t, f)
	tree := openChangeForTest(t, a, tab, "b", false, 0).change
	until(t, p.drain, func() bool { return tree.Body.State == view.FileLoaded })
	a.do(view.Action{Kind: view.DoDiffFork, Tab: tab.id, Name: "main"})
	awaitDiff(t, a, p, "one")
	fork := openChangeForTest(t, a, tab, "b", false, 0).change
	until(t, p.drain, func() bool { return fork.Body.State == view.FileLoaded })
	if len(a.m.Docs.Tabs) != 2 || !tree.Split || fork.Split || fork.Write || fork.Base != "main" || !fork.Fork {
		t.Fatalf("base change did not keep both questions: tree %+v, fork %+v", tree, fork)
	}
	head, base := "1111111111111111111111111111111111111111", "2222222222222222222222222222222222222222"
	f.setResult(proto.GitChangesResult{
		Root: "/project", Compared: &proto.GitCompared{Head: &head, Base: &base}, Files: []proto.GitChange{change("b", false, 1)},
	}, nil)
	a.compareDiff(tab, &view.DiffCompare{Base: "main", Head: "topic"})
	awaitDiff(t, a, p, "one")
	commit := openChangeForTest(t, a, tab, "b", false, 0).change
	until(t, p.drain, func() bool { return commit.Body.State == view.FileLoaded })
	_, reads, _ := f.calls()
	if got := reads[len(reads)-1]; commit.Commit != base+".."+head || commit.Split || commit.Write || got.Head != head || got.Base != base {
		t.Fatalf("commit document %+v read %+v", commit, got)
	}
	f.mu.Lock()
	f.versions["b"] = proto.GitFileVersionsResult{New: textPointer("updated")}
	f.mu.Unlock()
	tab.dirtyAll = true
	a.do(view.Action{Kind: view.DoDiffRetry, Tab: tab.id})
	until(t, p.drain, func() bool {
		return tree.Body.Code.New.String() == "updated" && fork.Body.Code.New.String() == "updated"
	})
	if commit.Body.Code.New.String() != "initial" || tree.Gone || fork.Gone || commit.Gone {
		t.Fatal("a different comparison changed the commit document or marked another question gone")
	}
}

func TestChangeDocReloadsAfterReconnect(t *testing.T) {
	f := &diffServe{versions: map[string]proto.GitFileVersionsResult{"b": {New: textPointer("before")}}}
	a, p, c, tab := gitWriteFixture(t, f)
	doc := openChangeForTest(t, a, tab, "b", false, 0)
	ch := doc.change
	until(t, p.drain, func() bool { return ch.Body.State == view.FileLoaded })
	a.retire(c)
	if !a.m.DocOpen(doc.id) || ch.Body.Code.New.String() != "before" {
		t.Fatal("transient disconnection lost the document or its body")
	}
	f.mu.Lock()
	f.versions["b"] = proto.GitFileVersionsResult{New: textPointer("after")}
	f.mu.Unlock()
	ctx, cancel := context.WithCancel(a.ctx)
	replacement := &connection{ctx: ctx, cancel: cancel}
	a.current = replacement
	a.connections = append(a.connections, replacement)
	a.startServe(replacement, "/helper")
	readyFileServe(t, p, replacement)
	until(t, p.drain, func() bool { return ch.Body.Code.New.String() == "after" })
	if a.rightTabs[doc.id] != doc || doc.git != tab || !a.m.DocOpen(doc.id) {
		t.Fatal("reconnect replaced the change document")
	}
}
