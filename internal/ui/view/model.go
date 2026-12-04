// Package view builds Phroura's window from a model of what it shows
// (docs/DESIGN.md §2, §3, §9, §11): the title bar, the three panes, the
// activity drawer, the request cards, the status bar and the settings
// page.
//
// A view draws the model and changes only the parts of it that are the
// view's own, as which tab is chosen or whether the drawer is expanded.
// What the user decides about the server (a request allowed, a session
// opened) goes out through Model.Do; what fills the model (connections,
// sessions, the agents' requests) comes from elsewhere, on the main thread
// (AGENTS.md invariant 8).
//
// Text in the model that came from an agent or the server is kept as it
// came: the views make it safe as they show it (§3.2 rule 7).
package view

import (
	"image"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"phroura/internal/gitgraph"
	"phroura/internal/panes"
	"phroura/internal/proto"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/widget"
)

// Page is what the window shows between its title bar and status bar.
type Page int

const (
	PageMain     Page = iota // the three panes
	PageSettings             // the settings page (§11), in place of the left column and center
)

// NoticeLevel is an application toast's severity (§9.6).
type NoticeLevel int

const (
	NoticeInfo NoticeLevel = iota
	NoticeError
	// The other levels of an agent's notification (protocol §5.5 notify).
	NoticeSuccess
	NoticeWarning
)

// NoticeText is one of the fixed texts an application toast can say: the
// view says it in the window's language. The download notices carry a
// string, Notice.Arg, a file's name or the copy's local path; an agent's
// notices carry what the agent sent as its notification or its
// clipboard's label, never the clipboard's text (AGENTS.md invariant 3).
// The view shows all of them as untrusted text (§3.2 rule 7).
type NoticeText int

const (
	NoticeNewCommand        NoticeText = iota + 1 // the agent's launch command is not usable
	NoticeNewUnavailable                          // no helper (channel B) or no tmux to create a session with
	NoticeNewFailed                               // the server failed to create the session
	NoticeResumeInvalid                           // no such agent, or the conversation's ID is invalid
	NoticeResumeCommand                           // the agent's resume command is not usable
	NoticeCloseUnavailable                        // no helper or no tmux to end the session with
	NoticeCloseFailed                             // the server failed to end the session
	NoticeRenameUnavailable                       // no helper or no tmux to rename the session with
	NoticeRenameName                              // the new name is invalid or taken
	NoticeRenameFailed                            // the server failed to rename the session
	NoticeHistoryFailed                           // the server failed to list the agents' conversations
	// The user's download of a server file (§9.11.3, §9.16): it began, as
	// the user chose where to save it; it is saved, the toast offering to
	// show the copy in its folder (DoRevealDownload); it failed.
	NoticeDownloading    // Arg: the file's name
	NoticeDownloaded     // Arg: the copy's local path
	NoticeDownloadFailed // Arg: the file's name
	// The user's new tunnel (§9.11.6) could not be opened: no connection,
	// or the server or SSH refused it. The panel's form says it too; the
	// toast is for a panel closed before the answer came.
	NoticeTunnelUnavailable
	NoticeTunnelFailed
	// An agent's notification shown in the window (protocol §5.5
	// notify, §9.6): Session the agent's, Title its title, Arg its body,
	// More how many later ones merged into it; Key the session's group,
	// so a merged one takes the earlier one's place.
	NoticeAgent
	// The user copied an agent's text from its card (§9.5): Arg its
	// label, Count its characters.
	NoticeClipboard
	// An agent's file request ended as the folder it named is not on the
	// server (any more): the card the user chose files on is gone.
	NoticePickDest
	// A paste upload (§9.12) did not reach the input line: it failed (Arg:
	// its first file's name); it held a folder; a file could not be read
	// on this computer; the connection was down; the path could not be
	// typed safely. NoticeUploadNoImage: the command palette's upload found
	// no image on the clipboard.
	NoticeUploadFailed
	NoticeUploadFolder
	NoticeUploadRead
	NoticeUploadOffline
	NoticeUploadPath
	NoticeUploadNoImage
	// The user copied an image (§9.11.4), or that failed.
	NoticeImageCopied
	NoticeImageCopyFailed
	// Reading a commit's message to copy it failed (§9.8).
	NoticeCommitCopyFailed
	// Files attached to a Chat went past ChatAttachMost (Count): those past it
	// were left out (ADR-0025).
	NoticeChatAttachMost
	// The window zoomed to Count percent, by a key (ADR-0026).
	NoticeZoom
	// Creating a Git worktree finished (Arg is its name).
	NoticeWorktreeCreated
	// Removing a Git worktree finished (Arg is its name).
	NoticeWorktreeRemoved
	// Creating or removing a Git worktree failed.
	NoticeWorktreeFailed
	// Removing a Git worktree failed because uncommitted changes exist.
	NoticeWorktreeDirty
	// Deleting a removed worktree's branch failed because commits are unmerged.
	NoticeWorktreeUnmerged
	// A worktree write was rejected because another Git write is running in the repo.
	NoticeWorktreeBusy
	// Removing a worktree was rejected because its branch or HEAD changed before running.
	NoticeWorktreeChanged
	// Removing a worktree was rejected because an active session or pane uses its directory.
	NoticeWorktreeInUse
	// A worktree was removed, but deleting its branch failed and the branch was kept.
	NoticeWorktreeRemovedBranchKept
	// A worktree was created, but a .gitignore rule re-includes .phroura/
	// (Arg is its name).
	NoticeWorktreeCreatedNotIgnored
	// A worktree was removed and its former branch needs checking (Arg is the branch).
	NoticeWorktreeRemovedBranchUncertain
	// A worktree was removed with an unrecognized warning.
	NoticeWorktreeRemovedWarning
	// The coordinator text was not saved: too long, control characters or the
	// channel token (ADR-0130).
	NoticeCoordinatorSystem
	// Saving a table of a Chat as CSV failed (ADR-0137; Arg: the file's name).
	// It is saved as a download is, with NoticeDownloaded.
	NoticeSaveFailed
)

// Notice is a toast the app asks the view to show (§9.6).
type Notice struct {
	Level NoticeLevel
	Text  NoticeText
	// Arg is what a download notice names, by its Text.
	Arg string
	// Area is what a NoticeZoom zoomed, to Count percent.
	Area ZoomArea
	// Key ties the notices of one download together: a notice replaces
	// the toast of an earlier one with the same Key, as "saved" replaces
	// "downloading". An agent's notification's Key is its session's
	// merge group. Empty for the others.
	Key string
	// For an agent's notices: the session ("" when unknown), the
	// notification's title, the clipboard text's length and how many
	// notifications merged into this one.
	Session, Title string
	Count, More    int
}

// Model is what the window shows.
type Model struct {
	// Notices are the toasts to show: the app appends them on the UI
	// thread, and Window shows and clears them in its next frame.
	Notices []Notice
	// zoomMost is the most the window zooms as of its last frame, holding its
	// content at Layout.MinWindow; 0 before one (ADR-0026).
	zoomMost float32
	// zoomFocus is the zoom the zoom keys change, of what has the keyboard as of the
	// frame being built (ADR-0029); pinch is how far a pinch of pinchArea's, its last
	// at pinchAt, has zoomed toward its next step.
	zoomFocus, pinchArea ZoomArea
	pinch                float32
	pinchAt              time.Time

	Page Page
	Host Host
	// Update is the dev channel's (ADR-0036); UpdateOff in other builds.
	Update Update
	Panes  widget.Panes

	// Start shows the start page in the terminal island in place of the
	// tabs (§9.14, §9.15): until the window's connection first comes up,
	// while it is made and when it failed. The status bar tells its state.
	Start bool
	// ListHeld keeps the session list back after the first connection until
	// the server told all of it (§9.13): the sessions and the projects of
	// history appear together, not one after the other.
	ListHeld bool
	// Hosts is the host list of the start page and of the title bar's
	// switcher (§9.14).
	Hosts HostList
	// Servers are the window's servers while it has two or more (ADR-0088,
	// §9.13), in the left column's order, each with the model its App keeps:
	// this one is the current server's among them. The app sets them before
	// each frame; nil while the window has one server or none.
	Servers []ServerSection

	// Groups are the left column's groups (§9.13, ADR-0032): the projects,
	// the pinned first in the user's order and the others by name, then
	// Other while it has sessions.
	Groups []Group
	// SessionRoles holds the recognized roles of this server's live sessions
	// by tmux name. Resumable rows take their role from Group.Resumes.
	SessionRoles map[string]string
	// CoordinatorSynced says serve has acknowledged the current launch settings.
	CoordinatorSynced bool
	// SessionsOnly lists only the projects with session rows and the pinned
	// ones, the others folded under a line at the list's end (ADR-0116,
	// ADR-0117): the server's switch, kept with its projects.
	SessionsOnly bool
	// WorktreeSessions counts live sessions currently occupying each worktree
	// path based on real pane/agent working directories, independent of
	// sidebar child-session grouping.
	WorktreeSessions map[string]int
	// ProjectCandidates are the folders the add-project popover offers
	// (ADR-0032): those of Other's sessions, by name, then those of recent
	// agent conversations in no project, newest first.
	ProjectCandidates []ProjectCandidate
	// Mounted is the tab order, flattened in preorder when Layout is present.
	// Shown is the focused stack's active member, "" for none. Only the
	// methods in panes.go write these projections (ADR-0015).
	Mounted []string
	Shown   string
	// Layout nil preserves the legacy single stack and its element identities.
	Layout   *panes.Layout
	TermFont TerminalFont
	// center is the window's center (ADR-0089), which the window's models share:
	// the tree of stacks and what the view keeps of building it. win makes one of
	// this model alone till a Shell gives it the window's. server is the key its
	// server goes by there (localstate.HostKey).
	center *Center
	server string
	// Branch is the git branch of the shown session's directory, "" for
	// none, and BranchSync how it stands to its upstream: the focus stack's
	// tab bar shows them (ADR-0031).
	Branch     string
	BranchSync GitSync
	// Terminal builds session's terminal into slot, which is
	// laid out, and returns the element that takes the keys: it is called
	// once per stack, each with the member the stack shows. The terminal
	// pads itself (theme's Terminal.Padding, terminal.Options.Padding), so
	// that a click on the padding is on it. The focus stack's gets the focus
	// as it appears, and back when the user collapses the drawer
	// (docs/DESIGN.md §8). Nil leaves the island empty.
	Terminal func(c *ui.Context, slot ui.Element, session string) ui.Element
	// ShowLinkToasts shows what opening a link came to, from where no terminal is
	// built to do that: a Chat. Nil shows none.
	ShowLinkToasts func(c *ui.Context)
	// TermSize is the terminal's size in cells, for the status bar.
	TermSize struct{ Cols, Rows int }
	// Search is the terminal's search bar (§9.12).
	Search TermSearch
	// Chats are the sessions whose agents told their records, by name (ADR-0023). The
	// app owns the map and what comes from the server.
	Chats map[string]*ChatPane
	// Upload is the card of the paste upload going to a session a stack shows
	// (§9.12), nil when it has none or it is too young to show.
	Upload *UploadCard

	// Right is the right island's tabs of the shown session (§9.11).
	Right RightPane
	// Docs are this server's files, images and Git tabs in the center
	// (ADR-0108): the app keeps them as it does a session's right tabs, and
	// the tree's stacks name them (panes.Stack.Docs, by docName). Chosen goes
	// unused.
	Docs RightPane
	// OpenAsk asks where a file or a Git tab the user opened goes (ADR-0108
	// §3), nil while nothing is asked: the app sets it, and the view answers
	// with DoOpenWhere and clears it.
	OpenAsk *OpenAsk
	// Picker is the folder picker the new session popover opens (§9.13) while
	// it shows, nil otherwise: the view asks for a folder with DoPickerGo,
	// the app fills it in, and the view sets it back to nil as it closes.
	Picker *DirPicker
	// Complete is the "+" menu's completion of the path typed (§9.11.1)
	// while the menu shows, nil otherwise: the view asks for the layer
	// being typed with DoOpenComplete, the app lists it, and the view sets
	// it back to nil as the menu closes.
	Complete *PathCompletion
	// Unowned is what agents opened for no session the window could tell
	// (protocol §5.6 rule 1), oldest first: the right island's Unassigned
	// tab lists it under every session (§9.11.7).
	Unowned []Unowned
	// RightFocused and RightHovered: the keyboard's focus and the pointer are
	// in the right island, as of the frame just built. The automatic showing
	// reads them (§9.11.8); the view writes them.
	RightFocused, RightHovered bool
	// Capture is the preview a screenshot is capturing, nil when none.
	Capture *Capture
	// Mounts are the agent-driven web tabs that do not show: Window lays
	// them out where no one sees them, under what shows, for the agent's
	// clicks and screenshots to reach them (S19).
	Mounts []Mount
	// captured is the tab whose page captureMount mounted this frame, and
	// pageSlot the size a preview's page last showed at.
	captured string
	pageSlot ui.Rect
	// mounted are the tabs whose pages browserMounts laid out this frame.
	mounted map[string]bool

	// Activity is the agents' activity log (protocol §5.6 rule 4), oldest
	// first, and Pending their requests waiting for the user, in the order
	// they came (§3.2 rule 3).
	Activity []Activity
	Pending  []Request
	Drawer   Drawer
	// zoom is the full-window image view (§9.11.4), of a tab's image or of a
	// Chat's (ADR-0039).
	zoom imageZoomState
	// mdLink asks before a web address clicked in a file's Markdown preview opens
	// (ADR-0107 §2).
	mdLink mdLinkAsk
	// graph is the full-window history (§9.8).
	graph historyZoomState
	// tableZoom is the full-window table of a reply of a Chat's (ADR-0137).
	tableZoom tableZoomState

	// Ports are the server's listening ports the tunnel panel lists, by
	// number; nothing forwards them until the user asks (ADR-0094).
	Ports      []Port
	Tunnels    []Tunnel
	TunnelForm TunnelForm
	// Helper is the helper on the server (protocol §3): checked and
	// deployed as the connection comes up.
	Helper Helper
	// Usage is the status bar's usage of the agents' accounts (§9.21,
	// ADR-0043): an entry for each agent with any, in proto.UsageAgents'
	// order; nil while the setting is off or none is known.
	Usage []AgentUsage
	// UsagePage is the settings' usage group (§11.7, ADR-0096): a section
	// for each agent with limits to tell, every account in it.
	UsagePage UsagePage
	// SpendPage is the settings' analytics group (§11.9, ADR-0111).
	SpendPage SpendPage
	// ChannelA is the state of channel A, agents' way to the terminal
	// (protocol §5.1).
	ChannelA ChanAState
	// Ended holds the mounted sessions whose tmux session ended: their
	// island says so in place of the terminal (§9.12).
	Ended map[string]bool
	// NoSlot holds the mounted sessions the server would not open one more
	// session channel for (sshd's MaxSessions): they are not attached, and
	// nothing happened to them on the server, so their tabs stay remembered
	// and a reconnection tries them again (§9.12).
	NoSlot map[string]bool
	// NoTmux is set when the server has no tmux (channel B's hello): its
	// sessions end with the connection, and making, resuming, renaming
	// and closing sessions are off (§9.13).
	NoTmux bool

	Setup Setup
	// ServerCard asks which settings the server takes, while it has no
	// layer of its own and others have (ADR-0086 §6); nil otherwise.
	ServerCard *ServerCard

	// AgentModels are what the server said of each kind's models on this
	// connection, for the preset editor (ADR-0073); the app clears them at
	// each serve hello.
	AgentModels map[string]AgentModelCatalog

	Settings Settings

	// Closing asks what closing the window does (§9.19): the app sets it as
	// the window is about to close and Settings.CloseAction says to ask.
	// DoCloseWindow closes it, and DoHideToTray puts it in the tray.
	Closing bool
	// Unsaved asks before something the user chose loses the unsaved changes
	// of files being edited (ADR-0059): the app sets it instead of doing
	// that, and does it on DoUnsavedDiscard.
	Unsaved *Unsaved

	// Do carries out what the user chose; nil drops it.
	Do func(Action)

	// cardsSample is the conversation the Chat settings' sample of the cards shows
	// (§11.6), kept for what the user opened and folded of it.
	cardsSample *chatCardsSample
	// KeepKeyboard says that what changes before the next frame is not the user's
	// doing (a rename on the server, which an agent can do at will), so that frame
	// moves the keyboard for none of it (invariant 4). Set before the change; the
	// view clears it.
	KeepKeyboard bool
	// palette is the command palette (§9.9), and searchBar the terminal's
	// search bar (§9.12).
	palette   paletteState
	searchBar searchBarState
	forms     sessionForms
	// tunnels is the status bar's tunnel panel (§9.11.6).
	tunnels tunnelPanel
	// start and switcher: the host lists of the start page and of the
	// title bar (§9.14).
	start    hostsState
	switcher switcherState
	// history: the groups whose history is open, by directory.
	history map[string]bool
	// behind is set while the window builds this model as another server's
	// than the current one (ADR-0088): its left column's section, and what
	// goes on behind the shown one. Window sets it in each frame.
	behind bool
	// serverFolded is that this model's server's section of the left column
	// is folded (§9.13): in memory only.
	serverFolded bool
	// idleOpen is that the line of the projects SessionsOnly hides is open
	// (ADR-0116), in memory only. idleKept are the projects the list showed
	// in the last frame, which stay while the pointer is on the left column
	// after their last session goes.
	idleOpen bool
	idleKept map[string]bool
	// serverPick is the server the settings navigation's list shows chosen
	// (§11), the current one's key as of each frame.
	serverPick string
	// open is the right island's "+" menu (§9.11.1).
	open openState
	// about is what About shows open.
	about aboutState
	// conn: the connection's dialogs (§9.10).
	conn connDialogs
}

// CoordinatorAvailability is the reason a supported agent's entry is disabled.
type CoordinatorAvailability string

const (
	CoordinatorAvailable CoordinatorAvailability = ""
	CoordinatorOff       CoordinatorAvailability = "off"
	CoordinatorUnsynced  CoordinatorAvailability = "unsynced"
	CoordinatorOffline   CoordinatorAvailability = "offline"
)

// CoordinatorEntry reports availability and whether to show the entry for kind.
func (m *Model) CoordinatorEntry(kind string) (CoordinatorAvailability, bool) {
	switch {
	case !proto.CanCoordinate(kind):
		return CoordinatorAvailable, false
	case m.Host.State != ConnConnected:
		return CoordinatorOffline, true
	case m.Settings.Subagents.Off:
		return CoordinatorOff, true
	case !m.CoordinatorSynced || m.ServerCard != nil:
		return CoordinatorUnsynced, true
	default:
		return CoordinatorAvailable, true
	}
}

// TermSearch is the terminal's search bar (§9.12). The view owns Open,
// Session and Text, and tells the app with DoSearchText, DoSearchNext,
// DoSearchPrevious and DoSearchEnd; the app owns what it found, and sets Open
// false when the search ended by itself. The bar shows for Session alone.
type TermSearch struct {
	Open    bool
	Session string
	Text    string
	// Screen: only the terminal's screen can be searched though the session
	// has more in tmux (no channel B, or a tmux too old; ADR-0013).
	Screen bool
	// Searched is the text Total and Selected are for, "" before the first
	// answer: the bar shows them while it equals Text.
	Searched string
	// Total counts the matches, Selected is the one shown among them, 1 the
	// newest; zero when it cannot be told.
	Total, Selected int
}

// UploadCard is a paste upload's progress (§9.12), for its session's
// terminal island. DoUploadCancel cancels it.
type UploadCard struct {
	Session string
	// Files are the batch's files, in order: each Done of Size bytes sent.
	Files []PickedFile
	// Queued counts the batches waiting behind this one.
	Queued int
}

// focusState holds the elements the view moves the keyboard focus to at
// the user's doing (docs/DESIGN.md §8).
type focusState struct {
	// terms are the stacks' terminals, by stack ID, "" for the single stack:
	// a handle bound to two controls in one build panics, and each stack
	// shows a terminal (§2.3).
	terms    map[string]*ui.Handle
	collapse ui.Handle
	// stack is the focus stack the keyboard last followed, and back asks for
	// the keyboard to come back to its terminal even if it stayed the focus
	// stack, as what the user clicked goes.
	stack string
	back  bool
	// held is the session a move of the keyboard is for while a dialog holds it up.
	held string
	// session is the terminal the focus stack showed in the last build, "" for what
	// stands for one, and handle that stack's. quiet is the session whose terminal,
	// if this build makes it, takes no keyboard (holdKeyboard).
	session string
	handle  *ui.Handle
	quiet   string
}

// ServerSection is one of the window's servers, as the left column shows it
// (§9.13).
type ServerSection struct {
	// Key is the server's key in the local state and the settings
	// (localstate.HostKey), Name the host as the host list writes it.
	Key, Name string
	// Model is the model the server's App keeps; Current marks the window's
	// current server, whose model is the one the window builds.
	Model   *Model
	Current bool
}

// Host is the server and the connection to it (§9.10).
type Host struct {
	Alias   string // the SSH host alias
	State   ConnState
	Latency time.Duration // 0 while unknown
	// Attempt is the reconnect attempt the status bar tells of, while
	// State is ConnReconnecting: the one dialing, or the next one while
	// RetryIn counts down to it.
	Attempt int
	// RetryIn is the time to the next retry, rounded up to seconds;
	// zero while dialing or when no retry is scheduled.
	RetryIn time.Duration
	// Problem is why the connection is down, while State is
	// ConnDisconnected.
	Problem ConnProblem
	// Detail is what Details shows of Problem (§9.10), nil when there is
	// nothing to show.
	Detail *ConnDetail
	// Passphrase is the private key passphrase the connection waits for,
	// nil when it waits for none: its dialog shows while it is set
	// (§9.10).
	Passphrase *PassphrasePrompt
}

// ConnDetail is why the connection is down, as Details shows it (§9.10).
type ConnDetail struct {
	Target  string    // the host as the user chose it
	Address string    // user@host[:port] as ssh_config resolves Target; "" when unknown
	At      time.Time // when the connection failed
	// Message is the SSH layer's account of the failure, in English. It
	// may quote the server: the view shows it as untrusted text. It never
	// holds a passphrase or key material (AGENTS.md invariant 3).
	Message string
	// Key is set when the server's host key is unknown or changed.
	Key *HostKeyDetail
}

// HostKeyDetail is a host key that failed verification (ADR-0012).
type HostKeyDetail struct {
	// Changed: the key differs from the one known_hosts has; otherwise
	// known_hosts has none for the host.
	Changed bool
	// Host is the name known_hosts files the key under: host,
	// [host]:port, or the HostKeyAlias.
	Host string
	// Jump is the ProxyJump host's alias when the key is a jump host's,
	// "" for the destination's.
	Jump                 string
	KeyType, Fingerprint string
	// File is where trusting writes the key, for an unknown one ("" when
	// UserKnownHostsFile is none); the file with the old key, for a
	// changed one, at Line.
	File string
	Line int
	// Strict: ssh_config sets StrictHostKeyChecking yes for the host, so
	// Phroura does not add it.
	Strict bool
	// Ask opens the trust dialog by itself, once: the app sets it as the
	// first connection fails, and the view clears it.
	Ask bool
	// Trusting is set while the key is being written; TrustFailed after
	// writing it failed.
	Trusting, TrustFailed bool
}

// Trustable reports whether the user may trust k: an unknown key with a
// file to write to and no StrictHostKeyChecking yes (ADR-0012).
func (k *HostKeyDetail) Trustable() bool {
	return k != nil && !k.Changed && !k.Strict && k.File != ""
}

// PassphrasePrompt asks for an encrypted private key's passphrase (§9.10).
type PassphrasePrompt struct {
	File   string // the key file's local path
	Target string // the hop, user@host:port
	// Retry is set after an incorrect passphrase; Checking once the user
	// sent one, until the key is unlocked or asked for again.
	Retry, Checking bool
	// Value is what the user typed. DoPassphrase hands it over and the app
	// clears it; it is never logged (AGENTS.md invariant 3).
	Value string
}

// HostList is what the window can connect to (§9.14): the hosts it
// connected to before, most recent first, then the other Host aliases of
// ~/.ssh/config in the file's order.
type HostList struct {
	Entries []HostEntry
	// Loaded is false until ~/.ssh/config and the recent hosts are read.
	Loaded bool
	// ConfigProblem is set when ~/.ssh/config exists but could not be
	// read: Entries holds the recent hosts only.
	ConfigProblem bool
}

// HostEntry is one host of the list. The one being connected to, or whose
// connection failed, is the one whose Target is Host.Alias.
type HostEntry struct {
	// Target is what DoConnect takes: a Host alias of ~/.ssh/config, or
	// "[user@]host[:port]" as the user typed it.
	Target string
	// Address is where Target leads as ~/.ssh/config resolves it,
	// "user@hostname" with ":port" when not 22; "" when it would only
	// repeat Target.
	Address string
	// Used is when the window last connected to it; zero for never.
	Used time.Time
	// Config marks a Host alias of ~/.ssh/config: only the others, typed
	// once, can be forgotten (DoForgetHost).
	Config bool
}

// ConnState is the connection's state, as the status bar shows it.
type ConnState int

const (
	ConnConnected ConnState = iota
	ConnConnecting
	ConnReconnecting
	ConnDisconnected
	// ConnIdle: no host chosen yet; the start page shows (§9.14).
	ConnIdle
)

// ConnProblem is why a connection is down (§9.10).
type ConnProblem int

const (
	// ProblemNone: the connection was up and ended.
	ProblemNone ConnProblem = iota
	// ProblemUnreachable: the server could not be reached, or the
	// handshake failed before authentication.
	ProblemUnreachable
	// ProblemHostKey: known_hosts has no key for the host (ADR-0012).
	ProblemHostKey
	// ProblemAuth: the server refused every identity.
	ProblemAuth
	// ProblemNoIdentity: no private key could be used.
	ProblemNoIdentity
	// ProblemFailed: anything else, as an unreadable ssh config.
	ProblemFailed
	// ProblemHostKeyChanged: the host key differs from known_hosts'.
	ProblemHostKeyChanged
	// ProblemPassphrase: the user gave no passphrase for the key the
	// server accepted; ProblemPassphraseWrong: an incorrect one, three
	// times.
	ProblemPassphrase
	ProblemPassphraseWrong
)

// ChanAState is the state of channel A (protocol §5.1).
type ChanAState int

const (
	// ChanAPending: not set up yet, or the connection is down.
	ChanAPending ChanAState = iota
	// ChanAReady: listening on the server.
	ChanAReady
	// ChanAUnavailable: the server refused to listen (as with
	// AllowStreamLocalForwarding no) or the setup failed: agents cannot
	// reach the terminal; the rest works (§9.10).
	ChanAUnavailable
)

// Helper is the helper on the server (protocol §3, docs/DESIGN.md §9.10).
type Helper struct {
	State HelperState
	// Version is the helper's version: the running one's for HelperReady,
	// the one being uploaded for HelperDeploying.
	Version string
	// Arch is the server's: the helper build's ("amd64", "arm64") for
	// HelperDeploying, what uname reported for HelperUnsupported. It came
	// from the server.
	Arch string
	// Progress is how much of the helper is uploaded, 0 to 1, for
	// HelperDeploying.
	Progress float64
}

// HelperState is the state of the helper on the server.
type HelperState int

const (
	// HelperPending: not checked yet, being checked, or the connection is
	// down.
	HelperPending HelperState = iota
	// HelperDeploying: the server's helper is missing or another build's,
	// and this build's is being uploaded.
	HelperDeploying
	// HelperReady: the helper runs on the server and is this build's.
	HelperReady
	// HelperUnsupported: no helper build runs on the server's system or
	// architecture: agents cannot use the terminal; the rest works.
	HelperUnsupported
	// HelperFailed: the check or the deployment failed; DoRedeployHelper
	// tries again.
	HelperFailed
)

// Group is a group of the left column (§9.13, ADR-0032): a project, a
// folder the user chose, with the sessions that started in it or below
// it; or Other, the sessions in no project.
type Group struct {
	// Project is the name of the project's folder: the last element of
	// Dir, "~" for the home directory. New sessions are named after it
	// (ph-<project>-<n>), never after Label.
	Project string
	// Dir is the project's folder on the server, absolute; "" for Other.
	Dir string
	// Label is the name the user gave the project on this machine; ""
	// shows Project.
	Label string
	// Other is the group of the sessions in no project: last, and only
	// while it has sessions. It has no Dir, no history, no new buttons.
	Other bool
	// Pinned projects come first, in the user's order.
	Pinned bool
	// Collapsed hides the group's rows: its header shows the most urgent
	// of their markers (ADR-0032). Other is collapsed until opened.
	Collapsed bool
	Sessions  []widget.Session
	// Folders holds, for Other, the name of each session's folder by the
	// session's name, as a project's would be: the title bar and the
	// palette say it in place of a project's.
	Folders map[string]string
	// History is the project's agent conversations that can be resumed,
	// newest first, listed under a collapsed "History" row (§9.13).
	History []Conversation
	// Resumes holds, by session name, the conversation each of the
	// sessions in widget.SessionResumable resumes: its tmux session is
	// gone, the agent's conversation in it remembered (§9.2).
	Resumes map[string]Conversation
	// CanWorktree is true when the project directory resolves to a Git
	// repository so "+ New worktree…" can be offered even while only the main
	// worktree exists.
	CanWorktree bool
	// MainRoot is the repository's primary worktree root when known, even
	// while the repository only has a single working tree or the user added a
	// subdirectory of it.
	MainRoot string
	// DefaultBranch is the repository's default branch (e.g. main), when known.
	DefaultBranch string
	// Worktrees holds the repository's worktrees when there is more than one
	// (zero-noise: empty when the project only has a single working tree).
	Worktrees []ProjectWorktree
	// SessionWorktrees maps session names in Sessions to the root Path of the
	// worktree they belong to, precomputed by app via longest prefix match.
	SessionWorktrees map[string]string
}

// ProjectWorktree describes one Git worktree under a project group in the
// left sidebar (§9.13). The branch, base and head come from the server and
// are untrusted.
type ProjectWorktree struct {
	Path       string // worktree root path on the server
	Name       string // display name (basename of Path or branch)
	Branch     string // checked-out branch, "" while HEAD is detached
	Head       string // abbreviated commit hash while HEAD is detached
	Main       bool   // repository's primary working tree
	Managed    bool   // lives under <repo>/.phroura/worktrees/
	Changes    int    // uncommitted change count, <0 when unknown
	Base       string // repository default branch when known
	BaseKnown  bool   // BaseAhead and BaseBehind were measured against Base
	BaseAhead  int    // commits ahead of Base when BaseKnown
	BaseBehind int    // commits behind Base when BaseKnown
}

// MaxProjects bounds a host's projects (ADR-0032): past it, adding one
// does nothing, and the add-project popover says so.
const MaxProjects = 64

// ProjectCandidate is a folder the add-project popover offers (ADR-0032).
type ProjectCandidate struct {
	Dir     string // absolute
	Project string // its folder's name, as Group.Project
	// Sessions counts the sessions that started in it, all in Other; zero
	// for a folder offered for its recent agent conversations alone.
	Sessions int
}

// Conversation is an agent conversation the server keeps, which a new
// session can resume (§9.13, ADR-0006).
type Conversation struct {
	Agent string // its kind
	Mark  icons.Name
	// ID stands for {id} in the resume command: checked with
	// proto.ValidAgentSessionID before it comes here.
	ID      string
	Role    string // proto.RoleCoordinator or empty
	Title   string // the server's, untrusted; "" when it has none
	CWD     string // original recorded working directory, for DoResume
	Updated time.Time
}

// RightPane is the right island's content.
type RightPane struct {
	Tabs []RightTab
	// Chosen is the tab shown, -1 for none: the activity fills the island,
	// and stays so as agents open tabs (§3.2 rule 4), until the user
	// chooses one.
	Chosen int
	// Inbox: the Unassigned tab is shown, whatever Chosen says, while
	// there is something unassigned (§9.11.7).
	Inbox bool

	// leave asks what becomes of a file's unsaved changes (fileLeaveDialog).
	leave fileLeave
}

// Unsaved is the dialog before unsaved changes are lost: Names are the
// files', the servers' names.
type Unsaved struct {
	Open  bool
	Names []string
}

// Unowned is a tab an agent opened for no session the window could tell,
// waiting in the Unassigned tab (§9.11.7).
type Unowned struct {
	ID    string // the tab's: DoOpenUnowned and DoClearUnowned name it
	Kind  TabKind
	Title string // the tab's title as it came (§9.11.1)
	// Agent names the agent that opened it, Mark is its mark; "" and 0
	// when the call did not say.
	Agent string
	Mark  icons.Name
	Dir   string // the agent's directory, as it came
	Time  time.Time
}

// TabKind is the kind of a right island tab (§9.11.1).
type TabKind int

const (
	TabPreview TabKind = iota
	TabFile
	TabImage
	TabDiff
	TabBrowse
	// TabAgents is a session's subagents (ADR-0067): one at most, which only the
	// user opens.
	TabAgents
	// TabStats is a session's data (ADR-0101): one at most, which only the user
	// opens.
	TabStats
	// TabChange is a change doc (ADR-0120): one changed file's change, a doc of
	// the center only, of the Git tab it was opened from.
	TabChange
)

// RightTab is one tab of the right island.
type RightTab struct {
	// ID names the tab while it lives, unique among the session's tabs:
	// activity entries show it again by it, and its content keeps its
	// state by it as tabs before it close.
	ID   string
	Kind TabKind
	// Title is the preview's title, the file's name or the repository's
	// name of a diff, as it came.
	Title  string
	Agent  bool // an agent opened it (§8 rule 7)
	Pinned bool
	// Opener is the ID of the tab the user last opened this one from, ""
	// when they did not or have chosen a tab themselves since: closing this
	// one goes back there (§9.11.1). That tab may be gone by then.
	Opener string
	// ChosenAt orders a pane's tabs by when each was last the chosen one,
	// later higher, 0 for never: closing the chosen tab with no opener open
	// goes back to the one chosen last (§9.11.1). It counts within its pane:
	// a tab moved to another starts again at 0.
	ChosenAt uint64

	Preview *Preview   // for TabPreview
	Diff    *Diff      // for TabDiff
	File    *File      // for TabFile
	Image   *Image     // for TabImage
	Browse  *Browse    // for TabBrowse
	Agents  *AgentsTab // for TabAgents
	Stats   *StatsTab  // for TabStats
	Change  *Change    // for TabChange
}

// Preview is a web preview (§9.11.2).
type Preview struct {
	URL string // the local URL the web view loads
	// Current is where the page is since it last loaded, which the address
	// bar shows: the page and the links clicked in it navigate. "" shows URL.
	Current string
	// Remote and Local are the tunnel's ports; Local differs from Remote
	// when Remote was taken on this machine.
	Remote, Local int
	State         PreviewState
	// Failure is why the page failed to load, as the web view describes
	// it, for PreviewFailed.
	Failure string
	// CanBack and CanForward enable the toolbar's buttons.
	CanBack, CanForward bool
	// Page builds the web view into slot.
	Page func(c *ui.Context, slot ui.Element)
	// Browser is set for an agent's web tab.
	Browser *BrowserTab
}

// BrowserTab makes a preview an agent's web tab (protocol §5.7, ADR-0035).
type BrowserTab struct {
	// Live: its session's endpoint stands, so its agent may drive it.
	// User: the user drives it; else the agent does, and a layer over the
	// page keeps the user's pointer off it, with the button to take over.
	Live, User bool
}

// Mount is a page Window lays out where no one sees it.
type Mount struct {
	Tab  string                               // its tab
	Page func(c *ui.Context, slot ui.Element) // its Preview.Page
}

// PreviewState is how a preview's page is loading (§9.11.2).
type PreviewState int

const (
	PreviewLoaded PreviewState = iota
	PreviewLoading
	// PreviewSlow: still loading after 15 seconds.
	PreviewSlow
	// PreviewFailed: the page did not load and the server did not answer.
	PreviewFailed
)

// Diff is a diff tab (§9.8): a repository's changes against Base, its
// working tree's and its index's. The app fills it; the view sets Chosen
// as the user changes it and sends DoDiffChoose.
type Diff struct {
	State  DiffState
	Repo   string // the repository's root on the server
	Branch string // the branch checked out, "" while HEAD is detached
	Base   string // what the changes are against, as "HEAD" or "main"
	// Worktrees are the repository's worktrees, the main one first, which
	// the header offers while there is more than one (protocol §6.8).
	Worktrees []DiffWorktree
	// Split groups Files (§9.8, ADR-0031): conflicts, then the index's
	// changes against HEAD, then the working tree's against the index.
	// The app sets it while the changes are against HEAD and nothing is
	// compared; else each path has one entry, the working tree's.
	Split bool
	// Write offers the writes on the groups: stage, unstage, discard and
	// commit, which the server's git can run (2.25 or later).
	Write bool
	// Runs says the server's git runs writes (2.25 or later), whatever the
	// view shows: the branches of the worktree popover and the sync menu
	// of the header are offered while it is set (ADR-0031 stages 3, 4).
	Runs bool
	// Commit is the commit box's state, which the view edits.
	Commit CommitBox
	// Job is the last write the user started in the tab and how it went,
	// nil for none or once dismissed.
	Job *GitJob
	// AgentHere says an agent is at work in the worktree: the commit box
	// says that it commits the index as it is at the click.
	AgentHere bool
	// Poll is how often the tab refreshes while the server polls for
	// changes, which the header says; zero while it is told of them.
	Poll time.Duration
	// Files are the changed files, untracked ones last, as git.changes
	// lists them. While Split, by group: a path changed in both the index
	// and the working tree has an entry in each. Else one entry a path,
	// the working tree's, or the index's for a file changed only there.
	Files []DiffFile
	// Truncated says Files are the first of more (protocol §6.8).
	Truncated bool
	// Filter is the path, relative to Repo, that an agent's diff.open
	// narrowed Files to, "" for all of them; the header shows it, and
	// DoDiffAll lists them all again.
	Filter string
	// Chosen is the file Body shows, -1 for none.
	Chosen int
	// Body is the chosen file's change.
	Body DiffBody

	// Fork has the changes be against the commit where Base and the
	// working tree's commit forked, not against Base as it is now: all the
	// branch did, whatever Base did since.
	Fork bool
	// Refs are the branches the base is chosen among, read when its
	// popover opens (DoDiffRefs).
	Refs DiffRefs
	// Mode is which of the tab's two views shows (§9.8, ADR-0031): the
	// view sets it and sends DoDiffMode.
	Mode DiffMode
	// Compare, while set, has Files and Body be two commits' changes in
	// place of the working tree's: a commit opened from History, or what
	// an agent's diff.open compared. Base and Filter wait behind it.
	Compare *DiffCompare
	// Turn has Files and Body be the files of the turn of the session's
	// Chat's latest card, from before the turn to now, read only
	// (ADR-0040). Base and Filter wait behind it. TurnOffered says there is
	// such a card: the base's popover offers its turn.
	Turn, TurnOffered bool
	// GitSync is how the branch stands to its upstream.
	GitSync
	// Operation is what the working tree is in the middle of, one of
	// proto's GitOp names, "" for nothing.
	Operation string
	// FetchedAt is when the repository last fetched, zero for never.
	FetchedAt time.Time
	// History is the commits History lists.
	History History

	listShown string // the chosen file the list last scrolled into view
	// commitList is the place of the list of commits among its rows, and
	// commitsAsked the list whose end last asked for older ones by itself:
	// which walk, and how many commits of it were listed.
	commitList   ui.ListState
	commitsAsked [2]int
	// commitsWalk is the walk the list last showed, and commitsTop says
	// the next one starts at its top whatever the list showed: the list
	// was away meanwhile, for the other scope's or under the changes.
	commitsWalk int
	commitsTop  bool
	// commitScope is History.All as the scope's control holds it, at an
	// address that stays.
	commitScope int
	// treeClosed holds the folders of the changed files' tree (§9.8) the
	// user closed, by their paths: the view's own, all open at first.
	treeClosed map[string]bool
	// confirm is the discard the dialog asks about.
	confirm gitConfirm
	// branch is the branches' and sync's dialogs and filter (gitbranch.go).
	branch gitBranchUI
	// listOnly says the list is all the tab shows in this frame: the files the
	// user chooses open in the center (ADR-0120 §3). The full-window history's
	// list never is.
	listOnly bool
	// underH is the height of what lay under the body in the last frame:
	// the commit box and the job's line, which the list leaves room for.
	underH float32
	// md is the preview of the chosen Markdown file's new version (ADR-0107 §1).
	md    diffMd
	msgMd mdText // the compared commit's message, as Markdown (ADR-0107 §1)
}

// CommitBox is a Git tab's commit box (§9.8, ADR-0031).
type CommitBox struct {
	Message string
	// Amend has the commit replace the last one; Amendable says the last
	// one can be replaced, as no remote branch has it (no force push).
	Amend, Amendable bool
}

// GitJob is a write the user started (§9.8, ADR-0031) and how it went.
type GitJob struct {
	Op      string // proto's GitRun op
	State   GitJobState
	Started time.Time
	// Reason is proto's GitJob reason, "" for none known.
	Reason string
	// Exit is git's exit code, negative when it did not run or was killed.
	Exit int
	// ServeEnv says the job ran in serve's own environment, the login
	// shell's not resolved: a hook may not find its commands.
	ServeEnv bool
	// Output is the end of what git and its hooks wrote, Cut while its
	// start was dropped: the server's, untrusted.
	Output string
	Cut    bool
	// Hash and Files are the commit a commit job made.
	Hash  string
	Files int
	// Branch and BranchHash are the branch a branch job switched to,
	// created or deleted and its commit then (the one before, for a
	// deletion); for a deletion refused as unmerged, the branch and the
	// commit it was asked for at, which "Delete anyway" deletes with force.
	Branch, BranchHash string
	// Push is where a push job pushed, or meant to; nil for other jobs and
	// while serve could not tell.
	Push *GitPush
	// Terminal offers "Run in terminal", which runs the same command in a
	// shell session where a passphrase can be typed.
	Terminal bool
	// open says the output shows: the view's.
	open bool
}

// GitPush is where a push goes (protocol §6.8 git.job): Remote, the local
// Branch and the remote's full Ref; SetUpstream for a first push. The
// server's, checked: names proto.ValidGitBranch passes, Ref under
// refs/heads/.
type GitPush struct {
	Remote, Branch, Ref string
	SetUpstream         bool
}

// GitJobState is where a GitJob is.
type GitJobState int

const (
	GitJobRunning  GitJobState = iota
	GitJobDone                 // git ran and exited 0
	GitJobFailed               // see Reason, Exit and Output
	GitJobCanceled             // the user cancelled it
	GitJobLost                 // serve ended before it did: how it went is not known
)

// GitHunkRef is a hunk of the chosen file that DoGitHunk acts on with Op,
// one of proto's GitRun ops: its lines as mygo's diff view numbers them,
// in the versions OldID and NewID of the body it was shown in
// (DiffBody), which serve checks before it writes: a dialog asking about
// it may stay open while the body is read again.
type GitHunkRef struct {
	Op               string
	OldStart, OldEnd int
	NewStart, NewEnd int
	OldID, NewID     string
}

// DiffRefs are a repository's branches, the server's: untrusted.
type DiffRefs struct {
	// Default is the branch changes are usually compared with, as "main",
	// "" while it is not known.
	Default  string
	Branches []DiffBranch
	// Remotes are the names of the repository's remotes, sorted: where a
	// first push can go, and what a remote-tracking branch's name starts
	// with (a remote's name may hold "/").
	Remotes []string
}

// GitSync is how a branch stands to its upstream as of the last fetch
// (§9.8, ADR-0031). Upstream is the upstream, as "origin/main", "" for none.
// Ahead and Behind count the commits only the branch and only the upstream
// have; both are negative while they are not known (the upstream's ref is
// gone).
type GitSync struct {
	Upstream      string
	Ahead, Behind int
}

// DiffBranch is a branch of DiffRefs, Remote a remote-tracking one. Time
// is its last commit's.
type DiffBranch struct {
	Name   string
	Remote bool
	Time   time.Time
	// Hash is the commit it points at. A local branch's Worktree is the
	// root of the worktree that has it checked out, "" for none, and
	// Upstream its upstream's short name, "" for none.
	Hash, Worktree, Upstream string
}

// DiffMode is one of a Git tab's views.
type DiffMode int

const (
	DiffChanges DiffMode = iota // the changed files and the chosen one's change
	DiffHistory                 // the commits, with their graph
)

// DiffCompare is two commits compared: Head against Base, or against its
// first parent while Base is "", which is commit Head's own change. Both
// are full hashes or names, the server's or an agent's: untrusted.
type DiffCompare struct {
	Base, Head string
	// Commit is Head as History lists it, once known; nil for a comparison
	// of two commits. Message is the rest of its message after the subject.
	Commit  *Commit
	Message string
}

// History is a Git tab's list of commits (§9.8, ADR-0031): each before all
// its parents, as far as they were read.
type History struct {
	State HistoryState
	// All lists every branch's commits, not only the checked-out one's:
	// the view sets it and sends DoHistoryScope.
	All     bool
	Commits []Commit
	// Rows are the graph's rows, one a commit, and Lanes how many lanes
	// the widest of them spans.
	Rows  []gitgraph.Row
	Lanes int
	// More says older commits were not read yet; DoHistoryMore reads them,
	// and Paging is set while it does.
	More, Paging bool
	// Walk counts the lists there were: it changes when Commits are another
	// list, not the same one with more of it read. What the view remembers
	// of a list does not carry over to the next.
	Walk int
}

// HistoryState is the state of the list of commits as a whole.
type HistoryState int

const (
	HistoryUnread  HistoryState = iota // nothing asked yet
	HistoryLoading                     // reading the first commits
	HistoryReady                       // Commits are the commits, none before the first
	HistoryFailed                      // reading failed; DoHistoryRetry tries again
)

// Commit is one commit of History. Its text is the repository's:
// untrusted.
type Commit struct {
	Hash            string
	Subject, Author string
	Time            time.Time // the committer's
	// Merge marks a commit of several parents.
	Merge bool
	// Local says no remote branch has the commit: it was not pushed.
	Local bool
	Refs  []CommitRef
	// RefsMore says more refs point at it than Refs lists.
	RefsMore bool
}

// CommitRef is a branch or a tag that points at a commit.
type CommitRef struct {
	Name string
	Kind RefKind
	// Head marks the branch checked out where the tab looks, Worktree one
	// checked out in another worktree.
	Head, Worktree bool
}

// RefKind is what a CommitRef is.
type RefKind int

const (
	RefBranch RefKind = iota // a local branch
	RefRemote                // a remote-tracking branch
	RefTag                   // a tag
)

// DiffWorktree is one of a repository's worktrees (§9.8), the server's:
// its text is untrusted.
type DiffWorktree struct {
	Path       string // its root, absolute
	Branch     string // the branch checked out, "" while HEAD is detached
	Head       string // the commit, shown while HEAD is detached; "" before the first
	Main       bool   // primary worktree of the repository
	Managed    bool   // under <repo>/.phroura/worktrees/
	Upstream   string // upstream branch when configured
	Base       string // repository default branch when known
	BaseKnown  bool   // BaseAhead and BaseBehind were measured against Base
	BaseAhead  int    // commits ahead of Base when BaseKnown
	BaseBehind int    // commits behind Base when BaseKnown
	// Changes counts the paths changed in it, negative when it could not
	// be read.
	Changes int
	// Sessions counts live sessions in this worktree.
	Sessions int
}

// DiffState is the state of a diff tab as a whole.
type DiffState int

const (
	DiffLoading     DiffState = iota // listing the changes for the first time
	DiffReady                        // Files are the changes, none for a clean tree
	DiffNotRepo                      // the directory is in no git repository
	DiffNoGit                        // the server has no git
	DiffUnavailable                  // no helper (channel B) to ask
	DiffFailed                       // listing failed; DoDiffRetry tries again
)

// Change is a change doc (ADR-0120 §2): one entry of a Git tab's list as it was
// when the user opened it — the file, its group, what it is against — shown in
// the center. The app fills it, and reads Body again as the Git tab's watch says
// the file changed.
type Change struct {
	// Repo is the worktree's root on the server, File the entry, its paths
	// relative to Repo; the app updates its counts and status from the Git tab's
	// list while that lists the same changes.
	Repo string
	File DiffFile
	// What the change is against, as the head says it. Turn: the last turn's
	// change (ADR-0040). Else Commit names the commits compared: a commit's hash,
	// its change against its first parent, or "A..B" for two. Else Split: the
	// entry is of the groups against HEAD
	// (File.Staged, File.Status 'U'). Else against Base, from where it forked
	// with Base while Fork.
	Turn   bool
	Commit string
	Split  bool
	Base   string
	Fork   bool
	// Write offers the hunks' buttons while Body.Hunks says the file takes them:
	// the entry is of the groups and the server's git runs the writes.
	Write bool
	// Gone says the Git tab's list, of the same changes, no longer has the entry:
	// it was staged, discarded or committed (ADR-0120 §2).
	Gone bool
	// Body is the entry's change, read as the Git tab's is.
	Body DiffBody
	// Git is the Diff of the Git tab the doc is of: a write running there
	// (Job) has the hunks' buttons wait.
	Git *Diff

	// md is the preview of the file's new version, as Diff's (ADR-0107 §1).
	md diffMd
	// confirm is the hunk's discard the doc's dialog asks about.
	confirm gitConfirm
}

// DiffFile is one changed file.
type DiffFile struct {
	Status         byte   // git's letter: M, A, D, R, ?
	Path, Old      string // relative to Diff.Repo; Old is the path before a rename
	Added, Removed int
	// Staged marks the index's change, whose new version is the index's.
	Staged bool
}

// DiffBody is a changed file's change, as the diff tab's body shows it.
type DiffBody struct {
	// State is FileLoading while the versions are read, then FileLoaded,
	// FileBinary, FileTooLarge (a side over 384 KiB, protocol §6.8) or
	// FileFailed.
	State FileState
	// Code is the two versions while FileLoaded, made safe as a file's
	// text is (textsafe.Code), with their language set. The view lays it
	// out, unified, and themes it each frame.
	Code *editor.DiffState
	// Hidden counts the invisible characters drawn as placeholders, in
	// both versions (§9.11.3).
	Hidden int
	// Hunks says the change takes hunk operations (protocol §6.8): the
	// view offers them on its hunks while the tab writes. OldID and NewID
	// are the versions the body was read at, which a hunk gives back.
	Hunks        bool
	OldID, NewID string
	// Unknown says that, in the last turn's changes, the file's content
	// before the turn could not be worked out from the record (ADR-0040).
	Unknown bool
}

// Drawer is the activity drawer's state that is the user's (§3.1).
type Drawer struct {
	// Expanded is set while the user has the drawer expanded.
	Expanded bool
	// Later holds the requests the user put off with "Later": the drawer
	// does not peek for them again.
	Later map[string]bool
	// AllSessions shows every session's activity, not the shown one's.
	AllSessions bool
}

// TunnelSource is the first creator, using protocol §5.5's values.
type TunnelSource string

const (
	TunnelAgent TunnelSource = "agent"
	TunnelUser  TunnelSource = "user"
)

// Tunnel is a tunnel the panel lists (§9.11.6), in the order they opened:
// Local on this computer's loopback forwards to RemoteHost:Remote on the
// server's side; Loopback says RemoteHost is the server's loopback, where
// a preview may show it. Session is the session of the agent that opened
// it, the server's, untrusted; Conns how many connections go through it
// now. ClosesAt is when an agent's tunnel closes by itself, its remote
// port gone; zero for never.
type Tunnel struct {
	ID, RemoteHost string
	Remote, Local  int
	Loopback       bool
	Source         TunnelSource
	Session        string
	Conns          int
	ClosesAt       time.Time
}

// TunnelForm is the New tunnel form's state, as the app answers it:
// Pending while the tunnel opens, Error what went wrong last, which the
// form says (§9.11.6).
type TunnelForm struct {
	Pending bool
	Error   TunnelError
}
type TunnelError int

const (
	TunnelOK TunnelError = iota
	TunnelInvalidHost
	TunnelInvalidPort
	TunnelUnavailable
	TunnelFailed
)

// Port is a port listening on the server (§9.11.6). TunnelID is its
// tunnel to the server's loopback, if any.
type Port struct {
	TunnelID      string
	Remote, Local int
	LocalURL      string // http://localhost:<Local>; empty until forwarded
	Process       string // untrusted server text; sanitize before displaying
	Command       string // untrusted server text; sanitize before displaying
	Dir           string // untrusted server path; sanitize before displaying
}

// ActivityKind is what an entry of the activity log records.
type ActivityKind int

const (
	ActPreview     ActivityKind = iota // preview.open: Title, Detail the URL
	ActDiff                            // diff.open: Count files, Added, Removed, Detail the branch
	ActFile                            // file.open: Title the file name, Detail its path
	ActNotify                          // notify: Title the notification
	ActSecret                          // secret.request answered: Detail the names, Count of them
	ActClipboard                       // clipboard.write's card closed: Title the label, Count characters, Outcome how
	ActPick                            // file.pick closed: Detail the files' names on the server, Count of them; the agent's reason when none, Error when its folder was not there
	ActShot                            // preview.screenshot: Detail the page's URL
	ActTunnelOpen                      // tunnel.open: Detail the remote host and port, Count the local port, 0 when it failed
	ActTunnelClose                     // tunnel.close: Detail the remote host and port, Count the local port
	ActDecided                         // a request decided: Request, Allowed, Decided
	ActSpawn                           // agent.spawn: Detail the children started, Count of them, Failed those that did not
	ActHandoff                         // browser.handoff closed: Title the tab's host, Outcome how
)

// Activity is one entry of the activity log.
type Activity struct {
	Time    time.Time
	Session string
	Kind    ActivityKind
	Title   string
	Detail  string
	Count   int
	// Added and Removed are an ActDiff's line counts.
	Added, Removed int
	// Failed is how many of an ActSpawn's children did not start.
	Failed int
	// TabID is the right island tab the entry can show again with its
	// "Show" button, "" for none.
	TabID string
	// Viewed is set once that tab has been in front while the entry was the
	// session's newest: the activity bar no longer offers to open it.
	Viewed bool
	// Error is the protocol's error code when the action failed, as
	// "port_not_listening" (protocol §4.4); "" when it succeeded.
	Error string
	// For ActDecided.
	Request *Confirm
	Allowed bool
	// Outcome distinguishes cancellation, expiry and disconnection from denial.
	Outcome RequestOutcome
	Decided time.Time
	// Card is the card a request that expired while it waited leaves in
	// the stream, Expired set (§9.3): dimmed, without buttons, in the
	// entry's place. It holds what the card said of its subject, never a
	// value: no secret, no clipboard text (§3.2 rule 6).
	Card *Request
}

// RequestKind is the kind of a request waiting for the user (protocol §5.4).
type RequestKind int

const (
	ReqConfirm RequestKind = iota // §9.3
	ReqSecret                     // §9.4
	ReqPick                       // §9.5
	ReqCopy                       // §9.5, the copy card
	ReqHandoff                    // browser.handoff: the agent hands a web tab to the user
)

// Request is a request of an agent waiting for the user.
type Request struct {
	ID   string
	Kind RequestKind
	// The origin: the session, the agent and its directory.
	Session, Agent, Dir string
	// Arrived is when the card first showed: its buttons take the pointer
	// Card.ArmDelay later (§3.2 rule 8).
	Arrived time.Time
	// Expires is when the request expires (§9.3: confirmations after 10
	// minutes, private input after 30).
	Expires time.Time
	Expired bool
	// WhyOpen shows the agent's reason whole, past its first 6 lines
	// (§3.2 rule 7): the user's choice.
	WhyOpen bool

	Confirm *Confirm
	Secret  *Secret
	Pick    *Pick
	Copy    *Copy
	Handoff *Handoff
}

// Handoff is browser.handoff's card (protocol §5.5): the agent asks the
// user to take over its web tab, as to sign in, and to hand it back.
type Handoff struct {
	// Why is the agent's reason, as it came; Host the tab's page's host,
	// "" for a blank page.
	Why, Host string
	// Taken: the user drives the tab, so the card offers to hand it back.
	Taken bool
}

// ConfirmMethod is the method a confirmation asks for (§9.3).
type ConfirmMethod int

const (
	ConfirmTunnel       ConfirmMethod = iota // tunnel.open to a host outside loopback
	ConfirmPreview                           // preview.open of a host outside loopback
	ConfirmCloseTunnel                       // tunnel.close of a tunnel not the session's
	ConfirmScreenshot                        // preview.screenshot of a page not the session's
	ConfirmDownload                          // file.download
	ConfirmDownloadOpen                      // file.download with open
	ConfirmExecutable                        // file.download of an executable
	// file.open and diff.open where the settings ask to confirm them
	// (§11.2); Target is the path, the repository's for diff.open.
	ConfirmFileOpen
	ConfirmDiffOpen
	// notify and tunnel.list where the settings ask to confirm them
	// (§11.2): Target is the notification's text.
	ConfirmNotify
	ConfirmTunnelList
	// agent.spawn (§9.3, ADR-0016): Spawn lists its children, Target is empty.
	ConfirmSpawn
	// browser.attach (ADR-0035): the session's agent asks to drive web
	// tabs, which share the user's sign-ins. Target is empty.
	ConfirmBrowserAttach
	// An agent's web tab going to a host on the user's local network for
	// the first time (protocol §5.7): Target is the host.
	ConfirmBrowserHost
)

// Confirm is a confirmation's subject.
type Confirm struct {
	Method ConfirmMethod
	// Target is the host and port, the URL or the path.
	Target string
	// Local is a tunnel's local address.
	Local string
	// Size is a download's size in bytes.
	Size int64
	// Why is the agent's reason, as it came.
	Why string
	// Grant is the scope "Always allow in this session" grants, its grant
	// key (§9.3); "" when the method offers none, so the request is
	// confirmed every time.
	Grant string
	// Owner is the session that opened a tunnel to close, "" for the user,
	// and Conns the connections it carries (§9.3, tunnel.close).
	Owner string
	Conns int
	// Spawn is what agent.spawn would start, one row a child.
	Spawn []SpawnRow
	// Places are where agent.spawn's "Always allow this repository" would let
	// sub-agents start without a card for their folder (ADR-0066): those of the
	// rows Outside, each once, Host left empty. None offers no such button.
	Places []SpawnPlace
}

// SpawnRow is a child on agent.spawn's card (protocol §5.5). Prompt and the
// others come from the agent or the server: untrusted text.
type SpawnRow struct {
	Name, Kind, Preset, Mode string
	// Command is the line that would run, from the local settings.
	Command string
	// CWD is canonical, as agent.checkCwd said; Worktree its working tree's
	// root, "" outside a repository; Others the sessions working in it.
	CWD, Worktree string
	Others        []string
	// Resume is the conversation it continues, "" for a new one.
	Resume string
	// Round is a delegation's round (ADR-0027), 0 for a child that is none;
	// Replaces the session of its previous round, which closes first, "" when
	// there is none left; RecentInput that the user typed in that session
	// lately, and so may lose a draft (§5.3).
	Round       int
	Replaces    string
	RecentInput bool
	// Writes and Checks are a delegation's contract (protocol §7.8): what it may
	// write, nothing being read-only, and the commands its parent agent runs on
	// what it did. They come from the parent agent: untrusted text.
	Writes, Checks []string
	// Outside is that the card asks because of this row's folder: it is not in
	// the asking session's repository, nor in a place the user allowed
	// (protocol §5.3, ADR-0066).
	Outside bool
	// Prompt is the whole prompt, as clipboard.write's card has its text;
	// the card shows its first lines and invisible characters as code points.
	Prompt string
	// System is the preset's system prompt as typed, from this computer's settings.
	System string
	// Open and SystemOpen are whether the card shows the whole prompt, and the
	// whole system prompt.
	Open, SystemOpen bool
}

// Secret is a request for private values (§9.4).
type Secret struct {
	Multiline          bool
	Saving             bool
	SessionUnavailable bool
	// Saved contains metadata for scope changes; never private values.
	Saved []SavedSecret
	Why   string
	Names []SecretName
	// Global is the scope chosen, and Expiry how long the values are
	// kept: 0 is the default, SecretExpiryDefault.
	Global bool
	Expiry time.Duration
	// Error is why saving failed, in the interface's language and never
	// with a value in it (AGENTS.md invariant 3); "" while it has not
	// (§9.4). The card keeps what was typed for another try.
	Error string
	// File is set when the values go into a dotenv file on the server
	// rather than its memory: Global and Expiry then do not apply
	// (ADR-0132).
	File *SecretFile
}

// SecretFile is the dotenv file a private input card writes the values
// into, as far as the server has said (ADR-0132).
type SecretFile struct {
	// Path is the file's, as shown: from "~" within the server's home.
	Path string
	// Read is set once the server has looked at the file, Exists when it
	// found it: the values then merge into it.
	Read, Exists bool
	Git          SecretGit
	// Problem is why the file cannot be written; saving is off while it
	// is not SecretFileFine.
	Problem SecretFileProblem
}

// SecretGit is what git would make of a private input card's file.
type SecretGit int

const (
	SecretGitNone      SecretGit = iota // not in a repository, or not known
	SecretGitIgnored                    // ignored: no commit takes it
	SecretGitUntracked                  // neither tracked nor ignored: git add takes it
	SecretGitTracked                    // in the index: a commit of it takes the values
)

// SecretFileProblem is why a private input card's file cannot be written.
type SecretFileProblem int

const (
	SecretFileFine       SecretFileProblem = iota
	SecretFileNotRegular                   // a link, a folder or a device
	SecretFileTooLarge                     // over 256 KiB: no env file
)

// SecretExpiryDefault is how long private values are kept unless the user
// chooses otherwise (§9.4).
const SecretExpiryDefault = 24 * time.Hour

// SecretName is one value asked for.
type SecretName struct {
	SavedScope string
	Name       string
	// Saved is when a value of the name was saved, zero for none; InFile
	// is set when the card's file has a value of it (ADR-0132). Update is
	// set when the user replaces the one there is.
	Saved  time.Time
	InFile bool
	Update bool
	Value  string
	// RevealUntil is when the value, shown with the eye, is masked again.
	RevealUntil time.Time
}

// HasValue reports whether there is a value of the name to keep: saved in
// the server's memory, or in the card's file.
func (n *SecretName) HasValue() bool { return !n.Saved.IsZero() || n.InFile }

// Pick is a request for files to upload (§9.5).
type Pick struct {
	Why      string
	Accept   []string // extensions, as ".png"
	Multiple bool
	// Files are the files being uploaded, while they are: the card then
	// offers only to cancel (protocol §5.5 file.pick).
	Files []PickedFile
	// Error is why the last upload failed, what it had uploaded removed;
	// the user may choose again.
	Error PickError
}

// Copy is an agent's text offered on a copy card (protocol §5.5
// clipboard.write, §9.5): the clipboard has it only once the user clicks
// Copy. The card shows its beginning; the app keeps the text and archives
// the label and the length only (§3.2 rule 6).
type Copy struct {
	// Label is the agent's name for the text, made safe by the channel.
	Label string
	// Text is the text's first CopyPreviewRunes characters, as they came,
	// and Rest how many more it has; Count is all its characters.
	Text        string
	Rest, Count int
	// Hidden is how many invisible characters the whole text has (bidi
	// controls, zero-width characters, controls, a leading BOM): the card
	// shows those of Text as their code points, and warns of them.
	Hidden int
	// Breaks is how many line breaks the whole text ends with: the card
	// does not show them as lines, and says so, for pasted on a command
	// line they may run what comes before them.
	Breaks int
	// Open shows Text whole, past its first lines: the user's choice.
	Open bool
	// Copying is set while the app writes the clipboard, and Failed once
	// a write failed: the card stays for another click.
	Copying, Failed bool
}

// CopyPreviewRunes is how much of an offered text its card can show: what
// a command or a connection string takes, and more than fits unopened.
const CopyPreviewRunes = 4000

// PickError is why a file request's upload failed.
type PickError int

const (
	PickOK     PickError = iota
	PickFailed           // the server or the connection failed
	PickRead             // a chosen file could not be read on this computer
)

// PickedFile is a file being uploaded: Done of Size bytes sent.
type PickedFile struct {
	Name       string
	Size, Done int64
}

// Settings is the settings page's state (§11).
type Settings struct {
	Group int    // the group shown, an index of the settings groups
	File  string // where the settings are saved, for the status bar
	// The appearance (§11.1).
	ColorMode    int // 0 the system's, 1 light, 2 dark
	SystemAccent bool
	Motion       int // 0 the system's, 1 full, 2 reduced
	Language     int // 0 the system's, 1 Simplified Chinese, 2 English
	UIFont       string
	UIFontSize   int
	MonoFont     string
	MonoFontSize int
	LineHeight   int // 0, 1, 2 for 1.0, 1.2, 1.4
	Ligatures    bool
	// AllMonoFonts offers every font for the terminal, not only the
	// monospace ones (§11.1).
	AllMonoFonts bool
	// Zoom is the interface's, the whole window's, in percent, one of ZoomSteps
	// (ADR-0026); TerminalZoom and ChatZoom are the terminal's and the Chat's, each
	// on its own (ADR-0029). 0 is DefaultZoom.
	Zoom, TerminalZoom, ChatZoom int
	// ChatFont is the family the Chat reads in; "" is the interface's (ADR-0029).
	ChatFont string
	// ChatRing is what the Chat's context ring's full circle stands for,
	// ChatRingModel or ChatRingCompact (ADR-0038).
	ChatRing int
	// ChatBar is which items the Chat's info bar shows (ADR-0104), the zero value
	// for settings that never chose: read it through Bar.
	ChatBar ChatBar
	// ChatChanges shows a card of a turn's changes as it ends, ChatImages the
	// images the agent read under their segments (ADR-0039).
	ChatChanges, ChatImages bool
	// ChatOpen shows a session the user opens in its Chat, where its agent has
	// one (ADR-0054).
	ChatOpen bool
	// ChatAgentCards is how much of native subagents' and workflows' cards the
	// Chat shows, a place in ChatAgentCardChoices; ChatDelegationCards that of
	// delegations', in ChatDelegationCardChoices (ADR-0060). AgentCards and
	// DelegationCards read them.
	ChatAgentCards, ChatDelegationCards int
	// UIFonts and MonoFonts are the fonts the pickers offer.
	UIFonts, MonoFonts []widget.FontChoice
	// Quick is the ordered project-row shortcut area (§9.13), at most MaxQuick entries.
	Quick []string
	// Agents are the agents sessions can be started of (§11.2).
	Agents []Agent
	// StatusUsage is which windows of the agents' usage the status bar shows,
	// in order (§9.21, ADR-0114): nil is the default, every one; a choice the
	// user emptied is empty and non-nil, and shows none. UsageItems reads it.
	StatusUsage []string

	// Subagents are the Sub-agents group's settings (§11.5), SubagentsPage its
	// tabs and the preset being edited, not saved.
	Subagents     Subagents
	SubagentsPage subagentsPage
	// CoordinatorSystem is the explanation in effect on this server.
	CoordinatorSystem  string
	CoordinatorDefault bool
	// AgentOpen is the kind of the agent whose detail the Agents group shows,
	// "" for its list (ADR-0105); the page's state, not saved.
	AgentOpen string
	// Reveal is the block the first setup card's "Open settings" asked
	// for, scrolled into view once drawn and then cleared (§9.13).
	Reveal string
	// Server names the server whose layer of the settings (ADR-0086) the
	// page shows and changes, as the host list writes it; "" while it is the
	// top level's, which the first server connected takes. Servers are the
	// other servers with a layer of their own, for "Copy from another
	// server…". Neither is saved.
	Server  string
	Servers []ServerChoice
	// serverMenu is the copy's menu open; serverCopy the server it asks to
	// copy from, while serverAsk shows the confirmation.
	serverMenu, serverAsk bool
	serverCopy            ServerChoice
	// Cursor is the terminal cursor's shape (§11.3): 0 block, 1 bar, 2
	// underline. New sessions and reconnected ones take it.
	Cursor int
	// HoverHints shows the hints over paths and links on hover; off, only
	// while Ctrl is held (§9.12, §11.3).
	HoverHints bool

	// The General group (§11.2). ConnectLast connects the host connected
	// last as the window opens. AutoCollapseRight hides the right island
	// where it leaves panes too narrow, as the user changes them (§2.3,
	// ADR-0015).
	ConnectLast, AutoCollapseRight bool
	// CloseAction is what closing the window does: CloseAsk, CloseQuit or
	// CloseToTray (§9.19).
	CloseAction int
	// OpenIn is where the files and Git tabs the user opens go (ADR-0108 §2):
	// OpenInAsk, OpenInRight or OpenInCenter. Agents' go to the right island
	// whatever it says.
	OpenIn string
	// AutoSplit opens a stack beside a session for the children its agent spawns,
	// showing them this way (ADR-0017).
	AutoSplit AutoSplit
	// AutoBrowse opens a project's folder in a session's empty right
	// island as it first shows, AutoChanges the Changes tab as files
	// change (§9.11.8, ADR-0014). PreviewWrap wraps long lines in the file
	// viewer and the changes (§9.11.3). AutoZoomImage shows an image the
	// user opens in the full-window view at once (§9.11.4). BrowseTree shows
	// the file browser as a tree (§9.11.5), DiffTree the changed files
	// (§9.8); off, one folder at a time and a flat list.
	AutoBrowse, AutoChanges, PreviewWrap, AutoZoomImage, BrowseTree, DiffTree bool
	// BrowserControl lets agents drive web tabs (ADR-0035), as saved;
	// BrowserControlRunning is whether it works in this process, as it
	// takes effect on a restart.
	BrowserControl, BrowserControlRunning bool
	// AutoReconnect, MaxRetry (the longest wait between retries, in
	// seconds, 5–300) and GiveUp (an index of GiveUps) are ADR-0005's.
	AutoReconnect bool
	MaxRetry      int
	GiveUp        int
	// Permissions are the agents' methods whose level the user sets
	// (protocol §5.3), in §5.5's order.
	Permissions []Permission
	// Grants are this run's "Always allow in this session" (§5.3).
	Grants []Grant
	// AlwaysAllowed holds "Always allow in all sessions" for all servers.
	AlwaysAllowed []AlwaysAllowed
	// The Notifications group (§9.6): system notifications as a session
	// waits, as its agent ends a turn and as a request comes, and merging a
	// session's notifications.
	NotifyWaiting, NotifyTurnEnd, NotifyRequests, NotifyMerge bool
	// NotifySubagents: a child session's own finished turn is news too, a
	// notification as NotifyTurnEnd says and "updated" on its row and the
	// taskbar; off, its parent brings the reply back (ADR-0084).
	NotifySubagents bool
	// AgentTunnelCloseAfter is the Tunnels group's (§9.11.6): zero for
	// never; otherwise a positive duration.
	AgentTunnelCloseAfter time.Duration
	// Secrets are the server's saved secrets, by their metadata (§11.2).
	Secrets Secrets
	// Shortcuts are the window's shortcuts by action (§9.17): one for each
	// of ShortcutActions.
	Shortcuts map[string]KeyCombo
	// Version and Protocol are this build's, for About.
	Version  string
	Protocol int

	// The page's state, not saved: the shortcut being recorded with what
	// went wrong last.
	recording  string
	recordNote shortcutNote
}

// Agent is an agent Phroura starts sessions of (§11.2, ADR-0006).
type Agent struct {
	Kind string     // the protocol's agent kind: "claude", "codex"
	Name string     // as the interface says it, not translated
	Icon icons.Name // its mark (§7.1)
	// Command starts the agent: typed into a new session's shell, as the
	// user would (ADR-0006).
	Command string
	// Resume resumes one of its conversations, {id} standing for the
	// conversation's ID; "" for the default (ResumeCommand).
	Resume string
	// Roots are the directories on the server it keeps its conversations
	// in, one per line as the user wrote them (protocol §6.7).
	Roots string
}

// LaunchCommand is what starts a: Command, or the agent's default where
// the user left it empty.
func (a Agent) LaunchCommand() string {
	if s := strings.TrimSpace(a.Command); s != "" {
		return s
	}
	return AgentInfoOf(a.Kind).Command
}

// ResumeCommand is what resumes a conversation of a: Resume, or by default
// LaunchCommand with the agent's resume arguments, {id} standing for the
// conversation's ID. It is empty for an agent with neither.
func (a Agent) ResumeCommand() string {
	if s := strings.TrimSpace(a.Resume); s != "" {
		return s
	}
	if launch, args := a.LaunchCommand(), AgentInfoOf(a.Kind).ResumeArgs; launch != "" && args != "" {
		return launch + " " + args
	}
	return ""
}

// SetupState describes a first-setup item without localized or remote messages.
type SetupState int

const (
	SetupUnknown SetupState = iota
	SetupChecking
	SetupPending
	SetupApplying
	SetupComplete
	SetupFailed
	SetupConflict
	SetupSkipped
	SetupUnavailable // helper/home/connection not ready, or tmux absent
	SetupNoRC        // neither .bashrc nor .zshrc exists; not a completed PATH setup
	SetupUntrusted   // written, but the agent runs it only once the user approves it there
)

type SetupFailure int

const (
	SetupFailureNone      SetupFailure = iota
	SetupFailureRetryable              // SSH channel rejected (including MaxSessions)
	SetupFailureTimeout
	SetupFailureIO
	SetupFailureReport
	SetupFailureDirectories
	SetupFailureConfiguration
	SetupFailureConflict
)

// SetupMemory is host-specific runtime state supplied by the Shell.
type SetupMemory struct{ Dismissed bool }

type SetupItem struct {
	State   SetupState
	Failure SetupFailure
}

// SetupNote is the fixed sentence a file's state calls for: the app maps
// protocol §7.6's closed set of messages onto it, and the views never show
// the server's words (AGENTS.md invariant 3).
type SetupNote int

const (
	SetupNoteNone SetupNote = iota
	SetupNoteAgentNotRun
	SetupNoteNamedHooksConflict
	SetupNoteFileMissing        // skipped: the rc file or the agent's directory does not exist
	SetupNoteChanged            // conflict: the file changed between the check and the click (--expect)
	SetupNoteApproveCodex       // untrusted: approve in Codex /hooks
	SetupNoteTurnedOffCodex     // untrusted: turned off in Codex /hooks
	SetupNoteUnconfirmedCodex   // untrusted: cannot confirm approval in Codex config.toml
	SetupNoteCodexHooksOff      // conflict: hooks are turned off in Codex config.toml
	SetupNoteCodexHooksUnknown  // conflict: hooks.json holds content Codex rejects
	SetupNoteCodexNotify        // conflict: another notify holds Codex's one slot
	SetupNotePiExtension        // conflict: a pi extension of the same name is not Phroura's
	SetupNoteTmuxConflict       // conflict: the user's tmux configuration sets an option otherwise
	SetupNoteTmuxMissing        // skipped: tmux is not installed
	SetupNoteTmuxOld            // skipped: tmux is older than 3.3
	SetupNoteTooMany            // error: more changes than a report carries
	SetupNoteCodexRules         // conflict: a rules/phroura.rules of Codex's is not Phroura's (ADR-0011)
	SetupNoteStatuslineConflict // conflict: Claude's statusLine is not a command (ADR-0037)
	SetupNotePluginTaken        // conflict: Claude's settings name another "phroura" marketplace (ADR-0038)
	SetupNotePluginOff          // conflict: the user turned the Phroura plugin off in Claude (ADR-0038)
	SetupNoteKeysTaken          // conflict: the submit chord does something else (ADR-0098)
	SetupNoteKeysPrefix         // conflict: another binding starts with the chord's ctrl+x
	SetupNoteKeysPlace          // conflict: the keymap is written in a form setup does not edit
	SetupNoteClaudeOTel         // conflict: Claude's settings already configure telemetry (ADR-0101)
	SetupNoteCodexOTel          // conflict: Codex's config.toml already has its own [otel] (ADR-0101)
)

// SetupChange is one change of protocol §7.6, as the settings pages show
// it. The app makes Text and Path safe to show; Text is "" where the report
// gave none, for content that is not Phroura's current text.
type SetupChange struct {
	Op          string // proto.SetupOp* values
	Line, Lines int    // 0 for none
	Pointer     string // a JSON Pointer into the file, "" for none
	Path        string // for mkdir and rmdir: the directory, "~/..." under the server's home
	Text        string
	Suffix      string // for wrap and unwrap: what goes after the value, Text before it
	Reason      string // for keep: proto.SetupKeep* values
}

// SetupFile is a file target of protocol §7.6 with both directions of its
// changes: Add is what writing would do, Remove what undoing would do, both
// against the same file (alternatives, not steps). A skipped or
// inaccessible agent directory is a SetupFile of Kind "directory" with no
// changes.
type SetupFile struct {
	Agent, Kind string // protocol §7.6 values; Agent is "" for PATH and tmux
	// Path is "~/..." under the server's home; Resolved is a symbolic
	// link's target, "" for none. Both are untrusted display text.
	Path, Resolved string
	SetupItem
	Note        SetupNote
	Add, Remove []SetupChange
	Options     []string // tmux: options not in effect yet (Pending), or set otherwise (Conflict)
}

// Removable reports whether undoing would change anything: something in
// Remove other than what it keeps.
func (f SetupFile) Removable() bool {
	for _, c := range f.Remove {
		if c.Op != proto.SetupOpKeep {
			return true
		}
	}
	return false
}

// SetupTmux is the recommended tmux configuration (ADR-0007).
type SetupTmux struct {
	SetupItem
	// Files are the file writing goes to first, then other candidate
	// configuration files that hold a Phroura block (protocol §7.6).
	Files   []SetupFile
	Running bool // tmux's server runs: writing also sets the options in it, undoing does not
	// Written is set once writing succeeded on this connection: clients
	// attached before it keep their terminal features until they reattach.
	// Undoing clears it.
	Written bool
}

// SetupPath is "Add to PATH" (protocol §3 rule 5): ~/.bashrc and ~/.zshrc.
type SetupPath struct {
	SetupItem
	Files []SetupFile
	// Added is set once adding succeeded on this connection: shells
	// already running keep their PATH. Undoing clears it.
	Added bool
}

// SetupTarget is a file target of an agent, or its skipped or
// inaccessible configuration directory, with that directory.
type SetupTarget struct {
	SetupFile
	Directory string
}

type SetupDir struct{ Agent, Dir string }

type SetupAgent struct {
	SetupItem
	// Explicit configuration roots to preview even while checking or after I/O failure.
	Dirs    []SetupDir
	Targets []SetupTarget
	// NeedsAction remains true when a conflict/error masks other pending targets.
	NeedsAction bool
}

// SetupRun is the write or undo running, for its item's spinner.
type SetupRun struct {
	Kind  ActionKind // DoSetupPath, DoSetupPathRemove, ...; zero for none
	Agent string     // for DoSetupAgent, DoSetupStatusline, DoSetupPlugin, DoSetupOTel and their undos
}

// Setup is shared by the first-setup card and Settings' Terminal and
// Agents groups. Busy serializes all checks, writes and undos; writes and
// undos require an explicit user Action.
type Setup struct {
	Path  SetupPath
	Agent SetupAgent
	// Statusline is the optional targets of the agents (ADR-0037: Claude's
	// status line), apart from Agent: the card never asks for them.
	Statusline SetupAgent
	// Plugin is the other optional target (ADR-0038: Claude's Phroura plugin,
	// which reports the auto-compact threshold), shown like Statusline.
	Plugin SetupAgent
	// OTel is the third (ADR-0101: OTel logs to the stats process, for the
	// session data tab), shown like Statusline.
	OTel          SetupAgent
	Tmux          SetupTmux
	TmuxConfig    string
	Memory        SetupMemory
	Visible, Busy bool
	Run           SetupRun
	// Stale is set when a write or undo found the server's files changed
	// since they were shown and the app checked them again: the page asks
	// the user to look again. The next write, undo or check clears it.
	Stale bool
}

// Action is something the user chose that goes beyond the views.
type Action struct {
	Kind    ActionKind
	Request string // the request's ID
	Session string
	Project string
	Dir     string // Project's directory on the server
	Agent   string // an agent's kind, of Settings.Agents
	Role    string // the conversation's role for DoResume
	System  string // the explanation for DoSetCoordinatorSystem
	// Tab is a right island tab's ID; for DoChatHistory and the DoChatImage ones,
	// the subagents tab whose record asks, "" for the conversation's Chat.
	Tab  string
	Name string // a session's name the user typed; the host, for DoConnect and DoForgetHost; the revision, for DoDiffBase and DoDiffFork; where a file goes, for DoBrowseOpen and DoOpenWhere (OpenInRight, OpenInCenter, "" as Settings.OpenIn says)
	ID   string // conversation ID for DoResume; tunnel ID for DoTunnelClose; model ID for DoChatModelChoose; a subagent's for DoChatAgentShow
	// Speed is a Codex service tier for DoChatModelChoose, "" to leave the speed as
	// it is (ADR-0103).
	Speed string
	// Roles are the Orchestrator's Planner and Executor for DoChatModelChoose with ID
	// proto.ChatModelOrchestrator (agy, ADR-0090); by a pointer, as Action stays comparable.
	Roles *[2]proto.ChatModelRole
	// Commands are the model picker's commands for DoChatCommand (ChatCommandValid),
	// which go one after another (ADR-0113); by a pointer, as Action stays comparable.
	Commands *[]string
	// Prompt is how DoChatPromptAct answers; by a pointer, as Action stays comparable.
	Prompt *ChatPromptAct
	Method string // a channel A method, for DoRevokeGrant
	Host   string // remote host for DoTunnelCreate
	Port   int    // the remote port, for DoPort*; zero dismisses the current prompt
	// Path is a path on the server: absolute, but as the user typed it
	// for DoOpenPath.
	Path string
	// Files are local paths, for DoUploadFiles; by a pointer, as Action stays
	// comparable.
	Files *[]string
	// On is what DoChatShow shows: the Chat, or the terminal; for
	// DoPlaceProject, pinned; for DoCollapseProject, collapsed; for
	// DoSessionsOnly, that only the projects with sessions show; for
	// DoOpenChanges, that the Chat's latest card sent it, whose turn's
	// changes show (ADR-0040).
	On bool
	// Changes are the files DoGitStage, DoGitUnstage and DoGitDiscard act
	// on, as the list showed them at the click; Hunk is the hunk DoGitHunk
	// acts on. By pointers, as Action stays comparable. Those writes and
	// DoGitCommit give Diff.Repo at the click as Dir: the tab may have
	// turned to another worktree since.
	Changes *[]DiffFile
	Hunk    *GitHunkRef
	// Item is an attachment's ID in Session's Chat, for DoChatAttachRemove and
	// DoChatAttachCopy.
	Item int
	// Image is an image of Session's Chat, for DoChatImage and the others; by a
	// pointer, as Action stays comparable.
	Image *ChatImageKey
	// Index is the place among the pinned projects, for DoPlaceProject.
	Index int
	// Items are the entries DoBrowseRemoveAsk asks about, and those
	// DoBrowseMove, DoBrowseCopy and DoBrowseDuplicate act on, as the browser
	// listed them at the click; by a pointer, as Action stays comparable.
	Items *[]BrowseItem
	// Perm is the permission bits DoBrowseChmod sets, as 0o644.
	Perm uint32
	// Base is the optional start ref for DoNewWorktree.
	Base string
	// Branch is the expected worktree branch shown in DoRemoveWorktree.
	Branch string
	// Head is the expected worktree HEAD revision in DoRemoveWorktree.
	Head string
	// DeleteBranch tells DoRemoveWorktree to also delete Branch after removal.
	DeleteBranch bool
	// Track has DoGitBranchCreate set Base, a remote-tracking branch, as
	// the new branch's upstream; Force has DoGitBranchDelete delete a branch
	// git refused as unmerged.
	Track, Force bool
	// Table is a table of a Chat's reply, for DoChatTableCopy, DoChatTableImage
	// and DoChatTableCSV (ADR-0137); by a pointer, as Action stays comparable.
	Table *ChatTable
}

// ChatTable is a table of a Chat's Markdown that the user copies or saves
// (ADR-0137). Its text came from the agent: what it is made into escapes it.
type ChatTable struct {
	// Markdown is the table's source as the reply has it: the copy's text.
	Markdown string
	// Cells are its rows, the header row first, each as many cells as the header
	// has, every cell the text it reads as: Markdown's marks taken out, a line
	// break within it a "\n".
	Cells [][]string
	// Picture draws the table as it shows, for DoChatTableImage: on the UI
	// thread, outside a frame (it lays out and draws in memory). nil for the
	// other actions.
	Picture func() (*image.RGBA, error)
}

// ActionKind is the kind of an Action.
type ActionKind int

const (
	DoAllow          ActionKind = iota // allow Request once
	DoAllowAlways                      // allow Request and what its grant key covers, in the session
	DoAllowAlwaysAll                   // allow Request and what its grant key covers, in every session on its server, for good (ADR-0136)
	DoDeny
	DoSaveSecret
	DoCancel      // cancel Request
	DoPickFiles   // open the system's file dialog for Request
	DoCopy        // copy the text of Request, a copy card, to the clipboard
	DoOpenSession // show Session, attaching it if it has no tab
	DoDetach      // close Session's terminal tab: its tmux client detaches, the session runs on
	// DoNewSession makes a session in Project at Dir, or in the shown
	// one's, running Agent's launch command (§9.13, ADR-0006), or only
	// the login shell for no Agent. Its name is ph-<project>-<n>. When no
	// project holds Dir, Dir becomes a project too, lest the session land
	// in Other (ADR-0032).
	DoNewSession
	DoRenameSession // rename Session to Name, as the user typed it
	DoCloseSession  // end Session, as the user confirmed (§9.13)
	DoHistory       // the user opened Dir's history: list it again
	// DoResume makes a session in Dir resuming Agent's conversation ID
	// (ADR-0006); Session names the resumable row it came from, if any,
	// which goes as the session is made (§9.2).
	DoResume
	// DoForgetSession takes Session's resumable row out of the left
	// column (§9.2): its conversation stays in the project's history.
	DoForgetSession
	// DoAddProject makes Dir, a folder on the server as the user chose it
	// ("~", "~/…" or absolute), a project (ADR-0032), unpinned; nothing if
	// it is one already.
	DoAddProject
	// DoRemoveProject takes the project at Dir out of the left column. Its
	// sessions go to Other, untouched.
	DoRemoveProject
	// DoPlaceProject pins the project at Dir and puts it at Index among the
	// pinned ones (clamped) when On; else unpins it, to its place by name.
	DoPlaceProject
	// DoRenameProject names the project at Dir Name on this machine; ""
	// gives it back its folder's name.
	DoRenameProject
	// DoCollapseProject collapses the group at Dir when On, else opens it;
	// Dir "" is Other's.
	DoCollapseProject
	// DoSessionsOnly lists only the projects with sessions when On, else
	// all of them (ADR-0116).
	DoSessionsOnly
	// DoSwitchHost tells that the user opened the host list (§9.14): the
	// app reads ~/.ssh/config again, so that edits show.
	DoSwitchHost
	// DoConnect connects the window to Name, a HostEntry's Target or what
	// the user typed (§9.14), leaving the server it is connected to.
	DoConnect
	// DoForgetHost takes Name out of the recent hosts.
	DoForgetHost
	// DoRedeployHelper checks the server's helper again and deploys this
	// build's where it differs (protocol §3).
	DoRedeployHelper
	// DoCheckUpdate asks the server for a newer build of the dev channel
	// (ADR-0036); DoInstallUpdate installs the one Update offers and
	// starts it. Only the user's click sends the latter.
	DoCheckUpdate
	DoInstallUpdate
	// The right island's tabs; the view has already taken a closed tab
	// away.
	DoCloseTab
	DoPreviewReload // reload Tab's page, as its Reload and Retry buttons do
	DoPreviewBack
	DoPreviewForward
	DoPreviewOpenBrowser // open Tab's URL in the system's browser
	// DoBrowserTakeOver gives the agent's web tab Tab to the user, or the
	// tab of the handoff card Request, which it then shows (protocol §5.7);
	// DoBrowserHandBack gives it back to the agent.
	DoBrowserTakeOver
	DoBrowserHandBack
	// DoOpenUnowned moves the unassigned Tab into the shown session's
	// tabs and shows it; DoClearUnowned closes it, or all of them for "".
	// The view has already taken it out of Unowned.
	DoOpenUnowned
	DoClearUnowned
	// DoRetryConnection retries immediately while reconnecting, or reconnects
	// while disconnected; corresponds to conn.Manager.RetryNow.
	DoRetryConnection
	DoTunnelClose      // ID identifies the tunnel
	DoTunnelCreate     // Host and Port are the remote target
	DoTunnelPreview    // show the tunnel ID, to the server's loopback, in the shown session
	DoPortPreview      // forward Port if needed, then show it in the shown session
	DoSetupPath        // write PATH's block into the rc files shown (§11.3), then check again
	DoSetupAgent       // write Agent's hooks, notify and docs in its directories shown (§11.4)
	DoSetupTmux        // write the recommended tmux configuration shown (§11.3)
	DoSetupPathRemove  // undo what Phroura wrote for PATH (ADR-0010)
	DoSetupAgentRemove // undo what Phroura wrote for Agent
	DoSetupTmuxRemove  // undo the tmux block; the running server keeps its options
	DoSetupDismiss     // Shell remembers "Do not show again" for the whole card
	DoSetupRecheck     // read-only; also refreshes Settings when the card is dismissed
	DoSetupRestore     // Shell forgets "Do not show again" for this host
	// DoServerSettingsCopy gives the window's server the layer of the
	// settings of the server keyed Name (ADR-0086); DoServerSettingsDefault
	// the defaults. Both decide the server card's question.
	DoServerSettingsCopy
	DoServerSettingsDefault
	// DoSetupStatusline wraps Agent's status line command in its directories
	// shown (ADR-0037); DoSetupStatuslineRemove undoes it.
	DoSetupStatusline
	DoSetupStatuslineRemove
	// DoSetupPlugin turns Claude's Phroura plugin on in Agent's directories
	// shown (ADR-0038); DoSetupPluginRemove undoes it.
	DoSetupPlugin
	DoSetupPluginRemove
	// DoSetupOTel points Agent's OTel logs at the stats process in its
	// directories shown (ADR-0101, setup --otel); DoSetupOTelRemove undoes it.
	DoSetupOTel
	DoSetupOTelRemove
	// The right island's tab menu (§9.11.1), for Tab.
	DoPinTab
	DoUnpinTab
	DoCloseOtherTabs // close the session's other tabs but the pinned ones
	// The file viewer (§9.11.3), for Tab.
	DoFileReveal   // show the file in the file browser, chosen
	DoFileReload   // read the file again
	DoFileDiff     // show the file's change in a diff tab
	DoFilePart     // read the other end of a long file than it shows
	DoFileDownload // save a copy of the file on this machine, where the user chooses
	DoImageCopy    // put the image, as it shows, on the clipboard (§9.11.4)
	// Editing the file's text (ADR-0059), for Tab: only the user's clicks
	// and keys send these.
	DoFileEdit      // make the text editable
	DoFileEditEnd   // leave editing, losing what is not saved: the view asked first
	DoFileSave      // write the text to the file, when it still is what was read
	DoFileSaveOver  // write it over whatever the file holds now, or anew when it is gone
	DoFileSaveEnd   // DoFileSave, then leave editing
	DoFileSaveClose // DoFileSave, then close the tab
	// DoUnsavedDiscard does what Unsaved asked about, losing the changes.
	DoUnsavedDiscard
	// The file browser (§9.11.5), for Tab.
	DoBrowseGo      // show directory Path
	DoBrowseOpen    // open Path: a file in its tab, a directory here
	DoBrowseTermDir // show the directory of the shown session's pane
	DoBrowseRefresh // list the directory again
	DoBrowseChanges // show the working tree's changes in a diff tab, or Path's when set
	DoBrowseExpand  // open directory Path in the tree (Browse.Expanded)
	DoBrowseCollapse
	DoBrowseCollapseAll
	// The file browser's writes (§9.11.5, ADR-0059), for Tab: only ever the
	// user's click or key, never an agent's.
	DoBrowseNewFile    // type a new file's name in folder Path (Browse.Edit)
	DoBrowseNewDir     // type a new folder's name in folder Path
	DoBrowseRename     // type entry Path's new name
	DoBrowseEditCommit // take Browse.Edit's name: create or rename
	DoBrowseEditCancel // leave it
	// DoBrowseRemoveAsk asks before removing Items (Browse.Remove);
	// DoBrowseRemove removes what it asked about.
	DoBrowseRemoveAsk
	DoBrowseRemove
	DoBrowseChmod     // set entry Path's permission bits to Perm
	DoBrowseOpCancel  // stop the write running (Browse.Op)
	DoBrowseOpDismiss // forget the write that failed
	// The writes that take several entries, or files of this computer
	// (ADR-0059 stage 3).
	DoBrowseMove      // move Items into folder Path, replacing nothing
	DoBrowseCopy      // copy Items into folder Path, replacing nothing
	DoBrowseDuplicate // copy the one of Items beside itself, under a name with a number
	DoBrowseUpload    // open the system's file dialog, and upload what is chosen into folder Path
	DoBrowseDropFiles // upload the local Files dropped on the browser into folder Path
	DoBrowsePaste     // upload the files on the clipboard, if any, into folder Path
	DoDownload        // save a copy of Path on this machine, where the user chooses
	// DoInsertPath types Path into the shown session's input line, quoted
	// for the shell, without Enter, or into its Chat's box while that shows
	// (§9.16); DoInsertCommit the commit hash Name the same way (§9.8).
	DoInsertPath
	DoInsertCommit
	// DoBrowseProject shows the file browser of Project, at Dir, in the
	// shown session's right island (§9.13, §9.17); Chat's directory sends
	// only Dir.
	DoBrowseProject
	// The right island's "+" menu (§9.11.1): DoOpenPath opens Path, as the
	// user typed it, from the shown session's project; DoOpenChanges its
	// working tree's changes, or Dir's when set, as Chat's branch sends
	// the agent's, choosing Path, a file of Chat's card, when set, and
	// showing the last turn's changes for On (ADR-0040); DoOpenComplete lists the directory Path, the
	// path typed up to its last slash, into Model.Complete; DoOpenPreview
	// previews the URL Path, on the server's loopback, as PreviewURL made
	// it.
	DoOpenPath
	DoOpenChanges
	DoOpenComplete
	DoOpenPreview
	// DoPickerGo shows directory Path in the folder picker, the home directory
	// for none (§9.13).
	DoPickerGo
	// DoPickerMkdir makes Path, the folder the folder picker shows missing,
	// and the missing ones above it, as the user confirmed (§9.13); the
	// picker then lists it, or tells in Problem why it was not made.
	DoPickerMkdir
	// The diff tab (§9.8), for Tab: the user chose another file (Chosen),
	// or asked to list the changes again after they failed.
	DoDiffChoose
	DoDiffRetry
	// DoDiffBase compares Tab's changes with the revision Name instead,
	// as "main" or "HEAD"; DoDiffFork with the commit where the branch
	// Name and the working tree's commit forked. DoDiffRefs reads the
	// branches the choice is among. DoDiffTurn compares Tab's changes with
	// before the turn of its session's Chat's latest card (ADR-0040).
	DoDiffBase
	DoDiffFork
	DoDiffTurn
	DoDiffRefs
	// DoDiffWorktree shows the changes of the worktree at Path in Tab, or
	// in the tab that already shows them (§9.8).
	DoDiffWorktree
	// DoDiffMode shows Tab's other view, which its Diff.Mode already is.
	DoDiffMode
	// DoHistoryScope lists Tab's history anew, as its History.All says;
	// DoHistoryMore reads the next older commits, DoHistoryRetry reads the
	// first again after that failed.
	DoHistoryScope
	DoHistoryMore
	DoHistoryRetry
	// DoHistoryOpen shows the changes of the commit Name, a hash History
	// lists, in Tab; DoCompareClose shows the working tree's again, or the
	// history the commit was opened from. DoHistoryCopy puts the whole
	// message of the commit Name on the clipboard, which the list doesn't
	// carry (§9.8).
	DoHistoryOpen
	DoCompareClose
	DoHistoryCopy
	// DoDiffAll lists all of Tab's changes, not only those under the
	// path an agent narrowed them to (Diff.Filter).
	DoDiffAll
	// The Git tab's writes (§9.8, ADR-0031), for Tab, only ever on the
	// user's click: DoGitStage, DoGitUnstage and DoGitDiscard act on the
	// files Changes, DoGitHunk on Hunk of the chosen file. DoGitCommit
	// commits as Diff.Commit says; DoGitAmend asks for the last commit's
	// message for the box, Amend just turned on. DoGitCancel stops the
	// running job, DoGitTerminal runs the failed one's command in a new
	// session, DoGitDismiss forgets it.
	DoGitStage
	DoGitUnstage
	DoGitDiscard
	DoGitHunk
	DoGitCommit
	DoGitAmend
	DoGitCancel
	DoGitTerminal
	DoGitDismiss
	// The branches and the sync (ADR-0031 stages 3, 4), each the user's
	// click in Dir, the worktree the tab showed then. DoGitSwitch switches
	// to the local branch Name. DoGitBranchCreate creates the branch Name
	// at Base ("" for HEAD), tracking Base while Track, and switches to it
	// while On. DoGitBranchDelete deletes the local branch Name, which was
	// at Head as it showed, with -D while Force. DoGitFetch fetches,
	// DoGitPull pulls fast-forward only, DoGitPush pushes to the upstream,
	// or for a first push to the remote Name, setting it as the upstream.
	DoGitSwitch
	DoGitBranchCreate
	DoGitBranchDelete
	DoGitFetch
	DoGitPull
	DoGitPush
	// DoRevealDownload shows the downloaded copy at local Path in the
	// system's file manager, from NoticeDownloaded's toast.
	DoRevealDownload
	// DoRevokeGrant forgets "Always allow in this session" of Session,
	// Method and the grant key in Name (§11.2).
	DoRevokeGrant
	// DoSecretsLoad lists the server's secrets again; DoSecretDelete
	// deletes the one of scope Session named Name (§11.2).
	DoSecretsLoad
	DoSecretDelete
	// DoTestNotification shows a system notification as Notifications'
	// settings would (§9.6).
	DoTestNotification
	// DoCloseWindow closes the window, as the user chose in the close dialog.
	DoCloseWindow
	// DoHideToTray hides the window behind a tray icon, as the user chose
	// there (§9.19).
	DoHideToTray
	// DoPassphrase unlocks the key Host.Passphrase asks for with its
	// Value; DoPassphraseCancel gives none, which stops the connection.
	DoPassphrase
	DoPassphraseCancel
	// DoTrustHostKey adds the unknown host key of Host.Detail to
	// known_hosts and connects again (ADR-0012).
	DoTrustHostKey
	// DoLayoutChanged: the user dragged a pane's width or reset it; the
	// window keeps Panes for the next start (§2.2).
	DoLayoutChanged
	// The terminal's search bar (§9.12), for Session: DoSearchText looks for
	// Name, as the user typed it ("" clears what was found, the bar staying
	// open); DoSearchNext goes to an older match, DoSearchPrevious to a newer
	// one; DoSearchEnd: the bar closed.
	DoSearchText
	DoSearchNext
	DoSearchPrevious
	DoSearchEnd
	// DoUploadFiles uploads the local Files dropped on Session's terminal,
	// and types their paths on the server into its input line (§9.12).
	DoUploadFiles
	// DoUploadClipboardImage does that with the clipboard's image for the
	// shown session, whatever else the clipboard holds (§9.9).
	DoUploadClipboardImage
	// DoUploadCancel cancels the upload Model.Upload shows.
	DoUploadCancel
	// DoChatShow shows Session's Chat, or its terminal (On), as the user chose.
	DoChatShow
	// DoChatHistory asks for the rows before those Session's Chat holds, or the
	// record its subagents tab Tab shows.
	DoChatHistory
	// DoChatAgentShow shows, in Session's subagents tab, the record of the agent's
	// own subagent ID, of the workflow run Name if that is not "": the tab opens and
	// is chosen, the right island shows (ADR-0067). With no ID the tab shows its list
	// again.
	DoChatAgentShow
	// DoAgentsShow opens Session's subagents tab and chooses it, the right island
	// showing (ADR-0067): the user's doing only.
	DoAgentsShow
	// DoSwarmBoardShow opens, in Session's subagents tab, the board of its
	// conversation's swarm, or with On false goes back to the tab's list (ADR-0110 §6).
	DoSwarmBoardShow
	// DoSwarmHistory asks for older posts of the board Session's subagents tab shows.
	DoSwarmHistory
	// DoStatsShow opens Session's data tab and chooses it, the right island
	// showing (ADR-0101): the user's doing only.
	DoStatsShow
	// DoChatCopy puts Name on the clipboard: a message of a Chat. DoCopyText
	// puts Name there too: what a menu of the Git tab copies (§9.8).
	DoChatCopy
	DoCopyText
	// DoChatLink opens Path, a link in a reply in Session's Chat, once it is parsed.
	DoChatLink
	// DoChatImage takes Image, an image a tool's result or a message of the user's
	// in Session's Chat carries, from the server into ChatPane.Images, made small
	// for its tile (ADR-0039, ADR-0041).
	// DoChatImageFull decodes it whole, for the full-window view, and lets go of the
	// others' whole images; DoChatImageCopy puts it on the clipboard.
	DoChatImage
	DoChatImageFull
	DoChatImageCopy
	// DoChatTableCopy puts Table, a table of a reply in a Chat, on the clipboard:
	// as HTML, which pastes as a table into a spreadsheet or a document, and as its
	// Markdown for text. DoChatTableImage puts a PNG of it there, drawn by
	// Table.Picture; DoChatTableCSV saves it as a CSV file where the user chooses
	// (ADR-0137). The user's clicks only.
	DoChatTableCopy
	DoChatTableImage
	DoChatTableCSV
	// DoChatSend sends Name, what the user wrote in Session's Chat, to its agent, if
	// nothing stands in the way (ADR-0023); otherwise it stays in the box. As the agent
	// runs it goes into the TUI's own queue (ADR-0098); On sends it after this turn,
	// Codex's follow-up, for an agent with ChatSteerTurn.
	DoChatSend
	// DoChatInterrupt interrupts Session's agent as it runs.
	DoChatInterrupt
	// DoChatSendNow has Session's agent send what its TUI queued at once (protocol
	// §6.34); DoChatWithdraw pulls what can come back of it into the Chat's box.
	DoChatSendNow
	DoChatWithdraw
	// DoChatPromptAct answers the prompt Session's Chat shows as a panel of its own, as
	// Prompt says, on the screen of its token (ADR-0124).
	DoChatPromptAct
	// DoChatCommand sends Name, a command of the Chat's model picker (ChatCommandValid),
	// to Session's agent as DoChatSend would, and waits for its result (ADR-0024).
	DoChatCommand
	// DoChatModels loads the available model choices for Session's picker.
	DoChatModels
	// DoChatModelChoose applies the model ID and reasoning effort in Name.
	DoChatModelChoose
	// DoChatModelMenu opens the native model menu on OpenCode's home screen.
	DoChatModelMenu
	// DoAgentModels reads Agent's models on the server for the preset editor
	// (ADR-0073), unless they were read on this connection; On reads them
	// again.
	DoAgentModels
	// DoUsageProbe asks Agent for its account's usage again (§11.7,
	// ADR-0096): its own command, run on the server.
	DoUsageProbe
	// DoSpendRetry asks for the analytics again after a failure (ADR-0111).
	DoSpendRetry
	// DoChatAttach opens the system's file dialog, for files to attach to Session's
	// Chat (ADR-0025).
	DoChatAttach
	// DoChatAttachFiles attaches Files, local paths dropped on Session's Chat.
	DoChatAttachFiles
	// DoChatAttachPaste attaches what the clipboard holds, files or an image, to
	// Session's Chat: a paste into its box with no text on the clipboard.
	DoChatAttachPaste
	// DoChatAttachRemove takes the attachment Item out of Session's Chat.
	DoChatAttachRemove
	// DoChatAttachCopy puts the attachment Item of Session's Chat, an image, on the
	// clipboard, from its file on this machine (ADR-0041).
	DoChatAttachCopy
	// DoChatAttachServer attaches Path, an image already on the server (absolute, a
	// chat.files root joined with a candidate), to Session's Chat: picked in the box's
	// @ popup (ADR-0131 §4). Nothing uploads, and removing it deletes nothing.
	DoChatAttachServer
	// DoChatCommands reads the / command and skill list of Session's Chat's pane
	// into its ChatPane.Commands, for the box's popup (ADR-0131, protocol §6.39).
	DoChatCommands
	// DoChatFiles reads the @ candidates for Name, the query without the @, into
	// Session's ChatPane.Files (protocol §6.40). The box's command mode asks for them
	// too, for a word past the command's first, Name the word without its quotes
	// (ADR-0134 §5).
	DoChatFiles
	// DoShellRun runs Name, a command the user wrote in the command mode of Session's
	// Chat, on the server in the agent's directory (ADR-0134, protocol §6.41 shell.run).
	// The view has added its run to ChatPane.Shell.Jobs, ShellStarting, Item its Key:
	// the app fills it as shell.run answers and its shell.job events come, or refuses
	// it (ShellRefused), never leaving it starting. Only the user's Enter or click in
	// the Chat sends it.
	DoShellRun
	// DoShellCancel stops the run Item of Session's Chat (shell.cancel): its last
	// shell.job event says ShellCanceled.
	DoShellCancel
	// DoShellForward asks the server for the message the ended run Item of Session's
	// Chat makes (shell.forward), which ChatPane.ShellForwarded puts into its box.
	DoShellForward
	// DoShellComplete reads what completes Name, the text before the caret of the box
	// in command mode, "" for an empty box, into Session's ChatPane.Shell.Complete
	// (shell.complete).
	DoShellComplete
	// DoChooseServer makes the server whose model sends it the window's current
	// one (ADR-0088): the center and the right island show its sessions.
	DoChooseServer
	// DoDisconnectServer takes the server whose model sends it out of the
	// window, closing its connection; its tmux sessions go on (§9.13).
	DoDisconnectServer
	// DoNewWorktree creates a managed Git worktree at <main>/.phroura/worktrees/<Name>
	// (or from Repo/Dir). When On is true, opens a new session (with Command) in it.
	DoNewWorktree
	// DoRemoveWorktree removes the linked Git worktree at Path (forcing when On
	// is true, and deleting Branch when DeleteBranch is true).
	DoRemoveWorktree
	// DoTabToCenter moves the shown session's right tab Tab, a file, an image or
	// a Git tab, into the center and shows it in the focus stack (ADR-0108 §4);
	// DoTabToRight moves the center's doc Tab into the shown session's right
	// island and shows it there, the island showing too.
	DoTabToCenter
	DoTabToRight
	// DoOpenWhere answers the OpenAsk whose ID is Item (ADR-0108 §3): Name is
	// OpenInRight or OpenInCenter, "" for the user going without choosing,
	// which opens nothing.
	DoOpenWhere
	// DoChangeOpen opens the change of the entry of the Git tab Tab's list whose
	// path is Path and Staged On, as it lists it now, as a change doc of the
	// center, or shows the one open (ADR-0120 §3). Item 1 takes the keyboard to
	// the doc (the head's "Open in center"), 0 leaves it in the list (a click in
	// the list while files open in the center).
	DoChangeOpen
	// DoNewCoordinatorSession takes Agent, Project and Dir like DoNewSession.
	DoNewCoordinatorSession
	// DoSetCoordinatorSystem saves System for this server. An empty value
	// uses the default, as does DoResetCoordinatorSystem.
	DoSetCoordinatorSystem
	DoResetCoordinatorSystem
)

// Where the user's files and Git tabs open (Settings.OpenIn, ADR-0108 §2), and
// what DoOpenWhere and DoBrowseOpen's Name say.
const (
	OpenInAsk    = ""
	OpenInRight  = "right"
	OpenInCenter = "center"
)

// OpenAsk is the question where what the user opened goes (ADR-0108 §3).
type OpenAsk struct {
	// ID tells it from the questions before it: DoOpenWhere gives it back as
	// Item.
	ID int
	// Title is what opens, as its tab will be called.
	Title string
}

// do sends a to m.Do.
func (m *Model) do(a Action) {
	if m.Do != nil {
		m.Do(a)
	}
}

// RequestOutcome is a closed card's structured outcome. Zero keeps legacy fixtures.
type RequestOutcome int

const (
	OutcomeUnspecified RequestOutcome = iota
	OutcomeAllowed
	OutcomeDenied
	OutcomeCancelled     // the agent cancelled it (request.cancel)
	OutcomeExpired       // nobody answered in time (protocol §5.4)
	OutcomeDisconnected  // the SSH connection dropped
	OutcomeSessionClosed // the session that asked was closed or replaced
	OutcomeUserCancelled // the user cancelled an input card (§9.4, §9.5)
	OutcomeSettingsOff
	OutcomePhoneAllowed
	OutcomePhoneDenied
	OutcomePhoneHandled
	OutcomeSpawnClaimFailed
)

// AutoSplit is the choice of what a stack opened for spawned agents shows.
type AutoSplit string

const (
	AutoSplitOff      AutoSplit = "off"
	AutoSplitTabs     AutoSplit = "tabs"
	AutoSplitOverview AutoSplit = "overview"
	AutoSplitGrid     AutoSplit = "grid"
)

// View is the view such a stack starts in, and false for no stack: that is every
// value but those above, the zero one too.
func (a AutoSplit) View() (panes.View, bool) {
	switch a {
	case AutoSplitTabs:
		return panes.ViewTabs, true
	case AutoSplitOverview:
		return panes.ViewOverview, true
	case AutoSplitGrid:
		return panes.ViewGrid, true
	}
	return panes.ViewTabs, false
}
