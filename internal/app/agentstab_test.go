package app

import (
	"slices"
	"strings"
	"testing"

	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

// TestSubagentsBoard: the session a stack shows has a subscription to its
// conversation's subagents (ADR-0067), terminal or Chat, and the others none; each
// event is the whole of them; showing another session moves it, and another record
// starts it over.
func TestSubagentsBoard(t *testing.T) {
	h := chatApp(t)
	h.a.applyStatus(chatHook("one", proto.StateRunning, chatRecord))
	h.a.applyStatus(chatHook("two", proto.StateRunning, chatOther))
	h.a.AfterFrame()
	until(t, h.p.drain, func() bool { return len(h.f.boardSubscribes()) == 1 })
	b := h.f.boardSubscribes()[0]
	if b.Agent != proto.AgentClaude || b.Path != chatRecord || !strings.HasPrefix(b.SubscriptionID, subagentsIDPrefix) {
		t.Fatalf("subscribed %+v", b)
	}
	if len(h.f.subscribes()) != 0 {
		t.Fatalf("the terminal subscribed to the Chat: %+v", h.f.subscribes())
	}
	pane := h.a.m.Chats["one"]
	if _, _, got := pane.Board(); got {
		t.Fatal("a snapshot before any came")
	}

	running := &proto.ChatAgents{Subagents: []proto.ChatSubagent{{ID: "a1", ToolID: "t1", State: proto.ChatAgentRunning, StartedAt: "2026-11-17T06:00:00Z"}}}
	rounds := &proto.ChatDelegations{Rounds: []proto.ChatDelegation{{ID: "sp_3f9a1c0d2b4e6f70", Name: "chat-ready", Round: 1, Verdict: proto.VerdictWorking}}}
	h.f.board(t, proto.SubagentsChangedParams{SubscriptionID: b.SubscriptionID, Agents: running, Delegations: rounds})
	until(t, h.p.drain, func() bool { _, _, got := pane.Board(); return got })
	if a, d, _ := pane.Board(); len(a.Subagents) != 1 || a.Subagents[0].StartedAt != "2026-11-17T06:00:00Z" || len(d.Rounds) != 1 {
		t.Fatalf("the snapshot %+v %+v", a, d)
	}
	// Another ID's is nobody's; an event is the whole, and none is none.
	h.f.board(t, proto.SubagentsChangedParams{SubscriptionID: "sa_99"})
	h.f.board(t, proto.SubagentsChangedParams{SubscriptionID: b.SubscriptionID, Delegations: rounds})
	until(t, h.p.drain, func() bool { a, _, _ := pane.Board(); return len(a.Subagents) == 0 })
	if _, d, _ := pane.Board(); len(d.Rounds) != 1 {
		t.Fatal("the rounds went with the subagents")
	}

	// Showing the other session: one's ends, two's begins.
	h.a.m.Shown = "two"
	h.a.AfterFrame()
	until(t, h.p.drain, func() bool {
		return len(h.f.boardSubscribes()) == 2 && slices.Contains(h.f.boardUnsubscribes(), b.SubscriptionID)
	})
	two := h.f.boardSubscribes()[1]
	if two.Path != chatOther || len(h.f.boardNow()) != 1 {
		t.Fatalf("subscribed %+v, holds %q", two, h.f.boardNow())
	}
	// What one's said stays, and stands still.
	if a, d, got := pane.Board(); !got || len(a.Subagents) != 0 || len(d.Rounds) != 1 {
		t.Fatal("one's snapshot went as it stopped showing")
	}

	// Another record: its conversation's subagents, from nothing.
	const next = "/home/u/.claude/projects/-home-u-proj/9a1b2c.jsonl"
	h.f.board(t, proto.SubagentsChangedParams{SubscriptionID: two.SubscriptionID, Agents: running})
	until(t, h.p.drain, func() bool { _, _, got := h.a.m.Chats["two"].Board(); return got })
	h.a.applyStatus(chatHook("two", proto.StateRunning, next))
	h.a.AfterFrame()
	until(t, h.p.drain, func() bool {
		return len(h.f.boardSubscribes()) == 3 && slices.Contains(h.f.boardUnsubscribes(), two.SubscriptionID)
	})
	if got := h.f.boardSubscribes()[2]; got.Path != next {
		t.Fatalf("subscribed %+v", got)
	}
	if _, _, got := h.a.m.Chats["two"].Board(); got {
		t.Fatal("the old conversation's subagents stayed")
	}
}

// TestSubagentsBoardFailures: a record the server can't watch isn't asked for again
// till the conversation changes; another failure is, in a while.
func TestSubagentsBoardFailures(t *testing.T) {
	h := chatApp(t)
	h.f.mu.Lock()
	h.f.boardErr = proto.Errorf(proto.CodeNotFound, "chat record does not exist")
	h.f.mu.Unlock()
	h.a.applyStatus(chatHook("one", proto.StateRunning, chatRecord))
	h.a.AfterFrame()
	until(t, h.p.drain, func() bool { return len(h.f.boardSubscribes()) == 1 })
	until(t, h.p.drain, func() bool { return h.a.chats["one"].board.gone })
	if h.retries() != 0 {
		t.Fatalf("%d retries of what can't be", h.retries())
	}
	h.a.AfterFrame()
	h.p.drain()
	if len(h.f.boardSubscribes()) != 1 {
		t.Fatal("asked again for what the server can't watch")
	}

	h.f.mu.Lock()
	h.f.boardErr = proto.Errorf(proto.CodeTooLarge, "too many subagents subscriptions")
	h.f.mu.Unlock()
	h.a.applyStatus(chatHook("one", proto.StateRunning, chatOther))
	h.a.AfterFrame()
	until(t, h.p.drain, func() bool { return len(h.f.boardSubscribes()) == 2 && h.a.chats["one"].board.waiting })
	h.f.mu.Lock()
	h.f.boardErr = nil
	h.f.mu.Unlock()
	h.fireTimers()
	h.a.AfterFrame()
	until(t, h.p.drain, func() bool { return len(h.f.boardNow()) == 1 })
	if got := h.f.boardSubscribes()[2]; got.Path != chatOther {
		t.Fatalf("the retry subscribed %+v", got)
	}
}

// TestSubagentsSnapshotDoesNotTakeOver: what the agent's subagents do opens nothing:
// no tab, no record, the right island as the user left it (AGENTS.md invariant 4).
func TestSubagentsSnapshotDoesNotTakeOver(t *testing.T) {
	h := chatApp(t)
	h.a.m.Panes.RightHidden = true
	h.a.applyStatus(chatHook("one", proto.StateRunning, chatRecord))
	h.a.AfterFrame()
	until(t, h.p.drain, func() bool { return len(h.f.boardSubscribes()) == 1 })
	chosen := h.a.m.Right.Chosen
	h.f.board(t, proto.SubagentsChangedParams{SubscriptionID: h.f.boardSubscribes()[0].SubscriptionID,
		Agents:      &proto.ChatAgents{Subagents: []proto.ChatSubagent{{ID: "a1", ToolID: "t1", State: proto.ChatAgentRunning}}},
		Delegations: &proto.ChatDelegations{Rounds: []proto.ChatDelegation{{ID: "sp_3f9a1c0d2b4e6f70", Name: "chat-ready", Round: 1, Verdict: proto.VerdictNeedsUser}}}})
	until(t, h.p.drain, func() bool { _, _, got := h.a.m.Chats["one"].Board(); return got })
	h.a.AfterFrame()
	h.p.drain()
	if !h.a.m.Panes.RightHidden || h.a.m.Right.Chosen != chosen || h.a.agentsTabFor("one") != nil || h.a.m.Chats["one"].Sub != nil {
		t.Fatalf("a snapshot opened something: hidden %v, chosen %d, tab %v", h.a.m.Panes.RightHidden, h.a.m.Right.Chosen, h.a.agentsTabFor("one"))
	}
}

// TestAgentsTabOpen: the user's opening of the subagents tab finds the one there is,
// chooses it and shows the island; it follows its session's name.
func TestAgentsTabOpen(t *testing.T) {
	h := chatApp(t)
	h.a.applyStatus(chatHook("one", proto.StateRunning, chatRecord))
	h.a.AfterFrame()
	h.a.m.Panes.RightHidden = true
	h.a.do(view.Action{Kind: view.DoAgentsShow, Session: "one"})
	h.a.AfterFrame()
	h.p.drain()
	tab := h.a.agentsTabFor("one")
	right := h.a.rightPane("one")
	if tab == nil || h.a.m.Panes.RightHidden || right.Chosen < 0 || right.Tabs[right.Chosen].ID != tab.id {
		t.Fatalf("the tab %+v in %+v", tab, right)
	}
	// Another tab chosen since: opening it again chooses it, and makes no other.
	right.Chosen = -1
	h.a.do(view.Action{Kind: view.DoAgentsShow, Session: "one"})
	n := 0
	for _, tb := range right.Tabs {
		if tb.Kind == view.TabAgents {
			n++
		}
	}
	if n != 1 || right.Tabs[right.Chosen].ID != tab.id {
		t.Fatalf("%d tabs, chosen %d", n, right.Chosen)
	}
	// Nothing is opened for no session.
	h.a.do(view.Action{Kind: view.DoAgentsShow})
	if h.a.agentsTabFor("") != nil {
		t.Fatal("a tab for no session")
	}

	h.a.renameView("one", "uno")
	if tab.owner != "uno" || tab.model.Session != "uno" {
		t.Fatalf("the tab is %q's, shows %q's", tab.owner, tab.model.Session)
	}
}
