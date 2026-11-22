package helper

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"phroura/internal/proto"
)

const (
	claudeQueueEnqueue = "enqueue"
	claudeQueueRemove  = "remove"
	claudeQueueDequeue = "dequeue"
	claudeQueuePopAll  = "popAll"
	// maxClaudeQueueEntries bounds what a record can make serve hold; the
	// oldest go first, as the TUI delivers them first.
	maxClaudeQueueEntries = 256
	// claudeQueueTail is how far back a subscription or an action rebuilds.
	claudeQueueTail = 1 << 20
)

type claudeQueueEntry struct {
	text string
	// harness entries are Claude Code's own (task notifications, Code Mode
	// events): kept for dequeue's order, never shown or withdrawn.
	harness bool
}

type claudeQueue struct{ entries []claudeQueueEntry }

// claudeQueueRecord decodes one queue-operation line. ok is false for any other
// line, a sidechain one, or an operation it does not know.
func claudeQueueRecord(line []byte) (op, content string, ok bool) {
	if !bytes.Contains(line, []byte(`"queue-operation"`)) {
		return "", "", false
	}
	var record struct {
		Type        string `json:"type"`
		Operation   string `json:"operation"`
		Content     string `json:"content"`
		IsSidechain bool   `json:"isSidechain"`
	}
	if json.Unmarshal(line, &record) != nil || record.Type != "queue-operation" || record.IsSidechain {
		return "", "", false
	}
	switch record.Operation {
	case claudeQueueEnqueue, claudeQueueRemove, claudeQueueDequeue, claudeQueuePopAll:
		return record.Operation, record.Content, true
	}
	return "", "", false
}

// apply follows one operation: enqueue appends; remove (taken into the turn)
// and popAll (pulled back into the input box) drop the first entry with the
// same content; dequeue (sent as a turn's first message) drops the oldest.
// Operations that match nothing are skipped.
func (q *claudeQueue) apply(op, content string) {
	switch op {
	case claudeQueueEnqueue:
		q.entries = append(q.entries, claudeQueueEntry{text: content, harness: claudeQueueHarness(content)})
		if extra := len(q.entries) - maxClaudeQueueEntries; extra > 0 {
			q.entries = append([]claudeQueueEntry(nil), q.entries[extra:]...)
		}
	case claudeQueueRemove, claudeQueuePopAll:
		for i, entry := range q.entries {
			if entry.text == content {
				q.entries = append(q.entries[:i:i], q.entries[i+1:]...)
				return
			}
		}
	case claudeQueueDequeue:
		if len(q.entries) > 0 {
			q.entries = q.entries[1:]
		}
	}
}

// line applies a record line, reporting whether it was a queue operation.
func (q *claudeQueue) line(line []byte) bool {
	op, content, ok := claudeQueueRecord(line)
	if ok {
		q.apply(op, content)
	}
	return ok
}

func (q *claudeQueue) clear() { q.entries = nil }

// user is the user's entries, oldest first.
func (q claudeQueue) user() []string {
	var texts []string
	for _, entry := range q.entries {
		if !entry.harness {
			texts = append(texts, entry.text)
		}
	}
	return texts
}

// chatQueue is the queue as chat.rows sends it: Claude's entries all go in at
// the next step and the user's can be withdrawn.
func (q claudeQueue) chatQueue(sendNow bool) proto.ChatQueue {
	texts := q.user()
	items := make([]proto.ChatQueueItem, 0, min(len(texts), proto.MaxChatQueueItems))
	for _, text := range texts[:min(len(texts), proto.MaxChatQueueItems)] {
		items = append(items, chatQueueItem(text, proto.ChatRunningStep, true, false))
	}
	return proto.ChatQueue{Items: items, SendNow: sendNow && len(items) > 0}
}

// claudeQueueFromTail rebuilds the queue from the end of a record. data starts
// at offset; unless that is the file's start, its first, partial line is skipped.
// Only complete lines count.
func claudeQueueFromTail(data []byte, offset int64) claudeQueue {
	var q claudeQueue
	if offset > 0 {
		i := bytes.IndexByte(data, '\n')
		if i < 0 {
			return q
		}
		data = data[i+1:]
	}
	for len(data) > 0 {
		i := bytes.IndexByte(data, '\n')
		if i < 0 {
			break
		}
		q.line(data[:i])
		data = data[i+1:]
	}
	return q
}

// claudeQueueHarness recognizes what Claude Code queues itself: task
// notifications, Code Mode's events for the model (`<event kind="repl-eval" …>`)
// and the other harness texts its records carry.
func claudeQueueHarness(content string) bool {
	text := strings.TrimLeftFunc(content, unicode.IsSpace)
	if claudeChatTaskPrefix(text) || knownClaudeHarness(text) {
		return true
	}
	rest, ok := strings.CutPrefix(text, "<event")
	if !ok {
		return false
	}
	r, _ := utf8.DecodeRuneInString(rest)
	return r == '>' || unicode.IsSpace(r)
}

// claudeComposerContent is the text of the input box around the cursor
// (§6.15): each row past its two-cell prefix, dim text left out.
func claudeComposerContent(rows []string, cols, cursorY int) (string, bool) {
	first, last, ok := claudeComposerBox(rows, cols, cursorY)
	if !ok {
		return "", false
	}
	lines := make([]string, 0, last-first+1)
	for i := first; i <= last; i++ {
		var line strings.Builder
		for j, cell := range styledCells(rows[i]) {
			if j >= 2 && !cell.style.dim {
				line.WriteRune(cell.r)
			}
		}
		lines = append(lines, strings.TrimRightFunc(line.String(), unicode.IsSpace))
	}
	return strings.TrimRight(strings.Join(lines, "\n"), "\n"), true
}

func (a claudeAgent) ChatSteerScreen(p chatReadyPane, state string) chatSteerScreen {
	screen := p.plainScreen()
	out := chatSteerScreen{prompt: state == proto.StateWaiting}
	if screen == nil {
		return out
	}
	out.text, out.composer = claudeComposerContent(p.rows, p.cols, p.cursorY)
	out.empty = out.composer && withoutSpace(out.text) == ""
	if !out.composer && !out.prompt {
		// The hook can lag the screen. Check the visible dialog markers before
		// treating an unrecognized Claude composer as an ordinary redraw.
		_, out.prompt = a.LocatePrompt(screen.rows, p.cols)
	}
	return out
}

var claudePastePlaceholder = regexp.MustCompile(`\[Pasted text #[0-9]+[^\]
]*\]$`)

func (claudeAgent) ChatPastePlaceholder(text string) bool {
	return claudePastePlaceholder.MatchString(text)
}

func (claudeAgent) ChatPromptCleanupKey(pane chatReadyPane, text string) string {
	if !strings.Contains(text, "\n") && claudePromptAnswerIs(pane, text) {
		return "C-u"
	}
	return ""
}

func (claudeAgent) ChatPromptPasteRemains(pane chatReadyPane) bool {
	return !claudePromptAnswerIs(pane, "")
}

func (claudeAgent) ChatSubmitKeys(_ string) []string {
	return []string{"C-x", "C-y"}
}

func (claudeAgent) ChatChordStarted(_ chatSteerScreen, state string) bool {
	return state != proto.StateIdle
}

func (claudeAgent) ChatQueueConfirmation(env Env, target chatQueueTarget, _, text string) (func(chatSteerScreen) bool, func()) {
	file, info, _, _ := openChatFile(target.agent.TranscriptPath, env)
	if file == nil {
		return nil, nil
	}
	appended := newChatQueueAppend(file, info.Size())
	return func(chatSteerScreen) bool {
		queued := false
		appended.read(func(op, content string) {
			queued = queued || op == claudeQueueEnqueue && content == text
		})
		return queued
	}, func() { file.Close() }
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

func openClaudeChatQueue(env Env, agent proto.PaneAgent) (*os.File, int64, claudeQueue) {
	file, info, _, _ := openChatFile(agent.TranscriptPath, env)
	if file == nil {
		return nil, 0, claudeQueue{}
	}
	size := info.Size()
	start := max(0, size-claudeQueueTail)
	return file, size, claudeQueueFromTail(readChatQueueRange(file, start, size), start)
}

func (claudeAgent) ChatSendNowKeys(env Env, target chatQueueTarget, steer func() agentSteerState) ([]string, string) {
	record, _, queue := openClaudeChatQueue(env, target.agent)
	if record != nil {
		record.Close()
	}
	if len(queue.user()) == 0 {
		return nil, proto.ChatReasonEmpty
	}
	if !steer().SendNow {
		return nil, proto.ChatReasonKeys
	}
	return []string{"C-x", "C-s"}, ""
}

func (claudeAgent) ChatWithdraw(ctx context.Context, s *serveState, p proto.ChatWithdrawParams, target chatQueueTarget, result *proto.ChatWithdrawResult) error {
	record, size, queue := openClaudeChatQueue(s.cli.env, target.agent)
	if record == nil {
		return nil
	}
	defer record.Close()
	user := queue.user()
	if len(user) == 0 {
		return nil
	}
	if !chatWithdrawFits(user) {
		return chatWithdrawTooLarge()
	}
	appended := newChatQueueAppend(record, size)
	pops, wantPops := 0, 0
	readPops := func(add func(string)) (complete, partial bool) {
		appended.read(func(op, content string) {
			if op != claudeQueuePopAll {
				if pops == 0 {
					queue.apply(op, content)
				}
				return
			}
			if pops == 0 {
				wantPops = len(queue.entries)
			}
			pops++
			if !claudeQueueHarness(content) {
				add(content)
			}
		})
		return pops > 0 && pops >= wantPops, pops > 0 && pops < wantPops
	}
	return s.withdrawChatAll(ctx, p, target, result, "Up", readPops)
}

func readChatQueueRange(file *os.File, start, end int64) []byte {
	if start >= end {
		return nil
	}
	data := make([]byte, end-start)
	n, _ := file.ReadAt(data, start)
	return data[:n]
}
