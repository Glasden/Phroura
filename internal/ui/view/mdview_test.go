package view

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/proto"
	"phroura/internal/ui/locales"
)

// readmeMD is the README.md of the fixtures' project: headings, a list, code, a
// table, links of every kind, an image and raw HTML.
func readmeMD() string {
	return "# atlas-web\n\n" +
		"The docs site's front end: search, tags and the reader. See [the design notes](docs/design.md#search) " +
		"and the [issue tracker](https://github.com/example/atlas-web/issues).\n\n" +
		"<p align=\"center\"><img src=\"docs/logo.png\" width=\"120\"></p>\n\n" +
		"![screenshot](https://example.com/shot.png)\n\n" +
		"## Getting started\n\n" +
		"1. Install the dependencies: `pnpm install`\n" +
		"2. Start the dev server and open **http://localhost:5173**\n" +
		"3. Run the checks before pushing\n\n" +
		"```sh\npnpm dev --host 127.0.0.1\npnpm test -- --run\n```\n\n" +
		"## Layout\n\n" +
		"| Path | What |\n|---|---|\n| `src/lib/search.ts` | ranking and tag filters |\n| `src/routes/` | pages |\n\n" +
		"> Search runs in the page: the server sends at most 500 docs.\n\n" +
		"- [x] tag filters\n- [ ] saved searches\n\n" +
		"Back to [the top](#atlas-web).\n"
}

// mdFileModel is the main window with README.md open, chosen.
func mdFileModel(t testing.TB, l lang, now time.Time) *Model {
	m := mainModel(t, l, now, false)
	code, hidden := codeState("README.md", readmeMD())
	m.Right.Tabs = append(m.Right.Tabs, RightTab{ID: "file-readme", Kind: TabFile, Title: "README.md", File: &File{
		Path: "/home/dev/atlas-web/README.md", Root: "/home/dev/atlas-web",
		State: FileLoaded, Size: int64(len(readmeMD())), Lang: "Markdown", Code: code, Hidden: hidden,
		ReadOnly: FileEditable,
	}})
	m.Right.Chosen = len(m.Right.Tabs) - 1
	return m
}

var mdScreens = []screen{
	{name: "md-file-preview", w: 1440, h: 900, model: mdFileModel,
		want: func(tx locales.Messages) []string {
			return []string{"atlas-web", "Getting started", "src/lib/search.ts"}
		}},
	{name: "md-file-source", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := mdFileModel(t, l, now)
			m.Right.Tabs[len(m.Right.Tabs)-1].File.md.Source = true
			return m
		},
		want: func(tx locales.Messages) []string { return []string{"Markdown"} }},
}

// mdChatModel is a Chat whose user message, plan, subagent's prompt and reply are
// Markdown, the plan's and the prompt's calls open.
func mdChatModel(t testing.TB, l lang, now time.Time) *Model {
	m := chatModel(t, l, now)
	p := m.Chats[m.Shown]
	p.Send = ChatSendReady
	plan := l.s("## 计划\n\n1. 在 `TagFilter.svelte` 里改成多选\n2. 把选中的标签写进 URL：`?tags=a,b`\n3. 补上 **e2e** 用例\n\n> 不动服务端的排序。",
		"## Plan\n\n1. Make `TagFilter.svelte` multi-select\n2. Keep the chosen tags in the URL: `?tags=a,b`\n3. Add **e2e** cases\n\n> The server's ranking stays as it is.")
	prompt := l.s("description: 找出标签过滤的调用方\nprompt: 找出 `useTagFilter` 的所有调用方。\n\n- 列出文件和行号\n- 标出哪些读了 `location.search`\nsubagent_type: Explore",
		"description: Find the tag filter's callers\nprompt: Find every caller of `useTagFilter`.\n\n- List files and lines\n- Mark those that read `location.search`\nsubagent_type: Explore")
	p.Reset([]proto.ChatRow{
		{Offset: 1, Kind: proto.ChatKindUser, Text: l.s("标签过滤改成：\n\n- 多选，**或**的关系\n- URL 里带上 `?tags=`\n\n参考[设计稿](https://example.com/design)。",
			"Change the tag filter:\n\n- multi-select, **any** of them\n- keep `?tags=` in the URL\n\nSee [the design](https://example.com/design).")},
		{Offset: 2, Kind: proto.ChatKindToolUse, ToolID: "plan", Tool: "ExitPlanMode", Text: plan},
		{Offset: 3, Kind: proto.ChatKindToolResult, ToolID: "plan", Text: l.s("用户批准了计划", "The user approved the plan")},
		{Offset: 4, Kind: proto.ChatKindToolUse, ToolID: "agent", Tool: "Agent", Title: l.s("找出标签过滤的调用方", "Find the tag filter's callers"), Text: prompt},
		{Offset: 5, Kind: proto.ChatKindToolResult, ToolID: "agent", Text: "src/routes/search/+page.svelte:14"},
		{Offset: 6, Kind: proto.ChatKindText, Text: l.s("改好了：\n\n| 文件 | 改动 |\n|---|---|\n| `TagFilter.svelte` | 多选 |\n| `search.ts` | 读 `tags` |",
			"Done:\n\n| File | Change |\n|---|---|\n| `TagFilter.svelte` | multi-select |\n| `search.ts` | reads `tags` |")},
		{Offset: 7, Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeTurnEnd, DurationMs: chatFloat(94000)},
	})
	p.BarTurn = chatBarTurnOf(p.Rows())
	p.work = map[ChatKey]bool{{Offset: 2}: true}
	p.segs = map[ChatKey]bool{{Offset: 2}: true}
	p.open = map[ChatKey]bool{{Offset: 2}: true, {Offset: 4}: true}
	return m
}

func init() {
	mdScreens = append(mdScreens, screen{name: "md-chat", w: 1440, h: 900, model: mdChatModel,
		// The segment's window scrolled to the prompt, the same in every language; then
		// the pointer on the reply: its buttons come, the source's with them.
		act: func(tt *ui.Tester) {
			for _, s := range []string{"ExitPlanMode"} {
				if r, ok := tt.Find(s); ok {
					tt.Scroll(r.X+r.W/2, r.Y+r.H/2+40, 0, 2000)
					tt.Frame()
				}
			}
			for _, s := range []string{"Done:", "改好了："} {
				if r, ok := tt.Find(s); ok {
					tt.Move(r.X+r.W/2, r.Y+r.H/2)
					tt.Frame()
				}
			}
		},
		want: func(tx locales.Messages) []string {
			return []string{tx.ChatPlan(), tx.ChatAgentPrompt(), tx.MdShowSource()}
		}})
	// The work folded: the user's message, with the pointer on it.
	mdScreens = append(mdScreens, screen{name: "md-chat-user", w: 1100, h: 700,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := mdChatModel(t, l, now)
			m.Panes.RightHidden = true
			p := m.Chats[m.Shown]
			p.work, p.segs, p.open = nil, nil, nil
			return m
		},
		act: func(tt *ui.Tester) {
			for _, s := range []string{"multi-select, any of them", "多选，或的关系"} {
				if r, ok := tt.Find(s); ok {
					tt.Move(r.X+r.W/2, r.Y+r.H/2)
					tt.Frame()
				}
			}
		},
		want: func(tx locales.Messages) []string { return []string{tx.MdShowSource()} }})
}

// mdDiff is the change of README.md chosen, its preview shown while preview.
func mdDiff(preview bool) func(t testing.TB, l lang, now time.Time) *Model {
	return diffEdit(func(d *Diff) {
		f := DiffFile{Status: 'M', Path: "README.md", Added: 6, Removed: 1}
		d.Files = append([]DiffFile{f}, d.Files...)
		d.Chosen = 0
		old := strings.Replace(readmeMD(), "## Layout", "## Files", 1)
		d.Body = DiffBody{State: FileLoaded, Code: diffState("README.md", old, readmeMD())}
		d.md.file, d.md.show = diffFileKey(f), preview
	})
}

func init() {
	mdScreens = append(mdScreens,
		screen{name: "md-diff", w: 1440, h: 900, model: mdDiff(false),
			want: func(tx locales.Messages) []string { return []string{tx.MdDiff(), tx.MdPreview()} }},
		screen{name: "md-diff-preview", w: 1440, h: 900, model: mdDiff(true),
			want: func(tx locales.Messages) []string { return []string{"Getting started", "src/lib/search.ts"} }},
		// A commit whose message is Markdown.
		screen{name: "md-commit", w: 1440, h: 900,
			model: func(t testing.TB, l lang, now time.Time) *Model {
				m := inCommit(t, l, now)
				m.Right.Tabs[1].Diff.Compare.Message = l.s("过滤条放在搜索框下面：\n\n- 选中的标签写进 URL 的 `tag` 参数\n- 刷新和分享链接都保得住\n\n见 [设计说明](docs/design.md)。",
					"The filter bar sits under the search box:\n\n- the chosen tags go in the URL's `tag` parameter\n- a reload or a shared link keeps them\n\nSee [the design notes](docs/design.md).")
				return m
			},
			want: func(tx locales.Messages) []string { return []string{tx.MdShowSource()} }},
	)
}

func TestMdScreens(t *testing.T) { runScreens(t, mdScreens) }

func TestChatAgentPrompt(t *testing.T) {
	for _, c := range []struct{ in, prompt, rest string }{
		{"description: Find\nprompt: Look\n\n- a\nsubagent_type: Explore", "Look\n\n- a", "description: Find\nsubagent_type: Explore"},
		// A line of the prompt's that reads as a field, with more of the prompt after it.
		{"prompt: Use\nmodel: haiku\nfor it\nsubagent_type: x", "Use\nmodel: haiku\nfor it", "subagent_type: x"},
		{"prompt: only", "only", ""},
	} {
		prompt, rest, ok := chatAgentPrompt(c.in)
		if !ok || prompt != c.prompt || rest != c.rest {
			t.Errorf("chatAgentPrompt(%q) = %q, %q, %v", c.in, prompt, rest, ok)
		}
	}
	for _, in := range []string{"description: Find", "prompt: ", "prompted: x"} {
		if _, _, ok := chatAgentPrompt(in); ok {
			t.Errorf("chatAgentPrompt(%q) found a prompt", in)
		}
	}
}

func TestMdFileLink(t *testing.T) {
	const file = "/home/dev/atlas-web/docs/README.md"
	for _, c := range []struct {
		link string
		kind mdLinkKind
		to   string
	}{
		{"#install", mdLinkAnchor, "install"},
		{"https://example.com/a?b=c", mdLinkWeb, "https://example.com/a?b=c"},
		{"HTTP://example.com", mdLinkWeb, "HTTP://example.com"},
		{"design.md", mdLinkPath, "/home/dev/atlas-web/docs/design.md"},
		{"./design.md#search", mdLinkPath, "/home/dev/atlas-web/docs/design.md"},
		{"../src/lib/search.ts?plain=1", mdLinkPath, "/home/dev/atlas-web/src/lib/search.ts"},
		{"/etc/hosts", mdLinkPath, "/etc/hosts"},
		{"my%20notes.md", mdLinkPath, "/home/dev/atlas-web/docs/my notes.md"},
		{"javascript:alert(1)", mdLinkNone, ""},
		{"file:///etc/passwd", mdLinkNone, ""},
		{"mailto:a@example.com", mdLinkNone, ""},
		{"//evil.example/x", mdLinkNone, ""},
		{"a%0Ab.md", mdLinkNone, ""},
		{"", mdLinkNone, ""},
	} {
		kind, to := mdFileLink(file, c.link)
		if kind != c.kind || to != c.to {
			t.Errorf("mdFileLink(%q) = %v %q, want %v %q", c.link, kind, to, c.kind, c.to)
		}
	}
}

func TestMdBlocked(t *testing.T) {
	if mdBlocked("# fine") != mdOK {
		t.Error("plain Markdown is blocked")
	}
	if mdBlocked(strings.Repeat("a", chatMarkdownMost+1)) != mdTooLong {
		t.Error("a text past the limit shows as Markdown")
	}
	if mdBlocked("look &#x202E; here") != mdHides {
		t.Error("a reference to a bidi control shows as Markdown")
	}
}

// TestMdFileDefaults: a Markdown file shows its preview, but its source where
// lines count: opened at a line, read in part, edited (ADR-0107 §3).
func TestMdFileDefaults(t *testing.T) {
	for _, c := range []struct {
		name    string
		set     func(f *File)
		preview bool
	}{
		{"plain", func(*File) {}, true},
		{"at a line", func(f *File) { f.Line, f.Target = 12, true }, false},
		{"in part", func(f *File) { f.Part = PartHead }, false},
		{"edited", func(f *File) { f.Edit = &FileEdit{} }, false},
		{"not Markdown", func(f *File) { f.Path = "/home/dev/atlas-web/README.txt" }, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			tt, m, _ := run(t, func(now time.Time) *Model {
				m := mdFileModel(t, "en", now)
				c.set(m.Right.Tabs[len(m.Right.Tabs)-1].File)
				return m
			})
			tt.Frame()
			_ = m
			if got := tt.HasText("Getting started"); got != c.preview {
				t.Errorf("preview = %v, want %v", got, c.preview)
			}
		})
	}
}
