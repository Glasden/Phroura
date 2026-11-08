package helper

import (
	"encoding/json"
	"os"
	"path"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"phroura/internal/proto"
)

func tuiHookFixture(t *testing.T) (*cli, *os.Root, proto.SpawnMeta, *time.Time) {
	t.Helper()
	registerFakeTurnAgent(t, fakeTurnAgent{})
	e, d, m, now := tuiFixture(t)
	original := e.Getenv
	e.Getenv = func(k string) string {
		if k == proto.SpawnEnvID {
			return m.ID
		}
		return original(k)
	}
	// Hook -> fake TUI -> the recorded shell.
	e.Getppid = func() int { return 44 }
	spawnFakeStat(t, e, 44, 43, "S", "104")
	spawnFakeStat(t, e, 43, 42, "S", "103")
	return &cli{env: e}, d, m, now
}
func recordFakeTurn(t *testing.T, c *cli, src hookSource, r turnReport) {
	t.Helper()
	a := fakeTurnAgent{}
	b, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	p, err := parseAgentHook(a, src, b)
	if err != nil {
		t.Fatal(err)
	}
	c.recordSpawnHook(a, src, b, p)
}
func TestSpawnTUIHookGuardsAndDedup(t *testing.T) {
	for _, scenario := range []string{"record", "exit", "ancestry", "shared", "child start", "child waiting", "subagent start", "subagent stop", "dedup running", "dedup waiting", "phase preserved", "soft drops chatter", "soft keeps start", "soft keeps end", "soft keeps interrupt", "hard drops everything", "notify", "reply directory fails"} {
		t.Run(scenario, func(t *testing.T) {
			c, d, _, _ := tuiHookFixture(t)
			r := turnReport{Event: "turn_open", Phase: "start", TurnID: "t1", SessionID: "child", Transcript: "/not-read"}
			want := 2
			src := hookStdin
			switch scenario {
			case "exit":
				spawnWriteJSON(d, proto.SpawnExitFile, proto.SpawnExit{})
				want = 1
			case "ancestry":
				spawnFakeStat(t, c.env, 43, 1, "S", "103")
				want = 1
			case "shared":
				spawnFakeStat(t, c.env, 43, 42, "S", "103")
				b, _ := os.ReadFile(path.Join(c.env.ProcRoot, "43/stat"))
				os.WriteFile(path.Join(c.env.ProcRoot, "43/stat"), []byte(strings.Replace(string(b), "shell (odd)", "codex", 1)), 0600)
				os.WriteFile(path.Join(c.env.ProcRoot, "43/cmdline"), []byte("codex\x00app-server\x00"), 0600)
				want = 1
			case "child start":
				r.AgentID = "a"
				want = 1
			case "child waiting":
				r.Event, r.Phase, r.AgentID = "approval", "", "a"
			case "subagent start":
				r.Event, r.Phase, r.AgentID, r.Transcript = "worker_open", "subagent_start", "a", ""
			case "subagent stop":
				r.Event, r.Phase, r.AgentID, r.Transcript = "worker_done", "subagent_stop", "a", ""
			case "dedup running", "dedup waiting", "phase preserved":
				r.Event, r.Phase = "tool_done", ""
				if scenario == "dedup waiting" {
					r.Event = "approval"
				}
				recordFakeTurn(t, c, src, r)
				if scenario == "phase preserved" {
					r.Phase = "start"
					want = 3
				}
			case "soft drops chatter", "soft keeps start", "soft keeps end", "soft keeps interrupt", "hard drops everything":
				size := int64(maxSpawnHookSoftBytes + 1)
				if scenario == "hard drops everything" {
					size = maxSpawnHookHardBytes + 1
				}
				// Keep complete lines at both ends so the ancestry and previous state
				// remain readable even at the soft/hard boundary.
				f, err := d.OpenFile(proto.SpawnEventsFile, os.O_WRONLY|os.O_APPEND, 0600)
				if err != nil {
					t.Fatal(err)
				}
				if err = f.Truncate(size); err != nil {
					t.Fatal(err)
				}
				f.Close()
				if scenario == "soft drops chatter" {
					r.Event, r.Phase = "tool_done", ""
					want = 1
				}
				if scenario == "soft keeps end" {
					r.Event, r.Phase, r.HasReply, r.Reply = "turn_done", "", true, "answer"
				}
				if scenario == "soft keeps interrupt" {
					r.Event, r.Phase = "break", "interrupt"
				}
				if scenario == "hard drops everything" {
					want = 1
				}
				// Append after a newline instead of following the sparse hole in a line.
				f, _ = d.OpenFile(proto.SpawnEventsFile, os.O_WRONLY|os.O_APPEND, 0600)
				f.Write([]byte{'\n'})
				f.Close()
			case "notify":
				src = hookLastArg
				r.Event, r.Phase, r.Fallback, r.HasReply, r.Reply = "turn_done", "", true, true, "notify answer"
			case "reply directory fails":
				r.Event, r.Phase, r.HasReply, r.Reply = "turn_done", "", true, "answer"
				if err := os.WriteFile(path.Join(d.Name(), proto.SpawnRepliesDir), []byte("blocked"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			recordFakeTurn(t, c, src, r)
			es := spawnEvents(d)
			if len(es) != want {
				t.Fatalf("events = %+v; want %d", es, want)
			}
			if want > 1 && len(es) > 1 {
				last := es[len(es)-1]
				if scenario == "reply directory fails" && (last.Reply || !last.TurnEnd) {
					t.Fatal(last)
				}
				if scenario == "notify" && (!last.Fallback || !last.Reply) {
					t.Fatal(last)
				}
				if last.Reply {
					reply, err := spawnRead(d, path.Join(proto.SpawnRepliesDir, last.E+".md"), proto.MaxSpawnReplyBytes+1)
					if err != nil || string(reply) != r.Reply {
						t.Fatal("event preceded committed reply", string(reply), err)
					}
				}
			}
		})
	}
}
func TestSpawnTUIHookTruncation(t *testing.T) {
	c, d, _, _ := tuiHookFixture(t)
	r := turnReport{Event: "turn_done", SessionID: "child", Transcript: "/t", TurnID: "t1", Reply: strings.Repeat("界", proto.MaxSpawnReplyBytes), HasReply: true, Failed: true, Error: strings.Repeat("é", 1024)}
	recordFakeTurn(t, c, hookStdin, r)
	es := spawnEvents(d)
	if len(es) != 2 {
		t.Fatal(es)
	}
	ev := es[1]
	b, err := spawnRead(d, path.Join(proto.SpawnRepliesDir, ev.E+".md"), proto.MaxSpawnReplyBytes+1)
	if err != nil || !ev.Reply || !ev.Truncated || len(b) > proto.MaxSpawnReplyBytes || !utf8.Valid(b) || len(ev.Error) > 1024 || !utf8.ValidString(ev.Error) {
		t.Fatal(ev, err)
	}
	info, err := d.Stat(proto.SpawnRepliesDir)
	if err != nil || info.Mode().Perm() != 0700 {
		t.Fatal(info, err)
	}
	entries, err := os.ReadDir(path.Join(d.Name(), proto.SpawnRepliesDir))
	if err != nil || len(entries) != 1 || entries[0].Name() != ev.E+".md" {
		t.Fatal(entries, err)
	}
}
func TestSpawnCodexOnlyTurnHookDoesNotConnect(t *testing.T) {
	for _, name := range []string{"SubagentStart", "SubagentStop"} {
		c, d, m, _ := tuiHookFixture(t)
		m.Kind = proto.AgentCodex
		spawnWriteJSON(d, proto.SpawnMetaFile, m)
		terminal := newHookTerminal(t, fakeOpts{})
		terminalEnv := hookEnv(terminal)
		c.env.Getuid = terminalEnv.Getuid
		original := c.env.Getenv
		c.env.Getenv = func(k string) string {
			if k == "HOME" || k == proto.SpawnEnvID {
				return original(k)
			}
			return terminalEnv.getenv(k)
		}
		c.env.Stdin = strings.NewReader(`{"hook_event_name":"` + name + `","session_id":"child","turn_id":"t1","agent_id":"a","transcript_path":"/child-own"}`)
		runHook(t, c.env, "codex")
		if terminal.cliConns(t) != 0 || hookCallCount(terminal) != 0 {
			t.Fatal("turn-only hook sent status")
		}
		es := spawnEvents(d)
		if len(es) != 2 || es[1].Transcript != "" || es[1].Phase == "" {
			t.Fatal(es)
		}
	}
}
func TestSpawnCodexNotifyRecordsFromLastArg(t *testing.T) {
	c, d, m, _ := tuiHookFixture(t)
	m.Kind = proto.AgentCodex
	spawnWriteJSON(d, proto.SpawnMetaFile, m)
	b, err := os.ReadFile("../../spikes/04-codex-hooks/samples/notify.agent-turn-complete.json")
	if err != nil {
		t.Fatal(err)
	}
	runHook(t, c.env, "codex", string(b))
	es := spawnEvents(d)
	if len(es) != 2 || !es[1].Fallback || !es[1].Reply || es[1].Transcript != "" || !es[1].TurnEnd {
		t.Fatal(es)
	}
}
func TestSpawnAllEventsBoundedAndCompleteLines(t *testing.T) {
	_, d, _, _ := spawnFixture(t)
	ev := turnEvent("start", "t1")
	b, _ := json.Marshal(ev)
	for _, tail := range []string{string(b), `{"half":`} {
		if err := spawnAtomic(d, proto.SpawnEventsFile, append(append(b, '\n'), tail...)); err != nil {
			t.Fatal(err)
		}
		if got := spawnAllEvents(d); len(got) != 1 {
			t.Fatal(got)
		}
	}
	// More than the head/tail window: every start is retained in TUI mode.
	var all strings.Builder
	for i := 0; i < 1500; i++ {
		all.Write(b)
		all.WriteByte('\n')
	}
	spawnAtomic(d, proto.SpawnEventsFile, []byte(all.String()))
	if got := spawnAllEvents(d); len(got) != 1500 {
		t.Fatal(len(got))
	}
}

func TestSpawnClaudePermissionRequestReportsApproval(t *testing.T) {
	for _, agentID := range []string{"", "nested-agent"} {
		t.Run("agent="+agentID, func(t *testing.T) {
			c, dir, meta, _ := tuiHookFixture(t)
			meta.Kind = proto.AgentClaude
			if err := spawnWriteJSON(dir, proto.SpawnMetaFile, meta); err != nil {
				t.Fatal(err)
			}
			record := func(event string) {
				t.Helper()
				input, err := json.Marshal(map[string]string{"hook_event_name": event, "session_id": "child", "prompt_id": "p1", "agent_id": agentID, "transcript_path": "/not-read/transcript"})
				if err != nil {
					t.Fatal(err)
				}
				status, err := parseAgentHook(claudeAgent{}, hookStdin, input)
				if err != nil {
					t.Fatal(err)
				}
				c.recordSpawnHook(claudeAgent{}, hookStdin, input, status)
			}
			// The parent turn is already running before an inner tool asks permission.
			appendTurnEvents(t, dir, turnEvent(proto.SpawnPhaseStart, "p1"))
			if agentID != "" {
				count := len(spawnAllEvents(dir))
				record("UserPromptSubmit")
				record("PostToolUse")
				if len(spawnAllEvents(dir)) != count {
					t.Fatal("nested chatter was recorded as parent work")
				}
			}
			record("PermissionRequest")
			events := spawnAllEvents(dir)
			if len(events) != 3 {
				t.Fatalf("got %d events", len(events))
			}
			last := events[len(events)-1]
			if last.Event != "PermissionRequest" || last.State != proto.StateWaiting || last.AgentID != agentID || last.Phase != "" || last.TurnEnd || last.Reply {
				t.Fatal("permission event changed the turn or lost waiting", last)
			}
			result := spawnEvaluateTurn(c.env, dir, meta, spawnProbe{}, 1)
			if result.State != proto.SpawnStateWaiting {
				t.Fatal("permission did not reach spawn state", result)
			}
			if code := spawnJoinCode(&result); code != 5 || result.Reason != proto.SpawnReasonApproval {
				t.Fatal("permission did not reach join approval", result)
			}
		})
	}
}
