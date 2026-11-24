package helper

import (
	"path"
	"regexp"
	"strings"
	"time"

	"phroura/internal/proto"
)

const (
	agyWorkflowLogLimit          = 4 << 20
	agyWorkflowTrajectoryMissing = "the agent's trajectory was not found"
	agyWorkflowNoFinish          = "the agent ended without calling finish"
)

var agyWorkflowAgentLine = regexp.MustCompile(`^- \[agent:([^\]]{1,128})\] (.+?): (running|done|error)(?:, turn [0-9]+)?(?: \(([0-9a-f-]{36})\))?(?:: (.*))?$`)

type agyWorkflowLog struct {
	available bool
	phases    []string
	agents    []agyWorkflowLogAgent
}

type agyWorkflowLogAgent struct {
	proto.ChatWorkflowAgent
	noFinish          bool
	trajectoryMissing bool
}

func agyParseWorkflowLog(text string) agyWorkflowLog {
	out := agyWorkflowLog{available: true}
	phase := ""
	for line := range strings.SplitSeq(text, "\n") {
		line = strings.TrimSuffix(line, "\r")
		if line == "Output:" {
			break
		}
		if next, found := strings.CutPrefix(line, "- [phase] "); found {
			phase = next
			out.phases = append(out.phases, phase)
			continue
		}
		parts := agyWorkflowAgentLine.FindStringSubmatch(line)
		if parts == nil || !agyUUID.MatchString(parts[4]) {
			continue
		}
		agent := agyWorkflowLogAgent{ChatWorkflowAgent: proto.ChatWorkflowAgent{ID: parts[4], Label: parts[2], Phase: phase}}
		switch parts[3] {
		case "running":
			agent.State = proto.ChatAgentRunning
		case "done":
			agent.State = proto.ChatAgentDone
		case "error":
			agent.State = proto.ChatAgentFailed
			agent.noFinish = strings.Contains(parts[5], agyWorkflowNoFinish)
			agent.trajectoryMissing = strings.Contains(parts[5], agyWorkflowTrajectoryMissing)
		}
		out.agents = append(out.agents, agent)
	}
	return out
}

func (c *agyAgentsCache) agyWorkflows(env Env, brain, sys string, idx *agyAgentsIndex, started time.Time) []proto.ChatWorkflow {
	var out []proto.ChatWorkflow
	latest := max(0, len(idx.workflows)-proto.MaxChatWorkflows)
	for _, indexed := range idx.workflows[latest:] {
		w := proto.ChatWorkflow{Run: agyAgentTool(indexed.step), Name: indexed.name, StartedAt: indexed.at}
		log := indexed.log
		switch indexed.status {
		case "DONE":
			w.State, w.EndedAt = proto.ChatAgentDone, w.StartedAt
		case "ERROR":
			w.State, w.Error, w.EndedAt = proto.ChatAgentFailed, indexed.errorText, w.StartedAt
		case "RUNNING":
			name := path.Join(sys, "tasks", indexed.task+".log")
			var mtime time.Time
			taskLog, info := agyCachedFile(c, env, name, func() agyWorkflowLog {
				data := readSelfStateFile(env, name, agyWorkflowLogLimit)
				if data == nil {
					return agyWorkflowLog{}
				}
				return agyParseWorkflowLog(string(data))
			})
			log = taskLog
			if info != nil && log.available {
				mtime = info.ModTime()
			}
			if notice, ok := idx.notices[indexed.task]; ok {
				w.State, w.EndedAt, w.Error = notice.state, notice.at, notice.errorText
			} else {
				w.State = agyLiveState(mtime, started)
			}
		}
		w.Phases, w.Agents = c.agyWorkflowAgents(env, brain, w.State, log)
		file := path.Join(sys, "steps", strings.TrimPrefix(w.Run, "s"), "output.txt")
		if agyOwnedFile(env, file) != nil {
			w.File = file
		}
		out = append(out, w)
	}
	return out
}

func (c *agyAgentsCache) agyWorkflowAgents(env Env, brain, state string, log agyWorkflowLog) ([]string, []proto.ChatWorkflowAgent) {
	var agents []proto.ChatWorkflowAgent
	for _, item := range log.agents {
		agent := item.ChatWorkflowAgent
		switch {
		case state == proto.ChatAgentStopped && (item.noFinish || agent.State == proto.ChatAgentRunning):
			agent.State = proto.ChatAgentStopped
		case state == proto.ChatAgentInterrupted && (item.trajectoryMissing || agent.State == proto.ChatAgentRunning):
			agent.State = proto.ChatAgentInterrupted
		}
		agent.Model = c.agyRecord(env, agyRecordPath(brain, agent.ID)).tail.model
		agents = append(agents, agent)
	}
	return log.phases, agents
}
