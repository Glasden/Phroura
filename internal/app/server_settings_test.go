package app

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"phroura/internal/deploy"
	"phroura/internal/localsettings"
	"phroura/internal/localstate"
	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

func serverStore(servers map[string]localsettings.Server) *settingsRecorder {
	return &settingsRecorder{value: localsettings.Snapshot{ServersRead: true, Servers: servers}}
}

func claudeLayer(command string) localsettings.Server {
	return localsettings.Server{Agents: map[string]localsettings.Agent{proto.AgentClaude: {Command: localsettings.Of(command)}}}
}

func claudeOf(s *view.Settings) *view.Agent {
	for i := range s.Agents {
		if s.Agents[i].Kind == proto.AgentClaude {
			return &s.Agents[i]
		}
	}
	panic("no claude")
}

func loadedShell(t *testing.T, o ShellOptions) *Shell {
	t.Helper()
	s, p := testShell(t, o)
	s.Start()
	until(t, p.drain, func() bool { return s.Model().Hosts.Loaded })
	return s
}

func TestServerSettingsFollowTheHost(t *testing.T) {
	o := shellOptions(t)
	a := claudeLayer("a-claude")
	a.Ignored = []int{5432}
	store := serverStore(map[string]localsettings.Server{"a": a, "b": claudeLayer("b-claude")})
	store.value.Appearance.UIFontSize = localsettings.Of(16)
	o.Settings = store
	s := loadedShell(t, o)
	s.Connect("a")
	m := s.Model()
	if claudeOf(&m.Settings).Command != "a-claude" || !slices.Equal(m.Settings.IgnoredPorts, []int{5432}) || m.ServerCard != nil || m.Settings.Server != "a" {
		t.Fatalf("a shows %q, ports %v", claudeOf(&m.Settings).Command, m.Settings.IgnoredPorts)
	}
	claudeOf(&m.Settings).Command = "a-edited"
	m.Settings.UIFontSize = 14
	s.AfterFrame()
	if got := store.value.Servers["a"].Agents[proto.AgentClaude].Command; got.V != "a-edited" {
		t.Fatalf("a's change saved as %v", got)
	}
	if store.value.Agents[proto.AgentClaude].Command.Present || store.value.Appearance.UIFontSize.V != 14 {
		t.Fatal("a server's change reached the top level, or this computer's did not")
	}
	s.Connect("b")
	m = s.Model()
	if claudeOf(&m.Settings).Command != "b-claude" || len(m.Settings.IgnoredPorts) != 0 || m.Settings.UIFontSize != 14 {
		t.Fatal("b took a's settings, or lost this computer's")
	}
	if got := m.Settings.Servers; len(got) != 1 || got[0].Key != "a" {
		t.Fatalf("other servers: %v", got)
	}
	s.Connect("A")
	if claudeOf(&s.Model().Settings).Command != "a-edited" {
		t.Fatal("targets differing in the host's case are one server")
	}
}

func TestServerSettingsFirstRunCopiesToKnownHosts(t *testing.T) {
	o := shellOptions(t)
	o.StatePath = writeRecent(t, localstate.Host{Target: "X", Used: time.Unix(1, 0)}, localstate.Host{Target: "y", Used: time.Unix(2, 0)})
	store := &settingsRecorder{value: localsettings.Snapshot{
		Agents: map[string]localsettings.Agent{proto.AgentClaude: {Command: localsettings.Of("custom")}},
		Quick:  []string{view.QuickShell},
	}}
	o.Settings = store
	s := loadedShell(t, o)
	v := store.value
	if !v.ServersRead || len(v.Servers) != 2 || v.Servers["x"].Agents[proto.AgentClaude].Command.V != "custom" || !slices.Equal(v.Servers["y"].Quick, []string{view.QuickShell}) {
		t.Fatalf("first run's copy: %+v", v.Servers)
	}
	if !v.Agents[proto.AgentClaude].Command.Present {
		t.Fatal("the copy dropped the top level's, which older builds read")
	}
	// y, used last, was connected as the window opened; z is new.
	s.Connect("z")
	m := s.Model()
	if m.ServerCard == nil || m.ServerCard.From != (view.ServerChoice{Key: "y", Name: "y"}) {
		t.Fatalf("card: %+v", m.ServerCard)
	}
	if claudeOf(&m.Settings).Command != view.AgentInfoOf(proto.AgentClaude).Command {
		t.Fatal("an undecided server runs on the defaults")
	}
	s.AfterFrame()
	if _, ok := store.value.Servers["z"]; ok {
		t.Fatal("an open question saved the defaults")
	}
	m.Do(view.Action{Kind: view.DoServerSettingsCopy, Name: "y"})
	if s.Model().ServerCard != nil || claudeOf(&s.Model().Settings).Command != "custom" {
		t.Fatal("copying y's settings did not decide the question")
	}
	s.AfterFrame()
	if store.value.Servers["z"].Agents[proto.AgentClaude].Command.V != "custom" {
		t.Fatal("the copy was not saved for z")
	}
}

func TestServerSettingsFirstServerTakesTheTopLevel(t *testing.T) {
	o := shellOptions(t)
	store := serverStore(map[string]localsettings.Server{})
	store.value.Agents = map[string]localsettings.Agent{proto.AgentClaude: {Command: localsettings.Of("before-any")}}
	o.Settings = store
	s := loadedShell(t, o)
	if s.Model().Settings.Server != "" {
		t.Fatal("no server chosen yet: the page changes the top level's")
	}
	s.Connect("only")
	s.app.o.Connected()
	if s.Model().ServerCard != nil || claudeOf(&s.Model().Settings).Command != "before-any" {
		t.Fatal("the first server did not take what was set before there was any")
	}
	s.AfterFrame()
	if store.value.Servers["only"].Agents[proto.AgentClaude].Command.V != "before-any" {
		t.Fatal("the first server's settings were not saved as its own")
	}
}

func TestServerSettingsDefaultsAndChangesDecide(t *testing.T) {
	o := shellOptions(t)
	store := serverStore(map[string]localsettings.Server{"a": claudeLayer("a-claude")})
	o.Settings = store
	s := loadedShell(t, o)
	s.Connect("new")
	if s.Model().ServerCard == nil {
		t.Fatal("no card")
	}
	s.Model().Do(view.Action{Kind: view.DoServerSettingsDefault})
	if s.Model().ServerCard != nil {
		t.Fatal("the defaults did not decide")
	}
	s.AfterFrame()
	if got, ok := store.value.Servers["new"]; !ok || !got.Equal(defaultServerLayer()) {
		t.Fatalf("defaults saved as %+v, %v", got, ok)
	}
	s.Connect("new2")
	s.Model().Settings.Quick = []string{view.QuickShell}
	s.AfterFrame()
	if s.Model().ServerCard != nil || !slices.Equal(store.value.Servers["new2"].Quick, []string{view.QuickShell}) {
		t.Fatal("a change did not decide the question with itself")
	}
	before := store.sets
	s.Model().Do(view.Action{Kind: view.DoServerSettingsDefault})
	s.AfterFrame()
	if store.sets != before || len(s.Model().Settings.Quick) != 1 {
		t.Fatal("the defaults replaced a decided server's settings")
	}
}

func TestServerSettingsCopyReplacesADecidedServer(t *testing.T) {
	o := shellOptions(t)
	store := serverStore(map[string]localsettings.Server{"a": claudeLayer("a-claude"), "b": claudeLayer("b-claude")})
	o.Settings = store
	s := loadedShell(t, o)
	s.Connect("b")
	for _, bad := range []string{"b", "missing"} {
		s.Model().Do(view.Action{Kind: view.DoServerSettingsCopy, Name: bad})
		if claudeOf(&s.Model().Settings).Command != "b-claude" {
			t.Fatalf("copying %q changed b", bad)
		}
	}
	s.Model().Do(view.Action{Kind: view.DoServerSettingsCopy, Name: "a"})
	s.AfterFrame()
	if claudeOf(&s.Model().Settings).Command != "a-claude" || store.value.Servers["b"].Agents[proto.AgentClaude].Command.V != "a-claude" {
		t.Fatal("b did not take a's settings")
	}
	if store.value.Servers["a"].Agents[proto.AgentClaude].Command.V != "a-claude" {
		t.Fatal("the copy changed a")
	}
}

func TestServerSettingsIdleWindowShowsTheLastHost(t *testing.T) {
	recent := []localstate.Host{{Target: "Dev", Used: time.Unix(9, 0)}, {Target: "old", Used: time.Unix(5, 0)}}
	idle := func(t *testing.T, servers map[string]localsettings.Server) (*Shell, *settingsRecorder) {
		o := shellOptions(t)
		o.StatePath = writeRecent(t, recent...)
		store := serverStore(servers)
		store.value.General.ConnectLastHost = localsettings.Of(false)
		o.Settings = store
		s := loadedShell(t, o)
		if s.app != nil {
			t.Fatal("connected though told not to")
		}
		return s, store
	}
	t.Run("own", func(t *testing.T) {
		s, _ := idle(t, map[string]localsettings.Server{"dev": claudeLayer("dev-claude"), "old": claudeLayer("old-claude")})
		if m := s.Model(); m.Settings.Server != "Dev" || claudeOf(&m.Settings).Command != "dev-claude" {
			t.Fatalf("idle window shows %q's settings", m.Settings.Server)
		}
	})
	// Dev was used last and did not answer: the window shows Dev, still
	// asking, not the last host that has settings.
	t.Run("undecided", func(t *testing.T) {
		s, store := idle(t, map[string]localsettings.Server{"old": claudeLayer("old-claude")})
		m := s.Model()
		if m.Settings.Server != "Dev" || claudeOf(&m.Settings).Command != view.AgentInfoOf(proto.AgentClaude).Command {
			t.Fatalf("idle window shows %q's settings", m.Settings.Server)
		}
		claudeOf(&m.Settings).Command = "for-dev"
		s.AfterFrame()
		if store.value.Servers["old"].Agents[proto.AgentClaude].Command.V != "old-claude" || store.value.Servers["dev"].Agents[proto.AgentClaude].Command.V != "for-dev" {
			t.Fatalf("Dev's change saved as %+v", store.value.Servers)
		}
	})
}

// gatedShell starts a window whose state is read only once release is
// closed.
func gatedShell(t *testing.T, o ShellOptions) (s *Shell, release func(), wait func()) {
	t.Helper()
	gate := make(chan struct{})
	o.openState = func(name string) (*localstate.State, error) { <-gate; return localstate.Open(name) }
	s, p := testShell(t, o)
	s.Start()
	p.drain()
	return s, func() { close(gate) }, func() { until(t, p.drain, func() bool { return s.Model().Hosts.Loaded }) }
}

// Connected and changed before the state is open, each host keeps its own:
// B does not run A's change (ADR-0086 §5).
func TestServerSettingsBeforeTheCopyStayWithTheirHost(t *testing.T) {
	o := shellOptions(t)
	o.StatePath = writeRecent(t, localstate.Host{Target: "a", Used: time.Unix(2, 0)}, localstate.Host{Target: "b", Used: time.Unix(1, 0)}, localstate.Host{Target: "c", Used: time.Unix(0, 0)})
	store := &settingsRecorder{value: localsettings.Snapshot{Agents: map[string]localsettings.Agent{proto.AgentClaude: {Command: localsettings.Of("top")}}}}
	store.value.General.ConnectLastHost = localsettings.Of(false)
	o.Settings = store
	s, release, wait := gatedShell(t, o)
	s.Connect("a")
	claudeOf(&s.Model().Settings).Command = "a-only"
	s.AfterFrame()
	s.Connect("b")
	if got := claudeOf(&s.Model().Settings).Command; got != "top" {
		t.Fatalf("b runs %q", got)
	}
	claudeOf(&s.Model().Settings).Command = "b-edit"
	s.AfterFrame()
	s.Connect("a")
	if got := claudeOf(&s.Model().Settings).Command; got != "a-only" {
		t.Fatalf("a came back with %q", got)
	}
	if store.value.Agents[proto.AgentClaude].Command.V != "top" {
		t.Fatal("a host's change reached the top level")
	}
	release()
	wait()
	v := store.value
	for host, want := range map[string]string{"a": "a-only", "b": "b-edit", "c": "top"} {
		if got := v.Servers[host].Agents[proto.AgentClaude].Command.V; got != want {
			t.Errorf("%s copied as %q, want %q", host, got, want)
		}
	}
	if v.Agents[proto.AgentClaude].Command.V != "top" {
		t.Fatal("the top level changed")
	}
	if got := claudeOf(&s.Model().Settings).Command; got != "a-only" || s.Model().ServerCard != nil {
		t.Fatalf("a shows %q after the copy", got)
	}
}

// The copy is made as the window is, with every host the state knows: a
// connection made before the state is open does not push the oldest out,
// and the new host is a new server, which asks.
func TestServerSettingsCopyKeepsHostsTheRunPushedOut(t *testing.T) {
	o := shellOptions(t)
	var hosts []localstate.Host
	for i := range localstate.MaxRecent {
		hosts = append(hosts, localstate.Host{Target: fmt.Sprintf("h%02d", i), Used: time.Unix(int64(100-i), 0)})
	}
	o.StatePath = writeRecent(t, hosts...)
	store := &settingsRecorder{}
	store.value.General.ConnectLastHost = localsettings.Of(false)
	o.Settings = store
	s, release, wait := gatedShell(t, o)
	s.Connect("new")
	s.app.o.Connected()
	release()
	wait()
	if v := store.value; len(v.Servers) != localstate.MaxRecent {
		t.Fatalf("copied to %d hosts", len(v.Servers))
	}
	if _, ok := store.value.Servers[hosts[len(hosts)-1].Target]; !ok {
		t.Fatal("the oldest host lost its copy")
	}
	if s.Model().ServerCard == nil {
		t.Fatal("the new host did not ask")
	}
}

// With no state read, the copy is for this run's hosts; another asks when
// it connects (§5, §6).
func TestServerSettingsStateUnreadable(t *testing.T) {
	o := shellOptions(t)
	o.StatePath = filepath.Join(t.TempDir(), "state.json")
	writeShellFile(t, o.StatePath, "{")
	store := &settingsRecorder{value: localsettings.Snapshot{Agents: map[string]localsettings.Agent{proto.AgentClaude: {Command: localsettings.Of("top")}}}}
	o.Settings = store
	s := loadedShell(t, o)
	if v := store.value; !v.ServersRead || len(v.Servers) != 0 {
		t.Fatalf("copy %v %+v", v.ServersRead, v.Servers)
	}
	s.Connect("a")
	s.app.o.Connected()
	if claudeOf(&s.Model().Settings).Command != "top" {
		t.Fatal("the first server did not take the top level's")
	}
	s.Connect("b")
	if c := s.Model().ServerCard; c == nil || c.From.Key != "a" {
		t.Fatal("another server did not ask")
	}
}

// The window knows the host it shows as it is made, before the state is
// open: what is changed then is that host's, the last used, even when
// another is connected before the state is open; no other host nor the top
// level takes it, and the rest of that host's stays its own.
func TestServerSettingsIdleChangesWhileTheStateIsRead(t *testing.T) {
	recent := []localstate.Host{{Target: "a", Used: time.Unix(2, 0)}, {Target: "b", Used: time.Unix(1, 0)}}
	aOwn := claudeLayer("a-claude")
	aOwn.Muted, aOwn.Quick = []int{3010}, []string{view.QuickShell}
	aOwn.Visibility = map[string][]string{proto.AgentClaude: {}}
	for _, tc := range []struct {
		name    string
		servers map[string]localsettings.Server // nil: before the first run's copy
		connect string
		want    map[string]string // claude's command by host
	}{
		{"copied", map[string]localsettings.Server{"a": aOwn, "b": claudeLayer("b-claude")}, "", map[string]string{"a": "edited", "b": "b-claude"}},
		{"before the copy", nil, "", map[string]string{"a": "edited", "b": "top"}},
		{"connected after", map[string]localsettings.Server{"a": aOwn, "b": claudeLayer("b-claude")}, "b", map[string]string{"a": "edited", "b": "b-claude"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o := shellOptions(t)
			o.StatePath = writeRecent(t, recent...)
			store := &settingsRecorder{value: localsettings.Snapshot{ServersRead: tc.servers != nil, Servers: tc.servers}}
			store.value.Agents = map[string]localsettings.Agent{proto.AgentClaude: {Command: localsettings.Of("top")}}
			store.value.General.ConnectLastHost = localsettings.Of(false)
			o.Settings = store
			s, release, wait := gatedShell(t, o)
			if got := s.Model().Settings.Server; got != "a" {
				t.Fatalf("the window shows %q's settings", got)
			}
			claudeOf(&s.Model().Settings).Command = "edited"
			s.AfterFrame()
			if tc.connect != "" {
				s.Connect(tc.connect)
				s.AfterFrame()
			}
			release()
			wait()
			s.AfterFrame()
			v := store.value
			for host, want := range tc.want {
				if got := v.Servers[host].Agents[proto.AgentClaude].Command.V; got != want {
					t.Errorf("%s has %q, want %q", host, got, want)
				}
			}
			if v.Agents[proto.AgentClaude].Command.V != "top" {
				t.Error("the change went to the top level")
			}
			if tc.servers != nil {
				if a := v.Servers["a"]; !slices.Equal(a.Muted, []int{3010}) || !slices.Equal(a.Quick, []string{view.QuickShell}) || a.Visibility[proto.AgentClaude] == nil {
					t.Errorf("a's own settings were replaced: %+v", a)
				}
			}
		})
	}
}

// Closed before the state is open: the first run's copy and what was
// changed for a host are saved.
func TestServerSettingsCopyWhenClosedBeforeTheStateIsRead(t *testing.T) {
	o := shellOptions(t)
	o.StatePath = writeRecent(t, localstate.Host{Target: "b", Used: time.Unix(1, 0)})
	store := &settingsRecorder{value: localsettings.Snapshot{Agents: map[string]localsettings.Agent{proto.AgentClaude: {Command: localsettings.Of("top")}}}}
	store.value.General.ConnectLastHost = localsettings.Of(false)
	o.Settings = store
	s, release, _ := gatedShell(t, o)
	s.Connect("a")
	claudeOf(&s.Model().Settings).Command = "a-only"
	s.AfterFrame()
	// Read, but the window has not had it yet: it closes first.
	release()
	s.Shutdown()
	s.Teardown(5 * time.Second)
	v := store.value
	if !v.ServersRead || v.Servers["a"].Agents[proto.AgentClaude].Command.V != "a-only" || v.Servers["b"].Agents[proto.AgentClaude].Command.V != "top" {
		t.Fatalf("copy on close: %v %+v", v.ServersRead, v.Servers)
	}
	if !store.closed {
		t.Fatal("settings not closed")
	}
}

// The card offers the server used last, also before the state is open.
func TestServerSettingsCardOffersTheLastUsed(t *testing.T) {
	o := shellOptions(t)
	o.StatePath = writeRecent(t, localstate.Host{Target: "z", Used: time.Unix(2, 0)}, localstate.Host{Target: "a", Used: time.Unix(1, 0)})
	o.Settings = serverStore(map[string]localsettings.Server{"a": claudeLayer("a-claude"), "z": claudeLayer("z-claude")})
	o.Host = "new"
	s, release, wait := gatedShell(t, o)
	if c := s.Model().ServerCard; c == nil || c.From.Key != "z" {
		t.Fatalf("card offers %+v before the state is open", c)
	}
	release()
	wait()
	if c := s.Model().ServerCard; c == nil || c.From.Key != "z" {
		t.Fatalf("card offers %+v", c)
	}
	if got := s.Model().Settings.Servers; len(got) != 2 || got[0].Key != "z" {
		t.Fatalf("other servers %+v", got)
	}
}

// A layer written by hand under a key in another case than the local
// state's is no server's: not offered to copy from, not counted, so the
// first server takes the top level's.
func TestServerSettingsHandWrittenKeys(t *testing.T) {
	only := shellOptions(t)
	only.Settings = serverStore(map[string]localsettings.Server{"User@BOX": claudeLayer("wrong-case")})
	only.Settings.(*settingsRecorder).value.Agents = map[string]localsettings.Agent{proto.AgentClaude: {Command: localsettings.Of("top")}}
	n := loadedShell(t, only)
	n.Connect("new")
	if m := n.Model(); m.ServerCard != nil || len(m.Settings.Servers) != 0 || claudeOf(&m.Settings).Command != "top" {
		t.Fatalf("hand-written key counted: card %+v, servers %+v", m.ServerCard, m.Settings.Servers)
	}

	o := shellOptions(t)
	o.Settings = serverStore(map[string]localsettings.Server{"User@BOX": claudeLayer("upper"), "User@box": claudeLayer("lower")})
	s := loadedShell(t, o)
	s.Connect("User@box")
	s.Model().Do(view.Action{Kind: view.DoServerSettingsCopy, Name: "User@BOX"})
	if claudeOf(&s.Model().Settings).Command != "lower" || len(s.Model().Settings.Servers) != 0 {
		t.Fatal("the host copied its own other spelling")
	}
}

func TestServerSettingsWaitForTheCardToPublish(t *testing.T) {
	f := &fakeServe{snapshot: proto.TmuxSnapshot{Sessions: []proto.TmuxSession{}}}
	a, p, c := deployApp(t, func(context.Context, *ssh.Client, func(deploy.Progress)) (deploy.Result, error) {
		return deploy.Result{Version: "v", Path: "/helper"}, nil
	})
	a.o.ServeDial = f.dial
	a.m.Settings.Agents = view.DefaultAgents()
	a.m.ServerCard = &view.ServerCard{From: view.ServerChoice{Key: "a", Name: "a"}}
	a.deployHelper(c)
	until(t, p.drain, func() bool { return c.launchReady })
	a.syncSettings()
	p.drain()
	if len(f.published()) != 0 {
		t.Fatal("launch.json was written while the server's settings were undecided")
	}
	a.m.ServerCard = nil
	a.syncSettings()
	until(t, p.drain, func() bool { return len(f.published()) == 1 && !c.launchBusy })
}

// Changed before the state is open and closed: the change is the last used
// host's, whose settings the window showed.
func TestServerSettingsIdleChangeKeptWhenClosedBeforeTheStateIsRead(t *testing.T) {
	for _, tc := range []struct {
		name    string
		read    bool // the first run's copy has happened
		servers map[string]localsettings.Server
		want    map[string]string
	}{
		{"copied", true, map[string]localsettings.Server{"a": claudeLayer("a-claude"), "b": claudeLayer("b-claude")}, map[string]string{"a": "edited", "b": "b-claude"}},
		{"before the copy", false, nil, map[string]string{"a": "edited", "b": "top"}},
		// No server has settings: the window's are the top level's.
		{"no server yet", true, nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o := shellOptions(t)
			o.StatePath = writeRecent(t, localstate.Host{Target: "a", Used: time.Unix(2, 0)}, localstate.Host{Target: "b", Used: time.Unix(1, 0)})
			store := &settingsRecorder{value: localsettings.Snapshot{ServersRead: tc.read, Servers: tc.servers}}
			store.value.Agents = map[string]localsettings.Agent{proto.AgentClaude: {Command: localsettings.Of("top")}}
			store.value.General.ConnectLastHost = localsettings.Of(false)
			o.Settings = store
			s, release, _ := gatedShell(t, o)
			claudeOf(&s.Model().Settings).Command = "edited"
			s.AfterFrame()
			release()
			s.Shutdown()
			s.Teardown(5 * time.Second)
			v := store.value
			for host, want := range tc.want {
				if got := v.Servers[host].Agents[proto.AgentClaude].Command.V; got != want {
					t.Errorf("%s has %q, want %q", host, got, want)
				}
			}
			if tc.want == nil {
				if v.Agents[proto.AgentClaude].Command.V != "edited" || len(v.Servers) != 0 {
					t.Errorf("top %q, servers %v", v.Agents[proto.AgentClaude].Command.V, v.Servers)
				}
			} else if v.Agents[proto.AgentClaude].Command.V != "top" {
				t.Error("the change went to the top level")
			}
		})
	}
}

// With the real store: loading and connecting leave the file as it is, and
// a change to one server's settings leaves another's entry, and the fields
// it does not know, as they were.
func TestServerSettingsFileKeepsWhatIsNotChanged(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	const b = `{"agents":{"claude":{"command":"b-claude"}},"future":{"x":[1, 2]}}`
	original := `{"version":1,"servers":{"a":{"agents":{"claude":{"command":"a-claude"}},"future":true},"b":` + b + `}}`
	writeShellFile(t, path, original)
	run := func(change func(*Shell)) []byte {
		t.Helper()
		store, err := localsettings.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		o := shellOptions(t)
		o.Settings = store
		o.StatePath = writeRecent(t, localstate.Host{Target: "a", Used: time.Unix(1, 0)})
		s := loadedShell(t, o)
		s.Connect("a")
		s.AfterFrame()
		change(s)
		s.AfterFrame()
		s.Shutdown()
		s.Teardown(5 * time.Second)
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	if got := run(func(*Shell) {}); string(got) != original {
		t.Fatalf("loading rewrote the file:\n%s", got)
	}
	got := run(func(s *Shell) { claudeOf(&s.Model().Settings).Command = "a-edited" })
	var file struct{ Servers map[string]json.RawMessage }
	if err := json.Unmarshal(got, &file); err != nil {
		t.Fatal(err)
	}
	if string(file.Servers["b"]) != b {
		t.Fatalf("b's entry changed: %s", file.Servers["b"])
	}
	var a struct {
		Agents map[string]struct{ Command string }
		Future bool
	}
	if err := json.Unmarshal(file.Servers["a"], &a); err != nil || a.Agents["claude"].Command != "a-edited" || !a.Future {
		t.Fatalf("a's entry: %s", file.Servers["a"])
	}
}

// With "servers" empty (the first run found no host), no server has settings:
// the window that has chosen none shows the top level's, and opening it
// writes nothing; the first server connected takes them, not the host used
// last before (ADR-0086 §5, §7).
func TestServerSettingsEmptyServersWaitForTheFirstConnection(t *testing.T) {
	top := localsettings.Snapshot{Agents: claudeLayer("legacy").Agents, ServersRead: true, Servers: map[string]localsettings.Server{}}
	for _, host := range []string{"", "b"} {
		t.Run("host="+host, func(t *testing.T) {
			store := &settingsRecorder{value: top}
			store.value.General.ConnectLastHost = localsettings.Of(false)
			o := shellOptions(t)
			o.Settings = store
			o.Host = host
			o.StatePath = writeRecent(t, localstate.Host{Target: "a", Used: time.Unix(1, 0)})
			s := loadedShell(t, o)
			s.AfterFrame()
			if host == "" {
				if store.sets != 0 || len(store.value.Servers) != 0 {
					t.Fatalf("opening the window wrote %v", store.value.Servers)
				}
				if s.Model().ServerCard != nil || claudeOf(&s.Model().Settings).Command != "legacy" {
					t.Fatal("the window does not show the top level's settings")
				}
				s.Connect("b")
			}
			s.app.o.Connected()
			s.AfterFrame()
			if s.Model().ServerCard != nil {
				t.Fatal("the first server asked")
			}
			if got := store.value.Servers; len(got) != 1 || claudeOf(&s.Model().Settings).Command != "legacy" {
				t.Fatalf("servers %v", got)
			}
			if got := store.value.Servers["b"].Agents[proto.AgentClaude].Command.V; got != "legacy" {
				t.Fatalf("b has %q", got)
			}
		})
	}
}

// A host that does not connect is not the first server: what is changed
// while it tries is the top level's, which the one that connects takes.
func TestServerSettingsFirstIsTheOneThatConnects(t *testing.T) {
	store := &settingsRecorder{value: localsettings.Snapshot{Agents: claudeLayer("legacy").Agents, ServersRead: true, Servers: map[string]localsettings.Server{}}}
	store.value.General.ConnectLastHost = localsettings.Of(false)
	o := shellOptions(t)
	o.Settings = store
	s := loadedShell(t, o)
	s.Connect("a")
	if s.Model().Settings.Server != "" {
		t.Fatal("the page names a host that has not connected")
	}
	claudeOf(&s.Model().Settings).Command = "edited"
	s.AfterFrame()
	s.Connect("b")
	s.AfterFrame()
	if len(store.value.Servers) != 0 || store.value.Agents[proto.AgentClaude].Command.V != "edited" {
		t.Fatalf("before any connected: top %q, servers %v", store.value.Agents[proto.AgentClaude].Command.V, store.value.Servers)
	}
	s.app.o.Connected()
	s.AfterFrame()
	if s.Model().ServerCard != nil || s.Model().Settings.Server == "" {
		t.Fatal("b did not take the top level's")
	}
	if got := store.value.Servers; len(got) != 1 || got["b"].Agents[proto.AgentClaude].Command.V != "edited" {
		t.Fatalf("servers %v", got)
	}
	s.Connect("a")
	if c := s.Model().ServerCard; c == nil || c.From.Key != "b" {
		t.Fatal("a, after b, did not ask")
	}
}

// Copying from a server whose two alike presets have swapped names keeps,
// on this server, what the file has on each preset with its name.
func TestServerSettingsCopyKeepsThisServersPresets(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	p := func(name string, future int) string {
		return fmt.Sprintf(`{"kind":"codex","mode":"exec","name":%q,"future":%d}`, name, future)
	}
	writeShellFile(t, path, `{"version":1,"servers":{"a":{"presets":[`+p("a", 11)+","+p("b", 12)+`]},"b":{"presets":[`+p("a", 21)+","+p("b", 22)+`]}}}`)
	store, err := localsettings.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	o := shellOptions(t)
	o.Settings = store
	o.StatePath = writeRecent(t, localstate.Host{Target: "a", Used: time.Unix(2, 0)}, localstate.Host{Target: "b", Used: time.Unix(1, 0)})
	s := loadedShell(t, o)
	s.Connect("a")
	presets := s.Model().Settings.Subagents.Presets
	var a, b int
	for i := range presets {
		switch presets[i].Name {
		case "a":
			a = i
		case "b":
			b = i
		}
	}
	presets[a].Name, presets[b].Name = "b", "a"
	presets[a], presets[b] = presets[b], presets[a]
	s.AfterFrame()
	s.Connect("b")
	s.Model().Do(view.Action{Kind: view.DoServerSettingsCopy, Name: "a"})
	s.AfterFrame()
	s.Shutdown()
	s.Teardown(5 * time.Second)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Servers map[string]struct {
			Presets []struct {
				Name   string
				Future int
			}
		}
	}
	if err := json.Unmarshal(data, &file); err != nil {
		t.Fatal(err)
	}
	for server, want := range map[string]map[string]int{
		// a's own swap is saved though only which preset is which changed.
		"a": {"a": 12, "b": 11},
		"b": {"a": 21, "b": 22},
	} {
		got := map[string]int{}
		for _, e := range file.Servers[server].Presets {
			got[e.Name] = e.Future
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%s's presets %v:\n%s", server, got, data)
		}
	}
}
