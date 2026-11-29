package helper

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"reflect"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"phroura/internal/proto"
)

func writeShellExecutable(t *testing.T, file string) {
	t.Helper()
	writeTestFile(t, file, "#!/bin/sh\nexit 0\n")
	if err := os.Chmod(file, 0700); err != nil {
		t.Fatal(err)
	}
}

func TestShellHistoryConcurrentTrim(t *testing.T) {
	env := shellTestEnv(t)
	a := &serveState{cli: &cli{env: env}}
	b := &serveState{cli: &cli{env: env}}
	home, _ := env.homeDir()
	history := path.Join(home, ".phroura", "shell", shellHistoryFile)
	now := time.Now().UTC()
	var data strings.Builder
	for i := range 2400 {
		fmt.Fprintln(&data, string(mustShellJSON(t, shellHistoryEntry{Dir: "/root", Command: fmt.Sprintf("old-%04d", i), At: now})))
	}
	writeTestFile(t, history, data.String())
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var wg sync.WaitGroup
	start := make(chan struct{})
	errs := make(chan error, 2)
	for i, state := range []*serveState{a, b} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for j := range 25 {
				err := state.appendShellHistory(ctx, shellHistoryEntry{Dir: "/root", Command: fmt.Sprintf("worker-%d-%d\necho \"done\"", i, j), At: now})
				if err != nil {
					errs <- err
					break
				}
			}
		}()
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	file, err := os.Open(history)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	mode, err := file.Stat()
	if err != nil || mode.Mode().Perm() != 0600 {
		t.Fatalf("bad mode after compaction: %v", err)
	}
	scanner := bufio.NewScanner(file)
	seen := make(map[string]bool)
	first := ""
	for scanner.Scan() {
		var row shellHistoryEntry
		if err := json.Unmarshal(scanner.Bytes(), &row); err != nil || row.Dir != "/root" || seen[row.Command] {
			t.Fatal("history lines interleaved or duplicated")
		}
		seen[row.Command] = true
		if first == "" {
			first = row.Command
		}
	}
	// The first append triggered 2401 -> 2000, then 49 further appends.
	if err := scanner.Err(); err != nil || len(seen) != 2049 || first != "old-0401" {
		t.Fatalf("after concurrent trimming: %d lines, first %q, error %v", len(seen), first, err)
	}
	for i := range 2 {
		for j := range 25 {
			if !seen[fmt.Sprintf("worker-%d-%d\necho \"done\"", i, j)] {
				t.Errorf("lost worker %d's record %d", i, j)
			}
		}
	}
}

func TestShellCompletionHistoryAndPathCache(t *testing.T) {
	env := shellTestEnv(t)
	root := t.TempDir()
	cwd := path.Join(root, "sub", "cwd")
	if err := os.MkdirAll(cwd, 0700); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, path.Join(root, ".git"), "gitdir: elsewhere")
	bin, other := t.TempDir(), t.TempDir()
	for _, name := range []string{"go", "golf", "gooo", "GO", "g o", "go\xfb", "go\u0080", "go界"} {
		writeShellExecutable(t, path.Join(bin, name))
	}
	writeShellExecutable(t, path.Join(other, "go"))
	writeTestFile(t, path.Join(bin, "gone"), "")
	if err := os.Symlink(path.Join(bin, "go"), path.Join(other, "gogo")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(bin, path.Join(other, "go-directory")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(path.Join(bin, "gone"), path.Join(other, "go-noexec")); err != nil {
		t.Fatal(err)
	}
	binLink := path.Join(t.TempDir(), "linked-bin")
	if err := os.Symlink(bin, binLink); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", "relative::"+binLink+":"+other)
	peer, _ := newShellTestPeer(t, env, cwd)
	now := time.Now().UTC().Add(-time.Hour)
	state := &serveState{cli: &cli{env: env}}
	entries := []shellHistoryEntry{
		{root, "git status", now.Add(time.Minute)},
		{root, "GO test", now.Add(2 * time.Minute)},
		{root, "Gopher", now},
		{root, "git status", now.Add(4 * time.Minute)},
		{root, "echo Go", now.Add(5 * time.Minute)},
		{root, "中G-σ", now.Add(6 * time.Minute)},
		{cwd, "go hidden", now.Add(7 * time.Minute)},
	}
	for _, entry := range entries {
		if err := state.appendShellHistory(context.Background(), entry); err != nil {
			t.Fatal(err)
		}
	}
	home, _ := env.homeDir()
	f, err := os.OpenFile(path.Join(home, ".phroura", "shell", shellHistoryFile), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, err = fmt.Fprintln(f, "malformed json")
	if closeErr := f.Close(); err != nil || closeErr != nil {
		t.Fatalf("malformed fixture write: %v, close: %v", err, closeErr)
	}
	complete := func(text string, limit int) proto.ShellCompleteResult {
		t.Helper()
		var result proto.ShellCompleteResult
		if err := peer.call(proto.MethodShellComplete, proto.ShellCompleteParams{
			Session: shellTestSession, Agent: proto.AgentClaude, Text: text, Limit: limit,
		}, &result); err != nil || result.CWD != cwd || result.Env != proto.ShellEnvServe {
			t.Fatalf("completion = %+v, error = %v", result, err)
		}
		return result
	}
	result := complete("go", 3)
	want := []proto.ShellHistoryMatch{
		{Command: "GO test", Match: []int{0, 1}}, {Command: "Gopher", Match: []int{0, 1}},
		{Command: "echo Go", Match: []int{5, 6}},
	}
	if !reflect.DeepEqual(result.History, want) || !slices.Equal(result.Commands, []string{"go", "go界", "gogo"}) {
		t.Fatalf("prefix completion = %+v", result)
	}
	result = complete("gς", 0)
	if !reflect.DeepEqual(result.History, []proto.ShellHistoryMatch{{Command: "中G-σ", Match: []int{1, 3}}}) {
		t.Fatalf("Unicode subsequence = %+v", result.History)
	}
	result = complete("", 0)
	if !reflect.DeepEqual(result.History, []proto.ShellHistoryMatch{
		{Command: "中G-σ"}, {Command: "echo Go"}, {Command: "git status"}, {Command: "GO test"}, {Command: "Gopher"},
	}) || len(result.Commands) != 0 {
		t.Fatalf("empty completion = %+v", result)
	}
	if err := os.Remove(path.Join(bin, "golf")); err != nil {
		t.Fatal(err)
	}
	writeShellExecutable(t, path.Join(bin, "go-new"))
	result = complete("  go", 50)
	if !slices.Equal(result.Commands, []string{"go", "go界", "gogo", "golf", "gooo"}) {
		t.Fatalf("did not use cached PATH names: %v", result.Commands)
	}
	if got := complete("go ", 0); len(got.Commands) != 0 {
		t.Fatalf("PATH completion after first word: %+v", got)
	}
	if got := complete("GO", 0); !slices.Equal(got.Commands, []string{"GO"}) {
		t.Fatalf("PATH prefix was case insensitive: %+v", got)
	}
	job := shellTestRun(t, peer, "echo just-accepted")
	// A subsequent completion includes an accepted command while its
	// output may still be pending and despite PATH containing no /bin.
	if got := complete("echo just", 0); len(got.History) != 1 || got.History[0].Command != "echo just-accepted" {
		t.Fatalf("accepted run missing from history: %+v", got)
	}
	shellTestEnd(t, peer, job.Job)
}

func TestShellPathCacheExpiry(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	file := path.Join(dir, "first")
	writeShellExecutable(t, file)
	var cache shellPathCache
	if names := cache.get(ctx, dir); !slices.Equal(names, []string{"first"}) {
		t.Fatalf("initial names: %v", names)
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	writeShellExecutable(t, path.Join(dir, "second"))
	cache.mu.Lock()
	cache.entries[dir].expires = time.Now().Add(-time.Second)
	cache.mu.Unlock()
	if names := cache.get(ctx, dir); !slices.Equal(names, []string{"second"}) {
		t.Fatalf("refreshed names: %v", names)
	}
}

func TestShellPathCacheReturnsPartialResultsWhenFilesystemBlocks(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	healthyDir := t.TempDir()
	old := path.Join(healthyDir, "old")
	writeShellExecutable(t, old)
	shellPath := healthyDir + ":/blocked"
	blocked := make(chan struct{})
	release := make(chan struct{})
	defer close(release)
	var once sync.Once
	calls := make(chan struct{}, 4)
	cache := shellPathCache{list: func(ctx context.Context, dir string, names map[string]bool, found func(string)) {
		if dir != "/blocked" {
			listShellExecutables(ctx, dir, names, found)
			return
		}
		calls <- struct{}{}
		once.Do(func() { close(blocked) })
		<-release
	}}
	results := make(chan []string, 2)
	go func() { results <- cache.get(ctx, shellPath) }()
	<-blocked
	go func() { results <- cache.get(ctx, shellPath) }()
	timer := time.NewTimer(2 * shellPathTimeout)
	defer timer.Stop()
	for range 2 {
		select {
		case names := <-results:
			if !slices.Equal(names, []string{"old"}) {
				t.Fatalf("partial scan = %v", names)
			}
		case <-timer.C:
			t.Fatal("completion waited for the blocked filesystem")
		}
	}
	if err := os.Remove(old); err != nil {
		t.Fatal(err)
	}
	writeShellExecutable(t, path.Join(healthyDir, "new"))
	cache.mu.Lock()
	cache.entries[shellPath].expires = time.Now().Add(-time.Second)
	cache.mu.Unlock()
	if names := cache.get(ctx, shellPath); !slices.Equal(names, []string{"new"}) {
		t.Fatalf("healthy PATH directory was not refreshed: %v", names)
	}
	if len(calls) != 1 {
		t.Fatal("concurrent callers repeated the blocked scan")
	}
}

func TestShellHistoryAndOutputFirstUseUnderUmask(t *testing.T) {
	env := shellTestEnv(t)
	home, _ := env.homeDir()
	base := path.Join(home, ".phroura", "shell")
	if err := os.MkdirAll(base, 0700); err != nil {
		t.Fatal(err)
	}
	state := &serveState{cli: &cli{env: env}}
	ctx := context.Background()
	history := path.Join(base, shellHistoryFile)
	entry := shellHistoryEntry{Dir: "/fixture", Command: "printf first", At: time.Now().UTC()}
	old := syscall.Umask(0400)
	defer syscall.Umask(old)
	if err := state.appendShellHistory(ctx, entry); err != nil {
		t.Fatal(err)
	}
	if contents, err := os.ReadFile(history); err != nil || string(contents) != string(mustShellJSON(t, entry))+"\n" {
		t.Fatalf("first history append did not persist: %v", err)
	}
	// Compaction also publishes a newly created history inode.
	tail := string(mustShellJSON(t, entry)) + "\n"
	if err := os.WriteFile(history, []byte(strings.Repeat(tail, 2400)), 0600); err != nil {
		t.Fatal(err)
	}
	entry.Command = "printf after-trim"
	if err := state.appendShellHistory(ctx, entry); err != nil {
		t.Fatal(err)
	}
	got := state.shellHistoryMatches(ctx, entry.Dir, "", 1)
	if len(got) != 1 || got[0].Command != entry.Command {
		t.Fatalf("cannot read compacted history: %+v", got)
	}
	outFile, err := state.saveShellOutput("sj_1", "fixture")
	if err != nil {
		t.Fatal(err)
	}
	for _, target := range []struct {
		name string
		mode os.FileMode
	}{{history, 0600}, {path.Dir(outFile), 0700}, {outFile, 0600}} {
		info, err := os.Stat(target.name)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != target.mode {
			t.Fatalf("%s mode = %o, want %o", path.Base(target.name), info.Mode().Perm(), target.mode)
		}
	}
	if data, err := os.ReadFile(outFile); err != nil || string(data) != "fixture" {
		t.Fatalf("cannot read first forward file: %v", err)
	}
}

func TestShellSharesLoginEnvironmentWithGit(t *testing.T) {
	env, _, home := loginEnvFixture(t, "echo probe >> \"$HOME/count\"; export PHROURA_TEST_EXPORT=shared")
	state := &serveState{cli: &cli{env: env}}
	ctx := context.Background()
	shell := state.loadLoginEnv(ctx, ctx, false)
	git, source, ok := state.gitEnvironment(ctx, ctx)
	state.workers.Wait()
	if shell == nil || shell.source != proto.ShellEnvLogin || !ok || source != proto.GitEnvLogin ||
		shellEnvValue(shell.values, "GIT_DIR") != "/wrong" || shellEnvValue(git, "GIT_DIR") != "" ||
		shellEnvValue(git, "PHROURA_TEST_EXPORT") != "shared" || gitReadFile(t, home, "count") != "probe\n" {
		t.Fatal("shell and git did not share a probe with their own environment overlays")
	}
}
