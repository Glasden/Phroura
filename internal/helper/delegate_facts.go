package helper

import (
	"os"
	"time"

	"phroura/internal/delegation"
	"phroura/internal/proto"
)

// sameDelegationParent compares stored identities without inspecting processes.
// Older records may lack serverPid/serverStart (protocol §6.12).
func sameDelegationParent(a, b proto.SpawnMeta) bool {
	return a.ParentSocket == b.ParentSocket && a.Parent == b.Parent &&
		(a.ServerPid == 0 || b.ServerPid == 0 || a.ServerPid == b.ServerPid) &&
		(a.ServerStart == "" || b.ServerStart == "" || a.ServerStart == b.ServerStart)
}

// sharedDelegations finds writers in the same work tree during this round,
// across all parents. It only reads meta.json, base.json and end.json through
// the pinned result-directory roots; unreadable/malformed records are skipped.
func sharedDelegations(env Env, meta proto.SpawnMeta, base, end proto.FactsSnapshot) []delegation.WritesScope {
	start, err := time.Parse(time.RFC3339Nano, base.At)
	if err != nil || base.Root == "" {
		return nil
	}
	stop, err := time.Parse(time.RFC3339Nano, end.At)
	if err != nil || stop.Before(start) {
		return nil
	}
	now := env.now()
	var others []delegation.WritesScope
	for _, m := range spawnMetas(env) {
		if m.ID == meta.ID || m.Round < 1 || len(m.Writes) == 0 ||
			m.Name == meta.Name && sameDelegationParent(meta, m) {
			continue
		}
		root, err := spawnDirectory(env, m.ID)
		if err != nil {
			continue
		}
		var otherBase, otherEnd proto.FactsSnapshot
		hasBase := delegateReadJSON(root, proto.SpawnBaseFile, &otherBase)
		// A missing end is still running; an unreadable or malformed end is not
		// evidence of a running round, so skip it rather than invent overlap.
		_, statErr := root.Lstat(proto.SpawnEndFile)
		hasEnd := delegateReadJSON(root, proto.SpawnEndFile, &otherEnd)
		root.Close()
		if !hasBase || otherBase.Root != base.Root || !hasEnd && !os.IsNotExist(statErr) {
			continue
		}
		otherStart, err := time.Parse(time.RFC3339Nano, otherBase.At)
		if err != nil {
			continue
		}
		otherStop := now
		if hasEnd {
			otherStop, err = time.Parse(time.RFC3339Nano, otherEnd.At)
			if err != nil {
				continue
			}
		}
		if otherStop.Before(otherStart) || otherStop.Before(start) || stop.Before(otherStart) {
			continue
		}
		others = append(others, delegation.WritesScope{Name: m.Name, CWD: m.CWD, Writes: m.Writes})
	}
	return others
}
