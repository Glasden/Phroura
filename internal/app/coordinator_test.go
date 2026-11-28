package app

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"phroura/internal/localsettings"
	"phroura/internal/localstate"
	"phroura/internal/proto"
	"phroura/internal/ui/view"
	"phroura/internal/ui/widget"
)

func TestCoordinatorSettingFollowsServerLayer(t *testing.T) {
	o := shellOptions(t)
	o.StatePath = writeRecent(t, localstate.Host{Target: "a", Used: time.Unix(1, 0)})
	o.Settings = &settingsRecorder{value: localsettings.Snapshot{CoordinatorSystem: "before upgrade"}}
	store := o.Settings.(*settingsRecorder)
	s := loadedShell(t, o)
	if store.value.TopServer().CoordinatorSystem != "before upgrade" || store.value.Servers["a"].CoordinatorSystem != "before upgrade" {
		t.Fatal("upgrade did not copy the top-level explanation to a")
	}
	s.Connect("b")
	m := s.Model()
	if m.ServerCard == nil || !m.Settings.CoordinatorDefault || m.Settings.CoordinatorSystem != proto.DefaultCoordinatorSystem {
		t.Fatal("an undecided server did not show the default")
	}
	m.Do(view.Action{Kind: view.DoResetCoordinatorSystem})
	s.AfterFrame()
	if m.ServerCard == nil {
		t.Fatal("resetting an already default setting decided the card")
	}
	m.Do(view.Action{Kind: view.DoServerSettingsCopy, Name: "a"})
	s.AfterFrame()
	if m.ServerCard != nil || store.value.Servers["b"].CoordinatorSystem != "before upgrade" || m.Settings.CoordinatorDefault {
		t.Fatal("copying a server layer did not copy its explanation")
	}
	const custom = "  首行\r\n\n\tsecond line  \n"
	m.Do(view.Action{Kind: view.DoSetCoordinatorSystem, System: custom})
	s.AfterFrame()
	if m.Settings.CoordinatorSystem != custom || m.Settings.CoordinatorDefault || store.value.Servers["b"].CoordinatorSystem != custom {
		t.Fatal("edited multiline explanation changed or was saved to the wrong layer")
	}
	for _, invalid := range []string{"bad\x00text", "bad\x1btext", string([]byte{0xff}), strings.Repeat("界", proto.MaxSpawnSystemBytes/3+1)} {
		m.Notices = nil
		m.Do(view.Action{Kind: view.DoSetCoordinatorSystem, System: invalid})
		s.AfterFrame()
		if m.Settings.CoordinatorSystem != custom || store.value.Servers["b"].CoordinatorSystem != custom ||
			!slices.Contains(m.Notices, view.Notice{Level: view.NoticeError, Text: view.NoticeCoordinatorSystem}) {
			t.Fatal("an invalid explanation changed the setting or produced no notice")
		}
	}
	m.Do(view.Action{Kind: view.DoResetCoordinatorSystem})
	s.AfterFrame()
	if !m.Settings.CoordinatorDefault || m.Settings.CoordinatorSystem != proto.DefaultCoordinatorSystem ||
		store.value.Servers["b"].CoordinatorSystem != "" || store.value.Servers["a"].CoordinatorSystem != "before upgrade" {
		t.Fatal("restoring the default did not clear just the edited server's override")
	}
	s.Connect("c")
	m = s.Model()
	m.Do(view.Action{Kind: view.DoSetCoordinatorSystem, System: custom})
	s.AfterFrame()
	if m.ServerCard != nil || store.value.Servers["c"].CoordinatorSystem != custom {
		t.Fatal("a custom explanation did not decide the server card")
	}
}

func TestCoordinatorSettingBeforeFirstConnection(t *testing.T) {
	o := shellOptions(t)
	store := serverStore(map[string]localsettings.Server{})
	o.Settings = store
	s := loadedShell(t, o)
	s.Model().Do(view.Action{Kind: view.DoSetCoordinatorSystem, System: "first server\nonly"})
	s.AfterFrame()
	s.Connect("first")
	s.app.o.Connected()
	if store.value.TopServer().CoordinatorSystem != "first server\nonly" ||
		store.value.Servers["first"].CoordinatorSystem != "first server\nonly" ||
		s.Model().Settings.CoordinatorDefault {
		t.Fatal("the first server did not take the explanation edited before connecting")
	}
}

func TestCoordinatorPublicationEnablesEntryAfterAcknowledgement(t *testing.T) {
	gate := make(chan struct{})
	f := &fakeServe{launchGate: gate, launchError: proto.Errorf(proto.CodeInternalError, "publish failed")}
	a, platform := serveApp(t, f)
	c := a.current
	a.m.ServerCard = &view.ServerCard{}
	until(t, platform.drain, func() bool { return c.launchReady && c.modelsReady })
	entry := func(want view.CoordinatorAvailability) {
		t.Helper()
		if reason, show := a.m.CoordinatorEntry(proto.AgentClaude); !show || reason != want {
			t.Fatalf("coordinator entry reason = %q, visible = %v, want %q", reason, show, want)
		}
	}
	entry(view.CoordinatorUnsynced)
	if len(f.published()) != 0 {
		t.Fatal("published before deciding the server card")
	}
	a.m.ServerCard = nil
	a.syncSettings()
	until(t, platform.drain, func() bool { return len(f.published()) == 1 })
	entry(view.CoordinatorUnsynced)
	if p := f.published()[0]; p.Coordinator == nil || p.Coordinator.System != proto.DefaultCoordinatorSystem {
		t.Fatal("the first publication did not include the effective default")
	}
	close(gate)
	until(t, platform.drain, func() bool { return !c.launchBusy })
	entry(view.CoordinatorUnsynced)
	a.do(view.Action{Kind: view.DoNewCoordinatorSession, Agent: proto.AgentClaude, Dir: "/not-added"})
	if !slices.Contains(a.m.Notices, view.Notice{Level: view.NoticeError, Text: view.NoticeNewUnavailable}) ||
		len(f.sent()) != 0 || len(a.projects.List) != 0 {
		t.Fatal("an unsynced coordinator action did not stop with a notice")
	}

	nextGate := make(chan struct{})
	f.mu.Lock()
	f.launchError = nil
	f.launchGate = nextGate
	f.mu.Unlock()
	const custom = "custom\n说明"
	a.do(view.Action{Kind: view.DoSetCoordinatorSystem, System: custom})
	until(t, platform.drain, func() bool { return len(f.published()) == 2 })
	entry(view.CoordinatorUnsynced)
	close(nextGate)
	until(t, platform.drain, func() bool { return len(f.published()) == 2 && !c.launchBusy })
	entry(view.CoordinatorAvailable)
	if p := f.published()[1]; p.Coordinator == nil || p.Coordinator.System != custom {
		t.Fatal("changing the explanation did not republish it")
	}
	a.m.Settings.Subagents.Off = true
	entry(view.CoordinatorOff)
	a.m.Settings.Subagents.Off = false
	a.m.Host.State = view.ConnReconnecting
	entry(view.CoordinatorOffline)
	a.m.Host.State = view.ConnConnected
	entry(view.CoordinatorAvailable)
	a.do(view.Action{Kind: view.DoResetCoordinatorSystem})
	until(t, platform.drain, func() bool { return len(f.published()) == 3 && !c.launchBusy })
	if p := f.published()[2]; p.Coordinator == nil || p.Coordinator.System != proto.DefaultCoordinatorSystem {
		t.Fatal("resetting the explanation did not republish the default")
	}
}

func TestCoordinatorNewSessionUsesLaunchStart(t *testing.T) {
	calls := make(chan proto.LaunchStartParams, 3)
	const worktree = "/home/u/repo/.phroura/worktrees/job"
	f := &fakeServe{extra: func(_ context.Context, req *proto.Request) (any, error) {
		if req.Method != proto.MethodLaunchStart {
			return nil, proto.Errorf(proto.CodeMethodNotFound, "unknown method")
		}
		var p proto.LaunchStartParams
		if err := req.Decode(&p); err != nil {
			return nil, err
		}
		calls <- p
		switch p.CWD {
		case "/home/u/scratch":
			return proto.LaunchStartResult{Name: "ph-scratch-7"}, nil
		case worktree:
			return proto.LaunchStartResult{Name: "ph-job-4"}, nil
		default:
			return nil, proto.Errorf(proto.CodeNotFound, "missing folder")
		}
	}}
	a, platform := serveApp(t, f)
	until(t, platform.drain, func() bool { return a.m.CoordinatorSynced && !a.m.ListHeld })
	a.m.TermSize.Cols, a.m.TermSize.Rows = 132, 41
	a.do(view.Action{Kind: view.DoNewCoordinatorSession, Agent: proto.AgentClaude, Dir: "~/scratch"})
	until(t, platform.drain, func() bool { return a.hasRow("ph-scratch-7") })
	if got, want := <-calls, (proto.LaunchStartParams{Agent: proto.AgentClaude, CWD: "/home/u/scratch", Role: proto.RoleCoordinator, Cols: 132, Rows: 41}); got != want {
		t.Fatalf("launch.start = %+v, want %+v", got, want)
	}
	if a.sessionDir("ph-scratch-7") != "/home/u/scratch" || len(a.projects.List) != 1 ||
		groupAt(t, a, "/home/u/scratch").Sessions[0].Name != "ph-scratch-7" {
		t.Fatal("launch did not place the returned session and persist its new project")
	}

	a.do(view.Action{Kind: view.DoAddProject, Dir: "/home/u/repo"})
	a.do(view.Action{Kind: view.DoNewCoordinatorSession, Agent: proto.AgentClaude, Project: "repo", Dir: worktree})
	until(t, platform.drain, func() bool { return a.hasRow("ph-job-4") })
	if got := <-calls; got.CWD != worktree || got.Role != proto.RoleCoordinator {
		t.Fatalf("worktree launch = %+v", got)
	}
	if len(a.projects.List) != 2 || groupAt(t, a, "/home/u/repo").Sessions[0].Name != "ph-job-4" {
		t.Fatal("worktree launch did not join its owning project")
	}

	a.do(view.Action{Kind: view.DoNewCoordinatorSession, Agent: proto.AgentClaude, Dir: "/missing"})
	until(t, platform.drain, func() bool {
		return slices.Contains(a.m.Notices, view.Notice{Level: view.NoticeError, Text: view.NoticeNewFailed})
	})
	if got := <-calls; got.CWD != "/missing" || len(a.projects.List) != 2 || len(f.sent()) != 0 {
		t.Fatal("failed coordinator launch persisted a project or called tmux.newSession")
	}
}

func TestCoordinatorResumeFromHistoryUsesLaunchStart(t *testing.T) {
	const dir = "/home/u/proj"
	history := conversation(proto.AgentClaude, "coordinator-id", dir, "coordinator conversation", time.Now())
	history.Role = proto.RoleCoordinator
	ordinary := conversation(proto.AgentClaude, "ordinary-id", dir, "ordinary conversation", time.Now())
	ordinary.Role = "future-role"
	calls := make(chan proto.LaunchStartParams, 1)
	f := &fakeServe{sessions: []proto.AgentSession{history, ordinary}, extra: func(_ context.Context, req *proto.Request) (any, error) {
		if req.Method != proto.MethodLaunchStart {
			return nil, proto.Errorf(proto.CodeMethodNotFound, "unknown method")
		}
		var p proto.LaunchStartParams
		if err := req.Decode(&p); err != nil {
			return nil, err
		}
		calls <- p
		return proto.LaunchStartResult{Name: "ph-proj-8"}, nil
	}}
	a, platform := serveApp(t, f)
	a.do(view.Action{Kind: view.DoAddProject, Dir: dir})
	until(t, platform.drain, func() bool { return a.m.CoordinatorSynced && len(a.history) == 2 })
	rows := groupAt(t, a, dir).History
	if !slices.ContainsFunc(rows, func(row view.Conversation) bool { return row.ID == history.ID && row.Role == proto.RoleCoordinator }) ||
		!slices.ContainsFunc(rows, func(row view.Conversation) bool { return row.ID == ordinary.ID && row.Role == "" }) {
		t.Fatal("history did not carry recognized roles only")
	}

	a.m.Settings.Subagents.Off = true
	a.do(view.Action{Kind: view.DoResume, Agent: proto.AgentClaude, Dir: dir, ID: history.ID})
	until(t, platform.drain, func() bool { return a.hasRow("ph-proj-8") })
	if got, want := <-calls, (proto.LaunchStartParams{Agent: proto.AgentClaude, CWD: dir, Role: proto.RoleCoordinator, Resume: history.ID}); got != want {
		t.Fatalf("coordinator resume = %+v, want %+v", got, want)
	}
	a.do(view.Action{Kind: view.DoResume, Agent: proto.AgentClaude, Dir: dir, ID: ordinary.ID})
	until(t, platform.drain, func() bool { return len(f.sent()) == 1 })
	if got := f.sent()[0]; got.Input != "claude --resume "+ordinary.ID || got.CWD != dir || len(calls) != 0 {
		t.Fatalf("ordinary resume = %+v", got)
	}
	a.do(view.Action{Kind: view.DoNewSession, Agent: proto.AgentClaude, Dir: dir})
	until(t, platform.drain, func() bool { return len(f.sent()) == 2 })
	if got := f.sent()[1]; got.Input != "claude" || got.CWD != dir || len(calls) != 0 {
		t.Fatalf("ordinary new session = %+v", got)
	}
}

func TestCoordinatorRoleInSnapshotAndResumableRow(t *testing.T) {
	const dir = "/home/u/proj"
	a := projectApp(t, localstate.Project{Dir: dir})
	claude := window(true, pane("%1", "claude", proto.AgentClaude, true))
	session := tmuxSession("ph-proj-1", dir, 0, claude)
	session.Role = proto.RoleCoordinator
	unknown := tmuxSession("ph-proj-2", dir, 0)
	unknown.Role = "future-role"
	a.applyTmux(proto.TmuxSnapshot{Socket: "/tmux", Sessions: []proto.TmuxSession{session, unknown}})
	if len(a.m.SessionRoles) != 1 || a.m.SessionRoles[session.Name] != proto.RoleCoordinator {
		t.Fatalf("unexpected snapshot roles: %v", a.m.SessionRoles)
	}
	a.applyStatus(status(session.Name, proto.StateIdle, proto.AgentClaude, "conversation"))
	a.applyTmux(proto.TmuxSnapshot{Socket: "/tmux"})
	got := groupAt(t, a, dir).Resumes[session.Name]
	if len(a.m.SessionRoles) != 0 || got.Role != proto.RoleCoordinator || got.ID != "conversation" ||
		a.resumeRole(view.Action{Session: session.Name, Agent: got.Agent, ID: got.ID}) != proto.RoleCoordinator {
		t.Fatalf("unexpected role after making the row resumable: %+v", got)
	}
	session.Role = ""
	a.applyTmux(proto.TmuxSnapshot{Socket: "/tmux", Sessions: []proto.TmuxSession{session}})
	if len(a.m.SessionRoles) != 0 || len(a.resumable) != 0 {
		t.Fatal("ordinary replacement retained a prior role")
	}
}

func TestCoordinatorResumeUsesHistoryOverStaleRole(t *testing.T) {
	const name, dir, id = "ph-proj-1", "/home/u/proj", "listed"
	live := tmuxSession(name, dir, 0, window(true, pane("%1", "claude", proto.AgentClaude, true)))
	live.Role = proto.RoleCoordinator
	launches := make(chan struct{}, 2)
	f := &fakeServe{
		snapshot: proto.TmuxSnapshot{Socket: "/tmux", Sessions: []proto.TmuxSession{live}},
		sessions: []proto.AgentSession{conversation(proto.AgentClaude, id, dir, "ordinary", time.Now())},
		extra: func(_ context.Context, req *proto.Request) (any, error) {
			if req.Method == proto.MethodLaunchStart {
				launches <- struct{}{}
				return nil, proto.Errorf(proto.CodeInvalidParams, "ordinary conversation")
			}
			return nil, proto.Errorf(proto.CodeMethodNotFound, "unknown method")
		},
	}
	a, platform := serveApp(t, f)
	until(t, platform.drain, func() bool { return len(a.history) == 1 && a.m.CoordinatorSynced })
	a.applyStatus(status(name, proto.StateIdle, proto.AgentClaude, id))
	a.applyTmux(proto.TmuxSnapshot{Socket: "/tmux"})
	if row := a.resumable[name]; row.conversation.Role != proto.RoleCoordinator {
		t.Fatal("test did not infer a stale coordinator role")
	}
	shown := groupAt(t, a, dir).Resumes[name]

	for i, act := range []view.Action{
		{Kind: view.DoResume, Session: name, Agent: proto.AgentClaude, Dir: dir, ID: id, Role: proto.RoleCoordinator},
		{Kind: view.DoResume, Agent: proto.AgentClaude, Dir: dir, ID: "unlisted", Role: proto.RoleCoordinator},
	} {
		a.do(act)
		until(t, platform.drain, func() bool { return len(f.sent()) > i || len(launches) != 0 })
		if len(launches) != 0 {
			t.Fatalf("resume of %s sent launch.start based on a stale role", act.ID)
		}
		if got := f.sent()[i]; got.Input != "claude --resume "+act.ID {
			t.Fatalf("ordinary resume input = %q", got.Input)
		}
	}
	if shown.ID != id || shown.Role != "" {
		t.Fatalf("resumable row did not use the listed role: %+v", shown)
	}
}

func TestCoordinatorLaunchReplacesSameNameDuringExitGrace(t *testing.T) {
	const name, dir = "ph-repo-1", "/home/u/repo"
	f := &fakeServe{extra: func(_ context.Context, req *proto.Request) (any, error) {
		if req.Method == proto.MethodLaunchStart {
			return proto.LaunchStartResult{Name: name}, nil
		}
		return nil, proto.Errorf(proto.CodeMethodNotFound, "unknown method")
	}}
	a, platform := serveApp(t, f)
	until(t, platform.drain, func() bool { return a.m.CoordinatorSynced && !a.m.ListHeld })
	closed := make(chan struct{})
	old := &terminalTab{id: "old", connection: a.current, close: func() { close(closed) }}
	a.terminals[name] = old
	a.addSession(name)
	var exit *fakeTimer
	a.after = func(d time.Duration, fn func()) func() {
		timer := &fakeTimer{d: d, fn: fn}
		if d == 2*time.Second {
			exit = timer
		}
		return func() { timer.stopped = true }
	}
	a.terminalExited(a.current, old)
	platform.drain()
	if exit == nil || a.m.Ended[name] {
		t.Fatal("old terminal is not in its exit grace period")
	}

	a.do(view.Action{Kind: view.DoNewCoordinatorSession, Agent: proto.AgentClaude, Dir: dir})
	until(t, platform.drain, func() bool { return a.sessionDir(name) == dir })
	exit.fn() // The old timer's callback may already have been posted.
	if a.terminals[name] == old || a.m.Ended[name] {
		t.Fatal("the new session reused the old terminal or inherited its exit mark")
	}
	if !exit.stopped {
		t.Fatal("the old terminal's exit timer was not canceled")
	}
	select {
	case <-closed:
	case <-time.After(time.Second):
		t.Fatal("the old terminal was not closed")
	}
}

// Serve names a coordinator session, and the name can be a resumable row's
// until the next snapshot: the row goes, so it does not resume the old
// conversation in place of the new session.
func TestCoordinatorLaunchTakesNameFromResumableRow(t *testing.T) {
	const name, old, dir = "ph-repo-1", "/home/u/old", "/home/u/repo"
	f := &fakeServe{extra: func(_ context.Context, req *proto.Request) (any, error) {
		if req.Method == proto.MethodLaunchStart {
			return proto.LaunchStartResult{Name: name}, nil
		}
		return nil, proto.Errorf(proto.CodeMethodNotFound, "unknown method")
	}}
	a, platform := serveApp(t, f)
	until(t, platform.drain, func() bool { return a.m.CoordinatorSynced && !a.m.ListHeld })
	a.do(view.Action{Kind: view.DoAddProject, Dir: old})
	a.do(view.Action{Kind: view.DoAddProject, Dir: dir})
	gone := tmuxSession(name, old, 0, window(true, pane("%1", "claude", proto.AgentClaude, true)))
	a.applyTmux(proto.TmuxSnapshot{Socket: "/tmux", Sessions: []proto.TmuxSession{gone}})
	a.applyStatus(status(name, proto.StateIdle, proto.AgentClaude, "old"))
	a.applyTmux(proto.TmuxSnapshot{Socket: "/tmux"})
	if _, ok := groupAt(t, a, old).Resumes[name]; !ok {
		t.Fatal("test did not make the ended session resumable")
	}

	named := func(s widget.Session) bool { return s.Name == name }
	a.do(view.Action{Kind: view.DoNewCoordinatorSession, Agent: proto.AgentClaude, Project: "repo", Dir: dir})
	until(t, platform.drain, func() bool { return slices.ContainsFunc(groupAt(t, a, dir).Sessions, named) })
	if _, ok := a.resumable[name]; ok {
		t.Fatal("the new session's name kept the old resumable row")
	}
	if _, ok := groupAt(t, a, old).Resumes[name]; ok || slices.ContainsFunc(groupAt(t, a, old).Sessions, named) {
		t.Fatal("the old project still offers to resume the old conversation")
	}
	g := groupAt(t, a, dir)
	if s := g.Sessions[slices.IndexFunc(g.Sessions, named)]; s.State == widget.SessionResumable {
		t.Fatalf("the new session's row is resumable: %+v", s)
	}
}
