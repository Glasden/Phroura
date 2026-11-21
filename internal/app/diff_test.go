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
	"testing"
	"time"

	"phroura/internal/chanb"
	"phroura/internal/proto"
	"phroura/internal/ui/view"
	"phroura/internal/ui/widget"
)

// diffServe runs the real channel B client against controllable protocol replies.
type diffServe struct {
	mu                        sync.Mutex
	result                    proto.GitChangesResult
	changesErr                error
	versions                  map[string]proto.GitFileVersionsResult
	versionErrors             map[string]error
	changesGate, versionsGate <-chan struct{}
	mode                      string
	noGit                     bool
	changes                   []proto.GitChangesParams
	reads                     []proto.GitFileVersionsParams
	watches                   []proto.FSWatchParams
	unwatches                 []string
	servers                   []*proto.Conn
	// worktrees answers git.worktrees, nil for method_not_found as a helper
	// that does not have it would. Runs on the server's goroutine.
	worktrees func(repo string) (proto.GitWorktreesResult, error)
	looks     []string
	// changesFor answers git.changes in place of result, by directory.
	changesFor func(repo string) (proto.GitChangesResult, error)
	// log answers git.log, nil for method_not_found. Runs on the server's
	// goroutine, outside the lock.
	log  func(p proto.GitLogParams) (proto.GitLogResult, error)
	logs []proto.GitLogParams
	// refs answers git.refs, nil for method_not_found.
	refs *proto.GitRefsResult
	// gitVersion is the git hello reports, "" for an unknown version.
	gitVersion string
	// gitRun answers git.run, nil for method_not_found; jobs are the
	// git.job events sent, one each, after its answers. Runs on the
	// server's goroutine, outside the lock.
	gitRun  func(p proto.GitRunParams) (proto.GitRunResult, error)
	jobs    chan proto.GitJob
	runs    []proto.GitRunParams
	cancels []string
	// fsRun answers fs.run, nil for method_not_found; fsJobs are the fs.job
	// events sent after an answer, up to the one that ends the job. Runs on
	// the server's goroutine, outside the lock.
	fsRun     func(p proto.FSRunParams) (proto.FSRunResult, error)
	fsJobs    chan proto.FSJob
	fsRuns    []proto.FSRunParams
	fsCancels []string
	// turnChanges and turnFile answer chat.turnChanges and chat.turnFile
	// (ADR-0040), nil for method_not_found. Run on the server's goroutine,
	// outside the lock.
	turnChanges func(p proto.ChatTurnChangesParams) (proto.ChatTurnChangesResult, error)
	turnFile    func(p proto.ChatTurnFileParams) (proto.ChatTurnFileResult, error)
	turnLists   []proto.ChatTurnChangesParams
	turnReads   []proto.ChatTurnFileParams
}

func (f *diffServe) turnCalls() ([]proto.ChatTurnChangesParams, []proto.ChatTurnFileParams) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.turnLists), slices.Clone(f.turnReads)
}

func (f *diffServe) gitCalls() ([]proto.GitRunParams, []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.runs), slices.Clone(f.cancels)
}

func (f *diffServe) logCalls() []proto.GitLogParams {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.logs)
}

func (f *diffServe) setWorktrees(fn func(repo string) (proto.GitWorktreesResult, error)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.worktrees = fn
}

func (f *diffServe) setResult(result proto.GitChangesResult, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.result, f.changesErr = result, err
}

func (f *diffServe) worktreeLooks() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.looks)
}

func (f *diffServe) dial(context.Context) (io.ReadWriteCloser, error) {
	cc, peer := net.Pipe()
	srv := proto.NewConn(peer, proto.ConnOptions{First: proto.MethodHello, Handler: func(_ context.Context, r *proto.Request) (any, error) {
		switch r.Method {
		case proto.MethodHello:
			return proto.ServeHelloResult{Protocol: proto.Version, Home: "/home/u", Git: proto.Tool{Available: !f.noGit, Version: f.gitVersion}}, nil
		case proto.MethodGitRun:
			var p proto.GitRunParams
			if err := r.Decode(&p); err != nil {
				return nil, err
			}
			f.mu.Lock()
			f.runs = append(f.runs, p)
			fn, jobs := f.gitRun, f.jobs
			f.mu.Unlock()
			if fn == nil {
				return nil, proto.Errorf(proto.CodeMethodNotFound, "unsupported")
			}
			result, err := fn(p)
			if err == nil && jobs != nil {
				r.AfterReply(func() {
					go func() {
						if j, ok := <-jobs; ok {
							_ = r.Notify(proto.NotifyGitJob, j)
						}
					}()
				})
			}
			return result, err
		case proto.MethodFSRun:
			var p proto.FSRunParams
			if err := r.Decode(&p); err != nil {
				return nil, err
			}
			f.mu.Lock()
			f.fsRuns = append(f.fsRuns, p)
			fn, jobs := f.fsRun, f.fsJobs
			f.mu.Unlock()
			if fn == nil {
				return nil, proto.Errorf(proto.CodeMethodNotFound, "unsupported")
			}
			result, err := fn(p)
			if err == nil && jobs != nil {
				r.AfterReply(func() {
					go func() {
						for j := range jobs {
							_ = r.Notify(proto.NotifyFSJob, j)
							if j.State != proto.FSJobRunning {
								return
							}
						}
					}()
				})
			}
			return result, err
		case proto.MethodFSCancel:
			var p proto.FSCancelParams
			if err := r.Decode(&p); err != nil {
				return nil, err
			}
			f.mu.Lock()
			f.fsCancels = append(f.fsCancels, p.Job)
			f.mu.Unlock()
			return proto.FSCancelResult{}, nil
		case proto.MethodGitCancel:
			var p proto.GitCancelParams
			if err := r.Decode(&p); err != nil {
				return nil, err
			}
			f.mu.Lock()
			f.cancels = append(f.cancels, p.Job)
			f.mu.Unlock()
			return proto.GitCancelResult{}, nil
		case proto.MethodPortsSubscribe:
			return proto.PortsSnapshot{Ports: []proto.Port{}}, nil
		case proto.MethodSessionsList:
			return proto.SessionsListResult{Sessions: []proto.AgentSession{}}, nil
		case proto.MethodGitChanges:
			var p proto.GitChangesParams
			if err := r.Decode(&p); err != nil {
				return nil, err
			}
			f.mu.Lock()
			f.changes = append(f.changes, p)
			result, err, gate := f.result, f.changesErr, f.changesGate
			if f.changesFor != nil {
				result, err = f.changesFor(p.Repo)
			}
			f.mu.Unlock()
			if gate != nil {
				<-gate
			}
			return result, err
		case proto.MethodGitWorktrees:
			var p proto.GitWorktreesParams
			if err := r.Decode(&p); err != nil {
				return nil, err
			}
			f.mu.Lock()
			f.looks = append(f.looks, p.Repo)
			fn := f.worktrees
			f.mu.Unlock()
			if fn == nil {
				return nil, proto.Errorf(proto.CodeMethodNotFound, "unsupported")
			}
			return fn(p.Repo)
		case proto.MethodGitLog:
			var p proto.GitLogParams
			if err := r.Decode(&p); err != nil {
				return nil, err
			}
			f.mu.Lock()
			f.logs = append(f.logs, p)
			fn := f.log
			f.mu.Unlock()
			if fn == nil {
				return nil, proto.Errorf(proto.CodeMethodNotFound, "unsupported")
			}
			return fn(p)
		case proto.MethodGitRefs:
			f.mu.Lock()
			refs := f.refs
			f.mu.Unlock()
			if refs == nil {
				return nil, proto.Errorf(proto.CodeMethodNotFound, "unsupported")
			}
			return *refs, nil
		case proto.MethodGitFileVersions:
			var p proto.GitFileVersionsParams
			if err := r.Decode(&p); err != nil {
				return nil, err
			}
			f.mu.Lock()
			f.reads = append(f.reads, p)
			result, err, gate := f.versions[p.Path], f.versionErrors[p.Path], f.versionsGate
			f.mu.Unlock()
			if gate != nil {
				<-gate
			}
			return result, err
		case proto.MethodChatTurnChanges:
			var p proto.ChatTurnChangesParams
			if err := r.Decode(&p); err != nil {
				return nil, err
			}
			f.mu.Lock()
			f.turnLists = append(f.turnLists, p)
			fn := f.turnChanges
			f.mu.Unlock()
			if fn == nil {
				return nil, proto.Errorf(proto.CodeMethodNotFound, "unsupported")
			}
			return fn(p)
		case proto.MethodChatTurnFile:
			var p proto.ChatTurnFileParams
			if err := r.Decode(&p); err != nil {
				return nil, err
			}
			f.mu.Lock()
			f.turnReads = append(f.turnReads, p)
			fn := f.turnFile
			f.mu.Unlock()
			if fn == nil {
				return nil, proto.Errorf(proto.CodeMethodNotFound, "unsupported")
			}
			return fn(p)
		case proto.MethodFSWatch:
			var p proto.FSWatchParams
			if err := r.Decode(&p); err != nil {
				return nil, err
			}
			f.mu.Lock()
			defer f.mu.Unlock()
			f.watches = append(f.watches, p)
			mode := f.mode
			if mode == "" {
				mode = "inotify"
			}
			return proto.FSWatchResult{WatchID: fmt.Sprintf("w_%d", len(f.watches)), Mode: mode}, nil
		case proto.MethodFSUnwatch:
			var p proto.FSUnwatchParams
			if err := r.Decode(&p); err != nil {
				return nil, err
			}
			f.mu.Lock()
			f.unwatches = append(f.unwatches, p.WatchID)
			f.mu.Unlock()
			return struct{}{}, nil
		}
		return nil, proto.Errorf(proto.CodeMethodNotFound, "unsupported")
	}})
	f.mu.Lock()
	f.servers = append(f.servers, srv)
	f.mu.Unlock()
	go func() { defer peer.Close(); _ = srv.Run() }()
	return cc, nil
}

func (f *diffServe) calls() ([]proto.GitChangesParams, []proto.GitFileVersionsParams, []proto.FSWatchParams) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.changes), slices.Clone(f.reads), slices.Clone(f.watches)
}

func diffFixture(t *testing.T, f *diffServe) (*App, *fakePlatform, *connection) {
	t.Helper()
	return diffFixtureFiles(t, f, &fileServer{})
}

func diffFixtureFiles(t *testing.T, f *diffServe, files *fileServer) (*App, *fakePlatform, *connection) {
	t.Helper()
	a, p, c := fileApp(t, files)
	a.o.ServeDial = f.dial
	a.startServe(c, "/helper")
	readyFileServe(t, p, c)
	a.m.Shown = "one"
	a.m.Groups = []view.Group{{Project: "project", Dir: "/project", Sessions: []widget.Session{{Name: "one"}}}}
	a.sessionDirs = map[string]string{"one": "/project"}
	a.AfterFrame()
	return a, p, c
}
func diffFor(a *App, owner string) *diffTab {
	for _, model := range a.rightPane(owner).Tabs {
		if tab, ok := a.rightTabs[model.ID].(*diffTab); ok {
			return tab
		}
	}
	return nil
}
func awaitDiff(t *testing.T, a *App, p *fakePlatform, owner string) *diffTab {
	t.Helper()
	var tab *diffTab
	until(t, p.drain, func() bool {
		tab = diffFor(a, owner)
		return tab != nil && tab.diff.State == view.DiffReady && !tab.busy && !tab.reading && (tab.diff.Chosen < 0 || tab.diff.Body.State != view.FileLoading)
	})
	return tab
}
func textPointer(s string) *string { return &s }
func change(p string, staged bool, additions int) proto.GitChange {
	return proto.GitChange{Path: p, Status: "M", Staged: staged, Additions: additions}
}

func TestDiffFilteringAndUntrustedPaths(t *testing.T) {
	result := proto.GitChangesResult{Root: "/project", Files: []proto.GitChange{
		change("a", true, 1), change("only-index", true, 2), change("a", false, 3), change("new", false, 4),
		change("/absolute", false, 1), change("../escape", false, 1), change("a/../escape", false, 1), change("nul\x00", false, 1),
		{Path: "bad-status", Status: "X"}, {Path: "long-status", Status: "MM"}, {Path: "rename", Status: "R", OldPath: textPointer("../escape")},
		{Path: "renamed", Status: "R", OldPath: textPointer("old")},
	}}
	got := diffFiles(result, false)
	if len(got) != 4 || got[0].Path != "a" || got[0].Added != 3 || got[0].Staged || got[1].Path != "only-index" || !got[1].Staged || got[3].Old != "old" {
		t.Fatalf("working tree: %+v", got)
	}
	// Grouped: each group's entry of a path, the index's group first.
	got = diffFiles(result, true)
	if len(got) != 5 || got[0].Path != "a" || got[0].Added != 1 || !got[0].Staged || got[1].Path != "only-index" || !got[1].Staged ||
		got[2].Path != "a" || got[2].Added != 3 || got[2].Staged || got[3].Path != "new" || got[4].Old != "old" {
		t.Fatalf("grouped: %+v", got)
	}
	conflict := proto.GitChangesResult{Root: "/project", Files: []proto.GitChange{change("m", false, 1), {Path: "u", Status: "U", Staged: true}, change("s", true, 1)}}
	if got := diffFiles(conflict, true); len(got) != 3 || got[0].Path != "u" || got[0].Staged || got[1].Path != "s" || got[2].Path != "m" {
		t.Fatalf("conflicts first: %+v", got)
	}
	result.Root = "relative"
	if len(diffFiles(result, false)) != 0 {
		t.Fatal("accepted relative repository root")
	}
}

func TestDiffOpenReuseAndMerge(t *testing.T) {
	f := &diffServe{result: proto.GitChangesResult{Root: "/project", Branch: "main", Files: []proto.GitChange{change("a", false, 1), change("sub/b", false, 2), change("sub/deep/c", false, 3)}}}
	a, p, _ := diffFixture(t, f)
	a.m.Panes.RightHidden = true
	a.do(view.Action{Kind: view.DoOpenChanges})
	tab := awaitDiff(t, a, p, "one")
	if tab.diff.Base != "HEAD" || tab.diff.Repo != "/project" || tab.diff.Branch != "main" || tab.diff.Chosen != 0 || a.m.Panes.RightHidden || a.m.Right.Tabs[0].Title != "project" || a.m.Right.Tabs[0].Kind != view.TabDiff {
		t.Fatal("opening project diff failed")
	}
	a.openDiff("one", "/project", "/project/sub/deep")
	if diffFor(a, "one") != tab || tab.diff.Chosen != 2 || len(a.m.Right.Tabs) != 1 {
		t.Fatal("known-root reuse or directory selection failed")
	}
	awaitDiff(t, a, p, "one")
	// The repository root is not known until a subdirectory's reply arrives.
	gate := make(chan struct{})
	var once sync.Once
	release := func() { once.Do(func() { close(gate) }) }
	defer release()
	f.mu.Lock()
	f.changesGate = gate
	f.mu.Unlock()
	a.openDiff("one", "/project/sub", "/project/sub/b")
	if len(a.m.Right.Tabs) != 2 || a.m.Right.Tabs[1].Diff.State != view.DiffLoading || a.m.Right.Tabs[1].Title != "sub" {
		t.Fatal("no provisional tab")
	}
	release()
	until(t, p.drain, func() bool {
		return len(a.m.Right.Tabs) == 1 && tab.diff.Chosen == 1 && tab.diff.Body.State == view.FileLoaded
	})
	if a.m.Right.Tabs[a.m.Right.Chosen].ID != tab.id {
		t.Fatal("merge failed to select existing tab")
	}
	a.openDiff("two", "/project", "")
	other := awaitDiff(t, a, p, "two")
	if other == tab || len(a.rightPane("two").Tabs) != 1 {
		t.Fatal("merged across owners")
	}
	a.openDiff("one", "/project", "/project/absent")
	if tab.diff.Chosen != 0 {
		t.Fatal("missing target did not choose first")
	}
	calls, _, _ := f.calls()
	for _, call := range calls {
		if call.Revision() != "HEAD" {
			t.Fatal("unexpected default base")
		}
	}
}

// TestDiffGoesBackToOpener: a diff shown from a file or a folder goes back
// there as it closes (DESIGN §9.11.1), also when its provisional tab, made
// before the repository's root was known, merged into the repository's.
func TestDiffGoesBackToOpener(t *testing.T) {
	result := proto.GitChangesResult{Root: "/project", Files: []proto.GitChange{change("a", false, 1), change("sub/b", false, 1)}}
	t.Run("from a file", func(t *testing.T) {
		a, p, _ := diffFixture(t, &diffServe{result: result})
		a.openFile("one", "/project/sub/b", 0, true)
		file := chosenRightTab(a)
		a.openFile("one", "/project/a", 0, true)
		a.m.Right.Chosen = 0
		a.do(view.Action{Kind: view.DoFileDiff, Tab: file})
		tab := awaitDiff(t, a, p, "one")
		if got := chosenRightTab(a); got != tab.id {
			t.Fatalf("%q chosen, want the diff %q", got, tab.id)
		}
		a.do(view.Action{Kind: view.DoCloseTab, Tab: tab.id})
		if got := chosenRightTab(a); got != file {
			t.Fatalf("%q chosen, want the file %q", got, file)
		}
	})
	t.Run("merged", func(t *testing.T) {
		a, p, _ := diffFixture(t, &diffServe{result: result})
		folder := &browseTab{rightTabState: rightTabState{id: "browser", owner: "one"}, browse: &view.Browse{Dir: "/project"}}
		if err := a.registerRightTab(folder, view.RightTab{ID: folder.id, Kind: view.TabBrowse, Browse: folder.browse}); err != nil {
			t.Fatal(err)
		}
		a.openFile("one", "/project/a", 0, true)
		a.openDiff("one", "/project", "")
		tab := awaitDiff(t, a, p, "one")
		a.do(view.Action{Kind: view.DoBrowseChanges, Tab: folder.id, Path: "/project/sub/b"})
		if len(a.m.Right.Tabs) != 4 {
			t.Fatalf("%d tabs, want a provisional fourth", len(a.m.Right.Tabs))
		}
		until(t, p.drain, func() bool { return len(a.m.Right.Tabs) == 3 && chosenRightTab(a) == tab.id })
		a.do(view.Action{Kind: view.DoCloseTab, Tab: tab.id})
		if got := chosenRightTab(a); got != folder.id {
			t.Fatalf("%q chosen, want the folder %q", got, folder.id)
		}
	})
	// Opening along the way and going back as tabs close forget nothing: the
	// folder opened the file, the file the changes.
	t.Run("along the way", func(t *testing.T) {
		a, p, _ := diffFixtureFiles(t, &diffServe{result: result}, &fileServer{data: map[string][]byte{"/project/a": []byte("a"), "/project/o": []byte("o")}})
		folder := &browseTab{rightTabState: rightTabState{id: "browser", owner: "one"}, browse: &view.Browse{Dir: "/project"}}
		if err := a.registerRightTab(folder, view.RightTab{ID: folder.id, Kind: view.TabBrowse, Browse: folder.browse}); err != nil {
			t.Fatal(err)
		}
		a.openFile("one", "/project/o", 0, true)
		other := chosenRightTab(a)
		a.m.Right.Chosen = 0
		a.do(view.Action{Kind: view.DoBrowseOpen, Tab: folder.id, Path: "/project/a"})
		until(t, p.drain, func() bool { return len(a.m.Right.Tabs) == 3 && chosenRightTab(a) != folder.id })
		file := chosenRightTab(a)
		a.do(view.Action{Kind: view.DoFileDiff, Tab: file})
		tab := awaitDiff(t, a, p, "one")
		a.do(view.Action{Kind: view.DoCloseTab, Tab: tab.id})
		if got := chosenRightTab(a); got != file {
			t.Fatalf("closing the changes chose %q, want the file %q", got, file)
		}
		a.do(view.Action{Kind: view.DoCloseTab, Tab: file})
		if got := chosenRightTab(a); got != folder.id {
			t.Fatalf("closing the file chose %q, want the folder %q, not its neighbour %q", got, folder.id, other)
		}
	})
	t.Run("changes from outside the tabs", func(t *testing.T) {
		a, p, _ := diffFixture(t, &diffServe{result: result})
		folder := &browseTab{rightTabState: rightTabState{id: "browser", owner: "one"}, browse: &view.Browse{Dir: "/project"}}
		if err := a.registerRightTab(folder, view.RightTab{ID: folder.id, Kind: view.TabBrowse, Browse: folder.browse}); err != nil {
			t.Fatal(err)
		}
		a.openFile("one", "/project/a", 0, true)
		a.do(view.Action{Kind: view.DoBrowseChanges, Tab: folder.id})
		tab := awaitDiff(t, a, p, "one")
		opener := func() string {
			return a.m.Right.Tabs[slices.IndexFunc(a.m.Right.Tabs, func(tb view.RightTab) bool { return tb.ID == tab.id })].Opener
		}
		if got := opener(); got != folder.id {
			t.Fatalf("opener %q, want the folder %q", got, folder.id)
		}
		a.do(view.Action{Kind: view.DoOpenChanges})
		if got := opener(); got != "" {
			t.Fatalf("opener %q after the \"+\" menu's changes, want none", got)
		}
	})
}

func TestDiffFileAndBrowserActions(t *testing.T) {
	f := &diffServe{result: proto.GitChangesResult{Root: "/project", Files: []proto.GitChange{change("a", false, 1), change("sub/b", false, 1)}}}
	a, p, _ := diffFixture(t, f)
	a.openFile("one", "/project/sub/b", 0, true)
	id := a.m.Right.Tabs[0].ID
	a.do(view.Action{Kind: view.DoFileDiff, Tab: id})
	tab := awaitDiff(t, a, p, "one")
	if tab.diff.Chosen != 1 {
		t.Fatal("file target not selected")
	}
	b := &browseTab{rightTabState: rightTabState{id: "browser", owner: "one"}, browse: &view.Browse{Dir: "/project", Entries: []view.Entry{{Name: "sub", Dir: true}}}}
	_ = a.registerRightTab(b, view.RightTab{ID: b.id, Kind: view.TabBrowse, Browse: b.browse})
	for _, target := range []string{"/project/a", "/project/sub", ""} {
		a.do(view.Action{Kind: view.DoBrowseChanges, Tab: b.id, Path: target})
		until(t, p.drain, func() bool { return len(a.m.Right.Tabs) == 3 && a.m.Right.Tabs[a.m.Right.Chosen].ID == tab.id })
		want := 0
		if target == "/project/sub" {
			want = 1
		}
		if tab.diff.Chosen != want {
			t.Fatalf("target %q selected %d, want %d", target, tab.diff.Chosen, want)
		}
	}
}

func TestDiffVersionsAndStagedActions(t *testing.T) {
	f := &diffServe{result: proto.GitChangesResult{Root: "/project", Files: []proto.GitChange{
		{Path: "added.go", Status: "A", Staged: true}, {Path: "deleted", Status: "D"},
		change("binary", false, 0), change("large", false, 0), change("failed", false, 0),
	}}, versions: map[string]proto.GitFileVersionsResult{
		"added.go": {New: textPointer("package main\n//\u202e\n")},
		"deleted":  {Old: textPointer("removed\u200b")},
		"binary":   {Binary: true}, "large": {Truncated: true},
	}, versionErrors: map[string]error{"failed": errors.New("private remote error")}}
	a, p, _ := diffFixture(t, f)
	a.openDiff("one", "/project", "")
	tab := awaitDiff(t, a, p, "one")
	d := tab.diff
	if d.Body.Code.Old.String() != "" || d.Body.Code.New.String() != "package main\n//U+202E\n" || d.Body.Hidden != 1 {
		t.Fatalf("new file: old=%q new=%q hidden=%d", d.Body.Code.Old.String(), d.Body.Code.New.String(), d.Body.Hidden)
	}
	for i, want := range []view.FileState{view.FileLoaded, view.FileLoaded, view.FileBinary, view.FileTooLarge, view.FileFailed} {
		d.Chosen = i
		a.do(view.Action{Kind: view.DoDiffChoose, Tab: tab.id})
		until(t, p.drain, func() bool { return d.Body.State != view.FileLoading })
		if d.Body.State != want {
			t.Fatalf("file %d: state=%v want=%v", i, d.Body.State, want)
		}
		if i == 1 && (d.Body.Code.New.String() != "" || d.Body.Hidden != 1) {
			t.Fatal("deleted file did not use empty new buffer")
		}
	}
	// Against HEAD the list and the versions are by the index's groups.
	changes, reads, _ := f.calls()
	if !d.Split || len(changes) == 0 || !changes[0].Split {
		t.Fatalf("not grouped: split=%v %+v", d.Split, changes)
	}
	if len(reads) < 2 || !reads[0].Staged || !reads[0].Split || !slices.ContainsFunc(reads, func(p proto.GitFileVersionsParams) bool { return p.Path == "deleted" && !p.Staged && p.Split }) {
		t.Fatalf("staged params: %+v", reads)
	}
	for _, read := range reads {
		if read.Base != "HEAD" || read.Repo != "/project" {
			t.Fatalf("params %+v", read)
		}
	}
	// Another base has no groups: nothing split, nothing written.
	a.do(view.Action{Kind: view.DoDiffBase, Tab: tab.id, Name: "main"})
	tab = awaitDiff(t, a, p, "one")
	changes, _, _ = f.calls()
	if last := changes[len(changes)-1]; last.Split || last.Base != "main" || tab.diff.Split || tab.diff.Write {
		t.Fatalf("base main: %+v split=%v write=%v", last, tab.diff.Split, tab.diff.Write)
	}
}

func TestDiffRefreshPreservesSelectionAndBuffers(t *testing.T) {
	f := &diffServe{result: proto.GitChangesResult{Root: "/project", Files: []proto.GitChange{change("a", false, 1), change("b", false, 1)}}, versions: map[string]proto.GitFileVersionsResult{"b": {Old: textPointer("old"), New: textPointer("new")}}}
	a, p, _ := diffFixture(t, f)
	browseTimers(a)
	a.openDiff("one", "/project", "/project/b")
	tab := awaitDiff(t, a, p, "one")
	code := tab.diff.Body.Code
	_, reads, _ := f.calls()
	initialReads := len(reads)
	// A changed different file neither changes the selection nor rereads b.
	f.mu.Lock()
	f.result.Files = []proto.GitChange{change("b", false, 1), change("a", false, 2)}
	f.mu.Unlock()
	tab.dirty = map[string]bool{"a": true}
	a.do(view.Action{Kind: view.DoDiffRetry, Tab: tab.id})
	awaitDiff(t, a, p, "one")
	_, reads, _ = f.calls()
	if tab.diff.Chosen != 0 || tab.diff.Files[0].Path != "b" || len(reads) != initialReads || tab.diff.Body.Code != code {
		t.Fatal("unrelated refresh reset selected file")
	}
	// Counts and named events each cause a read; identical content keeps editor state.
	f.mu.Lock()
	f.result.Files = []proto.GitChange{change("b", false, 2), change("a", false, 2)}
	f.mu.Unlock()
	a.do(view.Action{Kind: view.DoDiffRetry, Tab: tab.id})
	awaitDiff(t, a, p, "one")
	_, reads, _ = f.calls()
	if len(reads) != initialReads+1 || tab.diff.Body.Code != code {
		t.Fatal("count refresh replaced identical buffers or skipped read")
	}
	// Reading the shown file again keeps its body meanwhile: no "Reading…".
	a.readDiff(tab)
	if tab.diff.Body.State != view.FileLoaded || tab.diff.Body.Code != code {
		t.Fatalf("rereading the shown file blanked its body: %v", tab.diff.Body.State)
	}
	awaitDiff(t, a, p, "one")
	initialReads++
	tab.dirty = map[string]bool{"b": true}
	a.do(view.Action{Kind: view.DoDiffRetry, Tab: tab.id})
	awaitDiff(t, a, p, "one")
	_, reads, _ = f.calls()
	if len(reads) != initialReads+2 || tab.diff.Body.Code != code {
		t.Fatal("named refresh replaced identical buffers or skipped read")
	}
	f.mu.Lock()
	f.versions["b"] = proto.GitFileVersionsResult{New: textPointer("different")}
	f.mu.Unlock()
	tab.dirty = map[string]bool{"b": true}
	a.do(view.Action{Kind: view.DoDiffRetry, Tab: tab.id})
	awaitDiff(t, a, p, "one")
	if tab.diff.Body.Code == code || tab.diff.Body.Code.New.String() != "different" {
		t.Fatal("changed text did not replace buffers")
	}
	f.mu.Lock()
	f.changesErr = proto.Errorf(proto.CodeInternalError, "temporary")
	f.mu.Unlock()
	a.do(view.Action{Kind: view.DoDiffRetry, Tab: tab.id})
	awaitDiff(t, a, p, "one")
	if len(tab.diff.Files) != 2 || tab.diff.State != view.DiffReady {
		t.Fatal("background failure cleared list")
	}
	f.mu.Lock()
	f.changesErr = nil
	f.result.Files = []proto.GitChange{change("a", false, 1)}
	f.mu.Unlock()
	a.do(view.Action{Kind: view.DoDiffRetry, Tab: tab.id})
	awaitDiff(t, a, p, "one")
	if tab.diff.Chosen != 0 || tab.diff.Files[0].Path != "a" {
		t.Fatal("removed selection did not fall back to first")
	}
	f.mu.Lock()
	f.result.Files = nil
	f.mu.Unlock()
	a.do(view.Action{Kind: view.DoDiffRetry, Tab: tab.id})
	awaitDiff(t, a, p, "one")
	if tab.diff.Chosen != -1 || tab.diff.Body.Code != nil {
		t.Fatal("empty list retained body")
	}
}

func TestDiffErrorsAndUnavailable(t *testing.T) {
	for code, want := range map[int]view.DiffState{proto.CodeNotFound: view.DiffNotRepo, proto.CodeUnsupported: view.DiffNoGit, proto.CodeNotReady: view.DiffFailed, proto.CodeInternalError: view.DiffFailed} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			f := &diffServe{changesErr: proto.Errorf(code, "untrusted error")}
			a, p, _ := diffFixture(t, f)
			a.openDiff("one", "/project", "")
			until(t, p.drain, func() bool { tab := diffFor(a, "one"); return tab != nil && tab.diff.State != view.DiffLoading })
			if diffFor(a, "one").diff.State != want {
				t.Fatal(diffFor(a, "one").diff.State)
			}
		})
	}
	a, _, c := fileApp(t, &fileServer{})
	a.openDiff("one", "/project", "")
	if diffFor(a, "one").diff.State != view.DiffUnavailable {
		t.Fatal("missing serve not unavailable")
	}
	// A client waiting for hello is also unavailable.
	gate := make(chan struct{})
	defer close(gate)
	f := &fileServe{helloGate: gate}
	startFileServe(a, c, f)
	a.openDiff("two", "/project", "")
	if diffFor(a, "two").diff.State != view.DiffUnavailable {
		t.Fatal("unready serve not unavailable")
	}
}

func TestDiffWatchSharingModeAndThrottle(t *testing.T) {
	f := &diffServe{result: proto.GitChangesResult{Root: "/project", Files: []proto.GitChange{change("a", false, 1)}}, mode: "poll"}
	a, p, c := diffFixture(t, f)
	timers := browseTimers(a)
	now := time.Unix(100, 0)
	a.now = func() time.Time { return now }
	a.openDiff("one", "/project", "")
	tab := awaitDiff(t, a, p, "one")
	until(t, p.drain, func() bool { return tab.diff.Poll != 0 })
	if tab.diff.Poll != 3*time.Second {
		t.Fatal(tab.diff.Poll)
	}
	var modes []string
	stop := a.watchDirectory(c, "/project", true, []string{"node_modules", ".phroura", ".git"}, func(chanb.FSEvent) {}, func(mode string) { modes = append(modes, mode) })
	defer stop()
	shallow := a.watchDir(c, "/project", func(chanb.FSEvent) {})
	defer shallow()
	distinct := a.watchDirectory(c, "/project", true, []string{"other"}, func(chanb.FSEvent) {}, nil)
	defer distinct()
	until(t, p.drain, func() bool { _, _, watches := f.calls(); return len(watches) == 4 })
	if !reflect.DeepEqual(modes, []string{"poll"}) || len(c.watches) != 4 {
		t.Fatalf("mode/sharing: %v %d", modes, len(c.watches))
	}
	_, _, watches := f.calls()
	if !slices.ContainsFunc(watches, func(w proto.FSWatchParams) bool {
		return w.Path == "/project" && w.IsRecursive() && reflect.DeepEqual(w.Ignore, []string{".git", ".phroura", "node_modules"})
	}) {
		t.Fatal("missing recursive ignores")
	}
	if !slices.ContainsFunc(watches, func(w proto.FSWatchParams) bool { return w.Path == "/project/.git" && !w.IsRecursive() }) {
		t.Fatal("missing index watch")
	}
	var root *dirWatch
	for _, w := range c.watches {
		if w.dir == "/project" && w.recursive && slices.Equal(w.ignore, []string{".git", ".phroura", "node_modules"}) {
			root = w
		}
	}
	until(t, p.drain, func() bool { return root.id != "" })
	for range 5 {
		a.dispatchFS(c, chanb.FSEvent{Watch: root.id, Paths: []string{"a"}})
	}
	calls, _, _ := f.calls()
	if len(calls) != 1 || tab.timer == nil {
		t.Fatal("events escaped throttle")
	}
	now = now.Add(3 * time.Second)
	for _, timer := range *timers {
		if !timer.stopped {
			timer.fn()
		}
	}
	awaitDiff(t, a, p, "one")
	calls, _, _ = f.calls()
	if len(calls) != 2 {
		t.Fatalf("event burst made %d listings", len(calls))
	}
}

func TestDiffDisconnectReconnectAndStaleRead(t *testing.T) {
	gate := make(chan struct{})
	var once sync.Once
	release := func() { once.Do(func() { close(gate) }) }
	defer release()
	f := &diffServe{result: proto.GitChangesResult{Root: "/project", Files: []proto.GitChange{change("a", false, 1), change("b", false, 1)}}, versions: map[string]proto.GitFileVersionsResult{"a": {New: textPointer("a")}, "b": {New: textPointer("b")}}}
	a, p, c := diffFixture(t, f)
	a.openDiff("one", "/project", "")
	tab := awaitDiff(t, a, p, "one")
	f.mu.Lock()
	f.versionsGate = gate
	f.mu.Unlock()
	tab.diff.Chosen = 1
	a.do(view.Action{Kind: view.DoDiffChoose, Tab: tab.id})
	until(t, p.drain, func() bool { _, reads, _ := f.calls(); return len(reads) >= 2 })
	// A later choice invalidates a still-reading body's result.
	tab.diff.Chosen = 0
	a.do(view.Action{Kind: view.DoDiffChoose, Tab: tab.id})
	release()
	until(t, p.drain, func() bool { return tab.diff.Body.State == view.FileLoaded })
	if tab.diff.Body.Code.New.String() != "a" {
		t.Fatal("stale choice overwrote body")
	}
	a.retire(c)
	if tab.connection != nil || tab.stop != nil || tab.stopGit != nil {
		t.Fatal("disconnect retained subscriptions")
	}
	ctx, cancel := context.WithCancel(a.ctx)
	replacement := &connection{ctx: ctx, cancel: cancel}
	a.current = replacement
	a.connections = append(a.connections, replacement)
	a.startServe(replacement, "/helper")
	readyFileServe(t, p, replacement)
	awaitDiff(t, a, p, "one")
	until(t, p.drain, func() bool {
		if tab.connection != replacement || len(replacement.watches) != 2 {
			return false
		}
		for _, w := range replacement.watches {
			if w.id == "" {
				return false
			}
		}
		return true
	})
	if tab.diff.Body.Code.New.String() != "a" {
		t.Fatal("reconnect lost selection")
	}
	a.destroyRightTab(tab.id)
	if len(replacement.watches) != 0 {
		t.Fatal("closing diff retained watches")
	}
}

func TestDiffEventsWhileBusyAndCloseDuringListing(t *testing.T) {
	gate := make(chan struct{})
	var once sync.Once
	release := func() { once.Do(func() { close(gate) }) }
	defer release()
	f := &diffServe{result: proto.GitChangesResult{Root: "/project", Files: []proto.GitChange{change("a", false, 1)}}, versions: map[string]proto.GitFileVersionsResult{"a": {New: textPointer("original")}}}
	a, p, c := diffFixture(t, f)
	timers := browseTimers(a)
	now := time.Unix(100, 0)
	a.now = func() time.Time { return now }
	a.openDiff("one", "/project", "")
	tab := awaitDiff(t, a, p, "one")
	var root *dirWatch
	until(t, p.drain, func() bool {
		for _, w := range c.watches {
			if w.recursive && w.id != "" {
				root = w
				return true
			}
		}
		return false
	})
	if tab.diff.Poll != 0 {
		t.Fatal("inotify advertised polling")
	}
	f.mu.Lock()
	f.changesGate = gate
	f.mu.Unlock()
	now = now.Add(3 * time.Second)
	a.dispatchFS(c, chanb.FSEvent{Watch: root.id, Paths: []string{"other"}})
	until(t, p.drain, func() bool { calls, _, _ := f.calls(); return len(calls) == 2 })
	for range 5 {
		a.dispatchFS(c, chanb.FSEvent{Watch: root.id, Paths: []string{"a"}})
	}
	f.mu.Lock()
	f.versions["a"] = proto.GitFileVersionsResult{New: textPointer("updated")}
	f.mu.Unlock()
	calls, _, _ := f.calls()
	if len(calls) != 2 || !tab.pending {
		t.Fatal("busy refresh did not coalesce events")
	}
	release()
	until(t, p.drain, func() bool { return !tab.busy })
	// The first refresh only covered 'other'; the event for a must survive it.
	if tab.diff.Body.Code.New.String() != "original" {
		t.Fatal("unrelated snapshot reread selected file")
	}
	now = now.Add(3 * time.Second)
	for _, timer := range *timers {
		if !timer.stopped {
			timer.fn()
		}
	}
	until(t, p.drain, func() bool {
		return tab.diff.Body.State == view.FileLoaded && tab.diff.Body.Code.New.String() == "updated"
	})
	calls, reads, _ := f.calls()
	if len(calls) != 3 || len(reads) != 2 {
		t.Fatalf("coalesced requests: lists=%d reads=%d", len(calls), len(reads))
	}
	// Closing before a reply arrives cannot register watches or resurrect a tab.
	secondGate := make(chan struct{})
	defer close(secondGate)
	f.mu.Lock()
	f.changesGate = secondGate
	f.mu.Unlock()
	a.openDiff("two", "/other", "")
	provisional := diffFor(a, "two")
	until(t, p.drain, func() bool { calls, _, _ := f.calls(); return len(calls) == 4 })
	a.destroyRightTab(provisional.id)
	if diffFor(a, "two") != nil {
		t.Fatal("closed tab retained")
	}
}

func TestDiffTargetAbsentFromCachedList(t *testing.T) {
	f := &diffServe{result: proto.GitChangesResult{Root: "/project", Files: []proto.GitChange{change("a", false, 1)}}}
	a, p, _ := diffFixture(t, f)
	browseTimers(a)
	a.openDiff("one", "/project", "")
	tab := awaitDiff(t, a, p, "one")
	f.mu.Lock()
	f.result.Files = []proto.GitChange{change("a", false, 1), change("new", false, 1)}
	f.mu.Unlock()
	tab.next = time.Time{}
	a.openDiff("one", "/project", "/project/new")
	awaitDiff(t, a, p, "one")
	if tab.diff.Chosen != 1 || tab.diff.Files[1].Path != "new" {
		t.Fatal("fresh list lost user's target")
	}
}

// A target is its working tree entry; diff.open's staged chooses its
// entry in the staged group, once (ADR-0031).
func TestDiffStagedTarget(t *testing.T) {
	f := &diffServe{result: proto.GitChangesResult{Root: "/project", Files: []proto.GitChange{
		change("a", true, 1), change("b", true, 1), change("b", false, 2), change("c", false, 1),
	}}, versions: map[string]proto.GitFileVersionsResult{}}
	a, p, _ := diffFixture(t, f)
	browseTimers(a)
	a.openDiff("one", "/project", "/project/b")
	tab := awaitDiff(t, a, p, "one")
	if f, ok := selectedDiff(tab.diff); !ok || f.Path != "b" || f.Staged {
		t.Fatalf("chosen %+v", f)
	}
	// As ShowDiff does: the agent's open, then its listing.
	if _, err := a.openDiffTab("one", "/project", "/project/b", "HEAD", true, true, false); err != nil {
		t.Fatal(err)
	}
	a.applyDiffFiles(tab, nil, false)
	if f, ok := selectedDiff(tab.diff); !ok || f.Path != "b" || !f.Staged {
		t.Fatalf("staged target, chosen %+v of %+v", f, tab.diff.Files)
	}
	if tab.stagedTarget {
		t.Fatal("staged target kept past its listing")
	}
	// No path: the staged group's first.
	if _, err := a.openDiffTab("one", "/project", "", "HEAD", true, true, false); err != nil {
		t.Fatal(err)
	}
	a.applyDiffFiles(tab, nil, false)
	if f, ok := selectedDiff(tab.diff); !ok || f.Path != "a" || !f.Staged {
		t.Fatalf("staged, no path: chosen %+v", f)
	}
	awaitDiff(t, a, p, "one")
}

// A linked worktree's .git is a file naming its git directory, where its
// index is: the tab watches that directory to see staging and commits.
func TestDiffWatchesWorktreeGitDir(t *testing.T) {
	for _, tc := range []struct {
		name  string
		files *fileServer
		want  string
	}{
		{"directory", &fileServer{modes: map[string]fs.FileMode{"/project/.git": fs.ModeDir}}, "/project/.git"},
		{"worktree", &fileServer{data: map[string][]byte{"/project/.git": []byte("gitdir: ../main/.git/worktrees/wt\n")}}, "/main/.git/worktrees/wt"},
		{"absolute", &fileServer{data: map[string][]byte{"/project/.git": []byte("gitdir: /srv/repo.git/modules/ui\n")}}, "/srv/repo.git/modules/ui"},
		{"garbage", &fileServer{data: map[string][]byte{"/project/.git": []byte("not git")}}, "/project/.git"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &diffServe{result: proto.GitChangesResult{Root: "/project", Files: []proto.GitChange{change("a", false, 1)}}, versions: map[string]proto.GitFileVersionsResult{}}
			a, p, _ := diffFixtureFiles(t, f, tc.files)
			browseTimers(a)
			a.openDiff("one", "/project", "")
			awaitDiff(t, a, p, "one")
			until(t, p.drain, func() bool {
				_, _, watches := f.calls()
				return slices.ContainsFunc(watches, func(w proto.FSWatchParams) bool { return w.Path == tc.want })
			})
		})
	}
}

// A tab made for a target and merged into its repository's tab after the
// user chose another file there leaves that newer choice alone.
func TestDiffLateMergeKeepsNewerChoice(t *testing.T) {
	f := &diffServe{result: proto.GitChangesResult{Root: "/project", Files: []proto.GitChange{change("src/a", false, 1), change("src/b", false, 1)}}, versions: map[string]proto.GitFileVersionsResult{}}
	a, p, _ := diffFixture(t, f)
	browseTimers(a)
	a.openDiff("one", "/project", "")
	existing := awaitDiff(t, a, p, "one")
	// From a subdirectory, for src/a: a tab of its own until the root is known.
	a.openDiff("one", "/project/src", "/project/src/a")
	var temporary *diffTab
	for _, model := range a.rightPane("one").Tabs {
		if tab, ok := a.rightTabs[model.ID].(*diffTab); ok && tab != existing {
			temporary = tab
		}
	}
	if temporary == nil {
		t.Fatal("no temporary tab")
	}
	// Meanwhile the user goes back and chooses src/b.
	existing.diff.Chosen = 1
	a.do(view.Action{Kind: view.DoDiffChoose, Tab: existing.id})
	until(t, p.drain, func() bool { return a.rightTabs[temporary.id] == nil })
	awaitDiff(t, a, p, "one")
	if f, _ := selectedDiff(existing.diff); f.Path != "src/b" {
		t.Fatalf("the late merge chose %q over the user's src/b", f.Path)
	}
}

// A watch a restarted serve restored in another mode tells its
// subscribers the new one.
func TestWatchModeAfterRestore(t *testing.T) {
	a, p, c := fileApp(t, &fileServer{})
	var modes []string
	w := &dirWatch{dir: "/project", key: "/project", id: "fs_1", mode: "inotify",
		subscribers: map[uint64]func(chanb.FSEvent){1: func(chanb.FSEvent) {}},
		modes:       map[uint64]func(string){1: func(m string) { modes = append(modes, m) }}}
	c.watches = map[string]*dirWatch{w.key: w}
	a.dispatchFS(c, chanb.FSEvent{Watch: "fs_1", Overflow: true, Mode: "poll"})
	a.dispatchFS(c, chanb.FSEvent{Watch: "fs_1", Overflow: true, Mode: "poll"})
	p.drain()
	if !reflect.DeepEqual(modes, []string{"poll"}) || w.mode != "poll" {
		t.Fatalf("modes %v, watch %q", modes, w.mode)
	}
}

// The user compares with another revision: the list and the files' reads
// go against it, a revision git must not take is refused, and HEAD comes
// back.
func TestDiffBaseChoice(t *testing.T) {
	f := &diffServe{result: proto.GitChangesResult{Root: "/project", Files: []proto.GitChange{change("a", false, 1)}},
		versions: map[string]proto.GitFileVersionsResult{"a": {Old: textPointer("old"), New: textPointer("new")}}}
	a, p, _ := diffFixture(t, f)
	browseTimers(a)
	a.openDiff("one", "/project", "/project/a")
	tab := awaitDiff(t, a, p, "one")
	for _, bad := range []string{"-p", "main:a", "a b"} {
		a.do(view.Action{Kind: view.DoDiffBase, Tab: tab.id, Name: bad})
		if tab.diff.Base != "HEAD" {
			t.Fatalf("%q was taken: %q", bad, tab.diff.Base)
		}
	}
	a.do(view.Action{Kind: view.DoDiffBase, Tab: tab.id, Name: "origin/main"})
	if tab.diff.Base != "origin/main" {
		t.Fatalf("base %q", tab.diff.Base)
	}
	until(t, p.drain, func() bool {
		lists, reads, _ := f.calls()
		return len(lists) > 0 && lists[len(lists)-1].Base == "origin/main" && len(reads) > 0 && reads[len(reads)-1].Base == "origin/main"
	})
	a.do(view.Action{Kind: view.DoDiffBase, Tab: tab.id, Name: ""})
	if tab.diff.Base != "HEAD" {
		t.Fatalf("back to HEAD: %q", tab.diff.Base)
	}
}
