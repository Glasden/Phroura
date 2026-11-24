package helper

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"os"
	"path"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"phroura/internal/proto"
)

func TestFSIndependentWatchesAndCapacity(t *testing.T) {
	e := testMethodEnv(t)
	root := t.TempDir()
	p := newServePeer(t, e)
	p.hello(t)
	var ids []string
	for i := 0; i < maxFSWatches; i++ {
		var result proto.FSWatchResult
		if err := p.call(proto.MethodFSWatch, proto.FSWatchParams{Path: root, DebounceMs: 10}, &result); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, result.WatchID)
	}
	requireCode(t, p.call(proto.MethodFSWatch, proto.FSWatchParams{Path: root}, nil), proto.CodeTooLarge)
	writeTestFile(t, path.Join(root, "file"), "x")
	seen := map[string]bool{}
	for len(seen) < maxFSWatches {
		var event proto.FSChangedParams
		waitMethodNotification(t, p, proto.NotifyFSChanged, &event)
		seen[event.WatchID] = true
	}
	if err := p.call(proto.MethodFSUnwatch, proto.FSUnwatchParams{WatchID: ids[0]}, nil); err != nil {
		t.Fatal(err)
	}
	var extra proto.FSWatchResult
	if err := p.call(proto.MethodFSWatch, proto.FSWatchParams{Path: root}, &extra); err != nil {
		t.Fatal(err)
	}
	moved := root + "-moved"
	if err := os.Rename(root, moved); err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(moved)
	ended := map[string]bool{}
	for len(ended) < maxFSWatches {
		var event proto.FSChangedParams
		waitMethodNotification(t, p, proto.NotifyFSChanged, &event)
		if !event.Ended || !event.Overflow {
			t.Fatalf("missing terminal event: %+v", event)
		}
		ended[event.WatchID] = true
	}
	for id := range ended {
		requireCode(t, p.call(proto.MethodFSUnwatch, proto.FSUnwatchParams{WatchID: id}, nil), proto.CodeNotFound)
	}
	// Finished watches do not consume capacity even before an explicit unwatch.
	if err := p.call(proto.MethodFSWatch, proto.FSWatchParams{Path: t.TempDir()}, nil); err != nil {
		t.Fatal(err)
	}
}
func TestInotifyQueueOverflowRebuildsDirectories(t *testing.T) {
	root := t.TempDir()
	p := proto.FSWatchParams{Path: root}
	backend, err := newWatchBackend(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	defer backend.close()
	w := backend.(*inotifyWatch)
	os.Mkdir(path.Join(root, "missed"), 0700)
	os.Mkdir(path.Join(root, "missed/nested"), 0700)
	// Do not consume the create events: simulate the queue having lost them.
	event := make([]byte, 16)
	binary.NativeEndian.PutUint32(event, ^uint32(0))
	binary.NativeEndian.PutUint32(event[4:], syscall.IN_Q_OVERFLOW)
	_, over, err := w.handleEvents(event)
	if err != nil || !over {
		t.Fatalf("overflow=%v err=%v", over, err)
	}
	found := map[string]bool{}
	for _, dir := range w.dirs {
		found[dir] = true
	}
	if !found["missed"] || !found["missed/nested"] {
		t.Fatal("overflow did not repair directory watches")
	}
}
func TestFSEventByteLimitAndNotifyRecovery(t *testing.T) {
	var batch fsEventBatch
	var names []string
	for i := 0; i < 1000; i++ {
		names = append(names, strings.Repeat("\x01", 2000)+strconv.Itoa(i))
	}
	batch.add(names, false, nil)
	event := batch.event("w_1", false)
	encoded, _ := json.Marshal(event)
	if !event.Overflow || len(encoded) > proto.MaxMessageSize-(4<<10) || batch.bytes > maxFSPathBytes {
		t.Fatalf("batch bytes=%d encoded=%d", batch.bytes, len(encoded))
	}
	s := testSecretState(testMethodEnv(t))
	calls := 0
	notify := func(_ string, p any) error {
		calls++
		if calls == 1 {
			return proto.ErrTooLarge
		}
		minimal := p.(proto.FSChangedParams)
		if !minimal.Overflow || len(minimal.Paths) != 0 {
			t.Fatal("no minimal recovery event")
		}
		return nil
	}
	if !s.notifyFS(context.Background(), notify, event) || calls != 2 {
		t.Fatal("oversized event ended watch")
	}
	if s.notifyFS(context.Background(), func(string, any) error { return proto.ErrClosed }, event) {
		t.Fatal("closed connection kept watch alive")
	}
}
func TestFSSetupDirectoryLimit(t *testing.T) {
	original := inotifyAddWatch
	next := 0
	inotifyAddWatch = func(int, string, uint32) (int, error) { next++; return next, nil }
	defer func() { inotifyAddWatch = original }()
	root := t.TempDir()
	for i := 0; i < maxFSItems; i++ {
		if err := os.Mkdir(path.Join(root, strconv.Itoa(i)), 0700); err != nil {
			t.Fatal(err)
		}
	}
	// Inside a repository the limit falls back to polling instead of failing.
	if repo := findGitRoot(root); repo != "" {
		t.Fatalf("temp dir %s is inside the git tree %s", root, repo)
	}
	// The root itself is a watched directory, making this 20001 directories.
	p := proto.FSWatchParams{Path: root, Ignore: []string{".git"}}
	_, err := newWatchBackend(context.Background(), p)
	requireCode(t, err, proto.CodeTooLarge)
	writeTestFile(t, path.Join(root, ".git/HEAD"), "ref: refs/heads/main\n")
	backend, err := newWatchBackend(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	defer backend.close()
	if backend.mode() != "poll" {
		t.Fatal("oversized git tree did not fall back")
	}
	// An expired walk budget takes the same fallback without waiting five seconds.
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	backend, err = newWatchBackend(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	backend.close()
	if backend.mode() != "poll" {
		t.Fatal("timed setup did not fall back")
	}
}

// Git keeps looking upward past a .git directory without HEAD, such as the
// empty shells Claude Code's sandbox leaves in writable directories.
func TestFindGitRootSkipsEmptyGitDirectory(t *testing.T) {
	repo := t.TempDir()
	writeTestFile(t, path.Join(repo, ".git/HEAD"), "ref: refs/heads/main\n")
	shell := path.Join(repo, "tmp")
	if err := os.MkdirAll(path.Join(shell, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	if got := findGitRoot(path.Join(shell, "work")); got != repo {
		t.Fatalf("root=%q, want %q", got, repo)
	}
	linked := path.Join(shell, "linked")
	writeTestFile(t, path.Join(linked, ".git"), "gitdir: "+path.Join(repo, ".git/worktrees/linked")+"\n")
	if got := findGitRoot(linked); got != linked {
		t.Fatalf("gitfile root=%q, want %q", got, linked)
	}
}
func TestFSPollLimitAndEnd(t *testing.T) {
	original := inotifyAddWatch
	inotifyAddWatch = func(int, string, uint32) (int, error) { return -1, syscall.ENOSPC }
	defer func() { inotifyAddWatch = original }()
	e := testMethodEnv(t)
	root := t.TempDir()
	for i := 0; i <= maxFSItems; i++ {
		writeTestFile(t, path.Join(root, strconv.Itoa(i)), "")
	}
	s := testSecretState(e)
	_, err := s.pollFiles(context.Background(), proto.FSWatchParams{Path: root})
	if !errors.Is(err, errWatchLimit) {
		t.Fatalf("poll limit=%v", err)
	}
	p := newServePeer(t, e)
	p.hello(t)
	requireCode(t, p.call(proto.MethodFSWatch, proto.FSWatchParams{Path: root}, nil), proto.CodeTooLarge)
	os.Remove(path.Join(root, strconv.Itoa(maxFSItems)))
	var watch proto.FSWatchResult
	if err := p.call(proto.MethodFSWatch, proto.FSWatchParams{Path: root, DebounceMs: 10}, &watch); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, path.Join(root, "extra"), "")
	var event proto.FSChangedParams
	waitMethodNotification(t, p, proto.NotifyFSChanged, &event)
	if !event.Ended || !event.Overflow || event.WatchID != watch.WatchID {
		t.Fatalf("poll end=%+v", event)
	}
	requireCode(t, p.call(proto.MethodFSUnwatch, proto.FSUnwatchParams{WatchID: watch.WatchID}, nil), proto.CodeNotFound)
	// A polling root also ends on removal instead of logging an error forever.
	another := t.TempDir()
	if err := p.call(proto.MethodFSWatch, proto.FSWatchParams{Path: another}, &watch); err != nil {
		t.Fatal(err)
	}
	os.Remove(another)
	waitMethodNotification(t, p, proto.NotifyFSChanged, &event)
	if !event.Ended || event.WatchID != watch.WatchID {
		t.Fatal("removed polling root did not end")
	}
}

func TestResolveSkipsSpecialFiles(t *testing.T) {
	e := testMethodEnv(t)
	cwd := t.TempDir()
	if err := syscall.Mkfifo(path.Join(cwd, "fifo"), 0600); err != nil {
		t.Fatal(err)
	}
	s := testSecretState(e)
	r := s.resolvePath(context.Background(), proto.PathResolveParams{Text: "fifo", CWD: &cwd})
	if r.Path != nil {
		t.Fatal("special file resolved")
	}
}
