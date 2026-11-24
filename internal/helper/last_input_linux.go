package helper

import (
	"context"
	"errors"
	"os"
	"path"
	"strconv"
	"strings"
	"syscall"
	"time"

	"phroura/internal/proto"
)

// The caller holds the pane's .lock throughout the action and this write.
func (s *serveState) recordChatInput(pid int) {
	_ = s.writePaneInput(context.Background(), pid, 0)
}

// Terminal input only needs the timestamp file's own lock.
func (s *serveState) recordTerminalInput(ctx context.Context, pid int) error {
	return s.writePaneInput(ctx, pid, 5)
}

func (s *serveState) writePaneInput(ctx context.Context, pid, retries int) error {
	dir, err := s.chatLockDir(true)
	if err != nil {
		return err
	}
	defer dir.Close()
	name := strconv.Itoa(pid) + ".input"
	for attempt := 0; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		input, err := openChatPaneLock(dir, name, true)
		if err == nil {
			defer input.Close()
			return input.recordClear(s.chatTime())
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EAGAIN) {
			return err
		}
		if attempt == retries {
			return nil
		}
		if err := s.waitChat(ctx, 10*time.Millisecond); err != nil {
			return err
		}
	}
}

func (s *serveState) lastChatInput(session proto.TmuxSession) time.Time {
	var latest time.Time
	dir, err := s.chatLockDir(false)
	if err != nil {
		return latest
	}
	defer dir.Close()
	for _, window := range session.Windows {
		for _, pane := range window.Panes {
			if pane.PID <= 0 {
				continue
			}
			file, err := openChatPaneLock(dir, strconv.Itoa(pane.PID)+".input", false)
			if err == nil {
				if at := file.lastClear(); at.After(latest) {
					latest = at
				}
				file.Close()
			}
		}
	}
	return latest
}

func (s *serveState) cleanupChatInputs(ctx context.Context, now time.Time) {
	if s.cli.env.ProcRoot == "" {
		return
	}
	dir, err := s.chatLockDir(false)
	if err != nil {
		return
	}
	defer dir.Close()
	names, err := dir.Readdirnames(-1)
	if err != nil {
		return
	}
	for _, name := range names {
		if ctx.Err() != nil {
			return
		}
		digits, ok := strings.CutSuffix(name, ".input")
		if !ok {
			digits, ok = strings.CutSuffix(name, ".sent") // ADR-0098
		}
		pid, valid := chatReadyDecimal(digits)
		if !ok || !valid || pid <= 0 || strconv.Itoa(pid) != digits {
			continue
		}
		if _, err := os.Stat(path.Join(s.cli.env.ProcRoot, digits)); !os.IsNotExist(err) {
			continue
		}
		file, err := openChatPaneLock(dir, name, false)
		if err != nil {
			continue
		}
		if info, err := file.Stat(); err == nil && now.Sub(info.ModTime()) > time.Hour && chatLockCurrent(dir, name, int(file.Fd())) {
			_ = syscall.Unlinkat(int(dir.Fd()), name)
		}
		file.Close()
	}
}
