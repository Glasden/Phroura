package helper

import (
	"fmt"
	"os"
	"path"
	"syscall"
	"time"
)

func (s *serveState) logDirectory(create bool) (*os.File, error) {
	home, err := s.cli.env.homeDir()
	if err != nil {
		return nil, err
	}
	parent, err := openDirectory(home)
	if err != nil {
		return nil, err
	}
	defer parent.Close()
	uid := 0
	if s.cli.env.Getuid != nil {
		uid = s.cli.env.Getuid()
	}
	base, err := privateDir(int(parent.Fd()), ".phroura", uid, create)
	if err != nil {
		return nil, err
	}
	defer base.Close()
	return privateDir(int(base.Fd()), "logs", uid, create)
}
func (s *serveState) openServeLog(dir *os.File, create bool) (*os.File, error) {
	flags := syscall.O_WRONLY | syscall.O_NOFOLLOW | syscall.O_NONBLOCK | syscall.O_APPEND | syscall.O_CLOEXEC
	if create {
		flags |= syscall.O_CREAT
	}
	fd, err := syscall.Openat(int(dir.Fd()), "serve.log", flags, 0600)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), "serve.log")
	var stat syscall.Stat_t
	uid := 0
	if s.cli.env.Getuid != nil {
		uid = s.cli.env.Getuid()
	}
	if err = syscall.Fstat(fd, &stat); err != nil || stat.Mode&syscall.S_IFMT != syscall.S_IFREG || stat.Mode&07777 != 0600 || stat.Uid != uint32(uid) {
		f.Close()
		return nil, os.ErrPermission
	}
	return f, nil
}
func (s *serveState) rotateLogAt(dir *os.File) {
	f, err := s.openServeLog(dir, false)
	if err != nil {
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.Size() <= maxServeLogSize {
		return
	}
	current, err := os.Lstat(path.Join(fdPath(dir), "serve.log"))
	if err != nil || !os.SameFile(info, current) {
		return
	}
	if backup, err := os.Lstat(path.Join(fdPath(dir), "serve.log.1")); err == nil && !backup.Mode().IsRegular() {
		return
	}
	syscall.Renameat(int(dir.Fd()), "serve.log", int(dir.Fd()), "serve.log.1")
}
func (s *serveState) writeServeLog(message string) {
	dir, err := s.logDirectory(true)
	if err != nil {
		return
	}
	defer dir.Close()
	s.rotateLogAt(dir)
	f, err := s.openServeLog(dir, true)
	if err != nil {
		return
	}
	fmt.Fprintf(f, "%s %s\n", s.cli.env.now().UTC().Format(time.RFC3339), message)
	f.Close()
	s.rotateLogAt(dir)
}
func (s *serveState) rotateServeLog() {
	dir, err := s.logDirectory(false)
	if err != nil {
		return
	}
	defer dir.Close()
	s.rotateLogAt(dir)
}

func (s *serveState) logStandinSpawn(summary, decision, reason string) {
	s.logMu.Lock()
	defer s.logMu.Unlock()
	s.writeServeLog(fmt.Sprintf("agent spawn via=phone decision=%s outcome=%s%s", decision, reason, summary))
}
