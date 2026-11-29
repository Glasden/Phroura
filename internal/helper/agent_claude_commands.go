package helper

import (
	"context"
	"encoding/json"
	"io"
	"os"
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
