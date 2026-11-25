package app

import (
	"slices"
	"testing"

	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

func (h *chatHarness) notifyBarTurns(t *testing.T, p proto.TurnsChangedParams) {
	t.Helper()
	h.f.mu.Lock()
	server := h.f.server
	h.f.mu.Unlock()
	if err := server.Notify(proto.NotifyTurnsChanged, p); err != nil {
		t.Fatal(err)
	}
}

func (h *chatHarness) turnsCalls() ([]proto.TurnsSubscribeParams, int) {
	h.f.mu.Lock()
	defer h.f.mu.Unlock()
	return slices.Clone(h.f.turnsSubs), h.f.turnsUnsubs
}

func TestChatBarTurnsSubscriptionAndPath(t *testing.T) {
	f := &chatServe{sessions: chatSessions(proto.AgentClaude), turnsResult: proto.TurnsSubscribeResult{
		Panes: []proto.PaneTurns{
			{Pane: "%1", Agent: proto.AgentClaude, Path: chatOther, Turns: []proto.Turn{{Steps: 1}}},
			{Pane: "%2", Agent: proto.AgentClaude, Path: chatRecord, Turns: []proto.Turn{{Steps: 5}, {Steps: 9}}},
		},
	}}
	h := chatAppWithServe(t, f)
	until(t, h.p.drain, func() bool { return h.a.barTurns != nil && h.a.barTurns.subscribed })
	subs, unsubs := h.turnsCalls()
	if len(subs) != 1 || !subs[0].Steps || unsubs != 0 || len(h.a.chats) != 0 {
		t.Fatalf("initial connection-level subscription: %+v, %d unsubscribes, %d chats", subs, unsubs, len(h.a.chats))
	}
	h.a.m.Settings.ChatBar = view.ChatBarOf([]string{view.ChatBarState}, nil)
	h.a.applyStatus(chatHook("one", proto.StateRunning, chatRecord))
	h.a.applyStatus(chatHook("two", proto.StateRunning, chatOther))
	one, two := h.a.m.Chats["one"], h.a.m.Chats["two"]
	if one.BarTurn == nil || one.BarTurn.Steps != 9 || two.BarTurn == nil || two.BarTurn.Steps != 1 {
		t.Fatalf("baseline did not match paths and take their last turn: one=%+v two=%+v", one.BarTurn, two.BarTurn)
	}
	h.notifyBarTurns(t, proto.TurnsChangedParams{Gone: []string{"%2"}, Panes: []proto.PaneTurns{
		{Pane: "%2", Agent: proto.AgentClaude, Path: chatRecord, Turns: []proto.Turn{{Steps: 12}}},
	}})
	until(t, h.p.drain, func() bool { return one.BarTurn != nil && one.BarTurn.Steps == 12 })
	h.notifyBarTurns(t, proto.TurnsChangedParams{Gone: []string{"%2"}})
	until(t, h.p.drain, func() bool { return one.BarTurn == nil })
	if two.BarTurn == nil || two.BarTurn.Steps != 1 {
		t.Fatal("gone removed another pane's turn")
	}

	h.a.m.Settings.ChatBar = view.ChatBarOf(nil, nil)
	h.a.AfterFrame()
	if two.BarTurn != nil {
		t.Fatal("disabling state kept the displayed turn")
	}
	until(t, h.p.drain, func() bool { return !h.a.barTurns.busy && !h.a.barTurns.subscribed })
	subs, unsubs = h.turnsCalls()
	if len(subs) != 1 || unsubs != 1 {
		t.Fatalf("disabling state made %d subscribes and %d unsubscribes", len(subs), unsubs)
	}
	h.a.m.Settings.ChatBar = view.ChatBarOf([]string{view.ChatBarState}, nil)
	h.a.AfterFrame()
	until(t, h.p.drain, func() bool { return one.BarTurn != nil && two.BarTurn != nil })
	subs, unsubs = h.turnsCalls()
	if len(subs) != 2 || !subs[1].Steps || unsubs != 1 {
		t.Fatalf("re-enabling state: %+v, %d unsubscribes", subs, unsubs)
	}

	h.f.mu.Lock()
	server := h.f.server
	h.f.mu.Unlock()
	_ = server.Close()
	until(t, h.p.drain, func() bool { return h.c.chatQueue == nil })
	if one.BarTurn != nil || two.BarTurn != nil {
		t.Fatal("serve loss kept a stale turn")
	}
	until(t, h.p.drain, func() bool { return one.BarTurn != nil && two.BarTurn != nil })
	subs, unsubs = h.turnsCalls()
	if len(subs) != 3 || !subs[2].Steps || unsubs != 1 {
		t.Fatalf("new serve turns calls: %+v, %d unsubscribes", subs, unsubs)
	}
}

// TestChatBarTurnsMovedRecord: the serve may tell a conversation's turns by the path its
// record had before it moved (chatMoved): they are the same conversation's.
func TestChatBarTurnsMovedRecord(t *testing.T) {
	w := chatBarTurns{subscribed: true, panes: map[string]*proto.PaneTurns{
		"%1": {Pane: "%1", Agent: proto.AgentClaude, Path: chatRecord, Turns: []proto.Turn{{Steps: 3}}},
	}}
	if got := w.latest(chatBarRecord{proto.AgentClaude, chatMovedRecord}); got == nil || got.Steps != 3 {
		t.Fatalf("the moved record's turn: %+v", got)
	}
	if got := w.latest(chatBarRecord{proto.AgentClaude, chatOther}); got != nil {
		t.Fatalf("another conversation's turn: %+v", got)
	}
}

func TestChatBarTurnsMergesDeltasBeforeBaseline(t *testing.T) {
	w := chatBarTurns{panes: map[string]*proto.PaneTurns{
		"%1": {Pane: "%1", Agent: proto.AgentClaude, Path: chatRecord, Turns: []proto.Turn{{Steps: 12}}},
		"%2": nil,
	}}
	w.initial([]proto.PaneTurns{
		{Pane: "%1", Agent: proto.AgentClaude, Path: chatRecord, Turns: []proto.Turn{{Steps: 9}}},
		{Pane: "%2", Agent: proto.AgentClaude, Path: chatOther, Turns: []proto.Turn{{Steps: 7}}},
		{Pane: "%3", Agent: proto.AgentClaude, Path: "/third", Turns: []proto.Turn{{Steps: 5}}},
	})
	w.subscribed = true
	updated := w.latest(chatBarRecord{proto.AgentClaude, chatRecord})
	removed := w.latest(chatBarRecord{proto.AgentClaude, chatOther})
	baseline := w.latest(chatBarRecord{proto.AgentClaude, "/third"})
	if updated == nil || updated.Steps != 12 || removed != nil || baseline == nil || baseline.Steps != 5 {
		t.Fatalf("early delta or baseline was lost: updated=%+v removed=%+v baseline=%+v", updated, removed, baseline)
	}
}

// TestChatBarTurnsFailedSubscribeTakenBack: a subscribe that failed may have been
// taken on the serve all the same (too_large comes with the reply), so it is taken
// back; a serve without the method is not asked to.
func TestChatBarTurnsFailedSubscribeTakenBack(t *testing.T) {
	for _, tc := range []struct {
		code    int
		unsubs  int
		settled func(*chatBarTurns) bool
	}{
		{proto.CodeTooLarge, 1, func(w *chatBarTurns) bool { return w.retry != nil }},
		{proto.CodeMethodNotFound, 0, func(w *chatBarTurns) bool { return w.gone }},
	} {
		f := &chatServe{sessions: chatSessions(proto.AgentClaude), turnsErr: proto.Errorf(tc.code, "no turns")}
		h := chatAppWithServe(t, f)
		until(t, h.p.drain, func() bool { return h.a.barTurns != nil && !h.a.barTurns.busy && tc.settled(h.a.barTurns) })
		subs, unsubs := h.turnsCalls()
		if len(subs) != 1 || unsubs != tc.unsubs || h.a.barTurns.subscribed {
			t.Fatalf("code %d: %d subscribes, %d unsubscribes, subscribed %v", tc.code, len(subs), unsubs, h.a.barTurns.subscribed)
		}
	}
}

// TestChatBarTurnsSharedRecord: panes sharing a record give the bar the one whose
// turn still runs, then the one heard from last, then the first by ID.
func TestChatBarTurnsSharedRecord(t *testing.T) {
	pane := func(id, at, end string, steps int) *proto.PaneTurns {
		return &proto.PaneTurns{Pane: id, Agent: proto.AgentClaude, Path: chatRecord, LastAt: at, Turns: []proto.Turn{{End: end, Steps: steps}}}
	}
	w := &chatBarTurns{subscribed: true, panes: map[string]*proto.PaneTurns{
		"%1": pane("%1", "2026-11-24T06:00:00Z", "done", 3),
		"%2": pane("%2", "2026-11-24T05:00:00Z", "", 4),
		// Later than %1, its fraction making the string sort before it.
		"%3": pane("%3", "2026-11-24T06:00:00.5Z", "done", 5),
	}}
	key := chatBarRecord{proto.AgentClaude, chatRecord}
	if got := w.latest(key); got == nil || got.Steps != 4 {
		t.Fatalf("not the running turn: %+v", got)
	}
	delete(w.panes, "%2")
	if got := w.latest(key); got == nil || got.Steps != 5 {
		t.Fatalf("not the pane heard from last: %+v", got)
	}
	w.panes["%3"].LastAt = w.panes["%1"].LastAt
	if got := w.latest(key); got == nil || got.Steps != 3 {
		t.Fatalf("not the first by ID: %+v", got)
	}
}
