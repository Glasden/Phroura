package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"golang.org/x/crypto/ssh"

	"phroura/internal/chana"
	"phroura/internal/conn"
	"phroura/internal/localsettings"
	"phroura/internal/localstate"
	"phroura/internal/proto"
	"phroura/internal/sshx"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/uitest"
	"phroura/internal/ui/view"
)

func shellOptions(t *testing.T) ShellOptions {
	t.Helper()
	return ShellOptions{App: Options{
		Platform: &fakePlatform{}, Session: "ph-shell-1",
		ConfigPath: filepath.Join(t.TempDir(), "config"),
		Dial: func(ctx context.Context) (*ssh.Client, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		},
	}}
}

func testShell(t *testing.T, o ShellOptions) (*Shell, *fakePlatform) {
	t.Helper()
	s := NewShell(o)
	p := o.App.Platform.(*fakePlatform)
	t.Cleanup(func() { s.Shutdown(); s.Teardown(time.Second); p.drain() })
	return s, p
}

func writeRecent(t *testing.T, hosts ...localstate.Host) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "state.json")
	data, err := json.Marshal(map[string]any{"version": 1, "recentHosts": hosts})
	if err != nil {
		t.Fatal(err)
	}
	writeShellFile(t, path, string(data))
	return path
}

func writeShellFile(t *testing.T, path, data string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestShellStartup(t *testing.T) {
	for _, tc := range []struct {
		name, explicit, want string
		recent               []localstate.Host
	}{
		{name: "idle"},
		{name: "recent", want: "last", recent: []localstate.Host{
			{Target: "older", Used: time.Unix(1, 0)}, {Target: "last", Used: time.Unix(2, 0)},
		}},
		{name: "explicit", explicit: "override", want: "override", recent: []localstate.Host{{Target: "last"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o := shellOptions(t)
			o.Host, o.StatePath = tc.explicit, writeRecent(t, tc.recent...)
			s, p := testShell(t, o)
			s.Start()
			if tc.explicit != "" && (s.app == nil || s.app.o.Host != tc.explicit) {
				t.Fatal("explicit target waited for the host list")
			}
			s.Start()
			until(t, p.drain, func() bool { return s.Model().Hosts.Loaded })
			if tc.want == "" {
				m := s.Model()
				if s.app != nil || !m.Start || m.Host.State != view.ConnIdle || p.title != "" {
					t.Fatalf("idle: app=%p model=%+v title=%q", s.app, m.Host, p.title)
				}
				if !reflect.DeepEqual(m.Panes, defaultModel().Panes) || !reflect.DeepEqual(m.Settings, defaultModel().Settings) {
					t.Fatal("idle preferences differ from App defaults")
				}
			} else if s.app == nil || s.app.o.Host != tc.want || p.title != tc.want {
				t.Fatalf("app=%v, title=%q, want=%s", s.app, p.title, tc.want)
			}
		})
	}
}

func TestShellSelectionBeforeLoad(t *testing.T) {
	o := shellOptions(t)
	o.StatePath = writeRecent(t, localstate.Host{Target: "last"})
	entered, release := make(chan struct{}), make(chan struct{})
	o.openState = func(path string) (*localstate.State, error) {
		close(entered)
		<-release
		return localstate.Open(path)
	}
	s, p := testShell(t, o)
	s.Start()
	<-entered
	s.Model().Do(view.Action{Kind: view.DoConnect, Name: " chosen "})
	a := s.app
	close(release)
	until(t, p.drain, func() bool { return s.Model().Hosts.Loaded })
	if s.app != a || a.o.Host != "chosen" {
		t.Fatal("startup overrode the user's target")
	}
}

func TestShellSwitchAndSameTarget(t *testing.T) {
	s, p := testShell(t, shellOptions(t))
	s.Start()
	until(t, p.drain, func() bool { return s.Model().Hosts.Loaded })
	s.Connect("first")
	s.app.o.Connected()
	old := s.app
	old.m.Panes.Left, old.m.Panes.Right = 200, 300
	old.m.Panes.LeftHidden = true
	old.m.Page = view.PageSettings
	old.m.Settings.Agents[0].Command = "custom-command"
	panes, settings := old.m.Panes, old.m.Settings
	for _, state := range []view.ConnState{view.ConnConnecting, view.ConnConnected, view.ConnReconnecting} {
		old.m.Host.State = state
		s.Model().Do(view.Action{Kind: view.DoConnect, Name: "FIRST"})
		if s.app != old {
			t.Fatalf("same host rebuilt in state %v", state)
		}
	}
	workerStarted, workerCanceled := make(chan struct{}), make(chan struct{})
	old.worker(func() { close(workerStarted); <-old.ctx.Done(); close(workerCanceled) })
	<-workerStarted
	page := &fakePage{}
	old.rightTabs["preview"] = &previewTab{rightTabState: rightTabState{id: "preview"}, page: page, model: &view.Preview{}}
	s.Connect("second")
	// second joins first in the window and is shown (ADR-0088); first goes on
	// behind it.
	if s.app == old || old.shutdown || !slices.Equal(s.apps, []*App{old, s.app}) {
		t.Fatal("second did not join first")
	}
	// The window's preferences go along; the server's layer of the settings
	// does not (ADR-0086): second has none of its own yet, and first has.
	want := settings
	applyServerLayer(&want, localsettings.Server{})
	want.Server, want.Servers = "second", []view.ServerChoice{{Key: "first", Name: "first"}}
	if s.app.m.Panes != panes || s.app.m.Page != view.PageSettings || !reflect.DeepEqual(s.app.m.Settings, want) {
		t.Fatal("UI preferences were lost")
	}
	if c := s.app.m.ServerCard; c == nil || c.From.Key != "first" {
		t.Fatal("second did not ask which settings it takes")
	}
	if p.title != "second" {
		t.Fatalf("window title=%q", p.title)
	}
	second := s.app
	// Choosing first in the host list shows it again, connected as it is.
	s.Model().Do(view.Action{Kind: view.DoConnect, Name: "first"})
	if s.app != old || old.shutdown || p.title != "first" || old.m.Page != view.PageSettings {
		t.Fatalf("first was not shown again: title %q", p.title)
	}
	// Disconnecting it shuts it down on the UI thread, and shows second.
	old.m.Do(view.Action{Kind: view.DoDisconnectServer})
	if s.app != second || !old.shutdown || page.destroyed != 1 || old.m.Terminal != nil || len(s.apps) != 1 || p.title != "second" {
		t.Fatal("first was not shut down on the UI thread")
	}
	until(t, p.drain, func() bool {
		select {
		case <-workerCanceled:
			return true
		default:
			return false
		}
	})
	second.onState(conn.State{Kind: conn.Disconnected, Err: errors.New("failed")})
	s.Connect("SECOND")
	if s.app == second || !second.shutdown || s.app.o.Host != "SECOND" || len(s.apps) != 1 {
		t.Fatal("failed host was not rebuilt")
	}
}

func TestShellFirstConnectionAndTouch(t *testing.T) {
	o := shellOptions(t)
	o.StatePath = writeRecent(t)
	o.now = func() time.Time { return time.Unix(1234, 0).UTC() }
	o.App.Dial = func(context.Context) (*ssh.Client, error) { return nil, errors.New("failed") }
	connected := 0
	o.App.Connected = func() { connected++ }
	s, p := testShell(t, o)
	s.Start()
	until(t, p.drain, func() bool { return s.Model().Hosts.Loaded })
	s.Connect("new-host")
	until(t, p.drain, func() bool { return s.app.m.Host.State == view.ConnDisconnected })
	if !s.Model().Start || len(s.state.Recent()) != 0 {
		t.Fatal("failed connection left the start page or touched history")
	}
	s.app.onState(conn.State{Kind: conn.Connected})
	s.app.onState(conn.State{Kind: conn.Connected})
	if s.Model().Start || connected != 1 || len(s.Model().Hosts.Entries) != 1 {
		t.Fatal("first connection was not published exactly once")
	}
	s.app.onState(conn.State{Kind: conn.Disconnected})
	if s.Model().Start {
		t.Fatal("disconnect returned to the start page")
	}
	s.Shutdown()
	s.Teardown(time.Second)
	data, err := os.ReadFile(o.StatePath)
	if err != nil {
		t.Fatal(err)
	}
	var saved struct {
		Recent []localstate.Host `json:"recentHosts"`
	}
	if err := json.Unmarshal(data, &saved); err != nil {
		t.Fatal(err)
	}
	if len(saved.Recent) != 1 || saved.Recent[0].Target != "new-host" || !saved.Recent[0].Used.Equal(o.now()) {
		t.Fatalf("saved=%s", data)
	}
}

func TestShellTouchBeforeStateLoad(t *testing.T) {
	for _, shutdownBeforePost := range []bool{false, true} {
		t.Run(fmt.Sprint(shutdownBeforePost), func(t *testing.T) {
			o := shellOptions(t)
			o.Host, o.StatePath = "new-host", writeRecent(t, localstate.Host{Target: "last"})
			entered, release := make(chan struct{}), make(chan struct{})
			o.openState = func(path string) (*localstate.State, error) {
				close(entered)
				<-release
				return localstate.Open(path)
			}
			s, p := testShell(t, o)
			s.Start()
			<-entered
			s.app.onState(conn.State{Kind: conn.Connected})
			if shutdownBeforePost {
				s.Shutdown()
			}
			close(release)
			if !shutdownBeforePost {
				until(t, p.drain, func() bool { return s.Model().Hosts.Loaded })
				s.Shutdown()
			}
			s.Teardown(time.Second)
			data, err := os.ReadFile(o.StatePath)
			if err != nil || !strings.Contains(string(data), "new-host") {
				t.Fatalf("early connection lost: %s, %v", data, err)
			}
		})
	}
}

func TestMergeHosts(t *testing.T) {
	cfg, err := sshx.ParseConfig(strings.NewReader(`Host Dev
 HostName dev.example
 User alice
Host Other
 HostName other.example
 User bob
 Port 2222
Host Last
 User carol
`), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	recent := []localstate.Host{
		{Target: "dEv", Used: time.Unix(20, 0)},
		{Target: "alice@raw", Used: time.Unix(30, 0)},
		{Target: "DEV", Used: time.Unix(10, 0)},
		{Target: "bob@raw:2200", Used: time.Unix(25, 0)},
	}
	entries := mergeHosts(cfg, recent)
	want := []view.HostEntry{
		{Target: "alice@raw", Used: time.Unix(30, 0)},
		{Target: "bob@raw:2200", Used: time.Unix(25, 0)},
		{Target: "Dev", Address: "alice@dev.example", Used: time.Unix(20, 0), Config: true},
		{Target: "Other", Address: "bob@other.example:2222", Config: true},
		{Target: "Last", Address: "carol@Last", Config: true},
	}
	if !reflect.DeepEqual(entries, want) {
		t.Fatalf("got %+v; want %+v", entries, want)
	}
	if address := mergeHosts(nil, []localstate.Host{{Target: "u@[::1]:2200"}})[0].Address; address != "" {
		t.Fatalf("IPv6 address repeated target: %q", address)
	}
}

func TestShellForgetAndReload(t *testing.T) {
	o := shellOptions(t)
	o.Host = "active"
	var opens atomic.Int32
	o.openState = func(path string) (*localstate.State, error) {
		opens.Add(1)
		return localstate.Open(path)
	}
	o.StatePath = writeRecent(t, localstate.Host{Target: "DEV"}, localstate.Host{Target: "typed"})
	writeShellFile(t, o.App.ConfigPath, "Host Dev\n User alice\n")
	s, p := testShell(t, o)
	s.Start()
	until(t, p.drain, func() bool { return s.Model().Hosts.Loaded })
	// Changes on disk must not replace the already open history.
	writeShellFile(t, o.StatePath, `{"version":1,"recentHosts":[{"target":"injected"}]}`)
	s.Model().Do(view.Action{Kind: view.DoForgetHost, Name: "TYPED"})
	s.Model().Do(view.Action{Kind: view.DoForgetHost, Name: "Dev"})
	if entries := s.Model().Hosts.Entries; len(entries) != 1 || entries[0].Target != "Dev" || entries[0].Used != (time.Time{}) {
		t.Fatalf("forget=%+v", entries)
	}
	writeShellFile(t, o.App.ConfigPath, "Host Added\n HostName new.example\n User bob\n")
	s.Model().Do(view.Action{Kind: view.DoSwitchHost})
	until(t, p.drain, func() bool {
		return len(s.Model().Hosts.Entries) == 2 && s.Model().Hosts.Entries[1].Target == "Added"
	})
	if s.Model().Hosts.Entries[0].Target != "DEV" {
		t.Fatal("history was reread from disk")
	}
	if s.app.o.Host != "active" {
		t.Fatal("opening host list switched the connection")
	}
	if opens.Load() != 1 {
		t.Fatal("local state was opened more than once")
	}
}

func TestShellConfigProblemAndInvalidTarget(t *testing.T) {
	o := shellOptions(t)
	o.Host = "active"
	o.StatePath = writeRecent(t, localstate.Host{Target: "typed"})
	writeShellFile(t, o.App.ConfigPath, "\xff\xfeH\x00o\x00s\x00t\x00")
	var logs strings.Builder
	var logMu sync.Mutex
	o.App.Logf = func(f string, args ...any) {
		logMu.Lock()
		defer logMu.Unlock()
		fmt.Fprintf(&logs, f, args...)
	}
	s, p := testShell(t, o)
	s.Start()
	until(t, p.drain, func() bool { return s.Model().Hosts.Loaded })
	if !s.Model().Hosts.ConfigProblem || len(s.Model().Hosts.Entries) != 1 || s.Model().Hosts.Entries[0].Config {
		t.Fatalf("unreadable config=%+v", s.Model().Hosts)
	}
	old := s.app
	for _, target := range []string{"", "bad target", "-option", "user@host:99999", "secret-sentinel\nsecond"} {
		s.Connect(target)
		if s.app != old || old.shutdown {
			t.Fatalf("invalid target changed App: %q", target)
		}
	}
	logMu.Lock()
	defer logMu.Unlock()
	if strings.Contains(logs.String(), "sentinel") {
		t.Fatal("input leaked to logs")
	}
}

func TestShellTeardownWaitsAndIsBounded(t *testing.T) {
	s, p := testShell(t, shellOptions(t))
	s.Start()
	until(t, p.drain, func() bool { return s.Model().Hosts.Loaded })
	s.Connect("old")
	old := s.app
	entered, release := make(chan struct{}), make(chan struct{})
	old.worker(func() { close(entered); <-release })
	<-entered
	s.Connect("new")
	s.Shutdown()
	start := time.Now()
	s.Teardown(15 * time.Millisecond)
	if time.Since(start) > 500*time.Millisecond {
		t.Fatal("Shell exceeded teardown deadline")
	}
	select {
	case <-s.teardownDone:
		t.Fatal("Shell stopped waiting for retired App")
	default:
	}
	close(release)
	s.Teardown(time.Second)
	select {
	case <-s.teardownDone:
	default:
		t.Fatal("Shell did not finish cleanup")
	}
	select {
	case <-old.teardownDone:
	default:
		t.Fatal("retired App cleanup was not awaited")
	}
}

// TestShellRetiredTeardownPastItsDeadline checks that a retired App whose
// own deadline passed while it still cleans up is still waited for when
// the window closes.
func TestShellRetiredTeardownPastItsDeadline(t *testing.T) {
	o := shellOptions(t)
	o.teardownTimeout = time.Millisecond
	s, p := testShell(t, o)
	s.Start()
	until(t, p.drain, func() bool { return s.Model().Hosts.Loaded })
	s.Connect("old")
	old := s.app
	entered, release := make(chan struct{}), make(chan struct{})
	old.worker(func() { close(entered); <-release })
	<-entered
	s.Connect("new")
	time.Sleep(50 * time.Millisecond)
	s.Shutdown()
	s.Teardown(20 * time.Millisecond)
	select {
	case <-s.teardownDone:
		t.Fatal("Shell finished while a retired App still cleaned up")
	default:
	}
	close(release)
	s.Teardown(time.Second)
	select {
	case <-s.teardownDone:
	default:
		t.Fatal("Shell did not finish cleanup")
	}
}

// TestShellTeardownSavesWhileConfigReadHangs checks that a connection
// recorded before the state was open is saved at close although the
// ~/.ssh/config read after it never returns.
func TestShellTeardownSavesWhileConfigReadHangs(t *testing.T) {
	o := shellOptions(t)
	o.Host, o.StatePath = "new-host", writeRecent(t, localstate.Host{Target: "last"})
	entered, release := make(chan struct{}), make(chan struct{})
	o.openState = func(path string) (*localstate.State, error) {
		close(entered)
		<-release
		return localstate.Open(path)
	}
	hang := make(chan struct{})
	t.Cleanup(func() { close(hang) })
	o.loadConfig = func(string) (*sshx.Config, error) { <-hang; return nil, nil }
	s, _ := testShell(t, o)
	s.Start()
	<-entered
	s.app.onState(conn.State{Kind: conn.Connected})
	close(release)
	s.Shutdown()
	start := time.Now()
	s.Teardown(time.Second)
	if time.Since(start) > 500*time.Millisecond {
		t.Fatal("Teardown waited for the config read")
	}
	data, err := os.ReadFile(o.StatePath)
	if err != nil || !strings.Contains(string(data), "new-host") {
		t.Fatalf("connection lost: %s, %v", data, err)
	}
}

func TestRetiredAppPostsCannotUseWindow(t *testing.T) {
	o := shellOptions(t)
	dialEntered := make(chan struct{}, 2)
	o.App.Dial = func(ctx context.Context) (*ssh.Client, error) {
		dialEntered <- struct{}{}
		<-ctx.Done()
		return nil, ctx.Err()
	}
	s, p := testShell(t, o)
	s.Start()
	until(t, p.drain, func() bool { return s.Model().Hosts.Loaded })
	s.Connect("old")
	<-dialEntered
	p.drain()
	old := s.app
	tab := &terminalTab{id: "old-tab"}
	old.terminals["old-session"] = tab
	old.m.Mounted, old.m.Shown = []string{"old-session"}, "old-session"
	old.terminalTitle(tab, "old-window-title")
	old.onEvent(chana.Event{Method: proto.MethodPreviewOpen, Preview: &chana.PreviewEvent{ID: "old"}})
	// Wait for the preview's real Post, without executing it yet.
	p.mu.Lock()
	queued := len(p.queue)
	p.mu.Unlock()
	previewDone := make(chan error, 1)
	go func() {
		_, err := old.ShowPreview(context.Background(), chana.Preview{ID: "late", URL: "http://localhost:1234"})
		previewDone <- err
	}()
	until(t, func() {}, func() bool {
		p.mu.Lock()
		defer p.mu.Unlock()
		return len(p.queue) > queued
	})
	s.Connect("new")
	old.m.Do(view.Action{Kind: view.DoDisconnectServer})
	p.drain()
	if len(p.pages) != 0 || p.title != "new" || tab.title != "" {
		t.Fatalf("old Post touched window: pages=%d title=%q", len(p.pages), p.title)
	}
	until(t, p.drain, func() bool {
		select {
		case err := <-previewDone:
			if !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
			return true
		default:
			return false
		}
	})
	old.onState(conn.State{Kind: conn.Connected})
	old.do(view.Action{Kind: view.DoPreviewOpenBrowser})
	if p.external != "" || old.connected {
		t.Fatal("retired App processed an action or connection")
	}
}

func TestShellHeadlessFrames(t *testing.T) {
	s, p := testShell(t, shellOptions(t))
	tt := uitest.New(t, uitest.Env{Dark: true, Locale: "en"}, 1440, 880, func(c *ui.Context, _ *theme.Tokens) {
		view.Window(c, s.Model())
		s.AfterFrame()
	})
	s.Start()
	until(t, func() { p.drain(); tt.Frame() }, func() bool { return s.Model().Hosts.Loaded })
	s.Model().Do(view.Action{Kind: view.DoConnect, Name: "chosen"})
	p.drain()
	tt.Frame()
	if !s.Model().Start || s.Model().Host.Alias != "chosen" {
		t.Fatal("start page connection not reflected")
	}
}

func TestShellReloadDuringStartup(t *testing.T) {
	o := shellOptions(t)
	o.StatePath = writeRecent(t)
	entered, release := make(chan struct{}), make(chan struct{})
	o.openState = func(path string) (*localstate.State, error) {
		close(entered)
		<-release
		return localstate.Open(path)
	}
	s, p := testShell(t, o)
	s.Start()
	<-entered
	writeShellFile(t, o.App.ConfigPath, "Host New\n")
	s.Model().Do(view.Action{Kind: view.DoSwitchHost})
	until(t, p.drain, func() bool { return s.configLoaded })
	if s.Model().Hosts.Loaded {
		t.Fatal("list loaded before state was read")
	}
	// The initial read now sees a different file, but must not win over reload.
	writeShellFile(t, o.App.ConfigPath, "Host Old\n")
	close(release)
	until(t, p.drain, func() bool { return s.Model().Hosts.Loaded })
	if entries := s.Model().Hosts.Entries; len(entries) != 1 || entries[0].Target != "New" {
		t.Fatalf("stale config replaced reload: %+v", entries)
	}
}

func TestShellTeardownDuringLoad(t *testing.T) {
	o := shellOptions(t)
	o.StatePath = writeRecent(t, localstate.Host{Target: "last"})
	entered, release := make(chan struct{}), make(chan struct{})
	o.openState = func(path string) (*localstate.State, error) {
		close(entered)
		<-release
		return localstate.Open(path)
	}
	s, p := testShell(t, o)
	s.Start()
	<-entered
	s.Shutdown()
	s.Teardown(0)
	close(release)
	s.Teardown(time.Second)
	p.drain()
	if s.app != nil || s.Model().Hosts.Loaded {
		t.Fatal("late startup post modified a closed window")
	}
	// A closed State still accepts memory changes, but never saves them.
	s.state.Touch("after-close", time.Now())
	if err := s.state.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(o.StatePath)
	if err != nil || strings.Contains(string(data), "after-close") {
		t.Fatalf("late state writer leaked: %s, %v", data, err)
	}
}

func TestShellConnectLastDisabledAndExplicitHost(t *testing.T) {
	for _, explicit := range []string{"", "explicit"} {
		o := shellOptions(t)
		o.Host, o.StatePath = explicit, writeRecent(t, localstate.Host{Target: "last"})
		o.Settings = &settingsRecorder{value: localsettings.Snapshot{General: localsettings.General{ConnectLastHost: localsettings.Of(false)}}}
		s, p := testShell(t, o)
		s.Start()
		until(t, p.drain, func() bool { return s.Model().Hosts.Loaded })
		if explicit == "" && s.app != nil || explicit != "" && (s.app == nil || s.app.o.Host != explicit) {
			t.Fatal("connect-last preference changed explicit host or connected recent host")
		}
	}
}

func TestShellBeforeClose(t *testing.T) {
	s, p := testShell(t, shellOptions(t))
	if s.BeforeClose() || !s.Model().Closing || p.closes != 0 || p.hides != 0 {
		t.Fatal("close did not wait for user")
	}
	s.Model().Do(view.Action{Kind: view.DoCloseWindow})
	if p.closes != 0 {
		t.Fatal("closed inside the frame that asked")
	}
	p.drain()
	if p.closes != 1 || !s.BeforeClose() {
		t.Fatal("confirmed close did not close or was intercepted again")
	}
}

// The tray is a choice for this close only: the window comes back, and closing
// it then asks again.
func TestShellHideToTrayAsksAgain(t *testing.T) {
	s, p := testShell(t, shellOptions(t))
	if s.BeforeClose() {
		t.Fatal("close did not wait for user")
	}
	s.Model().Closing = false
	s.Model().Do(view.Action{Kind: view.DoHideToTray})
	if p.hides != 0 {
		t.Fatal("hid inside the frame that asked")
	}
	p.drain()
	if p.hides != 1 || p.closes != 0 {
		t.Fatalf("hides %d, closes %d", p.hides, p.closes)
	}
	if s.BeforeClose() || !s.Model().Closing {
		t.Fatal("closing the window that came back did not ask")
	}
}

func TestShellCloseActions(t *testing.T) {
	t.Run("quit", func(t *testing.T) {
		s, p := testShell(t, shellOptions(t))
		s.Model().Settings.CloseAction = view.CloseQuit
		if !s.BeforeClose() || s.Model().Closing {
			t.Fatal("close was intercepted")
		}
		p.drain()
		if p.hides != 0 {
			t.Fatal("hid a window closing")
		}
	})
	t.Run("tray", func(t *testing.T) {
		s, p := testShell(t, shellOptions(t))
		s.Model().Settings.CloseAction = view.CloseToTray
		if s.BeforeClose() || s.Model().Closing {
			t.Fatal("close went on, or asked")
		}
		p.drain()
		if p.hides != 1 || p.closes != 0 {
			t.Fatalf("hides %d, closes %d", p.hides, p.closes)
		}
	})
}

// A quit, as from the tray's menu, closes the window whatever the setting says:
// keeping it open would cancel the quit.
func TestShellAllowClose(t *testing.T) {
	for _, action := range []int{view.CloseAsk, view.CloseQuit, view.CloseToTray} {
		s, p := testShell(t, shellOptions(t))
		s.Model().Settings.CloseAction = action
		s.AllowClose()
		if !s.BeforeClose() || s.Model().Closing {
			t.Fatalf("action %d: the quit was refused", action)
		}
		p.drain()
		if p.hides != 0 {
			t.Fatalf("action %d: hid the window as the app quits", action)
		}
	}
}
