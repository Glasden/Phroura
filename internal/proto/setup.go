package proto

import (
	"encoding/json"
	"fmt"
	"strings"
)

// SetupReport is the complete stdout of setup --json (protocol §7.6),
// including when the process exits with status 1.
type SetupReport struct {
	Mode    string        `json:"mode"`
	Targets []SetupTarget `json:"targets"`
}

// SetupTarget describes one file or a skipped/inaccessible directory.
// Message is diagnostic text, never configuration content.
type SetupTarget struct {
	Agent   string   `json:"agent"`
	Kind    string   `json:"kind"`
	Path    string   `json:"path"`
	Status  string   `json:"status"`
	Action  string   `json:"action"`
	Changed bool     `json:"changed"`
	Message string   `json:"message"`
	Options []string `json:"options,omitzero"`
}

const (
	SetupApply     = "apply"
	SetupCheck     = "check"
	SetupDryRun    = "dry-run"
	SetupTmux      = "tmux"
	SetupHooks     = "hooks"
	SetupNotify    = "notify" // Codex's notify line in config.toml
	SetupDocs      = "docs"
	SetupDirectory = "directory"
	SetupOK        = "ok"
	SetupMissing   = "missing"
	SetupOutdated  = "outdated"
	SetupUntrusted = "untrusted" // up to date, awaiting the user's approval in the agent
	SetupConflict  = "conflict"
	SetupSkipped   = "skipped"
	SetupError     = "error"
	SetupNone      = "none"
	SetupCreate    = "create"
	SetupUpdate    = "update"
)

// The changes of a file target (protocol §7.6 "变更", ADR-0010): ops and
// keep's reasons.
const (
	SetupOpInsert  = "insert"
	SetupOpCreate  = "create"
	SetupOpReplace = "replace"
	SetupOpDelete  = "delete"
	SetupOpRemove  = "remove"
	SetupOpMkdir   = "mkdir"
	SetupOpRmdir   = "rmdir"
	SetupOpRun     = "run"
	SetupOpKeep    = "keep"

	SetupKeepPosition = "position" // Codex: other groups follow; deleting would shift their approval keys
	SetupKeepShared   = "shared"   // Codex: the handler shares its group with others
	SetupKeepModified = "modified" // Codex: the notify statement carries comments
	SetupKeepSymlink  = "symlink"  // the file to delete is a symbolic link
)

// UnmarshalJSON requires every field of protocol §7.6, not null: a field
// left out would read as its zero value, as a target already done.
// Unknown fields are allowed.
func (r *SetupReport) UnmarshalJSON(b []byte) error {
	if err := requireFields(b, "mode", "targets"); err != nil {
		return err
	}
	type plain SetupReport
	return json.Unmarshal(b, (*plain)(r))
}

// UnmarshalJSON requires every field of a target, as SetupReport does.
func (t *SetupTarget) UnmarshalJSON(b []byte) error {
	if err := requireFields(b, "agent", "kind", "path", "status", "action", "changed", "message"); err != nil {
		return err
	}
	type plain SetupTarget
	var decoded plain
	if err := json.Unmarshal(b, &decoded); err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(b, &fields); err != nil {
		return err
	}
	for name, raw := range fields {
		if strings.EqualFold(name, "options") && (decoded.Kind != SetupTmux || !strings.HasPrefix(strings.TrimSpace(string(raw)), "[")) {
			return fmt.Errorf("setup report: invalid options field")
		}
	}
	*t = SetupTarget(decoded)
	return nil
}

// requireFields reports whether the JSON object b has each of names, with
// a value other than null.
func requireFields(b []byte, names ...string) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(b, &fields); err != nil {
		return err
	}
	if fields == nil {
		return fmt.Errorf("setup report: not an object")
	}
	for _, n := range names {
		if v, ok := fields[n]; !ok || string(v) == "null" {
			return fmt.Errorf("setup report: %s missing", n)
		}
	}
	return nil
}

// TmuxOption is one recommended setting, shared by setup and its UI preview.
type TmuxOption struct{ Name, Flags, Value string }

var TmuxRecommended = []TmuxOption{
	{"extended-keys", "-s", "on"},
	{"terminal-features", "-as", "xterm*:extkeys"},
	{"allow-passthrough", "-g", "on"},
	{"set-clipboard", "-g", "on"},
	{"focus-events", "-g", "on"},
}

func TmuxRecommendedConfig() string {
	lines := make([]string, 0, len(TmuxRecommended))
	for _, o := range TmuxRecommended {
		value := o.Value
		if o.Name == "terminal-features" {
			value = "'" + value + "'"
		}
		lines = append(lines, "set "+o.Flags+" "+o.Name+" "+value)
	}
	return strings.Join(lines, "\n")
}

func ValidTmuxOptions(options []string) bool {
	seen := map[string]bool{}
	for _, name := range options {
		known := false
		for _, o := range TmuxRecommended {
			known = known || o.Name == name
		}
		if !known || seen[name] {
			return false
		}
		seen[name] = true
	}
	return true
}
