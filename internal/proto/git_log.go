package proto

// Channel B's read-only history and branch queries (§6.8, ADR-0031).
const (
	MethodGitLog  = "git.log"
	MethodGitRefs = "git.refs"
)

// Limits of git.log and git.refs (§6.8).
const (
	DefaultGitLogLimit = 100
	MaxGitLogLimit     = 200
	MaxGitLogSkip      = 10000
	MaxGitSubject      = 512      // bytes of a commit's first line
	MaxGitAuthor       = 128      // bytes of an author's name
	MaxGitBody         = 16 << 10 // bytes of the message after its first line
	MaxGitCommitRefs   = 16       // refs listed on one commit
	MaxGitLocalCommits = 2000     // commits counted as on no remote
	MaxGitRefs         = 500      // local branches, and remote ones, listed
)

// The kinds of a GitRef.
const (
	GitRefBranch = "branch"
	GitRefRemote = "remote"
	GitRefTag    = "tag"
)

// The unfinished operations GitChangesResult.Operation names, in the
// order serve looks for them.
const (
	GitOpRebase     = "rebase"
	GitOpAm         = "am"
	GitOpMerge      = "merge"
	GitOpCherryPick = "cherry-pick"
	GitOpRevert     = "revert"
	GitOpBisect     = "bisect"
)

// GitLogParams ask for a page of commits: from Rev, HEAD when empty, or
// with All from every local and remote branch and every worktree's HEAD.
type GitLogParams struct {
	Repo  string `json:"repo"`
	Rev   string `json:"rev,omitempty"`
	All   bool   `json:"all,omitempty"`
	Skip  int    `json:"skip,omitempty"`
	Limit int    `json:"limit,omitempty"`
	// Body asks for each commit's message after its first line.
	Body bool `json:"body,omitempty"`
}

func (p *GitLogParams) Validate() *Error {
	if !validAbsolutePath(p.Repo) || p.Rev != "" && !ValidGitRevision(p.Rev) {
		return Errorf(CodeInvalidParams, "invalid repo or rev")
	}
	if p.All && p.Rev != "" {
		return Errorf(CodeInvalidParams, "all and rev are mutually exclusive")
	}
	if p.Skip < 0 || p.Skip > MaxGitLogSkip {
		return Errorf(CodeInvalidParams, "skip must be 0-%d", MaxGitLogSkip)
	}
	if p.Limit < 0 || p.Limit > MaxGitLogLimit {
		return Errorf(CodeInvalidParams, "limit must be 1-%d", MaxGitLogLimit)
	}
	return nil
}

// Revision is where the walk starts when All is not set.
func (p *GitLogParams) Revision() string {
	if p.Rev == "" {
		return "HEAD"
	}
	return p.Rev
}

// PageSize is Limit, or its default.
func (p *GitLogParams) PageSize() int {
	if p.Limit == 0 {
		return DefaultGitLogLimit
	}
	return p.Limit
}

// GitRef is a ref that points at a commit. Head marks the branch the
// worktree asked about has checked out.
type GitRef struct {
	Name string `json:"name"`
	Kind string `json:"kind"`
	Head bool   `json:"head,omitempty"`
}

// GitCommit is one commit of git.log. Its text is the repository's,
// untrusted. Local says no remote-tracking branch has it.
type GitCommit struct {
	Hash          string   `json:"hash"`
	Parents       []string `json:"parents"`
	Subject       string   `json:"subject"`
	Author        string   `json:"author"`
	Time          string   `json:"time"` // the committer's, RFC 3339, UTC
	Refs          []GitRef `json:"refs"`
	RefsTruncated bool     `json:"refsTruncated,omitempty"`
	Local         bool     `json:"local,omitempty"`
	// Body is set, to "" as well, only when it was asked for.
	Body          *string `json:"body,omitempty"`
	BodyTruncated bool    `json:"bodyTruncated,omitempty"`
}

// GitLogResult is a page of commits, each before all its parents. State
// is the opaque fingerprint of where the walk started: a page whose State
// differs from the first page's is of other refs.
type GitLogResult struct {
	Commits        []GitCommit `json:"commits"`
	More           bool        `json:"more"`
	State          string      `json:"state"`
	LocalTruncated bool        `json:"localTruncated,omitempty"`
}

type GitRefsParams struct {
	Repo string `json:"repo"`
}

func (p *GitRefsParams) Validate() *Error {
	if !validAbsolutePath(p.Repo) {
		return Errorf(CodeInvalidParams, "repo must be an absolute path without NUL")
	}
	return nil
}

// GitBranch is a local branch, or a remote-tracking one, which has only
// Name, Hash and Time. Worktree is the root of the worktree that has it
// checked out.
type GitBranch struct {
	Name     string `json:"name"`
	Hash     string `json:"hash"`
	Time     string `json:"time"` // its last commit's committer time, RFC 3339, UTC
	Head     bool   `json:"head,omitempty"`
	Upstream string `json:"upstream,omitempty"`
	Ahead    *int   `json:"ahead,omitempty"`
	Behind   *int   `json:"behind,omitempty"`
	Worktree string `json:"worktree,omitempty"`
}

// GitRefsResult lists the branches, newest first. Default is the branch
// the repository's changes are usually compared with.
type GitRefsResult struct {
	Default   string      `json:"default,omitempty"`
	Branches  []GitBranch `json:"branches"`
	Remotes   []GitBranch `json:"remotes"`
	Truncated bool        `json:"truncated,omitempty"`
	// RemoteNames are the repository's remotes, sorted, at most
	// MaxGitRemoteNames: names alone, as their URLs may hold credentials.
	RemoteNames []string `json:"remoteNames,omitempty"`
}

// MaxGitRemoteNames is how many remotes git.refs names.
const MaxGitRemoteNames = 32
