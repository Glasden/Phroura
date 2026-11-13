package helper

import (
	"context"
	"os"
	"path"
	"strconv"
	"testing"
	"time"
)

func TestChatLockPrivateAndShared(t *testing.T) {
	env := testMethodEnv(t)
	s := &serveState{cli: &cli{env: env}}
	lock, busy, err := s.lockChatPane(123)
	if err != nil || busy {
		t.Fatalf("lock busy=%v err=%v", busy, err)
	}
	defer lock.Close()
	home, _ := env.homeDir()
	for _, dir := range []string{".phroura", ".phroura/run", ".phroura/run/chat"} {
		info, err := os.Lstat(path.Join(home, dir))
		if err != nil || info.Mode().Perm() != 0700 {
			t.Fatalf("unsafe dir %s", dir)
		}
	}
	info, _ := lock.Stat()
	if info.Mode().Perm() != 0600 {
		t.Fatal("unsafe lock mode")
	}
	other := &serveState{cli: &cli{env: env}}
	if next, busy, err := other.lockChatPane(123); next != nil || !busy || err != nil {
		t.Fatalf("second lock=%v busy=%v err=%v", next, busy, err)
	}
	now := time.Unix(1794370000, 42)
	if !lock.lastClear().IsZero() {
		t.Fatal("empty lock has timestamp")
	}
	if err := lock.recordClear(now); err != nil {
		t.Fatal(err)
	}
	lock.Close()
	next, busy, err := other.lockChatPane(123)
	if err != nil || busy {
		t.Fatal("lock stayed held")
	}
	defer next.Close()
	if !next.lastClear().Equal(now) {
		t.Fatal("timestamp not shared")
	}
	if _, err := next.WriteAt([]byte("garbage"), 0); err != nil {
		t.Fatal(err)
	}
	if !next.lastClear().IsZero() {
		t.Fatal("bad timestamp was not old")
	}
}

func TestChatLockRejectsUnsafePaths(t *testing.T) {
	for _, mode := range []string{"directory symlink", "directory permissions", "file symlink", "file permissions", "hard link"} {
		t.Run(mode, func(t *testing.T) {
			env := testMethodEnv(t)
			s := &serveState{cli: &cli{env: env}}
			home, _ := env.homeDir()
			if mode == "directory symlink" {
				if err := os.Symlink(t.TempDir(), path.Join(home, ".phroura")); err != nil {
					t.Fatal(err)
				}
			} else {
				dir, err := s.chatLockDir(true)
				if err != nil {
					t.Fatal(err)
				}
				dir.Close()
				name := path.Join(home, ".phroura/run/chat/123.lock")
				switch mode {
				case "directory permissions":
					if err := os.Chmod(path.Dir(name), 0755); err != nil {
						t.Fatal(err)
					}
				case "file symlink":
					if err := os.Symlink(path.Join(t.TempDir(), "target"), name); err != nil {
						t.Fatal(err)
					}
				case "file permissions":
					if err := os.WriteFile(name, nil, 0644); err != nil {
						t.Fatal(err)
					}
				case "hard link":
					target := path.Join(t.TempDir(), "target")
					if err := os.WriteFile(target, nil, 0600); err != nil {
						t.Fatal(err)
					}
					if err := os.Link(target, name); err != nil {
						t.Fatal(err)
					}
				}
			}
			lock, busy, err := s.lockChatPane(123)
			if lock != nil || busy || err == nil {
				t.Fatalf("unsafe lock accepted: %v %v %v", lock, busy, err)
			}
		})
	}
}

func TestCleanChatLocks(t *testing.T) {
	env := testMethodEnv(t)
	env.ProcRoot = t.TempDir()
	s := &serveState{cli: &cli{env: env}}
	home, _ := env.homeDir()
	now := time.Now()
	old := now.Add(-2 * time.Hour)
	for _, pid := range []int{101, 102, 103, 104} {
		lock, _, err := s.lockChatPane(pid)
		if err != nil {
			t.Fatal(err)
		}
		lock.Close()
		if pid != 102 {
			name := path.Join(home, ".phroura/run/chat", strconv.Itoa(pid)+".lock")
			if err := os.Chtimes(name, old, old); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := os.Mkdir(path.Join(env.ProcRoot, "103"), 0700); err != nil {
		t.Fatal(err)
	}
	held, _, err := s.lockChatPane(104)
	if err != nil {
		t.Fatal(err)
	}
	s.cleanupChatLocks(context.Background(), now)
	for _, pid := range []int{101, 102, 103, 104} {
		_, err := os.Stat(path.Join(home, ".phroura/run/chat", strconv.Itoa(pid)+".lock"))
		if (pid == 101) != os.IsNotExist(err) {
			t.Fatalf("wrong cleanup for %d: %v", pid, err)
		}
	}
	held.Close()
	s.cleanupChatLocks(context.Background(), now)
	if _, err := os.Stat(path.Join(home, ".phroura/run/chat/104.lock")); !os.IsNotExist(err) {
		t.Fatal("released old lock not cleaned")
	}
}

// A lock held on a file cleanup has since unlinked, or whose name now holds a
// new file, is not the pane's lock (two holders otherwise).
func TestChatLockCurrent(t *testing.T) {
	env := testMethodEnv(t)
	s := &serveState{cli: &cli{env: env}}
	lock, busy, err := s.lockChatPane(321)
	if err != nil || busy {
		t.Fatalf("lock busy=%v err=%v", busy, err)
	}
	defer lock.Close()
	dir, err := s.chatLockDir(false)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	fd := int(lock.Fd())
	if !chatLockCurrent(dir, "321.lock", fd) {
		t.Fatal("the held file is current")
	}
	home, _ := env.homeDir()
	name := path.Join(home, ".phroura/run/chat/321.lock")
	if err := os.Remove(name); err != nil {
		t.Fatal(err)
	}
	if chatLockCurrent(dir, "321.lock", fd) {
		t.Fatal("unlinked file counted as current")
	}
	next, busy, err := s.lockChatPane(321)
	if err != nil || busy {
		t.Fatalf("new file after unlink: busy=%v err=%v", busy, err)
	}
	defer next.Close()
	if chatLockCurrent(dir, "321.lock", fd) || !chatLockCurrent(dir, "321.lock", int(next.Fd())) {
		t.Fatal("the name's new file is the current one")
	}
}
