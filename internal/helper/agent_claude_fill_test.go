package helper

import (
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"phroura/internal/proto"
)

type claudeFillFixture struct {
	Name, State string
	Cols, Rows  int
	Cursor      struct{ X, Y int }
}

func claudeFillFixtures(t *testing.T) []claudeFillFixture {
	t.Helper()
	raw, err := os.ReadFile("testdata/chat/prompt/fill/index.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixtures []claudeFillFixture
	if err := json.Unmarshal(raw, &fixtures); err != nil {
		t.Fatal(err)
	}
	return fixtures
}

func claudeFillANSI(t *testing.T, name string) string {
	t.Helper()
	raw, err := os.ReadFile("testdata/chat/prompt/fill/" + name + ".ansi")
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func (fixture claudeFillFixture) screen(t *testing.T) chatFillScreen {
	t.Helper()
	raw := strings.Split(strings.TrimSuffix(claudeFillANSI(t, fixture.Name), "\n"), "\n")
	reverse := make([]chatScreenReverse, len(raw))
	styled, plain := parseChatScreenRecordingReverse(raw, reverse)
	for len(plain) > 0 && strings.TrimSpace(plain[len(plain)-1]) == "" {
		plain = plain[:len(plain)-1]
	}
	first, open := (claudeAgent{}).LocateStatePrompt(plain, fixture.Cols, fixture.State)
	if !open {
		t.Fatalf("%s: prompt not open", fixture.Name)
	}
	return chatFillScreen{
		lines: plain[first:], styled: styled[first:len(plain)], reverse: reverse[first:len(plain)], cols: fixture.Cols,
		cursorColumn: fixture.Cursor.X, cursorRow: fixture.Cursor.Y - first,
	}
}

func TestClaudeFillHeaderMatches(t *testing.T) {
	for _, tc := range []struct {
		name, kind    string
		before, after []string
		growth        int
		want          bool
	}{
		{"blank rows", "", []string{"plan", " \t ", "question"}, []string{"", "plan", "question"}, 0, true},
		{"same header with shorter body", "", []string{"question"}, []string{"question"}, -1, true},
		{"empty suffix fits", "", []string{"plan", "question"}, nil, 2, true},
		{"empty suffix too short", "", []string{"plan", "question"}, nil, 1, false},
		{"line removed from middle", "", []string{"plan", "command", "question"}, []string{"plan", "question"}, 1, false},
		{"new line before header", "", []string{"question"}, []string{"new", "question"}, 1, false},
		{"tab glyph", proto.ChatFormInputAnswer, []string{"←  ☐ Features  ✔ Submit  →", "question"}, []string{"←  ☒ Features  ✔ Submit  →", "question"}, 0, true},
		{"changed tab title", proto.ChatFormInputAnswer, []string{"←  ☐ Features  ✔ Submit  →"}, []string{"←  ☒ Settings  ✔ Submit  →"}, 0, false},
		{"glyph in question", proto.ChatFormInputAnswer, []string{"Use ☐?"}, []string{"Use ☒?"}, 0, false},
		{"glyph in permission command", proto.ChatFormInputDeny, []string{"echo ☐"}, []string{"echo ☒"}, 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const beforeBodyRows = 2
			check := claudeFillCheck{header: claudeFillHeader(tc.before, tc.kind), bodyRows: beforeBodyRows, kind: tc.kind}
			lines := slices.Concat(tc.after, make([]string, beforeBodyRows+tc.growth))
			if got := check.headerMatches(lines, len(tc.after)); got != tc.want {
				t.Fatalf("headerMatches=%t, want %t", got, tc.want)
			}
		})
	}
}

func TestClaudePromptFormFillFixtures(t *testing.T) {
	const longText = `这是一段很长的自定义回答，用来看折行和整段是否原样到达。The quick brown fox jumps over the
lazy dog. 这是一段很长的自定义回答，用来看折行和整段是否原样到达。The quick brown fox jumps
over the lazy dog. 这是一段很长的自定义回答，用来看折行和整段是否原样到达。The quick brown fox
jumps over the lazy dog. 这是一段很长的自定义回答，用来看折行和整段是否原样到达。The quick
brown fox jumps over the lazy dog. 这是一段很长的自定义回答，用来看折行和整段是否原样到达。The
quick brown fox jumps over the lazy dog.
这是一段很长的自定义回答，用来看折行和整段是否原样到达。The quick brown fox jumps over the
lazy dog. 这是一段很长的自定义回答，用来看折行和整段是否原样到达。The quick brown fox jumps
over the lazy dog. 这是一段很长的自定义回答，用来看折行和整段是否原样到达。The quick brown fox
jumps over the lazy dog.`
	type expected struct {
		kind, text string
		current    int
	}
	wants := map[string]*expected{
		"q-start":           {"answer", "", 0},
		"q2-start":          {"answer", "", 0},
		"q-focus":           {"answer", "", -1},
		"q-typed":           {"answer", "用 Redis 吧 hello", -1},
		"q-emoji":           {"answer", "粘贴进来的一句话 🎉", -1},
		"q-lines":           {"answer", "第一行\nsecond line", -1},
		"q-long":            {"answer", longText, -1},
		"q-away":            {"answer", "abc", 2},
		"q-back":            {"answer", "abc", -1},
		"q-unfocused-paste": {"answer", "2 hello", -1},
		"m-start":           {"answer", "", 0},
		"m-focus":           nil,
		"m-typed":           nil,
		"m-away":            {"answer", "自定义功能", 2},
		"mq-start":          {"answer", "", 0},
		"mq-typed":          nil,
		"mq-away":           {"answer", "自定义功能", 2},
		"b-start":           {"deny", "", 0},
		"b-middle":          {"", "", 1},
		"b-no":              {"deny", "", 2},
		"b-tab":             nil,
		"b-filled":          nil,
		"b-yes-tab":         nil,
		"b-yes-typed":       nil,
		"plan-start":        {"revise", "", 0},
		"plan-focus":        {"revise", "", -1},
		"plan-filled":       {"revise", "第二步改成先写测试\n第三步再实现", -1},
	}
	for _, fixture := range claudeFillFixtures(t) {
		t.Run(fixture.Name, func(t *testing.T) {
			want, ok := wants[fixture.Name]
			if !ok {
				t.Fatal("missing fixture expectation")
			}
			delete(wants, fixture.Name)
			screen := fixture.screen(t)
			form := (claudeAgent{}).ChatPromptForm(screen.lines, screen.cols)
			if want == nil {
				if form != nil {
					t.Fatalf("expected no form, got %+v", form)
				}
				return
			}
			if form == nil {
				t.Fatal("missing form")
			}
			question := "Which database should I use?"
			labels := []string{"Postgres", "SQLite", "DuckDB", "Chat about this"}
			details := []string{"relational", "embedded", "analytics", ""}
			keys := [][]string{{"1"}, {"2"}, {"3"}, {"5"}}
			multi := strings.HasPrefix(fixture.Name, "m")
			switch {
			case multi:
				question = "Which features do you want?"
				labels = []string{"Auth", "Search", "Audit", "Chat about this"}
				details = []string{"logins", "full text", "who did what", ""}
			case strings.HasPrefix(fixture.Name, "b-"):
				question = "Do you want to proceed?"
				labels = []string{"Yes", "Yes, and always allow access to /tmp/claude-1000/-workspace-example/00000000-0000-0000-0000-000000000000/scratchpad/s31/root/runs/s31-case-b-no-amend/work/proj from this project", "No"}
				details = []string{"", "", ""}
				keys = keys[:3]
			case strings.HasPrefix(fixture.Name, "plan-"):
				question = "Claude has written up a plan and is ready to execute. Would you like to proceed?"
				labels = []string{"Yes, auto-accept edits", "Yes, manually approve edits"}
				details = []string{"", ""}
				keys = keys[:2]
			}
			if want.current < 0 {
				if want.kind == "revise" {
					keys = [][]string{{"Up", "Up", "Enter"}, {"Up", "Enter"}}
				} else {
					keys = [][]string{{"Up", "Up", "Up", "Enter"}, {"Up", "Up", "Enter"}, {"Up", "Enter"}, {"Down", "Enter"}}
				}
			}
			var next []string
			if multi {
				next = []string{"Tab"}
			}
			if form.Question != question || form.Multi != multi || !slices.Equal(form.Next, next) ||
				!slices.Equal(form.Cancel, []string{"Escape"}) || len(form.Options) != len(labels) {
				t.Fatalf("unexpected form: %+v", form)
			}
			var input *proto.ChatFormInput
			if want.kind != "" {
				input = &proto.ChatFormInput{Kind: want.kind, Text: want.text, Submit: !multi}
				if multi {
					checked := want.text != ""
					input.Checked = &checked
				}
			}
			if !reflect.DeepEqual(form.Input, input) {
				t.Errorf("input = %+v, want %+v", form.Input, input)
			}
			for i, option := range form.Options {
				var checked *bool
				if multi && i < 3 {
					off := false
					checked = &off
				}
				wantOption := proto.ChatFormOption{Label: labels[i], Detail: details[i], Checked: checked, Current: i == want.current, Keys: keys[i]}
				if !reflect.DeepEqual(option, wantOption) {
					t.Errorf("option %d = %+v, want %+v", i, option, wantOption)
				}
			}
			if err := (proto.ChatScreen{Token: strings.Repeat("0", 64), Form: form}).Validate(); err != nil {
				t.Fatal(err)
			}
		})
	}
	if len(wants) != 0 {
		t.Fatalf("missing fixtures: %v", wants)
	}
}

func TestClaudePromptFormDraftWithLiteralBrackets(t *testing.T) {
	lines := []string{"Pick one", "❯ 1. first", "  2. [later] custom", strings.Repeat("─", 80), "  3. Chat about this"}
	form := (claudeAgent{}).ChatPromptForm(lines, 80)
	if form == nil || form.Multi || form.Input == nil || form.Input.Text != "[later] custom" || len(form.Options) != 2 {
		t.Fatalf("unexpected form: %+v", form)
	}
}

func TestClaudePromptFormMixedCheckboxes(t *testing.T) {
	for _, fixture := range claudeFillFixtures(t) {
		if fixture.Name != "q-back" {
			continue
		}
		screen := fixture.screen(t)
		for _, marker := range []string{"[x]", "[✔]", "[ ]"} {
			lines := slices.Clone(screen.lines)
			for i, line := range lines {
				lines[i] = strings.Replace(line, "Postgres", marker+" Postgres", 1)
			}
			form := (claudeAgent{}).ChatPromptForm(lines, screen.cols)
			if form == nil || form.Multi || form.Input == nil || form.Input.Text != "abc" ||
				len(form.Options) != 4 || form.Options[0].Label != marker+" Postgres" ||
				form.Options[0].Checked != nil || !slices.Equal(form.Options[0].Keys, []string{"Up", "Up", "Up", "Enter"}) {
				t.Fatalf("%s: unexpected form: %+v", marker, form)
			}
		}
		return
	}
	t.Fatal("missing q-back fixture")
}

func TestClaudePromptFormInvalidCheckboxMarker(t *testing.T) {
	lines := []string{"Pick one", "❯ 1. [x] First", "  2. [ ] Second"}
	form := (claudeAgent{}).ChatPromptForm(lines, 80)
	if form == nil || form.Multi || len(form.Options) != 2 ||
		form.Options[0].Label != "[x] First" || form.Options[1].Label != "[ ] Second" {
		t.Fatalf("unexpected form: %+v", form)
	}
}

func TestClaudePromptFormUncheckedDraft(t *testing.T) {
	lines := []string{"Pick some", "❯ 1. [✔] First", "  2. [ ] draft", "     Next"}
	form := (claudeAgent{}).ChatPromptForm(lines, 80)
	if form == nil || !form.Multi || form.Input == nil || form.Input.Text != "draft" ||
		form.Input.Checked == nil || *form.Input.Checked {
		t.Fatalf("unexpected form: %+v", form)
	}
}

func TestClaudePromptFormInputBlankLines(t *testing.T) {
	const cols = 80
	lines := []string{
		"Pick one", "❯ 1. First", "     detail", "", "     outside detail",
		"  2. 第一行", "   ", "     second line", "",
		strings.Repeat("─", cols), "  3. Chat about this",
	}
	form := (claudeAgent{}).ChatPromptForm(lines, cols)
	if form == nil || form.Input == nil || form.Input.Text != "第一行\n\nsecond line" ||
		len(form.Options) != 2 || form.Options[0].Detail != "detail" {
		t.Fatalf("unexpected form: %+v", form)
	}
}

func TestClaudePromptFormReviseMustBeLast(t *testing.T) {
	lines := []string{"Proceed?", "❯ 1. First", "     " + claudePlanFeedbackHint, "  2. Second"}
	form := (claudeAgent{}).ChatPromptForm(lines, 80)
	if form == nil || form.Input != nil || len(form.Options) != 2 || form.Options[0].Detail != claudePlanFeedbackHint {
		t.Fatalf("unexpected form: %+v", form)
	}
}

func TestClaudePromptFormDenyEscSuffix(t *testing.T) {
	lines := []string{"Proceed?", "  1. Yes", "❯ 2. No, please stop (esc)", "Esc to cancel"}
	if form := (claudeAgent{}).ChatPromptForm(lines, 80); form != nil {
		t.Fatalf("editing produced form: %+v", form)
	}
	lines[2] = "❯ 2. " + claudeLegacyDenyLabel
	form := (claudeAgent{}).ChatPromptForm(lines, 80)
	if form == nil || form.Input != nil || len(form.Options) != 2 || form.Options[1].Label != claudeLegacyDenyLabel {
		t.Fatalf("unexpected legacy form: %+v", form)
	}
}

func TestClaudePromptFormKeepsLiteralInputLabels(t *testing.T) {
	const cols = 80
	lines := []string{
		"Pick one", "❯ 1. Type something", "  2. Type something.", "  3. Tell Claude what to change",
		"  4. Type something.", strings.Repeat("─", cols), "  5. Chat about this",
	}
	form := (claudeAgent{}).ChatPromptForm(lines, cols)
	if form == nil || form.Input == nil || form.Input.Text != "" || len(form.Options) != 4 {
		t.Fatalf("unexpected form: %+v", form)
	}
	for i, want := range []string{"Type something", "Type something.", "Tell Claude what to change", "Chat about this"} {
		if form.Options[i].Label != want {
			t.Errorf("option %d: got %q, want %q", i, form.Options[i].Label, want)
		}
	}
}
