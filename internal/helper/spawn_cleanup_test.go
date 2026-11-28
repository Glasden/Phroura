package helper

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path"
	"testing"
	"time"

	"phroura/internal/delegation"
	"phroura/internal/proto"
)

func TestSpawnCleanupReviewRegistrations(t *testing.T) {
	reviewers := make(chan proto.SpawnMeta, 1)
	f := newReviewCLIFixture(t, func(f *reviewCLIFixture, req *proto.Request) (any, error) {
		reviewer := f.record(t, reviewCLIParams(t, req).Children[0], "")
		reviewers <- reviewer
		return reviewCLISpawnResult(proto.WaitPoll, reviewer), nil
	})
	f.startBlock(t, "alpha", "STATUS: done")
	code, out, stderr := runCLI(t, f.env, "delegate", f.brief(t, "reviews: alpha\n", "Audit alpha."))
	reviewCLICheckOutput(t, code, 0, out, stderr)
	code, out, stderr = runCLI(t, f.env, "await", "--timeout", "0")
	reviewCLICheckOutput(t, code, proto.ExitPending, out, stderr, "still working: audit")
	reviewer := <-reviewers
	reviewDir, _ := spawnPath(f.env, reviewer.ID)
	review, ok := delegation.ReadReviewRound(reviewDir)
	if !ok {
		t.Fatal("review round snapshot missing")
	}

	f.startBlock(t, "beta", "")
	code, out, stderr = runCLI(t, f.env, "delegate", f.brief(t, "reviews: beta\n", "Audit beta."), "--name", "recent")
	reviewCLICheckOutput(t, code, 0, out, stderr)
	now := f.env.now()
	old := now.Add(-25 * time.Hour)
	touch := func(name string, at time.Time) {
		t.Helper()
		if err := os.Chtimes(name, at, at); err != nil {
			t.Fatal(err)
		}
	}
	expiredDir, freshDir := "", ""
	for _, record := range reviewRecords(f.env) {
		switch record.Name {
		case "audit":
			expiredDir = record.dir
			for _, name := range []string{delegation.ReviewRegistrationFile, delegation.ReviewLaunchedFile, delegation.ReviewLaunchFile} {
				touch(path.Join(expiredDir, name), old)
			}
			touch(expiredDir, old)
		case "recent":
			freshDir = record.dir
			touch(path.Join(freshDir, delegation.ReviewRegistrationFile), old)
			touch(freshDir, now.Add(-23*time.Hour))
		}
	}
	if expiredDir == "" || freshDir == "" {
		t.Fatal("expected an expired and a recent registration")
	}
	linked := path.Join(path.Dir(expiredDir), "rv_ffffffffffffffff")
	outside := t.TempDir()
	touch(outside, old)
	if err := os.Symlink(outside, linked); err != nil {
		t.Fatal(err)
	}
	e := f.env
	e.LookPath = func(string) (string, error) { return "", exec.ErrNotFound }
	s := spawnTestState(e, tmuxRunner{env: e})
	root, err := os.OpenRoot(path.Join(e.getenv("HOME"), ".phroura"))
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	s.cleanupSpawn(context.Background(), root)
	if _, err := os.Lstat(expiredDir); !os.IsNotExist(err) {
		t.Fatalf("expired registration for a running review remained: %v", err)
	}
	if _, ok := delegation.ReadReviewRegistration(freshDir); !ok {
		t.Fatal("cleanup removed the old registration file from a recent directory")
	}
	if _, err := os.Lstat(linked); err != nil {
		t.Fatalf("cleanup removed a directory link: %v", err)
	}
	if _, err := os.Stat(path.Join(reviewer.CWD, "alpha")); err != nil {
		t.Fatalf("cleanup touched the review's integration tree: %v", err)
	}
	if stored, ok := delegation.ReadReviewRound(reviewDir); !ok || stored.Registration != review.Registration {
		t.Fatal("cleanup touched the running round's review.json")
	}
	delegateCLIWriteMeta(t, f.env, reviewer, "STATUS: done\nREVIEW alpha: pass")
	code, out, stderr = runCLI(t, f.env, "show", "audit")
	reviewCLICheckOutput(t, code, 0, out, stderr, "review pass")
}

func TestSpawnCleanupRules(t *testing.T) {
	for _, tc := range []struct {
		name                                          string
		hasMeta, hasExit, available, sameSocket, live bool
		age                                           time.Duration
		remove                                        bool
	}{
		{"gone old exit", true, true, true, true, false, 25 * time.Hour, true},
		{"gone recent exit", true, true, true, true, false, 23 * time.Hour, false},
		{"no exit old files", true, false, true, true, false, 48 * time.Hour, true},
		{"open old exit", true, true, true, true, true, 8 * 24 * time.Hour, false},
		{"tmux absent six days", true, true, false, true, false, 6 * 24 * time.Hour, false},
		{"tmux absent eight days", true, true, false, true, false, 8 * 24 * time.Hour, true},
		{"different socket six days", true, true, true, false, false, 6 * 24 * time.Hour, false},
		{"different socket eight days", true, true, true, false, false, 8 * 24 * time.Hour, true},
		{"no exit unavailable", true, false, false, true, false, 8 * 24 * time.Hour, false},
		{"orphan old", false, false, false, true, false, 2 * time.Hour, true},
		{"orphan young", false, false, false, true, false, 30 * time.Minute, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, d, m, now := spawnFixture(t)
			_, runner, home := privateTmux(t, "/bin/sh")
			mustTmux(t, runner, "new-session", "-d", "-s", "ph-keep", "-c", home)
			snap := mustSnapshot(t, runner)
			live := snap.Sessions[0]
			m.Socket = snap.Socket
			m.TmuxID = "$99999"
			m.Created = now.Add(-tc.age).Format(time.RFC3339)
			if tc.live {
				m.TmuxID = live.ID
				m.Created = live.Created
			}
			if !tc.sameSocket {
				m.Socket = "/other/tmux.sock"
			}
			if tc.hasMeta {
				spawnWriteJSON(d, proto.SpawnMetaFile, m)
			} else {
				d.Remove(proto.SpawnMetaFile)
			}
			if tc.hasExit {
				spawnWriteJSON(d, proto.SpawnExitFile, proto.SpawnExit{Code: 0, At: now.Add(-tc.age).Format(time.RFC3339)})
			}
			location, _ := spawnPath(e, m.ID)
			entries, _ := os.ReadDir(location)
			for _, entry := range entries {
				os.Chtimes(path.Join(location, entry.Name()), now.Add(-tc.age), now.Add(-tc.age))
			}
			os.Chtimes(location, now.Add(-tc.age), now.Add(-tc.age))
			// A symlink inside a candidate can be removed, never followed.
			outside := t.TempDir()
			os.WriteFile(path.Join(outside, "keep"), []byte("sentinel"), 0600)
			if tc.hasMeta {
				os.Symlink(outside, path.Join(location, "link"))
			}
			if !tc.available {
				runner.env.LookPath = func(string) (string, error) { return "", exec.ErrNotFound }
			}
			s := spawnTestState(e, runner)
			root, err := os.OpenRoot(path.Join(e.getenv("HOME"), ".phroura"))
			if err != nil {
				t.Fatal(err)
			}
			defer root.Close()
			s.cleanupSpawn(context.Background(), root)
			_, err = os.Lstat(location)
			if os.IsNotExist(err) != tc.remove {
				t.Fatalf("removed=%v want %v (err=%v)", os.IsNotExist(err), tc.remove, err)
			}
			if b, err := os.ReadFile(path.Join(outside, "keep")); err != nil || string(b) != "sentinel" {
				t.Fatal("cleanup followed symlink", err)
			}
		})
	}
}
func TestSpawnCleanupFileMtimeAndQuota(t *testing.T) {
	e, d, m, now := spawnFixture(t)
	_, runner, home := privateTmux(t, "/bin/sh")
	mustTmux(t, runner, "new-session", "-d", "-s", "ph-keep", "-c", home)
	snap := mustSnapshot(t, runner)
	m.Socket = snap.Socket
	m.TmuxID = "$999"
	m.Created = now.Add(-72 * time.Hour).Format(time.RFC3339)
	spawnWriteJSON(d, proto.SpawnMetaFile, m)
	// A failed launch is ended without exit.json. Appending to a file updates
	// the expiry even while the directory mtime remains old.
	location, _ := spawnPath(e, m.ID)
	os.Chtimes(location, now.Add(-72*time.Hour), now.Add(-72*time.Hour))
	os.Chtimes(path.Join(location, proto.SpawnMetaFile), now.Add(-time.Hour), now.Add(-time.Hour))
	root, err := os.OpenRoot(path.Join(e.getenv("HOME"), ".phroura"))
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	s := spawnTestState(e, runner)
	s.cleanupSpawn(context.Background(), root)
	if _, err := os.Stat(location); err != nil {
		t.Fatal("directory mtime used instead of file mtime")
	}
	// Sparse files exercise the 64 MiB quota without allocating that much data.
	file, err := d.OpenFile("large", os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	if err := file.Truncate(65 << 20); err != nil {
		t.Fatal(err)
	}
	file.Close()
	spawnWriteJSON(d, proto.SpawnExitFile, proto.SpawnExit{Code: 0, At: now.Add(-time.Hour).Format(time.RFC3339)})
	s.cleanupSpawn(context.Background(), root)
	if _, err := os.Stat(location); !os.IsNotExist(err) {
		t.Fatal("quota did not prune ended absent session", err)
	}
}
func TestSpawnCleanupDoesNotFollowDirectoryLink(t *testing.T) {
	e, _, _, _ := spawnFixture(t)
	base, err := spawnBase(e, false)
	if err != nil {
		t.Fatal(err)
	}
	defer base.Close()
	outside := t.TempDir()
	os.WriteFile(path.Join(outside, "keep"), []byte("keep"), 0600)
	home, _ := e.homeDir()
	id := fmt.Sprintf("sp_%016x", 2)
	os.Symlink(outside, path.Join(home, proto.SpawnDir, id))
	s := spawnTestState(e, tmuxRunner{env: e})
	root, err := os.OpenRoot(path.Join(home, ".phroura"))
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	s.cleanupSpawn(context.Background(), root)
	if _, err := os.Lstat(path.Join(home, proto.SpawnDir, id)); err != nil {
		t.Fatal("directory symlink removed", err)
	}
	if _, err := os.Stat(path.Join(outside, "keep")); err != nil {
		t.Fatal("followed directory link", err)
	}
}

func TestSpawnCleanupPreservesIdleTUIAndCountsReplies(t *testing.T) {
	registerFakeTurnAgent(t, fakeTurnAgent{})
	e, d, m, now := tuiFixture(t)
	_, runner, home := privateTmux(t, "/bin/sh")
	mustTmux(t, runner, "new-session", "-d", "-s", "ph-child", "-c", home)
	real := mustSnapshot(t, runner).Sessions[0]
	m.TmuxID, m.Created, m.Socket = real.ID, real.Created, runner.socket
	spawnWriteJSON(d, proto.SpawnMetaFile, m)
	appendTurnEvents(t, d, turnEvent("start", "t1"), turnReply("t1"))
	*now = now.Add(8 * 24 * time.Hour)
	replies, err := openCleanupRoot(d, proto.SpawnRepliesDir)
	if err != nil {
		t.Fatal(err)
	}
	f, err := replies.OpenFile("large.md", os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.Truncate(65 << 20); err != nil {
		t.Fatal(err)
	}
	f.Close()
	replies.Close()
	size, _, ok := spawnUsage(context.Background(), d, 0)
	if !ok || size < 65<<20 {
		t.Fatal("reply usage not counted", size, ok)
	}
	if r := spawnEvaluate(e, d, m, spawnProbe{}); r.State != "idle" {
		t.Fatal(r)
	}
	root, err := os.OpenRoot(path.Join(e.getenv("HOME"), ".phroura"))
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	s := spawnTestState(e, runner)
	s.cleanupSpawn(context.Background(), root)
	location, _ := spawnPath(e, m.ID)
	if _, err = os.Stat(location); err != nil {
		t.Fatal("removed living idle TUI", err)
	}
	mustTmux(t, runner, "kill-session", "-t", real.ID)
	spawnWriteJSON(d, proto.SpawnExitFile, proto.SpawnExit{Code: 0, At: now.Format(time.RFC3339)})
	s.cleanupSpawn(context.Background(), root)
	if _, err = os.Stat(location); !os.IsNotExist(err) {
		t.Fatal("quota did not prune replies of absent TUI", err)
	}
}

// The moment after a server's last session closes. Cleanup deletes on what it
// hears here, so only a server that has told what is there counts as known.
func TestSpawnCleanupSessionsAsServerExits(t *testing.T) {
	dir := t.TempDir()
	executable := path.Join(dir, "tmux")
	asked := path.Join(dir, "asked")
	s := &serveState{tmux: tmuxRunner{env: Env{LookPath: func(string) (string, error) { return executable, nil }}}}
	once := "if [ ! -e '" + asked + "' ]; then : > '" + asked + "'; echo 'server exited unexpectedly' >&2; exit 1; fi; "
	for _, c := range []struct {
		name, body string
		known      bool
	}{
		{"no sessions", "exit 0", true},
		{"then no server", once + "echo 'no server running on private-test-socket' >&2; exit 1", true},
		{"then no sessions", once + "exit 0", true},
		{"goes on exiting", "echo 'server exited unexpectedly' >&2; exit 1", false},
		{"then out of reach", once + "echo 'error connecting to private-test-socket (Permission denied)' >&2; exit 1", false},
	} {
		if err := os.RemoveAll(asked); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(executable, []byte("#!/bin/sh\n"+c.body+"\n"), 0o700); err != nil {
			t.Fatal(err)
		}
		if identities, known := s.spawnCleanupSessions(context.Background()); known != c.known || len(identities) != 0 {
			t.Errorf("%s: %+v, known %v", c.name, identities, known)
		}
	}
}
