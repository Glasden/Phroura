package helper

import (
	"bytes"
	"encoding/json"
	"os"
	"path"
	"reflect"
	"strings"
	"testing"
	"time"

	"phroura/internal/proto"
)

const agySpawnConversation = "c5750fad-be23-4bb7-96c1-f8318545071e"

func agySpawnFixture(t *testing.T, name string, count int) string {
	t.Helper()
	b, err := os.ReadFile(path.Join("testdata/agy/spawn", "transcript-"+name+".jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
	if count > 0 {
		lines = lines[:count]
	}
	return strings.Join(lines, "\n") + "\n"
}

// Start from a real payload, replacing only fields needed by a scenario. A nil
// value removes a field to exercise versions which do not supply it.
func agySpawnHook(t *testing.T, event string, fields map[string]any) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/agy/spawn/hooks.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range bytes.Split(b, []byte{'\n'}) {
		var e map[string]any
		if json.Unmarshal(line, &e) != nil || e["hookEventName"] != event {
			continue
		}
		for k, v := range fields {
			if v == nil {
				delete(e, k)
			} else {
				e[k] = v
			}
		}
		out, err := json.Marshal(e)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	t.Fatalf("no hook fixture for %s", event)
	return nil
}

func TestAgyParseTurn(t *testing.T) {
	a := agyAgent{}
	b, err := os.ReadFile("testdata/agy/spawn/hooks.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	for _, input := range bytes.Split(bytes.TrimSpace(b), []byte{'\n'}) {
		var e struct {
			Event, ID, Transcript string
			Invocation            int
			FullyIdle             bool
		}
		var native map[string]json.RawMessage
		if err := json.Unmarshal(input, &native); err != nil {
			t.Fatal(err)
		}
		json.Unmarshal(native["hookEventName"], &e.Event)
		json.Unmarshal(native["conversationId"], &e.ID)
		json.Unmarshal(native["transcriptPath"], &e.Transcript)
		json.Unmarshal(native["invocationNum"], &e.Invocation)
		json.Unmarshal(native["fullyIdle"], &e.FullyIdle)
		want := &turnReport{Event: e.Event, SessionID: e.ID, Transcript: e.Transcript}
		if e.Event == "PreInvocation" && e.Invocation == 0 {
			want.Phase = proto.SpawnPhaseStart
		}
		want.BgWork = e.Event == "Stop" && !e.FullyIdle
		got, err := a.ParseTurn(hookStdin, input)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: %+v, %v; want %+v", e.Event, got, err, want)
		}
	}
	for _, tc := range []struct {
		name   string
		fields map[string]any
		want   *turnReport
	}{
		{"missing idle", map[string]any{"fullyIdle": nil}, &turnReport{Event: "Stop", SessionID: agySpawnConversation, Transcript: agyTranscript("/home/u/.gemini", agySpawnConversation)}},
		{"invalid path", map[string]any{"transcriptPath": "/etc/passwd"}, &turnReport{Event: "Stop", SessionID: agySpawnConversation}},
		{"unknown event", map[string]any{"hookEventName": "PostInvocation"}, nil},
		{"ignored private fields", map[string]any{"transcriptPath": "", "lastUserInput": map[string]any{"private": true}, "error": []int{1}, "terminationReason": false}, &turnReport{Event: "Stop", SessionID: agySpawnConversation}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := a.ParseTurn(hookStdin, agySpawnHook(t, "Stop", tc.fields))
			if err != nil || !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("%+v, %v; want %+v", got, err, tc.want)
			}
		})
	}
	if got, err := a.ParseTurn(hookLastArg, []byte("{")); got != nil || err != nil {
		t.Fatal(got, err)
	}
	if _, err := a.ParseTurn(hookStdin, []byte("{")); err == nil {
		t.Fatal("accepted malformed payload")
	}
}

func TestAgyRefineTurnStart(t *testing.T) {
	for _, tc := range []struct {
		name, fixture  string
		count, initial int
		id             string
		continues      bool
	}{
		{"first prompt", "c5750fad", 1, 1, "u0", false},
		{"user turn", "e677975a", 7, 7, "u6", false},
		{"wake before system message", "e677975a", 12, 12, "", true},
		{"wake after system message", "e677975a", 13, 12, "", true},
		{"compact command", "5e87c0e5", 5, 5, "u4", false},
		{"wake after compact", "5e87c0e5", 6, 6, "", true},
		{"resumed first prompt", "c5750fad", 3, 3, "u2", false},
		{"missing index", "c5750fad", 1, 99, "", false},
		{"zero initial", "c5750fad", 1, 0, "", false},
		{"negative initial", "c5750fad", 1, -1, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &turnReport{Phase: proto.SpawnPhaseStart, Transcript: transcriptFile(t, agySpawnFixture(t, tc.fixture, tc.count))}
			(agyAgent{}).RefineTurn(agySpawnHook(t, "PreInvocation", map[string]any{"initialNumSteps": tc.initial}), r)
			if r.TurnID != tc.id || r.Continues != tc.continues {
				t.Fatalf("%+v; want id %q, continues %v", r, tc.id, tc.continues)
			}
		})
	}
	for _, tc := range []struct {
		name, text, input, id string
		continues             bool
	}{
		{"rewind user last", "{\"step_index\":4,\"type\":\"PLANNER_RESPONSE\"}\n{\"step_index\":4,\"type\":\"USER_INPUT\"}\n", `{"initialNumSteps":5}`, "u4", false},
		{"rewind planner last", "{\"step_index\":4,\"type\":\"USER_INPUT\"}\n{\"step_index\":4,\"type\":\"PLANNER_RESPONSE\"}\n", `{"initialNumSteps":5}`, "", true},
		{"missing initial", agySpawnFixture(t, "c5750fad", 1), `{}`, "", false},
		{"malformed initial", agySpawnFixture(t, "c5750fad", 1), `{`, "", false},
		{"missing step", `{"type":"USER_INPUT"}`, `{"initialNumSteps":1}`, "", false},
		{"broken line ignored", "{broken\n{\"step_index\":0,\"type\":\"USER_INPUT\"}\n", `{"initialNumSteps":1}`, "u0", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &turnReport{Phase: proto.SpawnPhaseStart, Transcript: transcriptFile(t, tc.text)}
			(agyAgent{}).RefineTurn([]byte(tc.input), r)
			if r.TurnID != tc.id || r.Continues != tc.continues {
				t.Fatal(r)
			}
		})
	}
	for _, name := range []string{"", path.Join(t.TempDir(), "missing")} {
		r := &turnReport{Phase: proto.SpawnPhaseStart, Transcript: name}
		before := *r
		(agyAgent{}).RefineTurn([]byte(`{"initialNumSteps":1}`), r)
		if *r != before {
			t.Fatal(r)
		}
	}
}

func TestAgyRefineTurnStop(t *testing.T) {
	for _, tc := range []struct {
		name, text, id, reply string
	}{
		{"final", agySpawnFixture(t, "444892c2", 0), "u6", "FD-DONE: the command finished."},
		{"background still running", agySpawnFixture(t, "444892c2", 10), "u6", "The command is running in the background and I will wait for it to finish."},
		{"only tools", agySpawnFixture(t, "444892c2", 8), "u6", ""},
		{"body on tool call", agySpawnFixture(t, "444892c2", 7) + "{\"step_index\":7,\"type\":\"PLANNER_RESPONSE\",\"content\":\"not a reply\",\"tool_calls\":[{}]}\n", "u6", ""},
		{"no user in window", `{"step_index":9,"type":"PLANNER_RESPONSE","content":"tail reply"}`, "", "tail reply"},
		{"no earlier turn reply", agySpawnFixture(t, "444892c2", 7), "u6", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &turnReport{Event: "Stop", Transcript: transcriptFile(t, tc.text)}
			(agyAgent{}).RefineTurn(nil, r)
			if r.TurnID != tc.id || r.Reply != tc.reply || r.HasReply != (tc.reply != "") {
				t.Fatal(r)
			}
		})
	}
}

func TestAgyTurnTranscript(t *testing.T) {
	full := agySpawnFixture(t, "444892c2", 0)
	user := "{\"step_index\":0,\"type\":\"USER_INPUT\"}\n"
	end := "{\"step_index\":1,\"type\":\"PLANNER_RESPONSE\",\"content\":\"answer\"}\n"
	for _, tc := range []struct {
		name, text, id, reply string
		ended                 bool
	}{
		{"earlier turn", full, "u0", "WAKE-RESULT-1234", true},
		{"later turn", full, "u6", "FD-DONE: the command finished.", true},
		{"last turn", full, "", "FD-DONE: the command finished.", true},
		{"unknown turn", full, "u99", "", false},
		{"invalid turn", full, "not-a-turn", "", false},
		{"negative turn", full, "u-1", "", false},
		{"system message last", agySpawnFixture(t, "444892c2", 11), "u6", "The command is running in the background and I will wait for it to finish.", false},
		{"tool call last", user + end + "{\"step_index\":2,\"type\":\"PLANNER_RESPONSE\",\"content\":\"calling\",\"tool_calls\":[{}]}\n", "u0", "answer", false},
		{"unknown type last", user + end + "{\"step_index\":2,\"type\":\"CHECKPOINT\"}\n", "u0", "answer", false},
		{"no user empty id", end, "", "answer", true},
		{"no user explicit id", end, "u0", "", false},
		{"new user no response", full + user, "", "", false},
		{"rewind same id", user + end + user + strings.Replace(end, "answer", "rewound", 1), "u0", "rewound", true},
		{"empty calls", user + strings.Replace(end, `"content":"answer"`, `"content":"answer","tool_calls":[]`, 1), "u0", "answer", true},
		{"null calls", user + strings.Replace(end, `"content":"answer"`, `"content":"answer","tool_calls":null`, 1), "u0", "answer", true},
		{"nonstring content", user + `{"type":"PLANNER_RESPONSE","content":["not text"]}`, "u0", "", false},
		{"empty content", user + strings.Replace(end, "answer", "", 1), "u0", "", false},
		{"bad calls shape", user + strings.Replace(end, `"content":"answer"`, `"content":"answer","tool_calls":{}`, 1), "u0", "", false},
		{"malformed lines skipped", "broken\n" + user + end + "{half", "u0", "answer", true},
		{"user fell out of window", user + strings.Repeat("x", maxSpawnTranscriptBytes+100) + "\n" + end, "u0", "", false},
		{"tail window", strings.Repeat("x", maxSpawnTranscriptBytes+100) + "\n" + user + end, "u0", "answer", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			name := transcriptFile(t, tc.text)
			written := time.Date(2026, 11, 17, 7, 0, 0, 0, time.UTC)
			if err := os.Chtimes(name, written, written); err != nil {
				t.Fatal(err)
			}
			reply, ok := (agyAgent{}).ReplyFromTranscript(name, tc.id)
			if reply != tc.reply || ok != (tc.reply != "") {
				t.Fatal(reply, ok)
			}
			out, known := (agyAgent{}).OutcomeFromTranscript(name, tc.id)
			want := turnOutcome{}
			if tc.ended {
				want = turnOutcome{Ended: true, Reply: tc.reply, MinQuiet: 30 * time.Second, Since: written}
			}
			if !out.Since.Equal(want.Since) {
				t.Fatalf("mtime = %v; want %v", out.Since, want.Since)
			}
			want.Since = out.Since
			if known != tc.ended || out != want {
				t.Fatalf("%+v, %v; want %+v", out, known, want)
			}
		})
	}
}

func TestAgyReadResult(t *testing.T) {
	for _, tc := range []struct {
		name, data string
		want       resultOutcome
	}{
		{"success", `{"conversation_id":"session-1","status":"SUCCESS","response":"OK\n","duration_seconds":1.2,"num_turns":1,"usage":{}}`, resultOutcome{SessionID: "session-1", Reply: "OK\n"}},
		{"error", `{"conversation_id":"","status":"ERROR","response":"hidden","error":"invalid model selection"}`, resultOutcome{Failed: true, Error: "invalid model selection"}},
		{"error keeps session", `{"conversation_id":"session-1","status":"ERROR","response":"hidden"}`, resultOutcome{SessionID: "session-1", Failed: true, Error: "ERROR"}},
		{"other status", `{"conversation_id":"session-1","status":"CANCELLED","response":"hidden"}`, resultOutcome{SessionID: "session-1", Failed: true, Error: "CANCELLED"}},
		{"incomplete", " \n{\"conversation_id\":\"session-1\",", resultOutcome{Failed: true, Error: "the result file is incomplete"}},
		{"other object", `{"answer":"custom"}`, resultOutcome{Reply: `{"answer":"custom"}`}},
		{"missing status", `{"conversation_id":"custom"}`, resultOutcome{Reply: `{"conversation_id":"custom"}`}},
		{"array", `[1,2]`, resultOutcome{Reply: `[1,2]`}},
		{"plain text", "custom reply\n", resultOutcome{Reply: "custom reply\n"}},
		{"empty", "", resultOutcome{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := (agyAgent{}).ReadResult([]byte(tc.data)); got != tc.want {
				t.Fatalf("%+v; want %+v", got, tc.want)
			}
		})
	}
}

func TestAgyDelegationCallerAndChatConversation(t *testing.T) {
	a := agyAgent{}
	for _, id := range []string{agySpawnConversation, "valid_1-A", "", "bad/id", "bad.id", strings.Repeat("a", 65)} {
		env := Env{Getenv: mapEnv(map[string]string{"ANTIGRAVITY_CONVERSATION_ID": id, "ANTIGRAVITY_TRAJECTORY_ID": "not-a-task"})}
		conversation, task := a.DelegationCaller(env)
		want := ""
		if proto.ValidChatAgentID(id) {
			want = id
		}
		if conversation != want || task != "" {
			t.Fatal(conversation, task)
		}
	}
	valid := agyTranscript("/tmp/config", agySpawnConversation)
	for _, tc := range []struct {
		record string
		ok     bool
	}{
		{valid, true},
		{strings.Replace(valid, agySpawnConversation, "not-a-uuid", 1), false},
		{strings.Replace(valid, agySpawnConversation, "../"+agySpawnConversation, 1), false},
		{strings.TrimPrefix(valid, "/"), false},
		{strings.Replace(valid, "transcript_full.jsonl", "transcript.jsonl", 1), false},
		{"", false},
	} {
		id, ok := a.ChatConversation(tc.record)
		if ok != tc.ok || ok && id != agySpawnConversation {
			t.Fatalf("%s: %q %v", tc.record, id, ok)
		}
	}
}
