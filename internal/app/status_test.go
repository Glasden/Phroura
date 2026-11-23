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
	a.after = func(d time.Duration, fn func()) func() {
		if d != usageAfterTurn { // the usage read after a turn: TestUsage
			timers = append(timers, fn)
		}
		return func() {}
	}
	until(t, p.drain, func() bool { return len(a.history) == 1 && a.hasRow("mylab") })
	a.m.Shown, p.focused = "ph-web-1", true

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
	if got := f.lists()[1].Roots["claude"]; !slices.Equal(got, []string{"~/.claude", "~/.claude-profiles/*", "/home/u/.claude-profiles/alt"}) {
		t.Errorf("claude roots %v", got)
	}
}

// TestHistorySoonWhileBusy: the list a status asks for, due while another is on its
// way, comes after that one rather than not at all: the one on its way may have read
// the records before the title it is for.
func TestHistorySoonWhileBusy(t *testing.T) {
	f := &fakeServe{}
	a, p := serveApp(t, f)
	var timers []func()
	a.after = func(d time.Duration, fn func()) func() {
		if d == historySoonDelay {
			timers = append(timers, fn)
		}
		return func() {}
	}
	until(t, p.drain, func() bool { return len(f.lists()) == 1 && !a.historyBusy })
	a.historySoon()
	a.historyBusy = true
	timers[0]()
	if len(timers) != 2 || len(f.lists()) != 1 {
		t.Fatalf("while busy: %d timers, %d lists", len(timers), len(f.lists()))
	}
	a.historyBusy = false
	timers[1]()
	until(t, p.drain, func() bool { return len(f.lists()) == 2 && !a.historyBusy })
}

// TestSessionStatusSideThread replays what Codex 0.162.1 sent in a live run
// (protocol §5.5, ADR-0009): once an agent process's hooks tell
// transcripts, an idle of its without one that names another
// conversation, as the notify of the thread naming it, changes nothing,
// even while the turn waits; before hooks, after the session ends, and
// from another agent process, such statuses are all there is and count.
func TestSessionStatusSideThread(t *testing.T) {
	f := &fakeServe{snapshot: proto.TmuxSnapshot{Sessions: []proto.TmuxSession{
		tmuxSession("ph-web-1", "/home/u/web", 0, window(true, pane("%1", "codex", "codex", true))),
	}}}
	a, p := serveApp(t, f)
	a.after = func(time.Duration, func()) func() { return func() {} }
	until(t, p.drain, func() bool { return a.hasRow("ph-web-1") })
	const name = "ph-web-1"
	pid := 100
	from := func(s chana.Status) chana.Status {
		s.Origin.Agent = &proto.AgentOrigin{Kind: s.Params.Agent.Kind, PID: pid}
		return s
	}
	notify := func(id string) chana.Status {
		s := status(name, proto.StateIdle, "codex", id)
		s.Params.TurnEnd = true
		return from(s)
	}
	hook := func(state, id string, turnEnd bool) chana.Status {
		s := status(name, state, "codex", id)
		s.Params.TurnEnd = turnEnd
		s.Params.Agent.TranscriptPath = "/home/u/.codex/sessions/2026/11/02/rollout-2026-11-02T15-50-03-" + id + ".jsonl"
		return from(s)
	}
	check := func(step, state, id string) {
		t.Helper()
		if st := a.statuses[name]; st.state != state || st.id != id {
			t.Fatalf("%s: status %+v, want %s %s", step, st, state, id)
		}
	}

	// Hooks not approved yet: notify is all there is, the title thread's too.
	a.applyStatus(notify("main"))
	a.applyStatus(notify("title-1"))
	check("notify only", proto.StateIdle, "title-1")
	a.editSession(name, func(r *widget.Session) { r.Updated = false }) // as if seen

	a.applyStatus(hook(proto.StateRunning, "main", false))
	a.applyStatus(hook(proto.StateWaiting, "main", false))
	a.applyStatus(notify("title-2"))
	check("title thread while waiting", proto.StateWaiting, "main")
	if r := a.row(t, name); r.State != widget.SessionWaiting || r.Updated {
		t.Fatalf("the title thread changed the row: %+v", r)
	}
	a.applyStatus(hook(proto.StateRunning, "main", false))
	a.applyStatus(hook(proto.StateIdle, "main", true))
	a.applyStatus(notify("main"))
	a.applyStatus(notify("title-3"))
	check("after the turn", proto.StateIdle, "main")

	// Another conversation in the same pane comes with its transcript.
	a.applyStatus(hook(proto.StateIdle, "next", false))
	check("a new conversation", proto.StateIdle, "next")

	a.applyStatus(hook(proto.StateEnded, "next", false))
	a.applyStatus(notify("later"))
	check("after the end", proto.StateIdle, "later")

	// Only an idle is ignored: what else the process says counts.
	a.applyStatus(hook(proto.StateRunning, "main", false))
	a.applyStatus(from(status(name, proto.StateWaiting, "codex", "other")))
	check("a waiting", proto.StateWaiting, "other")

	// Another agent in another pane of the session: its statuses count, and
	// the first process's thread stays ignored.
	a.applyStatus(hook(proto.StateRunning, "main", false))
	pid = 200
	a.applyStatus(from(status(name, proto.StateWaiting, "pi", "ephemeral")))
	pid = 100
	a.applyStatus(notify("title-4"))
	check("panes interleaved", proto.StateWaiting, "ephemeral")
	pid = 200
	a.applyStatus(from(status(name, proto.StateIdle, "pi", "ephemeral-2")))
	check("another process's idle", proto.StateIdle, "ephemeral-2")

	// An agent gone without ended, and another, of another kind, started on
	// its PID before a snapshot shows the first gone: the new one counts.
	pid = 100
	a.applyStatus(hook(proto.StateRunning, "crashed", false))
	a.applyStatus(from(status(name, proto.StateIdle, "pi", "reused")))
	check("a PID used again", proto.StateIdle, "reused")

	// No origin to tell the process by: nothing is ignored.
	a.applyStatus(hook(proto.StateIdle, "main", false))
	a.applyStatus(status(name, proto.StateIdle, "codex", "other"))
	check("no origin", proto.StateIdle, "other")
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
	a.addHookRoot(proto.AgentCodex, "/home/u/codex-alt/sessions/2026/11/09/rollout-c.jsonl")
	a.addHookRoot(proto.AgentGemini, "/home/u/.gemini/projects/x/c.jsonl")
	a.addHookRoot("unregistered", "/home/u/unknown/projects/x/c.jsonl")
	if !slices.Equal(a.hookRoots[proto.AgentClaude], []string{"/home/u/.claude"}) ||
		!slices.Equal(a.hookRoots[proto.AgentCodex], []string{"/home/u/codex-alt"}) {
		t.Errorf("roots %v", a.hookRoots)
	}
	if len(a.hookRoots) != 2 {
		t.Fatal("a kind without a transcript layout added roots", a.hookRoots)
	}
}
