package proto

import (
	"slices"
	"strings"
)

// ChatCommandSpec is how an agent's / commands and skills go (§6.20, §6.39,
// ADR-0131): its built-in table of appendix F and what its TUI does with them.
type ChatCommandSpec struct {
	// Version is the agent's version Builtins were taken from.
	Version  string
	Builtins []ChatBuiltin
	// UnknownPasses: the agent answers an unknown / name in its record, and
	// names its list lacks go as they would idle (Claude).
	UnknownPasses bool
	// BareSpace: a command without arguments gets a trailing space, so that
	// its popup does not open: Codex's leaves the submit chord unanswered;
	// agy's alt+m submits but leaves the popup drawn under the empty
	// composer (S44, level 3).
	BareSpace bool
	// StepOnly: while it runs, a command goes only as a step (Codex).
	StepOnly bool
	// SkillPrefix starts a skill anywhere in the text (Codex's $): a step
	// holding one drops its body (S44).
	SkillPrefix string
	// Stacked: / names that follow a prompt command stack skills, and each
	// has to be known (agy).
	Stacked bool
	// SkillArgKinds: skills whose first argument word sets the class (agy's
	// /swarm board).
	SkillArgKinds map[string]map[string]string
}

// Lookup finds a built-in by its name or one of its aliases.
func (c *ChatCommandSpec) Lookup(name string) (ChatBuiltin, bool) {
	if c == nil {
		return ChatBuiltin{}, false
	}
	for _, b := range c.Builtins {
		if b.Name == name || slices.Contains(b.Aliases, name) {
			return b, true
		}
	}
	return ChatBuiltin{}, false
}

var (
	claudeCommands = &ChatCommandSpec{Version: "2.1.332", Builtins: claudeBuiltins, UnknownPasses: true}
	codexCommands  = &ChatCommandSpec{Version: "0.172.0", Builtins: codexBuiltins, BareSpace: true, StepOnly: true, SkillPrefix: ChatSkillPrefix}
	agyCommands    = &ChatCommandSpec{Version: "1.5.20", Builtins: agyBuiltins, BareSpace: true, Stacked: true,
		SkillArgKinds: map[string]map[string]string{"swarm": {"board": ChatCommandPanel}}}
)

// ChatBuiltin is a built-in command of an agent's table in appendix F.
type ChatBuiltin struct {
	Name    string
	Aliases []string
	// Args is empty where the table gives none (Claude).
	Args    string
	Kind    string
	ArgKind string
	// ArgKinds overrides the class for these arguments exactly as typed:
	// Claude's /plan open, agy's /skills reload.
	ArgKinds map[string]string
	Picker   string
	// Running is empty for Claude: its plugin's immediate says (§6.39).
	Running     string
	Hint        string
	Description string
}

// Command is the builtin as chat.commands lists it (§6.39). Its argKind is
// the widest class it can have with arguments, so that a client sends it and
// chat.send's check decides on the exact arguments.
func (b ChatBuiltin) Command() ChatCommand {
	c := ChatCommand{Name: b.Name, Aliases: b.Aliases, Kind: b.Kind, ArgKind: b.ArgKind, Picker: b.Picker, Args: b.Args,
		Hint: b.Hint, Description: b.Description, Source: ChatSourceBuiltin, Running: b.Running}
	if !chatSendableKind(c.ArgKind) {
		for _, k := range b.ArgKinds {
			if chatSendableKind(k) {
				c.ArgKind = k
			}
		}
	}
	if c.ArgKind == c.Kind {
		c.ArgKind = ""
	}
	return c
}

// chatBuiltinNames builds Claude's rows of one class: "name|alias|alias".
func chatBuiltinNames(kind, argKind string, names ...string) []ChatBuiltin {
	out := make([]ChatBuiltin, 0, len(names))
	for _, n := range names {
		parts := strings.Split(n, "|")
		b := ChatBuiltin{Name: parts[0], Kind: kind, ArgKind: argKind}
		if len(parts) > 1 {
			b.Aliases = parts[1:]
		}
		out = append(out, b)
	}
	return out
}

func chatConcat(parts ...[]ChatBuiltin) []ChatBuiltin {
	var out []ChatBuiltin
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

// Appendix F.1: classes and aliases of Claude's built-ins; the plugin lists them.
var claudeBuiltins = chatConcat(
	chatBuiltinNames(ChatCommandPanel, "",
		"access", "add-dir", "artifacts", "auto-mode-setup", "autofix-pr", "background|bg", "btw", "bug", "cd", "chrome",
		"cloud-plugins", "context", "copy", "daemon", "design-login", "desktop", "diff", "exit|quit", "extra-usage", "feedback",
		"fork", "hooks", "ide", "import", "install-github-app", "keybindings", "limit-reset", "login", "logout", "memory",
		"mobile", "passes", "permissions", "plugin", "powerup", "privacy-settings", "pro-trial-expired", "rate-limit-options",
		"release-notes", "remote-control|rc", "remote-env", "restart", "rewind", "scroll-speed", "session", "setup-bedrock",
		"setup-vertex", "skill-doctor", "skills", "status", "stickers", "tasks", "teleport", "terminal-setup", "theme", "tui",
		"ultraplan", "ultrareview", "upgrade", "usage", "usage-credits", "use-case", "vim", "voice", "web-setup", "workflows"),
	chatBuiltinNames(ChatCommandPanel, ChatCommandRun,
		"advisor", "autocompact", "config|settings", "export", "goal", "help", "mcp", "resume|continue", "sandbox"),
	[]ChatBuiltin{
		{Name: "model", Kind: ChatCommandPanel, ArgKind: ChatCommandRun, Picker: ChatPickerModel},
		{Name: "effort", Kind: ChatCommandPanel, ArgKind: ChatCommandRun, Picker: ChatPickerEffort},
		{Name: "fast", Kind: ChatCommandPanel, ArgKind: ChatCommandRun, Picker: ChatPickerSpeed},
		{Name: "plan", Kind: ChatCommandRun, ArgKind: ChatCommandPrompt, ArgKinds: map[string]string{"open": ChatCommandPanel}},
	},
	chatBuiltinNames(ChatCommandPrompt, "",
		"init", "insights", "security-review", "statusline", "team-onboarding",
		"artifact-capabilities", "artifact-diagramming", "batch", "claude-api", "claude-approvals", "claude-code-docs",
		"claude-in-chrome", "code-review|review", "commit", "dataviz", "debug", "design", "design-sync", "doctor|checkup",
		"explain-usage", "fewer-permission-prompts", "loop|proactive", "motion", "plugin-authoring", "pr", "run",
		"run-skill-generator", "schedule|routines", "send-to-project", "setup-claude|setup-cowork", "ship", "simplify",
		"slides", "update-config", "verify", "workflow-authoring"),
)

// Appendix F.2, in the order of Codex's popup; descriptions are its own.
var codexBuiltins = []ChatBuiltin{
	{Name: "model", Args: ChatArgsOptional, Kind: ChatCommandPanel, ArgKind: ChatCommandRun, Picker: ChatPickerModel, Running: ChatCommandNow, Hint: "[id] [--reasoning=L] [--speed=T]", Description: "choose what model and reasoning effort to use"},
	{Name: "presets", Args: ChatArgsNone, Kind: ChatCommandPanel, Running: ChatCommandNow, Description: "run or save reusable prompts and slash commands"},
	{Name: "daybreak", Args: ChatArgsNone, Kind: ChatCommandPanel, Running: ChatCommandNow, Description: "turn Daybreak on or off"},
	{Name: "ide", Args: ChatArgsOptional, Kind: ChatCommandPanel, Running: ChatCommandNow, Description: "include current selection, open files, and other context from your IDE"},
	{Name: "permissions", Args: ChatArgsOptional, Kind: ChatCommandPanel, ArgKind: ChatCommandRun, Running: ChatCommandNow, Description: "choose what Codex is allowed to do"},
	{Name: "keymap", Args: ChatArgsOptional, Kind: ChatCommandPanel, Running: ChatCommandNo, Description: "remap TUI shortcuts"},
	{Name: "vim", Args: ChatArgsNone, Kind: ChatCommandPanel, Running: ChatCommandNo, Description: "toggle Vim mode for the composer"},
	{Name: "setup-default-sandbox", Args: ChatArgsNone, Kind: ChatCommandPanel, Running: ChatCommandNo, Description: "set up elevated agent sandbox"},
	{Name: "experimental", Args: ChatArgsNone, Kind: ChatCommandPanel, Running: ChatCommandNo, Description: "toggle experimental features"},
	{Name: "approve", Args: ChatArgsNone, Kind: ChatCommandPanel, Running: ChatCommandNow, Description: "approve one retry of a recent auto-review denial"},
	{Name: "memories", Args: ChatArgsNone, Kind: ChatCommandPanel, Running: ChatCommandNo, Description: "configure memory use and generation"},
	{Name: "skills", Args: ChatArgsNone, Kind: ChatCommandPanel, Running: ChatCommandNow, Description: "use skills to improve how Codex performs specific tasks"},
	{Name: "import", Args: ChatArgsNone, Kind: ChatCommandPanel, Running: ChatCommandNo, Description: "import setup, this project, and recent chats from Claude Code"},
	{Name: "hooks", Args: ChatArgsNone, Kind: ChatCommandPanel, Running: ChatCommandNow, Description: "view and manage lifecycle hooks"},
	{Name: "review", Args: ChatArgsOptional, Kind: ChatCommandPanel, ArgKind: ChatCommandPrompt, Running: ChatCommandNo, Hint: "[instructions]", Description: "review my current changes and find issues"},
	{Name: "rename", Args: ChatArgsOptional, Kind: ChatCommandPanel, ArgKind: ChatCommandRun, Running: ChatCommandNow, Description: "rename the current thread"},
	{Name: "new", Args: ChatArgsOptional, Kind: ChatCommandRun, Running: ChatCommandNo, Description: "start a new chat during a conversation"},
	{Name: "archive", Args: ChatArgsNone, Kind: ChatCommandPanel, Running: ChatCommandNow, Description: "archive this session"},
	{Name: "delete", Args: ChatArgsNone, Kind: ChatCommandPanel, Running: ChatCommandNo, Description: "permanently delete this session"},
	{Name: "resume", Args: ChatArgsOptional, Kind: ChatCommandPanel, ArgKind: ChatCommandRun, Running: ChatCommandNo, Description: "resume a saved chat"},
	{Name: "fork", Args: ChatArgsOptional, Kind: ChatCommandRun, Running: ChatCommandNo, Description: "fork the current chat"},
	{Name: "worktree", Args: ChatArgsNone, Kind: ChatCommandPanel, Running: ChatCommandNo, Description: "start or continue a conversation in a new worktree"},
	{Name: "init", Args: ChatArgsNone, Kind: ChatCommandPrompt, Running: ChatCommandNo, Description: "create an AGENTS.md file with instructions for Codex"},
	{Name: "compact", Args: ChatArgsNone, Kind: ChatCommandRun, Running: ChatCommandNo, Description: "summarize conversation to prevent hitting the context limit"},
	{Name: "config", Args: ChatArgsNone, Kind: ChatCommandPanel, Running: ChatCommandNo, Description: "configure Codex preferences"},
	{Name: "recap", Args: ChatArgsNone, Kind: ChatCommandRun, Running: ChatCommandNo, Description: "summarize the current conversation now"},
	{Name: "plan", Args: ChatArgsOptional, Kind: ChatCommandRun, ArgKind: ChatCommandPrompt, Running: ChatCommandNo, Description: "switch to Plan mode"},
	{Name: "voice", Args: ChatArgsOptional, Kind: ChatCommandPanel, Running: ChatCommandNow, Description: "start or stop voice; use /voice settings to choose a voice"},
	{Name: "goal", Args: ChatArgsOptional, Kind: ChatCommandPanel, ArgKind: ChatCommandRun, Running: ChatCommandNow, Description: "set or view the goal for a long-running task"},
	{Name: "agents", Args: ChatArgsNone, Kind: ChatCommandPanel, Running: ChatCommandNow, Description: "open the agent command center"},
	{Name: "side", Args: ChatArgsOptional, Kind: ChatCommandPanel, Running: ChatCommandNow, Description: "start a side conversation"},
	{Name: "btw", Args: ChatArgsOptional, Kind: ChatCommandPanel, Running: ChatCommandNow, Description: "start a side conversation"},
	{Name: "copy", Args: ChatArgsNone, Kind: ChatCommandPanel, Running: ChatCommandNow, Description: "copy the last response or part of it"},
	{Name: "export", Args: ChatArgsOptional, Kind: ChatCommandPanel, ArgKind: ChatCommandRun, Running: ChatCommandNo, Description: "export the conversation as markdown"},
	{Name: "raw", Args: ChatArgsOptional, Kind: ChatCommandPanel, Running: ChatCommandNow, Description: "toggle raw scrollback mode for copy-friendly terminal selection"},
	{Name: "tui", Args: ChatArgsNone, Kind: ChatCommandPanel, Running: ChatCommandNo, Description: "choose the TUI mode for the next launch"},
	{Name: "diff", Args: ChatArgsNone, Kind: ChatCommandView, Running: ChatCommandNow, Description: "show git diff (including untracked files)"},
	{Name: "mention", Args: ChatArgsNone, Kind: ChatCommandPanel, Running: ChatCommandNow, Description: "mention a file"},
	{Name: "status", Args: ChatArgsNone, Kind: ChatCommandView, Running: ChatCommandNow, Description: "show current session configuration and token usage"},
	{Name: "daemon", Args: ChatArgsNone, Kind: ChatCommandPanel, Running: ChatCommandNow, Description: "Manage the local background server"},
	{Name: "rc", Aliases: []string{"remote"}, Args: ChatArgsOptional, Kind: ChatCommandPanel, Running: ChatCommandNow, Description: "manage remote control for the local background server"},
	{Name: "warnings", Args: ChatArgsNone, Kind: ChatCommandPanel, Running: ChatCommandNow, Description: "view retained warnings and diagnostic details"},
	{Name: "cd", Args: ChatArgsOptional, Kind: ChatCommandPanel, ArgKind: ChatCommandRun, Running: ChatCommandNo, Description: "change the current working directory"},
	{Name: "pwd", Aliases: []string{"cwd"}, Args: ChatArgsOptional, Kind: ChatCommandView, Running: ChatCommandNow, Description: "show the current working directory"},
	{Name: "usage", Args: ChatArgsOptional, Kind: ChatCommandPanel, Running: ChatCommandNow, Description: "view account usage or use a usage limit reset"},
	{Name: "debug-config", Args: ChatArgsNone, Kind: ChatCommandView, Running: ChatCommandNow, Description: "show config layers and requirement sources for debugging"},
	{Name: "title", Args: ChatArgsOptional, Kind: ChatCommandPanel, Running: ChatCommandNow, Description: "configure which items appear in the terminal title"},
	{Name: "statusline", Args: ChatArgsOptional, Kind: ChatCommandPanel, Running: ChatCommandNow, Description: "configure which items appear in the status line"},
	{Name: "theme", Args: ChatArgsNone, Kind: ChatCommandPanel, Running: ChatCommandNo, Description: "choose a syntax highlighting theme"},
	{Name: "pets", Aliases: []string{"pet"}, Args: ChatArgsOptional, Kind: ChatCommandPanel, Running: ChatCommandNo, Description: "choose or hide the terminal pet"},
	{Name: "mcp", Args: ChatArgsOptional, Kind: ChatCommandView, ArgKind: ChatCommandPanel, Running: ChatCommandNow, Description: "list MCP tools; /mcp verbose or /mcp login <name> [--environment <id>]"},
	{Name: "apps", Args: ChatArgsNone, Kind: ChatCommandPanel, Running: ChatCommandNow, Description: "manage apps"},
	{Name: "plugins", Args: ChatArgsNone, Kind: ChatCommandPanel, Running: ChatCommandNow, Description: "browse plugins"},
	{Name: "logout", Args: ChatArgsNone, Kind: ChatCommandPanel, Running: ChatCommandNo, Description: "log out of Codex"},
	{Name: "quit", Args: ChatArgsNone, Kind: ChatCommandPanel, Running: ChatCommandNow, Description: "exit Codex"},
	{Name: "exit", Args: ChatArgsNone, Kind: ChatCommandPanel, Running: ChatCommandNow, Description: "exit Codex"},
	{Name: "feedback", Args: ChatArgsNone, Kind: ChatCommandPanel, Running: ChatCommandNow, Description: "send logs to maintainers or save a ZIP"},
	{Name: "ps", Args: ChatArgsNone, Kind: ChatCommandView, Running: ChatCommandNow, Description: "list background terminals"},
	{Name: "stop", Aliases: []string{"clean"}, Args: ChatArgsNone, Kind: ChatCommandRun, Running: ChatCommandNow, Description: "stop all background terminals"},
	{Name: "clear", Args: ChatArgsOptional, Kind: ChatCommandRun, Running: ChatCommandNo, Description: "clear the terminal and start a new chat"},
	{Name: "subagents", Args: ChatArgsNone, Kind: ChatCommandPanel, Running: ChatCommandNow, Description: "switch between this session's subagents"},
}

// agyRow is a row of appendix F.3: agy can't run a command while it runs (§6.20).
func agyRow(name string, aliases []string, args, kind, argKind string) ChatBuiltin {
	return ChatBuiltin{Name: name, Aliases: aliases, Args: args, Kind: kind, ArgKind: argKind, Running: ChatCommandNo}
}

// Appendix F.3: agy's local commands in the order of its /help, then its
// system commands.
var agyBuiltins = chatConcat([]ChatBuiltin{
	agyRow("add-dir", nil, ChatArgsRequired, ChatCommandView, ChatCommandRun),
	agyRow("agents", nil, ChatArgsNone, ChatCommandPanel, ""),
	agyRow("artifact", nil, ChatArgsNone, ChatCommandPanel, ""),
	agyRow("btw", nil, ChatArgsRequired, ChatCommandView, ChatCommandPanel),
	agyRow("changelog", nil, ChatArgsNone, ChatCommandPanel, ""),
	agyRow("clear", []string{"new"}, ChatArgsNone, ChatCommandRun, ""),
	agyRow("codesearch", []string{"cs", "search"}, ChatArgsOptional, ChatCommandPanel, ""),
	agyRow("config", []string{"settings"}, ChatArgsNone, ChatCommandPanel, ""),
	agyRow("context", nil, ChatArgsNone, ChatCommandPanel, ""),
	agyRow("copy", nil, ChatArgsOptional, ChatCommandPanel, ""),
	agyRow("credits", nil, ChatArgsNone, ChatCommandPanel, ""),
	agyRow("diff", nil, ChatArgsNone, ChatCommandPanel, ""),
	{Name: "effort", Args: ChatArgsOptional, Kind: ChatCommandPanel, ArgKind: ChatCommandRun, Picker: ChatPickerEffort, Running: ChatCommandNo},
	agyRow("exit", []string{"quit"}, ChatArgsNone, ChatCommandPanel, ""),
	agyRow("feedback", nil, ChatArgsNone, ChatCommandPanel, ""),
	agyRow("fork", []string{"branch"}, ChatArgsOptional, ChatCommandRun, ""),
	agyRow("help", nil, ChatArgsOptional, ChatCommandPanel, ""),
	agyRow("hooks", nil, ChatArgsNone, ChatCommandPanel, ""),
	agyRow("keybindings", nil, ChatArgsNone, ChatCommandPanel, ""),
	agyRow("logout", nil, ChatArgsNone, ChatCommandPanel, ""),
	agyRow("mcp", nil, ChatArgsNone, ChatCommandPanel, ""),
	{Name: "model", Args: ChatArgsOptional, Kind: ChatCommandPanel, ArgKind: ChatCommandRun, Picker: ChatPickerModel, Running: ChatCommandNo},
	agyRow("open", nil, ChatArgsRequired, ChatCommandPanel, ""),
	agyRow("permissions", nil, ChatArgsNone, ChatCommandPanel, ""),
	agyRow("plugin", nil, ChatArgsOptional, ChatCommandPanel, ""),
	agyRow("projects", nil, ChatArgsNone, ChatCommandPanel, ""),
	agyRow("record", nil, ChatArgsNone, ChatCommandPanel, ""),
	agyRow("remote-control", nil, ChatArgsOptional, ChatCommandPanel, ""),
	agyRow("rename", nil, ChatArgsRequired, ChatCommandView, ChatCommandRun),
	agyRow("resume", []string{"switch", "conversation"}, ChatArgsOptional, ChatCommandPanel, ChatCommandRun),
	agyRow("rewind", []string{"undo"}, ChatArgsNone, ChatCommandPanel, ""),
	{Name: "skills", Args: ChatArgsOptional, Kind: ChatCommandPanel, ArgKind: ChatCommandPanel, ArgKinds: map[string]string{"reload": ChatCommandRun}, Running: ChatCommandNo},
	agyRow("statusline", nil, ChatArgsOptional, ChatCommandPanel, ""),
	agyRow("tasks", nil, ChatArgsNone, ChatCommandPanel, ""),
	agyRow("thinking", nil, ChatArgsOptional, ChatCommandPanel, ""),
	agyRow("title", nil, ChatArgsOptional, ChatCommandPanel, ""),
	agyRow("usage", []string{"quota"}, ChatArgsNone, ChatCommandPanel, ""),
	agyRow("voice", nil, ChatArgsOptional, ChatCommandPanel, ""),
	agyRow("compact", nil, ChatArgsOptional, ChatCommandRun, ""),
}, agySystemPrompts("goal", "schedule", "browser", "computer", "browser-vision", "plan", "grill-me", "teamwork", "learn", "boost", "deepagent", "review-agent"))

func agySystemPrompts(names ...string) []ChatBuiltin {
	out := make([]ChatBuiltin, 0, len(names))
	for _, n := range names {
		out = append(out, agyRow(n, nil, ChatArgsOptional, ChatCommandPrompt, ""))
	}
	return out
}
