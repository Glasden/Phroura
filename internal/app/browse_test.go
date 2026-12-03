package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"reflect"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pkg/sftp"

	"phroura/internal/chana"
	"phroura/internal/chanb"
	"phroura/internal/fsx"
	"phroura/internal/proto"
	"phroura/internal/ui/view"
	"phroura/internal/ui/widget"
)

// browseServer extends the file fixture with shallow listings. Its maps are
// immutable after the first request.
type browseServer struct {
	fileServer
	dirs       map[string]fileTestList
	lists      atomic.Int32
	version    atomic.Int64
	listError  atomic.Bool
	stats      atomic.Int32
	targetDirs map[string]bool
	replaced   atomic.Bool
	// gate, once gated, holds each listing until it receives.
	gate  chan struct{}
	gated atomic.Bool
}

func (f *browseServer) Filelist(r *sftp.Request) (sftp.ListerAt, error) {
	if r.Method == "List" {
		f.lists.Add(1)
		if f.gated.Load() {
			<-f.gate
		}
		if f.listError.Load() {
			return nil, sftp.ErrSSHFxPermissionDenied
		}
		list, ok := f.dirs[r.Filepath]
		if !ok {
			return nil, sftp.ErrSSHFxNoSuchFile
		}
		out := slices.Clone(list)
		if v := f.version.Load(); v > 0 {
			out = append(out, fileTestInfo{name: fmt.Sprintf("new%d", v)})
		}
		return out, nil
	}
	f.stats.Add(1)
	if r.Filepath == "/project" && f.replaced.Load() {
		return fileTestList{fileTestInfo{name: "project"}}, nil
	}
	if r.Method == "Stat" && f.targetDirs[r.Filepath] {
		return fileTestList{fileTestInfo{name: "link", mode: fs.ModeDir}}, nil
	}
	return f.fileServer.Filelist(r)
}
func (f *browseServer) Lstat(r *sftp.Request) (sftp.ListerAt, error) { return f.Filelist(r) }

func browseClient(t *testing.T, f *browseServer) *fsx.Client {
	t.Helper()
	c := fsx.New(nil, fsx.Options{Dial: func(context.Context) (*sftp.Client, func(), error) {
		cc, peer := net.Pipe()
		srv := sftp.NewRequestServer(peer, sftp.Handlers{FileList: f, FileGet: &f.fileServer})
		go func() { defer peer.Close(); _ = srv.Serve() }()
		sc, err := fsx.NewClientPipe(cc, cc)
		return sc, func() { cc.Close(); sc.Close() }, err
	}})
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func browseApp(t *testing.T, f *browseServer) (*App, *fakePlatform, *connection) {
	t.Helper()
	if f.modes == nil {
		f.modes = make(map[string]fs.FileMode)
	}
	for dir := range f.dirs {
		f.modes[dir] = fs.ModeDir
	}
	a, p, c := fileApp(t, &f.fileServer)
	_ = c.files.Close()
	c.files = browseClient(t, f)
	a.serverHome = "/home/u"
	a.m.Shown, a.rightSession = "one", "one"
	a.m.Groups = []view.Group{{Project: "project", Dir: "/project", Sessions: []widget.Session{{Name: "one"}}}}
	a.sessionDirs = map[string]string{"one": "/project"}
	return a, p, c
}

func browseTimers(a *App) *[]*fakeTimer {
	timers := new([]*fakeTimer)
	a.after = func(d time.Duration, fn func()) func() {
		timer := &fakeTimer{d: d, fn: fn}
		*timers = append(*timers, timer)
		return func() { timer.stopped = true }
	}
	return timers
}

func TestBrowseEntriesAndErrors(t *testing.T) {
	mtime := time.Unix(80, 0)
	entries := browseEntries([]fsx.Info{
		{Name: "a", Size: 7, ModTime: mtime}, {Name: "A"}, {Name: ".hidden"},
		{Name: "z", Kind: fsx.Dir}, {Name: "b", Kind: fsx.Symlink, TargetKind: fsx.Dir},
		{Name: "c", Kind: fsx.Symlink, TargetKind: fsx.Dir, TargetErr: fsx.ErrPermission},
	})
	names := []string{}
	for _, e := range entries {
		names = append(names, e.Name)
	}
	if !reflect.DeepEqual(names, []string{"b", "z", ".hidden", "A", "a", "c"}) || !entries[0].Dir || !entries[0].Link || !entries[2].Hidden || entries[4].Size != 7 || !entries[4].Time.Equal(mtime) || entries[5].Dir || !entries[5].Link {
		t.Fatalf("entries=%+v", entries)
	}
	for _, tc := range []struct {
		err   error
		state view.BrowseState
	}{{fsx.ErrNotFound, view.BrowseNotFound}, {fsx.ErrPermission, view.BrowseNoPermission}, {fsx.ErrNoSFTP, view.BrowseNoSFTP}, {fsx.ErrTooLarge, view.BrowseFailed}, {errors.New("remote text"), view.BrowseFailed}} {
		if got := browseError(fmt.Errorf("wrapped: %w", tc.err)); got != tc.state {
			t.Fatalf("state=%v, want %v", got, tc.state)
		}
	}
}

func TestBrowseReuseProjectAndOpen(t *testing.T) {
	f := &browseServer{dirs: map[string]fileTestList{"/project": {fileTestInfo{name: "a"}}, "/other": {}},
		fileServer: fileServer{data: map[string][]byte{"/project/a": []byte("hello")}}}
	a, p, _ := browseApp(t, f)
	a.openBrowse("one", "/project", "")
	tab := a.browseFor("one")
	b := tab.browse
	until(t, p.drain, func() bool { return b.State == view.BrowseLoaded })
	b.HideHidden, b.Filter, b.Cursor = true, "keep", 4
	a.openFile("one", "/project/a", 0, true)
	a.m.Panes.RightHidden = true
	a.openBrowse("one", "/other", "chosen")
	if a.browseFor("one") != tab || tab.browse != b || b.Select != "chosen" || !b.HideHidden || b.Filter != "keep" || b.Cursor != 4 || a.m.Right.Chosen != 0 || a.m.Panes.RightHidden || b.Root != "/project" || b.Home != "/home/u" {
		t.Fatal("reuse replaced state or failed to select")
	}
	a.do(view.Action{Kind: view.DoBrowseProject, Project: "other", Dir: "/other"})
	if b.Root != "/other" || b.Dir != "/other" || a.m.Right.Tabs[0].Title != "other" || a.m.Shown != "one" {
		t.Fatal("project browser did not use shown session with the new root")
	}
	until(t, p.drain, func() bool { return b.State == view.BrowseLoaded })
	a.do(view.Action{Kind: view.DoBrowseOpen, Tab: tab.id, Path: "/project/a"})
	until(t, p.drain, func() bool { return a.m.Right.Chosen == 1 })
	if a.browseFor("one") != tab || b.Dir != "/other" {
		t.Fatal("opening a file lost the browser")
	}
	a.do(view.Action{Kind: view.DoBrowseOpen, Tab: tab.id, Path: "/project"})
	until(t, p.drain, func() bool { return b.Dir == "/project" && b.State == view.BrowseLoaded })
}

// holdBrowsePosts simulates an I/O reply already queued behind a UI action.
func holdBrowsePosts(a *App, p *fakePlatform) []func() {
	a.workers.Wait()
	p.mu.Lock()
	defer p.mu.Unlock()
	queue := p.queue
	p.queue = nil
	return queue
}

func TestBrowseLateDirectoryAndSkeleton(t *testing.T) {
	f := &browseServer{dirs: map[string]fileTestList{"/old": {fileTestInfo{name: "old"}}, "/new": {fileTestInfo{name: "new"}}}}
	a, p, _ := browseApp(t, f)
	timers := browseTimers(a)
	a.openBrowse("one", "/old", "")
	tab := a.browseFor("one")
	oldPosts := holdBrowsePosts(a, p)
	(*timers)[0].fn()
	if !tab.browse.Skeleton || tab.browse.State != view.BrowseLoading {
		t.Fatal("slow listing did not show skeleton")
	}
	a.do(view.Action{Kind: view.DoBrowseGo, Tab: tab.id, Path: "/new"})
	until(t, p.drain, func() bool { return tab.browse.State == view.BrowseLoaded })
	for _, post := range oldPosts {
		post()
	}
	(*timers)[0].fn()
	if tab.browse.Dir != "/new" || tab.browse.Entries[0].Name != "new" || tab.browse.Skeleton || !(*timers)[0].stopped {
		t.Fatal("old directory or old skeleton timer overwrote the new listing")
	}
}

func TestBrowseWatchRefreshReconnectAndEnd(t *testing.T) {
	f := &browseServer{dirs: map[string]fileTestList{"/project": {fileTestInfo{name: "a"}}, "/other": {}}}
	a, p, c := browseApp(t, f)
	serve := &fileServe{}
	startFileServe(a, c, serve)
	readyFileServe(t, p, c)
	a.openBrowse("one", "/project", "")
	tab := a.browseFor("one")
	until(t, p.drain, func() bool { return tab.browse.State == view.BrowseLoaded && c.watches["/project"].id != "" })
	f.version.Store(1)
	a.dispatchFS(c, chanb.FSEvent{Watch: c.watches["/project"].id, Paths: []string{"new1"}})
	if tab.browse.State != view.BrowseLoaded || len(tab.browse.Entries) != 1 {
		t.Fatal("watch refresh flashed or cleared the listing")
	}
	until(t, p.drain, func() bool { return len(tab.browse.Entries) == 2 })
	f.listError.Store(true)
	a.dispatchFS(c, chanb.FSEvent{Watch: c.watches["/project"].id, Overflow: true})
	a.workers.Wait()
	p.drain()
	if tab.browse.State != view.BrowseLoaded || len(tab.browse.Entries) != 2 {
		t.Fatal("failed background read discarded the old listing")
	}
	f.listError.Store(false)
	a.browseGo(tab, "/other")
	until(t, p.drain, func() bool { return c.watches["/other"].id != "" && tab.browse.State == view.BrowseLoaded })
	if c.watches["/project"] != nil {
		t.Fatal("navigation retained the old watch")
	}
	a.dispatchFS(c, chanb.FSEvent{Watch: c.watches["/other"].id, Ended: true, Overflow: true})
	if tab.stop != nil || c.watches["/other"] != nil || tab.browse.State != view.BrowseLoaded {
		t.Fatal("ended watch was not silently stopped")
	}
	a.retire(c)
	if tab.connection != nil {
		t.Fatal("retirement retained connection")
	}
	ctx, cancel := context.WithCancel(a.ctx)
	next := &connection{ctx: ctx, cancel: cancel, files: browseClient(t, f)}
	a.current = next
	a.connections = append(a.connections, next)
	startFileServe(a, next, &fileServe{})
	readyFileServe(t, p, next)
	until(t, p.drain, func() bool { return tab.connection == next && next.watches["/other"].id != "" })
	a.destroyRightTab(tab.id)
	if next.watches["/other"] != nil {
		t.Fatal("closing browser retained its watch")
	}
}

// A directory that changes faster than it can be listed still shows, as
// ~/.claude does: changes heard while a read is out owe one read after it,
// they do not abandon it.
func TestBrowseChangesWhileReadingOweOneRead(t *testing.T) {
	f := &browseServer{dirs: map[string]fileTestList{"/project": {fileTestInfo{name: "a"}}}, gate: make(chan struct{})}
	f.gated.Store(true)
	a, p, c := browseApp(t, f)
	t.Cleanup(func() { close(f.gate) })
	startFileServe(a, c, &fileServe{})
	readyFileServe(t, p, c)
	a.openBrowse("one", "/project", "")
	tab := a.browseFor("one")
	until(t, p.drain, func() bool {
		return c.watches["/project"] != nil && c.watches["/project"].id != "" && f.lists.Load() == 1
	})
	for i := range 3 {
		a.dispatchFS(c, chanb.FSEvent{Watch: c.watches["/project"].id, Paths: []string{fmt.Sprintf("x%d", i)}})
	}
	f.version.Store(1)
	f.gate <- struct{}{}
	until(t, p.drain, func() bool { return tab.browse.State == view.BrowseLoaded })
	if len(tab.browse.Entries) != 2 || tab.browse.Entries[1].Name != "new1" {
		t.Fatalf("entries %+v: want the read that was out", tab.browse.Entries)
	}
	until(t, p.drain, func() bool { return f.lists.Load() == 2 })
	f.version.Store(2)
	f.gate <- struct{}{}
	until(t, p.drain, func() bool { return tab.browse.Entries[1].Name == "new2" })
	f.gated.Store(false)
	a.workers.Wait()
	p.drain()
	if n := f.lists.Load(); n != 2 {
		t.Fatalf("%d listings: three changes during one read owe one more", n)
	}
}

func TestBrowseGitMergeAndLast(t *testing.T) {
	old := "src/old"
	changes, summary := browseGitChanges(proto.GitChangesResult{Root: "/repo", Files: []proto.GitChange{
		{Path: "src/a", Status: "A", Staged: true}, {Path: "src/a", Status: "M"},
		{Path: "src/b", Status: "?"}, {Path: "src/deep/file", Status: "M"},
		{Path: "src/new", OldPath: &old, Status: "R"}, {Path: "deleted", Status: "D"},
		{Path: "elsewhere", Status: "A"}, {Path: "../escape", Status: "M"},
	}})
	b := &view.Browse{Dir: "/repo/src", Entries: []view.Entry{{Name: "a"}, {Name: "b"}, {Name: "deep", Dir: true}, {Name: "new"}, {Name: "old"}}}
	applyBrowseGit(b, changes)
	if summary.Changes != 6 || summary.Modified != 2 || summary.Added != 1 || summary.Deleted != 1 || summary.Renamed != 1 || summary.Untracked != 1 || b.Entries[0].Git != 'M' || b.Entries[1].Git != '?' || !b.Entries[2].Changed || b.Entries[3].Git != 'R' || b.Entries[4].Git != 0 {
		t.Fatalf("summary=%+v entries=%+v", summary, b.Entries)
	}
	// Reversing staged/unstaged order must keep the workspace entry too.
	changes, _ = browseGitChanges(proto.GitChangesResult{Root: "/repo", Files: []proto.GitChange{{Path: "a", Status: "M"}, {Path: "a", Status: "A", Staged: true}}})
	if changes["/repo/a"].Status != "M" {
		t.Fatal("staged entry replaced workspace status")
	}
	f := &browseServer{}
	client := browseClient(t, f)
	changes = make(map[string]proto.GitChange)
	for i := range 25 {
		changes[fmt.Sprintf("/deep/%02d", i)] = proto.GitChange{Status: "M"}
	}
	changes["/repo/src/known"] = proto.GitChange{Status: "M"}
	changes["/deleted"] = proto.GitChange{Status: "D"}
	latest := time.Unix(100, 0)
	last := browseGitLast(context.Background(), client, "/repo/src", []view.Entry{{Name: "known", Time: latest}}, changes)
	if !last.Equal(latest) || f.stats.Load() != 20 {
		t.Fatalf("last=%v stats=%d", last, f.stats.Load())
	}
}

// browseServe uses real channel B framing, with gated git requests to observe
// serialization and result disposal without canceling the shared connection.
type browseServe struct {
	ignoredCalls atomic.Int32
	ignoredFn    func(proto.GitIgnoredParams) (proto.GitIgnoredResult, error)
	noGit        bool
	calls        atomic.Int32
	watches      atomic.Int32
	gate         <-chan struct{}
	result       proto.GitChangesResult
	err          error
	// worktrees is what git.worktrees answers, nil for a failure.
	worktrees     atomic.Pointer[proto.GitWorktreesResult]
	worktreeCalls atomic.Int32
	// uncounted is a directory whose listings worktreeCalls leaves out: the
	// session's own looks, which tell the tab bar its branch.
	uncounted string
}

func (f *browseServe) dial(context.Context) (io.ReadWriteCloser, error) {
	cc, peer := net.Pipe()
	srv := proto.NewConn(peer, proto.ConnOptions{First: proto.MethodHello, Handler: func(_ context.Context, r *proto.Request) (any, error) {
		switch r.Method {
		case proto.MethodHello:
			return proto.ServeHelloResult{Protocol: proto.Version, Home: "/home/u", Git: proto.Tool{Available: !f.noGit}}, nil
		case proto.MethodPortsSubscribe:
			return proto.PortsSnapshot{Ports: []proto.Port{}}, nil
		case proto.MethodSessionsList:
			return proto.SessionsListResult{Sessions: []proto.AgentSession{}}, nil
		case proto.MethodGitIgnored:
			f.ignoredCalls.Add(1)
			var params proto.GitIgnoredParams
			if err := r.Decode(&params); err != nil {
				return nil, err
			}
			if f.ignoredFn != nil {
				return f.ignoredFn(params)
			}
			return proto.GitIgnoredResult{Ignored: []string{}}, nil
		case proto.MethodGitChanges:
			f.calls.Add(1)
			if f.gate != nil {
				<-f.gate
			}
			return f.result, f.err
		case proto.MethodGitWorktrees:
			var params proto.GitWorktreesParams
			if err := r.Decode(&params); err != nil {
				return nil, err
			}
			if f.uncounted == "" || params.Repo != f.uncounted {
				f.worktreeCalls.Add(1)
			}
			if r := f.worktrees.Load(); r != nil {
				return *r, nil
			}
			return nil, proto.Errorf(proto.CodeInternalError, "git worktree listing failed")
		case proto.MethodFSWatch:
			return proto.FSWatchResult{WatchID: fmt.Sprintf("w_%d", f.watches.Add(1)), Mode: "poll"}, nil
		case proto.MethodFSUnwatch:
			return struct{}{}, nil
		}
		return nil, proto.Errorf(proto.CodeMethodNotFound, "unsupported")
	}})
	go srv.Run()
	return cc, nil
}

func TestOtherWorktree(t *testing.T) {
	n := func(v int) *int { return &v }
	head := "c3d4e5f"
	mainDirty := proto.GitWorktree{Path: "/main", Branch: "main", Main: true, Changes: n(1)}
	mainClean := proto.GitWorktree{Path: "/main", Branch: "main", Main: true, Changes: n(0)}
	early := proto.GitWorktree{Path: "/z-early", Branch: "early", Head: &head, Changes: n(2), CreatedAt: "2026-10-01T00:00:00Z"}
	late := proto.GitWorktree{Path: "/a-late", Branch: "late", Changes: n(3), CreatedAt: "2026-10-02T00:00:00Z"}
	unknown := proto.GitWorktree{Path: "/b-unknown", Branch: "unknown", Changes: n(4)}
	garbled := proto.GitWorktree{Path: "/a-garbled", Branch: "garbled", Changes: n(5), CreatedAt: "yesterday"}
	clean := proto.GitWorktree{Path: "/clean", Changes: n(0), CreatedAt: "2026-09-01T00:00:00Z"}
	unread := proto.GitWorktree{Path: "/unread", CreatedAt: "2026-09-01T00:00:00Z"}
	for _, tc := range []struct {
		name    string
		current string
		list    []proto.GitWorktree
		want    string
	}{
		{"alone", "/main", []proto.GitWorktree{mainDirty}, ""},
		{"only the current one changed", "/z-early", []proto.GitWorktree{mainClean, early}, ""},
		{"the others clean or unread", "/main", []proto.GitWorktree{mainDirty, clean, unread}, ""},
		{"from the main one", "/main", []proto.GitWorktree{mainDirty, early}, "/z-early"},
		{"the main one first", "/a-late", []proto.GitWorktree{mainDirty, late, early}, "/main"},
		{"the earliest, against the listing's order", "/main", []proto.GitWorktree{mainClean, late, early}, "/z-early"},
		{"the next one from the earliest", "/z-early", []proto.GitWorktree{mainClean, late, early}, "/a-late"},
		{"no time comes after a time", "/main", []proto.GitWorktree{mainClean, unknown, late}, "/a-late"},
		{"a garbled time is none", "/main", []proto.GitWorktree{mainClean, garbled, late}, "/a-late"},
		{"no times: the listing's order", "/main", []proto.GitWorktree{mainClean, garbled, unknown}, "/a-garbled"},
		{"no current path", "", []proto.GitWorktree{mainDirty, early}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := otherWorktree(proto.GitWorktreesResult{Current: tc.current, Worktrees: tc.list})
			if tc.want == "" {
				if got != nil {
					t.Fatalf("got %+v", got)
				}
				return
			}
			if got == nil || got.Path != tc.want {
				t.Fatalf("got %+v, want %s", got, tc.want)
			}
		})
	}
	if got := otherWorktree(proto.GitWorktreesResult{Current: "/main", Worktrees: []proto.GitWorktree{mainClean, early}}); got == nil || *got != (view.DiffWorktree{Path: "/z-early", Branch: "early", Head: head, Changes: 2}) {
		t.Fatalf("carried %+v", got)
	}
}

// TestBrowseOtherWorktreeFlow runs the banner's data through the channel: a
// look at the worktrees with each look at the changes, from an agent's report
// and on coming to show too; the banner staying over a failed listing, and
// going with the directory.
func TestBrowseOtherWorktreeFlow(t *testing.T) {
	f := &browseServer{dirs: map[string]fileTestList{"/repo": {fileTestInfo{name: "a"}}, "/feat": {fileTestInfo{name: "b"}}}}
	a, p, c := browseApp(t, f)
	browseTimers(a)
	now := time.Unix(100, 0)
	a.now = func() time.Time { return now }
	count := func(v int) *int { return &v }
	worktrees := func(current string, mainChanges, feat, later int) *proto.GitWorktreesResult {
		return &proto.GitWorktreesResult{Current: current, Worktrees: []proto.GitWorktree{
			{Path: "/repo", Branch: "main", Main: true, Changes: count(mainChanges)},
			{Path: "/a-later", Branch: "later", Changes: count(later), CreatedAt: "2026-10-02T00:00:00Z"},
			{Path: "/feat", Branch: "feat", Changes: count(feat), CreatedAt: "2026-10-01T00:00:00Z"},
		}}
	}
	serve := &browseServe{result: proto.GitChangesResult{Root: "/repo"}, uncounted: "/project"}
	serve.worktrees.Store(worktrees("/repo", 0, 3, 1))
	a.o.ServeDial = serve.dial
	a.startServe(c, "/helper")
	readyFileServe(t, p, c)
	a.openBrowse("one", "/repo", "")
	tab := a.browseFor("one")
	looked := func(n int32) {
		t.Helper()
		until(t, p.drain, func() bool { return serve.worktreeCalls.Load() == n && !tab.gitBusy })
	}
	other := func() string {
		if w := tab.browse.OtherWorktree; w != nil {
			return w.Path
		}
		return ""
	}
	report := func() {
		now = now.Add(browseGitInterval)
		a.applyStatus(chana.Status{Session: proto.SessionInfo{Name: "one"}, Params: proto.SessionStatusParams{State: proto.StateRunning}})
	}
	looked(1)
	if other() != "/feat" {
		t.Fatalf("first look: %q", other())
	}

	// An agent's report looks again: nothing in the listed directory changed.
	serve.worktrees.Store(worktrees("/repo", 0, 0, 1))
	report()
	looked(2)
	if other() != "/a-later" {
		t.Fatalf("after a report: %q", other())
	}

	// A listing that failed says nothing of the worktrees.
	serve.worktrees.Store(nil)
	report()
	looked(3)
	if other() != "/a-later" {
		t.Fatalf("after a failed listing: %q", other())
	}

	// Behind, a browser does not look; it does on coming to show.
	serve.worktrees.Store(worktrees("/repo", 0, 0, 0))
	a.m.Panes.RightHidden = true
	a.AfterFrame()
	report()
	a.workers.Wait()
	p.drain()
	if got := serve.worktreeCalls.Load(); got != 3 {
		t.Fatalf("a hidden browser looked: %d calls", got)
	}
	a.m.Panes.RightHidden = false
	a.AfterFrame()
	looked(4)
	if other() != "" {
		t.Fatalf("all clean: %q", other())
	}

	// Going there: the banner goes at once, the new directory has its own.
	serve.worktrees.Store(worktrees("/repo", 0, 3, 0))
	report()
	looked(5)
	serve.worktrees.Store(worktrees("/feat", 2, 3, 0))
	a.browseAction(view.Action{Kind: view.DoBrowseGo, Tab: tab.id, Path: other()})
	if tab.browse.Dir != "/feat" || other() != "" {
		t.Fatalf("went to %q, banner %q", tab.browse.Dir, other())
	}
	looked(6)
	if other() != "/repo" {
		t.Fatalf("from the worktree: %q", other())
	}

	// Outside any repository there are no others, and no looking for them.
	serve.err = proto.Errorf(proto.CodeNotFound, "not a repository")
	report()
	until(t, p.drain, func() bool { return serve.calls.Load() == 7 && !tab.gitBusy })
	if other() != "" || serve.worktreeCalls.Load() != 6 {
		t.Fatalf("outside a repository: banner %q, %d calls", other(), serve.worktreeCalls.Load())
	}
}

func TestBrowseGitThrottleAndNotRepository(t *testing.T) {
	for _, code := range []int{0, proto.CodeNotFound, proto.CodeUnsupported} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			f := &browseServer{dirs: map[string]fileTestList{"/repo": {fileTestInfo{name: "a"}}}}
			a, p, c := browseApp(t, f)
			timers := browseTimers(a)
			now := time.Unix(100, 0)
			a.now = func() time.Time { return now }
			serve := &browseServe{result: proto.GitChangesResult{Root: "/repo", Files: []proto.GitChange{{Path: "a", Status: "M"}}}}
			if code != 0 {
				serve.err = proto.Errorf(code, "UNTRUSTED")
			}
			a.o.ServeDial = serve.dial
			a.startServe(c, "/helper")
			readyFileServe(t, p, c)
			a.openBrowse("one", "/repo", "")
			tab := a.browseFor("one")
			until(t, p.drain, func() bool { return serve.calls.Load() == 1 && !tab.gitBusy && c.watches["/repo"].id != "" })
			if code == 0 && (tab.browse.Git == nil || tab.browse.Git.Changes != 1 || tab.browse.Entries[0].Git != 'M') || code != 0 && tab.browse.Git != nil {
				t.Fatal("git result/error was not reflected in model")
			}
			for range 4 {
				a.dispatchFS(c, chanb.FSEvent{Watch: c.watches["/repo"].id, Paths: []string{"a"}})
				a.workers.Wait()
				p.drain()
			}
			if serve.calls.Load() != 1 || tab.gitTimer == nil {
				t.Fatal("refreshes were not throttled")
			}
			now = now.Add(3 * time.Second)
			for _, timer := range slices.Clone(*timers) {
				if !timer.stopped && timer.d == 3*time.Second {
					timer.fn()
				}
			}
			until(t, p.drain, func() bool { return serve.calls.Load() == 2 && !tab.gitBusy })
			if tab.gitPending || tab.gitTimer != nil {
				t.Fatal("trailing refresh did not drain")
			}
		})
	}
}

func TestBrowseGitSingleFlightAcrossNavigation(t *testing.T) {
	gate := make(chan struct{})
	var once sync.Once
	release := func() { once.Do(func() { close(gate) }) }
	defer release()
	a, p, c := browseApp(t, &browseServer{dirs: map[string]fileTestList{"/old": {}, "/new": {}}})
	browseTimers(a)
	serve := &browseServe{gate: gate, result: proto.GitChangesResult{Root: "/old", Files: []proto.GitChange{{Path: "old", Status: "M"}}}}
	a.o.ServeDial = serve.dial
	a.startServe(c, "/helper")
	readyFileServe(t, p, c)
	a.openBrowse("one", "/old", "")
	tab := a.browseFor("one")
	until(t, p.drain, func() bool { return serve.calls.Load() == 1 })
	a.browseGo(tab, "/new")
	until(t, p.drain, func() bool { return tab.browse.State == view.BrowseLoaded && tab.gitPending })
	if serve.calls.Load() != 1 || tab.browse.Git != nil {
		t.Fatal("navigation started overlapping git work or retained old summary")
	}
	// Close before the old reply; it must neither publish nor start queued work.
	a.destroyRightTab(tab.id)
	release()
	a.workers.Wait()
	p.drain()
	if serve.calls.Load() != 1 || tab.browse.Git != nil {
		t.Fatal("closed browser accepted git result or started queued work")
	}
	if _, ready := c.serveClient().Hello(); !ready {
		t.Fatal("navigation canceled shared serve")
	}
}

func TestBrowseTerminalDirectory(t *testing.T) {
	a, p, c := browseApp(t, &browseServer{dirs: map[string]fileTestList{"/project": {}, "/actual": {}}})
	actual := "/actual"
	serve := &fileServe{pathParams: make(chan proto.PathResolveParams, 1), result: proto.PathResolveResult{Path: &actual, Kind: "dir"}}
	startFileServe(a, c, serve)
	readyFileServe(t, p, c)
	a.tmux = &proto.TmuxSnapshot{Sessions: []proto.TmuxSession{tmuxSession("one", "/project", 0, window(true, pane("%4", "zsh", "", true)))}}
	a.openBrowse("one", "/project", "")
	tab := a.browseFor("one")
	a.do(view.Action{Kind: view.DoBrowseTermDir, Tab: tab.id})
	until(t, p.drain, func() bool { return tab.browse.Dir == actual })
	params := <-serve.pathParams
	if params.Text != "." || params.Pane == nil || *params.Pane != "%4" {
		t.Fatalf("params=%+v", params)
	}
}

func TestServerPathOutcomes(t *testing.T) {
	for _, pth := range []string{"/dir", "/file", "/missing", "/denied", "/unsafe"} {
		t.Run(pth, func(t *testing.T) {
			a, p, _ := browseApp(t, &browseServer{dirs: map[string]fileTestList{"/dir": {}}, fileServer: fileServer{data: map[string][]byte{"/file": []byte("hello")}}})
			a.openServerPath("one", pth, nil)
			until(t, p.drain, func() bool { return len(a.rightTabs) > 0 || len(a.linkToasts) > 0 })
			switch pth {
			case "/dir":
				if tab := a.browseFor("one"); tab == nil || tab.browse.Dir != pth {
					t.Fatal("directory did not open browser")
				}
			case "/file":
				if a.m.Right.Tabs[0].File == nil || a.m.Right.Tabs[0].File.Path != pth || a.m.Right.Tabs[0].Agent {
					t.Fatal("file did not open user file tab")
				}
			default:
				if len(a.rightTabs) != 0 || len(a.linkToasts) != 1 || a.linkToasts[0].dir != "" {
					t.Fatal("missing/error did not show path toast")
				}
			}
		})
	}
}

func TestBrowseFileRedirectAndRootTitle(t *testing.T) {
	a, p, _ := browseApp(t, &browseServer{dirs: map[string]fileTestList{"/": {}}, fileServer: fileServer{data: map[string][]byte{"/file": []byte("hello")}}})
	a.openBrowse("one", "/", "")
	tab := a.browseFor("one")
	until(t, p.drain, func() bool { return tab.browse.State == view.BrowseLoaded })
	if a.m.Right.Tabs[0].Title != "/" {
		t.Fatal("root title was not slash")
	}
	a.do(view.Action{Kind: view.DoBrowseGo, Tab: tab.id, Path: "/file"})
	until(t, p.drain, func() bool {
		return a.browseFor("one") == nil && len(a.m.Right.Tabs) == 1 && a.m.Right.Tabs[0].File != nil
	})
	if a.m.Right.Tabs[0].File.Path != "/file" {
		t.Fatal("file navigation left a browser error instead of opening the file")
	}
}

func TestServerPathTypedInput(t *testing.T) {
	a, p, _ := browseApp(t, &browseServer{dirs: map[string]fileTestList{"/project/sub": {}}})
	a.do(view.Action{Kind: view.DoOpenPath, Path: "sub"})
	until(t, p.drain, func() bool { return a.browseFor("one") != nil })
	if a.browseFor("one").browse.Dir != "/project/sub" {
		t.Fatal("typed relative path did not use shown session's project")
	}
}

func TestBrowseBackgroundFileDoesNotTakeOver(t *testing.T) {
	for _, trigger := range []string{"event", "ready", "refresh"} {
		t.Run(trigger, func(t *testing.T) {
			f := &browseServer{dirs: map[string]fileTestList{"/project": {}}, fileServer: fileServer{data: map[string][]byte{"/other": []byte("reading")}}}
			a, p, c := browseApp(t, f)
			a.openBrowse("one", "/project", "")
			tab := a.browseFor("one")
			until(t, p.drain, func() bool { return tab.browse.State == view.BrowseLoaded })
			a.openFile("one", "/other", 0, true)
			a.workers.Wait()
			p.drain()
			a.m.Right.Inbox, a.m.Panes.RightHidden = true, true
			chosen := a.m.Right.Chosen
			f.replaced.Store(true)
			switch trigger {
			case "event":
				c.watches["/project"].id = "test"
				a.dispatchFS(c, chanb.FSEvent{Watch: "test", Overflow: true})
			case "ready":
				a.browsesDisconnected(c)
				a.watchesReady(c)
			case "refresh":
				a.do(view.Action{Kind: view.DoBrowseRefresh, Tab: tab.id})
			}
			until(t, p.drain, func() bool { return tab.browse.State == view.BrowseNotFound })
			if a.browseFor("one") != tab || len(a.m.Right.Tabs) != 2 || a.m.Right.Chosen != chosen || !a.m.Right.Inbox || !a.m.Panes.RightHidden {
				t.Fatal("background file result changed the tab, selection, inbox or layout")
			}
		})
	}
}

func TestBrowseWatchEndedRefreshRecovery(t *testing.T) {
	f := &browseServer{dirs: map[string]fileTestList{"/project": {fileTestInfo{name: "a"}}}}
	a, p, c := browseApp(t, f)
	serve := &fileServe{}
	startFileServe(a, c, serve)
	readyFileServe(t, p, c)
	a.openBrowse("one", "/project", "")
	tab := a.browseFor("one")
	until(t, p.drain, func() bool { return tab.browse.State == view.BrowseLoaded && c.watches["/project"].id != "" })
	f.missing.Store(true)
	serve.notify(t, proto.FSChangedParams{WatchID: "w_1", Paths: []string{}, Ended: true, Overflow: true})
	until(t, p.drain, func() bool { return tab.connection == nil })
	a.workers.Wait()
	p.drain()
	if tab.stop != nil || c.watches["/project"] != nil {
		t.Fatal("Ended retained the consumer's watch")
	}
	f.missing.Store(false)
	a.do(view.Action{Kind: view.DoBrowseRefresh, Tab: tab.id})
	until(t, p.drain, func() bool { return c.watches["/project"] != nil && c.watches["/project"].id != "" })
	if tab.connection != c || tab.stop == nil || serve.watches.Load() != 2 {
		t.Fatal("refresh did not subscribe again after directory recovery")
	}
	f.version.Store(1)
	serve.notify(t, proto.FSChangedParams{WatchID: "w_2", Paths: []string{"new1"}})
	until(t, p.drain, func() bool { return len(tab.browse.Entries) == 2 })
}

func TestBrowseIgnoredMarkAndRefresh(t *testing.T) {
	for _, code := range []int{0, proto.CodeNotFound, proto.CodeUnsupported, proto.CodeInternalError} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			f := &browseServer{dirs: map[string]fileTestList{"/repo": {fileTestInfo{name: "a"}, fileTestInfo{name: ".git"}, fileTestInfo{name: "main.go"}}}}
			a, p, c := browseApp(t, f)
			var params []proto.GitIgnoredParams
			serve := &browseServe{ignoredFn: func(param proto.GitIgnoredParams) (proto.GitIgnoredResult, error) {
				params = append(params, param)
				if code != 0 {
					return proto.GitIgnoredResult{}, proto.Errorf(code, "UNTRUSTED")
				}
				return proto.GitIgnoredResult{Ignored: []string{"a", ".git", "../main.go", "unknown", "new1"}}, nil
			}}
			a.o.ServeDial = serve.dial
			a.startServe(c, "/helper")
			readyFileServe(t, p, c)
			a.openBrowse("one", "/repo", "")
			tab := a.browseFor("one")
			until(t, p.drain, func() bool { return serve.ignoredCalls.Load() == 1 && c.watches["/repo"].id != "" })
			a.workers.Wait()
			p.drain()
			for _, entry := range tab.browse.Entries {
				if entry.Ignored != (code == 0 && entry.Name == "a") {
					t.Fatalf("entry=%+v", entry)
				}
			}
			if len(params) != 1 || params[0].Dir != "/repo" || !reflect.DeepEqual(params[0].Names, []string{".git", "a", "main.go"}) {
				t.Fatalf("params=%+v", params)
			}
			f.version.Add(1)
			a.dispatchFS(c, chanb.FSEvent{Watch: c.watches["/repo"].id, Paths: []string{"new1"}})
			until(t, p.drain, func() bool { return serve.ignoredCalls.Load() == 2 })
			a.workers.Wait()
			p.drain()
			for _, entry := range tab.browse.Entries {
				want := code == 0 && (entry.Name == "a" || entry.Name == "new1")
				if entry.Ignored != want {
					t.Fatalf("refreshed entry=%+v", entry)
				}
			}
			if len(a.m.Notices) != 0 {
				t.Fatalf("ignore query produced notices: %+v", a.m.Notices)
			}
		})
	}
}

func TestBrowseIgnoredWithoutGit(t *testing.T) {
	a, p, c := browseApp(t, &browseServer{dirs: map[string]fileTestList{"/repo": {fileTestInfo{name: "a"}}}})
	serve := &browseServe{noGit: true}
	a.o.ServeDial = serve.dial
	a.startServe(c, "/helper")
	readyFileServe(t, p, c)
	a.openBrowse("one", "/repo", "")
	until(t, p.drain, func() bool { return a.browseFor("one").browse.State == view.BrowseLoaded })
	a.workers.Wait()
	p.drain()
	if serve.ignoredCalls.Load() != 0 || a.browseFor("one").browse.Entries[0].Ignored {
		t.Fatal("queried ignored entries without git")
	}
}

func TestBrowseIgnoredDiscardsStaleResults(t *testing.T) {
	for _, action := range []string{"navigate", "refresh", "close"} {
		t.Run(action, func(t *testing.T) {
			gate := make(chan struct{})
			var once sync.Once
			release := func() { once.Do(func() { close(gate) }) }
			defer release()
			f := &browseServer{dirs: map[string]fileTestList{"/old": {fileTestInfo{name: "a"}}, "/new": {fileTestInfo{name: "a"}, fileTestInfo{name: "new"}}}}
			a, p, c := browseApp(t, f)
			var calls int
			serve := &browseServe{ignoredFn: func(proto.GitIgnoredParams) (proto.GitIgnoredResult, error) {
				calls++
				if calls == 1 {
					<-gate
					return proto.GitIgnoredResult{Ignored: []string{"a"}}, nil
				}
				return proto.GitIgnoredResult{}, proto.Errorf(proto.CodeInternalError, "ignore lookup timed out")
			}}
			a.o.ServeDial = serve.dial
			a.startServe(c, "/helper")
			readyFileServe(t, p, c)
			a.openBrowse("one", "/old", "")
			tab := a.browseFor("one")
			until(t, p.drain, func() bool { return serve.ignoredCalls.Load() == 1 })
			switch action {
			case "navigate":
				a.browseGo(tab, "/new")
			case "refresh":
				f.version.Add(1)
				a.readBrowse(tab, false)
			case "close":
				a.destroyRightTab(tab.id)
			}
			if action != "close" {
				until(t, p.drain, func() bool { return len(tab.browse.Entries) == 2 })
			}
			release()
			a.workers.Wait()
			p.drain()
			// Post 可能启动排队的 git.changes，等它也结束。
			a.workers.Wait()
			p.drain()
			for _, entry := range tab.browse.Entries {
				if entry.Ignored {
					t.Fatalf("stale result published after %s: %+v", action, entry)
				}
			}
			if _, ready := c.serveClient().Hello(); !ready {
				t.Fatal("navigation canceled shared serve")
			}
		})
	}
}
