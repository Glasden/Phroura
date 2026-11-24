package helper

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os"
	"path"
	"slices"
	"strings"
	"time"
	"unicode"

	"phroura/internal/proto"
)

const statsSummaryDelegatedTitleLimit = 1 << 20

type statsSummaryTitleTarget struct {
	key       statsSummarySessionKey
	delegated bool
}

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

func (q *statsSummaryQueue) fillTitles(ctx context.Context, roots statsRoots, targets []statsSummaryTitleTarget, rows []proto.StatsSummaryRow) {
	if len(targets) == 0 {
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
	for _, target := range targets {
		key := target.key
		if wanted[key.agent] == nil {
			wanted[key.agent] = make(map[string]bool)
		}
		wanted[key.agent][key.id] = true
	}
	best := make(map[statsSummarySessionKey]sessionRecord, len(targets))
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
	prefix, _, _ := strings.Cut(proto.SpawnPromptSource, "%s")
	delegatedTitles := make(map[statsSummarySessionKey]string)
	for i, target := range targets {
		session := best[target.key].value
		title := session.Title
		if target.delegated && strings.HasPrefix(title, prefix) {
			var found bool
			title, found = delegatedTitles[target.key]
			if !found {
				title = scan.statsSummaryDelegatedTitle(target.key.agent, session.TranscriptPath, prefix)
				delegatedTitles[target.key] = title
			}
		}
		rows[i].Session.Title = title
	}
	if len(q.titles.files) >= sessionMaxCache {
		scan.pruneCache()
	}
}

// Only the first line of the brief can become a title. Stop at the first
// marked prompt or request, and never read past the bounded transcript prefix.
func (s *sessionScan) statsSummaryDelegatedTitle(agent, name, prefix string) string {
	if s.ctx.Err() != nil {
		return ""
	}
	f, err := openRegularFile(name)
	if err != nil {
		return ""
	}
	defer f.Close()
	if s.cache.onRead != nil {
		s.cache.onRead(name)
	}
	lines := bufio.NewScanner(io.LimitReader(f, statsSummaryDelegatedTitleLimit))
	lines.Buffer(make([]byte, 4096), statsSummaryDelegatedTitleLimit)
	for s.ctx.Err() == nil && lines.Scan() {
		prompt, request := statsSummaryDelegatedPrompt(agent, lines.Bytes())
		if request {
			break
		}
		if !strings.HasPrefix(prompt, prefix) {
			continue
		}
		_, brief, _ := strings.Cut(prompt, "\n")
		for line := range strings.SplitSeq(brief, "\n") {
			if strings.TrimSpace(line) != "" {
				return proto.SessionTitle(strings.TrimLeftFunc(line, func(r rune) bool { return r == '#' || unicode.IsSpace(r) }))
			}
		}
		break
	}
	return ""
}

func statsSummaryDelegatedPrompt(agent string, line []byte) (prompt string, request bool) {
	var row struct {
		Type, RequestID                      string
		IsMeta, IsVirtual, IsAPIErrorMessage bool
		Message                              struct {
			Model          string
			Content, Usage json.RawMessage
		}
		Payload json.RawMessage
	}
	if json.Unmarshal(line, &row) != nil {
		return "", false
	}
	switch agent {
	case proto.AgentClaude:
		switch row.Type {
		case "api-request":
			return "", !row.IsVirtual
		case "assistant":
			// Older records have only the assistant entry for a request.
			return "", !row.IsVirtual && (row.IsAPIErrorMessage || row.RequestID != "" && row.Message.Model != "<synthetic>" &&
				len(row.Message.Usage) > 0 && row.Message.Usage[0] == '{')
		case "user":
			if !row.IsMeta {
				return claudeUserText(row.Message.Content), false
			}
		}
	case proto.AgentCodex:
		switch row.Type {
		case "token_usage_record":
			return "", true
		case "response_item":
			return statsSummaryCodexUserText(row.Payload), false
		}
	}
	return "", false
}

func statsSummaryCodexUserText(payload json.RawMessage) string {
	var message struct {
		Type, Role string
		Content    json.RawMessage
	}
	if json.Unmarshal(payload, &message) != nil || message.Type != "message" || message.Role != "user" {
		return ""
	}
	var text string
	if json.Unmarshal(message.Content, &text) == nil {
		return text
	}
	var blocks []struct{ Type, Text string }
	if json.Unmarshal(message.Content, &blocks) == nil {
		for _, block := range blocks {
			if block.Type == "input_text" {
				return block.Text
			}
		}
	}
	return ""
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
