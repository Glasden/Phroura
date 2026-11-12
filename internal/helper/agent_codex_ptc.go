package helper

import (
	"encoding/json"
	"path"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"phroura/internal/proto"
)

const codexPTCQuoted = `"(?:\\.|[^"\\\r\n])*"|'(?:\\.|[^'\\\r\n])*'|` + "`" + `(?:\\.|[^` + "`" + `\\])*` + "`"

var (
	// Look for literal member calls outside comments, strings and regex literals.
	// Template contents are opaque, and ambiguous or unsupported scripts can
	// keep the original exec label.
	codexPTCParts = regexp.MustCompile(`(?s)//[^\r\n]*|/\*.*?(?:\*/|$)|` + codexPTCQuoted +
		`|/(?:\\.|\[(?:\\.|[^\]\\\r\n])*\]|[^/\[\\\r\n])+/[a-zA-Z]*` +
		`|["'` + "`" + `]|\btools\s*\.\s*([A-Za-z_][A-Za-z0-9_]*)\s*\(|\btools\b`)
	codexPTCCmd       = regexp.MustCompile(`(?s)^\s*\{\s*(?:cmd|"cmd"|'cmd')\s*:\s*(` + codexPTCQuoted + `)\s*[,}]`)
	codexPTCCellID    = regexp.MustCompile(`^g[0-9]+:[0-9]+$`)
	codexPTCCommandID = regexp.MustCompile(`^exec-[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	codexBareArgument = regexp.MustCompile(`^[a-zA-Z0-9_@%+=:,./-]+$`)
)

// A cell may call several tools, yield, or print arbitrary text. Its script is
// a label hint. The original call ID, input and output still describe the cell.
func codexPTCLabel(row *proto.ChatRow) (shellOnly bool) {
	script := row.Text
	if len(script) > proto.MaxChatTextBytes || !strings.Contains(script, "tools") {
		return false
	}
	var names []string
	seen := make(map[string]bool)
	shellOnly = true
	calls, argsStart := 0, 0
	for _, part := range codexPTCParts.FindAllStringSubmatchIndex(script, -1) {
		token := script[part[0]:part[1]]
		if part[2] < 0 && token != "tools" {
			if len(token) == 1 || token[0] == '`' && strings.Contains(token, "${") {
				return false
			}
			continue
		}
		before := strings.TrimRightFunc(script[:part[0]], unicode.IsSpace)
		if last, _ := utf8.DecodeLastRuneInString(before); last == '.' || last == '$' ||
			len(before) == part[0] && (unicode.IsLetter(last) || unicode.IsDigit(last)) {
			continue
		}
		if part[2] < 0 {
			// Computed names and aliases can invoke tools outside the shell.
			shellOnly = false
			continue
		}
		name := script[part[2]:part[3]]
		if len(name) > proto.MaxChatToolBytes {
			return false
		}
		calls++
		argsStart = part[1]
		if !seen[name] {
			seen[name] = true
			names = append(names, name)
			shellOnly = shellOnly && (name == "exec_command" || name == "write_stdin" || name == "apply_patch" || name == "view_image")
		}
	}
	switch len(names) {
	case 0:
		return false
	case 1:
		row.Tool = names[0]
		if calls == 1 && row.Tool == "exec_command" {
			row.Summary = codexPTCCommand(script[argsStart:])
		}
	default:
		row.Summary = chatSummary(strings.Join(names, ", "))
	}
	return shellOnly
}

func codexPTCCommand(args string) string {
	match := codexPTCCmd.FindStringSubmatch(args)
	if match == nil {
		return ""
	}
	literal := match[1]
	var command string
	if literal[0] == '"' {
		if json.Unmarshal([]byte(literal), &command) != nil {
			return ""
		}
	} else if !strings.Contains(literal, `\`) {
		command = literal[1 : len(literal)-1]
	}
	return chatSummary(command)
}

func codexPTCWait(arguments string) bool {
	var args struct {
		CellID string `json:"cell_id"`
	}
	return json.Unmarshal([]byte(arguments), &args) == nil && codexPTCCellID.MatchString(args.CellID)
}

// Code Mode gives nested calls exec-UUID IDs. Direct calls use the model's
// call_id and are already represented by response_items.
func codexChatCommandRows(payload json.RawMessage) []proto.ChatRow {
	var command struct {
		ID       string          `json:"id"`
		Args     json.RawMessage `json:"command"`
		Status   string          `json:"status"`
		Output   string          `json:"aggregated_output"`
		ExitCode *int            `json:"exit_code"`
	}
	if json.Unmarshal(payload, &command) != nil || !codexPTCCommandID.MatchString(command.ID) {
		return nil
	}
	switch command.Status {
	case "completed", "failed", "declined":
	default:
		return nil
	}
	var args []string
	valid := true
	budget := proto.MaxChatLineBlocks
	cut := codexChatArray(command.Args, &budget, func(part json.RawMessage) {
		var arg *string
		if json.Unmarshal(part, &arg) != nil || arg == nil {
			valid = false
			return
		}
		args = append(args, *arg)
	})
	if cut || !valid || len(args) == 0 || args[0] == "" {
		return nil
	}
	text := codexChatShellCommand(args)
	return []proto.ChatRow{
		{Kind: proto.ChatKindToolUse, ToolID: command.ID, Tool: "exec_command", Command: true, Text: text, Summary: chatSummary(text)},
		{Kind: proto.ChatKindToolResult, ToolID: command.ID, Text: command.Output,
			Error:     command.Status != "completed" || command.ExitCode != nil && *command.ExitCode != 0,
			Truncated: strings.Contains(command.Output, "\n... command output truncated for persistence ...\n")},
	}
}

// Match Codex's shell argv shapes, preserving the script verbatim. Quote the
// arguments of other executables individually so their boundaries stay clear.
func codexChatShellCommand(args []string) string {
	shell := strings.ToLower(path.Base(strings.ReplaceAll(args[0], `\`, `/`)))
	switch strings.TrimSuffix(shell, ".exe") {
	case "bash", "zsh", "sh":
		if len(args) == 3 && (args[1] == "-lc" || args[1] == "-c") {
			return args[2]
		}
	case "powershell", "pwsh":
		if len(args) == 4 && strings.EqualFold(args[1], "-NoProfile") && strings.EqualFold(args[2], "-Command") {
			return args[3]
		}
		if len(args) == 3 && strings.EqualFold(args[1], "-Command") {
			return args[2]
		}
	case "cmd":
		if len(args) == 3 && strings.EqualFold(args[1], "/c") {
			return args[2]
		}
	}
	for i, arg := range args {
		if !codexBareArgument.MatchString(arg) {
			args[i] = shellQuote(arg)
		}
	}
	return strings.Join(args, " ")
}
