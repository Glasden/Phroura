//go:build unix

package helper

import "syscall"

func worktreeRmdir(absPath string) error {
	return syscall.Rmdir(absPath)
}
