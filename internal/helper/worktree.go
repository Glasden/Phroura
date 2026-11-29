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
	"phroura/internal/textsafe"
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
	// ExpectCommon, when set, is the repository a git.run job was accepted
	// for; a different directory at the same path fails as changed.
	ExpectCommon os.FileInfo
	ViewRoot     string
	CustomExec   func(repoDir string, argv []string) error
}

type worktreeCreateResult struct {
	Path    string `json:"path"`
	Branch  string `json:"branch,omitempty"`
	Head    string `json:"head,omitempty"`
	Reused  bool   `json:"reused"`
	Warning string `json:"warning,omitempty"`
	// CreatedBranch and CreatedHash are what this call passed to -b, not what
	// the new worktree has checked out by the time it is read back.
	CreatedBranch string `json:"-"`
	CreatedHash   string `json:"-"`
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
	ExpectCommon        os.FileInfo
	ViewRoot            string
	Tmux                *tmuxRunner
	CustomExec          func(repoDir string, argv []string) error
	BranchExec          func(ctx context.Context, repoDir string, argv []string) error
	// ClaimsChecked: the caller holds the claims lock and has checked the
	// claims itself (a delegation's rollback, whose own claim is still there).
	ClaimsChecked bool
	// RefuseLocalFiles keeps a tree that has anything git status lists,
	// ignored files included, checked right before git removes it.
	RefuseLocalFiles bool
	// ExpectDotGit is the .git file of the tree the caller made; a different
	// one at the path by the time git would remove it is "changed".
	ExpectDotGit os.FileInfo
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
	return resolveWorktreeRepoWithView(ctx, env, dir, "")
}

func resolveWorktreeRepoWithView(ctx context.Context, env Env, dir, viewRoot string) (managedWorktreeRepo, error) {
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
	g.repo, g.viewRoot = currentRoot, viewRoot
	if viewRoot == "" {
		g, err = g.withoutFilters(ctx)
		if err != nil {
			return managedWorktreeRepo{}, err
		}
	}
	commonOut, err := g.layout(ctx, "rev-parse", "--git-common-dir")
	if err != nil {
		return managedWorktreeRepo{}, proto.Errorf(proto.CodeInternalError, "git common directory lookup failed")
	}
	commonDir := strings.TrimSuffix(string(commonOut), "\n")
	if !path.IsAbs(commonDir) {
		commonDir = path.Join(currentRoot, commonDir)
	}
	commonDir = canonicalWorktreePath(commonDir)
	out, err := g.worktreeList(ctx, "")
	if err != nil {
		return managedWorktreeRepo{}, err
	}
	worktrees, _ := worktreesFromRecords(gitWorktreeRecords(out), 0)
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
	if viewRoot != "" {
		g.repo = mainRoot
	} else if mainRoot != currentRoot {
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

// gitExcludeNegatesPhroura reports whether a negated pattern may re-include
// .phroura. Only a literal first segment is matched exactly; any wildmatch
// syntax (classes, escapes, ranges, stars) counts as a possible match, since
// appending /.phroura/ once more is harmless and a missed match is not.
func gitExcludeNegatesPhroura(pattern string) bool {
	pat := strings.TrimPrefix(pattern, "/")
	pat = strings.TrimSuffix(pat, "/")
	if pat == "" {
		return false
	}
	firstSeg, _, _ := strings.Cut(pat, "/")
	if strings.EqualFold(firstSeg, ".phroura") {
		return true
	}
	return strings.ContainsAny(firstSeg, "*?[\\")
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
		var existing []byte
		mode := os.FileMode(0o644)
		switch {
		case errors.Is(err, os.ErrNotExist):
			info = nil
		case err != nil:
			return err
		case !info.Mode().IsRegular():
			return errors.New("git info/exclude is not a regular file")
		default:
			f, err := dirRoot.OpenFile("exclude", os.O_RDONLY|spawnNoFollow, 0)
			if err != nil {
				return err
			}
			fInfo, statErr := f.Stat()
			if statErr != nil || !os.SameFile(info, fInfo) {
				f.Close()
				continue
			}
			existing, err = io.ReadAll(io.LimitReader(f, (1<<20)+1))
			f.Close()
			if err != nil || len(existing) > 1<<20 {
				return errors.New("git info/exclude cannot be read")
			}
			mode = info.Mode().Perm()
		}
		if gitExcludeIgnoresPhroura(existing) {
			return nil
		}
		next := slices.Clone(existing)
		if len(next) > 0 && next[len(next)-1] != '\n' {
			next = append(next, '\n')
		}
		next = append(next, "/.phroura/\n"...)
		// Replace the entry rather than append in place, so other hard links
		// to the old file (a tracked .gitignore, say) keep their content.
		tmp := fmt.Sprintf("exclude.phroura-%d.tmp", os.Getpid())
		_ = dirRoot.Remove(tmp)
		f, err := dirRoot.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL|spawnNoFollow, mode)
		if err != nil {
			return err
		}
		_, writeErr := f.Write(next)
		syncErr := f.Sync()
		closeErr := f.Close()
		if writeErr != nil || syncErr != nil || closeErr != nil {
			_ = dirRoot.Remove(tmp)
			return errors.New("cannot write git info/exclude")
		}
		now, nowErr := dirRoot.Lstat("exclude")
		unchanged := info == nil && errors.Is(nowErr, os.ErrNotExist) ||
			info != nil && nowErr == nil && os.SameFile(info, now) && now.Size() == int64(len(existing))
		if !unchanged {
			_ = dirRoot.Remove(tmp)
			continue
		}
		if err := dirRoot.Rename(tmp, "exclude"); err != nil {
			_ = dirRoot.Remove(tmp)
			return err
		}
		return nil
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
		for _, win := range s.Windows {
			for _, pane := range win.Panes {
				if wt := match(pane.CWD); wt != "" {
					add(wt, s.Name)
				}
			}
		}
		// Where it started counts too: new panes and windows open there.
		if wt := match(s.Path); wt != "" {
			add(wt, s.Name)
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

// worktreeGitArgv binds a write to the repository resolved up front, so a
// .git that appears between the managed directory and the main worktree can
// never be discovered instead (ADR-0091).
func worktreeGitArgv(commonDir string, argv ...string) []string {
	return append([]string{"--git-dir=" + commonDir}, argv...)
}

func sanitizeWorktreeGitError(argv []string, stderr string, err error) error {
	sub := "git"
	for _, a := range argv {
		if a != "" && !strings.HasPrefix(a, "-") {
			sub = "git " + a
			break
		}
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
	reason := worktreeGitReason(stderr)
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		if reason != "" {
			return fmt.Errorf("%s failed (exit %d): %s", sub, exit.ExitCode(), reason)
		}
		return fmt.Errorf("%s failed (exit %d)", sub, exit.ExitCode())
	}
	if reason != "" {
		return fmt.Errorf("%s failed: %s", sub, reason)
	}
	return fmt.Errorf("%s failed", sub)
}

// worktreeGitReason is git's own last diagnostic in what stderr kept, as one
// bounded line: the cases above get a fixed wording, and for any other the
// caller learns why git refused instead of an exit status alone.
func worktreeGitReason(stderr string) string {
	reason := ""
	for _, line := range strings.Split(stderr, "\n") {
		line = strings.TrimSpace(line)
		for _, prefix := range []string{"fatal: ", "error: "} {
			if rest, ok := strings.CutPrefix(line, prefix); ok && strings.TrimSpace(rest) != "" {
				reason = rest
			}
		}
	}
	return textsafe.Line(reason, 200)
}

func runWorktreeGitCLI(ctx context.Context, env Env, executable, repo string, argv ...string) error {
	args := append([]string{"--no-pager", "--literal-pathspecs", "-c", "core.quotePath=false", "-C", repo}, argv...)
	cmd := exec.CommandContext(ctx, executable, args...)
	cmd.Dir = repo
	cmd.Env = worktreeWriteEnviron(env)
	cmd.Stdout = io.Discard
	errBuf := &worktreeLimitedBuffer{max: 512}
	cmd.Stderr = errBuf
	// A hook child that inherits stderr must not hold the CLI past git's own
	// exit; the deadline alone does not bound the pipe wait.
	cmd.WaitDelay = worktreeGitWaitDelay
	err := cmd.Run()
	if errors.Is(err, exec.ErrWaitDelay) && cmd.ProcessState != nil && cmd.ProcessState.Success() {
		err = nil
	}
	if err != nil {
		return sanitizeWorktreeGitError(argv, errBuf.buf.String(), err)
	}
	return nil
}

const worktreeGitWaitDelay = time.Second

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

func (g gitRunner) worktreeDirtyCount(ctx context.Context) (int, error) {
	args := []string{"status", "--porcelain=v1", "-z", "--untracked-files=all"}
	if g.viewRoot != "" {
		args = append(args, "--ignore-submodules=dirty")
	}
	out, err := g.run(ctx, append(args, "--")...)
	if err != nil {
		return 0, err
	}
	n, _, err := gitWorktreeState(ctx, g.repo, out, g.view)
	return n, err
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
	repo, err := resolveWorktreeRepoWithView(ctx, env, cwd, opts.ViewRoot)
	if err != nil {
		return worktreeCreateResult{}, err
	}
	if opts.ViewRoot != "" {
		repo.g, err = repo.g.forWorktree(ctx, repo.mainRoot)
		if err != nil {
			return worktreeCreateResult{}, err
		}
		defer repo.g.releaseView()
	}
	if err := repo.checkCommon(opts.ExpectCommon); err != nil {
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
			if err := repo.verifyLinkedWorktree(ctx, realW, w.Branch); err != nil {
				return worktreeCreateResult{}, err
			}
			head := ""
			if w.Head != nil {
				head = *w.Head
			}
			return worktreeCreateResult{Path: realW, Branch: w.Branch, Head: head, Reused: true, Warning: repo.phrouraIgnoredWarning(ctx)}, nil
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
	var createdBranchName, createdBranchHash string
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
			createdBranchName, createdBranchHash = opts.Branch, baseHash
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
			createdBranchName, createdBranchHash = candidate, baseHash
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
			createdBranchName, createdBranchHash = branch, baseHash
		}
	}

	execFn := opts.CustomExec
	if execFn == nil {
		execFn = func(repoDir string, a []string) error {
			return runWorktreeGitCLI(ctx, env, repo.g.executable, repoDir, a...)
		}
	}
	repo.g.releaseView()
	if err := execFn(execRepoDir, worktreeGitArgv(repo.commonDir, argv...)); err != nil {
		// Git removes what it made when it fails before checkout; a failing
		// post-checkout hook leaves a complete worktree. Ownership cannot be
		// proven against a concurrent creator, so report it and keep it.
		if created, ok, _ := managedChildRealDir(realMain, opts.Name); ok && created == targetPath {
			return worktreeCreateResult{}, fmt.Errorf("%w; a worktree was left at %s, inspect it or remove it with phroura worktree remove", err, created)
		}
		return worktreeCreateResult{}, err
	}
	// Nothing that fails a check below is undone: what is at the path, or
	// in the registry, is not proven to be what this call made.
	kept := func(where string) string {
		s := "; the new worktree " + where + " was kept, inspect it with git worktree list"
		if createdBranchName != "" {
			s += "; branch " + createdBranchName + " was kept"
		}
		return s
	}
	if err := worktreeVerifyFdPath(wtFile, realParent); err != nil {
		return worktreeCreateResult{}, errors.New(err.Error() + kept("registration"))
	}
	realCreated, exists, err := managedChildRealDir(realMain, opts.Name)
	if err != nil || !exists || realCreated != targetPath {
		return worktreeCreateResult{}, errors.New("created worktree escaped managed directory" + kept("registration"))
	}
	wtRunner, err := repo.g.forWorktree(ctx, realCreated)
	if err != nil {
		if opts.ViewRoot != "" {
			return worktreeCreateResult{}, errors.New(err.Error() + kept("at "+realCreated))
		}
		wtRunner = gitRunner{executable: repo.g.executable, repo: realCreated, env: env, readFlags: repo.g.readFlags}
	}
	defer wtRunner.closeView()
	if err := repo.verifyLinkedWorktree(ctx, realCreated, ""); err != nil {
		return worktreeCreateResult{}, errors.New(err.Error() + kept("at "+realCreated))
	}
	branchOut, _ := wtRunner.run(ctx, "symbolic-ref", "-q", "HEAD")
	branch := strings.TrimPrefix(strings.TrimSuffix(string(branchOut), "\n"), "refs/heads/")
	head, _ := wtRunner.revision(ctx, "HEAD")
	warning := ""
	if repo.g.viewRoot == "" {
		warning = repo.phrouraIgnoredWarning(ctx)
	} else if fresh, err := repo.g.forWorktree(ctx, repo.mainRoot); err == nil {
		defer fresh.closeView()
		repo.g = fresh
		warning = repo.phrouraIgnoredWarning(ctx)
	}
	return worktreeCreateResult{
		Path:          realCreated,
		Branch:        branch,
		Head:          head,
		Reused:        false,
		Warning:       warning,
		CreatedBranch: createdBranchName,
		CreatedHash:   createdBranchHash,
	}, nil
}

// phrouraIgnoredWarning is the warning worktree create gives when .phroura/
// is still not ignored in the main worktree, "" otherwise.
func (r managedWorktreeRepo) phrouraIgnoredWarning(ctx context.Context) string {
	if ignored, err := r.g.pathIgnored(ctx, r.mainRoot, ".phroura/"); err == nil && !ignored {
		return ".phroura/ is still not ignored: a .gitignore rule re-includes it, so the main worktree lists it as untracked"
	}
	return ""
}

func fullGitObjectID(s string) bool {
	if len(s) != 40 && len(s) != 64 {
		return false
	}
	for _, r := range s {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f') {
			return false
		}
	}
	return true
}

// checkCommon reports a changed repository when expect is set and the
// resolved common directory is no longer that directory.
func (r managedWorktreeRepo) checkCommon(expect os.FileInfo) error {
	if expect == nil {
		return nil
	}
	if info, err := os.Stat(r.commonDir); err != nil || !os.SameFile(info, expect) {
		return &worktreeConflictError{reason: proto.GitJobChanged, msg: "repository changed; refresh and retry"}
	}
	return nil
}

// verifyLinkedWorktree checks that dir is a linked worktree of this
// repository whose registration points back at it, and, when branch is set,
// that it still has that branch checked out.
func (r managedWorktreeRepo) verifyLinkedWorktree(ctx context.Context, dir, branch string) error {
	mismatch := errors.New("worktree at " + dir + " does not match its registration in this repository")
	g := r.g
	g.repo = dir
	if g.viewRoot == "" || branch != "" {
		var err error
		g, err = g.forWorktree(ctx, dir)
		if err != nil {
			return mismatch
		}
		defer g.closeView()
	}
	out, err := g.layout(ctx, "rev-parse", "--git-common-dir", "--absolute-git-dir")
	lines := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
	if err != nil || len(lines) != 2 {
		return mismatch
	}
	common := lines[0]
	if !path.IsAbs(common) {
		common = path.Join(dir, common)
	}
	gitDir := canonicalWorktreePath(lines[1])
	if canonicalWorktreePath(common) != r.commonDir || path.Dir(gitDir) != path.Join(r.commonDir, "worktrees") {
		return mismatch
	}
	back, err := os.ReadFile(path.Join(gitDir, "gitdir"))
	if err != nil || canonicalWorktreePath(path.Dir(strings.TrimSpace(string(back)))) != canonicalWorktreePath(dir) {
		return mismatch
	}
	if branch != "" {
		sym, err := g.run(ctx, "symbolic-ref", "-q", "HEAD")
		if err != nil || strings.TrimSpace(string(sym)) != "refs/heads/"+branch {
			return mismatch
		}
	}
	return nil
}

// pathIgnored asks git whether rel (relative to dir) is ignored.
// check-ignore refuses --literal-pathspecs, so run() cannot be used.
func (g gitRunner) pathIgnored(ctx context.Context, dir, rel string, options ...string) (bool, error) {
	args := append([]string{"--no-pager", "--no-optional-locks", "-c", "core.fsmonitor=false", "-C", dir}, g.readFlags...)
	args = append(args, "check-ignore", "-q")
	args = append(args, options...)
	_, err := g.runCommand(ctx, append(args, "--", rel)...)
	if err == nil {
		return true, nil
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return false, nil
	}
	return false, err
}

// worktreeBranchInUse reports whether any worktree of the repository still
// has branch checked out, or is rebasing or bisecting it: the cases where
// git branch -d/-D refuses. update-ref -d does not check them itself. A state
// file that exists but cannot be read is an error, never "not in use".
func worktreeBranchInUse(ctx context.Context, g gitRunner, commonDir, branch string) (bool, error) {
	ref := "refs/heads/" + branch
	out, err := g.worktreeList(ctx, commonDir)
	if err != nil {
		return true, err
	}
	records := gitWorktreeRecords(out)
	if len(records) == 0 {
		return true, errors.New("worktree listing is empty")
	}
	for _, record := range records {
		switch {
		case record.bare:
		case record.ref == ref:
			return true, nil
		case record.detached && fullGitObjectID(record.head) && strings.Trim(record.head, "0") != "":
		case !record.detached && strings.HasPrefix(record.ref, "refs/") && record.ref != "refs/":
		default:
			return true, errors.New("worktree HEAD cannot be read")
		}
	}

	uses := func(admin string) (bool, error) {
		for _, state := range []struct{ file, want string }{
			{"rebase-merge/head-name", ref},
			{"rebase-apply/head-name", ref},
			{"BISECT_START", branch},
		} {
			b, err := readFileLimit(path.Join(admin, state.file), 4096)
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				return true, err
			}
			if strings.TrimSpace(string(b)) == state.want {
				return true, nil
			}
		}
		return false, nil
	}
	if used, err := uses(commonDir); used || err != nil {
		return used, err
	}
	entries, err := os.ReadDir(path.Join(commonDir, "worktrees"))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return true, err
	}
	linked := make(map[string]bool, len(records)-1)
	for _, record := range records[1:] {
		linked[canonicalWorktreePath(record.root)] = true
	}
	for _, e := range entries {
		// Git follows a registration that is a symlink; reading its state
		// through one is not worth the doubt. Anything but a directory is
		// treated as in use.
		if !e.IsDir() {
			return true, errors.New("a worktree registration is not a directory")
		}
		admin := path.Join(commonDir, "worktrees", e.Name())
		root, err := registeredWorktreeRoot(admin)
		if err != nil || !linked[root] {
			return true, errors.New("a worktree registration is missing from the listing")
		}
		delete(linked, root)
		if used, err := uses(admin); used || err != nil {
			return used, err
		}
	}
	return false, nil
}

func registeredWorktreeRoot(admin string) (string, error) {
	const maxGitdir = 4096
	b, err := readFileLimit(path.Join(admin, "gitdir"), maxGitdir+1)
	if err != nil {
		return "", err
	}
	gitfile := strings.TrimSuffix(string(b), "\n")
	if len(b) > maxGitdir || path.Base(gitfile) != ".git" || strings.ContainsRune(gitfile, 0) {
		return "", errors.New("invalid worktree gitdir")
	}
	if !path.IsAbs(gitfile) {
		gitfile = path.Join(admin, gitfile)
	}
	return canonicalWorktreePath(path.Dir(gitfile)), nil
}

// worktreeBranchLostError warns about a failed recovery or an uncertain
// deletion outcome. Callers must not report that the branch was kept.
type worktreeBranchLostError struct {
	branch, hash string
	uncertain    bool
}

func (e *worktreeBranchLostError) Error() string {
	if e.uncertain {
		return fmt.Sprintf("branch %s state needs verification", e.branch)
	}
	return fmt.Sprintf("branch %s was deleted while another worktree checked it out and could not be restored; recreate it with: git branch %s %s", e.branch, e.branch, e.hash)
}

// deleteWorktreeBranch deletes branch only if no worktree uses it and it
// still points at hash. Git's own checked-out guard is the same
// check-then-delete; the hash binding keeps commits made since the check,
// and a worktree that checked the branch out meanwhile gets it back, even
// when ctx is canceled after the delete.
func deleteWorktreeBranch(ctx context.Context, repo managedWorktreeRepo, branch, hash string, run func(ctx context.Context, argv []string) error) error {
	if hash == "" {
		return errors.New("branch has no commit to delete")
	}
	inUse, err := worktreeBranchInUse(ctx, repo.g, repo.commonDir, branch)
	if err != nil {
		return errors.New("cannot check whether another worktree uses the branch")
	}
	if inUse {
		return errors.New("branch is checked out in another worktree")
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	ref := "refs/heads/" + branch
	deleteErr := run(ctx, worktreeGitArgv(repo.commonDir, "update-ref", "--no-deref", "-d", ref, hash))
	checkCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	inUse, scanErr := worktreeBranchInUse(checkCtx, repo.g, repo.commonDir, branch)
	cancel()

	restore := inUse || scanErr != nil
	if restore {
		restoreCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		// Bind the zero old value to this ref even if it became a symref.
		err := run(restoreCtx, worktreeGitArgv(repo.commonDir, "update-ref", "--no-deref", ref, hash, strings.Repeat("0", len(hash))))
		cancel()
		if err == nil {
			if scanErr != nil {
				return errors.New("the branch was restored because worktree use could not be verified")
			}
			return errors.New("another worktree checked the branch out during deletion; it was restored")
		}
	}
	if deleteErr == nil && !restore {
		return nil
	}

	exists, err := worktreeBranchStillExists(ctx, repo, ref)
	switch {
	case err != nil:
		return &worktreeBranchLostError{branch: branch, uncertain: true}
	case exists && deleteErr != nil:
		return deleteErr
	case exists:
		return errors.New("the branch is already present")
	case restore:
		return &worktreeBranchLostError{branch: branch, hash: hash}
	default:
		return nil
	}
}

func worktreeBranchStillExists(ctx context.Context, repo managedWorktreeRepo, ref string) (bool, error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	g := repo.g
	if g.viewRoot != "" {
		var err error
		g, err = g.forWorktree(ctx, repo.mainRoot)
		if err != nil {
			return false, err
		}
		defer g.releaseView()
	}
	for _, args := range [][]string{
		{"show-ref", "--verify", "--quiet", ref},
		// show-ref may miss a dangling symbolic reference.
		{"symbolic-ref", "--quiet", ref},
	} {
		_, err := g.run(ctx, args...)
		if err == nil {
			return true, nil
		}
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 1 {
			return false, err
		}
	}
	return false, nil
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

func readWorktreeGitFile(dir string) string {
	const gitFileReadLimit = 4096
	root, err := os.OpenRoot(dir)
	if err != nil {
		return ""
	}
	defer root.Close()
	content, err := spawnRead(root, ".git", gitFileReadLimit)
	if err != nil || len(content) == gitFileReadLimit {
		return ""
	}
	return string(content)
}

func worktreeGitFileDir(dir, line string) string {
	gitDir, ok := strings.CutPrefix(line, "gitdir: ")
	if !ok || gitDir == "" {
		return ""
	}
	if !path.IsAbs(gitDir) {
		return path.Join(dir, gitDir)
	}
	return path.Clean(gitDir)
}

// Git removes the entire directory, including ignored paths. A git clean
// dry run misses repositories inside tracked submodules.
func (r managedWorktreeRepo) checkNestedRepositories(ctx context.Context, root string) error {
	const (
		maxReported = 4
		maxEntries  = 2_000_000
		maxDepth    = 128
	)
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var nested []string
	add := func(rel string) {
		if len(nested) < maxReported && !slices.Contains(nested, rel) {
			nested = append(nested, rel)
		}
	}
	// Keep protecting registered worktrees even if their .git file is gone.
	realRoot := canonicalWorktreePath(root)
	for _, other := range r.worktrees {
		if ctx.Err() != nil || len(nested) == maxReported {
			break
		}
		if other.Main || other.Path == root {
			continue
		}
		if rel, ok := strings.CutPrefix(canonicalWorktreePath(other.Path), realRoot+"/"); ok {
			add(rel)
		}
	}

	// Git discovery also validates HEAD. Read the marker independently so
	// the remove command can report damage to HEAD itself.
	line := strings.TrimSuffix(strings.TrimSuffix(readWorktreeGitFile(root), "\n"), "\r")
	gitDir := worktreeGitFileDir(root, line)
	if gitDir == "" || strings.ContainsAny(line, "\x00\r\n") {
		return errors.New("cannot verify worktree Git directory")
	}
	gitDir = canonicalWorktreePath(gitDir)
	if path.Dir(gitDir) != canonicalWorktreePath(path.Join(r.commonDir, "worktrees")) {
		return errors.New("worktree Git directory changed; refresh and retry")
	}

	var entries int
	var walk func(*fsDir, string, string, string, int) error
	walk = func(dir *fsDir, rel, moduleRoot, moduleGitDir string, depth int) error {
		if len(nested) == maxReported {
			return nil
		}
		if ctx.Err() != nil || depth > maxDepth {
			return errors.New("nested repository inspection exceeded its limit")
		}
		if rel != "." {
			if slices.Contains(nested, rel) {
				return nil
			}
			marker, err := dir.Lstat(".git")
			switch {
			case err == nil:
				abs := path.Join(root, rel)
				submodule := ""
				if marker.Mode().IsRegular() {
					submodule = r.nestedSubmoduleGitDir(ctx, moduleRoot, moduleGitDir, abs)
				}
				if submodule == "" {
					add(rel)
					return nil
				}
				moduleRoot, moduleGitDir = abs, submodule
			case !errors.Is(err, os.ErrNotExist):
				return err
			}
		}
		for {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			batch, err := dir.ReadDir(256)
			entries += len(batch)
			if entries > maxEntries {
				return errors.New("nested repository inspection exceeded its entry limit")
			}
			for _, child := range batch {
				if child.Name() == ".git" || !child.IsDir() {
					continue
				}
				next, openErr := dir.OpenDir(child.Name())
				if openErr != nil {
					return openErr
				}
				walkErr := walk(next, path.Join(rel, child.Name()), moduleRoot, moduleGitDir, depth+1)
				next.Close()
				if walkErr != nil || len(nested) == maxReported {
					return walkErr
				}
			}
			if err == io.EOF {
				return nil
			}
			if err != nil {
				return err
			}
		}
	}
	parent, err := fsOpenParent(ctx, root)
	if err != nil {
		return errors.New("cannot inspect worktree for nested repositories")
	}
	defer parent.Close()
	dir, err := parent.OpenDir(path.Base(root))
	if err != nil {
		return errors.New("cannot inspect worktree for nested repositories")
	}
	defer dir.Close()
	err = walk(dir, ".", root, gitDir, 0)
	if len(nested) > 0 {
		slices.Sort(nested)
		for i, rel := range nested {
			nested[i] = fmt.Sprintf("%q", textsafe.Line(rel, 160))
		}
		return fmt.Errorf("worktree contains another worktree or repository at %s; move it out or remove it first", strings.Join(nested, ", "))
	}
	if err != nil {
		return errors.New("cannot finish checking worktree for nested repositories")
	}
	return nil
}

// A submodule must be a gitlink in its parent's index and its .git file
// must resolve into this repository's module storage. Keep walking inside
// it because there may be unrelated repositories there too.
func (r managedWorktreeRepo) nestedSubmoduleGitDir(ctx context.Context, parentRoot, parentGitDir, dir string) string {
	rel := strings.TrimPrefix(dir, parentRoot+"/")
	g := r.g
	g.repo = parentRoot
	if g.viewRoot != "" {
		var err error
		g, err = g.forWorktree(ctx, parentRoot)
		if err != nil {
			return ""
		}
		defer g.closeView()
	}
	out, err := g.run(ctx, "ls-files", "--stage", "-z", "--", rel)
	if err != nil {
		return ""
	}
	for record := range bytes.SplitSeq(out, []byte{0}) {
		meta, name, ok := bytes.Cut(record, []byte{'\t'})
		if !ok || string(name) != rel || !bytes.HasPrefix(meta, []byte("160000 ")) {
			continue
		}
		gitDir := worktreeGitFileDir(dir, strings.TrimRight(readWorktreeGitFile(dir), "\r\n"))
		if gitDir == "" {
			return ""
		}
		real, err := spawnRealDir(gitDir)
		if err == nil && (strings.HasPrefix(real, path.Join(parentGitDir, "modules")+"/") ||
			strings.HasPrefix(real, path.Join(r.commonDir, "modules")+"/")) {
			return real
		}
		return ""
	}
	return ""
}

func removeManagedWorktree(ctx context.Context, env Env, cwd, target string, opts worktreeRemoveOptions) (worktreeRemoveResult, error) {
	repo, err := resolveWorktreeRepoWithView(ctx, env, cwd, opts.ViewRoot)
	if err != nil {
		return worktreeRemoveResult{}, err
	}
	if err := repo.checkCommon(opts.ExpectCommon); err != nil {
		return worktreeRemoveResult{}, err
	}
	wt, _, err := resolveWorktreeTarget(repo, cwd, target, opts.AllowRelative)
	if err != nil {
		return worktreeRemoveResult{}, err
	}
	if wt.Main {
		return worktreeRemoveResult{}, &exitError{"cannot remove the main worktree", 1}
	}

	// The claims lock keeps a delegation from taking the tree over between
	// the checks below and its removal; a rollback holds it already.
	if !opts.ClaimsChecked {
		claims, err := openWorktreeClaims(env, true)
		if err != nil {
			return worktreeRemoveResult{}, fmt.Errorf("cannot open worktree claims: %w", err)
		}
		defer claims.Close()
		unlock, err := acquireWorktreeClaimLock(claims)
		if err != nil {
			return worktreeRemoveResult{}, err
		}
		defer unlock()
	}

	// Use the registration read while holding the lock for all decisions
	// below, including which branch and commit can be deleted.
	if err := repo.checkCommon(opts.ExpectCommon); err != nil {
		return worktreeRemoveResult{}, err
	}
	out, err := repo.g.worktreeList(ctx, repo.commonDir)
	if err != nil {
		return worktreeRemoveResult{}, err
	}
	repo.worktrees, _ = worktreesFromRecords(gitWorktreeRecords(out), 0)
	current, managed, err := resolveWorktreeTarget(repo, cwd, target, opts.AllowRelative)
	if err != nil || current.Main || current.Path != wt.Path {
		return worktreeRemoveResult{}, &worktreeConflictError{
			reason: proto.GitJobChanged,
			msg:    "worktree state changed; refresh and retry",
		}
	}
	wt, wasManaged := current, managed
	actualHead := ""
	if wt.Head != nil {
		actualHead = *wt.Head
	}
	branchChanged := opts.CheckExpectedBranch && (wt.Branch != opts.ExpectedBranch ||
		opts.ExpectedBranch == "" && !fullGitObjectID(actualHead))
	if branchChanged || !worktreeHeadMatches(actualHead, opts.ExpectedHead) {
		return worktreeRemoveResult{}, &worktreeConflictError{
			reason: proto.GitJobChanged,
			msg:    "worktree state changed; refresh and retry",
		}
	}

	if !opts.Force {
		if !opts.IgnoreSessions {
			byPath, err := worktreeActiveSessions(ctx, env, opts.Tmux, repo.worktrees)
			if err != nil {
				return worktreeRemoveResult{}, fmt.Errorf("cannot inspect active tmux sessions: %w", err)
			}
			// A pane is listed under the deepest worktree holding it; any
			// worktree below this one is removed with it.
			var sessions []string
			for p, names := range byPath {
				if pathInWorktree(p, wt.Path) {
					sessions = append(sessions, names...)
				}
			}
			slices.Sort(sessions)
			sessions = slices.Compact(sessions)
			if len(sessions) > 0 {
				return worktreeRemoveResult{}, &worktreeConflictError{
					reason: proto.GitJobBusy,
					msg:    fmt.Sprintf("worktree has active session(s): %s (close them or pass --force)", strings.Join(sessions, ", ")),
				}
			}
		}
		if !opts.ClaimsChecked {
			claimed, err := worktreeClaimed(env, wt.Path)
			if err != nil {
				return worktreeRemoveResult{}, fmt.Errorf("cannot inspect worktree claims: %w", err)
			}
			if claimed {
				return worktreeRemoveResult{}, &worktreeConflictError{
					reason: proto.GitJobBusy,
					msg:    "worktree is claimed by a delegation that has not started yet (wait for it or pass --force)",
				}
			}
		}
		wtRunner, err := repo.g.forWorktree(ctx, wt.Path)
		if err != nil {
			return worktreeRemoveResult{}, fmt.Errorf("cannot inspect worktree status: %w", err)
		}
		dirty, err := wtRunner.worktreeDirtyCount(ctx)
		wtRunner.releaseView()
		if err != nil {
			return worktreeRemoveResult{}, fmt.Errorf("cannot inspect worktree status: %w", err)
		}
		if dirty > 0 {
			return worktreeRemoveResult{}, &worktreeConflictError{
				reason: proto.GitJobDirty,
				msg:    fmt.Sprintf("worktree has %d uncommitted change(s) (pass --force to remove)", dirty),
			}
		}
	}
	if opts.ViewRoot != "" {
		repo.g, err = repo.g.forWorktree(ctx, repo.mainRoot)
		if err != nil {
			return worktreeRemoveResult{}, err
		}
		defer repo.g.releaseView()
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
	if opts.ViewRoot != "" {
		ref, _ := repo.g.run(ctx, "symbolic-ref", "-q", "HEAD")
		mainBranch = strings.TrimPrefix(strings.TrimSpace(string(ref)), "refs/heads/")
		mainHead, _ = repo.g.revision(ctx, "HEAD")
	}
	branchProtected := wt.Branch == mainBranch || (def.display != "" && (wt.Branch == def.shortName || (!def.isRemote && wt.Branch == def.display)))
	mergeTarget := cmp.Or(def.fullRef, mainHead)

	if !opts.Force {
		wtRunner, err := repo.g.forWorktree(ctx, wt.Path)
		if err != nil {
			return worktreeRemoveResult{}, fmt.Errorf("cannot inspect worktree commits: %w", err)
		}
		extraExclude := ""
		if opts.RollbackBaseHead != "" && worktreeHeadMatches(actualHead, opts.RollbackBaseHead) && otherRefContainsCommit(ctx, repo.g, actualHead, wt.Branch) {
			extraExclude = actualHead
		}
		unmerged, err := worktreeUnmergedCommits(ctx, wtRunner, actualHead, def.fullRef, mainHead, extraExclude)
		wtRunner.releaseView()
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
			// An unborn branch has no ref to bind; deleting by name later
			// could remove a ref created after this check.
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
	if err := repo.checkNestedRepositories(ctx, wt.Path); err != nil {
		return worktreeRemoveResult{}, err
	}
	if opts.RefuseLocalFiles {
		// Last, to leave the shortest window before git deletes the tree.
		local, err := worktreeHasLocalFiles(ctx, env, wt.Path)
		if err != nil {
			return worktreeRemoveResult{}, fmt.Errorf("cannot inspect worktree files: %w", err)
		}
		if local {
			return worktreeRemoveResult{}, &worktreeConflictError{reason: proto.GitJobDirty, msg: "worktree has local files"}
		}
	}
	if opts.ExpectDotGit != nil {
		now, err := os.Lstat(path.Join(wt.Path, ".git"))
		if err != nil || !os.SameFile(now, opts.ExpectDotGit) || !now.ModTime().Equal(opts.ExpectDotGit.ModTime()) {
			return worktreeRemoveResult{}, &worktreeConflictError{reason: proto.GitJobChanged, msg: "worktree was replaced; refresh and retry"}
		}
	}
	repo.g.releaseView()
	if err := execFn(repo.mainRoot, worktreeGitArgv(repo.commonDir, argv...)); err != nil {
		return worktreeRemoveResult{}, err
	}
	res := worktreeRemoveResult{Path: wt.Path, Branch: wt.Branch}
	if opts.DeleteBranch && wt.Branch != "" && !branchProtected && verifiedBranchHash != "" {
		branchFn := opts.BranchExec
		if branchFn == nil {
			branchFn = func(ctx context.Context, repoDir string, a []string) error {
				return runWorktreeGitCLI(ctx, env, repo.g.executable, repoDir, a...)
			}
		}
		err := deleteWorktreeBranch(ctx, repo, wt.Branch, verifiedBranchHash, func(ctx context.Context, a []string) error { return branchFn(ctx, repo.mainRoot, a) })
		var lost *worktreeBranchLostError
		switch {
		case errors.As(err, &lost):
			res.Warning = "worktree removed, but " + err.Error()
		case err != nil:
			res.Warning = fmt.Sprintf("worktree removed, but branch %s was not deleted (%s)", wt.Branch, err)
		default:
			res.BranchDeleted = true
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
				if changes, _, err := gitWorktreeState(ctx, w.Path, records, runner.view); err == nil {
					items[i].Changes = &changes
					if w.Branch != "" {
						items[i].Upstream, items[i].Ahead, items[i].Behind = parseStatusBranch(header)
					}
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
