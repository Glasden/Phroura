package helper

import (
	"context"
	"io"
	"os"
	"path"
	"slices"
	"strings"
	"time"

	"phroura/internal/proto"
)

func statsSummaryRoots(env Env, home string, configured statsRoots, agentFilter string) statsRoots {
	roots := make(statsRoots)
	add := func(entries statsRoots) {
		for agent, paths := range entries {
			if agentFilter != "" && agent != agentFilter {
				continue
			}
			for _, root := range paths {
				if !path.IsAbs(root) || !proto.ValidSessionRoot(root) || slices.Contains(roots[agent], root) {
					continue
				}
				if info, err := os.Stat(root); err == nil && info.IsDir() {
					roots[agent] = append(roots[agent], root)
				}
			}
		}
	}
	if home != "" {
		add(statsDefaultRoots(env, home))
	}
	add(configured)
	return roots
}

func (q *statsSummaryQueue) fillTitles(ctx context.Context, roots statsRoots, keys []statsSummarySessionKey, rows []proto.StatsSummaryRow) {
	if len(keys) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, sessionScanTimeout)
	defer cancel()
	if q.titles == nil {
		q.titles = &sessionCache{files: make(map[string]sessionCacheEntry)}
	}
	// The summary worker and sessions.list's request handler run concurrently.
	// Use the same sessionScan cache implementation, owned by this worker.
	scan := &sessionScan{ctx: ctx, cache: q.titles, seen: make(map[string]bool)}
	wanted := make(map[string]map[string]bool)
	for _, key := range keys {
		if wanted[key.agent] == nil {
			wanted[key.agent] = make(map[string]bool)
		}
		wanted[key.agent][key.id] = true
	}
	best := make(map[statsSummarySessionKey]sessionRecord, len(keys))
	for _, agent := range proto.SessionAgents {
		reader, ok := lookupAdapter(agent).(sessionReader)
		ids := wanted[agent]
		if !ok || len(ids) == 0 {
			continue
		}
		for _, root := range roots[agent] {
			if ctx.Err() != nil {
				break
			}
			scan.candidates = scan.candidates[:0]
			if agent == proto.AgentClaude {
				statsSummaryClaudeCandidates(scan, root, ids)
			} else {
				reader.FindTranscripts(scan, root, time.Time{})
			}
			for _, candidate := range scan.candidates {
				if ctx.Err() != nil {
					break
				}
				var record sessionRecord
				switch agent {
				case proto.AgentCodex:
					if id := statsCodexTranscript(candidate.name).Session; id != "" && !ids[id] {
						continue
					}
					record = statsSummaryCodexRecord(scan, candidate)
					if ids[record.value.ID] {
						scan.describe(candidate, &record.value)
					}
				case proto.AgentAgy:
					id := path.Base(path.Dir(path.Dir(path.Dir(candidate.name))))
					if !ids[id] {
						continue
					}
					record = scan.transcript(candidate)
				default:
					record = scan.transcript(candidate)
				}
				if !ids[record.value.ID] {
					continue
				}
				key := statsSummarySessionKey{agent, record.value.ID}
				previous := best[key]
				if previous.value.ID == "" || record.updated.After(previous.updated) ||
					record.updated.Equal(previous.updated) && candidate.name < previous.value.TranscriptPath {
					record.value.TranscriptPath = candidate.name
					best[key] = record
				}
			}
		}
	}
	for i, key := range keys {
		rows[i].Session.Title = best[key].value.Title
	}
	if len(q.titles.files) >= sessionMaxCache {
		scan.pruneCache()
	}
}

func statsSummaryClaudeCandidates(scan *sessionScan, root string, ids map[string]bool) {
	base := path.Join(root, "projects")
	scan.readDir(base, func(dir os.DirEntry) {
		if !dir.IsDir() {
			return
		}
		project := path.Join(base, dir.Name())
		scan.readDir(project, func(entry os.DirEntry) {
			if id, ok := strings.CutSuffix(entry.Name(), ".jsonl"); ok && ids[id] {
				scan.addCandidate(path.Join(project, entry.Name()), root, proto.AgentClaude, entry, time.Time{})
			}
		})
	})
}

// Codex titles are indexed separately. Use the sessions.list metadata decoder
// to identify the rollout, including exec and subagent records in the ledger.
func statsSummaryCodexRecord(scan *sessionScan, candidate sessionCandidate) sessionRecord {
	if entry, ok := scan.cached(candidate.name, candidate.info); ok && entry.kind == candidate.agent {
		return entry.record
	}
	f, err := openRegularFile(candidate.name)
	if err != nil {
		return sessionRecord{}
	}
	defer f.Close()
	if scan.cache.onRead != nil {
		scan.cache.onRead(candidate.name)
	}
	head, err := io.ReadAll(io.LimitReader(f, sessionWindow))
	if err != nil || scan.ctx.Err() != nil {
		return sessionRecord{}
	}
	kind, meta, ok := codexMetaLine(head)
	var record sessionRecord
	if ok && kind == "session_meta" && proto.ValidAgentSessionID(meta.ID) {
		record.value.ID, record.updated = meta.ID, candidate.info.ModTime()
	}
	scan.store(candidate.name, candidate.info, sessionCacheEntry{kind: candidate.agent, record: record})
	return record
}
