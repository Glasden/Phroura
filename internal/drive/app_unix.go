//go:build unix

package drive

import (
	"os"
	"syscall"
)

func closeProcess(process *os.Process) error { return process.Signal(syscall.SIGTERM) }
