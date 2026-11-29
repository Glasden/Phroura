package helper

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"phroura/internal/proto"
	"phroura/internal/version"
)

func TestChatCommandsClaudeReport(t *testing.T) {
	env := commandsReportEnv(t)
	c := &cli{env: env}
	s := &serveState{cli: c}
	ctx := context.Background()
	file := commandsRecordPath(t, env, selfStateSessionID)
	checkMissing := func() {
		t.Helper()
		result, listed := s.chatCommandList(ctx, proto.AgentClaude, 200, false)
		if listed || result.Missing != proto.ChatCommandsMissingPlugin || len(result.Commands) != 0 || result.Validate() != nil {
			t.Fatalf("expected empty Claude result with missing plugin, got %+v", result)
		}
	}
	checkMissing()
	testCommandsReport(t, env, `{"sessionId":"`+selfStateSessionID+`","commands":[
		{"name":"model","source":"builtin","immediate":true,"hint":"[model]"},
		{"name":"background","source":"builtin"},
		{"name":"unknown-local","source":"builtin"},
		{"name":"test:prompt (MCP)","source":"mcp"},
		{"name":"test:skill","source":"plugin","plugin":"test","description":"Skill"}
	]}`)
	result, listed := s.chatCommandList(ctx, proto.AgentClaude, 200, false)
	want := []proto.ChatCommand{
		{Name: "model", Kind: "panel", ArgKind: "run", Picker: "model", Source: "builtin", Running: "now", Hint: "[model]"},
		{Name: "background", Kind: "panel", Aliases: []string{"bg"}, Source: "builtin", Running: "queued"},
		{Name: "unknown-local", Kind: "run", Source: "builtin", Running: "queued"},
		{Name: "mcp__test__prompt", Kind: "prompt", Source: "mcp", Running: "queued"},
		{Name: "test:skill", Kind: "prompt", Source: "plugin", Plugin: "test", Description: "Skill", Running: "queued"},
	}
	if !listed || !result.Complete || result.Validate() != nil || result.At == "" || !reflect.DeepEqual(result.Commands, want) {
		t.Fatalf("Claude report = %+v", result)
	}
	again, _ := s.chatCommandList(ctx, proto.AgentClaude, 200, true)
	if !reflect.DeepEqual(result, again) {
		t.Fatal("cached report differs")
	}
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	for _, changed := range []string{
		strings.Replace(string(data), `"pid":200`, `"pid":201`, 1),
		strings.Replace(string(data), "178475830", "178475831", 1),
		string(data) + strings.Repeat(" ", maxClaudeCommandsFile),
	} {
		replacement := path.Join(path.Dir(file), "replacement")
		writeTestFile(t, replacement, changed)
		if err := os.Rename(replacement, file); err != nil {
			t.Fatal(err)
		}
		checkMissing()
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	target := path.Join(t.TempDir(), "target")
	writeTestFile(t, target, string(data))
	if err := os.Symlink(target, file); err != nil {
		t.Fatal(err)
	}
	checkMissing()
}

func TestChatCommandsServeDispatch(t *testing.T) {
	env := commandsReportEnv(t)
	testCommandsReport(t, env, `{"sessionId":"`+selfStateSessionID+`","commands":[{"name":"rename","source":"builtin"}]}`)
	runner := searchFakeRunner(t, `
case "$4" in
  -V) echo 'tmux 3.4' ;;
  has-session) exit 0 ;;
  display-message) echo '100 0' ;;
  list-sessions) exit 0 ;;
  *) exit 1 ;;
esac
`)
	env.LookPath = runner.env.LookPath
	peer := newServePeer(t, env, "--tmux-socket", runner.socket)
	peer.hello(t)
	request := proto.ChatCommandsParams{Session: "ph-test-1", Agent: proto.AgentClaude}
	var result proto.ChatCommandsResult
	if err := peer.call(proto.MethodChatCommands, request, &result); err != nil || !result.Complete || len(result.Commands) != 1 {
		t.Fatalf("chat.commands = %+v (%v)", result, err)
	}
	request.Agent = proto.AgentCodex
	var raw map[string]json.RawMessage
	if err := peer.call(proto.MethodChatCommands, request, &raw); err != nil || len(raw) != 1 || string(raw["reason"]) != `"noAgent"` {
		t.Fatalf("expected only noAgent reason, got %s (%v)", raw, err)
	}
	request.Agent = proto.AgentPi
	requireCode(t, peer.call(proto.MethodChatCommands, request, nil), proto.CodeUnsupported)
}

func chatSkillsTestEnv(t *testing.T, codexHome bool) (env Env, cwd, home, config string) {
	t.Helper()
	env = agentModelTestEnv(t, map[string]string{
		"TMUX": "serve-tmux", "TMUX_PANE": "%17", "CODEX_HOME": "/wrong-config", "COMMANDS_FIXTURE": "preserved",
	})
	cwd, home = t.TempDir(), t.TempDir()
	env.ProcRoot = t.TempDir()
	proc := path.Join(env.ProcRoot, "200")
	environ := "HOME=" + home + "\x00TMUX=agent-tmux\x00COMMANDS_FIXTURE=agent-env\x00"
	if codexHome {
		config = t.TempDir()
		environ += "CODEX_HOME=" + config + "\x00"
	}
	writeTestFile(t, path.Join(proc, "environ"), environ)
	if err := os.Symlink(cwd, path.Join(proc, "cwd")); err != nil {
		t.Fatal(err)
	}
	return
}

func codexSkillScript(t *testing.T, cwd, home, config, afterInitialize, result string) string {
	t.Helper()
	cwdJSON, err := json.Marshal(cwd)
	if err != nil {
		t.Fatal(err)
	}
	var line bytes.Buffer
	if json.Compact(&line, []byte(result)) == nil {
		result = line.String()
	}
	configTest := `[ -z "${CODEX_HOME+x}" ]`
	if config != "" {
		configTest = `[ "$CODEX_HOME" = ` + shellQuote(config) + ` ]`
	}
	return `[ "$*" = app-server ] && [ "$HOME" = ` + shellQuote(home) + ` ] && [ "$(pwd)" = ` + shellQuote(cwd) + ` ] &&
[ -z "${TMUX+x}${TMUX_PANE+x}" ] && [ "$COMMANDS_FIXTURE" = preserved ] && ` + configTest + ` || exit 2
printf 'stdout notification sentinel\n'
printf 'stderr sentinel' >&2
IFS= read -r line && [ "$line" = ` + shellQuote(`{"id":1,"method":"initialize","params":{"clientInfo":{"name":"phroura","version":"`+version.Version+`"}}}`) + ` ] || exit 3
printf '%s\n' '{"id":1,"result":{}}' '{"method":"someNotification"}'
IFS= read -r line && [ "$line" = '{"method":"initialized"}' ] || exit 4
IFS= read -r line && [ "$line" = ` + shellQuote(`{"id":2,"method":"skills/list","params":{"cwds":[`+string(cwdJSON)+`]}}`) + ` ] || exit 5
` + afterInitialize + `
printf '%s\n' ` + shellQuote(result) + `
if read -r extra; then exit 6; fi
`
}

func TestChatCommandsCodexSkills(t *testing.T) {
	env, cwd, home, config := chatSkillsTestEnv(t, true)
	response := `{"id":2,"result":{"data":[{"skills":[
		{"name":"demo","scope":"admin","description":"admin"},
		{"name":"demo","scope":"system","description":"system"},
		{"name":"demo","scope":"user","description":"user"},
		{"name":"other:plugskill","scope":"system","enabled":true,"description":"plugin"},
		{"name":"disabled","scope":"repo","enabled":false},
		{"name":"bad name","scope":"repo"}
	]},{"skills":[
		{"name":"demo","scope":"repo","description":"winning"},
		{"name":"demo","scope":"repo","description":"tied"},
		{"name":"local","scope":"user"}
	]}]}}`
	executable := path.Join(env.getenv("PATH"), "codex")
	writeAgentModelScript(t, executable, codexSkillScript(t, cwd, home, config, "", response))
	s := &serveState{cli: &cli{env: env}}
	defer s.workers.Wait()
	ctx := context.Background()
	result, listed := s.chatCommandList(ctx, proto.AgentCodex, 200, true)
	spec, _ := proto.LookupAgent(proto.AgentCodex)
	builtins := spec.ChatCommands.Builtins
	if !listed || !result.Complete || result.At == "" || result.Validate() != nil || len(result.Commands) != len(builtins)+3 {
		t.Fatalf("Codex list did not contain the three expected skills: %s", result.Missing)
	}
	for i, b := range builtins {
		if !reflect.DeepEqual(result.Commands[i], b.Command()) {
			t.Fatalf("built-in command %d differs from table", i)
		}
	}
	want := []proto.ChatCommand{
		{Name: "demo", Prefix: "$", Kind: "prompt", Source: "project", Running: "queued", Description: "winning"},
		{Name: "other:plugskill", Prefix: "$", Kind: "prompt", Source: "plugin", Plugin: "other", Running: "queued", Description: "plugin"},
		{Name: "local", Prefix: "$", Kind: "prompt", Source: "user", Running: "queued"},
	}
	if !reflect.DeepEqual(result.Commands[len(builtins):], want) {
		t.Fatalf("Codex skills = %+v", result.Commands[len(builtins):])
	}
	s.workers.Wait()
	logs, err := os.ReadFile(path.Join(env.getenv("HOME"), ".phroura/logs/serve.log"))
	if err != nil || !strings.Contains(string(logs), "chat.commands codex ok") {
		t.Fatal("missing fetch outcome", err)
	}
	for _, field := range []string{cwd, config, home, "sentinel", "plugskill", "winning"} {
		if strings.Contains(string(logs), field) {
			t.Fatal("path, command details or process output reached logs")
		}
	}
}

func TestChatCommandsCodexFailure(t *testing.T) {
	for _, tc := range []struct{ name, response, missing string }{
		{"binary", "", proto.ChatCommandsMissingBinary},
		{"unknown output", "sentinel no json", proto.ChatCommandsMissingFailed},
		{"wrong schema", `{"id":2,"result":{"data":[{}]}}`, proto.ChatCommandsMissingFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env, cwd, home, _ := chatSkillsTestEnv(t, false)
			if tc.response != "" {
				writeAgentModelScript(t, path.Join(env.getenv("PATH"), "codex"), codexSkillScript(t, cwd, home, "", "", tc.response))
			}
			s := &serveState{cli: &cli{env: env}}
			defer s.workers.Wait()
			result, listed := s.chatCommandList(context.Background(), proto.AgentCodex, 200, true)
			if listed || result.Missing != tc.missing || result.Validate() != nil || len(result.Commands) == 0 {
				t.Fatalf("expected built-ins and %s, got %s", tc.missing, result.Missing)
			}
		})
	}
}

func TestChatCommandsCodexStopsSessionOnTimeout(t *testing.T) {
	if _, err := os.Stat("/bin/sleep"); err != nil {
		t.Skip("requires sleep")
	}
	env, cwd, home, _ := chatSkillsTestEnv(t, false)
	exe := path.Join(env.getenv("PATH"), "codex")
	pidFile := path.Join(cwd, "child")
	writeAgentModelScript(t, exe, codexSkillScript(t, cwd, home, "", "/bin/sleep 30 &\necho $! > child\nwait", ""))
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	_, missing := fetchCodexSkills(ctx, exe, cwd, home, chatSkillEnviron(env, home, "CODEX_HOME", ""))
	if missing != proto.ChatCommandsMissingFailed || ctx.Err() != context.DeadlineExceeded {
		t.Fatalf("Codex timeout: %q (%v)", missing, ctx.Err())
	}
	data, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatal("child did not start", err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		t.Fatal("could not read child PID", err)
	}
	deadline := time.Now().Add(time.Second)
	for {
		if _, _, live := gitProcessSession(pid); !live {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("Codex child survived timeout")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestChatCommandsAgySkills(t *testing.T) {
	for _, tc := range []struct {
		version string
		listed  bool
	}{{" 1.5.19 ", false}, {"unrecognized", false}, {" 1.5.20+fixture ", true}, {"1.6.0", true}} {
		t.Run(strings.TrimSpace(tc.version), func(t *testing.T) {
			env, cwd, home, _ := chatSkillsTestEnv(t, false)
			response := `{"status":"SUCCESS","num_turns":0,"command":{"name":"skills","data":{"skills":[
				{"name":"automation","builtin":true},{"name":"migrate-agent-settings","builtin":true},{"name":"migrate-workflows","builtin":true},
				{"name":"bad name"},{"name":"swarm","builtin":true,"description":"Swarm"},
				{"name":"personal","path":` + strconv.Quote(path.Join(home, ".gemini/personal/SKILL.md")) + `},
				{"name":"work","path":` + strconv.Quote(home+"-other/work/SKILL.md") + `}
			]}}}`
			exe := path.Join(env.getenv("PATH"), "agy")
			script := `[ "$HOME" = ` + shellQuote(home) + ` ] && [ "$(pwd)" = ` + shellQuote(cwd) + ` ] &&
[ -z "${TMUX+x}${TMUX_PANE+x}" ] || exit 1
if read -r line; then exit 2; fi
case "$*" in
  --version) printf '%s\n' ` + shellQuote(tc.version) + ` 'rest of stdout' ;;
  '-p /skills --output-format json') : > asked; printf '%s\n' ` + shellQuote(response) + ` ;;
  *) exit 3 ;;
esac
`
			writeAgentModelScript(t, exe, script)
			s := &serveState{cli: &cli{env: env}}
			defer s.workers.Wait()
			result, listed := s.chatCommandList(context.Background(), proto.AgentAgy, 200, true)
			if !tc.listed {
				if listed || result.Missing != proto.ChatCommandsMissingUnsupported || result.Validate() != nil {
					t.Fatalf("expected unsupported version, got %s", result.Missing)
				}
				if _, err := os.Stat(path.Join(cwd, "asked")); !os.IsNotExist(err) {
					t.Fatal("skills query ran for unsupported version")
				}
				return
			}
			spec, _ := proto.LookupAgent(proto.AgentAgy)
			total := len(spec.ChatCommands.Builtins)
			if !listed || !result.Complete || result.Validate() != nil || result.At == "" || len(result.Commands) != total+3 {
				t.Fatalf("unexpected agy result: %s (%d items)", result.Missing, len(result.Commands))
			}
			want := []proto.ChatCommand{
				{Name: "swarm", Kind: "prompt", Source: "builtin", Running: "no", Description: "Swarm"},
				{Name: "personal", Kind: "prompt", Source: "user", Running: "no"},
				{Name: "work", Kind: "prompt", Source: "project", Running: "no"},
			}
			if !reflect.DeepEqual(result.Commands[total:], want) {
				t.Fatalf("agy skills = %+v", result.Commands[total:])
			}
		})
	}
}

func TestChatCommandsCachePendingAndRefreshing(t *testing.T) {
	if _, err := os.Stat("/bin/sleep"); err != nil {
		t.Skip("requires sleep")
	}
	env, cwd, home, _ := chatSkillsTestEnv(t, false)
	var now atomic.Int64
	now.Store(time.Now().Unix())
	env.Now = func() time.Time { return time.Unix(now.Load(), 0) }
	exe := path.Join(env.getenv("PATH"), "codex")
	writeAgentModelScript(t, exe, codexSkillScript(t, cwd, home, "",
		"printf x >> calls\nwhile [ ! -f released ]; do /bin/sleep 0.02; done",
		`{"id":2,"result":{"data":[{"skills":[{"name":"ready","scope":"repo"}]}]}}`))
	ctx, stop := context.WithCancel(context.Background())
	s := &serveState{cli: &cli{env: env}, chatSkills: chatSkillCache{ctx: ctx}}
	t.Cleanup(func() { stop(); s.workers.Wait() })
	pending, listed := s.chatCommandList(ctx, proto.AgentCodex, 200, false)
	if listed || !pending.Refreshing || pending.Missing != proto.ChatCommandsMissingPending || len(pending.Commands) == 0 || pending.Validate() != nil {
		t.Fatalf("first fetch did not return pending: %s", pending.Missing)
	}
	joined := make(chan chatSkillFetch, 1)
	go func() {
		result, listed := s.chatCommandList(ctx, proto.AgentCodex, 200, true)
		joined <- chatSkillFetch{result, listed}
	}()
	select {
	case <-joined:
		t.Fatal("first=true stopped waiting before the shared fetch finished")
	case <-time.After(chatCommandsFirstWait + 50*time.Millisecond):
	}
	release := path.Join(cwd, "released")
	writeTestFile(t, release, "")
	var first chatSkillFetch
	select {
	case first = <-joined:
	case <-time.After(5 * time.Second):
		t.Fatal("first=true did not finish")
	}
	if !first.listed || !first.result.Complete || first.result.Refreshing || first.result.Commands[len(first.result.Commands)-1].Name != "ready" {
		t.Fatal("first=true did not get the finished list")
	}
	calls := path.Join(cwd, "calls")
	data, err := os.ReadFile(calls)
	if err != nil || string(data) != "x" {
		t.Fatal("first requests did not share the same fetch", err)
	}
	now.Add(59)
	fresh, _ := s.chatCommandList(ctx, proto.AgentCodex, 200, false)
	if !reflect.DeepEqual(fresh, first.result) {
		t.Fatal("cached list changed before expiry")
	}
	if err := os.Remove(release); err != nil {
		t.Fatal(err)
	}
	now.Add(1)
	stale, listed := s.chatCommandList(ctx, proto.AgentCodex, 200, false)
	if !listed || !stale.Refreshing {
		t.Fatal("expired cache was not returned immediately as refreshing")
	}
	stale.Refreshing = false
	if !reflect.DeepEqual(stale, fresh) {
		t.Fatal("refresh lost the previous result")
	}
	writeTestFile(t, release, "")
	s.workers.Wait()
	refreshed, _ := s.chatCommandList(ctx, proto.AgentCodex, 200, false)
	data, err = os.ReadFile(calls)
	if err != nil || string(data) != "xx" || refreshed.Refreshing || refreshed.At == first.result.At {
		t.Fatal("refresh did not replace the cache once", err)
	}
}

func TestChatCommandsTruncation(t *testing.T) {
	for _, tc := range []struct {
		name, description string
		countLimit        bool
	}{
		{"count", "small", true},
		{"encoded bytes", strings.Repeat("<", proto.MaxChatCommandDescriptionBytes), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			items := []proto.ChatCommand{{Name: "$invalid", Kind: "prompt", Source: "user", Running: "queued"}}
			for i := range proto.MaxChatCommands + 1 {
				items = append(items, proto.ChatCommand{Name: fmt.Sprintf("item-%d", i), Kind: "prompt", Source: "user", Running: "queued", Description: tc.description})
			}
			result := chatCommandsResult(nil, items, "", "")
			if result.Missing != proto.ChatCommandsMissingTruncated || result.Validate() != nil || result.Commands[0].Name != "item-0" {
				t.Fatal("result was not truncated to valid entries")
			}
			if (len(result.Commands) == proto.MaxChatCommands) != tc.countLimit {
				t.Fatalf("truncated to %d entries", len(result.Commands))
			}
			next := append(slices.Clone(result.Commands), items[len(result.Commands)+1])
			encoded, err := json.Marshal(next)
			if err != nil || !tc.countLimit && len(encoded) <= proto.MaxChatCommandsBytes {
				t.Fatal("encoded limit dropped an entry that still fits", err)
			}
		})
	}
}
