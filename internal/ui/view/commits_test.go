package view

import (
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"slices"
	"testing"
	"time"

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
	{name: "git-operation", w: 1440, h: 900,
		model: diffEdit(func(d *Diff) {
			d.Base, d.Upstream, d.Ahead, d.Behind, d.Operation = "HEAD", "origin/feat/search", 2, 3, proto.GitOpRebase
			d.Files = slices.Insert(d.Files, 0, DiffFile{Status: 'U', Path: "src/lib/server/search.ts", Added: 9, Removed: 4})
			d.Chosen = 1
		}),
		want: func(tx locales.Messages) []string { return []string{tx.GitOpRebase(), "search.ts"} }},
}

func TestGitScreens(t *testing.T) { runScreens(t, gitScreens) }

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
}
