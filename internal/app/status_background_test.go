package app

import (
	"testing"
	"time"

	"phroura/internal/chana"
	"phroura/internal/proto"
	"phroura/internal/ui/widget"
)

// TestSessionStatusBackground: what an agent left running behind a turn that
// ended shows in its row while it is idle (protocol §5.5, ADR-0044). Each end of
// a turn says it anew, by saying nothing that there is none; an idle that ends no
// turn leaves it, a hook's or the agent's own record's; and anything but idle
// takes it away, as it said nothing of a turn that runs.
func TestSessionStatusBackground(t *testing.T) {
	h := chatApp(t)
	stop := func(b *proto.StatusBackground) chana.Status {
		s := chatHook("one", proto.StateIdle, chatRecord)
		s.Params.TurnEnd, s.Params.Background = true, b
		return s
	}
	want := func(when string, b widget.SessionBackground) {
		t.Helper()
		if got := h.a.row(t, "one").Background; got != b {
			t.Fatalf("%s: %+v, want %+v", when, got, b)
		}
		if got := h.a.row(t, "two").Background; got != (widget.SessionBackground{}) {
			t.Fatalf("%s: another session's row says %+v", when, got)
		}
	}
	none := widget.SessionBackground{}

	h.a.applyStatus(chatHook("one", proto.StateRunning, chatRecord))
	want("running", none)
	h.a.applyStatus(stop(&proto.StatusBackground{Subagents: 2, Workflows: 1}))
	want("a turn's end", widget.SessionBackground{Subagents: 2, Workflows: 1})
	if r := h.a.row(t, "one"); r.State != widget.SessionIdle {
		t.Fatalf("the row is not idle: %+v", r)
	}

	// Idle again with no turn ended: the prompt left alone for a minute, and the
	// agent's own record.
	h.a.applyStatus(chatHook("one", proto.StateIdle, chatRecord))
	want("an idle that ends no turn", widget.SessionBackground{Subagents: 2, Workflows: 1})
	h.a.applySelf("one", selfAgent(proto.StateIdle, chatRecord), time.Now().Add(time.Second))
	want("the record's idle", widget.SessionBackground{Subagents: 2, Workflows: 1})

	// One of them ended: the agent starts a turn by itself, and its end says what is left.
	h.a.applyStatus(chatHook("one", proto.StateRunning, chatRecord))
	want("the next turn", none)
	h.a.applyStatus(stop(&proto.StatusBackground{Subagents: 1, Other: 3}))
	want("its end", widget.SessionBackground{Subagents: 1, Other: 3})
	h.a.applyStatus(stop(nil))
	want("an end that says nothing", none)

	// Waiting and an error take it away, and an idle after them has none to keep.
	h.a.applyStatus(stop(&proto.StatusBackground{Workflows: 1}))
	h.a.applyStatus(chatHook("one", proto.StateWaiting, chatRecord))
	want("waiting", none)
	h.a.applyStatus(chatHook("one", proto.StateIdle, chatRecord))
	want("idle after waiting", none)
	h.a.applyStatus(stop(&proto.StatusBackground{Workflows: 1}))
	h.a.applyStatus(chatHook("one", proto.StateError, chatRecord))
	want("an error", none)

	// The agent's own record says that it runs, with no hook: gone, and not back
	// as the record says idle.
	h.a.applyStatus(stop(&proto.StatusBackground{Subagents: 4}))
	want("before the record's word", widget.SessionBackground{Subagents: 4})
	h.a.applySelf("one", selfAgent(proto.StateRunning, chatRecord), time.Now().Add(2*time.Second))
	want("the record's running", none)
	h.a.applySelf("one", selfAgent(proto.StateIdle, chatRecord), time.Now().Add(3*time.Second))
	want("the record's idle after it", none)

	// The agent ended.
	h.a.applyStatus(stop(&proto.StatusBackground{Subagents: 1}))
	want("before the end", widget.SessionBackground{Subagents: 1})
	h.a.applyStatus(chatHook("one", proto.StateEnded, chatRecord))
	want("ended", none)
}

// TestStatusOfAnAgentKilledGoesWithoutASnapshot: an agent killed a moment after its
// turn ended sends no hook, and tmux one snapshot, its pane a shell's again, while the
// status is young and stands. Nothing more changes in tmux, so the terminal looks again
// by itself once the status is past its grace: the row is a shell's, and says nothing
// of what ran behind the agent (found on the Windows desktop, by TestChatAgents).
func TestStatusOfAnAgentKilledGoesWithoutASnapshot(t *testing.T) {
	h := chatApp(t)
	now := time.Date(2026, 11, 12, 10, 0, 0, 0, time.UTC)
	h.a.now = func() time.Time { return now }
	waits := func() (live []*fakeTimer) {
		for _, timer := range *h.timers {
			if !timer.stopped && timer.d == statusGrace+time.Second {
				live = append(live, timer)
			}
		}
		return live
	}
	h.a.applyTmux(selfSnapshot(selfAgent(proto.StateRunning, chatRecord)))
	s := chatHook("one", proto.StateIdle, chatRecord)
	s.Params.TurnEnd, s.Params.Background = true, &proto.StatusBackground{Subagents: 2}
	h.a.applyStatus(s)
	if n := len(waits()); n != 0 {
		t.Fatalf("%d waits with the agent in its pane", n)
	}

	gone := chatSessions(proto.AgentClaude)
	gone[0].Windows[0].Panes[0].Agent = nil
	now = now.Add(time.Second)
	h.a.applyTmux(proto.TmuxSnapshot{Sessions: gone})
	if r := h.a.row(t, "one"); r.State != widget.SessionIdle || r.Background != (widget.SessionBackground{Subagents: 2}) {
		t.Fatalf("a young status went with the snapshot: %+v", r)
	}
	live := waits()
	if len(live) != 1 {
		t.Fatalf("%d waits for the status to be past its grace, want 1", len(live))
	}

	now = now.Add(statusGrace + time.Second)
	live[0].fn()
	if r := h.a.row(t, "one"); r.State != widget.SessionShell || r.Background != (widget.SessionBackground{}) {
		t.Fatalf("the row of an agent gone: %+v", r)
	}
	if _, ok := h.a.statuses["one"]; ok {
		t.Error("the status stayed")
	}
	if h.a.m.Chats["one"] != nil {
		t.Error("the Chat outlived its agent")
	}
	// The timer that ran is not one that stopped: none came after it.
	if after := waits(); len(after) != 1 || after[0] != live[0] {
		t.Errorf("%d waits with no status left, the one that ran among them", len(after))
	}
}
