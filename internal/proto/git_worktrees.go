package proto

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

const MethodGitWorktrees = "git.worktrees"
const MaxGitWorktrees = 32

var worktreeNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// ValidWorktreeName reports whether name may identify a Phroura-managed
// worktree directory (<repo>/.phroura/worktrees/<name>) and its default wt/<name>
// branch.
func ValidWorktreeName(name string) bool {
	if !worktreeNameRe.MatchString(name) {
		return false
	}
	return !strings.Contains(name, "..") && !strings.HasSuffix(name, ".") && !strings.HasSuffix(name, ".lock")
}

// ValidGitBranch reports whether name is a valid local branch name suitable for
// git branch / git worktree add -b after "--".
func ValidGitBranch(name string) bool {
	if name == "" || len(name) > 255 || name == "HEAD" || !utf8.ValidString(name) || hasControl(name) {
		return false
	}
	if strings.HasPrefix(name, "-") || strings.HasPrefix(name, "/") || strings.HasSuffix(name, "/") ||
		strings.HasPrefix(name, ".") || strings.HasSuffix(name, ".") || strings.HasSuffix(name, ".lock") {
		return false
	}
	if strings.Contains(name, "//") || strings.Contains(name, "..") || strings.Contains(name, "@{") || strings.Contains(name, "/.") || strings.Contains(name, ".lock/") {
		return false
	}
	if strings.ContainsAny(name, ":*?[\\^~") {
		return false
	}
	for _, r := range name {
		if unicode.IsSpace(r) {
			return false
		}
	}
	return true
}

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
	// Upstream, Ahead and Behind are GitChangesResult's, read with Changes:
	// omitted when that could not be, and while HEAD is detached.
	Upstream string `json:"upstream,omitempty"`
	Ahead    *int   `json:"ahead,omitempty"`
	Behind   *int   `json:"behind,omitempty"`
	// Base, BaseAhead and BaseBehind describe how this worktree's HEAD stands
	// against the repository default branch; omitted when no default branch
	// can be resolved, while HEAD is unborn, or if rev-list fails (ADR-0091).
	Base       string `json:"base,omitempty"`
	BaseAhead  *int   `json:"baseAhead,omitempty"`
	BaseBehind *int   `json:"baseBehind,omitempty"`
	// CreatedAt is RFC 3339, UTC; a linked worktree's, when it can be told.
	CreatedAt string `json:"createdAt,omitempty"`
}

type GitWorktreesResult struct {
	Current   string        `json:"current"`
	Worktrees []GitWorktree `json:"worktrees"`
	Truncated bool          `json:"truncated,omitempty"`
}
