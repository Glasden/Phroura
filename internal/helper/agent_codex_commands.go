package helper

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os/exec"
	"strings"
	"time"
	"unicode/utf8"

	"phroura/internal/proto"
	"phroura/internal/version"
)

// Codex lists its skills over app-server's skills/list (S44).
var codexSkills = chatSkillSource{configEnv: "CODEX_HOME", ttl: time.Minute, fetch: fetchCodexSkills}

func (codexAgent) chatCommands(ctx context.Context, s *serveState, spec *proto.ChatCommandSpec, agentPID int, first bool) (proto.ChatCommandsResult, bool) {
	return s.chatSkillCommands(ctx, proto.AgentCodex, codexSkills, spec, agentPID, first)
}

const maxCodexSkillLine = 4 << 20

func fetchCodexSkills(ctx context.Context, executable, cwd, _ string, environ []string) ([]proto.ChatCommand, string) {
	const failed = proto.ChatCommandsMissingFailed
	processCtx, stopProcess := context.WithCancel(ctx)
	defer stopProcess()
	queryCtx, stopQuery := context.WithTimeout(processCtx, 5*time.Second)
	defer stopQuery()

	cmd := exec.CommandContext(processCtx, executable, "app-server")
	cmd.Dir, cmd.Env = cwd, environ
	if !gitSession(cmd) {
		return nil, failed
	}
	cmd.Cancel = func() error {
		gitSignalSession(cmd.Process.Pid, true)
		return nil
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, failed
	}
	defer stdin.Close()
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, failed
	}
	defer stdout.Close()
	if err := cmd.Start(); err != nil {
		return nil, failed
	}
	defer gitSignalSession(cmd.Process.Pid, true)
	// Closing our pipe ends also unblocks the dialogue if a child has kept
	// the other ends open after the app-server itself exited.
	stopTimeout := context.AfterFunc(queryCtx, func() {
		stopProcess()
		stdin.Close()
		stdout.Close()
	})
	raw := codexSkillDialogue(stdin, stdout, cwd)
	stopTimeout()
	stdin.Close()
	if raw == nil || queryCtx.Err() != nil {
		stopProcess()
		_ = cmd.Wait()
		return nil, failed
	}
	killer := time.AfterFunc(time.Second, stopProcess)
	_ = cmd.Wait()
	killer.Stop()
	if ctx.Err() != nil {
		return nil, failed
	}
	skills, ok := decodeCodexSkills(raw)
	if !ok {
		return nil, failed
	}
	return skills, ""
}

func codexSkillDialogue(stdin io.Writer, stdout io.Reader, cwd string) json.RawMessage {
	type request struct {
		ID     int    `json:"id,omitempty"`
		Method string `json:"method"`
		Params any    `json:"params,omitempty"`
	}
	send := json.NewEncoder(stdin)
	read := bufio.NewScanner(stdout)
	read.Buffer(make([]byte, 4096), maxCodexSkillLine+2)
	client := map[string]string{"name": "phroura", "version": version.Version}
	if send.Encode(request{1, "initialize", map[string]any{"clientInfo": client}}) != nil ||
		codexSkillRPCResult(read, 1) == nil ||
		send.Encode(request{Method: "initialized"}) != nil ||
		send.Encode(request{2, "skills/list", map[string][]string{"cwds": {cwd}}}) != nil {
		return nil
	}
	return codexSkillRPCResult(read, 2)
}

func codexSkillRPCResult(read *bufio.Scanner, id int) json.RawMessage {
	for read.Scan() {
		line := read.Bytes()
		if len(line) > maxCodexSkillLine {
			return nil
		}
		var reply struct {
			ID     int             `json:"id"`
			Result json.RawMessage `json:"result"`
		}
		if utf8.Valid(line) && json.Unmarshal(line, &reply) == nil && reply.ID == id {
			if len(reply.Result) > 0 && reply.Result[0] == '{' {
				return reply.Result
			}
			return nil
		}
	}
	return nil
}

func decodeCodexSkills(data []byte) ([]proto.ChatCommand, bool) {
	var response struct {
		Data []struct {
			Skills []json.RawMessage `json:"skills"`
		} `json:"data"`
	}
	if json.Unmarshal(data, &response) != nil || response.Data == nil {
		return nil, false
	}
	var commands []proto.ChatCommand
	type winner struct{ index, rank int }
	ranks := map[string]int{"repo": 0, "user": 1, "system": 2, "admin": 3}
	sources := [...]string{proto.ChatSourceProject, proto.ChatSourceUser, proto.ChatSourceSystem, proto.ChatSourceAdmin}
	seen := make(map[string]winner)
	for _, batch := range response.Data {
		if batch.Skills == nil {
			return nil, false
		}
		for _, raw := range batch.Skills {
			var skill struct {
				Name        string `json:"name"`
				Description string `json:"description"`
				Enabled     *bool  `json:"enabled"`
				Scope       string `json:"scope"`
			}
			if json.Unmarshal(raw, &skill) != nil || skill.Enabled != nil && !*skill.Enabled {
				continue
			}
			rank, knownScope := ranks[skill.Scope]
			command := proto.ChatCommand{
				Name: skill.Name, Prefix: proto.ChatSkillPrefix, Kind: proto.ChatCommandPrompt, Running: proto.ChatCommandQueued,
				Description: truncateChatCommandText(skill.Description, proto.MaxChatCommandDescriptionBytes),
			}
			if plugin, _, ok := strings.Cut(skill.Name, ":"); ok {
				command.Source, command.Plugin = proto.ChatSourcePlugin, plugin
				if !knownScope {
					rank = len(sources)
				}
			} else if knownScope {
				command.Source = sources[rank]
			} else {
				continue
			}
			if !command.Valid() {
				continue
			}
			if current, ok := seen[command.Name]; ok {
				if rank < current.rank {
					commands[current.index] = command
					seen[command.Name] = winner{current.index, rank}
				}
			} else {
				seen[command.Name] = winner{len(commands), rank}
				commands = append(commands, command)
			}
		}
	}
	return commands, true
}
