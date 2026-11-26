package helper

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"phroura/internal/proto"
)

func worktreeTestClock(e *Env) func(time.Duration) {
	var elapsed atomic.Int64
	e.Now = func() time.Time { return time.Unix(1_700_000_000, elapsed.Load()) }
	return func(d time.Duration) { elapsed.Add(int64(d)) }
}

func wrapWorktreeStatus(t *testing.T, e *Env, beforeStatus string) string {
	t.Helper()
	log := path.Join(t.TempDir(), "status-log")
	wrapWorktreeGit(t, e, `case "$*" in
  *'status --porcelain=v1'*)
    prev=; tree=
    for arg do
      if [ "$prev" = '-C' ]; then tree=$arg; break; fi
      prev=$arg
    done
    printf '%s\n' "$tree" >> `+shellQuote(log)+"\n"+beforeStatus+`
    ;;
esac
`)
	return log
}

func wrapWorktreeGit(t *testing.T, e *Env, intercept string) {
	t.Helper()
	git, err := e.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	tool := path.Join(t.TempDir(), "git")
	script := "#!/bin/sh\n" + intercept + "\nexec " + shellQuote(git) + " \"$@\"\n"
	if err := os.WriteFile(tool, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	e.LookPath = func(name string) (string, error) {
		if name == "git" {
			return tool, nil
		}
		return "", exec.ErrNotFound
	}
}

func worktreeStatusCounts(t *testing.T, log string) map[string]int {
	t.Helper()
	counts := make(map[string]int)
	contents, err := os.ReadFile(log)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	for root := range strings.SplitSeq(strings.TrimSuffix(string(contents), "\n"), "\n") {
		if root != "" {
			counts[root]++
		}
	}
	return counts
}

func waitForWorktreeTest(t *testing.T, description string, ready func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !ready() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", description)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestGitReadsReplyOutOfOrder(t *testing.T) {
	e, repo, _ := worktreeFixture(t)
	gate := path.Join(t.TempDir(), "release")
	log := wrapWorktreeStatus(t, &e, "while [ ! -e "+shellQuote(gate)+" ]; do sleep 0.02; done")
	p := newServePeer(t, e)
	p.hello(t)
	worktrees, changes := make(chan error, 1), make(chan error, 1)
	go func() {
		var got proto.GitWorktreesResult
		worktrees <- p.call(proto.MethodGitWorktrees, proto.GitWorktreesParams{Repo: repo}, &got)
	}()
	waitForWorktreeTest(t, "git.worktrees status", func() bool { return worktreeStatusCounts(t, log)[repo] == 1 })
	go func() {
		var got proto.GitChangesResult
		changes <- p.call(proto.MethodGitChanges, proto.GitChangesParams{Repo: repo}, &got)
	}()
	waitForWorktreeTest(t, "git.changes status", func() bool { return worktreeStatusCounts(t, log)[repo] == 2 })
	var launch proto.LaunchGetResult
	if err := p.call(proto.MethodLaunchGet, nil, &launch); err != nil {
		t.Fatal(err)
	}
	requireCode(t, p.call(proto.MethodGitChanges, proto.GitChangesParams{Repo: "relative"}, nil), proto.CodeInvalidParams)
	requireCode(t, p.call(proto.MethodGitWorktrees, proto.GitWorktreesParams{Repo: "relative"}, nil), proto.CodeInvalidParams)
	select {
	case err := <-worktrees:
		t.Fatalf("git.worktrees replied before release: %v", err)
	case err := <-changes:
		t.Fatalf("git.changes replied before release: %v", err)
	default:
	}
	writeTestFile(t, gate, "released")
	for _, done := range []chan error{worktrees, changes} {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
}

func TestGitReadsBypassBlockedSerialRequest(t *testing.T) {
	e, repo, _ := worktreeFixture(t)
	dir := t.TempDir()
	entered, release := path.Join(dir, "entered"), path.Join(dir, "release")
	wrapWorktreeGit(t, &e, `case "$*" in
  *'check-ignore --stdin -z'*)
    : > `+shellQuote(entered)+`
    while [ ! -e `+shellQuote(release)+` ]; do sleep 0.02; done
    ;;
esac`)
	p := newServePeer(t, e)
	p.hello(t)
	serial := make(chan error, 1)
	go func() {
		var got proto.GitIgnoredResult
		serial <- p.call(proto.MethodGitIgnored, proto.GitIgnoredParams{Dir: repo, Names: []string{"edit"}}, &got)
	}()
	waitForWorktreeTest(t, "serial git.ignored request", func() bool {
		_, err := os.Stat(entered)
		return err == nil
	})
	worktrees, changes := make(chan error, 1), make(chan error, 1)
	var trees proto.GitWorktreesResult
	var diff proto.GitChangesResult
	go func() { worktrees <- p.call(proto.MethodGitWorktrees, proto.GitWorktreesParams{Repo: repo}, &trees) }()
	go func() { changes <- p.call(proto.MethodGitChanges, proto.GitChangesParams{Repo: repo}, &diff) }()
	for _, done := range []chan error{worktrees, changes} {
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case err := <-serial:
			t.Fatalf("git.ignored replied before a Git read: %v", err)
		}
	}
	if trees.Current != repo || len(trees.Worktrees) != 1 || trees.Worktrees[0].Changes == nil || diff.Root != repo {
		t.Fatalf("worktrees = %+v, changes = %+v", trees, diff)
	}
	writeTestFile(t, release, "released")
	if err := <-serial; err != nil {
		t.Fatal(err)
	}
}

func TestGitWorktreeCacheReuse(t *testing.T) {
	e, repo, head := worktreeFixture(t)
	linked := path.Join(t.TempDir(), "linked")
	testGit(t, e, repo, "worktree", "add", "-b", "feat", linked)
	advance := worktreeTestClock(&e)
	readEnv := e
	log := wrapWorktreeStatus(t, &readEnv, "")
	s := serveState{cli: &cli{env: readEnv}}
	check := func(mainReads, linkedReads int) proto.GitWorktreesResult {
		t.Helper()
		value, err := s.gitWorktrees(t.Context(), proto.GitWorktreesParams{Repo: repo})
		if err != nil {
			t.Fatal(err)
		}
		got := value.(proto.GitWorktreesResult)
		if len(got.Worktrees) != 2 || got.Worktrees[0].Changes == nil || got.Worktrees[1].Changes == nil {
			t.Fatalf("worktrees = %+v", got)
		}
		if counts := worktreeStatusCounts(t, log); counts[repo] != mainReads || counts[linked] != linkedReads {
			t.Fatalf("status counts = %v, want main %d, linked %d", counts, mainReads, linkedReads)
		}
		return got
	}
	check(1, 1)
	check(1, 1)
	advance(3 * time.Second)
	check(2, 2)

	newHead := historyCommit(t, e, linked, "new head\n", 1700000001)
	if got := check(2, 3).Worktrees[1]; got.Head == nil || *got.Head != newHead || got.Branch != "feat" {
		t.Fatalf("new head = %+v", got)
	}
	testGit(t, e, linked, "branch", "-m", "renamed")
	if got := check(2, 4).Worktrees[1]; got.Head == nil || *got.Head != newHead || got.Branch != "renamed" {
		t.Fatalf("renamed branch = %+v", got)
	}
	testGit(t, e, repo, "remote", "add", "origin", "https://example.invalid/repo")
	testGit(t, e, repo, "update-ref", "refs/remotes/origin/main", head)
	testGit(t, e, repo, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
	if got := check(3, 5).Worktrees[1]; got.Base != "origin/main" || got.BaseAhead == nil || *got.BaseAhead != 1 {
		t.Fatalf("new default ref = %+v", got)
	}
}

func TestGitWorktreeCacheSingleFlight(t *testing.T) {
	e, repo, _ := worktreeFixture(t)
	linked := path.Join(t.TempDir(), "linked")
	testGit(t, e, repo, "worktree", "add", "-b", "feat", linked)
	gate := path.Join(t.TempDir(), "release")
	log := wrapWorktreeStatus(t, &e, "while [ ! -e "+shellQuote(gate)+" ]; do sleep 0.02; done")
	s := serveState{cli: &cli{env: e}}
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(func() { cancel(); s.workers.Wait() })
	type response struct {
		value any
		err   error
	}
	done := make(chan response, 2)
	query := func(dir string) {
		value, err := s.gitWorktrees(ctx, proto.GitWorktreesParams{Repo: dir})
		done <- response{value, err}
	}
	go query(repo)
	waitForWorktreeTest(t, "first query's status calls", func() bool {
		counts := worktreeStatusCounts(t, log)
		return counts[repo] == 1 && counts[linked] == 1
	})
	go query(linked)
	waitForWorktreeTest(t, "both queries to enter the cache", func() bool {
		c := &s.gitWorktreeCache
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.query == 2
	})
	writeTestFile(t, gate, "released")
	for range 2 {
		got := <-done
		if got.err != nil {
			t.Fatal(got.err)
		}
		for _, w := range got.value.(proto.GitWorktreesResult).Worktrees {
			if w.Changes == nil {
				t.Fatalf("missing shared reading: %+v", w)
			}
		}
	}
	if counts := worktreeStatusCounts(t, log); counts[repo] != 1 || counts[linked] != 1 {
		t.Fatalf("status counts = %v", counts)
	}
}

// The test expires the request after both refreshes reach their gate.
type worktreeTestDeadline struct{ context.Context }

func (ctx worktreeTestDeadline) Err() error {
	if ctx.Context.Err() != nil {
		return context.Cause(ctx.Context)
	}
	return nil
}

func TestGitWorktreeCacheDeadlineFallback(t *testing.T) {
	e, repo, head := worktreeFixture(t)
	linked := path.Join(t.TempDir(), "linked")
	testGit(t, e, repo, "worktree", "add", "-b", "feat", linked)
	advance := worktreeTestClock(&e)
	log := wrapWorktreeStatus(t, &e, "")
	s := serveState{cli: &cli{env: e}}
	serveCtx, cancelServe := context.WithCancel(t.Context())
	t.Cleanup(func() { cancelServe(); s.workers.Wait() })
	g, err := newServeGitRunner(e, repo)
	if err != nil {
		t.Fatal(err)
	}
	def := worktreeDefaultRef{fullRef: "refs/heads/main", display: "main"}
	list := func(includeLinked bool) proto.GitWorktreesResult {
		result := proto.GitWorktreesResult{Current: repo, Worktrees: []proto.GitWorktree{{Path: repo, Branch: "main", Head: &head}}}
		if includeLinked {
			result.Worktrees = append(result.Worktrees, proto.GitWorktree{Path: linked, Branch: "feat", Head: &head})
		}
		return result
	}
	baseline := list(false)
	s.readWorktreeStatuses(serveCtx, serveCtx, g, repo, &baseline, def)
	old := baseline.Worktrees[0]
	if old.Changes == nil || *old.Changes != 0 || old.State == nil || old.Base != "main" || old.BaseAhead == nil {
		t.Fatalf("baseline = %+v", old)
	}
	advance(3 * time.Second)
	writeTestFile(t, path.Join(repo, "edit"), "dirty\n")
	writeTestFile(t, path.Join(linked, "edit"), "dirty\n")
	started, release := make(chan string, 2), make(chan struct{})
	refreshCtx := context.WithValue(serveCtx, gitViewReadyKey{}, func(g gitRunner) {
		started <- g.repo
		select {
		case <-release:
		case <-serveCtx.Done():
		}
	})
	request, expireRequest := context.WithCancelCause(serveCtx)
	defer expireRequest(context.Canceled)
	requestCtx := worktreeTestDeadline{request}
	timedOut := list(true)
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.readWorktreeStatuses(requestCtx, refreshCtx, g, repo, &timedOut, def)
	}()
	seen := make(map[string]bool)
	for range 2 {
		select {
		case root := <-started:
			seen[root] = true
		case <-time.After(10 * time.Second):
			t.Fatal("timed out waiting for refresh to open its view")
		}
	}
	if !seen[repo] || !seen[linked] {
		t.Fatalf("started refreshes = %v", seen)
	}
	expireRequest(context.DeadlineExceeded)
	<-done
	if got := timedOut.Worktrees[0]; requestCtx.Err() != context.DeadlineExceeded || got.Changes != old.Changes || got.State != old.State || got.BaseAhead != old.BaseAhead {
		t.Fatalf("deadline fallback = %+v, deadline error = %v", got, requestCtx.Err())
	}
	if got := timedOut.Worktrees[1]; got.Changes != nil || got.State != nil || got.BaseAhead != nil {
		t.Fatalf("missing reading = %+v", got)
	}
	close(release)
	s.workers.Wait()
	next := list(true)
	s.readWorktreeStatuses(serveCtx, serveCtx, g, repo, &next, def)
	for _, w := range next.Worktrees {
		if w.Changes == nil || *w.Changes != 1 || w.State == nil || *w.State == *old.State {
			t.Fatalf("finished background reading = %+v", w)
		}
	}
	if counts := worktreeStatusCounts(t, log); counts[repo] != 2 || counts[linked] != 1 {
		t.Fatalf("unexpected extra refresh: %v", counts)
	}
}

func TestGitWorktreeCacheFailedRead(t *testing.T) {
	e, repo, _ := worktreeFixture(t)
	advance := worktreeTestClock(&e)
	readEnv := e
	fail := path.Join(t.TempDir(), "fail")
	log := wrapWorktreeStatus(t, &readEnv, "if [ -e "+shellQuote(fail)+" ]; then exit 1; fi")
	s := serveState{cli: &cli{env: readEnv}}
	query := func(wantReads int) proto.GitWorktree {
		t.Helper()
		value, err := s.gitWorktrees(t.Context(), proto.GitWorktreesParams{Repo: repo})
		if err != nil {
			t.Fatal(err)
		}
		if count := worktreeStatusCounts(t, log)[repo]; count != wantReads {
			t.Fatalf("status ran %d times, want %d", count, wantReads)
		}
		return value.(proto.GitWorktreesResult).Worktrees[0]
	}
	old := query(1)
	if old.Changes == nil || old.State == nil {
		t.Fatalf("initial reading = %+v", old)
	}
	writeTestFile(t, fail, "fail")
	advance(3 * time.Second)
	if got := query(2); got.State != old.State || got.Changes != old.Changes {
		t.Fatalf("failed refresh lost the old reading: %+v", got)
	}
	if got := query(2); got.State != old.State || got.Changes != old.Changes {
		t.Fatalf("retry window lost the old reading: %+v", got)
	}
	newHead := historyCommit(t, e, repo, "new\n", 1700000001)
	if got := query(3); got.Head == nil || *got.Head != newHead || got.Changes != nil || got.State != nil {
		t.Fatalf("new HEAD reused the old reading: %+v", got)
	}
	if got := query(3); got.Changes != nil || got.State != nil {
		t.Fatalf("retry window without a prior reading = %+v", got)
	}
}

func TestGitWorktreeStatusLocalBranch(t *testing.T) {
	for _, tt := range []struct {
		header, want string
		ok           bool
	}{
		{"main", "main", true},
		{"feat/topic...origin/feat/topic [ahead 1, behind 2]", "feat/topic", true},
		{"main...origin/main [gone]", "main", true},
		{"HEAD (no branch)", "", true},
		{"No commits yet on 中文", "中文", true},
		{"No commits yet on main...origin/main [gone]", "main", true},
		{"Initial commit on main", "main", true},
		{"", "", false},
		{"HEAD (unknown)", "", false},
		{"No commits yet on ", "", false},
		{"main...", "", false},
		{"main...origin/main [ahead 1", "", false},
	} {
		if got, ok := statusLocalBranch(tt.header); got != tt.want || ok != tt.ok {
			t.Errorf("statusLocalBranch(%q) = (%q, %t), want (%q, %t)", tt.header, got, ok, tt.want, tt.ok)
		}
	}
	if header, _ := cutStatusBranch([]byte("## main")); header != "" {
		t.Errorf("incomplete branch record gave %q", header)
	}
}

func TestGitWorktreeCacheRejectsChangedBranch(t *testing.T) {
	e, repo, head := worktreeFixture(t)
	advance := worktreeTestClock(&e)
	s := serveState{cli: &cli{env: e}}
	g, err := newServeGitRunner(e, repo)
	if err != nil {
		t.Fatal(err)
	}
	def := worktreeDefaultRef{fullRef: "refs/heads/main", display: "main"}
	// These are the same records captured from branch main before the switch.
	read := func() proto.GitWorktree {
		result := proto.GitWorktreesResult{Current: repo, Worktrees: []proto.GitWorktree{{Path: repo, Branch: "main", Head: &head}}}
		s.readWorktreeStatuses(t.Context(), t.Context(), g, repo, &result, def)
		return result.Worktrees[0]
	}
	old := read()
	if old.Changes == nil || *old.Changes != 0 || old.State == nil {
		t.Fatalf("baseline = %+v", old)
	}
	testGit(t, e, repo, "switch", "-c", "other")
	writeTestFile(t, path.Join(repo, "edit"), "dirty\n")
	advance(3 * time.Second)
	if got := read(); got.Changes != old.Changes || got.State != old.State {
		t.Fatalf("status from other branch replaced the main reading: %+v", got)
	}
	testGit(t, e, repo, "switch", "main")
	if got := read(); got.Changes != old.Changes || got.State != old.State {
		t.Fatalf("failed attempt did not preserve the retry window: %+v", got)
	}
	advance(3 * time.Second)
	if got := read(); got.Changes == nil || *got.Changes != 1 || got.State == nil || *got.State == *old.State {
		t.Fatalf("status after the retry window = %+v", got)
	}
}

func TestGitWorktreeCacheRemovedFlight(t *testing.T) {
	const repoKey, linked = "/main", "/linked"
	full := proto.GitWorktreesResult{Current: repoKey, Worktrees: []proto.GitWorktree{{Path: repoKey}, {Path: linked, Branch: "topic"}}}
	missing := proto.GitWorktreesResult{Current: repoKey, Worktrees: full.Worktrees[:1]}
	s := serveState{}
	c := &s.gitWorktreeCache
	now := time.Now()
	repo, waits := c.prepare(repoKey, &full, "", now)
	old := waits[1].entry
	flight := &worktreeRefresh{repoKey: repoKey, entry: old}
	c.flights[linked] = flight
	c.prepare(repoKey, &missing, "", now)
	if repo.entries[linked] != nil || !old.invalid {
		t.Fatal("removed worktree was not invalidated")
	}
	_, waits = c.prepare(repoKey, &full, "", now)
	newEntry := waits[1].entry
	if newEntry == old || !waits[1].waiting || newEntry.key != old.key {
		t.Fatalf("recreated worktree entry = %+v", newEntry)
	}
	if got := s.startWorktreeRefresh(t.Context(), gitRunner{}, repo, newEntry); got != nil {
		t.Fatal("recreated worktree did not wait for the old flight to release its path")
	}
	state := "old flight result"
	old.reading.state = &state
	delete(c.flights, linked)
	_, waits = c.prepare(repoKey, &full, "", now)
	if waits[1].entry != newEntry || waits[1].reading.state != nil || !waits[1].waiting {
		t.Fatal("recreated worktree picked up the completed old reading")
	}
}

func TestGitWorktreeCacheKeepsBaseCountsWhenRevListFails(t *testing.T) {
	e, repo, _ := worktreeFixture(t)
	advance := worktreeTestClock(&e)
	fail := path.Join(t.TempDir(), "fail-rev-list")
	wrapWorktreeGit(t, &e, `case "$*" in
  *'rev-list --left-right --count'*) if [ -e `+shellQuote(fail)+` ]; then exit 1; fi;;
esac`)
	s := serveState{cli: &cli{env: e}}
	query := func(s *serveState) proto.GitWorktree {
		t.Helper()
		value, err := s.gitWorktrees(t.Context(), proto.GitWorktreesParams{Repo: repo})
		if err != nil {
			t.Fatal(err)
		}
		return value.(proto.GitWorktreesResult).Worktrees[0]
	}
	old := query(&s)
	if old.Base != "main" || old.BaseAhead == nil || old.BaseBehind == nil || old.Changes == nil || *old.Changes != 0 || old.State == nil {
		t.Fatalf("baseline = %+v", old)
	}
	writeTestFile(t, fail, "fail")
	writeTestFile(t, path.Join(repo, "edit"), "dirty\n")
	advance(3 * time.Second)
	if got := query(&s); got.Base != old.Base || got.BaseAhead != old.BaseAhead || got.BaseBehind != old.BaseBehind ||
		got.Changes == nil || *got.Changes != 1 || got.State == nil || *got.State == *old.State {
		t.Fatalf("failed rev-list refresh = %+v", got)
	}
	if got := query(&serveState{cli: s.cli}); got.Base != "" || got.BaseAhead != nil || got.BaseBehind != nil || got.Changes == nil || *got.Changes != 1 {
		t.Fatalf("failed rev-list without cached counts = %+v", got)
	}
}

func TestGitWorktreeCacheSkipsExpiredRequest(t *testing.T) {
	const repoKey, linked = "/main", "/linked"
	def := worktreeDefaultRef{fullRef: "refs/heads/main", display: "main"}
	result := proto.GitWorktreesResult{Current: repoKey, Worktrees: []proto.GitWorktree{{Path: repoKey}, {Path: linked}}}
	s := serveState{cli: &cli{}}
	c := &s.gitWorktreeCache
	now := time.Now()
	repo, waits := c.prepare(repoKey, &result, def.fullRef, now)
	old, removed := waits[0].entry, waits[1].entry
	old.started, old.attempted = now, true
	state, changes := "old", 1
	old.reading = worktreeReading{state: &state, changes: &changes}
	result.Worktrees = result.Worktrees[:1]
	ctx, cancel := context.WithDeadline(t.Context(), now)
	defer cancel()
	s.readWorktreeStatuses(ctx, t.Context(), gitRunner{}, repoKey, &result, worktreeDefaultRef{})
	if got := result.Worktrees[0]; got.Changes != nil || got.State != nil {
		t.Fatalf("expired request filled a reading: %+v", got)
	}
	if c.query != 1 || repo.entries[repoKey] != old || repo.entries[linked] != removed || old.reading.state != &state {
		t.Fatal("expired request changed the cache")
	}
}

func TestGitReadsRateLimited(t *testing.T) {
	s := serveState{cli: &cli{}}
	s.gitReads.Store(maxGitReads)
	err := s.gitRead(t.Context(), &proto.Request{Method: proto.MethodGitWorktrees}, func(context.Context) (any, error) {
		t.Error("a refused read ran")
		return nil, nil
	})
	requireCode(t, err, proto.CodeRateLimited)
	if got := s.gitReads.Load(); got != maxGitReads {
		t.Fatalf("reads in progress = %d, want %d", got, maxGitReads)
	}
}

func TestGitWorktreeCacheExpiredRequestUsesExactReadings(t *testing.T) {
	const repoKey = "/main"
	def := worktreeDefaultRef{fullRef: "refs/heads/main", display: "main"}
	head, other := "a1", "b2"
	listing := func(head *string) proto.GitWorktreesResult {
		return proto.GitWorktreesResult{Current: repoKey, Worktrees: []proto.GitWorktree{{Path: repoKey, Branch: "main", Head: head}}}
	}
	s := serveState{cli: &cli{}}
	c := &s.gitWorktreeCache
	now := time.Now()
	first := listing(&head)
	repo, waits := c.prepare(repoKey, &first, def.fullRef, now)
	entry := waits[0].entry
	state, changes, ahead, behind := "old", 2, 1, 0
	entry.started, entry.attempted = now, true
	entry.reading = worktreeReading{state: &state, changes: &changes, baseAhead: &ahead, baseBehind: &behind}
	ctx, cancel := context.WithDeadline(t.Context(), now)
	defer cancel()
	same := listing(&head)
	s.readWorktreeStatuses(ctx, t.Context(), gitRunner{}, repoKey, &same, def)
	if w := same.Worktrees[0]; w.Changes == nil || *w.Changes != 2 || w.State == nil || *w.State != "old" || w.Base != "main" || w.BaseAhead == nil {
		t.Fatalf("expired request with a reading of the same key: %+v", w)
	}
	moved := listing(&other)
	s.readWorktreeStatuses(ctx, t.Context(), gitRunner{}, repoKey, &moved, def)
	if w := moved.Worktrees[0]; w.Changes != nil || w.State != nil {
		t.Fatalf("expired request used the reading of another HEAD: %+v", w)
	}
	if c.query != 1 || repo.entries[repoKey] != entry || len(c.flights) != 0 {
		t.Fatal("expired request changed the cache")
	}
}

// A reading made since the request found the worktree stale, by a flight it
// could not join because another entry held the path, is used as it is.
func TestGitWorktreeCacheUsesReadingFromMissedFlight(t *testing.T) {
	e, repo, _ := worktreeFixture(t)
	log := wrapWorktreeStatus(t, &e, "")
	s := serveState{cli: &cli{env: e}}
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(func() { cancel(); s.workers.Wait() })
	c := &s.gitWorktreeCache
	c.mu.Lock()
	c.repository(repo)
	c.flights[repo] = &worktreeRefresh{repoKey: repo, entry: &cachedWorktree{key: worktreeReadingKey{path: repo, branch: "other"}}}
	c.mu.Unlock()
	type response struct {
		value any
		err   error
	}
	done := make(chan response, 1)
	go func() {
		value, err := s.gitWorktrees(ctx, proto.GitWorktreesParams{Repo: repo})
		done <- response{value, err}
	}()
	var entry *cachedWorktree
	waitForWorktreeTest(t, "the request to wait for the path", func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		if r := c.repos[repo]; r != nil {
			entry = r.entries[repo]
		}
		return entry != nil
	})
	c.mu.Lock()
	delete(c.flights, repo)
	changes, state := 7, "missed"
	entry.reading = worktreeReading{changes: &changes, state: &state}
	entry.started, entry.attempted = s.cli.env.now(), true
	close(c.changed)
	c.changed = make(chan struct{})
	c.mu.Unlock()
	got := <-done
	if got.err != nil {
		t.Fatal(got.err)
	}
	if w := got.value.(proto.GitWorktreesResult).Worktrees[0]; w.Changes == nil || *w.Changes != 7 {
		t.Fatalf("missed reading not used: %+v", w)
	}
	if n := worktreeStatusCounts(t, log)[repo]; n != 0 {
		t.Fatalf("status ran %d times for a fresh reading", n)
	}
}

func TestGitWorktreeCacheBareRepositoryKey(t *testing.T) {
	e, repo, _ := worktreeFixture(t)
	dir := t.TempDir()
	bare, first, second := path.Join(dir, "bare.git"), path.Join(dir, "a"), path.Join(dir, "b")
	testGit(t, e, repo, "clone", "--bare", "--", repo, bare)
	testGit(t, e, bare, "worktree", "add", "-b", "one", first)
	testGit(t, e, bare, "worktree", "add", "-b", "two", second)
	worktreeTestClock(&e)
	readEnv := e
	log := wrapWorktreeStatus(t, &readEnv, "")
	s := serveState{cli: &cli{env: readEnv}}
	query := func(wantEntries int) {
		t.Helper()
		value, err := s.gitWorktrees(t.Context(), proto.GitWorktreesParams{Repo: second})
		if err != nil {
			t.Fatal(err)
		}
		result := value.(proto.GitWorktreesResult)
		if len(result.Worktrees) != wantEntries || result.Worktrees[wantEntries-1].Path != second || result.Worktrees[wantEntries-1].Changes == nil {
			t.Fatalf("bare worktrees = %+v", result)
		}
	}
	query(2)
	testGit(t, e, bare, "worktree", "remove", first)
	query(1)
	if counts := worktreeStatusCounts(t, log); counts[first] != 1 || counts[second] != 1 {
		t.Fatalf("deleting the first visible worktree lost the cached reading: %v", counts)
	}
	c := &s.gitWorktreeCache
	c.mu.Lock()
	defer c.mu.Unlock()
	if r := c.repos[bare]; len(c.repos) != 1 || r == nil || r.entries[first] != nil || r.entries[second] == nil {
		t.Fatalf("bare repository cache = %+v", c.repos)
	}
}

func TestGitWorktreeCacheGlobalLimitAndClose(t *testing.T) {
	e := Env{LookPath: func(string) (string, error) { return "/bin/true", nil }}
	gate := path.Join(t.TempDir(), "release")
	log := wrapWorktreeStatus(t, &e, "while [ ! -e "+shellQuote(gate)+" ]; do sleep 0.02; done")
	git, err := e.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	s := serveState{cli: &cli{env: e}}
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(func() { cancel(); s.workers.Wait() })
	first := proto.GitWorktreesResult{Current: "/one", Worktrees: []proto.GitWorktree{{Path: "/one"}, {Path: "/two"}, {Path: "/three"}}}
	second := proto.GitWorktreesResult{Current: "/four", Worktrees: []proto.GitWorktree{{Path: "/four"}, {Path: "/five"}}}
	for _, result := range []*proto.GitWorktreesResult{&first, &second} {
		if !s.worker(ctx, func() {
			s.readWorktreeStatuses(ctx, ctx, gitRunner{executable: git}, result.Current, result, worktreeDefaultRef{})
		}) {
			t.Fatal("failed to start query")
		}
	}
	waitForWorktreeTest(t, "four simultaneous status calls", func() bool { return len(worktreeStatusCounts(t, log)) == 4 })
	c := &s.gitWorktreeCache
	c.mu.Lock()
	flights, slots := len(c.flights), len(c.slots)
	c.mu.Unlock()
	if flights != 5 || slots != 4 {
		t.Fatalf("in-flight refreshes = %d, active slots = %d", flights, slots)
	}
	cancel()
	s.workers.Wait()
	if len(c.flights) != 0 || len(c.slots) != 0 || len(worktreeStatusCounts(t, log)) != 4 {
		t.Fatalf("after close: flights = %d, slots = %d, status calls = %v", len(c.flights), len(c.slots), worktreeStatusCounts(t, log))
	}
	attempted := 0
	for _, repo := range c.repos {
		for _, entry := range repo.entries {
			if entry.attempted {
				attempted++
			}
		}
	}
	if attempted != 4 {
		t.Fatalf("closed while waiting for a slot recorded an attempt: %d attempts", attempted)
	}
}

func TestGitWorktreeCacheIntervalAndCleanup(t *testing.T) {
	var e Env
	advance := worktreeTestClock(&e)
	var c worktreeCache
	result := proto.GitWorktreesResult{Current: "/main", Worktrees: []proto.GitWorktree{{Path: "/main"}, {Path: "/linked"}, {Path: "/gone"}}}
	repo, _ := c.prepare("/main", &result, "", e.now())
	if got := worktreeRefreshInterval(2, repo.average); got != 2*time.Second {
		t.Fatalf("interval without samples = %v", got)
	}
	repo.recordDuration(3 * time.Second)
	if repo.average != 3*time.Second {
		t.Fatalf("first average = %v", repo.average)
	}
	repo.recordDuration(5 * time.Second)
	if repo.average != 3500*time.Millisecond {
		t.Fatalf("updated average = %v", repo.average)
	}
	if got := worktreeRefreshInterval(2, repo.average); got != 7*time.Second {
		t.Fatalf("adaptive interval = %v", got)
	}
	if got := worktreeRefreshInterval(31, repo.average); got != 60*time.Second {
		t.Fatalf("capped interval = %v", got)
	}
	if got := worktreeRefreshInterval(3, 500*time.Millisecond); got != 2*time.Second {
		t.Fatalf("minimum interval = %v", got)
	}
	for _, entry := range repo.entries {
		entry.started, entry.attempted = e.now(), true
	}
	advance(2 * time.Second)
	_, waits := c.prepare("/main", &result, "", e.now())
	if !waits[0].waiting || waits[1].waiting || waits[2].waiting {
		t.Fatalf("freshness after two seconds = %+v", waits)
	}
	advance(5 * time.Second)
	_, waits = c.prepare("/main", &result, "", e.now())
	if !waits[1].waiting || !waits[2].waiting {
		t.Fatalf("freshness after seven seconds = %+v", waits)
	}
	result.Truncated = true
	result.Worktrees = result.Worktrees[:2]
	c.prepare("/main", &result, "", e.now())
	if repo.entries["/gone"] == nil {
		t.Fatal("truncated listing removed a cached entry")
	}
	result.Truncated = false
	c.prepare("/main", &result, "", e.now())
	if repo.entries["/gone"] != nil {
		t.Fatal("full listing kept a removed worktree")
	}
	for i := range maxWorktreeRepos - 1 {
		other := proto.GitWorktreesResult{Worktrees: []proto.GitWorktree{{Path: fmt.Sprintf("/repo-%d", i)}}}
		c.prepare(other.Worktrees[0].Path, &other, "", e.now())
	}
	c.prepare("/main", &result, "", e.now())
	other := proto.GitWorktreesResult{Worktrees: []proto.GitWorktree{{Path: "/last"}}}
	c.prepare("/last", &other, "", e.now())
	if len(c.repos) != maxWorktreeRepos || c.repos["/repo-0"] != nil || c.repos["/main"] != repo {
		t.Fatalf("repository eviction: count = %d, oldest still present = %v, main still present = %v", len(c.repos), c.repos["/repo-0"] != nil, c.repos["/main"] == repo)
	}
}
