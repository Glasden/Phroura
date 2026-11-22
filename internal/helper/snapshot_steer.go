package helper

import "phroura/internal/proto"

func (s *serveState) fillSnapshotSteer(snapshot *proto.TmuxSnapshot) {
	for si := range snapshot.Sessions {
		for wi := range snapshot.Sessions[si].Windows {
			for pi := range snapshot.Sessions[si].Windows[wi].Panes {
				agent := snapshot.Sessions[si].Windows[wi].Panes[pi].Agent
				if agent == nil {
					continue
				}
				spec, _ := proto.LookupAgent(agent.Kind)
				if spec.ChatSteer {
					agent.Steer = s.agentSteer(agent.Kind, agent.PID).Steer
				}
			}
		}
	}
}
