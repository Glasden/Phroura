package helper

import (
	"fmt"
	"os"
	"path"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"phroura/internal/proto"
)

func TestClaudePromptFormFixtures(t *testing.T) {
	for _, tc := range []struct {
		name, question, label, detail string
		count, current, index         int
		multi                         bool
	}{
		{"bash-80x24-open-11-22", "Do you want to proceed?", "Yes", "", 3, 0, 0, false},
		// The path is wider than the row: Ink cuts it in the middle, the label goes on below.
		{"self-state/bash-100x30-waiting-open-11-23", "Do you want to proceed?", "Yes, and always allow access to /tmp/claude-1000/-workspace-example/00000000-0000-0000-0000-000000000000/scratchpad/s18/root/runs/s18-bash-100x30/work/proj from this project", "", 3, 0, 1, false},
		// "Type something." is left out; "Chat about this" below the rule keeps its digit.
		{"self-state/askq-first-100x30-waiting-open-7-20", "Which database should I use?", "Chat about this", "", 3, 0, 2, false},
		{"self-state/askq-multi-100x30-waiting-open-7-23", "Which features do you want?", "Audit", "who did what", 4, 0, 2, true},
		{"self-state/askq-submit-100x30-waiting-open-8-21", "Ready to submit your answers?", "Submit answers", "", 2, 0, 0, false},
		{"self-state/model-100x30-waiting-open-13-29", "other/previous model names, specify with --model.", "Sonnet 4.5 ✔           Newer version available · select Sonnet for Sonnet 5.5", "", 6, 5, 5, false},
		{"plan-80x24-open-0-20", "Would you like to proceed?", "Yes, and auto-accept edits", "", 3, 0, 0, false},
		// A real model (S24 C1, 2.1.323): the plan's own numbered list sits above the
		// options, and "Tell Claude what to change" is a text field, left out.
		{"self-state/plan-real-100x30-waiting-open-2-29", "Claude has written up a plan and is ready to execute. Would you like to proceed?", "Yes, manually approve edits", "", 2, 0, 1, false},
		{"self-state/bash-real-100x30-waiting-open-13-29", "Do you want to proceed?", "Yes, and always allow access to /tmp/claude-1000/-workspace-example/00000000-0000-0000-0000-000000000000/scratchpad/s24/c1/work from this project", "", 4, 0, 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := os.ReadFile("testdata/chat/prompt/" + tc.name + ".txt")
			if err != nil {
				t.Fatal(err)
			}
			form := (claudeAgent{}).ChatPromptForm(strings.Split(string(raw), "\n"), fixtureCols(t, tc.name))
			if form == nil {
				t.Fatal("no form")
			}
			if form.Question != tc.question || len(form.Options) != tc.count || form.Multi != tc.multi {
				t.Fatalf("unexpected form: %+v", form)
			}
			option := form.Options[tc.index]
			if option.Label != tc.label || option.Detail != tc.detail {
				t.Fatalf("option=%+v", option)
			}
			for i, option := range form.Options {
				if option.Current != (i == tc.current) {
					t.Fatalf("current item %d", i)
				}
				if tc.multi && option.Label != "Chat about this" {
					if option.Checked == nil || *option.Checked {
						t.Fatalf("checked item %d", i)
					}
				} else if option.Checked != nil {
					t.Fatalf("unexpected checked item %d", i)
				}
			}
			if len(form.Cancel) != 1 || form.Cancel[0] != "Escape" {
				t.Fatal("missing cancel")
			}
			if tc.multi != (len(form.Next) == 1 && form.Next[0] == "Tab") {
				t.Fatalf("next=%v", form.Next)
			}
			for _, option := range form.Options {
				if claudeFormOther(option.Label) || option.Detail == "Submit" {
					t.Fatalf("free-text item or Submit row in the form: %+v", option)
				}
			}
			if err := (proto.ChatScreen{Token: strings.Repeat("0", 64), Form: form}).Validate(); err != nil {
				t.Fatal(err)
			}
		})
	}
	for _, name := range []string{"idle-80x24-closed-18", "blank-80x24-closed-none", "self-state/running-100x30-running-closed-29"} {
		raw, err := os.ReadFile("testdata/chat/prompt/" + name + ".txt")
		if err != nil {
			t.Fatal(err)
		}
		if form := (claudeAgent{}).ChatPromptForm(strings.Split(string(raw), "\n"), fixtureCols(t, name)); form != nil {
			t.Fatalf("unexpected form for %s", name)
		}
	}
}

func TestClaudePromptFormEdges(t *testing.T) {
	for _, screen := range []string{"2. Missing first", "1. Yes\n3. Missing second", strings.Repeat("1. x\n", 1) + "21. no"} {
		if (claudeAgent{}).ChatPromptForm(strings.Split(screen, "\n"), 80) != nil {
			t.Fatal("accepted discontinuous options")
		}
	}
	// cols 0: no row counts as wrapped, so the second row is the detail.
	form := (claudeAgent{}).ChatPromptForm([]string{"Question", "❯ 1. [✔] " + strings.Repeat("界", 2100), "         " + strings.Repeat("x", 2100), "  2. [ ] other"}, 0)
	if form == nil || !form.Multi || form.Options[0].Checked == nil || !*form.Options[0].Checked {
		t.Fatal("checked option missing")
	}
	for _, text := range []string{form.Options[0].Label, form.Options[0].Detail} {
		if utf8.RuneCountInString(text) != proto.MaxChatFormTextChars || !strings.HasSuffix(text, "…") {
			t.Fatal("text cap incorrect")
		}
	}
}

func TestClaudePromptFormLongListKeys(t *testing.T) {
	rows := []string{"Question"}
	for i := 1; i <= 20; i++ {
		prefix := "  "
		if i == 1 {
			prefix = "❯ "
		}
		rows = append(rows, fmt.Sprintf("%s%d. Option", prefix, i))
	}
	form := (claudeAgent{}).ChatPromptForm(rows, 80)
	if form == nil || len(form.Options) != 20 || len(form.Options[19].Keys) != 20 {
		t.Fatal("long form omitted or keys overflow")
	}
	for _, option := range form.Options {
		for _, key := range option.Keys {
			if !proto.ValidChatKey(key) {
				t.Fatal("adapter emitted invalid protocol key")
			}
		}
	}
	rows = append(rows, "  21. Too many")
	if (claudeAgent{}).ChatPromptForm(rows, 80) != nil {
		t.Fatal("accepted oversized form")
	}
}

func TestClaudePromptFormWrapped(t *testing.T) {
	const cols = 30
	for _, tc := range []struct {
		name   string
		rows   []string
		label  string
		detail string
	}{
		// Ink breaks between words and drops the space there.
		{"words", []string{"  1. Yes, and do not ask again", "     for this folder", "  2. No"},
			"Yes, and do not ask again for this folder", ""},
		// A word longer than the row is cut in the middle.
		{"path", []string{"  1. Allow /home/u/projects/abc", "     def/ghi", "  2. No"},
			"Allow /home/u/projects/abcdef/ghi", ""},
		// Wide characters: a row one short of the edge is full too, and joins without a space.
		{"wide", []string{"  1. 允许访问这个目录下的全部", "     文件和子目录", "  2. No"},
			"允许访问这个目录下的全部文件和子目录", ""},
		// A short row ends the label; a row as deep as the label is its detail.
		{"detail", []string{"  1. Postgres", "     relational, needs a server", "     and a user", "  2. No"},
			"Postgres", "relational, needs a server and a user"},
		// The Submit row of a multiple choice is not as deep as the label.
		{"submit", []string{"❯ 1. [ ] Auth", "         logins", "  2. [ ] Type something", "     Submit", strings.Repeat("─", cols), "  3. Chat about this"},
			"Auth", "logins"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			form := (claudeAgent{}).ChatPromptForm(tc.rows, cols)
			if form == nil || form.Options[0].Label != tc.label || form.Options[0].Detail != tc.detail {
				t.Fatalf("form=%+v", form)
			}
		})
	}
}

func TestClaudePromptFormOther(t *testing.T) {
	form := (claudeAgent{}).ChatPromptForm([]string{"Pick one", "  1. Postgres", "❯ 2. Type something.", "  3. Chat about this"}, 80)
	if form == nil || len(form.Options) != 2 || form.Options[1].Label != "Chat about this" || form.Options[1].Keys[0] != "3" {
		t.Fatalf("form=%+v", form)
	}
	for _, option := range form.Options {
		if option.Current {
			t.Fatal("the cursor was on the free-text item, not on a listed one")
		}
	}
	if form.Multi || form.Next != nil {
		t.Fatal("single choice with next keys")
	}
	if (claudeAgent{}).ChatPromptForm([]string{"Q", "❯ 1. Type something."}, 80) != nil {
		t.Fatal("form with no listed option")
	}
}

func fixtureCols(t *testing.T, name string) int {
	t.Helper()
	for _, part := range strings.Split(path.Base(name), "-") {
		if cols, _, ok := strings.Cut(part, "x"); ok {
			if n, err := strconv.Atoi(cols); err == nil {
				return n
			}
		}
	}
	t.Fatalf("no size in %s", name)
	return 0
}

// An option's description is the model's text: a numbered list inside it must not
// stand in for the options, whose digits it would then press.
func TestClaudePromptFormNestedList(t *testing.T) {
	for name, rows := range map[string][]string{
		"restart in a description":   {"Pick", "❯ 1. Delete all files", "  2. Keep files", "     1. Keep everything", "     2. Explanation"},
		"after a blank row":          {"Pick", "❯ 1. Delete all files", "  2. Keep files", "     because", "", "     1. Keep everything"},
		"continues in a description": {"Pick", "❯ 1. Delete all files", "     3. Keep everything", "  2. Keep files"},
	} {
		if form := (claudeAgent{}).ChatPromptForm(rows, 80); form != nil {
			t.Errorf("%s: form %+v", name, form)
		}
	}
	// A list above the prompt (the plan) is replaced by the options below it.
	form := (claudeAgent{}).ChatPromptForm([]string{"  1. Add the method", "  2. Test it", "", " Proceed?", " ❯ 1. Yes", "   2. No"}, 80)
	if form == nil || len(form.Options) != 2 || form.Options[0].Label != "Yes" {
		t.Fatalf("form=%+v", form)
	}
}
