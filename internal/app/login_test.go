package app

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"maps"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"

	"phroura/internal/conn"
	"phroura/internal/deploy"
	"phroura/internal/localstate"
	"phroura/internal/proto"
	"phroura/internal/sshx"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/view"
)

// A deliberately fake passphrase: never include captured output in a
// failure message, even when a scan finds it.
const fakePassphrase = "FAKE_KEY_PASSPHRASE_SENTINEL_51e0"

// TestPassphrasePrompt checks the passphrase dialog end to end: the dial's
// callback opens it, focused on the masked field; what the user types goes
// to the dial once and leaves the model; a second ask is marked a retry;
// Esc answers none, and the failure says the key stayed locked. The
// passphrase reaches no text on screen, log, activity, notice or detail
// (AGENTS.md invariant 3).
func TestPassphrasePrompt(t *testing.T) {
	h := newHarness(t)
	logs := recordAppSentinels(t, h.a, h.p)
	h.a.m.Start = true
	const file = "/home/u/.ssh/id_ed25519"
	answers := make(chan string, 4)
	h.a.o.Dial = func(ctx context.Context) (*ssh.Client, error) {
		req := sshx.PassphraseRequest{File: file, Target: "it", Attempt: 1}
		for ; ; req.Attempt++ {
			p, err := h.a.askPassphrase(ctx, req)
			if err != nil {
				return nil, &sshx.PassphraseError{Target: req.Target, File: req.File, Canceled: true}
			}
			answers <- string(p)
		}
	}
	tx := locales.In("en")
	noSentinel := func(where string) {
		t.Helper()
		for _, s := range h.tt.Texts() {
			if strings.Contains(s, fakePassphrase) {
				t.Fatalf("the passphrase shows on screen %s", where)
			}
		}
	}
	h.a.Start()
	until(t, h.frame, func() bool { return h.a.m.Host.Passphrase != nil && h.tt.HasText(tx.PassphraseTitle()) })
	h.frame()
	if p := h.a.m.Host.Passphrase; p.Retry || p.File != file || p.Target != "it" || !h.tt.Focused(tx.PassphraseLabel()) {
		t.Fatalf("prompt %+v, texts %q", *p, h.tt.Texts())
	}
	if !h.tt.HasText(tx.ConnNeedPassphrase()) {
		t.Fatalf("the status bar does not say the key waits: %q", h.tt.Texts())
	}
	h.tt.Type(fakePassphrase)
	h.tt.Frame()
	noSentinel("while typed")
	h.tt.Key(0, ui.KeyEnter)
	h.tt.Frame()
	if got := <-answers; got != fakePassphrase {
		t.Fatal("the dial did not get what was typed")
	}
	// The dial asks again: the first one was wrong.
	until(t, h.frame, func() bool { p := h.a.m.Host.Passphrase; return p != nil && p.Retry })
	h.frame()
	if p := h.a.m.Host.Passphrase; p.Value != "" || p.Checking || !h.tt.HasText(tx.PassphraseWrong()) {
		t.Fatalf("retry prompt: checking %v, texts %q", p.Checking, h.tt.Texts())
	}
	noSentinel("on retry")
	h.tt.Key(0, ui.KeyEscape)
	until(t, h.frame, func() bool { return h.a.m.Host.State == view.ConnDisconnected })
	h.frame()
	m := h.a.m
	if m.Host.Passphrase != nil || m.Host.Problem != view.ProblemPassphrase || m.Host.Detail == nil || len(answers) != 0 {
		t.Fatalf("after cancel: problem %v, prompt %v, detail %v", m.Host.Problem, m.Host.Passphrase != nil, m.Host.Detail != nil)
	}
	if strings.Contains(fmt.Sprintf("%+v", *m.Host.Detail), fakePassphrase) {
		t.Fatal("the passphrase is in the details")
	}
	noSentinel("after cancel")
	checkAppSentinels(t, h.a, logs, fakePassphrase)
}

// TestPassphraseDroppedWithDial checks that the prompt lasts only as long
// as a dial waits for it: a state that is no dial, the dial's end and the
// window closing close it and answer the callback with none; an ask that
// comes after its dial ended shows nothing.
func TestPassphraseDroppedWithDial(t *testing.T) {
	p := &fakePlatform{}
	a := New(Options{Host: "it", Session: "one", Platform: p})
	t.Cleanup(func() { a.Shutdown(); a.Teardown(time.Second); p.drain() })
	start := func(dial context.Context) <-chan error {
		done := make(chan error, 1)
		go func() {
			b, err := a.askPassphrase(dial, sshx.PassphraseRequest{File: "/k", Target: "it", Attempt: 1})
			if len(b) != 0 {
				err = errors.New("a passphrase came back")
			}
			done <- err
		}()
		return done
	}
	ask := func(dial context.Context) <-chan error {
		before := a.m.Host.Passphrase
		done := start(dial)
		until(t, p.drain, func() bool { return a.m.Host.Passphrase != nil && a.m.Host.Passphrase != before })
		return done
	}
	dial := context.Background()
	done := ask(dial)
	a.onState(conn.State{Kind: conn.Connecting})
	a.onState(conn.State{Kind: conn.Reconnecting, Attempts: 1})
	if a.m.Host.Passphrase == nil {
		t.Fatal("a dial in progress lost its prompt")
	}
	prompt := a.m.Host.Passphrase
	prompt.Value = fakePassphrase
	a.onState(conn.State{Kind: conn.Reconnecting, Attempts: 1, NextRetry: time.Now().Add(time.Second)})
	if a.m.Host.Passphrase != nil || prompt.Value != "" {
		t.Fatal("the prompt outlived its dial")
	}
	if err := <-done; !errors.Is(err, errNoPassphrase) {
		t.Fatalf("callback returned %v", err)
	}
	// The dial ends while the prompt waits: it goes along.
	ended, end := context.WithCancel(context.Background())
	done = ask(ended)
	end()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("callback of an ended dial returned %v", err)
	}
	until(t, p.drain, func() bool { return a.m.Host.Passphrase == nil })
	// An ask whose dial ended before the UI saw it shows nothing.
	done = start(ended)
	until(t, p.drain, func() bool { return len(done) == 1 })
	p.drain()
	if a.m.Host.Passphrase != nil {
		t.Fatal("an ended dial's ask opened the dialog")
	}
	// No while unlocking: the same dial's next ask gets none at once; a
	// new dial (Retry) asks again.
	declined, stopDeclined := context.WithCancel(context.Background())
	defer stopDeclined()
	done = ask(declined)
	a.m.Host.Passphrase.Value = fakePassphrase
	a.do(view.Action{Kind: view.DoPassphrase})
	a.do(view.Action{Kind: view.DoPassphraseCancel})
	<-done
	if a.m.Host.Passphrase != nil {
		t.Fatal("cancel while unlocking left the dialog")
	}
	done = start(declined)
	until(t, p.drain, func() bool { return len(done) == 1 })
	p.drain()
	if err := <-done; !errors.Is(err, errNoPassphrase) || a.m.Host.Passphrase != nil {
		t.Fatalf("the declined dial asked again: %v", err)
	}
	retry, stop := context.WithCancel(context.Background())
	defer stop()
	done = ask(retry)
	a.do(view.Action{Kind: view.DoPassphraseCancel})
	if err := <-done; !errors.Is(err, errNoPassphrase) {
		t.Fatalf("cancel returned %v", err)
	}
	// A second ask replaces the first, which gets none.
	first := ask(dial)
	second := ask(dial)
	if err := <-first; !errors.Is(err, errNoPassphrase) {
		t.Fatalf("replaced callback returned %v", err)
	}
	a.Shutdown()
	if a.m.Host.Passphrase != nil {
		t.Fatal("the prompt outlived the window")
	}
	if err := <-second; !errors.Is(err, errNoPassphrase) {
		t.Fatalf("callback after shutdown returned %v", err)
	}
	// Asked after the window closed, the callback does not wait.
	late := make(chan error, 1)
	go func() {
		_, err := a.askPassphrase(dial, sshx.PassphraseRequest{File: "/k", Target: "it", Attempt: 1})
		late <- err
	}()
	until(t, p.drain, func() bool { return len(late) == 1 })
	if a.m.Host.Passphrase != nil {
		t.Fatal("a prompt opened after shutdown")
	}
}

func hostKey(t *testing.T) ssh.PublicKey {
	t.Helper()
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	key, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

// TestUnknownHostKeyTrust checks ADR-0012 in the app: the first
// connection's unknown host key opens the details by itself, focused on
// Cancel; trusting it appends the key the dial was shown to known_hosts
// and connects afresh; a write that fails says so and does not connect.
func TestUnknownHostKeyTrust(t *testing.T) {
	tx := locales.In("en")
	for _, tc := range []struct {
		name  string
		file  func(dir string) string
		wrote bool
	}{
		{"trusted", func(dir string) string { return filepath.Join(dir, "new", "known_hosts") }, true},
		{"write fails", func(dir string) string {
			blocker := filepath.Join(dir, "blocker")
			if err := os.WriteFile(blocker, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			return filepath.Join(blocker, "known_hosts")
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			key := hostKey(t)
			file := tc.file(t.TempDir())
			unknown := &sshx.UnknownHostError{Host: "[it.example]:2222", KeyType: key.Type(), Fingerprint: ssh.FingerprintSHA256(key), Key: key, File: file}
			h := newHarness(t)
			h.a.m.Start = true
			reconnects := 0
			h.a.o.Reconnect = func() { reconnects++ }
			h.a.o.Dial = func(context.Context) (*ssh.Client, error) { return nil, fmt.Errorf("dial: %w", unknown) }
			h.a.Start()
			until(t, h.frame, func() bool { return h.a.m.Host.State == view.ConnDisconnected })
			h.frame()
			h.frame()
			d := h.a.m.Host.Detail
			if h.a.m.Host.Problem != view.ProblemHostKey || d == nil || d.Key == nil || d.Key.Ask || !d.Key.Trustable() ||
				d.Key.Fingerprint != unknown.Fingerprint || d.Key.Host != unknown.Host || d.Key.File != file {
				t.Fatalf("problem %v, detail %+v", h.a.m.Host.Problem, d)
			}
			if !h.tt.HasText(tx.HostKeyTrustTitle("it")) || !h.tt.HasText(unknown.Fingerprint) || !h.tt.Focused(tx.DialogCancel()) {
				t.Fatalf("the trust dialog did not open on Cancel: %q", h.tt.Texts())
			}
			if err := h.tt.Click(tx.HostKeyTrust()); err != nil {
				t.Fatal(err)
			}
			h.tt.Frame()
			until(t, h.frame, func() bool { return !d.Key.Trusting })
			b, err := os.ReadFile(file)
			switch {
			case tc.wrote && (err != nil || string(b) != knownhosts.Line([]string{unknown.Host}, key)+"\n" || reconnects != 1 || d.Key.TrustFailed):
				t.Fatalf("known_hosts %q (%v), %d reconnects, failed %v", b, err, reconnects, d.Key.TrustFailed)
			case !tc.wrote && (err == nil || reconnects != 0 || !d.Key.TrustFailed):
				t.Fatalf("%d reconnects, failed %v", reconnects, d.Key.TrustFailed)
			}
			if !tc.wrote {
				h.frame()
				if !h.tt.HasText(tx.HostKeyTrust()) {
					t.Fatalf("no second chance: %q", h.tt.Texts())
				}
			}
		})
	}
}

// TestHostKeyNotTrusted checks the host keys the app never offers to
// trust (ADR-0012): a changed one, one ssh_config's StrictHostKeyChecking
// forbids adding, one with no known_hosts file to add it to; and that a
// reconnection's unknown key waits for the user to open the details.
func TestHostKeyNotTrusted(t *testing.T) {
	key := hostKey(t)
	fp := ssh.FingerprintSHA256(key)
	file := filepath.Join(t.TempDir(), "known_hosts")
	for _, tc := range []struct {
		name      string
		err       error
		connected bool
		problem   view.ConnProblem
		trustable bool
	}{
		{"changed", &sshx.HostKeyMismatchError{Host: "it.example", KeyType: key.Type(), Fingerprint: fp, KnownFile: file, KnownLine: 3}, false, view.ProblemHostKeyChanged, false},
		{"strict", &sshx.UnknownHostError{Host: "it.example", KeyType: key.Type(), Fingerprint: fp, Key: key, File: file, Strict: true}, false, view.ProblemHostKey, false},
		{"no file", &sshx.UnknownHostError{Host: "it.example", KeyType: key.Type(), Fingerprint: fp, Key: key}, false, view.ProblemHostKey, false},
		{"reconnection", &sshx.UnknownHostError{Host: "it.example", KeyType: key.Type(), Fingerprint: fp, Key: key, File: file}, true, view.ProblemHostKey, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &fakePlatform{}
			reconnects := 0
			a := New(Options{Host: "it", Session: "one", Platform: p, Reconnect: func() { reconnects++ }})
			t.Cleanup(func() { a.Shutdown(); a.Teardown(time.Second); p.drain() })
			a.connected = tc.connected
			a.onState(conn.State{Kind: conn.Disconnected, Reason: conn.Failure, Err: tc.err})
			d := a.m.Host.Detail
			if a.m.Host.Problem != tc.problem || d == nil || d.Key == nil || d.Key.Ask || d.Key.Trustable() != tc.trustable || d.Key.Fingerprint != fp {
				t.Fatalf("problem %v, detail %+v", a.m.Host.Problem, d)
			}
			a.do(view.Action{Kind: view.DoTrustHostKey})
			until(t, p.drain, func() bool { return !d.Key.Trusting })
			_, err := os.Stat(file)
			if tc.trustable {
				// Connected once, the trusted key retries through the
				// manager, not afresh.
				if err != nil || reconnects != 0 {
					t.Fatalf("known_hosts %v, %d reconnects", err, reconnects)
				}
				return
			}
			if err == nil || reconnects != 0 {
				t.Fatalf("an untrustable key was trusted: %d reconnects", reconnects)
			}
		})
	}
}

// TestRememberedTabs checks the first connection's tabs (DESIGN §9.14):
// those remembered for the host that still run reopen in their order,
// the shown one first and the rest once the helper is checked (ADR-0005's
// order); Session when none is left, or first when asked for; and the
// tabs are told to the shell once they are open, not before.
func TestRememberedTabs(t *testing.T) {
	for _, tc := range []struct {
		name    string
		tabs    []string
		shown   string
		running []string
		session string
		given   bool
		mounted []string
		want    string
	}{
		{"reopen", []string{"two", "gone", "three"}, "three", []string{"one", "two", "three"}, "one", false, []string{"two", "three"}, "three"},
		{"shown gone", []string{"two", "three"}, "gone", []string{"two", "three"}, "one", false, []string{"two", "three"}, "two"},
		{"session given", []string{"two", "three"}, "three", []string{"two", "three"}, "one", true, []string{"two", "three", "one"}, "one"},
		{"given and kept", []string{"two", "three"}, "three", []string{"two", "three"}, "two", true, []string{"two", "three"}, "two"},
		{"none left", []string{"gone"}, "gone", []string{"one"}, "one", false, []string{"one"}, "one"},
		{"none kept", nil, "", []string{"one", "two"}, "one", false, []string{"one"}, "one"},
		// tmux says there are none: missing, or no server (it exits non-zero).
		{"tmux none", []string{"two", "three"}, "three", nil, "one", false, []string{"one"}, "one"},
		// The listing failed, the connection with it perhaps: all of them,
		// for the next connection to restore if this one is gone.
		{"list failed", []string{"two", "gone", "three"}, "three", nil, "one", false, []string{"two", "gone", "three"}, "three"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newReconnectSSH(t)
			s.running = tc.running
			s.listExit = map[string]uint32{"tmux none": 127}[tc.name]
			s.listDrop = tc.name == "list failed"
			h := newReconnectApp(t, s.dial)
			sessions := make([]proto.TmuxSession, 0, len(tc.running))
			for i, name := range tc.running {
				sessions = append(sessions, tmuxSession(name, "/home/u/project", i+1))
			}
			h.snap = &proto.TmuxSnapshot{Sessions: sessions}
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
			h.a.o.Session, h.a.o.SessionGiven = tc.session, tc.given
			h.a.o.LoadTabs = func(done func(localstate.Tabs)) {
				done(localstate.Tabs{Sessions: slices.Clone(tc.tabs), Shown: tc.shown})
			}
			var told [][]string
			h.a.o.TabsChanged = func(tabs localstate.Tabs) {
				told = append(told, append(slices.Clone(tabs.Sessions), "shown:"+tabs.Shown))
			}
			h.a.Start()
			h.a.AfterFrame()
			// The shown tab opens at once; the others wait for the helper.
			until(t, h.p.drain, func() bool { tab := h.a.terminals[tc.want]; return tab != nil && tab.term != nil })
			for _, name := range tc.mounted {
				if name != tc.want && h.a.terminals[name] != nil && h.a.terminals[name].term != nil {
					t.Fatalf("%s opened before the helper's check", name)
				}
			}
			release()
			h.ready(t, nil, tc.mounted...)
			h.a.AfterFrame()
			if !reflect.DeepEqual(h.a.m.Mounted, tc.mounted) || h.a.m.Shown != tc.want {
				t.Fatalf("mounted %q, shown %q", h.a.m.Mounted, h.a.m.Shown)
			}
			for _, command := range s.sent() {
				if strings.Contains(command, "'gone'") && !s.listDrop {
					t.Fatalf("an ended session was opened: %q", s.sent())
				}
			}
			listed := slices.ContainsFunc(s.sent(), func(c string) bool { return strings.Contains(c, " list-sessions ") })
			if listed != (len(tc.tabs) > 0) {
				t.Fatalf("listed sessions %v: %q", listed, s.sent())
			}
			want := append(slices.Clone(tc.mounted), "shown:"+tc.want)
			if len(told) == 0 || !reflect.DeepEqual(told[len(told)-1], want) || slices.ContainsFunc(told, func(t []string) bool { return len(t) == 1 }) {
				t.Fatalf("told %q, want last %q", told, want)
			}
		})
	}
}

// TestRememberedTabsAfterLostConnection checks that a first connection
// lost before its tabs opened leaves them to the next one: the answer
// that comes for the lost one is ignored, the next asks again.
func TestRememberedTabsAfterLostConnection(t *testing.T) {
	s := newReconnectSSH(t)
	s.running = []string{"two", "three"}
	h := newReconnectApp(t, s.dial)
	h.snap = &proto.TmuxSnapshot{Sessions: []proto.TmuxSession{tmuxSession("two", "/p", 1), tmuxSession("three", "/p", 2)}}
	var loads []func(localstate.Tabs)
	h.a.o.LoadTabs = func(done func(localstate.Tabs)) { loads = append(loads, done) }
	h.a.Start()
	until(t, h.p.drain, func() bool { return len(loads) == 1 })
	old := h.a.current
	s.drop()
	until(t, h.p.drain, func() bool { return h.a.current != old && len(loads) == 2 })
	loads[0](localstate.Tabs{Sessions: []string{"gone"}, Shown: "gone"})
	if len(h.a.m.Mounted) != 0 || h.a.tabsReady {
		t.Fatalf("the lost connection's tabs opened: %q", h.a.m.Mounted)
	}
	loads[1](localstate.Tabs{Sessions: []string{"two", "three"}, Shown: "three"})
	h.ready(t, old, "two", "three")
	if !reflect.DeepEqual(h.a.m.Mounted, []string{"two", "three"}) || h.a.m.Shown != "three" || !h.a.tabsReady {
		t.Fatalf("mounted %q, shown %q", h.a.m.Mounted, h.a.m.Shown)
	}
}

// TestListSessionsBounded checks that listing the sessions gives up in
// time even when the server leaves the channel's opening unanswered.
func TestListSessionsBounded(t *testing.T) {
	saved := listTimeout
	listTimeout = 50 * time.Millisecond
	t.Cleanup(func() { listTimeout = saved })
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	config := &ssh.ServerConfig{NoClientAuth: true}
	config.AddHostKey(signer)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		server, err := ln.Accept()
		if err != nil {
			return
		}
		t.Cleanup(func() { server.Close() })
		// Never reads the channels: their openings stay unanswered.
		sc, _, requests, err := ssh.NewServerConn(server, config)
		if err == nil {
			go ssh.DiscardRequests(requests)
			_ = sc.Wait()
		}
	}()
	client, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Close() })
	cc, channels, requests, err := ssh.NewClientConn(client, ln.Addr().String(), &ssh.ClientConfig{User: "u", HostKeyCallback: ssh.InsecureIgnoreHostKey()})
	if err != nil {
		t.Fatal(err)
	}
	c := &connection{client: ssh.NewClient(cc, channels, requests), ctx: context.Background()}
	start := time.Now()
	if names := listSessions(c, "tmux list-sessions", proto.NewTmuxSep()); names != nil || time.Since(start) > 2*time.Second {
		t.Fatalf("listed %v after %v", names, time.Since(start))
	}
}

// TestTabMemoryFollowsTabs checks what the shell is told as tabs change:
// once per change, ended tabs left out, and nothing without tmux, whose
// tabs are login shells.
func TestTabMemoryFollowsTabs(t *testing.T) {
	p := &fakePlatform{}
	var told [][]string
	a := New(Options{Host: "it", Session: "one", Platform: p, TabsChanged: func(tabs localstate.Tabs) {
		told = append(told, append(slices.Clone(tabs.Sessions), "shown:"+tabs.Shown))
	}})
	t.Cleanup(func() { a.Shutdown(); a.Teardown(time.Second); p.drain() })
	a.m.Mounted, a.m.Shown = []string{"one", "two"}, "two"
	a.syncTabMemory()
	if len(told) != 0 {
		t.Fatal("told before the first connection's tabs opened")
	}
	a.tabsReady = true
	a.syncTabMemory()
	a.syncTabMemory()
	a.m.Ended["two"] = true
	a.syncTabMemory()
	a.m.Mounted = append(a.m.Mounted, "three")
	a.m.Shown = "three"
	a.syncTabMemory()
	want := [][]string{{"one", "two", "shown:two"}, {"one", "shown:"}, {"one", "three", "shown:three"}}
	if !reflect.DeepEqual(told, want) {
		t.Fatalf("told %q", told)
	}
	a.plainShell = true
	a.m.Mounted = []string{"login"}
	a.syncTabMemory()
	if len(told) != len(want) {
		t.Fatal("login shells were remembered")
	}
}

// TestParseSessionList reads the names a tab reopens by the way the snapshot gives
// them, whichever way this tmux prints a "$" (proto.TmuxPrinted).
func TestParseSessionList(t *testing.T) {
	sep := proto.NewTmuxSep()
	escaped := strings.ReplaceAll(sep, "$", `\$`)
	want := map[string]bool{"ph-a-1": true, `\$x`: true}
	for _, output := range []string{
		"ph-a-1" + escaped + "\n" + `\\$x` + escaped + "\n",
		"ph-a-1" + sep + "\n" + `\$x` + sep + "\n",
	} {
		if got := parseSessionList(output, sep); !maps.Equal(got, want) {
			t.Errorf("%q: %v, want %v", output, got, want)
		}
	}
}
