package helper

import (
	"cmp"
	"encoding/json"
	"slices"
	"sort"

	"phroura/internal/proto"
)

const maxAgentsSnapshotBytes = 512 << 10

func activeAgentSnapshotState(state string) bool {
	return state == proto.ChatAgentRunning || state == proto.ChatAgentIdle
}

func limitAgentsSnapshot(snapshot proto.ChatAgents) proto.ChatAgents {
	fits := func(a proto.ChatAgents) bool {
		encoded, _ := json.Marshal(a)
		return len(encoded) <= maxAgentsSnapshotBytes
	}
	if fits(snapshot) {
		return snapshot
	}
	snapshot.Workflows = slices.Clone(snapshot.Workflows)
	for i := range snapshot.Workflows {
		w := &snapshot.Workflows[i]
		if !activeAgentSnapshotState(w.State) {
			w.Agents = nil
		}
	}
	if fits(snapshot) {
		return snapshot
	}

	// Order the removals across all three lists. Keep each list's original
	// display order, regardless of the order in which entries were removed.
	type entry struct {
		started string
		active  bool
		rank    *int
	}
	var entries []entry
	workflowRanks := make([]int, len(snapshot.Workflows))
	subagentRanks := make([]int, len(snapshot.Subagents))
	swarmRanks := make([]int, len(snapshot.Swarms))
	for i, w := range snapshot.Workflows {
		entries = append(entries, entry{w.StartedAt, activeAgentSnapshotState(w.State), &workflowRanks[i]})
	}
	for i, a := range snapshot.Subagents {
		entries = append(entries, entry{a.StartedAt, activeAgentSnapshotState(a.State), &subagentRanks[i]})
	}
	for i, s := range snapshot.Swarms {
		entries = append(entries, entry{s.StartedAt, activeAgentSnapshotState(s.State), &swarmRanks[i]})
	}
	slices.SortStableFunc(entries, func(a, b entry) int {
		if a.active != b.active {
			if a.active {
				return 1
			}
			return -1
		}
		return cmp.Compare(a.started, b.started)
	})
	for i, e := range entries {
		*e.rank = i
	}
	afterRemoving := func(count int) proto.ChatAgents {
		return proto.ChatAgents{
			Workflows: keepAgentsSnapshotEntries(snapshot.Workflows, workflowRanks, count),
			Subagents: keepAgentsSnapshotEntries(snapshot.Subagents, subagentRanks, count),
			Swarms:    keepAgentsSnapshotEntries(snapshot.Swarms, swarmRanks, count),
		}
	}
	count := sort.Search(len(entries), func(n int) bool { return fits(afterRemoving(n)) })
	return afterRemoving(count)
}

func keepAgentsSnapshotEntries[T any](items []T, ranks []int, removed int) []T {
	var kept []T
	for i, item := range items {
		if ranks[i] >= removed {
			kept = append(kept, item)
		}
	}
	return kept
}
