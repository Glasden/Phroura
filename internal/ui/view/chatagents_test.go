package view

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/proto"
	"phroura/internal/ui/locales"
)

// TestChatAgentsMatchTheRecord: a subagent is found by the call that started it, a
// workflow by the ref of its call's result, a nested subagent under the one that
// started it; what no loaded row started doesn't show, and a snapshot replaces the
// one before it whole (ADR-0044).
func TestChatAgentsMatchTheRecord(t *testing.T) {
	p := chatPaneOf(chatAgentsRows("en", time.Now())...)
	a := chatAgentsRunning("en")
	// Started by a call that isn't loaded, by a subagent that isn't known, and a
	// workflow no result names.
	a.Subagents = append(a.Subagents,
		proto.ChatSubagent{ID: "a8", ToolID: "t-gone", Label: "unseen", State: proto.ChatAgentRunning},
		proto.ChatSubagent{ID: "a9", ToolID: "t91", Parent: "a-gone", Label: "orphan", State: proto.ChatAgentRunning})
	a.Workflows = append(a.Workflows, proto.ChatWorkflow{Run: "wf_other", State: proto.ChatAgentRunning})
	p.SetAgents(a)

	tr := &p.turns[0]
	at := p.agentsIn(tr.from, tr.tail)
	subs, flows := at.subs, at.flows
	if !slices.Equal(subs, []int{0, 1}) || !slices.Equal(flows, []int{0}) {
		t.Fatalf("subagents %v, workflows %v", subs, flows)
	}
	var rows []string
	for _, r := range p.agentRows(subs) {
		rows = append(rows, strings.Repeat(">", r.depth)+p.agents.subs[r.sub].ID)
	}
	if !slices.Equal(rows, []string{"a1", "a2", ">a3"}) {
		t.Fatalf("rows %q", rows)
	}
	if s := p.subagentOf(&p.items[2]); s == nil || s.ID != "a1" {
		t.Fatalf("the call's subagent: %+v", s)
	}
	if w := p.workflowOf(&p.items[4]); w == nil || w.Run != "wf_912a8f4d-604" {
		t.Fatalf("the call's workflow: %+v", w)
	}
	if got := chatItemAbout(p, &p.items[4], chatToolWorkflow); got != "review-changes" {
		t.Fatalf("a workflow's line is about %q", got)
	}

	// Subagents that claim each other as parents end somewhere.
	p.SetAgents(&proto.ChatAgents{Subagents: []proto.ChatSubagent{
		{ID: "a1", ToolID: "t31", State: proto.ChatAgentRunning},
		{ID: "a2", Parent: "a1", State: proto.ChatAgentRunning},
		{ID: "a1", Parent: "a2", State: proto.ChatAgentRunning},
	}})
	if n := len(p.agentRows([]int{0})); n > 3 {
		t.Fatalf("%d rows of a loop", n)
	}

	// All of its text is the agent's, cleaned as the rows' is.
	p.SetAgents(&proto.ChatAgents{
		Subagents: []proto.ChatSubagent{{ID: "a1", ToolID: "t31", Label: "safe\u202etxt.exe", Type: "Ex\u202eplore", State: proto.ChatAgentDone}},
		Workflows: []proto.ChatWorkflow{{Run: "wf_912a8f4d-604", Name: "re\u202eview", State: proto.ChatAgentDone, Phases: []string{"One", "O\u202ene"},
			Agents: []proto.ChatWorkflowAgent{{ID: "b1", Phase: "O\u202ene", Label: "x\u202ey", State: proto.ChatAgentDone}}}},
	})
	got := p.Agents()
	if s := got.Subagents[0]; strings.ContainsAny(s.Label+s.Type, "\u202e") {
		t.Fatalf("a subagent's text not cleaned: %q %q", s.Label, s.Type)
	}
	if w := got.Workflows[0]; strings.ContainsAny(w.Name+w.Agents[0].Label, "\u202e") || len(w.Phases) != 1 || w.Agents[0].Phase != w.Phases[0] {
		t.Fatalf("a workflow's text not cleaned: %+v", w)
	}

	p.SetAgents(nil)
	if at := p.agentsIn(tr.from, tr.tail); !at.empty() || !p.Agents().Empty() {
		t.Fatal("a snapshot outlived the one that replaced it")
	}
	p.SetAgents(chatAgentsRunning("en"))
	p.Clear()
	if !p.Agents().Empty() {
		t.Fatal("another record shows this one's subagents")
	}
}

// TestChatWorkflowRows: a card lists the agents of no phase first, then each phase
// with those of its agents that ended and started.
func TestChatWorkflowRows(t *testing.T) {
	w := &proto.ChatWorkflow{Phases: []string{"One", "Two", "Three"}, Agents: []proto.ChatWorkflowAgent{
		{ID: "a", Phase: "One", State: proto.ChatAgentDone},
		{ID: "b", State: proto.ChatAgentRunning},
		{ID: "c", Phase: "Two", State: proto.ChatAgentRunning},
		{ID: "d", Phase: "One", State: proto.ChatAgentFailed},
		{ID: "e", Phase: "Gone", State: proto.ChatAgentDone},
	}}
	var got []string
	for _, r := range chatWorkflowRows(w) {
		if r.agent < 0 {
			got = append(got, r.phase+" "+offsetText(r.ended)+"/"+offsetText(r.started))
			continue
		}
		got = append(got, w.Agents[r.agent].ID)
	}
	want := []string{"b", "e", "One 2/2", "a", "d", "Two 0/1", "c", "Three 0/0"}
	if !slices.Equal(got, want) {
		t.Fatalf("rows %q, want %q", got, want)
	}
}

// chatAgentsRun builds the window on the Chat of chatAgentsRows with agents.
func chatAgentsRun(t *testing.T, agents *proto.ChatAgents, edit func(p *ChatPane)) (*ui.Tester, *Model) {
	t.Helper()
	tt, m, _ := chatRunWith(t, func(m *Model) {
		p := m.Chats[m.Shown]
		p.Send = ChatSendReady
		p.Reset(chatAgentsRows("en", time.Now()))
		p.SetAgents(agents)
		if edit != nil {
			edit(p)
		}
	})
	chatSettle(tt)
	return tt, m
}

// TestChatAgentsShow: what an ended turn started shows under its folded line, and
// with the work open under the line of the segment, once: a row for each subagent,
// the workflow's card by phase. The calls' own lines end in the same states.
func TestChatAgentsShow(t *testing.T) {
	tx := locales.In("en")
	tt, m := chatAgentsRun(t, chatAgentsRunning("en"), nil)
	for _, s := range []string{"review-changes", "Explore · haiku", "general-purpose", "review:perf", tx.ChatWorkflowPhaseProgress(1, 2), tx.ChatWorkflowPhaseProgress(0, 1),
		tx.ChatAgentLabel("Find where the URL's parameters are read and written", tx.ChatAgentRunning()), tx.ChatWorkflowLabel("review-changes", tx.ChatAgentRunning())} {
		if !tt.HasText(s) {
			t.Fatalf("no %q in %q", s, tt.Texts())
		}
	}
	call := tx.ChatItemWorkflow() + " · review-changes"
	if tt.HasText(call) {
		t.Fatal("the folded work shows its calls")
	}
	count := func(s string) (n int) {
		for _, got := range tt.Texts() {
			if got == s {
				n++
			}
		}
		return n
	}
	// The nested one lies in from the one that started it.
	outer, _ := tt.Find("Trace how the filters flow")
	inner, ok := tt.Find("Find where the URL's parameters are read and written")
	if !ok || inner.X <= outer.X || inner.Y <= outer.Y {
		t.Fatalf("the nested subagent at %+v, its parent at %+v", inner, outer)
	}

	// Open: under the segment's line and no longer the turn's, with the calls' lines.
	p := m.Chats[m.Shown]
	p.work = map[ChatKey]bool{{Offset: 200}: true}
	p.segs = map[ChatKey]bool{{Offset: 200}: true}
	chatSettle(tt)
	if n := count("review-changes"); n != 2 {
		t.Fatalf("the workflow's name shows %d times, want its card and its call", n)
	}
	if n := count(tx.ChatWorkflowLabel("review-changes", tx.ChatAgentRunning())); n != 1 {
		t.Fatalf("%d cards", n)
	}
	if !tt.HasText(call) {
		t.Fatalf("no line of the workflow's call in %q", tt.Texts())
	}

	// Over: the totals, the phase none of whose agents started, and why it failed.
	over := chatAgentsOver("en")
	over.Workflows[0].State, over.Workflows[0].Error = proto.ChatAgentFailed, "ReferenceError: verdicts is not defined"
	over.Workflows[0].Agents = over.Workflows[0].Agents[:3]
	p.SetAgents(over)
	chatSettle(tt)
	for _, s := range []string{tx.ChatWorkflowFailed(), "ReferenceError: verdicts is not defined", tx.ChatWorkflowPhaseNone(), tx.ChatWorkflowPhaseAgents(2),
		chatJoin(tx.ChatWorkflowPhaseAgents(3), tx.ChatWorkflowTokens("184K"), tx.ChatWorkflowCalls(47), tx.ChatWorkflowTook(chatSpan(tx, 154*time.Second))),
		tx.ChatAgentFailed(), tx.ChatAgentStopped()} {
		if !tt.HasText(s) {
			t.Fatalf("no %q in %q", s, tt.Texts())
		}
	}
	if tt.HasText(tx.ChatAgentRunning()) {
		t.Fatal("something still runs")
	}

	// None the server knows: the calls' lines as they always were.
	p.SetAgents(nil)
	chatSettle(tt)
	if tt.HasText(tx.ChatAgentDone()) || tt.HasText("sonnet") || !tt.HasText(tx.ChatItemWorkflow()) || tt.HasText(call) {
		t.Fatalf("without a snapshot: %q", tt.Texts())
	}
}

// TestChatAgentsFoldPastTheFirst: a card shows its first agents and folds the rest,
// with the phases that follow, under a row that shows them; so do the subagents
// under a line.
func TestChatAgentsFoldPastTheFirst(t *testing.T) {
	tx := locales.In("en")
	over := chatAgentsOver("en")
	for i, id := range []string{"c1", "c2", "c3", "c4", "c5", "c6"} {
		over.Subagents = append(over.Subagents, proto.ChatSubagent{ID: id, Parent: "a2", Label: "nested " + offsetText(i), State: proto.ChatAgentDone})
	}
	tt, _ := chatAgentsRun(t, over, nil)
	if tt.HasText("verify:filters.css") || tt.HasText(tx.ChatWorkflowPhaseNone()) || tt.HasText("nested 5") {
		t.Fatalf("the rest show folded: %q", tt.Texts())
	}
	if !tt.HasText("verify:url.ts") || !tt.HasText("nested 2") {
		t.Fatalf("the first don't show: %q", tt.Texts())
	}
	// Three subagents and the six under one, past the six that show; two agents of
	// the card past its six.
	if err := tt.Click(tx.ChatAgentsMore(3)); err != nil {
		t.Fatal(err)
	}
	chatSettle(tt)
	if !tt.HasText("nested 5") || tt.HasText("verify:filters.css") {
		t.Fatalf("the subagents' rest: %q", tt.Texts())
	}
	chatScrollTo(t, tt, tx.ChatAgentsMore(2))
	if err := tt.Click(tx.ChatAgentsMore(2)); err != nil {
		t.Fatal(err)
	}
	chatSettle(tt)
	if !tt.HasText("verify:filters.css") || !tt.HasText(tx.ChatWorkflowPhaseNone()) {
		t.Fatalf("the card's rest: %q", tt.Texts())
	}
	if err := tt.Click(tx.ChatAgentsLess()); err != nil {
		t.Fatal(err)
	}
	chatSettle(tt)
	if tt.HasText("nested 5") && tt.HasText("verify:filters.css") {
		t.Fatal("nothing folded again")
	}
}

// TestChatAgentsNeverTheKilnRed: a subagent at work waits on nobody (DESIGN §5), and
// one that failed is Danger, as a failed call is.
func TestChatAgentsNeverTheKilnRed(t *testing.T) {
	for _, state := range []string{proto.ChatAgentRunning, proto.ChatAgentDone, proto.ChatAgentFailed, proto.ChatAgentStopped, proto.ChatAgentInterrupted, "later"} {
		for _, flow := range []bool{false, true} {
			word := chatAgentStateWord(locales.In("en"), state, flow)
			if (word == "") != (state == "later") {
				t.Fatalf("%s: %q", state, word)
			}
		}
	}
	if w, s := chatAgentStateWord(locales.In("en"), proto.ChatAgentFailed, true), chatAgentStateWord(locales.In("en"), proto.ChatAgentFailed, false); w == s {
		t.Fatalf("a workflow and a subagent fail alike: %q", w)
	}
}
