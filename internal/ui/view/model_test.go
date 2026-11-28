package view

import (
	"testing"

	"phroura/internal/proto"
)

func TestCoordinatorEntry(t *testing.T) {
	m := Model{Host: Host{State: ConnConnected}, CoordinatorSynced: true}
	for _, kind := range []string{proto.AgentCodex, proto.AgentAgy, "unknown"} {
		if _, show := m.CoordinatorEntry(kind); show {
			t.Errorf("the entry was shown for %s", kind)
		}
	}
	check := func(want CoordinatorAvailability) {
		t.Helper()
		if reason, show := m.CoordinatorEntry(proto.AgentClaude); !show || reason != want {
			t.Errorf("Claude entry reason = %q, visible = %v, want %q", reason, show, want)
		}
	}
	check(CoordinatorAvailable)
	m.ServerCard = &ServerCard{}
	check(CoordinatorUnsynced)
	m.Settings.Subagents.Off = true
	check(CoordinatorOff)
	m.Host.State = ConnDisconnected
	check(CoordinatorOffline)
}
