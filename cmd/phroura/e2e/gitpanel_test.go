package e2e

import (
	"strings"
	"testing"

	"phroura/internal/drive"
)

// gitProject makes projDir a repository with an upstream, a commit not
// pushed, and featDir a worktree of it with a commit of its own. Each commit
// of main adds a file of its own, which tells them apart in the window.
func (s *server) gitProject() {
	s.t.Helper()
	s.must(`set -e; cd "$HOME/e2e"; git init -q --bare origin.git; git init -q -b main proj; cd proj; ` +
		`git config user.name e2e; git config user.email e2e@example.invalid; ` +
		`echo one > README.md; git add .; git commit -q -m first; ` +
		`echo two > two.txt; git add .; git commit -q -m second; ` +
		`git remote add origin ../origin.git; git push -q -u origin main; ` +
		`echo three > three.txt; git add .; git commit -q -m third; ` +
		`git worktree add -q -b feat ../proj-feat; cd ../proj-feat; echo feat > feat.txt; git add .; git commit -q -m 'feat work'`)
	s.must("tmux new-session -d -s " + projSession + " -c " + projDir)
}

// TestGitPanel runs the Git tab's first stage against a real repository
// (ADR-0031, DESIGN §9.8): the tab bar's branch and how it stands to its
// upstream, kept up with the agent's commits and pushes while automatic
// showing of changes is off; the ways to the tab, from the branch and from
// the folder; the tab's clean tree, history, commits and both scopes;
// the full-window history and its arrows; the agent's diff --commit leaving
// the keys in the terminal (AGENTS.md invariant 4); a merge under way.
func TestGitPanel(t *testing.T) {
	r := newRig(t)
	r.srv.gitProject()
	r.writeSettings(map[string]any{"version": 1, "preview": map[string]any{"autoChanges": false}})
	w := r.connect(projSession)
	const up = "origin/main"

	// The tab bar: the branch and the commit not pushed, the setting off.
	branch := drive.ByLabel(tx.BranchOpenGit("main")).Role("button")
	w.Shown("the branch in the tab bar", branch)
	says := func(desc, words string) {
		t.Helper()
		w.WaitFor(desc, func(tree *drive.Tree) bool {
			for _, n := range tree.Find(branch) {
				if strings.Contains(n.Description, words) {
					return true
				}
			}
			return false
		})
	}
	says("the commit not pushed, in the tab bar", tx.GitAhead(1, up))

	// What the agent commits and pushes shows as its turn ends.
	r.srv.inPane(projSession, "echo four > four.txt && git add four.txt && git commit -q -m fourth && "+helper+" status idle").expect(0)
	says("two commits not pushed", tx.GitAhead(2, up))
	r.srv.inPane(projSession, "git push -q && "+helper+" status running").expect(0)
	says("level with the upstream", tx.GitLevel(up))
	w.FocusOn("the terminal", isTerm(projSession))

	// The tab, named Git, from the branch; and again from the folder's
	// header once closed.
	folder := tabOf("proj")
	w.chosen("the project's folder", folder)
	w.Click(branch)
	tab := tabOf(tx.TabDiffTitle("proj"))
	w.chosen("the Git tab, from the branch", tab)
	w.closeTab(tab)
	w.chosen("the folder, the Git tab closed", folder)
	w.Click(drive.ByLabel(tx.BrowseOpenGit()).Role("button"))
	w.chosen("the Git tab, from the folder", tab)

	// A clean tree lists the recent commits.
	w.Shown("the clean tree", drive.ByLabel(tx.DiffClean()))
	w.Shown("the recent commits", drive.ByLabel("fourth").Role("button"))

	// History: the branch's commits, then every branch's; a commit opens in
	// the tab, and the way back leads to the list.
	w.Click(drive.ByLabel(tx.GitModeHistory()).Role("radio"))
	w.Shown("the first commit", drive.ByLabel("first").Role("button"))
	feat := drive.ByLabel("feat work").Role("button")
	w.Gone("the worktree's commit, in the branch's", feat)
	w.Click(drive.ByLabel(tx.HistoryScopeAll()).Role("radio"))
	w.Shown("the worktree's commit, in every branch's", feat)
	w.Click(drive.ByLabel("second").Role("button"))
	back := drive.ByLabel(tx.CompareBackHistory()).Role("button")
	w.Shown("the way back", back)
	w.Shown("the commit's file", drive.ByLabel("two.txt").Role("button"))
	w.Click(back)
	w.Shown("the list again", feat)
	w.Click(drive.ByLabel(tx.HistoryScopeBranch()).Role("radio"))
	w.Gone("the worktree's commit, the branch's again", feat)

	// Over the window: the focus on its close button, the arrows from commit
	// to commit, Esc closing it.
	w.Click(drive.ByLabel(tx.HistoryZoom()).Role("button"))
	closer := drive.ByLabel(tx.HistoryZoomClose()).Role("button")
	w.Shown("the full-window history", closer)
	w.FocusOn("its close button", func(n drive.Node) bool { return n.Label == tx.HistoryZoomClose() })
	w.Shown("nothing chosen", drive.ByLabel(tx.HistoryZoomPick()))
	w.Key("Down")
	w.Shown("the newest commit's file", drive.ByLabel("four.txt").Role("button"))
	w.Key("Down")
	w.Shown("the next commit's file", drive.ByLabel("three.txt").Role("button"))
	w.Gone("the newest commit's file, moved on", drive.ByLabel("four.txt").Role("button"))
	w.Key("Up")
	w.Shown("the newest commit's file again", drive.ByLabel("four.txt").Role("button"))
	w.Key("Escape")
	w.Gone("the full-window history, closed", closer)

	// The agent shows a commit: the tab follows, the keys stay put.
	w.Click(drive.ByKey(termKey(projSession)))
	w.FocusOn("the terminal", isTerm(projSession))
	r.srv.inPane(projSession, helper+" diff --commit HEAD~1").expect(0)
	w.Shown("the commit the agent showed", drive.ByLabel("three.txt").Role("button"))
	w.FocusOn("the terminal, the commit shown", isTerm(projSession))

	// A merge that stopped on a conflict: the header says so, and the file
	// shows among the changes.
	r.srv.must(`set -e; cd ` + featDir + `; echo theirs > README.md; git commit -q -am 'feat readme'; ` +
		`cd ` + projDir + `; echo ours > README.md; git commit -q -am 'main readme'; git merge -q feat >/dev/null 2>&1 || true`)
	w.Click(back)
	w.Click(drive.ByLabel(tx.GitModeChanges()).Role("radio"))
	w.Shown("the merge under way", drive.ByLabel(tx.GitOpMerge()))
	w.Shown("the file in conflict", drive.ByLabel("README.md").Role("button"))
}

// TestGitWrite runs the Git tab's second stage against a real repository
// (ADR-0031, DESIGN §9.8): a group staged from its heading, whose buttons
// show for the pointer; a commit a hook refuses, its line and its output;
// the commit made, its line; a discard that asks first, kept on Enter.
// Hunks are left to the view's tests and the helper's: their bar needs the
// pointer on a change in the code, which has no element of its own.
func TestGitWrite(t *testing.T) {
	r := newRig(t)
	r.srv.gitProject()
	r.srv.must(`set -e; cd ` + projDir + `; echo staged > s.txt; git add s.txt; echo more >> two.txt; echo new > n.txt`)
	r.writeSettings(map[string]any{"version": 1, "preview": map[string]any{"autoChanges": false}})
	w := r.connect(projSession)
	status := func() string {
		return strings.TrimSpace(r.srv.must(`cd ` + projDir + ` && git status --porcelain`))
	}

	w.Click(drive.ByLabel(tx.BranchOpenGit("main")).Role("button"))
	w.Shown("the staged group", drive.ByLabel(tx.GitGroupStaged()))
	commitOne := drive.ByLabel(tx.GitCommitStaged(1)).Role("button")
	w.Shown("the commit box, for the staged file", commitOne)

	// The working tree's group, staged from its heading.
	stageAll := drive.ByLabel(tx.GitStageAll()).Role("button")
	if err := w.C.Hover(stageAll); err != nil {
		t.Fatal(err)
	}
	w.Click(stageAll)
	commitThree := drive.ByLabel(tx.GitCommitStaged(3)).Role("button")
	w.Shown("all three staged", commitThree)
	r.srv.until("the index has all three", func() bool { return status() == "A  n.txt\nA  s.txt\nM  two.txt" })

	// A hook that refuses: the line says so, its output opens.
	r.srv.must(`cd ` + projDir + ` && printf '#!/bin/sh\necho "lint: 2 problems" >&2\nexit 1\n' > .git/hooks/pre-commit && chmod +x .git/hooks/pre-commit`)
	w.Click(drive.ByLabel(tx.GitCommitMessage()))
	if err := w.C.Type("e2e commit"); err != nil {
		t.Fatal(err)
	}
	w.Click(commitThree)
	w.Shown("the commit refused", drive.ByLabel(tx.GitJobCommitFailed()))
	w.Shown("how git exited", drive.ByLabel(tx.GitJobExit(1)))
	w.Click(drive.ByLabel(tx.GitJobOutput()).Role("button"))
	w.Shown("the hook's output", drive.ByLabelPrefix("lint: 2 problems"))
	if got := strings.TrimSpace(r.srv.must(`cd ` + projDir + ` && git log -1 --format=%s`)); got != "fourth" && got != "third" {
		t.Fatalf("a commit was made past the hook: %q", got)
	}

	// The hook gone, the same message commits: the line names the commit.
	r.srv.must(`rm ` + projDir + `/.git/hooks/pre-commit`)
	w.Click(commitThree)
	r.srv.until("the commit", func() bool {
		return strings.TrimSpace(r.srv.must(`cd `+projDir+` && git log -1 --format=%s`)) == "e2e commit"
	})
	hash := strings.TrimSpace(r.srv.must(`cd ` + projDir + ` && git rev-parse --short=7 HEAD`))
	w.Shown("the commit's line", drive.ByLabel(tx.GitJobCommitted(hash, 3)))
	w.Shown("the clean tree", drive.ByLabel(tx.DiffClean()))

	// A discard asks; Enter is Cancel's, the files stay.
	r.srv.must(`cd ` + projDir + ` && echo junk >> README.md && echo x > junk.txt`)
	w.Shown("the new changes", drive.ByLabel("junk.txt").Role("button"))
	discardAll := drive.ByLabel(tx.GitDiscardAll()).Role("button")
	question := drive.ByLabel(tx.GitDiscardTitle(2))
	ask := func() {
		t.Helper()
		if err := w.C.Hover(discardAll); err != nil {
			t.Fatal(err)
		}
		w.Click(discardAll)
		w.Shown("the question", question)
		w.Shown("the untracked file, deleted for good", drive.ByLabel(tx.GitDiscardUntracked(1)))
	}
	ask()
	w.Key("Enter")
	w.Gone("the question, Enter on Cancel", question)
	if got := status(); got != "M README.md\n?? junk.txt" {
		t.Fatalf("Enter discarded: %q", got)
	}
	ask()
	w.Click(drive.ByLabel(tx.GitDiscardAction()).Role("button"))
	r.srv.until("the changes discarded", func() bool { return status() == "" })
	w.Shown("the clean tree again", drive.ByLabel(tx.DiffClean()))
}
