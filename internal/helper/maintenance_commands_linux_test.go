package helper

import (
	"context"
	"os"
	"path"
	"testing"
	"time"
)

func TestCommandsMaintenanceCleanup(t *testing.T) {
	env := testMethodEnv(t)
	now := time.Now().Truncate(time.Second)
	env.Now = func() time.Time { return now }
	dir := path.Dir(commandsRecordPath(t, env, "old"))
	before := now.Add(-7 * 24 * time.Hour)
	keep := path.Join(dir, "keep")
	stale := path.Join(dir, "old")
	writeTestFile(t, stale, "old")
	writeTestFile(t, keep, "keep")
	if err := os.Chtimes(stale, before.Add(-time.Second), before.Add(-time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(keep, before, before); err != nil {
		t.Fatal(err)
	}
	link := path.Join(dir, "link")
	if err := os.Symlink(keep, link); err != nil {
		t.Fatal(err)
	}
	nested := path.Join(dir, "nested", "file")
	writeTestFile(t, nested, "keep")
	s := &serveState{cli: &cli{env: env}, tmux: tmuxRunner{env: env}}
	s.cleanup(context.Background())
	if _, err := os.Lstat(stale); !os.IsNotExist(err) {
		t.Fatal("stale commands entry retained", err)
	}
	for _, name := range []string{dir, keep, link, nested} {
		if _, err := os.Lstat(name); err != nil {
			t.Fatal("cleanup removed live entry, link or directory", err)
		}
	}
}
