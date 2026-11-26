package proto

import (
	"path"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Channel B's writes (§6.8 git.run, ADR-0031): run as jobs in the user's
// own git environment, only ever on the user's click.
const (
	MethodGitRun    = "git.run"
	MethodGitCancel = "git.cancel"
	NotifyGitJob    = "git.job"
)

// The ops of git.run.
const (
	GitRunStage          = "stage"
	GitRunUnstage        = "unstage"
	GitRunDiscard        = "discard"
	GitRunCommit         = "commit"
	GitRunWorktreeAdd    = "worktree.add"
	GitRunWorktreeRemove = "worktree.remove"
	// Branches (ADR-0031 stage 3).
	GitRunSwitch       = "switch"
	GitRunBranchCreate = "branch.create"
	GitRunBranchDelete = "branch.delete"
	// Sync (ADR-0031 stage 4): the only writes that go on the network.
	GitRunFetch = "fetch"
	GitRunPull  = "pull"
	GitRunPush  = "push"
)

// GitRunSync reports whether op goes on the network: fetch, pull or push,
// which "Run in terminal" is offered for whenever they fail.
func GitRunSync(op string) bool {
	return op == GitRunFetch || op == GitRunPull || op == GitRunPush
}

// Limits of git.run (§6.8).
const (
	MaxGitRunPaths     = 2000     // paths and untracked together
	MaxGitMessage      = 65536    // characters of a commit message
	MaxGitVersionID    = 128      // characters of an oldId or newId
	MaxGitJobOutput    = 64 << 10 // bytes of a job's output kept, its end
	MaxGitJobs         = 4        // jobs one serve runs at once
	GitJobTimeoutSecs  = 600
	GitRunMinVersion   = "2.25"
	gitRunMinMajor     = 2
	gitRunMinMinor     = 25
	gitJobIDPattern    = `^gj_[0-9]+$`
	gitJobIDMaxLength  = 32
	gitHunkMaxLine     = 1 << 24
	gitMessageMaxBytes = 4 * MaxGitMessage
)

// The states of a finished job.
const (
	GitJobDone     = "done"
	GitJobFailed   = "failed"
	GitJobCanceled = "canceled"
)

// The reasons a job failed, when serve knows one.
const (
	GitJobChanged  = "changed"  // what was to change changed; nothing ran
	GitJobPushed   = "pushed"   // the commit to amend is on a remote branch
	GitJobBusy     = "busy"     // worktree to remove has an active session using it
	GitJobDirty    = "dirty"    // worktree to remove has uncommitted changes
	GitJobUnmerged = "unmerged" // worktree to remove has unmerged local commits
	GitJobTimeout  = "timeout"  // killed after GitJobTimeoutSecs
	GitJobSign     = "sign"     // signing the commit needed a passphrase
	// Stages 3 and 4. Unmerged also says branch.delete's -d was refused.
	GitJobOperation = "operation" // a rebase, merge… is unfinished: no switch, no pull
	GitJobUpstream  = "upstream"  // pull or push: no upstream, or not on a remote
	GitJobDetached  = "detached"  // pull or push: HEAD is detached
	GitJobDiverged  = "diverged"  // pull: the branch and its upstream forked
	GitJobAuth      = "auth"      // fetch, pull or push: authentication failed
)

// The environments a job ran in.
const (
	GitEnvLogin = "login" // the user's login shell's
	GitEnvServe = "serve" // serve's own: resolving the login one failed
)

var gitJobID = regexp.MustCompile(gitJobIDPattern)

// ValidGitJobID reports whether id is a job id serve could have made.
func ValidGitJobID(id string) bool {
	return len(id) <= gitJobIDMaxLength && gitJobID.MatchString(id)
}

// GitRunSupported reports whether git at version, as hello reports it, can
// run git.run: 2.25 or later, which has --pathspec-from-file.
func GitRunSupported(git Tool) bool {
	if !git.Available {
		return false
	}
	major, rest, ok := strings.Cut(git.Version, ".")
	if !ok {
		return false
	}
	minor := rest
	if i := strings.IndexFunc(rest, func(r rune) bool { return r < '0' || r > '9' }); i >= 0 {
		minor = rest[:i]
	}
	m, err1 := strconv.Atoi(major)
	n, err2 := strconv.Atoi(minor)
	if err1 != nil || err2 != nil {
		return false
	}
	return m > gitRunMinMajor || m == gitRunMinMajor && n >= gitRunMinMinor
}

// GitHunk is a block of a split comparison's two texts (§6.8): lines of
// Old and New split at "\n", from 0, end exclusive.
type GitHunk struct {
	OldStart int `json:"oldStart"`
	OldEnd   int `json:"oldEnd"`
	NewStart int `json:"newStart"`
	NewEnd   int `json:"newEnd"`
}

// GitVersions are git.fileVersions's OldID and NewID as the terminal showed
// the hunk against.
type GitVersions struct {
	Old string `json:"old"`
	New string `json:"new"`
}

// GitRunParams ask for one write. File ops give Paths (and Untracked, for
// discard); a hunk op gives Path, Hunk and Versions; commit gives Message,
// and Paths to stage first while nothing is staged; worktree ops give
// Worktree and their options (ADR-0091).
type GitRunParams struct {
	Repo         string       `json:"repo"`
	Op           string       `json:"op"`
	Paths        []string     `json:"paths,omitempty"`
	Untracked    []string     `json:"untracked,omitempty"`
	Path         string       `json:"path,omitempty"`
	Hunk         *GitHunk     `json:"hunk,omitempty"`
	Versions     *GitVersions `json:"versions,omitempty"`
	Message      string       `json:"message,omitempty"`
	Amend        bool         `json:"amend,omitempty"`
	Worktree     string       `json:"worktree,omitempty"`
	Branch       string       `json:"branch,omitempty"`
	Head         string       `json:"head,omitempty"`
	Base         string       `json:"base,omitempty"`
	Detach       bool         `json:"detach,omitempty"`
	Force        bool         `json:"force,omitempty"`
	DeleteBranch bool         `json:"deleteBranch,omitempty"`
	// Track has branch.create set its base, a remote-tracking branch, as
	// the new branch's upstream; Switch has it switch to the new branch.
	Track  bool `json:"track,omitempty"`
	Switch bool `json:"switch,omitempty"`
	// Remote is where a first push goes, setting the upstream.
	Remote string `json:"remote,omitempty"`
}

// ValidGitCommitHash reports whether s is a 7–64 character hexadecimal commit
// hash suitable for worktree.remove's expected head check.
func ValidGitCommitHash(s string) bool {
	if len(s) < 7 || len(s) > 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

// ValidWorktreeTarget reports whether s is a valid worktree.remove target:
// either a managed worktree name or a clean canonical absolute path without
// control characters or "." / ".." segments.
func ValidWorktreeTarget(s string) bool {
	if s == "" || len(s) > 4096 || hasControl(s) {
		return false
	}
	if ValidWorktreeName(s) {
		return true
	}
	if !strings.HasPrefix(s, "/") || s == "/" {
		return false
	}
	for _, seg := range strings.Split(s[1:], "/") {
		if seg == "" || seg == "." || seg == ".." {
			return false
		}
	}
	return true
}

// ValidWorktreePathInput validates a worktree name or path input, optionally
// allowing relative paths (such as "." or "./wt") for the server-side CLI.
func ValidWorktreePathInput(s string, allowRelative bool) bool {
	if s == "" || len(s) > 4096 || hasControl(s) {
		return false
	}
	if ValidWorktreeTarget(s) {
		return true
	}
	if !allowRelative {
		return false
	}
	if s == "." {
		return true
	}
	if strings.HasPrefix(s, "/") || !strings.Contains(s, "/") {
		return false
	}
	trimmed := strings.TrimSuffix(s, "/")
	if trimmed == "" {
		return false
	}
	for _, seg := range strings.Split(trimmed, "/") {
		if seg == "" || seg == ".." {
			return false
		}
	}
	return true
}

// IsHunk reports whether p asks for a hunk op.
func (p *GitRunParams) IsHunk() bool {
	return p.Path != "" || p.Hunk != nil || p.Versions != nil
}

func (p *GitRunParams) Validate() *Error {
	if !validAbsolutePath(p.Repo) {
		return Errorf(CodeInvalidParams, "invalid repo")
	}
	switch p.Op {
	case GitRunStage, GitRunUnstage, GitRunDiscard, GitRunCommit, GitRunWorktreeAdd, GitRunWorktreeRemove:
	case GitRunSwitch, GitRunBranchCreate, GitRunBranchDelete, GitRunFetch, GitRunPull, GitRunPush:
		return p.validateBranchOrSync()
	default:
		return Errorf(CodeInvalidParams, "unknown git op")
	}
	if p.Track || p.Switch || p.Remote != "" {
		return Errorf(CodeInvalidParams, "track, switch and remote belong to branch and sync ops")
	}
	if p.Op == GitRunWorktreeAdd || p.Op == GitRunWorktreeRemove {
		if len(p.Paths) != 0 || len(p.Untracked) != 0 || p.IsHunk() || p.Message != "" || p.Amend {
			return Errorf(CodeInvalidParams, "worktree op takes worktree parameters alone")
		}
		if p.Op == GitRunWorktreeAdd {
			if p.Force || p.DeleteBranch || p.Head != "" {
				return Errorf(CodeInvalidParams, "force, deleteBranch and head belong to worktree.remove")
			}
			if !ValidWorktreeName(p.Worktree) {
				return Errorf(CodeInvalidParams, "invalid worktree name")
			}
			if p.Detach && p.Branch != "" {
				return Errorf(CodeInvalidParams, "detach and branch are mutually exclusive")
			}
			if p.Branch != "" && !ValidGitBranch(p.Branch) {
				return Errorf(CodeInvalidParams, "invalid branch name")
			}
			if p.Base != "" && !ValidGitRevision(p.Base) {
				return Errorf(CodeInvalidParams, "invalid base revision")
			}
			return nil
		}
		if p.Base != "" {
			return Errorf(CodeInvalidParams, "base belongs to worktree.add")
		}
		if p.Detach && (p.Branch != "" || p.DeleteBranch) {
			return Errorf(CodeInvalidParams, "detach conflicts with branch and deleteBranch")
		}
		if p.Branch != "" && !ValidGitBranch(p.Branch) {
			return Errorf(CodeInvalidParams, "invalid branch name")
		}
		if p.Head != "" && !ValidGitCommitHash(p.Head) {
			return Errorf(CodeInvalidParams, "invalid head commit hash")
		}
		if !ValidWorktreeTarget(p.Worktree) {
			return Errorf(CodeInvalidParams, "invalid worktree target")
		}
		return nil
	}
	if p.Worktree != "" || p.Branch != "" || p.Head != "" || p.Base != "" || p.Detach || p.Force || p.DeleteBranch {
		return Errorf(CodeInvalidParams, "worktree parameters belong to worktree ops")
	}
	if p.Op != GitRunCommit && (p.Message != "" || p.Amend) {
		return Errorf(CodeInvalidParams, "message and amend belong to commit")
	}
	if p.IsHunk() {
		if p.Op == GitRunCommit || len(p.Paths) != 0 || len(p.Untracked) != 0 {
			return Errorf(CodeInvalidParams, "a hunk op takes path, hunk and versions alone")
		}
		if e := ValidGitPath(p.Path); e != nil {
			return e
		}
		h, v := p.Hunk, p.Versions
		if h == nil || v == nil {
			return Errorf(CodeInvalidParams, "a hunk op needs path, hunk and versions")
		}
		if h.OldStart < 0 || h.OldStart > h.OldEnd || h.OldEnd > gitHunkMaxLine || h.NewStart < 0 || h.NewStart > h.NewEnd || h.NewEnd > gitHunkMaxLine {
			return Errorf(CodeInvalidParams, "invalid hunk range")
		}
		for _, id := range []string{v.Old, v.New} {
			if id == "" || len(id) > MaxGitVersionID || hasControl(id) {
				return Errorf(CodeInvalidParams, "invalid versions")
			}
		}
		return nil
	}
	if len(p.Untracked) != 0 && p.Op != GitRunDiscard {
		return Errorf(CodeInvalidParams, "untracked belongs to discard")
	}
	n := len(p.Paths) + len(p.Untracked)
	if n > MaxGitRunPaths || n == 0 && p.Op != GitRunCommit {
		return Errorf(CodeInvalidParams, "paths must be 1-%d", MaxGitRunPaths)
	}
	for _, list := range [][]string{p.Paths, p.Untracked} {
		for _, name := range list {
			if e := ValidGitPath(name); e != nil {
				return e
			}
		}
	}
	if p.Op == GitRunCommit {
		if strings.TrimSpace(p.Message) == "" || len(p.Message) > gitMessageMaxBytes || utf8.RuneCountInString(p.Message) > MaxGitMessage || strings.ContainsRune(p.Message, 0) || !utf8.ValidString(p.Message) {
			return Errorf(CodeInvalidParams, "commit needs a message of at most %d characters", MaxGitMessage)
		}
	}
	return nil
}

// validateBranchOrSync checks the ops of stages 3 and 4, which take only
// the fields §6.8 gives each of them.
func (p *GitRunParams) validateBranchOrSync() *Error {
	if len(p.Paths) != 0 || len(p.Untracked) != 0 || p.IsHunk() || p.Message != "" || p.Amend ||
		p.Worktree != "" || p.Detach || p.DeleteBranch {
		return Errorf(CodeInvalidParams, "%s takes no file, commit or worktree parameters", p.Op)
	}
	allowed := map[string]bool{}
	switch p.Op {
	case GitRunSwitch:
		allowed["branch"] = true
	case GitRunBranchCreate:
		allowed["branch"], allowed["base"], allowed["track"], allowed["switch"] = true, true, true, true
	case GitRunBranchDelete:
		allowed["branch"], allowed["head"], allowed["force"] = true, true, true
	case GitRunPush:
		allowed["remote"] = true
	}
	given := map[string]bool{
		"branch": p.Branch != "", "base": p.Base != "", "track": p.Track, "switch": p.Switch,
		"head": p.Head != "", "force": p.Force, "remote": p.Remote != "",
	}
	for name, set := range given {
		if set && !allowed[name] {
			return Errorf(CodeInvalidParams, "%s does not take %s", p.Op, name)
		}
	}
	if allowed["branch"] && !ValidGitBranch(p.Branch) {
		return Errorf(CodeInvalidParams, "invalid branch name")
	}
	if p.Base != "" && !ValidGitRevision(p.Base) {
		return Errorf(CodeInvalidParams, "invalid base revision")
	}
	if p.Track && (p.Base == "" || !ValidGitBranch(p.Base)) {
		return Errorf(CodeInvalidParams, "track needs a remote-tracking branch as base")
	}
	if p.Head != "" && !ValidGitCommitHash(p.Head) {
		return Errorf(CodeInvalidParams, "invalid head commit hash")
	}
	if p.Remote != "" && !ValidGitBranch(p.Remote) {
		return Errorf(CodeInvalidParams, "invalid remote name")
	}
	return nil
}

// ValidGitPath checks a path relative to a worktree's root, as
// git.fileVersions and git.run take them.
func ValidGitPath(name string) *Error {
	for _, segment := range strings.Split(name, "/") {
		if segment == ".." {
			return Errorf(CodeInvalidParams, "path must not contain parent segments")
		}
	}
	clean := path.Clean(name)
	if name == "" || path.IsAbs(name) || clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || strings.ContainsRune(name, 0) || !utf8.ValidString(name) {
		return Errorf(CodeInvalidParams, "path must be repository relative")
	}
	return nil
}

// GitRunResult is the job that runs it.
type GitRunResult struct {
	Job string `json:"job"`
}

type GitCancelParams struct {
	Job string `json:"job"`
}

func (p *GitCancelParams) Validate() *Error {
	if !ValidGitJobID(p.Job) {
		return Errorf(CodeInvalidParams, "invalid job")
	}
	return nil
}

type GitCancelResult struct{}

// GitJob is git.job: a job's end. Output is untrusted and may hold
// credentials: shown in the panel alone, never logged.
type GitJob struct {
	Job             string          `json:"job"`
	Repo            string          `json:"repo"`
	Op              string          `json:"op"`
	State           string          `json:"state"`
	Exit            *int            `json:"exit,omitempty"`
	Reason          string          `json:"reason,omitempty"`
	Env             string          `json:"env,omitempty"`
	ElapsedMs       int64           `json:"elapsedMs"`
	Output          string          `json:"output,omitempty"`
	OutputTruncated bool            `json:"outputTruncated,omitempty"`
	Commit          *GitJobCommit   `json:"commit,omitempty"`
	Worktree        *GitJobWorktree `json:"worktree,omitempty"`
	Branch          *GitJobBranch   `json:"branch,omitempty"`
	Push            *GitJobPush     `json:"push,omitempty"`
}

// GitJobBranch is the branch a switch, branch.create or branch.delete job
// switched to, created or deleted, and the commit it was at then.
type GitJobBranch struct {
	Name string `json:"name"`
	Hash string `json:"hash"`
}

// GitJobPush is where a push job pushed, or meant to: the remote, the local
// branch and the remote's full ref; SetUpstream for a first push.
type GitJobPush struct {
	Remote      string `json:"remote"`
	Branch      string `json:"branch"`
	Ref         string `json:"ref"`
	SetUpstream bool   `json:"setUpstream,omitempty"`
}

// GitJobCommit is the commit a commit job made: its hash, and how many
// paths it changed against its first parent.
type GitJobCommit struct {
	Hash  string `json:"hash"`
	Files int    `json:"files"`
}

// GitJobWorktree is the worktree a worktree job created or removed (ADR-0091).
type GitJobWorktree struct {
	Path          string `json:"path"`
	Branch        string `json:"branch,omitempty"`
	BranchDeleted bool   `json:"branchDeleted,omitempty"`
	Warning       string `json:"warning,omitempty"`
}
