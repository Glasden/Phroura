package app

import (
	"context"
	"errors"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	"golang.org/x/crypto/ssh"

	"phroura/internal/chana"
	"phroura/internal/chanb"
	"phroura/internal/conn"
	"phroura/internal/fsx"
	"phroura/internal/proto"
	"phroura/internal/pty"
	"phroura/internal/sshx"
	"phroura/internal/textsafe"
	"phroura/internal/tunnel"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/view"
	"phroura/internal/ui/widget"
)

type connection struct {
	// Only a snapshot from this connection may enable its permission routes.
	// A queued update from the retired connection cannot enable the new one.
	routesReady atomic.Bool
	deploying   bool // UI thread
	// noTmuxSearch: this server's tmux said it cannot search (ADR-0013). UI
	// thread.
	noTmuxSearch bool
	client       *ssh.Client
	files        *fsx.Client
	watches      map[string]*dirWatch     // UI thread
	watchEarly   map[string]chanb.FSEvent // UI thread
	watchEpoch   uint64                   // UI thread; Ready can overtake a Watch failure post
	tunnelState  tunnelState
	tunnels      *tunnel.Manager
	ctx          context.Context
	cancel       context.CancelFunc
	mu           sync.Mutex
	channel      *chana.Channel
	serve        *chanb.Client // channel B, started once the helper is ready
	retiring     bool          // UI thread; cleanup is owned by App.workers after removal
	closeOnce    sync.Once
	// Port history survives serve restarts, but belongs to this SSH connection.
	portsSnapshot proto.PortsSnapshot
	portsReady    bool
	ports         map[int]view.Port // UI thread; includes ports no longer listening
	// restore reopens the tabs of the connection this one replaced, or
	// those remembered from the last run, once its helper is checked
	// (ADR-0005's order); nil when nothing waits. helperChecked is set
	// once it is. UI thread.
	restore       func()
	helperChecked bool

	helperRedeployed bool   // UI thread; one automatic redeployment per SSH connection
	serveClosing     bool   // UI thread
	serveGeneration  uint64 // UI thread; invalidates callbacks from a replaced serve
}

// restoreFallback is how long tabs wait for the helper's check before they
// are restored anyway, lest a stalled deployment keep them dead.
const restoreFallback = 10 * time.Second

// close runs off the UI thread; channel A borrows the tunnels.
func (c *connection) close() {
	c.closeOnce.Do(func() {
		if c.files != nil {
			_ = c.files.Close()
		}
		c.closeChannel()
		c.closeServe()
		if c.tunnels != nil {
			c.tunnels.Close()
		}
	})
}

func (a *App) retire(c *connection) {
	a.dropPastes(nil, c, true)
	if a.search.tab != nil && a.search.tab.connection == c {
		a.leaveSearch()
	}
	c.cancel()
	a.tunnelsUnavailable(c)
	a.filesDisconnected(c)
	c.watches, c.watchEarly = nil, nil
	a.closePermissionCards(c)
	if !c.retiring {
		c.retiring = true
		a.worker(c.close)
	}
}

func (a *App) retireConnection(c *connection) {
	a.retire(c)
	// Cleanup belongs to workers before the connection leaves this list.
	a.mu.Lock()
	a.connections = slices.DeleteFunc(a.connections, func(v *connection) bool { return v == c })
	a.mu.Unlock()
}

func (c *connection) closeChannel() {
	c.mu.Lock()
	ch := c.channel
	c.mu.Unlock()
	if ch != nil {
		_ = ch.Close()
	}
}

func (a *App) Start() {
	if a.started || a.shutdown || a.ctx.Err() != nil {
		return
	}
	a.started = true
	a.syncTitle()
	if a.o.Host == "" || !validSession(a.o.Session) {
		a.m.Host.State, a.m.Host.Problem = view.ConnDisconnected, view.ProblemFailed
		a.logf("invalid host or tmux session name")
		return
	}
	a.syncSettings()
	a.mu.Lock()
	settings := reconnectSettings(a.m.Settings)
	a.appliedReconnect = settings
	a.manager = conn.New(conn.Options{
		Settings: &settings,
		Dial: func(ctx context.Context, _ bool) (*ssh.Client, error) {
			// sshx bounds each hop using ConnectTimeout. A whole-dial
			// deadline would cut ProxyJump short and be terminal to Retryable.
			if a.o.Dial != nil {
				return a.o.Dial(ctx)
			}
			configPath := a.o.ConfigPath
			if configPath == "" {
				var err error
				configPath, err = sshx.DefaultConfigPath()
				if err != nil {
					return nil, err
				}
			}
			cfg, err := sshx.LoadConfig(configPath)
			if err != nil {
				return nil, err
			}
			target, err := cfg.Target(a.o.Host)
			if err != nil {
				return nil, err
			}
			address := target.HostName
			if target.Port != sshx.DefaultPort {
				address = net.JoinHostPort(address, strconv.Itoa(target.Port))
			}
			a.mu.Lock()
			a.address = target.User + "@" + address
			a.mu.Unlock()
			// Unlocked keys stay in the window's cache: reconnecting and
			// other hosts do not ask again (ADR-0005, DESIGN §9.10).
			ask := func(req sshx.PassphraseRequest) ([]byte, error) { return a.askPassphrase(ctx, req) }
			return sshx.Dial(ctx, cfg, target, sshx.DialOptions{Passphrase: ask, Keys: a.o.Keys})
		},
		OnState:     func(s conn.State) { a.o.Platform.Post(func() { a.onState(s) }) },
		OnConnected: a.onConnected,
	})
	a.mu.Unlock()
}

func (a *App) onState(s conn.State) {
	if a.shutdown {
		return
	}
	a.retryGeneration++
	if a.retryTimer != nil {
		a.retryTimer()
		a.retryTimer = nil
	}
	problem := connProblem(s.Err, a.connected)
	if s.Reason == conn.GaveUp || s.Reason == conn.AutoDisabled {
		problem = view.ProblemNone
	}
	if s.Reason == conn.Failure {
		switch p := connProblem(s.Err, false); p {
		case view.ProblemAuth, view.ProblemHostKey, view.ProblemHostKeyChanged, view.ProblemNoIdentity,
			view.ProblemPassphrase, view.ProblemPassphraseWrong:
			problem = p
		}
	}
	// A dial that ended asks for no passphrase any more; one waiting for
	// its next try has ended too.
	if dialing := (s.Kind == conn.Connecting || s.Kind == conn.Reconnecting) && s.NextRetry.IsZero(); !dialing {
		a.dropPassphrase()
	}
	a.m.Host.Detail = nil
	if s.Kind == conn.Disconnected && problem != view.ProblemNone && s.Err != nil {
		a.m.Host.Detail = a.failureDetail(s.Err)
	}
	if s.Kind == conn.Disconnected {
		// The error's type tells which (an unknown host key or a changed
		// one); its text is not logged.
		a.logf("connection state %s, problem %d (%T)", s.Kind, problem, s.Err)
	} else {
		a.logf("connection state %s", s.Kind)
	}
	switch s.Kind {
	case conn.Connecting:
		a.m.Host.State = view.ConnConnecting
	case conn.Reconnecting:
		a.disconnect()
		a.m.Host.State, a.m.Host.Problem = view.ConnReconnecting, view.ProblemNone
		// The attempt the status bar tells of: the one dialing, or the
		// next one while a retry waits.
		a.m.Host.Attempt = s.Attempts
		if !s.NextRetry.IsZero() {
			a.m.Host.Attempt++
		}
		a.retryCountdown(s.NextRetry, a.retryGeneration)
	case conn.Connected:
		first := !a.connected
		a.connected = true
		a.m.Start = false
		if first {
			a.holdList()
		}
		a.m.Host.State, a.m.Host.Problem = view.ConnConnected, view.ProblemNone
		a.m.Host.Attempt, a.m.Host.RetryIn = 0, 0
		for i := range a.m.Groups {
			for j := range a.m.Groups[i].Sessions {
				a.m.Groups[i].Sessions[j].Offline = false
			}
		}
		if first && a.o.Connected != nil {
			a.o.Connected()
		}
	case conn.Disconnected:
		a.disconnect()
		a.m.Host.State, a.m.Host.Problem = view.ConnDisconnected, problem
		a.m.Host.Attempt, a.m.Host.RetryIn = 0, 0
	}
}

// disconnect is idempotent: terminal content stays until replacement PTYs open.
func (a *App) disconnect() {
	a.leaveSearch()
	a.releaseList()
	a.invalidatePermissionRoutes()
	a.m.Ports, a.m.PortPrompt = nil, 0
	a.m.Tunnels, a.m.TunnelForm = nil, view.TunnelForm{}
	a.m.Settings.Secrets = view.Secrets{State: view.SecretsIdle}
	a.m.Host.Latency = 0
	a.m.ChannelA = view.ChanAPending
	a.m.Helper = view.Helper{}
	a.resetSetup(nil)
	if c := a.current; c != nil {
		a.retire(c)
	}
	for i := range a.m.Groups {
		for j := range a.m.Groups[i].Sessions {
			a.m.Groups[i].Sessions[j].Offline = true
		}
	}
}

func (a *App) retryCountdown(next time.Time, generation uint64) {
	if a.shutdown || a.m.Host.State != view.ConnReconnecting || generation != a.retryGeneration {
		return
	}
	a.m.Host.RetryIn = 0
	if next.IsZero() {
		return
	}
	if d := next.Sub(a.now()); d > 0 {
		a.m.Host.RetryIn = ((d + time.Second - 1) / time.Second) * time.Second
		a.retryTimer = a.after(time.Second, func() { a.retryCountdown(next, generation) })
	}
}

func connProblem(err error, connected bool) view.ConnProblem {
	if connected {
		return view.ProblemNone
	}
	var unknown *sshx.UnknownHostError
	var mismatch *sshx.HostKeyMismatchError
	var passphrase *sshx.PassphraseError
	var auth *sshx.AuthenticationError
	var identity *sshx.NoIdentityError
	var connect *sshx.ConnectError
	var handshake *sshx.HandshakeError
	var timeout net.Error
	switch {
	case errors.As(err, &unknown):
		return view.ProblemHostKey
	case errors.As(err, &mismatch):
		return view.ProblemHostKeyChanged
	case errors.As(err, &passphrase) && passphrase.Canceled:
		return view.ProblemPassphrase
	case errors.As(err, &passphrase):
		return view.ProblemPassphraseWrong
	case errors.As(err, &auth):
		return view.ProblemAuth
	case errors.As(err, &identity):
		return view.ProblemNoIdentity
	case errors.As(err, &connect), errors.As(err, &handshake), errors.Is(err, context.DeadlineExceeded):
		return view.ProblemUnreachable
	case errors.As(err, &timeout) && timeout.Timeout():
		return view.ProblemUnreachable
	default:
		return view.ProblemFailed
	}
}

// onConnected runs on conn.Manager's goroutine; it only registers ownership
// and starts independent work. Neither SSH nor SFTP can block the manager.
func (a *App) onConnected(client *ssh.Client, _ bool) {
	ctx, cancel := context.WithCancel(a.ctx)
	c := &connection{client: client, tunnels: tunnel.New(client, a.o.Logf), ctx: ctx, cancel: cancel}
	c.files = fsx.New(client, fsx.Options{Logf: a.o.Logf})
	a.mu.Lock()
	if a.stopping {
		a.mu.Unlock()
		cancel()
		_ = c.files.Close()
		c.tunnels.Close()
		return
	}
	if len(a.connections) > 0 {
		// A connection replaces another: tmux may have restarted since
		// its last snapshot, reusing pane IDs, so channel A must not route
		// by it until this connection's first one arrives (applyTmux).
		a.tmuxStale, a.routes = true, nil
		a.permissions.InvalidateRoutes()
	}
	a.connections = append(a.connections, c)
	a.mu.Unlock()
	go func() { _ = client.Wait(); cancel() }()
	a.o.Platform.Post(func() {
		if a.shutdown {
			return
		}
		if c.ctx.Err() != nil {
			a.retireConnection(c)
			return
		}
		old := a.current
		if old != nil {
			a.retireConnection(old)
		}
		a.current = c
		a.m.Ports, a.m.PortPrompt = nil, 0
		a.m.Tunnels, a.m.TunnelForm = nil, view.TunnelForm{}
		a.watchTunnels(c)
		a.m.Settings.Secrets = view.Secrets{State: view.SecretsIdle}
		if old != nil {
			// ADR-0005's order: the helper, then the tabs. The helper's
			// check and upload take SSH sessions of their own, which tabs
			// reopened first could leave none of (sshd's MaxSessions).
			c.restore = func() { a.restoreTabs(c) }
			a.after(restoreFallback, func() { a.runRestore(c) })
		}
		a.deployHelper(c)
		if !a.tabsReady {
			// The first connection's tabs, or those it was lost before
			// opening.
			a.openInitial(c)
		}
	})
	a.worker(func() {
		ch, err := chana.Start(client, a.channelOptions(c))
		if err != nil {
			a.logf("channel A setup failed (%T)", err)
			a.o.Platform.Post(func() {
				if a.live(c) {
					a.m.ChannelA = view.ChanAUnavailable
				}
			})
			return
		}
		c.mu.Lock()
		c.channel = ch
		c.mu.Unlock()
		if c.ctx.Err() != nil {
			c.closeChannel()
			return
		}
		a.o.Platform.Post(func() {
			if a.live(c) {
				a.m.ChannelA = view.ChanAReady
			}
		})
	})
	go a.latency(c)
}

// runRestore restores c's tabs, once, if c is still the connection.
func (a *App) runRestore(c *connection) {
	if c.restore != nil && a.live(c) {
		restore := c.restore
		c.restore = nil
		restore()
	}
}

// restoreTabs gives every mounted session a terminal on c: those of the
// connection c replaced attach again, and a session mounted while the
// connection was down opens as a click would have. Tabs opened on c
// already stay, and so do ended ones, whose session is gone.
func (a *App) restoreTabs(c *connection) {
	if a.plainShell {
		a.logf("connection restored; reopening login shells")
	}
	for _, name := range a.m.Mounted {
		switch tab := a.terminals[name]; {
		case tab == nil:
			a.startTerminal(c, name, a.nextTab("t", &a.nextTerminal), false)
		case tab.connection != c && !a.m.Ended[name]:
			a.startTerminal(c, name, tab.id, true)
		}
	}
	a.AfterFrame()
}

func (a *App) channelOptions(c *connection) chana.Options {
	return chana.Options{
		SecretStore: func(ctx context.Context, owner *proto.SessionInfo, p proto.SecretRequestParams, in *chana.SecretSubmission) (proto.SecretRequestResult, error) {
			return a.storeRequestedSecrets(c, ctx, owner, p, in)
		},
		Policy: &a.permissions, Spawner: connectionSpawner{a, c}, SpawnState: &a.spawnState,
		FileOpener: connectionFiles{a, c}, DiffOpener: connectionFiles{a, c}, Downloader: connectionFiles{a, c},
		Notifier: connectionDisplay{a, c}, Copies: true, AgentTunnels: connectionTunnels{a, c}, Picks: true, Shots: connectionShots{a, c},
		OnRequest: func(r chana.PendingRequest) { a.presentRequest(c, r) },
		Previewer: connectionPreviewer{a, c.ctx}, Tunnels: c.tunnels, Session: func(o proto.Origin) *proto.SessionInfo {
			if c.ctx.Err() != nil || !c.routesReady.Load() {
				return nil
			}
			return a.permissionSession(o)
		},
		RunDir: a.o.RunDir, Logf: a.o.Logf,
		OnStatus: func(s chana.Status) {
			a.o.Platform.Post(func() {
				if a.live(c) {
					a.applyStatus(s)
				}
			})
		},
		OnEvent: func(e chana.Event) { a.connectionEvent(c, e) },
	}
}

// Pending preview UI posts must be canceled immediately when c retires,
// even while channel A's network cleanup is still waiting in a worker.
type connectionPreviewer struct {
	app *App
	ctx context.Context
}

func (p connectionPreviewer) ShowPreview(ctx context.Context, preview chana.Preview) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	bound, cancel := context.WithCancel(p.ctx)
	stop := context.AfterFunc(ctx, cancel)
	defer stop()
	defer cancel()
	return p.app.ShowPreview(bound, preview)
}

func (a *App) latency(c *connection) {
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		if c.ctx.Err() != nil {
			return
		}
		start := time.Now()
		_, _, err := c.client.SendRequest("keepalive@openssh.com", true, nil)
		elapsed := time.Since(start)
		if err != nil {
			return
		}
		a.o.Platform.Post(func() {
			if !a.shutdown && a.current == c && c.ctx.Err() == nil {
				a.m.Host.Latency = elapsed
			}
		})
		select {
		case <-c.ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func validSession(name string) bool { return name != "" && !strings.ContainsAny(name, ".:\x00\r\n") }

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'" }

func (a *App) attachCommand(name string) string {
	// -s is a format: the name comes from tmux's list and may be anything, and a
	// row's click must not run what it holds.
	return a.tmuxCommand() + " new-session -A -s " + shellQuote(proto.TmuxLiteral(name)) + " \\; set-option status off"
}

func (a *App) tmuxCommand() string {
	cmd := "tmux -u"
	if a.o.TmuxSocket != "" {
		cmd += " -S " + shellQuote(a.o.TmuxSocket)
	}
	return cmd
}

func (a *App) addSession(name string) {
	for _, g := range a.m.Groups {
		for _, s := range g.Sessions {
			if s.Name == name {
				return
			}
		}
	}
	project := name
	if rest, ok := strings.CutPrefix(name, "ph-"); ok {
		if i := strings.LastIndexByte(rest, '-'); i > 0 && i < len(rest)-1 {
			numeric := true
			for _, r := range rest[i+1:] {
				if r < '0' || r > '9' {
					numeric = false
				}
			}
			if numeric {
				project = rest[:i]
			}
		}
	}
	s := widget.Session{Name: name, Icon: icons.SquareTerminal, State: widget.SessionShell, Offline: a.m.Host.State != view.ConnConnected}
	for i := range a.m.Groups {
		if a.m.Groups[i].Project == project {
			a.m.Groups[i].Sessions = append(a.m.Groups[i].Sessions, s)
			return
		}
	}
	a.m.Groups = append(a.m.Groups, view.Group{Project: project, Sessions: []widget.Session{s}})
}

func (a *App) openSession(name string) {
	if !validSession(name) {
		a.logf("invalid tmux session name")
		return
	}
	a.addSession(name)
	if tab := a.terminals[name]; tab != nil && !a.m.Ended[name] && !a.m.NoSlot[name] {
		a.m.Shown = name
		return
	}
	c := a.current
	// A connection unit tests make has no SSH client to open a PTY on.
	if c == nil || c.client == nil {
		return
	}
	found := false
	for _, n := range a.m.Mounted {
		if n == name {
			found = true
		}
	}
	if !found {
		a.m.Mounted = append(a.m.Mounted, name)
	}
	a.m.Shown = name
	if c.ctx.Err() != nil {
		// The connection is down: the next one opens it (restoreTabs).
		return
	}
	a.startTerminal(c, name, a.nextTab("t", &a.nextTerminal), false)
	a.AfterFrame()
}

// startTerminal replaces a terminal without changing the shown or mounted tabs.
func (a *App) startTerminal(c *connection, name, id string, reconnect bool) {
	if old := a.terminals[name]; old != nil && old.close != nil {
		go old.close()
	}
	tab := &terminalTab{id: id, connection: c}
	a.terminals[name] = tab
	delete(a.m.Ended, name)
	delete(a.m.NoSlot, name)
	command := a.attachCommand(name)
	if reconnect {
		command = a.tmuxCommand() + " attach-session -t " + shellQuote("="+name) + " \\; set-option status off"
	}
	if a.plainShell {
		// No tmux (§9.13): the session is the login shell, and ends
		// with the connection.
		command = ""
	}
	// Every tab fills the same pane: open at the shown terminal's size, or
	// a tab attached in the background (a reconnection's) resizes its tmux
	// window until it is shown, and an agent's TUI redraws twice.
	cols, rows := a.m.TermSize.Cols, a.m.TermSize.Rows
	if cols <= 0 || rows <= 0 {
		cols, rows = 120, 36 // nothing laid out yet: the view resizes it
	}
	cursor := terminalCursor(a.m.Settings)
	font := terminalSettings(a.m.Settings) // capture on the UI thread, before SSH work
	a.worker(func() {
		p, err := pty.Open(c.client, command, cols, rows)
		if err != nil {
			a.terminalFailed(c, tab, err)
			return
		}
		light := theme.Resolve(false, ui.Preferences{TextScale: 1}, theme.Settings{})
		dark := theme.Resolve(true, ui.Preferences{TextScale: 1}, theme.Settings{})
		// mygo's New(Conn) only loads libghostty-vt, allocates the emulator
		// and starts read/write goroutines: no window or main-thread API.
		// It may load/download the DLL, so it too belongs off the UI thread.
		// Its resizeConn serializes Resize calls on a goroutine (terminal.go),
		// so a view resizing this PTY never performs SSH I/O itself.
		term, err := a.o.NewTerminal(terminal.Options{
			Conn: p, Font: font.font(), Cursor: cursor,
			Theme: light.Terminal.Theme, DarkTheme: dark.Terminal.Theme, Padding: light.Terminal.Padding,
			OpenLink: func(link string) bool { return a.openTerminalLink(tab, link) },
			OnTitle:  func(title string) { a.terminalTitle(tab, title) },
			OnZoom:   a.zoomFont,
			OnPaste:  func(d transfer.Data) bool { return a.terminalPaste(tab, d) },
			OnSearch: func(s terminal.SearchStatus) { a.terminalSearchStatus(tab, s) },
			OnKey:    func(mods ui.Modifiers, key ui.Key) bool { return a.terminalSearchKey(tab, mods, key) },
			OnExit: func(_ int) {
				a.terminalExited(c, tab)
			},
		})
		if err != nil {
			_ = p.Close()
			a.terminalFailed(c, tab, err)
			return
		}
		var once sync.Once
		close := func() {
			once.Do(func() {
				_ = p.Close()
				_ = term.Close()
				a.mu.Lock()
				delete(a.closers, term)
				a.mu.Unlock()
			})
		}
		a.mu.Lock()
		a.closers[term] = close
		a.mu.Unlock()
		if c.ctx.Err() != nil {
			close()
			return
		}
		a.o.Platform.Post(func() {
			if !a.live(c) || a.tabName(tab) == "" {
				go close()
				return
			}
			tab.term, tab.close = term, close
			tab.font = font
			// Settings may have changed while opening the PTY/emulator.
			a.syncTerminalFonts()
		})
	})
}

// terminalTitle posts a program's untrusted title without letting a retired
// App change the window now owned by another host.
func (a *App) terminalTitle(tab *terminalTab, title string) {
	a.o.Platform.Post(func() {
		if !a.shutdown && (tab.connection == nil || a.live(tab.connection)) && a.tabName(tab) != "" {
			tab.title = textsafe.Line(title, 80)
			a.syncTitle()
		}
	})
}

func (a *App) terminalExited(c *connection, tab *terminalTab) {
	a.o.Platform.Post(func() {
		if !a.live(c) || a.tabName(tab) == "" {
			return
		}
		a.after(2*time.Second, func() {
			if name := a.tabName(tab); !a.shutdown && c.ctx.Err() == nil && a.current == c && name != "" {
				a.m.Ended[name] = true
			}
		})
	})
}

// terminalFailed says why tab has no terminal. A refused session channel
// (sshd's MaxSessions) is not an ended session: the tab stays remembered and
// the next connection tries it again.
func (a *App) terminalFailed(c *connection, tab *terminalTab, err error) {
	a.logf("terminal setup failed (%T)", err)
	refused := sshx.SessionLimit(err)
	a.o.Platform.Post(func() {
		name := a.tabName(tab)
		switch {
		case a.shutdown || a.current != c || c.ctx.Err() != nil || name == "":
		case refused:
			a.m.NoSlot[name] = true
		default:
			a.m.Ended[name] = true
		}
	})
}

// tabName returns the name of the session tab is the terminal of now, ""
// once it is no longer one: a rename moves the tab to the new name.
func (a *App) tabName(tab *terminalTab) string {
	for name, t := range a.terminals {
		if t == tab {
			return name
		}
	}
	return ""
}

func terminalCursor(settings view.Settings) terminal.CursorStyle {
	switch settings.Cursor {
	case 1:
		return terminal.CursorBar
	case 2:
		return terminal.CursorUnderline
	default:
		return terminal.CursorBlock
	}
}
