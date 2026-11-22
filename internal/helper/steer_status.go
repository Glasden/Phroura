package helper

import "phroura/internal/proto"

// agentSteerState is what serve reads from an agent process's key configuration
// (§6.5 steer, §6.34, ADR-0098).
type agentSteerState struct {
	// Steer is proto.SteerReady, SteerRestart or SteerSetup; "" for an agent
	// without ChatSteer.
	Steer string
	// SendNow: Claude's ctrl+x ctrl+s is still chat:sendNow in the process's
	// keybindings.json (§6.34). Codex sends now with Esc, which needs no binding:
	// true whenever Steer is ready.
	SendNow bool
}

// agentSteer reads the configuration the agent process with this PID uses.
// STUB: the reading (§6.5, the rules of §7.6's keys target) is not written yet;
// tests set serveState.steerFor.
func (s *serveState) agentSteer(kind string, agentPID int) agentSteerState {
	if s.steerFor != nil {
		return s.steerFor(kind, agentPID)
	}
	spec, ok := proto.LookupAgent(kind)
	if !ok || !spec.ChatSteer {
		return agentSteerState{}
	}
	return agentSteerState{Steer: proto.SteerSetup}
}
