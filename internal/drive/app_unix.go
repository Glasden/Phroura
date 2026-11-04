//go:build unix

package drive

import (
	"os"
	"syscall"
)

func closeProcess(process *os.Process) error { return process.Signal(syscall.SIGTERM) }

// WindowHasOwnIcon is for the scenarios on Windows; there is no such icon here.
func (a *App) WindowHasOwnIcon() bool { return false }
