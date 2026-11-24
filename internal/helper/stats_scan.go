package helper

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"phroura/internal/proto"
)

const (
	statsScanInterval = 60 * time.Second
	statsScanTimeout  = 30 * time.Second
	statsRootsLimit   = 1 << 20
	statsCursorLimit  = 128 << 20
)

type statsRoots map[string][]string

func (r statsRoots) add(agent, root string) bool {
	if !proto.SupportsStats(agent) || !path.IsAbs(root) || !proto.ValidSessionRoot(root) {
		return false
	}
	root = path.Clean(root)
	list := r[agent]
	if len(list) >= proto.MaxStatsRootsPerAgent || slices.Contains(list, root) {
		return false
	}
	r[agent] = append(list, root)
	return true
}

func statsReadJSON(dir *statsDirectory, name string, limit int64, out any) error {
	f, err := dir.open(name, false)
	if err != nil {
		return err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return err
	}
	if int64(len(data)) > limit {
		return errStatsReadLimit
	}
	return json.Unmarshal(data, out)
}

func loadStatsRoots(dir *statsDirectory) (statsRoots, error) {
	var raw statsRoots
	err := statsReadJSON(dir, path.Base(proto.StatsRootsFile), statsRootsLimit, &raw)
	if os.IsNotExist(err) {
		err = nil
	}
	roots := make(statsRoots)
	for agent, entries := range raw {
		for _, root := range entries {
			roots.add(agent, root)
		}
	}
	return roots, err
}

func (s *serveState) rememberStatsRoots(ctx context.Context, added statsRoots) {
	if len(added) == 0 {
		return
	}
	dir, err := s.cli.openStatsDir(true)
	if err == nil {
		defer dir.Close()
		err = dir.locked(ctx, func() error {
			roots, err := loadStatsRoots(dir)
			if err != nil {
				return err
			}
			changed := false
			for agent, entries := range added {
				for _, root := range entries {
					if roots.add(agent, root) {
						changed = true
					}
				}
			}
			if !changed {
				return nil
			}
			return dir.writeJSON(path.Base(proto.StatsRootsFile), roots)
		})
	}
	if err != nil && !errors.Is(err, errors.ErrUnsupported) && ctx.Err() == nil {
		s.statsLog("stats could not save record roots")
	}
}

func (d *statsDirectory) writeJSON(name string, value any) error {
	b, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return d.atomic(name, append(b, '\n'))
}

func statsDefaultRoots(env Env, home string) statsRoots {
	roots := make(statsRoots)
	for kind, adapter := range statsRecordAdapters {
		roots[kind] = []string{adapter.defaultRoot(env, home)}
	}
	return roots
}

func statsCodexRoot(env Env, home string) string {
	codex := env.getenv("CODEX_HOME")
	if strings.HasPrefix(codex, "~/") {
		codex = path.Join(home, codex[2:])
	}
	if !path.IsAbs(codex) {
		return path.Join(home, ".codex")
	}
	return path.Clean(codex)
}

type statsCandidate struct {
	file   string
	record statsTranscript
}

func statsCandidates(ctx context.Context, roots statsRoots) []statsCandidate {
	var all []statsCandidate
	seen := make(map[string]bool)
	add := func(name string, record statsTranscript) {
		if !seen[name] {
			seen[name] = true
			all = append(all, statsCandidate{name, record})
		}
	}
	for agent, entries := range roots {
		if adapter, ok := statsRecordAdapters[agent]; ok {
			for _, root := range entries {
				adapter.find(ctx, root, add)
			}
		}
	}
	slices.SortFunc(all, func(a, b statsCandidate) int { return strings.Compare(a.file, b.file) })
	return all
}

func statsReadDir(ctx context.Context, name string, visit func(string, os.DirEntry)) {
	if ctx.Err() != nil {
		return
	}
	dir, err := openDirectory(name)
	if err != nil {
		return
	}
	defer dir.Close()
	for ctx.Err() == nil {
		entries, err := dir.ReadDir(128)
		for _, entry := range entries {
			if ctx.Err() != nil {
				return
			}
			visit(path.Join(name, entry.Name()), entry)
		}
		if err != nil {
			return
		}
	}
}

func statsClaudeCandidates(ctx context.Context, root string, add func(string, statsTranscript)) {
	statsReadDir(ctx, path.Join(root, "projects"), func(project string, e os.DirEntry) {
		if !e.IsDir() {
			return
		}
		statsReadDir(ctx, project, func(name string, e os.DirEntry) {
			if e.IsDir() {
				if proto.ValidAgentSessionID(e.Name()) {
					statsClaudeSubagents(ctx, name, add)
				}
			} else if e.Type().IsRegular() && strings.HasSuffix(name, ".jsonl") {
				record := statsClaudeTranscript(name)
				if proto.ValidAgentSessionID(record.Session) {
					add(name, record)
				}
			}
		})
	})
}

func statsAgyCandidates(ctx context.Context, root string, add func(string, statsTranscript)) {
	indexes := &sessionScan{ctx: ctx, cache: &sessionCache{files: make(map[string]sessionCacheEntry)}, seen: make(map[string]bool)}
	statsReadDir(ctx, path.Join(root, "antigravity-cli/brain"), func(_ string, e os.DirEntry) {
		if !e.IsDir() {
			return
		}
		name := agyTranscript(root, e.Name())
		if name == "" {
			return
		}
		if info, err := os.Lstat(name); err == nil && info.Mode().IsRegular() {
			cwd := indexes.agySessionIndexes(root)[e.Name()].CWD
			add(name, statsAgyTranscript(name, cwd))
		}
	})
}

func statsClaudeSubagents(ctx context.Context, sessionDir string, add func(string, statsTranscript)) {
	children := path.Join(sessionDir, "subagents")
	visit := func(name string, e os.DirEntry) {
		if e.Type().IsRegular() && strings.HasPrefix(e.Name(), "agent-") && strings.HasSuffix(e.Name(), ".jsonl") {
			record := statsClaudeTranscript(name)
			if record.Subagent != "" && proto.ValidAgentSessionID(record.Session) {
				add(name, record)
			}
		}
	}
	statsReadDir(ctx, children, visit)
	statsReadDir(ctx, path.Join(children, "workflows"), func(workflow string, e os.DirEntry) {
		if e.IsDir() {
			statsReadDir(ctx, workflow, visit)
		}
	})
}

var statsCodexDateParts = []*regexp.Regexp{
	regexp.MustCompile(`^[0-9]{4}$`),
	regexp.MustCompile(`^[0-9]{2}$`),
	regexp.MustCompile(`^[0-9]{2}$`),
}

func statsCodexCandidates(ctx context.Context, dir string, level int, add func(string, statsTranscript)) {
	statsReadDir(ctx, dir, func(name string, e os.DirEntry) {
		if level < len(statsCodexDateParts) {
			if e.IsDir() && statsCodexDateParts[level].MatchString(e.Name()) {
				statsCodexCandidates(ctx, name, level+1, add)
			}
		} else if e.Type().IsRegular() && strings.HasPrefix(e.Name(), "rollout-") && strings.HasSuffix(e.Name(), ".jsonl") {
			add(name, statsTranscript{Agent: (codexAgent{}).Kind()})
		}
	})
}

type statsFileCursor struct {
	Device uint64 `json:"device"`
	Inode  uint64 `json:"inode"`
	Size   int64  `json:"size"`
	// Version is the extraction rules' version the file is read under.
	Version int `json:"version,omitempty"`
	statsExtractCursor
}

// statsExtractVersions are the extraction rules' versions by agent (§6.35): a
// file read under an older one is read again from the start, and the rows that
// repair one already written are written again (statsSeenRequest.rewrites);
// reading the ledger, the later row replaces the earlier. Claude 1 reads the
// account and delegation. Codex 1 reads speed and the first session_meta's
// subagent, and Codex 2 reads delegation.
var statsExtractVersions = map[string]int{proto.AgentClaude: 1, proto.AgentCodex: 2}

type statsScanCursor struct {
	ScannedAt string                     `json:"scannedAt,omitempty"`
	After     string                     `json:"after,omitempty"`
	Files     map[string]statsFileCursor `json:"files"`
}

func readStatsCursor(dir *statsDirectory) (statsScanCursor, error) {
	var cursor statsScanCursor
	err := statsReadJSON(dir, path.Base(proto.StatsCursorFile), statsCursorLimit, &cursor)
	if os.IsNotExist(err) {
		err = nil
	}
	if cursor.Files == nil {
		cursor.Files = make(map[string]statsFileCursor)
	}
	return cursor, err
}

type statsScanRun struct {
	done   chan struct{}
	result proto.StatsScanResult
	err    error
}

type statsScanner struct {
	ctx     context.Context
	serve   *serveState
	dir     *statsDirectory
	mu      sync.Mutex
	active  *statsScanRun
	closing bool
	work    sync.WaitGroup

	// Only the current scan accesses these maps. Keep two months of IDs.
	compact  chan struct{}
	seenFrom time.Time
	seen     map[statsRequestKey]statsSeenRequest
}

type statsSeenRequest struct {
	session, kind         string
	speed, source, parent string
	hasAccount, hasOrigin bool
}

// rewrites says that row repairs the one already written for its request: it
// has the speed older rules did not read, the subagent older rules labelled the
// main thread (the parent was already right), the turn's TTFT that came
// later, or a previously missing account or origin. Another session's copy
// of the request (resume, fork) always leaves the first session's row in place.
func (s statsSeenRequest) rewrites(row proto.StatsLedgerLine) bool {
	if s.session != row.Session {
		return false
	}
	return s.speed == "" && row.Speed != "" ||
		s.source == "main" && row.Source == "subagent" && s.parent != "" && s.parent == row.Parent ||
		row.TTFTKind == proto.StatsTTFTTurn && s.kind != proto.StatsTTFTTurn ||
		!s.hasAccount && row.Account != "" || !s.hasOrigin && row.Origin != ""
}

func (s *statsScanner) trigger() *statsScanRun {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closing {
		return nil
	}
	if s.active != nil {
		return s.active
	}
	run := &statsScanRun{done: make(chan struct{})}
	s.active = run
	s.work.Go(func() {
		run.result, run.err = s.scan()
		if run.err != nil && s.ctx.Err() == nil {
			s.serve.statsLog("stats scan did not complete")
		}
		s.mu.Lock()
		s.active = nil
		close(run.done)
		s.mu.Unlock()
		select {
		case s.compact <- struct{}{}:
		default:
		}
	})
	return run
}

func (s *statsScanner) stop() {
	s.mu.Lock()
	s.closing = true
	s.mu.Unlock()
	s.work.Wait()
}

func (s *statsScanner) scan() (proto.StatsScanResult, error) {
	var result proto.StatsScanResult
	ctx, env, dir := s.ctx, s.serve.cli.env, s.dir
	lock, err := dir.scanLock(ctx)
	if err != nil {
		return result, err
	}
	defer lock.Close()

	now := env.now()
	s.seedSeen(now)
	cursor, err := readStatsCursor(dir)
	if err != nil {
		s.serve.statsLog("stats could not read scan cursor")
		cursor = statsScanCursor{Files: make(map[string]statsFileCursor)}
	}
	home, err := env.homeDir()
	if err != nil {
		return result, err
	}
	roots := statsDefaultRoots(env, home)
	configured, err := loadStatsRoots(dir)
	if err != nil {
		s.serve.statsLog("stats could not read record roots")
	}
	for agent, entries := range configured {
		for _, dir := range entries {
			// The default is additional to the configured directory cap.
			if !slices.Contains(roots[agent], dir) {
				roots[agent] = append(roots[agent], dir)
			}
		}
	}
	files := statsCandidates(ctx, roots)
	begin, found := slices.BinarySearchFunc(files, cursor.After, func(c statsCandidate, after string) int { return strings.Compare(c.file, after) })
	if found {
		begin++
	}
	left := int64(proto.MaxStatsScanReadBytes)
	var scanErr error
	for i := range files {
		if ctx.Err() != nil {
			scanErr = ctx.Err()
			break
		}
		// Give each file its own full budget when the total is nearly spent.
		if left < proto.MaxStatsScanFileBytes {
			break
		}
		f := files[(begin+i)%len(files)]
		next, read, err := s.scanFile(f, cursor.Files[f.file], now)
		left -= read
		cursor.After = f.file
		if err == nil {
			cursor.Files[f.file] = next
		} else if !os.IsNotExist(err) && scanErr == nil {
			scanErr = err
		}
	}
	if scanErr == nil {
		scanErr = ctx.Err()
	}
	if scanErr == nil {
		for name := range cursor.Files {
			if _, err := os.Lstat(name); os.IsNotExist(err) {
				delete(cursor.Files, name)
			}
		}
		cursor.ScannedAt = statsStamp(env.now(), time.Second)
		result.ScannedAt = cursor.ScannedAt
	}
	if err := dir.writeJSON(path.Base(proto.StatsCursorFile), cursor); err != nil {
		return result, err
	}
	return result, scanErr
}

func (s *statsScanner) seedSeen(now time.Time) {
	start := statsMonthStart(now).AddDate(0, -1, 0)
	if start.Equal(s.seenFrom) {
		return
	}
	s.seen = make(map[statsRequestKey]statsSeenRequest)
	s.seenFrom = start
	for month := start; month.Before(start.AddDate(0, 2, 0)); month = month.AddDate(0, 1, 0) {
		err := visitStatsMonth(s.ctx, s.dir, statsMonthName(statsRecords, month), nil, func(line []byte) {
			if row, ok := decodeStatsLedgerRow(line); ok && row.ID != "" {
				s.markSeen(row)
			}
		})
		if err != nil && s.ctx.Err() == nil {
			s.serve.statsLog("stats could not load recent ledger IDs")
		}
	}
}

func (s *statsScanner) markSeen(row proto.StatsLedgerLine) {
	month := statsMonthStart(sessionTime(row.End))
	if !month.Before(s.seenFrom) && month.Before(s.seenFrom.AddDate(0, 2, 0)) {
		s.seen[statsKey(row)] = statsSeenRequest{session: row.Session, kind: row.TTFTKind,
			speed: row.Speed, source: row.Source, parent: row.Parent, hasAccount: row.Account != "", hasOrigin: row.Origin != ""}
	}
}

func (s *statsScanner) scanFile(candidate statsCandidate, old statsFileCursor, now time.Time) (statsFileCursor, int64, error) {
	f, info, err := statsOpenTranscript(candidate.file, s.serve.cli.env)
	if err != nil {
		return old, 0, err
	}
	defer f.Close()
	dev, ino := statsFileIdentity(info)
	version := statsExtractVersions[candidate.record.Agent]
	if old.Device != dev || old.Inode != ino || old.Size > info.Size() || old.Claude.Carry != nil && old.Claude.Carry.Offset > info.Size() || old.Offset > info.Size() || old.Offset < 0 {
		old = statsFileCursor{Device: dev, Inode: ino, Version: version}
	}
	if old.Version < version {
		old = statsFileCursor{Device: dev, Inode: ino, Version: version}
	}
	old.Size = info.Size()
	if old.Offset == info.Size() {
		if now.Sub(info.ModTime()) >= statsClaudeQuiet && !old.Claude.Awaiting {
			// What a file says for all its requests stays: the account, the
			// delegation and whether the first request has gone by.
			s := old.Claude
			old.Claude = statsClaudeState{statsDelegationState: s.statsDelegationState, Account: s.Account}
		}
		return old, 0, nil
	}
	out, next, err := extractStats(s.ctx, f, info, candidate.record, old.statsExtractCursor, now, proto.MaxStatsScanFileBytes, false)
	if err != nil {
		return old, out.ReadBytes, err
	}
	rows := make([]proto.StatsLedgerLine, 0, len(out.Requests))
	staged := make(map[statsRequestKey]int)
	for _, request := range out.Requests {
		row := request.StatsLedgerLine
		key := statsKey(row)
		if index, ok := staged[key]; ok {
			rows[index] = row
			continue
		}
		if seen, ok := s.seen[key]; ok && !seen.rewrites(row) {
			continue
		}
		staged[key] = len(rows)
		rows = append(rows, row)
	}
	if err := appendStatsLedger(s.ctx, s.dir, statsRecords, rows); err != nil {
		return old, out.ReadBytes, err
	}
	for _, row := range rows {
		s.markSeen(row)
	}
	old.statsExtractCursor = next
	return old, out.ReadBytes, nil
}

func (s *serveState) statsLog(message string) {
	s.logMu.Lock()
	defer s.logMu.Unlock()
	s.writeServeLog(message)
}
