package view

import (
	"image/color"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/panes"
	"phroura/internal/proto"
	"phroura/internal/textsafe"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/theme/colorx"
	"phroura/internal/ui/uitest"
	"phroura/internal/ui/widget"
)

func chatTexts(p *ChatPane) []string {
	var out []string
	for _, it := range p.Items() {
		out = append(out, it.Text)
	}
	return out
}

// TestChatPaneTools: a result goes with its call wherever the two come from: a page of
// history can bring the result first (protocol §6.13).
func TestChatPaneTools(t *testing.T) {
	call := proto.ChatRow{Offset: 100, Kind: proto.ChatKindToolUse, ToolID: "a", Tool: "Bash", Text: "ls"}
	result := proto.ChatRow{Offset: 200, Kind: proto.ChatKindToolResult, ToolID: "a", Text: "file"}
	var p ChatPane
	p.Reset([]proto.ChatRow{result})
	if len(p.Items()) != 1 || p.Items()[0].Kind != proto.ChatKindToolResult {
		t.Fatalf("a result alone: %+v", p.Items())
	}
	p.Prepend([]proto.ChatRow{call})
	if len(p.Items()) != 1 || p.Items()[0].Kind != proto.ChatKindToolUse || p.Items()[0].Result == nil || p.Items()[0].Result.Text != "file" {
		t.Fatalf("after its call came: %+v", p.Items())
	}
	p.Append([]proto.ChatRow{{Offset: 300, Kind: proto.ChatKindToolUse, ToolID: "b", Tool: "Read"}})
	if p.Items()[1].Result != nil {
		t.Fatal("a call with no result yet has one")
	}
	p.Append([]proto.ChatRow{{Offset: 400, Kind: proto.ChatKindToolResult, ToolID: "b", Text: "done", Error: true}})
	if len(p.Items()) != 2 || p.Items()[1].Result == nil || !p.Items()[1].Result.Error {
		t.Fatalf("a result after its call: %+v", p.Items())
	}
	// With no ID nothing pairs, and an ID used twice pairs once.
	p.Reset([]proto.ChatRow{
		{Offset: 1, Kind: proto.ChatKindToolUse, Tool: "x"},
		{Offset: 2, Kind: proto.ChatKindToolResult, Text: "alone"},
		{Offset: 3, Kind: proto.ChatKindToolUse, ToolID: "c", Tool: "y"},
		{Offset: 4, Kind: proto.ChatKindToolResult, ToolID: "c", Text: "first"},
		{Offset: 5, Kind: proto.ChatKindToolResult, ToolID: "c", Text: "second"},
	})
	if len(p.Items()) != 4 {
		t.Fatalf("items: %+v", p.Items())
	}
}

// TestChatPaneSkipsWhatItDoesNotKnow: rows of a kind it doesn't know, and notices with
// nothing to say, are left out; a turnEnd stays, with or without its time, as it says
// that the turn ended (ADR-0026).
func TestChatPaneSkipsWhatItDoesNotKnow(t *testing.T) {
	var p ChatPane
	p.Reset([]proto.ChatRow{
		{Offset: 1, Kind: "fromTheFuture", Text: "x"},
		{Offset: 2, Kind: proto.ChatKindNotice, Notice: "fromTheFuture", Text: "x"},
		{Offset: 3, Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeInfo},
		{Offset: 4, Kind: proto.ChatKindUser, Text: "shown"},
		{Offset: 5, Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeTurnEnd},
	})
	var got []int64
	for _, it := range p.Items() {
		got = append(got, it.Offset)
	}
	if !slices.Equal(got, []int64{4, 5}) {
		t.Fatalf("items %v", got)
	}
	if len(p.Rows()) != 5 {
		t.Fatalf("rows %d", len(p.Rows()))
	}
}

// TestChatPaneCleansText: everything in a record is what an agent or a program wrote, and
// reaches the screen without what would change how it reads (§3.2 rule 7).
func TestChatPaneCleansText(t *testing.T) {
	var p ChatPane
	p.Reset([]proto.ChatRow{{Offset: 1, Kind: proto.ChatKindToolUse, ToolID: "a", Tool: "Ba\x1b[31msh‮", Summary: "a‮b\nc",
		Text: "safe‮ text\x1b]0;title\x07 here\r\n\tnext"}})
	it := p.Items()[0]
	for _, s := range []string{it.Tool, it.Summary, it.Text} {
		if strings.ContainsAny(s, "\x1b‮\r\x07") {
			t.Fatalf("still there: %q", s)
		}
	}
	if !strings.Contains(it.Text, "here\n\tnext") {
		t.Fatalf("lost its lines: %q", it.Text)
	}
}

// chatRun is a window showing a Chat, recording what it asks of the app.
func chatRun(t *testing.T, edit func(m *Model)) (*ui.Tester, *Model, *[]Action) {
	t.Helper()
	actions := &[]Action{}
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := labelTerminal(chatModel(t, "en", now))
		m.Do = func(a Action) {
			// As the app does: an image asked for is on its way from then, and its
			// tile asks no more (the user's images, ADR-0041, show in the fixture).
			if p := m.Chats[a.Session]; a.Kind == DoChatImage && a.Image != nil && p != nil {
				if p.Images == nil {
					p.Images = map[ChatImageKey]*ChatImage{}
				}
				p.Images[*a.Image] = &ChatImage{State: ChatImageLoading}
			}
			*actions = append(*actions, a)
		}
		if edit != nil {
			edit(m)
		}
		return m
	})
	tt.Frame()
	tt.Frame()
	return tt, m, actions
}

// chatIdle has the agent idle, nothing in the way of sending, as the app would say.
func chatIdle(m *Model) {
	m.Groups = groups("en", widget.SessionIdle)
	m.Chats[m.Shown].Send = ChatSendReady
}

// chatFocusList gives the list the keyboard by a click, as a reader would.
func chatFocusList(t *testing.T, tt *ui.Tester) {
	t.Helper()
	tx := locales.In("en")
	r, ok := tt.Find(tx.ChatList())
	if !ok {
		t.Fatalf("no list in %q", tt.Texts())
	}
	tt.ClickAt(r.X+4, r.Y+r.H/4)
	tt.Frame()
	if !tt.Focused(tx.ChatList()) {
		t.Fatal("a click didn't give the list the keyboard")
	}
}

func chatActed(actions *[]Action, kind ActionKind) []Action {
	var out []Action
	for _, a := range *actions {
		if a.Kind == kind {
			out = append(out, a)
		}
	}
	return out
}

// TestChatEntry: only for tmux and an agent with a record; the terminal stays one step
// away while it shows, as much as the Chat while it doesn't.
func TestChatEntry(t *testing.T) {
	tx := locales.In("en")
	for _, tc := range []struct {
		name string
		edit func(m *Model)
		want bool
	}{
		{"on", nil, true},
		{"on offer", func(m *Model) { m.Chats[m.Shown].On = false }, true},
		{"no agent told", func(m *Model) { m.Chats = nil }, false},
		{"another session's", func(m *Model) { m.Chats["ph-atlas-2"] = m.Chats[m.Shown]; delete(m.Chats, m.Shown) }, false},
		{"no tmux", func(m *Model) { m.NoTmux = true }, false},
		{"ended", func(m *Model) { m.Ended = map[string]bool{m.Shown: true} }, false},
		{"no slot", func(m *Model) { m.NoSlot = map[string]bool{m.Shown: true} }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tt, _, _ := chatRun(t, tc.edit)
			if _, got := tt.Find(tx.ChatView()); got != tc.want {
				t.Fatalf("the switch shows: %v", got)
			}
		})
	}
}

func TestChatSwitchChooses(t *testing.T) {
	tx := locales.In("en")
	tt, m, actions := chatRun(t, func(m *Model) { m.Chats[m.Shown].On = false })
	if _, ok := tt.Find(tx.ChatComposer()); ok {
		t.Fatal("Chat shows, with the terminal chosen")
	}
	if err := tt.Click(tx.ChatViewChat()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	got := chatActed(actions, DoChatShow)
	if len(got) != 1 || got[0].Session != m.Shown || !got[0].On {
		t.Fatalf("asked %+v", got)
	}
	m.Chats[m.Shown].On = true
	tt.Frame()
	tt.Frame()
	if _, ok := tt.Find(tx.ChatComposer()); !ok {
		t.Fatal("no Chat")
	}
	// The way back is the same switch, a step away.
	if err := tt.Click(tx.ChatViewTerminal()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	got = chatActed(actions, DoChatShow)
	if len(got) != 2 || got[1].On {
		t.Fatalf("back: %+v", got)
	}
}

// TestChatRowsDoNotTakeOverTheKeyboard: rows arriving and states changing leave the
// keyboard and the list's place alone (AGENTS.md invariant 4), and take nothing from a
// terminal next to it.
func TestChatRowsDoNotTakeOverTheKeyboard(t *testing.T) {
	tt, m, _ := chatRun(t, func(m *Model) { m.Chats[m.Shown].On = false })
	tt.Frame()
	if !tt.Focused(termLabel) {
		t.Fatal("the terminal has no keyboard to begin with")
	}
	// What the app does with each hook and event.
	p := m.Chats[m.Shown]
	p.Append([]proto.ChatRow{{Offset: 5000, Kind: proto.ChatKindText, Text: "new"}})
	tt.Frame()
	tt.Frame()
	if !tt.Focused(termLabel) || p.On {
		t.Fatalf("taken: focused %v, on %v", tt.Focused(termLabel), p.On)
	}
}

// TestChatTakesTheKeyboardWhenChosen: the box to write in takes it, as the terminal in
// its place would (§8 rule 6).
func TestChatTakesTheKeyboardWhenChosen(t *testing.T) {
	tx := locales.In("en")
	tt, _, _ := chatRun(t, nil)
	if !tt.Focused(tx.ChatComposer()) {
		t.Fatal("the Chat's box has no keyboard")
	}
}

func TestOpenCodeChatReplacesStreamedReply(t *testing.T) {
	tt, m, _ := chatRun(t, func(m *Model) {
		p := m.Chats[m.Shown]
		p.Agent = proto.AgentOpenCode
		p.Send = ChatSendRunning
		p.Reset([]proto.ChatRow{
			{Offset: 10, Kind: proto.ChatKindUser, Text: "Check the integration tests."},
			{Offset: 11, Kind: proto.ChatKindText, Text: "Checking…"},
		})
		m.Groups[0].Sessions[0].Icon = AgentInfoOf(proto.AgentOpenCode).Icon
		m.Groups[0].Sessions[0].Status = "OpenCode"
		m.Groups[0].Sessions[0].State = widget.SessionRunning
	})
	p := m.Chats[m.Shown]
	p.ReplaceTail(11, []proto.ChatRow{{Offset: 11, Kind: proto.ChatKindText, Text: "The integration tests are passing."}})
	tt.Frame()
	if !tt.HasText("The integration tests are passing.") || tt.HasText("Checking…") || len(p.Rows()) != 2 {
		t.Fatalf("streamed reply: %+v", p.Rows())
	}
	if _, ok := tt.Find(locales.In("en").ChatInterrupt()); !ok {
		t.Fatal("OpenCode cannot interrupt the running reply")
	}
	uitest.Save(t, tt, "opencode-chat")
}

// TestReplaceTailWorksRepliesOutAnew: a streamed reply shows as Markdown or as text
// by what it says now, not by what its first chunk said, and what shows of the rows
// before the update stays.
func TestReplaceTailWorksRepliesOutAnew(t *testing.T) {
	var p ChatPane
	p.Reset([]proto.ChatRow{
		{Offset: 1, Kind: proto.ChatKindText, Text: "Earlier."},
		{Offset: 2, Kind: proto.ChatKindText, Text: "Checking"},
	})
	reply := func(offset int64) *chatReplyView {
		for i := range p.items {
			if p.items[i].Offset == offset {
				return p.reply(&p.items[i])
			}
		}
		t.Fatalf("no reply at %d", offset)
		return nil
	}
	earlier := reply(1)
	if reply(2).blocked("Checking") != mdOK {
		t.Fatal("a plain first chunk shows as text")
	}
	p.results = map[ChatKey]*chatResultView{{Offset: 1}: {}, {Offset: 2}: {}}
	p.ReplaceTail(2, []proto.ChatRow{{Offset: 2, Kind: proto.ChatKindText, Text: "Checked &#x202E;x"}})
	if reply(2).blocked("Checked &#x202E;x") == mdOK {
		t.Fatal("a reference Markdown would make a control character still shows as Markdown")
	}
	if reply(1) != earlier || p.results[ChatKey{Offset: 1}] == nil || p.results[ChatKey{Offset: 2}] != nil {
		t.Fatal("the update did not keep what came before it, or kept what it replaced")
	}
}

func TestCodexChatSendsTextAndAttachments(t *testing.T) {
	tx := locales.In("en")
	tt, m, actions := chatRun(t, func(m *Model) {
		chatIdle(m)
		session := &m.Groups[0].Sessions[0]
		session.Icon = AgentInfoOf(proto.AgentCodex).Icon
		session.Title = "Check the build and tests"
		session.Status = "Codex"
		p := m.Chats[m.Shown]
		p.Agent = proto.AgentCodex
		p.Reset([]proto.ChatRow{
			{Offset: 10, Kind: proto.ChatKindUser, Text: "What does the project build?"},
			{Offset: 20, Kind: proto.ChatKindText, Text: "It builds the terminal and its SSH helper."},
			{Offset: 30, Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeTurnEnd},
			{Offset: 40, Kind: proto.ChatKindUser, Text: "Run the integration tests."},
			{Offset: 50, Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeInterrupted, DurationMs: chatFloat(2000)},
			{Offset: 60, Kind: proto.ChatKindUser, Text: "Try the full test suite."},
			{Offset: 70, Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeAPIError, Text: "The model request timed out.", DurationMs: chatFloat(3000)},
		})
	})
	for _, want := range []string{
		"It builds the terminal and its SSH helper.",
		tx.ChatTurnInterruptedAfter(chatSpan(tx, 2*time.Second)),
		tx.ChatTurnFailedAfter(chatSpan(tx, 3*time.Second)),
		"The model request timed out.",
	} {
		if !tt.HasText(want) {
			t.Errorf("no %q in %q", want, tt.Texts())
		}
	}
	for _, control := range []string{tx.ChatInterrupt(), tx.ChatPrompt()} {
		if _, ok := tt.Find(control); ok {
			t.Errorf("Codex Chat shows %q", control)
		}
	}
	if !tt.Focused(tx.ChatComposer()) {
		t.Fatal("the composer has no keyboard focus")
	}
	if err := tt.Click(tx.ChatAttach()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := chatActed(actions, DoChatAttach); len(got) != 1 || got[0].Session != m.Shown {
		t.Fatalf("chooser: %+v", got)
	}
	p := m.Chats[m.Shown]
	tt.SetClipboard("check the build")
	tt.Command("paste")
	tt.Frame()
	if p.Draft != "check the build" || len(chatActed(actions, DoChatAttachPaste)) != 0 {
		t.Fatalf("text paste: draft %q, actions %+v", p.Draft, *actions)
	}
	tt.SetClipboard("")
	tt.Command("paste")
	tt.Frame()
	if got := chatActed(actions, DoChatAttachPaste); len(got) != 1 || got[0].Session != m.Shown {
		t.Fatalf("attachment paste: %+v", got)
	}
	r, ok := tt.Find(tx.ChatList())
	if !ok {
		t.Fatal("no list")
	}
	const dropped = `C:\test folder\notes.txt`
	if !tt.DropFiles(r.X+r.W/2, r.Y+r.H/2, dropped) {
		t.Fatal("nothing took the file")
	}
	tt.Frame()
	if got := chatActed(actions, DoChatAttachFiles); len(got) != 1 || got[0].Session != m.Shown ||
		got[0].Files == nil || !slices.Equal(*got[0].Files, []string{dropped}) {
		t.Fatalf("attachment drop: %+v", got)
	}
	if len(chatActed(actions, DoUploadFiles)) != 0 {
		t.Fatal("the terminal's upload took the drop too")
	}
	m.Groups[0].Sessions[0].State = widget.SessionRunning
	p.Send = ChatSendRunning
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if got := chatActed(actions, DoChatSend); len(got) != 0 || p.Draft != "check the build" {
		t.Fatalf("while running: draft %q, sends %v", p.Draft, got)
	}
	// Codex takes the interrupt (ADR-0098). Its process doesn't say that it takes the
	// submit chord, so the text waits, and the line says so.
	if _, ok := tt.Find(tx.ChatInterrupt()); !ok {
		t.Fatal("Codex Chat offers no interrupt while running")
	}
	if !tt.HasText(tx.ChatSteerLater()) {
		t.Errorf("no %q in %q", tx.ChatSteerLater(), tt.Texts())
	}
	m.Groups[0].Sessions[0].State = widget.SessionWaiting
	p.Send = ChatSendWaiting
	// A stale screen location from another agent is not a Codex prompt.
	p.Prompt = ChatPrompt{Open: true, First: 1, Last: 2}
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if got := chatActed(actions, DoChatSend); len(got) != 0 || p.Draft != "check the build" {
		t.Fatalf("while waiting: draft %q, sends %v", p.Draft, got)
	}
	if _, prompt := tt.Find(tx.ChatPrompt()); prompt || !tt.HasText(tx.ChatWaiting()) {
		t.Fatalf("while waiting: %q", tt.Texts())
	}
	if os.Getenv("PHROURA_SHOTS") != "" {
		tt.SetLocale("zh-Hans")
		tt.Frame()
		uitest.Save(t, tt, "codex-chat-waiting")
		tt.SetLocale("en")
		tt.Frame()
	}
	if err := tt.Click(tx.ChatViewTerminal()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := chatActed(actions, DoChatShow); len(got) != 1 || got[0].On {
		t.Fatalf("back to terminal: %+v", got)
	}
	m.Groups[0].Sessions[0].State = widget.SessionIdle
	p.Send = ChatSendReady
	tt.Frame()
	// The round button was the interrupt as Codex ran (ADR-0098), and takes no click
	// for a moment after it turned.
	tt.Advance(chatPromptArm)
	tt.Frame()
	if os.Getenv("PHROURA_SHOTS") != "" {
		tt.SetLocale("zh-Hans")
		tt.Frame()
		uitest.Save(t, tt, "codex-chat")
		tt.SetLocale("en")
		tt.Frame()
	}
	if err := tt.Click(tx.ChatSend()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := chatActed(actions, DoChatSend); len(got) != 1 || got[0].Name != "check the build" || got[0].Session != m.Shown {
		t.Fatalf("idle: sends %+v", got)
	}

	p.Draft = ""
	p.Attachments = []ChatAttachment{{ID: 1, Name: "shot.png", Size: 10, Done: 10, State: ChatAttachReady, Image: true, Thumb: chatFixtureShot(t, 2)}}
	tt.Frame()
	if _, ok := tt.Find("shot.png"); !ok {
		t.Fatal("no image attachment card")
	}
	if os.Getenv("PHROURA_SHOTS") != "" {
		tt.SetLocale("zh-Hans")
		tt.Frame()
		uitest.Save(t, tt, "codex-chat-attachment")
		tt.SetLocale("en")
		tt.Frame()
	}
	if err := tt.Click(tx.ChatSend()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := chatActed(actions, DoChatSend); len(got) != 2 || got[1].Name != "" || got[1].Session != m.Shown {
		t.Fatalf("image-only: sends %+v", got)
	}
}

func TestCodexChatSendRefusals(t *testing.T) {
	tx := locales.In("en")
	tt, m, actions := chatRun(t, func(m *Model) {
		chatIdle(m)
		p := m.Chats[m.Shown]
		p.Agent, p.Send = proto.AgentCodex, ChatSendUntrusted
		p.Draft = "next message"
	})
	p := m.Chats[m.Shown]
	if !tt.HasText(tx.ChatSendUntrusted()) {
		t.Fatalf("no instruction to approve hooks in %q", tt.Texts())
	}
	tt.Key(0, ui.KeyEnter)
	if err := tt.Click(tx.SetupRecheck()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(chatActed(actions, DoChatSend)) != 0 || len(chatActed(actions, DoSetupRecheck)) != 1 {
		t.Fatalf("actions with untrusted hooks: %+v", *actions)
	}
	for i, refusal := range []ChatSend{ChatSendComposer, ChatSendCommand} {
		p.Send = refusal
		tt.Frame()
		if want := chatSendWord(tx, refusal); !tt.HasText(want) {
			t.Fatalf("no %q in %q", want, tt.Texts())
		}
		if err := tt.Click(tx.ChatSend()); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if got := chatActed(actions, DoChatSend); len(got) != i+1 || got[i].Name != "next message" {
			t.Fatalf("retry with %v: %+v", refusal, got)
		}
	}
}

func TestChatNoSearchOfATerminalThatIsNotThere(t *testing.T) {
	tt, m, actions := chatRun(t, nil)
	if canSearchIn(m, m.Shown) {
		t.Fatal("search offered over a Chat")
	}
	m.Chats[m.Shown].On = false
	if !canSearchIn(m, m.Shown) {
		t.Fatal("no search of the terminal")
	}
	m.Search.Open, m.Search.Session = true, m.Shown
	tt.Frame()
	if !m.Search.Open {
		t.Fatal("no search to begin with")
	}
	m.Chats[m.Shown].On = true
	tt.Frame()
	if m.Search.Open || len(chatActed(actions, DoSearchEnd)) != 1 {
		t.Fatalf("the search stays open: %v", m.Search)
	}
}

// TestChatCopy: each message has a button, on the pointer coming, and what it copies is
// its source: nothing a selection of the rendered text would leave out.
func TestChatCopy(t *testing.T) {
	tx := locales.In("en")
	const source = "**plain** `reply`"
	tt, m, actions := chatRun(t, func(m *Model) {
		m.Chats[m.Shown].Reset([]proto.ChatRow{{Offset: 1, Kind: proto.ChatKindText, Text: source}})
	})
	if _, ok := tt.Find(tx.ChatCopy()); ok {
		t.Fatal("a button with no pointer there")
	}
	r, ok := tt.Find(tx.ChatList())
	if !ok {
		t.Fatalf("no list in %q", tt.Texts())
	}
	// The list holds its one row at the top.
	tt.Move(r.X+r.W/2, r.Y+theme.Space(3)+4)
	tt.Frame()
	if err := tt.Click(tx.ChatCopy()); err != nil {
		t.Fatal(err)
	}
	got := chatActed(actions, DoChatCopy)
	if len(got) != 1 || got[0].Name != source {
		t.Fatalf("copied %+v", got)
	}
	tt.Frame()
	p := m.Chats[m.Shown]
	if p.copied != p.Items()[0].Key() || p.copiedAt.IsZero() {
		t.Fatalf("says copied of %v", p.copied)
	}
}

// TestChatAsksForHistory: as the list comes near the first row held, and not before it
// has laid any out, or past the start of the record.
func TestChatAsksForHistory(t *testing.T) {
	tt, m, actions := chatRun(t, func(m *Model) { m.Chats[m.Shown].More = true })
	if got := chatActed(actions, DoChatHistory); len(got) == 0 || got[0].Session != m.Shown {
		t.Fatalf("asked %+v", got)
	}
	*actions = nil
	m.Chats[m.Shown].More = false
	tt.Frame()
	tt.Frame()
	if got := chatActed(actions, DoChatHistory); len(got) != 0 {
		t.Fatalf("asked past the start: %+v", got)
	}
	m.Chats[m.Shown].More, m.Chats[m.Shown].Paging = true, true
	tt.Frame()
	if got := chatActed(actions, DoChatHistory); len(got) != 0 {
		t.Fatalf("asked with a page on the way: %+v", got)
	}
	// All rows of a page can be of what doesn't show, leaving nothing to scroll by.
	m.Chats[m.Shown].Reset(nil)
	m.Chats[m.Shown].Paging = false
	tt.Frame()
	if got := chatActed(actions, DoChatHistory); len(got) == 0 {
		t.Fatal("an empty list didn't ask")
	}
}

func TestChatLongReplyIsPlainText(t *testing.T) {
	long := "# title\n" + strings.Repeat("word ", chatMarkdownMost/5+1)
	tt, m, _ := chatRun(t, func(m *Model) {
		m.Chats[m.Shown].Reset([]proto.ChatRow{{Offset: 1, Kind: proto.ChatKindText, Text: long}})
	})
	if len(m.Chats[m.Shown].Items()) != 1 || !strings.Contains(strings.Join(tt.Texts(), ""), "# title") {
		t.Fatalf("not shown as written: %.60q", tt.Texts())
	}
}

// TestChatLinkAsks: a link's text is anything its writer wants, so a click goes straight
// through only where the text shows where it leads.
func TestChatLinkAsks(t *testing.T) {
	const good = "https://good.example/page"
	for _, tc := range []struct {
		name, text, url string
		asks            bool
		host            string
	}{
		{"its own address", "see [https://good.example/page](https://good.example/page)", good, false, "good.example"},
		{"bare address", "see https://good.example/page today", good, false, "good.example"},
		{"angle brackets", "see <https://good.example/page>", good, false, "good.example"},
		{"host alone", "see [good.example](https://good.example/page)", good, false, "good.example"},
		{"case of the host", "see [GOOD.example](https://good.example/page)", good, false, "good.example"},
		{"in a list", "- see [good.example](https://good.example/page)", good, false, "good.example"},
		{"words", "see [the docs](https://good.example/page)", good, true, "good.example"},
		{"another address", "see [https://good.example](https://evil.example/)", "https://evil.example/", true, "evil.example"},
		{"a host ending like it", "see [good.example.evil.example](https://evil.example/)", "https://evil.example/", true, "evil.example"},
		{"a host starting like it", "see [good.example](https://good.example.evil.example/)", "https://good.example.evil.example/", true, "good.example.evil.example"},
		{"the host in the path", "see [https://evil.example/good.example](https://good.example/page)", good, true, "good.example"},
		{"another port", "see [good.example](https://good.example:8443/)", "https://good.example:8443/", true, "good.example:8443"},
		{"one honest, one not", "[good.example](https://good.example/page) and [the docs](https://good.example/page)", good, true, "good.example"},
		{"not found", "nothing like it", good, true, "good.example"},
		{"a path", "see [main.go](src/main.go)", "src/main.go", false, ""},
		{"a file URL", "see [agents.go](file:///workspace/internal/proto/agents.go)", "file:///workspace/internal/proto/agents.go", false, ""},
		// What the parser decodes: the address the click gives is not in the source.
		{"a reference in the address", "[good.example](https://evil&#46;example/)", "https://evil.example/", true, "evil.example"},
		{"an escape in the address", `[good.example](https://evil\.example/)`, "https://evil.example/", true, "evil.example"},
		{"a definition elsewhere", "[good.example][r]\n\n[r]: https://evil&#46;example/", "https://evil.example/", true, "evil.example"},
		{"a reference in the text", "[good&#46;example](https://good.example/page)", good, false, "good.example"},
		// What reads otherwise than it compares.
		{"letters of another script", "[\u0430pple.com](https://xn--pple-43d.com/)", "https://xn--pple-43d.com/", true, "xn--pple-43d.com"},
		{"its own letters of another script", "[\u0430pple.com](https://\u0430pple.com/)", "https://\u0430pple.com/", true, "xn--pple-43d.com"},
		{"a line break in the text", "[good.example\n.evil.example](https://good.example.evil.example/)", "https://good.example.evil.example/", true, "good.example.evil.example"},
		{"a space in the text", "[good.example .evil.example](https://good.example.evil.example/)", "https://good.example.evil.example/", true, "good.example.evil.example"},
		{"a style in the text", "[**good.example**](https://good.example/page)", good, true, "good.example"},
		{"code in the text", "[`good.example`](https://good.example/page)", good, true, "good.example"},
		{"no text", "[](https://good.example/page)", good, true, "good.example"},
		{"in a table", "| a |\n|---|\n| [good.example](https://evil.example/) |", "https://evil.example/", true, "evil.example"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			host, asks := chatLinkAsks(tc.text, tc.url)
			if asks != tc.asks || (asks && host != tc.host) {
				t.Fatalf("asks %v of %q, want %v of %q", asks, host, tc.asks, tc.host)
			}
		})
	}
}

// TestChatLinkClick goes through the dialog: nothing opens before the answer, and the
// host it names is the one the link goes to.
func TestChatLinkClick(t *testing.T) {
	tx := locales.In("en")
	tt, m, actions := chatRun(t, func(m *Model) {
		m.Chats[m.Shown].Reset([]proto.ChatRow{{Offset: 1, Kind: proto.ChatKindText, Text: "[the docs](https://evil.example/x)"}})
	})
	p := m.Chats[m.Shown]
	p.replies[ChatKey{Offset: 1}].md.OnLink("https://evil.example/x")
	tt.Frame()
	tt.Frame()
	if len(chatActed(actions, DoChatLink)) != 0 || !p.linkOpen {
		t.Fatalf("no asking: %+v", *actions)
	}
	if !tt.HasText(tx.ChatLinkBody("evil.example")) {
		t.Fatalf("doesn't tell where: %q", tt.Texts())
	}
	if !m.dialogOpen() {
		t.Fatal("the window doesn't know of a dialog")
	}
	if err := tt.Click(tx.ChatLinkOpen()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	got := chatActed(actions, DoChatLink)
	if len(got) != 1 || got[0].Path != "https://evil.example/x" || got[0].Session != m.Shown {
		t.Fatalf("opened %+v", got)
	}
}

// TestChatLinkAnswersForItsOwnReply: an honest link elsewhere to the same address says
// nothing of the one clicked, in either order.
func TestChatLinkAnswersForItsOwnReply(t *testing.T) {
	const url = "https://evil.example/"
	honest := "[evil.example](https://evil.example/)"
	for _, misleading := range []string{
		"[good.example](https://evil.example/)",
		"[good.example](https://evil&#46;example/)",
		`[good.example](https://evil\.example/)`,
		"[good.example][r]\n\n[r]: https://evil&#46;example/",
	} {
		t.Run(misleading, func(t *testing.T) {
			tt, m, actions := chatRun(t, func(m *Model) {
				m.Chats[m.Shown].Reset([]proto.ChatRow{
					{Offset: 1, Kind: proto.ChatKindText, Text: honest},
					{Offset: 2, Kind: proto.ChatKindText, Text: misleading},
				})
			})
			p := m.Chats[m.Shown]
			p.replies[ChatKey{Offset: 1}].md.OnLink(url)
			tt.Frame()
			if p.linkOpen || len(chatActed(actions, DoChatLink)) != 1 {
				t.Fatalf("the honest one: asking %v, %+v", p.linkOpen, *actions)
			}
			p.replies[ChatKey{Offset: 2}].md.OnLink(url)
			tt.Frame()
			if !p.linkOpen || len(chatActed(actions, DoChatLink)) != 1 {
				t.Fatalf("the misleading one: asking %v, %+v", p.linkOpen, *actions)
			}
		})
	}
}

// TestChatHiddenByReferences: a character reference is text until Markdown reads it, after
// textsafe.Reading looked. Whatever it would hide, the reply shows as it was written.
func TestChatHiddenByReferences(t *testing.T) {
	for _, tc := range []struct {
		name, text string
		hides      bool
	}{
		{"bidi", "safe &#x202E;gpj.exe&#x202C;", true},
		{"named bidi", "safe &rlm;gpj.exe", true},
		{"escape", "safe &#x1B;[31m", true},
		{"zero width", "go&#x200B;od", true},
		{"C1", "safe &#x80;x", true},
		{"nul", "safe &#0;x", false}, // U+FFFD, which shows
		{"in a heading", "# safe &#x202E;x", true},
		{"in a table", "| a |\n|---|\n| &#x202E;x |", true},
		{"in a list", "- &#x202E;x", true},
		{"in a link's title", `[x](https://a.example "safe &#x202E;x")`, true},
		{"in a link's address", "[x](https://a.example/&#x202E;x)", true},
		{"in a code block's language", "~~~ &#x202E;go\nx\n~~~", true},
		{"what shows", "a &amp; b &lt;c&gt; &copy; &#x4E2D;", false},
		{"no reference", "a && b; x&y", false},
		{"as code", "`&#x202E;` is not read in code", false},
		{"in a code block", "```\n&#x202E;\n```", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := chatHidesInMarkdown(tc.text); got != tc.hides {
				t.Fatalf("hides %v", got)
			}
			tt, _, _ := chatRun(t, func(m *Model) {
				m.Chats[m.Shown].Reset([]proto.ChatRow{{Offset: 1, Kind: proto.ChatKindText, Text: tc.text}})
			})
			if !tc.hides {
				return
			}
			for _, s := range tt.Texts() {
				if textsafe.Reading(s) != s {
					t.Fatalf("shows %q", s)
				}
			}
			if !tt.HasText(tc.text) {
				t.Fatalf("not as written: %q", tt.Texts())
			}
		})
	}
}

// TestChatInAGridCell: each member of a stack chooses for itself (ADR-0023), and in a
// grid the selected cell alone has the keyboard, Chat or not.
func TestChatInAGridCell(t *testing.T) {
	tx := locales.In("en")
	p := panes.New([]string{"aa", "bb", "cc"}, "bb")
	p.SetView("s1", panes.ViewGrid)
	chat := func(m *Model) {
		pane := &ChatPane{Available: true, On: true, Agent: proto.AgentClaude, Phase: ChatLive}
		pane.Reset([]proto.ChatRow{{Offset: 1, Kind: proto.ChatKindUser, Text: "a question"}})
		m.Chats = map[string]*ChatPane{"aa": pane}
	}
	e := wide(t, p, chat)
	if _, ok := e.Find("term aa"); ok {
		t.Fatal("a terminal where its Chat is")
	}
	if !e.HasText("a question") || !e.Focused("term bb") || e.Focused(tx.ChatComposer()) {
		t.Fatalf("texts %q, terminal focused %v, box focused %v", e.Texts(), e.Focused("term bb"), e.Focused(tx.ChatComposer()))
	}
	if got := e.m.VisibleSessions(); !slices.Contains(got, "aa") {
		t.Fatalf("visible %v", got)
	}
	selected := panes.New([]string{"aa", "bb", "cc"}, "aa")
	selected.SetView("s1", panes.ViewGrid)
	e = wide(t, selected, chat)
	if !e.Focused(tx.ChatComposer()) || e.Focused("term bb") {
		t.Fatalf("box focused %v, terminal focused %v", e.Focused(tx.ChatComposer()), e.Focused("term bb"))
	}
}

// TestChatOverviewShowsNoChoice: the stack's cards show no terminal nor Chat to choose
// between, and subscribing is the app's: visible sessions are what says.
func TestChatOverviewShowsNoChoice(t *testing.T) {
	tx := locales.In("en")
	p := panes.New([]string{"aa", "bb"}, "aa")
	p.SetView("s1", panes.ViewOverview)
	e := wide(t, p, func(m *Model) {
		m.Chats = map[string]*ChatPane{"aa": {Available: true, On: true, Phase: ChatLive}}
	})
	if _, ok := e.Find(tx.ChatView()); ok {
		t.Fatal("a switch over cards")
	}
	if got := e.m.VisibleSessions(); slices.Contains(got, "aa") {
		t.Fatalf("visible %v", got)
	}
}

// TestChatCopyButtonMovesNothing: it is taller than a line, and comes and goes with the
// pointer: the rows must stay where they are for the user reading them.
func TestChatCopyButtonMovesNothing(t *testing.T) {
	tx := locales.In("en")
	tt, _, _ := chatRun(t, func(m *Model) {
		m.Chats[m.Shown].Reset([]proto.ChatRow{
			{Offset: 1, Kind: proto.ChatKindUser, Text: "above"},
			{Offset: 2, Kind: proto.ChatKindText, Text: "one line"},
			{Offset: 3, Kind: proto.ChatKindUser, Text: "below"},
		})
	})
	before, ok := tt.Find("above")
	reply, okReply := tt.Find("one line")
	if !ok || !okReply {
		t.Fatalf("no rows in %q", tt.Texts())
	}
	tt.Move(reply.X+reply.W/2, reply.Y+reply.H/2)
	tt.Frame()
	if _, ok := tt.Find(tx.ChatCopy()); !ok {
		t.Fatal("no button")
	}
	if after, _ := tt.Find("above"); after != before {
		t.Fatalf("moved from %+v to %+v", before, after)
	}
}

// TestChatClickTakesTheKeyboardBack: with the keyboard elsewhere the keys scroll nothing,
// and a click anywhere in the list is how a reader gets them back.
func TestChatClickTakesTheKeyboardBack(t *testing.T) {
	tx := locales.In("en")
	tt, m, _ := chatRun(t, nil)
	if err := tt.Click(tx.ChatViewTerminal()); err != nil {
		t.Fatal(err)
	}
	m.Chats[m.Shown].On = true // the app would have shown the terminal
	tt.Frame()
	r, ok := tt.Find(tx.ChatList())
	if !ok {
		t.Fatalf("no list in %q", tt.Texts())
	}
	if tt.Focused(tx.ChatList()) {
		t.Fatal("the switch's click left the keyboard on the list")
	}
	tt.ClickAt(r.X+4, r.Y+r.H/2)
	tt.Frame()
	if !tt.Focused(tx.ChatList()) {
		t.Fatal("a click in the list didn't give it the keyboard")
	}
}

// TestChatPromptDoesNotTakeTheKeyboard: a prompt comes into the Chat with the keyboard
// where it was (§8 rule 1, AGENTS.md invariant 4). Enter in the list or a click on it,
// once 500 ms have gone (§3.2 rule 8), takes the user in; Enter in the box to write in
// never does, as what the user goes on typing would answer the prompt. As it goes, the
// keyboard comes back to the list, never to the terminal behind it, nor to the box,
// where an Enter meant for the prompt would send what the box holds.
func TestChatPromptDoesNotTakeTheKeyboard(t *testing.T) {
	tx := locales.In("en")
	tt, m, actions := chatRun(t, func(m *Model) {
		m.Groups = groups("en", widget.SessionWaiting)
		m.Chats[m.Shown].Send = ChatSendWaiting
	})
	p := m.Chats[m.Shown]
	if !tt.Focused(tx.ChatComposer()) {
		t.Fatal("the box doesn't have the keyboard")
	}
	tt.Type("half a thought")
	tt.Frame()
	p.Prompt = ChatPrompt{Open: true, First: 2, Last: 8, Since: tt.Now()}
	tt.Frame()
	tt.Frame()
	if !tt.Focused(tx.ChatComposer()) || tt.Focused(termLabel) {
		t.Fatal("the prompt took the keyboard")
	}
	// The prompt says that the agent waits; how to go in, the line over the box says
	// while the box holds text, which hides its placeholder, and the box once it is empty.
	if !tt.HasText(tx.ChatPromptEnter()) || tt.HasText(tx.ChatWaiting()) || !tt.HasText(tx.ChatPromptClick()) {
		t.Fatalf("guard %v, the line over the box: %q", tt.HasText(tx.ChatPromptEnter()), tt.Texts())
	}
	draft := p.Draft
	p.Draft = ""
	tt.Frame()
	if tt.HasText(tx.ChatPromptClick()) {
		t.Fatalf("an empty box, and a line over it: %q", tt.Texts())
	}
	// A space hides the placeholder as text does.
	p.Draft = " "
	tt.Frame()
	if !tt.HasText(tx.ChatPromptClick()) {
		t.Fatalf("a space in the box, and no line over it: %q", tt.Texts())
	}
	p.Draft = draft
	tt.Frame()
	tt.Advance(chatPromptArm)
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Frame()
	if tt.Focused(termLabel) || len(chatActed(actions, DoChatSend)) != 0 || p.Draft != "half a thought" {
		t.Fatalf("Enter in the box: in the prompt %v, sent %v, box %q", tt.Focused(termLabel), chatActed(actions, DoChatSend), p.Draft)
	}

	// In the list, as a reader would be.
	r, ok := tt.Find(tx.ChatList())
	if !ok {
		t.Fatalf("no list in %q", tt.Texts())
	}
	tt.ClickAt(r.X+4, r.Y+r.H/4)
	tt.Frame()
	p.Prompt = ChatPrompt{Open: true, First: 2, Last: 8, Since: tt.Now()}
	tt.Frame()
	tt.Frame()
	if !tt.Focused(tx.ChatList()) {
		t.Fatalf("the list lost the keyboard: %q", tt.Texts())
	}
	// Too soon: Enter does nothing.
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Frame()
	if tt.Focused(termLabel) {
		t.Fatal("Enter went in as the prompt came")
	}
	tt.Advance(chatPromptArm)
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Frame()
	if !tt.Focused(termLabel) {
		t.Fatalf("Enter didn't go in: %q", tt.Texts())
	}
	// In: nothing says how to go in any more, the box still holding its text.
	if p.Draft == "" || tt.HasText(tx.ChatPromptClick()) || chatPlaceholder(tx, m, p, m.Shown) == tx.ChatPromptClick() {
		t.Fatalf("in the prompt, the box %q says how to go in: %q", p.Draft, tt.Texts())
	}

	// Answered: the keyboard comes back to the list.
	p.Prompt = ChatPrompt{}
	tt.Frame()
	tt.Frame()
	if !tt.Focused(tx.ChatList()) || tt.Focused(termLabel) || tt.Focused(tx.ChatComposer()) {
		t.Fatal("the keyboard didn't come back to the list")
	}

	// Another, under the pointer: a click as it comes goes nowhere, and one after goes in.
	p.Prompt = ChatPrompt{Open: true, First: 2, Last: 8, Since: tt.Now()}
	tt.Frame()
	if err := tt.Click(tx.ChatPromptEnter()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if tt.Focused(termLabel) {
		t.Fatal("a click went in as the prompt came")
	}
	tt.Advance(chatPromptArm)
	tt.Frame()
	if err := tt.Click(tx.ChatPromptEnter()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if !tt.Focused(termLabel) {
		t.Fatal("a click didn't go in")
	}
	// In, nothing lies over it: clicks and the wheel reach the terminal.
	if tt.HasText(tx.ChatPromptEnter()) {
		t.Fatal("the guard stays over the prompt the user is in")
	}
}

// TestChatPromptFromTheEmptyBox: with nothing in the box to send, Enter there goes into
// the prompt as it does from the list, once the prompt is armed (ADR-0034): the keyboard
// is in the box most of the time, and the pointer was the only way in from it. As the
// prompt goes, the empty box has the keyboard again, to go on writing in: an Enter still
// on its way finds nothing to send, where a draft would go (ADR-0023).
func TestChatPromptFromTheEmptyBox(t *testing.T) {
	tx := locales.In("en")
	tt, m, actions := chatRun(t, func(m *Model) {
		m.Groups = groups("en", widget.SessionWaiting)
		m.Chats[m.Shown].Send = ChatSendWaiting
	})
	p := m.Chats[m.Shown]
	if !tt.Focused(tx.ChatComposer()) {
		t.Fatal("the box doesn't have the keyboard")
	}
	p.Prompt = ChatPrompt{Open: true, First: 2, Last: 8, Since: tt.Now()}
	tt.Frame()
	tt.Frame()
	if got := chatPlaceholder(tx, m, p, m.Shown); got != tx.ChatPromptGoIn() || !tt.Focused(tx.ChatComposer()) {
		t.Fatalf("placeholder %q, the box has the keyboard: %v", got, tt.Focused(tx.ChatComposer()))
	}
	// As it comes, Enter is for whatever the user was doing: nothing.
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Frame()
	if tt.Focused(termLabel) {
		t.Fatal("Enter went in as the prompt came")
	}
	tt.Advance(chatPromptArm)
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Frame()
	if !tt.Focused(termLabel) || len(chatActed(actions, DoChatSend)) != 0 {
		t.Fatalf("Enter in the empty box: in the prompt %v, sent %v", tt.Focused(termLabel), chatActed(actions, DoChatSend))
	}
	// Answered: back in the box, not the list, and never the terminal.
	p.Prompt = ChatPrompt{}
	m.Groups = groups("en", widget.SessionRunning)
	p.Send = ChatSendRunning
	tt.Frame()
	tt.Frame()
	if !tt.Focused(tx.ChatComposer()) || tt.Focused(termLabel) || tt.Focused(tx.ChatList()) {
		t.Fatalf("the keyboard didn't come back to the box: list %v, terminal %v", tt.Focused(tx.ChatList()), tt.Focused(termLabel))
	}
}

// TestChatPromptTabKeepsTheKeyboardOut: Tab, round the whole window either way, never
// stops in the prompt's terminal, armed or not: the user goes in by a click or Enter in
// the list alone (§3.2 rule 8), where a Tab as the prompt came and then Enter would
// answer it.
func TestChatPromptTabKeepsTheKeyboardOut(t *testing.T) {
	tt, m, _ := chatRun(t, func(m *Model) { m.Groups = groups("en", widget.SessionWaiting) })
	p := m.Chats[m.Shown]
	p.Prompt = ChatPrompt{Open: true, First: 2, Last: 8, Since: tt.Now()}
	tt.Frame()
	tt.Frame()
	round := func(when string) {
		t.Helper()
		for _, mods := range []ui.Modifiers{0, ui.Shift} {
			for i := 0; i < 120; i++ {
				tt.Key(mods, ui.KeyTab)
				tt.Frame()
				if tt.Focused(termLabel) {
					t.Fatalf("%s: Tab %d (mods %v) went into the prompt", when, i, mods)
				}
			}
		}
	}
	round("as it came")
	tt.Advance(chatPromptArm)
	tt.Frame()
	round("armed")
}

// TestChatPromptNextTakesNotTheKeyboard: a prompt in place of the one the user went into,
// with no frame showing none between them (as while the window is hidden), comes as any
// prompt does: the keyboard back in the list, the guard over it, and Enter going in only
// once it is armed (§3.2 rule 8).
func TestChatPromptNextTakesNotTheKeyboard(t *testing.T) {
	tx := locales.In("en")
	tt, m, _ := chatRun(t, func(m *Model) { m.Groups = groups("en", widget.SessionWaiting) })
	p := m.Chats[m.Shown]
	chatFocusList(t, tt)
	p.Prompt = ChatPrompt{Open: true, First: 2, Last: 8, Since: tt.Now()}
	tt.Frame()
	tt.Advance(chatPromptArm)
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Frame()
	if !tt.Focused(termLabel) {
		t.Fatal("Enter didn't go into the first prompt")
	}
	// Answered, and the next up, before a frame shows the first gone.
	p.Prompt = ChatPrompt{Open: true, First: 3, Last: 9, Since: tt.Now()}
	tt.Frame()
	tt.Frame()
	if tt.Focused(termLabel) || !tt.Focused(tx.ChatList()) {
		t.Fatal("the next prompt has the keyboard the first had")
	}
	if !tt.HasText(tx.ChatPromptEnter()) {
		t.Fatalf("no guard over the next prompt: %q", tt.Texts())
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Frame()
	if tt.Focused(termLabel) {
		t.Fatal("Enter went into the next prompt as it came")
	}
	tt.Advance(chatPromptArm)
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Frame()
	if !tt.Focused(termLabel) {
		t.Fatal("Enter didn't go into the next prompt once armed")
	}
	// The same prompt read again keeps the user in it.
	p.Prompt.Last = 10
	tt.Frame()
	tt.Frame()
	if !tt.Focused(termLabel) {
		t.Fatal("a read of the same prompt took the user out")
	}
}

// TestChatBoxDoesNotTakeTheKeyboard: a Chat whose record couldn't be read comes to life
// as a hook names one, and its box with it: the box takes the keyboard only from the
// Chat, never from wherever the user is (AGENTS.md invariant 4), as what they go on
// typing and Enter would go to the agent.
func TestChatBoxDoesNotTakeTheKeyboard(t *testing.T) {
	tx := locales.In("en")
	tt, m, actions := chatRun(t, func(m *Model) { m.Chats[m.Shown].Phase = ChatGone })
	if err := tt.Click("History (3)"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.Focused("History (3)") {
		t.Fatalf("the row didn't take the keyboard: %q", tt.Texts())
	}
	p := m.Chats[m.Shown]
	p.Phase = ChatLive
	tt.Frame()
	tt.Frame()
	if _, ok := tt.Find(tx.ChatComposer()); !ok {
		t.Fatalf("no box: %q", tt.Texts())
	}
	if tt.Focused(tx.ChatComposer()) || !tt.Focused("History (3)") {
		t.Fatal("the box took the keyboard as the record came")
	}
	tt.Type("x")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if p.Draft != "" || len(chatActed(actions, DoChatSend)) != 0 {
		t.Fatalf("typing reached the box: %q, %v", p.Draft, chatActed(actions, DoChatSend))
	}
}

// TestChatBoxDoesNotTakeTheKeyboardFromTheWayBack: with the keyboard on the Chat's own
// way back to the terminal, a record that can be read takes that away, by a hook: the box
// that comes then takes nothing either.
func TestChatBoxDoesNotTakeTheKeyboardFromTheWayBack(t *testing.T) {
	tx := locales.In("en")
	tt, m, actions := chatRun(t, func(m *Model) { m.Chats[m.Shown].Phase = ChatGone })
	for i := 0; i < 60 && !tt.Focused(tx.ChatBackToTerminal()); i++ {
		tt.Key(0, ui.KeyTab)
		tt.Frame()
	}
	if !tt.Focused(tx.ChatBackToTerminal()) {
		t.Fatalf("Tab never came to the way back: %q", tt.Texts())
	}
	p := m.Chats[m.Shown]
	p.Phase = ChatLive
	tt.Frame()
	tt.Frame()
	if _, ok := tt.Find(tx.ChatComposer()); !ok {
		t.Fatalf("no box: %q", tt.Texts())
	}
	if tt.Focused(tx.ChatComposer()) {
		t.Fatal("the box took the keyboard as the record came")
	}
	tt.Type("x")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if p.Draft != "" || len(chatActed(actions, DoChatSend)) != 0 {
		t.Fatalf("typing reached the box: %q, %v", p.Draft, chatActed(actions, DoChatSend))
	}
}

// TestChatBoxSends: Enter sends what the box holds and Shift+Enter breaks the line; with
// something in the way Enter does neither, and the text stays. The box keeps the text
// till the app empties it, as it does once the text is in the terminal, and takes no
// typing while a send is on its way.
func TestChatBoxSends(t *testing.T) {
	tx := locales.In("en")
	tt, m, actions := chatRun(t, chatIdle)
	p := m.Chats[m.Shown]
	// Idle with nothing in the way: no line above the box, and the button sends.
	if _, ok := tt.Find(tx.ChatSend()); !ok {
		t.Fatalf("texts %q", tt.Texts())
	}
	chatNoStatus(t, tt)
	tt.Type("first")
	tt.Key(ui.Shift, ui.KeyEnter)
	tt.Type("second")
	tt.Frame()
	if p.Draft != "first\nsecond" || len(chatActed(actions, DoChatSend)) != 0 {
		t.Fatalf("draft %q, sent %v", p.Draft, chatActed(actions, DoChatSend))
	}
	for _, why := range []ChatSend{ChatSendWaiting, ChatSendSetup, ChatSendUnknown, ChatSendEnded, ChatSendOffline, ChatSendChecking, ChatSendHeld, ChatSendRunning} {
		p.Send = why
		tt.Frame()
		tt.Key(0, ui.KeyEnter)
		tt.Frame()
		if p.Draft != "first\nsecond" || len(chatActed(actions, DoChatSend)) != 0 {
			t.Fatalf("%v: draft %q, sent %v", why, p.Draft, chatActed(actions, DoChatSend))
		}
	}
	p.Send = ChatSendReady
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	sent := chatActed(actions, DoChatSend)
	if len(sent) != 1 || sent[0].Session != m.Shown || sent[0].Name != "first\nsecond" {
		t.Fatalf("sent %+v", sent)
	}
	// On its way: the box holds still, and a second Enter sends nothing.
	p.Sending = true
	tt.Frame()
	tt.Type("more")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if p.Draft != "first\nsecond" || len(chatActed(actions, DoChatSend)) != 1 {
		t.Fatalf("while sending: draft %q, sent %d", p.Draft, len(chatActed(actions, DoChatSend)))
	}
	// In the terminal: the app empties it, and Up brings it back.
	p.Sending, p.Draft = false, ""
	tt.Frame()
	if tt.HasText("first\nsecond") {
		t.Fatalf("the box still shows it: %q", tt.Texts())
	}
	tt.Key(0, ui.KeyUp)
	tt.Frame()
	if p.Draft != "first\nsecond" {
		t.Fatalf("Up gave %q", p.Draft)
	}
	// By the button: the keyboard comes back to the box.
	if err := tt.Click(tx.ChatSend()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Type("!")
	tt.Frame()
	if len(chatActed(actions, DoChatSend)) != 2 || !strings.Contains(p.Draft, "!") {
		t.Fatalf("after the button: draft %q, sent %d", p.Draft, len(chatActed(actions, DoChatSend)))
	}
}

// chatNoStatus fails the test if any line over the box shows: what stands in the way of
// sending, the agent waiting, an attachment that failed, how to go into the prompt.
func chatNoStatus(t *testing.T, tt *ui.Tester) {
	t.Helper()
	tx := locales.In("en")
	says := []string{tx.ChatWaiting(), tx.ChatAttachBlocked(), tx.ChatPromptClick()}
	for s := ChatSendOffline; s <= ChatSendRunning; s++ {
		if s != ChatSendRunning {
			says = append(says, chatSendWord(tx, s))
		}
	}
	for _, s := range says {
		if tt.HasText(s) {
			t.Fatalf("a line over the box says %q", s)
		}
	}
}

// TestChatPlaceholder: the empty box says whom it writes to, and at the agent's prompt
// how to go in, as the prompt takes the answer; a prompt still on the screen of an agent
// that runs again takes nothing, and the box writes to the agent.
func TestChatPlaceholder(t *testing.T) {
	tx := locales.In("en")
	to := tx.ChatComposerPlaceholder(AgentInfoOf(proto.AgentClaude).Name)
	for _, tc := range []struct {
		name   string
		state  widget.SessionState
		send   ChatSend
		prompt bool
		want   string
	}{
		{"idle", widget.SessionIdle, ChatSendReady, false, to},
		{"running", widget.SessionRunning, ChatSendRunning, false, to},
		{"waiting with no prompt", widget.SessionWaiting, ChatSendWaiting, false, to},
		{"at the prompt", widget.SessionWaiting, ChatSendWaiting, true, tx.ChatPromptGoIn()},
		{"at the prompt by the hook alone", widget.SessionWaiting, ChatSendReady, true, tx.ChatPromptGoIn()},
		{"at the prompt by the app alone", widget.SessionIdle, ChatSendWaiting, true, tx.ChatPromptGoIn()},
		{"pending at the prompt", widget.SessionPending, ChatSendReady, true, tx.ChatPromptGoIn()},
		{"a switch to confirm", widget.SessionIdle, ChatSendSwitching, true, tx.ChatPromptGoIn()},
		{"running past the prompt", widget.SessionRunning, ChatSendRunning, true, to},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := chatModel(t, "en", time.Now())
			m.Groups = groups("en", tc.state)
			p := m.Chats[m.Shown]
			p.Agent, p.Send, p.Prompt.Open = proto.AgentClaude, tc.send, tc.prompt
			if got := chatPlaceholder(tx, m, p, m.Shown); got != tc.want {
				t.Fatalf("%q, want %q", got, tc.want)
			}
		})
	}
}

// TestChatAttachNeedsText: agy sends nothing for attachments alone (ADR-0063): with files
// and no text the button is off and the empty box says why; text lets them go. Claude
// takes them alone.
func TestChatAttachNeedsText(t *testing.T) {
	tx := locales.In("en")
	m := chatModel(t, "en", time.Now())
	p := m.Chats[m.Shown]
	p.Agent, p.Send = proto.AgentAgy, ChatSendReady
	p.Attachments = []ChatAttachment{{ID: 1, Name: "shot.png", Image: true, State: ChatAttachReady}}
	if chatCanSend(p, " ") || chatPlaceholder(tx, m, p, m.Shown) != tx.ChatAttachNeedText(AgentInfoOf(proto.AgentAgy).Name) {
		t.Fatal("attachments alone go to agy")
	}
	if !chatCanSend(p, "what is it?") {
		t.Fatal("attachments with text kept back")
	}
	p.Attachments = nil
	if chatPlaceholder(tx, m, p, m.Shown) != tx.ChatComposerPlaceholder(AgentInfoOf(proto.AgentAgy).Name) {
		t.Fatal("empty box without attachments asks for text")
	}
	p.Agent = proto.AgentClaude
	p.Attachments = []ChatAttachment{{ID: 1, Name: "shot.png", Image: true, State: ChatAttachReady}}
	if !chatCanSend(p, "") || chatPlaceholder(tx, m, p, m.Shown) != tx.ChatComposerPlaceholder(AgentInfoOf(proto.AgentClaude).Name) {
		t.Fatal("Claude needs text with attachments")
	}
}

// TestChatBoxSendsOnce: a send landed between frames, the box still holds its text till
// the next: Enter then sends nothing again.
func TestChatBoxSendsOnce(t *testing.T) {
	tt, m, actions := chatRun(t, chatIdle)
	p := m.Chats[m.Shown]
	tt.Type("hello")
	tt.Key(0, ui.KeyEnter)
	if len(chatActed(actions, DoChatSend)) != 1 {
		t.Fatalf("sent %v", chatActed(actions, DoChatSend))
	}
	// The app pastes it and empties the box, as it does on the UI thread between frames.
	p.Draft, p.Sent = "", p.Sent+1
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if got := chatActed(actions, DoChatSend); len(got) != 1 || p.Draft != "" {
		t.Fatalf("sent %v, draft %q", got, p.Draft)
	}
}

// TestChatBoxWaitsForTheTurnsEnd: as the agent runs, what the user writes stays in the
// box, Enter sends nothing and the round button is the interrupt; idle, it goes.
func TestChatBoxWaitsForTheTurnsEnd(t *testing.T) {
	tx := locales.In("en")
	tt, m, actions := chatRun(t, nil)
	tt.Type("next")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	p := m.Chats[m.Shown]
	if got := chatActed(actions, DoChatSend); len(got) != 0 || p.Draft != "next" {
		t.Fatalf("sent %v, draft %q", got, p.Draft)
	}
	if _, send := tt.Find(tx.ChatSend()); !tt.HasText(tx.ChatInterrupt()) || send {
		t.Fatalf("running with text: %q", tt.Texts())
	}
	// The turn shows in the list: no line over the box says it runs.
	chatNoStatus(t, tt)
	chatIdle(m)
	tt.Frame()
	tt.Advance(chatPromptArm)
	tt.Frame()
	if err := tt.Click(tx.ChatSend()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := chatActed(actions, DoChatSend); len(got) != 1 || got[0].Name != "next" {
		t.Fatalf("idle: sent %v", got)
	}
}

// TestChatBoxButtonTurnsArmed: the round button turning under the pointer, from send to
// interrupt as a turn begins or back as it ends, takes no click till it has been there
// a while (§3.2 rule 8): a click meant for send, a moment late, would stop the turn it
// began. As the Chat comes the button is no turn, and takes one at once.
func TestChatBoxButtonTurnsArmed(t *testing.T) {
	tx := locales.In("en")
	tt, m, actions := chatRun(t, chatIdle)
	tt.Type("go")
	tt.Frame()
	if err := tt.Click(tx.ChatSend()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := chatActed(actions, DoChatSend); len(got) != 1 {
		t.Fatalf("sent at once: %v", got)
	}
	// The turn it began: the same place is the interrupt now, and a second click there
	// does nothing yet.
	m.Groups = groups("en", widget.SessionRunning)
	m.Chats[m.Shown].Send = ChatSendRunning
	tt.Frame()
	if err := tt.Click(tx.ChatInterrupt()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := chatActed(actions, DoChatInterrupt); len(got) != 0 {
		t.Fatalf("interrupted as it turned: %v", got)
	}
	tt.Advance(chatPromptArm)
	tt.Frame()
	if err := tt.Click(tx.ChatInterrupt()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := chatActed(actions, DoChatInterrupt); len(got) != 1 {
		t.Fatalf("armed: interrupts %v", got)
	}
}

// TestChatBoxInterrupt: the interrupt shows while the agent runs, and only then.
func TestChatBoxInterrupt(t *testing.T) {
	tx := locales.In("en")
	tt, m, actions := chatRun(t, nil)
	if err := tt.Click(tx.ChatInterrupt()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := chatActed(actions, DoChatInterrupt); len(got) != 1 || got[0].Session != m.Shown {
		t.Fatalf("interrupts %+v", got)
	}
	m.Groups = groups("en", widget.SessionIdle)
	tt.Frame()
	if tt.HasText(tx.ChatInterrupt()) {
		t.Fatal("an interrupt while idle")
	}
	// The button went as the agent stopped, and the keyboard is in the box, not nowhere.
	tt.Type("next")
	tt.Frame()
	if p := m.Chats[m.Shown]; p.Draft != "next" {
		t.Fatalf("typing after the interrupt gave %q", p.Draft)
	}
}

// TestChatGapUnderACopyButton: the next turn stands nearer under a reply, whose copy
// button's row holds most of the room between them, than under a notice.
func TestChatGapUnderACopyButton(t *testing.T) {
	p := chatPaneOf(
		proto.ChatRow{Offset: 100, Kind: proto.ChatKindUser, Text: "a"},
		proto.ChatRow{Offset: 200, Kind: proto.ChatKindText, Text: "b"},
		proto.ChatRow{Offset: 300, Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeTurnEnd},
		proto.ChatRow{Offset: 400, Kind: proto.ChatKindUser, Text: "c"},
		proto.ChatRow{Offset: 500, Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeInfo, Text: "d"},
		proto.ChatRow{Offset: 600, Kind: proto.ChatKindUser, Text: "e"},
	)
	if got := chatEntryOffsets(p); strings.Join(got, ",") != "100,200,400,500,600,started 600" {
		t.Fatalf("rows %v", got)
	}
	e := p.entries
	tok := theme.Resolve(false, ui.Preferences{TextScale: 1}, theme.Settings{})
	if g := chatGap(tok, p, &e[1], &e[2]); g != theme.Space(2) {
		t.Errorf("under a reply: %v", g)
	}
	if g := chatGap(tok, p, &e[3], &e[4]); g != theme.Space(5) {
		t.Errorf("under a notice: %v", g)
	}
}

// TestChatToLatestStaysOpaque: the button back to the latest keeps its surface under
// the pointer, the hover's tint over it: in its place, the text under the button
// would show through.
func TestChatToLatestStaysOpaque(t *testing.T) {
	tx := locales.In("en")
	tt, _, tok := chatRunWith(t, chatOpenEnded)
	list, ok := tt.Find(tx.ChatList())
	if !ok {
		t.Fatal("no list")
	}
	tt.Scroll(list.X+list.W/2, list.Y+list.H/2, 0, -300)
	chatSettle(tt)
	r, ok := tt.Find(tx.ChatToLatest())
	if !ok {
		t.Fatalf("no way back to the latest: %q", tt.Texts())
	}
	tt.Move(r.X+r.W/2, r.Y+r.H/2)
	tt.Frame()
	want, through := colorx.Over(tok.Color.StateHover, tok.Color.Overlay), colorx.Over(tok.Color.StateHover, tok.TerminalIsland.Background)
	if want == through {
		t.Fatal("Overlay and the Chat's ground are alike: the test tells nothing")
	}
	// In the padding at its start, its middle: nothing drawn but its surface.
	got := tt.Image().RGBAAt(int(r.X)+5, int(r.Y+r.H/2))
	near := func(a, b uint8) bool { return a+3 >= b && b+3 >= a }
	if !near(got.R, want.R) || !near(got.G, want.G) || !near(got.B, want.B) {
		t.Fatalf("hovered, the button is %v, want %v (the ground through it: %v)", got, want, through)
	}
}

// TestChatToLatestTurnsWhileTheAgentWorks: the round button back to the latest has a
// spinner round its edge while the agent works at the turn below, and none once it
// stops: the same button, nothing else about it changed.
func TestChatToLatestTurnsWhileTheAgentWorks(t *testing.T) {
	tx := locales.In("en")
	tt, m, _ := chatRunWith(t, chatOpenEnded)
	list, ok := tt.Find(tx.ChatList())
	if !ok {
		t.Fatal("no list")
	}
	tt.Scroll(list.X+list.W/2, list.Y+list.H/2, 0, -300)
	chatSettle(tt)
	r, ok := tt.Find(tx.ChatToLatest())
	if !ok {
		t.Fatalf("no way back to the latest: %q", tt.Texts())
	}
	if r.W != r.H {
		t.Fatalf("the button isn't round: %v", r)
	}
	crop := func() []color.RGBA {
		img := tt.Image()
		var px []color.RGBA
		for y := int(r.Y) - 2; y < int(r.Y+r.H)+2; y++ {
			for x := int(r.X) - 2; x < int(r.X+r.W)+2; x++ {
				px = append(px, img.RGBAAt(x, y))
			}
		}
		return px
	}
	working := crop()
	uitest.Save(t, tt, "chat-latest-working")
	m.Groups = groups("en", widget.SessionIdle)
	tt.Frame()
	if r2, ok := tt.Find(tx.ChatToLatest()); !ok || r2 != r {
		t.Fatalf("idle, the button moved or went: %v, was %v", r2, r)
	}
	idle := crop()
	uitest.Save(t, tt, "chat-latest-idle")
	differ := 0
	for i := range working {
		a, b := working[i], idle[i]
		d := max(absDiff(a.R, b.R), absDiff(a.G, b.G), absDiff(a.B, b.B))
		if d > 24 {
			differ++
		}
	}
	// The arc is about a quarter of a circle Field across: some 25 pixels at least.
	if differ < 20 {
		t.Fatalf("working and idle look alike: %d pixels differ", differ)
	}
}

// TestChatWhereOpensTheRightIsland: the directory under the box opens the file browser
// there, and the branch the Git tab of the agent's directory, a worktree's here, not the
// session's: the tab bar's branch, the session's, stays as it was.
func TestChatWhereOpensTheRightIsland(t *testing.T) {
	tx := locales.In("en")
	tt, m, did := chatRun(t, func(m *Model) {
		p := m.Chats[m.Shown]
		p.Dir, p.Branch = "/home/u/atlas/.worktrees/paging", "feat/paging"
	})
	if err := tt.Click(tx.ChatDirOpen("~/atlas/.worktrees/paging")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a := lastAction(t, *did); a != (Action{Kind: DoBrowseProject, Dir: "/home/u/atlas/.worktrees/paging"}) {
		t.Fatalf("directory: %+v", a)
	}
	if err := tt.Click(tx.BranchOpenGit("feat/paging")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a := lastAction(t, *did); a != (Action{Kind: DoOpenChanges, Dir: "/home/u/atlas/.worktrees/paging"}) {
		t.Fatalf("branch: %+v", a)
	}
	if _, ok := tt.Find(tx.BranchOpenGit(m.Branch)); !ok {
		t.Fatal("the tab bar's branch went")
	}
}

// TestChatWhereFocusesItsStack: the line under a Chat beside the focused stack opens
// what it names for its own session, which takes the focus first, the right island
// with it.
func TestChatWhereFocusesItsStack(t *testing.T) {
	e := stacksWindow(t, 1600, 900, sideBySide("aa", "bb"), func(m *Model) {
		m.Chats = map[string]*ChatPane{"bb": {Available: true, On: true, Agent: proto.AgentClaude, Phase: ChatLive,
			Send: ChatSendReady, Dir: "/home/u/bb", Branch: "main", Home: "/home/u"}}
	})
	if e.m.Shown != "aa" {
		t.Fatalf("shown %q", e.m.Shown)
	}
	if err := e.Click(e.tx.ChatDirOpen("~/bb")); err != nil {
		t.Fatal(err)
	}
	e.Frame()
	if e.m.Shown != "bb" || len(e.did) == 0 || e.did[len(e.did)-1] != (Action{Kind: DoBrowseProject, Dir: "/home/u/bb"}) {
		t.Fatalf("shown %q, did %+v", e.m.Shown, e.did)
	}
}
