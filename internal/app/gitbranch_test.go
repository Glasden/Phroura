package app

import (
	"reflect"
	"slices"
	"testing"
	"time"

	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

func TestGitBranchActions(t *testing.T) {
	f := &diffServe{}
	a, p, c, tab := gitWriteFixture(t, f)
	d := tab.diff
	d.Mode = view.DiffHistory
	a.do(view.Action{Kind: view.DoDiffBase, Tab: tab.id, Name: "main"})
	awaitDiff(t, a, p, "one")
	if d.Split || d.Write || !d.Runs {
		t.Fatalf("history with alternate base: split=%v write=%v runs=%v", d.Split, d.Write, d.Runs)
	}
	a.compareDiff(tab, &view.DiffCompare{Head: "abcdef1"})
	awaitDiff(t, a, p, "one")
	if d.Compare == nil || !d.Runs {
		t.Fatalf("commit comparison: compare=%+v runs=%v", d.Compare, d.Runs)
	}
	d.AgentHere = true // the view already confirmed switch and pull
	for _, tc := range []struct {
		act  view.Action
		want proto.GitRunParams
	}{
		{view.Action{Kind: view.DoGitSwitch, Name: "topic"}, proto.GitRunParams{Op: proto.GitRunSwitch, Branch: "topic"}},
		{view.Action{Kind: view.DoGitBranchCreate, Name: "topic", Base: "origin/topic", Track: true, On: true}, proto.GitRunParams{Op: proto.GitRunBranchCreate, Branch: "topic", Base: "origin/topic", Track: true, Switch: true}},
		{view.Action{Kind: view.DoGitBranchDelete, Name: "topic", Head: "abcdef1", Force: true}, proto.GitRunParams{Op: proto.GitRunBranchDelete, Branch: "topic", Head: "abcdef1", Force: true}},
		{view.Action{Kind: view.DoGitFetch}, proto.GitRunParams{Op: proto.GitRunFetch}},
		{view.Action{Kind: view.DoGitPull}, proto.GitRunParams{Op: proto.GitRunPull}},
		{view.Action{Kind: view.DoGitPush}, proto.GitRunParams{Op: proto.GitRunPush}},
		{view.Action{Kind: view.DoGitPush, Name: "team/origin"}, proto.GitRunParams{Op: proto.GitRunPush, Remote: "team/origin"}},
	} {
		before, _ := f.gitCalls()
		tc.act.Tab, tc.act.Dir, tc.want.Repo = tab.id, d.Repo, d.Repo
		a.gitAction(tc.act)
		until(t, p.drain, func() bool { return tab.write.job != "" })
		runs, _ := f.gitCalls()
		if len(runs) != len(before)+1 || !reflect.DeepEqual(runs[len(before)], tc.want) {
			t.Fatalf("%s: calls %+v, want one new call %+v", tc.want.Op, runs, tc.want)
		}
		a.gitJobEnded(c, proto.GitJob{Job: tab.write.job, Repo: d.Repo, Op: tc.want.Op, State: proto.GitJobDone})
		awaitDiff(t, a, p, "one")
	}
}

func TestGitBranchActionGuards(t *testing.T) {
	f := &diffServe{}
	a, p, c, tab := gitWriteFixture(t, f)
	d := tab.diff
	act := view.Action{Kind: view.DoGitFetch, Tab: tab.id, Dir: d.Repo}
	d.Runs = false
	a.gitAction(act)
	d.Runs = true
	a.gitAction(view.Action{Kind: view.DoGitFetch, Tab: tab.id, Dir: "/elsewhere"})
	d.Repo = ""
	a.gitAction(view.Action{Kind: view.DoGitFetch, Tab: tab.id})
	d.Repo = act.Dir
	a.gitAction(view.Action{Kind: view.DoGitSwitch, Tab: tab.id, Dir: d.Repo, Name: "-invalid"})
	if runs, _ := f.gitCalls(); len(runs) != 0 || d.Job != nil {
		t.Fatalf("wrote with a disabled, stale or invalid action: %+v, job %+v", runs, d.Job)
	}
	a.gitAction(act)
	a.gitAction(act) // while git.run has yet to register its job ID
	until(t, p.drain, func() bool { return tab.write.job != "" })
	a.gitAction(act)
	if runs, _ := f.gitCalls(); len(runs) != 1 {
		t.Fatalf("wrote while a job was running: %+v", runs)
	}
	a.diffsDisconnected(c)
	if d.Runs || d.Write {
		t.Fatal("writes offered while disconnected")
	}
}

func TestGitBranchDeleteUnmerged(t *testing.T) {
	f := &diffServe{}
	a, p, c, tab := gitWriteFixture(t, f)
	d := tab.diff
	d.Refs.Branches = []view.DiffBranch{{Name: "topic", Hash: "abcdef1"}}
	act := view.Action{Kind: view.DoGitBranchDelete, Tab: tab.id, Dir: d.Repo, Name: "topic", Head: "abcdef1"}
	a.gitAction(act)
	until(t, p.drain, func() bool { return tab.write.job != "" })
	d.Refs.Branches[0].Hash = "abcdef2"
	a.gitJobEnded(c, proto.GitJob{Job: tab.write.job, Repo: d.Repo, Op: proto.GitRunBranchDelete, State: proto.GitJobFailed, Reason: proto.GitJobUnmerged})
	if d.Job.State != view.GitJobFailed || d.Job.Branch != act.Name || d.Job.BranchHash != act.Head {
		t.Fatalf("retry lost its original target: %+v", d.Job)
	}
}

// finishGitBranchJob exercises the same completion path as the channel B
// event, with no live connection to launch the subsequent reads.
func finishGitBranchJob(j proto.GitJob, tmux bool) *view.GitJob {
	c := &connection{}
	j.Job, j.Repo = "gj_1", "/project"
	tab := &diffTab{
		rightTabState: rightTabState{id: "git"},
		diff:          &view.Diff{Repo: j.Repo, Job: &view.GitJob{Op: j.Op, State: view.GitJobRunning}},
		write:         gitWriteState{job: j.Job, jobConn: c, repo: j.Repo},
	}
	a := &App{rightTabs: map[string]rightTab{tab.id: tab}, gitJobs: map[string]*diffTab{j.Job: tab}, tmuxAvailable: tmux}
	a.gitJobEnded(c, j)
	return tab.diff.Job
}

func TestGitBranchJobResult(t *testing.T) {
	for _, tc := range []struct {
		name, hash     string
		wantName, want string
	}{
		{"topic/it's", "abcdef1", "topic/it's", "abcdef1"},
		{"-invalid", "abcdef1", "", ""},
		{"topic", "abc:file", "", ""},
		{"topic", "", "", ""},
	} {
		job := finishGitBranchJob(proto.GitJob{Op: proto.GitRunSwitch, State: proto.GitJobDone, Branch: &proto.GitJobBranch{Name: tc.name, Hash: tc.hash}}, true)
		if job.Branch != tc.wantName || job.BranchHash != tc.want {
			t.Errorf("branch result %q %q: got %q %q, want %q %q", tc.name, tc.hash, job.Branch, job.BranchHash, tc.wantName, tc.want)
		}
	}
	for _, tc := range []struct {
		remote, branch, ref string
		valid               bool
	}{
		{"team/origin", "topic", "refs/heads/topic", true},
		{"-invalid", "topic", "refs/heads/topic", false},
		{"origin", "bad branch", "refs/heads/topic", false},
		{"origin", "topic", "refs/tags/topic", false},
		{"origin", "topic", "refs/heads/", false},
		{"origin", "topic", "refs/heads/-topic", false},
	} {
		push := proto.GitJobPush{Remote: tc.remote, Branch: tc.branch, Ref: tc.ref, SetUpstream: true}
		job := finishGitBranchJob(proto.GitJob{Op: proto.GitRunPush, State: proto.GitJobFailed, Push: &push}, true)
		var want *view.GitPush
		if tc.valid {
			p := view.GitPush(push)
			want = &p
		}
		if !reflect.DeepEqual(job.Push, want) {
			t.Errorf("push result %+v: got %+v, want %+v", push, job.Push, want)
		}
	}
}

func TestGitSyncTerminalOffer(t *testing.T) {
	exit := 128
	push := &proto.GitJobPush{Remote: "origin", Branch: "topic", Ref: "refs/heads/topic"}
	for _, tc := range []struct {
		name, op, state, reason string
		exit                    *int
		push                    *proto.GitJobPush
		tmux, want              bool
	}{
		{"fetch without reason", proto.GitRunFetch, proto.GitJobFailed, "", &exit, nil, true, true},
		{"fetch auth", proto.GitRunFetch, proto.GitJobFailed, proto.GitJobAuth, &exit, nil, true, true},
		{"pull auth", proto.GitRunPull, proto.GitJobFailed, proto.GitJobAuth, &exit, nil, true, true},
		{"pull diverged", proto.GitRunPull, proto.GitJobFailed, proto.GitJobDiverged, &exit, nil, true, false},
		{"pull detached", proto.GitRunPull, proto.GitJobFailed, proto.GitJobDetached, nil, nil, true, false},
		{"pull upstream", proto.GitRunPull, proto.GitJobFailed, proto.GitJobUpstream, nil, nil, true, false},
		{"pull operation", proto.GitRunPull, proto.GitJobFailed, proto.GitJobOperation, nil, nil, true, false},
		{"fetch timeout", proto.GitRunFetch, proto.GitJobFailed, proto.GitJobTimeout, nil, nil, true, false},
		{"fetch without exit", proto.GitRunFetch, proto.GitJobFailed, "", nil, nil, true, false},
		{"fetch without tmux", proto.GitRunFetch, proto.GitJobFailed, proto.GitJobAuth, &exit, nil, false, false},
		{"fetch success", proto.GitRunFetch, proto.GitJobDone, "", new(int), nil, true, false},
		{"fetch canceled", proto.GitRunFetch, proto.GitJobCanceled, "", &exit, nil, true, false},
		{"push with target", proto.GitRunPush, proto.GitJobFailed, proto.GitJobAuth, &exit, push, true, true},
		{"push without target", proto.GitRunPush, proto.GitJobFailed, proto.GitJobAuth, &exit, nil, true, false},
		{"push with invalid target", proto.GitRunPush, proto.GitJobFailed, proto.GitJobAuth, &exit, &proto.GitJobPush{Remote: "-invalid", Branch: push.Branch, Ref: push.Ref}, true, false},
		{"push remote changed", proto.GitRunPush, proto.GitJobFailed, proto.GitJobChanged, nil, nil, true, false},
		{"branch deletion failed", proto.GitRunBranchDelete, proto.GitJobFailed, proto.GitJobUnmerged, &exit, nil, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			j := proto.GitJob{Op: tc.op, State: tc.state, Reason: tc.reason, Exit: tc.exit, Push: tc.push}
			if job := finishGitBranchJob(j, tc.tmux); job.Terminal != tc.want {
				t.Errorf("job %+v: Terminal=%v, want %v", job, job.Terminal, tc.want)
			}
		})
	}
}

func TestGitSyncTerminalInput(t *testing.T) {
	for _, tc := range []struct {
		op   string
		push *view.GitPush
		want string
	}{
		{proto.GitRunFetch, nil, "git fetch"},
		{proto.GitRunPull, nil, "git pull --no-rebase --ff-only"},
		{proto.GitRunPush, &view.GitPush{Remote: "origin", Branch: "topic", Ref: "refs/heads/shared"}, `git push -- 'origin' 'refs/heads/topic:refs/heads/shared'`},
		{proto.GitRunPush, &view.GitPush{Remote: "team/it's", Branch: "topic/$(word)", Ref: "refs/heads/it's", SetUpstream: true}, `git push -u -- 'team/it'\''s' 'refs/heads/topic/$(word):refs/heads/it'\''s'`},
		{proto.GitRunPush, nil, ""},
		{proto.GitRunPush, &view.GitPush{Remote: "origin", Branch: "topic\ninvalid", Ref: "refs/heads/topic"}, ""},
		{proto.GitRunPush, &view.GitPush{Remote: "origin", Branch: "topic", Ref: "refs/tags/topic"}, ""},
		{proto.GitRunBranchDelete, nil, ""},
	} {
		if got := gitSyncTerminalInput(tc.op, tc.push); got != tc.want || !proto.ValidInputLine(got) {
			t.Errorf("gitSyncTerminalInput(%q, %+v) = %q, want %q", tc.op, tc.push, got, tc.want)
		}
	}
}

func TestGitBranchRefs(t *testing.T) {
	f := &diffServe{refs: &proto.GitRefsResult{
		Default:     "main",
		Branches:    []proto.GitBranch{{Name: "it's-topic", Hash: "abcdef1", Worktree: "/project with space", Upstream: "team/origin/it's-topic", Time: "2026-11-01T00:00:00Z"}},
		Remotes:     []proto.GitBranch{{Name: "team/origin/main", Hash: "abcdef2", Worktree: "/ignored", Upstream: "ignored"}},
		RemoteNames: []string{"-invalid", "origin", "remote with space", "team/origin"},
	}}
	a, p, _, tab := gitWriteFixture(t, f)
	a.do(view.Action{Kind: view.DoDiffRefs, Tab: tab.id})
	until(t, p.drain, func() bool { return tab.diff.Refs.Default != "" })
	refs := tab.diff.Refs
	want := []view.DiffBranch{
		{Name: "it's-topic", Hash: "abcdef1", Worktree: "/project with space", Upstream: "team/origin/it's-topic", Time: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)},
		{Name: "team/origin/main", Hash: "abcdef2", Remote: true},
	}
	if refs.Default != "main" || !slices.Equal(refs.Branches, want) || !slices.Equal(refs.Remotes, []string{"origin", "team/origin"}) {
		t.Fatalf("refs %+v", refs)
	}
}

func TestGitBranchJobRefresh(t *testing.T) {
	for _, tc := range []struct {
		name, op, state string
		removeBase      bool
	}{
		{"failed fetch", proto.GitRunFetch, proto.GitJobFailed, false},
		{"deleted baseline", proto.GitRunBranchDelete, proto.GitJobDone, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := proto.GitChangesResult{Root: "/project", Branch: "topic", Head: textPointer("abcdef1"), Files: []proto.GitChange{change("a", false, 1)}}
			after := before
			after.Branch, after.Upstream, after.FetchedAt = "main", "origin/main", "2026-11-02T00:00:00Z"
			ahead, behind := 2, 1
			after.Ahead, after.Behind = &ahead, &behind
			f := &diffServe{result: before, refs: &proto.GitRefsResult{Default: "old"}}
			// diffServe calls changesFor under its lock, after recording the request.
			f.changesFor = func(string) (proto.GitChangesResult, error) {
				if tc.removeBase && f.result.FetchedAt != "" && f.changes[len(f.changes)-1].Base == "old" {
					return proto.GitChangesResult{}, proto.Errorf(proto.CodeNotFound, "revision is gone")
				}
				return f.result, nil
			}
			f.log = func(proto.GitLogParams) (proto.GitLogResult, error) {
				f.mu.Lock()
				defer f.mu.Unlock()
				return proto.GitLogResult{State: f.result.FetchedAt, Commits: []proto.GitCommit{{Hash: "abcdef1", Subject: f.result.FetchedAt}}}, nil
			}
			a, p, c, tab := gitWriteFixture(t, f)
			d := tab.diff
			d.Mode = view.DiffHistory
			a.do(view.Action{Kind: view.DoDiffBase, Tab: tab.id, Name: "old"})
			a.do(view.Action{Kind: view.DoDiffRefs, Tab: tab.id})
			until(t, p.drain, func() bool { return !tab.busy && d.History.State == view.HistoryReady && d.Refs.Default == "old" })
			act := view.Action{Kind: view.DoGitFetch, Tab: tab.id, Dir: d.Repo}
			if tc.removeBase {
				act.Kind, act.Name, act.Head = view.DoGitBranchDelete, "old", "abcdef2"
			}
			a.gitAction(act)
			until(t, p.drain, func() bool { return tab.write.job != "" })
			f.setResult(after, nil)
			f.setWorktrees(func(string) (proto.GitWorktreesResult, error) {
				return listing("/project", proto.GitWorktree{Path: "/project", Branch: after.Branch, Main: true}), nil
			})
			f.mu.Lock()
			f.refs = &proto.GitRefsResult{Default: "main"}
			f.mu.Unlock()
			a.gitJobEnded(c, proto.GitJob{Job: tab.write.job, Repo: d.Repo, Op: tc.op, State: tc.state})
			until(t, p.drain, func() bool {
				return !tab.busy && !tab.commits.busy && d.History.State == view.HistoryReady && len(d.History.Commits) > 0 && d.History.Commits[0].Subject == after.FetchedAt
			})
			if d.Base != "old" || d.Branch != after.Branch || d.Upstream != after.Upstream || d.Ahead != 2 || d.Behind != 1 || d.FetchedAt.Format(time.RFC3339) != after.FetchedAt {
				t.Fatalf("base %q, branch %q, sync %+v, fetched at %v", d.Base, d.Branch, d.GitSync, d.FetchedAt)
			}
			if len(d.Worktrees) != 1 || d.Worktrees[0].Path != "/project" || d.Worktrees[0].Branch != after.Branch || d.Refs.Default != "" {
				t.Fatalf("worktrees %+v, refs %+v", d.Worktrees, d.Refs)
			}
			a.do(view.Action{Kind: view.DoDiffRefs, Tab: tab.id})
			until(t, p.drain, func() bool { return d.Refs.Default == "main" })
		})
	}
}
