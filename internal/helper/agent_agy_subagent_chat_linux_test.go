package helper

import (
	"path"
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
		{"path-aware rows", func(r chatReader) bool { _, ok := r.(chatRecordPathReader); return ok }, true},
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
			child, ready := a.ChatSubagentRecord(f)
			if ready != (tc.contents != "") {
				t.Fatal("unexpected transcript readiness")
			}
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

func TestAgyChatSubagentArtifacts(t *testing.T) {
	root := t.TempDir()
	record := agyTranscript(root, agyRevisionSender)
	brain := path.Join(root, "antigravity-cli", "brain")
	parentDoc := path.Join(brain, agyTestID, "parent.md")
	childDoc := path.Join(brain, agyRevisionSender, "child.md")
	first := agyRevisionLine("SYSTEM_MESSAGE", 0, "DONE", agyRevisionMessage(agyTestID, "Write child notes"))
	writeTestFile(t, record, first+agyArtifactCall(t, 1, "edit_file", map[string]any{"Path": childDoc}))

	p := newServePeer(t, testMethodEnv(t))
	p.hello(t)
	params := proto.ChatSubscribeParams{SubscriptionID: "cs_artifact", Agent: proto.AgentAgy, Path: record}
	if err := p.call(proto.MethodChatSubscribe, params, nil); err != nil {
		t.Fatal(err)
	}
	check := func(rows []proto.ChatRow, child, parent bool) {
		t.Helper()
		seenChild, seenParent := false, false
		for _, row := range rows {
			switch row.Summary {
			case childDoc:
				seenChild = row.AgentDir && row.Artifact != nil && row.Artifact.Path == childDoc && row.Artifact.Valid()
			case parentDoc:
				seenParent = row.AgentDir && row.Artifact == nil
			}
		}
		if seenChild != child || seenParent != parent {
			t.Fatalf("child artifact = %t, parent call = %t", seenChild, seenParent)
		}
	}
	initial := chatEvent(t, p)
	check(initial.Rows, true, false)
	chatAppend(t, record, agyArtifactCall(t, 3, "write_file", map[string]any{"Path": parentDoc})+
		agyArtifactCall(t, 5, "edit_file", map[string]any{"Path": childDoc}))
	latest := chatEvent(t, p)
	check(latest.Rows, true, true)
	for _, params := range []proto.ChatHistoryParams{
		{SubscriptionID: params.SubscriptionID, Before: latest.End},
		{SubscriptionID: params.SubscriptionID, After: &initial.End},
	} {
		var history proto.ChatHistoryResult
		if err := p.call(proto.MethodChatHistory, params, &history); err != nil {
			t.Fatal(err)
		}
		check(history.Rows, true, true)
	}
}

func TestAgyChatSubscribeLateSubagent(t *testing.T) {
	for _, initial := range []string{"", `{"step_index":0,"source":"SYSTEM","type":"SYS`} {
		name := "missing"
		if initial != "" {
			name = "partial head"
		}
		t.Run(name, func(t *testing.T) {
			env := testMethodEnv(t)
			record := agyTranscript(t.TempDir(), agyRevisionSender)
			if initial != "" {
				writeTestFile(t, record, initial)
			}
			// A main-record reader would publish this matching delegation.
			m := delegateCLIMeta(env, 1451, "task")
			chatDelegationWrite(t, env, m, delegation.Caller{Conversation: agyRevisionSender}, delegation.Caller{}, "STATUS: done\nSummary.")
			p := newServePeer(t, env)
			p.hello(t)
			params := proto.ChatSubscribeParams{SubscriptionID: "cs_late", Agent: proto.AgentAgy, Path: record}
			if err := p.call(proto.MethodChatSubscribe, params, nil); err != nil {
				t.Fatal(err)
			}
			if e := chatEvent(t, p); !e.Reset || e.File != "" || e.Agents != nil || e.Delegations != nil {
				t.Fatalf("unclassified record sent a snapshot: %+v", e)
			}
			const parent = "b44c518a-3477-4fea-a832-d0b5d1245e57"
			const instruction = "read the requested file"
			first := agyRevisionLine("SYSTEM_MESSAGE", 0, "DONE", agyRevisionMessage(parent, instruction))
			if initial == "" {
				writeTestFile(t, record, first)
			} else {
				if !strings.HasPrefix(first, initial) {
					t.Fatal("partial fixture is not a prefix")
				}
				chatAppend(t, record, strings.TrimPrefix(first, initial))
			}
			got := chatEvent(t, p)
			if !got.Reset || got.File == "" || got.Agents != nil || got.Delegations != nil ||
				len(got.Rows) != 1 || got.Rows[0].Kind != proto.ChatKindUser || got.Rows[0].Text != instruction {
				t.Fatalf("late child reset: %+v", got)
			}
			var history proto.ChatHistoryResult
			if err := p.call(proto.MethodChatHistory, proto.ChatHistoryParams{SubscriptionID: params.SubscriptionID, Before: got.End}, &history); err != nil {
				t.Fatal(err)
			}
			if len(history.Rows) != 1 || history.Rows[0].Kind != proto.ChatKindUser {
				t.Fatalf("late child history: %+v", history)
			}
		})
	}
}

func TestAgySubagentSnapshotsHideLateChild(t *testing.T) {
	env := testMethodEnv(t)
	record := agyTranscript(t.TempDir(), agyRevisionSender)
	m := delegateCLIMeta(env, 1451, "task")
	chatDelegationWrite(t, env, m, delegation.Caller{Conversation: agyRevisionSender}, delegation.Caller{}, "STATUS: done\nSummary.")
	p := newServePeer(t, env)
	p.hello(t)
	params := proto.SubagentsSubscribeParams{SubscriptionID: "sa_late", Agent: proto.AgentAgy, Path: record}
	if err := p.call(proto.MethodSubagentsSubscribe, params, nil); err != nil {
		t.Fatal(err)
	}
	if e := subagentsEvent(t, p); e.Agents != nil || e.Delegations == nil {
		t.Fatal("missing record did not publish matching delegations")
	}
	const parent = "b44c518a-3477-4fea-a832-d0b5d1245e57"
	writeTestFile(t, record, agyRevisionLine("SYSTEM_MESSAGE", 0, "DONE", agyRevisionMessage(parent, "instruction")))
	if e := subagentsEvent(t, p); e.Agents != nil || e.Delegations != nil {
		t.Fatal("a late child record did not clear the snapshots")
	}
}
