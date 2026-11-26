//go:build linux

package helper

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"reflect"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"phroura/internal/proto"
)

func gitWriteFixture(t *testing.T) (Env, string, *serveState) {
	t.Helper()
	e, repo := tempGit(t)
	testGit(t, e, repo, "config", "user.name", "Test")
	testGit(t, e, repo, "config", "user.email", "test@example.invalid")
	testGit(t, e, repo, "config", "commit.gpgsign", "false")
	t.Setenv("SHELL", "/unknown")
	return e, repo, &serveState{cli: &cli{env: e, stderr: &syncWriter{w: io.Discard}}}
}
func runGitTestJob(t *testing.T, s *serveState, repo string, p proto.GitRunParams) proto.GitJob {
	t.Helper()
	p.Repo = repo
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	g, err := newServeGitRunner(s.cli.env, repo)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	j := &gitJob{id: "gj_1", p: p, g: g, ctx: ctx, cancel: cancel}
	return s.executeGitJob(j, gitWriteEnv(s.cli.env.Environ()), proto.GitEnvServe)
}
func gitJobDone(t *testing.T, j proto.GitJob) {
	t.Helper()
	if j.State != proto.GitJobDone {
		t.Fatalf("job state=%s reason=%s exit=%v output=%q", j.State, j.Reason, j.Exit, j.Output)
	}
}
func gitReadFile(t *testing.T, repo, name string) string {
	t.Helper()
	b, err := os.ReadFile(path.Join(repo, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestGitSplitReadsAndVersions(t *testing.T) {
	e, repo, s := gitWriteFixture(t)
	writeTestFile(t, path.Join(repo, "file"), "a\nb\n")
	testGit(t, e, repo, "add", "file")
	// Unborn HEAD is a valid split base.
	v := historyVersions(t, s, proto.GitFileVersionsParams{Repo: repo, Path: "file", Split: true})
	if v.Old == nil || *v.Old != "a\nb\n" || !v.Hunks {
		t.Fatalf("unborn: %+v", v)
	}
	gitJobDone(t, runGitTestJob(t, s, repo, proto.GitRunParams{Op: "commit", Message: "base"}))
	writeTestFile(t, path.Join(repo, "file"), "A\nb\nadded\n")
	testGit(t, e, repo, "add", "file")
	writeTestFile(t, path.Join(repo, "file"), "A\nB\nadded\nmore\n")
	changes := historyChanges(t, s, proto.GitChangesParams{Repo: repo, Split: true})
	if len(changes.Files) != 2 {
		t.Fatalf("files=%+v", changes.Files)
	}
	for _, f := range changes.Files {
		if f.Status != "M" || f.Additions != 2 || f.Deletions != 1 {
			t.Fatalf("file=%+v", f)
		}
	}
	v = historyVersions(t, s, proto.GitFileVersionsParams{Repo: repo, Path: "file", Split: true})
	if *v.Old != "A\nb\nadded\n" || !v.Hunks {
		t.Fatalf("versions=%+v", v)
	}
	if v.OldID != fmt.Sprintf("%x", sha256.Sum256([]byte(*v.Old))) || v.NewID != fmt.Sprintf("%x", sha256.Sum256([]byte(*v.New))) {
		t.Fatal("hashes do not describe returned bytes")
	}
	for _, tc := range []struct {
		name, contents, attrs string
		null                  bool
	}{
		{"cr", "A\r\nb\n", "", false}, {"lfs", "abc\n", "file filter=lfs\n", false},
		{"ident", "abc\n", "file ident\n", false}, {"encoding", "abc\n", "file working-tree-encoding=UTF-8\n", false},
		{"null", "abc\n", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writeTestFile(t, path.Join(repo, "file"), tc.contents)
			writeTestFile(t, path.Join(repo, ".gitattributes"), tc.attrs)
			name := "file"
			if tc.null {
				name = "untracked"
				writeTestFile(t, path.Join(repo, name), tc.contents)
			}
			got := historyVersions(t, s, proto.GitFileVersionsParams{Repo: repo, Path: name, Split: true})
			if got.Hunks {
				t.Fatalf("unsafe hunk: %s", tc.name)
			}
		})
	}
}
func TestGitSplitDoesNotRunCleanFilter(t *testing.T) {
	e, repo, s := gitWriteFixture(t)
	writeTestFile(t, path.Join(repo, "file"), "base\n")
	testGit(t, e, repo, "add", "file")
	gitJobDone(t, runGitTestJob(t, s, repo, proto.GitRunParams{Op: "commit", Message: "base"}))
	marker := path.Join(t.TempDir(), "called")
	testGit(t, e, repo, "config", "filter.trap.clean", "touch "+shellQuote(marker)+"; cat")
	testGit(t, e, repo, "config", "filter.trap.process", "touch "+shellQuote(marker)+"; exit 1")
	testGit(t, e, repo, "config", "filter.trap.required", "true")
	writeTestFile(t, path.Join(repo, ".gitattributes"), "file filter=trap\n")
	writeTestFile(t, path.Join(repo, "file"), "changed\n")
	historyChanges(t, s, proto.GitChangesParams{Repo: repo, Split: true})
	historyVersions(t, s, proto.GitFileVersionsParams{Repo: repo, Path: "file", Split: true})
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("read executed clean/process filter")
	}
}
func TestGitRunFileOperations(t *testing.T) {
	e, repo, s := gitWriteFixture(t)
	writeTestFile(t, path.Join(repo, "file"), "base\n")
	gitJobDone(t, runGitTestJob(t, s, repo, proto.GitRunParams{Op: "commit", Paths: []string{"file"}, Message: "root"}))
	writeTestFile(t, path.Join(repo, "file"), "staged\n")
	gitJobDone(t, runGitTestJob(t, s, repo, proto.GitRunParams{Op: "stage", Paths: []string{"file"}}))
	if testGit(t, e, repo, "show", ":0:file") != "staged\n" {
		t.Fatal("stage")
	}
	gitJobDone(t, runGitTestJob(t, s, repo, proto.GitRunParams{Op: "unstage", Paths: []string{"file"}}))
	if testGit(t, e, repo, "show", ":0:file") != "base\n" {
		t.Fatal("unstage")
	}
	gitJobDone(t, runGitTestJob(t, s, repo, proto.GitRunParams{Op: "discard", Paths: []string{"file"}}))
	if gitReadFile(t, repo, "file") != "base\n" {
		t.Fatal("discard")
	}
	if err := os.Rename(path.Join(repo, "file"), path.Join(repo, "renamed")); err != nil {
		t.Fatal(err)
	}
	gitJobDone(t, runGitTestJob(t, s, repo, proto.GitRunParams{Op: "stage", Paths: []string{"file", "renamed"}}))
	gitJobDone(t, runGitTestJob(t, s, repo, proto.GitRunParams{Op: "unstage", Paths: []string{"file", "renamed"}}))
	if testGit(t, e, repo, "show", ":0:file") != "base\n" {
		t.Fatal("rename unstage")
	}
	writeTestFile(t, path.Join(repo, "loose"), "loose")
	if err := os.Symlink("/outside", path.Join(repo, "link")); err != nil {
		t.Fatal(err)
	}
	gitJobDone(t, runGitTestJob(t, s, repo, proto.GitRunParams{Op: "discard", Untracked: []string{"loose", "link", "loose"}}))
	if _, err := os.Lstat(path.Join(repo, "link")); !os.IsNotExist(err) {
		t.Fatal("link not removed")
	}
	writeTestFile(t, path.Join(repo, "file"), "changed\n")
	writeTestFile(t, path.Join(repo, "keep"), "keep")
	j := runGitTestJob(t, s, repo, proto.GitRunParams{Op: "discard", Paths: []string{"file"}, Untracked: []string{"keep", "file"}})
	if j.Reason != proto.GitJobChanged || j.Exit != nil || gitReadFile(t, repo, "file") != "changed\n" || gitReadFile(t, repo, "keep") != "keep" {
		t.Fatalf("validation must be atomic: %+v", j)
	}
}
func TestGitRunCommitAmendAndPushed(t *testing.T) {
	e, repo, s := gitWriteFixture(t)
	writeTestFile(t, path.Join(repo, "a"), "a\n")
	writeTestFile(t, path.Join(repo, "b"), "b\n")
	j := runGitTestJob(t, s, repo, proto.GitRunParams{Op: "commit", Paths: []string{"a", "b"}, Message: "root\n\nbody"})
	gitJobDone(t, j)
	if j.Commit == nil || j.Commit.Files != 2 || j.Commit.Hash != strings.TrimSpace(testGit(t, e, repo, "rev-parse", "HEAD")) {
		t.Fatalf("root commit=%+v", j.Commit)
	}
	writeTestFile(t, path.Join(repo, "a"), "A\n")
	testGit(t, e, repo, "add", "a")
	j = runGitTestJob(t, s, repo, proto.GitRunParams{Op: "commit", Message: "next"})
	gitJobDone(t, j)
	if j.Commit == nil || j.Commit.Files != 1 {
		t.Fatalf("commit=%+v", j.Commit)
	}
	j = runGitTestJob(t, s, repo, proto.GitRunParams{Op: "commit", Message: "amended", Amend: true})
	gitJobDone(t, j)
	if j.Commit == nil || j.Commit.Files != 1 {
		t.Fatal("amend files")
	}
	remote := t.TempDir()
	testGit(t, e, remote, "init", "--bare")
	testGit(t, e, repo, "remote", "add", "origin", remote)
	testGit(t, e, repo, "push", "origin", "HEAD:main")
	before := testGit(t, e, repo, "rev-parse", "HEAD")
	j = runGitTestJob(t, s, repo, proto.GitRunParams{Op: "commit", Message: "rejected", Amend: true})
	if j.Reason != proto.GitJobPushed || j.Exit != nil || testGit(t, e, repo, "rev-parse", "HEAD") != before {
		t.Fatalf("pushed: %+v", j)
	}
}
func TestGitRunHunksAndStale(t *testing.T) {
	for _, op := range []string{"stage", "unstage", "discard"} {
		t.Run(op, func(t *testing.T) {
			e, repo, s := gitWriteFixture(t)
			old, new := "a\nb\nc\n", "a\nB\nc\n"
			writeTestFile(t, path.Join(repo, "file"), old)
			gitJobDone(t, runGitTestJob(t, s, repo, proto.GitRunParams{Op: "commit", Paths: []string{"file"}, Message: "base"}))
			writeTestFile(t, path.Join(repo, "file"), new)
			if op == "unstage" {
				testGit(t, e, repo, "add", "file")
			}
			v := historyVersions(t, s, proto.GitFileVersionsParams{Repo: repo, Path: "file", Split: true, Staged: op == "unstage"})
			p := proto.GitRunParams{Op: op, Path: "file", Hunk: &proto.GitHunk{OldStart: 1, OldEnd: 2, NewStart: 1, NewEnd: 2}, Versions: &proto.GitVersions{Old: v.OldID, New: v.NewID}}
			gitJobDone(t, runGitTestJob(t, s, repo, p))
			want := old
			if op == "stage" {
				want = new
			}
			if testGit(t, e, repo, "show", ":0:file") != want {
				t.Fatal("wrong index")
			}
			want = new
			if op == "discard" {
				want = old
			}
			if gitReadFile(t, repo, "file") != want {
				t.Fatal("wrong worktree")
			}
			j := runGitTestJob(t, s, repo, p)
			if j.Reason != "changed" || j.Exit != nil {
				t.Fatalf("stale: %+v", j)
			}
		})
	}
	t.Run("repeated context", func(t *testing.T) {
		e, repo, s := gitWriteFixture(t)
		block := "x1\nx2\nx3\nx4\nx5\nx6\nx7\n"
		old := block + "---\n" + block
		new := block + "---\n" + strings.Replace(block, "x4", "X4", 1)
		writeTestFile(t, path.Join(repo, "file"), old)
		gitJobDone(t, runGitTestJob(t, s, repo, proto.GitRunParams{Op: "commit", Paths: []string{"file"}, Message: "base"}))
		writeTestFile(t, path.Join(repo, "file"), new)
		v := historyVersions(t, s, proto.GitFileVersionsParams{Repo: repo, Path: "file", Split: true})
		writeTestFile(t, path.Join(repo, "file"), block+"---\n")
		testGit(t, e, repo, "add", "file")
		writeTestFile(t, path.Join(repo, "file"), new)
		p := proto.GitRunParams{Op: "stage", Path: "file", Hunk: &proto.GitHunk{OldStart: 11, OldEnd: 12, NewStart: 11, NewEnd: 12}, Versions: &proto.GitVersions{Old: v.OldID, New: v.NewID}}
		j := runGitTestJob(t, s, repo, p)
		if j.Reason != "changed" || testGit(t, e, repo, "show", ":0:file") != block+"---\n" {
			t.Fatalf("stale duplicate context: %+v", j)
		}
	})
}
func TestGitRunCommandProtocolTable(t *testing.T) {
	doc, err := os.ReadFile("../../docs/protocol.md")
	if err != nil {
		t.Fatal(err)
	}
	_, section, ok := strings.Cut(string(doc), "**命令表**")
	if !ok {
		t.Fatal("missing command table")
	}
	section, _, _ = strings.Cut(section, "- 表和 helper")
	var rows [][]string
	for _, line := range strings.Split(section, "\n") {
		if !strings.HasPrefix(line, "| `") {
			continue
		}
		var cells []string
		for _, cell := range strings.Split(line, "|")[1:5] {
			cells = append(cells, strings.TrimSpace(strings.ReplaceAll(cell, "`", "")))
		}
		rows = append(rows, cells)
	}
	var want [][]string
	alternateLabels := map[string]string{proto.GitRunCommit: "amend", proto.GitRunBranchCreate: "track", proto.GitRunBranchDelete: "force"}
	for _, r := range gitRunCommands {
		want = append(want, []string{r.op, r.form, r.command, r.stdin})
		if r.argv == nil {
			continue
		}
		command := strings.Join(gitRunArgv(r.op, r.form, false), " ")
		if r.alternate != nil {
			label, ok := alternateLabels[r.op]
			if !ok {
				t.Fatalf("missing alternate label: %s/%s", r.op, r.form)
			}
			command += "；" + label + " 时 " + strings.Join(gitRunArgv(r.op, r.form, true), " ")
		}
		if command != r.command {
			t.Fatalf("argv diverged: %s/%s", r.op, r.form)
		}
	}
	if !reflect.DeepEqual(rows, want) {
		t.Fatalf("protocol table=%v, implementation=%v", rows, want)
	}
}
func gitPeerRun(t *testing.T, p *servePeer, params proto.GitRunParams) string {
	t.Helper()
	var r proto.GitRunResult
	if err := p.call(proto.MethodGitRun, params, &r); err != nil {
		t.Fatal(err)
	}
	return r.Job
}
func gitPeerJob(t *testing.T, p *servePeer) proto.GitJob {
	t.Helper()
	for {
		select {
		case n := <-p.notifications:
			if n.method == proto.NotifyGitJob {
				var j proto.GitJob
				if err := json.Unmarshal(n.raw, &j); err != nil {
					t.Fatal(err)
				}
				return j
			}
		case <-p.ctx.Done():
			t.Fatal("no job event")
			return proto.GitJob{}
		}
	}
}
func gitWaitFile(t *testing.T, name string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(name); err == nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("process did not reach hook")
}
func gitHook(t *testing.T, repo, script string) {
	t.Helper()
	file := path.Join(repo, ".git/hooks/pre-commit")
	writeTestFile(t, file, "#!/bin/sh\n"+script+"\n")
	if err := os.Chmod(file, 0700); err != nil {
		t.Fatal(err)
	}
}
func TestGitJobBusyWorktreesCancelAndShutdown(t *testing.T) {
	e, repo, s := gitWriteFixture(t)
	writeTestFile(t, path.Join(repo, "file"), "a")
	gitJobDone(t, runGitTestJob(t, s, repo, proto.GitRunParams{Op: "commit", Paths: []string{"file"}, Message: "root"}))
	other := path.Join(t.TempDir(), "worktree")
	testGit(t, e, repo, "worktree", "add", "-b", "other", other)
	pidFile := path.Join(t.TempDir(), "pid")
	gitHook(t, repo, "echo $$ > "+shellQuote(pidFile)+"\nsleep 30")
	p := newServePeer(t, e)
	p.hello(t)
	id := gitPeerRun(t, p, proto.GitRunParams{Repo: repo, Op: "commit", Message: "slow"})
	gitWaitFile(t, pidFile)
	for _, dir := range []string{repo, other} {
		err := p.call(proto.MethodGitRun, proto.GitRunParams{Repo: dir, Op: "stage", Paths: []string{"file"}}, nil)
		pe := requireCode(t, err, proto.CodeBusy)
		if pe.Data["job"] != id {
			t.Fatalf("busy job=%v", pe.Data)
		}
	}
	if err := p.call(proto.MethodGitCancel, proto.GitCancelParams{Job: id}, nil); err != nil {
		t.Fatal(err)
	}
	j := gitPeerJob(t, p)
	if j.State != "canceled" || j.Exit != nil {
		t.Fatalf("cancel: %+v", j)
	}
	requireCode(t, p.call(proto.MethodGitCancel, proto.GitCancelParams{Job: id}, nil), proto.CodeNotFound)
	// A second live job is killed before serve returns on disconnection.
	os.Remove(pidFile)
	gitPeerRun(t, p, proto.GitRunParams{Repo: repo, Op: "commit", Message: "shutdown"})
	gitWaitFile(t, pidFile)
	p.conn.Close()
	// Cleanup owns the receive on p.exited; wait for the hook to disappear.
	pid := strings.TrimSpace(gitReadFile(t, path.Dir(pidFile), path.Base(pidFile)))
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		b, _ := os.ReadFile("/proc/" + pid + "/stat")
		if len(b) == 0 || strings.Contains(string(b), ") Z ") {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("hook survived serve shutdown")
}
func TestGitJobTimeoutTailSigningAndBackground(t *testing.T) {
	t.Run("timeout", func(t *testing.T) {
		old := gitJobTimeout
		gitJobTimeout = 80 * time.Millisecond
		defer func() { gitJobTimeout = old }()
		_, repo, s := gitWriteFixture(t)
		gitHook(t, repo, "sleep 30")
		j := runGitTestJob(t, s, repo, proto.GitRunParams{Op: "commit", Message: "slow"})
		if j.Reason != "timeout" || j.State != "failed" || j.Exit != nil {
			t.Fatalf("timeout: %+v", j)
		}
	})
	t.Run("tail", func(t *testing.T) {
		_, repo, s := gitWriteFixture(t)
		gitHook(t, repo, "printf 'SECRET-FIRST\\n'; head -c 100000 /dev/zero | tr '\\000' x; printf 'TAIL-END\\n' >&2; exit 1")
		j := runGitTestJob(t, s, repo, proto.GitRunParams{Op: "commit", Message: "output"})
		if !j.OutputTruncated || len(j.Output) > proto.MaxGitJobOutput || strings.Contains(j.Output, "SECRET-FIRST") || !strings.HasSuffix(j.Output, "TAIL-END\n") {
			t.Fatal("output tail bounds/order")
		}
	})
	t.Run("sign", func(t *testing.T) {
		e, repo, s := gitWriteFixture(t)
		writeTestFile(t, path.Join(repo, "file"), "a")
		testGit(t, e, repo, "add", "file")
		program := path.Join(t.TempDir(), "gpg")
		writeTestFile(t, program, "#!/bin/sh\necho '[GNUPG:] FAILURE sign' >&2\nexit 1\n")
		os.Chmod(program, 0700)
		testGit(t, e, repo, "config", "gpg.program", program)
		testGit(t, e, repo, "config", "commit.gpgsign", "true")
		testGit(t, e, repo, "config", "user.signingkey", "test")
		j := runGitTestJob(t, s, repo, proto.GitRunParams{Op: "commit", Message: "sign"})
		if j.Reason != "sign" {
			t.Fatalf("sign=%+v", j)
		}
	})
	t.Run("background", func(t *testing.T) {
		_, repo, s := gitWriteFixture(t)
		pid := path.Join(t.TempDir(), "pid")
		gitHook(t, repo, "sleep 20 &\necho $! > "+shellQuote(pid)+"\nexit 1")
		start := time.Now()
		j := runGitTestJob(t, s, repo, proto.GitRunParams{Op: "commit", Message: strings.Repeat("message", 9000)})
		if time.Since(start) > 3*time.Second || j.Exit == nil || *j.Exit != 1 {
			t.Fatalf("background: %+v", j)
		}
		// Product deliberately leaves normally detached hook children running.
		b := strings.TrimSpace(gitReadFile(t, path.Dir(pid), path.Base(pid)))
		killTestPID(t, b)
	})
}

func TestGitJobGlobalLimit(t *testing.T) {
	e, repo, _ := gitWriteFixture(t)
	repos := []string{repo}
	for range 4 {
		dir := t.TempDir()
		testGit(t, e, dir, "init", "-b", "main")
		testGit(t, e, dir, "config", "user.name", "Test")
		testGit(t, e, dir, "config", "user.email", "test@example.invalid")
		testGit(t, e, dir, "config", "commit.gpgsign", "false")
		repos = append(repos, dir)
	}
	p := newServePeer(t, e)
	p.hello(t)
	var ids []string
	for _, dir := range repos[:4] {
		ready := path.Join(dir, "ready")
		gitHook(t, dir, "touch "+shellQuote(ready)+"\nsleep 30")
		ids = append(ids, gitPeerRun(t, p, proto.GitRunParams{Repo: dir, Op: "commit", Message: "waiting"}))
		gitWaitFile(t, ready)
	}
	requireCode(t, p.call(proto.MethodGitRun, proto.GitRunParams{Repo: repos[4], Op: "commit", Message: "fifth"}, nil), proto.CodeBusy)
	for _, id := range ids {
		if err := p.call(proto.MethodGitCancel, proto.GitCancelParams{Job: id}, nil); err != nil {
			t.Fatal(err)
		}
	}
	for range ids {
		if j := gitPeerJob(t, p); j.State != "canceled" {
			t.Fatalf("job=%+v", j)
		}
	}
}
func TestGitRunHunkSynchronousErrorsAndChanged(t *testing.T) {
	e, repo, s := gitWriteFixture(t)
	writeTestFile(t, path.Join(repo, "file"), "a\nb\n")
	gitJobDone(t, runGitTestJob(t, s, repo, proto.GitRunParams{Op: "commit", Paths: []string{"file"}, Message: "root"}))
	writeTestFile(t, path.Join(repo, "file"), "a\nB\n")
	v := historyVersions(t, s, proto.GitFileVersionsParams{Repo: repo, Path: "file", Split: true})
	p := newServePeer(t, e)
	p.hello(t)
	params := proto.GitRunParams{Repo: repo, Op: "stage", Path: "file", Hunk: &proto.GitHunk{OldStart: 0, OldEnd: 20, NewStart: 0, NewEnd: 20}, Versions: &proto.GitVersions{Old: v.OldID, New: v.NewID}}
	requireCode(t, p.call(proto.MethodGitRun, params, nil), proto.CodeInvalidParams)
	// A mismatch takes precedence over now-out-of-range line numbers.
	params.Versions.New = "stale"
	gitPeerRun(t, p, params)
	j := gitPeerJob(t, p)
	if j.Reason != "changed" || j.Exit != nil {
		t.Fatalf("stale=%+v", j)
	}
	if testGit(t, e, repo, "show", ":0:file") != "a\nb\n" {
		t.Fatal("stale job changed index")
	}
	params.Hunk = &proto.GitHunk{OldStart: 1, OldEnd: 2, NewStart: 1, NewEnd: 2}
	params.Versions.New = v.NewID
	writeTestFile(t, path.Join(repo, ".gitattributes"), "file filter=lfs\n")
	requireCode(t, p.call(proto.MethodGitRun, params, nil), proto.CodeInvalidParams)
}
func TestGitRunUnsupportedVersion(t *testing.T) {
	e, repo, _ := gitWriteFixture(t)
	executable := path.Join(t.TempDir(), "git")
	writeTestFile(t, executable, "#!/bin/sh\necho 'git version 2.24.4'\n")
	os.Chmod(executable, 0700)
	e.LookPath = func(string) (string, error) { return executable, nil }
	p := newServePeer(t, e)
	p.hello(t)
	requireCode(t, p.call(proto.MethodGitRun, proto.GitRunParams{Repo: repo, Op: "stage", Paths: []string{"file"}}, nil), proto.CodeUnsupported)
}
func TestGitJobLogsOmitOutputMessageAndEnvironment(t *testing.T) {
	e, repo, _ := gitWriteFixture(t)
	const sentinel = "GIT-PRIVATE-SENTINEL"
	t.Setenv("PHROURA_TEST_PRIVATE", sentinel)
	gitHook(t, repo, "echo '"+sentinel+"'; exit 1")
	p := newServePeer(t, e)
	p.hello(t)
	gitPeerRun(t, p, proto.GitRunParams{Repo: repo, Op: "commit", Message: sentinel})
	j := gitPeerJob(t, p)
	if !strings.Contains(j.Output, sentinel) {
		t.Fatal("job did not carry output")
	}
	if strings.Contains(p.logs.String(), sentinel) {
		t.Fatal("serve stderr leaked private value")
	}
	home, _ := e.homeDir()
	b, err := os.ReadFile(path.Join(home, ".phroura/logs/serve.log"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), sentinel) {
		t.Fatal("serve file log leaked private value")
	}
}

func TestGitJobCancellationEscalatesAndReapsSession(t *testing.T) {
	old := gitCancelGrace
	gitCancelGrace = 80 * time.Millisecond
	defer func() { gitCancelGrace = old }()
	e, repo, _ := gitWriteFixture(t)
	pidFile := path.Join(t.TempDir(), "pid")
	gitHook(t, repo, "trap '' TERM\necho $$ > "+shellQuote(pidFile)+"\nsleep 30")
	p := newServePeer(t, e)
	p.hello(t)
	id := gitPeerRun(t, p, proto.GitRunParams{Repo: repo, Op: "commit", Message: "cancel"})
	gitWaitFile(t, pidFile)
	pid := strings.TrimSpace(gitReadFile(t, path.Dir(pidFile), path.Base(pidFile)))
	if err := p.call(proto.MethodGitCancel, proto.GitCancelParams{Job: id}, nil); err != nil {
		t.Fatal(err)
	}
	j := gitPeerJob(t, p)
	if j.State != "canceled" || j.Exit != nil {
		t.Fatalf("job=%+v", j)
	}
	assertGitPIDGone(t, pid)
}

func TestGitWriteProcessCompletedCancellationCleanup(t *testing.T) {
	old := gitCancelGrace
	gitCancelGrace = 20 * time.Millisecond
	defer func() { gitCancelGrace = old }()
	for _, canceled := range []bool{false, true} {
		t.Run(strconv.FormatBool(canceled), func(t *testing.T) {
			marker := path.Join(t.TempDir(), "ready")
			cmd := exec.Command("/bin/sh", "-c", "trap '' TERM\nsleep 30 &\necho ready > "+shellQuote(marker)+"\nexit 0")
			gitSession(cmd)
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			sid := cmd.Process.Pid
			t.Cleanup(func() { gitStopSession(sid, 0) })
			if err := cmd.Wait(); err != nil {
				t.Fatal(err)
			}
			gitWaitFile(t, marker)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if canceled {
				cancel()
			}
			// The leader has already exited and been reaped. Exercise the step
			// after Wait directly, independent of which ready channel won.
			if err := gitStopCanceledSession(ctx, sid); err != ctx.Err() {
				t.Fatalf("cleanup error=%v, want %v", err, ctx.Err())
			}
			pids := gitSessionPids(sid)
			if canceled && len(pids) != 0 {
				t.Fatalf("canceled session survived: %v", pids)
			}
			if !canceled && len(pids) == 0 {
				t.Fatal("normal completion killed session children")
			}
		})
	}
}

func TestGitJobCancellationReapsForkingGroups(t *testing.T) {
	old := gitCancelGrace
	gitCancelGrace = 80 * time.Millisecond
	defer func() { gitCancelGrace = old }()
	e, repo, _ := gitWriteFixture(t)
	pidFile := path.Join(t.TempDir(), "forker")
	// Job control puts the forker in a different process group. It ignores
	// TERM and keeps making children until escalation kills it. Keep the fork
	// rate bounded: this exercises rescanning without a fork bomb.
	script := "trap '' TERM\nset -m\n(\ntrap '' TERM\nsleep 30 &\necho \"$BASHPID\" > " + shellQuote(pidFile) + "\nwhile :; do sleep 30 & sleep 0.005; done\n) &\nwait"
	gitHook(t, repo, "exec /bin/bash -c "+shellQuote(script))
	p := newServePeer(t, e)
	p.hello(t)
	id := gitPeerRun(t, p, proto.GitRunParams{Repo: repo, Op: "commit", Message: "cancel forker"})
	gitWaitFile(t, pidFile)
	pid, err := strconv.Atoi(strings.TrimSpace(gitReadFile(t, path.Dir(pidFile), path.Base(pidFile))))
	if err != nil {
		t.Fatal(err)
	}
	sid, pgid, live := gitProcessSession(pid)
	if !live || sid == pgid {
		t.Fatalf("forker did not enter a separate process group: sid=%d pgid=%d live=%v", sid, pgid, live)
	}
	t.Cleanup(func() { gitStopSession(sid, 0) })
	if err := p.call(proto.MethodGitCancel, proto.GitCancelParams{Job: id}, nil); err != nil {
		t.Fatal(err)
	}
	j := gitPeerJob(t, p)
	if j.State != proto.GitJobCanceled || j.Exit != nil {
		t.Fatalf("job=%+v", j)
	}
	if pids := gitSessionPids(sid); len(pids) != 0 {
		t.Fatalf("session still has live processes: %v", pids)
	}
}

func TestGitRunLiteralPathsAndStageFailure(t *testing.T) {
	e, repo, s := gitWriteFixture(t)
	for _, name := range []string{"*.txt", ":(glob)*", "-option", "line\nname", "tab\tname", "中文"} {
		writeTestFile(t, path.Join(repo, name), name+"\n")
		gitJobDone(t, runGitTestJob(t, s, repo, proto.GitRunParams{Op: "stage", Paths: []string{name}}))
		if testGit(t, e, repo, "show", ":0:"+name) != name+"\n" {
			t.Fatal("path was interpreted")
		}
	}
	// Staging failure ends the two-process recipe before commit runs.
	j := runGitTestJob(t, s, repo, proto.GitRunParams{Op: "commit", Paths: []string{"missing"}, Message: "must not commit"})
	if j.State != "failed" || j.Exit == nil || *j.Exit == 0 || j.Commit != nil {
		t.Fatalf("stage failure=%+v", j)
	}
	g, err := newGitRunner(e, repo)
	if err != nil {
		t.Fatal(err)
	}
	headMissing := func() bool {
		out, err := g.run(t.Context(), "rev-parse", "--verify", "--quiet", "HEAD")
		var exit *exec.ExitError
		return len(out) == 0 && errors.As(err, &exit) && exit.ExitCode() == 1
	}
	if !headMissing() {
		t.Fatal("HEAD is no longer unborn after staging failed")
	}
	// The first add can race with other index changes: commit records the actual
	// index at execution, including files already staged before this request.
	writeTestFile(t, path.Join(repo, "extra"), "extra")
	j = runGitTestJob(t, s, repo, proto.GitRunParams{Op: "commit", Paths: []string{"extra"}, Message: "root"})
	gitJobDone(t, j)
	if j.Commit == nil || j.Commit.Files != 7 {
		t.Fatal("did not count the executed index")
	}
	if headMissing() {
		t.Fatal("HEAD check missed a successfully created commit")
	}
}
func TestGitRunUnstageUnbornAndUntrackedRefusals(t *testing.T) {
	e, repo, s := gitWriteFixture(t)
	writeTestFile(t, path.Join(repo, "file"), "new")
	testGit(t, e, repo, "add", "file")
	gitJobDone(t, runGitTestJob(t, s, repo, proto.GitRunParams{Op: "unstage", Paths: []string{"file"}}))
	if got := testGit(t, e, repo, "ls-files", "-z"); got != "" {
		t.Fatal("unborn unstage retained index")
	}
	writeTestFile(t, path.Join(repo, ".gitignore"), "ignored\n")
	writeTestFile(t, path.Join(repo, "ignored"), "ignored")
	if err := os.Mkdir(path.Join(repo, "dir"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"ignored", "dir", "missing"} {
		j := runGitTestJob(t, s, repo, proto.GitRunParams{Op: "discard", Untracked: []string{"file", bad}})
		if j.Reason != "changed" || gitReadFile(t, repo, "file") != "new" {
			t.Fatalf("bad=%s job=%+v", bad, j)
		}
	}
}

func killTestPID(t *testing.T, pid string) {
	t.Helper()
	n, err := strconv.Atoi(pid)
	if err != nil {
		t.Fatal(err)
	}
	_ = syscall.Kill(n, syscall.SIGKILL)
}

func TestGitRunWorktreeAddAndRemove(t *testing.T) {
	e, repo, s := gitWriteFixture(t)
	writeTestFile(t, path.Join(repo, "file"), "base\n")
	gitJobDone(t, runGitTestJob(t, s, repo, proto.GitRunParams{Op: proto.GitRunCommit, Paths: []string{"file"}, Message: "base"}))

	// Add a managed worktree via git.run.
	j := runGitTestJob(t, s, repo, proto.GitRunParams{
		Op:       proto.GitRunWorktreeAdd,
		Worktree: "feat-auth",
		Base:     "main",
	})
	gitJobDone(t, j)
	wantPath := canonicalWorktreePath(path.Join(repo, ".phroura/worktrees/feat-auth"))
	if j.Worktree == nil || j.Worktree.Path != wantPath || j.Worktree.Branch != "wt/feat-auth" {
		t.Fatalf("worktree.add result=%+v", j.Worktree)
	}
	if !strings.Contains(gitReadFile(t, repo, ".git/info/exclude"), "/.phroura/\n") {
		t.Fatal("missing /.phroura/ in .git/info/exclude")
	}
	if j.Worktree.Warning != "" {
		t.Fatalf("unexpected warning %q", j.Worktree.Warning)
	}

	// Dirty worktree refuses safe remove with reason dirty.
	writeTestFile(t, path.Join(wantPath, "dirty.txt"), "dirty\n")
	j = runGitTestJob(t, s, wantPath, proto.GitRunParams{
		Op:       proto.GitRunWorktreeRemove,
		Worktree: wantPath,
	})
	if j.State != proto.GitJobFailed || j.Reason != proto.GitJobDirty {
		t.Fatalf("expected dirty failure, got %+v", j)
	}

	// Commit it: unmerged local commit refuses safe remove with reason unmerged.
	testGit(t, e, wantPath, "add", "--", "dirty.txt")
	testGit(t, e, wantPath, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-m", "unmerged")
	j = runGitTestJob(t, s, wantPath, proto.GitRunParams{
		Op:       proto.GitRunWorktreeRemove,
		Worktree: wantPath,
	})
	if j.State != proto.GitJobFailed || j.Reason != proto.GitJobUnmerged {
		t.Fatalf("expected unmerged failure, got %+v", j)
	}

	// Force remove works even when Repo is the removed worktree itself, and deleteBranch cleans up wt/feat-auth.
	j = runGitTestJob(t, s, wantPath, proto.GitRunParams{
		Op:           proto.GitRunWorktreeRemove,
		Worktree:     wantPath,
		Force:        true,
		DeleteBranch: true,
	})
	gitJobDone(t, j)
	if j.Worktree == nil || j.Worktree.Path != wantPath || j.Worktree.Branch != "wt/feat-auth" {
		t.Fatalf("worktree.remove result=%+v", j.Worktree)
	}
	if _, err := os.Stat(wantPath); !os.IsNotExist(err) {
		t.Fatalf("worktree directory survived force remove: %v", err)
	}
	if _, err := os.Stat(path.Join(repo, ".phroura")); !os.IsNotExist(err) {
		t.Fatalf("empty .phroura dir was not cleaned up: %v", err)
	}
	if strings.TrimSpace(testGit(t, e, repo, "branch", "--list", "wt/feat-auth")) != "" {
		t.Fatal("wt/feat-auth branch was not deleted")
	}

	// Removing main worktree is refused cleanly.
	j = runGitTestJob(t, s, repo, proto.GitRunParams{
		Op:       proto.GitRunWorktreeRemove,
		Worktree: repo,
		Force:    true,
	})
	if j.State != proto.GitJobFailed {
		t.Fatalf("expected removing main to fail, got %+v", j)
	}
}

func TestGitWorktreesFiltersAndRemoveEdgeCases(t *testing.T) {
	t.Run("git.worktrees skips configured clean filter", func(t *testing.T) {
		e, repo, s := gitWriteFixture(t)
		marker := path.Join(t.TempDir(), "filter-executed")
		testGit(t, e, repo, "config", "filter.evil.clean", fmt.Sprintf("sh -c 'touch %q && cat'", marker))
		writeTestFile(t, path.Join(repo, ".gitattributes"), "*.txt filter=evil\n")
		writeTestFile(t, path.Join(repo, "a.txt"), "one\n")
		testGit(t, e, repo, "add", ".gitattributes", "a.txt")
		testGit(t, e, repo, "commit", "-m", "init")
		_ = os.Remove(marker)
		writeTestFile(t, path.Join(repo, "a.txt"), "two\n")

		res, err := s.gitWorktrees(t.Context(), proto.GitWorktreesParams{Repo: repo})
		if err != nil {
			t.Fatal(err)
		}
		if len(res.(proto.GitWorktreesResult).Worktrees) != 1 {
			t.Fatalf("unexpected worktrees: %+v", res)
		}
		if _, err := os.Stat(marker); !os.IsNotExist(err) {
			t.Fatalf("git.worktrees executed clean filter! stat err=%v", err)
		}
	})

	t.Run("worktree.remove checks branch, head, busy session, and pushed-unmerged branch", func(t *testing.T) {
		tmux, runner, home := privateTmux(t, "/bin/sh")
		e, repo, s := gitWriteFixture(t)
		e.LookPath = exec.LookPath
		e.HomeDir = tmux.HomeDir
		e.Getenv = mapEnv(map[string]string{"HOME": home, "TMUX": fmt.Sprintf("%s,%d,0", runner.socket, os.Getpid())})
		s.cli.env = e
		s.tmux = tmuxRunner{env: e, socket: runner.socket}
		writeTestFile(t, path.Join(repo, "file"), "base\n")
		gitJobDone(t, runGitTestJob(t, s, repo, proto.GitRunParams{Op: proto.GitRunCommit, Paths: []string{"file"}, Message: "base"}))

		bare := path.Join(t.TempDir(), "origin.git")
		testGit(t, e, t.TempDir(), "init", "--bare", bare)
		testGit(t, e, repo, "remote", "add", "origin", bare)
		testGit(t, e, repo, "push", "-u", "origin", "main")
		testGit(t, e, repo, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")

		gitJobDone(t, runGitTestJob(t, s, repo, proto.GitRunParams{
			Op:       proto.GitRunWorktreeAdd,
			Worktree: "feat",
			Base:     "main",
		}))
		featPath := canonicalWorktreePath(path.Join(repo, ".phroura/worktrees/feat"))
		oldHead := strings.TrimSpace(testGit(t, e, featPath, "rev-parse", "HEAD"))

		// Mismatched expected branch or head returns changed.
		j := runGitTestJob(t, s, repo, proto.GitRunParams{
			Op:       proto.GitRunWorktreeRemove,
			Worktree: featPath,
			Branch:   "wrong-branch",
			Head:     oldHead,
		})
		if j.State != proto.GitJobFailed || j.Reason != proto.GitJobChanged {
			t.Fatalf("expected changed reason on branch mismatch, got %+v", j)
		}

		// Busy tmux session on featPath blocks safe remove via Channel B too.
		mustTmux(t, runner, "new-session", "-d", "-s", "ph-wt-busy", "-c", featPath)
		j = runGitTestJob(t, s, repo, proto.GitRunParams{
			Op:       proto.GitRunWorktreeRemove,
			Worktree: featPath,
			Branch:   "wt/feat",
			Head:     oldHead,
		})
		mustTmux(t, runner, "kill-session", "-t", "=ph-wt-busy")
		if j.State != proto.GitJobFailed || j.Reason != proto.GitJobBusy {
			t.Fatalf("expected busy reason when pane active in worktree, got %+v", j)
		}

		// Commit and push wt/feat to origin/wt/feat (unmerged into origin/main).
		// Safe remove with deleteBranch must refuse BEFORE removing the worktree.
		writeTestFile(t, path.Join(featPath, "f.txt"), "work\n")
		testGit(t, e, featPath, "add", "--", "f.txt")
		testGit(t, e, featPath, "commit", "-m", "pushed unmerged")
		testGit(t, e, featPath, "push", "-u", "origin", "wt/feat")
		newHead := strings.TrimSpace(testGit(t, e, featPath, "rev-parse", "HEAD"))

		j = runGitTestJob(t, s, repo, proto.GitRunParams{
			Op:           proto.GitRunWorktreeRemove,
			Worktree:     featPath,
			Branch:       "wt/feat",
			Head:         newHead,
			DeleteBranch: true,
		})
		if j.State != proto.GitJobFailed || j.Reason != proto.GitJobUnmerged {
			t.Fatalf("expected unmerged failure for deleteBranch on unmerged branch, got %+v", j)
		}
		if _, err := os.Stat(featPath); err != nil {
			t.Fatalf("worktree was removed even though deleteBranch failed precheck: %v", err)
		}

		// Pushed-only safe remove without deleteBranch succeeds while preserving branch.
		j = runGitTestJob(t, s, repo, proto.GitRunParams{
			Op:       proto.GitRunWorktreeRemove,
			Worktree: featPath,
			Branch:   "wt/feat",
			Head:     newHead,
		})
		gitJobDone(t, j)
		if j.Worktree == nil || j.Worktree.BranchDeleted {
			t.Fatalf("unexpected branch deletion: %+v", j.Worktree)
		}
	})

	t.Run("worktree.remove uses serve s.tmux over env TMUX and aborts on tmux failure", func(t *testing.T) {
		tmuxEnv, envRunner, envHome := privateTmux(t, "/bin/sh")
		tmuxServe, serveRunner, _ := privateTmux(t, "/bin/sh")
		_ = tmuxEnv
		_ = tmuxServe
		e, repo, s := gitWriteFixture(t)
		e.LookPath = exec.LookPath
		e.HomeDir = func() (string, error) { return envHome, nil }
		e.Getenv = mapEnv(map[string]string{"HOME": envHome, "TMUX": fmt.Sprintf("%s,%d,0", envRunner.socket, os.Getpid())})
		s.cli.env = e
		s.tmux = tmuxRunner{env: e, socket: serveRunner.socket}
		writeTestFile(t, path.Join(repo, "file"), "base\n")
		gitJobDone(t, runGitTestJob(t, s, repo, proto.GitRunParams{Op: proto.GitRunCommit, Paths: []string{"file"}, Message: "base"}))
		gitJobDone(t, runGitTestJob(t, s, repo, proto.GitRunParams{Op: proto.GitRunWorktreeAdd, Worktree: "wt1", Base: "main"}))
		wtPath := canonicalWorktreePath(path.Join(repo, ".phroura/worktrees/wt1"))

		// Active session ONLY on serveRunner's socket must block even though env TMUX points elsewhere.
		mustTmux(t, serveRunner, "new-session", "-d", "-s", "ph-serve-busy", "-c", wtPath)
		j := runGitTestJob(t, s, repo, proto.GitRunParams{Op: proto.GitRunWorktreeRemove, Worktree: wtPath})
		mustTmux(t, serveRunner, "kill-session", "-t", "=ph-serve-busy")
		if j.State != proto.GitJobFailed || j.Reason != proto.GitJobBusy {
			t.Fatalf("expected busy from s.tmux socket, got %+v", j)
		}

		// Failing tmux query (non-"no server" error) must abort non-force removal instead of assuming 0 sessions.
		badTmux := path.Join(t.TempDir(), "tmux")
		writeTestFile(t, badTmux, "#!/bin/sh\necho 'permission denied on socket' >&2\nexit 1\n")
		if err := os.Chmod(badTmux, 0o755); err != nil {
			t.Fatal(err)
		}
		brokenEnv := e
		brokenEnv.LookPath = func(name string) (string, error) {
			if name == "tmux" {
				return badTmux, nil
			}
			return exec.LookPath(name)
		}
		s.cli.env = brokenEnv
		s.tmux = tmuxRunner{env: brokenEnv, socket: serveRunner.socket}
		j = runGitTestJob(t, s, repo, proto.GitRunParams{Op: proto.GitRunWorktreeRemove, Worktree: wtPath})
		if j.State != proto.GitJobFailed {
			t.Fatalf("expected failure when tmux query fails, got %+v", j)
		}
		if _, err := os.Stat(wtPath); err != nil {
			t.Fatalf("worktree was removed despite tmux query failure: %v", err)
		}
	})

	t.Run("extensions.worktreeConfig per-worktree filter is isolated in git.worktrees", func(t *testing.T) {
		e, repo, s := gitWriteFixture(t)
		writeTestFile(t, path.Join(repo, "file.txt"), "base\n")
		gitJobDone(t, runGitTestJob(t, s, repo, proto.GitRunParams{Op: proto.GitRunCommit, Paths: []string{"file.txt"}, Message: "base"}))
		gitJobDone(t, runGitTestJob(t, s, repo, proto.GitRunParams{Op: proto.GitRunWorktreeAdd, Worktree: "cfg", Base: "main"}))
		wtPath := canonicalWorktreePath(path.Join(repo, ".phroura/worktrees/cfg"))

		marker := path.Join(t.TempDir(), "wt-filter-ran")
		testGit(t, e, repo, "config", "extensions.worktreeConfig", "true")
		testGit(t, e, wtPath, "config", "--worktree", "filter.wtevil.clean", fmt.Sprintf("sh -c 'touch %q && cat'", marker))
		writeTestFile(t, path.Join(wtPath, ".gitattributes"), "*.txt filter=wtevil\n")
		writeTestFile(t, path.Join(wtPath, "file.txt"), "one\n")
		testGit(t, e, wtPath, "add", ".gitattributes", "file.txt")
		testGit(t, e, wtPath, "commit", "-m", "attrs")
		_ = os.Remove(marker)
		writeTestFile(t, path.Join(wtPath, "file.txt"), "two\n")

		if _, err := s.gitWorktrees(t.Context(), proto.GitWorktreesParams{Repo: repo}); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(marker); !os.IsNotExist(err) {
			t.Fatalf("git.worktrees executed per-worktree filter! stat=%v", err)
		}
	})

	t.Run("head+deleteBranch without branch, concurrent ref advance, and cancel during branch delete", func(t *testing.T) {
		e, repo, s := gitWriteFixture(t)
		writeTestFile(t, path.Join(repo, "f"), "v1\n")
		gitJobDone(t, runGitTestJob(t, s, repo, proto.GitRunParams{Op: proto.GitRunCommit, Paths: []string{"f"}, Message: "v1"}))

		// 1. head + deleteBranch without branch must succeed on merged attached worktree; detach=true must reject attached.
		gitJobDone(t, runGitTestJob(t, s, repo, proto.GitRunParams{Op: proto.GitRunWorktreeAdd, Worktree: "headonly", Base: "main"}))
		wtHeadOnly := canonicalWorktreePath(path.Join(repo, ".phroura/worktrees/headonly"))
		headSHA := strings.TrimSpace(testGit(t, e, wtHeadOnly, "rev-parse", "HEAD"))
		j := runGitTestJob(t, s, repo, proto.GitRunParams{Op: proto.GitRunWorktreeRemove, Worktree: wtHeadOnly, Head: headSHA, Detach: true})
		if j.State != proto.GitJobFailed || j.Reason != proto.GitJobChanged {
			t.Fatalf("expected changed when Detach=true on attached branch, got %+v", j)
		}
		j = runGitTestJob(t, s, repo, proto.GitRunParams{Op: proto.GitRunWorktreeRemove, Worktree: wtHeadOnly, Head: headSHA, DeleteBranch: true})
		gitJobDone(t, j)
		if j.Worktree == nil || !j.Worktree.BranchDeleted || j.Exit == nil || *j.Exit != 0 {
			t.Fatalf("head+deleteBranch without branch failed: %+v", j)
		}

		// 2. Concurrent branch advance between worktree remove and branch deletion preserves branch & keeps done/exit=0.
		gitJobDone(t, runGitTestJob(t, s, repo, proto.GitRunParams{Op: proto.GitRunWorktreeAdd, Worktree: "race", Base: "main"}))
		wtRace := canonicalWorktreePath(path.Join(repo, ".phroura/worktrees/race"))
		writeTestFile(t, path.Join(repo, "advance.txt"), "adv\n")
		gitJobDone(t, runGitTestJob(t, s, repo, proto.GitRunParams{Op: proto.GitRunCommit, Paths: []string{"advance.txt"}, Message: "advance"}))
		advSHA := strings.TrimSpace(testGit(t, e, repo, "rev-parse", "HEAD"))

		ranRemove := false
		res, err := removeManagedWorktree(t.Context(), e, repo, wtRace, worktreeRemoveOptions{
			DeleteBranch: true,
			CustomExec: func(repoDir string, argv []string) error {
				if err := runWorktreeGitCLI(t.Context(), e, "git", repoDir, argv...); err != nil {
					return err
				}
				if !ranRemove && len(argv) > 2 && strings.HasPrefix(argv[0], "--git-dir=") && argv[1] == "worktree" && argv[2] == "remove" {
					ranRemove = true
					// Advance wt/race to advSHA right after worktree removal before update-ref -d runs.
					testGit(t, e, repo, "update-ref", "refs/heads/wt/race", advSHA)
				}
				return nil
			},
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.BranchDeleted || res.Warning == "" {
			t.Fatalf("expected branch preserved with warning on concurrent advance, got %+v", res)
		}
		if got := strings.TrimSpace(testGit(t, e, repo, "rev-parse", "wt/race")); got != advSHA {
			t.Fatalf("advanced branch commit was lost or moved: %q != %q", got, advSHA)
		}

		// 3. Cancel after worktree remove exited 0 before update-ref still reports done/exit=0/warning in git.job.
		gitJobDone(t, runGitTestJob(t, s, repo, proto.GitRunParams{Op: proto.GitRunWorktreeAdd, Worktree: "cancelafter", Base: "main"}))
		wtCancel := canonicalWorktreePath(path.Join(repo, ".phroura/worktrees/cancelafter"))
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		g, _ := newServeGitRunner(e, repo)
		realGit, _ := exec.LookPath("git")
		fakeBin := t.TempDir()
		fakeGit := path.Join(fakeBin, "git")
		marker := path.Join(t.TempDir(), "in-update-ref")
		script := fmt.Sprintf("#!/bin/sh\ncase \"$*\" in\n  *\"update-ref\"*)\n    touch %q\n    sleep 10\n    exit 1\n    ;;\nesac\nexec %q \"$@\"\n", marker, realGit)
		writeTestFile(t, fakeGit, script)
		if err := os.Chmod(fakeGit, 0o755); err != nil {
			t.Fatal(err)
		}
		jobEnv := append(gitWriteEnv(e.Environ()), "PATH="+fakeBin+":/usr/bin:/bin")
		g.executable = fakeGit
		job := &gitJob{id: "gj_9", p: proto.GitRunParams{Repo: repo, Op: proto.GitRunWorktreeRemove, Worktree: wtCancel, Force: true, DeleteBranch: true}, g: g, ctx: ctx, cancel: cancel}
		go func() {
			for {
				if _, err := os.Stat(marker); err == nil {
					cancel()
					return
				}
				select {
				case <-t.Context().Done():
					return
				case <-time.After(5 * time.Millisecond):
				}
			}
		}()
		ev := s.executeGitJob(job, jobEnv, proto.GitEnvServe)
		if ev.State != proto.GitJobDone || ev.Exit == nil || *ev.Exit != 0 || ev.Worktree == nil || ev.Worktree.Path != wtCancel || ev.Worktree.BranchDeleted || ev.Worktree.Warning == "" {
			t.Fatalf("expected partial done/exit=0 after worktree removal, got %+v", ev)
		}
		if _, err := os.Stat(wtCancel); !os.IsNotExist(err) {
			t.Fatalf("worktree survived removal before branch cancel: %v", err)
		}
		if strings.TrimSpace(testGit(t, e, repo, "branch", "--list", "wt/cancelafter")) == "" {
			t.Fatal("expected branch wt/cancelafter to remain when update-ref was canceled")
		}
	})
}
