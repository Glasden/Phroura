package helper

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"phroura/internal/proto"
)

type chatReadyProc struct {
	pid, parent, pgrp, tpgid int
	comm                     string
	argv                     []string
}

// A send to Claude reads the screen with the pane's three fields. This one shows no
// input box.
const claudeBlankScreen = " 80 4 0 0 0\n\n\n\n\n"

func writeChatReadyProcs(t *testing.T, root string, processes []chatReadyProc) {
	t.Helper()
	for _, process := range processes {
		dir := path.Join(root, strconv.Itoa(process.pid))
		stat := fmt.Sprintf("%d (%s) S %d %d 100 34817 %d 0 0\n", process.pid, process.comm, process.parent, process.pgrp, process.tpgid)
		writeTestFile(t, path.Join(dir, "stat"), stat)
		argv := process.argv
		if argv == nil {
			argv = []string{process.comm}
		}
		writeTestFile(t, path.Join(dir, "cmdline"), strings.Join(argv, "\x00")+"\x00")
	}
}

func TestChatReadyServe(t *testing.T) {
	const sentinel = "CHAT_READY_PRIVATE_SENTINEL_48372"
	const codexComposer = "\n\n\n\n\x1b[1m›\x1b[0m \x1b[2mAsk Codex to do anything\x1b[0m\n\n\n\n"
	ready := proto.ChatReadyResult{Ready: true}
	noAgent := proto.ChatReadyResult{Reason: proto.ChatReadyNoAgent}
	background := proto.ChatReadyResult{Reason: proto.ChatReadyBackground}
	inMode := proto.ChatReadyResult{Reason: proto.ChatReadyInMode}
	composer := proto.ChatReadyResult{Reason: proto.ChatReadyComposer}
	draft := proto.ChatReadyResult{Reason: proto.ChatReadyDraft}
	images := proto.ChatReadyResult{Reason: proto.ChatReadyImages}
	claudePane := regexp.MustCompile(`^[0-9]+ [01] [01]\n$`)
	claudeScreen := func(name, cursor string) string {
		return "100 0 0 100 30 " + cursor + "\n" + claudeReadyScreen(t, name)
	}
	codexRunning := strings.Replace(codexComposer, "\n", "• Working (1s • esc to interrupt)\n", 1)
	codexPrompt := strings.Replace(codexComposer, "Ask Codex to do anything", "Select an answer", 1)
	codex := []chatReadyProc{{100, 1, 100, 200, "bash", nil}, {200, 100, 200, 200, "codex", nil}}
	for _, tc := range []struct {
		name, output, failure, agent string
		missing, noTmux, interrupt   bool
		images                       int
		selfState                    string
		procs                        []chatReadyProc
		files                        map[string]string
		remove                       string
		code                         int
		want                         proto.ChatReadyResult
	}{
		{name: "ready", want: ready},
		{name: "claude interrupt", interrupt: true, want: ready},
		{name: "claude empty box", output: claudeScreen("empty", "2 27 0"), want: ready},
		{name: "claude draft", output: claudeScreen("draft", "13 27 0"), want: draft},
		{name: "claude restored prompt", output: claudeScreen("restored", "16 27 0"), want: draft},
		{name: "claude shell mode", output: claudeScreen("bash-mode", "2 27 0"), want: composer},
		// Without the screen neither the draft nor shell mode can be ruled out (fail closed).
		{name: "claude capture shorter than pane", output: "100 0 0 100 31 13 27 0\n" + claudeReadyScreen(t, "draft"), want: composer},
		{name: "claude cursor out of bounds", output: "100 0 0 100 30 13 30 0\n" + claudeReadyScreen(t, "draft"), want: ready},
		{name: "claude mode before draft", output: "100 1 0 100 30 13 27 0\n" + claudeReadyScreen(t, "draft"), want: inMode},
		{name: "claude image ready", images: 1, output: claudeScreen("image-one", "12 27 0"), want: ready},
		{name: "claude image missing", images: 2, output: claudeScreen("image-one", "12 27 0"), want: images},
		{name: "claude image empty box", images: 1, output: claudeScreen("empty", "2 27 0"), want: images},
		{name: "claude image unrecognized box", images: 1, output: claudeScreen("bash-mode", "2 27 0"), want: composer},
		{name: "claude images wrapped", images: 10, output: claudeScreen("images-wrapped", "20 27 0"), want: ready},
		{name: "claude image and text ready", images: 1, output: claudeScreen("image-and-text", "12 27 0"), want: ready},
		{name: "claude image and text draft", output: claudeScreen("image-and-text", "12 27 0"), want: draft},
		{name: "claude image path is text", images: 1, output: claudeScreen("image-path-text", "12 27 0"), want: images},
		{name: "claude image screen unavailable", images: 1, output: "100 0 0 100 31 12 27 0\n" + claudeReadyScreen(t, "image-one"), want: composer},
		{name: "claude image cursor out of bounds", images: 1, output: "100 0 0 100 30 12 30 0\n" + claudeReadyScreen(t, "image-one"), want: images},
		{name: "claude mode before images", images: 1, output: "100 1 0 100 30 2 27 0\n" + claudeReadyScreen(t, "empty"), want: inMode},
		{name: "claude no agent before images", images: 1, procs: []chatReadyProc{{100, 1, 100, 100, "bash", nil}}, want: noAgent},
		{name: "claude background before images", images: 1, files: map[string]string{"200/stat": "200 (claude) S 100 300 100 34817 200\n"}, want: background},
		{name: "claude running before images", images: 1, selfState: "busy", output: claudeScreen("empty", "2 27 0"), want: proto.ChatReadyResult{Reason: proto.ChatReadyRunning}},
		{name: "claude waiting before images", images: 1, selfState: "waiting", output: claudeScreen("empty", "2 27 0"), want: proto.ChatReadyResult{Reason: proto.ChatReadyWaiting}},
		{name: "claude idle image ready", images: 1, selfState: "idle", output: claudeScreen("image-one", "12 27 0"), want: ready},
		// Ultracode labels the rule above the box (Claude Code 2.1.323).
		{name: "claude ultracode images ready", images: 2, output: claudeScreen("ultracode-images", "23 27 1"), want: ready},
		{name: "claude ultracode image missing", images: 3, output: claudeScreen("ultracode-images", "23 27 1"), want: images},
		{name: "claude ultracode images and text ready", images: 2, output: claudeScreen("ultracode-images-and-text", "37 27 1"), want: ready},
		{name: "claude ultracode draft", output: claudeScreen("ultracode-images-and-text", "37 27 1"), want: draft},
		{name: "claude ultracode empty", output: claudeScreen("ultracode-empty", "2 27 1"), want: ready},
		{name: "claude interrupt reads no screen", interrupt: true, output: "100 0 0\n", want: ready},
		{name: "codex ready", agent: proto.AgentCodex, procs: codex, output: "100 0 0 80 8 2 4 1\n" + codexComposer, want: ready},
		{name: "codex running", agent: proto.AgentCodex, procs: codex, output: "100 0 0 80 8 2 4 1\n" + codexRunning, want: proto.ChatReadyResult{Reason: proto.ChatReadyRunning}},
		{name: "codex interrupt running", agent: proto.AgentCodex, procs: codex, interrupt: true, output: "100 0 0 80 8 2 4 1\n" + codexRunning, want: ready},
		{name: "codex interrupt idle", agent: proto.AgentCodex, procs: codex, interrupt: true, output: "100 0 0 80 8 2 4 1\n" + codexComposer, want: proto.ChatReadyResult{Reason: proto.ChatReadyIdle}},
		{name: "codex interrupt prompt", agent: proto.AgentCodex, procs: codex, interrupt: true, output: "100 0 0 80 8 2 4 1\n" + codexPrompt, want: composer},
		{name: "codex images unsupported", agent: proto.AgentCodex, images: 1, procs: codex, code: proto.CodeUnsupported},
		{name: "codex draft", agent: proto.AgentCodex, procs: codex, output: "100 0 0 80 8 2 4 1\n" + strings.Replace(codexComposer, "\x1b[2mAsk Codex to do anything\x1b[0m", sentinel, 1), want: composer},
		{name: "codex hidden cursor", agent: proto.AgentCodex, procs: codex, output: "100 0 0 80 8 2 4 0\n" + codexComposer, want: composer},
		{name: "codex cursor out of bounds", agent: proto.AgentCodex, procs: codex, output: "100 0 0 80 8 80 4 1\n" + codexComposer, want: composer},
		{name: "codex cursor on a different row", agent: proto.AgentCodex, procs: codex, output: "100 0 0 80 8 2 3 1\n" + codexComposer, want: composer},
		{name: "codex capture shorter than pane", agent: proto.AgentCodex, procs: codex, output: "100 0 0 80 9 2 4 1\n" + codexComposer, want: composer},
		{name: "codex mode before composer", agent: proto.AgentCodex, procs: codex, output: "100 1 0 80 8 2 4 0\n" + codexComposer, want: inMode},
		{name: "codex background before composer", agent: proto.AgentCodex, procs: codex, files: map[string]string{"100/stat": "100 (bash) S 1 100 100 34817 100\n"}, output: "100 0 0 80 8 2 4 0\n" + codexComposer, want: background},
		{name: "in mode", output: "100 1 0\n", want: inMode},
		{name: "dead", output: "100 0 1\n", want: noAgent},
		{name: "no agent", procs: []chatReadyProc{{100, 1, 100, 100, "bash", nil}}, want: noAgent},
		{name: "different kind", procs: []chatReadyProc{{100, 1, 100, 200, "bash", nil}, {200, 100, 200, 200, "codex", nil}}, want: noAgent},
		{name: "background", files: map[string]string{"200/stat": "200 (claude) S 100 300 100 34817 200\n"}, want: background},
		{name: "wrapper same group", procs: []chatReadyProc{{100, 1, 100, 300, "bash", nil}, {300, 100, 300, 300, "wrapper", nil}, {400, 300, 300, 300, "claude", nil}}, want: ready},
		{name: "wrapper sets agent foreground", procs: []chatReadyProc{{100, 1, 100, 400, "bash", nil}, {300, 100, 300, 400, "wrapper", nil}, {400, 300, 400, 400, "claude", nil}}, want: ready},
		{name: "pane itself agent", procs: []chatReadyProc{{100, 1, 100, 100, "claude", nil}, {200, 100, 200, 100, "codex", nil}}, want: ready},
		{name: "script agent", procs: []chatReadyProc{{100, 1, 100, 200, "bash", nil}, {200, 100, 200, 200, "node", []string{"node", "/modules/@anthropic-ai/claude-code/cli.js"}}}, want: ready},
		{name: "comm with spaces and closing parentheses", procs: []chatReadyProc{{100, 1, 100, 200, "shell ) (odd))", nil}, {200, 100, 200, 200, "claude", nil}}, want: ready},
		{name: "mode before dead and background", output: "100 1 1\n", remove: "100/stat", want: inMode},
		{name: "mode before missing agent", output: "100 1 0\n", procs: []chatReadyProc{}, want: inMode},
		{name: "dead before process failure", output: "100 0 1\n", procs: []chatReadyProc{}, want: noAgent},
		{name: "no agent before background", procs: []chatReadyProc{{100, 1, 100, 500, "bash", nil}, {200, 100, 200, 500, "codex", nil}}, want: noAgent},
		{name: "nearest kind before matching descendant", procs: []chatReadyProc{{100, 1, 100, 300, "bash", nil}, {200, 100, 200, 300, "codex", nil}, {300, 200, 300, 300, "claude", nil}}, want: noAgent},
		{name: "lower pid breaks tie", procs: []chatReadyProc{{100, 1, 100, 300, "bash", nil}, {200, 100, 200, 300, "codex", nil}, {300, 100, 300, 300, "claude", nil}}, want: noAgent},
		{name: "missing session", missing: true, code: proto.CodeNotFound},
		{name: "no tmux", noTmux: true, code: proto.CodeUnsupported},
		{name: "unsupported agent", agent: proto.AgentGemini, code: proto.CodeUnsupported},
		{name: "unknown agent", agent: "future", code: proto.CodeUnsupported},
		{name: "lookup failure", failure: "has-session", code: proto.CodeInternalError},
		{name: "display failure", failure: "display-message", code: proto.CodeInternalError},
		{name: "empty output", output: "\n", code: proto.CodeInternalError},
		{name: "too few fields", output: "100 0\n", code: proto.CodeInternalError},
		{name: "too many fields", output: "100 0 0 0\n", code: proto.CodeInternalError},
		{name: "multiple lines", output: "100 0 0\n100 0 0\n", code: proto.CodeInternalError},
		{name: "positive sign", output: "+100 0 0\n", code: proto.CodeInternalError},
		{name: "negative sign", output: "100 -0 0\n", code: proto.CodeInternalError},
		{name: "signed dead", output: "100 0 +0\n", code: proto.CodeInternalError},
		{name: "nondecimal", output: "0x64 0 0\n", code: proto.CodeInternalError},
		{name: "zero pid", output: "0 0 0\n", code: proto.CodeInternalError},
		{name: "invalid mode", output: "100 2 0\n", code: proto.CodeInternalError},
		{name: "invalid dead", output: "100 0 2\n", code: proto.CodeInternalError},
		{name: "overflow", output: strings.Repeat("9", 30) + " 0 0\n", code: proto.CodeInternalError},
		{name: "oversize output", output: strings.Repeat("1", 1025), code: proto.CodeInternalError},
		{name: "pane stat missing", remove: "100/stat", code: proto.CodeInternalError},
		{name: "agent stat missing", remove: "200/stat", want: noAgent},
		{name: "unrelated stat missing", procs: []chatReadyProc{{100, 1, 100, 200, "bash", nil}, {200, 100, 200, 200, "claude", nil}, {300, 1, 300, 300, "sh", nil}}, remove: "300/stat", want: ready},
		{name: "unrelated malformed stat still fails", procs: []chatReadyProc{{100, 1, 100, 200, "bash", nil}, {200, 100, 200, 200, "claude", nil}, {300, 1, 300, 300, "sh", nil}}, files: map[string]string{"300/stat": "malformed"}, code: proto.CodeInternalError},
		{name: "intermediate cmdline missing prunes descendants", procs: []chatReadyProc{{100, 1, 100, 300, "bash", nil}, {200, 100, 200, 300, "wrapper", nil}, {300, 200, 300, 300, "claude", nil}}, remove: "200/cmdline", want: noAgent},
		// 200 could be an agent run by an interpreter, nearer than 400 by the lowest PID.
		{name: "agent after a missing cmdline is not known to be the nearest", procs: []chatReadyProc{{100, 1, 100, 400, "bash", nil}, {200, 100, 200, 400, "wrapper", nil}, {300, 200, 300, 400, "codex", nil}, {400, 100, 400, 400, "claude", nil}}, remove: "200/cmdline", code: proto.CodeInternalError},
		{name: "missing cmdline before a background agent", procs: []chatReadyProc{{100, 1, 100, 300, "bash", nil}, {200, 100, 200, 300, "wrapper", nil}, {300, 200, 300, 300, "codex", nil}, {400, 100, 400, 300, "claude", nil}}, remove: "200/cmdline", code: proto.CodeInternalError},
		{name: "missing cmdline after the agent decides nothing", procs: []chatReadyProc{{100, 1, 100, 200, "bash", nil}, {200, 100, 200, 200, "claude", nil}, {300, 100, 300, 200, "wrapper", nil}}, remove: "300/cmdline", want: ready},
		{name: "missing pane process", output: "999 0 0\n", code: proto.CodeInternalError},
		{name: "stat missing closing parenthesis", files: map[string]string{"100/stat": "100 (shell odd S 1 100 100 34817 200\n"}, code: proto.CodeInternalError},
		{name: "stat wrong pid", files: map[string]string{"200/stat": "300 (claude) S 100 200 100 34817 200\n"}, code: proto.CodeInternalError},
		{name: "stat too short with parentheses", files: map[string]string{"100/stat": "100 (shell ) odd)) S 1 100\n"}, code: proto.CodeInternalError},
		{name: "stat signed group", files: map[string]string{"200/stat": "200 (claude) S 100 +200 100 34817 200\n"}, code: proto.CodeInternalError},
		{name: "stat invalid foreground", files: map[string]string{"100/stat": "100 (bash) S 1 100 100 34817 unknown\n"}, code: proto.CodeInternalError},
		{name: "stat invalid parent", files: map[string]string{"200/stat": "200 (claude) S -100 200 100 34817 200\n"}, code: proto.CodeInternalError},
		{name: "stat invalid session", files: map[string]string{"200/stat": "200 (claude) S 100 200 unknown 34817 200\n"}, code: proto.CodeInternalError},
		{name: "stat invalid tty", files: map[string]string{"100/stat": "100 (bash) S 1 100 100 unknown 200\n"}, code: proto.CodeInternalError},
		{name: "stat invalid state", files: map[string]string{"200/stat": "200 (claude) unknown 100 200 100 34817 200\n"}, code: proto.CodeInternalError},
		{name: "stat missing comm boundary", files: map[string]string{"200/stat": "200 (claude)S 100 200 100 34817 200\n"}, code: proto.CodeInternalError},
		{name: "stat overflow", files: map[string]string{"200/stat": "200 (claude) S 100 " + strings.Repeat("9", 30) + " 100 34817 200\n"}, code: proto.CodeInternalError},
		{name: "stat oversize", files: map[string]string{"100/stat": "100 (bash) S 1 100 100 34817 200 " + strings.Repeat("0", maxStatSize)}, code: proto.CodeInternalError},
		{name: "no controlling tty", files: map[string]string{"100/stat": "100 (bash) S 1 100 100 0 -1\n"}, want: background},
		{name: "zero groups never ready", procs: []chatReadyProc{{100, 1, 0, 0, "claude", nil}}, want: background},
		{name: "unreadable cmdline cannot hide nearer agent", remove: "100/cmdline", code: proto.CodeInternalError},
		{name: "unterminated cmdline", files: map[string]string{"100/cmdline": "bash"}, code: proto.CodeInternalError},
		{name: "oversize intermediate cmdline", procs: []chatReadyProc{{100, 1, 100, 300, "bash", nil}, {200, 100, 200, 300, "wrapper", nil}, {300, 200, 300, 300, "claude", nil}}, files: map[string]string{"200/cmdline": strings.Repeat("x", maxCmdlineSize) + "\x00"}, code: proto.CodeInternalError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := testMethodEnv(t)
			env.ProcRoot = t.TempDir()
			processes := tc.procs
			if processes == nil {
				processes = []chatReadyProc{{100, 1, 100, 200, "bash", nil}, {200, 100, 200, 200, "claude", nil}}
			}
			writeChatReadyProcs(t, env.ProcRoot, processes)
			if tc.selfState != "" {
				config := t.TempDir()
				env.Getuid = os.Getuid
				writeTestFile(t, path.Join(env.ProcRoot, "200/environ"), "CLAUDE_CONFIG_DIR="+config+"\x00")
				writeTestFile(t, path.Join(env.ProcRoot, "200/stat"), "200 (claude) S 100 200 100 34817 200"+strings.Repeat(" 0", 13)+" 123\n")
				writeTestFile(t, path.Join(config, "sessions/200.json"), `{"pid":200,"sessionId":"chat-ready-images","cwd":"/workspace/app","procStart":"123","kind":"interactive","status":"`+tc.selfState+`"}`)
			}
			for name, content := range tc.files {
				writeTestFile(t, path.Join(env.ProcRoot, name), content)
			}
			if tc.remove != "" {
				if err := os.Remove(path.Join(env.ProcRoot, tc.remove)); err != nil {
					t.Fatal(err)
				}
			}
			output := tc.output
			if output == "" {
				output = "100 0 0\n"
			}
			claudeSend := (tc.agent == "" || tc.agent == proto.AgentClaude) && !tc.interrupt
			if claudeSend && claudePane.MatchString(output) {
				output = strings.TrimSuffix(output, "\n") + claudeBlankScreen
			}
			outputFile, calls := path.Join(t.TempDir(), "output"), path.Join(t.TempDir(), "calls")
			writeTestFile(t, outputFile, output)
			script := "case \"$4\" in\n-V) echo 'tmux 3.4';;\nhas-session) "
			switch {
			case tc.missing:
				script += "echo \"can't find session: ph-web-1\"; exit 1"
			case tc.failure == "has-session":
				script += "echo " + shellQuote(sentinel) + "; exit 1"
			default:
				script += "exit 0"
			}
			// The maintenance worker started by hello can invoke tmux concurrently.
			script += ";;\ndisplay-message) printf '%s\\n' \"$@\" >> " + shellQuote(calls) + "; "
			if tc.failure == "display-message" {
				script += "echo " + shellQuote(sentinel) + "; exit 1"
			} else {
				script += "/bin/cat " + shellQuote(outputFile)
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
			var got proto.ChatReadyResult
			err := peer.call(proto.MethodChatReady, proto.ChatReadyParams{Session: "ph-web-1", Agent: agent, Interrupt: tc.interrupt, Images: tc.images}, &got)
			if tc.code != 0 {
				e := requireCode(t, err, tc.code)
				if got.Ready || strings.Contains(e.Message, sentinel) || tc.code == proto.CodeInternalError && e.Message != "chat readiness check failed" {
					t.Fatalf("unsafe failure: result=%+v error=%v", got, e)
				}
			} else if err != nil || got != tc.want {
				t.Fatalf("got %+v error=%v, want %+v", got, err, tc.want)
			}
			if tc.code == 0 {
				invoked, err := os.ReadFile(calls)
				if err != nil {
					t.Fatal(err)
				}
				sequence := "-u\n-S\n" + runner.socket + "\ndisplay-message\n-p\n-t\n=ph-web-1:\n#{pane_pid} #{pane_in_mode} #{pane_dead}"
				if tc.agent == proto.AgentCodex || claudeSend {
					sequence += " #{pane_width} #{pane_height} #{cursor_x} #{cursor_y} #{cursor_flag}\n;\ncapture-pane\n-e\n-p\n-t\n=ph-web-1:"
				}
				sequence += "\n"
				if strings.Count(string(invoked), "display-message\n") != 1 || !strings.Contains(string(invoked), sequence) {
					t.Fatalf("pane identity, mode and death were not read in one call on the selected socket: got %q, want %q", invoked, sequence)
				}
			}
			if peer.logs.String() != "" {
				t.Fatal("readiness check produced serve diagnostics")
			}
		})
	}
}

func TestChatReadyServeInvalidParams(t *testing.T) {
	peer := newServePeer(t, testMethodEnv(t))
	peer.hello(t)
	for _, params := range []any{nil, map[string]any{"session": 1, "agent": "claude"}, proto.ChatReadyParams{Session: "bad:name", Agent: "claude"}, proto.ChatReadyParams{Agent: "claude"}} {
		requireCode(t, peer.call(proto.MethodChatReady, params, nil), proto.CodeInvalidParams)
	}
}

func TestChatReadyUnreadableProcRoot(t *testing.T) {
	if _, _, err := chatReadyProcesses(path.Join(t.TempDir(), "missing"), 100); err == nil {
		t.Fatal("unreadable proc root was accepted")
	}
}

func TestChatReadyProcessReadErrors(t *testing.T) {
	_, err := readChatReadyStat(t.TempDir(), 100)
	if !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("stat read lost its original error: %v", err)
	}
	for _, tc := range []struct {
		err  error
		want bool
	}{
		{syscall.ENOENT, true},
		{syscall.ESRCH, true},
		{syscall.EACCES, true},
		{syscall.EPERM, true},
		{syscall.EIO, false},
		{errNotRegularFile, false},
	} {
		wrapped := fmt.Errorf("read: %w", &os.PathError{Op: "open", Path: "stat", Err: tc.err})
		if got := chatReadyProcessUnavailable(wrapped); got != tc.want {
			t.Errorf("wrapped %v: got %v, want %v", tc.err, got, tc.want)
		}
	}
}

func TestChatReadyPermissionDeniedProcess(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can read chmod 000 files")
	}
	for _, tc := range []struct {
		name, denied string
		code         int
		wantAgent    bool
	}{
		{name: "unrelated stat", denied: "400/stat", wantAgent: true},
		{name: "pane stat", denied: "100/stat", code: proto.CodeInternalError},
		{name: "intermediate cmdline", denied: "200/cmdline"},
		{name: "pane cmdline", denied: "100/cmdline", code: proto.CodeInternalError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			writeChatReadyProcs(t, root, []chatReadyProc{
				{100, 1, 100, 300, "bash", nil},
				{200, 100, 200, 300, "wrapper", nil},
				{300, 200, 300, 300, "claude", nil},
				{400, 1, 400, 400, "sh", nil},
			})
			denied := path.Join(root, tc.denied)
			if err := os.Chmod(denied, 0); err != nil {
				t.Fatal(err)
			}
			if _, err := readFileLimit(denied, maxStatSize); !errors.Is(err, fs.ErrPermission) {
				t.Fatalf("chmod 000 did not deny the read: %v", err)
			}
			tree, stats, err := chatReadyProcesses(root, 100)
			var agent *proto.PaneAgent
			if err == nil {
				agent, err = chatReadyAgent(tree, 100)
			}
			if tc.code != 0 {
				requireCode(t, err, tc.code)
				return
			}
			if err != nil || (agent != nil) != tc.wantAgent {
				t.Fatalf("got agent=%+v error=%v, want agent=%v", agent, err, tc.wantAgent)
			}
			if agent != nil && (agent.PID != 300 || stats[agent.PID].pgrp != stats[100].tpgid) {
				t.Fatalf("unexpected foreground agent: %+v", agent)
			}
		})
	}
}

// The strict readiness scan must choose exactly the same agent as §6.5.
func TestChatReadyAgentMatchesSnapshot(t *testing.T) {
	cases := map[string][]chatReadyProc{
		"lowest pid across parents": {{100, 1, 100, 10, "sh", nil}, {200, 100, 200, 10, "sh", nil}, {300, 100, 300, 10, "sh", nil}, {400, 200, 400, 10, "claude", nil}, {10, 300, 10, 10, "codex", nil}},
		"name before arguments":     {{100, 1, 100, 100, "claude", []string{"node", "/modules/@google/gemini-cli/index.js"}}},
		"unrelated agent":           {{100, 1, 100, 100, "sh", nil}, {200, 1, 200, 200, "claude", nil}},
		"cycle":                     {{100, 200, 100, 100, "sh", nil}, {200, 100, 100, 100, "sh", nil}},
	}
	for _, depth := range []int{31, 32} {
		var processes []chatReadyProc
		for level := 0; level <= depth; level++ {
			comm := "sh"
			if level == depth {
				comm = "claude"
			}
			processes = append(processes, chatReadyProc{100 + level, 99 + level, 100, 100, comm, nil})
		}
		cases[fmt.Sprintf("depth %d", depth)] = processes
	}
	for name, processes := range cases {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			writeChatReadyProcs(t, root, processes)
			tree, _, err := chatReadyProcesses(root, 100)
			if err != nil {
				t.Fatal(err)
			}
			got, err := chatReadyAgent(tree, 100)
			want := scanProcesses(t.Context(), root).agent(100)
			if err != nil || !reflect.DeepEqual(got, want) {
				t.Fatalf("got %+v error=%v, snapshot chose %+v", got, err, want)
			}
		})
	}
}
