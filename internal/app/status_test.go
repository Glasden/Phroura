package app

import (
	"slices"
	"testing"
	"time"

	"phroura/internal/chana"
	"phroura/internal/proto"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/widget"
)

// row returns the left column's row of the session named name.
func (a *App) row(t *testing.T, name string) widget.Session {
	t.Helper()
	var got *widget.Session
	a.editSession(name, func(s *widget.Session) { c := *s; got = &c })
	if got == nil {
		t.Fatalf("no row %s", name)
	}
	return *got
}

func status(name, state, kind, id string) chana.Status {
	p := proto.SessionStatusParams{State: state}
	if kind != "" {
		p.Agent = &proto.StatusAgent{Kind: kind, SessionID: id}
	}
	return chana.Status{Session: proto.SessionInfo{Name: name}, Params: p}
}

// TestSessionStatus checks session.status in the left column (DESIGN
// §9.2, protocol §5.5): each state's marker, the agent's message in the
// tooltip, "updated" for a turn finished out of sight (running turned
// idle, or an idle with turnEnd), the conversation's title on a row Phroura named, ended back to
// a shell; statuses outlive snapshots, until one shows the agent gone; a
// transcript's configuration directory joins sessions.list's roots.
func TestSessionStatus(t *testing.T) {
	now := time.Date(2026, 10, 31, 12, 0, 0, 0, time.UTC)
	claude := window(true, pane("%1", "claude", "claude", true))
	f := &fakeServe{
		snapshot: proto.TmuxSnapshot{Sessions: []proto.TmuxSession{
			tmuxSession("ph-web-1", "/home/u/web", 1, claude),
			tmuxSession("ph-web-2", "/home/u/web", 0, claude),
			tmuxSession("ph-web-3", "/home/u/web", 0, window(true, pane("%3", "codex", "codex", true))),
			tmuxSession("mylab", "/home/u/web", 0, claude),
		}},
		sessions: []proto.AgentSession{conversation("claude", "c-1", "/home/u/web", "Fix the login redirect", now)},
	}
	a, p := serveApp(t, f)
	a.now = func() time.Time { return now }
	var timers []func()
	a.after = func(_ time.Duration, fn func()) func() { timers = append(timers, fn); return func() {} }
	until(t, p.drain, func() bool { return len(a.history) == 1 && a.hasRow("mylab") })
	a.m.Shown = "ph-web-1"

	a.applyStatus(status("ph-web-2", proto.StateRunning, "claude", "c-1"))
	if r := a.row(t, "ph-web-2"); r.State != widget.SessionRunning || r.Title != "Fix the login redirect" || r.Updated {
		t.Fatalf("running: %+v", r)
	}
	s := status("ph-web-2", proto.StateWaiting, "claude", "c-1")
	s.Params.Message = "Claude needs your permission"
	a.applyStatus(s)
	if r := a.row(t, "ph-web-2"); r.State != widget.SessionWaiting || r.Status != "Claude needs your permission" {
		t.Fatalf("waiting: %+v", r)
	}
	a.applyStatus(status("ph-web-2", proto.StateRunning, "claude", "c-1"))
	a.applyStatus(status("ph-web-2", proto.StateIdle, "claude", "c-1"))
	if r := a.row(t, "ph-web-2"); r.State != widget.SessionIdle || !r.Updated || r.Status != "Claude Code" {
		t.Fatalf("a turn finished out of sight: %+v", r)
	}
	if len(timers) != 1 {
		t.Fatalf("%d lists to come, want one gathering the statuses", len(timers))
	}

	// The shown session: no "updated". A name the user gave stays.
	a.applyStatus(status("ph-web-1", proto.StateRunning, "claude", "c-1"))
	a.applyStatus(status("ph-web-1", proto.StateIdle, "claude", "c-1"))
	if r := a.row(t, "ph-web-1"); r.Updated {
		t.Errorf("the shown session marked updated: %+v", r)
	}
	a.applyStatus(status("mylab", proto.StateIdle, "claude", "c-1"))
	if r := a.row(t, "mylab"); r.Title != "" || r.Updated {
		t.Errorf("a name the user gave became %q, or an idle that ends no turn marked updated: %+v", r.Title, r)
	}
	// turnEnd ends a turn whatever came before, waiting included.
	a.applyStatus(status("mylab", proto.StateWaiting, "claude", "c-1"))
	s = status("mylab", proto.StateIdle, "claude", "c-1")
	s.Params.TurnEnd = true
	a.applyStatus(s)
	if r := a.row(t, "mylab"); !r.Updated {
		t.Errorf("an idle with turnEnd: %+v", r)
	}
	// An ID that is not one names no conversation.
	a.applyStatus(status("ph-web-1", proto.StateIdle, "claude", "c-1; rm -rf ~"))
	if r := a.row(t, "ph-web-1"); a.statuses["ph-web-1"].id != "" || r.Title != "Fix the login redirect" {
		t.Errorf("an invalid ID: status %+v, row %+v", a.statuses["ph-web-1"], r)
	}

	// Codex is no special case: its notify sends turnEnd; an idle without it
	// ends no turn.
	a.applyStatus(status("ph-web-3", proto.StateIdle, "codex", "x-1"))
	if r := a.row(t, "ph-web-3"); r.Updated || r.Icon != icons.OpenAI {
		t.Errorf("codex idle without turnEnd: %+v", r)
	}
	s = status("ph-web-3", proto.StateIdle, "codex", "x-1")
	s.Params.TurnEnd = true
	a.applyStatus(s)
	if r := a.row(t, "ph-web-3"); !r.Updated {
		t.Errorf("codex turn end: %+v", r)
	}

	// A snapshot keeps the statuses; ended makes a shell.
	a.applyStatus(status("ph-web-2", proto.StateRunning, "claude", "c-1"))
	a.applyTmux(f.snapshot)
	if r := a.row(t, "ph-web-2"); r.State != widget.SessionRunning || r.Title != "Fix the login redirect" {
		t.Fatalf("after a snapshot: %+v", r)
	}
	a.applyStatus(status("ph-web-2", proto.StateEnded, "claude", "c-1"))
	if r := a.row(t, "ph-web-2"); r.State != widget.SessionShell || r.Icon != icons.SquareTerminal || r.Title != "" {
		t.Errorf("ended: %+v", r)
	}

	// An agent gone without saying so: its status stands while young, and
	// goes after.
	a.applyStatus(status("ph-web-2", proto.StateRunning, "claude", "c-1"))
	gone := f.snapshot
	gone.Sessions = slices.Clone(gone.Sessions)
	gone.Sessions[1] = tmuxSession("ph-web-2", "/home/u/web", 0, window(true, pane("%2", "zsh", "", true)))
	a.applyTmux(gone)
	if r := a.row(t, "ph-web-2"); r.State != widget.SessionRunning {
		t.Errorf("a status younger than the snapshot went: %+v", r)
	}
	now = now.Add(statusGrace + time.Second)
	a.applyTmux(gone)
	if r := a.row(t, "ph-web-2"); r.State != widget.SessionShell {
		t.Errorf("a status of an agent gone stayed: %+v", r)
	}

	// The transcript's configuration directory joins the roots.
	s = status("ph-web-1", proto.StateIdle, "claude", "c-2")
	s.Params.Agent.TranscriptPath = "/home/u/.claude-profiles/alt/projects/-home-u-web/c-2.jsonl"
	a.applyStatus(s)
	a.applyStatus(status("ph-web-1", proto.StateIdle, "claude", "c-2")) // no path: no root
	timers[0]()
	until(t, p.drain, func() bool { return len(f.lists()) == 2 && !a.historyBusy })
	if got := f.lists()[1].Roots["claude"]; !slices.Equal(got, []string{"~/.claude", "/home/u/.claude-profiles/alt"}) {
		t.Errorf("claude roots %v", got)
	}
}

func TestAddHookRoot(t *testing.T) {
	a := &App{}
	for _, tp := range []string{
		"/home/u/.claude/projects/-home-u-web/c-1.jsonl",
		"/home/u/.claude/projects/-home-u-api/c-2.jsonl", // the same root
		"relative/projects/x/c.jsonl",
		"/home/u/notes/c.jsonl",
		"/projects/x/c.jsonl",
		"/home/u/.claude/projects/x/c.txt",
	} {
		a.addHookRoot(proto.AgentClaude, tp)
	}
	a.addHookRoot(proto.AgentCodex, "/home/u/.codex/projects/x/c.jsonl")
	a.addHookRoot(proto.AgentGemini, "/home/u/.gemini/projects/x/c.jsonl")
	a.addHookRoot("unregistered", "/home/u/unknown/projects/x/c.jsonl")
	if !slices.Equal(a.hookRoots[proto.AgentClaude], []string{"/home/u/.claude"}) || len(a.hookRoots[proto.AgentCodex]) != 0 {
		t.Errorf("roots %v", a.hookRoots)
	}
	if len(a.hookRoots) != 1 {
		t.Fatal("a kind without a transcript layout added roots", a.hookRoots)
	}
}
