package view

import (
	"os"
	"testing"

	"phroura/internal/proto"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/uitest"
)

// agyCatalog is an agy catalog with its Orchestrator and the candidates of its roles.
func agyCatalog(p *ChatPane) {
	neon := proto.ChatModelOption{ID: "gemini-4-neon", Name: "Gemini 4 Neon", Efforts: []string{"low", "medium", "high", "xhigh"}}
	carbon := proto.ChatModelOption{ID: "gemini-4-carbon", Name: "Gemini 4 Carbon", Efforts: []string{"low", "medium", "high", "xhigh"}}
	opus := proto.ChatModelOption{ID: "claude-opus-5-5", Name: "Claude Opus 5.5", Efforts: []string{"low", "medium", "high"}}
	hydrogen := proto.ChatModelOption{ID: "gemini-4-hydrogen", Name: "Gemini 4 Hydrogen", Efforts: []string{"low", "medium", "high", "xhigh"}}
	sonnet := proto.ChatModelOption{ID: "claude-sonnet-5-5", Name: "Claude Sonnet 5.5", Efforts: []string{"low", "medium", "high"}}
	orch := proto.ChatModelOption{ID: proto.ChatModelOrchestrator, Name: "Orchestrator", Efforts: []string{}}
	oss := proto.ChatModelOption{ID: "gpt-oss-120b", Name: "GPT-OSS 120B", Efforts: []string{}}
	p.ModelOptions = []proto.ChatModelOption{neon, carbon, hydrogen, orch, opus, sonnet, oss}
	p.ModelRoles = &proto.ChatModelRoleOptions{Planners: []proto.ChatModelOption{neon, carbon, opus}, Executors: []proto.ChatModelOption{hydrogen, sonnet}}
}

// TestAgyOrchestratorPicker: agy's Orchestrator shows by its Planner on the button;
// the picker shows its two roles in place of the levels, and Apply sends both at once
// (ADR-0090), as a slider each on the card, both going as it closes (ADR-0113). A
// plain model goes with the model's own level.
func TestAgyOrchestratorPicker(t *testing.T) {
	tx := locales.In("en")
	tt, m, actions := chatRun(t, func(m *Model) {
		chatIdle(m)
		p := m.Chats[m.Shown]
		p.Agent, p.Mode, p.Draft = proto.AgentAgy, "plan", ""
		p.AgentModel = ChatModelState{ID: proto.ChatModelOrchestrator, Name: "Orchestrator",
			Planner:  proto.ChatModelRole{ID: "gemini-4-carbon", Name: "Gemini 4 Carbon", Effort: "medium"},
			Executor: proto.ChatModelRole{ID: "claude-sonnet-5-5", Name: "Claude Sonnet 5.5", Effort: "high"}}
		agyCatalog(p)
	})
	if !tt.HasText("Orchestrator · Gemini 4 Carbon") || !tt.HasText(tx.ChatModePlan()) {
		t.Fatalf("button or mode missing in %q", tt.Texts())
	}
	if got := chatPlaceholder(tx, m, m.Chats[m.Shown], m.Shown); got != tx.ChatComposerPlaceholderPlan(AgentInfoOf(proto.AgentAgy).Name) {
		t.Fatalf("placeholder %q", got)
	}
	chatPickerOpen(t, tt)
	if os.Getenv("PHROURA_SHOTS") != "" {
		for _, locale := range []string{"zh-Hans", "en"} {
			tt.SetLocale(locale)
			tt.Frame()
			uitest.Save(t, tt, "agy-orchestrator-picker-"+locale)
		}
	}
	for _, s := range []string{tx.ChatModelPlanner(), tx.ChatModelExecutor(), "Gemini 4 Carbon", "Claude Sonnet 5.5", tx.ChatModelOrchestratorNote()} {
		if !tt.HasText(s) {
			t.Fatalf("%q missing in %q", s, tt.Texts())
		}
	}
	// Unchanged roles have nothing to send.
	chatPickerClose(t, tt)
	if got := chatActed(actions, DoChatModelChoose); len(got) != 0 {
		t.Fatalf("sent unchanged roles: %+v", got)
	}
	// A role's model from its list keeps its level where it has it.
	chatPickerOpen(t, tt)
	if err := tt.Click(tx.ChatModelPlanner() + " · Gemini 4 Carbon"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText(tx.ChatModelPlannerList()) || tt.HasText("Claude Sonnet 5.5") {
		t.Fatalf("planner's list %q", tt.Texts())
	}
	if err := tt.Click("Claude Opus 5.5"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	chatPickStop(t, tt, tx.ChatModelPlanner()+" · "+tx.ChatEffort(), 0, 3)
	if len(chatActed(actions, DoChatModelChoose)) != 0 || !tt.HasText(tx.ChatPickerOnClose()) {
		t.Fatalf("went before closing: %+v, %q", *actions, tt.Texts())
	}
	chatPickerClose(t, tt)
	got := chatActed(actions, DoChatModelChoose)
	want := [2]proto.ChatModelRole{{ID: "claude-opus-5-5", Effort: "low"}, {ID: "claude-sonnet-5-5", Effort: "high"}}
	if len(got) != 1 || got[0].ID != proto.ChatModelOrchestrator || got[0].Roles == nil || *got[0].Roles != want || m.Chats[m.Shown].ModelPickerOpen() {
		t.Fatalf("sent %+v", got)
	}
	// A plain model goes with no level: agy takes the model's own.
	chatPickerOpen(t, tt)
	chatPickModels(t, tt, "Orchestrator")
	if err := tt.Click("Gemini 4 Neon"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText(tx.ChatEffortAgentDefault()) || tt.HasText(tx.ChatModelPlanner()) {
		t.Fatalf("card %q", tt.Texts())
	}
	chatPickerClose(t, tt)
	got = chatActed(actions, DoChatModelChoose)
	if len(got) != 2 || got[1].ID != "gemini-4-neon" || got[1].Name != "" || got[1].Roles != nil {
		t.Fatalf("plain choice %+v", got)
	}
}

// TestAgyOrchestratorFromPlain: choosing the Orchestrator from a plain model opens its
// roles, from the first candidates at their top levels, and sends nothing till the
// picker closes.
func TestAgyOrchestratorFromPlain(t *testing.T) {
	tx := locales.In("en")
	tt, m, actions := chatRun(t, func(m *Model) {
		chatIdle(m)
		p := m.Chats[m.Shown]
		p.Agent, p.Mode = proto.AgentAgy, "auto"
		p.AgentModel = ChatModelState{ID: "gemini-4-neon", Name: "Gemini 4 Neon", Effort: "high"}
		agyCatalog(p)
	})
	if tt.HasText("auto") || tt.HasText(tx.ChatModePlan()) {
		t.Fatalf("auto mode named in %q", tt.Texts())
	}
	chatPickerOpen(t, tt)
	if tt.HasText(tx.ChatModelPlanner()) {
		t.Fatal("roles shown for a plain model")
	}
	chatPickModels(t, tt, "Gemini 4 Neon")
	if err := tt.Click("Orchestrator"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(chatActed(actions, DoChatModelChoose)) != 0 || !tt.HasText(tx.ChatModelPlanner()) {
		t.Fatalf("Orchestrator went at once or showed no roles: %q", tt.Texts())
	}
	chatPickerClose(t, tt)
	got := chatActed(actions, DoChatModelChoose)
	want := [2]proto.ChatModelRole{{ID: "gemini-4-neon", Effort: "xhigh"}, {ID: "gemini-4-hydrogen", Effort: "xhigh"}}
	if len(got) != 1 || got[0].Roles == nil || *got[0].Roles != want {
		t.Fatalf("sent %+v", got)
	}
	_ = m
}
