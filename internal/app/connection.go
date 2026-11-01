package app

import (
	"context"
	"errors"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"
	"golang.org/x/crypto/ssh"

	"glaterm/internal/chana"
	"glaterm/internal/chanb"
	"glaterm/internal/conn"
	"glaterm/internal/pty"
	"glaterm/internal/sshx"
	"glaterm/internal/textsafe"
	"glaterm/internal/tunnel"
	"glaterm/internal/ui/icons"
	"glaterm/internal/ui/theme"
	"glaterm/internal/ui/view"
	"glaterm/internal/ui/widget"
)

type connection struct {
	deploying bool // UI thread
	client    *ssh.Client
	tunnels   *tunnel.Manager
	ctx       context.Context
	cancel    context.CancelFunc
	mu        sync.Mutex
	channel   *chana.Channel
	serve     *chanb.Client // channel B, started once the helper is ready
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
	a.mu.Lock()
	a.manager = conn.New(conn.Options{
		Settings: &conn.Settings{AutoReconnect: false},
		Dial: func(ctx context.Context, _ bool) (*ssh.Client, error) {
			ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
			defer cancel()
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
			return sshx.Dial(ctx, cfg, target, sshx.DialOptions{})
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
	if s.Kind == conn.Disconnected {
		// The error's type tells which (an unknown host key or a changed
		// one); its text is not logged.
		a.logf("connection state %s, problem %d (%T)", s.Kind, connProblem(s.Err, a.connected), s.Err)
	} else {
		a.logf("connection state %s", s.Kind)
	}
	switch s.Kind {
	case conn.Connecting:
		a.m.Host.State = view.ConnConnecting
	case conn.Reconnecting:
		a.m.Host.State = view.ConnReconnecting
	case conn.Connected:
		first := !a.connected
		a.connected = true
		a.m.Start = false
		a.m.Host.State, a.m.Host.Problem = view.ConnConnected, view.ProblemNone
		for i := range a.m.Groups {
			for j := range a.m.Groups[i].Sessions {
				a.m.Groups[i].Sessions[j].Offline = false
			}
		}
		if first && a.o.Connected != nil {
			a.o.Connected()
		}
	case conn.Disconnected:
		a.m.Host.State, a.m.Host.Problem = view.ConnDisconnected, connProblem(s.Err, a.connected)
		a.m.Host.Latency = 0
		a.m.ChannelA = view.ChanAPending
		a.m.Helper = view.Helper{}
		if c := a.current; c != nil {
			c.cancel()
			// Nothing reconnects (S1): the tunnels' local ports go too.
			// Channel A borrows them, so it closes first.
			go func() { c.closeChannel(); c.closeServe(); c.tunnels.Close() }()
		}
		for i := range a.m.Groups {
			for j := range a.m.Groups[i].Sessions {
				a.m.Groups[i].Sessions[j].Offline = true
			}
		}
	}
}

func connProblem(err error, connected bool) view.ConnProblem {
	if connected {
		return view.ProblemNone
	}
	var unknown *sshx.UnknownHostError
	var mismatch *sshx.HostKeyMismatchError
	var auth *sshx.AuthenticationError
	var identity *sshx.NoIdentityError
	var connect *sshx.ConnectError
	var handshake *sshx.HandshakeError
	var timeout net.Error
	switch {
	case errors.As(err, &unknown), errors.As(err, &mismatch):
		return view.ProblemHostKey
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
func (a *App) onConnected(client *ssh.Client, reconnect bool) {
	if reconnect {
		a.logf("unexpected reconnect; initializing connection")
	}
	ctx, cancel := context.WithCancel(a.ctx)
	c := &connection{client: client, tunnels: tunnel.New(client, a.o.Logf), ctx: ctx, cancel: cancel}
	a.mu.Lock()
	if a.stopping {
		a.mu.Unlock()
		cancel()
		c.tunnels.Close()
		return
	}
	a.connections = append(a.connections, c)
	a.mu.Unlock()
	go func() { _ = client.Wait(); cancel() }()
	a.o.Platform.Post(func() {
		if a.shutdown || c.ctx.Err() != nil {
			return
		}
		a.current = c
		a.deployHelper(c)
		a.openSession(a.o.Session)
	})
	a.worker(func() {
		ch, err := chana.Start(client, chana.Options{
			Previewer: a, Tunnels: c.tunnels, Session: a.session,
			RunDir: a.o.RunDir, OnStatus: a.onStatus, OnEvent: a.onEvent, Logf: a.o.Logf,
		})
		if err != nil {
			a.logf("channel A setup failed (%T)", err)
			a.o.Platform.Post(func() {
				if !a.shutdown && a.current == c && c.ctx.Err() == nil {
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
			if !a.shutdown && a.current == c && c.ctx.Err() == nil {
				a.m.ChannelA = view.ChanAReady
			}
		})
	})
	go a.latency(c)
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
	cmd := "tmux -u"
	if a.o.TmuxSocket != "" {
		cmd += " -S " + shellQuote(a.o.TmuxSocket)
	}
	return cmd + " new-session -A -s " + shellQuote(name) + " \\; set-option status off"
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
	if rest, ok := strings.CutPrefix(name, "gt-"); ok {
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
	if tab := a.terminals[name]; tab != nil && !a.m.Ended[name] {
		a.m.Shown = name
		return
	}
	c := a.current
	// A connection unit tests make has no SSH client to open a PTY on.
	if c == nil || c.ctx.Err() != nil || c.client == nil {
		return
	}
	if old := a.terminals[name]; old != nil && old.close != nil {
		go old.close()
	}
	tab := &terminalTab{id: a.nextTab("t", &a.nextTerminal)}
	a.terminals[name] = tab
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
	delete(a.m.Ended, name)
	a.AfterFrame()
	command := a.attachCommand(name)
	if a.plainShell {
		// No tmux (§9.13): the session is the login shell, and ends
		// with the connection.
		command = ""
	}
	a.worker(func() {
		p, err := pty.Open(c.client, command, 120, 36)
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
			Conn: p, Font: terminal.Font{Family: light.Terminal.Font},
			Theme: light.Terminal.Theme, DarkTheme: dark.Terminal.Theme, Padding: light.Terminal.Padding,
			OnTitle: func(title string) { a.terminalTitle(tab, title) },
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
		if a.ctx.Err() != nil {
			close()
			return
		}
		a.o.Platform.Post(func() {
			if a.shutdown || a.tabName(tab) == "" {
				go close()
				return
			}
			tab.term, tab.close = term, close
		})
	})
}

// terminalTitle posts a program's untrusted title without letting a retired
// App change the window now owned by another host.
func (a *App) terminalTitle(tab *terminalTab, title string) {
	a.o.Platform.Post(func() {
		if !a.shutdown && a.tabName(tab) != "" {
			tab.title = textsafe.Line(title, 80)
			a.syncTitle()
		}
	})
}

func (a *App) terminalExited(c *connection, tab *terminalTab) {
	a.o.Platform.Post(func() {
		if a.shutdown {
			return
		}
		a.after(2*time.Second, func() {
			if name := a.tabName(tab); !a.shutdown && c.ctx.Err() == nil && a.current == c && name != "" {
				a.m.Ended[name] = true
			}
		})
	})
}

func (a *App) terminalFailed(c *connection, tab *terminalTab, err error) {
	a.logf("terminal setup failed (%T)", err)
	a.o.Platform.Post(func() {
		if name := a.tabName(tab); !a.shutdown && a.current == c && c.ctx.Err() == nil && name != "" {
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
