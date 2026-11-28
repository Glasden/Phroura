package delegation

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"phroura/internal/proto"
)

func TestParseBrief(t *testing.T) {
	for _, tt := range []struct {
		name, input, body string
		header            bool
		line              int
		msg               string
	}{
		{name: "prose", input: "Hello\n---\nbody", body: "Hello\n---\nbody"},
		{name: "horizontal rule", input: "---\n# Title\n", body: "---\n# Title\n"},
		{name: "colon prose", input: "Note: x\nmore prose", body: "Note: x\nmore prose"},
		{name: "no separator", input: "name: x\n", body: "name: x\n"},
		{name: "broken header is body", input: "name: x\nprose\n---\n", body: "name: x\nprose\n---\n"},
		{name: "valid", input: "preset: worker/impl\nname: task\nwrites: src/**, docs/\ncheck: echo a\ncheck: echo b\ncwd: sub\n---\n\n# Body\n\n", body: "# Body\n\n", header: true},
		{name: "valid worktree", input: "preset: impl\nworktree: feat-1\n---\nBody\n", body: "Body\n", header: true},
		{name: "valid worktree auto", input: "preset: impl\nworktree: auto\n---\nBody\n", body: "Body\n", header: true},
		{name: "CRLF", input: "name: task\r\n\r\n---\r\n\r\n\r\nBody\r\n", body: "\r\nBody\r\n", header: true},
		{name: "unknown", input: "preset: impl\nchek: test\n---\n", header: true, line: 2, msg: `unknown key "chek"`},
		{name: "duplicate", input: "name: one\n\nname: two\n---\n", header: true, line: 3, msg: `duplicate key "name"`},
		{name: "empty", input: "writes: \n---\n", header: true, line: 1, msg: `empty value for "writes"`},
		{name: "invalid writes", input: "name: task\nwrites: ../x\n---\n", header: true, line: 2, msg: `invalid writes pattern "../x": has a . or .. segment`},
		{name: "invalid name", input: "name: sp_task\n---\n", header: true, line: 1, msg: "invalid name"},
		{name: "invalid preset", input: "preset: a/b/c\n---\n", header: true, line: 1, msg: "invalid preset"},
		{name: "empty preset part", input: "preset: /b\n---\n", header: true, line: 1, msg: "invalid preset"},
		{name: "invalid check", input: "check: echo\tx\n---\n", header: true, line: 1, msg: "invalid check: has a tab, line break or other control character"},
		{name: "invalid worktree", input: "worktree: ../bad\n---\n", header: true, line: 1, msg: "invalid worktree name"},
		{name: "cwd and worktree", input: "cwd: sub\nworktree: feat\n---\n", header: true, line: 2, msg: "cannot set both cwd and worktree"},
		{name: "worktree and cwd", input: "worktree: auto\ncwd: sub\n---\n", header: true, line: 2, msg: "cannot set both cwd and worktree"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			b, err := ParseBrief([]byte(tt.input))
			if tt.line > 0 {
				var be *BriefError
				if !errors.As(err, &be) || be.Line != tt.line || be.Msg != tt.msg {
					t.Fatalf("error = %#v, want line %d %s", err, tt.line, tt.msg)
				}
				if be.Error() != fmt.Sprintf("brief line %d: %s", tt.line, tt.msg) {
					t.Fatal(be.Error())
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if b.Body != tt.body || b.HasHeader != tt.header {
				t.Fatalf("brief = %#v", b)
			}
			if tt.name == "valid" {
				if b.Preset != "worker/impl" || b.Name != "task" || !b.WritesSet || !reflect.DeepEqual(b.Writes, []string{"src/**", "docs/"}) || !reflect.DeepEqual(b.Checks, []string{"echo a", "echo b"}) || b.CWD != "sub" {
					t.Fatalf("fields = %#v", b)
				}
			}
			if tt.name == "valid worktree" && b.Worktree != "feat-1" {
				t.Fatalf("worktree = %q", b.Worktree)
			}
			if tt.name == "valid worktree auto" && b.Worktree != "auto" {
				t.Fatalf("worktree = %q", b.Worktree)
			}
		})
	}
	_, err := ParseBrief([]byte(strings.Repeat("check: true\n", proto.MaxDelegationChecks+1) + "---\n"))
	if err == nil {
		t.Fatal("excess checks accepted")
	}
}

// A brief with several problems reports all of them at once, in line order,
// each with its line, and limits with the actual size.
func TestParseBriefReportsEveryProblem(t *testing.T) {
	var writes []string
	for i := range 41 {
		writes = append(writes, fmt.Sprintf("src/f%d.ts", i))
	}
	writes[3] = "/abs"
	input := "preset: codex/impl\n" +
		"chek: x\n" +
		"writes: " + strings.Join(writes, ", ") + "\n" +
		"check: cd frontend && npx vitest run " + strings.Repeat("tests/unit/a.test.ts ", 120) + "\n" +
		strings.Repeat("check: true\n", proto.MaxDelegationChecks+2) +
		"---\nBody\n"
	_, err := ParseBrief([]byte(input))
	var errs BriefErrors
	if !errors.As(err, &errs) {
		t.Fatalf("error = %#v", err)
	}
	var got []string
	for _, e := range errs {
		got = append(got, fmt.Sprintf("%d %s", e.Line, e.Msg))
	}
	checkLen := len("cd frontend && npx vitest run " + strings.Repeat("tests/unit/a.test.ts ", 120))
	want := []string{
		`2 unknown key "chek"`,
		"3 writes has 41 patterns, at most 32; cover a directory with dir/**",
		`3 invalid writes pattern "/abs": absolute; make it relative to cwd`,
		fmt.Sprintf("4 invalid check: %d bytes, at most 1024; split it into several checks", checkLen-1),
		fmt.Sprintf("%d more than %d checks", 5+proto.MaxDelegationChecks, proto.MaxDelegationChecks),
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("errors:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if !strings.HasPrefix(err.Error(), "brief line 2: unknown key") || strings.Count(err.Error(), "\n") != len(want)-1 {
		t.Fatalf("Error() = %q", err.Error())
	}
	var first *BriefError
	if !errors.As(err, &first) || first.Line != 2 {
		t.Fatalf("errors.As(*BriefError) = %#v", first)
	}
}

func TestParseWrites(t *testing.T) {
	for _, tt := range []struct {
		input string
		valid bool
	}{
		{"src/**, docs/", true}, {"*", true}, {"a/**/b?.[ch]", true}, {"", false}, {"a,", false}, {",a", false}, {"a,,b", false}, {"/root", false}, {"../x", false}, {"a/./b", false}, {"a//b", false}, {"[", false}, {strings.Repeat("a", 257), false}, {strings.Repeat("a,", 32) + "b", false},
	} {
		t.Run(tt.input, func(t *testing.T) {
			_, err := ParseWrites(tt.input)
			if (err == nil) != tt.valid {
				t.Fatalf("valid=%v err=%v", tt.valid, err)
			}
			if err != nil {
				var be *BriefError
				if !errors.As(err, &be) || be.Line != 0 || !strings.HasPrefix(be.Error(), "brief: ") {
					t.Fatalf("error %v", err)
				}
			}
		})
	}
}

func TestNames(t *testing.T) {
	for _, tt := range []struct{ in, out string }{{"Hello, World!", "hello-world"}, {"中文", ""}, {" A___B.-C ", "a___b.-c"}, {"a / ! b", "a-b"}, {strings.Repeat("a", 31) + "---z", strings.Repeat("a", 31)}} {
		if got := Slug(tt.in); got != tt.out {
			t.Errorf("Slug(%q)=%q want %q", tt.in, got, tt.out)
		}
	}
	for _, tt := range []struct{ body, file, out string }{{"# A Task\n# Later", "x.md", "a-task"}, {"prose", "/tmp/Fix.Go.md", "fix.go"}, {"", "-", ""}, {"", "", ""}, {"# 中文", "fallback.md", ""}, {"# sp_task", "x.md", ""}, {"## nested\n# Real", "x.md", "real"}} {
		if got := DefaultName(tt.body, tt.file); got != tt.out {
			t.Errorf("DefaultName=%q want %q", got, tt.out)
		}
	}
}

const readonlyTail = `[phroura] When you stop, begin your final message with exactly one line:
  STATUS: done | STATUS: partial | STATUS: question | STATUS: failed
then a summary of at most three sentences, a blank line, and your full report.
If you start sub-agents, background tasks or other agents, write the STATUS line only after you have their results; messages before that must not start with STATUS.
If they do not resume you when they finish, wait for them in this turn.
If you need an answer or a file outside your scope, end your turn with STATUS: question.
Do not open a question dialog: nobody who can answer it is watching.
Scope: read-only; do not change any file. Changes are reported to the sender.`

func TestPromptGolden(t *testing.T) {
	if got := Tail(nil); got != readonlyTail {
		t.Fatalf("Tail:\n%s", got)
	}
	writeTail := strings.TrimSuffix(readonlyTail, "Scope: read-only; do not change any file. Changes are reported to the sender.") + "Scope: change only src/**, docs/. Changes elsewhere are reported to the sender."
	if got := Tail([]string{"src/**", "docs/"}); got != writeTail {
		t.Fatalf("Tail=%q", got)
	}
	want := "[phroura] Delegation \"task\", round 2. The sender sees only your final message.\n\n# Work\n\nchanged paths\n\n" + readonlyTail
	if got := Prompt("task", 2, "# Work\n\n", "changed paths", nil); got != want {
		t.Fatalf("Prompt=%q want %q", got, want)
	}
	want = "[phroura] Delegation \"task\", round 1. The sender sees only your final message.\n\nBody\n\n" + writeTail
	if got := Prompt("task", 1, "Body", "", []string{"src/**", "docs/"}); got != want {
		t.Fatalf("Prompt=%q", got)
	}
}

func TestChanges(t *testing.T) {
	if Changes(1, nil) != "" {
		t.Fatal("nonempty changes")
	}
	changes := make([]proto.DelegationChange, 63)
	for i := range changes {
		changes[i] = proto.DelegationChange{Status: "M", Path: fmt.Sprintf("file-%02d", i)}
	}
	got := Changes(4, changes)
	lines := strings.Split(got, "\n")
	if len(lines) != 62 || lines[0] != "[phroura] Computed by Phroura, not written by the sender: since round 4 these paths changed:" || lines[1] != "M file-00" || lines[60] != "M file-59" || lines[61] != "... and 3 more" {
		t.Fatalf("Changes=%s", got)
	}
}

func TestParseBriefReviews(t *testing.T) {
	valid, err := ParseBrief([]byte("preset: audit\nreviews: auth, \tgit-write , Store\ncheck: go test\n---\n\nbody\n"))
	if err != nil || !reflect.DeepEqual(valid.Reviews, []string{"auth", "git-write", "Store"}) || valid.Body != "body\n" {
		t.Fatalf("brief = %+v, %v", valid, err)
	}
	if names, err := ParseReviews("a,b,c,d,e,f,g,h"); err != nil || len(names) != 8 {
		t.Fatalf("eight names = %v, %v", names, err)
	}
	for _, test := range []struct {
		header string
		want   []string
	}{
		{"reviews: ", []string{`brief line 1: reviews has 0 names, want 1 to 8`}},
		{"reviews: a,b,c,d,e,f,g,h,i", []string{`brief line 1: reviews has 9 names, want 1 to 8`}},
		{"reviews: a, a,sp_bad,bad name,", []string{
			`brief line 1: duplicate review block name "a"`,
			`brief line 1: invalid review block name "sp_bad"`,
			`brief line 1: invalid review block name "bad name"`,
			`brief line 1: invalid review block name ""`,
		}},
		{"reviews: a\nreviews: b", []string{`brief line 2: duplicate key "reviews"`}},
		{"writes: a/**\nreviews: b\ncwd: /tmp\nworktree: auto", []string{
			"brief line 2: cannot set both reviews and writes",
			"brief line 3: cannot set both reviews and cwd",
			"brief line 4: cannot set both cwd and worktree",
			"brief line 4: cannot set both reviews and worktree",
		}},
		{"reviews: bad name\nwrites: ", []string{
			`brief line 1: invalid review block name "bad name"`,
			`brief line 2: empty value for "writes"`,
			"brief line 2: cannot set both reviews and writes",
		}},
	} {
		t.Run(test.header, func(t *testing.T) {
			_, err := ParseBrief([]byte(test.header + "\n---\nbody"))
			if err == nil || err.Error() != strings.Join(test.want, "\n") {
				t.Fatalf("error = %v, want %v", err, test.want)
			}
		})
	}
}
