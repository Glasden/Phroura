package proto

import (
	"reflect"
	"strconv"
	"strings"
	"testing"
)

func TestChatAgentsValid(t *testing.T) {
	good := func() ChatAgents {
		return ChatAgents{
			Subagents: []ChatSubagent{{ID: "a88e9e908d2e49469", ToolID: "toolu_04", Parent: "a0d2e7c27f780bee3", Type: "Explore", Label: "看一下", Model: "haiku", State: ChatAgentRunning}},
			Workflows: []ChatWorkflow{{Run: "wf_912a8f4d-604", Name: "review", State: ChatAgentDone, Phases: []string{"One", "Two"},
				Agents: []ChatWorkflowAgent{{ID: "a373c7db0ab1faf60", Label: "one:a", Phase: "One", Model: "sonnet", State: ChatAgentFailed}}, Tokens: 1, ToolCalls: 2, DurationMs: 3}},
		}
	}
	if !good().Valid() || !(ChatAgents{}).Valid() || !(ChatAgents{}).Empty() || good().Empty() {
		t.Fatal("valid values refused")
	}
	for name, change := range map[string]func(*ChatAgents){
		"subagent id":      func(a *ChatAgents) { a.Subagents[0].ID = "a/b" },
		"subagent no id":   func(a *ChatAgents) { a.Subagents[0].ID = "" },
		"subagent state":   func(a *ChatAgents) { a.Subagents[0].State = "completed" },
		"subagent parent":  func(a *ChatAgents) { a.Subagents[0].Parent = "../x" },
		"subagent label":   func(a *ChatAgents) { a.Subagents[0].Label = strings.Repeat("x", MaxChatAgentLabelBytes+1) },
		"subagent control": func(a *ChatAgents) { a.Subagents[0].Type = "a\x1b[31m" },
		"subagent utf8":    func(a *ChatAgents) { a.Subagents[0].Model = "\xff" },
		"subagent tool":    func(a *ChatAgents) { a.Subagents[0].ToolID = strings.Repeat("x", MaxChatToolBytes+1) },
		"too many": func(a *ChatAgents) {
			a.Subagents = make([]ChatSubagent, MaxChatSubagents+1)
			for i := range a.Subagents {
				a.Subagents[i] = ChatSubagent{ID: "a" + strconv.Itoa(i), State: ChatAgentDone}
			}
		},
		"workflow run":    func(a *ChatAgents) { a.Workflows[0].Run = "" },
		"workflow state":  func(a *ChatAgents) { a.Workflows[0].State = "" },
		"workflow tokens": func(a *ChatAgents) { a.Workflows[0].Tokens = -1 },
		"workflow error":  func(a *ChatAgents) { a.Workflows[0].Error = "a\nb" },
		"empty phase":     func(a *ChatAgents) { a.Workflows[0].Phases = []string{"One", ""} },
		"unknown phase":   func(a *ChatAgents) { a.Workflows[0].Agents[0].Phase = "Three" },
		"agent id":        func(a *ChatAgents) { a.Workflows[0].Agents[0].ID = "" },
		"agent state":     func(a *ChatAgents) { a.Workflows[0].Agents[0].State = "progress" },
	} {
		a := good()
		change(&a)
		if a.Valid() {
			t.Errorf("%s: accepted", name)
		}
		if n := a.Normalized(); !n.Valid() {
			t.Errorf("%s: normalized value is not valid: %+v", name, n)
		}
	}
	rows := func(a *ChatAgents) *ChatRowsParams {
		return &ChatRowsParams{SubscriptionID: "cs_1", Start: 5, End: 5, Rows: []ChatRow{}, Agents: a}
	}
	a := good()
	if p := rows(&a); p.Validate() != nil {
		t.Fatal("an event with only agents refused")
	}
	bad := good()
	bad.Subagents[0].State = ""
	if p := rows(&bad); p.Validate() == nil {
		t.Fatal("invalid agents accepted")
	}
	if p := rows(&a); true {
		p.Ended = true
		if p.Validate() == nil {
			t.Fatal("agents accepted on the end of a subscription")
		}
	}
	if p := (&ChatRowsParams{SubscriptionID: "cs_1", Reset: true, Rows: []ChatRow{}, Agents: &a}); p.Validate() == nil {
		t.Fatal("agents accepted before the record is there")
	}
}

func TestChatAgentsNormalized(t *testing.T) {
	long := strings.Repeat("长", MaxChatAgentLabelBytes)
	in := ChatAgents{
		Subagents: []ChatSubagent{
			{ID: "", State: ChatAgentDone},
			{ID: "a1", State: "what"},
			{ID: "a2", State: ChatAgentDone, Parent: "not an id", ToolID: "t\x00", Type: "ok", Label: long, Model: "\xff"},
		},
		Workflows: []ChatWorkflow{
			{Run: "wf_1", State: "killed"},
			{Run: "wf_2", State: ChatAgentStopped, Name: "n", Error: "line\ntwo", Tokens: -5, DurationMs: -1,
				Phases: []string{"One", "", "One", "Two"},
				Agents: []ChatWorkflowAgent{{ID: "a3", State: ChatAgentDone, Phase: "Two"}, {ID: "a4", State: ChatAgentRunning, Phase: "Gone"}, {ID: "a 5", State: ChatAgentDone}}},
		},
	}
	got := in.Normalized()
	label := long[:MaxChatAgentLabelBytes-MaxChatAgentLabelBytes%len("长")]
	want := ChatAgents{
		Subagents: []ChatSubagent{{ID: "a2", State: ChatAgentDone, Type: "ok", Label: label}},
		Workflows: []ChatWorkflow{{Run: "wf_2", State: ChatAgentStopped, Name: "n", Phases: []string{"One", "Two"},
			Agents: []ChatWorkflowAgent{{ID: "a3", State: ChatAgentDone, Phase: "Two"}, {ID: "a4", State: ChatAgentRunning}}}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %+v\nwant %+v", got, want)
	}
	if !got.Valid() {
		t.Fatal("normalized value is not valid")
	}

	var many ChatAgents
	for i := range MaxChatSubagents + 3 {
		many.Subagents = append(many.Subagents, ChatSubagent{ID: "a" + strconv.Itoa(i), State: ChatAgentDone})
	}
	for i := range MaxChatWorkflows + 2 {
		w := ChatWorkflow{Run: "wf_" + strconv.Itoa(i), State: ChatAgentRunning}
		for j := range MaxChatWorkflowAgents + 1 {
			w.Agents = append(w.Agents, ChatWorkflowAgent{ID: "a" + strconv.Itoa(j), State: ChatAgentRunning})
		}
		many.Workflows = append(many.Workflows, w)
	}
	kept := many.Normalized()
	if len(kept.Subagents) != MaxChatSubagents || kept.Subagents[0].ID != "a3" || len(kept.Workflows) != MaxChatWorkflows || kept.Workflows[0].Run != "wf_2" ||
		len(kept.Workflows[0].Agents) != MaxChatWorkflowAgents || kept.Workflows[0].Agents[0].ID != "a1" || !kept.Valid() {
		t.Fatalf("the oldest did not go: %d subagents from %s, %d workflows from %s", len(kept.Subagents), kept.Subagents[0].ID, len(kept.Workflows), kept.Workflows[0].Run)
	}
}
