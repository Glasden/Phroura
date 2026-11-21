package helper

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path"
	"reflect"
	"strings"
	"testing"

	"phroura/internal/proto"
)

func worktreeCLITestEnv(t *testing.T) (Env, string) {
	t.Helper()
	e, repo, _ := worktreeFixture(t)
	e.Getwd = func() (string, error) { return repo, nil }
	return e, repo
}

func TestWorktreeCLIHelpAndUsage(t *testing.T) {
	e, repo := worktreeCLITestEnv(t)
	for _, args := range [][]string{
		{"worktree", "--help"},
		{"worktree", "-h"},
		{"worktree", "help"},
		{"worktree", "create", "--help"},
		{"worktree", "list", "--help"},
		{"worktree", "remove", "--help"},
		{"worktree", "path", "--help"},
	} {
		code, out, stderr := runCLI(t, e, args...)
		if code != 0 || out == "" || stderr != "" {
			t.Fatalf("%v: code=%d out=%q stderr=%q", args, code, out, stderr)
		}
	}
	for _, args := range [][]string{
		{"worktree"},
		{"worktree", "unknown"},
		{"worktree", "create"},
		{"worktree", "create", "../bad"},
		{"worktree", "create", "a", "--detach", "--branch", "b"},
		{"worktree", "create", "a", "--branch", "bad..branch"},
		{"worktree", "create", "a", "--base", "-n1"},
		{"worktree", "list", "extra"},
		{"worktree", "remove"},
		{"worktree", "path"},
		{"worktree", "path", "../bad"},
	} {
		code, _, _ := runCLI(t, e, args...)
		if code != proto.ExitUsage {
			t.Errorf("%v: code=%d want %d", args, code, proto.ExitUsage)
		}
	}
	_ = repo
}

func TestWorktreeCLICreateExcludeAndNoNesting(t *testing.T) {
	e, repo := worktreeCLITestEnv(t)
	code, out, stderr := runCLI(t, e, "worktree", "create", "auth", "--json")
	if code != 0 {
		t.Fatalf("create failed: %d %s %s", code, out, stderr)
	}
	var created worktreeCreateResult
	if err := json.Unmarshal([]byte(out), &created); err != nil {
		t.Fatal(err)
	}
	wantPath := path.Join(repo, ".phroura/worktrees/auth")
	if created.Path != wantPath || created.Branch != "wt/auth" || created.Reused || created.Head == "" {
		t.Fatalf("created=%+v", created)
	}
	excludeData, err := os.ReadFile(path.Join(repo, ".git/info/exclude"))
	if err != nil || !strings.Contains(string(excludeData), "/.phroura/\n") {
		t.Fatalf("exclude=%q err=%v", excludeData, err)
	}
	// Ensure main repository stays clean (not dirtied by .phroura/).
	if st := strings.TrimSpace(testGit(t, e, repo, "status", "--porcelain")); st != "" {
		t.Fatalf("main repo dirtied: %q", st)
	}
	// Calling create from inside the child worktree must still anchor under mainRoot, never nested.
	childEnv := e
	childEnv.Getwd = func() (string, error) { return wantPath, nil }
	code, out, stderr = runCLI(t, childEnv, "worktree", "create", "sub")
	if code != 0 || strings.TrimSpace(out) != path.Join(repo, ".phroura/worktrees/sub") {
		t.Fatalf("create from child: %d %q %q", code, out, stderr)
	}
	// Duplicate without --reuse fails with exit 1; --reuse succeeds and reports reused=true.
	if code, _, _ = runCLI(t, e, "worktree", "create", "auth"); code != 1 {
		t.Fatalf("duplicate without reuse: %d", code)
	}
	code, out, stderr = runCLI(t, e, "worktree", "create", "auth", "--reuse", "--json")
	if code != 0 {
		t.Fatalf("reuse failed: %d %s %s", code, out, stderr)
	}
	var reused worktreeCreateResult
	if err := json.Unmarshal([]byte(out), &reused); err != nil || !reused.Reused || reused.Path != wantPath {
		t.Fatalf("reused=%+v err=%v", reused, err)
	}
	// Detached worktree and custom branch work too.
	code, out, stderr = runCLI(t, e, "worktree", "create", "det", "--detach", "--json")
	if code != 0 {
		t.Fatalf("detach failed: %d %s %s", code, out, stderr)
	}
	var det worktreeCreateResult
	if err := json.Unmarshal([]byte(out), &det); err != nil || det.Branch != "" {
		t.Fatalf("det=%+v err=%v", det, err)
	}
	// path command finds existing and returns exit 6 for missing.
	code, out, _ = runCLI(t, e, "worktree", "path", "auth")
	if code != 0 || strings.TrimSpace(out) != wantPath {
		t.Fatalf("path=%d %q", code, out)
	}
	if code, _, _ = runCLI(t, e, "worktree", "path", "missing"); code != proto.ExitNotFound {
		t.Fatalf("missing path=%d", code)
	}
}

func TestWorktreeExcludeSymlinkAndIdempotence(t *testing.T) {
	_, repo := worktreeCLITestEnv(t)
	common := path.Join(repo, ".git")
	if err := ensurePhrouraGitExclude(common); err != nil {
		t.Fatal(err)
	}
	first, _ := os.ReadFile(path.Join(common, "info/exclude"))
	if err := ensurePhrouraGitExclude(common); err != nil {
		t.Fatal(err)
	}
	second, _ := os.ReadFile(path.Join(common, "info/exclude"))
	if string(first) != string(second) {
		t.Fatalf("exclude changed on second call: %q != %q", first, second)
	}
	// Symlink info/exclude must be rejected.
	target := path.Join(t.TempDir(), "target")
	writeTestFile(t, target, "keep")
	_ = os.Remove(path.Join(common, "info/exclude"))
	if err := os.Symlink(target, path.Join(common, "info/exclude")); err != nil {
		t.Fatal(err)
	}
	if err := ensurePhrouraGitExclude(common); err == nil {
		t.Fatal("expected symlink info/exclude to fail")
	}
	if got, _ := os.ReadFile(target); string(got) != "keep" {
		t.Fatalf("symlink target modified: %q", got)
	}
}

func TestWorktreeCLIListAndTmuxSessionAttribution(t *testing.T) {
	tmux, runner, home := privateTmux(t, "/bin/sh")
	e, repo, _ := worktreeFixture(t)
	e.LookPath = exec.LookPath
	e.HomeDir = tmux.HomeDir
	e.Getenv = mapEnv(map[string]string{
		"HOME": home,
		"TMUX": fmt.Sprintf("%s,%d,0", runner.socket, os.Getpid()),
	})
	e.Getwd = func() (string, error) { return repo, nil }

	code, out, stderr := runCLI(t, e, "worktree", "create", "feat")
	if code != 0 {
		t.Fatalf("create: %d %s %s", code, out, stderr)
	}
	featPath := strings.TrimSpace(out)
	// Add a commit in feat so baseAhead == 1.
	writeTestFile(t, path.Join(featPath, "feat.txt"), "feature\n")
	testGit(t, e, featPath, "add", "--", "feat.txt")
	testGit(t, e, featPath, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-m", "feat work")

	mustTmux(t, runner, "new-session", "-d", "-s", "ph-main", "-c", repo)
	mustTmux(t, runner, "new-session", "-d", "-s", "ph-feat", "-c", featPath)

	code, out, stderr = runCLI(t, e, "worktree", "list", "--json")
	if code != 0 {
		t.Fatalf("list: %d %s %s", code, out, stderr)
	}
	var listed worktreeListResult
	if err := json.Unmarshal([]byte(out), &listed); err != nil {
		t.Fatal(err)
	}
	if listed.Main != repo || listed.DefaultBranch != "main" || len(listed.Worktrees) != 2 {
		t.Fatalf("listed=%+v", listed)
	}
	byPath := map[string]worktreeListItem{}
	for _, item := range listed.Worktrees {
		byPath[item.Path] = item
	}
	if !reflect.DeepEqual(byPath[repo].Sessions, []string{"ph-main"}) {
		t.Fatalf("main sessions=%+v (feat must not leak onto main)", byPath[repo].Sessions)
	}
	featItem := byPath[featPath]
	if !reflect.DeepEqual(featItem.Sessions, []string{"ph-feat"}) || featItem.Base != "main" || featItem.BaseAhead == nil || *featItem.BaseAhead != 1 {
		t.Fatalf("feat item=%+v", featItem)
	}
	// Human-readable output also includes session and ahead info.
	code, textOut, _ := runCLI(t, e, "worktree", "list")
	if code != 0 || !strings.Contains(textOut, "ph-feat") || !strings.Contains(textOut, "ahead 1 of main") {
		t.Fatalf("text list=%d %q", code, textOut)
	}
}

func TestWorktreeCLIRemoveSafetyAndCleanup(t *testing.T) {
	tmux, runner, home := privateTmux(t, "/bin/sh")
	e, repo, _ := worktreeFixture(t)
	e.LookPath = exec.LookPath
	e.HomeDir = tmux.HomeDir
	e.Getenv = mapEnv(map[string]string{"HOME": home, "TMUX": fmt.Sprintf("%s,%d,0", runner.socket, os.Getpid())})
	e.Getwd = func() (string, error) { return repo, nil }

	// Cannot remove main or missing.
	if code, _, _ := runCLI(t, e, "worktree", "remove", repo); code != 1 {
		t.Fatalf("remove main=%d want 1", code)
	}
	if code, _, _ := runCLI(t, e, "worktree", "remove", "missing"); code != proto.ExitNotFound {
		t.Fatalf("remove missing=%d want 6", code)
	}

	code, out, _ := runCLI(t, e, "worktree", "create", "feat")
	if code != 0 {
		t.Fatal(code)
	}
	featPath := strings.TrimSpace(out)

	// Active tmux session blocks safe remove.
	mustTmux(t, runner, "new-session", "-d", "-s", "ph-feat", "-c", featPath)
	if code, _, stderr := runCLI(t, e, "worktree", "remove", "feat"); code != 1 || !strings.Contains(stderr, "busy:") {
		t.Fatalf("expected busy rejection: %d %s", code, stderr)
	}
	mustTmux(t, runner, "kill-session", "-t", "=ph-feat")

	// Dirty worktree blocks safe remove.
	writeTestFile(t, path.Join(featPath, "dirty.txt"), "dirty\n")
	if code, _, stderr := runCLI(t, e, "worktree", "remove", "feat"); code != 1 || !strings.Contains(stderr, "dirty:") {
		t.Fatalf("expected dirty rejection: %d %s", code, stderr)
	}

	// Commit it: unmerged and unpushed commit blocks safe remove.
	testGit(t, e, featPath, "add", "--", "dirty.txt")
	testGit(t, e, featPath, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-m", "unmerged")
	if code, _, stderr := runCLI(t, e, "worktree", "remove", "feat"); code != 1 || !strings.Contains(stderr, "unmerged:") {
		t.Fatalf("expected unmerged rejection: %d %s", code, stderr)
	}

	// Pushing to a remote ref makes it safe to remove without --force, or merging into main.
	testGit(t, e, repo, "merge", "--ff-only", "wt/feat")
	code, out, stderr := runCLI(t, e, "worktree", "remove", "feat", "--delete-branch", "--json")
	if code != 0 {
		t.Fatalf("clean merged remove failed: %d %s %s", code, out, stderr)
	}
	var removed worktreeRemoveResult
	if err := json.Unmarshal([]byte(out), &removed); err != nil || !removed.BranchDeleted || removed.Branch != "wt/feat" {
		t.Fatalf("removed=%+v err=%v", removed, err)
	}
	if _, err := os.Stat(path.Join(repo, ".phroura")); !os.IsNotExist(err) {
		t.Fatalf("expected empty .phroura dir to be cleaned up, stat=%v", err)
	}

	// Force remove works even with dirty + unmerged changes.
	code, out, _ = runCLI(t, e, "worktree", "create", "forcewt")
	if code != 0 {
		t.Fatal(code)
	}
	forcePath := strings.TrimSpace(out)
	writeTestFile(t, path.Join(forcePath, "edit"), "dirty\n")
	if code, _, stderr = runCLI(t, e, "worktree", "remove", "forcewt", "--force", "--delete-branch"); code != 0 {
		t.Fatalf("force remove failed: %d %s", code, stderr)
	}
}

func TestWorktreeSecurityAndEdgeCases(t *testing.T) {
	t.Run("symlinked phroura dirs rejected on create and reuse", func(t *testing.T) {
		e, repo := worktreeCLITestEnv(t)
		outside := t.TempDir()
		if err := os.Symlink(outside, path.Join(repo, ".phroura")); err != nil {
			t.Fatal(err)
		}
		if code, _, _ := runCLI(t, e, "worktree", "create", "auth"); code == 0 {
			t.Fatal("expected symlinked .phroura to fail create")
		}
		if entries, err := os.ReadDir(outside); err != nil || len(entries) != 0 {
			t.Fatalf("outside dir mutated via symlink: entries=%v err=%v", entries, err)
		}
		_ = os.Remove(path.Join(repo, ".phroura"))
		if err := os.MkdirAll(path.Join(repo, ".phroura"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, path.Join(repo, ".phroura/worktrees")); err != nil {
			t.Fatal(err)
		}
		if code, _, _ := runCLI(t, e, "worktree", "create", "auth"); code == 0 {
			t.Fatal("expected symlinked .phroura/worktrees to fail create")
		}
		if code, _, _ := runCLI(t, e, "worktree", "create", "auth", "--reuse"); code == 0 {
			t.Fatal("expected symlinked .phroura/worktrees to fail reuse")
		}
	})

	t.Run("external remove preserves regular file .phroura", func(t *testing.T) {
		e, repo := worktreeCLITestEnv(t)
		phFile := path.Join(repo, ".phroura")
		writeTestFile(t, phFile, "keep-regular\n")
		extPath := path.Join(t.TempDir(), "ext-wt")
		testGit(t, e, repo, "worktree", "add", "-b", "ext-branch", extPath)
		if code, _, stderr := runCLI(t, e, "worktree", "remove", extPath, "--force", "--delete-branch"); code != 0 {
			t.Fatalf("external remove failed: %d %s", code, stderr)
		}
		if got, err := os.ReadFile(phFile); err != nil || string(got) != "keep-regular\n" {
			t.Fatalf("regular .phroura file damaged: %q err=%v", got, err)
		}
	})

	t.Run("exclude negation and trailing unescaped spaces", func(t *testing.T) {
		_, repo := worktreeCLITestEnv(t)
		common := path.Join(repo, ".git")
		excludePath := path.Join(common, "info/exclude")
		writeTestFile(t, excludePath, "/.phroura/\n!/.phroura/\n")
		if err := ensurePhrouraGitExclude(common); err != nil {
			t.Fatal(err)
		}
		got, _ := os.ReadFile(excludePath)
		if !gitExcludeIgnoresPhroura(got) || strings.Count(string(got), "/.phroura/") < 3 {
			t.Fatalf("expected /.phroura/ appended after negation, got %q", got)
		}

		writeTestFile(t, excludePath, "/.phroura/   \n")
		if err := ensurePhrouraGitExclude(common); err != nil {
			t.Fatal(err)
		}
		got, _ = os.ReadFile(excludePath)
		if string(got) != "/.phroura/   \n" {
			t.Fatalf("trailing unescaped space rule should satisfy idempotence, got %q", got)
		}
	})

	t.Run("non-origin remote protection and local origin/main shadow", func(t *testing.T) {
		e, repo := worktreeCLITestEnv(t)
		bare := path.Join(t.TempDir(), "upstream.git")
		testGit(t, e, t.TempDir(), "init", "--bare", bare)
		testGit(t, e, repo, "branch", "-M", "trunk")
		testGit(t, e, repo, "remote", "add", "upstream", bare)
		testGit(t, e, repo, "push", "-u", "upstream", "trunk")
		testGit(t, e, repo, "remote", "set-head", "upstream", "trunk")
		testGit(t, e, repo, "checkout", "-b", "release")

		extTrunk := path.Join(t.TempDir(), "wt-trunk")
		testGit(t, e, repo, "worktree", "add", extTrunk, "trunk")
		code, out, stderr := runCLI(t, e, "worktree", "remove", extTrunk, "--force", "--delete-branch", "--json")
		if code != 0 {
			t.Fatalf("remove failed: %d %s %s", code, out, stderr)
		}
		var rem worktreeRemoveResult
		if err := json.Unmarshal([]byte(out), &rem); err != nil || rem.BranchDeleted {
			t.Fatalf("protected upstream/trunk local branch was deleted: %+v err=%v", rem, err)
		}
		if strings.TrimSpace(testGit(t, e, repo, "branch", "--list", "trunk")) == "" {
			t.Fatal("local branch trunk should still exist")
		}

		// Local branch named "origin/main" must not shadow refs/remotes/origin/main.
		testGit(t, e, repo, "remote", "rename", "upstream", "origin")
		testGit(t, e, repo, "update-ref", "refs/remotes/origin/main", testGit(t, e, repo, "rev-parse", "trunk")[:40])
		testGit(t, e, repo, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
		testGit(t, e, repo, "branch", "origin/main", "release")
		g, err := newGitRunner(e, repo)
		if err != nil {
			t.Fatal(err)
		}
		def := resolveWorktreeDefaultRef(t.Context(), g)
		if !def.isRemote || def.fullRef != "refs/remotes/origin/main" || def.shortName != "main" {
			t.Fatalf("default ref shadowed: %+v", def)
		}
	})

	t.Run("missing managed name does not match external branch and rejects ..", func(t *testing.T) {
		e, repo := worktreeCLITestEnv(t)
		extAuth := path.Join(t.TempDir(), "release-checkout")
		testGit(t, e, repo, "worktree", "add", "-b", "auth", extAuth)
		if code, _, _ := runCLI(t, e, "worktree", "remove", "auth"); code != proto.ExitNotFound {
			t.Fatalf("expected not found for missing managed name matching external branch, got %d", code)
		}
		if _, err := os.Stat(extAuth); err != nil {
			t.Fatalf("external checkout was touched: %v", err)
		}
		if code, _, _ := runCLI(t, e, "worktree", "remove", "../linked"); code != proto.ExitUsage {
			t.Fatalf("expected usage error for ../linked, got %d", code)
		}
	})

	t.Run("failed git CLI output does not leak secrets to stderr", func(t *testing.T) {
		e, _ := worktreeCLITestEnv(t)
		realGit, err := exec.LookPath("git")
		if err != nil {
			t.Fatal(err)
		}
		fakeGit := path.Join(t.TempDir(), "git")
		script := fmt.Sprintf("#!/bin/sh\nif [ \"$1\" = \"--no-pager\" ] && echo \"$*\" | grep -q \"worktree add\"; then\n  echo \"STDOUT_SECRET_ABC\"\n  echo \"STDERR_SECRET_XYZ\" >&2\n  exit 1\nfi\nexec %q \"$@\"\n", realGit)
		if err := os.WriteFile(fakeGit, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		e.LookPath = func(file string) (string, error) {
			if file == "git" {
				return fakeGit, nil
			}
			return exec.LookPath(file)
		}
		code, out, stderr := runCLI(t, e, "worktree", "create", "failme")
		if code == 0 {
			t.Fatal("expected worktree create to fail")
		}
		if strings.Contains(out+stderr, "STDOUT_SECRET_ABC") || strings.Contains(out+stderr, "STDERR_SECRET_XYZ") {
			t.Fatalf("git subprocess output leaked: out=%q stderr=%q", out, stderr)
		}
	})

	t.Run("leaf symlink under managed dir rejected and parent swap pinned", func(t *testing.T) {
		e, repo := worktreeCLITestEnv(t)
		extPath := path.Join(t.TempDir(), "ext-wt")
		testGit(t, e, repo, "worktree", "add", "-b", "ext-br", extPath)
		if err := os.MkdirAll(path.Join(repo, ".phroura/worktrees"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(extPath, path.Join(repo, ".phroura/worktrees/auth")); err != nil {
			t.Fatal(err)
		}
		if code, _, _ := runCLI(t, e, "worktree", "path", "auth"); code == 0 {
			t.Fatal("worktree path followed leaf symlink to external worktree")
		}
		if code, _, _ := runCLI(t, e, "worktree", "remove", "auth", "--force"); code == 0 {
			t.Fatal("worktree remove followed leaf symlink to external worktree")
		}
		if code, _, _ := runCLI(t, e, "worktree", "create", "auth", "--reuse"); code == 0 {
			t.Fatal("worktree create --reuse followed leaf symlink to external worktree")
		}
		if _, err := os.Stat(extPath); err != nil {
			t.Fatalf("external worktree damaged: %v", err)
		}

		// Simulate swapping .phroura -> outside between opening wtRoot/wtFile and running git.
		_ = os.RemoveAll(path.Join(repo, ".phroura"))
		outside := t.TempDir()
		swapped := false
		_, err := createManagedWorktree(t.Context(), e, repo, worktreeCreateOptions{
			Name: "pinned",
			CustomExec: func(repoDir string, argv []string) error {
				if !swapped {
					swapped = true
					_ = os.Rename(path.Join(repo, ".phroura"), path.Join(t.TempDir(), "moved"))
					_ = os.Symlink(outside, path.Join(repo, ".phroura"))
				}
				return runWorktreeGitCLI(t.Context(), e, "git", repoDir, argv...)
			},
		})
		if err == nil {
			t.Fatal("expected parent swap during create to fail")
		}
		if entries, err := os.ReadDir(outside); err != nil || len(entries) != 0 {
			t.Fatalf("pinned create wrote outside swapped symlink: entries=%v err=%v", entries, err)
		}
	})

	t.Run("exclude wildcard negation and strict head rev-parse failure", func(t *testing.T) {
		e, repo := worktreeCLITestEnv(t)
		common := path.Join(repo, ".git")
		excludePath := path.Join(common, "info/exclude")
		writeTestFile(t, excludePath, "/.phroura/\n!/.ph*/\n# keep-user-rule\n")
		if err := ensurePhrouraGitExclude(common); err != nil {
			t.Fatal(err)
		}
		got, _ := os.ReadFile(excludePath)
		if !gitExcludeIgnoresPhroura(got) || !strings.Contains(string(got), "# keep-user-rule\n") || !strings.HasSuffix(string(got), "/.phroura/\n") {
			t.Fatalf("unexpected exclude after wildcard negation: %q", got)
		}

		// Known non-empty HEAD with failing rev-parse must error instead of reporting 0 unmerged commits.
		failingRunner := gitRunner{executable: "/nonexistent/git", repo: repo, env: e}
		if _, err := worktreeUnmergedCommits(t.Context(), failingRunner, "0123456789abcdef", "", "", ""); err == nil {
			t.Fatal("expected worktreeUnmergedCommits error when knownHead != \"\" and rev-parse fails")
		}
	})
}
