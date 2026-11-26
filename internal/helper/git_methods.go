package helper

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"phroura/internal/gitview"
	"phroura/internal/proto"
)

const maxGitContent = 384 << 10
const maxGitFiles = 2000
const maxGitResultSize = proto.MaxMessageSize - (4 << 10)

type gitRunner struct {
	executable, repo string
	env              Env
	readFlags        []string
	viewRoot         string
	view             *gitview.View
}

func newGitRunner(e Env, repo string) (gitRunner, error) {
	executable, err := findExecutable(e, "git")
	if err != nil {
		return gitRunner{}, proto.Errorf(proto.CodeUnsupported, "git is unavailable")
	}
	return gitRunner{executable: executable, repo: repo, env: e}, nil
}
func (g gitRunner) run(ctx context.Context, args ...string) ([]byte, error) {
	return g.runInput(ctx, nil, append([]string{"--literal-pathspecs"}, args...)...)
}
func (g gitRunner) runInput(ctx context.Context, input io.Reader, args ...string) ([]byte, error) {
	// Git owns its command environment; the tmux executor has no environment hook.
	flags := []string{"--no-pager", "--no-optional-locks", "-c", "core.fsmonitor=false", "-c", "core.quotePath=false", "-C", g.repo}
	flags = append(flags, g.readFlags...)
	return g.runCommandInput(ctx, input, append(flags, args...)...)
}

// runCommand is the git counterpart of the tmux executor. Output is bounded
// while still draining the pipe so a large object cannot consume unbounded RAM.
func (g gitRunner) runCommand(ctx context.Context, args ...string) ([]byte, error) {
	return g.runCommandInput(ctx, nil, args...)
}
func (g gitRunner) runCommandInput(ctx context.Context, input io.Reader, args ...string) ([]byte, error) {
	if g.viewRoot != "" && g.view == nil {
		return nil, proto.Errorf(proto.CodeInternalError, "git configuration view failed")
	}
	ctx, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, g.executable, args...)
	cmd.WaitDelay = time.Second
	cmd.Stdin = input
	cmd.Env = g.environment()
	if g.view != nil {
		cmd.Env = g.view.Environment(cmd.Env)
	}
	output := &limitedCommandOutput{limit: 16 << 20}
	cmd.Stdout = output
	cmd.Stderr = io.Discard
	err := cmd.Run()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if output.overflow {
		return nil, proto.Errorf(proto.CodeTooLarge, "git output exceeds limit")
	}
	out := output.buf.Bytes()
	if out == nil {
		out = []byte{}
	}
	return out, err
}

func (g gitRunner) environment() []string {
	var env []string
	for _, variable := range os.Environ() {
		key, _, _ := strings.Cut(variable, "=")
		if !strings.HasPrefix(key, "GIT_") && key != "LC_ALL" && key != "HOME" {
			env = append(env, variable)
		}
	}
	if home, err := g.env.homeDir(); err == nil {
		env = append(env, "HOME="+home)
	}
	env = append(env, "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0", "GIT_NO_LAZY_FETCH=1", "LC_ALL=C")
	return env
}

type limitedCommandOutput struct {
	buf      bytes.Buffer
	limit    int
	overflow bool
}

func (b *limitedCommandOutput) Write(p []byte) (int, error) {
	n := len(p)
	left := b.limit - b.buf.Len()
	if len(p) > left {
		b.overflow = true
		p = p[:left]
	}
	b.buf.Write(p)
	return n, nil
}
func (g gitRunner) root(ctx context.Context) (string, error) {
	out, err := g.layout(ctx, "rev-parse", "--show-toplevel")
	if err != nil {
		if ctx.Err() != nil {
			return "", proto.Errorf(proto.CodeInternalError, "git repository lookup timed out")
		}
		return "", proto.Errorf(proto.CodeNotFound, "git repository does not exist")
	}
	root := strings.TrimSuffix(string(out), "\n")
	if !path.IsAbs(root) {
		return "", proto.Errorf(proto.CodeNotFound, "git repository does not exist")
	}
	return root, nil
}
func (g gitRunner) revision(ctx context.Context, base string) (string, error) {
	out, err := g.run(ctx, "rev-parse", "--verify", base+"^{commit}")
	if err != nil {
		if ctx.Err() != nil {
			return "", proto.Errorf(proto.CodeInternalError, "git revision lookup timed out")
		}
		return "", proto.Errorf(proto.CodeNotFound, "git revision does not exist")
	}
	hash := strings.TrimSpace(string(out))
	if len(hash) != 40 && len(hash) != 64 {
		return "", proto.Errorf(proto.CodeInternalError, "git revision lookup failed")
	}
	return hash, nil
}

// Only an unborn HEAD permits the empty-tree fallback, never an invalid ref.
func (g gitRunner) baseRevision(ctx context.Context, base string) (string, *string, error) {
	head, headErr := g.revision(ctx, "HEAD")
	if headErr == nil {
		revision, err := g.revision(ctx, base)
		return revision, &head, err
	}
	if ctx.Err() != nil {
		return "", nil, proto.Errorf(proto.CodeInternalError, "git revision lookup failed")
	}

	ref, err := g.run(ctx, "symbolic-ref", "-q", "HEAD")
	if err != nil {
		return "", nil, headErr
	}
	// A symbolic HEAD with no corresponding ref is unborn. Other lookup failures
	// must not turn a damaged repository into an empty one.
	if _, err = g.run(ctx, "show-ref", "--verify", "--quiet", strings.TrimSpace(string(ref))); err == nil {
		return "", nil, headErr
	} else {
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 1 {
			return "", nil, headErr
		}
	}
	if base != "HEAD" {
		revision, err := g.revision(ctx, base)
		return revision, nil, err
	}
	tree, err := g.emptyTree(ctx)
	return tree, nil, err
}
func limitGitChanges(result *proto.GitChangesResult) {
	if len(result.Files) > maxGitFiles {
		result.Files = result.Files[:maxGitFiles]
		result.Truncated = true
	}
	encoded, _ := json.Marshal(result)
	if len(encoded) <= maxGitResultSize {
		return
	}
	result.Truncated = true
	// Entries are removed from the end, retaining the deterministic prefix.
	low, high := 0, len(result.Files)
	for low < high {
		mid := (low + high + 1) / 2
		candidate := *result
		candidate.Files = result.Files[:mid]
		b, _ := json.Marshal(candidate)
		if len(b) <= maxGitResultSize {
			low = mid
		} else {
			high = mid - 1
		}
	}
	result.Files = result.Files[:low]
}

// Porcelain -z keeps arbitrary filenames lossless, including tabs/newlines.
func parseGitStatus(out []byte) []proto.GitChange {
	records := bytes.Split(out, []byte{0})
	files := []proto.GitChange{}
	for i := 0; i < len(records); i++ {
		record := records[i]
		if len(record) < 4 {
			continue
		}
		x, y := record[0], record[1]
		file := proto.GitChange{Path: string(record[3:]), Status: string(y), Staged: x != ' ' && x != '?'}
		if x == '?' {
			file.Status = "?"
		} else if y == ' ' {
			file.Status = string(x)
		}
		if x == 'R' || x == 'C' || y == 'R' || y == 'C' {
			if i+1 >= len(records) {
				break
			}
			i++
			old := string(records[i])
			file.OldPath = &old
			file.Status = "R"
		}
		if file.Status == "T" {
			file.Status = "M"
		}
		if gitUnmerged(x, y) {
			file.Status, file.Staged = "U", false
		}
		files = append(files, file)
	}
	return files
}

func gitUnmerged(x, y byte) bool {
	return x == 'U' || y == 'U' || x == 'A' && y == 'A' || x == 'D' && y == 'D'
}

func (g gitRunner) diff(ctx context.Context, base string, staged bool, kind string, paths ...string) ([]byte, error) {
	args := []string{"diff", "--no-ext-diff", "--no-textconv", "--ignore-submodules=dirty", "--find-renames", kind, "-z"}
	if staged {
		args = append(args, "--cached")
	}
	if base != "" {
		args = append(args, base)
	}
	args = append(args, "--")
	args = append(args, paths...)
	return g.run(ctx, args...)
}
func parseNameStatus(out []byte, staged bool) []proto.GitChange {
	records := bytes.Split(out, []byte{0})
	files := []proto.GitChange{}
	for i := 0; i+1 < len(records); {
		status := string(records[i])
		i++
		if status == "" {
			break
		}
		name := string(records[i])
		i++
		file := proto.GitChange{Path: name, Status: status[:1], Staged: staged}
		if status[0] == 'R' || status[0] == 'C' {
			if i >= len(records) {
				break
			}
			file.OldPath = &name
			file.Path = string(records[i])
			i++
			file.Status = "R"
		}
		if file.Status == "T" {
			file.Status = "M"
		}
		files = append(files, file)
	}
	return files
}

type lineCounts struct{ additions, deletions int }

func parseNumstat(out []byte) map[string]lineCounts {
	records := bytes.Split(out, []byte{0})
	result := map[string]lineCounts{}
	for i := 0; i < len(records); i++ {
		fields := strings.SplitN(string(records[i]), "\t", 3)
		if len(fields) != 3 {
			continue
		}
		name := fields[2]
		if name == "" {
			if i+2 >= len(records) {
				break
			}
			name = string(records[i+2])
			i += 2
		}
		a, _ := strconv.Atoi(fields[0])
		d, _ := strconv.Atoi(fields[1])
		result[name] = lineCounts{a, d}
	}
	return result
}
func (s *serveState) gitChanges(ctx context.Context, p proto.GitChangesParams) (any, error) {
	ctx, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()
	g, err := s.openGitRead(ctx, p.Repo, false, "git repository lookup timed out")
	if err != nil {
		return nil, err
	}
	defer g.closeView()
	root := g.repo
	base, head, compared, err := g.comparison(ctx, p)
	if err != nil {
		return nil, err
	}
	branch, _ := g.run(ctx, "symbolic-ref", "-q", "HEAD")
	result := proto.GitChangesResult{Root: root, Branch: strings.TrimPrefix(strings.TrimSuffix(string(branch), "\n"), "refs/heads/"), Head: head, Compared: compared, Files: []proto.GitChange{}}
	if p.Head != "" {
		names, e := g.commitDiff(ctx, base, *compared.Head, "--name-status")
		if e != nil {
			return nil, proto.Errorf(proto.CodeInternalError, "git diff failed")
		}
		counts, e := g.commitDiff(ctx, base, *compared.Head, "--numstat")
		if e != nil {
			return nil, proto.Errorf(proto.CodeInternalError, "git diff failed")
		}
		stats := parseNumstat(counts)
		result.Files = parseNameStatus(names, false)
		for i := range result.Files {
			n := stats[result.Files[i].Path]
			result.Files[i].Additions, result.Files[i].Deletions = n.additions, n.deletions
		}
		g.worktreeState(ctx, &result)
		limitGitChanges(&result)
		return result, nil
	}
	// Preserve staged and working changes separately when both affect one file.
	// Both old sides are base, matching fileVersions' explicit staged switch.
	status, err := g.run(ctx, "status", "--porcelain=v1", "-z", "--untracked-files=all", "--ignore-submodules=dirty", "--")
	if err != nil {
		return nil, proto.Errorf(proto.CodeInternalError, "git status failed")
	}
	working := map[string]bool{}
	conflicts := map[string]bool{}
	untracked := []proto.GitChange{}
	records := bytes.Split(status, []byte{0})
	for i := 0; i < len(records); i++ {
		r := records[i]
		if len(r) < 4 {
			continue
		}
		if gitUnmerged(r[0], r[1]) {
			conflicts[string(r[3:])] = true
		}
		if r[1] != ' ' && r[0] != '?' {
			working[string(r[3:])] = true
		}
		if r[0] == 'R' || r[0] == 'C' || r[1] == 'R' || r[1] == 'C' {
			i++
		}
	}
	for _, file := range parseGitStatus(status) {
		if file.Status == "?" && !g.view.IsTemporaryPath(file.Path) {
			untracked = append(untracked, file)
		}
	}
	for _, staged := range []bool{true, false} {
		var paths []string
		if !staged {
			for name := range working {
				paths = append(paths, name)
			}
			sort.Strings(paths)
			if len(paths) == 0 {
				continue
			}
		}
		diffBase := base
		if p.Split && !staged {
			diffBase = ""
		}
		names, err := g.diff(ctx, diffBase, staged, "--name-status", paths...)
		if err != nil {
			return nil, proto.Errorf(proto.CodeInternalError, "git diff failed")
		}
		counts, err := g.diff(ctx, diffBase, staged, "--numstat", paths...)
		if err != nil {
			return nil, proto.Errorf(proto.CodeInternalError, "git diff failed")
		}
		stats := parseNumstat(counts)
		if p.Split && !staged && len(conflicts) != 0 {
			b, e := g.diff(ctx, base, false, "--numstat", paths...)
			if e != nil {
				return nil, proto.Errorf(proto.CodeInternalError, "git diff failed")
			}
			c := parseNumstat(b)
			for name := range conflicts {
				stats[name] = c[name]
			}
		}
		seen := map[string]bool{}
		files := parseNameStatus(names, staged)
		if !staged {
			for _, file := range files {
				seen[file.Path] = true
			}
			for _, name := range paths {
				if conflicts[name] && !seen[name] {
					files = append(files, proto.GitChange{Path: name, Status: "U"})
				}
			}
			clear(seen)
		}
		for _, file := range files {
			if conflicts[file.Path] {
				if staged || seen[file.Path] {
					continue
				}
				file.Status, file.Staged = "U", false
				seen[file.Path] = true
			}
			if !staged && !working[file.Path] {
				continue
			}
			n := stats[file.Path]
			file.Additions = n.additions
			file.Deletions = n.deletions
			if len(result.Files) < maxGitFiles {
				result.Files = append(result.Files, file)
			} else {
				result.Truncated = true
			}
		}
	}
	for _, file := range untracked {
		if nestedLinkedWorktree(root, file.Path, "??") {
			continue
		}
		if len(result.Files) >= maxGitFiles {
			result.Truncated = true
			break
		}
		if info, err := os.Lstat(path.Join(root, file.Path)); err == nil && info.Mode().IsRegular() {
			b, err := readFileLimit(path.Join(root, file.Path), maxGitContent)
			if err == nil && utf8.Valid(b) && !bytes.ContainsRune(b, 0) {
				file.Additions = bytes.Count(b, []byte{'\n'})
				if len(b) > 0 && b[len(b)-1] != '\n' {
					file.Additions++
				}
			}
		}
		if len(result.Files) < maxGitFiles {
			result.Files = append(result.Files, file)
		} else {
			result.Truncated = true
		}
	}
	g.worktreeState(ctx, &result)
	limitGitChanges(&result)
	return result, nil
}
func (g gitRunner) blob(ctx context.Context, spec string) ([]byte, bool, error) {
	// ls-tree/cat-file specs are constructed from a verified hash and a cleaned
	// relative path; neither can become a command option.
	if _, err := g.run(ctx, "cat-file", "-e", "--", spec); err != nil {
		if ctx.Err() != nil {
			return nil, false, proto.Errorf(proto.CodeInternalError, "git object lookup failed")
		}
		return nil, false, nil
	}
	size, err := g.run(ctx, "cat-file", "-s", "--", spec)
	if err != nil {
		return nil, false, proto.Errorf(proto.CodeInternalError, "git object lookup failed")
	}
	n, err := strconv.ParseInt(strings.TrimSpace(string(size)), 10, 64)
	if err != nil {
		return nil, false, proto.Errorf(proto.CodeInternalError, "git object lookup failed")
	}
	if n > maxGitContent {
		return nil, true, nil
	}
	b, err := g.run(ctx, "cat-file", "blob", "--", spec)
	if err != nil {
		return nil, false, proto.Errorf(proto.CodeInternalError, "git object read failed")
	}
	return b, true, nil
}
func (s *serveState) gitFileVersions(ctx context.Context, p proto.GitFileVersionsParams) (any, error) {
	ctx, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()
	g, err := s.openGitRead(ctx, p.Repo, false, "git repository lookup timed out")
	if err != nil {
		return nil, err
	}
	defer g.closeView()
	root := g.repo
	hash, _, compared, err := g.comparison(ctx, p.Changes())
	if err != nil {
		return nil, err
	}
	name := path.Clean(p.Path)
	result := proto.GitFileVersionsResult{}
	convert := func(b []byte, exists bool) *string {
		if !exists {
			return nil
		}
		if b == nil || len(b) > maxGitContent {
			result.Truncated = true
			return nil
		}
		if !utf8.Valid(b) || bytes.ContainsRune(b, 0) {
			result.Binary = true
			return nil
		}
		value := string(b)
		return &value
	}
	{
		spec := hash + ":" + name
		if p.Split && !p.Staged {
			spec = ":0:" + name
		}
		old, exists, err := g.blob(ctx, spec)
		if err != nil {
			return nil, err
		}
		result.Old = convert(old, exists)
	}
	if p.Head != "" {
		b, exists, err := g.blob(ctx, *compared.Head+":"+name)
		if err != nil {
			return nil, err
		}
		result.New = convert(b, exists)
	} else if p.Staged {
		b, exists, err := g.blob(ctx, ":0:"+name)
		if err != nil {
			return nil, err
		}
		result.New = convert(b, exists)
	} else {
		tree, openErr := os.OpenRoot(root)
		if openErr != nil {
			return nil, proto.Errorf(proto.CodeInternalError, "worktree lookup failed")
		}
		defer tree.Close()
		info, err := tree.Lstat(name)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, proto.Errorf(proto.CodeInternalError, "worktree file lookup failed")
		}
		if err == nil {
			// A worktree symlink is versioned as its link text, never its target.
			var b []byte
			if info.Mode()&os.ModeSymlink != 0 {
				target, e := tree.Readlink(name)
				err = e
				b = []byte(target)
			} else if info.Mode().IsRegular() {
				f, e := tree.OpenFile(name, readFileFlags, 0)
				err = e
				if err == nil {
					opened, statErr := f.Stat()
					if statErr != nil {
						err = statErr
					} else if !opened.Mode().IsRegular() {
						err = errNotRegularFile
					} else {
						b, err = io.ReadAll(io.LimitReader(f, maxGitContent+1))
					}
					f.Close()
				}
			} else {
				return nil, proto.Errorf(proto.CodeInvalidParams, "path is not a regular file")
			}
			if err != nil {
				return nil, proto.Errorf(proto.CodeInternalError, "worktree file read failed")
			}
			result.New = convert(b, true)
		}
	}
	gitVersionMetadata(ctx, g, name, p.Split, p.Staged, &result)
	encoded, _ := json.Marshal(result)
	if len(encoded) > maxGitResultSize {
		result.Old = nil
		result.New = nil
		result.Truncated = true
		result.OldID, result.NewID, result.Hunks = "", "", false
	}
	return result, nil
}

// Hash only bytes actually returned to the terminal. Attribute queries never
// execute filters, and an unreadable attribute is a conservative refusal.
func gitVersionMetadata(ctx context.Context, g gitRunner, name string, split, staged bool, r *proto.GitFileVersionsResult) {
	if r.Old != nil {
		r.OldID = fmt.Sprintf("%x", sha256.Sum256([]byte(*r.Old)))
	}
	if r.New != nil {
		r.NewID = fmt.Sprintf("%x", sha256.Sum256([]byte(*r.New)))
	}
	if !split || r.Old == nil || r.New == nil || strings.ContainsAny(*r.Old+*r.New, "\r") {
		return
	}
	out, err := g.run(ctx, "check-attr", "-z", "filter", "ident", "working-tree-encoding", "text", "eol", "crlf", "--", name)
	fields := bytes.Split(out, []byte{0})
	if err != nil || len(fields) != 19 {
		return
	}
	for i := 2; i < 9; i += 3 {
		if string(fields[i]) != "unspecified" && string(fields[i]) != "unset" {
			return
		}
	}
	if !staged {
		out, err := g.run(ctx, "config", "-z", "--get-regexp", `^core\.(autocrlf|eol)$`)
		if err != nil {
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 1 {
				return
			}
		}
		autocrlf, eol, ok := gitEOLConfig(out)
		if !ok || gitWorktreeMayAddCR(string(fields[11]), string(fields[17]), string(fields[14]), autocrlf, eol) {
			return
		}
	}
	r.Hunks = true
}

// withoutFilters retains the CLI’s existing filter overrides.
func (g gitRunner) withoutFilters(ctx context.Context) (gitRunner, error) {
	out, err := g.run(ctx, "config", "-z", "--name-only", "--get-regexp", `^filter\..*\.(clean|process|required)$`)
	if err != nil {
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 1 {
			return g, proto.Errorf(proto.CodeInternalError, "git filter lookup failed")
		}
	}
	for _, key := range strings.Split(string(out), "\x00") {
		if key == "" {
			continue
		}
		// -c splits at the first "=": a filter whose name has one cannot
		// be overridden, and its driver would run. Read nothing instead.
		if strings.Contains(key, "=") {
			return g, proto.Errorf(proto.CodeInternalError, "git filter cannot be disabled")
		}
		value := ""
		if strings.HasSuffix(key, ".required") {
			value = "false"
		}
		g.readFlags = append(g.readFlags, "-c", key+"="+value)
	}
	return g, nil
}

// forWorktree opens a new read scope. The caller closes it when finished.
func (g gitRunner) forWorktree(ctx context.Context, wtPath string) (gitRunner, error) {
	r := gitRunner{executable: g.executable, repo: wtPath, env: g.env, viewRoot: g.viewRoot}
	if r.viewRoot != "" {
		return r.withReadView(ctx, wtPath)
	}
	return r.withoutFilters(ctx)
}
