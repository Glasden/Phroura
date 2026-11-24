package helper

import (
	"context"
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"phroura/internal/proto"
)

const (
	agySubmitKey     = "M-m"
	agyQueuePrefix   = "▸ "
	agyQueueSendHint = " (alt+m to send immediately)"
	agyQueueSending  = "  ⎿  Sending to agent..."
)

func (agyAgent) DefaultSteerConfigFile() string { return "antigravity-cli/keybindings.json" }

func (a agyAgent) ReadSteerConfig(_ Env, cache *steerConfigCache, name string, _ int) agentSteerState {
	state := cache.read(name, a.Kind(), steerConfigSource{
		parse:           parseAgySteerConfig,
		missingDefaults: true,
	}).state
	if state.SendNow {
		state.Steer = proto.SteerReady
	}
	return state
}

func parseAgySteerConfig(data []byte) agentSteerState {
	unavailable := agentSteerState{Steer: proto.SteerSetup}
	// Null is neither a list of keys nor a key name.
	var bindings map[string][]*string
	if !utf8.Valid(data) || json.Unmarshal(data, &bindings) != nil || bindings == nil {
		return unavailable
	}
	const submitAction, upAction = "prompt.submit_alternate", "navigation.up"
	sendNow, withdraw, clearRebound := true, true, false
	for action, keys := range bindings {
		if keys == nil {
			return unavailable
		}
		var hasSubmit, hasUp, hasClear, hasCtrlU bool
		for _, key := range keys {
			if key == nil {
				return unavailable
			}
			switch strings.ToLower(withoutSpace(*key)) {
			case "alt+m":
				hasSubmit = true
			case "up":
				hasUp = true
			case "ctrl+u":
				hasClear, hasCtrlU = true, true
			case "backspace":
				hasClear = true
			}
		}
		if hasSubmit != (action == submitAction) {
			sendNow = false
		}
		// The clearing presses Ctrl+U and Backspace: bound to anything, even to
		// navigation.up, they may not clear (§6.34).
		if hasUp != (action == upAction) || hasClear {
			withdraw = false
		}
		// Ctrl+U clears a prompt's own field only while nothing else has it (§6.20 step 8).
		clearRebound = clearRebound || hasCtrlU
	}
	return agentSteerState{Steer: proto.SteerSetup, SendNow: sendNow, Withdraw: withdraw, PromptClearRebound: clearRebound}
}

func (a agyAgent) ChatSteerScreen(pane chatReadyPane, _ string) chatSteerScreen {
	plain := pane.plainScreen()
	if plain == nil {
		return chatSteerScreen{}
	}
	if !plain.cursorVisible {
		state, _ := a.ReadScreenState(plain.rows, plain.cols, plain.cursorX, plain.cursorY, false)
		return chatSteerScreen{prompt: state == proto.StateWaiting}
	}
	top, bottom, ok := agyComposerBox(plain.rows, plain.cols, plain.cursorX, plain.cursorY)
	if !ok {
		return chatSteerScreen{}
	}
	first := plain.rows[top+1]
	// The same marks as EmptyChatComposer but for the spinner, which may run (§6.15).
	empty := bottom == top+2 && plain.cursorX == 2 && plain.cursorY == top+1 &&
		(strings.TrimSpace(first) == ">" || agyComposerPlaceholder(pane.rows[top+1])) &&
		!agyComposerCompletion(plain.rows, plain.cols, bottom)
	screen := chatSteerScreen{composer: true, empty: empty}
	if !empty {
		lines := append([]string{strings.TrimPrefix(strings.TrimPrefix(first, ">"), " ")}, plain.rows[top+2:bottom]...)
		screen.text = strings.Join(lines, "\n")
	}
	activityTop, _ := agyApprovalBlock(plain.rows, top)
	spinner, queueRows := agyRunningArea(plain.rows, plain.cols, activityTop)
	if spinner >= 0 {
		screen.running = true
		var recognized bool
		screen.queue, recognized = agyQueue(plain.rows[spinner+1 : activityTop])
		screen.queueUnrecognized = !recognized
	} else {
		screen.queueUnrecognized = queueRows
	}
	return screen
}

// agyQueue parses the complete area between the spinner and the input box.
func agyQueue(rows []string) ([]chatScreenQueueItem, bool) {
	var items []chatScreenQueueItem
	sending := false
	previousItem := false
	for _, row := range rows {
		row = strings.TrimRightFunc(row, unicode.IsSpace)
		switch {
		case strings.HasPrefix(row, agyQueuePrefix):
			items = append(items, chatScreenQueueItem{text: strings.TrimPrefix(row, agyQueuePrefix), when: proto.ChatRunningTurn})
			previousItem = true
		case row == agyQueueSending && previousItem && !sending:
			for i := range items {
				items[i].when = proto.ChatRunningStep
			}
			sending, previousItem = true, false
		case strings.HasPrefix(row, "└ Tip:"):
			previousItem = false
		default:
			return nil, false
		}
	}
	for i := range items {
		if i == len(items)-1 {
			items[i].text = strings.TrimSuffix(items[i].text, agyQueueSendHint)
		}
		items[i].text, items[i].truncated = strings.CutSuffix(items[i].text, "...")
	}
	return items, true
}

func agyFullQueue(items []chatScreenQueueItem, sent []string) (resolved []chatScreenQueueItem, withdrawable bool) {
	resolved = slices.Clone(items)
	withdrawable = len(items) > 0
	for i := range resolved {
		item := &resolved[i]
		if full, ok := chatFullText(item.text, item.truncated, sent); ok {
			item.text, item.truncated = full, false
		}
		withdrawable = withdrawable && item.when == proto.ChatRunningTurn && !item.truncated
	}
	return resolved, withdrawable
}

func (a agyAgent) ReadChatScreenQueue(pane chatReadyPane, sent func() []string) (proto.ChatQueue, bool) {
	screen := a.ChatSteerScreen(pane, "")
	queue := proto.ChatQueue{Items: []proto.ChatQueueItem{}}
	if len(screen.queue) == 0 {
		return queue, screen.running
	}
	items, withdrawable := agyFullQueue(screen.queue, sent())
	for _, item := range items {
		queue.Items = append(queue.Items, chatQueueItem(item.text, item.when, withdrawable, item.truncated))
		queue.SendNow = queue.SendNow || item.when == proto.ChatRunningTurn
	}
	return queue, screen.running
}

var agyPastePlaceholder = regexp.MustCompile(`\[Pastedtext#[0-9]+\+[0-9]+lines\]$`)

func (agyAgent) ChatPastePlaceholder(text string) bool {
	return agyPastePlaceholder.MatchString(withoutSpace(text))
}

// agyPromptField identifies a single-row field on a recognized waiting prompt.
// It excludes wrapped text so Ctrl+U cannot clear just part of the paste.
func (a agyAgent) agyPromptField(pane chatReadyPane) (string, bool) {
	screen := pane.plainScreen()
	if screen == nil {
		return "", false
	}
	state, waiting := a.ReadScreenState(screen.rows, screen.cols, screen.cursorX, screen.cursorY, screen.cursorVisible)
	if state != proto.StateWaiting || waiting == proto.AgentWaitingSubagent {
		return "", false
	}
	first, ok := a.LocatePrompt(screen.rows, screen.cols)
	if !ok {
		return "", false
	}
	rows := screen.rows[first:]
	form := parseAgyForm(rows, screen.cols)
	if form == nil || !form.editing {
		return "", false
	}
	option := form.options[form.current]
	input, prefix := option.endRow, "    > "
	switch waiting {
	case proto.AgentWaitingQuestion:
		if option.firstLabel != agyWriteInLabel || input+1 >= form.footerRow || rows[input] != "  Your answer:" {
			return "", false
		}
		input++
		prefix = "  "
	case proto.AgentWaitingPermission:
		if agyNormalizedOptionText(option) != agyDenyAmendLabel {
			return "", false
		}
	default:
		return "", false
	}
	if input >= form.footerRow {
		return "", false
	}
	for _, row := range rows[input+1 : form.footerRow] {
		if strings.TrimSpace(row) != "" {
			return "", false
		}
	}
	row := rows[input]
	if row == strings.TrimRight(prefix, " ") || prefix == "  " && row == "" {
		return "", true
	}
	return strings.CutPrefix(row, prefix)
}

func (a agyAgent) ChatPromptCleanupKey(pane chatReadyPane, text string) string {
	if shown, ok := a.agyPromptField(pane); ok && !strings.Contains(text, "\n") &&
		strings.TrimRight(shown, " ") == strings.TrimRight(text, " ") {
		return "C-u"
	}
	return ""
}

func (a agyAgent) ChatPromptPasteRemains(pane chatReadyPane) bool {
	shown, ok := a.agyPromptField(pane)
	return !ok || strings.TrimSpace(shown) != ""
}

func (agyAgent) ChatSubmitKeys(_ string) []string { return []string{agySubmitKey} }

func (agyAgent) ChatChordStarted(_ chatSteerScreen, state string) bool {
	return state != proto.StateIdle
}

func (agyAgent) ChatQueueConfirmation(_ Env, target chatQueueTarget, _, text string) (func(chatSteerScreen) bool, func()) {
	count := func(screen chatSteerScreen) int {
		n := 0
		for _, item := range screen.queue {
			if _, matches := chatFullText(item.text, item.truncated, []string{text}); matches {
				n++
			}
		}
		return n
	}
	before := count(target.screen)
	return func(screen chatSteerScreen) bool { return count(screen) > before }, nil
}

func (agyAgent) ChatSendNowKeys(_ Env, target chatQueueTarget) ([]string, string) {
	for _, item := range target.screen.queue {
		if item.when == proto.ChatRunningTurn {
			return []string{agySubmitKey}, ""
		}
	}
	return nil, proto.ChatReasonEmpty
}

func (agyAgent) ChatWithdraw(ctx context.Context, s *serveState, p proto.ChatWithdrawParams, target chatQueueTarget, result *chatWithdrawal) error {
	items, withdrawable := agyFullQueue(target.screen.queue, s.chatSentTexts(target.pane.pid))
	if !withdrawable {
		return nil
	}
	texts := make([]string, 0, len(items))
	for _, item := range items {
		texts = append(texts, item.text)
	}
	if !chatWithdrawFits(texts) {
		return chatWithdrawTooLarge()
	}
	if err := s.withdrawChatKeys(ctx, target.pane, result, "Up"); err != nil {
		return err
	}

	var screen chatSteerScreen
	var pulled bool
	err := s.pollChatSteer(ctx, time.Second, func(poll context.Context) (bool, error) {
		var err error
		screen, result.Reason, err = s.captureWithdrawScreen(poll, p, target)
		pulled = err == nil && result.Reason == "" && !screen.empty && len(screen.queue) == 0 && !screen.queueUnrecognized
		return err != nil || result.Reason != "" || pulled, err
	})
	if err != nil {
		return err
	}
	if !pulled {
		result.Left = true
		if result.Reason == "" {
			result.Reason = proto.ChatReasonUnknown
		}
		return nil
	}

	// Compared without white space: the box wraps long lines where it likes. Only the
	// batch itself is cleared; anything else in the box stays for the user, whose text
	// it may be (S35 U1).
	got, want := withoutSpace(screen.text), withoutSpace(strings.Join(texts, "\n"))
	switch {
	case got == want:
		result.Withdrawn = texts
	case strings.HasPrefix(got, want):
		result.Withdrawn, result.Reason, result.Left = texts, proto.ChatReadyComposer, true
		return nil
	default:
		// Not the batch as it was queued: changed since, or something else pulled up.
		result.Reason, result.Left = proto.ChatReadyComposer, true
		return nil
	}
	_, result.Reason, err = s.clearWithdrawnChatOf(ctx, p, target, result, screen, want)
	result.Left = result.Reason != ""
	return err
}
