package view

import (
	"slices"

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
	// ExecCommand is the built-in "exec" preset's headless command, and
	// ExecResume the one that continues a conversation, with {id}; "" for a
	// kind without a headless mode (ADR-0016). They read $PHROURA_PROMPT_FILE
	// and write $PHROURA_RESULT_FILE, and never go through the settings' command.
	ExecCommand string
	ExecResume  string
	Roots       string // default conversation folders, one per line
	Listed      bool   // a Settings group by default
	Quick       bool   // a project-row button by default
}

var agentInfos = []AgentInfo{
	// ~/.claude-profiles/*: an account switcher's slots (ADR-0006). A folder
	// hooks would tell of only once an agent there reports its state, and
	// each slot's projects would be missing from the left column till then.
	{Kind: proto.AgentClaude, Name: "Claude Code", Icon: icons.Claude, Command: "claude",
		// JSON tells an interrupted run from a good one (protocol §6.12); a
		// Ctrl+C makes `claude -p` exit 0.
		ExecCommand: `claude -p --output-format json < "$PHROURA_PROMPT_FILE" > "$PHROURA_RESULT_FILE"`,
		ExecResume:  `claude -p --output-format json --resume {id} < "$PHROURA_PROMPT_FILE" > "$PHROURA_RESULT_FILE"`,
		ResumeArgs:  "--resume {id}", Roots: "~/.claude\n~/.claude-profiles/*", Listed: true, Quick: true},
	// --no-daemon: Codex's shared daemon gives hooks and the agent's commands
	// the first TUI's pane (spikes/04-codex-hooks), so Phroura starts it alone.
	{Kind: proto.AgentCodex, Name: "Codex", Icon: icons.OpenAI, Command: "codex --no-daemon",
		// --skip-git-repo-check: without it exec fails outside a repository,
		// trusted or not (spikes/07-spawn).
		ExecCommand: `codex exec --skip-git-repo-check -o "$PHROURA_RESULT_FILE" - < "$PHROURA_PROMPT_FILE"`,
		ExecResume:  `codex exec --skip-git-repo-check resume {id} -o "$PHROURA_RESULT_FILE" - < "$PHROURA_PROMPT_FILE"`,
		ResumeArgs:  "resume {id}", Roots: "~/.codex", Listed: true, Quick: true},
	{Kind: proto.AgentGemini, Name: "Gemini CLI", Icon: icons.Bot},
	{Kind: proto.AgentPi, Name: "pi", Icon: icons.PiAgent, Command: "pi", ResumeArgs: "--session {id}", Roots: "~/.pi/agent", Listed: true},
}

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
				Command: info.Command, Roots: info.Roots})
		}
	}
	return agents
}

// QuickShell is the ordinary login shell shortcut; MaxQuick bounds the area.
const (
	QuickShell = "shell"
	MaxQuick   = 3
)

// DefaultQuick returns a fresh list in registry order.
func DefaultQuick() []string {
	var quick []string
	for _, info := range agentInfos {
		if info.Quick {
			quick = append(quick, info.Kind)
		}
	}
	return quick
}

// NormalizeQuick keeps the first occurrence of each nonempty kind, up to MaxQuick.
// Unknown kinds remain in the model so newer agents survive older terminals.
func NormalizeQuick(quick []string) []string {
	out := make([]string, 0, min(len(quick), MaxQuick))
	for _, kind := range quick {
		if kind != "" && !slices.Contains(out, kind) {
			out = append(out, kind)
		}
		if len(out) == MaxQuick {
			break
		}
	}
	return out
}
