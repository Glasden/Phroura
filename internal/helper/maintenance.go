package helper

import (
	"context"
	"errors"
	"os"
	"strings"
	"time"

	"phroura/internal/proto"
)

const maxServeLogSize = 5 * 1024 * 1024

// Messages are literals owned by helper; never pass remote text or errors here.
func (s *serveState) diagnostic(message string) {
	s.logMu.Lock()
	defer s.logMu.Unlock()
	s.cli.stderr.printf("phroura: %s\n", message)
	s.writeServeLog(message)
}
func (s *serveState) cleanup(ctx context.Context) {
	s.cleanupChatLocks(ctx, time.Now())
	readHookStates(ctx, s.cli.env)
	s.secretMu.Lock()
	var sessions map[string]bool
	// Authentication/permission errors are not evidence that sessions vanished.
	// The regular tmux snapshot also treats generic connection errors as empty,
	// which is too permissive for destructive cleanup.
	sep := proto.NewTmuxSep()
	out, err := s.tmux.query(ctx, "list-sessions", "-F", "#{session_name}"+sep)
	if err == nil {
		sessions = map[string]bool{}
		for _, line := range strings.Split(proto.TmuxPrinted(string(out), sep), "\n") {
			if name := strings.TrimSuffix(line, sep); name != "" {
				sessions[name] = true
			}
		}
	} else if ctx.Err() == nil && !errors.Is(err, context.DeadlineExceeded) && !errors.Is(err, context.Canceled) && (strings.Contains(string(out), "no server running") || strings.Contains(string(out), "error connecting to") && (strings.Contains(string(out), "(No such file or directory)") || strings.Contains(string(out), "(Connection refused)"))) {
		sessions = map[string]bool{}
	}
	if ctx.Err() != nil {
		s.secretMu.Unlock()
		return
	}
	s.cleanupSecretsLocked(sessions)
	s.secretMu.Unlock()
	home, err := s.cli.env.homeDir()
	if err != nil {
		return
	}
	// Root handles pin each traversed directory. Child replacements are checked
	// before opening, and an opened child never gets resolved by pathname again.
	root, err := os.OpenRoot(home)
	if err != nil {
		return
	}
	defer root.Close()
	base, err := openCleanupRoot(root, ".phroura")
	if err != nil {
		return
	}
	defer base.Close()
	for _, name := range []string{"uploads", "shots"} {
		dir, err := openCleanupRoot(base, name)
		if err != nil {
			continue
		}
		cleanupOldRoot(ctx, dir, s.cli.env.now().Add(-7*24*time.Hour))
		dir.Close()
	}
	s.cleanupShellOutput(ctx, base)
	s.cleanupStatusline(ctx, base)
	s.cleanupReportCache(ctx, base, "context")
	s.cleanupReportCache(ctx, base, "commands")
	s.cleanupReportCache(ctx, base, "usage")
	s.cleanupSpawn(ctx, base)
	s.logMu.Lock()
	s.rotateServeLog()
	s.logMu.Unlock()
}

// Statusline entries are flat; leave nested directories and all links alone.
func (s *serveState) cleanupStatusline(ctx context.Context, base *os.Root) {
	s.cleanupReportCache(ctx, base, "statusline")
}

func (s *serveState) cleanupReportCache(ctx context.Context, base *os.Root, kind string) {
	run, err := openCleanupRoot(base, "run")
	if err != nil {
		return
	}
	defer run.Close()
	root, err := openCleanupRoot(run, kind)
	if err != nil {
		return
	}
	defer root.Close()
	dir, err := root.Open(".")
	if err != nil {
		return
	}
	defer dir.Close()
	if kind == "commands" {
		unlock, busy := tryLockCommandsDirectory(dir)
		if busy {
			return
		}
		defer unlock()
	}
	cleanupOldFiles(ctx, root, dir, s.cli.env.now().Add(-7*24*time.Hour))
}

func (s *serveState) cleanupShellOutput(ctx context.Context, base *os.Root) {
	shell, err := openCleanupRoot(base, "shell")
	if err != nil {
		return
	}
	defer shell.Close()
	out, err := openCleanupRoot(shell, "out")
	if err != nil {
		return
	}
	defer out.Close()
	dir, err := out.Open(".")
	if err != nil {
		return
	}
	defer dir.Close()
	cleanupOldFiles(ctx, out, dir, s.cli.env.now().Add(-7*24*time.Hour))
}

func cleanupOldFiles(ctx context.Context, root *os.Root, dir *os.File, before time.Time) {
	entries, err := dir.ReadDir(-1)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if ctx.Err() != nil {
			return
		}
		info, err := root.Lstat(entry.Name())
		if err == nil && info.Mode().IsRegular() && info.ModTime().Before(before) {
			root.Remove(entry.Name())
		}
	}
}
func openCleanupRoot(parent *os.Root, name string) (*os.Root, error) {
	info, err := parent.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, errors.New("not a directory")
	}
	child, err := parent.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	opened, err := child.Stat(".")
	if err != nil || !os.SameFile(info, opened) {
		child.Close()
		return nil, errors.New("directory changed")
	}
	return child, nil
}
func cleanupOldRoot(ctx context.Context, root *os.Root, before time.Time) {
	if ctx.Err() != nil {
		return
	}
	dir, err := root.Open(".")
	if err != nil {
		return
	}
	entries, err := dir.ReadDir(-1)
	dir.Close()
	if err != nil {
		return
	}
	for _, entry := range entries {
		if ctx.Err() != nil {
			return
		}
		name := entry.Name()
		info, err := root.Lstat(name)
		if err != nil {
			continue
		}
		if info.IsDir() {
			child, err := openCleanupRoot(root, name)
			if err != nil {
				continue
			}
			cleanupOldRoot(ctx, child, before)
			child.Close()
			// Removing children changes the directory's mtime. Eligibility is based on
			// the mtime observed before this cleanup pass changed it.
			current, err := root.Lstat(name)
			if err == nil && os.SameFile(info, current) && info.ModTime().Before(before) {
				root.Remove(name)
			}
		} else if info.Mode().IsRegular() && info.ModTime().Before(before) {
			root.Remove(name)
		}
	}
}

func (s *serveState) updateClaudePlugin() {
	home, err := s.cli.env.homeDir()
	if err != nil {
		return
	}
	if err := updateClaudePlugin(home, false); err != nil && !os.IsNotExist(err) {
		s.diagnostic("plugin update failed")
	}
}
