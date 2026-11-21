package helper

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"phroura/internal/proto"
)

var agyFormOption = regexp.MustCompile(`^(\s*)(?:(>)\s+)?([0-9]+)\. (.+)$`)

const (
	agyWriteInLabel     = "Write-in..."
	agyYourAnswerHeader = "Your answer:"
	agyDenyCancelLabel  = "No, cancel"
	agyDenyAmendLabel   = "No, and tell Antigravity CLI what to do differently"
)

func agyPromptRule(line string, cols int) bool {
	return agyRule(strings.TrimRightFunc(line, unicode.IsSpace), cols)
}

func agyPromptCategory(line string, cols int) bool {
	row := strings.TrimRightFunc(line, unicode.IsSpace)
	if row == "" || agyPromptRule(row, cols) || claudeFormRule(strings.TrimSpace(row)) {
		return false
	}
	r, _ := utf8.DecodeRuneInString(row)
	if unicode.IsSpace(r) || r >= 0x2800 && r <= 0x28ff {
		return false
	}
	switch r {
	case '>', '●', '?', '⎿', '▸', '▾', '└':
		return false
	}
	return true
}

func agyPromptFooter(line string) bool {
	if !strings.HasPrefix(line, "  ") || strings.HasPrefix(line, "   ") {
		return false
	}
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return false
	}
	if !strings.Contains(trimmed, " · ") {
		switch strings.ToLower(trimmed) {
		case "enter submit", "esc cancel", "esc back":
			return true
		}
		return false
	}
	for seg := range strings.SplitSeq(trimmed, " · ") {
		if !agyFooterSegment(seg) {
			return false
		}
	}
	return true
}

func agyFooterSegment(seg string) bool {
	low := strings.ToLower(seg)
	for _, prefix := range []string{"↑/↓ ", "tab ", "ctrl+g ", "enter ", "esc ", "← ", "→ ", "space "} {
		if strings.HasPrefix(low, prefix) && len(low) > len(prefix) {
			c := low[len(prefix)]
			return c >= 'a' && c <= 'z'
		}
	}
	return false
}

func agyScrolledWaitingState(lines []string, cols int) (string, string) {
	rows := parseAgyForm(lines, cols)
	if rows == nil || rows.footer == "" || rows.footerRow >= len(lines) || !agyPromptFooter(lines[rows.footerRow]) {
		return "", ""
	}
	if rows.isQuestion() {
		return proto.StateWaiting, proto.AgentWaitingQuestion
	}
	if rows.isPermission() {
		return proto.StateWaiting, proto.AgentWaitingPermission
	}
	return "", ""
}

func (agyAgent) LocatePrompt(lines []string, cols int) (int, bool) {
	ruleRow := -1
	for i, line := range lines {
		if agyPromptRule(line, cols) {
			ruleRow = i
		}
	}
	if ruleRow < 0 {
		_, waiting := agyScrolledWaitingState(lines, cols)
		return 0, waiting != ""
	}
	open := false
	for _, line := range lines[ruleRow+1:] {
		trimmed := strings.TrimRightFunc(line, unicode.IsSpace)
		if strings.TrimSpace(trimmed) == "" {
			continue
		}
		open = strings.HasPrefix(trimmed, "Requesting permission for:") || agyQuestion.MatchString(trimmed)
		break
	}
	if !open {
		return 0, false
	}
	first := ruleRow
	if ruleRow > 0 && agyPromptCategory(lines[ruleRow-1], cols) {
		first = ruleRow - 1
	}
	return first, true
}

func (a agyAgent) LocateStatePrompt(lines []string, cols int, state string) (int, bool) {
	if state != proto.StateWaiting {
		return 0, false
	}
	if first, open := a.LocatePrompt(lines, cols); open {
		return first, true
	}
	for _, line := range lines {
		if agyPromptRule(line, cols) {
			return 0, false
		}
	}
	for _, line := range lines {
		if agyPromptFooter(line) {
			return 0, true
		}
	}
	return 0, false
}

func (agyAgent) LocatePromptEnd(lines []string, cols, first int) int {
	for i := len(lines) - 1; i > first; i-- {
		if agyPromptFooter(lines[i]) {
			return i
		}
	}
	return len(lines) - 1
}

type agyFormRow struct {
	row         int
	number      int
	digitColumn int
	labelColumn int
	firstLabel  string
	label       string
	detail      string
	checked     *bool
	current     bool
}

type agyFormRows struct {
	options   []agyFormRow
	question  string
	footer    string
	footerRow int
	current   int
	writeIn   int
	multi     bool
	editing   bool
}

func agyCheckboxPrefix(label string) (checked bool, rest string, width int, ok bool) {
	for _, prefix := range []struct {
		mark    string
		checked bool
	}{
		{"[ ]", false},
		{"[x]", true},
		{"[X]", true},
		{"[✔]", true},
	} {
		if strings.HasPrefix(label, prefix.mark) {
			tail := label[len(prefix.mark):]
			if tail == "" || tail[0] != ' ' {
				return false, "", 0, false
			}
			trimmed := strings.TrimLeft(tail, " ")
			if trimmed == "" {
				return false, "", 0, false
			}
			return prefix.checked, trimmed, utf8.RuneCountInString(prefix.mark) + len(tail) - len(trimmed), true
		}
	}
	return false, "", 0, false
}

func parseAgyForm(lines []string, cols int) *agyFormRows {
	var options []agyFormRow
	valid := true
	for row, line := range lines {
		trimmed := strings.TrimSpace(line)
		if len(options) > 0 && (trimmed == agyYourAnswerHeader || strings.HasPrefix(line, "    >") || agyPromptFooter(line)) {
			break
		}
		match := agyFormOption.FindStringSubmatchIndex(line)
		if match == nil {
			continue
		}
		number, _ := strconv.Atoi(line[match[6]:match[7]])
		option := agyFormRow{
			row:         row,
			number:      number,
			digitColumn: utf8.RuneCountInString(line[:match[6]]),
			labelColumn: utf8.RuneCountInString(line[:match[8]]),
			firstLabel:  strings.TrimRight(line[match[8]:match[9]], " "),
			current:     match[4] >= 0,
		}
		if number == 1 {
			for _, earlier := range options {
				if option.digitColumn >= earlier.labelColumn {
					return nil
				}
			}
			options = nil
			valid = true
		}
		if number != len(options)+1 || len(options) > 0 && option.digitColumn != options[0].digitColumn {
			valid = false
		}
		options = append(options, option)
	}
	if !valid || len(options) == 0 || len(options) > proto.MaxChatFormOptions {
		return nil
	}
	form := &agyFormRows{options: options, current: -1, writeIn: -1, footerRow: len(lines)}
	for i := range options {
		if options[i].current {
			if form.current >= 0 {
				return nil
			}
			form.current = i
		}
	}
	for i := options[0].row - 1; i >= 0; i-- {
		text := strings.TrimSpace(lines[i])
		if text != "" && !claudeFormRule(text) {
			form.question = text
			break
		}
	}
	for i := len(lines) - 1; i > options[len(options)-1].row; i-- {
		if agyPromptFooter(lines[i]) {
			form.footer = strings.TrimSpace(lines[i])
			form.footerRow = i
			break
		}
	}
	if options[len(options)-1].firstLabel == agyWriteInLabel {
		form.writeIn = len(options) - 1
	}
	regularEnd := len(options)
	if form.writeIn >= 0 {
		regularEnd = form.writeIn
	}
	form.multi = regularEnd > 0
	for i := range regularEnd {
		if _, _, _, ok := agyCheckboxPrefix(options[i].firstLabel); !ok {
			form.multi = false
			break
		}
	}
	for i := range options {
		option := &options[i]
		if form.multi && i < regularEnd {
			checked, rest, width, _ := agyCheckboxPrefix(option.firstLabel)
			option.firstLabel = rest
			option.labelColumn += width
			option.checked = &checked
		}
		nextLimit := form.footerRow
		if i+1 < len(options) {
			nextLimit = options[i+1].row
		}
		option.readContinuation(lines, cols, nextLimit)
	}
	if form.footer == "" {
		lastEnd := options[len(options)-1].row + 1
		for i := lastEnd; i < len(lines); i++ {
			if text := strings.TrimSpace(lines[i]); text != "" {
				form.footer = text
				form.footerRow = i
				break
			}
		}
	}
	form.editing = form.detectEditing(lines)
	return form
}

func (option *agyFormRow) readContinuation(lines []string, cols, limit int) {
	label := option.firstLabel
	full := claudeFormFull(lines[option.row], cols)
	var detail []string
	for row := option.row + 1; row < limit; row++ {
		line := lines[row]
		text := strings.TrimSpace(line)
		if text == "" || claudeFormRule(text) || agyPromptFooter(line) || text == agyYourAnswerHeader ||
			strings.HasPrefix(line, "    >") || agyFormOption.MatchString(line) {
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

func agyNormalizedOptionText(opt agyFormRow) string {
	return strings.Join(strings.Fields(opt.label+" "+opt.detail), " ")
}

func (form *agyFormRows) detectEditing(lines []string) bool {
	lowFooter := strings.ToLower(form.footer)
	if strings.HasPrefix(lowFooter, "enter submit") && !strings.Contains(lowFooter, "navigate") {
		return true
	}
	if form.current < 0 {
		return false
	}
	cur := form.options[form.current]
	curText := agyNormalizedOptionText(cur)
	if strings.HasPrefix(cur.firstLabel, "No, and tell ") || strings.HasPrefix(cur.firstLabel, "Yes, and tell ") ||
		strings.HasPrefix(curText, "No, and tell ") || strings.HasPrefix(curText, "Yes, and tell ") {
		return true
	}
	limit := form.footerRow
	if form.current+1 < len(form.options) {
		limit = form.options[form.current+1].row
	}
	for row := cur.row + 1; row < limit; row++ {
		line := lines[row]
		if strings.TrimSpace(line) == agyYourAnswerHeader || strings.HasPrefix(line, "    >") {
			return true
		}
	}
	return false
}

func (form *agyFormRows) hasAmendFooter() bool {
	for seg := range strings.SplitSeq(form.footer, " · ") {
		if strings.EqualFold(seg, "tab Amend") {
			return true
		}
	}
	return false
}

func (form *agyFormRows) isQuestion() bool {
	if agyQuestion.MatchString(form.question) || form.writeIn >= 0 || form.multi {
		return true
	}
	low := strings.ToLower(form.footer)
	return strings.Contains(low, "esc skip") || strings.Contains(low, "esc back") ||
		strings.Contains(low, "space toggle") || strings.Contains(low, "enter select")
}

func (form *agyFormRows) isPermission() bool {
	if form.isQuestion() {
		return false
	}
	low := strings.ToLower(form.footer)
	if form.hasAmendFooter() || strings.Contains(low, "ctrl+g ") || form.question == "Run this command?" {
		return true
	}
	for _, opt := range form.options {
		text := agyNormalizedOptionText(opt)
		if agyPersistsSettings(opt) || opt.label == agyDenyCancelLabel ||
			strings.HasPrefix(text, "No, and tell ") || strings.HasPrefix(text, "Yes, and tell ") {
			return true
		}
	}
	return false
}

func (form *agyFormRows) input() (index int, kind string) {
	if form.writeIn >= 0 {
		return form.writeIn, proto.ChatFormInputAnswer
	}
	if !form.multi && form.hasAmendFooter() {
		for i, opt := range form.options {
			if opt.label == agyDenyCancelLabel && opt.detail == "" {
				return i, proto.ChatFormInputDeny
			}
		}
	}
	return -1, ""
}

func agyPersistsSettings(opt agyFormRow) bool {
	low := strings.Join(strings.Fields(strings.ToLower(opt.label+" "+opt.detail)), " ")
	return strings.Contains(low, "persist to settings") || strings.Contains(low, "(persist to ")
}

func agyLinesMentionPersist(lines []string) bool {
	low := strings.Join(strings.Fields(strings.ToLower(strings.Join(lines, " "))), " ")
	return strings.Contains(low, "persist to settings") || strings.Contains(low, "(persist to ")
}

func (a agyAgent) AllowPromptKeys(lines []string, cols int, keys []string) bool {
	if len(keys) == 0 {
		return false
	}
	if form := a.ChatPromptForm(lines, cols); form != nil {
		for _, opt := range form.Options {
			if slices.Equal(keys, opt.Keys) {
				return true
			}
		}
		if len(form.Next) > 0 && slices.Equal(keys, form.Next) {
			return true
		}
		if len(form.Cancel) > 0 && slices.Equal(keys, form.Cancel) {
			return true
		}
		return false
	}
	rows := parseAgyForm(lines, cols)
	if rows != nil && rows.isQuestion() {
		return true
	}
	if !agyLinesMentionPersist(lines) {
		return true
	}
	if slices.Equal(keys, []string{"Escape"}) {
		return true
	}
	if rows != nil && rows.editing {
		return rows.current >= 0 && !agyPersistsSettings(rows.options[rows.current]) && slices.Equal(keys, []string{"Enter"})
	}
	if len(keys) == 1 && (keys[0] == "Up" || keys[0] == "Down") {
		return true
	}
	if slices.Equal(keys, []string{"Enter"}) && rows != nil && rows.current >= 0 {
		return !agyPersistsSettings(rows.options[rows.current])
	}
	return false
}

func (agyAgent) ChatPromptForm(lines []string, cols int) *proto.ChatForm {
	rows := parseAgyForm(lines, cols)
	if rows == nil || rows.editing {
		return nil
	}
	form := &proto.ChatForm{Question: chatFormText(rows.question), Multi: rows.multi, Cancel: []string{"Escape"}}
	if inputIdx, kind := rows.input(); inputIdx >= 0 {
		opt := rows.options[inputIdx]
		canReach := rows.current >= 0 || kind == proto.ChatFormInputAnswer && !rows.multi && opt.number <= 9
		if canReach {
			form.Input = &proto.ChatFormInput{Kind: kind, Submit: true}
		}
	}
	question := rows.isQuestion()
	for i, opt := range rows.options {
		if i == rows.writeIn || !question && agyPersistsSettings(opt) {
			continue
		}
		var keys []string
		switch {
		case opt.number <= 9:
			keys = []string{strconv.Itoa(opt.number)}
		case rows.current >= 0:
			confirm := "Enter"
			if rows.multi {
				confirm = "Space"
			}
			keys = append(claudeFormArrows(rows.current, i), confirm)
		default:
			return nil
		}
		form.Options = append(form.Options, proto.ChatFormOption{
			Label:   chatFormText(opt.label),
			Detail:  chatFormText(opt.detail),
			Current: opt.current,
			Checked: opt.checked,
			Keys:    keys,
		})
	}
	if len(form.Options) == 0 {
		return nil
	}
	if form.Multi {
		if rows.writeIn > 0 && rows.current == rows.writeIn {
			form.Next = []string{"Up", "Enter"}
		} else {
			form.Next = []string{"Enter"}
		}
	}
	return form
}

func (agyAgent) ChatPromptFill(screen chatFillScreen, input proto.ChatFormInput) (chatFillPlan, string) {
	rows := parseAgyForm(screen.lines, screen.cols)
	if rows == nil || rows.editing {
		return chatFillPlan{}, proto.ChatReasonNoInput
	}
	target, kind := rows.input()
	if target < 0 || kind != input.Kind {
		return chatFillPlan{}, proto.ChatReasonNoInput
	}
	var arrival []string
	switch {
	case kind == proto.ChatFormInputDeny:
		if rows.current < 0 {
			return chatFillPlan{}, proto.ChatReasonNoInput
		}
		arrival = append(claudeFormArrows(rows.current, target), "Tab")
	case !rows.multi && rows.options[target].number <= 9 && rows.current != target:
		arrival = []string{strconv.Itoa(rows.options[target].number)}
	default:
		if rows.current < 0 {
			return chatFillPlan{}, proto.ChatReasonNoInput
		}
		arrival = append(claudeFormArrows(rows.current, target), "Enter")
	}
	first := rows.options[0].row
	check := agyFillCheck{
		before:   rows,
		header:   agyFillHeader(screen.lines[:first]),
		bodyRows: len(screen.lines) - first,
		target:   target,
		kind:     kind,
	}
	return chatFillPlan{arrival: arrival, finish: "Enter", confirmed: check.confirmed}, ""
}

type agyFillCheck struct {
	before   *agyFormRows
	header   []string
	bodyRows int
	target   int
	kind     string
}

func agyFillHeader(lines []string) []string {
	var header []string
	for _, line := range lines {
		if strings.TrimSpace(line) != "" {
			header = append(header, line)
		}
	}
	return header
}

func (check agyFillCheck) headerMatches(lines []string, first int) bool {
	header := agyFillHeader(lines[:first])
	dropped := len(check.header) - len(header)
	growth := len(lines) - first - check.bodyRows
	return dropped >= 0 && dropped <= max(0, growth) && slices.Equal(check.header[dropped:], header)
}

func (check agyFillCheck) confirmed(screen chatFillScreen, text string) bool {
	after := parseAgyForm(screen.lines, screen.cols)
	before, target := check.before, check.target
	if after == nil || !after.editing || len(after.options) != len(before.options) ||
		after.multi != before.multi || after.current != target ||
		!check.headerMatches(screen.lines, after.options[0].row) {
		return false
	}
	for i, opt := range after.options {
		if i == target {
			continue
		}
		prev := before.options[i]
		if opt.label != prev.label || opt.detail != prev.detail ||
			(opt.checked == nil) != (prev.checked == nil) ||
			opt.checked != nil && *opt.checked != *prev.checked {
			return false
		}
	}
	lowFooter := strings.ToLower(after.footer)
	if !strings.HasPrefix(lowFooter, "enter submit") || after.footerRow > len(screen.lines) {
		return false
	}
	opt := after.options[target]
	switch check.kind {
	case proto.ChatFormInputDeny:
		return check.confirmDeny(screen, opt, after.footerRow, text)
	case proto.ChatFormInputAnswer:
		return check.confirmAnswer(screen, opt.row, after.footerRow, opt.firstLabel, text)
	}
	return false
}

func (agyFillCheck) confirmDeny(screen chatFillScreen, opt agyFormRow, footerRow int, text string) bool {
	if agyNormalizedOptionText(opt) != agyDenyAmendLabel {
		return false
	}
	amendRow := -1
	for row := opt.row + 1; row < footerRow; row++ {
		if strings.HasPrefix(screen.lines[row], "    >") {
			amendRow = row
			break
		}
		if strings.TrimSpace(screen.lines[row]) == "" {
			return false
		}
	}
	if amendRow < 0 || amendRow >= footerRow {
		return false
	}
	inputEnd := agyFillInputEnd(screen, amendRow, footerRow)
	if inputEnd <= amendRow {
		return false
	}
	firstLine := screen.lines[amendRow]
	firstText := strings.TrimPrefix(strings.TrimPrefix(firstLine, "    >"), " ")
	var b strings.Builder
	b.WriteString(firstText)
	for row := amendRow + 1; row < inputEnd; row++ {
		b.WriteByte('\n')
		b.WriteString(screen.lines[row])
	}
	return agyFillTextMatches(screen, amendRow, inputEnd, b.String(), text)
}

func (agyFillCheck) confirmAnswer(screen chatFillScreen, optRow, footerRow int, label, text string) bool {
	if label != agyWriteInLabel {
		return false
	}
	answerHeader := -1
	for row := optRow + 1; row < footerRow; row++ {
		trimmed := strings.TrimSpace(screen.lines[row])
		if trimmed == "" {
			continue
		}
		if trimmed == agyYourAnswerHeader {
			answerHeader = row
		}
		break
	}
	if answerHeader < 0 || answerHeader+1 >= footerRow {
		return false
	}
	inputEnd := agyFillInputEnd(screen, answerHeader+1, footerRow)
	if inputEnd <= answerHeader+1 {
		return false
	}
	shown := strings.Join(screen.lines[answerHeader+1:inputEnd], "\n")
	return agyFillTextMatches(screen, answerHeader+1, inputEnd, shown, text)
}

func agyFillInputEnd(screen chatFillScreen, start, limit int) int {
	end := start
	for row := start; row < limit && row < len(screen.reverse); row++ {
		if strings.TrimSpace(screen.lines[row]) != "" || screen.reverse[row].present {
			end = row + 1
		}
	}
	return end
}

func agyFillTextMatches(screen chatFillScreen, start, end int, shown, text string) bool {
	if text == "" {
		return end == start+1 && strings.TrimSpace(shown) == "" && screen.reverse[start].present
	}
	last := screen.reverse[end-1]
	if !(last.present && last.trailing || last.clipped) {
		return false
	}
	compact := claudeFillCompact(shown)
	return compact != "" && strings.HasPrefix(claudeFillCompact(text), compact)
}
