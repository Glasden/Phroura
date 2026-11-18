package proto

import (
	"encoding/json"
	"testing"
)

func TestOpenCodeChatProtocol(t *testing.T) {
	var subscription ChatSubscribeParams
	if err := json.Unmarshal([]byte(`{"subscriptionId":"cs_1","agent":"opencode","session":"ph-demo-1","agentSessionId":"ses_7b1"}`), &subscription); err != nil || subscription.Validate() != nil {
		t.Fatalf("decode subscription: %+v, %v", subscription, err)
	}
	subscription.Path = "/var/log/another-agent.jsonl"
	if subscription.Validate() == nil {
		t.Fatal("an OpenCode subscription accepted a transcript path")
	}
	var rows ChatRowsParams
	if err := json.Unmarshal([]byte(`{"subscriptionId":"cs_1","file":"ses_7b1","replace":true,"state":"running","start":3,"end":4,"rows":[{"offset":3,"kind":"text","text":"正在检查代码。"}]}`), &rows); err != nil || rows.Validate() != nil {
		t.Fatalf("decode row update: %+v, %v", rows, err)
	}
	rows.Reset = true
	if rows.Validate() == nil {
		t.Fatal("a row update cannot both reset the page and replace a tail")
	}
	var send ChatSendParams
	if err := json.Unmarshal([]byte(`{"session":"ph-demo-1","agent":"opencode","agentSessionId":"ses_7b1","text":"请检查测试。"}`), &send); err != nil || send.Validate() != nil {
		t.Fatalf("decode send: %+v, %v", send, err)
	}
	send.AgentSessionID = "not-a-session"
	if send.Validate() == nil {
		t.Fatal("an OpenCode send accepted an invalid agent session ID")
	}
	var first ChatSendParams
	if err := json.Unmarshal([]byte(`{"session":"ph-demo-1","agent":"opencode","agentPid":48213,"text":"看看这个仓库的结构。"}`), &first); err != nil || first.Validate() != nil || first.AgentPID != 48213 {
		t.Fatalf("decode first message from the home screen: %+v, %v", first, err)
	}
	for name, change := range map[string]func(*ChatSendParams){
		"a transcript path":           func(p *ChatSendParams) { p.TranscriptPath = "/home/u/.claude/projects/p/s.jsonl" },
		"no TUI process":              func(p *ChatSendParams) { p.AgentPID = 0 },
		"a negative TUI process":      func(p *ChatSendParams) { p.AgentPID = -1 },
		"a process with a session ID": func(p *ChatSendParams) { p.AgentSessionID = "ses_7b1" },
		"a process for another agent": func(p *ChatSendParams) { p.Agent = AgentAgy },
	} {
		p := first
		change(&p)
		if p.Validate() == nil {
			t.Errorf("an OpenCode first send accepted %s", name)
		}
	}
	interrupt := ChatInterruptParams{Session: "ph-demo-1", Agent: AgentOpenCode}
	if interrupt.Validate() == nil {
		t.Fatal("an OpenCode interrupt accepted a missing agent session ID")
	}
}
