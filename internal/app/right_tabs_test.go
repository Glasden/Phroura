package app

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

type fakeFileTab struct {
	rightTabState
	released int
}

func (tab *fakeFileTab) release(*App) { tab.released++ }

func addFileTab(t *testing.T, a *App, owner, id string, agent bool) *fakeFileTab {
	t.Helper()
	tab := &fakeFileTab{rightTabState: rightTabState{id: id, owner: owner, agent: proto.AgentCodex, dir: "/project", at: a.now()}}
	if err := a.registerRightTab(tab, view.RightTab{ID: id, Kind: view.TabFile, Agent: agent, Title: id}); err != nil {
		t.Fatal(err)
	}
	return tab
}

func newRightTabsApp(t *testing.T) *App {
	t.Helper()
	a := New(Options{Platform: &fakePlatform{}})
	a.m.Shown = "one"
	a.AfterFrame()
	t.Cleanup(func() { a.Shutdown(); a.Teardown(time.Second) })
	return a
}

func TestRightTabCloseAndSessionLifecycle(t *testing.T) {
	a := newRightTabsApp(t)
	closed := addFileTab(t, a, "one", "closed", false)
	keep := addFileTab(t, a, "one", "keep", true)
	background := addFileTab(t, a, "other", "background", true)
	a.m.Right.Chosen = 1
	a.do(view.Action{Kind: view.DoCloseTab, Tab: closed.id})
	a.do(view.Action{Kind: view.DoCloseTab, Tab: closed.id})
	if closed.released != 1 || a.rightTabs[closed.id] != nil || len(a.m.Right.Tabs) != 1 || a.m.Right.Chosen != 0 {
		t.Fatal("closing a file tab did not release it once and preserve selection")
	}
	a.renameView("one", "renamed")
	a.AfterFrame()
	if keep.owner != "renamed" || keep.released != 0 || a.m.Right.Tabs[0].ID != keep.id || a.m.Shown != "renamed" {
		t.Fatal("file tab did not follow the shown session's rename")
	}
	a.renameView("other", "renamed-background")
	if background.owner != "renamed-background" || a.rights["other"] != nil || a.rightPane("renamed-background").Tabs[0].ID != background.id {
		t.Fatal("file tab did not follow a background session's rename")
	}
	a.dropSession("renamed-background")
	if background.released != 1 || keep.released != 0 || a.rightTabs[background.id] != nil {
		t.Fatal("closing a background session released the wrong tabs")
	}
	a.dropSession("renamed")
	if keep.released != 1 || len(a.rightTabs) != 0 || len(a.m.Right.Tabs) != 0 {
		t.Fatal("closing the shown session kept a file tab")
	}
}

// chosenRightTab is the ID of the tab chosen in the shown session's pane.
func chosenRightTab(a *App) string {
	if a.m.Right.Chosen < 0 || a.m.Right.Chosen >= len(a.m.Right.Tabs) {
		return ""
	}
	return a.m.Right.Tabs[a.m.Right.Chosen].ID
}

// TestClosingGoesBackToOpener follows the actions a user takes: a tab opened
// from another goes back to it as it closes, wherever it lies; one opened
// from elsewhere, or whose opener is gone, goes by its place (DESIGN §9.11.1).
func TestClosingGoesBackToOpener(t *testing.T) {
	// A folder and a file beside it, the file chosen.
	fixture := func(t *testing.T) (*App, *fakePlatform, string, string) {
		t.Helper()
		f := &browseServer{dirs: map[string]fileTestList{"/project": {fileTestInfo{name: "b"}, fileTestInfo{name: "c"}, fileTestInfo{name: "d"}}},
			fileServer: fileServer{data: map[string][]byte{"/project/b": []byte("b"), "/project/c": []byte("c"), "/project/d": []byte("d")}}}
		a, p, _ := browseApp(t, f)
		a.openBrowse("one", "/project", "")
		folder := a.browseFor("one")
		until(t, p.drain, func() bool { return folder.browse.State == view.BrowseLoaded })
		a.openFile("one", "/project/b", 0, true)
		return a, p, folder.id, chosenRightTab(a)
	}
	// openInFolder goes to the folder, as a click on its tab does when it is
	// not there yet, opens name as a click on its row does, and is its tab.
	openInFolder := func(t *testing.T, a *App, p *fakePlatform, folder, name string) string {
		t.Helper()
		if chosenRightTab(a) != folder {
			a.m.Right.ForgetOpeners()
			a.m.Right.Chosen = slices.IndexFunc(a.m.Right.Tabs, func(tb view.RightTab) bool { return tb.ID == folder })
		}
		a.do(view.Action{Kind: view.DoBrowseOpen, Tab: folder, Path: "/project/" + name})
		until(t, p.drain, func() bool { return chosenRightTab(a) != folder })
		return chosenRightTab(a)
	}
	closeTab := func(a *App, id string) { a.do(view.Action{Kind: view.DoCloseTab, Tab: id}) }

	t.Run("opened in the folder", func(t *testing.T) {
		a, p, folder, _ := fixture(t)
		c := openInFolder(t, a, p, folder, "c")
		closeTab(a, c)
		if got := chosenRightTab(a); got != folder {
			t.Fatalf("%q chosen, want the folder %q", got, folder)
		}
	})
	t.Run("opened elsewhere", func(t *testing.T) {
		a, _, _, b := fixture(t)
		a.openFile("one", "/project/c", 0, true)
		closeTab(a, chosenRightTab(a))
		if got := chosenRightTab(a); got != b {
			t.Fatalf("%q chosen, want the tab before it %q", got, b)
		}
	})
	t.Run("shown again from the folder", func(t *testing.T) {
		a, p, folder, _ := fixture(t)
		a.openFile("one", "/project/c", 0, true)
		c := chosenRightTab(a)
		if got := openInFolder(t, a, p, folder, "c"); got != c {
			t.Fatalf("%q chosen, want the tab already open %q", got, c)
		}
		closeTab(a, c)
		if got := chosenRightTab(a); got != folder {
			t.Fatalf("%q chosen, want the folder %q", got, folder)
		}
	})
	t.Run("opener closed", func(t *testing.T) {
		a, p, folder, _ := fixture(t)
		a.openFile("one", "/project/d", 0, true)
		d := chosenRightTab(a)
		c := openInFolder(t, a, p, folder, "c")
		closeTab(a, folder)
		if got := chosenRightTab(a); got != c {
			t.Fatalf("closing the opener chose %q, want %q to stay", got, c)
		}
		closeTab(a, c)
		if got := chosenRightTab(a); got != d {
			t.Fatalf("%q chosen, want the tab before it %q", got, d)
		}
	})
	t.Run("another tab closed", func(t *testing.T) {
		a, p, folder, b := fixture(t)
		c := openInFolder(t, a, p, folder, "c")
		closeTab(a, b)
		if got := chosenRightTab(a); got != c {
			t.Fatalf("%q chosen, want %q to stay", got, c)
		}
	})
	t.Run("folder shown from a file", func(t *testing.T) {
		a, _, folder, b := fixture(t)
		a.openFile("one", "/project/c", 0, true)
		c := chosenRightTab(a)
		a.do(view.Action{Kind: view.DoFileReveal, Tab: c})
		if got := chosenRightTab(a); got != folder {
			t.Fatalf("revealing chose %q, want the folder %q", got, folder)
		}
		closeTab(a, folder)
		if got := chosenRightTab(a); got != c {
			t.Fatalf("%q chosen, want the file %q, not its neighbour %q", got, c, b)
		}
	})
}

// TestOpenersForgotten: the user's choosing a tab themselves, by anything but
// opening it from a tab, forgets where all the tabs go back to, so that closing
// one goes by its place; what is not their doing leaves that be (DESIGN
// §9.11.1). The tab strip and the activity's "Show" are the view's, and
// internal/ui/view checks them.
func TestOpenersForgotten(t *testing.T) {
	for _, tc := range []struct {
		what   string
		act    func(t *testing.T, a *App, c string)
		forget bool
	}{
		{"a link to another file", func(_ *testing.T, a *App, _ string) { a.openFile("one", "/project/d", 0, true) }, true},
		{"a link to the same file", func(_ *testing.T, a *App, _ string) { a.openFile("one", "/project/c", 0, true) }, true},
		{"the browser from outside the tabs", func(_ *testing.T, a *App, _ string) { a.openBrowse("one", "/project", "") }, true},
		{"a preview", func(t *testing.T, a *App, _ string) {
			if !a.openUserPreview(previewForPort(30399)) {
				t.Fatal("no preview")
			}
		}, true},
		{"an unassigned tab", func(t *testing.T, a *App, _ string) {
			a.do(view.Action{Kind: view.DoOpenUnowned, Tab: addFileTab(t, a, unownedOwner, "u", true).id})
		}, true},
		{"close others", func(_ *testing.T, a *App, c string) {
			a.m.Right.Tabs[0].Pinned = true // the folder stays
			a.do(view.Action{Kind: view.DoCloseOtherTabs, Tab: c})
		}, true},
		{"an agent's file", func(_ *testing.T, a *App, _ string) { a.openFile("one", "/project/d", 0, false) }, false},
		{"pinning", func(_ *testing.T, a *App, c string) { a.do(view.Action{Kind: view.DoPinTab, Tab: c}) }, false},
		{"closing another tab", func(_ *testing.T, a *App, _ string) {
			a.do(view.Action{Kind: view.DoCloseTab, Tab: a.m.Right.Tabs[1].ID})
		}, false},
		{"switching sessions and back", func(_ *testing.T, a *App, _ string) {
			a.m.Shown = "two"
			a.AfterFrame()
			a.m.Shown = "one"
			a.AfterFrame()
		}, false},
	} {
		t.Run(tc.what, func(t *testing.T) {
			f := &browseServer{dirs: map[string]fileTestList{"/project": {fileTestInfo{name: "b"}, fileTestInfo{name: "c"}, fileTestInfo{name: "d"}}},
				fileServer: fileServer{data: map[string][]byte{"/project/b": []byte("b"), "/project/c": []byte("c"), "/project/d": []byte("d")}}}
			a, p, _ := browseApp(t, f)
			a.openBrowse("one", "/project", "")
			folder := a.browseFor("one")
			until(t, p.drain, func() bool { return folder.browse.State == view.BrowseLoaded })
			a.openFile("one", "/project/b", 0, true)
			a.m.Right.Chosen = 0
			a.do(view.Action{Kind: view.DoBrowseOpen, Tab: folder.id, Path: "/project/c"})
			until(t, p.drain, func() bool { return chosenRightTab(a) != folder.id })
			c := chosenRightTab(a)
			opener := func() string {
				i := slices.IndexFunc(a.m.Right.Tabs, func(tb view.RightTab) bool { return tb.ID == c })
				if i < 0 {
					t.Fatal("the file's tab is gone")
				}
				return a.m.Right.Tabs[i].Opener
			}
			if got := opener(); got != folder.id {
				t.Fatalf("opener %q before, want the folder %q", got, folder.id)
			}
			tc.act(t, a, c)
			want := folder.id
			if tc.forget {
				want = ""
			}
			if got := opener(); got != want {
				t.Fatalf("opener %q after, want %q", got, want)
			}
		})
	}
}

func TestRightTabAgentLimitAcrossKinds(t *testing.T) {
	a := newRightTabsApp(t)
	user := addFileTab(t, a, "one", "user", false)
	var files []*fakeFileTab
	for i := range 5 {
		files = append(files, addFileTab(t, a, "one", fmt.Sprint(i), true))
	}
	a.m.Right.Tabs[1].Pinned = true
	a.m.Right.Chosen = 2
	preview, err := a.newPreview("one", previewForPort(30301), true)
	if err != nil {
		t.Fatal(err)
	}
	if files[2].released != 1 || files[0].released != 0 || files[1].released != 0 || user.released != 0 || len(a.m.Right.Tabs) != 6 {
		t.Fatal("preview did not evict the oldest eligible file tab")
	}
	last := addFileTab(t, a, "one", "last", true)
	if files[3].released != 1 || last.released != 0 || a.previewTab(preview.id) != preview {
		t.Fatal("file insertion did not use the shared limit")
	}
	// Make the preview oldest and eligible: a file must release its page.
	for i := range a.m.Right.Tabs {
		a.m.Right.Tabs[i].Pinned = a.m.Right.Tabs[i].ID != preview.id
	}
	addFileTab(t, a, "one", "replace-preview", true)
	if preview.page.(*fakePage).destroyed != 1 || a.previewTab(preview.id) != nil {
		t.Fatal("file insertion did not release an evicted preview")
	}
	for i := range a.m.Right.Tabs {
		a.m.Right.Tabs[i].Pinned = true
	}
	rejected := &fakeFileTab{rightTabState: rightTabState{id: "rejected", owner: "one"}}
	if err := a.registerRightTab(rejected, view.RightTab{ID: rejected.id, Kind: view.TabFile, Agent: true}); err == nil || rejected.released != 1 || a.rightTabs[rejected.id] != nil {
		t.Fatal("rejected file tab was registered or leaked its resources")
	}
	if addFileTab(t, a, "one", "user-bypasses-limit", false).released != 0 {
		t.Fatal("agent limit affected a user tab")
	}
	if addFileTab(t, a, "other", "separate-limit", true).released != 0 {
		t.Fatal("agent limit crossed session boundaries")
	}
}

func TestRightTabEvictionAfterReordering(t *testing.T) {
	a := newRightTabsApp(t)
	var files []*fakeFileTab
	for i := range 5 {
		files = append(files, addFileTab(t, a, "one", fmt.Sprint(i), true))
	}
	// Dragging the oldest tab to the end must not make it the newest.
	a.m.Right.Tabs = append(a.m.Right.Tabs[1:], a.m.Right.Tabs[0])
	addFileTab(t, a, "one", "new", true)
	if files[0].released != 1 || files[1].released != 0 {
		t.Fatal("tab-strip order changed which agent tab was oldest")
	}
}

func TestRightTabUnownedOpenAndClear(t *testing.T) {
	a := newRightTabsApp(t)
	first := addFileTab(t, a, unownedOwner, "first", true)
	second := addFileTab(t, a, unownedOwner, "second", true)
	third := addFileTab(t, a, unownedOwner, "third", true)
	if len(a.m.Unowned) != 3 || a.m.Unowned[0].Kind != view.TabFile || a.m.Unowned[0].Dir != first.dir ||
		a.m.Unowned[0].Time != first.at || a.m.Unowned[0].Agent == "" {
		t.Fatal("file metadata did not reach the Unassigned list")
	}
	a.openUnowned(first.id)
	if first.owner != "one" || first.released != 0 || a.rightTabs[first.id] != first || len(a.m.Unowned) != 2 ||
		len(a.m.Right.Tabs) != 1 || a.m.Right.Chosen != 0 || a.m.Right.Inbox || a.m.Right.Tabs[0].Kind != view.TabFile {
		t.Fatal("opening an unassigned file did not move its existing resources")
	}
	a.clearUnowned(second.id)
	if second.released != 1 || third.released != 0 || len(a.m.Unowned) != 1 {
		t.Fatal("clearing one unassigned file affected another")
	}
	a.clearUnowned("")
	a.clearUnowned("")
	if third.released != 1 || first.released != 0 || len(a.m.Unowned) != 0 || len(a.rightTabs) != 1 {
		t.Fatal("clearing Unassigned did not release exactly its remaining files")
	}
}

// A dropped connection keeps the right island's tabs: their content stays,
// and comes back to life with the connection (ADR-0005). Closing the
// window releases them all, once.
func TestRightTabDisconnectAndShutdown(t *testing.T) {
	for _, action := range []string{"disconnect", "shutdown"} {
		t.Run(action, func(t *testing.T) {
			a := newRightTabsApp(t)
			files := []*fakeFileTab{
				addFileTab(t, a, "one", "shown", false),
				addFileTab(t, a, "other", "background", true),
				addFileTab(t, a, unownedOwner, "unowned", true),
			}
			preview, err := a.newPreview("one", previewForPort(30302), false)
			if err != nil {
				t.Fatal(err)
			}
			for range 2 {
				if action == "disconnect" {
					a.disconnect()
				} else {
					a.Shutdown()
				}
			}
			want := 1
			if action == "disconnect" {
				want = 0
			}
			for _, file := range files {
				if file.released != want {
					t.Fatalf("file %q released %d times, want %d", file.id, file.released, want)
				}
			}
			if action == "disconnect" {
				if len(a.rightTabs) != 4 || len(a.m.Right.Tabs) == 0 || len(a.m.Unowned) != 1 || preview.page.(*fakePage).destroyed != 0 {
					t.Fatal("a dropped connection closed right-pane tabs")
				}
				return
			}
			if len(a.rightTabs) != 0 || len(a.m.Right.Tabs) != 0 || len(a.m.Unowned) != 0 || preview.page.(*fakePage).destroyed != 1 {
				t.Fatal("window cleanup kept right-pane resources")
			}
		})
	}
}

func TestRenameReusedSessionNameReleasesRightTabs(t *testing.T) {
	for _, mode := range []string{"source shown", "destination shown", "registry only"} {
		t.Run(mode, func(t *testing.T) {
			a := newRightTabsApp(t)
			oldA := proto.TmuxSession{Name: "A", ID: "$1", Created: "2026-11-01T00:00:00Z"}
			oldB := proto.TmuxSession{Name: "B", ID: "$2", Created: "2026-11-01T00:00:00Z"}
			a.applyTmux(proto.TmuxSnapshot{Socket: "/tmp/tmux/default", Sessions: []proto.TmuxSession{oldA, oldB}})
			a.m.Shown = "A"
			a.AfterFrame()
			keep := addFileTab(t, a, "A", "keep-A", true)
			a.m.Right.Chosen = 0
			stale := addFileTab(t, a, "B", "stale-B", true)
			preview, err := a.newPreview("B", previewForPort(30311), false)
			if err != nil {
				t.Fatal(err)
			}
			a.m.Ports = []view.Port{{Remote: 30311, Local: 30311}}
			a.syncPortPreviews()
			if !a.m.Ports[0].Previewing {
				t.Fatal("fixture preview was not represented in ports")
			}
			if mode == "destination shown" {
				a.m.Shown = "B"
				a.AfterFrame()
			}
			if mode == "registry only" {
				delete(a.rights, "B")
			}
			// B disappeared and A took its name between two snapshots.
			next := oldA
			next.Name = "B"
			a.applyTmux(proto.TmuxSnapshot{Socket: "/tmp/tmux/default", Sessions: []proto.TmuxSession{next}})
			if stale.released != 1 || preview.page.(*fakePage).destroyed != 1 || a.rightTabs[stale.id] != nil || a.rightTabs[preview.id] != nil {
				t.Fatal("renaming over a deleted session leaked its right-pane resources")
			}
			if keep.released != 0 || keep.owner != "B" || len(a.m.Right.Tabs) != 1 || a.m.Right.Tabs[0].ID != keep.id || a.m.Right.Chosen != 0 {
				t.Fatal("surviving session lost its right-pane content or selection")
			}
			if a.m.Ports[0].Previewing {
				t.Fatal("deleted session's preview still marked its port as previewing")
			}
			a.Shutdown()
			if keep.released != 1 || stale.released != 1 || preview.page.(*fakePage).destroyed != 1 {
				t.Fatal("renamed resources were released twice or leaked at shutdown")
			}
		})
	}
}

func TestUnownedAgentTabLimit(t *testing.T) {
	for _, pinned := range []bool{false, true} {
		t.Run(fmt.Sprintf("all-pinned=%v", pinned), func(t *testing.T) {
			a := newRightTabsApp(t)
			incoming := addFileTab(t, a, unownedOwner, "incoming", true)
			order := a.tabOrder(incoming.id)
			user := addFileTab(t, a, "one", "user", false)
			var files []*fakeFileTab
			for i := range 5 {
				files = append(files, addFileTab(t, a, "one", fmt.Sprint(i), true))
			}
			a.m.Right.Tabs[1].Pinned = true
			a.m.Right.Chosen, a.m.Right.Inbox = 2, true
			// Move the oldest eligible tab after newer ones in the strip.
			a.m.Right.Tabs[3], a.m.Right.Tabs[5] = a.m.Right.Tabs[5], a.m.Right.Tabs[3]
			if pinned {
				for i := range a.m.Right.Tabs {
					a.m.Right.Tabs[i].Pinned = true
				}
			}
			a.do(view.Action{Kind: view.DoOpenUnowned, Tab: incoming.id})
			count := 0
			for _, tab := range a.m.Right.Tabs {
				if tab.Agent {
					count++
				}
			}
			if count != 5 || user.released != 0 || incoming.released != 0 || a.tabOrder(incoming.id) != order {
				t.Fatalf("unassigned transfer violated the shared limit or resource ownership: agent count %d", count)
			}
			if pinned {
				if incoming.owner != unownedOwner || len(a.m.Unowned) != 1 || a.m.Unowned[0].ID != incoming.id || a.m.Right.Chosen != 2 || !a.m.Right.Inbox {
					t.Fatal("a full protected pane consumed or selected the unassigned item")
				}
				for _, file := range files {
					if file.released != 0 {
						t.Fatal("failed transfer released a protected tab")
					}
				}
				return
			}
			if incoming.owner != "one" || len(a.m.Unowned) != 0 || a.m.Right.Tabs[a.m.Right.Chosen].ID != incoming.id || a.m.Right.Inbox {
				t.Fatal("unassigned item did not move and become selected")
			}
			for i, file := range files {
				want := 0
				if i == 2 {
					want = 1
				}
				if file.released != want {
					t.Fatalf("file %q released %d times, want %d", file.id, file.released, want)
				}
			}
		})
	}
}
