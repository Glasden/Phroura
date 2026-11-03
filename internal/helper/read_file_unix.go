//go:build unix

package helper

import (
	"os"
	"syscall"
)

// Nonblocking open also covers replacement with a FIFO after the precheck.
// It does not change reads from ordinary files or procfs regular files.
const readFileFlags = os.O_RDONLY | syscall.O_NONBLOCK
