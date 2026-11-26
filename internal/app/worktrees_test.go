package app

import (
	"context"
	"fmt"
	"io"
	"net"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"phroura/internal/deploy"
	"phroura/internal/localstate"
	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

// worktreeServe combines tmux, sessions.list, git.changes, git.worktrees,
// and git.run/git.job over a single fake channel B server.
type worktreeServe struct {
	mu         sync.Mutex
	snapshot   proto.TmuxSnapshot
	sessions   []proto.AgentSession
	worktrees  func(repo string) (proto.GitWorktreesResult, error)
	changesFor func(repo string) (proto.GitChangesResult, error)
	gitRun     func(p proto.GitRunParams) (proto.GitRunResult, error)
	jobs       chan proto.GitJob
	created    []proto.TmuxNewSessionParams
	runs       []proto.GitRunParams
	canceled   []string
	looks      []string
	conns      []*proto.Conn
	gitVersion string
}

func (f *worktreeServe) dial(context.Context) (io.ReadWriteCloser, error) {
	client, server := net.Pipe()
	var conn *proto.Conn
	conn = proto.NewConn(server, proto.ConnOptions{First: proto.MethodHello, Handler: func(_ context.Context, r *proto.Request) (any, error) {
		switch r.Method {
		case proto.MethodHello:
			ver := f.gitVersion
			if ver == "" {
				ver = "2.44.0"
			}
			return proto.ServeHelloResult{
				Protocol: proto.Version,
				Home:     "/home/u",
				Tmux:     proto.Tool{Available: true},
				Git:      proto.Tool{Available: true, Version: ver},
			}, nil
		case proto.MethodTmuxSubscribe:
			f.mu.Lock()
			snap := f.snapshot
			f.mu.Unlock()
			return snap, nil
		case proto.MethodLaunchSet:
			return proto.LaunchSetResult{Changed: true}, nil
		case proto.MethodPortsSubscribe:
			return proto.PortsSnapshot{}, nil
		case proto.MethodSessionsList:
			f.mu.Lock()
			out := slices.Clone(f.sessions)
			f.mu.Unlock()
			return proto.SessionsListResult{Sessions: out}, nil
		case proto.MethodTmuxNewSession:
			var p proto.TmuxNewSessionParams
			if err := r.Decode(&p); err != nil {
				return nil, err
			}
			f.mu.Lock()
			f.created = append(f.created, p)
			f.snapshot.Sessions = append(f.snapshot.Sessions, proto.TmuxSession{
				Name:    p.Name,
				Path:    p.CWD,
				Windows: []proto.TmuxWindow{{Active: true, Panes: []proto.TmuxPane{{Active: true}}}},
			})
			snap := f.snapshot
			f.mu.Unlock()
			r.AfterReply(func() {
				_ = conn.Notify(proto.NotifyTmuxChanged, snap)
			})
			return proto.TmuxNewSessionResult{Name: p.Name}, nil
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
				return nil, proto.Errorf(proto.CodeNotFound, "not a repo")
			}
			return fn(p.Repo)
		case proto.MethodGitChanges:
			var p proto.GitChangesParams
			if err := r.Decode(&p); err != nil {
				return nil, err
			}
			f.mu.Lock()
			fn := f.changesFor
			f.mu.Unlock()
			if fn == nil {
				return proto.GitChangesResult{Root: p.Repo, Branch: "main"}, nil
			}
			return fn(p.Repo)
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
				return nil, proto.Errorf(proto.CodeUnsupported, "unsupported")
			}
			res, err := fn(p)
			if err == nil && jobs != nil {
				r.AfterReply(func() {
					go func() {
						if j, ok := <-jobs; ok {
							_ = r.Notify(proto.NotifyGitJob, j)
						}
					}()
				})
			}
			return res, err
		case proto.MethodGitCancel:
			var p proto.GitCancelParams
			if err := r.Decode(&p); err != nil {
				return nil, err
			}
			f.mu.Lock()
			f.canceled = append(f.canceled, p.Job)
			f.mu.Unlock()
			return proto.GitCancelResult{}, nil
		case proto.MethodFSWatch:
			return proto.FSWatchResult{WatchID: "w_1", Mode: "poll"}, nil
		case proto.MethodFSUnwatch:
			return struct{}{}, nil
		}
		return nil, proto.Errorf(proto.CodeMethodNotFound, "unsupported %s", r.Method)
	}})
	f.mu.Lock()
	f.conns = append(f.conns, conn)
	f.mu.Unlock()
	go func() { defer client.Close(); _ = srvServe(conn) }()
	return client, nil
}

func srvServe(c *proto.Conn) error { return c.Run() }

func (f *worktreeServe) pushSnapshot(snap proto.TmuxSnapshot) {
	f.mu.Lock()
	f.snapshot = snap
	conns := slices.Clone(f.conns)
	f.mu.Unlock()
	for _, c := range conns {
		_ = c.Notify(proto.NotifyTmuxChanged, snap)
	}
}

func findGroup(a *App, dir string) (view.Group, bool) {
	for _, g := range a.m.Groups {
		if g.Dir == dir {
			return g, true
		}
	}
	return view.Group{}, false
}

func (f *worktreeServe) gitRuns() []proto.GitRunParams {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.runs)
}

func (f *worktreeServe) gitCanceled() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.canceled)
}

func (f *worktreeServe) newSessions() []proto.TmuxNewSessionParams {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.created)
}

func worktreeApp(t *testing.T, f *worktreeServe, now time.Time, saved []localstate.Project) (*App, *fakePlatform, *connection) {
	t.Helper()
	p := &fakePlatform{}
	a := New(Options{
		Host:      "test",
		Platform:  p,
		SetupExec: idleSetupExec,
		Deploy: func(context.Context, *ssh.Client, func(deploy.Progress)) (deploy.Result, error) {
			return deploy.Result{Version: "v", Path: "/home/u/.phroura/bin/phroura"}, nil
		},
		ServeDial: f.dial,
		LoadProjects: func(done func(localstate.Projects, bool)) {
			done(localstate.Projects{List: slices.Clone(saved)}, true)
		},
	})
	a.now = func() time.Time { return now }
	a.m.Host.State = view.ConnConnected
	ctx, cancel := context.WithCancel(a.ctx)
	c := &connection{ctx: ctx, cancel: cancel}
	a.current = c
	a.connections = []*connection{c}
	t.Cleanup(func() { a.Shutdown(); a.Teardown(time.Second); p.drain() })
	a.loadProjects()
	a.deployHelper(c)
	return a, p, c
}

func intPtr(v int) *int       { return &v }
func strPtr(s string) *string { return &s }

func TestNewSessionNamesManagedWorktreeBeforeFirstListing(t *testing.T) {
	const mainDir = "/x/app"
	for _, tc := range []struct {
		name, dir, want string
	}{
		{name: "root", dir: mainDir + "/.phroura/worktrees/auth", want: "ph-app-1"},
		{name: "subdirectory", dir: mainDir + "/.phroura/worktrees/auth/pkg", want: "ph-app-1"},
		{name: "invalid name", dir: mainDir + "/.phroura/worktrees/auth.lock/pkg", want: "ph-pkg-1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			allowListing := make(chan struct{})
			release := sync.OnceFunc(func() { close(allowListing) })
			f := &worktreeServe{
				worktrees: func(string) (proto.GitWorktreesResult, error) {
					<-allowListing
					return listing(mainDir, proto.GitWorktree{Path: mainDir, Branch: "main", Main: true}), nil
				},
			}
			a, p, _ := worktreeApp(t, f, time.Unix(1_700_000_000, 0), []localstate.Project{{Dir: mainDir}})
			t.Cleanup(release)
			until(t, p.drain, func() bool { return a.tmuxAvailable && a.worktrees.checking[mainDir] })
			if a.worktrees.repos[mainDir] != nil {
				t.Fatal("repository was cached before the first listing returned")
			}
			a.do(view.Action{Kind: view.DoNewSession, Dir: tc.dir})
			if len(a.creating) == 0 {
				t.Fatal("session creation waited for the first listing")
			}
			release()
			until(t, p.drain, func() bool { return len(f.newSessions()) == 1 && len(a.creating) == 0 })
			if got := f.newSessions()[0]; got.Name != tc.want || got.CWD != tc.dir {
				t.Fatalf("created session = %+v, want %s in %s", got, tc.want, tc.dir)
			}
		})
	}
}

func TestNewSessionNamesUnlistedWorktreeForOwningProject(t *testing.T) {
	const (
		mainDir    = "/x/app"
		managedDir = mainDir + "/.phroura/worktrees/auth"
	)
	for _, tc := range []struct {
		name    string
		dir     string
		current string
		listed  int
	}{
		{name: "new-managed", dir: managedDir, current: managedDir, listed: 1},
		{name: "truncated-current", dir: "/x/tree-33/pkg", current: "/x/tree-33", listed: proto.MaxGitWorktrees},
	} {
		t.Run(tc.name, func(t *testing.T) {
			trees := []proto.GitWorktree{{Path: mainDir, Branch: "main", Main: true}}
			for i := 1; i < tc.listed; i++ {
				trees = append(trees, proto.GitWorktree{Path: fmt.Sprintf("/x/tree-%02d", i+1)})
			}
			f := &worktreeServe{
				worktrees: func(repo string) (proto.GitWorktreesResult, error) {
					r := proto.GitWorktreesResult{Current: mainDir, Worktrees: trees, Truncated: tc.listed == proto.MaxGitWorktrees}
					if repo == tc.dir {
						r.Current = tc.current
						if !r.Truncated {
							r.Worktrees = append(slices.Clone(r.Worktrees), proto.GitWorktree{Path: tc.current, Branch: "wt/auth"})
						}
					}
					return r, nil
				},
			}
			a, p, c := worktreeApp(t, f, time.Unix(1_700_000_000, 0), []localstate.Project{{Dir: mainDir}})
			until(t, p.drain, func() bool {
				g, ok := findGroup(a, mainDir)
				return ok && g.CanWorktree && a.tmuxAvailable
			})
			a.do(view.Action{Kind: view.DoNewSession, Dir: tc.dir})
			until(t, p.drain, func() bool { return len(f.newSessions()) == 1 && len(a.creating) == 0 })
			if got := f.newSessions()[0]; got.Name != "ph-app-1" || got.CWD != tc.dir {
				t.Fatalf("created session = %+v, want ph-app-1 in %s", got, tc.dir)
			}
			if len(a.projects.List) != 1 || a.projects.List[0].Dir != mainDir {
				t.Fatalf("worktree was added as a separate project: %+v", a.projects.List)
			}
			if tc.listed == proto.MaxGitWorktrees {
				a.noteRepoWorktrees(c, mainDir, proto.GitWorktreesResult{Current: mainDir, Worktrees: trees, Truncated: true})
				if got := a.worktreeRootForDir(tc.current + "/another-package"); got != tc.current {
					t.Fatalf("truncated refresh lost the confirmed root: got %q, want %q", got, tc.current)
				}
			}
		})
	}
}

func TestWorktreeProjectSectionsIncludeTruncatedCurrent(t *testing.T) {
	const (
		mainDir    = "/x/app"
		currentDir = "/x/w33"
		sessionDir = currentDir + "/pkg"
	)
	trees := []proto.GitWorktree{{Path: mainDir, Branch: "main", Main: true}}
	for i := 2; i <= proto.MaxGitWorktrees; i++ {
		trees = append(trees, proto.GitWorktree{Path: fmt.Sprintf("/x/w%02d", i)})
	}
	f := &worktreeServe{
		snapshot: proto.TmuxSnapshot{Sessions: []proto.TmuxSession{
			tmuxSession("main", mainDir, 0),
			tmuxSession("external", sessionDir, 0),
		}},
		worktrees: func(repo string) (proto.GitWorktreesResult, error) {
			current := mainDir
			if repo == sessionDir {
				current = currentDir
			}
			return proto.GitWorktreesResult{Current: current, Worktrees: trees, Truncated: true}, nil
		},
	}
	a, p, _ := worktreeApp(t, f, time.Unix(1_700_000_000, 0), []localstate.Project{{Dir: mainDir}})
	until(t, p.drain, func() bool { return a.worktreeRootForDir(sessionDir) == currentDir })
	g := groupAt(t, a, mainDir)
	if got := g.SessionWorktrees["external"]; got != currentDir {
		t.Fatalf("external session worktree = %q, want %q", got, currentDir)
	}
	if got := g.SessionWorktrees["main"]; got != mainDir {
		t.Fatalf("main session worktree = %q, want %q", got, mainDir)
	}
	if len(g.Worktrees) != proto.MaxGitWorktrees+1 {
		t.Fatalf("got %d worktree sections, want %d", len(g.Worktrees), proto.MaxGitWorktrees+1)
	}
	i := slices.IndexFunc(g.Worktrees, func(w view.ProjectWorktree) bool { return w.Path == currentDir })
	if i < 0 {
		t.Fatalf("missing worktree section for %s", currentDir)
	}
	want := view.ProjectWorktree{Path: currentDir, Name: "w33", Base: "main", Changes: -1}
	if got := g.Worktrees[i]; got != want {
		t.Fatalf("unlisted worktree section = %+v, want %+v", got, want)
	}
}

func TestWorktreeCandidateProbesShareOneBudget(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	f := &worktreeServe{}
	a, p, c := worktreeApp(t, f, now, nil)
	until(t, p.drain, func() bool { return c.watchEpoch > 0 && !a.historyBusy })
	a.history = nil
	var active []proto.TmuxSession
	for i := range 20 {
		active = append(active, tmuxSession(fmt.Sprintf("active-%02d", i), fmt.Sprintf("/active/%02d", i), 0))
		a.history = append(a.history, conversation(proto.AgentClaude, fmt.Sprintf("conv-%02d", i), fmt.Sprintf("/history/%02d", i), "", now.Add(-time.Duration(i)*time.Minute)))
	}
	a.history = append(a.history, conversation(proto.AgentClaude, "duplicate", "/active/00", "", now))
	a.applyTmux(proto.TmuxSnapshot{Sessions: active})
	if got := len(a.m.ProjectCandidates); got != 40 {
		t.Fatalf("displayed %d candidates, want 20 active and 20 recent", got)
	}
	until(t, p.drain, func() bool { return a.worktrees.inFlight == 0 && len(a.worktrees.queue) == 0 })
	f.mu.Lock()
	looks := slices.Clone(f.looks)
	f.mu.Unlock()
	if len(looks) != 20 {
		t.Fatalf("probed %d candidate directories, want 20: %v", len(looks), looks)
	}
	for _, dir := range looks {
		if !strings.HasPrefix(dir, "/active/") {
			t.Fatalf("history probe %q displaced an active session candidate", dir)
		}
	}
}

func TestWorktreeCandidateProbesStayBoundedAcrossRegrouping(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	f := &worktreeServe{}
	a, p, c := worktreeApp(t, f, now, nil)
	a.now = func() time.Time { return now }
	until(t, p.drain, func() bool { return c.watchEpoch > 0 && !a.historyBusy })
	var sessions []proto.TmuxSession
	for i := range 25 {
		sessions = append(sessions, tmuxSession(fmt.Sprintf("active-%02d", i), fmt.Sprintf("/active/%02d", i), 0))
	}
	waitForProbes := func() {
		t.Helper()
		until(t, p.drain, func() bool { return a.worktrees.inFlight == 0 && len(a.worktrees.queue) == 0 })
	}
	a.applyTmux(proto.TmuxSnapshot{Sessions: sessions[:5]})
	waitForProbes()
	now = now.Add(2 * worktreeRefreshInterval)
	a.applyTmux(proto.TmuxSnapshot{Sessions: sessions})
	waitForProbes()
	a.applyTmux(proto.TmuxSnapshot{Sessions: sessions[20:]})
	waitForProbes()
	f.mu.Lock()
	looks := slices.Clone(f.looks)
	f.mu.Unlock()
	if len(looks) != 20 {
		t.Fatalf("probed %d candidate directories across regrouping, want 20: %v", len(looks), looks)
	}
	slices.Sort(looks)
	for i, dir := range looks {
		if dir != sessions[i].Path {
			t.Fatalf("probed candidate directories %v, want each of the first 20 exactly once", looks)
		}
	}
	if got := len(a.m.ProjectCandidates); got != 5 {
		t.Fatalf("shown candidate directories = %d, want 5", got)
	}

	a.retireConnection(c)
	f.mu.Lock()
	f.snapshot.Sessions = sessions[20:]
	f.mu.Unlock()
	ctx, cancel := context.WithCancel(a.ctx)
	next := &connection{ctx: ctx, cancel: cancel}
	a.current = next
	a.connections = append(a.connections, next)
	a.deployHelper(next)
	until(t, p.drain, func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return len(f.looks) >= 25 && a.worktrees.inFlight == 0 && len(a.worktrees.queue) == 0
	})
	f.mu.Lock()
	looks = slices.Clone(f.looks[20:])
	f.mu.Unlock()
	slices.Sort(looks)
	if len(looks) != 5 {
		t.Fatalf("new connection probed %v, want five candidates", looks)
	}
	for i, dir := range looks {
		if dir != sessions[20+i].Path {
			t.Fatalf("new connection probed %v, want the five new candidates", looks)
		}
	}
}

func TestWorktreePollRetriesNonGitProjectAfterExpiry(t *testing.T) {
	const dir = "/x/late"
	now := time.Unix(1_700_000_000, 0)
	f := &worktreeServe{}
	a, p, _ := worktreeApp(t, f, now, []localstate.Project{{Dir: dir}})
	a.now = func() time.Time { return now }
	timers := browseTimers(a)
	until(t, p.drain, func() bool {
		root, known := a.worktrees.byPath[dir]
		return known && root == "" && a.worktrees.inFlight == 0
	})
	f.mu.Lock()
	f.worktrees = func(repo string) (proto.GitWorktreesResult, error) {
		return listing(repo, proto.GitWorktree{Path: repo, Main: true}), nil
	}
	f.mu.Unlock()
	now = now.Add(worktreeRefreshInterval - time.Second)
	a.refreshAllProjectWorktrees(a.current, false)
	if a.worktrees.inFlight != 0 {
		t.Fatal("ordinary refresh ignored a still-fresh negative cache entry")
	}
	now = now.Add(time.Second)
	polled := false
	for _, timer := range *timers {
		if !timer.stopped && timer.d == worktreeRefreshInterval {
			timer.fn()
			polled = true
			break
		}
	}
	if !polled {
		t.Error("no worktree poll was scheduled for a non-Git project")
		a.refreshAllProjectWorktrees(a.current, false)
	}
	until(t, p.drain, func() bool { return a.worktrees.inFlight == 0 && len(a.worktrees.queue) == 0 })
	if got := a.worktrees.byPath[dir]; got != dir {
		t.Fatalf("poll did not discover the new repository: cached root for %s = %q", dir, got)
	}
}

func TestWorktreeProjectGroupingAndSessionCreation(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	recent := now.Add(-time.Hour).UTC().Format(time.RFC3339)

	const (
		mainDir    = "/home/u/app"
		managedDir = "/home/u/app/.phroura/worktrees/feat-auth"
		extDir     = "/home/u/app-ext"
	)

	var mu sync.Mutex
	trees := []proto.GitWorktree{
		{Path: mainDir, Branch: "main", Main: true, Changes: intPtr(0)},
	}

	f := &worktreeServe{
		snapshot: proto.TmuxSnapshot{
			Sessions: []proto.TmuxSession{
				{ID: "$1", Name: "ph-app-1", Path: mainDir, Windows: []proto.TmuxWindow{{Active: true, Panes: []proto.TmuxPane{{Active: true}}}}},
				{ID: "$2", Name: "child-1", Path: extDir, Spawn: &proto.TmuxSpawn{ID: "sp1", Name: "helper", Parent: "$1"}, Windows: []proto.TmuxWindow{{Active: true, Panes: []proto.TmuxPane{{Active: true}}}}},
				{ID: "$3", Name: "ext-1", Path: extDir, Windows: []proto.TmuxWindow{{Active: true, Panes: []proto.TmuxPane{{Active: true}}}}},
			},
		},
		sessions: []proto.AgentSession{
			{Agent: proto.AgentClaude, ID: "conv-ext-1", CWD: extDir, Title: "External worktree task", UpdatedAt: recent},
		},
		worktrees: func(repo string) (proto.GitWorktreesResult, error) {
			mu.Lock()
			defer mu.Unlock()
			return proto.GitWorktreesResult{Current: repo, Worktrees: slices.Clone(trees)}, nil
		},
	}

	a, p, c := worktreeApp(t, f, now, []localstate.Project{{Dir: mainDir}})
	a.m.Settings.Agents = []view.Agent{{Kind: proto.AgentClaude, Name: "Claude", Command: "claude", Resume: "claude --resume {id}"}}
	// Phase 1: Single worktree leaves Group.Worktrees nil (zero-noise) with CanWorktree true.
	until(t, p.drain, func() bool {
		g, ok := findGroup(a, mainDir)
		return ok && g.CanWorktree
	})
	if g := groupAt(t, a, mainDir); g.Worktrees != nil {
		t.Fatalf("single worktree should keep Worktrees nil, got %+v", g.Worktrees)
	}

	// Phase 2: Linked worktrees (managed + external), resumable row, and external history.
	mu.Lock()
	trees = []proto.GitWorktree{
		{Path: mainDir, Branch: "main", Main: true, Base: "main", Changes: intPtr(0)},
		{Path: managedDir, Branch: "feat-auth", Base: "main", BaseAhead: intPtr(0), BaseBehind: intPtr(0), Changes: intPtr(0)},
		{Path: extDir, Branch: "hotfix", Head: strPtr("abc1234"), Base: "main", BaseAhead: intPtr(2), BaseBehind: intPtr(0), Changes: intPtr(3)},
	}
	mu.Unlock()
	a.resumable = map[string]resumableSession{
		"res-ext": {project: "app-ext", dir: extDir, conversation: view.Conversation{Agent: proto.AgentClaude, ID: "conv-res-1", Title: "Resumable"}, title: "Resumable"},
	}
	a.refreshProjectWorktrees(c, mainDir, true)
	until(t, p.drain, func() bool {
		g, ok := findGroup(a, mainDir)
		return ok && len(g.Worktrees) == 3 && len(g.History) == 1
	})

	g := groupAt(t, a, mainDir)
	if len(a.m.Groups) != 1 || g.Other {
		t.Fatalf("expected external worktree grouped under %s without Other, got groups=%+v", mainDir, a.m.Groups)
	}
	if !a.hasRow("ph-app-1") || !a.hasRow("child-1") || !a.hasRow("ext-1") || !a.hasRow("res-ext") {
		t.Fatalf("missing expected sessions in grouped model: %+v", g.Sessions)
	}
	if got := g.SessionWorktrees["ph-app-1"]; got != mainDir {
		t.Fatalf("ph-app-1 worktree = %q, want %q", got, mainDir)
	}
	if got := g.SessionWorktrees["child-1"]; got != mainDir {
		t.Fatalf("child-1 should stay with parent worktree %q, got %q", mainDir, got)
	}
	if got := g.SessionWorktrees["ext-1"]; got != extDir {
		t.Fatalf("ext-1 worktree = %q, want %q", got, extDir)
	}
	if got := g.SessionWorktrees["res-ext"]; got != extDir {
		t.Fatalf("res-ext worktree = %q, want %q", got, extDir)
	}
	if !g.Worktrees[1].Managed || !g.Worktrees[1].BaseKnown || g.Worktrees[1].BaseAhead != 0 {
		t.Fatalf("managed worktree metadata wrong: %+v", g.Worktrees[1])
	}
	if g.Worktrees[2].Managed || g.Worktrees[2].BaseAhead != 2 || g.Worktrees[2].Changes != 3 {
		t.Fatalf("external worktree metadata wrong: %+v", g.Worktrees[2])
	}
	if len(g.History) != 1 || g.History[0].ID != "conv-ext-1" {
		t.Fatalf("external worktree history not attached to owning project: %+v", g.History)
	}
	for _, cand := range a.m.ProjectCandidates {
		if cand.Dir == extDir {
			t.Fatalf("external linked worktree should not appear as separate candidate: %+v", a.m.ProjectCandidates)
		}
	}

	// Launching a session inside the external worktree inherits the project slug
	// and must not add a duplicate project entry.
	a.do(view.Action{Kind: view.DoNewSession, Dir: extDir})
	until(t, p.drain, func() bool { return len(f.newSessions()) == 1 && a.hasRow("ph-app-2") })
	created := f.newSessions()[0]
	if created.Name != "ph-app-2" || created.CWD != extDir {
		t.Fatalf("created session = %+v, want ph-app-2 in %s", created, extDir)
	}
	if len(a.projects.List) != 1 {
		t.Fatalf("starting session in external worktree duplicated projects: %+v", a.projects.List)
	}
}

func TestWorktreeAddAndRemoveLifecycle(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	const (
		mainDir   = "/home/u/app"
		featDir   = "/home/u/app/.phroura/worktrees/feat-ui"
		addJobID  = "gj_1"
		failJobID = "gj_2"
		okJobID   = "gj_3"
	)

	var mu sync.Mutex
	trees := []proto.GitWorktree{
		{Path: mainDir, Branch: "main", Main: true, Base: "main", Changes: intPtr(0)},
	}
	jobs := make(chan proto.GitJob, 4)

	f := &worktreeServe{
		snapshot: proto.TmuxSnapshot{
			Sessions: []proto.TmuxSession{
				{ID: "$1", Name: "ph-app-1", Path: mainDir, Windows: []proto.TmuxWindow{{Active: true, Panes: []proto.TmuxPane{{Active: true}}}}},
			},
		},
		worktrees: func(repo string) (proto.GitWorktreesResult, error) {
			mu.Lock()
			defer mu.Unlock()
			return proto.GitWorktreesResult{Current: repo, Worktrees: slices.Clone(trees)}, nil
		},
		changesFor: func(repo string) (proto.GitChangesResult, error) {
			return proto.GitChangesResult{Root: repo, Branch: "main"}, nil
		},
		gitRun: func(p proto.GitRunParams) (proto.GitRunResult, error) {
			switch p.Op {
			case proto.GitRunWorktreeAdd:
				return proto.GitRunResult{Job: addJobID}, nil
			case proto.GitRunWorktreeRemove:
				if !p.Force {
					return proto.GitRunResult{Job: failJobID}, nil
				}
				return proto.GitRunResult{Job: okJobID}, nil
			}
			return proto.GitRunResult{}, nil
		},
		jobs: jobs,
	}

	a, p, _ := worktreeApp(t, f, now, []localstate.Project{{Dir: mainDir}})
	a.m.Settings.Agents = []view.Agent{{Kind: proto.AgentClaude, Name: "Claude", Command: "claude"}}
	until(t, p.drain, func() bool {
		g, ok := findGroup(a, mainDir)
		return ok && g.CanWorktree
	})

	// 1. DoNewWorktree with On=true runs worktree.add, updates cache, notifies, and starts session.
	mu.Lock()
	trees = append(trees, proto.GitWorktree{Path: featDir, Branch: "feat-ui", Base: "main", BaseAhead: intPtr(0), BaseBehind: intPtr(0), Changes: intPtr(0)})
	mu.Unlock()
	a.do(view.Action{Kind: view.DoNewWorktree, Dir: mainDir, Project: "app", Name: "feat-ui", Base: "main", On: true, Agent: proto.AgentClaude})
	until(t, p.drain, func() bool { return len(f.gitRuns()) == 1 })
	wantAdd := proto.GitRunParams{Repo: mainDir, Op: proto.GitRunWorktreeAdd, Worktree: "feat-ui", Base: "main"}
	if got := f.gitRuns()[0]; !reflect.DeepEqual(got, wantAdd) {
		t.Fatalf("git.run add = %+v, want %+v", got, wantAdd)
	}
	jobs <- proto.GitJob{
		Job:      addJobID,
		Repo:     mainDir,
		Op:       proto.GitRunWorktreeAdd,
		State:    proto.GitJobDone,
		Worktree: &proto.GitJobWorktree{Path: featDir, Branch: "feat-ui"},
	}
	until(t, p.drain, func() bool { return len(f.newSessions()) == 1 && a.hasRow("ph-app-2") })
	if got := f.newSessions()[0]; got.CWD != featDir || got.Input != "claude" {
		t.Fatalf("created worktree session = %+v, want CWD=%s Input=claude", got, featDir)
	}
	if !slices.ContainsFunc(a.m.Notices, func(n view.Notice) bool {
		return n.Text == view.NoticeWorktreeCreated && n.Arg == "feat-ui"
	}) {
		t.Fatalf("expected NoticeWorktreeCreated toast, got %+v", a.m.Notices)
	}

	// 2. Open a Git diff tab on featDir, then attempt unsafe removal -> dirty error toast.
	a.m.Notices = nil
	a.m.Shown = "ph-app-2"
	tab, err := a.openDiff("ph-app-2", featDir, "")
	if err != nil {
		t.Fatal(err)
	}
	until(t, p.drain, func() bool { return tab.diff.Repo == featDir && tab.diff.State == view.DiffReady })

	a.do(view.Action{Kind: view.DoRemoveWorktree, Dir: mainDir, Tab: tab.id, Path: featDir, Branch: "feat-ui", DeleteBranch: true, On: false})
	until(t, p.drain, func() bool { return len(f.gitRuns()) == 2 })
	jobs <- proto.GitJob{
		Job:    failJobID,
		Repo:   mainDir,
		Op:     proto.GitRunWorktreeRemove,
		State:  proto.GitJobFailed,
		Reason: proto.GitJobDirty,
	}
	until(t, p.drain, func() bool {
		return tab.diff.Job != nil && tab.diff.Job.State == view.GitJobFailed && tab.diff.Job.Reason == proto.GitJobDirty
	})
	if !slices.ContainsFunc(a.m.Notices, func(n view.Notice) bool { return n.Text == view.NoticeWorktreeDirty }) {
		t.Fatalf("expected NoticeWorktreeDirty toast, got %+v", a.m.Notices)
	}
	if tab.diff.Repo != featDir {
		t.Fatalf("failed remove should keep tab on %s, got %s", featDir, tab.diff.Repo)
	}

	// 3. Force removal succeeds, emits NoticeWorktreeRemoved, and retargets tab back to mainDir.
	a.m.Notices = nil
	mu.Lock()
	trees = trees[:1]
	mu.Unlock()
	a.do(view.Action{Kind: view.DoRemoveWorktree, Dir: mainDir, Tab: tab.id, Path: featDir, Branch: "feat-ui", DeleteBranch: true, On: true})
	until(t, p.drain, func() bool { return len(f.gitRuns()) == 3 })
	wantRem := proto.GitRunParams{Repo: mainDir, Op: proto.GitRunWorktreeRemove, Worktree: featDir, Branch: "feat-ui", Force: true, DeleteBranch: true}
	if got := f.gitRuns()[2]; !reflect.DeepEqual(got, wantRem) {
		t.Fatalf("git.run remove = %+v, want %+v", got, wantRem)
	}
	jobs <- proto.GitJob{
		Job:      okJobID,
		Repo:     mainDir,
		Op:       proto.GitRunWorktreeRemove,
		State:    proto.GitJobDone,
		Worktree: &proto.GitJobWorktree{Path: featDir, Branch: "feat-ui", BranchDeleted: true},
	}
	until(t, p.drain, func() bool { return tab.diff.Repo == mainDir && tab.diff.State == view.DiffReady })
	if !slices.ContainsFunc(a.m.Notices, func(n view.Notice) bool { return n.Text == view.NoticeWorktreeRemoved }) {
		t.Fatalf("expected NoticeWorktreeRemoved toast, got %+v", a.m.Notices)
	}
}

func TestWorktreeOccupancySubrepoHistoryAndResumes(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	recent := now.Add(-time.Hour).UTC().Format(time.RFC3339)
	const (
		mainDir  = "/home/u/app"
		featDir  = "/home/u/app/.phroura/worktrees/feat"
		subDir   = "/home/u/app/subrepo"
		extCWD   = "/home/u/app-ext/pkg"
		extRoot  = "/home/u/app-ext"
		resName  = "res-1"
		closeOne = "ph-app-close"
	)

	var mu sync.Mutex
	mainTrees := []proto.GitWorktree{
		{Path: mainDir, Branch: "main", Main: true, Changes: intPtr(0)},
		{Path: featDir, Branch: "wt/feat", Changes: intPtr(0)},
		{Path: extRoot, Branch: "ext", Changes: intPtr(0)},
	}
	subTrees := []proto.GitWorktree{
		{Path: subDir, Branch: "sub-main", Main: true, Changes: intPtr(0)},
	}

	f := &worktreeServe{
		snapshot: proto.TmuxSnapshot{
			Sessions: []proto.TmuxSession{
				{ID: "$1", Name: "ph-app-1", Path: mainDir, Windows: []proto.TmuxWindow{{Active: true, Panes: []proto.TmuxPane{{Active: true, CWD: mainDir}}}}},
				{ID: "$2", Name: "child-in-feat", Path: featDir, Spawn: &proto.TmuxSpawn{ID: "sp1", Name: "helper", Parent: "$1"}, Windows: []proto.TmuxWindow{{Active: true, Panes: []proto.TmuxPane{{Active: true, CWD: featDir}}}}},
				{ID: "$3", Name: closeOne, Path: mainDir, Windows: []proto.TmuxWindow{{Active: true, Panes: []proto.TmuxPane{{Active: true, CWD: mainDir}}}}},
			},
		},
		sessions: []proto.AgentSession{
			{Agent: proto.AgentClaude, ID: "conv-ext", CWD: extCWD, Title: "In external worktree subdir", UpdatedAt: recent},
		},
		worktrees: func(repo string) (proto.GitWorktreesResult, error) {
			mu.Lock()
			defer mu.Unlock()
			if repo == subDir || strings.HasPrefix(repo, subDir+"/") {
				return proto.GitWorktreesResult{Current: repo, Worktrees: slices.Clone(subTrees)}, nil
			}
			return proto.GitWorktreesResult{Current: repo, Worktrees: slices.Clone(mainTrees)}, nil
		},
		changesFor: func(repo string) (proto.GitChangesResult, error) {
			return proto.GitChangesResult{Root: repo, Branch: "sub-main"}, nil
		},
	}

	a, p, c := worktreeApp(t, f, now, []localstate.Project{{Dir: mainDir}})
	a.m.Settings.Agents = []view.Agent{{Kind: proto.AgentClaude, Name: "Claude", Command: "claude", Resume: "claude --resume {id}"}}
	until(t, p.drain, func() bool {
		g, ok := findGroup(a, mainDir)
		return ok && len(g.Worktrees) == 3 && len(g.History) == 1
	})

	// 1. Subagent in featDir is counted in WorktreeSessions even while grouped visually under mainDir.
	if got := a.m.WorktreeSessions[featDir]; got != 1 {
		t.Fatalf("WorktreeSessions[%s] = %d, want 1", featDir, got)
	}
	g := groupAt(t, a, mainDir)
	if g.SessionWorktrees["child-in-feat"] != mainDir {
		t.Fatalf("sidebar grouping moved child-in-feat out of parent worktree: %+v", g.SessionWorktrees)
	}
	if len(g.History) != 1 || g.History[0].CWD != extCWD {
		t.Fatalf("History CWD = %+v, want %q", g.History, extCWD)
	}

	// 2. Refreshing outer repo must NOT overwrite inner independent subrepo tab's worktrees.
	a.m.Shown = "ph-app-1"
	subTab, err := a.openDiff("ph-app-1", subDir, "")
	if err != nil {
		t.Fatal(err)
	}
	until(t, p.drain, func() bool { return subTab.diff.Repo == subDir && len(subTab.diff.Worktrees) == 1 })
	a.refreshProjectWorktrees(c, mainDir, true)
	p.drain()
	if len(subTab.diff.Worktrees) != 1 || subTab.diff.Worktrees[0].Path != subDir {
		t.Fatalf("outer repo refresh corrupted nested subrepo diff tab: %+v", subTab.diff.Worktrees)
	}

	// 3. forgetResumable and closeSession must preserve Group.Worktrees and CanWorktree.
	a.resumable = map[string]resumableSession{
		resName: {project: "app-ext", dir: extRoot, conversation: view.Conversation{Agent: proto.AgentClaude, ID: "conv-res", Title: "R", CWD: extCWD}, title: "R"},
	}
	a.refreshProjects()
	a.forgetResumable(resName)
	g = groupAt(t, a, mainDir)
	if !g.CanWorktree || len(g.Worktrees) != 3 {
		t.Fatalf("forgetResumable wiped worktrees: can=%v len=%d", g.CanWorktree, len(g.Worktrees))
	}
	a.dropSession(closeOne)
	g = groupAt(t, a, mainDir)
	if !g.CanWorktree || len(g.Worktrees) != 3 || len(g.History) != 1 {
		t.Fatalf("dropSession wiped worktrees/history: can=%v wt=%d hist=%d", g.CanWorktree, len(g.Worktrees), len(g.History))
	}
}

func TestWorktreeCancelRetargetAndNoShownActions(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	const (
		mainDir = "/home/u/app"
		featDir = "/home/u/app/.phroura/worktrees/feat"
	)
	runGate := make(chan struct{}, 4)
	var idMu sync.Mutex
	nextID := 99
	jobs := make(chan proto.GitJob, 4)
	f := &worktreeServe{
		worktrees: func(repo string) (proto.GitWorktreesResult, error) {
			return proto.GitWorktreesResult{
				Current: repo,
				Worktrees: []proto.GitWorktree{
					{Path: mainDir, Branch: "main", Main: true, Changes: intPtr(0)},
					{Path: featDir, Branch: "feat", Changes: intPtr(0)},
				},
			}, nil
		},
		changesFor: func(repo string) (proto.GitChangesResult, error) {
			return proto.GitChangesResult{Root: repo, Branch: "main"}, nil
		},
		gitRun: func(p proto.GitRunParams) (proto.GitRunResult, error) {
			<-runGate
			idMu.Lock()
			id := fmt.Sprintf("gj_%d", nextID)
			nextID++
			idMu.Unlock()
			return proto.GitRunResult{Job: id}, nil
		},
		jobs: jobs,
	}

	a, p, c := worktreeApp(t, f, now, []localstate.Project{{Dir: mainDir}})
	a.m.Settings.Agents = []view.Agent{{Kind: proto.AgentClaude, Name: "Claude", Command: "claude", Resume: "claude --resume {id}"}}
	until(t, p.drain, func() bool {
		g, ok := findGroup(a, mainDir)
		return ok && g.CanWorktree
	})

	// 1. DoOpenChanges and DoBrowseProject when m.Shown == "" open visible tabs in m.Right (not Unowned).
	a.m.Settings.OpenIn = view.OpenInRight
	a.m.Shown = ""
	a.m.Panes.RightHidden = true
	a.do(view.Action{Kind: view.DoBrowseProject, Dir: featDir})
	if a.m.Panes.RightHidden || len(a.m.Right.Tabs) == 0 || len(a.m.Unowned) != 0 {
		t.Fatalf("DoBrowseProject without Shown failed: hidden=%v tabs=%d unowned=%d", a.m.Panes.RightHidden, len(a.m.Right.Tabs), len(a.m.Unowned))
	}
	a.m.Panes.RightHidden = true
	a.do(view.Action{Kind: view.DoOpenChanges, Dir: featDir})
	until(t, p.drain, func() bool { return len(a.m.Right.Tabs) == 2 && !a.m.Panes.RightHidden })
	if len(a.m.Unowned) != 0 {
		t.Fatalf("DoOpenChanges without Shown went to Unowned: %+v", a.m.Unowned)
	}
	diffTabID := a.m.Right.Tabs[1].ID
	tab := a.rightTabs[diffTabID].(*diffTab)
	until(t, p.drain, func() bool { return tab.diff.Repo == featDir && tab.diff.State == view.DiffReady })

	// 2. DoGitCancel pressed while git.run RPC is still in flight cancels once git.run replies,
	// and retargeting tab during creation prevents completion from yanking it back.
	a.do(view.Action{Kind: view.DoNewWorktree, Dir: mainDir, Tab: diffTabID, Name: "feat-2", Base: "main"})
	until(t, p.drain, func() bool { return len(f.gitRuns()) == 1 })
	a.retargetDiff(tab, mainDir)
	a.do(view.Action{Kind: view.DoGitCancel, Tab: diffTabID})
	runGate <- struct{}{}
	until(t, p.drain, func() bool { return len(f.gitCanceled()) == 1 })
	if f.gitCanceled()[0] != "gj_99" {
		t.Fatalf("canceled jobs = %v, want [gj_99]", f.gitCanceled())
	}
	jobs <- proto.GitJob{Job: "gj_99", Repo: mainDir, Op: proto.GitRunWorktreeAdd, State: proto.GitJobDone, Worktree: &proto.GitJobWorktree{Path: featDir, Branch: "wt/feat"}}
	until(t, p.drain, func() bool { return len(a.worktrees.jobs) == 0 })
	if tab.requestRepo != mainDir && tab.diff.Repo != mainDir {
		t.Fatalf("late job event yanked retargeted diff tab away from mainDir: req=%s repo=%s", tab.requestRepo, tab.diff.Repo)
	}

	// 3. DoGitCancel after git.run answered cancels the registered worktree job.
	until(t, p.drain, func() bool { return tab.diff.Repo == mainDir && tab.diff.State == view.DiffReady })
	a.do(view.Action{Kind: view.DoRemoveWorktree, Dir: mainDir, Tab: diffTabID, Path: featDir, Branch: "feat"})
	runGate <- struct{}{}
	until(t, p.drain, func() bool { return len(a.worktrees.jobs) == 1 })
	a.do(view.Action{Kind: view.DoGitCancel, Tab: diffTabID})
	until(t, p.drain, func() bool { return len(f.gitCanceled()) == 2 })
	if f.gitCanceled()[1] != "gj_100" {
		t.Fatalf("post-answer canceled = %v, want [..., gj_100]", f.gitCanceled())
	}
	jobs <- proto.GitJob{Job: "gj_100", Repo: mainDir, Op: proto.GitRunWorktreeRemove, State: proto.GitJobCanceled}
	until(t, p.drain, func() bool { return len(a.worktrees.jobs) == 0 && tab.diff.Job.State == view.GitJobCanceled })

	// 4. Stale pre-restart git.run answer arriving after gitLost increments marks its own job Lost
	// without overwriting or wiping a newer job in the new serve generation.
	a.do(view.Action{Kind: view.DoNewWorktree, Dir: mainDir, Tab: diffTabID, Name: "feat-3", Base: "main"})
	until(t, p.drain, func() bool { return len(f.gitRuns()) == 3 })
	c.gitLost++
	a.worktreeJobsLost(c)
	newer := &worktreeJob{conn: c, op: proto.GitRunWorktreeAdd, repo: mainDir, name: "newer"}
	a.worktrees.jobs["gj_101"] = newer
	runGate <- struct{}{}
	until(t, p.drain, func() bool { return tab.diff.Job != nil && tab.diff.Job.State == view.GitJobLost })
	if a.worktrees.jobs["gj_101"] != newer {
		t.Fatalf("stale git.run reply overwrote or deleted newer job: %+v", a.worktrees.jobs["gj_101"])
	}
}

func TestWorktreeQueueCancellationOwnershipAndStaleInvalidation(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	const (
		mainDir = "/home/u/app"
		extDir  = "/home/u/ext-review"
		extCWD  = "/home/u/ext-review/pkg"
	)

	var mu sync.Mutex
	inFlight := 0
	maxInFlight := 0
	extLooks := 0
	gate := make(chan struct{})
	released := false
	isNonGit := false

	f := &worktreeServe{
		snapshot: proto.TmuxSnapshot{
			Sessions: []proto.TmuxSession{
				{ID: "$1", Name: "ph-app-1", Path: mainDir, Windows: []proto.TmuxWindow{{Active: true, Panes: []proto.TmuxPane{{Active: true, CWD: mainDir}}}}},
			},
		},
		worktrees: func(repo string) (proto.GitWorktreesResult, error) {
			mu.Lock()
			inFlight++
			if inFlight > maxInFlight {
				maxInFlight = inFlight
			}
			shouldBlock := !released && strings.HasPrefix(repo, "/home/u/cand-")
			nonGit := isNonGit && repo == mainDir
			if repo == extDir {
				extLooks++
			}
			mu.Unlock()
			if shouldBlock {
				<-gate
			}
			mu.Lock()
			inFlight--
			mu.Unlock()
			if nonGit {
				return proto.GitWorktreesResult{}, proto.Errorf(proto.CodeNotFound, "not a repo")
			}
			if repo == extDir || repo == mainDir {
				return proto.GitWorktreesResult{
					Current: repo,
					Worktrees: []proto.GitWorktree{
						{Path: mainDir, Branch: "main", Main: true, Changes: intPtr(0)},
						{Path: extDir, Branch: "review", Changes: intPtr(0)},
					},
				}, nil
			}
			return proto.GitWorktreesResult{}, proto.Errorf(proto.CodeNotFound, "not a repo")
		},
	}

	// Build 70 recent history directories (> candidate cap 20).
	for i := range 70 {
		f.sessions = append(f.sessions, proto.AgentSession{
			Agent:     proto.AgentClaude,
			ID:        fmt.Sprintf("conv-%d", i),
			CWD:       fmt.Sprintf("/home/u/cand-%02d", i),
			UpdatedAt: now.Add(-time.Duration(i+1) * time.Minute).UTC().Format(time.RFC3339),
		})
	}

	a, p, c := worktreeApp(t, f, now, []localstate.Project{{Dir: mainDir}})
	a.m.Settings.Agents = []view.Agent{{Kind: proto.AgentClaude, Name: "Claude", Command: "claude", Resume: "claude --resume {id}"}}
	until(t, p.drain, func() bool {
		g, ok := findGroup(a, mainDir)
		return ok && len(g.Worktrees) == 2 && len(a.history) == 70
	})
	close(gate)
	mu.Lock()
	released = true
	mu.Unlock()
	until(t, p.drain, func() bool {
		a.initWorktrees()
		return a.worktrees.inFlight == 0 && len(a.worktrees.queue) == 0
	})

	mu.Lock()
	candLooks := 0
	for _, dir := range f.looks {
		if strings.HasPrefix(dir, "/home/u/cand-") {
			candLooks++
		}
	}
	gotMax := maxInFlight
	mu.Unlock()
	if candLooks > 20 {
		t.Fatalf("probed %d recent candidate dirs (> 20 cap)", candLooks)
	}
	if gotMax > maxConcurrentWorktreeChecks {
		t.Fatalf("concurrent git.worktrees = %d, want <= %d", gotMax, maxConcurrentWorktreeChecks)
	}

	// Uncached external worktree NewSession resolves ownership BEFORE choosing tmux session name.
	delete(a.worktrees.repos, mainDir)
	clear(a.worktrees.byPath)
	a.rebuildGroups(a.m.Groups)
	a.do(view.Action{Kind: view.DoNewSession, Dir: extDir})
	until(t, p.drain, func() bool {
		return len(f.newSessions()) == 1 && a.tmux != nil &&
			slices.ContainsFunc(a.tmux.Sessions, func(s proto.TmuxSession) bool { return s.Name == "ph-app-2" })
	})
	if got := f.newSessions()[0]; got.Name != "ph-app-2" || got.CWD != extDir {
		t.Fatalf("uncached external worktree named %+v, want ph-app-2 in %s", got, extDir)
	}
	if len(a.projects.List) != 1 || extLooks == 0 {
		t.Fatalf("expected ext worktree ownership lookup without adding project; projects=%+v extLooks=%d", a.projects.List, extLooks)
	}

	// placeSession must preserve multi-worktree Group.Worktrees decoration.
	if g := groupAt(t, a, mainDir); len(g.Worktrees) != 2 {
		t.Fatalf("placeSession dropped worktree headers: %+v", g)
	}

	// noteVanished must prefer hook st.cwd over pane ts.Path.
	if a.statuses == nil {
		a.statuses = map[string]agentStatus{}
	}
	a.statuses["ph-app-2"] = agentStatus{kind: proto.AgentClaude, id: "conv-vanish", cwd: extCWD}
	a.applyTmux(proto.TmuxSnapshot{})
	res, ok := a.resumable["ph-app-2"]
	if !ok || res.conversation.CWD != extCWD {
		t.Fatalf("noteVanished lost hook cwd: ok=%v res=%+v", ok, res)
	}

	// GitCancelConn must not cancel gj_900 on a new serve connection after serve restart.
	conn1 := &proto.Conn{}
	wj := &worktreeJob{
		conn:      c,
		serveConn: conn1, // differs from serveClient's current conn
		op:        proto.GitRunWorktreeAdd,
		repo:      mainDir,
		name:      "x",
		tab:       "diff-1",
		viewJob:   &view.GitJob{Op: proto.GitRunWorktreeAdd, State: view.GitJobRunning},
	}
	a.worktrees.jobs["gj_900"] = wj
	a.sendWorktreeGitCancel(c, conn1, "gj_900")
	a.workers.Wait()
	if cancels := f.gitCanceled(); len(cancels) != 0 {
		t.Fatalf("cross-generation GitCancelConn sent cancel %v", cancels)
	}

	// noteNonGitDir must invalidate previously cached repo mapping.
	mu.Lock()
	isNonGit = true
	mu.Unlock()
	a2, p2, c2 := worktreeApp(t, f, now, []localstate.Project{{Dir: mainDir}})
	a2.noteRepoWorktrees(c2, mainDir, proto.GitWorktreesResult{Current: mainDir, Worktrees: []proto.GitWorktree{{Path: mainDir, Branch: "main", Main: true}}})
	a2.noteNonGitDir(c2, mainDir)
	p2.drain()
	if a2.repoContainingDir(mainDir) != nil {
		t.Fatalf("noteNonGitDir kept stale repo cache")
	}
}

// A project kept for a directory inside a managed worktree is deeper than the
// repository's, and the left column groups the session under it.
func TestNewSessionInManagedTreeTakesDeeperKeptProject(t *testing.T) {
	const (
		mainDir = "/x/app"
		deep    = mainDir + "/.phroura/worktrees/auth/pkg"
	)
	f := &worktreeServe{
		worktrees: func(string) (proto.GitWorktreesResult, error) {
			return listing(mainDir, proto.GitWorktree{Path: mainDir, Branch: "main", Main: true}), nil
		},
	}
	a, p, _ := worktreeApp(t, f, time.Unix(1_700_000_000, 0), []localstate.Project{{Dir: mainDir}, {Dir: deep}})
	until(t, p.drain, func() bool { return a.tmuxAvailable })
	a.do(view.Action{Kind: view.DoNewSession, Dir: deep})
	until(t, p.drain, func() bool { return len(f.newSessions()) == 1 && len(a.creating) == 0 })
	if got := f.newSessions()[0]; got.Name != "ph-pkg-1" || got.CWD != deep {
		t.Fatalf("created session = %+v, want ph-pkg-1 in %s", got, deep)
	}
}

// A tree the previous listing showed and a truncated one cut off keeps its
// section while a session works in it; one without sessions is dropped.
func TestWorktreeTruncationKeepsPushedOutTreeWithSession(t *testing.T) {
	const mainDir = "/x/app"
	f := &worktreeServe{
		worktrees: func(repo string) (proto.GitWorktreesResult, error) {
			if repo != mainDir {
				return proto.GitWorktreesResult{}, proto.Errorf(proto.CodeInternalError, "not now")
			}
			return listing(mainDir, proto.GitWorktree{Path: mainDir, Branch: "main", Main: true}), nil
		},
	}
	a, p, c := worktreeApp(t, f, time.Unix(1_700_000_000, 0), []localstate.Project{{Dir: mainDir}})
	until(t, p.drain, func() bool { return a.tmuxAvailable })
	trees := []proto.GitWorktree{{Path: mainDir, Branch: "main", Main: true}}
	for i := 2; i <= proto.MaxGitWorktrees; i++ {
		trees = append(trees, proto.GitWorktree{Path: fmt.Sprintf("/x/w%02d", i), Branch: fmt.Sprintf("b%02d", i)})
	}
	a.noteRepoWorktrees(c, mainDir, proto.GitWorktreesResult{Current: mainDir, Worktrees: trees, Truncated: true})
	a.applyTmux(proto.TmuxSnapshot{Sessions: []proto.TmuxSession{tmuxSession("deep", "/x/w32/pkg", 0)}})
	if got := a.worktreeRootForDir("/x/w32/pkg"); got != "/x/w32" {
		t.Fatalf("before: root = %q", got)
	}
	// Two trees sort ahead: w31 and w32 fall off the end.
	next := append([]proto.GitWorktree{trees[0], {Path: "/x/w00", Branch: "b00"}, {Path: "/x/w01", Branch: "b01"}}, trees[1:len(trees)-2]...)
	a.noteRepoWorktrees(c, mainDir, proto.GitWorktreesResult{Current: mainDir, Worktrees: next, Truncated: true})
	if got := a.worktreeRootForDir("/x/w32/pkg"); got != "/x/w32" {
		t.Fatalf("pushed-out tree with a session: root = %q, want /x/w32", got)
	}
	if got := a.worktreeRootForDir("/x/w31/pkg"); got == "/x/w31" {
		t.Fatal("pushed-out tree without sessions was kept")
	}
	// A direct lookup can identify the omitted tree as Current, even
	// without a session. An authoritative listing can then drop it.
	a.noteRepoWorktrees(c, "/x/w31", proto.GitWorktreesResult{Current: "/x/w31", Worktrees: next, Truncated: true})
	g := groupAt(t, a, mainDir)
	if !slices.ContainsFunc(g.Worktrees, func(w view.ProjectWorktree) bool { return w.Path == "/x/w31" }) {
		t.Fatal("directly observed current tree without sessions was hidden")
	}
	a.noteRepoWorktrees(c, mainDir, listing(mainDir, next[0]))
	g = groupAt(t, a, mainDir)
	if len(g.Worktrees) != 0 || a.worktreeRootForDir("/x/w31/pkg") != "" {
		t.Fatalf("omitted tree survived a complete listing: %+v", g.Worktrees)
	}
}

// worktree.add's warning (.phroura/ still not ignored) is shown, not dropped.
func TestWorktreeAddWarningIsNotified(t *testing.T) {
	const (
		mainDir  = "/home/u/app"
		featDir  = "/home/u/app/.phroura/worktrees/feat-ui"
		addJobID = "gj_1"
	)
	jobs := make(chan proto.GitJob, 1)
	f := &worktreeServe{
		worktrees: func(repo string) (proto.GitWorktreesResult, error) {
			return listing(repo, proto.GitWorktree{Path: mainDir, Branch: "main", Main: true}), nil
		},
		gitRun: func(p proto.GitRunParams) (proto.GitRunResult, error) {
			return proto.GitRunResult{Job: addJobID}, nil
		},
		jobs: jobs,
	}
	a, p, _ := worktreeApp(t, f, time.Unix(1_700_000_000, 0), []localstate.Project{{Dir: mainDir}})
	until(t, p.drain, func() bool {
		g, ok := findGroup(a, mainDir)
		return ok && g.CanWorktree
	})
	a.do(view.Action{Kind: view.DoNewWorktree, Dir: mainDir, Project: "app", Name: "feat-ui"})
	until(t, p.drain, func() bool { return len(f.gitRuns()) == 1 })
	jobs <- proto.GitJob{Job: addJobID, Repo: mainDir, Op: proto.GitRunWorktreeAdd, State: proto.GitJobDone,
		Worktree: &proto.GitJobWorktree{Path: featDir, Branch: "wt/feat-ui", Warning: ".phroura/ is still not ignored"}}
	until(t, p.drain, func() bool {
		return slices.ContainsFunc(a.m.Notices, func(n view.Notice) bool { return n.Text == view.NoticeWorktreeCreatedNotIgnored })
	})
	if slices.ContainsFunc(a.m.Notices, func(n view.Notice) bool { return n.Text == view.NoticeWorktreeCreated }) {
		t.Fatalf("plain created notice shown as well: %+v", a.m.Notices)
	}
}

func TestWorktreeRemoveWarningsAreLocalizedByMeaning(t *testing.T) {
	const branch = "wt/feat-ui"
	for _, state := range []string{proto.GitJobDone, proto.GitJobCanceled} {
		t.Run(state, func(t *testing.T) {
			a, _, c := worktreeApp(t, &worktreeServe{}, time.Unix(1_700_000_000, 0), nil)
			a.initWorktrees()
			for _, tc := range []struct {
				warning string
				notice  view.NoticeText
				arg     string
			}{
				{"worktree removed, but branch " + branch + " was not deleted (context canceled)", view.NoticeWorktreeRemovedBranchKept, branch},
				{"worktree removed, but branch " + branch + " was deleted while another worktree checked it out and could not be restored; recreate it with: git branch " + branch + " abc1234", view.NoticeWorktreeRemovedBranchUncertain, branch},
				{"unexpected server text\x1b[31m", view.NoticeWorktreeRemovedWarning, ""},
				{"", view.NoticeWorktreeRemovedBranchKept, branch},
			} {
				a.m.Notices = nil
				a.worktrees.jobs["gj_1"] = &worktreeJob{conn: c, name: "feat-ui", deleteBranch: true}
				a.worktreeJobEnded(c, proto.GitJob{Job: "gj_1", Op: proto.GitRunWorktreeRemove, State: state,
					Worktree: &proto.GitJobWorktree{Branch: branch, Warning: tc.warning}})
				want := []view.Notice{{Level: view.NoticeWarning, Text: tc.notice, Arg: tc.arg}}
				if !slices.Equal(a.m.Notices, want) {
					t.Errorf("warning %q: got %+v, want %+v", tc.warning, a.m.Notices, want)
				}
			}
		})
	}
}

// A remove with neither branch nor HEAD would bind to nothing; it is refused
// before anything is sent.
func TestWorktreeRemoveNeedsAnIdentity(t *testing.T) {
	const mainDir = "/home/u/app"
	f := &worktreeServe{
		worktrees: func(repo string) (proto.GitWorktreesResult, error) {
			return listing(repo, proto.GitWorktree{Path: mainDir, Branch: "main", Main: true}), nil
		},
	}
	a, p, _ := worktreeApp(t, f, time.Unix(1_700_000_000, 0), []localstate.Project{{Dir: mainDir}})
	until(t, p.drain, func() bool {
		g, ok := findGroup(a, mainDir)
		return ok && g.CanWorktree
	})
	a.do(view.Action{Kind: view.DoRemoveWorktree, Dir: mainDir, Path: "/x/w33", On: true})
	p.drain()
	if len(f.gitRuns()) != 0 {
		t.Fatalf("sent %+v", f.gitRuns())
	}
	if !slices.ContainsFunc(a.m.Notices, func(n view.Notice) bool { return n.Text == view.NoticeWorktreeFailed }) {
		t.Fatalf("notices = %+v", a.m.Notices)
	}
}
