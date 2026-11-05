package app

import (
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"phroura/internal/localstate"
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
