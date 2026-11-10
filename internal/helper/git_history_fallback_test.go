package helper

import (
	"context"
	"os"
	"os/exec"
	"path"
	"slices"
	"testing"

	"phroura/internal/proto"
)

// Git before 2.36 has no "worktree list -z": the history of every branch
// and the branch list fall back to the line format, as git.worktrees does,
// and still see the linked worktree's HEAD and which branch it has.
func TestGitHistoryWithoutWorktreeZ(t *testing.T) {
	e, repo, _ := worktreeFixture(t)
	linked := path.Join(t.TempDir(), "linked")
	testGit(t, e, repo, "worktree", "add", "-b", "feat", linked)
	historyCommit(t, e, linked, "on feat", 1700000100)
	testGit(t, e, linked, "checkout", "--detach")
	historyCommit(t, e, linked, "detached", 1700000200)
	testGit(t, e, repo, "worktree", "add", "-b", "other", path.Join(t.TempDir(), "other"))
	realGit, err := e.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	marker := path.Join(t.TempDir(), "fallback")
	tool := path.Join(t.TempDir(), "git")
	script := "#!/bin/sh\n" +
		"case \"$*\" in\n" +
		"*'worktree list --porcelain -z'*) : > " + shellQuote(marker) + "; exit 129;;\n" +
		"esac\n" +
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
	value, err := s.gitLog(context.Background(), proto.GitLogParams{Repo: repo, All: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatal("-z was not attempted")
	}
	log := value.(proto.GitLogResult)
	if !slices.ContainsFunc(log.Commits, func(c proto.GitCommit) bool { return c.Subject == "detached" }) {
		t.Fatalf("the linked worktree's detached HEAD is not a start: %+v", log.Commits)
	}
	value, err = s.gitRefs(context.Background(), proto.GitRefsParams{Repo: repo})
	if err != nil {
		t.Fatal(err)
	}
	refs := value.(proto.GitRefsResult)
	i := slices.IndexFunc(refs.Branches, func(b proto.GitBranch) bool { return b.Name == "other" })
	if i < 0 || path.Base(refs.Branches[i].Worktree) != "other" {
		t.Fatalf("branches without -z: %+v", refs.Branches)
	}
	if j := slices.IndexFunc(refs.Branches, func(b proto.GitBranch) bool { return b.Name == "feat" }); j < 0 || refs.Branches[j].Worktree != "" {
		t.Fatalf("feat is checked out nowhere: %+v", refs.Branches)
	}
}
