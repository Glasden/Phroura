package helper

import (
	"context"
	"errors"
	"io"
	"os"
	"path"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type chatPaneLock struct{ *os.File }

func (s *serveState) chatLockDir(create bool) (*statuslineCache, error) {
	home, err := s.cli.env.homeDir()
	if err != nil {
		return nil, err
	}
	parent, err := openDirectory(home)
	if err != nil {
		return nil, err
	}
	uid := 0
	if s.cli.env.Getuid != nil {
		uid = s.cli.env.Getuid()
	}
	for _, name := range []string{".phroura", "run", "chat"} {
		child, err := privateDir(int(parent.Fd()), name, uid, create)
		parent.Close()
		if err != nil {
			return nil, err
		}
		parent = child
	}
	return &statuslineCache{File: parent, uid: uid}, nil
}

// openChatPaneLock locks the file the name holds. Cleanup unlinks a locked file
// and a new one may then be made under the name, so a lock taken on a file that
// is no longer the name's is dropped and the name opened again: two holders of
// one pane would otherwise each think the pane is theirs.
func openChatPaneLock(dir *statuslineCache, name string, create bool) (*chatPaneLock, error) {
	for range 3 {
		lock, err := openChatPaneLockOnce(dir, name, create)
		if err != errChatLockStale {
			return lock, err
		}
	}
	return nil, errChatLockStale
}

var errChatLockStale = errors.New("chat lock file replaced")

func openChatPaneLockOnce(dir *statuslineCache, name string, create bool) (*chatPaneLock, error) {
	flags := syscall.O_RDWR | syscall.O_NOFOLLOW | syscall.O_NONBLOCK | syscall.O_CLOEXEC
	if create {
		flags |= syscall.O_CREAT
	}
	fd, err := syscall.Openat(int(dir.Fd()), name, flags, 0600)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), name)
	var stat syscall.Stat_t
	if err := syscall.Fstat(fd, &stat); err != nil || stat.Mode&syscall.S_IFMT != syscall.S_IFREG || stat.Mode&07777 != 0600 || stat.Uid != uint32(dir.uid) || stat.Nlink != 1 {
		f.Close()
		return nil, os.ErrPermission
	}
	if err := syscall.Flock(fd, syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, err
	}
	if !chatLockCurrent(dir, name, fd) {
		f.Close()
		return nil, errChatLockStale
	}
	return &chatPaneLock{f}, nil
}

// chatLockCurrent: the locked file still has its one link, and the name opens
// the same file.
func chatLockCurrent(dir *statuslineCache, name string, fd int) bool {
	var held syscall.Stat_t
	if syscall.Fstat(fd, &held) != nil || held.Nlink != 1 {
		return false
	}
	current, err := dir.open(name)
	if err != nil {
		return false
	}
	defer current.Close()
	var named syscall.Stat_t
	return syscall.Fstat(int(current.Fd()), &named) == nil && held.Dev == named.Dev && held.Ino == named.Ino
}

func (s *serveState) lockChatPane(pid int) (*chatPaneLock, bool, error) {
	dir, err := s.chatLockDir(true)
	if err != nil {
		return nil, false, chatActionError(err)
	}
	defer dir.Close()
	lock, err := openChatPaneLock(dir, strconv.Itoa(pid)+".lock", true)
	if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) {
		return nil, true, nil
	}
	if err != nil {
		return nil, false, chatActionError(err)
	}
	return lock, false, nil
}

// The timestamp is only read and written under flock. Unknown/truncated data is old.
func (lock *chatPaneLock) lastClear() time.Time {
	b := make([]byte, 80)
	n, err := lock.ReadAt(b, 0)
	if err != nil && err != io.EOF {
		return time.Time{}
	}
	value, err := strconv.ParseInt(strings.TrimSpace(string(b[:n])), 10, 64)
	if err != nil {
		return time.Time{}
	}
	return time.Unix(0, value)
}
func (lock *chatPaneLock) recordClear(now time.Time) error {
	if err := lock.Truncate(0); err != nil {
		return err
	}
	_, err := lock.WriteAt([]byte(strconv.FormatInt(now.UnixNano(), 10)+"\n"), 0)
	return err
}

func (s *serveState) cleanupChatLocks(ctx context.Context, now time.Time) {
	if s.cli.env.ProcRoot == "" {
		return
	}
	dir, err := s.chatLockDir(false)
	if err != nil {
		return
	}
	defer dir.Close()
	names, err := dir.Readdirnames(-1)
	if err != nil {
		return
	}
	for _, name := range names {
		if ctx.Err() != nil {
			return
		}
		if !strings.HasSuffix(name, ".lock") {
			continue
		}
		digits := strings.TrimSuffix(name, ".lock")
		pid, ok := chatReadyDecimal(digits)
		if !ok || pid <= 0 || strconv.Itoa(pid) != digits {
			continue
		}
		// Treat unreadable or malformed /proc entries as potentially live.
		_, err := os.Stat(path.Join(s.cli.env.ProcRoot, digits))
		if !os.IsNotExist(err) {
			continue
		}
		lock, err := openChatPaneLock(dir, name, false)
		if err != nil {
			continue
		}
		info, err := lock.Stat()
		if err == nil && now.Sub(info.ModTime()) > time.Hour {
			// Directory-fd addressing and an identity comparison avoid unlinking a replacement.
			current, err := dir.open(name)
			if err == nil {
				latest, e := current.Stat()
				current.Close()
				if e == nil && os.SameFile(info, latest) {
					_ = syscall.Unlinkat(int(dir.Fd()), name)
				}
			}
		}
		lock.Close()
	}
}
