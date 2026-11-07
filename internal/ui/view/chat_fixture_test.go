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

func chatFloat(f float64) *float64 { return &f }

// chatFixtureRows is an afternoon's turn in a record: what the record says of one,
// in the order it does.
func chatFixtureRows(l lang) []proto.ChatRow {
	return []proto.ChatRow{
		{Offset: 100, Kind: proto.ChatKindUser, Text: l.s(
			"搜索结果页的标签筛选有时候不生效：选中两个标签后，列表还是显示全部结果，刷新一下才对。帮我看看。",
			"The tag filter on the search page sometimes does nothing: with two tags chosen the list still shows everything until a reload. Take a look.")},
		{Offset: 200, Kind: proto.ChatKindThinking, Text: l.s(
			"先找筛选状态存在哪。useEffect 的依赖如果是同一个对象，就不会重新请求。",
			"First find where the filter state lives. An effect whose dependency stays the same object won't fetch again."), DurationMs: chatFloat(8000)},
		{Offset: 300, Kind: proto.ChatKindToolUse, ToolID: "t1", Tool: "Grep", Summary: "useTagFilter src/", Text: "useTagFilter src/"},
		{Offset: 310, Kind: proto.ChatKindToolResult, ToolID: "t1", Text: "src/search/useTagFilter.ts:12\nsrc/search/SearchPage.tsx:40"},
		{Offset: 400, Kind: proto.ChatKindToolUse, ToolID: "t2", Tool: "Read", Summary: "src/search/useTagFilter.ts", Text: "src/search/useTagFilter.ts"},
		{Offset: 410, Kind: proto.ChatKindToolResult, ToolID: "t2", Text: "const [tags, setTags] = useState(new Set<string>())\nuseEffect(() => { refetch() }, [tags])"},
		{Offset: 500, Kind: proto.ChatKindText, Text: l.s(
			"找到原因了。`useTagFilter` 把选中的标签存在 `Set` 里，而 effect 的依赖比较的是引用：\n\n"+
				"```ts\nconst [tags, setTags] = useState(new Set<string>())\nuseEffect(() => { refetch() }, [tags])\n```\n\n"+
				"`tags.add(id)` 改的是同一个对象，所以 effect 不会重新运行。修复分两步：\n\n"+
				"1. 每次更新都新建一个 `Set`。\n2. 给这个行为补一个测试，写法见 [React 文档](https://react.dev/learn/updating-objects-in-state)。\n\n"+
				"> 旧写法在单选时碰巧能工作，因为切换标签时组件会重新挂载。",
			"Found it. `useTagFilter` keeps the chosen tags in a `Set`, and the effect compares its dependency by reference:\n\n"+
				"```ts\nconst [tags, setTags] = useState(new Set<string>())\nuseEffect(() => { refetch() }, [tags])\n```\n\n"+
				"`tags.add(id)` changes the same object, so the effect doesn't run again. The fix takes two steps:\n\n"+
				"1. Make a new `Set` on every update.\n2. Add a test of it, as in the [React docs](https://react.dev/learn/updating-objects-in-state).\n\n"+
				"> The old code happened to work with one tag, as changing it mounted the component anew.")},
		{Offset: 600, Kind: proto.ChatKindToolUse, ToolID: "t3", Tool: "Edit", Summary: "src/search/useTagFilter.ts", Text: "- tags.add(id)\n+ setTags(new Set(tags).add(id))"},
		{Offset: 610, Kind: proto.ChatKindToolResult, ToolID: "t3", Text: "The file src/search/useTagFilter.ts has been updated."},
		{Offset: 700, Kind: proto.ChatKindToolUse, ToolID: "t4", Tool: "Bash", Summary: "pnpm test search", Text: "pnpm test search"},
		{Offset: 710, Kind: proto.ChatKindToolResult, ToolID: "t4", Error: true, Text: "FAIL src/search/SearchPage.test.tsx\n  expected 2 results, got 7"},
		{Offset: 800, Kind: proto.ChatKindToolUse, ToolID: "t5", Tool: "Bash", Summary: "pnpm test search -u", Text: "pnpm test search -u"},
		{Offset: 810, Kind: proto.ChatKindToolResult, ToolID: "t5", Text: "Tests  14 passed (14)"},
		{Offset: 900, Kind: proto.ChatKindText, Text: l.s(
			"修好了，搜索相关的 14 个测试都通过。**没有动**请求层，只改了 `useTagFilter.ts`。",
			"Fixed: all 14 search tests pass. The fetching code is **untouched**, only `useTagFilter.ts` changed.")},
		{Offset: 950, Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeTurnEnd, DurationMs: chatFloat(94000)},
		{Offset: 1000, Kind: proto.ChatKindUser, Text: l.s("再把筛选条件同步到 URL，截图里是我想要的样子。", "Now keep the filter in the URL too, as in the screenshot."), Images: 1},
		{Offset: 1100, Kind: proto.ChatKindToolUse, ToolID: "t6", Tool: "Read", Summary: "src/search/SearchPage.tsx", Text: "src/search/SearchPage.tsx"},
	}
}

// chatModel is the main window with its first session showing its Chat.
func chatModel(t testing.TB, l lang, now time.Time) *Model {
	m := mainModel(t, l, now, false)
	p := &ChatPane{Available: true, On: true, Phase: ChatLive, Activity: now.Add(-12 * time.Second)}
	p.Reset(chatFixtureRows(l))
	m.Chats = map[string]*ChatPane{m.Shown: p}
	return m
}

var chatScreens = []screen{
	{name: "main-chat", w: 1440, h: 900, model: chatModel,
		want: func(tx locales.Messages) []string {
			return []string{tx.ChatBackToTerminal(), tx.ChatRunning(tx.ChatSeconds("12"))}
		}},
	// A tool's call and result open under its line, the failed one's in Danger.
	{name: "main-chat-open", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := chatModel(t, l, now)
			p := m.Chats[m.Shown]
			p.open = map[ChatKey]bool{{Offset: 700}: true, {Offset: 200}: true}
			return m
		},
		// The pointer over the last reply, whose copy button comes.
		act: func(tt *ui.Tester) {
			for _, s := range tt.Texts() {
				if r, ok := tt.Find(s); ok && strings.Contains(s, "14") {
					tt.Move(r.X+r.W/2, r.Y+r.H/2)
					break
				}
			}
			tt.Frame()
		},
		want: func(tx locales.Messages) []string { return []string{tx.ChatInput(), tx.ChatOutput()} }},
	// All that happens around a conversation, and what doesn't fit: a tool's long line
	// ends in an ellipsis, a token too long for its bubble wraps, and cut text says so.
	{name: "main-chat-notices", w: 1100, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := chatModel(t, l, now)
			m.Panes.RightHidden = true
			m.Groups = groups(l, widget.SessionWaiting)
			p := m.Chats[m.Shown]
			long := strings.Repeat("0123456789abcdef", 16)
			p.Reset([]proto.ChatRow{
				{Offset: 1, Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeCompacted},
				{Offset: 2, Kind: proto.ChatKindUser, Text: l.s("这个标识符放不下：", "This token won't fit: ") + long},
				{Offset: 3, Kind: proto.ChatKindToolUse, ToolID: "t1", Tool: "Bash", Summary: "grep -rn " + long, Text: "grep -rn " + long},
				{Offset: 4, Kind: proto.ChatKindToolResult, ToolID: "t1", Text: l.s("输出的开头", "The start of the output"), Truncated: true},
				{Offset: 5, Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeInterrupted},
				{Offset: 6, Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeAPIError, Text: l.s("API 错误：请求被限流（429）", "API error: rate limited (429)")},
				{Offset: 7, Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeCommand, Text: "/cost\nTotal cost: $0.42"},
				{Offset: 8, Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeTask, Text: l.s("后台任务 build 完成", "Background task build finished")},
				{Offset: 9, Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeInfo, Text: l.s("已切换到 plan 模式", "Switched to plan mode")},
				{Offset: 10, Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeSkipped},
				{Offset: 11, Kind: proto.ChatKindText, Text: l.s("回复也可能被截断。", "A reply can be cut too."), Truncated: true},
				{Offset: 12, Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeTurnEnd, DurationMs: chatFloat(4100000)},
			})
			p.open = map[ChatKey]bool{{Offset: 3}: true}
			return m
		},
		want: func(tx locales.Messages) []string {
			return []string{tx.ChatWaiting(), tx.ChatTruncated(), tx.ChatCompacted(), tx.ChatInterrupted(), tx.ChatSkipped()}
		}},
	// Past its width the text stays in a column in the middle; the window is wide for it.
	{name: "main-chat-wide", w: 2200, h: 900, model: chatModel,
		want: func(tx locales.Messages) []string { return []string{tx.ChatBackToTerminal()} }},
	{name: "main-chat-gone", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := chatModel(t, l, now)
			m.Chats[m.Shown].Phase = ChatGone
			return m
		},
		want: func(tx locales.Messages) []string { return []string{tx.ChatGoneTitle(), tx.ChatBackToTerminal()} }},
}
