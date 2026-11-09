package helper

import (
	"bytes"
	"path"
	"reflect"
	"testing"

	"phroura/internal/proto"
)

func TestCodexChatSubscribeHistoryAndResume(t *testing.T) {
	fixture := codexChatFixture(t, "paginated")
	fixture = append(fixture, codexChatTurnContextFixture+"\n"...)
	name := path.Join(t.TempDir(), "sessions", "2026", "11", "09", "rollout-chat.jsonl")
	writeTestFile(t, name, string(fixture))
	env := testMethodEnv(t)
	p := newServePeer(t, env)
	p.hello(t)
	params := proto.ChatSubscribeParams{SubscriptionID: "cs_codex", Agent: proto.AgentCodex, Path: name, MaxRows: 2}
	if err := p.call(proto.MethodChatSubscribe, params, nil); err != nil {
		t.Fatal(err)
	}
	reset := chatEvent(t, p)
	if !reset.Reset || reset.File == "" || reset.End != int64(len(fixture)) || len(reset.Rows) != 2 || reset.Rows[1].Notice != proto.ChatNoticeInterrupted {
		t.Fatalf("unexpected reset: %+v", reset)
	}
	if want := (proto.ChatModel{ID: "gpt-6-sol", Effort: proto.ChatEffortMedium}); reset.Model == nil || *reset.Model != want {
		t.Fatalf("unexpected reset model: %+v", reset.Model)
	}

	got := reset.Rows
	for before := reset.Start; before > 0; {
		var page proto.ChatHistoryResult
		if err := p.call(proto.MethodChatHistory, proto.ChatHistoryParams{SubscriptionID: params.SubscriptionID, Before: before, MaxRows: 2}, &page); err != nil {
			t.Fatal(err)
		}
		if page.Start >= before {
			t.Fatal("history did not advance")
		}
		got = append(page.Rows, got...)
		before = page.Start
	}
	var want []proto.ChatRow
	var offset int64
	for line := range bytes.SplitAfterSeq(fixture, []byte{'\n'}) {
		rows, _, _ := (codexAgent{}).ChatRecord(line)
		for i, row := range rows {
			row.Offset, row.Index = offset, i
			want = append(want, limitChatRow(row))
		}
		offset += int64(len(line))
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("reset plus history yielded %d rows, want %d in file order", len(got), len(want))
	}

	line := `{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"UserMessage","content":[{"type":"text","text":"next prompt"}]}}}`
	chatAppend(t, name, line)
	chatNoEvent(t, p)
	chatAppend(t, name, "\n")
	update := chatEvent(t, p)
	if update.Reset || update.Start != reset.End || len(update.Rows) != 1 || update.Rows[0].Text != "next prompt" {
		t.Fatalf("unexpected append: %+v", update)
	}
	chatAppend(t, name, codexChatSettingsAppliedFixture+"\n")
	switched := chatEvent(t, p)
	wantModel := proto.ChatModel{ID: "gpt-6-astra", Effort: proto.ChatEffortUltra}
	if switched.Reset || switched.Start != update.End || switched.End <= switched.Start || len(switched.Rows) != 0 ||
		switched.Model == nil || *switched.Model != wantModel {
		t.Fatalf("unexpected model update: %+v", switched)
	}
	_ = p.conn.Close()
	chatAppend(t, name, `{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"AgentMessage","content":[{"type":"Text","text":"new reply"}]}}}`+"\n")
	p = newServePeer(t, env)
	p.hello(t)
	params.After, params.File = &switched.End, reset.File
	if err := p.call(proto.MethodChatSubscribe, params, nil); err != nil {
		t.Fatal(err)
	}
	resumed := chatEvent(t, p)
	if resumed.Reset || resumed.Start != switched.End || len(resumed.Rows) != 1 || resumed.Rows[0].Text != "new reply" {
		t.Fatalf("unexpected resume: %+v", resumed)
	}
}
