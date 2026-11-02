package proto

import (
	"encoding/json"
	"testing"
)

// TestPiHookEventVector decodes the envelope in protocol appendix B, without comments.
func TestPiHookEventVector(t *testing.T) {
	const envelope = `{
  "event": "agent_settled",
  "mode": "tui",
  "sessionId": "01a19c9d-1766-75ab-a86b-f21ddd0dc837",
  "sessionFile": "/home/u/.pi/agent/sessions/--home-u-proj--/2026-11-02T14-15-03-270Z_01a19c9d-1766-75ab-a86b-f21ddd0dc837.jsonl",
  "cwd": "/home/u/proj",
  "reason": "quit",
  "idle": true
}`
	var event PiHookEvent
	if err := json.Unmarshal([]byte(envelope), &event); err != nil {
		t.Fatal(err)
	}
	if event.Event != "agent_settled" || event.Mode != "tui" || event.SessionID != "01a19c9d-1766-75ab-a86b-f21ddd0dc837" ||
		event.SessionFile != "/home/u/.pi/agent/sessions/--home-u-proj--/2026-11-02T14-15-03-270Z_01a19c9d-1766-75ab-a86b-f21ddd0dc837.jsonl" ||
		event.CWD != "/home/u/proj" || event.Reason != "quit" || event.Idle == nil || !*event.Idle {
		t.Fatalf("decoded %+v", event)
	}
	const minimal = `{"event":"agent_start","mode":"tui"}`
	var small PiHookEvent
	if err := json.Unmarshal([]byte(minimal), &small); err != nil || small != (PiHookEvent{Event: "agent_start", Mode: "tui"}) {
		t.Fatalf("minimal envelope %+v: %v", small, err)
	}
	if b, err := json.Marshal(small); err != nil || string(b) != minimal {
		t.Fatalf("minimal encoding %s: %v", b, err)
	}
	const notIdle = `{"event":"ui_prompt_end","mode":"tui","idle":false}`
	if err := json.Unmarshal([]byte(notIdle), &small); err != nil || small.Idle == nil || *small.Idle {
		t.Fatalf("explicit false %+v: %v", small, err)
	}
	if b, err := json.Marshal(small); err != nil || string(b) != notIdle {
		t.Fatalf("false idle encoding %s: %v", b, err)
	}
}
