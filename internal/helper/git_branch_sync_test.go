//go:build linux

package helper

import (
	"os"
	"path"
	"strings"
	"testing"

	"phroura/internal/proto"
)

func gitJobBranch(t *testing.T, job proto.GitJob, name, hash string) {
	t.Helper()
	gitJobDone(t, job)
	want := proto.GitJobBranch{Name: name, Hash: hash}
	if job.Branch == nil || *job.Branch != want || job.Exit == nil || *job.Exit != 0 || job.Env != proto.GitEnvServe {
		t.Fatalf("branch job = %+v, want branch %+v and successful exit", job, want)
	}
}

func gitJobPreflightFailure(t *testing.T, job proto.GitJob, reason string) {
	t.Helper()
	if job.State != proto.GitJobFailed || job.Reason != reason || job.Exit != nil || job.Env != "" || job.Output != "" || job.Branch != nil || job.Push != nil {
		t.Fatalf("job = %+v, want preflight failure %q", job, reason)
	}
}

func gitJobExitFailure(t *testing.T, job proto.GitJob, reason string) {
	t.Helper()
	if job.State != proto.GitJobFailed || job.Reason != reason || job.Exit == nil || *job.Exit == 0 || job.Env != proto.GitEnvServe || job.Output == "" || job.Branch != nil {
		t.Fatalf("job = %+v, want failure %q with Git exit and output", job, reason)
	}
}

func TestGitRunSwitch(t *testing.T) {
	e, repo, _ := gitWriteFixture(t)
	base := historyCommit(t, e, repo, "base\n", 1700000000)
	testGit(t, e, repo, "branch", "topic")
	testGit(t, e, repo, "remote", "add", "origin", "https://example.invalid/repo")
	testGit(t, e, repo, "update-ref", "refs/remotes/origin/remote-only", base)
	peer := newServePeer(t, e)
	peer.hello(t)
	switchTo := func(branch string) proto.GitJob {
		id := gitPeerRun(t, peer, proto.GitRunParams{Repo: repo, Op: proto.GitRunSwitch, Branch: branch})
		job := gitPeerJob(t, peer)
		if job.Job != id || job.Op != proto.GitRunSwitch {
			t.Fatalf("job = %+v, want switch event for %s", job, id)
		}
		return job
	}
	gitJobPreflightFailure(t, switchTo("remote-only"), proto.GitJobChanged)
	gitJobBranch(t, switchTo("topic"), "topic", base)
	if got := testGit(t, e, repo, "symbolic-ref", "HEAD"); got != "refs/heads/topic\n" {
		t.Fatalf("HEAD = %q", got)
	}
	writeTestFile(t, path.Join(repo, ".git", "MERGE_HEAD"), base+"\n")
	gitJobPreflightFailure(t, switchTo("main"), proto.GitJobOperation)
}

func TestGitRunBranchCreate(t *testing.T) {
	e, repo, s := gitWriteFixture(t)
	base := historyCommit(t, e, repo, "base\n", 1700000000)
	last := historyCommit(t, e, repo, "latest\n", 1700000001)
	testGit(t, e, repo, "remote", "add", "origin", "https://example.invalid/repo")
	testGit(t, e, repo, "update-ref", "refs/remotes/origin/feature/x", base)
	testGit(t, e, repo, "config", "branch.autoSetupMerge", "always")
	create := func(branch, base string, track, checkout bool) proto.GitJob {
		return runGitTestJob(t, s, repo, proto.GitRunParams{Op: proto.GitRunBranchCreate, Branch: branch, Base: base, Track: track, Switch: checkout})
	}

	gitJobBranch(t, create("default-base", "", false, false), "default-base", last)
	if got := testGit(t, e, repo, "symbolic-ref", "HEAD"); got != "refs/heads/main\n" {
		t.Fatalf("HEAD after plain create = %q", got)
	}
	gitJobBranch(t, create("checkout-base", "HEAD^", false, true), "checkout-base", base)
	if got := testGit(t, e, repo, "symbolic-ref", "HEAD"); got != "refs/heads/checkout-base\n" {
		t.Fatalf("HEAD after create and switch = %q", got)
	}
	gitJobBranch(t, create("untracked", "origin/feature/x", false, false), "untracked", base)
	if got := testGit(t, e, repo, "for-each-ref", "--format=%(upstream)", "refs/heads/untracked"); got != "\n" {
		t.Fatalf("unexpected upstream %q", got)
	}
	for _, p := range []struct {
		name     string
		checkout bool
	}{{"tracked", false}, {"tracked-checkout", true}} {
		gitJobBranch(t, create(p.name, "origin/feature/x", true, p.checkout), p.name, base)
		if got := testGit(t, e, repo, "for-each-ref", "--format=%(upstream)", "refs/heads/"+p.name); got != "refs/remotes/origin/feature/x\n" {
			t.Fatalf("upstream for %s = %q", p.name, got)
		}
	}
	if got := testGit(t, e, repo, "symbolic-ref", "HEAD"); got != "refs/heads/tracked-checkout\n" {
		t.Fatalf("HEAD after tracking create and switch = %q", got)
	}
	gitJobPreflightFailure(t, create("missing", "origin/missing", true, false), proto.GitJobChanged)
	gitJobPreflightFailure(t, create("bad-base", "nonexistent", false, false), proto.GitJobChanged)
	writeTestFile(t, path.Join(repo, ".git", "MERGE_HEAD"), base+"\n")
	gitJobPreflightFailure(t, create("blocked", "", false, true), proto.GitJobOperation)
	gitJobBranch(t, create("allowed", "", false, false), "allowed", base)
}

func TestGitRunBranchDelete(t *testing.T) {
	e, repo, s := gitWriteFixture(t)
	base := historyCommit(t, e, repo, "base\n", 1700000000)
	testGit(t, e, repo, "branch", "merged")
	testGit(t, e, repo, "switch", "-c", "topic")
	tip := historyCommit(t, e, repo, "topic\n", 1700000001)
	testGit(t, e, repo, "switch", "main")
	remove := func(branch, head string, force bool) proto.GitJob {
		return runGitTestJob(t, s, repo, proto.GitRunParams{Op: proto.GitRunBranchDelete, Branch: branch, Head: head, Force: force})
	}
	gitJobPreflightFailure(t, remove("topic", base[:7], true), proto.GitJobChanged)
	gitJobBranch(t, remove("merged", strings.ToUpper(base[:7]), false), "merged", base)
	gitJobPreflightFailure(t, remove("merged", "", false), proto.GitJobChanged)
	gitJobExitFailure(t, remove("topic", "", false), proto.GitJobUnmerged)

	linked := t.TempDir()
	testGit(t, e, repo, "worktree", "add", linked, "topic")
	gitJobExitFailure(t, remove("topic", "", false), "")
	testGit(t, e, repo, "worktree", "remove", linked)
	gitJobBranch(t, remove("topic", tip, true), "topic", tip)
	if got := testGit(t, e, repo, "for-each-ref", "refs/heads/topic"); got != "" {
		t.Fatalf("deleted ref is still present: %q", got)
	}

	testGit(t, e, repo, "remote", "add", "origin", "https://example.invalid/repo")
	testGit(t, e, repo, "update-ref", "refs/remotes/origin/topic", tip)
	testGit(t, e, repo, "branch", "--track", "topic", "origin/topic")
	gitJobBranch(t, remove("topic", "", false), "topic", tip)

	testGit(t, e, repo, "branch", "--track", "topic", "origin/topic")
	testGit(t, e, repo, "merge", "--ff-only", "topic")
	testGit(t, e, repo, "update-ref", "refs/remotes/origin/topic", base)
	gitJobExitFailure(t, remove("topic", "", false), proto.GitJobUnmerged)
	testGit(t, e, repo, "update-ref", "-d", "refs/remotes/origin/topic")
	gitJobBranch(t, remove("topic", "", false), "topic", tip)
}

func gitSyncFixture(t *testing.T) (e Env, repo, bare, peer, base string, s *serveState) {
	t.Helper()
	e, repo, s = gitWriteFixture(t)
	base = historyCommit(t, e, repo, "base\n", 1700000000)
	bare = t.TempDir()
	testGit(t, e, bare, "init", "--bare")
	testGit(t, e, bare, "symbolic-ref", "HEAD", "refs/heads/main")
	testGit(t, e, repo, "remote", "add", "origin", bare)
	testGit(t, e, repo, "push", "--set-upstream", "origin", "main")
	peer = t.TempDir()
	testGit(t, e, repo, "clone", "--", bare, peer)
	return
}

func TestGitRunFetchAndPull(t *testing.T) {
	e, repo, _, peer, base, s := gitSyncFixture(t)
	upstream := historyCommit(t, e, peer, "upstream\n", 1700000001)
	testGit(t, e, peer, "push", "origin", "main")
	gitJobDone(t, runGitTestJob(t, s, repo, proto.GitRunParams{Op: proto.GitRunFetch}))
	if got := testGit(t, e, repo, "rev-parse", "HEAD", "refs/remotes/origin/main"); got != base+"\n"+upstream+"\n" {
		t.Fatalf("HEAD and fetched ref = %q", got)
	}

	pull := func() proto.GitJob { return runGitTestJob(t, s, repo, proto.GitRunParams{Op: proto.GitRunPull}) }
	testGit(t, e, repo, "config", "pull.rebase", "true")
	testGit(t, e, repo, "config", "pull.ff", "false")
	gitJobDone(t, pull())
	if got := testGit(t, e, repo, "rev-parse", "HEAD"); got != upstream+"\n" {
		t.Fatalf("fast-forwarded HEAD = %q", got)
	}

	local := historyCommit(t, e, repo, "local\n", 1700000002)
	historyCommit(t, e, peer, "remote\n", 1700000003)
	testGit(t, e, peer, "push", "origin", "main")
	gitJobExitFailure(t, pull(), proto.GitJobDiverged)
	if got := testGit(t, e, repo, "rev-parse", "HEAD"); got != local+"\n" {
		t.Fatalf("HEAD after divergent pull = %q", got)
	}
	mergeHead := path.Join(repo, ".git", "MERGE_HEAD")
	writeTestFile(t, mergeHead, upstream+"\n")
	gitJobPreflightFailure(t, pull(), proto.GitJobOperation)
	if err := os.Remove(mergeHead); err != nil {
		t.Fatal(err)
	}

	testGit(t, e, repo, "branch", "--unset-upstream")
	gitJobPreflightFailure(t, pull(), proto.GitJobUpstream)
	testGit(t, e, repo, "branch", "local-upstream")
	testGit(t, e, repo, "branch", "--set-upstream-to=local-upstream", "main")
	gitJobPreflightFailure(t, pull(), proto.GitJobUpstream)
	testGit(t, e, repo, "switch", "--detach")
	gitJobPreflightFailure(t, pull(), proto.GitJobDetached)
}

func TestGitRunPush(t *testing.T) {
	e, repo, bare, peer, base, s := gitSyncFixture(t)
	testGit(t, e, repo, "switch", "-c", "local-name", "--track", "origin/main")
	local := historyCommit(t, e, repo, "local\n", 1700000001)
	testGit(t, e, repo, "config", "push.default", "nothing")
	testGit(t, e, repo, "config", "branch.local-name.pushRemote", "not-configured")
	testGit(t, e, repo, "config", "remote.origin.push", "refs/heads/local-name:refs/heads/wrong")
	push := func(remote string) proto.GitJob {
		return runGitTestJob(t, s, repo, proto.GitRunParams{Op: proto.GitRunPush, Remote: remote})
	}
	checkDestination := func(job proto.GitJob, want proto.GitJobPush) {
		t.Helper()
		if job.Push == nil || *job.Push != want {
			t.Fatalf("destination = %+v, want %+v", job.Push, want)
		}
	}
	want := proto.GitJobPush{Remote: "origin", Branch: "local-name", Ref: "refs/heads/main"}
	job := push("")
	gitJobDone(t, job)
	checkDestination(job, want)
	if got := testGit(t, e, bare, "for-each-ref", "--format=%(refname) %(objectname)"); got != "refs/heads/main "+local+"\n" {
		t.Fatalf("pushed refs = %q", got)
	}

	testGit(t, e, peer, "pull", "--ff-only")
	remote := historyCommit(t, e, peer, "remote\n", 1700000002)
	testGit(t, e, peer, "push", "origin", "main")
	historyCommit(t, e, repo, "divergent\n", 1700000003)
	job = push("")
	gitJobExitFailure(t, job, "")
	checkDestination(job, want)
	if got := testGit(t, e, bare, "rev-parse", "refs/heads/main"); got != remote+"\n" {
		t.Fatalf("remote HEAD after rejection = %q", got)
	}

	testGit(t, e, repo, "switch", "--no-track", "-c", "first", "main")
	gitJobPreflightFailure(t, push(""), proto.GitJobUpstream)
	gitJobPreflightFailure(t, push("missing"), proto.GitJobChanged)
	writeTestFile(t, path.Join(repo, ".git", "MERGE_HEAD"), base+"\n")
	job = push("origin")
	gitJobDone(t, job)
	checkDestination(job, proto.GitJobPush{Remote: "origin", Branch: "first", Ref: "refs/heads/first", SetUpstream: true})
	if got := testGit(t, e, bare, "rev-parse", "refs/heads/first"); got != base+"\n" {
		t.Fatalf("first pushed ref = %q", got)
	}
	if got := testGit(t, e, repo, "rev-parse", "--symbolic-full-name", "@{u}"); got != "refs/remotes/origin/first\n" {
		t.Fatalf("upstream after first push = %q", got)
	}
	if err := os.Remove(path.Join(repo, ".git", "MERGE_HEAD")); err != nil {
		t.Fatal(err)
	}
	testGit(t, e, repo, "branch", "--set-upstream-to=main", "first")
	gitJobPreflightFailure(t, push(""), proto.GitJobUpstream)
	testGit(t, e, repo, "switch", "--detach")
	gitJobPreflightFailure(t, push("origin"), proto.GitJobDetached)
}

func TestGitRunSyncAuth(t *testing.T) {
	e, repo, _, _, _, s := gitSyncFixture(t)
	ssh := path.Join(t.TempDir(), "ssh")
	writeTestFile(t, ssh, "echo 'Host key verification failed' >&2\nexit 1\n")
	t.Setenv("GIT_SSH_COMMAND", "sh "+ssh)
	testGit(t, e, repo, "remote", "set-url", "origin", "ssh://example.invalid/repo")
	for _, op := range []string{proto.GitRunFetch, proto.GitRunPull, proto.GitRunPush} {
		job := runGitTestJob(t, s, repo, proto.GitRunParams{Op: op})
		gitJobExitFailure(t, job, proto.GitJobAuth)
		if op == proto.GitRunPush && (job.Push == nil || *job.Push != (proto.GitJobPush{Remote: "origin", Branch: "main", Ref: "refs/heads/main"})) {
			t.Fatalf("missing destination after authentication failure: %+v", job.Push)
		}
	}
}

func TestGitSyncAuthFailure(t *testing.T) {
	for _, output := range []string{
		"user@example.invalid: Permission denied (publickey,password).",
		"Permission denied (keyboard-interactive).",
		"Host key verification failed.",
		"debug1: read_passphrase: can't open /dev/tty: No such device or address",
		"Load key: incorrect passphrase supplied to decrypt private key",
		"fatal: could not read Username for 'https://example.invalid': terminal prompts disabled",
		"fatal: could not read Username for 'https://example.invalid'",
		"fatal: could not read Password for 'https://example.invalid'",
		"fatal: Authentication failed for 'https://example.invalid/repo/'",
		"fatal: prompt unavailable (terminal prompts disabled)",
	} {
		if !gitSyncAuthFailure(output) {
			t.Errorf("missed authentication failure: %q", output)
		}
	}
	for _, output := range []string{"", "error: failed to push some refs", "fatal: Could not read from remote repository.", "Permission denied"} {
		if gitSyncAuthFailure(output) {
			t.Errorf("classified unrelated output as authentication failure: %q", output)
		}
	}
}

func TestGitViewBranchDeleteReportsDeletedHash(t *testing.T) {
	for _, report := range []string{"actual", "last-matching-line", "missing", "localized", "suppressed"} {
		t.Run(report, func(t *testing.T) {
			e, repo, s := gitViewFixture(t)
			base := strings.TrimSpace(testGit(t, e, repo, "rev-parse", "HEAD"))
			testGit(t, e, repo, "branch", "topic", base)
			next := strings.TrimSpace(testGit(t, e, repo, "commit-tree", "HEAD^{tree}", "-p", base, "-m", "advanced topic"))
			g, err := newServeGitRunner(e, repo)
			if err != nil {
				t.Fatal(err)
			}
			job := &gitJob{id: "gj_test", ctx: t.Context(), g: g, p: proto.GitRunParams{
				Repo: repo, Op: proto.GitRunBranchDelete, Branch: "topic", Head: base, Force: true,
			}}
			bin := t.TempDir()
			git := shellQuote(g.executable)
			script := "#!/bin/sh\n[ \"$LC_ALL\" = C.UTF-8 ] || exit 98\n" +
				git + " update-ref refs/heads/topic " + shellQuote(next) + " || exit $?\n"
			switch report {
			case "actual":
				script += "exec " + git + " \"$@\"\n"
			case "last-matching-line":
				// A reference-transaction hook prints before git does.
				script += "printf 'Deleted branch topic (was %s).\n' " + base + "\n" +
					"printf 'Deleted branch unrelated (was %s).\n' " + base + "\n" +
					"exec " + git + " \"$@\"\n"
			case "localized":
				script += git + " \"$@\" >/dev/null || exit $?\nprintf 'Branch topic entfernt.\n'\n"
			case "missing":
				script += git + " \"$@\" >/dev/null || exit $?\nprintf 'Deleted branch topic (was %s).\\n' " + strings.Repeat("0", 64) + "\n"
			case "suppressed":
				script += "exec " + git + " \"$@\" >/dev/null\n"
			}
			if err := os.WriteFile(path.Join(bin, "git"), []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			env := append(gitWriteEnv(e.Environ()), "PATH="+bin, "LC_ALL=C.UTF-8")
			result := s.executeGitJob(job, env, proto.GitEnvServe)
			switch report {
			case "actual", "last-matching-line":
				gitJobBranch(t, result, "topic", next)
			case "missing":
				gitJobDone(t, result)
				if result.Branch != nil {
					t.Fatalf("unresolved abbreviation supplied recovery metadata: %+v", result.Branch)
				}
			case "localized", "suppressed":
				// Known limitation: without a recognizable line the last
				// preflight hash can predate a concurrent update.
				gitJobBranch(t, result, "topic", base)
			}
			if _, err := testGitErr(e, repo, "show-ref", "--verify", "--quiet", "refs/heads/topic"); err == nil {
				t.Fatal("topic survived deletion")
			}
		})
	}
}
