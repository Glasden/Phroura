package app

import (
	"slices"
	"testing"
	"time"

	"phroura/internal/chana"
	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

// switchTimers are the ends of a switch's wait on their timers.
func (h *chatHarness) switchTimers() []*fakeTimer {
	var out []*fakeTimer
	for _, timer := range *h.timers {
		if !timer.stopped && timer.d == chatSwitchWait {
			out = append(out, timer)
		}
	}
	return out
}

func (f *chatServe) modelRequests() []proto.ChatModelParams {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.modelCalls)
}

// command has the picker of "one"'s Chat send a model command via serve.
func (h *chatHarness) command(t *testing.T, command string) {
	t.Helper()
	n := len(h.f.modelRequests())
	h.a.do(view.Action{Kind: view.DoChatCommand, Session: "one", Commands: &[]string{command}})
	until(t, h.p.drain, func() bool {
		return len(h.f.modelRequests()) > n && h.a.chats["one"].send.switching == command
	})
}

// subID is the subscription of "one"'s Chat.
func (h *chatHarness) subID() string { return h.f.subscribes()[len(h.f.subscribes())-1].SubscriptionID }

// commandRows are what Claude writes as a command of the picker completes: the user's
// line, and the command's output.
func commandRows(at int64, command, output string) []proto.ChatRow {
	return []proto.ChatRow{{Offset: at, Kind: proto.ChatKindUser, Text: command},
		{Offset: at + 50, Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeCommand, Text: output}}
}

// TestChatCommandWaitsForItsResult: the picker's command goes as a send does, leaving the
// box as the user wrote it, and sending waits, the screen read, till the record shows the
// command (ADR-0024).
func TestChatCommandWaitsForItsResult(t *testing.T) {
	h, pane, ct := chatSending(t)
	h.f.answerPrompt(chatPromptNone(30))
	pane.Draft = "half a thought"
	h.command(t, "/model opus")
	if got := h.f.modelRequests(); len(got) != 1 || got[0] != (proto.ChatModelParams{
		Session: "one", Agent: proto.AgentClaude, TranscriptPath: chatRecord, Model: "opus",
	}) || ct.input() != "" || len(h.f.readyChecks()) != 0 {
		t.Fatalf("model calls %+v, PTY %q", got, ct.input())
	}
	h.a.AfterFrame()
	if pane.Draft != "half a thought" || pane.Send != view.ChatSendSwitching {
		t.Fatalf("draft %q, send %v", pane.Draft, pane.Send)
	}
	until(t, h.p.drain, func() bool { return len(h.f.promptReads()) == 1 })

	// A send now could land in the agent's confirmation: it stays in the box.
	n := len(h.f.sendCalls())
	h.a.do(view.Action{Kind: view.DoChatSend, Session: "one", Name: "half a thought"})
	h.p.drain()
	if len(h.f.sendCalls()) != n {
		t.Fatal("a send went while the switch waited")
	}

	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: h.subID(), Start: 300, End: 500,
		Rows: commandRows(300, "/model opus", "Set model to Opus 5.5"), Model: &proto.ChatModel{Name: "Opus 5.5"}})
	until(t, h.p.drain, func() bool { return pane.AgentModel.Name == "Opus 5.5" })
	h.a.AfterFrame()
	if pane.Send != view.ChatSendReady || len(h.promptTimers()) != 0 || len(h.switchTimers()) != 0 {
		t.Fatalf("send %v, %d reads, %d waits", pane.Send, len(h.promptTimers()), len(h.switchTimers()))
	}
}

// TestChatCommandShowsTheConfirmation: the agent's confirmation, which no hook tells of,
// shows in the Chat as the screen finds it, and the Chat waits for the user however long
// they take; Esc on it is a result too.
func TestChatCommandShowsTheConfirmation(t *testing.T) {
	h, pane, ct := chatSending(t)
	ct.term.Resize(120, 40)
	h.f.answerPrompt(nativePrompt("confirm", "a"))
	h.command(t, "/effort low")
	until(t, h.p.drain, func() bool { return pane.Prompt.Open })
	if !pane.Prompt.Native() {
		t.Fatalf("prompt %+v", pane.Prompt)
	}
	timers := h.switchTimers()
	if len(timers) != 1 {
		t.Fatalf("%d waits", len(timers))
	}
	timers[0].stopped = true
	timers[0].fn()
	h.a.AfterFrame()
	if pane.Send != view.ChatSendSwitching || len(h.switchTimers()) != 1 {
		t.Fatalf("gave up on a confirmation that shows: send %v", pane.Send)
	}

	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: h.subID(), Start: 300, End: 500,
		Rows: commandRows(300, "/effort low", "Kept effort level as high")})
	until(t, h.p.drain, func() bool { return len(pane.Items()) == 4 })
	h.a.AfterFrame()
	if pane.Send != view.ChatSendReady || pane.Prompt.Open {
		t.Fatalf("send %v, prompt %+v", pane.Send, pane.Prompt)
	}
}

// TestChatCommandGivesUp: with no result and no prompt on the screen for a while, the
// Chat stops waiting and says so, and sending goes again. No prompt shows that the
// adapter didn't find, nor all of a screen of another size: only a hook says one is
// there. The same command earlier in the record is not its result.
func TestChatCommandGivesUp(t *testing.T) {
	h, pane, _ := chatSending(t)
	now := time.Date(2026, 11, 8, 10, 0, 0, 0, time.UTC)
	h.a.now = func() time.Time { return now }
	h.f.answerPrompt(chatPromptNone(30))
	h.command(t, "/model opus")
	until(t, h.p.drain, func() bool { return len(h.f.promptReads()) == 1 && len(h.promptTimers()) == 1 })
	h.a.now = func() time.Time { return now.Add(3 * time.Second) }
	h.nextRead(t)
	if pane.Prompt.Open {
		t.Fatalf("prompt %+v with no hook", pane.Prompt)
	}

	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: h.subID(), Reset: true, File: "1:2", Start: 0, End: 300,
		Rows: commandRows(100, "/model opus", "Set model to Opus 5.5")})
	until(t, h.p.drain, func() bool { return len(pane.Items()) == 2 && pane.Items()[0].Text == "/model opus" })
	h.a.AfterFrame()
	if pane.Send != view.ChatSendSwitching {
		t.Fatalf("an earlier command ended the wait: send %v", pane.Send)
	}

	timers := h.switchTimers()
	if len(timers) != 1 {
		t.Fatalf("%d waits", len(timers))
	}
	timers[0].stopped = true
	timers[0].fn()
	h.a.AfterFrame()
	if pane.Send != view.ChatSendSwitchLost || len(h.promptTimers()) != 0 {
		t.Fatalf("send %v, %d reads", pane.Send, len(h.promptTimers()))
	}
	h.sendViaServe(t, pane, "go on", false)
	if pane.Draft != "" {
		t.Fatal("sending didn't go again")
	}
}

// TestChatCommandsGoOneByOne: the picker's commands go one at a time, each as the one
// before shows in the record, sending held all along; none goes after one that shows
// no result (ADR-0113).
func TestChatCommandsGoOneByOne(t *testing.T) {
	h, pane, ct := chatSending(t)
	h.f.answerPrompt(chatPromptNone(30))
	h.a.do(view.Action{Kind: view.DoChatCommand, Session: "one", Commands: &[]string{"/model sonnet", "/effort max", "/fast on"}})
	until(t, h.p.drain, func() bool { return h.a.chats["one"].send.switching == "/model sonnet" })
	if got := h.f.modelRequests(); len(got) != 1 || got[0].Model != "sonnet" || pane.Send != view.ChatSendSwitching {
		t.Fatalf("calls %+v, send %v before the first result", got, pane.Send)
	}
	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: h.subID(), Start: 300, End: 500,
		Rows: commandRows(300, "/model sonnet", "Set model to Sonnet 5.5")})
	until(t, h.p.drain, func() bool { return h.a.chats["one"].send.switching == "/effort max" })
	if got := h.f.modelRequests(); len(got) != 2 || got[1].Effort != "max" || pane.Send != view.ChatSendSwitching || len(h.switchTimers()) != 1 {
		t.Fatalf("calls %+v, send %v, %d waits on the second", got, pane.Send, len(h.switchTimers()))
	}
	// The second shows no result: the third never goes.
	timers := h.switchTimers()
	timers[0].stopped = true
	timers[0].fn()
	h.p.drain()
	h.a.AfterFrame()
	if pane.Send != view.ChatSendSwitchLost || ct.input() != "" || len(h.f.modelRequests()) != 2 {
		t.Fatalf("send %v, input %q after a lost result", pane.Send, ct.input())
	}
	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: h.subID(), Start: 500, End: 700,
		Rows: commandRows(500, "/effort max", "Set effort level to max")})
	h.p.drain()
	if got := h.f.modelRequests(); len(got) != 2 {
		t.Fatalf("the third went after the wait was given up: %+v", got)
	}
}

// TestChatCommandOnlyThePickers: only the picker's own commands go, to an agent that has
// it, never text from elsewhere.
func TestChatCommandOnlyThePickers(t *testing.T) {
	h, _, ct := chatSending(t)
	for _, command := range []string{"/model claude-opus-4-1", "/effort ultracode", "hello", "/model opus\r/clear", ""} {
		h.a.do(view.Action{Kind: view.DoChatCommand, Session: "one", Commands: &[]string{command}})
	}
	// One that is not the picker's keeps all of them back.
	h.a.do(view.Action{Kind: view.DoChatCommand, Session: "one", Commands: &[]string{"/model opus", "hello"}})
	h.a.do(view.Action{Kind: view.DoChatCommand, Session: "one", Commands: &[]string{}})
	h.a.do(view.Action{Kind: view.DoChatCommand, Session: "one"})
	h.p.drain()
	if len(h.f.modelRequests()) != 0 || ct.input() != "" {
		t.Fatalf("%d model calls, input %q", len(h.f.modelRequests()), ct.input())
	}
}

// TestChatModelMerges: a reset says all the record does of the model, other events only
// what they carry (protocol §6.13), and another record knows nothing of this one's.
func TestChatModelMerges(t *testing.T) {
	h := chatApp(t)
	pane := h.shown(t)
	if pane.AgentModel != (view.ChatModelState{}) {
		t.Fatalf("model %+v before any", pane.AgentModel)
	}
	on, off := true, false
	id := h.subID()
	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: id, Reset: true, File: "1:2", Start: 100, End: 300,
		Model: &proto.ChatModel{ID: "claude-opus-5-5", Effort: "high"}})
	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: id, Start: 300, End: 400, Model: &proto.ChatModel{Name: "Opus 5.5", Ultracode: &on}})
	want := view.ChatModelState{ID: "claude-opus-5-5", Name: "Opus 5.5", Effort: "high", Ultracode: true}
	until(t, h.p.drain, func() bool { return pane.AgentModel == want })
	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: id, Start: 400, End: 500, Model: &proto.ChatModel{Ultracode: &off}})
	want.Ultracode = false
	until(t, h.p.drain, func() bool { return pane.AgentModel == want })
	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: id, Reset: true, File: "1:2", Start: 100, End: 600})
	until(t, h.p.drain, func() bool { return pane.AgentModel == view.ChatModelState{} })

	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: id, Start: 600, End: 700, Model: &proto.ChatModel{ID: "claude-sonnet-5-5"}})
	until(t, h.p.drain, func() bool { return pane.AgentModel.ID == "claude-sonnet-5-5" })
	h.a.chatNote("one", proto.AgentClaude, "/home/u/.claude/projects/-home-u-proj/other.jsonl", agentProcess{}, false, "")
	if pane.AgentModel != (view.ChatModelState{}) {
		t.Fatalf("model %+v of another record", pane.AgentModel)
	}
}

// TestChatModelIntoNewRecord: a new conversation's record says nothing of the model
// before its first message. The same agent process keeps what it was on (/clear,
// /resume), a start says its model, and the record goes over both (protocol §6.13).
func TestChatModelIntoNewRecord(t *testing.T) {
	h := chatApp(t)
	hook := func(state, file string, pid int, model string) {
		st := chatHook("one", state, file)
		st.Origin.Agent = &proto.AgentOrigin{Kind: proto.AgentClaude, PID: pid}
		st.Params.Agent.Model = model
		h.a.applyStatus(st)
		h.p.drain()
	}
	const cleared = "/home/u/.claude/projects/-home-u-proj/cleared.jsonl"
	const started = "/home/u/.claude/projects/-home-u-proj/started.jsonl"
	hook(proto.StateIdle, chatRecord, 100, "claude-opus-5-5")
	pane := h.a.m.Chats["one"]
	if pane.AgentModel != (view.ChatModelState{ID: "claude-opus-5-5"}) {
		t.Fatalf("model %+v from the start", pane.AgentModel)
	}
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: true})
	until(t, h.p.drain, func() bool { return len(h.f.subscribes()) == 1 })
	id := h.subID()
	// Before its first message the record has no model: the start's stays.
	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: id, Reset: true, File: "1:2", Start: 0, End: 100})
	until(t, h.p.drain, func() bool { return pane.Phase == view.ChatLive })
	if pane.AgentModel != (view.ChatModelState{ID: "claude-opus-5-5"}) {
		t.Fatalf("model %+v after an empty reset", pane.AgentModel)
	}
	on := true
	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: id, Start: 100, End: 300,
		Model: &proto.ChatModel{ID: "claude-opus-5-5", Name: "Opus 5.5", Effort: "high", Ultracode: &on}})
	want := view.ChatModelState{ID: "claude-opus-5-5", Name: "Opus 5.5", Effort: "high", Ultracode: true}
	until(t, h.p.drain, func() bool { return pane.AgentModel == want })

	// /clear: the same process names another record, and says no model.
	hook(proto.StateIdle, cleared, 100, "")
	if pane.AgentModel != want {
		t.Fatalf("model %+v after /clear, want %+v", pane.AgentModel, want)
	}
	until(t, h.p.drain, func() bool { return len(h.f.subscribes()) == 2 })
	id = h.subID()
	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: id, Reset: true, File: "1:3", Start: 0, End: 100})
	until(t, h.p.drain, func() bool { return pane.Phase == view.ChatLive })
	if pane.AgentModel != want {
		t.Fatalf("model %+v after the new record's reset, want %+v", pane.AgentModel, want)
	}
	// What the new record says goes over what came along.
	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: id, Start: 100, End: 200, Model: &proto.ChatModel{Effort: "low"}})
	want.Effort = "low"
	until(t, h.p.drain, func() bool { return pane.AgentModel == want })
	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: id, Reset: true, File: "1:3", Start: 0, End: 200, Model: &proto.ChatModel{Effort: "max"}})
	want.Effort = "max"
	until(t, h.p.drain, func() bool { return pane.AgentModel == want })

	// Another process starts on another model: nothing of the one before comes along.
	hook(proto.StateIdle, started, 200, "claude-sonnet-5-5")
	if pane.AgentModel != (view.ChatModelState{ID: "claude-sonnet-5-5"}) {
		t.Fatalf("model %+v of another process", pane.AgentModel)
	}
	// Nor without a model.
	hook(proto.StateIdle, cleared, 300, "")
	if pane.AgentModel != (view.ChatModelState{}) {
		t.Fatalf("model %+v of a process that said none", pane.AgentModel)
	}
}

// TestChatModelFromStatusLine: what the status line says (agent.model, ADR-0037)
// and what the record says go in by arrival, field by field; a reset puts the status
// line's last over the record read again; and it waits for its record (protocol §6.13).
func TestChatModelFromStatusLine(t *testing.T) {
	h := chatApp(t)
	const cleared = "/home/u/.claude/projects/-home-u-proj/cleared.jsonl"
	model := func(file string, m proto.ChatModel) {
		h.a.applyModel(chana.Model{Session: proto.SessionInfo{Name: "one"}, Params: proto.AgentModelParams{
			Agent: proto.ModelAgent{Kind: proto.AgentClaude, SessionID: "8f3c2a", TranscriptPath: file}, Model: m}})
		h.p.drain()
	}
	hook := func(file string, pid int, m string) {
		st := chatHook("one", proto.StateIdle, file)
		st.Origin.Agent = &proto.AgentOrigin{Kind: proto.AgentClaude, PID: pid}
		st.Params.Agent.Model = m
		h.a.applyStatus(st)
		h.p.drain()
	}
	// Before the hook offers a Chat: kept for when it does.
	model(chatRecord, proto.ChatModel{ID: "claude-opus-5-5", Name: "Opus 5.5", Effort: proto.ChatEffortHigh})
	hook(chatRecord, 100, "claude-opus-5-5")
	pane := h.a.m.Chats["one"]
	want := view.ChatModelState{ID: "claude-opus-5-5", Name: "Opus 5.5", Effort: proto.ChatEffortHigh}
	if pane.AgentModel != want {
		t.Fatalf("model %+v, want %+v", pane.AgentModel, want)
	}
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: true})
	until(t, h.p.drain, func() bool { return len(h.f.subscribes()) == 1 })
	id := h.subID()
	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: id, Reset: true, File: "1:2", Start: 0, End: 100})
	until(t, h.p.drain, func() bool { return pane.Phase == view.ChatLive })
	if pane.AgentModel != want {
		t.Fatalf("model %+v after an empty reset, want %+v", pane.AgentModel, want)
	}
	// The record's later word stands, and then the status line's.
	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: id, Start: 100, End: 200, Model: &proto.ChatModel{Effort: proto.ChatEffortLow}})
	want.Effort = proto.ChatEffortLow
	until(t, h.p.drain, func() bool { return pane.AgentModel == want })
	model(chatRecord, proto.ChatModel{ID: "claude-opus-5-5", Name: "Opus 5.5", Effort: proto.ChatEffortMax})
	want.Effort = proto.ChatEffortMax
	if pane.AgentModel != want {
		t.Fatalf("model %+v after the status line, want %+v", pane.AgentModel, want)
	}
	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: id, Reset: true, File: "1:2", Start: 0, End: 200, Model: &proto.ChatModel{Effort: proto.ChatEffortLow}})
	until(t, h.p.drain, func() bool { return pane.Phase == view.ChatLive && pane.AgentModel == want })

	// Another record's word waits for the Chat to read it.
	model(cleared, proto.ChatModel{ID: "claude-sonnet-5-5", Effort: proto.ChatEffortMedium})
	if pane.AgentModel != want {
		t.Fatalf("model %+v of another record", pane.AgentModel)
	}
	hook(cleared, 100, "")
	want = view.ChatModelState{ID: "claude-sonnet-5-5", Effort: proto.ChatEffortMedium}
	if pane.AgentModel != want {
		t.Fatalf("model %+v after /clear, want %+v", pane.AgentModel, want)
	}
	// The end of the agent takes it away.
	h.a.applyStatus(chatHook("one", proto.StateEnded, ""))
	h.p.drain()
	if _, ok := h.a.liveModels["one"]; ok {
		t.Fatal("status line model kept past the agent's end")
	}
}

func TestCodexChatModelSwitch(t *testing.T) {
	h := chatApp(t)
	st := chatHook("one", proto.StateIdle, codexChatRecord)
	st.Params.Agent.Kind = proto.AgentCodex
	st.Origin.Agent = &proto.AgentOrigin{Kind: proto.AgentCodex, PID: 100}
	h.a.applyStatus(st)
	pane := h.a.m.Chats["one"]
	h.a.do(view.Action{Kind: view.DoChatShow, Session: "one", On: true})
	until(t, h.p.drain, func() bool { return len(h.f.subscribes()) == 1 })
	id := h.subID()
	const model = "gpt-6-astra"
	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: id, Reset: true, File: "1:2", Start: 100, End: 300,
		Model: &proto.ChatModel{ID: model, Effort: proto.ChatEffortHigh}})
	until(t, h.p.drain, func() bool { return pane.AgentModel.ID == model })
	term := h.term(t, "one")
	h.a.setup = &setupConnection{c: h.c, report: &proto.SetupReport{Targets: []proto.SetupTarget{
		{Agent: proto.AgentCodex, Kind: proto.SetupHooks, Path: "/home/u/.codex/hooks.json", Status: proto.SetupOK},
	}}}
	h.a.applyStatus(st)
	h.a.AfterFrame()
	if pane.Send != view.ChatSendReady {
		t.Fatalf("send state: %v", pane.Send)
	}

	h.f.mu.Lock()
	h.f.models = func(p proto.ChatModelsParams) (proto.ChatModelsResult, error) {
		if p.Session != "one" || p.SubscriptionID != id {
			return proto.ChatModelsResult{}, proto.Errorf(proto.CodeInvalidParams, "unexpected picker request")
		}
		return proto.ChatModelsResult{Models: []proto.ChatModelOption{{ID: model, Name: "GPT-6-Astra",
			DefaultEffort: proto.ChatEffortHigh, Efforts: []string{proto.ChatEffortHigh, proto.ChatEffortUltra}}}}, nil
	}
	h.f.mu.Unlock()
	h.a.do(view.Action{Kind: view.DoChatModels, Session: "one"})
	until(t, h.p.drain, func() bool { return !pane.ModelsLoading && len(pane.ModelOptions) == 1 })

	choose := view.Action{Kind: view.DoChatModelChoose, Session: "one", ID: model}
	for _, level := range []string{proto.ChatEffortNone, proto.ChatEffortHigh, "high\r/exit"} {
		choose.Name = level
		h.a.do(choose)
	}
	if len(h.f.modelRequests()) != 0 || h.a.chats["one"].send.busy {
		t.Fatal("submitted an unsupported level or a no-op")
	}
	pane.Draft = "keep this"
	choose.Name = proto.ChatEffortUltra
	h.a.do(choose)
	until(t, h.p.drain, func() bool { return h.a.chats["one"].send.switching != "" })
	if got := h.f.modelRequests(); len(got) != 1 || got[0] != (proto.ChatModelParams{
		Session: "one", Agent: proto.AgentCodex, TranscriptPath: codexChatRecord, Model: model, Effort: proto.ChatEffortUltra,
	}) || term.input() != "" {
		t.Fatalf("model calls %+v, PTY %q", got, term.input())
	}
	if pane.Send != view.ChatSendSwitching || pane.Draft != "keep this" || len(h.f.promptReads()) != 0 {
		t.Fatalf("send %v, draft %q, prompt reads %v", pane.Send, pane.Draft, h.f.promptReads())
	}
	h.f.rows(t, proto.ChatRowsParams{SubscriptionID: id, Start: 300, End: 400,
		Model: &proto.ChatModel{ID: model, Effort: proto.ChatEffortUltra}})
	until(t, h.p.drain, func() bool { return pane.AgentModel.Effort == proto.ChatEffortUltra && pane.Send == view.ChatSendReady })
	if len(h.switchTimers()) != 0 || len(h.f.readyChecks()) != 0 {
		t.Fatalf("waits %d, checks %v", len(h.switchTimers()), h.f.readyChecks())
	}
}

func TestChatModelWindowMerges(t *testing.T) {
	for _, tc := range []struct {
		name        string
		update      proto.ChatModel
		window      int
		id, display string
	}{
		{"same ID preserves", proto.ChatModel{ID: "old"}, 1000, "old", "Old"},
		{"new ID clears", proto.ChatModel{ID: "new"}, 0, "new", ""},
		{"new ID and name clear", proto.ChatModel{ID: "new", Name: "New"}, 0, "new", "New"},
		{"new name clears", proto.ChatModel{Name: "New"}, 0, "", "New"},
		{"same name preserves", proto.ChatModel{Name: "Old"}, 1000, "old", "Old"},
		{"new ID carries window", proto.ChatModel{ID: "new", Window: 2000}, 2000, "new", ""},
		{"window-only update", proto.ChatModel{Window: 2000}, 2000, "old", "Old"},
		{"effort update", proto.ChatModel{Effort: "high"}, 1000, "old", "Old"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cs := &chatState{pane: &view.ChatPane{AgentModel: view.ChatModelState{ID: "old", Name: "Old", Window: 1000}}}
			(&App{}).chatModelTake(cs, &tc.update, false)
			if got := cs.pane.AgentModel; got.Window != tc.window || got.ID != tc.id || got.Name != tc.display {
				t.Fatalf("model=%+v", got)
			}
		})
	}
	h := chatApp(t)
	pane := h.shown(t)
	cs := h.a.chats["one"]
	h.a.chatModelTake(cs, &proto.ChatModel{ID: "old", Name: "Old", Window: 1000}, false)
	cs.base = view.ChatModelState{ID: "old", Window: 1000}
	h.a.chatModelTake(cs, nil, true)
	if pane.AgentModel.Window != 1000 {
		t.Fatal("reset lost base window")
	}
	h.a.chatModelTake(cs, &proto.ChatModel{ID: "new"}, true)
	if pane.AgentModel.Window != 0 {
		t.Fatal("reset carried another model's base window")
	}
	h.a.chatModelTake(cs, &proto.ChatModel{ID: "old", Window: 1000}, false)
	h.a.chatNote("one", proto.AgentClaude, chatOther, agentProcess{}, true, "new")
	if pane.AgentModel.Window != 0 || cs.base.Window != 0 {
		t.Fatal("new record carried another model's window")
	}
}

func TestChatModelCommandParams(t *testing.T) {
	claude, _ := proto.LookupAgent(proto.AgentClaude)
	codex, _ := proto.LookupAgent(proto.AgentCodex)
	rows := []struct {
		command string
		params  proto.ChatModelParams
	}{
		{"/effort ultracode on", proto.ChatModelParams{Ultracode: new(true)}},
		{"/effort ultracode off", proto.ChatModelParams{Ultracode: new(false)}},
		{"/fast on", proto.ChatModelParams{Fast: new(true)}},
		{"/fast off", proto.ChatModelParams{Fast: new(false)}},
	}
	check := func(spec proto.AgentSpec, command string, want proto.ChatModelParams) {
		t.Helper()
		t.Run(command, func(t *testing.T) {
			want.Agent = spec.Kind
			got, ok := proto.ChatModelCommandParams(spec, command)
			equalBool := func(a, b *bool) bool {
				return a == nil && b == nil || a != nil && b != nil && *a == *b
			}
			if !ok || !equalBool(got.Ultracode, want.Ultracode) || !equalBool(got.Fast, want.Fast) {
				t.Fatalf("reverse %q: %+v, accepted %v, want %+v", command, got, ok, want)
			}
			got.Ultracode, got.Fast = want.Ultracode, want.Fast
			if got != want {
				t.Fatalf("reverse %q: %+v, want %+v", command, got, want)
			}
			if back, ok := proto.ChatModelCommand(spec, want); !ok || back != command {
				t.Fatalf("forward: %q, accepted %v, want %q", back, ok, command)
			}
		})
	}
	for _, row := range rows {
		check(claude, row.command, row.params)
	}
	for _, alias := range proto.ClaudeChatModelAliases() {
		check(claude, "/model "+alias, proto.ChatModelParams{Model: alias})
	}
	for _, effort := range proto.ClaudeChatModelEfforts() {
		check(claude, "/effort "+effort, proto.ChatModelParams{Effort: effort})
	}
	const model = "gpt-6.2-sol"
	for _, effort := range codex.ChatEfforts {
		base := "/model " + model + " --reasoning=" + effort
		check(codex, base, proto.ChatModelParams{Model: model, Effort: effort})
		for _, speed := range codex.ChatSpeeds {
			check(codex, base+" --speed="+speed, proto.ChatModelParams{Model: model, Effort: effort, Speed: speed})
		}
	}
	for _, command := range []string{"", "/model opus", "/model x --reasoning=auto", "/model x --reasoning=low --speed=",
		"/model x --reasoning=low --speed=flex", "/model x --reasoning=low\r/clear", "/model  x --reasoning=low"} {
		if _, ok := proto.ChatModelCommandParams(codex, command); ok {
			t.Errorf("accepted %q", command)
		}
	}
}

func TestChatModelSwitchRefusalViaServe(t *testing.T) {
	for _, tc := range []struct {
		result proto.ChatModelResult
		want   view.ChatSend
	}{
		{proto.ChatModelResult{Reason: proto.ChatReadyDraft}, view.ChatSendComposer},
		{proto.ChatModelResult{Reason: proto.ChatReadyWaiting, Pasted: true}, view.ChatSendLeft},
		{proto.ChatModelResult{Reason: proto.ChatReasonConversation}, view.ChatSendChanged},
	} {
		t.Run(tc.result.Reason, func(t *testing.T) {
			h := chatApp(t)
			pane := h.shown(t)
			h.setupReport(proto.SetupOK)
			h.status(proto.StateIdle)
			h.f.mu.Lock()
			h.f.model = func(proto.ChatModelParams) (proto.ChatModelResult, error) { return tc.result, nil }
			h.f.mu.Unlock()
			pane.Draft = "a draft"
			h.a.chatCommand("one", []string{"/model opus", "/effort max"})
			until(t, h.p.drain, func() bool { return len(h.f.modelRequests()) == 1 && !pane.Sending })
			if pane.Send != tc.want || pane.Draft != "a draft" || len(h.f.readyChecks()) != 0 || len(h.switchTimers()) != 0 {
				t.Fatalf("send %v, draft %q, checks %v, waits %d", pane.Send, pane.Draft, h.f.readyChecks(), len(h.switchTimers()))
			}
		})
	}
}

func TestChatModelSwitchRecordResultBeforeReply(t *testing.T) {
	h := chatApp(t)
	pane := h.shown(t)
	h.setupReport(proto.SetupOK)
	h.status(proto.StateIdle)
	sub := h.subID()
	h.f.mu.Lock()
	h.f.model = func(p proto.ChatModelParams) (proto.ChatModelResult, error) {
		if p.Model == "opus" {
			_ = h.f.server.Notify(proto.NotifyChatRows, proto.ChatRowsParams{SubscriptionID: sub, Start: 300, End: 500,
				Rows: commandRows(300, "/model opus", "Set model to Opus")})
		}
		return proto.ChatModelResult{Sent: true}, nil
	}
	h.f.mu.Unlock()
	h.a.chatCommand("one", []string{"/model opus", "/effort max"})
	until(t, h.p.drain, func() bool { return h.a.chats["one"].send.switching == "/effort max" })
	if got := h.f.modelRequests(); len(got) != 2 || got[1].Effort != "max" || pane.Send != view.ChatSendSwitching {
		t.Fatalf("model calls %+v, send %v", got, pane.Send)
	}
}
