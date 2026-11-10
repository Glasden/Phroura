package app

import (
	"slices"
	"testing"

	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

// gitWriteFixture is a Git tab on /project whose server writes: a in the
// index, b in the working tree, n untracked.
func gitWriteFixture(t *testing.T, f *diffServe) (*App, *fakePlatform, *connection, *diffTab) {
	t.Helper()
	if f.result.Root == "" {
		head := "1111111111111111111111111111111111111111"
		f.result = proto.GitChangesResult{Root: "/project", Head: &head, Files: []proto.GitChange{
			change("a", true, 1), change("b", false, 2), {Path: "n", Status: "?"},
		}}
	}
	if f.gitVersion == "" {
		f.gitVersion = "2.43.0"
	}
	if f.versions == nil {
		f.versions = map[string]proto.GitFileVersionsResult{}
	}
	if f.gitRun == nil {
		f.gitRun = func(proto.GitRunParams) (proto.GitRunResult, error) { return proto.GitRunResult{Job: "gj_1"}, nil }
	}
	a, p, c := diffFixture(t, f)
	browseTimers(a)
	a.openDiff("one", "/project", "")
	tab := awaitDiff(t, a, p, "one")
	if !tab.diff.Split || !tab.diff.Write {
		t.Fatalf("split=%v write=%v", tab.diff.Split, tab.diff.Write)
	}
	return a, p, c, tab
}

func entry(d *view.Diff, p string, staged bool) view.DiffFile {
	for _, f := range d.Files {
		if f.Path == p && f.Staged == staged {
			return f
		}
	}
	return view.DiffFile{}
}

func doGit(a *App, tab *diffTab, kind view.ActionKind, files ...view.DiffFile) {
	a.do(view.Action{Kind: kind, Tab: tab.id, Changes: &files})
}

func TestGitWriteRunsAndEnds(t *testing.T) {
	f := &diffServe{jobs: make(chan proto.GitJob, 4)}
	a, p, _, tab := gitWriteFixture(t, f)
	d := tab.diff
	before, _, _ := f.calls()
	doGit(a, tab, view.DoGitStage, entry(d, "b", false))
	if d.Job == nil || d.Job.State != view.GitJobRunning || d.Job.Op != proto.GitRunStage {
		t.Fatalf("job %+v", d.Job)
	}
	until(t, p.drain, func() bool { return tab.write.job == "gj_1" })
	// One at a time in the tab: the second waits for the first.
	doGit(a, tab, view.DoGitDiscard, entry(d, "b", false))
	runs, _ := f.gitCalls()
	if len(runs) != 1 || runs[0].Op != proto.GitRunStage || runs[0].Repo != "/project" || !slices.Equal(runs[0].Paths, []string{"b"}) {
		t.Fatalf("runs %+v", runs)
	}
	exit := 0
	f.jobs <- proto.GitJob{Job: "gj_1", Repo: "/project", Op: proto.GitRunStage, State: proto.GitJobDone, Exit: &exit, Env: proto.GitEnvLogin}
	until(t, p.drain, func() bool { return d.Job.State == view.GitJobDone })
	if tab.write.job != "" || len(a.gitJobs) != 0 || d.Job.Terminal {
		t.Fatalf("after: job=%q jobs=%v %+v", tab.write.job, a.gitJobs, d.Job)
	}
	// What it changed lists now, not at the next refresh.
	until(t, p.drain, func() bool { after, _, _ := f.calls(); return len(after) > len(before) })
	a.do(view.Action{Kind: view.DoGitDismiss, Tab: tab.id})
	if d.Job != nil {
		t.Fatal("dismissed job stayed")
	}
}

func TestGitWriteParams(t *testing.T) {
	f := &diffServe{jobs: make(chan proto.GitJob, 8)}
	head := "1111111111111111111111111111111111111111"
	f.result = proto.GitChangesResult{Root: "/project", Head: &head, Files: []proto.GitChange{
		change("a", true, 1), {Path: "new", Status: "R", OldPath: textPointer("old"), Staged: true}, change("b", false, 2), {Path: "n", Status: "?"},
	}}
	a, p, _, tab := gitWriteFixture(t, f)
	d := tab.diff
	next := func(op string) proto.GitRunParams {
		t.Helper()
		until(t, p.drain, func() bool { return tab.write.job != "" })
		runs, _ := f.gitCalls()
		f.jobs <- proto.GitJob{Job: "gj_1", Op: op, State: proto.GitJobDone}
		until(t, p.drain, func() bool { return tab.write.job == "" && d.Job.State == view.GitJobDone })
		awaitDiff(t, a, p, "one")
		return runs[len(runs)-1]
	}
	// Unstaging a rename takes both its paths out of the index.
	doGit(a, tab, view.DoGitUnstage, entry(d, "new", true), entry(d, "a", true))
	if r := next(proto.GitRunUnstage); !slices.Equal(r.Paths, []string{"new", "old", "a"}) {
		t.Fatalf("unstage %+v", r)
	}
	// Discarding an untracked file deletes it, by its own list.
	doGit(a, tab, view.DoGitDiscard, entry(d, "b", false), entry(d, "n", false))
	if r := next(proto.GitRunDiscard); !slices.Equal(r.Paths, []string{"b"}) || !slices.Equal(r.Untracked, []string{"n"}) {
		t.Fatalf("discard %+v", r)
	}
	// Something staged: the commit commits the index, trailing space cut.
	d.Commit.Message = "Fix it\n\n"
	a.do(view.Action{Kind: view.DoGitCommit, Tab: tab.id})
	if r := next(proto.GitRunCommit); r.Message != "Fix it" || len(r.Paths) != 0 || r.Amend {
		t.Fatalf("commit %+v", r)
	}
	if d.Commit.Message != "" {
		t.Fatal("committed message stayed in the box")
	}
	// Nothing staged: all the listed files, as the button says.
	f.setResult(proto.GitChangesResult{Root: "/project", Head: &head, Files: []proto.GitChange{change("b", false, 2), {Path: "n", Status: "?"}}}, nil)
	a.do(view.Action{Kind: view.DoDiffRetry, Tab: tab.id})
	until(t, p.drain, func() bool { return len(d.Files) == 2 })
	d.Commit.Message = "All"
	a.do(view.Action{Kind: view.DoGitCommit, Tab: tab.id})
	if r := next(proto.GitRunCommit); !slices.Equal(r.Paths, []string{"b", "n"}) {
		t.Fatalf("commit all %+v", r)
	}
	if !tab.write.stageAll {
		t.Fatal("terminal would not stage again")
	}
}

func TestGitWriteFailureAndTerminal(t *testing.T) {
	f := &diffServe{jobs: make(chan proto.GitJob, 4)}
	a, p, _, tab := gitWriteFixture(t, f)
	a.tmuxAvailable = true
	d := tab.diff
	d.Commit.Message = "Signed"
	a.do(view.Action{Kind: view.DoGitCommit, Tab: tab.id})
	until(t, p.drain, func() bool { return tab.write.job != "" })
	exit := 128
	f.jobs <- proto.GitJob{Job: "gj_1", Op: proto.GitRunCommit, State: proto.GitJobFailed, Reason: proto.GitJobSign, Exit: &exit,
		Env: proto.GitEnvLogin, Output: "error: gpg failed to sign the data\n", OutputTruncated: true}
	until(t, p.drain, func() bool { return d.Job.State == view.GitJobFailed })
	j := d.Job
	if j.Reason != proto.GitJobSign || j.Exit != 128 || !j.Cut || j.Output == "" || !j.Terminal || j.ServeEnv {
		t.Fatalf("failed job %+v", j)
	}
	if d.Commit.Message != "Signed" {
		t.Fatal("failed commit lost its message")
	}
}

// A refused start says why; an event before git.run's answer still ends
// the job; a serve gone takes its jobs with it.
func TestGitWriteBusyEarlyAndLost(t *testing.T) {
	f := &diffServe{}
	busy := true
	f.gitRun = func(proto.GitRunParams) (proto.GitRunResult, error) {
		if busy {
			return proto.GitRunResult{}, proto.Errorf(proto.CodeBusy, "git repository is busy")
		}
		return proto.GitRunResult{Job: "gj_7"}, nil
	}
	a, p, c, tab := gitWriteFixture(t, f)
	d := tab.diff
	doGit(a, tab, view.DoGitStage, entry(d, "b", false))
	until(t, p.drain, func() bool { return d.Job.State != view.GitJobRunning })
	if d.Job.State != view.GitJobFailed || d.Job.Reason != gitBusyReason || tab.write.job != "" {
		t.Fatalf("busy %+v", d.Job)
	}
	busy = false
	a.gitJobEnded(c, proto.GitJob{Job: "gj_7", Op: proto.GitRunStage, State: proto.GitJobDone})
	doGit(a, tab, view.DoGitStage, entry(d, "b", false))
	until(t, p.drain, func() bool { return d.Job.State == view.GitJobDone })
	if len(a.gitEarly) != 0 || len(a.gitJobs) != 0 {
		t.Fatalf("early %v jobs %v", a.gitEarly, a.gitJobs)
	}
	awaitDiff(t, a, p, "one")
	f.gitRun = func(proto.GitRunParams) (proto.GitRunResult, error) { return proto.GitRunResult{Job: "gj_8"}, nil }
	doGit(a, tab, view.DoGitStage, entry(d, "b", false))
	until(t, p.drain, func() bool { return tab.write.job == "gj_8" })
	a.do(view.Action{Kind: view.DoGitCancel, Tab: tab.id})
	until(t, p.drain, func() bool { _, cancels := f.gitCalls(); return slices.Equal(cancels, []string{"gj_8"}) })
	a.gitJobsLost(c)
	if d.Job.State != view.GitJobLost || tab.write.job != "" || len(a.gitJobs) != 0 {
		t.Fatalf("lost %+v", d.Job)
	}
}

func TestGitWriteHunk(t *testing.T) {
	f := &diffServe{jobs: make(chan proto.GitJob, 4)}
	a, p, _, tab := gitWriteFixture(t, f)
	f.mu.Lock()
	f.versions["b"] = proto.GitFileVersionsResult{Old: textPointer("x\n"), New: textPointer("y\n"), OldID: "o1", NewID: "n1", Hunks: true}
	f.mu.Unlock()
	d := tab.diff
	d.Chosen = slices.IndexFunc(d.Files, func(f view.DiffFile) bool { return f.Path == "b" })
	a.do(view.Action{Kind: view.DoDiffChoose, Tab: tab.id})
	tab = awaitDiff(t, a, p, "one")
	if !d.Body.Hunks || tab.write.oldID != "o1" || tab.write.newID != "n1" {
		t.Fatalf("hunks=%v ids=%q %q", d.Body.Hunks, tab.write.oldID, tab.write.newID)
	}
	hunk := func(op string) {
		a.do(view.Action{Kind: view.DoGitHunk, Tab: tab.id, Path: "b", Hunk: &view.GitHunkRef{Op: op, OldStart: 0, OldEnd: 1, NewStart: 0, NewEnd: 1}})
	}
	// Unstaging is the staged group's: not this entry's.
	hunk(proto.GitRunUnstage)
	if runs, _ := f.gitCalls(); len(runs) != 0 || d.Job != nil {
		t.Fatalf("unstaged a working tree hunk: %+v", runs)
	}
	hunk(proto.GitRunStage)
	until(t, p.drain, func() bool { return tab.write.job != "" })
	runs, _ := f.gitCalls()
	r := runs[0]
	if r.Op != proto.GitRunStage || r.Path != "b" || r.Hunk == nil || *r.Hunk != (proto.GitHunk{OldEnd: 1, NewEnd: 1}) || r.Versions == nil || *r.Versions != (proto.GitVersions{Old: "o1", New: "n1"}) {
		t.Fatalf("hunk %+v", r)
	}
}

func TestGitWriteOffers(t *testing.T) {
	// Old git: the tab shows the groups and writes nothing.
	f := &diffServe{gitVersion: "2.20.1"}
	head := "1111111111111111111111111111111111111111"
	f.result = proto.GitChangesResult{Root: "/project", Head: &head, Files: []proto.GitChange{change("b", false, 2)}}
	a, p, _ := diffFixture(t, f)
	a.openDiff("one", "/project", "")
	tab := awaitDiff(t, a, p, "one")
	if !tab.diff.Split || tab.diff.Write {
		t.Fatalf("git 2.20: split=%v write=%v", tab.diff.Split, tab.diff.Write)
	}
	doGit(a, tab, view.DoGitStage, entry(tab.diff, "b", false))
	if runs, _ := f.gitCalls(); len(runs) != 0 || tab.diff.Job != nil {
		t.Fatal("wrote with old git")
	}
}

func TestGitWriteAmendAndAgent(t *testing.T) {
	body := "Details\n"
	f := &diffServe{log: func(p proto.GitLogParams) (proto.GitLogResult, error) {
		c := proto.GitCommit{Hash: "1111111111111111111111111111111111111111", Subject: "Last", Local: true}
		if p.Body {
			c.Body = &body
		}
		return proto.GitLogResult{Commits: []proto.GitCommit{c}}, nil
	}}
	a, p, _, tab := gitWriteFixture(t, f)
	d := tab.diff
	until(t, p.drain, func() bool { return d.Commit.Amendable })
	d.Commit.Amend = true
	a.do(view.Action{Kind: view.DoGitAmend, Tab: tab.id})
	until(t, p.drain, func() bool { return d.Commit.Message != "" })
	if d.Commit.Message != "Last\n\nDetails" {
		t.Fatalf("amend message %q", d.Commit.Message)
	}
	a.statuses = map[string]agentStatus{"one": {state: proto.StateRunning, cwd: "/project/src"}}
	a.gitAgentsChanged()
	if !d.AgentHere {
		t.Fatal("agent in the worktree not noticed")
	}
	a.statuses = map[string]agentStatus{"one": {state: proto.StateRunning, cwd: "/elsewhere"}}
	a.gitAgentsChanged()
	if d.AgentHere {
		t.Fatal("agent elsewhere counted")
	}
}
