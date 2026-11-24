package helper

import (
	"context"
	"path"
	"slices"
	"strings"
	"time"

	"phroura/internal/proto"
)

type agySwarmConfig struct {
	Backend string `json:"backend"`
	ID      string `json:"swarm_id"`
	Created string `json:"created_at"`
}

func (s agySwarmConfig) local() bool {
	return s.Backend == "local" && proto.ValidChatAgentID(s.ID)
}

type agySwarmRoster struct {
	Title   string
	Members map[string]agySwarmMember
}

type agySwarmMember struct {
	ID           string `json:"conversation_id"`
	Role         string
	Model        string
	AppliedModel string `json:"applied_model"`
	Phase        string
	Killed       bool
}

type agySwarmPlan struct {
	Goal struct{ Title, Line string }
}

func (c *agyAgentsCache) agySwarm(env Env, brain, id string, idx *agyAgentsIndex, started time.Time) (*proto.ChatSwarm, map[string]bool) {
	sys := agySys(brain, id)
	dir := path.Join(sys, "swarm")
	name := path.Join(dir, "swarm.json")
	config, _ := agyCachedFile(c, env, name, func() agySwarmConfig {
		return agyReadObject[agySwarmConfig](env, name, agyAgentFileLimit)
	})
	if !config.local() {
		c.board = agyBoard{}
		return nil, nil
	}
	const rosterLimit = 1 << 20
	rosterFile, planFile := path.Join(dir, "members.json"), path.Join(dir, "plan.json")
	roster, rosterInfo := agyCachedFile(c, env, rosterFile, func() agySwarmRoster {
		return agyReadObject[agySwarmRoster](env, rosterFile, rosterLimit)
	})
	plan, _ := agyCachedFile(c, env, planFile, func() agySwarmPlan {
		return agyReadObject[agySwarmPlan](env, planFile, rosterLimit)
	})
	s := &proto.ChatSwarm{
		ID: config.ID, ToolID: idx.firstAdd, Title: roster.Title, Goal: plan.Goal.Line, StartedAt: agyAgentTimestamp(config.Created),
	}
	if s.Title == "" {
		s.Title = plan.Goal.Title
	}
	c.board.poll(context.Background(), env, path.Join(dir, "board.jsonl"), true, true, func() {}, func(proto.SwarmPost) {})
	s.Posts = c.board.count
	if s.Posts > 0 {
		s.Last = &c.board.last
	}

	coordinator := c.agyRecord(env, agyRecordPath(brain, id)).tail
	fresh := agyWrittenSince(coordinator.mtime, started) ||
		rosterInfo != nil && agyWrittenSince(rosterInfo.ModTime(), started) ||
		c.board.info != nil && agyWrittenSince(c.board.info.ModTime(), started)
	members := make(map[string]bool)
	running := false
	for name, meta := range roster.Members {
		if meta.Role == "coordinator" || !proto.ValidChatAgentID(meta.ID) {
			continue
		}
		members[meta.ID] = true
		tail := c.agyRecord(env, agyRecordPath(brain, meta.ID)).tail
		fresh = fresh || agyWrittenSince(tail.mtime, started)
		sub := c.agySubagentMeta(env, path.Join(sys, "subagents"), meta.ID)
		state := agySwarmMemberState(meta, sub, tail, started)
		running = running || state == proto.ChatAgentRunning
		model := meta.AppliedModel
		if model == "" {
			model = meta.Model
		}
		s.Members = append(s.Members, proto.ChatSwarmMember{Name: name, ID: meta.ID, Role: meta.Role, Model: model, State: state})
	}
	slices.SortFunc(s.Members, func(a, b proto.ChatSwarmMember) int {
		i, hasA := idx.swarmAdds[a.ID]
		j, hasB := idx.swarmAdds[b.ID]
		switch {
		case hasA && hasB && i != j:
			return cmpAgyStep(i, j)
		case hasA != hasB:
			if hasA {
				return -1
			}
			return 1
		default:
			return strings.Compare(a.Name, b.Name)
		}
	})
	switch {
	case s.Last != nil && s.Last.Agent == "coordinator" && strings.HasPrefix(s.Last.Text, "[done]"):
		s.State, s.EndedAt = proto.ChatAgentDone, s.Last.Time
	case started.IsZero() || !fresh:
		s.State = proto.ChatAgentInterrupted
	case running || !coordinator.idle():
		s.State = proto.ChatAgentRunning
	default:
		s.State = proto.ChatAgentIdle
	}
	return s, members
}

func agySwarmMemberState(meta agySwarmMember, sub agySubagentMeta, tail agyRecordTail, started time.Time) string {
	switch {
	case meta.Killed || meta.Phase == "KILLED" || sub.State == "SUBAGENT_STATE_KILLED":
		return proto.ChatAgentStopped
	case tail.kind == "ERROR_MESSAGE":
		return proto.ChatAgentFailed
	case tail.idle():
		return proto.ChatAgentIdle
	default:
		return agyLiveState(tail.at, started)
	}
}
