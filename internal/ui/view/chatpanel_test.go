package view

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/proto"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

// chatPanelRun is chatRun with the agent waiting and nothing on the screen yet; show
// puts screen s up as the panel, box n, from the tester's now.
func chatPanelRun(t *testing.T, edit func(m *Model)) (*ui.Tester, *Model, *[]Action, func(s *proto.ChatScreen, box int)) {
	t.Helper()
	tt, m, actions := chatRun(t, func(m *Model) {
		m.Groups = groups("en", widget.SessionWaiting)
		m.Chats[m.Shown].Send = ChatSendWaiting
		if edit != nil {
			edit(m)
		}
	})
	p := m.Chats[m.Shown]
	show := func(s *proto.ChatScreen, box int) {
		waiting := proto.AgentWaitingPermission
		if s.Form != nil && s.Form.Multi {
			waiting = proto.AgentWaitingQuestion
		}
		p.Prompt = ChatPrompt{Open: true, Since: tt.Now(), Screen: ChatScreenClean(s), Waiting: waiting,
			WaitedSince: tt.Now(), Box: box}
		tt.Frame()
		tt.Frame()
	}
	return tt, m, actions, show
}

// chatPanelActs is what the panel asked the app to do.
func chatPanelActs(actions *[]Action) []ChatPromptAct {
	var out []ChatPromptAct
	for _, a := range chatActed(actions, DoChatPromptAct) {
		out = append(out, *a.Prompt)
	}
	return out
}

func chatPanelWant(t *testing.T, actions *[]Action, want ...ChatPromptAct) {
	t.Helper()
	got := chatPanelActs(actions)
	if len(got) != len(want) {
		t.Fatalf("acted %+v, want %+v", got, want)
	}
	for i := range got {
		if got[i].Kind != want[i].Kind || got[i].Token != want[i].Token || !slices.Equal(got[i].Keys, want[i].Keys) ||
			got[i].Option != want[i].Option || got[i].Text != want[i].Text {
			t.Fatalf("acted %+v, want %+v", got, want)
		}
	}
}

// chatPanelIn says that the keyboard is anywhere in the panel that takes it.
func chatPanelIn(tt *ui.Tester) bool {
	tx := locales.In("en")
	return tt.Focused(tx.ChatPanelOptions()) || tt.Focused(tx.ChatPanelOther()) || tt.Focused(tx.ChatPrompt())
}

// TestChatPanelDoesNotTakeTheKeyboard: the panel comes as the terminal's rows did
// (§3.2 rule 8): the keyboard stays where it was, Enter in the empty box goes in only
// once it is armed, and then onto the options, the TUI's cursor chosen.
func TestChatPanelDoesNotTakeTheKeyboard(t *testing.T) {
	tx := locales.In("en")
	tt, m, actions, show := chatPanelRun(t, nil)
	p := m.Chats[m.Shown]
	tt.Type("half a thought")
	tt.Frame()
	show(chatPanelPermission(), 1)
	if !tt.Focused(tx.ChatComposer()) || chatPanelIn(tt) || tt.Focused(termLabel) {
		t.Fatal("the panel took the keyboard")
	}
	// A digit typed on in the box is the box's.
	tt.Type("1")
	tt.Frame()
	tt.Advance(chatPromptArm)
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Frame()
	if chatPanelIn(tt) || p.Draft != "half a thought1" || len(chatPanelActs(actions)) != 0 {
		t.Fatalf("Enter in the box with text: in %v, box %q, acted %+v", chatPanelIn(tt), p.Draft, chatPanelActs(actions))
	}
	p.Draft = ""
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Frame()
	if !tt.Focused(tx.ChatPanelOptions()) || len(chatPanelActs(actions)) != 0 || len(chatActed(actions, DoChatSend)) != 0 {
		t.Fatalf("Enter in the empty box: on the options %v, acted %+v", tt.Focused(tx.ChatPanelOptions()), *actions)
	}
	if !tt.HasText(tx.ChatPanelChoose("Yes")) || !tt.HasText(tx.ChatPanelKeys()) {
		t.Fatalf("in, the TUI's cursor isn't chosen: %q", tt.Texts())
	}
}

// TestChatPanelFromTheEmptyBoxAsItComes: Enter as the panel comes is for what the user
// was doing: nothing.
func TestChatPanelFromTheEmptyBoxAsItComes(t *testing.T) {
	tx := locales.In("en")
	tt, _, actions, show := chatPanelRun(t, nil)
	show(chatPanelPermission(), 1)
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Frame()
	if chatPanelIn(tt) || !tt.Focused(tx.ChatComposer()) || len(*actions) != 0 {
		t.Fatalf("Enter as it came: in %v, acted %+v", chatPanelIn(tt), *actions)
	}
}

// TestChatPanelTabPassesBy: Tab, round the whole window either way, never stops in the
// panel, armed or not, till the user goes in (§3.2 rule 8).
func TestChatPanelTabPassesBy(t *testing.T) {
	tt, _, _, show := chatPanelRun(t, nil)
	show(chatPanelPermission(), 1)
	round := func(when string) {
		t.Helper()
		for _, mods := range []ui.Modifiers{0, ui.Shift} {
			for i := 0; i < 120; i++ {
				tt.Key(mods, ui.KeyTab)
				tt.Frame()
				if chatPanelIn(tt) || tt.Focused(locales.In("en").ChatPanelChooseFirst()) {
					t.Fatalf("%s: Tab %d (mods %v) went into the panel", when, i, mods)
				}
			}
		}
	}
	round("as it came")
	tt.Advance(chatPromptArm)
	tt.Frame()
	round("armed")
}

// chatPanelGoIn goes into the panel from the empty box, once it is armed.
func chatPanelGoIn(t *testing.T, tt *ui.Tester) {
	t.Helper()
	tt.Advance(chatPromptArm)
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Frame()
	if !tt.Focused(locales.In("en").ChatPanelOptions()) {
		t.Fatalf("Enter in the empty box didn't go in: %q", tt.Texts())
	}
}

// TestChatPanelDigitAnswers: in, a digit answers with the option it names at once
// (ADR-0124 §3); none while the prompt is armed anew or an answer is on its way.
func TestChatPanelDigitAnswers(t *testing.T) {
	tt, m, actions, show := chatPanelRun(t, nil)
	p := m.Chats[m.Shown]
	show(chatPanelPermission(), 1)
	chatPanelGoIn(t, tt)
	tt.Key(0, ui.Key0+2)
	tt.Frame()
	chatPanelWant(t, actions, ChatPromptAct{Kind: ChatPromptKeysAnswer, Token: chatPanelToken, Keys: []string{"2"}, Option: 1})
	// The app says the answer is on its way: digits do nothing.
	p.Prompt.Doing = ChatPromptAnswering
	tt.Frame()
	tt.Key(0, ui.Key0+3)
	tt.Frame()
	if len(chatPanelActs(actions)) != 1 {
		t.Fatalf("a digit while answering: %+v", chatPanelActs(actions))
	}
	// A digit no option has is nothing either.
	p.Prompt.Doing = ChatPromptIdle
	tt.Frame()
	tt.Key(0, ui.Key0+7)
	tt.Frame()
	if len(chatPanelActs(actions)) != 1 {
		t.Fatalf("a digit no option has: %+v", chatPanelActs(actions))
	}
}

// TestChatPanelNextKeepsTheKeyboard: the next prompt in the panel's place keeps the
// keyboard in it, armed anew, the TUI's cursor chosen (ADR-0124 §4).
func TestChatPanelNextKeepsTheKeyboard(t *testing.T) {
	tx := locales.In("en")
	tt, _, actions, show := chatPanelRun(t, nil)
	show(chatPanelPermission(), 1)
	chatPanelGoIn(t, tt)
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	if !tt.HasText(tx.ChatPanelChooseNth(2)) {
		t.Fatalf("Down didn't choose the second: %q", tt.Texts())
	}
	show(chatPanelPlan(), 2)
	if !tt.Focused(tx.ChatPanelOptions()) {
		t.Fatal("the next prompt took the keyboard out of the panel")
	}
	if !tt.HasText(tx.ChatPanelChoose("Yes, and use auto mode")) {
		t.Fatalf("the next prompt doesn't start at the TUI's cursor: %q", tt.Texts())
	}
	tt.Key(0, ui.Key0+1)
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if len(chatPanelActs(actions)) != 0 {
		t.Fatalf("keys as the next came: %+v", chatPanelActs(actions))
	}
	tt.Advance(chatPromptArm)
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	chatPanelWant(t, actions, ChatPromptAct{Kind: ChatPromptKeysAnswer, Token: chatPanelToken, Keys: []string{"1"}, Option: 0})
}

// TestChatPanelEscLeaves: Esc goes back to the list and presses nothing (ADR-0124 §3).
func TestChatPanelEscLeaves(t *testing.T) {
	tx := locales.In("en")
	tt, _, actions, show := chatPanelRun(t, nil)
	show(chatPanelPermission(), 1)
	chatPanelGoIn(t, tt)
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Frame()
	if !tt.Focused(tx.ChatList()) || chatPanelIn(tt) || len(*actions) != 0 {
		t.Fatalf("Esc: list %v, in %v, acted %+v", tt.Focused(tx.ChatList()), chatPanelIn(tt), *actions)
	}
	// Out, Enter in the list goes in again.
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Frame()
	if !tt.Focused(tx.ChatPanelOptions()) {
		t.Fatal("Enter in the list didn't go back in")
	}
}

// TestChatPanelClickChooses: a click on an option goes in and chooses it; the button
// answers (ADR-0124 §3). As it comes, a click does neither.
func TestChatPanelClickChooses(t *testing.T) {
	tx := locales.In("en")
	tt, _, actions, show := chatPanelRun(t, nil)
	show(chatPanelPermission(), 1)
	second := "Yes, and don't ask again for go test commands in /home/u/atlas"
	if err := tt.Click(second); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if chatPanelIn(tt) || tt.HasText(tx.ChatPanelChooseNth(2)) || len(*actions) != 0 {
		t.Fatalf("a click as it came: in %v, acted %+v", chatPanelIn(tt), *actions)
	}
	tt.Advance(chatPromptArm)
	tt.Frame()
	if err := tt.Click(second); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if !tt.Focused(tx.ChatPanelOptions()) || !tt.HasText(tx.ChatPanelChooseNth(2)) || len(*actions) != 0 {
		t.Fatalf("a click: on the options %v, acted %+v, %q", tt.Focused(tx.ChatPanelOptions()), *actions, tt.Texts())
	}
	if err := tt.Click(tx.ChatPanelChooseNth(2)); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	chatPanelWant(t, actions, ChatPromptAct{Kind: ChatPromptKeysAnswer, Token: chatPanelToken, Keys: []string{"2"}, Option: 1})
}

// chatAboutThis is Claude's option that the panel leaves out.
const chatAboutThis = "Chat about this"

// TestChatPanelMultiTicks: on a multiple choice page a click ticks, Space ticks the one
// chosen, and the button goes to the next page; Claude's "Chat about this" isn't there,
// agy's is (ADR-0124 §2).
func TestChatPanelMultiTicks(t *testing.T) {
	tx := locales.In("en")
	tt, m, actions, show := chatPanelRun(t, nil)
	show(chatPanelQuestion(), 1)
	if tt.HasText(chatAboutThis) {
		t.Fatalf("Claude's %q shows", chatAboutThis)
	}
	tt.Advance(chatPromptArm)
	tt.Frame()
	if err := tt.Click("The URL state"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	tt.Key(0, ui.KeySpace)
	tt.Frame()
	// Enter sends the chosen one's keys, as the TUI's own Enter on it would: a tick.
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if err := tt.Click(tx.ChatPanelNext()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tick := ChatPromptAct{Kind: ChatPromptKeysTick, Token: chatPanelToken, Keys: []string{"3"}, Option: 2}
	chatPanelWant(t, actions, tick, tick, tick,
		ChatPromptAct{Kind: ChatPromptKeysNext, Token: chatPanelToken, Keys: []string{"Right"}, Option: -1})
	m.Chats[m.Shown].Agent = proto.AgentAgy
	tt.Frame()
	if !tt.HasText(chatAboutThis) {
		t.Fatalf("agy's %q doesn't show: %q", chatAboutThis, tt.Texts())
	}
}

// TestChatPanelWords: another answer, written in the panel's field, goes with Enter or
// the button, as a denial here; a click on the field as the user is out goes in first.
func TestChatPanelWords(t *testing.T) {
	tx := locales.In("en")
	tt, m, actions, show := chatPanelRun(t, nil)
	p := m.Chats[m.Shown]
	show(chatPanelPermission(), 1)
	tt.Advance(chatPromptArm)
	tt.Frame()
	if err := tt.Click(tx.ChatPanelOther()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if !chatPanelIn(tt) || len(*actions) != 0 {
		t.Fatalf("a click on the field: in %v, acted %+v", chatPanelIn(tt), *actions)
	}
	if err := tt.Click(tx.ChatPanelOther()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.Focused(tx.ChatPanelOther()) {
		t.Fatal("a click on the field, in, didn't give it the keyboard")
	}
	tt.Type("Run only TestTagFilter first")
	tt.Frame()
	if !tt.HasText(tx.ChatPanelDenyWithWords()) {
		t.Fatalf("the button doesn't say it denies: %q", tt.Texts())
	}
	// Digits in the field are words.
	tt.Type(" 2")
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	chatPanelWant(t, actions, ChatPromptAct{Kind: ChatPromptWords, Token: chatPanelToken, Option: -1,
		Text: "Run only TestTagFilter first 2"})
	if p.PromptWords != "Run only TestTagFilter first 2" {
		t.Fatalf("the words went from the field before the app took them: %q", p.PromptWords)
	}
}

// TestChatPanelFromTheTerminalsRows: the user in the terminal's rows of a prompt read
// with no form, the next read has one: the panel takes their place and the keyboard
// goes onto its options, the TUI's cursor chosen (ADR-0124 §1); it is armed anew.
func TestChatPanelFromTheTerminalsRows(t *testing.T) {
	tx := locales.In("en")
	tt, m, actions, show := chatPanelRun(t, nil)
	p := m.Chats[m.Shown]
	p.Prompt = ChatPrompt{Open: true, First: 2, Last: 8, Since: tt.Now()}
	tt.Frame()
	tt.Advance(chatPromptArm)
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Frame()
	if !tt.Focused(termLabel) {
		t.Fatal("Enter didn't go into the terminal's rows")
	}
	show(chatPanelPermission(), 1)
	if !tt.Focused(tx.ChatPanelOptions()) || tt.Focused(termLabel) {
		t.Fatalf("the keyboard didn't go onto the panel: terminal %v", tt.Focused(termLabel))
	}
	if !tt.HasText(tx.ChatPanelChoose("Yes")) {
		t.Fatalf("the TUI's cursor isn't chosen: %q", tt.Texts())
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if len(chatPanelActs(actions)) != 0 {
		t.Fatalf("Enter as the panel came: %+v", chatPanelActs(actions))
	}
	// And back: the next read has no form, the rows take the panel's place, and the
	// keyboard goes back to the list, as from one terminal prompt to the next.
	tt.Advance(100 * time.Millisecond)
	p.Prompt = ChatPrompt{Open: true, First: 2, Last: 8, Since: tt.Now(), Box: 2}
	tt.Frame()
	tt.Frame()
	if tt.Focused(termLabel) || chatPanelIn(tt) || !tt.Focused(tx.ChatList()) {
		t.Fatalf("from the panel to the rows: terminal %v, panel %v, list %v", tt.Focused(termLabel), chatPanelIn(tt), tt.Focused(tx.ChatList()))
	}
}

func chatPanelLines(rows ...string) [][]proto.ChatSpan {
	out := make([][]proto.ChatSpan, len(rows))
	for i, r := range rows {
		if r != "" {
			out[i] = []proto.ChatSpan{{Text: r}}
		}
	}
	return out
}

func chatPanelTexts(lines [][]proto.ChatSpan) []string {
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = chatRowText(l)
	}
	return out
}

func TestChatScreenUpper(t *testing.T) {
	got := chatPanelTexts(chatScreenUpper(chatPanelPermission().Lines, "Do you want to proceed?"))
	want := []string{" Bash command", "", "   go test ./internal/search/... -run 'TestTagFilter|TestSearchPage' -count=1",
		"   Run the search package's tests"}
	if !slices.Equal(got, want) {
		t.Fatalf("upper %q, want %q", got, want)
	}
	// The question is the row over the options: a rule under the top edge before it
	// is left out with the edge.
	got = chatPanelTexts(chatScreenUpper(chatPanelLines(strings.Repeat("─", 40), " Edit file", " src/a.go", "", " Apply?", " ❯ 1. Yes", "   2. No"), "Apply?"))
	if !slices.Equal(got, []string{" Edit file", " src/a.go"}) {
		t.Fatalf("upper %q", got)
	}
	// No question read: nothing over the options.
	if got := chatScreenUpper(chatPanelPermission().Lines, ""); got != nil {
		t.Fatalf("upper with no question %q", chatPanelTexts(got))
	}
}

func TestChatDedent(t *testing.T) {
	got := chatPanelTexts(chatDedent(chatPanelLines("   go test", "", "     -run x")))
	if !slices.Equal(got, []string{"go test", "", "  -run x"}) {
		t.Fatalf("dedent %q", got)
	}
}

func TestChatPlanMatches(t *testing.T) {
	upper := chatScreenUpper(chatPanelPlan().Lines, "Would you like to proceed?")
	if !chatPlanMatches(chatPanelPlanMarkdown, upper) {
		t.Fatalf("the record's plan doesn't match the screen's %q", chatPanelTexts(upper))
	}
	if chatPlanMatches("# Another plan\n\nSomething else entirely.", upper) {
		t.Fatal("another plan matches the screen")
	}
}

func TestChatPanelShown(t *testing.T) {
	f := chatPanelQuestion().Form
	if got := chatPanelShown(proto.AgentClaude, f); !slices.Equal(got, []int{0, 1, 2}) {
		t.Fatalf("Claude's shown %v", got)
	}
	if got := chatPanelShown(proto.AgentAgy, f); !slices.Equal(got, []int{0, 1, 2, 3}) {
		t.Fatalf("agy's shown %v", got)
	}
}

// TestChatTermColor: the 16 colors from the terminal's palette, the rest by hue onto
// them, a background as a wash; none for the default.
func TestChatTermColor(t *testing.T) {
	tok := theme.Resolve(false, ui.Preferences{}, theme.Settings{})
	pal := tok.Terminal.Theme.Palette
	if _, ok := chatTermColor(tok, nil, false); ok {
		t.Fatal("a color for the default")
	}
	if c, ok := chatTermColor(tok, &proto.ChatColor{Index: 4}, false); !ok || c != pal[4] {
		t.Fatalf("index 4: %v %v, want %v", c, ok, pal[4])
	}
	// xterm 196 is a pure red.
	if c, ok := chatTermColor(tok, &proto.ChatColor{Index: 196}, false); !ok || c != pal[1] {
		t.Fatalf("index 196: %v %v, want red %v", c, ok, pal[1])
	}
	if c, ok := chatTermColor(tok, &proto.ChatColor{Index: 4}, true); !ok || c == pal[4] {
		t.Fatalf("a background isn't a wash: %v %v", c, ok)
	}
}

// TestChatPanelFieldEnterIsTheField: Enter in the field answers with what is in it as
// Enter comes, typed in the same frame or not, in place of the option chosen.
func TestChatPanelFieldEnterIsTheField(t *testing.T) {
	tx := locales.In("en")
	tt, _, actions, show := chatPanelRun(t, nil)
	show(chatPanelPermission(), 1)
	chatPanelGoIn(t, tt)
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	if err := tt.Click(tx.ChatPanelOther()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.Focused(tx.ChatPanelOther()) {
		t.Fatal("a click on the field, in, didn't give it the keyboard")
	}
	tt.Type("deny it")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	chatPanelWant(t, actions, ChatPromptAct{Kind: ChatPromptWords, Token: chatPanelToken, Option: -1, Text: "deny it"})
}

// TestChatPanelHeldTakesNoKeys: while the prompt is held, or an answer is on its way,
// the panel's keys do nothing, not even move the choice; Esc still leaves.
func TestChatPanelHeldTakesNoKeys(t *testing.T) {
	tx := locales.In("en")
	tt, m, actions, show := chatPanelRun(t, nil)
	p := m.Chats[m.Shown]
	show(chatPanelPermission(), 1)
	chatPanelGoIn(t, tt)
	for _, held := range []func(){
		func() { p.Prompt.Hold = true },
		func() { p.Prompt.Doing = ChatPromptAnswering },
	} {
		held()
		tt.Frame()
		tt.Key(0, ui.KeyDown)
		tt.Key(0, ui.Key0+2)
		tt.Key(0, ui.KeyEnter)
		tt.Frame()
		p.Prompt.Hold, p.Prompt.Doing = false, ChatPromptIdle
		tt.Frame()
		if len(chatPanelActs(actions)) != 0 || !tt.HasText(tx.ChatPanelChoose("Yes")) {
			t.Fatalf("keys while held: acted %+v, %q", chatPanelActs(actions), tt.Texts())
		}
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	chatPanelWant(t, actions, ChatPromptAct{Kind: ChatPromptKeysAnswer, Token: chatPanelToken, Keys: []string{"1"}, Option: 0})
	p.Prompt.Hold = true
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Frame()
	if !tt.Focused(tx.ChatList()) {
		t.Fatal("Esc while held didn't leave")
	}
}

// TestChatPanelButtonKeepsTheKeyboard: the button, pressed, gives way to its spinner;
// the keyboard stays in the panel, for the next prompt (ADR-0124 §4).
func TestChatPanelButtonKeepsTheKeyboard(t *testing.T) {
	tx := locales.In("en")
	tt, m, actions, show := chatPanelRun(t, nil)
	p := m.Chats[m.Shown]
	show(chatPanelPermission(), 1)
	chatPanelGoIn(t, tt)
	if err := tt.Click(tx.ChatPanelChoose("Yes")); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	chatPanelWant(t, actions, ChatPromptAct{Kind: ChatPromptKeysAnswer, Token: chatPanelToken, Keys: []string{"1"}, Option: 0})
	p.Prompt.Doing = ChatPromptAnswering
	tt.Frame()
	tt.Frame()
	if !chatPanelIn(tt) {
		t.Fatal("the button's spinner took the keyboard out of the panel")
	}
	tt.Advance(100 * time.Millisecond)
	show(chatPanelPlan(), 2)
	if !tt.Focused(tx.ChatPanelOptions()) {
		t.Fatal("the next prompt isn't on the keyboard")
	}
}

// TestChatPanelWordsCloseAMultipleChoice: words in the field of a multiple choice page
// with none of its own go as a message, the page closed, whatever is chosen (ADR-0050).
func TestChatPanelWordsCloseAMultipleChoice(t *testing.T) {
	tx := locales.In("en")
	tt, _, actions, show := chatPanelRun(t, nil)
	s := chatPanelQuestion()
	s.Form.Input = nil
	show(s, 1)
	chatPanelGoIn(t, tt)
	if err := tt.Click(tx.ChatPanelOther()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Type("none of these")
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	chatPanelWant(t, actions, ChatPromptAct{Kind: ChatPromptWords, Token: chatPanelToken, Option: -1, Text: "none of these"})
}

// TestChatPanelRawWithNothingAbove: with no question read, so nothing over the options,
// the whole screen is still a click away.
func TestChatPanelRawWithNothingAbove(t *testing.T) {
	tx := locales.In("en")
	tt, _, _, show := chatPanelRun(t, nil)
	s := chatPanelPermission()
	s.Form.Question = ""
	show(s, 1)
	if !tt.HasText(tx.ChatPanelExpandRaw()) {
		t.Fatalf("no way to the whole screen: %q", tt.Texts())
	}
}

// TestChatPanelEnterActTakesTheField: Enter answers with the field as it comes, which
// the model may not have caught up with.
func TestChatPanelEnterActTakesTheField(t *testing.T) {
	tx := locales.In("en")
	p := &ChatPane{PromptWords: "deny"}
	s := ChatScreenClean(chatPanelPermission())
	p.Prompt = ChatPrompt{Open: true, Screen: s, Box: 1}
	f := s.Form
	shown := chatPanelShown(proto.AgentClaude, f)
	var got []ChatPromptAct
	press := func(kind ChatPromptActKind, keys []string, option int, text string) {
		got = append(got, ChatPromptAct{Kind: kind, Keys: keys, Option: option, Text: text})
	}
	a := chatPanelEnterAct(tx, p, f, shown, 0, "deny it")
	if a.do == nil {
		t.Fatal("Enter in the field does nothing")
	}
	a.do(press)
	if len(got) != 1 || got[0].Kind != ChatPromptWords || got[0].Text != "deny it" || got[0].Option != -1 {
		t.Fatalf("Enter with the field %q: %+v", "deny it", got)
	}
	// An empty field is the choice.
	got = nil
	chatPanelEnterAct(tx, p, f, shown, 0, " ").do(press)
	if len(got) != 1 || got[0].Kind != ChatPromptKeysAnswer || got[0].Option != 0 {
		t.Fatalf("Enter with the field empty: %+v", got)
	}
}

// TestChatPanelSaidOverTheWait: what came of the panel's last answer shows in the status
// line, over the wait, while the prompt is gone or in the terminal's rows.
func TestChatPanelSaidOverTheWait(t *testing.T) {
	tx := locales.In("en")
	tt, m, _, _ := chatPanelRun(t, nil)
	p := m.Chats[m.Shown]
	tt.Frame()
	if !tt.HasText(tx.ChatWaiting()) {
		t.Fatalf("no wait in the status line: %q", tt.Texts())
	}
	p.PromptSaid = ChatSendPromptUnsure
	tt.Frame()
	if !tt.HasText(tx.ChatSendPromptUnsure()) || tt.HasText(tx.ChatWaiting()) {
		t.Fatalf("the status line doesn't say what came of the answer: %q", tt.Texts())
	}
}
