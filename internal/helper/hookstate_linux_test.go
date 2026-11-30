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
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"phroura/internal/proto"
)

const hookStateCodexPath = "/synthetic/codex/sessions/2026/11/17/rollout-2026-11-17T09-00-00-main-session.jsonl"
const hookStatePiPath = "/synthetic/pi/sessions/project/main-session.jsonl"

func hookStateEnv(t *testing.T, kind string) Env {
	t.Helper()
	home := t.TempDir()
	return Env{
		Getenv: func(key string) string {
			if key == "HOME" {
				return home
			}
			return ""
		},
		Getuid:   os.Getuid,
		ShmRoot:  t.TempDir(),
		Getppid:  func() int { return 200 },
		ProcRoot: writeProcTree(t, fakeProc{pid: 200, ppid: 100, comm: kind, cmdline: []string{kind}}, fakeProc{pid: 100, ppid: 1, comm: "bash", cmdline: []string{"bash"}}),
		Now:      func() time.Time { return time.Date(2026, 11, 17, 9, 0, 0, 999, time.UTC) },
	}
}

func hookStateName(env Env, pid int) string {
	return path.Join(env.getenv("HOME"), ".phroura/run/hookstate", strconv.Itoa(pid)+".json")
}

func hookStateEvent(t *testing.T, env Env, kind, event, id, transcript string) {
	t.Helper()
	var payload any
	if kind == proto.AgentCodex {
		payload = map[string]string{"hook_event_name": event, "session_id": id, "transcript_path": transcript, "tool_name": "request_user_input", "last_assistant_message": "PRIVATE_REPLY_SENTINEL"}
	} else {
		payload = proto.PiHookEvent{Mode: "tui", Event: event, Reason: "quit", SessionID: id, SessionFile: transcript}
	}
	b, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	if kind == proto.AgentCodex {
		env.Stdin = strings.NewReader(string(b))
		runHook(t, env, kind)
	} else {
		env.Stdin = panicHookReader{}
		runHook(t, env, kind, string(b))
	}
}

func hookStateDisk(t *testing.T, env Env, pid int) hookStateRecord {
	t.Helper()
	b, err := os.ReadFile(hookStateName(env, pid))
	if err != nil {
		t.Fatal(err)
	}
	if len(b) > maxHookStateBytes || strings.Count(string(b), "\n") != 1 || b[len(b)-1] != '\n' {
		t.Fatal("record must be one bounded JSON line")
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(b, &fields); err != nil {
		t.Fatal(err)
	}
	for key := range fields {
		if !strings.Contains(" kind pid procStart state waiting sessionId transcriptPath at ", " "+key+" ") {
			t.Fatalf("unexpected field %s", key)
		}
	}
	if strings.Contains(string(b), "PRIVATE_REPLY_SENTINEL") {
		t.Fatal("reply leaked to disk")
	}
	var record hookStateRecord
	if err := json.Unmarshal(b, &record); err != nil {
		t.Fatal(err)
	}
	return record
}

func putHookState(t *testing.T, env Env, record hookStateRecord) {
	t.Helper()
	name := hookStateName(env, record.PID)
	if err := os.MkdirAll(path.Dir(name), 0700); err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, append(b, '\n'), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestHookStateWritesOffline(t *testing.T) {
	for _, tc := range []struct{ kind, transcript, start, wait, end string }{
		{proto.AgentCodex, hookStateCodexPath, "SessionStart", "PermissionRequest", "SessionEnd"},
		{proto.AgentPi, hookStatePiPath, "session_start", "ui_prompt_start", "session_shutdown"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			env := hookStateEnv(t, tc.kind)
			hookStateEvent(t, env, tc.kind, tc.start, "main-session", tc.transcript)
			got := hookStateDisk(t, env, 200)
			want := hookStateRecord{Kind: tc.kind, PID: 200, ProcStart: "1234567", State: proto.StateIdle, SessionID: "main-session", TranscriptPath: tc.transcript, At: "2026-11-17T09:00:00Z"}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("got %+v, want %+v", got, want)
			}
			for _, name := range []string{env.getenv("HOME") + "/.phroura", env.getenv("HOME") + "/.phroura/run", path.Dir(hookStateName(env, 200)), hookStateName(env, 200)} {
				info, err := os.Lstat(name)
				mode := os.FileMode(0700)
				if name == hookStateName(env, 200) {
					mode = 0600
				}
				if err != nil || info.Mode().Perm() != mode {
					t.Fatalf("wrong mode: %s: %v", name, err)
				}
			}
			later := env.now().Add(time.Second)
			env.Now = func() time.Time { return later }
			hookStateEvent(t, env, tc.kind, tc.wait, "main-session", "")
			got = hookStateDisk(t, env, 200)
			want.State, want.At = proto.StateWaiting, "2026-11-17T09:00:01Z"
			want.Waiting = proto.AgentWaitingPermission
			if tc.kind == proto.AgentPi {
				want.Waiting = proto.AgentWaitingQuestion
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("status-only update: got %+v, want %+v", got, want)
			}
			if tc.kind == proto.AgentCodex {
				hookStateEvent(t, env, tc.kind, "PreToolUse", "main-session", "")
				if hookStateDisk(t, env, 200).Waiting != proto.AgentWaitingQuestion {
					t.Fatal("missing question")
				}
			}
			hookStateEvent(t, env, tc.kind, tc.end, "main-session", "")
			if _, err := os.Lstat(hookStateName(env, 200)); !os.IsNotExist(err) {
				t.Fatal("ended did not remove record", err)
			}
		})
	}
}

func TestHookStateCodexNotify(t *testing.T) {
	env := hookStateEnv(t, proto.AgentCodex)
	hookStateEvent(t, env, proto.AgentCodex, "UserPromptSubmit", "main-session", hookStateCodexPath)
	before := hookStateDisk(t, env, 200)
	runHook(t, env, "codex", `{"type":"agent-turn-complete","thread-id":"title-thread","last-assistant-message":"PRIVATE_REPLY_SENTINEL"}`)
	if got := hookStateDisk(t, env, 200); !reflect.DeepEqual(got, before) {
		t.Fatalf("title notify replaced session: %+v", got)
	}
	runHook(t, env, "codex", `{"type":"agent-turn-complete","thread-id":"main-session"}`)
	got := hookStateDisk(t, env, 200)
	if got.State != proto.StateIdle || got.TranscriptPath != hookStateCodexPath || got.SessionID != "main-session" {
		t.Fatalf("notify lost identity: %+v", got)
	}
	// A path-bearing event deliberately replaces the whole conversation.
	hookStateEvent(t, env, proto.AgentCodex, "SessionStart", "new-session", hookStateCodexPath)
	if hookStateDisk(t, env, 200).SessionID != "new-session" {
		t.Fatal("new conversation was not replaced")
	}
}

func TestHookStateOriginGuards(t *testing.T) {
	for _, tc := range []struct {
		name, comm string
		argv       []string
		noProc     bool
	}{
		{"no agent", "bash", []string{"bash"}, false},
		{"other kind", "claude", []string{"claude"}, false},
		{"shared process", "codex", []string{"codex", "app-server"}, false},
		{"no procfs", "codex", nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := hookStateEnv(t, tc.comm)
			if tc.noProc {
				env.ProcRoot = ""
			} else {
				writeTestFile(t, path.Join(env.ProcRoot, "200/cmdline"), strings.Join(tc.argv, "\x00")+"\x00")
			}
			hookStateEvent(t, env, proto.AgentCodex, "SessionStart", "main-session", hookStateCodexPath)
			if _, err := os.Lstat(hookStateName(env, 200)); !os.IsNotExist(err) {
				t.Fatal("unexpected state file", err)
			}
		})
	}
}

func TestHookStateUnsafeStorage(t *testing.T) {
	for _, location := range []string{".phroura", ".phroura/run", ".phroura/run/hookstate", ".phroura/run/hookstate/200.json"} {
		for _, unsafe := range []string{"symlink", "permissions", "owner"} {
			t.Run(location+"/"+unsafe, func(t *testing.T) {
				env := hookStateEnv(t, proto.AgentCodex)
				hookStateEvent(t, env, proto.AgentCodex, "SessionStart", "main-session", hookStateCodexPath)
				name := path.Join(env.getenv("HOME"), location)
				before, err := os.ReadFile(hookStateName(env, 200))
				if err != nil {
					t.Fatal(err)
				}
				switch unsafe {
				case "symlink":
					target := name + "-target"
					if err := os.Rename(name, target); err != nil {
						t.Fatal(err)
					}
					if err := os.Symlink(target, name); err != nil {
						t.Fatal(err)
					}
				case "permissions":
					if err := os.Chmod(name, 0777); err != nil {
						t.Fatal(err)
					}
				case "owner":
					if os.Getuid() != 0 {
						t.Skip("changing file ownership requires root")
					}
					if err := os.Chown(name, 1, -1); err != nil {
						t.Fatal(err)
					}
				}
				if got := readHookStates(context.Background(), env); len(got) != 0 {
					t.Fatal("read unsafe storage")
				}
				hookStateEvent(t, env, proto.AgentCodex, "UserPromptSubmit", "main-session", hookStateCodexPath)
				after, err := os.ReadFile(hookStateName(env, 200))
				if err != nil || string(after) != string(before) {
					t.Fatal("unsafe storage was changed", err)
				}
			})
		}
	}
}

func TestHookStateSnapshot(t *testing.T) {
	env := hookStateEnv(t, proto.AgentCodex)
	hookStateEvent(t, env, proto.AgentCodex, "PermissionRequest", "main-session", hookStateCodexPath)
	output := path.Join(t.TempDir(), "snapshot")
	writeTestFile(t, output, paneRecord("ph-test-1", "$1", "/synthetic", "1793448000", "0", "@1", "codex", "1", "%1", "100", "/synthetic", "codex", "1", "/tmp/s"))
	runner := searchFakeRunner(t, snapshotCommand(output))
	env.LookPath = runner.env.LookPath
	runner.env = env
	snapshot, err := runner.snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	got := snapshot.Sessions[0].Windows[0].Panes[0].Agent
	want := &proto.PaneAgent{Kind: proto.AgentCodex, PID: 200, State: proto.StateWaiting, Waiting: proto.AgentWaitingPermission, SessionID: "main-session", TranscriptPath: hookStateCodexPath}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestHookStateDescendantAndLatest(t *testing.T) {
	env := hookStateEnv(t, proto.AgentCodex)
	hookStateEvent(t, env, proto.AgentCodex, "SessionStart", "main-session", hookStateCodexPath)
	child := hookStateDisk(t, env, 200)
	child.PID, child.State, child.Waiting, child.At = 300, proto.StateWaiting, proto.AgentWaitingQuestion, "2026-11-17T09:00:01Z"
	writeTestFile(t, path.Join(env.ProcRoot, "300/stat"), "300 (codex) S 200"+strings.Repeat(" 0", 17)+" 1234567\n")
	putHookState(t, env, child)
	records := readHookStates(context.Background(), env)
	if len(records) != 2 {
		t.Fatalf("records: %+v", records)
	}
	agent := proto.PaneAgent{Kind: proto.AgentCodex, PID: 200}
	readAgentHookState(records, &agent)
	if agent.State != child.State || agent.Waiting != child.Waiting {
		t.Fatalf("descendant did not win: %+v", agent)
	}
	for _, untouched := range []proto.PaneAgent{{Kind: proto.AgentPi, PID: 200}, {Kind: proto.AgentClaude, PID: 200}, {Kind: proto.AgentCodex, PID: 999}, {Kind: proto.AgentCodex, PID: 200, State: proto.StateRunning}} {
		got := untouched
		readAgentHookState(records, &got)
		if !reflect.DeepEqual(got, untouched) {
			t.Fatalf("unexpected fallback: %+v", got)
		}
	}
}

func TestHookStateStaleCleanup(t *testing.T) {
	for _, maintenance := range []bool{false, true} {
		for _, missing := range []bool{false, true} {
			t.Run(fmt.Sprintf("maintenance=%v/missing=%v", maintenance, missing), func(t *testing.T) {
				env := hookStateEnv(t, proto.AgentCodex)
				hookStateEvent(t, env, proto.AgentCodex, "SessionStart", "main-session", hookStateCodexPath)
				if missing {
					if err := os.Remove(path.Join(env.ProcRoot, "200/stat")); err != nil {
						t.Fatal(err)
					}
				} else {
					r := hookStateDisk(t, env, 200)
					r.ProcStart = "different-start"
					putHookState(t, env, r)
				}
				if maintenance {
					s := &serveState{cli: &cli{env: env}, tmux: tmuxRunner{env: env}}
					s.cleanup(context.Background())
				} else if got := readHookStates(context.Background(), env); len(got) != 0 {
					t.Fatal("stale state was read")
				}
				if _, err := os.Lstat(hookStateName(env, 200)); !os.IsNotExist(err) {
					t.Fatal("stale state survived", err)
				}
			})
		}
	}
}

func TestHookStateReadValidation(t *testing.T) {
	for _, tc := range []struct {
		name     string
		mutate   func(*hookStateRecord)
		rejected bool
	}{
		{"unknown state", func(r *hookStateRecord) { r.State = "unknown" }, true},
		{"ended", func(r *hookStateRecord) { r.State = proto.StateEnded }, true},
		{"other kind", func(r *hookStateRecord) { r.Kind = proto.AgentClaude }, true},
		{"wrong pid", func(r *hookStateRecord) { r.PID = 201 }, true},
		{"no timestamp", func(r *hookStateRecord) { r.At = "" }, true},
		{"invalid fields", func(r *hookStateRecord) {
			r.SessionID = "bad/id"
			r.TranscriptPath = "/bad/path"
			r.Waiting = "unknown"
		}, false},
		{"idle waiting", func(r *hookStateRecord) { r.State = proto.StateIdle }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := hookStateEnv(t, proto.AgentCodex)
			hookStateEvent(t, env, proto.AgentCodex, "PermissionRequest", "main-session", hookStateCodexPath)
			r := hookStateDisk(t, env, 200)
			tc.mutate(&r)
			b, _ := json.Marshal(r)
			if err := os.WriteFile(hookStateName(env, 200), b, 0600); err != nil {
				t.Fatal(err)
			}
			got := readHookStates(context.Background(), env)
			if tc.rejected {
				if len(got) != 0 {
					t.Fatal("invalid record accepted")
				}
			} else if len(got) != 1 || got[0].Waiting != "" || tc.name == "invalid fields" && (got[0].SessionID != "" || got[0].TranscriptPath != "") {
				t.Fatalf("fields were not validated: %+v", got)
			}
		})
	}
}

func TestHookStateChatReadyUnaffected(t *testing.T) {
	env := hookStateEnv(t, proto.AgentCodex)
	// Foreground checks use the pane's terminal group (200).
	writeTestFile(t, path.Join(env.ProcRoot, "100/stat"), "100 (bash) S 1 100 100 34817 200\n")
	hookStateEvent(t, env, proto.AgentCodex, "PermissionRequest", "main-session", hookStateCodexPath)
	output := path.Join(t.TempDir(), "composer")
	writeTestFile(t, output, "100 0 0 80 8 2 4 1\n\n\n\n\n\x1b[1m›\x1b[0m \x1b[2mAsk Codex to do anything\x1b[0m\n\n\n\n")
	script := "case \"$4\" in\nhas-session) exit 0;;\ndisplay-message) /bin/cat " + shellQuote(output) + ";;\n*) exit 2;;\nesac\n"
	runner := searchFakeRunner(t, script)
	env.LookPath = runner.env.LookPath
	runner.env = env
	s := &serveState{cli: &cli{env: env}, tmux: runner}
	got, err := s.chatReady(context.Background(), proto.ChatReadyParams{Session: "ph-test-1", Agent: proto.AgentCodex})
	if err != nil || !got.Ready {
		t.Fatalf("hook waiting state affected live composer: %+v, %v", got, err)
	}
	// The same disk state remains visible to snapshots.
	agent := &proto.PaneAgent{Kind: proto.AgentCodex, PID: 200}
	readAgentHookState(readHookStates(context.Background(), env), agent)
	if agent.State != proto.StateWaiting {
		t.Fatal("fixture did not contain waiting state")
	}
}

func TestHookStateStatusOnlyAndEndedIdentity(t *testing.T) {
	env := hookStateEnv(t, proto.AgentCodex)
	hookStateEvent(t, env, proto.AgentCodex, "PermissionRequest", "main-session", "")
	r := hookStateDisk(t, env, 200)
	if r.SessionID != "main-session" || r.TranscriptPath != "" || r.State != proto.StateWaiting {
		t.Fatalf("first status-only event: %+v", r)
	}
	// ended only removes this incarnation of the process.
	r.ProcStart = "previous-incarnation"
	putHookState(t, env, r)
	hookStateEvent(t, env, proto.AgentCodex, "SessionEnd", "main-session", "")
	if got := hookStateDisk(t, env, 200); got.ProcStart != r.ProcStart {
		t.Fatal("ended removed another incarnation")
	}
	hookStateEvent(t, env, proto.AgentCodex, "SessionStart", "new-session", "")
	if got := hookStateDisk(t, env, 200); got.SessionID != "new-session" || got.ProcStart != "1234567" {
		t.Fatalf("reused pid retained identity: %+v", got)
	}
	// Invalid fields are omitted independently; disk never trusts a path's shape.
	hookStateEvent(t, env, proto.AgentCodex, "UserPromptSubmit", "bad/id", "/invalid/record")
	got := hookStateDisk(t, env, 200)
	if got.State != proto.StateRunning || got.SessionID != "new-session" || got.TranscriptPath != "" {
		t.Fatalf("invalid fields were not omitted: %+v", got)
	}
	hookStateEvent(t, env, proto.AgentCodex, "PermissionRequest", "new-session", "relative/record")
	if got := hookStateDisk(t, env, 200); got.State != proto.StateWaiting || got.TranscriptPath != "" {
		t.Fatalf("relative optional path discarded state: %+v", got)
	}
}

func TestHookStateOwnerChecks(t *testing.T) {
	env := hookStateEnv(t, proto.AgentCodex)
	hookStateEvent(t, env, proto.AgentCodex, "SessionStart", "main-session", hookStateCodexPath)
	cache, err := openHookStateCache(env, false)
	if err != nil {
		t.Fatal(err)
	}
	defer cache.Close()
	cache.uid++ // Exercise file ownership rejection without needing chown privileges.
	if _, _, err := readHookState(cache, "200.json"); !os.IsPermission(err) {
		t.Fatal("wrong file owner accepted", err)
	}
	uid := env.Getuid()
	env.Getuid = func() int { return uid + 1 }
	if _, err := openHookStateCache(env, false); err == nil {
		t.Fatal("wrong directory owner accepted for reading")
	}
	if _, err := openHookStateCache(env, true); err == nil {
		t.Fatal("wrong directory owner accepted for writing")
	}
	if got := readHookStates(context.Background(), env); len(got) != 0 {
		t.Fatal("wrong owner was read")
	}
	hookStateEvent(t, env, proto.AgentCodex, "UserPromptSubmit", "main-session", hookStateCodexPath)
	if hookStateDisk(t, env, 200).State != proto.StateIdle {
		t.Fatal("wrong owner was written")
	}
}

func TestHookStateBoundedAndMalformed(t *testing.T) {
	for _, bad := range []string{"{", "null", `{"pid":200,"state":42}`, strings.Repeat(" ", maxHookStateBytes+1)} {
		t.Run(fmt.Sprintf("bytes=%d/%s", len(bad), strings.TrimSpace(bad)), func(t *testing.T) {
			env := hookStateEnv(t, proto.AgentCodex)
			hookStateEvent(t, env, proto.AgentCodex, "SessionStart", "main-session", hookStateCodexPath)
			if err := os.WriteFile(hookStateName(env, 200), []byte(bad), 0600); err != nil {
				t.Fatal(err)
			}
			if got := readHookStates(context.Background(), env); len(got) != 0 {
				t.Fatal("malformed or oversized record accepted")
			}
		})
	}
	env := hookStateEnv(t, proto.AgentCodex)
	hookStateEvent(t, env, proto.AgentCodex, "SessionStart", "main-session", hookStateCodexPath)
	r := hookStateDisk(t, env, 200)
	for pid := 201; pid < 200+maxHookStates+1; pid++ {
		r.PID = pid
		writeTestFile(t, path.Join(env.ProcRoot, strconv.Itoa(pid), "stat"), fmt.Sprintf("%d (codex) S 100%s 1234567\n", pid, strings.Repeat(" 0", 17)))
		putHookState(t, env, r)
	}
	if got := readHookStates(context.Background(), env); len(got) != maxHookStates {
		t.Fatalf("snapshot read %d records, want %d", len(got), maxHookStates)
	}
}

func TestHookStateUncertainProcessKept(t *testing.T) {
	env := hookStateEnv(t, proto.AgentCodex)
	hookStateEvent(t, env, proto.AgentCodex, "SessionStart", "main-session", hookStateCodexPath)
	writeTestFile(t, path.Join(env.ProcRoot, "200/stat"), "malformed stat")
	if got := readHookStates(context.Background(), env); len(got) != 0 {
		t.Fatal("unverifiable process accepted")
	}
	if _, err := os.Lstat(hookStateName(env, 200)); err != nil {
		t.Fatal("unverifiable process was deleted", err)
	}
}

func TestHookStateWriteBeforeDelivery(t *testing.T) {
	base := hookStateEnv(t, proto.AgentCodex)
	f := newHookTerminal(t, fakeOpts{handle: func(_ context.Context, _ *proto.Request, _ *proto.Conn) (any, error) {
		data, err := os.ReadFile(hookStateName(base, 200))
		var got hookStateRecord
		if err != nil || json.Unmarshal(data, &got) != nil || got.State != proto.StateRunning {
			t.Error("status arrived before disk state")
		}
		return map[string]any{}, nil
	}})
	// Terminal credentials and socket are synthetic; only the home is shared.
	env := hookEnv(f)
	base.Getenv = env.Getenv
	env.ProcRoot, env.Getppid = base.ProcRoot, base.Getppid
	hookStateEvent(t, env, proto.AgentCodex, "UserPromptSubmit", "main-session", hookStateCodexPath)
	if hookCallCount(f) != 1 {
		t.Fatal("missing terminal delivery")
	}
}

func TestHookStateTimeoutStillDelivers(t *testing.T) {
	base := hookStateEnv(t, proto.AgentCodex)
	f := newHookTerminal(t, fakeOpts{handle: func(_ context.Context, _ *proto.Request, _ *proto.Conn) (any, error) {
		return map[string]any{}, nil
	}})
	env := hookEnv(f)
	base.Getenv = env.Getenv
	env.ProcRoot = base.ProcRoot
	release, exited := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	// Only the disk write's lookup stalls, the second after the nested-agent check
	// (§7.5); the hello's origin answers at once.
	env.Getppid = func() int {
		if calls.Add(1) == 2 {
			<-release
			defer close(exited)
		}
		return 200
	}
	hookStateEvent(t, env, proto.AgentCodex, "UserPromptSubmit", "main-session", hookStateCodexPath)
	close(release)
	<-exited
	if hookCallCount(f) != 1 {
		t.Fatal("a slow disk cost the terminal its report")
	}
	if _, err := os.Lstat(hookStateName(base, 200)); !os.IsNotExist(err) {
		t.Fatal("expired write created a record", err)
	}
}

func TestHookStateBudget(t *testing.T) {
	env := hookStateEnv(t, proto.AgentCodex)
	release, exited := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	// The disk write's lookup, after the nested-agent check (§7.5).
	env.Getppid = func() int {
		if calls.Add(1) == 2 {
			<-release
			defer close(exited)
		}
		return 200
	}
	started := time.Now()
	hookStateEvent(t, env, proto.AgentCodex, "SessionStart", "main-session", hookStateCodexPath)
	elapsed := time.Since(started)
	close(release)
	<-exited
	if elapsed < hookStateBudget || elapsed >= 500*time.Millisecond {
		t.Fatalf("disk budget: %v", elapsed)
	}
	if _, err := os.Lstat(hookStateName(env, 200)); !os.IsNotExist(err) {
		t.Fatal("expired write created a record", err)
	}
}

// holdHookStateLock takes the directory lock as another process would.
func holdHookStateLock(t *testing.T, env Env) (release func()) {
	t.Helper()
	dir, err := os.Open(path.Dir(hookStateName(env, 200)))
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Flock(int(dir.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	return func() { dir.Close() }
}

func TestHookStateWriterWaitsForLock(t *testing.T) {
	env := hookStateEnv(t, proto.AgentCodex)
	hookStateEvent(t, env, proto.AgentCodex, "SessionStart", "main-session", hookStateCodexPath)
	before := hookStateDisk(t, env, 200)
	release := holdHookStateLock(t, env)
	hookStateEvent(t, env, proto.AgentCodex, "UserPromptSubmit", "main-session", hookStateCodexPath)
	if got := hookStateDisk(t, env, 200); got.State != before.State {
		t.Fatalf("a write went past the lock: %s", got.State)
	}
	release()
	hookStateEvent(t, env, proto.AgentCodex, "UserPromptSubmit", "main-session", hookStateCodexPath)
	if got := hookStateDisk(t, env, 200); got.State != proto.StateRunning {
		t.Fatalf("state after the lock = %s", got.State)
	}
}

func TestHookStateCleanupLeavesLockedRecords(t *testing.T) {
	env := hookStateEnv(t, proto.AgentCodex)
	hookStateEvent(t, env, proto.AgentCodex, "SessionStart", "main-session", hookStateCodexPath)
	r := hookStateDisk(t, env, 200)
	r.ProcStart = "different-start"
	putHookState(t, env, r)
	release := holdHookStateLock(t, env)
	if got := readHookStates(context.Background(), env); len(got) != 0 {
		t.Fatal("stale state was read")
	}
	if _, err := os.Lstat(hookStateName(env, 200)); err != nil {
		t.Fatal("removed while a hook held the lock", err)
	}
	release()
	readHookStates(context.Background(), env)
	if _, err := os.Lstat(hookStateName(env, 200)); !os.IsNotExist(err) {
		t.Fatal("stale state survived", err)
	}
}
