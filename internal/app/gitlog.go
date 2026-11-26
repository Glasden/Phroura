package app

import (
	"context"
	"strings"
	"time"
	"unicode/utf8"

	"phroura/internal/chanb"
	"phroura/internal/gitgraph"
	"phroura/internal/proto"
	"phroura/internal/textsafe"
	"phroura/internal/ui/view"
)

// commitsPage is how many commits History reads at a time.
const commitsPage = 100

// commitsState is what a diff tab keeps of its History besides the model:
// the lanes between the pages, and the walk the pages are of.
type commitsState struct {
	layout gitgraph.Layout
	// state is the first page's fingerprint of where the walk started
	// (protocol §6.8), top its first commit: a first page with both is the
	// list the tab has.
	state, top string
	// generation counts what makes a page being read stale: another scope,
	// a list read anew, the tab's release.
	generation uint64
	busy       bool
	// again asks for the first page once more when the read under way
	// ends: the refs moved meanwhile. more asks for the next page then:
	// the list's end showed while the first page was read anew, and the
	// view asks once for a list.
	again, more bool
	// head is the commit the working tree was on when the list was last
	// checked.
	head string
}

// commitsAction is what the user does in a tab's History (§9.8).
func (a *App) commitsAction(tab *diffTab, act view.Action) {
	d := tab.diff
	switch act.Kind {
	case view.DoDiffMode:
		if d.Compare != nil {
			// The other view, not the commit's changes under another name.
			a.compareDiff(tab, nil)
		}
		if d.Mode == view.DiffHistory && d.History.State == view.HistoryUnread {
			a.readCommits(tab, true)
		}
	case view.DoHistoryScope:
		// Another list: the one shown is of the other scope.
		tab.commits.generation++
		tab.commits.busy, tab.commits.again, tab.commits.more = false, false, false
		d.History.Commits, d.History.Rows, d.History.Lanes, d.History.More, d.History.Paging = nil, nil, 0, false, false
		d.History.State = view.HistoryUnread
		d.History.Walk++
		a.readCommits(tab, true)
	case view.DoHistoryRetry:
		a.readCommits(tab, true)
	case view.DoHistoryMore:
		if d.History.State == view.HistoryReady && d.History.More {
			a.readCommits(tab, false)
		}
	case view.DoHistoryOpen:
		for i := range d.History.Commits {
			if c := d.History.Commits[i]; c.Hash == act.Name && proto.ValidGitRevision(c.Hash) {
				a.compareDiff(tab, &view.DiffCompare{Head: c.Hash, Commit: &c})
				a.readCommitMessage(tab)
				return
			}
		}
	case view.DoCompareClose:
		a.compareDiff(tab, nil)
	}
}

// compareDiff has tab list two commits' changes, or with nil the working
// tree's again. It is another question, not a refresh: the files and the
// body shown answer the old one.
func (a *App) compareDiff(tab *diffTab, compare *view.DiffCompare) {
	d := tab.diff
	d.Compare = compare
	d.Files, d.Chosen, d.Body, d.Truncated = nil, -1, view.DiffBody{}, false
	tab.bodyPath = ""
	tab.readGeneration++
	tab.reading = false
	tab.next = time.Time{}
	tab.stopTimer()
	a.requestDiff(tab)
}

// readCommitMessage reads the rest of the message of the commit tab
// compares, which the list of commits does not carry.
func (a *App) readCommitMessage(tab *diffTab) {
	compare := tab.diff.Compare
	c := a.current
	if compare == nil || tab.diff.Repo == "" || c == nil || !a.live(c) || c.serveClient() == nil {
		return
	}
	serve, repo := c.serveClient(), tab.diff.Repo
	a.worker(func() {
		ctx, cancel := context.WithTimeout(c.ctx, chanb.CallTimeout)
		defer cancel()
		r, err := serve.GitLog(ctx, proto.GitLogParams{Repo: repo, Rev: compare.Head, Limit: 1, Body: true})
		a.o.Platform.Post(func() {
			if a.rightTabs[tab.id] != tab || tab.diff.Compare != compare || !a.live(c) || err != nil || len(r.Commits) != 1 {
				return
			}
			commit := commitOf(r.Commits[0], nil)
			if compare.Commit == nil {
				compare.Commit = &commit
			}
			if r.Commits[0].Body != nil {
				compare.Message = *r.Commits[0].Body
			}
		})
	})
}

// copyCommitMessage puts the whole message of the commit hash of tab's
// repository on the clipboard (§9.8): read anew, as the list carries only
// subjects, and made safe as Chat's text is to copy (textsafe.Reading). The
// toast says how long it was, never the text; it says too when the read
// failed, as nothing else would.
func (a *App) copyCommitMessage(tab *diffTab, hash string) {
	c := a.current
	if !proto.ValidGitCommitHash(hash) || tab.diff.Repo == "" || c == nil || !a.live(c) || c.serveClient() == nil {
		return
	}
	serve, repo := c.serveClient(), tab.diff.Repo
	a.worker(func() {
		ctx, cancel := context.WithTimeout(c.ctx, chanb.CallTimeout)
		defer cancel()
		r, err := serve.GitLog(ctx, proto.GitLogParams{Repo: repo, Rev: hash, Limit: 1, Body: true})
		text := ""
		if err == nil && len(r.Commits) == 1 && r.Commits[0].Hash == hash {
			text = commitMessage(r.Commits[0])
		}
		if text != "" {
			// Off the UI thread: another program may hold the clipboard a while.
			err = a.o.Platform.WriteClipboard(text)
		}
		a.o.Platform.Post(func() {
			if a.shutdown {
				return
			}
			if err != nil || text == "" {
				// Never the error's text: the message may be in it.
				a.logf("git: copying a commit's message failed (%T)", err)
				a.notify(view.NoticeError, view.NoticeCommitCopyFailed)
				return
			}
			a.copied("", utf8.RuneCountInString(text))
		})
	})
}

// commitMessage is c's whole message as it is copied: its subject, then its
// body after a blank line, as git writes them.
func commitMessage(c proto.GitCommit) string {
	msg := c.Subject
	if c.Body != nil && strings.TrimSpace(*c.Body) != "" {
		msg += "\n\n" + *c.Body
	}
	return strings.TrimSpace(textsafe.Reading(msg))
}

// commitOf is a commit as the model has it. worktrees are the branches
// other worktrees have checked out.
func commitOf(c proto.GitCommit, worktrees map[string]bool) view.Commit {
	out := view.Commit{Hash: c.Hash, Subject: c.Subject, Author: c.Author, Merge: len(c.Parents) > 1, Local: c.Local, RefsMore: c.RefsTruncated}
	out.Time, _ = time.Parse(time.RFC3339, c.Time)
	for _, r := range c.Refs {
		ref := view.CommitRef{Name: r.Name, Head: r.Head}
		switch r.Kind {
		case proto.GitRefBranch:
			ref.Kind, ref.Worktree = view.RefBranch, !r.Head && worktrees[r.Name]
		case proto.GitRefRemote:
			ref.Kind = view.RefRemote
		case proto.GitRefTag:
			ref.Kind = view.RefTag
		default:
			continue
		}
		out.Refs = append(out.Refs, ref)
	}
	return out
}

// readCommits reads a page of tab's commits: the first, which replaces the
// list when it is of another walk, or the next after those listed.
func (a *App) readCommits(tab *diffTab, first bool) {
	d, h := tab.diff, &tab.commits
	if h.busy {
		if first {
			h.again = true
		} else if !d.History.Paging {
			h.more = true
		}
		return
	}
	c := a.current
	if d.Repo == "" || c == nil || !a.live(c) || c.serveClient() == nil {
		// Asked again when the changes are listed (commitsListed).
		if d.History.State == view.HistoryUnread {
			d.History.State = view.HistoryLoading
		}
		return
	}
	serve := c.serveClient()
	p := proto.GitLogParams{Repo: d.Repo, All: d.History.All, Limit: commitsPage}
	if first {
		if len(d.History.Commits) == 0 {
			d.History.State = view.HistoryLoading
		}
	} else {
		p.Skip = len(d.History.Commits)
		if p.Skip > proto.MaxGitLogSkip {
			d.History.More = false
			return
		}
		d.History.Paging = true
	}
	h.busy = true
	generation := h.generation
	worktrees := map[string]bool{}
	for _, w := range d.Worktrees {
		if w.Branch != "" {
			worktrees[w.Branch] = true
		}
	}
	a.worker(func() {
		ctx, cancel := context.WithTimeout(c.ctx, chanb.CallTimeout)
		defer cancel()
		r, err := serve.GitLog(ctx, p)
		a.o.Platform.Post(func() {
			if a.rightTabs[tab.id] != tab || h.generation != generation || !a.live(c) {
				return
			}
			h.busy = false
			d.History.Paging = false
			again := h.again
			h.again = false
			switch {
			case err != nil:
				if len(d.History.Commits) == 0 {
					d.History.State = view.HistoryFailed
				}
				h.more = false
				a.logf("history listing failed (%s)", codeReason(err))
				return
			case !first && r.State != h.state:
				// The refs moved under the pages: they are of another walk.
				again = true
			case first:
				top := ""
				if len(r.Commits) > 0 {
					top = r.Commits[0].Hash
				}
				if d.History.State != view.HistoryReady || r.State != h.state || top != h.top {
					h.state, h.top, h.layout = r.State, top, gitgraph.Layout{}
					d.History.Commits, d.History.Rows, d.History.Lanes = nil, nil, 0
					d.History.Walk++
					a.appendCommits(tab, r, worktrees)
				}
				d.History.State = view.HistoryReady
			default:
				a.appendCommits(tab, r, worktrees)
			}
			switch {
			case again:
				// more waits for this one's end.
				a.readCommits(tab, true)
			case h.more:
				h.more = false
				if d.History.More {
					a.readCommits(tab, false)
				}
			}
		})
	})
}

// appendCommits adds a page's commits and their rows of the graph.
func (a *App) appendCommits(tab *diffTab, r proto.GitLogResult, worktrees map[string]bool) {
	d := tab.diff
	commits := make([]gitgraph.Commit, 0, len(r.Commits))
	for _, c := range r.Commits {
		d.History.Commits = append(d.History.Commits, commitOf(c, worktrees))
		commits = append(commits, gitgraph.Commit{Hash: c.Hash, Parents: c.Parents})
	}
	for _, row := range tab.commits.layout.Append(commits) {
		d.History.Rows = append(d.History.Rows, row)
		d.History.Lanes = max(d.History.Lanes, row.Width())
	}
	d.History.More = r.More
}

// invalidateRefs discards the cached list and any read started before a job
// ended or the tab was released. The next popover opening reads again.
func (tab *diffTab) invalidateRefs() {
	tab.refsGeneration++
	tab.refsBusy = false
	tab.diff.Refs = view.DiffRefs{}
}

// readRefs reads the branches when their popover opens (§9.8). If the read
// fails, the tab keeps any list it still has.
func (a *App) readRefs(tab *diffTab) {
	c := a.current
	if tab.diff.Repo == "" || tab.refsBusy || c == nil || !a.live(c) || c.serveClient() == nil {
		return
	}
	serve, repo, generation := c.serveClient(), tab.diff.Repo, tab.refsGeneration
	tab.refsBusy = true
	a.worker(func() {
		ctx, cancel := context.WithTimeout(c.ctx, chanb.CallTimeout)
		defer cancel()
		r, err := serve.GitRefs(ctx, proto.GitRefsParams{Repo: repo})
		a.o.Platform.Post(func() {
			if a.rightTabs[tab.id] != tab || tab.refsGeneration != generation {
				return
			}
			tab.refsBusy = false
			if err != nil {
				a.logf("branch listing failed (%s)", codeReason(err))
				return
			}
			if tab.diff.Repo != repo || !a.live(c) {
				return
			}
			refs := view.DiffRefs{Default: r.Default}
			for i, list := range [][]proto.GitBranch{r.Branches, r.Remotes} {
				for _, b := range list {
					branch := view.DiffBranch{Name: b.Name, Hash: b.Hash, Remote: i == 1}
					if !branch.Remote {
						branch.Worktree, branch.Upstream = b.Worktree, b.Upstream
					}
					branch.Time, _ = time.Parse(time.RFC3339, b.Time)
					refs.Branches = append(refs.Branches, branch)
				}
			}
			for _, name := range r.RemoteNames {
				if proto.ValidGitBranch(name) {
					refs.Remotes = append(refs.Remotes, name)
				}
			}
			tab.diff.Refs = refs
		})
	})
}

// commitsShow says tab's list of commits shows (§9.8): in History, and
// under a clean working tree, in place of the changes it has none of.
func commitsShow(d *view.Diff) bool {
	return d.Mode == view.DiffHistory || d.Compare == nil && d.Filter == "" && len(d.Files) == 0
}

// commitsListed is told that tab's changes were listed anew and its files
// are those listed, with all set when the git directory changed: the list
// of commits reads its first page again when it shows and the refs may
// have moved, and for the first time when it waited for the repository's
// root or the working tree is clean for the first time.
func (a *App) commitsListed(tab *diffTab, head *string, all bool) {
	h := &tab.commits
	now := ""
	if head != nil {
		now = *head
	}
	moved := all || now != h.head
	h.head = now
	if !commitsShow(tab.diff) {
		if moved && tab.diff.History.State == view.HistoryReady {
			// Read anew when it shows again.
			tab.diff.History.State = view.HistoryUnread
		}
		return
	}
	switch tab.diff.History.State {
	case view.HistoryUnread, view.HistoryLoading:
		a.readCommits(tab, true)
	case view.HistoryReady:
		if moved {
			a.readCommits(tab, true)
		}
	}
}
