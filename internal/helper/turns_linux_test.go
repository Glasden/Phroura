package helper

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path"
	"reflect"
	"strings"
	"testing"
	"time"

	"phroura/internal/proto"
)

func turnsTestSnapshot(name, state string, ids ...string) proto.TmuxSnapshot {
	panes := []proto.TmuxPane{}
	for _, id := range ids {
		panes = append(panes, proto.TmuxPane{ID: id, Agent: &proto.PaneAgent{Kind: "claude", TranscriptPath: name, State: state}})
	}
	return proto.TmuxSnapshot{Sessions: []proto.TmuxSession{{Windows: []proto.TmuxWindow{{Panes: panes}}}}}
}

func turnsTestState(t *testing.T, content string) (*serveState, string) {
	t.Helper()
	name := chatTestFile(t, content)
	s := &serveState{cli: &cli{env: testMethodEnv(t)}}
	s.turns.snapshot = turnsTestSnapshot(name, proto.StateRunning, "%3")
	return s, name
}

func TestTurnsRecordIncrementalCacheAndReplacement(t *testing.T) {
	s, name := turnsTestState(t, strings.Repeat(turnsUser+turnsReply+turnsEnd, 8))
	ctx := context.Background()
	s.turns.snapshot = turnsTestSnapshot(name, proto.StateRunning, "%3", "%4")
	panes := s.turnsSnapshot(ctx, true)
	if len(panes) != 2 || len(panes[0].Turns) != 5 || !reflect.DeepEqual(panes[0].Turns, panes[1].Turns) || len(s.turns.records) != 1 {
		t.Fatalf("panes=%+v records=%d", panes, len(s.turns.records))
	}
	var cached *turnsRecord
	for _, r := range s.turns.records {
		cached = r
	}
	cursor := cached.cursor
	panes = s.turnsSnapshot(ctx, true)
	for _, r := range s.turns.records {
		if r != cached || r.cursor != cursor {
			t.Fatal("unchanged file lost cache")
		}
	}
	partial := strings.TrimSuffix(turnsUser, "\n")
	chatAppend(t, name, partial)
	panes = s.turnsSnapshot(ctx, true)
	if cached.cursor != cursor || panes[0].Turns[4].End != "done" {
		t.Fatal("parsed incomplete line")
	}
	chatAppend(t, name, "\n"+turnsWork)
	panes = s.turnsSnapshot(ctx, true)
	if len(panes[0].Turns) != 5 || panes[0].Turns[4].End != "" || panes[0].Turns[4].Steps != 1 || cached.cursor <= cursor {
		t.Fatalf("append=%+v", panes[0])
	}
	// A state change completes the last turn without reparsing the record.
	s.turns.snapshot = turnsTestSnapshot(name, proto.StateIdle, "%3", "%4")
	panes = s.turnsSnapshot(ctx, true)
	if panes[0].Turns[4].End != "done" || panes[0].Turns[4].DurationMs != nil {
		t.Fatalf("idle=%+v", panes[0])
	}
	oldIdentity := cached.identity
	writeTestFile(t, name+".new", turnsUser+turnsReply)
	if err := os.Rename(name+".new", name); err != nil {
		t.Fatal(err)
	}
	panes = s.turnsSnapshot(ctx, true)
	if len(panes[0].Turns) != 1 || panes[0].Turns[0].Reply == "" {
		t.Fatalf("replacement=%+v", panes)
	}
	for _, r := range s.turns.records {
		if r.identity == oldIdentity {
			t.Fatal("replacement reused identity")
		}
	}
	// Truncation on the same inode must also reset old summaries.
	writeTestFile(t, name, turnsUser)
	panes = s.turnsSnapshot(ctx, true)
	if len(panes[0].Turns) != 1 || panes[0].Turns[0].Reply != "" || panes[0].Turns[0].Steps != 0 {
		t.Fatalf("truncated=%+v", panes)
	}
}

func TestTurnsAgyAgentDirDoesNotCountChanges(t *testing.T) {
	root := t.TempDir()
	name := agyTranscript(root, agyTestID)
	document := path.Join(root, "antigravity-cli", "brain", agyTestID, "plan.md")
	workspace := path.Join(root, "project", "code.go")
	writeTestFile(t, name, agyRevisionLine("USER_INPUT", 0, "DONE", "<USER_REQUEST>Update the code</USER_REQUEST>")+
		agyArtifactCall(t, 1, "write_file", map[string]any{"Path": document})+
		agyRevisionLine("GENERIC", 2, "DONE", "Updated (+9/-3 lines)"))
	s := &serveState{cli: &cli{env: testMethodEnv(t)}}
	s.turns.snapshot = turnsTestSnapshot(name, proto.StateRunning, "%3")
	s.turns.snapshot.Sessions[0].Windows[0].Panes[0].Agent.Kind = proto.AgentAgy
	check := func(steps, files, added, removed int) {
		t.Helper()
		panes := s.turnsSnapshot(t.Context(), true)
		if len(panes) != 1 || len(panes[0].Turns) != 1 {
			t.Fatal("expected one turn")
		}
		turn := panes[0].Turns[0]
		if turn.Steps != steps || turn.Files != files || turn.Added != added || turn.Removed != removed {
			t.Fatalf("steps = %d, files = %d, added = %d, removed = %d", turn.Steps, turn.Files, turn.Added, turn.Removed)
		}
	}
	check(1, 0, 0, 0)
	chatAppend(t, name, agyArtifactCall(t, 3, "edit_file", map[string]any{"Path": workspace})+
		agyRevisionLine("GENERIC", 4, "DONE", "Updated (+2/-1 lines)")+
		agyArtifactCall(t, 5, "edit_file", map[string]any{"Path": document})+
		agyRevisionLine("GENERIC", 6, "DONE", "Updated (+5/-1 lines)"))
	check(3, 1, 2, 1)
}

func TestTurnsBoundedInitialAndPartial(t *testing.T) {
	for _, tc := range []struct {
		name, content string
		partial       bool
		turns         int
	}{
		{"empty", "", false, 0},
		{"missing start", turnsWork + turnsReply + turnsEnd, true, 1},
		{"cap cuts line", turnsUser + strings.Repeat("x", int(turnsScanBytes)) + "\n" + turnsReply + turnsEnd, true, 1},
		{"no complete line in cap", turnsUser + strings.Repeat("x", int(turnsScanBytes)+10), true, 1},
		{"one start in cap", strings.Repeat("x", int(turnsScanBytes)) + "\n" + turnsUser + turnsReply, false, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, name := turnsTestState(t, tc.content)
			panes := s.turnsSnapshot(context.Background(), true)
			if len(panes) != 1 || len(panes[0].Turns) != tc.turns {
				t.Fatalf("panes=%+v", panes)
			}
			if tc.turns > 0 && panes[0].Turns[0].Partial != tc.partial {
				t.Fatalf("partial=%+v", panes[0])
			}
			if tc.name == "no complete line in cap" {
				chatAppend(t, name, "\n"+turnsUser+turnsReply)
				panes = s.turnsSnapshot(context.Background(), true)
				if len(panes[0].Turns) != 2 || !panes[0].Turns[0].Partial || panes[0].Turns[0].End != "done" || panes[0].Turns[1].Origin != "user" {
					t.Fatalf("completed oversized fragment=%+v", panes)
				}
			}
		})
	}
}

func TestTurnsEligibilityAndLastAt(t *testing.T) {
	s, name := turnsTestState(t, turnsUser+`{"type":"progress","timestamp":"2026-11-14T09:00:00Z"}`+"\n")
	ctx := context.Background()
	panes := s.turnsSnapshot(ctx, true)
	if len(panes) != 1 || panes[0].LastAt != "2026-11-14T09:00:00Z" {
		t.Fatalf("lastAt=%+v", panes)
	}
	for _, tc := range []struct {
		name   string
		change func()
	}{
		{"no agent", func() { s.turns.snapshot.Sessions[0].Windows[0].Panes[0].Agent = nil }},
		{"unsupported", func() { s.turns.snapshot.Sessions[0].Windows[0].Panes[0].Agent.Kind = "other" }},
		{"no path", func() { s.turns.snapshot.Sessions[0].Windows[0].Panes[0].Agent.TranscriptPath = "" }},
		{"bad layout", func() { s.turns.snapshot.Sessions[0].Windows[0].Panes[0].Agent.TranscriptPath = "/tmp/unrelated.jsonl" }},
		{"missing", func() {
			if err := os.Remove(name); err != nil {
				t.Fatal(err)
			}
		}},
		{"symlink", func() {
			os.Remove(name)
			if err := os.Symlink(name+".target", name); err != nil {
				t.Fatal(err)
			}
		}},
		{"directory", func() {
			os.Remove(name)
			if err := os.Mkdir(name, 0700); err != nil {
				t.Fatal(err)
			}
		}},
		{"wrong owner", func() { s.cli.env.Getuid = func() int { return os.Getuid() + 1 } }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, name = turnsTestState(t, turnsUser)
			tc.change()
			if panes := s.turnsSnapshot(ctx, true); len(panes) != 0 || len(s.turns.records) != 0 {
				t.Fatalf("ineligible=%+v", panes)
			}
		})
	}
}

func turnsEvent(t *testing.T, p *servePeer) proto.TurnsChangedParams {
	t.Helper()
	var event proto.TurnsChangedParams
	waitMethodNotification(t, p, proto.NotifyTurnsChanged, &event)
	return event
}

func turnsNoEvent(t *testing.T, p *servePeer) {
	t.Helper()
	timer := time.NewTimer(650 * time.Millisecond)
	defer timer.Stop()
	for {
		select {
		case e := <-p.notifications:
			if e.method == proto.NotifyTurnsChanged {
				t.Fatalf("unexpected turns event: %s", e.raw)
			}
		case <-timer.C:
			return
		}
	}
}

func TestTurnsServeSubscribeAppendModesAndGone(t *testing.T) {
	// The actual CLI dispatcher and tmux polling worker run over protocol pipes.
	// Only tmux output and /proc/agent state are synthetic fixtures.
	env, config := claudeSelfStateEnv(t)
	writeClaudeSelfState(t, config, "busy", selfStateSessionID, "/workspace/app")
	name := path.Join(config, "projects/-workspace-app", selfStateSessionID+".jsonl")
	writeTestFile(t, name, turnsUser)
	rows := path.Join(t.TempDir(), "panes")
	writeTestFile(t, rows, paneRecord("ph-test-1", "$1", "/workspace/app", "1793448000", "0", "@0", "bash", "1", "%3", "100", "/workspace/app", "bash", "1", "/tmp/private"))
	tool := path.Join(t.TempDir(), "tmux")
	writeTestFile(t, tool, "#!/bin/sh\n"+snapshotCommand(rows))
	if err := os.Chmod(tool, 0700); err != nil {
		t.Fatal(err)
	}
	env.LookPath = func(kind string) (string, error) {
		if kind == "tmux" {
			return tool, nil
		}
		return "", exec.ErrNotFound
	}
	p := newServePeer(t, env)
	p.hello(t)
	var baseline proto.TurnsSubscribeResult
	if err := p.call(proto.MethodTurnsSubscribe, proto.TurnsSubscribeParams{}, &baseline); err != nil {
		t.Fatal(err)
	}
	if baseline.Panes == nil || len(baseline.Panes) != 0 {
		t.Fatalf("without tmux subscription=%+v", baseline)
	}
	if err := p.call(proto.MethodTmuxSubscribe, proto.TmuxSubscribeParams{IntervalMs: 500}, nil); err != nil {
		t.Fatal(err)
	}
	event := turnsEvent(t, p)
	if len(event.Panes) != 1 || len(event.Panes[0].Turns) != 1 || event.Panes[0].Turns[0].Prompt != "fix the tests" {
		t.Fatalf("first=%+v", event)
	}
	chatAppend(t, name, turnsWork)
	turnsNoEvent(t, p) // changed lastAt and steps must not wake background clients
	if err := p.call(proto.MethodTurnsSubscribe, proto.TurnsSubscribeParams{Steps: true}, &baseline); err != nil {
		t.Fatal(err)
	}
	if len(baseline.Panes) != 1 || baseline.Panes[0].Turns[0].Steps != 1 || baseline.Panes[0].Turns[0].Step == nil {
		t.Fatalf("upgrade=%+v", baseline)
	}
	chatAppend(t, name, turnsReply+turnsEnd)
	event = turnsEvent(t, p)
	if len(event.Panes) != 1 || event.Panes[0].Turns[0].End != "done" || event.Panes[0].Turns[0].Reply == "" || event.Panes[0].Turns[0].Files != 1 {
		t.Fatalf("done=%+v", event)
	}
	if err := p.call(proto.MethodTurnsSubscribe, proto.TurnsSubscribeParams{}, &baseline); err != nil {
		t.Fatal(err)
	}
	if baseline.Panes[0].Turns[0].Reply == "" {
		t.Fatal("resubscribe omitted completed details")
	}
	chatAppend(t, name, turnsUser)
	event = turnsEvent(t, p)
	if len(event.Panes[0].Turns) != 2 || event.Panes[0].Turns[1].Origin != "user" || event.Panes[0].Turns[1].End != "" {
		t.Fatalf("new turn=%+v", event)
	}
	chatAppend(t, name, turnsWork)
	turnsNoEvent(t, p)
	writeClaudeSelfState(t, config, "idle", selfStateSessionID, "/workspace/app")
	event = turnsEvent(t, p)
	if event.Panes[0].Turns[1].End != "done" || event.Panes[0].Turns[1].DurationMs != nil || event.Panes[0].Turns[1].Steps != 1 {
		t.Fatalf("idle=%+v", event)
	}
	// Switching transcript paths removes the old summary and adds the new one
	// in one event, after the corresponding tmux.changed snapshot.
	newID := "00000000-0000-4000-a000-000000000001"
	newName := path.Join(config, "projects/-workspace-app", newID+".jsonl")
	writeTestFile(t, newName, turnsUser+turnsReply+turnsEnd)
	writeClaudeSelfState(t, config, "idle", newID, "/workspace/app")
	event = turnsEvent(t, p)
	if !reflect.DeepEqual(event.Gone, []string{"%3"}) || len(event.Panes) != 1 || event.Panes[0].Path != newName {
		t.Fatalf("switch=%+v", event)
	}
	writeTestFile(t, rows+".next", "")
	if err := os.Rename(rows+".next", rows); err != nil {
		t.Fatal(err)
	}
	event = turnsEvent(t, p)
	if !reflect.DeepEqual(event.Gone, []string{"%3"}) || len(event.Panes) != 0 {
		t.Fatalf("gone=%+v", event)
	}
	for range 2 {
		if err := p.call(proto.MethodTurnsUnsubscribe, proto.TurnsUnsubscribeParams{}, nil); err != nil {
			t.Fatal(err)
		}
	}
	turnsNoEvent(t, p)
	if strings.Contains(p.logs.String(), "fix the tests") || strings.Contains(p.logs.String(), "All tests pass") {
		t.Fatal("summary text leaked to stderr")
	}
	home, err := env.homeDir()
	if err != nil {
		t.Fatal(err)
	}
	log, err := os.ReadFile(path.Join(home, ".phroura/logs/serve.log"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if strings.Contains(string(log), "fix the tests") || strings.Contains(string(log), "All tests pass") {
		t.Fatal("summary text leaked to serve.log")
	}
}

func TestTurnsServeNoTmuxAndInvalidParams(t *testing.T) {
	env := testMethodEnv(t)
	p := newServePeer(t, env)
	p.hello(t)
	// Existing tmux.subscribe reports unsupported when the executable is absent;
	// turns.subscribe itself must still succeed with an empty array.
	requireCode(t, p.call(proto.MethodTmuxSubscribe, proto.TmuxSubscribeParams{}, nil), proto.CodeUnsupported)
	var result proto.TurnsSubscribeResult
	if err := p.call(proto.MethodTurnsSubscribe, struct{}{}, &result); err != nil {
		t.Fatal(err)
	}
	if result.Panes == nil || len(result.Panes) != 0 {
		t.Fatalf("no tmux=%+v", result)
	}
	var raw json.RawMessage = []byte(`{"steps":"SUMMARY_SENTINEL"}`)
	err := p.call(proto.MethodTurnsSubscribe, raw, nil)
	requireCode(t, err, proto.CodeInvalidParams)
	if strings.Contains(err.Error(), "SUMMARY_SENTINEL") || strings.Contains(p.logs.String(), "SUMMARY_SENTINEL") {
		t.Fatal("malformed request leaked text")
	}
}
