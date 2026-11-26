package helper

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"strconv"
	"strings"
	"time"

	"phroura/internal/gitview"
	"phroura/internal/proto"
)

func (s *serveState) gitWorktrees(serveCtx context.Context, p proto.GitWorktreesParams) (any, error) {
	ctx, cancel := context.WithTimeout(serveCtx, commandTimeout)
	defer cancel()
	return s.gitWorktreesBy(ctx, serveCtx, p)
}

// gitWorktreesBy answers within ctx's time limit; the worktree reads it
// starts run on under serveCtx, the connection's.
func (s *serveState) gitWorktreesBy(ctx, serveCtx context.Context, p proto.GitWorktreesParams) (any, error) {
	g, err := newServeGitRunner(s.cli.env, p.Repo)
	if err != nil {
		return nil, err
	}
	root, err := g.root(ctx)
	if err != nil {
		return nil, err
	}
	g.repo = root
	out, err := g.worktreeList(ctx, "")
	if err != nil {
		return nil, err
	}
	records := gitWorktreeRecords(out)
	worktrees, truncated := worktreesFromRecords(records, proto.MaxGitWorktrees)
	result := proto.GitWorktreesResult{Current: root, Worktrees: worktrees, Truncated: truncated}
	var main, current gitRunner
	for i := range result.Worktrees {
		w := &result.Worktrees[i]
		if !w.Main {
			w.CreatedAt = worktreeCreatedAt(w.Path)
			continue
		}
		main, err = g.forWorktree(ctx, w.Path)
		if err != nil {
			return nil, err
		}
		defer main.closeView()
	}
	if main.repo == root {
		current = main
	} else if current, err = g.forWorktree(ctx, root); err == nil {
		defer current.closeView()
	}
	def := worktreeDefaultRef{}
	if current.view != nil {
		def = resolveWorktreeDefaultRef(ctx, current)
	} else if main.view != nil {
		def = resolveWorktreeDefaultRef(ctx, main)
	}
	if len(records) > 0 {
		s.readWorktreeStatuses(ctx, serveCtx, g, records[0].root, &result, def)
	}
	return result, nil
}

func readWorktreeStatus(ctx context.Context, g gitRunner, key worktreeReadingKey) (worktreeReading, bool) {
	runner, err := g.forWorktree(ctx, key.path)
	if err != nil {
		return worktreeReading{}, false
	}
	defer runner.closeView()
	var reading worktreeReading
	if key.baseRef != "" && key.head != "" {
		reading.baseAhead, reading.baseBehind = worktreeBaseDivergence(ctx, runner, key.baseRef, key.head)
	}
	// The branch line includes upstream divergence. Only compare submodule
	// commits, so status never runs a submodule's configured filters.
	status, err := runner.run(ctx, "status", "--porcelain=v1", "-b", "-z", "--untracked-files=all", "--ignore-submodules=dirty", "--")
	if err != nil || ctx.Err() != nil {
		return worktreeReading{}, false
	}
	header, records := cutStatusBranch(status)
	if branch, ok := statusLocalBranch(header); !ok || branch != key.branch {
		return worktreeReading{}, false
	}
	changes, state, err := gitWorktreeState(ctx, key.path, records, runner.view)
	if err != nil {
		return worktreeReading{}, false
	}
	reading.changes, reading.state = &changes, &state
	if key.branch != "" {
		reading.upstream, reading.ahead, reading.behind = parseStatusBranch(header)
	}
	return reading, ctx.Err() == nil
}

// worktreeList locates real worktrees. Git before 2.36 lacks -z.
func (g gitRunner) worktreeList(ctx context.Context, commonDir string) ([]byte, error) {
	args := []string{"worktree", "list", "--porcelain"}
	if commonDir != "" {
		args = worktreeGitArgv(commonDir, args...)
	}
	out, err := g.layout(ctx, append(args, "-z")...)
	if err != nil && ctx.Err() == nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			out, err = g.layout(ctx, args...)
		}
	}
	if err != nil || ctx.Err() != nil {
		return nil, proto.Errorf(proto.CodeInternalError, "git worktree listing failed")
	}
	return out, nil
}

// 两种 porcelain 格式共用字段解析；-z 保留路径里的换行和引号。
func worktreesFromRecords(records []gitWorktreeRecord, limit int) ([]proto.GitWorktree, bool) {
	result := []proto.GitWorktree{}
	truncated := false
	for i, record := range records {
		if record.bare || record.prunable {
			continue
		}
		if info, err := os.Lstat(record.root); err != nil || !info.IsDir() {
			continue
		}
		if limit > 0 && len(result) >= limit {
			truncated = true
			continue
		}
		entry := proto.GitWorktree{Path: record.root, Main: i == 0}
		if strings.Trim(record.head, "0") != "" {
			entry.Head = &record.head
		}
		if !record.detached {
			entry.Branch = strings.TrimPrefix(record.ref, "refs/heads/")
		}
		result = append(result, entry)
	}
	return result, truncated
}

type gitWorktreeRecord struct {
	root, head, ref          string
	bare, prunable, detached bool
}

func gitWorktreeRecords(out []byte) []gitWorktreeRecord {
	nul := bytes.ContainsRune(out, 0)
	separator := "\n"
	if nul {
		separator = "\x00"
	}
	var records []gitWorktreeRecord
	var entry gitWorktreeRecord
	flush := func() {
		if entry.root != "" {
			records = append(records, entry)
		}
		entry = gitWorktreeRecord{}
	}
	for record := range strings.SplitSeq(string(out), separator) {
		key, value, _ := strings.Cut(record, " ")
		switch key {
		case "":
			flush()
		case "worktree":
			flush()
			if !nul && strings.HasPrefix(value, `"`) {
				if unquoted, err := strconv.Unquote(value); err == nil {
					value = unquoted
				}
			}
			entry.root = value
		case "HEAD":
			entry.head = value
		case "branch":
			entry.ref = value
		case "detached":
			entry.detached = true
		case "bare":
			entry.bare = true
		case "prunable":
			entry.prunable = true
		}
	}
	flush()
	return records
}

// worktreeCreatedAt 取 linked worktree 的创建时间：git 目录里 commondir 的 mtime。
// 只有 git worktree add 写这个文件；取不到时返回空串。
func worktreeCreatedAt(root string) string {
	content, err := readFileLimit(path.Join(root, ".git"), 4096)
	if err != nil {
		return ""
	}
	line, _, _ := strings.Cut(string(content), "\n")
	dir, ok := strings.CutPrefix(strings.TrimSpace(line), "gitdir:")
	dir = strings.TrimSpace(dir)
	if !ok || dir == "" {
		return ""
	}
	if !path.IsAbs(dir) {
		dir = path.Join(root, dir)
	}
	info, err := os.Lstat(path.Join(dir, "commondir"))
	if err != nil || !info.Mode().IsRegular() {
		return ""
	}
	return info.ModTime().UTC().Format(time.RFC3339)
}

// cutStatusBranch 把 status -b -z 的头一行（"## " 开头）和其余的状态记录分开。
// 状态记录的前两个字符是 XY，不会是 "##"。
func cutStatusBranch(status []byte) (string, []byte) {
	if !bytes.HasPrefix(status, []byte("## ")) {
		return "", status
	}
	header, rest, ok := bytes.Cut(status, []byte{0})
	if !ok {
		return "", status
	}
	return string(header[3:]), rest
}

// statusLocalBranch reads the short local name from a porcelain v1 branch line.
func statusLocalBranch(header string) (string, bool) {
	if header == "HEAD (no branch)" {
		return "", true
	}
	// An unborn branch may already have an upstream configured; Git before
	// 2.15 wrote "Initial commit on" for it.
	branch, unborn := strings.CutPrefix(header, "No commits yet on ")
	if !unborn {
		branch = strings.TrimPrefix(header, "Initial commit on ")
	}
	if local, tracking, ok := strings.Cut(branch, "..."); ok {
		upstream, counts, bracket := strings.Cut(tracking, " [")
		if !statusRefName(upstream) || (bracket && !strings.HasSuffix(counts, "]")) {
			return "", false
		}
		branch = local
	}
	if !statusRefName(branch) || branch == "HEAD" {
		return "", false
	}
	return branch, true
}

// Git forbids ASCII whitespace and control bytes in ref names. Use byte-level
// rules here because status can report names created outside Phroura.
func statusRefName(name string) bool {
	return name != "" && !strings.Contains(name, "..") && !strings.ContainsAny(name, ":*?[\\^~") &&
		strings.IndexFunc(name, func(r rune) bool { return r <= ' ' || r == 0x7f }) == -1
}

// parseStatusBranch 读 status -b 的头一行，如 "main...origin/main [ahead 1, behind 2]"。
// 分支名不能含 ".."，所以 "..." 只会是分隔符。上游的引用不在了是 "[gone]"，
// 这时只给上游；读不懂的方括号同样不给数。没有上游时都为空。
func parseStatusBranch(header string) (string, *int, *int) {
	_, rest, ok := strings.Cut(header, "...")
	if !ok {
		return "", nil, nil
	}
	upstream, counts, bracket := strings.Cut(rest, " [")
	if upstream == "" {
		return "", nil, nil
	}
	ahead, behind := 0, 0
	if bracket {
		counts, ok = strings.CutSuffix(counts, "]")
		if !ok {
			return upstream, nil, nil
		}
		for _, part := range strings.Split(counts, ", ") {
			word, number, _ := strings.Cut(part, " ")
			n, err := strconv.Atoi(number)
			if err != nil || n < 0 {
				return upstream, nil, nil
			}
			switch word {
			case "ahead":
				ahead = n
			case "behind":
				behind = n
			default:
				return upstream, nil, nil
			}
		}
	}
	return upstream, &ahead, &behind
}

func gitWorktreeState(ctx context.Context, root string, status []byte, view *gitview.View) (int, string, error) {
	h := sha256.New()
	changes := 0
	for status != nil {
		if err := ctx.Err(); err != nil {
			return 0, "", err
		}
		var r []byte
		r, status, _ = bytes.Cut(status, []byte{0})
		if len(r) < 4 {
			continue
		}
		name := string(r[3:])
		if (bytes.HasPrefix(r, []byte("??")) && view.IsTemporaryPath(name)) ||
			nestedLinkedWorktree(root, name, string(r[:2])) {
			continue
		}
		h.Write(r)
		h.Write([]byte{0})
		if status != nil && (r[0] == 'R' || r[0] == 'C' || r[1] == 'R' || r[1] == 'C') {
			var source []byte
			source, status, _ = bytes.Cut(status, []byte{0})
			h.Write(source)
			h.Write([]byte{0})
		}
		if changes < maxGitFiles {
			if info, err := os.Lstat(path.Join(root, name)); err == nil {
				fmt.Fprintf(h, "%d\x00%d\x00", info.Size(), info.ModTime().UnixNano())
			}
		}
		changes++
	}
	if err := ctx.Err(); err != nil {
		return 0, "", err
	}
	return changes, hex.EncodeToString(h.Sum(nil)), nil
}

// git 把嵌套的仓库作为未跟踪目录返回；linked worktree 的 .git 是文件。
func nestedLinkedWorktree(root, name, status string) bool {
	if status != "??" || !strings.HasSuffix(name, "/") {
		return false
	}
	gitfile := path.Join(root, name, ".git")
	info, err := os.Lstat(gitfile)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	b, err := readFileLimit(gitfile, 4096)
	return err == nil && bytes.HasPrefix(b, []byte("gitdir:"))
}
