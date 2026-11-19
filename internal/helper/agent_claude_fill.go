package helper

import (
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"phroura/internal/proto"
)

func (claudeAgent) ChatPromptFill(screen chatFillScreen, input proto.ChatFormInput) (chatFillPlan, string) {
	rows := parseClaudeForm(screen.lines, screen.cols)
	if rows == nil || rows.editing() {
		return chatFillPlan{}, proto.ChatReasonNoInput
	}
	target, kind := rows.input(screen.lines, screen.cols)
	if target < 0 || kind != input.Kind {
		return chatFillPlan{}, proto.ChatReasonNoInput
	}
	if rows.current < 0 && (rows.multi || target >= 9 || kind == proto.ChatFormInputDeny) {
		return chatFillPlan{}, proto.ChatReasonNoInput
	}
	var arrival []string
	switch {
	case kind == proto.ChatFormInputDeny:
		arrival = append(claudeFormArrows(rows.current, target), "Tab")
	case target == rows.current:
	case rows.multi || target >= 9:
		arrival = claudeFormArrows(rows.current, target)
		if rows.multi && rows.current > target {
			// From below the field, Up also crosses the unnumbered Submit/Next row.
			arrival = append(arrival, "Up")
		}
	default:
		// Exact placeholder text may itself be a draft. On an unfocused
		// empty field the label is faded like the option number; on a
		// draft it is rendered as user text. Require proof before a digit.
		option := rows.options[target]
		spans := screen.styled[option.row]
		number := claudeFormSpanAt(spans, option.digitColumn)
		label := claudeFormSpanAt(spans, option.labelColumn)
		if number == nil || label == nil || !label.Dim && number.FG == nil {
			return chatFillPlan{}, proto.ChatReasonFocus
		}
		if !label.Dim && !chatSameStyle(*number, *label) {
			return chatFillPlan{}, proto.ChatReadyDraft
		}
		arrival = []string{strconv.Itoa(target + 1)}
	}
	finish := "Enter"
	if !input.Submit {
		finish = "Up"
	}
	first := rows.options[0].row
	check := claudeFillCheck{
		before: rows, header: claudeFillHeader(screen.lines[:first], kind), bodyRows: len(screen.lines) - first,
		target: target, kind: kind,
		placeholder: claudeInputPlaceholder(kind, rows.multi),
	}
	return chatFillPlan{arrival: arrival, finish: finish, confirmed: check.confirmed}, ""
}

func claudeFormSpanAt(spans []proto.ChatSpan, column int) *proto.ChatSpan {
	for i := range spans {
		column -= utf8.RuneCountInString(spans[i].Text)
		if column < 0 {
			return &spans[i]
		}
	}
	return nil
}

type claudeFillCheck struct {
	before      *claudeFormRows
	header      []string
	bodyRows    int
	target      int
	kind        string
	placeholder string
}

func (check claudeFillCheck) confirmed(screen chatFillScreen, text string) bool {
	after := parseClaudeForm(screen.lines, screen.cols)
	before, target := check.before, check.target
	if after == nil || len(after.options) != len(before.options) || after.multi != before.multi || after.current != target ||
		!check.headerMatches(screen.lines, after.options[0].row) {
		return false
	}
	for i, option := range after.options {
		if i == target {
			continue
		}
		previous := before.options[i]
		if option.label != previous.label || option.detail != previous.detail ||
			(option.checked == nil) != (previous.checked == nil) ||
			option.checked != nil && *option.checked != *previous.checked {
			return false
		}
	}
	if check.kind != proto.ChatFormInputDeny {
		if index, kind := after.input(screen.lines, screen.cols); index != target || kind != check.kind {
			return false
		}
	}
	option := after.options[target]
	shown, end := option.inputContents(screen.lines, check.kind)
	if screen.cursorRow < option.row || screen.cursorRow >= end {
		return false
	}
	cursor := screen.reverse[screen.cursorRow]
	reverse := slices.ContainsFunc(screen.reverse[option.row:end], func(r chatScreenReverse) bool { return r.present })
	if text == "" {
		if !reverse || cursor.trailing || shown != check.placeholder {
			return false
		}
		tail := claudeFormSpanAt(screen.styled[option.row], utf8.RuneCountInString(screen.lines[option.row])-1)
		return tail != nil && tail.Dim
	}
	atEnd := reverse && cursor.trailing ||
		cursor.clipped && screen.cursorColumn == tmuxSearchWidth(screen.lines[screen.cursorRow])
	if shown == check.placeholder || !atEnd || after.multi && (option.checked == nil || !*option.checked) {
		return false
	}
	if check.kind == proto.ChatFormInputDeny {
		var ok bool
		shown, ok = strings.CutPrefix(shown, "No, ")
		if !ok {
			return false
		}
	}
	shown = claudeFillCompact(shown)
	return shown != "" && strings.HasPrefix(claudeFillCompact(text), shown)
}

func (check claudeFillCheck) headerMatches(lines []string, first int) bool {
	header := claudeFillHeader(lines[:first], check.kind)
	dropped := len(check.header) - len(header)
	growth := len(lines) - first - check.bodyRows
	// A taller answer can push the first lines off the screen.
	return dropped >= 0 && dropped <= max(0, growth) && slices.Equal(check.header[dropped:], header)
}

func claudeFillHeader(lines []string, kind string) []string {
	var header []string
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if kind == proto.ChatFormInputAnswer && strings.HasPrefix(trimmed, "← ") &&
			strings.HasSuffix(trimmed, " →") && strings.HasSuffix(strings.TrimSpace(strings.TrimSuffix(trimmed, "→")), "✔ Submit") {
			// Claude marks the current question answered when its input is checked.
			line = strings.ReplaceAll(line, "☒", "☐")
		}
		header = append(header, line)
	}
	return header
}

func claudeFillCompact(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, text)
}
