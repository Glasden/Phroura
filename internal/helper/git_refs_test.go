package helper

import (
	"context"
	"encoding/json"
	"fmt"
	"path"
	"slices"
	"strings"
	"testing"

	"phroura/internal/proto"
)

func TestGitRefsRemoteNames(t *testing.T) {
	e, repo := tempGit(t)
	s := serveState{cli: &cli{env: e}}
	encoded, err := json.Marshal(historyRefs(t, &s, repo))
	if err != nil || strings.Contains(string(encoded), `"remoteNames"`) {
		t.Fatalf("refs without remotes = %s, %v", encoded, err)
	}

	for _, name := range []string{"zulu", "nested/team", "alpha"} {
		testGit(t, e, repo, "remote", "add", name, "https://example.invalid/repo")
	}
	testGit(t, e, repo, "config", "remote.bad name.url", "https://example.invalid/repo")
	got := historyRefs(t, &s, repo)
	if !slices.Equal(got.RemoteNames, []string{"alpha", "nested/team", "zulu"}) || len(got.Remotes) != 0 {
		t.Fatalf("refs with configured remotes = %+v", got)
	}

	want := []string{"alpha"}
	for i := 0; i < proto.MaxGitRemoteNames; i++ {
		name := fmt.Sprintf("batch-%02d", i)
		testGit(t, e, repo, "remote", "add", name, "https://example.invalid/repo")
		if len(want) < proto.MaxGitRemoteNames {
			want = append(want, name)
		}
	}
	got = historyRefs(t, &s, repo)
	if !slices.Equal(got.RemoteNames, want) || got.Truncated {
		t.Fatalf("remote names = %v, truncated = %t, want %v", got.RemoteNames, got.Truncated, want)
	}
}

func historyRefs(t *testing.T, s *serveState, repo string) proto.GitRefsResult {
	t.Helper()
	v, e := s.gitRefs(context.Background(), proto.GitRefsParams{Repo: repo})
	if e != nil {
		t.Fatal(e)
	}
	return v.(proto.GitRefsResult)
}

func TestGitRefsTrackingWorktreeAndSort(t *testing.T) {
	e, repo := tempGit(t)
	first := historyCommit(t, e, repo, "root\n", 1700000000)
	testGit(t, e, repo, "remote", "add", "origin", "https://example.invalid/repo")
	testGit(t, e, repo, "update-ref", "refs/remotes/origin/main", first)
	testGit(t, e, repo, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	testGit(t, e, repo, "branch", "--set-upstream-to=origin/main", "main")
	testGit(t, e, repo, "branch", "aaa")
	linked := path.Join(t.TempDir(), "linked\n中文")
	testGit(t, e, repo, "worktree", "add", "-b", "feat", linked)
	last := historyCommit(t, e, linked, "new\n", 1700000010)
	testGit(t, e, repo, "branch", "--set-upstream-to=origin/main", "feat")
	s := serveState{cli: &cli{env: e}}
	got := historyRefs(t, &s, linked)
	if got.Default != "origin/main" || len(got.Branches) != 3 || len(got.Remotes) != 1 || got.Remotes[0].Name != "origin/main" || got.Remotes[0].Time != "2023-11-14T22:13:20Z" {
		t.Fatalf("refs=%+v", got)
	}
	feat := got.Branches[0]
	if feat.Name != "feat" || feat.Hash != last || !feat.Head || feat.Worktree != linked || feat.Upstream != "origin/main" || feat.Ahead == nil || *feat.Ahead != 1 || feat.Behind == nil || *feat.Behind != 0 {
		t.Fatalf("feat=%+v", feat)
	}
	if got.Branches[1].Name != "aaa" || got.Branches[1].Worktree != "" || got.Branches[2].Name != "main" || got.Branches[2].Worktree != repo || got.Branches[2].Head {
		t.Fatalf("sort/worktrees=%+v", got.Branches)
	}
	testGit(t, e, repo, "update-ref", "-d", "refs/remotes/origin/main")
	gone := historyRefs(t, &s, linked)
	if gone.Branches[0].Upstream != "origin/main" || gone.Branches[0].Ahead != nil || gone.Branches[0].Behind != nil {
		t.Fatalf("gone upstream=%+v", gone.Branches[0])
	}
}

func TestGitRefsDefaultAndUnborn(t *testing.T) {
	e, repo := tempGit(t)
	s := serveState{cli: &cli{env: e}}
	got := historyRefs(t, &s, repo)
	if got.Default != "" || got.Branches == nil || len(got.Branches) != 0 || got.Remotes == nil || len(got.Remotes) != 0 {
		t.Fatalf("unborn=%+v", got)
	}
	h := historyCommit(t, e, repo, "root\n", 1700000000)
	if historyRefs(t, &s, repo).Default != "main" {
		t.Fatal("main fallback")
	}
	testGit(t, e, repo, "branch", "master")
	testGit(t, e, repo, "remote", "add", "upstream", "https://example.invalid/repo")
	testGit(t, e, repo, "update-ref", "refs/remotes/upstream/default", h)
	testGit(t, e, repo, "symbolic-ref", "refs/remotes/upstream/HEAD", "refs/remotes/upstream/default")
	if historyRefs(t, &s, repo).Default != "upstream/default" {
		t.Fatal("sole remote HEAD")
	}
	testGit(t, e, repo, "remote", "add", "origin", "https://example.invalid/other")
	if historyRefs(t, &s, repo).Default != "main" {
		t.Fatal("origin has no HEAD: fallback")
	}
	testGit(t, e, repo, "update-ref", "refs/remotes/origin/default", h)
	testGit(t, e, repo, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/default")
	if historyRefs(t, &s, repo).Default != "origin/default" {
		t.Fatal("origin precedence")
	}
	testGit(t, e, repo, "remote", "remove", "origin")
	testGit(t, e, repo, "remote", "add", "second", "https://example.invalid/second")
	if historyRefs(t, &s, repo).Default != "main" {
		t.Fatal("multiple non-origin remotes must fall back")
	}
	testGit(t, e, repo, "symbolic-ref", "HEAD", "refs/heads/master")
	testGit(t, e, repo, "branch", "-D", "main")
	if historyRefs(t, &s, repo).Default != "master" {
		t.Fatal("master fallback")
	}
	testGit(t, e, repo, "symbolic-ref", "HEAD", "refs/heads/other")
	testGit(t, e, repo, "branch", "-D", "master")
	if historyRefs(t, &s, repo).Default != "" {
		t.Fatal("no default")
	}
	p := newServePeer(t, e)
	p.hello(t)
	requireCode(t, p.call(proto.MethodGitRefs, proto.GitRefsParams{Repo: t.TempDir()}, nil), proto.CodeNotFound)
	requireCode(t, p.call(proto.MethodGitRefs, proto.GitRefsParams{Repo: "relative"}, nil), proto.CodeInvalidParams)
}

func TestGitRefsLimits(t *testing.T) {
	e, repo := tempGit(t)
	h := historyCommit(t, e, repo, "root\n", 1700000000)
	var input strings.Builder
	for i := 0; i < proto.MaxGitRefs+1; i++ {
		fmt.Fprintf(&input, "update refs/heads/b%03d %s\nupdate refs/remotes/origin/b%03d %s\n", i, h, i, h)
	}
	g, _ := newGitRunner(e, repo)
	if _, err := g.runInput(context.Background(), strings.NewReader(input.String()), "update-ref", "--stdin"); err != nil {
		t.Fatal(err)
	}
	s := serveState{cli: &cli{env: e}}
	got := historyRefs(t, &s, repo)
	if !got.Truncated || len(got.Branches) != proto.MaxGitRefs || len(got.Remotes) != proto.MaxGitRefs || got.Branches[0].Name != "b000" || got.Remotes[0].Name != "origin/b000" {
		t.Fatalf("limits branches=%d remotes=%d truncated=%t", len(got.Branches), len(got.Remotes), got.Truncated)
	}
}
