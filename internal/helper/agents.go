package helper

import (
	"context"
	"time"

	"phroura/internal/proto"
)

// agentAdapter is the helper half of one kind (ADR-0009). Capabilities are
// optional interfaces asserted where used. All adapters are compiled in.
type agentAdapter interface{ Kind() string }

// liveChatPicker changes the selection of the foreground agent through its
// own API and returns the effective setting, including before a first turn.
type liveChatPicker interface {
	agentAdapter
	liveChatModels(context.Context, *serveState, proto.ChatModelsParams) (proto.ChatModelsResult, error)
	liveChatModel(context.Context, *serveState, proto.ChatModelParams) (proto.ChatModelResult, error)
}

// paneStateReader reads an agent's state in a specific tmux pane when
// conversation selection belongs to its frontend.
type paneStateReader interface {
	agentAdapter
	ReadPaneState(ctx context.Context, env Env, cache *agentStateCache, pid int, pane, socket string) (state, sessionID string)
}

// statuslineReporter provides an optional state-reporting status line command.
type statuslineReporter interface {
	agentAdapter
	Statusline(c *cli, args []string) int
}

type processRecognizer interface {
	agentAdapter
	// comm is the kernel name (<= 15 bytes); target is what the process
	// runs (runTarget), empty when asked about the name alone. Matching is
	// pure.
	MatchProcess(comm, target string) bool
}

type hookSource uint8

const (
	hookStdin   hookSource = iota + 1 // bounded stdin JSON, read by core
	hookLastArg                       // last argv element (Codex notify)
)

// hookEvent ties installed events to their status mapping.
type hookEvent struct {
	Name    string // the agent's native event name
	State   string // proto.State*; empty = adapter decides
	TurnEnd bool   // the idle ends a turn (proto.SessionStatusParams.TurnEnd)
	// Matcher is the tool pattern the agent's hooks file gives this event's group,
	// which then is ours only with exactly this: "" for a group for every tool.
	Matcher string
}

type hookParser interface {
	agentAdapter
	HookSource(args []string) hookSource // args following the kind
	HookEvents(src hookSource) []hookEvent
	// ParseHook is pure and bounded by input; (nil, nil) sends nothing.
	// Core sets Agent.Kind and truncates Message.
	ParseHook(src hookSource, input []byte) (*proto.SessionStatusParams, error)
}

// hookFinisher may use process and filesystem data to amend a parsed status
// before validation and delivery. False discards the event, including its spawn
// report. I/O shares the hook's context and outer wall-clock budget.
type hookFinisher interface {
	hookParser
	FinishHook(ctx context.Context, env Env, p *proto.SessionStatusParams) bool
}

type sessionReader interface {
	agentAdapter
	FindTranscripts(s *sessionScan, root string, since time.Time)
	// An empty ID skips the record; false means a failed read must not be cached.
	ReadTranscript(s *sessionScan, c sessionCandidate) (sessionRecord, bool)
}

// sessionTitler reads titles kept outside transcripts.
type sessionTitler interface {
	sessionReader
	Titles(s *sessionScan, root string) map[string]string
}

// usageReader reads the limits of its accounts for usage.read (§6.19,
// ADR-0043). records are the request's: untrusted, of any agent with
// proto.AgentSpec.UsageRecords.
type usageReader interface {
	agentAdapter
	ReadUsage(ctx context.Context, c *cli, records []string) []proto.AgentUsage
}

// usageProber asks the agent for its account limits on demand (§6.33).
type usageProber interface {
	agentAdapter
	ProbeUsage(ctx context.Context, env Env) proto.UsageProbeResult
}

type setupInstaller interface {
	agentAdapter
	SetupTargets(dir string, env setupEnv) []setupTarget
}

type setupEnv struct{ Home, Helper string } // absolute paths

type setupTarget struct {
	BeforeWrite func() error // owned assets must be ready before settings are written
	// AfterSetup receives the final outcome for this target, including checks and failures.
	AfterSetup   func(mode string, result proto.SetupTarget, now func() time.Time)
	Plan         func(old []byte, remove bool) ([]byte, []proto.SetupChange, error)
	DeleteFile   bool
	ExistingOnly bool
	Optional     bool                             // reported only when its optional setup flag is selected
	Kind, Name   string                           // match proto.SetupFile; Name is relative
	Missing      []byte                           // input when the file does not exist
	Transform    func(old []byte) ([]byte, error) // errors contain only fixed messages
	// Approval checks transformed content before any write, old being what
	// Transform got. Conflict prevents writing; untrusted requires user
	// approval after configuration succeeds.
	Approval func(old, next []byte) (status, message string)
}

// sharedHost is an agent whose process may serve sessions in several panes,
// so that its environment, which hooks and the commands it runs inherit,
// names whichever pane started it, not the session at hand.
type sharedHost interface {
	agentAdapter
	SharedProcess(argv []string) bool
}

// Order is process detection priority.
var agentAdapters = []agentAdapter{claudeAgent{}, codexAgent{}, geminiAgent{}, piAgent{}, agyAgent{}, openCodeAgent{}}

func lookupAdapter(kind string) agentAdapter {
	for _, a := range agentAdapters {
		if a.Kind() == kind {
			return a
		}
	}
	return nil
}

func capable[T agentAdapter]() []T {
	var adapters []T
	for _, a := range agentAdapters {
		if capability, ok := a.(T); ok {
			adapters = append(adapters, capability)
		}
	}
	return adapters
}

// chatReader turns an agent's transcript into chat rows (ADR-0023, protocol §6.13).
type chatReader interface {
	agentAdapter
	// ChatPath checks the agent's transcript layout, without I/O.
	ChatPath(name string) bool
	// ChatRecord parses rows, session metadata, and partial model settings from one
	// complete line. Core assigns positions, applies limits, and merges settings.
	ChatRecord(line []byte) ([]proto.ChatRow, *proto.ChatMeta, *proto.ChatModel)
}

// chatRecordPathReader can use the transcript path when mapping a line to rows.
type chatRecordPathReader interface {
	chatReader
	ChatRecordAtPath(record string, line []byte) ([]proto.ChatRow, *proto.ChatMeta, *proto.ChatModel)
}

// chatDirectSender uses the running TUI's own input API. The shared action path
// checks the foreground process and takes the pane lock before sending.
type chatDirectSender interface {
	agentAdapter
	ChatDirectReady(ctx context.Context, env Env, pid int, pane string) string
	ChatDirectSend(ctx context.Context, env Env, pid int, pane, record, text string) proto.ChatSendResult
}

// chatRecordTimer supplies a native timestamp for summary scanning, including
// records which do not produce visible rows. Others use top-level timestamp.
type chatRecordTimer interface {
	chatReader
	ChatRecordTime(line []byte) string
}

// chatAgentsReader reads native background work beside a conversation. The cache
// belongs to one subscription and is discarded with it (ADR-0009, ADR-0044).
type chatAgentsReader interface {
	chatReader
	ChatAgents(env Env, record string, cache *chatAgentsCache) proto.ChatAgents
}

// chatSubagentReader also reads the records of the subagents the agent started
// itself, which lie beside a conversation's (§6.13, ADR-0044): read-only, and
// mapped by a reader of their own.
type chatSubagentReader interface {
	chatReader
	ChatSubagentReader() chatReader
}

// chatModelCatalog lists the model settings the agent can switch to (§6.16).
type chatModelCatalog interface {
	agentAdapter
	ChatModelOptions(ctx context.Context, env Env, pid int, root string) []proto.ChatModelOption
}

// agentModelCatalog lists preset choices without an active conversation (§6.27).
type agentModelCatalog interface {
	agentAdapter
	AgentModelOptions(ctx context.Context, env Env) []proto.AgentModelOption
}

// promptLocator recognizes an agent's prompt from plain screen rows (§6.14).
type promptLocator interface {
	agentAdapter
	LocatePrompt(lines []string, cols int) (first int, open bool)
}

// promptEndLocator narrows the last row of an open prompt when a status bar
// sits below its footer (§6.14, ADR-0090).
type promptEndLocator interface {
	promptLocator
	LocatePromptEnd(lines []string, cols, first int) int
}

type promptKeyChecker interface {
	AllowPromptKeys(lines []string, cols int, keys []string) bool
}

// selfStateReader reads an agent's own live state (§6.5). Unavailable or
// unrecognized data returns empty fields, without diagnostics.
type selfStateReader interface {
	agentAdapter
	ReadSelfState(env Env, pid int, cache *agentStateCache) (state, sessionID, transcriptPath, waiting string)
}

// screenStateReader recognizes live state from an already captured plain screen.
// It is pure: unrecognized screens return empty state and waiting strings.
type screenStateReader interface {
	agentAdapter
	ReadScreenState(rows []string, cols, cursorX, cursorY int, cursorVisible bool) (state, waiting string)
}

// screenBlockedReader describes the subagents waiting for approval on that screen (§6.5).
type screenBlockedReader interface {
	ReadScreenBlocked(screen *agentScreen) []proto.PaneBlocked
}

// agentScreen is plain text, independent of the SGR composer screen.
type agentScreen struct {
	rows                   []string
	cols, cursorX, cursorY int
	cursorVisible          bool
}

// statePromptLocator uses self-reported state to distinguish dialogs from the
// composer during the interval before a waiting dialog reaches the screen.
type statePromptLocator interface {
	promptLocator
	LocateStatePrompt(lines []string, cols int, state string) (first int, open bool)
}

// chatComposer recognizes an empty composer at the visible TUI cursor (§6.15).
// Rows include tmux's SGR attributes; the caller guards cursor visibility.
type chatComposer interface {
	agentAdapter
	EmptyChatComposer(rows []string, cols, cursorX, cursorY int) bool
}

// chatDraft recognizes text left in the TUI's input box (§6.15), where a paste would be
// appended to it. Rows are the pane's screen with tmux's SGR attributes. A screen it
// cannot read for certain is no draft.
type chatDraft interface {
	agentAdapter
	ChatDraft(rows []string, cols, cursorY int) bool
}

// chatImageChips counts image placeholders in the TUI's input box (§6.15). Rows
// are the pane's screen with tmux's SGR attributes. ok is false when the box
// cannot be recognized for certain, so a send must wait.
type chatImageChips interface {
	agentAdapter
	ChatImageChips(rows []string, cols, cursorY int) (count int, ok bool)
}

// chatImageReader extracts images from complete tool-result or user records (§6.17).
// Errors contain fixed messages, never transcript or image contents.
type chatImageReader interface {
	chatReader
	ChatImage(line []byte, toolID string, image int) (string, []byte, *proto.Error)
	ChatUserImage(ctx context.Context, line []byte, image int, from int64) (proto.ChatImageResult, *proto.Error)
}

// chatToolFileImageReader resolves a tool-result image relative to the subscribed record.
type chatToolFileImageReader interface {
	ChatToolFileImage(ctx context.Context, env Env, record string, line []byte, toolID string, image int, from int64) (proto.ChatImageResult, *proto.Error)
}

// chatTurnReader reconstructs a file before a turn. read returns one bounded,
// complete record line; false means this file alone cannot be reconstructed.
type chatTurnReader interface {
	chatReader
	ChatTurnBefore(ctx context.Context, read func(proto.ChatTurnChange) ([]byte, bool), file proto.ChatTurnFileSpec, now *string) (*string, bool)
}

// chatTurnNeighborReader reconstructs changes whose call and result occupy separate lines.
type chatTurnNeighborReader interface {
	chatReader
	ChatTurnBefore(ctx context.Context, record *chatTurnRecord, file proto.ChatTurnFileSpec, now *string) (*string, bool)
}

// delegationCaller identifies the harness conversation and task running a CLI.
type delegationCaller interface {
	agentAdapter
	DelegationCaller(Env) (conversation, task string)
}

// chatConversationReader recognizes main conversation records, without I/O.
type chatConversationReader interface {
	chatReader
	ChatConversation(string) (string, bool)
}

// chatMainRecordReader says whether a record may carry the snapshots of its
// conversation's background work (§6.25): not a child's record, nor one whose
// head is still unwritten. It reads the record's head only.
type chatMainRecordReader interface {
	chatReader
	ChatMainRecord(env Env, record string) bool
}

// promptFormReader optionally recognizes a numbered selection form in plain
// rows of a pane cols wide.
type promptFormReader interface {
	agentAdapter
	ChatPromptForm(lines []string, cols int) *proto.ChatForm
}

// chatShellComposer detects a terminal-command input mode that must never receive a chat send.
type chatShellComposer interface {
	agentAdapter
	ChatShellComposer(rows []string, cols int) bool
}

// chatSteerComposer recognizes the composer and prompt fields during a chord send.
type chatSteerComposer interface {
	agentAdapter
	ChatSteerScreen(pane chatReadyPane, state string) chatSteerScreen
	ChatPastePlaceholder(text string) bool
	ChatPromptCleanupKey(pane chatReadyPane, text string) string
	ChatPromptPasteRemains(pane chatReadyPane) bool
}

// chatScreenReadiness uses a composer and running row for readiness checks.
// Hook data, when available, is used only for conversation identity.
type chatScreenReadiness interface {
	chatSteerComposer
	ChatScreenReady(screen chatSteerScreen, interrupt bool) string
}

type chatInterruptKeyChecker interface {
	agentAdapter
	ChatInterruptKeyAllowed(agentSteerState) bool
}

type chatChordSender interface {
	chatSteerComposer
	ChatSubmitKeys(when string) []string
	ChatChordStarted(screen chatSteerScreen, state string) bool
	// Observe only queue entries added after the submit. close, if supplied,
	// releases resources held until confirmation finishes.
	ChatQueueConfirmation(env Env, target chatQueueTarget, when, text string) (queued func(chatSteerScreen) bool, close func())
}

type chatAttachmentComposer interface {
	chatSteerComposer
	ChatLastFileVisible(composer, input string) bool
}

type chatQueueImmediateSender interface {
	chatSteerComposer
	ChatSendNowKeys(env Env, target chatQueueTarget) (keys []string, reason string)
}

type chatQueueWithdrawer interface {
	chatSteerComposer
	ChatWithdraw(ctx context.Context, s *serveState, p proto.ChatWithdrawParams, target chatQueueTarget, result *chatWithdrawal) error
}

type chatTranscriptQueueReader interface {
	agentAdapter
	NewChatTranscriptQueue(p proto.ChatSubscribeParams, spec proto.AgentSpec) chatTranscriptQueue
}

type chatScreenQueueReader interface {
	agentAdapter
	ReadChatScreenQueue(pane chatReadyPane, sent func() []string) (proto.ChatQueue, bool)
}

type chatScreenSuggestionReader interface {
	agentAdapter
	ChatSuggestionIdle(Env, *agentStateCache, int, string) bool
	ReadChatScreenSuggestion(pane chatReadyPane) proto.ChatSuggestion
}

type chatScreenRecapReader interface {
	agentAdapter
	ReadChatScreenRecap(pane chatReadyPane) proto.ChatRecap
}

type steerConfigReader interface {
	agentAdapter
	ReadSteerConfig(env Env, cache *steerConfigCache, name string, pid int) agentSteerState
}
