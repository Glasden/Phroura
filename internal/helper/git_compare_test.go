package helper

import (
	"context"
	"os"
	"path"
	"reflect"
	"strings"
	"testing"
	"time"

	"phroura/internal/proto"
)

func historyChanges(t *testing.T, s *serveState, p proto.GitChangesParams) proto.GitChangesResult {
	t.Helper()
	v, e := s.gitChanges(context.Background(), p)
	if e != nil {
		t.Fatal(e)
	}
	return v.(proto.GitChangesResult)
}
func historyVersions(t *testing.T, s *serveState, p proto.GitFileVersionsParams) proto.GitFileVersionsResult {
	t.Helper()
	v, e := s.gitFileVersions(context.Background(), p)
	if e != nil {
		t.Fatal(e)
	}
	return v.(proto.GitFileVersionsResult)
}

func TestGitCompareCommitsAndRoot(t *testing.T) {
	e, repo := tempGit(t)
	writeTestFile(t, path.Join(repo, "file"), "one\n")
	root := historyCommit(t, e, repo, "root\n", 1700000000)
	writeTestFile(t, path.Join(repo, "file"), "two\n")
	second := historyCommit(t, e, repo, "second\n", 1700000010)
	writeTestFile(t, path.Join(repo, "file"), "index\n")
	testGit(t, e, repo, "add", "file")
	writeTestFile(t, path.Join(repo, "file"), "worktree\n")
	writeTestFile(t, path.Join(repo, "untracked"), "untracked\n")
	s := serveState{cli: &cli{env: e}}
	for _, p := range []proto.GitChangesParams{{Repo: repo, Head: second}, {Repo: repo, Base: root, Head: second}} {
		got := historyChanges(t, &s, p)
		if got.Head == nil || *got.Head != second || got.Compared == nil || got.Compared.Base == nil || *got.Compared.Base != root || got.Compared.Head == nil || *got.Compared.Head != second || len(got.Files) != 1 || got.Files[0].Path != "file" || got.Files[0].Staged || got.Files[0].Status != "M" || got.Files[0].Additions != 1 || got.Files[0].Deletions != 1 {
			t.Fatalf("commit compare=%+v", got)
		}
		v := historyVersions(t, &s, proto.GitFileVersionsParams{Repo: repo, Path: "file", Base: p.Base, Head: p.Head})
		if v.Old == nil || *v.Old != "one\n" || v.New == nil || *v.New != "two\n" {
			t.Fatalf("commit versions=%+v", v)
		}
	}
	got := historyChanges(t, &s, proto.GitChangesParams{Repo: repo, Head: root})
	if got.Compared == nil || got.Compared.Base != nil || len(got.Files) != 1 || got.Files[0].Status != "A" || got.Files[0].Additions != 1 {
		t.Fatalf("root compare=%+v", got)
	}
	v := historyVersions(t, &s, proto.GitFileVersionsParams{Repo: repo, Path: "file", Head: root})
	if v.Old != nil || v.New == nil || *v.New != "one\n" {
		t.Fatalf("root versions=%+v", v)
	}
	normal := historyChanges(t, &s, proto.GitChangesParams{Repo: repo})
	if normal.Compared != nil || len(normal.Files) != 3 {
		t.Fatalf("normal=%+v", normal)
	}
	p := newServePeer(t, e)
	p.hello(t)
	requireCode(t, p.call(proto.MethodGitChanges, proto.GitChangesParams{Repo: repo, Head: "missing"}, nil), proto.CodeNotFound)
	requireCode(t, p.call(proto.MethodGitFileVersions, proto.GitFileVersionsParams{Repo: repo, Path: "file", Head: root, Staged: true}, nil), proto.CodeInvalidParams)
	requireCode(t, p.call(proto.MethodGitChanges, proto.GitChangesParams{Repo: repo, MergeBase: true}, nil), proto.CodeInvalidParams)
}

func TestGitCompareMergeBaseAndFirstParent(t *testing.T) {
	e, repo := tempGit(t)
	writeTestFile(t, path.Join(repo, "file"), "root\n")
	root := historyCommit(t, e, repo, "root\n", 1700000000)
	testGit(t, e, repo, "branch", "side")
	writeTestFile(t, path.Join(repo, "main-only"), "main\n")
	main := historyCommit(t, e, repo, "main\n", 1700000010)
	testGit(t, e, repo, "checkout", "side")
	writeTestFile(t, path.Join(repo, "file"), "side\n")
	side := historyCommit(t, e, repo, "side\n", 1700000020)
	s := serveState{cli: &cli{env: e}}
	for _, head := range []string{"", side} {
		got := historyChanges(t, &s, proto.GitChangesParams{Repo: repo, Base: main, Head: head, MergeBase: true})
		if got.Compared == nil || got.Compared.Base == nil || *got.Compared.Base != root || (got.Compared.Head == nil) != (head == "") {
			t.Fatalf("merge base=%+v", got)
		}
		v := historyVersions(t, &s, proto.GitFileVersionsParams{Repo: repo, Path: "file", Base: main, Head: head, MergeBase: true})
		if v.Old == nil || *v.Old != "root\n" || v.New == nil || *v.New != "side\n" {
			t.Fatalf("merge base versions=%+v", v)
		}
	}
	testGit(t, e, repo, "-c", "user.name=Test", "-c", "user.email=t@example.invalid", "merge", "--no-ff", "--no-commit", main)
	merged := historyCommit(t, e, repo, "merge\n", 1700000030)
	got := historyChanges(t, &s, proto.GitChangesParams{Repo: repo, Head: merged})
	if got.Compared.Base == nil || *got.Compared.Base != side || len(got.Files) != 1 || got.Files[0].Path != "main-only" {
		t.Fatalf("first parent=%+v", got)
	}
	log := historyLog(t, &s, proto.GitLogParams{Repo: repo})
	positions := map[string]int{}
	for i, c := range log.Commits {
		positions[c.Hash] = i
	}
	if !reflect.DeepEqual(log.Commits[0].Parents, []string{side, main}) {
		t.Fatalf("merge parents=%+v", log.Commits[0])
	}
	for i, c := range log.Commits {
		for _, parent := range c.Parents {
			if positions[parent] <= i {
				t.Fatal("parent precedes child")
			}
		}
	}
	testGit(t, e, repo, "checkout", "--orphan", "unrelated")
	testGit(t, e, repo, "rm", "-rf", ".")
	unrelated := historyCommit(t, e, repo, "unrelated\n", 1700000040)
	_, err := s.gitChanges(context.Background(), proto.GitChangesParams{Repo: repo, Base: root, Head: unrelated, MergeBase: true})
	requireCode(t, err, proto.CodeNotFound)
	_, err = s.gitFileVersions(context.Background(), proto.GitFileVersionsParams{Repo: repo, Path: "file", Base: root, Head: unrelated, MergeBase: true})
	requireCode(t, err, proto.CodeNotFound)
}

func TestGitCompareConflictOnlyOnce(t *testing.T) {
	e, repo := tempGit(t)
	writeTestFile(t, path.Join(repo, "file"), "root\n")
	root := historyCommit(t, e, repo, "root\n", 1700000000)
	testGit(t, e, repo, "branch", "side")
	writeTestFile(t, path.Join(repo, "file"), "main\n")
	historyCommit(t, e, repo, "main\n", 1700000010)
	testGit(t, e, repo, "checkout", "side")
	writeTestFile(t, path.Join(repo, "file"), "side\n")
	historyCommit(t, e, repo, "side\n", 1700000020)
	g, _ := newGitRunner(e, repo)
	if _, err := g.run(context.Background(), "-c", "user.name=Test", "-c", "user.email=t@example.invalid", "merge", "main"); err == nil {
		t.Fatal("expected merge conflict")
	}
	s := serveState{cli: &cli{env: e}}
	got := historyChanges(t, &s, proto.GitChangesParams{Repo: repo})
	if len(got.Files) != 1 || got.Files[0].Status != "U" || got.Files[0].Staged || got.Files[0].Additions != 4 || got.Files[0].Deletions != 0 || got.Operation != proto.GitOpMerge {
		t.Fatalf("conflict=%+v", got)
	}
	v := historyVersions(t, &s, proto.GitFileVersionsParams{Repo: repo, Path: "file"})
	if v.Old == nil || *v.Old != "side\n" || v.New == nil || !strings.Contains(*v.New, "<<<<<<<") {
		t.Fatalf("conflict versions=%+v", v)
	}
	// Even manually restoring base text does not resolve the unmerged index.
	writeTestFile(t, path.Join(repo, "file"), "side\n")
	got = historyChanges(t, &s, proto.GitChangesParams{Repo: repo})
	if len(got.Files) != 1 || got.Files[0].Status != "U" || got.Files[0].Additions != 0 || got.Files[0].Deletions != 0 {
		t.Fatalf("zero-diff conflict=%+v", got)
	}
	// Comparing two commits ignores the unmerged index.
	got = historyChanges(t, &s, proto.GitChangesParams{Repo: repo, Base: root, Head: "HEAD"})
	if len(got.Files) != 1 || got.Files[0].Status != "M" {
		t.Fatalf("commit while conflict=%+v", got)
	}
}

func TestGitCompareWorktreeState(t *testing.T) {
	e, repo := tempGit(t)
	first := historyCommit(t, e, repo, "root\n", 1700000000)
	testGit(t, e, repo, "remote", "add", "origin", "https://example.invalid/repo")
	testGit(t, e, repo, "update-ref", "refs/remotes/origin/main", first)
	testGit(t, e, repo, "branch", "--set-upstream-to=origin/main", "main")
	historyCommit(t, e, repo, "local\n", 1700000010)
	linked := path.Join(t.TempDir(), "linked")
	testGit(t, e, repo, "worktree", "add", "-b", "feat", linked)
	testGit(t, e, repo, "branch", "--set-upstream-to=origin/main", "feat")
	g, _ := newGitRunner(e, linked)
	dir := strings.TrimSpace(testGit(t, e, linked, "rev-parse", "--absolute-git-dir"))
	common := path.Join(repo, ".git")
	writeTestFile(t, path.Join(common, "FETCH_HEAD"), "")
	writeTestFile(t, path.Join(dir, "FETCH_HEAD"), "")
	old := time.Unix(1700000000, 0)
	newer := time.Unix(1700000010, 0)
	if err := os.Chtimes(path.Join(common, "FETCH_HEAD"), old, old); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path.Join(dir, "FETCH_HEAD"), newer, newer); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, path.Join(dir, "CHERRY_PICK_HEAD"), first)
	// A marker in the main worktree must not override the linked worktree.
	writeTestFile(t, path.Join(common, "MERGE_HEAD"), first)
	s := serveState{cli: &cli{env: e}}
	for _, head := range []string{"", "HEAD"} {
		got := historyChanges(t, &s, proto.GitChangesParams{Repo: linked, Head: head})
		if got.Upstream != "origin/main" || got.Ahead == nil || *got.Ahead != 1 || got.Behind == nil || *got.Behind != 0 || got.Operation != proto.GitOpCherryPick || got.FetchedAt != newer.UTC().Format(time.RFC3339) {
			t.Fatalf("state=%+v", got)
		}
	}
	if err := os.Chtimes(path.Join(common, "FETCH_HEAD"), newer.Add(time.Second), newer.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	got := historyChanges(t, &s, proto.GitChangesParams{Repo: linked})
	if got.FetchedAt != newer.Add(time.Second).UTC().Format(time.RFC3339) {
		t.Fatal("common dir newer time ignored")
	}
	testGit(t, e, repo, "update-ref", "-d", "refs/remotes/origin/main")
	got = historyChanges(t, &s, proto.GitChangesParams{Repo: linked})
	if got.Upstream != "origin/main" || got.Ahead != nil || got.Behind != nil {
		t.Fatalf("gone=%+v", got)
	}
	// Read metadata failures are optional and cannot fail the core comparison.
	tool := path.Join(t.TempDir(), "git")
	real := g.executable
	writeTestFile(t, tool, "#!/bin/sh\ncase \"$*\" in *'for-each-ref'*|*'rev-parse --absolute-git-dir'|*'rev-parse --git-common-dir') exit 1;; esac\nexec "+shellQuote(real)+" \"$@\"\n")
	if err := os.Chmod(tool, 0700); err != nil {
		t.Fatal(err)
	}
	env := e
	env.LookPath = func(string) (string, error) { return tool, nil }
	s.cli.env = env
	got = historyChanges(t, &s, proto.GitChangesParams{Repo: linked, Head: "HEAD"})
	if got.Upstream != "" || got.Operation != "" || got.FetchedAt != "" {
		t.Fatalf("failed metadata=%+v", got)
	}
}

func TestGitOperationPriority(t *testing.T) {
	dir := t.TempDir()
	marks := []string{"BISECT_LOG", "REVERT_HEAD", "CHERRY_PICK_HEAD", "MERGE_HEAD", "rebase-apply/applying", "rebase-merge/marker"}
	wants := []string{proto.GitOpBisect, proto.GitOpRevert, proto.GitOpCherryPick, proto.GitOpMerge, proto.GitOpAm, proto.GitOpRebase}
	for i, mark := range marks {
		writeTestFile(t, path.Join(dir, mark), "")
		if got := gitOperation(dir); got != wants[i] {
			t.Fatalf("%s: %s", mark, got)
		}
	}
	if err := os.RemoveAll(path.Join(dir, "rebase-merge")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path.Join(dir, "rebase-apply/applying")); err != nil {
		t.Fatal(err)
	}
	if gitOperation(dir) != proto.GitOpRebase {
		t.Fatal("rebase-apply without applying")
	}
	if gitOperation(t.TempDir()) != "" {
		t.Fatal("clean operation")
	}
}

func TestGitStatusConflictCodes(t *testing.T) {
	for _, code := range []string{"DD", "AU", "UD", "UA", "DU", "AA", "UU"} {
		files := parseGitStatus([]byte(code + " file\x00"))
		if len(files) != 1 {
			t.Fatal(files)
		}
		// Porcelain parsing also serves worktree counts, and preserves the U state.
		if strings.Contains(code, "U") && files[0].Status != "U" {
			t.Fatalf("%s: %+v", code, files)
		}
	}
	if !reflect.DeepEqual(parseNameStatus([]byte("U\x00file\x00"), false), []proto.GitChange{{Path: "file", Status: "U"}}) {
		t.Fatal("lost unmerged status")
	}
}

func TestGitTrackingDivergedAndDetached(t *testing.T) {
	e, repo := tempGit(t)
	historyCommit(t, e, repo, "root\n", 1700000000)
	testGit(t, e, repo, "branch", "side")
	remote := historyCommit(t, e, repo, "remote\n", 1700000010)
	testGit(t, e, repo, "remote", "add", "origin", "https://example.invalid/repo")
	testGit(t, e, repo, "update-ref", "refs/remotes/origin/main", remote)
	testGit(t, e, repo, "checkout", "side")
	local := historyCommit(t, e, repo, "local\n", 1700000020)
	testGit(t, e, repo, "branch", "--set-upstream-to=origin/main", "side")
	advance := worktreeTestClock(&e)
	s := serveState{cli: &cli{env: e}}
	got := historyChanges(t, &s, proto.GitChangesParams{Repo: repo})
	if got.Upstream != "origin/main" || got.Ahead == nil || *got.Ahead != 1 || got.Behind == nil || *got.Behind != 1 {
		t.Fatalf("diverged=%+v", got)
	}
	refs := historyRefs(t, &s, repo)
	if refs.Branches[0].Name != "side" || refs.Branches[0].Ahead == nil || *refs.Branches[0].Ahead != 1 || refs.Branches[0].Behind == nil || *refs.Branches[0].Behind != 1 {
		t.Fatalf("diverged refs=%+v", refs)
	}
	// git.worktrees says the same, read from git status's branch line.
	worktree := func() proto.GitWorktree {
		t.Helper()
		advance(3 * time.Second)
		value, err := s.gitWorktrees(context.Background(), proto.GitWorktreesParams{Repo: repo})
		if err != nil {
			t.Fatal(err)
		}
		return value.(proto.GitWorktreesResult).Worktrees[0]
	}
	if w := worktree(); w.Upstream != "origin/main" || w.Ahead == nil || *w.Ahead != 1 || w.Behind == nil || *w.Behind != 1 {
		t.Fatalf("diverged worktree=%+v", w)
	}
	testGit(t, e, repo, "update-ref", "-d", "refs/remotes/origin/main")
	if w := worktree(); w.Upstream != "origin/main" || w.Ahead != nil || w.Behind != nil {
		t.Fatalf("worktree, the upstream gone=%+v", w)
	}
	testGit(t, e, repo, "update-ref", "refs/remotes/origin/main", local)
	if w := worktree(); w.Upstream != "origin/main" || w.Ahead == nil || *w.Ahead != 0 || w.Behind == nil || *w.Behind != 0 {
		t.Fatalf("level worktree=%+v", w)
	}
	testGit(t, e, repo, "update-ref", "refs/remotes/origin/main", remote)
	testGit(t, e, repo, "checkout", "--detach", local)
	got = historyChanges(t, &s, proto.GitChangesParams{Repo: repo})
	if got.Branch != "" || got.Upstream != "" || got.Ahead != nil || got.Behind != nil || got.Operation != "" || got.FetchedAt != "" {
		t.Fatalf("detached=%+v", got)
	}
	if w := worktree(); w.Upstream != "" || w.Ahead != nil || w.Behind != nil {
		t.Fatalf("detached worktree=%+v", w)
	}
	refs = historyRefs(t, &s, repo)
	for _, b := range refs.Branches {
		if b.Head || b.Worktree != "" {
			t.Fatalf("detached branch=%+v", b)
		}
	}
	log := historyLog(t, &s, proto.GitLogParams{Repo: repo})
	for _, c := range log.Commits {
		for _, r := range c.Refs {
			if r.Head {
				t.Fatal("detached HEAD decorated a branch")
			}
		}
	}
}

func TestGitCompareMultipleMergeBases(t *testing.T) {
	e, repo := tempGit(t)
	writeTestFile(t, path.Join(repo, "file"), "root\n")
	root := historyCommit(t, e, repo, "root\n", 1700000000)
	tree := strings.TrimSpace(testGit(t, e, repo, "rev-parse", "HEAD^{tree}"))
	g, _ := newGitRunner(e, repo)
	object := func(name string, parents ...string) string {
		var raw strings.Builder
		raw.WriteString("tree " + tree + "\n")
		for _, p := range parents {
			raw.WriteString("parent " + p + "\n")
		}
		raw.WriteString("author Test <t@example.invalid> 1700000010 +0000\ncommitter Test <t@example.invalid> 1700000010 +0000\n\n" + name + "\n")
		out, err := g.runInput(context.Background(), strings.NewReader(raw.String()), "hash-object", "-t", "commit", "-w", "--stdin")
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(out))
	}
	a := object("a", root)
	b := object("b", root)
	c := object("c", a, b)
	d := object("d", b, a)
	bases := strings.Fields(testGit(t, e, repo, "merge-base", "--all", c, d))
	if len(bases) != 2 {
		t.Fatal("fixture did not produce multiple merge bases")
	}
	s := serveState{cli: &cli{env: e}}
	got := historyChanges(t, &s, proto.GitChangesParams{Repo: repo, Base: c, Head: d, MergeBase: true})
	if got.Compared == nil || got.Compared.Base == nil || *got.Compared.Base != bases[0] {
		t.Fatalf("multiple merge bases=%+v, want %s", got.Compared, bases[0])
	}
	v := historyVersions(t, &s, proto.GitFileVersionsParams{Repo: repo, Path: "file", Base: c, Head: d, MergeBase: true})
	if v.Old == nil || *v.Old != "root\n" || v.New == nil || *v.New != "root\n" {
		t.Fatalf("multiple merge base versions=%+v", v)
	}
}
