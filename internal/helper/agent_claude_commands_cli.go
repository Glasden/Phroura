package helper

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"strings"
	"time"
	"unicode/utf8"

	"phroura/internal/proto"
)

const maxClaudeCommandsFile = 2 << 20

type reportedCommand struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Source      string `json:"source"`
	Hint        string `json:"hint,omitempty"`
	Plugin      string `json:"plugin,omitempty"`
	Immediate   bool   `json:"immediate,omitempty"`
}

type commandsRecord struct {
	PID       int               `json:"pid"`
	ProcStart string            `json:"procStart"`
	At        string            `json:"at"`
	Commands  []reportedCommand `json:"commands"`
}

// commands, like context, is silent even on malformed input or timeout.
func (c *cli) commandsReport(args []string) int {
	if len(args) != 0 || c.env.Stdin == nil {
		return proto.ExitOK
	}
	timer := time.NewTimer(hookInputTimeout)
	defer timer.Stop()
	input := make(chan []byte, 1)
	go func() {
		defer close(input)
		defer func() { _ = recover() }()
		data, err := io.ReadAll(io.LimitReader(c.env.Stdin, maxClaudeCommandsFile+1))
		if err == nil && len(data) <= maxClaudeCommandsFile {
			input <- data
		}
	}()
	select {
	case data := <-input:
		if len(data) != 0 {
			c.runCommandsReport(data)
		}
	case <-timer.C:
	}
	return proto.ExitOK
}

func (c *cli) runCommandsReport(data []byte) {
	ctx, cancel := context.WithTimeout(context.Background(), contextBudget)
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer func() { _ = recover() }()
		defer func() {
			if recover() != nil {
				c.writeHookLog(proto.AgentClaude, "commands failed", "panic")
			}
		}()
		var report struct {
			SessionID string          `json:"sessionId"`
			Commands  json.RawMessage `json:"commands"`
		}
		if !utf8.Valid(data) || json.Unmarshal(data, &report) != nil || !proto.ValidAgentSessionID(report.SessionID) {
			return
		}
		if commands, ok := decodeReportedCommands(report.Commands); ok && ctx.Err() == nil {
			c.keepCommandsReport(ctx, report.SessionID, commands)
		}
	}()
	select {
	case <-done:
	case <-ctx.Done():
	}
}

func decodeReportedCommands(data json.RawMessage) ([]reportedCommand, bool) {
	var entries []json.RawMessage
	if json.Unmarshal(data, &entries) != nil || entries == nil || len(entries) > proto.MaxChatCommands {
		return nil, false
	}
	items := make([]reportedCommand, 0, len(entries))
	seen := make(map[string]bool)
	for _, entry := range entries {
		var item reportedCommand
		if json.Unmarshal(entry, &item) != nil {
			continue
		}
		if !item.validSource() {
			continue
		}
		if item.Source == proto.ChatSourceMCP {
			item.Name = strings.TrimSuffix(item.Name, " (MCP)")
		}
		item.Description = truncateChatCommandText(item.Description, proto.MaxChatCommandDescriptionBytes)
		item.Hint = truncateChatCommandText(item.Hint, proto.MaxChatCommandHintBytes)
		if !proto.ValidChatCommandName(item.Name) || len(item.Plugin) > proto.MaxChatCommandPluginBytes || seen[item.Name] {
			continue
		}
		// Null isn't a string or a boolean, even though json.Unmarshal into a
		// scalar accepts it as an omitted value.
		fields := usageObject(entry)
		valid := true
		for _, name := range []string{"description", "hint", "plugin", "immediate"} {
			if bytes.Equal(fields[name], []byte("null")) {
				valid = false
				break
			}
		}
		if valid {
			items = append(items, item)
			seen[item.Name] = true
		}
	}
	return items, true
}

func (item reportedCommand) validSource() bool {
	switch item.Source {
	case proto.ChatSourceBuiltin, proto.ChatSourcePlugin, proto.ChatSourceUser, proto.ChatSourceMCP:
		return true
	}
	return false
}

func (item reportedCommand) chatCommand(spec *proto.ChatCommandSpec) proto.ChatCommand {
	command := proto.ChatCommand{
		Name: item.Name, Description: item.Description, Hint: item.Hint, Source: item.Source,
		Kind: proto.ChatCommandPrompt, Running: proto.ChatCommandQueued,
	}
	if builtin, ok := spec.Lookup(item.Name); ok {
		row := builtin.Command()
		command.Kind, command.ArgKind, command.Picker = row.Kind, row.ArgKind, row.Picker
		for _, alias := range row.Aliases {
			if alias != item.Name {
				command.Aliases = append(command.Aliases, alias)
			}
		}
	} else if item.Source == proto.ChatSourceBuiltin {
		command.Kind = proto.ChatCommandRun
	}
	if item.Source == proto.ChatSourcePlugin {
		command.Plugin = item.Plugin
	}
	if item.Immediate {
		command.Running = proto.ChatCommandNow
	}
	return command
}
