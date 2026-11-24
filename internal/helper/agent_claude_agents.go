package helper

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"phroura/internal/proto"
)

// A journal's "result" line carries the agent's whole result, and the summary
// those of all its agents: tens of kilobytes each in real runs (8 agents make a
// journal of 470 KB and a summary of 500 KB), so neither fits a small cap. A
// journal is read as it grows, each poll what was added, at most
// maxClaudeJournalRead of it; a line past maxClaudeJournalLine is passed over.
const (
	maxClaudeAgentMeta   = 64 << 10
	maxClaudeJournalLine = 4 << 20
	maxClaudeJournalRead = 16 << 20
	maxClaudeWorkflow    = 16 << 20
)

// Each path is statted each poll, including cached failures. No unchanged file
// is opened or parsed again. Identity and ownership supplement (mtime, size),
// so replacement by a symlink or a different file cannot retain old data.
type chatAgentsCache struct {
	ctx   context.Context // subscription lifetime when read from a live worker
	files map[string]chatAgentsFile
	seen  map[string]bool
	// journals are the workflows' journals as far as they were read, and starts
	// when the records of agents still at work began, which doesn't change as they
	// grow: such a record is not opened again till its agent ends.
	journals map[string]*claudeJournal
	starts   map[string]time.Time
	agy      agyAgentsCache
}
type chatAgentsFile struct {
	info  os.FileInfo
	value any
}

func (c *chatAgentsCache) cached(env Env, name string, read func() any) any {
	c.seen[name] = true
	info, err := os.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || !processOwnedBy(info, env) {
		delete(c.files, name)
		return nil
	}
	if old, ok := c.files[name]; ok && os.SameFile(old.info, info) && old.info.ModTime().Equal(info.ModTime()) && old.info.Size() == info.Size() {
		return old.value
	}
	value := read()
	c.files[name] = chatAgentsFile{info, value}
	return value
}

func (c *chatAgentsCache) object(env Env, name string, limit int64) map[string]json.RawMessage {
	value := c.cached(env, name, func() any {
		data := readSelfStateFile(env, name, limit)
		var fields map[string]json.RawMessage
		if !utf8.Valid(data) || json.Unmarshal(data, &fields) != nil {
			return nil
		}
		return fields
	})
	fields, _ := value.(map[string]json.RawMessage)
	return fields
}

func claudeAgentString(fields map[string]json.RawMessage, key string) string {
	var s string
	_ = json.Unmarshal(fields[key], &s)
	return s
}
func claudeAgentTrue(fields map[string]json.RawMessage, key string) bool {
	return bytes.Equal(bytes.TrimSpace(fields[key]), []byte("true"))
}
func claudeAgentNumber(fields map[string]json.RawMessage, key string) int64 {
	if !chatNonnegativeInteger(fields[key]) {
		return 0
	}
	n, err := strconv.ParseInt(string(bytes.TrimSpace(fields[key])), 10, 64)
	if err != nil {
		return 0
	}
	return max(n, 0)
}
func validClaudeAgentFileID(id string) bool {
	return len(id) >= 1 && len(id) <= 64 && strings.Trim(id, "0123456789abcdefghijklmnopqrstuvwxyz") == ""
}
func validClaudeWorkflowRun(run string) bool {
	return strings.HasPrefix(run, "wf_") && len(run) >= 4 && len(run) <= 63 && strings.Trim(run[3:], "0123456789abcdefghijklmnopqrstuvwxyz-") == ""
}

type claudeAgentRecord struct {
	start  time.Time
	end    time.Time
	failed bool
}

// record reads when an agent's record began and, for one that ended, whether its
// last word is an API error. While the agent is at work only the first is asked
// for, which is read once: its record changes several times a second.
func (c *chatAgentsCache) record(env Env, name string, ended bool) claudeAgentRecord {
	if start, ok := c.starts[name]; ok && !ended {
		c.seen[name] = true
		return claudeAgentRecord{start: start}
	}
	out := c.readRecord(env, name)
	if !out.start.IsZero() {
		c.starts[name] = out.start
	}
	return out
}

func (c *chatAgentsCache) readRecord(env Env, name string) claudeAgentRecord {
	value := c.cached(env, name, func() any {
		f, info, _, err := openChatFile(name, env)
		if err != nil {
			return nil
		}
		defer f.Close()
		var out claudeAgentRecord
		// Bound the first record by the same limit as Chat's other record readers.
		prefix, err := bufio.NewReader(io.NewSectionReader(f, 0, min(info.Size(), proto.MaxChatLineBytes+1))).ReadBytes('\n')
		if err != nil && err != io.EOF {
			return nil
		}
		if i := bytes.IndexByte(prefix, '\n'); i >= 0 {
			var first struct {
				Timestamp string `json:"timestamp"`
			}
			if utf8.Valid(prefix[:i]) && json.Unmarshal(prefix[:i], &first) == nil {
				out.start, _ = time.Parse(time.RFC3339Nano, first.Timestamp)
			}
		}
		begin := max(int64(0), info.Size()-(64<<10))
		tail, err := io.ReadAll(io.NewSectionReader(f, begin, 64<<10))
		if err != nil {
			return nil
		}
		if begin > 0 {
			if i := bytes.IndexByte(tail, '\n'); i >= 0 {
				tail = tail[i+1:]
			} else {
				tail = nil
			}
		}
		lines := bytes.Split(tail, []byte{'\n'})
		// An unfinished final line is not a record yet.
		foundAssistant := false
		for i := len(lines) - 2; i >= 0; i-- {
			var row map[string]json.RawMessage
			if !utf8.Valid(lines[i]) || json.Unmarshal(lines[i], &row) != nil {
				continue
			}
			if out.end.IsZero() {
				out.end, _ = time.Parse(time.RFC3339Nano, claudeAgentString(row, "timestamp"))
			}
			if !foundAssistant && claudeAgentString(row, "type") == "assistant" {
				out.failed = claudeAgentTrue(row, "isApiErrorMessage")
				foundAssistant = true
			}
			if foundAssistant && !out.end.IsZero() {
				break
			}
		}
		return out
	})
	out, _ := value.(claudeAgentRecord)
	return out
}

// ChatAgents only handles main conversations. Native agent transcripts have
// their own read-only subscriptions and must never recurse into background work.
func (claudeAgent) ChatAgents(env Env, record string, cache *chatAgentsCache) proto.ChatAgents {
	spec, _ := proto.LookupAgent(proto.AgentClaude)
	config := spec.TranscriptRoot(record)
	if config == "" || path.Base(path.Dir(path.Dir(record))) != "projects" {
		return proto.ChatAgents{}
	}
	if cache.files == nil {
		cache.files, cache.journals, cache.starts = map[string]chatAgentsFile{}, map[string]*claudeJournal{}, map[string]time.Time{}
	}
	cache.seen = map[string]bool{}
	defer func() {
		for name := range cache.files {
			if !cache.seen[name] {
				delete(cache.files, name)
			}
		}
		for name := range cache.journals {
			if !cache.seen[name] {
				delete(cache.journals, name)
			}
		}
		for name := range cache.starts {
			if !cache.seen[name] {
				delete(cache.starts, name)
			}
		}
		cache.seen = nil
	}()
	base := strings.TrimSuffix(record, ".jsonl")
	subdir := path.Join(base, "subagents")
	entries, err := os.ReadDir(subdir)
	if err != nil {
		return proto.ChatAgents{}
	}
	type orderedSub struct {
		agent proto.ChatSubagent
		start time.Time
	}
	var subs []orderedSub
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasPrefix(name, "agent-") || !strings.HasSuffix(name, ".meta.json") {
			continue
		}
		id := strings.TrimSuffix(strings.TrimPrefix(name, "agent-"), ".meta.json")
		if !validClaudeAgentFileID(id) {
			continue
		}
		metaPath := path.Join(subdir, name)
		meta := cache.object(env, metaPath, maxClaudeAgentMeta)
		if meta == nil {
			continue
		}
		stopped, finished := claudeAgentTrue(meta, "stoppedByUser"), claudeAgentTrue(meta, "finished")
		rec := cache.record(env, path.Join(subdir, "agent-"+id+".jsonl"), finished || stopped)
		start := rec.start
		if start.IsZero() {
			start = cache.files[metaPath].info.ModTime()
		}
		state := proto.ChatAgentRunning
		if stopped {
			state = proto.ChatAgentStopped
		} else if finished {
			state = proto.ChatAgentDone
			if rec.failed {
				state = proto.ChatAgentFailed
			}
		}
		endedAt := ""
		if finished || stopped {
			end := rec.end
			if end.IsZero() {
				end = cache.files[metaPath].info.ModTime()
			}
			endedAt = proto.ChatAgentTime(end)
		}
		subs = append(subs, orderedSub{proto.ChatSubagent{ID: id, ToolID: claudeAgentString(meta, "toolUseId"), ScriptToolID: claudeAgentString(meta, "enclosingToolUseId"), Parent: claudeAgentString(meta, "parentAgentId"), Type: claudeAgentString(meta, "agentType"), Label: claudeAgentString(meta, "description"), Model: claudeAgentString(meta, "model"), State: state, StartedAt: proto.ChatAgentTime(start), EndedAt: endedAt}, start})
	}
	sort.SliceStable(subs, func(i, j int) bool { return subs[i].start.Before(subs[j].start) })
	var out proto.ChatAgents
	for _, s := range subs {
		out.Subagents = append(out.Subagents, s.agent)
	}
	workflows := path.Join(subdir, "workflows")
	runs, _ := os.ReadDir(workflows)
	scripts, _ := os.ReadDir(path.Join(base, "workflows", "scripts"))
	type orderedWorkflow struct {
		workflow proto.ChatWorkflow
		start    time.Time
	}
	var ordered []orderedWorkflow
	for _, entry := range runs {
		run := entry.Name()
		if !entry.IsDir() || !validClaudeWorkflowRun(run) {
			continue
		}
		dir := path.Join(workflows, run)
		journalPath := path.Join(dir, "journal.jsonl")
		journal := cache.journal(env, journalPath)
		if journal == nil {
			continue
		}
		// The journal's own slices grow with it; state and summary merges belong to
		// this poll.
		w := journal.wf
		w.Run, w.State = run, proto.ChatAgentRunning
		w.Agents = slices.Clone(w.Agents)
		w.Phases = slices.Clone(w.Phases)
		start := journal.began
		first := true
		for i := range w.Agents {
			a := &w.Agents[i]
			if !validClaudeAgentFileID(a.ID) {
				continue
			}
			meta := cache.object(env, path.Join(dir, "agent-"+a.ID+".meta.json"), maxClaudeAgentMeta)
			a.Model = claudeAgentString(meta, "model")
			// Only when it began, to order the workflows by.
			rec := cache.record(env, path.Join(dir, "agent-"+a.ID+".jsonl"), false)
			if !rec.start.IsZero() && (first || rec.start.Before(start)) {
				start = rec.start
				first = false
			}
		}
		for _, script := range scripts {
			if !strings.HasSuffix(script.Name(), "-"+run+".js") {
				continue
			}
			info, err := os.Lstat(path.Join(base, "workflows", "scripts", script.Name()))
			if err == nil && info.Mode().IsRegular() && processOwnedBy(info, env) {
				w.Name = strings.TrimSuffix(script.Name(), "-"+run+".js")
				break
			}
		}
		summaryPath := path.Join(base, "workflows", run+".json")
		summary := cache.summary(env, summaryPath)
		switch claudeAgentString(summary, "status") {
		case "completed":
			w.State = proto.ChatAgentDone
		case "failed":
			w.State = proto.ChatAgentFailed
		case "killed":
			w.State = proto.ChatAgentStopped
		}
		if w.State != proto.ChatAgentRunning {
			w.EndedAt = proto.ChatAgentTime(cache.files[summaryPath].info.ModTime())
			// For the user to open from the result's card (ADR-0046): the path is
			// the one read, not anything the record says.
			w.File = summaryPath
			if name := claudeAgentString(summary, "workflowName"); name != "" {
				w.Name = name
			}
			w.Summary = claudeAgentString(summary, "summary")
			if w.State == proto.ChatAgentFailed || w.State == proto.ChatAgentStopped {
				w.Error, _, _ = strings.Cut(claudeAgentString(summary, "error"), "\n")
				w.Error = strings.TrimSuffix(w.Error, "\r")
			}
			w.Tokens = int(claudeAgentNumber(summary, "totalTokens"))
			w.ToolCalls = int(claudeAgentNumber(summary, "totalToolCalls"))
			w.DurationMs = claudeAgentNumber(summary, "durationMs")
			// The summary's table, which also has the phases no agent of which
			// started; then any the journal names that it doesn't, so that no agent
			// loses its phase to a table that came out short.
			started := w.Phases
			w.Phases = nil
			var phases []json.RawMessage
			_ = json.Unmarshal(summary["phases"], &phases)
			for _, raw := range phases {
				var phase map[string]json.RawMessage
				if json.Unmarshal(raw, &phase) == nil {
					w.Phases = append(w.Phases, claudeAgentString(phase, "title"))
				}
			}
			for _, phase := range started {
				if !slices.Contains(w.Phases, phase) {
					w.Phases = append(w.Phases, phase)
				}
			}
			for i := range w.Agents {
				if w.Agents[i].State == proto.ChatAgentRunning {
					w.Agents[i].State = proto.ChatAgentStopped
				}
			}
		}
		w.StartedAt = proto.ChatAgentTime(start)
		ordered = append(ordered, orderedWorkflow{w, start})
	}
	sort.SliceStable(ordered, func(i, j int) bool { return ordered[i].start.Before(ordered[j].start) })
	for _, w := range ordered {
		out.Workflows = append(out.Workflows, w.workflow)
	}
	needsLive := false
	for _, a := range out.Subagents {
		needsLive = needsLive || a.State == proto.ChatAgentRunning
	}
	for _, w := range out.Workflows {
		needsLive = needsLive || w.State == proto.ChatAgentRunning
		for _, a := range w.Agents {
			needsLive = needsLive || a.State == proto.ChatAgentRunning
		}
	}
	if needsLive && !cache.claudeConversationAlive(env, config, strings.TrimSuffix(path.Base(record), ".jsonl")) {
		for i := range out.Subagents {
			if out.Subagents[i].State == proto.ChatAgentRunning {
				out.Subagents[i].State = proto.ChatAgentInterrupted
			}
		}
		for i := range out.Workflows {
			w := &out.Workflows[i]
			if w.State == proto.ChatAgentRunning {
				w.State = proto.ChatAgentInterrupted
			}
			for j := range w.Agents {
				if w.Agents[j].State == proto.ChatAgentRunning {
					w.Agents[j].State = proto.ChatAgentInterrupted
				}
			}
		}
	}
	out = out.Normalized()
	if !out.Valid() {
		return proto.ChatAgents{}
	}
	return out
}

// summary reads the few fields of a workflow's summary that are shown. The rest,
// its agents' results and logs, is most of the file and is passed over as it is
// decoded, not kept.
func (c *chatAgentsCache) summary(env Env, name string) map[string]json.RawMessage {
	value := c.cached(env, name, func() any {
		data := readSelfStateFile(env, name, maxClaudeWorkflow)
		var s struct {
			Status         json.RawMessage `json:"status"`
			WorkflowName   json.RawMessage `json:"workflowName"`
			Summary        json.RawMessage `json:"summary"`
			Error          json.RawMessage `json:"error"`
			Phases         json.RawMessage `json:"phases"`
			TotalTokens    json.RawMessage `json:"totalTokens"`
			TotalToolCalls json.RawMessage `json:"totalToolCalls"`
			DurationMs     json.RawMessage `json:"durationMs"`
		}
		if !utf8.Valid(data) || json.Unmarshal(data, &s) != nil {
			return nil
		}
		return map[string]json.RawMessage{
			"status": s.Status, "workflowName": s.WorkflowName, "summary": s.Summary, "error": s.Error, "phases": s.Phases,
			"totalTokens": s.TotalTokens, "totalToolCalls": s.TotalToolCalls, "durationMs": s.DurationMs,
		}
	})
	fields, _ := value.(map[string]json.RawMessage)
	return fields
}

// claudeJournal is a workflow's journal as far as it was read. Claude only adds
// to it: a line as an agent starts, and one as it ends.
type claudeJournal struct {
	info os.FileInfo
	// offset is where the first line not taken yet begins, and size how long the
	// file was when all of it was read, -1 while more of it is left for the next
	// poll. skipping says that offset lies in a line too long to hold, which is
	// passed over to its end.
	offset, size int64
	skipping     bool
	// began is when the file was last written as it was first read, to order its
	// workflow by where no agent's record says when it began.
	began time.Time
	// usable says that a line told that the workflow was launched or an agent
	// started: a file of something else is no journal.
	usable  bool
	indices map[string]int
	wf      proto.ChatWorkflow
}

// journal reads what was added to the journal at name since the last poll, and
// gives it as far as it is read, nil for none that can be. The same owned,
// no-follow, regular-file policy as every other file here.
func (c *chatAgentsCache) journal(env Env, name string) *claudeJournal {
	c.seen[name] = true
	info, err := os.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || !processOwnedBy(info, env) {
		delete(c.journals, name)
		return nil
	}
	j := c.journals[name]
	if j != nil && (!os.SameFile(j.info, info) || info.Size() < j.offset) {
		j = nil
	}
	if j == nil || info.Size() != j.size || !info.ModTime().Equal(j.info.ModTime()) {
		f, opened, _, err := openChatFile(name, env)
		if err != nil {
			delete(c.journals, name)
			return nil
		}
		defer f.Close()
		if j == nil || !os.SameFile(j.info, opened) || opened.Size() < j.offset {
			j = &claudeJournal{began: opened.ModTime(), indices: map[string]int{}}
		}
		j.info = opened
		j.read(f, opened.Size())
		c.journals[name] = j
	}
	if !j.usable {
		return nil
	}
	return j
}

// read takes the lines from offset to size, as far as one poll reads.
func (j *claudeJournal) read(f *os.File, size int64) {
	n := min(size-j.offset, maxClaudeJournalRead)
	j.size = -1
	data, err := io.ReadAll(io.NewSectionReader(f, j.offset, n))
	if err != nil {
		return
	}
	if j.offset+n == size {
		j.size = size
	}
	for len(data) > 0 {
		i := bytes.IndexByte(data, '\n')
		if i < 0 {
			// An unfinished last line is not a record yet, and is read again; one
			// too long to hold never will be one.
			if len(data) > maxClaudeJournalLine {
				j.skipping = true
				j.offset += int64(len(data))
			}
			return
		}
		line := data[:i]
		data = data[i+1:]
		j.offset += int64(i + 1)
		if j.skipping || len(line) > maxClaudeJournalLine {
			j.skipping = false
			continue
		}
		j.line(line)
	}
}

// line takes one line of the journal; one that can't be read is passed over.
func (j *claudeJournal) line(line []byte) {
	var row map[string]json.RawMessage
	if !utf8.Valid(line) || json.Unmarshal(line, &row) != nil || row == nil {
		return
	}
	kind, id := claudeAgentString(row, "type"), claudeAgentString(row, "agentId")
	if kind == "launched" {
		j.usable = true
		return
	}
	if !proto.ValidChatAgentID(id) {
		return
	}
	switch kind {
	case "started":
		j.usable = true
		if _, exists := j.indices[id]; exists {
			return
		}
		phase := claudeAgentString(row, "phase")
		if phase != "" && !slices.Contains(j.wf.Phases, phase) {
			j.wf.Phases = append(j.wf.Phases, phase)
		}
		j.indices[id] = len(j.wf.Agents)
		j.wf.Agents = append(j.wf.Agents, proto.ChatWorkflowAgent{ID: id, Label: claudeAgentString(row, "label"), Phase: phase, State: proto.ChatAgentRunning})
	case "result", "failed":
		if i, exists := j.indices[id]; exists {
			j.wf.Agents[i].State = proto.ChatAgentDone
			if kind == "failed" {
				j.wf.Agents[i].State = proto.ChatAgentFailed
			}
		}
	}
}

func (c *chatAgentsCache) claudeConversationAlive(env Env, config, id string) bool {
	entries, _ := os.ReadDir(path.Join(config, "sessions"))
	for _, entry := range entries {
		name := entry.Name()
		pid, err := strconv.Atoi(strings.TrimSuffix(name, ".json"))
		if err != nil || pid <= 0 || name != strconv.Itoa(pid)+".json" || env.ProcRoot == "" {
			continue
		}
		statePath := path.Join(config, "sessions", name)
		value := c.cached(env, statePath, func() any { return readSelfStateFile(env, statePath, maxClaudeSelfStateBytes) })
		data, _ := value.([]byte)
		// Ignore unrelated conversations before touching /proc.
		var header struct {
			SessionID string `json:"sessionId"`
		}
		if json.Unmarshal(data, &header) != nil || header.SessionID != id {
			continue
		}
		statPath := path.Join(env.ProcRoot, strconv.Itoa(pid), "stat")
		value = c.cached(env, statPath, func() any { return parseProcessStartTicks(readSelfStateFile(env, statPath, maxStatSize), pid) })
		start, _ := value.(string)
		row, state := parseClaudeSelfState(data, pid, start)
		if state != "" && proto.ValidAgentSessionID(*row.SessionID) {
			return true
		}
	}
	return false
}
