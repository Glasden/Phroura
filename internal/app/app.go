// Package app connects the terminal's UI model to SSH, tmux and channel A.
// Model, Start, AfterFrame and Shutdown belong to the UI thread. Background
// callbacks publish model changes exclusively through Platform.Post.
package app

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"
	"golang.org/x/crypto/ssh"

	"glaterm/internal/chana"
	"glaterm/internal/conn"
	"glaterm/internal/deploy"
	"glaterm/internal/proto"
	"glaterm/internal/ui/theme"
	"glaterm/internal/ui/view"
	"glaterm/internal/ui/widget"
)

type Platform interface {
	Post(fn func())
	NewPage() (Page, error)
	// SetTitle shows the title the shown session's terminal gave itself
	// in the window's title; the platform adds the brand.
	SetTitle(title string)
	OpenExternal(url string)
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
	View(c *ui.Context, slot ui.Element)
	Destroy()
}

type Options struct {
	// Deploy overrides helper setup. Nil uses embedded builds and BinDir.
	Deploy      func(context.Context, *ssh.Client, func(deploy.Progress)) (deploy.Result, error)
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
}

type App struct {
	o                            Options
	m                            view.Model
	ctx                          context.Context
	cancel                       context.CancelFunc
	started, shutdown, connected bool // UI thread
	current                      *connection
	terminals                    map[string]*terminalTab
	pages                        map[string]*previewTab
	previewIDs                   map[string]string
	rights                       map[string]*view.RightPane
	rightSession                 string
	nextTerminal, nextPreview    int
	title                        string                             // UI thread: the window's, as last set
	after                        func(time.Duration, func()) func() // UI thread; injected by unit tests
	probe                        func(context.Context, string) (int, bool)

	// No I/O or Post while holding mu. Workers register resources before
	// posting them, so teardown also owns resources whose UI post never runs.
	mu           sync.Mutex
	stopping     bool
	manager      *conn.Manager
	connections  []*connection
	closers      map[*terminal.Terminal]func()
	workers      sync.WaitGroup
	snapshot     *proto.SessionInfo
	teardownOnce sync.Once
	teardownDone chan struct{}
}

type terminalTab struct {
	id    string
	term  *terminal.Terminal
	close func()
	title string // as its program set it, made safe to show
}

func New(o Options) *App {
	if o.Platform == nil {
		panic("app: nil Platform")
	}
	if o.NewTerminal == nil {
		o.NewTerminal = terminal.New
	}
	ctx, cancel := context.WithCancel(context.Background())
	a := &App{o: o, ctx: ctx, cancel: cancel, terminals: map[string]*terminalTab{},
		pages: map[string]*previewTab{}, previewIDs: map[string]string{}, rights: map[string]*view.RightPane{},
		closers: map[*terminal.Terminal]func(){}, teardownDone: make(chan struct{}),
		title: o.Host, probe: httpStatus}
	a.after = func(d time.Duration, fn func()) func() {
		t := time.AfterFunc(d, func() { o.Platform.Post(fn) })
		return func() { t.Stop() }
	}
	tok := theme.Resolve(false, ui.Preferences{TextScale: 1}, theme.Settings{})
	a.m = view.Model{
		Host:  view.Host{Alias: o.Host, State: view.ConnConnecting},
		Panes: widget.Panes{Left: tok.Layout.Sidebar.Default, Right: tok.Layout.RightPane.Default},
		Right: view.RightPane{Chosen: -1}, Ended: map[string]bool{}, Do: a.do,
		Terminal: a.buildTerminal,
		// Not stored yet (docs/PROGRESS.md, settings): the defaults each run.
		Settings: view.Settings{Agents: view.DefaultAgents()},
	}
	if o.Session != "" {
		a.addSession(o.Session)
	}
	return a
}

func (a *App) Model() *view.Model { return &a.m }

// AfterFrame must follow view.Window(c, a.Model()) in the root view. The view
// itself can change Mounted/Shown without Do (including when no terminal is
// built), so this hook publishes the final state of every frame for hello.
func (a *App) AfterFrame() {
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
	var s *proto.SessionInfo
	if !a.shutdown {
		for _, name := range a.m.Mounted {
			if name == a.m.Shown {
				if tab := a.terminals[name]; tab != nil {
					id := tab.id
					s = &proto.SessionInfo{Name: name, Tab: &id, Visible: true}
				}
				break
			}
		}
	}
	a.mu.Lock()
	a.snapshot = s
	a.mu.Unlock()
	a.syncTitle()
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

func (a *App) session(o proto.Origin) *proto.SessionInfo {
	if o.Tmux == nil {
		return nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.snapshot == nil {
		return nil
	}
	s := *a.snapshot
	if s.Tab != nil {
		id := *s.Tab
		s.Tab = &id
	}
	return &s
}

func (a *App) buildTerminal(c *ui.Context, slot ui.Element) ui.Element {
	tab := a.terminals[a.m.Shown]
	if tab == nil || tab.term == nil {
		return slot
	}
	var el ui.Element
	slot.Children(func() { el = terminal.View(c.Key("term-"+a.m.Shown), tab.term).Fill() })
	a.m.TermSize.Cols, a.m.TermSize.Rows = tab.term.Size()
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
	a.shutdown = true
	a.m.Terminal = nil
	for id := range a.pages {
		a.destroyPage(id)
	}
	a.AfterFrame()
}

func (a *App) logf(format string, args ...any) {
	if a.o.Logf != nil {
		a.o.Logf(format, args...)
	}
}

// worker prevents startup work from being added after teardown begins.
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
				c.closeChannel()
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
			for _, c := range connections {
				c.tunnels.Close()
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
	// Summary is chana's deliberately redacted log representation. Never
	// format arbitrary errors, origins or preview URLs into the log. A
	// request with nothing to tell, as ping, has none.
	if e.Summary != "" {
		a.logf("channel A: %s", e.Summary)
	}
	a.o.Platform.Post(func() {
		if a.shutdown || e.Method != proto.MethodPreviewOpen {
			return
		}
		act := view.Activity{Time: e.Time, Session: a.m.Shown, Kind: view.ActPreview}
		if e.Session != nil {
			act.Session = e.Session.Name
		}
		if e.Preview != nil {
			act.Title, act.Detail = e.Preview.Title, activityURL(e.Preview.URL)
			if act.Title == "" {
				act.Title = previewTitle(e.Preview.URL)
			}
			if e.Err == nil {
				act.TabID = a.previewIDs[e.Preview.ID]
			}
			delete(a.previewIDs, e.Preview.ID)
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
	case view.DoRedeployHelper:
		if c := a.current; c != nil {
			a.deployHelper(c)
		}
	case view.DoOpenSession:
		a.openSession(action.Session)
	case view.DoDetach:
		if tab := a.terminals[action.Session]; tab != nil {
			delete(a.terminals, action.Session)
			if tab.close != nil {
				go tab.close()
			}
		}
		delete(a.m.Ended, action.Session)
	case view.DoCloseTab:
		a.destroyPage(action.Tab)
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
