package view

import (
	"slices"
	"testing"

	"phroura/internal/proto"
	"phroura/internal/ui/locales"
)

const (
	chatArtifactBrain = "/home/u/.gemini/antigravity-cli/brain/72cc4f01-c09a-4000-a02a-3f6e97ecec25"
	chatArtifactPlan  = chatArtifactBrain + "/implementation_plan.md"
	chatArtifactWalk  = chatArtifactBrain + "/walkthrough.md"
)

// chatArtifactRows is a turn of agy's that writes its plan twice, the second time
// asking for review, a walkthrough whose write failed, a draft in its scratch and a
// file of the workspace, then replies.
func chatArtifactRows() []proto.ChatRow {
	plan := func(summary string, feedback bool) *proto.ChatArtifact {
		return &proto.ChatArtifact{Path: chatArtifactPlan, Summary: summary, Feedback: feedback}
	}
	return []proto.ChatRow{
		{Offset: 100, Kind: proto.ChatKindUser, Text: "Plan the login change"},
		{Offset: 200, Kind: proto.ChatKindToolUse, ToolID: "s1", Tool: "write_file", Summary: chatArtifactPlan, Text: "x", AgentDir: true, Artifact: plan("First draft", false)},
		{Offset: 210, Kind: proto.ChatKindToolResult, ToolID: "s1", Text: "Created"},
		{Offset: 300, Kind: proto.ChatKindToolUse, ToolID: "s2", Tool: "write_file", Summary: chatArtifactBrain + "/scratch/notes.md", Text: "x", AgentDir: true},
		{Offset: 310, Kind: proto.ChatKindToolResult, ToolID: "s2", Text: "Created"},
		{Offset: 400, Kind: proto.ChatKindToolUse, ToolID: "s3", Tool: "write_file", Summary: chatArtifactWalk, Text: "x", AgentDir: true,
			Artifact: &proto.ChatArtifact{Path: chatArtifactWalk}},
		{Offset: 410, Kind: proto.ChatKindToolResult, ToolID: "s3", Error: true, Text: "denied"},
		{Offset: 500, Kind: proto.ChatKindToolUse, ToolID: "s4", Tool: "edit_file", Summary: "/home/u/proj/src/login.ts", Text: "x"},
		{Offset: 510, Kind: proto.ChatKindToolResult, ToolID: "s4", Text: "Edited (+3/-1 lines)", Added: chatInt(3), Removed: chatInt(1)},
		{Offset: 600, Kind: proto.ChatKindToolUse, ToolID: "s5", Tool: "edit_file", Summary: chatArtifactPlan, Text: "x", AgentDir: true, Artifact: plan("Move the login form to the new API in three steps", true)},
		{Offset: 610, Kind: proto.ChatKindToolResult, ToolID: "s5", Text: "Edited (+4/-2 lines)", Added: chatInt(4), Removed: chatInt(2)},
		{Offset: 700, Kind: proto.ChatKindText, Text: "The plan is ready for you to read."},
		{Offset: 800, Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeTurnEnd},
	}
}

// TestChatArtifacts: a turn's documents for the user are one card each, once however
// often they were written, with the last summary told and a request for review if any
// write asked; a failed write is none. What agy writes in its own directory isn't in
// the card of changes, which lists only the workspace's file. A turn that runs has
// no cards yet.
func TestChatArtifacts(t *testing.T) {
	rows := chatArtifactRows()
	p := &ChatPane{}
	p.Reset(rows)
	p.SetCards(true)
	p.laidOut()
	if len(p.turns) != 1 {
		t.Fatalf("%d turns", len(p.turns))
	}
	tr := p.turns[0]
	want := []chatArtifact{{path: chatArtifactPlan, summary: "Move the login form to the new API in three steps", feedback: true}}
	if !slices.Equal(tr.artifacts, want) {
		t.Fatalf("artifacts %+v", tr.artifacts)
	}
	if len(tr.changes) != 1 || tr.changes[0].path != "/home/u/proj/src/login.ts" {
		t.Fatalf("changes %+v", tr.changes)
	}
	if last := p.entries[len(p.entries)-1]; !last.card {
		t.Fatalf("the cards aren't in the reply: %+v", last)
	}
	// With the cards of changes off, the documents still have theirs.
	p.SetCards(false)
	p.laidOut()
	if len(p.turns[0].artifacts) != 1 || len(p.turns[0].changes) != 0 || !p.entries[len(p.entries)-1].card {
		t.Fatalf("with the setting off: %+v", p.turns[0])
	}
	// Only documents in it: their card stands on its own row where no reply ends it.
	p = &ChatPane{}
	p.Reset(append(slices.Clone(rows[:3]), proto.ChatRow{Offset: 900, Kind: proto.ChatKindNotice, Notice: proto.ChatNoticeInterrupted}))
	p.SetCards(true)
	p.laidOut()
	if last := p.entries[len(p.entries)-1]; last.kind != chatEntryChanges || len(p.turns[0].changes) != 0 || len(p.turns[0].artifacts) != 1 {
		t.Fatalf("a turn of documents alone: %+v, %+v", last, p.turns[0])
	}
	p = &ChatPane{}
	p.Reset(rows[:11])
	p.SetCards(true)
	p.laidOut()
	if len(p.turns[0].artifacts) != 0 || slices.ContainsFunc(p.entries, func(e chatEntry) bool { return e.card || e.kind == chatEntryChanges }) {
		t.Fatal("cards for a turn that runs")
	}
}

// TestChatArtifactsUnsure: a turn that only the record's no longer being written
// ends, for a subagent the snapshots don't know, shows as ended with no cards of its
// documents: they may yet be written. Its own end, or a snapshot that knows, does.
func TestChatArtifactsUnsure(t *testing.T) {
	rows := chatArtifactRows()
	p := &ChatPane{}
	p.Reset(rows[:12])
	p.setOver(true, chatTurnDone)
	p.setOverUnsure(true)
	p.laidOut()
	if p.turns[0].state != chatTurnDone || len(p.turns[0].artifacts) != 0 {
		t.Fatalf("a guess: %+v", p.turns[0])
	}
	p.setOverUnsure(false)
	p.laidOut()
	if len(p.turns[0].artifacts) != 1 {
		t.Fatalf("a snapshot that knows: %+v", p.turns[0])
	}
	p = &ChatPane{}
	p.Reset(rows)
	p.setOver(true, chatTurnDone)
	p.setOverUnsure(true)
	p.laidOut()
	if len(p.turns[0].artifacts) != 1 {
		t.Fatalf("its own end: %+v", p.turns[0])
	}
}

// TestChatArtifactCard: the card names the document, tells what agy said of it and
// that it asks for review; its button opens it as a file: link of the server's, as
// the user's click (AGENTS.md invariant 4), and nothing opens before.
func TestChatArtifactCard(t *testing.T) {
	tx := locales.In("en")
	tt, m, actions := chatRun(t, func(m *Model) {
		m.Chats[m.Shown].Reset(chatArtifactRows())
	})
	chatSettle(tt)
	for _, s := range []string{"implementation_plan.md", "Move the login form to the new API in three steps", tx.ChatArtifactReview()} {
		if !tt.HasText(s) {
			t.Fatalf("no %q in %q", s, tt.Texts())
		}
	}
	if tt.HasText("walkthrough.md") || tt.HasText("notes.md") {
		t.Fatal("a card for a failed write or a draft")
	}
	if len(chatActed(actions, DoChatLink)) != 0 {
		t.Fatal("opened by itself")
	}
	if err := tt.Click(tx.ChatArtifactOpen()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	got := chatActed(actions, DoChatLink)
	if len(got) != 1 || got[0].Session != m.Shown || got[0].Path != "file://"+chatArtifactPlan {
		t.Fatalf("opened %+v", got)
	}
}
