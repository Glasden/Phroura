package view

import (
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/proto"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/uitest"
	"phroura/internal/ui/widget"
)

// chatPopCommandsFixture is a pane's list as chat.commands gives it: Claude's built-ins,
// a project skill, a plugin's, and for Codex a $ skill.
func chatPopCommandsFixture() []proto.ChatCommand {
	b := proto.ChatSourceBuiltin
	return []proto.ChatCommand{
		{Name: "clear", Kind: proto.ChatCommandRun, Description: "Clear conversation history and free up context", Source: b, Running: proto.ChatCommandQueued},
		{Name: "compact", Kind: proto.ChatCommandRun, Hint: "<instructions>", Description: "Clear conversation history but keep a summary in context", Source: b, Running: proto.ChatCommandQueued},
		{Name: "config", Kind: proto.ChatCommandPanel, Description: "Open config panel", Source: b, Running: proto.ChatCommandNow},
		{Name: "context", Kind: proto.ChatCommandRun, Description: "Visualize current context usage as a colored grid", Source: b, Running: proto.ChatCommandNow},
		{Name: "copy", Kind: proto.ChatCommandRun, Description: "Copy Claude's last response to clipboard", Source: b, Running: proto.ChatCommandNow},
		{Name: "model", Kind: proto.ChatCommandPanel, ArgKind: proto.ChatCommandRun, Picker: proto.ChatPickerModel, Hint: "[model]", Description: "Set the AI model for Claude Code", Source: b, Running: proto.ChatCommandNow},
		{Name: "status", Kind: proto.ChatCommandPanel, Description: "Show Claude Code status including version, model, account and connectivity", Source: b, Running: proto.ChatCommandNow},
		{Name: "diff", Kind: proto.ChatCommandView, Description: "View uncommitted changes", Source: b, Running: proto.ChatCommandNow},
		{Name: "demo", Kind: proto.ChatCommandPrompt, Hint: "[topic]", Description: "Walk through the demo flow\nstep by step", Source: proto.ChatSourceProject, Running: proto.ChatCommandQueued},
		{Name: "s44probe:plugskill", Kind: proto.ChatCommandPrompt, Description: "S44 plugin skill", Source: proto.ChatSourcePlugin, Plugin: "s44probe", Running: proto.ChatCommandQueued},
		{Name: "demo", Prefix: proto.ChatSkillPrefix, Kind: proto.ChatCommandPrompt, Description: "Demo skill", Source: proto.ChatSourceProject, Running: proto.ChatCommandQueued},
	}
}

// chatPopRun is chatRun with the agent idle and the pane's list read, the box holding
// the keyboard.
func chatPopRun(t *testing.T, agent string, edit func(m *Model)) (*ui.Tester, *Model, *[]Action) {
	t.Helper()
	tt, m, actions := chatRun(t, func(m *Model) {
		chatIdle(m)
		p := m.Chats[m.Shown]
		p.Agent = agent
		p.Commands = ChatCommandList{Read: true, Result: proto.ChatCommandsResult{Commands: chatPopCommandsFixture(), Complete: true}}
		if edit != nil {
			edit(m)
		}
	})
	tx := locales.In("en")
	if !tt.Focused(tx.ChatComposer()) {
		tt.Click(tx.ChatComposer())
		tt.Frame()
	}
	return tt, m, actions
}

func TestChatPopTokenAt(t *testing.T) {
	claude, _ := proto.LookupAgent(proto.AgentClaude)
	codex, _ := proto.LookupAgent(proto.AgentCodex)
	pi, _ := proto.LookupAgent(proto.AgentPi)
	for _, tc := range []struct {
		name  string
		spec  proto.AgentSpec
		text  string
		caret int
		want  chatPopToken
	}{
		{"slash", claude, "/co", 3, chatPopToken{chatPopCommand, 0, 3, "co"}},
		{"slash after spaces", claude, "  /co", 5, chatPopToken{chatPopCommand, 2, 5, "co"}},
		{"slash mid word", claude, "/compact foo", 4, chatPopToken{chatPopCommand, 0, 8, "com"}},
		{"slash bare", claude, "/", 1, chatPopToken{chatPopCommand, 0, 1, ""}},
		{"slash past the word", claude, "/compact foo", 12, chatPopToken{}},
		{"slash after the space", claude, "/compact ", 9, chatPopToken{}},
		{"slash not first", claude, "see /co", 7, chatPopToken{}},
		{"a path", claude, "/usr/bin", 8, chatPopToken{}},
		{"before the trigger", claude, "/co", 0, chatPopToken{}},
		{"no commands", pi, "/co", 3, chatPopToken{}},
		{"skill", codex, "use $de now", 7, chatPopToken{chatPopSkill, 4, 7, "de"}},
		{"no skill prefix", claude, "use $de", 7, chatPopToken{}},
		{"mail", claude, "me@host", 7, chatPopToken{}},
		{"file", claude, "look at @src/a", 14, chatPopToken{chatPopFile, 8, 14, "src/a"}},
		{"file quoted", claude, "@\"my d", 4, chatPopToken{chatPopFile, 0, 4, "my"}},
		{"file codex", codex, "@", 1, chatPopToken{chatPopFile, 0, 1, ""}},
		{"file runes", claude, "看 @文件", 5, chatPopToken{chatPopFile, 2, 5, "文件"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := chatPopTokenAt(tc.spec, tc.text, tc.caret); got != tc.want {
				t.Errorf("%+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestChatPopContAt(t *testing.T) {
	cont := chatPopCont{start: 4, prefix: "src/"}
	for _, tc := range []struct {
		text  string
		caret int
		want  chatPopToken
	}{
		{"see src/", 8, chatPopToken{chatPopFile, 4, 8, "src/"}},
		{"see src/ap x", 10, chatPopToken{chatPopFile, 4, 10, "src/ap"}},
		{"see src", 7, chatPopToken{}},
		{"see src/ap x", 12, chatPopToken{}},
		{"seesrc/", 7, chatPopToken{}},
	} {
		if got := chatPopContAt(tc.text, tc.caret, cont); got != tc.want {
			t.Errorf("%q at %d: %+v, want %+v", tc.text, tc.caret, got, tc.want)
		}
	}
}

func TestChatPopCommandsRank(t *testing.T) {
	list := chatPopCommandsFixture()
	names := func(es []chatPopEntry) []string {
		var out []string
		for _, e := range es {
			out = append(out, e.cmd.Prefix+e.cmd.Name)
		}
		return out
	}
	for _, tc := range []struct {
		kind  chatPopKind
		query string
		want  []string
	}{
		{chatPopCommand, "co", []string{"compact", "config", "context", "copy"}},
		{chatPopCommand, "CO", []string{"compact", "config", "context", "copy"}},
		{chatPopCommand, "plug", []string{"s44probe:plugskill"}},
		{chatPopCommand, "demo", []string{"demo"}},
		{chatPopCommand, "cnt", []string{"context"}},
		{chatPopCommand, "zzz", nil},
		{chatPopSkill, "", []string{"$demo"}},
		{chatPopSkill, "HOME", nil},
	} {
		if got := names(chatPopCommands(list, tc.kind, tc.query)); !slices.Equal(got, tc.want) {
			t.Errorf("%d %q: %q, want %q", tc.kind, tc.query, got, tc.want)
		}
	}
	// The name as typed comes first, its start next, then a word's start inside it.
	list = []proto.ChatCommand{{Name: "precompact"}, {Name: "compact-all"}, {Name: "x-compact"}, {Name: "compact"}}
	if got := names(chatPopCommands(list, chatPopCommand, "compact")); !slices.Equal(got, []string{"compact", "compact-all", "x-compact", "precompact"}) {
		t.Errorf("rank: %q", got)
	}
	if e := chatPopCommands(list, chatPopCommand, "compact"); !slices.Equal(e[2].match, []int{2, 3, 4, 5, 6, 7, 8}) {
		t.Errorf("match of x-compact: %v", e[2].match)
	}
}

// TestChatPopInsertsAndNeverSends: / opens the popup over the box, which asks for the
// list; Enter puts the chosen command in with a space after it, sending nothing, and
// what is typed next goes after it. The keyboard stays in the box throughout.
func TestChatPopInsertsAndNeverSends(t *testing.T) {
	tx := locales.In("en")
	for _, key := range []ui.Key{ui.KeyEnter, ui.KeyTab} {
		tt, m, actions := chatPopRun(t, proto.AgentClaude, nil)
		p := m.Chats[m.Shown]
		tt.Type("/con")
		tt.Frame()
		tt.Frame()
		if _, ok := tt.Find(tx.ChatPop()); !ok {
			t.Fatalf("no popup in %q", tt.Texts())
		}
		if len(chatActed(actions, DoChatCommands)) != 1 {
			t.Fatalf("asked for the list %d times", len(chatActed(actions, DoChatCommands)))
		}
		if !tt.Focused(tx.ChatComposer()) {
			t.Fatal("the popup took the keyboard")
		}
		// config, then context: Down goes to the second, Up and Down again wrap.
		tt.Key(0, ui.KeyDown)
		tt.Key(0, ui.KeyDown)
		tt.Key(0, ui.KeyUp)
		tt.Frame()
		tt.Key(0, key)
		tt.Frame()
		tt.Frame()
		if p.Draft != "/context " {
			t.Fatalf("%v: the box holds %q", key, p.Draft)
		}
		if len(chatActed(actions, DoChatSend)) != 0 {
			t.Fatalf("%v sent", key)
		}
	}
	tt, m, actions := chatPopRun(t, proto.AgentClaude, nil)
	p := m.Chats[m.Shown]
	tt.Type("/comp")
	tt.Frame()
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Frame()
	if p.Draft != "/compact " {
		t.Fatalf("the box holds %q", p.Draft)
	}
	if got := chatActed(actions, DoChatSend); len(got) != 0 {
		t.Fatalf("Enter sent %+v", got)
	}
	if _, ok := tt.Find(tx.ChatPop()); ok {
		t.Error("the popup stayed past the space")
	}
	if !tt.Focused(tx.ChatComposer()) {
		t.Fatal("the keyboard left the box")
	}
	tt.Type("keep the plan")
	tt.Frame()
	if p.Draft != "/compact keep the plan" {
		t.Fatalf("typed after the insert: %q", p.Draft)
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if got := chatActed(actions, DoChatSend); len(got) != 1 || got[0].Name != "/compact keep the plan" {
		t.Fatalf("with the popup gone Enter sends: %+v", got)
	}
}

// TestChatPopAsksAgain: the list the app forgets while the popup shows (the pane's
// agent changed) is asked for again, no sooner than ChatCommandsRefreshMs after the
// last ask; one the server says it refreshes, too. A word asks once.
func TestChatPopAsksAgain(t *testing.T) {
	tt, m, actions := chatPopRun(t, proto.AgentClaude, nil)
	p := m.Chats[m.Shown]
	tt.Type("/c")
	tt.Frame()
	tt.Type("o")
	tt.Frame()
	tt.Frame()
	if n := len(chatActed(actions, DoChatCommands)); n != 1 {
		t.Fatalf("asked %d times for one word", n)
	}
	p.Commands = ChatCommandList{}
	tt.Frame()
	if n := len(chatActed(actions, DoChatCommands)); n != 1 {
		t.Fatalf("asked again at once: %d", n)
	}
	tt.Advance(time.Duration(proto.ChatCommandsRefreshMs)*time.Millisecond + 100*time.Millisecond)
	tt.Frame()
	tt.Frame()
	if n := len(chatActed(actions, DoChatCommands)); n != 2 {
		t.Fatalf("the forgotten list asked %d times", n)
	}
	p.Commands = ChatCommandList{Read: true, At: tt.Now(), Result: proto.ChatCommandsResult{Commands: chatPopCommandsFixture(), Refreshing: true}}
	tt.Frame()
	tt.Advance(time.Duration(proto.ChatCommandsRefreshMs)*time.Millisecond + 100*time.Millisecond)
	tt.Frame()
	tt.Frame()
	if n := len(chatActed(actions, DoChatCommands)); n != 3 {
		t.Fatalf("a refreshing list asked %d times", n)
	}
}

// TestChatPopPanelInsertsNothing: a panel's command, and one that only draws in the
// terminal, show dimmed; choosing one writes nothing and the status line says so.
func TestChatPopPanelInsertsNothing(t *testing.T) {
	tx := locales.In("en")
	for _, tc := range []struct{ typed, say string }{
		{"/stat", tx.ChatPopForTerminal("/status")},
		{"/dif", tx.ChatPopForTerminalView("/diff")},
	} {
		tt, m, actions := chatPopRun(t, proto.AgentClaude, nil)
		p := m.Chats[m.Shown]
		tt.Type(tc.typed)
		tt.Frame()
		tt.Frame()
		tt.Key(0, ui.KeyEnter)
		tt.Frame()
		tt.Frame()
		if p.Draft != tc.typed {
			t.Errorf("%s: the box holds %q", tc.typed, p.Draft)
		}
		if !tt.HasText(tc.say) {
			t.Errorf("%s: the status line doesn't say %q: %q", tc.typed, tc.say, tt.Texts())
		}
		if len(chatActed(actions, DoChatSend)) != 0 {
			t.Errorf("%s: sent", tc.typed)
		}
		if _, ok := tt.Find(tx.ChatPop()); ok {
			t.Errorf("%s: the popup stayed", tc.typed)
		}
		tt.Advance(chatPopNoteFor + time.Second)
		tt.Frame()
		if tt.HasText(tc.say) {
			t.Errorf("%s: the note stayed", tc.typed)
		}
	}
}

// TestChatPopPickerCommand: choosing /model opens the Chat's picker, as /model sent
// does, and takes the word out of the box.
func TestChatPopPickerCommand(t *testing.T) {
	tt, m, actions := chatPopRun(t, proto.AgentClaude, nil)
	p := m.Chats[m.Shown]
	tt.Type("/mod")
	tt.Frame()
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if p.Draft != "" || !p.pickerOpen {
		t.Fatalf("box %q, picker open %v", p.Draft, p.pickerOpen)
	}
	if len(chatActed(actions, DoChatSend)) != 0 {
		t.Fatal("sent")
	}
}

// TestChatPopEscape: Escape closes the popup and leaves the text; typing on in the
// word keeps it closed, a new word opens it again.
func TestChatPopEscape(t *testing.T) {
	tx := locales.In("en")
	tt, m, actions := chatPopRun(t, proto.AgentClaude, nil)
	p := m.Chats[m.Shown]
	tt.Type("/co")
	tt.Frame()
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if _, ok := tt.Find(tx.ChatPop()); ok || p.Draft != "/co" {
		t.Fatalf("after Escape: popup %v, box %q", ok, p.Draft)
	}
	tt.Type("m")
	tt.Frame()
	if _, ok := tt.Find(tx.ChatPop()); ok {
		t.Fatal("the popup came back in the word Escape closed")
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if got := chatActed(actions, DoChatSend); len(got) != 1 || got[0].Name != "/com" {
		t.Fatalf("Enter with the popup closed: %+v", got)
	}
	p.Draft = ""
	tt.Frame()
	tt.Type("/")
	tt.Frame()
	tt.Frame()
	if _, ok := tt.Find(tx.ChatPop()); !ok {
		t.Fatal("a new / opened nothing")
	}
}

// TestChatPopNoMatchSends: with nothing to choose, Enter sends what was typed, as it
// would with no popup: Claude says of an unknown command itself.
func TestChatPopNoMatchSends(t *testing.T) {
	tx := locales.In("en")
	tt, _, actions := chatPopRun(t, proto.AgentClaude, nil)
	tt.Type("/zzz")
	tt.Frame()
	tt.Frame()
	if !tt.HasText(tx.ChatPopNoCommands()) {
		t.Fatalf("no line for no match in %q", tt.Texts())
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if got := chatActed(actions, DoChatSend); len(got) != 1 || got[0].Name != "/zzz" {
		t.Fatalf("sent %+v", got)
	}
}

// TestChatPopCodexSkills: Codex's / lists its commands only, $ its skills; a $ with no
// skill to offer shows nothing.
func TestChatPopCodexSkills(t *testing.T) {
	tx := locales.In("en")
	tt, m, _ := chatPopRun(t, proto.AgentCodex, func(m *Model) {
		m.Chats[m.Shown].Commands.Result.Commands = []proto.ChatCommand{
			{Name: "review", Kind: proto.ChatCommandRun, Source: proto.ChatSourceBuiltin},
			{Name: "demo", Prefix: proto.ChatSkillPrefix, Kind: proto.ChatCommandPrompt, Source: proto.ChatSourceProject},
		}
	})
	p := m.Chats[m.Shown]
	tt.Type("/de")
	tt.Frame()
	tt.Frame()
	if !tt.HasText(tx.ChatPopNoCommands()) {
		t.Fatalf("Codex's / listed a skill: %q", tt.Texts())
	}
	p.Draft = ""
	tt.Frame()
	tt.Type("use $HOME")
	tt.Frame()
	tt.Frame()
	if _, ok := tt.Find(tx.ChatPop()); ok {
		t.Fatal("a $ with no skill opened the popup")
	}
	p.Draft = ""
	tt.Frame()
	tt.Type("use $d")
	tt.Frame()
	tt.Frame()
	tt.Key(0, ui.KeyTab)
	tt.Frame()
	tt.Frame()
	if p.Draft != "use $demo " {
		t.Fatalf("the box holds %q", p.Draft)
	}
}

// TestChatPopNeedsThePlugin: Claude without Phroura's plugin has no list: the popup's
// one row opens Claude's settings.
func TestChatPopNeedsThePlugin(t *testing.T) {
	tx := locales.In("en")
	tt, m, actions := chatPopRun(t, proto.AgentClaude, func(m *Model) {
		m.Chats[m.Shown].Commands = ChatCommandList{Read: true, Result: proto.ChatCommandsResult{Missing: proto.ChatCommandsMissingPlugin}}
	})
	tt.Type("/")
	tt.Frame()
	tt.Frame()
	if !tt.HasText(tx.ChatPopNeedPlugin()) {
		t.Fatalf("no plugin row in %q", tt.Texts())
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Frame()
	if m.Page != PageSettings {
		t.Fatalf("page %v", m.Page)
	}
	if len(chatActed(actions, DoChatSend)) != 0 {
		t.Fatal("sent")
	}
}

// TestChatPopFiles: @ asks for files once the query has stood 100 ms; a file goes in as
// the agent reads it, a directory keeps the popup going into it, an image becomes an
// attachment.
func TestChatPopFiles(t *testing.T) {
	tx := locales.In("en")
	files := func(q string, fs ...proto.ChatFile) ChatFileList {
		return ChatFileList{Query: q, Read: true, Root: "/home/u/atlas/web", Files: fs, Complete: true}
	}
	for _, tc := range []struct {
		agent, want string
	}{
		{proto.AgentClaude, "look at @src/app.go "},
		{proto.AgentCodex, "look at src/app.go "},
	} {
		tt, m, actions := chatPopRun(t, tc.agent, nil)
		p := m.Chats[m.Shown]
		tt.Type("look at @sr")
		tt.Frame()
		tt.Frame()
		if got := chatActed(actions, DoChatFiles); len(got) != 0 {
			t.Fatalf("%s: asked at once: %+v", tc.agent, got)
		}
		if !tt.HasText(tx.ChatPopLoading()) {
			t.Fatalf("%s: no loading line in %q", tc.agent, tt.Texts())
		}
		tt.Advance(150 * time.Millisecond)
		tt.Frame()
		tt.Frame()
		if got := chatActed(actions, DoChatFiles); len(got) != 1 || got[0].Name != "sr" {
			t.Fatalf("%s: asked %+v", tc.agent, got)
		}
		p.Files = files("sr", proto.ChatFile{Path: "src/app.go", Match: []int{0, 1}}, proto.ChatFile{Path: "src/", Dir: true, Match: []int{0, 1}})
		tt.Frame()
		tt.Frame()
		if !tt.HasText("app.go") {
			t.Fatalf("%s: no file row in %q", tc.agent, tt.Texts())
		}
		tt.Key(0, ui.KeyTab)
		tt.Frame()
		tt.Frame()
		if p.Draft != tc.want {
			t.Fatalf("%s: the box holds %q", tc.agent, p.Draft)
		}
	}
	// A directory: the popup goes on with what is under it. Claude's @ stays; Codex
	// reads bare paths, and the word goes on as a query with none (ADR-0131 §4).
	for _, tc := range []struct{ agent, dir, query, file string }{
		{proto.AgentClaude, "@src/", "src/", "@src/app.go "},
		{proto.AgentCodex, "src/", "src/", "src/app.go "},
	} {
		tt, m, actions := chatPopRun(t, tc.agent, func(m *Model) {
			m.Chats[m.Shown].Files = files("", proto.ChatFile{Path: "src/", Dir: true})
		})
		p := m.Chats[m.Shown]
		tt.Type("@")
		tt.Frame()
		tt.Frame()
		tt.Key(0, ui.KeyEnter)
		tt.Frame()
		tt.Frame()
		if p.Draft != tc.dir {
			t.Fatalf("%s: a directory put %q", tc.agent, p.Draft)
		}
		tt.Advance(150 * time.Millisecond)
		tt.Frame()
		tt.Frame()
		if got := chatActed(actions, DoChatFiles); len(got) == 0 || got[len(got)-1].Name != tc.query {
			t.Fatalf("%s: asked %+v", tc.agent, got)
		}
		p.Files = files(tc.query, proto.ChatFile{Path: "src/app.go"})
		tt.Frame()
		tt.Key(0, ui.KeyEnter)
		tt.Frame()
		tt.Frame()
		if p.Draft != tc.file {
			t.Fatalf("%s: the file put %q", tc.agent, p.Draft)
		}
		if len(chatActed(actions, DoChatSend)) != 0 {
			t.Fatalf("%s: sent", tc.agent)
		}
	}
	// An image: an attachment from the server, the word gone from the box.
	tt, m, actions := chatPopRun(t, proto.AgentClaude, func(m *Model) {
		m.Chats[m.Shown].Files = files("sh", proto.ChatFile{Path: "docs/shot.png", Match: []int{5, 6}})
	})
	p := m.Chats[m.Shown]
	tt.Type("see @sh")
	tt.Frame()
	tt.Frame()
	if !tt.HasText(tx.ChatPopAttach()) {
		t.Fatalf("no attachment word in %q", tt.Texts())
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Frame()
	if got := chatActed(actions, DoChatAttachServer); len(got) != 1 || got[0].Path != "/home/u/atlas/web/docs/shot.png" {
		t.Fatalf("attached %+v", got)
	}
	if p.Draft != "see " {
		t.Fatalf("the box holds %q", p.Draft)
	}
}

// TestChatPopClickKeepsTheKeyboard: a click on a row puts it in and gives the keyboard
// back to the box.
func TestChatPopClickKeepsTheKeyboard(t *testing.T) {
	tx := locales.In("en")
	tt, m, _ := chatPopRun(t, proto.AgentClaude, nil)
	p := m.Chats[m.Shown]
	tt.Type("/cl")
	tt.Frame()
	tt.Frame()
	if err := tt.Click("/clear"); err != nil {
		t.Fatalf("click: %v in %q", err, tt.Texts())
	}
	tt.Frame()
	tt.Frame()
	if p.Draft != "/clear " {
		t.Fatalf("the box holds %q", p.Draft)
	}
	if !tt.Focused(tx.ChatComposer()) {
		t.Fatal("the keyboard left the box")
	}
}

// chatPopScreens are the box's popup in docs/screens (ADR-0131): Claude's commands
// with the panels dimmed, Codex's files with an image to attach, and Claude without
// Phroura's plugin. The window of e2e_test.go shows them with the popup closed: it
// takes typing in the box.
var chatPopScreens = []screen{
	{name: "main-chat-pop", w: 1440, h: 900, model: chatPopModel(proto.AgentClaude, nil), act: chatPopType("/"),
		want: func(tx locales.Messages) []string { return []string{tx.ChatPop(), "/compact", tx.ChatPopTerminal()} }},
	{name: "main-chat-pop-files", w: 1440, h: 900, act: chatPopType("look at @app"),
		model: chatPopModel(proto.AgentCodex, func(p *ChatPane) {
			p.Files = ChatFileList{Query: "app", Read: true, Root: "/home/u/atlas/web", Complete: true, Files: []proto.ChatFile{
				{Path: "src/app.go", Match: []int{4, 5, 6}},
				{Path: "src/app/", Dir: true, Match: []int{4, 5, 6}},
				{Path: "web/src/components/app_test.go", Match: []int{19, 20, 21}},
				{Path: "docs/screens/app-dark.png", Match: []int{13, 14, 15}},
			}}
		}),
		want: func(tx locales.Messages) []string { return []string{tx.ChatPop(), "app.go", tx.ChatPopAttach()} }},
	{name: "main-chat-pop-plugin", w: 1440, h: 900, act: chatPopType("/"),
		model: chatPopModel(proto.AgentClaude, func(p *ChatPane) {
			p.Commands = ChatCommandList{Read: true, Result: proto.ChatCommandsResult{Missing: proto.ChatCommandsMissingPlugin}}
		}),
		want: func(tx locales.Messages) []string { return []string{tx.ChatPopNeedPlugin()} }},
}

// chatPopModel is chatModel with the agent idle and its list read, edit changing its
// pane.
func chatPopModel(agent string, edit func(p *ChatPane)) func(t testing.TB, l lang, now time.Time) *Model {
	return func(t testing.TB, l lang, now time.Time) *Model {
		m := chatModel(t, l, now)
		m.Groups = groups(l, widget.SessionIdle)
		p := m.Chats[m.Shown]
		p.Agent, p.Send = agent, ChatSendReady
		p.Commands = ChatCommandList{Read: true, Result: proto.ChatCommandsResult{Commands: chatPopCommandsFixture(), Complete: true}}
		if edit != nil {
			edit(p)
		}
		return m
	}
}

// chatPopType gives the box the keyboard, whatever the screen's language, and types
// s in it, the popup coming in.
func chatPopType(s string) func(tt *ui.Tester) {
	return func(tt *ui.Tester) {
		for _, env := range uitest.Envs {
			if tt.Click(locales.In(env.Locale).ChatComposer()) == nil {
				break
			}
		}
		tt.Frame()
		tt.Type(s)
		for range 3 {
			tt.Frame()
		}
		// Past the popup's way in.
		tt.Advance(time.Second)
		tt.Frame()
	}
}
