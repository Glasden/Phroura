package helper

import (
	"bufio"
	"context"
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

type statsTitleCandidateFinder interface {
	FindStatsTitleCandidates(scan *sessionScan, root string, ids map[string]bool)
}

type statsTitleRecordReader interface {
	// False skips a candidate based on its path before reading it.
	ReadStatsTitleRecord(scan *sessionScan, candidate sessionCandidate, ids map[string]bool) (sessionRecord, bool)
}

type statsDelegatedPromptReader interface {
	StatsDelegatedPrompt(line []byte) (prompt string, request bool)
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
		adapter := lookupAdapter(agent)
		reader, ok := adapter.(sessionReader)
		ids := wanted[agent]
		if !ok || len(ids) == 0 {
			continue
		}
		finder, _ := adapter.(statsTitleCandidateFinder)
		titleReader, _ := adapter.(statsTitleRecordReader)
		for _, root := range roots[agent] {
			if ctx.Err() != nil {
				break
			}
			scan.candidates = scan.candidates[:0]
			if finder != nil {
				finder.FindStatsTitleCandidates(scan, root, ids)
			} else {
				reader.FindTranscripts(scan, root, time.Time{})
			}
			for _, candidate := range scan.candidates {
				if ctx.Err() != nil {
					break
				}
				var record sessionRecord
				if titleReader != nil {
					var matched bool
					record, matched = titleReader.ReadStatsTitleRecord(scan, candidate, ids)
					if !matched {
						continue
					}
				} else {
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
			if strings.HasPrefix(line, "[phroura] ") || strings.TrimSpace(line) == "" {
				continue
			}
			return proto.SessionTitle(strings.TrimLeftFunc(line, func(r rune) bool { return r == '#' || unicode.IsSpace(r) }))
		}
		break
	}
	return ""
}

func statsSummaryDelegatedPrompt(agent string, line []byte) (prompt string, request bool) {
	if reader, ok := lookupAdapter(agent).(statsDelegatedPromptReader); ok {
		return reader.StatsDelegatedPrompt(line)
	}
	return "", false
}
