package view

import (
	_ "embed"
	"fmt"
	"path"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"phroura/internal/panes"
	"phroura/internal/proto"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

// Short names for this package's tests: outside them, a kind goes through
// proto, where internal/archtest can see it.
const (
	AgentClaude = proto.AgentClaude
	AgentCodex  = proto.AgentCodex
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

// hoverText puts the pointer on the element showing or labeled s, so that what
// shows only under the pointer shows: a header's buttons, which out of the
// way take no room, put it on their header (ADR-0092).
func hoverText(t testing.TB, tt *ui.Tester, s string) {
	t.Helper()
	r, ok := tt.Find(s)
	if !ok {
		t.Fatalf("no %q", s)
	}
	tt.Move(r.X+r.W/2, r.Y+r.H/2)
	tt.Frame()
}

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
func fakeTerminal(lines []termLine) func(c *ui.Context, slot ui.Element, session string) ui.Element {
	return func(c *ui.Context, slot ui.Element, session string) ui.Element {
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

// projectsModel lays m's groups out as projects (ADR-0032): atlas-web
// pinned, atlas-api collapsed over its waiting session, atlas-docs with
// nothing in it yet, infra, then Other collapsed over a session with news;
// and the folders the add-project popover offers.
func projectsModel(l lang, m *Model) {
	gs := m.Groups
	gs[0].Pinned = true
	gs[1].Collapsed = true
	docs := Group{Project: "atlas-docs", Dir: "/home/dev/atlas-docs"}
	other := Group{Other: true, Collapsed: true, Folders: map[string]string{"scratch": "scratch", "ph-tmp-1": "tmp"},
		Sessions: []widget.Session{
			{Name: "ph-tmp-1", Icon: icons.Claude, State: widget.SessionIdle, Updated: true,
				Title: l.s("看一下磁盘占用", "Check the disk usage")},
			{Name: "scratch", Icon: icons.SquareTerminal, State: widget.SessionShell, External: true, Status: "htop"},
		}}
	m.Groups = []Group{gs[0], gs[1], docs, gs[2], other}
	m.ProjectCandidates = []ProjectCandidate{
		{Dir: "/home/dev/scratch", Project: "scratch", Sessions: 1},
		{Dir: "/tmp", Project: "tmp", Sessions: 1},
		{Dir: "/home/dev/old-cli", Project: "old-cli"},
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

// newPreviewEntry is the entry of mainModel's preview, opened again: the
// shown session's newest.
func newPreviewEntry() Activity {
	return Activity{Time: at(14, 9), Session: "ph-atlas-1", Kind: ActPreview, Title: "Search · tags",
		Detail: "http://localhost:5173/search?tag=design", TabID: "preview-search"}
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
		Ports: []Port{{Remote: 5173, Local: 5173, LocalURL: "http://localhost:5173", Process: "vite", Dir: "/home/dev/atlas-web", TunnelID: "t-search"},
			{Remote: 8080, Process: "node", Dir: "/home/dev/atlas-api"}},
		Tunnels:  []Tunnel{{ID: "t-search", RemoteHost: "localhost", Remote: 5173, Local: 5173, Source: TunnelAgent, Session: "ph-atlas-1", Conns: 3, Loopback: true}},
		Helper:   Helper{State: HelperReady, Version: "0.3.0"},
		Settings: Settings{Agents: DefaultAgents(), Quick: DefaultQuick()},
	}
	m.TermSize.Cols, m.TermSize.Rows = 118, 36
	if pending {
		m.Pending = []Request{tunnelRequest(l, now)}
	}
	return m
}

// stackScreens are what the fixtures' sessions show while stacks show several
// at once: an afternoon's work, each in its own state.
func stackScreens(l lang) map[string][]termLine {
	return map[string][]termLine{
		"ph-atlas-1": claudeSession(l, "allowed"),
		"ph-atlas-2": {
			{sp("  VITE v6.2.0  ", green), sp("ready in 412 ms", dim)},
			{},
			{sp("  ➜  Local:   ", dim), sp("http://localhost:5173/", cyan)},
			{sp("  ➜  Network: ", dim), sp("use --host to expose", dim)},
			{},
			{sp("  14:03:11 ", dim), sp("[vite] ", cyan), sp("hmr update /src/routes/search/+page.svelte", fg)},
			{sp("  14:06:48 ", dim), sp("[vite] ", cyan), sp("hmr update /src/lib/components/TagFilter.svelte", fg)},
		},
		"ph-api-1": {
			{sp("  ", dim), bold("Add tags to the seed data")},
			{},
			{sp("  edit  ", dim), sp("prisma/seed.ts  ", fg), sp("+18", green), sp(" ", fg), sp("-2", red)},
			{sp("  $ ", dim), bold("npm run db:seed")},
			{sp("    seeded 240 rows", dim)},
			{},
			{sp(l.s("  种子数据已经加上 tags 字段。", "  The seed data now has tags."), fg)},
			{sp(l.s("  要我把 staging 的种子数据也更新吗？", "  Should I update the staging seed data too?"), yellow)},
			{},
			{sp("  > ", dim), sp("█", fg)},
		},
		"ph-api-2": {
			{sp(l.s("  错误码整理好了，等你看。", "  The error codes are tidied up, for you to look at."), fg)},
			{},
			{sp("  > ", dim), sp("█", fg)},
		},
		"ph-api-3": {
			{sp("  $ ", dim), bold("go test ./...")},
			{sp("  ok   ", green), sp("atlas-api/orders    1.204s", dim)},
			{sp("  ok   ", green), sp("atlas-api/pagination  0.310s", dim)},
			{sp("  ?    ", dim), sp("atlas-api/cmd/server  [no test files]", dim)},
			{},
			{sp("  > ", dim), sp("█", fg)},
		},
		"ph-infra-1": {
			{sp("  $ ", dim), bold("terraform plan")},
			{sp("  Error: ", red), sp("Unsupported argument", fg)},
			{sp("    on main.tf line 42, in resource \"aws_lb\" \"web\":", dim)},
			{sp("    exit status 1", dim)},
		},
	}
}

// stacksModel is mainModel with the center split as layout says, each session
// showing its own screen.
func stacksModel(t testing.TB, l lang, now time.Time, rightHidden bool, layout func() *panes.Layout) *Model {
	m := mainModel(t, l, now, false)
	m.Panes.RightHidden = rightHidden
	screens := stackScreens(l)
	m.Terminal = func(c *ui.Context, slot ui.Element, session string) ui.Element {
		return fakeTerminal(screens[session])(c, slot, session)
	}
	p := layout()
	m.RestoreTabs(p, p.Members(), p.FocusStack().Active)
	return m
}

// settingsModel is the settings page on "Appearance and fonts".
func settingsModel(t testing.TB, l lang, now time.Time) *Model {
	tx := locales.In(string(l))
	m := mainModel(t, l, now, false)
	m.Page = PageSettings
	m.Settings = Settings{
		AutoSplit: AutoSplitOff, Server: m.Host.Alias,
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

// agentsModel is the settings page on Claude Code's page under "Agents", as
// on the developer's server (ADR-0006, ADR-0105): Codex around the shell
// function that keeps it alive itself, Claude Code's conversations in its
// accounts' folders.
func agentsModel(t testing.TB, l lang, now time.Time) *Model {
	m := agentListModel(t, l, now)
	m.Settings.AgentOpen = AgentClaude
	return m
}

// agentListModel is agentsModel on the group's list of agents.
func agentListModel(t testing.TB, l lang, now time.Time) *Model {
	m := settingsModel(t, l, now)
	m.Settings.Group = setAgents
	a := m.Settings.Agents
	a[0].Command, a[0].Roots = "command claude", "~/.claude\n~/.claude-profiles/*"
	a[1].Command = "command codex --yolo"
	m.Settings.Quick = []string{AgentClaude}
	m.Setup = firstSetup()
	m.Setup.Visible = false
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
		origin(Request{ID: "file-open", Kind: ReqConfirm, Expires: exp, Confirm: &Confirm{Method: ConfirmFileOpen,
			Target: "~/atlas-web/src/lib/server/search.ts"}}),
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
		origin(Request{ID: "secret-file", Kind: ReqSecret, Expires: exp, Secret: &Secret{
			Why: l.s("上传测试要用对象存储的凭据，脚本从这个文件读。", "The upload test reads the object storage credentials from this file."),
			Names: []SecretName{
				{Name: "S3_USER", InFile: true},
				{Name: "S3_ACCESS_KEY", Value: "AKIA2E0A8F3B5EXAMPLE"},
				{Name: "S3_SECRET_KEY"},
			},
			File: &SecretFile{Path: "~/atlas-web/.deploy/s3.env", Read: true, Exists: true, Git: SecretGitUntracked}}}),
		origin(Request{ID: "close", Kind: ReqConfirm, Expires: exp, Confirm: &Confirm{Method: ConfirmCloseTunnel,
			Target: "10.0.3.12:5432", Local: "127.0.0.1:15432", Owner: "ph-api-1", Conns: 2,
			Why: l.s("迁移检查跑完了，关掉到数据库的隧道。", "The migration check is done: closing the tunnel to the database.")}}),
		origin(Request{ID: "pick", Kind: ReqPick, Expires: exp, Pick: &Pick{
			Why: l.s("要你截一张登录页报错的图。", "A screenshot of the error on the sign-in page, please."), Accept: []string{".png", ".jpg"}, Multiple: true,
			Files: []PickedFile{{Name: "login-error.png", Size: 482_000, Done: 482_000}, {Name: "console.png", Size: 1_310_000, Done: 640_000}}}}),
		origin(Request{ID: "pick-failed", Kind: ReqPick, Expires: exp, Pick: &Pick{
			Why: l.s("需要设计稿来还原页面。", "The design file, to rebuild the page from."), Error: PickFailed}}),
		origin(Request{ID: "secret-key", Kind: ReqSecret, Expires: exp, Secret: &Secret{
			Why:       l.s("部署要用服务器的 SSH 私钥。", "The deploy needs the server's SSH key."),
			Multiline: true, Expiry: 24 * time.Hour,
			Names: []SecretName{{Name: "DEPLOY_SSH_KEY", Value: "-----BEGIN OPENSSH PRIVATE KEY-----\nb3BlbnNzaC1rZXktdjEAAAAA\n-----END OPENSSH PRIVATE KEY-----"}}}}),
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

// authDetail is a failed login's details, as sshx words it.
func authDetail(now time.Time) *ConnDetail {
	return &ConnDetail{Target: "ora1", Address: "ubuntu@127.0.0.1:2201", At: now,
		Message: `ssh: authentication as ubuntu@127.0.0.1:2201 failed (offered keys: C:\Users\dev\.ssh\id_ed25519): ssh: unable to authenticate, attempted methods [none publickey], no supported methods remain`}
}

// setupTmuxConfig is ADR-0002's five lines, as the app gives them.
const setupTmuxConfig = "set -s extended-keys on\nset -as terminal-features 'xterm*:extkeys'\nset -g allow-passthrough on\nset -g set-clipboard on\nset -g focus-events on"

// What Phroura writes, as the helper reports it (protocol §7.6).
const (
	fixPathBlock    = "# >>> phroura >>>\nexport PATH=\"$HOME/.phroura/bin:$PATH\"\n# <<< phroura <<<\n"
	fixTmuxBlock    = "# phroura:begin\n# Managed by phroura setup; this block is replaced on update.\n" + setupTmuxConfig + "\n# phroura:end\n"
	fixClaudeHook   = "{\n  \"hooks\": [\n    {\n      \"type\": \"command\",\n      \"command\": \"$HOME/.phroura/bin/phroura hook claude\"\n    }\n  ]\n}"
	fixCodexHooks   = "[\n  {\n    \"hooks\": [\n      {\n        \"type\": \"command\",\n        \"command\": \"/home/dev/.phroura/bin/phroura hook codex\",\n        \"timeout\": 3\n      }\n    ]\n  }\n]"
	fixCodexNotify  = "notify = [\"/home/dev/.phroura/bin/phroura\", \"hook\", \"codex\"]\n"
	fixClaudeKeys   = "{\n  \"bindings\": [\n    {\n      \"context\": \"Chat\",\n      \"bindings\": {\n        \"ctrl+x ctrl+y\": \"chat:queueSubmit\"\n      }\n    }\n  ]\n}\n"
	fixCodexKeys    = "[tui.keymap.composer]\nsubmit = [\"enter\", \"ctrl-x ctrl-y\"]\nqueue = [\"tab\", \"ctrl-x ctrl-t\"]\n"
	fixPluginMarket = "{\n  \"source\": {\n    \"source\": \"directory\",\n    \"path\": \"/home/dev/.phroura/claude-plugin\"\n  }\n}"
	fixCodexRules   = "# phroura:managed: written by `phroura setup`; `phroura setup --remove` deletes it.\n# Lets phroura's agent commands reach the terminal's socket, which the Codex sandbox blocks.\nprefix_rule(\n    pattern = [\"phroura\", [\"ping\", \"preview\", \"wait\", \"cancel\", \"status\"]],\n    decision = \"allow\",\n    justification = \"phroura talks to the Phroura terminal over a Unix socket\",\n)\n"
	fixAgentsBlock  = "<!-- phroura:begin -->\n## Phroura\n\nThis terminal can show web pages and take private input for you.\nRun `phroura --help` for the commands.\n<!-- phroura:end -->\n"
	fixSkill        = "---\nname: phroura\ndescription: Show web pages, screenshots and private input in the user's terminal.\n---\n\n# Phroura\n\nYou run in a terminal the user watches.\n\n- `phroura preview <url>` opens a page beside the terminal.\n- `phroura ping` checks the terminal is there.\n\nAdd `--json` for output a program reads.\n"
)

// fixClaudeAdd is what writing does to a settings.json holding hooks of
// its own: Phroura's hook at the end of five events, and the sixth added.
func fixClaudeAdd() []SetupChange {
	var out []SetupChange
	for i, ev := range []string{"SessionStart", "UserPromptSubmit", "PostToolUse", "Notification", "Stop"} {
		out = append(out, SetupChange{Op: proto.SetupOpInsert, Line: 14 + 9*i, Pointer: "/hooks/" + ev + "/1", Text: fixClaudeHook})
	}
	return append(out, SetupChange{Op: proto.SetupOpInsert, Line: 61, Pointer: "/hooks/SessionEnd",
		Text: "[\n  " + strings.ReplaceAll(fixClaudeHook, "\n", "\n  ") + "\n]"})
}

// fixClaudeRemove is what undoing deletes from it once written.
func fixClaudeRemove() []SetupChange {
	var out []SetupChange
	for i, ev := range []string{"SessionStart", "UserPromptSubmit", "PostToolUse", "Notification", "Stop"} {
		out = append(out, SetupChange{Op: proto.SetupOpDelete, Line: 14 + 9*i, Lines: 8, Pointer: "/hooks/" + ev + "/1", Text: fixClaudeHook})
	}
	return append(out, SetupChange{Op: proto.SetupOpDelete, Line: 61, Lines: 10, Pointer: "/hooks/SessionEnd",
		Text: "[\n  " + strings.ReplaceAll(fixClaudeHook, "\n", "\n  ") + "\n]"})
}

func fixFile(agent, kind, path string, state SetupState, add, remove []SetupChange) SetupFile {
	return SetupFile{Agent: agent, Kind: kind, Path: path, SetupItem: SetupItem{State: state}, Add: add, Remove: remove}
}

func fixTarget(dir string, f SetupFile) SetupTarget { return SetupTarget{SetupFile: f, Directory: dir} }

// firstSetup is a server not set up yet (§9.13, §11.3, §11.4): PATH to add
// to ~/.bashrc, no ~/.zshrc; tmux with three of the five settings not in
// effect in its running server; Claude Code to enable in one directory, not
// installed in another; Codex enabled, its hooks waiting for approval, one
// of them behind the user's own; pi with an extension of the same name.
func firstSetup() Setup {
	pending := SetupItem{State: SetupPending}
	claude, codex, pi := "~/.claude", "~/.codex", "~/.pi/agent"
	return Setup{
		Visible: true,
		Path: SetupPath{SetupItem: pending, Files: []SetupFile{
			fixFile("", "path", "~/.bashrc", SetupPending, []SetupChange{{Op: proto.SetupOpInsert, Line: 213, Text: fixPathBlock}}, []SetupChange{}),
			{Kind: "path", Path: "~/.zshrc", SetupItem: SetupItem{State: SetupSkipped}, Note: SetupNoteFileMissing},
		}},
		Tmux: SetupTmux{SetupItem: pending, Running: true, Files: []SetupFile{{
			Kind: "tmux", Path: "~/.tmux.conf", SetupItem: pending,
			Options: []string{"extended-keys", "terminal-features", "focus-events"},
			Add: []SetupChange{
				{Op: proto.SetupOpInsert, Line: 69, Text: fixTmuxBlock},
				{Op: proto.SetupOpRun, Text: "tmux set-option -s extended-keys on"},
				{Op: proto.SetupOpRun, Text: "tmux set-option -as terminal-features 'xterm*:extkeys'"},
				{Op: proto.SetupOpRun, Text: "tmux set-option -g focus-events on"},
			},
		}}},
		TmuxConfig: setupTmuxConfig,
		Agent: SetupAgent{
			SetupItem:   SetupItem{State: SetupConflict, Failure: SetupFailureConflict},
			NeedsAction: true,
			Dirs:        []SetupDir{{AgentClaude, claude}, {AgentClaude, "~/.claude-work"}, {AgentCodex, codex}, {proto.AgentPi, pi}},
			Targets: []SetupTarget{
				fixTarget(claude, fixFile(AgentClaude, "hooks", claude+"/settings.json", SetupPending, fixClaudeAdd(), nil)),
				fixTarget(claude, fixFile(AgentClaude, "docs", claude+"/skills/phroura/SKILL.md", SetupPending, []SetupChange{
					{Op: proto.SetupOpMkdir, Path: claude + "/skills"},
					{Op: proto.SetupOpMkdir, Path: claude + "/skills/phroura"},
					{Op: proto.SetupOpCreate, Text: fixSkill},
				}, nil)),
				// The submit chord Chat sends with while Claude Code works (ADR-0098).
				fixTarget(claude, fixFile(AgentClaude, proto.SetupKeys, claude+"/keybindings.json", SetupPending,
					[]SetupChange{{Op: proto.SetupOpCreate, Text: fixClaudeKeys}}, nil)),
				fixTarget("~/.claude-work", SetupFile{Agent: AgentClaude, Kind: "directory", Path: "~/.claude-work",
					SetupItem: SetupItem{State: SetupSkipped}, Note: SetupNoteFileMissing}),
				fixTarget(codex, SetupFile{Agent: AgentCodex, Kind: "hooks", Path: codex + "/hooks.json",
					SetupItem: SetupItem{State: SetupUntrusted}, Note: SetupNoteApproveCodex, Remove: []SetupChange{
						{Op: proto.SetupOpDelete, Line: 3, Lines: 11, Pointer: "/hooks/SessionStart", Text: fixCodexHooks},
						{Op: proto.SetupOpKeep, Line: 40, Lines: 9, Pointer: "/hooks/Stop/0", Reason: proto.SetupKeepPosition},
					}}),
				fixTarget(codex, fixFile(AgentCodex, "notify", codex+"/config.toml", SetupComplete, nil,
					[]SetupChange{{Op: proto.SetupOpDelete, Line: 1, Lines: 1, Text: fixCodexNotify}})),
				fixTarget(codex, fixFile(AgentCodex, proto.SetupKeys, codex+"/config.toml", SetupComplete, nil,
					[]SetupChange{{Op: proto.SetupOpDelete, Line: 41, Lines: 3, Text: fixCodexKeys}})),
				fixTarget(codex, fixFile(AgentCodex, "rules", codex+"/rules/phroura.rules", SetupComplete, nil, []SetupChange{
					{Op: proto.SetupOpRemove, Lines: 7, Text: fixCodexRules},
					{Op: proto.SetupOpRmdir, Path: codex + "/rules"},
				})),
				fixTarget(codex, fixFile(AgentCodex, "docs", codex+"/AGENTS.md", SetupComplete, nil,
					[]SetupChange{{Op: proto.SetupOpDelete, Line: 58, Lines: 6, Text: fixAgentsBlock}})),
				fixTarget(pi, SetupFile{Agent: proto.AgentPi, Kind: "hooks", Path: pi + "/extensions/phroura.ts",
					SetupItem: SetupItem{State: SetupConflict, Failure: SetupFailureConflict}, Note: SetupNotePiExtension}),
				fixTarget(pi, fixFile(proto.AgentPi, "docs", pi+"/skills/phroura/SKILL.md", SetupPending, []SetupChange{
					{Op: proto.SetupOpMkdir, Path: pi + "/skills"},
					{Op: proto.SetupOpMkdir, Path: pi + "/skills/phroura"},
					{Op: proto.SetupOpCreate, Text: fixSkill},
				}, nil)),
			},
		},
		// Claude Code's own status line command, not wrapped yet (ADR-0037).
		Statusline: SetupAgent{SetupItem: pending, NeedsAction: true, Targets: []SetupTarget{
			fixTarget(claude, fixFile(AgentClaude, proto.SetupStatusline, claude+"/settings.json", SetupPending,
				[]SetupChange{{Op: proto.SetupOpWrap, Line: 88, Pointer: "/statusLine/command", Text: proto.ClaudeStatuslinePrefix, Suffix: proto.ClaudeStatuslineSuffix}}, nil)),
		}},
		// Phroura's plugin for Claude Code, not on yet (ADR-0038): Claude's
		// settings already list a marketplace and enable plugins of their own.
		Plugin: SetupAgent{SetupItem: pending, NeedsAction: true, Targets: []SetupTarget{
			fixTarget(claude, fixFile(AgentClaude, proto.SetupPlugin, claude+"/settings.json", SetupPending, []SetupChange{
				{Op: proto.SetupOpInsert, Line: 94, Pointer: "/extraKnownMarketplaces/phroura", Text: fixPluginMarket},
				{Op: proto.SetupOpInsert, Line: 98, Pointer: "/enabledPlugins/phroura@phroura", Text: "true"},
			}, nil)),
		}},
	}
}

// doneSetup is that server set up: PATH and tmux written, with what undoing
// deletes; Claude Code and pi enabled, Codex approved.
func doneSetup() Setup {
	done := SetupItem{State: SetupComplete}
	s := firstSetup()
	s.Visible = false
	s.Path = SetupPath{SetupItem: done, Files: []SetupFile{
		fixFile("", "path", "~/.bashrc", SetupComplete, nil, []SetupChange{{Op: proto.SetupOpDelete, Line: 213, Lines: 3, Text: fixPathBlock}}),
		s.Path.Files[1],
	}}
	s.Tmux = SetupTmux{SetupItem: done, Running: true, Files: []SetupFile{
		fixFile("", "tmux", "~/.tmux.conf", SetupComplete, nil, []SetupChange{{Op: proto.SetupOpDelete, Line: 69, Lines: 8, Text: fixTmuxBlock}}),
	}}
	s.Agent.SetupItem, s.Agent.NeedsAction = done, false
	s.Statusline.SetupItem, s.Statusline.NeedsAction = done, false
	s.Statusline.Targets[0].SetupItem = done
	s.Statusline.Targets[0].Add = nil
	s.Statusline.Targets[0].Remove = []SetupChange{{Op: proto.SetupOpUnwrap, Line: 88, Pointer: "/statusLine/command", Text: proto.ClaudeStatuslinePrefix, Suffix: proto.ClaudeStatuslineSuffix}}
	s.Plugin.SetupItem, s.Plugin.NeedsAction = done, false
	s.Plugin.Targets[0].SetupItem = done
	s.Plugin.Targets[0].Add = nil
	s.Plugin.Targets[0].Remove = []SetupChange{
		{Op: proto.SetupOpDelete, Line: 94, Lines: 6, Pointer: "/extraKnownMarketplaces/phroura", Text: fixPluginMarket},
		{Op: proto.SetupOpDelete, Line: 104, Lines: 1, Pointer: "/enabledPlugins/phroura@phroura"},
	}
	for i := range s.Agent.Targets {
		tg := &s.Agent.Targets[i]
		if tg.State == SetupSkipped {
			continue
		}
		tg.SetupItem, tg.Note = done, SetupNoteNone
		switch {
		case tg.Agent == AgentClaude && tg.Kind == "hooks":
			tg.Add, tg.Remove = nil, fixClaudeRemove()
		case tg.Kind == "docs" && tg.Agent != AgentCodex:
			dir := strings.TrimSuffix(tg.Path, "/SKILL.md")
			tg.Add, tg.Remove = nil, []SetupChange{
				{Op: proto.SetupOpRemove, Lines: 13, Text: fixSkill},
				{Op: proto.SetupOpRmdir, Path: dir},
				{Op: proto.SetupOpRmdir, Path: path.Dir(dir)},
			}
		case tg.Agent == proto.AgentPi && tg.Kind == "hooks":
			tg.Remove = []SetupChange{{Op: proto.SetupOpRemove, Lines: 40}, {Op: proto.SetupOpRmdir, Path: "~/.pi/agent/extensions"}}
		case tg.Agent == AgentClaude && tg.Kind == proto.SetupKeys:
			tg.Add, tg.Remove = nil, []SetupChange{{Op: proto.SetupOpRemove, Lines: 10, Text: fixClaudeKeys}}
		}
	}
	return s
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

// environmentModel is the settings page on "Environment" for that server
// not set up yet: what writing PATH and tmux would do (§11.3).
func environmentModel(t testing.TB, l lang, now time.Time) *Model {
	m := settingsModel(t, l, now)
	m.Settings.Group = setEnvironment
	m.Settings.HoverHints = true
	m.Setup = firstSetup()
	m.Setup.Visible = false
	return m
}

// environmentDoneModel is the Environment page for the server set up: what undoing
// would delete, the card dismissed.
func environmentDoneModel(t testing.TB, l lang, now time.Time) *Model {
	m := environmentModel(t, l, now)
	m.Setup = doneSetup()
	m.Setup.Memory.Dismissed = true
	return m
}
