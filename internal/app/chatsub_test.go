package app

import (
	"slices"
	"testing"

	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

// TestChatSubagentRecord: the record of one of the agent's own subagents shows in
// the session's subagents tab, as the user asked (ADR-0067): the tab opens and is
// chosen. It is a subscription beside the conversation's, which stays; each one's
// rows are its own; what the tab's list asks for is asked of the record, by the tab;
// it is read while the tab shows, Chat or no Chat; and it goes as the user goes
// back, opens another, closes the tab, or the conversation's record is replaced.
func TestChatSubagentRecord(t *testing.T) {
	const (
		base    = "/home/u/.claude/projects/-home-u-proj/8f3c2a/subagents/"
		subPath = base + "agent-a88e9e908d2e49469.jsonl"
		wfPath  = base + "workflows/wf_912a8f4d-604/agent-a373c7db0ab1faf60.jsonl"
	)
	h := chatApp(t)
	pane := h.shown(t)
	main := h.f.subscribes()[0].SubscriptionID
	show := func(id, run string) {
		h.a.do(view.Action{Kind: view.DoChatAgentShow, Session: "one", ID: id, Name: run})
		h.a.AfterFrame()
	}

	// Names that can't be those of a record of this conversation's open nothing.
	for _, bad := range [][2]string{{"../x", ""}, {"a/b", ""}, {"a1", "run"}, {"a1", "wf_../x"}, {"A1", ""}} {
		show(bad[0], bad[1])
	}
	h.a.do(view.Action{Kind: view.DoChatAgentShow, Session: "two", ID: "a1"})
	h.a.AfterFrame()
	h.p.drain()
	if pane.Sub != nil || len(h.f.subscribes()) != 1 || h.a.agentsTabFor("one") != nil || h.a.agentsTabFor("two") != nil {
		t.Fatalf("a name that is no record's opened one: %+v", h.f.subscribes())
	}
	h.a.m.Panes.RightHidden = true

	show("a88e9e908d2e49469", "")
	until(t, h.p.drain, func() bool { return len(h.f.subscribes()) == 2 })
	first := h.f.subscribes()[1]
	if first.Path != subPath || first.Agent != proto.AgentClaude || first.After != nil || first.File != "" {
		t.Fatalf("subscribed %+v", first)
	}
	if pane.Sub == nil || pane.Sub.ID != "a88e9e908d2e49469" || pane.Sub.Run != "" || pane.Sub.Pane.Phase != view.ChatLoading {
		t.Fatalf("the pane shows %+v", pane.Sub)
	}
	tab := h.a.agentsTabFor("one")
	right := h.a.rightPane("one")
	if tab == nil || pane.Sub.Pane.InTab != tab.id || h.a.m.Panes.RightHidden || right.Chosen < 0 || right.Tabs[right.Chosen].ID != tab.id ||
		right.Tabs[right.Chosen].Kind != view.TabAgents || right.Tabs[right.Chosen].Agents.Session != "one" {
		t.Fatalf("the tab: %+v, the island hidden %v, %+v", tab, h.a.m.Panes.RightHidden, right)
	}
	if now := h.f.subscribedNow(); len(now) != 2 || !slices.Contains(now, main) || len(h.f.unsubscribes()) != 0 {
		t.Fatalf("the conversation's subscription didn't stay: %q", now)
	}
	// The same again is the same.
	show("a88e9e908d2e49469", "")
	h.p.drain()
	if len(h.f.subscribes()) != 2 {
		t.Fatal("the record that shows was subscribed to again")
	}

	// Each one's rows are its own.
	sub := pane.Sub.Pane
	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: first.SubscriptionID, Reset: true, File: "1:9", Start: 50, End: 300, Rows: []proto.ChatRow{
		{Offset: 50, Kind: proto.ChatKindUser, Text: "the task"}, {Offset: 200, Kind: proto.ChatKindText, Text: "on it"}}})
	until(t, h.p.drain, func() bool { return sub.Phase == view.ChatLive })
	if got := chatTexts(sub); !slices.Equal(got, []string{"the task", "on it"}) || !sub.More || len(pane.Items()) != 2 {
		t.Fatalf("the subagent's rows %q, the conversation's %q", got, chatTexts(pane))
	}
	running := &proto.ChatAgents{Subagents: []proto.ChatSubagent{{ID: "a88e9e908d2e49469", ToolID: "t1", State: proto.ChatAgentRunning}}}
	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: main, Start: 300, End: 400, Rows: []proto.ChatRow{{Offset: 300, Kind: proto.ChatKindText, Text: "meanwhile"}}, Agents: running})
	until(t, h.p.drain, func() bool { return len(pane.Items()) == 3 })
	if len(sub.Items()) != 2 || len(pane.Agents().Subagents) != 1 || !sub.Agents().Empty() {
		t.Fatalf("the conversation's rows went to the subagent's: %q", chatTexts(sub))
	}
	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: first.SubscriptionID, Start: 300, End: 400, Rows: []proto.ChatRow{{Offset: 300, Kind: proto.ChatKindText, Text: "found"}}})
	until(t, h.p.drain, func() bool { return len(sub.Items()) == 3 })

	// What the tab's list asks for is asked of the record, and what the Chat's of the
	// conversation's.
	h.a.do(view.Action{Kind: view.DoChatHistory, Session: "one", Tab: tab.id})
	until(t, h.p.drain, func() bool { return len(h.f.history()) == 1 })
	if page := h.f.history()[0]; page.SubscriptionID != first.SubscriptionID || page.Before != 50 {
		t.Fatalf("history asked of %+v", page)
	}
	h.a.do(view.Action{Kind: view.DoChatHistory, Session: "one"})
	until(t, h.p.drain, func() bool { return len(h.f.history()) == 2 })
	if page := h.f.history()[1]; page.SubscriptionID != main || page.Before != 100 {
		t.Fatalf("the Chat's history asked of %+v", page)
	}
	// A tab that isn't the record's names none.
	h.a.do(view.Action{Kind: view.DoChatHistory, Session: "one", Tab: "s_99"})
	h.p.drain()
	if len(h.f.history()) != 2 {
		t.Fatal("another tab's history was asked for")
	}

	// The Chat hidden, the record is still read, as the tab shows it; the island
	// hidden, neither is; shown again, both go on from where they were.
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: false})
	h.a.AfterFrame()
	until(t, h.p.drain, func() bool {
		now := h.f.subscribedNow()
		return len(now) == 1 && now[0] == first.SubscriptionID
	})
	h.a.m.Panes.RightHidden = true
	h.a.AfterFrame()
	until(t, h.p.drain, func() bool { return len(h.f.subscribedNow()) == 0 })
	if pane.Sub == nil {
		t.Fatal("hiding the island let go of the subagent's record")
	}
	h.a.m.Panes.RightHidden = false
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: true})
	h.a.AfterFrame()
	until(t, h.p.drain, func() bool { return len(h.f.subscribes()) == 4 })
	var again proto.ChatSubscribeParams
	for _, s := range h.f.subscribes()[2:] {
		if s.Path == subPath {
			again = s
		}
	}
	if again.After == nil || *again.After != 400 || again.File != "1:9" {
		t.Fatalf("the subagent's record didn't go on: %+v", h.f.subscribes()[2:])
	}

	// An agent of a workflow in its place: the first is let go of.
	show("a373c7db0ab1faf60", "wf_912a8f4d-604")
	until(t, h.p.drain, func() bool {
		return len(h.f.subscribes()) == 5 && slices.Contains(h.f.unsubscribes(), again.SubscriptionID)
	})
	second := h.f.subscribes()[4]
	if second.Path != wfPath || second.After != nil || pane.Sub.Run != "wf_912a8f4d-604" || pane.Sub.Pane == sub || len(pane.Sub.Pane.Items()) != 0 {
		t.Fatalf("subscribed %+v, shows %+v", second, pane.Sub)
	}
	// What comes late for the one let go of is nobody's.
	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: again.SubscriptionID, Start: 400, End: 500, Rows: []proto.ChatRow{{Offset: 400, Kind: proto.ChatKindText, Text: "late"}}})
	h.p.drain()
	if len(pane.Sub.Pane.Items()) != 0 || len(pane.Items()) != 3 {
		t.Fatal("a row of a record let go of showed")
	}

	// A record that can't be read says so, and the conversation is as it was.
	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: second.SubscriptionID, Reset: true, File: "1:10", Start: 0, End: 10, Rows: []proto.ChatRow{{Offset: 0, Kind: proto.ChatKindUser, Text: "task"}}})
	until(t, h.p.drain, func() bool { return pane.Sub.Pane.Phase == view.ChatLive })
	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: second.SubscriptionID, Reset: true, Rows: []proto.ChatRow{}})
	until(t, h.p.drain, func() bool { return pane.Sub.Pane.Phase == view.ChatGone })
	if pane.Phase != view.ChatLive || len(pane.Items()) != 3 {
		t.Fatalf("the conversation went with the subagent's record: phase %d", pane.Phase)
	}

	// Back: only the conversation's is left, the one it had, and the tab stays.
	show("", "")
	until(t, h.p.drain, func() bool { return pane.Sub == nil && len(h.f.subscribedNow()) == 1 })
	if len(h.f.subscribes()) != 5 || h.a.chats["one"].sub != nil || h.a.agentsTabFor("one") != tab {
		t.Fatalf("going back subscribed again: %+v", h.f.subscribes()[5:])
	}

	// Closing the tab lets go of the record it shows.
	show("a88e9e908d2e49469", "")
	until(t, h.p.drain, func() bool { return len(h.f.subscribes()) == 6 })
	closed := h.f.subscribes()[5].SubscriptionID
	right = h.a.rightPane("one")
	right.Close(slices.IndexFunc(right.Tabs, func(tb view.RightTab) bool { return tb.ID == tab.id }))
	h.a.do(view.Action{Kind: view.DoCloseTab, Tab: tab.id})
	h.a.AfterFrame()
	until(t, h.p.drain, func() bool { return pane.Sub == nil && slices.Contains(h.f.unsubscribes(), closed) })
	if h.a.agentsTabFor("one") != nil {
		t.Fatal("the tab outlived its closing")
	}

	// Another record takes the conversation's place: the subagent was the old one's.
	show("a88e9e908d2e49469", "")
	until(t, h.p.drain, func() bool { return len(h.f.subscribes()) == 7 })
	last := h.f.subscribes()[6].SubscriptionID
	h.a.applyStatus(chatHook("one", proto.StateRunning, "/home/u/.claude/projects/-home-u-proj/9a1b2c.jsonl"))
	h.a.AfterFrame()
	until(t, h.p.drain, func() bool { return pane.Sub == nil && slices.Contains(h.f.unsubscribes(), last) })
	if h.a.chats["one"].sub != nil {
		t.Fatal("a subagent's record outlived its conversation's")
	}
}
