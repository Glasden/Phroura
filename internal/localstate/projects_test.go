package localstate

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestProjectsLegacyStateAndEmptyRecord(t *testing.T) {
	file := filepath.Join(t.TempDir(), "state.json")
	writeFile(t, file, []byte(`{"version":1,"recentHosts":[],"hostTabs":{"dev":{"sessions":["one"]}}}`))
	s := openState(t, file)
	if _, exists := s.Projects("dev"); exists || !slices.Equal(s.Tabs("dev").Sessions, []string{"one"}) {
		t.Fatal("legacy state lost tabs or invented projects")
	}
	s.SetProjects("dev", Projects{})
	closeState(t, s)
	next := openState(t, file)
	if p, exists := next.Projects("DEV"); !exists || len(p.List) != 0 {
		t.Fatalf("empty record lost: %+v %v", p, exists)
	}
}

func TestProjectsRoundTripCanonicalHostAndCopies(t *testing.T) {
	file := filepath.Join(t.TempDir(), "state.json")
	s := openState(t, file)
	want := Projects{OtherOpen: true, SessionsOnly: true, List: []Project{{Dir: "/srv/app", Label: "Work", Pinned: true, Collapsed: true}, {Dir: "/srv/empty"}}}
	s.SetProjects("User@DEV", want)
	want.List[0].Label = "input mutated"
	got, exists := s.Projects("User@dev")
	if !exists || got.List[0].Label != "Work" || !got.OtherOpen {
		t.Fatalf("stored %+v %v", got, exists)
	}
	got.List[0].Dir = "/mutated"
	if _, exists := s.Projects("user@dev"); exists {
		t.Fatal("account case folded")
	}
	closeState(t, s)
	next := openState(t, file)
	got, exists = next.Projects("User@DEV")
	if !exists || got.List[0] != (Project{Dir: "/srv/app", Label: "Work", Pinned: true, Collapsed: true}) || !got.SessionsOnly {
		t.Fatalf("roundtrip %+v %v", got, exists)
	}
}

func TestProjectsLimitValidationAndHostEviction(t *testing.T) {
	s := openState(t, filepath.Join(t.TempDir(), "state.json"))
	p := Projects{List: []Project{{Dir: "relative"}, {Dir: "/srv/a/../app", Label: " \x00" + strings.Repeat("界", 70) + " "}, {Dir: "/srv/app"}}}
	for i := 0; i < 70; i++ {
		p.List = append(p.List, Project{Dir: fmt.Sprintf("/srv/%d", i)})
	}
	s.SetProjects("kept", p)
	s.Touch("kept", testTime)
	got, _ := s.Projects("kept")
	if len(got.List) != MaxProjects || got.List[0].Dir != "/srv/app" || len([]rune(got.List[0].Label)) != 64 {
		t.Fatalf("cleaned %+v", got)
	}
	for i := 0; i < maxTabHosts+5; i++ {
		s.SetProjects(fmt.Sprintf("host-%03d", i), Projects{})
	}
	if len(s.projects) != maxTabHosts {
		t.Fatalf("hosts=%d", len(s.projects))
	}
	if _, ok := s.Projects("kept"); !ok {
		t.Fatal("recent host evicted")
	}
	if _, ok := s.Projects(fmt.Sprintf("host-%03d", maxTabHosts+4)); !ok {
		t.Fatal("new host evicted")
	}
}

func TestProjectsDecodeDropsMalformedConvenienceOnly(t *testing.T) {
	file := filepath.Join(t.TempDir(), "state.json")
	writeFile(t, file, []byte(`{"version":1,"hostProjects":{"bad":null,"bad2":42,"good":{"list":[{"dir":"/srv/a/../app"},{"dir":"relative"}]}},"hostTabs":{"dev":{"sessions":["one"]}}}`))
	s := openState(t, file)
	if _, ok := s.Projects("bad"); ok {
		t.Fatal("null treated as recorded")
	}
	p, ok := s.Projects("good")
	if !ok || len(p.List) != 1 || p.List[0].Dir != "/srv/app" || len(s.Tabs("dev").Sessions) != 1 {
		t.Fatalf("decode %+v %v", p, ok)
	}
}
