package helper

import (
	"context"
	"path"
	"slices"
	"strings"
	"time"

	"phroura/internal/proto"
)

var _ chatAgentsReader = agyAgent{}

type agyAgentsCache struct {
	record      string
	files       map[string]chatAgentsFile
	indexes     map[string]*agyAgentsIndex
	seen        map[string]bool
	seenIndexes map[string]bool
	process     agyProcessCache
	board       agyBoard
}

func (a agyAgent) ChatAgents(env Env, record string, cache *chatAgentsCache) proto.ChatAgents {
	spec, _ := proto.LookupAgent(a.Kind())
	root := spec.TranscriptRoot(record)
	if root == "" {
		return proto.ChatAgents{}
	}
	id := strings.TrimPrefix(spec.RecordID(record), "brain/")
	brain := path.Join(root, "antigravity-cli", "brain")
	sys := agySys(brain, id)
	c := &cache.agy
	if c.record != record {
		*c = agyAgentsCache{
			record: record, files: make(map[string]chatAgentsFile), indexes: make(map[string]*agyAgentsIndex),
		}
	}
	c.seen, c.seenIndexes = make(map[string]bool), make(map[string]bool)
	defer c.prune()
	idx := c.index(env, record, id)
	if idx == nil || !idx.main {
		c.board = agyBoard{}
		return proto.ChatAgents{}
	}
	ctx := cache.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	started := c.process.refresh(ctx, env, root, id)
	swarm, members := c.agySwarm(env, brain, id, idx, started)

	out := proto.ChatAgents{
		Subagents: c.agySubagents(env, brain, id, idx, started, members),
		Workflows: c.agyWorkflows(env, brain, sys, idx, started),
	}
	if swarm != nil {
		out.Swarms = []proto.ChatSwarm{*swarm}
	}
	return out.Normalized()
}

func (c *agyAgentsCache) prune() {
	for name := range c.files {
		if !c.seen[name] {
			delete(c.files, name)
		}
	}
	for name := range c.indexes {
		if !c.seenIndexes[name] {
			delete(c.indexes, name)
		}
	}
}

type agySubagentMeta struct {
	ID         string `json:"conversationId"`
	State      string `json:"state"`
	Descriptor struct {
		Type string `json:"typeName"`
		Role string `json:"role"`
	} `json:"subagentDescriptor"`
}

func (c *agyAgentsCache) agySubagentMeta(env Env, dir, id string) agySubagentMeta {
	file := path.Join(dir, id+".json")
	meta, _ := agyCachedFile(c, env, file, func() agySubagentMeta {
		return agyReadObject[agySubagentMeta](env, file, agyAgentFileLimit)
	})
	if meta.ID != id {
		return agySubagentMeta{}
	}
	return meta
}

type agyAgentRecord struct {
	head agyRecordHead
	tail agyRecordTail
}

func (c *agyAgentsCache) agyRecord(env Env, name string) agyAgentRecord {
	record, _ := agyCachedFile(c, env, name, func() agyAgentRecord {
		f, info, _, err := openChatFile(name, env)
		if err != nil {
			return agyAgentRecord{}
		}
		defer f.Close()
		return agyAgentRecord{head: agyReadFirstRecord(f, info.Size()), tail: agyReadRecordTail(f, info)}
	})
	return record
}

func (c *agyAgentsCache) agySubagents(env Env, brain, rootID string, rootIndex *agyAgentsIndex, started time.Time, members map[string]bool) []proto.ChatSubagent {
	type item struct {
		proto.ChatSubagent
		toolStep int64
		orderAt  string
	}
	var found []item
	visited := map[string]bool{rootID: true}
	var walk func(string, int)
	walk = func(parent string, depth int) {
		dir := path.Join(agySys(brain, parent), "subagents")
		entries := agyAgentDirectory(dir)
		if len(entries) == 0 {
			return
		}
		idx := rootIndex
		if parent != rootID {
			idx = c.index(env, agyRecordPath(brain, parent), parent)
		}
		for _, entry := range entries {
			id, ok := strings.CutSuffix(entry.Name(), ".json")
			if !ok || !agyUUID.MatchString(id) || visited[id] {
				continue
			}
			meta := c.agySubagentMeta(env, dir, id)
			if meta.ID == "" {
				continue
			}
			visited[id] = true
			if !members[id] {
				record := c.agyRecord(env, agyRecordPath(brain, id))
				sub := proto.ChatSubagent{ID: id, Type: meta.Descriptor.Type, Label: meta.Descriptor.Role, Model: record.tail.model}
				if parent != rootID {
					sub.Parent = parent
				}
				launch := agySubagentLaunch{step: -1}
				if idx != nil {
					if matched, ok := idx.children[id]; ok {
						launch = matched
						sub.ToolID = agyAgentTool(launch.step)
					}
				}
				if sub.ToolID == "" {
					sub.ToolID = c.agyMessages(env, agySys(brain, id), parent)
				}
				sub.State = agySubagentState(meta, record.tail, started)
				sub.StartedAt = proto.ChatAgentTime(record.head.at)
				sub.EndedAt = proto.ChatAgentTime(record.tail.at)
				orderAt := sub.StartedAt
				if orderAt == "" {
					orderAt = launch.at
				}
				found = append(found, item{sub, launch.step, orderAt})
			}
			if depth < 4 {
				walk(id, depth+1)
			}
		}
	}
	walk(rootID, 1)
	slices.SortStableFunc(found, func(a, b item) int {
		if a.orderAt != b.orderAt {
			return strings.Compare(a.orderAt, b.orderAt)
		}
		return cmpAgyStep(a.toolStep, b.toolStep)
	})
	var out []proto.ChatSubagent
	for _, agent := range found {
		out = append(out, agent.ChatSubagent)
	}
	return out
}

func agySubagentState(meta agySubagentMeta, tail agyRecordTail, started time.Time) string {
	switch {
	case meta.State == "SUBAGENT_STATE_KILLED":
		return proto.ChatAgentStopped
	case tail.kind == "ERROR_MESSAGE":
		return proto.ChatAgentFailed
	case tail.finalReply:
		return proto.ChatAgentDone
	default:
		return agyLiveState(tail.at, started)
	}
}

func agyLiveState(written, started time.Time) string {
	if agyWrittenSince(written, started) {
		return proto.ChatAgentRunning
	}
	return proto.ChatAgentInterrupted
}
