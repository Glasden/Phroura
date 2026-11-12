package app

import (
	"testing"

	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

// TestChatAgentsFollowTheServer: what the agent's own subagents and workflows are
// doing is the server's last snapshot (protocol §6.13, ADR-0044). One comes alone,
// with no rows and no way on in the record, and replaces the one before it; rows
// without one leave it; a reset without one says there are none; and with the
// subscription gone it stays, standing still, till the next one tells.
func TestChatAgentsFollowTheServer(t *testing.T) {
	h := chatApp(t)
	pane := h.shown(t)
	id := h.f.subscribes()[0].SubscriptionID
	states := func() string {
		out := ""
		for _, s := range pane.Agents().Subagents {
			out += s.ID + "=" + s.State + " "
		}
		for _, w := range pane.Agents().Workflows {
			out += w.Run + "=" + w.State + " "
		}
		return out
	}
	if got := states(); got != "" {
		t.Fatalf("a reset without agents: %q", got)
	}

	running := &proto.ChatAgents{Subagents: []proto.ChatSubagent{{ID: "a1", ToolID: "t1", State: proto.ChatAgentRunning}}}
	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: id, Start: 300, End: 300, Rows: []proto.ChatRow{}, Agents: running})
	until(t, h.p.drain, func() bool { return states() == "a1=running " })
	if len(pane.Items()) != 2 || h.a.chats["one"].id != id {
		t.Fatalf("an event of agents alone changed the rows or ended the subscription: %d rows", len(pane.Items()))
	}

	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: id, Start: 300, End: 400, Rows: []proto.ChatRow{{Offset: 300, Kind: proto.ChatKindText, Text: "more"}}})
	until(t, h.p.drain, func() bool { return len(pane.Items()) == 3 })
	if got := states(); got != "a1=running " {
		t.Fatalf("rows without agents: %q", got)
	}

	done := &proto.ChatAgents{Subagents: []proto.ChatSubagent{{ID: "a1", ToolID: "t1", State: proto.ChatAgentDone}},
		Workflows: []proto.ChatWorkflow{{Run: "wf_1", State: proto.ChatAgentRunning}}}
	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: id, Start: 400, End: 400, Rows: []proto.ChatRow{}, Agents: done})
	until(t, h.p.drain, func() bool { return states() == "a1=done wf_1=running " })

	// The server has none left to tell of: an empty one, not a missing one.
	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: id, Start: 400, End: 400, Rows: []proto.ChatRow{}, Agents: &proto.ChatAgents{}})
	until(t, h.p.drain, func() bool { return states() == "" })
	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: id, Start: 400, End: 400, Rows: []proto.ChatRow{}, Agents: done})
	until(t, h.p.drain, func() bool { return states() == "a1=done wf_1=running " })

	// The subscription ends: what it last told stays to be read.
	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: id, Ended: true})
	until(t, h.p.drain, func() bool { return h.a.chats["one"].id == "" })
	if got := states(); got != "a1=done wf_1=running " {
		t.Fatalf("after the subscription's end: %q", got)
	}

	// The next starts over, and its reset is all there is: here with a snapshot,
	// then, the record replaced, with none.
	h.fireTimers()
	until(t, h.p.drain, func() bool { return len(h.f.subscribes()) == 2 })
	next := h.f.subscribes()[1].SubscriptionID
	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: next, Reset: true, File: "1:2", Start: 0, End: 400,
		Rows: []proto.ChatRow{{Offset: 0, Kind: proto.ChatKindUser, Text: "hello"}}, Agents: running})
	until(t, h.p.drain, func() bool { return states() == "a1=running " })
	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: next, Ended: true})
	until(t, h.p.drain, func() bool { return h.a.chats["one"].id == "" })
	h.fireTimers()
	until(t, h.p.drain, func() bool { return len(h.f.subscribes()) == 3 })
	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: h.f.subscribes()[2].SubscriptionID, Reset: true, File: "1:3", Start: 0, End: 50,
		Rows: []proto.ChatRow{{Offset: 0, Kind: proto.ChatKindUser, Text: "new"}}})
	until(t, h.p.drain, func() bool { return len(pane.Items()) == 1 && pane.Items()[0].Text == "new" })
	if got := states(); got != "" || pane.Phase != view.ChatLive {
		t.Fatalf("another record shows the last one's agents: %q", got)
	}
}
