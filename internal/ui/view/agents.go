package view

import (
	"slices"
	"strings"

	"phroura/internal/proto"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
)

// AgentInfo is the terminal's presentation and command defaults for one kind.
type AgentInfo struct {
	Statusline *StatuslineMessages
	Spawn      *SpawnTemplate
	Kind       string
	Name       string // brand name, not translated
	Icon       icons.Name
	Command    string
	ResumeArgs string // appended to the launch command, with {id}
	Roots      string // default conversation folders, one per line
	Listed     bool   // a Settings group by default
	Quick      bool   // a project-row button by default
}

// StatuslineMessages holds each agent's optional status line copy.
type StatuslineMessages struct{ Title, About func(locales.Messages) string }

// SpawnTemplate is how a kind's structured presets become a command line
// (ADR-0018). Everything specific to a harness is data here, so that
// compilePreset has no branch on a kind. spikes/08-preset-flags measured it.
type SpawnTemplate struct {
	ExecProgram string // exec program when Base is empty
	ExecArgs    string // right after the program, before flags
	ExecResume  string // after flags, with {id}
	ExecTail    string // redirections at the end of the line
	ExecNoSplit bool   // exec leaves its pane empty
	Settings    string // flag taking one JSON of settings
	Model       string
	Models      []proto.AgentModelOption // offered where the server lists none (ADR-0073)
	// ModelsFrom says where the server's list of its models comes from, under
	// the editor's dropdown (§6.27).
	ModelsFrom             func(locales.Messages) string
	Effort                 string
	Efforts                []string
	Permission             string
	Permissions            []string // never removes the sandbox or approvals
	TierFast, TierStandard SpawnPiece
	HideFooter             SpawnPiece
	HideFooterBlank        bool     // HideFooter empties the line and leaves a blank row
	System                 string   // whole flag reading $PHROURA_SYSTEM_FILE
	SystemTOML             bool     // the file holds a TOML string, not bare text
	SystemKeepsFirst       bool     // resuming keeps the first run's system prompt
	FastModels             []string // fast only applies to models containing one of these
	UpgradeModels          []string // prefixes that open a dialog before the first TUI prompt
	HookBreakers           []string // tokens that leave a TUI child without hook signals
	Dangerous              []string // tokens that remove the sandbox or approvals
	RequiredBase           string   // token a TUI Base should keep

	// TierUltrafast is the tier above Fast (ADR-0102). TierFastName and
	// TierUltrafastName are how the server's catalog names Fast and Ultrafast
	// among a model's tiers (§6.27): a model whose entry lists tiers is not
	// offered the ones it lacks.
	TierUltrafast                   SpawnPiece
	TierFastName, TierUltrafastName string

	// DisableAsk is the flag that turns off the harness's question dialog in
	// a delegation: nobody who can answer it watches, and the child asks by
	// ending its turn instead (ADR-0027). Empty where the harness has no way;
	// the prompt's tail still says so.
	DisableAsk string
}

// SpawnPiece is one setting: a flag, or a key of the Settings JSON.
type SpawnPiece struct{ Flag, Setting string }

var agentInfos = withLaunchDefaults([]AgentInfo{
	// ~/.claude-profiles/*: an account switcher's slots (ADR-0006). A folder
	// hooks would tell of only once an agent there reports its state, and
	// each slot's projects would be missing from the left column till then.
	{Spawn: &SpawnTemplate{
		ExecProgram: "claude", ExecArgs: "-p --output-format json", ExecResume: "--resume {id}",
		ExecTail: `< "$PHROURA_PROMPT_FILE" > "$PHROURA_RESULT_FILE"`, ExecNoSplit: true,
		Settings: "--settings", Model: "--model %s",
		Models: proto.ClaudeModelAliases(), ModelsFrom: locales.Messages.SettingsSubModelsClaude,
		Effort: "--effort %s", Efforts: []string{"low", "medium", "high", "xhigh", "max"},
		Permission: "--permission-mode %s", Permissions: []string{"manual", "acceptEdits", "auto", "dontAsk", "plan"},
		TierFast: SpawnPiece{Setting: `"fastMode":true`}, TierStandard: SpawnPiece{Setting: `"fastMode":false`},
		HideFooter: SpawnPiece{Setting: `"statusLine":{"type":"command","command":"true"}`}, HideFooterBlank: true,
		DisableAsk: "--disallowedTools AskUserQuestion",
		System:     `--append-system-prompt "$(cat "$PHROURA_SYSTEM_FILE")"`, SystemKeepsFirst: true,
		FastModels:   []string{"opus"},
		HookBreakers: []string{"--bare", "--safe-mode", "--setting-sources", "CLAUDE_CONFIG_DIR", "CLAUDE_CODE_SIMPLE", "disableAllHooks"},
		Dangerous:    []string{"--dangerously-skip-permissions", "bypassPermissions"},
	}, Statusline: &StatuslineMessages{Title: locales.Messages.SettingsStatuslineTitle, About: locales.Messages.SettingsStatuslineAbout}, Kind: proto.AgentClaude, Name: "Claude Code", Icon: icons.Claude,
		ResumeArgs: "--resume {id}", Listed: true, Quick: true},
	// --no-daemon: Codex's shared daemon gives hooks and the agent's commands
	// the first TUI's pane (spikes/04-codex-hooks), so Phroura starts it alone.
	{Spawn: &SpawnTemplate{
		ExecProgram: "codex", ExecArgs: "exec --skip-git-repo-check", ExecResume: "resume {id}",
		ExecTail: `-o "$PHROURA_RESULT_FILE" - < "$PHROURA_PROMPT_FILE"`,
		Model:    "-m %s", Models: modelIDs("gpt-6.1-sol", "gpt-6-astra", "gpt-6.1-terra", "gpt-6-sol"),
		ModelsFrom: locales.Messages.SettingsSubModelsCodex,
		Effort:     `-c 'model_reasoning_effort="%s"'`, Efforts: []string{"low", "medium", "high", "xhigh", "max"},
		Permission: "--sandbox %s", Permissions: []string{"read-only", "workspace-write"},
		TierFast: SpawnPiece{Flag: `-c 'service_tier="priority"'`}, TierStandard: SpawnPiece{Flag: `-c 'service_tier="default"'`},
		TierUltrafast: SpawnPiece{Flag: `-c 'service_tier="ultrafast"'`}, TierFastName: "priority", TierUltrafastName: "ultrafast",
		HideFooter: SpawnPiece{Flag: `-c 'tui.status_line=[]'`},
		System:     `-c developer_instructions="$(cat "$PHROURA_SYSTEM_FILE")"`, SystemTOML: true,
		UpgradeModels: []string{"gpt-5.5", "gpt-5.6-"},
		HookBreakers:  []string{"--disable", "notify=", "--ignore-user-config", "--ignore-rules", "--ephemeral", "CODEX_HOME"},
		Dangerous:     []string{"--yolo", "--dangerously-bypass-approvals-and-sandbox", "danger-full-access"}, RequiredBase: "--no-daemon",
	}, Kind: proto.AgentCodex, Name: "Codex", Icon: icons.OpenAI,
		ResumeArgs: "resume {id}", Listed: true, Quick: true},
	{Kind: proto.AgentGemini, Name: "Gemini CLI", Icon: icons.Bot},
	{Kind: proto.AgentPi, Name: "pi", Icon: icons.PiAgent, ResumeArgs: "--session {id}", Listed: true},
	// Gemini CLI above is another product that shares ~/.gemini (ADR-0061).
	// ADR-0065: -p reads no stdin, so the prompt is an argument; its model ids
	// carry an effort (gemini-4-hydrogen-medium) that conflicts with --effort,
	// so the suggestions are families. No system flag: serve puts the system
	// in the first message (proto's SpawnSystemInPrompt), which a resumed
	// conversation keeps. Its footer is one row that a blank command still
	// takes, so hiding it saves nothing; the question tool cannot be turned off.
	{Spawn: &SpawnTemplate{
		ExecProgram: "agy", ExecArgs: "--output-format json", ExecResume: "--conversation {id}",
		ExecTail: `-p "$(cat "$PHROURA_PROMPT_FILE")" > "$PHROURA_RESULT_FILE"`, ExecNoSplit: true,
		Settings: "--settings", Model: "--model %s",
		Models:     modelIDs("gemini-4-hydrogen", "gemini-4-argon", "gemini-3.8-flash", "claude-opus-5-5", "claude-sonnet-5-5"),
		ModelsFrom: locales.Messages.SettingsSubModelsAgy,
		Effort:     "--effort %s", Efforts: []string{"low", "medium", "high", "xhigh", "max"},
		Permission: "--mode %s", Permissions: []string{"accept-edits", "auto", "plan"},
		SystemKeepsFirst: true,
		Dangerous:        []string{"--dangerously-skip-permissions"},
	}, Statusline: &StatuslineMessages{Title: locales.Messages.SettingsAgyStatuslineTitle, About: locales.Messages.SettingsAgyStatuslineAbout}, Kind: proto.AgentAgy, Name: "Antigravity", Icon: icons.Antigravity, ResumeArgs: "--conversation {id}", Listed: true},
	{Kind: proto.AgentOpenCode, Name: "OpenCode", Icon: icons.OpenCode, Command: "opencode", Listed: true},
})

// modelIDs are suggestions by their IDs alone.
func modelIDs(ids ...string) []proto.AgentModelOption {
	out := make([]proto.AgentModelOption, len(ids))
	for i, id := range ids {
		out[i] = proto.AgentModelOption{ID: id}
	}
	return out
}

func withLaunchDefaults(infos []AgentInfo) []AgentInfo {
	for i := range infos {
		if launch, ok := proto.DefaultLaunch(infos[i].Kind); ok {
			infos[i].Command = launch.Command
			infos[i].Roots = strings.Join(launch.Roots, "\n")
		}
	}
	return infos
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
