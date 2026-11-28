package helper

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path"
	"sort"
	"strings"
	"time"

	"phroura/internal/proto"
)

const (
	sessionWindow        = 64 << 10
	sessionIndexWindow   = 1 << 20
	sessionScanTimeout   = 5 * time.Second
	sessionMaxCandidates = 10000
	sessionMaxEntries    = 100000 // shared by root expansion and transcript discovery
	sessionMaxDepth      = 16     // below Codex's sessions directory
	sessionMaxRoots      = 256    // expanded roots, across both agents
	sessionMaxCache      = 8192   // transcripts (including skipped files) and indexes
)

type sessionRecord struct {
	value   proto.AgentSession
	updated time.Time
	// named is the name the user or the agent gave the conversation, of the titles
	// that can name it: an adapter whose windows may miss it keeps it from the
	// transcript's last read.
	named string
}

type sessionCacheEntry struct {
	mtime    time.Time
	size     int64
	kind     string        // a configured root can expose one path to different adapters
	record   sessionRecord // empty ID also caches the decision to skip a file
	titles   map[string]string
	sessions map[string]proto.AgentSession
}

// Only the serialized request handler accesses this cache. Search workers
// receive their own candidate snapshot. onRead lets tests observe cache misses.
type sessionCache struct {
	files  map[string]sessionCacheEntry
	onRead func(string)
}

type sessionCandidate struct {
	name, root, agent string
	info              os.FileInfo
}

type sessionScan struct {
	statsRoots statsRoots
	ctx        context.Context
	cache      *sessionCache
	seen       map[string]bool
	entries    int
	candidates []sessionCandidate
	indexes    map[string]map[string]proto.AgentSession
	titles     map[string]map[string]string
}

func (s *serveState) sessionsList(ctx context.Context, p proto.SessionsListParams) proto.SessionsListResult {
	ctx, cancel := context.WithTimeout(ctx, sessionScanTimeout)
	defer cancel()
	since, _ := time.Parse(time.RFC3339, p.Since)
	scan := s.scanSessions(ctx, p, since)
	s.rememberStatsRoots(ctx, scan.statsRoots)
	defer scan.pruneCache()
	best := make(map[string]sessionRecord)
	ordered := []sessionRecord{}
	for _, candidate := range scan.candidates {
		if ctx.Err() != nil {
			break
		}
		if len(ordered) >= p.ListLimit() && candidate.info.ModTime().Before(ordered[p.ListLimit()-1].updated) {
			break
		}
		record := scan.transcript(candidate)
		if record.value.ID == "" || record.updated.Before(since) || ctx.Err() != nil {
			continue
		}
		scan.describe(candidate, &record.value)
		key := candidate.agent + "\x00" + record.value.ID
		if previous, ok := best[key]; ok && !record.updated.After(previous.updated) {
			continue
		}
		if _, ok := best[key]; ok {
			for i, old := range ordered {
				if old.value.Agent == record.value.Agent && old.value.ID == record.value.ID {
					ordered = append(ordered[:i], ordered[i+1:]...)
					break
				}
			}
		}
		best[key] = record
		at := sort.Search(len(ordered), func(i int) bool { return sessionBefore(record, ordered[i]) })
		ordered = append(ordered, sessionRecord{})
		copy(ordered[at+1:], ordered[at:])
		ordered[at] = record
		// Keep only the best limit unique IDs while scanning older candidates.
		if len(ordered) > p.ListLimit() {
			old := ordered[len(ordered)-1].value
			delete(best, old.Agent+"\x00"+old.ID)
			ordered = ordered[:p.ListLimit()]
		}
	}
	if len(ordered) > 0 {
		roles := s.roles.current(s.cli.env)
		for i := range ordered {
			value := &ordered[i].value
			value.Role = roles[roleKey{value.Agent, value.ID}]
		}
	}
	return sessionResult(ordered)
}

func (s *serveState) scanSessions(ctx context.Context, p proto.SessionsListParams, since time.Time) *sessionScan {
	if s.sessions == nil {
		s.sessions = &sessionCache{files: make(map[string]sessionCacheEntry)}
	}
	scan := &sessionScan{ctx: ctx, cache: s.sessions, seen: make(map[string]bool), statsRoots: make(statsRoots)}
	agents := p.Agents
	if len(agents) == 0 {
		agents = proto.SessionAgents
	}
	home, _ := s.cli.env.homeDir()
	rootsSeen := make(map[string]bool)
	for _, agent := range agents {
		reader, ok := lookupAdapter(agent).(sessionReader)
		if !ok {
			continue
		}
		for _, pattern := range p.RootsOf(agent) {
			for _, root := range scan.expandRoots(pattern, home) {
				key := agent + "\x00" + root
				if rootsSeen[key] || len(rootsSeen) >= sessionMaxRoots || ctx.Err() != nil {
					continue
				}
				rootsSeen[key] = true
				scan.statsRoots.add(agent, root)
				reader.FindTranscripts(scan, root, since)
			}
		}
	}
	sort.Slice(scan.candidates, func(i, j int) bool {
		a, b := scan.candidates[i], scan.candidates[j]
		if !a.info.ModTime().Equal(b.info.ModTime()) {
			return a.info.ModTime().After(b.info.ModTime())
		}
		return a.name < b.name
	})
	return scan
}

func (s *sessionScan) pruneCache() {
	for name := range s.cache.files {
		if !s.seen[name] {
			delete(s.cache.files, name)
		}
	}
}

func (s *sessionScan) describe(candidate sessionCandidate, session *proto.AgentSession) {
	session.Agent, session.Root, session.TranscriptPath = candidate.agent, candidate.root, candidate.name
	if titler, ok := lookupAdapter(candidate.agent).(sessionTitler); ok {
		if s.titles == nil {
			s.titles = make(map[string]map[string]string)
		}
		key := candidate.agent + "\x00" + candidate.root
		titles, ok := s.titles[key]
		if !ok {
			titles = titler.Titles(s, candidate.root)
			s.titles[key] = titles
		}
		// A title kept outside the transcript names the conversation over what the
		// transcript says; without one, the transcript's stands.
		if title := titles[session.ID]; title != "" {
			session.Title = title
		}
	}
}

func sessionBefore(a, b sessionRecord) bool {
	if !a.updated.Equal(b.updated) {
		return a.updated.After(b.updated)
	}
	if a.value.Agent != b.value.Agent {
		return a.value.Agent < b.value.Agent
	}
	return a.value.ID < b.value.ID
}

func sessionResult(records []sessionRecord) proto.SessionsListResult {
	r := proto.SessionsListResult{Sessions: make([]proto.AgentSession, 0, len(records))}
	// Include the RPC envelope (with room for Conn's numeric request IDs),
	// then reserve another 4 KiB. Measure JSON escaping, not raw string sizes.
	envelope, _ := json.Marshal(proto.Message{JSONRPC: "2.0", ID: json.RawMessage("18446744073709551615"), Result: json.RawMessage(`{"sessions":[]}`)})
	size := len(envelope)
	for _, record := range records {
		b, _ := json.Marshal(record.value)
		if size+len(b)+1 > proto.MaxMessageSize-4096 {
			break
		}
		size += len(b) + 1
		r.Sessions = append(r.Sessions, record.value)
	}
	return r
}

// Read directories in bounded batches rather than os.ReadDir's unbounded
// allocation/sort. Symlink entries are never followed during discovery.
func (s *sessionScan) readDir(name string, visit func(os.DirEntry)) {
	if s.ctx.Err() != nil || s.entries >= sessionMaxEntries {
		return
	}
	f, err := openDirectory(name)
	if err != nil {
		return
	}
	defer f.Close()
	for s.ctx.Err() == nil && s.entries < sessionMaxEntries {
		n := min(128, sessionMaxEntries-s.entries)
		entries, err := f.ReadDir(n)
		s.entries += len(entries)
		for _, entry := range entries {
			if s.ctx.Err() != nil {
				return
			}
			visit(entry)
		}
		if err != nil {
			return
		}
	}
}

func (s *sessionScan) expandRoots(pattern, home string) []string {
	if pattern == "~" || strings.HasPrefix(pattern, "~/") {
		if home == "" {
			return nil
		}
		pattern = home + strings.TrimPrefix(pattern, "~")
	}
	if !path.IsAbs(pattern) {
		return nil
	}
	roots := []string{"/"}
	for _, part := range strings.Split(pattern, "/") {
		if part == "" {
			continue
		}
		next := []string{}
		for _, root := range roots {
			if s.ctx.Err() != nil {
				break
			}
			if strings.Contains(part, "*") {
				s.readDir(root, func(entry os.DirEntry) {
					matched, _ := path.Match(part, entry.Name())
					if matched && len(next) < sessionMaxRoots {
						name := path.Join(root, entry.Name())
						if info, err := os.Stat(name); err == nil && info.IsDir() {
							next = append(next, name)
						}
					}
				})
			} else if info, err := os.Stat(path.Join(root, part)); err == nil && info.IsDir() {
				next = append(next, path.Join(root, part))
			}
		}
		roots = next
	}
	for i := range roots {
		roots[i] = path.Clean(roots[i])
	}
	return roots
}

func (s *sessionScan) addCandidate(name, root, agent string, entry os.DirEntry, since time.Time) {
	if !entry.Type().IsRegular() || len(s.candidates) >= sessionMaxCandidates || s.ctx.Err() != nil {
		return
	}
	info, err := entry.Info()
	if err != nil || !info.Mode().IsRegular() {
		return
	}
	s.seen[name] = true
	if !info.ModTime().Before(since) {
		s.candidates = append(s.candidates, sessionCandidate{name, root, agent, info})
	}
}

func (s *sessionScan) claudeCandidates(root string, since time.Time) {
	s.groupedCandidates(root, "projects", proto.AgentClaude, since, true)
}

// groupedCandidates scans one level below subdir. filenameID validates Claude's
// filename-based IDs; other formats may keep their IDs inside the first record.
func (s *sessionScan) groupedCandidates(root, subdir, agent string, since time.Time, filenameID bool) {
	base := path.Join(root, subdir)
	s.readDir(base, func(dir os.DirEntry) {
		if !dir.IsDir() {
			return
		}
		project := path.Join(base, dir.Name())
		s.readDir(project, func(entry os.DirEntry) {
			if strings.HasSuffix(entry.Name(), ".jsonl") && (!filenameID || proto.ValidAgentSessionID(strings.TrimSuffix(entry.Name(), ".jsonl"))) {
				s.addCandidate(path.Join(project, entry.Name()), root, agent, entry, since)
			}
		})
	})
}

func (s *sessionScan) codexCandidates(root, dir string, depth int, since time.Time) {
	if depth > sessionMaxDepth || len(s.candidates) >= sessionMaxCandidates {
		return
	}
	s.readDir(dir, func(entry os.DirEntry) {
		name := path.Join(dir, entry.Name())
		if entry.IsDir() {
			s.codexCandidates(root, name, depth+1, since)
		} else if strings.HasPrefix(entry.Name(), "rollout-") && strings.HasSuffix(entry.Name(), ".jsonl") {
			s.addCandidate(name, root, proto.AgentCodex, entry, since)
		}
	})
}

func (s *sessionScan) cached(name string, info os.FileInfo) (sessionCacheEntry, bool) {
	s.seen[name] = true
	entry, ok := s.cache.files[name]
	return entry, ok && entry.size == info.Size() && entry.mtime.Equal(info.ModTime())
}

func (s *sessionScan) store(name string, info os.FileInfo, entry sessionCacheEntry) {
	entry.mtime, entry.size = info.ModTime(), info.Size()
	if _, ok := s.cache.files[name]; ok || len(s.cache.files) < sessionMaxCache {
		s.cache.files[name] = entry
	}
}

func (s *sessionScan) transcript(c sessionCandidate) sessionRecord {
	if entry, ok := s.cached(c.name, c.info); ok && entry.kind == c.agent {
		return entry.record
	}
	reader, ok := lookupAdapter(c.agent).(sessionReader)
	if !ok {
		return sessionRecord{}
	}
	record, ok := reader.ReadTranscript(s, c)
	if !ok {
		return sessionRecord{}
	}
	if s.ctx.Err() == nil {
		s.store(c.name, c.info, sessionCacheEntry{kind: c.agent, record: record})
	}
	return record
}

// For a small transcript, read once. For a large one, discard partial
// boundary lines. Keep the raw head too: Codex can decode a partial first line.
func (s *sessionScan) readWindows(name string, size int64, window int, both bool) (head, tail []byte, ok bool) {
	if s.ctx.Err() != nil {
		return nil, nil, false
	}
	f, err := openRegularFile(name)
	if err != nil {
		return nil, nil, false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() != size {
		return nil, nil, false
	}
	if s.cache.onRead != nil {
		s.cache.onRead(name)
	}
	if both && size <= int64(2*window) {
		data := make([]byte, int(size))
		_, err = io.ReadFull(f, data)
		return data, data, err == nil
	}
	if both {
		head = make([]byte, window)
		if _, err = io.ReadFull(f, head); err != nil || s.ctx.Err() != nil {
			return nil, nil, false
		}
	}
	start := max(int64(0), size-int64(window))
	tail = make([]byte, int(size-start))
	if _, err = f.ReadAt(tail, start); err != nil {
		return nil, nil, false
	}
	if start > 0 {
		// Conservatively discard the first line even if the window happens
		// to start exactly at a line boundary; indexes require this too.
		if end := bytes.IndexByte(tail, '\n'); end >= 0 {
			tail = tail[end+1:]
		} else {
			tail = nil
		}
	}
	if both {
		// The head is raw for Codex; Claude trims its partial final line.
		return head, tail, true
	}
	return nil, tail, true
}

func sessionTime(value string) time.Time {
	t, _ := time.Parse(time.RFC3339Nano, value)
	return t
}

func sessionStamp(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }
