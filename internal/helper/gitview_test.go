//go:build linux

package helper

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"phroura/internal/gitview"
	"phroura/internal/proto"
)

func gitViewFixture(t *testing.T, initFlags ...string) (Env, string, *serveState) {
	t.Helper()
	e := testMethodEnv(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	executable, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git is unavailable")
	}
	e.LookPath = func(name string) (string, error) {
		if name == "git" {
			return executable, nil
		}
		return "", exec.ErrNotFound
	}
	repo := path.Join(t.TempDir(), "repo")
	if err := os.Mkdir(repo, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := testGitErr(e, repo, append([]string{"init", "-q"}, initFlags...)...); err != nil {
		if slices.Contains(initFlags, "--object-format=sha256") {
			version := toolVersion(t.Context(), e, "git", "--version", "git version ")
			var major, minor int
			if _, err := fmt.Sscanf(version.Version, "%d.%d", &major, &minor); err == nil && major == 2 && minor < 29 {
				t.Skip("Git before 2.29 only supports SHA-1")
			}
		}
		t.Fatalf("git init: %v", err)
	}
	testGit(t, e, repo, "symbolic-ref", "HEAD", "refs/heads/main")
	testGit(t, e, repo, "config", "user.name", "Test")
	testGit(t, e, repo, "config", "user.email", "test@example.invalid")
	testGit(t, e, repo, "config", "commit.gpgsign", "false")
	writeTestFile(t, path.Join(repo, "file"), "base\n")
	testGit(t, e, repo, "add", "--", "file")
	testGit(t, e, repo, "commit", "-qm", "base")
	return e, repo, &serveState{cli: &cli{env: e, stderr: &syncWriter{w: &lockedBuffer{}}}}
}

func gitViewMarker(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	program, marker := path.Join(dir, "unexpected-program"), path.Join(dir, "ran")
	if err := os.WriteFile(program, []byte("#!/bin/sh\n: > "+shellQuote(marker)+"\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := os.Lstat(marker); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("configured program fired or marker was unavailable: %v", err)
		}
	})
	return program
}

func assertGitViewEmpty(t *testing.T, e Env) {
	t.Helper()
	entries, err := os.ReadDir(gitViewRoot(e))
	if err != nil || len(entries) != 0 {
		t.Fatalf("views after read = %v, error = %v", entries, err)
	}
}

func TestGitViewServeReads(t *testing.T) {
	e, repo, s := gitViewFixture(t)
	testGit(t, e, repo, "remote", "add", "origin", "https://example.invalid/gitview")
	base := s.delegationGit().Snapshot(t.Context(), repo, time.Now())
	if base.Error != "" || base.Head == "" {
		t.Fatalf("base = %+v", base)
	}
	program := gitViewMarker(t)
	for _, key := range []string{"filter.guard.clean", "filter.guard.smudge", "filter.guard.process", "diff.guard.textconv", "core.fsmonitor", "core.pager"} {
		testGit(t, e, repo, "config", key, program)
	}
	testGit(t, e, repo, "config", "filter.guard.required", "true")
	testGit(t, e, repo, "config", "color.ui", "always")
	testGit(t, e, repo, "config", "status.showUntrackedFiles", "no")
	writeTestFile(t, path.Join(repo, ".git/info/attributes"), "* filter=guard diff=guard\n")
	writeTestFile(t, path.Join(repo, ".git/info/exclude"), "ignored\n")
	writeTestFile(t, path.Join(repo, "file"), "changed\n")
	writeTestFile(t, path.Join(repo, "sub/ignored"), "")
	writeTestFile(t, path.Join(repo, "sub/new"), "untracked\n")

	for _, split := range []bool{false, true} {
		got := historyChanges(t, s, proto.GitChangesParams{Repo: repo, Split: split})
		if !slices.ContainsFunc(got.Files, func(f proto.GitChange) bool {
			return f.Path == "file" && f.Status == "M" && f.Additions == 1 && f.Deletions == 1
		}) || !slices.ContainsFunc(got.Files, func(f proto.GitChange) bool { return f.Path == "sub/new" && f.Status == "?" }) {
			t.Fatalf("split %t changes = %+v", split, got.Files)
		}
		v := historyVersions(t, s, proto.GitFileVersionsParams{Repo: repo, Path: "file", Split: split})
		if v.Old == nil || *v.Old != "base\n" || v.New == nil || *v.New != "changed\n" || v.Hunks {
			t.Fatalf("split %t versions = %+v", split, v)
		}
	}
	v := historyVersions(t, s, proto.GitFileVersionsParams{Repo: repo, Path: "file", Split: true})
	_, err := s.gitRun(t.Context(), nil, proto.GitRunParams{
		Repo: repo, Op: proto.GitRunStage, Path: "file",
		Hunk:     &proto.GitHunk{OldEnd: 1, NewEnd: 1},
		Versions: &proto.GitVersions{Old: v.OldID, New: v.NewID},
	})
	requireCode(t, err, proto.CodeInvalidParams)
	viewCount := 0
	ctx := context.WithValue(t.Context(), gitViewReadyKey{}, func(gitRunner) { viewCount++ })
	readOnce := func(name string, read func() (any, error)) any {
		t.Helper()
		before := viewCount
		value, err := read()
		if err != nil || viewCount != before+1 {
			t.Fatalf("%s opened %d views, err = %v", name, viewCount-before, err)
		}
		return value
	}
	log := readOnce("log", func() (any, error) {
		return s.gitLog(ctx, proto.GitLogParams{Repo: repo, All: true})
	}).(proto.GitLogResult)
	if len(log.Commits) != 1 || log.Commits[0].Hash != base.Head {
		t.Fatalf("log = %+v", log.Commits)
	}
	refs := readOnce("refs", func() (any, error) {
		return s.gitRefs(ctx, proto.GitRefsParams{Repo: repo})
	}).(proto.GitRefsResult)
	if len(refs.Branches) != 1 || refs.Branches[0].Worktree != repo || !slices.Equal(refs.RemoteNames, []string{"origin"}) {
		t.Fatalf("refs = %+v", refs)
	}
	value, err := s.gitWorktrees(t.Context(), proto.GitWorktreesParams{Repo: repo})
	if err != nil {
		t.Fatal(err)
	}
	trees := value.(proto.GitWorktreesResult).Worktrees
	if len(trees) != 1 || trees[0].Path != repo || trees[0].Changes == nil || *trees[0].Changes != 2 {
		t.Fatalf("trees = %+v", trees)
	}
	ignored := readOnce("ignored", func() (any, error) {
		return s.gitIgnored(ctx, proto.GitIgnoredParams{Dir: path.Join(repo, "sub"), Names: []string{"ignored", "new"}})
	}).(proto.GitIgnoredResult)
	if !slices.Equal(ignored.Ignored, []string{"ignored"}) {
		t.Fatalf("ignored = %+v", ignored)
	}
	polled, err := s.pollFiles(t.Context(), proto.FSWatchParams{Path: repo})
	if err != nil || len(polled) != 2 || !strings.HasPrefix(polled["file"], "M:") || !strings.HasPrefix(polled["sub/new"], "?:") {
		t.Fatalf("pollFiles = %v, err = %v", polled, err)
	}
	git := s.delegationGit()
	top, err := git.Toplevel(t.Context(), path.Join(repo, "sub"))
	if err != nil || top != repo {
		t.Fatalf("Toplevel = %q, err = %v", top, err)
	}
	snapshot := git.Snapshot(t.Context(), repo, time.Now())
	if snapshot.Error != "" || snapshot.Partial || len(snapshot.Dirty) != 2 {
		t.Fatalf("snapshot = %+v", snapshot)
	}
	compared, err := git.Compare(t.Context(), base, snapshot, repo, []string{"**"})
	if err != nil || compared.Partial || len(compared.Changed) != 2 || compared.Changed[0].Added == nil || *compared.Changed[0].Added != 1 {
		t.Fatalf("facts = %+v, err = %v", compared, err)
	}
	assertGitViewEmpty(t, e)
}

func TestGitViewIgnoresLiveConfigChanges(t *testing.T) {
	e, repo, s := gitViewFixture(t)
	ready := false
	ctx := context.WithValue(t.Context(), gitViewReadyKey{}, func(g gitRunner) {
		ready = true
		// Use a nonexistent driver. Git fails a content read if the required
		// driver is visible, without needing to execute a fixture program.
		testGit(t, e, repo, "config", "filter.added.clean", "/nonexistent/gitview-driver")
		testGit(t, e, repo, "config", "filter.added.required", "true")
		writeTestFile(t, path.Join(repo, ".git/info/attributes"), "* filter=added\n")
		info, err := os.Stat(path.Join(repo, "file"))
		if err != nil {
			t.Fatal(err)
		}
		later := info.ModTime().Add(time.Minute)
		if err := os.Chtimes(path.Join(repo, "file"), later, later); err != nil {
			t.Fatal(err)
		}
		out, err := g.run(t.Context(), "config", "--name-only", "--get-regexp", "^filter\\.added\\.")
		var exit *exec.ExitError
		if len(out) != 0 || !errors.As(err, &exit) || exit.ExitCode() != 1 {
			t.Fatalf("changed live configuration is visible: %q, %v", out, err)
		}
	})
	value, err := s.gitChanges(ctx, proto.GitChangesParams{Repo: repo})
	if err != nil || !ready || len(value.(proto.GitChangesResult).Files) != 0 {
		t.Fatalf("changes = %+v, ready = %t, err = %v", value, ready, err)
	}
	assertGitViewEmpty(t, e)
}

func TestGitViewWorktreeConfig(t *testing.T) {
	e, repo, s := gitViewFixture(t)
	linked := path.Join(path.Dir(repo), "linked")
	testGit(t, e, repo, "worktree", "add", "-b", "topic", linked)
	testGit(t, e, repo, "config", "extensions.worktreeConfig", "true")
	program := gitViewMarker(t)
	for _, setting := range []string{"clean", "process", "smudge"} {
		testGit(t, e, linked, "config", "--worktree", "filter.layer."+setting, program)
	}
	testGit(t, e, linked, "config", "--worktree", "filter.layer.required", "true")
	testGit(t, e, linked, "config", "--worktree", "core.filemode", "false")
	writeTestFile(t, path.Join(linked, ".gitattributes"), "* filter=layer\n")
	writeTestFile(t, path.Join(linked, "file"), "edited\n")
	got := historyChanges(t, s, proto.GitChangesParams{Repo: linked})
	if got.Root != linked || got.Branch != "topic" || len(got.Files) != 2 {
		t.Fatalf("linked changes = %+v", got)
	}
	value, err := s.gitWorktrees(t.Context(), proto.GitWorktreesParams{Repo: linked})
	if err != nil {
		t.Fatal(err)
	}
	trees := value.(proto.GitWorktreesResult).Worktrees
	if len(trees) != 2 || trees[0].Path != repo || !trees[0].Main || trees[1].Path != linked ||
		trees[1].Main || trees[1].Changes == nil || *trees[1].Changes != 2 {
		t.Fatalf("linked worktree layout = %+v", trees)
	}
	refs := historyRefs(t, s, linked)
	if !slices.ContainsFunc(refs.Branches, func(b proto.GitBranch) bool { return b.Name == "topic" && b.Worktree == linked }) {
		t.Fatalf("refs = %+v", refs)
	}
	g, err := s.openGitRead(t.Context(), linked, false, "git repository lookup timed out")
	if err != nil {
		t.Fatal(err)
	}
	filemode, err := g.run(t.Context(), "config", "--get", "core.filemode")
	g.closeView()
	if err != nil || string(filemode) != "false\n" {
		t.Fatalf("per-worktree filemode = %q, err = %v", filemode, err)
	}
	assertGitViewEmpty(t, e)
}

func TestGitViewBareLinkedWorktree(t *testing.T) {
	e, repo, s := gitViewFixture(t)
	bare, linked := path.Join(path.Dir(repo), "bare.git"), path.Join(path.Dir(repo), "linked")
	testGit(t, e, repo, "clone", "-q", "--bare", "--", repo, bare)
	testGit(t, e, bare, "worktree", "add", "-b", "topic", linked)
	writeTestFile(t, path.Join(linked, "file"), "edited\n")
	got := historyChanges(t, s, proto.GitChangesParams{Repo: linked})
	if got.Root != linked || got.Branch != "topic" || len(got.Files) != 1 || got.Files[0].Path != "file" {
		t.Fatalf("linked changes = %+v", got)
	}
	value, err := s.gitWorktrees(t.Context(), proto.GitWorktreesParams{Repo: linked})
	if err != nil {
		t.Fatal(err)
	}
	trees := value.(proto.GitWorktreesResult).Worktrees
	if len(trees) != 1 || trees[0].Path != linked || trees[0].Main || trees[0].Changes == nil || *trees[0].Changes != 1 {
		t.Fatalf("bare layout = %+v", trees)
	}
	assertGitViewEmpty(t, e)
}

func TestGitViewRelativeAlternates(t *testing.T) {
	e, repo, s := gitViewFixture(t)
	derived := path.Join(path.Dir(repo), "derived")
	testGit(t, e, repo, "clone", "-q", "--shared", "--", repo, derived)
	writeTestFile(t, path.Join(derived, ".git/objects/info/alternates"), "../../../repo/.git/objects\n")
	got := historyVersions(t, s, proto.GitFileVersionsParams{Repo: derived, Path: "file"})
	if got.Old == nil || *got.Old != "base\n" {
		t.Fatalf("versions from alternate object store = %+v", got)
	}
	assertGitViewEmpty(t, e)
}

func TestGitViewSHA256(t *testing.T) {
	e, repo, s := gitViewFixture(t, "--object-format=sha256")
	writeTestFile(t, path.Join(repo, "file"), "modified\n")
	got := historyChanges(t, s, proto.GitChangesParams{Repo: repo})
	if got.Head == nil || len(*got.Head) != 64 || len(got.Files) != 1 {
		t.Fatalf("sha256 changes = %+v", got)
	}
	snapshot := s.delegationGit().Snapshot(t.Context(), repo, time.Now())
	if snapshot.Error != "" || snapshot.Format != "sha256" || len(snapshot.Dirty["file"]) != 64 {
		t.Fatalf("sha256 snapshot = %+v", snapshot)
	}
	assertGitViewEmpty(t, e)
}

func TestGitViewGlobalFilters(t *testing.T) {
	e, repo, s := gitViewFixture(t)
	program := gitViewMarker(t)
	for _, setting := range []string{"clean", "smudge", "process"} {
		testGit(t, e, repo, "config", "--global", "filter.global."+setting, program)
	}
	testGit(t, e, repo, "config", "--global", "filter.global.required", "true")
	writeTestFile(t, path.Join(repo, ".git/info/attributes"), "* filter=global\n")
	writeTestFile(t, path.Join(repo, "file"), "edited\n")
	got := historyChanges(t, s, proto.GitChangesParams{Repo: repo})
	if len(got.Files) != 1 || got.Files[0].Path != "file" {
		t.Fatalf("global filter changed status = %+v", got)
	}
	testGit(t, e, repo, "config", "--global", "filter.bad=name.clean", program)
	_, err := s.gitChanges(t.Context(), proto.GitChangesParams{Repo: repo})
	requireCode(t, err, proto.CodeInternalError)
	if !strings.Contains(err.Error(), "git filter cannot be disabled") {
		t.Fatal(err)
	}
	assertGitViewEmpty(t, e)
}

func TestGitViewSubmodules(t *testing.T) {
	e, repo, s := gitViewFixture(t)
	_, source, _ := gitViewFixture(t)
	testGit(t, e, repo, "-c", "protocol.file.allow=always", "submodule", "add", "--", source, "sub")
	testGit(t, e, repo, "commit", "-qm", "submodule")
	sub := path.Join(repo, "sub")
	program := gitViewMarker(t)
	dir := strings.TrimSpace(testGit(t, e, sub, "rev-parse", "--absolute-git-dir"))
	writeTestFile(t, path.Join(dir, "info/attributes"), "* filter=sub\n")
	testGit(t, e, sub, "config", "filter.sub.clean", program)
	testGit(t, e, sub, "config", "filter.sub.required", "true")
	testGit(t, e, sub, "config", "core.fsmonitor", program)
	writeTestFile(t, path.Join(sub, "file"), "changed inside submodule\n")
	for _, split := range []bool{false, true} {
		got := historyChanges(t, s, proto.GitChangesParams{Repo: repo, Split: split})
		if len(got.Files) != 0 {
			t.Fatalf("split=%t: submodule dirt = %+v", split, got.Files)
		}
	}
	polled, err := s.pollFiles(t.Context(), proto.FSWatchParams{Path: repo})
	if err != nil || len(polled) != 0 {
		t.Fatalf("pollFiles = %v, err = %v", polled, err)
	}
	assertGitViewEmpty(t, e)
}

func TestGitViewFailsClosed(t *testing.T) {
	e, repo, s := gitViewFixture(t)
	root := gitViewRoot(e)
	if err := os.MkdirAll(path.Dir(root), 0700); err != nil {
		t.Fatal(err)
	}
	target := t.TempDir()
	if err := os.Symlink(target, root); err != nil {
		t.Fatal(err)
	}
	real, err := e.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	status := path.Join(t.TempDir(), "status-called")
	tool := path.Join(t.TempDir(), "git")
	script := "#!/bin/sh\ncase \"$*\" in *' status '*) : > " + shellQuote(status) + ";; esac\nexec " + shellQuote(real) + " \"$@\"\n"
	if err := os.WriteFile(tool, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	s.cli.env.LookPath = func(string) (string, error) { return tool, nil }
	_, err = s.gitChanges(t.Context(), proto.GitChangesParams{Repo: repo})
	requireCode(t, err, proto.CodeInternalError)
	if _, err := os.Lstat(status); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("status was invoked with an invalid view root: %v", err)
	}
	if entries, err := os.ReadDir(target); err != nil || len(entries) != 0 {
		t.Fatalf("symlink target entries = %v, err = %v", entries, err)
	}
}

func TestGitViewCancellationAndStartupCleanup(t *testing.T) {
	e, repo, s := gitViewFixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	ctx = context.WithValue(ctx, gitViewReadyKey{}, func(g gitRunner) { cancel() })
	_, err := s.gitChanges(ctx, proto.GitChangesParams{Repo: repo})
	if err == nil {
		t.Fatal("canceled read succeeded")
	}
	assertGitViewEmpty(t, e)

	root := gitViewRoot(e)
	target := t.TempDir()
	old, recent, link := path.Join(root, "old"), path.Join(root, "recent"), path.Join(root, "symlink")
	for _, dir := range []string{old, recent} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	now := time.Now().Add(25 * time.Hour)
	if err := os.Chtimes(recent, now, now); err != nil {
		t.Fatal(err)
	}
	e.Now = func() time.Time { return now }
	p := newServePeer(t, e)
	p.hello(t)
	for _, entry := range []string{old, link} {
		if _, err := os.Lstat(entry); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("abandoned entry %s: %v", entry, err)
		}
	}
	for _, entry := range []string{recent, target} {
		if _, err := os.Lstat(entry); err != nil {
			t.Fatalf("kept entry %s: %v", entry, err)
		}
	}
}

func TestGitViewWorktreeJobPreflight(t *testing.T) {
	e, repo, s := gitViewFixture(t)
	t.Setenv("SHELL", "/unknown")
	s.tmux.env = e // tmux is unavailable in this fixture.
	add := runGitTestJob(t, s, repo, proto.GitRunParams{Op: proto.GitRunWorktreeAdd, Worktree: "topic"})
	gitJobDone(t, add)
	linked := add.Worktree.Path
	program := gitViewMarker(t)
	testGit(t, e, repo, "config", "filter.local.clean", program)
	testGit(t, e, repo, "config", "filter.local.required", "true")
	writeTestFile(t, path.Join(repo, ".git/info/attributes"), "* filter=local\n")
	writeTestFile(t, path.Join(linked, "file"), "modified\n")
	job := runGitTestJob(t, s, repo, proto.GitRunParams{Op: proto.GitRunWorktreeRemove, Worktree: linked})
	if job.State != proto.GitJobFailed || job.Reason != proto.GitJobDirty || job.Exit != nil {
		t.Fatalf("dirty linked worktree preflight = %+v", job)
	}
	assertGitViewEmpty(t, e)
}

func TestGitViewCommitMetadataAfterDetachedAmend(t *testing.T) {
	e, repo, s := gitViewFixture(t)
	testGit(t, e, repo, "checkout", "--detach", "HEAD")
	before := strings.TrimSpace(testGit(t, e, repo, "rev-parse", "HEAD"))
	writeTestFile(t, path.Join(repo, "file"), "edited\n")
	job := runGitTestJob(t, s, repo, proto.GitRunParams{
		Op: proto.GitRunCommit, Paths: []string{"file"}, Message: "amended", Amend: true,
	})
	gitJobDone(t, job)
	after := strings.TrimSpace(testGit(t, e, repo, "rev-parse", "HEAD"))
	if after == before || job.Commit == nil || job.Commit.Hash != after || job.Commit.Files != 1 {
		t.Fatalf("metadata = %+v for updated detached HEAD %s (was %s)", job.Commit, after, before)
	}
	assertGitViewEmpty(t, e)
}

func TestGitViewSymbolicHEAD(t *testing.T) {
	e, repo, s := gitViewFixture(t)
	head := path.Join(repo, ".git/HEAD")
	if err := os.Remove(head); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("refs/heads/main", head); err != nil {
		t.Fatal(err)
	}
	got := historyChanges(t, s, proto.GitChangesParams{Repo: repo})
	if got.Branch != "main" || got.Head == nil || len(got.Files) != 0 {
		t.Fatalf("symbolic HEAD = %+v", got)
	}
	assertGitViewEmpty(t, e)
}

func TestGitViewPartialClone(t *testing.T) {
	e, repo, s := gitViewFixture(t)
	testGit(t, e, repo, "config", "remote.origin.promisor", "true")
	_, err := s.gitChanges(t.Context(), proto.GitChangesParams{Repo: repo})
	requireCode(t, err, proto.CodeInternalError)
	if !strings.Contains(err.Error(), "partial clone") {
		t.Fatal(err)
	}
	snapshot := s.delegationGit().Snapshot(t.Context(), repo, time.Now())
	if snapshot.Error != "partial clone" || snapshot.Root != "" {
		t.Fatalf("partial clone snapshot = %+v", snapshot)
	}
	assertGitViewEmpty(t, e)
}

func TestGitViewInsideWorktree(t *testing.T) {
	e, repo, s := gitViewFixture(t)
	home := path.Join(t.TempDir(), "alias")
	if err := os.Symlink(repo, home); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	writeTestFile(t, path.Join(repo, "file"), "modified\n")
	changes := historyChanges(t, s, proto.GitChangesParams{Repo: repo})
	if len(changes.Files) != 1 || changes.Files[0].Path != "file" {
		t.Fatalf("changes contain temporary view entries: %+v", changes.Files)
	}
	snapshot := s.delegationGit().Snapshot(t.Context(), repo, time.Now())
	if snapshot.Error != "" || snapshot.Partial || len(snapshot.Dirty) != 1 || snapshot.Dirty["file"] == "" {
		t.Fatalf("snapshot contains temporary view entries: %+v", snapshot)
	}
	value, err := s.gitWorktrees(t.Context(), proto.GitWorktreesParams{Repo: repo})
	if err != nil {
		t.Fatal(err)
	}
	trees := value.(proto.GitWorktreesResult).Worktrees
	if len(trees) != 1 || trees[0].Changes == nil || *trees[0].Changes != 1 {
		t.Fatalf("worktrees count temporary view entries: %+v", trees)
	}
	poll, err := s.pollFiles(t.Context(), proto.FSWatchParams{Path: repo})
	if err != nil || len(poll) != 1 || poll["file"] == "" {
		t.Fatalf("pollFiles = %v, err = %v", poll, err)
	}
	assertGitViewEmpty(t, e)
}

func TestGitViewRootParents(t *testing.T) {
	for _, level := range []string{".phroura", ".phroura/run", ".phroura/run/gitview"} {
		t.Run(level, func(t *testing.T) {
			e, repo, s := gitViewFixture(t)
			root := gitViewRoot(e)
			if err := os.MkdirAll(root, 0700); err != nil {
				t.Fatal(err)
			}
			old := path.Join(root, "abandoned")
			writeTestFile(t, old, "keep")
			name := path.Join(e.getenv("HOME"), level)
			backing := path.Join(e.getenv("HOME"), "backing")
			if err := os.Rename(name, backing); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(backing, name); err != nil {
				t.Fatal(err)
			}
			_, err := s.gitChanges(t.Context(), proto.GitChangesParams{Repo: repo})
			requireCode(t, err, proto.CodeInternalError)
			gitview.Clean(root, time.Now().Add(25*time.Hour))
			if got, err := os.ReadFile(old); err != nil || string(got) != "keep" {
				t.Fatalf("cleanup traversed %s: %q, %v", name, got, err)
			}
		})
	}
}

func TestGitViewCleanupProcessOwnership(t *testing.T) {
	e, repo, s := gitViewFixture(t)
	g, err := s.openGitRead(t.Context(), repo, false, "git lookup timed out")
	if err != nil {
		t.Fatal(err)
	}
	defer g.closeView()
	root := gitViewRoot(e)
	targetNS, err := os.Readlink("/proc/self/ns/pid")
	if err != nil {
		t.Fatal(err)
	}
	ns, err := strconv.ParseUint(strings.TrimSuffix(strings.TrimPrefix(targetNS, "pid:["), "]"), 10, 64)
	if err != nil || ns == 0 {
		t.Fatalf("PID namespace = %q, err = %v", targetNS, err)
	}
	id, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		t.Fatal(err)
	}
	boot := strings.ReplaceAll(strings.TrimSpace(string(id)), "-", "")
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 1 || !strings.HasPrefix(entries[0].Name(), fmt.Sprintf("view-%s-%d-%d-", boot, ns, os.Getpid())) {
		t.Fatalf("view names = %v, err = %v", entries, err)
	}
	self := path.Join(root, entries[0].Name())
	process := exec.CommandContext(t.Context(), "sleep", "30")
	if err := process.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = process.Process.Kill()
		_ = process.Wait()
	})
	prefix := fmt.Sprintf("view-%s-%d-", boot, ns)
	live := path.Join(root, prefix+fmt.Sprintf("%d-live", process.Process.Pid))
	oldLive := path.Join(root, prefix+fmt.Sprintf("%d-older-live", process.Process.Pid))
	oldSelf := path.Join(root, prefix+fmt.Sprintf("%d-older-self", os.Getpid()))
	dead := path.Join(root, prefix+"2147483647-dead")
	foreign := path.Join(root, fmt.Sprintf("view-%s-%d-2147483647-foreign", boot, ns+1))
	oldForeign := path.Join(root, fmt.Sprintf("view-%s-%d-%d-old-foreign", boot, ns+1, os.Getpid()))
	otherBootID := strings.Repeat("f", 32)
	if otherBootID == boot {
		otherBootID = strings.Repeat("0", 32)
	}
	otherBoot := path.Join(root, fmt.Sprintf("view-%s-%d-2147483647-other-boot", otherBootID, ns))
	oldOtherBoot := path.Join(root, fmt.Sprintf("view-%s-%d-%d-old-boot", otherBootID, ns, os.Getpid()))
	noBoot := path.Join(root, fmt.Sprintf("view--%d-2147483647-unknown-boot", ns))
	oldNoBoot := path.Join(root, fmt.Sprintf("view--%d-%d-old-unknown-boot", ns, os.Getpid()))
	oldUnknown := path.Join(root, "legacy")
	target := t.TempDir()
	for _, dir := range []string{live, oldLive, oldSelf, foreign, oldForeign, otherBoot, oldOtherBoot, noBoot, oldNoBoot, oldUnknown} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(target, dead); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	for _, name := range []string{oldLive, oldSelf, oldForeign, oldOtherBoot, oldNoBoot, oldUnknown} {
		old := now.Add(-25 * time.Hour)
		if err := os.Chtimes(name, old, old); err != nil {
			t.Fatal(err)
		}
	}
	twoMinutesAgo := now.Add(-2 * time.Minute)
	if err := os.Chtimes(foreign, twoMinutesAgo, twoMinutesAgo); err != nil {
		t.Fatal(err)
	}
	gitview.Clean(root, now)
	for _, name := range []string{dead, oldLive, oldSelf, oldForeign, oldOtherBoot, oldNoBoot, oldUnknown} {
		if _, err := os.Lstat(name); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("kept abandoned view %s: %v", name, err)
		}
	}
	for _, name := range []string{self, live, foreign, otherBoot, noBoot, target} {
		if _, err := os.Lstat(name); err != nil {
			t.Errorf("removed active or foreign view or link target %s: %v", name, err)
		}
	}
}

func TestGitViewPartialCloneOtherLayers(t *testing.T) {
	for _, layer := range []string{"--worktree", "--global"} {
		for _, key := range []string{"remote.origin.promisor", "extensions.partialclone"} {
			t.Run(layer+"/"+key, func(t *testing.T) {
				e, repo, s := gitViewFixture(t)
				if layer == "--worktree" {
					testGit(t, e, repo, "config", "extensions.worktreeConfig", "true")
				}
				testGit(t, e, repo, "config", layer, key, "true")
				_, err := s.gitChanges(t.Context(), proto.GitChangesParams{Repo: repo})
				requireCode(t, err, proto.CodeInternalError)
				if !strings.Contains(err.Error(), "partial clone") {
					t.Fatal(err)
				}
				assertGitViewEmpty(t, e)
			})
		}
	}
}

func TestGitViewReadCommandOutputLimit(t *testing.T) {
	if _, err := exec.LookPath("head"); err != nil {
		t.Skip("head is unavailable")
	}
	executable := path.Join(t.TempDir(), "git")
	if err := os.WriteFile(executable, []byte("#!/bin/sh\nexec head -c 16777217 /dev/zero\n"), 0700); err != nil {
		t.Fatal(err)
	}
	g := gitRunner{executable: executable}
	out, err := g.runCommand(t.Context(), "status")
	requireCode(t, err, proto.CodeTooLarge)
	if out != nil {
		t.Fatalf("returned %d bytes of oversized stdout", len(out))
	}
}

func TestGitViewWorktreesPrimaryAndLinkedFailures(t *testing.T) {
	e, repo, s := gitViewFixture(t)
	linked := path.Join(path.Dir(repo), "linked")
	testGit(t, e, repo, "worktree", "add", "-b", "topic", linked)
	testGit(t, e, repo, "config", "extensions.worktreeConfig", "true")
	params := proto.GitWorktreesParams{Repo: linked}

	testGit(t, e, repo, "config", "--worktree", "remote.origin.promisor", "true")
	_, err := s.gitWorktrees(t.Context(), params)
	requireCode(t, err, proto.CodeInternalError)
	assertGitViewEmpty(t, e)

	testGit(t, e, repo, "config", "--worktree", "--unset", "remote.origin.promisor")
	testGit(t, e, linked, "config", "--worktree", "remote.origin.promisor", "true")
	value, err := s.gitWorktrees(t.Context(), params)
	if err != nil {
		t.Fatal(err)
	}
	result := value.(proto.GitWorktreesResult)
	if result.Current != linked || len(result.Worktrees) != 2 || result.Worktrees[0].Changes == nil ||
		result.Worktrees[1].Changes != nil || result.Worktrees[1].State != nil {
		t.Fatalf("status for main and failed linked worktree = %+v", result)
	}
	assertGitViewEmpty(t, e)
}

func TestGitViewClosedBeforeWrite(t *testing.T) {
	e, repo, s := gitViewFixture(t)
	g, err := s.openGitRead(t.Context(), repo, false, "git lookup timed out")
	if err != nil {
		t.Fatal(err)
	}
	defer g.closeView()
	writeTestFile(t, path.Join(repo, "file"), "updated\n")
	bin := t.TempDir()
	script := "#!/bin/sh\nfor view in " + shellQuote(gitViewRoot(e)) + "/*; do\n  if [ -e \"$view\" ]; then exit 97; fi\ndone\nexec " + shellQuote(g.executable) + " \"$@\"\n"
	if err := os.WriteFile(path.Join(bin, "git"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	job := &gitJob{id: "gj_test", ctx: t.Context(), g: g, p: proto.GitRunParams{
		Op: proto.GitRunCommit, Repo: repo, Amend: true, Paths: []string{"file"}, Message: "amended",
	}}
	env := append(gitWriteEnv(e.Environ()), "PATH="+bin)
	event := s.executeGitJob(job, env, proto.GitEnvServe)
	gitJobDone(t, event)
	if event.Commit == nil || event.Commit.Files != 1 {
		t.Fatalf("commit metadata = %+v", event)
	}
	assertGitViewEmpty(t, e)
}

func TestGitViewWorktreeRemovePreflightLocked(t *testing.T) {
	e, repo, _ := gitViewFixture(t)
	root := gitViewRoot(e)
	made, err := createManagedWorktree(t.Context(), e, repo, worktreeCreateOptions{Name: "test"})
	if err != nil {
		t.Fatal(err)
	}
	checks := 0
	ctx := context.WithValue(t.Context(), gitViewReadyKey{}, func(g gitRunner) {
		checks++
		claims, err := openWorktreeClaims(e, false)
		if err != nil {
			t.Fatal(err)
		}
		defer claims.Close()
		if unlock, err := acquireWorktreeClaimLockWithin(claims, 40*time.Millisecond); err == nil {
			unlock()
			t.Fatalf("view for %s opened before taking the claims lock", g.repo)
		}
	})
	_, err = removeManagedWorktree(ctx, e, repo, made.Path, worktreeRemoveOptions{
		Force: true, ViewRoot: root,
		CustomExec: func(repo string, args []string) error {
			assertGitViewEmpty(t, e)
			return runWorktreeGitCLI(t.Context(), e, "git", repo, args...)
		},
	})
	if err != nil || checks == 0 {
		t.Fatalf("remove under claims lock: %d views, %v", checks, err)
	}
}

func TestGitViewWorktreeRemoveRefreshesDetachedHEAD(t *testing.T) {
	e, repo, _ := gitViewFixture(t)
	made, err := createManagedWorktree(t.Context(), e, repo, worktreeCreateOptions{Name: "test", Detach: true})
	if err != nil {
		t.Fatal(err)
	}
	newHead := strings.TrimSpace(testGit(t, e, repo, "commit-tree", "HEAD^{tree}", "-p", "HEAD", "-m", "new detached commit"))
	targetViews := 0
	ctx := context.WithValue(t.Context(), gitViewReadyKey{}, func(g gitRunner) {
		if g.repo != made.Path {
			return
		}
		targetViews++
		if targetViews == 1 {
			testGit(t, e, made.Path, "update-ref", "--no-deref", "HEAD", newHead)
		} else if targetViews == 2 {
			entries, err := os.ReadDir(gitViewRoot(e))
			if err != nil || len(entries) != 2 {
				t.Fatalf("first target view still open: %v, %v", entries, err)
			}
		}
	})
	_, err = removeManagedWorktree(ctx, e, repo, made.Path, worktreeRemoveOptions{
		ViewRoot: gitViewRoot(e), IgnoreSessions: true,
		CustomExec: func(repo string, args []string) error {
			t.Error("remove ran despite new unmerged commit")
			return errors.New("unexpected write")
		},
	})
	var conflict *worktreeConflictError
	if targetViews != 2 || !errors.As(err, &conflict) || conflict.reason != proto.GitJobUnmerged {
		t.Fatalf("unmerged check opened %d target views, err = %v", targetViews, err)
	}
	assertGitViewEmpty(t, e)
}

func TestGitViewWorktreeBranchInUseFollowsSymbolicRefs(t *testing.T) {
	e, repo, _ := gitViewFixture(t)
	testGit(t, e, repo, "branch", "topic")
	linked := path.Join(t.TempDir(), "linked")
	testGit(t, e, repo, "worktree", "add", "-q", "--detach", linked)
	testGit(t, e, repo, "symbolic-ref", "refs/heads/intermediate", "refs/heads/topic")
	testGit(t, e, linked, "symbolic-ref", "HEAD", "refs/heads/intermediate")
	g, err := newServeGitRunner(e, repo)
	if err != nil {
		t.Fatal(err)
	}
	if used, err := worktreeBranchInUse(t.Context(), g, path.Join(repo, ".git"), "topic"); err != nil || !used {
		t.Fatalf("final symbolic ref: branch in use = %t, err = %v", used, err)
	}
	g.executable = path.Join(t.TempDir(), "nonexistent")
	if used, err := worktreeBranchInUse(t.Context(), g, path.Join(repo, ".git"), "topic"); err == nil || !used {
		t.Fatalf("failed layout: branch in use = %t, err = %v", used, err)
	}
}

func TestGitViewClosedBeforeBranchRestore(t *testing.T) {
	e, repo, _ := gitViewFixture(t)
	testGit(t, e, repo, "branch", "topic")
	linked := path.Join(t.TempDir(), "linked")
	testGit(t, e, repo, "worktree", "add", "-q", "--detach", linked)
	hash := strings.TrimSpace(testGit(t, e, repo, "rev-parse", "refs/heads/topic"))
	g, err := newServeGitRunner(e, repo)
	if err != nil {
		t.Fatal(err)
	}
	r := managedWorktreeRepo{g: g, mainRoot: repo, commonDir: path.Join(repo, ".git")}
	writes := 0
	err = deleteWorktreeBranch(t.Context(), r, "topic", hash, func(ctx context.Context, argv []string) error {
		writes++
		if writes == 2 {
			if entries, err := os.ReadDir(gitViewRoot(e)); !errors.Is(err, os.ErrNotExist) && (err != nil || len(entries) != 0) {
				t.Fatalf("open views before recovery: %v, %v", entries, err)
			}
		}
		if err := runWorktreeGitCLI(ctx, e, g.executable, repo, argv...); err != nil {
			return err
		}
		if writes == 1 {
			testGit(t, e, linked, "symbolic-ref", "HEAD", "refs/heads/topic")
			return errors.New("git did not report completion")
		}
		return nil
	})
	if writes != 2 || err == nil || !strings.Contains(err.Error(), "it was restored") {
		t.Fatalf("branch deletion/recovery: %d writes, %v", writes, err)
	}
	if actual := strings.TrimSpace(testGit(t, e, repo, "rev-parse", "refs/heads/topic")); actual != hash {
		t.Fatalf("restored branch = %s, want %s", actual, hash)
	}
}

func TestGitViewWorktreeRemoveRevalidatesUnderClaimsLock(t *testing.T) {
	for _, tc := range []struct {
		name  string
		force bool
	}{
		{name: "head"},
		{name: "branch", force: true},
		{name: "detach", force: true},
		{name: "unreadable-detach", force: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, repo, _ := gitViewFixture(t)
			linked := path.Join(t.TempDir(), "linked")
			testGit(t, e, repo, "branch", "topic")
			if tc.name == "detach" || tc.name == "unreadable-detach" {
				testGit(t, e, repo, "worktree", "add", "-q", "--detach", linked)
			} else {
				testGit(t, e, repo, "worktree", "add", "-q", linked, "topic")
			}
			branch := "topic"
			if tc.name == "detach" || tc.name == "unreadable-detach" {
				branch = ""
			}
			head := strings.TrimSpace(testGit(t, e, linked, "rev-parse", "HEAD"))
			claims, err := openWorktreeClaims(e, true)
			if err != nil {
				t.Fatal(err)
			}
			defer claims.Close()
			unlock, err := acquireWorktreeClaimLock(claims)
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				if unlock != nil {
					unlock()
				}
			}()
			state := t.TempDir()
			listed := path.Join(state, "listed")
			git, err := e.LookPath("git")
			if err != nil {
				t.Fatal(err)
			}
			wrapper := path.Join(state, "git")
			script := "#!/bin/sh\ncase \"$*\" in\n" +
				"  *'worktree list --porcelain'*) " + shellQuote(git) + " \"$@\" || exit $?; printf listed >" + shellQuote(listed) + "; exit 0;;\nesac\n" +
				"exec " + shellQuote(git) + " \"$@\"\n"
			if err := os.WriteFile(wrapper, []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			removeEnv := e
			removeEnv.LookPath = func(string) (string, error) { return wrapper, nil }
			expectedHead := head
			if tc.name == "unreadable-detach" {
				expectedHead = ""
			}
			executed := false
			done := make(chan error, 1)
			go func() {
				_, err := removeManagedWorktree(t.Context(), removeEnv, repo, linked, worktreeRemoveOptions{
					Force: tc.force, IgnoreSessions: true, ViewRoot: gitViewRoot(e),
					ExpectedHead: expectedHead, ExpectedBranch: branch, CheckExpectedBranch: true,
					CustomExec: func(string, []string) error {
						executed = true
						return errors.New("write from stale worktree registration")
					},
				})
				done <- err
			}()
			waitFile(t, listed)
			switch tc.name {
			case "head":
				next := strings.TrimSpace(testGit(t, e, repo, "commit-tree", "HEAD^{tree}", "-p", head, "-m", "new head"))
				testGit(t, e, linked, "update-ref", "HEAD", next)
			case "branch":
				testGit(t, e, linked, "checkout", "-q", "--detach", head)
			case "detach":
				testGit(t, e, linked, "checkout", "-q", "topic")
			case "unreadable-detach":
				admin := strings.TrimSpace(testGit(t, e, linked, "rev-parse", "--absolute-git-dir"))
				writeTestFile(t, path.Join(admin, "HEAD"), "truncated\n")
			}
			unlock()
			unlock = nil
			select {
			case err := <-done:
				var conflict *worktreeConflictError
				if executed || !errors.As(err, &conflict) || conflict.reason != proto.GitJobChanged {
					t.Fatalf("write=%t, err=%v, want changed without starting a write", executed, err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("remove did not complete")
			}
		})
	}
}

func TestGitViewBranchDeleteChecksOmittedWorktreeRegistration(t *testing.T) {
	for _, when := range []string{"before-delete", "after-delete"} {
		t.Run(when, func(t *testing.T) {
			e, repo, _ := gitViewFixture(t)
			hash := strings.TrimSpace(testGit(t, e, repo, "rev-parse", "HEAD"))
			testGit(t, e, repo, "branch", "topic")
			linked := path.Join(t.TempDir(), "linked")
			testGit(t, e, repo, "worktree", "add", "-q", "--detach", linked)
			admin := strings.TrimSpace(testGit(t, e, linked, "rev-parse", "--absolute-git-dir"))
			r, err := resolveWorktreeRepoWithView(t.Context(), e, repo, gitViewRoot(e))
			if err != nil {
				t.Fatal(err)
			}
			omit := func() {
				t.Helper()
				if err := os.Remove(path.Join(admin, "gitdir")); err != nil {
					t.Fatal(err)
				}
				out, err := r.g.worktreeList(t.Context(), r.commonDir)
				if err != nil || len(gitWorktreeRecords(out)) != 1 {
					t.Fatalf("Git should omit the damaged registration: %q, %v", out, err)
				}
			}
			if when == "before-delete" {
				omit()
			}
			writes := 0
			err = deleteWorktreeBranch(t.Context(), r, "topic", hash, func(ctx context.Context, args []string) error {
				writes++
				if err := runWorktreeGitCLI(ctx, e, r.g.executable, repo, args...); err != nil {
					return err
				}
				if writes == 1 && when == "after-delete" {
					omit()
				}
				return nil
			})
			if when == "before-delete" && (writes != 0 || err == nil) {
				t.Fatalf("preflight allowed an incomplete listing: writes=%d, err=%v", writes, err)
			}
			if when == "after-delete" && (writes != 2 || err == nil || !strings.Contains(err.Error(), "restored")) {
				t.Fatalf("postflight accepted an incomplete listing: writes=%d, err=%v", writes, err)
			}
			if got := strings.TrimSpace(testGit(t, e, repo, "rev-parse", "refs/heads/topic")); got != hash {
				t.Fatalf("topic = %s, want %s", got, hash)
			}
		})
	}
}

func TestGitViewWorktreeRemoveDoesNotDeleteSymrefTarget(t *testing.T) {
	e, repo, _ := gitViewFixture(t)
	made, err := createManagedWorktree(t.Context(), e, repo, worktreeCreateOptions{Name: "topic"})
	if err != nil {
		t.Fatal(err)
	}
	testGit(t, e, repo, "branch", "kept", made.Head)
	attempted := false
	removed, err := removeManagedWorktree(t.Context(), e, repo, made.Path, worktreeRemoveOptions{
		ViewRoot: gitViewRoot(e), Force: true, DeleteBranch: true,
		ExpectedBranch: made.Branch, ExpectedHead: made.Head, CheckExpectedBranch: true,
		BranchExec: func(ctx context.Context, dir string, args []string) error {
			if slices.Contains(args, "-d") {
				attempted = true
				testGit(t, e, repo, "symbolic-ref", "refs/heads/"+made.Branch, "refs/heads/kept")
			}
			return runWorktreeGitCLI(ctx, e, "git", dir, args...)
		},
	})
	if err != nil || removed.Path != made.Path || !attempted {
		t.Fatalf("remove=%+v, attempted deletion=%t, err=%v", removed, attempted, err)
	}
	if got := strings.TrimSpace(testGit(t, e, repo, "rev-parse", "--verify", "refs/heads/kept")); got != made.Head {
		t.Fatalf("symref target = %s, want %s", got, made.Head)
	}
}

func TestGitViewWorktreeBranchDeleteRechecksAfterError(t *testing.T) {
	for _, state := range []string{"ref-survived", "view-unavailable", "committed-cancel"} {
		t.Run(state, func(t *testing.T) {
			e, repo, _ := gitViewFixture(t)
			hash := strings.TrimSpace(testGit(t, e, repo, "rev-parse", "HEAD"))
			testGit(t, e, repo, "branch", "topic")
			linked := path.Join(t.TempDir(), "linked")
			testGit(t, e, repo, "worktree", "add", "-q", "--detach", linked)
			root := gitViewRoot(e)
			if state == "view-unavailable" {
				root = "."
			}
			r, err := resolveWorktreeRepoWithView(t.Context(), e, repo, root)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			writes := 0
			err = deleteWorktreeBranch(ctx, r, "topic", hash, func(ctx context.Context, args []string) error {
				writes++
				if !slices.Contains(args, "--no-deref") {
					t.Errorf("write %d followed a symbolic reference: %v", writes, args)
				}
				if writes == 2 {
					if ctx.Err() != nil || args[len(args)-1] != strings.Repeat("0", len(hash)) {
						t.Errorf("recovery lacked an independent context or zero old value: %v, %v", ctx.Err(), args)
					}
					return runWorktreeGitCLI(ctx, e, r.g.executable, repo, args...)
				}
				if state != "ref-survived" {
					if err := runWorktreeGitCLI(ctx, e, r.g.executable, repo, args...); err != nil {
						t.Fatal(err)
					}
				}
				if state != "committed-cancel" {
					testGit(t, e, linked, "symbolic-ref", "HEAD", "refs/heads/topic")
				}
				cancel()
				return context.Canceled
			})
			if state == "committed-cancel" {
				if writes != 1 || err != nil {
					t.Fatalf("confirmed deletion: writes=%d, err=%v", writes, err)
				}
				if _, err := testGitErr(e, repo, "show-ref", "--verify", "--quiet", "refs/heads/topic"); err == nil {
					t.Fatal("confirmed deletion left the branch present")
				}
				return
			}
			if writes != 2 {
				t.Fatalf("expected to attempt recovery after the delete error, writes=%d, err=%v", writes, err)
			}
			if state == "ref-survived" && !errors.Is(err, context.Canceled) {
				t.Fatalf("existing reference should retain the initial error: %v", err)
			}
			if state == "view-unavailable" && (err == nil || !strings.Contains(err.Error(), "restored")) {
				t.Fatalf("reference should be recovered despite the missing view: %v", err)
			}
			if got := strings.TrimSpace(testGit(t, e, repo, "rev-parse", "refs/heads/topic")); got != hash {
				t.Fatalf("topic = %s, want %s", got, hash)
			}
		})
	}
}

func TestGitViewWorktreeRemoveWarnsWhenBranchStateUnknown(t *testing.T) {
	e, repo, _ := gitViewFixture(t)
	root := gitViewRoot(e)
	made, err := createManagedWorktree(t.Context(), e, repo, worktreeCreateOptions{Name: "topic"})
	if err != nil {
		t.Fatal(err)
	}
	unavailable := t.TempDir()
	removed, err := removeManagedWorktree(t.Context(), e, repo, made.Path, worktreeRemoveOptions{
		ViewRoot: root, Force: true, DeleteBranch: true,
		BranchExec: func(ctx context.Context, dir string, args []string) error {
			if err := runWorktreeGitCLI(ctx, e, "git", dir, args...); err != nil {
				return err
			}
			if err := os.Remove(root); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(unavailable, root); err != nil {
				t.Fatal(err)
			}
			return context.Canceled
		},
	})
	if err != nil || removed.Path != made.Path || removed.BranchDeleted ||
		!strings.Contains(removed.Warning, "state needs verification") || strings.Contains(removed.Warning, "was not deleted") {
		t.Fatalf("uncertain deletion report = %+v, err = %v", removed, err)
	}
}
