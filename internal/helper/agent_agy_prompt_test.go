package helper

import (
	"encoding/json"
	"os"
	"path"
	"slices"
	"strings"
	"testing"

	"phroura/internal/proto"
)

type agyPromptFixture struct {
	Name                         string
	Cols, Rows, CursorX, CursorY int
	CursorVisible                bool
	BracketPaste                 int
}

func agyPromptFixtures(t *testing.T) []agyPromptFixture {
	t.Helper()
	data, err := os.ReadFile("testdata/agy/prompts/prompts.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixtures []agyPromptFixture
	if err := json.Unmarshal(data, &fixtures); err != nil {
		t.Fatal(err)
	}
	return fixtures
}

func agyPromptRaw(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(path.Join("testdata/agy/prompts", name+".ansi"))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestAgyPromptFixtures(t *testing.T) {
	type wantPrompt struct {
		state, waiting string
		open           bool
		first, last    int
		hasForm, multi bool
		options        int
		inputKind      string
	}
	wants := map[string]wantPrompt{
		"perm-open":          {proto.StateWaiting, proto.AgentWaitingPermission, true, 12, 24, true, false, 3, proto.ChatFormInputDeny},
		"perm-tab-yes":       {proto.StateWaiting, proto.AgentWaitingPermission, true, 12, 25, false, false, 0, ""},
		"perm-no":            {proto.StateWaiting, proto.AgentWaitingPermission, true, 17, 29, true, false, 3, proto.ChatFormInputDeny},
		"perm-tab-no":        {proto.StateWaiting, proto.AgentWaitingPermission, true, 17, 30, false, false, 0, ""},
		"perm-tab-filled":    {proto.StateWaiting, proto.AgentWaitingPermission, true, 17, 30, false, false, 0, ""},
		"idle-after-perm":    {proto.StateIdle, "", false, 0, 28, false, false, 0, ""},
		"q-single-open":      {proto.StateWaiting, proto.AgentWaitingQuestion, true, 29, 38, true, false, 2, proto.ChatFormInputAnswer},
		"q-single-focus":     {proto.StateWaiting, proto.AgentWaitingQuestion, true, 24, 38, false, false, 0, ""},
		"q-single-filled":    {proto.StateWaiting, proto.AgentWaitingQuestion, true, 24, 38, false, false, 0, ""},
		"q-multi-open":       {proto.StateWaiting, proto.AgentWaitingQuestion, true, 29, 38, true, true, 2, proto.ChatFormInputAnswer},
		"q-multi-ticked":     {proto.StateWaiting, proto.AgentWaitingQuestion, true, 29, 38, true, true, 2, proto.ChatFormInputAnswer},
		"q-multi-on-writein": {proto.StateWaiting, proto.AgentWaitingQuestion, true, 29, 38, true, true, 2, proto.ChatFormInputAnswer},
		"q-multi-focus":      {proto.StateWaiting, proto.AgentWaitingQuestion, true, 24, 38, false, false, 0, ""},
		"q-multi-filled":     {proto.StateWaiting, proto.AgentWaitingQuestion, true, 24, 38, false, false, 0, ""},
		"q-multi-q2":         {proto.StateWaiting, proto.AgentWaitingQuestion, true, 29, 38, true, false, 2, proto.ChatFormInputAnswer},
		"untrusted-dialog":   {"", "", false, 0, 12, false, false, 0, ""},
		"running-empty":      {proto.StateRunning, "", false, 0, 14, false, false, 0, ""},
		"running-draft":      {proto.StateRunning, "", false, 0, 29, false, false, 0, ""},
	}
	fixtures := agyPromptFixtures(t)
	if len(fixtures) != len(wants) {
		t.Fatalf("got %d fixtures, want %d", len(fixtures), len(wants))
	}
	adapter := agyAgent{}
	for _, f := range fixtures {
		t.Run(f.Name, func(t *testing.T) {
			want, ok := wants[f.Name]
			if !ok {
				t.Fatalf("missing expectation for %s", f.Name)
			}
			raw := agyPromptRaw(t, f.Name)
			ansiLines := strings.Split(strings.TrimSuffix(raw, "\n"), "\n")
			if len(ansiLines) != f.Rows {
				t.Fatalf("got %d rows, want %d", len(ansiLines), f.Rows)
			}
			styled, plain := parseChatScreen(ansiLines)
			state, waiting := adapter.ReadScreenState(plain, f.Cols, f.CursorX, f.CursorY, f.CursorVisible)
			if state != want.state || waiting != want.waiting {
				t.Fatalf("state/waiting = %q/%q, want %q/%q", state, waiting, want.state, want.waiting)
			}
			last := -1
			for i, line := range plain {
				if strings.TrimSpace(line) != "" {
					last = i
				}
			}
			var first int
			var open bool
			if state != "" {
				first, open = adapter.LocateStatePrompt(plain[:last+1], f.Cols, state)
			} else {
				first, open = adapter.LocatePrompt(plain[:last+1], f.Cols)
			}
			if open {
				if end := adapter.LocatePromptEnd(plain[:last+1], f.Cols, first); end >= first && end <= last {
					last = end
				}
			}
			if open != want.open || first != want.first || last != want.last {
				t.Fatalf("open/first/last = %v/%d/%d, want %v/%d/%d", open, first, last, want.open, want.first, want.last)
			}
			if !open {
				return
			}
			res := proto.ChatPromptResult{Open: true, First: &first, Last: last, Cols: f.Cols, Rows: f.Rows}
			screen := makeChatScreen("%1", 100, res, styled, plain, adapter)
			if err := screen.Validate(); err != nil {
				t.Fatalf("invalid screen: %v", err)
			}
			for _, line := range plain[first : last+1] {
				if strings.Contains(line, "Gemini 3.8 Flash") {
					t.Fatalf("status bar leaked into prompt slice: %q", line)
				}
			}
			if (screen.Form != nil) != want.hasForm {
				t.Fatalf("form present = %v, want %v (%+v)", screen.Form != nil, want.hasForm, screen.Form)
			}
			if screen.Form == nil {
				return
			}
			if screen.Form.Multi != want.multi || len(screen.Form.Options) != want.options {
				t.Fatalf("multi=%v options=%d, want multi=%v options=%d", screen.Form.Multi, len(screen.Form.Options), want.multi, want.options)
			}
			if !slices.Equal(screen.Form.Cancel, []string{"Escape"}) {
				t.Fatalf("cancel = %v", screen.Form.Cancel)
			}
			wantNext := []string{"Enter"}
			if f.Name == "q-multi-on-writein" {
				wantNext = []string{"Up", "Enter"}
			}
			if want.multi && !slices.Equal(screen.Form.Next, wantNext) || !want.multi && screen.Form.Next != nil {
				t.Fatalf("next = %v, want %v", screen.Form.Next, wantNext)
			}
			if want.inputKind == "" {
				if screen.Form.Input != nil {
					t.Fatalf("unexpected input %+v", screen.Form.Input)
				}
			} else if screen.Form.Input == nil || screen.Form.Input.Kind != want.inputKind || !screen.Form.Input.Submit {
				t.Fatalf("input = %+v, want kind=%q submit=true", screen.Form.Input, want.inputKind)
			}
			for _, opt := range screen.Form.Options {
				if strings.Contains(strings.ToLower(opt.Label+"\n"+opt.Detail), "persist to settings") {
					t.Fatalf("settings persistence option exposed: %+v", opt)
				}
			}
		})
	}
}

func TestAgyPermissionStatusBarDoesNotChangeTokenAndKeepsScreenNumbers(t *testing.T) {
	raw := agyPromptRaw(t, "perm-open")
	ansiLines := strings.Split(strings.TrimSuffix(raw, "\n"), "\n")
	styledA, plainA := parseChatScreen(ansiLines)
	adapter := agyAgent{}
	first, open := adapter.LocatePrompt(plainA[:26], 120)
	if !open {
		t.Fatal("perm-open not located")
	}
	end := adapter.LocatePromptEnd(plainA[:26], 120, first)
	res := proto.ChatPromptResult{Open: true, First: &first, Last: end, Cols: 120, Rows: 40}
	screenA := makeChatScreen("%1", 100, res, styledA, plainA, adapter)

	// Mutate the status bar row below the prompt footer (e.g. live clock or model).
	ansiB := slices.Clone(ansiLines)
	ansiB[25] = "plan · Claude Opus 4.6 · high · 12:34:56"
	styledB, plainB := parseChatScreen(ansiB)
	screenB := makeChatScreen("%1", 100, res, styledB, plainB, adapter)
	if screenA.Token != screenB.Token {
		t.Fatalf("status bar mutation changed prompt token: %s vs %s", screenA.Token, screenB.Token)
	}

	// Option 3 (Persist to settings.json) is omitted; Option 4 keeps its screen number "4".
	gotKeys := [][]string{
		screenA.Form.Options[0].Keys,
		screenA.Form.Options[1].Keys,
		screenA.Form.Options[2].Keys,
	}
	wantKeys := [][]string{{"1"}, {"2"}, {"4"}}
	for i := range wantKeys {
		if !slices.Equal(gotKeys[i], wantKeys[i]) {
			t.Fatalf("option %d keys = %v, want %v", i, gotKeys[i], wantKeys[i])
		}
	}
	if screenA.Form.Options[2].Label != "No, cancel" {
		t.Fatalf("last option label = %q, want No, cancel", screenA.Form.Options[2].Label)
	}
}

func TestAgyPromptFormEdgeCases(t *testing.T) {
	adapter := agyAgent{}

	t.Run("wrapped persist option at 60 cols omitted while settings.json command kept", func(t *testing.T) {
		const cols = 60
		opt2Line1 := "  2. Yes, and always allow in this conversation for command "
		opt2Line2 := "    'cat settings.json'"
		opt3Line1 := "  3. Yes, and always allow for commands starting (Persist"
		opt3Line2 := "to settings.json)"
		lines := []string{
			"Command",
			strings.Repeat("─", cols),
			"",
			"Requesting permission for:",
			"   cat settings.json",
			"",
			"Run this command?",
			"> 1. Yes, run command",
			opt2Line1,
			opt2Line2,
			opt3Line1,
			opt3Line2,
			"  4. No, cancel",
			"",
			"  ↑/↓ Navigate · tab Amend · ctrl+g edit/expand command",
		}
		form := adapter.ChatPromptForm(lines, cols)
		if form == nil {
			t.Fatal("expected form")
		}
		if len(form.Options) != 3 {
			t.Fatalf("got %d options, want 3: %+v", len(form.Options), form.Options)
		}
		if !slices.Equal(form.Options[1].Keys, []string{"2"}) || !strings.Contains(form.Options[1].Label+"\n"+form.Options[1].Detail, "cat settings.json") {
			t.Fatalf("option 2 lost: %+v", form.Options[1])
		}
		if !slices.Equal(form.Options[2].Keys, []string{"4"}) || form.Options[2].Label != "No, cancel" {
			t.Fatalf("option 4 wrong: %+v", form.Options[2])
		}
		for _, opt := range form.Options {
			if slices.Contains(opt.Keys, "3") || strings.Contains(strings.ToLower(opt.Label+"\n"+opt.Detail), "persist") {
				t.Fatalf("option 3 leaked: %+v", opt)
			}
		}
	})

	t.Run("ten or more options use arrow navigation", func(t *testing.T) {
		const cols = 80
		singleLines := []string{"Question", strings.Repeat("─", cols), "", "Question 1/1: Pick one?", ""}
		multiLines := []string{"Question", strings.Repeat("─", cols), "", "Question 1/1: Pick several?", ""}
		for i := 1; i <= 10; i++ {
			prefix := "  "
			if i == 1 {
				prefix = "> "
			}
			singleLines = append(singleLines, prefix+strings.Join([]string{string(rune('0' + i/10)), ""}, ""))
			multiLines = append(multiLines, prefix)
		}
		// Rebuild numbered lines cleanly.
		singleLines = singleLines[:5]
		multiLines = multiLines[:5]
		for i := 1; i <= 10; i++ {
			cur := "  "
			if i == 1 {
				cur = "> "
			}
			num := "10"
			if i < 10 {
				num = string(rune('0' + i))
			}
			singleLines = append(singleLines, cur+num+". Item "+num)
			multiLines = append(multiLines, cur+num+". [ ] Item "+num)
		}
		singleLines = append(singleLines, "  11. Write-in...", "", "  ↑/↓ Navigate · enter Select · esc Skip")
		multiLines = append(multiLines, "  11. Write-in...", "", "  ↑/↓ Navigate · space Toggle · enter Submit · esc Skip")

		sf := adapter.ChatPromptForm(singleLines, cols)
		if sf == nil || len(sf.Options) != 10 || sf.Input == nil {
			t.Fatalf("single form = %+v", sf)
		}
		wantSingle10 := append(slices.Repeat([]string{"Down"}, 9), "Enter")
		if !slices.Equal(sf.Options[9].Keys, wantSingle10) {
			t.Fatalf("single option 10 keys = %v, want %v", sf.Options[9].Keys, wantSingle10)
		}

		mf := adapter.ChatPromptForm(multiLines, cols)
		if mf == nil || !mf.Multi || len(mf.Options) != 10 || mf.Input == nil {
			t.Fatalf("multi form = %+v", mf)
		}
		wantMulti10 := append(slices.Repeat([]string{"Down"}, 9), "Space")
		if !slices.Equal(mf.Options[9].Keys, wantMulti10) {
			t.Fatalf("multi option 10 keys = %v, want %v", mf.Options[9].Keys, wantMulti10)
		}
	})

	t.Run("fallback dialog without horizontal rule locates footer", func(t *testing.T) {
		raw := agyPromptRaw(t, "untrusted-dialog")
		_, plain := parseChatScreen(strings.Split(strings.TrimSuffix(raw, "\n"), "\n"))
		first, open := adapter.LocateStatePrompt(plain[:13], 120, proto.StateWaiting)
		if !open || first != 0 {
			t.Fatalf("LocateStatePrompt = %d, %v, want 0, true", first, open)
		}
		end := adapter.LocatePromptEnd(plain[:13], 120, first)
		if end != 11 {
			t.Fatalf("LocatePromptEnd = %d, want 11", end)
		}
	})

	t.Run("long command scrolling top rule off screen still detects waiting and builds form", func(t *testing.T) {
		const cols = 80
		lines := []string{
			"   --flag-alpha --flag-beta --flag-gamma",
			"",
			"Run this command?",
			"> 1. Yes, run command",
			"  2. Yes, and always allow in this conversation for commands that start with 'run'",
			"  3. Yes, and always allow for commands that start with 'run' (Persist to settings.json)",
			"  4. No, cancel",
			"",
			"  ↑/↓ Navigate · tab Amend · ctrl+g edit/expand command",
			"accept-edits · Gemini 3.8 Flash · low",
		}
		state, waiting := adapter.ReadScreenState(lines, cols, 0, 8, false)
		if state != proto.StateWaiting || waiting != proto.AgentWaitingPermission {
			t.Fatalf("ReadScreenState = %q/%q, want waiting/permission", state, waiting)
		}
		first, open := adapter.LocateStatePrompt(lines, cols, state)
		if !open || first != 0 {
			t.Fatalf("LocateStatePrompt = %d, %v, want 0, true", first, open)
		}
		firstPlain, openPlain := adapter.LocatePrompt(lines, cols)
		if !openPlain || firstPlain != 0 {
			t.Fatalf("LocatePrompt = %d, %v, want 0, true", firstPlain, openPlain)
		}
		end := adapter.LocatePromptEnd(lines, cols, first)
		if end != 8 {
			t.Fatalf("LocatePromptEnd = %d, want 8", end)
		}
		form := adapter.ChatPromptForm(lines[first:end+1], cols)
		if form == nil || len(form.Options) != 3 || form.Input == nil || form.Input.Kind != proto.ChatFormInputDeny {
			t.Fatalf("scrolled form = %+v", form)
		}
	})

	t.Run("ask_question option mentioning Persist to settings.json is preserved", func(t *testing.T) {
		const cols = 80
		lines := []string{
			"Question",
			strings.Repeat("─", cols),
			"",
			"Question 1/1: Where should preferences be stored?",
			"",
			"> 1. Persist to settings.json",
			"  2. Keep in memory",
			"  3. Write-in...",
			"",
			"  ↑/↓ Navigate · enter Select · esc Skip",
		}
		form := adapter.ChatPromptForm(lines, cols)
		if form == nil || len(form.Options) != 2 || form.Options[0].Label != "Persist to settings.json" {
			t.Fatalf("question form filtered valid answer: %+v", form)
		}
		if !adapter.AllowPromptKeys(lines, cols, []string{"1"}) {
			t.Fatal("AllowPromptKeys rejected valid question option 1")
		}
	})

	t.Run("custom status bar starting with key prefix does not enter prompt slice", func(t *testing.T) {
		raw := agyPromptRaw(t, "perm-open")
		ansiA := strings.Split(strings.TrimSuffix(raw, "\n"), "\n")
		ansiA[25] = "  tab 12:34:56"
		styledA, plainA := parseChatScreen(ansiA)
		first, open := adapter.LocatePrompt(plainA[:26], 120)
		if !open {
			t.Fatal("perm-open not located")
		}
		end := adapter.LocatePromptEnd(plainA[:26], 120, first)
		if end != 24 {
			t.Fatalf("LocatePromptEnd included custom status bar: end=%d, want 24", end)
		}
		res := proto.ChatPromptResult{Open: true, First: &first, Last: end, Cols: 120, Rows: 40}
		screenA := makeChatScreen("%1", 100, res, styledA, plainA, adapter)

		ansiB := slices.Clone(ansiA)
		ansiB[25] = "  tab 12:34:57"
		styledB, plainB := parseChatScreen(ansiB)
		screenB := makeChatScreen("%1", 100, res, styledB, plainB, adapter)
		if screenA.Token != screenB.Token {
			t.Fatal("custom status bar clock changed prompt token")
		}
	})

	t.Run("multiline command with numbered list and indented quote does not hijack permission options", func(t *testing.T) {
		const cols = 100
		lines := []string{
			"Command",
			strings.Repeat("─", cols),
			"",
			"Requesting permission for:",
			"   cat <<'EOF'",
			"  1. Fake step one",
			"  2. Fake step two",
			"  3. Fake step three",
			"    > quoted line inside command",
			"  Your answer:",
			"   EOF",
			"",
			"Run this command?",
			"> 1. Yes, run command",
			"  2. Yes, and always allow in this conversation for commands that start with 'cat'",
			"  3. Yes, and always allow for commands that start with 'cat' (Persist to settings.json)",
			"  4. No, cancel",
			"",
			"  ↑/↓ Navigate · tab Amend · ctrl+g edit/expand command",
		}
		form := adapter.ChatPromptForm(lines, cols)
		if form == nil || len(form.Options) != 3 {
			t.Fatalf("got form = %+v, want 3 real options", form)
		}
		if form.Options[0].Label != "Yes, run command" || form.Options[2].Label != "No, cancel" {
			t.Fatalf("command body hijacked options: %+v", form.Options)
		}
		if adapter.AllowPromptKeys(lines, cols, []string{"3"}) || adapter.AllowPromptKeys(lines, cols, []string{"Down", "Down", "Enter"}) {
			t.Fatal("AllowPromptKeys allowed option 3 on multiline command")
		}
		if !adapter.AllowPromptKeys(lines, cols, []string{"1"}) || !adapter.AllowPromptKeys(lines, cols, []string{"4"}) {
			t.Fatal("AllowPromptKeys rejected valid options 1 or 4")
		}
	})

	t.Run("custom two-segment status bar is excluded from footer and cannot flip permission into question", func(t *testing.T) {
		raw := agyPromptRaw(t, "perm-open")
		ansiLines := strings.Split(strings.TrimSuffix(raw, "\n"), "\n")
		ansiLines[25] = "  tab editor · space left 50%"
		_, plain := parseChatScreen(ansiLines)
		first, open := adapter.LocatePrompt(plain[:26], 120)
		if !open {
			t.Fatal("perm-open not located")
		}
		end := adapter.LocatePromptEnd(plain[:26], 120, first)
		if end != 24 {
			t.Fatalf("LocatePromptEnd included two-segment status bar: got %d, want 24", end)
		}
		// Even if a caller passes a slice ending with question-like words under Requesting permission for:,
		// it is not read as a question: rows of two prompts give no form at all, and
		// Persist to settings.json stays blocked.
		tampered := slices.Clone(plain[first : end+1])
		tampered[len(tampered)-1] = "  ↑/↓ Navigate · space Toggle · esc Skip"
		if form := adapter.ChatPromptForm(tampered, 120); form != nil {
			t.Fatalf("a form for a permission under a question's footer: %+v", form)
		}
		if adapter.AllowPromptKeys(tampered, 120, []string{"3"}) {
			t.Fatal("AllowPromptKeys allowed Persist to settings.json")
		}
	})

	t.Run("unrecognized or editing screen rejects multi-key combos across screen transitions", func(t *testing.T) {
		raw := agyPromptRaw(t, "q-single-focus")
		_, plain := parseChatScreen(strings.Split(strings.TrimSuffix(raw, "\n"), "\n"))
		slice := plain[24:39]
		if adapter.ChatPromptForm(slice, 120) != nil {
			t.Fatal("expected nil form in Your answer: editing state")
		}
		if !adapter.AllowPromptKeys(slice, 120, []string{"Escape"}) || !adapter.AllowPromptKeys(slice, 120, []string{"Enter"}) {
			t.Fatal("single key should be allowed in editing state")
		}
		for _, combo := range [][]string{{"Escape", "1"}, {"Enter", "3"}, {"Escape", "Down", "Enter"}} {
			if adapter.AllowPromptKeys(slice, 120, combo) {
				t.Fatalf("multi-key combo %v allowed on form==nil screen", combo)
			}
		}
	})

	t.Run("generic numbered menu without top rule or question markers is not reported as waiting", func(t *testing.T) {
		const cols = 80
		lines := []string{
			"Select theme",
			"",
			"> 1. Dark",
			"  2. Light",
			"",
			"  ↑/↓ Navigate · enter Select",
		}
		state, waiting := adapter.ReadScreenState(lines, cols, 0, 5, false)
		if state != "" || waiting != "" {
			t.Fatalf("generic menu misclassified as %q/%q", state, waiting)
		}
		if _, open := adapter.LocatePrompt(lines, cols); open {
			t.Fatal("generic menu opened prompt without state")
		}
	})

	t.Run("question option starting with No, and tell keeps structured form", func(t *testing.T) {
		const cols = 80
		lines := []string{
			"Question",
			strings.Repeat("─", cols),
			"",
			"Question 1/1: Should we migrate now?",
			"",
			"> 1. No, and tell me why",
			"  2. Yes, proceed",
			"  3. Write-in...",
			"",
			"  ↑/↓ Navigate · enter Select · esc Skip",
		}
		form := adapter.ChatPromptForm(lines, cols)
		if form == nil || len(form.Options) != 2 || form.Options[0].Label != "No, and tell me why" {
			t.Fatalf("question form lost: %+v", form)
		}
	})

	t.Run("chatPromptID stays constant within one prompt and changes across distinct prompts", func(t *testing.T) {
		idOf := func(name string) string {
			raw := agyPromptRaw(t, name)
			ansi := strings.Split(strings.TrimSuffix(raw, "\n"), "\n")
			_, plain := parseChatScreen(ansi)
			last := len(plain) - 1
			for last >= 0 && strings.TrimSpace(plain[last]) == "" {
				last--
			}
			first, open := adapter.LocateStatePrompt(plain[:last+1], 120, proto.StateWaiting)
			if !open {
				t.Fatalf("%s not open", name)
			}
			end := adapter.LocatePromptEnd(plain[:last+1], 120, first)
			_, waiting := adapter.ReadScreenState(plain, 120, 0, 0, false)
			ag := &proto.PaneAgent{Kind: proto.AgentAgy, PID: 200, State: proto.StateWaiting, Waiting: waiting}
			return chatPromptID(100, ag, ansi, 120, first, end, adapter)
		}
		if idOf("perm-open") != idOf("perm-tab-yes") {
			t.Fatal("Tab amend on Yes changed prompt ID for same command")
		}
		if idOf("perm-no") != idOf("perm-tab-no") || idOf("perm-no") != idOf("perm-tab-filled") {
			t.Fatal("Tab amend on No changed prompt ID for same command")
		}
		if idOf("perm-open") == idOf("perm-no") {
			t.Fatal("distinct commands (touch fx-alpha vs touch fx-beta) produced identical prompt ID")
		}
		if idOf("q-multi-open") != idOf("q-multi-ticked") || idOf("q-multi-open") != idOf("q-multi-on-writein") ||
			idOf("q-multi-open") != idOf("q-multi-focus") || idOf("q-multi-open") != idOf("q-multi-filled") {
			t.Fatal("navigating, ticking, or opening Write-in changed prompt ID on Question 1/2")
		}
		if idOf("q-multi-open") == idOf("q-multi-q2") {
			t.Fatal("Question 1/2 and Question 2/2 produced identical prompt ID")
		}

		// Long multiline commands differing in an early line (>6 lines above options) must produce distinct IDs.
		longPerm := func(report string) []string {
			return []string{
				"Command",
				strings.Repeat("─", 80),
				"Requesting permission for:",
				"   python3 generate_report.py --period=" + report + " \\",
				"     --flag-1 --flag-2 \\",
				"     --flag-3 --flag-4 \\",
				"     --flag-5 --flag-6 \\",
				"     --flag-7 --flag-8 \\",
				"     --flag-9 --flag-10",
				"Run this command?",
				"> 1. Yes, run command",
				"  2. Yes, and always allow in this conversation",
				"  4. No, cancel",
				"",
				"  ↑/↓ Navigate · tab Amend · ctrl+g edit/expand command",
			}
		}
		agPerm := &proto.PaneAgent{Kind: proto.AgentAgy, PID: 200, State: proto.StateWaiting, Waiting: proto.AgentWaitingPermission}
		wLines, mLines := longPerm("weekly"), longPerm("monthly")
		if chatPromptID(100, agPerm, wLines, 80, 0, len(wLines)-1, adapter) == chatPromptID(100, agPerm, mLines, 80, 0, len(mLines)-1, adapter) {
			t.Fatal("long multiline commands differing above the last 6 header lines produced identical ID")
		}

		// Question prompts whose first option starts with "Yes, " must keep distinct IDs for distinct labels.
		yesQuestion := func(choice string) []string {
			return []string{
				"Question",
				strings.Repeat("─", 80),
				"Question 1/1: Schedule?",
				"> 1. Yes, " + choice,
				"  2. No",
				"  3. Write-in...",
				"",
				"  ↑/↓ Navigate · enter Select · esc Skip",
			}
		}
		agQ := &proto.PaneAgent{Kind: proto.AgentAgy, PID: 200, State: proto.StateWaiting, Waiting: proto.AgentWaitingQuestion}
		qW, qD := yesQuestion("weekly"), yesQuestion("daily")
		if chatPromptID(100, agQ, qW, 80, 0, len(qW)-1, adapter) == chatPromptID(100, agQ, qD, 80, 0, len(qD)-1, adapter) {
			t.Fatal("distinct Yes,* question options produced identical ID")
		}

		// Claude /resume interactive dialog keeps the same ID while typing search queries.
		resumeData, err := os.ReadFile("testdata/chat/prompt/self-state/resume-100x30-waiting-open-18-29.txt")
		if err != nil {
			t.Fatal(err)
		}
		resumeA := strings.Split(strings.TrimSuffix(string(resumeData), "\n"), "\n")
		resumeB := strings.Split(strings.Replace(strings.TrimSuffix(string(resumeData), "\n"), "Search…", "auth   ", 1), "\n")
		agDialog := &proto.PaneAgent{Kind: proto.AgentClaude, PID: 200, State: proto.StateWaiting, Waiting: proto.AgentWaitingDialog}
		if chatPromptID(100, agDialog, resumeA, 100, 18, 29, claudeAgent{}) != chatPromptID(100, agDialog, resumeB, 100, 18, 29, claudeAgent{}) {
			t.Fatal("typing into Claude /resume search box mutated prompt ID")
		}
	})

	t.Run("half-drawn screen without footer omits form and blocks Enter and digits", func(t *testing.T) {
		const cols = 80
		lines := []string{
			"Command",
			strings.Repeat("─", cols),
			"",
			"Requesting permission for:",
			"   touch secret",
			"",
			"Run this command?",
			"> 1. Yes, run command",
			"  2. Yes, and always allow in this conversation",
			"  3. Yes, and always allow for commands that start with 'touch'",
		}
		if form := adapter.ChatPromptForm(lines, cols); form != nil {
			t.Fatalf("half-drawn screen without footer produced form: %+v", form)
		}
		for _, blocked := range [][]string{{"1"}, {"3"}, {"Enter"}, {"Tab"}, {"Space"}} {
			if adapter.AllowPromptKeys(lines, cols, blocked) {
				t.Fatalf("half-drawn screen allowed %v", blocked)
			}
		}
		if !adapter.AllowPromptKeys(lines, cols, []string{"Escape"}) {
			t.Fatal("Escape should remain allowed on half-drawn screen")
		}
	})

	t.Run("narrow 44-col cut footer and custom enter Submit status bar exclude status bar", func(t *testing.T) {
		const cols = 44
		// agy cuts the footer at the pane's edge, on one row (1.5.14): the box ends
		// there, with no form, as the cut may have lost "space Toggle".
		cut := []string{
			"Question",
			strings.Repeat("─", cols),
			"Question 1/2: Which features?",
			"> 1. [ ] Auth",
			"  2. [ ] Export",
			"  3. Write-in...",
			"",
			"  ↑/↓ Navigate · → Next · space Toggle · en",
			"accept-edits · Gemini 3.8 Flash · low",
		}
		first, open := adapter.LocatePrompt(cut, cols)
		if !open || first != 0 {
			t.Fatalf("LocatePrompt = %d, %v", first, open)
		}
		end := adapter.LocatePromptEnd(cut, cols, first)
		if end != 7 {
			t.Fatalf("LocatePromptEnd on 44-col cut footer = %d, want 7", end)
		}
		if form := adapter.ChatPromptForm(cut[first:end+1], cols); form != nil {
			t.Fatalf("cut 44-col footer gave a form: %+v", form)
		}

		// Custom status bar literally equal to "  enter Submit" beneath a normal question footer:
		withSubmitStatus := []string{
			"Question",
			strings.Repeat("─", 80),
			"Question 1/1: Pick one?",
			"> 1. Apple",
			"  2. Banana",
			"  3. Write-in...",
			"",
			"  ↑/↓ Navigate · enter Select · esc Skip",
			"  enter Submit",
		}
		endStatus := adapter.LocatePromptEnd(withSubmitStatus, 80, 0)
		if endStatus != 7 {
			t.Fatalf("LocatePromptEnd picked custom enter Submit status bar: got %d, want 7", endStatus)
		}
		formStatus := adapter.ChatPromptForm(withSubmitStatus[:endStatus+1], 80)
		if formStatus == nil || len(formStatus.Options) != 2 {
			t.Fatalf("custom enter Submit status bar broke form: %+v", formStatus)
		}
	})

	t.Run("always-allow option whose persist note is not on screen is left out", func(t *testing.T) {
		const cols = 80
		// Option 3's "(Persist to settings.json)" would be on the next row: not drawn yet,
		// with the footer of the prompt before still below.
		lines := []string{
			"Command",
			strings.Repeat("─", cols),
			"Requesting permission for:",
			"   touch secret",
			"Run this command?",
			"> 1. Yes, run command",
			"  2. Yes, and always allow in this conversation for commands that start with",
			"     'touch'",
			"  3. Yes, and always allow for commands that start with 'touch'",
			"  4. No, cancel",
			"",
			"  ↑/↓ Navigate · tab Amend · ctrl+g edit/expand command",
		}
		form := adapter.ChatPromptForm(lines, cols)
		if form == nil {
			t.Fatal("no form")
		}
		var labels []string
		for _, opt := range form.Options {
			labels = append(labels, opt.Label)
		}
		if len(form.Options) != 3 || slices.ContainsFunc(form.Options, func(o proto.ChatFormOption) bool { return slices.Equal(o.Keys, []string{"3"}) }) {
			t.Fatalf("options %q", labels)
		}
		if adapter.AllowPromptKeys(lines, cols, []string{"3"}) {
			t.Fatal("key 3 allowed")
		}
		if !adapter.AllowPromptKeys(lines, cols, []string{"2"}) {
			t.Fatal("key 2 (this conversation only) refused")
		}
	})

	t.Run("single-select question with literal bracketed option labels stays single-select", func(t *testing.T) {
		const cols = 80
		lines := []string{
			"Question",
			strings.Repeat("─", cols),
			"Question 1/1: Which marker style?",
			"> 1. [ ] Unchecked",
			"  2. [x] Checked",
			"  3. Write-in...",
			"",
			"  ↑/↓ Navigate · enter Select · esc Skip",
		}
		form := adapter.ChatPromptForm(lines, cols)
		if form == nil || form.Multi || len(form.Options) != 2 {
			t.Fatalf("expected single-select form, got %+v", form)
		}
		if form.Options[0].Label != "[ ] Unchecked" || form.Options[0].Checked != nil {
			t.Fatalf("single-select option 0 stripped brackets: %+v", form.Options[0])
		}
	})
}
