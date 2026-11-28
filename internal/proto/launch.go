package proto

import (
	"slices"
	"strings"
	"unicode/utf8"
)

// LaunchConfig is one terminal-published launch setting (§6.26).
type LaunchConfig struct {
	Kind    string   `json:"kind"`
	Command string   `json:"command"`
	Resume  string   `json:"resume,omitempty"`
	Roots   []string `json:"roots,omitempty"`
}

// DefaultLaunch returns kind's default settings (AgentSpec.Launch), with an
// independent Roots slice. Kinds without a launch command (including Gemini)
// return false.
func DefaultLaunch(kind string) (LaunchConfig, bool) {
	spec, ok := LookupAgent(kind)
	if !ok || spec.Launch.Command == "" {
		return LaunchConfig{}, false
	}
	p := spec.Launch
	p.Kind = kind
	p.Roots = slices.Clone(p.Roots)
	return p, true
}

func (p *LaunchConfig) Validate() *Error {
	if _, ok := DefaultLaunch(p.Kind); !ok || p.Command == "" || len(p.Command) > 4095 || !ValidInputLine(p.Command) || p.Resume != "" && !ValidInputLine(p.Resume) || len(p.Roots) > MaxSessionRoots {
		return Errorf(CodeInvalidParams, "invalid launch settings")
	}
	for _, root := range p.Roots {
		if !ValidSessionRoot(root) {
			return Errorf(CodeInvalidParams, "invalid launch roots")
		}
	}
	return nil
}

// RoleCoordinator is the one session role (ADR-0130).
const RoleCoordinator = "coordinator"

// DefaultCoordinatorSystem is what a coordinator session is told when the
// terminal published nothing else (§6.26, ADR-0130). It names the role; the
// rules stay in the user's delegation skill.
const DefaultCoordinatorSystem = "This session is a coordinator. Hand implementation, fixes and their review to sub-agents with `phroura delegate` (assign a reviewer with `--review`), following your delegation skill. Do not edit code, read diffs or run the verification yourself; track progress, act on the reviewers' verdicts as the skill says, and report to the user. Do work yourself only when the user asks you to."

// LaunchCoordinator is launch.set's coordinator settings.
type LaunchCoordinator struct {
	System string `json:"system"`
}

// ValidCoordinatorSystem is the shape of a coordinator's text: something other than
// whitespace, as it reaches the agent through command substitution, which drops
// its trailing newlines. Whether it holds a channel A token is serve's check.
func ValidCoordinatorSystem(s string) bool {
	return strings.TrimSpace(s) != "" && len(s) <= MaxSpawnSystemBytes && utf8.ValidString(s) && !strings.ContainsRune(s, 0)
}

// LaunchRoles are the roles kind's sessions can be started in (launch.get).
func LaunchRoles(kind string) []string {
	if CanCoordinate(kind) {
		return []string{RoleCoordinator}
	}
	return nil
}

type LaunchSetParams struct {
	Agents      []LaunchConfig     `json:"agents"`
	Order       []string           `json:"order,omitempty"`
	Coordinator *LaunchCoordinator `json:"coordinator,omitempty"`
}

func (p *LaunchSetParams) Validate() *Error {
	seen := make(map[string]bool)
	for _, a := range p.Agents {
		if err := a.Validate(); err != nil {
			return err
		}
		if seen[a.Kind] {
			return Errorf(CodeInvalidParams, "duplicate launch agent")
		}
		seen[a.Kind] = true
	}
	ordered := make(map[string]bool)
	for _, kind := range p.Order {
		if !seen[kind] || ordered[kind] {
			return Errorf(CodeInvalidParams, "invalid launch order")
		}
		ordered[kind] = true
	}
	if p.Coordinator != nil && !ValidCoordinatorSystem(p.Coordinator.System) {
		return Errorf(CodeInvalidParams, "invalid coordinator text")
	}
	return nil
}

type LaunchSetResult struct {
	Changed bool `json:"changed"`
}

type LaunchGetParams struct{}

func (*LaunchGetParams) Validate() *Error { return nil }

// LaunchAgent is an effective setting; Source is "terminal" or "default".
// Roles are LaunchRoles.
type LaunchAgent struct {
	LaunchConfig
	Source string   `json:"source"`
	Roles  []string `json:"roles,omitempty"`
}

type LaunchGetResult struct {
	Agents []LaunchAgent `json:"agents"`
	Order  []string      `json:"order"`
	At     string        `json:"at,omitempty"`
}

type LaunchStartParams struct {
	Agent  string `json:"agent"`
	CWD    string `json:"cwd"`
	Resume string `json:"resume,omitempty"`
	// Role is "" or RoleCoordinator; with Resume, roles.json must hold the
	// conversation, which serve checks (§6.26).
	Role string `json:"role,omitempty"`
	Cols int    `json:"cols,omitempty"`
	Rows int    `json:"rows,omitempty"`
}

func (p *LaunchStartParams) Validate() *Error {
	if _, ok := DefaultLaunch(p.Agent); !ok || p.Resume != "" && !ValidAgentSessionID(p.Resume) {
		return Errorf(CodeInvalidParams, "invalid launch agent or resume ID")
	}
	if p.Role != "" && (p.Role != RoleCoordinator || !CanCoordinate(p.Agent)) {
		return Errorf(CodeInvalidParams, "invalid launch role")
	}
	tmux := TmuxNewSessionParams{Name: "ph-launch-1", CWD: p.CWD, Cols: p.Cols, Rows: p.Rows}
	return tmux.Validate()
}

type LaunchStartResult struct {
	Name string `json:"name"`
}
