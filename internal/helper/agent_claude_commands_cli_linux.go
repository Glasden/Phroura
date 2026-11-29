package helper

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"phroura/internal/proto"
)

func (c *cli) keepCommandsReport(ctx context.Context, sessionID string, commands []reportedCommand) {
	if c.env.Getuid == nil {
		return
	}
	pid := reporterPID(c.env)
	if pid == 0 {
		return
	}
	start := processStartTicks(c.env, path.Join(c.env.ProcRoot, strconv.Itoa(pid)), pid)
	if start == "" || !c.safeCommandsSessionID(sessionID) {
		return
	}
	record := commandsRecord{pid, start, proto.UsageTime(c.env.now()), commands}
	var data bytes.Buffer
	encoder := json.NewEncoder(&data)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(record); err != nil || data.Len() > maxClaudeCommandsFile {
		return
	}
	dir, err := c.openReportCache("commands")
	if err != nil {
		c.writeHookLog(proto.AgentClaude, "commands failed", "cache")
		return
	}
	defer dir.Close()
	unlock, err := lockHookStates(ctx, dir)
	if err != nil {
		return
	}
	defer unlock()
	f, err := dir.open(sessionID)
	if err == nil {
		old, readErr := readCommandsRecord(f)
		f.Close()
		if readErr == nil && old.PID == pid && old.ProcStart == start && slices.Equal(old.Commands, commands) {
			return
		}
	} else if !os.IsNotExist(err) {
		return
	}
	if ctx.Err() == nil && c.safeCommandsSessionID(sessionID) {
		if err := writeCommandsRecord(dir, sessionID, data.Bytes()); err != nil {
			c.writeHookLog(proto.AgentClaude, "commands failed", "cache")
		}
	}
}

func writeCommandsRecord(dir *statuslineCache, name string, data []byte) error {
	f, err := os.CreateTemp(fdPath(dir.File), ".commands-*")
	if err != nil {
		return err
	}
	temp := path.Base(f.Name())
	defer syscall.Unlinkat(int(dir.Fd()), temp)
	defer f.Close()
	if err := f.Chmod(0600); err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	current, err := dir.open(name)
	if err == nil {
		current.Close()
	} else if !os.IsNotExist(err) {
		return err
	}
	return syscall.Renameat(int(dir.Fd()), temp, int(dir.Fd()), name)
}

// It is normal for there to be no token yet. A token that exists but cannot
// be read does not establish that the session ID is safe to use as a filename.
func (c *cli) safeCommandsSessionID(sessionID string) bool {
	sock, err := socketPath(c.env)
	if err != nil {
		return false
	}
	token, err := readToken(tokenPath(sock))
	return errors.Is(err, errNotConnected) || err == nil && !strings.Contains(strings.ToLower(sessionID), strings.ToLower(token))
}

func tryLockCommandsDirectory(dir *os.File) (func(), bool) {
	return flockHookStates(&statuslineCache{File: dir})
}
