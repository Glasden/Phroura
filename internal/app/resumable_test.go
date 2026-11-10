package app

import (
	"slices"
	"testing"
	"time"

	"phroura/internal/proto"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/view"
	"phroura/internal/ui/widget"
)

// TestResumableSessions checks the rows of sessions gone from tmux whose
// agent conversations are remembered (DESIGN §9.2): dimmed in their
// project with the conversation to resume, not for a session the user
// closed or whose agent ended, gone when a session takes the name back,
// when the user removes the row or resumes it.
func TestResumableSessions(t *testing.T) {
	now := time.Date(2026, 11, 3, 12, 0, 0, 0, time.UTC)
	claude := window(true, pane("%1", "claude", "claude", true))
	f := &fakeServe{snapshot: proto.TmuxSnapshot{Socket: "/tmux", Sessions: []proto.TmuxSession{
		tmuxSession("ph-web-1", "/home/u/web", 0, claude),
		tmuxSession("ph-web-2", "/home/u/web", 0, claude),
		tmuxSession("ph-api-1", "/home/u/api", 0, claude),
		tmuxSession("ph-api-2", "/home/u/api", 0, claude),
	}}}
	a, p := serveApp(t, f)
	a.now = func() time.Time { return now }
	until(t, p.drain, func() bool { return a.hasRow("ph-api-2") && !a.m.ListHeld })
	a.applyStatus(status("ph-web-1", proto.StateIdle, "claude", "c-web"))
	a.applyStatus(status("ph-web-2", proto.StateRunning, "claude", ""))
	a.applyStatus(status("ph-api-1", proto.StateIdle, "claude", "c-api"))
	a.applyStatus(status("ph-api-2", proto.StateIdle, "claude", "c-api2"))
	a.applyStatus(status("ph-api-2", proto.StateEnded, "", ""))

	// ph-api-1 closed by the user; ph-web-2 told no conversation; ph-api-2's
	// agent ended; ph-web-1 vanished with its conversation known.
	a.closeSession("ph-api-1")
	gone := proto.TmuxSnapshot{Socket: "/tmux"}
	a.applyTmux(gone)
	p.drain()
	if names := slices.Sorted(func(yield func(string) bool) {
		for n := range a.resumable {
			if !yield(n) {
				return
			}
		}
	}); !slices.Equal(names, []string{"ph-web-1"}) {
		t.Fatalf("resumable %v", names)
	}
	if len(a.m.Groups) != 2 || len(groupAt(t, a, "/home/u/web").Sessions) != 1 {
		t.Fatalf("groups %+v", a.m.Groups)
	}
	g := groupAt(t, a, "/home/u/web")
	if r := g.Sessions[0]; r.Name != "ph-web-1" || r.State != widget.SessionResumable || r.Icon != icons.Claude {
		t.Fatalf("row %+v", r)
	}
	if cv := g.Resumes["ph-web-1"]; cv.Agent != "claude" || cv.ID != "c-web" {
		t.Fatalf("resumes %+v", g.Resumes)
	}
	if _, ok := a.statuses["ph-web-1"]; ok {
		t.Fatal("the gone session's status stayed")
	}
	if a.closing["ph-api-1"] > 0 {
		t.Fatal("the closed session's mark stayed")
	}

	// Another snapshot keeps the row; a session taking the name back ends it.
	a.applyTmux(gone)
	if len(a.m.Groups) != 2 || groupAt(t, a, "/home/u/web").Sessions[0].State != widget.SessionResumable {
		t.Fatalf("after a snapshot %+v", a.m.Groups)
	}
	a.applyTmux(proto.TmuxSnapshot{Socket: "/tmux", Sessions: []proto.TmuxSession{tmuxSession("ph-web-1", "/home/u/web", 0, claude)}})
	if len(a.resumable) != 0 || a.row(t, "ph-web-1").State == widget.SessionResumable {
		t.Fatalf("a live session kept the resumable row: %+v", a.m.Groups)
	}

	// Removing a resumable row leaves its user-maintained project.
	a.applyStatus(status("ph-web-1", proto.StateIdle, "claude", "c-web"))
	a.applyTmux(gone)
	a.do(view.Action{Kind: view.DoForgetSession, Session: "ph-web-1"})
	if len(a.resumable) != 0 || len(a.m.Groups) != 2 || len(groupAt(t, a, "/home/u/web").Sessions) != 0 {
		t.Fatalf("after removing: %v %+v", a.resumable, a.m.Groups)
	}

	// Resumed: the row goes, and the conversation resumes in a new session.
	a.applyTmux(proto.TmuxSnapshot{Socket: "/tmux", Sessions: []proto.TmuxSession{tmuxSession("ph-web-1", "/home/u/web", 0, claude)}})
	a.applyStatus(status("ph-web-1", proto.StateIdle, "claude", "c-web"))
	a.applyTmux(gone)
	cv := groupAt(t, a, "/home/u/web").Resumes["ph-web-1"]
	a.do(view.Action{Kind: view.DoResume, Session: "ph-web-1", Project: "web", Dir: "/home/u/web", Agent: cv.Agent, ID: cv.ID})
	until(t, p.drain, func() bool { return len(f.sent()) == 1 })
	if len(a.resumable) != 0 {
		t.Fatal("the resumed row stayed")
	}
	if got := f.sent()[0]; got.CWD != "/home/u/web" || got.Input != "claude --resume c-web" {
		t.Fatalf("resumed with %+v", got)
	}
}

// A session gone from tmux keeps its row while its tab says what became of it. Closing
// the tab takes the row with it, with no snapshot to do so: tmux may not change again.
// A session still there keeps its row, and one with a conversation to resume its own.
func TestRowOfAnEndedSessionGoesWithItsTab(t *testing.T) {
	claude := window(true, pane("%1", "claude", "claude", true))
	ended := tmuxSession("ph-web-1", "/home/u/web", 0, claude)
	alive := tmuxSession("ph-web-2", "/home/u/web", 0, claude)
	resumable := tmuxSession("ph-web-3", "/home/u/web", 0, claude)
	a, p := serveApp(t, &fakeServe{snapshot: proto.TmuxSnapshot{Socket: "/tmux", Sessions: []proto.TmuxSession{ended, alive, resumable}}})
	until(t, p.drain, func() bool { return a.hasRow("ph-web-3") })
	a.applyStatus(status("ph-web-3", proto.StateIdle, "claude", "c-web"))
	for _, name := range []string{"ph-web-1", "ph-web-2", "ph-web-3"} {
		a.terminals[name] = &terminalTab{}
	}
	a.applyTmux(proto.TmuxSnapshot{Socket: "/tmux", Sessions: []proto.TmuxSession{alive}})
	if !a.hasRow("ph-web-1") {
		t.Fatal("the row went while its tab was open")
	}
	a.do(view.Action{Kind: view.DoDetach, Session: "ph-web-2"})
	if !a.hasRow("ph-web-2") || !a.hasRow("ph-web-1") {
		t.Fatalf("closing a live session's tab: %+v", a.m.Groups)
	}
	a.do(view.Action{Kind: view.DoDetach, Session: "ph-web-1"})
	if a.hasRow("ph-web-1") || !a.hasRow("ph-web-2") {
		t.Fatalf("closing an ended session's tab: %+v", a.m.Groups)
	}
	a.do(view.Action{Kind: view.DoDetach, Session: "ph-web-3"})
	if a.row(t, "ph-web-3").State != widget.SessionResumable {
		t.Fatalf("closing the tab of one to resume: %+v", a.m.Groups)
	}
}

// Only a snapshot could end what a row last said of its session, and none will mention
// a session gone from tmux again. The row its tab keeps must not go on claiming work: a
// child closed before the snapshot saw its turn end showed running for good.
func TestRowOfAnEndedSessionClaimsNoWork(t *testing.T) {
	child := func(name, state, reason string) proto.TmuxSession {
		ts := tmuxSession(name, "/home/u/web", 0, window(true, pane("%"+name, "codex", "codex", true)))
		ts.Spawn = &proto.TmuxSpawn{ID: "sp_" + name, Name: name, State: state, Reason: reason}
		return ts
	}
	running := child("ph-web-1", proto.SpawnStateRunning, "")
	stuck := child("ph-web-2", proto.SpawnStateRunning, proto.SpawnReasonNoSignal)
	failed := child("ph-web-3", proto.SpawnStateFailed, "")
	plain := tmuxSession("ph-web-4", "/home/u/web", 0, window(true, pane("%4", "claude", "claude", true)))
	alive := child("ph-web-5", proto.SpawnStateRunning, "")
	snapshot := func(sessions ...proto.TmuxSession) proto.TmuxSnapshot {
		return proto.TmuxSnapshot{Socket: "/tmux", Sessions: sessions}
	}
	a, p := serveApp(t, &fakeServe{snapshot: snapshot(running, stuck, failed, plain, alive)})
	until(t, p.drain, func() bool { return a.hasRow("ph-web-5") })
	a.applyStatus(status("ph-web-4", proto.StateRunning, "claude", ""))
	for _, name := range []string{"ph-web-1", "ph-web-2", "ph-web-3", "ph-web-4", "ph-web-5"} {
		a.terminals[name] = &terminalTab{}
	}
	if a.row(t, "ph-web-1").State != widget.SessionRunning || a.row(t, "ph-web-2").State != widget.SessionWaiting ||
		a.row(t, "ph-web-4").State != widget.SessionRunning {
		t.Fatalf("before they end: %+v", a.m.Groups)
	}
	check := func(when string) {
		t.Helper()
		for _, name := range []string{"ph-web-1", "ph-web-2", "ph-web-4"} {
			if r := a.row(t, name); r.State != widget.SessionIdle || r.Note != widget.SessionNoteNone {
				t.Fatalf("%s: %s claims work: %+v", when, name, r)
			}
		}
		if r := a.row(t, "ph-web-3"); r.State != widget.SessionError {
			t.Fatalf("%s: the failure was forgotten: %+v", when, r)
		}
		if r := a.row(t, "ph-web-5"); r.State != widget.SessionRunning {
			t.Fatalf("%s: a live child stopped: %+v", when, r)
		}
	}
	a.applyTmux(snapshot(alive))
	check("gone")
	a.applyTmux(snapshot(alive))
	check("the next snapshot")

	// A hook still on its way when the session went does not bring the claim back.
	now := time.Now()
	a.now = func() time.Time { return now }
	a.applyStatus(status("ph-web-4", proto.StateRunning, "claude", ""))
	now = now.Add(statusGrace + time.Second)
	a.applyTmux(snapshot(alive))
	check("a late status")

	// The name's next session is a session like any other.
	a.applyTmux(snapshot(alive, running))
	if r := a.row(t, "ph-web-1"); r.State != widget.SessionRunning {
		t.Fatalf("a reused name: %+v", r)
	}
}

// TestIdleSince checks that an idle row's tooltip counts from the first of
// its idle statuses (DESIGN §9.2), and that other states do not.
func TestIdleSince(t *testing.T) {
	now := time.Date(2026, 11, 3, 12, 0, 0, 0, time.UTC)
	claude := window(true, pane("%1", "claude", "claude", true))
	f := &fakeServe{snapshot: proto.TmuxSnapshot{Sessions: []proto.TmuxSession{tmuxSession("ph-web-1", "/home/u/web", 0, claude)}}}
	a, p := serveApp(t, f)
	clock := now
	a.now = func() time.Time { return clock }
	until(t, p.drain, func() bool { return a.hasRow("ph-web-1") })
	a.applyStatus(status("ph-web-1", proto.StateIdle, "claude", "c-1"))
	clock = now.Add(time.Minute)
	a.applyStatus(status("ph-web-1", proto.StateIdle, "claude", "c-1"))
	if r := a.row(t, "ph-web-1"); !r.IdleSince.Equal(now) || r.Status != "Claude Code" {
		t.Fatalf("idle: %+v", r)
	}
	a.applyStatus(status("ph-web-1", proto.StateRunning, "claude", "c-1"))
	if r := a.row(t, "ph-web-1"); !r.IdleSince.IsZero() {
		t.Fatalf("running: %+v", r)
	}
}

// A child that goes leaves no row to resume, however it went: its conversation is
// its parent's to continue (--resume), and rows would pile up with each delegation.
func TestSpawnChildLeavesNoResumableRow(t *testing.T) {
	claude := window(true, pane("%1", "claude", "claude", true))
	child := tmuxSession("ph-work-1", "/home/u/work", 0, claude)
	child.Spawn = &proto.TmuxSpawn{ID: "sp_0123456789abcdef", Parent: "$9", Name: "auth", State: proto.SpawnStateRunning}
	a, p := serveApp(t, &fakeServe{snapshot: proto.TmuxSnapshot{Socket: "/tmux", Sessions: []proto.TmuxSession{child}}})
	until(t, p.drain, func() bool { return a.hasRow("ph-work-1") && !a.m.ListHeld })
	a.applyStatus(status("ph-work-1", proto.StateIdle, "claude", "c-work"))
	a.applyTmux(proto.TmuxSnapshot{Socket: "/tmux"})
	p.drain()
	if len(a.resumable) != 0 || len(a.m.Groups) != 1 || len(a.m.Groups[0].Sessions) != 0 {
		t.Fatalf("resumable %v, groups %+v", a.resumable, a.m.Groups)
	}
}
