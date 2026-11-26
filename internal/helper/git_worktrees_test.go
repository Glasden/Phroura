package helper

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"phroura/internal/proto"
)

func worktreeFixture(t *testing.T) (Env, string, string) {
	t.Helper()
	e, repo := tempGit(t)
	writeTestFile(t, path.Join(repo, ".gitignore"), "ignored\n")
	writeTestFile(t, path.Join(repo, "edit"), "base\n")
	writeTestFile(t, path.Join(repo, "src/file"), "source\n")
	testGit(t, e, repo, "add", "--", ".")
	tree := strings.TrimSpace(testGit(t, e, repo, "write-tree"))
	head := strings.TrimSpace(testGit(t, e, repo, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit-tree", tree, "-m", "base"))
	testGit(t, e, repo, "update-ref", "HEAD", head)
	return e, repo, head
}

func TestGitWorktrees(t *testing.T) {
	e, repo, head := worktreeFixture(t)
	sibling := path.Join(t.TempDir(), "linked")
	nested := path.Join(repo, "nested")
	testGit(t, e, repo, "worktree", "add", "-b", "feat", sibling)
	testGit(t, e, repo, "worktree", "add", "-b", "nested", nested)
	// 锁定的工作区仍可列出；嵌套工作区自己的改动不属于父工作区。
	testGit(t, e, repo, "worktree", "lock", "--reason", "in use", sibling)
	writeTestFile(t, path.Join(nested, "edit"), "nested change\n")
	advance := worktreeTestClock(&e)
	p := newServePeer(t, e)
	p.hello(t)
	load := func(dir string) proto.GitWorktreesResult {
		t.Helper()
		var got proto.GitWorktreesResult
		if err := p.call(proto.MethodGitWorktrees, proto.GitWorktreesParams{Repo: dir}, &got); err != nil {
			t.Fatal(err)
		}
		return got
	}
	loadFresh := func() proto.GitWorktree {
		advance(3 * time.Second)
		return load(repo).Worktrees[0]
	}
	order := []string{nested, sibling}
	sort.Strings(order)
	order = append([]string{repo}, order...)
	branches := map[string]string{repo: "main", nested: "nested", sibling: "feat"}
	empty := sha256.Sum256(nil)
	emptyState := hex.EncodeToString(empty[:])
	for _, dir := range []string{repo, path.Join(repo, "src"), path.Join(sibling, "src"), nested} {
		got := load(dir)
		current := dir
		if path.Base(dir) == "src" {
			current = path.Dir(dir)
		}
		if got.Current != current || got.Truncated || len(got.Worktrees) != 3 {
			t.Fatalf("from %q: %+v", dir, got)
		}
		for i, w := range got.Worktrees {
			wantChanges := 0
			if w.Path == nested {
				wantChanges = 1
			}
			if w.Path != order[i] || w.Main != (i == 0) || w.Branch != branches[w.Path] || w.Head == nil || *w.Head != head || w.Changes == nil || *w.Changes != wantChanges || w.State == nil {
				t.Fatalf("worktree[%d]=%+v", i, w)
			}
			if wantChanges == 0 && *w.State != emptyState {
				t.Fatalf("clean state=%s", *w.State)
			}
		}
	}
	var changes proto.GitChangesResult
	if err := p.call(proto.MethodGitChanges, proto.GitChangesParams{Repo: repo}, &changes); err != nil || len(changes.Files) != 0 {
		t.Fatalf("nested worktree leaked into changes: %+v %v", changes, err)
	}
	writeTestFile(t, path.Join(repo, "edit"), "changed\n")
	mtime := time.Unix(1_700_000_000, 0)
	if err := os.Chtimes(path.Join(repo, "edit"), mtime, mtime); err != nil {
		t.Fatal(err)
	}
	before := loadFresh()
	// 内容长度相同，确保这个断言能发现指纹漏算 mtime。
	writeTestFile(t, path.Join(repo, "edit"), "another\n")
	mtime = mtime.Add(2 * time.Second)
	if err := os.Chtimes(path.Join(repo, "edit"), mtime, mtime); err != nil {
		t.Fatal(err)
	}
	after := loadFresh()
	if *before.Changes != 1 || *after.Changes != 1 || *before.State == *after.State {
		t.Fatalf("second edit: before=%+v after=%+v", before, after)
	}
	writeTestFile(t, path.Join(repo, "ignored"), "ignored change\n")
	ignored := loadFresh()
	if *ignored.State != *after.State || *ignored.Changes != 1 {
		t.Fatal("ignored file changed state")
	}
	if err := p.call(proto.MethodGitChanges, proto.GitChangesParams{Repo: repo}, &changes); err != nil || len(changes.Files) != 1 || changes.Files[0].Path != "edit" {
		t.Fatalf("changes=%+v err=%v", changes, err)
	}
	writeTestFile(t, path.Join(repo, "edit"), "base\n")
	clean := loadFresh()
	if *clean.Changes != 0 || *clean.State != emptyState {
		t.Fatalf("restored worktree=%+v", clean)
	}
	requireCode(t, p.call(proto.MethodGitWorktrees, proto.GitWorktreesParams{Repo: t.TempDir()}, &proto.GitWorktreesResult{}), proto.CodeNotFound)
	requireCode(t, p.call(proto.MethodGitWorktrees, proto.GitWorktreesParams{Repo: "relative"}, &proto.GitWorktreesResult{}), proto.CodeInvalidParams)
}

// TestGitWorktreesCreatedAt: a linked worktree's time stays what it was over
// what is done to it afterwards; the main one has none.
func TestGitWorktreesCreatedAt(t *testing.T) {
	e, repo, _ := worktreeFixture(t)
	dir := t.TempDir()
	linked := path.Join(dir, "linked")
	testGit(t, e, repo, "worktree", "add", "-b", "feat", linked)
	made := time.Date(2026, 10, 30, 8, 0, 0, 0, time.UTC)
	if err := os.Chtimes(path.Join(repo, ".git/worktrees/linked/commondir"), made, made); err != nil {
		t.Fatal(err)
	}
	p := newServePeer(t, e)
	p.hello(t)
	createdAt := func(root string) string {
		t.Helper()
		var got proto.GitWorktreesResult
		if err := p.call(proto.MethodGitWorktrees, proto.GitWorktreesParams{Repo: repo}, &got); err != nil {
			t.Fatal(err)
		}
		if got.Worktrees[0].CreatedAt != "" {
			t.Fatalf("the main worktree: %+v", got.Worktrees[0])
		}
		for _, w := range got.Worktrees {
			if w.Path == root {
				return w.CreatedAt
			}
		}
		t.Fatalf("%s is not in %+v", root, got.Worktrees)
		return ""
	}
	const want = "2026-10-30T08:00:00Z"
	if got := createdAt(linked); got != want {
		t.Fatalf("createdAt=%q", got)
	}
	writeTestFile(t, path.Join(linked, "edit"), "committed\n")
	testGit(t, e, linked, "add", "--", "edit")
	testGit(t, e, linked, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-m", "work")
	testGit(t, e, linked, "status")
	if got := createdAt(linked); got != want {
		t.Fatalf("after a commit: createdAt=%q", got)
	}
	moved := path.Join(dir, "moved")
	testGit(t, e, repo, "worktree", "move", linked, moved)
	testGit(t, e, repo, "worktree", "repair")
	if got := createdAt(moved); got != want {
		t.Fatalf("after a move: createdAt=%q", got)
	}
}

func TestWorktreeCreatedAt(t *testing.T) {
	made := time.Date(2026, 10, 30, 8, 0, 0, 0, time.UTC)
	root := t.TempDir()
	writeTestFile(t, path.Join(root, "admin/commondir"), "../..\n")
	if err := os.Chtimes(path.Join(root, "admin/commondir"), made, made); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, gitfile, want string }{
		{"absolute", "gitdir: " + path.Join(root, "admin") + "\n", "2026-10-30T08:00:00Z"},
		{"relative", "gitdir: ../admin\n", "2026-10-30T08:00:00Z"},
		{"no commondir", "gitdir: " + root + "\n", ""},
		{"not a gitdir file", "something else\n", ""},
		{"empty", "gitdir:\n", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			work := path.Join(root, "work")
			writeTestFile(t, path.Join(work, ".git"), tc.gitfile)
			if got := worktreeCreatedAt(work); got != tc.want {
				t.Fatalf("createdAt=%q, want %q", got, tc.want)
			}
		})
	}
	// A main worktree's .git is a directory.
	main := path.Join(root, "main")
	if err := os.MkdirAll(path.Join(main, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	if got := worktreeCreatedAt(main); got != "" {
		t.Fatalf("a .git directory: %q", got)
	}
}

func TestGitWorktreesDetachedPrunableAndBare(t *testing.T) {
	e, repo, head := worktreeFixture(t)
	detached := path.Join(t.TempDir(), "detached")
	missing := path.Join(t.TempDir(), "missing")
	testGit(t, e, repo, "worktree", "add", "--detach", detached, head)
	testGit(t, e, repo, "worktree", "add", "-b", "missing", missing)
	if err := os.RemoveAll(missing); err != nil {
		t.Fatal(err)
	}
	p := newServePeer(t, e)
	p.hello(t)
	var got proto.GitWorktreesResult
	if err := p.call(proto.MethodGitWorktrees, proto.GitWorktreesParams{Repo: detached}, &got); err != nil {
		t.Fatal(err)
	}
	if got.Current != detached || len(got.Worktrees) != 2 || got.Worktrees[1].Branch != "" || got.Worktrees[1].Head == nil || *got.Worktrees[1].Head != head {
		t.Fatalf("detached/prunable=%+v", got)
	}
	bare := path.Join(t.TempDir(), "bare")
	testGit(t, e, repo, "clone", "--bare", "--", repo, bare)
	linked := path.Join(t.TempDir(), "bare-linked")
	testGit(t, e, bare, "worktree", "add", "-b", "linked", linked)
	if err := p.call(proto.MethodGitWorktrees, proto.GitWorktreesParams{Repo: linked}, &got); err != nil {
		t.Fatal(err)
	}
	if got.Current != linked || len(got.Worktrees) != 1 || got.Worktrees[0].Path != linked || got.Worktrees[0].Main {
		t.Fatalf("bare linked=%+v", got)
	}
}

func TestGitWorktreesUnborn(t *testing.T) {
	e, repo := tempGit(t)
	p := newServePeer(t, e)
	p.hello(t)
	var got proto.GitWorktreesResult
	if err := p.call(proto.MethodGitWorktrees, proto.GitWorktreesParams{Repo: repo}, &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Worktrees) != 1 || got.Worktrees[0].Head != nil || got.Worktrees[0].Branch != "main" || !got.Worktrees[0].Main || got.Worktrees[0].Changes == nil || *got.Worktrees[0].Changes != 0 {
		t.Fatalf("unborn=%+v", got)
	}
}

func TestGitWorktreesWithoutGit(t *testing.T) {
	e := testMethodEnv(t)
	t.Setenv("PATH", t.TempDir())
	e.LookPath = nil
	p := newServePeer(t, e)
	if p.hello(t).Git.Available {
		t.Fatal("git available with empty PATH")
	}
	requireCode(t, p.call(proto.MethodGitWorktrees, proto.GitWorktreesParams{Repo: t.TempDir()}, &proto.GitWorktreesResult{}), proto.CodeUnsupported)
	var sessions proto.SessionsListResult
	if err := p.call(proto.MethodSessionsList, proto.SessionsListParams{}, &sessions); err != nil {
		t.Fatal(err)
	}
}

func TestParseGitWorktrees(t *testing.T) {
	main, linked := t.TempDir(), path.Join(t.TempDir(), "linked\n\"中文")
	if err := os.Mkdir(linked, 0700); err != nil {
		t.Fatal(err)
	}
	head := strings.Repeat("a", 40)
	for _, nul := range []bool{false, true} {
		t.Run(fmt.Sprintf("nul=%t", nul), func(t *testing.T) {
			sep := "\n"
			linkedPath := strconv.Quote(linked)
			if nul {
				sep, linkedPath = "\x00", linked
			}
			out := strings.Join([]string{"worktree " + main, "HEAD " + head, "branch refs/heads/main", "future some value", "", "worktree " + linkedPath, "HEAD " + strings.Repeat("0", 40), "detached", "locked reason", "", "worktree " + main, "prunable reason", "", "worktree " + main, "bare", "", "worktree " + path.Join(main, "missing"), ""}, sep)
			got, truncated := worktreesFromRecords(gitWorktreeRecords([]byte(out)), proto.MaxGitWorktrees)
			want := []proto.GitWorktree{{Path: main, Branch: "main", Head: &head, Main: true}, {Path: linked}}
			if truncated || !reflect.DeepEqual(got, want) {
				t.Fatalf("parsed=%+v truncated=%t", got, truncated)
			}
		})
	}
	// 第一项按过滤前的位置决定；裸仓库过滤后不能把 linked 标成 main。
	got, _ := worktreesFromRecords(gitWorktreeRecords([]byte("worktree "+main+"\x00bare\x00\x00worktree "+linked+"\x00detached\x00\x00")), proto.MaxGitWorktrees)
	if len(got) != 1 || got[0].Main {
		t.Fatalf("filtered main=%+v", got)
	}
	for _, count := range []int{proto.MaxGitWorktrees, proto.MaxGitWorktrees + 1} {
		out := strings.Repeat("worktree "+main+"\x00HEAD "+head+"\x00\x00", count)
		got, truncated := worktreesFromRecords(gitWorktreeRecords([]byte(out)), proto.MaxGitWorktrees)
		if len(got) != proto.MaxGitWorktrees || truncated != (count > proto.MaxGitWorktrees) {
			t.Fatalf("count=%d: len=%d truncated=%t", count, len(got), truncated)
		}
	}
}

func TestParseStatusBranch(t *testing.T) {
	n := func(v int) *int { return &v }
	tests := []struct {
		header, upstream string
		ahead, behind    *int
	}{
		{"main", "", nil, nil},
		{"HEAD (no branch)", "", nil, nil},
		{"No commits yet on main", "", nil, nil},
		{"main...origin/main", "origin/main", n(0), n(0)},
		{"feat/x...origin/feat/x [ahead 2]", "origin/feat/x", n(2), n(0)},
		{"main...origin/main [behind 3]", "origin/main", n(0), n(3)},
		{"main...origin/main [ahead 1, behind 12]", "origin/main", n(1), n(12)},
		{"main...origin/main [gone]", "origin/main", nil, nil},
		{"main...origin/main [different]", "origin/main", nil, nil},
		{"main...origin/main [ahead x]", "origin/main", nil, nil},
		{"main...origin/main [ahead 1", "origin/main", nil, nil},
		{"main...", "", nil, nil},
	}
	for _, tc := range tests {
		up, ahead, behind := parseStatusBranch(tc.header)
		if up != tc.upstream || !reflect.DeepEqual(ahead, tc.ahead) || !reflect.DeepEqual(behind, tc.behind) {
			t.Errorf("%q: %q %v %v", tc.header, up, ahead, behind)
		}
	}
	header, rest := cutStatusBranch([]byte("## main...origin/main [ahead 1]\x00?? f\x00"))
	if header != "main...origin/main [ahead 1]" || string(rest) != "?? f\x00" {
		t.Errorf("cut: %q %q", header, rest)
	}
	if header, rest := cutStatusBranch([]byte("?? f\x00")); header != "" || string(rest) != "?? f\x00" {
		t.Errorf("cut without a branch line: %q %q", header, rest)
	}
}

func TestGitWorktreeStateRecords(t *testing.T) {
	root := t.TempDir()
	fingerprint := func(status []byte) (int, string) {
		t.Helper()
		n, state, err := gitWorktreeState(t.Context(), root, status, nil)
		if err != nil {
			t.Fatal(err)
		}
		return n, state
	}
	// 旧路径即使看起来像另一条状态，也必须合并进重命名记录。
	a := []byte("R  missing\x00?? old\x00 M other\x00")
	n, state := fingerprint(a)
	if n != 2 || len(state) != sha256.Size*2 {
		t.Fatalf("rename count=%d state=%q", n, state)
	}
	_, changed := fingerprint([]byte("R  missing\x00?? different\x00 M other\x00"))
	if state == changed {
		t.Fatal("rename source missing from fingerprint")
	}
	// lstat 不跟随符号链接，目标文件的变化不影响状态。
	target := path.Join(root, "target")
	writeTestFile(t, target, "first")
	if err := os.Symlink("target", path.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	_, before := fingerprint([]byte(" M link\x00"))
	writeTestFile(t, target, "second longer")
	_, after := fingerprint([]byte(" M link\x00"))
	if before != after {
		t.Fatal("fingerprint followed symlink")
	}
	// 第 2001 条起只纳入状态记录。
	out := []byte(strings.Repeat(" M missing\x00", maxGitFiles) + " M target\x00")
	n, before = fingerprint(out)
	writeTestFile(t, target, "third")
	_, after = fingerprint(out)
	if n != maxGitFiles+1 || before != after {
		t.Fatal("lstat limit was not respected")
	}
}

type fingerprintTestContext struct {
	context.Context
	cancel context.CancelFunc
	checks int
}

func (ctx *fingerprintTestContext) Err() error {
	ctx.checks++
	if ctx.checks == 2 {
		ctx.cancel()
	}
	return ctx.Context.Err()
}

func TestGitWorktreeStateCanceledDuringScan(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	scan := &fingerprintTestContext{Context: ctx, cancel: cancel}
	n, state, err := gitWorktreeState(scan, t.TempDir(), []byte(" M one\x00 M two\x00 M three\x00"), nil)
	if err != context.Canceled || n != 0 || state != "" {
		t.Fatalf("canceled fingerprint = (%d, %q, %v)", n, state, err)
	}
}

func TestNestedLinkedWorktree(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, path.Join(root, "linked/.git"), "gitdir: /repo/.git/worktrees/linked\n")
	writeTestFile(t, path.Join(root, "ordinary/.git"), "ordinary content")
	if err := os.MkdirAll(path.Join(root, "standalone/.git"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(path.Join(root, "symlink"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../linked/.git", path.Join(root, "symlink/.git")); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, status string
		want         bool
	}{{"linked/", "??", true}, {"linked", "??", false}, {"linked/", " M", false}, {"ordinary/", "??", false}, {"standalone/", "??", false}, {"symlink/", "??", false}, {"missing/", "??", false}} {
		if got := nestedLinkedWorktree(root, tc.name, tc.status); got != tc.want {
			t.Fatalf("%q %q: %t", tc.name, tc.status, got)
		}
	}
	n, state, err := gitWorktreeState(t.Context(), root, []byte("?? linked/\x00?? ordinary/\x00"), nil)
	n2, state2, err2 := gitWorktreeState(t.Context(), root, []byte("?? ordinary/\x00"), nil)
	if err != nil || err2 != nil || n != 1 || n2 != n || state != state2 {
		t.Fatal("nested worktree contributed to fingerprint")
	}
}

func TestGitWorktreesFallbackAndPartialFailure(t *testing.T) {
	e, repo, _ := worktreeFixture(t)
	linked := path.Join(t.TempDir(), "linked")
	testGit(t, e, repo, "worktree", "add", "-b", "feat", linked)
	realGit, err := e.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	marker := path.Join(t.TempDir(), "fallback")
	tool := path.Join(t.TempDir(), "git")
	script := "#!/bin/sh\n" +
		"case \"$*\" in\n" +
		"*'worktree list --porcelain -z'*) : > " + shellQuote(marker) + "; exit 129;;\n" +
		"*'status --porcelain=v1'*)\n" +
		"  prev=; for arg do\n" +
		"    if [ \"$prev\" = '-C' ] && [ \"$arg\" = " + shellQuote(linked) + " ]; then exit 1; fi\n" +
		"    prev=$arg\n  done;;\nesac\n" +
		"exec " + shellQuote(realGit) + " \"$@\"\n"
	if err := os.WriteFile(tool, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	e.LookPath = func(name string) (string, error) {
		if name == "git" {
			return tool, nil
		}
		return "", exec.ErrNotFound
	}
	s := serveState{cli: &cli{env: e}}
	value, err := s.gitWorktrees(context.Background(), proto.GitWorktreesParams{Repo: repo})
	if err != nil {
		t.Fatal(err)
	}
	got := value.(proto.GitWorktreesResult)
	if _, err := os.Stat(marker); err != nil {
		t.Fatal("-z was not attempted")
	}
	if len(got.Worktrees) != 2 || got.Worktrees[0].Changes == nil || *got.Worktrees[0].Changes != 0 || got.Worktrees[0].State == nil || got.Worktrees[1].Changes != nil || got.Worktrees[1].State != nil {
		t.Fatalf("fallback/partial failure=%+v", got)
	}
}

func TestGitWorktreesTimeouts(t *testing.T) {
	e, repo, _ := worktreeFixture(t)
	linked := path.Join(t.TempDir(), "linked")
	testGit(t, e, repo, "worktree", "add", "-b", "feat", linked)
	realGit, err := e.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	for _, phase := range []string{"root", "list", "status", "list-failure"} {
		t.Run(phase, func(t *testing.T) {
			marker := path.Join(t.TempDir(), "fallback")
			tool := path.Join(t.TempDir(), "git")
			var intercept string
			switch phase {
			case "root":
				intercept = "*'rev-parse --show-toplevel'*) exec sleep 10;;\n"
			case "list":
				intercept = "*'worktree list --porcelain -z'*) exec sleep 10;;\n*'worktree list --porcelain'*) : > " + shellQuote(marker) + "; exit 1;;\n"
			case "status":
				intercept = "*'status --porcelain=v1'*) prev=; for arg do\n" +
					"if [ \"$prev\" = '-C' ] && [ \"$arg\" = " + shellQuote(linked) + " ]; then exec sleep 10; fi\nprev=$arg\ndone;;\n"
			case "list-failure":
				intercept = "*'worktree list'*) exit 1;;\n"
			}
			script := "#!/bin/sh\ncase \"$*\" in\n" + intercept + "esac\nexec " + shellQuote(realGit) + " \"$@\"\n"
			if err := os.WriteFile(tool, []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			env := e
			env.LookPath = func(string) (string, error) { return tool, nil }
			s := serveState{cli: &cli{env: env}}
			ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
			defer cancel()
			value, err := s.gitWorktrees(ctx, proto.GitWorktreesParams{Repo: repo})
			s.workers.Wait()
			if phase != "status" {
				requireCode(t, err, proto.CodeInternalError)
			} else {
				if err != nil {
					t.Fatal(err)
				}
				got := value.(proto.GitWorktreesResult)
				if len(got.Worktrees) != 2 || got.Worktrees[0].Changes == nil || got.Worktrees[1].Changes != nil || got.Worktrees[1].State != nil {
					t.Fatalf("partial timeout=%+v", got)
				}
			}
			if _, err := os.Stat(marker); !os.IsNotExist(err) {
				t.Fatal("timed out list should not fall back")
			}
		})
	}
}

func TestGitWorktreesBaseDivergence(t *testing.T) {
	e, repo, _ := worktreeFixture(t)
	linked := path.Join(repo, ".phroura/worktrees/feat")
	testGit(t, e, repo, "worktree", "add", "-b", "wt/feat", linked)
	// Advance main by 1 commit and feat by 2 commits so feat is ahead 2, behind 1.
	writeTestFile(t, path.Join(repo, "edit"), "main-2\n")
	testGit(t, e, repo, "add", "--", "edit")
	testGit(t, e, repo, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-m", "main-2")

	for _, msg := range []string{"feat-1", "feat-2"} {
		writeTestFile(t, path.Join(linked, "feat-"+msg), msg+"\n")
		testGit(t, e, linked, "add", "--", ".")
		testGit(t, e, linked, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-m", msg)
	}

	p := newServePeer(t, e)
	p.hello(t)
	var got proto.GitWorktreesResult
	if err := p.call(proto.MethodGitWorktrees, proto.GitWorktreesParams{Repo: repo}, &got); err != nil {
		t.Fatal(err)
	}
	byPath := map[string]proto.GitWorktree{}
	for _, w := range got.Worktrees {
		byPath[w.Path] = w
	}
	mainWT, featWT := byPath[repo], byPath[linked]
	if mainWT.Base != "main" || mainWT.BaseAhead == nil || *mainWT.BaseAhead != 0 || mainWT.BaseBehind == nil || *mainWT.BaseBehind != 0 {
		t.Fatalf("main base divergence=%+v", mainWT)
	}
	if featWT.Base != "main" || featWT.BaseAhead == nil || *featWT.BaseAhead != 2 || featWT.BaseBehind == nil || *featWT.BaseBehind != 1 {
		t.Fatalf("feat base divergence=%+v", featWT)
	}
}
