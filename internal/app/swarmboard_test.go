package app

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/i18n"

	"phroura/internal/proto"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/view"
	"phroura/internal/ui/widget"
)

// swarmPost is a post of the board as the server sends it.
func swarmPost(seq int64, agent, text string) proto.SwarmPost {
	return proto.SwarmPost{Seq: seq, Agent: agent, Time: "2026-11-24T13:07:36Z", Text: text}
}

// TestSwarmBoard: the user's opening of the board subscribes to it while the
// subagents tab shows it (ADR-0110 §6); a reset takes the place of what it held,
// posts after follow it, another ID's are nobody's; older posts come before the
// first; going back to the list ends the subscription.
func TestSwarmBoard(t *testing.T) {
	h := chatApp(t)
	h.shown(t)
	h.a.do(view.Action{Kind: view.DoSwarmBoardShow, Session: "one", On: true})
	if h.a.agentsTabFor("one") == nil {
		t.Fatal("the board opened no subagents tab")
	}
	pane := h.a.m.Chats["one"]
	if pane.SwarmBoard == nil || pane.SwarmBoard.Phase != view.ChatLoading {
		t.Fatalf("the board before its posts: %+v", pane.SwarmBoard)
	}
	h.a.AfterFrame()
	until(t, h.p.drain, func() bool { return len(h.f.swarmSubscribes()) == 1 })
	s := h.f.swarmSubscribes()[0]
	if s.Agent != proto.AgentClaude || s.Path != chatRecord || !strings.HasPrefix(s.SubscriptionID, swarmIDPrefix) {
		t.Fatalf("subscribed %+v", s)
	}

	more := 150
	h.f.swarmPosts(t, proto.SwarmPostsParams{SubscriptionID: s.SubscriptionID, Reset: true, More: &more,
		Posts: []proto.SwarmPost{swarmPost(151, "coordinator", "@adddoc You own docs/add.md."), swarmPost(152, "adddoc", "on it")}})
	until(t, h.p.drain, func() bool { return len(pane.SwarmBoard.Posts()) == 2 })
	if b := pane.SwarmBoard; b.More != 150 || !b.Live || b.Phase != view.ChatLive {
		t.Fatalf("after the reset: more %d, live %v, phase %v", b.More, b.Live, b.Phase)
	}
	h.f.swarmPosts(t, proto.SwarmPostsParams{SubscriptionID: "sw_99", Posts: []proto.SwarmPost{swarmPost(153, "x", "nobody's")}})
	h.f.swarmPosts(t, proto.SwarmPostsParams{SubscriptionID: s.SubscriptionID, Posts: []proto.SwarmPost{swarmPost(152, "adddoc", "again"), swarmPost(153, "adddoc", "@coordinator [done]")}})
	until(t, h.p.drain, func() bool { return len(pane.SwarmBoard.Posts()) == 3 })
	if got := pane.SwarmBoard.Posts(); got[2].Seq != 153 || got[1].Text != "on it" {
		t.Fatalf("posts %+v", got)
	}

	// Older posts, before the first.
	h.f.mu.Lock()
	h.f.swarmHistory = func(p proto.SwarmHistoryParams) (proto.SwarmHistoryResult, error) {
		return proto.SwarmHistoryResult{Posts: []proto.SwarmPost{swarmPost(149, "muldoc", "a"), swarmPost(150, "muldoc", "b")}, More: 0}, nil
	}
	h.f.mu.Unlock()
	h.a.do(view.Action{Kind: view.DoSwarmHistory, Session: "one"})
	if !pane.SwarmBoard.Paging {
		t.Fatal("no sign of older posts on their way")
	}
	until(t, h.p.drain, func() bool { return len(pane.SwarmBoard.Posts()) == 5 })
	if q := h.f.swarmHistories(); len(q) != 1 || q[0].SubscriptionID != s.SubscriptionID || q[0].Before != 151 || q[0].Limit != swarmHistoryPage {
		t.Fatalf("asked %+v", q)
	}
	if b := pane.SwarmBoard; b.More != 0 || b.Paging || b.First() != 149 {
		t.Fatalf("after the history: more %d, paging %v, first %d", b.More, b.Paging, b.First())
	}
	// None older: nothing to ask.
	h.a.do(view.Action{Kind: view.DoSwarmHistory, Session: "one"})
	h.p.drain()
	if len(h.f.swarmHistories()) != 1 {
		t.Fatal("asked for older posts there are none of")
	}

	// Back to the list: the subscription ends.
	h.a.do(view.Action{Kind: view.DoSwarmBoardShow, Session: "one"})
	if pane.SwarmBoard != nil {
		t.Fatal("the board stayed")
	}
	until(t, h.p.drain, func() bool { return slices.Contains(h.f.swarmUnsubscribes(), s.SubscriptionID) })
	h.a.AfterFrame()
	h.p.drain()
	if len(h.f.swarmSubscribes()) != 1 {
		t.Fatal("subscribed again to a board nobody shows")
	}
}

// TestSwarmBoardRecordCloses: a subagent's record opened in the tab takes the board's
// place, and its subscription ends.
func TestSwarmBoardRecordCloses(t *testing.T) {
	h := chatApp(t)
	h.shown(t)
	h.a.do(view.Action{Kind: view.DoSwarmBoardShow, Session: "one", On: true})
	h.a.AfterFrame()
	until(t, h.p.drain, func() bool { return len(h.f.swarmSubscribes()) == 1 })
	id := h.f.swarmSubscribes()[0].SubscriptionID
	h.a.do(view.Action{Kind: view.DoChatAgentShow, Session: "one", ID: "a1"})
	if h.a.m.Chats["one"].SwarmBoard != nil {
		t.Fatal("the board stayed under the record")
	}
	until(t, h.p.drain, func() bool { return slices.Contains(h.f.swarmUnsubscribes(), id) })
}

// TestSwarmBoardGone: a serve that can't show the board says so once, and isn't asked
// again.
func TestSwarmBoardGone(t *testing.T) {
	for _, code := range []int{proto.CodeUnsupported, proto.CodeMethodNotFound, proto.CodeNotFound} {
		h := chatApp(t)
		h.f.mu.Lock()
		h.f.swarmErr = proto.Errorf(code, "no")
		h.f.mu.Unlock()
		h.shown(t)
		h.a.do(view.Action{Kind: view.DoSwarmBoardShow, Session: "one", On: true})
		h.a.AfterFrame()
		pane := h.a.m.Chats["one"]
		until(t, h.p.drain, func() bool { return pane.SwarmBoard.Phase == view.ChatGone })
		if h.retries() != 0 {
			t.Fatalf("code %d: %d retries of what can't be", code, h.retries())
		}
		h.a.AfterFrame()
		h.p.drain()
		if n := len(h.f.swarmSubscribes()); n != 1 {
			t.Fatalf("code %d: %d subscribes", code, n)
		}
	}
}

// TestAgySubagentWaiting: agy's subagent waiting for approval (ADR-0110 §7) makes the
// session wait, with a notification of its own and a word in the row, while the
// Chat's box stays in use and no prompt is read for it; the Chat's pane holds what
// the screen showed, and lets go of it as it goes.
func TestAgySubagentWaiting(t *testing.T) {
	h := chatApp(t)
	h.term(t, "one")
	h.p.focused = false
	now := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	h.a.now = func() time.Time { return now }
	h.agy(agySelfWithWaiting(proto.StateRunning, ""))
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: true})
	h.a.AfterFrame()
	until(t, h.p.drain, func() bool { return len(h.f.subscribes()) == 1 })
	pane := h.a.m.Chats["one"]

	now = now.Add(time.Second)
	blocked := agySelfWithWaiting(proto.StateWaiting, proto.AgentWaitingSubagent)
	blocked.Blocked = []proto.PaneBlocked{{Type: "self", Role: "reviewer", Tool: "Bash", Detail: "go test ./..."}}
	h.agy(blocked)
	tx := locales.In(i18n.Locale())
	if got := rowState(h.a, "one"); got != widget.SessionWaiting {
		t.Fatalf("row %v, want waiting", got)
	}
	if n := len(h.p.notifications); n != 1 || h.p.notifications[0].Body != tx.NotifySubagentWaitingBody() {
		t.Fatalf("notifications %+v", h.p.notifications)
	}
	var status string
	h.a.editSession("one", func(row *widget.Session) { status = row.Status })
	if status != tx.SessionSubagentWaiting() {
		t.Fatalf("row says %q", status)
	}
	if got := pane.Blocked(); len(got) != 1 || got[0].Tool != "Bash" || got[0].Role != "reviewer" {
		t.Fatalf("blocked %+v", got)
	}
	if pane.Send == view.ChatSendWaiting || h.a.chatAwaits("one", h.a.chats["one"]) {
		t.Fatalf("the box is held for a subagent's approval: send %v", pane.Send)
	}

	// The agent's own prompt holds the box, as it did.
	now = now.Add(time.Second)
	h.agy(agySelfWithWaiting(proto.StateWaiting, proto.AgentWaitingPermission))
	if len(pane.Blocked()) != 0 {
		t.Fatalf("blocked stayed: %+v", pane.Blocked())
	}
	if !h.a.chatAwaits("one", h.a.chats["one"]) {
		t.Fatal("the agent's own prompt doesn't hold the box")
	}
}
