package helper

import (
	"fmt"
	"os"
	"path"
	"syscall"
	"time"
)

func (c *cli) openHookLog(dir *os.File, create bool) (*os.File, error) {
	flags := syscall.O_WRONLY | syscall.O_NOFOLLOW | syscall.O_NONBLOCK | syscall.O_APPEND | syscall.O_CLOEXEC
	if create {
		flags |= syscall.O_CREAT
	}
	fd, err := syscall.Openat(int(dir.Fd()), "hook.log", flags, 0600)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), "hook.log")
	uid := 0
	if c.env.Getuid != nil {
		uid = c.env.Getuid()
	}
	var stat syscall.Stat_t
	if err = syscall.Fstat(fd, &stat); err != nil || stat.Mode&syscall.S_IFMT != syscall.S_IFREG || stat.Mode&07777 != 0600 || stat.Uid != uint32(uid) {
		f.Close()
		return nil, os.ErrPermission
	}
	return f, nil
}

func (c *cli) rotateHookLog(dir *os.File) {
	f, err := c.openHookLog(dir, false)
	if err != nil {
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.Size() <= maxHookLogSize {
		return
	}
	current, err := os.Lstat(path.Join(fdPath(dir), "hook.log"))
	if err != nil || !os.SameFile(info, current) {
		return
	}
	if backup, err := os.Lstat(path.Join(fdPath(dir), "hook.log.1")); err == nil && !backup.Mode().IsRegular() {
		return
	}
	syscall.Renameat(int(dir.Fd()), "hook.log", int(dir.Fd()), "hook.log.1")
}

func (c *cli) writeHookLog(kind, reason, category string) {
	// Reuse serve's descriptor-relative, owner/mode-checked private directories.
	dir, err := (&serveState{cli: c}).logDirectory(true)
	if err != nil {
		return
	}
	defer dir.Close()
	c.rotateHookLog(dir)
	f, err := c.openHookLog(dir, true)
	if err != nil {
		return
	}
	fmt.Fprintf(f, "%s hook %s: %s (%s)\n", c.env.now().UTC().Format(time.RFC3339), kind, reason, category)
	f.Close()
	c.rotateHookLog(dir)
}
