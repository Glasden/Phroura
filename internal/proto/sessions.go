package proto

import (
	"crypto/rand"
	"encoding/hex"
	"strings"
	"time"
	"unicode/utf8"
)

// sessions.list (§6.7).
const (
	DefaultSessionsLimit = 200
	MaxSessionsLimit     = 1000
	// MaxSessionTitleLen is how long a conversation's title is, in runes.
	MaxSessionTitleLen = 80
	// MaxSessionRoots bounds the roots one agent may be given.
	MaxSessionRoots = 32
)

// SessionsListParams are sessions.list's: all optional.
type SessionsListParams struct {
	Agents []string `json:"agents,omitempty"`
	// Since is an RFC 3339 time: conversations updated before it are left
	// out.
	Since string `json:"since,omitempty"`
	Limit int    `json:"limit,omitempty"`
	// Roots are each agent's configuration directories, "~" and "*"
	// allowed; an agent left out has its default.
	Roots map[string][]string `json:"roots,omitempty"`
}

// SessionAgents are the agents sessions.list reads (§6.7).
var SessionAgents = func() []string {
	var kinds []string
	for _, s := range Agents {
		if s.Sessions {
			kinds = append(kinds, s.Kind)
		}
	}
	return kinds
}()

// DefaultSessionRoots are each agent's roots when the request names none.
var DefaultSessionRoots = func() map[string][]string {
	roots := make(map[string][]string)
	for _, s := range Agents {
		if s.Sessions {
			roots[s.Kind] = s.DefaultRoots
		}
	}
	return roots
}()

func (p *SessionsListParams) Validate() *Error {
	for _, a := range p.Agents {
		if !SessionAgent(a) {
			return Errorf(CodeInvalidParams, "unknown agent")
		}
	}
	if p.Since != "" && !validRFC3339(p.Since) {
		return Errorf(CodeInvalidParams, "since must be an RFC 3339 time")
	}
	if p.Limit < 0 || p.Limit > MaxSessionsLimit {
		return Errorf(CodeInvalidParams, "limit must be 0-%d", MaxSessionsLimit)
	}
	for agent, roots := range p.Roots {
		if !SessionAgent(agent) || len(roots) > MaxSessionRoots {
			return Errorf(CodeInvalidParams, "invalid roots")
		}
		for _, r := range roots {
			if !ValidSessionRoot(r) {
				return Errorf(CodeInvalidParams, "a root must be an absolute path or start with ~/")
			}
		}
	}
	return nil
}

// ListLimit is how many conversations the result holds at most.
func (p *SessionsListParams) ListLimit() int {
	if p.Limit == 0 {
		return DefaultSessionsLimit
	}
	return p.Limit
}

// RootsOf returns agent's roots: the request's, or the default.
func (p *SessionsListParams) RootsOf(agent string) []string {
	if r, ok := p.Roots[agent]; ok {
		return r
	}
	return DefaultSessionRoots[agent]
}

func validRFC3339(s string) bool {
	_, err := time.Parse(time.RFC3339, s)
	return err == nil
}

// ValidSessionRoot reports whether r may be a sessions.list root: an
// absolute path or one under the home directory, "~" alone included,
// without NUL or control characters and no longer than a path may be.
func ValidSessionRoot(r string) bool {
	if r == "" || len(r) > 4096 || hasControl(r) || !utf8.ValidString(r) {
		return false
	}
	return r == "~" || strings.HasPrefix(r, "/") || strings.HasPrefix(r, "~/")
}

// AgentSession is one conversation an agent keeps (§6.7).
type AgentSession struct {
	Agent          string `json:"agent"`
	ID             string `json:"id"`
	CWD            string `json:"cwd"`
	Title          string `json:"title"`
	StartedAt      string `json:"startedAt"`
	UpdatedAt      string `json:"updatedAt"`
	Root           string `json:"root"`
	TranscriptPath string `json:"transcriptPath"`
	// Role is the conversation's role from roles.json (§6.7, ADR-0130).
	Role string `json:"role,omitempty"`
}

// SessionsListResult is sessions.list's result.
type SessionsListResult struct {
	Sessions []AgentSession `json:"sessions"`
}

// SessionTitle makes s a conversation's title (§6.7): control characters
// out, runs of white space one space, at most MaxSessionTitleLen runes.
func SessionTitle(s string) string {
	var b strings.Builder
	space, n := false, 0
	for _, r := range strings.TrimSpace(s) {
		if n >= MaxSessionTitleLen {
			break
		}
		switch {
		case r == utf8.RuneError || isFormat(r):
			continue
		case r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '\f' || r == '\v' || r == 0x85 || r == 0xa0 || r == 0x2028 || r == 0x2029:
			space = true
			continue
		case r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0):
			continue
		}
		if space && b.Len() > 0 {
			// A space only with room for what follows it: no title ends
			// in one.
			if n+2 > MaxSessionTitleLen {
				break
			}
			b.WriteByte(' ')
			n++
		}
		space = false
		b.WriteRune(r)
		n++
	}
	return b.String()
}

// NewTmuxSep returns what separates the fields of a format tmux prints, new each
// time. No fixed string does: tmux passes tabs and newlines in paths through as
// they are, and escapes a control character in the format itself (3.4 writes a
// unit separator as "\037"). A path cannot hold a token made after it. The "$p" is
// for TmuxPrinted; the rest is printable and nothing a format reads specially.
func NewTmuxSep() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return "|" + hex.EncodeToString(b[:]) + "$p|"
}

// TmuxPrinted returns output, what tmux printed for a format holding sep, with its
// "$"s as they were. tmux 3.4 alone writes a "$" before a letter, "_" or "{" as
// `\$` and leaves backslashes alone, so such a `\$` is always its doing: a directory
// called `\$x` prints as `\\$x`. Every other version prints that directory as `\$x`,
// so what decides is how sep came back, not a version number: the server does the
// printing, and it can be older than the tmux on PATH. The control characters 3.4
// and later print as `\033` and so on stay that way: a directory called `\033`
// prints the same.
func TmuxPrinted(output, sep string) string {
	if !strings.Contains(output, strings.ReplaceAll(sep, "$", `\$`)) {
		return output
	}
	var b strings.Builder
	for i := 0; i < len(output); i++ {
		if output[i] == '\\' && i+2 < len(output) && output[i+1] == '$' && tmuxEscapesDollarBefore(output[i+2]) {
			continue
		}
		b.WriteByte(output[i])
	}
	return b.String()
}

func tmuxEscapesDollarBefore(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_' || c == '{'
}

// TmuxLiteral keeps s from being read as a format. tmux expands new-session's -s
// and rename-session's new name, and "#(cmd)" in a format runs cmd, so a session
// called that would run it. "##" gives back "#", except that tmux copies a run of
// #s right before "[" as it stands: doubling those would make another name, and
// everything that looks the session up by its name would miss (protocol §6.5).
func TmuxLiteral(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		if s[i] != '#' {
			b.WriteByte(s[i])
			i++
			continue
		}
		run := i
		for i < len(s) && s[i] == '#' {
			i++
		}
		b.WriteString(s[run:i])
		if i == len(s) || s[i] != '[' {
			b.WriteString(s[run:i])
		}
	}
	return b.String()
}
