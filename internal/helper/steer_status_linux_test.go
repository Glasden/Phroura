package helper

import (
	"encoding/json"
	"fmt"
	"os"
	"path"
	"strconv"
	"strings"
	"testing"
	"time"

	"phroura/internal/proto"
)

func steerTestEnv(t *testing.T) (Env, string, string) {
	t.Helper()
	home, proc := t.TempDir(), t.TempDir()
	env := Env{ProcRoot: proc, Getuid: os.Getuid, HomeDir: func() (string, error) { return home, nil }}
	config := path.Join(t.TempDir(), "agent-config")
	return env, home, config
}

func setSteerProc(t *testing.T, env Env, pid int, environment, ticks string) {
	t.Helper()
	proc := path.Join(env.ProcRoot, strconv.Itoa(pid))
	setupTestWrite(t, path.Join(proc, "environ"), environment)
	setupTestWrite(t, path.Join(proc, "stat"), fmt.Sprintf("%d (agent with ) parens) S 1%s %s\n", pid, strings.Repeat(" 0", 17), ticks))
}

func TestAgentSteerClaude(t *testing.T) {
	env, home, config := steerTestEnv(t)
	const pid = 200
	name := path.Join(config, "keybindings.json")
	setSteerProc(t, env, pid, "HOME="+home+"\x00CLAUDE_CONFIG_DIR="+config+"\x00", "100")
	s := &serveState{cli: &cli{env: env}}
	for _, tc := range []struct {
		name, text string
		want       agentSteerState
	}{
		{"default immediate send", "", agentSteerState{Steer: proto.SteerSetup, SendNow: true, Withdraw: true}},
		{"no binding", "{}", agentSteerState{Steer: proto.SteerSetup, SendNow: true, Withdraw: true}},
		{"invalid", "{", agentSteerState{Steer: proto.SteerSetup}},
		{"oversized", strings.Repeat(" ", 1<<20) + "{}", agentSteerState{Steer: proto.SteerSetup}},
		{"submit with alias", `{"bindings":[{"context":"Chat","bindings":{"CONTROL+x ctrl+Y":"chat:queueSubmit"}}]}`, agentSteerState{Steer: proto.SteerReady, SendNow: true, Withdraw: true}},
		{"sendNow reassigned", `{"bindings":[{"context":"Chat","bindings":{"ctrl+x ctrl+y":"chat:queueSubmit","ctrl+x ctrl+s":null}}]}`, agentSteerState{Steer: proto.SteerReady, Withdraw: true}},
		{"prefix taken", `{"bindings":[{"context":"Chat","bindings":{"ctrl+x ctrl+y":"chat:queueSubmit","ctrl+x":"chat:other"}}]}`, agentSteerState{Steer: proto.SteerSetup, Withdraw: true}},
		{"submit taken", `{"bindings":[{"context":"Chat","bindings":{"ctrl+x ctrl+y":null}}]}`, agentSteerState{Steer: proto.SteerSetup, SendNow: true, Withdraw: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.text != "" {
				setupTestWrite(t, name, tc.text)
			}
			if got := s.agentSteer(proto.AgentClaude, pid); got != tc.want {
				t.Fatalf("state %+v, want %+v", got, tc.want)
			}
		})
	}
	if got := s.agentSteer(proto.AgentPi, pid); got != (agentSteerState{}) {
		t.Fatalf("unsupported agent: %+v", got)
	}
}

func TestAgentSteerCodexRestart(t *testing.T) {
	env, home, config := steerTestEnv(t)
	const pid = 200
	setupTestWrite(t, path.Join(env.ProcRoot, "stat"), "cpu 1 2 3\nbtime 500\n")
	name := path.Join(config, "config.toml")
	setupTestWrite(t, name, codexKeysFixture)
	alias := path.Join(home, ".codex")
	if err := os.Symlink(config, alias); err != nil {
		t.Fatal(err)
	}
	setSteerProc(t, env, pid, "HOME="+home+"\x00", "101")
	s := &serveState{cli: &cli{env: env}}
	ready := agentSteerState{Steer: proto.SteerReady, SendNow: true, Withdraw: true}
	if got := s.agentSteer(proto.AgentCodex, pid); got != ready {
		t.Fatalf("user config: %+v", got)
	}
	updateSteerRecord(home, name, time.Unix(502, 0).UTC().Format(time.RFC3339))
	if got := s.agentSteer(proto.AgentCodex, pid); got != (agentSteerState{Steer: proto.SteerRestart, SendNow: true, Withdraw: true}) {
		t.Fatalf("older process: %+v", got)
	}
	setSteerProc(t, env, pid, "HOME=/unrelated\x00CODEX_HOME="+alias+"\x00", "299")
	if got := s.agentSteer(proto.AgentCodex, pid); got != ready {
		t.Fatalf("same second: %+v", got)
	}
	setSteerProc(t, env, pid, "HOME="+home+"\x00", "")
	if got := s.agentSteer(proto.AgentCodex, pid); got != (agentSteerState{Steer: proto.SteerSetup, SendNow: true, Withdraw: true}) {
		t.Fatalf("unreadable start time: %+v", got)
	}
	updateSteerRecord(home, name, "")
	if got := s.agentSteer(proto.AgentCodex, pid); got != ready {
		t.Fatalf("record removed: %+v", got)
	}
	setupTestWrite(t, name, codexKeysFixture+"[tui.keymap.global]\nfoo=['ctrl-x']\n")
	if got := s.agentSteer(proto.AgentCodex, pid); got != (agentSteerState{Steer: proto.SteerSetup, SendNow: true, Withdraw: true}) {
		t.Fatalf("conflict: %+v", got)
	}
}

func TestAgentSteerCache(t *testing.T) {
	env, _, config := steerTestEnv(t)
	const pid = 200
	setSteerProc(t, env, pid, "CODEX_HOME="+config+"\x00", "100")
	name := path.Join(config, "config.toml")
	setupTestWrite(t, name, codexKeysFixture)
	at := time.Unix(1000, 0)
	if err := os.Chtimes(name, at, at); err != nil {
		t.Fatal(err)
	}
	s := &serveState{cli: &cli{env: env}}
	state := func(want string) {
		t.Helper()
		if got := s.agentSteer(proto.AgentCodex, pid).Steer; got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	}
	state(proto.SteerReady)
	changed := strings.Replace(codexKeysFixture, "ctrl-x ctrl-t", "ctrl-a ctrl-t", 1)
	setupTestWrite(t, name, changed)
	if err := os.Chtimes(name, at, at); err != nil {
		t.Fatal(err)
	}
	state(proto.SteerReady)
	if err := os.Chtimes(name, at, at.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	state(proto.SteerSetup)
	replacement := name + ".new"
	setupTestWrite(t, replacement, codexKeysFixture)
	if err := os.Chtimes(replacement, at, at.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(replacement, name); err != nil {
		t.Fatal(err)
	}
	state(proto.SteerReady)
	setupTestWrite(t, name, "{}")
	if err := os.Chtimes(name, at, at.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	state(proto.SteerSetup)
}

func TestTmuxSubscribeSteer(t *testing.T) {
	env, home, config := steerTestEnv(t)
	env.ProcRoot = writeProcTree(t, fakeProc{pid: 200, ppid: 1, comm: "claude"})
	setupTestWrite(t, path.Join(env.ProcRoot, "200/environ"), "HOME="+home+"\x00CLAUDE_CONFIG_DIR="+config+"\x00")
	rows := path.Join(t.TempDir(), "snapshot")
	setupTestWrite(t, rows, paneRecord("ph-test-1", "$1", home, "1793448000", "1", "@1", "claude", "1", "%1", "200", home, "claude", "1", "/tmp/private"))
	runner := searchFakeRunner(t, snapshotCommand(rows))
	env.LookPath = runner.env.LookPath
	peer := newServePeer(t, env, "--tmux-socket", runner.socket)
	peer.hello(t)
	assertSteer := func(snapshot proto.TmuxSnapshot, want string) {
		t.Helper()
		if len(snapshot.Sessions) != 1 || len(snapshot.Sessions[0].Windows) != 1 || len(snapshot.Sessions[0].Windows[0].Panes) != 1 {
			t.Fatalf("unexpected snapshot: %+v", snapshot)
		}
		agent := snapshot.Sessions[0].Windows[0].Panes[0].Agent
		if agent == nil || agent.Kind != proto.AgentClaude || agent.Steer != want {
			t.Fatalf("agent = %+v, want steer %q", agent, want)
		}
	}
	var initial proto.TmuxSnapshot
	if err := peer.call(proto.MethodTmuxSubscribe, proto.TmuxSubscribeParams{IntervalMs: 500}, &initial); err != nil {
		t.Fatal(err)
	}
	assertSteer(initial, proto.SteerSetup)
	setupTestWrite(t, path.Join(config, "keybindings.json"), `{"bindings":[`+claudeKeysBlock+`]}`)
	select {
	case snapshot := <-peer.changes:
		assertSteer(snapshot, proto.SteerReady)
	case <-time.After(3 * time.Second):
		t.Fatal("no steer update from the poller")
	}
}

func TestSetupCodexSteerRecord(t *testing.T) {
	home := setupTestHome(t)
	config := t.TempDir()
	dir := path.Join(home, ".codex")
	if err := os.Symlink(config, dir); err != nil {
		t.Fatal(err)
	}
	flags := []string{"--agent", "codex", "--keys", "--no-hooks", "--no-docs"}
	recordsName := path.Join(home, ".phroura", steerRecordName)
	setupTestOK(t, append([]string{"--check"}, flags...)...)
	if _, err := os.Stat(recordsName); !os.IsNotExist(err) {
		t.Fatalf("check touched steer record: %v", err)
	}
	setupTestOK(t, flags...)
	records := func() map[string]string {
		t.Helper()
		var r steerRecords
		if err := json.Unmarshal([]byte(setupTestRead(t, recordsName)), &r); err != nil {
			t.Fatal(err)
		}
		return r.Codex
	}
	name := path.Join(config, "config.toml")
	current := records()
	stamp := current[name]
	if at, err := time.Parse(time.RFC3339, stamp); len(current) != 1 || err != nil || at.UTC().Format(time.RFC3339) != stamp {
		t.Fatalf("applied record: %+v", current)
	}
	if info, err := os.Lstat(recordsName); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("record stat: %v %v", info, err)
	}
	setupTestOK(t, flags...)
	if records()[name] != stamp {
		t.Fatal("idempotent apply modified the timestamp")
	}
	setupTestOK(t, append([]string{"--remove"}, flags...)...)
	if len(records()) != 0 {
		t.Fatal("remove retained the timestamp")
	}
	for i := range 35 {
		updateSteerRecord(home, fmt.Sprintf("/config/%02d/config.toml", i), time.Unix(1000+int64(i), 0).UTC().Format(time.RFC3339))
	}
	r := records()
	if len(r) != 32 || r["/config/02/config.toml"] != "" || r["/config/03/config.toml"] == "" || r["/config/34/config.toml"] == "" {
		t.Fatalf("wrong eviction: %+v", r)
	}
}
