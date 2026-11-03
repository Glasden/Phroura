package view

import (
	_ "embed"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"phroura/internal/proto"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

// The reference screens' fixtures (docs/DESIGN.md §12): one afternoon of
// a session on dev-hk, as the design canvas tells it. Text that comes
// from the server or an agent is in the screen's language, as an agent
// writing to its user would be.

// atlasPNG is a developer's site the preview shows; testdata/atlas.py
// draws it.
//
//go:embed testdata/atlas.png
var atlasPNG []byte

var atlasBitmap = sync.OnceValues(func() (*ui.Bitmap, error) { return ui.DecodeBitmap(atlasPNG) })

// lang picks a fixture's text for the screen's locale.
type lang string

func (l lang) s(zh, en string) string {
	if l == "zh-Hans" {
		return zh
	}
	return en
}

// at is a time of the afternoon the fixtures happen in.
func at(h, m int) time.Time { return time.Date(2026, 10, 31, h, m, 0, 0, time.UTC) }

// page builds the preview's web view: the site's picture at its own size,
// from the top, as a web view shows a page.
func page(t testing.TB) func(c *ui.Context, slot ui.Element) {
	bm, err := atlasBitmap()
	if err != nil {
		t.Fatal(err)
	}
	return func(c *ui.Context, slot ui.Element) {
		w, h := ui.ImageSize(bm)
		slot.AlignItems(ui.Start).Children(func() {
			ui.Image(c, bm).Size(w, h).Shrink(0)
		})
	}
}

// termLine is a line of the fake terminal: spans of text in the terminal's
// colors.
type termLine []termSpan

type termSpan struct {
	text string
	col  func(theme.TerminalColors) ui.Color
	bold bool
}

func fg(tc theme.TerminalColors) ui.Color     { return tc.Foreground }
func dim(tc theme.TerminalColors) ui.Color    { return tc.BrightBlack }
func green(tc theme.TerminalColors) ui.Color  { return tc.Green }
func red(tc theme.TerminalColors) ui.Color    { return tc.Red }
func cyan(tc theme.TerminalColors) ui.Color   { return tc.Cyan }
func yellow(tc theme.TerminalColors) ui.Color { return tc.Yellow }

func sp(s string, col func(theme.TerminalColors) ui.Color) termSpan {
	return termSpan{text: s, col: col}
}
func bold(s string) termSpan { return termSpan{text: s, col: fg, bold: true} }

// claudeSession is ph-atlas-1's screen: Claude Code adding a tag filter,
// then waiting for the tunnel it asked for (state "pending", "allowed").
func claudeSession(l lang, state string) []termLine {
	lines := []termLine{
		{sp("  read  src/lib/server/search.ts (64 lines)", dim)},
		{sp("  read  src/routes/search/+page.server.ts (41 lines)", dim)},
		{},
		{sp("> ", dim), sp(l.s("搜索页加上按标签过滤，再用 staging 的数据跑一遍迁移检查", "Add a tag filter to search, then run the migration check on staging"), fg)},
		{},
		{sp("  edit  ", dim), sp("src/routes/search/+page.svelte  ", fg), sp("+46", green), sp(" ", fg), sp("-12", red)},
		{sp("  edit  ", dim), sp("src/lib/components/TagFilter.svelte  ", fg), sp("+73", green), sp(" (new)", cyan)},
		{sp("  $ ", dim), bold("npm run check")},
		{sp("    svelte-check found ", dim), sp("0 errors", green), sp(" and 0 warnings", dim)},
		{sp("  $ ", dim), bold("phroura diff"), sp("  → opened in phroura", dim)},
		{sp("  $ ", dim), bold(`phroura preview 5173 --title "Search · tags"`), sp("  → opened", dim)},
		{sp("  $ ", dim), bold(l.s(`phroura notify --level success "搜索页已支持按标签过滤"`, `phroura notify --level success "Search filters by tag"`))},
		{},
		{sp(l.s("  搜索页已经可以按标签过滤了。要对 staging 跑迁移检查，", "  The search page now filters by tag. To run the migration check"), fg)},
		{sp(l.s("  我需要一条到数据库主机的隧道。", "  against staging I need a tunnel to the database host."), fg)},
		{},
		{sp("  $ ", dim), bold("phroura tunnel open 10.0.3.12:5432")},
	}
	rule := termLine{sp("  ────────────────────────────────────────────────", dim)}
	prompt := termLine{sp("  > ", dim), sp("█", fg)}
	switch state {
	case "pending":
		lines = append(lines,
			termLine{sp("    waiting for approval in phroura…", yellow), sp("  (expires in 10 min)", dim)},
			termLine{}, rule, prompt, rule,
			termLine{sp("  Waiting on tool approval · esc to interrupt", dim)})
	default:
		lines = append(lines,
			termLine{sp("    approved", green), sp(" · tunnel 127.0.0.1:15432 → 10.0.3.12:5432", dim)},
			termLine{sp("  $ ", dim), bold("npm run migrate:check -- --port 15432")},
			termLine{sp("    checking 14 migrations against staging…", dim)},
			rule, prompt, rule)
	}
	return lines
}

// fakeTerminal draws lines as the terminal would, standing on the bottom.
func fakeTerminal(lines []termLine) func(c *ui.Context, slot ui.Element) ui.Element {
	return func(c *ui.Context, slot ui.Element) ui.Element {
		t := theme.Of(c)
		tc := t.Terminal.Colors
		pad := t.Layout.TerminalPadding // terminal.Options.Padding, inside the terminal
		return slot.Column().Justify(ui.End).Clip().Padding(pad.Y, pad.X).Children(func() {
			for i, ln := range lines {
				spans := make([]ui.Span, 0, len(ln)+1)
				for _, s := range ln {
					col := tc.Foreground
					if s.col != nil {
						col = s.col(tc)
					}
					w := theme.Regular
					if s.bold {
						w = 700
					}
					spans = append(spans, ui.Span{Text: s.text, Color: col, Weight: w})
				}
				if len(spans) == 0 {
					spans = append(spans, ui.Span{Text: " ", Color: tc.Foreground})
				}
				ui.RichText(c.Key(i), spans...).Font(t.Font.Mono).FontSize(13).LineHeight(20.0 / 13).
					NoWrap().Shrink(0).Height(20)
			}
		})
	}
}

// groups are the sessions on dev-hk, ph-atlas-1 in state: one in each
// state of §9.2, the agents' sessions titled by their conversations.
func groups(l lang, state widget.SessionState) []Group {
	first := widget.Session{Name: "ph-atlas-1", Icon: icons.Claude, State: state,
		Title: l.s("搜索页加上按标签过滤，再用 staging 的数据跑一遍迁移检查", "Add tag filters to the search page, then check the migration on staging")}
	switch state {
	case widget.SessionPending:
		first.Status = l.s("等待确认 · 打开隧道", "Waiting for approval · open tunnel")
	default:
		first.Status = l.s("运行中 · npm run migrate:check", "Running · npm run migrate:check")
	}
	return []Group{
		{Project: "atlas-web", Dir: "/home/dev/atlas-web", History: webHistory(l), Sessions: []widget.Session{
			first,
			{Name: "ph-atlas-2", Icon: icons.SquareTerminal, State: widget.SessionShell, Status: "npm run dev"},
		}},
		{Project: "atlas-api", Dir: "/home/dev/atlas-api", History: apiHistory(l), Sessions: []widget.Session{
			{Name: "ph-api-1", Icon: icons.OpenAI, State: widget.SessionWaiting,
				Title:  l.s("给种子数据补上 tags 字段", "Add tags to the seed data"),
				Status: l.s("要我把 staging 的种子数据也更新吗？", "Should I update the staging seed data too?")},
			{Name: "ph-api-2", Icon: icons.Claude, State: widget.SessionIdle, Unread: 2,
				Title:  l.s("整理 API 的错误码", "Tidy up the API's error codes"),
				Status: l.s("Claude Code · 空闲 24 分钟", "Claude Code · idle 24 min")},
			{Name: "ph-api-3", Icon: icons.OpenAI, State: widget.SessionRunning,
				Title:  l.s("给 /orders 加分页", "Paginate /orders"),
				Status: l.s("运行中 · go test ./...", "Running · go test ./...")},
		}},
		{Project: "infra", Dir: "/home/dev/infra", Sessions: []widget.Session{
			{Name: "ph-infra-1", Icon: icons.Claude, State: widget.SessionError,
				Title: l.s("升级 Terraform provider", "Upgrade the Terraform provider"), Status: "exit status 1"},
			{Name: "ph-infra-2", Icon: icons.Claude, State: widget.SessionResumable,
				Title:  l.s("排查 nginx 的 502", "Look into the nginx 502s"),
				Status: l.s("Claude Code · 2 天前", "Claude Code · 2 days ago")},
		}},
	}
}

// searchDiff is the change Claude Code made to the search page.
func searchDiff() *Diff {
	return &Diff{
		State:  DiffReady,
		Repo:   "/home/dev/atlas-web",
		Branch: "feat/search",
		Base:   "main",
		Files: []DiffFile{
			{Status: 'M', Path: "src/routes/search/+page.svelte", Added: 46, Removed: 12},
			{Status: 'A', Path: "src/lib/components/TagFilter.svelte", Added: 73},
		},
		Body: DiffBody{State: FileLoaded, Code: diffState("+page.svelte", searchPageOld, searchPageNew)},
	}
}

// diffState compares old and new, highlighted as name's language.
func diffState(name, old, new string) *editor.DiffState {
	lang := editor.LanguageFor(name)
	o, n := editor.NewBuffer(old), editor.NewBuffer(new)
	o.SetLanguage(lang)
	n.SetLanguage(lang)
	return &editor.DiffState{Old: o, New: n}
}

const searchPageOld = `<script>
  import { page } from '$app/stores';
  import SearchBox from '$lib/components/SearchBox.svelte';
  import ResultList from '$lib/components/ResultList.svelte';

  export let data;
  let query = $page.url.searchParams.get('q') ?? '';
  $: results = data.results;
</script>

<main class="search">
  <SearchBox bind:value={query} />
  <ResultList items={results} />
</main>

<style>
  .search {
    max-width: 960px;
    margin: 0 auto;
  }
  .results {
    display: grid;
  }
</style>
`

const searchPageNew = `<script>
  import { page } from '$app/stores';
  import SearchBox from '$lib/components/SearchBox.svelte';
  import ResultList from '$lib/components/ResultList.svelte';
  import TagFilter from '$lib/components/TagFilter.svelte';

  export let data;
  let query = $page.url.searchParams.get('q') ?? '';
  let activeTag = $page.url.searchParams.get('tag') ?? 'all';
  $: results = data.results.filter((r) =>
    activeTag === 'all' || r.tags.includes(activeTag));
</script>

<main class="search">
  <SearchBox bind:value={query} />
  <TagFilter tags={data.tags} bind:active={activeTag} />
  <ResultList items={results} />
</main>

<style>
  .search {
    max-width: 960px;
    margin: 0 auto;
  }
  .results {
    display: grid;
    gap: 12px;
  }
</style>
`

// tunnelWhy is the reason Claude Code gave for its tunnel.
func tunnelWhy(l lang) string {
	return l.s("对 staging 数据库跑迁移检查，确认新加的 tags 列不会影响现有查询。",
		"Run the migration check against the staging database, to make sure the new tags column doesn't break existing queries.")
}

// tunnelRequest is ph-atlas-1's request for a tunnel to the database host,
// arrived long enough ago that its buttons take the pointer.
func tunnelRequest(l lang, now time.Time) Request {
	return Request{
		ID: "r-tunnel", Kind: ReqConfirm, Session: "ph-atlas-1", Agent: "Claude Code", Dir: "~/atlas-web",
		Arrived: now.Add(-8 * time.Second), Expires: now.Add(9*time.Minute + 52*time.Second),
		Confirm: &Confirm{Method: ConfirmTunnel, Target: "10.0.3.12:5432", Local: "127.0.0.1:15432", Why: tunnelWhy(l), Grant: "10.0.3.12"},
	}
}

// activity is the afternoon's log, oldest first. With decided, the tunnel
// was allowed.
func activity(l lang, decided bool) []Activity {
	acts := []Activity{
		{Time: at(13, 41), Session: "ph-api-1", Kind: ActFile, Title: "seed.ts", Detail: "~/atlas-api/prisma/seed.ts"},
		{Time: at(13, 52), Session: "ph-atlas-1", Kind: ActSecret, Detail: "ATLAS_STAGING_DB_PASSWORD", Count: 1},
		{Time: at(14, 2), Session: "ph-atlas-1", Kind: ActDiff, Count: 2, Added: 119, Removed: 12, Detail: "feat/search", TabID: "diff-atlas"},
		{Time: at(14, 3), Session: "ph-atlas-1", Kind: ActPreview, Title: "Search · tags", Detail: "http://localhost:5173/search?tag=design", TabID: "preview-search"},
		{Time: at(14, 4), Session: "ph-atlas-1", Kind: ActNotify, Title: l.s("搜索页已支持按标签过滤", "Search filters by tag")},
	}
	if decided {
		acts = append(acts, Activity{Time: at(14, 8), Session: "ph-atlas-1", Kind: ActDecided, Allowed: true, Decided: at(14, 8),
			Request: &Confirm{Method: ConfirmTunnel, Target: "10.0.3.12:5432"}})
	}
	return acts
}

// mainModel is the main window: ph-atlas-1 in front, its preview and diff
// on the right. With pending, its tunnel request waits.
func mainModel(t testing.TB, l lang, now time.Time, pending bool) *Model {
	state, screen := widget.SessionRunning, "allowed"
	if pending {
		state, screen = widget.SessionPending, "pending"
	}
	m := &Model{
		Host:     Host{Alias: "dev-hk", State: ConnConnected, Latency: 38 * time.Millisecond},
		Panes:    widget.Panes{Left: 240, Right: 492},
		Groups:   groups(l, state),
		Mounted:  []string{"ph-atlas-1", "ph-atlas-2"},
		Shown:    "ph-atlas-1",
		Branch:   "feat/search",
		Terminal: fakeTerminal(claudeSession(l, screen)),
		Right: RightPane{Tabs: []RightTab{
			{ID: "preview-search", Kind: TabPreview, Title: "Search · tags", Agent: true, Preview: &Preview{URL: "http://localhost:5173/search?tag=design", Remote: 5173, Local: 5173, CanBack: true, Page: page(t)}},
			{ID: "diff-atlas", Kind: TabDiff, Title: "atlas-web", Agent: true, Diff: searchDiff()},
		}},
		Activity: activity(l, !pending),
		Ports:    []Port{{Remote: 5173, Local: 5173, Previewing: true}, {Remote: 8080, Local: 8080, New: true}},
		Helper:   Helper{State: HelperReady, Version: "0.3.0"},
		Settings: Settings{Agents: DefaultAgents(), Quick: DefaultQuick()},
	}
	m.TermSize.Cols, m.TermSize.Rows = 118, 36
	if pending {
		m.Pending = []Request{tunnelRequest(l, now)}
	}
	return m
}

// settingsModel is the settings page on "Appearance and fonts".
func settingsModel(t testing.TB, l lang, now time.Time) *Model {
	tx := locales.In(string(l))
	m := mainModel(t, l, now, false)
	m.Page = PageSettings
	m.Settings = Settings{
		Group: setAppearance, File: `%AppData%\Phroura\settings.json`, ColorMode: 0, Motion: 0, Language: 0,
		UIFont: theme.SansFamily, UIFontSize: 14, MonoFont: theme.MonoFamily, MonoFontSize: 13, LineHeight: 1,
		UIFonts: []widget.FontChoice{
			{Family: theme.SansFamily, Label: tx.FontBuiltIn("Inter")},
			{Family: "Segoe UI", Label: "Segoe UI"},
			{Family: "Microsoft YaHei UI", Label: "Microsoft YaHei UI"},
		},
		MonoFonts: []widget.FontChoice{
			{Family: theme.MonoFamily, Label: tx.FontBuiltIn("JetBrains Mono")},
			{Family: "Cascadia Code", Label: "Cascadia Code"},
			{Family: "Consolas", Label: "Consolas"},
		},
		Agents: DefaultAgents(), Quick: DefaultQuick(),
	}
	return m
}

// agentsModel is the settings page on "Agents", as on the developer's
// server (ADR-0006): Codex around the shell function that keeps it alive
// itself, Claude Code's conversations in its accounts' folders.
func agentsModel(t testing.TB, l lang, now time.Time) *Model {
	m := settingsModel(t, l, now)
	m.Settings.Group = setAgents
	a := m.Settings.Agents
	a[0].Command, a[0].Roots = "command claude", "~/.claude\n~/.claude-profiles/*"
	a[1].Command = "command codex --yolo"
	m.Settings.Quick = []string{AgentClaude}
	return m
}

// cardRequests are a request of each kind for the cards' sheet: the
// confirmations of every method, private input, a file pick and an
// expired one.
func cardRequests(l lang, now time.Time) []Request {
	origin := func(r Request) Request {
		r.Session, r.Agent, r.Dir = "ph-atlas-1", "Claude Code", "~/atlas-web"
		if r.Arrived.IsZero() {
			r.Arrived = now.Add(-10 * time.Second)
		}
		return r
	}
	exp := now.Add(9*time.Minute + 52*time.Second)
	return []Request{
		origin(tunnelRequest(l, now)),
		origin(Request{ID: "preview", Kind: ReqConfirm, Expires: exp, Confirm: &Confirm{Method: ConfirmPreview,
			Target: "http://192.168.1.20:3000/dashboard", Why: l.s("看一下测试机上的仪表盘有没有同样的问题。", "Check whether the dashboard on the test box shows the same bug."), Grant: "192.168.1.20:3000"}}),
		origin(Request{ID: "screenshot", Kind: ReqConfirm, Expires: exp, Confirm: &Confirm{Method: ConfirmScreenshot,
			Target: "https://grafana.internal/d/atlas", Why: l.s("对比上线前后的延迟曲线。", "Compare the latency graph before and after the deploy."), Grant: "grafana.internal"}}),
		origin(Request{ID: "download", Kind: ReqConfirm, Expires: exp, Confirm: &Confirm{Method: ConfirmDownload,
			Target: "~/atlas-web/reports/lighthouse.html", Size: 1_284_000, Why: l.s("Lighthouse 报告，本地打开看得更清楚。", "The Lighthouse report reads better locally."), Grant: "~/atlas-web/reports"}}),
		origin(Request{ID: "download-open", Kind: ReqConfirm, Confirm: &Confirm{Method: ConfirmDownloadOpen,
			Target: "~/atlas-web/design/search.fig", Size: 18_400_000, Why: l.s("搜索页的设计稿，需要你确认标签的样式。", "The search page's design: please check the tags' style.")}}),
		origin(Request{ID: "exe", Kind: ReqConfirm, Expires: exp, Confirm: &Confirm{Method: ConfirmExecutable,
			Target: "~/atlas-web/dist/atlas-setup.exe", Size: 42_100_000, Why: l.s("Windows 安装包，打好了。", "The Windows installer is built.")}}),
		origin(Request{ID: "secret", Kind: ReqSecret, Expires: exp, Secret: &Secret{
			Why: l.s("连接 staging 数据库跑迁移检查。", "Connect to the staging database for the migration check."),
			Names: []SecretName{
				{Name: "ATLAS_STAGING_DB_PASSWORD", Saved: at(13, 52)},
				{Name: "ATLAS_STAGING_DB_USER", Value: "migrator"},
			}}}),
		origin(Request{ID: "secret-failed", Kind: ReqSecret, Expires: exp, Secret: &Secret{
			Why:    l.s("发布到 npm 需要令牌。", "Publishing to npm needs a token."),
			Names:  []SecretName{{Name: "NPM_TOKEN", Value: "npm_0123456789abcdef"}},
			Global: true, Expiry: time.Hour, Error: l.s("服务器没有响应", "the server did not answer")}}),
		origin(Request{ID: "close", Kind: ReqConfirm, Expires: exp, Confirm: &Confirm{Method: ConfirmCloseTunnel,
			Target: "10.0.3.12:5432", Local: "127.0.0.1:15432", Owner: "ph-api-1", Conns: 2,
			Why: l.s("迁移检查跑完了，关掉到数据库的隧道。", "The migration check is done: closing the tunnel to the database.")}}),
		origin(Request{ID: "pick", Kind: ReqPick, Expires: exp, Pick: &Pick{
			Why: l.s("要你截一张登录页报错的图。", "A screenshot of the error on the sign-in page, please."), Accept: []string{".png", ".jpg"}, Multiple: true,
			Files: []PickedFile{{Name: "login-error.png", Size: 482_000, Done: 482_000}, {Name: "console.png", Size: 1_310_000, Done: 640_000}}}}),
		origin(Request{ID: "expired", Kind: ReqConfirm, Expired: true, Arrived: now.Add(-11 * time.Minute),
			Confirm: &Confirm{Method: ConfirmCloseTunnel, Target: ":5432"}}),
	}
}

// webHistory and apiHistory are the projects' past conversations, newest
// first, made up.
func webHistory(l lang) []Conversation {
	return []Conversation{
		{Agent: AgentClaude, Mark: icons.Claude, ID: "3f1c9a2e-0b7d-4c55-9e21-6a8f0d4b7c11", Title: l.s("搜索结果页的空状态", "Empty state for search results"), Updated: at(11, 20)},
		{Agent: AgentCodex, Mark: icons.OpenAI, ID: "7d2e4b18-91aa-4f03-b6c2-2c5e8f9a0d34", Title: l.s("把标签过滤器抽成组件", "Pull the tag filter into a component"), Updated: at(9, 5).AddDate(0, 0, -1)},
		{Agent: AgentClaude, Mark: icons.Claude, ID: "b9a07c3d-5e6f-4a12-8d34-1f2e3d4c5b6a", Updated: at(17, 40).AddDate(0, 0, -3)},
	}
}

func apiHistory(l lang) []Conversation {
	h := make([]Conversation, 5)
	for i := range h {
		h[i] = Conversation{Agent: AgentCodex, Mark: icons.OpenAI, ID: fmt.Sprintf("0c4d%04d-1111-4222-8333-444455556666", i),
			Title: l.s(fmt.Sprintf("修订 /orders 的分页参数（第 %d 轮）", i+1), fmt.Sprintf("Revise /orders paging, round %d", i+1)), Updated: at(10, 0).AddDate(0, 0, -i)}
	}
	return h
}

// fixtureHosts is the start page's and the switcher's hosts (§9.14): two
// connected to before, one of them typed, then the other aliases of
// ~/.ssh/config.
func fixtureHosts(now time.Time) HostList {
	return HostList{Loaded: true, Entries: []HostEntry{
		{Target: "ora1", Address: "ubuntu@127.0.0.1:2201", Used: now.Add(-2 * time.Hour), Config: true},
		{Target: "alice@10.0.0.5:2222", Used: now.Add(-26 * time.Hour)},
		{Target: "ora1-direct", Address: "ubuntu@198.51.100.11", Config: true},
		{Target: "dev-hk", Address: "root@203.0.113.6", Config: true},
		{Target: "build-arm", Address: "ci@10.8.0.12:2200", Config: true},
	}}
}

// startModel is the window before it ever connected: the start page in
// the terminal island, no sessions.
func startModel(t testing.TB, l lang, now time.Time) *Model {
	return &Model{
		Host:     Host{State: ConnIdle},
		Start:    true,
		Hosts:    fixtureHosts(now),
		Panes:    widget.Panes{Left: 240, Right: 492},
		Settings: Settings{Agents: DefaultAgents(), Quick: DefaultQuick()},
	}
}

// setupTmuxConfig is ADR-0002's five lines, as the app gives them.
const setupTmuxConfig = "set -s extended-keys on\nset -as terminal-features 'xterm*:extkeys'\nset -g allow-passthrough on\nset -g set-clipboard on\nset -g focus-events on"

// firstSetup is a server not set up yet: PATH to add to ~/.bashrc, Claude
// Code to set up, Codex with another notify, tmux with three of the five
// settings not in effect yet (§9.13).
func firstSetup() Setup {
	pending := SetupItem{State: SetupPending}
	return Setup{
		Visible: true,
		Path: SetupPath{SetupItem: pending, Files: []SetupFile{
			{Kind: "path", Path: "~/.bashrc", SetupItem: pending}, {Kind: "path", Path: "~/.zshrc", SetupItem: pending}}},
		Tmux: SetupTmux{SetupItem: pending, Files: []SetupFile{{Kind: "tmux", Path: "~/.tmux.conf", SetupItem: pending,
			Options: []string{"extended-keys", "terminal-features", "focus-events"}}}},
		TmuxConfig: setupTmuxConfig,
		Agent: SetupAgent{
			SetupItem:   SetupItem{State: SetupConflict, Failure: SetupFailureConflict},
			NeedsAction: true,
			Dirs:        []SetupDir{{AgentClaude, "/home/dev/.claude"}, {AgentCodex, "/home/dev/.codex"}, {proto.AgentPi, "/home/dev/.pi/agent"}},
			Targets: []SetupTarget{
				{SetupFile: SetupFile{Agent: AgentClaude, Kind: "hooks", Path: "/home/dev/.claude/settings.json", SetupItem: pending}, Directory: "/home/dev/.claude"},
				{SetupFile: SetupFile{Agent: AgentClaude, Kind: "docs", Path: "/home/dev/.claude/skills/phroura/SKILL.md", SetupItem: pending}, Directory: "/home/dev/.claude"},
				{SetupFile: SetupFile{Agent: AgentClaude, Kind: "directory", Path: "/home/dev/.claude-work", SetupItem: SetupItem{State: SetupSkipped}}, Directory: "/home/dev/.claude-work"},
				{SetupFile: SetupFile{Agent: AgentCodex, Kind: "hooks", Path: "/home/dev/.codex/hooks.json", SetupItem: SetupItem{State: SetupUntrusted}}, Directory: "/home/dev/.codex"},
				{SetupFile: SetupFile{Agent: AgentCodex, Kind: "notify", Path: "/home/dev/.codex/config.toml", SetupItem: SetupItem{State: SetupComplete}}, Directory: "/home/dev/.codex"},
				{SetupFile: SetupFile{Agent: AgentCodex, Kind: "docs", Path: "/home/dev/.codex/AGENTS.md", SetupItem: SetupItem{State: SetupComplete}}, Directory: "/home/dev/.codex"},
				{SetupFile: SetupFile{Agent: proto.AgentPi, Kind: "hooks", Path: "/home/dev/.pi/agent/extensions/phroura.ts", SetupItem: SetupItem{State: SetupConflict, Failure: SetupFailureConflict}}, Directory: "/home/dev/.pi/agent"},
				{SetupFile: SetupFile{Agent: proto.AgentPi, Kind: "docs", Path: "/home/dev/.pi/agent/skills/phroura/SKILL.md", SetupItem: pending}, Directory: "/home/dev/.pi/agent"},
			},
		},
	}
}

// setupModel is the main window just connected to that server: no tab in
// the right island yet, so the stream fills it with the card on top.
func setupModel(t testing.TB, l lang, now time.Time) *Model {
	m := mainModel(t, l, now, false)
	m.Right.Tabs, m.Right.Chosen = nil, -1
	m.Activity = nil
	m.Setup = firstSetup()
	return m
}

// terminalSettingsModel is the settings page on "Terminal" for a server
// set up: PATH added, both agents enabled, the tmux settings in effect,
// the card dismissed.
func terminalSettingsModel(t testing.TB, l lang, now time.Time) *Model {
	m := settingsModel(t, l, now)
	m.Settings.Group = setTerminal
	done := SetupItem{State: SetupComplete}
	s := firstSetup()
	s.Visible, s.Memory.Dismissed = false, true
	s.Path = SetupPath{SetupItem: done, Files: []SetupFile{{Kind: "path", Path: "~/.bashrc", SetupItem: done}}}
	s.Tmux = SetupTmux{SetupItem: done, Files: []SetupFile{{Kind: "tmux", Path: "~/.tmux.conf", SetupItem: done}}}
	s.Agent.SetupItem, s.Agent.NeedsAction = done, false
	for i := range s.Agent.Targets {
		if s.Agent.Targets[i].State != SetupSkipped {
			s.Agent.Targets[i].SetupItem = done
		}
	}
	m.Setup = s
	return m
}
