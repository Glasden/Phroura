//go:build unix

package helper

import "syscall"

const spawnNoFollow = syscall.O_NOFOLLOW | syscall.O_NONBLOCK
