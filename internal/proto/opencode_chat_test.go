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
	send.AgentSessionID = ""
	if send.Validate() == nil {
		t.Fatal("an OpenCode send accepted a missing agent session ID")
	}
}
