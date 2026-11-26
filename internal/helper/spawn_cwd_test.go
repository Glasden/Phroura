package helper

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path"
	"slices"
	"testing"

	"phroura/internal/proto"
)

func TestSpawnCheckCwd(t *testing.T) {
	e, repo, _ := worktreeFixture(t)
	linked := path.Join(t.TempDir(), "linked")
	testGit(t, e, repo, "worktree", "add", "-b", "spawn-test", linked)
	link := path.Join(t.TempDir(), "alias")
	if err := os.Symlink(linked, link); err != nil {
		t.Fatal(err)
	}
	tmux, runner, home := privateTmux(t, "/bin/sh")
	runner.env = tmux
	mustTmux(t, runner, "new-session", "-d", "-s", "ph-parent", "-c", repo)
	mustTmux(t, runner, "new-session", "-d", "-s", "ph-linked", "-c", linked)
	s := spawnTestState(tmux, runner)
	result, err := s.checkSpawnCwd(context.Background(), proto.AgentCheckCwdParams{CWD: link + "/.", ParentCWD: repo})
	if err != nil {
		t.Fatal(err)
	}
	r := result.(proto.AgentCheckCwdResult)
	if !r.SameRepo || r.CWD != linked || r.Worktree != linked || r.Repo != path.Join(repo, ".git") || !slices.Equal(r.Sessions, []string{"ph-linked"}) {
		t.Fatalf("cwd %+v", r)
	}
	for _, p := range []proto.AgentCheckCwdParams{{CWD: home, ParentCWD: repo}, {CWD: linked}, {CWD: linked, ParentCWD: home}} {
		raw, err := s.checkSpawnCwd(context.Background(), p)
		if err != nil || raw.(proto.AgentCheckCwdResult).SameRepo {
			t.Fatal(raw, err)
		}
	}
	for _, cwd := range []string{repo, linked, home} {
		raw, err := s.checkSpawnCwd(context.Background(), proto.AgentCheckCwdParams{CWD: cwd})
		if err != nil {
			t.Fatal(err)
		}
		r := raw.(proto.AgentCheckCwdResult)
		want := path.Join(repo, ".git")
		if cwd == home {
			want = ""
		}
		if r.Repo != want {
			t.Fatalf("cwd %s: repo %q, want %q", cwd, r.Repo, want)
		}
	}
	_, err = s.checkSpawnCwd(context.Background(), proto.AgentCheckCwdParams{CWD: path.Join(home, "missing")})
	requireCode(t, err, proto.CodeNotFound)
	// Inherited GIT_DIR must not turn another directory into the parent's repo.
	t.Setenv("GIT_DIR", path.Join(repo, ".git"))
	raw, err := s.checkSpawnCwd(context.Background(), proto.AgentCheckCwdParams{CWD: home, ParentCWD: repo})
	if err != nil || raw.(proto.AgentCheckCwdResult).SameRepo {
		t.Fatal(raw, err)
	}
	original := s.cli.env.LookPath
	s.cli.env.LookPath = func(name string) (string, error) {
		if name == "git" {
			return "", exec.ErrNotFound
		}
		return original(name)
	}
	raw, err = s.checkSpawnCwd(context.Background(), proto.AgentCheckCwdParams{CWD: linked, ParentCWD: repo})
	if err != nil {
		t.Fatal(err)
	}
	r = raw.(proto.AgentCheckCwdResult)
	if r.SameRepo || r.Repo != "" || r.Worktree != "" || !slices.Equal(r.Sessions, []string{"ph-linked"}) {
		t.Fatal(r)
	}
}
func TestSpawnServeMethodValidationAndNoTmux(t *testing.T) {
	e := Env{Getenv: mapEnv(map[string]string{"HOME": t.TempDir()}), LookPath: func(string) (string, error) { return "", exec.ErrNotFound }}
	p := newServePeer(t, e)
	p.hello(t)
	requireCode(t, p.call(proto.MethodAgentCheckCwd, proto.AgentCheckCwdParams{CWD: "relative"}, nil), proto.CodeInvalidParams)
	requireCode(t, p.call(proto.MethodAgentLaunch, proto.AgentLaunchParams{ID: "../bad"}, nil), proto.CodeInvalidParams)
	var r proto.AgentCheckCwdResult
	if err := p.call(proto.MethodAgentCheckCwd, proto.AgentCheckCwdParams{CWD: t.TempDir()}, &r); err != nil || r.SameRepo || r.Sessions == nil {
		t.Fatal(r, err)
	}
}

func TestSpawnCheckCwdQueryFailureIsNotSameRepo(t *testing.T) {
	home := t.TempDir()
	git := path.Join(home, "git")
	// Even with a successful toplevel query, failed common-dir queries cannot
	// canonicalize the empty string to the helper's own working directory.
	script := "#!/bin/sh\nfor arg do\n case $arg in\n --show-toplevel) printf '%s\\n' " + shellQuote(home) + "; exit 0;;\n --git-common-dir) exit 7;;\n esac\ndone\nexit 1\n"
	if err := os.WriteFile(git, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	e := Env{LookPath: func(name string) (string, error) {
		if name == "git" {
			return git, nil
		}
		return "", exec.ErrNotFound
	}}
	s := spawnTestState(e, tmuxRunner{env: e})
	raw, err := s.checkSpawnCwd(context.Background(), proto.AgentCheckCwdParams{CWD: home, ParentCWD: home})
	if err != nil || raw.(proto.AgentCheckCwdResult).SameRepo || raw.(proto.AgentCheckCwdResult).Repo != "" {
		t.Fatal(raw, err)
	}
}

func TestSpawnCheckCwdQueriesAtOnce(t *testing.T) {
	e, repo, _ := worktreeFixture(t)
	linked := path.Join(t.TempDir(), "linked")
	testGit(t, e, repo, "worktree", "add", "-b", "spawn-test", linked)
	entered := t.TempDir()
	// Each query waits until both have started: one after the other, the
	// first would wait out the budget and the child would not count as in
	// the parent's repo.
	wrapWorktreeGit(t, &e, `case "$*" in
  *rev-parse*)
    mktemp -p `+shellQuote(entered)+` > /dev/null
    while [ "$(ls `+shellQuote(entered)+` | wc -l)" -lt 2 ]; do sleep 0.02; done
    ;;
esac`)
	s := spawnTestState(e, tmuxRunner{env: e})
	raw, err := s.checkSpawnCwd(t.Context(), proto.AgentCheckCwdParams{CWD: linked, ParentCWD: repo})
	if err != nil {
		t.Fatal(err)
	}
	if r := raw.(proto.AgentCheckCwdResult); !r.SameRepo || r.Worktree != linked || r.Repo != path.Join(repo, ".git") {
		t.Fatalf("cwd %+v", r)
	}
	if calls, err := os.ReadDir(entered); err != nil || len(calls) != 2 {
		t.Fatalf("git calls %d, %v", len(calls), err)
	}
}

func TestSpawnCheckCwdRateLimited(t *testing.T) {
	s := spawnTestState(Env{}, tmuxRunner{})
	params, _ := json.Marshal(proto.AgentCheckCwdParams{CWD: "/"})
	check := func(ctx context.Context) error {
		_, err := s.handle(ctx, &proto.Request{Method: proto.MethodAgentCheckCwd, Params: params})
		return err
	}
	// The last free place is taken; a worker that cannot start gives it back.
	s.checkCwds.Store(maxCheckCwds - 1)
	stopped, cancel := context.WithCancel(t.Context())
	cancel()
	if err := check(stopped); !errors.Is(err, proto.ErrClosed) {
		t.Fatalf("last place: %v", err)
	}
	if got := s.checkCwds.Load(); got != maxCheckCwds-1 {
		t.Fatalf("checks in progress after a refused worker = %d", got)
	}
	s.checkCwds.Store(maxCheckCwds)
	requireCode(t, check(t.Context()), proto.CodeRateLimited)
	if got := s.checkCwds.Load(); got != maxCheckCwds {
		t.Fatalf("checks in progress = %d, want %d", got, maxCheckCwds)
	}
}

func TestSpawnCheckCwdUnreadableAnswerIsNotSameRepo(t *testing.T) {
	home := t.TempDir()
	git := path.Join(home, "git")
	e := Env{LookPath: func(name string) (string, error) {
		if name == "git" {
			return git, nil
		}
		return "", exec.ErrNotFound
	}}
	s := spawnTestState(e, tmuxRunner{env: e})
	for _, answer := range []string{
		// Old Git printed nothing for --show-toplevel outside a work tree:
		// with a newline in the common dir the lines would still add up.
		"false\\n%s\\n%s\\n",
		// Cut short: the last line has no end.
		"true\\n%s\\n%s",
	} {
		script := "#!/bin/sh\nprintf '" + answer + "' " + shellQuote(home) + " " + shellQuote(home) + "\n"
		if err := os.WriteFile(git, []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
		raw, err := s.checkSpawnCwd(t.Context(), proto.AgentCheckCwdParams{CWD: home, ParentCWD: home})
		if r, _ := raw.(proto.AgentCheckCwdResult); err != nil || r.SameRepo || r.Repo != "" || r.Worktree != "" {
			t.Fatalf("answer %q: %+v, %v", answer, raw, err)
		}
	}
}

func TestSpawnCheckCwdRepliesOutOfOrder(t *testing.T) {
	e, repo, _ := worktreeFixture(t)
	dir := t.TempDir()
	entered, release := path.Join(dir, "entered"), path.Join(dir, "release")
	wrapWorktreeGit(t, &e, `case "$*" in
  *rev-parse*)
    : > `+shellQuote(entered)+`
    while [ ! -e `+shellQuote(release)+` ]; do sleep 0.02; done
    ;;
esac`)
	p := newServePeer(t, e)
	p.hello(t)
	done := make(chan error, 1)
	go func() {
		var r proto.AgentCheckCwdResult
		done <- p.call(proto.MethodAgentCheckCwd, proto.AgentCheckCwdParams{CWD: repo, ParentCWD: repo}, &r)
	}()
	waitForWorktreeTest(t, "agent.checkCwd's git query", func() bool {
		_, err := os.Stat(entered)
		return err == nil
	})
	var launch proto.LaunchGetResult
	if err := p.call(proto.MethodLaunchGet, nil, &launch); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		t.Fatalf("agent.checkCwd replied before release: %v", err)
	default:
	}
	writeTestFile(t, release, "released")
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
