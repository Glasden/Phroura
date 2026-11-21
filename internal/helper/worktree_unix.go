//go:build unix

package helper

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

func worktreeRmdir(absPath string) error {
	return syscall.Rmdir(absPath)
}

func worktreeFdExecDir(f *os.File, fallback string) string {
	if f == nil {
		return fallback
	}
	p := fmt.Sprintf("/proc/%d/fd/%d", os.Getpid(), f.Fd())
	if info, err := os.Stat(p); err == nil && info.IsDir() {
		return p
	}
	return fallback
}

func worktreeVerifyFdPath(f *os.File, want string) error {
	if f == nil {
		return errors.New("nil directory handle")
	}
	fdLink := fmt.Sprintf("/proc/%d/fd/%d", os.Getpid(), f.Fd())
	got, err := os.Readlink(fdLink)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, os.ErrPermission) {
			return nil
		}
		return err
	}
	if got != want {
		return errors.New("managed worktrees directory moved during operation")
	}
	return nil
}
