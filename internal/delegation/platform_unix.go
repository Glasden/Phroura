//go:build unix

package delegation

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

func lockFile(f *os.File, exclusive bool) error {
	flag := syscall.LOCK_SH
	if exclusive {
		flag = syscall.LOCK_EX
	}
	return syscall.Flock(int(f.Fd()), flag|syscall.LOCK_NB)
}
func lockBusy(err error) bool {
	return errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN)
}
func exclusiveLeaseHeld(f *os.File) bool { return lockBusy(lockFile(f, false)) }
func configureProcess(cmd *exec.Cmd) error {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	return nil
}
func killProcessGroup(cmd *exec.Cmd) {
	if cmd.Process != nil {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
}

// Nonblocking avoids waiting on a replacement FIFO. os.Root.OpenFile resolves
// symlinks within the root even with O_NOFOLLOW; readRootContent uses SameFile
// to check the final component against the preceding Lstat.
func openFactsFile(root *os.Root, filename string) (*os.File, error) {
	return root.OpenFile(filename, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
}
