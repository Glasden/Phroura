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
	result      proto.ChatPromptResult
	pane        chatReadyPane
	fill        chatFillScreen
	promptLines []string
}

// One tmux command supplies both metadata and the exact screen used by the token.
func (s *serveState) captureChatPrompt(ctx context.Context, session, kind string, content bool) (chatPromptCapture, error) {
	return s.captureChatPromptWithCursor(ctx, session, kind, content, false)
}

func (s *serveState) captureChatPromptWithCursor(ctx context.Context, session, kind string, content, cursor bool) (chatPromptCapture, error) {
	var zero chatPromptCapture
	adapter := lookupAdapter(kind)
	locator := adapter.(promptLocator)
	_, screenState := adapter.(screenStateReader)
	wantCursor := cursor || screenState
	target := tmuxArg("=" + session + ":")
	format := "#{pane_width} #{pane_height} #{pane_in_mode} #{pane_pid}"
	wantFields := 4
	captureArgs := []string{"capture-pane", "-p", "-t", target}
	if content {
		format += " #{pane_id} #{pane_dead}"
		wantFields += 2
		captureArgs = []string{"capture-pane", "-e", "-p", "-t", target}
	}
	if wantCursor {
		format += " #{cursor_x} #{cursor_y}"
		wantFields += 2
	}
	if cursor {
		format += " #{bracket_paste_flag}"
		wantFields++
	}
	if screenState {
		format += " #{cursor_flag}"
		wantFields++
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
	idx := 4
	paneID := ""
	dead := false
	if content {
		paneID = fields[idx]
		deadField := fields[idx+1]
		idx += 2
		if !strings.HasPrefix(paneID, "%") {
			return zero, chatPromptError(nil)
		}
		if _, ok := chatReadyDecimal(strings.TrimPrefix(paneID, "%")); !ok {
			return zero, chatPromptError(nil)
		}
		if deadField != "0" && deadField != "1" {
			return zero, chatPromptError(nil)
		}
		dead = deadField == "1"
	}
	var cursorX, cursorY int
	if wantCursor {
		var validX, validY bool
		cursorX, validX = chatReadyDecimal(fields[idx])
		cursorY, validY = chatReadyDecimal(fields[idx+1])
		idx += 2
		// tmux may report the column just past the rightmost cell after a wrap.
		if !validX || !validY || cursorX > numbers[0] || cursorY >= numbers[1] {
			return zero, chatPromptError(nil)
		}
	}
	bracket := ""
	if cursor {
		bracket = fields[idx]
		idx++
		if bracket != "" && bracket != "0" && bracket != "1" {
			return zero, chatPromptError(nil)
		}
	}
	cursorVisible := false
	if screenState {
		flag, validFlag := chatReadyDecimal(fields[idx])
		if !validFlag || flag > 1 {
			return zero, chatPromptError(nil)
		}
		cursorVisible = flag == 1
	}
	lines := strings.Split(strings.TrimSuffix(screen, "\n"), "\n")
	if len(lines) > numbers[1] {
		return zero, chatPromptError(nil)
	}
	var styled [][]proto.ChatSpan
	var reverse []chatScreenReverse
	fill := chatFillScreen{}
	if cursor {
		reverse = make([]chatScreenReverse, len(lines))
		fill.cursorColumn, fill.cursorRow, fill.cursorVisible = cursorX, cursorY, cursorVisible
	}
	if content {
		styled, lines = parseChatScreenRecordingReverse(lines, reverse)
	}
	result := proto.ChatPromptResult{Last: -1, Cols: numbers[0], Rows: numbers[1], InMode: numbers[2] == 1}
	if root := s.cli.env.ProcRoot; root != "" {
		if tree, _, err := chatReadyProcesses(root, numbers[3]); err == nil {
			if agent, err := chatReadyAgent(tree, numbers[3]); err == nil && agent != nil && agent.Kind == kind {
				var agentScr *agentScreen
				if screenState && !result.InMode && !dead && len(lines) == numbers[1] {
					agentScr = &agentScreen{rows: lines, cols: numbers[0], cursorY: -1}
					if cursorX < numbers[0] && cursorY < numbers[1] {
						agentScr.cursorX, agentScr.cursorY, agentScr.cursorVisible = cursorX, cursorY, cursorVisible
					}
				}
				readAgentSelfState(s.cli.env, &s.selfStates, agent, agentScr)
				result.Agent = agent
			}
		}
	}
	for i, line := range lines {
		if strings.TrimSpace(line) != "" {
			result.Last = i
		}
	}
	if !result.InMode && result.Last >= 0 && (result.Agent == nil || result.Agent.Waiting != proto.AgentWaitingSubagent) {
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
			if endLocator, ok := locator.(promptEndLocator); ok {
				if end := endLocator.LocatePromptEnd(lines[:result.Last+1], result.Cols, first); end >= first && end <= result.Last {
					result.Last = end
				}
			}
			result.ID = chatPromptID(numbers[3], result.Agent, lines, result.Cols, first, result.Last, adapter)
		}
	}
	if content && result.Open {
		first, end := *result.First, result.Last+1
		result.Screen = makeChatScreen(paneID, numbers[3], result, styled, lines, adapter)
		if cursor {
			fill.lines = lines[first:end]
			fill.styled = styled[first:end]
			fill.reverse = reverse[first:end]
			fill.cursorRow -= first
			fill.cols = result.Cols
		}
		return chatPromptCapture{result: result, pane: chatReadyPane{pid: numbers[3], paneID: paneID, inMode: result.InMode, dead: dead, bracket: bracket}, fill: fill, promptLines: lines[first:end]}, nil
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
