package helper

import (
	"testing"

	"phroura/internal/proto"
)

func TestFillSnapshotSteer(t *testing.T) {
	claude := &proto.PaneAgent{Kind: proto.AgentClaude, PID: 101}
	codex := &proto.PaneAgent{Kind: proto.AgentCodex, PID: 102}
	pi := &proto.PaneAgent{Kind: proto.AgentPi, PID: 103}
	s := &serveState{steerFor: func(kind string, pid int) agentSteerState {
		switch {
		case kind == proto.AgentClaude && pid == 101:
			return agentSteerState{Steer: proto.SteerReady}
		case kind == proto.AgentCodex && pid == 102:
			return agentSteerState{Steer: proto.SteerRestart}
		default:
			t.Fatalf("unexpected call: %s %d", kind, pid)
		}
		return agentSteerState{}
	}}
	snap := proto.TmuxSnapshot{Sessions: []proto.TmuxSession{
		{Windows: []proto.TmuxWindow{{Panes: []proto.TmuxPane{{Agent: claude}, {Agent: pi}, {}}}}},
		{Windows: []proto.TmuxWindow{{Panes: []proto.TmuxPane{{Agent: codex}}}}},
	}}
	s.fillSnapshotSteer(&snap)
	if claude.Steer != proto.SteerReady || codex.Steer != proto.SteerRestart || pi.Steer != "" {
		t.Fatalf("snapshot steer: %q %q %q", claude.Steer, codex.Steer, pi.Steer)
	}
}
