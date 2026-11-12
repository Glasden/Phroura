package proto

import "testing"

// TestSubagentRecords: the records of Claude's own subagents lie beside the
// conversation's (§6.13, ADR-0044), and nothing else is taken for one: the names
// come from the agent's files and from a terminal that put them together.
func TestSubagentRecords(t *testing.T) {
	const main = "/home/u/.claude/projects/-home-u-proj/8f3c2a.jsonl"
	claude, _ := LookupAgent(AgentClaude)
	for _, tc := range []struct{ run, id, want string }{
		{"", "a88e9e908d2e49469", "/home/u/.claude/projects/-home-u-proj/8f3c2a/subagents/agent-a88e9e908d2e49469.jsonl"},
		{"wf_912a8f4d-604", "a373c7db0ab1faf60", "/home/u/.claude/projects/-home-u-proj/8f3c2a/subagents/workflows/wf_912a8f4d-604/agent-a373c7db0ab1faf60.jsonl"},
		{"", "", ""},
		{"", "../x", ""},
		{"", "a/b", ""},
		{"", "A1", ""},
		{"", "a.meta", ""},
		{"wf_", "a1", ""},
		{"run", "a1", ""},
		{"wf_../x", "a1", ""},
		{"wf_a/b", "a1", ""},
	} {
		got := claude.SubagentRecord(main, tc.run, tc.id)
		if got != tc.want {
			t.Errorf("SubagentRecord(%q, %q) = %q, want %q", tc.run, tc.id, got, tc.want)
		}
		if got != "" && claude.SubagentTranscript(got) != main {
			t.Errorf("SubagentTranscript(%q) = %q", got, claude.SubagentTranscript(got))
		}
		if got != "" && claude.TranscriptRoot(got) != "" {
			t.Errorf("%q is taken for a conversation's record", got)
		}
	}
	for _, record := range []string{
		main,
		"/home/u/.claude/projects/-home-u-proj/8f3c2a/subagents/agent-a1.meta.json",
		"/home/u/.claude/projects/-home-u-proj/8f3c2a/subagents/workflows/wf_1/journal.jsonl",
		"/home/u/.claude/projects/-home-u-proj/8f3c2a/subagents/workflows/agent-a1.jsonl",
		"/home/u/.claude/projects/-home-u-proj/8f3c2a/subagents/deeper/agent-a1.jsonl",
		"/home/u/.claude/projects/8f3c2a/subagents/agent-a1.jsonl",
		"/home/u/.claude/projects/-home-u-proj/8f3c2a/subagents/../subagents/agent-a1.jsonl",
		"projects/-home-u-proj/8f3c2a/subagents/agent-a1.jsonl",
	} {
		if got := claude.SubagentTranscript(record); got != "" {
			t.Errorf("SubagentTranscript(%q) = %q", record, got)
		}
	}
	if got := claude.SubagentRecord("/home/u/.claude/projects/-home-u-proj/8f3c2a/subagents/agent-a1.jsonl", "", "a2"); got != "" {
		t.Errorf("a subagent's record has subagents' records of its own: %q", got)
	}
	// An agent that keeps none.
	codex, _ := LookupAgent(AgentCodex)
	if got := codex.SubagentRecord("/home/u/.codex/sessions/2026/11/09/rollout-id.jsonl", "", "a1"); got != "" {
		t.Errorf("Codex: %q", got)
	}
}
