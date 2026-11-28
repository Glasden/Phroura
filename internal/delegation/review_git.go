package delegation

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"os/exec"
	"path"
	"strconv"
	"strings"
	"time"

	"phroura/internal/gitview"
)

const (
	reviewUnborn     = "unborn"
	reviewPathLimit  = 60
	reviewCleanupTTL = 5 * time.Second
	reviewMarkFile   = "phroura-review"
)

// ErrReviewPathOccupied means the target cannot safely be replaced.
var ErrReviewPathOccupied = errors.New("path occupied")

// ReviewFingerprint identifies the commit and filesystem snapshot of a worktree.
type ReviewFingerprint struct {
	Head string
	Tree string
}

func (f ReviewFingerprint) String() string {
	if f == (ReviewFingerprint{}) {
		return ""
	}
	return f.Head + " " + f.Tree
}

// ParseReviewFingerprint decodes the string stored in a review record.
func ParseReviewFingerprint(s string) (ReviewFingerprint, error) {
	head, tree, ok := strings.Cut(s, " ")
	if !ok || !reviewObjectID(tree) || head != reviewUnborn && (!reviewObjectID(head) || len(head) != len(tree)) {
		return ReviewFingerprint{}, errors.New("invalid review fingerprint")
	}
	return ReviewFingerprint{Head: head, Tree: tree}, nil
}

func reviewObjectID(s string) bool {
	return (len(s) == 40 || len(s) == 64) && strings.Trim(s, "0123456789abcdef") == ""
}

// ReviewBlock describes a worktree and its full starting commit ID.
type ReviewBlock struct {
	Name     string
	Worktree string
	Start    string
}

// ReviewIntegration describes the result of applying blocks in review order.
type ReviewIntegration struct {
	Path              string                       `json:"path"`
	Start             string                       `json:"start,omitempty"`
	Applied           []string                     `json:"applied,omitempty"`
	Error             string                       `json:"error,omitempty"`
	Fingerprint       string                       `json:"fingerprint,omitempty"`
	Mark              string                       `json:"mark,omitempty"`
	BlockFingerprints map[string]ReviewFingerprint `json:"-"`
}

// ReviewTreeChange is one name-status record from a tree comparison.
type ReviewTreeChange struct {
	Status  string `json:"status"`
	Path    string `json:"path"`
	OldPath string `json:"oldPath,omitempty"`
}

type reviewRepo struct {
	root, gitDir, common            string
	rootInfo, commonInfo, adminInfo os.FileInfo
}

func (g Git) reviewRun(ctx context.Context, dir string) gitRun {
	return gitRun{
		git: g, ctx: ctx, dir: dir,
		// Block all transports as well as lazy fetching, including with Git
		// versions that do not recognize GIT_NO_LAZY_FETCH.
		env: []string{"GIT_ALLOW_PROTOCOL="},
		filters: []string{
			"-c", "core.splitIndex=false", "-c", "core.sparseCheckout=false",
			"-c", "gc.auto=0", "-c", "maintenance.auto=false",
			"-c", "submodule.recurse=false", "-c", "worktree.guessRemote=false",
			"-c", "worktree.useRelativePaths=false",
		},
	}
}

func (g Git) reviewRepo(ctx context.Context, worktree string) (reviewRepo, error) {
	r := g.reviewRun(ctx, worktree)
	if worktree == "" {
		return reviewRepo{}, errors.New("missing worktree")
	}
	if g.Path == "" {
		return reviewRepo{}, errors.New("git is unavailable")
	}
	top, err := r.run("rev-parse", "--show-toplevel")
	if err != nil {
		return reviewRepo{}, reviewGitError("not a git worktree", err)
	}
	repo := reviewRepo{root: strings.TrimSuffix(string(top), "\n")}
	requested, requestedErr := os.Stat(worktree)
	resolved, resolvedErr := os.Stat(repo.root)
	if requestedErr != nil || resolvedErr != nil || !os.SameFile(requested, resolved) {
		return reviewRepo{}, errors.New("not the requested worktree root")
	}
	repo.rootInfo = resolved
	r.dir = repo.root
	for _, query := range []struct {
		flag string
		dst  *string
	}{
		{"--absolute-git-dir", &repo.gitDir},
		{"--git-common-dir", &repo.common},
	} {
		out, err := r.run("rev-parse", query.flag)
		if err != nil {
			return reviewRepo{}, reviewGitError("not a git worktree", err)
		}
		*query.dst = strings.TrimSuffix(string(out), "\n")
	}
	if !path.IsAbs(repo.common) {
		repo.common = path.Join(repo.root, repo.common)
	}
	info, err := os.Stat(repo.common)
	if err != nil || !info.IsDir() {
		return reviewRepo{}, errors.New("cannot read git common directory")
	}
	repo.commonInfo = info
	return repo, nil
}

func reviewGitError(reason string, cause error) error {
	switch {
	case errors.Is(cause, gitview.ErrPartialClone), errors.Is(cause, ErrPartialClone):
		return ErrPartialClone
	case errors.Is(cause, context.DeadlineExceeded):
		return context.DeadlineExceeded
	case errors.Is(cause, context.Canceled):
		return context.Canceled
	case reason == ErrReviewPathOccupied.Error():
		return ErrReviewPathOccupied
	default:
		return errors.New(reason)
	}
}

// Place scratch files outside each snapshotted worktree, even if TMPDIR is
// inside one of them. Otherwise add -A would include its own temporary files.
func reviewTemp(roots ...string) (string, error) {
	for _, parent := range []string{path.Clean(os.TempDir()), "/tmp"} {
		if !path.IsAbs(parent) {
			continue
		}
		dir, err := os.Open(parent)
		if err != nil {
			continue
		}
		parent, err = os.Readlink("/proc/self/fd/" + strconv.FormatUint(uint64(dir.Fd()), 10))
		dir.Close()
		if err != nil {
			continue
		}
		inside := false
		for _, root := range roots {
			if strings.HasPrefix(parent+"/", strings.TrimSuffix(path.Clean(root), "/")+"/") {
				inside = true
				break
			}
		}
		if !inside {
			tmp, err := os.MkdirTemp(parent, "phroura-review-")
			if err == nil {
				return tmp, nil
			}
		}
	}
	return "", errors.New("cannot create review scratch directory")
}

func (g Git) reviewView(ctx context.Context, repo reviewRepo, tmp string) (gitRun, error) {
	r := g.reviewRun(ctx, repo.root)
	view, err := gitview.Open(ctx, g.Path, repo.root, path.Join(tmp, ".phroura/run/gitview"), append(g.environment(), r.env...))
	if err != nil {
		return gitRun{}, reviewGitError("git configuration view failed", err)
	}
	r.view = view
	r.filters = append(r.filters, view.ReadFlags()...)
	return r, nil
}

func reviewExit(err error, code int) bool {
	var exit *exec.ExitError
	return errors.As(err, &exit) && exit.ExitCode() == code
}

// reviewSnapshot uses the real object database so a stored tree ID can be
// compared in a later process. The disposable index keeps add and write-tree
// away from the worktree's index, even in a linked worktree.
func reviewSnapshot(r gitRun, index string) (ReviewFingerprint, error) {
	r.env = append(r.env, "GIT_INDEX_FILE="+index)
	head, err := r.run("rev-parse", "--verify", "--quiet", "HEAD")
	parent := strings.TrimSpace(string(head))
	switch {
	case err == nil && reviewObjectID(parent):
	case reviewExit(err, 1):
		if _, err := r.run("symbolic-ref", "--quiet", "HEAD"); err != nil {
			return ReviewFingerprint{}, reviewGitError("cannot read HEAD", err)
		}
		parent = reviewUnborn
	default:
		return ReviewFingerprint{}, reviewGitError("cannot read HEAD", err)
	}
	base := parent
	if parent == reviewUnborn {
		base = "--empty"
	}
	if _, err := r.run("read-tree", base); err != nil {
		return ReviewFingerprint{}, reviewGitError("cannot read starting tree", err)
	}
	if _, err := r.run("add", "-A"); err != nil {
		return ReviewFingerprint{}, reviewGitError("cannot snapshot worktree", err)
	}
	tree, err := r.run("write-tree")
	if err != nil {
		return ReviewFingerprint{}, reviewGitError("cannot write snapshot tree", err)
	}
	return ParseReviewFingerprint(parent + " " + strings.TrimSpace(string(tree)))
}

// ReviewFingerprint captures the contents at a worktree root using a disposable index.
func (g Git) ReviewFingerprint(ctx context.Context, worktree string) (ReviewFingerprint, error) {
	repo, err := g.reviewRepo(ctx, worktree)
	if err != nil {
		return ReviewFingerprint{}, err
	}
	tmp, err := reviewTemp(repo.root, repo.common)
	if err != nil {
		return ReviewFingerprint{}, err
	}
	defer os.RemoveAll(tmp)
	r, err := g.reviewView(ctx, repo, tmp)
	if err != nil {
		return ReviewFingerprint{}, err
	}
	defer r.close()
	return reviewSnapshot(r, path.Join(tmp, "index"))
}

// ExtractReviewPatch writes a binary-capable diff from start and returns the
// fingerprint of the exact tree in that diff. An empty start denotes an unborn
// branch. The caller supplies storage for the patch.
func (g Git) ExtractReviewPatch(ctx context.Context, worktree, start string, dst io.Writer) (ReviewFingerprint, error) {
	repo, err := g.reviewRepo(ctx, worktree)
	if err != nil {
		return ReviewFingerprint{}, err
	}
	tmp, err := reviewTemp(repo.root, repo.common)
	if err != nil {
		return ReviewFingerprint{}, err
	}
	defer os.RemoveAll(tmp)
	return g.extractReviewPatch(ctx, repo, tmp, start, dst)
}

func (g Git) extractReviewPatch(ctx context.Context, repo reviewRepo, tmp, start string, dst io.Writer) (ReviewFingerprint, error) {
	r, err := g.reviewView(ctx, repo, tmp)
	if err != nil {
		return ReviewFingerprint{}, err
	}
	defer r.close()
	if dst == nil || (start != "" && start != reviewUnborn && !reviewObjectID(start)) {
		return ReviewFingerprint{}, errors.New("invalid review patch input")
	}
	index, err := os.MkdirTemp(tmp, "index-")
	if err != nil {
		return ReviewFingerprint{}, errors.New("cannot create temporary index")
	}
	defer os.RemoveAll(index)
	indexFile := path.Join(index, "index")
	if start == "" || start == reviewUnborn {
		emptyIndex := r
		emptyIndex.env = append(emptyIndex.env, "GIT_INDEX_FILE="+indexFile)
		if _, err := emptyIndex.run("read-tree", "--empty"); err != nil {
			return ReviewFingerprint{}, reviewGitError("cannot read empty tree", err)
		}
		empty, err := emptyIndex.run("write-tree")
		if err != nil {
			return ReviewFingerprint{}, reviewGitError("cannot write empty tree", err)
		}
		start = strings.TrimSpace(string(empty))
	} else {
		start += "^{commit}"
	}
	fingerprint, err := reviewSnapshot(r, indexFile)
	if err != nil {
		return ReviewFingerprint{}, err
	}
	if err := r.runIO(nil, dst, "diff", "--binary", "--full-index", "--no-color", "--no-ext-diff",
		"--no-textconv", "--find-renames", "--src-prefix=a/", "--dst-prefix=b/", "--no-relative",
		"--ignore-submodules=dirty", start, fingerprint.Tree, "--"); err != nil {
		return ReviewFingerprint{}, reviewGitError("cannot extract patch", err)
	}
	return fingerprint, nil
}

func newestReviewStart(r gitRun, blocks []ReviewBlock) (string, error) {
	verified := make(map[string]bool, len(blocks))
	for _, block := range blocks {
		if verified[block.Start] {
			continue
		}
		if _, err := r.run("rev-parse", "--verify", "--quiet", block.Start+"^{commit}"); err != nil {
			return "", reviewGitError("no common start", err)
		}
		verified[block.Start] = true
	}
	for _, candidate := range blocks {
		newest := true
		for _, block := range blocks {
			if block.Start == candidate.Start {
				continue
			}
			if _, err := r.run("merge-base", "--is-ancestor", block.Start, candidate.Start); err != nil {
				if !reviewExit(err, 1) {
					return "", reviewGitError("no common start", err)
				}
				newest = false
				break
			}
		}
		if newest {
			return candidate.Start, nil
		}
	}
	return "", errors.New("no common start")
}

func validReviewTarget(target string) bool {
	return path.IsAbs(target) && target != "/" && path.Clean(target) == target
}

// Git's administrative worktree commands need the real common directory for
// their registration and back-pointers. Detached --no-checkout does not read
// worktree content, and --force removal skips the dirty check. Both still get
// the fixed hook, fsmonitor, maintenance and transport overrides.
func (g Git) reviewWorktree(ctx context.Context, repo reviewRepo, args ...string) error {
	info, err := os.Stat(repo.common)
	if err != nil || !os.SameFile(info, repo.commonInfo) {
		return errors.New("git common directory changed")
	}
	registrations, err := os.Lstat(path.Join(repo.common, "worktrees"))
	if !errors.Is(err, os.ErrNotExist) && (err != nil || !registrations.IsDir()) {
		return errors.New("invalid worktree registration directory")
	}
	r := g.reviewRun(ctx, repo.common)
	argv := append([]string{"--git-dir=" + repo.common, "worktree"}, args...)
	_, err = r.run(argv...)
	return err
}

func (g Git) removeReviewWorktree(ctx context.Context, repo reviewRepo, target, mark string) (bool, error) {
	info, err := os.Lstat(target)
	if err != nil || !os.SameFile(repo.rootInfo, info) || !repo.matchesReviewMark(mark) {
		return false, ErrReviewPathOccupied
	}
	if err := g.reviewWorktree(ctx, repo, "remove", "--force", "--", target); err != nil {
		return false, reviewGitError("cannot remove integration tree", err)
	}
	if err := g.reviewWorktree(ctx, repo, "prune"); err != nil {
		return true, reviewGitError("cannot prune worktrees", err)
	}
	return true, nil
}

// Confirm both sides of Git's registration, avoiding short-name lookup, main
// worktrees, symlink targets and .git files that point at another worktree.
func (g Git) registeredReviewRepo(ctx context.Context, target string) (reviewRepo, error) {
	info, err := os.Lstat(target)
	if err != nil || !info.IsDir() {
		return reviewRepo{}, ErrReviewPathOccupied
	}
	dotGit := path.Join(target, ".git")
	dotGitInfo, err := os.Lstat(dotGit)
	if err != nil || !dotGitInfo.Mode().IsRegular() {
		return reviewRepo{}, ErrReviewPathOccupied
	}
	repo, err := g.reviewRepo(ctx, target)
	if err != nil {
		return reviewRepo{}, reviewGitError("path occupied", err)
	}
	parentInfo, parentErr := os.Stat(path.Dir(repo.gitDir))
	adminInfo, adminErr := os.Lstat(repo.gitDir)
	registrationInfo, registrationErr := os.Lstat(path.Join(repo.common, "worktrees"))
	if !os.SameFile(info, repo.rootInfo) || parentErr != nil ||
		adminErr != nil || !adminInfo.IsDir() ||
		registrationErr != nil || !registrationInfo.IsDir() || !os.SameFile(parentInfo, registrationInfo) {
		return reviewRepo{}, ErrReviewPathOccupied
	}
	admin, err := os.OpenRoot(repo.gitDir)
	if err != nil {
		return reviewRepo{}, ErrReviewPathOccupied
	}
	defer admin.Close()
	opened, err := admin.Stat(".")
	if err != nil || !os.SameFile(adminInfo, opened) {
		return reviewRepo{}, ErrReviewPathOccupied
	}
	repo.adminInfo = opened
	name := "gitdir"
	backlinkInfo, err := admin.Lstat(name)
	if err != nil || !backlinkInfo.Mode().IsRegular() {
		return reviewRepo{}, ErrReviewPathOccupied
	}
	backlink, err := openFactsFile(admin, name)
	if err != nil {
		return reviewRepo{}, ErrReviewPathOccupied
	}
	defer backlink.Close()
	actual, err := backlink.Stat()
	if err != nil || !os.SameFile(backlinkInfo, actual) {
		return reviewRepo{}, ErrReviewPathOccupied
	}
	const maxGitPath = 64 << 10
	out, err := io.ReadAll(io.LimitReader(backlink, maxGitPath+1))
	if err != nil || len(out) > maxGitPath {
		return reviewRepo{}, ErrReviewPathOccupied
	}
	pointer := strings.TrimSuffix(string(out), "\n")
	if pointer == "" {
		return reviewRepo{}, ErrReviewPathOccupied
	}
	if !path.IsAbs(pointer) {
		pointer = path.Join(repo.gitDir, pointer)
	}
	backRoot, err := os.Stat(path.Dir(pointer))
	if err != nil || path.Base(pointer) != ".git" || !os.SameFile(info, backRoot) {
		return reviewRepo{}, ErrReviewPathOccupied
	}
	return repo, nil
}

func validReviewMark(mark string) bool {
	return len(mark) == 32 && strings.Trim(mark, "0123456789abcdef") == ""
}

func (repo reviewRepo) openReviewAdmin() (*os.Root, error) {
	entry, err := os.Lstat(repo.gitDir)
	if err != nil || !os.SameFile(repo.adminInfo, entry) {
		return nil, ErrReviewPathOccupied
	}
	admin, err := os.OpenRoot(repo.gitDir)
	if err != nil {
		return nil, err
	}
	opened, err := admin.Stat(".")
	if err != nil || !os.SameFile(entry, opened) {
		admin.Close()
		return nil, ErrReviewPathOccupied
	}
	return admin, nil
}

func (repo reviewRepo) writeReviewMark(mark string) error {
	admin, err := repo.openReviewAdmin()
	if err != nil {
		return err
	}
	defer admin.Close()
	f, err := admin.OpenFile(reviewMarkFile, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = f.WriteString(mark)
	return errors.Join(err, f.Close())
}

func (repo reviewRepo) matchesReviewMark(mark string) bool {
	if !validReviewMark(mark) {
		return false
	}
	admin, err := repo.openReviewAdmin()
	if err != nil {
		return false
	}
	defer admin.Close()
	entry, err := admin.Lstat(reviewMarkFile)
	if err != nil || !entry.Mode().IsRegular() || entry.Size() != int64(len(mark)) {
		return false
	}
	f, err := openFactsFile(admin, reviewMarkFile)
	if err != nil {
		return false
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(entry, opened) {
		return false
	}
	data, err := io.ReadAll(io.LimitReader(f, int64(len(mark))+1))
	return err == nil && string(data) == mark
}

func (g Git) reviewPath(ctx context.Context, repo reviewRepo, target string, previous ReviewFingerprint, mark string) (*reviewRepo, error) {
	_, err := os.Lstat(target)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil || previous == (ReviewFingerprint{}) {
		return nil, ErrReviewPathOccupied
	}
	registered, err := g.registeredReviewRepo(ctx, target)
	if err != nil {
		return nil, err
	}
	if !os.SameFile(repo.commonInfo, registered.commonInfo) || !registered.matchesReviewMark(mark) {
		return nil, ErrReviewPathOccupied
	}
	fingerprint, err := g.ReviewFingerprint(ctx, target)
	if err != nil {
		return nil, reviewGitError("path occupied", err)
	}
	if fingerprint != previous {
		return nil, ErrReviewPathOccupied
	}
	return &registered, nil
}

// CheckReviewIntegrationPath is the non-removing occupancy check for review registration.
// BuildReviewIntegration performs the check again immediately before replacing a worktree.
func (g Git) CheckReviewIntegrationPath(ctx context.Context, worktree, target string, previous ReviewFingerprint, mark string) error {
	if !validReviewTarget(target) {
		return ErrReviewPathOccupied
	}
	repo, err := g.reviewRepo(ctx, worktree)
	if err != nil {
		return err
	}
	_, err = g.reviewPath(ctx, repo, target, previous, mark)
	return err
}

// lockReviewParent serializes Phroura builds and removals sharing the managed
// directory, without creating a lock file inside any worktree.
func lockReviewParent(target string) (*os.File, error) {
	parent, err := os.Open(path.Dir(target))
	if err != nil {
		return nil, errors.New("cannot open integration parent")
	}
	if err := lockFile(parent, true); err != nil {
		parent.Close()
		if lockBusy(err) {
			return nil, errors.New("integration tree is busy")
		}
		return nil, errors.New("cannot lock integration parent")
	}
	return parent, nil
}

// BuildReviewIntegration creates a detached linked worktree and applies blocks
// in order. Replacement requires both the previous fingerprint and mark.
// BlockFingerprints contains the exact snapshots from which patches were made.
func (g Git) BuildReviewIntegration(ctx context.Context, target string, blocks []ReviewBlock, previous ReviewFingerprint, previousMark string) (result ReviewIntegration) {
	result.Path = target
	fail := func(reason string, err error) ReviewIntegration {
		result.Error = reviewGitError(reason, err).Error()
		return result
	}
	if !validReviewTarget(target) {
		return fail("path occupied", nil)
	}
	if len(blocks) == 0 {
		return fail("no common start", nil)
	}
	repos := make([]reviewRepo, 0, len(blocks))
	roots := []string{target}
	for _, block := range blocks {
		repo, err := g.reviewRepo(ctx, block.Worktree)
		if err != nil {
			return fail(block.Name+": cannot read worktree", err)
		}
		if len(repos) > 0 && !os.SameFile(repos[0].commonInfo, repo.commonInfo) {
			return fail("blocks are in different repositories", nil)
		}
		if !reviewObjectID(block.Start) {
			return fail("no common start", nil)
		}
		if strings.HasPrefix(repo.root+"/", target+"/") {
			return fail("path occupied", nil)
		}
		repos, roots = append(repos, repo), append(roots, repo.root)
	}
	tmp, err := reviewTemp(append(roots, repos[0].common)...)
	if err != nil {
		return fail(err.Error(), nil)
	}
	defer os.RemoveAll(tmp)
	view, err := g.reviewView(ctx, repos[0], tmp)
	if err != nil {
		return fail("git configuration view failed", err)
	}
	start, err := newestReviewStart(view, blocks)
	view.close()
	if err != nil {
		return fail("no common start", err)
	}
	result.Start = start

	result.BlockFingerprints = make(map[string]ReviewFingerprint, len(blocks))
	patches := make([]*os.File, 0, len(blocks))
	for i, block := range blocks {
		patch, err := os.CreateTemp(tmp, "patch-")
		if err != nil {
			return fail("cannot create patch file", nil)
		}
		defer patch.Close()
		fingerprint, err := g.extractReviewPatch(ctx, repos[i], tmp, block.Start, patch)
		if err != nil {
			return fail(block.Name+": cannot extract patch", err)
		}
		result.BlockFingerprints[block.Name] = fingerprint
		patches = append(patches, patch)
	}
	if err := os.MkdirAll(path.Dir(target), 0777); err != nil {
		return fail("cannot create integration parent", nil)
	}
	parent, err := lockReviewParent(target)
	if err != nil {
		return fail(err.Error(), nil)
	}
	defer parent.Close()
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		return fail("cannot generate integration marker", err)
	}
	mark := hex.EncodeToString(random[:])
	repo := repos[0]
	occupied, err := g.reviewPath(ctx, repo, target, previous, previousMark)
	if err != nil {
		return fail("path occupied", err)
	}
	if occupied != nil {
		if _, err := g.removeReviewWorktree(ctx, *occupied, target, previousMark); err != nil {
			return fail(err.Error(), err)
		}
	}

	// worktree add accepts an existing empty directory. Reserve the path
	// ourselves so an unrelated empty directory still counts as occupied.
	if err := os.Mkdir(target, 0777); err != nil {
		if errors.Is(err, os.ErrExist) {
			return fail("path occupied", nil)
		}
		return fail("cannot create integration directory", nil)
	}
	reserved, _ := os.Lstat(target)
	defer func() {
		if result.Error == "" {
			return
		}
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), reviewCleanupTTL)
		defer cancel()
		info, err := os.Lstat(target)
		if errors.Is(err, os.ErrNotExist) {
			return
		}
		if err == nil && reserved != nil && os.SameFile(reserved, info) {
			registered, registrationErr := g.registeredReviewRepo(cleanup, target)
			if registrationErr == nil && os.SameFile(repo.commonInfo, registered.commonInfo) {
				_, err = g.removeReviewWorktree(cleanup, registered, target, mark)
			} else {
				err = os.Remove(target) // Only an empty reservation can be removed this way.
			}
			if err == nil {
				return
			}
		}
		result.Error += " (could not clean up integration tree)"
	}()

	if err := g.reviewWorktree(ctx, repo, "add", "--detach", "--no-checkout", "--", target, start); err != nil {
		return fail("cannot add integration worktree", err)
	}
	integration, err := g.registeredReviewRepo(ctx, target)
	if err != nil || !os.SameFile(repo.commonInfo, integration.commonInfo) {
		return fail("cannot verify integration worktree", err)
	}
	if err := integration.writeReviewMark(mark); err != nil {
		return fail("cannot mark integration worktree", err)
	}
	result.Mark = mark
	if block, err := g.applyReviewPatches(ctx, integration, tmp, start, blocks, patches, &result.Applied); err != nil {
		return fail(block, err)
	}
	fingerprint, err := g.ReviewFingerprint(ctx, target)
	if err != nil {
		return fail("cannot fingerprint integration tree", err)
	}
	result.Fingerprint = fingerprint.String()
	return result
}

func (g Git) applyReviewPatches(ctx context.Context, repo reviewRepo, tmp, start string, blocks []ReviewBlock, patches []*os.File, applied *[]string) (string, error) {
	r, err := g.reviewView(ctx, repo, tmp)
	if err != nil {
		return "git configuration view failed", err
	}
	defer r.close()
	// HEAD is already detached at start. Only the new worktree and its real
	// index need to be filled. The symlink to the index in the view is unused.
	r.env = append(r.env, "GIT_INDEX_FILE="+path.Join(repo.gitDir, "index"))
	if _, err := r.run("read-tree", "--reset", "-u", "--no-recurse-submodules", start); err != nil {
		return "cannot check out integration start", err
	}

	// Git apply -N can replace existing entries with intent-to-add entries,
	// and even discard the rest of the index. Keep its index disposable.
	apply := r
	apply.env = append(append([]string(nil), r.env...), "GIT_INDEX_FILE="+path.Join(tmp, "apply-index"))
	for i, patch := range patches {
		length, err := patch.Seek(0, io.SeekCurrent)
		if err != nil {
			return blocks[i].Name + ": cannot read patch", err
		}
		if length > 0 {
			if _, err := apply.run("read-tree", start); err != nil {
				return blocks[i].Name + ": cannot prepare patch index", err
			}
			if _, err := patch.Seek(0, io.SeekStart); err != nil {
				return blocks[i].Name + ": cannot read patch", err
			}
			if err := apply.runIO(patch, io.Discard, "-c", "apply.ignoreWhitespace=no", "apply",
				"--binary", "--intent-to-add", "--whitespace=nowarn", "-"); err != nil {
				return blocks[i].Name + ": patch does not apply", err
			}
		}
		*applied = append(*applied, blocks[i].Name)
	}
	untracked, size, err := reviewOutputFile(r, tmp, "ls-files", "--others", "-z")
	if err != nil {
		return "cannot list new integration paths", err
	}
	defer untracked.Close()
	if size > 0 {
		if err := r.runIO(untracked, io.Discard, "add", "--intent-to-add", "--force",
			"--pathspec-from-file=-", "--pathspec-file-nul"); err != nil {
			return "cannot mark new integration paths", err
		}
	}
	return "", nil
}

func reviewOutputFile(r gitRun, tmp string, args ...string) (*os.File, int64, error) {
	output, err := os.CreateTemp(tmp, "output-")
	if err != nil {
		return nil, 0, err
	}
	if err := r.runIO(nil, output, args...); err != nil {
		output.Close()
		return nil, 0, err
	}
	size, err := output.Seek(0, io.SeekCurrent)
	if err == nil {
		_, err = output.Seek(0, io.SeekStart)
	}
	if err != nil {
		output.Close()
		return nil, 0, err
	}
	return output, size, nil
}

// RemoveReviewIntegration removes a registered linked worktree only when its
// fingerprint and mark still match. A missing or changed target returns false.
// A prune failure after removal returns true and an error.
func (g Git) RemoveReviewIntegration(ctx context.Context, target string, expected ReviewFingerprint, mark string) (bool, error) {
	if !validReviewTarget(target) {
		return false, ErrReviewPathOccupied
	}
	if _, err := os.Lstat(target); errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	parent, err := lockReviewParent(target)
	if err != nil {
		return false, err
	}
	defer parent.Close()
	repo, err := g.registeredReviewRepo(ctx, target)
	if err != nil {
		return false, err
	}
	if !repo.matchesReviewMark(mark) {
		return false, nil
	}
	actual, err := g.ReviewFingerprint(ctx, target)
	if err != nil || actual != expected {
		return false, err
	}
	return g.removeReviewWorktree(ctx, repo, target, mark)
}

// ReviewTreeChanges compares stored tree IDs, returning up to 60 name-status
// records and the exact number of remaining records.
func (g Git) ReviewTreeChanges(ctx context.Context, worktree, before, after string) ([]ReviewTreeChange, int, error) {
	if !reviewObjectID(before) || !reviewObjectID(after) || len(before) != len(after) {
		return nil, 0, errors.New("invalid review tree IDs")
	}
	repo, err := g.reviewRepo(ctx, worktree)
	if err != nil {
		return nil, 0, err
	}
	tmp, err := reviewTemp(repo.root, repo.common)
	if err != nil {
		return nil, 0, err
	}
	defer os.RemoveAll(tmp)
	r, err := g.reviewView(ctx, repo, tmp)
	if err != nil {
		return nil, 0, err
	}
	defer r.close()
	out, _, err := reviewOutputFile(r, tmp, "diff-tree", "-r", "-z", "--no-commit-id", "--name-status", "--no-color",
		"--no-ext-diff", "--no-textconv", "--find-renames", "--ignore-submodules=dirty",
		before+"^{tree}", after+"^{tree}", "--")
	if err != nil {
		return nil, 0, reviewGitError("cannot compare review trees", err)
	}
	defer out.Close()
	return parseReviewTreeChanges(bufio.NewReader(out))
}

func parseReviewTreeChanges(fields *bufio.Reader) ([]ReviewTreeChange, int, error) {
	changes := make([]ReviewTreeChange, 0, reviewPathLimit)
	more := 0
	for {
		status, err := fields.ReadString(0)
		if err == io.EOF && status == "" {
			return changes, more, nil
		}
		if err != nil || len(status) < 2 {
			return nil, 0, errors.New("invalid git name-status output")
		}
		name, err := fields.ReadString(0)
		if err != nil || len(name) < 2 {
			return nil, 0, errors.New("invalid git name-status output")
		}
		change := ReviewTreeChange{Status: strings.TrimSuffix(status, "\x00"), Path: strings.TrimSuffix(name, "\x00")}
		if status[0] == 'R' || status[0] == 'C' {
			newName, err := fields.ReadString(0)
			if err != nil || len(newName) < 2 {
				return nil, 0, errors.New("invalid git name-status output")
			}
			change.OldPath, change.Path = change.Path, strings.TrimSuffix(newName, "\x00")
		}
		if len(changes) == reviewPathLimit {
			more++
		} else {
			changes = append(changes, change)
		}
	}
}
