package helper

import (
	"encoding/json"
	"fmt"
	"os"
	"path"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"phroura/internal/proto"
)

func chatAgentsFixture(t *testing.T, scenario string, alive bool) (Env, string) {
	t.Helper()
	config := t.TempDir()
	if err := os.CopyFS(config, os.DirFS(path.Join("testdata/chat/claude-agents", scenario))); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(path.Join(config, "projects/-home-u-proj"))
	if err != nil {
		t.Fatal(err)
	}
	var record string
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".jsonl") {
			record = path.Join(config, "projects/-home-u-proj", e.Name())
			break
		}
	}
	if record == "" {
		t.Fatal("missing fixture transcript")
	}
	env := testMethodEnv(t)
	env.ProcRoot = "/proc"
	if alive {
		chatAgentsLive(t, env, config, strings.TrimSuffix(path.Base(record), ".jsonl"))
	}
	return env, record
}
func chatAgentsLive(t *testing.T, env Env, config, id string) {
	t.Helper()
	pid := os.Getpid()
	start := processStartTicks(env, path.Join(env.ProcRoot, strconv.Itoa(pid)), pid)
	if start == "" {
		t.Fatal("missing test process start")
	}
	data, _ := json.Marshal(map[string]any{"pid": pid, "procStart": start, "sessionId": id, "cwd": "/home/u/proj", "kind": "interactive", "status": "busy"})
	writeTestFile(t, path.Join(config, "sessions", strconv.Itoa(pid)+".json"), string(data))
}
func chatAgentsWant(t *testing.T, raw string) proto.ChatAgents {
	t.Helper()
	var out proto.ChatAgents
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// The legacy fixture tables cover content and state. Time sources are asserted
// separately with controlled clocks in TestChatAgentsTimes.
func chatAgentsWithoutTimes(a proto.ChatAgents) proto.ChatAgents {
	a.Subagents = slices.Clone(a.Subagents)
	a.Workflows = slices.Clone(a.Workflows)
	for i := range a.Subagents {
		a.Subagents[i].StartedAt, a.Subagents[i].EndedAt = "", ""
	}
	for i := range a.Workflows {
		a.Workflows[i].StartedAt, a.Workflows[i].EndedAt = "", ""
	}
	return a
}

// TestChatAgentsScriptToolID: a subagent Code Mode's code started names the code's
// call besides its own, which the record has only once it ends (ADR-0052).
func TestChatAgentsScriptToolID(t *testing.T) {
	env, record := chatAgentsFixture(t, "running", true)
	meta := path.Join(strings.TrimSuffix(record, ".jsonl"), "subagents/agent-a88e9e908d2e49469.meta.json")
	writeTestFile(t, meta, `{"agentType":"general-purpose","description":"probe sub","toolUseId":"repl_2368831d-28b7-41d3-b56a-4d507c0c87b0","enclosingToolUseId":"toolu_019eFEgdpoSw9vcUKkVmBDY6","spawnDepth":1,"requestShape":"background","model":"opus"}`)
	var cache chatAgentsCache
	got := (claudeAgent{}).ChatAgents(env, record, &cache).Normalized()
	if len(got.Subagents) != 1 || got.Subagents[0].ToolID != "repl_2368831d-28b7-41d3-b56a-4d507c0c87b0" || got.Subagents[0].ScriptToolID != "toolu_019eFEgdpoSw9vcUKkVmBDY6" || !got.Valid() {
		t.Fatalf("%+v", got)
	}
}

func TestChatAgentsFixtures(t *testing.T) {
	cases := map[string]string{
		"running":         `{"subagents":[{"id":"a88e9e908d2e49469","toolId":"toolu_mock_1_0","type":"general-purpose","label":"probe sub","state":"running"}]}`,
		"done":            `{"subagents":[{"id":"a88e9e908d2e49469","toolId":"toolu_mock_1_0","type":"general-purpose","label":"probe sub","state":"done"}]}`,
		"failed":          `{"subagents":[{"id":"a9c84de36c4d273df","toolId":"toolu_mock_1_0","type":"general-purpose","label":"probe sub","state":"failed"}]}`,
		"stopped":         `{"subagents":[{"id":"abd9c2838c8f3a7cc","toolId":"toolu_mock_1_0","type":"general-purpose","label":"probe sub","state":"stopped"}]}`,
		"permission":      `{"subagents":[{"id":"a91171296a6e2724e","toolId":"toolu_mock_1_0","type":"general-purpose","label":"probe sub","state":"done"}]}`,
		"nested":          `{"subagents":[{"id":"aa188137eebe6f5d8","toolId":"toolu_mock_1_0","type":"general-purpose","label":"probe sub","state":"done"},{"id":"a0d2e7c27f780bee3","toolId":"toolu_mock_2_0","parent":"aa188137eebe6f5d8","type":"general-purpose","label":"inner sub","state":"done"}]}`,
		"wf-running":      `{"workflows":[{"run":"wf_6f1cbf5f-b83","name":"s21-probe","state":"running","phases":["One"],"agents":[{"id":"a238c3e5e660b20d7","label":"one:a","phase":"One","model":"sonnet","state":"done"},{"id":"a872548fcc620c11f","label":"one:b","phase":"One","model":"sonnet","state":"running"}]}]}`,
		"wf-done":         `{"workflows":[{"run":"wf_6f1cbf5f-b83","name":"s21-probe","summary":"S21 probe workflow","state":"done","phases":["One","Two"],"agents":[{"id":"a238c3e5e660b20d7","label":"one:a","phase":"One","model":"sonnet","state":"done"},{"id":"a872548fcc620c11f","label":"one:b","phase":"One","model":"sonnet","state":"done"},{"id":"a9efc447be8bb85a8","label":"two:c","phase":"Two","model":"sonnet","state":"done"}],"tokens":303,"toolCalls":2,"durationMs":9250}]}`,
		"wf-agent-failed": `{"workflows":[{"run":"wf_c230e56e-db9","name":"s21-probe","summary":"S21 probe workflow","state":"done","phases":["One","Two"],"agents":[{"id":"a6fea686decfa4ef5","label":"one:a","phase":"One","model":"sonnet","state":"done"},{"id":"a60929e77ee687ca7","label":"one:b","phase":"One","model":"sonnet","state":"failed"},{"id":"ab2dcf52b3a54d7e3","label":"two:c","phase":"Two","model":"sonnet","state":"done"}],"tokens":202,"toolCalls":1,"durationMs":5315}]}`,
		"wf-failed":       `{"workflows":[{"run":"wf_0a2ab840-4a6","name":"s21-probe","summary":"S21 probe workflow","state":"failed","error":"Error: s21 script error","phases":["One","Two"],"agents":[{"id":"a096b592052c92a32","label":"one:a","phase":"One","model":"sonnet","state":"done"},{"id":"a4bc7ee7e52ae35e4","label":"one:b","phase":"One","model":"sonnet","state":"done"}],"tokens":202,"toolCalls":1,"durationMs":5214}]}`,
		"wf-stopped":      `{"workflows":[{"run":"wf_269095b3-4d6","name":"s21-probe","summary":"S21 probe workflow","state":"stopped","error":"Error: Workflow aborted","phases":["One","Two"],"agents":[{"id":"ad490e3e959342e1f","label":"one:a","phase":"One","model":"sonnet","state":"done"},{"id":"a851948d964534ee7","label":"one:b","phase":"One","model":"sonnet","state":"stopped"}],"tokens":202,"toolCalls":1,"durationMs":3107}]}`,
	}
	for name, raw := range cases {
		for _, alive := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s/alive=%t", name, alive), func(t *testing.T) {
				env, record := chatAgentsFixture(t, name, alive)
				want := chatAgentsWant(t, raw)
				// An ended workflow names the summary it was read from (ADR-0046).
				for i := range want.Workflows {
					if w := &want.Workflows[i]; w.State != "running" {
						w.File = path.Join(strings.TrimSuffix(record, ".jsonl"), "workflows", w.Run+".json")
					}
				}
				if !alive {
					for i := range want.Subagents {
						if want.Subagents[i].State == "running" {
							want.Subagents[i].State = "interrupted"
						}
					}
					for i := range want.Workflows {
						if want.Workflows[i].State == "running" {
							want.Workflows[i].State = "interrupted"
						}
						for j := range want.Workflows[i].Agents {
							if want.Workflows[i].Agents[j].State == "running" {
								want.Workflows[i].Agents[j].State = "interrupted"
							}
						}
					}
				}
				var cache chatAgentsCache
				for range 2 {
					got := (claudeAgent{}).ChatAgents(env, record, &cache)
					if !got.Valid() || !reflect.DeepEqual(chatAgentsWithoutTimes(got), want) {
						t.Fatalf("got %#v\nwant %#v", got, want)
					}
				}
			})
		}
	}
}

func TestChatAgentsRef(t *testing.T) {
	_, record := chatAgentsFixture(t, "wf-done", false)
	data, err := os.ReadFile(record)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, line := range strings.Split(string(data), "\n") {
		var header struct {
			ToolUseResult struct {
				TaskType string `json:"taskType"`
			} `json:"toolUseResult"`
		}
		_ = json.Unmarshal([]byte(line), &header)
		for _, row := range (claudeAgent{}).ChatRows([]byte(line)) {
			if row.Kind != proto.ChatKindToolResult {
				continue
			}
			if header.ToolUseResult.TaskType == "local_workflow" {
				count++
				if row.Ref != "wf_6f1cbf5f-b83" {
					t.Fatalf("ref=%q", row.Ref)
				}
			} else if row.Ref != "" {
				t.Fatalf("ordinary result ref=%q", row.Ref)
			}
		}
	}
	if count != 1 {
		t.Fatalf("workflow results=%d", count)
	}
	for _, result := range []string{`{"taskType":"local_agent","runId":"wf_test"}`, `{"taskType":"local_workflow","runId":"bad/ref"}`, `{"taskType":"local_workflow","runId":42}`} {
		line := `{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t","content":"ok"}]},"toolUseResult":` + result + `}`
		rows := (claudeAgent{}).ChatRows([]byte(line))
		if len(rows) != 1 || rows[0].Ref != "" {
			t.Fatal(rows)
		}
	}
}

func TestChatAgentsCapabilities(t *testing.T) {
	var kinds []string
	for _, a := range capable[chatAgentsReader]() {
		kinds = append(kinds, a.Kind())
	}
	// agy since ADR-0110.
	if !slices.Equal(kinds, []string{proto.AgentClaude, proto.AgentAgy}) {
		t.Fatal(kinds)
	}
}

func TestChatAgentsBadMeta(t *testing.T) {
	for _, kind := range []string{"bad JSON", "oversize", "symlink", "FIFO", "bad filename", "temporary filename", "foreign owner"} {
		t.Run(kind, func(t *testing.T) {
			env, record := chatAgentsFixture(t, "done", false)
			dir := path.Join(strings.TrimSuffix(record, ".jsonl"), "subagents")
			meta := path.Join(dir, "agent-a88e9e908d2e49469.meta.json")
			switch kind {
			case "bad JSON":
				writeTestFile(t, meta, "{")
			case "oversize":
				writeTestFile(t, meta, `{"finished":true,"padding":"`+strings.Repeat("x", maxClaudeAgentMeta)+`"}`)
			case "symlink":
				if err := os.Rename(meta, meta+".target"); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(meta+".target", meta); err != nil {
					t.Fatal(err)
				}
			case "FIFO":
				if err := os.Remove(meta); err != nil {
					t.Fatal(err)
				}
				if err := syscall.Mkfifo(meta, 0600); err != nil {
					t.Fatal(err)
				}
			case "bad filename", "temporary filename":
				newname := "agent-A.meta.json"
				if kind == "temporary filename" {
					newname = "agent-x.meta.json.tmp.1234abcd"
				}
				if err := os.Rename(meta, path.Join(dir, newname)); err != nil {
					t.Fatal(err)
				}
			case "foreign owner":
				env.Getuid = func() int { return os.Getuid() + 1 }
			}
			got := (claudeAgent{}).ChatAgents(env, record, &chatAgentsCache{})
			if !got.Empty() || !got.Valid() {
				t.Fatal(got)
			}
		})
	}
}

func TestChatAgentsFinishedReappearsAndCache(t *testing.T) {
	env, record := chatAgentsFixture(t, "done", true)
	meta := path.Join(strings.TrimSuffix(record, ".jsonl"), "subagents/agent-a88e9e908d2e49469.meta.json")
	var cache chatAgentsCache
	read := func(state string) {
		t.Helper()
		got := (claudeAgent{}).ChatAgents(env, record, &cache)
		if len(got.Subagents) != 1 || got.Subagents[0].State != state || !got.Valid() {
			t.Fatal(got)
		}
	}
	read("done")
	old := cache.files[meta]
	data, err := os.ReadFile(meta)
	if err != nil {
		t.Fatal(err)
	}
	// Same mtime and size means no re-open or re-parse, even if bytes change.
	writeTestFile(t, meta, strings.Repeat("!", len(data)))
	if err := os.Chtimes(meta, old.info.ModTime(), old.info.ModTime()); err != nil {
		t.Fatal(err)
	}
	read("done")
	writeTestFile(t, meta, strings.Replace(string(data), `,"finished":true`, "", 1))
	read("running")
	writeTestFile(t, meta, string(data))
	read("done")
	if err := os.Remove(meta); err != nil {
		t.Fatal(err)
	}
	if got := (claudeAgent{}).ChatAgents(env, record, &cache); !got.Empty() {
		t.Fatal(got)
	}
	if _, ok := cache.files[meta]; ok {
		t.Fatal("removed file retained in cache")
	}
}

func TestChatAgentsWorkflowInputs(t *testing.T) {
	for _, kind := range []string{"bad lines", "unknown status", "large summary", "bad summary", "symlink summary", "symlink journal", "large journal", "bad model", "no directory"} {
		t.Run(kind, func(t *testing.T) {
			env, record := chatAgentsFixture(t, "wf-done", true)
			base := strings.TrimSuffix(record, ".jsonl")
			journal := path.Join(base, "subagents/workflows/wf_6f1cbf5f-b83/journal.jsonl")
			summary := path.Join(base, "workflows/wf_6f1cbf5f-b83.json")
			baseline := (claudeAgent{}).ChatAgents(env, record, &chatAgentsCache{})
			want := baseline
			switch kind {
			case "bad lines":
				data, err := os.ReadFile(journal)
				if err != nil {
					t.Fatal(err)
				}
				writeTestFile(t, journal, "broken\n"+strings.ReplaceAll(string(data), "\n", "\n{broken}\n")+`{"type":"started","agentId":"bad/id"}`+"\n")
			case "unknown status", "large summary", "bad summary":
				var content string
				switch kind {
				case "unknown status":
					content = `{"status":"future"}`
				case "bad summary":
					content = "{"
				case "large summary":
					content = `{"status":"completed","padding":"` + strings.Repeat("x", maxClaudeWorkflow) + `"}`
				}
				writeTestFile(t, summary, content)
				w := &want.Workflows[0]
				w.State = "running"
				w.Summary = ""
				w.Tokens = 0
				w.ToolCalls = 0
				w.DurationMs = 0
				w.File = ""
				w.EndedAt = ""
			case "symlink summary":
				if err := os.Rename(summary, summary+".target"); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(summary+".target", summary); err != nil {
					t.Fatal(err)
				}
				w := &want.Workflows[0]
				w.State = "running"
				w.Summary = ""
				w.Tokens = 0
				w.ToolCalls = 0
				w.DurationMs = 0
				w.File = ""
				w.EndedAt = ""
			case "symlink journal":
				if err := os.Rename(journal, journal+".target"); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(journal+".target", journal); err != nil {
					t.Fatal(err)
				}
				want = proto.ChatAgents{}
			case "large journal":
				// A line too long to hold is passed over, and what follows it still
				// counts: a real journal runs to megabytes, its results in its lines.
				data, err := os.ReadFile(journal)
				if err != nil {
					t.Fatal(err)
				}
				writeTestFile(t, journal, string(data)+`{"type":"started","agentId":"along","label":"`+strings.Repeat("x", maxClaudeJournalLine)+`"}`+"\n"+
					`{"type":"started","agentId":"a123","label":"after"}`+"\n")
				w := &want.Workflows[0]
				w.Agents = append(w.Agents[:len(w.Agents):len(w.Agents)], proto.ChatWorkflowAgent{ID: "a123", Label: "after", State: proto.ChatAgentStopped})
			case "bad model":
				writeTestFile(t, path.Join(path.Dir(journal), "agent-a238c3e5e660b20d7.meta.json"), `{"model":123}`)
				want.Workflows[0].Agents[0].Model = ""
			case "no directory":
				if err := os.RemoveAll(base); err != nil {
					t.Fatal(err)
				}
				want = proto.ChatAgents{}
			}
			got := (claudeAgent{}).ChatAgents(env, record, &chatAgentsCache{})
			if !got.Valid() || !reflect.DeepEqual(got, want) {
				t.Fatalf("got %#v\nwant %#v", got, want)
			}
		})
	}
}

func TestChatAgentsLiveStateValidation(t *testing.T) {
	for _, kind := range []string{"pid", "procStart", "sessionId", "kind", "status", "cwd", "missing process"} {
		t.Run(kind, func(t *testing.T) {
			env, record := chatAgentsFixture(t, "running", true)
			config := path.Dir(path.Dir(path.Dir(record)))
			stateFile := path.Join(config, "sessions", strconv.Itoa(os.Getpid())+".json")
			data, err := os.ReadFile(stateFile)
			if err != nil {
				t.Fatal(err)
			}
			var fields map[string]any
			if err := json.Unmarshal(data, &fields); err != nil {
				t.Fatal(err)
			}
			switch kind {
			case "pid":
				fields[kind] = os.Getpid() + 1
			case "cwd":
				delete(fields, kind)
			case "missing process":
				env.ProcRoot = t.TempDir()
			default:
				fields[kind] = "bad"
			}
			data, err = json.Marshal(fields)
			if err != nil {
				t.Fatal(err)
			}
			writeTestFile(t, stateFile, string(data))
			got := (claudeAgent{}).ChatAgents(env, record, &chatAgentsCache{})
			if len(got.Subagents) != 1 || got.Subagents[0].State != "interrupted" {
				t.Fatal(got)
			}
		})
	}
}

func chatAgentsNoEvent(t *testing.T, p *servePeer, duration time.Duration) {
	t.Helper()
	deadline := time.NewTimer(duration)
	defer deadline.Stop()
	for {
		select {
		case e := <-p.notifications:
			if e.method == proto.NotifyChatRows {
				t.Fatalf("unexpected chat event: %s", e.raw)
			}
		case <-deadline.C:
			return
		}
	}
}

func TestChatAgentsSubscription(t *testing.T) {
	env, record := chatAgentsFixture(t, "done", false)
	p := newServePeer(t, env)
	p.hello(t)
	first := chatSubscribeTest(t, p, record, 100)
	want := (claudeAgent{}).ChatAgents(env, record, &chatAgentsCache{})
	if !first.Reset || first.File == "" || first.Agents == nil || !reflect.DeepEqual(*first.Agents, want) {
		t.Fatalf("reset=%+v", first)
	}
	if first.Agents.Subagents[0].StartedAt == "" || first.Agents.Subagents[0].EndedAt == "" {
		t.Fatal("chat.rows omitted agent times")
	}
	var history map[string]json.RawMessage
	if err := p.call(proto.MethodChatHistory, proto.ChatHistoryParams{SubscriptionID: "cs_test", Before: first.End}, &history); err != nil {
		t.Fatal(err)
	}
	if _, exists := history["agents"]; exists {
		t.Fatal("history carried agents")
	}
	chatAgentsNoEvent(t, p, 1300*time.Millisecond)
	meta := path.Join(strings.TrimSuffix(record, ".jsonl"), "subagents/agent-a88e9e908d2e49469.meta.json")
	writeTestFile(t, meta, `{"agentType":"general-purpose","description":"new label","toolUseId":"toolu_mock_1_0","stoppedByUser":true}`)
	next := chatEvent(t, p)
	if next.Reset || next.Start != first.End || next.End != first.End || next.Rows == nil || len(next.Rows) != 0 || next.Agents == nil || next.Agents.Subagents[0].State != "stopped" || next.Agents.Subagents[0].Label != "new label" {
		t.Fatalf("changed=%+v", next)
	}
	// A second change waits for the next agents poll, despite 250 ms row ticks.
	writeTestFile(t, meta, `{"finished":true,"description":"again"}`)
	chatAgentsNoEvent(t, p, 650*time.Millisecond)
	again := chatEvent(t, p)
	if again.Agents == nil || again.Agents.Subagents[0].Label != "again" {
		t.Fatal(again)
	}
	if err := p.call(proto.MethodChatUnsubscribe, proto.ChatUnsubscribeParams{SubscriptionID: "cs_test"}, nil); err != nil {
		t.Fatal(err)
	}
	after := first.End
	if err := p.call(proto.MethodChatSubscribe, proto.ChatSubscribeParams{SubscriptionID: "cs_test", Agent: "claude", Path: record, After: &after, File: first.File}, nil); err != nil {
		t.Fatal(err)
	}
	resumed := chatEvent(t, p)
	if resumed.Reset || resumed.Agents == nil || resumed.Start != after || resumed.End != after || len(resumed.Rows) != 0 {
		t.Fatalf("resumed=%+v", resumed)
	}
	chatAgentsNoEvent(t, p, 1300*time.Millisecond)
	if err := os.Remove(meta); err != nil {
		t.Fatal(err)
	}
	empty := chatEvent(t, p)
	if empty.Agents == nil || !empty.Agents.Empty() || empty.Start != after || empty.End != after {
		t.Fatal(empty)
	}
	if err := os.Remove(record); err != nil {
		t.Fatal(err)
	}
	ended := chatEvent(t, p)
	if !ended.Ended || ended.Agents != nil {
		t.Fatalf("ended=%+v", ended)
	}
}

func TestChatAgentsMissingRecordReset(t *testing.T) {
	env, record := chatAgentsFixture(t, "done", false)
	if err := os.Remove(record); err != nil {
		t.Fatal(err)
	}
	p := newServePeer(t, env)
	p.hello(t)
	empty := chatSubscribeTest(t, p, record, 100)
	if !empty.Reset || empty.File != "" || empty.Agents != nil {
		t.Fatal(empty)
	}
	writeTestFile(t, record, chatUserLine("created"))
	reset := chatEvent(t, p)
	if !reset.Reset || reset.File == "" || reset.Agents == nil {
		t.Fatal(reset)
	}
}

func TestChatAgentsNormalizationAndOrder(t *testing.T) {
	env := testMethodEnv(t)
	record := chatTestFile(t, chatUserLine("main"))
	dir := path.Join(strings.TrimSuffix(record, ".jsonl"), "subagents")
	var want proto.ChatAgents
	for i := range proto.MaxChatSubagents + 2 {
		id := fmt.Sprintf("a%03d", i)
		label := strings.Repeat("界", 100)
		model := "sonnet"
		if i%2 == 0 {
			model = "bad\nmodel"
		}
		data, _ := json.Marshal(map[string]any{"description": label, "toolUseId": "t", "agentType": "Explore", "model": model, "parentAgentId": "bad/id", "finished": true})
		name := path.Join(dir, "agent-"+id+".meta.json")
		writeTestFile(t, name, string(data))
		at := time.Unix(1000+int64(i), 0)
		if err := os.Chtimes(name, at, at); err != nil {
			t.Fatal(err)
		}
		want.Subagents = append(want.Subagents, proto.ChatSubagent{ID: id, ToolID: "t", Type: "Explore", Label: label, Parent: "bad/id", Model: model, State: "done", StartedAt: proto.ChatAgentTime(at), EndedAt: proto.ChatAgentTime(at)})
	}
	// The first record's timestamp, not a later meta write, determines ordering.
	firstMeta := path.Join(dir, "agent-a201.meta.json")
	writeTestFile(t, path.Join(dir, "agent-a201.jsonl"), `{"timestamp":"1970-01-01T00:00:01Z"}`+"\n")
	if err := os.Chtimes(firstMeta, time.Now(), time.Now()); err != nil {
		t.Fatal(err)
	}
	last := want.Subagents[len(want.Subagents)-1]
	last.StartedAt, last.EndedAt = "1970-01-01T00:00:01Z", "1970-01-01T00:00:01Z"
	want.Subagents = append([]proto.ChatSubagent{last}, want.Subagents[:len(want.Subagents)-1]...)
	got := (claudeAgent{}).ChatAgents(env, record, &chatAgentsCache{})
	want = want.Normalized()
	if !got.Valid() || !reflect.DeepEqual(got, want) {
		t.Fatalf("normalization/order differs; got %d items", len(got.Subagents))
	}
}

func TestChatAgentsSessionDisappearsAndReturns(t *testing.T) {
	env, record := chatAgentsFixture(t, "running", true)
	config := path.Dir(path.Dir(path.Dir(record)))
	sessionFile := path.Join(config, "sessions", strconv.Itoa(os.Getpid())+".json")
	var cache chatAgentsCache
	read := func(state string) {
		t.Helper()
		got := (claudeAgent{}).ChatAgents(env, record, &cache)
		if len(got.Subagents) != 1 || got.Subagents[0].State != state {
			t.Fatal(got)
		}
	}
	read("running")
	if err := os.Remove(sessionFile); err != nil {
		t.Fatal(err)
	}
	read("interrupted")
	chatAgentsLive(t, env, config, strings.TrimSuffix(path.Base(record), ".jsonl"))
	read("running")
}

func TestChatAgentsWorkflowNormalization(t *testing.T) {
	env, record := chatAgentsFixture(t, "wf-running", true)
	base := strings.TrimSuffix(record, ".jsonl")
	journal := path.Join(base, "subagents/workflows/wf_6f1cbf5f-b83/journal.jsonl")
	// Field IDs follow the protocol; a different file-name format is ignored for
	// model metadata. Malformed optional fields do not discard the started agent.
	chatAppend(t, journal, `{"type":"started","agentId":"Agent_A","label":12,"phase":"Extra"}`+"\n")
	summary := path.Join(base, "workflows/wf_6f1cbf5f-b83.json")
	writeTestFile(t, summary, `{"status":"failed","workflowName":"probe","summary":"bad\nsummary","totalTokens":999999999999999999999999,"totalToolCalls":-1,"durationMs":1.5,"error":"first line\r\nsecond line","phases":[{"title":"One"},2,{"title":"Extra"}]}`)
	got := (claudeAgent{}).ChatAgents(env, record, &chatAgentsCache{})
	want := chatAgentsWant(t, `{"workflows":[{"run":"wf_6f1cbf5f-b83","name":"probe","state":"failed","error":"first line","phases":["One","Extra"],"agents":[{"id":"a238c3e5e660b20d7","label":"one:a","phase":"One","model":"sonnet","state":"done"},{"id":"a872548fcc620c11f","label":"one:b","phase":"One","model":"sonnet","state":"stopped"},{"id":"Agent_A","phase":"Extra","state":"stopped"}]}]}`)
	want.Workflows[0].File = summary
	if !got.Valid() || !reflect.DeepEqual(chatAgentsWithoutTimes(got), want) {
		t.Fatalf("got %#v; want %#v", got, want)
	}
}

func TestChatAgentsLastAssistantWindow(t *testing.T) {
	errorLine := `{"type":"assistant","isApiErrorMessage":true}` + "\n"
	for _, tc := range []struct{ name, content, state string }{
		{"error followed by user", errorLine + `{"type":"user"}` + "\n", "failed"},
		{"normal assistant after error", errorLine + `{"type":"assistant"}` + "\n", "done"},
		{"malformed optional flag", errorLine + `{"type":"assistant","isApiErrorMessage":"true"}` + "\n", "done"},
		{"incomplete assistant", errorLine + `{"type":"assistant"}`, "failed"},
		{"error outside window", errorLine + `{"type":"user","text":"` + strings.Repeat("x", 70<<10) + `"}` + "\n", "done"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env, record := chatAgentsFixture(t, "done", false)
			agentRecord := path.Join(strings.TrimSuffix(record, ".jsonl"), "subagents/agent-a88e9e908d2e49469.jsonl")
			writeTestFile(t, agentRecord, tc.content)
			got := (claudeAgent{}).ChatAgents(env, record, &chatAgentsCache{})
			if len(got.Subagents) != 1 || got.Subagents[0].State != tc.state {
				t.Fatal(got)
			}
		})
	}
}

func chatAgentsSetTime(t *testing.T, name, value string) {
	t.Helper()
	at, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(name, at, at); err != nil {
		t.Fatal(err)
	}
}

func TestChatAgentsTimes(t *testing.T) {
	const start = "2026-11-17T06:00:00Z"
	const end = "2026-11-17T06:00:20Z"
	const fallback = "2026-11-17T06:00:30Z"
	for _, tc := range []struct {
		name, meta, content, state, started, ended string
		alive                                      bool
	}{
		{"running", `{}`, "timed", "running", start, "", true},
		{"interrupted", `{}`, "timed", "interrupted", start, "", false},
		{"done", `{"finished":true}`, "timed", "done", start, end, false},
		{"failed", `{"finished":true}`, "failed", "failed", start, end, false},
		{"stopped", `{"stoppedByUser":true}`, "timed", "stopped", start, end, false},
		{"missing timestamps", `{"finished":true}`, "untimed", "done", fallback, fallback, false},
		{"missing record", `{"finished":true}`, "missing", "done", fallback, fallback, false},
		{"timestamp outside tail", `{"finished":true}`, "long", "done", start, fallback, false},
		{"invalid first timestamp", `{"finished":true}`, "invalid", "done", fallback, fallback, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := testMethodEnv(t)
			env.ProcRoot = "/proc"
			record := chatTestFile(t, chatUserLine("main"))
			if tc.alive {
				chatAgentsLive(t, env, path.Dir(path.Dir(path.Dir(record))), "chat")
			}
			dir := path.Join(strings.TrimSuffix(record, ".jsonl"), "subagents")
			meta, agentRecord := path.Join(dir, "agent-a1.meta.json"), path.Join(dir, "agent-a1.jsonl")
			writeTestFile(t, meta, tc.meta)
			chatAgentsSetTime(t, meta, fallback)
			content := `{"type":"user","timestamp":"2026-11-17T08:00:00.123+02:00"}` + "\n" +
				`{"type":"assistant","timestamp":"2026-11-17T08:00:10.456+02:00"}` + "\n" +
				`{"type":"user","timestamp":"2026-11-17T08:00:20.987+02:00"}` + "\n" +
				`{"timestamp":"bad"}` + "\n" + "{broken}\n" +
				`{"timestamp":"2026-11-17T06:00:29Z"}` // no newline: not a record
			switch tc.content {
			case "failed":
				content = strings.Replace(content, `"type":"assistant"`, `"type":"assistant","isApiErrorMessage":true`, 1)
			case "untimed":
				content = "{\"type\":\"user\"}\n{\"type\":\"assistant\"}\n"
			case "invalid":
				content = "{\"timestamp\":\"bad\"}\n{\"timestamp\":123}\n"
			case "long":
				content = `{"timestamp":"2026-11-17T06:00:00Z"}` + "\n" + `{"type":"user","text":"` + strings.Repeat("x", 70<<10) + `"}` + "\n"
			}
			if tc.content != "missing" {
				writeTestFile(t, agentRecord, content)
			}
			var cache chatAgentsCache
			for range 2 {
				got := (claudeAgent{}).ChatAgents(env, record, &cache)
				if !got.Valid() || len(got.Subagents) != 1 {
					t.Fatal(got)
				}
				a := got.Subagents[0]
				if a.State != tc.state || a.StartedAt != tc.started || a.EndedAt != tc.ended {
					t.Fatalf("got %+v; want state=%s start=%s end=%s", a, tc.state, tc.started, tc.ended)
				}
			}
		})
	}
}

func TestChatAgentsStoppedTimesAfterRunning(t *testing.T) {
	env, record := chatAgentsFixture(t, "running", true)
	dir := path.Join(strings.TrimSuffix(record, ".jsonl"), "subagents")
	meta := path.Join(dir, "agent-a88e9e908d2e49469.meta.json")
	agentRecord := path.Join(dir, "agent-a88e9e908d2e49469.jsonl")
	writeTestFile(t, agentRecord, `{"timestamp":"2026-11-17T06:00:00Z"}`+"\n")
	var cache chatAgentsCache
	first := (claudeAgent{}).ChatAgents(env, record, &cache)
	if first.Subagents[0].StartedAt != "2026-11-17T06:00:00Z" || first.Subagents[0].EndedAt != "" {
		t.Fatal(first)
	}
	chatAppend(t, agentRecord, `{"timestamp":"2026-11-17T06:01:00Z"}`+"\n")
	writeTestFile(t, meta, `{"stoppedByUser":true}`)
	next := (claudeAgent{}).ChatAgents(env, record, &cache)
	if next.Subagents[0].State != "stopped" || next.Subagents[0].StartedAt != "2026-11-17T06:00:00Z" || next.Subagents[0].EndedAt != "2026-11-17T06:01:00Z" {
		t.Fatal(next)
	}
}

func TestChatAgentsWorkflowTimes(t *testing.T) {
	for _, tc := range []struct{ status, state, source string }{
		{"completed", "done", "journal"}, {"failed", "failed", "journal"}, {"killed", "stopped", "journal"}, {"future", "running", "journal"},
		{"completed", "done", "record"},
	} {
		t.Run(tc.state+"/"+tc.source, func(t *testing.T) {
			env := testMethodEnv(t)
			env.ProcRoot = "/proc"
			record := chatTestFile(t, "")
			chatAgentsLive(t, env, path.Dir(path.Dir(path.Dir(record))), "chat")
			base := strings.TrimSuffix(record, ".jsonl")
			journal := path.Join(base, "subagents/workflows/wf_test/journal.jsonl")
			writeTestFile(t, journal, "{\"type\":\"launched\"}\n")
			chatAgentsSetTime(t, journal, "2026-11-17T06:00:00.123Z")
			started := "2026-11-17T06:00:00Z"
			if tc.source == "record" {
				chatAppend(t, journal, `{"type":"started","agentId":"a1"}`+"\n")
				writeTestFile(t, path.Join(path.Dir(journal), "agent-a1.jsonl"), `{"timestamp":"2026-11-17T05:59:00.123Z"}`+"\n")
				started = "2026-11-17T05:59:00Z"
			}
			summary := path.Join(base, "workflows/wf_test.json")
			writeTestFile(t, summary, fmt.Sprintf(`{"status":%q}`, tc.status))
			chatAgentsSetTime(t, summary, "2026-11-17T06:01:00.987Z")
			var cache chatAgentsCache
			read := func(state, end string) {
				t.Helper()
				got := (claudeAgent{}).ChatAgents(env, record, &cache)
				if !got.Valid() || len(got.Workflows) != 1 {
					t.Fatal(got)
				}
				w := got.Workflows[0]
				if w.State != state || w.StartedAt != started || w.EndedAt != end {
					t.Fatalf("unexpected workflow times: %+v", w)
				}
			}
			end := "2026-11-17T06:01:00Z"
			if tc.state == "running" {
				end = ""
			}
			read(tc.state, end)
			read(tc.state, end)
			if err := os.RemoveAll(path.Join(path.Dir(path.Dir(path.Dir(record))), "sessions")); err != nil {
				t.Fatal(err)
			}
			if tc.state == "running" {
				read("interrupted", "")
			} else {
				read(tc.state, end)
			}
		})
	}
}
