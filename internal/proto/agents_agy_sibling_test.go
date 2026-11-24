package proto

import "testing"

// agy's subagents, workflows' agents and swarm members are conversations of their
// own beside the main one (ADR-0110).
func TestSubagentRecordAgySibling(t *testing.T) {
	spec, _ := LookupAgent(AgentAgy)
	main := "/home/u/.gemini/antigravity-cli/brain/72cc4f01-c09a-4000-a02a-3f6e97ecec25/.system_generated/logs/transcript_full.jsonl"
	child := "d767f10e-a7d0-4de3-88f5-0a691ba39082"
	want := "/home/u/.gemini/antigravity-cli/brain/" + child + "/.system_generated/logs/transcript_full.jsonl"
	for _, run := range []string{"", "s9"} {
		if got := spec.SubagentRecord(main, run, child); got != want {
			t.Fatalf("run %q: %q", run, got)
		}
	}
	for _, id := range []string{"", "72cc4f01-c09a-4000-a02a-3f6e97ecec25", "D767F10E-A7D0-4DE3-88F5-0A691BA39082", "../x", "a/b", child + "/.."} {
		if got := spec.SubagentRecord(main, "", id); got != "" {
			t.Fatalf("id %q: %q", id, got)
		}
	}
	if spec.SubagentRecord("/home/u/notes.jsonl", "", child) != "" {
		t.Fatal("a record outside the layout")
	}
}
