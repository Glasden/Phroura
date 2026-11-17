package helper

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"strconv"
	"strings"
	"testing"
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
