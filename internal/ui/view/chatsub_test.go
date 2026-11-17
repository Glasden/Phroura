package view

import (
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/proto"
	"phroura/internal/ui/locales"
)

// chatSubRun builds the window on the Chat of chatAgentsRows with agents, and
// does as the app would with what the user asks of a subagent's record: the
// subagents tab opens beside the Chat and shows it, its rows chatSubRows. It returns
// the actions too.
func chatSubRun(t *testing.T, agents *proto.ChatAgents) (*ui.Tester, *Model, *[]Action) {
	t.Helper()
	actions := &[]Action{}
	tt, m, _ := chatRunWith(t, func(m *Model) {
		p := m.Chats[m.Shown]
		p.Send = ChatSendReady
		p.Reset(chatAgentsRows("en", time.Now()))
		p.SetAgents(agents)
		m.Do = func(a Action) {
			*actions = append(*actions, a)
			if a.Kind != DoChatAgentShow {
				return
			}
			p.Sub = nil
			if a.ID != "" {
				if i := slices.IndexFunc(m.Right.Tabs, func(tb RightTab) bool { return tb.Kind == TabAgents }); i < 0 {
					withAgentsTab(m)
				} else {
					m.Right.Chosen, m.Panes.RightHidden = i, false
				}
				sub := &ChatPane{Agent: p.Agent, On: true, Phase: ChatLive, InTab: agentsTabID}
				sub.Reset(chatSubRows("en", time.Now()))
				p.Sub = &ChatSub{Pane: sub, ID: a.ID, Run: a.Name}
			}
		}
	})
	chatSettle(tt)
	return tt, m, actions
}

// TestChatSubagentRecord: a subagent's row shows its own record in the subagents
// tab, by the user's click alone: a bar that says whose it is and leads back to the
// tab's list, the list, and no box, as nothing is written to a subagent. The
// conversation stays as it was beside it (ADR-0067).
func TestChatSubagentRecord(t *testing.T) {
	tx := locales.In("en")
	tt, m, actions := chatSubRun(t, chatAgentsRunning("en"))
	p := m.Chats[m.Shown]
	if p.Sub != nil || len(chatActed(actions, DoChatAgentShow)) != 0 {
		t.Fatal("a subagent's record shows before the user asked")
	}
	if !tt.HasText(tx.ChatSend()) {
		t.Fatalf("no box in the conversation: %q", tt.Texts())
	}
	row := tx.ChatAgentLabel("Trace how the filters flow", tx.ChatAgentRunning())
	if err := tt.Click(row); err != nil {
		t.Fatal(err)
	}
	chatSettle(tt)
	got := chatActed(actions, DoChatAgentShow)
	if len(got) != 1 || got[0].Session != m.Shown || got[0].ID != "a2" || got[0].Name != "" {
		t.Fatalf("the row asked for %+v", got)
	}
	for _, s := range []string{tx.AgentsBack(), tx.ChatSubList(), "Trace how the filters flow", "general-purpose", tx.ChatAgentRunning(), "First, where the filters are read.",
		tx.ChatSend(), tx.ChatList(), row} {
		if !tt.HasText(s) {
			t.Fatalf("no %q in %q", s, tt.Texts())
		}
	}
	if tt.HasText(tx.ChatSubWaiting()) {
		t.Fatalf("the record says the conversation waits: %q", tt.Texts())
	}
	// The click's: the record's list doesn't take the keyboard as it comes.
	if tt.Focused(tx.ChatSubList()) {
		t.Fatal("the record took the keyboard")
	}
	sub := p.Sub.Pane
	if len(sub.turns) != 1 || sub.turns[0].state != chatTurnRunning {
		t.Fatalf("a running subagent's turn: %+v", sub.turns)
	}

	// Over, as the conversation's snapshot says: its record has no word of its
	// turn's end, and doesn't show as at work.
	p.SetAgents(chatAgentsOver("en"))
	chatSettle(tt)
	if !tt.HasText(tx.ChatAgentFailed()) || tt.HasText(tx.ChatAgentRunning()) {
		t.Fatalf("the bar of a subagent that failed: %q", tt.Texts())
	}
	if sub.turns[0].state != chatTurnFailed || !tt.HasText(tx.ChatTurnFailedAfter(chatSpan(tx, sub.turns[0].took))) {
		t.Fatalf("the turn of a subagent that failed: state %d in %q", sub.turns[0].state, tt.Texts())
	}
	// A snapshot that doesn't know it says nothing of how it stands.
	p.SetAgents(nil)
	chatSettle(tt)
	if !tt.HasText(tx.ChatItemAgent()) || tt.HasText(tx.ChatAgentFailed()) || sub.turns[0].state != chatTurnDone {
		t.Fatalf("the bar with no snapshot: %q", tt.Texts())
	}
	p.SetAgents(chatAgentsRunning("en"))

	// The agent of the conversation asks something: said here, answered there.
	p.Prompt = ChatPrompt{Open: true, Since: time.Now()}
	chatSettle(tt)
	if !tt.HasText(tx.ChatSubWaiting()) || p.Sub == nil {
		t.Fatalf("the conversation's prompt over a subagent's record: %q", tt.Texts())
	}
	p.Prompt = ChatPrompt{}

	// The list asks the record for what lies before it, by the tab.
	sub.More = true
	chatSettle(tt)
	if got := chatActed(actions, DoChatHistory); len(got) == 0 || got[len(got)-1].Tab != agentsTabID || got[len(got)-1].Session != m.Shown {
		t.Fatalf("the record asked for history as %+v", got)
	}
	sub.More = false

	// Back, by the button: the tab's list.
	if err := tt.Click(tx.AgentsBack()); err != nil {
		t.Fatal(err)
	}
	chatSettle(tt)
	if got = chatActed(actions, DoChatAgentShow); len(got) != 2 || got[1].ID != "" || got[1].Session != m.Shown || p.Sub != nil {
		t.Fatalf("back asked for %+v", got)
	}
	if !tt.HasText(tx.ChatSend()) || !tt.HasText(row) || tt.HasText(tx.AgentsBack()) || !tt.HasText(tx.AgentsLoading()) {
		t.Fatalf("the tab's list didn't come back: %q", tt.Texts())
	}

	// An agent of a workflow, by its run; and back by Escape in the list.
	if err := tt.Click(tx.ChatAgentLabel("review:perf", tx.ChatAgentRunning())); err != nil {
		t.Fatal(err)
	}
	chatSettle(tt)
	if got = chatActed(actions, DoChatAgentShow); len(got) != 3 || got[2].ID != "b2" || got[2].Name != "wf_912a8f4d-604" {
		t.Fatalf("a workflow's agent asked for %+v", got)
	}
	if !tt.HasText("review:perf") || !tt.HasText("review-changes · Review · sonnet") {
		t.Fatalf("the bar of a workflow's agent: %q", tt.Texts())
	}
	if err := tt.Click(tx.ChatSubList()); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeyEscape)
	chatSettle(tt)
	if got = chatActed(actions, DoChatAgentShow); len(got) != 4 || got[3].ID != "" || p.Sub != nil {
		t.Fatalf("Escape asked for %+v", got)
	}
}

// TestChatSubagentRecordGone: a record that can't be read says so in the tab, and
// leads back to its list; the conversation stays.
func TestChatSubagentRecordGone(t *testing.T) {
	tx := locales.In("en")
	tt, m, actions := chatSubRun(t, chatAgentsRunning("en"))
	p := m.Chats[m.Shown]
	withAgentsTab(m)
	p.Sub = &ChatSub{Pane: &ChatPane{Agent: p.Agent, On: true, Phase: ChatGone, InTab: agentsTabID}, ID: "a1"}
	chatSettle(tt)
	for _, s := range []string{tx.ChatSubGoneTitle(), tx.ChatSubGoneDesc(), "Explore · haiku", tx.AgentsBack()} {
		if !tt.HasText(s) {
			t.Fatalf("no %q in %q", s, tt.Texts())
		}
	}
	if tt.HasText(tx.ChatGoneTitle()) || !tt.HasText(tx.ChatSend()) {
		t.Fatalf("the conversation went with the record: %q", tt.Texts())
	}
	// Loading says so in the list's place.
	p.Sub = &ChatSub{Pane: &ChatPane{Agent: p.Agent, On: true, Phase: ChatLoading, InTab: agentsTabID}, ID: "a3"}
	chatSettle(tt)
	if !tt.HasText(tx.ChatSubLoading()) {
		t.Fatalf("no word of loading: %q", tt.Texts())
	}
	if n := len(chatActed(actions, DoChatAgentShow)); n != 0 {
		t.Fatalf("%d actions with no click", n)
	}
}
