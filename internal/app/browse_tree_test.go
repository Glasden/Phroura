package app

import (
	"context"
	"fmt"
	"io/fs"
	"path"
	"testing"
	"time"

	"phroura/internal/chanb"
	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

// drainBrowseTree includes workers started by the preceding UI posts.
func drainBrowseTree(t *testing.T, a *App, p *fakePlatform) {
	t.Helper()
	for range 100 {
		a.workers.Wait()
		p.mu.Lock()
		n := len(p.queue)
		p.mu.Unlock()
		if n == 0 {
			return
		}
		p.drain()
	}
	t.Fatal("browser workers did not settle")
}

func treeBrowseApp(t *testing.T, f *browseServer) (*App, *fakePlatform, *connection, *browseTab) {
	t.Helper()
	a, p, c := browseApp(t, f)
	browseTimers(a)
	a.m.Settings.BrowseTree = true
	startFileServe(a, c, &fileServe{})
	readyFileServe(t, p, c)
	a.openBrowse("one", "/repo", "")
	tab := a.browseFor("one")
	until(t, p.drain, func() bool { return tab.browse.State == view.BrowseLoaded })
	drainBrowseTree(t, a, p)
	a.syncBrowseShown()
	drainBrowseTree(t, a, p)
	return a, p, c, tab
}

func treeBrowseServer() *browseServer {
	return &browseServer{dirs: map[string]fileTestList{
		"/repo":          {fileTestInfo{name: "src", mode: fs.ModeDir}},
		"/repo/src":      {fileTestInfo{name: "deep", mode: fs.ModeDir}, fileTestInfo{name: "a"}},
		"/repo/src/deep": {fileTestInfo{name: "b"}},
		"/outside":       {},
	}}
}

func expandTree(a *App, tab *browseTab, dir string) {
	a.do(view.Action{Kind: view.DoBrowseExpand, Tab: tab.id, Path: dir})
}

func TestBrowseTreeNestedCollapseAndMode(t *testing.T) {
	f := treeBrowseServer()
	a, p, c, tab := treeBrowseApp(t, f)
	tab.auto = true
	expandTree(a, tab, "/repo/src/deep")
	if f.lists.Load() != 1 || len(tab.browse.Subdirs) != 0 || tab.auto {
		t.Fatal("invisible expansion read a directory or retained automatic ownership")
	}
	expandTree(a, tab, "/repo/src")
	drainBrowseTree(t, a, p)
	if len(tab.browse.Subdirs) != 2 || tab.browse.Subdirs["/repo/src/deep"].Entries[0].Name != "b" || c.watches["/repo/src/deep"] == nil {
		t.Fatal("nested expansion did not load and subscribe")
	}
	a.do(view.Action{Kind: view.DoBrowseCollapse, Tab: tab.id, Path: "/repo/src"})
	drainBrowseTree(t, a, p)
	if len(tab.browse.Subdirs) != 0 || len(tab.tree) != 0 || len(c.watches) != 1 || !tab.browse.Expanded["/repo/src/deep"] {
		t.Fatal("collapse retained visible state or lost descendant intent")
	}
	expandTree(a, tab, "/repo/src")
	drainBrowseTree(t, a, p)
	if len(tab.browse.Subdirs) != 2 {
		t.Fatal("reopening did not restore descendants")
	}
	a.m.Settings.BrowseTree = false
	a.syncBrowseShown()
	drainBrowseTree(t, a, p)
	if len(tab.browse.Subdirs) != 0 || len(c.watches) != 1 || len(tab.browse.Expanded) != 2 {
		t.Fatal("list mode retained child watches or lost intent")
	}
	before := f.lists.Load()
	a.syncBrowseTree(tab)
	a.do(view.Action{Kind: view.DoBrowseRefresh, Tab: tab.id})
	drainBrowseTree(t, a, p)
	if f.lists.Load() != before+1 {
		t.Fatal("list mode read expanded children")
	}
	a.m.Settings.BrowseTree = true
	a.syncBrowseShown()
	drainBrowseTree(t, a, p)
	if len(tab.browse.Subdirs) != 2 || len(c.watches) != 3 {
		t.Fatal("tree mode did not restore children and watches")
	}
	a.do(view.Action{Kind: view.DoBrowseCollapseAll, Tab: tab.id})
	drainBrowseTree(t, a, p)
	if len(tab.browse.Expanded) != 0 || len(tab.tree) != 0 || len(c.watches) != 1 {
		t.Fatal("collapse all retained intent or watches")
	}
	for _, dir := range []string{"/repo", "/repo-other/src", "relative", "/repo/../outside", "/repo/a\x00b"} {
		expandTree(a, tab, dir)
	}
	if len(tab.browse.Expanded) != 0 {
		t.Fatal("invalid or out-of-root expansion was accepted")
	}
}

func TestBrowseTreeStaleReadsAndSkeleton(t *testing.T) {
	for _, action := range []string{"collapse", "navigate", "close", "refresh"} {
		t.Run(action, func(t *testing.T) {
			f := treeBrowseServer()
			a, p, _, tab := treeBrowseApp(t, f)
			timers := browseTimers(a)
			expandTree(a, tab, "/repo/src")
			old := tab.browse.Subdirs["/repo/src"]
			posts := holdBrowsePosts(a, p)
			timer := (*timers)[0]
			timer.fn()
			if !old.Skeleton {
				t.Fatal("slow child did not show skeleton")
			}
			switch action {
			case "collapse":
				a.do(view.Action{Kind: view.DoBrowseCollapse, Tab: tab.id, Path: "/repo/src"})
			case "navigate":
				a.browseGo(tab, "/outside")
			case "close":
				a.destroyRightTab(tab.id)
			case "refresh":
				f.version.Store(1)
				a.readBrowseTree(tab, "/repo/src")
			}
			drainBrowseTree(t, a, p)
			for _, post := range posts {
				post()
			}
			timer.fn()
			drainBrowseTree(t, a, p)
			if !timer.stopped {
				t.Fatal("child timer was not stopped")
			}
			if action == "refresh" {
				if old.State != view.BrowseLoaded || old.Skeleton || len(old.Entries) != 3 {
					t.Fatal("older read overwrote newer child entries")
				}
			} else if old.State != view.BrowseLoading || action != "close" && len(tab.browse.Subdirs) != 0 {
				t.Fatal("stale child result was published")
			}
		})
	}
}

func TestBrowseTreeWatchBudgetAndFallback(t *testing.T) {
	f := &browseServer{dirs: map[string]fileTestList{"/repo": {}}}
	for i := range 10 {
		name := fmt.Sprintf("d%d", i)
		f.dirs["/repo"] = append(f.dirs["/repo"], fileTestInfo{name: name, mode: fs.ModeDir})
		f.dirs[path.Join("/repo", name)] = fileTestList{fileTestInfo{name: "a"}}
	}
	a, p, c, tab := treeBrowseApp(t, f)
	now := time.Unix(100, 0)
	a.now = func() time.Time { return now }
	tab.treeNext = time.Time{}
	for i := range 10 {
		expandTree(a, tab, fmt.Sprintf("/repo/d%d", i))
		drainBrowseTree(t, a, p)
	}
	assertWatches := func(shown bool) {
		t.Helper()
		count := 1
		if shown {
			count += browseTreeWatches
		}
		if len(c.watches) != count {
			t.Fatalf("got %d watches, want %d", len(c.watches), count)
		}
		for i := range 10 {
			dir := fmt.Sprintf("/repo/d%d", i)
			if (c.watches[dir] != nil) != (shown && i >= 2) {
				t.Fatalf("unexpected watch for %s", dir)
			}
		}
	}
	assertWatches(true)
	before := f.lists.Load()
	f.version.Store(1)
	a.refreshShownBrowse()
	drainBrowseTree(t, a, p)
	if f.lists.Load() != before+2 || len(tab.browse.Subdirs["/repo/d0"].Entries) != 2 || len(tab.browse.Subdirs["/repo/d9"].Entries) != 1 {
		t.Fatal("fallback refreshed watched children or skipped unwatched children")
	}
	a.refreshShownBrowse()
	now = now.Add(browseGitInterval - time.Nanosecond)
	a.refreshShownBrowse()
	drainBrowseTree(t, a, p)
	if f.lists.Load() != before+2 {
		t.Fatal("fallback ignored the three-second throttle")
	}
	now = now.Add(time.Nanosecond)
	a.refreshShownBrowse()
	drainBrowseTree(t, a, p)
	if f.lists.Load() != before+4 {
		t.Fatal("fallback did not resume at three seconds")
	}
	a.m.Right.Inbox = true
	a.syncBrowseShown()
	drainBrowseTree(t, a, p)
	assertWatches(false)
	before = f.lists.Load()
	f.version.Store(2)
	a.m.Right.Inbox = false
	a.syncBrowseShown()
	drainBrowseTree(t, a, p)
	assertWatches(true)
	if f.lists.Load() != before+10 || tab.browse.Subdirs["/repo/d9"].Entries[1].Name != "new2" {
		t.Fatal("returning browser did not reread every child")
	}
	tab.auto = true
	before = f.lists.Load()
	a.do(view.Action{Kind: view.DoBrowseRefresh, Tab: tab.id})
	drainBrowseTree(t, a, p)
	if f.lists.Load() != before+11 || !tab.auto {
		t.Fatal("explicit refresh missed children or changed automatic ownership")
	}
}

func TestBrowseTreeEventsErrorsAndRecovery(t *testing.T) {
	f := treeBrowseServer()
	a, p, c, tab := treeBrowseApp(t, f)
	expandTree(a, tab, "/repo/src")
	drainBrowseTree(t, a, p)
	listing := tab.browse.Subdirs["/repo/src"]
	f.version.Store(1)
	a.dispatchFS(c, chanb.FSEvent{Watch: c.watches["/repo/src"].id, Paths: []string{"new1"}})
	drainBrowseTree(t, a, p)
	if listing.State != view.BrowseLoaded || len(listing.Entries) != 3 {
		t.Fatal("child event did not reread listing")
	}
	f.listError.Store(true)
	a.dispatchFS(c, chanb.FSEvent{Watch: c.watches["/repo/src"].id, Overflow: true})
	drainBrowseTree(t, a, p)
	if listing.State != view.BrowseLoaded || len(listing.Entries) != 3 {
		t.Fatal("background failure cleared old child rows")
	}
	f.listError.Store(false)
	f.missing.Store(true)
	a.dispatchFS(c, chanb.FSEvent{Watch: c.watches["/repo/src"].id, Ended: true})
	drainBrowseTree(t, a, p)
	if listing.State != view.BrowseNotFound || len(listing.Entries) != 0 || c.watches["/repo/src"] != nil {
		t.Fatal("removed directory retained rows or watch")
	}
	f.missing.Store(false)
	a.readBrowseTree(tab, "/repo/src")
	drainBrowseTree(t, a, p)
	if listing.State != view.BrowseLoaded || c.watches["/repo/src"] == nil {
		t.Fatal("recovered child did not subscribe again")
	}
	a.do(view.Action{Kind: view.DoBrowseCollapse, Tab: tab.id, Path: "/repo/src"})
	f.listError.Store(true)
	expandTree(a, tab, "/repo/src")
	drainBrowseTree(t, a, p)
	if tab.browse.Subdirs["/repo/src"].State != view.BrowseNoPermission {
		t.Fatal("initial child failure did not publish error state")
	}
}

// An open child that changes faster than it can be listed still updates
// (browseReads).
func TestBrowseTreeChangesWhileReadingOweOneRead(t *testing.T) {
	f := treeBrowseServer()
	f.gate = make(chan struct{})
	a, p, c, tab := treeBrowseApp(t, f)
	t.Cleanup(func() { close(f.gate) })
	expandTree(a, tab, "/repo/src")
	drainBrowseTree(t, a, p)
	listing := tab.browse.Subdirs["/repo/src"]
	until(t, p.drain, func() bool { return c.watches["/repo/src"] != nil && c.watches["/repo/src"].id != "" })
	id, before := c.watches["/repo/src"].id, f.lists.Load()
	f.gated.Store(true)
	a.dispatchFS(c, chanb.FSEvent{Watch: id, Paths: []string{"x"}})
	until(t, p.drain, func() bool { return f.lists.Load() == before+1 })
	for range 3 {
		a.dispatchFS(c, chanb.FSEvent{Watch: id, Paths: []string{"x"}})
	}
	f.version.Store(1)
	f.gate <- struct{}{}
	until(t, p.drain, func() bool { return len(listing.Entries) == 3 && listing.Entries[2].Name == "new1" })
	until(t, p.drain, func() bool { return f.lists.Load() == before+2 })
	f.version.Store(2)
	f.gate <- struct{}{}
	until(t, p.drain, func() bool { return listing.Entries[2].Name == "new2" })
	f.gated.Store(false)
	drainBrowseTree(t, a, p)
	if n := f.lists.Load() - before; n != 2 {
		t.Fatalf("%d listings: three changes during one read owe one more", n)
	}
}

func TestBrowseTreeReconnect(t *testing.T) {
	f := treeBrowseServer()
	a, p, c, tab := treeBrowseApp(t, f)
	expandTree(a, tab, "/repo/src")
	expandTree(a, tab, "/repo/src/deep")
	drainBrowseTree(t, a, p)
	old := tab.browse.Subdirs["/repo/src/deep"]
	a.retire(c)
	if tab.browse.Subdirs["/repo/src/deep"] != old || len(old.Entries) != 1 || tab.tree["/repo/src/deep"].stop != nil {
		t.Fatal("disconnection cleared the visible tree or retained subscription")
	}
	f.version.Store(1)
	ctx, cancel := context.WithCancel(a.ctx)
	next := &connection{ctx: ctx, cancel: cancel, files: browseClient(t, f)}
	a.current = next
	a.connections = append(a.connections, next)
	startFileServe(a, next, &fileServe{})
	readyFileServe(t, p, next)
	drainBrowseTree(t, a, p)
	if len(old.Entries) != 2 || next.watches["/repo/src"] == nil || next.watches["/repo/src/deep"] == nil {
		t.Fatal("replacement connection did not reread and subscribe children")
	}
}

func TestBrowseTreeReveal(t *testing.T) {
	for _, user := range []bool{true, false} {
		t.Run(fmt.Sprint(user), func(t *testing.T) {
			a, p, _, tab := treeBrowseApp(t, treeBrowseServer())
			a.m.Panes.RightHidden = true
			tab.auto = true
			_, err := a.openBrowseTab("one", "/repo/src/deep", "b", user)
			if err != nil {
				t.Fatal(err)
			}
			drainBrowseTree(t, a, p)
			if tab.browse.TreeSelect != "/repo/src/deep/b" || tab.browse.Select != "b" {
				t.Fatal("reveal did not set selection")
			}
			if user {
				if tab.browse.Dir != "/repo" || len(tab.browse.Subdirs) != 2 || !tab.browse.Expanded["/repo/src"] || !tab.browse.Expanded["/repo/src/deep"] || a.m.Panes.RightHidden || tab.auto {
					t.Fatal("user reveal failed to keep root, expand ancestors or show browser")
				}
			} else if tab.browse.Dir != "/repo/src/deep" || len(tab.browse.Expanded) != 0 || !a.m.Panes.RightHidden {
				t.Fatal("agent reveal changed the user reveal behavior")
			}
			a.openBrowse("one", "/outside", "a")
			drainBrowseTree(t, a, p)
			if tab.browse.Dir != "/outside" || tab.browse.TreeSelect != "/outside/a" || len(tab.browse.Subdirs) != 0 {
				t.Fatal("outside reveal did not navigate")
			}
			if user {
				a.browseGo(tab, "/repo")
				drainBrowseTree(t, a, p)
				if len(tab.browse.Subdirs) != 2 {
					t.Fatal("returning root did not restore expansion intent")
				}
			}
		})
	}
}

// TestBrowseTreeAsksForTheRoot: asked for a directory without a file to reveal,
// the browser starts from it even inside the tree, as a project's Browse files
// and a path followed from the terminal ask; going elsewhere drops a reveal
// still waiting for its listings.
func TestBrowseTreeAsksForTheRoot(t *testing.T) {
	a, p, _, tab := treeBrowseApp(t, treeBrowseServer())
	a.openBrowse("one", "/repo/src", "")
	drainBrowseTree(t, a, p)
	if tab.browse.Dir != "/repo/src" || len(tab.browse.Expanded) != 0 {
		t.Fatalf("dir %q, open %v", tab.browse.Dir, tab.browse.Expanded)
	}
	tab.browse.TreeSelect = "/repo/src/deep/b"
	a.do(view.Action{Kind: view.DoBrowseGo, Tab: tab.id, Path: "/repo"})
	drainBrowseTree(t, a, p)
	if tab.browse.Dir != "/repo" || tab.browse.TreeSelect != "" {
		t.Fatalf("dir %q, select %q", tab.browse.Dir, tab.browse.TreeSelect)
	}
}

func TestBrowseTreeTerminalDirectory(t *testing.T) {
	for _, actual := range []string{"/repo", "/repo/src/deep", "/outside"} {
		t.Run(actual, func(t *testing.T) {
			a, p, c := browseApp(t, treeBrowseServer())
			browseTimers(a)
			a.m.Settings.BrowseTree = true
			serve := &fileServe{result: proto.PathResolveResult{Path: &actual, Kind: "dir"}}
			startFileServe(a, c, serve)
			readyFileServe(t, p, c)
			a.tmux = &proto.TmuxSnapshot{Sessions: []proto.TmuxSession{tmuxSession("one", "/repo", 0, window(true, pane("%4", "zsh", "", true)))}}
			a.openBrowse("one", "/repo", "")
			tab := a.browseFor("one")
			drainBrowseTree(t, a, p)
			a.do(view.Action{Kind: view.DoBrowseTermDir, Tab: tab.id})
			drainBrowseTree(t, a, p)
			switch actual {
			case "/repo":
				if tab.browse.Dir != actual || len(tab.browse.Expanded) != 0 || tab.browse.TreeSelect != "" {
					t.Fatal("current root unnecessarily expanded or selected")
				}
			case "/repo/src/deep":
				if tab.browse.Dir != "/repo" || len(tab.browse.Subdirs) != 2 || tab.browse.TreeSelect != actual {
					t.Fatal("terminal directory did not reveal within current root")
				}
			default:
				if tab.browse.Dir != actual {
					t.Fatal("terminal directory outside root did not navigate")
				}
			}
		})
	}
}

func TestBrowseTreeGitAndIgnored(t *testing.T) {
	f := treeBrowseServer()
	a, p, c := browseApp(t, f)
	browseTimers(a)
	a.m.Settings.BrowseTree = true
	serve := &browseServe{
		result: proto.GitChangesResult{Root: "/repo", Files: []proto.GitChange{
			{Path: "src/a", Status: "M"}, {Path: "src/deep/b", Status: "?"},
		}},
		ignoredFn: func(params proto.GitIgnoredParams) (proto.GitIgnoredResult, error) {
			if params.Dir == "/repo/src" {
				if len(params.Names) != 2 || params.Names[0] != "deep" || params.Names[1] != "a" {
					return proto.GitIgnoredResult{}, proto.Errorf(proto.CodeInvalidParams, "unexpected child names")
				}
				return proto.GitIgnoredResult{Ignored: []string{"a", ".git", "../b"}}, nil
			}
			return proto.GitIgnoredResult{Ignored: []string{}}, nil
		},
	}
	a.o.ServeDial = serve.dial
	a.startServe(c, "/helper")
	readyFileServe(t, p, c)
	a.openBrowse("one", "/repo", "")
	tab := a.browseFor("one")
	drainBrowseTree(t, a, p)
	expandTree(a, tab, "/repo/src")
	expandTree(a, tab, "/repo/src/deep")
	drainBrowseTree(t, a, p)
	src, deep := tab.browse.Subdirs["/repo/src"], tab.browse.Subdirs["/repo/src/deep"]
	if !tab.browse.Entries[0].Changed || !src.Entries[0].Changed || src.Entries[1].Git != 'M' || !src.Entries[1].Ignored || deep.Entries[0].Git != '?' {
		t.Fatalf("git or ignored markers missing: root=%+v src=%+v deep=%+v", tab.browse.Entries, src.Entries, deep.Entries)
	}
	changes := map[string]proto.GitChange{"/repo/src/deep/b": {Status: "D"}}
	applyBrowseGit(tab.browse, changes)
	if src.Entries[1].Git != 0 || !src.Entries[0].Changed || deep.Entries[0].Git != 'D' || !src.Entries[1].Ignored {
		t.Fatal("applying git changes did not update all loaded children")
	}
	applyBrowseGit(tab.browse, nil)
	if tab.browse.Entries[0].Changed || src.Entries[0].Changed || deep.Entries[0].Git != 0 {
		t.Fatal("clearing git changes left old child markers")
	}
}

func TestBrowseTreeIgnoredDiscardsStaleResults(t *testing.T) {
	for _, action := range []string{"collapse", "navigate", "refresh", "close"} {
		t.Run(action, func(t *testing.T) {
			a, p, c := browseApp(t, treeBrowseServer())
			browseTimers(a)
			a.m.Settings.BrowseTree = true
			childCalls := 0
			serve := &browseServe{ignoredFn: func(params proto.GitIgnoredParams) (proto.GitIgnoredResult, error) {
				if params.Dir == "/repo/src" {
					childCalls++
					if childCalls == 1 {
						return proto.GitIgnoredResult{Ignored: []string{"a"}}, nil
					}
				}
				return proto.GitIgnoredResult{Ignored: []string{}}, nil
			}}
			a.o.ServeDial = serve.dial
			a.startServe(c, "/helper")
			readyFileServe(t, p, c)
			a.openBrowse("one", "/repo", "")
			tab := a.browseFor("one")
			drainBrowseTree(t, a, p)
			expandTree(a, tab, "/repo/src")
			// Publish the listing, then hold its completed ignore query.
			for _, post := range holdBrowsePosts(a, p) {
				post()
			}
			posts := holdBrowsePosts(a, p)
			if childCalls != 1 {
				t.Fatal("child ignore query was not held")
			}
			oldEntries := tab.browse.Subdirs["/repo/src"].Entries
			switch action {
			case "collapse":
				a.do(view.Action{Kind: view.DoBrowseCollapse, Tab: tab.id, Path: "/repo/src"})
			case "navigate":
				a.browseGo(tab, "/outside")
			case "refresh":
				a.readBrowseTree(tab, "/repo/src")
			case "close":
				a.destroyRightTab(tab.id)
			}
			drainBrowseTree(t, a, p)
			for _, post := range posts {
				post()
			}
			drainBrowseTree(t, a, p)
			for _, entry := range oldEntries {
				if entry.Ignored {
					t.Fatalf("stale ignored result mutated abandoned entries after %s", action)
				}
			}
			if listing := tab.browse.Subdirs["/repo/src"]; listing != nil {
				for _, entry := range listing.Entries {
					if entry.Ignored {
						t.Fatal("stale ignored result reached refreshed entries")
					}
				}
			}
		})
	}
}

func TestBrowseTreeFileAndParentRemoval(t *testing.T) {
	f := treeBrowseServer()
	f.dirs["/repo"] = append(f.dirs["/repo"], fileTestInfo{name: "former-dir", mode: fs.ModeDir})
	a, p, c, tab := treeBrowseApp(t, f)
	expandTree(a, tab, "/repo/former-dir")
	expandTree(a, tab, "/repo/src")
	expandTree(a, tab, "/repo/src/deep")
	drainBrowseTree(t, a, p)
	if listing := tab.browse.Subdirs["/repo/former-dir"]; listing.State != view.BrowseNotFound || len(listing.Entries) != 0 {
		t.Fatal("directory replaced by a file was not marked missing")
	}
	before := f.lists.Load()
	for range 3 {
		a.syncBrowseTree(tab)
	}
	drainBrowseTree(t, a, p)
	if f.lists.Load() != before {
		t.Fatal("reconciliation reread existing directories")
	}
	// A refreshed parent listing no longer contains the expanded branch.
	tab.browse.Entries = nil
	a.syncBrowseTree(tab)
	drainBrowseTree(t, a, p)
	if len(tab.tree) != 0 || len(tab.browse.Subdirs) != 0 || len(c.watches) != 1 || !tab.browse.Expanded["/repo/src/deep"] {
		t.Fatal("parent removal retained child state or lost expansion intent")
	}
}
