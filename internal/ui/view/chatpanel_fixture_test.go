package view

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/proto"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/widget"
)

// chatPanelToken is a screen's token in the panel's fixtures.
var chatPanelToken = strings.Repeat("a", proto.ChatTokenHexChars)

func chatPanelSpan(s string) proto.ChatSpan { return proto.ChatSpan{Text: s} }

func chatPanelBool(b bool) *bool { return &b }

// chatPanelPermission is Claude Code's permission for a command (S10), as the server
// reads it with content (protocol §6.14): its rows, styled, and its form.
func chatPanelPermission() *proto.ChatScreen {
	blue, cyan := &proto.ChatColor{Index: 4}, &proto.ChatColor{Index: 6}
	sp := chatPanelSpan
	return &proto.ChatScreen{Token: chatPanelToken, Lines: [][]proto.ChatSpan{
		{{Text: strings.Repeat("─", 110), FG: blue}},
		{sp(" "), {Text: "Bash command", Bold: true, FG: blue}},
		{},
		{sp("   go test ./internal/search/... -run 'TestTagFilter|TestSearchPage' -count=1")},
		{{Text: "   Run the search package's tests", Dim: true}},
		{},
		{sp(" Do you want to proceed?")},
		{{Text: " ❯ 1. Yes", FG: cyan}},
		{sp("   2. Yes, and don't ask again for "), {Text: "go test", Bold: true}, sp(" commands in "), {Text: "/home/u/atlas", Bold: true}},
		{sp("   3. No, and tell Claude what to do differently "), {Text: "(esc)", Dim: true}},
		{},
		{{Text: " Esc to cancel · Tab to amend", Dim: true}},
	}, Form: &proto.ChatForm{
		Question: "Do you want to proceed?",
		Options: []proto.ChatFormOption{
			{Label: "Yes", Keys: []string{"1"}, Current: true},
			{Label: "Yes, and don't ask again for go test commands in /home/u/atlas", Keys: []string{"2"}},
			{Label: "No, and tell Claude what to do differently", Keys: []string{"3"}},
		},
		Input:  &proto.ChatFormInput{Kind: proto.ChatFormInputDeny, Submit: true},
		Cancel: []string{"Escape"},
	}}
}

// chatPanelQuestion is a page of Claude Code's AskUserQuestion that takes several
// answers, one ticked, with its own field and Claude's "Chat about this".
func chatPanelQuestion() *proto.ChatScreen {
	sp := chatPanelSpan
	dim := func(s string) proto.ChatSpan { return proto.ChatSpan{Text: s, Dim: true} }
	return &proto.ChatScreen{Token: chatPanelToken, Lines: [][]proto.ChatSpan{
		{sp(strings.Repeat("▔", 110))},
		{sp(" ←  ☐ Scope  ☐ Tests  ✔ Submit  →")},
		{},
		{sp(" Which parts should the fix cover?")},
		{},
		{{Text: " ❯ 1. [ ] The tag filter", FG: &proto.ChatColor{Index: 6}}},
		{dim("      Compare the selected tags by value, not by reference")},
		{sp("   2. [✔] The search page")},
		{dim("      Re-run the search as the filter changes")},
		{sp("   3. [ ] The URL state")},
		{dim("      Keep the tags in the query string")},
		{sp("   4. [ ] Type something")},
		{},
		{sp("   5. Chat about this")},
	}, Form: &proto.ChatForm{
		Question: "Which parts should the fix cover?",
		Multi:    true,
		Options: []proto.ChatFormOption{
			{Label: "The tag filter", Detail: "Compare the selected tags by value, not by reference", Keys: []string{"1"}, Current: true, Checked: chatPanelBool(false)},
			{Label: "The search page", Detail: "Re-run the search as the filter changes", Keys: []string{"2"}, Checked: chatPanelBool(true)},
			{Label: "The URL state", Detail: "Keep the tags in the query string", Keys: []string{"3"}, Checked: chatPanelBool(false)},
			{Label: "Chat about this", Keys: []string{"5"}},
		},
		Input:  &proto.ChatFormInput{Kind: proto.ChatFormInputAnswer, Checked: chatPanelBool(false)},
		Next:   []string{"Right"},
		Cancel: []string{"Escape"},
	}}
}

// chatPanelPlanMarkdown is the plan the fixture's agent asks to leave plan mode with.
const chatPanelPlanMarkdown = "# Fix the tag filter\n\n" +
	"The filter compares the selected tags as a Set by reference, so a new Set with the same tags never matches.\n\n" +
	"1. Compare the selected tags by value in `useTagFilter`.\n" +
	"2. Re-run the search when the filter changes, not only on submit.\n" +
	"3. Keep the tags in the query string, so a reload keeps them.\n" +
	"4. Add a test for each: the filter, the search page, the URL state.\n\n" +
	"## Out of scope\n\n" +
	"- The tag editor's layout.\n" +
	"- Saved searches.\n"

// chatPanelPlan is Claude Code's prompt to leave plan mode, the plan's start on it.
func chatPanelPlan() *proto.ChatScreen {
	sp := chatPanelSpan
	return &proto.ChatScreen{Token: chatPanelToken, Lines: [][]proto.ChatSpan{
		{sp(strings.Repeat("─", 110))},
		{sp(" "), {Text: "Ready to code?", Bold: true}},
		{},
		{sp(" Here is Claude's plan:")},
		{sp(" " + strings.Repeat("╌", 108))},
		{sp(" Fix the tag filter")},
		{},
		{sp(" The filter compares the selected tags as a Set by reference, so a new Set with the")},
		{sp(" same tags never matches.")},
		{sp(" " + strings.Repeat("╌", 108))},
		{},
		{sp(" Would you like to proceed?")},
		{},
		{sp(" ❯ 1. Yes, and use auto mode")},
		{sp("   2. Yes, manually approve edits")},
		{sp("   3. No, keep planning")},
	}, Form: &proto.ChatForm{
		Question: "Would you like to proceed?",
		Options: []proto.ChatFormOption{
			{Label: "Yes, and use auto mode", Keys: []string{"1"}, Current: true},
			{Label: "Yes, manually approve edits", Keys: []string{"2"}},
			{Label: "No, keep planning", Keys: []string{"3"}},
		},
		Input:  &proto.ChatFormInput{Kind: proto.ChatFormInputRevise, Submit: true},
		Cancel: []string{"Escape"},
	}}
}

// chatPanelModel is chatModel waiting on screen s, read with content: the panel shows,
// there since a second ago, the agent waiting for three minutes.
func chatPanelModel(t testing.TB, l lang, now time.Time, s *proto.ChatScreen, waiting string) *Model {
	m := chatModel(t, l, now)
	m.Groups = groups(l, widget.SessionWaiting)
	p := m.Chats[m.Shown]
	p.Send = ChatSendWaiting
	p.Append([]proto.ChatRow{{Offset: 2000, Kind: proto.ChatKindToolUse, ToolID: "t9", Tool: "Bash",
		Summary: "go test ./internal/search/...", Text: "go test ./internal/search/..."}})
	p.Prompt = ChatPrompt{Open: true, Since: now.Add(-time.Second), Screen: ChatScreenClean(s), Waiting: waiting,
		WaitedSince: now.Add(-3 * time.Minute), Box: 1}
	return m
}

func chatPanelPermissionModel(t testing.TB, l lang, now time.Time) *Model {
	return chatPanelModel(t, l, now, chatPanelPermission(), proto.AgentWaitingPermission)
}

// chatPanelClick clicks what reads s, in whichever of the screens' languages it shows.
func chatPanelClick(tt *ui.Tester, s func(tx locales.Messages) string) {
	for _, l := range []string{"en", "zh-Hans", "en-XA"} {
		if r, ok := tt.Find(s(locales.In(l))); ok {
			tt.ClickAt(r.X+r.W/2, r.Y+r.H/2)
			break
		}
	}
	tt.Frame()
	tt.Frame()
}

var chatPanelScreens = []screen{
	// A permission the server read, as the Chat's own panel (ADR-0124): the command, the
	// question, the options with the digits that answer them, another answer's field.
	{name: "main-chat-panel", w: 1440, h: 900, model: chatPanelPermissionModel,
		want: func(tx locales.Messages) []string {
			return []string{tx.ChatPanelOther(), tx.ChatPanelChooseFirst(), "Do you want to proceed?"}
		}},
	// Gone into by a click on its second option, chosen: the button names it, the keys
	// say what they do.
	{name: "main-chat-panel-in", w: 1440, h: 900, model: chatPanelPermissionModel,
		act: func(tt *ui.Tester) {
			if r, ok := tt.Find("Yes, and don't ask again for go test commands in /home/u/atlas"); ok {
				tt.ClickAt(r.X+r.W/2, r.Y+r.H/2)
			}
			tt.Frame()
			tt.Frame()
		},
		want: func(tx locales.Messages) []string { return []string{tx.ChatPanelChooseNth(2), tx.ChatPanelKeys()} }},
	// Another answer written: the button says it goes as a denial.
	{name: "main-chat-panel-words", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := chatPanelPermissionModel(t, l, now)
			m.Chats[m.Shown].PromptWords = "Run only TestTagFilter first"
			return m
		},
		want: func(tx locales.Messages) []string { return []string{tx.ChatPanelDenyWithWords()} }},
	// A multiple choice page, one ticked and a tick on its way; Claude's "Chat about
	// this" left out.
	{name: "main-chat-panel-multi", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := chatPanelModel(t, l, now, chatPanelQuestion(), proto.AgentWaitingQuestion)
			p := m.Chats[m.Shown]
			p.Prompt.Doing, p.Prompt.Ticking = ChatPromptTicking, 3
			return m
		},
		want: func(tx locales.Messages) []string { return []string{tx.ChatPanelMultiHint(), tx.ChatPanelSyncing()} }},
	// Leaving plan mode: the plan from the record, as Markdown, its start.
	{name: "main-chat-panel-plan", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := chatPanelModel(t, l, now, chatPanelPlan(), proto.AgentWaitingPermission)
			m.Chats[m.Shown].Append([]proto.ChatRow{{Offset: 2100, Kind: proto.ChatKindToolUse, ToolID: "t10",
				Tool: "ExitPlanMode", Summary: "Fix the tag filter", Text: chatPanelPlanMarkdown}})
			return m
		},
		want: func(tx locales.Messages) []string {
			return []string{tx.ChatPanelPlanHeader(13), tx.ChatPanelExpandPlan()}
		}},
	// The answer found another prompt on the screen: nothing went, and the panel says so.
	{name: "main-chat-panel-changed", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := chatPanelPermissionModel(t, l, now)
			m.Chats[m.Shown].Prompt.Notice = ChatPromptChanged
			return m
		},
		want: func(tx locales.Messages) []string { return []string{tx.ChatPanelChangedTitle()} }},
}
