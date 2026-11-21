package app

import (
	"fmt"
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"

	"phroura/internal/chana"
	"phroura/internal/localsettings"
	"phroura/internal/localstate"
	"phroura/internal/panes"
	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

// shellOf is a Shell whose one server's App is a, the current one, as
// Connect leaves it, for tests that make the App themselves.
func shellOf(a *App) *Shell {
	s := &Shell{hosted: map[*App]*hosted{}}
	adopt(s, a)
	return s
}

// adopt makes a, an App a test made, s's current one, after its others.
func adopt(s *Shell, a *App) {
	s.apps = append(s.apps, a)
	s.hosted[a] = &hosted{}
	s.app, s.layer = a, &s.hosted[a].layer
}

// connectTwo connects s, started, to first and then second, each an App of
// its own (ADR-0088), and lets a frame go by.
func connectTwo(t *testing.T, s *Shell, p *fakePlatform) (first, second *App) {
	t.Helper()
	s.Start()
	until(t, p.drain, func() bool { return s.Model().Hosts.Loaded })
	s.Connect("first")
	first = s.app
	s.Connect("second")
	second = s.app
	s.Model()
	s.AfterFrame()
	if first == second || first.shutdown || !slices.Equal(s.apps, []*App{first, second}) {
		t.Fatal("second did not join first")
	}
	return first, second
}

// TestShellServersSideBySide checks the window's servers go on side by side
// (ADR-0088): the left column has a section for each, the server behind the
// current one has its sessions out of sight, the window's title is the
// current one's and its icon the most any of them asks of the user.
func TestShellServersSideBySide(t *testing.T) {
	s, p := testShell(t, shellOptions(t))
	p.focused = true
	first, second := connectTwo(t, s, p)
	m := s.Model()
	if len(m.Servers) != 2 || m.Servers[0].Model != &first.m || m.Servers[0].Current || !m.Servers[1].Current ||
		m.Servers[0].Name != "first" || m.Servers[1].Key != "second" {
		t.Fatalf("sections %+v", m.Servers)
	}
	if first.o.Platform.Focused() || !second.o.Platform.Focused() {
		t.Fatal("the server behind the current one counts as seen")
	}
	if p.title != "second" {
		t.Fatalf("title %q", p.title)
	}
	first.o.Platform.SetTitle("first's terminal")
	if p.title != "second" {
		t.Fatal("the server behind set the window's title")
	}

	first.o.Platform.SetIcon(IconLit)
	second.o.Platform.SetIcon(IconUpdated)
	if p.icons[len(p.icons)-1] != IconLit {
		t.Fatalf("icons %v", p.icons)
	}
	first.o.Platform.SetIcon(IconIdle)
	if p.icons[len(p.icons)-1] != IconUpdated {
		t.Fatalf("icons %v", p.icons)
	}

	// Choosing first shows it, its title and its sessions in sight.
	first.m.Do(view.Action{Kind: view.DoChooseServer})
	if s.app != first || p.title != "first's terminal" || !first.o.Platform.Focused() || second.o.Platform.Focused() {
		t.Fatalf("first not shown: title %q", p.title)
	}
	if s.Model().Servers == nil || second.m.Servers != nil {
		t.Fatal("the sections stayed with the model shown before")
	}
	// Disconnecting second leaves first alone, with no sections.
	second.m.Do(view.Action{Kind: view.DoDisconnectServer})
	if !second.shutdown || len(s.apps) != 1 || s.Model().Servers != nil || p.icons[len(p.icons)-1] != IconIdle {
		t.Fatal("second was not taken out")
	}
}

// TestShellNotificationNamesServer checks a notification names its server
// while the window has two or more (DESIGN §9.6), and its click shows that
// server before what the App does with it.
func TestShellNotificationNamesServer(t *testing.T) {
	s, p := testShell(t, shellOptions(t))
	first, second := connectTwo(t, s, p)
	var shown *App
	first.o.Platform.Notify(Notification{Title: "ph-a-1", OnClick: func() { shown = s.app }})
	n := p.notifications[len(p.notifications)-1]
	if n.Title != "ph-a-1 · first" {
		t.Fatalf("title %q", n.Title)
	}
	n.OnClick()
	if s.app != first || shown != first {
		t.Fatal("the click did not show the server first")
	}
	second.m.Do(view.Action{Kind: view.DoDisconnectServer})
	first.o.Platform.Notify(Notification{Title: "ph-a-1"})
	if n := p.notifications[len(p.notifications)-1]; n.Title != "ph-a-1" {
		t.Fatalf("one server's notification named it: %q", n.Title)
	}
}

// TestShellSharesLocalSettings checks the window's local settings go to
// every server as they change (ADR-0088 §5), each keeping its own layer of
// the settings kept for each server (ADR-0086).
func TestShellSharesLocalSettings(t *testing.T) {
	o := shellOptions(t)
	store := &settingsRecorder{value: localsettings.Snapshot{ServersRead: true}}
	o.Settings = store
	s, p := testShell(t, o)
	first, second := connectTwo(t, s, p)
	second.m.Settings.Agents[0].Command = "edited on second"
	merge := !second.m.Settings.NotifyMerge
	second.m.Settings.NotifyMerge = merge
	for i := range second.m.Settings.Permissions {
		if second.m.Settings.Permissions[i].Method == proto.MethodAgentSpawn {
			second.m.Settings.Permissions[i].Level = view.LevelDisabled
		}
	}
	s.AfterFrame()
	if first.m.Settings.NotifyMerge != merge {
		t.Fatal("a local setting stayed with the current server")
	}
	// A permission's level applies to the server behind at once: its agents
	// are held to it before the user ever shows it.
	if first.permissions.Level(proto.MethodAgentSpawn, chana.Situation{}) != chana.Disabled {
		t.Fatal("a permission's level did not reach the server behind")
	}
	if first.m.Settings.Agents[0].Command == "edited on second" {
		t.Fatal("a server's layer went to another as a local setting")
	}
	// Neither connected yet, both show the top level's layer (ADR-0086 §6):
	// first, shown, has what was changed in it on second.
	first.m.Do(view.Action{Kind: view.DoChooseServer})
	if first.m.Settings.Agents[0].Command != "edited on second" {
		t.Fatal("the top level's layer was not read again")
	}
}

// TestKeepServerLayerMatchesApply checks that keepServerLayer carries the
// fields applyServerLayer sets, and no others: what one server's settings
// keep of their own as the window's local settings go to them (ADR-0088 §5).
func TestKeepServerLayerMatchesApply(t *testing.T) {
	rich := defaultSettings()
	rich.Agents[0].Command = "custom"
	rich.Quick = rich.Quick[:1]
	rich.Subagents.Presets = append(rich.Subagents.Presets, view.Preset{Kind: proto.AgentCodex, Name: "mine", Mode: proto.SpawnModeExec})
	rich.Subagents.Visibility = map[string][]string{"claude": {"codex/mine"}}
	rich.IgnoredPorts, rich.MutedPorts = []int{3000}, []int{4000}
	layer := serverLayerOf(rich)

	base := defaultSettings()
	src := base
	applyServerLayer(&src, layer)
	// Local settings of another value, which keepServerLayer leaves as they
	// are.
	local := base
	local.NotifyMerge = !local.NotifyMerge
	local.CloseAction = view.CloseToTray
	local.ConnectLast = !local.ConnectLast
	got := local
	keepServerLayer(&got, src)
	want := local
	applyServerLayer(&want, layer)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("kept %+v\nwant %+v", got, want)
	}
}

// TestShellRestoresOpenServers checks the next start connects the hosts the
// window had, the current one as it was (ADR-0088 §6).
func TestShellRestoresOpenServers(t *testing.T) {
	o := shellOptions(t)
	o.StatePath = writeRecent(t)
	s, p := testShell(t, o)
	first, _ := connectTwo(t, s, p)
	first.m.Do(view.Action{Kind: view.DoChooseServer})
	if got := s.state.Open(); !reflect.DeepEqual(got, localstate.OpenHosts{Hosts: []string{"first", "second"}, Current: "first"}) {
		t.Fatalf("open %+v", got)
	}
	first.m.ShowTab("ph-a-1")
	s.apps[1].m.ShowTab("ph-b-1")
	s.AfterFrame()
	kept := s.center.Snapshot()
	s.Shutdown()
	s.Teardown(time.Second)

	again := shellOptions(t)
	again.StatePath = o.StatePath
	s2, p2 := testShell(t, again)
	s2.Start()
	until(t, p2.drain, func() bool { return len(s2.apps) == 2 })
	if s2.app == nil || s2.app.o.Host != "first" || s2.apps[1].o.Host != "second" {
		t.Fatal("the window's servers did not come back as they were")
	}
	// Their tree comes back whole, waiting for each to open its tabs
	// (ADR-0089 §5): no App has its members yet.
	if got := s2.center.Snapshot(); !panes.Equal(got, kept) || len(s2.apps[0].m.Mounted)+len(s2.apps[1].m.Mounted) != 0 {
		t.Fatalf("tree %v, want %v; first %v, second %v", got, kept, s2.apps[0].m.Mounted, s2.apps[1].m.Mounted)
	}
}

// TestShellDisconnectServer checks taking servers out of the window (§9.13):
// the current one gives way to the one before it, else after it, the last
// to the start page; files with unsaved changes are asked about first, where
// they show.
func TestShellDisconnectServer(t *testing.T) {
	o := shellOptions(t)
	o.StatePath = writeRecent(t)
	s, p := testShell(t, o)
	a, b := connectTwo(t, s, p)
	s.Connect("third")
	c := s.app
	a.m.Do(view.Action{Kind: view.DoDisconnectServer})
	if !a.shutdown || s.app != c || !slices.Equal(s.apps, []*App{b, c}) {
		t.Fatal("a server behind was not taken out alone")
	}
	c.m.Do(view.Action{Kind: view.DoDisconnectServer})
	if s.app != b {
		t.Fatal("the server before did not take the window")
	}
	b.m.Do(view.Action{Kind: view.DoDisconnectServer})
	if s.app != nil || s.Model() != &s.idle || p.title != "" || len(s.state.Open().Hosts) != 0 {
		t.Fatal("the last server out did not leave the start page")
	}

	// A server behind with unsaved text is shown, asked about, and only then
	// taken out.
	f, _, _, tab, _ := editFixture(t, "text\n")
	f.o.Platform = p
	adopt(s, f)
	f.do(view.Action{Kind: view.DoFileEdit, Tab: tab.id})
	typed(tab, "unsaved\n")
	s.Connect("other")
	other := s.app
	s.doFrom(f, view.Action{Kind: view.DoDisconnectServer})
	if s.app != f || f.shutdown || f.m.Unsaved == nil || !f.m.Unsaved.Open {
		t.Fatal("unsaved text was not asked about where it shows")
	}
	s.do(view.Action{Kind: view.DoUnsavedDiscard})
	if !f.shutdown || s.app != other || len(s.apps) != 1 {
		t.Fatal("the answer did not take the server out")
	}
}

// TestShellFindsServerByHostKey checks the window's servers are told apart
// as the local state keys them (ADR-0086 §2): another user's case is
// another account; and that another name reaching the same account is
// another server (ADR-0088 §1), ssh_config deciding where a name goes.
func TestShellFindsServerByHostKey(t *testing.T) {
	o := shellOptions(t)
	writeShellFile(t, o.App.ConfigPath, "Host east\n  HostName 10.0.0.4\n  User dev\n  ProxyJump bastion-east\n\nHost west\n  HostName 10.0.0.4\n  User dev\n  ProxyJump bastion-west\n")
	s, p := testShell(t, o)
	s.Start()
	until(t, p.drain, func() bool { return s.Model().Hosts.Loaded })
	s.Connect("Alice@box")
	s.Connect("alice@box")
	if len(s.apps) != 2 {
		t.Fatalf("two accounts made %d servers", len(s.apps))
	}
	s.Connect("alice@BOX")
	if len(s.apps) != 2 || s.app.o.Host != "alice@box" {
		t.Fatal("the same host in another case is another server")
	}
	s.Connect("east")
	s.Connect("west")
	if len(s.apps) != 4 || s.app.o.Host != "west" {
		t.Fatal("two names of one address behind two jumps are one server")
	}
}

// TestShellBehindIsOutOfPanes checks the server behind the current one has
// no session in the window's panes (ADR-0088 §2, protocol §5.6): its routes
// say none is visible, and what comes to its shown session is news.
func TestShellBehindIsOutOfPanes(t *testing.T) {
	s, p := testShell(t, shellOptions(t))
	p.focused = true
	first, second := connectTwo(t, s, p)
	first.m.ShowTab("ph-a-1")
	second.m.ShowTab("ph-a-1")
	if !first.behind() || second.behind() {
		t.Fatal("behind is not the server the window does not show")
	}
	// One stack shows the second's: the first's tab is hidden, and its own.
	if !slices.Equal(first.m.Mounted, []string{"ph-a-1"}) || !slices.Equal(second.m.Mounted, []string{"ph-a-1"}) {
		t.Fatalf("first %v, second %v", first.m.Mounted, second.m.Mounted)
	}
	if len(first.paneSessions()) != 0 || first.inFront("ph-a-1") || first.m.Watched() != "" {
		t.Fatal("the server behind has a session in front")
	}
	first.m.ShowForUser("ph-a-1")
	first.m.Do(view.Action{Kind: view.DoChooseServer})
	if first.behind() || !first.inFront("ph-a-1") || len(first.paneSessions()) == 0 || len(second.paneSessions()) != 0 {
		t.Fatal("the server shown has no session in front")
	}
}

// TestShellKeepsWindowTree checks the tree several servers share is kept with
// the open hosts (ADR-0089 §5), its members by host, and comes back held for a
// window that opens them again; with one server left it is none.
func TestShellKeepsWindowTree(t *testing.T) {
	o := shellOptions(t)
	o.StatePath = writeRecent(t)
	s, p := testShell(t, o)
	first, second := connectTwo(t, s, p)
	first.m.ShowTab("ph-a-1")
	second.m.ShowTab("ph-b-1")
	s.AfterFrame()
	until(t, p.drain, func() bool { return s.state != nil && s.state.Open().Panes != nil })
	got := s.state.Open().Panes.Members()
	want := []string{localstate.WindowMember("first", "ph-a-1"), localstate.WindowMember("second", "ph-b-1")}
	if !slices.Equal(got, want) {
		t.Fatalf("kept %q, want %q", got, want)
	}
	s.disconnect(second)
	s.AfterFrame()
	if s.state.Open().Panes != nil || !slices.Equal(first.m.Mounted, []string{"ph-a-1"}) {
		t.Fatalf("one server left: kept %v, first %v", s.state.Open().Panes, first.m.Mounted)
	}
}

// TestShellFirstConnectionBehind checks the top level's layer goes to the
// first server connected while another is shown (ADR-0086 §6), with what
// the user changed in it last; the one shown then asks which it takes.
func TestShellFirstConnectionBehind(t *testing.T) {
	o := shellOptions(t)
	o.Settings = &settingsRecorder{value: localsettings.Snapshot{ServersRead: true}}
	s, p := testShell(t, o)
	first, second := connectTwo(t, s, p)
	second.m.Settings.Agents[0].Command = "edited before either connected"
	first.o.Connected()
	if first.m.Settings.Agents[0].Command != "edited before either connected" || first.m.Settings.Server != "first" {
		t.Fatalf("first took %q as %q", first.m.Settings.Agents[0].Command, first.m.Settings.Server)
	}
	if second.m.ServerCard == nil || second.m.ServerCard.From.Key != "first" {
		t.Fatal("second does not ask which settings it takes")
	}
}

// TestShellLogNamesServer checks each server's lines in the window's log
// begin with its host (ADR-0088): two connections' lines interleave there.
func TestShellLogNamesServer(t *testing.T) {
	o := shellOptions(t)
	var mu sync.Mutex
	var lines []string
	o.App.Logf = func(format string, args ...any) {
		mu.Lock()
		defer mu.Unlock()
		lines = append(lines, fmt.Sprintf(format, args...))
	}
	s, p := testShell(t, o)
	first, second := connectTwo(t, s, p)
	first.logf("channel A: %s", "notify")
	second.logf("helper ready (%s)", "arm64")
	mu.Lock()
	defer mu.Unlock()
	if !slices.Contains(lines, "first: channel A: notify") || !slices.Contains(lines, "second: helper ready (arm64)") {
		t.Fatalf("lines %q", lines)
	}
}
