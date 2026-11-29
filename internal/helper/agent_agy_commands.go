package helper

import (
	"bytes"
	"context"
	"encoding/json"
	"os/exec"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"phroura/internal/proto"
)

// agy lists its skills with -p /skills from 1.5.20 (S44), kept ten
// minutes by (HOME, cwd) as ADR-0131 has it.
var agySkills = chatSkillSource{ttl: 10 * time.Minute, fetch: fetchAgySkills}

func (agyAgent) chatCommands(ctx context.Context, s *serveState, spec *proto.ChatCommandSpec, agentPID int, first bool) (proto.ChatCommandsResult, bool) {
	return s.chatSkillCommands(ctx, proto.AgentAgy, agySkills, spec, agentPID, first)
}

func fetchAgySkills(ctx context.Context, executable, cwd, home string, environ []string) ([]proto.ChatCommand, string) {
	const failed = proto.ChatCommandsMissingFailed
	output, ok := runAgySkillCommand(ctx, 5*time.Second, maxAgyUsageOutput, executable, cwd, environ, "--version")
	if !ok {
		return nil, failed
	}
	if !agySkillsVersionSupported(output) {
		return nil, proto.ChatCommandsMissingUnsupported
	}
	output, ok = runAgySkillCommand(ctx, 15*time.Second, 1<<20, executable, cwd, environ, "-p", "/skills", "--output-format", "json")
	if !ok {
		return nil, failed
	}
	skills, ok := decodeAgySkills(output, home)
	if !ok {
		return nil, failed
	}
	return skills, ""
}

func runAgySkillCommand(ctx context.Context, timeout time.Duration, limit int, executable, cwd string, environ []string, args ...string) ([]byte, bool) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, executable, args...)
	cmd.Dir, cmd.Env = cwd, environ
	cmd.WaitDelay = 150 * time.Millisecond
	output := commandOutput{limit: limit}
	cmd.Stdout = &output
	err := runCatalogCommand(cmd)
	return output.buffer.Bytes(), err == nil && ctx.Err() == nil && !output.overflow
}

func agySkillsVersionSupported(out []byte) bool {
	line, _, _ := bytes.Cut(out, []byte("\n"))
	match := agyUsageVersion.FindSubmatch(bytes.TrimSpace(line))
	if match == nil {
		return false
	}
	var v [3]uint64
	for i := range v {
		value, err := strconv.ParseUint(string(match[i+1]), 10, 64)
		if err != nil {
			return false
		}
		v[i] = value
	}
	return slices.Compare(v[:], []uint64{1, 5, 20}) >= 0
}

func decodeAgySkills(data []byte, home string) ([]proto.ChatCommand, bool) {
	var entries []json.RawMessage
	if !utf8.Valid(data) || json.Unmarshal(agyUsageData(data, "skills")["skills"], &entries) != nil || entries == nil {
		return nil, false
	}
	homePrefix := strings.TrimSuffix(path.Clean(home), "/") + "/"
	commands := make([]proto.ChatCommand, 0, len(entries))
	for _, entry := range entries {
		var skill struct {
			Name        string `json:"name"`
			Description string `json:"description"`
			Path        string `json:"path"`
			Builtin     bool   `json:"builtin"`
		}
		if json.Unmarshal(entry, &skill) != nil {
			continue
		}
		switch skill.Name {
		case "automation", "migrate-agent-settings", "migrate-workflows":
			continue
		}
		source := proto.ChatSourceProject
		if skill.Builtin {
			source = proto.ChatSourceBuiltin
		} else if strings.HasPrefix(path.Clean(skill.Path), homePrefix) {
			source = proto.ChatSourceUser
		}
		command := proto.ChatCommand{
			Name: skill.Name, Kind: proto.ChatCommandPrompt, Running: proto.ChatCommandNo,
			Description: truncateChatCommandText(skill.Description, proto.MaxChatCommandDescriptionBytes), Source: source,
		}
		if command.Valid() {
			commands = append(commands, command)
		}
	}
	return commands, true
}
