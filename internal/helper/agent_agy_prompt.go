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
	// agyPersistNumber is the choice of a command's permission prompt that allows it
	// for good, writing settings.json (ADR-0061 §7).
	agyPersistNumber  = 3
	agyDenyAmendLabel = "No, and tell Antigravity CLI what to do differently"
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
	case '>', '●', '?', '⎿', '▸', '▾', '└', '┃':
		return false
	}
	return true
}

func agyPromptFooter(line string) bool {
	if !strings.HasPrefix(line, "  ") || strings.HasPrefix(line, "   ") {
		return false
	}
	return agyMatchFooterText(strings.TrimSpace(line))
}

func agyMatchFooterText(trimmed string) bool {
	if trimmed == "" {
		return false
	}
	normalized := strings.Join(strings.Fields(trimmed), " ")
	if !strings.Contains(normalized, " · ") {
		switch strings.ToLower(normalized) {
		case "enter submit", "esc cancel", "esc back":
			return true
		}
		return false
	}
	for seg := range strings.SplitSeq(normalized, " · ") {
		if !agyFooterSegment(seg) {
			return false
		}
	}
	return true
}

// agyFooterSpanAt checks whether row bottom is an agy prompt footer, returning the row
// and its text. agy draws the footer on one row, two columns in, and cuts what does not
// fit at the pane's edge, in a word or not (1.5.14, measured at 60, 44, 30 and 24
// columns): a row under it is the status bar, never more of it.
func agyFooterSpanAt(lines []string, cols, bottom int) (start int, text string, ok bool) {
	if bottom < 0 || bottom >= len(lines) {
		return 0, "", false
	}
	row := lines[bottom]
	if !strings.HasPrefix(row, "  ") || strings.HasPrefix(row, "   ") {
		return 0, "", false
	}
	text = strings.Join(strings.Fields(row), " ")
	if agyMatchFooterText(text) || agyFooterCut(row, cols) && agyMatchFooterCut(text) {
		return bottom, text, true
	}
	return 0, "", false
}

// agyFooterCut says whether the footer row reaches the pane's edge, so hints after it
// may be cut off.
func agyFooterCut(row string, cols int) bool { return claudeFormFull(row, cols) }

// agyMatchFooterCut is agyMatchFooterText for a footer cut at the pane's edge: hints
// whole but the last, which is the start of one (or none, after a "·").
func agyMatchFooterCut(text string) bool {
	whole := strings.TrimSpace(strings.TrimSuffix(text, "·"))
	segs := strings.Split(whole, " · ")
	if len(segs) < 2 {
		// One hint and the "·" after it: the rest was cut.
		return whole != strings.TrimSpace(text) && agyFooterSegment(whole)
	}
	for _, seg := range segs[:len(segs)-1] {
		if !agyFooterSegment(seg) {
			return false
		}
	}
	last := strings.ToLower(segs[len(segs)-1])
	return last != "" && slices.ContainsFunc(agyFooterHints, func(hint string) bool { return strings.HasPrefix(hint, last) })
}

func agyLocateFooter(lines []string, cols, minRow int) (start, end int, text string, ok bool) {
	for i := len(lines) - 1; i >= minRow; i-- {
		s, joined, match := agyFooterSpanAt(lines, cols, i)
		if !match || s < minRow {
			continue
		}
		// If the row immediately above also ends an independent prompt footer (that did
		// not merge into [s..i]), row i is a custom status bar matching a single hint.
		if s > minRow {
			if s2, joined2, match2 := agyFooterSpanAt(lines, cols, s-1); match2 && s2 >= minRow {
				return s2, s - 1, joined2, true
			}
		}
		return s, i, joined, true
	}
	return 0, 0, "", false
}

// agyFooterHints are the hints an agy prompt's footer is made of.
var agyFooterHints = []string{
	"↑/↓ navigate", "tab amend", "ctrl+g edit/expand command",
	"→ next", "← back", "space toggle",
	"enter select", "enter submit", "enter submit all", "enter write-in", "enter confirm",
	"esc skip", "esc back", "esc cancel",
}

func agyFooterSegment(seg string) bool {
	return slices.Contains(agyFooterHints, strings.ToLower(strings.TrimSpace(seg)))
}

// agyEditingFooterCut is agyEditingFooter for a footer cut at the pane's edge: what is
// left of "enter Submit · esc Back", "enter Submit" whole. Single and multiple choices
// edit their Write-in... alike, so the cut loses nothing the form needs.
func agyEditingFooterCut(footer string) bool {
	low := strings.ToLower(strings.Join(strings.Fields(footer), " "))
	return strings.HasPrefix(low, "enter submit") && strings.HasPrefix("enter submit · esc back", low)
}

func agyEditingFooter(footer string) bool {
	switch strings.ToLower(strings.TrimSpace(footer)) {
	case "enter submit", "enter submit · esc back":
		return true
	}
	return false
}

func agyScrolledWaitingState(lines []string, cols int) (string, string) {
	rows := parseAgyForm(lines, cols)
	if rows == nil || rows.footer == "" {
		return "", ""
	}
	if rows.isPermission() {
		return proto.StateWaiting, proto.AgentWaitingPermission
	}
	if rows.isQuestion() {
		return proto.StateWaiting, proto.AgentWaitingQuestion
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
	if _, _, _, ok := agyLocateFooter(lines, cols, 0); ok {
		return 0, true
	}
	return 0, false
}

func (agyAgent) LocatePromptEnd(lines []string, cols, first int) int {
	if _, end, _, ok := agyLocateFooter(lines, cols, first+1); ok {
		return end
	}
	return len(lines) - 1
}

type agyFormRow struct {
	row         int
	endRow      int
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
	options        []agyFormRow
	question       string
	footer         string
	footerRow      int
	footerCut      bool
	current        int
	writeIn        int
	multi          bool
	editing        bool
	permHeader     bool
	questionHeader bool
	hasYourAnswer  bool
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
	return parseAgyFormAs(lines, cols, nil)
}

// parseAgyFormAs reads the form, with multi saying whether the choices are multiple
// where the screen can't: the footer of an open Write-in... is the same for both, and
// a single choice's own words can begin with "[ ]".
func parseAgyFormAs(lines []string, cols int, multi *bool) *agyFormRows {
	footerRow, _, footer, ok := agyLocateFooter(lines, cols, 0)
	if !ok {
		return nil
	}
	footerCut := agyFooterCut(lines[footerRow], cols)
	editingFooter := agyEditingFooter(footer) || footerCut && agyEditingFooterCut(footer)

	var options []agyFormRow
	valid := true
	hasYourAnswer := false
	inYesAmend := false
	for row := range footerRow {
		line := lines[row]
		trimmed := strings.TrimSpace(line)
		if editingFooter && len(options) > 0 {
			last := options[len(options)-1]
			if last.current && last.firstLabel == agyWriteInLabel && trimmed == agyYourAnswerHeader {
				hasYourAnswer = true
				break
			}
			if last.current && strings.HasPrefix(last.firstLabel, "No, and tell Antigravity CLI") && strings.HasPrefix(line, "    >") {
				break
			}
			if last.current && last.number == 1 && strings.HasPrefix(last.firstLabel, "Yes, and tell Antigravity CLI") && strings.HasPrefix(line, "    >") {
				inYesAmend = true
				continue
			}
		}
		match := agyFormOption.FindStringSubmatchIndex(line)
		if match == nil {
			continue
		}
		digitCol := utf8.RuneCountInString(line[:match[6]])
		if digitCol != 2 {
			continue
		}
		number, _ := strconv.Atoi(line[match[6]:match[7]])
		if inYesAmend {
			// Inside option 1's Tab-amend block, only accept the real option 2 ("Yes, and always allow...").
			if number != 2 || match[4] >= 0 || !strings.HasPrefix(line[match[8]:match[9]], "Yes, ") {
				continue
			}
			inYesAmend = false
		}
		option := agyFormRow{
			row:         row,
			number:      number,
			digitColumn: digitCol,
			labelColumn: utf8.RuneCountInString(line[:match[8]]),
			firstLabel:  strings.TrimRight(line[match[8]:match[9]], " "),
			current:     match[4] >= 0,
		}
		if number == 1 {
			options = nil
			valid = true
		}
		if number != len(options)+1 {
			valid = false
		}
		options = append(options, option)
	}
	if !valid || len(options) == 0 || len(options) > proto.MaxChatFormOptions {
		return nil
	}
	form := &agyFormRows{
		options:       options,
		footer:        footer,
		footerRow:     footerRow,
		footerCut:     footerCut,
		current:       -1,
		writeIn:       -1,
		hasYourAnswer: hasYourAnswer,
	}
	for i := range options {
		if options[i].current {
			if form.current >= 0 {
				return nil
			}
			form.current = i
		}
	}
	if form.current < 0 {
		return nil
	}
	runCommand := false
	for i := range options[0].row {
		trimmedRight := strings.TrimRightFunc(lines[i], unicode.IsSpace)
		text := strings.TrimSpace(trimmedRight)
		if strings.HasPrefix(trimmedRight, "Requesting permission for:") {
			form.permHeader = true
		}
		runCommand = runCommand || text == "Run this command?"
		if agyQuestion.MatchString(trimmedRight) {
			form.questionHeader = true
		}
	}
	// Under a "Question N/M:" those words are what the question asks.
	if runCommand && !form.questionHeader {
		form.permHeader = true
	}
	for i := options[0].row - 1; i >= 0; i-- {
		text := strings.TrimSpace(lines[i])
		if text != "" && !claudeFormRule(text) {
			form.question = text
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
	// Multi-select requires agy's "space Toggle" key hint (or editing mode after opening
	// Write-in... on a checkbox list); single-select prompts with literal "[ ]" labels use
	// "enter Select" and submit immediately on a digit press.
	lowFooter := strings.ToLower(form.footer)
	canMulti := strings.Contains(lowFooter, "space toggle") || editingFooter && form.writeIn >= 0 && (multi == nil || *multi)
	form.multi = regularEnd > 0 && canMulti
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
	form.editing = form.detectEditing(lines)
	if !form.editing {
		lastEnd := options[len(options)-1].endRow
		for row := lastEnd; row < form.footerRow; row++ {
			if strings.TrimSpace(lines[row]) != "" {
				return nil
			}
		}
	}
	if form.mixed() {
		return nil
	}
	return form
}

// mixed says that the rows are of two prompts: a permission's top over a question's
// rest, still on screen as the one is drawn over the other. Its numbers are not the
// keys of what is drawn, nor of what is next.
func (form *agyFormRows) mixed() bool {
	low := strings.ToLower(form.footer)
	permission := form.permHeader || form.hasAmendFooter() || strings.Contains(low, "ctrl+g ")
	for _, opt := range form.options {
		permission = permission || agyPermissionLike(opt)
	}
	question := form.questionHeader || form.writeIn >= 0 || form.hasYourAnswer ||
		strings.Contains(low, "esc skip") || strings.Contains(low, "space toggle") || strings.Contains(low, "enter select")
	return permission && question
}

func (option *agyFormRow) readContinuation(lines []string, cols, limit int) {
	label := option.firstLabel
	full := claudeFormFull(lines[option.row], cols)
	var detail []string
	end := option.row + 1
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
		end = row + 1
		full = claudeFormFull(line, cols)
	}
	option.endRow = end
	option.label = label
	option.detail = strings.Join(detail, "\n")
}

func agyNormalizedOptionText(opt agyFormRow) string {
	return strings.Join(strings.Fields(opt.label+" "+opt.detail), " ")
}

func (form *agyFormRows) detectEditing(lines []string) bool {
	if agyEditingFooter(form.footer) || form.footerCut && agyEditingFooterCut(form.footer) || form.hasYourAnswer {
		return true
	}
	lowFooter := strings.ToLower(form.footer)
	if strings.Contains(lowFooter, "navigate") || form.current < 0 {
		return false
	}
	cur := form.options[form.current]
	limit := form.footerRow
	if form.current+1 < len(form.options) {
		limit = form.options[form.current+1].row
	}
	for row := cur.row + 1; row < limit; row++ {
		line := lines[row]
		if strings.TrimSpace(line) == agyYourAnswerHeader {
			form.hasYourAnswer = true
			return true
		}
		if strings.HasPrefix(line, "    >") {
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
	if form.permHeader || form.hasAmendFooter() || strings.Contains(strings.ToLower(form.footer), "ctrl+g ") {
		return false
	}
	if form.questionHeader || agyQuestion.MatchString(form.question) || form.writeIn >= 0 || form.multi || form.hasYourAnswer {
		return true
	}
	low := strings.ToLower(form.footer)
	return strings.Contains(low, "esc skip") || strings.Contains(low, "esc back") || strings.Contains(low, "space toggle")
}

func (form *agyFormRows) isPermission() bool {
	if form.permHeader || form.hasAmendFooter() || strings.Contains(strings.ToLower(form.footer), "ctrl+g ") ||
		form.question == "Run this command?" && !form.questionHeader {
		return true
	}
	if form.isQuestion() {
		return false
	}
	for _, opt := range form.options {
		text := agyNormalizedOptionText(opt)
		if agyPersistsSettings(opt) || opt.label == agyDenyCancelLabel ||
			strings.HasPrefix(text, "No, and tell Antigravity CLI ") || strings.HasPrefix(text, "Yes, and tell Antigravity CLI ") {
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
			if opt.label == agyDenyCancelLabel && opt.detail == "" && opt.number != agyPersistNumber {
				return i, proto.ChatFormInputDeny
			}
		}
	}
	return -1, ""
}

// agyPermissionLike says that a choice is worded as a permission prompt's that allows
// for longer than once, not as an answer a question offers.
func agyPermissionLike(opt agyFormRow) bool {
	text := agyNormalizedOptionText(opt)
	return strings.HasPrefix(text, "Yes, and always allow") || agyPersistNote.MatchString(strings.ToLower(text))
}

// agyPersistNote is the start of a choice's "(Persist to settings.json)", drawn so far:
// not a word that begins so, as "(persistent".
var agyPersistNote = regexp.MustCompile(`\(persist(?:[^a-z]|$)`)

func agyPersistsSettings(opt agyFormRow) bool {
	low := strings.Join(strings.Fields(strings.ToLower(opt.label+" "+opt.detail)), " ")
	return strings.Contains(low, "persist to settings") || agyPersistNote.MatchString(low)
}

// agyPermissionChoiceSafe says whether a permission prompt's choice may be offered and
// pressed: a refusal, one that allows for this conversation only, or the first, which
// allows once. Any other is not, as one that writes the settings file and so allows for
// good (ADR-0061 §7), or one cut off or not all drawn yet before it says which it is.
// Only how a choice begins tells: the command it names comes after, and its words can
// be any. Nor is the third, whatever it reads: it is the one for good in a command's
// prompt, and a row of a screen drawn half over another can show other words there.
func agyPermissionChoiceSafe(opt agyFormRow) bool {
	if agyPersistsSettings(opt) || opt.number == agyPersistNumber {
		return false
	}
	text := agyNormalizedOptionText(opt)
	low := strings.ToLower(text)
	switch {
	case text == agyDenyCancelLabel || strings.HasPrefix(text, "No, and tell Antigravity CLI "):
		return true
	case strings.HasPrefix(low, "yes, and always allow in this conversation "):
		return true
	case opt.number == 1 && strings.HasPrefix(text, "Yes") && !strings.Contains(low, "always"):
		return true
	}
	return false
}

func agyLinesHavePermissionMarkers(lines []string) bool {
	// A question's own rows, its header scrolled off or not.
	question := slices.ContainsFunc(lines, func(line string) bool {
		trimmed := strings.TrimRightFunc(line, unicode.IsSpace)
		text := strings.TrimSpace(trimmed)
		if m := agyFormOption.FindStringSubmatch(trimmed); m != nil && m[4] == agyWriteInLabel {
			return true
		}
		return agyQuestion.MatchString(trimmed) || text == agyYourAnswerHeader
	})
	// Without spaces: a narrow pane breaks these words anywhere, in a word too.
	squashed := strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return unicode.ToLower(r)
	}, strings.Join(lines, ""))
	if strings.Contains(squashed, "requestingpermissionfor:") || strings.Contains(squashed, "yes,andalwaysallow") ||
		strings.Contains(squashed, "tabamend") || strings.Contains(squashed, "ctrl+gedit/expandcommand") ||
		strings.Contains(squashed, "(persistto") || agyPersistNote.MatchString(squashed) {
		return true
	}
	// Under a "Question N/M:" these can be what is asked, or an answer.
	return !question && (strings.Contains(squashed, "runthiscommand?") || strings.Contains(squashed, "persisttosettings"))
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
	// Without a structured form (including inline editing states), never execute multi-key
	// sequences across a potential screen transition without a fresh prompt read and token.
	if len(keys) != 1 {
		return false
	}
	key := keys[0]
	_, _, _, hasFooter := agyLocateFooter(lines, cols, 0)
	if !hasFooter {
		// On a half-rendered screen whose footer has not appeared yet, allow only safe
		// cancel/navigation keys — never Enter, digits, Tab, or Space.
		return key == "Escape" || key == "Up" || key == "Down"
	}
	if len(key) == 1 && key[0] >= '0' && key[0] <= '9' {
		// Without a form no digit: one can answer at once, and a permission's third
		// allows for good (the phone gives none for such a prompt, DESIGN-mobile §6.6).
		return false
	}
	rows := parseAgyForm(lines, cols)
	if !agyLinesHavePermissionMarkers(lines) && (rows == nil || rows.isQuestion()) {
		return true
	}
	if key == "Escape" {
		return true
	}
	if rows != nil && rows.editing {
		return key == "Enter" && rows.current >= 0 && agyPermissionChoiceSafe(rows.options[rows.current])
	}
	if key == "Up" || key == "Down" {
		return true
	}
	if key == "Enter" && rows != nil && rows.current >= 0 {
		return agyPermissionChoiceSafe(rows.options[rows.current])
	}
	return false
}

func (agyAgent) ChatPromptForm(lines []string, cols int) *proto.ChatForm {
	rows := parseAgyForm(lines, cols)
	// A footer cut at the pane's edge may have lost the hint that tells single from
	// multiple choices ("space Toggle"): no form, the prompt shown as it is.
	if rows == nil || rows.editing || agyFooterCut(lines[rows.footerRow], cols) {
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
		// A permission's one for good is never offered, whatever the rows read as.
		if i == rows.writeIn || agyPermissionLike(opt) && agyPersistsSettings(opt) || !question && !agyPermissionChoiceSafe(opt) {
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
	after := parseAgyFormAs(screen.lines, screen.cols, &check.before.multi)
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

func agyPromptSkeleton(lines []string, cols int) ([]string, bool) {
	rows := parseAgyForm(lines, cols)
	// A footer cut at the pane's edge may have lost what tells single from multiple
	// choices: the id is the screen's, as for a prompt not recognized (protocol §6.14).
	// Not while a Write-in... is edited, which reads the same for both.
	if rows == nil || rows.footerCut && !rows.editing {
		return nil, false
	}
	perm := rows.isPermission()
	out := promptHeaderLines(lines[:rows.options[0].row])
	out = append(out, "q:"+rows.question, "m:"+strconv.FormatBool(rows.multi))
	for i, opt := range rows.options {
		// The same with its tick or without. A single choice's own "[x]" is its text:
		// once its Write-in... opens, the page reads as multiple and the id changes
		// (protocol §6.14).
		norm := agyNormalizedOptionText(opt)
		if opt.checked != nil {
			norm = "[ ] " + norm
		}
		if perm {
			switch {
			case i == 0 && strings.HasPrefix(norm, "Yes, "):
				norm = "Yes"
			case i == len(rows.options)-1 && strings.HasPrefix(norm, "No, and tell Antigravity CLI "):
				norm = agyDenyCancelLabel
			}
		}
		out = append(out, "o:"+norm)
	}
	return out, true
}
