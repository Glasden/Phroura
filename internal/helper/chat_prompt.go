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
	_, ok := lookupAdapter(p.Agent).(promptLocator)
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
	captured, err := s.captureChatPrompt(ctx, p.Session, p.Agent, p.Content)
	if err != nil {
		return zero, err
	}
	return captured.result, nil
}

type chatPromptCapture struct {
	result proto.ChatPromptResult
	pane   chatReadyPane
	fill   chatFillScreen
}

// One tmux command supplies both metadata and the exact screen used by the token.
func (s *serveState) captureChatPrompt(ctx context.Context, session, kind string, content bool) (chatPromptCapture, error) {
	return s.captureChatPromptWithCursor(ctx, session, kind, content, false)
}

func (s *serveState) captureChatPromptWithCursor(ctx context.Context, session, kind string, content, cursor bool) (chatPromptCapture, error) {
	var zero chatPromptCapture
	locator := lookupAdapter(kind).(promptLocator)
	target := tmuxArg("=" + session + ":")
	format := "#{pane_width} #{pane_height} #{pane_in_mode} #{pane_pid}"
	captureArgs := []string{"capture-pane", "-p", "-t", target}
	if content {
		format += " #{pane_id} #{pane_dead}"
		captureArgs = []string{"capture-pane", "-e", "-p", "-t", target}
	}
	if cursor {
		format += " #{cursor_x} #{cursor_y} #{bracket_paste_flag}"
	}
	args := append([]string{"display-message", "-p", "-t", target, format, ";"}, captureArgs...)
	out, err := s.tmux.runEscapedInLimit(ctx, "", maxChatPromptBytes, args...)
	if err != nil {
		return zero, chatPromptError(err)
	}
	header, screen, ok := strings.Cut(string(out), "\n")
	if !ok || !utf8.ValidString(screen) {
		return zero, chatPromptError(nil)
	}
	fields := strings.Split(header, " ")
	wantFields := 4
	if content {
		wantFields = 6
	}
	if cursor {
		wantFields += 3
	}
	if len(fields) != wantFields {
		return zero, chatPromptError(nil)
	}
	var numbers [4]int
	for i, field := range fields[:4] {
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
	var styled [][]proto.ChatSpan
	var reverse []chatScreenReverse
	fill := chatFillScreen{}
	bracket := ""
	if cursor {
		reverse = make([]chatScreenReverse, len(lines))
		x, validX := chatReadyDecimal(fields[6])
		y, validY := chatReadyDecimal(fields[7])
		bracket = fields[8]
		// tmux may report the column just past the rightmost cell after a wrap.
		if !validX || !validY || x > numbers[0] || y >= numbers[1] || bracket != "" && bracket != "0" && bracket != "1" {
			return zero, chatPromptError(nil)
		}
		fill.cursorColumn, fill.cursorRow = x, y
	}
	if content {
		styled, lines = parseChatScreenRecordingReverse(lines, reverse)
	}
	result := proto.ChatPromptResult{Last: -1, Cols: numbers[0], Rows: numbers[1], InMode: numbers[2] == 1}
	if root := s.cli.env.ProcRoot; root != "" {
		if tree, _, err := chatReadyProcesses(root, numbers[3]); err == nil {
			if agent, err := chatReadyAgent(tree, numbers[3]); err == nil && agent != nil && agent.Kind == kind {
				readAgentSelfState(s.cli.env, &s.selfStates, agent, nil)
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
	paneID := ""
	dead := false
	if content {
		paneID = fields[4]
		if !strings.HasPrefix(paneID, "%") {
			return zero, chatPromptError(nil)
		}
		if _, ok := chatReadyDecimal(strings.TrimPrefix(paneID, "%")); !ok {
			return zero, chatPromptError(nil)
		}
		if fields[5] != "0" && fields[5] != "1" {
			return zero, chatPromptError(nil)
		}
		dead = fields[5] == "1"
		if result.Open {
			result.Screen = makeChatScreen(paneID, numbers[3], result, styled, lines, lookupAdapter(kind))
			if cursor {
				first, end := *result.First, result.Last+1
				fill.lines = lines[first:end]
				fill.styled = styled[first:end]
				fill.reverse = reverse[first:end]
				fill.cursorRow -= first
				fill.cols = result.Cols
			}
		}
	}
	pane := chatReadyPane{pid: numbers[3], paneID: paneID, inMode: result.InMode, dead: dead, bracket: bracket}
	return chatPromptCapture{result: result, pane: pane, fill: fill}, nil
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
