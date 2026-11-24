package helper

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"phroura/internal/proto"
)

func writeTestFile(t *testing.T, name, contents string) {
	t.Helper()
	if err := os.MkdirAll(path.Dir(name), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
}
func testMethodEnv(t *testing.T) Env {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	e := osEnv()
	e.ShmRoot = t.TempDir()
	e.ProcRoot = ""
	e.LookPath = func(string) (string, error) { return "", exec.ErrNotFound }
	return e
}
func TestPortsProcSnapshot(t *testing.T) {
	env := testMethodEnv(t)
	env.ProcRoot = writeProcTree(t, fakeProc{pid: 100, ppid: 1, comm: "sh"}, fakeProc{pid: 200, ppid: 100, comm: "node", cwd: "/srv/app"})
	writeTestFile(t, path.Join(env.ProcRoot, "net/tcp"), "header\n0: 0100007F:1435 00000000:0000 0A 0 0 0 1000 0 999\n1: 00000000:0016 00000000:0000 01 0 0 0 0 0 1000\n")
	writeTestFile(t, path.Join(env.ProcRoot, "net/tcp6"), "0: 00000000000000000000000001000000:1F90 0 0A 0 0 0 0 0 123\n")
	writeTestFile(t, path.Join(env.ProcRoot, "200/comm"), "node\n")
	writeTestFile(t, path.Join(env.ProcRoot, "200/cmdline"), "node\x00server.js\x00")
	if err := os.Mkdir(path.Join(env.ProcRoot, "200/fd"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("socket:[999]", path.Join(env.ProcRoot, "200/fd/3")); err != nil {
		t.Fatal(err)
	}
	tool := path.Join(t.TempDir(), "tmux")
	rows := path.Join(t.TempDir(), "snapshot")
	writeTestFile(t, rows, paneRecord("ph-a-1", "$1", "/srv/app", "1793448000", "1", "@0", "sh", "1", "%3", "100", "/srv/app", "sh", "1", "/tmp/private"))
	writeTestFile(t, tool, "#!/bin/sh\n"+snapshotCommand(rows))
	os.Chmod(tool, 0700)
	env.LookPath = func(name string) (string, error) {
		if name == "tmux" {
			return tool, nil
		}
		return "", exec.ErrNotFound
	}
	now := time.Date(2026, 10, 31, 12, 0, 0, 0, time.UTC)
	env.Now = func() time.Time { return now }
	s := serveState{cli: &cli{env: env}, tmux: tmuxRunner{env: env}}
	snap, err := s.portsSnapshot(context.Background(), nil)
	if err != nil || len(snap.Ports) != 2 {
		t.Fatalf("snapshot: %+v %v", snap, err)
	}
	var owned, unknown proto.Port
	for _, p := range snap.Ports {
		if p.Port == 5173 {
			owned = p
		} else {
			unknown = p
		}
	}
	if owned.PID == nil || *owned.PID != 200 || owned.Process == nil || *owned.Process != "node" || owned.Cmdline == nil || *owned.Cmdline != "node server.js" || owned.TmuxPane == nil || *owned.TmuxPane != "%3" || owned.Since != "2026-10-31T12:00:00Z" {
		t.Fatalf("owned=%+v", owned)
	}
	if unknown.Host != "::1" || unknown.Family != "ipv6" || unknown.PID != nil {
		t.Fatalf("unknown=%+v", unknown)
	}
	now = now.Add(time.Hour)
	next, err := s.portsSnapshot(context.Background(), snap.Ports)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(snap, next) {
		t.Fatal("since was reset")
	}
	env.Getuid = func() int { return os.Getuid() + 1 }
	s.cli.env = env
	foreign, err := s.portsSnapshot(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range foreign.Ports {
		if p.PID != nil || p.Process != nil || p.Cmdline != nil || p.CWD != nil || p.TmuxPane != nil {
			t.Fatal("foreign process metadata disclosed")
		}
	}
	diff := portsDiff(snap.Ports, []proto.Port{owned, {Port: 3000, Host: "0.0.0.0"}})
	if len(diff.Added) != 1 || len(diff.Removed) != 1 || diff.Removed[0].Port != 8080 {
		t.Fatalf("diff=%+v", diff)
	}
}
func TestResolvePaths(t *testing.T) {
	env := testMethodEnv(t)
	root := t.TempDir()
	writeTestFile(t, path.Join(root, ".git/HEAD"), "ref: refs/heads/main")
	writeTestFile(t, path.Join(root, "src/app.ts"), "x")
	cwd := path.Join(root, "src")
	p := newServePeer(t, env)
	p.hello(t)
	for _, text := range []string{"app.ts:42:7", "app.ts(42,7)", "app.ts#L42", "app.ts#L42-L50", "app.ts#L42-50", "a/app.ts:42:7", "b/app.ts:42:7", path.Join(root, "src/app.ts:42:7")} {
		var result proto.PathResolveResult
		if err := p.call(proto.MethodPathResolve, proto.PathResolveParams{Text: text, CWD: &cwd}, &result); err != nil {
			t.Fatal(err)
		}
		if result.Path == nil || *result.Path != path.Join(root, "src/app.ts") || result.Line != 42 || result.Kind != "file" {
			t.Fatalf("%s: %+v", text, result)
		}
	}
	var missing json.RawMessage
	if err := p.call(proto.MethodPathResolve, proto.PathResolveParams{Text: "missing", CWD: &cwd}, &missing); err != nil || string(missing) != `{"path":null}` {
		t.Fatalf("missing=%s %v", missing, err)
	}
}
func tempGit(t *testing.T) (Env, string) {
	t.Helper()
	e := testMethodEnv(t)
	executable, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git unavailable")
	}
	e.LookPath = func(name string) (string, error) {
		if name == "git" {
			return executable, nil
		}
		return "", exec.ErrNotFound
	}
	repo := t.TempDir()
	testGit(t, e, repo, "init", "-b", "main")
	return e, repo
}
func testGit(t *testing.T, e Env, repo string, args ...string) string {
	t.Helper()
	g, err := newGitRunner(e, repo)
	if err != nil {
		t.Fatal(err)
	}
	out, err := g.run(context.Background(), args...)
	if err != nil {
		t.Fatalf("git %s failed: %v", args[0], err)
	}
	return string(out)
}
func TestGitMethods(t *testing.T) {
	e, repo := tempGit(t)
	for _, name := range []string{"edit", "delete", "rename", "both", "binary", "empty"} {
		writeTestFile(t, path.Join(repo, name), "first\nsecond\n")
	}
	testGit(t, e, repo, "add", "--", ".")
	testGit(t, e, repo, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-m", "base")
	writeTestFile(t, path.Join(repo, "edit"), "first\nsecond\nthird\n")
	os.Remove(path.Join(repo, "delete"))
	testGit(t, e, repo, "mv", "--", "rename", "renamed")
	writeTestFile(t, path.Join(repo, "both"), "index\n")
	testGit(t, e, repo, "add", "--", "both")
	writeTestFile(t, path.Join(repo, "both"), "worktree\n")
	writeTestFile(t, path.Join(repo, "binary"), "\xff\x00")
	writeTestFile(t, path.Join(repo, "empty"), "")
	writeTestFile(t, path.Join(repo, "new\nfile"), "one\ntwo")
	p := newServePeer(t, e)
	p.hello(t)
	var changes proto.GitChangesResult
	if err := p.call(proto.MethodGitChanges, proto.GitChangesParams{Repo: repo, Base: "HEAD"}, &changes); err != nil {
		t.Fatal(err)
	}
	if changes.Root != repo || changes.Branch != "main" || changes.Head == nil || len(*changes.Head) != 40 {
		t.Fatalf("changes=%+v", changes)
	}
	found := map[string]proto.GitChange{}
	for _, file := range changes.Files {
		found[file.Path+strconv.FormatBool(file.Staged)] = file
	}
	if found["editfalse"].Additions != 1 || found["new\nfilefalse"].Additions != 2 || found["deletefalse"].Status != "D" || found["renamedtrue"].OldPath == nil || found["bothtrue"].Status != "M" || found["bothfalse"].Status != "M" {
		t.Fatalf("files=%+v", changes.Files)
	}
	for _, tc := range []struct {
		name                       string
		staged                     bool
		want                       string
		binary, truncated, missing bool
	}{{"both", true, "index\n", false, false, false}, {"both", false, "worktree\n", false, false, false}, {"binary", false, "", true, false, true}, {"empty", false, "", false, false, false}, {"delete", false, "", false, false, true}, {"new\nfile", false, "one\ntwo", false, false, false}} {
		var r proto.GitFileVersionsResult
		err := p.call(proto.MethodGitFileVersions, proto.GitFileVersionsParams{Repo: repo, Path: tc.name, Staged: tc.staged}, &r)
		if err != nil {
			t.Fatal(err)
		}
		if r.Binary != tc.binary || r.Truncated != tc.truncated || (r.New == nil) != tc.missing || r.New != nil && *r.New != tc.want {
			t.Fatalf("%s/%v=%+v", tc.name, tc.staged, r)
		}
	}
	writeTestFile(t, path.Join(repo, "huge"), strings.Repeat("a", maxGitContent+1))
	var r proto.GitFileVersionsResult
	if err := p.call(proto.MethodGitFileVersions, proto.GitFileVersionsParams{Repo: repo, Path: "huge"}, &r); err != nil || !r.Truncated || r.New != nil {
		t.Fatalf("huge=%+v %v", r, err)
	}
	testGit(t, e, repo, "add", "--", "huge")
	if err := p.call(proto.MethodGitFileVersions, proto.GitFileVersionsParams{Repo: repo, Path: "huge", Staged: true}, &r); err != nil || !r.Truncated {
		t.Fatalf("huge index=%+v %v", r, err)
	}
	requireCode(t, p.call(proto.MethodGitChanges, proto.GitChangesParams{Repo: t.TempDir()}, nil), proto.CodeNotFound)
	requireCode(t, p.call(proto.MethodGitChanges, proto.GitChangesParams{Repo: repo, Base: "not-a-ref"}, nil), proto.CodeNotFound)
}
func TestGitCommandEnvironment(t *testing.T) {
	e := testMethodEnv(t)
	tool := path.Join(t.TempDir(), "git")
	writeTestFile(t, tool, "#!/bin/sh\nprintf '%s:%s:%s' \"$GIT_TERMINAL_PROMPT\" \"$GIT_OPTIONAL_LOCKS\" \"$LC_ALL\"\n")
	os.Chmod(tool, 0700)
	e.LookPath = func(string) (string, error) { return tool, nil }
	g, _ := newGitRunner(e, t.TempDir())
	out, err := g.run(context.Background(), "--version")
	if err != nil || string(out) != "0:0:C" {
		t.Fatalf("environment=%q %v", out, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	writeTestFile(t, tool, "#!/bin/sh\nexec sleep 10\n")
	os.Chmod(tool, 0700)
	started := time.Now()
	if _, err = g.run(ctx, "status"); err == nil || time.Since(started) > time.Second {
		t.Fatalf("timeout %v", err)
	}
}

func TestPortsSubscriptionAndReplacement(t *testing.T) {
	e := testMethodEnv(t)
	e.ProcRoot = t.TempDir()
	tcp := path.Join(e.ProcRoot, "net/tcp")
	writeTestFile(t, tcp, "0: 0100007F:1435 0 0A 0 0 0 0 0 999\n")
	p := newServePeer(t, e)
	p.hello(t)
	var first proto.PortsSnapshot
	if err := p.call(proto.MethodPortsSubscribe, proto.PortsSubscribeParams{IntervalMs: 500}, &first); err != nil || len(first.Ports) != 1 {
		t.Fatalf("subscribe=%+v %v", first, err)
	}
	// A response is visible before any event from the subscription.
	select {
	case n := <-p.notifications:
		t.Fatalf("premature event: %s", n.method)
	default:
	}
	var next proto.PortsSnapshot
	if err := p.call(proto.MethodPortsSubscribe, proto.PortsSubscribeParams{IntervalMs: 500}, &next); err != nil || next.Ports[0].Since != first.Ports[0].Since {
		t.Fatalf("replacement=%+v %v", next, err)
	}
	// Atomic replacement prevents an intentionally transient empty proc file.
	temp := tcp + ".new"
	writeTestFile(t, temp, "0: 00000000:0BB8 0 0A 0 0 0 0 0 1000\n")
	if err := os.Rename(temp, tcp); err != nil {
		t.Fatal(err)
	}
	timer := time.NewTimer(3 * time.Second)
	defer timer.Stop()
	var event proto.PortsChangedParams
	select {
	case n := <-p.notifications:
		if n.method != proto.NotifyPortsChanged {
			t.Fatalf("notification=%s", n.method)
		}
		if err := json.Unmarshal(n.raw, &event); err != nil {
			t.Fatal(err)
		}
	case <-timer.C:
		t.Fatal("no port change")
	}
	if len(event.Added) != 1 || event.Added[0].Port != 3000 || len(event.Removed) != 1 || event.Removed[0].Port != 5173 {
		t.Fatalf("change=%+v", event)
	}
	select {
	case n := <-p.notifications:
		t.Fatalf("duplicate event: %s", n.method)
	case <-time.After(650 * time.Millisecond):
	}
}
func TestResolvePaneSearchOrder(t *testing.T) {
	e := testMethodEnv(t)
	root := t.TempDir()
	paneDir, agentDir, fallback := path.Join(root, "pane"), path.Join(root, "agent"), path.Join(root, "fallback")
	for _, dir := range []string{paneDir, agentDir, fallback} {
		os.Mkdir(dir, 0700)
	}
	writeTestFile(t, path.Join(root, ".git/HEAD"), "ref: refs/heads/main")
	e.ProcRoot = writeProcTree(t, fakeProc{pid: 100, ppid: 1, comm: "sh"}, fakeProc{pid: 200, ppid: 100, comm: "codex", cwd: agentDir})
	tool := path.Join(t.TempDir(), "tmux")
	writeTestFile(t, tool, "#!/bin/sh\nsep=$(printf '%s\\n' \"$@\" | grep -o '|[0-9a-f]\\{32\\}\\$p|' | head -n 1)\nprintf '%s%s100\\n' "+shellQuote(paneDir)+" \"$sep\"\n")
	os.Chmod(tool, 0700)
	e.LookPath = func(name string) (string, error) {
		if name == "tmux" {
			return tool, nil
		}
		return "", exec.ErrNotFound
	}
	pane := "%3"
	s := serveState{cli: &cli{env: e}, tmux: tmuxRunner{env: e}}
	for _, dir := range []string{paneDir, agentDir, root, fallback} {
		writeTestFile(t, path.Join(dir, "file"), "x")
	}
	for _, dir := range []string{paneDir, agentDir, root, fallback} {
		r := s.resolvePath(context.Background(), proto.PathResolveParams{Text: "file:1:2", Pane: &pane, CWD: &fallback})
		if r.Path == nil || *r.Path != path.Join(dir, "file") {
			t.Fatalf("order=%+v want %s", r, dir)
		}
		os.Remove(path.Join(dir, "file"))
	}
	home := e.getenv("HOME")
	writeTestFile(t, path.Join(home, "file"), "x")
	r := s.resolvePath(context.Background(), proto.PathResolveParams{Text: "~/file", CWD: &fallback})
	if r.Path == nil || *r.Path != path.Join(home, "file") {
		t.Fatalf("home=%+v", r)
	}
}

func TestPortsSinceSurvivesReappearance(t *testing.T) {
	e := testMethodEnv(t)
	e.ProcRoot = t.TempDir()
	file := path.Join(e.ProcRoot, "net/tcp")
	row := "0: 0100007F:1435 0 0A 0 0 0 0 0 999\n"
	writeTestFile(t, file, row)
	now := time.Now().UTC()
	e.Now = func() time.Time { return now }
	s := serveState{cli: &cli{env: e}, tmux: tmuxRunner{env: e}}
	first, err := s.portsSnapshot(context.Background(), nil)
	if err != nil || len(first.Ports) != 1 {
		t.Fatalf("first=%+v %v", first, err)
	}
	writeTestFile(t, file, "")
	empty, err := s.portsSnapshot(context.Background(), first.Ports)
	if err != nil || len(empty.Ports) != 0 {
		t.Fatal("port did not disappear")
	}
	now = now.Add(time.Hour)
	writeTestFile(t, file, row)
	again, err := s.portsSnapshot(context.Background(), empty.Ports)
	if err != nil || len(again.Ports) != 1 || again.Ports[0].Since != first.Ports[0].Since {
		t.Fatal("first-seen time was reset")
	}
}
