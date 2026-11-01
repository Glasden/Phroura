package app

import (
	"context"
	"io"
	"net"
	"reflect"
	"sync"
	"testing"

	"golang.org/x/crypto/ssh"

	"glaterm/internal/deploy"
	"glaterm/internal/proto"
	"glaterm/internal/ui/icons"
	"glaterm/internal/ui/view"
)

// fakeServe is channel B's serve: hello with tmux, a fixed snapshot, and
// the tmux.newSession params it was sent.
type fakeServe struct {
	snapshot proto.TmuxSnapshot
	mu       sync.Mutex
	created  []proto.TmuxNewSessionParams
}

func (f *fakeServe) dial(context.Context) (io.ReadWriteCloser, error) {
	client, server := net.Pipe()
	conn := proto.NewConn(server, proto.ConnOptions{First: proto.MethodHello,
		Handler: func(_ context.Context, req *proto.Request) (any, error) {
			switch req.Method {
			case proto.MethodHello:
				return proto.ServeHelloResult{Protocol: proto.Version, Home: "/home/u", Tmux: proto.Tool{Available: true}}, nil
			case proto.MethodTmuxSubscribe:
				return f.snapshot, nil
			case proto.MethodTmuxNewSession:
				var p proto.TmuxNewSessionParams
				if err := req.Decode(&p); err != nil {
					return nil, err
				}
				f.mu.Lock()
				f.created = append(f.created, p)
				f.mu.Unlock()
				return proto.TmuxNewSessionResult{Name: p.Name}, nil
			}
			return nil, proto.Errorf(proto.CodeMethodNotFound, "unknown method")
		}})
	go conn.Run()
	return client, nil
}

func (f *fakeServe) sent() []proto.TmuxNewSessionParams {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]proto.TmuxNewSessionParams(nil), f.created...)
}

// TestServeSessions checks channel B in the app: serve starts once the
// helper is ready (protocol §1), its snapshot fills the left column, and a
// project's one-click button makes gt-<project>-<n> in its directory,
// typing the agent's launch command, the user's where they set one
// (DESIGN §9.13, ADR-0006).
func TestServeSessions(t *testing.T) {
	f := &fakeServe{snapshot: proto.TmuxSnapshot{Sessions: []proto.TmuxSession{
		tmuxSession("gt-web-1", "/home/u/web", 0, window(true, pane("%1", "zsh", "", true))),
	}}}
	a, p, c := deployApp(t, func(context.Context, *ssh.Client, func(deploy.Progress)) (deploy.Result, error) {
		return deploy.Result{Version: "v", Path: "/home/u/.glaterm/bin/glaterm"}, nil
	})
	a.o.ServeDial = f.dial
	a.m.Host.State = view.ConnConnected
	a.deployHelper(c)
	until(t, p.drain, func() bool { return a.hasRow("gt-web-1") })
	if g := a.m.Groups; len(g) != 1 || g[0].Project != "web" || g[0].Dir != "/home/u/web" ||
		g[0].Sessions[0].Icon != icons.SquareTerminal || g[0].Sessions[0].Offline {
		t.Fatalf("groups %+v", g)
	}

	a.do(view.Action{Kind: view.DoNewSession, Project: "web", Dir: "/home/u/web", Agent: view.AgentCodex})
	until(t, p.drain, func() bool { return len(f.sent()) == 1 && a.hasRow("gt-web-2") })
	want := proto.TmuxNewSessionParams{Name: "gt-web-2", CWD: "/home/u/web", Input: "codex", Options: map[string]string{"status": "off"}}
	if got := f.sent()[0]; !reflect.DeepEqual(got, want) {
		t.Errorf("sent %+v, want %+v", got, want)
	}
	if _, dir := a.groupOf("gt-web-2"); dir != "/home/u/web" {
		t.Errorf("gt-web-2 shows in %q, not its project's group", dir)
	}

	// The user's launch command; the name skips the one being made.
	a.m.Settings.Agents[0].Command = "command claude --model x"
	a.do(view.Action{Kind: view.DoNewSession, Project: "web", Dir: "/home/u/web", Agent: view.AgentClaude})
	until(t, p.drain, func() bool { return len(f.sent()) == 2 && a.hasRow("gt-web-3") })
	if got := f.sent()[1]; got.Name != "gt-web-3" || got.Input != "command claude --model x" {
		t.Errorf("sent %+v, want gt-web-3 typing the user's command", got)
	}
	// A snapshot that does not tell of them yet keeps the rows.
	a.applyTmux(f.snapshot)
	if !a.hasRow("gt-web-2") || !a.hasRow("gt-web-3") {
		t.Errorf("sessions being made went with an older snapshot: %+v", a.m.Groups)
	}
}
