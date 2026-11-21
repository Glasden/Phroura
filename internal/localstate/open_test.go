package localstate

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"phroura/internal/panes"
)

// TestOpenHostsRoundTrip checks the hosts the window had open survive a
// restart (ADR-0088 §6), cleaned as they are kept: a host once by its key, in
// the spelling first given, a Current not among them dropped, and an empty
// list leaving nothing on disk.
func TestOpenHostsRoundTrip(t *testing.T) {
	name := filepath.Join(t.TempDir(), "state.json")
	s := openState(t, name)
	if got := s.Open(); len(got.Hosts) != 0 || got.Current != "" {
		t.Fatalf("open hosts before any were kept: %+v", got)
	}
	s.SetOpen(OpenHosts{Hosts: []string{"dev", " ", "Alice@Box:2222", "DEV", "line\nbreak", "build"}, Current: "alice@BOX:2222"})
	got := s.Open()
	got.Hosts[0] = "changed by the caller"
	closeState(t, s)

	var fields map[string]json.RawMessage
	if err := json.Unmarshal(readFile(t, name), &fields); err != nil {
		t.Fatal(err)
	}
	want := OpenHosts{Hosts: []string{"dev", "Alice@Box:2222", "build"}}
	if string(fields["openHosts"]) != `{"hosts":["dev","Alice@Box:2222","build"]}` {
		t.Fatalf("openHosts on disk %s", fields["openHosts"])
	}
	r := openState(t, name)
	if got := r.Open(); !reflect.DeepEqual(got, want) {
		t.Fatalf("open hosts %+v", got)
	}
	r.SetOpen(OpenHosts{Hosts: []string{"build", "dev"}, Current: "BUILD"})
	if got := r.Open(); !reflect.DeepEqual(got, OpenHosts{Hosts: []string{"build", "dev"}, Current: "build"}) {
		t.Fatalf("current %+v", got)
	}
	r.SetOpen(OpenHosts{})
	closeState(t, r)
	if data := string(readFile(t, name)); strings.Contains(data, "openHosts") {
		t.Fatalf("an empty list was written: %s", data)
	}
}

// TestOpenHostsAreLenient checks that open hosts that do not read are
// dropped without setting the file aside, and that at most MaxOpen are kept.
func TestOpenHostsAreLenient(t *testing.T) {
	dir := t.TempDir()
	name := filepath.Join(dir, "state.json")
	writeFile(t, name, []byte(`{"version":1,"recentHosts":[{"target":"dev","used":"2026-11-01T12:00:00Z"}],"openHosts":{"hosts":"dev"}}`))
	s := openState(t, name)
	if got := s.Open(); len(got.Hosts) != 0 || len(s.Recent()) != 1 {
		t.Fatalf("open %+v, recent %v", got, s.Recent())
	}
	var many []string
	for i := range MaxOpen + 3 {
		many = append(many, "host-"+string(rune('a'+i)))
	}
	s.SetOpen(OpenHosts{Hosts: many, Current: many[len(many)-1]})
	if got := s.Open(); len(got.Hosts) != MaxOpen || got.Current != "" {
		t.Fatalf("open %+v", got)
	}
	closeState(t, s)
	wantFiles(t, dir, "state.json")
}

// TestOpenRejectsWhatIsNoTarget checks the open hosts keep only what
// sshx.Config.Target takes as a host (ADR-0088 §6).
func TestOpenRejectsWhatIsNoTarget(t *testing.T) {
	got := cleanOpen(OpenHosts{Hosts: []string{"bad host", "a,b", "tab\there", "", "ok@box:2222", "dev"}, Current: "bad host"})
	if !slices.Equal(got.Hosts, []string{"ok@box:2222", "dev"}) || got.Current != "" {
		t.Fatalf("kept %+v", got)
	}
}

// TestOpenHostsKeepWindowTree checks the window's tree goes with the open hosts
// (ADR-0089 §5): only those hosts' sessions are kept, and a tree that does not
// read leaves the hosts to open.
func TestOpenHostsKeepWindowTree(t *testing.T) {
	dir := t.TempDir()
	name := filepath.Join(dir, "state.json")
	s := openState(t, name)
	tree := panes.New([]string{WindowMember("dev", "ph-a-1"), WindowMember("gone", "ph-x-1"), WindowMember("Build", "ph-b-1"), WindowMember("dev", "bad:name")}, WindowMember("dev", "ph-a-1"))
	s.SetOpen(OpenHosts{Hosts: []string{"dev", "build"}, Current: "dev", Panes: tree})
	closeState(t, s)
	r := openState(t, name)
	got := r.Open()
	if want := []string{WindowMember("dev", "ph-a-1"), WindowMember("build", "ph-b-1")}; got.Panes == nil || !slices.Equal(got.Panes.Members(), want) {
		t.Fatalf("tree %v, want %v", got.Panes, want)
	}
	closeState(t, r)

	writeFile(t, name, []byte(`{"version":1,"openHosts":{"hosts":["dev","build"],"current":"build","panes":"broken"}}`))
	b := openState(t, name)
	if got := b.Open(); !slices.Equal(got.Hosts, []string{"dev", "build"}) || got.Current != "build" || got.Panes != nil {
		t.Fatalf("open %+v", got)
	}
	closeState(t, b)
}
