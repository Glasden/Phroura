package proto

import (
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

// Methods of ADR-0016: agent.spawn and agent.presets on channel A (§5.5),
// agent.checkCwd and agent.launch on channel B (§6.12).
const (
	MethodAgentSpawn    = "agent.spawn"
	MethodAgentPresets  = "agent.presets"
	MethodAgentCheckCwd = "agent.checkCwd"
	MethodAgentLaunch   = "agent.launch"
)

// Limits of agent.spawn (§5.3, §5.5). The prompt's is in UTF-8 bytes, since
// it comes from a single argument's limit, 131071 bytes, in tui mode.
const (
	MaxSpawnChildren    = 8
	MaxSpawnParamsBytes = 512 << 10
	MaxSpawnPromptBytes = 120 << 10
	MaxSpawnAlive       = 12
	MaxSpawnRunning     = 8
	MaxSpawnRate        = 16 // starts in a rolling minute
)

// MaxSpawnSystemBytes bounds agent.launch's system, as encoded for the agent
// (§6.12, ADR-0018). It goes into argv like tui mode's prompt.
const MaxSpawnSystemBytes = 64 << 10

// MaxSpawnLineBytes bounds the whole line typed into a child's shell (§6.12): a
// tty in canonical mode cuts a longer one, and the prefix still runs.
const MaxSpawnLineBytes = 4095

// MaxSpawnReplyBytes bounds a reply, on stdout and in join --json (§7.7).
const MaxSpawnReplyBytes = 256 << 10

// MaxSpawnResultBytes bounds what join reads of a result.md that an adapter
// interprets (§6.12). The limit on the reply applies to what it reads out of it.
const MaxSpawnResultBytes = 16 << 20

// Modes of a preset (ADR-0016).
const (
	SpawnModeExec = "exec"
	SpawnModeTUI  = "tui"
)

// DefaultSpawnPreset is the preset of a child that names none. SpawnExecPreset
// is every spawn-capable kind's built-in headless preset.
const (
	DefaultSpawnPreset = "default"
	SpawnExecPreset    = "exec"
)

// Values of the spawn field of a snapshot's session and of join (§6.12).
const (
	SpawnStateStarting    = "starting"
	SpawnStateRunning     = "running"
	SpawnStateWaiting     = "waiting"
	SpawnStateIdle        = "idle"
	SpawnStateExited      = "exited"
	SpawnStateInterrupted = "interrupted"
	SpawnStateClosed      = "closed"
	SpawnStateFailed      = "failed"
)

// Reasons of §6.12's table of outcomes and §7.7's exit codes. Running and
// Approval only exist in join's answer.
const (
	SpawnReasonNoSignal      = "no_signal"
	SpawnReasonLaunchFailed  = "launch_failed"
	SpawnReasonSuspended     = "suspended"
	SpawnReasonTurnFailed    = "turn_failed"
	SpawnReasonChildError    = "child_error"
	SpawnReasonChildExited   = "child_exited"
	SpawnReasonInterrupted   = "interrupted"
	SpawnReasonSessionClosed = "session_closed"
	SpawnReasonNoReply       = "no_reply"
	SpawnReasonRunning       = "running"
	SpawnReasonApproval      = "approval"
	SpawnReasonNotFound      = "not_found"
)

// Causes of agent.spawn's policy_denied (§5.3), and limits of its limit_reached.
const (
	SpawnCauseRecursion  = "recursion"
	SpawnCauseUnresolved = "unresolved"
	SpawnCauseOff        = "off"
	// SpawnCauseUnattended: no device is online to approve the batch (§5.9).
	SpawnCauseUnattended = "unattended"
	SpawnLimitAlive      = "alive"
	SpawnLimitRunning    = "running"
	SpawnLimitRate       = "rate"
)

// SpawnOffMessage is the message of cause off (§5.3). The reference skill and
// agents read it: it says the user turned the feature off, not that they
// refused this request.
const SpawnOffMessage = "sub-agents are turned off in the terminal's settings"

// The result directory ~/.phroura/spawn/<id>/ (§6.12), relative to the home.
const (
	SpawnDir        = ".phroura/spawn"
	SpawnMetaFile   = "meta.json"
	SpawnPromptFile = "prompt.md"
	SpawnSystemFile = "system.md"
	SpawnEventsFile = "events.ndjson"
	SpawnRepliesDir = "replies"
	SpawnResultFile = "result.md"
	SpawnExitFile   = "exit.json"
)

// The environment of a child's session (§6.12).
const (
	SpawnEnvID         = "PHROURA_SPAWN"
	SpawnEnvPromptFile = "PHROURA_PROMPT_FILE"
	SpawnEnvResultFile = "PHROURA_RESULT_FILE"
	SpawnEnvSystemFile = "PHROURA_SYSTEM_FILE"
)

// The tmux user options of a child's session (§6.5, §6.12).
const (
	SpawnOptionID     = "@phroura-spawn"
	SpawnOptionParent = "@phroura-parent"
	SpawnOptionName   = "@phroura-name"
	SpawnOptionPreset = "@phroura-preset"
)

// SpawnCommand is the helper's hidden command of the line typed into a
// child's shell (§6.12); it is not in help.
const SpawnCommand = "__spawn"

// SpawnPromptSource starts prompt.md, before the task; %s is the parent
// session's name. It labels, it does not protect (ADR-0016).
const SpawnPromptSource = "[phroura] This task was sent by the agent in session %s, not typed by the user here."

func spawnSystemInPrompt(kind string) bool {
	spec, ok := LookupAgent(kind)
	return ok && spec.SpawnSystemInPrompt
}

// SpawnSystemHead starts prompt.md of a kind with SpawnSystemInPrompt when
// agent.launch has a system and does not resume (ADR-0065): the system, then
// what prompt.md holds otherwise.
const SpawnSystemHead = "[phroura] Standing instructions for this whole conversation, from the user's preset:"

// SpawnPromptWithSystem is prompt.md's text for SpawnSystemHead's case; rest
// starts with SpawnPromptSource's line.
func SpawnPromptWithSystem(system, rest string) string {
	return SpawnSystemHead + "\n\n" + system + "\n\n" + rest
}

var (
	spawnID     = regexp.MustCompile(`^sp_[0-9a-f]{16,64}$`)
	spawnName   = regexp.MustCompile(`^[A-Za-z0-9._-]{1,32}$`)
	tmuxSession = regexp.MustCompile(`^\$[0-9]+$`)
)

// ValidSpawnID reports whether id may name a result directory (§6.12).
func ValidSpawnID(id string) bool { return spawnID.MatchString(id) }

// ValidSpawnName reports whether name may be a child's display name or a
// preset's name (§5.5): output is parsed by columns, and tmux escapes others.
func ValidSpawnName(name string) bool { return spawnName.MatchString(name) }

// ValidTmuxSessionID reports whether id looks like tmux's "$3".
func ValidTmuxSessionID(id string) bool { return tmuxSession.MatchString(id) }

// validSpawnPrompt checks what every mode can carry: the file holds it, and
// tui mode's argv cannot hold a NUL.
func validSpawnPrompt(prompt string) *Error {
	switch {
	case prompt == "":
		return Errorf(CodeInvalidParams, "prompt is required")
	case len(prompt) > MaxSpawnPromptBytes:
		return Errorf(CodeInvalidParams, "prompt must be at most %d bytes", MaxSpawnPromptBytes)
	case !utf8.ValidString(prompt), strings.ContainsRune(prompt, 0):
		return Errorf(CodeInvalidParams, "prompt must be UTF-8 without NUL")
	}
	return nil
}

// AgentSpawnChild is one child of agent.spawn. Preset "" is DefaultSpawnPreset.
type AgentSpawnChild struct {
	Kind   string `json:"kind"`
	Preset string `json:"preset,omitempty"`
	CWD    string `json:"cwd"`
	Name   string `json:"name,omitempty"`
	Resume string `json:"resume,omitempty"`
	Prompt string `json:"prompt"`
	// A delegation's round (§7.8); zero for a plain child, which has none of
	// the rest.
	Round  int      `json:"round,omitempty"`
	Prev   string   `json:"prev,omitempty"`
	MsgKey string   `json:"msgKey,omitempty"`
	Writes []string `json:"writes,omitempty"`
	Checks []string `json:"checks,omitempty"`
}

// PresetName returns Preset, DefaultSpawnPreset when unset.
func (c AgentSpawnChild) PresetName() string {
	if c.Preset == "" {
		return DefaultSpawnPreset
	}
	return c.Preset
}

// AgentSpawnParams are the params of agent.spawn (§5.5).
type AgentSpawnParams struct {
	Children []AgentSpawnChild `json:"children"`
	Wait     int               `json:"wait,omitempty"`
}

// Validate checks what the params alone can tell. A preset that does not
// exist and a cwd that does not exist are the handler's not_found; a name
// already taken under the parent is the handler's invalid_params.
func (p *AgentSpawnParams) Validate() *Error {
	if len(p.Children) == 0 || len(p.Children) > MaxSpawnChildren {
		return Errorf(CodeInvalidParams, "children must be 1-%d", MaxSpawnChildren)
	}
	if p.Wait < 0 || p.Wait > MaxWait {
		return Errorf(CodeInvalidParams, "wait must be 0-%d", MaxWait)
	}
	total := 0
	names := map[string]bool{}
	for i := range p.Children {
		c := &p.Children[i]
		switch {
		case !KnownAgent(c.Kind):
			return Errorf(CodeInvalidParams, "kind is not a registered agent")
		case c.Preset != "" && !ValidSpawnName(c.Preset):
			return Errorf(CodeInvalidParams, "preset is not a preset's name")
		case !validAbsolutePath(c.CWD):
			return Errorf(CodeInvalidParams, "cwd must be an absolute path without NUL")
		case c.Name != "" && !ValidSpawnName(c.Name):
			return Errorf(CodeInvalidParams, "name must match ^[A-Za-z0-9._-]{1,32}$")
		case c.Resume != "" && !ValidAgentSessionID(c.Resume):
			return Errorf(CodeInvalidParams, "resume is not an agent session's ID")
		case c.Round > 0 && !ValidDelegationName(c.Name):
			return Errorf(CodeInvalidParams, "a delegation needs a name that does not start with sp_")
		case c.Round > 1 && c.Resume == "":
			return Errorf(CodeInvalidParams, "a later round resumes the conversation")
		}
		if err := validDelegation(c.Round, c.Prev, c.MsgKey, c.Writes, c.Checks); err != nil {
			return err
		}
		if err := validSpawnPrompt(c.Prompt); err != nil {
			return err
		}
		if c.Name != "" {
			if names[c.Name] {
				return Errorf(CodeInvalidParams, "name is given twice")
			}
			names[c.Name] = true
		}
		total += len(c.Kind) + len(c.Preset) + len(c.CWD) + len(c.Name) + len(c.Resume) + len(c.Prompt) + len(c.Prev) + len(c.MsgKey)
		for _, s := range append(slices.Clone(c.Writes), c.Checks...) {
			total += len(s)
		}
	}
	if total > MaxSpawnParamsBytes {
		return Errorf(CodeInvalidParams, "children must be at most %d bytes", MaxSpawnParamsBytes)
	}
	return nil
}

// SpawnChildError is why one child of a batch did not start.
type SpawnChildError struct {
	Reason  string `json:"reason"`
	Message string `json:"message"`
}

// SpawnedChild is a child of agent.spawn's result: started, or else Name and
// Error only.
type SpawnedChild struct {
	ID      string           `json:"id,omitempty"`
	Session string           `json:"session,omitempty"`
	Name    string           `json:"name"`
	Mode    string           `json:"mode,omitempty"`
	Error   *SpawnChildError `json:"error,omitempty"`
	// The preset it was compiled from (§5.5): send compares them with the
	// previous round's meta.json.
	PresetFp string `json:"presetFp,omitempty"`
	Model    string `json:"model,omitempty"`
	Effort   string `json:"effort,omitempty"`
}

// AgentSpawnResult is the result of agent.spawn. Wait is the caller's way of
// waiting as a coordinator (§5.5): WaitBackground or WaitPoll.
type AgentSpawnResult struct {
	Children []SpawnedChild `json:"children"`
	Wait     string         `json:"wait,omitempty"`
}

// AgentPreset is a preset as agent.presets shows it: never its command.
// Level is the level in effect.
type AgentPreset struct {
	Name        string `json:"name"`
	Kind        string `json:"kind"`
	Mode        string `json:"mode"`
	Level       string `json:"level"`
	Description string `json:"description"`
}

// AgentPresetsResult is the result of agent.presets.
type AgentPresetsResult struct {
	Presets []AgentPreset `json:"presets"`
}

// AgentCheckCwdParams are the params of agent.checkCwd (§6.12). ParentCWD is
// the verified session's pane directory, not what an origin claims; "" when
// the terminal knows none, which answers SameRepo false.
type AgentCheckCwdParams struct {
	CWD       string `json:"cwd"`
	ParentCWD string `json:"parentCwd,omitempty"`
}

// Validate checks the params as serve must.
func (p *AgentCheckCwdParams) Validate() *Error {
	if !validAbsolutePath(p.CWD) {
		return Errorf(CodeInvalidParams, "cwd must be an absolute path without NUL")
	}
	if p.ParentCWD != "" && !validAbsolutePath(p.ParentCWD) {
		return Errorf(CodeInvalidParams, "parentCwd must be an absolute path without NUL")
	}
	return nil
}

// AgentCheckCwdResult is the result of agent.checkCwd: CWD is canonical.
type AgentCheckCwdResult struct {
	CWD      string   `json:"cwd"`
	SameRepo bool     `json:"sameRepo"`
	Worktree string   `json:"worktree,omitempty"`
	Repo     string   `json:"repo,omitempty"`
	Sessions []string `json:"sessions"`
}

// AgentLaunchParams are the params of agent.launch (§6.12). Input comes from
// the terminal's own settings, never from an agent.
type AgentLaunchParams struct {
	ID           string `json:"id"`
	Session      string `json:"session"`
	CWD          string `json:"cwd"`
	Kind         string `json:"kind"`
	Preset       string `json:"preset"`
	Mode         string `json:"mode"`
	Input        string `json:"input"`
	Prompt       string `json:"prompt"`
	System       string `json:"system,omitempty"`
	Parent       string `json:"parent"`
	ParentName   string `json:"parentName"`
	ParentSocket string `json:"parentSocket"`
	Resume       string `json:"resume,omitempty"`
	Name         string `json:"name"`
	Cols         int    `json:"cols,omitempty"`
	Rows         int    `json:"rows,omitempty"`
	// A delegation's round (§6.12, §7.8), written into meta.json as is.
	Round    int           `json:"round,omitempty"`
	Prev     string        `json:"prev,omitempty"`
	MsgKey   string        `json:"msgKey,omitempty"`
	Writes   []string      `json:"writes,omitempty"`
	Checks   []string      `json:"checks,omitempty"`
	PresetFp string        `json:"presetFp,omitempty"`
	Model    string        `json:"model,omitempty"`
	Effort   string        `json:"effort,omitempty"`
	Replace  *SpawnReplace `json:"replace,omitempty"`
}

// Validate checks the params as serve must. It does not look at the server:
// a cwd that does not exist is serve's not_found. An empty ParentSocket is
// allowed, for the snapshot of a server that has not told it yet.
func (p *AgentLaunchParams) Validate() *Error {
	switch {
	case !ValidSpawnID(p.ID):
		return Errorf(CodeInvalidParams, "id is not a child's ID")
	case !ValidNewSessionName(p.Session):
		return Errorf(CodeInvalidParams, "session must be 1-%d characters without '.', ':', '$', '\\', spaces or control characters", MaxSessionNameLen)
	case !validAbsolutePath(p.CWD):
		return Errorf(CodeInvalidParams, "cwd must be an absolute path without NUL")
	case !KnownAgent(p.Kind):
		return Errorf(CodeInvalidParams, "kind is not a registered agent")
	case !ValidSpawnName(p.Preset):
		return Errorf(CodeInvalidParams, "preset is not a preset's name")
	case p.Mode != SpawnModeExec && p.Mode != SpawnModeTUI:
		return Errorf(CodeInvalidParams, "mode must be exec or tui")
	case p.Input == "" || !ValidInputLine(p.Input):
		return Errorf(CodeInvalidParams, "input must be one line without control characters")
	case len(p.System) > MaxSpawnSystemBytes:
		return Errorf(CodeInvalidParams, "system must be at most %d bytes", MaxSpawnSystemBytes)
	case !utf8.ValidString(p.System), strings.ContainsRune(p.System, 0):
		return Errorf(CodeInvalidParams, "system must be UTF-8 without NUL")
	case p.System != "" && p.Resume == "" && spawnSystemInPrompt(p.Kind) && len(p.System)+len(p.Prompt) > MaxSpawnPromptBytes:
		// Both go in one argument, which Linux caps at 128 KiB.
		return Errorf(CodeInvalidParams, "system and prompt together must be at most %d bytes for this agent", MaxSpawnPromptBytes)
	case !ValidTmuxSessionID(p.Parent):
		return Errorf(CodeInvalidParams, "parent is not a tmux session's ID")
	case !validTarget(p.ParentName):
		return Errorf(CodeInvalidParams, "parentName must be a tmux session's name")
	case p.ParentSocket != "" && !validAbsolutePath(p.ParentSocket):
		return Errorf(CodeInvalidParams, "parentSocket must be an absolute path without NUL")
	case p.Resume != "" && !ValidAgentSessionID(p.Resume):
		return Errorf(CodeInvalidParams, "resume is not an agent session's ID")
	case !ValidSpawnName(p.Name):
		return Errorf(CodeInvalidParams, "name must match ^[A-Za-z0-9._-]{1,32}$")
	case p.Cols < 0 || p.Cols > MaxTmuxWindowSize || p.Rows < 0 || p.Rows > MaxTmuxWindowSize:
		return Errorf(CodeInvalidParams, "cols and rows must be 1-%d", MaxTmuxWindowSize)
	case p.Round == 0 && (p.PresetFp != "" || p.Model != "" || p.Effort != "" || p.Replace != nil):
		return Errorf(CodeInvalidParams, "delegation fields need round")
	case p.Round > 0 && !ValidDelegationName(p.Name):
		return Errorf(CodeInvalidParams, "a delegation needs a name that does not start with sp_")
	case p.PresetFp != "" && !ValidPresetFp(p.PresetFp):
		return Errorf(CodeInvalidParams, "presetFp must be 16 hex digits")
	case p.Model != "" && !ValidPresetModel(p.Model):
		return Errorf(CodeInvalidParams, "model is not a preset's model")
	case p.Effort != "" && !ValidPresetEffort(p.Effort):
		return Errorf(CodeInvalidParams, "effort is not a preset's effort")
	case p.Replace != nil && (!ValidTmuxSessionID(p.Replace.TmuxID) || !validRFC3339(p.Replace.Created) || p.Prev == ""):
		return Errorf(CodeInvalidParams, "replace needs a tmux session's ID and created time, and prev")
	}
	if err := validDelegation(p.Round, p.Prev, p.MsgKey, p.Writes, p.Checks); err != nil {
		return err
	}
	return validSpawnPrompt(p.Prompt)
}

// AgentLaunchResult is the result of agent.launch.
type AgentLaunchResult struct {
	ID      string `json:"id"`
	Session string `json:"session"`
	TmuxID  string `json:"tmuxId"`
	Created string `json:"created"`
}

// TmuxSpawn is the spawn field of a snapshot's session (§6.5): a session
// agent.launch made. ID, Parent and Name come from its tmux user options,
// State and Reason from §6.12's rules.
type TmuxSpawn struct {
	ID     string `json:"id"`
	Parent string `json:"parent"`
	Name   string `json:"name"`
	Preset string `json:"preset,omitempty"`
	State  string `json:"state"`
	Reason string `json:"reason,omitempty"`
	// A delegation's round, its verdict (§7.8) and whether its result may have
	// gone unread: no announced, no lease, 60 seconds after it ended.
	Round   int    `json:"round,omitempty"`
	Verdict string `json:"verdict,omitempty"`
	Unread  bool   `json:"unread,omitempty"`
}

// SpawnRunning reports whether state counts toward MaxSpawnRunning (§5.3).
func SpawnRunning(state string) bool {
	return state == SpawnStateStarting || state == SpawnStateRunning || state == SpawnStateWaiting
}

// SpawnMeta is meta.json (§6.12), written once by serve.
type SpawnMeta struct {
	ID           string `json:"id"`
	Kind         string `json:"kind"`
	Preset       string `json:"preset"`
	Mode         string `json:"mode"`
	Parent       string `json:"parent"`
	ParentSocket string `json:"parentSocket"`
	Resume       string `json:"resume,omitempty"`
	Name         string `json:"name"`
	Session      string `json:"session"`
	TmuxID       string `json:"tmuxId"`
	Socket       string `json:"socket"`
	Created      string `json:"created"`
	CWD          string `json:"cwd"`
	// ServerPid and ServerStart identify the tmux server the parent and the
	// child share (§6.12). Directories from before them have neither; ServerStart
	// is also empty when serve could not read it.
	ServerPid   int    `json:"serverPid,omitempty"`
	ServerStart string `json:"serverStart,omitempty"`
	// A delegation's round (§6.12, §7.8); absent for a plain child.
	Round    int      `json:"round,omitempty"`
	Prev     string   `json:"prev,omitempty"`
	MsgKey   string   `json:"msgKey,omitempty"`
	Writes   []string `json:"writes,omitempty"`
	Checks   []string `json:"checks,omitempty"`
	PresetFp string   `json:"presetFp,omitempty"`
	Model    string   `json:"model,omitempty"`
	Effort   string   `json:"effort,omitempty"`
}

// Values of SpawnEvent.Phase, Via and the Event of spawn/serve lines.
const (
	SpawnPhaseStart         = "start"
	SpawnPhaseInterrupt     = "interrupt"
	SpawnPhaseSubagentStart = "subagent_start"
	SpawnPhaseSubagentStop  = "subagent_stop"
	SpawnViaSpawn           = "spawn"
	SpawnViaHook            = "hook"
	SpawnViaServe           = "serve"
	SpawnEventStarted       = "started"
	SpawnEventExited        = "exited"
	SpawnEventState         = "state"
)

// MaxSpawnEventBytes bounds a line of events.ndjson (§6.12): shorter lines
// are atomic under O_APPEND.
const MaxSpawnEventBytes = 4 << 10

// SpawnEvent is a line of events.ndjson (§6.12). Fields a line has no use for
// are absent.
type SpawnEvent struct {
	E          string `json:"e"`
	At         string `json:"at"`
	Via        string `json:"via"`
	Event      string `json:"event"`
	Phase      string `json:"phase,omitempty"`
	Fallback   bool   `json:"fallback,omitempty"`
	State      string `json:"state,omitempty"`
	Reason     string `json:"reason,omitempty"`
	TurnEnd    bool   `json:"turnEnd,omitempty"`
	SessionID  string `json:"sessionId,omitempty"`
	TurnID     string `json:"turnId,omitempty"`
	AgentID    string `json:"agentId,omitempty"`
	Transcript string `json:"transcript,omitempty"`
	Reply      bool   `json:"reply,omitempty"`
	Truncated  bool   `json:"truncated,omitempty"`
	BgWork     bool   `json:"bgWork,omitempty"`
	Continues  bool   `json:"continues,omitempty"`
	Failed     bool   `json:"failed,omitempty"`
	Error      string `json:"error,omitempty"`
	// Of started: the shell, for §6.12's rules.
	Shell      int    `json:"shell,omitempty"`
	ShellStart string `json:"shellStart,omitempty"`
	PidNS      string `json:"pidns,omitempty"`
	// Of exited.
	Code      *int `json:"code,omitempty"`
	Suspended bool `json:"suspended,omitempty"`
}

// SpawnExit is exit.json (§6.12).
type SpawnExit struct {
	Code int    `json:"code"`
	At   string `json:"at"`
}

// SpawnJoinResult is what join --json prints (§7.7).
type SpawnJoinResult struct {
	ID             string `json:"id"`
	State          string `json:"state"`
	Session        string `json:"session"`
	AgentSessionID string `json:"agentSessionId"`
	Turn           int    `json:"turn"`
	Reply          string `json:"reply"`
	ReplyTruncated bool   `json:"replyTruncated"`
	Subagents      bool   `json:"subagents"`
	Background     bool   `json:"background"`
	Reason         string `json:"reason"`
}

// SpawnChildInfo is a row of children --json (§7.7).
type SpawnChildInfo struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Session string `json:"session"`
	Kind    string `json:"kind"`
	Mode    string `json:"mode"`
	State   string `json:"state"`
	Reason  string `json:"reason"`
	Parent  string `json:"parent"`
	Created string `json:"created"`
}

// SpawnChildrenResult is what children --json prints (§7.7).
type SpawnChildrenResult struct {
	Children []SpawnChildInfo `json:"children"`
}
