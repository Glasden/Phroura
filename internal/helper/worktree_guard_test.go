package helper

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path"
	"slices"
	"strings"
	"testing"
	"time"

	"phroura/internal/proto"
)

// A .git between the managed directory and the main worktree must not
// receive the registration: git is bound to the resolved common directory.
func TestWorktreeCreateBindsResolvedRepository(t *testing.T) {
	e, repo, _ := worktreeFixture(t)
	inner := path.Join(repo, ".phroura")
	testGit(t, e, repo, "clone", "-q", "--no-checkout", repo, inner)
	res, err := createManagedWorktree(t.Context(), e, repo, worktreeCreateOptions{Name: "auth"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(testGit(t, e, repo, "worktree", "list", "--porcelain"), "worktree "+res.Path+"\n") {
		t.Fatalf("outer repository does not list %s", res.Path)
	}
	if strings.Contains(testGit(t, e, inner, "worktree", "list", "--porcelain"), res.Path) {
		t.Fatal("inner repository received the registration")
	}
	common := strings.TrimSpace(testGit(t, e, res.Path, "rev-parse", "--path-format=absolute", "--git-common-dir"))
	if canonicalWorktreePath(common) != canonicalWorktreePath(path.Join(repo, ".git")) {
		t.Fatalf("common dir = %s", common)
	}
}

func TestWorktreeRemoveKeepsBranchUsedElsewhere(t *testing.T) {
	e, repo, _ := worktreeFixture(t)
	res, err := createManagedWorktree(t.Context(), e, repo, worktreeCreateOptions{Name: "review"})
	if err != nil {
		t.Fatal(err)
	}
	other := path.Join(t.TempDir(), "other")
	testGit(t, e, repo, "worktree", "add", "-q", "--force", other, res.Branch)
	var ran [][]string
	removed, err := removeManagedWorktree(t.Context(), e, repo, res.Path, worktreeRemoveOptions{
		DeleteBranch:   true,
		IgnoreSessions: true,
		BranchExec: func(ctx context.Context, dir string, argv []string) error {
			ran = append(ran, argv)
			return runWorktreeGitCLI(ctx, e, "git", dir, argv...)
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if removed.BranchDeleted || !strings.Contains(removed.Warning, "checked out in another worktree") || len(ran) != 0 {
		t.Fatalf("removed=%+v ran=%q", removed, ran)
	}
	testGit(t, e, repo, "rev-parse", "--verify", "refs/heads/"+res.Branch)
}

func TestWorktreeBranchInUseStates(t *testing.T) {
	e, repo, _ := worktreeFixture(t)
	g, err := newGitRunner(e, repo)
	if err != nil {
		t.Fatal(err)
	}
	common := path.Join(repo, ".git")
	for name, state := range map[string]struct{ file, value string }{
		"a": {"rebase-merge/head-name", "refs/heads/feat"},
		"b": {"rebase-apply/head-name", "refs/heads/patch"},
		"d": {"BISECT_START", "hunt"},
	} {
		linked := path.Join(t.TempDir(), name)
		testGit(t, e, repo, "worktree", "add", "-q", "--detach", linked)
		admin := strings.TrimSpace(testGit(t, e, linked, "rev-parse", "--absolute-git-dir"))
		writeTestFile(t, path.Join(admin, state.file), state.value+"\n")
	}
	topic := path.Join(t.TempDir(), "topic")
	testGit(t, e, repo, "worktree", "add", "-q", "-b", "topic", topic)
	for branch, want := range map[string]bool{"main": true, "feat": true, "patch": true, "topic": true, "hunt": true, "free": false} {
		got, err := worktreeBranchInUse(t.Context(), g, common, branch)
		if err != nil || got != want {
			t.Errorf("%s: in use=%v err=%v, want %v", branch, got, err, want)
		}
	}
	admin := strings.TrimSpace(testGit(t, e, topic, "rev-parse", "--absolute-git-dir"))
	head := path.Join(admin, "HEAD")
	if err := os.Remove(head); err != nil {
		t.Fatal(err)
	}
	if used, err := worktreeBranchInUse(t.Context(), g, common, "free"); !used || err == nil {
		t.Errorf("missing HEAD: in use=%v err=%v", used, err)
	}
	writeTestFile(t, head, "0123456789abc\n")
	if used, err := worktreeBranchInUse(t.Context(), g, common, "free"); !used || err == nil {
		t.Errorf("truncated HEAD: in use=%v err=%v", used, err)
	}
}

// A registration Git reaches through a symlink still counts: a rebase of
// "sym" recorded there must not leave the branch looking free.
func TestWorktreeBranchInUseSymlinkedRegistration(t *testing.T) {
	e, repo, _ := worktreeFixture(t)
	g, err := newGitRunner(e, repo)
	if err != nil {
		t.Fatal(err)
	}
	common := path.Join(repo, ".git")
	testGit(t, e, repo, "branch", "sym")
	linked := path.Join(t.TempDir(), "linked")
	testGit(t, e, repo, "worktree", "add", "-q", "--detach", linked)
	admin := strings.TrimSpace(testGit(t, e, linked, "rev-parse", "--absolute-git-dir"))
	writeTestFile(t, path.Join(admin, "rebase-merge/head-name"), "refs/heads/sym\n")
	moved := path.Join(t.TempDir(), "admin")
	if err := os.Rename(admin, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(moved, admin); err != nil {
		t.Fatal(err)
	}
	if used, err := worktreeBranchInUse(t.Context(), g, common, "sym"); !used {
		t.Fatalf("symlinked registration: in use=%v err=%v", used, err)
	}
}

// With no commit there is no hash to bind, so the branch is never deleted by
// name: a ref created after the check survives.
func TestWorktreeRemoveUnbornBranchNotDeletedByName(t *testing.T) {
	e, repo, head := worktreeFixture(t)
	res, err := createManagedWorktree(t.Context(), e, repo, worktreeCreateOptions{Name: "empty"})
	if err != nil {
		t.Fatal(err)
	}
	testGit(t, e, res.Path, "checkout", "-q", "--orphan", "wt/unborn")
	var ran [][]string
	exec := func(dir string, argv []string) error {
		ran = append(ran, argv)
		if err := runWorktreeGitCLI(t.Context(), e, "git", dir, argv...); err != nil {
			return err
		}
		if len(argv) > 2 && argv[1] == "worktree" && argv[2] == "remove" {
			testGit(t, e, repo, "update-ref", "refs/heads/wt/unborn", head)
		}
		return nil
	}
	removed, err := removeManagedWorktree(t.Context(), e, repo, res.Path, worktreeRemoveOptions{Force: true, DeleteBranch: true, CustomExec: exec, BranchExec: func(_ context.Context, dir string, argv []string) error { return exec(dir, argv) }})
	if err != nil {
		t.Fatal(err)
	}
	if removed.BranchDeleted || len(ran) != 1 {
		t.Fatalf("removed=%+v ran=%q", removed, ran)
	}
	if got := strings.TrimSpace(testGit(t, e, repo, "rev-parse", "refs/heads/wt/unborn")); got != head {
		t.Fatalf("ref created after the check was lost: %q", got)
	}
}

func TestWorktreeExcludeHardLinkAndClassNegation(t *testing.T) {
	e, repo := worktreeCLITestEnv(t)
	common := path.Join(repo, ".git")
	exclude := path.Join(common, "info/exclude")
	_ = os.Remove(exclude)
	if err := os.Link(path.Join(repo, ".gitignore"), exclude); err != nil {
		t.Fatal(err)
	}
	if err := ensurePhrouraGitExclude(common); err != nil {
		t.Fatalf("hard-linked exclude: %v", err)
	}
	if got, _ := os.ReadFile(path.Join(repo, ".gitignore")); string(got) != "ignored\n" {
		t.Fatalf(".gitignore changed: %q", got)
	}
	if got, _ := os.ReadFile(exclude); string(got) != "ignored\n/.phroura/\n" {
		t.Fatalf("exclude = %q", got)
	}

	_ = os.Remove(exclude)
	writeTestFile(t, exclude, "/.phroura/\n!/[[:punct:]]phroura/\n")
	writeTestFile(t, path.Join(repo, ".phroura/x"), "")
	g, err := newGitRunner(e, repo)
	if err != nil {
		t.Fatal(err)
	}
	ignored := func() bool {
		// check-ignore refuses the runner's --literal-pathspecs.
		_, err := g.runCommand(t.Context(), "-C", repo, "check-ignore", "-q", ".phroura/x")
		return err == nil
	}
	if ignored() {
		t.Fatal("fixture: git should honor the class negation")
	}
	if err := ensurePhrouraGitExclude(common); err != nil {
		t.Fatal(err)
	}
	if !ignored() {
		got, _ := os.ReadFile(exclude)
		t.Fatalf(".phroura is not ignored after ensure: %q", got)
	}
}

func worktreeFakeGit(t *testing.T, body string) string {
	t.Helper()
	exe := path.Join(t.TempDir(), "git")
	writeTestFile(t, exe, "#!/bin/sh\n"+body)
	if err := os.Chmod(exe, 0o755); err != nil {
		t.Fatal(err)
	}
	return exe
}

// A hook child holding stderr must not keep the CLI past its deadline.
func TestWorktreeGitCLIBoundsInheritedPipes(t *testing.T) {
	e := testMethodEnv(t)
	exe := worktreeFakeGit(t, "sleep 5 &\nexit 0\n")
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	err := runWorktreeGitCLI(ctx, e, exe, t.TempDir(), "worktree", "add")
	if err != nil || time.Since(start) > 3*time.Second {
		t.Fatalf("err=%v elapsed=%s", err, time.Since(start))
	}
}

// Cancellation that arrives after git exited by itself keeps its status.
func TestGitWriteProcessKeepsExitAfterLateCancel(t *testing.T) {
	exe := worktreeFakeGit(t, "echo done\nsleep 3 &\nexit 0\n")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() {
		time.Sleep(300 * time.Millisecond)
		cancel()
	}()
	var out bytes.Buffer
	code, ran, err := gitWriteProcess(ctx, exe, t.TempDir(), os.Environ(), []string{"worktree", "remove"}, "", &out)
	if code != 0 || !ran || err != nil {
		t.Fatalf("code=%d ran=%v err=%v", code, ran, err)
	}
	if !strings.Contains(out.String(), "done") {
		t.Fatalf("output=%q", out.String())
	}
}

func TestPathInWorktree(t *testing.T) {
	for _, tc := range []struct {
		dir, wt string
		want    bool
	}{
		{"/r/.phroura/worktrees/auth", "/r/.phroura/worktrees/auth", true},
		{"/r/.phroura/worktrees/auth/src", "/r/.phroura/worktrees/auth", true},
		{"/r/.phroura/worktrees/auth-2", "/r/.phroura/worktrees/auth", false},
		{"/r", "/r/.phroura/worktrees/auth", false},
		{"", "/r", false},
	} {
		if got := pathInWorktree(tc.dir, tc.wt); got != tc.want {
			t.Errorf("pathInWorktree(%q, %q) = %v", tc.dir, tc.wt, got)
		}
	}
}

// The rollback removes the worktree only while it holds the claims lock and
// no other user works in it or below it; it always releases the lock.
func TestWorktreeRollbackNeedsLockAndNoSubdirUsers(t *testing.T) {
	delegateCLIFast(t)
	oldWait := worktreeClaimLockWait
	worktreeClaimLockWait = 100 * time.Millisecond
	t.Cleanup(func() { worktreeClaimLockWait = oldWait })
	e := delegateCLIEnv(t)
	e.LookPath = exec.LookPath
	e.ProcRoot = "/proc" // claims name live processes
	_, repo, _ := worktreeFixture(t)
	res, err := createManagedWorktree(t.Context(), e, repo, worktreeCreateOptions{Name: "rb", PickFreeBranch: true})
	if err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	c := &cli{env: e, stderr: &syncWriter{w: &stderr}}
	dirInfo, err := os.Lstat(path.Join(res.Path, ".git"))
	if err != nil {
		t.Fatal(err)
	}
	rb := &createdWorktreeRollback{repoCWD: repo, wtPath: res.Path, initialBranch: res.Branch, initialHead: res.Head, createdBranch: res.CreatedBranch, createdHash: res.CreatedHash, dotGit: dirInfo, claimID: "self"}
	root, err := openWorktreeClaims(e, true)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()

	unlock, err := acquireWorktreeClaimLock(root)
	if err != nil {
		t.Fatal(err)
	}
	c.rollbackManagedWorktree(rb, nil)
	unlock()
	if _, err := os.Stat(res.Path); err != nil || !strings.Contains(stderr.String(), "kept worktree") {
		t.Fatalf("rollback without the lock: stat=%v stderr=%q", err, stderr.String())
	}

	other := &cli{env: e, stderr: &syncWriter{w: &bytes.Buffer{}}}
	id, err := other.writeWorktreeClaim(root, 0, path.Join(res.Path, "src"))
	if err != nil {
		t.Fatal(err)
	}
	c.rollbackManagedWorktree(rb, nil)
	if _, err := os.Stat(res.Path); err != nil {
		t.Fatalf("rollback ignored a user in a subdirectory: %v", err)
	}
	other.releaseWorktreeClaims([]string{id})

	// An ignored file appeared while the approval was pending: keep it.
	writeTestFile(t, path.Join(res.Path, "ignored"), "local\n")
	stderr.Reset()
	c.rollbackManagedWorktree(rb, nil)
	if _, err := os.Stat(path.Join(res.Path, "ignored")); err != nil || !strings.Contains(stderr.String(), "local files") {
		t.Fatalf("rollback with an ignored file: stat=%v stderr=%q", err, stderr.String())
	}
	if err := os.Remove(path.Join(res.Path, "ignored")); err != nil {
		t.Fatal(err)
	}

	c.rollbackManagedWorktree(rb, nil)
	if _, err := os.Stat(res.Path); !os.IsNotExist(err) {
		t.Fatalf("rollback kept an unused worktree: %v", err)
	}
	if _, err := testGitErr(e, repo, "rev-parse", "--verify", "refs/heads/"+res.Branch); err == nil {
		t.Fatal("created branch survived the rollback")
	}
	unlock, err = acquireWorktreeClaimLock(root)
	if err != nil {
		t.Fatalf("rollback left the claims lock held: %v", err)
	}
	unlock()
}

// Reuse checks that the directory at a registered path is still that
// linked worktree of this repository.
func TestWorktreeReuseRejectsReplacedDirectory(t *testing.T) {
	e, repo, _ := worktreeFixture(t)
	res, err := createManagedWorktree(t.Context(), e, repo, worktreeCreateOptions{Name: "auth"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(res.Path, path.Join(t.TempDir(), "moved")); err != nil {
		t.Fatal(err)
	}
	testGit(t, e, t.TempDir(), "init", "-q", res.Path)
	if _, err := createManagedWorktree(t.Context(), e, repo, worktreeCreateOptions{Name: "auth", Reuse: true}); err == nil || !strings.Contains(err.Error(), "does not match") {
		t.Fatalf("reuse of a replaced directory: err=%v", err)
	}
}

// The result names the branch passed to -b, not whatever the worktree has
// checked out when it is read back, so a rollback never deletes another.
func TestWorktreeCreateReportsTheBranchItCreated(t *testing.T) {
	e, repo, head := worktreeFixture(t)
	testGit(t, e, repo, "branch", "release")
	res, err := createManagedWorktree(t.Context(), e, repo, worktreeCreateOptions{Name: "auth", CustomExec: func(dir string, argv []string) error {
		if err := runWorktreeGitCLI(t.Context(), e, "git", dir, argv...); err != nil {
			return err
		}
		testGit(t, e, path.Join(repo, ".phroura/worktrees/auth"), "checkout", "-q", "release")
		return nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Branch != "release" || res.CreatedBranch != "wt/auth" || res.CreatedHash != head {
		t.Fatalf("res=%+v", res)
	}
	e2 := delegateCLIEnv(t)
	e2.LookPath = exec.LookPath
	e2.ProcRoot = "/proc"
	c := &cli{env: e2, stderr: &syncWriter{w: &bytes.Buffer{}}}
	if root, err := openWorktreeClaims(e2, true); err == nil {
		root.Close()
	}
	dirInfo, err := os.Lstat(path.Join(res.Path, ".git"))
	if err != nil {
		t.Fatal(err)
	}
	c.rollbackManagedWorktree(&createdWorktreeRollback{repoCWD: repo, wtPath: res.Path, initialBranch: res.Branch, initialHead: res.Head, createdBranch: res.CreatedBranch, createdHash: res.CreatedHash, dotGit: dirInfo}, nil)
	if _, err := os.Stat(res.Path); !os.IsNotExist(err) {
		t.Fatalf("rollback kept the worktree: %v", err)
	}
	testGit(t, e, repo, "rev-parse", "--verify", "refs/heads/release")
	if _, err := testGitErr(e, repo, "rev-parse", "--verify", "refs/heads/wt/auth"); err == nil {
		t.Fatal("the created branch survived the rollback")
	}
}

func TestWorktreeBranchInUseRestoreAfterCancellation(t *testing.T) {
	// A worktree that checks the branch out between the scan and the delete
	// gets it back.
	e, repo, base := worktreeFixture(t)
	testGit(t, e, repo, "branch", "topic")
	other := path.Join(t.TempDir(), "other")
	testGit(t, e, repo, "worktree", "add", "-q", "--detach", other)
	resolved, err := resolveWorktreeRepo(t.Context(), e, repo)
	if err != nil {
		t.Fatal(err)
	}
	// The job is canceled right after the delete: the branch still comes back.
	ctx, cancel := context.WithCancel(t.Context())
	err = deleteWorktreeBranch(ctx, resolved, "topic", base, func(ctx context.Context, argv []string) error {
		if err := runWorktreeGitCLI(ctx, e, "git", repo, argv...); err != nil {
			return err
		}
		if slices.Contains(argv, "-d") {
			testGit(t, e, other, "symbolic-ref", "HEAD", "refs/heads/topic")
			cancel()
		}
		return nil
	})
	if err == nil || !strings.Contains(err.Error(), "restored") {
		t.Fatalf("err=%v", err)
	}
	if got := strings.TrimSpace(testGit(t, e, repo, "rev-parse", "refs/heads/topic")); got != base {
		t.Fatalf("topic = %q", got)
	}
}

// Records that cannot be read count as users; a pending request's claims
// outlive the command that wrote them until the request is finished.
func TestWorktreeUsersIncompleteRecordsAndPendingClaims(t *testing.T) {
	delegateCLIFast(t)
	e := delegateCLIEnv(t)
	e.ProcRoot = "/proc"
	c := &cli{env: e, stderr: &syncWriter{w: &bytes.Buffer{}}}
	root, err := openWorktreeClaims(e, true)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	wt := "/srv/app/.phroura/worktrees/auth"
	if c.worktreeUsers(root, wt, nil) != "" {
		t.Fatal("no records should mean no users")
	}

	writeTestFile(t, path.Join(e.Getenv("HOME"), ".phroura/spawn/worktree-claims/claim-bad.json"), "{")
	if c.worktreeUsers(root, wt, nil) == "" {
		t.Fatal("an unreadable claim must count as a user")
	}
	if _, err := root.Lstat("claim-bad.json"); err != nil {
		t.Fatalf("unreadable claim was removed: %v", err)
	}
	_ = root.Remove("claim-bad.json")

	metaDir := path.Join(e.Getenv("HOME"), ".phroura/spawn/sp_0123456789abcdef0123456789abcdef")
	writeTestFile(t, path.Join(metaDir, "meta.json"), "{")
	if c.worktreeUsers(root, wt, nil) == "" {
		t.Fatal("an unreadable delegation meta must count as a user")
	}
	if err := os.RemoveAll(metaDir); err != nil {
		t.Fatal(err)
	}

	f := &delegateFlags{}
	if err := c.claimWorktreeDirs(f, []string{wt + "/src"}); err != nil {
		t.Fatal(err)
	}
	c.keepWorktreeClaimsPending(f, "rq_7")
	if !f.claimsKept {
		t.Fatal("claims were not handed to the pending request")
	}
	var cl worktreeClaim
	if !spawnJSON(root, worktreeClaimFilename(f.claimIDs[0]), &cl) || cl.PID != 0 || cl.Pending != "rq_7" {
		t.Fatalf("pending claim = %+v", cl)
	}
	if c.worktreeUsers(root, wt, nil) == "" {
		t.Fatal("a pending claim must count as a user after its command exits")
	}
	c.releasePendingWorktreeClaims("rq_7")
	if c.worktreeUsers(root, wt, nil) != "" {
		t.Fatal("finished request kept its claims")
	}
}

func TestWorktreeCreateRefusesChangedRepository(t *testing.T) {
	e, repo, _ := worktreeFixture(t)
	elsewhere, err := os.Stat(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	_, err = createManagedWorktree(t.Context(), e, repo, worktreeCreateOptions{Name: "auth", ExpectCommon: elsewhere})
	var conflict *worktreeConflictError
	if !errors.As(err, &conflict) || conflict.reason != proto.GitJobChanged {
		t.Fatalf("err=%v", err)
	}
	if _, err := os.Stat(path.Join(repo, ".phroura/worktrees/auth")); !os.IsNotExist(err) {
		t.Fatalf("worktree created for a changed repository: %v", err)
	}
}

func TestWorktreeCreateReportsHookFailureAndIneffectiveExclude(t *testing.T) {
	e, repo, _ := worktreeFixture(t)
	hook := path.Join(repo, ".git/hooks/post-checkout")
	writeTestFile(t, hook, "#!/bin/sh\nexit 1\n")
	if err := os.Chmod(hook, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := createManagedWorktree(t.Context(), e, repo, worktreeCreateOptions{Name: "hooked"}); err == nil || !strings.Contains(err.Error(), "left at "+path.Join(repo, ".phroura/worktrees/hooked")) {
		t.Fatalf("hook failure: err=%v", err)
	}
	if err := os.Remove(hook); err != nil {
		t.Fatal(err)
	}

	writeTestFile(t, path.Join(repo, ".gitignore"), "ignored\n!/.phroura/\n")
	res, err := createManagedWorktree(t.Context(), e, repo, worktreeCreateOptions{Name: "plain"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Warning, "not ignored") {
		t.Fatalf("warning = %q", res.Warning)
	}
}

// A rollback leaves alone a worktree that was removed and made again at the
// same path, same branch and commit, while the approval was pending.
func TestWorktreeRollbackSkipsRecreatedDirectory(t *testing.T) {
	delegateCLIFast(t)
	e := delegateCLIEnv(t)
	e.LookPath = exec.LookPath
	e.ProcRoot = "/proc"
	_, repo, _ := worktreeFixture(t)
	res, err := createManagedWorktree(t.Context(), e, repo, worktreeCreateOptions{Name: "again"})
	if err != nil {
		t.Fatal(err)
	}
	dirInfo, err := os.Lstat(path.Join(res.Path, ".git"))
	if err != nil {
		t.Fatal(err)
	}
	testGit(t, e, repo, "worktree", "remove", res.Path)
	testGit(t, e, repo, "worktree", "add", "-q", res.Path, res.Branch)
	var stderr bytes.Buffer
	c := &cli{env: e, stderr: &syncWriter{w: &stderr}}
	if root, err := openWorktreeClaims(e, true); err == nil {
		root.Close()
	}
	c.rollbackManagedWorktree(&createdWorktreeRollback{repoCWD: repo, wtPath: res.Path, initialBranch: res.Branch, initialHead: res.Head, createdBranch: res.CreatedBranch, createdHash: res.CreatedHash, dotGit: dirInfo}, nil)
	if _, err := os.Stat(res.Path); err != nil || !strings.Contains(stderr.String(), "not the worktree this command created") {
		t.Fatalf("stat=%v stderr=%q", err, stderr.String())
	}
	testGit(t, e, repo, "rev-parse", "--verify", "refs/heads/"+res.Branch)
}

// What fails the check after git created the worktree is reported and kept:
// it is not proven to be what this call made.
func TestWorktreeCreateKeepsUnverifiedDirectory(t *testing.T) {
	e, repo, _ := worktreeFixture(t)
	target := path.Join(repo, ".phroura/worktrees/odd")
	_, err := createManagedWorktree(t.Context(), e, repo, worktreeCreateOptions{Name: "odd", CustomExec: func(dir string, argv []string) error {
		if err := runWorktreeGitCLI(t.Context(), e, "git", dir, argv...); err != nil {
			return err
		}
		if err := os.RemoveAll(target); err != nil {
			return err
		}
		testGit(t, e, t.TempDir(), "init", "-q", target)
		return nil
	}})
	if err == nil || !strings.Contains(err.Error(), "was kept") {
		t.Fatalf("err=%v", err)
	}
	if _, err := os.Stat(path.Join(target, ".git")); err != nil {
		t.Fatalf("the unverified directory was touched: %v", err)
	}
	testGit(t, e, repo, "rev-parse", "--verify", "refs/heads/wt/odd")
}

// git worktree remove would delete a worktree nested in an ignored directory
// of the target, with its changes; that is refused even with --force.
func TestWorktreeRemoveRefusesNestedWorktree(t *testing.T) {
	e, repo, _ := worktreeFixture(t)
	res, err := createManagedWorktree(t.Context(), e, repo, worktreeCreateOptions{Name: "outer"})
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, path.Join(repo, ".git/info/exclude"), "/.phroura/\n.claude/\n")
	inner := path.Join(res.Path, ".claude/worktrees/inner")
	testGit(t, e, repo, "worktree", "add", "-q", "-b", "inner", inner)
	writeTestFile(t, path.Join(inner, "work"), "uncommitted\n")
	for _, force := range []bool{false, true} {
		_, err := removeManagedWorktree(t.Context(), e, repo, res.Path, worktreeRemoveOptions{Force: force, IgnoreSessions: true})
		if err == nil || !strings.Contains(err.Error(), "contains another worktree") {
			t.Fatalf("force=%v: err=%v", force, err)
		}
	}
	if _, err := os.Stat(path.Join(inner, "work")); err != nil {
		t.Fatal(err)
	}
}

// git init -b is newer than the minimum Git version supported by worktree remove.
func nestedRepositoryFixture(t *testing.T) (Env, string) {
	t.Helper()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git unavailable")
	}
	e := testMethodEnv(t)
	e.LookPath = func(name string) (string, error) {
		if name == "git" {
			return git, nil
		}
		return "", exec.ErrNotFound
	}
	repo := t.TempDir()
	e.Getwd = func() (string, error) { return repo, nil }
	testGit(t, e, repo, "init", "-q")
	testGit(t, e, repo, "symbolic-ref", "HEAD", "refs/heads/main")
	testGit(t, e, repo, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "--allow-empty", "-qm", "base")
	return e, repo
}

func TestWorktreeRemoveRefusesForeignRepositories(t *testing.T) {
	e, repo := nestedRepositoryFixture(t)
	res, err := createManagedWorktree(t.Context(), e, repo, worktreeCreateOptions{Name: "outer"})
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, path.Join(repo, ".git/info/exclude"), "/.phroura/\n/node_modules/\n/.claude/\n")
	foreign, independent := nestedRepositoryFixture(t)
	standalone := "node_modules/deep/pkg/standalone"
	linked := ".claude/cache/deep/linked"
	testGit(t, foreign, independent, "clone", "-q", "--", independent, path.Join(res.Path, standalone))
	testGit(t, foreign, independent, "worktree", "add", "-q", "--detach", path.Join(res.Path, linked))
	for _, rel := range []string{standalone, linked} {
		writeTestFile(t, path.Join(res.Path, rel, "unsaved"), "uncommitted\n")
	}
	t.Logf("git clean -n -d -x: %q", testGit(t, e, res.Path, "clean", "-n", "-d", "-x"))
	for _, force := range []bool{false, true} {
		_, err := removeManagedWorktree(t.Context(), e, repo, res.Path, worktreeRemoveOptions{Force: force, IgnoreSessions: true})
		if err == nil || !strings.Contains(err.Error(), standalone) || !strings.Contains(err.Error(), linked) {
			t.Errorf("force=%v: err=%v", force, err)
		}
	}
	if code, stdout, stderr := runCLI(t, e, "worktree", "remove", "outer", "--force"); code != proto.ExitError || stdout != "" ||
		!strings.Contains(stderr, standalone) || !strings.Contains(stderr, linked) {
		t.Errorf("CLI: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	t.Setenv("SHELL", "/unknown")
	peer := newServePeer(t, e)
	peer.hello(t)
	var started proto.GitRunResult
	if err := peer.call(proto.MethodGitRun, proto.GitRunParams{Repo: repo, Op: proto.GitRunWorktreeRemove, Worktree: "outer", Force: true}, &started); err != nil {
		t.Fatal(err)
	}
	for {
		select {
		case n := <-peer.notifications:
			if n.method != proto.NotifyGitJob {
				continue
			}
			var job proto.GitJob
			if err := json.Unmarshal(n.raw, &job); err != nil {
				t.Fatal(err)
			}
			if job.Job != started.Job || job.State != proto.GitJobFailed || job.Reason != "" ||
				!strings.Contains(job.Output, standalone) || !strings.Contains(job.Output, linked) {
				t.Errorf("git.run: %+v", job)
			}
		case <-peer.ctx.Done():
			t.Fatal("no git.job event")
		}
		break
	}
	for _, rel := range []string{standalone, linked} {
		if got, err := os.ReadFile(path.Join(res.Path, rel, "unsaved")); err != nil || string(got) != "uncommitted\n" {
			t.Errorf("%s: %q, %v", rel, got, err)
		}
	}
}

func TestWorktreeRemovePreservesGitSubmoduleRules(t *testing.T) {
	e, repo := nestedRepositoryFixture(t)
	m, module := nestedRepositoryFixture(t)
	testGit(t, e, repo, "-c", "protocol.file.allow=always", "submodule", "add", "-q", "--", module, "deps/module")
	testGit(t, e, repo, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-qm", "add submodule")
	res, err := createManagedWorktree(t.Context(), e, repo, worktreeCreateOptions{Name: "with-module"})
	if err != nil {
		t.Fatal(err)
	}
	testGit(t, e, res.Path, "-c", "protocol.file.allow=always", "submodule", "update", "--init", "--", "deps/module")
	marker, err := os.ReadFile(path.Join(res.Path, "deps/module/.git"))
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("submodule gitfile: %s", marker)
	if err := runWorktreeGitCLI(t.Context(), e, "git", repo, "worktree", "remove", "--", res.Path); err == nil || !strings.Contains(err.Error(), "submodules") {
		t.Fatalf("git worktree remove: %v", err)
	}
	if _, err := removeManagedWorktree(t.Context(), e, repo, res.Path, worktreeRemoveOptions{IgnoreSessions: true}); err == nil || !strings.Contains(err.Error(), "submodules") {
		t.Fatalf("unforced remove: %v", err)
	}
	const rel = "deps/module/node_modules/deep/other"
	inside := path.Join(res.Path, rel)
	testGit(t, m, module, "clone", "-q", "--", module, inside)
	t.Logf("git clean -n -d -x with foreign repository inside tracked submodule: %q", testGit(t, e, res.Path, "clean", "-n", "-d", "-x"))
	if _, err := removeManagedWorktree(t.Context(), e, repo, res.Path, worktreeRemoveOptions{Force: true}); err == nil || !strings.Contains(err.Error(), rel) {
		t.Fatalf("nested foreign repository removal: %v", err)
	}
	if err := os.RemoveAll(inside); err != nil {
		t.Fatal(err)
	}
	if _, err := removeManagedWorktree(t.Context(), e, repo, res.Path, worktreeRemoveOptions{Force: true}); err != nil {
		t.Fatalf("forced remove: %v", err)
	}
	if _, err := os.Stat(res.Path); !os.IsNotExist(err) {
		t.Fatalf("worktree still exists: %v", err)
	}
}

func TestWorktreeRemoveAllowsOrdinaryIgnoredFilesAndSymlinks(t *testing.T) {
	e, repo := nestedRepositoryFixture(t)
	_, independent := nestedRepositoryFixture(t)
	res, err := createManagedWorktree(t.Context(), e, repo, worktreeCreateOptions{Name: "ignored"})
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, path.Join(repo, ".git/info/exclude"), "/.phroura/\n/node_modules/\n")
	writeTestFile(t, path.Join(res.Path, "node_modules/pkg/ordinary"), "ignored file\n")
	if err := os.Symlink(independent, path.Join(res.Path, "node_modules/pkg/link")); err != nil {
		t.Fatal(err)
	}
	if _, err := removeManagedWorktree(t.Context(), e, repo, res.Path, worktreeRemoveOptions{IgnoreSessions: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(res.Path); !os.IsNotExist(err) {
		t.Fatalf("worktree still exists: %v", err)
	}
	if _, err := os.Stat(path.Join(independent, ".git")); err != nil {
		t.Fatalf("symlink target was removed: %v", err)
	}
}

// An ordinary remove waits for a delegation that claimed the worktree and
// has not started yet; --force is the user's call.
func TestWorktreeRemoveRespectsClaims(t *testing.T) {
	delegateCLIFast(t)
	e := delegateCLIEnv(t)
	e.LookPath = exec.LookPath
	e.ProcRoot = "/proc"
	_, repo, _ := worktreeFixture(t)
	res, err := createManagedWorktree(t.Context(), e, repo, worktreeCreateOptions{Name: "claimed"})
	if err != nil {
		t.Fatal(err)
	}
	c := &cli{env: e, stderr: &syncWriter{w: &bytes.Buffer{}}}
	f := &delegateFlags{}
	if err := c.claimWorktreeDirs(f, []string{path.Join(res.Path, "src")}); err != nil {
		t.Fatal(err)
	}
	_, err = removeManagedWorktree(t.Context(), e, repo, res.Path, worktreeRemoveOptions{IgnoreSessions: true})
	var conflict *worktreeConflictError
	if !errors.As(err, &conflict) || conflict.reason != proto.GitJobBusy {
		t.Fatalf("claimed: err=%v", err)
	}
	if _, err := removeManagedWorktree(t.Context(), e, repo, res.Path, worktreeRemoveOptions{Force: true, IgnoreSessions: true}); err != nil {
		t.Fatalf("force: %v", err)
	}
}

// Claims that do not name both their owner and a directory count as users;
// the approval notice ties a command's claims to its request at once.
func TestWorktreeClaimsIncompleteAndTiedToRequest(t *testing.T) {
	delegateCLIFast(t)
	e := delegateCLIEnv(t)
	e.ProcRoot = "/proc"
	c := &cli{env: e, stderr: &syncWriter{w: &bytes.Buffer{}}}
	root, err := openWorktreeClaims(e, true)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	wt := "/srv/app/.phroura/worktrees/auth"
	dir := path.Join(e.Getenv("HOME"), ".phroura/spawn/worktree-claims")
	for name, body := range map[string]string{
		"claim-a.json": `{"id":"a"}`,                    // no directory
		"claim-b.json": `{"id":"x","cwd":"/elsewhere"}`, // name and id disagree
		"claim-c.json": `{"id":"c","cwd":"relative"}`,
	} {
		writeTestFile(t, path.Join(dir, name), body)
		if c.worktreeUsers(root, wt, nil) == "" {
			t.Errorf("%s: %s counted as no user", name, body)
		}
		if claimed, err := worktreeClaimed(e, wt); err != nil || !claimed {
			t.Errorf("%s: ordinary remove: claimed=%v err=%v", name, claimed, err)
		}
		_ = root.Remove(name)
	}

	f := &delegateFlags{}
	if err := c.claimWorktreeDirs(f, []string{wt}); err != nil {
		t.Fatal(err)
	}
	p := &delegatePendingProgress{}
	p.setClaims(f.claimIDs)
	p.print(c, "rq_12") // before the hint to run phroura wait is printed
	var cl worktreeClaim
	if !spawnJSON(root, worktreeClaimFilename(f.claimIDs[0]), &cl) || cl.Pending != "rq_12" || cl.PID != 0 {
		t.Fatalf("claim after the approval notice = %+v", cl)
	}
	c.releaseWorktreeClaims(f.claimIDs)
	if c.worktreeUsers(root, wt, nil) != "" {
		t.Fatal("released claims still count")
	}

	// A wait without a request ID owns no pending claims: it must not take
	// those of a command that has not tied its claims to a request yet.
	g := &delegateFlags{}
	if err := c.claimWorktreeDirs(g, []string{wt}); err != nil {
		t.Fatal(err)
	}
	c.releasePendingWorktreeClaims("")
	if c.worktreeUsers(root, wt, nil) == "" {
		t.Fatal("a wait without an ID released a running command's claim")
	}
	c.releaseWorktreeClaims(g.claimIDs)
}

// A filter whose name holds "=" cannot be overridden with -c; automatic
// reads refuse to run rather than let its driver run.
func TestWithoutFiltersRefusesUnoverridableName(t *testing.T) {
	e, repo, _ := worktreeFixture(t)
	testGit(t, e, repo, "config", "filter.a=b.clean", "false")
	g, err := newGitRunner(e, repo)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := g.withoutFilters(t.Context()); err == nil {
		t.Fatal("filter with = in its name was accepted")
	}
}

// Removal takes the claims lock, so a delegation cannot take the tree over
// between the checks and the delete; the check before git removes it binds
// to the tree the caller made.
func TestWorktreeRemoveLocksClaimsAndChecksIdentity(t *testing.T) {
	delegateCLIFast(t)
	oldWait := worktreeClaimLockWait
	worktreeClaimLockWait = 100 * time.Millisecond
	t.Cleanup(func() { worktreeClaimLockWait = oldWait })
	e := delegateCLIEnv(t)
	e.LookPath = exec.LookPath
	e.ProcRoot = "/proc"
	_, repo, _ := worktreeFixture(t)
	res, err := createManagedWorktree(t.Context(), e, repo, worktreeCreateOptions{Name: "locked"})
	if err != nil {
		t.Fatal(err)
	}
	root, err := openWorktreeClaims(e, true)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	unlock, err := acquireWorktreeClaimLock(root)
	if err != nil {
		t.Fatal(err)
	}
	_, err = removeManagedWorktree(t.Context(), e, repo, res.Path, worktreeRemoveOptions{Force: true, IgnoreSessions: true})
	unlock()
	if err == nil {
		t.Fatal("removed while another holder had the claims lock")
	}

	other, err := os.Lstat(path.Join(repo, ".git"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = removeManagedWorktree(t.Context(), e, repo, res.Path, worktreeRemoveOptions{IgnoreSessions: true, ExpectDotGit: other})
	var conflict *worktreeConflictError
	if !errors.As(err, &conflict) || conflict.reason != proto.GitJobChanged {
		t.Fatalf("replaced tree: err=%v", err)
	}
	if _, err := os.Stat(res.Path); err != nil {
		t.Fatal(err)
	}
}

// Index entries git status does not look at count as local files.
func TestWorktreeLocalFilesSeeAssumeUnchanged(t *testing.T) {
	e, repo, _ := worktreeFixture(t)
	res, err := createManagedWorktree(t.Context(), e, repo, worktreeCreateOptions{Name: "flags"})
	if err != nil {
		t.Fatal(err)
	}
	if local, err := worktreeHasLocalFiles(t.Context(), e, res.Path); err != nil || local {
		t.Fatalf("fresh tree: local=%v err=%v", local, err)
	}
	testGit(t, e, res.Path, "update-index", "--assume-unchanged", "edit")
	writeTestFile(t, path.Join(res.Path, "edit"), "only copy\n")
	if local, err := worktreeHasLocalFiles(t.Context(), e, res.Path); err != nil || !local {
		t.Fatalf("assume-unchanged edit: local=%v err=%v", local, err)
	}
}

// A delete that git committed before the job was canceled is a delete.
func TestWorktreeBranchDeleteCommittedThenCanceled(t *testing.T) {
	e, repo, base := worktreeFixture(t)
	testGit(t, e, repo, "branch", "gone")
	resolved, err := resolveWorktreeRepo(t.Context(), e, repo)
	if err != nil {
		t.Fatal(err)
	}
	err = deleteWorktreeBranch(t.Context(), resolved, "gone", base, func(ctx context.Context, argv []string) error {
		if err := runWorktreeGitCLI(ctx, e, "git", repo, argv...); err != nil {
			return err
		}
		return context.Canceled // killed after the ref was gone
	})
	if err != nil {
		t.Fatalf("err=%v", err)
	}
	if _, err := testGitErr(e, repo, "rev-parse", "--verify", "refs/heads/gone"); err == nil {
		t.Fatal("branch still there")
	}
}

// Reusing a worktree also reports .phroura/ that is still not ignored.
func TestWorktreeReuseWarnsWhenNotIgnored(t *testing.T) {
	e, repo, _ := worktreeFixture(t)
	if _, err := createManagedWorktree(t.Context(), e, repo, worktreeCreateOptions{Name: "again"}); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, path.Join(repo, ".gitignore"), "ignored\n!/.phroura/\n")
	res, err := createManagedWorktree(t.Context(), e, repo, worktreeCreateOptions{Name: "again", Reuse: true})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Reused || !strings.Contains(res.Warning, "not ignored") {
		t.Fatalf("res=%+v", res)
	}
}

// A worktree whose HEAD git cannot read is listed as that, and when git
// refuses to remove it the CLI passes on git's reason, not an exit status
// alone.
func TestWorktreeUnreadableHeadNamedAndGitReasonShown(t *testing.T) {
	e, repo := worktreeCLITestEnv(t)
	res, err := createManagedWorktree(t.Context(), e, repo, worktreeCreateOptions{Name: "bad"})
	if err != nil {
		t.Fatal(err)
	}
	gitdir := strings.TrimSpace(testGit(t, e, res.Path, "rev-parse", "--path-format=absolute", "--git-dir"))
	if err := os.WriteFile(path.Join(gitdir, "HEAD"), []byte("garbage\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, stderr := runCLI(t, e, "worktree", "list")
	if code != 0 || !strings.Contains(out, res.Path+"  (HEAD unreadable)") {
		t.Fatalf("list: code=%d out=%q stderr=%q", code, out, stderr)
	}
	code, _, stderr = runCLI(t, e, "worktree", "remove", "bad", "--force")
	if code == 0 || !strings.Contains(stderr, "git worktree failed (exit ") || !strings.Contains(stderr, "): ") {
		t.Fatalf("remove: code=%d stderr=%q", code, stderr)
	}
}

func TestWorktreeRemoveRefusesInvalidGitFile(t *testing.T) {
	for _, name := range []string{"symlink", "malformed", "multiple-lines", "oversized", "directory"} {
		t.Run(name, func(t *testing.T) {
			e, repo := nestedRepositoryFixture(t)
			res, err := createManagedWorktree(t.Context(), e, repo, worktreeCreateOptions{Name: "unsafe"})
			if err != nil {
				t.Fatal(err)
			}
			marker := path.Join(res.Path, ".git")
			switch name {
			case "symlink":
				if err := os.Rename(marker, path.Join(res.Path, "gitfile")); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink("gitfile", marker); err != nil {
					t.Fatal(err)
				}
			case "malformed":
				writeTestFile(t, marker, "this is not a gitdir line\n")
			case "multiple-lines":
				gitfile, err := os.ReadFile(marker)
				if err != nil {
					t.Fatal(err)
				}
				writeTestFile(t, marker, string(gitfile)+"\n")
			case "oversized":
				writeTestFile(t, marker, "gitdir: "+strings.Repeat("x", 4096)+"\n")
			case "directory":
				if err := os.Remove(marker); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(marker, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			code, _, stderr := runCLI(t, e, "worktree", "remove", "unsafe", "--force")
			if code != proto.ExitError || !strings.Contains(stderr, "cannot verify worktree Git directory") {
				t.Fatalf("remove: code=%d stderr=%q", code, stderr)
			}
			if _, err := os.Lstat(marker); err != nil {
				t.Fatalf("worktree marker was removed: %v", err)
			}
		})
	}
}

func TestWorktreeGitReason(t *testing.T) {
	for _, c := range []struct{ stderr, want string }{
		{"", ""},
		{"hook output\n", ""},
		{"fatal:   \n", ""},
		{"hook output\nfatal: first\nerror: last\x1b one\r\n", "last one"},
		{"fatal: " + strings.Repeat("x", 300), strings.Repeat("x", 199) + "…"},
	} {
		if got := worktreeGitReason(c.stderr); got != c.want {
			t.Errorf("worktreeGitReason(%q) = %q, want %q", c.stderr, got, c.want)
		}
	}
}
