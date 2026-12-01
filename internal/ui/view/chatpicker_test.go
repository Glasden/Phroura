package view

import (
	"image/color"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/proto"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/uitest"
)

// TestChatCommandValid: the app sends for the picker only what the picker offers.
func TestChatCommandValid(t *testing.T) {
	for _, alias := range chatModels {
		if !ChatCommandValid("/model " + alias) {
			t.Errorf("/model %s refused", alias)
		}
	}
	for _, level := range chatEfforts {
		if !ChatCommandValid("/effort " + level) {
			t.Errorf("/effort %s refused", level)
		}
	}
	for _, s := range []string{chatUltracodeOn, chatUltracodeOff, proto.ChatFastOn, proto.ChatFastOff} {
		if !ChatCommandValid(s) {
			t.Errorf("%q refused", s)
		}
	}
	for _, s := range []string{"", "/model", "/model claude-opus-5-5", "/model opus ", " /model opus", "/model opus\r", "/effort ultracode",
		"/effort huge", "/clear", "hello"} {
		if ChatCommandValid(s) {
			t.Errorf("%q taken", s)
		}
	}
}

func TestLiveChatPicker(t *testing.T) {
	for _, agent := range []string{proto.AgentPi, proto.AgentOpenCode} {
		t.Run(agent, func(t *testing.T) {
			tx := locales.In("en")
			isHome := agent == proto.AgentOpenCode
			levels := []string{"off", "high"}
			if isHome {
				levels = []string{"small-budget", "deep-review"}
			}
			tt, m, actions := chatRun(t, func(m *Model) {
				chatIdle(m)
				p := m.Chats[m.Shown]
				p.Agent, p.Draft = agent, "Check the migration plan"
				p.AgentModel = ChatModelState{ID: "local/reasoner", Name: "Reasoner", Effort: levels[1]}
				p.ModelOptions = []proto.ChatModelOption{{ID: p.AgentModel.ID, Name: "Reasoner", Efforts: levels}}
				p.ModelMenuReady = isHome
				if !isHome {
					p.ModelOptions = append(p.ModelOptions, proto.ChatModelOption{ID: "local/quick", Name: "Quick"})
				}
			})
			chatPickerOpen(t, tt)
			if os.Getenv("PHROURA_SHOTS") != "" {
				tt.SetLocale("zh-Hans")
				tt.Frame()
				uitest.Save(t, tt, agent+"-chat-model-picker")
				tt.SetLocale("en")
				tt.Frame()
			}
			p := m.Chats[m.Shown]
			if isHome {
				// OpenCode's variants follow its default, the first stop (ADR-0079).
				if !tt.HasText("deep-review") {
					t.Fatalf("OpenCode's variant missing in %q", tt.Texts())
				}
				chatPickStop(t, tt, tx.ChatEffort(), 0, 3)
				if !tt.HasText(tx.ChatModelDefault()) {
					t.Fatalf("the default variant is not shown: %q", tt.Texts())
				}
			} else {
				// A model chosen leaves its level to Pi.
				chatPickModels(t, tt, "Reasoner")
				if err := tt.Click("Quick"); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
				if !tt.HasText(tx.ChatModelOneLevel()) || len(chatActed(actions, DoChatModelChoose)) != 0 {
					t.Fatalf("card %q, actions %+v", tt.Texts(), *actions)
				}
			}
			chatPickerClose(t, tt)
			id := "local/quick"
			if isHome {
				id = p.AgentModel.ID
			}
			if got := chatActed(actions, DoChatModelChoose); len(got) != 1 || got[0].ID != id || got[0].Name != "" || p.Draft != "Check the migration plan" {
				t.Fatalf("choice %+v draft %q", got, p.Draft)
			}
			if isHome {
				chatPickerOpen(t, tt)
				chatPickModels(t, tt, "Reasoner")
				if err := tt.Click(tx.ChatModelNativeMenu()); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
				if len(chatActed(actions, DoChatModelMenu)) != 1 || len(chatActed(actions, DoChatShow)) != 0 || len(chatActed(actions, DoChatModelChoose)) != 1 {
					t.Fatalf("native menu actions: %+v", *actions)
				}
			}
		})
	}
}

// TestOpenCodeConflictPicker: where OpenCode's TUI holds a selection its session
// lacks, the picker offers to adopt that one and nothing else (ADR-0080).
func TestOpenCodeConflictPicker(t *testing.T) {
	tx := locales.In("en")
	tt, m, actions := chatRun(t, func(m *Model) {
		chatIdle(m)
		p := m.Chats[m.Shown]
		p.Agent, p.Draft = proto.AgentOpenCode, "Check the migration plan"
		p.AgentModel = ChatModelState{ID: "local/reasoner", Name: "Reasoner", Effort: "deep-review"}
		p.ModelOptions = []proto.ChatModelOption{{ID: p.AgentModel.ID, Name: "Reasoner", Efforts: []string{"deep-review"}},
			{ID: "local/quick", Name: "Quick"}}
		p.ModelConflict, p.Send = true, ChatModelConflict
	})
	chatPickerOpen(t, tt)
	if os.Getenv("PHROURA_SHOTS") != "" {
		tt.SetLocale("zh-Hans")
		tt.Frame()
		uitest.Save(t, tt, "opencode-chat-model-conflict")
		tt.SetLocale("en")
		tt.Frame()
	}
	if !tt.HasText("Reasoner · deep-review") || tt.HasText(tx.ChatModelNativeMenu()) {
		t.Fatalf("conflict picker shows %q", tt.Texts())
	}
	if err := tt.Click("Quick"); err == nil {
		tt.Frame()
	}
	if err := tt.Click(tx.ChatModelAdopt()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	p := m.Chats[m.Shown]
	if got := chatActed(actions, DoChatModelChoose); len(got) != 1 || got[0].ID != "local/reasoner" || got[0].Name != "deep-review" || p.Draft != "Check the migration plan" {
		t.Fatalf("adoption %+v draft %q", got, p.Draft)
	}
}

// TestChatPickerCommand: what the box holds opens the picker when it is one of the agent's
// commands for the model or the level, bare or not, and only then.
func TestChatPickerCommand(t *testing.T) {
	spec, _ := proto.LookupAgent(proto.AgentClaude)
	for _, s := range []string{"/model", "/effort", "  /model sonnet", "/effort high\n", "/model\tclaude-opus-4-1", "\n/effort ultracode on"} {
		if !chatPickerCommand(spec, s) {
			t.Errorf("%q not the picker's", s)
		}
	}
	for _, s := range []string{"", "/models", "/effortless", "use /model opus", "model", "/clear", "/mode l"} {
		if chatPickerCommand(spec, s) {
			t.Errorf("%q taken for the picker's", s)
		}
	}
	// Of the agents with a catalog, agy has /effort as well; Codex and Pi only /model.
	for kind, effort := range map[string]bool{proto.AgentAgy: true, proto.AgentCodex: false, proto.AgentPi: false} {
		spec, _ := proto.LookupAgent(kind)
		if !chatPickerCommand(spec, "/model gemini-4-neon") || chatPickerCommand(spec, "/effort high") != effort {
			t.Errorf("%s: /model or /effort", kind)
		}
	}
}

// TestChatModelName: the agent's name for its model first, else one made of the id as
// the agent writes them; an id it can't read shows as it is.
func TestChatModelName(t *testing.T) {
	for _, tc := range []struct {
		m    ChatModelState
		want string
	}{
		{ChatModelState{ID: "claude-opus-5-5", Name: "Opus 5.5"}, "Opus 5.5"},
		{ChatModelState{ID: "claude-opus-5-5"}, "Opus 5.5"},
		{ChatModelState{ID: "claude-sonnet-4-5-20250929"}, "Sonnet 4.5"},
		{ChatModelState{ID: "claude-3-5-sonnet-20241022"}, "Sonnet 3.5"},
		{ChatModelState{ID: "claude-opus-4-1@20250805"}, "Opus 4.1"},
		{ChatModelState{ID: "us.anthropic.claude-haiku-4-5-20251001-v1:0"}, "Haiku 4.5"},
		{ChatModelState{ID: "claude-opus-5-5[1m]"}, "Opus 5.5 [1m]"},
		{ChatModelState{ID: "mock-model"}, "mock-model"},
		{ChatModelState{ID: "claude-"}, "claude-"},
		{ChatModelState{Name: "Opus\u202e 5.5"}, "Opus 5.5"},
		{ChatModelState{}, ""},
	} {
		if got := chatModelName(tc.m); got != tc.want {
			t.Errorf("%+v: %q, want %q", tc.m, got, tc.want)
		}
	}
	m := ChatModelState{ID: "claude-opus-5-5", Name: "Sonnet 5.5"}
	if !chatModelIs(m, "sonnet") || chatModelIs(m, "opus") || chatModelIs(m, "default") {
		t.Error("the name goes before the id, and nothing is the default")
	}
}

// chatPickerOpen opens the picker by its button.
func chatPickerOpen(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if err := tt.Click(locales.In("en").ChatModelPicker()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
}

// chatPickerClose closes the picker by a press outside it, which sends what it chose
// (ADR-0113).
func chatPickerClose(t *testing.T, tt *ui.Tester) {
	t.Helper()
	r, ok := tt.Find(locales.In("en").ChatList())
	if !ok {
		t.Fatalf("no list in %q", tt.Texts())
	}
	tt.ClickAt(r.X+4, r.Y+r.H/4)
	tt.Frame()
	tt.Frame()
}

// chatPickStop clicks stop i of the n on the picker's slider named label.
func chatPickStop(t *testing.T, tt *ui.Tester, label string, i, n int) {
	t.Helper()
	r, ok := tt.Find(label)
	if !ok {
		t.Fatalf("no slider %q in %q", label, tt.Texts())
	}
	end := r.H / 2
	tt.ClickAt(r.X+end+float32(i)*(r.W-2*end)/float32(n-1), r.Y+r.H/2)
	tt.Frame()
}

// chatPickModels opens the picker's list of models from its card, the model shown
// as name.
func chatPickModels(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	if err := tt.Click(locales.In("en").ChatModel() + " " + name); err != nil {
		t.Fatalf("%v in %q", err, tt.Texts())
	}
	tt.Frame()
}

// TestChatBoxOpensThePicker: the agent's commands for the model and the level open the
// Chat's picker and go nowhere, as the agent's own picker or its confirmation would take
// the terminal's keys with nothing to say so (ADR-0024); even while nothing could go.
// Other text goes as it would.
func TestChatBoxOpensThePicker(t *testing.T) {
	tx := locales.In("en")
	tt, m, actions := chatRun(t, chatIdle)
	p := m.Chats[m.Shown]
	if tt.HasText(tx.ChatModelSaved()) {
		t.Fatal("the picker shows before it was asked for")
	}
	tt.Type("/model sonnet")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Frame()
	if len(chatActed(actions, DoChatSend)) != 0 || p.Draft != "" || !tt.HasText(tx.ChatModelSaved()) {
		t.Fatalf("sent %v, draft %q, texts %q", chatActed(actions, DoChatSend), p.Draft, tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Frame()
	if p.pickerOpen {
		t.Fatal("Escape left the picker open")
	}

	p.Send = ChatSendRunning
	tt.Frame()
	tt.Type("/effort")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if !p.pickerOpen || p.Draft != "" {
		t.Fatalf("running: picker %v, draft %q", p.pickerOpen, p.Draft)
	}
	p.pickerOpen = false
	p.Send = ChatSendReady
	tt.Frame()
	tt.Type("/models are fun")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if got := chatActed(actions, DoChatSend); len(got) != 1 || got[0].Name != "/models are fun" || p.pickerOpen {
		t.Fatalf("sent %v, picker %v", got, p.pickerOpen)
	}
}

// TestChatPickerSends: a choice closes the picker and sends its command, the model's
// alias, the level or ultracode, the box keeping what it holds.
func TestChatPickerSends(t *testing.T) {
	tx := locales.In("en")
	tt, m, actions := chatRun(t, chatIdle)
	p := m.Chats[m.Shown]
	p.Draft = "keep this"
	tt.Frame()
	commands := func() []string {
		got := chatActed(actions, DoChatCommand)
		if len(got) == 0 || got[len(got)-1].Commands == nil || got[len(got)-1].Session != m.Shown {
			t.Fatalf("commands %+v", got)
		}
		return *got[len(got)-1].Commands
	}
	// Nothing goes while the picker is open; all of it goes as it closes, in order.
	chatPickerOpen(t, tt)
	chatPickModels(t, tt, "Opus 5.5")
	if err := tt.Click("Sonnet"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	chatPickStop(t, tt, tx.ChatEffort(), 4, 5)
	if err := tt.Click(tx.ChatUltracode()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(chatActed(actions, DoChatCommand)) != 0 || !p.pickerOpen || !tt.HasText(tx.ChatEffortMax()) ||
		!tt.HasText(tx.ChatPickerMaxNote()+" · "+tx.ChatPickerOnClose()) {
		t.Fatalf("open: actions %+v, texts %q", *actions, tt.Texts())
	}
	chatPickerClose(t, tt)
	if got := commands(); !slices.Equal(got, []string{"/model sonnet", "/effort max", "/effort ultracode on"}) || p.pickerOpen {
		t.Fatalf("commands %q, open %v", got, p.pickerOpen)
	}
	for _, tc := range []struct {
		name string
		do   func()
		want string
	}{
		{"default", func() {
			chatPickModels(t, tt, "Opus 5.5")
			if err := tt.Click(tx.ChatModelDefault()); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
		}, "/model default"},
		{"auto", func() {
			if err := tt.Click(tx.ChatEffortAuto()); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
		}, "/effort auto"},
	} {
		chatPickerOpen(t, tt)
		tc.do()
		chatPickerClose(t, tt)
		if got := commands(); !slices.Equal(got, []string{tc.want}) {
			t.Fatalf("%s: commands %q", tc.name, got)
		}
	}
	if p.Draft != "keep this" || len(chatActed(actions, DoChatSend)) != 0 {
		t.Fatalf("draft %q, sent %v", p.Draft, chatActed(actions, DoChatSend))
	}
	// Ultracode on, its switch turns it off.
	p.AgentModel.Ultracode = true
	tt.Frame()
	chatPickerOpen(t, tt)
	if err := tt.Click(tx.ChatUltracode()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	chatPickerClose(t, tt)
	if got := commands(); !slices.Equal(got, []string{chatUltracodeOff}) {
		t.Fatalf("commands %q", got)
	}
}

// TestChatPickerDraft: the picker's choices stay with it till it closes (ADR-0113):
// Escape drops them, as the undo button does; Enter on the card closes it and sends.
// A level the agent is on already sends nothing, and the picker starts afresh.
func TestChatPickerDraft(t *testing.T) {
	tx := locales.In("en")
	tt, m, actions := chatRun(t, chatIdle)
	p := m.Chats[m.Shown]
	chatPickerOpen(t, tt)
	if !tt.Focused(tx.ChatEffort()) {
		t.Fatal("the slider does not hold the keyboard")
	}
	tt.Key(0, ui.KeyRight)
	tt.Frame()
	if !tt.HasText(tx.ChatEffortXHigh()) || !tt.HasText(tx.ChatPickerUndo()) {
		t.Fatalf("the arrow did not move the level: %q", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Frame()
	if p.pickerOpen || len(chatActed(actions, DoChatCommand)) != 0 {
		t.Fatalf("Escape: open %v, actions %+v", p.pickerOpen, *actions)
	}
	// Afresh: the agent's own level, nothing to undo.
	chatPickerOpen(t, tt)
	if tt.HasText(tx.ChatEffortXHigh()) || tt.HasText(tx.ChatPickerUndo()) {
		t.Fatalf("the dropped draft came back: %q", tt.Texts())
	}
	chatPickStop(t, tt, tx.ChatEffort(), 0, 5)
	if err := tt.Click(tx.ChatPickerUndo()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText(tx.ChatEffortHigh()) || tt.HasText(tx.ChatPickerUndo()) || !tt.HasText(tx.ChatModelSaved()) {
		t.Fatalf("undo left %q", tt.Texts())
	}
	// The level it is on: nothing to send.
	chatPickStop(t, tt, tx.ChatEffort(), 2, 5)
	chatPickerClose(t, tt)
	if len(chatActed(actions, DoChatCommand)) != 0 {
		t.Fatalf("sent the level the agent is on: %+v", *actions)
	}
	chatPickerOpen(t, tt)
	chatPickStop(t, tt, tx.ChatEffort(), 1, 5)
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Frame()
	if got := chatActed(actions, DoChatCommand); len(got) != 1 || !slices.Equal(*got[0].Commands, []string{"/effort medium"}) || p.pickerOpen {
		t.Fatalf("Enter: commands %+v, open %v", got, p.pickerOpen)
	}
	// The list goes back to the card on Escape, keeping the draft.
	chatPickerOpen(t, tt)
	chatPickStop(t, tt, tx.ChatEffort(), 0, 5)
	chatPickModels(t, tt, "Opus 5.5")
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if !p.pickerOpen || !tt.HasText(tx.ChatEffortLow()) {
		t.Fatalf("Escape on the list: open %v, texts %q", p.pickerOpen, tt.Texts())
	}
	p.ForgetLiveModel()
	tt.Frame()
	tt.Frame()
	if len(chatActed(actions, DoChatCommand)) != 1 {
		t.Fatalf("a forgotten picker sent: %+v", *actions)
	}
}

// TestChatPickerWaits: while a command can't go, as the agent runs or a switch waits for
// its result, the picker says why and sends nothing; its button still shows what the
// record says.
func TestChatPickerWaits(t *testing.T) {
	tx := locales.In("en")
	tt, m, actions := chatRun(t, nil)
	p := m.Chats[m.Shown]
	if !tt.HasText("Opus 5.5 · " + tx.ChatEffortHigh()) {
		t.Fatalf("button: %q", tt.Texts())
	}
	for _, tc := range []struct {
		send ChatSend
		why  string
	}{
		{ChatSendRunning, tx.ChatModelBusy()},
		{ChatSendSwitching, tx.ChatSendSwitching()},
	} {
		p.Send = tc.send
		tt.Frame()
		chatPickerOpen(t, tt)
		if !tt.HasText(tc.why) {
			t.Fatalf("%v: texts %q", tc.send, tt.Texts())
		}
		_ = tt.Click(tx.ChatEffortAuto())
		_ = tt.Click(tx.ChatUltracode())
		chatPickStop(t, tt, tx.ChatEffort(), 0, 5)
		chatPickerClose(t, tt)
		if got := chatActed(actions, DoChatCommand); len(got) != 0 {
			t.Fatalf("%v: commands %+v", tc.send, got)
		}
	}
}

func TestCodexChatPicker(t *testing.T) {
	tx := locales.In("en")
	tt, m, actions := chatRun(t, func(m *Model) {
		chatIdle(m)
		p := m.Chats[m.Shown]
		p.Agent = proto.AgentCodex
		p.AgentModel = ChatModelState{ID: "gpt-6-astra", Effort: proto.ChatEffortHigh}
		p.ModelOptions = []proto.ChatModelOption{
			{ID: "gpt-6-astra", Name: "GPT-6-Astra", DefaultEffort: proto.ChatEffortHigh, Efforts: []string{proto.ChatEffortHigh, proto.ChatEffortUltra}},
			{ID: "gpt-6-luna", Name: "GPT-6-Luna", DefaultEffort: proto.ChatEffortMedium, Efforts: []string{proto.ChatEffortMedium}},
		}
	})
	tt.Type("/model")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	p := m.Chats[m.Shown]
	if len(chatActed(actions, DoChatSend)) != 0 || len(chatActed(actions, DoChatModels)) != 1 || !p.pickerOpen || p.Draft != "" {
		t.Fatalf("actions %v, picker %v, draft %q", *actions, p.pickerOpen, p.Draft)
	}
	if !tt.HasText(tx.ChatEffortHigh()) || tt.HasText(tx.ChatUltracode()) || tt.HasText(tx.ChatEffortAuto()) || !tt.HasText(tx.ChatCodexModelSession()) {
		t.Fatalf("options %q", tt.Texts())
	}
	p.Draft = "keep this"
	tt.Frame()
	chatPickStop(t, tt, tx.ChatEffort(), 1, 2)
	if !tt.HasText(tx.ChatEffortUltra()) {
		t.Fatalf("card %q", tt.Texts())
	}
	chatPickerClose(t, tt)
	if got := chatActed(actions, DoChatModelChoose); len(got) != 1 || got[0].ID != "gpt-6-astra" || got[0].Name != proto.ChatEffortUltra || got[0].Speed != "" || p.Draft != "keep this" {
		t.Fatalf("actions %v, draft %q", got, p.Draft)
	}
	// Another model takes its default level; one level has no slider.
	chatPickerOpen(t, tt)
	chatPickModels(t, tt, "GPT-6-Astra")
	if err := tt.Click("GPT-6-Luna"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText(tx.ChatModelOneLevel()) || !tt.HasText("GPT-6-Luna") {
		t.Fatalf("card %q", tt.Texts())
	}
	chatPickerClose(t, tt)
	if got := chatActed(actions, DoChatModelChoose); len(got) != 2 || got[1].ID != "gpt-6-luna" || got[1].Name != proto.ChatEffortMedium {
		t.Fatalf("actions %v", got)
	}
	p.AgentModel = ChatModelState{ID: "gpt-6-luna", Effort: proto.ChatEffortMedium}
	tt.Frame()
	chatPickerOpen(t, tt)
	if tt.HasText(tx.ChatEffortUltra()) || !tt.HasText(tx.ChatModelOneLevel()) || !tt.HasText(tx.ChatModelChange()) {
		t.Fatalf("options %q", tt.Texts())
	}
}

func TestChatModelOfIDWithoutProvider(t *testing.T) {
	for id, want := range map[string]string{
		"openai/gpt-6.2-sol-ultrafast":         "gpt-6.2-sol-ultrafast",
		"openrouter/anthropic/claude-opus-5-5": "Opus 5.5",
		"openrouter/meta/llama-5":              "meta/llama-5",
		"gpt-6-astra":                          "gpt-6-astra",
		"claude-opus-5-5":                      "Opus 5.5",
		"local/":                               "local/",
	} {
		if got := chatModelOfID(id); got != want {
			t.Errorf("%s: %q, want %q", id, got, want)
		}
	}
}

func TestChatModelGroups(t *testing.T) {
	options := []proto.ChatModelOption{{ID: "openai/a", Name: "A"}, {ID: "anthropic/b", Name: "B"}, {ID: "openai/c", Name: "Sol Fast"},
		{ID: "openrouter/meta/llama", Name: "Llama"}}
	groups, many := chatModelGroups(options, true, "")
	if !many || len(groups) != 3 || groups[0].provider != "openai" || len(groups[0].options) != 2 || groups[2].provider != "openrouter" {
		t.Fatalf("groups %+v many %v", groups, many)
	}
	// Narrowed to one provider, the catalog still has several: the group keeps its name.
	if groups, many := chatModelGroups(options, true, "FAST sol"); !many || len(groups) != 1 || groups[0].options[0].ID != "openai/c" {
		t.Fatalf("search %+v many %v", groups, many)
	}
	if groups, _ := chatModelGroups(options, true, "meta/ll"); len(groups) != 1 || groups[0].options[0].Name != "Llama" {
		t.Fatalf("by id %+v", groups)
	}
	if groups, _ := chatModelGroups(options, true, "nothing"); len(groups) != 0 {
		t.Fatalf("no match %+v", groups)
	}
	if _, many := chatModelGroups(options[:1], true, ""); many {
		t.Fatal("one provider grouped")
	}
	// An id with no provider is in a group of none, not one of its own.
	if groups, many := chatModelGroups([]proto.ChatModelOption{{ID: "local/a"}, {ID: "plain"}}, true, ""); !many || groups[1].provider != "" {
		t.Fatalf("no provider %+v", groups)
	}
	if groups, many := chatModelGroups([]proto.ChatModelOption{{ID: "gpt-6.2"}, {ID: "provider/gpt-6.1"}}, false, ""); many || len(groups) != 1 || groups[0].provider != "" {
		t.Fatalf("Codex %+v many %v", groups, many)
	}
}

// TestChatModelGroupsAndSearch: a live catalog of several providers shows them as
// groups, the rows by their names alone; a long one has a search field holding the
// keyboard, every word matched in names and ids, Enter taking the first match that is
// a change (ADR-0081).
func TestChatModelGroupsAndSearch(t *testing.T) {
	tx := locales.In("en")
	options := []proto.ChatModelOption{
		{ID: "openai/gpt-6.2-sol-ultrafast", Name: "GPT-6.2 Sol Ultrafast", Efforts: []string{"low", "medium", "high"}},
		{ID: "openai/gpt-6.2-sol", Name: "GPT-6.2 Sol"},
		{ID: "openai/gpt-6.2-sol-fast", Name: "GPT-6.2 Sol Fast"},
		{ID: "openai/gpt-6.2-astra", Name: "GPT-6.2 Astra"},
		{ID: "anthropic/claude-opus-5-5", Name: "Claude Opus 5.5"},
		{ID: "anthropic/claude-sonnet-5-5", Name: "Claude Sonnet 5.5"},
		{ID: "openrouter/deepseek/deepseek-v4", Name: "DeepSeek V4"},
		{ID: "openrouter/qwen/qwen-4-coder", Name: "Qwen 4 Coder"},
		{ID: "openai/gpt-6.2-astra-fast", Name: "GPT-6.2 Astra Fast"},
	}
	tt, m, actions := chatRun(t, func(m *Model) {
		chatIdle(m)
		p := m.Chats[m.Shown]
		p.Agent, p.Draft = proto.AgentOpenCode, "Check the migration plan"
		p.AgentModel = ChatModelState{ID: options[0].ID, Name: options[0].Name, Effort: "high"}
		p.ModelOptions = options
	})
	shot := func(name string) {
		if os.Getenv("PHROURA_SHOTS") != "" {
			tt.SetLocale("zh-Hans")
			tt.Frame()
			uitest.Save(t, tt, name)
			tt.SetLocale("en")
			tt.Frame()
		}
	}
	chatPickerOpen(t, tt)
	chatPickModels(t, tt, "GPT-6.2 Sol Ultrafast")
	shot("opencode-chat-model-groups")
	if !tt.HasText("openai") || !tt.HasText("anthropic") || !tt.HasText("openrouter") || tt.HasText("openai/gpt-6.2-sol") {
		t.Fatalf("groups show %q", tt.Texts())
	}
	if !tt.Focused(tx.ChatModelSearch()) {
		t.Fatal("the search field does not hold the keyboard")
	}
	tt.Type("sol fast")
	tt.Frame()
	shot("opencode-chat-model-search")
	if tt.HasText("GPT-6.2 Astra") || tt.HasText("anthropic") || !tt.HasText("GPT-6.2 Sol Fast") || !tt.HasText("GPT-6.2 Sol Ultrafast") {
		t.Fatalf("search shows %q", tt.Texts())
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	p := m.Chats[m.Shown]
	if !tt.HasText(tx.ChatModelOneLevel()) || len(chatActed(actions, DoChatModelChoose)) != 0 {
		t.Fatalf("Enter in the search left %q", tt.Texts())
	}
	// Back on the card, Enter closes the picker: the model goes.
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Frame()
	if got := chatActed(actions, DoChatModelChoose); len(got) != 1 || got[0].ID != "openai/gpt-6.2-sol-fast" || got[0].Name != "" || p.Draft != "Check the migration plan" {
		t.Fatalf("Enter chose %+v", got)
	}
	// The keyboard goes back to where it was as the picker opened: the button the
	// click opening it focused.
	tt.Frame()
	if tt.Focused(tx.ChatModelSearch()) || !tt.Focused(tx.ChatModelPicker()) {
		t.Fatal("the keyboard did not go back")
	}
	// Opened again, the field is empty; a query matching nothing says so.
	chatPickerOpen(t, tt)
	chatPickModels(t, tt, "GPT-6.2 Sol Ultrafast")
	if !tt.HasText("Claude Opus 5.5") {
		t.Fatalf("the search outlived the picker: %q", tt.Texts())
	}
	tt.Type("nothing like it")
	tt.Frame()
	if !tt.HasText(tx.ChatModelNoMatch()) {
		t.Fatalf("no match shows %q", tt.Texts())
	}
}

// TestChatPickerSpeed: Claude's fast mode is a switch of its own, sent as /fast on
// or off; Codex's speed is a row of the model's service tiers under its levels, a
// choice keeping the model and its level (ADR-0103). The button says a speed that
// isn't Standard.
func TestChatPickerSpeed(t *testing.T) {
	tx := locales.In("en")
	t.Run("claude", func(t *testing.T) {
		tt, m, actions := chatRun(t, chatIdle)
		p := m.Chats[m.Shown]
		chatPickerOpen(t, tt)
		if err := tt.Click(tx.ChatFast()); err != nil {
			t.Fatalf("%v in %q", err, tt.Texts())
		}
		tt.Frame()
		if !tt.HasText(tx.ChatPickerRateNote() + " · " + tx.ChatPickerOnClose()) {
			t.Fatalf("hint: %q", tt.Texts())
		}
		chatPickerClose(t, tt)
		if got := chatActed(actions, DoChatCommand); len(got) != 1 || !slices.Equal(*got[0].Commands, []string{proto.ChatFastOn}) || p.pickerOpen {
			t.Fatalf("commands %+v, open %v", got, p.pickerOpen)
		}
		p.AgentModel.Speed = "fast"
		tt.Frame()
		if !tt.HasText("Opus 5.5 · " + tx.ChatEffortHigh() + " · " + tx.ChatSpeedFast()) {
			t.Fatalf("button: %q", tt.Texts())
		}
		chatPickerOpen(t, tt)
		if os.Getenv("PHROURA_SHOTS") != "" {
			tt.SetLocale("zh-Hans")
			tt.Frame()
			uitest.Save(t, tt, "claude-chat-model-picker-fast")
			tt.SetLocale("en")
			tt.Frame()
		}
		if err := tt.Click(tx.ChatFast()); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		chatPickerClose(t, tt)
		if got := chatActed(actions, DoChatCommand); len(got) != 2 || !slices.Equal(*got[1].Commands, []string{proto.ChatFastOff}) {
			t.Fatalf("commands %+v", got)
		}
	})
	t.Run("codex", func(t *testing.T) {
		tt, m, actions := chatRun(t, func(m *Model) {
			chatIdle(m)
			p := m.Chats[m.Shown]
			p.Agent = proto.AgentCodex
			p.AgentModel = ChatModelState{ID: "gpt-6.2-sol", Effort: proto.ChatEffortHigh, Speed: "priority"}
			p.ModelOptions = []proto.ChatModelOption{
				{ID: "gpt-6.2-sol", Name: "GPT-6.2-Sol", DefaultEffort: proto.ChatEffortMedium,
					Efforts: []string{proto.ChatEffortLow, proto.ChatEffortMedium, proto.ChatEffortHigh, proto.ChatEffortXHigh}, Tiers: []string{"priority", "ultrafast"}},
				{ID: "gpt-6.1-sol", Name: "GPT-6.1-Sol", DefaultEffort: proto.ChatEffortMedium,
					Efforts: []string{proto.ChatEffortMedium, proto.ChatEffortHigh}, Tiers: []string{"priority", "flex"}},
				{ID: "gpt-6-luna", Name: "GPT-6-Luna", DefaultEffort: proto.ChatEffortMedium, Efforts: []string{proto.ChatEffortMedium}},
			}
		})
		p := m.Chats[m.Shown]
		if !tt.HasText("GPT-6.2-Sol · " + tx.ChatEffortHigh() + " · " + tx.ChatSpeedFast()) {
			t.Fatalf("button: %q", tt.Texts())
		}
		chatPickerOpen(t, tt)
		if os.Getenv("PHROURA_SHOTS") != "" {
			tt.SetLocale("zh-Hans")
			tt.Frame()
			uitest.Save(t, tt, "codex-chat-model-picker-speed")
			tt.SetLocale("en")
			tt.Frame()
		}
		if !tt.HasText(tx.ChatSpeedStandard()) || !tt.HasText(tx.ChatSpeedUltrafast()) {
			t.Fatalf("speeds missing in %q", tt.Texts())
		}
		if err := tt.Click(tx.ChatSpeedUltrafast()); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		chatPickerClose(t, tt)
		if got := chatActed(actions, DoChatModelChoose); len(got) != 1 || got[0].ID != "gpt-6.2-sol" || got[0].Name != proto.ChatEffortHigh ||
			got[0].Speed != "ultrafast" {
			t.Fatalf("actions %+v", got)
		}
		// A model with Fast alone offers it and Standard; Flex is never offered.
		p.AgentModel = ChatModelState{ID: "gpt-6.1-sol", Effort: proto.ChatEffortHigh, Speed: "standard"}
		tt.Frame()
		if tt.HasText("GPT-6.1-Sol · " + tx.ChatEffortHigh() + " · " + tx.ChatSpeedStandard()) {
			t.Fatalf("the button says Standard: %q", tt.Texts())
		}
		chatPickerOpen(t, tt)
		if texts := tt.Texts(); !slices.Contains(texts, tx.ChatSpeedFast()) || slices.Contains(texts, tx.ChatSpeedUltrafast()) || tt.HasText("flex") {
			t.Fatalf("speeds %q", tt.Texts())
		}
		if err := tt.Click(tx.ChatSpeedFast()); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		chatPickerClose(t, tt)
		if got := chatActed(actions, DoChatModelChoose); len(got) != 2 || got[1].ID != "gpt-6.1-sol" || got[1].Speed != "priority" {
			t.Fatalf("actions %+v", got)
		}
		// A model of no tiers has no speeds.
		p.AgentModel = ChatModelState{ID: "gpt-6-luna", Effort: proto.ChatEffortMedium}
		tt.Frame()
		chatPickerOpen(t, tt)
		if tt.HasText(tx.ChatSpeedStandard()) {
			t.Fatalf("speeds for a model of no tiers: %q", tt.Texts())
		}
	})
}

// TestChatToolbarButtonsKeepTheirLook: the model's button and the send button stay
// themselves as the hint to fill in Claude's suggestion comes and goes before them.
// Unkeyed, each took the state of the button that had stood at its place among the
// bar's children: the model's button that of the send button, fading from its dark
// fill, and the send button that of the model's, fading into its own.
func TestChatToolbarButtonsKeepTheirLook(t *testing.T) {
	tx := locales.In("en")
	tt, m, _ := chatRunWith(t, chatIdle, uitest.Animated())
	tt.Advance(time.Second)
	tt.Frame()
	p := m.Chats[m.Shown]
	if !p.chatSpec().ChatModel {
		t.Fatalf("the fixture's %s has no model button", p.Agent)
	}
	// Over each button's middle, above what it shows: nothing drawn but its fill.
	look := func(label string) color.RGBA {
		t.Helper()
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("no %q in %q", label, tt.Texts())
		}
		return tt.Image().RGBAAt(int(r.X+r.W/2), int(r.Y)+3)
	}
	buttons := []string{tx.ChatModelPicker(), tx.ChatSend()}
	near := func(a, b color.RGBA) bool {
		d := func(x, y uint8) bool { return x+3 >= y && y+3 >= x }
		return d(a.R, b.R) && d(a.G, b.G) && d(a.B, b.B)
	}
	for _, step := range []struct {
		name       string
		suggestion string
	}{{"the hint comes", "keep the filter in the URL too"}, {"the hint goes", ""}} {
		was := map[string]color.RGBA{}
		for _, b := range buttons {
			was[b] = look(b)
		}
		p.SetSuggestion(step.suggestion)
		tt.Frame()
		if tt.HasText(tx.ChatSuggestionFill()) != (step.suggestion != "") {
			t.Fatalf("%s: the hint isn't as set: %q", step.name, tt.Texts())
		}
		for _, b := range buttons {
			if got := look(b); !near(got, was[b]) {
				t.Errorf("%s: %q is %v the frame after, was %v", step.name, b, got, was[b])
			}
		}
		tt.Advance(time.Second)
		tt.Frame()
	}
}
