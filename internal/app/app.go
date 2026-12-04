// Package app connects the terminal's UI model to SSH, tmux and channel A.
// Model, Start, AfterFrame and Shutdown belong to the UI thread. Background
// callbacks publish model changes exclusively through Platform.Post.
package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"
	"golang.org/x/crypto/ssh"

	"phroura/internal/chana"
	"phroura/internal/conn"
	"phroura/internal/deploy"
	"phroura/internal/localstate"
	"phroura/internal/panes"
	"phroura/internal/proto"
	"phroura/internal/sshx"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/view"
	"phroura/internal/ui/widget"
)

type Notification struct {
	ID, Title, Body string
	OnClick         func() // Called on the UI thread.
}

type Platform interface {
	Notify(Notification)
	Focused() bool
	// Activate shows the window, from the tray too, and gives it the
	// keyboard. Only for what the user did (AGENTS.md invariant 4).
	Activate()
	Close()
	// HideToTray hides the window behind a tray icon that brings it back,
	// connected (DESIGN §9.19), or minimizes it where there can be no icon:
	// a window hidden without one could never come back.
	HideToTray()
	Post(fn func())
	NewPage() (Page, error)
	// SetTitle shows the title the shown session's terminal gave itself
	// in the window's title; the platform adds the brand. Empty shows only the brand.
	SetTitle(title string)
	// SetIcon shows state on the app icon (DESIGN §9.18, ADR-0070): the lit
	// icon on the window and a kiln-red dot on its taskbar button while
	// requests or agents wait for the user, the idle icon and a gray dot
	// while only what happened unseen is left, the idle icon alone otherwise.
	// It never activates the window (AGENTS.md invariant 4).
	SetIcon(state IconState)
	// SetColorMode uses the settings index: system (0), light (1), dark (2).
	// Both preference setters also work before the window/event loop exists.
	SetColorMode(mode int)
	SetLocale(locale string)
	OpenExternal(url string)
	// SaveFile blocks and must only be called in a worker. Empty means canceled.
	SaveFile(name string) (string, error)
	DownloadsDirectory() (string, error)
	OpenLocal(localPath string) error
	ShowInFolder(localPath string)
	// WriteClipboard puts text on the clipboard; it may block while
	// another program holds the clipboard, so call it off the UI thread.
	// Agents' texts reach it only by the user's click on a copy card.
	WriteClipboard(text string) error
	// WriteClipboardHTML puts html on the clipboard, with text for programs that
	// paste no HTML; it may block as WriteClipboard does. Only the user's copying a
	// table of a Chat calls it (ADR-0137).
	WriteClipboardHTML(html, text string) error
	// WriteClipboardImage puts a PNG on the clipboard, for programs that
	// paste images; it may block as WriteClipboard does. Only the user's
	// copying an image calls it (DESIGN §9.11.4).
	WriteClipboardImage(png []byte) error
	// ChooseFiles shows the system's file dialog for an agent's file
	// request, offering accept's extensions first, and returns what the
	// user chose, in order: none when cancelled. It blocks; call it in a
	// worker.
	ChooseFiles(multiple bool, accept []string) ([]LocalFile, error)
	// LocalFiles, ClipboardFiles and ClipboardImage may block; call them only in a worker.
	LocalFiles(paths []string) ([]LocalFile, error)
	ClipboardImage() ([]byte, error)
	ClipboardFiles() ([]string, error)
	// ConfirmUpload asks once more before uploading total bytes, past
	// proto.PickConfirmBytes (DESIGN §9.5). It blocks; call it in a worker.
	ConfirmUpload(total int64) bool
}

// LocalFile is a file the user chose on this computer.
type LocalFile struct {
	Name string // its base name
	Size int64
	Open func() (io.ReadCloser, error)
}

// Page methods are called on the UI thread, and OnLoad delivers there too,
// as mygo's event listeners run on the main thread: the app handles a load
// event in order with its posted work, so that an older navigation's event
// cannot finish a load begun after it.
type Page interface {
	LoadURL(url string) error
	Reload()
	GoBack()
	GoForward()
	CanGoBack() bool
	CanGoForward() bool
	URL() string
	OnLoad(fn func(failedURL string, err error))
	// OnTitle gives fn the title the page gives itself as it changes,
	// untrusted, on the UI thread.
	OnTitle(fn func(title string))
	// OnNavigate gives fn every navigation of the page LoadURL did not
	// start, whoever started it (a click, a form, a redirect, a script,
	// CDP), on the UI thread, before it happens; false cancels it. fn must
	// not block. Only agent browser tabs set it (protocol §5.7).
	OnNavigate(fn func(url string) bool)
	View(c *ui.Context, slot ui.Element)
	// Capture returns a PNG of the page as it shows and the width in DIPs
	// its web view showed at. It runs off the UI thread and may block
	// while the web view is not built (protocol §5.5 preview.screenshot):
	// callers bound it.
	Capture() ([]byte, float64, error)
	Destroy()
}

type Options struct {
	desktopInput *atomic.Int64    // shared by the window's Apps for quiet spawn offers
	windowPage   func() view.Page // the page drawn by the shared window, on the UI thread
	// Connected runs on the UI thread after the first successful connection.
	Connected func()
	// Current reports whether this App is the window's current server's
	// (ADR-0088); nil: it is. One behind keeps the page it last showed,
	// which is not on the screen.
	Current func() bool
	// Deploy overrides helper setup. Nil uses embedded builds and BinDir.
	Deploy func(context.Context, *ssh.Client, func(deploy.Progress)) (deploy.Result, error)
	// SetupExec overrides setup exec for tests.
	SetupExec          func(context.Context, *ssh.Client, string, deploy.SetupOptions) (proto.SetupReport, error)
	SetupMemory        view.SetupMemory
	SetupMemoryPending bool // Shell is still loading this host's remembered choices.
	// ServeDial overrides the SSH exec of channel B's serve (unit tests).
	ServeDial   func(context.Context) (io.ReadWriteCloser, error)
	BinDir      string // Relative to remote home; empty uses proto.BinDir.
	Host        string
	Session     string
	ConfigPath  string
	Platform    Platform
	Logf        func(format string, args ...any)
	Dial        func(ctx context.Context) (*ssh.Client, error)
	NewTerminal func(o terminal.Options) (*terminal.Terminal, error)
	RunDir      string
	TmuxSocket  string
	// BrowserPort is WebView2's DevTools port on loopback, 0 when it was
	// started without one: browser control (ADR-0035) works only with it.
	BrowserPort int
	// Updates is the dev channel (ADR-0036); nil in builds without it.
	// UpdatesBlocked: a build of the channel that cannot replace itself
	// where it is installed, which About says.
	Updates        Updates
	UpdatesBlocked bool
	// Keys keeps the private keys unlocked with a passphrase, for the
	// window's life: reconnecting and other hosts do not ask again.
	Keys *sshx.KeyCache
	// SessionGiven: Session was asked for (the -session flag), and shows
	// first whatever tabs are remembered.
	SessionGiven bool
	// LoadTabs calls done with the tabs remembered for Host, in the tab
	// bar's order, and the one shown (DESIGN §9.14): at once, or once the
	// local state is read, lest a connection quicker than the read take
	// "none yet" for "none". TabsChanged keeps them as they change. All
	// run on the UI thread.
	LoadTabs    func(done func(localstate.Tabs))
	TabsChanged func(localstate.Tabs)
	// Project callbacks run on the UI thread; loading waits for local state.
	LoadProjects    func(done func(localstate.Projects, bool))
	ProjectsChanged func(localstate.Projects)
	// Reconnect connects to Host afresh, after the user trusted its host
	// key on the first connection (ADR-0012). UI thread.
	Reconnect func()
}

type App struct {
	projects         localstate.Projects
	projectsReady    bool
	projectsRecorded bool
	projectWaiting   []view.Action
	// projectsStart are the sessions open at start that the list imported
	// lacked: made with the window, they join the import as they come.
	projectsStart                map[string]bool
	sessionDirs                  map[string]string
	setup                        *setupConnection
	modelsEpoch                  int // agent.models answers of an older hello are dropped (ADR-0073)
	setupMemory                  view.SetupMemory
	setupMemoryReady             bool
	spawnState                   chana.SpawnState
	spawnMu                      sync.Mutex
	spawnSettings                chana.SpawnSettings
	inputAt                      map[string]time.Time // under spawnMu: the user's last input by session (§5.3)
	appliedSubagents             view.Subagents
	spawnSettingsVersion         uint64 // UI thread; changes when compiled settings are replaced
	spawnExpiries                map[string]*spawnExpiry
	spawnNoSignal                map[string]bool
	appliedSpawnAgents           []view.Agent
	permissions                  chana.Policy
	browserOn                    atomic.Bool // the browser control setting, for channel A's goroutines
	browserKeeper                Page        // keeps WebView2's browser process up for browser control
	permissionCards              map[string]*permissionCard
	icon                         IconState // what SetIcon last showed
	iconDue                      bool      // iconSoon posted a sync not yet run
	childNews                    bool      // NotifySubagents as syncChildNews last applied it
	o                            Options
	m                            view.Model
	ctx                          context.Context
	cancel                       context.CancelFunc
	started, shutdown, connected bool // UI thread
	current                      *connection
	terminals                    map[string]*terminalTab
	rightTabs                    map[string]rightTab
	previewIDs                   map[string]string
	previewConns                 map[string]*connection // the connection whose channel gave each preview ID
	agentSeq                     uint64                 // orders agents' openings of previews
	captureWait                  *captureWait
	shotTurn                     chan struct{} // held by the screenshot capturing
	rights                       map[string]*view.RightPane
	rightSession                 string
	nextOpenAsk                  int
	pendingOpen                  func(string)
	newOpenAskID                 func() int
	watched                      string                 // what view.Model.Watched last said
	spawnRounds                  map[string]*spawnRound // by the tmux id of the session whose children they are
	nextTerminal, nextPreview    int
	nextFile                     int
	nextBrowse                   int
	nextAgents, nextStats        int
	nextDiff, nextDownload       int
	nextChange                   int
	diffSeq                      uint64                  // orders diff tabs' openings and the user's choices in them
	gitJobs                      map[string]*diffTab     // UI thread: the Git tabs' running writes by job ID (ADR-0031)
	gitEarly                     map[string]proto.GitJob // UI thread: git.job events that came before git.run's answer
	worktrees                    worktreeState           // UI thread: cached Git worktrees and add/remove jobs (ADR-0091)
	fsJobs                       map[string]*browseTab   // UI thread: the browsers' running removals by job ID (ADR-0059)
	fsEarly                      map[string]proto.FSJob  // UI thread: the ends of fs.job that came before fs.run's answer
	// What waits for the user's answer about unsaved changes (unsavedAsk),
	// and unsavedOK while it goes on after it. UI thread.
	unsavedMatch       func(*fileTab) bool
	unsavedThen        func()
	unsavedOK          bool
	downloads          map[string]bool
	pickerGeneration   uint64
	completeGeneration uint64
	linkToasts         []linkToast // UI thread, rendered by buildTerminal
	copyingImage       bool        // UI thread
	nextRightTab       uint64
	title              string                             // UI thread: the window's, as last set
	after              func(time.Duration, func()) func() // UI thread; injected by unit tests
	update             updateState                        // UI thread; the dev channel (ADR-0036)
	probe              func(context.Context, string) (int, bool)
	tmux               *proto.TmuxSnapshot         // UI thread: channel B's last, nil before any
	serverHome         string                      // UI thread: from channel B's hello
	tmuxAvailable      bool                        // UI thread: from channel B's hello
	creating           map[string]bool             // UI thread: sessions asked for, not yet in a snapshot
	resumed            map[string]resumedRecord    // UI thread: records of conversations resumed in sessions, by name (ADR-0082)
	panes              map[string]paneSeen         // UI thread: the agent process snapshots last showed in each session's pane (ADR-0082)
	plainShell         bool                        // UI thread: no tmux on the server; terminals run the login shell
	history            []proto.AgentSession        // UI thread: sessions.list's last
	historyBusy        bool                        // UI thread: a sessions.list in flight
	now                func() time.Time            // injected by unit tests
	statuses           map[string]agentStatus      // UI thread: session.status by session
	liveContexts       map[string]liveContext      // UI thread: last agent.context by session
	liveModels         map[string]liveModel        // UI thread: the last agent.model by session (ADR-0037)
	focusSeenAt        map[string]time.Time        // UI thread: when each session last showed, wall clock (ADR-0123)
	focusTimer         func()                      // UI thread: stops the wait for the next session to go unseen
	focusDue           time.Time                   // UI thread: when that wait ends, zero for none
	focusGen           uint64                      // UI thread: counts the waits stopped
	resumable          map[string]resumableSession // UI thread: gone sessions whose conversations rows resume, by name
	closing            map[string]int              // UI thread: closes on their way, by session; those are not to be resumable
	hookRoots          map[string][]string         // UI thread: sessions.list roots hooks told of, by agent
	usage              usageState                  // UI thread: the agents' usage for the status bar (ADR-0043)
	spend              spendState                  // UI thread: the analytics page (ADR-0111)
	statusTimer        func()                      // UI thread: cancels the wait of regroupAfterGrace
	historyTimer       func()                      // UI thread: cancels a sessions.list to come
	listHoldTimer      func()                      // UI thread: cancels the limit of Model.ListHeld
	retryTimer         func()                      // UI thread: cancels the reconnect countdown
	retryGeneration    uint64                      // rejects already queued countdown callbacks
	appliedReconnect   conn.Settings
	appliedPermissions []view.Permission
	secretsGeneration  uint64
	grantsVersion      uint64
	grantsSynced       bool
	notifications      map[string]notificationGroup
	autos              map[string]*sessionAuto // UI thread: automatic showing, by session (ADR-0014)
	autoSeen           string                  // UI thread: the session last looked at for being shown
	autoOn             bool                    // UI thread: the setting for automatic showing as last seen
	browseTreeSeen     bool                    // UI thread: the tree setting applied to browsers
	browseSeen         *browseTab              // UI thread: the file browser the window last showed

	appliedAlwaysAllowed []view.AlwaysAllowed
	onAlwaysAllowed      func(view.AlwaysAllowed) // saves a grant in the window's shared settings

	// inAppNotices are the merge groups of agents' notifications shown in
	// the window, by session.
	inAppNotices map[string]notificationGroup

	// passReply is the dial waiting for Host.Passphrase's answer, nil
	// when none waits; passDial is the context of the dial the prompt is
	// for, passDeclined that of the dial whose passphrase the user said no
	// to while it was unlocking. UI thread.
	passReply              chan []byte
	passDial, passDeclined context.Context
	// unknownHost is the unknown host key Host.Detail offers to trust.
	// UI thread.
	unknownHost *sshx.UnknownHostError
	// tabsReady is set once the first connection opened its tabs: from
	// then on they are remembered (syncTabMemory), as last told. UI
	// thread.
	tabsReady, tabsSaved bool
	savedTabs            []string
	// restoreOnly marks remembered tabs that must never create a missing session.
	restoreOnly map[string]bool
	savedChats  map[string]localstate.ChatRef
	// chats are the sessions' Chats by name, and chatIDs by subscription (ADR-0023);
	// chatSerial numbers the subscriptions.
	chats map[string]*chatState
	// liveModelNames are the names live models were told by, by agent and id:
	// a light read may not name the model (ADR-0079).
	liveModelNames map[string]string
	chatIDs        map[string]*chatState
	// chatWant is when the user opened each session that waits for its record to
	// show its Chat (ADR-0054).
	chatWant   map[string]time.Time
	chatSerial uint64
	// boardIDs are the chats by their subscriptions to their subagents (ADR-0067),
	// which boardSerial numbers.
	boardIDs    map[string]*chatState
	boardSerial uint64
	// swarmIDs are the chats by their subscriptions to their swarm's board (ADR-0110
	// §6), which swarmSerial numbers.
	swarmIDs    map[string]*chatState
	swarmSerial uint64
	statsIDs    map[string]*statsTab
	statsSerial uint64
	barStats    chatBarStats
	barTurns    *chatBarTurns
	savedShown  string
	savedPanes  *panes.Layout

	pastes                                []*pasteBatch
	pasteRunning                          *pasteBatch
	pasteText                             func(*terminal.Terminal, string)
	search                                terminalSearch
	searchLeft                            leftSearch
	searchQueue                           []searchCall
	searchBusy                            bool
	searchText                            func(*terminal.Terminal, string)
	searchNext, searchPrevious, searchEnd func(*terminal.Terminal)

	setTerminalFont func(*terminal.Terminal, terminal.Font) // injectable like NewTerminal

	// No I/O or Post while holding mu. Workers register resources before
	// posting them, so teardown also owns resources whose UI post never runs.
	mu           sync.Mutex
	stopping     bool
	address      string // user@host[:port] the last dial went to, for Details
	manager      *conn.Manager
	connections  []*connection
	closers      map[*terminal.Terminal]func()
	workers      sync.WaitGroup
	snapshot     *proto.SessionInfo // the shown session, before channel B's tmux snapshot
	routes       *sessionRoutes     // from channel B's tmux snapshot
	tmuxStale    bool               // the tmux snapshot is a replaced connection's: no routes
	teardownOnce sync.Once
	teardownDone chan struct{}
}

type terminalTab struct {
	connection    *connection
	id            string
	term          *terminal.Terminal
	font          terminalFontSettings
	close         func()
	title         string        // as its program set it, made safe to show
	opened        chan struct{} // closed after the bounded opening attempt, before its UI post
	stopExitGrace func()        // cancels the delayed Ended mark, on the UI thread
	// session is the name a job waiting in the restore queue attaches: the UI
	// thread keeps it as the session is renamed, for the worker to read.
	session atomic.Pointer[string]
	keyAt   atomic.Int64 // Unix nanoseconds: UI key handler writes, PTY writer reads
	// focus reports the focus to its program (ADR-0119); focusBuilt says that
	// its terminal was built this frame, focusSeen that the session showed in
	// the last frame with the window in front (ADR-0123). UI thread.
	focus      *focusReport
	focusBuilt bool
	focusSeen  bool
}

func New(o Options) *App {
	if o.Platform == nil {
		panic("app: nil Platform")
	}
	if o.NewTerminal == nil {
		o.NewTerminal = terminal.New
	}
	if o.desktopInput == nil {
		o.desktopInput = &atomic.Int64{}
	}
	ctx, cancel := context.WithCancel(context.Background())
	a := &App{o: o, ctx: ctx, cancel: cancel, terminals: map[string]*terminalTab{},
		rightTabs: map[string]rightTab{}, previewIDs: map[string]string{}, previewConns: map[string]*connection{}, shotTurn: make(chan struct{}, 1),
		rights:  map[string]*view.RightPane{},
		closers: map[*terminal.Terminal]func(){}, teardownDone: make(chan struct{}), creating: map[string]bool{},
		probe: httpStatus, now: time.Now}
	a.after = func(d time.Duration, fn func()) func() {
		t := time.AfterFunc(d, func() { o.Platform.Post(fn) })
		return func() { t.Stop() }
	}
	a.setTerminalFont = (*terminal.Terminal).SetFont
	a.pasteText = (*terminal.Terminal).Paste
	a.searchText = (*terminal.Terminal).Search
	a.searchNext = (*terminal.Terminal).SearchNext
	a.searchPrevious = (*terminal.Terminal).SearchPrevious
	a.searchEnd = (*terminal.Terminal).EndSearch
	a.m = defaultModel()
	a.syncPaneFont()
	a.setupMemory = o.SetupMemory
	a.setupMemoryReady = !o.SetupMemoryPending
	a.resetSetup(nil)
	a.m.Host = view.Host{Alias: o.Host, State: view.ConnConnecting}
	switch {
	case o.Updates != nil:
		a.m.Update.State = view.UpdateUnknown
	case o.UpdatesBlocked:
		a.m.Update.State = view.UpdateBlocked
	}
	a.m.Do, a.m.Terminal = a.do, a.buildTerminal
	a.m.ShowLinkToasts = a.showLinkToasts
	if o.Session != "" {
		a.addSession(o.Session)
	}
	a.loadProjects()
	return a
}

// defaultModel keeps window preferences identical before and after choosing a host.
func defaultModel() view.Model {
	tok := theme.Resolve(false, ui.Preferences{TextScale: 1}, theme.Settings{})
	return view.Model{
		Host: view.Host{State: view.ConnIdle}, Start: true,
		Panes: widget.Panes{Left: tok.Layout.Sidebar.Default, Right: tok.Layout.RightPane.Default},
		Right: view.RightPane{Chosen: -1}, Ended: map[string]bool{}, NoSlot: map[string]bool{},
		Docs: view.RightPane{Chosen: -1},
		Setup: view.Setup{TmuxConfig: RecommendedTmuxConfig,
			Path:  view.SetupPath{SetupItem: view.SetupItem{State: view.SetupUnavailable}},
			Agent: view.SetupAgent{SetupItem: view.SetupItem{State: view.SetupUnavailable}},
			Tmux:  view.SetupTmux{SetupItem: view.SetupItem{State: view.SetupUnavailable}}},
		Settings: defaultSettings(),
	}
}

func (a *App) Model() *view.Model { return &a.m }

// AfterFrame must follow view.Window(c, a.Model()) in the root view. The view
// itself can change Mounted/Shown without Do (including when no terminal is
// built), so this hook publishes the final state of every frame for hello.
func (a *App) AfterFrame() {
	a.watchSpawnRounds()
	if !a.shutdown {
		a.syncPaneFont()
		a.syncTerminalFonts()
		a.syncSettings()
		a.syncUsage()
		a.syncSpend()
	}
	a.framed()
	a.syncSetup()
	a.syncPasteCard()
	if a.rightSession != a.m.Shown {
		previous := a.m.Right
		a.rights[a.rightSession] = &previous
		a.m.Right = view.RightPane{Chosen: -1}
		if right := a.rights[a.m.Shown]; right != nil {
			a.m.Right = *right
		}
		a.rightSession = a.m.Shown
		// The pane can change after Window already drew it. Request one
		// further frame, without scheduling a perpetual polling redraw.
		a.o.Platform.Post(func() {})
	}
	if w := a.m.Watched(); a.watched != w {
		a.watched = w
		// Seen now, with the window in front: what came to it unseen is no
		// longer news (§9.2); seeShown below clears it. Going back from a
		// stack's cards to the session selected there changes only this.
		a.o.Platform.Post(func() {})
	}
	var s *proto.SessionInfo
	var routes *sessionRoutes
	if !a.shutdown {
		visible := a.paneSessions()
		tabs := map[string]string{}
		for _, name := range a.m.Mounted {
			if tab := a.terminals[name]; tab != nil {
				tabs[name] = tab.id
				if name == a.m.Shown {
					id := tab.id
					s = &proto.SessionInfo{Name: name, Tab: &id, Visible: slices.Contains(visible, name)}
				}
			}
		}
		if a.tmux != nil {
			routes = newRoutes(*a.tmux, tabs, visible...)
		}
	}
	a.mu.Lock()
	if a.tmuxStale {
		routes = nil
	}
	if !a.routes.samePermissionRoutes(routes) {
		a.permissions.InvalidateRoutes()
	}
	a.snapshot, a.routes = s, routes
	a.mu.Unlock()
	a.syncTitle()
	if !a.shutdown {
		a.syncChats()
		a.syncStats()
		a.syncDiffTurns()
	}
	a.syncTabMemory()
	a.syncAutoShow()
	a.syncBrowseShown()
	a.seeShown()
	a.syncIcon()
}

// editSession changes the row of the session named name, if it has one,
// and the app icon after it, if what the row asks of the user changed.
func (a *App) editSession(name string, edit func(s *widget.Session)) {
	for i := range a.m.Groups {
		for j := range a.m.Groups[i].Sessions {
			if s := &a.m.Groups[i].Sessions[j]; s.Name == name {
				before := widget.SessionAttention(*s)
				edit(s)
				if widget.SessionAttention(*s) != before {
					a.iconSoon()
				}
				return
			}
		}
	}
}

// syncTitle shows the shown terminal's title in the window's, or the
// host's when it has none: the window's title follows the session shown.
func (a *App) syncTitle() {
	if a.shutdown {
		return
	}
	title := a.o.Host
	if tab := a.terminals[a.m.Shown]; tab != nil && tab.title != "" {
		title = tab.title
	}
	if title != a.title {
		a.title = title
		a.o.Platform.SetTitle(title)
	}
}

// session resolves a channel A call's origin to its session (protocol
// §5.6 rule 1). Before channel B's first tmux snapshot, a call from tmux
// is taken as the shown session's.
func (a *App) session(o proto.Origin) *proto.SessionInfo {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.tmuxStale {
		return nil
	}
	if a.routes != nil {
		return a.routes.resolve(o)
	}
	if o.Tmux == nil || a.snapshot == nil {
		return nil
	}
	s := *a.snapshot
	if s.Tab != nil {
		id := *s.Tab
		s.Tab = &id
	}
	return &s
}

// permissionSession never uses display fallbacks or tabs absent from the
// verified tmux snapshot. Unknown origins cannot borrow the shown session.
func (a *App) permissionSession(o proto.Origin) *proto.SessionInfo {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.tmuxStale || a.routes == nil {
		return nil
	}
	return a.routes.resolvePermission(o)
}

func (a *App) permissionSessionIdentity(name string) (sessionIdentity, string, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.tmuxStale || a.routes == nil {
		return sessionIdentity{}, "", false
	}
	id, ok := a.routes.ids[name]
	return id, a.routes.socket, ok
}

func (a *App) permissionSessionByIdentity(id chana.SessionIdentity) *proto.SessionInfo {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.tmuxStale || a.routes == nil || a.routes.socket != id.Socket {
		return nil
	}
	key := sessionIdentity{ID: id.ID, Created: id.Created}
	name := a.routes.namesByIdentity[key]
	if name == "" || a.routes.ids[name] != key {
		return nil
	}
	info := a.routes.infos[name]
	return &info
}

// invalidatePermissionRoutes is called on the UI thread before replacing or
// retiring routing data. The revision also rejects callbacks already in flight.
func (a *App) invalidatePermissionRoutes() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.tmuxStale = true
	a.routes = nil
	a.permissions.InvalidateRoutes()
}

// syncPaneFont shares the terminal settings with geometry before an attach.
func (a *App) syncPaneFont() {
	f := terminalSettings(&a.m).font()
	a.m.TermFont = view.TerminalFont{Family: f.Family, Size: f.Size, Weight: f.Weight, LineHeight: f.LineHeight}
}

func (a *App) buildTerminal(c *ui.Context, slot ui.Element, session string) ui.Element {
	if session == a.m.Shown {
		a.showLinkToasts(c)
	}
	tab := a.terminals[session]
	if tab == nil || tab.term == nil {
		return slot
	}
	var el ui.Element
	slot.Children(func() {
		el = terminal.View(c.Key("term-"+session), tab.term).Fill()
		linkTip(c, slot, tab.term)
	})
	// It shows, whether it has the keyboard or not (ADR-0123).
	tab.focusBuilt = true
	if session == a.m.Shown {
		a.m.TermSize.Cols, a.m.TermSize.Rows = tab.term.Size()
	}
	return el
}

// Shutdown detaches the UI's terminal views without closing their SSH Conns.
// terminal.Close calls Conn.Close synchronously (mygo terminal.go Close and
// closeSrc), so freeing terminals belongs to Teardown, after channel A cleanup.
// Close also guards the emulator against the reader and view with mu/rmu and
// uses the atomic redraw callback: it is safe off the UI thread.
func (a *App) Shutdown() {
	if a.shutdown {
		return
	}
	a.m.Search.Open = false
	// Best effort, with the connection about to close: otherwise the pane
	// comes back in copy-mode the next time.
	a.stopSearch(true)
	a.dropPastes(nil, nil, false)
	a.shutdown = true
	a.stopFocusTimer()
	a.chatBarNotReady()
	a.clearSpawnExpiry()
	a.stopWorktreePoll()
	a.syncIcon()
	a.dropPassphrase()
	if c := a.current; c != nil {
		a.tunnelsUnavailable(c)
	}
	a.m.Tunnels, a.m.TunnelForm = nil, view.TunnelForm{}
	a.retryGeneration++
	if a.retryTimer != nil {
		a.retryTimer()
		a.retryTimer = nil
	}
	a.m.Terminal = nil
	a.cancelOpenAsk()
	a.clearRightTabs()
	a.AfterFrame()
}

func (a *App) logf(format string, args ...any) {
	if a.o.Logf != nil {
		a.o.Logf(format, args...)
	}
}

// worker prevents startup work from being added after teardown begins.
// refuseWork makes worker and onConnected refuse what comes from now on,
// as Teardown does, before it runs. Any thread.
func (a *App) refuseWork() {
	a.mu.Lock()
	a.stopping = true
	a.mu.Unlock()
}

// refusing reports that refuseWork or Teardown ran. Any thread.
func (a *App) refusing() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.stopping
}

// errStopping is the dial's error once the App refuses work.
var errStopping = errors.New("app: stopping")

func (a *App) worker(fn func()) {
	a.mu.Lock()
	if a.stopping {
		a.mu.Unlock()
		return
	}
	a.workers.Add(1)
	a.mu.Unlock()
	go func() { defer a.workers.Done(); fn() }()
}

// Teardown performs ordered network cleanup off the UI thread. A stalled
// setup/close cannot extend the caller's timeout; closing the manager then
// interrupts SSH I/O, and late setup results clean themselves up.
func (a *App) Teardown(timeout time.Duration) {
	a.teardownOnce.Do(func() {
		a.mu.Lock()
		a.stopping = true
		manager := a.manager
		connections := append([]*connection(nil), a.connections...)
		a.mu.Unlock()
		a.cancel()
		go func() {
			defer close(a.teardownDone)
			for _, c := range connections {
				c.close()
			}
			a.workers.Wait()
			a.mu.Lock()
			closers := make([]func(), 0, len(a.closers))
			for _, close := range a.closers {
				closers = append(closers, close)
			}
			a.mu.Unlock()
			for _, close := range closers {
				close()
			}
			if manager != nil {
				manager.Close()
				<-manager.Done()
			}
		}()
	})
	timer := time.NewTimer(max(0, timeout))
	defer timer.Stop()
	select {
	case <-a.teardownDone:
	case <-timer.C:
		a.logf("teardown timed out")
		a.mu.Lock()
		manager := a.manager
		connections := append([]*connection(nil), a.connections...)
		a.mu.Unlock()
		if manager != nil {
			manager.Close()
		}
		for _, c := range connections {
			go c.tunnels.Close()
		}
	}
}

func (a *App) onEvent(e chana.Event) {
	a.connectionEvent(nil, e)
}

func (a *App) connectionEvent(c *connection, e chana.Event) {
	// Summary is chana's deliberately redacted log representation. Never
	// format arbitrary errors, origins or preview URLs into the log. A
	// request with nothing to tell, as ping, has none.
	if e.Summary != "" {
		a.logf("channel A: %s", e.Summary)
	}
	a.o.Platform.Post(func() {
		if e.Method == proto.MethodFileOpen || e.Method == proto.MethodDiffOpen {
			a.fileEvent(c, e)
			return
		}
		if a.shutdown {
			return
		}
		// What a screenshot or a tunnel's call did, it did on the server or
		// the connection: recorded, though the connection ended since.
		if e.Method == proto.MethodAgentSpawn {
			a.spawnEvent(c, e)
			return
		}
		if e.Method == proto.MethodPreviewScreenshot {
			a.shotEvent(e)
			return
		}
		if e.Method == proto.MethodTunnelOpen || e.Method == proto.MethodTunnelClose {
			a.tunnelEvent(e)
			return
		}
		if c != nil && !a.live(c) {
			return
		}
		if e.Method != proto.MethodPreviewOpen {
			return
		}
		// One for no session the window can tell shows under all sessions
		// only, as its tab waits unassigned.
		act := view.Activity{Time: e.Time, Kind: view.ActPreview}
		if e.Session != nil {
			act.Session = e.Session.Name
		}
		if e.Preview != nil {
			act.Title, act.Detail = e.Preview.Title, activityURL(e.Preview.URL)
			if act.Title == "" {
				act.Title = previewTitle(e.Preview.URL)
			}
			// The ID keeps naming its tab for preview.screenshot until
			// the tab closes.
			if e.Err == nil {
				act.TabID = a.previewIDs[e.Preview.ID]
			}
		}
		if e.Err != nil {
			act.Error = errorReason(e.Err)
		} else if e.Preview == nil {
			act.Error = "error"
		}
		a.m.Activity = append(a.m.Activity, act)
		if len(a.m.Activity) > 200 {
			a.m.Activity = append([]view.Activity(nil), a.m.Activity[len(a.m.Activity)-200:]...)
		}
	})
}

func (a *App) do(action view.Action) {
	if a.shutdown {
		return
	}
	switch action.Kind {
	case view.DoRevokeGrant:
		a.permissions.Revoke(chana.Grant{Session: action.Session, Method: action.Method, Key: action.Name})
		a.syncGrants()
	case view.DoSecretsLoad:
		a.loadSecrets()
	case view.DoSecretDelete:
		a.deleteSecret(action.Session, action.Name)
	case view.DoTestNotification:
		testNotification(a.o.Platform, func() { a.notificationClick("", tmuxIdentity{}, false) })
	case view.DoBrowseProject:
		a.browseProject(action.Dir)
	case view.DoBrowseGo, view.DoBrowseOpen, view.DoBrowseTermDir, view.DoBrowseRefresh, view.DoBrowseExpand, view.DoBrowseCollapse, view.DoBrowseCollapseAll:
		a.browseAction(action)
	case view.DoBrowseNewFile, view.DoBrowseNewDir, view.DoBrowseRename, view.DoBrowseEditCommit, view.DoBrowseEditCancel,
		view.DoBrowseRemoveAsk, view.DoBrowseRemove, view.DoBrowseChmod, view.DoBrowseOpCancel, view.DoBrowseOpDismiss,
		view.DoBrowseMove, view.DoBrowseCopy, view.DoBrowseDuplicate, view.DoBrowseUpload, view.DoBrowseDropFiles, view.DoBrowsePaste:
		a.browseWriteAction(action)
	case view.DoGitStage, view.DoGitUnstage, view.DoGitDiscard, view.DoGitHunk, view.DoGitCommit, view.DoGitAmend, view.DoGitCancel, view.DoGitTerminal, view.DoGitDismiss,
		view.DoGitSwitch, view.DoGitBranchCreate, view.DoGitBranchDelete, view.DoGitFetch, view.DoGitPull, view.DoGitPush:
		a.gitAction(action)
	case view.DoNewWorktree, view.DoRemoveWorktree:
		a.worktreeAction(action)
	case view.DoBrowseChanges, view.DoDownload, view.DoOpenChanges, view.DoChangeOpen, view.DoDiffChoose, view.DoDiffRetry, view.DoDiffBase, view.DoDiffWorktree, view.DoDiffAll, view.DoDiffFork, view.DoDiffTurn, view.DoDiffRefs,
		view.DoDiffMode, view.DoHistoryScope, view.DoHistoryMore, view.DoHistoryRetry, view.DoHistoryOpen, view.DoCompareClose,
		view.DoHistoryCopy:
		a.changesAction(action)
	case view.DoRevealDownload:
		a.revealDownload(action.Path)
	case view.DoPickerGo:
		a.pickerGo(action.Path)
	case view.DoPickerMkdir:
		a.pickerMkdir(action.Path)
	case view.DoFileReveal, view.DoFileReload, view.DoFileDiff, view.DoFilePart, view.DoFileDownload, view.DoImageCopy:
		a.fileAction(action)
	case view.DoFileEdit, view.DoFileEditEnd, view.DoFileSave, view.DoFileSaveOver, view.DoFileSaveEnd, view.DoFileSaveClose:
		a.fileEditAction(action)
	case view.DoUnsavedDiscard:
		a.unsavedDiscard()
	case view.DoTunnelCreate, view.DoTunnelClose:
		a.tunnelAction(action)
	case view.DoTunnelPreview:
		a.previewTunnel(action.ID)
	case view.DoPortPreview:
		a.previewPort(action.Port)
	case view.DoSetupPlugin, view.DoSetupPluginRemove, view.DoSetupOTel, view.DoSetupOTelRemove, view.DoSetupPath, view.DoSetupAgent, view.DoSetupTmux, view.DoSetupPathRemove, view.DoSetupAgentRemove, view.DoSetupTmuxRemove, view.DoSetupStatusline, view.DoSetupStatuslineRemove, view.DoSetupDismiss, view.DoSetupRecheck, view.DoSetupRestore:
		a.setupAction(action)
	case view.DoAllow, view.DoAllowAlways, view.DoAllowAlwaysAll, view.DoDeny, view.DoCancel, view.DoSaveSecret:
		a.permissionAction(action)
	case view.DoSearchText, view.DoSearchNext, view.DoSearchPrevious, view.DoSearchEnd:
		a.searchAction(action)
	case view.DoUploadFiles:
		if action.Files != nil {
			a.pasteFiles(a.terminals[action.Session], *action.Files)
		}
	case view.DoUploadClipboardImage:
		a.pasteClipboardImage()
	case view.DoUploadCancel:
		if b := a.pasteRunning; b != nil {
			b.canceled = true
			b.cancel()
		}
	case view.DoPickFiles:
		a.pickFiles(action.Request)
	case view.DoBrowserTakeOver, view.DoBrowserHandBack:
		a.browserAction(action)
	case view.DoCopy:
		a.copyRequest(action.Request)
	case view.DoRetryConnection:
		if a.manager != nil {
			a.manager.RetryNow()
		}
	case view.DoPassphrase:
		a.answerPassphrase()
	case view.DoPassphraseCancel:
		a.cancelPassphrase()
	case view.DoTrustHostKey:
		a.trustHostKey()
	case view.DoRedeployHelper:
		if c := a.current; c != nil {
			a.deployHelper(c)
		}
	case view.DoCheckUpdate:
		a.checkUpdate()
	case view.DoInstallUpdate:
		a.installUpdate()
	case view.DoOpenSession:
		// A tab that comes now, or comes again, opens as the setting says; one the user
		// has open keeps the view they left it in.
		fresh := a.terminals[action.Session] == nil || a.m.Ended[action.Session] || a.m.NoSlot[action.Session]
		a.openSession(action.Session)
		if fresh && validSession(action.Session) {
			a.chatOpenDefault(action.Session)
		}
		// The user asked to see it, as a notification clicked does too (ADR-0017).
		a.m.ForUser(action.Session)
	case view.DoAddProject, view.DoRemoveProject, view.DoPlaceProject, view.DoRenameProject, view.DoCollapseProject, view.DoSessionsOnly:
		a.editProject(action)
	case view.DoNewSession:
		a.newSession(action)
	case view.DoNewCoordinatorSession:
		a.makeCoordinatorSession(action, "")
	case view.DoSetCoordinatorSystem, view.DoResetCoordinatorSystem:
		editCoordinatorSystem(&a.m, a.current, action)
	case view.DoCloseSession:
		a.closeSession(action.Session)
	case view.DoRenameSession:
		a.renameSession(action.Session, action.Name)
	case view.DoHistory:
		a.listHistory(a.current, true)
	case view.DoResume:
		a.resume(action)
	case view.DoForgetSession:
		a.forgetResumable(action.Session)
	case view.DoDetach:
		if tab := a.terminals[action.Session]; tab != nil {
			a.dropPastes(tab, nil, false)
			if a.search.tab == tab {
				// While the tab can still name its session: the session goes
				// on, and its pane must not stay in copy-mode.
				a.m.Search.Open = false
				a.stopSearch(true)
			}
			delete(a.terminals, action.Session)
			if tab.close != nil {
				go tab.close()
			}
		}
		a.chatClosed(action.Session)
		a.m.CloseTab(action.Session)
		delete(a.m.Ended, action.Session)
		delete(a.m.NoSlot, action.Session)
		// Gone from tmux, the session kept its row for this tab alone, and no
		// snapshot may come to take it away.
		if a.tmux != nil && !slices.ContainsFunc(a.tmux.Sessions, func(s proto.TmuxSession) bool { return s.Name == action.Session }) {
			a.regroup()
		}
	case view.DoChatShow:
		a.chatShow(action.Session, action.On)
	case view.DoChatHistory:
		a.chatHistory(action.Session, action.Tab)
	case view.DoChatAgentShow:
		a.chatSubShow(action.Session, action.ID, action.Name)
	case view.DoAgentsShow:
		a.openAgentsTab(action.Session)
	case view.DoSwarmBoardShow:
		a.swarmShow(action.Session, action.On)
	case view.DoSwarmHistory:
		a.swarmHistory(action.Session)
	case view.DoStatsShow:
		a.openStatsTab(action.Session, action.Name)
	case view.DoChatImage:
		a.chatImage(action.Session, action.Tab, action.Image)
	case view.DoChatImageFull:
		a.chatImageFull(action.Session, action.Tab, action.Image)
	case view.DoChatImageCopy:
		a.chatImageCopy(action.Session, action.Tab, action.Image)
	case view.DoChatTableCopy:
		if table := action.Table; table != nil {
			a.chatTableCopy(table.Cells, table.Markdown)
		}
	case view.DoChatTableImage:
		if table := action.Table; table != nil {
			a.chatTableImage(table.Picture)
		}
	case view.DoChatTableCSV:
		if table := action.Table; table != nil {
			a.chatTableCSV(table.Cells)
		}
	case view.DoChatAttach, view.DoChatAttachFiles, view.DoChatAttachPaste:
		a.chatAttach(action)
	case view.DoChatAttachRemove:
		a.chatAttachRemove(action.Session, action.Item)
	case view.DoChatAttachCopy:
		a.chatAttachCopy(action.Session, action.Item)
	case view.DoChatAttachServer:
		a.chatAttachServer(action.Session, action.Path)
	case view.DoChatCommands:
		a.chatCommands(action.Session)
	case view.DoChatFiles:
		a.chatFiles(action.Session, action.Name)
	case view.DoShellRun:
		a.chatShellRun(action.Session, action.Item, action.Name)
	case view.DoShellCancel:
		a.chatShellCancel(action.Session, action.Item)
	case view.DoShellForward:
		a.chatShellForward(action.Session, action.Item)
	case view.DoShellComplete:
		a.chatShellComplete(action.Session, action.Name)
	case view.DoChatSend:
		a.chatSend(action.Session, action.Name, action.On)
	case view.DoChatPromptAct:
		a.chatPromptAct(action.Session, action.Prompt)
	case view.DoChatInterrupt:
		a.chatInterrupt(action.Session)
	case view.DoChatSendNow:
		a.chatQueueAction(action.Session, false)
	case view.DoChatWithdraw:
		a.chatQueueAction(action.Session, true)
	case view.DoChatCommand:
		if action.Commands != nil {
			a.chatCommand(action.Session, *action.Commands)
		}
	case view.DoChatModels:
		a.chatModels(action.Session)
	case view.DoChatModelChoose:
		a.chatModelChoose(action.Session, action.ID, action.Name, action.Speed, action.Roles)
	case view.DoChatModelMenu:
		a.chooseLiveModel(action.Session, "", "", nil, true)
	case view.DoAgentModels:
		a.agentModels(action.Agent, action.On)
	case view.DoUsageProbe:
		a.probeUsage(action.Agent, true)
	case view.DoSpendRetry:
		a.spendRetry()
	case view.DoChatCopy, view.DoCopyText:
		a.chatCopy(action.Name)
	case view.DoChatLink:
		a.chatLink(action.Session, action.Path)
	case view.DoCloseTab:
		a.noteDiffClosed(action.Tab)
		a.destroyRightTab(action.Tab)
	case view.DoOpenWhere:
		a.answerOpenAsk(action.Item, action.Name)
	case view.DoTabToCenter, view.DoTabToRight:
		a.moveDocument(action)
	case view.DoPinTab, view.DoUnpinTab, view.DoCloseOtherTabs:
		a.tabMenu(action)
	case view.DoInsertPath:
		a.insertPath(action.Path)
	case view.DoInsertCommit:
		a.insertCommit(action.Name)
	case view.DoOpenPath:
		a.openTypedPath(action.Path, action.Tab)
	case view.DoOpenComplete:
		a.completePath(action.Path)
	case view.DoOpenPreview:
		a.openTypedPreview(action.Path)
	case view.DoOpenUnowned:
		a.openUnowned(action.Tab)
	case view.DoClearUnowned:
		a.clearUnowned(action.Tab)
	case view.DoPreviewReload, view.DoPreviewBack, view.DoPreviewForward, view.DoPreviewOpenBrowser:
		a.pageAction(action)
	default:
		a.logf("action %d is not implemented", action.Kind)
	}
	a.AfterFrame()
}

func (a *App) nextTab(prefix string, n *int) string {
	*n++
	return fmt.Sprintf("%s_%d", prefix, *n)
}
