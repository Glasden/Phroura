package view

import (
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/gitgraph"
	"phroura/internal/proto"
	"phroura/internal/ui/locales"
)

// fixtureCommit is a commit of a fixture's history: its name stands for
// its hash, and names its parents.
type fixtureCommit struct {
	name, subject, author string
	ago                   time.Duration
	parents               []string
	local                 bool
	refs                  []CommitRef
}

// fixtureHash is the hash a fixture's commit of name has.
func fixtureHash(name string) string {
	sum := sha1.Sum([]byte(name))
	return hex.EncodeToString(sum[:])
}

// fixtureHistory is the History of commits, laid out as the app lays out
// a first page.
func fixtureHistory(now time.Time, all bool, commits []fixtureCommit) History {
	h := History{State: HistoryReady, All: all}
	var layout gitgraph.Layout
	for _, fc := range commits {
		c := Commit{Hash: fixtureHash(fc.name), Subject: fc.subject, Author: fc.author, Time: now.Add(-fc.ago),
			Merge: len(fc.parents) > 1, Local: fc.local, Refs: fc.refs}
		g := gitgraph.Commit{Hash: c.Hash}
		for _, p := range fc.parents {
			g.Parents = append(g.Parents, fixtureHash(p))
		}
		h.Commits = append(h.Commits, c)
		for _, row := range layout.Append([]gitgraph.Commit{g}) {
			h.Rows = append(h.Rows, row)
			h.Lanes = max(h.Lanes, row.Width())
		}
	}
	return h
}

const day24 = 24 * time.Hour

// atlasCommits is every branch of atlas-web: the branch checked out, two
// commits ahead of its upstream; another worktree's branch; and main, with
// a branch merged into it and a release tagged.
var atlasCommits = []fixtureCommit{
	{name: "c0", subject: "搜索页加上按标签过滤", author: "Lin Wei", ago: 12 * time.Minute, parents: []string{"c1"}, local: true,
		refs: []CommitRef{{Name: "feat/search", Kind: RefBranch, Head: true}}},
	{name: "c1", subject: "TagFilter 组件和它的测试", author: "Lin Wei", ago: 50 * time.Minute, parents: []string{"c3"}, local: true},
	{name: "c2", subject: "给 /orders 加分页", author: "Lin Wei", ago: 2 * time.Hour, parents: []string{"c4"}, local: true,
		refs: []CommitRef{{Name: "feat/orders-paging", Kind: RefBranch, Worktree: true}}},
	{name: "c3", subject: "搜索接口支持 tags 参数", author: "Lin Wei", ago: 3 * time.Hour, parents: []string{"c5"},
		refs: []CommitRef{{Name: "origin/feat/search", Kind: RefRemote}}},
	{name: "c4", subject: "订单列表的空状态", author: "Mara Okafor", ago: 5 * time.Hour, parents: []string{"c5"}, local: true},
	{name: "c5", subject: "Merge branch 'feat/seed-tags'", author: "Mara Okafor", ago: 26 * time.Hour, parents: []string{"c6", "c7"},
		refs: []CommitRef{{Name: "main", Kind: RefBranch}, {Name: "origin/main", Kind: RefRemote}, {Name: "origin/HEAD", Kind: RefRemote}}},
	{name: "c6", subject: "升级 svelte-check 到 4.1", author: "Mara Okafor", ago: 2 * day24, parents: []string{"c8"}},
	{name: "c7", subject: "给种子数据补上 tags 字段", author: "Lin Wei", ago: 2*day24 + 3*time.Hour, parents: []string{"c8"}},
	{name: "c8", subject: "发布 0.3.0", author: "Mara Okafor", ago: 6 * day24, parents: []string{"c9"},
		refs: []CommitRef{{Name: "v0.3.0", Kind: RefTag}}},
	{name: "c9", subject: "修复登录页的跳转", author: "Lin Wei", ago: 7 * day24, parents: []string{"c10"}},
	{name: "c10", subject: "整理 API 的错误码", author: "Lin Wei", ago: 9 * day24, parents: []string{"c11"}},
	{name: "c11", subject: "Initial commit", author: "Mara Okafor", ago: 400 * day24},
}

// branchCommits is atlasCommits as the checked-out branch alone lists
// them: what HEAD reaches.
func branchCommits() []fixtureCommit {
	var out []fixtureCommit
	for _, c := range atlasCommits {
		if c.name != "c2" && c.name != "c4" {
			out = append(out, c)
		}
	}
	return out
}

// inHistory shows the tab's history, of every branch with all.
func inHistory(all bool) func(t testing.TB, l lang, now time.Time) *Model {
	return func(t testing.TB, l lang, now time.Time) *Model {
		m := diffModel(t, l, now)
		d := m.Right.Tabs[1].Diff
		d.Mode, d.Upstream, d.Ahead, d.Behind = DiffHistory, "origin/feat/search", 2, 0
		// The tab bar tells the same of the session's branch.
		m.BranchSync = d.GitSync
		if all {
			d.History = fixtureHistory(now, true, atlasCommits)
		} else {
			d.History = fixtureHistory(now, false, branchCommits())
			d.History.More = true
		}
		return m
	}
}

// inCommit shows the changes of the history's second commit.
func inCommit(t testing.TB, l lang, now time.Time) *Model {
	m := inHistory(false)(t, l, now)
	d := m.Right.Tabs[1].Diff
	c := d.History.Commits[1]
	d.Compare = &DiffCompare{Head: c.Hash, Commit: &c,
		Message: "过滤条放在搜索框下面，选中的标签写进 URL 的 tag 参数，\n刷新和分享链接都保得住。\n\n没有标签的结果在选了任何标签时都不显示。"}
	d.Files = []DiffFile{
		{Status: 'A', Path: "src/lib/components/TagFilter.svelte", Added: 73},
		{Status: 'A', Path: "src/lib/components/TagFilter.test.ts", Added: 41},
		{Status: 'M', Path: "src/lib/components/index.ts", Added: 1},
	}
	d.Chosen = 0
	d.Body = DiffBody{State: FileLoaded, Code: diffState("TagFilter.svelte", "", "<script lang=\"ts\">\n  export let tags: string[] = [];\n  export let active = 'all';\n</script>\n\n<ul class=\"tags\">\n  {#each ['all', ...tags] as tag}\n    <li><button class:active={tag === active} on:click={() => (active = tag)}>{tag}</button></li>\n  {/each}\n</ul>\n")}
	return m
}

// manyLanes is a history of more branches than the graph draws lanes for:
// eight tips over one commit.
func manyLanes(t testing.TB, l lang, now time.Time) *Model {
	m := inHistory(true)(t, l, now)
	var commits []fixtureCommit
	for i := range 8 {
		commits = append(commits, fixtureCommit{name: fmt.Sprintf("tip%d", i), subject: fmt.Sprintf("试验 %d：换一种分词", i+1), author: "Lin Wei",
			ago: time.Duration(i+1) * time.Hour, parents: []string{"c5"}, local: true,
			refs: []CommitRef{{Name: fmt.Sprintf("try/tokenizer-%d", i+1), Kind: RefBranch, Worktree: i > 0, Head: i == 0}}})
	}
	m.Right.Tabs[1].Diff.History = fixtureHistory(now, true, append(commits, atlasCommits[5:]...))
	return m
}

var gitScreens = []screen{
	{name: "git-history", w: 1440, h: 900, model: inHistory(true),
		want: func(tx locales.Messages) []string {
			return []string{tx.GitModeHistory(), tx.HistoryScopeAll(), "feat/search", "origin/main", "v0.3.0", "给 /orders 加分页"}
		}},
	{name: "git-history-branch", w: 1440, h: 900, model: inHistory(false),
		want: func(tx locales.Messages) []string {
			return []string{tx.HistoryScopeBranch(), "搜索页加上按标签过滤", "Initial commit"}
		}},
	{name: "git-history-narrow", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := inHistory(true)(t, l, now)
			m.Panes.Right = 360
			return m
		},
		want: func(tx locales.Messages) []string { return []string{tx.GitModeHistory(), "feat/search"} }},
	{name: "git-history-wide", w: 1920, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := inHistory(true)(t, l, now)
			m.Panes.Right = 1000
			return m
		},
		want: func(tx locales.Messages) []string { return []string{"Mara Okafor", fixtureHash("c0")[:shortHash]} }},
	{name: "git-history-lanes", w: 1440, h: 900, model: manyLanes,
		want: func(tx locales.Messages) []string { return []string{"try/tokenizer-1", "+2"} }},
	{name: "git-commit", w: 1440, h: 900, model: inCommit,
		want: func(tx locales.Messages) []string {
			return []string{fixtureHash("c1")[:shortHash], "TagFilter 组件和它的测试", "TagFilter.test.ts"}
		}},
	{name: "git-clean", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := inHistory(false)(t, l, now)
			d := m.Right.Tabs[1].Diff
			d.Mode, d.Base, d.Files, d.Chosen, d.Body = DiffChanges, "HEAD", nil, -1, DiffBody{}
			return m
		},
		want: func(tx locales.Messages) []string {
			return []string{tx.DiffClean(), tx.HistoryRecent(), "搜索页加上按标签过滤"}
		}},
	{name: "git-history-zoom", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := inCommit(t, l, now)
			d := m.Right.Tabs[1].Diff
			compare := d.Compare
			d.History = fixtureHistory(now, true, atlasCommits)
			d.Compare = compare
			m.ZoomHistory("diff-atlas")
			return m
		},
		// A second frame: the rows take the width the first laid out.
		act: func(tt *ui.Tester) { tt.Frame() },
		want: func(tx locales.Messages) []string {
			return []string{tx.HistoryScopeAll(), "Mara Okafor", "给 /orders 加分页", "TagFilter.test.ts"}
		}},
	{name: "git-history-zoom-empty", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := inHistory(true)(t, l, now)
			m.ZoomHistory("diff-atlas")
			return m
		},
		want: func(tx locales.Messages) []string { return []string{tx.HistoryZoomPick(), "v0.3.0"} }},
	{name: "git-base", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := diffModel(t, l, now)
			withRefs(now, m.Right.Tabs[1].Diff)
			// The session's Chat has a card of changes: its turn under HEAD.
			m.Right.Tabs[1].Diff.TurnOffered = true
			return m
		},
		act: func(tt *ui.Tester) {
			// The base's button, at the left of the header's second row: its
			// name is in the screen's language.
			tt.ClickAt(975, 138)
			tt.Frame()
			tt.Frame()
		},
		want: func(tx locales.Messages) []string {
			return []string{tx.DiffBaseTurnOption(), tx.DiffBaseUpstream("origin/feat/search"), tx.DiffBaseForkOf("main"), tx.DiffBaseBranches(), "feat/orders-paging"}
		}},
	{name: "git-operation", w: 1440, h: 900,
		model: diffEdit(func(d *Diff) {
			d.Base, d.Upstream, d.Ahead, d.Behind, d.Operation = "HEAD", "origin/feat/search", 2, 3, proto.GitOpRebase
			d.Files = slices.Insert(d.Files, 0, DiffFile{Status: 'U', Path: "src/lib/server/search.ts", Added: 9, Removed: 4})
			d.Chosen = 1
		}),
		want: func(tx locales.Messages) []string { return []string{tx.GitOpRebase(), "search.ts"} }},
}

func TestGitScreens(t *testing.T) { runScreens(t, gitScreens) }

// gitReference are the Git tab's screens docs/screens keeps: the history
// with its graph, a commit, the history over the window, the clean working
// tree, the base's popover, the writes, and a change doc.
func gitReference() []screen {
	var out []screen
	for _, sc := range gitScreens {
		switch sc.name {
		case "git-history", "git-commit", "git-history-zoom", "git-clean", "git-base":
			out = append(out, sc)
		}
	}
	for _, sc := range gitWriteScreens {
		switch sc.name {
		case "git-write", "git-write-failed", "git-write-discard", "git-write-hunk":
			out = append(out, sc)
		}
	}
	// A file's change in the center, the Git tab its list alone (ADR-0120).
	for _, sc := range changeScreens {
		if sc.name == "change-doc" {
			out = append(out, sc)
		}
	}
	return out
}

// withRefs gives the tab an upstream and the repository's branches, as
// the base's popover lists them.
func withRefs(now time.Time, d *Diff) {
	d.Base, d.Upstream, d.Ahead, d.Behind = "HEAD", "origin/feat/search", 2, 0
	d.Refs = DiffRefs{Default: "main", Branches: []DiffBranch{
		{Name: "feat/search", Time: now.Add(-12 * time.Minute)},
		{Name: "feat/orders-paging", Time: now.Add(-2 * time.Hour)},
		{Name: "main", Time: now.Add(-26 * time.Hour)},
		{Name: "feat/seed-tags", Time: now.Add(-2 * day24)},
		{Name: "origin/feat/search", Remote: true, Time: now.Add(-3 * time.Hour)},
		{Name: "origin/main", Remote: true, Time: now.Add(-26 * time.Hour)},
		{Name: "origin/release/0.3", Remote: true, Time: now.Add(-6 * day24)},
		{Name: "-p", Remote: true},
	}}
}

// The base's popover offers the upstream and the fork point from the main
// branch beside HEAD, and the repository's branches, which it asks for as
// it opens and what is typed narrows (§9.8). A name git would take for an
// option is not offered.
func TestDiffBasePresets(t *testing.T) {
	var got []Action
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := diffModel(t, "en", now)
		withRefs(now, m.Right.Tabs[1].Diff)
		m.Do = func(a Action) { got = append(got, a) }
		return m
	})
	tx := locales.In("en")
	d := m.Right.Tabs[1].Diff
	open := func() {
		t.Helper()
		got = nil
		if err := tt.Click(tx.DiffBaseChoose()); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		tt.Frame()
		if len(got) != 1 || got[0] != (Action{Kind: DoDiffRefs, Tab: "diff-atlas"}) {
			t.Fatalf("opening asked %+v", got)
		}
		got = nil
	}
	pick := func(label string, want Action) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatalf("%s: %v in %q", label, err, tt.Texts())
		}
		tt.Frame()
		if len(got) != 1 || got[0] != want {
			t.Fatalf("%s: %+v, want %+v", label, got, want)
		}
	}
	tt.Frame()
	count := func(s string) (n int) {
		for _, text := range tt.Texts() {
			if text == s {
				n++
			}
		}
		return n
	}
	own := count("feat/search")
	open()
	// Not what git would take for an option, nor the branch checked out.
	if count("-p") != 0 || count("feat/search") != own || !tt.HasText("origin/feat/search") {
		t.Fatalf("branches listed: -p %d, own %d of %d, upstream %v", count("-p"), count("feat/search"), own, tt.HasText("origin/feat/search"))
	}
	pick(tx.DiffBaseUpstream("origin/feat/search"), Action{Kind: DoDiffBase, Tab: "diff-atlas", Name: "origin/feat/search"})
	open()
	pick(tx.DiffBaseForkOf("main"), Action{Kind: DoDiffFork, Tab: "diff-atlas", Name: "main"})
	d.Base, d.Fork = "main", true
	tt.Frame()
	if !tt.HasText(tx.DiffBaseFork("main")) {
		t.Fatalf("the header does not say the fork point: %q", tt.Texts())
	}
	open()
	// The branch itself is another base than its fork point.
	pick("main", Action{Kind: DoDiffBase, Tab: "diff-atlas", Name: "main"})
	open()
	tt.Type("seed")
	tt.Frame()
	if tt.HasText("origin/main") || !tt.HasText("feat/seed-tags") {
		t.Fatalf("typing did not narrow the branches: %q", tt.Texts())
	}
	pick("feat/seed-tags", Action{Kind: DoDiffBase, Tab: "diff-atlas", Name: "feat/seed-tags"})

	// On the main branch there is no fork point from it to offer.
	d.Branch, d.Base, d.Fork = "main", "HEAD", false
	tt.Frame()
	open()
	if tt.HasText(tx.DiffBaseForkOf("main")) {
		t.Fatal("the main branch was offered its own fork point")
	}
}

// What the user does in a Git tab's history reaches the app (§9.8): the
// other view, the other scope, a commit and the way back from it.
func TestHistoryActions(t *testing.T) {
	var got []Action
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := diffModel(t, "en", now)
		m.Right.Tabs[1].Diff.History = fixtureHistory(now, false, branchCommits())
		m.Do = func(a Action) { got = append(got, a) }
		return m
	})
	tx := locales.In("en")
	d := m.Right.Tabs[1].Diff
	last := func(what string, want Action) {
		t.Helper()
		tt.Frame()
		if len(got) == 0 || got[len(got)-1] != want {
			t.Fatalf("%s: %+v, want %+v", what, got, want)
		}
		got = nil
	}
	tt.Frame()
	tt.Click(tx.GitModeHistory())
	last("history", Action{Kind: DoDiffMode, Tab: "diff-atlas"})
	if d.Mode != DiffHistory || !tt.HasText("修复登录页的跳转") {
		t.Fatalf("mode %v, texts %q", d.Mode, tt.Texts())
	}
	tt.Click(tx.HistoryScopeAll())
	last("scope", Action{Kind: DoHistoryScope, Tab: "diff-atlas"})
	if !d.History.All {
		t.Fatal("the scope did not change")
	}
	tt.Click("修复登录页的跳转")
	last("open", Action{Kind: DoHistoryOpen, Tab: "diff-atlas", Name: fixtureHash("c9")})

	c := d.History.Commits[1]
	d.Compare = &DiffCompare{Head: c.Hash, Commit: &c}
	tt.Frame()
	if !tt.HasText(c.Hash[:shortHash]) || tt.HasText(tx.HistoryScopeAll()) {
		t.Fatalf("the commit's header: %q", tt.Texts())
	}
	tt.Click(tx.CompareBackHistory())
	last("back", Action{Kind: DoCompareClose, Tab: "diff-atlas"})
}

// The app answers an action at once, in the middle of the frame that sent
// it: the commit is gone when its way back returns, the list when the scope
// changed, the files when a commit opens. The frame must get through that,
// as it does not with a Do that only records (found on Windows: going back
// from a commit took the window down).
func TestGitActionsChangeTheModelAtOnce(t *testing.T) {
	var d *Diff
	var last ActionKind
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := inHistory(false)(t, "en", now)
		d = m.Right.Tabs[1].Diff
		m.Do = func(a Action) {
			last = a.Kind
			switch a.Kind {
			case DoCompareClose:
				d.Compare, d.Files, d.Chosen, d.Body = nil, nil, -1, DiffBody{}
			case DoDiffMode:
				d.Compare = nil
			case DoHistoryOpen:
				for i := range d.History.Commits {
					if c := d.History.Commits[i]; c.Hash == a.Name {
						d.Compare, d.Files, d.Chosen, d.Body = &DiffCompare{Head: c.Hash, Commit: &c}, nil, -1, DiffBody{}
					}
				}
			case DoHistoryScope:
				d.History.Commits, d.History.Rows, d.History.Lanes, d.History.More = nil, nil, 0, false
				d.History.State = HistoryLoading
				d.History.Walk++
			}
		}
		return m
	})
	tx := locales.In("en")
	step := func(what, click string, want ActionKind) {
		t.Helper()
		tt.Frame()
		tt.Click(click)
		tt.Frame()
		tt.Frame()
		if last != want {
			t.Fatalf("%s: the last action is %v, want %v", what, last, want)
		}
	}
	history := d.History
	step("open", "修复登录页的跳转", DoHistoryOpen)
	if d.Compare == nil || !tt.HasText(tx.CommitNoFiles()) {
		t.Fatalf("the commit did not open: %q", tt.Texts())
	}
	step("back", tx.CompareBackHistory(), DoCompareClose)
	if d.Compare != nil || !tt.HasText("修复登录页的跳转") {
		t.Fatalf("the history did not come back: %q", tt.Texts())
	}
	step("open again", "修复登录页的跳转", DoHistoryOpen)
	step("the other view", tx.GitModeChanges(), DoDiffMode)
	if d.Compare != nil || d.Mode != DiffChanges {
		t.Fatalf("mode %v, compare %v", d.Mode, d.Compare)
	}
	step("history", tx.GitModeHistory(), DoDiffMode)
	step("scope", tx.HistoryScopeAll(), DoHistoryScope)
	if !tt.HasText(tx.FileLoading()) {
		t.Fatalf("the other scope's list is not being read: %q", tt.Texts())
	}
	// Over the window, where the list stays beside the commit.
	d.History = history
	tt.Frame()
	tt.Click(tx.HistoryZoom())
	step("open over the window", "修复登录页的跳转", DoHistoryOpen)
	if d.Compare == nil || m.ZoomedHistory() == "" {
		t.Fatalf("compare %v, zoomed %v", d.Compare, m.ZoomedHistory())
	}
}

// A list read anew shows its first commit when the one before did: the
// commits made since are above the one it kept its place by. Scrolled into
// older commits it stays there, and the list under a clean working tree
// starts at its top wherever History was left (§9.8; found on Windows: the
// commit just made was out of view above "the latest commits").
func TestHistoryReadAnewShowsTheNewCommits(t *testing.T) {
	var d *Diff
	tt, _, _ := run(t, func(now time.Time) *Model {
		m := inHistory(false)(t, "en", now)
		d = m.Right.Tabs[1].Diff
		return m
	})
	// long is a line of commits: those named, newest first, over 80 older.
	long := func(newest ...string) History {
		var list []fixtureCommit
		add := func(name string, ago time.Duration) {
			if len(list) > 0 {
				list[len(list)-1].parents = []string{name}
			}
			list = append(list, fixtureCommit{name: name, subject: name, ago: ago})
		}
		for i, name := range newest {
			add(name, time.Duration(i+1)*time.Minute)
		}
		for i := range 80 {
			add(fmt.Sprint("old", i), time.Duration(i+1)*time.Hour)
		}
		return fixtureHistory(tt.Now(), false, list)
	}
	frames := func() {
		for range 3 {
			tt.Frame()
		}
	}
	walk := 0
	show := func(newest ...string) {
		walk++
		d.History = long(newest...)
		d.History.Walk = walk
		frames()
	}
	show("first")
	if !tt.HasText("first") {
		t.Fatalf("the list does not start at its top: %q", tt.Texts())
	}
	// A commit is made: the list is read anew, one longer at its top.
	show("made since", "first")
	if !tt.HasText("made since") {
		t.Fatalf("the commit made since is out of view: %q", tt.Texts())
	}

	// Among older commits the list stays where it is.
	d.commitList.ScrollTo(60, ui.Start)
	frames()
	if tt.HasText("made since") || !tt.HasText("old60") {
		t.Fatalf("the list did not scroll: %q", tt.Texts())
	}
	walk++
	d.History.Walk = walk
	frames()
	if tt.HasText("made since") || !tt.HasText("old60") {
		t.Fatalf("the list left its place: %q", tt.Texts())
	}

	// The changes show, then a clean tree: the latest commits.
	d.Mode = DiffChanges
	frames()
	d.Files, d.Chosen = nil, -1
	frames()
	if !tt.HasText(locales.In("en").HistoryRecent()) || !tt.HasText("made since") {
		t.Fatalf("a clean tree does not show the latest commits: %q", tt.Texts())
	}
}

// The end of the list asks for older commits by itself once for a length
// of the list: a read that fails must not be asked again frame after
// frame. Its button asks again.
func TestHistoryMoreAsksOnce(t *testing.T) {
	more := 0
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := inHistory(false)(t, "en", now)
		m.Do = func(a Action) {
			if a.Kind == DoHistoryMore {
				more++
			}
		}
		return m
	})
	d := m.Right.Tabs[1].Diff
	for range 4 {
		tt.Frame()
	}
	if more != 1 {
		t.Fatalf("asked %d times by itself, want once", more)
	}
	tt.Click(locales.In("en").HistoryMore())
	tt.Frame()
	if more != 2 {
		t.Fatalf("asked %d times after the click, want 2", more)
	}
	// A longer list asks again at its end.
	d.History = fixtureHistory(tt.Now(), false, append(branchCommits(), fixtureCommit{name: "older", subject: "older", ago: 500 * day24}))
	d.History.More = true
	for range 3 {
		tt.Frame()
	}
	if more != 3 {
		t.Fatalf("asked %d times with a longer list, want 3", more)
	}
	// Another list of the same length is not the one that asked: the other
	// scope's, or the commits read anew once the refs moved.
	d.History.Walk++
	for range 3 {
		tt.Frame()
	}
	if more != 4 {
		t.Fatalf("asked %d times with another list as long, want 4", more)
	}
}

// The history fills the window when the user asks for it, with the focus
// on its close button, away from the terminal; a commit chosen there
// reaches the app, and Esc closes it (§9.8, §8 rule 6).
func TestHistoryZoom(t *testing.T) {
	var got []Action
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := inHistory(true)(t, "en", now)
		m.Do = func(a Action) { got = append(got, a) }
		return m
	})
	tx := locales.In("en")
	d := m.Right.Tabs[1].Diff
	tt.Frame()
	if m.ZoomedHistory() != "" || tt.HasText(tx.HistoryZoomPick()) {
		t.Fatal("open before it was asked for")
	}
	if err := tt.Click(tx.HistoryZoom()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if m.ZoomedHistory() != "diff-atlas" || !tt.HasText(tx.HistoryZoomPick()) || !tt.Focused(tx.HistoryZoomClose()) {
		t.Fatalf("not open with the focus: %q, focused %v", m.ZoomedHistory(), tt.Focused(tx.HistoryZoomClose()))
	}
	// One list of the commits: the tab under the view does not build its own.
	n := 0
	for _, s := range tt.Texts() {
		if s == "发布 0.3.0" {
			n++
		}
	}
	if n == 0 || n > 2 {
		t.Fatalf("the commit shows %d times", n)
	}
	got = nil
	if err := tt.Click("发布 0.3.0"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(got) != 1 || got[0] != (Action{Kind: DoHistoryOpen, Tab: "diff-atlas", Name: fixtureHash("c8")}) {
		t.Fatalf("choosing a commit: %+v", got)
	}
	c := d.History.Commits[8]
	d.Compare = &DiffCompare{Head: c.Hash, Commit: &c}
	d.Files = []DiffFile{{Status: 'M', Path: "package.json", Added: 1, Removed: 1}}
	d.Chosen = 0
	tt.Frame()
	tt.Frame()
	if tt.HasText(tx.HistoryZoomPick()) || !tt.HasText("package.json") || tt.HasText(tx.CompareBackHistory()) || !tt.HasText("修复登录页的跳转") {
		t.Fatalf("the commit beside the list: %q", tt.Texts())
	}
	// The commit chosen is not opened again.
	got = nil
	if err := tt.Click("发布 0.3.0"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(got) != 0 {
		t.Fatalf("the chosen commit was opened again: %+v", got)
	}

	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	tt.Frame()
	if m.ZoomedHistory() != "" {
		t.Fatal("Esc did not close it")
	}
	// The tab shows what the view showed.
	if !tt.HasText(tx.CompareBackHistory()) || !tt.HasText("package.json") {
		t.Fatalf("the tab after closing: %q", tt.Texts())
	}
}

// In the full-window history the arrows go from commit to commit, the
// focus on the close button or on a row, and the list follows; the
// changes' list of files keeps its own (§9.8).
func TestHistoryZoomArrows(t *testing.T) {
	var got []Action
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := inHistory(true)(t, "en", now)
		m.ZoomHistory("diff-atlas")
		return m
	})
	d := m.Right.Tabs[1].Diff
	// The app opens what is asked for, as it would.
	m.Do = func(a Action) {
		got = append(got, a)
		if a.Kind != DoHistoryOpen {
			return
		}
		for i := range d.History.Commits {
			if c := d.History.Commits[i]; c.Hash == a.Name {
				d.Compare = &DiffCompare{Head: c.Hash, Commit: &c}
				d.Files = []DiffFile{{Status: 'M', Path: "a.go", Added: 1}, {Status: 'M', Path: "b.go", Added: 1}}
				d.Chosen = 0
			}
		}
	}
	tx := locales.In("en")
	tt.Frame()
	tt.Frame()
	if !tt.Focused(tx.HistoryZoomClose()) {
		t.Fatal("not open with the focus")
	}
	opened := func(want ...string) {
		t.Helper()
		var names []string
		for _, a := range got {
			names = append(names, a.Name)
		}
		if !slices.Equal(names, want) {
			t.Fatalf("opened %v, want %v", names, want)
		}
		got = nil
	}
	key := func(k ui.Key) {
		tt.Key(0, k)
		tt.Frame()
		tt.Frame()
	}
	// None chosen: Down takes the first; Up at the first stays.
	key(ui.KeyDown)
	opened(fixtureHash("c0"))
	key(ui.KeyDown)
	key(ui.KeyDown)
	opened(fixtureHash("c1"), fixtureHash("c2"))
	key(ui.KeyUp)
	opened(fixtureHash("c1"))
	key(ui.KeyUp)
	key(ui.KeyUp)
	opened(fixtureHash("c0"))

	// From a row clicked, on to the last read, which comes into view.
	last := len(d.History.Commits) - 1
	if err := tt.Click(d.History.Commits[last-1].Subject); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	opened(d.History.Commits[last-1].Hash)
	key(ui.KeyDown)
	opened(d.History.Commits[last].Hash)
	if !tt.HasText(d.History.Commits[last].Subject) {
		t.Fatal("the last commit is not in view")
	}
	key(ui.KeyDown)
	opened()
	if m.ZoomedHistory() == "" {
		t.Fatal("the view closed")
	}

	// In the list of files they are its own.
	if err := tt.Click("a.go"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	got = nil
	key(ui.KeyDown)
	for _, a := range got {
		if a.Kind == DoHistoryOpen {
			t.Fatalf("Down in the files opened a commit: %+v", got)
		}
	}
}

// A request that comes while the history fills the window leaves it and
// the focus where they are; the header counts it, and its chip closes the
// view for the card to show (§8 rule 1, AGENTS.md invariant 4). The view
// goes with its tab.
func TestHistoryZoomRequestsDoNotTakeOver(t *testing.T) {
	tt, m, _ := run(t, func(now time.Time) *Model {
		m := inHistory(true)(t, "en", now)
		m.ZoomHistory("diff-atlas")
		return m
	})
	tx := locales.In("en")
	tt.Frame()
	tt.Frame()
	if tt.HasText(tx.DrawerPending(1)) || !tt.Focused(tx.HistoryZoomClose()) {
		t.Fatalf("a chip without a request, or no focus: %v", tt.Focused(tx.HistoryZoomClose()))
	}
	m.Pending = []Request{tunnelRequest("en", time.Now())}
	tt.Frame()
	tt.Frame()
	if m.ZoomedHistory() == "" || !tt.Focused(tx.HistoryZoomClose()) {
		t.Fatal("the request took over")
	}
	if err := tt.Click(tx.DrawerPending(1)); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	if m.ZoomedHistory() != "" || !tt.HasText(tx.CardAllow()) {
		t.Fatalf("no card after the chip: %q", m.ZoomedHistory())
	}

	m.Pending = nil
	m.ZoomHistory("diff-atlas")
	tt.Frame()
	tt.Frame()
	m.Right.Tabs[1].Diff.State = DiffFailed
	tt.Frame()
	if m.ZoomedHistory() != "" {
		t.Fatal("open over a tab with nothing to show")
	}
}
