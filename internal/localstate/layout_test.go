package localstate

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// TestLayoutAndTabsRoundTrip checks the panes and the tabs survive a
// restart, cleaned as they are kept: widths no window could show and
// names no tmux session can have are dropped, a host's case folds as its
// setup memory's does.
func TestLayoutAndTabsRoundTrip(t *testing.T) {
	name := filepath.Join(t.TempDir(), "state.json")
	s := openState(t, name)
	if _, ok := s.Layout(); ok {
		t.Fatal("a layout before any was kept")
	}
	if got := s.Tabs("dev"); len(got.Sessions) != 0 || got.Shown != "" {
		t.Fatalf("tabs before any were kept: %+v", got)
	}
	s.SetLayout(Layout{Left: 280, Right: maxPaneSize + 1, DiffList: 150, RightHidden: true})
	s.SetTabs("Alice@Dev:2222", Tabs{Sessions: []string{"ph-a-1", "bad.name", "ph-b-1", "ph-a-1", "with:colon"}, Shown: "ph-b-1"})
	s.SetTabs("other", Tabs{Sessions: []string{"one"}, Shown: "gone"})
	s.SetTabs(" ", Tabs{Sessions: []string{"one"}})
	got := s.Tabs("Alice@dev:2222")
	got.Sessions[0] = "changed by the caller"
	closeState(t, s)

	var fields map[string]json.RawMessage
	if err := json.Unmarshal(readFile(t, name), &fields); err != nil {
		t.Fatal(err)
	}
	if string(fields["layout"]) != `{"left":280,"diffList":150,"rightHidden":true}` {
		t.Fatalf("layout on disk %s", fields["layout"])
	}
	var tabs map[string]Tabs
	if err := json.Unmarshal(fields["hostTabs"], &tabs); err != nil || len(tabs) != 2 {
		t.Fatalf("hostTabs on disk %s (%v)", fields["hostTabs"], err)
	}

	r := openState(t, name)
	if l, ok := r.Layout(); !ok || l != (Layout{Left: 280, DiffList: 150, RightHidden: true}) {
		t.Fatalf("layout %+v %v", l, ok)
	}
	if got := r.Tabs("Alice@DEV:2222"); !reflect.DeepEqual(got, Tabs{Sessions: []string{"ph-a-1", "ph-b-1"}, Shown: "ph-b-1"}) {
		t.Fatalf("tabs %+v", got)
	}
	if got := r.Tabs("alice@dev:2222"); len(got.Sessions) != 0 {
		t.Fatalf("another user got the tabs: %+v", got)
	}
	if got := r.Tabs("other"); !reflect.DeepEqual(got, Tabs{Sessions: []string{"one"}}) {
		t.Fatalf("a shown tab not among the tabs was kept: %+v", got)
	}
	// Closing every tab is remembered too: the next run opens the default.
	r.SetTabs("other", Tabs{})
	closeState(t, r)
	if got := openState(t, name).Tabs("other"); len(got.Sessions) != 0 {
		t.Fatalf("closed tabs came back: %+v", got)
	}
}

// TestLayoutAndTabsAreLenient checks that a layout or tabs that do not
// read are dropped, without setting the file aside as corrupt or losing
// the history next to them.
func TestLayoutAndTabsAreLenient(t *testing.T) {
	dir := t.TempDir()
	name := filepath.Join(dir, "state.json")
	writeFile(t, name, []byte(`{"version":1,"recentHosts":[{"target":"dev","used":"2026-11-01T12:00:00Z"}],`+
		`"layout":{"left":"wide","right":300},`+
		`"hostTabs":{"dev":{"sessions":["one","two"],"shown":"two"},"bad":{"sessions":["x","y.z"]},"dup":{"sessions":["a","a"]}}}`))
	s := openState(t, name)
	if _, ok := s.Layout(); ok {
		t.Fatal("a layout that does not read was kept")
	}
	if len(s.Recent()) != 1 {
		t.Fatal("history lost")
	}
	if got := s.Tabs("dev"); !reflect.DeepEqual(got, Tabs{Sessions: []string{"one", "two"}, Shown: "two"}) {
		t.Fatalf("tabs %+v", got)
	}
	if len(s.Tabs("bad").Sessions) != 0 || len(s.Tabs("dup").Sessions) != 0 {
		t.Fatal("tabs with names no tmux session has were kept")
	}
	closeState(t, s)
	wantFiles(t, dir, "state.json")

	writeFile(t, name, []byte(`{"version":1,"recentHosts":[],"layout":[1],"hostTabs":7}`))
	s = openState(t, name)
	if _, ok := s.Layout(); ok || len(s.Tabs("dev").Sessions) != 0 {
		t.Fatal("values of the wrong type were kept")
	}
	s.Touch("dev", testTime)
	closeState(t, s)
	wantFiles(t, dir, "state.json")
	if data := string(readFile(t, name)); strings.Contains(data, "layout") || strings.Contains(data, "hostTabs") {
		t.Fatalf("dropped values written back: %s", data)
	}
}

// TestTabHostsAreBounded checks the tabs of at most maxTabHosts hosts are
// kept, those of hosts no longer recent dropped first and never the one
// just set.
func TestTabHostsAreBounded(t *testing.T) {
	s := openState(t, filepath.Join(t.TempDir(), "state.json"))
	s.Touch("recent", testTime)
	s.SetTabs("recent", Tabs{Sessions: []string{"one"}})
	for i := range maxTabHosts {
		s.SetTabs(fmt.Sprintf("host-%02d", i), Tabs{Sessions: []string{"one"}})
	}
	if len(s.Tabs("recent").Sessions) != 1 {
		t.Fatal("a recent host's tabs were dropped before others")
	}
	if len(s.Tabs(fmt.Sprintf("host-%02d", maxTabHosts-1)).Sessions) != 1 {
		t.Fatal("the tabs just set were dropped")
	}
	s.mu.Lock()
	n := len(s.tabs)
	s.mu.Unlock()
	if n != maxTabHosts {
		t.Fatalf("%d hosts kept", n)
	}
	sessions := make([]string, MaxTabs+5)
	for i := range sessions {
		sessions[i] = fmt.Sprintf("s%d", i)
	}
	s.SetTabs("many", Tabs{Sessions: sessions, Shown: sessions[MaxTabs+1]})
	if got := s.Tabs("many"); len(got.Sessions) != MaxTabs || got.Shown != "" {
		t.Fatalf("%d tabs kept, shown %q", len(got.Sessions), got.Shown)
	}
}

// TestTabsKeepTheirChats: the Chat a tab shows comes back with it (ADR-0023), a reference
// that couldn't be subscribed to goes, and with it nothing else of the tabs.
func TestTabsKeepTheirChats(t *testing.T) {
	name := filepath.Join(t.TempDir(), "state.json")
	s := openState(t, name)
	const record = "/home/u/.claude/projects/-home-u-p/8f3c2a.jsonl"
	s.SetTabs("dev", Tabs{Sessions: []string{"one", "two", "three", "four"}, Shown: "one", Chat: map[string]ChatRef{
		"one":   {Agent: "claude", Path: record},
		"two":   {Agent: "claude", Path: "relative/8f3c2a.jsonl"},
		"three": {Agent: "not an agent!", Path: record},
		"five":  {Agent: "claude", Path: record},
	}})
	check := func(s *State) {
		t.Helper()
		got := s.Tabs("dev")
		if len(got.Sessions) != 4 || got.Shown != "one" {
			t.Fatalf("tabs %+v", got)
		}
		if len(got.Chat) != 1 || got.Chat["one"].Path != record || got.Chat["one"].Agent != "claude" {
			t.Fatalf("chats %+v", got.Chat)
		}
	}
	check(s)
	// The caller's copy is its own.
	s.Tabs("dev").Chat["one"] = ChatRef{Agent: "claude", Path: "/changed"}
	check(s)
	if err := s.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	s = openState(t, name)
	check(s)
	// A change of nothing but the Chat counts.
	s.SetTabs("dev", Tabs{Sessions: []string{"one", "two", "three", "four"}, Shown: "one"})
	if got := s.Tabs("dev"); len(got.Chat) != 0 {
		t.Fatalf("chats %+v", got.Chat)
	}
}
