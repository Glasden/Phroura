package proto

import (
	"path"
	"regexp"
	"slices"
	"strings"
)

// Values of AgentOrigin.Kind and StatusAgent.Kind.
const (
	AgentClaude   = "claude"
	AgentCodex    = "codex"
	AgentGemini   = "gemini"
	AgentPi       = "pi"
	AgentAgy      = "agy"
	AgentOpenCode = "opencode"
	AgentOther    = "other"
)

const MaxAgentKindLen = 32

// AgentChatAPI reports whether Chat uses an API session identifier for kind.
func AgentChatAPI(kind string) bool {
	spec, _ := LookupAgent(kind)
	return spec.ChatAPI
}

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
	// Optional files are reported only when asked for (setup --statusline, ADR-0037),
	// and are not part of what an agent's setup needs to be ready.
	Optional bool
	// JSONKey and JSONValue describe a managed top-level entry, when nonempty.
	JSONKey   string
	JSONValue string
}

// StatuslineSpec declares the fixed setup text and supported starting shapes.
type StatuslineSpec struct {
	Prefix, Suffix, Command string
	EmptyValues             bool // accept the agent's default pair of empty strings
	UserMerged              bool // recognize user commands containing phroura statusline
}

func (s StatuslineSpec) Wrapped(command string) (inner string, ok bool) {
	inner, ok = strings.CutPrefix(command, s.Prefix)
	if !ok {
		return "", false
	}
	inner, ok = strings.CutSuffix(inner, s.Suffix)
	return inner, ok && inner != ""
}

// AgentSpec is what both ends know about one agent kind (ADR-0009).
type AgentSpec struct {
	Kind             string
	HookState        bool // persist hook state for tmux snapshots (§7.5)
	Statusline       StatuslineSpec
	StatuslineWindow bool // the optional status line reports the model window
	Chat             bool // chat reader (§6.13)
	ChatAPI          bool // Chat identifies an active server conversation by ID (§6.13)
	ChatSend         bool // send text to the TUI (§6.15)
	ChatDirectSend   bool // the TUI accepts structured messages through the helper (§6.20)
	ChatTree         bool // the active branch is scoped to a live pane (§6.13)
	ChatSearch       bool // chat.search and sessions.search read its records (§6.28, ADR-0074)
	ChatPrompt       bool // locate and embed a terminal prompt (§6.14)
	// ChatKeys can answer prompts (§6.21): it needs the agent's own state
	// and an adapter that locates its prompt.
	ChatKeys bool
	ChatFill bool // fill a prompt's own text field (§6.29); requires ChatKeys
	// ChatPromptOmit are the labels of options the desktop's prompt panel leaves out
	// (ADR-0124 §2): Claude's "Chat about this" does what writing another answer does.
	ChatPromptOmit []string
	ChatInterrupt  bool // send the TUI's interrupt key (§6.15)
	// ChatSteer says that chat.send also sends while the agent runs, into its TUI's own
	// send queue, with a submit chord that prompts ignore (§6.20, ADR-0098); it needs a
	// SetupKeys file, or ChatSteerDefaultKey. ChatSteerTurn: it can also queue for after the turn. ChatSendNow
	// and ChatWithdraw act on that queue (§6.34). ChatQueueScreen: the queue shows only
	// on the screen, so its Chat subscription takes the session to read it (§6.13).
	ChatSteer, ChatSteerTurn, ChatSendNow, ChatWithdraw, ChatQueueScreen bool
	// ChatSuggestScreen: the prompt suggestion in its input box shows only on the
	// screen; ChatRecapScreen: so does its recap. Either has its Chat subscription
	// take the session to read them (§6.13, ADR-0119).
	ChatSuggestScreen, ChatRecapScreen bool
	// ChatSteerDefaultKey says that the TUI's own default key already submits only in
	// its composer: nothing to set up, the process's key bindings checked (agy, ADR-0100).
	ChatSteerDefaultKey bool
	// SelfWaitingNotify says that the agent has no hook for waiting prompts, so an
	// observed transition of a known session into waiting notifies the user (§5.5, ADR-0090).
	SelfWaitingNotify bool
	// ChatInferInterrupt says that an interrupted turn writes neither turnEnd nor
	// interrupted to the record, so an unfinished user turn returning from running to
	// idle without turnEnd shows as interrupted (ADR-0090 §3).
	ChatInferInterrupt bool
	// ChatComposer says that chat.ready lets a send through only to the TUI's empty
	// composer (§6.15): with no state told, the screen is what a send goes by (ADR-0034).
	ChatComposer bool
	// ChatClear is the key that empties the TUI's input box, sent once when chat.ready
	// finds a draft there (§6.15). Empty: a draft keeps the send back.
	ChatClear       string
	ChatAttachments bool // paste attachment paths to the TUI (ADR-0025)
	// ChatImageWait says that the TUI attaches a pasted image path only after it has
	// read the image, and chat.ready counts the placeholders in its input box: a send
	// waits for each before it goes on (§6.15, ADR-0042).
	ChatImageWait bool
	// ChatImageNames are the extensions, lowercase with the dot, of the files the TUI
	// attaches as images when their paths are pasted alone, each of which a send with
	// ChatImageWait waits for. Empty: chatImageNames, Claude's (ADR-0042).
	ChatImageNames []string
	// ChatAttachmentsNeedText says that a message with attachments needs text: with
	// attachments alone, Enter in the TUI sends nothing (ADR-0063).
	ChatAttachmentsNeedText bool
	// ChatTerminalPrefixes are leading characters reserved for commands in the TUI.
	// ChatCompletionPrefixes start tokens whose completion needs to be dismissed
	// with a space before Enter. The TUI trims that space when submitting.
	ChatTerminalPrefixes   string
	ChatCompletionPrefixes string
	// ChatCommands: chat.commands lists its / commands and skills, and chat.send
	// checks them against appendix F's table and that list (§6.20, §6.39).
	// ChatFiles: chat.files offers @ candidates (§6.40); ChatFileInsert is how
	// the composer writes one (ChatFileText).
	ChatCommands   *ChatCommandSpec
	ChatFiles      bool
	ChatFileInsert string
	// ChatTrailingBackslashSpace prevents a final backslash from making Enter insert a newline.
	ChatTrailingBackslashSpace bool
	// ChatBeforeRecord says that its conversation starts with the first message sent
	// to it, and that a Chat with no record yet is on offer before that, to send that
	// message from (ADR-0062). Its own record (§6.5) tells a state and no conversation;
	// one with HookState has none of its own, and its process in the pane, never having
	// named a record, is what tells it (ADR-0082). It needs ChatSend.
	ChatBeforeRecord bool
	// ChatModel says that its chat.rows tell the model settings, and that the Chat's
	// model picker can change them in the TUI (§6.13).
	ChatModel bool
	// ChatModelCatalog uses chat.models choices and acknowledges a switch through
	// a model update, instead of fixed aliases and a command row (§6.16).
	ChatModelCatalog bool
	// ChatModelLive uses the running agent's selection and structured apply result.
	ChatModelLive bool
	// ChatModelRoles: its live catalog has plain IDs (agy's /model argument) with
	// levels from ChatEfforts, an Orchestrator item with Planner and Executor roles
	// and the TUI's mode; before its first record the target is its process (§6.16,
	// ADR-0090). It needs ChatModelLive and ChatEfforts.
	ChatModelRoles bool
	// ChatEfforts are its effort levels (§6.13); nil takes any protocol level.
	ChatEfforts []string
	// ChatSpeeds are the speeds its model setting can say (§6.13, ADR-0103);
	// nil has none.
	ChatSpeeds []string
	// ChatModelFast: chat.model takes fast, sent as /fast on or off (§6.23).
	ChatModelFast bool
	// ChatModelSpeed: chat.model takes speed, a service tier sent with the model
	// as --speed (§6.23).
	ChatModelSpeed bool
	// ModelCatalog says that agent.models lists its models for the preset
	// editor (§6.27, ADR-0073).
	ModelCatalog bool
	// Launch is its default launch setting (§6.26), Kind left empty. No
	// Command: projects cannot start it.
	Launch         LaunchConfig
	Hooks          bool           // phroura hook reports session.status (§7.5)
	Sessions       bool           // sessions.list reads it (§6.7)
	DefaultRoots   []string       // roots when the request gives none
	transcriptPath *regexp.Regexp // captures: configuration root (§6.7), conversation identity
	// subagentPath matches the record of a subagent the agent started itself, beside
	// a transcript (§6.13, ADR-0044): its first capture is the transcript without
	// its ".jsonl".
	subagentPath *regexp.Regexp
	// subagentSibling is where a subagent's record lies when it is a conversation of
	// its own beside the main one, {root} and {id} filled in (agy, ADR-0110).
	subagentSibling  string
	SetupFiles       []SetupFile // report order within one directory; nil = no setup
	SetupMaxDirs     int         // maximum configuration directories for setup
	SetupEnv         string      // default directory's environment variable, for manual setup only
	SetupXDGConfig   string      // directory below XDG_CONFIG_HOME, after SetupEnv
	SetupDefault     string      // default directory relative to home
	SetupRequiredDir string      // existing subdirectory required for setup; also the cleanup boundary
	// Usage says that usage.read reports the limits of its accounts (§6.19,
	// ADR-0043); UsageRecords, that it reads them from the conversation
	// records the request names, which the serve and the terminal merge by
	// window (ADR-0095).
	Usage, UsageRecords bool
	// UsageProbe says that usage.probe runs its own command for its account's
	// usage, for the usage page (§6.33, ADR-0096).
	UsageProbe bool
	// Stats says that the session stats ledger reads its records (§6.35, ADR-0101);
	// StatsOTel, that it sends OTel logs the receiver keeps; StatsOTelIDs, that
	// those carry the request IDs of its records (Codex's do not, S36).
	Stats, StatsOTel, StatsOTelIDs bool
	// Spawn declares tui mode of agent.spawn (ADR-0016): its helper adapter
	// has the capabilities, and hooks tell its turns. exec mode needs none.
	Spawn bool
	// SpawnSystemInPrompt: the harness has no system prompt flag, so serve puts
	// agent.launch's system before the prompt of a run that does not resume
	// (ADR-0065); presets add no flag for it.
	SpawnSystemInPrompt bool
	// Delegation capabilities (ADR-0027). TestAgentDelegationCapabilities wants
	// every kind to state them, "none" included: an undeclared one falls to the
	// safest value, and a forgotten one should not pass as a choice.
	//
	// CoordinatorWait is how it waits for a result as a coordinator (§5.5's
	// wait): WaitBackground only after its wake-up was measured (spike W1),
	// else WaitPoll.
	CoordinatorWait string
	// CoordinatorFlag appends to its system prompt, the text being the next
	// argument (ADR-0130). Set only where resuming keeps a conversation's first
	// system prompt and a repeated flag adds no second copy, measured as S41
	// did: a coordinator must stay one across resume and /clear.
	CoordinatorFlag string
	// Interrupt is how stop interrupts a round of it (phase 3).
	Interrupt AgentInterrupt
}

// AgentInterrupt says how stop interrupts a kind's round (ADR-0027). Each
// field is a value or InterruptNone.
type AgentInterrupt struct {
	// TUIKey is the one tmux key sent to a running TUI. Only a key a spike
	// proved approves none of this harness's dialogs (S-stop) goes here.
	TUIKey string
	// TUIConfirm is how the interrupt shows: InterruptByHook (an event with
	// phase interrupt) or InterruptByTranscript (§6.12's transcript reading).
	TUIConfirm string
	// ExecSignal is sent to an exec round's foreground process group.
	ExecSignal string
	// ExecResult is how an interrupted exec round reads: InterruptReadsAborted
	// when its result tells an interrupt apart, InterruptReadsFailure when it
	// reads as a failure (crashed).
	ExecResult string
}

// Values of AgentInterrupt and CoordinatorWait's companions.
const (
	InterruptNone         = "none"
	InterruptByHook       = "hook"
	InterruptByTranscript = "transcript"
	InterruptReadsAborted = "aborted"
	InterruptReadsFailure = "failure"
)

// NoInterrupt is a kind that cannot be interrupted by stop.
var NoInterrupt = AgentInterrupt{TUIKey: InterruptNone, TUIConfirm: InterruptNone, ExecSignal: InterruptNone, ExecResult: InterruptNone}

// CanCoordinate says whether a coordinator session of kind can be opened
// (ADR-0130): it waits in the background and has a CoordinatorFlag.
func CanCoordinate(kind string) bool {
	spec, ok := LookupAgent(kind)
	return ok && spec.CoordinatorWait == WaitBackground && spec.CoordinatorFlag != ""
}

// CoordinatorWaitOf is kind's way of waiting as a coordinator; WaitPoll for an
// unknown kind or one that declares none: at worst it costs turns, it never
// blocks.
func CoordinatorWaitOf(kind string) string {
	if spec, ok := LookupAgent(kind); ok && spec.CoordinatorWait == WaitBackground {
		return WaitBackground
	}
	return WaitPoll
}

// Agents lists registered kinds in detection and setup order.
var Agents = []AgentSpec{
	{
		ChatEfforts: []string{ChatEffortLow, ChatEffortMedium, ChatEffortHigh, ChatEffortXHigh, ChatEffortMax, ChatEffortAuto},
		ChatSpeeds:  []string{ChatSpeedFast, ChatSpeedStandard}, ChatModelFast: true,
		Kind:  AgentClaude,
		Stats: true, StatsOTel: true, StatsOTelIDs: true,
		Statusline:        StatuslineSpec{Prefix: ClaudeStatuslinePrefix, Suffix: ClaudeStatuslineSuffix, Command: ClaudeStatuslineCommand, UserMerged: true},
		StatuslineWindow:  true,
		Chat:              true,
		ChatSearch:        true,
		ChatSend:          true,
		ChatPrompt:        true,
		ChatKeys:          true,
		ChatFill:          true,
		ChatPromptOmit:    []string{"Chat about this"},
		ChatInterrupt:     true,
		ChatSteer:         true,
		ChatSuggestScreen: true,
		ChatSendNow:       true,
		ChatWithdraw:      true,
		ChatClear:         "\x03",
		ChatAttachments:   true,
		ChatImageWait:     true,
		ChatModel:         true,
		ModelCatalog:      true,
		// A paste that starts with ! turns Claude's box into shell mode, and Enter
		// runs it (S24, 2.1.323). Its slash commands are Chat's to send.
		ChatTerminalPrefixes: "!",
		ChatCommands:         claudeCommands,
		ChatFiles:            true,
		ChatFileInsert:       ChatFileInsertMention,
		Launch:               LaunchConfig{Command: "claude", Resume: "claude --resume {id}", Roots: []string{"~/.claude", "~/.claude-profiles/*"}},
		Hooks:                true,
		Sessions:             true,
		Usage:                true,
		Spawn:                true,
		DefaultRoots:         []string{"~/.claude"},
		transcriptPath:       regexp.MustCompile(`^(/.+)/projects/[^/]+/([^/]+\.jsonl)$`),
		subagentPath:         regexp.MustCompile(`^(/.+/projects/[^/]+/[^/]+)/subagents/(?:workflows/wf_[0-9a-z-]{1,60}/)?agent-[0-9a-z]{1,64}\.jsonl$`),
		SetupFiles: []SetupFile{
			{Kind: SetupHooks, Name: "settings.json", JSONPointers: true},
			{Kind: SetupDocs, Name: "skills/phroura/SKILL.md", Owned: true},
			{Kind: SetupStatusline, Name: "settings.json", JSONPointers: true, Optional: true},
			{Kind: SetupPlugin, Name: "settings.json", JSONPointers: true, Optional: true},
			{Kind: SetupKeys, Name: "keybindings.json", JSONPointers: true, Optional: true},
			{Kind: SetupOTel, Name: "settings.json", JSONPointers: true, Optional: true},
		},
		SetupMaxDirs: MaxSessionRoots, SetupEnv: "CLAUDE_CONFIG_DIR", SetupDefault: ".claude",
		// Background Bash wakes an idle session without touching a draft (W1).
		// Esc waits for S-stop: on the folder-trust dialog it exits.
		CoordinatorWait: WaitBackground,
		// S41: resume keeps the first request's system prompt; /clear takes the flag.
		CoordinatorFlag: "--append-system-prompt",
		Interrupt:       AgentInterrupt{TUIKey: InterruptNone, TUIConfirm: InterruptByTranscript, ExecSignal: "INT", ExecResult: InterruptReadsAborted},
	},
	{
		ChatEfforts: []string{ChatEffortNone, ChatEffortMinimal, ChatEffortLow, ChatEffortMedium, ChatEffortHigh, ChatEffortXHigh, ChatEffortMax, ChatEffortUltra, ChatEffortPersistent},
		ChatSpeeds:  []string{ChatSpeedStandard, ChatSpeedPriority, ChatSpeedUltrafast}, ChatModelSpeed: true,
		Kind:  AgentCodex,
		Stats: true, StatsOTel: true,
		HookState:              true,
		Chat:                   true,
		ChatSearch:             true,
		ChatSend:               true,
		ChatComposer:           true,
		ChatInterrupt:          true,
		ChatSteer:              true,
		ChatSteerTurn:          true,
		ChatSendNow:            true,
		ChatWithdraw:           true,
		ChatQueueScreen:        true,
		ChatRecapScreen:        true,
		ChatAttachments:        true,
		ChatModel:              true,
		ChatModelCatalog:       true,
		ChatBeforeRecord:       true,
		ModelCatalog:           true,
		ChatTerminalPrefixes:   "/!", // "/" until serve checks commands (§6.20, ADR-0131)
		ChatCompletionPrefixes: "@$",
		ChatCommands:           codexCommands,
		ChatFiles:              true,
		ChatFileInsert:         ChatFileInsertPath,
		Launch:                 LaunchConfig{Command: "codex --no-daemon", Resume: "codex --no-daemon resume {id}", Roots: []string{"~/.codex"}},
		Hooks:                  true,
		Sessions:               true,
		Usage:                  true,
		UsageRecords:           true,
		Spawn:                  true,
		DefaultRoots:           []string{"~/.codex"},
		transcriptPath:         regexp.MustCompile(`^(/.+)/sessions/[0-9]{4}/[0-9]{2}/[0-9]{2}/(rollout-[^/]+\.jsonl)$`),
		SetupFiles: []SetupFile{
			{Kind: SetupHooks, Name: "hooks.json", JSONPointers: true},
			{Kind: SetupNotify, Name: "config.toml"},
			{Kind: SetupRules, Name: "rules/phroura.rules", Owned: true},
			{Kind: SetupDocs, Name: "AGENTS.md"},
			{Kind: SetupKeys, Name: "config.toml", Optional: true},
			{Kind: SetupOTel, Name: "config.toml", Optional: true},
		},
		SetupMaxDirs: 1, SetupEnv: "CODEX_HOME", SetupDefault: ".codex",
		// No measured push; codex exec exits 1 on Ctrl+C, like a failure.
		CoordinatorWait: WaitPoll,
		Interrupt:       AgentInterrupt{TUIKey: InterruptNone, TUIConfirm: InterruptByHook, ExecSignal: "INT", ExecResult: InterruptReadsFailure},
	},
	{Kind: AgentGemini, CoordinatorWait: WaitPoll, Interrupt: NoInterrupt},
	{
		Kind:      AgentPi,
		ChatModel: true, ChatModelCatalog: true, ChatModelLive: true,
		Chat:                 true,
		ChatTree:             true,
		ChatSend:             true,
		ChatDirectSend:       true,
		ChatTerminalPrefixes: "/",
		HookState:            true,
		Launch:               LaunchConfig{Command: "pi", Resume: "pi --session {id}", Roots: []string{"~/.pi/agent"}},
		Hooks:                true,
		Sessions:             true,
		DefaultRoots:         []string{"~/.pi/agent"},
		transcriptPath:       regexp.MustCompile(`^(/.+)/sessions/[^/]+/([^/]+\.jsonl)$`),
		SetupFiles: []SetupFile{
			{Kind: SetupHooks, Name: "extensions/phroura.ts", Owned: true},
			{Kind: SetupDocs, Name: "skills/phroura/SKILL.md", Owned: true},
		},
		SetupMaxDirs: 1, SetupEnv: "PI_CODING_AGENT_DIR", SetupDefault: ".pi/agent",
		CoordinatorWait: WaitPoll, Interrupt: NoInterrupt,
	},
	{
		Statusline: StatuslineSpec{Prefix: "{ $HOME/.phroura/bin/phroura statusline agy 2>/dev/null || cat; } | {\n", Suffix: "\n}", Command: "$HOME/.phroura/bin/phroura statusline agy --bar 2>/dev/null || :", EmptyValues: true},
		Kind:       AgentAgy, Stats: true, Hooks: true, Chat: true, ChatSearch: true, Sessions: true,
		// "/" stays refused until serve checks commands (§6.20, ADR-0131).
		ChatSend: true, ChatComposer: true, ChatTerminalPrefixes: "/", ChatCompletionPrefixes: "@", ChatTrailingBackslashSpace: true,
		ChatCommands: agyCommands, ChatFiles: true, ChatFileInsert: ChatFileInsertPath,
		ChatPrompt: true, ChatKeys: true, ChatFill: true, ChatInterrupt: true,
		SelfWaitingNotify: true, ChatInferInterrupt: true,
		ChatBeforeRecord: true, ModelCatalog: true, StatuslineWindow: true,
		Usage: true, UsageProbe: true,
		ChatAttachments: true, ChatImageWait: true, ChatAttachmentsNeedText: true,
		// ADR-0090 §2: live picker with the Orchestrator's roles.
		ChatModel: true, ChatModelCatalog: true, ChatModelLive: true, ChatModelRoles: true,
		ChatEfforts: []string{ChatEffortLow, ChatEffortMedium, ChatEffortHigh, ChatEffortXHigh, ChatEffortMax},
		// ADR-0100: alt+m inserts at once; no after-the-turn queueing.
		ChatSteer: true, ChatSteerDefaultKey: true, ChatSendNow: true, ChatWithdraw: true, ChatQueueScreen: true,
		Launch: LaunchConfig{Command: "agy", Resume: "agy --conversation {id}", Roots: []string{"~/.gemini"}},
		// agy also attaches these (ADR-0063): their rows count with the others.
		ChatImageNames:  []string{".png", ".jpg", ".jpeg", ".gif", ".webp", ".bmp", ".tif", ".tiff", ".svg"},
		DefaultRoots:    []string{"~/.gemini"},
		transcriptPath:  regexp.MustCompile(`^(/.+)/antigravity-cli/(brain/[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})/\.system_generated/logs/transcript_full\.jsonl$`),
		subagentSibling: "{root}/antigravity-cli/brain/{id}/.system_generated/logs/transcript_full.jsonl",
		SetupFiles: []SetupFile{
			{Kind: SetupHooks, Name: "config/hooks.json", JSONPointers: true, JSONKey: "phroura", JSONValue: AgyHooksValue},
			{Kind: SetupDocs, Name: "config/skills/phroura/SKILL.md", Owned: true},
			{Kind: SetupStatusline, Name: "antigravity-cli/settings.json", JSONPointers: true, Optional: true},
		},
		SetupMaxDirs: 1, SetupDefault: ".gemini", SetupRequiredDir: "config",
		// Wake-up measured in S26 (ADR-0065); stop is untested.
		Spawn: true, SpawnSystemInPrompt: true,
		CoordinatorWait: WaitBackground, Interrupt: NoInterrupt,
	},
	{
		Kind: AgentOpenCode, Chat: true, ChatAPI: true, ChatSend: true, ChatInterrupt: true,
		ChatModel: true, ChatModelCatalog: true, ChatModelLive: true,
		// Its home screen tells a state and no session (ADR-0076).
		ChatBeforeRecord:     true,
		ChatTerminalPrefixes: "/!", CoordinatorWait: WaitPoll, Interrupt: NoInterrupt,
		SetupFiles:   []SetupFile{{Kind: SetupHooks, Name: "plugins/phroura/tui.js", Owned: true}},
		SetupMaxDirs: 1, SetupEnv: "OPENCODE_CONFIG_DIR", SetupXDGConfig: "opencode", SetupDefault: ".config/opencode",
	},
}

// chatImageNames are the images Claude attaches from a pasted path (ADR-0042).
var chatImageNames = []string{".png", ".jpg", ".jpeg", ".gif", ".webp"}

// ChatImagePath says that the TUI attaches the file at p as an image when its path is
// pasted alone, by its extension in any case: a send with ChatImageWait waits for it.
func (s AgentSpec) ChatImagePath(p string) bool {
	names := s.ChatImageNames
	if len(names) == 0 {
		names = chatImageNames
	}
	return slices.Contains(names, strings.ToLower(path.Ext(p)))
}

// ChatSubscribeSession says that a transcript subscription takes the session
// whose pane it reads: for a tree (pi) or what shows only on the screen (§6.13).
func (s AgentSpec) ChatSubscribeSession() bool {
	return s.ChatTree || s.ChatQueueScreen || s.ChatSuggestScreen || s.ChatRecapScreen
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

// TranscriptRoot finds the configuration directory of a canonical transcript path.
// It returns an empty string if the path does not match this agent's layout.
func (s AgentSpec) TranscriptRoot(record string) string {
	if s.transcriptPath == nil || !validAbsolutePath(record) || path.Clean(record) != record {
		return ""
	}
	match := s.transcriptPath.FindStringSubmatch(record)
	if match == nil || !ValidSessionRoot(match[1]) {
		return ""
	}
	return match[1]
}

// RecordID returns the conversation identity captured by this agent's transcript
// layout. An unrecognized or noncanonical path has no identity and returns "".
// Configuration roots may differ for two paths with the same identity.
func (s AgentSpec) RecordID(record string) string {
	if s.TranscriptRoot(record) == "" {
		return ""
	}
	return s.transcriptPath.FindStringSubmatch(record)[2]
}

// SubagentTranscript finds the transcript that the record of one of the agent's
// own subagents lies beside (§6.13). It returns an empty string if the path is
// not such a record of this agent's.
func (s AgentSpec) SubagentTranscript(record string) string {
	if s.subagentPath == nil || !validAbsolutePath(record) || path.Clean(record) != record {
		return ""
	}
	match := s.subagentPath.FindStringSubmatch(record)
	if match == nil || s.TranscriptRoot(match[1]+".jsonl") == "" {
		return ""
	}
	return match[1] + ".jsonl"
}

// ConversationLinks says that the agent's replies name conversations by
// conversation://<uuid>, their records lying beside its own (ADR-0090 §6).
func (s AgentSpec) ConversationLinks() bool { return s.subagentSibling != "" }

// SubagentRecord is where the record of subagent id of the conversation of
// transcript lies, one of the workflow run's when run is not empty. It returns an
// empty string if the agent keeps none or a name does not fit the layout.
func (s AgentSpec) SubagentRecord(transcript, run, id string) string {
	if s.subagentSibling != "" {
		// A conversation of its own, whatever started it (agy, ADR-0110): its ID
		// names it, and must make a record of the same root.
		root := s.TranscriptRoot(transcript)
		record := strings.NewReplacer("{root}", root, "{id}", id).Replace(s.subagentSibling)
		if root == "" || strings.Contains(id, "/") || record == transcript || s.TranscriptRoot(record) != root {
			return ""
		}
		return record
	}
	base, ok := strings.CutSuffix(transcript, ".jsonl")
	if !ok || s.TranscriptRoot(transcript) == "" {
		return ""
	}
	record := base + "/subagents/"
	if run != "" {
		record += "workflows/" + run + "/"
	}
	record += "agent-" + id + ".jsonl"
	if s.SubagentTranscript(record) != transcript {
		return ""
	}
	return record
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

// AgyHooksValue is the owned entry from protocol §7.6 and appendix B.
const AgyHooksValue = `{"PreInvocation":[{"type":"command","command":"{ $HOME/.phroura/bin/phroura hook agy; printf '{}'; }","timeout":3}],"Stop":[{"type":"command","command":"{ $HOME/.phroura/bin/phroura hook agy; printf '{}'; }","timeout":3}]}`
