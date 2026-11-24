package proto

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
)

// Every concrete JSON example in protocol.md §6.38, and §6.13's swarm.
func TestSwarmVectors(t *testing.T) {
	doc, err := os.ReadFile("../../docs/protocol.md")
	if err != nil {
		t.Fatal(err)
	}
	board := strings.Split(strings.Split(string(doc), "### 6.38 ")[1], "## 7. ")[0]
	chat := strings.Split(strings.Split(string(doc), "### 6.13 ")[1], "### 6.14 ")[0]
	vectors := []struct {
		section, raw string
		value        any
	}{
		{board, `{"subscriptionId": "sw_1", "agent": "agy", "path": "/home/u/.gemini/antigravity-cli/brain/72cc4f01-c09a-4000-a02a-3f6e97ecec25/.system_generated/logs/transcript_full.jsonl"}`, &SwarmSubscribeParams{}},
		{board, "{\"jsonrpc\":\"2.0\",\"method\":\"swarm.posts\",\"params\":{\"subscriptionId\": \"sw_1\", \"reset\": true, \"more\": 0, \"posts\": [{\"seq\": 1, \"agent\": \"coordinator\", \"kind\": \"brief\", \"time\": \"2026-11-24T13:07:36Z\", \"text\": \"@adddoc You own docs/add.md. …\"}, {\"seq\": 4, \"agent\": \"muldoc\", \"time\": \"2026-11-24T13:08:25Z\", \"text\": \"@coordinator [done] Wrote `docs/mul.md` …\"}]}}", &swarmPostsVector{}},
		{board, `{"jsonrpc":"2.0","method":"swarm.posts","params":{"subscriptionId": "sw_1", "posts": [{"seq": 6, "agent": "coordinator", "time": "2026-11-24T13:09:42Z", "text": "[done] Both docs/add.md and docs/mul.md are written and verified."}]}}`, &swarmPostsVector{}},
		{board, `{"jsonrpc":"2.0","method":"swarm.posts","params":{"subscriptionId": "sw_2", "reset": true, "more": 0, "posts": []}}`, &swarmPostsVector{}},
		{board, `{"subscriptionId": "sw_1", "before": 401, "limit": 200}`, &SwarmHistoryParams{}},
		{board, `{"posts": [{"seq": 201, "agent": "adddoc", "time": "2026-11-24T14:01:02Z", "text": "…"}], "more": 0}`, &SwarmHistoryResult{}},
		{board, `{"subscriptionId": "sw_1"}`, &SwarmUnsubscribeParams{}},
		{chat, `{"jsonrpc":"2.0","method":"chat.rows","params":{"subscriptionId": "cs_1", "start": 50100, "end": 50100, "rows": [], "agents": {"swarms": [{"id": "72cc4f01-c09a-4000-a02a-3f6e97ecec25", "toolId": "s5", "title": "Document add.py and mul.py", "goal": "Write one-sentence descriptions for src/add.py and src/mul.py.", "state": "done", "posts": 6, "last": {"seq": 6, "agent": "coordinator", "time": "2026-11-24T13:09:42Z", "text": "[done] Both docs/add.md and docs/mul.md are written and verified."}, "members": [{"name": "adddoc", "id": "d767f10e-a7d0-4de3-88f5-0a691ba39082", "role": "worker", "model": "gemini-4-carbon-medium", "state": "stopped"}, {"name": "monitor", "id": "1f52a0e7-60d4-47c8-859a-cb52accd0906", "role": "worker", "model": "gemini-4-carbon-medium", "state": "idle"}], "startedAt": "2026-11-24T13:07:31Z", "endedAt": "2026-11-24T13:09:42Z"}]}}}`, &swarmAgentsVector{}},
	}
	compact := func(s string) string { return strings.Join(strings.Fields(s), "") }
	for _, tc := range vectors {
		if err := json.Unmarshal([]byte(tc.raw), tc.value); err != nil {
			t.Fatalf("%s: %v", tc.raw, err)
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
		if !strings.Contains(compact(tc.section), compact(tc.raw)) {
			t.Fatalf("example no longer in protocol.md: %s", tc.raw)
		}
	}
}

type swarmPostsVector struct {
	JSONRPC string           `json:"jsonrpc"`
	Method  string           `json:"method"`
	Params  SwarmPostsParams `json:"params"`
}

func (v *swarmPostsVector) Validate() *Error {
	if v.Method != NotifySwarmPosts {
		return Errorf(CodeInvalidParams, "method")
	}
	return v.Params.Validate()
}

type swarmAgentsVector struct {
	JSONRPC string `json:"jsonrpc"`
	Method  string `json:"method"`
	Params  struct {
		SubscriptionID string     `json:"subscriptionId"`
		Start          int64      `json:"start"`
		End            int64      `json:"end"`
		Rows           []ChatRow  `json:"rows"`
		Agents         ChatAgents `json:"agents"`
	} `json:"params"`
}

func (v *swarmAgentsVector) Validate() *Error {
	if !v.Params.Agents.Valid() || !reflect.DeepEqual(v.Params.Agents.Normalized(), v.Params.Agents) {
		return Errorf(CodeInvalidParams, "agents")
	}
	return nil
}

func TestSwarmParamsValidate(t *testing.T) {
	more := 0
	bad := []interface{ Validate() *Error }{
		&SwarmSubscribeParams{SubscriptionID: "sa_1", Agent: AgentAgy, Path: "/a/b.jsonl"},
		&SwarmSubscribeParams{SubscriptionID: "sw_1", Agent: AgentAgy, Path: "a/b.jsonl"},
		&SwarmHistoryParams{SubscriptionID: "sw_1", Before: 0},
		&SwarmHistoryParams{SubscriptionID: "sw_1", Before: 5, Limit: MaxSwarmHistoryLimit + 1},
		&SwarmPostsParams{SubscriptionID: "sw_1", Posts: []SwarmPost{}},              // an append without posts
		&SwarmPostsParams{SubscriptionID: "sw_1", Reset: true, Posts: []SwarmPost{}}, // a reset without more
		&SwarmPostsParams{SubscriptionID: "sw_1", More: &more, Posts: []SwarmPost{{Seq: 1, Agent: "a", Text: "x"}}},
		&SwarmPostsParams{SubscriptionID: "sw_1", Reset: true, More: &more}, // posts must be there
		&SwarmPostsParams{SubscriptionID: "sw_1", Reset: true, More: &more, Posts: []SwarmPost{{Seq: 0, Agent: "a"}}},
		&SwarmPostsParams{SubscriptionID: "sw_1", Reset: true, More: &more, Posts: []SwarmPost{{Seq: 1, Agent: "a", Text: "\x1b[31m"}}},
		&SwarmPostsParams{SubscriptionID: "sw_1", Reset: true, More: &more, Posts: []SwarmPost{{Seq: 1, Agent: "a", Kind: "Brief"}}},
		&SwarmHistoryResult{More: 0},
	}
	for i, p := range bad {
		if p.Validate() == nil {
			t.Fatalf("%d: %+v passed", i, p)
		}
	}
	good := SwarmPostsParams{SubscriptionID: "sw_1", Posts: []SwarmPost{{Seq: 2, Agent: "w", Text: "line 1\n\tline 2"}}}
	if e := good.Validate(); e != nil {
		t.Fatal(e)
	}
}

func TestChatSwarmNormalized(t *testing.T) {
	in := ChatAgents{Swarms: []ChatSwarm{{
		ID: "c1", State: ChatAgentIdle, Title: "t\x01", Posts: -1, EndedAt: "2026-11-24T13:09:42Z",
		Last:    &SwarmPost{Seq: 3, Agent: "w", Time: "2026-11-24 13:09:42", Text: "first\nsecond", Kind: "brief"},
		Members: []ChatSwarmMember{{Name: "w", ID: "m1", State: ChatAgentIdle}, {Name: "", ID: "m2", State: ChatAgentRunning}, {Name: "x", ID: "bad id", State: ChatAgentRunning}, {Name: "y", ID: "m3", State: "parked"}},
	}, {ID: "c2", State: "parked"}}}
	got := in.Normalized()
	want := ChatAgents{Swarms: []ChatSwarm{{
		ID: "c1", State: ChatAgentIdle, Last: &SwarmPost{Seq: 3, Agent: "w", Text: "first"},
		Members: []ChatSwarmMember{{Name: "w", ID: "m1", State: ChatAgentIdle}},
	}}}
	if !reflect.DeepEqual(got, want) || !got.Valid() {
		t.Fatalf("got %+v", got)
	}
	if (ChatAgents{Subagents: []ChatSubagent{{ID: "a", State: ChatAgentIdle}}}).Valid() {
		t.Fatal("idle is a swarm's state only")
	}
	if !(ChatAgents{Swarms: []ChatSwarm{{ID: "c1", State: ChatAgentRunning}}}).Valid() || (ChatAgents{Swarms: make([]ChatSwarm, 2)}).Valid() {
		t.Fatal("swarm limits")
	}
}

func TestNormalizedBlocked(t *testing.T) {
	long := strings.Repeat("é", 200)
	in := []PaneBlocked{{Type: "self", Role: "Writer2", Tool: "Bash", Detail: long}, {Type: "", Tool: "Bash"}, {Type: "self", Tool: ""}, {Type: "x\x1b", Tool: "Bash"}}
	got := NormalizedBlocked(in)
	if len(got) != 1 || got[0].Type != "self" || len(got[0].Detail) > MaxPaneBlockedDetailBytes || !strings.HasPrefix(long, got[0].Detail) {
		t.Fatalf("got %+v", got)
	}
	many := make([]PaneBlocked, 40)
	for i := range many {
		many[i] = PaneBlocked{Type: "self", Tool: "Bash"}
	}
	if len(NormalizedBlocked(many)) != MaxPaneBlocked {
		t.Fatal("limit")
	}
}
