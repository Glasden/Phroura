package view

import (
	"image"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"

	"phroura/internal/proto"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/uitest"
	"phroura/internal/ui/widget"
)

func chatFloat(f float64) *float64 { return &f }

func chatInt(n int) *int { return &n }

// chatFixturePatch is the change of the test the fixture's turn writes: a new file's
// hunk, as the helper makes one of Write's result.
const chatFixturePatch = "@@ -0,0 +1,9 @@\n" +
	"+import { renderHook, act } from '@testing-library/react'\n" +
	"+import { useTagFilter } from './useTagFilter'\n" +
	"+\n" +
	"+test('a second tag fetches again', () => {\n" +
	"+  const { result } = renderHook(() => useTagFilter())\n" +
	"+  act(() => result.current.toggle('a'))\n" +
	"+  act(() => result.current.toggle('b'))\n" +
	"+  expect(result.current.fetches).toBe(3)\n" +
	"+})"

// chatFixtureRows is an afternoon's turn in a record: what the record says of one,
// in the order it does. The turn that runs started 12 seconds before now.
func chatFixtureRows(l lang, now time.Time) []proto.ChatRow {
	at := func(d time.Duration) string { return now.Add(d).UTC().Format(time.RFC3339Nano) }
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
		{Offset: 610, Kind: proto.ChatKindToolResult, ToolID: "t3", Text: "The file src/search/useTagFilter.ts has been updated.",
			Added: chatInt(1), Removed: chatInt(1), Patch: "@@ -18,3 +18,3 @@\n   const toggle = (id: string) => {\n-    tags.add(id)\n+    setTags(new Set(tags).add(id))\n   }"},
		{Offset: 650, Kind: proto.ChatKindToolUse, ToolID: "t7", Tool: "Write", Summary: "src/search/useTagFilter.test.ts", Bytes: chatInt(386),
			Text: "file_path: src/search/useTagFilter.test.ts"},
		{Offset: 660, Kind: proto.ChatKindToolResult, ToolID: "t7", Text: "File created successfully at: src/search/useTagFilter.test.ts",
			Added: chatInt(9), Removed: chatInt(0), Patch: chatFixturePatch},
		{Offset: 700, Kind: proto.ChatKindToolUse, ToolID: "t4", Tool: "Bash", Title: l.s("运行搜索相关的测试", "Run the search tests"), Summary: "pnpm test search", Text: "pnpm test search"},
		{Offset: 710, Kind: proto.ChatKindToolResult, ToolID: "t4", Error: true, Text: "FAIL src/search/SearchPage.test.tsx\n  expected 2 results, got 7"},
		{Offset: 800, Kind: proto.ChatKindToolUse, ToolID: "t5", Tool: "Bash", Title: l.s("更新快照后重跑", "Run them again with new snapshots"), Summary: "pnpm test search -u", Text: "pnpm test search -u"},
		{Offset: 810, Kind: proto.ChatKindToolResult, ToolID: "t5", Text: "Tests  14 passed (14)"},
		{Offset: 900, Kind: proto.ChatKindText, Text: l.s(
			"修好了，搜索相关的 14 个测试都通过。**没有动**请求层，只改了 `useTagFilter.ts`。",
			"Fixed: all 14 search tests pass. The fetching code is **untouched**, only `useTagFilter.ts` changed.")},
		{Offset: 950, Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeTurnEnd, DurationMs: chatFloat(94000)},
		{Offset: 1000, At: at(-12 * time.Second), Kind: proto.ChatKindUser, Text: l.s("再把筛选条件同步到 URL，截图里是我想要的样子。", "Now keep the filter in the URL too, as in the screenshot."), Images: 1},
		{Offset: 1050, At: at(-9 * time.Second), Kind: proto.ChatKindThinking, Text: l.s(
			"URL 是唯一的来源：标签从 searchParams 读，切换时写回。",
			"The URL is the one source: tags read from searchParams and written back on a toggle."), DurationMs: chatFloat(3000)},
		{Offset: 1100, At: at(-4 * time.Second), Kind: proto.ChatKindToolUse, ToolID: "t6", Tool: "Read", Summary: "src/search/SearchPage.tsx", Text: "src/search/SearchPage.tsx"},
	}
}

// chatBarTurnOf is the latest turn of rows much as turns.subscribe tells it
// (protocol §6.22), for the info bar (ADR-0104): from the last user message on, its
// tool calls its steps, ended as a turn's end or an interruption after it says.
func chatBarTurnOf(rows []proto.ChatRow) *proto.Turn {
	start := -1
	for i, r := range rows {
		if r.Kind == proto.ChatKindUser {
			start = i
		}
	}
	if start < 0 {
		return nil
	}
	t := &proto.Turn{Origin: "user", StartedAt: rows[start].At}
	for _, r := range rows[start+1:] {
		switch {
		case r.Kind == proto.ChatKindToolUse:
			t.Steps++
		case r.Notice == proto.ChatNoticeInterrupted:
			t.End, t.DurationMs = "interrupted", r.DurationMs
		case r.Notice == proto.ChatNoticeTurnEnd && t.End != "interrupted":
			t.End, t.DurationMs = "done", r.DurationMs
		}
	}
	return t
}

// chatModel is the main window with its first session showing its Chat.
func chatModel(t testing.TB, l lang, now time.Time) *Model {
	m := mainModel(t, l, now, false)
	// Running, as mainModel's session is, and nothing else in the way: what the app says.
	p := &ChatPane{Available: true, On: true, Agent: proto.AgentClaude, Phase: ChatLive, Send: ChatSendRunning,
		Dir: "/home/u/atlas/web", Branch: "feat/search", Home: "/home/u",
		AgentModel: ChatModelState{ID: "claude-opus-5-5", Name: "Opus 5.5", Effort: "high", Window: 1000000},
		// ADR-0038's example: Claude's settings compact Opus at 400K of its 1M.
		Context:    ChatContext{Used: 184000, UsedKnown: true},
		Compaction: ChatCompaction{Known: true, Window: 1000000, CompactWindow: 400000, AutoCompact: true, Threshold: 367000}}
	p.Reset(chatFixtureRows(l, now))
	// The info bar's (ADR-0104): the second user message, its turn at its first step.
	cost, noCache := int64(1_284_310), int64(9_406_220)
	p.BarStats = &ChatBarStats{OTel: proto.StatsOTelOn, Totals: proto.StatsTotals{Requests: 14,
		StatsTokenCounts: proto.StatsTokenCounts{Input: 42, CacheRead: 1_960_000, CacheWrite1h: 186_000, Output: 9_800},
		Cost:             &cost, NoCacheCost: &noCache}, Summary: proto.StatsSummary{Turns: 2, TTFT: 2410, Speed: 58.6}}
	p.BarTurn = chatBarTurnOf(chatFixtureRows(l, now))
	// The screenshot the user's message carries (ADR-0041), as the app has it once
	// taken: the 4:3 of a window's.
	p.Images = map[ChatImageKey]*ChatImage{{Offset: 1000}: {State: ChatImageReady, Thumb: chatFixtureShot(t, 2),
		Width: 1440, Height: 1080, Format: "png", Size: 182000}}
	m.Chats = map[string]*ChatPane{m.Shown: p}
	// The cards of ADR-0039, on as the app's defaults have them; those of ADR-0044 to
	// 0046 whole, as they were before ADR-0060 gave them levels.
	m.Settings.ChatChanges, m.Settings.ChatImages = true, true
	m.Settings.ChatAgentCards, m.Settings.ChatDelegationCards = chatCardsFull()
	return m
}

// chatFixtureShot is a picture for an attachment's card: a window's screenshot as a
// thumbnail shows one, a bar on top, a sidebar and lines of content, tinted by hue
// (0, 1 or 2) so that two tell apart. Its pixels are worked out, not a color of the UI's.
func chatFixtureShot(t testing.TB, hue int) *ui.Bitmap {
	const w, h = 160, 120
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			v := 236
			switch {
			case y < 14:
				v = 60
			case x < 40:
				v = 214
			case y%16 > 10 && x > 50 && x < 150-(y*7)%60:
				v = 150
			}
			i := img.PixOffset(x, y)
			for c := 0; c < 3; c++ {
				px := v
				if c == hue && v < 200 {
					px = min(v+70, 255)
				}
				img.Pix[i+c] = byte(px)
			}
			img.Pix[i+3] = 255
		}
	}
	b := ui.NewBitmap(img)
	if b == nil {
		t.Fatal("no bitmap")
	}
	return b
}

// chatFixtureAttachments are files attached to the box (ADR-0025): a screenshot on
// the server, another on its way, and a file shown by its name.
func chatFixtureAttachments(t testing.TB) []ChatAttachment {
	return []ChatAttachment{
		{ID: 1, Name: "paste-101532.png", Size: 248 << 10, Done: 248 << 10, State: ChatAttachReady, Image: true, Thumb: chatFixtureShot(t, 2)},
		{ID: 2, Name: "empty-state.png", Size: 1 << 20, Done: 410 << 10, State: ChatAttachUploading, Image: true, Thumb: chatFixtureShot(t, 1)},
		{ID: 3, Name: "notes.md", Size: 12 << 10, Done: 12 << 10, State: ChatAttachReady},
	}
}

var chatScreens = []screen{
	{name: "main-chat", w: 1440, h: 900, model: chatModel,
		want: func(tx locales.Messages) []string { return []string{"~/atlas/web", "feat/search"} }},
	// A new session's Chat, nothing in it yet: the agent's mark and the box in the middle.
	{name: "main-chat-new", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := chatModel(t, l, now)
			m.Groups = groups(l, widget.SessionIdle)
			p := m.Chats[m.Shown]
			p.Send, p.Branch = ChatSendReady, ""
			p.Reset(nil)
			// No record yet: nothing for the info bar but the ring, its faint outline
			// alone with no usage before the first reply.
			p.Context = ChatContext{}
			p.BarStats, p.BarTurn = nil, nil
			return m
		},
		want: func(tx locales.Messages) []string { return []string{tx.ChatComposer(), "~/atlas/web"} }},
	// ADR-0026's two levels open: the ended turn's work, its second segment, and in it
	// a new file's change and a failed command's output, in Danger. The segment's
	// window (ADR-0028) is scrolled to its end, what lies above fading into its top.
	{name: "main-chat-open", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := chatModel(t, l, now)
			p := m.Chats[m.Shown]
			p.work = map[ChatKey]bool{{Offset: 200}: true}
			p.segs = map[ChatKey]bool{{Offset: 600}: true}
			p.open = map[ChatKey]bool{{Offset: 650}: true, {Offset: 700}: true}
			return m
		},
		// The window scrolled to its end by the wheel over the change, the same in every
		// language; then the pointer over the last reply, whose copy button comes.
		act: func(tt *ui.Tester) {
			if r, ok := tt.Find("@@ -0,0 +1,9 @@"); ok {
				tt.Scroll(r.X+r.W/2, r.Y+r.H/2, 0, 2000)
				tt.Frame()
			}
			for _, s := range tt.Texts() {
				if r, ok := tt.Find(s); ok && strings.Contains(s, "14") {
					tt.Move(r.X+r.W/2, r.Y+r.H/2)
					break
				}
			}
			tt.Frame()
		},
		want: func(tx locales.Messages) []string { return []string{tx.ChatChange(), tx.ChatOutput()} }},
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
			p.BarTurn = chatBarTurnOf(p.Rows())
			p.work = map[ChatKey]bool{{Offset: 3}: true}
			p.segs = map[ChatKey]bool{{Offset: 3}: true}
			p.open = map[ChatKey]bool{{Offset: 3}: true}
			return m
		},
		want: func(tx locales.Messages) []string {
			return []string{tx.ChatWaiting(), tx.ChatTruncated(), tx.ChatCompacted(), tx.ChatInterrupted(), tx.ChatSkipped()}
		}},
	// Past its width the text stays in a column in the middle; the window is wide for it.
	{name: "main-chat-wide", w: 2200, h: 900, model: chatModel,
		want: func(tx locales.Messages) []string { return []string{"~/atlas/web"} }},
	// The Chat zoomed to 150% on its own (ADR-0029): its text larger, the column as
	// wide on the screen as in main-chat-wide, the rest of the window as it was.
	{name: "main-chat-zoomed", w: 2200, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := chatModel(t, l, now)
			m.Settings.ChatZoom = 150
			return m
		},
		want: func(tx locales.Messages) []string { return []string{"~/atlas/web"} }},
	{name: "main-chat-gone", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := chatModel(t, l, now)
			m.Chats[m.Shown].Phase = ChatGone
			return m
		},
		want: func(tx locales.Messages) []string { return []string{tx.ChatGoneTitle(), tx.ChatBackToTerminal()} }},
	// Written as the agent runs: it goes as the turn ends, and the round button
	// interrupts. The turn's own line says that it runs, so no line over the box does.
	{name: "main-chat-running", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := chatModel(t, l, now)
			m.Chats[m.Shown].Draft = l.s("改完跑一遍 e2e", "Run the e2e once it's done")
			return m
		},
		want: func(tx locales.Messages) []string { return []string{tx.ChatInterrupt()} }},
	// An older setup on the server: read only, the way to update beside it.
	{name: "main-chat-setup", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := chatModel(t, l, now)
			m.Groups = groups(l, widget.SessionIdle)
			m.Chats[m.Shown].Send = ChatSendSetup
			return m
		},
		want: func(tx locales.Messages) []string { return []string{tx.ChatSendSetup(), tx.ChatSetupOpen()} }},
	// The model picker open, idle: the model and the level the record says marked, and
	// what a choice does to the next sessions (ADR-0024).
	{name: "main-chat-picker", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := chatModel(t, l, now)
			m.Groups = groups(l, widget.SessionIdle)
			p := m.Chats[m.Shown]
			p.Send, p.AgentModel.Ultracode = ChatSendReady, true
			return m
		},
		act: func(tt *ui.Tester) {
			for _, l := range []string{"en", "zh-Hans", "en-XA"} {
				if tt.Click(locales.In(l).ChatModelPicker()) == nil {
					break
				}
			}
			tt.Frame()
			tt.Advance(time.Second)
			tt.Frame()
		},
		want: func(tx locales.Messages) []string {
			return []string{tx.ChatModelDefault(), tx.ChatEffortHigh(), tx.ChatModelSaved()}
		}},
	{name: "main-chat-codex-picker", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := chatModel(t, l, now)
			m.Groups = groups(l, widget.SessionIdle)
			m.Groups[0].Sessions[0].Icon = AgentInfoOf(proto.AgentCodex).Icon
			p := m.Chats[m.Shown]
			p.Agent, p.Send, p.pickerOpen = proto.AgentCodex, ChatSendReady, true
			rows := chatFixtureRows(l, now)
			for i, row := range rows {
				if row.Notice == proto.ChatNoticeTurnEnd {
					p.Reset(rows[:i+1])
					p.BarTurn = chatBarTurnOf(rows[:i+1])
					break
				}
			}
			p.AgentModel = ChatModelState{ID: "gpt-6-astra", Effort: proto.ChatEffortUltra}
			astra := []string{proto.ChatEffortLow, proto.ChatEffortMedium, proto.ChatEffortHigh, proto.ChatEffortXHigh, proto.ChatEffortMax, proto.ChatEffortUltra}
			p.ModelOptions = []proto.ChatModelOption{
				{ID: "gpt-6.1-sol", Name: "GPT-6.1-Sol", Efforts: astra, DefaultEffort: proto.ChatEffortLow},
				{ID: "gpt-6-astra", Name: "GPT-6-Astra", Efforts: astra, DefaultEffort: proto.ChatEffortMedium},
				{ID: "gpt-6.1-terra", Name: "GPT-6.1-Terra", Efforts: astra, DefaultEffort: proto.ChatEffortMedium},
				{ID: "gpt-6-luna", Name: "GPT-6-Luna", Efforts: astra[:5], DefaultEffort: proto.ChatEffortMedium},
			}
			return m
		},
		act: func(tt *ui.Tester) {
			tt.Advance(time.Second)
			tt.Frame()
		},
		want: func(tx locales.Messages) []string {
			return []string{"GPT-6-Astra", tx.ChatEffortUltra(), tx.ChatCodexModelSession()}
		}},
	// Files attached to the box, one still on its way (ADR-0025).
	{name: "main-chat-attach", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := chatModel(t, l, now)
			m.Groups = groups(l, widget.SessionIdle)
			p := m.Chats[m.Shown]
			p.Send = ChatSendReady
			p.Draft = l.s("空状态照截图改，文案在 notes.md 里。", "Make the empty state look like the screenshot; the words are in notes.md.")
			p.Attachments = chatFixtureAttachments(t)
			return m
		},
		want: func(tx locales.Messages) []string { return []string{"empty-state.png", "notes.md", tx.ChatAttach()} }},
	// One that failed to upload: it says so, and nothing goes till it is out.
	{name: "main-chat-attach-failed", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := chatModel(t, l, now)
			m.Groups = groups(l, widget.SessionIdle)
			p := m.Chats[m.Shown]
			p.Send = ChatSendReady
			p.Attachments = append(chatFixtureAttachments(t)[:1],
				ChatAttachment{ID: 4, Name: "trace.log", Size: 3 << 20, Done: 1 << 20, State: ChatAttachFailed},
				ChatAttachment{ID: 5, Name: "before.png", Size: 96 << 10, State: ChatAttachFailed, Image: true, Thumb: chatFixtureShot(t, 0)})
			return m
		},
		want: func(tx locales.Messages) []string { return []string{tx.ChatAttachBlocked(), tx.ChatAttachFailed()} }},
	// An image attached, filling the window before it goes (ADR-0041): the box's
	// other image a key or a side's click away.
	{name: "main-chat-attach-zoom", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := chatModel(t, l, now)
			m.Groups = groups(l, widget.SessionIdle)
			p := m.Chats[m.Shown]
			p.Send = ChatSendReady
			p.Attachments = chatFixtureAttachments(t)
			p.Attachments[1].Thumb, p.Attachments[1].Format = chatFixtureDesign(t, false), "png"
			m.openAttachZoom(m.Shown, p, 2)
			return m
		},
		act: func(tt *ui.Tester) {
			tt.Move(720, 450)
			tt.Frame()
			tt.Advance(time.Second)
			tt.Frame()
		},
		want: func(tx locales.Messages) []string {
			return []string{"empty-state.png", tx.ChatZoomCount("2", "2"), tx.ImageCopy(), tx.ChatZoomHint()}
		}},
	// A message of the user's with more images than a line of its bubble holds: the
	// last tile says how many more (ADR-0041).
	{name: "main-chat-user-images", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := chatModel(t, l, now)
			p := m.Chats[m.Shown]
			rows := chatFixtureRows(l, now)
			for i := range rows {
				if rows[i].Offset == 1000 {
					rows[i].Images = 7
				}
			}
			p.Reset(rows)
			light, dark := chatFixtureDesign(t, false), chatFixtureDesign(t, true)
			for n, im := range []*ChatImage{
				{Thumb: chatFixtureShot(t, 2), Width: 1440, Height: 1080},
				{Thumb: light, Width: 1920, Height: 1200},
				{Thumb: chatFixtureShot(t, 0), Width: 390, Height: 844},
				{Thumb: dark, Width: 1920, Height: 1200},
				{Thumb: chatFixtureShot(t, 1), Width: 1440, Height: 1080},
				{Thumb: light, Width: 1920, Height: 1200},
				{Thumb: dark, Width: 1920, Height: 1200},
			} {
				im.State, im.Format, im.Size = ChatImageReady, "png", 120<<10
				p.Images[ChatImageKey{Offset: 1000, N: n}] = im
			}
			return m
		},
		want: func(tx locales.Messages) []string { return []string{tx.ChatUserImage()} }},
	// The picker's command went, and its result hasn't come: sending waits.
	{name: "main-chat-switching", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := chatModel(t, l, now)
			m.Groups = groups(l, widget.SessionIdle)
			m.Chats[m.Shown].Send = ChatSendSwitching
			return m
		},
		want: func(tx locales.Messages) []string { return []string{tx.ChatSendSwitching()} }},
	// A permission prompt, the rows of the real terminal it takes between the list and
	// the box, before the user goes into it: the box says how.
	{name: "main-chat-prompt", w: 1440, h: 900, model: chatPromptModel,
		want: func(tx locales.Messages) []string { return []string{tx.ChatPromptEnter()} }},
	// Gone into, by a click: the keys go to the terminal, and a ring says so.
	{name: "main-chat-prompt-in", w: 1440, h: 900, model: chatPromptModel,
		act: func(tt *ui.Tester) {
			// The screen's language is not told here: the guard is under one of them.
			for _, l := range []string{"en", "zh-Hans", "en-XA"} {
				if r, ok := tt.Find(locales.In(l).ChatPromptEnter()); ok {
					tt.ClickAt(r.X+r.W/2, r.Y+r.H/2)
					break
				}
			}
			tt.Frame()
			tt.Frame()
		},
		want: func(tx locales.Messages) []string { return []string{tx.ChatPrompt()} }},
}

// chatPromptTop is the row the fixture's prompt starts on: what the agent printed
// before it fills the rows above.
const chatPromptTop = 9

// chatPromptModel is chatModel waiting on a permission prompt, which shows in the rows
// of a real terminal as Claude Code draws one (S10), there since a second ago.
func chatPromptModel(t testing.TB, l lang, now time.Time) *Model {
	m := chatModel(t, l, now)
	m.Groups = groups(l, widget.SessionWaiting)
	m.TermFont = TerminalFont{Family: theme.MonoFamily, Size: 13, LineHeight: 1.2}
	p := m.Chats[m.Shown]
	p.Append([]proto.ChatRow{{Offset: 2000, Kind: proto.ChatKindToolUse, ToolID: "t9", Tool: "Bash",
		Summary: "go test ./internal/search/...", Text: "go test ./internal/search/..."}})
	p.Prompt = ChatPrompt{Open: true, First: chatPromptTop, Last: chatPromptTop + 11, Since: now.Add(-time.Second)}
	light := theme.Resolve(false, ui.Preferences{TextScale: 1}, theme.Settings{})
	dark := theme.Resolve(true, ui.Preferences{TextScale: 1}, theme.Settings{})
	client, server := net.Pipe()
	f := m.TermFont
	term, err := terminal.New(terminal.Options{Conn: client,
		Font:  terminal.Font{Family: f.Family, Size: f.Size, LineHeight: f.LineHeight},
		Theme: light.Terminal.Theme, DarkTheme: dark.Terminal.Theme, Padding: light.Terminal.Padding})
	if err != nil {
		t.Skipf("libghostty-vt unavailable: %v", err)
	}
	t.Cleanup(func() {
		term.Close()
		server.Close()
	})
	draw, shown := m.Terminal, m.Shown
	var once sync.Once
	m.Terminal = func(c *ui.Context, slot ui.Element, session string) ui.Element {
		if session != shown {
			return draw(c, slot, session)
		}
		// Filled at the size it shows at, as the PTY would be by then.
		once.Do(func() {
			cols, rows, ok := m.GridOf(session)
			if !ok {
				cols, rows = 120, 36
			}
			term.Resize(cols, rows)
			term.Feed([]byte(chatPromptScreen(cols)))
		})
		var v ui.Element
		slot.Children(func() { v = terminal.View(c.Key("term"), term).Fill() })
		return v
	}
	return m
}

// chatPromptScreen is a Claude Code screen with a permission prompt on it, cols wide:
// its start at chatPromptTop, a rule across the width.
func chatPromptScreen(cols int) string {
	const (
		bold, dim, blue, cyan, reset = "\x1b[1m", "\x1b[2m", "\x1b[34m", "\x1b[36m", "\x1b[0m"
	)
	rows := map[int]string{
		0:  dim + "> " + reset + "The tag filter on the search page sometimes does nothing.",
		2:  "● Found it: the effect compares the Set by reference.",
		4:  bold + "● Update" + reset + "(src/search/useTagFilter.ts)",
		5:  dim + "  ⎿  Updated src/search/useTagFilter.ts with 3 additions and 1 removal" + reset,
		7:  bold + "● Bash" + reset + "(go test ./internal/search/...)",
		9:  blue + strings.Repeat("─", cols) + reset,
		10: " " + bold + blue + "Bash command" + reset,
		12: "   go test ./internal/search/...",
		13: dim + "   Run the search package's tests" + reset,
		15: " Do you want to proceed?",
		16: cyan + " ❯ 1. Yes" + reset,
		17: "   2. Yes, and don't ask again for " + bold + "go test" + reset + " commands in " + bold + "/home/u/atlas" + reset,
		18: "   3. No, and tell Claude what to do differently " + dim + "(esc)" + reset,
		20: dim + " Esc to cancel · Tab to amend" + reset,
	}
	var b strings.Builder
	// Claude Code hides the cursor while a prompt is up.
	b.WriteString("\x1b[?25l\x1b[2J")
	for i := 0; i <= 20; i++ {
		if s, ok := rows[i]; ok {
			b.WriteString("\x1b[" + strconv.Itoa(i+1) + ";1H" + s)
		}
	}
	return b.String()
}

// TestChatPromptShowsItsRows: the band starts at the prompt's first row, not a row off.
// It lays the rows out as the plugin lays out its grid, PadY down and CellH a row, which
// a newer mygo could change with nothing else failing. The rule is the one row that
// reaches the right end: at the top of the band, and not in the row under it.
func TestChatPromptShowsItsRows(t *testing.T) {
	for _, env := range []uitest.Env{{Locale: "en"}, {Locale: "en", Dark: true}} {
		t.Run(env.String(), func(t *testing.T) {
			var m *Model
			tt := uitest.New(t, env, 1440, 900, func(c *ui.Context, _ *theme.Tokens) {
				if m == nil {
					m = chatPromptModel(t, lang(env.Locale), c.Now())
				}
				Window(c, m)
			})
			tt.Frame()
			tt.Frame()
			band, ok := tt.Find(locales.In(env.Locale).ChatPrompt())
			if !ok {
				t.Fatalf("no prompt in %q", tt.Texts())
			}
			pm := m.PaneMetrics()
			cols, _, _ := m.GridOf(m.Shown)
			img := tt.Image()
			px := func(dip float32) int { return int(dip * pm.Scale) }
			x0, y0 := px(band.X), px(band.Y)
			bg := img.RGBAAt(x0+1, y0+1)
			// ink counts what differs from the band in the last columns of a row of it.
			ink := func(row int) int {
				n := 0
				top := y0 + pm.PadY + row*pm.CellH
				for y := top; y < top+pm.CellH; y++ {
					for x := x0 + pm.PadX + (cols-12)*pm.CellW; x < x0+pm.PadX+(cols-1)*pm.CellW; x++ {
						c := img.RGBAAt(x, y)
						d := absDiff(c.R, bg.R) + absDiff(c.G, bg.G) + absDiff(c.B, bg.B)
						if d > 60 {
							n++
						}
					}
				}
				return n
			}
			if got := ink(0); got == 0 {
				t.Errorf("no rule at the top of the band (cols %d, metrics %+v, band %+v)", cols, pm, band)
			}
			if got := ink(1); got != 0 {
				t.Errorf("%d pixels at the end of the row under the rule", got)
			}
		})
	}
}

func absDiff(a, b uint8) int {
	if a > b {
		return int(a - b)
	}
	return int(b - a)
}
