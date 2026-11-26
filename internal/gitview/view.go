// Package gitview provides a temporary Git directory for serve's read commands.
package gitview

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path"
	"strconv"
	"strings"
	"time"
)

var (
	ErrPartialClone = errors.New("partial clone")
	ErrFilterLookup = errors.New("git filter lookup failed")
	ErrFilterName   = errors.New("git filter cannot be disabled")
	errOutputLimit  = errors.New("git output exceeds limit")
	errView         = errors.New("git configuration view failed")
)

type View struct {
	dir, gitDir, workTree, objects string
	tempPathPrefix                 string
	flags                          []string
}

func (v *View) Environment(env []string) []string {
	return append(env, "GIT_DIR="+v.gitDir, "GIT_WORK_TREE="+v.workTree, "GIT_OBJECT_DIRECTORY="+v.objects)
}

func (v *View) ReadFlags() []string {
	return v.flags
}

// IsTemporaryPath recognizes serve's view directories when the work tree
// contains the view root, for example when HOME is itself a repository.
func (v *View) IsTemporaryPath(name string) bool {
	return v != nil && v.tempPathPrefix != "" && strings.HasPrefix(name, v.tempPathPrefix)
}

func (v *View) Close() {
	_ = os.RemoveAll(v.dir)
}

func run(ctx context.Context, executable, workTree string, env []string, args ...string) ([]byte, error) {
	flags := []string{"--no-pager", "--no-optional-locks", "-c", "core.fsmonitor=false", "-C", workTree}
	cmd := exec.CommandContext(ctx, executable, append(flags, args...)...)
	cmd.Env = env
	cmd.WaitDelay = 100 * time.Millisecond
	cmd.Stderr = io.Discard
	output := configOutput{limit: 16 << 20}
	cmd.Stdout = &output
	err := cmd.Run()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if output.exceeded {
		return nil, errOutputLimit
	}
	return output.buf.Bytes(), err
}

type configOutput struct {
	buf      bytes.Buffer
	limit    int
	exceeded bool
}

func (b *configOutput) Write(p []byte) (int, error) {
	if len(p) > b.limit-b.buf.Len() {
		b.exceeded = true
		return 0, errOutputLimit
	}
	return b.buf.Write(p)
}

// Open snapshots repository configuration and HEAD for an already resolved work tree.
// env is the caller's Git read environment, with ambient GIT_* overrides removed.
func Open(ctx context.Context, executable, workTree, root string, env []string) (_ *View, err error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if !path.IsAbs(root) || !path.IsAbs(workTree) {
		return nil, errView
	}
	root, ok := validatedRoot(root, true)
	if !ok {
		return nil, errView
	}
	realTree, err := realDirectory(workTree)
	if err != nil {
		return nil, errView
	}
	dir, err := os.MkdirTemp(root, "view-"+bootID()+"-"+strconv.FormatUint(pidNamespace(), 10)+"-"+strconv.Itoa(os.Getpid())+"-")
	if err != nil {
		return nil, errView
	}
	v := &View{dir: dir, workTree: workTree}
	workTreePrefix := strings.TrimSuffix(realTree, "/") + "/"
	if relative, inside := strings.CutPrefix(root+"/", workTreePrefix); inside {
		v.tempPathPrefix = relative + "view-"
	}
	defer func() {
		if err != nil {
			v.Close()
		}
	}()

	layout, err := run(ctx, executable, workTree, env, "rev-parse", "--absolute-git-dir", "--git-common-dir")
	if err != nil {
		return nil, layoutError(ctx)
	}
	gitDir, commonDir, ok := parseLayout(layout, workTree)
	if !ok {
		return nil, errView
	}
	local, err := run(ctx, executable, workTree, env, "config", "--local", "--includes", "--list", "-z")
	if err != nil {
		return nil, layoutError(ctx)
	}
	config, worktreeConfig, err := filterConfig(local)
	if err != nil {
		return nil, err
	}
	if worktreeConfig {
		// The extension is shared, but individual worktrees need not have
		// a config file. Git reports an error for an explicit read of a missing layer.
		_, statErr := os.Lstat(path.Join(gitDir, "config.worktree"))
		switch {
		case errors.Is(statErr, os.ErrNotExist):
		case statErr != nil:
			return nil, errView
		default:
			layer, err := run(ctx, executable, workTree, env, "config", "--worktree", "--includes", "--list", "-z")
			if err != nil {
				return nil, layoutError(ctx)
			}
			wtConfig, _, err := filterConfig(layer)
			if err != nil {
				return nil, err
			}
			config = append(config, wtConfig...)
		}
	}

	common := path.Join(dir, "common")
	if err := mirror(ctx, commonDir, common); err != nil {
		return nil, err
	}
	if err := writeNewFile(path.Join(common, "config"), config); err != nil {
		return nil, errView
	}
	v.gitDir, v.objects = common, path.Join(commonDir, "objects")
	if gitDir != commonDir {
		v.gitDir = path.Join(dir, "wt")
		if err := mirror(ctx, gitDir, v.gitDir); err != nil {
			return nil, err
		}
		if err := writeNewFile(path.Join(v.gitDir, "commondir"), []byte(common+"\n")); err != nil {
			return nil, errView
		}
	}
	v.flags, err = filterFlags(ctx, executable, workTree, v.Environment(env))
	if err != nil {
		return nil, err
	}
	return v, nil
}

func layoutError(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return errView
}

func parseLayout(out []byte, workTree string) (gitDir, commonDir string, ok bool) {
	layout := strings.TrimSuffix(string(out), "\n")
	// Paths can contain newlines. Git reports the git dir as absolute and
	// the common dir relative to -C or absolute. Check both directory names.
	for i, c := range layout {
		if c != '\n' {
			continue
		}
		gitPath, commonPath := layout[:i], layout[i+1:]
		if !path.IsAbs(gitPath) || commonPath == "" {
			continue
		}
		if !path.IsAbs(commonPath) {
			commonPath = path.Join(workTree, commonPath)
		}
		gitInfo, gitErr := os.Stat(gitPath)
		commonInfo, commonErr := os.Stat(commonPath)
		if gitErr == nil && commonErr == nil && gitInfo.IsDir() && commonInfo.IsDir() {
			if ok {
				return "", "", false
			}
			gitDir, commonDir, ok = path.Clean(gitPath), path.Clean(commonPath), true
		}
	}
	return gitDir, commonDir, ok
}

func mirror(ctx context.Context, src, dst string) error {
	if err := os.Mkdir(dst, 0700); err != nil {
		return errView
	}
	entries, err := os.ReadDir(src)
	if err != nil {
		return errView
	}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		name := entry.Name()
		if strings.EqualFold(name, "config") || strings.EqualFold(name, "config.worktree") ||
			strings.EqualFold(name, "HEAD") || strings.EqualFold(name, "commondir") {
			continue
		}
		if err := os.Symlink(path.Join(src, name), path.Join(dst, name)); err != nil {
			return errView
		}
	}
	content, err := readHEAD(path.Join(src, "HEAD"))
	if err != nil {
		return errView
	}
	if err := writeNewFile(path.Join(dst, "HEAD"), content); err != nil {
		return errView
	}
	return nil
}

// readHEAD reads a bounded Git HEAD from a regular file or a legacy ref symlink.
func readHEAD(name string) ([]byte, error) {
	const maxHEAD = 4096
	// Git also recognizes the older symlink form of a symbolic HEAD.
	// Preserve the reference itself, including when the branch is unborn.
	if target, err := os.Readlink(name); err == nil {
		if !strings.HasPrefix(target, "refs/") || strings.ContainsAny(target, "\r\n") || len(target) > maxHEAD-6 {
			return nil, errView
		}
		return []byte("ref: " + target + "\n"), nil
	}
	head, err := openHEAD(name)
	if err != nil {
		return nil, errView
	}
	defer head.Close()
	if info, err := head.Stat(); err != nil || !info.Mode().IsRegular() {
		return nil, errView
	}
	content, err := io.ReadAll(io.LimitReader(head, maxHEAD+1))
	if err != nil || len(content) > maxHEAD {
		return nil, errView
	}
	return content, nil
}

func filterFlags(ctx context.Context, executable, workTree string, env []string) ([]string, error) {
	out, err := run(ctx, executable, workTree, env, "config", "-z", "--get-regexp", `^(filter\.|extensions\.partialclone$|remote\..*\.promisor$)`)
	var exit *exec.ExitError
	if err != nil && (!errors.As(err, &exit) || exit.ExitCode() != 1) {
		return nil, ErrFilterLookup
	}
	var flags []string
	badFilterName := false
	seen := map[string]bool{}
	for record := range strings.SplitSeq(string(out), "\x00") {
		key, value, hasValue := strings.Cut(record, "\n")
		if partialClone(key, value, hasValue) {
			return nil, ErrPartialClone
		}
		name, _, ok := splitSubsection(key, "filter")
		if !ok || seen[name] {
			continue
		}
		if strings.Contains(name, "=") {
			badFilterName = true
			continue
		}
		seen[name] = true
		for _, setting := range []string{"clean=", "smudge=", "process=", "required=false"} {
			flags = append(flags, "-c", "filter."+name+"."+setting)
		}
	}
	if badFilterName {
		return nil, ErrFilterName
	}
	return flags, nil
}

// validatedRoot checks the three serve-owned directories below HOME.
func validatedRoot(root string, create bool) (string, bool) {
	root = path.Clean(root)
	const suffix = "/.phroura/run/gitview"
	home, ok := strings.CutSuffix(root, suffix)
	if !ok || !path.IsAbs(root) {
		return "", false
	}
	dir, err := realDirectory(cmp.Or(home, "/"))
	if err != nil {
		return "", false
	}
	for _, part := range []string{".phroura", "run", "gitview"} {
		dir = path.Join(dir, part)
		info, err := os.Lstat(dir)
		if create && errors.Is(err, os.ErrNotExist) {
			if err = os.Mkdir(dir, 0700); err != nil && !errors.Is(err, os.ErrExist) {
				return "", false
			}
			info, err = os.Lstat(dir)
		}
		if err != nil || !info.IsDir() || !ownedByCurrentUser(info) || (part == "gitview" && info.Mode().Perm() != 0700) {
			return "", false
		}
	}
	real, err := realDirectory(dir)
	return dir, err == nil && real == dir
}

func validBootID(id string) bool {
	return len(id) == 32 && strings.Trim(id, "0123456789abcdef") == ""
}

func viewProcess(name string) (boot string, namespace uint64, pid int, ok bool) {
	parts := strings.SplitN(name, "-", 5)
	if len(parts) != 5 || parts[0] != "view" || !validBootID(parts[1]) || parts[4] == "" {
		return "", 0, 0, false
	}
	namespace, nsErr := strconv.ParseUint(parts[2], 10, 64)
	process, pidErr := strconv.ParseInt(parts[3], 10, 32)
	return parts[1], namespace, int(process), nsErr == nil && pidErr == nil && process > 0
}

// Clean removes abandoned entries without following symlinks.
func Clean(root string, now time.Time) {
	root, ok := validatedRoot(root, false)
	if !ok {
		return
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	cutoff := now.Add(-24 * time.Hour)
	currentBoot, currentNS, currentPID := bootID(), pidNamespace(), os.Getpid()
	for _, entry := range entries {
		name := path.Join(root, entry.Name())
		info, err := os.Lstat(name)
		if err != nil {
			continue
		}
		if info.ModTime().Before(cutoff) {
			_ = os.RemoveAll(name)
			continue
		}
		boot, ns, pid, ok := viewProcess(entry.Name())
		if ok && boot == currentBoot && currentNS != 0 && ns == currentNS && pid != currentPID && processGone(pid) {
			_ = os.RemoveAll(name)
		}
	}
}
