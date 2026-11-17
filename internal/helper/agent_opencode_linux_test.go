package helper

import (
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
			if n, _ := conn.Read(make([]byte, 4096)); n > 0 {
				_, _ = io.WriteString(conn, reply+"\n")
			}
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

func TestOpenCodePaneStateGrace(t *testing.T) {
	home := t.TempDir()
	pid := os.Getpid()
	name := path.Join(home, ".phroura", "run", "opencode", strconv.Itoa(pid)+".sock")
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
