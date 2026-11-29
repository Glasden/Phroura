package proto

import (
	"encoding/json"
	"errors"
	"path"
	"regexp"
	"slices"
	"unicode"
	"unicode/utf8"
)

// Chat limits and row classifications are shared by both ends (§6.13).
const (
	ChatKindUser          = "user"
	ChatKindText          = "text"
	ChatKindThinking      = "thinking"
	ChatKindToolUse       = "toolUse"
	ChatKindToolResult    = "toolResult"
	ChatKindNotice        = "notice"
	ChatNoticeInterrupted = "interrupted"
	ChatNoticeAPIError    = "apiError"
	ChatNoticeCompacted   = "compacted"
	ChatNoticeCommand     = "command"
	ChatNoticeTask        = "task"
	ChatNoticeTurnEnd     = "turnEnd"
	ChatNoticeInfo        = "info"
	ChatNoticeSkipped     = "skipped"
	ChatNoticeWake        = "wake"
	// A recap the agent wrote after the user stepped away (ADR-0119).
	ChatNoticeRecap = "recap"
	// agy Orchestrator's handoffs (ADR-0112): to the planning model, with the
	// execution model's report, and back to the execution model, with the plan.
	ChatNoticeToPlanner    = "toPlanner"
	ChatNoticeToExecutor   = "toExecutor"
	DefaultChatRows        = 200
	MaxChatRows            = 1000
	MaxChatTextBytes       = 256 << 10
	MaxChatPatchBytes      = 64 << 10
	MaxChatRowBytes        = 384 << 10
	MaxChatRowsBytes       = 768 << 10
	MaxChatLineBytes       = 16 << 20
	MaxChatLineBlocks      = 1024
	MaxChatScanBytes       = 8 << 20
	MaxChatSubscriptions   = 16
	MaxChatToolBytes       = 128
	MaxChatSummaryChars    = 200
	MaxChatMetaCWDBytes    = 4096
	MaxChatMetaBranchBytes = 256
	MaxChatModelIDBytes    = 128
	MaxChatModelNameBytes  = 64
	MaxChatContextTokens   = 100000000
	ChatEffortNone         = "none"
	ChatEffortMinimal      = "minimal"
	ChatEffortLow          = "low"
	ChatEffortMedium       = "medium"
	ChatEffortHigh         = "high"
	ChatEffortXHigh        = "xhigh"
	ChatEffortMax          = "max"
	ChatEffortAuto         = "auto"
	ChatEffortUltra        = "ultra"
	ChatEffortPersistent   = "persistent"
	ChatSpeedStandard      = "standard"
	ChatSpeedFast          = "fast"
	ChatSpeedPriority      = "priority"
	ChatSpeedUltrafast     = "ultrafast"
)

var chatID = regexp.MustCompile(`^cs_[0-9A-Za-z_-]{1,64}$`)

// ValidOpenCodeSessionID validates an OpenCode conversation identifier for Chat.
func ValidOpenCodeSessionID(id string) bool {
	return len(id) > len("ses_") && len(id) <= 128 && id[:len("ses_")] == "ses_" && ValidAgentSessionID(id)
}

type ChatSubscribeParams struct {
	SubscriptionID string `json:"subscriptionId"`
	Agent          string `json:"agent"`
	Path           string `json:"path,omitempty"`
	Session        string `json:"session,omitempty"`
	AgentSessionID string `json:"agentSessionId,omitempty"`
	After          *int64 `json:"after,omitempty"`
	File           string `json:"file,omitempty"`
	MaxRows        int    `json:"maxRows,omitempty"`
}

func (p *ChatSubscribeParams) Validate() *Error {
	if !chatID.MatchString(p.SubscriptionID) || !ValidAgentKind(p.Agent) || !validChatRows(p.MaxRows) {
		return Errorf(CodeInvalidParams, "invalid chat subscription parameters")
	}
	spec, _ := LookupAgent(p.Agent)
	if spec.ChatAPI {
		if !validTarget(p.Session) || !ValidOpenCodeSessionID(p.AgentSessionID) || p.Path != "" || p.After != nil || p.File != "" {
			return Errorf(CodeInvalidParams, "invalid OpenCode chat subscription")
		}
		return nil
	}
	if p.AgentSessionID != "" || !validAbsolutePath(p.Path) || path.Clean(p.Path) != p.Path || (p.After == nil) != (p.File == "") || p.After != nil && *p.After < 0 {
		return Errorf(CodeInvalidParams, "invalid chat transcript subscription")
	}
	if p.Session != "" && (!spec.ChatSubscribeSession() || !validTarget(p.Session)) {
		return Errorf(CodeInvalidParams, "invalid chat subscription session")
	}
	return nil
}
func (p ChatSubscribeParams) Limit() int {
	if p.MaxRows == 0 {
		return DefaultChatRows
	}
	return p.MaxRows
}

type ChatUnsubscribeParams struct {
	SubscriptionID string `json:"subscriptionId"`
}

func (p *ChatUnsubscribeParams) Validate() *Error {
	if !chatID.MatchString(p.SubscriptionID) {
		return Errorf(CodeInvalidParams, "invalid chat subscription ID")
	}
	return nil
}

type ChatHistoryParams struct {
	SubscriptionID string `json:"subscriptionId"`
	Before         int64  `json:"before,omitempty"`
	After          *int64 `json:"after,omitempty"`
	MaxRows        int    `json:"maxRows,omitempty"`
}

func (p *ChatHistoryParams) Validate() *Error {
	if !chatID.MatchString(p.SubscriptionID) || p.Before < 0 || !validChatRows(p.MaxRows) ||
		p.After != nil && (*p.After < 0 || p.Before != 0) {
		return Errorf(CodeInvalidParams, "invalid chat history parameters")
	}
	return nil
}
func (p ChatHistoryParams) Limit() int {
	if p.MaxRows == 0 {
		return DefaultChatRows
	}
	return p.MaxRows
}
func validChatRows(n int) bool { return n >= 0 && n <= MaxChatRows }

type ChatHistoryResult struct {
	Start int64     `json:"start"`
	End   *int64    `json:"end,omitempty"`
	Rows  []ChatRow `json:"rows"`
}

// ChatMeta is what the last record up to an event's end says of the session (§6.13).
type ChatMeta struct {
	CWD    string `json:"cwd"`
	Branch string `json:"branch,omitempty"`
}

func validChatText(s string, limit int) bool {
	if len(s) > limit || !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

// ChatMetaOf validates session metadata without changing its text (§6.13).
func ChatMetaOf(cwd, branch string) (ChatMeta, bool) {
	if !path.IsAbs(cwd) || path.Clean(cwd) != cwd || !validChatText(cwd, MaxChatMetaCWDBytes) || !validChatText(branch, MaxChatMetaBranchBytes) {
		return ChatMeta{}, false
	}
	return ChatMeta{CWD: cwd, Branch: branch}, true
}

// ChatModel is what the record last said of the agent's model settings (§6.13).
type ChatModel struct {
	ID        string `json:"id,omitempty"`
	Name      string `json:"name,omitempty"`
	Effort    string `json:"effort,omitempty"`
	Ultracode *bool  `json:"ultracode,omitempty"`
	Window    int    `json:"window,omitempty"`
	Speed     string `json:"speed,omitempty"`
}

// ValidChatEffort reports whether effort is a protocol-defined level.
func ValidChatEffort(effort string) bool {
	return effort == ChatEffortAuto || ValidCodexChatEffort(effort)
}

// ValidAgentChatEffort reports whether effort is one of kind's levels
// (§6.13); an agent without its own list takes any protocol-defined level.
func ValidAgentChatEffort(kind, effort string) bool {
	if spec, ok := LookupAgent(kind); ok && spec.ChatEfforts != nil {
		return slices.Contains(spec.ChatEfforts, effort)
	}
	return ValidChatEffort(effort)
}

// ValidCodexChatEffort reports whether effort is a known Codex level.
func ValidCodexChatEffort(effort string) bool {
	switch effort {
	case ChatEffortNone, ChatEffortMinimal, ChatEffortLow, ChatEffortMedium,
		ChatEffortHigh, ChatEffortXHigh, ChatEffortMax, ChatEffortUltra, ChatEffortPersistent:
		return true
	}
	return false
}

// ValidAgentChatSpeed reports whether speed is one of kind's settings (§6.13).
func ValidAgentChatSpeed(kind, speed string) bool {
	spec, ok := LookupAgent(kind)
	return ok && speed != "" && slices.Contains(spec.ChatSpeeds, speed)
}

// ValidCodexChatSpeed reports whether speed is a supported Codex service tier.
func ValidCodexChatSpeed(speed string) bool {
	return speed == ChatSpeedStandard || speed == ChatSpeedPriority || speed == ChatSpeedUltrafast
}

// Valid checks the optional fields and requires at least one known setting.
func (m ChatModel) Valid() bool {
	return (m.ID != "" || m.Name != "" || m.Effort != "" || m.Ultracode != nil || m.Window != 0 || m.Speed != "") &&
		validChatText(m.ID, MaxChatModelIDBytes) && validChatText(m.Name, MaxChatModelNameBytes) &&
		(m.Effort == "" || ValidChatEffort(m.Effort)) && m.Window >= 0 && m.Window <= MaxChatContextTokens &&
		(m.Speed == "" || m.Speed == ChatSpeedFast || ValidCodexChatSpeed(m.Speed))
}

// ChatContext is the last request's context usage after the last compaction (§6.13).
// Used is required on the wire, including when it is zero.
type ChatContext struct {
	Used int `json:"used"`
}

func (c *ChatContext) UnmarshalJSON(data []byte) error {
	var wire struct {
		Used *int `json:"used"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	if wire.Used == nil {
		return errors.New("missing chat context usage")
	}
	c.Used = *wire.Used
	return nil
}

type ChatRowsParams struct {
	SubscriptionID string       `json:"subscriptionId"`
	Reset          bool         `json:"reset,omitempty"`
	Replace        bool         `json:"replace,omitempty"`
	State          string       `json:"state,omitempty"`
	File           string       `json:"file,omitempty"`
	Start          int64        `json:"start"`
	End            int64        `json:"end"`
	Rows           []ChatRow    `json:"rows"`
	Ended          bool         `json:"ended,omitempty"`
	Meta           *ChatMeta    `json:"meta,omitempty"`
	Model          *ChatModel   `json:"model,omitempty"`
	Context        *ChatContext `json:"context,omitempty"`
	// Agents comes from files beside the record, not from its lines: an event
	// may carry it with no rows and Start equal to End.
	Agents *ChatAgents `json:"agents,omitempty"`
	// Delegations comes from round directories, as Agents does (ADR-0045).
	Delegations *ChatDelegations `json:"delegations,omitempty"`
	// Queue is the TUI's send queue (ADR-0098), whole when it changes.
	Queue *ChatQueue `json:"queue,omitempty"`
	// Suggestion and Recap are read from the TUI's screen (ADR-0119), whole when
	// they change; an empty one says there is none.
	Suggestion *ChatSuggestion `json:"suggestion,omitempty"`
	Recap      *ChatRecap      `json:"recap,omitempty"`
}
type ChatRow struct {
	Offset       int64    `json:"offset"`
	Index        int      `json:"index,omitempty"`
	At           string   `json:"at,omitempty"`
	Kind         string   `json:"kind"`
	Text         string   `json:"text,omitempty"`
	Images       int      `json:"images,omitempty"`
	FromThinking bool     `json:"fromThinking,omitempty"`
	DurationMs   *float64 `json:"durationMs,omitempty"`
	ToolID       string   `json:"toolId,omitempty"`
	Tool         string   `json:"tool,omitempty"`
	Summary      string   `json:"summary,omitempty"`
	Title        string   `json:"title,omitempty"`
	Command      bool     `json:"command,omitempty"`
	Script       bool     `json:"script,omitempty"`
	Nested       bool     `json:"nested,omitempty"`
	Bytes        *int     `json:"bytes,omitempty"`
	Added        *int     `json:"added,omitempty"`
	Removed      *int     `json:"removed,omitempty"`
	Patch        string   `json:"patch,omitempty"`
	Error        bool     `json:"error,omitempty"`
	// Ref names what a tool result's call started, as Agents knows it: a
	// workflow's run; or the background task it started, as Delegations
	// knows it. On a task notice it names the task (ADR-0045).
	Ref string `json:"ref,omitempty"`
	// Task is how a task notice's task ended (ADR-0045).
	Task      *ChatTask `json:"task,omitempty"`
	Notice    string    `json:"notice,omitempty"`
	Truncated bool      `json:"truncated,omitempty"`
	// AgentDir says that a call writing files writes in the agent's own directory,
	// not the workspace: agy's brain (ADR-0090 §6). A turn's card of changes and
	// turns' files leave it out.
	AgentDir bool `json:"agentDir,omitempty"`
	// Artifact is the document for the user that a call writing files wrote, as
	// agy marks it (ADR-0110 §8).
	Artifact *ChatArtifact `json:"artifact,omitempty"`
	// Invokes and Files are the commands, skills and files a user row names
	// (§6.13, ADR-0131): ValidChatRowInvokes, ValidChatRowFiles.
	Invokes []ChatInvoke `json:"invokes,omitempty"`
	Files   []string     `json:"files,omitempty"`
}

// ChatArtifact is a document an agent wrote for the user to read (§6.13): where it
// is, what the agent says of it, and whether it asks for the user's review.
type ChatArtifact struct {
	Path     string `json:"path"`
	Summary  string `json:"summary,omitempty"`
	Feedback bool   `json:"feedback,omitempty"`
}

// MaxChatArtifactSummary is how many runes an artifact's summary keeps (§6.13).
const MaxChatArtifactSummary = 300

// Valid says that the artifact holds what §6.13 allows: a clean absolute path the
// file viewer opens as it is, and a summary fit to show.
func (a ChatArtifact) Valid() bool {
	if !path.IsAbs(a.Path) || path.Clean(a.Path) != a.Path || !validChatText(a.Path, MaxChatMetaCWDBytes) ||
		utf8.RuneCountInString(a.Summary) > MaxChatArtifactSummary || !validChatText(a.Summary, 4*MaxChatArtifactSummary) {
		return false
	}
	for _, r := range a.Path {
		// A format character is invisible, and opens nothing; U+FFFD stands for
		// what the record's path couldn't be decoded as.
		if unicode.Is(unicode.Cf, r) || r == utf8.RuneError {
			return false
		}
	}
	return true
}

// Validate: a reset without a file says that the record isn't there yet, and holds
// nothing (§6.13).
func (p *ChatRowsParams) Validate() *Error {
	switch p.State {
	case "", StateIdle, StateRunning, StateWaiting:
	default:
		return Errorf(CodeInvalidParams, "invalid chat state")
	}
	if p.Replace && (p.Reset || p.Ended || p.File == "") || p.Ended && p.State != "" {
		return Errorf(CodeInvalidParams, "invalid chat rows update")
	}
	if p.Context != nil && (p.Context.Used < 0 || p.Context.Used > MaxChatContextTokens || p.Reset && p.File == "" || p.Ended) {
		return Errorf(CodeInvalidParams, "invalid chat rows context usage")
	}
	if p.Agents != nil && (!p.Agents.Valid() || p.Reset && p.File == "" || p.Ended) {
		return Errorf(CodeInvalidParams, "invalid chat rows agents")
	}
	if p.Delegations != nil && (!p.Delegations.Valid() || p.Reset && p.File == "" || p.Ended) {
		return Errorf(CodeInvalidParams, "invalid chat rows delegations")
	}
	if p.Queue != nil && (!p.Queue.Valid() || p.Ended) {
		return Errorf(CodeInvalidParams, "invalid chat rows queue")
	}
	if p.Suggestion != nil && (!p.Suggestion.Valid() || p.Ended) || p.Recap != nil && (!p.Recap.Valid() || p.Ended) {
		return Errorf(CodeInvalidParams, "invalid chat rows screen notes")
	}
	if p.Model != nil && (!p.Model.Valid() || p.Reset && p.File == "" || p.Ended) {
		return Errorf(CodeInvalidParams, "invalid chat rows model settings")
	}
	if p.Meta != nil {
		if _, ok := ChatMetaOf(p.Meta.CWD, p.Meta.Branch); !ok || p.Reset && p.File == "" || p.Ended {
			return Errorf(CodeInvalidParams, "invalid chat rows metadata")
		}
	}
	if !chatID.MatchString(p.SubscriptionID) || p.Rows == nil || p.Start < 0 || p.End < p.Start ||
		p.Reset && p.File == "" && (p.Start != 0 || p.End != 0 || len(p.Rows) != 0) {
		return Errorf(CodeInvalidParams, "invalid chat rows parameters")
	}
	return nil
}

// ChatPromptParams locates a prompt, optionally returning its content (§6.14).
type ChatPromptParams struct {
	Session string `json:"session"`
	Agent   string `json:"agent"`
	Content bool   `json:"content,omitempty"`
}

func (p *ChatPromptParams) Validate() *Error {
	if !validTarget(p.Session) {
		return Errorf(CodeInvalidParams, "session must be a tmux session's name")
	}
	return nil
}

type ChatPromptResult struct {
	Open   bool   `json:"open"`
	ID     string `json:"id,omitempty"`
	First  *int   `json:"first,omitempty"`
	Last   int    `json:"last"`
	Cols   int    `json:"cols"`
	Rows   int    `json:"rows"`
	InMode bool   `json:"inMode,omitempty"`
	// Agent is the pane's agent when it is of the kind asked for, with what its own
	// record says (ADR-0034): nil when the pane runs none of that kind.
	Agent  *PaneAgent  `json:"agent,omitempty"`
	Screen *ChatScreen `json:"screen,omitempty"`
}

// MaxChatAttachments is the most files one message from the Chat carries (ADR-0025).
const MaxChatAttachments = 20

// ChatReadyParams checks whether input can reach the agent (§6.15). Images, in the
// middle of a send, is how many image paths it has pasted so far: the agent's input
// box is to hold that many image placeholders, instead of being empty (ADR-0042).
type ChatReadyParams struct {
	Session   string `json:"session"`
	Agent     string `json:"agent"`
	Interrupt bool   `json:"interrupt,omitempty"`
	Images    int    `json:"images,omitempty"`
}

func (p *ChatReadyParams) Validate() *Error {
	if !validTarget(p.Session) {
		return Errorf(CodeInvalidParams, "session must be a tmux session's name")
	}
	if p.Images < 0 || p.Images > MaxChatAttachments || p.Images > 0 && p.Interrupt {
		return Errorf(CodeInvalidParams, "invalid image count")
	}
	return nil
}

const (
	ChatReadyNoAgent    = "noAgent"
	ChatReadyBackground = "background"
	ChatReadyInMode     = "inMode"
	ChatReadyComposer   = "composer"
	// The agent's input box holds text that a paste would be appended to. The app may
	// clear it with the agent's ChatClear key and ask again.
	ChatReadyDraft = "draft"
	// The agent's own record says otherwise than the action needs (ADR-0034): a send
	// needs it idle, an interrupt running.
	ChatReadyWaiting = "waiting"
	ChatReadyRunning = "running"
	ChatReadyIdle    = "idle"
	// With Images: the input box holds fewer image placeholders than that, as the agent
	// still reads the images, or the box isn't recognized. The app asks again.
	ChatReadyImages = "images"
)

type ChatReadyResult struct {
	Ready  bool   `json:"ready"`
	Reason string `json:"reason,omitempty"`
}
