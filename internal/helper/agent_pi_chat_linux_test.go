package helper

import (
	"path"
	"testing"

	"phroura/internal/proto"
)

func TestPiChatSubscribeFollowsDiskBranch(t *testing.T) {
	name := path.Join(t.TempDir(), "sessions", "project", "chat.jsonl")
	root := piTestUser("base", "", "base") + "\n"
	old := piTestUser("old", "base", "old branch") + "\n"
	writeTestFile(t, name, piTestHeader+root+old)
	p := newServePeer(t, testMethodEnv(t))
	p.hello(t)
	request := proto.ChatSubscribeParams{SubscriptionID: "cs_test", Agent: proto.AgentPi, Path: name, MaxRows: 1}
	if err := p.call(proto.MethodChatSubscribe, request, nil); err != nil {
		t.Fatal(err)
	}
	first := chatEvent(t, p)
	if !first.Reset || first.File == "" || len(first.Rows) != 1 || first.Rows[0].Text != "old branch" {
		t.Fatalf("initial reset = %+v", first)
	}
	corrupt := `{"type":"message","id":"bad","parentId":"base","message":BROKEN}` + "\n"
	chatAppend(t, name, corrupt+piTestUser("new", "bad", "new branch")+"\n")
	branched := chatEvent(t, p)
	if !branched.Reset || branched.File != first.File || len(branched.Rows) != 1 || branched.Rows[0].Text != "new branch" {
		t.Fatalf("changed branch = %+v", branched)
	}
	var page proto.ChatHistoryResult
	if err := p.call(proto.MethodChatHistory, proto.ChatHistoryParams{SubscriptionID: request.SubscriptionID, Before: branched.Start}, &page); err != nil {
		t.Fatal(err)
	}
	if page.Start != 0 || len(page.Rows) != 1 || page.Rows[0].Text != "base" {
		t.Fatalf("changed branch history = %+v", page)
	}
	chatAppend(t, name, piTestUser("child", "new", "child")+"\n")
	appended := chatEvent(t, p)
	if appended.Reset || appended.Start != branched.End || len(appended.Rows) != 1 || appended.Rows[0].Text != "child" {
		t.Fatalf("descendant append = %+v", appended)
	}
	if err := p.call(proto.MethodChatUnsubscribe, proto.ChatUnsubscribeParams{SubscriptionID: request.SubscriptionID}, nil); err != nil {
		t.Fatal(err)
	}
	request.After, request.File = &appended.End, branched.File
	if err := p.call(proto.MethodChatSubscribe, request, nil); err != nil {
		t.Fatal(err)
	}
	resumed := chatEvent(t, p)
	if !resumed.Reset || resumed.File != request.File || resumed.End != appended.End || len(resumed.Rows) != 1 || resumed.Rows[0].Text != "child" {
		t.Fatalf("reconnect reset = %+v", resumed)
	}
}
