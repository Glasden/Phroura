package app

import (
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"phroura/internal/localstate"
	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

// TestShellTabsWaitForState checks that the tabs of a connection made
// before the state was read (-host) come once it is, not as "none".
func TestShellTabsWaitForState(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	writeShellFile(t, path, `{"version":1,"recentHosts":[],"hostTabs":{"dev":{"sessions":["one","two"],"shown":"two"}}}`)
	o := shellOptions(t)
	o.Host, o.StatePath = "dev", path
	entered, release := make(chan struct{}), make(chan struct{})
	o.openState = func(path string) (*localstate.State, error) {
		close(entered)
		<-release
		return localstate.Open(path)
	}
	s, p := testShell(t, o)
	s.Start()
	<-entered
	var got [][]string
	load := func() {
		s.app.o.LoadTabs(func(tabs localstate.Tabs) { got = append(got, append(tabs.Sessions, "shown:"+tabs.Shown)) })
	}
	load()
	if len(got) != 0 {
		t.Fatal("tabs given before the state was read")
	}
	close(release)
	until(t, p.drain, func() bool { return s.Model().Hosts.Loaded })
	load()
	want := [][]string{{"one", "two", "shown:two"}, {"one", "two", "shown:two"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q", got)
	}
}

// TestShellLayoutMemory checks the panes are kept as the user leaves them
// (DESIGN §2.2): restored at start; kept when a drag ends or a pane hides
// or shows, not on every frame of a drag; read back by the next run.
func TestShellLayoutMemory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	writeShellFile(t, path, `{"version":1,"recentHosts":[],"layout":{"left":300,"rightHidden":true}}`)
	o := shellOptions(t)
	o.StatePath = path
	s, p := testShell(t, o)
	defaults := s.Model().Panes
	s.Start()
	until(t, p.drain, func() bool { return s.Model().Hosts.Loaded })
	if got := s.Model().Panes; got.Left != 300 || got.Right != defaults.Right || !got.RightHidden || got.LeftHidden {
		t.Fatalf("restored panes %+v", got)
	}
	layout := func() localstate.Layout { l, _ := s.state.Layout(); return l }
	s.Model().Panes.Left = 320
	s.AfterFrame()
	if layout().Left != 300 {
		t.Fatal("a width was kept in the middle of a drag")
	}
	s.Model().Do(view.Action{Kind: view.DoLayoutChanged})
	s.AfterFrame()
	if layout().Left != 320 {
		t.Fatal("the drag's end was not kept")
	}
	s.Model().Panes.RightHidden = false
	s.AfterFrame()
	if layout().RightHidden {
		t.Fatal("showing a pane was not kept")
	}
	s.Shutdown()
	s.Teardown(time.Second)

	o = shellOptions(t)
	o.StatePath = path
	next, p := testShell(t, o)
	next.Start()
	until(t, p.drain, func() bool { return next.Model().Hosts.Loaded })
	if got := next.Model().Panes; got.Left != 320 || got.RightHidden || got.LeftHidden {
		t.Fatalf("next run's panes %+v", got)
	}
}

// TestShellLayoutMovedBeforeLoad checks that panes the user moved before
// the state was read stay as they are, and are what is kept.
func TestShellLayoutMovedBeforeLoad(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	writeShellFile(t, path, `{"version":1,"recentHosts":[],"layout":{"left":300}}`)
	o := shellOptions(t)
	o.StatePath = path
	entered, release := make(chan struct{}), make(chan struct{})
	o.openState = func(path string) (*localstate.State, error) {
		close(entered)
		<-release
		return localstate.Open(path)
	}
	s, p := testShell(t, o)
	defaults := s.Model().Panes
	s.Start()
	<-entered
	s.Model().Panes.LeftHidden = true
	s.AfterFrame()
	close(release)
	until(t, p.drain, func() bool { return s.Model().Hosts.Loaded })
	if got := s.Model().Panes; got.Left != defaults.Left || !got.LeftHidden {
		t.Fatalf("panes %+v", got)
	}
	s.AfterFrame()
	if l, ok := s.state.Layout(); !ok || !l.LeftHidden || l.Left != defaults.Left {
		t.Fatalf("kept %+v %v", l, ok)
	}
}

// A connection quicker than state I/O must not import or overwrite projects.
func TestShellProjectsWaitForStateAndSaveByHost(t *testing.T) {
	file := filepath.Join(t.TempDir(), "state.json")
	writeShellFile(t, file, `{"version":1,"hostProjects":{"dev":{"list":[{"dir":"/saved","pinned":true}],"otherOpen":true}}}`)
	o := shellOptions(t)
	o.Host, o.StatePath = "dev", file
	entered, release := make(chan struct{}), make(chan struct{})
	o.openState = func(file string) (*localstate.State, error) { close(entered); <-release; return localstate.Open(file) }
	s, p := testShell(t, o)
	s.Start()
	<-entered
	if s.app.projectsReady || s.app.projectsRecorded {
		t.Fatal("projects marked loaded before state I/O")
	}
	s.app.applyTmux(proto.TmuxSnapshot{Sessions: []proto.TmuxSession{tmuxSession("external", "/external", 0)}})
	if s.app.projectsRecorded {
		t.Fatal("pending read triggered migration")
	}
	close(release)
	until(t, p.drain, func() bool { return s.app.projectsReady })
	if len(s.app.projects.List) != 1 || s.app.projects.List[0].Dir != "/saved" || !s.app.projects.OtherOpen {
		t.Fatalf("loaded %+v", s.app.projects)
	}
	s.app.do(view.Action{Kind: view.DoAddProject, Dir: "/new"})
	saved, ok := s.state.Projects("DEV")
	if !ok || len(saved.List) != 2 || saved.List[1].Dir != "/new" {
		t.Fatalf("saved %+v %v", saved, ok)
	}
	if _, ok := s.state.Projects("other"); ok {
		t.Fatal("project leaked to another host")
	}
}
