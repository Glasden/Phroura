package helper

import (
	"os"
	"slices"
	"strings"
	"testing"

	"phroura/internal/proto"
)

// promptIDOf is chatPromptID of a whole screen, prompt from first to its last row.
func promptIDOf(t *testing.T, ag *proto.PaneAgent, lines []string, cols, first int, adapter agentAdapter) string {
	t.Helper()
	last := len(lines) - 1
	for last > first && strings.TrimSpace(lines[last]) == "" {
		last--
	}
	return chatPromptID(100, ag, lines, cols, first, last, adapter)
}

func agyPermScreen(command ...string) []string {
	lines := []string{"Command", strings.Repeat("─", 80), "Requesting permission for:"}
	for _, c := range command {
		lines = append(lines, "   "+c)
	}
	return append(lines,
		"Run this command?",
		"> 1. Yes, run command",
		"  2. Yes, and always allow in this conversation for commands that start with 'cat'",
		"  3. Yes, and always allow for commands that start with 'cat' (Persist to settings.json)",
		"  4. No, cancel",
		"",
		"  ↑/↓ Navigate · tab Amend · ctrl+g edit/expand command",
	)
}

// TestChatPromptIDTellsCommandsApartByLeadingSpaces: two commands that differ only in
// the spaces a line starts with do different things, and are two prompts.
func TestChatPromptIDTellsCommandsApartByLeadingSpaces(t *testing.T) {
	ag := &proto.PaneAgent{Kind: proto.AgentAgy, PID: 200, State: proto.StateWaiting, Waiting: proto.AgentWaitingPermission}
	a := agyPermScreen("cat > notes.txt <<'EOF'", "hello", "EOF")
	b := agyPermScreen("cat > notes.txt <<'EOF'", " hello", "EOF")
	if promptIDOf(t, ag, a, 80, 0, agyAgent{}) == promptIDOf(t, ag, b, 80, 0, agyAgent{}) {
		t.Fatal("commands differing in leading spaces share an id")
	}
	// Nor in the blank or ruled lines inside them.
	for _, body := range [][]string{
		{"cat > notes.txt <<'EOF'", "hello", "", "EOF"},
		{"cat > notes.txt <<'EOF'", "hello", "───", "EOF"},
	} {
		c := agyPermScreen(body...)
		if promptIDOf(t, ag, a, 80, 0, agyAgent{}) == promptIDOf(t, ag, c, 80, 0, agyAgent{}) {
			t.Fatalf("commands differing in %q share an id", body[2])
		}
	}
	// So too where no adapter tells the prompt's parts.
	plain := func(body ...string) []string {
		return append([]string{"Allow this?"}, append(body, "> 1. Yes", "  2. No")...)
	}
	other := &proto.PaneAgent{Kind: proto.AgentCodex, PID: 200, State: proto.StateWaiting, Waiting: proto.AgentWaitingPermission}
	x, y := plain("  echo a", "  echo b"), plain("  echo a", "", "  echo b")
	if chatPromptID(100, other, x, 80, 0, len(x)-1, nil) == chatPromptID(100, other, y, 80, 0, len(y)-1, nil) {
		t.Fatal("unrecognized prompts differing in a blank line share an id")
	}
	// Every row as drawn, the cursor's mark too: on rows alone no mark tells the cursor
	// from a row like a choice in what is asked (a command quoting a list, a choice's
	// numbered details, a heading numbered as choices are), so a mark anywhere is text.
	for _, pair := range [][2][]string{
		{{"Allow this?", "cat <<'EOF'", "> 1. item", "   EOF"}, {"Allow this?", "cat <<'EOF'", "  1. item", "   EOF"}},
		{{"Allow this?", "cat <<'EOF'", "> 1. item", "2. second", "   EOF"}, {"Allow this?", "cat <<'EOF'", "  1. item", "2. second", "   EOF"}},
		{
			{"Pick a setup", "> 1. Quick", "  2. Manual", "     Storage:", "     1. Pick a disk", "     2. Set a size", "     Delivery:", "     > 1. Pick a region", "       2. Set a quota", "", "Enter to select · Esc to cancel"},
			{"Pick a setup", "> 1. Quick", "  2. Manual", "     Storage:", "     1. Pick a disk", "     2. Set a size", "     Delivery:", "       1. Pick a region", "       2. Set a quota", "", "Enter to select · Esc to cancel"},
		},
	} {
		if chatPromptID(100, other, pair[0], 80, 0, len(pair[0])-1, nil) == chatPromptID(100, other, pair[1], 80, 0, len(pair[1])-1, nil) {
			t.Fatalf("a mark in what is asked read as the cursor: %q", pair[0])
		}
	}
	for _, quoted := range []string{"> quoted", ">3.14", "> 1. item"} {
		x, y = plain("cat <<'EOF'", quoted, "EOF"), plain("cat <<'EOF'", " "+quoted[1:], "EOF")
		if chatPromptID(100, other, x, 80, 0, len(x)-1, nil) == chatPromptID(100, other, y, 80, 0, len(y)-1, nil) {
			t.Fatalf("a command's %q read as the cursor", quoted)
		}
	}
	// Nor what reads as a hint is passed by: no adapter told it is one.
	hinted := func(next string) []string {
		return []string{"Allow this?", "  enter Submit", next, "> 1. Yes", "  2. No"}
	}
	if chatPromptID(100, other, hinted("touch a"), 80, 0, 4, nil) == chatPromptID(100, other, hinted("touch b"), 80, 0, 4, nil) {
		t.Fatal("rows under a hint-like row left out of an unrecognized prompt's id")
	}
	footed := func(hint string) []string {
		return []string{"Question 1/1: Pick", "  [ ] Apple", "  [ ] Banana", "", "  ↑/↓ Navigate · " + hint}
	}
	if chatPromptID(100, other, footed("space Toggle"), 80, 0, 4, nil) == chatPromptID(100, other, footed("enter Select"), 80, 0, 4, nil) {
		t.Fatal("an unrecognized prompt's footer left out of its id")
	}
	// So the cursor moving on such a prompt makes it another, armed anew.
	cursorMoved := plain("echo a")
	cursorMoved[len(cursorMoved)-2], cursorMoved[len(cursorMoved)-1] = "  1. Yes", "> 2. No"
	if chatPromptID(100, other, plain("echo a"), 80, 0, 3, nil) == chatPromptID(100, other, cursorMoved, 80, 0, 3, nil) {
		t.Fatal("the cursor moving kept an unrecognized prompt's id")
	}
	// Where the adapter tells the prompt's parts, the cursor moving keeps it.
	moved := slices.Clone(a)
	for i, l := range moved {
		switch {
		case strings.HasPrefix(l, "> 1."):
			moved[i] = "  1." + l[4:]
		case strings.HasPrefix(l, "  2."):
			moved[i] = "> 2." + l[4:]
		}
	}
	if promptIDOf(t, ag, a, 80, 0, agyAgent{}) != promptIDOf(t, ag, moved, 80, 0, agyAgent{}) {
		t.Fatal("moving the cursor changed the id")
	}
}

// TestAgyPromptEndFullyDrawn: the box ends at its footer, the hints under the
// choices, the lowest such rows: not at a row of the command like them above, nor past a
// status bar of the user's under it, numbered or not.
func TestAgyPromptEndFullyDrawn(t *testing.T) {
	box := func(next string) []string {
		return []string{"Command", strings.Repeat("─", 120), "Requesting permission for:", "   cat <<'EOF'", "  enter Submit", "   " + next, "   EOF", "Run this command?", "> 1. Yes, run command", "  2. No, cancel", "", "  ↑/↓ Navigate · enter Select", ""}
	}
	lines := box("touch a")
	if end := (agyAgent{}).LocatePromptEnd(lines, 120, 0); end != len(lines)-2 {
		t.Fatalf("end = %d, want %d", end, len(lines)-2)
	}
	ag := &proto.PaneAgent{Kind: proto.AgentAgy, PID: 200, State: proto.StateWaiting, Waiting: proto.AgentWaitingPermission}
	if promptIDOf(t, ag, lines, 120, 0, agyAgent{}) == promptIDOf(t, ag, box("touch b"), 120, 0, agyAgent{}) {
		t.Fatal("commands differing below a hint-like row share an id")
	}
	for _, bar := range []string{"1. build OK", "  1. build OK", "build 1"} {
		perm := append(agyPermScreen("ls"), bar)
		if end := (agyAgent{}).LocatePromptEnd(perm, 80, 0); end != len(perm)-2 {
			t.Fatalf("end over the status bar %q = %d, want %d", bar, end, len(perm)-2)
		}
		if form := (agyAgent{}).ChatPromptForm(perm, 80); form == nil {
			t.Fatalf("no form over the status bar %q", bar)
		}
	}
	// A pane so short the one choice it shows is its top row.
	short := []string{"> 1. Apple", "  ↑/↓ Navigate · enter Select · esc Skip", "build 1", ""}
	if end := (agyAgent{}).LocatePromptEnd(short, 80, 0); end != 1 {
		t.Fatalf("end in a short pane = %d, want 1", end)
	}
}

// TestAgyPermissionChoicesNotAllDrawn: a choice cut off before it says how long it
// allows is neither offered nor pressed (ADR-0061 §7).
func TestAgyPermissionChoicesNotAllDrawn(t *testing.T) {
	for _, cut := range []string{"  3. Yes, and", "  3. Yes,", "  3. Yes, and always allow for commands"} {
		lines := agyPermScreen("touch secret")
		for i, l := range lines {
			if strings.HasPrefix(l, "  3.") {
				lines[i] = cut
			}
		}
		form := (agyAgent{}).ChatPromptForm(lines, 80)
		if form == nil {
			t.Fatalf("%q: no form", cut)
		}
		var keys [][]string
		for _, o := range form.Options {
			keys = append(keys, o.Keys)
		}
		if !slices.EqualFunc(keys, [][]string{{"1"}, {"2"}, {"4"}}, slices.Equal[[]string]) {
			t.Fatalf("%q: keys %v", cut, keys)
		}
		if (agyAgent{}).AllowPromptKeys(lines, 80, []string{"3"}) {
			t.Fatalf("%q: key 3 allowed", cut)
		}
	}
	// One cut before it says it is for this conversation only is left out too.
	lines := agyPermScreen("touch secret")
	lines[slices.IndexFunc(lines, func(l string) bool { return strings.HasPrefix(l, "  2.") })] = "  2. Yes, and always allow in this"
	if (agyAgent{}).AllowPromptKeys(lines, 80, []string{"2"}) {
		t.Fatal("key 2 allowed before it says it is for this conversation")
	}
	// The command's words are not what the choice is: one for good whose command
	// reads "in this conversation", its note not yet drawn, is left out.
	named := agyPermScreen("echo in this conversation")
	for i, l := range named {
		if strings.HasPrefix(l, "  2.") {
			named[i] = "  2. Yes, and always allow in this conversation for commands that start with 'echo in this conversation'"
		}
		if strings.HasPrefix(l, "  3.") {
			named[i] = "  3. Yes, and always allow for commands that start with 'echo in this conversation' (Persist"
		}
	}
	if form := (agyAgent{}).ChatPromptForm(named, 200); form == nil || len(form.Options) != 3 {
		t.Fatalf("form %+v", form)
	}
	if (agyAgent{}).AllowPromptKeys(named, 200, []string{"3"}) {
		t.Fatal("key 3 allowed for a command naming this conversation")
	}
	if !(agyAgent{}).AllowPromptKeys(named, 200, []string{"2"}) {
		t.Fatal("key 2 refused")
	}

	// A permission's top drawn over the rest of the question before it: its numbers are
	// the question's, not the permission's, whose 3 allows for good.
	mixed := agyPermScreen("touch secret")
	at := slices.IndexFunc(mixed, func(l string) bool { return strings.HasPrefix(l, "  3.") })
	mixed = append(mixed[:at], "  3. No", "  4. Write-in...", "", "  ↑/↓ Navigate · enter Select · esc Skip")
	if form := (agyAgent{}).ChatPromptForm(mixed, 80); form != nil {
		t.Fatalf("a form for two prompts' rows: %+v", form)
	}
	for _, key := range []string{"3", "Enter", "1"} {
		if (agyAgent{}).AllowPromptKeys(mixed, 80, []string{key}) {
			t.Fatalf("key %s allowed on two prompts' rows", key)
		}
	}
	// Nor a refusal drawn on the third row as the box is redrawn: the third is the one
	// for good.
	shifted := agyPermScreen("touch secret")
	at3 := slices.IndexFunc(shifted, func(l string) bool { return strings.HasPrefix(l, "  3.") })
	shifted[at3], shifted[at3+1] = "  3. No, cancel", ""
	if form := (agyAgent{}).ChatPromptForm(shifted, 80); form != nil {
		for _, o := range form.Options {
			if slices.Equal(o.Keys, []string{"3"}) {
				t.Fatalf("key 3 offered: %+v", form)
			}
		}
		if form.Input != nil {
			t.Fatalf("a refusal to write offered on the third: %+v", form.Input)
		}
	}
	if (agyAgent{}).AllowPromptKeys(shifted, 80, []string{"3"}) {
		t.Fatal("key 3 allowed under a refusal's words")
	}
	cursor := slices.Clone(shifted)
	cursor[at3-2], cursor[at3] = "  1. Yes, run command", "> 3. No, cancel"
	if (agyAgent{}).AllowPromptKeys(cursor, 80, []string{"Enter"}) {
		t.Fatal("Enter allowed on the third")
	}

	// A permission's rows between a question's header and footer, still on screen: the
	// one for good is not offered, though the rows read as a question.
	over := []string{"Question", strings.Repeat("─", 80), "Question 1/1: Which fruit?", "Run this command?"}
	for _, l := range agyPermScreen("touch secret") {
		if agyFormOption.MatchString(l) {
			over = append(over, l)
		}
	}
	over = append(over, "", "  ↑/↓ Navigate · enter Select · esc Skip")
	if form := (agyAgent{}).ChatPromptForm(over, 80); form != nil {
		for _, o := range form.Options {
			if strings.Contains(o.Label, "Persist") || slices.Equal(o.Keys, []string{"3"}) {
				t.Fatalf("the one for good offered: %+v", form)
			}
		}
	}
	for _, key := range []string{"3", "1", "Enter"} {
		if (agyAgent{}).AllowPromptKeys(over, 80, []string{key}) {
			t.Fatalf("key %s allowed on a permission's rows under a question's", key)
		}
	}

	// Nor in a pane so narrow that the permission's hints break in their words.
	narrow := []string{"Question", strings.Repeat("─", 23), "Question 1/1: Pick", "> 1. Apple", "  2. Banana", "", "  ↑/↓ Navigate · tab Am", "end · ctrl+g Edit/Expa", "nd Command"}
	for _, key := range []string{"3", "1", "Enter"} {
		if (agyAgent{}).AllowPromptKeys(narrow, 23, []string{key}) && (agyAgent{}).ChatPromptForm(narrow, 23) == nil {
			t.Fatalf("key %s allowed without a form under a permission's broken hints", key)
		}
	}
	// And no digit at all where there is no form, as a question's open Write-in...
	focus := []string{"Question", strings.Repeat("─", 80), "Question 1/1: Which fruit?", "  1. Apple", "  2. Banana", "> 3. Write-in...", "    Your answer:", "", "  enter Submit · esc Back"}
	if (agyAgent{}).ChatPromptForm(focus, 80) != nil {
		t.Fatal("fixture has a form")
	}
	if (agyAgent{}).AllowPromptKeys(focus, 80, []string{"1"}) || !(agyAgent{}).AllowPromptKeys(focus, 80, []string{"Escape"}) {
		t.Fatal("keys without a form")
	}

	// A question's own "No" is not a permission's refusal.
	no := agyPermScreen("touch secret")
	no[slices.IndexFunc(no, func(l string) bool { return strings.HasPrefix(l, "  4.") })] = "  4. No"
	if (agyAgent{}).AllowPromptKeys(no, 80, []string{"4"}) {
		t.Fatal("a bare No taken for the refusal")
	}
	if !(agyAgent{}).AllowPromptKeys(lines, 80, []string{"1"}) || !(agyAgent{}).AllowPromptKeys(lines, 80, []string{"4"}) {
		t.Fatal("once and cancel refused")
	}
}

// TestAgyFooterCutAtTheEdge: agy 1.5.14 draws its prompt footer on one row and cuts
// what does not fit at the pane's edge (screens of real agy at 60, 44, 30 and 24
// columns). The box ends at that row, never at the status bar under it; a cut footer
// gives no form, as it may have lost the hint telling single from multiple choices, and
// a permission's third stays out of reach.
func TestAgyFooterCutAtTheEdge(t *testing.T) {
	screens := []struct {
		name string
		cols int
		cut  bool
		rows []string
	}{
		{"permission 60", 60, false, []string{
			"Command",
			"────────────────────────────────────────────────────────────",
			"",
			"Requesting permission for:",
			"   touch probe.txt",
			"",
			"Run this command?",
			"> 1. Yes, run command",
			"  2. Yes, and always allow in this conversation for commands",
			"that start with 'touch'",
			"  3. Yes, and always allow for commands that start with",
			"'touch' (Persist to settings.json)",
			"  4. No, cancel",
			"",
			"  ↑/↓ Navigate · tab Amend · ctrl+g edit/expand command",
			"esc to cancel            accept-edits · Gemini 4 Neon · high",
		}},
		{"permission 44", 44, true, []string{
			"Command",
			"────────────────────────────────────────────",
			"",
			"Requesting permission for:",
			"   touch probe.txt",
			"",
			"Run this command?",
			"> 1. Yes, run command",
			"  2. Yes, and always allow in this",
			"conversation for commands that start with",
			"'touch'",
			"  3. Yes, and always allow for commands that",
			"start with 'touch' (Persist to",
			"settings.json)",
			"  4. No, cancel",
			"",
			"  ↑/↓ Navigate · tab Amend · ctrl+g edit/exp",
			"esc to cancel",
		}},
		{"permission 30", 30, true, []string{
			"Command",
			"──────────────────────────────",
			"",
			"Requesting permissio",
			"n",
			"for:",
			"   touch probe.txt",
			"",
			"Run this command?",
			"> 1. Yes, run command",
			"  2. Yes, and always allow in",
			"this conversation for",
			"commands that start with",
			"'touch'",
			"  3. Yes, and always allow for",
			"commands that start with",
			"'touch' (Persist to",
			"settings.json)",
			"  4. No, cancel",
			"",
			"  ↑/↓ Navigate · tab Amend · c",
			"esc to cancel",
		}},
		{"permission 24", 24, true, []string{
			"Command",
			"────────────────────────",
			"",
			"Requesting",
			"permission for:",
			"   touch probe.txt",
			"",
			"Run this command?",
			"> 1. Yes, run command",
			"  2. Yes, and always",
			"allow in this",
			"conversation for",
			"commands that start",
			"with 'touch'",
			"  3. Yes, and always",
			"allow for commands",
			"that start with",
			"'touch' (Persist to",
			"settings.json)",
			"  4. No, cancel",
			"",
			"  ↑/↓ Navigate · tab Ame",
			"esc to cancel",
		}},
		{"question 60", 60, false, []string{
			"Question",
			"────────────────────────────────────────────────────────────",
			"",
			"Question 1/1: Pick features",
			"",
			"> 1. [ ] Auth",
			"  2. [ ] Search",
			"  3. Write-in...",
			"",
			"  ↑/↓ Navigate · space Toggle · enter Submit · esc Skip",
			"esc to cancel            accept-edits · Gemini 4 Neon · high",
		}},
		{"question 30", 30, true, []string{
			"Question",
			"──────────────────────────────",
			"",
			"Question 1/1: Pick features",
			"",
			"> 1. [ ] Auth",
			"  2. [ ] Search",
			"  3. Write-in...",
			"",
			"  ↑/↓ Navigate · space Toggle",
			"esc to cancel",
		}},
		{"question 24", 24, true, []string{
			"Question",
			"────────────────────────",
			"",
			"Question 1/1: Pick",
			"features",
			"",
			"> 1. [ ] Auth",
			"  2. [ ] Search",
			"  3. Write-in...",
			"",
			"  ↑/↓ Navigate · space T",
			"esc to cancel",
		}},
	}
	for _, s := range screens {
		footer := len(s.rows) - 2
		if end := (agyAgent{}).LocatePromptEnd(s.rows, s.cols, 0); end != footer {
			t.Errorf("%s: LocatePromptEnd = %d, want %d", s.name, end, footer)
		}
		form := (agyAgent{}).ChatPromptForm(s.rows[:footer+1], s.cols)
		if s.cut != (form == nil) {
			t.Errorf("%s: form = %+v", s.name, form)
		}
		if strings.HasPrefix(s.name, "question") && form != nil && !form.Multi {
			t.Errorf("%s: a multiple choice read as single", s.name)
		}
		if (agyAgent{}).AllowPromptKeys(s.rows, s.cols, []string{"3"}) && strings.HasPrefix(s.name, "permission") {
			t.Errorf("%s: 3 allowed on a permission", s.name)
		}
	}
	// Cut, the footer's own words tell a single choice from a multiple one, in the id.
	q24 := screens[6].rows
	single := slices.Clone(q24)
	single[len(single)-2] = "  ↑/↓ Navigate · enter S"
	ag := &proto.PaneAgent{Kind: proto.AgentAgy, PID: 200, State: proto.StateWaiting, Waiting: proto.AgentWaitingQuestion}
	if promptIDOf(t, ag, q24[:len(q24)-1], 24, 0, agyAgent{}) == promptIDOf(t, ag, single[:len(single)-1], 24, 0, agyAgent{}) {
		t.Error("a cut single choice and a cut multiple one share an id")
	}
	// A Write-in... edited under a cut footer keeps its id as words go in.
	for _, indent := range []string{"    ", "  "} {
		editing := func(typed string) []string {
			return []string{"Question", strings.Repeat("─", 24), "", "Question 1/1: Pick", "features", "", "  1. [ ] Auth", "  2. [ ] Search", "> 3. Write-in...", "    Your answer:", indent + typed, "", "  enter Submit · esc Bac"}
		}
		if id := promptIDOf(t, ag, editing(""), 24, 0, agyAgent{}); id != promptIDOf(t, ag, editing("1. A"), 24, 0, agyAgent{}) || id != promptIDOf(t, ag, editing("1. AB"), 24, 0, agyAgent{}) {
			t.Errorf("typing in a Write-in... under a cut footer changed the id (input %d columns in)", len(indent))
		}
	}
	// One hint left and the "·" after it, its header scrolled off: still the footer.
	narrow := []string{"> 1. [ ] Auth", "  2. [ ] Search", "  3. Write-in...", "", "  ↑/↓ Navigate ·", "esc to cancel"}
	if first, open := (agyAgent{}).LocateStatePrompt(narrow, 17, proto.StateWaiting); !open || first != 0 {
		t.Errorf("17 columns: LocateStatePrompt = %d, %v", first, open)
	}
	if end := (agyAgent{}).LocatePromptEnd(narrow, 17, 0); end != 4 {
		t.Errorf("17 columns: LocatePromptEnd = %d, want 4", end)
	}
	// A status bar under a single choice's footer reading like hints is not more of it.
	for _, bar := range []string{"· space Toggle", "  · space Toggle", "  space Toggle"} {
		single := []string{"Question", strings.Repeat("─", 120), "Question 1/1: Pick", "> 1. [ ] Apple", "  2. [x] Banana", "  3. Write-in...", "", "  ↑/↓ Navigate · enter Select · esc Skip", bar}
		if end := (agyAgent{}).LocatePromptEnd(single, 120, 0); end != 7 {
			t.Errorf("status bar %q: LocatePromptEnd = %d, want 7", bar, end)
		}
		if form := (agyAgent{}).ChatPromptForm(single[:8], 120); form == nil || form.Multi {
			t.Errorf("status bar %q: form = %+v", bar, form)
		}
	}
}

// TestAgyBracketedSingleChoiceWriteIn: a single choice whose words start with "[ ]"
// stays one when Write-in... opens, whose footer does not tell: the same id, and the
// fill's check reads the page as it was.
func TestAgyBracketedSingleChoiceWriteIn(t *testing.T) {
	const cols = 80
	page := []string{
		"Question",
		strings.Repeat("─", cols),
		"Question 1/1: Which marker style?",
		"  1. [ ] Unchecked",
		"  2. [x] Checked",
		"> 3. Write-in...",
		"",
		"  ↑/↓ Navigate · enter Select · esc Skip",
	}
	open := []string{
		"Question",
		strings.Repeat("─", cols),
		"Question 1/1: Which marker style?",
		"  1. [ ] Unchecked",
		"  2. [x] Checked",
		"> 3. Write-in...",
		"    Your answer:",
		"    dotted",
		"",
		"  enter Submit · esc Back",
	}
	ag := &proto.PaneAgent{Kind: proto.AgentAgy, PID: 200, State: proto.StateWaiting, Waiting: proto.AgentWaitingQuestion}
	// Its "[x]" is its text: another question differing only there is another prompt.
	other := slices.Clone(page)
	other[4] = "  2. [ ] Checked"
	if promptIDOf(t, ag, page, cols, 0, agyAgent{}) == promptIDOf(t, ag, other, cols, 0, agyAgent{}) {
		t.Fatal("single choices differing in their own [x] share an id")
	}
	// Nor is a multiple choice of the same words: a digit ticks the one, answers the other.
	multi := slices.Clone(page)
	multi[3], multi[4] = "  1. [ ] Unchecked", "  2. [ ] Checked"
	multi[len(multi)-1] = "  ↑/↓ Navigate · space Toggle · enter Submit · esc Skip"
	single := slices.Clone(other)
	single[3] = "  1. [ ] Unchecked"
	if parseAgyForm(multi, cols) == nil || !parseAgyForm(multi, cols).multi {
		t.Fatal("fixture is not a multiple choice")
	}
	if promptIDOf(t, ag, multi, cols, 0, agyAgent{}) == promptIDOf(t, ag, single, cols, 0, agyAgent{}) {
		t.Fatal("a multiple and a single choice of the same words share an id")
	}
	// A question asking "Run this command?" in its own words is a question.
	asks := slices.Clone(page)
	asks = append(asks[:3], append([]string{"Run this command?"}, asks[3:]...)...)
	if form := (agyAgent{}).ChatPromptForm(asks, cols); form == nil || len(form.Options) != 2 || form.Input == nil {
		t.Fatalf("a question whose text reads like a permission: %+v", form)
	}
	// Its answers' words are its own: "(persistent storage)" is no permission's note,
	// nor "Persist to settings.json" once its Write-in... opens.
	persistent := slices.Clone(page)
	persistent[3] = "  1. SQLite (persistent storage)"
	if form := (agyAgent{}).ChatPromptForm(persistent, cols); form == nil || len(form.Options) != 2 {
		t.Fatalf("a question with a (persistent ...) answer: %+v", form)
	}
	persistOpen := slices.Clone(open)
	persistOpen[3] = "  1. Persist to settings.json"
	if !(agyAgent{}).AllowPromptKeys(persistOpen, cols, []string{"Enter"}) {
		t.Fatal("Enter refused in the Write-in... of a question answering Persist to settings.json")
	}
	if !(agyAgent{}).AllowPromptKeys(persistOpen[3:], cols, []string{"Enter"}) {
		t.Fatal("Enter refused once the question's header scrolled off")
	}
	asksOpen := slices.Clone(open)
	asksOpen = append(asksOpen[:3], append([]string{"Run this command?"}, asksOpen[3:]...)...)
	if !(agyAgent{}).AllowPromptKeys(asksOpen, cols, []string{"Enter"}) {
		t.Fatal("Enter refused in the Write-in... of a question whose text reads like a permission")
	}

	before := parseAgyForm(page, cols)
	if before == nil || before.multi {
		t.Fatalf("page %+v", before)
	}
	after := parseAgyFormAs(open, cols, &before.multi)
	if after == nil || after.multi || !after.editing || after.options[0].label != "[ ] Unchecked" {
		t.Fatalf("open page read with the hint: %+v", after)
	}
}

// TestClaudePromptIDWithinOneBox: what Claude redraws inside one box keeps its id: the
// search of /resume finding numbered titles, and a question's tab ticked as its input
// is filled.
func TestClaudePromptIDWithinOneBox(t *testing.T) {
	data, err := os.ReadFile("testdata/chat/prompt/self-state/resume-100x30-waiting-open-18-29.txt")
	if err != nil {
		t.Fatal(err)
	}
	screen := strings.TrimSuffix(string(data), "\n")
	found := strings.Replace(screen, "    No conversations found in this project.", "  1. authentication changes", 1)
	typed := strings.Replace(found, "Search…", "auth   ", 1)
	if found == screen || typed == found {
		t.Fatal("fixture text not found")
	}
	dialog := &proto.PaneAgent{Kind: proto.AgentClaude, PID: 200, State: proto.StateWaiting, Waiting: proto.AgentWaitingDialog}
	a, b := strings.Split(found, "\n"), strings.Split(typed, "\n")
	if chatPromptID(100, dialog, a, 100, 18, 29, claudeAgent{}) != chatPromptID(100, dialog, b, 100, 18, 29, claudeAgent{}) {
		t.Fatal("typing in /resume with numbered results changed the id")
	}

	question := &proto.PaneAgent{Kind: proto.AgentClaude, PID: 200, State: proto.StateWaiting, Waiting: proto.AgentWaitingQuestion}
	idOf := func(name string) string {
		raw, err := os.ReadFile("testdata/chat/prompt/fill/" + name + ".ansi")
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
		_, plain := parseChatScreen(lines)
		last := len(plain) - 1
		for last >= 0 && strings.TrimSpace(plain[last]) == "" {
			last--
		}
		first, open := (claudeAgent{}).LocatePrompt(plain[:last+1], 100)
		if !open {
			t.Fatalf("%s: no prompt", name)
		}
		return chatPromptID(100, question, lines, 100, first, last, claudeAgent{})
	}
	if idOf("m-focus") != idOf("m-typed") {
		t.Fatal("filling a question's input changed the id")
	}

	// A mark like a tab's in a command is the command's.
	bash := func(cmd ...string) []string {
		lines := []string{strings.Repeat("─", 80), " Bash command", ""}
		for _, c := range cmd {
			lines = append(lines, "   "+c)
		}
		return append(lines,
			"   Print a mark",
			"",
			" Do you want to proceed?",
			" ❯ 1. Yes",
			"   2. No",
			"",
			" Esc to cancel · Tab to amend",
		)
	}
	perm := &proto.PaneAgent{Kind: proto.AgentClaude, PID: 200, State: proto.StateWaiting, Waiting: proto.AgentWaitingPermission}
	x, y := bash("echo ☒"), bash("echo ☐")
	if a, b := bash("cat <<'EOF'", "← ☒ →", "EOF"), bash("cat <<'EOF'", "← ☐ →", "EOF"); chatPromptID(100, perm, a, 80, 0, len(a)-1, claudeAgent{}) == chatPromptID(100, perm, b, 80, 0, len(b)-1, claudeAgent{}) {
		t.Fatal("a command's line like a tab row read as one")
	}
	if (claudeAgent{}).ChatPromptForm(x, 80) == nil {
		t.Fatal("fixture has no form")
	}
	if chatPromptID(100, perm, x, 80, 0, len(x)-1, claudeAgent{}) == chatPromptID(100, perm, y, 80, 0, len(y)-1, claudeAgent{}) {
		t.Fatal("commands differing in a box mark share an id")
	}
}
