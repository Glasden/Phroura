package helper

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"phroura/internal/proto"
)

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
const codexStatusDetail = "  └ "

var codexRunningRow = regexp.MustCompile(`^• \S.* \((?:[0-9]+h [0-9]{1,2}m [0-9]{1,2}s|[0-9]+m [0-9]{1,2}s|[0-9]+s) • esc to interrupt\)(?: · .*)?$`)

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

// codexQueue reads the rows between the composer's first row top and the
// running row above it (§6.15, §6.13), in plain text. A running row with
// unrecognized content above the composer is unsafe to act on.
func codexQueue(plain []string, top int) (items []chatScreenQueueItem, running, recognized bool) {
	if top <= 0 || top > len(plain) {
		return nil, false, true
	}
	start := -1
	for i := top - 1; i >= 0 && top-i <= maxCodexQueueScan; i-- {
		row := strings.TrimRightFunc(plain[i], unicode.IsSpace)
		if codexRunningRow.MatchString(row) {
			start = i
			break
		}
	}
	if start < 0 {
		return nil, false, true
	}
	when := ""
	var continuation, detail bool
	for i, raw := range plain[start+1 : top] {
		row := strings.TrimRightFunc(raw, unicode.IsSpace)
		// What the status row is doing, right under it: "  └ Making room to
		// continue." while compacting (0.172.0); a long one wraps indented.
		if i == 0 && strings.HasPrefix(row, codexStatusDetail) || detail && strings.HasPrefix(row, "    ") {
			detail = true
			continue
		}
		detail = false
		switch {
		case row == "":
		case strings.HasPrefix(row, codexQueueStepHeader):
			when = proto.ChatRunningStep
			continuation = false
		case strings.HasPrefix(row, codexQueueTurnHeader):
			when = proto.ChatRunningTurn
			continuation = false
		case strings.TrimSpace(row) == codexQueueHint:
			continuation = false
		case strings.HasPrefix(row, codexQueueItemMarker):
			if when == "" {
				return nil, true, false
			}
			items = append(items, chatScreenQueueItem{text: strings.TrimPrefix(row, codexQueueItemMarker), when: when})
			continuation = true
		case strings.HasPrefix(row, "    ") && continuation:
			items[len(items)-1].text += "\n" + strings.TrimPrefix(row, "    ")
		default:
			return nil, true, false
		}
	}
	for i := range items {
		if text, ok := strings.CutSuffix(items[i].text, "…"); ok {
			items[i].text, items[i].truncated = text, true
		}
	}
	return items, true, true
}

// chatQueueFromCodex is the queue as chat.rows sends it, each item's text
// replaced with the full text serve sent when the screen shows a match
// or a truncated prefix (sent is oldest first).
func chatQueueFromCodex(items []chatScreenQueueItem, sent []string, turnQueueVisible bool) proto.ChatQueue {
	out := make([]proto.ChatQueueItem, 0, min(len(items), proto.MaxChatQueueItems))
	for _, item := range items {
		if len(out) == proto.MaxChatQueueItems {
			break
		}
		text, truncated := item.text, item.truncated
		if full, ok := chatFullText(item.text, item.truncated, sent); ok {
			text, truncated = full, false
		}
		out = append(out, chatQueueItem(text, item.when, item.when == proto.ChatRunningTurn, truncated))
	}
	return proto.ChatQueue{Items: out, SendNow: codexCanSendNow(items, turnQueueVisible)}
}

func (codexAgent) ChatSteerScreen(p chatReadyPane, _ string) chatSteerScreen {
	screen := p.plainScreen()
	if screen == nil {
		return chatSteerScreen{prompt: true}
	}
	top, text, empty, ok := codexComposer(p.rows, p.cols, p.cursorX, p.cursorY)
	if !p.cursorVisible || !ok {
		return chatSteerScreen{prompt: true}
	}
	out := chatSteerScreen{composer: true, empty: empty, text: text, prompt: codexPromptFooter(screen.rows)}
	if !out.prompt {
		var recognized bool
		out.queue, out.running, recognized = codexQueue(screen.rows, top)
		out.prompt = !recognized
		out.turnQueueVisible = out.running && codexTurnQueueVisible(screen.rows, top)
	}
	return out
}

func (codexAgent) ChatScreenReady(screen chatSteerScreen, interrupt bool) string {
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

var (
	codexPastePlaceholder = regexp.MustCompile(`\[Pasted Content [0-9]+ chars\]$`)
	// Whitespace is removed first because a narrow pane can wrap the chip.
	codexFoldedPaste = regexp.MustCompile(`\[PastedContent[0-9]+chars\]`)
)

func (codexAgent) ChatPastePlaceholder(text string) bool {
	return codexPastePlaceholder.MatchString(text)
}

func (codexAgent) ChatPromptCleanupKey(pane chatReadyPane, text string) string {
	if notes, ok := codexPromptNotes(pane.plainScreen().rows, pane.cursorY); ok && withoutSpace(notes) == withoutSpace(text) {
		return "Tab"
	}
	return ""
}

func (codexAgent) ChatPromptPasteRemains(pane chatReadyPane) bool {
	rows := pane.plainScreen().rows
	if notes, ok := codexPromptNotes(rows, pane.cursorY); ok {
		return withoutSpace(notes) != ""
	}
	return !slices.ContainsFunc(rows, func(row string) bool { return strings.Contains(row, "tab to add notes") })
}

func (codexAgent) ChatSubmitKeys(when string) []string {
	if when == proto.ChatRunningTurn {
		return []string{"C-x", "C-t"}
	}
	return []string{"C-x", "C-y"}
}

func (codexAgent) ChatChordStarted(screen chatSteerScreen, _ string) bool {
	return screen.running
}

func (codexAgent) ChatQueueConfirmation(_ Env, target chatQueueTarget, when, text string) (func(chatSteerScreen) bool, func()) {
	// An older copy on the screen cannot confirm this send.
	before := countCodexQueuedText(target.screen.queue, when, text)
	return func(screen chatSteerScreen) bool {
		return countCodexQueuedText(screen.queue, when, text) > before
	}, nil
}

func countCodexQueuedText(items []chatScreenQueueItem, when, text string) int {
	count := 0
	for _, item := range items {
		if _, matches := chatFullText(item.text, item.truncated, []string{text}); item.when == when && matches {
			count++
		}
	}
	return count
}

func codexQueued(items []chatScreenQueueItem, when string) bool {
	return slices.ContainsFunc(items, func(item chatScreenQueueItem) bool { return item.when == when })
}

func codexCanSendNow(items []chatScreenQueueItem, turnQueueVisible bool) bool {
	return !turnQueueVisible && codexQueued(items, proto.ChatRunningStep)
}

func (codexAgent) ChatSendNowKeys(_ Env, target chatQueueTarget) ([]string, string) {
	if !codexCanSendNow(target.screen.queue, target.screen.turnQueueVisible) {
		return nil, proto.ChatReasonEmpty
	}
	return []string{"Escape"}, ""
}

func (codexAgent) ChatInterruptKeyAllowed(steer agentSteerState) bool { return steer.SendNow }

func (codexAgent) ChatWithdraw(ctx context.Context, s *serveState, p proto.ChatWithdrawParams, target chatQueueTarget, result *chatWithdrawal) error {
	sent := s.chatSentTexts(target.pane.pid)
	var visible []string
	for _, item := range target.screen.queue {
		if item.when != proto.ChatRunningTurn {
			continue
		}
		text := item.text
		if full, ok := chatFullText(text, item.truncated, sent); ok {
			text = full
		}
		visible = append(visible, text)
	}
	pull := chatWithdrawPull{
		key: "S-Left", timeout: time.Second, limit: 32,
		hasQueued: func(screen chatSteerScreen) bool { return codexQueued(screen.queue, proto.ChatRunningTurn) },
		composerText: func(screen chatSteerScreen) (string, bool) {
			// A queue preview can be truncated, but a composer prefix
			// cannot identify a sent text.
			if full, ok := chatFullText(screen.text, false, sent); ok {
				return full, true
			}
			return screen.text, !codexFoldedPaste.MatchString(withoutSpace(screen.text))
		},
	}
	return s.withdrawChatEach(ctx, p, target, result, pull, visible)
}
func (a codexAgent) ReadChatScreenQueue(pane chatReadyPane, sent func() []string) (proto.ChatQueue, bool) {
	empty := proto.ChatQueue{Items: []proto.ChatQueueItem{}}
	screen := a.ChatSteerScreen(pane, "")
	if screen.prompt {
		return empty, false
	}
	if len(screen.queue) == 0 {
		return empty, screen.running
	}
	return chatQueueFromCodex(screen.queue, sent(), screen.turnQueueVisible), screen.running
}
