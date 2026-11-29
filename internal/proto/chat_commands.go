package proto

import (
	"encoding/json"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Classes, argument forms, pickers, running behaviours, sources and missing
// reasons of chat.commands (§6.39, appendix F, ADR-0131).
const (
	// ChatCommandRun runs at once; ChatCommandPrompt expands into a prompt for the
	// model. Chat sends both. ChatCommandPanel needs the terminal (a panel, a
	// dialog, the terminal's own display or input, or leaving the agent);
	// ChatCommandView only draws in the terminal. Chat sends neither.
	ChatCommandRun    = "run"
	ChatCommandPrompt = "prompt"
	ChatCommandPanel  = "panel"
	ChatCommandView   = "view"

	ChatArgsNone     = "none"
	ChatArgsOptional = "optional"
	ChatArgsRequired = "required"

	ChatPickerModel  = "model"
	ChatPickerEffort = "effort"
	ChatPickerSpeed  = "speed"

	// What sending the command while the agent runs does.
	ChatCommandNow    = "now"
	ChatCommandQueued = "queued"
	ChatCommandNo     = "no"

	ChatSourceBuiltin = "builtin"
	ChatSourceUser    = "user"
	ChatSourceProject = "project"
	ChatSourcePlugin  = "plugin"
	ChatSourceMCP     = "mcp"
	ChatSourceSystem  = "system"
	ChatSourceAdmin   = "admin"

	ChatCommandsMissingPlugin      = "plugin"
	ChatCommandsMissingBinary      = "binary"
	ChatCommandsMissingUnsupported = "unsupported"
	ChatCommandsMissingPending     = "pending"
	ChatCommandsMissingFailed      = "failed"
	ChatCommandsMissingTruncated   = "truncated"

	// ChatSkillPrefix starts a Codex skill; others are / commands.
	ChatSkillPrefix = "$"

	MaxChatCommands                = 2048
	MaxChatCommandNameBytes        = 128
	MaxChatCommandAliases          = 8
	MaxChatCommandHintBytes        = 200
	MaxChatCommandDescriptionBytes = 1 << 10
	MaxChatCommandPluginBytes      = 128
	MaxChatCommandsBytes           = 768 << 10
	// Refresh: while a list has refreshing, the popup asks again after this.
	ChatCommandsRefreshMs = 2000
)

// ChatCommandsParams asks for the pane's command list (§6.39).
type ChatCommandsParams struct {
	Session string `json:"session"`
	Agent   string `json:"agent"`
}

func (p *ChatCommandsParams) Validate() *Error {
	return (&ChatPromptParams{Session: p.Session, Agent: p.Agent}).Validate()
}

// ChatCommand is one / command or skill of chat.commands (§6.39). Clients treat
// a Kind, Picker or Running they do not know as one they cannot send.
type ChatCommand struct {
	Name    string   `json:"name"`
	Prefix  string   `json:"prefix,omitempty"`
	Aliases []string `json:"aliases,omitempty"`
	Kind    string   `json:"kind"`
	// ArgKind is the class with arguments; empty is Kind.
	ArgKind     string `json:"argKind,omitempty"`
	Picker      string `json:"picker,omitempty"`
	Args        string `json:"args,omitempty"`
	Hint        string `json:"hint,omitempty"`
	Description string `json:"description,omitempty"`
	Source      string `json:"source"`
	Plugin      string `json:"plugin,omitempty"`
	Running     string `json:"running"`
}

// ValidChatCommandName reports whether s can name a command or skill: no prefix,
// whitespace or control characters (§6.39).
func ValidChatCommandName(s string) bool {
	return s != "" && len(s) <= MaxChatCommandNameBytes && utf8.ValidString(s) &&
		!strings.HasPrefix(s, "/") && !strings.HasPrefix(s, ChatSkillPrefix) &&
		!strings.ContainsFunc(s, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) })
}

// chatSendableKind: Chat sends run and prompt commands, and nothing it does not know.
func chatSendableKind(k string) bool { return k == ChatCommandRun || k == ChatCommandPrompt }

func validChatCommandKind(k string) bool {
	switch k {
	case ChatCommandRun, ChatCommandPrompt, ChatCommandPanel, ChatCommandView:
		return true
	}
	return false
}

// Valid says that the command holds what §6.39 allows, as serve sends it.
func (c ChatCommand) Valid() bool {
	if !ValidChatCommandName(c.Name) || c.Prefix != "" && c.Prefix != ChatSkillPrefix || len(c.Aliases) > MaxChatCommandAliases ||
		!validChatCommandKind(c.Kind) || c.ArgKind != "" && (!validChatCommandKind(c.ArgKind) || c.Args == ChatArgsNone) ||
		!validChatText(c.Hint, MaxChatCommandHintBytes) || !validChatText(c.Description, MaxChatCommandDescriptionBytes) ||
		c.Plugin != "" && (c.Source != ChatSourcePlugin || !validChatText(c.Plugin, MaxChatCommandPluginBytes)) {
		return false
	}
	for _, alias := range c.Aliases {
		if !ValidChatCommandName(alias) || alias == c.Name {
			return false
		}
	}
	switch c.Args {
	case "", ChatArgsNone, ChatArgsOptional, ChatArgsRequired:
	default:
		return false
	}
	switch c.Picker {
	case "", ChatPickerModel, ChatPickerEffort, ChatPickerSpeed:
	default:
		return false
	}
	switch c.Source {
	case ChatSourceBuiltin, ChatSourceUser, ChatSourceProject, ChatSourcePlugin, ChatSourceMCP, ChatSourceSystem, ChatSourceAdmin:
	default:
		return false
	}
	switch c.Running {
	case ChatCommandNow, ChatCommandQueued, ChatCommandNo:
	default:
		return false
	}
	return true
}

// KindFor is the command's class with args, its arguments as typed.
func (c ChatCommand) KindFor(args string) string {
	if strings.TrimSpace(args) != "" && c.ArgKind != "" {
		return c.ArgKind
	}
	return c.Kind
}

// Sendable says whether Chat can send the command, with or without arguments,
// and while the agent runs; unknown values cannot.
func (c ChatCommand) Sendable(args string, busy bool) bool {
	if c.Picker != "" || strings.TrimSpace(args) != "" && c.Args == ChatArgsNone {
		return false
	}
	if !chatSendableKind(c.KindFor(args)) {
		return false
	}
	return !busy || c.Running == ChatCommandNow || c.Running == ChatCommandQueued
}

// ChatCommandsResult is chat.commands' result (§6.39): the list, or only Reason
// (ChatReadyNoAgent) when the pane's process tree has no such agent.
type ChatCommandsResult struct {
	Commands   []ChatCommand `json:"commands"`
	Complete   bool          `json:"complete"`
	Missing    string        `json:"missing,omitempty"`
	At         string        `json:"at,omitempty"`
	Refreshing bool          `json:"refreshing,omitempty"`
	Reason     string        `json:"reason,omitempty"`
}

func (r ChatCommandsResult) MarshalJSON() ([]byte, error) {
	if r.Reason != "" {
		return json.Marshal(struct {
			Reason string `json:"reason"`
		}{r.Reason})
	}
	commands := r.Commands
	if commands == nil {
		commands = []ChatCommand{}
	}
	return json.Marshal(struct {
		Commands   []ChatCommand `json:"commands"`
		Complete   bool          `json:"complete"`
		Missing    string        `json:"missing,omitempty"`
		At         string        `json:"at,omitempty"`
		Refreshing bool          `json:"refreshing,omitempty"`
	}{commands, r.Complete, r.Missing, r.At, r.Refreshing})
}

// Validate checks a result as serve sends it.
func (r *ChatCommandsResult) Validate() *Error {
	if r.Reason != "" {
		if r.Reason != ChatReadyNoAgent || r.Commands != nil || r.Complete || r.Missing != "" || r.At != "" || r.Refreshing {
			return Errorf(CodeInvalidParams, "invalid chat commands reason")
		}
		return nil
	}
	switch r.Missing {
	case "", ChatCommandsMissingPlugin, ChatCommandsMissingBinary, ChatCommandsMissingUnsupported,
		ChatCommandsMissingPending, ChatCommandsMissingFailed, ChatCommandsMissingTruncated:
	default:
		return Errorf(CodeInvalidParams, "invalid chat commands missing reason")
	}
	if r.Complete != (r.Missing == "") || r.At != "" && !ValidUsageTime(r.At) || len(r.Commands) > MaxChatCommands {
		return Errorf(CodeInvalidParams, "invalid chat commands result")
	}
	for _, c := range r.Commands {
		if !c.Valid() {
			return Errorf(CodeInvalidParams, "invalid chat command")
		}
	}
	if b, err := json.Marshal(r.Commands); err != nil || len(b) > MaxChatCommandsBytes {
		return Errorf(CodeInvalidParams, "chat commands too large")
	}
	return nil
}

// ChatInvoke is a command or skill a user row invoked (§6.13, ADR-0131).
type ChatInvoke struct {
	Name   string `json:"name"`
	Prefix string `json:"prefix,omitempty"`
}

// Limits of a user row's invokes and files (§6.13).
const (
	MaxChatRowInvokes   = 8
	MaxChatRowFiles     = 32
	MaxChatRowFileBytes = 4096
)

func (i ChatInvoke) Valid() bool {
	return ValidChatCommandName(i.Name) && (i.Prefix == "" || i.Prefix == ChatSkillPrefix)
}

// ValidChatRowInvokes reports whether a user row may carry these invokes.
func ValidChatRowInvokes(invokes []ChatInvoke) bool {
	if len(invokes) > MaxChatRowInvokes {
		return false
	}
	for _, i := range invokes {
		if !i.Valid() {
			return false
		}
	}
	return true
}

// ValidChatRowFiles reports whether a user row may carry these files.
func ValidChatRowFiles(files []string) bool {
	if len(files) > MaxChatRowFiles {
		return false
	}
	for _, f := range files {
		if !ValidChatRowFile(f) {
			return false
		}
	}
	return true
}

// ValidChatRowFile reports whether s can be one of a user row's files: a path as
// the message wrote it, relative or not, without control characters (§6.13).
func ValidChatRowFile(s string) bool {
	return s != "" && validChatText(s, MaxChatRowFileBytes) && !strings.ContainsFunc(s, unicode.IsControl)
}

// ChatCommandVerdict is §6.20's commands-and-skills check of one send.
type ChatCommandVerdict struct {
	// Reason refuses the send: ChatReasonCommand, ChatReadyRunning or ChatReasonTurn.
	Reason string
	// Kind is the class of the command the text starts with, its arguments
	// counted, refused or not; empty when it starts with none. A
	// ChatCommandRun send does not wait for the agent to leave idle.
	Kind string
	// Skill: Codex text names one of its skills with $.
	Skill bool
}

// chatEntry is a command as the check sees it: a built-in's table entry, its
// running taken from the pane's list for Claude, or a list entry.
type chatEntry struct {
	kind, argKind, args, running, picker string
	// exact overrides the class for whole arguments, first for their first word.
	exact, first map[string]string
}

func (e chatEntry) kindFor(args string) string {
	fields := strings.Fields(args)
	if len(fields) == 0 {
		return e.kind
	}
	if k, ok := e.exact[args]; ok {
		return k
	}
	if k, ok := e.first[fields[0]]; ok {
		return k
	}
	if e.argKind != "" {
		return e.argKind
	}
	return e.kind
}

func findChatCommand(spec *ChatCommandSpec, name string, list []ChatCommand) (chatEntry, bool) {
	listed := func(n string) (ChatCommand, bool) {
		for _, c := range list {
			if c.Prefix == "" && (c.Name == n || slices.Contains(c.Aliases, n)) {
				return c, true
			}
		}
		return ChatCommand{}, false
	}
	if b, ok := spec.Lookup(name); ok {
		e := chatEntry{kind: b.Kind, argKind: b.ArgKind, args: b.Args, running: b.Running, picker: b.Picker, exact: b.ArgKinds}
		if e.running == "" {
			if c, ok := listed(b.Name); ok {
				e.running = c.Running
			}
		}
		return e, true
	}
	c, ok := listed(name)
	if !ok {
		return chatEntry{}, false
	}
	return chatEntry{kind: c.Kind, argKind: c.ArgKind, args: c.Args, running: c.Running, picker: c.Picker, first: spec.SkillArgKinds[c.Name]}, true
}

func chatSkillNameRune(r rune) bool {
	return r < utf8.RuneSelf && (r == '_' || r == ':' || r == '-' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z')
}

// namesSkill: the prefix at the start or after whitespace followed by a
// listed skill's name, or by any name when there is no list (§6.20).
func namesSkill(prefix, text string, list []ChatCommand, listed bool) bool {
	ends := func(rest string) bool {
		r, _ := utf8.DecodeRuneInString(rest)
		return rest == "" || !chatSkillNameRune(r)
	}
	for i := 0; i < len(text); {
		j := strings.Index(text[i:], prefix)
		if j < 0 {
			return false
		}
		i += j
		before, _ := utf8.DecodeLastRuneInString(text[:i])
		rest := text[i+len(prefix):]
		i += len(prefix)
		if i > len(prefix) && !unicode.IsSpace(before) {
			continue
		}
		if !listed {
			if r, _ := utf8.DecodeRuneInString(rest); rest != "" && chatSkillNameRune(r) {
				return true
			}
			continue
		}
		for _, c := range list {
			if c.Prefix == prefix && strings.HasPrefix(rest, c.Name) && ends(rest[len(c.Name):]) {
				return true
			}
		}
	}
	return false
}

// CheckChatCommand applies §6.20's commands-and-skills rules to text that
// PrepareChatText prepared. list is the pane's chat.commands list and listed
// whether it could be had; running is the send's running parameter and busy
// whether the agent runs now. It returns the text to paste, with the space
// after a bare command where BareSpace asks for one, and the verdict. Agents
// without ChatCommands pass unchanged.
func (s AgentSpec) CheckChatCommand(text string, list []ChatCommand, listed bool, running string, busy bool) (string, ChatCommandVerdict) {
	var v ChatCommandVerdict
	spec := s.ChatCommands
	if spec == nil {
		return text, v
	}
	inTurn := running != "" && busy
	body := strings.TrimLeftFunc(text, unicode.IsSpace)
	if rest, ok := strings.CutPrefix(body, "/"); ok {
		name, args := rest, ""
		if i := strings.IndexFunc(rest, unicode.IsSpace); i >= 0 {
			name, args = rest[:i], strings.TrimLeftFunc(rest[i:], unicode.IsSpace)
		}
		e, found := findChatCommand(spec, name, list)
		switch {
		case !found && !spec.UnknownPasses:
			// Codex's / has only built-ins; agy fuzzily matches a prefix to
			// another skill (S44).
			v.Reason = ChatReasonCommand
			return text, v
		case !found:
			// Claude writes Unknown command to its record and sends nothing.
			v.Kind = ChatCommandRun
		default:
			v.Kind = e.kindFor(args)
			// A picker's command goes by its picker (§6.23): from here it can
			// open a confirmation dialog (S44).
			if e.picker != "" || e.args == ChatArgsNone && args != "" || !chatSendableKind(v.Kind) {
				v.Reason = ChatReasonCommand
				return text, v
			}
			if inTurn && e.running == ChatCommandNo {
				v.Reason = ChatReadyRunning
				return text, v
			}
			if inTurn && spec.StepOnly && running != ChatRunningStep {
				v.Reason = ChatReasonCommand
				return text, v
			}
		}
		if spec.Stacked && v.Kind == ChatCommandPrompt {
			// Stacked skills each have to be known; a run command's / words
			// are its arguments (/add-dir /srv/x).
			for _, word := range strings.Fields(args) {
				next, ok := strings.CutPrefix(word, "/")
				if !ok {
					break
				}
				if _, found := findChatCommand(spec, next, list); !found {
					v.Reason = ChatReasonCommand
					return text, v
				}
			}
		}
		if spec.BareSpace && args == "" && !strings.HasSuffix(text, " ") {
			text += " "
		}
	}
	if spec.SkillPrefix != "" && namesSkill(spec.SkillPrefix, body, list, listed) {
		v.Skill = true
		if inTurn && running == ChatRunningStep {
			// A steer drops the skill's body (S44): after the turn keeps it.
			v.Reason = ChatReasonTurn
		}
	}
	return text, v
}

// ChatCommandRefused says that §6.20's check refuses text whatever the pane's
// list holds: a built-in Chat cannot send as typed, or a / name that is no
// built-in where skills do not go by / (Codex). Clients check it before
// sending; serve checks again with the list.
func (s AgentSpec) ChatCommandRefused(text string) bool {
	spec := s.ChatCommands
	if spec == nil {
		return false
	}
	if _, v := s.CheckChatCommand(text, nil, true, "", false); v.Reason != ChatReasonCommand {
		return false
	}
	name, _ := strings.CutPrefix(strings.TrimLeftFunc(text, unicode.IsSpace), "/")
	if i := strings.IndexFunc(name, unicode.IsSpace); i >= 0 {
		name = name[:i]
	}
	_, builtin := spec.Lookup(name)
	return builtin || spec.SkillPrefix != ""
}
