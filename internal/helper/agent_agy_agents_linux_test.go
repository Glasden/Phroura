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
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"phroura/internal/proto"
)

const (
	agyS38Parent   = "c6ef2f9d-8a4b-46e0-9e45-caf4b702c038"
	agyS38Workflow = "11d769bf-8ecf-4566-9c8a-bf1834165857"
	agyS38Swarm    = "72cc4f01-c09a-4000-a02a-3f6e97ecec25"
	agyS38Add      = "b44c518a-3477-4fea-a832-d0b5d1245e57"
	agyS38Killed   = "b937adac-c3d7-477f-84b8-384159afe4c4"
	agyS38Cut      = "fe95a5ae-743b-41af-ac67-e327d41fab95"
)

func agyS38Fixture(t *testing.T) (Env, string, string) {
	t.Helper()
	env := testMethodEnv(t)
	home := t.TempDir()
	root := path.Join(home, ".gemini")
	brain := path.Join(root, "antigravity-cli", "brain")
	if err := os.CopyFS(brain, os.DirFS("testdata/agy/s38/brain")); err != nil {
		t.Fatal(err)
	}
	env.ProcRoot = path.Join(home, "proc")
	getenv := env.Getenv
	env.Getenv = func(key string) string {
		if key == "HOME" {
			return home
		}
		return getenv(key)
	}
	return env, root, brain
}

func agyS38Process(t *testing.T, env Env, root, id, at string) {
	t.Helper()
	start := agyS38Time(t, at)
	const pid, ticks = 41, 121
	proc := path.Join(env.ProcRoot, "41")
	writeTestFile(t, path.Join(env.ProcRoot, "stat"), fmt.Sprintf("cpu 10 20\nbtime %d\n", start.Unix()-ticks/100))
	writeTestFile(t, path.Join(proc, "stat"), fmt.Sprintf("%d (agy) S 1%s %d 0\n", pid, strings.Repeat(" 0", 17), ticks))
	fds := path.Join(proc, "fd")
	if err := os.MkdirAll(fds, 0o700); err != nil {
		t.Fatal(err)
	}
	lock := path.Join(fds, "7")
	if _, err := os.Lstat(lock); os.IsNotExist(err) {
		if err := os.Symlink(path.Join(root, "antigravity-cli", "presence", id+".lock"), lock); err != nil {
			t.Fatal(err)
		}
	} else if err != nil {
		t.Fatal(err)
	}
}

func agyS38Time(t *testing.T, raw string) time.Time {
	t.Helper()
	at, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		t.Fatal(err)
	}
	return at
}

func agyReadFixture(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func agyRewriteAt(t *testing.T, name, text string, mtime time.Time) {
	t.Helper()
	writeTestFile(t, name, text)
	if err := os.Chtimes(name, mtime, mtime); err != nil {
		t.Fatal(err)
	}
}

func agyAppendFixture(t *testing.T, name, text string) {
	t.Helper()
	f, err := os.OpenFile(name, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(text); err != nil {
		t.Fatal(err)
	}
}

func TestAgyAgentsParallelRewindAndNested(t *testing.T) {
	env, _, brain := agyS38Fixture(t)
	record := agyRecordPath(brain, agyS38Parent)
	var cache chatAgentsCache
	next := func() map[string]proto.ChatSubagent {
		t.Helper()
		got := (agyAgent{}).ChatAgents(env, record, &cache)
		if !got.Valid() {
			t.Fatalf("invalid snapshot: %+v", got)
		}
		byID := make(map[string]proto.ChatSubagent)
		for _, item := range got.Subagents {
			byID[item.ID] = item
		}
		return byID
	}
	got := next()
	for id, tool := range map[string]string{
		agyS38Add: "s2", "b1e973cd-5d15-47ac-b4f4-d3a432b8f586": "s3",
		"cea63066-dcb6-4e6f-a922-2bfc1565660d": "s66",
		"89ec12d3-e6f7-4158-a660-96435964e5ee": "s67",
		"365cd8e1-55e8-4b7b-99da-90b4da2cf4c5": "s68",
		"a3ec5fca-df99-401c-8a7c-6c4b1088ea22": "s54",
	} {
		if got[id].ToolID != tool {
			t.Errorf("%s: got %q, want %q", id, got[id].ToolID, tool)
		}
	}
	stopped := got[agyS38Killed]
	if stopped.State != proto.ChatAgentStopped || stopped.EndedAt != "2026-11-24T13:10:29Z" {
		t.Errorf("killed: %+v", stopped)
	}
	completed := got[agyS38Add]
	if completed.State != proto.ChatAgentDone || completed.StartedAt != "2026-11-24T12:56:14Z" ||
		completed.EndedAt != "2026-11-24T12:59:19Z" || completed.Model != "gemini-4-carbon-medium" {
		t.Errorf("rewoken: %+v", completed)
	}
	const nester = "af97b112-3815-489f-9484-a1cd9fe964be"
	const leaf = "de94b149-2c77-4094-82e4-3a6db398aee5"
	if got[leaf].Parent != nester {
		t.Errorf("nested: %+v", got[leaf])
	}
	nested := agyRecordPath(brain, nester)
	// The spike captured the Leaf descriptor but no Nester transcript.
	writeTestFile(t, nested, `{"step_index":0,"type":"SYSTEM_MESSAGE"}`+"\n"+
		`{"step_index":2,"type":"GENERIC","content":"{\"conversationId\":\"`+leaf+`\"}"}`+"\n"+
		`{"step_index":1,"type":"PLANNER_RESPONSE","tool_calls":[{"name":"invoke_subagent"}]}`+"\n")
	if child := next()[leaf]; child.ToolID != "s2" || child.Parent != nester {
		t.Errorf("nested result pairing: %+v", child)
	}
	var childCache chatAgentsCache
	if child := (agyAgent{}).ChatAgents(env, nested, &childCache); !child.Empty() {
		t.Errorf("child record exposed an agents snapshot: %+v", child)
	}

	file := path.Join(agySys(brain, agyS38Parent), "subagents", nester+".json")
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	got = next()
	if _, present := got[nester]; present || got[leaf].ID != "" {
		t.Errorf("removed descriptor left its subtree: %+v", got)
	}

	// Drop the entire parallel group from the active index before its
	// descriptors are removed, and still recover Add Reader's earlier ID.
	agyAppendFixture(t, record, `{"step_index":64,"type":"USER_INPUT"}`+"\n")
	got = next()
	if got["cea63066-dcb6-4e6f-a922-2bfc1565660d"].ToolID != "" || got[agyS38Add].ToolID != "s2" {
		t.Errorf("rewind left obsolete result IDs: %+v", got)
	}

	// Shrinking the parent transcript invalidates the index. The first real
	// child message then supplies the result ID.
	data := agyReadFixture(t, record)
	first, _, _ := strings.Cut(data, "\n")
	writeTestFile(t, record, first+"\n")
	if child := next()[agyS38Add]; child.ToolID != "s2" {
		t.Errorf("sourceMetadata fallback: %+v", child)
	}
}

func TestAgyAgentsProcessAndRevival(t *testing.T) {
	env, root, brain := agyS38Fixture(t)
	record := agyRecordPath(brain, agyS38Parent)
	child := agyRecordPath(brain, agyS38Cut)
	meta := path.Join(agySys(brain, agyS38Parent), "subagents", agyS38Cut+".json")
	writeTestFile(t, meta, `{"conversationId":"`+agyS38Cut+`","state":"SUBAGENT_STATE_ALIVE"}`)
	var cache chatAgentsCache
	state := func(want string) {
		t.Helper()
		got := (agyAgent{}).ChatAgents(env, record, &cache)
		for _, item := range got.Subagents {
			if item.ID == agyS38Cut {
				if item.State != want {
					t.Fatalf("state %q, want %q", item.State, want)
				}
				return
			}
		}
		t.Fatal("child not found")
	}
	state(proto.ChatAgentInterrupted)
	agyS38Process(t, env, root, agyS38Parent, "2026-11-24T13:16:48Z")
	state(proto.ChatAgentRunning) // same second as the last record
	agyS38Process(t, env, root, agyS38Parent, "2026-11-24T13:16:49Z")
	state(proto.ChatAgentInterrupted)
	agyAppendFixture(t, child, `{"step_index":3,"type":"SYSTEM_MESSAGE","created_at":"2026-11-24T13:16:50Z"}`+"\n")
	state(proto.ChatAgentRunning)
	agyAppendFixture(t, child, `{"step_index":4,"type":"ERROR_MESSAGE","created_at":"2026-11-24T13:16:51Z"}`+"\n")
	state(proto.ChatAgentFailed)
}

func TestAgyAgentsWorkflowResults(t *testing.T) {
	env, _, brain := agyS38Fixture(t)
	record, sys := agyRecordPath(brain, agyS38Workflow), agySys(brain, agyS38Workflow)
	task := path.Join(sys, "tasks", "task-500.log")
	writeTestFile(t, task, "- [phase] command\n")
	agyAppendFixture(t, record, `{"step_index":499,"type":"PLANNER_RESPONSE","tool_calls":[{"name":"run_command"}]}`+"\n"+
		`{"step_index":500,"type":"GENERIC","status":"RUNNING","content":"Tool is running as a background task with task id: `+agyS38Workflow+`/task-500"}`+"\n")
	var cache chatAgentsCache
	got := (agyAgent{}).ChatAgents(env, record, &cache)
	if !got.Valid() || len(got.Workflows) != 7 {
		t.Fatalf("workflows: %+v", got.Workflows)
	}
	for i, want := range []struct {
		run, state, endedAt string
		phases              []string
	}{
		{"s2", proto.ChatAgentDone, "2026-11-24T13:03:42Z", []string{"Read", "Combine"}},
		{"s8", proto.ChatAgentFailed, "2026-11-24T13:09:00Z", []string{"Slow", "Fail"}},
		{"s15", proto.ChatAgentStopped, "2026-11-24T13:10:39Z", []string{"Long"}},
		{"s23", proto.ChatAgentInterrupted, "", []string{"Exit test"}},
		{"s29", proto.ChatAgentDone, "2026-11-24T13:29:21Z", []string{"Multi turn"}},
		{"s36", proto.ChatAgentFailed, "", nil},
		{"s40", proto.ChatAgentDone, "", []string{"Quick"}},
	} {
		w := got.Workflows[i]
		if w.Run != want.run || w.State != want.state || (want.endedAt != "" && w.EndedAt != want.endedAt) ||
			!slices.Equal(w.Phases, want.phases) {
			t.Errorf("workflow %s: %+v", want.run, w)
		}
	}
	w := got.Workflows
	if len(w[0].Agents) != 4 || w[0].File != path.Join(sys, "steps/2/output.txt") ||
		w[0].Agents[0].Model != "gemini-4-hydrogen-tiered-high" || w[0].Agents[3].Phase != "Combine" {
		t.Errorf("completed workflow: %+v", w[0])
	}
	if len(w[1].Agents) != 3 || w[1].Agents[2].State != proto.ChatAgentFailed || strings.Contains(w[1].Error, "Traceback") {
		t.Errorf("failed workflow: %+v", w[1])
	}
	if len(w[2].Agents) != 2 || w[2].Agents[0].State != proto.ChatAgentStopped ||
		len(w[3].Agents) != 2 || w[3].Agents[1].State != proto.ChatAgentInterrupted || w[3].EndedAt != "" {
		t.Errorf("cancelled or interrupted: %+v %+v", w[2], w[3])
	}
	if len(w[4].Agents) != 1 || w[4].Agents[0].State != proto.ChatAgentDone || w[4].Agents[0].Label != "Turn taker" {
		t.Errorf("multi-turn workflow: %+v", w[4])
	}
	if !strings.HasPrefix(w[5].Error, "workflow execution failed") || w[5].EndedAt != w[5].StartedAt ||
		w[6].File != path.Join(sys, "steps/40/output.txt") || w[6].EndedAt != w[6].StartedAt {
		t.Errorf("synchronous workflows: %+v %+v", w[5], w[6])
	}
	if _, touched := cache.agy.files[task]; touched {
		t.Error("command log entered the workflow cache")
	}
}

func TestAgyAgentsWorkflowLogRewriteAndPartialParent(t *testing.T) {
	env, root, brain := agyS38Fixture(t)
	record, sys := agyRecordPath(brain, agyS38Workflow), agySys(brain, agyS38Workflow)
	full := agyReadFixture(t, record)
	prefix := bytes.SplitAfter([]byte(full), []byte("\n"))
	var partial strings.Builder
	for _, line := range prefix {
		_, _ = partial.Write(line)
		if bytes.HasPrefix(line, []byte(`{"step_index":29,`)) {
			break
		}
	}
	incomplete := `{"step_index":30,"type":"SYSTEM_MESSAGE","content":"[Message] timestamp=2026-11-24T13:29:21Z sender=` + agyS38Workflow + `/task-29 content=Task id finished with result:\nresult"}`
	writeTestFile(t, record, partial.String()+incomplete)
	agyS38Process(t, env, root, agyS38Workflow, "2026-11-24T13:27:35Z")
	task29 := path.Join(sys, "tasks/task-29.log")
	task23 := path.Join(sys, "tasks/task-23.log")
	latest := agyReadFixture(t, task29)
	agyRewriteAt(t, task29, agyReadFixture(t, path.Join(sys, "task-log-versions/task-29.log__1795526907.361")), agyS38Time(t, "2026-11-24T13:27:35Z"))
	agyRewriteAt(t, task23, agyReadFixture(t, path.Join(sys, "task-log-versions/task-23.log__1795526418.763")), agyS38Time(t, "2026-11-24T13:20:19Z"))
	var cache chatAgentsCache
	next := func() []proto.ChatWorkflow {
		t.Helper()
		got := (agyAgent{}).ChatAgents(env, record, &cache).Workflows
		if len(got) != 5 {
			t.Fatalf("workflows: %+v", got)
		}
		return got
	}
	first := next()
	if first[3].Run != "s23" || len(first[3].Agents) != 0 || !reflect.DeepEqual(first[3].Phases, []string{"Exit test"}) ||
		first[4].State != proto.ChatAgentRunning || len(first[4].Agents) != 1 || first[4].Agents[0].State != proto.ChatAgentRunning {
		t.Fatalf("in-progress logs: %+v", first)
	}
	agyRewriteAt(t, task29, latest, agyS38Time(t, "2026-11-24T13:29:20Z"))
	second := next()[4]
	if second.State != proto.ChatAgentRunning || len(second.Agents) != 1 || second.Agents[0].State != proto.ChatAgentDone {
		t.Fatalf("log rewrite changed workflow before notification: %+v", second)
	}
	agyAppendFixture(t, record, "\n")
	third := next()[4]
	if third.State != proto.ChatAgentDone || third.EndedAt != "2026-11-24T13:29:21Z" {
		t.Fatalf("notification did not finish workflow: %+v", third)
	}
}

func TestAgyAgentsSubagentsSubscription(t *testing.T) {
	env, _, brain := agyS38Fixture(t)
	peer := newServePeer(t, env)
	peer.hello(t)
	p := proto.SubagentsSubscribeParams{SubscriptionID: "sa_agy", Agent: proto.AgentAgy, Path: agyRecordPath(brain, agyS38Parent)}
	if err := peer.call(proto.MethodSubagentsSubscribe, p, nil); err != nil {
		t.Fatal(err)
	}
	event := subagentsEvent(t, peer)
	if event.SubscriptionID != p.SubscriptionID || event.Agents == nil || len(event.Agents.Subagents) == 0 {
		t.Fatalf("missing agy snapshot: %+v", event)
	}
}

func TestAgyAgentsRecordAndDirectoryBounds(t *testing.T) {
	env, _, brain := agyS38Fixture(t)
	file := agyRecordPath(brain, agyS38Killed)
	old := `{"step_index":1,"type":"PLANNER_RESPONSE","created_at":"2026-11-24T13:00:00Z","model":"old"}` + "\n"
	writeTestFile(t, file, old+strings.Repeat("x", agyRecordTailLimit)+"\n")
	f, info, _, err := openChatFile(file, env)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if tail := agyReadRecordTail(f, info); tail.kind != "" || tail.idle() || tail.model != "" || !tail.at.IsZero() {
		t.Fatalf("row outside last MiB leaked into tail: %+v", tail)
	}
	dir := t.TempDir()
	for i := range agyAgentDirectoryLimit + 27 {
		writeTestFile(t, path.Join(dir, fmt.Sprint(i)), "")
	}
	if entries := agyAgentDirectory(dir); len(entries) != 1000 {
		t.Fatalf("read %d entries, want 1000", len(entries))
	}
}

func TestAgyAgentsWorkflowResultRefAndErrorBound(t *testing.T) {
	const id = agyS38Workflow
	const errorPrefix = "Encountered error in step execution: workflow execution failed: "
	errorText := errorPrefix + strings.Repeat("é", 650) + "\nmore error detail"
	for _, tt := range []struct {
		text, status  string
		ref, workflow bool
	}{
		{"ordinary tool error", "ERROR", false, false},
		{errorText, "ERROR", true, true},
		{agyBackgroundTaskPrefix + id + "/task-4", "RUNNING", true, false},
		{agyBackgroundTaskPrefix + id + "/task-5", "RUNNING", true, true},
		{`Workflow "Review" completed.`, "DONE", true, true},
	} {
		wire, err := json.Marshal(map[string]any{"step_index": 5, "type": "GENERIC", "status": tt.status, "content": tt.text})
		if err != nil {
			t.Fatal(err)
		}
		rows, _, _ := (agyAgent{}).ChatRecord(wire)
		if len(rows) != 1 || (rows[0].Ref != "") != tt.ref || agyWorkflowResultRef(tt.text) != tt.ref {
			t.Fatalf("ref=%v workflow=%v rows=%+v", tt.ref, tt.workflow, rows)
		}
		got := agyIndexResult(id, 5, tt.status, "", tt.text)
		if (got != nil) != tt.workflow {
			t.Fatalf("ref=%v workflow=%v result=%+v", tt.ref, tt.workflow, got)
		}
		if got != nil && tt.status == "ERROR" && (len(got.errorText) > 1024 || strings.Contains(got.errorText, "\n") || !utf8.ValidString(got.errorText)) {
			t.Fatalf("workflow error failed to truncate, length=%d", len(got.errorText))
		}
	}
}

func TestAgyAgentsCancelledProcessScanKeepsPreviousHolder(t *testing.T) {
	env, root, _ := agyS38Fixture(t)
	const at = "2026-11-24T13:16:48Z"
	agyS38Process(t, env, root, agyS38Parent, at)
	var cache agyProcessCache
	if got := cache.refresh(t.Context(), env, root, agyS38Parent); got.Format(time.RFC3339) != at {
		t.Fatalf("initial holder starts at %v", got)
	}
	if err := os.Remove(path.Join(env.ProcRoot, "41/fd/7")); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if got := cache.refresh(ctx, env, root, agyS38Parent); got.Format(time.RFC3339) != at || cache.pending != nil {
		t.Fatalf("cancelled refresh replaced cached holder with %v", got)
	}
	if got := cache.refresh(t.Context(), env, root, agyS38Parent); !got.IsZero() {
		t.Fatalf("completed scan did not clear departed holder: %v", got)
	}
}
