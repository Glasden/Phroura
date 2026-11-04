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
	for _, scenario := range []string{"record", "exit exists", "wrong ancestry", "shared process", "stop ignored", "tui ignored", "directory fails", "events too large", "terminal absent"} {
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
			case "tui ignored":
				m.Mode = "tui"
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
