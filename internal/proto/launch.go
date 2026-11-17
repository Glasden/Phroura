package proto

import "slices"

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

type LaunchSetParams struct {
	Agents []LaunchConfig `json:"agents"`
	Order  []string       `json:"order,omitempty"`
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
	return nil
}

type LaunchSetResult struct {
	Changed bool `json:"changed"`
}

type LaunchGetParams struct{}

func (*LaunchGetParams) Validate() *Error { return nil }

// LaunchAgent is an effective setting; Source is "terminal" or "default".
type LaunchAgent struct {
	LaunchConfig
	Source string `json:"source"`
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
	Cols   int    `json:"cols,omitempty"`
	Rows   int    `json:"rows,omitempty"`
}

func (p *LaunchStartParams) Validate() *Error {
	if _, ok := DefaultLaunch(p.Agent); !ok || p.Resume != "" && !ValidAgentSessionID(p.Resume) {
		return Errorf(CodeInvalidParams, "invalid launch agent or resume ID")
	}
	tmux := TmuxNewSessionParams{Name: "ph-launch-1", CWD: p.CWD, Cols: p.Cols, Rows: p.Rows}
	return tmux.Validate()
}

type LaunchStartResult struct {
	Name string `json:"name"`
}
