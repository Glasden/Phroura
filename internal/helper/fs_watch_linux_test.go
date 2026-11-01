package helper

import (
	"encoding/json"
	"os"
	"path"
	"reflect"
	"syscall"
	"testing"
	"time"

	"glaterm/internal/proto"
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
