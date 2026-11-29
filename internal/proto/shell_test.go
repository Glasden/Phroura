package proto

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestShellProtocolVectors(t *testing.T) {
	type notification struct {
		Version string   `json:"jsonrpc"`
		Method  string   `json:"method"`
		Params  ShellJob `json:"params"`
	}
	values := []any{
		&ShellRunParams{}, &ShellRunResult{}, &ShellRunResult{},
		&ShellCancelParams{}, &ShellCancelResult{},
		&notification{}, &notification{}, &notification{},
		&notification{}, &notification{}, &notification{},
		&ShellCompleteParams{}, &ShellCompleteResult{},
		&ShellCompleteParams{}, &ShellCompleteResult{},
		&ShellForwardParams{}, &ShellForwardResult{}, &ShellForwardResult{},
	}
	vectors := chatSectionVectors(t, "### 6.41 ", "## 7. ")
	if len(vectors) != len(values) {
		t.Fatalf("§6.41 has %d vectors, want %d", len(vectors), len(values))
	}
	for i, raw := range vectors {
		checkChatVector(t, raw, values[i])
		if event, ok := values[i].(*notification); ok && (event.Version != "2.0" || event.Method != NotifyShellJob) {
			t.Errorf("vector %d: incorrect notification envelope", i)
		}
	}
	for _, method := range []string{MethodShellRun, MethodShellCancel, MethodShellComplete, MethodShellForward} {
		if !slices.Contains(ChannelBMethods, method) {
			t.Errorf("missing channel B method %q", method)
		}
	}
	if slices.Contains(ChannelBMethods, NotifyShellJob) {
		t.Errorf("notification %q listed as a request", NotifyShellJob)
	}
	checkChatVector(t, json.RawMessage(`{"reason":"noAgent"}`), &ShellCompleteResult{})
}

func TestShellParams(t *testing.T) {
	for _, agent := range Agents {
		run := ShellRunParams{Session: "ph-app-1", Agent: agent.Kind, Command: " \tprintf test\r\n\rcd /\t "}
		if err := run.Validate(); err != nil || run.Command != " \tprintf test\n\ncd /\t " {
			t.Errorf("%q: command = %q, error = %v", agent.Kind, run.Command, err)
		}
	}
	for _, command := range []string{"", " \t\r\n", "x\x00", "x\x1f", "x\x7f", "x\u009f", "x\xff", strings.Repeat("x", MaxShellCommandBytes+1)} {
		run := ShellRunParams{Session: "ph-app-1", Agent: AgentClaude, Command: command}
		if err := run.Validate(); err == nil || err.Code != CodeInvalidParams {
			t.Errorf("accepted invalid command of length %d", len(command))
		}
	}
	for _, job := range []string{"", "gj_1", "sj_", "sj_-1", "sj_23\n", "sj_１２"} {
		if (&ShellCancelParams{Job: job}).Validate() == nil || (&ShellForwardParams{Job: job}).Validate() == nil {
			t.Errorf("accepted invalid job %q", job)
		}
	}
	complete := ShellCompleteParams{Session: "ph-app-1", Agent: AgentClaude, Text: " \r\n\r"}
	if err := complete.Validate(); err != nil || complete.Text != " \n\n" || complete.EffectiveLimit() != DefaultShellLimit {
		t.Fatalf("completion = %+v, error = %v", complete, err)
	}
	for _, p := range []ShellCompleteParams{
		{Session: "ph-app-1", Agent: "unknown"},
		{Agent: AgentClaude}, {Session: "ph-app-1", Agent: AgentClaude, Limit: -1},
		{Session: "ph-app-1", Agent: AgentClaude, Limit: MaxShellLimit + 1},
		{Session: "ph-app-1", Agent: AgentClaude, Text: strings.Repeat("x", MaxShellTextBytes+1)},
	} {
		if p.Validate() == nil {
			t.Errorf("accepted invalid completion of length %d", len(p.Text))
		}
	}
}
