package helper

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path"
	"runtime"
	"strings"
	"testing"
	"time"

	"phroura/internal/proto"
	"phroura/internal/version"
)

type methodNotification struct {
	method string
	raw    json.RawMessage
}

type servePeer struct {
	notifications chan methodNotification
	logs          *lockedBuffer
	conn          *proto.Conn
	changes       chan proto.TmuxSnapshot
	exited        chan int
	ctx           context.Context
}

// newServePeer drives the actual CLI dispatcher over two protocol pipes.
func newServePeer(t *testing.T, env Env, args ...string) *servePeer {
	t.Helper()
	return newServePeerWithStderr(t, env, nil, args...)
}

func newServePeerWithStderr(t *testing.T, env Env, wrap func(io.Writer) io.Writer, args ...string) *servePeer {
	t.Helper()
	input, send := io.Pipe()
	receive, output := io.Pipe()
	env.Stdin = input
	if env.ShmRoot == "" {
		env.ShmRoot = t.TempDir()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	p := &servePeer{notifications: make(chan methodNotification, 128), logs: &lockedBuffer{}, changes: make(chan proto.TmuxSnapshot, 32), exited: make(chan int, 1), ctx: ctx}
	p.conn = proto.NewConn(stdioStream{receive, send}, proto.ConnOptions{OnNotify: func(method string, raw json.RawMessage) {
		select {
		case p.notifications <- methodNotification{method: method, raw: append(json.RawMessage(nil), raw...)}:
		default:
		}
		if method != proto.NotifyTmuxChanged {
			return
		}
		var snapshot proto.TmuxSnapshot
		if json.Unmarshal(raw, &snapshot) == nil {
			select {
			case p.changes <- snapshot:
			case <-ctx.Done():
			}
		}
	}})
	clientDone := make(chan struct{})
	go func() { p.conn.Run(); close(clientDone) }()
	logs := io.Writer(p.logs)
	if wrap != nil {
		logs = wrap(logs)
	}
	go func() { p.exited <- Run(env, append([]string{"serve", "--stdio"}, args...), output, logs) }()
	t.Cleanup(func() {
		p.conn.Close()
		select {
		case code := <-p.exited:
			if code != 0 {
				t.Errorf("serve exit = %d", code)
			}
		case <-time.After(6 * time.Second):
			t.Error("serve did not exit on EOF")
		}
		select {
		case <-clientDone:
		case <-time.After(time.Second):
			t.Error("client did not exit")
		}
		cancel()
	})
	return p
}

func (p *servePeer) call(method string, params, result any) error {
	return p.conn.Call(p.ctx, method, params, result)
}

func (p *servePeer) hello(t *testing.T) proto.ServeHelloResult {
	t.Helper()
	var result proto.ServeHelloResult
	if err := p.call(proto.MethodHello, proto.ServeHelloParams{Protocol: proto.Version, Terminal: "test"}, &result); err != nil {
		t.Fatal(err)
	}
	return result
}

func requireCode(t *testing.T, err error, code int) *proto.Error {
	t.Helper()
	e, ok := proto.AsError(err)
	if !ok || e.Code != code {
		t.Fatalf("error = %v, want code %d", err, code)
	}
	return e
}

func TestServeHelloAndDispatch(t *testing.T) {
	env := Env{
		Getenv:   mapEnv(map[string]string{"HOME": "/home/test", "USER": "fallback"}),
		Getuid:   func() int { return 12345 },
		Username: func() (string, error) { return "alice", nil },
		Hostname: func() (string, error) { return "dev-box", nil },
		LookPath: func(string) (string, error) { return "", exec.ErrNotFound },
	}
	p := newServePeer(t, env)
	got := p.hello(t)
	if got.Protocol != proto.Version || got.Helper != version.Version || got.User != "alice" || got.UID != 12345 || got.Home != "/home/test" || got.Hostname != "dev-box" || got.Arch != runtime.GOARCH || !strings.HasSuffix(got.ShmDir, "/phroura-12345") || got.Tmux.Available || got.Git.Available {
		t.Fatalf("hello = %+v", got)
	}
	b, _ := json.Marshal(got.Tmux)
	if string(b) != `{"available":false}` {
		t.Fatalf("unavailable tool = %s", b)
	}
	var sessions proto.SessionsListResult
	if err := p.call(proto.MethodSessionsList, proto.SessionsListParams{Roots: map[string][]string{"claude": {}, "codex": {}}}, &sessions); err != nil || sessions.Sessions == nil || len(sessions.Sessions) != 0 {
		t.Fatalf("sessions.list did not return an empty list: %v", err)
	}
	requireCode(t, p.call("unknown.method", nil, nil), proto.CodeMethodNotFound)
	// Missing optional tools degrade independently of request contents.
	requireCode(t, p.call(proto.MethodTmuxSubscribe, nil, nil), proto.CodeUnsupported)
	requireCode(t, p.call(proto.MethodTmuxNewSession, proto.TmuxNewSessionParams{Name: "ph-test-1", CWD: "/"}, nil), proto.CodeUnsupported)
	requireCode(t, p.call(proto.MethodTmuxKillSession, proto.TmuxKillSessionParams{Name: "external session"}, nil), proto.CodeUnsupported)
	requireCode(t, p.call(proto.MethodTmuxRename, proto.TmuxRenameParams{Name: "external session", NewName: "ph-test-1"}, nil), proto.CodeUnsupported)
	env.Username = func() (string, error) { return "", errors.New("unavailable") }
	p2 := newServePeer(t, env)
	if got := p2.hello(t); got.User != "fallback" {
		t.Fatalf("fallback user = %q", got.User)
	}
}

func TestServeHandshakeRejection(t *testing.T) {
	t.Run("protocol mismatch", func(t *testing.T) {
		p := newServePeer(t, Env{})
		e := requireCode(t, p.call(proto.MethodHello, proto.ServeHelloParams{Protocol: proto.Version + 1}, nil), proto.CodeProtocolMismatch)
		if e.Data["expected"] != float64(proto.Version) {
			t.Fatalf("expected = %v", e.Data)
		}
		select {
		case <-p.conn.Done():
		case <-time.After(time.Second):
			t.Fatal("refused hello did not close")
		}
	})
	t.Run("hello required", func(t *testing.T) {
		p := newServePeer(t, Env{})
		requireCode(t, p.call(proto.MethodTmuxSubscribe, nil, nil), proto.CodeUnauthorized)
		select {
		case <-p.conn.Done():
		case <-time.After(time.Second):
			t.Fatal("unauthorized connection did not close")
		}
	})
}

func TestServeInvalidParams(t *testing.T) {
	p := newServePeer(t, Env{})
	p.hello(t)
	tests := []struct {
		method string
		params any
	}{
		{proto.MethodTmuxSubscribe, map[string]any{"intervalMs": 499}},
		{proto.MethodTmuxSubscribe, map[string]any{"intervalMs": "500"}},
		{proto.MethodTmuxNewSession, nil},
		{proto.MethodTmuxNewSession, proto.TmuxNewSessionParams{Name: "bad.name", CWD: "/"}},
		{proto.MethodTmuxNewSession, proto.TmuxNewSessionParams{Name: "ok", CWD: "relative"}},
		{proto.MethodTmuxNewSession, proto.TmuxNewSessionParams{Name: "ok", CWD: "/", Input: "a\nb"}},
		{proto.MethodTmuxNewSession, proto.TmuxNewSessionParams{Name: "ok", CWD: "/", Command: []string{"sh"}, Input: "echo hi"}},
		{proto.MethodTmuxNewSession, proto.TmuxNewSessionParams{Name: "ok", CWD: "/", Env: map[string]string{"BAD=KEY": "sentinel-secret"}}},
		{proto.MethodTmuxNewSession, proto.TmuxNewSessionParams{Name: "ok", CWD: "/", Options: map[string]string{"-bad": "on"}}},
		{proto.MethodTmuxNewSession, proto.TmuxNewSessionParams{Name: "ok", CWD: "/", Cols: -1}},
		{proto.MethodTmuxNewSession, proto.TmuxNewSessionParams{Name: "ok", CWD: "/", Rows: proto.MaxTmuxWindowSize + 1}},
		{proto.MethodTmuxNewSession, map[string]any{"name": 1}},
		{proto.MethodTmuxKillSession, nil},
		{proto.MethodTmuxKillSession, proto.TmuxKillSessionParams{Name: "x\nx"}},
		{proto.MethodTmuxKillSession, proto.TmuxKillSessionParams{Name: "x\u0085"}},
		{proto.MethodTmuxKillSession, map[string]any{"name": true}},
	}
	for _, tt := range tests {
		requireCode(t, p.call(tt.method, tt.params, nil), proto.CodeInvalidParams)
	}
}

func TestServeFlagsAndEOF(t *testing.T) {
	for _, args := range [][]string{{"serve"}, {"serve", "--stdio=false"}, {"serve", "--stdio", "--unattended"}, {"serve", "--unattended", "extra"}, {"serve", "--stdio", "extra"}, {"serve", "--stdio", "--bad"}, {"serve", "--stdio", "--tmux-socket", ""}} {
		var out, logs bytes.Buffer
		if code := Run(Env{}, args, &out, &logs); code != proto.ExitUsage || out.Len() != 0 {
			t.Fatalf("%v: code=%d output=%q", args, code, out.String())
		}
	}
	if code := Run(Env{Stdin: strings.NewReader("")}, []string{"serve", "--stdio"}, io.Discard, io.Discard); code != 0 {
		t.Fatalf("EOF exit = %d", code)
	}
}

func TestToolVersions(t *testing.T) {
	for _, tt := range []struct{ output, prefix, want string }{
		{"tmux 3.4\n", "tmux ", "3.4"},
		{"tmux next-3.5\n", "tmux ", "next-3.5"},
		{"tmux 3.3a", "tmux ", "3.3a"},
		{"git version 2.43.0\n", "git version ", "2.43.0"},
		{"git version 2.39.3 (Apple Git-145)\n", "git version ", "2.39.3"},
		{"unexpected", "tmux ", ""},
		{"tmux ", "tmux ", ""},
	} {
		if got := parseToolVersion(tt.output, tt.prefix); got != tt.want {
			t.Errorf("%q: got %q, want %q", tt.output, got, tt.want)
		}
	}
	// Executable discovery is injectable, and command failures hide versions.
	dir := t.TempDir()
	script := path.Join(dir, "tool")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nprintf 'tmux next-3.5\\n'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	env := Env{LookPath: func(string) (string, error) { return script, nil }}
	if got := toolVersion(context.Background(), env, "tmux", "-V", "tmux "); !got.Available || got.Version != "next-3.5" {
		t.Fatalf("tool = %+v", got)
	}
	if err := os.WriteFile(script, []byte("#!/bin/sh\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if got := toolVersion(context.Background(), env, "tmux", "-V", "tmux "); got.Available || got.Version != "" {
		t.Fatalf("failed tool = %+v", got)
	}
}
