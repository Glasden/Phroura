package helper

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path"
	"reflect"
	"strings"
	"testing"

	"phroura/internal/proto"
)

func TestClaudePromptFixtures(t *testing.T) {
	entries, err := os.ReadDir("testdata/chat/prompt")
	if err != nil {
		t.Fatal(err)
	}
	entries = filterLegacyPromptFixtures(entries)
	if len(entries) != 7 {
		t.Fatalf("got %d fixtures", len(entries))
	}
	for _, entry := range entries {
		t.Run(entry.Name(), func(t *testing.T) {
			name := strings.TrimSuffix(entry.Name(), ".txt")
			_, expectation, ok := strings.Cut(name, "-80x24-")
			if !ok {
				t.Fatal("invalid fixture name")
			}
			wantFirst, wantLast, wantOpen := 0, -1, strings.HasPrefix(expectation, "open-")
			if wantOpen {
				if n, err := fmt.Sscanf(expectation, "open-%d-%d", &wantFirst, &wantLast); err != nil || n != 2 {
					t.Fatal("invalid open fixture name")
				}
			} else if expectation != "closed-none" {
				if n, err := fmt.Sscanf(expectation, "closed-%d", &wantLast); err != nil || n != 1 {
					t.Fatal("invalid closed fixture name")
				}
			}
			raw, err := os.ReadFile(path.Join("testdata/chat/prompt", entry.Name()))
			if err != nil {
				t.Fatal(err)
			}
			lines := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
			if len(lines) != 24 {
				t.Fatalf("got %d screen rows", len(lines))
			}
			last := -1
			for i, line := range lines {
				if strings.TrimSpace(line) != "" {
					last = i
				}
			}
			first, open := (claudeAgent{}).LocatePrompt(lines, 80)
			if last != wantLast || open != wantOpen || open && first != wantFirst {
				t.Fatalf("got first=%d last=%d open=%v, want %d %d %v", first, last, open, wantFirst, wantLast, wantOpen)
			}
		})
	}
}

func TestClaudePromptEdges(t *testing.T) {
	line := strings.Repeat("─", 80)
	for _, tc := range []struct {
		name  string
		lines []string
		first int
		open  bool
	}{
		{"trailing whitespace", []string{"history", line + " \t", "Do you want", "  "}, 1, true},
		{"cols minus one", []string{"history", strings.Repeat("─", 79), "Would you like"}, 1, true},
		{"short line", []string{"history", strings.Repeat("─", 78), "Enter to select"}, 0, true},
		{"empty", nil, 0, false},
		{"whitespace", []string{"  ", "\t"}, 0, false},
		{"marker above first", []string{"Esc to cancel", line, "idle input", line}, 1, false},
		{"topmost line", []string{"history", line, "question", line, "Exit plan mode?"}, 1, true},
		{"leading space is not a line", []string{"history", " " + line, "Do you want"}, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			first, open := (claudeAgent{}).LocatePrompt(tc.lines, 80)
			if first != tc.first || open != tc.open {
				t.Fatalf("got %d %v, want %d %v", first, open, tc.first, tc.open)
			}
		})
	}
}

func TestChatPromptServe(t *testing.T) {
	const sentinel = "PRIVATE_PROMPT_SENTINEL_69831"
	first := 1
	for _, tc := range []struct {
		name, output, failure, agent string
		missing, noTmux              bool
		code                         int
		want                         proto.ChatPromptResult
	}{
		{name: "open", output: "80 24 0 100\n" + sentinel + "\n" + strings.Repeat("─", 80) + "\nDo you want\n\n", want: proto.ChatPromptResult{Open: true, First: &first, Last: 2, Cols: 80, Rows: 24}},
		{name: "closed", output: "80 24 0 100\n" + sentinel + "\n\n", want: proto.ChatPromptResult{Last: 0, Cols: 80, Rows: 24}},
		{name: "blank", output: "80 24 0 100\n \n\n", want: proto.ChatPromptResult{Last: -1, Cols: 80, Rows: 24}},
		{name: "in mode", output: "80 24 1 100\nDo you want\n", want: proto.ChatPromptResult{Last: 0, Cols: 80, Rows: 24, InMode: true}},
		{name: "not found", missing: true, code: proto.CodeNotFound},
		{name: "no tmux", noTmux: true, code: proto.CodeUnsupported},
		{name: "codex unsupported", agent: proto.AgentCodex, code: proto.CodeUnsupported},
		{name: "unknown adapter", agent: "future", code: proto.CodeUnsupported},
		{name: "lookup failure", failure: "has-session", code: proto.CodeInternalError},
		{name: "capture failure", failure: "display-message", code: proto.CodeInternalError},
		{name: "missing header", output: sentinel, code: proto.CodeInternalError},
		{name: "bad header", output: "80 nope 0 100\n" + sentinel, code: proto.CodeInternalError},
		{name: "extra field", output: "80 24 0 100 1\n" + sentinel, code: proto.CodeInternalError},
		{name: "negative size", output: "-80 24 0 100\n" + sentinel, code: proto.CodeInternalError},
		{name: "zero size", output: "80 0 0 100\n" + sentinel, code: proto.CodeInternalError},
		{name: "missing pid", output: "80 24 0\n" + sentinel, code: proto.CodeInternalError},
		{name: "zero pid", output: "80 24 0 0\n" + sentinel, code: proto.CodeInternalError},
		{name: "bad pid", output: "80 24 0 nope\n" + sentinel, code: proto.CodeInternalError},
		{name: "bad mode", output: "80 24 2 100\n" + sentinel, code: proto.CodeInternalError},
		{name: "overflow size", output: strings.Repeat("9", 30) + " 24 0 100\n" + sentinel, code: proto.CodeInternalError},
		{name: "extra rows", output: "80 1 0 100\none\ntwo\n", code: proto.CodeInternalError},
		{name: "invalid utf8", output: "80 24 0 100\n\xff", code: proto.CodeInternalError},
		{name: "oversize", output: "80 24 0 100\n" + strings.Repeat("x", maxChatPromptBytes), code: proto.CodeInternalError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := testMethodEnv(t)
			output := path.Join(t.TempDir(), "screen")
			writeTestFile(t, output, tc.output)
			calls := path.Join(t.TempDir(), "calls")
			script := "printf '%s\\n' \"$@\" >> " + shellQuote(calls) + "\n" +
				"case \"$4\" in\n-V) echo 'tmux 3.4';;\nhas-session) "
			switch {
			case tc.missing:
				script += "echo \"can't find session: ph-missing-1\"; exit 1"
			case tc.failure == "has-session":
				script += "echo " + shellQuote(sentinel) + "; exit 1"
			default:
				script += "exit 0"
			}
			script += ";;\ndisplay-message) "
			if tc.failure == "display-message" {
				script += "echo " + shellQuote(sentinel) + "; exit 1"
			} else {
				script += "/bin/cat " + shellQuote(output)
			}
			script += ";;\n*) exit 2;;\nesac\n"
			runner := searchFakeRunner(t, script)
			if !tc.noTmux {
				env.LookPath = func(name string) (string, error) {
					if name == "tmux" {
						return runner.env.LookPath(name)
					}
					return "", exec.ErrNotFound
				}
			}
			peer := newServePeer(t, env, "--tmux-socket", runner.socket)
			peer.hello(t)
			agent := tc.agent
			if agent == "" {
				agent = proto.AgentClaude
			}
			var got proto.ChatPromptResult
			err := peer.call(proto.MethodChatPrompt, proto.ChatPromptParams{Session: "ph-missing-1", Agent: agent}, &got)
			if tc.code != 0 {
				e := requireCode(t, err, tc.code)
				if strings.Contains(e.Message, sentinel) || tc.code == proto.CodeInternalError && e.Message != "tmux prompt capture failed" {
					t.Fatal("capture error disclosed command data")
				}
			} else {
				want := tc.want
				if want.Open {
					if !proto.ValidChatToken(got.ID) {
						t.Fatalf("expected valid prompt ID when open, got %q", got.ID)
					}
					want.ID = got.ID
				}
				if err != nil || !reflect.DeepEqual(got, want) {
					t.Fatalf("got %+v, err=%v, want %+v", got, err, want)
				}
				raw, _ := json.Marshal(got)
				if strings.Contains(string(raw), sentinel) || strings.Contains(string(raw), "Do you want") {
					t.Fatal("screen disclosed in result")
				}
				invoked, err := os.ReadFile(calls)
				if err != nil {
					t.Fatal(err)
				}
				sequence := "display-message\n-p\n-t\n=ph-missing-1:\n#{pane_width} #{pane_height} #{pane_in_mode} #{pane_pid}\n;\ncapture-pane\n-p\n-t\n=ph-missing-1:\n"
				if !strings.Contains(string(invoked), "-u\n-S\n"+runner.socket+"\n"+sequence) {
					t.Fatal("capture did not atomically read dimensions and screen on the selected socket")
				}
			}
			if peer.logs.String() != "" {
				t.Fatal("capture produced serve diagnostics")
			}
		})
	}
}

func TestChatPromptServeInvalidParams(t *testing.T) {
	peer := newServePeer(t, testMethodEnv(t))
	peer.hello(t)
	for _, params := range []any{nil, map[string]any{"session": 1, "agent": "claude"}, proto.ChatPromptParams{Session: "bad:name", Agent: "claude"}, proto.ChatPromptParams{Session: "", Agent: "claude"}} {
		requireCode(t, peer.call(proto.MethodChatPrompt, params, nil), proto.CodeInvalidParams)
	}
}

// Claude Code 2.1.319, 120 columns; reduced screen captures from spike S12.
func TestClaudeModelPromptScreens(t *testing.T) {
	modelLine := strings.Repeat("▔", 98) + " ◐ medium · /effort ▔"
	effortLine := strings.Repeat("▔", 120)
	selectorLine := strings.Repeat("▔", 18) + " tmux focus-events off · add 'set -g focus-events on' to ~/.tmux.conf and reattach for focus tracking ▔"
	for _, tc := range []struct {
		name, screen string
		first        int
		open         bool
	}{
		{"switch model", "✻ Baked for 0s · done 4:37 AM\n" + modelLine + "\n   Switch model?\n   Your next response will be slower and use more tokens\n   This conversation is cached for the current model. Switching to Opus 5.5 means the full history gets re-read.\n   ❯ 1. Yes, switch to Opus 5.5\n     2. No, go back", 1, true},
		{"change effort", "previous conversation\n" + effortLine + "\n   Change effort level?\n   Your next response will be slower and use more tokens\n   This conversation is cached for the current effort level. Switching to low means the full history gets re-read.\n   ❯ 1. Yes, switch to low\n     2. No, go back", 1, true},
		{"selector", "previous conversation\n" + selectorLine + " \t\n Select model\n Esc to cancel", 1, true},
		{"line without marker", "previous conversation\n" + modelLine + "\nidle input", 1, false},
		{"seven overscores", "previous conversation\n" + strings.Repeat("▔", 7) + " label ▔\nSwitch model?", 0, true},
		{"missing final overscore", "previous conversation\n" + strings.Repeat("▔", 8) + " label\nChange effort level?", 0, true},
		{"leading space", "previous conversation\n " + effortLine + "\nSwitch model?", 0, true},
		{"marker above overscore", "Switch model?\n" + effortLine + "\nidle input", 1, false},
		{"horizontal then overscore", "previous conversation\n" + strings.Repeat("─", 120) + "\n" + effortLine + "\nSwitch model?", 1, true},
		{"overscore then horizontal", "previous conversation\n" + effortLine + "\n" + strings.Repeat("─", 120) + "\nChange effort level?", 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			first, open := (claudeAgent{}).LocatePrompt(strings.Split(tc.screen, "\n"), 120)
			if first != tc.first || open != tc.open {
				t.Fatalf("got first=%d open=%v, want %d %v", first, open, tc.first, tc.open)
			}
		})
	}
}

func filterLegacyPromptFixtures(entries []os.DirEntry) []os.DirEntry {
	var fixtures []os.DirEntry
	for _, entry := range entries {
		if !entry.IsDir() && strings.Contains(entry.Name(), "-80x24-") {
			fixtures = append(fixtures, entry)
		}
	}
	return fixtures
}

func TestClaudeSelfStatePromptFixtures(t *testing.T) {
	const root = "testdata/chat/prompt/self-state"
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 16 {
		t.Fatalf("got %d fixtures, want 16", len(entries))
	}
	for _, entry := range entries {
		t.Run(entry.Name(), func(t *testing.T) {
			_, expectation, ok := strings.Cut(strings.TrimSuffix(entry.Name(), ".txt"), "-100x30-")
			state, expectation, stateOK := strings.Cut(expectation, "-")
			if !ok || !stateOK {
				t.Fatal("invalid fixture name")
			}
			wantFirst, wantLast := 0, -1
			wantOpen := strings.HasPrefix(expectation, "open-")
			if wantOpen {
				if n, err := fmt.Sscanf(expectation, "open-%d-%d", &wantFirst, &wantLast); err != nil || n != 2 {
					t.Fatal("invalid open fixture name")
				}
			} else if n, err := fmt.Sscanf(expectation, "closed-%d", &wantLast); err != nil || n != 1 {
				t.Fatal("invalid closed fixture name")
			}
			data, err := os.ReadFile(path.Join(root, entry.Name()))
			if err != nil {
				t.Fatal(err)
			}
			lines := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
			if len(lines) != 30 {
				t.Fatalf("got %d rows, want 30", len(lines))
			}
			last := -1
			for i, line := range lines {
				if strings.TrimSpace(line) != "" {
					last = i
				}
			}
			first, open := (claudeAgent{}).LocateStatePrompt(lines, 100, state)
			if last != wantLast || open != wantOpen || open && first != wantFirst {
				t.Fatalf("got first=%d last=%d open=%v, want %d %d %v", first, last, open, wantFirst, wantLast, wantOpen)
			}
		})
	}
}

func TestClaudeSelfStatePromptEdges(t *testing.T) {
	rule := strings.Repeat("─", 80)
	for _, tc := range []struct {
		name, state string
		lines       []string
		first       int
		open        bool
	}{
		{"waiting without marker", "waiting", []string{"history", rule, "Submit answers"}, 1, true},
		{"running with marker", "running", []string{rule, "Do you want"}, 0, false},
		{"idle with marker", "idle", []string{rule, "Do you want"}, 0, false},
		{"shell composer", "waiting", []string{rule, "! command", rule}, 0, false},
		{"composer after earlier rules", "waiting", []string{rule, "history", rule, "❯", rule}, 0, false},
		{"only last pair counts", "waiting", []string{rule, "❯", rule, "question", rule}, 0, true},
		// Claude 2.1.323 lets a label into the composer's upper rule.
		{"composer under a tag", "waiting", []string{rule, "history", strings.Repeat("─", 68) + " ultracode ─", "❯", rule}, 0, false},
		{"composer under the history", "waiting", []string{"history", "─── History 3/12 " + strings.Repeat("─", 63), "❯ an old prompt", rule}, 0, false},
		{"composer under a wide name", "waiting", []string{"history", strings.Repeat("─", 73) + " 文档 ─  ", "❯", rule}, 0, false},
		{"label not set off", "waiting", []string{"history", strings.Repeat("─", 70) + "ultracode─", "❯", rule}, 3, true},
		{"labeled rule over no composer", "waiting", []string{rule, "history", strings.Repeat("─", 68) + " ultracode ─", "question", rule}, 0, true},
		{"labeled rule below the last full rule", "waiting", []string{rule, "❯", strings.Repeat("─", 68) + " ultracode ─"}, 0, true},
		{"partial overscore", "waiting", []string{"history", strings.Repeat("x", 78) + "▔", "Submit"}, 1, true},
		{"no top line", "waiting", []string{"Submit"}, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			first, open := (claudeAgent{}).LocateStatePrompt(tc.lines, 80, tc.state)
			if first != tc.first || open != tc.open {
				t.Fatalf("got %d %v, want %d %v", first, open, tc.first, tc.open)
			}
		})
	}
	if _, open := (claudeAgent{}).LocatePrompt([]string{rule, "Ready to submit your answers?"}, 80); !open {
		t.Fatal("legacy submit marker was not recognized")
	}
}
