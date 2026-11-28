package delegation

import (
	"bytes"
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"os/exec"
	"path"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"phroura/internal/proto"
)

const (
	factsBudget   = 3 * time.Second
	maxFactsPaths = 2000
	maxFactsFile  = 8 << 20
	maxGitOutput  = 16 << 20
)

// Git runs a trusted executable with interactive prompts and lazy fetching disabled.
// Serve supplies OpenReadView to isolate repository configuration. CLI callers
// use the existing filter overrides in their own process.
type Git struct {
	Path         string
	Env          []string
	OpenReadView func(ctx context.Context, executable, worktree string, env []string) (GitReadView, error)
}

// GitReadView supplies the environment and options for one bounded facts read.
type GitReadView interface {
	Environment([]string) []string
	ReadFlags() []string
	IsTemporaryPath(string) bool
	Close()
}

var ErrPartialClone = errors.New("partial clone")

type gitRun struct {
	git     Git
	ctx     context.Context
	dir     string
	filters []string
	view    GitReadView
	env     []string
}

func (g Git) environment() []string {
	env := g.Env
	if env == nil {
		env = os.Environ()
	}
	out := make([]string, 0, len(env)+4)
	for _, s := range env {
		if !strings.HasPrefix(s, "GIT_") && !strings.HasPrefix(s, "LC_ALL=") {
			out = append(out, s)
		}
	}
	return append(out, "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0", "GIT_NO_LAZY_FETCH=1", "LC_ALL=C")
}

type boundedOutput struct {
	buf      bytes.Buffer
	exceeded bool
}

func (b *boundedOutput) Write(p []byte) (int, error) {
	if len(p) > maxGitOutput-b.buf.Len() {
		b.exceeded = true
		return 0, errors.New("git output limit exceeded")
	}
	return b.buf.Write(p)
}
func (r *gitRun) run(args ...string) ([]byte, error) {
	var output boundedOutput
	err := r.runIO(nil, &output, args...)
	if err != nil && errors.Is(err, r.ctx.Err()) {
		return nil, err
	}
	if output.exceeded {
		return nil, errors.New("git output limit exceeded")
	}
	return output.buf.Bytes(), err
}

func (r *gitRun) runIO(input io.Reader, output io.Writer, args ...string) error {
	if r.git.Path == "" {
		return errors.New("git is unavailable")
	}
	flags := []string{"--no-pager", "--no-optional-locks", "--literal-pathspecs", "-c", "core.fsmonitor=false", "-c", "core.hooksPath=/dev/null", "-c", "core.untrackedCache=false", "-c", "core.quotePath=false", "-C", r.dir}
	flags = append(flags, r.filters...)
	flags = append(flags, args...)
	cmd := exec.CommandContext(r.ctx, r.git.Path, flags...)
	cmd.Env = r.git.environment()
	if r.view != nil {
		cmd.Env = r.view.Environment(cmd.Env)
	}
	cmd.Env = append(cmd.Env, r.env...)
	cmd.WaitDelay = 100 * time.Millisecond
	if input == nil {
		null, err := os.Open(os.DevNull)
		if err != nil {
			return err
		}
		defer null.Close()
		input = null
	}
	cmd.Stdin = input
	cmd.Stdout = output
	cmd.Stderr = io.Discard
	err := cmd.Run()
	if r.ctx.Err() != nil {
		return r.ctx.Err()
	}
	return err
}

func (r *gitRun) discoverFilters() error {
	out, err := r.run("config", "-z", "--get-regexp", `^(filter\.|extensions\.partialclone$|remote\..*\.promisor$)`)
	if err != nil {
		var e *exec.ExitError
		if !errors.As(err, &e) || e.ExitCode() != 1 {
			return err
		}
	}
	seen := map[string]bool{}
	for _, record := range strings.Split(string(out), "\x00") {
		key, value, hasValue := strings.Cut(record, "\n")
		if key == "extensions.partialclone" && value != "" {
			return ErrPartialClone
		}
		if strings.HasPrefix(key, "remote.") && strings.HasSuffix(key, ".promisor") && !falsePromisor(value, hasValue) {
			return ErrPartialClone
		}
		if !strings.HasPrefix(key, "filter.") {
			continue
		}
		name := strings.TrimPrefix(key, "filter.")
		dot := strings.LastIndexByte(name, '.')
		if dot <= 0 {
			continue
		}
		name = name[:dot]
		if seen[name] {
			continue
		}
		seen[name] = true
		for _, setting := range []string{"clean=", "smudge=", "process=", "required=false"} {
			r.filters = append(r.filters, "-c", "filter."+name+"."+setting)
		}
	}
	return nil
}

// falsePromisor accepts only explicit false spellings and integer zero,
// optionally signed, hexadecimal or scaled by Git's k/m/g suffixes.
func falsePromisor(value string, hasValue bool) bool {
	if !hasValue {
		return false
	}
	value = strings.ToLower(strings.TrimSpace(value))
	switch value {
	case "", "false", "no", "off":
		return true
	}
	if strings.HasSuffix(value, "k") || strings.HasSuffix(value, "m") || strings.HasSuffix(value, "g") {
		value = value[:len(value)-1]
	}
	if strings.HasPrefix(value, "+") || strings.HasPrefix(value, "-") {
		value = value[1:]
	}
	value = strings.TrimPrefix(value, "0x")
	if value == "" {
		return false
	}
	for _, digit := range value {
		if digit != '0' {
			return false
		}
	}
	return true
}

func (r *gitRun) openView() error {
	v, err := r.git.OpenReadView(r.ctx, r.git.Path, r.dir, r.git.environment())
	if err != nil {
		return err
	}
	r.view, r.filters = v, v.ReadFlags()
	return nil
}

func (r *gitRun) close() {
	if r.view != nil {
		r.view.Close()
	}
}

// start resolves the root as a layout query, then prepares the reader for it.
func (r *gitRun) start() error {
	if r.git.OpenReadView == nil {
		if err := r.discoverFilters(); err != nil {
			return err
		}
	}
	out, err := r.run("rev-parse", "--show-toplevel")
	if err != nil {
		return err
	}
	r.dir = strings.TrimSuffix(string(out), "\n")
	if r.git.OpenReadView != nil {
		return r.openView()
	}
	return nil
}

func unavailable(err error) bool {
	var e *exec.Error
	var p *os.PathError
	return errors.As(err, &e) || errors.As(err, &p)
}

// Toplevel returns the work tree root without executing repository-configured programs.
func (g Git) Toplevel(ctx context.Context, dir string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, factsBudget)
	defer cancel()
	r := gitRun{git: g, ctx: ctx, dir: dir}
	defer r.close()
	if err := r.start(); err != nil {
		return "", err
	}
	return r.dir, nil
}

// Snapshot records dirty blob hashes under a bounded time and path budget.
func (g Git) Snapshot(ctx context.Context, cwd string, now time.Time) proto.FactsSnapshot {
	ctx, cancel := context.WithTimeout(ctx, factsBudget)
	defer cancel()
	at := now.UTC().Format(time.RFC3339Nano)
	failure := func(msg string) proto.FactsSnapshot { return proto.FactsSnapshot{At: at, Error: msg} }
	r := gitRun{git: g, ctx: ctx, dir: cwd}
	defer r.close()
	if err := r.start(); err != nil {
		if errors.Is(err, ErrPartialClone) {
			return failure("partial clone")
		}
		if ctx.Err() != nil {
			return failure("timed out")
		}
		if g.Path == "" || unavailable(err) {
			return failure("git is unavailable")
		}
		return failure("not a git repository")
	}
	s := proto.FactsSnapshot{At: at, Root: r.dir, Dirty: map[string]string{}}
	format, err := r.run("rev-parse", "--show-object-format")
	if err != nil {
		if ctx.Err() != nil {
			return failure("timed out")
		}
		return failure("cannot read git object format")
	}
	s.Format = strings.TrimSpace(string(format))
	// Before Git 2.29 rev-parse echoes this unknown option, and SHA-1 is
	// the only supported object format.
	if r.view != nil && s.Format == "--show-object-format" {
		s.Format = "sha1"
	}
	if s.Format != "sha1" && s.Format != "sha256" {
		return failure("unsupported git object format")
	}
	if head, err := r.run("rev-parse", "--verify", "HEAD"); err == nil {
		s.Head = strings.TrimSpace(string(head))
	} else if ctx.Err() != nil {
		s.Partial = true
		return s
	}
	if branch, err := r.run("symbolic-ref", "--short", "-q", "HEAD"); err == nil {
		s.Branch = strings.TrimSuffix(string(branch), "\n")
	} else if ctx.Err() != nil {
		s.Partial = true
		return s
	}
	status, err := r.run("status", "--porcelain=v2", "-z", "--untracked-files=all", "--ignore-submodules=all")
	if err != nil {
		s.Partial = true
		return s
	}
	paths, partial := statusPaths(status, r.view)
	s.Partial = partial
	fsRoot, complete, err := openRootWithinBudget(ctx, s.Root)
	if !complete {
		if ctx.Err() != nil {
			return failure("timed out")
		}
		s.Partial = true
		return s
	}
	if err != nil {
		return failure("cannot open work tree")
	}
	defer fsRoot.Close()
	for _, p := range paths {
		if ctx.Err() != nil {
			s.Partial = true
			break
		}
		reader := readContent
		value, complete := withinBudget(ctx, func() string { return blobHash(fsRoot, p, s.Format, reader) })
		if !complete {
			value = proto.FactsUnknown
		}
		s.Dirty[p] = value
		if value == proto.FactsUnknown {
			s.Partial = true
		}
		if !complete {
			break
		}
	}
	if ctx.Err() != nil {
		s.Partial = true
	}
	return s
}

func statusPaths(data []byte, view GitReadView) ([]string, bool) {
	var paths []string
	seen := map[string]bool{}
	partial := false
	add := func(p string) bool {
		if p == "" {
			partial = true
			return true
		}
		if seen[p] {
			return true
		}
		if len(paths) >= maxFactsPaths {
			partial = true
			return false
		}
		seen[p] = true
		paths = append(paths, p)
		return true
	}
	entries := bytes.Split(data, []byte{0})
	for i := 0; i < len(entries); i++ {
		s := string(entries[i])
		if s == "" {
			continue
		}
		var p string
		switch s[0] {
		case '?':
			if len(s) >= 2 {
				p = s[2:]
			}
			if view != nil && view.IsTemporaryPath(p) {
				continue
			}
		case '1':
			fields := strings.SplitN(s, " ", 9)
			if len(fields) == 9 {
				p = fields[8]
			}
		case '2':
			fields := strings.SplitN(s, " ", 10)
			if len(fields) == 10 {
				p = fields[9]
			}
			if !add(p) {
				return paths, partial
			}
			i++
			if i >= len(entries) {
				return paths, true
			}
			p = string(entries[i])
		case 'u':
			fields := strings.SplitN(s, " ", 11)
			if len(fields) == 11 {
				p = fields[10]
			}
		default:
			continue
		}
		if !add(p) {
			break
		}
	}
	sort.Strings(paths)
	return paths, partial
}

// readContent is replaceable by package tests to model an uncancellable file read.
var readContent = readRootContent
var openFactsContentFile = openFactsFile

// readRootContent rejects stable intermediate symlinks. A concurrent replacement
// after the prefix checks can still redirect a read to another file within this
// root, but os.Root confines it to the work tree. Facts describe one observation;
// the child can also change ordinary work tree content before or after it.
func readRootContent(root *os.Root, p string) ([]byte, error) {
	segments := strings.Split(p, "/")
	for i, segment := range segments {
		if segment == "" || segment == "." || segment == ".." {
			return nil, os.ErrNotExist
		}
		if i == len(segments)-1 {
			break
		}
		info, err := root.Lstat(strings.Join(segments[:i+1], "/"))
		if err != nil {
			return nil, err
		}
		// Git never traverses a symlink to find a tracked path below it.
		if !info.IsDir() {
			return nil, os.ErrNotExist
		}
	}
	info, err := root.Lstat(p)
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		target, err := root.Readlink(p)
		return []byte(target), err
	}
	if !info.Mode().IsRegular() || info.Size() > maxFactsFile {
		return nil, errors.New("file is unreadable or too large")
	}
	f, err := openFactsContentFile(root, p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !opened.Mode().IsRegular() {
		return nil, errors.New("not a regular file")
	}
	if !os.SameFile(info, opened) {
		return nil, errors.New("file changed while opening")
	}
	data, err := io.ReadAll(io.LimitReader(f, maxFactsFile+1))
	if len(data) > maxFactsFile {
		return nil, errors.New("file too large")
	}
	return data, err
}

// The limit includes abandoned operations until their workers actually finish.
// Tests may lower it while no collection is being started concurrently.
var factsWorkLimit = 16
var factsWorkMu sync.Mutex
var factsWorkCount int

func acquireFactsWork() bool {
	factsWorkMu.Lock()
	defer factsWorkMu.Unlock()
	if factsWorkCount >= factsWorkLimit {
		return false
	}
	factsWorkCount++
	return true
}
func releaseFactsWork() {
	factsWorkMu.Lock()
	factsWorkCount--
	factsWorkMu.Unlock()
}

// withinBudget bounds uncancellable work and returns immediately if its process
// quota is full. Optional cleanup belongs to the worker if the caller abandons
// its result, including a result offered just before the deadline. The decision
// handshake keeps those already-ready values from being left unclaimed.
func withinBudget[T any](ctx context.Context, work func() T, cleanup ...func(T)) (T, bool) {
	var zero T
	if ctx.Err() != nil || !acquireFactsWork() {
		return zero, false
	}
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(releaseFactsWork) }
	if ctx.Err() != nil {
		release()
		return zero, false
	}
	var mu sync.Mutex
	var value T
	abandoned := false
	ready, decided := make(chan struct{}), make(chan struct{})
	dispose := func(result T) {
		if len(cleanup) > 0 && cleanup[0] != nil {
			cleanup[0](result)
		}
	}
	go func() {
		defer release()
		result := work()
		mu.Lock()
		if abandoned {
			mu.Unlock()
			dispose(result)
			return
		}
		value = result
		close(ready)
		mu.Unlock()
		<-decided
		mu.Lock()
		discard := abandoned
		mu.Unlock()
		if discard {
			dispose(result)
		}
	}()
	select {
	case <-ready:
		mu.Lock()
		if ctx.Err() != nil {
			abandoned = true
			mu.Unlock()
			close(decided)
			return zero, false
		}
		result := value
		value = zero
		mu.Unlock()
		// Work has finished and the caller owns the value. Release synchronously so
		// its next collection is not falsely rejected by a completed worker's slot.
		release()
		close(decided)
		return result, true
	case <-ctx.Done():
		mu.Lock()
		abandoned = true
		mu.Unlock()
		close(decided)
		return zero, false
	}
}

type factsRootResult struct {
	root *os.Root
	err  error
}

var openFactsRoot = os.OpenRoot

func openRootWithinBudget(ctx context.Context, dir string) (*os.Root, bool, error) {
	opener := openFactsRoot
	result, complete := withinBudget(ctx, func() factsRootResult {
		root, err := opener(dir)
		return factsRootResult{root: root, err: err}
	}, func(result factsRootResult) {
		if result.root != nil {
			_ = result.root.Close()
		}
	})
	return result.root, complete, result.err
}

func blobHash(root *os.Root, p, format string, reader func(*os.Root, string) ([]byte, error)) string {
	data, err := reader(root, p)
	if os.IsNotExist(err) {
		return proto.FactsAbsent
	}
	if err != nil {
		return proto.FactsUnknown
	}
	return hashBlob(data, format)
}
func hashBlob(data []byte, format string) string {
	var h hash.Hash
	if format == "sha256" {
		h = sha256.New()
	} else {
		h = sha1.New()
	}
	fmt.Fprintf(h, "blob %d\x00", len(data))
	_, _ = h.Write(data)
	return fmt.Sprintf("%x", h.Sum(nil))
}

type lineCounts struct {
	added, deleted *int
	hash           string
}

func countLines(root *os.Root, p, format, expected string, reader func(*os.Root, string) ([]byte, error)) lineCounts {
	data, err := reader(root, p)
	if os.IsNotExist(err) {
		return lineCounts{hash: proto.FactsAbsent}
	}
	if err != nil {
		return lineCounts{hash: proto.FactsUnknown}
	}
	result := lineCounts{hash: hashBlob(data, format)}
	if result.hash != expected {
		return result
	}
	if bytes.Contains(data[:min(8000, len(data))], []byte{0}) {
		return result
	}
	lines := bytes.Count(data, []byte{'\n'})
	if len(data) > 0 && data[len(data)-1] != '\n' {
		lines++
	}
	zero := 0
	result.added, result.deleted = &lines, &zero
	return result
}

type treeEntry struct {
	hash string
	mode string
}

func (r *gitRun) tree(head string, paths []string) (map[string]treeEntry, error) {
	entries := map[string]treeEntry{}
	if head == "" {
		return entries, nil
	}
	for start := 0; start < len(paths); start += 128 {
		args := []string{"ls-tree", "-r", "-z", head, "--"}
		args = append(args, paths[start:min(start+128, len(paths))]...)
		out, err := r.run(args...)
		if err != nil {
			return entries, err
		}
		for _, record := range bytes.Split(out, []byte{0}) {
			meta, p, ok := strings.Cut(string(record), "\t")
			if !ok {
				continue
			}
			fields := strings.Fields(meta)
			if len(fields) != 3 {
				return entries, errors.New("invalid git tree output")
			}
			if fields[1] == "blob" {
				entries[p] = treeEntry{hash: fields[2], mode: fields[0]}
			}
		}
	}
	return entries, nil
}
func content(s proto.FactsSnapshot, tree map[string]treeEntry, p string) string {
	if value, ok := s.Dirty[p]; ok {
		return value
	}
	if entry, ok := tree[p]; ok {
		return entry.hash
	}
	return proto.FactsAbsent
}

// Compare derives measured changes, line counts, commits and writes violations.
func (g Git) Compare(ctx context.Context, base, end proto.FactsSnapshot, cwd string, writes []string) (*proto.DelegationGit, error) {
	if base.Error != "" {
		return nil, fmt.Errorf("base snapshot: %s", base.Error)
	}
	if end.Error != "" {
		return nil, fmt.Errorf("end snapshot: %s", end.Error)
	}
	if base.Root == "" || base.Root != end.Root {
		return nil, errors.New("snapshot roots differ or are absent")
	}
	ctx, cancel := context.WithTimeout(ctx, factsBudget)
	defer cancel()
	r := gitRun{git: g, ctx: ctx, dir: base.Root}
	defer r.close()
	var err error
	if g.OpenReadView != nil {
		err = r.openView()
	} else {
		err = r.discoverFilters()
	}
	if err != nil {
		return nil, fmt.Errorf("git configuration: %w", err)
	}
	result := &proto.DelegationGit{Head: proto.DelegationHead{Start: base.Head, End: end.Head}, Changed: []proto.DelegationChange{}, OutsideWrites: []string{}, SharedWith: []string{}, OthersWrites: []string{}, DirtyAtStart: []string{}, Partial: base.Partial || end.Partial, Late: end.Late}
	for p := range base.Dirty {
		result.DirtyAtStart = append(result.DirtyAtStart, p)
	}
	sort.Strings(result.DirtyAtStart)
	fsRoot, complete, err := openRootWithinBudget(ctx, base.Root)
	if !complete {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("open work tree: timed out: %w", ctx.Err())
		}
		result.Partial = true
		return result, nil
	}
	if err != nil {
		return nil, fmt.Errorf("open work tree: %w", err)
	}
	defer fsRoot.Close()
	candidates := map[string]bool{}
	for p := range base.Dirty {
		candidates[p] = true
	}
	for p := range end.Dirty {
		candidates[p] = true
	}
	sort.Strings(result.DirtyAtStart)
	if base.Head != "" && end.Head != "" && base.Head != end.Head {
		out, err := r.run("diff", "--no-ext-diff", "--no-textconv", "--name-only", "-z", "--no-renames", base.Head, end.Head)
		if err != nil {
			result.Partial = true
		} else {
			for _, p := range strings.Split(string(out), "\x00") {
				if p != "" {
					candidates[p] = true
				}
			}
		}
		out, err = r.run("rev-list", "--count", base.Head+".."+end.Head)
		if err != nil {
			result.Partial = true
		} else {
			n, err := strconv.Atoi(strings.TrimSpace(string(out)))
			if err != nil {
				result.Partial = true
			} else {
				result.Head.Commits = n
			}
		}
		_, err = r.run("merge-base", "--is-ancestor", base.Head, end.Head)
		if err != nil {
			var exit *exec.ExitError
			if errors.As(err, &exit) && exit.ExitCode() == 1 {
				result.Head.Rewritten = true
			} else {
				result.Partial = true
			}
		}
	} else if base.Head == "" && end.Head != "" {
		out, err := r.run("ls-tree", "-r", "-z", "--name-only", end.Head)
		if err != nil {
			result.Partial = true
		} else {
			for _, p := range strings.Split(string(out), "\x00") {
				if p != "" {
					candidates[p] = true
				}
			}
		}
		out, err = r.run("rev-list", "--count", end.Head)
		if err != nil {
			result.Partial = true
		} else {
			n, err := strconv.Atoi(strings.TrimSpace(string(out)))
			if err != nil {
				result.Partial = true
			} else {
				result.Head.Commits = n
			}
		}
	} else if base.Head != "" && end.Head == "" {
		result.Head.Rewritten = true
	}
	paths := make([]string, 0, len(candidates))
	for p := range candidates {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	if len(paths) > maxFactsPaths {
		paths = paths[:maxFactsPaths]
		result.Partial = true
	}
	before, errBefore := r.tree(base.Head, paths)
	after, errAfter := r.tree(end.Head, paths)
	if errBefore != nil || errAfter != nil {
		result.Partial = true
	}
	var numstatPaths []string
	numstatExpected := map[string]string{}
	addedFallback := map[string]lineCounts{}
	for _, p := range paths {
		if ctx.Err() != nil {
			result.Partial = true
			break
		}
		a, b := content(base, before, p), content(end, after, p)
		if _, ok := base.Dirty[p]; !ok && errBefore != nil {
			a = proto.FactsUnknown
		}
		if _, ok := end.Dirty[p]; !ok && errAfter != nil {
			b = proto.FactsUnknown
		}
		if a == b && a != proto.FactsUnknown {
			continue
		}
		change := proto.DelegationChange{Path: p, Status: "M"}
		if a == proto.FactsUnknown || b == proto.FactsUnknown {
			result.Partial = true
		}
		if a == proto.FactsAbsent {
			change.Status = "A"
		} else if b == proto.FactsAbsent {
			change.Status = "D"
		}
		_, dirty := base.Dirty[p]
		if !dirty && a != proto.FactsUnknown && b != proto.FactsUnknown {
			// Numstat reads the current tree, not end.json. Checks or other actors may
			// have changed it since settlement; that only invalidates these line counts.
			reader := readContent
			format := end.Format
			if format == "" {
				format = base.Format
			}
			counts, complete := withinBudget(ctx, func() lineCounts { return countLines(fsRoot, p, format, b, reader) })
			if !complete {
				result.Partial = true
			} else if counts.hash == b {
				if change.Status == "A" {
					addedFallback[p] = counts
				}
				_, trackedBefore := before[p]
				_, trackedAfter := after[p]
				if change.Status == "A" && !trackedBefore && (!trackedAfter || base.Head == "") {
					change.Added, change.Deleted = counts.added, counts.deleted
				} else if base.Head != "" && (trackedBefore || trackedAfter) {
					numstatPaths = append(numstatPaths, p)
					numstatExpected[p] = b
				}
			}
		}
		result.Changed = append(result.Changed, change)
		rel, inside := relativeToCWD(base.Root, cwd, p)
		if !inside || !MatchWrites(writes, rel) {
			result.OutsideWrites = append(result.OutsideWrites, p)
		}
		if ctx.Err() != nil {
			result.Partial = true
			return result, nil
		}
	}
	stats := map[string][2]*int{}
	numstatSeen := map[string]bool{}
	for start := 0; start < len(numstatPaths); start += 128 {
		args := []string{"diff", "--no-ext-diff", "--no-textconv", "--ignore-submodules=dirty", "--numstat", "-z", "--no-renames", base.Head, "--"}
		args = append(args, numstatPaths[start:min(start+128, len(numstatPaths))]...)
		out, err := r.run(args...)
		if err != nil {
			result.Partial = true
			continue
		}
		for _, entry := range bytes.Split(out, []byte{0}) {
			fields := strings.SplitN(string(entry), "\t", 3)
			if len(fields) != 3 {
				continue
			}
			numstatSeen[fields[2]] = true
			a, ea := strconv.Atoi(fields[0])
			d, ed := strconv.Atoi(fields[1])
			if ea == nil && ed == nil {
				stats[fields[2]] = [2]*int{&a, &d}
			}
		}
	}
	for i := range result.Changed {
		c := &result.Changed[i]
		if counts, ok := stats[c.Path]; ok {
			c.Added, c.Deleted = counts[0], counts[1]
		} else if c.Status == "A" && !numstatSeen[c.Path] {
			if counts, ok := addedFallback[c.Path]; ok {
				c.Added, c.Deleted = counts.added, counts.deleted
			}
		}
		if expected, needsValidation := numstatExpected[c.Path]; needsValidation {
			// Git can observe a write after the first validation, including a write
			// performed while it computes numstat. Only expose counts for stable data.
			reader := readContent
			format := end.Format
			if format == "" {
				format = base.Format
			}
			targetPath := c.Path
			current, complete := withinBudget(ctx, func() string { return blobHash(fsRoot, targetPath, format, reader) })
			if !complete {
				result.Partial = true
			}
			if !complete || current != expected {
				c.Added, c.Deleted = nil, nil
			}
		}
	}
	if ctx.Err() != nil {
		result.Partial = true
	}
	return result, nil
}

func relativeToCWD(root, cwd, p string) (string, bool) {
	root = path.Clean(root)
	cwd = path.Clean(cwd)
	if cwd == root {
		return p, true
	}
	prefix := strings.TrimSuffix(root, "/") + "/"
	if !strings.HasPrefix(cwd, prefix) {
		return "", false
	}
	sub := strings.TrimPrefix(cwd, prefix) + "/"
	if !strings.HasPrefix(p, sub) {
		return "", false
	}
	return strings.TrimPrefix(p, sub), true
}

// MatchWrites matches path segments, with ** spanning zero or more segments.
func MatchWrites(patterns []string, rel string) bool {
	if rel == "" || strings.HasPrefix(rel, "/") {
		return false
	}
	segments := strings.Split(rel, "/")
	for _, s := range segments {
		if s == "" || s == "." || s == ".." {
			return false
		}
	}
	for _, pattern := range patterns {
		if !proto.ValidWritesPattern(pattern) {
			continue
		}
		if strings.HasSuffix(pattern, "/") {
			pattern += "**"
		}
		parts := strings.Split(pattern, "/")
		type key struct{ p, s int }
		memo := map[key]bool{}
		visited := map[key]bool{}
		var match func(int, int) bool
		match = func(p, s int) bool {
			k := key{p, s}
			if visited[k] {
				return memo[k]
			}
			visited[k] = true
			ok := false
			if p == len(parts) {
				ok = s == len(segments)
			} else if parts[p] == "**" {
				ok = match(p+1, s) || s < len(segments) && match(p, s+1)
			} else if s < len(segments) {
				hit, _ := path.Match(parts[p], segments[s])
				ok = hit && match(p+1, s+1)
			}
			memo[k] = ok
			return ok
		}
		if match(0, 0) {
			return true
		}
	}
	return false
}

// WritesScope is another overlapping delegation's allowed paths, relative to CWD.
type WritesScope struct {
	Name   string
	CWD    string
	Writes []string
}

// AttributeWrites separates paths covered by other delegations from true scope
// violations. All change paths are relative to root, even with differing CWDs.
func AttributeWrites(git *proto.DelegationGit, root, cwd string, writes []string, others []WritesScope) {
	git.SharedWith, git.OthersWrites, git.OutsideWrites = []string{}, []string{}, []string{}
	names := map[string]bool{}
	for _, other := range others {
		names[other.Name] = true
	}
	for name := range names {
		git.SharedWith = append(git.SharedWith, name)
	}
	sort.Strings(git.SharedWith)
	git.Shared = git.Shared || len(others) > 0
	for _, change := range git.Changed {
		p := change.Path
		if rel, inside := relativeToCWD(root, cwd, p); inside && MatchWrites(writes, rel) {
			continue
		}
		covered := false
		for _, other := range others {
			if rel, inside := relativeToCWD(root, other.CWD, p); inside && MatchWrites(other.Writes, rel) {
				covered = true
				break
			}
		}
		if covered {
			git.OthersWrites = append(git.OthersWrites, p)
		} else {
			git.OutsideWrites = append(git.OutsideWrites, p)
		}
	}
}
