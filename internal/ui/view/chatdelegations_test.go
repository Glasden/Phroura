package view

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/proto"
	"phroura/internal/ui/locales"
)

// TestChatDelegationsMatchTheRecord: a round is found by the background task of the
// command that started it, its result by the task whose notice brought it back; a
// round no loaded call started doesn't show, its text is cleaned, and a snapshot
// replaces the one before it whole (ADR-0045).
func TestChatDelegationsMatchTheRecord(t *testing.T) {
	now := time.Now()
	p := chatPaneOf(chatDelegationRows("en", now)...)
	d := chatDelegationsRunning("en", now)
	d.Rounds = append(d.Rounds, proto.ChatDelegation{ID: "sp_0000000000000001", Name: "elsewhere", Round: 2, Task: "bgone", Verdict: proto.VerdictWorking})
	p.SetDelegations(d)
	tr := &p.turns[0]
	if got := p.delegationsIn(tr.from, tr.tail); !slices.Equal(got, []int{0, 1}) {
		t.Fatalf("rounds of the turn %v", got)
	}
	if p.reportedHere(0) {
		t.Fatal("reported before any notice came")
	}
	p.Append(chatDelegationReported("en", now))
	settled := chatDelegationsSettled("en", now)
	p.SetDelegations(settled)
	if !p.reportedHere(0) || !p.reportedHere(1) {
		t.Fatal("the notice that brought them back is in the list")
	}
	notice := p.items[len(p.items)-3]
	if notice.Notice != proto.ChatNoticeTask || !slices.Equal(p.dels.byReport[notice.Ref], []int{0, 1}) {
		t.Fatalf("the notice %+v doesn't find its rounds", notice.ChatRow)
	}

	// All of it is untrusted text, cleaned as the rows' is.
	r := settled.Rounds[0]
	r.Brief, r.Claim.Summary = "# search-tags\n\nsafe‮txt.exe\n", "done‮"
	r.CheckResults[1].Tail = "line‮\n\tmore"
	r.Writes = []string{"internal/‮**"}
	p.SetDelegations(&proto.ChatDelegations{Rounds: []proto.ChatDelegation{r}})
	got := p.Delegations()[0]
	if strings.ContainsRune(got.Brief+got.Claim.Summary+got.CheckResults[1].Tail+got.Writes[0], '‮') {
		t.Fatalf("a round's text not cleaned: %+v", got)
	}
	if !strings.Contains(got.CheckResults[1].Tail, "\n\tmore") || !strings.Contains(got.Brief, "\n\nsafe") {
		t.Fatal("the blocks lost their lines")
	}
	if settled.Rounds[0].Claim.Summary == got.Claim.Summary {
		t.Fatal("cleaning changed the snapshot it was given")
	}

	p.PauseAgents()
	if p.dels.live {
		t.Fatal("a paused subscription still counts the rounds' time")
	}
	p.SetDelegations(nil)
	if len(p.Delegations()) != 0 || len(p.delegationsIn(tr.from, tr.tail)) != 0 {
		t.Fatal("a snapshot outlived the one that replaced it")
	}
	p.SetDelegations(settled)
	p.Clear()
	if len(p.Delegations()) != 0 || len(p.taskNotices) != 0 {
		t.Fatal("another record shows this one's rounds")
	}
}

// TestChatBriefHead: a card starts a brief past the heading that only names the
// round again.
func TestChatBriefHead(t *testing.T) {
	for _, c := range []struct{ brief, name, want string }{
		{"# search-tags\n\nAdd it.\n", "search-tags", "Add it."},
		{"\n# Search tags\nAdd it.", "search-tags", "Add it."},
		{"# Something else\n\nAdd it.", "search-tags", "# Something else\n\nAdd it."},
		{"Add it.\n# search-tags", "search-tags", "Add it.\n# search-tags"},
		{"", "x", ""},
	} {
		if got := chatBriefHead(c.brief, c.name); got != c.want {
			t.Errorf("%q: %q, want %q", c.brief, got, c.want)
		}
	}
}

// chatDelegationsRun builds the window on the Chat of chatDelegationRows with d,
// and the actions it sends.
func chatDelegationsRun(t *testing.T, rows []proto.ChatRow, d *proto.ChatDelegations, edit func(m *Model)) (*ui.Tester, *Model, *[]Action) {
	t.Helper()
	var did []Action
	tt, m, _ := chatRunWith(t, func(m *Model) {
		m.Groups = chatDelegationGroups("en")
		p := m.Chats[m.Shown]
		p.Send, p.Images = ChatSendReady, nil
		p.Reset(rows)
		p.SetDelegations(d)
		m.Do = func(a Action) { did = append(did, a) }
		if edit != nil {
			edit(m)
		}
	})
	chatSettle(tt)
	return tt, m, &did
}

// TestChatDelegationCardsShow: under the folded turn that delegated, a card of what
// each round was asked; once one ended, a card of what came back, under it while
// no notice says it was taken back, and where the notice is once one does, never
// both. Without a snapshot, the notice is the line it always was.
func TestChatDelegationCardsShow(t *testing.T) {
	tx := locales.In("en")
	now := time.Now()
	tt, m, did := chatDelegationsRun(t, chatDelegationRows("en", now), chatDelegationsRunning("en", now), nil)
	for _, s := range []string{"search-tags", "seed-tags", tx.DelegationRound(1), "codex/impl · gpt-6.1-sol high · ph-atlas-3",
		tx.SessionWordNeedsYou(), "internal/search/**", "go vet ./internal/...", "make seed-check", tx.ChatDelegationBriefMore()} {
		if !tt.HasText(s) {
			t.Fatalf("no %q in %q", s, tt.Texts())
		}
	}
	if !strings.HasPrefix(tx.ChatTurnWorkingFor(chatSpan(tx, 13*time.Minute+12*time.Second)), "Working") || !slices.ContainsFunc(tt.Texts(), func(s string) bool {
		return strings.HasPrefix(s, strings.SplitN(tx.ChatTurnWorkingFor(""), " ", 2)[0])
	}) {
		t.Fatalf("the round at work doesn't say so: %q", tt.Texts())
	}
	if _, ok := tt.Find(tx.ChatDelegationLabel("seed-tags", 1, tx.SessionWordNeedsYou())); !ok {
		t.Fatal("the card waiting on the user isn't labelled so")
	}
	if tt.HasText(tx.ChatDelegationClaimTitle()) || tt.HasText("# search-tags") {
		t.Fatalf("a result, or the brief's heading, before anything came back: %q", tt.Texts())
	}
	if len(*did) != 0 {
		t.Fatalf("the cards did something by themselves: %+v", *did)
	}

	// Ended, not yet taken back: the result under the card of what was asked.
	p := m.Chats[m.Shown]
	settled := chatDelegationsSettled("en", now)
	p.SetDelegations(settled)
	chatSettle(tt)
	result := tx.ChatDelegationResultLabel("search-tags", 1, tx.SessionVerdictUnmet())
	if _, ok := tt.Find(result); !ok {
		t.Fatalf("no result's card under the round's: %q", tt.Texts())
	}

	// Taken back: where the notice is, and only there.
	p.Append(chatDelegationReported("en", now))
	chatSettle(tt)
	if n := chatCount(tt, tx.ChatDelegationClaimTitle()); n != 2 {
		t.Fatalf("%d results' cards, want one for each round", n)
	}
	if tt.HasText(`Background command "Delegate the tag filter and the seed data to Codex" completed (exit code 0)`) {
		t.Fatal("the notice's line shows beside the cards")
	}
	for _, s := range []string{"STATUS: done", tx.ChatDelegationFactsTitle(), tx.ChatDelegationOutside(1), tx.ChatDelegationChanged(4), "docs/", tx.ChatDelegationReport()} {
		if !tt.HasText(s) {
			t.Fatalf("no %q in %q", s, tt.Texts())
		}
	}
	// What it changed outside its scope isn't folded away.
	if n := chatCount(tt, "api.md"); n != 1 {
		t.Fatalf("the file outside its scope shows %d times", n)
	}

	// None the server knows: the notice's line.
	p.SetDelegations(nil)
	chatSettle(tt)
	if !tt.HasText(`Background command "Delegate the tag filter and the seed data to Codex" completed (exit code 0)`) || tt.HasText(tx.ChatDelegationClaimTitle()) {
		t.Fatalf("without a snapshot: %q", tt.Texts())
	}
}

// TestChatDelegationActions: only the user's clicks act, each as it says: a round's
// session, its whole report in that session's Chat or as the saved reply once the
// session is gone, its changes, and a failed check's output.
func TestChatDelegationActions(t *testing.T) {
	tx := locales.In("en")
	now := time.Now()
	rows := append(chatDelegationRows("en", now), chatDelegationReported("en", now)...)
	tt, m, did := chatDelegationsRun(t, rows, chatDelegationsSettled("en", now), nil)
	if len(*did) != 0 {
		t.Fatalf("the cards did something by themselves: %+v", *did)
	}
	click := func(s string) {
		t.Helper()
		*did = nil
		chatScrollTo(t, tt, s)
		if err := tt.Click(s); err != nil {
			t.Fatal(err)
		}
		chatSettle(tt)
	}

	// The search-tags round's session is there without a Chat (an exec child): its
	// report is the reply it saved.
	reply := "/home/u/.phroura/spawn/sp_3f9a1c0d2b4e6f70/replies/1.md"
	click(tx.ChatDelegationReport())
	if len(*did) != 1 || (*did)[0].Kind != DoOpenPath || (*did)[0].Path != reply {
		t.Fatalf("the report of a session without a Chat did %+v", *did)
	}

	// Its agent told its record: the report is its Chat.
	m.Chats["ph-atlas-3"] = &ChatPane{Available: true, Agent: proto.AgentCodex}
	chatSettle(tt)
	click(tx.ChatDelegationReport())
	want := []Action{{Kind: DoOpenSession, Session: "ph-atlas-3"}, {Kind: DoChatShow, Session: "ph-atlas-3", On: true}}
	if len(*did) != 2 || (*did)[0].Kind != want[0].Kind || (*did)[0].Session != want[0].Session || (*did)[1].Kind != want[1].Kind || !(*did)[1].On {
		t.Fatalf("the report did %+v", *did)
	}
	delete(m.Chats, "ph-atlas-3")

	// A failed check opens on the end of its output, and closes again.
	tail := "internal/search/query.go:48:2: fmt.Sprintf format %d has arg tag of wrong type string"
	if tt.HasText("# atlas/internal/search\n" + tail) {
		t.Fatal("a check's output open to begin with")
	}
	failed := tx.ChatDelegationCheckFailed("go vet ./internal/...")
	click(failed)
	if !tt.HasText("# atlas/internal/search\n"+tail) || len(*did) != 0 {
		t.Fatalf("the failed check didn't open: %q %+v", tt.Texts(), *did)
	}
	click(failed)
	if tt.HasText("# atlas/internal/search\n" + tail) {
		t.Fatal("the failed check didn't close")
	}

	// A file opens its changes, from the round's directory.
	click(tx.ChatChangesFile("internal/search/query.go"))
	if len(*did) != 1 || (*did)[0].Kind != DoOpenChanges || (*did)[0].Dir != "/home/u/atlas/api" || (*did)[0].Path != "/home/u/atlas/api/internal/search/query.go" {
		t.Fatalf("the file did %+v", *did)
	}

	// Its session gone, the report is the reply it saved.
	m.Groups = chatDelegationGroups("en")[1:]
	chatSettle(tt)
	if tt.HasText(tx.ChatDelegationOpenSession()) {
		t.Fatal("a button to a session that is gone")
	}
	click(tx.ChatDelegationReport())
	if len(*did) != 1 || (*did)[0].Kind != DoOpenPath || (*did)[0].Path != reply {
		t.Fatalf("the report did %+v", *did)
	}
}

// TestChatResultBar: a subagent's notice that says what it reported is a bar of it
// where the notice is, which opens the subagent's record as clicked; a workflow's
// says how it ended; a notice that says nothing more is still a line.
func TestChatResultBar(t *testing.T) {
	tx := locales.In("en")
	now := time.Now()
	var did []Action
	tt, m, _ := chatRunWith(t, func(m *Model) {
		p := m.Chats[m.Shown]
		p.Send, p.Images = ChatSendReady, nil
		p.Reset(chatAgentResultRows("en", now))
		over := chatAgentsOver("en")
		over.Workflows[0].State = proto.ChatAgentFailed
		p.SetAgents(over)
		m.Do = func(a Action) { did = append(did, a) }
	})
	chatSettle(tt)
	if _, ok := tt.Find(tx.ChatResultLabel("Find the callers of the search page", tx.ChatAgentDone())); !ok {
		t.Fatalf("no subagent's bar in %q", tt.Texts())
	}
	if _, ok := tt.Find(tx.ChatResultLabel("review-changes", tx.ChatWorkflowFailed())); !ok {
		t.Fatalf("no workflow's bar in %q", tt.Texts())
	}
	for _, s := range []string{chatJoin(tx.ChatWorkflowTokens("18.4K"), tx.ChatWorkflowCalls(12), chatSpan(tx, 41*time.Second)), tx.ChatResultMore()} {
		if !tt.HasText(s) {
			t.Fatalf("no %q in %q", s, tt.Texts())
		}
	}
	if tt.HasText(`Agent "Find the callers of the search page" completed`) || tt.HasText("src/header/QuickSearch.tsx navigates to /search?q=… on Enter, without filters.") {
		t.Fatalf("the notice's line, or what it reported past its first lines: %q", tt.Texts())
	}
	if len(did) != 0 {
		t.Fatalf("the bars did something by themselves: %+v", did)
	}
	chatScrollTo(t, tt, tx.ChatResultMore())
	if err := tt.Click(tx.ChatResultMore()); err != nil {
		t.Fatal(err)
	}
	chatSettle(tt)
	if !slices.ContainsFunc(tt.Texts(), func(s string) bool { return strings.Contains(s, "without filters.") }) {
		t.Fatalf("the rest of what it reported didn't open: %q", tt.Texts())
	}
	// The bar's line, not the subagent's row under the turn that started it.
	bar, _ := tt.Find(tx.ChatResultLabel("Find the callers of the search page", tx.ChatAgentDone()))
	tt.ClickAt(bar.X+bar.W/2, bar.Y+4)
	chatSettle(tt)
	if len(did) != 1 || did[0].Kind != DoChatAgentShow || did[0].ID != "a1" {
		t.Fatalf("the bar did %+v", did)
	}

	// The snapshot doesn't know them, and the notices say nothing more: lines.
	p := m.Chats[m.Shown]
	rows := chatAgentResultRows("en", now)
	for i := range rows {
		if rows[i].Notice == proto.ChatNoticeTask {
			rows[i].Task.Result = ""
		}
	}
	p.Reset(rows)
	p.SetAgents(nil)
	chatSettle(tt)
	if !tt.HasText(`Agent "Find the callers of the search page" completed`) || !tt.HasText(`Workflow "review-changes" failed`) {
		t.Fatalf("no notices' lines in %q", tt.Texts())
	}
}
