package app

import (
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

// chainHash is the hash of commit i of a test's history.
func chainHash(i int) string { return strings.Repeat(fmt.Sprintf("%04x", i), 10) }

// chain is n commits in a line, the newest first, each the parent of the
// one before it; the first carries the checked-out branch.
func chain(n int) []proto.GitCommit {
	out := make([]proto.GitCommit, n)
	for i := range out {
		out[i] = proto.GitCommit{Hash: chainHash(i), Subject: fmt.Sprintf("commit %d", i), Author: "dev",
			Time: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC).Add(-time.Duration(i) * time.Hour).Format(time.RFC3339),
			Refs: []proto.GitRef{}, Local: i < 2}
		if i+1 < n {
			out[i].Parents = []string{chainHash(i + 1)}
		}
	}
	out[0].Refs = []proto.GitRef{{Name: "main", Kind: proto.GitRefBranch, Head: true}, {Name: "wt", Kind: proto.GitRefBranch}, {Name: "weird", Kind: "note"}}
	return out
}

// logServe has f answer git.log with pages of list, or of every when all
// branches are asked for, under the state *state; a commit asked for with
// its body gets one.
func logServe(f *diffServe, list, every []proto.GitCommit, state *atomic.Value) {
	f.log = func(p proto.GitLogParams) (proto.GitLogResult, error) {
		if p.Body {
			body := "why it was done\n"
			return proto.GitLogResult{Commits: []proto.GitCommit{{Hash: p.Rev, Subject: "asked", Author: "dev", Body: &body}}}, nil
		}
		from := list
		if p.All {
			from = every
		}
		start := min(p.Skip, len(from))
		end := min(len(from), start+p.PageSize())
		return proto.GitLogResult{Commits: from[start:end], More: end < len(from), State: state.Load().(string)}, nil
	}
}

func headPointer(i int) *string {
	h := chainHash(i)
	return &h
}

// History reads its first page when it first shows, the next pages as they
// are asked for, and another list for the other scope; the graph's rows
// go with the commits (ADR-0031).
func TestHistoryPagesAndScope(t *testing.T) {
	f := &diffServe{result: proto.GitChangesResult{Root: "/project", Branch: "main", Head: headPointer(0), Files: []proto.GitChange{change("a", false, 1)}}}
	var state atomic.Value
	state.Store("s1")
	every := chain(3)
	every[1].Parents = []string{chainHash(2), chainHash(900)}
	logServe(f, chain(150), every, &state)
	f.setWorktrees(func(string) (proto.GitWorktreesResult, error) {
		return proto.GitWorktreesResult{Worktrees: []proto.GitWorktree{{Path: "/project", Branch: "main"}, {Path: "/wt", Branch: "wt"}}}, nil
	})
	a, p, _ := diffFixture(t, f)
	a.openDiff("one", "/project", "")
	tab := awaitDiff(t, a, p, "one")
	d := tab.diff
	if len(f.logCalls()) != 0 || d.History.State != view.HistoryUnread {
		t.Fatalf("the commits were read before History showed: %+v", f.logCalls())
	}

	d.Mode = view.DiffHistory
	a.do(view.Action{Kind: view.DoDiffMode, Tab: tab.id})
	if d.History.State != view.HistoryLoading {
		t.Fatalf("state %v while reading", d.History.State)
	}
	until(t, p.drain, func() bool { return d.History.State == view.HistoryReady })
	h := &d.History
	if len(h.Commits) != commitsPage || len(h.Rows) != commitsPage || !h.More || h.Lanes != 1 {
		t.Fatalf("first page: %d commits, %d rows, more %v, lanes %d", len(h.Commits), len(h.Rows), h.More, h.Lanes)
	}
	first := h.Commits[0]
	if first.Hash != chainHash(0) || !first.Local || first.Merge || first.Time.IsZero() || len(first.Refs) != 2 ||
		first.Refs[0] != (view.CommitRef{Name: "main", Kind: view.RefBranch, Head: true}) ||
		first.Refs[1] != (view.CommitRef{Name: "wt", Kind: view.RefBranch, Worktree: true}) {
		t.Fatalf("first commit %+v", first)
	}
	if calls := f.logCalls(); len(calls) != 1 || calls[0] != (proto.GitLogParams{Repo: "/project", Limit: commitsPage}) {
		t.Fatalf("first read %+v", calls)
	}

	a.do(view.Action{Kind: view.DoHistoryMore, Tab: tab.id})
	if !h.Paging {
		t.Fatal("no sign of the next page being read")
	}
	a.do(view.Action{Kind: view.DoHistoryMore, Tab: tab.id})
	until(t, p.drain, func() bool { return !h.Paging })
	if len(h.Commits) != 150 || len(h.Rows) != 150 || h.More || h.Rows[149].Lane != 0 || len(h.Rows[149].In) != 1 {
		t.Fatalf("second page: %d commits, %d rows, more %v", len(h.Commits), len(h.Rows), h.More)
	}
	if calls := f.logCalls(); len(calls) != 2 || calls[1].Skip != commitsPage {
		t.Fatalf("reads %+v", calls)
	}
	a.do(view.Action{Kind: view.DoHistoryMore, Tab: tab.id})
	if len(f.logCalls()) != 2 {
		t.Fatal("read past the last commit")
	}

	h.All = true
	a.do(view.Action{Kind: view.DoHistoryScope, Tab: tab.id})
	if len(h.Commits) != 0 || h.State != view.HistoryLoading {
		t.Fatalf("the other scope's commits stayed: %d, %v", len(h.Commits), h.State)
	}
	until(t, p.drain, func() bool { return h.State == view.HistoryReady })
	if len(h.Commits) != 3 || !h.Commits[1].Merge || h.Lanes != 2 || h.More {
		t.Fatalf("all branches: %d commits, lanes %d: %+v", len(h.Commits), h.Lanes, h.Rows)
	}
	if calls := f.logCalls(); !calls[len(calls)-1].All || calls[len(calls)-1].Skip != 0 {
		t.Fatalf("scope read %+v", calls[len(calls)-1])
	}
}

// The list's end may show while the first page is read anew: the view asks
// for older commits once for a list, so the request waits for that read
// instead of being dropped. A list that replaces another is another walk,
// which is what lets the view ask again at its end.
func TestHistoryMoreWaitsForTheFirstPage(t *testing.T) {
	f := &diffServe{result: proto.GitChangesResult{Root: "/project", Branch: "main", Head: headPointer(0), Files: []proto.GitChange{change("a", false, 1)}}}
	var state atomic.Value
	state.Store("s1")
	logServe(f, chain(250), chain(250), &state)
	a, p, _ := diffFixture(t, f)
	a.openDiff("one", "/project", "")
	tab := awaitDiff(t, a, p, "one")
	d, h := tab.diff, &tab.diff.History
	d.Mode = view.DiffHistory
	a.do(view.Action{Kind: view.DoDiffMode, Tab: tab.id})
	until(t, p.drain, func() bool { return h.State == view.HistoryReady })
	walk := h.Walk

	// The same list read anew, and its end shows meanwhile.
	a.readCommits(tab, true)
	a.do(view.Action{Kind: view.DoHistoryMore, Tab: tab.id})
	until(t, p.drain, func() bool { return !tab.commits.busy && !h.Paging })
	if len(h.Commits) != 2*commitsPage || !h.More || h.Walk != walk {
		t.Fatalf("%d commits, more %v, walk %d (was %d)", len(h.Commits), h.More, h.Walk, walk)
	}
	if calls := f.logCalls(); len(calls) != 3 || calls[1].Skip != 0 || calls[2].Skip != commitsPage {
		t.Fatalf("reads %+v", calls)
	}

	// The refs moved: the first page replaces the list, as another walk,
	// and the request that waited reads on from it.
	state.Store("s2")
	a.readCommits(tab, true)
	a.do(view.Action{Kind: view.DoHistoryMore, Tab: tab.id})
	until(t, p.drain, func() bool { return !tab.commits.busy && !h.Paging })
	if len(h.Commits) != 2*commitsPage || h.Walk != walk+1 {
		t.Fatalf("after the refs moved: %d commits, walk %d (was %d)", len(h.Commits), h.Walk, walk)
	}

	// The other scope's list is another walk too.
	h.All = true
	a.do(view.Action{Kind: view.DoHistoryScope, Tab: tab.id})
	if h.Walk != walk+2 {
		t.Fatalf("walk %d after the scope changed, want %d", h.Walk, walk+2)
	}
	until(t, p.drain, func() bool { return h.State == view.HistoryReady })
	if len(h.Commits) != commitsPage || !h.More {
		t.Fatalf("the other scope: %d commits, more %v", len(h.Commits), h.More)
	}
}

// A commit opened from History has the tab list and read that commit's
// changes, with the rest of its message; going back asks for the working
// tree's again, and so does the other view. A hash History does not list
// opens nothing.
func TestHistoryOpensCommit(t *testing.T) {
	f := &diffServe{result: proto.GitChangesResult{Root: "/project", Branch: "main", Head: headPointer(0), Files: []proto.GitChange{change("a", false, 1)}},
		versions: map[string]proto.GitFileVersionsResult{"a": {Old: textPointer("old"), New: textPointer("new")}}}
	var state atomic.Value
	state.Store("s1")
	logServe(f, chain(5), chain(5), &state)
	a, p, _ := diffFixture(t, f)
	browseTimers(a)
	a.openDiff("one", "/project", "")
	tab := awaitDiff(t, a, p, "one")
	d := tab.diff
	d.Mode = view.DiffHistory
	a.do(view.Action{Kind: view.DoDiffMode, Tab: tab.id})
	until(t, p.drain, func() bool { return d.History.State == view.HistoryReady })

	a.do(view.Action{Kind: view.DoHistoryOpen, Tab: tab.id, Name: chainHash(77)})
	a.do(view.Action{Kind: view.DoHistoryOpen, Tab: tab.id, Name: "-p"})
	if d.Compare != nil {
		t.Fatalf("opened a commit that is not listed: %+v", d.Compare)
	}
	a.do(view.Action{Kind: view.DoHistoryOpen, Tab: tab.id, Name: chainHash(3)})
	if d.Compare == nil || d.Compare.Head != chainHash(3) || d.Compare.Base != "" || d.Compare.Commit == nil || d.Compare.Commit.Subject != "commit 3" || len(d.Files) != 0 {
		t.Fatalf("compare %+v, files %d", d.Compare, len(d.Files))
	}
	until(t, p.drain, func() bool {
		return len(d.Files) == 1 && d.Body.State == view.FileLoaded && d.Compare.Message != ""
	})
	lists, reads, _ := f.calls()
	if last := lists[len(lists)-1]; last.Head != chainHash(3) || last.Base != "" || last.Repo != "/project" {
		t.Fatalf("listing asked %+v", last)
	}
	if last := reads[len(reads)-1]; last.Head != chainHash(3) || last.Base != "" || last.Staged || last.Path != "a" {
		t.Fatalf("versions asked %+v", last)
	}
	if d.Compare.Message != "why it was done\n" {
		t.Fatalf("message %q", d.Compare.Message)
	}
	if calls := f.logCalls(); calls[len(calls)-1] != (proto.GitLogParams{Repo: "/project", Rev: chainHash(3), Limit: 1, Body: true}) {
		t.Fatalf("message asked %+v", calls[len(calls)-1])
	}

	a.do(view.Action{Kind: view.DoCompareClose, Tab: tab.id})
	if d.Compare != nil || d.Mode != view.DiffHistory {
		t.Fatalf("after going back: %+v, mode %v", d.Compare, d.Mode)
	}
	until(t, p.drain, func() bool {
		lists, _, _ := f.calls()
		return lists[len(lists)-1].Head == "" && len(d.Files) == 1 && !tab.busy
	})

	a.do(view.Action{Kind: view.DoHistoryOpen, Tab: tab.id, Name: chainHash(1)})
	d.Mode = view.DiffChanges
	a.do(view.Action{Kind: view.DoDiffMode, Tab: tab.id})
	if d.Compare != nil {
		t.Fatal("the other view still showed the commit")
	}
	until(t, p.drain, func() bool {
		lists, reads, _ := f.calls()
		return lists[len(lists)-1].Head == "" && reads[len(reads)-1].Head == "" && d.Body.State == view.FileLoaded && !tab.busy
	})
}

// History follows the repository: it reads its first page again when the
// working tree's commit moved while it shows, keeps the list when nothing
// moved, and only marks it stale while the changes show.
func TestHistoryFollowsHead(t *testing.T) {
	result := proto.GitChangesResult{Root: "/project", Branch: "main", Head: headPointer(0), Files: []proto.GitChange{change("a", false, 1)}}
	f := &diffServe{result: result}
	var state atomic.Value
	state.Store("s1")
	logServe(f, chain(5), chain(5), &state)
	a, p, _ := diffFixture(t, f)
	a.openDiff("one", "/project", "")
	tab := awaitDiff(t, a, p, "one")
	d := tab.diff
	d.Mode = view.DiffHistory
	a.do(view.Action{Kind: view.DoDiffMode, Tab: tab.id})
	until(t, p.drain, func() bool { return d.History.State == view.HistoryReady })
	relist := func() {
		t.Helper()
		lists, _, _ := f.calls()
		a.requestDiffNow(tab)
		until(t, p.drain, func() bool {
			now, _, _ := f.calls()
			return len(now) > len(lists) && !tab.busy && !tab.commits.busy
		})
	}

	relist()
	if n := len(f.logCalls()); n != 1 {
		t.Fatalf("%d reads of an unchanged history", n)
	}
	rows := &d.History.Rows[0]

	// A commit was made: the same list one longer, under another state.
	result.Head = headPointer(900)
	f.setResult(result, nil)
	state.Store("s2")
	relist()
	if n := len(f.logCalls()); n != 2 {
		t.Fatalf("%d reads after HEAD moved", n)
	}
	if &d.History.Rows[0] == rows {
		t.Fatal("the list was not laid out anew for another walk")
	}

	// While the changes show, the list only goes stale.
	d.Mode = view.DiffChanges
	a.do(view.Action{Kind: view.DoDiffMode, Tab: tab.id})
	result.Head = headPointer(901)
	f.setResult(result, nil)
	relist()
	if n := len(f.logCalls()); n != 2 || d.History.State != view.HistoryUnread || len(d.History.Commits) != 5 {
		t.Fatalf("hidden: %d reads, state %v, %d commits", n, d.History.State, len(d.History.Commits))
	}
	d.Mode = view.DiffHistory
	a.do(view.Action{Kind: view.DoDiffMode, Tab: tab.id})
	until(t, p.drain, func() bool { return d.History.State == view.HistoryReady })
	if n := len(f.logCalls()); n != 3 {
		t.Fatalf("%d reads after History showed again", n)
	}
}

// A clean working tree lists the latest commits in place of its changes,
// without being asked (§9.8). A helper without git.log leaves the plain
// empty state, and is not asked again with every listing.
func TestCleanTreeListsCommits(t *testing.T) {
	f := &diffServe{result: proto.GitChangesResult{Root: "/project", Branch: "main", Head: headPointer(0)}}
	var state atomic.Value
	state.Store("s1")
	logServe(f, chain(4), chain(4), &state)
	a, p, _ := diffFixture(t, f)
	a.openDiff("one", "/project", "")
	tab := awaitDiff(t, a, p, "one")
	until(t, p.drain, func() bool { return tab.diff.History.State == view.HistoryReady })
	if tab.diff.Mode != view.DiffChanges || len(tab.diff.History.Commits) != 4 {
		t.Fatalf("mode %v, %d commits", tab.diff.Mode, len(tab.diff.History.Commits))
	}

	old := &diffServe{result: proto.GitChangesResult{Root: "/project", Branch: "main", Head: headPointer(0)}}
	a, p, _ = diffFixture(t, old)
	a.openDiff("one", "/project", "")
	tab = awaitDiff(t, a, p, "one")
	until(t, p.drain, func() bool { return tab.diff.History.State == view.HistoryFailed })
	for range 3 {
		lists, _, _ := old.calls()
		a.requestDiffNow(tab)
		until(t, p.drain, func() bool {
			now, _, _ := old.calls()
			return len(now) > len(lists) && !tab.busy
		})
	}
	if n := len(old.logCalls()); n != 1 {
		t.Fatalf("a helper without git.log was asked %d times", n)
	}
}

// An agent's diff.open of a commit shows that commit's changes in the
// History of the repository's tab, and one of two commits compares them;
// neither chooses the tab, and a pinned tab keeps what it compares
// (invariant 4, §9.8).
func TestAgentDiffCommitDoesNotTakeOver(t *testing.T) {
	f := &diffServe{result: proto.GitChangesResult{Root: "/project", Branch: "main", Head: headPointer(0), Files: []proto.GitChange{change("a", false, 1)}}}
	var state atomic.Value
	state.Store("s1")
	logServe(f, chain(4), chain(4), &state)
	a, p, c := diffFixture(t, f)
	adapter := connectionFiles{a, c}
	owner := &proto.SessionInfo{Name: "one"}
	open := func(params proto.DiffOpenParams) error {
		done := make(chan error, 1)
		go func() {
			_, err := adapter.ShowDiff(t.Context(), params, proto.Origin{}, owner)
			done <- err
		}()
		var err error
		until(t, p.drain, func() bool {
			select {
			case err = <-done:
				return true
			default:
				return false
			}
		})
		return err
	}

	if err := open(proto.DiffOpenParams{Repo: "/project", Commit: chainHash(2)}); err != nil {
		t.Fatal(err)
	}
	tab := diffFor(a, "one")
	d := tab.diff
	if d.Compare == nil || d.Compare.Head != chainHash(2) || d.Compare.Base != "" || d.Mode != view.DiffHistory || d.Base != "HEAD" {
		t.Fatalf("commit: %+v, mode %v, base %q", d.Compare, d.Mode, d.Base)
	}
	if pane := a.rightPane("one"); len(pane.Tabs) != 1 || pane.Chosen != -1 {
		t.Fatalf("the agent chose the tab: %d tabs, chosen %d", len(pane.Tabs), pane.Chosen)
	}
	lists, _, _ := f.calls()
	if last := lists[len(lists)-1]; last.Head != chainHash(2) || last.Base != "" {
		t.Fatalf("listing asked %+v", last)
	}
	until(t, p.drain, func() bool { return d.Compare.Commit != nil && d.Compare.Message != "" })

	if err := open(proto.DiffOpenParams{Repo: "/project", Base: "main", Head: chainHash(1)}); err != nil {
		t.Fatal(err)
	}
	if d.Compare == nil || d.Compare.Base != "main" || d.Compare.Head != chainHash(1) || d.Compare.Commit != nil || d.Mode != view.DiffChanges {
		t.Fatalf("two commits: %+v, mode %v", d.Compare, d.Mode)
	}

	a.rightPane("one").Tabs[0].Pinned = true
	if err := open(proto.DiffOpenParams{Repo: "/project", Commit: chainHash(3)}); err == nil || d.Compare.Head != chainHash(1) {
		t.Fatalf("a pinned tab compared something else: %v, %+v", err, d.Compare)
	}
	if err := open(proto.DiffOpenParams{Repo: "/project"}); err == nil || d.Compare == nil {
		t.Fatalf("a pinned tab left its comparison: %v", err)
	}
	if err := open(proto.DiffOpenParams{Repo: "/project", Base: "main", Head: chainHash(1)}); err != nil {
		t.Fatalf("a pinned tab refused what it compares already: %v", err)
	}

	// What the working tree is compared with is the user's, and a commit
	// shown by an agent leaves all of it: the fork point too (found on
	// Windows: "since it forked from main" came back as "against main").
	a.rightPane("one").Tabs[0].Pinned = false
	d.Base, d.Fork = "main", true
	if err := open(proto.DiffOpenParams{Repo: "/project", Commit: chainHash(3)}); err != nil {
		t.Fatal(err)
	}
	if d.Compare == nil || d.Compare.Head != chainHash(3) || d.Base != "main" || !d.Fork {
		t.Fatalf("after a commit: %+v, base %q, fork %v", d.Compare, d.Base, d.Fork)
	}
	a.rightPane("one").Tabs[0].Pinned = true
	if err := open(proto.DiffOpenParams{Repo: "/project", Commit: chainHash(3)}); err != nil || !d.Fork {
		t.Fatalf("a pinned tab refused the commit it shows: %v, fork %v", err, d.Fork)
	}
	// A base of the agent's own still ends the fork point.
	a.rightPane("one").Tabs[0].Pinned = false
	if err := open(proto.DiffOpenParams{Repo: "/project", Base: "main"}); err != nil || d.Fork || d.Compare != nil {
		t.Fatalf("a base asked as it is: %v, fork %v, compare %+v", err, d.Fork, d.Compare)
	}
}

// The base's popover reads the repository's branches as it opens, and the
// fork point from a branch is asked of the server as the base's merge base
// (§9.8, protocol §6.8). An agent's diff.open asks for a base as it is: it
// ends the fork point, and a pinned tab refuses it.
func TestDiffForkPointAndBranches(t *testing.T) {
	f := &diffServe{result: proto.GitChangesResult{Root: "/project", Branch: "topic", Files: []proto.GitChange{change("a", false, 1)}},
		versions: map[string]proto.GitFileVersionsResult{"a": {Old: textPointer("old"), New: textPointer("new")}},
		refs: &proto.GitRefsResult{Default: "main",
			Branches: []proto.GitBranch{{Name: "topic", Head: true, Time: "2026-11-01T00:00:00Z"}, {Name: "main", Time: "2026-10-01T00:00:00Z"}},
			Remotes:  []proto.GitBranch{{Name: "origin/main", Time: "bad"}}}}
	a, p, c := diffFixture(t, f)
	browseTimers(a)
	a.openDiff("one", "/project", "/project/a")
	tab := awaitDiff(t, a, p, "one")
	d := tab.diff

	a.do(view.Action{Kind: view.DoDiffRefs, Tab: tab.id})
	a.do(view.Action{Kind: view.DoDiffRefs, Tab: tab.id})
	until(t, p.drain, func() bool { return d.Refs.Default != "" })
	if d.Refs.Default != "main" || len(d.Refs.Branches) != 3 || d.Refs.Branches[1] != (view.DiffBranch{Name: "main", Time: time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)}) ||
		!d.Refs.Branches[2].Remote || !d.Refs.Branches[2].Time.IsZero() {
		t.Fatalf("refs %+v", d.Refs)
	}

	asked := func(base string, mergeBase bool) {
		t.Helper()
		until(t, p.drain, func() bool {
			lists, reads, _ := f.calls()
			if len(lists) == 0 || len(reads) == 0 || tab.busy || tab.reading {
				return false
			}
			l, r := lists[len(lists)-1], reads[len(reads)-1]
			return l.Base == base && l.MergeBase == mergeBase && r.Base == base && r.MergeBase == mergeBase
		})
	}
	a.do(view.Action{Kind: view.DoDiffFork, Tab: tab.id, Name: "main"})
	if d.Base != "main" || !d.Fork {
		t.Fatalf("fork: base %q, fork %v", d.Base, d.Fork)
	}
	asked("main", true)
	// The branch as it is now is another base than where it forked.
	a.do(view.Action{Kind: view.DoDiffBase, Tab: tab.id, Name: "main"})
	if d.Base != "main" || d.Fork {
		t.Fatalf("base: base %q, fork %v", d.Base, d.Fork)
	}
	asked("main", false)
	a.do(view.Action{Kind: view.DoDiffFork, Tab: tab.id, Name: "-p"})
	if d.Base != "main" || d.Fork {
		t.Fatalf("an option was taken for a branch: base %q, fork %v", d.Base, d.Fork)
	}

	a.do(view.Action{Kind: view.DoDiffFork, Tab: tab.id, Name: "main"})
	asked("main", true)
	adapter := connectionFiles{a, c}
	owner := &proto.SessionInfo{Name: "one"}
	open := func() error {
		done := make(chan error, 1)
		go func() {
			_, err := adapter.ShowDiff(t.Context(), proto.DiffOpenParams{Repo: "/project", Base: "main"}, proto.Origin{}, owner)
			done <- err
		}()
		var err error
		until(t, p.drain, func() bool {
			select {
			case err = <-done:
				return true
			default:
				return false
			}
		})
		return err
	}
	a.rightPane("one").Tabs[0].Pinned = true
	if err := open(); err == nil || !d.Fork {
		t.Fatalf("a pinned tab left its fork point: %v, fork %v", err, d.Fork)
	}
	a.rightPane("one").Tabs[0].Pinned = false
	if err := open(); err != nil || d.Fork || d.Base != "main" {
		t.Fatalf("the agent's base: %v, base %q, fork %v", err, d.Base, d.Fork)
	}
	lists, _, _ := f.calls()
	if last := lists[len(lists)-1]; last.Base != "main" || last.MergeBase {
		t.Fatalf("the agent's listing asked %+v", last)
	}
}

// A commit's whole message goes on the clipboard, read anew and made safe as
// Chat's text is to copy; the toast counts it, and says so when the read
// fails. A hash that is not one asks nothing (§9.8).
func TestHistoryCopiesMessage(t *testing.T) {
	f := &diffServe{result: proto.GitChangesResult{Root: "/project", Branch: "main", Head: headPointer(0), Files: []proto.GitChange{change("a", false, 1)}}}
	f.log = func(p proto.GitLogParams) (proto.GitLogResult, error) {
		switch {
		case !p.Body:
			return proto.GitLogResult{Commits: chain(3), State: "s1"}, nil
		case p.Rev == chainHash(2):
			body := "Why:\n\x1b[31mred\x1b[0m and \u202ehidden\n"
			return proto.GitLogResult{Commits: []proto.GitCommit{{Hash: p.Rev, Subject: "fix: the thing", Body: &body}}}, nil
		case p.Rev == chainHash(1):
			// Not the commit asked for.
			return proto.GitLogResult{Commits: []proto.GitCommit{{Hash: chainHash(0), Subject: "other"}}}, nil
		}
		return proto.GitLogResult{}, proto.Errorf(proto.CodeNotFound, "no such commit")
	}
	a, p, _ := diffFixture(t, f)
	browseTimers(a)
	a.openDiff("one", "/project", "")
	tab := awaitDiff(t, a, p, "one")
	clipboard := func() []string {
		p.mu.Lock()
		defer p.mu.Unlock()
		return slices.Clone(p.clipboard)
	}
	notice := func(text view.NoticeText) *view.Notice {
		for i := range a.m.Notices {
			if a.m.Notices[i].Text == text {
				return &a.m.Notices[i]
			}
		}
		return nil
	}

	a.do(view.Action{Kind: view.DoHistoryCopy, Tab: tab.id, Name: chainHash(2)})
	want := "fix: the thing\n\nWhy:\nred and hidden"
	until(t, p.drain, func() bool { return len(clipboard()) == 1 && notice(view.NoticeClipboard) != nil })
	if got := clipboard()[0]; got != want {
		t.Fatalf("copied %q, want %q", got, want)
	}
	if n := notice(view.NoticeClipboard); n == nil || n.Count != utf8.RuneCountInString(want) || n.Arg != "" {
		t.Fatalf("toast %+v", n)
	}
	if calls := f.logCalls(); calls[len(calls)-1] != (proto.GitLogParams{Repo: "/project", Rev: chainHash(2), Limit: 1, Body: true}) {
		t.Fatalf("asked %+v", calls[len(calls)-1])
	}

	for _, hash := range []string{chainHash(1), chainHash(9)} {
		a.m.Notices = nil
		a.do(view.Action{Kind: view.DoHistoryCopy, Tab: tab.id, Name: hash})
		until(t, p.drain, func() bool { return notice(view.NoticeCommitCopyFailed) != nil })
	}
	asked := len(f.logCalls())
	a.do(view.Action{Kind: view.DoHistoryCopy, Tab: tab.id, Name: "HEAD"})
	a.do(view.Action{Kind: view.DoHistoryCopy, Tab: tab.id, Name: "-p"})
	time.Sleep(50 * time.Millisecond)
	p.drain()
	if len(f.logCalls()) != asked || len(clipboard()) != 1 {
		t.Fatalf("asked for a hash that is not one: %+v, clipboard %q", f.logCalls()[asked:], clipboard())
	}
}

func TestCommitMessage(t *testing.T) {
	body := "\n\n"
	for _, tc := range []struct {
		name string
		c    proto.GitCommit
		want string
	}{
		{"subject", proto.GitCommit{Subject: "fix"}, "fix"},
		{"blank-body", proto.GitCommit{Subject: "fix", Body: &body}, "fix"},
		{"bidi", proto.GitCommit{Subject: "a\u202eb"}, "ab"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := commitMessage(tc.c); got != tc.want {
				t.Fatalf("commitMessage = %q, want %q", got, tc.want)
			}
		})
	}
}
