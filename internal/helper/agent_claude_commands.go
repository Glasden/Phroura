package helper

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"strings"
	"sync"
	"unicode/utf8"

	"phroura/internal/proto"
)

type chatClaudeCommandCache struct {
	mu      sync.Mutex
	entries map[int]chatClaudeCommandEntry
}

type chatClaudeCommandEntry struct {
	sessionID string
	start     string
	info      os.FileInfo
	result    proto.ChatCommandsResult
}

// Claude's list is what the plugin reported for this process (§6.39); there
// is nothing to fetch, so first does not matter.
func (claudeAgent) chatCommands(_ context.Context, s *serveState, spec *proto.ChatCommandSpec, agentPID int, _ bool) (proto.ChatCommandsResult, bool) {
	return s.chatClaudeCommandList(spec, agentPID)
}

func (s *serveState) chatClaudeCommandList(spec *proto.ChatCommandSpec, pid int) (proto.ChatCommandsResult, bool) {
	missing := proto.ChatCommandsResult{Commands: []proto.ChatCommand{}, Missing: proto.ChatCommandsMissingPlugin}
	row, state, _, start := readClaudeProcessState(s.cli.env, pid)
	if state == "" || !proto.ValidAgentSessionID(*row.SessionID) {
		return missing, false
	}
	sessionID := *row.SessionID

	cache := &s.chatClaudeCommands
	cache.mu.Lock()
	defer cache.mu.Unlock()
	file, info := s.cli.openClaudeCommandsFile(sessionID)
	if file == nil {
		delete(cache.entries, pid)
		return missing, false
	}
	defer file.Close()
	last, ok := cache.entries[pid]
	if ok && last.sessionID == sessionID && last.start == start && os.SameFile(last.info, info) &&
		last.info.ModTime().Equal(info.ModTime()) && last.info.Size() == info.Size() {
		return last.result, last.result.Missing != proto.ChatCommandsMissingPlugin
	}

	result := missing
	record, err := readCommandsRecord(file)
	if err == nil && record.PID == pid && record.ProcStart == start {
		commands := make([]proto.ChatCommand, 0, len(record.Commands))
		for _, item := range record.Commands {
			if item.validSource() {
				commands = append(commands, item.chatCommand(spec))
			}
		}
		result = chatCommandsResult(nil, commands, "", record.At)
	}
	if cache.entries == nil {
		cache.entries = make(map[int]chatClaudeCommandEntry)
	}
	cache.entries[pid] = chatClaudeCommandEntry{sessionID, start, info, result}
	return result, result.Missing != proto.ChatCommandsMissingPlugin
}

// claudeMCPCommandName is the name Claude runs an MCP prompt by. list() and
// the record show "<server>:<prompt> (MCP)"; Claude takes that or
// "mcp__<server>__<prompt>", the server's name with each UTF-16 unit outside
// [A-Za-z0-9_-] made "_" and, for a "claude.ai " server, runs of "_" joined
// and the ends trimmed (2.1.332, S44 level 3). The server's name may hold ":"
// (a plugin's server), so the prompt follows the last one. A claude.ai
// connector's prompt shows under its own name, which is what Claude runs.
func claudeMCPCommandName(name string) string {
	shown, ok := strings.CutSuffix(name, " (MCP)")
	if !ok {
		return name
	}
	i := strings.LastIndexByte(shown, ':')
	if i <= 0 || i == len(shown)-1 {
		return ""
	}
	server, prompt := shown[:i], shown[i+1:]
	var b strings.Builder
	for _, r := range server {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '-':
			b.WriteRune(r)
		case r > 0xFFFF:
			b.WriteString("__") // a surrogate pair to the JavaScript regexp
		default:
			b.WriteByte('_')
		}
	}
	normalized := b.String()
	if strings.HasPrefix(server, "claude.ai ") {
		for strings.Contains(normalized, "__") {
			normalized = strings.ReplaceAll(normalized, "__", "_")
		}
		normalized = strings.Trim(normalized, "_")
	}
	return "mcp__" + normalized + "__" + prompt
}

func readCommandsRecord(f *os.File) (commandsRecord, error) {
	var record commandsRecord
	b, err := io.ReadAll(io.LimitReader(f, maxClaudeCommandsFile+1))
	if err != nil {
		return commandsRecord{}, err
	}
	if len(b) > maxClaudeCommandsFile || !utf8.Valid(b) || json.Unmarshal(b, &record) != nil ||
		record.PID <= 0 || record.ProcStart == "" || !proto.ValidUsageTime(record.At) ||
		record.Commands == nil || len(record.Commands) > proto.MaxChatCommands {
		return commandsRecord{}, os.ErrInvalid
	}
	return record, nil
}
