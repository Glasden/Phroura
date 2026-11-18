package helper

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"phroura/internal/proto"
)

func TestOpenCodeConnection(t *testing.T) {
	const version, password = "2.3.0", "private-fixture-password"
	const tuiPID, serverPID = 210, 531
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, ok := r.BasicAuth()
		if r.URL.Path != "/api/info" || !ok || user != "opencode" || pass != password {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"version":%q,"pid":%d}`, version, serverPID)
	}))
	t.Cleanup(server.Close)

	home := t.TempDir()
	procRoot := path.Join(home, "proc")
	proc := path.Join(procRoot, strconv.Itoa(tuiPID))
	state := path.Join(home, "custom-state")
	registration := path.Join(state, "opencode", "service.json")
	setupTestMkdir(t, proc)
	setupTestMkdir(t, path.Dir(registration))
	makeEnv := func(args, values []string) {
		t.Helper()
		for name, fields := range map[string][]string{"cmdline": args, "environ": values} {
			if err := os.WriteFile(path.Join(proc, name), []byte(strings.Join(fields, "\x00")+"\x00"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	env := Env{ProcRoot: procRoot, Getuid: os.Getuid}
	route := openCodeRoute{PID: tuiPID, ServerPID: serverPID, ServerVersion: version}
	makeEnv([]string{"opencode", "--server", server.URL}, []string{"OPENCODE_PASSWORD=" + password})
	if c, ok := openCodeConnection(t.Context(), env, route); !ok || c == nil {
		t.Fatal("explicit loopback endpoint was not accepted")
	}

	makeEnv([]string{"opencode", "--session", "ses_fixture"}, []string{"HOME=" + home, "XDG_STATE_HOME=" + state})
	data, err := json.Marshal(map[string]any{"url": server.URL, "password": password, "version": version, "pid": serverPID})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(registration, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if c, ok := openCodeConnection(t.Context(), env, route); !ok || c == nil {
		t.Fatal("default background service was not discovered")
	}
	stale := route
	stale.ServerPID++
	if _, ok := openCodeConnection(t.Context(), env, stale); ok {
		t.Fatal("registration resolved a server different from the TUI's")
	}
	if err := os.Chmod(registration, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, ok := openCodeConnection(t.Context(), env, route); ok {
		t.Fatal("group-readable registration was accepted")
	}
}

// serveTestSocket answers every connection to a Unix socket at name, made for
// this process's PID, with reply once a request has arrived. stop closes it.
func serveTestSocket(t *testing.T, name, reply string) (stop func()) {
	t.Helper()
	return serveTestSocketWith(t, name, func(conn net.Conn) {
		if n, _ := conn.Read(make([]byte, 4096)); n > 0 {
			_, _ = io.WriteString(conn, reply+"\n")
		}
	})
}

func serveTestSocketWith(t *testing.T, name string, handle func(net.Conn)) (stop func()) {
	t.Helper()
	if err := os.MkdirAll(path.Dir(name), 0700); err != nil {
		t.Fatal(err)
	}
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: name, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(name, 0600); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			_ = conn.SetDeadline(time.Now().Add(time.Second))
			handle(conn)
			conn.Close()
		}
	}()
	var once sync.Once
	stop = func() {
		once.Do(func() {
			listener.Close()
			<-done
		})
	}
	t.Cleanup(stop)
	return stop
}

func openCodeTestSocketName(home string, pid int) string {
	return path.Join(home, ".phroura", "run", "opencode", strconv.Itoa(pid)+".sock")
}

func TestOpenCodeModelSnapshotRequiresAgreement(t *testing.T) {
	home, pid := t.TempDir(), os.Getpid()
	state := &serveState{cli: &cli{env: Env{HomeDir: func() (string, error) { return home, nil }, Getuid: os.Getuid}}}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/session/ses_test" {
			t.Errorf("unexpected resource %s", r.URL.Path)
		}
		fmt.Fprint(w, `{"data":{"id":"ses_test","model":{"providerID":"local","id":"one","variant":"default"}}}`)
	}))
	t.Cleanup(server.Close)
	client, err := newOpenCodeClient(server.URL, "")
	if err != nil {
		t.Fatal(err)
	}
	pane := openCodePane{client: client, tuiPID: pid, modelBridge: true}
	for _, tc := range []struct{ name, current, reason string }{
		{"same default", `{"id":"local/one"}`, ""},
		{"native staged variant", `{"id":"local/one","effort":"deep"}`, proto.ChatReasonModelConflict},
		{"native staged model", `{"id":"local/two"}`, proto.ChatReasonModelConflict},
		{"malformed id", `{"id":"local/invalid id"}`, proto.ChatReasonUnknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reply := fmt.Sprintf(`{"version":1,"binding":%q,"models":[],"current":%s}`, strings.Repeat("a", 64), tc.current)
			stop := serveTestSocket(t, openCodeTestSocketName(home, pid), reply)
			defer stop()
			got := state.openCodeModelSnapshot(t.Context(), pane, "ses_test", true)
			// A disagreement still tells the TUI's selection, for adopting it (ADR-0080).
			told := tc.reason == "" || tc.reason == proto.ChatReasonModelConflict
			if !got.ValidLive() || got.Reason != tc.reason || (got.Current != nil) != told || told && got.Binding == "" {
				t.Fatalf("current snapshot = %+v", got)
			}
		})
	}
}

func TestReadOpenCodeHomeRoute(t *testing.T) {
	home := t.TempDir()
	env := Env{HomeDir: func() (string, error) { return home, nil }, Getuid: os.Getuid}
	pid := os.Getpid()
	for _, tc := range []struct {
		name, state string
		ok          bool
	}{
		{name: "absent", ok: true},
		{name: "idle", state: proto.StateIdle, ok: true},
		{name: "running", state: proto.StateRunning},
		{name: "waiting", state: proto.StateWaiting},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const tmux = "/tmp/tmux-fixture"
			reply := fmt.Sprintf(`{"version":1,"pid":%d,"pane":"%%3","tmux":%q`, pid, tmux)
			if tc.state != "" {
				reply += fmt.Sprintf(`,"state":%q`, tc.state)
			}
			serveTestSocket(t, openCodeTestSocketName(home, pid), reply+"}")
			route, ok := readOpenCodeRoute(t.Context(), env, pid, "%3", tmux, false, openCodeRouteTimeout)
			if ok != tc.ok || ok && (route.State != tc.state || route.SessionID != "") {
				t.Fatalf("home route: state=%q session=%q ok=%t", route.State, route.SessionID, ok)
			}
		})
	}
}

func TestOpenCodeSubmitCall(t *testing.T) {
	home := t.TempDir()
	env := Env{HomeDir: func() (string, error) { return home, nil }, Getuid: os.Getuid}
	pid := os.Getpid()
	const text = "multiline <chat>\n你好 👋 \"quoted\""
	for _, tc := range []struct {
		name, reply string
		want        openCodeSubmitReply
		ok          bool
	}{
		{name: "sent", reply: `{"version":1,"sent":true,"sessionID":"ses_new"}` + "\n", want: openCodeSubmitReply{Sent: true}, ok: true},
		{name: "changed", reply: `{"version":1,"sent":false,"reason":"changed"}` + "\n", want: openCodeSubmitReply{Reason: "changed"}, ok: true},
		{name: "wrong version", reply: `{"version":2,"sent":true,"sessionID":"ses_new"}` + "\n"},
		{name: "invalid ID", reply: `{"version":1,"sent":true,"sessionID":"ses_"}` + "\n"},
		{name: "missing sent", reply: `{"version":1,"reason":"changed"}` + "\n"},
		{name: "invalid JSON", reply: "{\n"},
		{name: "missing newline", reply: `{"version":1,"sent":true,"sessionID":"ses_new"}`},
		{name: "oversized", reply: strings.Repeat(" ", maxOpenCodeMetadata) + `{"version":1,"sent":true,"sessionID":"ses_new"}` + "\n"},
		{name: "no reply"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			seen := make(chan bool, 1)
			serveTestSocketWith(t, openCodeTestSocketName(home, pid), func(conn net.Conn) {
				r := bufio.NewReader(conn)
				op, err := r.ReadByte()
				line, readErr := r.ReadBytes('\n')
				var request struct{ Text string }
				seen <- err == nil && op == 2 && readErr == nil && json.Unmarshal(line, &request) == nil && request.Text == text
				_, _ = io.WriteString(conn, tc.reply)
			})
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			got, ok := openCodeSubmitCall(ctx, env, pid, text)
			if got != tc.want || ok != tc.ok {
				t.Fatalf("submit reply = %+v, %t; want %+v, %t", got, ok, tc.want, tc.ok)
			}
			select {
			case valid := <-seen:
				if !valid {
					t.Fatal("wrong submit operation or text")
				}
			default:
				t.Fatal("submit request did not reach the socket")
			}
		})
	}
}

func TestOpenCodeSubmitDeadline(t *testing.T) {
	home := t.TempDir()
	env := Env{HomeDir: func() (string, error) { return home, nil }, Getuid: os.Getuid}
	pid := os.Getpid()
	readErr := make(chan error, 1)
	serveTestSocketWith(t, openCodeTestSocketName(home, pid), func(conn net.Conn) {
		r := bufio.NewReader(conn)
		_, _ = r.ReadBytes('\n')
		// The plugin stays silent. The caller closes before the fixture's deadline.
		_, err := r.ReadByte()
		readErr <- err
	})
	ctx, cancel := context.WithTimeout(t.Context(), 80*time.Millisecond)
	defer cancel()
	if _, ok := openCodeSubmitCall(ctx, env, pid, "fixture"); ok {
		t.Fatal("accepted a silent socket")
	}
	select {
	case err := <-readErr:
		if err != io.EOF {
			t.Fatalf("the caller did not close on its own deadline: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("the socket never received the request")
	}
}

func TestOpenCodePluginSocketChecks(t *testing.T) {
	home := t.TempDir()
	uid := os.Getuid()
	env := Env{HomeDir: func() (string, error) { return home, nil }, Getuid: os.Getuid}
	for _, tc := range []struct {
		name          string
		dir, socket   os.FileMode
		pid, ownerUID int
	}{
		{"directory mode", 0750, 0600, os.Getpid(), uid},
		{"socket mode", 0700, 0640, os.Getpid(), uid},
		{"wrong owner", 0700, 0600, os.Getpid(), uid + 1},
		{"wrong peer PID", 0700, 0600, os.Getpid() + 1, uid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			name := openCodeTestSocketName(home, tc.pid)
			operations := make(chan byte, 2)
			stop := serveTestSocketWith(t, name, func(conn net.Conn) {
				if op, err := bufio.NewReader(conn).ReadByte(); err == nil {
					operations <- op
				}
			})
			for file, mode := range map[string]os.FileMode{path.Dir(name): tc.dir, name: tc.socket} {
				if err := os.Chmod(file, mode); err != nil {
					t.Fatal(err)
				}
			}
			caller := env
			caller.Getuid = func() int { return tc.ownerUID }
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			if _, ok := openCodeRouteCall(ctx, caller, tc.pid, false); ok {
				t.Fatal("route accepted an unchecked socket")
			}
			if _, ok := openCodeSubmitCall(ctx, caller, tc.pid, "fixture"); ok {
				t.Fatal("submit accepted an unchecked socket")
			}
			stop()
			if len(operations) != 0 {
				t.Fatal("a request reached an unchecked socket")
			}
		})
	}
}

func TestOpenCodePluginPeerUID(t *testing.T) {
	name := openCodeTestSocketName(t.TempDir(), os.Getpid())
	serveTestSocketWith(t, name, func(net.Conn) {})
	conn, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: name, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if !openCodePeer(conn, os.Getpid(), os.Getuid()) || openCodePeer(conn, os.Getpid(), os.Getuid()+1) {
		t.Fatal("peer check did not require the expected UID")
	}
}

func TestOpenCodePaneStateGrace(t *testing.T) {
	home := t.TempDir()
	pid := os.Getpid()
	name := openCodeTestSocketName(home, pid)
	now := time.Unix(1_800_000_000, 0)
	env := Env{HomeDir: func() (string, error) { return home, nil }, Getuid: os.Getuid, ProcRoot: "/proc",
		Now: func() time.Time { return now }}
	cache := &agentStateCache{}
	read := func() (string, string) {
		return openCodeAgent{}.ReadPaneState(t.Context(), env, cache, pid, "%3", "")
	}
	route := func(session, state string) string {
		return fmt.Sprintf(`{"version":1,"pid":%d,"pane":"%%3","tmux":"/tmp/tmux-1/default","sessionID":%q,"state":%q}`, pid, session, state)
	}

	stop := serveTestSocket(t, name, route("ses_one", proto.StateRunning))
	if state, id := read(); state != proto.StateRunning || id != "ses_one" {
		t.Fatalf("live route: %q %q", state, id)
	}
	stop()
	now = now.Add(openCodeRouteGrace - time.Second)
	if state, id := read(); state != proto.StateRunning || id != "ses_one" {
		t.Fatalf("a missed read within grace: %q %q", state, id)
	}
	now = now.Add(2 * time.Second)
	if state, id := read(); state != "" || id != "" {
		t.Fatalf("a TUI silent past grace: %q %q", state, id)
	}

	stop = serveTestSocket(t, name, route("ses_one", proto.StateIdle))
	if state, id := read(); state != proto.StateIdle || id != "ses_one" {
		t.Fatalf("route back: %q %q", state, id)
	}
	stop()
	stop = serveTestSocket(t, name, fmt.Sprintf(`{"version":1,"pid":%d,"pane":"%%3","tmux":"/tmp/tmux-1/default"}`, pid))
	now = now.Add(time.Second)
	if state, id := read(); state != "" || id != "" {
		t.Fatalf("the home screen was not taken at once: %q %q", state, id)
	}
	stop()
	now = now.Add(time.Second)
	if state, id := read(); state != "" || id != "" {
		t.Fatalf("a missed read brought back a conversation the TUI had left: %q %q", state, id)
	}
	if state, id := (openCodeAgent{}).ReadPaneState(t.Context(), env, nil, pid, "%3", ""); state != "" || id != "" {
		t.Fatalf("no cache: %q %q", state, id)
	}
}
