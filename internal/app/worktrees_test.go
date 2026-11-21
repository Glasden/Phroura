package app

import (
	"context"
	"io"
	"net"
	"reflect"
	"slices"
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
		return ok && len(g.Worktrees) == 3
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
	wantRem := proto.GitRunParams{Repo: mainDir, Op: proto.GitRunWorktreeRemove, Worktree: featDir, Force: true, DeleteBranch: true}
	if got := f.gitRuns()[2]; !reflect.DeepEqual(got, wantRem) {
		t.Fatalf("git.run remove = %+v, want %+v", got, wantRem)
	}
	jobs <- proto.GitJob{
		Job:      okJobID,
		Repo:     mainDir,
		Op:       proto.GitRunWorktreeRemove,
		State:    proto.GitJobDone,
		Worktree: &proto.GitJobWorktree{Path: featDir, Branch: "feat-ui"},
	}
	until(t, p.drain, func() bool { return tab.diff.Repo == mainDir && tab.diff.State == view.DiffReady })
	if !slices.ContainsFunc(a.m.Notices, func(n view.Notice) bool { return n.Text == view.NoticeWorktreeRemoved }) {
		t.Fatalf("expected NoticeWorktreeRemoved toast, got %+v", a.m.Notices)
	}
}
