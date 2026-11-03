package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"phroura/internal/conn"
	"phroura/internal/deploy"
	"phroura/internal/localstate"
	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

// Existing app fixtures have no real SSH peer for first-setup I/O.
func idleSetupExec(_ context.Context, _ *ssh.Client, _ string, o deploy.SetupOptions) (proto.SetupReport, error) {
	mode := proto.SetupApply
	if o.Check {
		mode = proto.SetupCheck
	} else if o.Remove {
		mode = proto.SetupRemove
	}
	r := proto.SetupReport{Mode: mode, Targets: []proto.SetupTarget{}}
	if !o.NoAgents {
		for _, spec := range proto.SetupAgents() {
			if len(o.Agents) > 0 && !slices.Contains(o.Agents, spec.Kind) {
				continue
			}
			for _, dir := range o.Dirs[spec.Kind] {
				r.Targets = append(r.Targets, proto.SetupTarget{Agent: spec.Kind, Kind: proto.SetupDirectory, Path: dir, Status: proto.SetupSkipped, Action: proto.SetupNone, Message: proto.SetupMessageDirectoryMissing})
			}
		}
	}
	file := func(t proto.SetupTarget) {
		if o.Check {
			t.Add, t.Remove = []proto.SetupChange{}, []proto.SetupChange{}
		} else if o.Remove {
			t.Remove = []proto.SetupChange{}
		} else {
			t.Add = []proto.SetupChange{}
		}
		r.Targets = append(r.Targets, t)
	}
	if o.Path {
		for _, rc := range []string{".bashrc", ".zshrc"} {
			file(proto.SetupTarget{Kind: proto.SetupPath, Path: path.Join(o.Home, rc), Status: proto.SetupSkipped, Action: proto.SetupNone, Message: proto.SetupMessageFileMissing})
		}
	}
	if o.Tmux && !o.Remove {
		running := false
		file(proto.SetupTarget{Kind: proto.SetupTmux, Path: "/home/u/.tmux.conf", Status: proto.SetupOK, Action: proto.SetupNone, Running: &running, Options: []string{}})
	}
	return r, nil
}

func setupPendingTarget(t *proto.SetupTarget) {
	t.Status, t.Action = proto.SetupMissing, proto.SetupUpdate
	t.Add = []proto.SetupChange{{Op: proto.SetupOpInsert, Line: 1, Text: "# owned\n"}}
}

func TestSetupDirs(t *testing.T) {
	agents := []view.Agent{{Kind: proto.AgentClaude, Roots: "~/.profiles/*\n~/custom\n/home/u/.claude\nrelative\n/home/u/a ' $(x)\n/home/u/control\x00"}, {Kind: proto.AgentCodex, Roots: "~/slots/*\nrelative\n~/codex-alt\n/ignored"}}
	o, ok := setupDirs("/home/u", agents, map[string][]string{proto.AgentClaude: {"/home/u/hook", "~/custom"}}, []proto.AgentSession{{Agent: proto.AgentClaude, Root: "/home/u/.profiles/slot"}, {Agent: proto.AgentCodex, Root: "/not-claude"}})
	want := []string{"/home/u/.claude", "/home/u/.profiles/slot", "/home/u/a ' $(x)", "/home/u/custom", "/home/u/hook"}
	if !ok || !slices.Equal(o.Dirs[proto.AgentClaude], want) || !slices.Equal(o.Dirs[proto.AgentCodex], []string{"/home/u/codex-alt"}) || !slices.Equal(o.Dirs[proto.AgentPi], []string{"/home/u/.pi/agent"}) || !o.Check {
		t.Fatalf("dirs %+v (%v)", o, ok)
	}
	fallback, ok := setupDirs("/home/u", nil, nil, nil)
	if !ok || !slices.Equal(fallback.Dirs[proto.AgentClaude], []string{"/home/u/.claude"}) || !slices.Equal(fallback.Dirs[proto.AgentCodex], []string{"/home/u/.codex"}) || !slices.Equal(fallback.Dirs[proto.AgentPi], []string{"/home/u/.pi/agent"}) {
		t.Fatal(fallback, ok)
	}
	for _, home := range []string{"", "~", "relative", "/home/\nsecret", "/home/*"} {
		if _, ok := setupDirs(home, agents, nil, nil); ok {
			t.Fatalf("accepted home %q", home)
		}
	}
	hooks := map[string][]string{proto.AgentClaude: {}}
	for i := 0; i < 100; i++ {
		hooks[proto.AgentClaude] = append(hooks[proto.AgentClaude], fmt.Sprintf("/slot/%d", i))
	}
	bounded, _ := setupDirs("/home/u", agents, hooks, nil)
	if len(bounded.Dirs[proto.AgentClaude]) != proto.MaxSessionRoots || !slices.Contains(bounded.Dirs[proto.AgentClaude], "/home/u/.claude") {
		t.Fatalf("unbounded or default lost: %+v", bounded)
	}
}

func TestSetupModels(t *testing.T) {
	r := proto.SetupReport{Targets: []proto.SetupTarget{{Kind: proto.SetupPath, Status: proto.SetupSkipped}, {Kind: proto.SetupPath, Status: proto.SetupSkipped}}}
	if got := setupPathReportModel(r, nil, ""); got.State != view.SetupNoRC {
		t.Fatal(got)
	}
	r.Targets[0].Status = proto.SetupMissing
	if got := setupPathReportModel(r, nil, ""); got.State != view.SetupPending {
		t.Fatal(got)
	}
	report := proto.SetupReport{Targets: []proto.SetupTarget{
		{Agent: proto.AgentClaude, Kind: proto.SetupDocs, Path: "/home/u/.claude/skills/phroura/SKILL.md", Status: proto.SetupMissing, Add: []proto.SetupChange{{Op: proto.SetupOpCreate, Text: "own"}}, Message: "private sentinel"},
		{Agent: proto.AgentCodex, Kind: proto.SetupNotify, Path: "/home/u/.codex/config.toml", Status: proto.SetupConflict, Message: "private sentinel"},
	}}
	m := setupAgentModel(report, nil, "")
	if m.State != view.SetupConflict || m.Failure != view.SetupFailureConflict || !m.NeedsAction || m.Targets[0].Directory != "/home/u/.claude" || m.Targets[1].Directory != "/home/u/.codex" || strings.Contains(fmt.Sprintf("%+v", m), "sentinel") {
		t.Fatalf("model %+v", m)
	}
	// An approval left to Codex stands for the item only once nothing here
	// is left to write, and asks for no "Enable".
	approval := proto.SetupReport{Targets: []proto.SetupTarget{
		{Agent: proto.AgentClaude, Kind: proto.SetupHooks, Path: "/home/u/.claude/settings.json", Status: proto.SetupOK},
		{Agent: proto.AgentCodex, Kind: proto.SetupHooks, Path: "/home/u/.codex/hooks.json", Status: proto.SetupUntrusted, Message: "private sentinel"},
		{Agent: proto.AgentCodex, Kind: proto.SetupNotify, Path: "/home/u/.codex/config.toml", Status: proto.SetupOK},
	}}
	m = setupAgentModel(approval, nil, "")
	if m.State != view.SetupUntrusted || m.NeedsAction || m.Targets[1].State != view.SetupUntrusted || m.Targets[1].Directory != "/home/u/.codex" || strings.Contains(fmt.Sprintf("%+v", m), "sentinel") {
		t.Fatalf("approval model %+v", m)
	}
	approval.Targets = append(approval.Targets, proto.SetupTarget{Agent: proto.AgentCodex, Kind: proto.SetupDocs, Path: "/home/u/.codex/AGENTS.md", Status: proto.SetupMissing, Add: []proto.SetupChange{{Op: proto.SetupOpCreate, Text: "own"}}})
	if m = setupAgentModel(approval, nil, ""); m.State != view.SetupPending || !m.NeedsAction {
		t.Fatalf("pending behind an approval: %+v", m)
	}
	report.Targets = append(report.Targets, proto.SetupTarget{Status: proto.SetupError})
	if got := setupAgentModel(report, nil, ""); got.State != view.SetupFailed || got.Failure != view.SetupFailureConfiguration {
		t.Fatal(got)
	}
	for _, tc := range []struct {
		err     error
		failure view.SetupFailure
	}{
		{&deploy.OpError{Op: "setup", Err: &ssh.OpenChannelError{Reason: ssh.ResourceShortage, Message: "private sentinel"}}, view.SetupFailureRetryable},
		{context.DeadlineExceeded, view.SetupFailureTimeout}, {deploy.ErrSetupReport, view.SetupFailureReport}, {errors.New("private sentinel"), view.SetupFailureIO},
	} {
		if got := setupFailed(tc.err); got.Failure != tc.failure || strings.Contains(fmt.Sprintf("%+v", got), "sentinel") {
			t.Fatal(got)
		}
	}
}

func TestSetupDirectoryGrouping(t *testing.T) {
	a := deploy.SetupOptions{Dirs: map[string][]string{proto.AgentCodex: {"/c"}, proto.AgentClaude: {"/a", "/b"}}}
	if got := setupModelDirs(a, ""); !slices.Equal(got, []view.SetupDir{{Agent: proto.AgentClaude, Dir: "/a"}, {Agent: proto.AgentClaude, Dir: "/b"}, {Agent: proto.AgentCodex, Dir: "/c"}}) {
		t.Fatal("view directories lost table order", got)
	}
	for _, tc := range []struct {
		name string
		opts deploy.SetupOptions
		same bool
	}{
		{"same contents", deploy.SetupOptions{Check: true, Dirs: map[string][]string{proto.AgentClaude: {"/a", "/b"}, proto.AgentCodex: {"/c"}}}, true},
		{"different order", deploy.SetupOptions{Dirs: map[string][]string{proto.AgentClaude: {"/b", "/a"}, proto.AgentCodex: {"/c"}}}, false},
		{"missing kind", deploy.SetupOptions{Dirs: map[string][]string{proto.AgentClaude: {"/a", "/b"}}}, false},
		{"different tmux", deploy.SetupOptions{Tmux: true, Dirs: a.Dirs}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if sameSetupDirs(a, tc.opts) != tc.same {
				t.Fatal("wrong directory comparison")
			}
		})
	}
	for _, tc := range []struct {
		agent, kind, file, dir string
	}{
		{proto.AgentClaude, proto.SetupDocs, "/u/config/skills/phroura/SKILL.md", "/u/config"},
		{proto.AgentClaude, proto.SetupDocs, "/skills/phroura/SKILL.md", "/"},
		{proto.AgentClaude, proto.SetupDocs, "/u/other.md", "/u"},
		{proto.AgentCodex, proto.SetupDocs, "/u/config/AGENTS.md", "/u/config"},
		{proto.AgentCodex, proto.SetupDirectory, "/u/config", "/u/config"},
		{"unknown", proto.SetupDocs, "/u/unknown.md", "/u"},
	} {
		m := setupAgentModel(proto.SetupReport{Targets: []proto.SetupTarget{{Agent: tc.agent, Kind: tc.kind, Path: tc.file, Status: proto.SetupOK}}}, nil, "")
		if got := m.Targets[0].Directory; got != tc.dir {
			t.Errorf("directory of %s = %q, want %q", tc.file, got, tc.dir)
		}
	}
}

func readySetup(t *testing.T) (*App, *fakePlatform, *connection) {
	t.Helper()
	a, p, c := deployApp(t, func(context.Context, *ssh.Client, func(deploy.Progress)) (deploy.Result, error) {
		return deploy.Result{}, nil
	})
	a.resetSetup(c)
	a.setup.helper = "/home/u/.phroura/bin/phroura"
	a.m.Helper.State = view.HelperReady
	return a, p, c
}

func TestSetupDiscoveryDebounceAndLateResults(t *testing.T) {
	a, p, c := readySetup(t)
	var checks atomic.Int32
	a.o.SetupExec = func(ctx context.Context, client *ssh.Client, helper string, o deploy.SetupOptions) (proto.SetupReport, error) {
		checks.Add(1)
		return idleSetupExec(ctx, client, helper, o)
	}
	a.setupHello(c, "/home/u", false)
	until(t, p.drain, func() bool { return checks.Load() == 1 && !a.m.Setup.Busy })
	if a.m.Setup.Visible || a.m.Setup.Tmux.State != view.SetupUnavailable {
		t.Fatal("skipped/no tmux should hide card")
	}
	var timers []func()
	a.after = func(_ time.Duration, fn func()) func() { timers = append(timers, fn); return func() {} }
	a.history = []proto.AgentSession{{Agent: proto.AgentClaude, Root: "/home/u/slot1"}}
	a.AfterFrame()
	a.addHookRoot(proto.AgentClaude, "/home/u/slot2/projects/p/c.jsonl")
	if len(timers) != 1 || checks.Load() != 1 {
		t.Fatal("discovery not debounced")
	}
	timers[0]()
	until(t, p.drain, func() bool { return checks.Load() == 2 && !a.m.Setup.Busy })
	if !slices.Equal(a.setup.opts.Dirs[proto.AgentClaude], []string{"/home/u/.claude", "/home/u/slot1", "/home/u/slot2"}) {
		t.Fatal(a.setup.opts)
	}
	// Repeated history snapshots with the same roots do not trigger checks.
	a.AfterFrame()
	if len(timers) != 1 {
		t.Fatal("unchanged roots checked again")
	}
	entered, release := make(chan struct{}), make(chan struct{})
	a.o.SetupExec = func(context.Context, *ssh.Client, string, deploy.SetupOptions) (proto.SetupReport, error) {
		close(entered)
		<-release
		return proto.SetupReport{}, errors.New("late private sentinel")
	}
	a.do(view.Action{Kind: view.DoSetupRecheck})
	<-entered
	a.onState(conn.State{Kind: conn.Disconnected})
	a.current = &connection{ctx: context.Background()}
	before := a.m.Setup
	close(release)
	a.workers.Wait()
	p.drain()
	if !reflect.DeepEqual(a.m.Setup, before) || a.m.Setup.Busy || a.m.Setup.Visible {
		t.Fatal("late result changed next connection")
	}
	// Restore teardown ownership of the original fixture connection.
	a.current = c
}

func TestSetupDismissStillChecksAndMemory(t *testing.T) {
	a, p, c := readySetup(t)
	a.setSetupMemory(view.SetupMemory{Dismissed: true})
	a.setupHello(c, "/home/u", true)
	until(t, p.drain, func() bool { return !a.m.Setup.Busy && a.m.Setup.Agent.State == view.SetupSkipped })
	if a.m.Setup.Visible || a.m.Setup.Tmux.State != view.SetupComplete {
		t.Fatal(a.m.Setup)
	}
	a.resetSetup(c)
	a.setup.helper = "/helper"
	a.setupHello(c, "/home/u", true)
	until(t, p.drain, func() bool { return !a.m.Setup.Busy && a.m.Setup.Agent.State == view.SetupSkipped })
	if a.m.Setup.Visible || !a.m.Setup.Memory.Dismissed {
		t.Fatal("reconnect lost memory")
	}
	a.setupHello(c, "/home/u", false)
	until(t, p.drain, func() bool { return !a.m.Setup.Busy })
	if a.m.Setup.Tmux.State != view.SetupUnavailable {
		t.Fatal("removed tmux retained previous setup state")
	}
}

func TestShellSetupMemoryPendingAndHostIsolation(t *testing.T) {
	o := shellOptions(t)
	o.StatePath = path.Join(t.TempDir(), "state.json")
	writeShellFile(t, o.StatePath, `{"version":1,"hostSetup":{"alpha":{"dismissed":false,"tmuxAck":true,"future":7}}}`)
	gate := make(chan struct{})
	o.openState = func(name string) (*localstate.State, error) { <-gate; return localstate.Open(name) }
	s, p := testShell(t, o)
	s.Start()
	s.Connect("Alpha")
	s.do(view.Action{Kind: view.DoSetupDismiss})
	s.Connect("beta")
	close(gate)
	until(t, p.drain, func() bool { return s.stateLoaded })
	if s.Model().Setup.Memory != (view.SetupMemory{}) {
		t.Fatal("memory crossed hosts")
	}
	s.Connect("ALPHA")
	if s.Model().Setup.Memory != (view.SetupMemory{Dismissed: true}) {
		t.Fatal("pending choice replaced saved choice", s.Model().Setup.Memory)
	}
	s.do(view.Action{Kind: view.DoSetupDismiss})
	s.Shutdown()
	s.Teardown(time.Second)
	data, err := os.ReadFile(o.StatePath)
	if err != nil || strings.Count(string(data), `"tmuxAck"`) != 1 || !strings.Contains(string(data), `"tmuxAck":true`) || !strings.Contains(string(data), `"future":7`) {
		t.Fatal("legacy tmuxAck/future fields modified or copied to another host", string(data), err)
	}
	state, err := localstate.Open(o.StatePath)
	if err != nil {
		t.Fatal(err)
	}
	defer state.Close(context.Background())
	if got := state.Setup("alpha"); !got.Dismissed {
		t.Fatal("not persisted", got)
	}
	if got := state.Setup("beta"); got.Dismissed {
		t.Fatal("memory crossed hosts", got)
	}
}

func TestSetupCompletedHostDoesNotFlashCardWhileChecking(t *testing.T) {
	a, p, c := readySetup(t)
	a.setSetupMemory(view.SetupMemory{})
	gate := make(chan struct{})
	a.o.SetupExec = func(ctx context.Context, client *ssh.Client, helper string, o deploy.SetupOptions) (proto.SetupReport, error) {
		select {
		case <-gate:
		case <-ctx.Done():
			return proto.SetupReport{}, ctx.Err()
		}
		return idleSetupExec(ctx, client, helper, o)
	}
	a.setupHello(c, "/home/u", true)
	if a.m.Setup.Visible || !a.m.Setup.Busy {
		t.Fatal("completed host flashed first-setup card")
	}
	close(gate)
	until(t, p.drain, func() bool { return !a.m.Setup.Busy })
	if a.m.Setup.Visible {
		t.Fatal("completed host showed first-setup card")
	}
}

func TestSetupChecksNewRootsDiscoveredWhileBusy(t *testing.T) {
	a, p, c := readySetup(t)
	entered, release := make(chan struct{}), make(chan struct{})
	var checks atomic.Int32
	a.o.SetupExec = func(ctx context.Context, client *ssh.Client, helper string, o deploy.SetupOptions) (proto.SetupReport, error) {
		if checks.Add(1) == 1 {
			close(entered)
			select {
			case <-release:
			case <-ctx.Done():
				return proto.SetupReport{}, ctx.Err()
			}
		}
		return idleSetupExec(ctx, client, helper, o)
	}
	var timers []func()
	a.after = func(_ time.Duration, fn func()) func() { timers = append(timers, fn); return func() {} }
	a.setupHello(c, "/home/u", false)
	<-entered
	a.addHookRoot(proto.AgentClaude, "/home/u/new/projects/p/c.jsonl")
	close(release)
	until(t, p.drain, func() bool { return !a.m.Setup.Busy && len(timers) == 1 })
	timers[0]()
	until(t, p.drain, func() bool { return !a.m.Setup.Busy && checks.Load() == 2 })
	if !slices.Contains(a.m.Setup.Agent.Dirs, view.SetupDir{Agent: proto.AgentClaude, Dir: "~/new"}) {
		t.Fatal("root discovered during check was lost")
	}
}

func TestSetupWaitsForHostMemoryBeforeShowingCard(t *testing.T) {
	a, p, c := readySetup(t)
	a.o.SetupExec = func(ctx context.Context, client *ssh.Client, helper string, o deploy.SetupOptions) (proto.SetupReport, error) {
		r, err := idleSetupExec(ctx, client, helper, o)
		for i := range r.Targets {
			if r.Targets[i].Kind == proto.SetupTmux {
				setupPendingTarget(&r.Targets[i])
			}
		}
		return r, err
	}

	a.setupMemoryReady = false
	a.setupHello(c, "/home/u", true)
	until(t, p.drain, func() bool { return !a.m.Setup.Busy })
	if a.m.Setup.Visible || a.m.Setup.Tmux.State != view.SetupPending {
		t.Fatal("showed card before host memory was loaded")
	}
	a.setSetupMemory(view.SetupMemory{Dismissed: true})
	if a.m.Setup.Visible {
		t.Fatal("dismissed host flashed card")
	}
	a.setSetupMemory(view.SetupMemory{})
	if !a.m.Setup.Visible {
		t.Fatal("undismissed pending setup stayed hidden")
	}
}

func TestSetupTmuxModels(t *testing.T) {
	for _, tc := range []struct {
		status string
		state  view.SetupState
	}{
		{proto.SetupOK, view.SetupComplete}, {proto.SetupMissing, view.SetupPending}, {proto.SetupOutdated, view.SetupPending},
		{proto.SetupConflict, view.SetupConflict}, {proto.SetupSkipped, view.SetupUnavailable}, {proto.SetupError, view.SetupFailed},
	} {
		r := proto.SetupReport{Targets: []proto.SetupTarget{{Kind: proto.SetupTmux, Path: "/u/.tmux.conf", Status: tc.status, Options: []string{"focus-events"}, Message: "private sentinel"}}}
		got := setupTmuxModel(r, nil, "")
		if got.State != tc.state || len(got.Files) != 1 || got.Files[0].Path != "/u/.tmux.conf" || !slices.Equal(got.Files[0].Options, []string{"focus-events"}) || strings.Contains(fmt.Sprintf("%+v", got), "sentinel") {
			t.Fatal(got)
		}
		agent := setupAgentModel(r, nil, "")
		if len(agent.Targets) != 0 || agent.NeedsAction {
			t.Fatal("tmux became agent target", agent)
		}
	}
	for _, options := range [][]string{{"private sentinel"}, {"focus-events", "focus-events"}} {
		got := setupTmuxModel(proto.SetupReport{Targets: []proto.SetupTarget{{Kind: proto.SetupTmux, Options: options}}}, nil, "")
		if got.State != view.SetupFailed || got.Failure != view.SetupFailureReport || len(got.Files) > 0 {
			t.Fatal(got)
		}
	}
	for _, err := range []error{deploy.ErrSetupReport, context.DeadlineExceeded, errors.New("private sentinel")} {
		got := setupTmuxModel(proto.SetupReport{}, err, "")
		if got.State != view.SetupFailed || strings.Contains(fmt.Sprintf("%+v", got), "sentinel") {
			t.Fatal(got)
		}
	}
}

func TestSetupTmuxWriteThenCheckAndSerialization(t *testing.T) {
	a, p, c := readySetup(t)
	var calls []deploy.SetupOptions // worker is serialized; read only after it stops
	var applied bool
	entered, release := make(chan struct{}), make(chan struct{})
	a.o.SetupExec = func(ctx context.Context, client *ssh.Client, helper string, o deploy.SetupOptions) (proto.SetupReport, error) {
		calls = append(calls, o)
		if !o.Check {
			close(entered)
			select {
			case <-release:
			case <-ctx.Done():
				return proto.SetupReport{}, ctx.Err()
			}
			applied = true
		}
		r, err := idleSetupExec(ctx, client, helper, o)
		for i := range r.Targets {
			if r.Targets[i].Kind == proto.SetupTmux && !applied {
				setupPendingTarget(&r.Targets[i])
			}
		}
		if !o.Check {
			for i := range r.Targets {
				if r.Targets[i].Kind == proto.SetupTmux {
					r.Targets[i].Changed = true
				}
			}
		}
		return r, err
	}
	a.setupHello(c, "/home/u", true)
	until(t, p.drain, func() bool { return !a.m.Setup.Busy })
	if a.m.Setup.Tmux.State != view.SetupPending || len(calls) != 1 || !calls[0].Check || !calls[0].Tmux || calls[0].NoAgents {
		t.Fatal(a.m.Setup, calls)
	}
	if len(a.m.Setup.Tmux.Files) != 1 || a.m.Setup.Tmux.Files[0].Path != "~/.tmux.conf" || a.m.Setup.Tmux.Written {
		t.Fatal("tmux before writing", a.m.Setup.Tmux)
	}
	a.do(view.Action{Kind: view.DoSetupTmux})
	<-entered
	if !a.m.Setup.Busy || a.m.Setup.Tmux.State != view.SetupApplying {
		t.Fatal("missing applying state")
	}
	a.do(view.Action{Kind: view.DoSetupTmux})
	a.do(view.Action{Kind: view.DoSetupAgent})
	a.do(view.Action{Kind: view.DoSetupRecheck})
	close(release)
	until(t, p.drain, func() bool { return !a.m.Setup.Busy && a.m.Setup.Tmux.State == view.SetupComplete })
	if len(calls) != 3 || calls[1].Check || !calls[1].Tmux || !calls[1].NoAgents || len(calls[1].Dirs) != 0 || !reflect.DeepEqual(calls[0], calls[2]) {
		t.Fatal(calls)
	}
	if !a.m.Setup.Tmux.Written {
		t.Fatal("the write is not remembered for the reopen note")
	}
	a.do(view.Action{Kind: view.DoSetupRecheck})
	until(t, p.drain, func() bool { return !a.m.Setup.Busy })
	if !a.m.Setup.Tmux.Written || a.m.Setup.Tmux.State != view.SetupComplete {
		t.Fatal("a recheck forgot the write", a.m.Setup.Tmux)
	}
	a.do(view.Action{Kind: view.DoSetupTmux})
	if a.m.Setup.Busy {
		t.Fatal("completed target wrote again")
	}
	a.m.Setup.Tmux.State = view.SetupConflict
	a.do(view.Action{Kind: view.DoSetupTmux})
	if a.m.Setup.Busy {
		t.Fatal("conflicting target wrote")
	}
}

// TestSetupTmuxApplyReportError checks that a write the helper reports
// failed (exit 1, a complete report, no Go error) stays failed, though the
// read-only check after it sees the settings missing again.
func TestSetupTmuxApplyReportError(t *testing.T) {
	a, p, c := readySetup(t)
	a.o.SetupExec = func(ctx context.Context, client *ssh.Client, helper string, o deploy.SetupOptions) (proto.SetupReport, error) {
		if !o.Check {
			return proto.SetupReport{Mode: proto.SetupApply, Targets: []proto.SetupTarget{{Kind: proto.SetupTmux, Path: "/home/u/.tmux.conf",
				Status: proto.SetupError, Action: proto.SetupNone, Message: "could not apply to the running tmux server", Options: []string{}, Running: func() *bool { v := false; return &v }(), Add: []proto.SetupChange{}}}}, nil
		}
		r, err := idleSetupExec(ctx, client, helper, o)
		for i := range r.Targets {
			if r.Targets[i].Kind == proto.SetupTmux {
				setupPendingTarget(&r.Targets[i])
				r.Targets[i].Status, r.Targets[i].Options = proto.SetupOutdated, []string{"focus-events"}
			}
		}
		return r, err
	}
	a.setupHello(c, "/home/u", true)
	until(t, p.drain, func() bool { return !a.m.Setup.Busy })
	a.do(view.Action{Kind: view.DoSetupTmux})
	until(t, p.drain, func() bool { return !a.m.Setup.Busy })
	if got := a.m.Setup.Tmux; got.State != view.SetupFailed || got.Failure != view.SetupFailureConfiguration || got.Written {
		t.Fatal(got)
	}
}

func TestSetupTmuxLateWriteResultIsDiscarded(t *testing.T) {
	a, p, c := readySetup(t)
	entered, release := make(chan struct{}), make(chan struct{})
	a.o.SetupExec = func(ctx context.Context, client *ssh.Client, helper string, o deploy.SetupOptions) (proto.SetupReport, error) {
		if !o.Check {
			close(entered)
			<-release
			return proto.SetupReport{}, errors.New("late private sentinel")
		}
		r, err := idleSetupExec(ctx, client, helper, o)
		for i := range r.Targets {
			if r.Targets[i].Kind == proto.SetupTmux {
				setupPendingTarget(&r.Targets[i])
			}
		}
		return r, err
	}
	a.setupHello(c, "/home/u", true)
	until(t, p.drain, func() bool { return !a.m.Setup.Busy })
	a.do(view.Action{Kind: view.DoSetupTmux})
	<-entered
	a.onState(conn.State{Kind: conn.Disconnected})
	a.current = &connection{ctx: context.Background()}
	before := a.m.Setup
	close(release)
	a.workers.Wait()
	p.drain()
	if !reflect.DeepEqual(before, a.m.Setup) || a.m.Setup.Busy {
		t.Fatal("late tmux write changed disconnected model")
	}
	a.current = c
}

func TestHomePath(t *testing.T) {
	for _, tc := range [][3]string{
		{"/home/u", "/home/u/.tmux.conf", "~/.tmux.conf"},
		{"/home/u", "/home/u/.config/tmux/tmux.conf", "~/.config/tmux/tmux.conf"},
		{"/home/u", "/home/user/.tmux.conf", "/home/user/.tmux.conf"},
		{"/home/u", "/etc/tmux.conf", "/etc/tmux.conf"},
		{"/", "/.tmux.conf", "/.tmux.conf"},
		{"", "/x", "/x"},
	} {
		if got := homePath(tc[0], tc[1]); got != tc[2] {
			t.Errorf("homePath(%q, %q) = %q, want %q", tc[0], tc[1], got, tc[2])
		}
	}
}
