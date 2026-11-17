package proto

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
)

// Every concrete JSON example in protocol.md §6.25, including envelopes.
func TestSubagentsVectors(t *testing.T) {
	vectors := []struct {
		raw   string
		value any
	}{
		{`{"subscriptionId": "sa_1", "agent": "claude", "path": "/home/u/.claude/projects/-home-u-proj/8f3c2a.jsonl"}`, &SubagentsSubscribeParams{}},
		{`{"jsonrpc":"2.0","method":"subagents.changed","params":{"subscriptionId": "sa_1", "agents": {"subagents": [{"id": "a0d2e7c27f780bee3", "toolId": "toolu_05", "type": "Explore", "label": "Find the callers", "model": "haiku", "state": "done", "startedAt": "2026-11-17T05:58:02Z", "endedAt": "2026-11-17T06:01:10Z"}, {"id": "a88e9e908d2e49469", "toolId": "toolu_07", "type": "general-purpose", "label": "Survey the store module", "state": "running", "startedAt": "2026-11-17T06:03:15Z"}]}, "delegations": {"rounds": [{"id": "sp_3f9a1c0d2b4e6f70", "name": "chat-ready", "round": 1, "kind": "codex", "preset": "impl", "mode": "tui", "session": "ph-telescopefish-3", "verdict": "working", "startedAt": "2026-11-17T06:00:41Z", "seconds": 252}]}}}`, &subagentsChangedVector{}},
		{`{"jsonrpc":"2.0","method":"subagents.changed","params":{"subscriptionId": "sa_2"}}`, &subagentsChangedVector{}},
		{`{"subscriptionId": "sa_1"}`, &SubagentsUnsubscribeParams{}},
	}
	doc, err := os.ReadFile("../../docs/protocol.md")
	if err != nil {
		t.Fatal(err)
	}
	section := strings.Split(strings.Split(string(doc), "### 6.25 ")[1], "### 6.26 ")[0]
	compact := func(s string) string { return strings.Join(strings.Fields(s), "") }
	for _, tc := range vectors {
		if err := json.Unmarshal([]byte(tc.raw), tc.value); err != nil {
			t.Fatal(err)
		}
		if p, ok := tc.value.(interface{ Validate() *Error }); ok {
			if e := p.Validate(); e != nil {
				t.Fatalf("%s: %v", tc.raw, e)
			}
		}
		out, err := json.Marshal(tc.value)
		if err != nil {
			t.Fatal(err)
		}
		var before, after any
		json.Unmarshal([]byte(tc.raw), &before)
		json.Unmarshal(out, &after)
		if !reflect.DeepEqual(before, after) {
			t.Fatalf("roundtrip: %s != %s", out, tc.raw)
		}
		if !strings.Contains(compact(section), compact(tc.raw)) {
			t.Fatalf("example no longer in §6.25: %s", tc.raw)
		}
	}
}

func mustTime(t *testing.T, s string) time.Time {
	t.Helper()
	v, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

type subagentsChangedVector struct {
	JSONRPC string                 `json:"jsonrpc"`
	Method  string                 `json:"method"`
	Params  SubagentsChangedParams `json:"params"`
}

func (v *subagentsChangedVector) Validate() *Error {
	if v.Method != NotifySubagentsChanged {
		return Errorf(CodeInvalidParams, "method")
	}
	return v.Params.Validate()
}

func TestSubagentsParams(t *testing.T) {
	good := SubagentsSubscribeParams{SubscriptionID: "sa_1", Agent: AgentClaude, Path: "/home/u/.claude/projects/-p/x.jsonl"}
	if e := good.Validate(); e != nil {
		t.Fatal(e)
	}
	for name, change := range map[string]func(*SubagentsSubscribeParams){
		"chat id":  func(p *SubagentsSubscribeParams) { p.SubscriptionID = "cs_1" },
		"no id":    func(p *SubagentsSubscribeParams) { p.SubscriptionID = "sa_" },
		"long id":  func(p *SubagentsSubscribeParams) { p.SubscriptionID = "sa_" + strings.Repeat("x", 65) },
		"agent":    func(p *SubagentsSubscribeParams) { p.Agent = "Nope!" },
		"relative": func(p *SubagentsSubscribeParams) { p.Path = "x.jsonl" },
		"unclean":  func(p *SubagentsSubscribeParams) { p.Path = "/home/u/../x.jsonl" },
		"no path":  func(p *SubagentsSubscribeParams) { p.Path = "" },
	} {
		p := good
		change(&p)
		if p.Validate() == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if (&SubagentsUnsubscribeParams{SubscriptionID: "cs_1"}).Validate() == nil {
		t.Error("a chat subscription's ID accepted for subagents.unsubscribe")
	}
	bad := ChatAgents{Subagents: []ChatSubagent{{ID: "a1", State: ""}}}
	if (&SubagentsChangedParams{SubscriptionID: "sa_1", Agents: &bad}).Validate() == nil {
		t.Error("invalid agents accepted")
	}
	if (&SubagentsChangedParams{SubscriptionID: "sa_1"}).Validate() != nil {
		t.Error("an event with nothing refused")
	}
}

func TestChatAgentTimes(t *testing.T) {
	ok := []ChatSubagent{
		{ID: "a1", State: ChatAgentRunning, StartedAt: "2026-11-17T05:58:02Z"},
		{ID: "a1", State: ChatAgentDone, StartedAt: "2026-11-17T05:58:02Z", EndedAt: "2026-11-17T05:58:02Z"},
		{ID: "a1", State: ChatAgentStopped, EndedAt: "2026-11-17T06:00:00Z"},
		{ID: "a1", State: ChatAgentFailed},
	}
	for _, s := range ok {
		if a := (ChatAgents{Subagents: []ChatSubagent{s}}); !a.Valid() {
			t.Errorf("refused %+v", s)
		}
	}
	bad := map[string]ChatSubagent{
		"fraction":           {ID: "a1", State: ChatAgentRunning, StartedAt: "2026-11-17T05:58:02.5Z"},
		"offset":             {ID: "a1", State: ChatAgentRunning, StartedAt: "2026-11-17T13:58:02+08:00"},
		"not a time":         {ID: "a1", State: ChatAgentRunning, StartedAt: "yesterday"},
		"end of running":     {ID: "a1", State: ChatAgentRunning, EndedAt: "2026-11-17T05:58:02Z"},
		"end of interrupted": {ID: "a1", State: ChatAgentInterrupted, EndedAt: "2026-11-17T05:58:02Z"},
		"end before start":   {ID: "a1", State: ChatAgentDone, StartedAt: "2026-11-17T05:58:02Z", EndedAt: "2026-11-17T05:58:01Z"},
	}
	for name, s := range bad {
		a := ChatAgents{Subagents: []ChatSubagent{s}, Workflows: []ChatWorkflow{{Run: "wf_1", State: s.State, StartedAt: s.StartedAt, EndedAt: s.EndedAt}}}
		if a.Valid() {
			t.Errorf("%s: accepted", name)
		}
		n := a.Normalized()
		if !n.Valid() || len(n.Subagents) != 1 || len(n.Workflows) != 1 {
			t.Errorf("%s: normalized to %+v", name, n)
		}
		if name == "end before start" && (n.Subagents[0].StartedAt != s.StartedAt || n.Subagents[0].EndedAt != "") {
			t.Errorf("%s: kept %+v", name, n.Subagents[0])
		}
	}
	if got, ok := ParseChatAgentTime(ChatAgentTime(mustTime(t, "2026-11-17T13:58:02.75+08:00"))); !ok || ChatAgentTime(got) != "2026-11-17T05:58:02Z" {
		t.Errorf("written as %v", got)
	}
}
