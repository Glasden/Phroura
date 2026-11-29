package proto

import (
	"path"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Methods and notifications of channel B (§6.3). Channel B's first message
// is MethodHello too.
const (
	MethodLaunchSet        = "launch.set"
	MethodLaunchGet        = "launch.get"
	MethodLaunchStart      = "launch.start"
	MethodTurnsSubscribe   = "turns.subscribe"
	MethodTurnsUnsubscribe = "turns.unsubscribe"
	NotifyTurnsChanged     = "turns.changed"
	MethodChatSubscribe    = "chat.subscribe"
	MethodChatUnsubscribe  = "chat.unsubscribe"
	MethodChatHistory      = "chat.history"
	MethodChatPrompt       = "chat.prompt"
	MethodChatReady        = "chat.ready"
	MethodChatSend         = "chat.send"
	MethodChatModel        = "chat.model"
	MethodChatInterrupt    = "chat.interrupt"
	MethodChatSendNow      = "chat.sendNow"
	MethodChatWithdraw     = "chat.withdraw"
	MethodChatKeys         = "chat.keys"
	MethodChatFill         = "chat.fill"
	MethodChatCommands     = "chat.commands"
	MethodChatFiles        = "chat.files"
	MethodShellRun         = "shell.run"
	MethodShellCancel      = "shell.cancel"
	MethodShellComplete    = "shell.complete"
	MethodShellForward     = "shell.forward"
	NotifyShellJob         = "shell.job"
	MethodChatModels       = "chat.models"
	NotifyChatRows         = "chat.rows"
	MethodPortsSubscribe   = "ports.subscribe"
	MethodTmuxSubscribe    = "tmux.subscribe"
	MethodTmuxNewSession   = "tmux.newSession"
	MethodTmuxKillSession  = "tmux.killSession"
	MethodTmuxRename       = "tmux.renameSession"
	MethodTmuxSearch       = "tmux.search"
	MethodPathResolve      = "path.resolve"
	MethodSessionsList     = "sessions.list"
	MethodGitChanges       = "git.changes"
	MethodGitFileVersions  = "git.fileVersions"
	MethodFSWatch          = "fs.watch"
	MethodFSUnwatch        = "fs.unwatch"
	MethodSecretStore      = "secret.store"
	MethodSecretDelete     = "secret.delete"
	MethodSecretList       = "secret.list"
	MethodSecretEnvInspect = "secret.envInspect"
	MethodSecretEnvWrite   = "secret.envWrite"
	NotifyPortsChanged     = "ports.changed"
	NotifyTmuxChanged      = "tmux.changed"
	NotifyFSChanged        = "fs.changed"
	MethodPresetsSet       = "presets.set"
	MethodTmuxLastInput    = "tmux.lastInput"
	MethodTmuxNoteInput    = "tmux.noteInput"
	MethodSpawnsAccept     = "spawns.accept"
	MethodSpawnsStop       = "spawns.stop"
	MethodSpawnsAnswer     = "spawns.answer"
	MethodSpawnsOffer      = "spawns.offer"
	MethodSpawnsWait       = "spawns.wait"
	MethodSpawnsDecide     = "spawns.decide"
	NotifySpawnsPending    = "spawns.pending"
	NotifySpawnsEnded      = "spawns.ended"
	NotifySpawnsState      = "spawns.state"
)

// ChannelBMethods are the methods of §6.3, in its order: serve answers
// those it does not implement with unsupported rather than
// method_not_found.
var ChannelBMethods = []string{
	MethodPortsSubscribe, MethodTmuxSubscribe, MethodTmuxNewSession, MethodTmuxKillSession,
	MethodTmuxRename, MethodTmuxSearch, MethodPathResolve, MethodSessionsList, MethodGitChanges, MethodGitFileVersions, MethodGitWorktrees, MethodGitIgnored, MethodGitLog, MethodGitRefs, MethodGitRun, MethodGitCancel,
	MethodFSWatch, MethodFSUnwatch, MethodFSRun, MethodFSCancel, MethodSecretStore, MethodSecretDelete, MethodSecretList, MethodSecretEnvInspect, MethodSecretEnvWrite,
	MethodAgentCheckCwd, MethodAgentLaunch,
	MethodChatSubscribe, MethodChatUnsubscribe, MethodChatHistory, MethodChatPrompt, MethodChatReady,
	MethodChatSend, MethodChatInterrupt, MethodChatSendNow, MethodChatWithdraw, MethodChatKeys, MethodChatFill, MethodChatCommands, MethodChatFiles,
	MethodShellRun, MethodShellCancel, MethodShellComplete, MethodShellForward,
	MethodChatModel, MethodChatModels, MethodChatImage,
	MethodChatTurnChanges, MethodChatTurnFile, MethodUsageRead, MethodUsageProbe,
	MethodTurnsSubscribe, MethodTurnsUnsubscribe,
	MethodSubagentsSubscribe, MethodSubagentsUnsubscribe,
	MethodSwarmSubscribe, MethodSwarmUnsubscribe, MethodSwarmHistory,
	MethodLaunchSet, MethodLaunchGet, MethodLaunchStart,
	MethodAgentModels, MethodChatSearch, MethodSessionsSearch,
	MethodPresetsSet, MethodTmuxLastInput, MethodTmuxNoteInput,
	MethodSpawnsAccept, MethodSpawnsStop, MethodSpawnsAnswer,
	MethodSpawnsOffer, MethodSpawnsWait, MethodSpawnsDecide,
	MethodStatsSubscribe, MethodStatsUnsubscribe, MethodStatsSummary,
}

// The serve command line (§6.1, §7.1): ServeCommand ServeStdio, and
// ServeTmuxSocket <path> where the terminal attaches through another tmux
// socket than the default.
const (
	ServeCommand    = "serve"
	ServeStdio      = "--stdio"
	ServeTmuxSocket = "--tmux-socket"
	ServeStats      = "--stats"
)

// Limits of channel B's params (§6.5, §6.7).
const (
	DefaultTmuxIntervalMs = 2000
	MinTmuxIntervalMs     = 500
	MaxTmuxIntervalMs     = 10000
	MaxSessionNameLen     = 64
)

// SessionPrefix starts the names of the sessions Phroura makes,
// ph-<project>-<n> (ADR-0002). Others are external (DESIGN §9.13).
const SessionPrefix = "ph-"

// ServeHelloParams are the params of channel B's hello (§6.2), which the
// terminal sends.
type ServeHelloParams struct {
	Protocol int    `json:"protocol"`
	Terminal string `json:"terminal"`
}

// ServeHelloResult is the result of channel B's hello: what serve knows of
// the server.
type ServeHelloResult struct {
	Protocol int    `json:"protocol"`
	Helper   string `json:"helper"`
	User     string `json:"user"`
	UID      int    `json:"uid"`
	Home     string `json:"home"`
	Hostname string `json:"hostname"`
	Arch     string `json:"arch"`
	ShmDir   string `json:"shmDir"`
	Tmux     Tool   `json:"tmux"`
	Git      Tool   `json:"git"`
}

// Tool is an optional program on the server (AGENTS.md invariant 7).
type Tool struct {
	Available bool   `json:"available"`
	Version   string `json:"version,omitempty"`
}

// TmuxSubscribeParams are the params of tmux.subscribe (§6.5).
type TmuxSubscribeParams struct {
	IntervalMs int `json:"intervalMs,omitempty"`
}

// Validate checks the params, returning a *Error with CodeInvalidParams.
func (p *TmuxSubscribeParams) Validate() *Error {
	if p.IntervalMs != 0 && (p.IntervalMs < MinTmuxIntervalMs || p.IntervalMs > MaxTmuxIntervalMs) {
		return Errorf(CodeInvalidParams, "intervalMs must be %d-%d", MinTmuxIntervalMs, MaxTmuxIntervalMs)
	}
	return nil
}

// Interval returns IntervalMs, DefaultTmuxIntervalMs when unset.
func (p *TmuxSubscribeParams) Interval() int {
	if p.IntervalMs == 0 {
		return DefaultTmuxIntervalMs
	}
	return p.IntervalMs
}

// TmuxSnapshot is the result of tmux.subscribe and the params of
// tmux.changed: every session, sorted by name. Sessions is never null on
// the wire.
type TmuxSnapshot struct {
	// Socket is the tmux server's socket path, as $TMUX names it in its
	// panes: a call's origin.tmux.socket must match it for its pane to
	// name a pane of this snapshot. "" while no server runs.
	Socket   string        `json:"socket,omitempty"`
	Sessions []TmuxSession `json:"sessions"`
}

// TmuxSession is one tmux session (§6.5). Its names and commands come
// from tmux and processes on the server: untrusted text.
type TmuxSession struct {
	Name     string       `json:"name"`
	ID       string       `json:"id"`
	Path     string       `json:"path"`    // session_path
	Created  string       `json:"created"` // RFC 3339, UTC
	Attached int          `json:"attached"`
	Windows  []TmuxWindow `json:"windows"` // never null on the wire
	// Spawn is set on a session agent.launch made (ADR-0016).
	Spawn *TmuxSpawn `json:"spawn,omitempty"`
	// Unclaimed counts unread current delegation rounds whose child sessions are gone.
	Unclaimed int `json:"unclaimed,omitempty"`
	// Role is RoleCoordinator on a coordinator session (§6.5, ADR-0130); a
	// client ignores a value it does not know.
	Role string `json:"role,omitempty"`
}

// TmuxWindow is a window of a session.
type TmuxWindow struct {
	ID     string     `json:"id"`
	Name   string     `json:"name"`
	Active bool       `json:"active"`
	Panes  []TmuxPane `json:"panes"` // never null on the wire
}

// TmuxPane is a pane of a window.
type TmuxPane struct {
	ID      string     `json:"id"`
	PID     int        `json:"pid"`
	CWD     string     `json:"cwd"`
	Command string     `json:"command"`
	Agent   *PaneAgent `json:"agent"`
	Active  bool       `json:"active"`
}

// PaneAgent is the coding agent nearest a pane's process among its
// descendants (§6.5).
type PaneAgent struct {
	Kind string `json:"kind"` // AgentClaude, AgentCodex, AgentGemini or AgentOther
	PID  int    `json:"pid"`
	// State is what the agent's own record says it is doing (§6.5, ADR-0034):
	// StateIdle, StateRunning or StateWaiting, and "" for an agent that keeps no
	// such record, or whose record can't be read. SessionID and TranscriptPath
	// are the conversation that record names, each "" when it tells none.
	State string `json:"state,omitempty"`
	// Waiting describes the prompt only while State is StateWaiting (§6.5).
	Waiting        string `json:"waiting,omitempty"`
	SessionID      string `json:"sessionId,omitempty"`
	TranscriptPath string `json:"transcriptPath,omitempty"`
	// Steer says whether this process takes chat.send while running (§6.5,
	// ADR-0098): SteerReady, SteerRestart or SteerSetup; "" for kinds without ChatSteer.
	Steer string `json:"steer,omitempty"`
	// Blocked are agy's subagents waiting for approval, while Waiting is
	// AgentWaitingSubagent (§6.5, ADR-0110): text read off the screen.
	Blocked []PaneBlocked `json:"blocked,omitempty"`
}

// PaneBlocked is one subagent waiting for the user's approval, as agy's screen
// shows it: its type and role, the tool and what it would run.
type PaneBlocked struct {
	Type   string `json:"type"`
	Role   string `json:"role,omitempty"`
	Tool   string `json:"tool"`
	Detail string `json:"detail,omitempty"`
}

// Limits of PaneAgent.Blocked (§6.5).
const (
	MaxPaneBlocked            = 16
	MaxPaneBlockedBytes       = 128
	MaxPaneBlockedDetailBytes = 256
)

// NormalizedBlocked keeps of what was read off a screen what §6.5 allows: an
// item without a type or a tool goes, a text too long is cut.
func NormalizedBlocked(items []PaneBlocked) []PaneBlocked {
	var out []PaneBlocked
	for _, b := range items {
		b.Type, b.Role, b.Tool = chatAgentText(b.Type, MaxPaneBlockedBytes), chatAgentText(b.Role, MaxPaneBlockedBytes), chatAgentText(b.Tool, MaxPaneBlockedBytes)
		b.Detail = chatAgentText(b.Detail, MaxPaneBlockedDetailBytes)
		if b.Type == "" || b.Tool == "" {
			continue
		}
		if out = append(out, b); len(out) == MaxPaneBlocked {
			break
		}
	}
	return out
}

// TmuxNewSessionParams are the params of tmux.newSession (§6.5).
type TmuxNewSessionParams struct {
	Name    string            `json:"name"`
	CWD     string            `json:"cwd"`
	Command []string          `json:"command,omitempty"`
	Input   string            `json:"input,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
	Options map[string]string `json:"options,omitempty"`
	Cols    int               `json:"cols,omitempty"`
	Rows    int               `json:"rows,omitempty"`
}

// MaxTmuxWindowSize bounds Cols and Rows: tmux refuses 0 and much larger
// sizes, and quietly makes 10001 into 10000.
const MaxTmuxWindowSize = 10000

var envKey = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// Validate checks the params as serve must (§6.5), returning a *Error
// with CodeInvalidParams. It does not look at the server: a cwd that does
// not exist is serve's not_found.
func (p *TmuxNewSessionParams) Validate() *Error {
	if !ValidNewSessionName(p.Name) {
		return Errorf(CodeInvalidParams, "name must be 1-%d characters without '.', ':', '$', '\\', spaces or control characters", MaxSessionNameLen)
	}
	if !path.IsAbs(p.CWD) && !strings.HasPrefix(p.CWD, "~/") && p.CWD != "~" {
		return Errorf(CodeInvalidParams, "cwd must be an absolute path or start with ~/")
	}
	if strings.ContainsRune(p.CWD, 0) {
		return Errorf(CodeInvalidParams, "cwd holds a NUL")
	}
	if len(p.Command) > 0 && p.Input != "" {
		return Errorf(CodeInvalidParams, "command and input are mutually exclusive")
	}
	for _, a := range p.Command {
		if strings.ContainsRune(a, 0) {
			return Errorf(CodeInvalidParams, "command holds a NUL")
		}
	}
	if p.Input != "" && !ValidInputLine(p.Input) {
		return Errorf(CodeInvalidParams, "input must be one line without control characters")
	}
	for k, v := range p.Env {
		if !envKey.MatchString(k) || strings.ContainsRune(v, 0) {
			return Errorf(CodeInvalidParams, "env holds an invalid variable")
		}
	}
	for k, v := range p.Options {
		if !optionName.MatchString(k) || hasControl(v) {
			return Errorf(CodeInvalidParams, "options hold an invalid option")
		}
	}
	if p.Cols < 0 || p.Cols > MaxTmuxWindowSize || p.Rows < 0 || p.Rows > MaxTmuxWindowSize {
		return Errorf(CodeInvalidParams, "cols and rows must be 1-%d", MaxTmuxWindowSize)
	}
	return nil
}

// optionName is what a tmux option's name may be: its own options are
// lowercase words joined by "-", user options start with "@".
var optionName = regexp.MustCompile(`^@?[a-z][a-z0-9-]{0,63}$`)

// Validate checks the params as serve must (§6.5): a name tmux could not
// have given a session, as one with '.' or ':', which a target would read
// as a window or a pane, is refused with CodeInvalidParams. Names of
// sessions Phroura did not make may hold spaces.
func (p *TmuxKillSessionParams) Validate() *Error {
	if !validTarget(p.Name) {
		return Errorf(CodeInvalidParams, "name must be a tmux session's name")
	}
	if (p.ID == "") != (p.Created == "") || p.ID != "" && !ValidTmuxSessionID(p.ID) {
		return Errorf(CodeInvalidParams, "id and created must name a session together")
	}
	return nil
}

// validTarget reports whether name may name an existing session in a
// target: one tmux could have given a session, without what a target reads
// as a window or a pane.
func validTarget(name string) bool {
	return name != "" && utf8.RuneCountInString(name) <= 256 && !strings.ContainsAny(name, ".:") && !hasControl(name)
}

// TmuxRenameParams are the params of tmux.renameSession.
type TmuxRenameParams struct {
	Name    string `json:"name"`
	NewName string `json:"newName"`
}

// Validate checks the params as serve must (§6.5): Name as killSession's,
// NewName as newSession's.
func (p *TmuxRenameParams) Validate() *Error {
	if !validTarget(p.Name) {
		return Errorf(CodeInvalidParams, "name must be a tmux session's name")
	}
	if !ValidNewSessionName(p.NewName) {
		return Errorf(CodeInvalidParams, "newName must be 1-%d characters without '.', ':', '$', '\\', spaces or control characters", MaxSessionNameLen)
	}
	return nil
}

// TmuxRenameResult is the result of tmux.renameSession.
type TmuxRenameResult struct {
	Name string `json:"name"`
}

// The actions of tmux.search (§6.5).
const (
	TmuxSearchFind     = "find"
	TmuxSearchNext     = "next"
	TmuxSearchPrevious = "previous"
	TmuxSearchEnd      = "end"
)

// MaxTmuxSearchText bounds what tmux.search looks for, in characters.
const MaxTmuxSearchText = 256

// TmuxSearchParams are the params of tmux.search (§6.5). Text belongs to
// TmuxSearchFind alone.
type TmuxSearchParams struct {
	Session string `json:"session"`
	Action  string `json:"action"`
	Text    string `json:"text,omitempty"`
}

// Validate checks the params as serve must (§6.5): Session as killSession's
// name, Text a literal line for TmuxSearchFind.
func (p *TmuxSearchParams) Validate() *Error {
	if !validTarget(p.Session) {
		return Errorf(CodeInvalidParams, "session must be a tmux session's name")
	}
	switch p.Action {
	case TmuxSearchFind:
		if !validSearchText(p.Text) {
			return Errorf(CodeInvalidParams, "text must be 1-%d characters without control characters", MaxTmuxSearchText)
		}
	case TmuxSearchNext, TmuxSearchPrevious, TmuxSearchEnd:
	default:
		return Errorf(CodeInvalidParams, "action must be find, next, previous or end")
	}
	return nil
}

func validSearchText(text string) bool {
	// U+2028 and U+2029 are neither control nor format characters.
	return text != "" && utf8.RuneCountInString(text) <= MaxTmuxSearchText && !hasControl(text) &&
		!strings.ContainsRune(text, 0x2028) && !strings.ContainsRune(text, 0x2029)
}

// TmuxSearchResult is the result of tmux.search (§6.5).
type TmuxSearchResult struct {
	// Active: the pane is in copy-mode now.
	Active bool `json:"active"`
	// Found: the cursor is on a match.
	Found bool `json:"found"`
	// Total counts the matches in the pane's history as of the last find.
	Total int `json:"total"`
	// Selected is the cursor's match among them, 1 the newest; 0 when it
	// cannot be told.
	Selected int `json:"selected"`
}

// TmuxNewSessionResult is the result of tmux.newSession.
type TmuxNewSessionResult struct {
	Name string `json:"name"`
}

// TmuxKillSessionParams are the params of tmux.killSession.
type TmuxKillSessionParams struct {
	Name string `json:"name"`
	// ID and Created, from a snapshot, close that session whatever holds the
	// name now. They come together.
	ID      string `json:"id,omitempty"`
	Created string `json:"created,omitempty"`
}

// ValidSessionName reports whether name may name a session Phroura makes
// (§6.5): 1 to MaxSessionNameLen characters, none of them '.', ':' (tmux
// forbids them), a space or a control character.
func ValidSessionName(name string) bool {
	if name == "" || !utf8.ValidString(name) || utf8.RuneCountInString(name) > MaxSessionNameLen {
		return false
	}
	for _, r := range name {
		if !sessionNameRune(r) {
			return false
		}
	}
	return true
}

// sessionNameRune reports whether r may stand in a session's name.
func sessionNameRune(r rune) bool {
	return r != '.' && r != ':' && !unicode.IsSpace(r) && !unicode.IsControl(r) && !isFormat(r) && r != utf8.RuneError
}

// ValidNewSessionName checks names tmux is about to store (tmux.newSession,
// tmux.renameSession in §6.5 and agent.launch in §6.12), while
// ValidSessionName also accepts existing names containing '$' or '\'.
// All tmux versions store '\' doubled, and versions before 3.5 store '$'
// as '\$', so using either in a new name would break later lookups.
func ValidNewSessionName(name string) bool {
	return ValidSessionName(name) && !strings.ContainsAny(name, "$\\")
}

// ValidInputLine reports whether s may be tmux.newSession's input: valid
// UTF-8 on one line, without control characters.
func ValidInputLine(s string) bool { return !hasControl(s) }

var agentSessionID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

// ValidAgentSessionID reports whether id may stand for {id} in a resume
// command, which runs in a shell (§6.7). Both ends check it: serve skips
// records whose ID does not match, and the terminal checks again before
// it builds a command, hooks' agent.sessionId included.
func ValidAgentSessionID(id string) bool { return agentSessionID.MatchString(id) }

// hasControl reports whether s is not valid UTF-8 or holds a control or
// format character (the bidi controls among them), or U+FFFD: decoding
// JSON puts it in place of bytes that were not UTF-8, so a request that
// held them does not pass as the text it became.
func hasControl(s string) bool {
	if !utf8.ValidString(s) {
		return true
	}
	for _, r := range s {
		if unicode.IsControl(r) || isFormat(r) || r == utf8.RuneError {
			return true
		}
	}
	return false
}

// isFormat reports whether r is a format character (Cf): bidi controls,
// zero-width joiners and the like.
func isFormat(r rune) bool { return unicode.Is(unicode.Cf, r) }
