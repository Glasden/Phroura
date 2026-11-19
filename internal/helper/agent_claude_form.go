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

const claudePlanFeedbackHint = "shift+tab to approve with this feedback"
const claudeLegacyDenyLabel = "No, and tell Claude what to do differently (esc)"

type claudeFormRow struct {
	row         int
	digitColumn int
	labelColumn int
	firstLabel  string // label on the numbered row, excluding any checkbox
	label       string // joined and split into label/detail for form options
	detail      string
	checked     *bool
	current     bool
}

type claudeFormRows struct {
	options  []claudeFormRow
	question string
	footer   string
	current  int
	multi    bool
}

func parseClaudeForm(lines []string, cols int) *claudeFormRows {
	var options []claudeFormRow
	valid := true
	for row, line := range lines {
		match := claudeFormOption.FindStringSubmatchIndex(line)
		if match == nil {
			continue
		}
		number, _ := strconv.Atoi(line[match[6]:match[7]])
		option := claudeFormRow{
			row: row, digitColumn: utf8.RuneCountInString(line[:match[6]]),
			labelColumn: utf8.RuneCountInString(line[:match[8]]),
			firstLabel:  strings.TrimRight(line[match[8]:match[9]], " "), current: match[4] >= 0,
		}
		if number == 1 {
			// A later list replaces an earlier one (the plan above an exit-plan
			// prompt). A numbered list inside a label or detail is ambiguous.
			for _, earlier := range options {
				if option.digitColumn >= earlier.labelColumn {
					return nil
				}
			}
			options = nil
			valid = true
		}
		// The cursor marker takes the place of two spaces in the digit column.
		if number != len(options)+1 || len(options) > 0 && option.digitColumn != options[0].digitColumn {
			valid = false
		}
		options = append(options, option)
	}
	if !valid || len(options) == 0 || len(options) > proto.MaxChatFormOptions {
		return nil
	}
	form := &claudeFormRows{options: options, current: -1}
	for i := options[0].row - 1; i >= 0; i-- {
		text := strings.TrimSpace(lines[i])
		if text != "" && !claudeFormRule(text) {
			form.question = text
			break
		}
	}
	checkboxes := claudeFormCheckboxes(lines, cols, options)
	form.multi = checkboxes > 0
	for i := range options {
		option := &options[i]
		if option.current {
			if form.current >= 0 {
				return nil
			}
			form.current = i
		}
		if i < checkboxes {
			checked := strings.HasPrefix(option.firstLabel, "[✔]")
			rest := option.firstLabel[strings.IndexByte(option.firstLabel, ']')+1:]
			option.firstLabel = strings.TrimLeft(rest, " ")
			option.labelColumn += 3 + len(rest) - len(option.firstLabel)
			option.checked = &checked
		}
		option.readContinuation(lines, cols)
	}
	for _, line := range lines[options[len(options)-1].inputEnd(lines):] {
		if text := strings.TrimSpace(line); text != "" {
			form.footer = text
			break
		}
	}
	return form
}

// The numbered action below a divider (Chat about this) is not a checkbox.
func claudeFormCheckboxes(lines []string, cols int, options []claudeFormRow) int {
	for i, option := range options {
		if i > 0 {
			for _, line := range lines[options[i-1].row+1 : option.row] {
				if claudeFormDivider(line, cols) {
					return i
				}
			}
		}
		if !strings.HasPrefix(option.firstLabel, "[ ]") && !strings.HasPrefix(option.firstLabel, "[✔]") {
			return 0
		}
	}
	return len(options)
}

func (option *claudeFormRow) readContinuation(lines []string, cols int) {
	label := option.firstLabel
	full := claudeFormFull(lines[option.row], cols)
	var detail []string
	for _, line := range lines[option.row+1:] {
		text := strings.TrimSpace(line)
		if text == "" || !option.continues(line, text) {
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
	option.label = label
	option.detail = strings.Join(detail, "\n")
}

func (option claudeFormRow) continues(line, text string) bool {
	return !claudeFormRule(text) && !claudeFormOption.MatchString(line) && claudeFormIndent(line) >= option.labelColumn
}

func claudeFormIndent(line string) int {
	return utf8.RuneCountInString(line) - utf8.RuneCountInString(strings.TrimLeftFunc(line, unicode.IsSpace))
}

// input identifies the field by its surroundings so its contents cannot become a
// numbered answer. No remains a regular option until Tab opens its amendment.
func (form *claudeFormRows) input(lines []string, cols int) (index int, kind string) {
	for i, option := range form.options {
		if form.multi {
			if (i+1 == len(form.options) || form.options[i+1].checked == nil) && option.hasMultiInput(lines) {
				return i, proto.ChatFormInputAnswer
			}
			continue
		}
		if i == len(form.options)-1 {
			end := option.inputEnd(lines)
			if end > option.row+1 && strings.TrimSpace(lines[end-1]) == claudePlanFeedbackHint {
				return i, proto.ChatFormInputRevise
			}
			continue
		}
		for _, between := range lines[option.row+1 : form.options[i+1].row] {
			if claudeFormDivider(between, cols) {
				return i, proto.ChatFormInputAnswer
			}
		}
	}
	if form.multi {
		return -1, ""
	}
	for _, hint := range strings.Split(form.footer, " · ") {
		if hint == "Tab to amend" {
			for i, option := range form.options {
				if option.label == "No" {
					return i, proto.ChatFormInputDeny
				}
			}
		}
	}
	return -1, ""
}

func (option claudeFormRow) hasMultiInput(lines []string) bool {
	if option.checked == nil {
		return false
	}
	for _, line := range lines[option.inputEnd(lines):] {
		if text := strings.TrimSpace(line); text != "" {
			return claudeFormSubmit(text) && claudeFormIndent(line) < option.labelColumn
		}
	}
	return false
}

func claudeFormSubmit(text string) bool { return text == "Submit" || text == "Next" }

func (form *claudeFormRows) editing() bool {
	if form.footer != "Esc to cancel" || form.current < 0 {
		return false
	}
	label := form.options[form.current].label
	return form.current == 0 && strings.HasPrefix(label, "Yes, ") ||
		form.current == len(form.options)-1 && strings.HasPrefix(label, "No, ") && label != claudeLegacyDenyLabel
}

// Empty rows count only when there is another continuation row after them.
func (option claudeFormRow) inputEnd(lines []string) int {
	end := option.row + 1
	for row := end; row < len(lines); row++ {
		line := lines[row]
		text := strings.TrimSpace(line)
		if text == "" {
			continue
		}
		if !option.continues(line, text) || claudeFormSubmit(text) {
			break
		}
		end = row + 1
	}
	return end
}

func (option claudeFormRow) inputContents(lines []string, kind string) (text string, end int) {
	end = option.inputEnd(lines)
	if kind == proto.ChatFormInputRevise && end > option.row+1 && strings.TrimSpace(lines[end-1]) == claudePlanFeedbackHint {
		end--
		for end > option.row+1 && strings.TrimSpace(lines[end-1]) == "" {
			end--
		}
	}
	var contents strings.Builder
	contents.WriteString(option.firstLabel)
	for _, line := range lines[option.row+1 : end] {
		contents.WriteByte('\n')
		contents.WriteString(strings.TrimSpace(line))
	}
	return contents.String(), end
}

func claudeInputPlaceholder(kind string, multi bool) string {
	switch kind {
	case proto.ChatFormInputAnswer:
		if multi {
			return "Type something"
		}
		return "Type something."
	case proto.ChatFormInputDeny:
		return "No, and tell Claude what to do differently"
	case proto.ChatFormInputRevise:
		return "Tell Claude what to change"
	}
	return ""
}

// claudeFormOther keeps the older label-based omission for fields whose
// surroundings do not identify them.
func claudeFormOther(label string) bool {
	switch label {
	case "Type something", "Type something.", "Tell Claude what to change":
		return true
	}
	return false
}

func (claudeAgent) ChatPromptForm(lines []string, cols int) *proto.ChatForm {
	rows := parseClaudeForm(lines, cols)
	if rows == nil || rows.editing() {
		return nil
	}
	input, kind := rows.input(lines, cols)
	onInput := input >= 0 && input == rows.current && kind != proto.ChatFormInputDeny
	if onInput && rows.multi {
		return nil
	}
	form := &proto.ChatForm{Question: chatFormText(rows.question), Multi: rows.multi, Cancel: []string{"Escape"}}
	if input >= 0 && (rows.current >= 0 || !rows.multi && kind != proto.ChatFormInputDeny && input < 9) {
		form.Input = &proto.ChatFormInput{Kind: kind, Submit: !rows.multi, Checked: rows.options[input].checked}
		if kind != proto.ChatFormInputDeny {
			text, _ := rows.options[input].inputContents(lines, kind)
			if text != claudeInputPlaceholder(kind, rows.multi) {
				form.Input.Text = chatFormText(text)
			}
		}
	}
	for i, option := range rows.options {
		if i == input && kind != proto.ChatFormInputDeny || input < 0 && claudeFormOther(option.label) {
			continue
		}
		keys := claudeFormKeys(rows.current, i, onInput)
		if len(keys) == 0 {
			return nil
		}
		form.Options = append(form.Options, proto.ChatFormOption{
			Label:   chatFormText(option.label),
			Detail:  chatFormText(option.detail),
			Current: option.current,
			Checked: option.checked,
			Keys:    keys,
		})
	}
	if len(form.Options) == 0 {
		return nil
	}
	if form.Multi {
		// S24 A1: Tab goes on to the next question or to "Review your answers".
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

func claudeFormDivider(line string, cols int) bool {
	text := strings.TrimSpace(line)
	return text != "" && strings.Trim(text, "─") == "" && claudeFormFull(line, cols)
}

func chatFormText(text string) string {
	runes := []rune(text)
	if len(runes) > proto.MaxChatFormTextChars {
		return string(runes[:proto.MaxChatFormTextChars-1]) + "…"
	}
	return text
}

// A digit confirms or toggles an option (S24 A1). In a focused input field it
// would type instead, so use arrows and Enter there and for double-digit items.
func claudeFormKeys(current, target int, onInput bool) []string {
	if target < 9 && !onInput {
		return []string{strconv.Itoa(target + 1)}
	}
	if current < 0 {
		return nil
	}
	return append(claudeFormArrows(current, target), "Enter")
}

func claudeFormArrows(current, target int) []string {
	var keys []string
	for i := current; i < target; i++ {
		keys = append(keys, "Down")
	}
	for i := current; i > target; i-- {
		keys = append(keys, "Up")
	}
	return keys
}
