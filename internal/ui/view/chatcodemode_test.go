package view

import (
	"slices"
	"testing"
	"time"

	"phroura/internal/proto"
)

// chatCodeModeRows is a Claude Code Mode conversation (ADR-0052): one script starts
// subagents and a delegation and returns at once; minutes later what it left running
// wakes the agent, which reviews and edits through its code.
func chatCodeModeRows(now time.Time) []proto.ChatRow {
	at := func(d time.Duration) string { return now.Add(d).UTC().Format(time.RFC3339Nano) }
	return []proto.ChatRow{
		{Offset: 100, At: at(0), Kind: proto.ChatKindUser, Text: "Start the four lines."},
		{Offset: 200, At: at(time.Second), Kind: proto.ChatKindToolUse, ToolID: "t-edit", Tool: "Edit", Summary: "docs/plan.md", Text: "x"},
		{Offset: 210, At: at(time.Second), Kind: proto.ChatKindToolResult, ToolID: "t-edit", Added: chatInt(3), Removed: chatInt(1)},
		{Offset: 250, At: at(1500 * time.Millisecond), Kind: proto.ChatKindToolUse, ToolID: "t-bash", Tool: "Bash", Summary: "phroura delegate c.md", Text: "phroura delegate c.md"},
		{Offset: 260, At: at(1500 * time.Millisecond), Kind: proto.ChatKindToolResult, ToolID: "t-bash", Ref: "bnamed", Text: "Command running in background."},
		{Offset: 300, At: at(2 * time.Second), Kind: proto.ChatKindToolUse, ToolID: "t-repl", Tool: "REPL", Script: true, Text: "tools.Agent({description: 'A'}); $`phroura delegate d.md`"},
		{Offset: 310, At: at(2 * time.Second), Kind: proto.ChatKindToolResult, ToolID: "t-repl", Text: "(dispatched #99)"},
		{Offset: 400, At: at(5 * time.Second), Kind: proto.ChatKindText, Text: "The lines are under way."},
		{Offset: 500, At: at(9 * time.Minute), Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeWake},
		{Offset: 600, At: at(9*time.Minute + time.Second), Kind: proto.ChatKindToolUse, ToolID: "t-repl2", Tool: "REPL", Script: true, Text: "await edit('link.dart', a, b)"},
		{Offset: 610, At: at(9*time.Minute + time.Second), Kind: proto.ChatKindToolResult, ToolID: "t-repl2", Text: "(dispatched #100)"},
		{Offset: 620, At: at(9*time.Minute + 2*time.Second), Kind: proto.ChatKindToolUse, ToolID: "repl_e1", Tool: "Edit", Nested: true, Summary: "mobile/core/lib/link.dart", Text: "x"},
		{Offset: 630, At: at(9*time.Minute + 2*time.Second), Kind: proto.ChatKindToolResult, ToolID: "repl_e1", Added: chatInt(2), Removed: chatInt(5)},
		{Offset: 700, At: at(9*time.Minute + 10*time.Second), Kind: proto.ChatKindText, Text: "D is back; reviewing it."},
		{Offset: 800, At: at(9*time.Minute + 11*time.Second), Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeTurnEnd, DurationMs: chatFloat(11000)},
	}
}

// TestChatCodeModeWake: what the background code told an idle agent starts a turn,
// shown at its head, and the turn before it ends there: each turn's card lists only
// what it changed.
func TestChatCodeModeWake(t *testing.T) {
	p := &ChatPane{}
	p.Reset(chatCodeModeRows(time.Now()))
	p.SetCards(true)
	p.laidOut()
	if len(p.turns) != 2 {
		t.Fatalf("%d turns", len(p.turns))
	}
	if start := p.turns[1].start; start < 0 || p.items[start].Notice != proto.ChatNoticeWake {
		t.Fatalf("the second turn starts with %d", start)
	}
	if !slices.ContainsFunc(p.entries, func(e chatEntry) bool { return e.kind == chatEntryItem && e.item == p.turns[1].start }) {
		t.Fatal("the wake doesn't show")
	}
	paths := func(turn int) []string {
		var out []string
		for _, f := range p.turns[turn].changes {
			out = append(out, f.path)
		}
		return out
	}
	if got := paths(0); !slices.Equal(got, []string{"docs/plan.md"}) {
		t.Fatalf("first turn's changes %q", got)
	}
	if got := paths(1); !slices.Equal(got, []string{"mobile/core/lib/link.dart"}) {
		t.Fatalf("second turn's changes %q", got)
	}
}

// TestChatCodeModeSubagents: a subagent Code Mode's code started goes with the code's
// call while its own isn't in the record, and stays there once it is, in a later
// turn; with the code's call not loaded it goes with its own.
func TestChatCodeModeSubagents(t *testing.T) {
	now := time.Now()
	rows := chatCodeModeRows(now)
	p := chatPaneOf(rows...)
	agents := &proto.ChatAgents{Subagents: []proto.ChatSubagent{
		{ID: "a1", ToolID: "repl_a1", ScriptToolID: "t-repl", Label: "A", State: proto.ChatAgentRunning},
		{ID: "a2", ToolID: "repl_a2", ScriptToolID: "t-repl", Label: "B", State: proto.ChatAgentRunning},
		{ID: "a3", ToolID: "repl_a3", Parent: "a1", Label: "inner", State: proto.ChatAgentRunning},
	}}
	p.SetAgents(agents)
	in := func(turn int) []int {
		tr := &p.turns[turn]
		subs := p.agentsIn(tr.from, tr.tail).subs
		return subs
	}
	if got := in(0); !slices.Equal(got, []int{0, 1}) {
		t.Fatalf("the code's turn %v", got)
	}
	if got := len(p.agentRows(in(0))); got != 3 {
		t.Fatalf("%d rows with the nested one", got)
	}
	// A1's own call ends, minutes later, in the turn its result woke.
	at := now.Add(9*time.Minute + 3*time.Second).UTC().Format(time.RFC3339Nano)
	p.Append([]proto.ChatRow{
		{Offset: 640, At: at, Kind: proto.ChatKindToolUse, ToolID: "repl_a1", Tool: "Agent", Nested: true, Summary: "A", Text: "A"},
		{Offset: 650, At: at, Kind: proto.ChatKindToolResult, ToolID: "repl_a1", Text: "done"},
	})
	p.laidOut()
	if got, later := in(0), in(1); !slices.Equal(got, []int{0, 1}) || len(later) != 0 {
		t.Fatalf("after its call ended: %v, later %v", got, later)
	}
	if s := p.subagentOf(&p.items[len(p.items)-1]); s == nil || s.ID != "a1" {
		t.Fatalf("its own call's subagent %+v", s)
	}
	// Loaded from the wake on: its own call is where it goes.
	p = chatPaneOf(append(slices.Clone(rows[8:]),
		proto.ChatRow{Offset: 640, At: at, Kind: proto.ChatKindToolUse, ToolID: "repl_a1", Tool: "Agent", Nested: true, Summary: "A", Text: "A"})...)
	p.SetAgents(agents)
	if got := in(0); !slices.Equal(got, []int{0}) {
		t.Fatalf("without the code's call %v", got)
	}
}

// TestChatCodeModeDelegations: a round whose task no loaded result names goes, by when
// its command started, with the last call from before then; one a result names stays
// with that call; one older than what is loaded, or without the time, goes nowhere.
func TestChatCodeModeDelegations(t *testing.T) {
	now := time.Now()
	at := func(d time.Duration) string { return now.Add(d).UTC().Format(time.RFC3339Nano) }
	p := chatPaneOf(chatCodeModeRows(now)...)
	p.SetDelegations(&proto.ChatDelegations{Rounds: []proto.ChatDelegation{
		{ID: "sp_0000000000000001", Name: "mobile-d", Round: 1, Task: "b3dgor9qc", CalledAt: at(2300 * time.Millisecond), Verdict: proto.VerdictWorking},
		{ID: "sp_0000000000000002", Name: "older", Round: 1, Task: "bgta6qm47", CalledAt: at(-time.Hour), Verdict: proto.VerdictWorking},
		{ID: "sp_0000000000000003", Name: "named", Round: 1, Task: "bnamed", CalledAt: at(9*time.Minute + 5*time.Second), Verdict: proto.VerdictWorking},
		{ID: "sp_0000000000000004", Name: "untimed", Round: 1, Task: "bnone", Verdict: proto.VerdictWorking},
	}})
	p.laidOut()
	in := func(turn int) []int {
		tr := &p.turns[turn]
		return p.delegationsIn(tr.from, tr.tail)
	}
	if got := in(0); !slices.Equal(got, []int{2, 0}) {
		t.Fatalf("the first turn's rounds %v", got)
	}
	if got := in(1); len(got) != 0 {
		t.Fatalf("the woken turn's rounds %v", got)
	}
	if got := p.dels.byItem[p.tools["t-repl"]]; !slices.Equal(got, []int{0}) {
		t.Fatalf("placed at %v", p.dels.byItem)
	}
	// Its command's own call, ended with the round, names no task: the round stays.
	end := at(9*time.Minute + 20*time.Second)
	p.Append([]proto.ChatRow{
		{Offset: 900, At: end, Kind: proto.ChatKindToolUse, ToolID: "repl_b1", Tool: "Bash", Nested: true, Summary: "phroura delegate d.md", Text: "phroura delegate d.md"},
		{Offset: 910, At: end, Kind: proto.ChatKindToolResult, ToolID: "repl_b1", Text: "mobile-d done"},
	})
	p.laidOut()
	if got := in(0); !slices.Equal(got, []int{2, 0}) {
		t.Fatalf("after the command ended %v", got)
	}
}
