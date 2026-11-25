package helper

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"

	"phroura/internal/proto"
)

const selfStateSessionID = "f3dab6cd-03ba-4e98-a95c-fc215873f5ce"

// All state and /proc data are synthetic; no real agent configuration is read.
func claudeSelfStateEnv(t *testing.T) (Env, string) {
	t.Helper()
	env := testMethodEnv(t)
	env.ProcRoot = t.TempDir()
	config := path.Join(t.TempDir(), "claude-config")
	writeChatReadyProcs(t, env.ProcRoot, []chatReadyProc{{100, 1, 100, 200, "bash", nil}, {200, 100, 200, 200, "claude", nil}})
	writeTestFile(t, path.Join(env.ProcRoot, "200/environ"), "CLAUDE_CONFIG_DIR="+config+"\x00HOME=/unused\x00")
	writeTestFile(t, path.Join(env.ProcRoot, "200/stat"), "200 (claude) S 100 200 100 34817 200"+strings.Repeat(" 0", 13)+" 178475830\n")
	writeClaudeSelfState(t, config, "waiting", selfStateSessionID, "/workspace/app")
	return env, config
}

func writeClaudeSelfState(t *testing.T, config, status, id, cwd string) {
	t.Helper()
	data, err := json.Marshal(map[string]any{
		"pid": 200, "sessionId": id, "cwd": cwd, "procStart": "178475830", "kind": "interactive", "status": status,
		"version": "2.1.322", "waitingFor": "dialog open", "startedAt": 1794364179825,
	})
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, path.Join(config, "sessions/200.json"), string(data))
}

func selfStateAgent(env Env, cache *agentStateCache) proto.PaneAgent {
	agent := proto.PaneAgent{Kind: proto.AgentClaude, PID: 200}
	readAgentSelfState(env, cache, &agent, nil)
	return agent
}

func TestClaudeSelfState(t *testing.T) {
	for _, tc := range []struct{ status, state string }{{"idle", proto.StateIdle}, {"shell", proto.StateIdle}, {"busy", proto.StateRunning}, {"waiting", proto.StateWaiting}} {
		t.Run(tc.status, func(t *testing.T) {
			env, config := claudeSelfStateEnv(t)
			writeClaudeSelfState(t, config, tc.status, selfStateSessionID, "/workspace/app")
			got := selfStateAgent(env, &agentStateCache{})
			want := proto.PaneAgent{Kind: proto.AgentClaude, PID: 200, State: tc.state, SessionID: selfStateSessionID, TranscriptPath: path.Join(config, "projects/-workspace-app", selfStateSessionID+".jsonl")}
			if tc.state == proto.StateWaiting {
				want.Waiting = proto.AgentWaitingDialog
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("got %+v, want %+v", got, want)
			}
		})
	}
}

// The file Claude Code 2.1.323 wrote at a turn's end with a background Bash still
// running, its identity changed to the fixture process's.
func TestClaudeSelfStateRealShell(t *testing.T) {
	env, config := claudeSelfStateEnv(t)
	data, err := os.ReadFile("testdata/chat/claude-self-state-shell.json")
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, path.Join(config, "sessions/200.json"), string(data))
	got := selfStateAgent(env, &agentStateCache{})
	want := proto.PaneAgent{Kind: proto.AgentClaude, PID: 200, State: proto.StateIdle, SessionID: selfStateSessionID, TranscriptPath: path.Join(config, "projects/-workspace-app", selfStateSessionID+".jsonl")}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestClaudeSelfStateInvalid(t *testing.T) {
	cases := map[string]func(*testing.T, Env, string){
		"pid mismatch":       func(t *testing.T, e Env, c string) { mutateSelfState(t, c, "pid", 201) },
		"procStart mismatch": func(t *testing.T, e Env, c string) { mutateSelfState(t, c, "procStart", "999") },
		"background kind":    func(t *testing.T, e Env, c string) { mutateSelfState(t, c, "kind", "background") },
		"unknown status":     func(t *testing.T, e Env, c string) { mutateSelfState(t, c, "status", "future") },
		"bad json":           func(t *testing.T, e Env, c string) { writeTestFile(t, path.Join(c, "sessions/200.json"), "{") },
		"trailing json":      func(t *testing.T, e Env, c string) { appendSelfState(t, c, "{}") },
		"too large": func(t *testing.T, e Env, c string) {
			appendSelfState(t, c, strings.Repeat(" ", maxClaudeSelfStateBytes))
		},
		"missing state file": func(t *testing.T, e Env, c string) { mustRemoveSelfState(t, path.Join(c, "sessions/200.json")) },
		"missing stat":       func(t *testing.T, e Env, c string) { mustRemoveSelfState(t, path.Join(e.ProcRoot, "200/stat")) },
		"missing environ":    func(t *testing.T, e Env, c string) { mustRemoveSelfState(t, path.Join(e.ProcRoot, "200/environ")) },
		"truncated environ": func(t *testing.T, e Env, c string) {
			writeTestFile(t, path.Join(e.ProcRoot, "200/environ"), "CLAUDE_CONFIG_DIR="+c)
		},
		"stat wrong pid": func(t *testing.T, e Env, c string) {
			writeTestFile(t, path.Join(e.ProcRoot, "200/stat"), "201 (claude) S 100 200 100 34817 200"+strings.Repeat(" 0", 13)+" 178475830\n")
		},
		"short stat": func(t *testing.T, e Env, c string) {
			writeTestFile(t, path.Join(e.ProcRoot, "200/stat"), "200 (claude) S 100 200\n")
		},
		"oversize stat": func(t *testing.T, e Env, c string) {
			writeTestFile(t, path.Join(e.ProcRoot, "200/stat"), strings.Repeat("x", maxStatSize+1))
		},
		"stat start is not decimal": func(t *testing.T, e Env, c string) {
			writeTestFile(t, path.Join(e.ProcRoot, "200/stat"), "200 (claude) S 100 200 100 34817 200"+strings.Repeat(" 0", 13)+" nope\n")
		},
	}
	for _, field := range []string{"pid", "sessionId", "cwd", "procStart", "kind", "status"} {
		cases["missing "+field] = func(t *testing.T, e Env, c string) { mutateSelfState(t, c, field, nil) }
		cases["null "+field] = func(t *testing.T, e Env, c string) { mutateSelfState(t, c, field, json.RawMessage("null")) }
		cases["wrong type "+field] = func(t *testing.T, e Env, c string) { mutateSelfState(t, c, field, false) }
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			env, config := claudeSelfStateEnv(t)
			change(t, env, config)
			if got := selfStateAgent(env, nil); !reflect.DeepEqual(got, proto.PaneAgent{Kind: proto.AgentClaude, PID: 200}) {
				t.Fatalf("invalid data supplied fields: %+v", got)
			}
		})
	}
}

func mutateSelfState(t *testing.T, config, field string, value any) {
	t.Helper()
	name := path.Join(config, "sessions/200.json")
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	var row map[string]any
	if err := json.Unmarshal(data, &row); err != nil {
		t.Fatal(err)
	}
	if value == nil {
		delete(row, field)
	} else {
		row[field] = value
	}
	data, err = json.Marshal(row)
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, name, string(data))
}

func appendSelfState(t *testing.T, config, suffix string) {
	t.Helper()
	name := path.Join(config, "sessions/200.json")
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, name, string(data)+suffix)
}

func mustRemoveSelfState(t *testing.T, name string) {
	t.Helper()
	if err := os.Remove(name); err != nil {
		t.Fatal(err)
	}
}

func TestClaudeSelfStateSafeFiles(t *testing.T) {
	for _, fixture := range []string{"state symlink", "state directory", "state fifo", "stat symlink", "environ symlink", "different owner", "no identity", "proc disabled"} {
		t.Run(fixture, func(t *testing.T) {
			env, config := claudeSelfStateEnv(t)
			switch fixture {
			case "different owner":
				env.Getuid = func() int { return os.Getuid() + 1 }
			case "no identity":
				env.Getuid = nil
			case "proc disabled":
				env.ProcRoot = ""
			default:
				name := path.Join(config, "sessions/200.json")
				if strings.HasPrefix(fixture, "stat") {
					name = path.Join(env.ProcRoot, "200/stat")
				} else if strings.HasPrefix(fixture, "environ") {
					name = path.Join(env.ProcRoot, "200/environ")
				}
				if fixture == "state directory" || fixture == "state fifo" {
					mustRemoveSelfState(t, name)
					var err error
					if fixture == "state fifo" {
						err = syscall.Mkfifo(name, 0600)
					} else {
						err = os.Mkdir(name, 0700)
					}
					if err != nil {
						t.Fatal(err)
					}
				} else {
					if err := os.Rename(name, name+".target"); err != nil {
						t.Fatal(err)
					}
					if err := os.Symlink(name+".target", name); err != nil {
						t.Fatal(err)
					}
				}
			}
			if got := selfStateAgent(env, nil); got.State != "" || got.SessionID != "" || got.TranscriptPath != "" {
				t.Fatalf("unsafe file supplied fields: %+v", got)
			}
		})
	}
}

func TestClaudeSelfStateConfig(t *testing.T) {
	for _, mode := range []string{"config", "process home", "helper home", "HomeDir", "relative config", "relative home", "missing home"} {
		t.Run(mode, func(t *testing.T) {
			env, config := claudeSelfStateEnv(t)
			home := t.TempDir()
			vars := "HOME=" + home + "\x00"
			want := path.Join(home, ".claude")
			switch mode {
			case "config":
				vars += "CLAUDE_CONFIG_DIR=" + config + "\x00"
				want = config
			case "helper home":
				vars = "OTHER=value\x00"
				env.Getenv = mapEnv(map[string]string{"HOME": home})
			case "HomeDir":
				vars = "OTHER=value\x00"
				env.Getenv = nil
				env.HomeDir = func() (string, error) { return home, nil }
			case "relative config":
				vars += "CLAUDE_CONFIG_DIR=relative\x00"
				want = ""
			case "relative home":
				vars = "HOME=relative\x00"
				want = ""
			case "missing home":
				vars = "OTHER=value\x00"
				env.Getenv = nil
				env.HomeDir = nil
				want = ""
			}
			writeTestFile(t, path.Join(env.ProcRoot, "200/environ"), vars)
			if want != "" {
				writeClaudeSelfState(t, want, "idle", selfStateSessionID, "/workspace/app")
			}
			got := selfStateAgent(env, nil)
			if want == "" {
				if got.State != "" {
					t.Fatal("invalid config supplied state")
				}
			} else if got.State != "idle" || !strings.HasPrefix(got.TranscriptPath, want+"/") {
				t.Fatalf("did not use expected configuration: %+v", got)
			}
		})
	}
}

func TestClaudeSelfStateTranscript(t *testing.T) {
	for _, mode := range []string{"computed exists", "none", "one", "two", "symlink", "long none", "long one", "long two", "200 bytes", "invalid id", "unicode cwd"} {
		t.Run(mode, func(t *testing.T) {
			env, config := claudeSelfStateEnv(t)
			cwd, id := "/workspace/app", selfStateSessionID
			if strings.HasPrefix(mode, "long") {
				cwd = "/" + strings.Repeat("a", 200)
			}
			if mode == "200 bytes" {
				cwd = "/" + strings.Repeat("a", 199)
			}
			if mode == "unicode cwd" {
				cwd = "/app/中文_a.b"
			}
			if mode == "invalid id" {
				id = "../escape"
			}
			writeClaudeSelfState(t, config, "waiting", id, cwd)
			project := "-workspace-app"
			if mode == "200 bytes" {
				project = "-" + strings.Repeat("a", 199)
			}
			if mode == "unicode cwd" {
				project = "-app----a-b"
			}
			want := path.Join(config, "projects", project, id+".jsonl")
			if mode == "computed exists" {
				writeTestFile(t, want, "")
			}
			if strings.HasPrefix(mode, "long") || mode == "invalid id" {
				want = ""
			}
			if mode == "one" || mode == "two" || mode == "long one" || mode == "long two" {
				found := path.Join(config, "projects/restored", id+".jsonl")
				writeTestFile(t, found, "")
				if strings.HasSuffix(mode, "two") {
					writeTestFile(t, path.Join(config, "projects/other", id+".jsonl"), "")
				} else {
					want = found
				}
			}
			if mode == "symlink" {
				actual := path.Join(config, "elsewhere", id+".jsonl")
				writeTestFile(t, actual, "")
				if err := os.MkdirAll(path.Join(config, "projects/restored"), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(actual, path.Join(config, "projects/restored", id+".jsonl")); err != nil {
					t.Fatal(err)
				}
			}
			got := selfStateAgent(env, &agentStateCache{})
			if got.TranscriptPath != want || got.State != "waiting" || mode == "invalid id" && got.SessionID != "" {
				t.Fatalf("got %+v, want path %q", got, want)
			}
		})
	}
}

func TestClaudeSelfStateTranscriptCache(t *testing.T) {
	env, config := claudeSelfStateEnv(t)
	cache := &agentStateCache{}
	first := selfStateAgent(env, cache)
	found := path.Join(config, "projects/restored", selfStateSessionID+".jsonl")
	writeTestFile(t, found, "")
	if got := selfStateAgent(env, cache); got.TranscriptPath != first.TranscriptPath {
		t.Fatal("negative lookup was not cached")
	}
	id := "new-session"
	writeClaudeSelfState(t, config, "idle", id, "/workspace/app")
	writeTestFile(t, path.Join(config, "projects/restored", id+".jsonl"), "")
	if got := selfStateAgent(env, cache); got.TranscriptPath != path.Join(config, "projects/restored", id+".jsonl") {
		t.Fatal("session change reused a path")
	}
	writeClaudeSelfState(t, config, "waiting", selfStateSessionID, "/workspace/app")
	// A reused PID must not inherit a cached lookup from a different process.
	mutateSelfState(t, config, "procStart", "178475831")
	writeTestFile(t, path.Join(env.ProcRoot, "200/stat"), "200 (claude) S 100 200 100 34817 200"+strings.Repeat(" 0", 13)+" 178475831\n")
	if got := selfStateAgent(env, cache); got.TranscriptPath != found {
		t.Fatal("PID reuse retained stale path")
	}
	for i := range maxAgentStatePaths + 1 {
		claudeStateTranscript(env, cache, config, "1", 200, "bounded-"+strconv.Itoa(i), "/workspace/app", true)
		if len(cache.paths) > maxAgentStatePaths {
			t.Fatal("unbounded path cache")
		}
	}
	var workers sync.WaitGroup
	for range 8 {
		workers.Go(func() { _ = selfStateAgent(env, cache) })
	}
	workers.Wait()
}

func TestClaudeSelfStateSuggestionLeavesPredictedPathUnchanged(t *testing.T) {
	env, config := claudeSelfStateEnv(t)
	writeClaudeSelfState(t, config, "idle", selfStateSessionID, "/workspace/app")
	cache := &agentStateCache{}
	agent := selfStateAgent(env, cache)
	key := agentStateKey{pid: 200, sessionID: selfStateSessionID}
	before := cache.paths[key]
	if before.existed || before.transcript == "" || before.transcript != agent.TranscriptPath {
		t.Fatal("expected the snapshot to cache a predicted path")
	}
	writeTestFile(t, before.transcript, "")
	if !(claudeAgent{}).ChatSuggestionIdle(env, cache, 200, before.transcript) {
		t.Fatal("suggestion did not resolve the cached path")
	}
	if got := cache.paths[key]; got != before {
		t.Fatalf("suggestion changed the cached path: %+v -> %+v", before, got)
	}
	selfStateAgent(env, cache)
	if !cache.paths[key].existed {
		t.Fatal("snapshot did not record that the predicted path now exists")
	}
}

// Claude Code moves a conversation's record into the project directory of a
// worktree it enters, and its state file names the new cwd. A serve that
// looked the record up before kept naming the old place, where nothing comes
// any more: the phone's Chat waited on it till the connection was made again.
func TestClaudeSelfStateTranscriptMoves(t *testing.T) {
	env, config := claudeSelfStateEnv(t)
	cache := &agentStateCache{}
	before := path.Join(config, "projects/-workspace-app", selfStateSessionID+".jsonl")
	if got := selfStateAgent(env, cache); got.TranscriptPath != before {
		t.Fatalf("new conversation: %q, want %q", got.TranscriptPath, before)
	}
	// The first message makes the record where it was named.
	writeTestFile(t, before, "")
	if got := selfStateAgent(env, cache); got.TranscriptPath != before {
		t.Fatalf("first message: %q, want %q", got.TranscriptPath, before)
	}
	// EnterWorktree: the record and the cwd move together.
	worktree := path.Join(config, "projects/-workspace-app--claude-worktrees-search", selfStateSessionID+".jsonl")
	writeTestFile(t, worktree, "")
	mustRemoveSelfState(t, before)
	writeClaudeSelfState(t, config, "waiting", selfStateSessionID, "/workspace/app/.claude/worktrees/search")
	if got := selfStateAgent(env, cache); got.TranscriptPath != worktree {
		t.Fatalf("after entering the worktree: %q, want %q", got.TranscriptPath, worktree)
	}
	// A record that was there and went is looked for again, even if the state
	// file has not told of a new cwd yet.
	restored := path.Join(config, "projects/restored", selfStateSessionID+".jsonl")
	writeTestFile(t, restored, "")
	mustRemoveSelfState(t, worktree)
	if got := selfStateAgent(env, cache); got.TranscriptPath != restored {
		t.Fatalf("after the record moved: %q, want %q", got.TranscriptPath, restored)
	}
}

func TestSnapshotClaudeSelfState(t *testing.T) {
	env, config := claudeSelfStateEnv(t)
	rows := path.Join(t.TempDir(), "snapshot")
	writeTestFile(t, rows, paneRecord("ph-app-1", "$1", "/workspace/app", "1793448000", "1", "@0", "sh", "1", "%0", "100", "/workspace/app", "sh", "1", "/tmp/private"))
	runner := searchFakeRunner(t, snapshotCommand(rows))
	env.LookPath = runner.env.LookPath
	runner.env = env
	runner.selfStates = &agentStateCache{}
	snapshot, err := runner.snapshot(context.Background())
	if err != nil || len(snapshot.Sessions) != 1 {
		t.Fatalf("snapshot: %+v %v", snapshot, err)
	}
	want := selfStateAgent(env, nil)
	got := snapshot.Sessions[0].Windows[0].Panes[0].Agent
	if got == nil || !reflect.DeepEqual(*got, want) || got.Waiting != proto.AgentWaitingDialog {
		t.Fatalf("agent=%+v, want %+v", got, want)
	}
	mustRemoveSelfState(t, path.Join(config, "sessions/200.json"))
	snapshot, err = runner.snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	got = snapshot.Sessions[0].Windows[0].Panes[0].Agent
	if got == nil || got.State != "" || got.SessionID != "" || got.TranscriptPath != "" || got.Waiting != "" {
		t.Fatalf("stale state: %+v", got)
	}
}

func selfStateServePeer(t *testing.T, env Env, output string) *servePeer {
	t.Helper()
	file := path.Join(t.TempDir(), "output")
	writeTestFile(t, file, output)
	runner := searchFakeRunner(t, "case \"$4\" in\n-V) echo 'tmux 3.4';;\nhas-session) exit 0;;\ndisplay-message) /bin/cat "+shellQuote(file)+";;\n*) exit 2;;\nesac")
	env.LookPath = runner.env.LookPath
	peer := newServePeer(t, env, "--tmux-socket", runner.socket)
	peer.hello(t)
	return peer
}

func TestChatPromptClaudeSelfState(t *testing.T) {
	for _, mode := range []string{"waiting", "idle", "busy", "in mode", "different kind", "missing state", "scan failure", "unreadable cmdline"} {
		t.Run(mode, func(t *testing.T) {
			env, config := claudeSelfStateEnv(t)
			status, inMode := "waiting", "0"
			if mode == "idle" || mode == "busy" {
				status = mode
			}
			writeClaudeSelfState(t, config, status, selfStateSessionID, "/workspace/app")
			if mode == "in mode" {
				inMode = "1"
			}
			if mode == "different kind" {
				writeChatReadyProcs(t, env.ProcRoot, []chatReadyProc{{200, 100, 200, 200, "codex", nil}})
			}
			if mode == "missing state" {
				mustRemoveSelfState(t, path.Join(config, "sessions/200.json"))
			}
			if mode == "scan failure" {
				writeTestFile(t, path.Join(env.ProcRoot, "200/stat"), "bad stat")
			}
			if mode == "unreadable cmdline" {
				mustRemoveSelfState(t, path.Join(env.ProcRoot, "100/cmdline"))
			}
			marker := "Submit answers"
			if mode == "idle" || mode == "busy" || mode == "missing state" {
				marker = "Do you want"
			}
			peer := selfStateServePeer(t, env, "80 24 "+inMode+" 100\nprivate history\n"+strings.Repeat("─", 80)+"\n"+marker+"\n")
			var got proto.ChatPromptResult
			if err := peer.call(proto.MethodChatPrompt, proto.ChatPromptParams{Session: "ph-app-1", Agent: proto.AgentClaude}, &got); err != nil {
				t.Fatal(err)
			}
			want := proto.ChatPromptResult{Last: 2, Cols: 80, Rows: 24, InMode: mode == "in mode"}
			if mode != "different kind" && mode != "scan failure" && mode != "unreadable cmdline" {
				agent := selfStateAgent(env, nil)
				want.Agent = &agent
			}
			if mode == "waiting" || mode == "missing state" {
				first := 1
				want.Open = true
				want.First = &first
				if !proto.ValidChatToken(got.ID) {
					t.Fatalf("expected valid prompt ID when open, got %q", got.ID)
				}
				want.ID = got.ID
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("got %+v agent=%+v, want %+v agent=%+v", got, got.Agent, want, want.Agent)
			}
			if peer.logs.String() != "" {
				t.Fatal("prompt logged private state")
			}
		})
	}
}

func TestChatReadyClaudeSelfState(t *testing.T) {
	for _, status := range []string{"idle", "busy", "waiting", "missing", "malformed", "unknown"} {
		for _, interrupt := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/interrupt=%v", status, interrupt), func(t *testing.T) {
				env, config := claudeSelfStateEnv(t)
				writeClaudeSelfState(t, config, status, selfStateSessionID, "/workspace/app")
				if status == "missing" {
					mustRemoveSelfState(t, path.Join(config, "sessions/200.json"))
				}
				if status == "malformed" {
					writeTestFile(t, path.Join(config, "sessions/200.json"), "{")
				}
				output := "100 0 0\n"
				if !interrupt {
					// A draft in the box, which only an idle agent's send comes to.
					output = "100 0 0 100 30 13 27 0\n" + claudeReadyScreen(t, "draft")
				}
				peer := selfStateServePeer(t, env, output)
				var got proto.ChatReadyResult
				if err := peer.call(proto.MethodChatReady, proto.ChatReadyParams{Session: "ph-app-1", Agent: proto.AgentClaude, Interrupt: interrupt}, &got); err != nil {
					t.Fatal(err)
				}
				want := proto.ChatReadyResult{Ready: true}
				if !interrupt {
					want = proto.ChatReadyResult{Reason: proto.ChatReadyDraft}
				}
				switch {
				case status == "waiting":
					want = proto.ChatReadyResult{Reason: proto.ChatReadyWaiting}
				case status == "busy" && !interrupt:
					want = proto.ChatReadyResult{Reason: proto.ChatReadyRunning}
				case status == "idle" && interrupt:
					want = proto.ChatReadyResult{Reason: proto.ChatReadyIdle}
				}
				if got != want {
					t.Fatalf("got %+v, want %+v", got, want)
				}
				if peer.logs.String() != "" {
					t.Fatal("readiness logged private state")
				}
			})
		}
	}
	for _, tc := range []struct{ output, stat, reason string }{
		{"100 1 0" + claudeBlankScreen, "", proto.ChatReadyInMode},
		{"100 0 1" + claudeBlankScreen, "", proto.ChatReadyNoAgent},
		{"100 0 0" + claudeBlankScreen, "200 (claude) S 100 300 100 34817 200\n", proto.ChatReadyBackground},
	} {
		t.Run("precedence/"+tc.reason, func(t *testing.T) {
			env, _ := claudeSelfStateEnv(t)
			if tc.stat != "" {
				writeTestFile(t, path.Join(env.ProcRoot, "200/stat"), tc.stat)
			}
			peer := selfStateServePeer(t, env, tc.output)
			var got proto.ChatReadyResult
			if err := peer.call(proto.MethodChatReady, proto.ChatReadyParams{Session: "ph-app-1", Agent: proto.AgentClaude}, &got); err != nil {
				t.Fatal(err)
			}
			if got.Reason != tc.reason || got.Ready {
				t.Fatalf("got %+v, want %s", got, tc.reason)
			}
		})
	}
}

func TestClaudeSelfStateStatParentheses(t *testing.T) {
	env, _ := claudeSelfStateEnv(t)
	writeTestFile(t, path.Join(env.ProcRoot, "200/stat"), "200 (claude ) odd)) S 100 200 100 34817 200"+strings.Repeat(" 0", 13)+" 178475830\n")
	if got := selfStateAgent(env, nil); got.State != "waiting" {
		t.Fatal("parentheses in comm changed starttime parsing")
	}
}

func TestClaudeSelfStateFileSizeBoundary(t *testing.T) {
	env, config := claudeSelfStateEnv(t)
	name := path.Join(config, "sessions/200.json")
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, name, string(data)+strings.Repeat(" ", maxClaudeSelfStateBytes-len(data)))
	if got := selfStateAgent(env, nil); got.State != "waiting" {
		t.Fatal("valid state at exactly 64 KiB was rejected")
	}
	appendSelfState(t, config, " ")
	if got := selfStateAgent(env, nil); got.State != "" {
		t.Fatal("state exceeding 64 KiB by one byte was accepted")
	}
}

func TestClaudeSelfStateWaiting(t *testing.T) {
	for _, tc := range []struct {
		status string
		value  any
		want   string
	}{
		{"waiting", "permission prompt", proto.AgentWaitingPermission},
		{"waiting", "input needed", proto.AgentWaitingQuestion},
		{"waiting", "dialog open", proto.AgentWaitingDialog},
		{"waiting", "future", ""}, {"waiting", nil, ""}, {"waiting", false, ""},
		{"idle", "permission prompt", ""}, {"busy", "input needed", ""},
	} {
		t.Run(fmt.Sprint(tc.status, tc.value), func(t *testing.T) {
			env, config := claudeSelfStateEnv(t)
			writeClaudeSelfState(t, config, tc.status, selfStateSessionID, "/workspace/app")
			mutateSelfState(t, config, "waitingFor", tc.value)
			if got := selfStateAgent(env, nil); got.Waiting != tc.want {
				t.Fatalf("waiting=%q want %q", got.Waiting, tc.want)
			}
		})
	}
}
