package app

import (
	"context"
	"io"
	"net"
	"reflect"
	"sync"
	"testing"

	"golang.org/x/crypto/ssh"

	"phroura/internal/deploy"
	"phroura/internal/proto"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/view"
)

// fakeServe is channel B's serve: hello with tmux, a fixed snapshot, and
// the tmux.newSession params it was sent.
type fakeServe struct {
	snapshot          proto.TmuxSnapshot
	noTmux            bool
	mu                sync.Mutex
	created           []proto.TmuxNewSessionParams
	killed            []string
	renamed           []proto.TmuxRenameParams
	sessions          []proto.AgentSession
	listed            []proto.SessionsListParams
	ports             []proto.Port
	servers           []*proto.Conn
	portSubscriptions int
	launches          []proto.LaunchSetParams
	launchGate        <-chan struct{}
	launchError       error
	extra             proto.Handler

	secrets                          []proto.SecretMetadata
	secretLists                      int
	secretDeletes                    []proto.SecretDeleteParams
	secretListFail, secretDeleteFail bool
	secretGate                       <-chan struct{}
}

func (f *fakeServe) dial(context.Context) (io.ReadWriteCloser, error) {
	client, server := net.Pipe()
	conn := proto.NewConn(server, proto.ConnOptions{First: proto.MethodHello,
		Handler: func(ctx context.Context, req *proto.Request) (any, error) {
			switch req.Method {
			case proto.MethodHello:
				return proto.ServeHelloResult{Protocol: proto.Version, Home: "/home/u", Tmux: proto.Tool{Available: !f.noTmux}}, nil
			case proto.MethodTmuxSubscribe:
				return f.snapshot, nil
			case proto.MethodLaunchSet:
				var p proto.LaunchSetParams
				if err := req.Decode(&p); err != nil {
					return nil, err
				}
				f.mu.Lock()
				f.launches = append(f.launches, p)
				gate, err := f.launchGate, f.launchError
				f.mu.Unlock()
				if gate != nil {
					select {
					case <-gate:
					case <-ctx.Done():
						return nil, ctx.Err()
					}
				}
				return proto.LaunchSetResult{Changed: true}, err
			case proto.MethodPortsSubscribe:
				f.mu.Lock()
				defer f.mu.Unlock()
				f.portSubscriptions++
				return proto.PortsSnapshot{Ports: append([]proto.Port{}, f.ports...)}, nil
			case proto.MethodTmuxNewSession:
				var p proto.TmuxNewSessionParams
				if err := req.Decode(&p); err != nil {
					return nil, err
				}
				f.mu.Lock()
				f.created = append(f.created, p)
				f.mu.Unlock()
				return proto.TmuxNewSessionResult{Name: p.Name}, nil
			case proto.MethodTmuxKillSession:
				var p proto.TmuxKillSessionParams
				if err := req.Decode(&p); err != nil {
					return nil, err
				}
				f.mu.Lock()
				defer f.mu.Unlock()
				f.killed = append(f.killed, p.Name)
				return nil, nil
			case proto.MethodTmuxRename:
				var p proto.TmuxRenameParams
				if err := req.Decode(&p); err != nil {
					return nil, err
				}
				f.mu.Lock()
				defer f.mu.Unlock()
				f.renamed = append(f.renamed, p)
				return proto.TmuxRenameResult{Name: p.NewName}, nil
			case proto.MethodSecretList:
				f.mu.Lock()
				f.secretLists++
				metadata := append([]proto.SecretMetadata(nil), f.secrets...)
				fail, gate := f.secretListFail, f.secretGate
				f.mu.Unlock()
				if gate != nil {
					select {
					case <-gate:
					case <-ctx.Done():
						return nil, ctx.Err()
					}
				}
				if fail {
					return nil, proto.Errorf(proto.CodeInternalError, "METADATA_NAME private-why")
				}
				return proto.SecretListResult{Secrets: metadata}, nil
			case proto.MethodSecretDelete:
				var p proto.SecretDeleteParams
				if err := req.Decode(&p); err != nil {
					return nil, err
				}
				f.mu.Lock()
				defer f.mu.Unlock()
				f.secretDeletes = append(f.secretDeletes, p)
				if f.secretDeleteFail {
					return nil, proto.Errorf(proto.CodeInternalError, "METADATA_NAME private-why")
				}
				kept := f.secrets[:0]
				deleted := 0
				for _, s := range f.secrets {
					if s.Scope == p.Scope && (p.Name == "" || s.Name == p.Name) {
						deleted++
					} else {
						kept = append(kept, s)
					}
				}
				f.secrets = kept
				return proto.SecretDeleteResult{Deleted: deleted}, nil
			case proto.MethodSessionsList:
				var p proto.SessionsListParams
				if err := req.Decode(&p); err != nil {
					return nil, err
				}
				f.mu.Lock()
				defer f.mu.Unlock()
				f.listed = append(f.listed, p)
				return proto.SessionsListResult{Sessions: f.sessions}, nil
			}
			if f.extra != nil {
				return f.extra(ctx, req)
			}
			return nil, proto.Errorf(proto.CodeMethodNotFound, "unknown method")
		}})
	f.mu.Lock()
	f.servers = append(f.servers, conn)
	f.mu.Unlock()
	go conn.Run()
	return client, nil
}

func (f *fakeServe) calls() (killed []string, renamed []proto.TmuxRenameParams) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.killed...), append([]proto.TmuxRenameParams(nil), f.renamed...)
}

func (f *fakeServe) sent() []proto.TmuxNewSessionParams {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]proto.TmuxNewSessionParams(nil), f.created...)
}

// TestServeSessions checks channel B in the app: serve starts once the
// helper is ready (protocol §1), its snapshot fills the left column, and a
// project's one-click button makes ph-<project>-<n> in its directory,
// typing the agent's launch command, the user's where they set one
// (DESIGN §9.13, ADR-0006).
func TestServeSessions(t *testing.T) {
	f := &fakeServe{snapshot: proto.TmuxSnapshot{Sessions: []proto.TmuxSession{
		tmuxSession("ph-web-1", "/home/u/web", 0, window(true, pane("%1", "zsh", "", true))),
	}}}
	a, p, c := deployApp(t, func(context.Context, *ssh.Client, func(deploy.Progress)) (deploy.Result, error) {
		return deploy.Result{Version: "v", Path: "/home/u/.phroura/bin/phroura"}, nil
	})
	a.o.ServeDial = f.dial
	a.m.Host.State = view.ConnConnected
	a.holdList()
	a.deployHelper(c)
	until(t, p.drain, func() bool { return a.hasRow("ph-web-1") && !a.m.ListHeld })
	if g := a.m.Groups; len(g) != 1 || g[0].Project != "web" || g[0].Dir != "/home/u/web" ||
		g[0].Sessions[0].Icon != icons.SquareTerminal || g[0].Sessions[0].Offline {
		t.Fatalf("groups %+v", g)
	}

	a.do(view.Action{Kind: view.DoNewSession, Project: "web", Dir: "/home/u/web", Agent: proto.AgentCodex})
	until(t, p.drain, func() bool { return len(f.sent()) == 1 && a.hasRow("ph-web-2") })
	want := proto.TmuxNewSessionParams{Name: "ph-web-2", CWD: "/home/u/web", Input: "codex --no-daemon", Options: map[string]string{"status": "off"}}
	if got := f.sent()[0]; !reflect.DeepEqual(got, want) {
		t.Errorf("sent %+v, want %+v", got, want)
	}
	if dir := a.sessionDir("ph-web-2"); dir != "/home/u/web" {
		t.Errorf("ph-web-2 shows in %q, not its project's group", dir)
	}

	// The user's launch command; the name skips the one being made.
	a.m.Settings.Agents[0].Command = "command claude --model x"
	a.do(view.Action{Kind: view.DoNewSession, Project: "web", Dir: "/home/u/web", Agent: proto.AgentClaude})
	until(t, p.drain, func() bool { return len(f.sent()) == 2 && a.hasRow("ph-web-3") })
	if got := f.sent()[1]; got.Name != "ph-web-3" || got.Input != "command claude --model x" {
		t.Errorf("sent %+v, want ph-web-3 typing the user's command", got)
	}
	// A snapshot that does not tell of them yet keeps the rows.
	a.applyTmux(f.snapshot)
	if !a.hasRow("ph-web-2") || !a.hasRow("ph-web-3") {
		t.Errorf("sessions being made went with an older snapshot: %+v", a.m.Groups)
	}

	// Once a terminal is laid out, a new session opens at its size.
	a.m.TermSize.Cols, a.m.TermSize.Rows = 123, 45
	a.do(view.Action{Kind: view.DoNewSession, Project: "web", Dir: "/home/u/web", Agent: proto.AgentClaude})
	until(t, p.drain, func() bool { return len(f.sent()) == 3 })
	if got := f.sent()[2]; got.Cols != 123 || got.Rows != 45 {
		t.Errorf("sent size %dx%d, want 123x45", got.Cols, got.Rows)
	}
}

// serveApp is an app whose helper is ready and whose channel B is f,
// with its first snapshot shown.
func serveApp(t *testing.T, f *fakeServe) (*App, *fakePlatform) {
	t.Helper()
	return serveAppLogged(t, f, nil)
}

// serveAppLogged is serveApp logging to logf from the start: its workers log
// as soon as they run, so that a test cannot set logf after it returns.
func serveAppLogged(t *testing.T, f *fakeServe, logf func(string, ...any)) (*App, *fakePlatform) {
	t.Helper()
	a, p, c := deployApp(t, func(context.Context, *ssh.Client, func(deploy.Progress)) (deploy.Result, error) {
		return deploy.Result{Version: "v", Path: "/home/u/.phroura/bin/phroura"}, nil
	})
	a.o.Logf = logf
	a.o.ServeDial = f.dial
	a.m.Host.State = view.ConnConnected
	a.holdList()
	a.deployHelper(c)
	return a, p
}

// TestServeRenameAndClose checks renaming and closing from a session's
// menu (DESIGN §9.13): the server's session is renamed and its tab, row
// and right island follow; a closed session leaves the window, and the
// next tab shows.
func TestServeRenameAndClose(t *testing.T) {
	f := &fakeServe{snapshot: proto.TmuxSnapshot{Sessions: []proto.TmuxSession{
		tmuxSession("ph-web-1", "/home/u/web", 1, window(true, pane("%1", "zsh", "", true))),
		tmuxSession("ph-web-2", "/home/u/web", 1, window(true, pane("%2", "zsh", "", true))),
	}}}
	a, p := serveApp(t, f)
	until(t, p.drain, func() bool { return a.hasRow("ph-web-1") && a.tmuxAvailable })
	// As if both were attached: unit tests have no SSH client for a PTY.
	one := &terminalTab{id: "t_1"}
	a.terminals["ph-web-1"], a.terminals["ph-web-2"] = one, &terminalTab{id: "t_2"}
	a.m.Mounted, a.m.Shown = []string{"ph-web-1", "ph-web-2"}, "ph-web-1"
	a.AfterFrame()
	a.m.Right.Tabs = []view.RightTab{{ID: "p_1", Kind: view.TabPreview}}

	a.do(view.Action{Kind: view.DoRenameSession, Session: "ph-web-1", Name: "web-login"})
	until(t, p.drain, func() bool { return a.terminals["web-login"] == one })
	if _, renamed := f.calls(); len(renamed) != 1 || renamed[0] != (proto.TmuxRenameParams{Name: "ph-web-1", NewName: "web-login"}) {
		t.Errorf("renamed %+v", renamed)
	}
	if a.m.Shown != "web-login" || a.m.Mounted[0] != "web-login" || !a.hasRow("web-login") || a.hasRow("ph-web-1") ||
		a.rightSession != "web-login" || len(a.m.Right.Tabs) != 1 || a.tabName(one) != "web-login" {
		t.Fatalf("after the rename: shown %q, mounted %v, right %q %v", a.m.Shown, a.m.Mounted, a.rightSession, a.m.Right.Tabs)
	}
	// A name taken, or the same, is not sent.
	a.do(view.Action{Kind: view.DoRenameSession, Session: "web-login", Name: "ph-web-2"})
	a.do(view.Action{Kind: view.DoRenameSession, Session: "web-login", Name: "bad name"})
	p.drain()

	a.do(view.Action{Kind: view.DoCloseSession, Session: "web-login"})
	until(t, p.drain, func() bool { return !a.hasRow("web-login") })
	if killed, renamed := f.calls(); len(killed) != 1 || killed[0] != "web-login" || len(renamed) != 1 {
		t.Errorf("killed %v, renamed %v", killed, renamed)
	}
	if a.m.Shown != "ph-web-2" || len(a.m.Mounted) != 1 || a.terminals["web-login"] != nil {
		t.Errorf("after the close: shown %q, mounted %v", a.m.Shown, a.m.Mounted)
	}
}

// TestServeShellSession checks the new-session popover's shell alone, in a
// directory of no project.
func TestServeShellSession(t *testing.T) {
	f := &fakeServe{snapshot: proto.TmuxSnapshot{Sessions: []proto.TmuxSession{
		tmuxSession("ph-web-1", "/home/u/web", 0, window(true, pane("%1", "zsh", "", true))),
	}}}
	a, p := serveApp(t, f)
	until(t, p.drain, func() bool { return a.hasRow("ph-web-1") && a.tmuxAvailable })
	a.do(view.Action{Kind: view.DoNewSession, Project: "scratch", Dir: "~/scratch"})
	until(t, p.drain, func() bool { return a.hasRow("ph-scratch-1") })
	want := []proto.TmuxNewSessionParams{{Name: "ph-scratch-1", CWD: "/home/u/scratch", Options: map[string]string{"status": "off"}}}
	if got := f.sent(); !reflect.DeepEqual(got, want) {
		t.Errorf("sent %+v, want %+v", got, want)
	}
}

// TestServeNoTmux checks a server without tmux (DESIGN §9.13): the view
// says so, and terminals open the login shell.
func TestServeNoTmux(t *testing.T) {
	f := &fakeServe{noTmux: true}
	a, p := serveApp(t, f)
	until(t, p.drain, func() bool { return a.m.NoTmux })
	if !a.plainShell || a.tmuxAvailable {
		t.Errorf("plain shell %v, tmux %v", a.plainShell, a.tmuxAvailable)
	}
	a.do(view.Action{Kind: view.DoNewSession, Project: "web", Dir: "/home/u/web"})
	p.drain()
	if len(f.sent()) != 0 {
		t.Errorf("made a session without tmux: %+v", f.sent())
	}
}
