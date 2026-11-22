package helper

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"phroura/internal/proto"
)

// Parsers shared by chat.send's chord sequence, chat.sendNow, chat.withdraw and
// chat.rows' queue (ADR-0098). They read and press nothing.

// ---- Claude's send queue, from its record's queue-operation lines (§6.13).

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

func chatQueueItem(text, when string, withdrawable, truncated bool) proto.ChatQueueItem {
	cut := chatCut(strings.ToValidUTF8(text, ""), proto.MaxChatQueueTextBytes)
	return proto.ChatQueueItem{Text: cut, When: when, Withdrawable: withdrawable, Truncated: truncated || len(cut) < len(text)}
}

// ---- Codex's screen (§6.15's running row, §6.13's queue, §6.20's composer).

const (
	// maxCodexComposerRows: a composer taller than this is not recognized.
	maxCodexComposerRows = 20
	// maxCodexQueueScan bounds the walk up from the composer.
	maxCodexQueueScan = 200

	codexQueueStepHeader = "• Messages to be submitted after next tool call"
	codexQueueTurnHeader = "• Queued follow-up inputs"
	codexQueueItemMarker = "  ↳ "
	codexQueueHint       = "shift+← edit last queued message"
)

// "• <title> (<elapsed> • esc to interrupt)", then the end or " · " and more.
var codexRunningRow = regexp.MustCompile(`^• \S.* \((?:[0-9]+h )?(?:[0-9]+m )?[0-9]+s • esc to interrupt\)(?: · .*)?$`)

// codexComposer finds the composer around the visible cursor in styled rows
// (§6.20's "the text is in the input box"). top is its first row: a bold › (or
// Ultra's ») and a space; the rows from there down to the cursor's are indented
// two cells. empty is Codex's dim placeholder at the cursor (§6.15); text joins
// the rows' contents with newlines otherwise.
func codexComposer(rows []string, cols, cursorX, cursorY int) (top int, text string, empty, ok bool) {
	if cursorY < 0 || cursorY >= len(rows) {
		return 0, "", false, false
	}
	if (codexAgent{}).EmptyChatComposer(rows, cols, cursorX, cursorY) {
		return cursorY, "", true, true
	}
	top = -1
	for i := cursorY; i >= 0 && cursorY-i < maxCodexComposerRows; i-- {
		cells := styledCells(rows[i])
		if len(cells) >= 2 && (cells[0].r == '›' || cells[0].r == '»') && cells[0].style.bold && cells[1].r == ' ' {
			top = i
			break
		}
		if !strings.HasPrefix(plainStyledRow(rows[i]), "  ") {
			return 0, "", false, false
		}
	}
	if top < 0 {
		return 0, "", false, false
	}
	lines := make([]string, 0, cursorY-top+1)
	for i := top; i <= cursorY; i++ {
		var line strings.Builder
		for j, cell := range styledCells(rows[i]) {
			if j < 2 {
				continue
			}
			if i == top && j == 2 && cell.style.dim {
				return 0, "", false, false // the placeholder, with the cursor elsewhere
			}
			line.WriteRune(cell.r)
		}
		lines = append(lines, strings.TrimRightFunc(line.String(), unicode.IsSpace))
	}
	return top, strings.Join(lines, "\n"), false, true
}

type styledCell struct {
	r     rune
	style screenCellStyle
}

func styledCells(row string) []styledCell {
	var cells []styledCell
	walkStyledRow(row, func(r rune, style screenCellStyle) { cells = append(cells, styledCell{r, style}) })
	return cells
}

type codexQueueItem struct {
	text, when string
	truncated  bool
}

// codexQueue reads the rows between the composer's first row top and the
// running row above it (§6.15, §6.13), in plain text. running is false when no
// running row is found; items are then nil, as Codex queues only while running.
func codexQueue(plain []string, top int) (items []codexQueueItem, running bool) {
	if top <= 0 || top > len(plain) {
		return nil, false
	}
	start := -1
	for i := top - 1; i >= 0 && top-i <= maxCodexQueueScan; i-- {
		row := strings.TrimRightFunc(plain[i], unicode.IsSpace)
		switch {
		case row == "", strings.HasPrefix(row, codexQueueStepHeader), strings.HasPrefix(row, codexQueueTurnHeader),
			strings.HasPrefix(row, codexQueueItemMarker), strings.HasPrefix(row, "    "):
			continue
		case codexRunningRow.MatchString(row):
			start = i
		}
		break
	}
	if start < 0 {
		return nil, false
	}
	when := ""
	for _, raw := range plain[start+1 : top] {
		row := strings.TrimRightFunc(raw, unicode.IsSpace)
		switch {
		case row == "":
		case strings.HasPrefix(row, codexQueueStepHeader):
			when = proto.ChatRunningStep
		case strings.HasPrefix(row, codexQueueTurnHeader):
			when = proto.ChatRunningTurn
		case strings.TrimSpace(row) == codexQueueHint:
		case strings.HasPrefix(row, codexQueueItemMarker):
			if when == "" {
				return nil, true // an item under no header: not a shape this knows
			}
			items = append(items, codexQueueItem{text: strings.TrimPrefix(row, codexQueueItemMarker), when: when})
		case strings.HasPrefix(row, "    ") && len(items) > 0:
			items[len(items)-1].text += "\n" + strings.TrimPrefix(row, "    ")
		default:
			return nil, true
		}
	}
	for i := range items {
		if text, ok := strings.CutSuffix(items[i].text, "…"); ok {
			items[i].text, items[i].truncated = text, true
		}
	}
	return items, true
}

// chatQueueFromCodex is the queue as chat.rows sends it, each item's text
// replaced with the full text serve sent when the screen shows a match
// or a truncated prefix (sent is oldest first).
func chatQueueFromCodex(items []codexQueueItem, sent []string) proto.ChatQueue {
	out := make([]proto.ChatQueueItem, 0, min(len(items), proto.MaxChatQueueItems))
	steps, turns := 0, 0
	for _, item := range items {
		if item.when == proto.ChatRunningTurn {
			turns++
		} else {
			steps++
		}
		if len(out) == proto.MaxChatQueueItems {
			continue
		}
		text, truncated := item.text, item.truncated
		if full, ok := chatFullText(item.text, item.truncated, sent); ok {
			text, truncated = full, false
		}
		out = append(out, chatQueueItem(text, item.when, item.when == proto.ChatRunningTurn, truncated))
	}
	return proto.ChatQueue{Items: out, SendNow: steps > 0 && turns == 0}
}

// chatFullText finds the most recent sent text the screen shows: the same
// without whitespace, or starting with what shows when prefixes are allowed.
func chatFullText(shown string, allowPrefix bool, sent []string) (string, bool) {
	want := withoutSpace(shown)
	if want == "" {
		return "", false
	}
	for i := len(sent) - 1; i >= 0; i-- {
		have := withoutSpace(sent[i])
		if have == want || allowPrefix && strings.HasPrefix(have, want) {
			return sent[i], true
		}
	}
	return "", false
}

func withoutSpace(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, s)
}

// ---- The text is in the input box (§6.20's chord sequence, step 5).

var (
	claudePastePlaceholder = regexp.MustCompile(`\[Pasted text #[0-9]+[^\]\n]*\]$`)
	codexPastePlaceholder  = regexp.MustCompile(`\[Pasted Content [0-9]+ chars\]$`)
)

// chatComposerHolds reports that the input box ends with text, whitespace
// aside, or with the agent's placeholder for a collapsed long paste.
func chatComposerHolds(kind, composer, text string) bool {
	want := withoutSpace(text)
	if want != "" && strings.HasSuffix(withoutSpace(composer), want) {
		return true
	}
	end := strings.TrimRightFunc(composer, unicode.IsSpace)
	switch kind {
	case proto.AgentClaude:
		return claudePastePlaceholder.MatchString(end)
	case proto.AgentCodex:
		return codexPastePlaceholder.MatchString(end)
	}
	return false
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

// ---- run/chat/<pane_pid>.sent (§6.20): what serve sent with the chord.

const (
	maxChatSentEntries = 16
	maxChatSentBytes   = 1 << 20
)

type chatSentEntry struct {
	Text string `json:"text"`
	At   int64  `json:"at"`
}

// decodeChatSent reads the file's texts, oldest first; anything unreadable is none.
func decodeChatSent(data []byte) []string {
	var entries []chatSentEntry
	if json.Unmarshal(data, &entries) != nil {
		return nil
	}
	texts := make([]string, 0, len(entries))
	for _, entry := range entries {
		if utf8.ValidString(entry.Text) && entry.Text != "" {
			texts = append(texts, entry.Text)
		}
	}
	return texts
}

// appendChatSent adds text to the file's content, keeping the newest 16 entries
// within 1 MiB.
func appendChatSent(data []byte, text string, at int64) []byte {
	var entries []chatSentEntry
	_ = json.Unmarshal(data, &entries)
	entries = append(entries, chatSentEntry{Text: text, At: at})
	for {
		if len(entries) > maxChatSentEntries {
			entries = entries[len(entries)-maxChatSentEntries:]
		}
		out, err := json.Marshal(entries)
		if err == nil && len(out) <= maxChatSentBytes {
			return out
		}
		if len(entries) <= 1 {
			return []byte("[]")
		}
		entries = entries[1:]
	}
}
