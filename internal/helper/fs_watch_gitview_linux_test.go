package helper

import (
	"os"
	"path"
	"slices"
	"strings"
	"testing"

	"phroura/internal/proto"
)

func TestGitViewInotifyHidesViewDirectory(t *testing.T) {
	e, repo, s := gitViewFixture(t)
	home := path.Join(t.TempDir(), "home")
	if err := os.Symlink(repo, home); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	root := gitViewRoot(e)
	if err := os.MkdirAll(path.Dir(root), 0700); err != nil {
		t.Fatal(err)
	}
	params := proto.FSWatchParams{Path: repo, Ignore: []string{".git"}}
	backend, err := newWatchBackend(t.Context(), params, root)
	if err != nil {
		t.Fatal(err)
	}
	defer backend.close()
	if backend.mode() != "inotify" {
		t.Skip("inotify unavailable for fixture")
	}
	g, err := s.openGitRead(t.Context(), repo, false, "git lookup timed out")
	if err != nil {
		t.Fatal(err)
	}
	g.closeView()
	writeTestFile(t, path.Join(repo, "visible"), "worktree change")
	names, overflow, err := backend.read()
	if err != nil || overflow || !slices.Contains(names, "visible") {
		t.Fatalf("read: paths = %v, overflow = %t, err = %v", names, overflow, err)
	}
	for _, name := range names {
		if name != "visible" {
			t.Errorf("unexpected event for %q", name)
		}
	}
}

func TestGitViewDirectoryPollHidesViewDirectory(t *testing.T) {
	e := testMethodEnv(t)
	home := t.TempDir()
	alias := path.Join(t.TempDir(), "home")
	if err := os.Symlink(home, alias); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", alias)
	s := &serveState{cli: &cli{env: e}}
	root := gitViewRoot(e)
	writeTestFile(t, path.Join(root, "view-fixture/common/HEAD"), "hidden\n")
	writeTestFile(t, path.Join(home, ".phroura/run/gitviewer/visible"), "visible\n")

	for _, recursive := range []bool{true, false} {
		watchPath := home
		visible := ".phroura/run/gitviewer/visible"
		if !recursive {
			watchPath = path.Join(home, ".phroura/run")
			visible = "gitviewer"
		}
		got, err := s.pollFiles(t.Context(), proto.FSWatchParams{Path: watchPath, Recursive: &recursive})
		if err != nil || got[visible] == "" {
			t.Fatalf("recursive=%t: paths %v, err %v", recursive, got, err)
		}
		viewPath := "gitview"
		if recursive {
			viewPath = ".phroura/run/gitview"
		}
		for name := range got {
			if name == viewPath || strings.HasPrefix(name, viewPath+"/") {
				t.Errorf("recursive=%t: included view path %q", recursive, name)
			}
		}
	}
}
