package helper

import (
	"context"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"phroura/internal/proto"
)

const maxChatPromptBytes = 1 << 20

func (s *serveState) chatPrompt(ctx context.Context, p proto.ChatPromptParams) (proto.ChatPromptResult, error) {
	var zero proto.ChatPromptResult
	locator, ok := lookupAdapter(p.Agent).(promptLocator)
	if !ok {
		return zero, proto.Errorf(proto.CodeUnsupported, "agent prompt detection is unavailable")
	}
	// Existence is checked separately so a missing session is never inferred from
	// screen content that happens to look like tmux's diagnostics.
	exists, err := s.tmux.exists(ctx, p.Session)
	if err != nil {
		return zero, chatPromptError(err)
	}
	if !exists {
		return zero, proto.Errorf(proto.CodeNotFound, "session does not exist")
	}
	target := tmuxArg("=" + p.Session + ":")
	out, err := s.tmux.runEscapedInLimit(ctx, "", maxChatPromptBytes,
		"display-message", "-p", "-t", target, "#{pane_width} #{pane_height} #{pane_in_mode} #{pane_pid}",
		";", "capture-pane", "-p", "-t", target)
	if err != nil {
		return zero, chatPromptError(err)
	}
	header, screen, ok := strings.Cut(string(out), "\n")
	if !ok || !utf8.ValidString(screen) {
		return zero, chatPromptError(nil)
	}
	fields := strings.Split(header, " ")
	if len(fields) != 4 {
		return zero, chatPromptError(nil)
	}
	var numbers [4]int
	for i, field := range fields {
		// Atoi alone accepts signs; tmux emits decimal digits only.
		if field == "" || strings.Trim(field, "0123456789") != "" {
			return zero, chatPromptError(nil)
		}
		numbers[i], err = strconv.Atoi(field)
		if err != nil {
			return zero, chatPromptError(nil)
		}
	}
	if numbers[0] <= 0 || numbers[1] <= 0 || numbers[2] > 1 || numbers[3] <= 0 {
		return zero, chatPromptError(nil)
	}
	lines := strings.Split(strings.TrimSuffix(screen, "\n"), "\n")
	if len(lines) > numbers[1] {
		return zero, chatPromptError(nil)
	}
	result := proto.ChatPromptResult{Last: -1, Cols: numbers[0], Rows: numbers[1], InMode: numbers[2] == 1}
	if root := s.cli.env.ProcRoot; root != "" {
		if tree, _, err := chatReadyProcesses(root, numbers[3]); err == nil {
			if agent, err := chatReadyAgent(tree, numbers[3]); err == nil && agent != nil && agent.Kind == p.Agent {
				readAgentSelfState(s.cli.env, &s.selfStates, agent)
				result.Agent = agent
			}
		}
	}
	for i, line := range lines {
		if strings.TrimSpace(line) != "" {
			result.Last = i
		}
	}
	if !result.InMode && result.Last >= 0 {
		var first int
		var open bool
		if result.Agent != nil && result.Agent.State != "" {
			if stateLocator, ok := locator.(statePromptLocator); ok {
				first, open = stateLocator.LocateStatePrompt(lines[:result.Last+1], result.Cols, result.Agent.State)
			}
		} else {
			first, open = locator.LocatePrompt(lines[:result.Last+1], result.Cols)
		}
		result.Open = open
		if open {
			result.First = &first
		}
	}
	return result, nil
}

func chatPromptError(err error) error {
	if e, ok := proto.AsError(err); ok && e.Code == proto.CodeUnsupported {
		return e
	}
	return proto.Errorf(proto.CodeInternalError, "tmux prompt capture failed")
}

func (claudeAgent) LocatePrompt(lines []string, cols int) (int, bool) {
	first := claudePromptFirst(lines, cols, false)
	for _, line := range lines[first:] {
		for _, marker := range []string{"Do you want", "Would you like", "Enter to select", "Esc to cancel", "Exit plan mode?", "Switch model?", "Change effort level?", "Ready to submit your answers?"} {
			if strings.Contains(line, marker) {
				return first, true
			}
		}
	}
	return first, false
}

func claudePromptFirst(lines []string, cols int, waiting bool) int {
	first := 0
	for i, line := range lines {
		line = strings.TrimRightFunc(line, unicode.IsSpace)
		if claudeComposerLine(line, cols) ||
			strings.HasPrefix(line, strings.Repeat("▔", 8)) && strings.HasSuffix(line, "▔") ||
			waiting && strings.HasSuffix(line, "▔") && utf8.RuneCountInString(line) >= cols-1 {
			first = i
			break
		}
	}
	return first
}

func claudeComposerLine(line string, cols int) bool {
	line = strings.TrimRightFunc(line, unicode.IsSpace)
	return line != "" && utf8.RuneCountInString(line) >= cols-1 && strings.Trim(line, "─") == ""
}

func (claudeAgent) LocateStatePrompt(lines []string, cols int, state string) (int, bool) {
	if state != proto.StateWaiting {
		return 0, false
	}
	// Only the last full rule and the rule nearest above it may frame the
	// composer; earlier rules can divide answers within an AskUserQuestion
	// dialog. The upper one may carry a label (claudeComposerTopRow).
	lower := -1
	for i, line := range lines {
		if claudeComposerLine(line, cols) {
			lower = i
		}
	}
	upper := -1
	for i := lower - 1; i >= 0; i-- {
		line := strings.TrimRightFunc(lines[i], unicode.IsSpace)
		if claudeComposerLine(line, cols) || claudeComposerTopRow(line, cols) {
			upper = i
			break
		}
	}
	if upper >= 0 && upper+1 < lower && (strings.HasPrefix(lines[upper+1], "❯") || strings.HasPrefix(lines[upper+1], "!")) {
		return 0, false
	}
	return claudePromptFirst(lines, cols, true), true
}
