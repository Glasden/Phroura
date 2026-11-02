package view

import (
	"phroura/internal/proto"
	"phroura/internal/ui/icons"
)

// AgentInfo is the terminal's presentation and command defaults for one kind.
type AgentInfo struct {
	Kind       string
	Name       string // brand name, not translated
	Icon       icons.Name
	Command    string
	ResumeArgs string // appended to the launch command, with {id}
	Roots      string // default conversation folders, one per line
	Listed     bool   // a Settings group by default
	Shown      bool   // a project-row button by default
}

var agentInfos = []AgentInfo{
	{Kind: proto.AgentClaude, Name: "Claude Code", Icon: icons.Claude, Command: "claude", ResumeArgs: "--resume {id}", Roots: "~/.claude", Listed: true, Shown: true},
	// --no-daemon: Codex's shared daemon gives hooks and the agent's commands
	// the first TUI's pane (spikes/04-codex-hooks), so Phroura starts it alone.
	{Kind: proto.AgentCodex, Name: "Codex", Icon: icons.OpenAI, Command: "codex --no-daemon", ResumeArgs: "resume {id}", Roots: "~/.codex", Listed: true, Shown: true},
	{Kind: proto.AgentGemini, Name: "Gemini CLI", Icon: icons.Bot},
	{Kind: proto.AgentPi, Name: "pi", Icon: icons.Pi, Command: "pi", ResumeArgs: "--session {id}", Roots: "~/.pi/agent", Listed: true},
}

// The agents' kinds (protocol §5.2).
const (
	AgentClaude = proto.AgentClaude
	AgentCodex  = proto.AgentCodex
)

// AgentInfoOf returns a kind's defaults, or the generic Agent presentation.
func AgentInfoOf(kind string) AgentInfo {
	for _, info := range agentInfos {
		if info.Kind == kind {
			return info
		}
	}
	return AgentInfo{Kind: kind, Name: "Agent", Icon: icons.Bot}
}

// DefaultAgents are the agents and their settings before the user changes them (§11.2).
func DefaultAgents() []Agent {
	var agents []Agent
	for _, info := range agentInfos {
		if info.Listed {
			agents = append(agents, Agent{Kind: info.Kind, Name: info.Name, Icon: info.Icon,
				Shown: info.Shown, Command: info.Command, Roots: info.Roots})
		}
	}
	return agents
}
