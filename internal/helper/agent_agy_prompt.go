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
	// agyAnswerIndent is where the answer under agyYourAnswerHeader starts.
	agyAnswerIndent    = 2
	agyDenyCancelLabel = "No, cancel"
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

const (
	agyReviewHint           = "ctrl+r review"
	agyFileEditFooter       = "↑/↓ navigate · f full diff"
	agyFullDiffFooter       = "n/n next/prev diff · / search · ←/→ cycle file · c comment · d delete comment · esc back"
	agyFileEditEscapeNotice = "Esc disabled during file edits"
)

type agyFooter struct {
	first, last int
	text        string // the complete Review suffix is removed before classification
	cut         bool
}

func agyFooterText(line string) string {
	text, ok := strings.CutPrefix(line, "  ")
	if !ok || strings.TrimLeftFunc(text, unicode.IsSpace) != text {
		return ""
	}
	return strings.ToLower(strings.Join(strings.Fields(text), " "))
}

func agyMatchFooterText(text string) bool {
	if !strings.Contains(text, " · ") {
		switch text {
		case "enter submit", "esc cancel", "esc back":
			return true
		}
		return false
	}
	for seg := range strings.SplitSeq(agyWithoutReviewHint(text), " · ") {
		if !agyFooterSegment(seg) {
			return false
		}
	}
	return true
}

func agyWithoutReviewHint(text string) string {
	return strings.TrimSuffix(text, " · "+agyReviewHint)
}

// File approvals and full diff wrap at segment boundaries in agy 1.5.16.
// Their hints are meaningful only as the complete footer.
func agyWrappedFooterEndingAt(lines []string, minRow, end int) (agyFooter, bool) {
	text := ""
	for first := end; first >= minRow && end-first < 6; first-- {
		part := agyFooterText(lines[first])
		if part == "" {
			break
		}
		if text == "" {
			text = part
		} else {
			text = part + " · " + text
		}
		// A complete footer starts after a blank line, or at the very top
		// of a short pane. A status bar can display the same hints.
		if first > 0 && strings.TrimSpace(lines[first-1]) != "" {
			continue
		}
		switch text {
		case agyFileEditFooter, agyFileEditFooter + " · " + agyReviewHint:
			return agyFooter{first: first, last: end, text: agyFileEditFooter}, true
		case agyFullDiffFooter:
			return agyFooter{first: first, last: end, text: agyFullDiffFooter}, true
		}
	}
	return agyFooter{}, false
}

func agySingleFooterAt(lines []string, cols, row int) (agyFooter, bool) {
	text := agyFooterText(lines[row])
	if text == "" {
		return agyFooter{}, false
	}
	cut := claudeFormFull(lines[row], cols)
	if agyMatchFooterText(text) || cut && agyMatchFooterCut(text) {
		return agyFooter{first: row, last: row, text: agyWithoutReviewHint(text), cut: cut}, true
	}
	return agyFooter{}, false
}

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
	last := segs[len(segs)-1]
	return last != "" && (whole == text && strings.HasPrefix(agyReviewHint, last) ||
		slices.ContainsFunc(agyFooterHints, func(hint string) bool { return strings.HasPrefix(hint, last) }))
}

func agyLocateFooter(lines []string, cols, minRow int) (agyFooter, bool) {
	for i := len(lines) - 1; i >= minRow; i-- {
		if footer, match := agyWrappedFooterEndingAt(lines, minRow, i); match {
			return footer, true
		}
		footer, match := agySingleFooterAt(lines, cols, i)
		if !match {
			continue
		}
		// A status bar can itself match a footer hint.
		if i > minRow {
			if above, match := agyWrappedFooterEndingAt(lines, minRow, i-1); match {
				return above, true
			}
			if above, match := agySingleFooterAt(lines, cols, i-1); match {
				return above, true
			}
		}
		return footer, true
	}
	return agyFooter{}, false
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

func agyFooterHasHint(footer, hint string) bool {
	for seg := range strings.SplitSeq(footer, " · ") {
		if strings.EqualFold(seg, hint) {
			return true
		}
	}
	return false
}

func agyFooterAtBottom(lines []string, footer agyFooter) bool {
	remaining := 1
	firstAfter := true
	for _, line := range lines[footer.last+1:] {
		if strings.TrimSpace(line) == "" {
			continue
		}
		if firstAfter && footer.text == agyFileEditFooter && strings.HasPrefix(line, agyFileEditEscapeNotice) {
			remaining++
		}
		firstAfter = false
		remaining--
		if remaining < 0 {
			return false
		}
	}
	return true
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

func agyPromptWaiting(lines []string, cols, ruleRow int) string {
	body := lines[ruleRow+1:]
	if ruleRow >= 0 {
		for _, line := range body {
			if strings.TrimSpace(line) == "" {
				continue
			}
			switch {
			case strings.HasPrefix(line, "Requesting permission for:"):
				return proto.AgentWaitingPermission
			case agyQuestion.MatchString(line):
				return proto.AgentWaitingQuestion
			}
			break
		}
	}
	footer, ok := agyLocateFooter(body, cols, 0)
	if !ok {
		return ""
	}
	if footer.text == agyFullDiffFooter {
		if ruleRow < 0 && agyFooterAtBottom(body, footer) {
			return proto.AgentWaitingPermission
		}
		return ""
	}
	rows := parseAgyFormRows(body, cols, nil, footer)
	if rows == nil {
		return ""
	}
	if footer.text == agyFileEditFooter {
		if rows.isFileEdit() && agyFooterAtBottom(body, footer) {
			return proto.AgentWaitingPermission
		}
		return ""
	}
	if ruleRow >= 0 || rows.current < 0 || rows.mixed() {
		return ""
	}
	if rows.isPermission() {
		return proto.AgentWaitingPermission
	}
	if rows.isQuestion() {
		return proto.AgentWaitingQuestion
	}
	return ""
}

func (agyAgent) LocatePrompt(lines []string, cols int) (int, bool) {
	ruleRow := -1
	for i, line := range lines {
		if agyPromptRule(line, cols) {
			ruleRow = i
		}
	}
	if agyPromptWaiting(lines, cols, ruleRow) == "" {
		return 0, false
	}
	if ruleRow < 0 {
		return 0, true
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
	footer, ok := agyLocateFooter(lines, cols, 0)
	return 0, ok && footer.text != agyFileEditFooter && footer.text != agyFullDiffFooter
}

func (agyAgent) LocatePromptEnd(lines []string, cols, first int) int {
	start := first
	if first < len(lines) && (agyPromptRule(lines[first], cols) ||
		first+1 < len(lines) && agyPromptRule(lines[first+1], cols) && agyPromptCategory(lines[first], cols)) {
		start++
	}
	if footer, ok := agyLocateFooter(lines, cols, start); ok {
		return footer.last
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
	footer, ok := agyLocateFooter(lines, cols, 0)
	if !ok || footer.text == agyFullDiffFooter || footer.text == agyFileEditFooter && !agyFooterAtBottom(lines, footer) {
		return nil
	}
	rows := parseAgyFormRows(lines, cols, multi, footer)
	if rows == nil || rows.current < 0 || rows.mixed() || footer.text == agyFileEditFooter && !rows.isFileEdit() {
		return nil
	}
	return rows
}

func parseAgyFormRows(lines []string, cols int, multi *bool, footer agyFooter) *agyFormRows {
	editingFooter := agyEditingFooter(footer.text) || footer.cut && agyEditingFooterCut(footer.text)

	var options []agyFormRow
	valid := true
	hasYourAnswer := false
	inYesAmend := false
	for row := range footer.first {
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
		footer:        footer.text,
		footerRow:     footer.first,
		footerCut:     footer.cut,
		current:       -1,
		writeIn:       -1,
		hasYourAnswer: hasYourAnswer,
	}
	for i := range options {
		if options[i].current {
			if form.current >= 0 {
				form.current = -1
				break
			}
			form.current = i
		}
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
	if footer.text == agyFileEditFooter {
		form.hasYourAnswer = slices.ContainsFunc(lines[options[0].row:footer.first], func(line string) bool {
			return strings.TrimSpace(line) == agyYourAnswerHeader
		})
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
		option.readContinuation(lines, cols, nextLimit, footer.text == agyFileEditFooter)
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
	return form
}

// mixed says that the rows are of two prompts: a permission's top over a question's
// rest, still on screen as the one is drawn over the other. Its numbers are not the
// keys of what is drawn, nor of what is next.
func (form *agyFormRows) mixed() bool {
	low := strings.ToLower(form.footer)
	command := form.permHeader || form.hasAmendFooter() || strings.Contains(low, "ctrl+g ")
	fileFooter := form.footer == agyFileEditFooter
	permission := command || fileFooter
	for _, opt := range form.options {
		permission = permission || agyPermissionLikeFolded(opt)
	}
	question := form.questionHeader || form.writeIn >= 0 || form.hasYourAnswer ||
		strings.Contains(low, "esc skip") || strings.Contains(low, "space toggle") || strings.Contains(low, "enter select")
	return permission && question || fileFooter && command
}

func (option *agyFormRow) readContinuation(lines []string, cols, limit int, fileEdit bool) {
	label := option.firstLabel
	full := claudeFormFull(lines[option.row], cols)
	var detail []string
	end := option.row + 1
	for row := option.row + 1; row < limit; row++ {
		line := lines[row]
		text := strings.TrimSpace(line)
		if text == "" || claudeFormRule(text) || agyMatchFooterText(agyFooterText(line)) || text == agyYourAnswerHeader ||
			strings.HasPrefix(line, "    >") || agyFormOption.MatchString(line) {
			break
		}
		// The wrapped file choices can start in column zero even when
		// the previous row ends several cells short of the right edge.
		wrapped := full || fileEdit && strings.TrimLeftFunc(line, unicode.IsSpace) == line
		switch {
		case wrapped && len(detail) == 0:
			label = claudeFormJoin(label, text)
		case wrapped:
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
	return agyFooterHasHint(form.footer, "tab Amend")
}

func (form *agyFormRows) isFileEdit() bool {
	if form.footer != agyFileEditFooter ||
		form.question != "Accept this file edit?" && form.question != "Allow creation of this file?" ||
		form.questionHeader || form.hasYourAnswer {
		return false
	}
	return !slices.ContainsFunc(form.options, func(opt agyFormRow) bool {
		return opt.firstLabel == agyWriteInLabel || agyNormalizedOptionText(opt) == agyWriteInLabel
	})
}

func (form *agyFormRows) isQuestion() bool {
	if form.isFileEdit() || form.permHeader || form.hasAmendFooter() || strings.Contains(strings.ToLower(form.footer), "ctrl+g ") {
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
	if form.isFileEdit() {
		return -1, ""
	}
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

const agyConversationApproval = "yes, and always allow in this conversation "

func agyPersistsSettings(opt agyFormRow) bool {
	low := strings.ToLower(agyNormalizedOptionText(opt))
	return strings.Contains(low, "persist to settings") || agyPersistNote.MatchString(low)
}

func agyPermanentChoice(opt agyFormRow) bool {
	text := agyNormalizedOptionText(opt)
	if agyPermissionLike(opt) && agyPersistsSettings(opt) {
		return true
	}
	// Folded without spaces too: a narrow pane breaks these words anywhere, in a
	// word as well. Only the one for this conversation, read unbroken, is not for good.
	squashed := agyFoldWithoutSpace(text)
	return strings.HasPrefix(squashed, "yes,andalwaysallow") && !strings.HasPrefix(strings.ToLower(text), agyConversationApproval) ||
		agySquashedPersist(squashed) || strings.Contains(squashed, "persisttosettings.json")
}

// agyPermissionLikeFolded is agyPermissionLike read without spaces as well, for words
// a narrow pane breaks in the middle.
func agyPermissionLikeFolded(opt agyFormRow) bool {
	squashed := agyFoldWithoutSpace(agyNormalizedOptionText(opt))
	return agyPermissionLike(opt) || strings.HasPrefix(squashed, "yes,andalwaysallow") || agySquashedPersist(squashed)
}

// agySquashedPersist says whether text folded without spaces (agyFoldWithoutSpace)
// carries a "(Persist" note. Folded, agyPersistNote's test for the letter after it
// can't be made, as a word broken across rows reads the same: any "(persist" counts
// but the words "(persistent" and "(persistence".
func agySquashedPersist(squashed string) bool {
	for rest := squashed; ; {
		i := strings.Index(rest, "(persist")
		if i < 0 {
			return false
		}
		rest = rest[i+len("(persist"):]
		if !strings.HasPrefix(rest, "ent") && !strings.HasPrefix(rest, "enc") {
			return true
		}
	}
}

// agyPermissionChoiceSafe says whether a permission prompt's choice may be offered and
// pressed: a refusal, one that allows for this conversation only, or the first, which
// allows once. Any other is not, as one that writes the settings file and so allows for
// good (ADR-0061 §7), or one cut off or not all drawn yet before it says which it is.
// Only how a choice begins tells: the command it names comes after, and its words can
// be any. Nor is the third, whatever it reads: it is the one for good in a command's
// prompt, and a row of a screen drawn half over another can show other words there.
func agyPermissionChoiceSafe(opt agyFormRow) bool {
	if opt.number == agyPersistNumber || agyPersistsSettings(opt) || agyPermanentChoice(opt) {
		return false
	}
	text := agyNormalizedOptionText(opt)
	low := strings.ToLower(text)
	switch {
	case text == agyDenyCancelLabel || strings.HasPrefix(text, "No, and tell Antigravity CLI "):
		return true
	case strings.HasPrefix(low, agyConversationApproval):
		return true
	case opt.number == 1 && strings.HasPrefix(text, "Yes") && !strings.Contains(low, "always"):
		return true
	}
	return false
}

func (form *agyFormRows) hasFileEditChoices(lines []string) bool {
	if len(form.options) != 2 {
		return false
	}
	first, second := form.options[0], form.options[1]
	yes := agyFileEditChoiceText(lines, first, second.row)
	no := agyFileEditChoiceText(lines, second, form.footerRow)
	return yes == "Yes, accept this change" && no == "No, reject this change" ||
		yes == "Yes, allow creation" && no == "No, deny creation"
}

func agyFileEditChoiceText(lines []string, opt agyFormRow, end int) string {
	// firstLabel has the option number removed. Include every following row
	// in its span, even if it looks like the start of another list.
	text := opt.firstLabel + "\n" + strings.Join(lines[opt.row+1:end], "\n")
	return strings.Join(strings.Fields(text), " ")
}

// A narrow pane can split a word between the label and its continuation.
func agyFoldWithoutSpace(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return unicode.ToLower(r)
	}, text)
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
	squashed := agyFoldWithoutSpace(strings.Join(lines, ""))
	if strings.Contains(squashed, "requestingpermissionfor:") || strings.Contains(squashed, "yes,andalwaysallow") ||
		strings.Contains(squashed, "tabamend") || strings.Contains(squashed, "ctrl+gedit/expandcommand") ||
		agySquashedPersist(squashed) {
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
	footer, hasFooter := agyLocateFooter(lines, cols, 0)
	switch footer.text {
	case agyFullDiffFooter:
		if !agyFooterAtBottom(lines, footer) || slices.ContainsFunc(lines, func(line string) bool {
			return agyPromptRule(line, cols)
		}) {
			return false
		}
		return key == "Escape" || key == "Up" || key == "Down"
	case agyFileEditFooter:
		return false
	}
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
	if rows == nil || rows.editing || rows.footerCut {
		return nil
	}
	fileEdit := rows.isFileEdit()
	if fileEdit && !rows.hasFileEditChoices(lines) {
		return nil
	}
	form := &proto.ChatForm{Question: chatFormText(rows.question), Multi: rows.multi}
	if !fileEdit {
		form.Cancel = []string{"Escape"}
	}
	if inputIdx, kind := rows.input(); inputIdx >= 0 {
		opt := rows.options[inputIdx]
		canReach := rows.current >= 0 || kind == proto.ChatFormInputAnswer && !rows.multi && opt.number <= 9
		if canReach {
			form.Input = &proto.ChatFormInput{Kind: kind, Submit: true}
		}
	}
	question := rows.isQuestion()
	for i, opt := range rows.options {
		// Permanent approvals are never offered, whatever the rows read as.
		if i == rows.writeIn || question && agyPermanentChoice(opt) || !fileEdit && !question && !agyPermissionChoiceSafe(opt) {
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
	// The choice being written is the last read: a command denied before has its "No,
	// and always deny" choices after the amended No, below its field.
	read := len(before.options)
	if after != nil && len(after.options) == target+1 {
		read = target + 1
	}
	if after == nil || !after.editing || len(after.options) != read ||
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
	// The field ends at the next choice, as it read before.
	limit := after.footerRow
	if target+1 < len(before.options) {
		limit = agyChoiceRow(screen.lines, opt.row+1, after.footerRow, before.options[target+1])
	}
	switch check.kind {
	case proto.ChatFormInputDeny:
		return check.confirmDeny(screen, opt, limit, text)
	case proto.ChatFormInputAnswer:
		return check.confirmAnswer(screen, opt.row, limit, opt.firstLabel, text)
	}
	return false
}

// agyChoiceRow finds the first row of choice in lines from to limit, by its number and
// first row's label; limit when it is not there.
func agyChoiceRow(lines []string, from, limit int, choice agyFormRow) int {
	for row := from; row < limit; row++ {
		m := agyFormOption.FindStringSubmatch(lines[row])
		if m != nil && m[3] == strconv.Itoa(choice.number) && strings.TrimSpace(m[4]) == choice.firstLabel {
			return row
		}
	}
	return limit
}

func (agyFillCheck) confirmDeny(screen chatFillScreen, opt agyFormRow, limit int, text string) bool {
	if agyNormalizedOptionText(opt) != agyDenyAmendLabel {
		return false
	}
	amendRow := -1
	for row := opt.row + 1; row < limit; row++ {
		if strings.HasPrefix(screen.lines[row], "    >") {
			amendRow = row
			break
		}
		if strings.TrimSpace(screen.lines[row]) == "" {
			return false
		}
	}
	if amendRow < 0 || amendRow >= limit {
		return false
	}
	inputEnd := agyFillInputEnd(screen, amendRow, limit)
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

func (agyFillCheck) confirmAnswer(screen chatFillScreen, optRow, limit int, label, text string) bool {
	if label != agyWriteInLabel {
		return false
	}
	answerHeader := -1
	for row := optRow + 1; row < limit; row++ {
		trimmed := strings.TrimSpace(screen.lines[row])
		if trimmed == "" {
			continue
		}
		if trimmed == agyYourAnswerHeader {
			answerHeader = row
		}
		break
	}
	if answerHeader < 0 || answerHeader+1 >= limit {
		return false
	}
	start := answerHeader + 1
	if !slices.ContainsFunc(screen.reverse[start:limit], func(r chatScreenReverse) bool { return r.present }) {
		return agyFillCursorMatches(screen, start, limit, text)
	}
	inputEnd := agyFillInputEnd(screen, answerHeader+1, limit)
	if inputEnd <= answerHeader+1 {
		return false
	}
	shown := strings.Join(screen.lines[answerHeader+1:inputEnd], "\n")
	return agyFillTextMatches(screen, answerHeader+1, inputEnd, shown, text)
}

// agyFillCursorMatches reads the Write-in... answer by the terminal's own cursor,
// which agy 1.5.18 shows there instead of drawing a reversed cell: on the field's
// first row at its indent while empty, just past the last character once written.
// The field shows the whole answer, or only its last rows once a long one fills it
// down to the blank row above the footer; a paste still arriving shows its start.
func agyFillCursorMatches(screen chatFillScreen, start, limit int, text string) bool {
	if !screen.cursorVisible {
		return false
	}
	end := start
	for row := start; row < limit; row++ {
		if strings.TrimSpace(screen.lines[row]) != "" {
			end = row + 1
		}
	}
	if text == "" {
		return end == start && screen.cursorRow == start && screen.cursorColumn == agyAnswerIndent
	}
	if end == start || screen.cursorRow != end-1 || screen.cursorColumn != tmuxSearchWidth(screen.lines[end-1]) {
		return false
	}
	shown, want := claudeFillCompact(strings.Join(screen.lines[start:end], "\n")), claudeFillCompact(text)
	full := end == limit-1
	return shown != "" && (want == shown || full && strings.HasSuffix(want, shown))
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
	fileEdit := rows.isFileEdit()
	perm := !fileEdit && rows.isPermission()
	header := lines[:rows.options[0].row]
	if fileEdit {
		// A notice below the footer can scroll the category and top rule
		// away while the path and diff of the same prompt stay visible.
		switch {
		case len(header) > 1 && agyPromptRule(header[1], cols) && agyPromptCategory(header[0], cols):
			header = header[2:]
		case len(header) > 0 && agyPromptRule(header[0], cols):
			header = header[1:]
		}
	}
	out := promptHeaderLines(header)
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
