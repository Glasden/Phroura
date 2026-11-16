//go:build linux

package helper

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"phroura/internal/proto"
)

func fsRunFixture(t *testing.T) (*serveState, string, *lockedBuffer) {
	t.Helper()
	env := testMethodEnv(t)
	logs := &lockedBuffer{}
	return &serveState{cli: &cli{env: env, stderr: &syncWriter{w: logs}}}, t.TempDir(), logs
}

func fsRunExecute(t *testing.T, s *serveState, ctx context.Context, items ...proto.FSItem) proto.FSJob {
	t.Helper()
	p := proto.FSRunParams{Op: proto.FSRunRemove, Items: items}
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	j := fsRunTestJob(t, s, ctx, p)
	event := s.executeFSJob(j, nil)
	s.logFSJob(j, event)
	return event
}

func fsRunTestJob(t *testing.T, s *serveState, ctx context.Context, p proto.FSRunParams) *fsJob {
	t.Helper()
	home, err := s.cli.env.homeDir()
	if err != nil {
		t.Fatal(err)
	}
	protected, err := s.fsProtection(ctx, home)
	if err != nil {
		t.Fatal(err)
	}
	return &fsJob{id: "fj_1", p: p, ctx: ctx, protected: protected}
}

func fsRunExists(t *testing.T, name string, want bool) {
	t.Helper()
	_, err := os.Lstat(name)
	if (err == nil) != want || err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("exists %q: %v; want %v", name, err, want)
	}
}

func TestFSRunRemovalKindsLiteralOrderAndMissing(t *testing.T) {
	s, root, logs := fsRunFixture(t)
	outside := path.Join(t.TempDir(), "keep")
	writeTestFile(t, outside, "unchanged")
	for _, name := range []string{"tree/nested/file", "tree/other", "literal;$(false)\n字"} {
		writeTestFile(t, path.Join(root, name), "data")
	}
	if err := os.Symlink(outside, path.Join(root, "tree/link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(path.Dir(outside), path.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	fifo := path.Join(root, "fifo")
	if err := syscall.Mkfifo(fifo, 0600); err != nil {
		t.Fatal(err)
	}
	event := fsRunExecute(t, s, context.Background(),
		proto.FSItem{Path: path.Join(root, "tree"), Kind: "dir"},
		proto.FSItem{Path: path.Join(root, "tree/nested/file"), Kind: "file"},
		proto.FSItem{Path: path.Join(root, "link"), Kind: "link"},
		proto.FSItem{Path: path.Join(root, "fifo"), Kind: "file"},
		proto.FSItem{Path: path.Join(root, "literal;$(false)\n字"), Kind: "file"})
	if event.State != "done" || event.Entries != 8 || event.Failed != 0 || event.ElapsedMs < 1 {
		t.Fatalf("event %+v", event)
	}
	fsRunExists(t, outside, true)
	children, err := os.ReadDir(root)
	if err != nil || len(children) != 0 {
		t.Fatalf("remaining: %v %v", children, err)
	}
	if strings.Contains(logs.String(), root) || strings.Contains(logs.String(), outside) {
		t.Fatal("path leaked to logs")
	}
}

func TestFSRunKindMismatchBestEffortFailuresBounded(t *testing.T) {
	s, root, _ := fsRunFixture(t)
	var items []proto.FSItem
	for i := 0; i < 25; i++ {
		name := path.Join(root, fmt.Sprint(i))
		writeTestFile(t, name, "keep")
		items = append(items, proto.FSItem{Path: name, Kind: "dir"})
	}
	dir := path.Join(root, "directory")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	target := path.Join(root, "0")
	link := path.Join(root, "link")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	items = append(items, proto.FSItem{Path: dir, Kind: "file"}, proto.FSItem{Path: link, Kind: "file"})
	good := path.Join(root, "good")
	writeTestFile(t, good, "delete")
	items = append(items, proto.FSItem{Path: good, Kind: "file"})
	event := fsRunExecute(t, s, context.Background(), items...)
	if event.State != "failed" || event.Entries != 1 || event.Failed != 27 || len(event.Failures) != 20 {
		t.Fatalf("event %+v", event)
	}
	for i, f := range event.Failures {
		if f.Reason != "changed" || f.Path != items[i].Path {
			t.Fatalf("failure %+v", f)
		}
	}
	fsRunExists(t, good, false)
	fsRunExists(t, target, true)
	fsRunExists(t, dir, true)
	fsRunExists(t, link, true)
}

func TestFSRunNoSymlinkOrReplacementTraversal(t *testing.T) {
	for _, swap := range []string{"link", "directory"} {
		for _, nested := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/nested=%v", swap, nested), func(t *testing.T) {
				s, root, _ := fsRunFixture(t)
				target := path.Join(root, "selected")
				victim := target
				if nested {
					victim = path.Join(target, "child")
				}
				writeTestFile(t, path.Join(victim, "original"), "keep")
				outside := t.TempDir()
				writeTestFile(t, path.Join(outside, "keep"), "keep")
				moved := path.Join(root, "moved")
				s.fsConfig.beforeUse = func(name string) {
					if name != victim {
						return
					}
					if err := os.Rename(victim, moved); err != nil {
						t.Fatal(err)
					}
					if swap == "link" {
						if err := os.Symlink(outside, victim); err != nil {
							t.Fatal(err)
						}
					} else {
						writeTestFile(t, path.Join(victim, "replacement"), "keep")
					}
				}
				event := fsRunExecute(t, s, context.Background(), proto.FSItem{Path: target, Kind: "dir"})
				if event.State != "failed" || event.Entries != 0 || event.Failed != 1 || event.Failures[0] != (proto.FSFailure{Path: victim, Reason: "changed"}) {
					t.Fatalf("event %+v", event)
				}
				fsRunExists(t, path.Join(moved, "original"), true)
				fsRunExists(t, path.Join(outside, "keep"), true)
				fsRunExists(t, victim, true)
			})
		}
	}

}

func TestFSRunMountBoundaryAndParentFailures(t *testing.T) {
	s, root, _ := fsRunFixture(t)
	selected := path.Join(root, "selected")
	mount := path.Join(selected, "parent/mount")
	writeTestFile(t, path.Join(mount, "keep"), "data")
	writeTestFile(t, path.Join(selected, "other"), "remove")
	info, err := os.Stat(mount)
	if err != nil {
		t.Fatal(err)
	}
	s.fsConfig.sameDevice = func(a, b os.FileInfo) bool { return !os.SameFile(b, info) }
	event := fsRunExecute(t, s, context.Background(), proto.FSItem{Path: selected, Kind: "dir"})
	if event.State != "failed" || event.Entries != 1 || event.Failed != 1 || event.Failures[0] != (proto.FSFailure{Path: mount, Reason: "mount"}) {
		t.Fatalf("event %+v", event)
	}
	fsRunExists(t, path.Join(mount, "keep"), true)
	fsRunExists(t, path.Join(selected, "other"), false)
	// The selected item is the baseline, even if it is itself a mount point.
	s.fsConfig.sameDevice = func(a, b os.FileInfo) bool { t.Fatal("compared top item to parent device"); return false }
	empty := path.Join(root, "empty")
	if err := os.Mkdir(empty, 0700); err != nil {
		t.Fatal(err)
	}
	event = fsRunExecute(t, s, context.Background(), proto.FSItem{Path: empty, Kind: "dir"})
	if event.State != "done" || event.Entries != 1 {
		t.Fatalf("top mount baseline %+v", event)
	}
}

func TestFSRunErrorReasonsAndPermission(t *testing.T) {
	for err, want := range map[error]string{syscall.EACCES: "permission", syscall.EPERM: "permission", syscall.EBUSY: "busy", syscall.EIO: "io"} {
		if got := fsErrorReason(&os.PathError{Op: "unlink", Path: "private", Err: err}); got != want {
			t.Errorf("%v: %s", err, got)
		}
	}
	if os.Getuid() == 0 {
		t.Skip("root bypasses directory write permissions")
	}
	s, root, _ := fsRunFixture(t)
	locked := path.Join(root, "locked")
	writeTestFile(t, path.Join(locked, "keep"), "data")
	if err := os.Chmod(locked, 0500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(locked, 0700)
	writeTestFile(t, path.Join(root, "other"), "remove")
	event := fsRunExecute(t, s, context.Background(), proto.FSItem{Path: root, Kind: "dir"})
	if event.Failed != 1 || event.Failures[0].Reason != "permission" || event.Entries != 1 {
		t.Fatalf("event %+v", event)
	}
}

func TestFSRunProgressCancellationAndTimeout(t *testing.T) {
	s, root, _ := fsRunFixture(t)
	var items []proto.FSItem
	for i := 0; i < 12; i++ {
		name := path.Join(root, fmt.Sprint(i))
		writeTestFile(t, name, "data")
		items = append(items, proto.FSItem{Path: name, Kind: "file"})
	}
	now := time.Unix(0, 0)
	s.fsConfig.now = func() time.Time { now = now.Add(100 * time.Millisecond); return now }
	var events []proto.FSJob
	var stamps []time.Time
	event := s.executeFSJob(fsRunTestJob(t, s, context.Background(), proto.FSRunParams{Op: "remove", Items: items}), func(e proto.FSJob) { events = append(events, e); stamps = append(stamps, now) })
	if event.State != "done" || event.Entries != 12 || len(events) != 2 {
		t.Fatalf("final %+v progress %+v", event, events)
	}
	for i, e := range events {
		if e.State != "running" || e.Entries != int64((i+1)*5) || e.ElapsedMs != 0 {
			t.Fatalf("progress %+v", e)
		}
		if i > 0 && stamps[i].Sub(stamps[i-1]) < 500*time.Millisecond {
			t.Fatal("progress too frequent")
		}
	}
	name := path.Join(root, "cancel")
	writeTestFile(t, name, "data")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s.fsConfig.beforeUse = func(string) { cancel() }
	event = fsRunExecute(t, s, ctx, proto.FSItem{Path: name, Kind: "file"})
	if event.State != "canceled" || event.Entries != 0 || event.ElapsedMs < 1 {
		t.Fatalf("cancel %+v", event)
	}
	fsRunExists(t, name, true)
	s.fsConfig.beforeUse = nil
	s.fsConfig.timeout = time.Nanosecond
	event = fsRunExecute(t, s, context.Background(), proto.FSItem{Path: name, Kind: "file"})
	if event.State != "failed" || event.Reason != "timeout" || event.Entries != 0 {
		t.Fatalf("timeout %+v", event)
	}
	fsRunExists(t, name, true)
}

// A protocol connection to the actual dispatcher, exposing its per-serve test
// controls without mutating global clocks or sleeping for progress intervals.
func fsRunPeer(t *testing.T, s *serveState) (*proto.Conn, <-chan proto.FSJob, context.CancelFunc) {
	t.Helper()
	input, send := io.Pipe()
	receive, output := io.Pipe()
	jobs := make(chan proto.FSJob, 32)
	server := proto.NewConn(stdioStream{input, output}, proto.ConnOptions{Handler: s.handle})
	client := proto.NewConn(stdioStream{receive, send}, proto.ConnOptions{OnNotify: func(method string, raw json.RawMessage) {
		if method == proto.NotifyFSJob {
			var event proto.FSJob
			if err := json.Unmarshal(raw, &event); err != nil {
				panic(err)
			}
			jobs <- event
		}
	}})
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); client.Run() }()
	go func() {
		defer wg.Done()
		server.Run()
		s.mu.Lock()
		s.closed = true
		s.mu.Unlock()
		s.stopFSJobs()
		s.workers.Wait()
	}()
	stop := func() { client.Close(); server.Close() }
	t.Cleanup(func() {
		stop()
		done := make(chan struct{})
		go func() { wg.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Error("FSRun workers did not exit")
		}
	})
	return client, jobs, stop
}

func fsRunWait(t *testing.T, jobs <-chan proto.FSJob) proto.FSJob {
	t.Helper()
	select {
	case event := <-jobs:
		return event
	case <-time.After(2 * time.Second):
		t.Fatal("missing fs.job")
		return proto.FSJob{}
	}
}

func TestFSRunProtocolLimitCancelAndFinished(t *testing.T) {
	s, root, _ := fsRunFixture(t)
	started := make(chan string, 4)
	release := make(chan struct{})
	s.fsConfig.beforeUse = func(name string) { started <- name; <-release }
	client, jobs, _ := fsRunPeer(t, s)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	// Git jobs use a separate capacity budget.
	s.gitJobs = make(map[string]*gitJob)
	for i := 0; i < proto.MaxGitJobs; i++ {
		s.gitJobs[fmt.Sprint(i)] = &gitJob{}
	}
	var ids []string
	for i := 0; i < 4; i++ {
		name := path.Join(root, fmt.Sprint(i))
		writeTestFile(t, name, "data")
		var result proto.FSRunResult
		err := client.Call(ctx, proto.MethodFSRun, proto.FSRunParams{Op: "remove", Items: []proto.FSItem{{Path: name, Kind: "file"}}}, &result)
		if err != nil || !proto.ValidFSJobID(result.Job) {
			t.Fatalf("run %+v %v", result, err)
		}
		ids = append(ids, result.Job)
		select {
		case <-started:
		case <-ctx.Done():
			t.Fatal("job did not start")
		}
	}
	requireCode(t, client.Call(ctx, proto.MethodFSRun, proto.FSRunParams{Op: "remove", Items: []proto.FSItem{{Path: path.Join(root, "extra"), Kind: "file"}}}, nil), proto.CodeBusy)
	for _, id := range ids {
		if err := client.Call(ctx, proto.MethodFSCancel, proto.FSCancelParams{Job: id}, &proto.FSCancelResult{}); err != nil {
			t.Fatal(err)
		}
	}
	close(release)
	seen := map[string]bool{}
	for range ids {
		event := fsRunWait(t, jobs)
		if seen[event.Job] || event.State != "canceled" || event.Entries != 0 || event.ElapsedMs < 1 {
			t.Fatalf("event %+v", event)
		}
		seen[event.Job] = true
	}
	for _, id := range append(ids, "fj_999") {
		requireCode(t, client.Call(ctx, proto.MethodFSCancel, proto.FSCancelParams{Job: id}, nil), proto.CodeNotFound)
	}
	var next proto.FSRunResult
	if err := client.Call(ctx, proto.MethodFSRun, proto.FSRunParams{Op: "remove", Items: []proto.FSItem{{Path: path.Join(root, "missing"), Kind: "file"}}}, &next); err != nil {
		t.Fatal(err)
	}
	if seen[next.Job] {
		t.Fatal("reused job id")
	}
	if event := fsRunWait(t, jobs); event.State != "done" || event.Entries != 0 {
		t.Fatalf("missing %+v", event)
	}
	s.workers.Wait()
	select {
	case event := <-jobs:
		t.Fatalf("extra final %+v", event)
	default:
	}
}

func TestFSRunProtocolValidationHomeAndShutdown(t *testing.T) {
	s, root, _ := fsRunFixture(t)
	client, jobs, stop := fsRunPeer(t, s)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	home, err := s.cli.env.homeDir()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{home, path.Dir(home), "/"} {
		requireCode(t, client.Call(ctx, proto.MethodFSRun, proto.FSRunParams{Op: "remove", Items: []proto.FSItem{{Path: name, Kind: "dir"}}}, nil), proto.CodeInvalidParams)
	}
	requireCode(t, client.Call(ctx, proto.MethodFSRun, proto.FSRunParams{Op: "copy"}, nil), proto.CodeInvalidParams)
	requireCode(t, client.Call(ctx, proto.MethodFSCancel, proto.FSCancelParams{Job: "bad"}, nil), proto.CodeInvalidParams)
	s.fsMu.Lock()
	n := s.fsNext
	s.fsMu.Unlock()
	if n != 0 {
		t.Fatal("invalid params registered job")
	}
	// No worker can remain after the connection closes, and no terminal event
	// is delivered for the interrupted job.
	started := make(chan struct{})
	release := make(chan struct{})
	s.fsConfig.beforeUse = func(string) { close(started); <-release }
	name := path.Join(root, "keep")
	writeTestFile(t, name, "data")
	if err := client.Call(ctx, proto.MethodFSRun, proto.FSRunParams{Op: "remove", Items: []proto.FSItem{{Path: name, Kind: "file"}}}, &proto.FSRunResult{}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("job not started")
	}
	stop()
	// The cancellation has propagated when Conn.Close returns.
	s.stopFSJobs()
	close(release)
	s.workers.Wait()
	fsRunExists(t, name, true)
	select {
	case e := <-jobs:
		t.Fatalf("event after disconnect %+v", e)
	default:
	}
}

func TestFSRunRealServeRoundTrip(t *testing.T) {
	env := testMethodEnv(t)
	p := newServePeer(t, env)
	p.hello(t)
	name := path.Join(t.TempDir(), "literal-file")
	writeTestFile(t, name, "data")
	var result proto.FSRunResult
	if err := p.call(proto.MethodFSRun, proto.FSRunParams{Op: "remove", Items: []proto.FSItem{{Path: name, Kind: "file"}}}, &result); err != nil {
		t.Fatal(err)
	}
	select {
	case n := <-p.notifications:
		var e proto.FSJob
		if n.method != proto.NotifyFSJob || json.Unmarshal(n.raw, &e) != nil || e.Job != result.Job || e.State != "done" || e.Entries != 1 {
			t.Fatalf("notification %s %s", n.method, n.raw)
		}
	case <-time.After(time.Second):
		t.Fatal("no fs.job")
	}
	requireCode(t, p.call(proto.MethodFSCancel, proto.FSCancelParams{Job: result.Job}, nil), proto.CodeNotFound)
	fsRunExists(t, name, false)
}

func TestFSRunCancelBeforeNextEntryAndNoIdleProgress(t *testing.T) {
	s, root, _ := fsRunFixture(t)
	first, second := path.Join(root, "first"), path.Join(root, "second")
	writeTestFile(t, first, "data")
	writeTestFile(t, second, "keep")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s.fsConfig.beforeUse = func(name string) {
		if name == second {
			cancel()
		}
	}
	event := fsRunExecute(t, s, ctx, proto.FSItem{Path: first, Kind: "file"}, proto.FSItem{Path: second, Kind: "file"})
	if event.State != "canceled" || event.Entries != 1 {
		t.Fatalf("event %+v", event)
	}
	fsRunExists(t, first, false)
	fsRunExists(t, second, true)
	s.fsConfig.beforeUse = nil
	now := time.Unix(0, 0)
	s.fsConfig.now = func() time.Time { now = now.Add(time.Second); return now }
	event = s.executeFSJob(fsRunTestJob(t, s, context.Background(), proto.FSRunParams{Op: "remove", Items: []proto.FSItem{{Path: second, Kind: "dir"}, {Path: first, Kind: "file"}}}), func(e proto.FSJob) { t.Fatalf("progress without deleted entries %+v", e) })
	if event.State != "failed" || event.Entries != 0 || event.Failed != 1 {
		t.Fatalf("event %+v", event)
	}
}

func TestFSRunProgressIntervalOverrideAndDeviceComparison(t *testing.T) {
	s, root, _ := fsRunFixture(t)
	name := path.Join(root, "file")
	writeTestFile(t, name, "data")
	info, err := os.Stat(name)
	if err != nil {
		t.Fatal(err)
	}
	actual := info.Sys().(*syscall.Stat_t)
	a := fsRunStatInfo{FileInfo: info, stat: syscall.Stat_t{Dev: actual.Dev}}
	b := fsRunStatInfo{FileInfo: info, stat: syscall.Stat_t{Dev: actual.Dev + 1}}
	if !fsSameDevice(info, a) || fsSameDevice(info, b) {
		t.Fatal("incorrect device comparison")
	}
	s.fsConfig.interval = time.Nanosecond
	var progress []proto.FSJob
	event := s.executeFSJob(fsRunTestJob(t, s, context.Background(), proto.FSRunParams{Op: "remove", Items: []proto.FSItem{{Path: name, Kind: "file"}}}), func(e proto.FSJob) { progress = append(progress, e) })
	if event.State != "done" || len(progress) != 1 || progress[0].Entries != 1 {
		t.Fatalf("event %+v progress %+v", event, progress)
	}
}

type fsRunStatInfo struct {
	os.FileInfo
	stat syscall.Stat_t
}

func (f fsRunStatInfo) Sys() any { return &f.stat }

func TestFSRunProtocolFailedAndTimeoutFinal(t *testing.T) {
	for _, timeout := range []bool{false, true} {
		t.Run(fmt.Sprint(timeout), func(t *testing.T) {
			s, root, logs := fsRunFixture(t)
			if timeout {
				s.fsConfig.timeout = time.Nanosecond
			}
			client, jobs, _ := fsRunPeer(t, s)
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			name := path.Join(root, "private-sentinel")
			writeTestFile(t, name, "data")
			var result proto.FSRunResult
			if err := client.Call(ctx, proto.MethodFSRun, proto.FSRunParams{Op: "remove", Items: []proto.FSItem{{Path: name, Kind: "dir"}}}, &result); err != nil {
				t.Fatal(err)
			}
			event := fsRunWait(t, jobs)
			if event.State != "failed" || event.ElapsedMs < 1 || event.Job != result.Job {
				t.Fatalf("event %+v", event)
			}
			if timeout && event.Reason != "timeout" || !timeout && (event.Failed != 1 || event.Failures[0].Reason != "changed") {
				t.Fatalf("event %+v", event)
			}
			requireCode(t, client.Call(ctx, proto.MethodFSCancel, proto.FSCancelParams{Job: result.Job}, nil), proto.CodeNotFound)
			s.workers.Wait()
			select {
			case extra := <-jobs:
				t.Fatalf("extra final %+v", extra)
			default:
			}
			if strings.Contains(logs.String(), name) || !strings.Contains(logs.String(), "fs job op=remove items=1 entries=0 failed=") {
				t.Fatalf("invalid log %s", logs.String())
			}
			fsRunExists(t, name, true)
		})
	}
}

func TestFSRunWriteAndSearchOnlyParent(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root bypasses directory read permissions")
	}
	s, root, _ := fsRunFixture(t)
	parent := path.Join(root, "parent")
	name := path.Join(parent, "file")
	writeTestFile(t, name, "data")
	if err := os.Chmod(parent, 0300); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(parent, 0700)
	event := fsRunExecute(t, s, context.Background(), proto.FSItem{Path: name, Kind: "file"})
	if event.State != "done" || event.Entries != 1 {
		t.Fatalf("event %+v", event)
	}
}

func TestFSRunHomeBoundaryAndUnavailable(t *testing.T) {
	s, root, _ := fsRunFixture(t)
	home, _ := s.cli.env.homeDir()
	// A textual prefix is not an ancestor without a component boundary.
	name := home + "-sibling"
	writeTestFile(t, name, "data")
	defer os.Remove(name)
	client, jobs, _ := fsRunPeer(t, s)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := client.Call(ctx, proto.MethodFSRun, proto.FSRunParams{Op: "remove", Items: []proto.FSItem{{Path: name, Kind: "file"}}}, &proto.FSRunResult{}); err != nil {
		t.Fatal(err)
	}
	if event := fsRunWait(t, jobs); event.State != "done" || event.Entries != 1 {
		t.Fatalf("event %+v", event)
	}
	s.workers.Wait()
	s.cli.env.Getenv = func(key string) string {
		if key == "HOME" {
			return "relative"
		}
		return ""
	}
	requireCode(t, client.Call(ctx, proto.MethodFSRun, proto.FSRunParams{Op: "remove", Items: []proto.FSItem{{Path: path.Join(root, "file"), Kind: "file"}}}, nil), proto.CodeInvalidParams)
}

func TestFSRunParentSymlinkParsing(t *testing.T) {
	s, root, _ := fsRunFixture(t)
	real := path.Join(root, "real")
	link := path.Join(root, "link")
	writeTestFile(t, path.Join(real, "a.txt"), "delete")
	writeTestFile(t, path.Join(real, "sub/child"), "delete")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	client, jobs, _ := fsRunPeer(t, s)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	var result proto.FSRunResult
	err := client.Call(ctx, proto.MethodFSRun, proto.FSRunParams{Op: "remove", Items: []proto.FSItem{
		{Path: path.Join(link, "a.txt"), Kind: "file"},
		{Path: path.Join(link, "sub"), Kind: "dir"},
	}}, &result)
	if err != nil {
		t.Fatal(err)
	}
	event := fsRunWait(t, jobs)
	if event.Job != result.Job || event.State != "done" || event.Entries != 3 || event.Failed != 0 {
		t.Fatalf("event %+v", event)
	}
	fsRunExists(t, real, true)
	fsRunExists(t, link, true)
	fsRunExists(t, path.Join(real, "a.txt"), false)
	fsRunExists(t, path.Join(real, "sub"), false)
}

func TestFSRunParentMissingAndNotDirectory(t *testing.T) {
	s, root, _ := fsRunFixture(t)
	plain, good := path.Join(root, "plain"), path.Join(root, "good")
	writeTestFile(t, plain, "keep")
	writeTestFile(t, good, "delete")
	invalid := path.Join(plain, "a")
	event := fsRunExecute(t, s, context.Background(),
		proto.FSItem{Path: path.Join(root, "missing/a"), Kind: "file"},
		proto.FSItem{Path: invalid, Kind: "file"},
		proto.FSItem{Path: good, Kind: "file"})
	if event.State != "failed" || event.Entries != 1 || event.Failed != 1 || event.Failures[0] != (proto.FSFailure{Path: invalid, Reason: proto.FSFailIO}) {
		t.Fatalf("event %+v", event)
	}
	fsRunExists(t, plain, true)
	fsRunExists(t, good, false)
}

func TestFSRunProtectedHomeAlias(t *testing.T) {
	s, root, _ := fsRunFixture(t)
	home := path.Join(root, "h")
	keep := path.Join(home, "keep")
	writeTestFile(t, keep, "untouched")
	s.cli.env.Getenv = func(key string) string {
		if key == "HOME" {
			return home
		}
		return ""
	}
	alias := path.Join(root, "alias")
	if err := os.Symlink(root, alias); err != nil {
		t.Fatal(err)
	}
	item := path.Join(alias, "h")
	client, jobs, _ := fsRunPeer(t, s)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	var result proto.FSRunResult
	if err := client.Call(ctx, proto.MethodFSRun, proto.FSRunParams{Op: "remove", Items: []proto.FSItem{{Path: item, Kind: "dir"}}}, &result); err != nil {
		t.Fatal(err)
	}
	event := fsRunWait(t, jobs)
	if event.Job != result.Job || event.State != "failed" || event.Entries != 0 || event.Failed != 1 || event.Failures[0] != (proto.FSFailure{Path: item, Reason: proto.FSFailProtected}) {
		t.Fatalf("event %+v", event)
	}
	fsRunExists(t, home, true)
	fsRunExists(t, keep, true)
}

func TestFSRunProtectedDescendantKeepsParents(t *testing.T) {
	s, root, _ := fsRunFixture(t)
	selected := path.Join(root, "selected")
	protected := path.Join(selected, "parent/protected")
	keep := path.Join(protected, "keep")
	other := path.Join(selected, "other")
	writeTestFile(t, keep, "untouched")
	writeTestFile(t, other, "delete")
	info, err := os.Stat(protected)
	if err != nil {
		t.Fatal(err)
	}
	id, ok := fsDirectoryIdentity(info)
	if !ok {
		t.Fatal("directory has no identity")
	}
	s.fsConfig.extraProtected = fsProtected{id: struct{}{}}
	// Protection must win even when a mount check would also reject the entry.
	s.fsConfig.sameDevice = func(_, b os.FileInfo) bool { return !os.SameFile(info, b) }
	event := fsRunExecute(t, s, context.Background(), proto.FSItem{Path: selected, Kind: "dir"})
	if event.State != "failed" || event.Entries != 1 || event.Failed != 1 || event.Failures[0] != (proto.FSFailure{Path: protected, Reason: proto.FSFailProtected}) {
		t.Fatalf("event %+v", event)
	}
	fsRunExists(t, selected, true)
	fsRunExists(t, path.Dir(protected), true)
	fsRunExists(t, keep, true)
	fsRunExists(t, other, false)
}

func TestFSRunProtectedHomeAndAncestorIdentities(t *testing.T) {
	s, _, _ := fsRunFixture(t)
	home, err := s.cli.env.homeDir()
	if err != nil {
		t.Fatal(err)
	}
	// Resolve home through a final symlink and verify its real ancestors.
	alias := path.Join(t.TempDir(), "home-link")
	if err := os.Symlink(home, alias); err != nil {
		t.Fatal(err)
	}
	protected, err := fsCollectProtected(context.Background(), alias)
	if err != nil {
		t.Fatal(err)
	}
	want := 0
	for name := home; ; name = path.Dir(name) {
		info, err := os.Stat(name)
		if err != nil {
			t.Fatal(err)
		}
		id, ok := fsDirectoryIdentity(info)
		if !ok {
			t.Fatal("missing identity")
		}
		if _, exists := protected[id]; !exists {
			t.Fatalf("ancestor %q was not protected", name)
		}
		want++
		if name == "/" {
			break
		}
	}
	if len(protected) != want {
		t.Fatalf("protected %d ancestors, want %d", len(protected), want)
	}
	// A child inside home remains deletable.
	child := path.Join(home, "child")
	writeTestFile(t, path.Join(child, "file"), "delete")
	event := fsRunExecute(t, s, context.Background(), proto.FSItem{Path: child, Kind: "dir"})
	if event.State != "done" || event.Entries != 2 {
		t.Fatalf("event %+v", event)
	}
	fsRunExists(t, home, true)
	fsRunExists(t, child, false)
}

func TestFSRunUnavailableHomeDoesNotCreateJob(t *testing.T) {
	for _, kind := range []string{"missing", "file", "loop"} {
		t.Run(kind, func(t *testing.T) {
			s, root, _ := fsRunFixture(t)
			home := path.Join(root, "unavailable")
			switch kind {
			case "file":
				writeTestFile(t, home, "not a directory")
			case "loop":
				if err := os.Symlink(home, home); err != nil {
					t.Fatal(err)
				}
			}
			s.cli.env.Getenv = func(key string) string {
				if key == "HOME" {
					return home
				}
				return ""
			}
			target := path.Join(root, "keep")
			writeTestFile(t, target, "untouched")
			client, jobs, _ := fsRunPeer(t, s)
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			err := client.Call(ctx, proto.MethodFSRun, proto.FSRunParams{Op: "remove", Items: []proto.FSItem{{Path: target, Kind: "file"}}}, &proto.FSRunResult{})
			pe := requireCode(t, err, proto.CodeInvalidParams)
			if pe.Message != "home directory is unavailable" {
				t.Fatalf("error %v", pe)
			}
			s.workers.Wait()
			s.fsMu.Lock()
			next, count := s.fsNext, len(s.fsJobs)
			s.fsMu.Unlock()
			if next != 0 || count != 0 {
				t.Fatalf("registered job: next=%d count=%d", next, count)
			}
			select {
			case event := <-jobs:
				t.Fatalf("unexpected event %+v", event)
			default:
			}
			fsRunExists(t, target, true)
		})
	}
}

func TestFSRunProtectedAncestorDepthLimit(t *testing.T) {
	protected, err := fsCollectProtected(context.Background(), "/")
	if err != nil || len(protected) != 1 {
		t.Fatalf("root protection: %v, %v", protected, err)
	}
	s, root, _ := fsRunFixture(t)
	home := path.Join(root, strings.Repeat("d/", fsMaxProtectedDepth))
	if err := os.MkdirAll(home, 0700); err != nil {
		t.Fatal(err)
	}
	s.cli.env.Getenv = func(key string) string {
		if key == "HOME" {
			return home
		}
		return ""
	}
	target := path.Join(root, "keep")
	writeTestFile(t, target, "untouched")
	client, jobs, _ := fsRunPeer(t, s)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	requireCode(t, client.Call(ctx, proto.MethodFSRun, proto.FSRunParams{Op: "remove", Items: []proto.FSItem{{Path: target, Kind: "file"}}}, nil), proto.CodeInvalidParams)
	s.workers.Wait()
	s.fsMu.Lock()
	next, count := s.fsNext, len(s.fsJobs)
	s.fsMu.Unlock()
	if next != 0 || count != 0 {
		t.Fatalf("registered job: next=%d count=%d", next, count)
	}
	select {
	case event := <-jobs:
		t.Fatalf("unexpected event %+v", event)
	default:
	}
	fsRunExists(t, target, true)
}
