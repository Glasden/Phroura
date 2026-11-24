package helper

import (
	"encoding/json"
	"os"
	"path"
	"reflect"
	"syscall"
	"testing"
	"time"

	"phroura/internal/proto"
)

func waitMethodNotification(t *testing.T, p *servePeer, method string, result any) {
	t.Helper()
	timer := time.NewTimer(6 * time.Second)
	defer timer.Stop()
	for {
		select {
		case n := <-p.notifications:
			if n.method == method {
				if err := json.Unmarshal(n.raw, result); err != nil {
					t.Fatal(err)
				}
				return
			}
		case <-timer.C:
			t.Fatalf("no %s notification", method)
		}
	}
}
func TestFSWatchLifecycle(t *testing.T) {
	e := testMethodEnv(t)
	root := t.TempDir()
	os.Mkdir(path.Join(root, "sub"), 0700)
	os.Mkdir(path.Join(root, "ignored"), 0700)
	p := newServePeer(t, e)
	p.hello(t)
	var watch proto.FSWatchResult
	if err := p.call(proto.MethodFSWatch, proto.FSWatchParams{Path: root, DebounceMs: 50, Ignore: []string{"ignored"}}, &watch); err != nil || watch.Mode != "inotify" || watch.WatchID != "w_1" {
		t.Fatalf("watch=%+v %v", watch, err)
	}
	writeTestFile(t, path.Join(root, "sub/file"), "one")
	writeTestFile(t, path.Join(root, "sub/file"), "two")
	writeTestFile(t, path.Join(root, "ignored/file"), "skip")
	var event proto.FSChangedParams
	waitMethodNotification(t, p, proto.NotifyFSChanged, &event)
	if event.WatchID != watch.WatchID || !reflect.DeepEqual(event.Paths, []string{"sub/file"}) || event.Overflow {
		t.Fatalf("event=%+v", event)
	}
	os.Mkdir(path.Join(root, "new"), 0700)
	waitMethodNotification(t, p, proto.NotifyFSChanged, &event)
	writeTestFile(t, path.Join(root, "new/file"), "new")
	waitMethodNotification(t, p, proto.NotifyFSChanged, &event)
	if len(event.Paths) != 1 || event.Paths[0] != "new/file" {
		t.Fatalf("recursive=%+v", event)
	}
	if err := p.call(proto.MethodFSUnwatch, proto.FSUnwatchParams{WatchID: watch.WatchID}, nil); err != nil {
		t.Fatal(err)
	}
	requireCode(t, p.call(proto.MethodFSUnwatch, proto.FSUnwatchParams{WatchID: watch.WatchID}, nil), proto.CodeNotFound)
	// Repeating a path creates an independent watch.
	var replacement proto.FSWatchResult
	if err := p.call(proto.MethodFSWatch, proto.FSWatchParams{Path: root}, &replacement); err != nil {
		t.Fatal(err)
	}
	if err := p.call(proto.MethodFSWatch, proto.FSWatchParams{Path: root}, nil); err != nil {
		t.Fatal(err)
	}
	if err := p.call(proto.MethodFSUnwatch, proto.FSUnwatchParams{WatchID: replacement.WatchID}, nil); err != nil {
		t.Fatal(err)
	}
	// Leave a second watch active: peer cleanup must release it on EOF.
	if err := p.call(proto.MethodFSWatch, proto.FSWatchParams{Path: root}, nil); err != nil {
		t.Fatal(err)
	}
}
func TestFSWatchOverflow(t *testing.T) {
	e := testMethodEnv(t)
	root := t.TempDir()
	p := newServePeer(t, e)
	p.hello(t)
	if err := p.call(proto.MethodFSWatch, proto.FSWatchParams{Path: root, DebounceMs: 300}, nil); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 1100; i++ {
		writeTestFile(t, path.Join(root, stringName(i)), "x")
	}
	var event proto.FSChangedParams
	waitMethodNotification(t, p, proto.NotifyFSChanged, &event)
	if len(event.Paths) > 1000 || !event.Overflow {
		t.Fatalf("overflow: count=%d flag=%v", len(event.Paths), event.Overflow)
	}
}
func stringName(n int) string {
	const digits = "0123456789"
	return "file-" + string([]byte{digits[n/1000%10], digits[n/100%10], digits[n/10%10], digits[n%10]})
}
func TestFSWatchPollFallback(t *testing.T) {
	original := inotifyAddWatch
	inotifyAddWatch = func(int, string, uint32) (int, error) { return -1, syscall.ENOSPC }
	defer func() { inotifyAddWatch = original }()
	for _, gitRepo := range []bool{false, true} {
		t.Run(map[bool]string{false: "filesystem", true: "git"}[gitRepo], func(t *testing.T) {
			e := testMethodEnv(t)
			root := t.TempDir()
			if gitRepo {
				e, root = tempGit(t)
			}
			p := newServePeer(t, e)
			p.hello(t)
			var watch proto.FSWatchResult
			if err := p.call(proto.MethodFSWatch, proto.FSWatchParams{Path: root, DebounceMs: 10, Ignore: []string{"ignored"}}, &watch); err != nil || watch.Mode != "poll" {
				t.Fatalf("fallback=%+v %v", watch, err)
			}
			// Baseline is established by watch setup before acknowledging subscription.
			writeTestFile(t, path.Join(root, "new"), "changed")
			var event proto.FSChangedParams
			waitMethodNotification(t, p, proto.NotifyFSChanged, &event)
			found := false
			for _, name := range event.Paths {
				if name == "new" {
					found = true
				}
			}
			if !found {
				t.Fatalf("poll=%+v", event)
			}
		})
	}
}

func TestFSWatchNonrecursiveInotify(t *testing.T) {
	original := inotifyAddWatch
	adds := 0
	inotifyAddWatch = func(fd int, name string, mask uint32) (int, error) {
		adds++
		return original(fd, name, mask)
	}
	defer func() { inotifyAddWatch = original }()
	root := t.TempDir()
	os.MkdirAll(path.Join(root, "sub/nested"), 0700)
	os.Symlink(t.TempDir(), path.Join(root, "link"))
	p := newServePeer(t, testMethodEnv(t))
	p.hello(t)
	recursive := false
	var watch proto.FSWatchResult
	if err := p.call(proto.MethodFSWatch, proto.FSWatchParams{Path: root, DebounceMs: 10, Ignore: []string{"ignored"}, Recursive: &recursive}, &watch); err != nil || watch.Mode != "inotify" || adds != 1 {
		t.Fatalf("shallow watch=%+v adds=%d err=%v", watch, adds, err)
	}
	writeTestFile(t, path.Join(root, "sub/nested/file"), "nested")
	writeTestFile(t, path.Join(root, "ignored"), "ignored")
	writeTestFile(t, path.Join(root, "file"), "direct")
	var event proto.FSChangedParams
	waitMethodNotification(t, p, proto.NotifyFSChanged, &event)
	if event.WatchID != watch.WatchID || !reflect.DeepEqual(event.Paths, []string{"file"}) || event.Overflow {
		t.Fatalf("direct=%+v", event)
	}
	os.Mkdir(path.Join(root, "new"), 0700)
	waitMethodNotification(t, p, proto.NotifyFSChanged, &event)
	if !reflect.DeepEqual(event.Paths, []string{"new"}) || event.Overflow || adds != 1 {
		t.Fatalf("new directory=%+v adds=%d", event, adds)
	}
	writeTestFile(t, path.Join(root, "new/child"), "not watched")
	select {
	case n := <-p.notifications:
		t.Fatalf("nested change reported: %s", n.method)
	case <-time.After(150 * time.Millisecond):
	}
	moved := root + "-moved"
	if err := os.Rename(root, moved); err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(moved)
	waitMethodNotification(t, p, proto.NotifyFSChanged, &event)
	if !event.Ended || !event.Overflow || event.WatchID != watch.WatchID {
		t.Fatalf("moved=%+v", event)
	}
	other := t.TempDir()
	if err := p.call(proto.MethodFSWatch, proto.FSWatchParams{Path: other, Recursive: &recursive}, &watch); err != nil {
		t.Fatal(err)
	}
	os.Remove(other)
	waitMethodNotification(t, p, proto.NotifyFSChanged, &event)
	if !event.Ended || !event.Overflow || event.WatchID != watch.WatchID {
		t.Fatalf("deleted=%+v", event)
	}
}

func TestFSWatchNonrecursivePoll(t *testing.T) {
	original := inotifyAddWatch
	inotifyAddWatch = func(int, string, uint32) (int, error) { return -1, syscall.ENOSPC }
	defer func() { inotifyAddWatch = original }()
	e := testMethodEnv(t)
	root := t.TempDir()
	// A git marker must not turn a shallow watch into git status polling.
	writeTestFile(t, path.Join(root, ".git/HEAD"), "ref: refs/heads/main\n")
	os.Mkdir(path.Join(root, "sub"), 0700)
	writeTestFile(t, path.Join(root, "file"), "original")
	p := newServePeer(t, e)
	p.hello(t)
	recursive := false
	var watch proto.FSWatchResult
	if err := p.call(proto.MethodFSWatch, proto.FSWatchParams{Path: root, Recursive: &recursive, DebounceMs: 10, Ignore: []string{".git", "ignored"}}, &watch); err != nil || watch.Mode != "poll" {
		t.Fatalf("watch=%+v %v", watch, err)
	}
	writeTestFile(t, path.Join(root, "file"), "different size")
	writeTestFile(t, path.Join(root, "sub/child"), "nested")
	writeTestFile(t, path.Join(root, "ignored"), "ignored")
	os.Mkdir(path.Join(root, "new"), 0700)
	var event proto.FSChangedParams
	waitMethodNotification(t, p, proto.NotifyFSChanged, &event)
	if !reflect.DeepEqual(event.Paths, []string{"file", "new"}) || event.Overflow || event.Ended {
		t.Fatalf("poll=%+v", event)
	}
	if err := os.RemoveAll(root); err != nil {
		t.Fatal(err)
	}
	waitMethodNotification(t, p, proto.NotifyFSChanged, &event)
	if !event.Ended || !event.Overflow || event.WatchID != watch.WatchID {
		t.Fatalf("poll end=%+v", event)
	}
}

// A recursive watch skips a subdirectory it may not read, as a repository
// can hold one, rather than failing as a whole (protocol §6.9).
func TestFSWatchSkipsUnreadableDirectory(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads every directory")
	}
	e := testMethodEnv(t)
	root := t.TempDir()
	os.Mkdir(path.Join(root, "src"), 0700)
	os.Mkdir(path.Join(root, "locked"), 0700)
	if err := os.Chmod(path.Join(root, "locked"), 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(path.Join(root, "locked"), 0700) })
	p := newServePeer(t, e)
	p.hello(t)
	var watch proto.FSWatchResult
	if err := p.call(proto.MethodFSWatch, proto.FSWatchParams{Path: root, DebounceMs: 50}, &watch); err != nil || watch.Mode != "inotify" {
		t.Fatalf("watch=%+v %v", watch, err)
	}
	writeTestFile(t, path.Join(root, "src/page.ts"), "edited")
	var event proto.FSChangedParams
	waitMethodNotification(t, p, proto.NotifyFSChanged, &event)
	if !reflect.DeepEqual(event.Paths, []string{"src/page.ts"}) {
		t.Fatalf("event=%+v", event)
	}
}

func TestFSWatchDefaultIgnoresPhroura(t *testing.T) {
	e := testMethodEnv(t)
	root := t.TempDir()
	os.MkdirAll(path.Join(root, ".phroura/worktrees/wt1"), 0700)
	os.Mkdir(path.Join(root, "src"), 0700)
	p := newServePeer(t, e)
	p.hello(t)
	var watch proto.FSWatchResult
	if err := p.call(proto.MethodFSWatch, proto.FSWatchParams{Path: root, DebounceMs: 50}, &watch); err != nil || watch.Mode != "inotify" {
		t.Fatalf("watch=%+v %v", watch, err)
	}
	writeTestFile(t, path.Join(root, ".phroura/worktrees/wt1/ignored.txt"), "skip")
	writeTestFile(t, path.Join(root, "src/app.go"), "package main")
	var event proto.FSChangedParams
	waitMethodNotification(t, p, proto.NotifyFSChanged, &event)
	if !reflect.DeepEqual(event.Paths, []string{"src/app.go"}) {
		t.Fatalf("expected .phroura to be ignored by default, got %+v", event)
	}
}
