package helper

import (
	"bytes"
	"context"
	"os"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"phroura/internal/proto"
)

type chatSteerScreen struct {
	composer, empty, prompt, running bool
	text                             string
	queue                            []codexQueueItem
	turnQueueVisible                 bool
}

func (p chatReadyPane) chatSteerScreen(kind, state string) chatSteerScreen {
	screen := p.plainScreen()
	if kind == proto.AgentCodex {
		if screen == nil {
			return chatSteerScreen{prompt: true}
		}
		top, text, empty, ok := codexComposer(p.rows, p.cols, p.cursorX, p.cursorY)
		if !p.cursorVisible || !ok {
			return chatSteerScreen{prompt: true}
		}
		out := chatSteerScreen{composer: true, empty: empty, text: text, prompt: codexPromptFooter(screen.rows)}
		if !out.prompt {
			out.queue, out.running = codexQueue(screen.rows, top)
			out.turnQueueVisible = out.running && codexTurnQueueVisible(screen.rows, top)
		}
		return out
	}
	out := chatSteerScreen{prompt: state == proto.StateWaiting}
	if screen == nil {
		return out
	}
	out.text, out.composer = claudeComposerContent(p.rows, p.cols, p.cursorY)
	out.empty = out.composer && withoutSpace(out.text) == ""
	if !out.composer && !out.prompt {
		// The hook can lag the screen. Check the visible dialog markers before
		// treating an unrecognized Claude composer as an ordinary redraw.
		_, out.prompt = (claudeAgent{}).LocatePrompt(screen.rows, p.cols)
	}
	return out
}

func (p chatReadyPane) codexReadyReason(interrupt bool) string {
	screen := p.chatSteerScreen(proto.AgentCodex, "")
	switch {
	case screen.prompt || !screen.empty:
		return proto.ChatReadyComposer
	case interrupt && !screen.running:
		return proto.ChatReadyIdle
	case !interrupt && screen.running:
		return proto.ChatReadyRunning
	}
	return ""
}

func chatRunningReason(state string) string {
	switch state {
	case proto.StateRunning:
		return ""
	case proto.StateWaiting:
		return proto.ChatReadyWaiting
	case proto.StateIdle:
		return proto.ChatReadyIdle
	}
	return proto.ChatReasonUnknown
}

func (s *serveState) submitChatChord(ctx context.Context, p proto.ChatSendParams, initial chatReadyPane, running bool, text, lastInput string, images int) (proto.ChatSendResult, error) {
	result := proto.ChatSendResult{Pasted: true}
	pane, reason, err := s.captureChatAgent(ctx, p.Session, p.Agent, initial, true)
	if err != nil || reason != "" {
		result.Reason = reason
		return result, err
	}
	agent := s.chatSendAgent(ctx, pane, p.Agent, p.TranscriptPath)
	if chatConversationChanged(p.TranscriptPath, agent) {
		result.Reason = proto.ChatReasonConversation
		return result, nil
	}
	screen := pane.chatSteerScreen(p.Agent, agent.State)
	holds := chatComposerHolds(p.Agent, screen.text, lastInput)
	if text == "" && images > 0 && p.Agent == proto.AgentClaude {
		chips, ok := (claudeAgent{}).ChatImageChips(pane.rows, pane.cols, pane.cursorY)
		holds = holds || ok && chips >= images
	}
	if screen.prompt || !screen.composer || !holds {
		return s.rejectChatChord(ctx, p, initial, pane, screen.prompt, text)
	}
	if p.Agent == proto.AgentClaude && agent.State != proto.StateIdle && agent.State != proto.StateRunning {
		result.Reason = proto.ChatReasonUnknown
		return result, nil
	}
	// A turn could start while the input was being pasted.
	if (agent.State == proto.StateRunning || screen.running) && (p.Running == "" || len(p.Attachments) != 0) {
		result.Reason = proto.ChatReadyRunning
		return result, nil
	}

	var record *os.File
	var appended chatQueueAppend
	if running && p.Agent == proto.AgentClaude {
		var info os.FileInfo
		record, info, _, _ = openChatFile(agent.TranscriptPath, s.cli.env)
		if record != nil {
			defer record.Close()
			appended = newChatQueueAppend(record, info.Size())
		}
	}
	key := "C-y"
	if running && p.Running == proto.ChatRunningTurn {
		key = "C-t"
	}
	if err := s.sendChatKeyTo(ctx, pane.paneID, "C-x", key); err != nil {
		return result, err
	}
	s.recordChatInput(initial.pid)
	return s.waitChatChord(ctx, p, initial, running, text, countCodexQueuedText(screen.queue, p.Running, text), appended)
}

func (s *serveState) waitChatChord(ctx context.Context, p proto.ChatSendParams, initial chatReadyPane, running bool, text string, queuedBefore int, appended chatQueueAppend) (proto.ChatSendResult, error) {
	var accepted, queued bool
	var reason string
	err := s.pollChatSteer(ctx, chatTurnTimeout, func(poll context.Context) (bool, error) {
		pane, refused, err := s.captureChatAgent(poll, p.Session, p.Agent, initial, true)
		if err != nil || refused != "" {
			reason = refused
			return true, err
		}
		agent := s.chatSendAgent(poll, pane, p.Agent, "")
		screen := pane.chatSteerScreen(p.Agent, agent.State)
		if screen.prompt {
			reason = proto.ChatReadyWaiting
			return true, nil
		}
		if running && !queued {
			if p.Agent == proto.AgentClaude {
				appended.read(func(op, content string) {
					queued = queued || op == claudeQueueEnqueue && content == text
				})
			} else {
				queued = countCodexQueuedText(screen.queue, p.Running, text) > queuedBefore
			}
		}
		accepted = accepted || screen.empty
		return accepted && (running || p.Agent == proto.AgentCodex && screen.running ||
			p.Agent == proto.AgentClaude && agent.State != proto.StateIdle), nil
	})
	if reason != "" || err != nil {
		return proto.ChatSendResult{Reason: reason, Pasted: true}, err
	}
	if !accepted {
		return proto.ChatSendResult{Reason: proto.ChatReasonKeys, Pasted: true}, nil
	}
	if p.Agent == proto.AgentCodex && text != "" {
		s.recordChatSent(initial.pid, text)
	}
	return proto.ChatSendResult{Sent: true, Queued: queued}, nil
}

// Compare with the pre-key screen so an older copy does not confirm this send.
func countCodexQueuedText(items []codexQueueItem, when, text string) int {
	count := 0
	for _, item := range items {
		if _, matches := chatFullText(item.text, item.truncated, []string{text}); item.when == when && matches {
			count++
		}
	}
	return count
}

func (s *serveState) pollChatSteer(ctx context.Context, timeout time.Duration, check func(context.Context) (bool, error)) error {
	deadline := s.chatTime().Add(timeout)
	poll, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	for remaining := deadline.Sub(s.chatTime()); remaining > 0; remaining = deadline.Sub(s.chatTime()) {
		if err := s.waitChat(poll, min(chatTurnPoll, remaining)); err != nil {
			if ctx.Err() == nil && poll.Err() != nil {
				return nil
			}
			return chatActionError(err)
		}
		done, err := check(poll)
		if ctx.Err() != nil {
			return chatActionError(ctx.Err())
		}
		if poll.Err() != nil {
			return nil
		}
		if done || err != nil {
			return err
		}
	}
	return nil
}

// Read only the complete records appended beyond the pre-key offset, up to
// 1 MiB total. Holding the descriptor keeps a replacement file out of the scan.
type chatQueueAppend struct {
	file          *os.File
	offset, limit int64
	skipPartial   bool
	pending       []byte
}

func newChatQueueAppend(file *os.File, size int64) chatQueueAppend {
	boundary, _ := chatBoundary(file, size, size)
	return chatQueueAppend{file: file, offset: size, limit: size + claudeQueueTail, skipPartial: !boundary}
}

func (r *chatQueueAppend) read(visit func(op, content string)) {
	if r.file == nil || r.offset >= r.limit {
		return
	}
	info, err := r.file.Stat()
	if err != nil {
		return
	}
	data := readChatQueueRange(r.file, r.offset, min(r.limit, info.Size()))
	r.offset += int64(len(data))
	data = append(r.pending, data...)
	for {
		line, rest, ok := bytes.Cut(data, []byte{'\n'})
		if !ok {
			break
		}
		data = rest
		if r.skipPartial {
			r.skipPartial = false
		} else if op, content, ok := claudeQueueRecord(line); ok {
			visit(op, content)
		}
	}
	r.pending = data
}

func readChatQueueRange(file *os.File, start, end int64) []byte {
	if start >= end {
		return nil
	}
	data := make([]byte, end-start)
	n, _ := file.ReadAt(data, start)
	return data[:n]
}

// rejectChatChord only clears an identified prompt's own field, never the
// main composer. The safe cleanup keys here are specific to those fields.
func (s *serveState) rejectChatChord(ctx context.Context, p proto.ChatSendParams, initial, pane chatReadyPane, prompt bool, text string) (proto.ChatSendResult, error) {
	result := proto.ChatSendResult{Reason: proto.ChatReadyComposer, Pasted: true}
	if !prompt {
		return result, nil
	}
	result.Reason = proto.ChatReadyWaiting
	if pane.rows == nil || text == "" {
		return result, nil
	}
	var key string
	if p.Agent == proto.AgentCodex {
		if notes, ok := codexPromptNotes(pane.plainScreen().rows, pane.cursorY); ok && withoutSpace(notes) == withoutSpace(text) {
			key = "Tab"
		}
	} else if !strings.Contains(text, "\n") && claudePromptAnswerIs(pane, text) {
		key = "C-u"
	}
	if key == "" {
		return result, nil
	}
	if err := s.sendChatKeyTo(ctx, pane.paneID, key); err != nil {
		return result, err
	}
	if err := s.waitChat(ctx, chatPasteWait); err != nil {
		return result, chatActionError(err)
	}
	after, reason, err := s.captureChatAgent(ctx, p.Session, p.Agent, initial, true)
	if err != nil || reason != "" || after.rows == nil {
		return result, err
	}
	if p.Agent == proto.AgentCodex {
		rows := after.plainScreen().rows
		if notes, ok := codexPromptNotes(rows, after.cursorY); ok {
			result.Pasted = withoutSpace(notes) != ""
		} else if slices.ContainsFunc(rows, func(row string) bool { return strings.Contains(row, "tab to add notes") }) {
			result.Pasted = false
		}
	} else {
		result.Pasted = !claudePromptAnswerIs(after, "")
	}
	return result, nil
}

// Match only a focused, single-row Type something field, using the same
// structure and cursor styling as chat.fill. For confirmation, require the
// dim placeholder to be visible again.
func claudePromptAnswerIs(pane chatReadyPane, text string) bool {
	reverse := make([]chatScreenReverse, len(pane.rows))
	spans, lines := parseChatScreenRecordingReverse(pane.rows, reverse)
	first := claudePromptFirst(lines, pane.cols, true)
	form := parseClaudeForm(lines[first:], pane.cols)
	if form == nil || form.editing() {
		return false
	}
	index, kind := form.input(lines[first:], pane.cols)
	if index < 0 || kind != proto.ChatFormInputAnswer || index != form.current {
		return false
	}
	option := form.options[index]
	shown, end := option.inputContents(lines[first:], kind)
	row := option.row + first
	if end != option.row+1 || pane.cursorY != row {
		return false
	}
	cursor := reverse[row]
	placeholder := claudeInputPlaceholder(kind, form.multi)
	if text == "" {
		tail := claudeFormSpanAt(spans[row], utf8.RuneCountInString(lines[row])-1)
		return cursor.present && !cursor.trailing && shown == placeholder && tail != nil && tail.Dim
	}
	return shown != placeholder && withoutSpace(shown) == withoutSpace(text) &&
		(!form.multi || option.checked != nil && *option.checked) &&
		(cursor.trailing || cursor.clipped && pane.cursorX == tmuxSearchWidth(lines[row]))
}
