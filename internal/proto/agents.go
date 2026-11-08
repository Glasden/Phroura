package proto

// Values of AgentOrigin.Kind and StatusAgent.Kind.
const (
	AgentClaude = "claude"
	AgentCodex  = "codex"
	AgentGemini = "gemini"
	AgentPi     = "pi"
	AgentOther  = "other"
)

const MaxAgentKindLen = 32

// ValidAgentKind checks ^[a-z][a-z0-9-]{0,31}$, independently of registration.
func ValidAgentKind(s string) bool {
	if len(s) == 0 || len(s) > MaxAgentKindLen || s[0] < 'a' || s[0] > 'z' {
		return false
	}
	for i := 1; i < len(s); i++ {
		c := s[i]
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
			return false
		}
	}
	return true
}

// SetupFile is one file phroura setup manages under an agent's configuration directory (§7.6).
type SetupFile struct {
	Kind         string // SetupHooks, SetupNotify, SetupRules or SetupDocs
	Name         string // relative, '/'-separated
	JSONPointers bool   // changes may address parts of the file by JSON Pointer
	Owned        bool   // the entire file belongs to Phroura
}

// AgentSpec is what both ends know about one agent kind (ADR-0009).
type AgentSpec struct {
	Kind string
	Chat bool // chat transcript reader (§6.13)
	// ChatModel says that its chat.rows tell the model settings, and that the Chat's
	// model picker sends it /model and /effort (§6.13, ADR-0024). Only with Chat.
	ChatModel     bool
	Hooks         bool        // phroura hook reports session.status (§7.5)
	Sessions      bool        // sessions.list reads it (§6.7)
	DefaultRoots  []string    // roots when the request gives none
	TranscriptDir string      // transcriptPath <root>/<TranscriptDir>/<dir>/<file>.jsonl yields root; empty = never
	SetupFiles    []SetupFile // report order within one directory; nil = no setup
	SetupMaxDirs  int         // maximum configuration directories for setup
	SetupEnv      string      // default directory's environment variable, for manual setup only
	SetupDefault  string      // default directory relative to home
	// Spawn declares tui mode of agent.spawn (ADR-0016): its helper adapter
	// has the capabilities, and hooks tell its turns. exec mode needs none.
	Spawn bool
}

// Agents lists registered kinds in detection and setup order.
var Agents = []AgentSpec{
	{
		Kind: AgentClaude, Chat: true, ChatModel: true, Hooks: true, Sessions: true, Spawn: true,
		DefaultRoots: []string{"~/.claude"}, TranscriptDir: "projects",
		SetupFiles: []SetupFile{
			{Kind: SetupHooks, Name: "settings.json", JSONPointers: true},
			{Kind: SetupDocs, Name: "skills/phroura/SKILL.md", Owned: true},
		},
		SetupMaxDirs: MaxSessionRoots, SetupEnv: "CLAUDE_CONFIG_DIR", SetupDefault: ".claude",
	},
	{
		Kind: AgentCodex, Hooks: true, Sessions: true, Spawn: true,
		DefaultRoots: []string{"~/.codex"},
		SetupFiles: []SetupFile{
			{Kind: SetupHooks, Name: "hooks.json", JSONPointers: true},
			{Kind: SetupNotify, Name: "config.toml"},
			{Kind: SetupRules, Name: "rules/phroura.rules", Owned: true},
			{Kind: SetupDocs, Name: "AGENTS.md"},
		},
		SetupMaxDirs: 1, SetupEnv: "CODEX_HOME", SetupDefault: ".codex",
	},
	{Kind: AgentGemini},
	{
		Kind: AgentPi, Hooks: true, Sessions: true,
		DefaultRoots: []string{"~/.pi/agent"}, TranscriptDir: "sessions",
		SetupFiles: []SetupFile{
			{Kind: SetupHooks, Name: "extensions/phroura.ts", Owned: true},
			{Kind: SetupDocs, Name: "skills/phroura/SKILL.md", Owned: true},
		},
		SetupMaxDirs: 1, SetupEnv: "PI_CODING_AGENT_DIR", SetupDefault: ".pi/agent",
	},
}

// LookupAgent returns the registered specification for kind.
func LookupAgent(kind string) (AgentSpec, bool) {
	for _, s := range Agents {
		if s.Kind == kind {
			return s, true
		}
	}
	return AgentSpec{}, false
}

// LookupSetupFile returns the declared file, or the zero value if not registered.
func LookupSetupFile(agent, kind string) SetupFile {
	spec, _ := LookupAgent(agent)
	for _, file := range spec.SetupFiles {
		if file.Kind == kind {
			return file
		}
	}
	return SetupFile{}
}

// KnownAgent reports whether kind is registered; AgentOther is not registered.
func KnownAgent(kind string) bool {
	_, ok := LookupAgent(kind)
	return ok
}

// ShownAgentKind maps unregistered kinds to AgentOther for display.
func ShownAgentKind(kind string) string {
	if KnownAgent(kind) {
		return kind
	}
	return AgentOther
}

// SessionAgent reports whether kind has a sessions.list reader.
func SessionAgent(kind string) bool {
	s, ok := LookupAgent(kind)
	return ok && s.Sessions
}

// SetupAgents returns registered kinds with setup files, in table order.
func SetupAgents() []AgentSpec {
	var specs []AgentSpec
	for _, s := range Agents {
		if len(s.SetupFiles) > 0 {
			specs = append(specs, s)
		}
	}
	return specs
}

// SetupFileOf returns the relative file name for a setup target kind.
func (s AgentSpec) SetupFileOf(kind string) (name string, ok bool) {
	for _, f := range s.SetupFiles {
		if f.Kind == kind {
			return f.Name, true
		}
	}
	return "", false
}
