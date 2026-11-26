package proto

import (
	"net/netip"
	"net/url"
	"strings"
	"unicode/utf8"
)

// Methods and notifications of channel A (§5).
const (
	MethodHello           = "hello"
	MethodPing            = "ping"
	MethodPreviewOpen     = "preview.open"
	MethodRequestWait     = "request.wait"
	MethodRequestCancel   = "request.cancel"
	MethodAgentSpawnOffer = "agent.spawnOffer"
	RequestConfirm        = "confirm"
	RequestInput          = "input"
	NotifyRequestPending  = "request.pending"
	NotifyRequestOffered  = "request.offered"
)

// Paths on the server, relative to the home directory (§2, §5.1).
const (
	// Helper installation paths (protocol §2).
	BinDir     = ".phroura/bin"
	HelperName = "phroura"
	RunDir     = ".phroura/run"
	// UploadsDir holds file.pick's uploads by the terminal's local date,
	// in directories named as 20261103 (§2, §5.5 file.pick).
	UploadsDir = ".phroura/uploads"
	// ShotsDir holds preview.screenshot's captures without an out (§2,
	// §5.5 preview.screenshot).
	ShotsDir   = ".phroura/shots"
	SocketName = "phroura.sock"
	TokenName  = "token"
	// SocketEnv names the socket in place of $HOME/.phroura/run/phroura.sock;
	// the token is the file TokenName next to it.
	SocketEnv = "PHROURA_SOCK"
)

// HelloParams are the params of channel A's hello (§5.2): the first
// message on every connection.
type HelloParams struct {
	Protocol int    `json:"protocol"`
	Helper   string `json:"helper"`
	Token    string `json:"token"`
	Origin   Origin `json:"origin"`
}

// Origin is where a call comes from, as the helper sees its environment
// (§5.2). Fields that are null on the wire are nil pointers.
type Origin struct {
	PID   int          `json:"pid"`
	CWD   string       `json:"cwd"`
	Tmux  *TmuxOrigin  `json:"tmux"`
	Tab   *string      `json:"tab"`
	Agent *AgentOrigin `json:"agent"`
	Via   string       `json:"via"` // ViaCLI, ViaHook or ViaOffer
}

// Values of Origin.Via.
const (
	ViaCLI   = "cli"
	ViaHook  = "hook"
	ViaOffer = "offer"
)

// TmuxOrigin is the tmux pane a call comes from.
type TmuxOrigin struct {
	Pane   string `json:"pane"`   // $TMUX_PANE
	Socket string `json:"socket"` // $TMUX up to its first comma
}

// AgentOrigin is the coding agent found among the helper's ancestors.
type AgentOrigin struct {
	Kind string `json:"kind"` // AgentClaude, AgentCodex, AgentGemini or AgentOther
	Name string `json:"name"` // the process name matched
	PID  int    `json:"pid"`
	CWD  string `json:"cwd"`
}

// HelloResult is the result of channel A's hello.
type HelloResult struct {
	Protocol int          `json:"protocol"`
	Terminal string       `json:"terminal"`
	Methods  []string     `json:"methods"`
	Session  *SessionInfo `json:"session"`
}

// SessionInfo is the session the terminal found for a call's origin.
type SessionInfo struct {
	Name    string  `json:"name"`
	Tab     *string `json:"tab"`
	Visible bool    `json:"visible"`
}

// PingResult is the result of ping.
type PingResult struct {
	Time string `json:"time"` // RFC 3339, UTC
}

// PreviewOpenParams are the params of preview.open (§5.5).
type PreviewOpenParams struct {
	URL      string `json:"url"`
	Title    string `json:"title,omitempty"`
	Reload   *bool  `json:"reload,omitempty"` // true when nil
	Wait     int    `json:"wait,omitempty"`
	PortWait int    `json:"portWait,omitempty"`
}

// Limits of preview.open's params.
const (
	MaxTitleLen = 40
	MaxWait     = 600
	MaxPortWait = 300
)

// Validate checks the params as the terminal must (§5.5), returning a
// *Error with CodeInvalidParams, and the parsed URL.
func (p *PreviewOpenParams) Validate() (*url.URL, *Error) {
	if p.URL == "" {
		return nil, Errorf(CodeInvalidParams, "url is required")
	}
	u, err := url.Parse(p.URL)
	if err != nil {
		return nil, Errorf(CodeInvalidParams, "url does not parse")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, Errorf(CodeInvalidParams, "url scheme must be http or https")
	}
	if u.Hostname() == "" {
		return nil, Errorf(CodeInvalidParams, "url has no host")
	}
	if utf8.RuneCountInString(p.Title) > MaxTitleLen {
		return nil, Errorf(CodeInvalidParams, "title is longer than %d characters", MaxTitleLen)
	}
	if p.Wait < 0 || p.Wait > MaxWait {
		return nil, Errorf(CodeInvalidParams, "wait must be 0-%d", MaxWait)
	}
	if p.PortWait < 0 || p.PortWait > MaxPortWait {
		return nil, Errorf(CodeInvalidParams, "portWait must be 0-%d", MaxPortWait)
	}
	return u, nil
}

// ReloadOrDefault returns Reload, true when unset.
func (p *PreviewOpenParams) ReloadOrDefault() bool { return p.Reload == nil || *p.Reload }

// PreviewOpenResult is the result of preview.open.
type PreviewOpenResult struct {
	PreviewID string      `json:"previewId"`
	LocalURL  string      `json:"localUrl"`
	Tunnel    *TunnelInfo `json:"tunnel"`
	Warnings  []string    `json:"warnings"` // never null on the wire
}

// TunnelInfo describes the tunnel a preview goes through.
type TunnelInfo struct {
	ID         string `json:"id"`
	RemotePort int    `json:"remotePort"`
	LocalPort  int    `json:"localPort"`
	Created    bool   `json:"created"`
}

// RequestPendingParams are the params of the request.pending notification
// (§5.4).
type RequestPendingParams struct {
	RequestID string `json:"requestId"`
	Kind      string `json:"kind"` // "confirm" or "input"
	Method    string `json:"method"`
}

// PendingResult is the result of a request still waiting for the user
// (§5.4). Decode a result into it first: Pending tells whether it is one.
type PendingResult struct {
	Pending   bool   `json:"pending"`
	RequestID string `json:"requestId"`
}

// IsLoopbackHost reports whether host is a loopback address as §5.5 defines
// it: localhost, 127.0.0.0/8, ::1, 0.0.0.0 and ::. host is a URL's
// Hostname, without brackets.
func IsLoopbackHost(host string) bool {
	if strings.TrimSuffix(strings.ToLower(host), ".") == "localhost" {
		return true
	}
	ip, err := netip.ParseAddr(host)
	if err != nil || ip.Is4In6() || ip.Zone() != "" {
		return false
	}
	return ip.IsLoopback() || ip.IsUnspecified()
}

// MethodSessionStatus reports the state of the agent in the caller's
// session (§5.5).
const MethodSessionStatus = "session.status"

// Values of SessionStatusParams.State.
const (
	StateRunning = "running"
	StateWaiting = "waiting"
	StateIdle    = "idle"
	StateEnded   = "ended"
	StateError   = "error"
)

// MaxStatusMessageLen bounds session.status's message, in runes.
const MaxStatusMessageLen = 200

// SessionStatusParams are the params of session.status (§5.5). Every
// field is the agent's to claim: the terminal shows them as untrusted text
// and checks an agent session ID again before it resumes one.
type SessionStatusParams struct {
	State   string       `json:"state"`
	Message string       `json:"message,omitempty"`
	Agent   *StatusAgent `json:"agent,omitempty"`
	// TurnEnd marks an idle that ends an agent turn (protocol §5.5), so the
	// terminal needs no per-agent rule to tell a finished turn.
	TurnEnd bool `json:"turnEnd,omitempty"`
	// Background is what the agent left running behind the turn that ended
	// (ADR-0044), nil for nothing: only with TurnEnd.
	Background *StatusBackground `json:"background,omitempty"`
	// End says how a turn that ended in no reply ended (§5.5): StatusEndInterrupted,
	// StatusEndError or StatusEndParked, "" for one that ended as turns do. Only
	// with TurnEnd.
	End string `json:"end,omitempty"`
}

// The ends of a turn that ended in no reply (§5.5): the user cancelled it, it
// stopped short, on an error or a limit, or the agent parked to wait for what it
// left in the background to wake it (ADR-0127).
const (
	StatusEndInterrupted = "interrupted"
	StatusEndError       = "error"
	StatusEndParked      = "parked"
)

// MaxStatusBackground is the most a count of a status's background says.
const MaxStatusBackground = 999

// StatusBackground counts what an agent left running behind a turn that ended
// (§5.5): its own subagents, its workflows, and whatever else it calls a
// background task.
type StatusBackground struct {
	Subagents int `json:"subagents,omitempty"`
	Workflows int `json:"workflows,omitempty"`
	Other     int `json:"other,omitempty"`
}

// Total is how many there are in all.
func (b *StatusBackground) Total() int {
	if b == nil {
		return 0
	}
	return b.Subagents + b.Workflows + b.Other
}

// StatusAgent is the agent session a session.status is about, as a hook
// knows it.
type StatusAgent struct {
	Kind           string `json:"kind"`
	SessionID      string `json:"sessionId,omitempty"`
	TranscriptPath string `json:"transcriptPath,omitempty"`
	CWD            string `json:"cwd,omitempty"`
	// Model is the model the agent session started on, as the hook says it:
	// only a Claude session's start tells it.
	Model string `json:"model,omitempty"`
}

// ValidStatusModel reports whether s can be a status's agent.model (§5.5).
func ValidStatusModel(s string) bool {
	return s != "" && len(s) <= MaxChatModelIDBytes && !hasControl(s)
}

// Validate checks the params as the terminal must (§5.5). An agent
// session ID that is not one (ValidAgentSessionID) is not refused here:
// whoever uses it checks it.
func (p *SessionStatusParams) Validate() *Error {
	switch p.State {
	case StateRunning, StateWaiting, StateIdle, StateEnded, StateError:
	default:
		return Errorf(CodeInvalidParams, "state must be running, waiting, idle, ended or error")
	}
	if p.TurnEnd && p.State != StateIdle {
		return Errorf(CodeInvalidParams, "turnEnd requires state idle")
	}
	switch p.End {
	case "":
	case StatusEndInterrupted, StatusEndError, StatusEndParked:
		if !p.TurnEnd {
			return Errorf(CodeInvalidParams, "end requires turnEnd")
		}
	default:
		return Errorf(CodeInvalidParams, "end must be interrupted, error or parked")
	}
	if b := p.Background; b != nil {
		if !p.TurnEnd {
			return Errorf(CodeInvalidParams, "background requires turnEnd")
		}
		for _, n := range []int{b.Subagents, b.Workflows, b.Other} {
			if n < 0 || n > MaxStatusBackground {
				return Errorf(CodeInvalidParams, "background counts must be 0-%d", MaxStatusBackground)
			}
		}
	}
	if utf8.RuneCountInString(p.Message) > MaxStatusMessageLen || !utf8.ValidString(p.Message) {
		return Errorf(CodeInvalidParams, "message is longer than %d characters", MaxStatusMessageLen)
	}
	if a := p.Agent; a != nil {
		if !KnownAgent(a.Kind) && a.Kind != AgentOther {
			return Errorf(CodeInvalidParams, "unknown agent kind")
		}
		for _, s := range []string{a.SessionID, a.TranscriptPath, a.CWD} {
			if len(s) > 4096 || hasControl(s) || !utf8.ValidString(s) {
				return Errorf(CodeInvalidParams, "agent fields must be short text without control characters")
			}
		}
		if a.Model != "" && !ValidStatusModel(a.Model) {
			return Errorf(CodeInvalidParams, "agent model must be a short model ID")
		}
		for _, s := range []string{a.TranscriptPath, a.CWD} {
			if s != "" && !strings.HasPrefix(s, "/") {
				return Errorf(CodeInvalidParams, "agent paths must be absolute")
			}
		}
	}
	return nil
}

// MethodAgentModel reports the model settings the agent is on now, as phroura
// statusline reads them from Claude's status line input (§5.5, ADR-0037).
const MethodAgentModel = "agent.model"

// AgentModelParams are the params of agent.model (§5.5).
type AgentModelParams struct {
	Agent ModelAgent `json:"agent"`
	Model ChatModel  `json:"model"`
}

// ModelAgent is the agent session whose model settings agent.model tells.
type ModelAgent struct {
	Kind           string `json:"kind"`
	SessionID      string `json:"sessionId,omitempty"`
	TranscriptPath string `json:"transcriptPath"`
}

// Validate checks the params as the terminal must (§5.5): a known agent, its
// record's absolute path, and model settings of the chat.rows format (§6.13).
func (p *AgentModelParams) Validate() *Error {
	a := p.Agent
	if !KnownAgent(a.Kind) {
		return Errorf(CodeInvalidParams, "unknown agent kind")
	}
	if a.TranscriptPath == "" {
		return Errorf(CodeInvalidParams, "agent needs its transcriptPath")
	}
	status := SessionStatusParams{State: StateIdle, Agent: &StatusAgent{Kind: a.Kind, SessionID: a.SessionID, TranscriptPath: a.TranscriptPath}}
	if err := status.Validate(); err != nil {
		return err
	}
	if !p.Model.Valid() || p.Model.Ultracode != nil {
		return Errorf(CodeInvalidParams, "invalid agent model settings")
	}
	if p.Model.Effort != "" && !ValidAgentChatEffort(a.Kind, p.Model.Effort) {
		return Errorf(CodeInvalidParams, "effort is not one of the agent's levels")
	}
	if p.Model.Speed != "" && !ValidAgentChatSpeed(a.Kind, p.Model.Speed) {
		return Errorf(CodeInvalidParams, "speed is not one of the agent's settings")
	}
	return nil
}

// RequestWaitParams waits for an existing request (§5.5). Nil Timeout means 60.
type RequestWaitParams struct {
	RequestID string `json:"requestId,omitempty"`
	Timeout   *int   `json:"timeout,omitempty"`
}

func (p RequestWaitParams) Seconds() int {
	if p.Timeout == nil {
		return 60
	}
	return *p.Timeout
}

func (p RequestWaitParams) Validate() *Error {
	if p.Seconds() < 0 || p.Seconds() > MaxWait {
		return Errorf(CodeInvalidParams, "timeout must be 0-%d", MaxWait)
	}
	return nil
}

// RequestCancelParams cancels a request; an empty ID selects the origin's pending request.
type RequestCancelParams struct {
	RequestID string `json:"requestId,omitempty"`
}
