package helper

import (
	"strings"
	"testing"

	"phroura/internal/delegation"
	"phroura/internal/proto"
)

func TestAgySubagentChatReaderCapabilities(t *testing.T) {
	var reader chatReader = agySubagentChat{}
	for _, check := range []struct {
		name string
		has  func(chatReader) bool
		want bool
	}{
		{"timestamp", func(r chatReader) bool { _, ok := r.(chatRecordTimer); return ok }, true},
		{"step", func(r chatReader) bool { _, ok := r.(chatStepReader); return ok }, true},
		{"context", func(r chatReader) bool { _, ok := r.(chatContextReader); return ok }, true},
		{"metadata", func(r chatReader) bool { _, ok := r.(chatServeMetaReader); return ok }, true},
		{"turn file", func(r chatReader) bool { _, ok := r.(chatTurnNeighborReader); return ok }, true},
		{"images", func(r chatReader) bool { _, ok := r.(chatImageReader); return ok }, true},
		{"tool file images", func(r chatReader) bool { _, ok := r.(chatToolFileImageReader); return ok }, true},
		{"agents", func(r chatReader) bool { _, ok := r.(chatAgentsReader); return ok }, false},
		{"conversation", func(r chatReader) bool { _, ok := r.(chatConversationReader); return ok }, false},
		{"Claude subagent layout", func(r chatReader) bool { _, ok := r.(chatSubagentReader); return ok }, false},
	} {
		if check.has(reader) != check.want {
			t.Errorf("%s capability: want %v", check.name, check.want)
		}
	}
	if _, ok := any(agyAgent{}).(chatSubagentReader); ok {
		t.Fatal("agy main reader advertises the Claude subagent layout")
	}
}

func TestAgySubagentChatFirstRecord(t *testing.T) {
	env := testMethodEnv(t)
	a := agyAgent{}
	const swarm = "[swarm] new board message #1"
	first := agyRevisionLine("SYSTEM_MESSAGE", 0, "DONE", agyRevisionMessage("system", swarm))
	prompt := agyRevisionLine("USER_INPUT", 0, "DONE", "<USER_REQUEST>prompt</USER_REQUEST>")
	for _, tc := range []struct {
		name, contents string
		child          bool
	}{
		{"swarm first", first, true},
		{"workflow first", prompt + first, false},
		{"malformed first", "invalid JSON\n" + first, false},
		// The head decides, as the session list does (§6.7).
		{"incomplete first", strings.TrimSuffix(first, "\n"), true},
		{"empty file", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			record := agyTranscript(t.TempDir(), agyRevisionSender)
			writeTestFile(t, record, tc.contents)
			f, _, _, err := openChatFile(record, env)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			child := a.ChatSubagentRecord(f)
			if (child != nil) != tc.child {
				t.Fatal("unexpected transcript classification")
			}
			if child != nil {
				rows, _, _ := child.ChatRecord([]byte(first))
				if len(rows) != 1 || rows[0].Kind != proto.ChatKindNotice || rows[0].Notice != proto.ChatNoticeWake || rows[0].Text != swarm {
					t.Fatal("unexpected swarm member wake")
				}
			}
		})
	}
}

func TestAgyChatSubscribeSubagent(t *testing.T) {
	env := testMethodEnv(t)
	record := agyTranscript(t.TempDir(), agyRevisionSender)
	const parent = "b44c518a-3477-4fea-a832-d0b5d1245e57"
	// The first and later assignments in S38 child-add-reader-rewoken.
	const assignment = "Read src/add.py in the workspace (/home/u/proj/src/add.py) and report the exact function signature defined in it."
	const followup = "Please also read src/sub.py (/home/u/proj/src/sub.py) and report the exact function signature defined in it."
	first := agyRevisionLine("SYSTEM_MESSAGE", 0, "DONE", agyRevisionMessage(parent, assignment))
	writeTestFile(t, record, first+`{"type":"PLANNER_RESPONSE","step_index":1,"input_tokens":20,"content":"old reply"}`+"\n")
	m := delegateCLIMeta(env, 1451, "task")
	chatDelegationWrite(t, env, m, delegation.Caller{Conversation: agyRevisionSender}, delegation.Caller{}, "STATUS: done\nSummary.")

	p := newServePeer(t, env)
	p.hello(t)
	params := proto.ChatSubscribeParams{SubscriptionID: "cs_child", Agent: proto.AgentAgy, Path: record}
	if err := p.call(proto.MethodChatSubscribe, params, nil); err != nil {
		t.Fatal(err)
	}
	event := chatEvent(t, p)
	if !event.Reset || event.Agents != nil || event.Delegations != nil || event.Context == nil || event.Context.Used != 20 ||
		len(event.Rows) != 3 || event.Rows[0].Kind != proto.ChatKindUser || event.Rows[0].Text != assignment ||
		event.Rows[0].At != "2026-11-24T12:56:13Z" {
		t.Fatal("unexpected initial child transcript")
	}

	chatAppend(t, record, agyRevisionLine("SYSTEM_MESSAGE", 2, "DONE", agyRevisionMessage(parent, followup)))
	event = chatEvent(t, p)
	if event.Reset || len(event.Rows) != 1 || event.Rows[0].Kind != proto.ChatKindUser || event.Rows[0].Text != followup {
		t.Fatal("unexpected follow-up in child transcript")
	}
	chatAppend(t, record, agyRevisionLine("USER_INPUT", 1, "DONE", "<USER_REQUEST>revised instruction</USER_REQUEST>"))
	event = chatEvent(t, p)
	if !event.Reset || len(event.Rows) != 2 || event.Rows[1].Text != "revised instruction" {
		t.Fatal("child rewind did not reset to the effective rows")
	}
	var history proto.ChatHistoryResult
	if err := p.call(proto.MethodChatHistory, proto.ChatHistoryParams{SubscriptionID: params.SubscriptionID, Before: event.End}, &history); err != nil {
		t.Fatal(err)
	}
	if len(history.Rows) != 2 || history.Rows[0].Kind != proto.ChatKindUser || history.Rows[0].Text != assignment ||
		history.Rows[1].Text != "revised instruction" {
		t.Fatal("unexpected effective child history")
	}
}
