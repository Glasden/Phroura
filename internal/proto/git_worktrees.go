package proto

const MethodGitWorktrees = "git.worktrees"
const MaxGitWorktrees = 32

type GitWorktreesParams struct {
	Repo string `json:"repo"`
}

func (p *GitWorktreesParams) Validate() *Error {
	if !validAbsolutePath(p.Repo) {
		return Errorf(CodeInvalidParams, "repo must be an absolute path without NUL")
	}
	return nil
}

type GitWorktree struct {
	Path    string  `json:"path"`
	Branch  string  `json:"branch"`
	Head    *string `json:"head"`
	Main    bool    `json:"main"`
	Changes *int    `json:"changes"`
	State   *string `json:"state"`
	// CreatedAt is RFC 3339, UTC; a linked worktree's, when it can be told.
	CreatedAt string `json:"createdAt,omitempty"`
}

type GitWorktreesResult struct {
	Current   string        `json:"current"`
	Worktrees []GitWorktree `json:"worktrees"`
	Truncated bool          `json:"truncated,omitempty"`
}
