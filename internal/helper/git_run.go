package helper

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"phroura/internal/proto"
)

var gitJobTimeout = time.Duration(proto.GitJobTimeoutSecs) * time.Second
var gitCancelGrace = 2 * time.Second
var gitOutputGrace = time.Second

// One table owns the protocol's command recipes and the argv we execute.
// Alternatives and sequences refer to other rows rather than duplicating argv.
type gitRunCommand struct {
	op, form, command, stdin string
	argv, alternate          []string
}

var gitRunCommands = []gitRunCommand{
	{"stage", "paths", "add -A --pathspec-from-file=- --pathspec-file-nul", "路径，NUL 分隔", []string{"add", "-A", "--pathspec-from-file=-", "--pathspec-file-nul"}, nil},
	{"unstage", "paths", "reset -q --pathspec-from-file=- --pathspec-file-nul", "路径", []string{"reset", "-q", "--pathspec-from-file=-", "--pathspec-file-nul"}, nil},
	{"discard", "paths", "restore --worktree --pathspec-from-file=- --pathspec-file-nul", "路径", []string{"restore", "--worktree", "--pathspec-from-file=-", "--pathspec-file-nul"}, nil},
	{"discard", "untracked", "不跑 git，见下", "", nil, nil},
	{"commit", "", "commit -F -；amend 时 commit --amend -F -", "提交信息", []string{"commit", "-F", "-"}, []string{"commit", "--amend", "-F", "-"}},
	{"commit", "paths", "先按 stage 那一行暂存，成功了再按上一行提交", "", nil, nil},
	{"stage", "hunk", "apply --cached --whitespace=nowarn -", "serve 拼的补丁", []string{"apply", "--cached", "--whitespace=nowarn", "-"}, nil},
	{"unstage", "hunk", "apply --cached --whitespace=nowarn -", "补丁", []string{"apply", "--cached", "--whitespace=nowarn", "-"}, nil},
	{"discard", "hunk", "apply --whitespace=nowarn -", "补丁", []string{"apply", "--whitespace=nowarn", "-"}, nil},
	{proto.GitRunWorktreeAdd, "", "--git-dir=<公共目录> worktree add -b <分支> -- <路径> <基准>；已有分支省去 -b；detach 时换 --detach", "", nil, nil},
	{proto.GitRunWorktreeRemove, "", "--git-dir=<公共目录> worktree remove [--force] -- <路径>；deleteBranch 时再跑 --git-dir=<公共目录> update-ref --no-deref -d refs/heads/<分支> <哈希>（分支没有提交或仍被别的 worktree 使用时不删）", "", nil, nil},
	{proto.GitRunSwitch, "", "switch --no-guess -- <分支>", "", []string{"switch", "--no-guess", "--", "<分支>"}, nil},
	{proto.GitRunBranchCreate, "", "branch --no-track -- <分支> <基准的哈希>；track 时 branch --track -- <分支> refs/remotes/<基准>", "",
		[]string{"branch", "--no-track", "--", "<分支>", "<基准的哈希>"}, []string{"branch", "--track", "--", "<分支>", "refs/remotes/<基准>"}},
	{proto.GitRunBranchCreate, "switch", "switch --no-track -c <分支> -- <基准的哈希>；track 时 switch --track -c <分支> -- refs/remotes/<基准>", "",
		[]string{"switch", "--no-track", "-c", "<分支>", "--", "<基准的哈希>"}, []string{"switch", "--track", "-c", "<分支>", "--", "refs/remotes/<基准>"}},
	{proto.GitRunBranchDelete, "", "branch -d -- <分支>；force 时 branch -D -- <分支>", "",
		[]string{"branch", "-d", "--", "<分支>"}, []string{"branch", "-D", "--", "<分支>"}},
	{proto.GitRunFetch, "", "fetch", "", []string{"fetch"}, nil},
	{proto.GitRunPull, "", "pull --no-rebase --ff-only", "", []string{"pull", "--no-rebase", "--ff-only"}, nil},
	{proto.GitRunPush, "", "push -- <远端> refs/heads/<分支>:<远端的引用>", "", []string{"push", "--", "<远端>", "refs/heads/<分支>:<远端的引用>"}, nil},
	{proto.GitRunPush, "remote", "push -u -- <远端> refs/heads/<分支>:refs/heads/<分支>", "", []string{"push", "-u", "--", "<远端>", "refs/heads/<分支>:refs/heads/<分支>"}, nil},
}

func gitRunArgv(op, form string, alternate bool, replacements ...string) []string {
	for _, r := range gitRunCommands {
		if r.op == op && r.form == form {
			argv := r.argv
			if alternate {
				argv = r.alternate
			}
			args := append([]string{}, argv...)
			if len(replacements) > 0 {
				replacer := strings.NewReplacer(replacements...)
				for i, arg := range args {
					args[i] = replacer.Replace(arg)
				}
			}
			return args
		}
	}
	return nil
}

type gitJob struct {
	id, key string
	// common is the repository directory key named when the job was
	// accepted; worktree jobs refuse a different directory at that path.
	common os.FileInfo
	p      proto.GitRunParams
	g      gitRunner
	ctx    context.Context
	cancel context.CancelFunc
}

// worktreeGitFailure is a worktree git command that exited unsuccessfully;
// its output says why.
type worktreeGitFailure struct{ msg string }

func (e *worktreeGitFailure) Error() string { return e.msg }

func (s *serveState) gitRun(ctx context.Context, req *proto.Request, p proto.GitRunParams) (any, error) {
	if e := p.Validate(); e != nil {
		return nil, e
	}
	// Testing the platform doesn't start a process.
	if !gitSession(&exec.Cmd{}) {
		return nil, proto.Errorf(proto.CodeUnsupported, "git jobs require Linux")
	}
	readCtx, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()
	if !proto.GitRunSupported(toolVersion(readCtx, s.cli.env, "git", "--version", "git version ")) {
		return nil, proto.Errorf(proto.CodeUnsupported, "git 2.25 or later is required")
	}
	g, err := newServeGitRunner(s.cli.env, p.Repo)
	if err != nil {
		return nil, err
	}
	root, err := g.root(readCtx)
	if err != nil {
		return nil, err
	}
	g.repo = root
	common, err := g.layout(readCtx, "rev-parse", "--git-common-dir")
	if err != nil {
		return nil, proto.Errorf(proto.CodeInternalError, "git common directory lookup failed")
	}
	key := strings.TrimSuffix(string(common), "\n")
	if !path.IsAbs(key) {
		key = path.Join(root, key)
	}
	key = path.Clean(key)
	commonInfo, err := os.Stat(key)
	if err != nil {
		return nil, proto.Errorf(proto.CodeInternalError, "git common directory lookup failed")
	}
	if p.IsHunk() {
		v, err := s.gitHunkVersions(readCtx, g, p)
		if err != nil {
			return nil, err
		}
		// A stale version is always an asynchronous changed result, even when
		// its old range no longer fits the new text.
		if gitVersionsMatch(v, p) {
			if err = validateGitHunk(v, p); err != nil {
				return nil, err
			}
		}
	}
	s.gitMu.Lock()
	defer s.gitMu.Unlock()
	if s.gitJobs == nil {
		s.gitJobs = map[string]*gitJob{}
	}
	for _, job := range s.gitJobs {
		if job.key == key {
			return nil, proto.Errorf(proto.CodeBusy, "git repository is busy").With("job", job.id)
		}
	}
	if len(s.gitJobs) >= proto.MaxGitJobs {
		return nil, proto.Errorf(proto.CodeBusy, "too many git jobs")
	}
	s.gitNext++
	jobCtx, jobCancel := context.WithCancel(ctx)
	j := &gitJob{id: fmt.Sprintf("gj_%d", s.gitNext), key: key, common: commonInfo, p: p, g: g, ctx: jobCtx, cancel: jobCancel}
	s.gitJobs[j.id] = j
	req.AfterReply(func() {
		if !s.worker(ctx, func() {
			defer j.cancel()
			env, source, ok := s.gitEnvironment(ctx, j.ctx)
			var event proto.GitJob
			if ok {
				event = s.executeGitJob(j, env, source)
			} else {
				event = proto.GitJob{Job: j.id, Repo: j.g.repo, Op: j.p.Op, State: proto.GitJobCanceled}
			}
			s.gitMu.Lock()
			delete(s.gitJobs, j.id)
			s.gitMu.Unlock()
			// A disconnected client receives no completion; all processes have
			// already been reaped before the worker can leave.
			s.mu.Lock()
			closed := s.closed
			s.mu.Unlock()
			if ctx.Err() == nil && !closed {
				_ = req.Notify(proto.NotifyGitJob, event)
			}
		}) {
			j.cancel()
			s.gitMu.Lock()
			delete(s.gitJobs, j.id)
			s.gitMu.Unlock()
		}
	})
	return proto.GitRunResult{Job: j.id}, nil
}
func (s *serveState) gitCancel(p proto.GitCancelParams) (any, error) {
	s.gitMu.Lock()
	defer s.gitMu.Unlock()
	j := s.gitJobs[p.Job]
	if j == nil {
		return nil, proto.Errorf(proto.CodeNotFound, "git job does not exist")
	}
	j.cancel()
	return proto.GitCancelResult{}, nil
}
func (s *serveState) stopGitJobs() {
	s.gitMu.Lock()
	defer s.gitMu.Unlock()
	for _, j := range s.gitJobs {
		j.cancel()
	}
}
func (s *serveState) gitHunkVersions(ctx context.Context, g gitRunner, p proto.GitRunParams) (proto.GitFileVersionsResult, error) {
	v, err := s.gitFileVersions(ctx, proto.GitFileVersionsParams{Repo: g.repo, Path: p.Path, Split: true, Staged: p.Op == proto.GitRunUnstage})
	if err != nil {
		return proto.GitFileVersionsResult{}, err
	}
	return v.(proto.GitFileVersionsResult), nil
}
func gitVersionsMatch(v proto.GitFileVersionsResult, p proto.GitRunParams) bool {
	return v.OldID == p.Versions.Old && v.NewID == p.Versions.New
}
func validateGitHunk(v proto.GitFileVersionsResult, p proto.GitRunParams) error {
	if !v.Hunks {
		return proto.Errorf(proto.CodeInvalidParams, "file does not support hunks")
	}
	if p.Hunk.OldEnd > len(viewerLines(*v.Old)) || p.Hunk.NewEnd > len(viewerLines(*v.New)) {
		return proto.Errorf(proto.CodeInvalidParams, "hunk range exceeds text")
	}
	return nil
}
func gitPathsInput(paths []string) string {
	if len(paths) == 0 {
		return ""
	}
	return strings.Join(paths, "\x00") + "\x00"
}

// All untracked names must pass before either restore or deletion. os.Root
// contains parent symlink traversal; removing a final symlink removes the link.
func gitUntracked(ctx context.Context, g gitRunner, names []string) (*os.Root, bool) {
	out, err := g.run(ctx, "ls-files", "-z", "--others", "--exclude-standard")
	if err != nil {
		return nil, false
	}
	allowed := map[string]bool{}
	for _, name := range strings.Split(string(out), "\x00") {
		if !g.view.IsTemporaryPath(name) {
			allowed[name] = true
		}
	}
	root, err := os.OpenRoot(g.repo)
	if err != nil {
		return nil, false
	}
	for _, name := range names {
		info, err := root.Lstat(name)
		if !allowed[path.Clean(name)] || err != nil || (!info.Mode().IsRegular() && info.Mode()&os.ModeSymlink == 0) {
			root.Close()
			return nil, false
		}
	}
	return root, true
}

func (s *serveState) executeGitJob(j *gitJob, env []string, source string) (event proto.GitJob) {
	start := time.Now()
	event = proto.GitJob{Job: j.id, Repo: j.g.repo, Op: j.p.Op, State: proto.GitJobFailed}
	ctx, cancel := context.WithTimeout(j.ctx, gitJobTimeout)
	defer cancel()
	output := &gitTail{}
	worktreeRemoved := false
	defer func() {
		event.ElapsedMs = time.Since(start).Milliseconds()
		event.Output, event.OutputTruncated = output.result()
		if ctx.Err() != nil && !worktreeRemoved {
			event.Exit = nil
			event.Commit = nil
			event.Branch = nil
			event.Reason = ""
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				event.State = proto.GitJobFailed
				event.Reason = proto.GitJobTimeout
			} else {
				event.State = proto.GitJobCanceled
			}
		} else if event.State == proto.GitJobFailed && j.p.Op == proto.GitRunCommit {
			for _, marker := range []string{"[GNUPG:] FAILURE sign", "gpg failed to sign the data", "incorrect passphrase supplied to decrypt private key"} {
				if strings.Contains(event.Output, marker) {
					event.Reason = proto.GitJobSign
				}
			}
		} else if event.State == proto.GitJobFailed && event.Exit != nil && proto.GitRunSync(j.p.Op) && event.Reason == "" && gitSyncAuthFailure(event.Output) {
			// A confirmed divergence from the read runner takes precedence.
			event.Reason = proto.GitJobAuth
		}
		exit := "none"
		if event.Exit != nil {
			exit = fmt.Sprint(*event.Exit)
		}
		s.diagnostic(fmt.Sprintf("git job op=%s state=%s exit=%s elapsedMs=%d", j.p.Op, event.State, exit, event.ElapsedMs))
	}()
	p, g := j.p, j.g
	g.releaseView()
	if ctx.Err() != nil {
		return
	}
	var patch string
	if p.IsHunk() {
		v, err := s.gitHunkVersions(ctx, g, p)
		if err != nil {
			return
		}
		if !gitVersionsMatch(v, p) {
			event.Reason = proto.GitJobChanged
			return
		}
		if validateGitHunk(v, p) != nil {
			event.Reason = proto.GitJobChanged
			return
		}
		from, to := *v.Old, *v.New
		a, b := span{p.Hunk.OldStart, p.Hunk.OldEnd}, span{p.Hunk.NewStart, p.Hunk.NewEnd}
		if p.Op != proto.GitRunStage {
			from, to = to, from
			a, b = b, a
		}
		patch, err = hunkPatch(p.Path, from, to, a, b, 3)
		if err != nil {
			return
		}
	}
	if len(p.Untracked) > 0 || p.Amend {
		var err error
		g, err = g.withReadView(ctx, g.repo)
		if err != nil {
			return
		}
		defer g.releaseView()
	}
	var untracked *os.Root
	if len(p.Untracked) > 0 {
		var ok bool
		untracked, ok = gitUntracked(ctx, g, p.Untracked)
		if !ok {
			event.Reason = proto.GitJobChanged
			return
		}
		defer untracked.Close()
	}
	if p.Amend {
		out, err := g.run(ctx, "for-each-ref", "--contains", "HEAD", "refs/remotes/")
		if err != nil {
			return
		}
		if len(out) > 0 {
			event.Reason = proto.GitJobPushed
			return
		}
	}

	g.releaseView()
	executable := gitWriteExecutable(env, g.executable)

	runIn := func(repoDir string, argv []string, input string) bool {
		if ctx.Err() != nil {
			return false
		}
		code, ran, err := gitWriteProcess(ctx, executable, repoDir, env, argv, input, output)
		if ran {
			event.Env = source
		}
		if err == nil || code >= 0 {
			event.Exit = &code
		}
		return err == nil && code == 0
	}
	run := func(argv []string, input string) bool {
		return runIn(g.repo, argv, input)
	}
	execWorktree := func(repoDir string, argv []string) error {
		if !runIn(repoDir, argv, "") {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if event.Exit != nil && *event.Exit != 0 {
				return &worktreeGitFailure{fmt.Sprintf("git exited with status %d", *event.Exit)}
			}
			return &worktreeGitFailure{"git command failed"}
		}
		return nil
	}
	// ctx is the job's, or one that outlives its cancel to put back a
	// branch it just deleted.
	execWorktreeBranch := func(ctx context.Context, repoDir string, argv []string) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		code, ran, err := gitWriteProcess(ctx, executable, repoDir, env, argv, "", output)
		if ran && event.Env == "" {
			event.Env = source
		}
		if err != nil {
			return err
		}
		if code != 0 {
			return fmt.Errorf("git exited with status %d", code)
		}
		return nil
	}
	failWorktree := func(err error) {
		var ce *worktreeConflictError
		if errors.As(err, &ce) {
			event.Reason = ce.reason
		}
		// Git's own output already says why it failed; anything the helper
		// adds (a worktree left behind, say) is written after it.
		var gf *worktreeGitFailure
		bare := errors.As(err, &gf) && err == error(gf)
		if outStr, _ := output.result(); outStr == "" || !bare {
			_, _ = io.WriteString(output, strings.TrimSpace(err.Error())+"\n")
		}
	}
	switch {
	case p.Op == proto.GitRunWorktreeAdd:
		res, err := createManagedWorktree(ctx, s.cli.env, g.repo, worktreeCreateOptions{
			Name:         p.Worktree,
			Branch:       p.Branch,
			Base:         p.Base,
			Detach:       p.Detach,
			ExpectCommon: j.common,
			ViewRoot:     g.viewRoot,
			CustomExec:   execWorktree,
		})
		if err != nil {
			failWorktree(err)
			return
		}
		if res.Warning != "" {
			_, _ = io.WriteString(output, "warning: "+res.Warning+"\n")
		}
		event.Worktree = &proto.GitJobWorktree{Path: res.Path, Branch: res.Branch, Warning: res.Warning}
	case p.Op == proto.GitRunWorktreeRemove:
		res, err := removeManagedWorktree(ctx, s.cli.env, g.repo, p.Worktree, worktreeRemoveOptions{
			Force:               p.Force,
			DeleteBranch:        p.DeleteBranch,
			IgnoreSessions:      false,
			AllowRelative:       false,
			ExpectedBranch:      p.Branch,
			ExpectedHead:        p.Head,
			CheckExpectedBranch: p.Branch != "" || p.Detach,
			ExpectCommon:        j.common,
			ViewRoot:            g.viewRoot,
			Tmux:                &s.tmux,
			CustomExec:          execWorktree,
			BranchExec:          execWorktreeBranch,
		})
		if err != nil {
			failWorktree(err)
			return
		}
		worktreeRemoved = true
		if res.Warning != "" {
			_, _ = io.WriteString(output, res.Warning+"\n")
		}
		event.Worktree = &proto.GitJobWorktree{
			Path:          res.Path,
			Branch:        res.Branch,
			BranchDeleted: res.BranchDeleted,
			Warning:       res.Warning,
		}
	case p.Op == proto.GitRunSwitch || p.Op == proto.GitRunBranchCreate || p.Op == proto.GitRunBranchDelete:
		if !runGitBranchJob(ctx, g, p, &event, output, run) {
			return
		}
	case proto.GitRunSync(p.Op):
		if !runGitSyncJob(ctx, g, p, &event, run) {
			return
		}
	case p.IsHunk():
		if !run(gitRunArgv(p.Op, "hunk", false), patch) {
			return
		}
	case p.Op == proto.GitRunCommit:
		if len(p.Paths) > 0 && !run(gitRunArgv(proto.GitRunStage, "paths", false), gitPathsInput(p.Paths)) {
			return
		}
		if !run(gitRunArgv(p.Op, "", p.Amend), p.Message) {
			return
		}
		event.Commit = gitCommitMetadata(ctx, g)
	default:
		if len(p.Paths) > 0 && !run(gitRunArgv(p.Op, "paths", false), gitPathsInput(p.Paths)) {
			return
		}
		if untracked != nil {
			seen := map[string]bool{}
			for _, name := range p.Untracked {
				name = path.Clean(name)
				if seen[name] {
					continue
				}
				seen[name] = true
				if ctx.Err() != nil {
					return
				}
				if err := untracked.Remove(name); err != nil {
					return
				}
			}
		}
	}
	event.State = proto.GitJobDone
	return
}
func gitCommitMetadata(ctx context.Context, g gitRunner) *proto.GitJobCommit {
	g, err := g.withReadView(ctx, g.repo)
	if err != nil {
		return nil
	}
	defer g.closeView()
	hash, err := g.revision(ctx, "HEAD")
	if err == nil {
		files, e := g.run(ctx, "diff-tree", "--no-ext-diff", "--no-textconv", "--root", "--no-commit-id", "--name-only", "-r", "-z", hash, "--")
		// diff-tree omits merge commits unless their first parent is explicit.
		parents, e2 := g.run(ctx, "rev-list", "--parents", "-n", "1", hash, "--")
		fields := strings.Fields(string(parents))
		if e2 == nil && len(fields) > 1 {
			files, e = g.run(ctx, "diff", "--no-ext-diff", "--no-textconv", "--name-only", "-z", fields[1], hash, "--")
		}
		if e == nil {
			return &proto.GitJobCommit{Hash: hash, Files: strings.Count(string(files), "\x00")}
		}
	}
	return nil
}

func gitWriteExecutable(env []string, fallback string) string {
	foundPath := false
	var search string
	for _, kv := range env {
		if strings.HasPrefix(kv, "PATH=") {
			search = strings.TrimPrefix(kv, "PATH=")
			foundPath = true
		}
	}
	if !foundPath {
		return fallback
	}
	// Relative and empty entries would resolve against the repository, which
	// an agent can write; exec.LookPath refuses them for the same reason.
	for _, dir := range strings.Split(search, ":") {
		if !path.IsAbs(dir) {
			continue
		}
		name := path.Join(dir, "git")
		if i, err := os.Stat(name); err == nil && i.Mode().IsRegular() && i.Mode()&0111 != 0 {
			return name
		}
	}
	return fallback
}

// Explicit pipes keep cmd.Wait independent of background hook processes.
// Both descriptors share one pipe, retaining the kernel's arrival order.
func gitWriteProcess(ctx context.Context, exe, repo string, env, argv []string, input string, out io.Writer) (int, bool, error) {
	args := append([]string{"--no-pager", "--literal-pathspecs", "-c", "core.quotePath=false", "-C", repo}, argv...)
	cmd := exec.Command(exe, args...)
	cmd.Dir = repo
	cmd.Env = env
	// Give stdin an explicit pipe too. exec.Cmd's automatic stdin copier can
	// otherwise keep Wait blocked after git exits when a hook child retains
	// the read descriptor and the message is larger than the pipe buffer.
	var inputReader, inputWriter *os.File
	if input != "" {
		var err error
		inputReader, inputWriter, err = os.Pipe()
		if err != nil {
			return -1, false, errors.New("pipe unavailable")
		}
		defer inputReader.Close()
		defer inputWriter.Close()
		cmd.Stdin = inputReader
	}
	if !gitSession(cmd) {
		return -1, false, errors.New("unsupported platform")
	}
	r, w, err := os.Pipe()
	if err != nil {
		return -1, false, errors.New("pipe unavailable")
	}
	defer r.Close()
	cmd.Stdout, cmd.Stderr = w, w
	if err = cmd.Start(); err != nil {
		w.Close()
		return -1, false, errors.New("git could not start")
	}
	w.Close()
	var inputDone chan struct{}
	if inputReader != nil {
		inputReader.Close()
		inputDone = make(chan struct{})
		go func() { _, _ = io.WriteString(inputWriter, input); inputWriter.Close(); close(inputDone) }()
	}
	drained := make(chan struct{})
	go func() { _, _ = io.Copy(out, r); close(drained) }()
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err = <-done:
	case <-ctx.Done():
		gitStopSession(cmd.Process.Pid, gitCancelGrace)
		err = <-done
	}
	if inputDone != nil {
		inputWriter.Close()
		<-inputDone
	}
	// A git that exited by itself finished its work even when cancellation
	// arrived meanwhile; keep its status so a completed worktree remove is not
	// reported as canceled. Only a git stopped by a signal has none.
	exited := cmd.ProcessState != nil && cmd.ProcessState.Exited()
	if canceled := gitStopCanceledSession(ctx, cmd.Process.Pid); canceled != nil {
		r.Close()
		<-drained
		if !exited {
			return -1, true, canceled
		}
		return cmd.ProcessState.ExitCode(), true, err
	}
	select {
	case <-drained:
	case <-time.After(gitOutputGrace):
		r.Close()
		<-drained
	case <-ctx.Done():
		gitStopSession(cmd.Process.Pid, gitCancelGrace)
		r.Close()
		<-drained
		if !exited {
			return -1, true, ctx.Err()
		}
	}
	code := cmd.ProcessState.ExitCode()
	// A spontaneous signal has no exit code either.
	return code, true, err
}

// Completion and cancellation can both be ready at Wait, or cancellation can
// arrive while stdin finishes. Always clean up a canceled session after Wait;
// normal completion deliberately leaves background hook children alone.
func gitStopCanceledSession(ctx context.Context, sid int) error {
	if err := ctx.Err(); err != nil {
		gitStopSession(sid, gitCancelGrace)
		return err
	}
	return nil
}

type gitTail struct {
	mu        sync.Mutex
	b         []byte
	truncated bool
}

func (t *gitTail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	n := len(p)
	const capacity = proto.MaxGitJobOutput + utf8.UTFMax
	if len(t.b)+len(p) > proto.MaxGitJobOutput {
		t.truncated = true
	}
	if len(p) >= capacity {
		t.truncated = t.truncated || len(t.b)+len(p) > proto.MaxGitJobOutput
		t.b = append(t.b[:0], p[len(p)-capacity:]...)
		return n, nil
	}
	if len(t.b)+len(p) > capacity {
		t.b = t.b[len(t.b)+len(p)-capacity:]
	}
	t.b = append(t.b, p...)
	return n, nil
}
func (t *gitTail) result() (string, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	b := t.b
	cut := max(0, len(b)-proto.MaxGitJobOutput)
	if cut > 0 && !utf8.RuneStart(b[cut]) {
		first := cut - 1
		for first > 0 && cut-first < utf8.UTFMax && !utf8.RuneStart(b[first]) {
			first--
		}
		_, n := utf8.DecodeRune(b[first:])
		if n > 1 && first+n > cut {
			cut = first + n
		}
	}
	b = b[cut:]
	out := strings.ToValidUTF8(string(b), "\ufffd")
	// Replacement characters can expand invalid input; keep the encoded field
	// within the same byte limit while preserving complete UTF-8 characters.
	if len(out) > proto.MaxGitJobOutput {
		t.truncated = true
		b = []byte(out[len(out)-proto.MaxGitJobOutput:])
		for len(b) > 0 && !utf8.RuneStart(b[0]) {
			b = b[1:]
		}
		out = string(b)
	}
	return out, t.truncated
}
