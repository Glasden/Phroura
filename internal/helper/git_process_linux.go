//go:build linux

package helper

import (
	"bytes"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func gitSession(cmd *exec.Cmd) bool {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return true
}

// Shell job control can create several process groups. Session IDs, unlike
// group IDs, still identify all of those children. Zombies need no signal.
func gitSessionPids(sid int) []int {
	entries, _ := os.ReadDir("/proc")
	var pids []int
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil {
			continue
		}
		b, err := os.ReadFile("/proc/" + entry.Name() + "/stat")
		if err != nil {
			continue
		}
		i := bytes.LastIndexByte(b, ')')
		if i < 0 {
			continue
		}
		fields := strings.Fields(string(b[i+1:]))
		if len(fields) > 3 && fields[0] != "Z" && fields[3] == strconv.Itoa(sid) {
			pids = append(pids, pid)
		}
	}
	return pids
}
func gitSignalSession(sid int, force bool) {
	signal := syscall.SIGTERM
	if force {
		signal = syscall.SIGKILL
	}
	for _, pid := range gitSessionPids(sid) {
		_ = syscall.Kill(pid, signal)
	}
}
func gitStopSession(sid int, grace time.Duration) {
	gitSignalSession(sid, false)
	timer := time.NewTimer(grace)
	defer timer.Stop()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		if len(gitSessionPids(sid)) == 0 {
			return
		}
		select {
		case <-timer.C:
			gitSignalSession(sid, true)
			return
		case <-ticker.C:
		}
	}
}
