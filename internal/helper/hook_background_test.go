package helper

import (
	"reflect"
	"strings"
	"testing"

	"phroura/internal/proto"
)

// TestHookClaudeBackground: a Stop tells what still runs behind the turn it ends,
// counted by kind from its background_tasks (protocol appendix B, ADR-0044). Only
// what it says is running counts; a list that can't be read, or holds nothing
// that runs, leaves the status as a Stop's without one; and no other event tells.
func TestHookClaudeBackground(t *testing.T) {
	for _, tc := range []struct {
		name, event, tasks string
		want               *proto.StatusBackground
	}{
		{"both", "Stop", `[{"id":"a1","type":"subagent","status":"running","description":"d","agent_type":"Explore"},
			{"id":"a2","type":"subagent","status":"running"},{"id":"w1","type":"workflow","status":"running","name":"review"}]`,
			&proto.StatusBackground{Subagents: 2, Workflows: 1}},
		{"other kinds", "Stop", `[{"id":"s1","type":"shell","status":"running"},{"id":"x","status":"running"},{"id":"y","type":"subagent"}]`,
			&proto.StatusBackground{Subagents: 1, Other: 2}},
		{"not running", "Stop", `[{"id":"a1","type":"subagent","status":"completed"},{"id":"a2","type":"workflow","status":"failed"}]`, nil},
		{"some unreadable", "Stop", `[7,"x",{"type":3},{"type":"workflow","status":1},{"type":"workflow","status":null},null]`,
			&proto.StatusBackground{Workflows: 1, Other: 1}},
		{"empty", "Stop", `[]`, nil},
		{"not a list", "Stop", `{"a1":{"type":"subagent"}}`, nil},
		{"null", "Stop", `null`, nil},
		{"failure", "StopFailure", `[{"type":"subagent","status":"running"}]`, &proto.StatusBackground{Subagents: 1}},
		{"not a turn's end", "UserPromptSubmit", `[{"type":"subagent","status":"running"}]`, nil},
		{"not a turn's end either", "SessionStart", `[{"type":"subagent","status":"running"}]`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := `{"hook_event_name":"` + tc.event + `","session_id":"s","transcript_path":"/home/u/t.jsonl","last_assistant_message":"done","background_tasks":` + tc.tasks + `}`
			p, err := (claudeAgent{}).ParseHook(hookStdin, []byte(input))
			if err != nil || p == nil {
				t.Fatalf("parsed %+v, %v", p, err)
			}
			if !reflect.DeepEqual(p.Background, tc.want) {
				t.Fatalf("background %+v, want %+v", p.Background, tc.want)
			}
			// The kind is the caller's to say.
			p.Agent.Kind = proto.AgentClaude
			if e := p.Validate(); e != nil {
				t.Fatalf("the status is not one the terminal takes: %v", e)
			}
		})
	}
	// More than a count says is the most it says.
	many := `[` + strings.Repeat(`{"type":"subagent","status":"running"},`, proto.MaxStatusBackground+5) + `{"type":"workflow"}]`
	p, err := (claudeAgent{}).ParseHook(hookStdin, []byte(`{"hook_event_name":"Stop","session_id":"s","background_tasks":`+many+`}`))
	if err != nil || p == nil || p.Background == nil || *p.Background != (proto.StatusBackground{Subagents: proto.MaxStatusBackground, Workflows: 1}) {
		t.Fatalf("parsed %+v, %v", p, err)
	}
	// A subagent's own end tells nothing of the conversation's: its event is dropped.
	p, err = (claudeAgent{}).ParseHook(hookStdin, []byte(`{"hook_event_name":"StopFailure","session_id":"s","agent_id":"a1","background_tasks":[{"type":"subagent","status":"running"}]}`))
	if err != nil || p != nil {
		t.Fatalf("a subagent's event told %+v, %v", p, err)
	}
}
