package helper

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"phroura/internal/proto"
)

const (
	maxClaudeSelfStateBytes = 64 << 10
	maxAgentStatePaths      = 64
)

type agentStateKey struct {
	pid       int
	sessionID string
}

type agentStatePath struct {
	config, start, cwd, transcript string
	// existed: the record was there when last looked at. One that went after
	// that has moved, as Claude Code moves a conversation's record into a
	// worktree it enters, and is looked for again; one not there yet (a new
	// conversation's, before its first message) keeps its place.
	existed bool
}

// One cache belongs to a serve connection, shared by snapshots and Chat calls.
// The mutex also ensures concurrent requests do not repeat a directory search.
type agentStateCache struct {
	mu    sync.Mutex
	paths map[agentStateKey]agentStatePath
	// panes holds what a pane's agent last told of itself (paneStateReader).
	panes map[agentPaneKey]agentPaneState
	steer steerConfigCache
}

type agentPaneKey struct {
	pid  int
	pane string
}

type agentPaneState struct {
	state, sessionID string
	at               time.Time
}

// rememberPane keeps what was read of the agent in a pane. Entries of panes not
// read for a minute go, so agents that left take no room.
func (c *agentStateCache) rememberPane(key agentPaneKey, state, sessionID string, now time.Time) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for k, v := range c.panes {
		if now.Sub(v.at) > time.Minute {
			delete(c.panes, k)
		}
	}
	if c.panes == nil {
		c.panes = map[agentPaneKey]agentPaneState{}
	}
	c.panes[key] = agentPaneState{state: state, sessionID: sessionID, at: now}
}

// recentPane is what was last read of the agent in a pane, if within grace.
func (c *agentStateCache) recentPane(key agentPaneKey, now time.Time, grace time.Duration) (agentPaneState, bool) {
	if c == nil {
		return agentPaneState{}, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	last, ok := c.panes[key]
	if !ok || now.Sub(last.at) > grace || now.Before(last.at) {
		return agentPaneState{}, false
	}
	return last, true
}

func readAgentSelfState(env Env, cache *agentStateCache, agent *proto.PaneAgent, screen *agentScreen) {
	if agent == nil {
		return
	}
	agent.State, agent.Waiting = "", ""
	if reader, ok := lookupAdapter(agent.Kind).(selfStateReader); ok {
		agent.State, agent.SessionID, agent.TranscriptPath, agent.Waiting = reader.ReadSelfState(env, agent.PID, cache)
	}
	if reader, ok := lookupAdapter(agent.Kind).(screenStateReader); ok && screen != nil {
		agent.State, agent.Waiting = reader.ReadScreenState(screen.rows, screen.cols, screen.cursorX, screen.cursorY, screen.cursorVisible)
	}
}

// Identity and status fields are required and must have the expected JSON type.
// Pointers distinguish missing/null values from valid strings. waitingFor is
// optional: unknown types or values omit waiting without losing the live state.
type claudeSelfState struct {
	PID        *int            `json:"pid"`
	SessionID  *string         `json:"sessionId"`
	CWD        *string         `json:"cwd"`
	ProcStart  *string         `json:"procStart"`
	Kind       *string         `json:"kind"`
	Status     *string         `json:"status"`
	WaitingFor json.RawMessage `json:"waitingFor"`
}

func (claudeAgent) ReadSelfState(env Env, pid int, cache *agentStateCache) (state, sessionID, transcriptPath, waiting string) {
	if env.ProcRoot == "" || pid <= 0 {
		return
	}
	proc := path.Join(env.ProcRoot, strconv.Itoa(pid))
	config := claudeProcessConfig(env, proc)
	if config == "" {
		return
	}
	data := readSelfStateFile(env, path.Join(config, "sessions", strconv.Itoa(pid)+".json"), maxClaudeSelfStateBytes)
	start := claudeProcessStart(env, proc, pid)
	row, state := parseClaudeSelfState(data, pid, start)
	if state == "" {
		return "", "", "", ""
	}
	if state == proto.StateWaiting {
		var value string
		_ = json.Unmarshal(row.WaitingFor, &value)
		switch value {
		case "permission prompt":
			waiting = proto.AgentWaitingPermission
		case "input needed":
			waiting = proto.AgentWaitingQuestion
		case "dialog open":
			waiting = proto.AgentWaitingDialog
		}
	}
	if !proto.ValidAgentSessionID(*row.SessionID) {
		return state, "", "", waiting
	}
	sessionID = *row.SessionID
	if path.IsAbs(*row.CWD) && !strings.ContainsRune(*row.CWD, 0) {
		transcriptPath = claudeStateTranscript(env, cache, config, start, pid, sessionID, *row.CWD)
	}
	return
}

// Share all self-state validation with readers of a conversation's background work.
func parseClaudeSelfState(data []byte, pid int, start string) (row claudeSelfState, state string) {
	if !utf8.Valid(data) || json.Unmarshal(data, &row) != nil ||
		row.PID == nil || row.SessionID == nil || row.CWD == nil || row.ProcStart == nil || row.Kind == nil || row.Status == nil ||
		*row.PID != pid || *row.Kind != "interactive" || start == "" || *row.ProcStart != start {
		return row, ""
	}
	switch *row.Status {
	// Claude Code 2.1.323 writes "shell" for idle while a background Bash still runs:
	// the turn is over and its input box takes the next message at once.
	case "idle", "shell":
		state = proto.StateIdle
	case "busy":
		state = proto.StateRunning
	case "waiting":
		state = proto.StateWaiting
	}
	return
}

// Use the same owned, no-follow, nonblocking regular-file policy as chat records.
// Read one byte beyond the cap so oversized or concurrently growing files fail.
func readSelfStateFile(env Env, name string, limit int64) []byte {
	f, info, _, err := openChatFile(name, env)
	if err != nil {
		return nil
	}
	defer f.Close()
	if info.Size() > limit {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(data)) > limit {
		return nil
	}
	return data
}

func claudeProcessConfig(env Env, proc string) string {
	data := readSelfStateFile(env, path.Join(proc, "environ"), maxCmdlineSize)
	// An unreadable/truncated environment cannot establish which configuration
	// this process uses. Do not accidentally read the helper's configuration.
	if len(data) == 0 || data[len(data)-1] != 0 {
		return ""
	}
	var config, home string
	for field := range strings.SplitSeq(string(data), "\x00") {
		key, value, _ := strings.Cut(field, "=")
		switch key {
		case "CLAUDE_CONFIG_DIR":
			config = value
		case "HOME":
			home = value
		}
	}
	if config == "" {
		if home == "" {
			home, _ = env.homeDir()
		}
		if !path.IsAbs(home) {
			return ""
		}
		config = path.Join(home, ".claude")
	}
	if !path.IsAbs(config) || !utf8.ValidString(config) {
		return ""
	}
	return config
}

func claudeProcessStart(env Env, proc string, pid int) string {
	data := readSelfStateFile(env, path.Join(proc, "stat"), maxStatSize)
	return parseClaudeProcessStart(data, pid)
}

func parseClaudeProcessStart(data []byte, pid int) string {
	s := string(data)
	begin, end := strings.IndexByte(s, '('), strings.LastIndexByte(s, ')')
	if begin < 0 || end <= begin || s[:begin] != strconv.Itoa(pid)+" " || end+1 >= len(s) || s[end+1] != ' ' {
		return ""
	}
	fields := strings.Fields(s[end+1:])
	// Field 3 (state) follows comm; starttime is field 22, index 19 here.
	if len(fields) < 20 || fields[19] == "" || strings.Trim(fields[19], "0123456789") != "" {
		return ""
	}
	return fields[19]
}

func claudeStateTranscript(env Env, cache *agentStateCache, config, start string, pid int, id, cwd string) string {
	if cache != nil {
		cache.mu.Lock()
		defer cache.mu.Unlock()
		key := agentStateKey{pid, id}
		if old, ok := cache.paths[key]; ok && old.config == config && old.start == start && old.cwd == cwd {
			switch {
			case selfStateTranscriptExists(env, old.transcript):
				if !old.existed {
					old.existed = true
					cache.paths[key] = old
				}
				return old.transcript
			case !old.existed:
				return old.transcript
			}
		}
	}
	project := strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
			return r
		}
		return '-'
	}, cwd)
	root := path.Join(config, "projects")
	var computed, found string
	if len(project) <= 200 {
		computed = path.Join(root, project, id+".jsonl")
	}
	existed := true
	if computed != "" && selfStateTranscriptExists(env, computed) {
		found = computed
	} else if found = claudeFindTranscript(env, root, id); found == "" {
		found, existed = computed, false
	}
	// A record not found is looked for again: it can be made after this.
	if cache != nil && found != "" {
		if len(cache.paths) >= maxAgentStatePaths {
			clear(cache.paths)
		}
		if cache.paths == nil {
			cache.paths = map[agentStateKey]agentStatePath{}
		}
		cache.paths[agentStateKey{pid, id}] = agentStatePath{config, start, cwd, found, existed}
	}
	return found
}

// claudeFindTranscript looks through the project directories under root for the
// one record of conversation id: "" when there is none, or more than one. Claude
// keeps a conversation under the directory it was recorded in, which need not be
// the one its process is in now, as after --resume from another (a worktree's
// main checkout, say).
func claudeFindTranscript(env Env, root, id string) string {
	entries, err := os.ReadDir(root)
	if err != nil {
		return ""
	}
	found := ""
	for _, entry := range entries {
		// Symlinked directories are not followed during discovery.
		if !entry.IsDir() {
			continue
		}
		name := path.Join(root, entry.Name(), id+".jsonl")
		if selfStateTranscriptExists(env, name) {
			if found != "" {
				return ""
			}
			found = name
		}
	}
	return found
}

// claudeHookTranscript is the record a hook names, or the one it means when that
// isn't there. Claude Code 2.1.325 started with --resume in a repository's main
// checkout, for a conversation recorded in one of its worktrees, left the Chat
// waiting on a record that never came: the record named was under the project
// directory of the checkout, the conversation's stayed under the worktree's. A
// new conversation's isn't there before its first message, and isn't anywhere
// else either: it stays as named.
func claudeHookTranscript(env Env, name string) string {
	if !path.IsAbs(name) || path.Clean(name) != name || path.Ext(name) != ".jsonl" {
		return name
	}
	if _, err := os.Lstat(name); !errors.Is(err, fs.ErrNotExist) {
		return name
	}
	id := strings.TrimSuffix(path.Base(name), ".jsonl")
	if !proto.ValidAgentSessionID(id) {
		return name
	}
	if found := claudeFindTranscript(env, path.Dir(path.Dir(name)), id); found != "" {
		return found
	}
	return name
}

func selfStateTranscriptExists(env Env, name string) bool {
	info, err := os.Lstat(name)
	return err == nil && info.Mode().IsRegular() && env.Getuid != nil && processOwnedBy(info, env)
}
