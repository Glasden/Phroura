package proto

import (
	"encoding/json"
	"fmt"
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
	Agent   string `json:"agent"`
	Kind    string `json:"kind"`
	Path    string `json:"path"`
	Status  string `json:"status"`
	Action  string `json:"action"`
	Changed bool   `json:"changed"`
	Message string `json:"message"`
}

const (
	SetupApply     = "apply"
	SetupCheck     = "check"
	SetupDryRun    = "dry-run"
	SetupHooks     = "hooks"
	SetupDocs      = "docs"
	SetupDirectory = "directory"
	SetupOK        = "ok"
	SetupMissing   = "missing"
	SetupOutdated  = "outdated"
	SetupConflict  = "conflict"
	SetupSkipped   = "skipped"
	SetupError     = "error"
	SetupNone      = "none"
	SetupCreate    = "create"
	SetupUpdate    = "update"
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
	return json.Unmarshal(b, (*plain)(t))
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
