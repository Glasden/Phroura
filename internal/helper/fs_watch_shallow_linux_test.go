package helper

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path"
	"strconv"
	"syscall"
	"testing"

	"phroura/internal/proto"
)

func TestFSNonrecursivePollMetadataAndNoGit(t *testing.T) {
	e := testMethodEnv(t)
	root := t.TempDir()
	writeTestFile(t, path.Join(root, ".git/HEAD"), "ref: refs/heads/main\n")
	os.Mkdir(path.Join(root, "sub"), 0700)
	outside := t.TempDir()
	os.Symlink(outside, path.Join(root, "link"))
	gitLookups := 0
	e.LookPath = func(string) (string, error) { gitLookups++; return "", exec.ErrNotFound }
	s := testSecretState(e)
	recursive := false
	p := proto.FSWatchParams{Path: root, Recursive: &recursive, Ignore: []string{".git", "ignored"}}
	before, err := s.pollFiles(context.Background(), p)
	if err != nil || len(before) != 2 {
		t.Fatalf("baseline=%v %v", before, err)
	}
	writeTestFile(t, path.Join(root, "sub/child"), "nested")
	writeTestFile(t, path.Join(outside, "outside"), "not followed")
	writeTestFile(t, path.Join(root, "ignored"), "skip")
	after, err := s.pollFiles(context.Background(), p)
	if err != nil || len(after) != 2 || before["sub"] != after["sub"] || before["link"] != after["link"] || gitLookups != 0 {
		t.Fatalf("nested or git poll: %v %v lookups=%d", after, err, gitLookups)
	}
	os.Chmod(path.Join(root, "sub"), 0755)
	after, err = s.pollFiles(context.Background(), p)
	if err != nil || before["sub"] == after["sub"] {
		t.Fatal("directory attribute change missed")
	}
}

func TestFSNonrecursivePollLimit(t *testing.T) {
	original := inotifyAddWatch
	inotifyAddWatch = func(int, string, uint32) (int, error) { return -1, syscall.ENOSPC }
	defer func() { inotifyAddWatch = original }()
	e := testMethodEnv(t)
	root := t.TempDir()
	for i := 0; i <= maxFSItems; i++ {
		writeTestFile(t, path.Join(root, strconv.Itoa(i)), "")
	}
	recursive := false
	params := proto.FSWatchParams{Path: root, Recursive: &recursive, DebounceMs: 10}
	s := testSecretState(e)
	if _, err := s.pollFiles(context.Background(), params); !errors.Is(err, errWatchLimit) {
		t.Fatalf("limit=%v", err)
	}
	p := newServePeer(t, e)
	p.hello(t)
	requireCode(t, p.call(proto.MethodFSWatch, params, nil), proto.CodeTooLarge)
	os.Remove(path.Join(root, strconv.Itoa(maxFSItems)))
	var watch proto.FSWatchResult
	if err := p.call(proto.MethodFSWatch, params, &watch); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, path.Join(root, "extra"), "")
	var event proto.FSChangedParams
	waitMethodNotification(t, p, proto.NotifyFSChanged, &event)
	if !event.Ended || !event.Overflow || event.WatchID != watch.WatchID {
		t.Fatalf("limit ended=%+v", event)
	}
	requireCode(t, p.call(proto.MethodFSUnwatch, proto.FSUnwatchParams{WatchID: watch.WatchID}, nil), proto.CodeNotFound)
}

func TestFSShallowPollDirectoryReplacement(t *testing.T) {
	original := inotifyAddWatch
	inotifyAddWatch = func(int, string, uint32) (int, error) { return -1, syscall.ENOSPC }
	defer func() { inotifyAddWatch = original }()
	e := testMethodEnv(t)
	root := t.TempDir()
	sub := path.Join(root, "sub")
	if err := os.Mkdir(sub, 0700); err != nil {
		t.Fatal(err)
	}
	replacement := path.Join(t.TempDir(), "replacement")
	if err := os.Mkdir(replacement, 0700); err != nil {
		t.Fatal(err)
	}
	recursive := false
	params := proto.FSWatchParams{Path: root, Recursive: &recursive, DebounceMs: 10}
	s := testSecretState(e)
	before, err := s.pollFiles(context.Background(), params)
	if err != nil {
		t.Fatal(err)
	}
	p := newServePeer(t, e)
	p.hello(t)
	var watch proto.FSWatchResult
	if err := p.call(proto.MethodFSWatch, params, &watch); err != nil || watch.Mode != "poll" {
		t.Fatalf("watch=%+v %v", watch, err)
	}
	if err := os.Rename(sub, path.Join(t.TempDir(), "old")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(replacement, sub); err != nil {
		t.Fatal(err)
	}
	after, err := s.pollFiles(context.Background(), params)
	if err != nil || len(before) != 1 || len(after) != 1 || before["sub"] == after["sub"] {
		t.Fatalf("replacement identity unchanged: before=%v after=%v err=%v", before, after, err)
	}
	var event proto.FSChangedParams
	waitMethodNotification(t, p, proto.NotifyFSChanged, &event)
	if event.WatchID != watch.WatchID || len(event.Paths) != 1 || event.Paths[0] != "sub" || event.Overflow || event.Ended {
		t.Fatalf("replacement=%+v", event)
	}
}
