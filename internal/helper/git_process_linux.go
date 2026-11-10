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

// gitProcessSession reads pid's session and process group from /proc; a
// zombie, which needs no signal, or a process gone is not live.
func gitProcessSession(pid int) (sid, pgid int, live bool) {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return
	}
	i := bytes.LastIndexByte(b, ')')
	if i < 0 {
		return
	}
	fields := strings.Fields(string(b[i+1:]))
	if len(fields) <= 3 || fields[0] == "Z" {
		return
	}
	pgid, groupErr := strconv.Atoi(fields[2])
	sid, sessionErr := strconv.Atoi(fields[3])
	return sid, pgid, groupErr == nil && sessionErr == nil
}

// Shell job control can create several process groups. Session IDs, unlike
// group IDs, still identify all of those children.
func gitSessionPids(sid int) []int {
	entries, _ := os.ReadDir("/proc")
	var pids []int
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil {
			continue
		}
		if session, _, live := gitProcessSession(pid); live && session == sid {
			pids = append(pids, pid)
		}
	}
	return pids
}
func gitSignalSession(sid int, force bool) {
	if sid <= 0 {
		return
	}
	signal := syscall.SIGTERM
	if force {
		signal = syscall.SIGKILL
	}
	pids := gitSessionPids(sid)
	if len(pids) == 0 {
		// Nothing holds the number any more: a group of that ID now would
		// be another's.
		return
	}
	// While the session has a member, its number is in use, so the group
	// of that ID is still the session's first. Signalled as a group, it
	// takes the children forked during delivery too.
	_ = syscall.Kill(-sid, signal)
	for _, pid := range pids {
		p, err := os.FindProcess(pid)
		if err != nil {
			continue
		}
		// FindProcess pins identity with a pidfd on supported Linux kernels.
		// Recheck membership after acquiring it so a reused PID cannot escape
		// the session check and receive a signal meant for the original process.
		if session, group, live := gitProcessSession(pid); live && session == sid && group != sid {
			_ = p.Signal(signal)
		}
		_ = p.Release()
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
			// A different process group may fork between the scan and SIGKILL.
			// Keep scanning after escalation, bounded even for hostile hooks.
			deadline := time.Now().Add(time.Second)
			for {
				gitSignalSession(sid, true)
				if len(gitSessionPids(sid)) == 0 || !time.Now().Before(deadline) {
					return
				}
				<-ticker.C
			}
		case <-ticker.C:
		}
	}
}
