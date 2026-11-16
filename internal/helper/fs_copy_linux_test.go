//go:build linux

package helper

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"

	"phroura/internal/proto"
)

func fsCopyExecute(t *testing.T, s *serveState, ctx context.Context, to string, suffix bool, notify func(proto.FSJob), items ...proto.FSItem) proto.FSJob {
	t.Helper()
	p := proto.FSRunParams{Op: proto.FSRunCopy, To: to, Suffix: suffix, Items: items}
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	dir, err := fsOpenDirectory(to)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	j := &fsJob{id: "fj_1", p: p, ctx: ctx, to: dir}
	event := s.executeFSJob(j, notify)
	s.logFSJob(j, event)
	return event
}

func fsCopyNoTemps(t *testing.T, to string) {
	t.Helper()
	names, err := os.ReadDir(to)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		if strings.HasPrefix(name.Name(), ".phroura-copy-") {
			t.Fatalf("temporary copy remains: %s", name.Name())
		}
	}
}

func fsCopyCheckFile(t *testing.T, name, want string) {
	t.Helper()
	got, err := os.ReadFile(name)
	if err != nil || string(got) != want {
		t.Fatalf("read %s: %q %v; want %q", name, got, err, want)
	}
}

func TestFSCopyTreeLinksMetadataAndProgress(t *testing.T) {
	s, root, logs := fsRunFixture(t)
	to := t.TempDir()
	tree := path.Join(root, "tree")
	file := path.Join(tree, "sub/file")
	writeTestFile(t, file, "copied data")
	if err := os.Link(file, path.Join(tree, "hard")); err != nil {
		t.Fatal(err)
	}
	for name, target := range map[string]string{"dangling": "missing", "dirlink": "sub", "absolute": to} {
		if err := os.Symlink(target, path.Join(tree, name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := syscall.Mkfifo(path.Join(tree, "fifo"), 0600); err != nil {
		t.Fatal(err)
	}
	stamp := time.Unix(1700000000, 123456789)
	for name, mode := range map[string]os.FileMode{file: 0751, tree: 0750, path.Join(tree, "sub"): 0711} {
		if err := os.Chmod(name, mode|os.ModeSetuid|os.ModeSetgid|os.ModeSticky); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(name, stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	linkParent, err := fsOpenDirectory(tree)
	if err != nil {
		t.Fatal(err)
	}
	originalLink, err := linkParent.Lstat("dangling")
	if err != nil {
		t.Fatal(err)
	}
	if err := fsCopyTimes(linkParent.Fd(), "dangling", originalLink, 0x100); err != nil {
		t.Fatal(err)
	}
	linkParent.Close()
	now := time.Unix(0, 0)
	s.fsConfig.now = func() time.Time { now = now.Add(500 * time.Millisecond); return now }
	var progress []proto.FSJob
	event := fsCopyExecute(t, s, context.Background(), to, false, func(e proto.FSJob) { progress = append(progress, e) }, proto.FSItem{Path: tree, Kind: "dir"})
	if event.State != "done" || event.Entries != 7 || event.Bytes != 22 || event.Skipped != 1 || event.Failed != 0 || !reflect.DeepEqual(event.Made, []string{path.Join(to, "tree")}) {
		t.Fatalf("event %+v", event)
	}
	fsCopyCheckFile(t, path.Join(to, "tree/sub/file"), "copied data")
	for _, rel := range []string{"sub/file", "sub", ""} {
		a, err := os.Stat(path.Join(tree, rel))
		if err != nil {
			t.Fatal(err)
		}
		b, err := os.Stat(path.Join(to, "tree", rel))
		if err != nil {
			t.Fatal(err)
		}
		if a.Mode().Perm() != b.Mode().Perm() || !a.ModTime().Equal(b.ModTime()) || b.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 {
			t.Fatalf("metadata %s: source=%v %v target=%v %v", rel, a.Mode(), a.ModTime(), b.Mode(), b.ModTime())
		}
	}
	a, _ := os.Stat(path.Join(to, "tree/sub/file"))
	b, _ := os.Stat(path.Join(to, "tree/hard"))
	if os.SameFile(a, b) {
		t.Fatal("hard links were preserved")
	}
	for name, target := range map[string]string{"dangling": "missing", "dirlink": "sub", "absolute": to} {
		got, err := os.Readlink(path.Join(to, "tree", name))
		if err != nil || got != target {
			t.Fatalf("link %s: %q %v", name, got, err)
		}
		a, _ := os.Lstat(path.Join(tree, name))
		b, _ := os.Lstat(path.Join(to, "tree", name))
		if !a.ModTime().Equal(b.ModTime()) {
			t.Fatalf("link mtime %s", name)
		}
	}
	fsRunExists(t, path.Join(to, "tree/fifo"), false)
	var lastEntries, lastBytes int64
	for _, e := range progress {
		if e.State != "running" || len(e.Made) != 0 || e.ElapsedMs != 0 || e.Entries == lastEntries && e.Bytes == lastBytes || e.Entries < lastEntries || e.Bytes < lastBytes {
			t.Fatalf("bad progress %+v", e)
		}
		lastEntries, lastBytes = e.Entries, e.Bytes
	}
	if len(progress) == 0 {
		t.Fatal("no progress")
	}
	if strings.Contains(logs.String(), root) || strings.Contains(logs.String(), to) || !strings.Contains(logs.String(), "bytes=22 skipped=1") {
		t.Fatalf("log %s", logs.String())
	}
	fsCopyNoTemps(t, to)
}

func TestFSCopyExistsSuffixAndItemOrder(t *testing.T) {
	s, root, _ := fsRunFixture(t)
	for _, name := range []string{"notes.md", ".env", "archive.tar.gz", "plain", "trailing."} {
		writeTestFile(t, path.Join(root, name), "data")
	}
	if err := os.Mkdir(path.Join(root, "v1.2"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("missing", path.Join(root, "link.txt")); err != nil {
		t.Fatal(err)
	}
	var items []proto.FSItem
	for _, name := range []string{"notes.md", ".env", "archive.tar.gz", "plain", "trailing.", "v1.2", "link.txt"} {
		info, _ := os.Lstat(path.Join(root, name))
		items = append(items, proto.FSItem{Path: path.Join(root, name), Kind: fsKind(info)})
	}
	// An existing file, directory, and dangling link are all occupied names.
	e := fsCopyExecute(t, s, context.Background(), root, false, nil, items...)
	if e.State != "failed" || e.Failed != len(items) || e.Bytes != 0 || len(e.Made) != 0 {
		t.Fatalf("exists %+v", e)
	}
	for i, f := range e.Failures {
		if f.Reason != "exists" || f.Path != items[i].Path {
			t.Fatalf("failure %+v", f)
		}
	}
	writeTestFile(t, path.Join(root, "notes-1.md"), "keep")
	e = fsCopyExecute(t, s, context.Background(), root, true, nil, items...)
	want := []string{"notes-2.md", ".env-1", "archive.tar-1.gz", "plain-1", "trailing-1.", "v1.2-1", "link.txt-1"}
	if e.State != "done" || len(e.Made) != len(want) {
		t.Fatalf("suffix %+v", e)
	}
	for i, name := range want {
		if e.Made[i] != path.Join(root, name) {
			t.Fatalf("made %v", e.Made)
		}
		fsRunExists(t, path.Join(root, name), true)
	}
	fsCopyCheckFile(t, path.Join(root, "notes-1.md"), "keep")
	fsCopyNoTemps(t, root)
}

func TestFSCopySuffixExhaustedAndRenameRace(t *testing.T) {
	s, root, _ := fsRunFixture(t)
	name := path.Join(root, "a.txt")
	writeTestFile(t, name, "source")
	for n := 1; n <= 1000; n++ {
		writeTestFile(t, path.Join(root, fmt.Sprintf("a-%d.txt", n)), "keep")
	}
	e := fsCopyExecute(t, s, context.Background(), root, true, nil, proto.FSItem{Path: name, Kind: "file"})
	if e.Failed != 1 || e.Failures[0].Reason != "exists" || e.Bytes != 0 {
		t.Fatalf("exhausted %+v", e)
	}
	to := t.TempDir()
	calls := 0
	s.fsConfig.renameNoReplace = func(dir *fsDir, old, new string) error {
		calls++
		if calls == 1 {
			writeTestFile(t, path.Join(to, new), "competitor")
		}
		return fsRenameNoReplace(dir, old, new)
	}
	e = fsCopyExecute(t, s, context.Background(), to, true, nil, proto.FSItem{Path: name, Kind: "file"})
	if e.State != "done" || calls != 2 || !reflect.DeepEqual(e.Made, []string{path.Join(to, "a-1.txt")}) {
		t.Fatalf("race %+v calls=%d", e, calls)
	}
	fsCopyCheckFile(t, path.Join(to, "a.txt"), "competitor")
	fsCopyCheckFile(t, path.Join(to, "a-1.txt"), "source")
	fsCopyNoTemps(t, to)
}

func TestFSCopyInsideAndChanged(t *testing.T) {
	for _, alias := range []bool{false, true} {
		for _, same := range []bool{false, true} {
			t.Run(fmt.Sprintf("alias=%v/same=%v", alias, same), func(t *testing.T) {
				s, root, _ := fsRunFixture(t)
				source := path.Join(root, "tree")
				to := source
				if !same {
					to = path.Join(source, "child")
				}
				if err := os.MkdirAll(to, 0700); err != nil {
					t.Fatal(err)
				}
				if alias {
					link := path.Join(root, "alias")
					if err := os.Symlink(to, link); err != nil {
						t.Fatal(err)
					}
					to = link
				}
				e := fsCopyExecute(t, s, context.Background(), to, false, nil, proto.FSItem{Path: source, Kind: "dir"})
				if e.State != "failed" || e.Failed != 1 || e.Failures[0] != (proto.FSFailure{Path: source, Reason: "inside"}) {
					t.Fatalf("inside %+v", e)
				}
				fsCopyNoTemps(t, to)
			})
		}
	}
	s, root, _ := fsRunFixture(t)
	to := t.TempDir()
	file := path.Join(root, "file")
	writeTestFile(t, file, "data")
	e := fsCopyExecute(t, s, context.Background(), to, false, nil, proto.FSItem{Path: file, Kind: "dir"})
	if e.Failed != 1 || e.Failures[0].Reason != "changed" {
		t.Fatalf("changed %+v", e)
	}
}

func TestFSCopySourceReplacementAndMountRollback(t *testing.T) {
	for _, kind := range []string{"file-to-fifo", "file-to-link", "dir-to-link", "file-to-file", "mount"} {
		t.Run(kind, func(t *testing.T) {
			s, root, _ := fsRunFixture(t)
			to := t.TempDir()
			source := path.Join(root, "tree")
			victim := path.Join(source, "child")
			writeTestFile(t, path.Join(source, "first"), "partial")
			if strings.HasPrefix(kind, "dir") || kind == "mount" {
				writeTestFile(t, path.Join(victim, "keep"), "data")
			} else {
				writeTestFile(t, victim, "data")
			}
			if kind == "mount" {
				s.fsConfig.sameDevice = func(_, b os.FileInfo) bool { return b.Name() != "child" }
			} else {
				s.fsConfig.beforeUse = func(absolute string) {
					if absolute != victim {
						return
					}
					if err := os.Rename(victim, victim+"-old"); err != nil {
						t.Fatal(err)
					}
					switch kind {
					case "file-to-fifo":
						if err := syscall.Mkfifo(victim, 0600); err != nil {
							t.Fatal(err)
						}
					case "file-to-file":
						writeTestFile(t, victim, "replacement")
					default:
						if err := os.Symlink(victim+"-old", victim); err != nil {
							t.Fatal(err)
						}
					}
				}
			}
			e := fsCopyExecute(t, s, context.Background(), to, false, nil, proto.FSItem{Path: source, Kind: "dir"})
			want := "changed"
			if kind == "mount" {
				want = "mount"
			}
			if e.Failed != 1 || e.Failures[0] != (proto.FSFailure{Path: victim, Reason: want}) {
				t.Fatalf("rollback %+v", e)
			}
			fsRunExists(t, path.Join(to, "tree"), false)
			fsCopyNoTemps(t, to)
		})
	}
}

func TestFSCopyUnreadableRollsBackWholeItem(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root bypasses file read permissions")
	}
	s, root, _ := fsRunFixture(t)
	to := t.TempDir()
	source := path.Join(root, "tree")
	bad := path.Join(source, "private")
	writeTestFile(t, path.Join(source, "good"), "partial")
	writeTestFile(t, bad, "secret")
	if err := os.Chmod(bad, 0000); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(bad, 0600)
	e := fsCopyExecute(t, s, context.Background(), to, false, nil, proto.FSItem{Path: source, Kind: "dir"})
	if e.Failed != 1 || e.Failures[0] != (proto.FSFailure{Path: bad, Reason: "permission"}) {
		t.Fatalf("unreadable %+v", e)
	}
	fsRunExists(t, path.Join(to, "tree"), false)
	fsCopyNoTemps(t, to)
}

func TestFSCopyCancellationTimeoutAndPartialProgress(t *testing.T) {
	for _, timeout := range []bool{false, true} {
		t.Run(fmt.Sprint(timeout), func(t *testing.T) {
			s, root, _ := fsRunFixture(t)
			to := t.TempDir()
			good := path.Join(root, "good")
			large := path.Join(root, "large")
			writeTestFile(t, good, "done")
			writeTestFile(t, large, strings.Repeat("a", 512*1024))
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			blocks := 0
			if timeout {
				s.fsConfig.timeout = 20 * time.Millisecond
			}
			s.fsConfig.copyBlock = func() {
				blocks++
				if blocks == 2 {
					if timeout {
						<-time.After(30 * time.Millisecond)
					} else {
						cancel()
					}
				}
			}
			e := fsCopyExecute(t, s, ctx, to, false, nil, proto.FSItem{Path: good, Kind: "file"}, proto.FSItem{Path: large, Kind: "file"})
			if e.Bytes != 4+128*1024 || e.Entries != 1 || !reflect.DeepEqual(e.Made, []string{path.Join(to, "good")}) {
				t.Fatalf("progress %+v", e)
			}
			if timeout {
				if e.State != "failed" || e.Reason != "timeout" {
					t.Fatalf("timeout %+v", e)
				}
			} else if e.State != "canceled" {
				t.Fatalf("cancel %+v", e)
			}
			fsRunExists(t, path.Join(to, "large"), false)
			fsCopyCheckFile(t, path.Join(to, "good"), "done")
			fsCopyNoTemps(t, to)
		})
	}
}

func TestFSCopyMultiItemFailuresMadeBoundAndSpecial(t *testing.T) {
	s, root, _ := fsRunFixture(t)
	to := t.TempDir()
	fifo := path.Join(root, "fifo")
	if err := syscall.Mkfifo(fifo, 0600); err != nil {
		t.Fatal(err)
	}
	items := []proto.FSItem{{Path: fifo, Kind: "file"}}
	for i := 0; i < 25; i++ {
		name := path.Join(root, fmt.Sprintf("file-%d", i))
		writeTestFile(t, name, "x")
		items = append(items, proto.FSItem{Path: name, Kind: "dir"}, proto.FSItem{Path: name, Kind: "file"})
	}
	e := fsCopyExecute(t, s, context.Background(), to, false, nil, items...)
	if e.State != "failed" || e.Failed != 26 || len(e.Failures) != 20 || e.Failures[0].Reason != "special" || e.Entries != 25 || e.Bytes != 25 || len(e.Made) != 20 {
		t.Fatalf("multi %+v", e)
	}
	for i, made := range e.Made {
		if made != path.Join(to, fmt.Sprintf("file-%d", i)) {
			t.Fatalf("made %v", e.Made)
		}
	}
	fsCopyNoTemps(t, to)
}

func TestFSCopyRenameFallbackAndSpaceReasons(t *testing.T) {
	for _, unsupported := range []error{syscall.EINVAL, syscall.ENOSYS} {
		t.Run(unsupported.Error(), func(t *testing.T) {
			s, root, _ := fsRunFixture(t)
			to := t.TempDir()
			name := path.Join(root, "a")
			writeTestFile(t, name, "data")
			s.fsConfig.renameNoReplace = func(dir *fsDir, old, new string) error { return fsRenameFallback(dir, old, new, unsupported) }
			e := fsCopyExecute(t, s, context.Background(), to, false, nil, proto.FSItem{Path: name, Kind: "file"})
			if e.State != "done" {
				t.Fatalf("fallback %+v", e)
			}
			dir, err := fsOpenDirectory(to)
			if err != nil {
				t.Fatal(err)
			}
			defer dir.Close()
			writeTestFile(t, path.Join(to, "temp"), "keep")
			for _, occupied := range []string{"a", "dangling"} {
				if occupied == "dangling" {
					if err := os.Symlink("missing", path.Join(to, occupied)); err != nil {
						t.Fatal(err)
					}
				}
				if err := fsRenameFallback(dir, "temp", occupied, unsupported); !errors.Is(err, syscall.EEXIST) {
					t.Fatalf("fallback overwrite %v", err)
				}
			}
			fsCopyCheckFile(t, path.Join(to, "a"), "data")
			fsCopyCheckFile(t, path.Join(to, "temp"), "keep")
		})
	}
	for _, errno := range []error{syscall.ENOSPC, syscall.EDQUOT} {
		s, root, _ := fsRunFixture(t)
		to := t.TempDir()
		name := path.Join(root, "a")
		writeTestFile(t, name, "data")
		s.fsConfig.renameNoReplace = func(*fsDir, string, string) error { return errno }
		e := fsCopyExecute(t, s, context.Background(), to, false, nil, proto.FSItem{Path: name, Kind: "file"})
		if e.Failed != 1 || e.Failures[0].Reason != "space" {
			t.Fatalf("space %+v", e)
		}
		fsRunExists(t, path.Join(to, "a"), false)
		fsCopyNoTemps(t, to)
	}
}

func TestFSCopyCleanupRestrictedDirectoryAndStaleTemp(t *testing.T) {
	to := t.TempDir()
	temp := path.Join(to, ".phroura-copy-fj_1-1")
	writeTestFile(t, path.Join(temp, "restricted/file"), "data")
	if err := os.Chmod(path.Join(temp, "restricted"), 0000); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(temp, 0000); err != nil {
		t.Fatal(err)
	}
	dir, err := fsOpenDirectory(to)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	made, err := dir.Lstat(path.Base(temp))
	if err != nil {
		t.Fatal(err)
	}
	if err := fsCopyCleanup(dir, path.Base(temp), made); err != nil {
		t.Fatal(err)
	}
	fsCopyNoTemps(t, to)
	// Do not clean a temporary name left behind by another serve.
	writeTestFile(t, temp, "stale")
	s, root, _ := fsRunFixture(t)
	name := path.Join(root, "source")
	writeTestFile(t, name, "new")
	e := fsCopyExecute(t, s, context.Background(), to, false, nil, proto.FSItem{Path: name, Kind: "file"})
	if e.State != "failed" {
		t.Fatalf("stale %+v", e)
	}
	fsCopyCheckFile(t, temp, "stale")
}

func TestFSCopyProtocolValidationAndHomeAllowed(t *testing.T) {
	s, root, _ := fsRunFixture(t)
	client, jobs, _ := fsRunPeer(t, s)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	source := path.Join(root, "source")
	writeTestFile(t, source, "data")
	p := proto.FSRunParams{Op: "copy", To: path.Join(root, "missing"), Items: []proto.FSItem{{Path: source, Kind: "file"}}}
	requireCode(t, client.Call(ctx, proto.MethodFSRun, p, nil), proto.CodeNotFound)
	p.To = source
	requireCode(t, client.Call(ctx, proto.MethodFSRun, p, nil), proto.CodeNotFound)
	p.Op, p.To = "remove", root
	requireCode(t, client.Call(ctx, proto.MethodFSRun, p, nil), proto.CodeInvalidParams)
	s.fsMu.Lock()
	next := s.fsNext
	s.fsMu.Unlock()
	if next != 0 {
		t.Fatal("invalid request registered job")
	}
	home, err := s.cli.env.homeDir()
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, path.Join(home, "home-file"), "home")
	p.Op, p.To, p.Items = "copy", root, []proto.FSItem{{Path: home, Kind: "dir"}}
	var result proto.FSRunResult
	if err := client.Call(ctx, proto.MethodFSRun, p, &result); err != nil {
		t.Fatal(err)
	}
	e := fsRunWait(t, jobs)
	if e.State != "done" || e.Bytes != 4 || len(e.Made) != 1 || e.Made[0] != path.Join(root, path.Base(home)) {
		t.Fatalf("home copy %+v", e)
	}
	fsCopyCheckFile(t, path.Join(e.Made[0], "home-file"), "home")
	// Its ancestor is also legal; inside, rather than home protection, rejects it.
	p.Items = []proto.FSItem{{Path: path.Dir(home), Kind: "dir"}}
	if err := client.Call(ctx, proto.MethodFSRun, p, &result); err != nil {
		t.Fatal(err)
	}
	e = fsRunWait(t, jobs)
	if e.Failed != 1 || e.Failures[0].Reason != "inside" {
		t.Fatalf("ancestor %+v", e)
	}
}

func TestFSCopyProtocolCancelAndShutdownCleanup(t *testing.T) {
	for _, shutdown := range []bool{false, true} {
		t.Run(fmt.Sprint(shutdown), func(t *testing.T) {
			s, root, _ := fsRunFixture(t)
			to := t.TempDir()
			name := path.Join(root, "large")
			writeTestFile(t, name, strings.Repeat("a", 512*1024))
			reached := make(chan struct{})
			release := make(chan struct{})
			var once bool
			s.fsConfig.copyBlock = func() {
				if !once {
					once = true
					close(reached)
					<-release
				}
			}
			client, jobs, stop := fsRunPeer(t, s)
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			var result proto.FSRunResult
			if err := client.Call(ctx, proto.MethodFSRun, proto.FSRunParams{Op: "copy", To: to, Items: []proto.FSItem{{Path: name, Kind: "file"}}}, &result); err != nil {
				t.Fatal(err)
			}
			select {
			case <-reached:
			case <-ctx.Done():
				t.Fatal("copy did not start")
			}
			if shutdown {
				stop()
			} else if err := client.Call(ctx, proto.MethodFSCancel, proto.FSCancelParams{Job: result.Job}, nil); err != nil {
				t.Fatal(err)
			}
			close(release)
			if shutdown {
				s.stopFSJobs()
				s.workers.Wait()
				select {
				case e := <-jobs:
					t.Fatalf("notification on shutdown %+v", e)
				default:
				}
			} else {
				e := fsRunWait(t, jobs)
				if e.State != "canceled" || e.Bytes != 128*1024 || len(e.Made) != 0 {
					t.Fatalf("cancel %+v", e)
				}
				requireCode(t, client.Call(ctx, proto.MethodFSCancel, proto.FSCancelParams{Job: result.Job}, nil), proto.CodeNotFound)
			}
			fsRunExists(t, path.Join(to, "large"), false)
			fsCopyNoTemps(t, to)
		})
	}
}

func TestFSCopySharesRemovalJobLimit(t *testing.T) {
	s, root, _ := fsRunFixture(t)
	to := t.TempDir()
	name := path.Join(root, "source")
	writeTestFile(t, name, "data")
	client, jobs, _ := fsRunPeer(t, s)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	reached := make(chan struct{}, 4)
	release := make(chan struct{})
	s.fsConfig.beforeUse = func(string) { reached <- struct{}{}; <-release }
	var ids []string
	for i := 0; i < 4; i++ {
		op := "remove"
		dest := ""
		if i%2 == 0 {
			op = "copy"
			dest = to
		}
		var r proto.FSRunResult
		if err := client.Call(ctx, proto.MethodFSRun, proto.FSRunParams{Op: op, To: dest, Items: []proto.FSItem{{Path: name, Kind: "file"}}}, &r); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, r.Job)
	}
	for range 4 {
		select {
		case <-reached:
		case <-ctx.Done():
			t.Fatal("jobs did not start")
		}
	}
	requireCode(t, client.Call(ctx, proto.MethodFSRun, proto.FSRunParams{Op: "copy", To: to, Items: []proto.FSItem{{Path: name, Kind: "file"}}}, nil), proto.CodeBusy)
	for _, id := range ids {
		if err := client.Call(ctx, proto.MethodFSCancel, proto.FSCancelParams{Job: id}, nil); err != nil {
			t.Fatal(err)
		}
	}
	close(release)
	for range 4 {
		if e := fsRunWait(t, jobs); e.State != "canceled" {
			t.Fatalf("event %+v", e)
		}
	}
	fsCopyNoTemps(t, to)
}

func TestFSCopyDestinationPinnedAndReadOnlyTempRollback(t *testing.T) {
	s, root, _ := fsRunFixture(t)
	to := t.TempDir()
	renamed := to + "-moved"
	defer os.RemoveAll(renamed)
	source := path.Join(root, "source")
	writeTestFile(t, source, "data")
	changed := false
	s.fsConfig.beforeUse = func(string) {
		if !changed {
			changed = true
			if err := os.Rename(to, renamed); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(to, 0700); err != nil {
				t.Fatal(err)
			}
		}
	}
	e := fsCopyExecute(t, s, context.Background(), to, false, nil, proto.FSItem{Path: source, Kind: "file"})
	if e.State != "done" {
		t.Fatalf("pinned %+v", e)
	}
	fsCopyCheckFile(t, path.Join(renamed, "source"), "data")
	fsRunExists(t, path.Join(to, "source"), false)
	// Publication failure must clean directories whose final mode forbids writes.
	s.fsConfig.beforeUse = nil
	tree := path.Join(root, "tree")
	writeTestFile(t, path.Join(tree, "sub/file"), "content")
	if err := os.Chmod(path.Join(tree, "sub"), 0500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(path.Join(tree, "sub"), 0700)
	if err := os.Chmod(tree, 0500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(tree, 0700)
	s.fsConfig.renameNoReplace = func(*fsDir, string, string) error { return syscall.EEXIST }
	e = fsCopyExecute(t, s, context.Background(), to, false, nil, proto.FSItem{Path: tree, Kind: "dir"})
	if e.Failed != 1 || e.Failures[0].Reason != "exists" {
		t.Fatalf("publish %+v", e)
	}
	fsCopyNoTemps(t, to)
}

func TestFSCopyShutdownWaitBound(t *testing.T) {
	s, root, _ := fsRunFixture(t)
	to := t.TempDir()
	source := path.Join(root, "large")
	writeTestFile(t, source, strings.Repeat("a", 256*1024))
	started, release := make(chan struct{}), make(chan struct{})
	s.fsConfig.copyBlock = func() { close(started); <-release }
	client, _, _ := fsRunPeer(t, s)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var r proto.FSRunResult
	if err := client.Call(ctx, proto.MethodFSRun, proto.FSRunParams{Op: "copy", To: to, Items: []proto.FSItem{{Path: source, Kind: "file"}}}, &r); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("copy did not start")
	}
	s.fsMu.Lock()
	j := s.fsJobs[r.Job]
	s.fsMu.Unlock()
	// A stalled filesystem call cannot be interrupted by context cancellation.
	// Simulate it after the first block, leaving a temporary file to clean later.
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
	start := time.Now()
	s.stopFSJobs()
	s.workers.Wait()
	elapsed := time.Since(start)
	close(release)
	select {
	case <-j.done:
	case <-time.After(time.Second):
		t.Fatal("copy did not finish cleanup")
	}
	if elapsed < 4800*time.Millisecond || elapsed > 6500*time.Millisecond {
		t.Fatalf("shutdown wait %v", elapsed)
	}
	fsCopyNoTemps(t, to)
}

func TestFSCopyTimestampOutsideUnixNanoRange(t *testing.T) {
	s, root, _ := fsRunFixture(t)
	to := t.TempDir()
	source := path.Join(root, "future")
	writeTestFile(t, source, "data")
	stamp := time.Unix(11000000000, 987654321)
	if err := os.Chtimes(source, stamp, stamp); err != nil {
		t.Skipf("filesystem rejects future timestamp: %v", err)
	}
	before, err := os.Stat(source)
	if err != nil {
		t.Fatal(err)
	}
	if !before.ModTime().Equal(stamp) {
		t.Skip("filesystem clamps future timestamps")
	}
	e := fsCopyExecute(t, s, context.Background(), to, false, nil, proto.FSItem{Path: source, Kind: "file"})
	if e.State != "done" {
		t.Fatalf("future %+v", e)
	}
	after, err := os.Stat(path.Join(to, "future"))
	if err != nil {
		t.Fatal(err)
	}
	if !before.ModTime().Equal(after.ModTime()) {
		t.Fatalf("mtime %v != %v", before.ModTime(), after.ModTime())
	}
}
