//go:build !linux

package helper

import (
	"os/exec"
	"time"
)

func gitSession(cmd *exec.Cmd) bool               { return false }
func gitSessionPids(sid int) []int                { return nil }
func gitSignalSession(sid int, force bool)        {}
func gitStopSession(sid int, grace time.Duration) {}
