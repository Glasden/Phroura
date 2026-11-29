package proto

import (
	"encoding/json"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Limits of chat.files (§6.40, ADR-0131).
const (
	MaxChatFilesQueryBytes = 256
	DefaultChatFilesLimit  = 20
	MaxChatFilesLimit      = 50
	MaxChatFilePathBytes   = 4096
	// MaxChatFilesListed and ChatFilesListMs bound one listing of a root;
	// ChatFilesCacheMs is how long serve keeps it; ChatFilesDebounceMs is how
	// long the client waits after the query changed.
	MaxChatFilesListed  = 200_000
	MaxChatFilesDepth   = 16
	ChatFilesListMs     = 3000
	ChatFilesCacheMs    = 5000
	ChatFilesDebounceMs = 100
)

// AgentSpec.ChatFileInsert (§6.40): Claude reads an @path; Codex and agy take
// the path alone, as their own popups insert it.
const (
	ChatFileInsertMention = "mention"
	ChatFileInsertPath    = "path"
)

// ChatFileText is how the composer writes a picked candidate's path: @path for
// a mention, quoted when it holds whitespace or a quote (§6.13's @"…"); the path
// alone otherwise, in a code span when whitespace or a backtick would blur where
// it ends (ADR-0131 §4).
func (s AgentSpec) ChatFileText(p string) string {
	if s.ChatFileInsert != ChatFileInsertMention {
		if strings.ContainsFunc(p, func(r rune) bool { return unicode.IsSpace(r) || r == '`' }) {
			return CodeSpan(p)
		}
		return p
	}
	if strings.ContainsFunc(p, func(r rune) bool { return unicode.IsSpace(r) || r == '"' }) {
		return "@\"" + p + "\""
	}
	return "@" + p
}

// CodeSpan is s as a Markdown code span: fenced by a run of backticks longer than
// any in s, with a space inside each end when s begins or ends with one.
func CodeSpan(s string) string {
	longest, run := 0, 0
	for _, r := range s {
		if r == '`' {
			run++
			longest = max(longest, run)
		} else {
			run = 0
		}
	}
	fence := strings.Repeat("`", longest+1)
	if strings.HasPrefix(s, "`") || strings.HasSuffix(s, "`") {
		s = " " + s + " "
	}
	return fence + s + fence
}

// ChatFilesParams asks for @ candidates under the pane's agent's working
// directory (§6.40). Query has no @.
type ChatFilesParams struct {
	Session string `json:"session"`
	Agent   string `json:"agent"`
	Query   string `json:"query"`
	Limit   int    `json:"limit,omitempty"`
}

func (p *ChatFilesParams) Validate() *Error {
	if err := (&ChatPromptParams{Session: p.Session, Agent: p.Agent}).Validate(); err != nil {
		return err
	}
	if len(p.Query) > MaxChatFilesQueryBytes || !utf8.ValidString(p.Query) || strings.ContainsFunc(p.Query, unicode.IsControl) ||
		p.Limit < 0 || p.Limit > MaxChatFilesLimit {
		return Errorf(CodeInvalidParams, "invalid chat files parameters")
	}
	return nil
}

// EffectiveLimit is Limit, DefaultChatFilesLimit when absent.
func (p ChatFilesParams) EffectiveLimit() int {
	if p.Limit == 0 {
		return DefaultChatFilesLimit
	}
	return p.Limit
}

// ChatFile is one candidate: a path relative to the root, / separated, a
// directory's ending in /; Match are the rune positions the query matched.
type ChatFile struct {
	Path  string `json:"path"`
	Dir   bool   `json:"dir,omitempty"`
	Match []int  `json:"match,omitempty"`
}

// ValidChatFilePath reports whether p can be a candidate's path (§6.40).
func ValidChatFilePath(p string, dir bool) bool {
	if p == "" || len(p) > MaxChatFilePathBytes || !utf8.ValidString(p) || strings.ContainsFunc(p, unicode.IsControl) ||
		strings.HasSuffix(p, "/") != dir || strings.HasPrefix(p, "/") {
		return false
	}
	name := strings.TrimSuffix(p, "/")
	return name != "" && name != "." && name != ".." && path.Clean(name) == name && !strings.HasPrefix(name, "../")
}

func (f ChatFile) Valid() bool {
	if !ValidChatFilePath(f.Path, f.Dir) {
		return false
	}
	runes := utf8.RuneCountInString(f.Path)
	for i, m := range f.Match {
		if m < 0 || m >= runes || i > 0 && m <= f.Match[i-1] {
			return false
		}
	}
	return true
}

// ChatFilesResult is chat.files' result (§6.40), or only Reason
// (ChatReadyNoAgent) when the pane's process tree has no such agent.
type ChatFilesResult struct {
	Root     string     `json:"root,omitempty"`
	Files    []ChatFile `json:"files"`
	Complete bool       `json:"complete"`
	Reason   string     `json:"reason,omitempty"`
}

func (r ChatFilesResult) MarshalJSON() ([]byte, error) {
	if r.Reason != "" {
		return json.Marshal(struct {
			Reason string `json:"reason"`
		}{r.Reason})
	}
	files := r.Files
	if files == nil {
		files = []ChatFile{}
	}
	return json.Marshal(struct {
		Root     string     `json:"root"`
		Files    []ChatFile `json:"files"`
		Complete bool       `json:"complete"`
	}{r.Root, files, r.Complete})
}

// Validate checks a result as serve sends it.
func (r *ChatFilesResult) Validate() *Error {
	if r.Reason != "" {
		if r.Reason != ChatReadyNoAgent || r.Root != "" || r.Files != nil || r.Complete {
			return Errorf(CodeInvalidParams, "invalid chat files reason")
		}
		return nil
	}
	if !path.IsAbs(r.Root) || path.Clean(r.Root) != r.Root || !validChatText(r.Root, MaxChatFilePathBytes) || len(r.Files) > MaxChatFilesLimit {
		return Errorf(CodeInvalidParams, "invalid chat files result")
	}
	seen := map[string]bool{}
	for _, f := range r.Files {
		if !f.Valid() || seen[f.Path] {
			return Errorf(CodeInvalidParams, "invalid chat file")
		}
		seen[f.Path] = true
	}
	return nil
}
