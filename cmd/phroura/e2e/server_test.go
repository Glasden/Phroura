package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"phroura/internal/sshx"
)

const (
	// markerFile, in the home directory, says the account is the scenarios'
	// to wreck (see the package's documentation).
	markerFile = ".phroura-e2e"
	// helper is the deployed helper, as a shell on the server spells it.
	helper = `"$HOME/.phroura/bin/phroura"`
	// paneDir holds what commands run in panes leave.
	paneDir = `"$HOME/e2e"`
	// runTimeout bounds one command of the control connection.
	runTimeout = 20 * time.Second
)

// server is the test host, seen over a control connection of the scenario's
// own: past the relay, and up while the terminal's connection is down.
type server struct {
	t      *testing.T
	client *ssh.Client
	panes  int
}

// dialServer connects to the test host and refuses an account without the
// marker file.
func dialServer(t *testing.T) *server {
	t.Helper()
	cfg, err := sshx.LoadConfig(*sshConfig)
	if err != nil {
		t.Fatalf("reading -config: %v", err)
	}
	hc, err := cfg.Target(*testHost)
	if err != nil {
		t.Fatalf("-host: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), waitLong)
	defer cancel()
	client, err := sshx.Dial(ctx, cfg, hc, sshx.DialOptions{})
	if err != nil {
		t.Fatalf("connecting to the test host: %v", err)
	}
	t.Cleanup(func() { client.Close() })
	s := &server{t: t, client: client}
	if _, code, err := s.run(`test -f "$HOME/` + markerFile + `"`); err != nil {
		t.Fatal(err)
	} else if code != 0 {
		out, _, _ := s.run("id -un")
		t.Fatalf("refusing to run: the account %q on %s has no ~/%s, so it may be someone's (see the package's documentation)", strings.TrimSpace(out), *testHost, markerFile)
	}
	return s
}

// reset gives the scenario a clean account: no tmux server, no channel A
// files, nothing the last scenario left. The helper stays: uploading it is
// what TestHelperDeploy is for.
func (s *server) reset() {
	s.t.Helper()
	s.must(`tmux kill-server 2>/dev/null; rm -rf "$HOME/.phroura/run" "$HOME/.phroura/uploads" "$HOME/.phroura/shots" "$HOME/.phroura/spawn" ` + paneDir + `; mkdir -p ` + paneDir)
}

// run runs a shell command on the server, outside tmux, and returns what it
// printed and its exit code. The error is the command not having run.
func (s *server) run(cmd string) (string, int, error) {
	sess, err := s.client.NewSession()
	if err != nil {
		return "", -1, fmt.Errorf("running %q: %w", cmd, err)
	}
	defer sess.Close()
	type result struct {
		out []byte
		err error
	}
	done := make(chan result, 1)
	go func() {
		out, err := sess.CombinedOutput(cmd)
		done <- result{out, err}
	}()
	select {
	case res := <-done:
		var exit *ssh.ExitError
		switch {
		case res.err == nil:
			return string(res.out), 0, nil
		case errors.As(res.err, &exit):
			return string(res.out), exit.ExitStatus(), nil
		}
		return string(res.out), -1, fmt.Errorf("running %q: %w", cmd, res.err)
	case <-time.After(runTimeout):
		return "", -1, fmt.Errorf("running %q: no end after %v", cmd, runTimeout)
	}
}

// must runs a command that has to succeed.
func (s *server) must(cmd string) string {
	s.t.Helper()
	out, code, err := s.run(cmd)
	if err != nil {
		s.t.Fatal(err)
	}
	if code != 0 {
		s.t.Fatalf("%q exited with %d: %s", cmd, code, out)
	}
	return out
}

// asSession runs a command that has to succeed as a second shell in the
// session would, while its pane is busy: outside the pane, with the TMUX value
// the session's panes have, by which the helper knows its caller (only a
// child's parent may close it, ADR-0027).
func (s *server) asSession(session, cmd string) string {
	s.t.Helper()
	return s.must(`t=$(tmux display-message -p -t ` + paneTarget(session) + ` '#{socket_path},#{pid},#{session_id}') && TMUX="${t%,*},${t##*\$}" ` + cmd)
}

// until waits for desc: cond of the server's state, polled.
func (s *server) until(desc string, cond func() bool) {
	s.t.Helper()
	deadline := time.Now().Add(waitLong)
	for !cond() {
		if time.Now().After(deadline) {
			s.t.Fatalf("timeout waiting for %s on the server", desc)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// helperVersion is the version of the helper deployed.
func (s *server) helperVersion() string {
	s.t.Helper()
	var v struct {
		Version string `json:"version"`
	}
	out := s.must(helper + " version --json")
	if err := json.Unmarshal([]byte(out), &v); err != nil {
		s.t.Fatalf("version --json said %q: %v", out, err)
	}
	return v.Version
}

// screen is what a session's pane holds, its scrollback too, with wrapped
// lines joined.
func (s *server) screen(session string) string {
	s.t.Helper()
	return s.must("tmux capture-pane -p -J -S - -t " + paneTarget(session))
}

// clients is how many tmux clients are attached to session.
func (s *server) clients(session string) int {
	s.t.Helper()
	out := s.must("tmux list-clients -F x -t " + shellQuote("="+session))
	return strings.Count(out, "x")
}

// hasSession says whether tmux has session.
func (s *server) hasSession(session string) bool {
	s.t.Helper()
	_, code, err := s.run("tmux has-session -t " + shellQuote("="+session))
	if err != nil {
		s.t.Fatal(err)
	}
	return code == 0
}

// paneCmd is a command running in a tmux pane.
type paneCmd struct {
	s   *server
	id  int
	cmd string
	in  string
}

// inPane runs cmd in the session's shell as an agent's Bash tool would: in
// the pane, its helper finding the pane by the environment, and its output
// going to a file rather than the terminal (AGENTS.md pitfalls).
func (s *server) inPane(session, cmd string) *paneCmd {
	s.t.Helper()
	s.panes++
	c := &paneCmd{s: s, id: s.panes, cmd: cmd, in: session}
	line := fmt.Sprintf(`{ %s; } > %s 2>&1; echo $? > %s`, cmd, c.file("out"), c.file("rc"))
	s.must("tmux send-keys -t " + paneTarget(session) + " -l " + shellQuote(line))
	s.must("tmux send-keys -t " + paneTarget(session) + " Enter")
	return c
}

func (c *paneCmd) file(ext string) string {
	return fmt.Sprintf(`"$HOME/e2e/%d.%s"`, c.id, ext)
}

// wait waits for the command to end and returns its exit code and output.
func (c *paneCmd) wait() (int, string) {
	c.s.t.Helper()
	deadline := time.Now().Add(waitLong)
	for {
		out, _, err := c.s.run("cat " + c.file("rc") + " 2>/dev/null")
		if err != nil {
			c.s.t.Fatal(err)
		}
		if code, err := strconv.Atoi(strings.TrimSpace(out)); err == nil {
			return code, c.s.must("cat " + c.file("out"))
		}
		if time.Now().After(deadline) {
			c.s.t.Fatalf("%q did not end in %s; its pane holds:\n%s", c.cmd, c.in, c.s.screen(c.in))
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// expect waits for the command to end with the exit code want and returns
// its output.
func (c *paneCmd) expect(want int) string {
	c.s.t.Helper()
	code, out := c.wait()
	if code != want {
		c.s.t.Fatalf("%q exited with %d, want %d: %s", c.cmd, code, want, out)
	}
	return out
}

// page is a web page on the server's loopback, which the scenario serves
// itself over the control connection: it needs nothing installed there, and
// the scenario learns that a request came through the terminal's tunnel.
type page struct {
	port int
	hits chan string
}

const pageBody = `<!doctype html><title>phroura e2e</title><h1>phroura e2e page</h1>`

// servePage starts a page, for the rest of the scenario.
func (s *server) servePage() *page {
	s.t.Helper()
	return s.serveBody(pageBody)
}

// serveBody starts a page of the given body, for the rest of the scenario.
func (s *server) serveBody(body string) *page {
	s.t.Helper()
	l, err := s.client.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		s.t.Fatalf("listening on the server: %v", err)
	}
	s.t.Cleanup(func() { l.Close() })
	p := &page{port: l.Addr().(*net.TCPAddr).Port, hits: make(chan string, 64)}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case p.hits <- r.URL.Path:
		default:
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write([]byte(body))
	})}
	go srv.Serve(l)
	return p
}

// loaded waits for a request of the page's path, the page loading.
func (p *page) loaded(t *testing.T) {
	t.Helper()
	timer := time.NewTimer(waitLong)
	defer timer.Stop()
	for {
		select {
		case path := <-p.hits:
			if path == "/" {
				return
			}
		case <-timer.C:
			t.Fatalf("no request came for the page on port %d", p.port)
		}
	}
}

// isPNG says whether a file on the server is a PNG with something in it.
func (s *server) isPNG(file string) bool {
	s.t.Helper()
	head := s.must("head -c 8 " + file + " | od -An -tx1")
	return bytes.Equal(bytes.Join(bytes.Fields([]byte(head)), nil), []byte("89504e470d0a1a0a"))
}

// paneTarget is the target of a session's active pane. "=name" alone does
// not name a session where tmux takes a pane.
func paneTarget(session string) string { return shellQuote("=" + session + ":") }

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
