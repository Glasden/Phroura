package view

import (
	"time"
	"unicode"

	"github.com/egoist/mygo/ui"

	"phroura/internal/proto"
	"phroura/internal/textsafe"
)

// ChatKey is what a row of a Chat is: where its record lies in the file, and which
// of that record's rows it is (protocol §6.13). It stays as older rows load.
type ChatKey struct {
	Offset int64
	Index  int
}

// ChatItem is what a row of a Chat's list shows: a row of the record, and for a tool
// call its result once that came.
type ChatItem struct {
	proto.ChatRow
	Result *proto.ChatRow
}

// Key is the item's identity in its list.
func (i *ChatItem) Key() ChatKey { return ChatKey{i.Offset, i.Index} }

// ChatPhase is how far a Chat got with its record.
type ChatPhase int

const (
	// ChatLoading: nothing has come from the server yet.
	ChatLoading ChatPhase = iota
	// ChatLive: it shows what the record holds.
	ChatLive
	// ChatGone: the record could not be read, and the terminal is what is left.
	ChatGone
)

// ChatPrompt is the agent's prompt on its screen, as the app last found it. A prompt the
// server read with a form (protocol §6.14's screen) the Chat draws as a panel of its own,
// answered through the server (ADR-0124: Native). Any other it shows as the rows of the
// terminal itself, for the user to answer in (ADR-0023). Rows count from the top of the
// screen, from 0.
type ChatPrompt struct {
	// Open says that the prompt shows: the panel, or the rows First to Last. A prompt
	// the app can't tell is open too, with all of the screen.
	Open        bool
	First, Last int
	// Since is when it came: the pointer and the keys do nothing on it before Since and
	// chatPromptArm (DESIGN §3.2 rule 8), as a click there answers. Another Since is
	// another prompt, which the user has not gone into, or a panel armed anew. Hold says
	// that the keys are held after Enter or Escape in the terminal's rows, till a read
	// tells what came of it.
	Since time.Time
	Hold  bool

	// Screen is the prompt as the server last read it with content (protocol §6.14),
	// made safe (ChatScreenClean); nil when the read came without one. While a panel's
	// answer is on its way (Doing) it stays the screen the user answered.
	Screen *proto.ChatScreen
	// Waiting is what the agent waits for (protocol §6.5's waiting): permission,
	// question or dialog, "" when nothing said.
	Waiting string
	// WaitedSince is when the session began to wait, for the panel to say how long;
	// zero when not known.
	WaitedSince time.Time
	// Box counts the prompts the panel showed: another prompt adds one, and a redraw of
	// the same one (a tick, the cursor, the same choices drawn again) does not. The
	// panel's own choice of an option goes with it.
	Box int
	// Doing is the panel's answer on its way, from its DoChatPromptAct till the read
	// after it lands: the panel takes nothing meanwhile. Ticking is 1 + the option of
	// a multiple choice whose tick is on its way, 0 for none.
	Doing   ChatPromptDoing
	Ticking int
	// Notice says why the panel's last answer did not go (DESIGN-mobile §6.5), till
	// the next goes or another prompt shows.
	Notice ChatPromptNotice
}

// Native says that the Chat draws a panel of its own for the prompt (ADR-0124): the
// server read it with a form of at least one option. Otherwise the terminal's rows show.
func (p ChatPrompt) Native() bool {
	return p.Open && p.Screen != nil && p.Screen.Form != nil && len(p.Screen.Form.Options) > 0
}

// ChatPromptDoing is what a prompt's panel has on its way (ADR-0124).
type ChatPromptDoing int

const (
	ChatPromptIdle ChatPromptDoing = iota
	// ChatPromptAnswering: an option's keys, which answer the prompt.
	ChatPromptAnswering
	// ChatPromptTicking: a multiple choice's option's keys, which tick it (Ticking).
	ChatPromptTicking
	// ChatPromptNexting: a multiple choice page's next, after the user's words if any.
	ChatPromptNexting
	// ChatPromptWording: the user's own words, into the prompt's own field, or as a
	// message once the prompt is closed.
	ChatPromptWording
	// ChatPromptClosing: the key that closes a dialog.
	ChatPromptClosing
)

// ChatPromptNotice is why a prompt's panel's last answer did not go (ADR-0124, as
// DESIGN-mobile §6.5). Nothing was pressed unless it says so.
type ChatPromptNotice int

const (
	ChatPromptNoNotice ChatPromptNotice = iota
	// ChatPromptChanged: the screen was no longer the one the token named; the panel
	// shows what it is now.
	ChatPromptChanged
	// ChatPromptRedrawn: the same choices, drawn again: the user answers again.
	ChatPromptRedrawn
	// ChatPromptBusy: another client of the server was acting on the pane (the phone).
	ChatPromptBusy
	// ChatPromptDraft: the prompt's own field held text already, as typed in the
	// terminal.
	ChatPromptDraft
	// ChatPromptFocus: the field could not be reached: the cursor may have moved,
	// nothing went in.
	ChatPromptFocus
	// ChatPromptUnconfirmed: the words may sit in the prompt's field, not submitted.
	ChatPromptUnconfirmed
	// ChatPromptOffline: the connection went: what was on its way may or may not have
	// reached the terminal.
	ChatPromptOffline
	// ChatPromptUncertain: the server took too long to say whether it pressed the keys,
	// or failed in a way that doesn't say.
	ChatPromptUncertain
	// ChatPromptUnread: the keys went, and no read of the screen after them came back.
	ChatPromptUnread
	// ChatPromptTerminal: anything else (copy-mode, the agent not in front, its state
	// unknown, a failure): the user looks in the terminal.
	ChatPromptTerminal
)

// ChatPromptAct is what the user did in a prompt's panel (ADR-0124), for
// DoChatPromptAct: on the screen of Token, as the panel showed it.
type ChatPromptAct struct {
	Kind ChatPromptActKind
	// Token is the token of the screen the panel showed (protocol §6.14): the server
	// presses nothing on another.
	Token string
	// Keys are what ChatPromptKeysAnswer, ChatPromptKeysTick, ChatPromptKeysNext and
	// ChatPromptKeysClose press: an option's keys, the form's next or its cancel, as
	// the screen gave them.
	Keys []string
	// Option is the option answered or ticked, from 0; -1 for none.
	Option int
	// Text is the user's own words, for ChatPromptWords and ChatPromptWordsNext.
	Text string
}

// ChatPromptActKind is how a prompt's panel answers (ADR-0124).
type ChatPromptActKind int

const (
	// ChatPromptKeysAnswer presses an option's keys, which answer the prompt
	// (chat.keys): another prompt after it is armed anew.
	ChatPromptKeysAnswer ChatPromptActKind = iota
	// ChatPromptKeysTick presses a multiple choice's option's keys, which tick it: the
	// page stays.
	ChatPromptKeysTick
	// ChatPromptKeysNext presses a multiple choice page's next.
	ChatPromptKeysNext
	// ChatPromptKeysClose presses the dialog's cancel.
	ChatPromptKeysClose
	// ChatPromptWords answers with Text: into the prompt's own field (chat.fill) when
	// the form has one, else, when a key closes the prompt, by closing it and sending
	// Text as a message once the agent is idle (ADR-0050 §3).
	ChatPromptWords
	// ChatPromptWordsNext fills Text into a multiple choice page's own field, then
	// presses the page's next on the screen read after it, if that is still the page
	// the user saw (DESIGN-mobile §6.4).
	ChatPromptWordsNext
)

// ChatSend is what stands in the way of sending from a Chat, as the app last found it
// (ADR-0023): the text goes only when nothing does, and stays in the box otherwise.
type ChatSend int

const (
	// ChatSendReady: nothing the app knows of. The server still checks the pane as the
	// user sends (protocol §6.15).
	ChatSendReady ChatSend = iota
	// ChatSendOffline: no connection to the server to check the pane through.
	ChatSendOffline
	// ChatSendUnknown: no hook has told what the agent is doing, as after a restart.
	ChatSendUnknown
	// ChatSendWaiting: the agent waits for the user in its terminal, where Enter
	// would answer.
	ChatSendWaiting
	// ChatSendEnded: the agent ended or failed.
	ChatSendEnded
	// ChatSendChecking: the server's setup has not been checked yet.
	ChatSendChecking
	// ChatSendSetup: the agent's hooks are missing or outdated.
	ChatSendSetup
	// ChatSendUntrusted: the user needs to approve the installed Codex hooks.
	ChatSendUntrusted
	// ChatSendReadOnly: the agent supports reading its transcript from Chat.
	ChatSendReadOnly
	// ChatSendAway: the server found the agent not in the pane's foreground, or not
	// there at all, as the user sent.
	ChatSendAway
	// ChatSendMode: the server found the pane in copy-mode or another of tmux's modes.
	ChatSendMode
	// ChatSendComposer: the server could not confirm that the TUI composer is empty
	// and ready to receive text.
	ChatSendComposer
	// ChatSendCommand: the text starts with a command that belongs in the terminal.
	ChatSendCommand
	// ChatSendFailed: the server could not be asked.
	ChatSendFailed
	// ChatSendHeld: the text went to the terminal, and Enter didn't: a turn began in the
	// moment between, and could be at a prompt, where Enter would answer and the paste is
	// dropped.
	ChatSendHeld
	// ChatSendChanged: the server kept a send or an interrupt back, as the agent's own
	// record said it was doing something else than the app knew (ADR-0034). Nothing
	// reached the terminal.
	ChatSendChanged
	// ChatSendSwitching: a command of the model picker went, and its result has not come
	// in the record: the agent may be asking the user to confirm it, with no hook to say
	// so, where a paste is dropped and Enter answers (ADR-0024).
	ChatSendSwitching
	// ChatSendSwitchLost: no result of the picker's command came, and no prompt showed,
	// for as long as the app waits: sending goes again, and the user can look in the
	// terminal.
	ChatSendSwitchLost
	// ChatSendRunning: nothing else in the way, and the agent runs: a send waits for the
	// turn's end, as a prompt can take keys before its hook says it is there. An agent
	// with ChatInterrupt can be interrupted.
	ChatSendRunning
	// ChatSendImages: an image's path went to the terminal, and the server could not
	// confirm that the agent attached it, so what came after it, Enter too, didn't go
	// (ADR-0042).
	ChatSendImages
	// ChatSendUnconfirmed: the extension did not confirm receipt of the message.
	ChatSendUnconfirmed
	// ChatSendKeys: the agent runs and its process does not take Phroura's submit chord
	// (the server said keys): what the user wrote waits for the turn's end, or for the
	// chord in the settings (ADR-0098).
	ChatSendKeys
	// ChatSendRestart: Codex started before the chord went into its config.toml, which
	// it does not read again: sending as it runs waits till it starts again.
	ChatSendRestart
	// ChatSendLeft: the text went into the TUI's own box and was not submitted: a prompt
	// came, or the chord did nothing. It waits there for the user (protocol §6.20's
	// pasted), and Chat's box keeps its copy.
	ChatSendLeft
	// ChatQueueDelivered: a withdraw came as what was queued went to the agent: nothing
	// came back (protocol §6.34).
	ChatQueueDelivered
	// ChatQueueLeft: a withdraw stopped at a prompt, with some of what it pulled back
	// still in the TUI's box (left).
	ChatQueueLeft
	// ChatQueueUnknown: withdrawal did not finish and may have left terminal text.
	ChatQueueUnknown
	// ChatModelConflict: OpenCode's TUI and its session disagree on the model.
	ChatModelConflict
	ChatModelChanged
	// ChatSendPromptMissed: an answer from the prompt's panel was kept back, and the
	// prompt is gone or shows as the terminal's rows now, where the panel can't say so.
	ChatSendPromptMissed
	// ChatSendPromptUnsure: an answer from the prompt's panel may or may not have gone
	// in, and the prompt is gone or shows as the terminal's rows now.
	ChatSendPromptUnsure
)

// ChatModelState is the agent's model settings as its record last said them (protocol
// §6.13's model), for the Chat's picker (ADR-0024). Each field comes from the last record
// that told it, "" while none did; all of it comes from the agent, untrusted.
type ChatModelState struct {
	// ID is the model's id, Name the name the agent shows it by.
	ID, Name string
	// Effort is the level of thinking: the one the last request went with, or the one the
	// user set since, auto among them.
	Effort string
	// Planner and Executor are the Orchestrator's roles while ID is
	// proto.ChatModelOrchestrator (agy, ADR-0090), zero otherwise; untrusted.
	Planner, Executor proto.ChatModelRole
	// Ultracode says that the agent runs dynamic workflows on every task.
	Ultracode bool
	// Speed is Claude's fast mode, "fast" or "standard", or Codex's service tier,
	// "standard", "priority" or "ultrafast" (protocol §6.13, ADR-0103); "" while
	// nothing said it.
	Speed string
	// Window is the context window in tokens; 0 means unknown. It comes from the
	// agent and is untrusted.
	Window int
}

// ChatContext is what the agent last said of its context, untrusted.
type ChatContext struct {
	Used int
	// UsedKnown distinguishes a reported zero from unknown usage, as after compaction.
	UsedKnown bool
}

// ChatCompaction is what Claude's Phroura plugin last said of the context
// window of the record shown (agent.context, ADR-0038). Known is false
// without a report; Threshold is 0 when AutoCompact is off. Untrusted.
type ChatCompaction struct {
	Known         bool
	Window        int // the model's window
	CompactWindow int // the window auto-compaction measures against
	AutoCompact   bool
	Threshold     int
	// Categories is what the context is made of, as the plugin last broke it
	// down (§5.5): nil when it did not. Only the data tab shows it (ADR-0101).
	Categories []proto.ContextCategory
}

// ChatImageKey is an image a tool's result in a Chat carries (ADR-0039), or a
// message of the user's (ADR-0041): the row, by its offset and the result's toolId,
// "" for the user's, and which of its images, from 0 (protocol §6.17).
type ChatImageKey struct {
	Offset int64
	ToolID string
	N      int
}

// ChatImageState is how far the app got with an image of a Chat.
type ChatImageState int

const (
	// ChatImageLoading: on its way from the server, or being decoded.
	ChatImageLoading ChatImageState = iota
	// ChatImageReady: Thumb shows it.
	ChatImageReady
	// ChatImageFailed: the server had no image there, it was too large, or it
	// didn't decode. It isn't asked for again while the Chat holds it.
	ChatImageFailed
)

// ChatImage is an image of a Chat as the app has it, in memory only (AGENTS.md
// invariant 3). The app fills it; the view shows it.
type ChatImage struct {
	State ChatImageState
	// Thumb is the image made small for its tile. Full is all of it, decoded for
	// the full-window view while that shows it, nil otherwise.
	Thumb, Full *ui.Bitmap
	// Width and Height are the image's own, in pixels; Format is its kind, as
	// "png"; Size how many bytes it is.
	Width, Height int
	Format        string
	Size          int64
}

// ChatAttachMost is the most files one message carries (ADR-0025).
const ChatAttachMost = proto.MaxChatAttachments

// ChatAttachState is where an attachment's upload is.
type ChatAttachState int

const (
	// ChatAttachUploading: on its way to the server, Done of Size bytes there.
	ChatAttachUploading ChatAttachState = iota
	// ChatAttachReady: on the server, to go with the next send.
	ChatAttachReady
	// ChatAttachFailed: the upload failed or was cut off; nothing goes while it is in
	// the box, and the user removes it.
	ChatAttachFailed
)

// ChatAttachment is a file the user added to a Chat's box, to go with the next send
// (ADR-0025). The app adds, uploads and removes them; the view shows them as cards.
type ChatAttachment struct {
	// ID is the app's, unique within the pane, for DoChatAttachRemove.
	ID int
	// Name is the local file's base name, Size its length and Done how much of it
	// reached the server.
	Name       string
	Size, Done int64
	State      ChatAttachState
	// Image says that the agent takes it as an image (by its name), and Thumb is the
	// image decoded on this machine, whole, for the card and the full-window view
	// (ADR-0041), nil while not, or if it can't be; Format is its kind, as "png".
	Image  bool
	Thumb  *ui.Bitmap
	Format string
}

// ChatAttachReadyAll says that the attachments can go with a send: none on its way,
// none failed.
func ChatAttachReadyAll(as []ChatAttachment) bool {
	for _, a := range as {
		if a.State != ChatAttachReady {
			return false
		}
	}
	return true
}

// ChatCommandList is what the app read of chat.commands for a Chat's box popup
// (ADR-0131, protocol §6.39).
type ChatCommandList struct {
	// Loading says that a read is on its way: what came before stays meanwhile.
	Loading bool
	// Read says that a read came back. Result holds it, or Failed says that it
	// failed: the call, an invalid result, or no such agent in the pane (Result's
	// Reason; Result is then empty).
	Read, Failed bool
	Result       proto.ChatCommandsResult
	// At is when the last read came back, by this machine's clock: a list with
	// Result.Refreshing is read again proto.ChatCommandsRefreshMs after it.
	At time.Time
}

// ChatFileList is what the app read of chat.files for a Chat's @ popup (protocol
// §6.40).
type ChatFileList struct {
	// Want is the query of the read on its way, while Loading.
	Want    string
	Loading bool
	// Query is the query the rest is of, once Read; Failed as ChatCommandList's.
	Query        string
	Read, Failed bool
	Root         string
	Files        []proto.ChatFile
	Complete     bool
}

// ChatPane is a session's Chat (ADR-0023). The app fills it from the server on the UI
// thread, and the view keeps its place and what is open in it. Nothing of it reaches
// the disk (AGENTS.md invariant 3).
type ChatPane struct {
	// Available: the agent told its record (a hook), so Chat can show. On: it shows
	// in place of the terminal, as the user chose.
	Available, On bool
	// Agent is the kind of agent whose record it is.
	Agent string
	Phase ChatPhase
	// More says that older rows lie before what is loaded, and Paging that they
	// are on their way.
	More, Paging bool
	// Dir is where the agent works, a clean absolute path on the server, and Branch
	// the git branch there, "" outside a repository or while not known: what its
	// record says last (protocol §6.13), else the session's directory with no branch.
	// Both come from the agent, untrusted. Home is the server's home, for Dir to show
	// from "~".
	Dir, Branch, Home string
	// AgentModel is the agent's model settings, as its record says last.
	AgentModel ChatModelState
	// Context is the last request's usage after the last compaction.
	Context ChatContext
	// Compaction is the plugin's report, kept apart from Context: the
	// record's rows don't carry it, so a reset of the rows keeps it.
	Compaction ChatCompaction
	// BarStats is the conversation's stats summary for the info bar (ADR-0104), nil
	// while none has come or the bar shows nothing of it. BarTurn is its latest turn
	// as the turns' summaries tell (protocol §6.22), nil likewise. The app fills both.
	BarStats *ChatBarStats
	BarTurn  *proto.Turn
	// ModelOptions is the catalog for the active pane. nil means it is unavailable.
	ModelOptions []proto.ChatModelOption
	// ModelRoles are the Orchestrator's Planner and Executor candidates, from the last
	// catalog read (agy, ADR-0090); nil when it has none.
	ModelRoles *proto.ChatModelRoleOptions
	// Mode is the agent's TUI mode as the last read told (agy: auto, plan,
	// accept-edits), untrusted; the box shows only the ones it knows (ADR-0100).
	Mode           string
	ModelMenuReady bool
	ModelConflict  bool
	ModelsLoading  bool
	// Prompt is the agent's prompt on the screen, while the session waits.
	Prompt ChatPrompt
	// SwarmBoard is the board of the conversation's swarm that its subagents tab
	// shows, nil while it shows none (ADR-0110 §6).
	SwarmBoard *SwarmBoard
	// blocked are agy's subagents waiting for the user's approval, as the screen
	// showed them last (ADR-0110 §7), made safe: empty while none waits.
	blocked []proto.PaneBlocked
	// Images are the images of tools' results the app took for the list's tiles
	// (ADR-0039), by their keys; a key not in it is one the view asks for as its
	// tile shows.
	Images map[ChatImageKey]*ChatImage
	// Draft is what the user is writing to the agent. The view edits it; the app
	// empties it as the text goes to the terminal, and only then.
	Draft string
	// PromptWords is the other answer the user writes in a prompt's panel (ADR-0124).
	// The view edits it; the app empties it as it answers the prompt, and moves it into
	// Draft when the prompt goes with it unsent.
	PromptWords string
	// Inserts are texts the user put into the box from elsewhere, as a path or a
	// commit (§9.16): Insert adds them, and the box takes them at its caret as it
	// is next built, emptying them.
	Inserts []string
	// caret is where the box's caret was as it was last built, in runes, and caretIn
	// says that the keyboard was in it: where Inserts go.
	caret   int
	caretIn bool
	// Attachments are the files that go with the next send, in the order added
	// (ADR-0025). The app keeps them, and empties them as Draft goes.
	Attachments []ChatAttachment
	// Commands and Files are what the box's popup lists (ADR-0131): the app reads
	// them on DoChatCommands and DoChatFiles, and empties them as the Chat goes on
	// to another record or process.
	Commands ChatCommandList
	Files    ChatFileList
	// Shell is the Chat's quick shell (ADR-0134): the commands the user ran from the
	// box's command mode and what its completion lists. See ChatShell.
	Shell ChatShell
	// Send is what stands in the way of sending, and Sending says that a send is on
	// its way: the box takes no other till it lands.
	Send    ChatSend
	Sending bool
	// PromptSaid is what came of an answer the panel gave, where the panel can't say it
	// (the prompt went, or shows as the terminal's rows), for a while: the status line
	// says it, over the wait. ChatSendReady while there is nothing to say.
	PromptSaid ChatSend
	// Steer says whether the agent's process takes Phroura's submit chord, which lets
	// what the user writes go as it runs, into its TUI's own queue (protocol §6.5's
	// steer, ADR-0098): proto.SteerReady, SteerRestart or SteerSetup; "" for an agent
	// without ChatSteer, or while not known.
	Steer string
	// Queue is what the agent's TUI holds to send, as the server last told (protocol
	// §6.13's queue): the items' text is the agent's, untrusted. Empty while nothing
	// waits or nothing was told.
	Queue proto.ChatQueue
	// Suggestion is the prompt the agent offers in its own empty box, as the server
	// last told (protocol §6.13's suggestion, ADR-0119): the agent's, made safe as it
	// came (SetSuggestion). "" while there is none.
	Suggestion string
	// Recap is the catch-up the agent drew only in its TUI, as the server last told
	// (§6.13's recap), and RecapAt when it came: the list ends in it (SetRecap). Empty
	// while there is none.
	Recap   proto.ChatRecap
	RecapAt time.Time
	// Sent counts the sends that reached the terminal: the app adds one as it empties
	// Draft. A box built before the last still holds what went (sentSeen).
	Sent int
	// promptFocus says that the keyboard was in the prompt as it last showed, to
	// come back to the list as it goes; promptEnter that the list took Enter, which
	// goes into the prompt. promptIn says that the user went in, by Enter or a click,
	// to the prompt that came at promptAt: till then the prompt's terminal takes no
	// input at all, Tab passing it by.
	promptFocus, promptEnter, promptIn bool
	promptAt                           time.Time
	// promptBack says that the prompt went with the keyboard in it and the box empty:
	// the box takes the keyboard as it is built.
	promptBack bool
	// promptNative says that the prompt showed as a panel of the Chat's own in the last
	// frame (ADR-0124): another in its place keeps the keyboard in it. promptLeave says
	// that Esc in the panel asked to go back to the list, which takes the keyboard as
	// the Chat is built.
	promptNative, promptLeave bool
	// promptRefocus puts the keyboard back on the panel's options in the next frame: the
	// button that had it gave way to its spinner.
	promptRefocus bool
	// fillEnd says that the agent's suggestion went into the box: the caret goes after
	// it as the box is built (ADR-0119).
	fillEnd bool
	// dockH is how tall the box under the list was in the last frame. lastSent is
	// what the user last sent, which Up brings back into an empty box.
	dockH    float32
	lastSent string
	// sentSeen is Sent as the box was last built: the box took Draft as the app left it.
	sentSeen int
	// pickerOpen says that the model picker shows (ADR-0024). modelQuery is what its
	// search field holds (ADR-0081), cleared as it opens; searchShown says that the
	// field showed in the last frame, so that it takes the keyboard as it shows.
	pickerOpen  bool
	modelQuery  string
	searchShown bool
	// pop is the box's popup of commands, skills and files (ADR-0131).
	pop chatPopState
	// shell is what the view keeps of the quick shell (ADR-0134): the box's command
	// mode, its panel and its completion.
	shell chatShellState
	// pick is what the picker has chosen since it opened, which goes as it closes
	// (ADR-0113); pickSpeed the speed its segmented control shows. orch is the
	// Orchestrator's roles as the picker chooses them: on, the card shows them in
	// place of the levels (ADR-0090).
	pick      chatPickDraft
	pickSpeed int
	orch      chatOrchDraft
	// begun says that the conversation of this record has begun as the Chat showed it:
	// something in it, a send that reached the agent (Sent past sentFrom), or the
	// agent's prompt. Till then the box waits in the middle under the agent's mark; once
	// it goes down, it stays there till another record takes this one's place. lifted
	// says that the box showed in the middle, so that its way down plays; liftKey starts
	// its animation anew, at where it is going, so that a Chat coming back empty is in
	// the middle at once. reset says that rows came by Reset since the Chat was last
	// built: they were in the record before it showed them, as it opened, showed again
	// or came back after the connection, and the box is where they put it at once.
	begun, lifted, reset bool
	sentFrom             int
	liftKey              int

	items []ChatItem
	// rows is all that was loaded, as the record has it, and tools where the items
	// hold each tool call.
	rows  []proto.ChatRow
	tools map[string]int

	// turns and entries are the turns of the items and the rows of the list
	// (ADR-0026), worked out again once the items change (laid false).
	turns   []chatTurn
	entries []chatEntry
	laid    bool

	list ui.ListState
	// replies: what the list keeps of the replies it has shown; results, of the
	// results of subagents their notices' cards have (ADR-0046).
	replies map[ChatKey]*chatReplyView
	results map[ChatKey]*chatResultView
	// room is how wide the list's rows are inside their margins, and roomX where
	// that starts in the window, as of a frame before: where the tables of replies
	// lay out (ADR-0137).
	room, roomX float32
	// mdTexts: what the list keeps of the other texts it shows as Markdown, the
	// plans and prompts of tool calls and the briefs of delegations (ADR-0107).
	mdTexts map[string]*mdText
	// open holds the items of the work the user opened, by their keys.
	open map[ChatKey]bool
	// cards says that a turn that changed files ends in a card of its changes
	// (ADR-0039), as the settings say: the list lays it out. more holds the turns
	// whose card the user opened to all its files, by their work's keys.
	cards bool
	more  map[ChatKey]bool
	// over says that nothing writes the record any more, though it doesn't say that
	// its last turn ended, and overAs how that turn ended (setOver).
	over   bool
	overAs chatTurnState
	// overUnsure says that over is only a guess (setOverUnsure).
	overUnsure bool
	// interrupted holds turns started by the user that returned from running to idle
	// without turnEnd or a reply, for agents whose record writes neither (ADR-0090 §3);
	// tailInterrupted remembers one seen before its USER_INPUT row arrived, the first
	// turn after the tailAfter there were then, and recentInterrupted tracks the turn
	// marked in the latest idle transition so a late Stop hook for a subsequent turn
	// never unmarks an earlier interrupted turn.
	interrupted          map[ChatKey]bool
	tailInterrupted      bool
	tailAfter            int
	recentInterrupted    ChatKey
	hasRecentInterrupted bool
	// agents is what the agent's own subagents and workflows are doing, as the
	// server last told (ADR-0044), and agentsMore the lists of them the user opened
	// past their first rows.
	agents     chatAgents
	agentsMore map[chatAgentsKey]bool
	// dels is what became of the rounds of delegations the conversation started or
	// took back, as the server last told (ADR-0045); delsOpen the folds of their
	// cards the user opened, and taskNotices the background tasks whose notices are
	// among the items, by the tasks' ids.
	dels        chatDels
	delsOpen    map[string]bool
	taskNotices map[string]bool
	// levels are how much of those cards shows, as the settings say (ADR-0060), and
	// cardFolds the cards and lines of them the user opened or folded, by key.
	levels    chatCardLevels
	cardFolds map[string]bool
	// Sub is the record of one of the agent's own subagents that the session's
	// subagents tab shows, as the user opened it (ADR-0067); nil shows the tab's list.
	Sub *ChatSub
	// InTab is, for the pane of such a record, the subagents tab's ID: what it asks
	// for goes there, and not to the conversation's Chat. "" for a conversation.
	InTab string
	// board is the snapshot of subagents.changed (ADR-0067), apart from agents and
	// dels: the subagents tab and the stack bar's chip read it.
	board chatBoard
	// work holds what the user chose of a turn's work, open or not, by its key: a
	// turn not in it is open while it runs and folded once it ends. segs holds the
	// segments the user opened, by their first item's key. touched holds the turns
	// the user opened or closed anything of: they don't fold by themselves as they
	// end (ADR-0026).
	work, segs, touched map[ChatKey]bool
	// segScroll keeps where the windows of open segments are scrolled, by their
	// segments' keys (ADR-0028).
	segScroll map[ChatKey]*ui.ScrollState
	// live is the key of the work of the turn that ran as the list was last built,
	// liveOn whether one did: as it ends it folds, or stays as the user left it.
	live   ChatKey
	liveOn bool
	// followAt is when the list follows its end again after the user opened or
	// closed something, which stays under the pointer meanwhile (S14).
	followAt time.Time
	// view is how tall the list was in the last frame, which an open segment takes a
	// part of at most (ADR-0028).
	view float32
	// userRow is how wide a row of a message of the user's was in a frame before:
	// as many of its images show as one line of the widest its bubble can be holds
	// (ADR-0041). 0 till a row with images was laid out.
	userRow float32
	// copied and copiedPart: the copy button that last copied, as of copiedAt.
	copied     ChatKey
	copiedPart int
	copiedAt   time.Time
	// linkOpen: the link linkURL, to linkHost, waits for the user's word (§3.2 rule 7).
	linkURL, linkHost string
	linkOpen          bool
}

// ForgetLiveModel drops the selection and menu that belonged to a previous
// pane, connection or conversation, including a picker that is still open.
func (p *ChatPane) ForgetLiveModel() {
	p.AgentModel = ChatModelState{}
	p.ModelOptions = nil
	p.ModelsLoading, p.ModelMenuReady, p.ModelConflict, p.pickerOpen = false, false, false, false
	p.ModelRoles, p.Mode, p.orch, p.pick = nil, "", chatOrchDraft{}, chatPickDraft{}
}

// Items are the rows the list shows, for tests and the app.
func (p *ChatPane) Items() []ChatItem { return p.items }

// Rows are what is loaded, as the record has it.
func (p *ChatPane) Rows() []proto.ChatRow { return p.rows }

// TurnInterrupted reports whether turn i currently stands interrupted.
func (p *ChatPane) TurnInterrupted(i int) bool {
	p.laidOut()
	return i >= 0 && i < len(p.turns) && p.turns[i].state == chatTurnInterrupted
}

// LastTurnInterrupted reports whether the last turn currently stands interrupted.
func (p *ChatPane) LastTurnInterrupted() bool {
	p.laidOut()
	return len(p.turns) > 0 && p.turns[len(p.turns)-1].state == chatTurnInterrupted
}

func (p *ChatPane) chatSpec() proto.AgentSpec {
	spec, _ := proto.LookupAgent(p.Agent)
	return spec
}

// ReadOnly reports whether the agent's Chat has no composer.
func (p *ChatPane) ReadOnly() bool {
	return !p.chatSpec().ChatSend
}

// CanInsert says whether the box takes text from elsewhere now (§9.16): the Chat
// shows with a box, and no send is on its way, which takes what the box holds.
func (p *ChatPane) CanInsert() bool {
	return p.On && !p.ReadOnly() && !p.Sending
}

// Insert puts s into the box at its caret as the box is next built, a space
// either side where the text there has none, and reports whether the box takes
// it: not while CanInsert says no.
func (p *ChatPane) Insert(s string) bool {
	if s == "" || !p.CanInsert() {
		return false
	}
	p.Inserts = append(p.Inserts, s)
	return true
}

// takeInserts puts what Insert kept into draft at caret, an offset in runes,
// and returns the text and where the caret goes: after what went in.
func takeInserts(draft string, caret int, inserts []string) (string, int) {
	r := []rune(draft)
	caret = min(max(caret, 0), len(r))
	for _, s := range inserts {
		if caret > 0 && !unicode.IsSpace(r[caret-1]) {
			s = " " + s
		}
		if caret == len(r) || !unicode.IsSpace(r[caret]) {
			// At the end too: what the user writes next is a word of its own.
			s += " "
		}
		in := []rune(s)
		r = append(r[:caret], append(in, r[caret:]...)...)
		caret += len(in)
	}
	return string(r), caret
}

// EnterPrompt records that the user went into the prompt that shows now, armed, by
// Enter or a click (§3.2 rule 8): keys the terminal takes are for it till another is
// armed in its place (PromptEntered).
func (p *ChatPane) EnterPrompt() { p.promptIn, p.promptAt = true, p.Prompt.Since }

// PromptEntered says that the user went into the prompt that shows now. One armed
// anew since, as another in place, is not gone into, even before a frame takes the
// keyboard back from the one before (DESIGN §9.20).
func (p *ChatPane) PromptEntered() bool {
	return p.promptIn && p.promptAt.Equal(p.Prompt.Since)
}

func (p *ChatPane) promptOpen() bool {
	return p.Prompt.Open && p.chatSpec().ChatPrompt
}

// chatRowClean makes a row of an agent's record safe to show (§3.2 rule 7): all of
// its text comes from the agent and what it read.
func chatRowClean(r proto.ChatRow) proto.ChatRow {
	r.Text = textsafe.Reading(r.Text)
	r.Tool = textsafe.Line(r.Tool, proto.MaxChatToolBytes)
	r.Summary = textsafe.Line(r.Summary, proto.MaxChatSummaryChars)
	r.Title = textsafe.Line(r.Title, proto.MaxChatSummaryChars)
	r.Patch = textsafe.Reading(r.Patch)
	if r.Task != nil {
		task := *r.Task
		task.Status = textsafe.Line(task.Status, proto.MaxChatTaskStatus)
		task.Result = textsafe.Reading(task.Result)
		r.Task = &task
	}
	return r
}

// SetSuggestion takes the suggestion the server told of (ADR-0119).
func (p *ChatPane) SetSuggestion(s string) {
	p.Suggestion = textsafe.Line(s, proto.MaxChatSuggestionBytes)
}

// SetRecap takes the recap the server told of (ADR-0119), as it came at now: a new
// one says when, and the list's end changes with it.
func (p *ChatPane) SetRecap(r proto.ChatRecap, now time.Time) {
	r.Text, r.Next, r.Truncated = textsafe.Reading(r.Text), textsafe.Reading(r.Next), false
	if r.Text == "" {
		r = proto.ChatRecap{}
	}
	if r == p.Recap {
		return
	}
	if r.Text != p.Recap.Text {
		p.RecapAt = now
	}
	p.Recap = r
	p.laid = false
}

// chatRowShows says whether a row gets a place in the list. What this version doesn't
// know it skips (protocol §6.13), as a turn's end with nothing to say about it.
func chatRowShows(r *proto.ChatRow) bool {
	switch r.Kind {
	case proto.ChatKindUser, proto.ChatKindText, proto.ChatKindThinking, proto.ChatKindToolUse, proto.ChatKindToolResult:
		return true
	case proto.ChatKindNotice:
		switch r.Notice {
		case proto.ChatNoticeTurnEnd, proto.ChatNoticeInterrupted, proto.ChatNoticeCompacted, proto.ChatNoticeSkipped, proto.ChatNoticeWake,
			proto.ChatNoticeToPlanner, proto.ChatNoticeToExecutor:
			return true
		case proto.ChatNoticeAPIError, proto.ChatNoticeCommand, proto.ChatNoticeTask, proto.ChatNoticeInfo, proto.ChatNoticeRecap:
			return r.Text != ""
		}
	}
	return false
}

// add puts r at the end of the items: a result into its call, if that is loaded.
func (p *ChatPane) add(r *proto.ChatRow) {
	if !chatRowShows(r) {
		return
	}
	p.laid = false
	if r.Kind == proto.ChatKindNotice && r.Notice == proto.ChatNoticeTask && r.Ref != "" {
		if p.taskNotices == nil {
			p.taskNotices = map[string]bool{}
		}
		p.taskNotices[r.Ref] = true
	}
	if r.Kind == proto.ChatKindToolResult {
		if i, ok := p.tools[r.ToolID]; ok && r.ToolID != "" && p.items[i].Result == nil {
			p.items[i].Result = r
			return
		}
	}
	if r.Kind == proto.ChatKindToolUse && r.ToolID != "" {
		if p.tools == nil {
			p.tools = map[string]int{}
		}
		p.tools[r.ToolID] = len(p.items)
	}
	p.items = append(p.items, ChatItem{ChatRow: *r})
}

// rebuild works the items out anew from the rows.
func (p *ChatPane) rebuild() {
	p.items, p.tools, p.taskNotices, p.laid = p.items[:0], nil, nil, false
	for i := range p.rows {
		p.add(&p.rows[i])
	}
}

// Reset replaces what the pane holds with rows, the end of the record.
func (p *ChatPane) Reset(rows []proto.ChatRow) {
	p.rows = make([]proto.ChatRow, len(rows))
	for i, r := range rows {
		p.rows[i] = chatRowClean(r)
	}
	p.items, p.replies, p.results, p.reset = nil, nil, nil, true
	p.interrupted, p.tailInterrupted, p.recentInterrupted, p.hasRecentInterrupted = nil, false, ChatKey{}, false
	p.tailAfter = 0
	p.rebuild()
}

// Clear forgets what the pane holds of a record, for another to take its place: the
// same offsets in that one are other rows, and none of them was opened.
func (p *ChatPane) Clear() {
	p.Reset(nil)
	p.open, p.copied, p.copiedPart, p.copiedAt = nil, ChatKey{}, 0, time.Time{}
	p.work, p.segs, p.touched, p.segScroll, p.live, p.liveOn = nil, nil, nil, nil, ChatKey{}, false
	p.more, p.Images = nil, nil
	p.agents, p.agentsMore = chatAgents{}, nil
	p.dels, p.delsOpen, p.cardFolds = chatDels{}, nil, nil
	p.unlift()
}

// unlift puts a Chat's box back to how one with nothing in it starts, with nothing to
// play: no conversation begun, nor any way down from the middle.
func (p *ChatPane) unlift() {
	p.begun, p.lifted, p.sentFrom = false, false, p.Sent
	p.liftKey++
}

// Entries are the rows of the list, for tests: worked out from the items as they
// last changed.
func (p *ChatPane) laidOut() []chatEntry {
	if !p.laid {
		p.layout()
	}
	return p.entries
}

// Append adds rows that came after all there is.
func (p *ChatPane) Append(rows []proto.ChatRow) {
	started := false
	for _, r := range rows {
		c := chatRowClean(r)
		if chatRowShows(&c) && (c.Kind == proto.ChatKindUser || c.Kind == proto.ChatKindNotice && (c.Notice == proto.ChatNoticeTask || c.Notice == proto.ChatNoticeWake)) {
			started = true
		}
		p.rows = append(p.rows, c)
		p.add(&c)
	}
	if started {
		p.hasRecentInterrupted = false
	}
	if p.tailInterrupted && started {
		p.tailInterrupted = false
		p.markTailTurnInterrupted()
	}
}

// ReplaceTail applies a streamed update while keeping earlier rows and selection keys.
// What a reply or result shows as was worked out from its text, which the update
// changes under the same key: that goes, and is worked out anew as it shows.
func (p *ChatPane) ReplaceTail(start int64, rows []proto.ChatRow) {
	last := len(p.rows)
	for last > 0 && p.rows[last-1].Offset >= start {
		last--
	}
	p.rows = p.rows[:last]
	for key := range p.replies {
		if key.Offset >= start {
			delete(p.replies, key)
		}
	}
	for key := range p.results {
		if key.Offset >= start {
			delete(p.results, key)
		}
	}
	for _, row := range rows {
		p.rows = append(p.rows, chatRowClean(row))
	}
	p.rebuild()
}

// Prepend adds rows that lie before all there is, from a page of history. A result
// shown alone goes into its call as the call arrives, so that the items are worked
// out anew. The list keeps its place by the items' keys.
func (p *ChatPane) Prepend(rows []proto.ChatRow) {
	if len(rows) == 0 {
		return
	}
	first := int64(-1)
	if len(p.rows) > 0 {
		first = p.rows[0].Offset
	}
	merged := make([]proto.ChatRow, 0, len(rows)+len(p.rows))
	for _, r := range rows {
		if first < 0 || r.Offset < first {
			merged = append(merged, chatRowClean(r))
		}
	}
	// An interrupt still to come is of the first turn after as many as there were:
	// the older ones come ahead of them.
	before := 0
	if p.tailInterrupted {
		p.laidOut()
		before = len(p.turns)
	}
	p.rows = append(merged, p.rows...)
	p.rebuild()
	if p.tailInterrupted {
		p.laidOut()
		p.tailAfter += len(p.turns) - before
	}
}
