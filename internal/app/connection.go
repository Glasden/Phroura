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
	"phroura/internal/localstate"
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
	gitLost      uint64                   // UI thread; jobs given up as lost (gitJobsLost), an answer read after one is too
	fsLost       uint64                   // UI thread; the same of the browsers' removals (fsJobsLost)
	shell        shellJobs                // UI thread; jobs and replies on this connection's ready serve
	tunnelState  tunnelState
	tunnels      *tunnel.Manager
	ctx          context.Context
	cancel       context.CancelFunc
	mu           sync.Mutex
	channel      *chana.Channel
	serve        *chanb.Client // channel B, started once the helper is ready
	retiring     bool          // UI thread; cleanup is owned by App.workers after removal
	closeOnce    sync.Once

	inputReports    map[string]terminalInputReport // under mu, shared by paste and PTY writers
	channelStarting bool                           // under mu; preset publication needs the channel's token check
	// restore reopens the tabs of the connection this one replaced, or
	// those remembered from the last run, once its helper is checked
	// (ADR-0005's order); nil when nothing waits. helperChecked is set
	// once it is. UI thread.
	restore          func()
	helperChecked    bool
	serveAttempt     chan struct{} // initialized on the UI thread; closed by serve callbacks
	serveAttemptDone sync.Once

	helperRedeployed bool                    // UI thread; one automatic redeployment per SSH connection
	serveClosing     bool                    // UI thread
	serveGeneration  uint64                  // UI thread; invalidates callbacks from a replaced serve
	launchReady      bool                    // UI thread; settings publish only after serve hello
	launchEpoch      uint64                  // UI thread; each ready serve needs its own publication
	launchBusy       bool                    // UI thread; serializes publications, keeping the latest last
	launchSent       *proto.LaunchSetParams  // UI thread; last attempted settings on this serve
	launchApplied    *proto.LaunchSetParams  // UI thread; settings acknowledged by this serve
	presetsBusy      bool                    // UI thread
	presetsSent      *proto.PresetsSetParams // UI thread; reset on each serve hello
	presetsRejected  *proto.PresetsSetParams // UI thread; what serve refused as invalid
	presetsVersion   uint64                  // UI thread; compiled settings used for the last attempt
	presetsLevel     chana.Level             // UI thread; method level used for the last attempt
	chatQueue        *chatQueue              // UI thread; Chat's calls, on the serve that is ready
	modelsReady      bool                    // UI thread; serve is Ready, agent.models can go (ADR-0073)
	// browser is browser control on this connection (ADR-0035).
	browser *connBrowser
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
		if c.browser != nil {
			c.browser.close()
		}
		if c.tunnels != nil {
			c.tunnels.Close()
		}
	})
}

func (a *App) retire(c *connection) {
	c.shell.lose()
	if a.current == c {
		a.m.CoordinatorSynced = false
		a.chatBarNotReady()
		a.clearSpawnExpiry()
		a.resetWorktreeQueue()
		// The models were this connection's; a read still out is dropped.
		a.resetAgentModels()
		for _, cs := range a.chats {
			cs.shellCompleteForget()
		}
		// Hooks can be missed while SSH is down. Keep the sidebar's last
		// status, but require a new hook, or the agent's own record read over
		// the next connection (applySelf), before sending to its terminal.
		for name, st := range a.statuses {
			st.chatRecord, st.chatProcess = "", agentProcess{}
			st.hook, st.self, st.selfSet = false, false, false
			a.statuses[name] = st
		}
	}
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
			// Disconnected by the user (ADR-0088): no dial till Teardown
			// closes the manager, after its own cleanup.
			if a.refusing() {
				return nil, errStopping
			}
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
		a.syncIcon()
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
	a.m.Ports = nil
	a.m.Tunnels, a.m.TunnelForm = nil, view.TunnelForm{}
	a.m.Settings.Secrets = view.Secrets{State: view.SecretsIdle}
	a.m.Host.Latency = 0
	a.m.ChannelA = view.ChanAPending
	a.m.Helper = view.Helper{}
	a.resetSetup(nil)
	a.updateDisconnected()
	if c := a.current; c != nil {
		a.retire(c)
	}
	for i := range a.m.Groups {
		for j := range a.m.Groups[i].Sessions {
			a.m.Groups[i].Sessions[j].Offline = true
		}
	}
	a.syncIcon()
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
	c := &connection{client: client, tunnels: tunnel.New(client, a.o.Logf), ctx: ctx, cancel: cancel, channelStarting: true}
	c.browser = newConnBrowser(a, c)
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
		a.m.CoordinatorSynced = false
		a.m.Ports = nil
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
		c.mu.Lock()
		c.channel, c.channelStarting = ch, false
		c.mu.Unlock()
		if err != nil {
			a.logf("channel A setup failed (%T)", err)
			a.o.Platform.Post(func() {
				if a.live(c) {
					a.m.ChannelA = view.ChanAUnavailable
					a.syncPublishedPresets()
				}
			})
			return
		}
		if c.ctx.Err() != nil {
			c.closeChannel()
			return
		}
		a.o.Platform.Post(func() {
			if a.live(c) {
				a.m.ChannelA = view.ChanAReady
				a.syncPublishedPresets()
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
// connection c replaced attach again. Remembered tabs only attach, even when
// they have no terminal yet; explicit user openings may create. Tabs opened on c
// already stay, and so do ended ones, whose session is gone.
func (a *App) restoreTabs(c *connection) {
	if a.plainShell {
		a.logf("connection restored; reopening login shells")
	}
	// Prepare on the UI thread, but consume this queue in one worker so SSH
	// channel arrival follows focus, other visible members, then hidden tabs.
	var jobs []func()
	order := a.m.AttachOrder()
	shown := a.m.Shown
	ready := c.serveBarrier()
	var waited sync.Once
	for _, name := range order {
		var job func()
		switch tab := a.terminals[name]; {
		case tab == nil:
			job = a.prepareTerminal(c, name, a.nextTab("t", &a.nextTerminal), a.restoreOnly[name])
		case tab.connection != c && !a.m.Ended[name]:
			job = a.prepareTerminal(c, name, tab.id, true)
		case tab.connection == c && tab.opened != nil:
			// The initial focused tab can already be opening before deployment.
			// Wait for it as part of the queue, rather than racing the next PTY.
			job = func() {
				select {
				case <-tab.opened:
				case <-c.ctx.Done():
				}
			}
		}
		if job == nil {
			continue
		}
		if name != shown {
			open := job
			job = func() {
				waited.Do(func() { waitServeAttempt(c.ctx, ready) })
				if c.ctx.Err() == nil {
					open()
				}
			}
		}
		jobs = append(jobs, job)
	}
	a.worker(func() {
		for _, job := range jobs {
			if c.ctx.Err() != nil {
				return
			}
			job()
		}
	})
	a.AfterFrame()
}

func (a *App) channelOptions(c *connection) chana.Options {
	return chana.Options{
		SecretStore: func(ctx context.Context, owner *proto.SessionInfo, p proto.SecretRequestParams, in *chana.SecretSubmission) (proto.SecretRequestResult, error) {
			return a.storeRequestedSecrets(c, ctx, owner, p, in)
		},
		Policy: &a.permissions, SSHAlias: a.o.Host, Spawner: connectionSpawner{a, c}, SpawnState: &a.spawnState,
		SpawnPhone: connectionSpawner{a, c},
		FileOpener: connectionFiles{a, c}, DiffOpener: connectionFiles{a, c}, Downloader: connectionFiles{a, c},
		Notifier: connectionDisplay{a, c}, Copies: true, AgentTunnels: connectionTunnels{a, c}, Picks: true, Shots: connectionShots{a, c},
		Browser:   c.browser,
		OnRequest: func(r chana.PendingRequest) { a.presentRequest(c, r) },
		Previewer: connectionPreviewer{a, c.ctx}, Tunnels: c.tunnels, Session: func(o proto.Origin) *proto.SessionInfo {
			if c.ctx.Err() != nil || !c.routesReady.Load() {
				return nil
			}
			return a.permissionSession(o)
		},
		SessionIdentity: func(name string) chana.SessionIdentity {
			if c.ctx.Err() != nil || !c.routesReady.Load() {
				return chana.SessionIdentity{}
			}
			id, socket, ok := a.permissionSessionIdentity(name)
			if !ok {
				return chana.SessionIdentity{}
			}
			return chana.SessionIdentity{Socket: socket, ID: id.ID, Created: id.Created}
		},
		SessionByIdentity: func(id chana.SessionIdentity) *proto.SessionInfo {
			if c.ctx.Err() != nil || !c.routesReady.Load() {
				return nil
			}
			return a.permissionSessionByIdentity(id)
		},
		RoutesReady: func() bool { return c.ctx.Err() == nil && c.routesReady.Load() },
		RunDir:      a.o.RunDir, Server: localstate.HostKey(a.o.Host), Logf: a.o.Logf,
		OnStatus: func(s chana.Status) {
			a.o.Platform.Post(func() {
				if a.live(c) {
					a.applyStatus(s)
				}
			})
		},
		OnContext: func(cmp chana.Context) {
			a.o.Platform.Post(func() {
				if a.live(c) {
					a.applyContext(cmp)
				}
			})
		},
		OnModel: func(m chana.Model) {
			a.o.Platform.Post(func() {
				if a.live(c) {
					a.applyModel(m)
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
	s := widget.Session{Name: name, Icon: icons.SquareTerminal, State: widget.SessionShell, Offline: a.m.Host.State != view.ConnConnected}
	a.m.Groups = append(a.m.Groups, view.Group{Other: true, Sessions: []widget.Session{s}})
	a.m.Groups = a.reorderProjects(a.m.Groups)
}

func (a *App) openSession(name string) {
	a.openSessionMode(name, false)
}

// openSessionMode distinguishes a remembered tab from an explicit user opening.
func (a *App) openSessionMode(name string, attachOnly bool) {
	a.openSessionShow(name, attachOnly, a.m.ShowTab)
}

// restoreSession is openSessionMode for what the app opens by itself: the
// remembered tabs, the first session, plain shells. In a window several
// servers share it moves nothing the user looks at (ADR-0089 §5).
func (a *App) restoreSession(name string, attachOnly bool) {
	// One the user closed while it waited stays closed (ADR-0089 §5).
	if a.m.ClosedWhileHeld(name) {
		return
	}
	a.openSessionShow(name, attachOnly, a.m.ShowRestored)
}

func (a *App) openSessionShow(name string, attachOnly bool, show func(string)) {
	if !validSession(name) {
		a.logf("invalid tmux session name")
		return
	}
	if !attachOnly {
		delete(a.restoreOnly, name)
	}
	a.addSession(name)
	if tab := a.terminals[name]; tab != nil && !a.m.Ended[name] && !a.m.NoSlot[name] {
		show(name)
		return
	}
	c := a.current
	// A connection unit tests make has no SSH client to open a PTY on.
	if c == nil || c.client == nil {
		return
	}
	show(name)
	if c.ctx.Err() != nil {
		// The connection is down: the next one opens it (restoreTabs).
		return
	}
	a.startTerminal(c, name, a.nextTab("t", &a.nextTerminal), attachOnly)
	a.AfterFrame()
}

// startTerminal replaces a terminal without changing the shown or mounted tabs.
func (a *App) startTerminal(c *connection, name, id string, attachOnly bool) {
	a.worker(a.prepareTerminal(c, name, id, attachOnly))
}

// discardTerminal releases a PTY while leaving the window's tab in place.
func (a *App) discardTerminal(name string) {
	if tab := a.terminals[name]; tab != nil {
		a.dropPastes(tab, nil, false)
		delete(a.terminals, name)
		if tab.stopExitGrace != nil {
			tab.stopExitGrace()
			tab.stopExitGrace = nil
		}
		if tab.close != nil {
			go tab.close()
		}
	}
}

// prepareTerminal captures UI state before returning the worker's opening job.
func (a *App) prepareTerminal(c *connection, name, id string, attachOnly bool) func() {
	delete(a.restoreOnly, name) // a terminal now records the tab's reconnect provenance
	if old := a.terminals[name]; old != nil && old.close != nil {
		go old.close()
	}
	ctx, cancel := context.WithCancel(c.ctx)
	tab := &terminalTab{id: id, connection: c, opened: make(chan struct{}), close: cancel, focus: &focusReport{}}
	tab.session.Store(&name)
	a.terminals[name] = tab
	delete(a.m.Ended, name)
	delete(a.m.NoSlot, name)
	plain := a.plainShell
	cols, rows := a.terminalGrid(name)
	cursor := terminalCursor(a.m.Settings)
	font := terminalSettings(&a.m) // capture on the UI thread, before SSH work
	return func() {
		defer close(tab.opened)
		if ctx.Err() != nil {
			return
		}
		// Built only now: in the queue the session can have got a new name, and
		// the old one would make a new session (ADR-0002) or find none.
		var command string
		if !plain { // no tmux (§9.13): the session is the login shell, and ends with the connection
			command = a.attachCommand(*tab.session.Load())
			if attachOnly {
				command = a.tmuxCommand() + " attach-session -t " + shellQuote("="+*tab.session.Load()) + " \\; set-option status off"
			}
		}
		openCtx, stop := context.WithTimeout(ctx, terminalOpenTimeout)
		p, err := openPTY(openCtx, c.client, command, cols, rows)
		stop()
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
			Conn: typedConn{PTY: p, keyAt: &tab.keyAt, typed: func() { a.noteTerminalInput(c, *tab.session.Load()) }, focus: tab.focus},
			Font: font.font(), Cursor: cursor,
			Theme: light.Terminal.Theme, DarkTheme: dark.Terminal.Theme, Padding: light.Terminal.Padding,
			OpenLink: func(link string) bool { return a.openTerminalLink(tab, link) },
			OnTitle:  func(title string) { a.terminalTitle(tab, title) },
			OnZoom:   a.zoomTerminal,
			OnPaste:  func(d transfer.Data) bool { return a.terminalPaste(tab, d) },
			OnSearch: func(s terminal.SearchStatus) { a.terminalSearchStatus(tab, s) },
			OnKey: func(mods ui.Modifiers, key ui.Key) bool {
				return a.terminalKey(tab, mods, key)
			},
			OnExit: func(_ int) {
				a.terminalExited(c, tab)
			},
		})
		if err != nil {
			_ = p.Close()
			a.terminalFailed(c, tab, err)
			return
		}
		// The emulator starts at 80x24 and reads at once. With the PTY already
		// at the size the first paint asks for, tmux gets no SIGWINCH and never
		// redraws what it laid out for this size: a member shown for the first
		// time would show that parsed at 80x24.
		term.Resize(cols, rows)
		tab.focus.attach(p)
		var once sync.Once
		close := func() {
			once.Do(func() {
				_ = p.Close()
				cancel()
				_ = term.Close()
				a.mu.Lock()
				delete(a.closers, term)
				a.mu.Unlock()
			})
		}
		a.mu.Lock()
		a.closers[term] = close
		a.mu.Unlock()
		if ctx.Err() != nil {
			close()
			return
		}
		a.o.Platform.Post(func() {
			if !a.live(c) || ctx.Err() != nil || a.tabName(tab) == "" {
				go close()
				return
			}
			tab.term, tab.close = term, close
			tab.font = font
			// Settings may have changed while opening the PTY/emulator.
			a.syncTerminalFonts()
		})
	}
}

// terminalOpenTimeout bounds a queue entry even if SSH never answers it.
const terminalOpenTimeout = 15 * time.Second

// terminalKey timestamps keys passed on to the program so the PTY writer can
// tell a key's escape sequence from the terminal's own (§6.31): not the keys
// Phroura takes, nor the terminal's shortcuts (copy, paste, zoom, scrolling),
// which send nothing, or nothing a key did. Any key says the user is at the
// desktop. UI thread.
func (a *App) terminalKey(tab *terminalTab, mods ui.Modifiers, key ui.Key) bool {
	now := time.Now()
	a.notePresence(now)
	if a.terminalPromptKey(tab, mods, key) || a.terminalSearchKey(tab, mods, key) {
		return true
	}
	// The terminal sends nothing for a key with Super, which is the app's.
	if key != ui.KeyUnknown && mods&ui.Super == 0 && !terminalShortcut(mods, key) {
		tab.keyAt.Store(monoNow())
	}
	return false
}

// terminalShortcuts are the keys the terminal binds itself: Phroura sets no
// Keybinds of its own.
var terminalShortcuts = terminal.DefaultKeybinds()

// terminalShortcut reports a binding that always takes its key. A performable
// one (scrolling, Control+C without a selection) passes the key on to the
// program when it has nothing to do.
func terminalShortcut(mods ui.Modifiers, key ui.Key) bool {
	return slices.ContainsFunc(terminalShortcuts, func(k terminal.Keybind) bool {
		return !k.Performable && k.Mods == mods && k.Key == key
	})
}

// monoNow is keyAt's clock, monotonic and never 0, so that a change of the
// wall clock moves no key into or out of typedInput's second.
func monoNow() int64 { return int64(time.Since(monoBase)) + 1 }

var monoBase = time.Now()

// typedConn recognizes input from what the terminal writes to the PTY. The
// view's focus reports go nowhere: focus reports them (ADR-0119).
type typedConn struct {
	*pty.PTY
	keyAt *atomic.Int64
	typed func()
	focus *focusReport
}

func (c typedConn) Write(b []byte) (int, error) {
	if c.focus != nil {
		if isFocusReport(b) {
			return len(b), nil
		}
		c.focus.wmu.Lock()
		defer c.focus.wmu.Unlock()
	}
	keyAt, now := c.keyAt.Load(), monoNow()
	n, err := c.PTY.Write(b)
	if typedInput(b[:n], keyAt, now) {
		c.typed()
	}
	return n, err
}

func (c typedConn) Read(b []byte) (int, error) {
	n, err := c.PTY.Read(b)
	c.focus.scan(b[:n])
	return n, err
}

// typedInput reports whether a write of the terminal was the user's input
// (§6.31): keyAt and now are monoNow's, keyAt 0 for no key passed on yet.
func typedInput(b []byte, keyAt, now int64) bool {
	for {
		n := terminalReportLen(b)
		if n == 0 {
			break
		}
		b = b[n:]
	}
	if len(b) == 0 {
		return false
	}
	if b[0] != 0x1b {
		return true
	}
	since := now - keyAt
	return keyAt != 0 && since >= 0 && since <= int64(time.Second)
}

// terminalReportLen recognizes one complete focus or mouse report.
func terminalReportLen(b []byte) int {
	if len(b) < 3 || b[0] != 0x1b || b[1] != '[' {
		return 0
	}
	switch b[2] {
	case 'I', 'O':
		return 3
	case 'M':
		if len(b) >= 6 {
			return 6
		}
	case '<':
		i := 3
		for field := range 3 {
			start := i
			for i < len(b) && '0' <= b[i] && b[i] <= '9' {
				i++
			}
			if i == start || i == len(b) {
				return 0
			}
			if field == 2 && (b[i] == 'M' || b[i] == 'm') {
				return i + 1
			}
			if b[i] != ';' {
				return 0
			}
			i++
		}
	}
	return 0
}

// openPTY cannot cancel x/crypto's channel opening or PTY requests. Abandon
// the wait without closing the shared client; a late PTY is closed by its
// creator. A peer that never replies keeps that creator until SSH disconnects.
func openPTY(ctx context.Context, client *ssh.Client, command string, cols, rows int) (*pty.PTY, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	type result struct {
		p   *pty.PTY
		err error
	}
	done := make(chan result)
	go func() {
		p, err := pty.Open(client, command, cols, rows)
		select {
		case done <- result{p, err}:
		case <-ctx.Done():
			if p != nil {
				_ = p.Close()
			}
		}
	}()
	select {
	case r := <-done:
		return r.p, r.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (a *App) terminalGrid(name string) (cols, rows int) {
	if cols, rows, ok := a.m.GridOf(name); ok {
		return cols, rows
	}
	cols, rows = a.m.TermSize.Cols, a.m.TermSize.Rows
	if cols <= 0 || rows <= 0 {
		return 120, 36
	}
	return cols, rows
}

// serveBarrier is initialized before workers or callbacks can use it.
func (c *connection) serveBarrier() <-chan struct{} {
	if c.serveAttempt == nil {
		c.serveAttempt = make(chan struct{})
	}
	return c.serveAttempt
}

func (c *connection) finishServeAttempt() {
	c.serveAttemptDone.Do(func() { close(c.serveAttempt) })
}

// A hello proves serve owns its channel; Restarting/Failed reports failure.
// The timeout also covers deployments that have not produced a serve yet.
func waitServeAttempt(ctx context.Context, ready <-chan struct{}) {
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	select {
	case <-ready:
	case <-ctx.Done():
	case <-timer.C:
	}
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
		if !a.live(c) || a.tabName(tab) == "" || tab.stopExitGrace != nil {
			return
		}
		tab.stopExitGrace = a.after(2*time.Second, func() {
			tab.stopExitGrace = nil
			if name := a.tabName(tab); !a.shutdown && c.ctx.Err() == nil && a.current == c && name != "" {
				a.m.Ended[name] = true
			}
		})
	})
}

// terminalFailed says why tab has no terminal. A refused session channel
// (sshd's MaxSessions) is not an ended session, and neither is a server that
// did not answer in time: the tab stays remembered and the next connection
// tries it again.
func (a *App) terminalFailed(c *connection, tab *terminalTab, err error) {
	a.logf("terminal setup failed (%T)", err)
	refused := sshx.SessionLimit(err) || errors.Is(err, context.DeadlineExceeded)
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
