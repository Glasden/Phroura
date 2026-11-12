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
