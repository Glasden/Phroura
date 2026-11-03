package proto

import (
	"encoding/json"
	"path"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	DefaultPortsIntervalMs = 1500
	MaxResolveTextLen      = 4096
	DefaultFSDebounceMs    = 300
	DefaultSecretTTL       = 86400
	MaxSecretTTL           = 30 * 86400
	MaxSecretValueLen      = 64 << 10
)

type PortsSubscribeParams struct {
	IntervalMs int `json:"intervalMs,omitempty"`
}

func (p *PortsSubscribeParams) Validate() *Error {
	if p.IntervalMs != 0 && (p.IntervalMs < 500 || p.IntervalMs > 10000) {
		return Errorf(CodeInvalidParams, "intervalMs must be 500-10000")
	}
	return nil
}
func (p *PortsSubscribeParams) Interval() int {
	if p.IntervalMs == 0 {
		return DefaultPortsIntervalMs
	}
	return p.IntervalMs
}

type Port struct {
	Port     int     `json:"port"`
	Host     string  `json:"host"`
	Family   string  `json:"family"`
	PID      *int    `json:"pid"`
	Process  *string `json:"process"`
	Cmdline  *string `json:"cmdline"`
	CWD      *string `json:"cwd"`
	TmuxPane *string `json:"tmuxPane"`
	Since    string  `json:"since"`
}
type PortAddress struct {
	Port int    `json:"port"`
	Host string `json:"host"`
}
type PortsSnapshot struct {
	Ports []Port `json:"ports"`
}
type PortsChangedParams struct {
	Added   []Port        `json:"added"`
	Removed []PortAddress `json:"removed"`
}

var paneID = regexp.MustCompile(`^%[0-9]+$`)

type PathResolveParams struct {
	Text string  `json:"text"`
	Pane *string `json:"pane"`
	CWD  *string `json:"cwd"`
}

func (p *PathResolveParams) Validate() *Error {
	if p.Text == "" || utf8.RuneCountInString(p.Text) > MaxResolveTextLen || hasControl(p.Text) {
		return Errorf(CodeInvalidParams, "invalid text")
	}
	if p.Pane == nil && p.CWD == nil {
		return Errorf(CodeInvalidParams, "pane or cwd is required")
	}
	if p.Pane != nil && !paneID.MatchString(*p.Pane) {
		return Errorf(CodeInvalidParams, "invalid pane")
	}
	if p.CWD != nil && !validAbsolutePath(*p.CWD) {
		return Errorf(CodeInvalidParams, "cwd must be an absolute path")
	}
	return nil
}

type PathResolveResult struct {
	Path   *string `json:"path"`
	Line   int     `json:"line,omitempty"`
	Column int     `json:"column,omitempty"`
	Kind   string  `json:"kind,omitempty"`
}

// ValidGitRevision reports whether base may go to git as a revision
// (§6.8): a colon can select a tree path and a leading dash can become an
// option. Keep Unicode ref names valid; git itself verifies that the
// revision is a commit.
func ValidGitRevision(base string) bool {
	if strings.HasPrefix(base, "-") || utf8.RuneCountInString(base) > 256 || hasControl(base) || strings.ContainsAny(base, ":*?[\\") {
		return false
	}
	for _, r := range base {
		if unicode.IsSpace(r) {
			return false
		}
	}
	return true
}

type GitChangesParams struct {
	Repo string `json:"repo"`
	Base string `json:"base,omitempty"`
}

func (p *GitChangesParams) Validate() *Error {
	if !validAbsolutePath(p.Repo) || p.Base != "" && !ValidGitRevision(p.Base) {
		return Errorf(CodeInvalidParams, "invalid repo or base")
	}
	return nil
}
func (p *GitChangesParams) Revision() string {
	if p.Base == "" {
		return "HEAD"
	}
	return p.Base
}

type GitChange struct {
	Path      string  `json:"path"`
	Status    string  `json:"status"`
	OldPath   *string `json:"oldPath"`
	Staged    bool    `json:"staged"`
	Additions int     `json:"additions"`
	Deletions int     `json:"deletions"`
}
type GitChangesResult struct {
	Root      string      `json:"root"`
	Branch    string      `json:"branch"`
	Head      *string     `json:"head"`
	Files     []GitChange `json:"files"`
	Truncated bool        `json:"truncated,omitempty"`
}
type GitFileVersionsParams struct {
	Repo   string `json:"repo"`
	Path   string `json:"path"`
	Base   string `json:"base,omitempty"`
	Staged bool   `json:"staged"`
}

func (p *GitFileVersionsParams) Validate() *Error {
	b := GitChangesParams{Repo: p.Repo, Base: p.Base}
	if e := b.Validate(); e != nil {
		return e
	}
	clean := path.Clean(p.Path)
	for _, segment := range strings.Split(p.Path, "/") {
		if segment == ".." {
			return Errorf(CodeInvalidParams, "path must not contain parent segments")
		}
	}
	if p.Path == "" || path.IsAbs(p.Path) || clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || strings.ContainsRune(p.Path, 0) || !utf8.ValidString(p.Path) {
		return Errorf(CodeInvalidParams, "path must be repository relative")
	}
	return nil
}

type GitFileVersionsResult struct {
	Old       *string `json:"old"`
	New       *string `json:"new"`
	Binary    bool    `json:"binary"`
	Truncated bool    `json:"truncated"`
}

type FSWatchParams struct {
	Path             string   `json:"path"`
	DebounceMs       int      `json:"debounceMs,omitempty"`
	Ignore           []string `json:"ignore,omitempty"`
	Recursive        *bool    `json:"recursive,omitempty"`
	debounceProvided bool
}

// An explicit empty ignore list disables the defaults; nil leaves them intact.
func (p FSWatchParams) MarshalJSON() ([]byte, error) {
	type wire struct {
		Path       string    `json:"path"`
		DebounceMs int       `json:"debounceMs,omitempty"`
		Ignore     *[]string `json:"ignore,omitempty"`
		Recursive  *bool     `json:"recursive,omitempty"`
	}
	var ignore *[]string
	if p.Ignore != nil {
		ignore = &p.Ignore
	}
	return json.Marshal(wire{Path: p.Path, DebounceMs: p.DebounceMs, Ignore: ignore, Recursive: p.Recursive})
}
func (p *FSWatchParams) UnmarshalJSON(b []byte) error {
	type plain FSWatchParams
	var decoded plain
	if err := json.Unmarshal(b, &decoded); err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(b, &fields); err != nil {
		return err
	}
	*p = FSWatchParams(decoded)
	_, p.debounceProvided = fields["debounceMs"]
	return nil
}

func (p *FSWatchParams) Validate() *Error {
	if !validAbsolutePath(p.Path) || p.debounceProvided && p.DebounceMs == 0 || p.DebounceMs != 0 && (p.DebounceMs < 10 || p.DebounceMs > 10000) || len(p.Ignore) > 256 {
		return Errorf(CodeInvalidParams, "invalid path or debounceMs")
	}
	for _, name := range p.Ignore {
		if name == "" || len(name) > 255 || name == "." || name == ".." || strings.Contains(name, "/") || hasControl(name) {
			return Errorf(CodeInvalidParams, "ignore must contain directory names")
		}
	}
	return nil
}
func (p *FSWatchParams) Debounce() int {
	if p.DebounceMs == 0 {
		return DefaultFSDebounceMs
	}
	return p.DebounceMs
}

// IsRecursive applies the default when recursive is omitted.
func (p *FSWatchParams) IsRecursive() bool {
	return p.Recursive == nil || *p.Recursive
}

type FSWatchResult struct {
	WatchID string `json:"watchId"`
	Mode    string `json:"mode"`
}
type FSUnwatchParams struct {
	WatchID string `json:"watchId"`
}

var watchID = regexp.MustCompile(`^w_[1-9][0-9]*$`)

func (p *FSUnwatchParams) Validate() *Error {
	if !watchID.MatchString(p.WatchID) {
		return Errorf(CodeInvalidParams, "invalid watchId")
	}
	return nil
}

type FSChangedParams struct {
	WatchID  string   `json:"watchId"`
	Paths    []string `json:"paths"`
	Overflow bool     `json:"overflow"`
	Ended    bool     `json:"ended,omitempty"`
}

type SecretStoreParams struct {
	Scope       string `json:"scope"`
	Name        string `json:"name"`
	Value       string `json:"value"`
	Why         string `json:"why"`
	TTL         int    `json:"ttl,omitempty"`
	ttlProvided bool
}

// Presence matters: zero is not a valid explicit TTL.
func (p *SecretStoreParams) UnmarshalJSON(b []byte) error {
	type plain SecretStoreParams
	var decoded plain
	if err := json.Unmarshal(b, &decoded); err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(b, &fields); err != nil {
		return err
	}
	*p = SecretStoreParams(decoded)
	_, p.ttlProvided = fields["ttl"]
	return nil
}

func (p *SecretStoreParams) Validate() *Error {
	if !ValidSessionName(p.Scope) || !envKey.MatchString(p.Name) || len(p.Name) > 256 || utf8.RuneCountInString(p.Value) > MaxSecretValueLen || !utf8.ValidString(p.Value) || strings.ContainsRune(p.Value, 0) || utf8.RuneCountInString(p.Why) > 4096 || hasControl(p.Why) || p.TTL < 0 || p.ttlProvided && p.TTL == 0 || p.TTL > MaxSecretTTL {
		return Errorf(CodeInvalidParams, "invalid secret parameters")
	}
	return nil
}
func (p *SecretStoreParams) Lifetime() int {
	if p.TTL == 0 {
		return DefaultSecretTTL
	}
	return p.TTL
}

type SecretStoreResult struct {
	Path      string `json:"path"`
	ExpiresAt string `json:"expiresAt"`
}
type SecretDeleteParams struct {
	Scope string `json:"scope"`
	Name  string `json:"name,omitempty"`
}

func (p *SecretDeleteParams) Validate() *Error {
	if !ValidSessionName(p.Scope) || p.Name != "" && (!envKey.MatchString(p.Name) || len(p.Name) > 256) {
		return Errorf(CodeInvalidParams, "invalid scope or name")
	}
	return nil
}

type SecretDeleteResult struct {
	Deleted int `json:"deleted"`
}
type SecretListParams struct{}

func (p *SecretListParams) Validate() *Error { return nil }

type SecretMetadata struct {
	Scope     string `json:"scope"`
	Name      string `json:"name"`
	Why       string `json:"why"`
	CreatedAt string `json:"createdAt"`
	ExpiresAt string `json:"expiresAt"`
}
type SecretListResult struct {
	Secrets []SecretMetadata `json:"secrets"`
}

func validAbsolutePath(s string) bool {
	return path.IsAbs(s) && len(s) <= 16384 && !strings.ContainsRune(s, 0) && utf8.ValidString(s)
}
