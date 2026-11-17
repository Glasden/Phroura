package helper

import (
	"context"
	"time"
)

// A stalled tmux must not hold up a polling snapshot for a command's full budget.
const agentScreenTimeout = 250 * time.Millisecond

func (p chatReadyPane) plainScreen() *agentScreen {
	if p.rows == nil || p.inMode || p.dead {
		return nil
	}
	rows := make([]string, len(p.rows))
	for i, row := range p.rows {
		rows[i] = plainStyledRow(row)
	}
	return &agentScreen{rows: rows, cols: p.cols, cursorX: p.cursorX, cursorY: p.cursorY, cursorVisible: p.cursorVisible}
}

// captureAgentScreen uses the pane's stable id, with plain capture and cursor
// metadata in one bounded tmux call. Missing/changed screens carry no state.
func (t tmuxRunner) captureAgentScreen(ctx context.Context, paneID string) *agentScreen {
	ctx, cancel := context.WithTimeout(ctx, agentScreenTimeout)
	defer cancel()
	out, err := t.runEscapedInLimit(ctx, "", maxChatComposerBytes,
		"display-message", "-p", "-t", paneID, chatReadyPaneFormat+chatReadyCursorFormat,
		";", "capture-pane", "-p", "-t", paneID)
	if err != nil {
		return nil
	}
	pane, err := parseChatPaneCapture(out, true, false)
	if err != nil {
		return nil
	}
	// This capture is already plain: avoid treating literal escape-looking text
	// as SGR, unlike Chat's deliberately styled capture.
	if pane.rows == nil || pane.inMode || pane.dead {
		return nil
	}
	return &agentScreen{rows: pane.rows, cols: pane.cols, cursorX: pane.cursorX, cursorY: pane.cursorY, cursorVisible: pane.cursorVisible}
}
