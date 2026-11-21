package helper

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"phroura/internal/proto"
)

const managedWorktreeRelDir = ".phroura/worktrees"

type managedWorktreeRepo struct {
	g           gitRunner
	currentRoot string
	mainRoot    string
	commonDir   string
	worktrees   []proto.GitWorktree
}

type worktreeConflictError struct {
	reason string
	msg    string
}

func (e *worktreeConflictError) Error() string { return e.msg }

type worktreeCreateOptions struct {
	Name           string
	Branch         string
	Base           string
	Detach         bool
	Reuse          bool
	PickFreeBranch bool
	CustomExec     func(repoDir string, argv []string) error
}

type worktreeCreateResult struct {
	Path          string `json:"path"`
	Branch        string `json:"branch,omitempty"`
	Head          string `json:"head,omitempty"`
	Reused        bool   `json:"reused"`
	CreatedBranch bool   `json:"-"`
}

type worktreeRemoveOptions struct {
	Force               bool
	DeleteBranch        bool
	IgnoreSessions      bool
	AllowRelative       bool
	ExpectedBranch      string
	ExpectedHead        string
	CheckExpectedBranch bool
	RollbackBaseHead    string
	Tmux                *tmuxRunner
	CustomExec          func(repoDir string, argv []string) error
	BranchExec          func(repoDir string, argv []string) error
}

type worktreeDefaultRef struct {
	display   string
	fullRef   string
	shortName string
	isRemote  bool
}

type worktreeRemoveResult struct {
	Path          string `json:"path"`
	Branch        string `json:"branch,omitempty"`
	BranchDeleted bool   `json:"branchDeleted"`
	Warning       string `json:"warning,omitempty"`
}

type worktreeListItem struct {
	Path       string   `json:"path"`
	Branch     string   `json:"branch"`
	Head       *string  `json:"head"`
	Main       bool     `json:"main"`
	Changes    *int     `json:"changes"`
	Upstream   string   `json:"upstream,omitempty"`
	Ahead      *int     `json:"ahead,omitempty"`
	Behind     *int     `json:"behind,omitempty"`
	Base       string   `json:"base,omitempty"`
	BaseAhead  *int     `json:"baseAhead,omitempty"`
	BaseBehind *int     `json:"baseBehind,omitempty"`
	Sessions   []string `json:"sessions,omitempty"`
}

type worktreeListResult struct {
	Current       string             `json:"current"`
	Main          string             `json:"main"`
	DefaultBranch string             `json:"defaultBranch,omitempty"`
	Worktrees     []worktreeListItem `json:"worktrees"`
}

func sameWorktreePath(a, b string) bool {
	ca, cb := path.Clean(a), path.Clean(b)
	if ca == cb {
		return true
	}
	ra, ea := spawnRealDir(ca)
	rb, eb := spawnRealDir(cb)
	return ea == nil && eb == nil && ra == rb
}

func canonicalWorktreePath(dir string) string {
	dir = path.Clean(dir)
	if real, err := spawnRealDir(dir); err == nil {
		return real
	}
	return dir
}

func resolveWorktreeRepo(ctx context.Context, env Env, dir string) (managedWorktreeRepo, error) {
	if !path.IsAbs(dir) {
		return managedWorktreeRepo{}, proto.Errorf(proto.CodeInvalidParams, "working directory must be an absolute path")
	}
	g, err := newGitRunner(env, path.Clean(dir))
	if err != nil {
		return managedWorktreeRepo{}, err
	}
	currentRoot, err := g.root(ctx)
	if err != nil {
		return managedWorktreeRepo{}, err
	}
	g.repo = currentRoot
	g, err = g.withoutFilters(ctx)
	if err != nil {
		return managedWorktreeRepo{}, err
	}
	commonOut, err := g.run(ctx, "rev-parse", "--git-common-dir")
	if err != nil {
		return managedWorktreeRepo{}, proto.Errorf(proto.CodeInternalError, "git common directory lookup failed")
	}
	commonDir := strings.TrimSuffix(string(commonOut), "\n")
	if !path.IsAbs(commonDir) {
		commonDir = path.Join(currentRoot, commonDir)
	}
	commonDir = canonicalWorktreePath(commonDir)
	out, err := g.run(ctx, "worktree", "list", "--porcelain", "-z")
	if err != nil && ctx.Err() == nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			out, err = g.run(ctx, "worktree", "list", "--porcelain")
		}
	}
	if err != nil || ctx.Err() != nil {
		return managedWorktreeRepo{}, proto.Errorf(proto.CodeInternalError, "git worktree listing failed")
	}
	worktrees, _ := parseGitWorktreesLimit(out, 0)
	mainRoot := ""
	for _, w := range worktrees {
		if w.Main {
			mainRoot = w.Path
			break
		}
	}
	if mainRoot == "" {
		return managedWorktreeRepo{}, proto.Errorf(proto.CodeUnsupported, "bare repository does not support managed worktrees")
	}
	if mainRoot != currentRoot {
		if mainG, err := g.forWorktree(ctx, mainRoot); err == nil {
			g = mainG
		} else {
			g.repo = mainRoot
		}
	}
	return managedWorktreeRepo{
		g:           g,
		currentRoot: currentRoot,
		mainRoot:    mainRoot,
		commonDir:   commonDir,
		worktrees:   worktrees,
	}, nil
}

var worktreeExcludeMu sync.Mutex

func trimGitignoreTrailingSpaces(s string) string {
	for len(s) > 0 && s[len(s)-1] == ' ' {
		bs := 0
		for i := len(s) - 2; i >= 0 && s[i] == '\\'; i-- {
			bs++
		}
		if bs%2 == 1 {
			break
		}
		s = s[:len(s)-1]
	}
	return s
}

func gitExcludeNegatesPhroura(pattern string) bool {
	pat := strings.TrimPrefix(pattern, "/")
	pat = strings.TrimSuffix(pat, "/")
	if pat == "" {
		return false
	}
	if strings.Contains(pat, "**") || strings.HasPrefix(pat, ".phroura/") {
		return true
	}
	if !strings.Contains(pat, "/") {
		matched, err := path.Match(pat, ".phroura")
		return err != nil || matched
	}
	firstSeg, _, _ := strings.Cut(pat, "/")
	if firstSeg == ".phroura" {
		return true
	}
	matched, err := path.Match(firstSeg, ".phroura")
	return err != nil || matched
}

func gitExcludeIgnoresPhroura(content []byte) bool {
	excluded := false
	for _, raw := range strings.Split(string(content), "\n") {
		line := strings.TrimSuffix(raw, "\r")
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = trimGitignoreTrailingSpaces(line)
		if line == "" {
			continue
		}
		negated := false
		if strings.HasPrefix(line, "!") {
			negated = true
			line = line[1:]
		} else if strings.HasPrefix(line, `\#`) || strings.HasPrefix(line, `\!`) {
			line = line[1:]
		}
		if negated {
			if excluded && gitExcludeNegatesPhroura(line) {
				excluded = false
			}
			continue
		}
		switch line {
		case "/.phroura/", "/.phroura", ".phroura/", ".phroura":
			excluded = true
		}
	}
	return excluded
}

func acquireWorktreeExcludeLock(dirRoot *os.Root) (func(), error) {
	for range 200 {
		f, err := dirRoot.OpenFile("exclude.lock", os.O_WRONLY|os.O_CREATE|os.O_EXCL|spawnNoFollow, 0o600)
		if err == nil {
			_ = f.Close()
			return func() { _ = dirRoot.Remove("exclude.lock") }, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return nil, err
		}
		if info, statErr := dirRoot.Lstat("exclude.lock"); statErr == nil && time.Since(info.ModTime()) > 30*time.Second {
			_ = dirRoot.Remove("exclude.lock")
			continue
		}
		time.Sleep(10 * time.Millisecond)
	}
	return nil, errors.New("timed out waiting for git info/exclude lock")
}

// ensurePhrouraGitExclude idempotently adds /.phroura/ to <commonDir>/info/exclude
// without following symlinks or touching .gitignore (ADR-0091).
func ensurePhrouraGitExclude(commonDir string) error {
	if !path.IsAbs(commonDir) {
		return errors.New("common git directory must be absolute")
	}
	realCommon, err := spawnRealDir(commonDir)
	if err != nil {
		return err
	}
	commonRoot, err := os.OpenRoot(realCommon)
	if err != nil {
		return err
	}
	defer commonRoot.Close()

	infoStat, err := commonRoot.Lstat("info")
	if errors.Is(err, os.ErrNotExist) {
		if err := commonRoot.Mkdir("info", 0o755); err != nil {
			return err
		}
	} else if err != nil {
		return err
	} else if !infoStat.Mode().IsDir() || infoStat.Mode()&os.ModeSymlink != 0 {
		return errors.New("git info path is not a directory")
	}
	dirRoot, err := commonRoot.OpenRoot("info")
	if err != nil {
		return err
	}
	defer dirRoot.Close()

	worktreeExcludeMu.Lock()
	defer worktreeExcludeMu.Unlock()
	unlock, err := acquireWorktreeExcludeLock(dirRoot)
	if err != nil {
		return err
	}
	defer unlock()

	for range 4 {
		info, err := dirRoot.Lstat("exclude")
		if err == nil && (!info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0) {
			return errors.New("git info/exclude is not a regular file")
		} else if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		f, err := dirRoot.OpenFile("exclude", os.O_RDWR|os.O_APPEND|os.O_CREATE|spawnNoFollow, 0o644)
		if err != nil {
			return err
		}
		fInfo, statErr := f.Stat()
		if statErr != nil || !fInfo.Mode().IsRegular() || (info != nil && !os.SameFile(info, fInfo)) {
			f.Close()
			if info != nil && statErr == nil && fInfo.Mode().IsRegular() && !os.SameFile(info, fInfo) {
				continue
			}
			return errors.New("git info/exclude cannot be verified")
		}
		existing, err := io.ReadAll(io.NewSectionReader(f, 0, (1<<20)+1))
		if err != nil || len(existing) > 1<<20 {
			f.Close()
			return errors.New("git info/exclude cannot be read")
		}
		if gitExcludeIgnoresPhroura(existing) {
			f.Close()
			return nil
		}
		tailInfo, statErr := f.Stat()
		if statErr != nil || tailInfo.Size() > 1<<20 {
			f.Close()
			return errors.New("git info/exclude cannot be read")
		}
		if tailInfo.Size() > int64(len(existing)) {
			existing, err = io.ReadAll(io.NewSectionReader(f, 0, tailInfo.Size()+1))
			if err != nil || len(existing) > 1<<20 {
				f.Close()
				return errors.New("git info/exclude cannot be read")
			}
			if gitExcludeIgnoresPhroura(existing) {
				f.Close()
				return nil
			}
		}
		entry := "/.phroura/\n"
		if tailInfo.Size() > 0 {
			var last [1]byte
			if _, err := f.ReadAt(last[:], tailInfo.Size()-1); err != nil {
				f.Close()
				return err
			}
			if last[0] != '\n' {
				entry = "\n/.phroura/\n"
			}
		}
		_, writeErr := io.WriteString(f, entry)
		closeErr := f.Close()
		if writeErr != nil {
			return writeErr
		}
		if closeErr != nil {
			return closeErr
		}
		afterInfo, afterErr := dirRoot.Lstat("exclude")
		if afterErr == nil && os.SameFile(fInfo, afterInfo) {
			return nil
		}
	}
	return errors.New("git info/exclude changed concurrently")
}

func resolveWorktreeDefaultRef(ctx context.Context, g gitRunner) worktreeDefaultRef {
	remotes, err := g.run(ctx, "remote")
	if err == nil {
		names := strings.Fields(string(remotes))
		remote := ""
		for _, name := range names {
			if name == "origin" {
				remote = "origin"
				break
			}
		}
		if remote == "" && len(names) == 1 {
			remote = names[0]
		}
		if remote != "" {
			if out, e := g.run(ctx, "symbolic-ref", "-q", "refs/remotes/"+remote+"/HEAD"); e == nil {
				fullRef := strings.TrimSuffix(strings.TrimSuffix(string(out), "\n"), "\r")
				remotePrefix := "refs/remotes/" + remote + "/"
				if shortName, ok := strings.CutPrefix(fullRef, remotePrefix); ok && shortName != "" {
					if _, verifyErr := g.run(ctx, "show-ref", "--verify", "--quiet", fullRef); verifyErr == nil {
						return worktreeDefaultRef{
							display:   strings.TrimPrefix(fullRef, "refs/remotes/"),
							fullRef:   fullRef,
							shortName: shortName,
							isRemote:  true,
						}
					}
				}
			}
		}
	}
	for _, name := range []string{"main", "master"} {
		fullRef := "refs/heads/" + name
		if _, verifyErr := g.run(ctx, "show-ref", "--verify", "--quiet", fullRef); verifyErr == nil {
			return worktreeDefaultRef{
				display:   name,
				fullRef:   fullRef,
				shortName: name,
				isRemote:  false,
			}
		}
	}
	return worktreeDefaultRef{}
}

func worktreeBaseDivergence(ctx context.Context, g gitRunner, baseFullRef, head string) (ahead, behind *int) {
	if baseFullRef == "" || head == "" {
		return nil, nil
	}
	out, err := g.run(ctx, "rev-list", "--left-right", "--count", baseFullRef+"..."+head, "--")
	if err != nil {
		return nil, nil
	}
	fields := strings.Fields(string(out))
	if len(fields) != 2 {
		return nil, nil
	}
	b, err1 := strconv.Atoi(fields[0])
	a, err2 := strconv.Atoi(fields[1])
	if err1 != nil || err2 != nil {
		return nil, nil
	}
	return &a, &b
}

func worktreeUnmergedCommits(ctx context.Context, runner gitRunner, knownHead, defaultFullRef, mainHead, extraExclude string) (int, error) {
	resolvedHead, err := runner.revision(ctx, "HEAD")
	if err != nil {
		if knownHead != "" || ctx.Err() != nil {
			return 0, err
		}
		symOut, symErr := runner.run(ctx, "symbolic-ref", "-q", "HEAD")
		if symErr != nil {
			return 0, err
		}
		symRef := strings.TrimSpace(string(symOut))
		if symRef == "" {
			return 0, err
		}
		if _, refErr := runner.run(ctx, "show-ref", "--verify", "--quiet", symRef); refErr == nil {
			return 0, err
		} else {
			var exit *exec.ExitError
			if !errors.As(refErr, &exit) || exit.ExitCode() != 1 {
				return 0, err
			}
		}
		// Confirmed unborn HEAD has no commits to lose.
		return 0, nil
	}
	args := []string{"rev-list", "--count", resolvedHead, "--not"}
	exclude := cmp.Or(defaultFullRef, mainHead)
	if exclude != "" {
		args = append(args, exclude)
	}
	if extraExclude != "" {
		args = append(args, extraExclude)
	}
	args = append(args, "--remotes", "--")
	out, err := runner.run(ctx, args...)
	if err != nil {
		return 0, err
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil {
		return 0, err
	}
	return n, nil
}

func otherRefContainsCommit(ctx context.Context, g gitRunner, commitHash, excludeBranch string) bool {
	if commitHash == "" {
		return false
	}
	out, err := g.run(ctx, "for-each-ref", "--contains", commitHash, "--format=%(refname)", "refs/heads/", "refs/remotes/", "refs/tags/")
	if err != nil {
		return false
	}
	excludeRef := ""
	if excludeBranch != "" {
		excludeRef = "refs/heads/" + excludeBranch
	}
	for _, line := range strings.Split(string(out), "\n") {
		ref := strings.TrimSpace(line)
		if ref != "" && ref != excludeRef {
			return true
		}
	}
	return false
}

// worktreeActiveSessions maps each worktree root path to tmux session names
// currently working in it, choosing the deepest matching worktree root so
// nested managed worktrees under .phroura/worktrees/ never spill onto mainRoot.
func worktreeActiveSessions(ctx context.Context, env Env, tmuxOverride *tmuxRunner, worktrees []proto.GitWorktree) (map[string][]string, error) {
	out := map[string][]string{}
	if len(worktrees) == 0 {
		return out, nil
	}
	var t tmuxRunner
	if tmuxOverride != nil {
		t = *tmuxOverride
	} else {
		t = tmuxRunner{env: env, socket: spawnCaller(env).socket}
	}
	snap, err := t.snapshot(ctx)
	if err != nil {
		if pe, ok := proto.AsError(err); ok && pe.Code == proto.CodeUnsupported {
			return out, nil
		}
		return nil, err
	}
	type normWT struct {
		raw, norm string
	}
	norms := make([]normWT, len(worktrees))
	for i, w := range worktrees {
		norms[i] = normWT{raw: w.Path, norm: canonicalWorktreePath(w.Path)}
	}
	match := func(dir string) string {
		if !path.IsAbs(dir) {
			return ""
		}
		d := canonicalWorktreePath(dir)
		best := ""
		bestLen := 0
		for _, w := range norms {
			prefix := strings.TrimSuffix(w.norm, "/") + "/"
			if d == w.norm || strings.HasPrefix(d, prefix) {
				if len(w.norm) > bestLen {
					best = w.raw
					bestLen = len(w.norm)
				}
			}
		}
		return best
	}
	seen := map[string]map[string]bool{}
	add := func(wtPath, sessionName string) {
		if wtPath == "" || sessionName == "" {
			return
		}
		if seen[wtPath] == nil {
			seen[wtPath] = map[string]bool{}
		}
		if !seen[wtPath][sessionName] {
			seen[wtPath][sessionName] = true
			out[wtPath] = append(out[wtPath], sessionName)
		}
	}
	for _, s := range snap.Sessions {
		matchedPane := false
		for _, win := range s.Windows {
			for _, pane := range win.Panes {
				if wt := match(pane.CWD); wt != "" {
					add(wt, s.Name)
					matchedPane = true
				}
			}
		}
		if !matchedPane {
			if wt := match(s.Path); wt != "" {
				add(wt, s.Name)
			}
		}
	}
	for k := range out {
		sort.Strings(out[k])
	}
	return out, nil
}

func worktreeWriteEnviron(env Env) []string {
	var base []string
	if env.Environ != nil {
		base = env.Environ()
	} else {
		base = os.Environ()
	}
	out := gitWriteEnv(base)
	if home, err := env.homeDir(); err == nil && home != "" {
		replaced := false
		for i, kv := range out {
			if strings.HasPrefix(kv, "HOME=") {
				out[i] = "HOME=" + home
				replaced = true
			}
		}
		if !replaced {
			out = append(out, "HOME="+home)
		}
	}
	return out
}

type worktreeLimitedBuffer struct {
	buf bytes.Buffer
	max int
}

func (b *worktreeLimitedBuffer) Write(p []byte) (int, error) {
	if remain := b.max - b.buf.Len(); remain > 0 {
		chunk := p
		if len(chunk) > remain {
			chunk = chunk[:remain]
		}
		b.buf.Write(chunk)
	}
	return len(p), nil
}

func sanitizeWorktreeGitError(argv []string, stderr string, err error) error {
	sub := "git"
	if len(argv) > 0 && argv[0] != "" {
		sub = "git " + argv[0]
	}
	lower := strings.ToLower(stderr)
	switch {
	case strings.Contains(lower, "already checked out at"), strings.Contains(lower, "already used by worktree at"):
		return fmt.Errorf("%s failed: branch is already checked out in another worktree", sub)
	case strings.Contains(lower, "already exists"):
		return fmt.Errorf("%s failed: target or branch already exists", sub)
	case strings.Contains(lower, "not fully merged"):
		return fmt.Errorf("%s failed: branch is not fully merged", sub)
	case strings.Contains(lower, "not a valid object name"), strings.Contains(lower, "invalid reference"):
		return fmt.Errorf("%s failed: invalid revision or branch reference", sub)
	case strings.Contains(lower, "contains modified or untracked files"):
		return fmt.Errorf("%s failed: worktree contains modified or untracked files", sub)
	case strings.Contains(lower, "permission denied"):
		return fmt.Errorf("%s failed: permission denied", sub)
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return fmt.Errorf("%s failed (exit %d)", sub, exit.ExitCode())
	}
	return fmt.Errorf("%s failed", sub)
}

func runWorktreeGitCLI(ctx context.Context, env Env, executable, repo string, argv ...string) error {
	args := append([]string{"--no-pager", "--literal-pathspecs", "-c", "core.quotePath=false", "-C", repo}, argv...)
	cmd := exec.CommandContext(ctx, executable, args...)
	cmd.Dir = repo
	cmd.Env = worktreeWriteEnviron(env)
	cmd.Stdout = io.Discard
	errBuf := &worktreeLimitedBuffer{max: 512}
	cmd.Stderr = errBuf
	if err := cmd.Run(); err != nil {
		return sanitizeWorktreeGitError(argv, errBuf.buf.String(), err)
	}
	return nil
}

func (g gitRunner) branchExists(ctx context.Context, branch string) bool {
	_, err := g.run(ctx, "show-ref", "--verify", "--quiet", "refs/heads/"+branch)
	return err == nil
}

func (g gitRunner) isAncestor(ctx context.Context, ancestor, descendant string) (bool, error) {
	_, err := g.run(ctx, "merge-base", "--is-ancestor", ancestor, descendant)
	if err == nil {
		return true, nil
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return false, nil
	}
	return false, err
}

func (g gitRunner) worktreeDirtyCount(ctx context.Context, wtPath string) (int, error) {
	runner, err := g.forWorktree(ctx, wtPath)
	if err != nil {
		return 0, err
	}
	out, err := runner.run(ctx, "status", "--porcelain=v1", "-z", "--untracked-files=all", "--")
	if err != nil {
		return 0, err
	}
	n, _ := gitWorktreeState(wtPath, out)
	return n, nil
}

func openManagedWorktreesRoot(mainRoot string, create bool) (wtRoot *os.Root, wtFile *os.File, realParent string, cleanup func(), err error) {
	realMain, err := spawnRealDir(mainRoot)
	if err != nil {
		return nil, nil, "", nil, err
	}
	mainHandle, err := os.OpenRoot(realMain)
	if err != nil {
		return nil, nil, "", nil, err
	}
	step := func(parent *os.Root, name string) (*os.Root, error) {
		info, err := parent.Lstat(name)
		if errors.Is(err, os.ErrNotExist) {
			if !create {
				return nil, os.ErrNotExist
			}
			if err := parent.Mkdir(name, 0o755); err != nil && !errors.Is(err, os.ErrExist) {
				return nil, err
			}
			info, err = parent.Lstat(name)
		}
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return nil, errors.New("managed worktree parent is not a directory")
		}
		child, err := parent.OpenRoot(name)
		if err != nil {
			return nil, err
		}
		opened, statErr := child.Stat(".")
		if statErr != nil || !os.SameFile(info, opened) {
			child.Close()
			return nil, errors.New("managed worktree parent changed during open")
		}
		return child, nil
	}
	phrouraHandle, err := step(mainHandle, ".phroura")
	if err != nil {
		mainHandle.Close()
		return nil, nil, "", nil, err
	}
	wtHandle, err := step(phrouraHandle, "worktrees")
	if err != nil {
		phrouraHandle.Close()
		mainHandle.Close()
		return nil, nil, "", nil, err
	}
	wtFile, err = wtHandle.Open(".")
	if err != nil {
		wtHandle.Close()
		phrouraHandle.Close()
		mainHandle.Close()
		return nil, nil, "", nil, err
	}
	cleanup = func() {
		wtFile.Close()
		wtHandle.Close()
		phrouraHandle.Close()
		mainHandle.Close()
	}
	parent := path.Join(realMain, managedWorktreeRelDir)
	realParent, err = spawnRealDir(parent)
	if err != nil {
		cleanup()
		return nil, nil, "", nil, err
	}
	if realParent != parent {
		cleanup()
		return nil, nil, "", nil, errors.New("managed worktrees path escapes repository")
	}
	if err := worktreeVerifyFdPath(wtFile, realParent); err != nil {
		cleanup()
		return nil, nil, "", nil, err
	}
	return wtHandle, wtFile, realParent, cleanup, nil
}

func managedChildRealDir(mainRoot, name string) (string, bool, error) {
	if !proto.ValidWorktreeName(name) {
		return "", false, errors.New("invalid managed worktree name")
	}
	wtRoot, _, realParent, cleanup, err := openManagedWorktreesRoot(mainRoot, false)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", false, nil
		}
		return "", false, err
	}
	defer cleanup()
	info, err := wtRoot.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	if !info.Mode().IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", false, errors.New("managed worktree entry is not a directory")
	}
	childRoot, err := wtRoot.OpenRoot(name)
	if err != nil {
		return "", false, err
	}
	defer childRoot.Close()
	childFile, err := childRoot.Open(".")
	if err != nil {
		return "", false, err
	}
	defer childFile.Close()
	opened, err := childFile.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return "", false, errors.New("managed worktree entry changed during open")
	}
	wantPath := path.Join(realParent, name)
	if err := worktreeVerifyFdPath(childFile, wantPath); err != nil {
		return "", false, err
	}
	realChild, err := spawnRealDir(wantPath)
	if err != nil || realChild != wantPath {
		return "", false, errors.New("managed worktree entry escapes managed directory")
	}
	return wantPath, true, nil
}

func isManagedWorktreePath(mainRoot, targetPath string) (string, bool) {
	name := path.Base(targetPath)
	if !proto.ValidWorktreeName(name) {
		return "", false
	}
	childPath, exists, err := managedChildRealDir(mainRoot, name)
	if err != nil || !exists {
		return "", false
	}
	if path.Clean(targetPath) == childPath || sameWorktreePath(targetPath, childPath) {
		if realTarget, err := spawnRealDir(targetPath); err == nil && realTarget == childPath {
			return childPath, true
		}
	}
	return "", false
}

func createManagedWorktree(ctx context.Context, env Env, cwd string, opts worktreeCreateOptions) (worktreeCreateResult, error) {
	if !proto.ValidWorktreeName(opts.Name) {
		return worktreeCreateResult{}, proto.Errorf(proto.CodeInvalidParams, "invalid worktree name")
	}
	if opts.Detach && opts.Branch != "" {
		return worktreeCreateResult{}, proto.Errorf(proto.CodeInvalidParams, "detach and branch are mutually exclusive")
	}
	if opts.Branch != "" && !proto.ValidGitBranch(opts.Branch) {
		return worktreeCreateResult{}, proto.Errorf(proto.CodeInvalidParams, "invalid branch name")
	}
	if opts.Base != "" && !proto.ValidGitRevision(opts.Base) {
		return worktreeCreateResult{}, proto.Errorf(proto.CodeInvalidParams, "invalid base revision")
	}
	repo, err := resolveWorktreeRepo(ctx, env, cwd)
	if err != nil {
		return worktreeCreateResult{}, err
	}
	realMain, err := spawnRealDir(repo.mainRoot)
	if err != nil {
		return worktreeCreateResult{}, err
	}
	childPath, childExists, childErr := managedChildRealDir(realMain, opts.Name)
	if childErr != nil {
		return worktreeCreateResult{}, childErr
	}
	targetPath := path.Join(realMain, managedWorktreeRelDir, opts.Name)
	for _, w := range repo.worktrees {
		if path.Clean(w.Path) == targetPath || (childExists && sameWorktreePath(w.Path, childPath)) {
			if !opts.Reuse {
				return worktreeCreateResult{}, &exitError{fmt.Sprintf("worktree %q already exists at %s (pass --reuse to use it)", opts.Name, w.Path), 1}
			}
			realW, err := spawnRealDir(w.Path)
			if !childExists || err != nil || realW != childPath || realW != targetPath {
				return worktreeCreateResult{}, errors.New("existing worktree path escapes managed directory")
			}
			if opts.Branch != "" && w.Branch != opts.Branch {
				return worktreeCreateResult{}, &exitError{fmt.Sprintf("worktree %q is on branch %q, not %q", opts.Name, w.Branch, opts.Branch), 1}
			}
			head := ""
			if w.Head != nil {
				head = *w.Head
			}
			return worktreeCreateResult{Path: realW, Branch: w.Branch, Head: head, Reused: true}, nil
		}
	}
	if err := ensurePhrouraGitExclude(repo.commonDir); err != nil {
		return worktreeCreateResult{}, fmt.Errorf("cannot update git exclude: %w", err)
	}
	wtRoot, wtFile, realParent, closeParent, err := openManagedWorktreesRoot(realMain, true)
	if err != nil {
		return worktreeCreateResult{}, fmt.Errorf("cannot create worktrees directory: %w", err)
	}
	defer closeParent()
	targetPath = path.Join(realParent, opts.Name)
	_, lerr := wtRoot.Lstat(opts.Name)
	if lerr == nil {
		return worktreeCreateResult{}, &exitError{fmt.Sprintf("target path %s already exists", targetPath), 1}
	} else if !errors.Is(lerr, os.ErrNotExist) {
		return worktreeCreateResult{}, lerr
	}

	execRepoDir := worktreeFdExecDir(wtFile, realMain)
	wtArg := targetPath
	if execRepoDir != realMain {
		wtArg = "./" + opts.Name
	}

	var argv []string
	var createdBranchName string
	createdBranch := false
	base := opts.Base
	switch {
	case opts.Detach:
		if base == "" {
			base = "HEAD"
		}
		baseHash, err := repo.g.revision(ctx, base)
		if err != nil {
			return worktreeCreateResult{}, err
		}
		argv = []string{"worktree", "add", "--detach", "--", wtArg, baseHash}
	case opts.Branch != "":
		if base == "" && repo.g.branchExists(ctx, opts.Branch) {
			argv = []string{"worktree", "add", "--", wtArg, opts.Branch}
		} else {
			if base == "" {
				base = "HEAD"
			}
			baseHash, err := repo.g.revision(ctx, base)
			if err != nil {
				return worktreeCreateResult{}, err
			}
			argv = []string{"worktree", "add", "-b", opts.Branch, "--", wtArg, baseHash}
			createdBranch = true
			createdBranchName = opts.Branch
		}
	default:
		branch := "wt/" + opts.Name
		if opts.PickFreeBranch {
			candidate := branch
			for suffix := 2; repo.g.branchExists(ctx, candidate); suffix++ {
				if suffix > 100 {
					return worktreeCreateResult{}, &exitError{"cannot pick a free worktree branch", 1}
				}
				candidate = fmt.Sprintf("%s-%d", branch, suffix)
			}
			if base == "" {
				base = "HEAD"
			}
			baseHash, err := repo.g.revision(ctx, base)
			if err != nil {
				return worktreeCreateResult{}, err
			}
			argv = []string{"worktree", "add", "-b", candidate, "--", wtArg, baseHash}
			createdBranch = true
			createdBranchName = candidate
		} else if base == "" && repo.g.branchExists(ctx, branch) {
			argv = []string{"worktree", "add", "--", wtArg, branch}
		} else {
			if repo.g.branchExists(ctx, branch) {
				return worktreeCreateResult{}, &exitError{fmt.Sprintf("branch %q already exists", branch), 1}
			}
			if base == "" {
				base = "HEAD"
			}
			baseHash, err := repo.g.revision(ctx, base)
			if err != nil {
				return worktreeCreateResult{}, err
			}
			argv = []string{"worktree", "add", "-b", branch, "--", wtArg, baseHash}
			createdBranch = true
			createdBranchName = branch
		}
	}

	execFn := opts.CustomExec
	if execFn == nil {
		execFn = func(repoDir string, a []string) error {
			return runWorktreeGitCLI(ctx, env, repo.g.executable, repoDir, a...)
		}
	}
	if err := execFn(execRepoDir, argv); err != nil {
		return worktreeCreateResult{}, err
	}
	rollbackMisplaced := func() {
		if createdBranchName != "" {
			_ = runWorktreeGitCLI(ctx, env, repo.g.executable, realMain, "branch", "-D", "--", createdBranchName)
		}
	}
	if err := worktreeVerifyFdPath(wtFile, realParent); err != nil {
		_ = runWorktreeGitCLI(ctx, env, repo.g.executable, realMain, "worktree", "prune")
		rollbackMisplaced()
		return worktreeCreateResult{}, err
	}
	realCreated, exists, err := managedChildRealDir(realMain, opts.Name)
	if err != nil || !exists || realCreated != targetPath {
		if realCreated != "" {
			_ = runWorktreeGitCLI(ctx, env, repo.g.executable, realMain, "worktree", "remove", "--force", "--", realCreated)
		} else {
			_ = runWorktreeGitCLI(ctx, env, repo.g.executable, realMain, "worktree", "prune")
		}
		rollbackMisplaced()
		return worktreeCreateResult{}, errors.New("created worktree escaped managed directory")
	}
	wtRunner, err := repo.g.forWorktree(ctx, realCreated)
	if err != nil {
		wtRunner = gitRunner{executable: repo.g.executable, repo: realCreated, env: env, readFlags: repo.g.readFlags}
	}
	branchOut, _ := wtRunner.run(ctx, "symbolic-ref", "-q", "HEAD")
	branch := strings.TrimPrefix(strings.TrimSuffix(string(branchOut), "\n"), "refs/heads/")
	head, _ := wtRunner.revision(ctx, "HEAD")
	return worktreeCreateResult{
		Path:          realCreated,
		Branch:        branch,
		Head:          head,
		Reused:        false,
		CreatedBranch: createdBranch,
	}, nil
}

func resolveWorktreeTarget(repo managedWorktreeRepo, cwd, target string, allowRelative bool) (proto.GitWorktree, bool, error) {
	if !proto.ValidWorktreePathInput(target, allowRelative) {
		return proto.GitWorktree{}, false, proto.Errorf(proto.CodeInvalidParams, "invalid worktree name or path")
	}
	if path.IsAbs(target) || (allowRelative && (strings.Contains(target, "/") || target == ".")) {
		candidate := target
		if !path.IsAbs(candidate) {
			candidate = path.Join(cwd, candidate)
		}
		candidate = path.Clean(candidate)
		for _, w := range repo.worktrees {
			if sameWorktreePath(w.Path, candidate) {
				_, managed := isManagedWorktreePath(repo.mainRoot, w.Path)
				return w, managed, nil
			}
		}
		return proto.GitWorktree{}, false, proto.Errorf(proto.CodeNotFound, "worktree %q not found", target)
	}
	managedPath, exists, err := managedChildRealDir(repo.mainRoot, target)
	if err != nil {
		return proto.GitWorktree{}, false, err
	}
	if !exists {
		return proto.GitWorktree{}, false, proto.Errorf(proto.CodeNotFound, "worktree %q not found", target)
	}
	for _, w := range repo.worktrees {
		if w.Path == managedPath || sameWorktreePath(w.Path, managedPath) {
			if realW, err := spawnRealDir(w.Path); err == nil && realW == managedPath {
				return w, true, nil
			}
		}
	}
	return proto.GitWorktree{}, false, proto.Errorf(proto.CodeNotFound, "worktree %q not found", target)
}

func cleanupEmptyManagedWorktreeDirs(mainRoot string) {
	realMain, err := spawnRealDir(mainRoot)
	if err != nil {
		return
	}
	mainRootHandle, err := os.OpenRoot(realMain)
	if err != nil {
		return
	}
	defer mainRootHandle.Close()

	removeEmptyChild := func(parentRoot *os.Root, parentPath, name string) bool {
		info, err := parentRoot.Lstat(name)
		if err != nil || !info.Mode().IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return false
		}
		childRoot, err := parentRoot.OpenRoot(name)
		if err != nil {
			return false
		}
		f, err := childRoot.Open(".")
		if err != nil {
			childRoot.Close()
			return false
		}
		_, readErr := f.Readdirnames(1)
		f.Close()
		childRoot.Close()
		if !errors.Is(readErr, io.EOF) {
			return false
		}
		return worktreeRmdir(path.Join(parentPath, name)) == nil
	}

	pInfo, err := mainRootHandle.Lstat(".phroura")
	if err != nil || !pInfo.Mode().IsDir() || pInfo.Mode()&os.ModeSymlink != 0 {
		return
	}
	phrouraRoot, err := mainRootHandle.OpenRoot(".phroura")
	if err != nil {
		return
	}
	phrouraPath := path.Join(realMain, ".phroura")
	removedWT := removeEmptyChild(phrouraRoot, phrouraPath, "worktrees")
	phrouraRoot.Close()
	if removedWT {
		_ = removeEmptyChild(mainRootHandle, realMain, ".phroura")
	}
}

func worktreeHeadMatches(actual, expected string) bool {
	if expected == "" {
		return true
	}
	if actual == "" {
		return false
	}
	if strings.EqualFold(actual, expected) {
		return true
	}
	return len(expected) >= 7 && len(expected) < len(actual) && strings.EqualFold(actual[:len(expected)], expected)
}

func removeManagedWorktree(ctx context.Context, env Env, cwd, target string, opts worktreeRemoveOptions) (worktreeRemoveResult, error) {
	repo, err := resolveWorktreeRepo(ctx, env, cwd)
	if err != nil {
		return worktreeRemoveResult{}, err
	}
	wt, wasManaged, err := resolveWorktreeTarget(repo, cwd, target, opts.AllowRelative)
	if err != nil {
		return worktreeRemoveResult{}, err
	}
	if wt.Main {
		return worktreeRemoveResult{}, &exitError{"cannot remove the main worktree", 1}
	}
	actualHead := ""
	if wt.Head != nil {
		actualHead = *wt.Head
	}
	if !worktreeHeadMatches(actualHead, opts.ExpectedHead) || (opts.CheckExpectedBranch && wt.Branch != opts.ExpectedBranch) {
		return worktreeRemoveResult{}, &worktreeConflictError{
			reason: proto.GitJobChanged,
			msg:    "worktree state changed; refresh and retry",
		}
	}
	def := resolveWorktreeDefaultRef(ctx, repo.g)
	mainBranch := ""
	mainHead := ""
	if len(repo.worktrees) > 0 && repo.worktrees[0].Main {
		mainBranch = repo.worktrees[0].Branch
		if repo.worktrees[0].Head != nil {
			mainHead = *repo.worktrees[0].Head
		}
	}
	branchProtected := wt.Branch == mainBranch || (def.display != "" && (wt.Branch == def.shortName || (!def.isRemote && wt.Branch == def.display)))
	mergeTarget := cmp.Or(def.fullRef, mainHead)

	if !opts.Force {
		if !opts.IgnoreSessions {
			byPath, err := worktreeActiveSessions(ctx, env, opts.Tmux, repo.worktrees)
			if err != nil {
				return worktreeRemoveResult{}, fmt.Errorf("cannot inspect active tmux sessions: %w", err)
			}
			sessions := byPath[wt.Path]
			if len(sessions) > 0 {
				return worktreeRemoveResult{}, &worktreeConflictError{
					reason: proto.GitJobBusy,
					msg:    fmt.Sprintf("worktree has active session(s): %s (close them or pass --force)", strings.Join(sessions, ", ")),
				}
			}
		}
		dirty, err := repo.g.worktreeDirtyCount(ctx, wt.Path)
		if err != nil {
			return worktreeRemoveResult{}, fmt.Errorf("cannot inspect worktree status: %w", err)
		}
		if dirty > 0 {
			return worktreeRemoveResult{}, &worktreeConflictError{
				reason: proto.GitJobDirty,
				msg:    fmt.Sprintf("worktree has %d uncommitted change(s) (pass --force to remove)", dirty),
			}
		}
		wtRunner, err := repo.g.forWorktree(ctx, wt.Path)
		if err != nil {
			return worktreeRemoveResult{}, fmt.Errorf("cannot inspect worktree commits: %w", err)
		}
		extraExclude := ""
		if opts.RollbackBaseHead != "" && worktreeHeadMatches(actualHead, opts.RollbackBaseHead) && otherRefContainsCommit(ctx, repo.g, actualHead, wt.Branch) {
			extraExclude = actualHead
		}
		unmerged, err := worktreeUnmergedCommits(ctx, wtRunner, actualHead, def.fullRef, mainHead, extraExclude)
		if err != nil {
			return worktreeRemoveResult{}, fmt.Errorf("cannot inspect unmerged commits: %w", err)
		}
		if unmerged > 0 {
			return worktreeRemoveResult{}, &worktreeConflictError{
				reason: proto.GitJobUnmerged,
				msg:    fmt.Sprintf("worktree has %d unmerged and unpushed commit(s) (pass --force to remove)", unmerged),
			}
		}
	}

	verifiedBranchHash := ""
	if opts.DeleteBranch && wt.Branch != "" && !branchProtected {
		if !opts.Force {
			branchHash, err := repo.g.revision(ctx, "refs/heads/"+wt.Branch)
			if err != nil {
				return worktreeRemoveResult{}, fmt.Errorf("cannot resolve branch %s: %w", wt.Branch, err)
			}
			if opts.ExpectedHead != "" && !worktreeHeadMatches(branchHash, opts.ExpectedHead) {
				return worktreeRemoveResult{}, &worktreeConflictError{
					reason: proto.GitJobChanged,
					msg:    "worktree state changed; refresh and retry",
				}
			}
			if mergeTarget == "" {
				return worktreeRemoveResult{}, &worktreeConflictError{
					reason: proto.GitJobUnmerged,
					msg:    fmt.Sprintf("branch %s has no default branch to verify merge status (pass --force to remove and delete branch)", wt.Branch),
				}
			}
			merged, err := repo.g.isAncestor(ctx, branchHash, mergeTarget)
			if err != nil {
				return worktreeRemoveResult{}, fmt.Errorf("cannot inspect branch merge status: %w", err)
			}
			if !merged {
				return worktreeRemoveResult{}, &worktreeConflictError{
					reason: proto.GitJobUnmerged,
					msg:    fmt.Sprintf("branch %s is not merged into %s (pass --force to remove and delete branch)", wt.Branch, cmp.Or(def.display, "main HEAD")),
				}
			}
			verifiedBranchHash = branchHash
		} else {
			verifiedBranchHash = actualHead
		}
	}

	argv := []string{"worktree", "remove"}
	if opts.Force {
		argv = append(argv, "--force")
	}
	argv = append(argv, "--", wt.Path)
	execFn := opts.CustomExec
	if execFn == nil {
		execFn = func(repoDir string, a []string) error {
			return runWorktreeGitCLI(ctx, env, repo.g.executable, repoDir, a...)
		}
	}
	if err := execFn(repo.mainRoot, argv); err != nil {
		return worktreeRemoveResult{}, err
	}
	res := worktreeRemoveResult{Path: wt.Path, Branch: wt.Branch}
	if opts.DeleteBranch && wt.Branch != "" && !branchProtected {
		var branchArgv []string
		if verifiedBranchHash != "" {
			branchArgv = []string{"update-ref", "-d", "refs/heads/" + wt.Branch, verifiedBranchHash}
		} else if opts.Force {
			branchArgv = []string{"branch", "-D", "--", wt.Branch}
		}
		if len(branchArgv) > 0 {
			branchFn := opts.BranchExec
			if branchFn == nil {
				branchFn = execFn
			}
			if err := branchFn(repo.mainRoot, branchArgv); err != nil {
				res.Warning = fmt.Sprintf("worktree removed, but branch %s was not deleted (%s)", wt.Branch, err)
			} else {
				res.BranchDeleted = true
			}
		}
	}
	if wasManaged {
		cleanupEmptyManagedWorktreeDirs(repo.mainRoot)
	}
	return res, nil
}

func listManagedWorktrees(ctx context.Context, env Env, cwd string) (worktreeListResult, error) {
	repo, err := resolveWorktreeRepo(ctx, env, cwd)
	if err != nil {
		return worktreeListResult{}, err
	}
	def := resolveWorktreeDefaultRef(ctx, repo.g)
	sessionsByPath, _ := worktreeActiveSessions(ctx, env, nil, repo.worktrees)
	items := make([]worktreeListItem, len(repo.worktrees))
	for i, w := range repo.worktrees {
		items[i] = worktreeListItem{
			Path:     w.Path,
			Branch:   w.Branch,
			Head:     w.Head,
			Main:     w.Main,
			Sessions: slices.Clone(sessionsByPath[w.Path]),
		}
		if runner, err := repo.g.forWorktree(ctx, w.Path); err == nil {
			if status, err := runner.run(ctx, "status", "--porcelain=v1", "-b", "-z", "--untracked-files=all", "--"); err == nil {
				header, records := cutStatusBranch(status)
				changes, _ := gitWorktreeState(w.Path, records)
				items[i].Changes = &changes
				if w.Branch != "" {
					items[i].Upstream, items[i].Ahead, items[i].Behind = parseStatusBranch(header)
				}
			}
		}
		if def.fullRef != "" && w.Head != nil {
			items[i].Base = def.display
			items[i].BaseAhead, items[i].BaseBehind = worktreeBaseDivergence(ctx, repo.g, def.fullRef, *w.Head)
		}
	}
	return worktreeListResult{
		Current:       repo.currentRoot,
		Main:          repo.mainRoot,
		DefaultBranch: def.display,
		Worktrees:     items,
	}, nil
}
