package proto

import (
	"encoding/json"
	"os"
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
	// The agent.model example of protocol §5.5.
	var started SessionStatusParams
	if err := json.Unmarshal([]byte(`{"state": "idle", "agent": {"kind": "claude", "sessionId": "8f3c2a", "transcriptPath": "/home/u/.claude/projects/-home-u-proj/8f3c2a.jsonl", "model": "claude-opus-5-5"}}`), &started); err != nil ||
		started.Agent == nil || *started.Agent != (StatusAgent{Kind: AgentClaude, SessionID: "8f3c2a", TranscriptPath: "/home/u/.claude/projects/-home-u-proj/8f3c2a.jsonl", Model: "claude-opus-5-5"}) || started.Validate() != nil {
		t.Errorf("agent.model example decoded %+v, %v", started.Agent, err)
	}
	// The turnEnd example of protocol §5.5.
	var turn SessionStatusParams
	if err := json.Unmarshal([]byte(`{"state": "idle", "turnEnd": true}`), &turn); err != nil || turn != (SessionStatusParams{State: StateIdle, TurnEnd: true}) || turn.Validate() != nil {
		t.Errorf("turnEnd example decoded %+v, %v", turn, err)
	}
	if b, err := json.Marshal(turn); err != nil || string(b) != `{"state":"idle","turnEnd":true}` {
		t.Errorf("turnEnd params %s %v", b, err)
	}
	// The background example of protocol §5.5.
	const background = `{"state": "idle", "turnEnd": true, "background": {"subagents": 2, "workflows": 1}}`
	if doc, err := os.ReadFile("../../docs/protocol.md"); err != nil || !strings.Contains(string(doc), "`"+background+"`") {
		t.Errorf("protocol.md no longer shows the background example (%v)", err)
	}
	var behind SessionStatusParams
	if err := json.Unmarshal([]byte(background), &behind); err != nil || behind.Background == nil ||
		*behind.Background != (StatusBackground{Subagents: 2, Workflows: 1}) || behind.Background.Total() != 3 || behind.Validate() != nil {
		t.Errorf("background example decoded %+v, %v", behind.Background, err)
	}
	if b, err := json.Marshal(behind); err != nil || string(b) != `{"state":"idle","turnEnd":true,"background":{"subagents":2,"workflows":1}}` {
		t.Errorf("background params %s %v", b, err)
	}
	if (*StatusBackground)(nil).Total() != 0 {
		t.Error("no background counts something")
	}
	// The end example of protocol §5.5.
	const end = `{"state": "idle", "turnEnd": true, "end": "interrupted"}`
	if doc, err := os.ReadFile("../../docs/protocol.md"); err != nil || !strings.Contains(string(doc), "`"+end+"`") {
		t.Errorf("protocol.md no longer shows the end example (%v)", err)
	}
	var cancelled SessionStatusParams
	if err := json.Unmarshal([]byte(end), &cancelled); err != nil || cancelled != (SessionStatusParams{State: StateIdle, TurnEnd: true, End: StatusEndInterrupted}) || cancelled.Validate() != nil {
		t.Errorf("end example decoded %+v, %v", cancelled, err)
	}
	if b, err := json.Marshal(cancelled); err != nil || string(b) != `{"state":"idle","turnEnd":true,"end":"interrupted"}` {
		t.Errorf("end params %s %v", b, err)
	}
}

func TestSessionStatusValidate(t *testing.T) {
	ok := []SessionStatusParams{
		{State: StateRunning},
		{State: StateEnded, Agent: &StatusAgent{Kind: AgentCodex, SessionID: "not an id; rm"}},
		{State: StateError, Message: strings.Repeat("长", MaxStatusMessageLen)},
		{State: StateIdle, TurnEnd: true, Agent: &StatusAgent{Kind: AgentClaude}},
		{State: StateIdle, Agent: &StatusAgent{Kind: AgentClaude, Model: strings.Repeat("m", MaxChatModelIDBytes)}},
		{State: StateIdle, TurnEnd: true, Background: &StatusBackground{}},
		{State: StateIdle, TurnEnd: true, Background: &StatusBackground{Subagents: MaxStatusBackground, Workflows: MaxStatusBackground, Other: MaxStatusBackground}},
		{State: StateIdle, TurnEnd: true, End: StatusEndInterrupted, Background: &StatusBackground{Other: 1}},
		{State: StateIdle, TurnEnd: true, End: StatusEndError},
		{State: StateIdle, TurnEnd: true, End: StatusEndParked, Background: &StatusBackground{Other: 1}},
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
		{State: StateIdle, Agent: &StatusAgent{Kind: AgentClaude, Model: strings.Repeat("m", MaxChatModelIDBytes+1)}},
		{State: StateIdle, Agent: &StatusAgent{Kind: AgentClaude, Model: "opus\x1b[2J"}},
		{State: StateIdle, Agent: &StatusAgent{Kind: AgentClaude, Model: "opus\u202e"}},
		{State: StateRunning, TurnEnd: true},
		{State: StateWaiting, TurnEnd: true},
		{State: StateEnded, TurnEnd: true},
		{State: StateIdle, Background: &StatusBackground{Subagents: 1}},
		{State: StateRunning, Background: &StatusBackground{Subagents: 1}},
		{State: StateIdle, TurnEnd: true, Background: &StatusBackground{Subagents: -1}},
		{State: StateIdle, TurnEnd: true, Background: &StatusBackground{Workflows: MaxStatusBackground + 1}},
		{State: StateIdle, TurnEnd: true, Background: &StatusBackground{Other: MaxStatusBackground + 1}},
		{State: StateIdle, End: StatusEndInterrupted},
		{State: StateRunning, End: StatusEndError},
		{State: StateIdle, End: StatusEndParked},
		{State: StateIdle, TurnEnd: true, End: "done"},
	}
	for _, p := range bad {
		if err := p.Validate(); err == nil || err.Code != CodeInvalidParams {
			t.Errorf("%+v: got %v, want invalid_params", p, err)
		}
	}
}

// TestAgentModelVector decodes agent.model's params as protocol §5.5 shows them.
func TestAgentModelVector(t *testing.T) {
	doc, err := os.ReadFile("../../docs/protocol.md")
	if err != nil {
		t.Fatal(err)
	}
	_, section, ok := strings.Cut(string(doc), "#### `agent.model`")
	if !ok {
		t.Fatal("missing agent.model section")
	}
	_, params, ok := strings.Cut(section, "// params\n")
	if !ok {
		t.Fatal("missing params example")
	}
	params, _, ok = strings.Cut(params, "// result")
	if !ok {
		t.Fatal("missing result example")
	}

	var p AgentModelParams
	if err := json.Unmarshal([]byte(params), &p); err != nil {
		t.Fatal(err)
	}
	want := AgentModelParams{
		Agent: ModelAgent{Kind: AgentClaude, SessionID: "8f3c2a", TranscriptPath: "/home/u/.claude/projects/-home-u-proj/8f3c2a.jsonl"},
		Model: ChatModel{ID: "claude-opus-5-5", Name: "Opus 5.5", Effort: ChatEffortHigh, Window: 1000000, Speed: ChatSpeedStandard},
	}
	if p != want {
		t.Fatalf("decoded %+v", p)
	}
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestAgentModelValidate(t *testing.T) {
	const record = "/home/u/.claude/projects/-home-u-proj/8f3c2a.jsonl"
	on := true
	ok := []AgentModelParams{
		{Agent: ModelAgent{Kind: AgentClaude, TranscriptPath: record}, Model: ChatModel{Effort: ChatEffortMax}},
		{Agent: ModelAgent{Kind: AgentCodex, SessionID: "x", TranscriptPath: "/r.jsonl"}, Model: ChatModel{ID: "gpt-6-astra"}},
		{Agent: ModelAgent{Kind: AgentClaude, TranscriptPath: record}, Model: ChatModel{Speed: ChatSpeedFast}},
		{Agent: ModelAgent{Kind: AgentCodex, TranscriptPath: record}, Model: ChatModel{Speed: ChatSpeedUltrafast}},
	}
	for _, p := range ok {
		if err := p.Validate(); err != nil {
			t.Errorf("%+v: %v", p, err)
		}
	}
	bad := []AgentModelParams{
		{Agent: ModelAgent{Kind: AgentClaude, TranscriptPath: record}},
		{Agent: ModelAgent{Kind: AgentOther, TranscriptPath: record}, Model: ChatModel{ID: "m"}},
		{Agent: ModelAgent{Kind: AgentClaude}, Model: ChatModel{ID: "m"}},
		{Agent: ModelAgent{Kind: AgentClaude, TranscriptPath: "relative.jsonl"}, Model: ChatModel{ID: "m"}},
		{Agent: ModelAgent{Kind: AgentClaude, TranscriptPath: record, SessionID: "a\nb"}, Model: ChatModel{ID: "m"}},
		{Agent: ModelAgent{Kind: AgentClaude, TranscriptPath: record}, Model: ChatModel{Effort: "turbo"}},
		// Codex's levels are not Claude's, nor the other way (§6.13).
		{Agent: ModelAgent{Kind: AgentClaude, TranscriptPath: record}, Model: ChatModel{Effort: ChatEffortPersistent}},
		{Agent: ModelAgent{Kind: AgentCodex, TranscriptPath: record}, Model: ChatModel{Effort: ChatEffortAuto}},
		{Agent: ModelAgent{Kind: AgentClaude, TranscriptPath: record}, Model: ChatModel{ID: "m", Speed: ChatSpeedPriority}},
		{Agent: ModelAgent{Kind: AgentCodex, TranscriptPath: record}, Model: ChatModel{ID: "m", Speed: ChatSpeedFast}},
		{Agent: ModelAgent{Kind: AgentPi, TranscriptPath: record}, Model: ChatModel{ID: "m", Speed: ChatSpeedStandard}},
		{Agent: ModelAgent{Kind: AgentClaude, TranscriptPath: record}, Model: ChatModel{ID: "m", Ultracode: &on}},
		{Agent: ModelAgent{Kind: AgentClaude, TranscriptPath: record}, Model: ChatModel{Name: "a\x1bb"}},
	}
	for _, p := range bad {
		if err := p.Validate(); err == nil || err.Code != CodeInvalidParams {
			t.Errorf("%+v: got %v, want invalid_params", p, err)
		}
	}
}
