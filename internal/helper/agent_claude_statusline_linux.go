package helper

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path"
	"syscall"
)

// Go normally exits on EPIPE when fd 1 is a pipe. A statusline must instead
// drain stdin and exit successfully, even when the next command has exited.
func statuslinePipeSignals() func() {
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, syscall.SIGPIPE)
	return func() { signal.Stop(ch) }
}

func statuslineTokenIdentity(name string) (string, error) {
	info, err := os.Lstat(name)
	if err != nil {
		return "", err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.Mode().IsRegular() {
		return "", os.ErrPermission
	}
	return fmt.Sprintf("%d-%d", stat.Ino, info.ModTime().UnixNano()), nil
}

type statuslineCache struct {
	*os.File
	uid int
}

func (c *cli) openStatuslineCache() (*statuslineCache, error) {
	return c.openReportCache("statusline")
}

func (c *cli) openReportCache(kind string) (*statuslineCache, error) {
	return c.reportCacheDir(kind, true)
}

// lookupReportCache opens a report cache only if it already exists: a reader
// that reports nothing of that kind itself must not create the directory.
func (c *cli) lookupReportCache(kind string) (*statuslineCache, error) {
	return c.reportCacheDir(kind, false)
}

func (c *cli) reportCacheDir(kind string, create bool) (*statuslineCache, error) {
	home, err := c.env.homeDir()
	if err != nil {
		return nil, err
	}
	parent, err := openDirectory(home)
	if err != nil {
		return nil, err
	}
	uid := 0
	if c.env.Getuid != nil {
		uid = c.env.Getuid()
	}
	for _, name := range []string{".phroura", "run", kind} {
		child, err := privateDir(int(parent.Fd()), name, uid, create)
		parent.Close()
		if err != nil {
			return nil, err
		}
		parent = child
	}
	return &statuslineCache{File: parent, uid: uid}, nil
}

func (c *statuslineCache) open(name string) (*os.File, error) {
	fd, err := syscall.Openat(int(c.Fd()), name, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), name)
	var stat syscall.Stat_t
	if err := syscall.Fstat(fd, &stat); err != nil || stat.Mode&syscall.S_IFMT != syscall.S_IFREG || stat.Mode&07777 != 0600 || stat.Uid != uint32(c.uid) {
		f.Close()
		return nil, os.ErrPermission
	}
	return f, nil
}

func (c *statuslineCache) entry(name string) ([]byte, bool) {
	f, err := c.open(name)
	if err != nil {
		return nil, false
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxStatuslineInput+1))
	return b, err == nil && len(b) <= maxStatuslineInput && json.Valid(b)
}

func (c *statuslineCache) matches(name string, want any) bool {
	b, ok := c.entry(name)
	encoded, err := json.Marshal(want)
	return ok && err == nil && setupJSONEqual(b, encoded)
}

// read decodes the entry into v; a missing, unsafe or malformed entry is false.
func (c *statuslineCache) read(name string, v any) bool {
	b, ok := c.entry(name)
	return ok && json.Unmarshal(b, v) == nil
}

func (c *statuslineCache) write(name string, record any) {
	// Refuse unsafe existing entries even though rename would replace a symlink
	// itself: neither reading nor writing such an entry is part of this cache.
	f, err := c.open(name)
	if err == nil {
		f.Close()
	} else if !os.IsNotExist(err) {
		return
	}
	b, err := json.Marshal(record)
	if err != nil {
		return
	}
	f, err = os.CreateTemp(fdPath(c.File), ".statusline-*")
	if err != nil {
		return
	}
	temp := path.Base(f.Name())
	defer syscall.Unlinkat(int(c.Fd()), temp)
	if err := f.Chmod(0600); err != nil {
		f.Close()
		return
	}
	_, writeErr := f.Write(append(b, '\n'))
	closeErr := f.Close()
	if writeErr == nil && closeErr == nil {
		syscall.Renameat(int(c.Fd()), temp, int(c.Fd()), name)
	}
}
