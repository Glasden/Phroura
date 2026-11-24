package helper

import (
	"context"
	"os"
	"path"
	"regexp"
	"strconv"
	"strings"

	"phroura/internal/proto"
)

var pathLocation = regexp.MustCompile(`^(.*?)(?::([0-9]+)(?::([0-9]+))?|\(([0-9]+),([0-9]+)\)|#L([0-9]+)(?:-L?[0-9]+)?)$`)

func (s *serveState) resolvePath(ctx context.Context, p proto.PathResolveParams) proto.PathResolveResult {
	text := p.Text
	line, col := 0, 0
	if m := pathLocation.FindStringSubmatch(text); m != nil {
		text = m[1]
		for _, index := range []int{2, 4, 6} {
			if m[index] != "" {
				line, _ = strconv.Atoi(m[index])
				break
			}
		}
		for _, index := range []int{3, 5} {
			if m[index] != "" {
				col, _ = strconv.Atoi(m[index])
				break
			}
		}
	}
	var bases []string
	if path.IsAbs(text) {
		bases = []string{"/"}
	} else if text == "~" || strings.HasPrefix(text, "~/") {
		home, err := s.cli.env.homeDir()
		if err != nil {
			return proto.PathResolveResult{}
		}
		text = path.Join(home, strings.TrimPrefix(text, "~"))
		bases = []string{"/"}
	} else {
		if p.Pane != nil {
			// Query just the selected pane; no other pane's cwd can become a fallback.
			sep := proto.NewTmuxSep()
			out, err := s.tmux.run(ctx, "display-message", "-p", "-t", *p.Pane, "#{pane_current_path}"+sep+"#{pane_pid}")
			if err == nil {
				fields := strings.Split(strings.TrimSuffix(proto.TmuxPrinted(string(out), sep), "\n"), sep)
				if len(fields) == 2 && path.IsAbs(fields[0]) {
					bases = append(bases, fields[0])
					pid, _ := strconv.Atoi(fields[1])
					if agent := scanProcesses(ctx, s.cli.env.ProcRoot).agent(pid); agent != nil {
						if cwd, err := os.Readlink(path.Join(s.cli.env.ProcRoot, strconv.Itoa(agent.PID), "cwd")); err == nil && path.IsAbs(cwd) {
							bases = append(bases, cwd)
						}
					}
					if root := findGitRoot(fields[0]); root != "" {
						bases = append(bases, root)
					}
				}
			}
		}
		if p.CWD != nil {
			bases = append(bases, *p.CWD)
		}
	}
	for _, base := range bases {
		names := []string{text}
		if strings.HasPrefix(text, "a/") || strings.HasPrefix(text, "b/") {
			names = append(names, text[2:])
		}
		for _, name := range names {
			candidate := path.Clean(name)
			if !path.IsAbs(candidate) {
				candidate = path.Join(base, candidate)
			}
			info, err := os.Stat(candidate)
			if err != nil {
				continue
			}
			kind := "file"
			if info.IsDir() {
				kind = "dir"
			} else if !info.Mode().IsRegular() {
				continue
			}
			return proto.PathResolveResult{Path: &candidate, Line: line, Column: col, Kind: kind}
		}
	}
	return proto.PathResolveResult{}
}

func findGitRoot(dir string) string {
	for path.IsAbs(dir) {
		if isGitMarker(path.Join(dir, ".git")) {
			return dir
		}
		parent := path.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return ""
}

// isGitMarker accepts any .git that is not a directory (the gitfile of a
// linked worktree or submodule), but a directory only when it has HEAD. Git
// skips other .git directories and keeps looking upward; Claude Code's
// sandbox leaves empty ones in writable directories such as /tmp.
func isGitMarker(dotgit string) bool {
	info, err := os.Lstat(dotgit)
	if err != nil {
		return false
	}
	if !info.IsDir() {
		return true
	}
	_, err = os.Lstat(path.Join(dotgit, "HEAD"))
	return err == nil
}
