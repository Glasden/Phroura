package helper

import (
	"os"
	"path"
	"strings"
	"testing"
)

// A journal is read as it grows: what one poll leaves unfinished the next takes,
// and the record of an agent still at work is read once.
func TestChatAgentsJournalGrows(t *testing.T) {
	env, record := chatAgentsFixture(t, "wf-running", true)
	dir := path.Join(strings.TrimSuffix(record, ".jsonl"), "subagents/workflows/wf_6f1cbf5f-b83")
	journal := path.Join(dir, "journal.jsonl")
	var cache chatAgentsCache
	states := func() string {
		t.Helper()
		got := (claudeAgent{}).ChatAgents(env, record, &cache)
		if len(got.Workflows) != 1 || !got.Valid() {
			t.Fatal(got)
		}
		var out []string
		for _, a := range got.Workflows[0].Agents {
			out = append(out, a.ID+"="+a.State)
		}
		return strings.Join(out, " ")
	}
	if got := states(); got != "a238c3e5e660b20d7=done a872548fcc620c11f=running" {
		t.Fatal(got)
	}
	at := cache.journals[journal].offset
	// Half a line is no record yet, and is not passed over either.
	chatAppend(t, journal, `{"type":"result","agentId":"a872548fcc620c11f","result":"`+strings.Repeat("r", 100<<10))
	if got := states(); got != "a238c3e5e660b20d7=done a872548fcc620c11f=running" || cache.journals[journal].offset != at {
		t.Fatal(got, cache.journals[journal].offset, at)
	}
	chatAppend(t, journal, `"}`+"\n"+`{"type":"started","agentId":"a9efc447be8bb85a8","label":"two:c","phase":"Two"}`+"\n")
	if got := states(); got != "a238c3e5e660b20d7=done a872548fcc620c11f=done a9efc447be8bb85a8=running" {
		t.Fatal(got)
	}
	// Shorter than what was read of it, it is another journal, read from its start.
	writeTestFile(t, journal, `{"type":"launched"}`+"\n"+`{"type":"started","agentId":"a1","label":"again"}`+"\n")
	if got := states(); got != "a1=running" {
		t.Fatal(got)
	}

	// A record that told when it began is not opened again while its agent is at
	// work: unreadable now, it still orders its workflow.
	rec := path.Join(dir, "agent-a1.jsonl")
	writeTestFile(t, rec, `{"type":"user","timestamp":"2026-11-12T01:02:03.000Z"}`+"\n")
	states()
	if cache.starts[rec].IsZero() {
		t.Fatal("the record's start was not kept")
	}
	if err := os.Remove(rec); err != nil {
		t.Fatal(err)
	}
	states()
	if cache.starts[rec].IsZero() {
		t.Fatal("the record's start was read again")
	}
}
