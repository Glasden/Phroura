package helper

import (
	"context"
	"os"
	"os/exec"
	"path"
	"strings"
	"testing"
	"time"

	"phroura/internal/proto"
)

func TestGitHistoryReadSafetyAndErrors(t *testing.T) {
	e, repo := tempGit(t)
	writeTestFile(t, path.Join(repo, "file"), "root\n")
	first := historyCommit(t, e, repo, "root\n", 1700000000)
	writeTestFile(t, path.Join(repo, "file"), "next\n")
	second := historyCommit(t, e, repo, "next\n", 1700000010)
	marker := path.Join(t.TempDir(), "executed")
	program := path.Join(t.TempDir(), "forbidden")
	writeTestFile(t, program, "#!/bin/sh\ntouch "+shellQuote(marker)+"\nexit 1\n")
	if err := os.Chmod(program, 0700); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"gpg.program", "core.fsmonitor", "diff.external", "diff.mark.textconv", "filter.mark.clean", "filter.mark.process", "core.hooksPath"} {
		testGit(t, e, repo, "config", key, program)
	}
	testGit(t, e, repo, "config", "log.showSignature", "true")
	testGit(t, e, repo, "config", "log.mailmap", "true")
	testGit(t, e, repo, "config", "i18n.logOutputEncoding", "ISO-8859-1")
	writeTestFile(t, path.Join(repo, ".gitattributes"), "file diff=mark filter=mark\n")
	// Force a real gpg verification opportunity, without running a signing
	// program: replace the tip with a commit containing a synthetic signature.
	g, _ := newGitRunner(e, repo)
	raw := testGit(t, e, repo, "cat-file", "commit", second)
	header, body, _ := strings.Cut(raw, "\n\n")
	signed, err := g.runInput(context.Background(), strings.NewReader(header+"\ngpgsig -----BEGIN PGP SIGNATURE-----\n invalid\n -----END PGP SIGNATURE-----\n\n"+body), "hash-object", "-t", "commit", "-w", "--stdin")
	if err != nil {
		t.Fatal(err)
	}
	second = strings.TrimSpace(string(signed))
	testGit(t, e, repo, "update-ref", "refs/heads/main", second)
	before := testGit(t, e, repo, "count-objects", "-v")
	index := path.Join(repo, ".git/index")
	indexInfo, err := os.Stat(index)
	if err != nil {
		t.Fatal(err)
	}
	s := serveState{cli: &cli{env: e}}
	got := historyLog(t, &s, proto.GitLogParams{Repo: repo, All: true, Body: true})
	if got.Commits[0].Author != "Original Author" {
		t.Fatal("mailmap author changed")
	}
	historyRefs(t, &s, repo)
	historyChanges(t, &s, proto.GitChangesParams{Repo: repo, Base: first, Head: second})
	historyVersions(t, &s, proto.GitFileVersionsParams{Repo: repo, Path: "file", Base: first, Head: second})
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("repository-configured program ran")
	}
	if after := testGit(t, e, repo, "count-objects", "-v"); after != before {
		t.Fatal("read wrote objects")
	}
	after, err := os.Stat(index)
	if err != nil || !after.ModTime().Equal(indexInfo.ModTime()) {
		t.Fatal("read wrote index")
	}
}

func TestGitHistoryTimeoutsAndFailures(t *testing.T) {
	e, repo := tempGit(t)
	historyCommit(t, e, repo, "root\n", 1700000000)
	real, _ := e.LookPath("git")
	for _, phase := range []string{"root", "refs", "log", "worktrees", "log-failure", "refs-failure"} {
		t.Run(phase, func(t *testing.T) {
			pattern := "*'rev-parse --show-toplevel'*"
			action := "exec sleep 10"
			switch phase {
			case "refs", "refs-failure":
				pattern = "*'for-each-ref'*"
			case "log", "log-failure":
				pattern = "*' log '*"
			case "worktrees":
				pattern = "*'worktree list'*"
			}
			if strings.HasSuffix(phase, "failure") {
				action = "exit 1"
			}
			tool := path.Join(t.TempDir(), "git")
			writeTestFile(t, tool, "#!/bin/sh\ncase \"$*\" in "+pattern+") "+action+";; esac\nexec "+shellQuote(real)+" \"$@\"\n")
			if err := os.Chmod(tool, 0700); err != nil {
				t.Fatal(err)
			}
			env := e
			env.LookPath = func(string) (string, error) { return tool, nil }
			s := serveState{cli: &cli{env: env}}
			ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
			defer cancel()
			_, err := s.gitLog(ctx, proto.GitLogParams{Repo: repo, All: true})
			requireCode(t, err, proto.CodeInternalError)
			if phase == "log" || phase == "log-failure" {
				return
			}
			ctx2, cancel2 := context.WithTimeout(context.Background(), 150*time.Millisecond)
			defer cancel2()
			_, err = s.gitRefs(ctx2, proto.GitRefsParams{Repo: repo})
			requireCode(t, err, proto.CodeInternalError)
		})
	}
}

func TestGitLogCurrentRepositoryTiming(t *testing.T) {
	// This read-only measurement is also the requested check against this tree.
	executable, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git unavailable")
	}
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	e := osEnv()
	e.LookPath = func(string) (string, error) { return executable, nil }
	s := serveState{cli: &cli{env: e}}
	started := time.Now()
	v, err := s.gitLog(context.Background(), proto.GitLogParams{Repo: cwd, All: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("current repository all:true: %s, %d commits, more=%t", time.Since(started), len(v.(proto.GitLogResult).Commits), v.(proto.GitLogResult).More)
}
