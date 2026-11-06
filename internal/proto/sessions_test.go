package proto

import (
	"encoding/json"
	"strings"
	"testing"
)

// The example of protocol §6.7, comments taken out.
const (
	sessionsListParams = `{"agents":["claude","codex"],"since":"2026-10-01T00:00:00Z","limit":200,"roots":{"claude":["~/.claude","~/.claude-profiles/*"],"codex":["~/.codex"]}}`
	sessionsListResult = `{"sessions":[{"agent":"claude","id":"8f3c2a…","cwd":"/home/u/proj","title":"修复登录页跳转…","startedAt":"2026-10-30T08:00:00Z","updatedAt":"2026-10-31T11:40:00Z","root":"/home/u/.claude-profiles/alt2","transcriptPath":"/home/u/.claude-profiles/alt2/projects/-home-u-proj/8f3c2a….jsonl"}]}`
)

func TestSessionsListVectors(t *testing.T) {
	var p SessionsListParams
	if err := json.Unmarshal([]byte(sessionsListParams), &p); err != nil {
		t.Fatal(err)
	}
	if e := p.Validate(); e != nil {
		t.Fatalf("the vector's params are invalid: %v", e)
	}
	if p.ListLimit() != 200 || len(p.RootsOf(AgentClaude)) != 2 || p.RootsOf(AgentCodex)[0] != "~/.codex" {
		t.Errorf("params %+v", p)
	}
	var r SessionsListResult
	if err := json.Unmarshal([]byte(sessionsListResult), &r); err != nil {
		t.Fatal(err)
	}
	out, _ := json.Marshal(r)
	if string(out) != sessionsListResult {
		t.Errorf("result encodes as\n%s\nwant\n%s", out, sessionsListResult)
	}
	if out, _ := json.Marshal(SessionsListResult{Sessions: []AgentSession{}}); string(out) != `{"sessions":[]}` {
		t.Errorf("no sessions encode as %s", out)
	}
}

func TestSessionsListValidate(t *testing.T) {
	empty := SessionsListParams{}
	if e := empty.Validate(); e != nil || empty.ListLimit() != DefaultSessionsLimit || empty.RootsOf(AgentClaude)[0] != "~/.claude" {
		t.Errorf("empty params: %v", e)
	}
	// An agent given no roots reads none.
	none := SessionsListParams{Roots: map[string][]string{AgentCodex: {}}}
	if e := none.Validate(); e != nil || len(none.RootsOf(AgentCodex)) != 0 {
		t.Errorf("no roots: %v", e)
	}
	for name, p := range map[string]SessionsListParams{
		"agent":         {Agents: []string{"gemini"}},
		"since":         {Since: "yesterday"},
		"negative":      {Limit: -1},
		"over":          {Limit: MaxSessionsLimit + 1},
		"roots agent":   {Roots: map[string][]string{"gemini": {"~/.gemini"}}},
		"relative root": {Roots: map[string][]string{AgentClaude: {".claude"}}},
		"empty root":    {Roots: map[string][]string{AgentClaude: {""}}},
		"control root":  {Roots: map[string][]string{AgentClaude: {"~/a\nb"}}},
		"tilde user":    {Roots: map[string][]string{AgentClaude: {"~root/.claude"}}},
		"many roots":    {Roots: map[string][]string{AgentClaude: make([]string, MaxSessionRoots+1)}},
	} {
		if e := p.Validate(); e == nil || e.Code != CodeInvalidParams {
			t.Errorf("%s: %v", name, e)
		}
	}
}

func TestSessionTitle(t *testing.T) {
	long := strings.Repeat("长", 100)
	for in, want := range map[string]string{
		"  Fix the\n\tlogin  redirect ": "Fix the login redirect",
		"a\x00b\x1bc\u202ed\u200be":     "abcde",
		long:                            strings.Repeat("长", MaxSessionTitleLen),
		"\n\n":                          "",
		strings.Repeat("ab ", 40):       strings.TrimSpace(strings.Repeat("ab ", 27)),
		strings.Repeat("x", 79) + " y":  strings.Repeat("x", 79),
	} {
		got := SessionTitle(in)
		if got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
		if n := len([]rune(got)); n > MaxSessionTitleLen {
			t.Errorf("%q: %d runes", in, n)
		}
	}
}

// The expected values were checked against tmux 3.4 by reading each name back;
// internal/helper's TestSessionNamesAndDirectoriesAreNotFormats does so still.
func TestTmuxLiteral(t *testing.T) {
	for in, want := range map[string]string{
		"plain":              "plain",
		"a#b":                "a##b",
		"a##b":               "a####b",
		"a#":                 "a##",
		"#(id)":              "##(id)",
		"#{session_id}":      "##{session_id}",
		"a#[x":               "a#[x",
		"a##[x":              "a##[x",
		"#[":                 "#[",
		"a#[#(id)":           "a#[##(id)",
		"#b#[c":              "##b#[c",
		"a#[x]#{session_id}": "a#[x]##{session_id}",
	} {
		if got := TmuxLiteral(in); got != want {
			t.Errorf("TmuxLiteral(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestTmuxPrinted's pairs are what the real tmux 3.4 prints for a path and that
// path. Other versions print every one of them as it is.
func TestTmuxPrinted(t *testing.T) {
	sep := NewTmuxSep()
	escaped := strings.ReplaceAll(sep, "$", `\$`)
	if escaped == sep || sep == NewTmuxSep() {
		t.Fatalf("separator %q", sep)
	}
	for _, tc := range []struct{ printed, path string }{
		{`\$x`, `$x`},
		{`\$_x`, `$_x`},
		{`\${x}`, `${x}`},
		{`a\$b`, `a$b`},
		{`\\$x`, `\$x`},
		{`\\\$x`, `\\$x`},
		{`$\$x`, `$$x`},
		{`\$\\$x`, `\$\$x`},
		{`$1`, `$1`},
		{`$$`, `$$`},
		{`a$`, `a$`},
		{`a$ b`, `a$ b`},
		{`$中`, `$中`},
		{`$\x`, `$\x`},
		{`\$1`, `\$1`},
		{`a\$`, `a\$`},
		{`\x`, `\x`},
		{`\033`, `\033`},
	} {
		if got := TmuxPrinted(tc.printed+escaped+"\n", sep); got != tc.path+sep+"\n" {
			t.Errorf("3.4 printed %q: %q, want %q", tc.printed, got, tc.path+sep+"\n")
		}
		if got := TmuxPrinted(tc.printed+sep+"\n", sep); got != tc.printed+sep+"\n" {
			t.Errorf("a version that escapes nothing printed %q: %q", tc.printed, got)
		}
	}
	// A path can look like another separator came back escaped, not like this one.
	other := strings.ReplaceAll(NewTmuxSep(), "$", `\$`)
	if got := TmuxPrinted(`\$x`+other+sep, sep); got != `\$x`+other+sep {
		t.Errorf("a path decided it: %q", got)
	}
}
