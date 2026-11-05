package app

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/plugins/terminal"
	"golang.org/x/crypto/ssh"

	"phroura/internal/chana"
	"phroura/internal/conn"
	"phroura/internal/deploy"
	"phroura/internal/localstate"
	"phroura/internal/proto"
	"phroura/internal/sshx"
	"phroura/internal/ui/view"
)

// reconnectSSH implements only PTY exec/shell and keepalive, entirely in this
// process. No credential files, installed sshd, shell or tmux are involved.
type reconnectSSH struct {
	listener net.Listener
	config   *ssh.ServerConfig
	mu       sync.Mutex
	conns    []net.Conn
	commands []string
	sizes    []string // each PTY's size as asked, "colsxrows"
	missing  string
	// running answers `tmux list-sessions`, one name a line, which exits
	// with listExit; listDrop closes its channel with no exit status.
	running  []string
	listExit uint32
	listDrop bool
	// refuse answers session channels the way sshd does past MaxSessions.
	refuse    bool
	intercept func(ssh.NewChannel) bool // optional per-channel behavior, set before dialing
	wg        sync.WaitGroup
}

func (s *reconnectSSH) setRefuse(refuse bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refuse = refuse
}

func newReconnectSSH(t *testing.T) *reconnectSSH {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &reconnectSSH{listener: ln, config: &ssh.ServerConfig{NoClientAuth: true}}
	s.config.AddHostKey(signer)
	s.wg.Go(func() {
		for {
			transport, err := ln.Accept()
			if err != nil {
				return
			}
			s.mu.Lock()
			s.conns = append(s.conns, transport)
			s.mu.Unlock()
			s.wg.Go(func() {
				defer transport.Close()
				sc, channels, requests, err := ssh.NewServerConn(transport, s.config)
				if err != nil {
					return
				}
				defer sc.Close()
				s.wg.Go(func() {
					for req := range requests {
						_ = req.Reply(true, nil)
					}
				})
				for incoming := range channels {
					if incoming.ChannelType() != "session" {
						_ = incoming.Reject(ssh.UnknownChannelType, "unsupported")
						continue
					}
					if s.intercept != nil && s.intercept(incoming) {
						continue
					}
					s.mu.Lock()
					refuse := s.refuse
					s.mu.Unlock()
					if refuse {
						_ = incoming.Reject(ssh.ConnectionFailed, "open failed")
						continue
					}
					ch, reqs, err := incoming.Accept()
					if err == nil {
						s.wg.Go(func() { s.session(ch, reqs) })
					}
				}
			})
		}
	})
	t.Cleanup(func() { ln.Close(); s.drop(); s.wg.Wait() })
	return s
}

func (s *reconnectSSH) session(ch ssh.Channel, requests <-chan *ssh.Request) {
	defer ch.Close()
	for req := range requests {
		switch req.Type {
		case "pty-req":
			var p struct {
				Term                         string
				Columns, Rows, Width, Height uint32
				Modes                        string
			}
			if ssh.Unmarshal(req.Payload, &p) == nil {
				s.mu.Lock()
				s.sizes = append(s.sizes, fmt.Sprintf("%dx%d", p.Columns, p.Rows))
				s.mu.Unlock()
			}
			_ = req.Reply(true, nil)
		case "window-change":
			_ = req.Reply(true, nil)
		case "exec", "shell":
			command := ""
			if req.Type == "exec" {
				var p struct{ Command string }
				if ssh.Unmarshal(req.Payload, &p) != nil {
					_ = req.Reply(false, nil)
					continue
				}
				command = p.Command
			}
			s.mu.Lock()
			s.commands = append(s.commands, command)
			missing := s.missing != "" && strings.Contains(command, " attach-session -t "+shellQuote("="+s.missing))
			list := strings.Contains(command, " list-sessions ")
			running, listExit, listDrop := strings.Join(s.running, "\n"), s.listExit, s.listDrop
			s.mu.Unlock()
			_ = req.Reply(true, nil)
			if list {
				if !listDrop {
					_, _ = io.WriteString(ch, running+"\n")
					_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{listExit}))
				}
				return
			}
			if missing {
				_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{1}))
				return
			}
		default:
			// Channel A's SFTP setup fails promptly and posts its real
			// unavailable callback; it is still attempted on every connection.
			_ = req.Reply(false, nil)
		}
	}
}

func (s *reconnectSSH) dial(ctx context.Context) (*ssh.Client, error) {
	transport, err := (&net.Dialer{}).DialContext(ctx, "tcp", s.listener.Addr().String())
	if err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { transport.Close() })
	defer stop()
	cc, channels, requests, err := ssh.NewClientConn(transport, s.listener.Addr().String(), &ssh.ClientConfig{
		User: "fixture", HostKeyCallback: ssh.InsecureIgnoreHostKey(),
	})
	if err != nil {
		transport.Close()
		return nil, err
	}
	return ssh.NewClient(cc, channels, requests), nil
}

func (s *reconnectSSH) drop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.conns {
		_ = c.Close()
	}
	s.conns = nil
}

func (s *reconnectSSH) sent() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.commands...)
}

type reconnectHarness struct {
	a      *App
	p      *fakePlatform
	timers []*fakeTimer
	terms  chan terminal.Options
	deploy atomic.Int32
	serve  atomic.Int32
	peers  chan *proto.Conn
	noTmux atomic.Bool
	// Set before the connection whose serve they change, if at all.
	snap     *proto.TmuxSnapshot // tmux.subscribe's answer, if not the default
	tmuxGate chan struct{}       // tmux.subscribe answers once it is closed
}

func newReconnectApp(t *testing.T, dial func(context.Context) (*ssh.Client, error)) *reconnectHarness {
	t.Helper()
	h := &reconnectHarness{p: &fakePlatform{}, terms: make(chan terminal.Options, 20), peers: make(chan *proto.Conn, 20)}
	h.a = New(Options{Host: "fixture", Session: "one", Platform: h.p, Dial: dial, SetupExec: idleSetupExec,
		Deploy: func(context.Context, *ssh.Client, func(deploy.Progress)) (deploy.Result, error) {
			h.deploy.Add(1)
			return deploy.Result{Version: "fixture", Path: "/helper"}, nil
		},
		ServeDial: func(context.Context) (io.ReadWriteCloser, error) {
			h.serve.Add(1)
			client, server := net.Pipe()
			peer := proto.NewConn(server, proto.ConnOptions{First: proto.MethodHello, Handler: func(_ context.Context, req *proto.Request) (any, error) {
				switch req.Method {
				case proto.MethodHello:
					return proto.ServeHelloResult{Protocol: proto.Version, Home: "/home/u", Tmux: proto.Tool{Available: !h.noTmux.Load()}}, nil
				case proto.MethodTmuxSubscribe:
					if gate := h.tmuxGate; gate != nil {
						<-gate
					}
					if h.snap != nil {
						return *h.snap, nil
					}
					return proto.TmuxSnapshot{Sessions: []proto.TmuxSession{tmuxSession("one", "/home/u/project", 1)}}, nil
				case proto.MethodSessionsList:
					return proto.SessionsListResult{}, nil
				case proto.MethodPortsSubscribe:
					return proto.PortsSnapshot{}, nil
				}
				return nil, proto.Errorf(proto.CodeMethodNotFound, "unknown method")
			}})
			h.peers <- peer
			go peer.Run()
			return client, nil
		},
		NewTerminal: func(o terminal.Options) (*terminal.Terminal, error) {
			h.terms <- o
			term, err := terminal.New(o)
			if err != nil {
				t.Errorf("create terminal: %v", err)
			}
			return term, err
		},
	})
	h.a.after = func(d time.Duration, fn func()) func() {
		timer := &fakeTimer{d: d, fn: fn}
		h.timers = append(h.timers, timer)
		return func() { timer.stopped = true }
	}
	t.Cleanup(func() { h.a.Shutdown(); h.a.Teardown(time.Second); h.p.drain() })
	return h
}

func (h *reconnectHarness) ready(t *testing.T, old *connection, names ...string) {
	t.Helper()
	until(t, h.p.drain, func() bool {
		if h.a.m.Host.State != view.ConnConnected || h.a.current == nil || h.a.current == old || h.a.m.Helper.State != view.HelperReady || h.a.current.serveClient() == nil {
			return false
		}
		for _, name := range names {
			if tab := h.a.terminals[name]; tab == nil || tab.term == nil {
				return false
			}
		}
		return true
	})
}

func TestReconnectMountedTerminals(t *testing.T) {
	s := newReconnectSSH(t)
	h := newReconnectApp(t, s.dial)
	h.a.o.TmuxSocket = "/tmp/it's socket"
	h.a.Start()
	h.ready(t, nil, "one")
	h.a.openSession("two's")
	h.ready(t, nil, "one", "two's")
	old := h.a.current
	oldOne, oldTwo := h.a.terminals["one"], h.a.terminals["two's"]
	oldOptions := h.a.channelOptions(old)
	oneOptions, twoOptions := <-h.terms, <-h.terms
	// Queue a real serve snapshot while the old connection is live, then
	// deliver that same callback again after replacing the connection.
	until(t, h.p.drain, func() bool { return h.a.serverHome != "" })
	peer := <-h.peers
	if err := peer.Notify(proto.NotifyTmuxChanged, proto.TmuxSnapshot{Sessions: []proto.TmuxSession{tmuxSession("old-only", "/home/u/old", 0)}}); err != nil {
		t.Fatal(err)
	}
	var lateServe func()
	until(t, func() {
		h.p.mu.Lock()
		queue := h.p.queue
		h.p.queue = nil
		h.p.mu.Unlock()
		for _, fn := range queue {
			before := h.a.tmux
			fn()
			if h.a.tmux != before && h.a.tmux != nil && len(h.a.tmux.Sessions) == 1 && h.a.tmux.Sessions[0].Name == "old-only" {
				lateServe = fn
			}
		}
	}, func() bool { return lateServe != nil })
	mounted, shown := append([]string(nil), h.a.m.Mounted...), h.a.m.Shown
	s.drop()
	until(t, h.p.drain, func() bool { return h.a.m.Host.State == view.ConnReconnecting })
	if old.ctx.Err() == nil || h.a.m.ChannelA != view.ChanAPending || h.a.m.Helper != (view.Helper{}) || h.a.m.Host.Latency != 0 {
		t.Fatal("disconnect did not invalidate the old connection and model")
	}
	for _, g := range h.a.m.Groups {
		for _, row := range g.Sessions {
			if !row.Offline {
				t.Fatal("session stayed online")
			}
		}
	}
	// Exercise automatic retry; no RetryNow here.
	h.ready(t, old, "one", "two's")
	if !reflect.DeepEqual(h.a.m.Mounted, mounted) || h.a.m.Shown != shown {
		t.Fatal("reconnect changed mounted/shown sessions")
	}
	if h.a.terminals["one"].id != oldOne.id || h.a.terminals["two's"].id != oldTwo.id || h.a.terminals["one"] == oldOne {
		t.Fatal("terminal instances were not replaced with stable tab IDs")
	}
	h.a.mu.Lock()
	remaining := append([]*connection(nil), h.a.connections...)
	h.a.mu.Unlock()
	if len(remaining) != 1 || remaining[0] != h.a.current {
		t.Fatal("retired connection retained in connections")
	}
	commands := s.sent()
	want := []string{
		"tmux -u -S '/tmp/it'\\''s socket' new-session -A -s 'one' \\; set-option status off",
		"tmux -u -S '/tmp/it'\\''s socket' new-session -A -s 'two'\\''s' \\; set-option status off",
		"tmux -u -S '/tmp/it'\\''s socket' attach-session -t '=one' \\; set-option status off",
		"tmux -u -S '/tmp/it'\\''s socket' attach-session -t '=two'\\''s' \\; set-option status off",
	}
	if len(commands) != len(want) {
		t.Fatalf("PTY commands = %q", commands)
	}
	for _, cmd := range want {
		found := false
		for _, got := range commands {
			found = found || got == cmd
		}
		if !found {
			t.Fatalf("missing PTY command %q in %q", cmd, commands)
		}
	}
	until(t, h.p.drain, func() bool {
		return h.serve.Load() == 2 && h.a.tmux != nil && len(h.a.tmux.Sessions) == 1 && h.a.tmux.Sessions[0].Name == "one"
	})
	if h.deploy.Load() != 2 {
		t.Fatal("helper not checked on both connections")
	}
	snapshot := h.a.tmux
	activity := len(h.a.m.Activity)
	oldOptions.OnStatus(status("one", proto.StateRunning, proto.AgentClaude, "old"))
	oldOptions.OnEvent(chana.Event{Method: proto.MethodPreviewOpen, Preview: &chana.PreviewEvent{Title: "old"}})
	if _, err := oldOptions.Previewer.ShowPreview(context.Background(), chana.Preview{URL: "http://127.0.0.1:1234"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("retired channel A preview returned %T", err)
	}
	oneOptions.OnExit(0)
	twoOptions.OnTitle("old title")
	lateServe()
	h.p.drain()
	for _, timer := range append([]*fakeTimer(nil), h.timers...) {
		timer.fn() // also simulate canceled callbacks already queued on the UI
	}
	h.p.drain()
	if h.a.tmux != snapshot || len(h.a.statuses) != 0 || len(h.a.m.Activity) != activity || h.a.m.Ended["one"] || h.a.terminals["two's"].title != "" {
		t.Fatal("late old callbacks changed the new connection's state")
	}
}

func TestReconnectKilledSession(t *testing.T) {
	s := newReconnectSSH(t)
	h := newReconnectApp(t, s.dial)
	h.a.Start()
	h.ready(t, nil, "one")
	old := h.a.current
	s.drop()
	until(t, h.p.drain, func() bool { return h.a.m.Host.State == view.ConnReconnecting })
	s.mu.Lock()
	s.missing = "one"
	s.mu.Unlock()
	h.a.do(view.Action{Kind: view.DoRetryConnection})
	h.ready(t, old, "one")
	until(t, h.p.drain, func() bool {
		for _, timer := range h.timers {
			if timer.d == 2*time.Second {
				return true
			}
		}
		return false
	})
	if !h.a.live(h.a.current) || h.a.m.Ended["one"] {
		t.Fatal("attach exit bypassed the grace period or killed the connection")
	}
	for _, timer := range h.timers {
		if timer.d == 2*time.Second {
			timer.fn()
		}
	}
	if !h.a.m.Ended["one"] {
		t.Fatal("missing tmux session was not marked ended")
	}
}

// A session the server opens no more channels for has not ended (ADR-0015):
// its tab stays remembered, and asking again or reconnecting attaches it.
func TestTerminalNoSlot(t *testing.T) {
	s := newReconnectSSH(t)
	h := newReconnectApp(t, s.dial)
	var remembered []string
	h.a.o.TabsChanged = func(tabs localstate.Tabs) { remembered = slices.Clone(tabs.Sessions) }
	h.a.Start()
	h.ready(t, nil, "one")

	s.setRefuse(true)
	h.a.openSession("two")
	until(t, h.p.drain, func() bool { return h.a.m.NoSlot["two"] })
	if h.a.m.Ended["two"] || h.a.m.Shown != "two" || !slices.Contains(h.a.m.Mounted, "two") {
		t.Fatalf("refused tab: ended %v, shown %q, mounted %v", h.a.m.Ended["two"], h.a.m.Shown, h.a.m.Mounted)
	}
	if !h.a.live(h.a.current) || h.a.m.Host.State != view.ConnConnected {
		t.Fatalf("a refused channel took the connection down: %v", h.a.m.Host.State)
	}
	h.a.tabsReady = true
	h.a.syncTabMemory()
	if !slices.Contains(remembered, "two") {
		t.Fatalf("refused tab forgotten: %v", remembered)
	}

	// Asked again and still refused, it says so again.
	h.a.do(view.Action{Kind: view.DoOpenSession, Session: "two"})
	if h.a.m.NoSlot["two"] {
		t.Fatal("did not try again")
	}
	until(t, h.p.drain, func() bool { return h.a.m.NoSlot["two"] })

	s.setRefuse(false)
	h.a.do(view.Action{Kind: view.DoOpenSession, Session: "two"})
	h.ready(t, nil, "one", "two")
	if h.a.m.NoSlot["two"] || h.a.m.Ended["two"] {
		t.Fatalf("attached: no slot %v, ended %v", h.a.m.NoSlot["two"], h.a.m.Ended["two"])
	}

	// The next connection tries it by itself.
	s.setRefuse(true)
	h.a.openSession("three")
	until(t, h.p.drain, func() bool { return h.a.m.NoSlot["three"] })
	s.setRefuse(false)
	old := h.a.current
	s.drop()
	until(t, h.p.drain, func() bool { return h.a.m.Host.State == view.ConnReconnecting })
	h.a.do(view.Action{Kind: view.DoRetryConnection})
	h.ready(t, old, "one", "two", "three")
	if h.a.m.NoSlot["three"] || h.a.m.Ended["three"] {
		t.Fatalf("reconnected: no slot %v, ended %v", h.a.m.NoSlot["three"], h.a.m.Ended["three"])
	}
}

func TestTerminalFailedReasons(t *testing.T) {
	for _, tc := range []struct {
		name          string
		err           error
		lost          bool
		ended, noSlot bool
	}{
		{name: "refused", err: fmt.Errorf("open session: %w", &ssh.OpenChannelError{Reason: ssh.ConnectionFailed, Message: "open failed"}), noSlot: true},
		{name: "policy", err: &ssh.OpenChannelError{Reason: ssh.Prohibited}, ended: true},
		{name: "other", err: errors.New("EOF"), ended: true},
		{name: "refused as the connection went", err: &ssh.OpenChannelError{Reason: ssh.ConnectionFailed}, lost: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			c := &connection{ctx: ctx, cancel: cancel}
			tab := &terminalTab{id: "t_1"}
			h.a.current, h.a.terminals["one"] = c, tab
			if tc.lost {
				cancel()
			}
			h.a.terminalFailed(c, tab, tc.err)
			h.frame()
			if h.a.m.Ended["one"] != tc.ended || h.a.m.NoSlot["one"] != tc.noSlot {
				t.Fatalf("ended %v, no slot %v", h.a.m.Ended["one"], h.a.m.NoSlot["one"])
			}
		})
	}
}

func TestNoSlotFollowsItsTab(t *testing.T) {
	h := newHarness(t)
	h.a.m.NoSlot["one"] = true
	h.a.renameView("one", "two")
	if h.a.m.NoSlot["one"] || !h.a.m.NoSlot["two"] {
		t.Fatalf("after a rename: %v", h.a.m.NoSlot)
	}
	h.a.do(view.Action{Kind: view.DoDetach, Session: "two"})
	if h.a.m.NoSlot["two"] {
		t.Fatal("closing the tab left it")
	}
	h.a.m.NoSlot["three"] = true
	h.a.dropSession("three")
	if h.a.m.NoSlot["three"] {
		t.Fatal("the session going left it")
	}
	// A live session renamed onto a name whose session went: its terminal is
	// not hidden behind what the old tab said.
	for _, said := range []map[string]bool{h.a.m.NoSlot, h.a.m.Ended} {
		live := &terminalTab{id: "t_live"}
		h.a.terminals["live"], h.a.terminals["gone"] = live, &terminalTab{id: "t_gone"}
		said["gone"] = true
		h.a.renameView("live", "gone")
		if h.a.terminals["gone"] != live || said["gone"] {
			t.Fatalf("renamed over a tab: %v", said)
		}
		delete(h.a.terminals, "gone")
	}
	// With no terminal of its own, it leaves the tab there and what it says.
	h.a.terminals["kept"] = &terminalTab{id: "t_kept"}
	h.a.m.NoSlot["kept"] = true
	h.a.renameView("row", "kept")
	if !h.a.m.NoSlot["kept"] {
		t.Fatal("a rename with no terminal cleared the tab it did not replace")
	}
}

func TestReconnectCountdown(t *testing.T) {
	h := newReconnectApp(t, nil)
	now := time.Unix(1000, 0)
	h.a.now = func() time.Time { return now }
	h.a.onState(conn.State{Kind: conn.Connected})
	h.a.onState(conn.State{Kind: conn.Reconnecting, Attempts: 3, NextRetry: now.Add(2200 * time.Millisecond)})
	if h.a.m.Host.Attempt != 4 || h.a.m.Host.RetryIn != 3*time.Second {
		t.Fatal(h.a.m.Host)
	}
	first := h.timers[len(h.timers)-1]
	now = now.Add(time.Second)
	first.fn()
	if h.a.m.Host.RetryIn != 2*time.Second {
		t.Fatal("countdown did not decrement using injected time")
	}
	second := h.timers[len(h.timers)-1]
	h.a.onState(conn.State{Kind: conn.Reconnecting, Attempts: 4})
	if !second.stopped || h.a.m.Host.Attempt != 4 || h.a.m.Host.RetryIn != 0 {
		t.Fatal("dial did not cancel countdown")
	}
	count := len(h.timers)
	second.fn()
	if len(h.timers) != count || h.a.m.Host.RetryIn != 0 {
		t.Fatal("queued old tick restarted countdown")
	}
	for _, end := range []conn.Kind{conn.Connected, conn.Disconnected} {
		h.a.onState(conn.State{Kind: conn.Reconnecting, Attempts: 5, NextRetry: now.Add(3 * time.Second)})
		tick := h.timers[len(h.timers)-1]
		h.a.onState(conn.State{Kind: end})
		count = len(h.timers)
		tick.fn()
		if !tick.stopped || h.a.m.Host.Attempt != 0 || h.a.m.Host.RetryIn != 0 || len(h.timers) != count {
			t.Fatal("countdown continued outside reconnecting")
		}
	}
}

func TestReconnectRetryAfterInitialFailure(t *testing.T) {
	s := newReconnectSSH(t)
	var calls atomic.Int32
	h := newReconnectApp(t, func(ctx context.Context) (*ssh.Client, error) {
		if calls.Add(1) == 1 {
			return nil, &sshx.AuthenticationError{}
		}
		return s.dial(ctx)
	})
	h.a.Start()
	until(t, h.p.drain, func() bool { return h.a.m.Host.State == view.ConnDisconnected })
	if !h.a.m.Start {
		t.Fatal("initial failure left the start page")
	}
	h.a.do(view.Action{Kind: view.DoRetryConnection})
	h.ready(t, nil, "one")
	if calls.Load() != 2 || len(s.sent()) != 1 || !strings.Contains(s.sent()[0], " new-session -A -s 'one'") {
		t.Fatal("manual initial retry was treated as restoring mounted sessions")
	}
}

func TestReconnectAuthenticationStops(t *testing.T) {
	s := newReconnectSSH(t)
	var calls atomic.Int32
	h := newReconnectApp(t, func(ctx context.Context) (*ssh.Client, error) {
		if calls.Add(1) == 1 {
			return s.dial(ctx)
		}
		return nil, &sshx.AuthenticationError{Err: errors.New("sensitive sentinel")}
	})
	h.a.Start()
	h.ready(t, nil, "one")
	s.drop()
	until(t, h.p.drain, func() bool { return h.a.m.Host.State == view.ConnReconnecting })
	h.a.do(view.Action{Kind: view.DoRetryConnection})
	until(t, h.p.drain, func() bool { return h.a.m.Host.State == view.ConnDisconnected })
	if calls.Load() != 2 || h.a.m.Host.Problem != view.ProblemAuth || h.a.m.Host.Attempt != 0 || h.a.m.Host.RetryIn != 0 {
		t.Fatal("reconnect auth failure did not stop with ProblemAuth")
	}
	for _, reason := range []conn.Reason{conn.GaveUp, conn.AutoDisabled} {
		h.a.onState(conn.State{Kind: conn.Disconnected, Reason: reason, Err: &sshx.AuthenticationError{}})
		if h.a.m.Host.Problem != view.ProblemNone {
			t.Fatal("gave up/disabled showed an authentication problem")
		}
	}
}

func TestReconnectTeardownWhileWaiting(t *testing.T) {
	s := newReconnectSSH(t)
	h := newReconnectApp(t, s.dial)
	h.a.Start()
	h.ready(t, nil, "one")
	s.drop()
	until(t, h.p.drain, func() bool { return h.a.m.Host.State == view.ConnReconnecting && h.a.m.Host.RetryIn > 0 })
	h.a.Shutdown()
	start := time.Now()
	h.a.Teardown(500 * time.Millisecond)
	if time.Since(start) > time.Second {
		t.Fatal("teardown exceeded its bound")
	}
	select {
	case <-h.a.teardownDone:
	default:
		t.Fatal("teardown only timed out instead of finishing")
	}
	select {
	case <-h.a.manager.Done():
	default:
		t.Fatal("retry manager still running")
	}
}

func TestReconnectDialUsesHopTimeout(t *testing.T) {
	if sshx.Retryable(context.DeadlineExceeded) {
		t.Fatal("assumption changed: caller deadline is now retryable")
	}
	s := newReconnectSSH(t)
	var calls atomic.Int32
	var deadline atomic.Bool
	h := newReconnectApp(t, func(ctx context.Context) (*ssh.Client, error) {
		if _, ok := ctx.Deadline(); ok {
			deadline.Store(true)
		}
		if calls.Add(1) == 2 {
			return nil, &sshx.ConnectError{Timeout: true, Err: context.DeadlineExceeded}
		}
		return s.dial(ctx)
	})
	h.a.Start()
	h.ready(t, nil, "one")
	old := h.a.current
	s.drop()
	until(t, h.p.drain, func() bool { return h.a.m.Host.State == view.ConnReconnecting })
	h.a.do(view.Action{Kind: view.DoRetryConnection})
	until(t, h.p.drain, func() bool { return calls.Load() == 2 && h.a.m.Host.Attempt == 2 && h.a.m.Host.RetryIn > 0 })
	// A hop timeout schedules another dial, rather than stop(Failure).
	h.a.do(view.Action{Kind: view.DoRetryConnection})
	h.ready(t, old, "one")
	if calls.Load() != 3 || deadline.Load() {
		t.Fatal("app imposed a whole-dial deadline or did not retry a hop timeout")
	}
}

func TestReconnectPlainShell(t *testing.T) {
	s := newReconnectSSH(t)
	h := newReconnectApp(t, s.dial)
	h.noTmux.Store(true)
	h.a.plainShell = true
	logs := make(chan struct{}, 5)
	h.a.o.Logf = func(format string, _ ...any) {
		if format == "connection restored; reopening login shells" {
			logs <- struct{}{}
		}
	}
	h.a.Start()
	h.ready(t, nil, "one")
	old := h.a.current
	s.drop()
	until(t, h.p.drain, func() bool { return h.a.m.Host.State == view.ConnReconnecting })
	h.a.do(view.Action{Kind: view.DoRetryConnection})
	h.ready(t, old, "one")
	if got := s.sent(); !reflect.DeepEqual(got, []string{"", ""}) {
		t.Fatalf("shell mode ran commands %q", got)
	}
	if len(logs) != 1 {
		t.Fatal("shell restoration did not log exactly once")
	}
}

func TestReconnectDoesNotReopenDefault(t *testing.T) {
	s := newReconnectSSH(t)
	h := newReconnectApp(t, s.dial)
	h.a.Start()
	h.ready(t, nil, "one")
	h.a.openSession("other")
	h.ready(t, nil, "other")
	h.a.m.Mounted = []string{"other"} // the view removes the tab before DoDetach
	h.a.do(view.Action{Kind: view.DoDetach, Session: "one"})
	old := h.a.current
	s.drop()
	until(t, h.p.drain, func() bool { return h.a.m.Host.State == view.ConnReconnecting })
	h.a.do(view.Action{Kind: view.DoRetryConnection})
	h.ready(t, old, "other")
	if len(s.sent()) != 3 || h.a.terminals["one"] != nil || !reflect.DeepEqual(h.a.m.Mounted, []string{"other"}) {
		t.Fatal("reconnect reopened the detached default session")
	}
}

func TestReconnectTerminalProblems(t *testing.T) {
	h := newReconnectApp(t, nil)
	h.a.onState(conn.State{Kind: conn.Connected})
	for _, tc := range []struct {
		err  error
		want view.ConnProblem
	}{
		{&sshx.UnknownHostError{}, view.ProblemHostKey},
		{&sshx.HostKeyMismatchError{}, view.ProblemHostKeyChanged},
		{&sshx.PassphraseError{Canceled: true}, view.ProblemPassphrase},
		{&sshx.NoIdentityError{}, view.ProblemNoIdentity},
	} {
		h.a.onState(conn.State{Kind: conn.Disconnected, Reason: conn.Failure, Err: tc.err})
		if h.a.m.Host.Problem != tc.want {
			t.Fatalf("%T classified as %v", tc.err, h.a.m.Host.Problem)
		}
	}
	// With no manager (before Start), the action is harmless too.
	h.a.do(view.Action{Kind: view.DoRetryConnection})
}

func TestReconnectBeforeUIAttach(t *testing.T) {
	s := newReconnectSSH(t)
	h := newReconnectApp(t, s.dial)
	h.a.Start()
	var old *connection
	// Hold all UI posts until a successful SSH connection has already died.
	until(t, func() {}, func() bool {
		h.a.mu.Lock()
		defer h.a.mu.Unlock()
		if len(h.a.connections) == 0 {
			return false
		}
		old = h.a.connections[0]
		return true
	})
	s.drop()
	until(t, func() {}, func() bool { return old.ctx.Err() != nil })
	until(t, h.p.drain, func() bool { return h.a.m.Host.State == view.ConnReconnecting })
	h.a.do(view.Action{Kind: view.DoRetryConnection})
	h.ready(t, old, "one")
	h.a.mu.Lock()
	remaining := append([]*connection(nil), h.a.connections...)
	h.a.mu.Unlock()
	if len(remaining) != 1 || remaining[0] != h.a.current || h.deploy.Load() != 1 {
		t.Fatal("connection lost before UI attach was retained or initialized late")
	}
}

// TestReconnectRestoresAfterHelper checks ADR-0005's order: a
// reconnection's tabs reopen once the helper is checked, whose own SSH
// sessions they could otherwise crowd out, or after restoreFallback if the
// check stalls; and only once.
func TestReconnectRestoresAfterHelper(t *testing.T) {
	s := newReconnectSSH(t)
	h := newReconnectApp(t, s.dial)
	h.a.Start()
	h.ready(t, nil, "one")
	old, oldOne := h.a.current, h.a.terminals["one"]
	gate := make(chan struct{})
	release := sync.OnceFunc(func() { close(gate) })
	t.Cleanup(release)
	h.a.o.Deploy = func(ctx context.Context, _ *ssh.Client, _ func(deploy.Progress)) (deploy.Result, error) {
		h.deploy.Add(1)
		select {
		case <-gate:
			return deploy.Result{Version: "fixture", Path: "/helper"}, nil
		case <-ctx.Done():
			return deploy.Result{}, ctx.Err()
		}
	}
	s.drop()
	until(t, h.p.drain, func() bool {
		return h.a.m.Host.State == view.ConnConnected && h.a.current != old && h.deploy.Load() == 2
	})
	var fallback *fakeTimer
	for _, timer := range h.timers {
		if timer.d == restoreFallback {
			fallback = timer
		}
	}
	if fallback == nil || h.a.terminals["one"] != oldOne || len(s.sent()) != 1 {
		t.Fatalf("tabs reopened before the helper's check: PTY commands %q", s.sent())
	}
	fallback.fn()
	until(t, h.p.drain, func() bool {
		tab := h.a.terminals["one"]
		return tab.connection == h.a.current && tab.term != nil
	})
	release()
	until(t, h.p.drain, func() bool { return h.a.m.Helper.State == view.HelperReady })
	if got := s.sent(); len(got) != 2 || !strings.Contains(got[1], "attach-session -t '=one'") {
		t.Fatalf("PTY commands = %q", got)
	}
}

// TestReconnectOpensOfflineSessions checks that sessions opened while the
// connection is down open on the next one, whether the view mounted them
// first (a click on a row) or openSession did, and that an ended tab is
// not attached again.
func TestReconnectOpensOfflineSessions(t *testing.T) {
	s := newReconnectSSH(t)
	var dials atomic.Int32
	gate := make(chan struct{})
	release := sync.OnceFunc(func() { close(gate) })
	t.Cleanup(release)
	h := newReconnectApp(t, func(ctx context.Context) (*ssh.Client, error) {
		if dials.Add(1) > 1 {
			select {
			case <-gate:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		return s.dial(ctx)
	})
	h.a.Start()
	h.ready(t, nil, "one")
	h.a.openSession("gone")
	h.ready(t, nil, "one", "gone")
	h.a.m.Ended["gone"] = true
	old := h.a.current
	s.drop()
	until(t, h.p.drain, func() bool { return h.a.m.Host.State == view.ConnReconnecting })
	h.a.m.Mounted = append(h.a.m.Mounted, "two") // the view mounts a clicked row first
	h.a.m.Shown = "two"
	h.a.do(view.Action{Kind: view.DoOpenSession, Session: "two"})
	h.a.do(view.Action{Kind: view.DoOpenSession, Session: "three"})
	if !reflect.DeepEqual(h.a.m.Mounted, []string{"one", "gone", "two", "three"}) || h.a.m.Shown != "three" {
		t.Fatalf("mounted %q, shown %q", h.a.m.Mounted, h.a.m.Shown)
	}
	release()
	h.ready(t, old, "one", "two", "three")
	want := []string{
		"tmux -u new-session -A -s 'one' \\; set-option status off",
		"tmux -u new-session -A -s 'gone' \\; set-option status off",
		"tmux -u attach-session -t '=one' \\; set-option status off",
		"tmux -u new-session -A -s 'two' \\; set-option status off",
		"tmux -u new-session -A -s 'three' \\; set-option status off",
	}
	got := s.sent()
	slices.Sort(got)
	slices.Sort(want)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("PTY commands = %q", got)
	}
	if !h.a.m.Ended["gone"] || h.a.terminals["gone"].connection != old {
		t.Fatal("the ended tab was attached again")
	}
}

// TestReconnectStaleRoutes checks that channel A does not route by the
// replaced connection's tmux snapshot, whose pane IDs a restarted tmux may
// have reused, until the new connection's first one arrives.
func TestReconnectStaleRoutes(t *testing.T) {
	s := newReconnectSSH(t)
	h := newReconnectApp(t, s.dial)
	h.snap = &proto.TmuxSnapshot{Sessions: []proto.TmuxSession{
		tmuxSession("one", "/home/u/project", 1, window(true, proto.TmuxPane{ID: "%1"})),
		tmuxSession("two", "/home/u/project", 0, window(true, proto.TmuxPane{ID: "%2"})),
	}}
	h.a.Start()
	h.ready(t, nil, "one")
	pane := proto.Origin{Tmux: &proto.TmuxOrigin{Pane: "%2"}}
	routed := func() bool { i := h.a.session(pane); return i != nil && i.Name == "two" }
	until(t, h.p.drain, routed)
	old := h.a.current
	gate := make(chan struct{})
	release := sync.OnceFunc(func() { close(gate) })
	t.Cleanup(release)
	h.tmuxGate = gate
	s.drop()
	h.ready(t, old, "one")
	h.a.AfterFrame()
	if routed() {
		t.Fatal("channel A routed by the replaced connection's snapshot")
	}
	release()
	until(t, h.p.drain, routed)
}

// TestReconnectKeepsTerminalSize checks that a reconnection's tabs attach at
// the size the pane lays them out at, not a default one: a tab hidden at
// the time would otherwise resize its tmux window until it is shown.
func TestReconnectKeepsTerminalSize(t *testing.T) {
	s := newReconnectSSH(t)
	h := newReconnectApp(t, s.dial)
	h.a.Start()
	h.ready(t, nil, "one")
	h.a.m.TermSize.Cols, h.a.m.TermSize.Rows = 79, 41 // what the view laid out
	h.a.openSession("two")
	h.ready(t, nil, "one", "two")
	old := h.a.current
	s.drop()
	h.ready(t, old, "one", "two")
	s.mu.Lock()
	sizes := append([]string(nil), s.sizes...)
	s.mu.Unlock()
	if want := []string{"120x36", "79x41", "79x41", "79x41"}; !reflect.DeepEqual(sizes, want) {
		t.Fatalf("PTY sizes = %q, want %q", sizes, want)
	}
}
