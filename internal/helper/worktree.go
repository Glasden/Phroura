package helper

import (
	"bytes"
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
	Force          bool
	DeleteBranch   bool
	IgnoreSessions bool
	CustomExec     func(repoDir string, argv []string) error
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
	g.repo = mainRoot
	return managedWorktreeRepo{
		g:           g,
		currentRoot: currentRoot,
		mainRoot:    mainRoot,
		commonDir:   commonDir,
		worktrees:   worktrees,
	}, nil
}

// ensurePhrouraGitExclude idempotently adds /.phroura/ to <commonDir>/info/exclude
// without following symlinks or touching .gitignore (ADR-0091).
func ensurePhrouraGitExclude(commonDir string) error {
	if !path.IsAbs(commonDir) {
		return errors.New("common git directory must be absolute")
	}
	infoDir := path.Join(commonDir, "info")
	infoDirStat, err := os.Lstat(infoDir)
	if errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(infoDir, 0o755); err != nil {
			return err
		}
	} else if err != nil {
		return err
	} else if !infoDirStat.IsDir() {
		return errors.New("git info path is not a directory")
	}
	dirRoot, err := os.OpenRoot(infoDir)
	if err != nil {
		return err
	}
	defer dirRoot.Close()
	var existing []byte
	mode := os.FileMode(0o644)
	info, err := dirRoot.Lstat("exclude")
	if err == nil {
		if !info.Mode().IsRegular() {
			return errors.New("git info/exclude is not a regular file")
		}
		mode = info.Mode().Perm()
		f, openErr := dirRoot.OpenFile("exclude", os.O_RDONLY|spawnNoFollow, 0)
		if openErr != nil {
			return openErr
		}
		existing, err = io.ReadAll(io.LimitReader(f, (1<<20)+1))
		f.Close()
		if err != nil || len(existing) > 1<<20 {
			return errors.New("git info/exclude cannot be read")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	for _, line := range strings.Split(string(existing), "\n") {
		s := strings.TrimSuffix(line, "\r")
		switch s {
		case "/.phroura/", "/.phroura", ".phroura/", ".phroura":
			return nil
		}
	}
	var updated bytes.Buffer
	updated.Write(existing)
	if len(existing) > 0 && existing[len(existing)-1] != '\n' {
		updated.WriteByte('\n')
	}
	updated.WriteString("/.phroura/\n")
	tmp := ".tmp-exclude-" + spawnEventID()
	if tmp == ".tmp-exclude-" {
		tmp = fmt.Sprintf(".tmp-exclude-%d", os.Getpid())
	}
	f, err := dirRoot.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL|spawnNoFollow, mode)
	if err != nil {
		return err
	}
	defer dirRoot.Remove(tmp)
	if _, err := f.Write(updated.Bytes()); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return dirRoot.Rename(tmp, "exclude")
}

func worktreeDefaultBranch(ctx context.Context, g gitRunner) (short, fullRef string) {
	refs, err := g.namedRefs(ctx, false)
	if err != nil {
		return "", ""
	}
	def := g.defaultBranch(ctx, refs)
	if def == "" {
		return "", ""
	}
	for _, r := range refs {
		if r.name == def {
			if r.kind == proto.GitRefRemote {
				return def, "refs/remotes/" + def
			}
			if r.kind == proto.GitRefBranch {
				return def, "refs/heads/" + def
			}
		}
	}
	return "", ""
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

func worktreeUnmergedCommits(ctx context.Context, runner gitRunner, defaultFullRef, mainHead string) (int, error) {
	if _, err := runner.revision(ctx, "HEAD"); err != nil {
		if ctx.Err() != nil {
			return 0, err
		}
		// Unborn HEAD has no commits to lose.
		return 0, nil
	}
	args := []string{"rev-list", "--count", "HEAD", "--not"}
	exclude := defaultFullRef
	if exclude == "" {
		exclude = mainHead
	}
	if exclude != "" {
		args = append(args, exclude)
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

// worktreeActiveSessions maps each worktree root path to tmux session names
// currently working in it, choosing the deepest matching worktree root so
// nested managed worktrees under .phroura/worktrees/ never spill onto mainRoot.
func worktreeActiveSessions(ctx context.Context, env Env, worktrees []proto.GitWorktree) map[string][]string {
	out := map[string][]string{}
	if len(worktrees) == 0 {
		return out
	}
	t := tmuxRunner{env: env, socket: spawnCaller(env).socket}
	snap, err := t.snapshot(ctx)
	if err != nil {
		return out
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
	return out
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

func runWorktreeGitCLI(ctx context.Context, env Env, executable, repo string, argv ...string) error {
	args := append([]string{"--no-pager", "--literal-pathspecs", "-c", "core.quotePath=false", "-C", repo}, argv...)
	cmd := exec.CommandContext(ctx, executable, args...)
	cmd.Dir = repo
	cmd.Env = worktreeWriteEnviron(env)
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(buf.String())
		if msg == "" {
			msg = err.Error()
		}
		return fmt.Errorf("%s", msg)
	}
	return nil
}

func (g gitRunner) branchExists(ctx context.Context, branch string) bool {
	_, err := g.run(ctx, "show-ref", "--verify", "--quiet", "refs/heads/"+branch)
	return err == nil
}

func (g gitRunner) worktreeDirtyCount(ctx context.Context, wtPath string) (int, error) {
	runner := gitRunner{executable: g.executable, repo: wtPath, env: g.env}
	out, err := runner.run(ctx, "status", "--porcelain=v1", "-z", "--untracked-files=all", "--")
	if err != nil {
		return 0, err
	}
	n, _ := gitWorktreeState(wtPath, out)
	return n, nil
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
	targetPath := path.Join(repo.mainRoot, managedWorktreeRelDir, opts.Name)
	for _, w := range repo.worktrees {
		if sameWorktreePath(w.Path, targetPath) {
			if !opts.Reuse {
				return worktreeCreateResult{}, &exitError{fmt.Sprintf("worktree %q already exists at %s (pass --reuse to use it)", opts.Name, w.Path), 1}
			}
			if opts.Branch != "" && w.Branch != opts.Branch {
				return worktreeCreateResult{}, &exitError{fmt.Sprintf("worktree %q is on branch %q, not %q", opts.Name, w.Branch, opts.Branch), 1}
			}
			head := ""
			if w.Head != nil {
				head = *w.Head
			}
			return worktreeCreateResult{Path: w.Path, Branch: w.Branch, Head: head, Reused: true}, nil
		}
	}
	if _, err := os.Lstat(targetPath); err == nil {
		return worktreeCreateResult{}, &exitError{fmt.Sprintf("target path %s already exists", targetPath), 1}
	} else if !errors.Is(err, os.ErrNotExist) {
		return worktreeCreateResult{}, err
	}
	if err := ensurePhrouraGitExclude(repo.commonDir); err != nil {
		return worktreeCreateResult{}, fmt.Errorf("cannot update git exclude: %w", err)
	}
	parentDir := path.Join(repo.mainRoot, managedWorktreeRelDir)
	if err := os.MkdirAll(parentDir, 0o755); err != nil {
		return worktreeCreateResult{}, fmt.Errorf("cannot create worktrees directory: %w", err)
	}

	var argv []string
	createdBranch := false
	base := opts.Base
	switch {
	case opts.Detach:
		if base == "" {
			base = "HEAD"
		}
		if _, err := repo.g.revision(ctx, base); err != nil {
			return worktreeCreateResult{}, err
		}
		argv = []string{"worktree", "add", "--detach", "--", targetPath, base}
	case opts.Branch != "":
		if base == "" && repo.g.branchExists(ctx, opts.Branch) {
			argv = []string{"worktree", "add", "--", targetPath, opts.Branch}
		} else {
			if base == "" {
				base = "HEAD"
			}
			if _, err := repo.g.revision(ctx, base); err != nil {
				return worktreeCreateResult{}, err
			}
			argv = []string{"worktree", "add", "-b", opts.Branch, "--", targetPath, base}
			createdBranch = true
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
			if _, err := repo.g.revision(ctx, base); err != nil {
				return worktreeCreateResult{}, err
			}
			argv = []string{"worktree", "add", "-b", candidate, "--", targetPath, base}
			createdBranch = true
		} else if base == "" && repo.g.branchExists(ctx, branch) {
			argv = []string{"worktree", "add", "--", targetPath, branch}
		} else {
			if repo.g.branchExists(ctx, branch) {
				return worktreeCreateResult{}, &exitError{fmt.Sprintf("branch %q already exists", branch), 1}
			}
			if base == "" {
				base = "HEAD"
			}
			if _, err := repo.g.revision(ctx, base); err != nil {
				return worktreeCreateResult{}, err
			}
			argv = []string{"worktree", "add", "-b", branch, "--", targetPath, base}
			createdBranch = true
		}
	}

	execFn := opts.CustomExec
	if execFn == nil {
		execFn = func(repoDir string, a []string) error {
			return runWorktreeGitCLI(ctx, env, repo.g.executable, repoDir, a...)
		}
	}
	if err := execFn(repo.mainRoot, argv); err != nil {
		return worktreeCreateResult{}, err
	}
	wtRunner := gitRunner{executable: repo.g.executable, repo: targetPath, env: env}
	branchOut, _ := wtRunner.run(ctx, "symbolic-ref", "-q", "HEAD")
	branch := strings.TrimPrefix(strings.TrimSuffix(string(branchOut), "\n"), "refs/heads/")
	head, _ := wtRunner.revision(ctx, "HEAD")
	return worktreeCreateResult{
		Path:          canonicalWorktreePath(targetPath),
		Branch:        branch,
		Head:          head,
		Reused:        false,
		CreatedBranch: createdBranch,
	}, nil
}

func resolveWorktreeTarget(repo managedWorktreeRepo, cwd, target string) (proto.GitWorktree, error) {
	if target == "" {
		return proto.GitWorktree{}, proto.Errorf(proto.CodeInvalidParams, "worktree target is required")
	}
	if path.IsAbs(target) || strings.Contains(target, "/") || target == "." || target == ".." {
		candidate := target
		if !path.IsAbs(candidate) {
			candidate = path.Join(cwd, candidate)
		}
		candidate = path.Clean(candidate)
		for _, w := range repo.worktrees {
			if sameWorktreePath(w.Path, candidate) {
				return w, nil
			}
		}
		return proto.GitWorktree{}, proto.Errorf(proto.CodeNotFound, "worktree %q not found", target)
	}
	if !proto.ValidWorktreeName(target) {
		return proto.GitWorktree{}, proto.Errorf(proto.CodeInvalidParams, "invalid worktree name or path")
	}
	managedPath := path.Join(repo.mainRoot, managedWorktreeRelDir, target)
	for _, w := range repo.worktrees {
		if sameWorktreePath(w.Path, managedPath) {
			return w, nil
		}
	}
	var matches []proto.GitWorktree
	for _, w := range repo.worktrees {
		if w.Main {
			continue
		}
		if w.Branch == target || w.Branch == "wt/"+target || path.Base(w.Path) == target {
			matches = append(matches, w)
		}
	}
	if len(matches) == 1 {
		return matches[0], nil
	}
	if len(matches) > 1 {
		return proto.GitWorktree{}, &exitError{fmt.Sprintf("worktree %q is ambiguous; pass its path", target), 1}
	}
	return proto.GitWorktree{}, proto.Errorf(proto.CodeNotFound, "worktree %q not found", target)
}

func cleanupEmptyManagedWorktreeDirs(mainRoot string) {
	wtDir := path.Join(mainRoot, managedWorktreeRelDir)
	_ = os.Remove(wtDir)
	_ = os.Remove(path.Join(mainRoot, ".phroura"))
}

func removeManagedWorktree(ctx context.Context, env Env, cwd, target string, opts worktreeRemoveOptions) (worktreeRemoveResult, error) {
	repo, err := resolveWorktreeRepo(ctx, env, cwd)
	if err != nil {
		return worktreeRemoveResult{}, err
	}
	wt, err := resolveWorktreeTarget(repo, cwd, target)
	if err != nil {
		return worktreeRemoveResult{}, err
	}
	if wt.Main {
		return worktreeRemoveResult{}, &exitError{"cannot remove the main worktree", 1}
	}
	if !opts.Force {
		if !opts.IgnoreSessions {
			sessions := worktreeActiveSessions(ctx, env, repo.worktrees)[wt.Path]
			if len(sessions) > 0 {
				return worktreeRemoveResult{}, &worktreeConflictError{
					reason: "busy",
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
		if wt.Head != nil {
			_, defaultFull := worktreeDefaultBranch(ctx, repo.g)
			mainHead := ""
			if len(repo.worktrees) > 0 && repo.worktrees[0].Main && repo.worktrees[0].Head != nil {
				mainHead = *repo.worktrees[0].Head
			}
			wtRunner := gitRunner{executable: repo.g.executable, repo: wt.Path, env: env}
			unmerged, err := worktreeUnmergedCommits(ctx, wtRunner, defaultFull, mainHead)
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
	if opts.DeleteBranch && wt.Branch != "" {
		defaultShort, _ := worktreeDefaultBranch(ctx, repo.g)
		mainBranch := ""
		if len(repo.worktrees) > 0 && repo.worktrees[0].Main {
			mainBranch = repo.worktrees[0].Branch
		}
		protected := wt.Branch == mainBranch || wt.Branch == defaultShort || wt.Branch == strings.TrimPrefix(defaultShort, "origin/")
		if !protected {
			flag := "-d"
			if opts.Force {
				flag = "-D"
			}
			if err := execFn(repo.mainRoot, []string{"branch", flag, "--", wt.Branch}); err != nil {
				res.Warning = fmt.Sprintf("worktree removed, but branch %s was not deleted (%s)", wt.Branch, err)
			} else {
				res.BranchDeleted = true
			}
		}
	}
	cleanupEmptyManagedWorktreeDirs(repo.mainRoot)
	return res, nil
}

func listManagedWorktrees(ctx context.Context, env Env, cwd string) (worktreeListResult, error) {
	repo, err := resolveWorktreeRepo(ctx, env, cwd)
	if err != nil {
		return worktreeListResult{}, err
	}
	defaultShort, defaultFull := worktreeDefaultBranch(ctx, repo.g)
	sessionsByPath := worktreeActiveSessions(ctx, env, repo.worktrees)
	items := make([]worktreeListItem, len(repo.worktrees))
	for i, w := range repo.worktrees {
		items[i] = worktreeListItem{
			Path:     w.Path,
			Branch:   w.Branch,
			Head:     w.Head,
			Main:     w.Main,
			Sessions: slices.Clone(sessionsByPath[w.Path]),
		}
		runner := gitRunner{executable: repo.g.executable, repo: w.Path, env: env}
		if status, err := runner.run(ctx, "status", "--porcelain=v1", "-b", "-z", "--untracked-files=all", "--"); err == nil {
			header, records := cutStatusBranch(status)
			changes, _ := gitWorktreeState(w.Path, records)
			items[i].Changes = &changes
			if w.Branch != "" {
				items[i].Upstream, items[i].Ahead, items[i].Behind = parseStatusBranch(header)
			}
		}
		if defaultFull != "" && w.Head != nil {
			items[i].Base = defaultShort
			items[i].BaseAhead, items[i].BaseBehind = worktreeBaseDivergence(ctx, repo.g, defaultFull, *w.Head)
		}
	}
	return worktreeListResult{
		Current:       repo.currentRoot,
		Main:          repo.mainRoot,
		DefaultBranch: defaultShort,
		Worktrees:     items,
	}, nil
}
