package proto

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestSessionStatusVector decodes session.status's params as protocol §5.5
// shows them, its comments taken out.
func TestSessionStatusVector(t *testing.T) {
	const params = `{
  "state": "waiting",
  "message": "需要确认：执行 rm -rf dist",
  "agent": {
    "kind": "claude",
    "sessionId": "8f3c2a",
    "transcriptPath": "/home/u/.claude/projects/-home-u-proj/8f3c2a.jsonl",
    "cwd": "/home/u/proj"
  }
}`
	var p SessionStatusParams
	if err := json.Unmarshal([]byte(params), &p); err != nil {
		t.Fatal(err)
	}
	want := SessionStatusParams{State: StateWaiting, Message: "需要确认：执行 rm -rf dist", Agent: &StatusAgent{
		Kind: AgentClaude, SessionID: "8f3c2a", TranscriptPath: "/home/u/.claude/projects/-home-u-proj/8f3c2a.jsonl", CWD: "/home/u/proj"}}
	if p.State != want.State || p.Message != want.Message || *p.Agent != *want.Agent {
		t.Fatalf("decoded %+v", p)
	}
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(SessionStatusParams{State: StateIdle})
	if err != nil || string(b) != `{"state":"idle"}` {
		t.Errorf("minimal params %s %v", b, err)
	}
	// The turnEnd example of protocol §5.5.
	var turn SessionStatusParams
	if err := json.Unmarshal([]byte(`{"state": "idle", "turnEnd": true}`), &turn); err != nil || turn != (SessionStatusParams{State: StateIdle, TurnEnd: true}) || turn.Validate() != nil {
		t.Errorf("turnEnd example decoded %+v, %v", turn, err)
	}
	if b, err := json.Marshal(turn); err != nil || string(b) != `{"state":"idle","turnEnd":true}` {
		t.Errorf("turnEnd params %s %v", b, err)
	}
}

func TestSessionStatusValidate(t *testing.T) {
	ok := []SessionStatusParams{
		{State: StateRunning},
		{State: StateEnded, Agent: &StatusAgent{Kind: AgentCodex, SessionID: "not an id; rm"}},
		{State: StateError, Message: strings.Repeat("长", MaxStatusMessageLen)},
		{State: StateIdle, TurnEnd: true, Agent: &StatusAgent{Kind: AgentClaude}},
	}
	for _, p := range ok {
		if err := p.Validate(); err != nil {
			t.Errorf("%+v: %v", p, err)
		}
	}
	bad := []SessionStatusParams{
		{},
		{State: "busy"},
		{State: StateIdle, Message: strings.Repeat("x", MaxStatusMessageLen+1)},
		{State: StateIdle, Agent: &StatusAgent{Kind: "cursor"}},
		{State: StateIdle, Agent: &StatusAgent{Kind: AgentClaude, CWD: "relative"}},
		{State: StateIdle, Agent: &StatusAgent{Kind: AgentClaude, TranscriptPath: "/a\nb"}},
		{State: StateIdle, Agent: &StatusAgent{Kind: AgentClaude, SessionID: "a\u202eb"}},
		{State: StateRunning, TurnEnd: true},
		{State: StateWaiting, TurnEnd: true},
		{State: StateEnded, TurnEnd: true},
	}
	for _, p := range bad {
		if err := p.Validate(); err == nil || err.Code != CodeInvalidParams {
			t.Errorf("%+v: got %v, want invalid_params", p, err)
		}
	}
}
