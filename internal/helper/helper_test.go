package helper

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"glaterm/internal/proto"
	"glaterm/internal/version"
)

// fakeOpts configure a fakeTerminal. They are fixed once it starts.
type fakeOpts struct {
	session   *proto.SessionInfo // what hello returns as the session
	fileToken string             // written to the token file in place of the right token
	noToken   bool               // write no token file
	hangUp    bool               // close every connection as soon as it is accepted
	// silent accepts connections and never answers, as sshd does while its
	// session lives on after the terminal behind it is gone.
	silent   bool
	procRoot string // ProcRoot of env()
	// hello, when set, answers hello in place of the token and protocol
	// checks.
	hello func(ctx context.Context, req *proto.Request, p proto.HelloParams) (any, error)
	// handle answers the requests after hello.
	handle func(ctx context.Context, req *proto.Request, conn *proto.Conn) (any, error)
}

// fakeTerminal is the terminal's end of channel A: a unix socket at
// <home>/.glaterm/run/glaterm.sock with the token file next to it, served
// with proto.Conn as the terminal does.
type fakeTerminal struct {
	opts  fakeOpts
	home  string
	sock  string
	token string
	ln    net.Listener
	wg    sync.WaitGroup

	mu     sync.Mutex
	conns  []net.Conn
	hellos []proto.HelloParams
	calls  []fakeCall
}

// fakeCall is a request the fake terminal got after hello.
type fakeCall struct {
	method string
	params json.RawMessage
}

func newFakeTerminal(t *testing.T, opts fakeOpts) *fakeTerminal {
	t.Helper()
	f := &fakeTerminal{opts: opts, home: shortTempDir(t), token: randomToken(t)}
	run := path.Join(f.home, proto.RunDir)
	if err := os.MkdirAll(run, 0o700); err != nil {
		t.Fatal(err)
	}
	f.sock = path.Join(run, proto.SocketName)
	if !opts.noToken {
		token := f.token
		if opts.fileToken != "" {
			token = opts.fileToken
		}
		if err := os.WriteFile(path.Join(run, proto.TokenName), []byte(token+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	ln, err := net.Listen("unix", f.sock)
	if err != nil {
		t.Fatal(err)
	}
	f.ln = ln
	f.wg.Add(1)
	go f.accept()
	t.Cleanup(f.close)
	return f
}

func (f *fakeTerminal) accept() {
	defer f.wg.Done()
	for {
		c, err := f.ln.Accept()
		if err != nil {
			return
		}
		f.mu.Lock()
		f.conns = append(f.conns, c)
		f.mu.Unlock()
		f.wg.Add(1)
		go f.serveConn(c)
	}
}

func (f *fakeTerminal) serveConn(c net.Conn) {
	defer f.wg.Done()
	if f.opts.hangUp {
		c.Close()
		return
	}
	if f.opts.silent {
		io.Copy(io.Discard, c) // until the CLI hangs up
		c.Close()
		return
	}
	helloed := false // only the Conn's serving goroutine touches it
	var conn *proto.Conn
	conn = proto.NewConn(c, proto.ConnOptions{Handler: func(ctx context.Context, req *proto.Request) (any, error) {
		if !helloed {
			result, err := f.serveHello(ctx, req)
			helloed = err == nil
			return result, err
		}
		f.mu.Lock()
		f.calls = append(f.calls, fakeCall{req.Method, append(json.RawMessage(nil), req.Params...)})
		f.mu.Unlock()
		if f.opts.handle == nil {
			return nil, proto.Errorf(proto.CodeMethodNotFound, "unknown method %s", req.Method)
		}
		return f.opts.handle(ctx, req, conn)
	}})
	conn.Run()
}

// serveHello answers the first request of a connection as §5.1 and §5.2
// say.
func (f *fakeTerminal) serveHello(ctx context.Context, req *proto.Request) (any, error) {
	if req.Method != proto.MethodHello {
		req.CloseAfterReply()
		return nil, proto.Errorf(proto.CodeUnauthorized, "the first message must be hello")
	}
	var p proto.HelloParams
	if err := req.Decode(&p); err != nil {
		req.CloseAfterReply()
		return nil, err
	}
	f.mu.Lock()
	f.hellos = append(f.hellos, p)
	f.mu.Unlock()
	if f.opts.hello != nil {
		return f.opts.hello(ctx, req, p)
	}
	if p.Token != f.token {
		req.CloseAfterReply()
		return nil, proto.Errorf(proto.CodeUnauthorized, "bad token")
	}
	if p.Protocol != proto.Version {
		req.CloseAfterReply()
		return nil, proto.Errorf(proto.CodeProtocolMismatch, "protocol %d, want %d", p.Protocol, proto.Version).With("expected", proto.Version)
	}
	return proto.HelloResult{
		Protocol: proto.Version,
		Terminal: "0.1.0-test",
		Methods:  []string{proto.MethodPing, proto.MethodPreviewOpen},
		Session:  f.opts.session,
	}, nil
}

func (f *fakeTerminal) close() {
	f.ln.Close()
	f.mu.Lock()
	for _, c := range f.conns {
		c.Close()
	}
	f.mu.Unlock()
	f.wg.Wait()
}

// env is an environment whose GLATERM_SOCK names the fake's socket, in a
// tmux pane.
func (f *fakeTerminal) env() Env {
	env := testEnv(map[string]string{
		proto.SocketEnv: f.sock,
		"TMUX":          "/tmp/tmux-1000/default,12345,0",
		"TMUX_PANE":     "%3",
	})
	env.ProcRoot = f.opts.procRoot
	return env
}

// run runs the CLI in env() and fails the test if the output holds a
// token, without printing it.
func (f *fakeTerminal) run(t *testing.T, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	return f.runIn(t, f.env(), args...)
}

func (f *fakeTerminal) runIn(t *testing.T, env Env, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	code, stdout, stderr = runCLI(t, env, args...)
	f.checkNoToken(t, stdout, stderr)
	return code, stdout, stderr
}

func (f *fakeTerminal) checkNoToken(t *testing.T, outputs ...string) {
	t.Helper()
	for _, s := range outputs {
		if strings.Contains(s, f.token) || (f.opts.fileToken != "" && strings.Contains(s, f.opts.fileToken)) {
			t.Fatal("the CLI's output holds the token")
		}
	}
}

// cliConns returns how many connections the CLI has opened to the fake so
// far, once the CLI has returned. A connection is recorded only when the
// accept goroutine gets to it, which may be after the CLI returned, so it
// dials a marker connection from a named address and waits until that is
// accepted: the listener accepts in order, so every connection the CLI
// opened before has been recorded by then, and the marker's index is
// their number (earlier markers included).
func (f *fakeTerminal) cliConns(t *testing.T) int {
	t.Helper()
	laddr := path.Join(shortTempDir(t), "marker.sock")
	m, err := net.DialUnix("unix", &net.UnixAddr{Name: laddr, Net: "unix"}, &net.UnixAddr{Name: f.sock, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	deadline := time.Now().Add(5 * time.Second)
	for {
		f.mu.Lock()
		for i, c := range f.conns {
			if a := c.RemoteAddr(); a != nil && a.String() == laddr {
				f.mu.Unlock()
				return i
			}
		}
		f.mu.Unlock()
		if time.Now().After(deadline) {
			t.Fatal("the marker connection was not accepted")
		}
		time.Sleep(time.Millisecond)
	}
}

func (f *fakeTerminal) lastHello(t *testing.T) proto.HelloParams {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.hellos) == 0 {
		t.Fatal("no hello")
	}
	return f.hellos[len(f.hellos)-1]
}

// lastCall returns the method and params of the last request after hello.
func (f *fakeTerminal) lastCall(t *testing.T) fakeCall {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.calls) == 0 {
		t.Fatal("no request after hello")
	}
	return f.calls[len(f.calls)-1]
}

// testEnv is an environment with vars and fixed values for the rest; no
// home directory and no /proc.
func testEnv(vars map[string]string) Env {
	return Env{
		Getenv:  func(k string) string { return vars[k] },
		Getwd:   func() (string, error) { return "/home/u/proj/web", nil },
		Getppid: func() int { return 48211 },
		Now:     func() time.Time { return time.Date(2026, 10, 31, 12, 0, 0, 0, time.UTC) },
		HomeDir: func() (string, error) { return "", errors.New("no home directory in tests") },
	}
}

func runCLI(t *testing.T, env Env, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code = Run(env, args, &out, &errOut)
	return code, out.String(), errOut.String()
}

// shortTempDir returns a temporary directory whose socket path fits
// sun_path.
func shortTempDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if len(dir)+len("/"+proto.RunDir+"/"+proto.SocketName) < 100 {
		return dir
	}
	dir, err := os.MkdirTemp("/tmp", "gt")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

func randomToken(t *testing.T) string {
	t.Helper()
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// pingTime answers ping as the terminal does.
func pingTime(ctx context.Context, req *proto.Request, _ *proto.Conn) (any, error) {
	if req.Method != proto.MethodPing {
		return nil, proto.Errorf(proto.CodeMethodNotFound, "unknown method %s", req.Method)
	}
	return proto.PingResult{Time: "2026-10-31T12:00:00Z"}, nil
}

// lockedBuffer is a buffer safe to write and read from several goroutines.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func TestPing(t *testing.T) {
	tab := "t_2"
	tests := []struct {
		name    string
		session *proto.SessionInfo
		want    string
	}{
		{"no session", nil, "connected to glaterm 0.1.0-test\n"},
		{"session", &proto.SessionInfo{Name: "gt-web-1", Tab: &tab, Visible: true}, "connected to glaterm 0.1.0-test (session gt-web-1)\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			procRoot := writeProcTree(t,
				fakeProc{pid: 48211, ppid: 47002, comm: "bash"},
				fakeProc{pid: 47002, ppid: 3000, comm: "claude", cwd: "/home/u/proj"},
				fakeProc{pid: 3000, ppid: 1, comm: "tmux: server"},
			)
			f := newFakeTerminal(t, fakeOpts{session: tt.session, handle: pingTime, procRoot: procRoot})
			code, stdout, stderr := f.run(t, "ping")
			if code != 0 || stdout != tt.want || stderr != "" {
				t.Fatalf("got %d %q %q, want 0 %q \"\"", code, stdout, stderr, tt.want)
			}
			if c := f.lastCall(t); c.method != proto.MethodPing || string(c.params) != "{}" {
				t.Errorf("request %s %s, want ping {}", c.method, c.params)
			}
			h := f.lastHello(t)
			if h.Token != f.token {
				t.Error("hello carried the wrong token")
			}
			if h.Protocol != proto.Version || h.Helper != version.Version {
				t.Errorf("hello protocol %d helper %q", h.Protocol, h.Helper)
			}
			origin, _ := json.Marshal(h.Origin)
			want := `{"pid":48211,"cwd":"/home/u/proj/web","tmux":{"pane":"%3","socket":"/tmp/tmux-1000/default"},"tab":null,` +
				`"agent":{"kind":"claude","name":"claude","pid":47002,"cwd":"/home/u/proj"},"via":"cli"}`
			if string(origin) != want {
				t.Errorf("origin %s\nwant   %s", origin, want)
			}
		})
	}
}

func TestPingJSON(t *testing.T) {
	f := newFakeTerminal(t, fakeOpts{handle: pingTime})
	code, stdout, stderr := f.run(t, "ping", "--json")
	if want := `{"time":"2026-10-31T12:00:00Z"}` + "\n"; code != 0 || stdout != want || stderr != "" {
		t.Fatalf("got %d %q %q, want 0 %q", code, stdout, stderr, want)
	}
}

// TestPingHome finds the socket under $HOME, and under HomeDir when $HOME
// is unset.
func TestPingHome(t *testing.T) {
	f := newFakeTerminal(t, fakeOpts{handle: pingTime})
	env := testEnv(map[string]string{"HOME": f.home})
	if code, stdout, stderr := f.runIn(t, env, "ping"); code != 0 || stderr != "" {
		t.Fatalf("$HOME: got %d %q %q", code, stdout, stderr)
	}
	env = testEnv(nil)
	env.HomeDir = func() (string, error) { return f.home, nil }
	if code, stdout, stderr := f.runIn(t, env, "ping"); code != 0 || stderr != "" {
		t.Fatalf("HomeDir: got %d %q %q", code, stdout, stderr)
	}
}

func TestSocketPath(t *testing.T) {
	noHome := func() (string, error) { return "", errors.New("none") }
	tests := []struct {
		name    string
		vars    map[string]string
		homeDir func() (string, error)
		want    string
	}{
		{"GLATERM_SOCK", map[string]string{"GLATERM_SOCK": "/run/x.sock", "HOME": "/home/u"}, noHome, "/run/x.sock"},
		{"HOME", map[string]string{"HOME": "/home/u"}, noHome, "/home/u/.glaterm/run/glaterm.sock"},
		{"HomeDir", nil, func() (string, error) { return "/home/v", nil }, "/home/v/.glaterm/run/glaterm.sock"},
	}
	for _, tt := range tests {
		env := testEnv(tt.vars)
		env.HomeDir = tt.homeDir
		got, err := socketPath(env)
		if err != nil || got != tt.want {
			t.Errorf("%s: got %q %v, want %q", tt.name, got, err, tt.want)
		}
	}
	if got := tokenPath("/home/u/.glaterm/run/glaterm.sock"); got != "/home/u/.glaterm/run/token" {
		t.Errorf("token path %q", got)
	}

	env := testEnv(nil)
	env.HomeDir = noHome
	code, stdout, stderr := runCLI(t, env, "ping")
	if code != proto.ExitNotConnected || stdout != "" || stderr != "glaterm: not connected: cannot find the home directory\n" {
		t.Errorf("no home: got %d %q %q", code, stdout, stderr)
	}
}

func TestPreview(t *testing.T) {
	title40 := strings.Repeat("é", 40)
	tests := []struct {
		name       string
		args       []string
		result     proto.PreviewOpenResult
		wantParams proto.PreviewOpenParams
		wantReload bool
		stdout     string
		stderr     string
	}{
		{
			// The terminal decides whether to ask the user, so the
			// default wait goes with a loopback target too (§5.3, §7.1).
			name: "created tunnel, default wait",
			args: []string{"preview", "5173", "--port-wait", "30"},
			result: proto.PreviewOpenResult{PreviewID: "pv_3", LocalURL: "http://localhost:5173/",
				Tunnel: &proto.TunnelInfo{ID: "tn_1", RemotePort: 5173, LocalPort: 5173, Created: true}, Warnings: []string{}},
			wantParams: proto.PreviewOpenParams{URL: "http://localhost:5173/", PortWait: 30, Wait: 60},
			wantReload: true,
			stdout:     "opened http://localhost:5173/ in glaterm (pv_3); tunnel remote:5173 -> local:5173\n",
		},
		{
			name: "reused tunnel with warnings, flags around the target",
			args: []string{"preview", "--title=Admin", "localhost:5173/admin", "--no-reload", "--wait=10", "--port-wait", "5"},
			result: proto.PreviewOpenResult{PreviewID: "pv_4", LocalURL: "http://localhost:51234/admin",
				Tunnel: &proto.TunnelInfo{ID: "tn_1", RemotePort: 5173, LocalPort: 51234, Created: false},
				Warnings: []string{
					"local port differs from remote (5173 -> 51234); hard-coded callback URLs may break",
					"page still loading",
				}},
			wantParams: proto.PreviewOpenParams{URL: "http://localhost:5173/admin", Title: "Admin", Wait: 10, PortWait: 5},
			wantReload: false,
			stdout:     "opened http://localhost:51234/admin in glaterm (pv_4); tunnel remote:5173 -> local:51234 (reused)\n",
			stderr: "glaterm: warning: local port differs from remote (5173 -> 51234); hard-coded callback URLs may break\n" +
				"glaterm: warning: page still loading\n",
		},
		{
			name:       "not loopback: no tunnel, waits 60 s for the user by default",
			args:       []string{"preview", "https://example.com", "--title", title40},
			result:     proto.PreviewOpenResult{PreviewID: "pv_5", LocalURL: "https://example.com/", Warnings: []string{}},
			wantParams: proto.PreviewOpenParams{URL: "https://example.com/", Title: title40, Wait: 60},
			wantReload: true,
			stdout:     "opened https://example.com/ in glaterm (pv_5)\n",
		},
		{
			name: "loopback with --wait 0",
			args: []string{"preview", ":3000", "--wait", "0"},
			result: proto.PreviewOpenResult{PreviewID: "pv_7", LocalURL: "http://localhost:3000/",
				Tunnel: &proto.TunnelInfo{ID: "tn_2", RemotePort: 3000, LocalPort: 3000, Created: true}, Warnings: []string{}},
			wantParams: proto.PreviewOpenParams{URL: "http://localhost:3000/"},
			wantReload: true,
			stdout:     "opened http://localhost:3000/ in glaterm (pv_7); tunnel remote:3000 -> local:3000\n",
		},
		{
			name:       "not loopback with --wait 0",
			args:       []string{"preview", "--wait", "0", "http://10.0.0.5:8080"},
			result:     proto.PreviewOpenResult{PreviewID: "pv_6", LocalURL: "http://10.0.0.5:8080/", Warnings: []string{}},
			wantParams: proto.PreviewOpenParams{URL: "http://10.0.0.5:8080/"},
			wantReload: true,
			stdout:     "opened http://10.0.0.5:8080/ in glaterm (pv_6)\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeTerminal(t, fakeOpts{handle: func(ctx context.Context, req *proto.Request, _ *proto.Conn) (any, error) {
				return tt.result, nil
			}})
			code, stdout, stderr := f.run(t, tt.args...)
			if code != 0 || stdout != tt.stdout || stderr != tt.stderr {
				t.Fatalf("got %d\n%q\n%q\nwant 0\n%q\n%q", code, stdout, stderr, tt.stdout, tt.stderr)
			}
			c := f.lastCall(t)
			if c.method != proto.MethodPreviewOpen {
				t.Fatalf("method %s", c.method)
			}
			var p proto.PreviewOpenParams
			if err := json.Unmarshal(c.params, &p); err != nil {
				t.Fatal(err)
			}
			if p.ReloadOrDefault() != tt.wantReload {
				t.Errorf("reload %v, want %v", p.ReloadOrDefault(), tt.wantReload)
			}
			if tt.wantReload && p.Reload != nil {
				t.Errorf("reload sent as %v, want it left out", *p.Reload)
			}
			p.Reload = nil
			if p != tt.wantParams {
				t.Errorf("params %+v, want %+v", p, tt.wantParams)
			}
		})
	}
}

func TestPreviewJSON(t *testing.T) {
	result := proto.PreviewOpenResult{PreviewID: "pv_3", LocalURL: "http://localhost:51234/",
		Tunnel:   &proto.TunnelInfo{ID: "tn_1", RemotePort: 5173, LocalPort: 51234, Created: true},
		Warnings: []string{"page still loading"}}
	f := newFakeTerminal(t, fakeOpts{handle: func(ctx context.Context, req *proto.Request, _ *proto.Conn) (any, error) {
		return result, nil
	}})
	code, stdout, stderr := f.run(t, "preview", "5173", "--json")
	want := `{"previewId":"pv_3","localUrl":"http://localhost:51234/","tunnel":{"id":"tn_1","remotePort":5173,"localPort":51234,"created":true},"warnings":["page still loading"]}` + "\n"
	if code != 0 || stdout != want || stderr != "" {
		t.Fatalf("got %d\n%q\n%q\nwant 0\n%q", code, stdout, stderr, want)
	}
}

// TestPending runs preview against a terminal whose user made every
// preview.open confirm (§5.3), so a loopback target needs the user too.
func TestPending(t *testing.T) {
	const waiting = "glaterm: waiting for user (rq_7). If this command is killed by a timeout, run: glaterm wait rq_7\n"
	tests := []struct {
		target string
		asJSON bool
	}{
		{"https://example.com", false},
		{"https://example.com", true},
		{"5173", false},
	}
	for _, tt := range tests {
		asJSON := tt.asJSON
		t.Run(fmt.Sprintf("%s json=%v", tt.target, asJSON), func(t *testing.T) {
			out := &lockedBuffer{}
			f := newFakeTerminal(t, fakeOpts{handle: func(ctx context.Context, req *proto.Request, _ *proto.Conn) (any, error) {
				var p proto.PreviewOpenParams
				if err := req.Decode(&p); err != nil {
					return nil, err
				}
				if p.Wait == 0 { // §5.4: nothing to wait for, pending at once
					return nil, proto.Errorf(proto.CodeInternalError, "wait 0: the CLI would exit 5 without waiting for the user")
				}
				req.Notify(proto.NotifyRequestPending, proto.RequestPendingParams{RequestID: "rq_7", Kind: "confirm", Method: req.Method})
				// The line must be on stderr while the command still waits.
				deadline := time.Now().Add(5 * time.Second)
				for !strings.Contains(out.String(), waiting) {
					if time.Now().After(deadline) {
						return nil, proto.Errorf(proto.CodeInternalError, "the request.pending line was not printed")
					}
					time.Sleep(5 * time.Millisecond)
				}
				return proto.PendingResult{Pending: true, RequestID: "rq_7"}, nil
			}})
			args := []string{"preview", tt.target}
			if asJSON {
				args = append(args, "--json")
			}
			// stdout and stderr share out, so it shows their order;
			// stderr buffers, so the line only shows up if it is flushed.
			code := Run(f.env(), args, out, bufio.NewWriter(out))
			got := out.String()
			f.checkNoToken(t, got)
			want := waiting + "pending rq_7 — run: glaterm wait rq_7\n"
			if asJSON {
				want = waiting + `{"pending":true,"requestId":"rq_7"}` + "\n"
			}
			if code != proto.ExitPending || got != want {
				t.Fatalf("got %d\n%q\nwant 5\n%q", code, got, want)
			}
			var p proto.PreviewOpenParams
			if err := json.Unmarshal(f.lastCall(t).params, &p); err != nil || p.Wait != 60 {
				t.Errorf("params %+v %v, want wait 60", p, err)
			}
		})
	}
}

func TestTerminalErrors(t *testing.T) {
	refuse := func(e *proto.Error) func(context.Context, *proto.Request, *proto.Conn) (any, error) {
		return func(context.Context, *proto.Request, *proto.Conn) (any, error) { return nil, e }
	}
	// A refused hello closes the connection after the answer; with
	// proto.Conn.Call that can rarely surface as a hang-up during hello,
	// which keeps the exit code.
	const hungUp = "glaterm: not connected: connection closed during hello\n"
	tests := []struct {
		name   string
		opts   fakeOpts
		args   []string
		code   int
		stderr string
		alt    string
	}{
		{
			name:   "port_not_listening",
			opts:   fakeOpts{handle: refuse(proto.Errorf(proto.CodePortNotListening, "remote port 5173 is not listening"))},
			args:   []string{"preview", "5173", "--port-wait", "1"},
			code:   proto.ExitNotFound,
			stderr: "glaterm: port_not_listening: remote port 5173 is not listening\n",
		},
		{
			name:   "invalid_params",
			opts:   fakeOpts{handle: refuse(proto.Errorf(proto.CodeInvalidParams, "url has no host"))},
			args:   []string{"preview", "5173"},
			code:   proto.ExitUsage,
			stderr: "glaterm: invalid_params: url has no host\n",
		},
		{
			name:   "denied",
			opts:   fakeOpts{handle: refuse(proto.Errorf(proto.CodeDenied, "the user denied the request"))},
			args:   []string{"preview", "https://example.com"},
			code:   proto.ExitDenied,
			stderr: "glaterm: denied: the user denied the request\n",
		},
		{
			name:   "not_ready on ping",
			opts:   fakeOpts{handle: refuse(proto.Errorf(proto.CodeNotReady, "channel B is down"))},
			args:   []string{"ping"},
			code:   proto.ExitError,
			stderr: "glaterm: not_ready: channel B is down\n",
		},
		{
			name:   "unauthorized",
			opts:   fakeOpts{fileToken: "stale-token-from-an-old-connection", handle: pingTime},
			args:   []string{"ping"},
			code:   proto.ExitNotConnected,
			stderr: "glaterm: unauthorized: bad token\n",
			alt:    hungUp,
		},
		{
			name: "protocol_mismatch",
			opts: fakeOpts{handle: pingTime, hello: func(ctx context.Context, req *proto.Request, p proto.HelloParams) (any, error) {
				req.CloseAfterReply()
				return nil, proto.Errorf(proto.CodeProtocolMismatch, "terminal speaks protocol 2").With("expected", 2)
			}},
			args:   []string{"ping"},
			code:   proto.ExitNotConnected,
			stderr: "glaterm: protocol_mismatch: terminal speaks protocol 2\n",
			alt:    hungUp,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeTerminal(t, tt.opts)
			code, stdout, stderr := f.run(t, tt.args...)
			if code != tt.code || stdout != "" || (stderr != tt.stderr && (tt.alt == "" || stderr != tt.alt)) {
				t.Fatalf("got %d %q %q, want %d \"\" %q", code, stdout, stderr, tt.code, tt.stderr)
			}
		})
	}
}

func TestNotConnected(t *testing.T) {
	const msg = "glaterm: not connected\n"
	check := func(t *testing.T, env Env, want string) {
		t.Helper()
		for _, args := range [][]string{{"ping"}, {"preview", "5173"}} {
			code, stdout, stderr := runCLI(t, env, args...)
			if code != proto.ExitNotConnected || stdout != "" || stderr != want {
				t.Errorf("%v: got %d %q %q, want 3 \"\" %q", args, code, stdout, stderr, want)
			}
		}
	}
	runDir := func(t *testing.T) string {
		dir := path.Join(shortTempDir(t), proto.RunDir)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		return dir
	}

	t.Run("no socket", func(t *testing.T) {
		dir := runDir(t)
		os.WriteFile(path.Join(dir, proto.TokenName), []byte("tok"), 0o600)
		check(t, testEnv(map[string]string{proto.SocketEnv: path.Join(dir, proto.SocketName)}), msg)
	})
	t.Run("no run directory", func(t *testing.T) {
		check(t, testEnv(map[string]string{"HOME": t.TempDir()}), msg)
	})
	t.Run("socket without token", func(t *testing.T) {
		f := newFakeTerminal(t, fakeOpts{noToken: true, handle: pingTime})
		check(t, f.env(), msg)
		if n := f.cliConns(t); n != 0 {
			t.Errorf("%d connections, want none", n)
		}
	})
	t.Run("empty token", func(t *testing.T) {
		f := newFakeTerminal(t, fakeOpts{fileToken: " ", handle: pingTime})
		check(t, f.env(), msg)
		if n := f.cliConns(t); n != 0 {
			t.Errorf("%d connections, want none", n)
		}
	})
	t.Run("stale socket refuses", func(t *testing.T) {
		dir := runDir(t)
		os.WriteFile(path.Join(dir, proto.TokenName), []byte("tok"), 0o600)
		sock := path.Join(dir, proto.SocketName)
		ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: sock, Net: "unix"})
		if err != nil {
			t.Fatal(err)
		}
		ln.SetUnlinkOnClose(false)
		ln.Close()
		check(t, testEnv(map[string]string{proto.SocketEnv: sock}), msg)
	})
	t.Run("hang-up during hello", func(t *testing.T) {
		f := newFakeTerminal(t, fakeOpts{hangUp: true})
		code, stdout, stderr := f.run(t, "ping")
		if code != proto.ExitNotConnected || stdout != "" || !strings.HasPrefix(stderr, "glaterm: not connected: ") {
			t.Errorf("got %d %q %q, want 3 and not connected", code, stdout, stderr)
		}
	})
	t.Run("permission denied", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root ignores file modes")
		}
		f := newFakeTerminal(t, fakeOpts{handle: pingTime})
		if err := os.Chmod(f.sock, 0); err != nil {
			t.Fatal(err)
		}
		code, stdout, stderr := f.run(t, "ping")
		if code != proto.ExitNotConnected || stdout != "" || stderr != "glaterm: not connected: permission denied\n" {
			t.Errorf("socket: got %d %q %q", code, stdout, stderr)
		}
		os.Chmod(f.sock, 0o600)
		if err := os.Chmod(tokenPath(f.sock), 0); err != nil {
			t.Fatal(err)
		}
		code, stdout, stderr = f.run(t, "ping")
		if code != proto.ExitNotConnected || stdout != "" || stderr != "glaterm: not connected: cannot read the token file: permission denied\n" {
			t.Errorf("token: got %d %q %q", code, stdout, stderr)
		}
	})
}

func TestConnectionLost(t *testing.T) {
	f := newFakeTerminal(t, fakeOpts{handle: func(ctx context.Context, req *proto.Request, conn *proto.Conn) (any, error) {
		conn.Close()
		return nil, nil
	}})
	code, stdout, stderr := f.run(t, "ping")
	if code != proto.ExitError || stdout != "" || stderr != "glaterm: connection closed before glaterm answered\n" {
		t.Fatalf("got %d %q %q", code, stdout, stderr)
	}
}

func TestTimeout(t *testing.T) {
	old := second
	second = 50 * time.Millisecond
	t.Cleanup(func() { second = old })
	block := func(ctx context.Context) (any, error) {
		<-ctx.Done() // closed when the CLI hangs up
		return nil, ctx.Err()
	}

	t.Run("ping", func(t *testing.T) {
		f := newFakeTerminal(t, fakeOpts{handle: func(ctx context.Context, req *proto.Request, _ *proto.Conn) (any, error) {
			return block(ctx)
		}})
		code, stdout, stderr := f.run(t, "ping")
		if code != proto.ExitError || stdout != "" || stderr != "glaterm: timeout: no answer from glaterm within 10 s\n" {
			t.Fatalf("got %d %q %q", code, stdout, stderr)
		}
	})
	t.Run("preview", func(t *testing.T) {
		f := newFakeTerminal(t, fakeOpts{handle: func(ctx context.Context, req *proto.Request, _ *proto.Conn) (any, error) {
			return block(ctx)
		}})
		code, _, stderr := f.run(t, "preview", "5173", "--port-wait", "2", "--wait", "1")
		if code != proto.ExitError || stderr != "glaterm: timeout: no answer from glaterm within 23 s\n" {
			t.Fatalf("got %d %q", code, stderr)
		}
	})
	t.Run("preview with the default wait", func(t *testing.T) {
		old := second
		second = 25 * time.Millisecond // 80 s
		t.Cleanup(func() { second = old })
		f := newFakeTerminal(t, fakeOpts{handle: func(ctx context.Context, req *proto.Request, _ *proto.Conn) (any, error) {
			return block(ctx)
		}})
		code, _, stderr := f.run(t, "preview", "5173")
		if code != proto.ExitError || stderr != "glaterm: timeout: no answer from glaterm within 80 s\n" {
			t.Fatalf("got %d %q", code, stderr)
		}
	})
	// No answer to hello means no terminal behind the socket: exit 3, so
	// agents skip glaterm (appendix C).
	const noHello = "glaterm: not connected: no answer from glaterm within 5 s\n"
	t.Run("hello", func(t *testing.T) {
		f := newFakeTerminal(t, fakeOpts{hello: func(ctx context.Context, req *proto.Request, p proto.HelloParams) (any, error) {
			return block(ctx)
		}})
		for _, args := range [][]string{{"ping"}, {"preview", "5173"}} {
			code, stdout, stderr := f.run(t, args...)
			if code != proto.ExitNotConnected || stdout != "" || stderr != noHello {
				t.Errorf("%v: got %d %q %q, want 3 \"\" %q", args, code, stdout, stderr, noHello)
			}
		}
	})
	t.Run("silent socket", func(t *testing.T) {
		// sshd accepts on the socket while its session lives, even when
		// the terminal behind it is unreachable.
		f := newFakeTerminal(t, fakeOpts{silent: true})
		for _, args := range [][]string{{"ping"}, {"ping", "--json"}, {"preview", "5173", "--port-wait", "30"}} {
			code, stdout, stderr := f.run(t, args...)
			if code != proto.ExitNotConnected || stdout != "" || stderr != noHello {
				t.Errorf("%v: got %d %q %q, want 3 \"\" %q", args, code, stdout, stderr, noHello)
			}
		}
	})
}

func TestUnsupported(t *testing.T) {
	for _, args := range [][]string{
		{"screenshot"}, {"open", "main.go:12"}, {"diff"}, {"tunnel", "open", "5173"}, {"tunnel", "list"},
		{"secret", "request", "KEY", "--why", "x"}, {"secret", "run", "KEY", "--", "env"}, {"pick", "--why", "x"},
		{"download", "a.txt"}, {"wait", "rq_7"}, {"cancel", "rq_7"}, {"copy", "text"}, {"notify", "done"},
	} {
		code, stdout, stderr := runCLI(t, testEnv(nil), args...)
		want := "glaterm: unsupported: " + args[0] + " is not implemented in this build\n"
		if code != proto.ExitError || stdout != "" || stderr != want {
			t.Errorf("%v: got %d %q %q, want 1 %q", args, code, stdout, stderr, want)
		}
	}
}

func TestHook(t *testing.T) {
	f := newHookTerminal(t, fakeOpts{})
	for _, args := range [][]string{{"hook"}, {"hook", "claude"}, {"hook", "codex", `{"type":"agent-turn-complete"}`}, {"hook", "--bogus"}} {
		start := time.Now()
		code, stdout, stderr := f.runIn(t, hookEnv(f), args...)
		if code != 0 || stdout != "" || stderr != "" {
			t.Errorf("%v: got %d %q %q, want 0 and no output", args, code, stdout, stderr)
		}
		if d := time.Since(start); d > time.Second {
			t.Errorf("%v took %v", args, d)
		}
	}
	if n := f.cliConns(t); n != 1 {
		t.Errorf("%d connections, want one for the Codex completion", n)
	}
	if p := f.lastHello(t); p.Origin.Via != proto.ViaHook {
		t.Errorf("origin.via = %q, want hook", p.Origin.Via)
	}
	if call := f.lastCall(t); call.method != proto.MethodSessionStatus {
		t.Errorf("method = %q, want session.status", call.method)
	}
}

func TestVersion(t *testing.T) {
	env := Env{} // offline, nothing known
	code, stdout, stderr := runCLI(t, env, "version")
	if want := fmt.Sprintf("glaterm %s (protocol %d)\n", version.Version, proto.Version); code != 0 || stdout != want || stderr != "" {
		t.Errorf("got %d %q %q, want 0 %q", code, stdout, stderr, want)
	}
	code, stdout, stderr = runCLI(t, env, "version", "--json")
	var v struct {
		Version  string `json:"version"`
		Protocol int    `json:"protocol"`
		SHA256   string `json:"sha256"`
	}
	if err := json.Unmarshal([]byte(stdout), &v); err != nil || code != 0 || stderr != "" ||
		v.Version != version.Version || v.Protocol != proto.Version || !strings.HasSuffix(stdout, "}\n") {
		t.Errorf("got %d %q %q", code, stdout, stderr)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(b)
	wantSum := hex.EncodeToString(sum[:])
	if v.SHA256 != wantSum {
		t.Fatalf("sha256 %q, want executable hash %q", v.SHA256, wantSum)
	}
	if want := fmt.Sprintf(`{"version":%q,"protocol":%d,"sha256":%q}`+"\n", version.Version, proto.Version, wantSum); stdout != want {
		t.Errorf("got %q, want %q", stdout, want)
	}
}

func TestHelp(t *testing.T) {
	for _, arg := range []string{"help", "-h", "--help"} {
		code, stdout, stderr := runCLI(t, testEnv(nil), arg)
		if code != 0 || stderr != "" || !strings.HasPrefix(stdout, "glaterm lets coding agents") ||
			!strings.Contains(stdout, "preview <port|URL>") || !strings.Contains(stdout, "--port-wait S") {
			t.Errorf("%s: got %d %q %q", arg, code, stdout, stderr)
		}
	}
	for _, args := range [][]string{{"ping", "-h"}, {"preview", "--help"}, {"version", "--help"}} {
		code, stdout, stderr := runCLI(t, testEnv(nil), args...)
		if code != 0 || stderr != "" || !strings.HasPrefix(stdout, "usage: glaterm "+args[0]) {
			t.Errorf("%v: got %d %q %q", args, code, stdout, stderr)
		}
	}
}

func TestUsageErrors(t *testing.T) {
	tests := []struct {
		args  []string
		first string // the first line of stderr
	}{
		{nil, "glaterm: usage: missing command"},
		{[]string{"frobnicate"}, `glaterm: usage: unknown command "frobnicate"`},
		{[]string{"--json", "ping"}, `glaterm: usage: unknown command "--json"`},
		{[]string{"ping", "extra"}, "glaterm: usage: ping takes no arguments"},
		{[]string{"ping", "--bogus"}, `glaterm: usage: unknown flag "--bogus"`},
		{[]string{"ping", "--bogus=1"}, `glaterm: usage: unknown flag "--bogus"`},
		{[]string{"ping", "-x"}, `glaterm: usage: unknown flag "-x"`},
		{[]string{"ping", "--json=maybe"}, "glaterm: usage: flag --json takes no value"},
		{[]string{"preview"}, "glaterm: usage: missing target: a port or a URL"},
		{[]string{"preview", "--json"}, "glaterm: usage: missing target: a port or a URL"},
		{[]string{"preview", "5173", "3000"}, "glaterm: usage: preview takes one target"},
		{[]string{"preview", "5173", "--title"}, "glaterm: usage: flag --title needs a value"},
		{[]string{"preview", "5173", "--reload"}, `glaterm: usage: unknown flag "--reload"`},
		{[]string{"version", "x"}, "glaterm: usage: version takes no arguments"},
		{[]string{"version", "--bogus"}, `glaterm: usage: unknown flag "--bogus"`},
	}
	f := newFakeTerminal(t, fakeOpts{handle: pingTime})
	for _, tt := range tests {
		code, stdout, stderr := f.run(t, tt.args...)
		first, rest, _ := strings.Cut(stderr, "\n")
		if code != proto.ExitUsage || stdout != "" || first != tt.first || !strings.HasPrefix(rest, "usage: glaterm ") {
			t.Errorf("%v: got %d %q %q, want 2 and %q", tt.args, code, stdout, stderr, tt.first)
		}
	}
	if n := f.cliConns(t); n != 0 {
		t.Errorf("%d connections, want none", n)
	}
}

func TestLocalValidation(t *testing.T) {
	tests := []struct {
		args  []string
		first string
	}{
		{[]string{"preview", "abc"}, `glaterm: usage: invalid target "abc": give a port (5173), host:port (localhost:5173) or an http(s) URL`},
		{[]string{"preview", "0"}, `glaterm: usage: invalid target "0": the port must be 1-65535`},
		{[]string{"preview", "70000"}, `glaterm: usage: invalid target "70000": the port must be 1-65535`},
		{[]string{"preview", "ftp://x"}, `glaterm: usage: invalid target "ftp://x": the scheme must be http or https`},
		{[]string{"preview", "5173", "--title", strings.Repeat("é", 41)}, "glaterm: usage: --title is longer than 40 characters"},
		{[]string{"preview", "5173", "--port-wait", "301"}, "glaterm: usage: --port-wait must be a whole number of seconds from 0 to 300"},
		{[]string{"preview", "5173", "--port-wait=-1"}, "glaterm: usage: --port-wait must be a whole number of seconds from 0 to 300"},
		{[]string{"preview", "5173", "--port-wait", "abc"}, "glaterm: usage: --port-wait must be a whole number of seconds from 0 to 300"},
		{[]string{"preview", "5173", "--port-wait", "1.5"}, "glaterm: usage: --port-wait must be a whole number of seconds from 0 to 300"},
		{[]string{"preview", "5173", "--wait", "601"}, "glaterm: usage: --wait must be a whole number of seconds from 0 to 600"},
		{[]string{"preview", "5173", "--wait", "-1"}, "glaterm: usage: --wait must be a whole number of seconds from 0 to 600"},
	}
	f := newFakeTerminal(t, fakeOpts{handle: pingTime})
	for _, tt := range tests {
		code, stdout, stderr := f.run(t, tt.args...)
		first, rest, _ := strings.Cut(stderr, "\n")
		if code != proto.ExitUsage || stdout != "" || first != tt.first || rest != usagePreview+"\n" {
			t.Errorf("%v: got %d %q %q, want 2 and %q", tt.args, code, stdout, stderr, tt.first)
		}
	}
	if n := f.cliConns(t); n != 0 {
		t.Errorf("%d connections, want none: validation is local", n)
	}
}

// TestCLIConns checks that cliConns counts a connection that was opened
// and dropped before hello, the way a CLI could, even when the fake has
// not accepted it yet.
func TestCLIConns(t *testing.T) {
	f := newFakeTerminal(t, fakeOpts{handle: pingTime})
	if n := f.cliConns(t); n != 0 {
		t.Fatalf("%d connections at the start, want none", n)
	}
	for i := 0; i < 3; i++ {
		c, err := net.Dial("unix", f.sock)
		if err != nil {
			t.Fatal(err)
		}
		c.Close()
	}
	// The first marker was accepted as connection 0; the three dropped
	// connections come after it.
	if n := f.cliConns(t); n != 4 {
		t.Errorf("%d connections before the second marker, want 4", n)
	}
	if code, _, stderr := f.run(t, "ping"); code != 0 {
		t.Fatalf("ping: got %d %q", code, stderr)
	}
	if n := f.cliConns(t); n != 6 {
		t.Errorf("%d connections before the third marker, want 6", n)
	}
}

func TestParseArgs(t *testing.T) {
	spec := flagSpec{"title": true, "json": false}
	p, err := parseArgs([]string{"--title", "a", "x", "--json", "--title=b", "--", "--json", "-y"}, spec)
	if err != nil {
		t.Fatal(err)
	}
	if p.values["title"] != "b" || !p.bools["json"] || p.help || strings.Join(p.args, " ") != "x --json -y" {
		t.Errorf("got %+v", p)
	}
	p, err = parseArgs([]string{"--json=false", "-h", "-"}, spec)
	if err != nil || p.bools["json"] || !p.help || len(p.args) != 1 || p.args[0] != "-" {
		t.Errorf("got %+v %v", p, err)
	}
	if _, err := parseArgs([]string{"--title=", "x"}, spec); err != nil {
		t.Errorf("empty value: %v", err)
	}
}

func TestMainVersion(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := Main([]string{"version"}, &stdout, &stderr); code != 0 || !strings.HasPrefix(stdout.String(), "glaterm ") || stderr.Len() != 0 {
		t.Errorf("got %d %q %q", code, stdout.String(), stderr.String())
	}
}

// TestDetectOriginProc runs DetectOrigin on the real /proc, which must
// parse whatever the ancestors are.
func TestDetectOriginProc(t *testing.T) {
	if _, err := os.Stat("/proc/self/stat"); err != nil {
		t.Skip("no /proc")
	}
	o := DetectOrigin(osEnv())
	if o.PID != os.Getppid() || o.Via != proto.ViaCLI {
		t.Errorf("got pid %d via %q, want %d cli", o.PID, o.Via, os.Getppid())
	}
	if o.Agent != nil {
		t.Logf("agent %+v", *o.Agent)
	}
	comm, _, ok := readStat("/proc/self/stat")
	if !ok || comm == "" {
		t.Errorf("/proc/self/stat: comm %q ok %v", comm, ok)
	}
}

func TestBadAnswer(t *testing.T) {
	f := newFakeTerminal(t, fakeOpts{handle: func(ctx context.Context, req *proto.Request, _ *proto.Conn) (any, error) {
		// Notifications other than a well-formed request.pending print
		// nothing.
		req.Notify("tunnel.changed", map[string]int{"n": 1})
		req.Notify(proto.NotifyRequestPending, proto.RequestPendingParams{})
		return []int{1}, nil
	}})
	for _, args := range [][]string{{"ping"}, {"preview", "5173"}} {
		code, stdout, stderr := f.run(t, args...)
		if code != proto.ExitError || stdout != "" || stderr != "glaterm: invalid answer from glaterm\n" {
			t.Errorf("%v: got %d %q %q", args, code, stdout, stderr)
		}
	}
}

// A sandbox that refuses the connect (Codex's seccomp filter answers EPERM)
// still exits with code 3, but says so: the agent docs tell an agent to
// run glaterm outside the sandbox then, instead of skipping glaterm.
func TestDialErrorBlocked(t *testing.T) {
	op := func(errno error) error {
		return &net.OpError{Op: "dial", Net: "unix", Err: os.NewSyscallError("connect", errno)}
	}
	for _, tc := range []struct {
		err  error
		want error
	}{
		{op(syscall.EPERM), errBlocked},
		{op(syscall.EACCES), notConnected("permission denied")},
		{op(syscall.ENOENT), errNotConnected},
		{op(syscall.ECONNREFUSED), errNotConnected},
	} {
		if got := dialError(tc.err); got.Error() != tc.want.Error() {
			t.Errorf("dialError(%v) = %v, want %v", tc.err, got, tc.want)
		}
	}
	var ee *exitError
	if !errors.As(errBlocked, &ee) || ee.code != proto.ExitNotConnected || !strings.Contains(errBlocked.Error(), "sandbox") {
		t.Errorf("errBlocked = %v", errBlocked)
	}
}
