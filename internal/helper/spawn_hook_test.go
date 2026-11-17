package helper

import (
	"encoding/json"
	"os"
	"path"
	"strings"
	"testing"

	"phroura/internal/proto"
)

func TestSpawnHookGuards(t *testing.T) {
	for _, scenario := range []string{"record", "exit exists", "wrong ancestry", "shared process", "stop ignored", "directory fails", "events too large", "terminal absent"} {
		t.Run(scenario, func(t *testing.T) {
			e, d, m, _ := spawnFixture(t)
			spawnStarted(t, e, d)
			m.Kind = proto.AgentCodex
			getenv := e.Getenv
			e.Getenv = func(key string) string {
				if key == proto.SpawnEnvID {
					return testSpawnID
				}
				return getenv(key)
			}
			e.Getppid = func() int { return 44 }
			spawnFakeStat(t, e, 44, 43, "S", "104")
			spawnFakeStat(t, e, 43, 42, "S", "103")
			os.WriteFile(path.Join(e.ProcRoot, "43/cmdline"), []byte("codex\x00exec\x00"), 0600)
			// Recognition uses comm first. Fake an actual codex process in the ancestry.
			stat, _ := os.ReadFile(path.Join(e.ProcRoot, "43/stat"))
			os.WriteFile(path.Join(e.ProcRoot, "43/stat"), []byte(strings.Replace(string(stat), "shell (odd)", "codex", 1)), 0600)
			event := "SessionStart"
			switch scenario {
			case "exit exists":
				spawnWriteJSON(d, proto.SpawnExitFile, proto.SpawnExit{})
			case "wrong ancestry":
				spawnFakeStat(t, e, 43, 1, "S", "103")
			case "shared process":
				os.WriteFile(path.Join(e.ProcRoot, "43/cmdline"), []byte("codex\x00app-server\x00"), 0600)
			case "stop ignored":
				event = "Stop"
			case "events too large":
				f, err := d.OpenFile(proto.SpawnEventsFile, os.O_WRONLY, 0)
				if err != nil {
					t.Fatal(err)
				}
				if err := f.Truncate((1 << 20) + 1); err != nil {
					t.Fatal(err)
				}
				f.Close()
			case "directory fails":
				e.Getenv = func(key string) string {
					if key == "HOME" {
						return "/missing-spawn-home"
					}
					return getenv(key)
				}
			}
			spawnWriteJSON(d, proto.SpawnMetaFile, m)
			input := []byte(`{"hook_event_name":"` + event + `","session_id":"child-session","transcript_path":"/not-read/transcript"}`)
			p, err := parseAgentHook(codexAgent{}, hookStdin, input)
			if err != nil || p == nil {
				t.Fatal(p, err)
			}
			c := &cli{env: e}
			if scenario == "terminal absent" {
				e.Stdin = strings.NewReader(string(input))
				runHook(t, e, "codex")
			} else {
				c.recordSpawnHook(codexAgent{}, hookStdin, input, p)
			}
			events := spawnEvents(d)
			want := 1
			if scenario == "record" || scenario == "terminal absent" {
				want = 2
			}
			if len(events) != want {
				t.Fatalf("events %+v", events)
			}
			if scenario == "record" || scenario == "terminal absent" {
				r := spawnEvaluate(e, d, m, spawnProbe{})
				if r.AgentSessionID != "child-session" {
					t.Fatal(r)
				}
			}
		})
	}
}
func TestSpawnHookDirectoryAndTerminalIndependent(t *testing.T) {
	terminal := newHookTerminal(t, fakeOpts{})
	e := hookEnv(terminal)
	e.Stdin = strings.NewReader(`{"hook_event_name":"SessionStart","session_id":"child","transcript_path":"/not-read/transcript"}`)
	original := e.Getenv
	e.Getenv = func(k string) string {
		if k == proto.SpawnEnvID {
			return testSpawnID
		}
		return original(k)
	}
	runHook(t, e, "codex")
	if hookCallCount(terminal) != 1 {
		t.Fatal("failed directory prevented terminal delivery")
	}
	// Normal hook parsing is independent of the spawn directory's permissions.
	var status proto.SessionStatusParams
	terminal.mu.Lock()
	raw := terminal.calls[0].params
	terminal.mu.Unlock()
	if json.Unmarshal(raw, &status) != nil || status.Agent.SessionID != "child" {
		t.Fatal(status)
	}
}

func agySpawnHookFixture(t *testing.T) (*cli, *os.Root, string) {
	t.Helper()
	e, d, m, _ := spawnFixture(t)
	m.Kind, m.Mode = proto.AgentAgy, proto.SpawnModeTUI
	if err := spawnWriteJSON(d, proto.SpawnMetaFile, m); err != nil {
		t.Fatal(err)
	}
	spawnStarted(t, e, d)
	original := e.Getenv
	e.Getenv = func(k string) string {
		if k == proto.SpawnEnvID {
			return m.ID
		}
		return original(k)
	}
	e.Getppid = func() int { return 44 }
	spawnFakeStat(t, e, 44, 43, "S", "104")
	spawnFakeNamedStat(t, e, 43, "agy", 42, "S", "103")
	name := agyTranscript(t.TempDir(), agySpawnConversation)
	if err := os.MkdirAll(path.Dir(name), 0700); err != nil {
		t.Fatal(err)
	}
	return &cli{env: e}, d, name
}

func TestAgySpawnHookRefinesEventsAndReplies(t *testing.T) {
	for _, tc := range []struct {
		name, event, fixture, id, reply string
		count, initial                  int
		continues, bg                   bool
	}{
		{"first start", "PreInvocation", "c5750fad", "u0", "", 1, 1, false, false},
		{"user start", "PreInvocation", "e677975a", "u6", "", 7, 7, false, false},
		{"wake before write", "PreInvocation", "e677975a", "", "", 12, 12, true, false},
		{"wake after write", "PreInvocation", "e677975a", "", "", 13, 12, true, false},
		{"stop final", "Stop", "444892c2", "u6", "FD-DONE: the command finished.", 0, 0, false, false},
		{"stop background", "Stop", "444892c2", "u6", "The command is running in the background and I will wait for it to finish.", 10, 0, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, d, name := agySpawnHookFixture(t)
			if err := os.WriteFile(name, []byte(agySpawnFixture(t, tc.fixture, tc.count)), 0600); err != nil {
				t.Fatal(err)
			}
			input := agySpawnHook(t, tc.event, map[string]any{
				"transcriptPath": name, "initialNumSteps": tc.initial, "fullyIdle": !tc.bg,
				"lastUserInput": "private-user-input-sentinel", "error": "private-error-sentinel",
			})
			p, err := (agyAgent{}).ParseHook(hookStdin, input)
			if err != nil || p == nil {
				t.Fatal(p, err)
			}
			c.recordSpawnHook(agyAgent{}, hookStdin, input, p)
			events := spawnEvents(d)
			if len(events) != 2 {
				t.Fatal(events)
			}
			e := events[1]
			phase := ""
			if tc.event == "PreInvocation" {
				phase = proto.SpawnPhaseStart
			}
			if e.Event != tc.event || e.Phase != phase || e.TurnID != tc.id || e.Continues != tc.continues || e.BgWork != tc.bg || e.Reply != (tc.reply != "") || e.TurnEnd != (tc.event == "Stop") || e.SessionID != agySpawnConversation || e.Transcript != name {
				t.Fatal(e)
			}
			if e.Reply {
				b, err := d.ReadFile(path.Join(proto.SpawnRepliesDir, e.E+".md"))
				if err != nil || string(b) != tc.reply {
					t.Fatal(string(b), err)
				}
			}
			b, err := d.ReadFile(proto.SpawnEventsFile)
			if err != nil || strings.Contains(string(b), "private-") {
				t.Fatal("private hook fields reached events", err)
			}
		})
	}
}

type agyTurnRefineSpy struct {
	agyAgent
	calls *int
}

func (a agyTurnRefineSpy) RefineTurn(input []byte, r *turnReport) {
	*a.calls++
	a.agyAgent.RefineTurn(input, r)
}

func TestAgySpawnHookRefinesOnlyAfterGuards(t *testing.T) {
	for _, scenario := range []string{"record", "exit", "hard limit", "shared", "ancestry", "shell identity", "exec"} {
		t.Run(scenario, func(t *testing.T) {
			c, d, name := agySpawnHookFixture(t)
			if err := os.WriteFile(name, []byte(agySpawnFixture(t, "c5750fad", 1)), 0600); err != nil {
				t.Fatal(err)
			}
			switch scenario {
			case "exit":
				if err := spawnWriteJSON(d, proto.SpawnExitFile, proto.SpawnExit{}); err != nil {
					t.Fatal(err)
				}
			case "hard limit":
				f, err := d.OpenFile(proto.SpawnEventsFile, os.O_WRONLY, 0600)
				if err != nil {
					t.Fatal(err)
				}
				err = f.Truncate(maxSpawnHookHardBytes + 1)
				f.Close()
				if err != nil {
					t.Fatal(err)
				}
			case "shared":
				spawnFakeNamedStat(t, c.env, 43, "codex", 42, "S", "103")
				if err := os.WriteFile(path.Join(c.env.ProcRoot, "43/cmdline"), []byte("codex\x00app-server\x00"), 0600); err != nil {
					t.Fatal(err)
				}
			case "ancestry":
				spawnFakeNamedStat(t, c.env, 43, "agy", 1, "S", "103")
			case "shell identity":
				spawnFakeStat(t, c.env, 42, 1, "S", "999")
			case "exec":
				var m proto.SpawnMeta
				if !spawnJSON(d, proto.SpawnMetaFile, &m) {
					t.Fatal("missing meta")
				}
				m.Mode = proto.SpawnModeExec
				if err := spawnWriteJSON(d, proto.SpawnMetaFile, m); err != nil {
					t.Fatal(err)
				}
			}
			input := agySpawnHook(t, "PreInvocation", map[string]any{"transcriptPath": name})
			p, err := (agyAgent{}).ParseHook(hookStdin, input)
			if err != nil {
				t.Fatal(err)
			}
			calls := 0
			c.recordSpawnHook(agyTurnRefineSpy{calls: &calls}, hookStdin, input, p)
			want := 0
			if scenario == "record" {
				want = 1
			}
			if calls != want {
				t.Fatalf("RefineTurn called %d times; want %d", calls, want)
			}
		})
	}
}
