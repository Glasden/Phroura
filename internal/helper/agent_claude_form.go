package helper

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"phroura/internal/proto"
)

var claudeFormOption = regexp.MustCompile(`^(\s*)(?:(❯)\s+)?([0-9]+)\. (.+)$`)

// claudeFormOther is an item that is a text field of Claude's own: "Type
// something." in a single choice, "[ ] Type something" in a multiple choice,
// "Tell Claude what to change" on the plan prompt (S24 C1: its digit only moves
// the cursor there). chat.keys cannot fill it, so the form leaves it out; the
// client's "answer something else" is Escape and chat.send (ADR-0050).
func claudeFormOther(label string) bool {
	switch label {
	case "Type something", "Type something.", "Tell Claude what to change":
		return true
	}
	return false
}

func (claudeAgent) ChatPromptForm(lines []string, cols int) *proto.ChatForm {
	type optionRow struct {
		row     int
		number  int // the column of the digits
		column  int // where the label text starts, after any checkbox
		label   string
		checked *bool
		current bool
	}
	var options []optionRow
	valid := true
	for row, line := range lines {
		match := claudeFormOption.FindStringSubmatchIndex(line)
		if match == nil {
			continue
		}
		number, _ := strconv.Atoi(line[match[6]:match[7]])
		option := optionRow{row: row, number: utf8.RuneCountInString(line[:match[6]]), column: utf8.RuneCountInString(line[:match[8]]), label: line[match[8]:match[9]], current: match[4] >= 0}
		if number == 1 {
			// A later list replaces an earlier one (the plan above an exit-plan
			// prompt). One as deep as the earlier labels may be an option's own
			// text (descriptions come from the model): which list the digits
			// press is then unclear, so there is no form.
			for _, earlier := range options {
				if option.number >= earlier.column {
					return nil
				}
			}
			options = nil
			valid = true
		}
		// One list's digits share a column ("❯ " takes the place of two spaces).
		if number != len(options)+1 || len(options) > 0 && option.number != options[0].number {
			valid = false
		}
		if strings.HasPrefix(option.label, "[") {
			if end := strings.Index(option.label, "]"); end >= 1 {
				checked := strings.TrimSpace(option.label[1:end]) != ""
				option.checked = &checked
				rest := option.label[end+1:]
				label := strings.TrimLeft(rest, " ")
				option.column += utf8.RuneCountInString(option.label[:end+1]) + len(rest) - len(label)
				option.label = label
			}
		}
		options = append(options, option)
	}
	if !valid || len(options) == 0 || len(options) > proto.MaxChatFormOptions {
		return nil
	}
	form := &proto.ChatForm{Cancel: []string{"Escape"}}
	first := options[0].row
	for i := first - 1; i >= 0; i-- {
		text := strings.TrimSpace(lines[i])
		if text != "" && !claudeFormRule(text) {
			form.Question = chatFormText(text)
			break
		}
	}
	current := -1
	for i, option := range options {
		if option.current {
			current = i
		}
	}
	for i, option := range options {
		// A row Ink filled to the edge was wrapped: the next row goes on without a
		// break. A shorter row ends the label; deeper rows below it are the detail.
		label := strings.TrimRight(option.label, " ")
		full := claudeFormFull(lines[option.row], cols)
		var detail []string
		for j := option.row + 1; j < len(lines); j++ {
			line := lines[j]
			text := strings.TrimSpace(line)
			if text == "" || claudeFormRule(text) || claudeFormOption.MatchString(line) {
				break
			}
			indent := utf8.RuneCountInString(line) - utf8.RuneCountInString(strings.TrimLeftFunc(line, unicode.IsSpace))
			if indent < option.column {
				break
			}
			switch {
			case full && len(detail) == 0:
				label = claudeFormJoin(label, text)
			case full:
				detail[len(detail)-1] = claudeFormJoin(detail[len(detail)-1], text)
			default:
				detail = append(detail, text)
			}
			full = claudeFormFull(line, cols)
		}
		if claudeFormOther(label) {
			continue
		}
		if option.checked != nil {
			form.Multi = true
		}
		keys := claudeFormKeys(current, i)
		if len(keys) == 0 {
			return nil
		}
		form.Options = append(form.Options, proto.ChatFormOption{
			Label:   chatFormText(label),
			Detail:  chatFormText(strings.Join(detail, "\n")),
			Current: option.current,
			Checked: option.checked,
			Keys:    keys,
		})
	}
	if len(form.Options) == 0 {
		return nil
	}
	if form.Multi {
		// S24 A1: a digit only toggles an item; Tab goes on to the next question or
		// to "Review your answers", which is a single choice of its own.
		form.Next = []string{"Tab"}
	}
	return form
}

// claudeFormFull: the row reaches the right edge, give or take a wide
// character that did not fit (tmux prints it as one character, §6.15).
func claudeFormFull(line string, cols int) bool {
	return cols > 0 && tmuxSearchWidth(strings.TrimRight(line, " ")) >= cols-1
}

// claudeFormJoin puts a wrapped row back. Ink breaks between words and drops
// the space there; only a word longer than the row (a path, a URL) or text
// without spaces is cut in the middle. A short last word means the former.
func claudeFormJoin(head, tail string) string {
	word := head[strings.LastIndexByte(head, ' ')+1:]
	if len(word) <= 15 && tmuxSearchWidth(word) == utf8.RuneCountInString(word) {
		return head + " " + tail
	}
	return head + tail
}

func claudeFormRule(text string) bool { return text != "" && strings.Trim(text, "─▔╌") == "" }

func chatFormText(text string) string {
	runes := []rune(text)
	if len(runes) > proto.MaxChatFormTextChars {
		return string(runes[:proto.MaxChatFormTextChars-1]) + "…"
	}
	return text
}

// claudeFormKeys gives the keys that choose target on this screen. Both are
// indices among the numbered rows; current is -1 when no row has the cursor.
// S24 A1 (2.1.323): a digit chooses and confirms an item of a single choice
// and toggles one of a multiple choice, without moving the cursor. Arrows only
// move it, and Enter then does what the digit would. Ten and beyond have no
// one-key digit, so they move from the cursor.
func claudeFormKeys(current, target int) []string {
	if target < 9 {
		return []string{strconv.Itoa(target + 1)}
	}
	if current < 0 {
		return nil
	}
	keys := make([]string, 0, proto.MaxChatKeys)
	for i := current; i < target; i++ {
		keys = append(keys, "Down")
	}
	for i := current; i > target; i-- {
		keys = append(keys, "Up")
	}
	return append(keys, "Enter")
}
