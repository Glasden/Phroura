package localstate

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestReadHosts(t *testing.T) {
	dir := t.TempDir()
	if recent, hosts, err := ReadHosts(filepath.Join(dir, "missing.json")); err != nil || recent != nil || hosts != nil {
		t.Fatalf("missing file: %v %v %v", recent, hosts, err)
	}
	bad := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(bad, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ReadHosts(bad); err == nil {
		t.Fatal("a corrupt file read")
	}
	path := filepath.Join(dir, "state.json")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	s.Touch("Old", time.Unix(1, 0))
	s.Touch("u@New", time.Unix(2, 0))
	if err := s.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	recent, hosts, err := ReadHosts(path)
	if err != nil || len(recent) != 2 || recent[0].Target != "u@New" || !slices.Equal(hosts, []string{"old", "u@new"}) {
		t.Fatalf("read %v %v %v", recent, hosts, err)
	}
	if after, _ := os.ReadFile(path); !bytes.Equal(before, after) {
		t.Fatal("reading changed the file")
	}
}

func TestHostsAndHostKey(t *testing.T) {
	s := openState(t, filepath.Join(t.TempDir(), "state.json"))
	if got := s.Hosts(); len(got) != 0 {
		t.Fatalf("an empty state's hosts: %v", got)
	}
	s.Touch("Ora1", time.Unix(1, 0))
	s.SetSetup("ubuntu@Box:2222", SetupMemory{Dismissed: true})
	s.SetTabs("ORA1", Tabs{})
	s.SetProjects("gpu", Projects{})
	want := []string{"gpu", "ora1", "ubuntu@box:2222"}
	if got := s.Hosts(); !slices.Equal(got, want) {
		t.Fatalf("Hosts() = %v, want %v", got, want)
	}
	if HostKey("Ubuntu@Box:2222") != "Ubuntu@box:2222" || HostKey("ORA1") != "ora1" {
		t.Fatal("HostKey keeps the user as typed and folds the host")
	}
}
