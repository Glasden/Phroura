package localstate

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"phroura/internal/panes"
)

func paneTabs() Tabs {
	l := panes.New([]string{"a", "b", "c"}, "b")
	l.Split("c", "s1", panes.Right)
	return Tabs{Sessions: []string{"a", "b", "c"}, Shown: "c", Panes: l}
}

func TestPaneTabsRoundTripAndOwnership(t *testing.T) {
	name := filepath.Join(t.TempDir(), "state.json")
	s := openState(t, name)
	tabs := paneTabs()
	want := tabs.Panes.Clone()
	s.SetTabs("Alice@Dev", tabs)
	tabs.Panes.Root.Ratio = .9
	tabs.Panes.Stack("s1").Members[0] = "outside"
	tabs.Panes.Focus = "s1"
	tabs.Sessions[0] = "outside"
	if got := s.Tabs("Alice@DEV"); !panes.Equal(got.Panes, want) || got.Sessions[0] != "a" {
		t.Fatal("SetTabs retained caller-owned memory")
	}
	got := s.Tabs("Alice@Dev")
	got.Panes.Stack("s1").Members[0] = "getter"
	got.Panes.Stack("s1").Active = "getter"
	got.Panes.Root.B = nil
	got.Panes.Focus = "s1"
	if !panes.Equal(s.Tabs("Alice@Dev").Panes, want) {
		t.Fatal("Tabs returned internal tree pointers")
	}
	closeState(t, s)
	r := openState(t, name)
	got = r.Tabs("Alice@Dev")
	if !panes.Equal(got.Panes, want) || got.Shown != "c" {
		t.Fatal("pane tree or legacy shown did not round trip")
	}
	// Only the ratio changes; this must pass SetTabs' equality check.
	got.Panes.Root.Ratio = .65
	r.SetTabs("Alice@Dev", got)
	closeState(t, r)
	if restored := openState(t, name).Tabs("Alice@Dev"); restored.Panes == nil || restored.Panes.Root.Ratio != .65 {
		t.Fatal("layout-only change did not persist")
	}
}

// One stack has a tree on disk only for a view other than its tabs (ADR-0017).
func TestPaneTabsKeepOneStacksView(t *testing.T) {
	for _, v := range []panes.View{panes.ViewOverview, panes.ViewGrid} {
		name := filepath.Join(t.TempDir(), "state.json")
		s := openState(t, name)
		l := panes.New([]string{"a", "b"}, "b")
		l.SetView(l.Focus, v)
		s.SetTabs("Alice@Dev", Tabs{Sessions: []string{"a", "b"}, Shown: "b", Panes: l})
		closeState(t, s)
		got := openState(t, name).Tabs("Alice@Dev")
		if got.Panes.FocusStack().Shows() != v || got.Shown != "b" || !panes.Equal(got.Panes, l) {
			t.Errorf("%v came back as %+v, shown %q", v, got.Panes, got.Shown)
		}
	}
	l := panes.New([]string{"a", "b"}, "b")
	if out, _ := cleanTabs(Tabs{Sessions: []string{"a", "b"}, Shown: "b", Panes: l}); out.Panes != nil {
		t.Errorf("one stack in its tabs kept a tree: %+v", out.Panes)
	}
}

func TestPaneTabsClean(t *testing.T) {
	for _, tc := range []struct {
		name        string
		mutate      func(*Tabs)
		wantMembers []string
		wantFocus   string
	}{
		{"missing member", func(t *Tabs) { t.Sessions = []string{"b", "c"} }, []string{"b", "c"}, "s2"},
		{"single remaining stack", func(t *Tabs) { t.Sessions = []string{"a", "b"}; t.Shown = "b" }, nil, ""},
		{"all gone", func(t *Tabs) { t.Sessions = nil; t.Shown = "" }, nil, ""},
		{"bad structure", func(t *Tabs) { t.Panes.Root.B.Stack.ID = "s1" }, nil, ""},
		{"duplicate member", func(t *Tabs) { t.Panes.Root.B.Stack.Members[0] = "a" }, nil, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tabs := paneTabs()
			tc.mutate(&tabs)
			before := tabs.Panes.Clone()
			out, _ := cleanTabs(tabs)
			if !panes.Equal(before, tabs.Panes) {
				t.Fatal("cleanTabs changed input")
			}
			if !slices.Equal(out.Panes.Members(), tc.wantMembers) || tc.wantFocus != "" && out.Panes.Focus != tc.wantFocus || tc.wantMembers == nil && out.Panes != nil {
				t.Fatalf("cleaned panes = %+v", out.Panes)
			}
		})
	}
	var sessions []string
	for i := range MaxTabs + 3 {
		sessions = append(sessions, fmt.Sprintf("m%d", i))
	}
	l := panes.New(sessions, "m0")
	l.Split("m1", "s1", panes.Right)
	l.Split(sessions[len(sessions)-1], "s2", panes.Bottom)
	s := openState(t, filepath.Join(t.TempDir(), "state.json"))
	s.SetTabs("dev", Tabs{Sessions: sessions, Shown: "m0", Panes: l})
	got := s.Tabs("dev")
	if len(got.Sessions) != MaxTabs || got.Panes == nil || len(got.Panes.Stacks()) != 2 || len(got.Panes.Members()) != MaxTabs || got.Panes.Stack("s3") != nil {
		t.Fatal("MaxTabs trimming left discarded members in pane tree")
	}
	if got.Panes.Focus != "s1" {
		t.Fatal("trimmed focused stack did not fall back to first stack")
	}
	// The same trimming applies to disk input, including an active member
	// that was valid but fell beyond the tab limit.
	name := filepath.Join(t.TempDir(), "state.json")
	raw, err := json.Marshal(struct {
		HostTabs map[string]Tabs `json:"hostTabs"`
	}{map[string]Tabs{"dev": {Sessions: sessions, Shown: sessions[len(sessions)-1], Panes: l}}})
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, name, raw)
	got = openState(t, name).Tabs("dev")
	if len(got.Sessions) != MaxTabs || got.Panes == nil || len(got.Panes.Members()) != MaxTabs || got.Shown != "m0" {
		t.Fatal("disk trimming dropped host or left an invalid focus member")
	}
}

func TestPaneTabsDecodeIsolation(t *testing.T) {
	for _, bad := range []string{
		`null`, `7`, `"bad"`, `[]`, `{}`, `{"root":{"dir":"row","ratio":0}}`,
		`{"root":{"dir":"row","ratio":1e100}}`,
		`{"root":{"stack":{"id":"s1","members":false}}}`,
		`{"root":{"stack":{"id":"s1","members":["a","a"]}}}`,
	} {
		t.Run(bad, func(t *testing.T) {
			name := filepath.Join(t.TempDir(), "state.json")
			data := `{"version":1,"hostTabs":{"dev":{"sessions":["a","b"],"shown":"b","panes":` + bad + `},"other":{"sessions":["x"],"shown":"x"},"bad-host":{"sessions":3}}}`
			writeFile(t, name, []byte(data))
			s := openState(t, name)
			got := s.Tabs("dev")
			if !slices.Equal(got.Sessions, []string{"a", "b"}) || got.Shown != "b" || got.Panes != nil || s.Tabs("other").Shown != "x" {
				t.Fatal("bad panes discarded terminal tabs")
			}
			s.Touch("dev", testTime)
			closeState(t, s)
			wantFiles(t, filepath.Dir(name), "state.json")
		})
	}
	name := filepath.Join(t.TempDir(), "state.json")
	s := openState(t, name)
	s.SetTabs("old", Tabs{Sessions: []string{"old"}, Shown: "old"})
	s.SetTabs("single", Tabs{Sessions: []string{"one"}, Shown: "one", Panes: panes.New([]string{"one"}, "one")})
	closeState(t, s)
	if strings.Contains(string(readFile(t, name)), `"panes"`) {
		t.Fatal("single-stack tabs wrote a panes field")
	}
}

func TestPaneSnapshotSurvivesChangesAfterClose(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	var saved []byte
	write := func(_ string, data []byte) error {
		once.Do(func() { close(entered); <-release })
		saved = slices.Clone(data)
		return nil
	}
	s, err := open(filepath.Join(t.TempDir(), "state.json"), write)
	if err != nil {
		t.Fatal(err)
	}
	var unblock sync.Once
	t.Cleanup(func() { unblock.Do(func() { close(release) }); closeState(t, s) })
	// Hold the writer on an earlier snapshot, then publish the pane snapshot.
	s.Touch("dev", testTime)
	<-entered
	tabs := paneTabs()
	want := tabs.Panes.Clone()
	s.SetTabs("dev", tabs)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := s.Close(ctx); err != context.Canceled {
		t.Fatalf("Close = %v", err)
	}
	tabs.Panes.Rename("a", "mutated")
	later := paneTabs()
	later.Panes.Root.Ratio = .9
	s.SetTabs("dev", later)
	unblock.Do(func() { close(release) })
	closeState(t, s)
	var disk struct {
		HostTabs map[string]Tabs `json:"hostTabs"`
	}
	if err := json.Unmarshal(saved, &disk); err != nil || !panes.Equal(disk.HostTabs["dev"].Panes, want) {
		t.Fatalf("pending snapshot changed after publication: %s (%v)", saved, err)
	}
}
